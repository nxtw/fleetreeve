package pull

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// ExportsResponse is what there is to see of what hosts offer each
// other: the connections between modules, and beside those every
// exported resource and every collect.
type ExportsResponse struct {
	// Enabled is false when the server keeps no exported resources.
	Enabled     bool                    `json:"enabled"`
	Connections []ConnectionInfo        `json:"connections"`
	Exports     []compile.SharedExport  `json:"exports"`
	Collects    []compile.SharedCollect `json:"collects"`
}

// ConnectionInfo is a connection that an installed module declares, and
// how it stands: who offers, who takes it in, and for whom it is off.
type ConnectionInfo struct {
	ID          string `json:"id"`   // "acme.agent/metrics"
	From        string `json:"from"` // the module that offers
	Name        string `json:"name"`
	To          string `json:"to"` // the module that takes it in
	Description string `json:"description"`
	// ToInstalled says whether the module on the other side is installed.
	ToInstalled bool `json:"to_installed"`
	// Off: turned off for every host, in the inventory's own variables.
	Off bool `json:"off"`
	// OffFor: the hosts it is turned off for, and where that is said.
	OffFor     []ConnectionOff       `json:"off_for"`
	Exporters  []string              `json:"exporters"` // hosts that offer, as of their last run
	Resources  int                   `json:"resources"`
	Collectors []ConnectionCollector `json:"collectors"`
}

// ConnectionOff is a host a connection is turned off for. By is "host",
// "inventory" or the name of a group.
type ConnectionOff struct {
	Host string `json:"host"`
	By   string `json:"by"`
}

// ConnectionCollector is a host that takes a connection in.
type ConnectionCollector struct {
	Host   string `json:"host"`
	Took   int    `json:"took"`
	Behind bool   `json:"behind"`
	Time   string `json:"time"`
}

// getExports shows names and where things were declared, as a report
// does, and never what a resource holds: the read token will do.
func (s *Server) getExports(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, false) {
		return
	}
	res := ExportsResponse{Enabled: s.Exports != "", Connections: []ConnectionInfo{}, Exports: []compile.SharedExport{}, Collects: []compile.SharedCollect{}}
	if s.Exports == "" {
		writeJSON(w, http.StatusOK, res)
		return
	}
	inv, err := compile.LoadInventory(s.Inventory)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	MergeHosts(inv, s.Hosts)
	shared, err := compile.LoadShared(s.Exports, func(name string) bool { _, ok := inv.Host(name); return ok })
	if err != nil {
		s.Log.Error("exports: reading exported resources failed", "error", err.Error())
		apiError(w, "reading exported resources failed", http.StatusInternalServerError)
		return
	}
	res.Exports, res.Collects = shared.Exports, shared.Collects
	mods, err := compile.LoadModules(compile.ModulePath(s.Manifest))
	if err != nil {
		apiError(w, "modules: "+err.Error(), http.StatusInternalServerError)
		return
	}
	res.Connections = connections(mods, inv, shared)
	writeJSON(w, http.StatusOK, res)
}

// connections lists what the installed modules can connect, with what
// the inventory and the hosts' last runs say about each.
func connections(mods map[string]*compile.Module, inv *compile.Inventory, shared *compile.Shared) []ConnectionInfo {
	out := []ConnectionInfo{}
	for _, m := range mods {
		for name, c := range m.Connections {
			info := ConnectionInfo{ID: compile.ConnectionID(m.Name, name), From: m.Name, Name: name, To: c.To, Description: c.Description,
				OffFor: []ConnectionOff{}, Exporters: []string{}, Collectors: []ConnectionCollector{}}
			_, info.ToInstalled = mods[c.To]
			info.Off = containsString(connectionsOffIn(inv.Vars), info.ID)
			for _, h := range inv.Hosts {
				for _, layer := range inv.VarLayers(h) {
					if !containsString(connectionsOffIn(layer.Vars), info.ID) {
						continue
					}
					by := "inventory"
					switch {
					case strings.HasPrefix(layer.Name, "inventory host "):
						by = "host"
					case strings.HasPrefix(layer.Name, "inventory group "):
						by = strings.TrimPrefix(layer.Name, "inventory group ")
					}
					// The nearest level is the one to name: a host's own says most.
					if n := len(info.OffFor); n > 0 && info.OffFor[n-1].Host == h.Name {
						info.OffFor[n-1].By = by
					} else {
						info.OffFor = append(info.OffFor, ConnectionOff{Host: h.Name, By: by})
					}
				}
			}
			mine := map[string]bool{} // host, type and title of what is offered
			seen := map[string]bool{}
			for _, e := range shared.Exports {
				if e.Connection != info.ID {
					continue
				}
				info.Resources++
				mine[e.Host+"\x00"+e.Type+"\x00"+e.Title] = true
				if !seen[e.Host] {
					seen[e.Host] = true
					info.Exporters = append(info.Exporters, e.Host)
				}
			}
			sort.Strings(info.Exporters)
			at := map[string]int{}
			for _, col := range shared.Collects {
				if col.Module != c.To {
					continue
				}
				i, ok := at[col.Host]
				if !ok {
					i = len(info.Collectors)
					at[col.Host] = i
					info.Collectors = append(info.Collectors, ConnectionCollector{Host: col.Host, Time: col.Time})
				}
				for _, t := range col.Took {
					if mine[t.Host+"\x00"+t.Type+"\x00"+t.Title] {
						info.Collectors[i].Took++
					}
				}
				info.Collectors[i].Behind = info.Collectors[i].Behind || col.Behind
			}
			out = append(out, info)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

func connectionsOffIn(vars map[string]any) []string {
	var out []string
	switch x := vars[compile.ConnectionsOffVar].(type) {
	case string:
		out = append(out, x)
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// nudgeCollectors asks the hosts that collect what a host just started,
// stopped or changed exporting to run now, so that it does not take
// until their next run to arrive. A host that already has a run waiting
// is left alone.
func (s *Server) nudgeCollectors(inv *compile.Inventory, host string, was, now []compile.Exported) {
	if s.Actions == "" || s.Exports == "" {
		return
	}
	plain := func(list []compile.Exported) string {
		for i := range list {
			list[i].Host = host
		}
		b, _ := json.Marshal(list)
		return string(b)
	}
	if plain(was) == plain(now) {
		return
	}
	collected, err := compile.LoadCollected(s.Exports, func(name string) bool { _, ok := inv.Host(name); return ok })
	if err != nil {
		return
	}
	changed := append(append([]compile.Exported{}, was...), now...)
	for _, by := range collected {
		if by.Host == host {
			continue
		}
		wants := false
		for _, col := range by.Collects {
			for _, e := range changed {
				if compile.Fits(col.Types, col.Tag, col.Module, e) {
					wants = true
				}
			}
		}
		if !wants {
			continue
		}
		actionsMu.Lock()
		list := s.pending(by.Host)
		waiting := len(list) >= 50
		for _, p := range list {
			if p.Kind == "apply" {
				waiting = true
			}
		}
		if !waiting {
			raw := make([]byte, 8)
			rand.Read(raw)
			a := Action{ID: hex.EncodeToString(raw), Host: by.Host, Kind: "apply", RequestedBy: "the server: what " + host + " exports changed", Queued: time.Now().UTC().Format(time.RFC3339)}
			if err := s.storePending(by.Host, append(list, a)); err != nil {
				s.Log.Warn("asking a collecting host to run failed", "host", by.Host, "error", err.Error())
			} else {
				s.Log.Info("action queued", "host", by.Host, "kind", "apply", "requested_by", a.RequestedBy, "id", a.ID)
			}
		}
		actionsMu.Unlock()
	}
}
