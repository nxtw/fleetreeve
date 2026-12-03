package compile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
	// To and Connection are set for what a module offers another module
	// (`connect:`): the module that takes it in, and which connection of
	// the exporting module it is.
	To         string `json:"to,omitempty"`
	Connection string `json:"connection,omitempty"`
}

// Collected is one `collect:` of a host as it turned out: what it asked
// for, and the exported resources it took in.
type Collected struct {
	Types  []string `json:"types"`
	Tag    string   `json:"tag,omitempty"`
	Where  string   `json:"where,omitempty"`
	Origin string   `json:"origin"`
	Took   []Taken  `json:"took"`
	// Module is set for a collect that takes what is connected to its
	// module (`connected: true`).
	Module string `json:"module,omitempty"`
}

// fits says whether a collect asks for an exported resource: one that
// was connected to its module, or else one with its tag.
func fits(types []string, tag, module string, e Exported) bool {
	return Fits(types, tag, module, e)
}

// Fits is fits, for the server: which hosts' collects ask for what
// another host just started or stopped exporting.
func Fits(types []string, tag, module string, e Exported) bool {
	if !contains(types, e.Type) || e.To != module {
		return false
	}
	return module != "" || tag == "" || tag == e.Tag
}

// Taken is an exported resource that a collect took in.
type Taken struct {
	Host  string `json:"host"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// CollectedBy is what a host collected when its catalog was last
// compiled.
type CollectedBy struct {
	Host     string      `json:"host"`
	Time     string      `json:"time"`
	Collects []Collected `json:"collects"`
}

// collect is one `collect:` in a manifest, kept until everything else has
// been declared.
type collect struct {
	types    []string
	tag      string
	module   string // set by `connected: true`: takes what is connected to this module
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

// connect reads a declaration's `connect:`: the name of a connection of
// the module the declaration is in. It returns the module that takes it
// in and the connection's id, and whether the project turned it off for
// this host.
func (c *compiler) connect(m *Manifest, d *Decl, scope map[string]any) (to, id string, off bool, err error) {
	raw, set := d.Meta["connect"]
	if !set {
		return "", "", false, nil
	}
	v, err := renderAny(raw, scope)
	if err != nil {
		return "", "", false, err
	}
	name := strings.TrimSpace(fmt.Sprint(v))
	mod := c.mods.moduleOf(m.Path)
	if mod == nil {
		return "", "", false, fmt.Errorf("connect is for the resources of a module, which says in its module.yaml what it connects to; in your own manifests, use export with a tag")
	}
	con, ok := mod.Connections[name]
	if !ok {
		names := make([]string, 0, len(mod.Connections))
		for n := range mod.Connections {
			names = append(names, n)
		}
		sort.Strings(names)
		return "", "", false, fmt.Errorf("the module %s has no connection %q in its module.yaml (it has: %s)", mod.Name, name, strings.Join(names, ", "))
	}
	id = ConnectionID(mod.Name, name)
	offs := offList(scope[ConnectionsOffVar])
	if c.in.Inventory != nil {
		offs = append(offs, c.in.Inventory.ConnectionsOff(c.in.Host)...)
	}
	return con.To, id, contains(offs, id), nil
}

// export sets a resource aside for other hosts. It is worked out here as
// far as that takes this host: its templates and files are read now, so
// that what travels is plain content. A use of a composite type travels
// as its parameters, and becomes its resources where it is collected.
func (c *compiler) export(m *Manifest, d *Decl, tag, to, conn, title string, attrs map[string]any, rels map[string][]string, scope map[string]any, origin string) error {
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
	e := Exported{Host: c.in.Host.Name, Tag: tag, Type: d.Type, Title: title, Attrs: merge(attrs), Origin: origin, To: to, Connection: conn}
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
		case "connected":
			if truthy(v) {
				mod := c.mods.moduleOf(m.Path)
				if mod == nil {
					return fail("connected is for a module's collect: it takes in what other modules connect to that module. In your own manifests, collect by tag")
				}
				col.module = mod.Name
			}
		case "where":
			// A condition: kept as written, judged per exported resource.
			col.where = fmt.Sprint(raw)
		default:
			return fail("unknown key %q (expected tag, connected, where, and require, before, notify, subscribe, rollback, when)", key)
		}
	}
	if col.module != "" && col.tag != "" {
		return fail("a collect is given connected or a tag, not both")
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
		done := Collected{Types: col.types, Tag: col.tag, Where: col.where, Origin: col.origin, Took: []Taken{}, Module: col.module}
		for _, e := range offered {
			if !fits(col.types, col.tag, col.module, e) {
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
			done.Took = append(done.Took, Taken{Host: e.Host, Type: e.Type, Title: e.Title})
			origin := fmt.Sprintf("%s (exported by %s at %s)", col.origin, e.Host, e.Origin)
			attrs, _ := wholeNumbers(merge(e.Attrs)).(map[string]any)
			if err := c.emit(e.Type, e.Title, attrs, col.rels, col.rollback, col.scope, origin, col.dir); err != nil {
				return err
			}
		}
		c.collected = append(c.collected, done)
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

// collectedDir is where, in the directory of exported resources, it is
// kept what each host collected. A directory of its own: LoadExports
// reads the files next to it.
const collectedDir = "collected"

// SaveCollected keeps what a host's collects took in at this compilation.
// asOf is when it looked at what the others export, which is from before
// it read them: what changes after that, it has not seen. A host without a collect leaves no file.
func SaveCollected(dir, host string, list []Collected, asOf time.Time) error {
	file, err := exportFile(filepath.Join(dir, collectedDir), host)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(CollectedBy{Host: host, Time: asOf.UTC().Format(time.RFC3339Nano), Collects: list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".collected-*")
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

// LoadCollected returns what every host that still counts collected.
func LoadCollected(dir string, known func(host string) bool) ([]CollectedBy, error) {
	dir = filepath.Join(dir, collectedDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []CollectedBy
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
		var by CollectedBy
		if err := json.Unmarshal(b, &by); err != nil {
			return nil, fmt.Errorf("%s: %v", filepath.Join(dir, name), err)
		}
		by.Host = host
		all = append(all, by)
	}
	return all, nil
}

// ExportsChanged says when each host's exports last changed: SaveExports
// leaves a file alone that already says the same.
func ExportsChanged(dir string) map[string]time.Time {
	out := map[string]time.Time{}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			out[strings.TrimSuffix(name, ".json")] = info.ModTime()
		}
	}
	return out
}

// Shared is everything there is to show of exported resources: what each
// host offers, who took it in, and what each collect is still waiting
// for.
type Shared struct {
	Exports  []SharedExport  `json:"exports"`
	Collects []SharedCollect `json:"collects"`
}

// SharedExport is an exported resource and the hosts that took it in.
type SharedExport struct {
	Host    string   `json:"host"`
	Tag     string   `json:"tag,omitempty"`
	Type    string   `json:"type"`
	Title   string   `json:"title"`
	Origin  string   `json:"origin"`
	Changed string   `json:"changed,omitempty"` // when this host's exports last changed
	TakenBy []string `json:"taken_by"`
	// Connection and To are set for what a module connects to another
	// module: which connection it is, and the module that takes it in.
	Connection string `json:"connection,omitempty"`
	To         string `json:"to,omitempty"`
}

// SharedCollect is a collect of a host. Behind says that what it took in
// is no longer what there is to take: it catches up at the host's next
// run.
type SharedCollect struct {
	Host   string   `json:"host"`
	Types  []string `json:"types"`
	Tag    string   `json:"tag,omitempty"`
	Where  string   `json:"where,omitempty"`
	Origin string   `json:"origin"`
	Time   string   `json:"time"`
	Took   []Taken  `json:"took"`
	Behind bool     `json:"behind"`
	// Module is set for a collect of what is connected to that module.
	Module string `json:"module,omitempty"`
}

// LoadShared puts together what is kept in dir. It shows names and where
// things were declared, never what a resource holds.
func LoadShared(dir string, known func(host string) bool) (*Shared, error) {
	exported, err := LoadExports(dir, known)
	if err != nil {
		return nil, err
	}
	collected, err := LoadCollected(dir, known)
	if err != nil {
		return nil, err
	}
	changed := ExportsChanged(dir)
	out := &Shared{Exports: []SharedExport{}, Collects: []SharedCollect{}}
	takenBy := map[string][]string{}
	offered := map[string]bool{}
	key := func(host, typ, title string) string { return host + "\x00" + typ + "\x00" + title }
	for _, e := range exported {
		offered[key(e.Host, e.Type, e.Title)] = true
	}
	for _, by := range collected {
		when, _ := time.Parse(time.RFC3339Nano, by.Time)
		for _, col := range by.Collects {
			sc := SharedCollect{Host: by.Host, Types: col.Types, Tag: col.Tag, Where: col.Where, Origin: col.Origin, Time: by.Time, Took: col.Took, Module: col.Module}
			if sc.Took == nil {
				sc.Took = []Taken{}
			}
			has := map[string]bool{}
			for _, t := range col.Took {
				k := key(t.Host, t.Type, t.Title)
				has[k] = true
				if offered[k] {
					takenBy[k] = append(takenBy[k], by.Host)
				} else {
					sc.Behind = true // it still has what is no longer exported
				}
			}
			// Something that fits and was exported, or changed, after
			// this host last looked. A `where` may yet leave it out: that
			// shows at the next run, which is all "behind" promises.
			for _, e := range exported {
				if !fits(col.Types, col.Tag, col.Module, e) {
					continue
				}
				// Its own exports it always has as they are.
				if e.Host != by.Host && changed[e.Host].After(when) {
					sc.Behind = true
				}
			}
			out.Collects = append(out.Collects, sc)
		}
	}
	for _, e := range exported {
		se := SharedExport{Host: e.Host, Tag: e.Tag, Type: e.Type, Title: e.Title, Origin: e.Origin, TakenBy: []string{}, Connection: e.Connection, To: e.To}
		if t, ok := changed[e.Host]; ok {
			se.Changed = t.UTC().Format(time.RFC3339)
		}
		seen := map[string]bool{}
		for _, h := range takenBy[key(e.Host, e.Type, e.Title)] {
			if !seen[h] {
				seen[h] = true
				se.TakenBy = append(se.TakenBy, h)
			}
		}
		sort.Strings(se.TakenBy)
		out.Exports = append(out.Exports, se)
	}
	sort.SliceStable(out.Exports, func(a, b int) bool {
		x, y := out.Exports[a], out.Exports[b]
		if x.Tag != y.Tag {
			return x.Tag < y.Tag
		}
		if x.Host != y.Host {
			return x.Host < y.Host
		}
		return x.Type+x.Title < y.Type+y.Title
	})
	sort.SliceStable(out.Collects, func(a, b int) bool {
		x, y := out.Collects[a], out.Collects[b]
		if x.Tag != y.Tag {
			return x.Tag < y.Tag
		}
		return x.Host < y.Host
	})
	return out, nil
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
