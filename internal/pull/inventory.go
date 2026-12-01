package pull

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// The API for the inventory: read it as it is written, and change it -
// which groups there are, which hosts are in them, which modules and
// variables a group or a host has. A change is made in the inventory file
// itself, so that the file stays the one place that says it; the server
// can only do so where it was given the right to write that file.
//
// What a change means for the hosts is worked out first, per host: which
// resources it would get and which would leave it. A resource that leaves
// a host's configuration is removed from the host, so this is shown
// before anything is written, and asked for by itself with "dry_run".

// InventoryResponse is the answer of GET /v1/inventory.
type InventoryResponse struct {
	compile.InventoryView
	// Version names the text the answer was made from. A change says
	// which version it was made against, and is refused when the file
	// has changed since.
	Version string `json:"version"`
	// Writable: the server may write the inventory file. When it is
	// false, Reason says why not.
	Writable bool   `json:"writable"`
	Reason   string `json:"reason,omitempty"`
	// Registered are hosts that are not in the file: they were enrolled
	// and the server keeps them itself. They cannot be changed here.
	Registered []HostEntry `json:"registered"`
	// Modules are the modules installed in the project, to choose from.
	Modules []ModuleInfo `json:"modules"`
	// HostModules says, per host, which modules its configuration
	// includes as things are, and what asks for each: the manifest, the
	// inventory, or another module. A host is left out when that cannot
	// be worked out - it has not checked in yet, as a rule.
	HostModules map[string][]compile.IncludedModule `json:"host_modules"`
}

// ModuleInfo describes an installed module.
type ModuleInfo struct {
	Name        string         `json:"name"`
	Version     string         `json:"version,omitempty"`
	Description string         `json:"description,omitempty"`
	Roles       []string       `json:"roles"`
	Settings    map[string]any `json:"settings,omitempty"` // its variables and their defaults
}

// InventoryRequest is the body of POST /v1/inventory.
type InventoryRequest struct {
	Version string                    `json:"version"`
	Changes []compile.InventoryChange `json:"changes"`
	DryRun  bool                      `json:"dry_run,omitempty"`
	By      string                    `json:"by,omitempty"`
}

// InventoryResult is its answer.
type InventoryResult struct {
	Status  string       `json:"status"` // "preview" or "saved"
	Version string       `json:"version"`
	Hosts   []HostEffect `json:"hosts"` // the hosts for which something changes
	// Unknown counts the hosts whose effect could not be worked out.
	Checked int `json:"checked"`
}

// HostEffect is what a change to the inventory means for one host.
type HostEffect struct {
	Host string `json:"host"`
	// New: the host was not in the inventory; Gone: it no longer is.
	New  bool `json:"new,omitempty"`
	Gone bool `json:"gone,omitempty"`
	// Added come to the host, Removed leave it (and are removed from it,
	// as far as fleetreeve brought them), Changed stay with other values.
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
	// Error: the host's configuration cannot be worked out with the
	// change. Note: something to know that is not an error.
	Error string `json:"error,omitempty"`
	Note  string `json:"note,omitempty"`
}

var inventoryMu sync.Mutex

func (s *Server) mayManageInventory(w http.ResponseWriter, r *http.Request) bool {
	if s.holds(r, "inventory") {
		return true
	}
	s.Log.Warn("request refused", "remote", r.RemoteAddr, "path", r.URL.Path, "status", http.StatusUnauthorized, "reason", "invalid API token")
	apiError(w, "this request needs the inventory or admin API token (fleetreeve token -api inventory|admin)", http.StatusUnauthorized)
	return false
}

func inventoryVersion(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:8])
}

// inventoryWritable says whether the server may write the inventory file.
func (s *Server) inventoryWritable() (bool, string) {
	f, err := os.OpenFile(s.Inventory, os.O_WRONLY, 0)
	if err != nil {
		return false, "the server may not write " + s.Inventory + ". `sudo fleetreeve setup -console-inventory` on the server gives it that right, for this one file."
	}
	f.Close()
	return true, ""
}

func (s *Server) getInventory(w http.ResponseWriter, r *http.Request) {
	if !s.mayManageInventory(w, r) {
		return
	}
	text, err := os.ReadFile(s.Inventory)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	inv, err := compile.ParseInventory(s.Inventory, text)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	res := InventoryResponse{InventoryView: inv.View(), Version: inventoryVersion(text), Registered: []HostEntry{}, Modules: []ModuleInfo{}}
	res.Writable, res.Reason = s.inventoryWritable()
	entries, _ := LoadHosts(s.Hosts)
	for _, e := range entries {
		if _, listed := inv.Host(e.Name); !listed {
			e.Vars = nil
			res.Registered = append(res.Registered, e)
		}
	}
	mods, _ := compile.LoadModules(compile.ModulePath(s.Manifest))
	for _, m := range mods {
		roles := append([]string{}, m.Roles...)
		sort.Strings(roles)
		if len(roles) == 0 {
			continue // a module of types only: nothing to give a host
		}
		res.Modules = append(res.Modules, ModuleInfo{Name: m.Name, Version: m.Version, Description: m.Description, Roles: roles, Settings: m.Vars})
	}
	sort.Slice(res.Modules, func(a, b int) bool { return res.Modules[a].Name < res.Modules[b].Name })
	res.HostModules = map[string][]compile.IncludedModule{}
	if len(inv.Hosts) <= 500 { // a compilation each: not for a page of thousands
		MergeHosts(inv, s.Hosts)
		// As for a catalog: a manifest that exports or collects compiles
		// only with the place where exports are kept. Nothing is kept here.
		var exported []compile.Exported
		if s.Exports != "" {
			exported, _ = compile.LoadExports(s.Exports, func(name string) bool { _, ok := inv.Host(name); return ok })
		}
		for _, h := range inv.Hosts {
			if r.Context().Err() != nil {
				break
			}
			facts, _ := s.lastFacts(h.Name)
			in := compile.Input{Manifest: s.Manifest, Host: h, Inventory: inv, Facts: facts, Extra: s.Extra, NoExports: s.Exports == "", Exports: exported, SecretPlaceholders: true}
			if mods, err := compile.IncludedModules(in); err == nil {
				res.HostModules[h.Name] = mods
			}
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) changeInventory(w http.ResponseWriter, r *http.Request) {
	if !s.mayManageInventory(w, r) {
		return
	}
	var req InventoryRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		apiError(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(req.Changes) == 0 {
		apiError(w, "no changes given", http.StatusBadRequest)
		return
	}
	inventoryMu.Lock()
	defer inventoryMu.Unlock()
	text, err := os.ReadFile(s.Inventory)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if req.Version != inventoryVersion(text) {
		apiError(w, "the inventory has changed since you read it; look at it again and make the change anew", http.StatusConflict)
		return
	}
	edited, err := compile.EditInventory(text, req.Changes)
	if err != nil {
		apiError(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	before, err := compile.ParseInventory(s.Inventory, text)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	after, err := compile.ParseInventory(s.Inventory, edited)
	if err != nil {
		apiError(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	res := InventoryResult{Status: "preview", Version: req.Version, Hosts: []HostEffect{}}
	res.Hosts, res.Checked = s.effects(r.Context(), before, after)
	if req.DryRun {
		writeJSON(w, http.StatusOK, res)
		return
	}
	for _, e := range res.Hosts {
		if e.Error != "" {
			apiError(w, fmt.Sprintf("not saved: with this change the configuration of %s cannot be worked out: %s", e.Host, e.Error), http.StatusUnprocessableEntity)
			return
		}
	}
	if ok, reason := s.inventoryWritable(); !ok {
		apiError(w, reason, http.StatusConflict)
		return
	}
	s.keepInventory(text)
	// In place, not by way of a new file: the server has the right to
	// write this file, not the directory it is in.
	if err := os.WriteFile(s.Inventory, edited, 0o644); err != nil {
		s.Log.Error("inventory not written", "error", err.Error())
		apiError(w, "writing the inventory failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// A host that left is gone for the server as well: its certificate,
	// what it last reported and what waited for it.
	for _, e := range res.Hosts {
		if e.Gone {
			s.ForgetCert(r.Context(), e.Host)
			RemoveReports(s.Reports, e.Host)
			if s.Actions != "" {
				actionsMu.Lock()
				s.storePending(e.Host, nil)
				actionsMu.Unlock()
			}
		}
	}
	var said []string
	for _, c := range req.Changes {
		said = append(said, c.Describe())
	}
	s.Log.Info("inventory changed", "by", req.By, "remote", r.RemoteAddr, "changes", said)
	s.record(Event{Time: time.Now().UTC().Format(time.RFC3339), Kind: "inventory", Request: "changed", Detail: strings.Join(said, "\n"), RequestedBy: req.By})
	res.Status, res.Version = "saved", inventoryVersion(edited)
	writeJSON(w, http.StatusOK, res)
}

// dataDir is where the server keeps what it has no directory of its own
// for: beside its reports.
func (s *Server) dataDir(name string) string {
	if s.Reports == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.Reports), name)
}

// keepInventory keeps the inventory as it was before a change, the last
// twenty of them, so that a change made in the console can be looked up
// and put back by hand.
func (s *Server) keepInventory(text []byte) {
	dir := s.dataDir("inventory-before")
	if dir == "" || os.MkdirAll(dir, 0o750) != nil {
		return
	}
	os.WriteFile(filepath.Join(dir, time.Now().UTC().Format("20060102T150405.000Z")+".yaml"), text, 0o640)
	old, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	sort.Strings(old)
	for len(old) > 20 {
		os.Remove(old[0])
		old = old[1:]
	}
}

// keepFacts keeps what a host last said about itself, so that the effect
// of a change can be worked out for it between its runs.
func (s *Server) keepFacts(host string, facts map[string]any) {
	dir := s.dataDir("facts")
	if dir == "" || os.MkdirAll(dir, 0o750) != nil {
		return
	}
	p, err := hostFile(dir, host)
	if err != nil {
		return
	}
	p = strings.TrimSuffix(p, ".yaml") + ".json"
	if b, err := json.Marshal(facts); err == nil {
		if os.WriteFile(p+".tmp", b, 0o640) == nil {
			os.Rename(p+".tmp", p)
		}
	}
}

func (s *Server) lastFacts(host string) (map[string]any, bool) {
	dir := s.dataDir("facts")
	p, err := hostFile(dir, host)
	if dir == "" || err != nil {
		return nil, false
	}
	b, err := os.ReadFile(strings.TrimSuffix(p, ".yaml") + ".json")
	if err != nil {
		return nil, false
	}
	var facts map[string]any
	return facts, json.Unmarshal(b, &facts) == nil
}

// effects works out, for every host of the inventory before or after a
// change, what the change means for it. Hosts for which nothing changes
// are left out. Secrets are not read: a value that holds one compares
// by the secret's name.
func (s *Server) effects(ctx context.Context, before, after *compile.Inventory) ([]HostEffect, int) {
	MergeHosts(before, s.Hosts)
	MergeHosts(after, s.Hosts)
	var exported []compile.Exported
	if s.Exports != "" {
		exported, _ = compile.LoadExports(s.Exports, func(name string) bool { _, ok := after.Host(name); return ok })
	}
	catalog := func(inv *compile.Inventory, h *compile.Host, facts map[string]any) (map[string]string, error) {
		in := compile.Input{Manifest: s.Manifest, Host: h, Inventory: inv, Facts: facts, Extra: s.Extra, Prune: s.Prune, NoExports: s.Exports == "",
			Exports: exported, SecretPlaceholders: true}
		cat, err := compile.Compile(in)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, r := range cat.Resources {
			b, _ := json.Marshal(r)
			out[r.ID()] = string(b)
		}
		return out, nil
	}
	var names []string
	seen := map[string]bool{}
	for _, inv := range []*compile.Inventory{before, after} {
		for _, h := range inv.Hosts {
			if !seen[h.Name] {
				seen[h.Name] = true
				names = append(names, h.Name)
			}
		}
	}
	out := []HostEffect{}
	checked := 0
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		e := HostEffect{Host: name, Added: []string{}, Removed: []string{}, Changed: []string{}}
		hb, wasThere := before.Host(name)
		ha, isThere := after.Host(name)
		e.New, e.Gone = !wasThere, !isThere
		facts, known := s.lastFacts(name)
		var was, is map[string]string
		var errWas, errIs error
		if wasThere {
			was, errWas = catalog(before, hb, facts)
		}
		if isThere {
			is, errIs = catalog(after, ha, facts)
		}
		checked++
		switch {
		case e.Gone:
			e.Note = "leaves the inventory: it gets no configuration any more, and what it has stays as it is"
		case errIs != nil && (errWas != nil || !wasThere) && (errWas != nil || !known):
			// It could not be worked out before the change either, or the
			// host is new and has told nothing about itself yet: not
			// something the change did.
			if !e.New && sameGroups(hb, ha) {
				continue
			}
			e.Note = "what this means for the host shows at its next run"
			if !known {
				e.Note = "has not checked in yet: what it gets shows at its first run"
			}
		case errIs != nil:
			e.Error = errIs.Error()
		case errWas != nil:
			e.Note = "its configuration could not be worked out before this change, and can with it"
		}
		for id, v := range is {
			if old, had := was[id]; !had {
				e.Added = append(e.Added, id)
			} else if old != v {
				e.Changed = append(e.Changed, id)
			}
		}
		if errIs == nil && isThere {
			for id := range was {
				if _, has := is[id]; !has {
					e.Removed = append(e.Removed, id)
				}
			}
		}
		sort.Strings(e.Added)
		sort.Strings(e.Removed)
		sort.Strings(e.Changed)
		if len(e.Added)+len(e.Removed)+len(e.Changed) == 0 && e.Error == "" && e.Note == "" && !e.New {
			continue
		}
		out = append(out, e)
	}
	return out, checked
}

func sameGroups(a, b *compile.Host) bool {
	return a != nil && b != nil && strings.Join(a.Groups, ",") == strings.Join(b.Groups, ",") && strings.Join(a.Modules, ",") == strings.Join(b.Modules, ",")
}
