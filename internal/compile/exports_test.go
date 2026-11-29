package compile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/core"
)

const exportInventory = `
groups:
  web: {hosts: [web1.example.com, web2.example.com]}
  lb: {hosts: [lb1.example.com]}
hosts:
  web1.example.com: {address: 10.0.0.11}
  web2.example.com: {address: 10.0.0.12}
  lb1.example.com: {address: 10.0.0.1}
`

// compileWith compiles one host, with what other hosts exported.
func compileWith(t *testing.T, dir, host string, others []Exported, noStore bool) (*core.Catalog, []Exported, error) {
	t.Helper()
	inv, err := LoadInventory(filepath.Join(dir, "inventory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := inv.Select(host)
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]any{"os": map[string]any{"family": "debian"}, "hostname": host}
	return CompileExports(Input{Manifest: filepath.Join(dir, "site.yaml"), Host: hosts[0], Inventory: inv, Facts: facts, Exports: others, NoExports: noStore})
}

func has(cat *core.Catalog, id string) *core.Resource {
	for _, r := range cat.Resources {
		if r.ID() == id {
			return r
		}
	}
	return nil
}

// The example everyone means: web servers say "I am a backend", the load
// balancer takes in whoever said so.
func TestExportedResources(t *testing.T) {
	dir := write(t, map[string]string{
		"inventory.yaml": exportInventory,
		"backend.tmpl":   "upstream for {{ .host.name }} at {{ .host.address }}\n",
		"site.yaml": `
resources:
  - line: "backend {{ .host.name }}"
    path: /etc/haproxy/backends.list
    line: "server {{ .host.name }} {{ .host.address }}:8080 check"
    export: backends
    when: host.groups has "web"

  # A file from a template: rendered where it is exported, with that host's values.
  - file: "/etc/haproxy/conf.d/{{ .host.name }}.cfg"
    template: backend.tmpl
    export: backends
    when: host.groups has "web"

  - service: haproxy
    when: host.groups has "lb"

  - collect: [line, file]
    tag: backends
    notify: service[haproxy]
    when: host.groups has "lb"
`})
	var all []Exported
	for _, web := range []string{"web1.example.com", "web2.example.com"} {
		cat, exports, err := compileWith(t, dir, web, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		// Offered, not applied: the web server's own catalog has none of it.
		if len(cat.Resources) != 0 {
			t.Errorf("%s applies what it only exports: %v", web, cat.Resources)
		}
		if len(exports) != 2 || exports[0].Tag != "backends" || exports[0].Host != web {
			t.Fatalf("%s exports %+v", web, exports)
		}
		all = append(all, exports...)
	}
	cat, exports, err := compileWith(t, dir, "lb1.example.com", all, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(exports) != 0 {
		t.Errorf("the load balancer exports %v", exports)
	}
	for _, web := range []string{"web1.example.com", "web2.example.com"} {
		line := has(cat, "line[backend "+web+"]")
		if line == nil {
			t.Fatalf("the load balancer lacks the backend of %s; it has %v", web, cat.Resources)
		}
		addr := map[string]string{"web1.example.com": "10.0.0.11", "web2.example.com": "10.0.0.12"}[web]
		if line.Str("line") != "server "+web+" "+addr+":8080 check" || line.Str("path") != "/etc/haproxy/backends.list" {
			t.Errorf("the backend of %s arrived as %v", web, line.Attrs)
		}
		// What the collect says about relationships goes for each of them.
		if len(line.Notify) != 1 || line.Notify[0] != "service[haproxy]" {
			t.Errorf("the backend of %s notifies %v", web, line.Notify)
		}
		// And it says where it came from.
		if !strings.Contains(line.Origin, "exported by "+web) {
			t.Errorf("origin %q", line.Origin)
		}
		file := has(cat, "file[/etc/haproxy/conf.d/"+web+".cfg]")
		if file == nil || file.Str("content") != "upstream for "+web+" at "+addr+"\n" {
			t.Errorf("the file of %s: %+v", web, file)
		}
	}
	if len(cat.Resources) != 5 { // 2 lines, 2 files, the service
		t.Errorf("the load balancer has %d resources", len(cat.Resources))
	}
}

func TestCollectFilters(t *testing.T) {
	dir := write(t, map[string]string{
		"inventory.yaml": exportInventory,
		"site.yaml": `
resources:
  - file: "/etc/hosts.d/{{ .host.name }}"
    content: "{{ .host.address }} {{ .host.name }}\n"
    export: hosts

  - file: "/etc/other/{{ .host.name }}"
    content: other
    export: true                     # no tag

  - collect: file
    tag: hosts
    where: {{WHERE}}
`})
	site, _ := os.ReadFile(filepath.Join(dir, "site.yaml"))
	compileAll := func(where string) map[string]*core.Catalog {
		t.Helper()
		writeInto(t, dir, "site.yaml", strings.Replace(string(site), "{{WHERE}}", where, 1))
		var all []Exported
		for _, h := range []string{"web1.example.com", "web2.example.com", "lb1.example.com"} {
			_, exports, err := compileWith(t, dir, h, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, exports...)
		}
		out := map[string]*core.Catalog{}
		for _, h := range []string{"web1.example.com", "web2.example.com", "lb1.example.com"} {
			cat, _, err := compileWith(t, dir, h, all, false)
			if err != nil {
				t.Fatalf("%s: %v", h, err)
			}
			out[h] = cat
		}
		return out
	}
	// Everyone's, a host's own included; only the tag asked for.
	cats := compileAll(`"true"`)
	for h, cat := range cats {
		if len(cat.Resources) != 3 || has(cat, "file[/etc/hosts.d/"+h+"]") == nil || has(cat, "file[/etc/other/web1.example.com]") != nil {
			t.Errorf("%s collected %v", h, cat.Resources)
		}
	}
	// Not its own.
	cats = compileAll(`exporter.name != host.name`)
	if cat := cats["web1.example.com"]; len(cat.Resources) != 2 || has(cat, "file[/etc/hosts.d/web1.example.com]") != nil {
		t.Errorf("web1.example.com collected %v", cat.Resources)
	}
	// Only what hosts of a group exported.
	cats = compileAll(`exporter.groups has "web"`)
	if cat := cats["lb1.example.com"]; len(cat.Resources) != 2 || has(cat, "file[/etc/hosts.d/lb1.example.com]") != nil {
		t.Errorf("lb1.example.com collected %v", cat.Resources)
	}
}

// A host's own exports are those of this very compilation, not what it
// exported the last time.
func TestCollectOwnExportsFresh(t *testing.T) {
	dir := write(t, map[string]string{
		"inventory.yaml": exportInventory,
		"site.yaml": `
resources:
  - collect: file                    # before the export, on purpose
  - file: /etc/self
    content: "now"
    export: true
`})
	stale := []Exported{{Host: "web1.example.com", Type: "file", Title: "/etc/self", Attrs: map[string]any{"content": "before"}, Origin: "old"},
		{Host: "web1.example.com", Type: "file", Title: "/etc/gone", Attrs: map[string]any{"content": "x"}, Origin: "old"}}
	cat, _, err := compileWith(t, dir, "web1.example.com", stale, false)
	if err != nil {
		t.Fatal(err)
	}
	if r := has(cat, "file[/etc/self]"); r == nil || r.Str("content") != "now" || len(cat.Resources) != 1 {
		t.Errorf("collected %v", cat.Resources)
	}
}

// A use of a composite type travels as its parameters and becomes its
// resources where it is collected; text with braces in it arrives as it
// was, not rendered a second time.
func TestExportedTypesAndBraces(t *testing.T) {
	dir := moduleFixture(t, `
include:
  - module: acme.app
resources:
  - acme.app.instance: "from-{{ .host.name }}"
    port: 8080
    export: apps
  - file: "/etc/tmpl/{{ .host.name }}"
    source: literal.txt
    export: apps
  - collect: [acme.app.instance, file]
    tag: apps
    where: exporter.name != host.name
`)
	writeInto(t, dir, "inventory.yaml", exportInventory)
	writeInto(t, dir, "literal.txt", "state: {{ states('sensor.x') }}\n")
	_, exports, err := compileWith(t, dir, "web1.example.com", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// As a store keeps them: through JSON, where 8080 becomes 8080.0.
	store := t.TempDir()
	if err := SaveExports(store, "web1.example.com", exports); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadExports(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	cat, _, err := compileWith(t, dir, "lb1.example.com", loaded, false)
	if err != nil {
		t.Fatal(err)
	}
	unit := has(cat, "file[/etc/app/from-web1.example.com/unit]")
	if unit == nil || !strings.Contains(unit.Str("content"), "name=from-web1.example.com port=8080 ") {
		t.Fatalf("the instance did not become its resources: %v", cat.Resources)
	}
	if f := has(cat, "file[/etc/tmpl/web1.example.com]"); f == nil || f.Str("content") != "state: {{ states('sensor.x') }}\n" {
		t.Errorf("text with braces arrived as %+v", f)
	}
}

func TestExportMistakes(t *testing.T) {
	site := func(resources string) string {
		return write(t, map[string]string{"inventory.yaml": exportInventory, "site.yaml": "resources:\n" + resources})
	}
	for name, c := range map[string]struct {
		resources string
		others    []Exported
		noStore   bool
		want      string
	}{
		"relationships on an export": {resources: "  - service: x\n  - file: /a\n    content: a\n    export: true\n    notify: service[x]\n",
			want: "an exported resource cannot have notify here"},
		"rollback on an export":               {resources: "  - file: /a\n    content: a\n    export: true\n    rollback: true\n", want: "cannot have rollback here"},
		"a tag of two words":                  {resources: "  - file: /a\n    content: a\n    export: two words\n", want: "a tag is one word"},
		"an attribute the type does not have": {resources: "  - file: /a\n    contents: a\n    export: true\n", want: "contents"},
		"the same title from two hosts": {resources: "  - collect: file\n",
			others: []Exported{{Host: "web1.example.com", Type: "file", Title: "/same", Attrs: map[string]any{"content": "1"}, Origin: "a"}, {Host: "web2.example.com", Type: "file", Title: "/same", Attrs: map[string]any{"content": "2"}, Origin: "b"}},
			want:   "exported by both web1.example.com and web2.example.com"},
		"collected and declared":   {resources: "  - file: /same\n    content: mine\n  - collect: file\n", others: []Exported{{Host: "web1.example.com", Type: "file", Title: "/same", Attrs: map[string]any{"content": "1"}, Origin: "a"}}, want: "duplicate resource file[/same]"},
		"a type that is not there": {resources: "  - collect: nosuchtype\n", want: `unknown resource type "nosuchtype"`},
		"an unknown key":           {resources: "  - collect: file\n    tags: x\n", want: `unknown key "tags"`},
		"each on a collect":        {resources: "  - collect: file\n    each: [1]\n", want: "each is not for collect"},
		"a where that is no condition": {resources: "  - collect: file\n    where: exporter.name = host.name\n",
			others: []Exported{{Host: "web1.example.com", Type: "file", Title: "/x", Attrs: map[string]any{"content": "1"}, Origin: "a"}}, want: "write == to compare"},
		"exporting with nowhere to keep it":  {resources: "  - file: /a\n    content: a\n    export: true\n", noStore: true, want: "need a place where they are kept"},
		"collecting with nowhere to keep it": {resources: "  - collect: file\n", noStore: true, want: "need a place where they are kept"},
	} {
		_, _, err := compileWith(t, site(c.resources), "lb1.example.com", c.others, c.noStore)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one saying %q", name, err, c.want)
		}
	}
	// A manifest that neither exports nor collects needs no place for it.
	if _, _, err := compileWith(t, site("  - file: /a\n    content: a\n"), "lb1.example.com", nil, true); err != nil {
		t.Errorf("an ordinary manifest without a store: %v", err)
	}
	// export: false is an ordinary resource.
	cat, exports, err := compileWith(t, site("  - file: /a\n    content: a\n    export: false\n"), "lb1.example.com", nil, true)
	if err != nil || len(exports) != 0 || has(cat, "file[/a]") == nil {
		t.Errorf("export: false: %v, %v, %v", cat, exports, err)
	}
}

func TestExportStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "exports")
	one := []Exported{{Host: "web1.example.com", Tag: "t", Type: "file", Title: "/a", Attrs: map[string]any{"content": "x", "mode": "0644"}, Origin: "site.yaml:3"}}
	// A directory that is not there yet holds nothing, and is made on demand.
	if got, err := LoadExports(dir, nil); err != nil || got != nil {
		t.Fatalf("an absent store: %v, %v", got, err)
	}
	if err := SaveExports(dir, "web1.example.com", one); err != nil {
		t.Fatal(err)
	}
	if err := SaveExports(dir, "gone1.example.com", []Exported{{Host: "gone1.example.com", Type: "file", Title: "/g", Origin: "o"}}); err != nil {
		t.Fatal(err)
	}
	// For the owner only: exported resources may hold secrets.
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("the store has mode %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Join(dir, "web1.example.com.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("a host's file has mode %v", st.Mode().Perm())
	}
	// A host that is no host any more takes its exports with it.
	got, err := LoadExports(dir, func(h string) bool { return h != "gone1.example.com" })
	if err != nil || len(got) != 1 || got[0].Host != "web1.example.com" || got[0].Title != "/a" || got[0].Tag != "t" {
		t.Errorf("loaded %+v, %v", got, err)
	}
	// The file's name says whose it is, whatever stands inside.
	os.WriteFile(filepath.Join(dir, "web2.example.com.json"), []byte(`[{"host":"web1.example.com","type":"file","title":"/b","origin":"o"}]`), 0o600)
	got, _ = LoadExports(dir, func(h string) bool { return h == "web2.example.com" })
	if len(got) != 1 || got[0].Host != "web2.example.com" {
		t.Errorf("a file claiming another host's name: %+v", got)
	}
	// Exporting nothing any more removes the file.
	if err := SaveExports(dir, "web1.example.com", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "web1.example.com.json")); !os.IsNotExist(err) {
		t.Error("the file of a host that exports nothing is still there")
	}
	// A host name is a file name here: nothing that leaves the directory.
	for _, bad := range []string{"../x", "a/b", ".hidden", ""} {
		if err := SaveExports(dir, bad, one); err == nil {
			t.Errorf("host name %q was accepted", bad)
		}
	}
	// No leftovers of half-written files.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}

// Facts are a host's own word about itself. What a host exports is
// applied on other hosts, so an exported resource is worked out without
// them, unless it says it wants them.
func TestExportsDoNotSeeFacts(t *testing.T) {
	site := func(resources string) string {
		return write(t, map[string]string{
			"inventory.yaml": exportInventory,
			"by-fact.tmpl":   "host {{ .facts.hostname }}\n",
			"by-name.tmpl":   "host {{ .host.name }}\n",
			"site.yaml":      "resources:\n" + resources,
		})
	}
	// In an attribute, in the title, and in a template file.
	for name, resources := range map[string]string{
		"attribute": "  - file: /etc/x\n    content: \"{{ .facts.hostname }}\"\n    export: true\n",
		"title":     "  - file: \"/etc/{{ .facts.hostname }}\"\n    content: x\n    export: true\n",
		"template":  "  - file: /etc/x\n    template: by-fact.tmpl\n    export: true\n",
	} {
		_, _, err := compileWith(t, site(resources), "web1.example.com", nil, false)
		if err == nil || !strings.Contains(err.Error(), "does not see the host's facts") || !strings.Contains(err.Error(), "with_facts: true") {
			t.Errorf("a fact in the %s of an exported resource: %v", name, err)
		}
	}
	// What the inventory says about the host is there, and so is a fact
	// where it only decides whether to export.
	_, exports, err := compileWith(t, site("  - file: \"/etc/{{ .host.name }}\"\n    template: by-name.tmpl\n    export: true\n    when: facts.os.family == \"debian\"\n"), "web1.example.com", nil, false)
	if err != nil || len(exports) != 1 || exports[0].Title != "/etc/web1.example.com" || exports[0].Attrs["content"] != "host web1.example.com\n" {
		t.Errorf("an export from the inventory: %+v, %v", exports, err)
	}
	// Asked for, facts are given.
	_, exports, err = compileWith(t, site("  - file: /etc/x\n    content: \"{{ .facts.hostname }}\"\n    export: true\n    with_facts: true\n"), "web1.example.com", nil, false)
	if err != nil || len(exports) != 1 || exports[0].Attrs["content"] != "web1.example.com" {
		t.Errorf("with_facts: true: %+v, %v", exports, err)
	}
	// A resource that is not exported sees them as ever, and has no use for the switch.
	cat, _, err := compileWith(t, site("  - file: /etc/x\n    content: \"{{ .facts.hostname }}\"\n"), "web1.example.com", nil, false)
	if err != nil || has(cat, "file[/etc/x]").Str("content") != "web1.example.com" {
		t.Errorf("an ordinary resource: %v", err)
	}
	if _, _, err := compileWith(t, site("  - file: /etc/x\n    content: x\n    with_facts: true\n"), "web1.example.com", nil, false); err == nil || !strings.Contains(err.Error(), "with_facts is for exported resources") {
		t.Errorf("with_facts on an ordinary resource: %v", err)
	}
	// Another missing variable is reported as that, without the talk of facts.
	if _, _, err := compileWith(t, site("  - file: /etc/x\n    content: \"{{ .nosuchvar }}\"\n    export: true\n"), "web1.example.com", nil, false); err == nil || strings.Contains(err.Error(), "does not see the host's facts") {
		t.Errorf("a missing variable in an export: %v", err)
	}
}
