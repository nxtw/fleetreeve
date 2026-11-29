package compile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFullName(t *testing.T) {
	for _, ok := range []string{"web1.example.com", "a.b", "fleetreeve-01.development.wildemann.nl", "Web1.Example.COM", "10.example", "localhost"} {
		if err := FullName(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for name, want := range map[string]string{
		"web1":                                   "not a full name",
		"":                                       "not a full name",
		"192.168.30.70":                          "an address",
		"web1.":                                  "not a host name",
		".example.com":                           "not a host name",
		"web_1.example.com":                      "not a host name",
		"-web.example.com":                       "not a host name",
		"web-.example.com":                       "not a host name",
		"web 1.example.com":                      "not a host name",
		strings.Repeat("a", 64) + ".example.com": "not a host name",
		strings.Repeat("abcdefghi.", 26) + "com": "longer",
	} {
		if err := FullName(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, expected %q", name, err, want)
		}
	}
}

// An inventory names every host in full, in `hosts` and in groups alike;
// the commands that put names right can still read one that does not.
func TestInventoryTakesFullNamesOnly(t *testing.T) {
	write := func(body string) string {
		p := filepath.Join(t.TempDir(), "inventory.yaml")
		os.WriteFile(p, []byte(body), 0o644)
		return p
	}
	if _, err := LoadInventory(write("hosts:\n  web1.example.com:\n  localhost: {connection: local}\ngroups:\n  web:\n    hosts: [web1.example.com]\n")); err != nil {
		t.Fatal(err)
	}
	one := write("hosts:\n  web1.example.com:\n  db1:\n    address: 10.0.0.5\n")
	_, err := LoadInventory(one)
	if err == nil || !strings.Contains(err.Error(), `"db1" is not a full name`) || !strings.Contains(err.Error(), "fleetreeve rename-host db1 <full name>") {
		t.Fatalf("one short name: %v", err)
	}
	more := write("hosts:\n  web1.example.com:\ngroups:\n  db:\n    hosts: [db1, 10.0.0.6]\n")
	_, err = LoadInventory(more)
	if err == nil || !strings.Contains(err.Error(), "these are not: db1, 10.0.0.6") || !strings.Contains(err.Error(), "rename-host") {
		t.Fatalf("several: %v", err)
	}
	inv, err := LoadInventoryAnyNames(more)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(inv.ShortNames(), ","); got != "db1,10.0.0.6" {
		t.Fatalf("short names: %s", got)
	}
	// A host that is not called in full is not added by the server either.
	if inv.AddHost("cache1", nil, nil) || !inv.AddHost("cache1.example.com", nil, nil) {
		t.Fatal("AddHost does not mind the name")
	}
}
