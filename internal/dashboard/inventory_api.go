package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/nxtw/fleetreeve/internal/compile"
	"github.com/nxtw/fleetreeve/internal/pull"
)

// The inventory in the console: admins see it as it is written and
// change it - groups, their hosts, modules and variables. The server
// makes the change in the inventory file, after showing what it means
// for each host.

func (d *Dashboard) inventoryOK(w http.ResponseWriter, r *http.Request) (User, bool) {
	u, ok := d.identify(r)
	if d.Demo && d.Users == nil { // generated data, nobody to sign in
		u, ok = User{Name: "demo", Role: RoleAdmin}, true
	}
	switch {
	case !ok || u.Role != RoleAdmin:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "the inventory is for the admin role"})
	case r.Method != http.MethodGet && r.Header.Get("X-Fleetreeve-Console") != "1":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "request refused: it did not come from the console"})
	case !d.Source.CanInventory():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this console was not given the means to change the inventory (FLEETREEVE_INVENTORY_TOKEN); `sudo fleetreeve setup -console-inventory` on the server sets that up"})
	default:
		return u, true
	}
	return User{}, false
}

func (d *Dashboard) canInventory(r *http.Request) bool {
	if d.Demo && d.Users == nil {
		return true
	}
	u, ok := d.identify(r)
	return ok && u.Role == RoleAdmin && d.Source.CanInventory()
}

func (d *Dashboard) getInventory(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.inventoryOK(w, r); !ok {
		return
	}
	b, err := d.Source.Inventory(r.Context(), http.MethodGet, nil)
	passOn(w, b, err)
}

// getModules: the installed modules, their settings and who has them.
// It shows values of variables, as the inventory does, and is for the
// same people.
func (d *Dashboard) getModules(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.inventoryOK(w, r); !ok {
		return
	}
	b, err := d.Source.Modules(r.Context())
	passOn(w, b, err)
}

func (d *Dashboard) changeInventory(w http.ResponseWriter, r *http.Request) {
	u, ok := d.inventoryOK(w, r)
	if !ok {
		return
	}
	var req pull.InventoryRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		fail(w, errors.New("the request could not be read"))
		return
	}
	if len(req.Changes) == 0 {
		fail(w, errors.New("nothing was changed"))
		return
	}
	req.By = u.Name + " (console)"
	b, err := d.Source.Inventory(r.Context(), http.MethodPost, req)
	if err == nil && !req.DryRun {
		d.Log.Info("inventory changed through the console", "by", u.Name, "changes", len(req.Changes), "remote", r.RemoteAddr)
	}
	passOn(w, b, err)
}

// demoInventory stands in for a server's inventory file: changes are made
// to it as they would be to a file, and are gone when the console stops.
var demoInventory = struct {
	mu   sync.Mutex
	text []byte
	n    int
}{}

func (d demoSource) Inventory(_ context.Context, method string, body any) ([]byte, error) {
	demoInventory.mu.Lock()
	defer demoInventory.mu.Unlock()
	if demoInventory.text == nil {
		demoInventory.text = demoInventoryText()
	}
	version := func() string { return "demo-" + string(rune('a'+demoInventory.n%26)) }
	if method == http.MethodGet {
		inv, err := compile.ParseInventory("inventory.yaml", demoInventory.text)
		if err != nil {
			return nil, err
		}
		has := map[string][]compile.IncludedModule{}
		for _, h := range inv.Hosts {
			// Generated data has one module every host gets by its manifest.
			list := []compile.IncludedModule{{Module: "acme.node_exporter", Role: "main", From: "site.yaml:12", Direct: true}}
			for _, m := range inv.HostModules(h) {
				name, role := m.Split()
				if role == "" {
					role = "main"
				}
				if name != "acme.node_exporter" || role != "main" {
					list = append(list, compile.IncludedModule{Module: name, Role: role, From: "inventory, " + m.From, Direct: true, Inventory: true})
				}
			}
			has[h.Name] = list
		}
		return json.Marshal(pull.InventoryResponse{InventoryView: inv.View(), Version: version(), Writable: true, Registered: []pull.HostEntry{}, HostModules: has,
			Modules: []pull.ModuleInfo{
				{Name: "acme.nginx", Version: "2.1.0", Description: "nginx as a web server or a proxy.", Roles: []string{"main", "tls"}, Settings: map[string]any{"nginx_worker_connections": 1024, "nginx_server_tokens": false}},
				{Name: "acme.node_exporter", Version: "1.4.2", Description: "Metrics of the host, for Prometheus.", Roles: []string{"main"}, Settings: map[string]any{"node_exporter_listen": ":9100"}},
				{Name: "acme.postgresql", Version: "3.0.1", Description: "A PostgreSQL server.", Roles: []string{"main"}, Settings: map[string]any{"postgresql_version": 16, "postgresql_listen": "localhost"}},
			}})
	}
	req, _ := body.(pull.InventoryRequest)
	if req.Version != version() {
		return nil, errors.New("the inventory has changed since you read it; look at it again and make the change anew")
	}
	before, _ := compile.ParseInventory("inventory.yaml", demoInventory.text)
	edited, err := compile.EditInventory(demoInventory.text, req.Changes)
	if err != nil {
		return nil, err
	}
	after, err := compile.ParseInventory("inventory.yaml", edited)
	if err != nil {
		return nil, err
	}
	// Generated data has no catalogs to compare: say which hosts change
	// groups or modules, which is what decides the rest.
	res := pull.InventoryResult{Status: "preview", Version: version(), Hosts: []pull.HostEffect{}}
	seen := map[string]bool{}
	for _, inv := range []*compile.Inventory{before, after} {
		for _, h := range inv.Hosts {
			if seen[h.Name] {
				continue
			}
			seen[h.Name] = true
			res.Checked++
			was, _ := before.Host(h.Name)
			is, _ := after.Host(h.Name)
			e := pull.HostEffect{Host: h.Name, New: was == nil, Gone: is == nil, Added: []string{}, Removed: []string{}, Changed: []string{}}
			var a, b []compile.ModuleFrom
			if was != nil {
				a = before.HostModules(was)
			}
			if is != nil {
				b = after.HostModules(is)
			}
			has := func(l []compile.ModuleFrom, m string) bool {
				for _, x := range l {
					if x.Module == m {
						return true
					}
				}
				return false
			}
			for _, m := range b {
				if !has(a, m.Module) {
					e.Added = append(e.Added, "module "+m.Module)
				}
			}
			for _, m := range a {
				if !has(b, m.Module) && is != nil {
					e.Removed = append(e.Removed, "module "+m.Module)
				}
			}
			if len(e.Added)+len(e.Removed) > 0 || e.New || e.Gone {
				res.Hosts = append(res.Hosts, e)
			}
		}
	}
	if !req.DryRun {
		demoInventory.text = edited
		demoInventory.n++
		res.Status, res.Version = "saved", version()
	}
	return json.Marshal(res)
}

func demoInventoryText() []byte {
	groups := map[string][]string{}
	var order []string
	text := "# The demonstration's inventory. Changes are kept until the console stops.\ngroups:\n"
	fleet := demoFleet()
	for _, h := range fleet {
		for _, g := range h.groups {
			if _, ok := groups[g]; !ok {
				order = append(order, g)
			}
			groups[g] = append(groups[g], h.name)
		}
	}
	for _, g := range order {
		text += "  " + g + ":\n    hosts:\n"
		for _, h := range groups[g] {
			text += "      - " + h + "\n"
		}
	}
	text += "\nhosts:\n"
	for _, h := range fleet {
		text += "  " + h.name + ":\n"
	}
	return []byte(text)
}

// Modules of the demonstration: the three its inventory offers.
func (d demoSource) Modules(_ context.Context) ([]byte, error) {
	var web, db, all []pull.ModuleUse
	for _, h := range demoFleet() {
		all = append(all, pull.ModuleUse{Host: h.name, Role: "main", From: "site.yaml:12", Direct: true})
		for _, g := range h.groups {
			switch g {
			case "web":
				web = append(web, pull.ModuleUse{Host: h.name, Role: "main", From: "inventory, group web", Direct: true})
			case "db":
				db = append(db, pull.ModuleUse{Host: h.name, Role: "main", From: "inventory, group db", Direct: true})
			}
		}
	}
	hosts := func(u []pull.ModuleUse, n int) []string {
		out := []string{}
		for i := 0; i < len(u) && i < n; i++ {
			out = append(out, u[i].Host)
		}
		return out
	}
	return json.Marshal(pull.ModulesResponse{Hosts: len(all), Unknown: []string{}, Modules: []pull.ModuleDetail{
		{Name: "acme.nginx", Version: "2.1.0", Description: "nginx as a web server or a proxy.", Source: "https://git.example.com/acme/modules.git", Pinned: "v2.1.0", Commit: "4f1c2aa90b7d", Roles: []string{"main", "tls"},
			Types: []pull.ModuleTypeDoc{{Name: "acme.nginx.vhost", Kind: "composite", Description: "A site nginx serves.", Params: []pull.ModuleParamDoc{
				{Name: "root", Type: "string", Required: true, Description: "The directory it serves."},
				{Name: "port", Type: "int", Default: 80, Description: "The port it listens on."}}}},
			Settings: []pull.ModuleSetting{
				{Name: "nginx_server_tokens", Description: "say which nginx this is in answers and error pages", Default: false, Set: []pull.SettingValue{}},
				{Name: "nginx_worker_connections", Description: "connections a worker handles at a time", Default: 1024, Set: []pull.SettingValue{
					{Where: "data/groups/web.yaml", Value: 4096, Hosts: hosts(web, len(web))}}}},
			UsedBy: web},
		{Name: "acme.node_exporter", Version: "1.4.2", Description: "Metrics of the host, for Prometheus.", Source: "https://git.example.com/acme/modules.git", Pinned: "v1.4.2", Commit: "9be03d1175c2", Roles: []string{"main"},
			Types: []pull.ModuleTypeDoc{}, Settings: []pull.ModuleSetting{
				{Name: "node_exporter_listen", Description: "address and port it answers on", Default: ":9100", Set: []pull.SettingValue{
					{Where: "data/hosts/" + all[0].Host + ".yaml", Value: "127.0.0.1:9100", Hosts: hosts(all, 1)}}}},
			UsedBy: all},
		{Name: "acme.postgresql", Version: "3.0.1", Description: "A PostgreSQL server.", Source: "https://git.example.com/acme/modules.git", Pinned: "v3.0.1", Commit: "c07aa4e2d913", Roles: []string{"main"},
			Types: []pull.ModuleTypeDoc{{Name: "acme.postgresql.database", Kind: "script", Description: "A database.", Params: []pull.ModuleParamDoc{
				{Name: "owner", Type: "string", Description: "The role that owns it."}}}},
			Settings: []pull.ModuleSetting{
				{Name: "postgresql_listen", Description: "addresses it listens on", Default: "localhost", Set: []pull.SettingValue{}},
				{Name: "postgresql_version", Description: "the major version to install", Default: 16, Set: []pull.SettingValue{}}},
			UsedBy: []pull.ModuleUse{}},
	}})
}
