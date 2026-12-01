package pull

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// The inventory is read and changed through the API: a change is shown
// per host before it is made, made in the file itself, and logged.
func TestInventoryAPI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("modules/acme.motd/module.yaml", "name: acme.motd\nversion: 1.0.0\ndescription: A message.\nvars:\n  motd_text: hello\n")
	write("modules/acme.motd/roles/main.yaml", "resources:\n  - file: /etc/motd\n    content: \"{{ .motd_text }}\"\n")
	write("site.yaml", "resources:\n  - line: \"backend {{ .host.name }}\"\n    path: /etc/backends\n    line: \"server {{ .host.name }}\"\n    export: backends\n  - file: /etc/site\n    content: \"{{ .facts.os.family }}\"\n  - file: /etc/web\n    content: x\n    when: host.groups has \"web\"\n")
	const start = "# Who is who.\ngroups:\n  web:\n    hosts: [a.example.com]   # the first\n\nhosts:\n  a.example.com:\n  b.example.com:\n"
	write("inv.yaml", start)
	secret := []byte(strings.Repeat("s", 40))
	logged := &bytes.Buffer{}
	s := &Server{Manifest: filepath.Join(dir, "site.yaml"), Inventory: filepath.Join(dir, "inv.yaml"), Secret: secret,
		Exports: filepath.Join(dir, "data", "exports"), Reports: filepath.Join(dir, "data", "reports"), History: filepath.Join(dir, "data", "history"), Log: slog.New(slog.NewTextHandler(logged, nil))}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	do := func(method, path, role string, body any, into any) int {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
		if role != "" {
			req.Header.Set("Authorization", "Bearer "+APIToken(secret, role))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if into != nil {
			if err := json.Unmarshal(out, into); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, out)
			}
		}
		return resp.StatusCode
	}
	for _, role := range []string{"", "read", "operator", "secrets"} {
		if code := do("GET", "/v1/inventory", role, nil, nil); code != http.StatusUnauthorized {
			t.Errorf("GET with the %q token: %d", role, code)
		}
	}
	// The hosts have checked in before: the server knows their facts.
	for _, h := range []string{"a.example.com", "b.example.com"} {
		s.keepFacts(h, map[string]any{"os": map[string]any{"family": "redhat"}})
	}
	var inv InventoryResponse
	if code := do("GET", "/v1/inventory", "inventory", nil, &inv); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	if !inv.Writable || len(inv.Groups) != 1 || len(inv.Hosts) != 2 || len(inv.Modules) != 1 || inv.Modules[0].Roles[0] != "main" || inv.Modules[0].Settings["motd_text"] != "hello" {
		t.Fatalf("inventory: %+v", inv)
	}
	if len(inv.HostModules) != 2 || len(inv.HostModules["a.example.com"]) != 0 {
		t.Errorf("modules the hosts have: %+v", inv.HostModules)
	}
	strs := func(s ...string) *[]string { return &s }
	change := InventoryRequest{Version: inv.Version, DryRun: true, By: "ann (console)", Changes: []compile.InventoryChange{
		{Kind: "group", Name: "web", Hosts: strs("b.example.com"), Modules: strs("acme.motd")},
	}}
	var res InventoryResult
	if code := do("POST", "/v1/inventory", "inventory", change, &res); code != 200 || res.Status != "preview" {
		t.Fatalf("preview: %d %+v", code, res)
	}
	effect := map[string]HostEffect{}
	for _, e := range res.Hosts {
		effect[e.Host] = e
	}
	if a, b := effect["a.example.com"], effect["b.example.com"]; strings.Join(a.Removed, " ") != "file[/etc/web]" || len(a.Added) != 0 ||
		strings.Join(b.Added, " ") != "file[/etc/motd] file[/etc/web]" || len(b.Removed) != 0 {
		t.Errorf("effects: %+v", res.Hosts)
	}
	if b, _ := os.ReadFile(s.Inventory); string(b) != start {
		t.Fatal("a preview wrote the file")
	}
	// For real; a second change against the old version is refused.
	change.DryRun = false
	if code := do("POST", "/v1/inventory", "inventory", change, &res); code != 200 || res.Status != "saved" || res.Version == inv.Version {
		t.Fatalf("save: %d %+v", code, res)
	}
	got, _ := os.ReadFile(s.Inventory)
	if want := "# Who is who.\ngroups:\n  web:\n    hosts: [b.example.com] # the first\n    modules: [acme.motd]\n\nhosts:\n  a.example.com:\n  b.example.com:\n"; string(got) != want {
		t.Errorf("the file:\n%s", got)
	}
	do("GET", "/v1/inventory", "inventory", nil, &inv)
	if m := inv.HostModules["b.example.com"]; len(m) != 1 || m[0].Module != "acme.motd" || m[0].From != "inventory, group web" || !m[0].Inventory {
		t.Errorf("modules of b after the change: %+v", inv.HostModules)
	}
	if code := do("POST", "/v1/inventory", "inventory", change, nil); code != http.StatusConflict {
		t.Errorf("a change against an old version: %d", code)
	}
	if kept, _ := filepath.Glob(filepath.Join(dir, "data", "inventory-before", "*.yaml")); len(kept) != 1 {
		t.Errorf("the inventory as it was is not kept: %v", kept)
	}
	if h, _ := os.ReadFile(filepath.Join(dir, "data", "history", "events.jsonl")); !strings.Contains(string(h), `"kind":"inventory"`) || !strings.Contains(string(h), "ann (console)") {
		files, _ := filepath.Glob(filepath.Join(dir, "data", "history", "*"))
		var all []byte
		for _, f := range files {
			b, _ := os.ReadFile(f)
			all = append(all, b...)
		}
		if !strings.Contains(string(all), `"kind":"inventory"`) || !strings.Contains(string(all), "ann (console)") {
			t.Errorf("the change is not in the history: %s", all)
		}
	}
	// A change that leaves a host without a configuration is not saved.
	bad := InventoryRequest{Version: res.Version, Changes: []compile.InventoryChange{{Kind: "group", Name: "web", Modules: strs("acme.nothere")}}}
	var failed map[string]string
	if code := do("POST", "/v1/inventory", "inventory", bad, &failed); code != http.StatusUnprocessableEntity || !strings.Contains(failed["error"], "b.example.com") {
		t.Errorf("a module that is not there: %d %v", code, failed)
	}
	// A file the server may not write: it says so, and how to change that.
	os.Chmod(s.Inventory, 0o444)
	if os.Getuid() != 0 {
		do("GET", "/v1/inventory", "admin", nil, &inv)
		if inv.Writable || !strings.Contains(inv.Reason, "setup") {
			t.Errorf("a read-only file: %+v", inv.Reason)
		}
		ok := InventoryRequest{Version: res.Version, Changes: []compile.InventoryChange{{Kind: "host", Name: "c.example.com"}}}
		if code := do("POST", "/v1/inventory", "inventory", ok, nil); code != http.StatusConflict {
			t.Errorf("writing a read-only file: %d", code)
		}
		ok.DryRun = true
		if code := do("POST", "/v1/inventory", "inventory", ok, &res); code != 200 || len(res.Hosts) != 1 || !res.Hosts[0].New {
			t.Errorf("a preview with a read-only file: %d %+v", code, res)
		}
	}
}
