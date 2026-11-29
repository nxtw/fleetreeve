package compile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nxtw/fleetreeve/internal/core"
)

// Exported resources let one host say something that other hosts act on:
// a web server exports "I am a backend", and the load balancer collects
// every backend there is. Neither has to list the other.
//
//	resources:
//	  - line: "backend {{ .host.name }}"     # on every web server
//	    path: /etc/haproxy/backends.list
//	    line: "server {{ .host.name }} {{ .host.address }}:8080 check"
//	    export: backends                     # not applied here: offered
//
//	  - collect: line                        # on the load balancer
//	    tag: backends
//	    notify: service[haproxy]
//
// A resource with `export:` is worked out on the host that declares it -
// with that host's variables, facts and files - and then set aside
// instead of applied. `collect:` adds the set-aside resources of every
// host, the collecting host's own among them, to a catalog, as if they
// had been declared there.
//
// What hosts exported is kept between compilations (see LoadExports,
// SaveExports): a host's exports are known from the moment its catalog
// was last compiled, so a new export reaches the hosts that collect it
// at their next run after that.

// Exported is one resource a host offers to others.
type Exported struct {
	Host   string         `json:"host"`
	Tag    string         `json:"tag,omitempty"`
	Type   string         `json:"type"`
	Title  string         `json:"title"`
	Attrs  map[string]any `json:"attrs,omitempty"`
	Origin string         `json:"origin"`
}

// collect is one `collect:` in a manifest, kept until everything else has
// been declared.
type collect struct {
	types    []string
	tag      string
	where    string
	rels     map[string][]string
	rollback any
	scope    map[string]any
	origin   string
	dir      string
}

const noExportsHelp = "exported resources need a place where they are kept between runs: -exports <dir> (the server keeps them next to its reports by itself)"

// exportScope is what an exported resource is worked out with: everything
// the host's other resources see, except its facts - unless the
// declaration has `with_facts: true`.
//
// Facts are reported by the host itself, and whoever controls a host
// controls what it reports. In a host's own catalog that harms nobody
// else. In an exported resource it would let one host put words of its
// choosing into what is applied, as root, on every host that collects.
// So the default is that it cannot; the names and addresses of the
// inventory, which a host does not get to choose, remain.
func exportScope(d *Decl, scope map[string]any) (map[string]any, error) {
	if raw, set := d.Meta["with_facts"]; set {
		v, err := renderAny(raw, scope)
		if err != nil {
			return nil, err
		}
		if truthy(v) {
			return scope, nil
		}
	}
	return merge(scope, map[string]any{"facts": map[string]any{}}), nil
}

// noFactsHint says why a fact was not there, when that is why an exported
// resource could not be worked out.
func noFactsHint(err error, exported bool, scope, full map[string]any) error {
	if err == nil || !exported {
		return err
	}
	if f, _ := scope["facts"].(map[string]any); len(f) > 0 {
		return err // it was given the facts: the error is about something else
	}
	if _, has := full["facts"]; !has || !strings.Contains(err.Error(), "map has no entry for key") || !strings.Contains(err.Error(), ".facts") {
		return err
	}
	return fmt.Errorf("%v\n       An exported resource does not see the host's facts: other hosts apply it, and facts are whatever the host says they are. Use host.name, host.address or your data; or, where a made-up value could do no harm on the hosts that collect it, give the resource with_facts: true", err)
}

// exportTag reads a declaration's `export:`. `export: true` exports
// without a tag; any other text is the tag.
func exportTag(d *Decl, scope map[string]any) (tag string, exported bool, err error) {
	raw, set := d.Meta["export"]
	if !set {
		return "", false, nil
	}
	v, err := renderAny(raw, scope)
	if err != nil {
		return "", false, err
	}
	switch x := v.(type) {
	case nil:
		return "", false, nil
	case bool:
		return "", x, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "", "false", "no", "off":
			return "", false, nil
		case "true", "yes", "on":
			return "", true, nil
		}
		if strings.ContainsAny(x, " \t\n") {
			return "", false, fmt.Errorf("a tag is one word, not %q", x)
		}
		return x, true, nil
	}
	return "", false, fmt.Errorf("expected true or a tag, not %v", v)
}

// export sets a resource aside for other hosts. It is worked out here as
// far as that takes this host: its templates and files are read now, so
// that what travels is plain content. A use of a composite type travels
// as its parameters, and becomes its resources where it is collected.
func (c *compiler) export(m *Manifest, d *Decl, tag, title string, attrs map[string]any, rels map[string][]string, scope map[string]any, origin string) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s[%s]: %s", origin, d.Type, title, fmt.Sprintf(format, args...))
	}
	if c.in.NoExports {
		return fail("%s", noExportsHelp)
	}
	for _, rel := range []string{"require", "before", "notify", "subscribe"} {
		if len(rels[rel]) > 0 {
			return fail("an exported resource cannot have %s here: it is not applied on this host. Give it on the collect that takes it in", rel)
		}
	}
	if _, set := d.Meta["rollback"]; set {
		return fail("an exported resource cannot have rollback here; give it on the collect that takes it in")
	}
	e := Exported{Host: c.in.Host.Name, Tag: tag, Type: d.Type, Title: title, Attrs: merge(attrs), Origin: origin}
	if comp := c.mods.types[d.Type]; comp == nil || comp.Script != nil {
		r := &core.Resource{Type: d.Type, Title: title, Origin: origin, Attrs: merge(attrs)}
		if err := core.Normalize(r); err != nil {
			return fmt.Errorf("%s: %s: %v", origin, r.ID(), err)
		}
		t, _ := core.Lookup(r.Type)
		if tc, ok := t.(core.Compiler); ok {
			if err := tc.Compile(r, compileCtx{filepath.Dir(m.Path), scope}); err != nil {
				return fmt.Errorf("%s: %s: %v", origin, r.ID(), err)
			}
		}
		e.Attrs = r.Attrs
	}
	for _, prev := range c.exports {
		if prev.Type == e.Type && prev.Title == e.Title {
			return fail("exported twice (also at %s)", prev.Origin)
		}
	}
	c.exports = append(c.exports, e)
	return nil
}

// wantCollected notes a `collect:` for later. Its title is the type to
// collect, or a list of them.
func (c *compiler) wantCollected(m *Manifest, d *Decl, data map[string]any, origin string) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: collect: %s", origin, fmt.Sprintf(format, args...))
	}
	if c.in.NoExports {
		return fail("%s", noExportsHelp)
	}
	if _, set := d.Meta["each"]; set {
		return fail("each is not for collect: it takes in every exported resource that fits")
	}
	if _, set := d.Meta["export"]; set {
		return fail("a collect cannot be exported")
	}
	if w, ok := d.Meta["when"]; ok {
		keep, err := evalWhen(fmt.Sprint(w), data)
		if err != nil {
			return fail("when: %v", err)
		}
		if !keep {
			return nil
		}
	}
	col := collect{rels: map[string][]string{}, scope: data, origin: origin, dir: filepath.Dir(m.Path)}
	for key, raw := range d.Attrs {
		v, err := renderAny(raw, data)
		if err != nil {
			return fail("%s: %v", key, err)
		}
		switch key {
		case "tag":
			col.tag = fmt.Sprint(v)
		case "where":
			// A condition: kept as written, judged per exported resource.
			col.where = fmt.Sprint(raw)
		default:
			return fail("unknown key %q (expected tag, where, and require, before, notify, subscribe, rollback, when)", key)
		}
	}
	for _, rawType := range d.Titles {
		typ, err := render(rawType, data)
		if err != nil {
			return fail("%v", err)
		}
		if _, ok := core.Lookup(typ); !ok && c.mods.types[typ] == nil {
			return fail("unknown resource type %q%s", typ, core.Suggest(typ, append(core.TypeNames(), c.mods.typeNames()...)))
		}
		col.types = append(col.types, typ)
	}
	for _, rel := range []string{"require", "before", "notify", "subscribe"} {
		v, err := renderAny(d.Meta[rel], data)
		if err != nil {
			return fail("%s: %v", rel, err)
		}
		if s, ok := v.(string); ok {
			v = []any{s}
		}
		list, _ := v.([]any)
		for _, e := range list {
			ref, err := core.ParseRef(fmt.Sprint(e))
			if err != nil {
				return fail("%s: %v", rel, err)
			}
			col.rels[rel] = append(col.rels[rel], ref)
		}
	}
	if rb, set := d.Meta["rollback"]; set {
		v, err := renderAny(rb, data)
		if err != nil {
			return fail("rollback: %v", err)
		}
		col.rollback = v
	}
	c.collects = append(c.collects, col)
	return nil
}

// collectAll adds the exported resources that the manifest's collects
// ask for: those of other hosts as they were last exported, and this
// host's own as they are in this very compilation.
func (c *compiler) collectAll() error {
	if len(c.collects) == 0 {
		return nil
	}
	var offered []Exported
	offered = append(offered, c.exports...)
	for _, e := range c.in.Exports {
		if e.Host != c.in.Host.Name {
			offered = append(offered, e)
		}
	}
	sort.SliceStable(offered, func(a, b int) bool {
		x, y := offered[a], offered[b]
		if x.Host != y.Host {
			return x.Host < y.Host
		}
		if x.Type != y.Type {
			return x.Type < y.Type
		}
		return x.Title < y.Title
	})
	taken := map[string]string{} // type[title] -> the host it came from
	for _, col := range c.collects {
		for _, e := range offered {
			if !contains(col.types, e.Type) || (col.tag != "" && col.tag != e.Tag) {
				continue
			}
			if col.where != "" {
				scope := merge(col.scope, map[string]any{"exporter": c.exporter(e.Host)})
				keep, err := evalWhen(col.where, scope)
				if err != nil {
					return fmt.Errorf("%s: collect: where: %v", col.origin, err)
				}
				if !keep {
					continue
				}
			}
			id := e.Type + "[" + e.Title + "]"
			if from, dup := taken[id]; dup {
				if from == e.Host {
					continue // asked for by two collects: once will do
				}
				return fmt.Errorf("%s: collect: %s is exported by both %s and %s; give exported resources titles that differ per host (put {{ .host.name }} in them)", col.origin, id, from, e.Host)
			}
			taken[id] = e.Host
			origin := fmt.Sprintf("%s (exported by %s at %s)", col.origin, e.Host, e.Origin)
			attrs, _ := wholeNumbers(merge(e.Attrs)).(map[string]any)
			if err := c.emit(e.Type, e.Title, attrs, col.rels, col.rollback, col.scope, origin, col.dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// exporter is what a `where:` can ask about the host a resource comes
// from: its name and, when it is in the inventory, its groups.
func (c *compiler) exporter(name string) map[string]any {
	groups := []any{}
	address := ""
	if c.in.Inventory != nil {
		if h, ok := c.in.Inventory.Host(name); ok {
			address = h.Address
			for _, g := range h.Groups {
				groups = append(groups, g)
			}
		}
	}
	return map[string]any{"name": name, "address": address, "groups": groups}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// exportFile is where a host's exports are kept in dir.
func exportFile(dir, host string) (string, error) {
	if host == "" || filepath.Base(host) != host || strings.HasPrefix(host, ".") {
		return "", fmt.Errorf("host name %q cannot be used as a file name", host)
	}
	return filepath.Join(dir, host+".json"), nil
}

// SaveExports keeps what a host exports, replacing what it exported
// before. A host that exports nothing (any more) leaves no file.
func SaveExports(dir, host string, list []Exported) error {
	file, err := exportFile(dir, host)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil && string(old) == string(b) {
		return nil
	}
	// Exported resources may hold what a host's own catalog holds,
	// secrets included: for the owner only.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".export-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// LoadExports returns what every host exported. known says which hosts
// still count: what a host exported is forgotten with the host, without
// anyone having to clean up after it. A missing directory holds nothing.
func LoadExports(dir string, known func(host string) bool) ([]Exported, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Exported
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		host := strings.TrimSuffix(name, ".json")
		if known != nil && !known(host) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		var list []Exported
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, fmt.Errorf("%s: %v", filepath.Join(dir, name), err)
		}
		for _, e := range list {
			e.Host = host // the file's name decides, not what it says inside
			all = append(all, e)
		}
	}
	return all, nil
}
