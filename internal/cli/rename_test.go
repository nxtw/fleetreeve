package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/compile"
	"github.com/nxtw/fleetreeve/internal/core"
)

const renameInv = `# The hosts.
defaults:
  user: fleetreeve      # web1 is not a host here
groups:
  web:
    hosts: [web1, web10, "web1"]   # twice, once quoted
  base:
    hosts:
      - web1
      - db1.example.com
hosts:
  web1:
    address: 192.168.30.70   # web1's address
  web10:
  db1.example.com:
`

func TestRenameInInventory(t *testing.T) {
	out, err := renameInInventory([]byte(renameInv), "web1", "web1.example.com")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(
		`hosts: [web1, web10, "web1"]`, `hosts: [web1.example.com, web10, "web1.example.com"]`,
		"      - web1\n", "      - web1.example.com\n",
		"  web1:\n", "  web1.example.com:\n",
	).Replace(renameInv)
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if _, err := renameInInventory([]byte(renameInv), "web2", "web2.example.com"); err == nil {
		t.Fatal("a host that is not there was renamed")
	}
}

func TestRenameHost(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte(renameInv), 0o644)
	os.MkdirAll(filepath.Join(dir, "data", "hosts"), 0o755)
	os.WriteFile(filepath.Join(dir, "data", "hosts", "web1.yaml"), []byte("role: web\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "site.yaml"), []byte("name: site\nresources:\n  - file: /etc/motd\n    content: hello\n    when: host.name == \"web1\"\n  - file: /etc/other\n    content: web1.example.com and web10\n"), 0o644)

	ctx := context.Background()
	for args, want := range map[string]string{
		"web1 web1":             "not a full name",
		"web1 192.168.30.70":    "an address",
		"nope nope.example.com": "has no host nope",
		"web1 db1.example.com":  "already",
		"web1":                  "usage",
		"web1 localhost":        "localhost",
	} {
		err := renameHost(ctx, &options{inventory: inv, args: strings.Fields(args)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, expected %q", args, err, want)
		}
	}
	// -plan changes nothing.
	if err := renameHost(ctx, &options{inventory: inv, args: []string{"web1", "web1.example.com"}, plan: true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(inv); string(b) != renameInv {
		t.Fatal("-plan changed the inventory")
	}
	// Without a server set, the files are all there is to do.
	if err := renameHost(ctx, &options{inventory: inv, args: []string{"web1", "web1.example.com"}}); err != nil {
		t.Fatal(err)
	}
	got, err := compile.LoadInventoryAnyNames(inv)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := got.Host("web1.example.com")
	if _, old := got.Host("web1"); old || !ok || h.Address != "192.168.30.70" || strings.Join(h.Groups, ",") != "web,web,base" && strings.Join(h.Groups, ",") != "web,base" {
		t.Fatalf("the inventory after: %+v", h)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "hosts", "web1.yaml")); err == nil {
		t.Fatal("the host's data kept its old name")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "data", "hosts", "web1.example.com.yaml")); string(b) != "role: web\n" {
		t.Fatal("the host's data did not follow")
	}
	// What else says the old name is pointed out, not what says the new.
	left := mentions(dir, "web1", "web1.example.com")
	if len(left) != 3 || !strings.Contains(left[0], "inventory.yaml:3:") || !strings.Contains(left[1], "inventory.yaml:13:") || !strings.Contains(left[2], `site.yaml:5: when: host.name == "web1"`) {
		t.Fatalf("mentions: %q", left)
	}
	// Again: it is done, and says so rather than failing.
	if err := renameHost(ctx, &options{inventory: inv, args: []string{"web1", "web1.example.com"}}); err != nil {
		t.Fatalf("a second time: %v", err)
	}

	if got := shortNamesOf(inv, ""); strings.Join(got, ",") != "web10" {
		t.Fatalf("short names left: %v", got)
	}
}

func TestNodeName(t *testing.T) {
	if n, err := nodeName("web1.example.com"); err != nil || n != "web1.example.com" {
		t.Fatalf("%s %v", n, err)
	}
	if _, err := nodeName("web1"); err == nil || !strings.Contains(err.Error(), "-host") {
		t.Fatalf("a short name: %v", err)
	}
}

// While one host is renamed the others may still wait for their turn:
// the enrolment of the renamed host goes on, and of that host only.
func TestHostsWhileRenaming(t *testing.T) {
	inv := filepath.Join(t.TempDir(), "inventory.yaml")
	os.WriteFile(inv, []byte("hosts:\n  web1.example.com:\n  db1:\n"), 0o644)
	if _, _, err := (&options{inventory: inv, limit: "web1.example.com"}).hosts(); err == nil || !strings.Contains(err.Error(), "rename-host db1") {
		t.Fatalf("outside a rename: %v", err)
	}
	t.Setenv(renamingEnv, "1")
	_, hosts, err := (&options{inventory: inv, limit: "web1.example.com"}).hosts()
	if err != nil || len(hosts) != 1 || hosts[0].Name != "web1.example.com" {
		t.Fatalf("during a rename: %v %v", hosts, err)
	}
	if _, _, err := (&options{inventory: inv, limit: "db1"}).hosts(); err == nil || !strings.Contains(err.Error(), "not a full name") {
		t.Fatalf("a short name during a rename: %v", err)
	}
	if _, _, err := (&options{inventory: inv}).hosts(); err == nil {
		t.Fatal("every host during a rename")
	}
}

// A renamed host keeps what it knows: its state and kept versions move to
// the new name, state already there under the new name wins, and nothing
// is left under the old one. A name that could not be a state name is
// not put in a command.
func TestRenameCarriesState(t *testing.T) {
	cat := carryState(&core.Catalog{Resources: []*core.Resource{{Type: "file", Title: "/x"}}}, "web1", "web1.example.com")
	if len(cat.Resources) != 2 || cat.Resources[0].Type != "exec" {
		t.Fatalf("catalog: %+v", cat.Resources)
	}
	for _, bad := range []string{"web1'; reboot #", "web 1", "", "web1.example.com"} {
		if c := carryState(&core.Catalog{}, bad, "web1.example.com"); len(c.Resources) != 0 {
			t.Errorf("from %q: %+v", bad, c.Resources[0].Attrs)
		}
	}
	dir := t.TempDir()
	in := func(s any) string {
		return strings.ReplaceAll(s.(string), "/var/lib/fleetreeve/state", dir)
	}
	command, unless := in(cat.Resources[0].Attrs["command"]), in(cat.Resources[0].Attrs["unless"])
	sh := func(script string) error { return exec.Command("sh", "-c", script).Run() }
	if sh(unless) != nil {
		t.Fatal("with nothing to carry, the command would still run")
	}
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o600)
	}
	write("site@web1.json", "old site")
	write("site@web1.json.lock", "")
	write("other@web1.json", "old other")
	write("other@web1.example.com.json", "new other")
	write("site@web10.json", "another host")
	write("versions/site@web1/abc/1", "a version")
	write("versions/site@web10/abc/1", "another host's")
	if sh(unless) == nil {
		t.Fatal("with state to carry, the command would not run")
	}
	if err := sh(command); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"site@web1.example.com.json":           "old site",
		"other@web1.example.com.json":          "new other",
		"site@web10.json":                      "another host",
		"versions/site@web1.example.com/abc/1": "a version",
		"versions/site@web10/abc/1":            "another host's",
	} {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != want {
			t.Errorf("%s: %q, expected %q", name, b, want)
		}
	}
	for _, gone := range []string{"site@web1.json", "site@web1.json.lock", "other@web1.json", "versions/site@web1"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s is still there", gone)
		}
	}
	if sh(unless) != nil {
		t.Fatal("after carrying, the command would run again")
	}
}
