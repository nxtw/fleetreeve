package compile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/nxtw/fleetreeve/internal/core"
	"github.com/nxtw/fleetreeve/internal/types"
)

// Modules extend fleetreeve without changing it. A module is a directory:
//
//	modules/acme.nginx/
//	  module.yaml        name, version, description
//	  roles/main.yaml    manifests to include:  - module: acme.nginx
//	  roles/tls.yaml                            - {module: acme.nginx, role: tls}
//	  types/vhost.yaml   resource types, used as  - acme.nginx.vhost: www
//	  types/…            and the scripts and templates they need
//	  templates/ files/
//
// A type is either composite - a parameterised bundle of other resources,
// expanded while compiling - or a script: a program that checks and
// applies the resource on the node (see types.NewScript).
//
// Modules are looked for in `modules/` next to the manifest, then in the
// directories of $FLEETREEVE_MODULES, then in ~/.fleetreeve/modules and
// /usr/share/fleetreeve/modules. The first one found under a name wins.

// Module is an installed module.
type Module struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
	// Vars are the module's defaults: variables its roles and types can
	// rely on, overridden by anything the project sets.
	Vars map[string]any `yaml:"vars"`
	// Connections are what the module can offer to other modules: see
	// Connection.
	Connections map[string]Connection `yaml:"connections"`
	Dir         string                `yaml:"-"`
	Types       map[string]*ModuleType
	Roles       []string
}

// Connection is something a module's hosts offer to the hosts of another
// module: a host with node_exporter offers itself as a target to the
// hosts with Prometheus. It exists as soon as both modules are in use,
// with nothing to set: resources of the module that say `connect: <name>`
// are exported, and the other module takes them in with a `collect` that
// says `connected: true`. A project turns one off with the variable
// connections_off (see ConnectionsOff).
type Connection struct {
	To          string `yaml:"to" json:"to"`
	Description string `yaml:"description" json:"description"`
}

// ConnectionID names a connection across modules.
func ConnectionID(module, name string) string { return module + "/" + name }

var connectionName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ConnectionsOffVar is the variable that lists connections not to make:
// for every host in the inventory's own variables, for a group or a host
// in theirs. What the levels say adds up.
const ConnectionsOffVar = "connections_off"

func offList(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		if x != "" {
			out = append(out, x)
		}
	case []any:
		for _, e := range x {
			out = append(out, fmt.Sprint(e))
		}
	case []string:
		out = append(out, x...)
	}
	return out
}

// ConnectionsOff lists the connections the inventory turns off for a
// host, at any level.
func (inv *Inventory) ConnectionsOff(h *Host) []string {
	seen := map[string]bool{}
	var out []string
	for _, layer := range inv.VarLayers(h) {
		for _, id := range offList(layer.Vars[ConnectionsOffVar]) {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

// moduleOf says which module a manifest is part of, nil for the
// project's own.
func (s *moduleSet) moduleOf(path string) *Module {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	for _, m := range s.mods {
		dir, err := filepath.Abs(m.Dir)
		if err == nil && strings.HasPrefix(abs, dir+string(filepath.Separator)) {
			return m
		}
	}
	return nil
}

// ModuleType is a resource type defined by a module.
type ModuleType struct {
	Name   string // fully qualified: module.type
	Module *Module
	Doc    string
	Params map[string]core.ParamDef
	Schema core.Schema
	File   string // the definition, for messages and relative paths

	// One of the two:
	Resources []Decl        // composite
	Script    *core.TypeDef // script
}

// Kind says what a type is made of.
func (t *ModuleType) Kind() string {
	if t.Script != nil {
		return "script"
	}
	return "composite"
}

var moduleName = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)
var typeName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidModuleName reports whether a name has the form namespace.name.
func ValidModuleName(name string) bool { return moduleName.MatchString(name) }

// ModulePath lists where modules are looked for, for a manifest.
func ModulePath(manifest string) []string {
	dirs := []string{filepath.Join(filepath.Dir(manifest), "modules")}
	dirs = append(dirs, filepath.SplitList(os.Getenv("FLEETREEVE_MODULES"))...)
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".fleetreeve", "modules"))
	}
	return append(dirs, "/usr/share/fleetreeve/modules")
}

// LoadModules reads every module on the path. Earlier directories win.
func LoadModules(dirs []string) (map[string]*Module, error) {
	mods := map[string]*Module{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // not every directory on the path has to exist
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if _, seen := mods[e.Name()]; seen {
				continue
			}
			mdir := filepath.Join(dir, e.Name())
			if _, err := os.Stat(filepath.Join(mdir, "module.yaml")); err != nil {
				continue
			}
			m, err := LoadModule(mdir)
			if err != nil {
				return nil, err
			}
			mods[m.Name] = m
		}
	}
	return mods, nil
}

// LoadModule reads one module directory.
func LoadModule(dir string) (*Module, error) {
	b, err := os.ReadFile(filepath.Join(dir, "module.yaml"))
	if err != nil {
		return nil, fmt.Errorf("%s is not a module: %v", dir, err)
	}
	m := &Module{Dir: dir, Types: map[string]*ModuleType{}}
	if err := yaml.Unmarshal(b, m); err != nil {
		return nil, fmt.Errorf("%s/module.yaml: %v", dir, err)
	}
	if !ValidModuleName(m.Name) {
		return nil, fmt.Errorf("%s/module.yaml: name %q must have the form namespace.name, in lower case", dir, m.Name)
	}
	for name, c := range m.Connections {
		if !connectionName.MatchString(name) {
			return nil, fmt.Errorf("%s/module.yaml: connections: %q is not a name (lower case letters, digits and _)", dir, name)
		}
		if !ValidModuleName(c.To) {
			return nil, fmt.Errorf("%s/module.yaml: connections: %s: to: %q is not the name of a module", dir, name, c.To)
		}
		if strings.TrimSpace(c.Description) == "" {
			return nil, fmt.Errorf("%s/module.yaml: connections: %s needs a description: one line that says what it does, for the people who see it in the console", dir, name)
		}
	}
	if base := filepath.Base(dir); base != m.Name {
		return nil, fmt.Errorf("%s: the directory must be called %s, like the module in it", dir, m.Name)
	}
	roles, _ := filepath.Glob(filepath.Join(dir, "roles", "*.yaml"))
	for _, r := range roles {
		m.Roles = append(m.Roles, strings.TrimSuffix(filepath.Base(r), ".yaml"))
		// A role that cannot be read is reported where it is used; one
		// that can, is held to what a module owes its users.
		if role, err := loadManifest(r); err == nil {
			for i := range role.Resources {
				if err := needsUndo(&role.Resources[i]); err != nil {
					return nil, fmt.Errorf("%s:%d: %v", r, role.Resources[i].Line, err)
				}
			}
		}
	}
	defs, _ := filepath.Glob(filepath.Join(dir, "types", "*.yaml"))
	for _, f := range defs {
		t, err := loadType(m.Name, f)
		if err != nil {
			return nil, err
		}
		t.Module = m
		m.Types[t.Name] = t
	}
	return m, nil
}

func loadType(module, file string) (*ModuleType, error) {
	short := strings.TrimSuffix(filepath.Base(file), ".yaml")
	if !typeName.MatchString(short) {
		return nil, fmt.Errorf("%s: a type's file name must be a lower-case word", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Description string                   `yaml:"description"`
		Params      map[string]core.ParamDef `yaml:"params"`
		Script      string                   `yaml:"script"`
		Refresh     bool                     `yaml:"refresh"`
		Resources   yaml.Node                `yaml:"resources"`
		Remove      yaml.Node                `yaml:"remove"`
		RemoveAll   yaml.Node                `yaml:"remove_all"`
	}
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s: %v", file, err)
	}
	t := &ModuleType{Name: module + "." + short, Doc: raw.Description, Params: raw.Params, File: file}
	if t.Schema, err = core.ParamSchema(raw.Params); err != nil {
		return nil, fmt.Errorf("%s: %v", file, err)
	}
	for p := range raw.Params {
		if metaKeys[p] || p == "title" {
			return nil, fmt.Errorf("%s: a parameter cannot be called %q", file, p)
		}
	}
	hasResources := raw.Resources.Kind == yaml.SequenceNode
	switch {
	case raw.Script != "" && hasResources:
		return nil, fmt.Errorf("%s: a type has either a script or resources, not both", file)
	case raw.Script != "":
		program, err := os.ReadFile(filepath.Join(filepath.Dir(file), raw.Script))
		if err != nil {
			return nil, fmt.Errorf("%s: script: %v", file, err)
		}
		t.Script = &core.TypeDef{Name: t.Name, Doc: t.Doc, Params: raw.Params, Script: string(program), Refresh: raw.Refresh}
		// A type says how a resource of it is taken from a host again:
		// that is not something fleetreeve can work out from a script.
		if t.Script.Remove, err = removalOf(&raw.Remove, t.Schema); err != nil {
			return nil, fmt.Errorf("%s: remove: %v", file, err)
		}
		if t.Script.Remove == nil {
			return nil, fmt.Errorf("%s: the type does not say how a resource of it is removed from a host that it leaves the configuration of. Add one of:\n  remove: {ensure: absent}   the parameters that take it away (the script is run with them)\n  remove: keep               it is data and stays (remove_all says how it goes when a resource says remove: all)\n  remove: none               it leaves nothing on a host", file)
		}
		if t.Script.RemoveAll, err = removalOf(&raw.RemoveAll, t.Schema); err != nil {
			return nil, fmt.Errorf("%s: remove_all: %v", file, err)
		}
	case hasResources:
		if raw.Remove.Kind != 0 || raw.RemoveAll.Kind != 0 {
			return nil, fmt.Errorf("%s: remove is for a type with a script; this one is removed as the resources it is made of are", file)
		}
		for _, n := range raw.Resources.Content {
			d, err := parseDecl(n)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %v", file, n.Line, err)
			}
			if err := needsUndo(d); err != nil {
				return nil, fmt.Errorf("%s:%d: %v", file, n.Line, err)
			}
			t.Resources = append(t.Resources, *d)
		}
	default:
		return nil, fmt.Errorf("%s: a type needs a script, or resources to be made of", file)
	}
	return t, nil
}

// moduleSet is what a compilation knows about modules.
type moduleSet struct {
	mods  map[string]*Module
	types map[string]*ModuleType
}

func loadModuleSet(manifest string) (*moduleSet, error) {
	mods, err := LoadModules(ModulePath(manifest))
	if err != nil {
		return nil, err
	}
	set := &moduleSet{mods: mods, types: map[string]*ModuleType{}}
	for _, m := range mods {
		for name, t := range m.Types {
			set.types[name] = t
			// Script types become ordinary resource types, so that
			// declarations are validated like any other.
			if t.Script != nil {
				st, err := types.NewScript(t.Script)
				if err != nil {
					return nil, fmt.Errorf("%s: %v", t.File, err)
				}
				core.Register(st)
			}
		}
	}
	return set, nil
}

// typeNames lists the module types, for "did you mean".
func (s *moduleSet) typeNames() []string {
	names := make([]string, 0, len(s.types))
	for n := range s.types {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// role returns the manifest of a module's role, and the module.
func (s *moduleSet) role(module, role string) (string, *Module, error) {
	m, ok := s.mods[module]
	if !ok {
		names := make([]string, 0, len(s.mods))
		for n := range s.mods {
			names = append(names, n)
		}
		return "", nil, fmt.Errorf("module %s is not installed%s (fleetreeve module list shows what is)", module, core.Suggest(module, names))
	}
	if role == "" {
		role = "main"
	}
	for _, r := range m.Roles {
		if r == role {
			return filepath.Join(m.Dir, "roles", role+".yaml"), m, nil
		}
	}
	return "", nil, fmt.Errorf("module %s has no role %q (it has: %s)", module, role, strings.Join(m.Roles, ", "))
}

// composite is one use of a composite type: the resources it expanded
// into stand in for it wherever it is referred to.
type composite struct {
	members []string
	origin  string
}

// removalOf reads what a type says under remove or remove_all: keep, none,
// or the parameters that take a resource away.
func removalOf(n *yaml.Node, schema core.Schema) (*core.Removal, error) {
	switch n.Kind {
	case 0:
		return nil, nil
	case yaml.ScalarNode:
		if n.Value == "keep" || n.Value == "none" {
			return &core.Removal{Mode: n.Value}, nil
		}
		return nil, fmt.Errorf("%q is not keep, none or parameters ({ensure: absent})", n.Value)
	case yaml.MappingNode:
		var raw map[string]any
		if err := n.Decode(&raw); err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("no parameters: say which take a resource away, or keep, or none")
		}
		params := map[string]any{}
		for name, v := range raw {
			a, ok := schema[name]
			if !ok {
				return nil, fmt.Errorf("unknown parameter %q%s", name, core.Suggest(name, core.ParamNames(schema)))
			}
			cv, err := core.Coerce(a.Kind, v)
			if err != nil {
				return nil, fmt.Errorf("parameter %s: %v", name, err)
			}
			params[name] = cv
		}
		return &core.Removal{Mode: "params", Params: params}, nil
	}
	return nil, fmt.Errorf("must be keep, none or parameters ({ensure: absent})")
}

// needsUndo holds a module's exec to saying how it is undone. A module
// is used on hosts its author never sees, and taken from them again: what
// a command left there is known to nobody but the author.
func needsUndo(d *Decl) error {
	if d.Type != "exec" {
		return nil
	}
	if _, ok := d.Attrs["undo"]; ok {
		return nil
	}
	if v, ok := d.Attrs["refreshonly"]; ok && truthy(v) {
		return nil // it only does something for another resource
	}
	return fmt.Errorf("exec %q does not say how it is undone on a host the module is taken from. Add\n  undo: <command>   what takes away what the command made\n  undo: none        when it leaves nothing behind", strings.Join(d.Titles, ", "))
}

// SettingDocs gives what a module says about each of its variables: the
// comment written with it in module.yaml, beside it or above it.
func (m *Module) SettingDocs() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(m.Dir, "module.yaml"))
	if err != nil {
		return out
	}
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 {
		return out
	}
	vars := mapGet(doc.Content[0], "vars")
	if vars == nil || vars.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(vars.Content); i += 2 {
		k, v := vars.Content[i], vars.Content[i+1]
		text := v.LineComment
		if text == "" {
			text = k.LineComment
		}
		if text == "" {
			text = k.HeadComment
		}
		var lines []string
		for _, l := range strings.Split(text, "\n") {
			if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			out[k.Value] = strings.Join(lines, " ")
		}
	}
	return out
}
