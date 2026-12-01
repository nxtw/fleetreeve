package compile

import (
	"strings"
	"testing"
)

const editable = `# The hosts.
defaults:
  user: fleetreeve             # the server's own user
  become: true

groups:
  docker:
    hosts: [b.example.com]
  # Hosts that get the base.
  base:
    hosts: [a.example.com, b.example.com]   # both
    vars:
      # how often
      interval: 30   # minutes
      zone: UTC
  # The monitoring host.
  monitoring:
    hosts: [b.example.com]

hosts:
  a.example.com:
    address: 192.0.2.70
  b.example.com:
`

func strs(s ...string) *[]string { return &s }

func TestEditInventory(t *testing.T) {
	edit := func(text string, c ...InventoryChange) string {
		t.Helper()
		out, err := EditInventory([]byte(text), c)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	// A host joins a group: one line changes, the rest is as written.
	got := edit(editable, InventoryChange{Kind: "group", Name: "monitoring", Hosts: strs("b.example.com", "a.example.com")})
	want := strings.Replace(editable, "  monitoring:\n    hosts: [b.example.com]\n", "  monitoring:\n    hosts: [b.example.com, a.example.com]\n", 1)
	if got != want {
		t.Errorf("member added:\n%s", got)
	}
	// Modules on a group, and a comment on its line is kept.
	got = edit(editable, InventoryChange{Kind: "group", Name: "base", Modules: strs("acme.ntp", "acme.nginx/tls")})
	for _, s := range []string{"    hosts: [a.example.com, b.example.com] # both\n", "    modules: [acme.ntp, acme.nginx/tls]\n", "      # how often\n      interval: 30 # minutes\n", "  # Hosts that get the base.\n  base:\n", "  # The monitoring host.\n  monitoring:\n"} {
		if !strings.Contains(got, s) {
			t.Errorf("modules on a group: no %q in\n%s", s, got)
		}
	}
	inv, err := ParseInventory("t", []byte(got))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := inv.Host("a.example.com")
	if m := inv.HostModules(a); len(m) != 2 || m[1].Module != "acme.nginx/tls" || m[0].From != "group base" {
		t.Errorf("modules of a host: %v", m)
	}
	// A new group goes below the last one; a new host below the last host.
	got = edit(editable, InventoryChange{Kind: "group", Name: "web", Hosts: strs("c.example.com")},
		InventoryChange{Kind: "host", Name: "c.example.com", Address: ptr("192.0.2.9")})
	if !strings.Contains(got, "  monitoring:\n    hosts: [b.example.com]\n  web:\n    hosts: [c.example.com]\n\nhosts:\n") ||
		!strings.HasSuffix(got, "  b.example.com:\n  c.example.com:\n    address: 192.0.2.9\n") {
		t.Errorf("new group and host:\n%s", got)
	}
	// A group goes, with the comment above it; a host goes from its groups too.
	got = edit(editable, InventoryChange{Kind: "group", Name: "base", Remove: true})
	if strings.Contains(got, "base") || !strings.Contains(got, "    hosts: [b.example.com]\n  # The monitoring host.\n  monitoring:") {
		t.Errorf("group removed:\n%s", got)
	}
	got = edit(editable, InventoryChange{Kind: "host", Name: "a.example.com", Remove: true})
	if strings.Contains(got, "a.example.com") || !strings.Contains(got, "hosts:\n  b.example.com:\n") || !strings.Contains(got, "    hosts: [b.example.com] # both\n") {
		t.Errorf("host removed:\n%s", got)
	}
	// Variables: one changes, the other keeps its comment.
	got = edit(editable, InventoryChange{Kind: "group", Name: "base", Vars: &map[string]any{"interval": 30, "zone": "Europe/Amsterdam", "list": []any{"x"}}})
	if !strings.Contains(got, "      interval: 30 # minutes\n      zone: Europe/Amsterdam\n      list:\n        - x\n") {
		t.Errorf("variables:\n%s", got)
	}
	// The inventory's own variables, where there were none.
	got = edit(editable, InventoryChange{Kind: "vars", Vars: &map[string]any{"site": "ams"}})
	if !strings.HasSuffix(got, "  b.example.com:\nvars:\n  site: ams\n") {
		t.Errorf("inventory variables:\n%s", got)
	}
	// An address is taken away again.
	got = edit(editable, InventoryChange{Kind: "host", Name: "a.example.com", Address: ptr("")})
	if !strings.Contains(got, "hosts:\n  a.example.com:\n  b.example.com:\n") {
		t.Errorf("address removed:\n%s", got)
	}
	// From nothing, and a file written on one line.
	got = edit("hosts:\n  a.example.com:\n", InventoryChange{Kind: "group", Name: "web", Hosts: strs("a.example.com")})
	if got != "hosts:\n  a.example.com:\ngroups:\n  web:\n    hosts: [a.example.com]\n" {
		t.Errorf("first group:\n%s", got)
	}
	got = edit("groups: {web: {hosts: [a.example.com]}}\n", InventoryChange{Kind: "group", Name: "web", Hosts: strs("a.example.com", "b.example.com")})
	if inv, err := ParseInventory("t", []byte(got)); err != nil || len(inv.Hosts) != 2 {
		t.Errorf("flow style: %v\n%s", err, got)
	}

	for name, c := range map[string]InventoryChange{
		"a short name":         {Kind: "host", Name: "web1"},
		"a short member":       {Kind: "group", Name: "base", Hosts: strs("web1")},
		"a group named all":    {Kind: "group", Name: "all"},
		"a group like a host":  {Kind: "group", Name: "a.example.com"},
		"no such group":        {Kind: "group", Name: "nope", Remove: true},
		"no such host":         {Kind: "host", Name: "z.example.com", Remove: true},
		"not a module":         {Kind: "group", Name: "base", Modules: strs("../etc")},
		"an option for ssh":    {Kind: "host", Name: "a.example.com", Address: ptr("-oProxyCommand=id")},
		"a user in an address": {Kind: "host", Name: "a.example.com", Address: ptr("root@192.0.2.1")},
		"an unknown kind":      {Kind: "nothing"},
	} {
		if _, err := EditInventory([]byte(editable), []InventoryChange{c}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// An address that ssh would read as an option is not an inventory.
func TestAddressIsNoOption(t *testing.T) {
	for _, bad := range []string{"hosts:\n  a.example.com:\n    address: \"-oProxyCommand=id\"\n", "hosts:\n  a.example.com:\n    address: \"192.0.2.1 -oProxyCommand=id\"\n"} {
		if _, err := ParseInventory("t", []byte(bad)); err == nil {
			t.Errorf("accepted:\n%s", bad)
		}
	}
	if _, err := ParseInventory("t", []byte("hosts:\n  a.example.com:\n    address: 2001:db8::1\n")); err != nil {
		t.Error(err)
	}
}
