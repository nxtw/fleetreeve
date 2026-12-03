package compile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A module says what it connects to; with both modules in use the
// connection is there, with nothing set, and the project can turn it off
// for all hosts or for one.
func TestConnections(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inventory := func(extra, hostVars string) {
		write("inventory.yaml", extra+`groups:
  all_agents: {hosts: [web1.example.com, web2.example.com, mon1.example.com], modules: [acme.agent]}
  monitoring: {hosts: [mon1.example.com], modules: [acme.server]}
  other: {hosts: [db1.example.com]}
hosts:
  web1.example.com: {address: 10.0.0.11`+hostVars+`}
  web2.example.com: {address: 10.0.0.12}
  mon1.example.com: {address: 10.0.0.1}
  db1.example.com: {address: 10.0.0.2}
`)
	}
	inventory("", "")
	write("modules/acme.agent/module.yaml", "name: acme.agent\nversion: 1.0.0\ndescription: An agent.\nconnections:\n  metrics:\n    to: acme.server\n    description: The server reads this host's metrics\n")
	write("modules/acme.agent/roles/main.yaml", "resources:\n  - file: \"/etc/targets.d/{{ .host.name }}.yaml\"\n    content: \"{{ .host.address }}\\n\"\n    connect: metrics\n")
	write("modules/acme.server/module.yaml", "name: acme.server\nversion: 1.0.0\ndescription: A server.\n")
	write("modules/acme.server/roles/main.yaml", "resources:\n  - collect: file\n    connected: true\n")
	// A collect in the project's own manifest, without a tag, takes every
	// exported file - but not what modules connect to each other.
	write("site.yaml", "resources:\n  - collect: file\n    when: host.groups has \"other\"\n")

	var all []Exported
	for _, h := range []string{"web1.example.com", "web2.example.com", "mon1.example.com"} {
		_, exports, err := compileWith(t, dir, h, nil, false)
		if err != nil {
			t.Fatalf("%s: %v", h, err)
		}
		if len(exports) != 1 || exports[0].To != "acme.server" || exports[0].Connection != "acme.agent/metrics" || exports[0].Tag != "" {
			t.Fatalf("%s exports %+v", h, exports)
		}
		all = append(all, exports...)
	}
	inv, _ := LoadInventory(filepath.Join(dir, "inventory.yaml"))
	hosts, _ := inv.Select("mon1.example.com")
	cat, _, collected, err := CompileShared(Input{Manifest: filepath.Join(dir, "site.yaml"), Host: hosts[0], Inventory: inv, Exports: all})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Resources) != 3 || has(cat, "file[/etc/targets.d/web1.example.com.yaml]") == nil {
		t.Errorf("the server's catalog: %d resources", len(cat.Resources))
	}
	if len(collected) != 1 || collected[0].Module != "acme.server" || len(collected[0].Took) != 3 {
		t.Errorf("what the server collected: %+v", collected)
	}
	if cat, _, err := compileWith(t, dir, "db1.example.com", all, false); err != nil || len(cat.Resources) != 0 {
		t.Errorf("a collect without a tag took what was connected to a module: %v, %v", cat, err)
	}

	// Off for one host, in its own variables.
	inventory("", ", vars: {connections_off: [acme.agent/metrics]}")
	if _, exports, err := compileWith(t, dir, "web1.example.com", nil, false); err != nil || len(exports) != 0 {
		t.Errorf("web1 with the connection off exports %v (%v)", exports, err)
	}
	if _, exports, _ := compileWith(t, dir, "web2.example.com", nil, false); len(exports) != 1 {
		t.Errorf("web2 lost its connection with web1's: %v", exports)
	}
	// Off for everyone, in the inventory's variables; a host's own list adds to it.
	inventory("vars: {connections_off: [acme.agent/metrics]}\n", ", vars: {connections_off: [acme.other/thing]}")
	for _, h := range []string{"web1.example.com", "web2.example.com"} {
		if _, exports, err := compileWith(t, dir, h, nil, false); err != nil || len(exports) != 0 {
			t.Errorf("%s exports %v with the connection off for all (%v)", h, exports, err)
		}
	}
	inv, _ = LoadInventory(filepath.Join(dir, "inventory.yaml"))
	h, _ := inv.Host("web1.example.com")
	if got := strings.Join(inv.ConnectionsOff(h), " "); got != "acme.agent/metrics acme.other/thing" {
		t.Errorf("what is off for web1: %q", got)
	}

	// Mistakes say what to do.
	inventory("", "")
	write("modules/acme.agent/roles/main.yaml", "resources:\n  - file: /etc/x\n    content: x\n    connect: nothere\n")
	if _, _, err := compileWith(t, dir, "web1.example.com", nil, false); err == nil || !strings.Contains(err.Error(), "it has: metrics") {
		t.Errorf("an unknown connection: %v", err)
	}
	write("modules/acme.agent/roles/main.yaml", "resources: []\n")
	write("site.yaml", "resources:\n  - file: /etc/x\n    content: x\n    connect: metrics\n")
	if _, _, err := compileWith(t, dir, "db1.example.com", nil, false); err == nil || !strings.Contains(err.Error(), "use export with a tag") {
		t.Errorf("connect outside a module: %v", err)
	}
	write("site.yaml", "resources: []\n")
	write("modules/acme.agent/module.yaml", "name: acme.agent\nversion: 1.0.0\nconnections:\n  metrics:\n    to: acme.server\n")
	if _, _, err := compileWith(t, dir, "web1.example.com", nil, false); err == nil || !strings.Contains(err.Error(), "needs a description") {
		t.Errorf("a connection without a description: %v", err)
	}
}
