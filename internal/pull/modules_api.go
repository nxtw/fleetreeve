package pull

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"

	"github.com/nxtw/fleetreeve/internal/compile"
	"gopkg.in/yaml.v3"
)

// The API for the modules installed in the project: what each is, where
// it came from, which hosts use it, and its settings - their defaults,
// and where the project sets them to something else, for which hosts.
// It reads; installing and updating modules stays with `fleetreeve
// module` on the server.

// ModulesResponse is the answer of GET /v1/modules.
type ModulesResponse struct {
	Modules []ModuleDetail `json:"modules"`
	// Hosts counts the hosts that were looked at; Unknown names those
	// whose configuration could not be worked out (not checked in yet).
	Hosts   int      `json:"hosts"`
	Unknown []string `json:"unknown"`
}

// ModuleDetail is one installed module.
type ModuleDetail struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	// Source, Pinned and Commit say where it was fetched from and what
	// exactly, from modules.lock; empty for a module that was put in
	// the project by hand.
	Source   string          `json:"source,omitempty"`
	Pinned   string          `json:"pinned,omitempty"`
	Commit   string          `json:"commit,omitempty"`
	Roles    []string        `json:"roles"`
	Types    []ModuleTypeDoc `json:"types"`
	Settings []ModuleSetting `json:"settings"`
	UsedBy   []ModuleUse     `json:"used_by"`
}

// ModuleTypeDoc is a resource type a module brings.
type ModuleTypeDoc struct {
	Name        string           `json:"name"`
	Kind        string           `json:"kind"` // script or composite
	Description string           `json:"description,omitempty"`
	Params      []ModuleParamDoc `json:"params"`
	// Hosts are the hosts whose configuration uses the type.
	Hosts []string `json:"hosts"`
}

// ModuleParamDoc is a parameter of such a type.
type ModuleParamDoc struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required,omitempty"`
	Default     any    `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// ModuleSetting is a variable of a module.
type ModuleSetting struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Default     any    `json:"default"`
	// Set lists where the project gives it another value than the
	// module's, as it is written there, and the hosts that get it.
	Set []SettingValue `json:"set"`
}

// SettingValue is a value a setting has for some hosts, and what sets it.
type SettingValue struct {
	Where string   `json:"where"` // "data/groups/web.yaml", "inventory group web", ...
	Value any      `json:"value"`
	Hosts []string `json:"hosts"`
}

// ModuleUse is a host that has a module, and what gives it.
type ModuleUse struct {
	Host   string `json:"host"`
	Role   string `json:"role"`
	From   string `json:"from"`
	Direct bool   `json:"direct"`
}

func (s *Server) getModules(w http.ResponseWriter, r *http.Request) {
	// Values of variables are shown, as they are written: the token for
	// the inventory, which shows those too, or the admin token.
	if !s.mayManageInventory(w, r) {
		return
	}
	inv, err := compile.LoadInventory(s.Inventory)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	MergeHosts(inv, s.Hosts)
	mods, err := compile.LoadModules(compile.ModulePath(s.Manifest))
	if err != nil {
		apiError(w, "modules: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// What was fetched, by name.
	var lock struct {
		Modules []struct{ Name, Source, Version, Commit string } `yaml:"modules"`
	}
	if abs, err := filepath.Abs(s.Manifest); err == nil {
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(abs), "modules.lock")); err == nil {
			yaml.Unmarshal(b, &lock)
		}
	}
	res := ModulesResponse{Modules: []ModuleDetail{}, Unknown: []string{}}
	uses := map[string][]ModuleUse{}
	typeHosts := map[string][]string{}
	type valueAt struct {
		where string
		value any
		hosts []string
	}
	set := map[string]map[string]*valueAt{} // variable -> where and value -> hosts
	var exported []compile.Exported
	if s.Exports != "" {
		exported, _ = compile.LoadExports(s.Exports, func(name string) bool { _, ok := inv.Host(name); return ok })
	}
	if len(inv.Hosts) <= 500 { // two compilations a host: not for thousands
		for _, h := range inv.Hosts {
			if r.Context().Err() != nil {
				break
			}
			res.Hosts++
			facts, _ := s.lastFacts(h.Name)
			in := compile.Input{Manifest: s.Manifest, Host: h, Inventory: inv, Facts: facts, Extra: s.Extra, NoExports: s.Exports == "", Exports: exported, SecretPlaceholders: true}
			included, types, err := compile.ModuleUse(in)
			if err != nil {
				res.Unknown = append(res.Unknown, h.Name)
				continue
			}
			for _, t := range types {
				typeHosts[t] = append(typeHosts[t], h.Name)
			}
			for _, m := range included {
				uses[m.Module] = append(uses[m.Module], ModuleUse{Host: h.Name, Role: m.Role, From: m.From, Direct: m.Direct})
			}
			ex, err := compile.Explain(in)
			if err != nil {
				continue
			}
			for name, sources := range ex.Sources {
				if len(sources) == 0 {
					continue
				}
				// The last one is the one that counts.
				top := sources[len(sources)-1]
				b, _ := json.Marshal(top.Value)
				key := top.Source + "\x00" + string(b)
				if set[name] == nil {
					set[name] = map[string]*valueAt{}
				}
				if set[name][key] == nil {
					set[name][key] = &valueAt{where: top.Source, value: top.Value}
				}
				set[name][key].hosts = append(set[name][key].hosts, h.Name)
			}
		}
	}
	for _, m := range mods {
		d := ModuleDetail{Name: m.Name, Version: m.Version, Description: m.Description, Roles: append([]string{}, m.Roles...),
			Types: []ModuleTypeDoc{}, Settings: []ModuleSetting{}, UsedBy: uses[m.Name]}
		if d.UsedBy == nil {
			d.UsedBy = []ModuleUse{}
		}
		sort.Strings(d.Roles)
		for _, l := range lock.Modules {
			if l.Name == m.Name {
				d.Source, d.Pinned, d.Commit = l.Source, l.Version, l.Commit
			}
		}
		for _, t := range m.Types {
			td := ModuleTypeDoc{Name: t.Name, Kind: t.Kind(), Description: t.Doc, Params: []ModuleParamDoc{}, Hosts: typeHosts[t.Name]}
			if td.Hosts == nil {
				td.Hosts = []string{}
			}
			for name, p := range t.Params {
				typ := p.Type
				if typ == "" {
					typ = "string"
				}
				td.Params = append(td.Params, ModuleParamDoc{Name: name, Type: typ, Required: p.Required, Default: p.Default, Description: p.Doc})
			}
			sort.Slice(td.Params, func(a, b int) bool { return td.Params[a].Name < td.Params[b].Name })
			d.Types = append(d.Types, td)
		}
		sort.Slice(d.Types, func(a, b int) bool { return d.Types[a].Name < d.Types[b].Name })
		docs := m.SettingDocs()
		has := map[string]bool{}
		for _, u := range d.UsedBy {
			has[u.Host] = true
		}
		for name, def := range m.Vars {
			st := ModuleSetting{Name: name, Description: docs[name], Default: def, Set: []SettingValue{}}
			for _, v := range set[name] {
				// For the hosts that have the module: to the others the
				// value means nothing. A module nobody has shows them all.
				hosts := []string{}
				for _, h := range v.hosts {
					if len(d.UsedBy) == 0 || has[h] {
						hosts = append(hosts, h)
					}
				}
				if len(hosts) == 0 {
					continue
				}
				sort.Strings(hosts)
				st.Set = append(st.Set, SettingValue{Where: v.where, Value: v.value, Hosts: hosts})
			}
			sort.Slice(st.Set, func(a, b int) bool { return st.Set[a].Where < st.Set[b].Where })
			d.Settings = append(d.Settings, st)
		}
		sort.Slice(d.Settings, func(a, b int) bool { return d.Settings[a].Name < d.Settings[b].Name })
		res.Modules = append(res.Modules, d)
	}
	sort.Slice(res.Modules, func(a, b int) bool { return res.Modules[a].Name < res.Modules[b].Name })
	writeJSON(w, http.StatusOK, res)
}
