package compile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A group or a host of the inventory names modules, and its hosts get
// them as if the manifest included them.
func TestInventoryModules(t *testing.T) {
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
	write("modules/acme.motd/roles/issue.yaml", "resources:\n  - file: /etc/issue\n    content: x\n")
	write("site.yaml", "resources:\n  - file: /etc/site\n    content: x\n")
	write("inventory.yaml", `groups:
  web:
    hosts: [a.example.com]
    modules: [acme.motd]
    vars: {motd_text: from the group}
hosts:
  a.example.com:
    modules: [acme.motd/issue, acme.motd]
  b.example.com:
`)
	inv, err := LoadInventory(filepath.Join(dir, "inventory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ids := func(host string) string {
		t.Helper()
		h, _ := inv.Host(host)
		cat, err := Compile(Input{Manifest: filepath.Join(dir, "site.yaml"), Host: h, Inventory: inv})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range cat.Resources {
			out = append(out, r.ID())
			if r.ID() == "file[/etc/motd]" && r.Attrs["content"] != "from the group" {
				t.Errorf("the group's variable did not reach the module: %v", r.Attrs["content"])
			}
		}
		return strings.Join(out, " ")
	}
	if got := ids("a.example.com"); got != "file[/etc/motd] file[/etc/issue] file[/etc/site]" {
		t.Errorf("a: %s", got)
	}
	if got := ids("b.example.com"); got != "file[/etc/site]" {
		t.Errorf("b: %s", got)
	}
	// A module that is not installed is named with where it was asked for.
	write("inventory.yaml", "groups:\n  web:\n    hosts: [a.example.com]\n    modules: [acme.nothere]\n")
	inv, _ = LoadInventory(filepath.Join(dir, "inventory.yaml"))
	h, _ := inv.Host("a.example.com")
	if _, err := Compile(Input{Manifest: filepath.Join(dir, "site.yaml"), Host: h, Inventory: inv}); err == nil || !strings.Contains(err.Error(), "inventory, group web") {
		t.Errorf("a module that is not there: %v", err)
	}
	for _, bad := range []string{"defaults:\n  modules: [acme.motd]\nhosts:\n  a.example.com:\n", "hosts:\n  a.example.com:\n    modules: [\"../x\"]\n"} {
		write("inventory.yaml", bad)
		if _, err := LoadInventory(filepath.Join(dir, "inventory.yaml")); err == nil {
			t.Errorf("accepted:\n%s", bad)
		}
	}
}
