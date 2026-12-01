package compile

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Changing an inventory file from a program: the console does it for
// people. The file stays a person's file - what a change does not touch
// is left byte for byte as it was written, comments and layout included.

// InventoryChange is one change to an inventory: to a group, a host, or
// the variables of all hosts. Only what is given changes.
type InventoryChange struct {
	// Kind is "group", "host" or "vars" (the inventory's own variables).
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Remove bool   `json:"remove,omitempty"` // take the group or host out
	// Hosts are a group's members.
	Hosts *[]string `json:"hosts,omitempty"`
	// Modules are what the group or host gets: "acme.nginx", "acme.nginx/tls".
	Modules *[]string `json:"modules,omitempty"`
	// Vars replace the variables of the group, the host or the inventory.
	Vars *map[string]any `json:"vars,omitempty"`
	// Address is how the host is reached; "" for by its name.
	Address *string `json:"address,omitempty"`
}

// Describe says what the change is, for a log.
func (c InventoryChange) Describe() string {
	what := c.Kind + " " + c.Name
	if c.Kind == "vars" {
		what = "the inventory's variables"
	}
	if c.Remove {
		return what + " removed"
	}
	var parts []string
	if c.Hosts != nil {
		parts = append(parts, "hosts: "+strings.Join(*c.Hosts, ", "))
	}
	if c.Modules != nil {
		parts = append(parts, "modules: "+strings.Join(*c.Modules, ", "))
	}
	if c.Address != nil {
		parts = append(parts, "address: "+*c.Address)
	}
	if c.Vars != nil {
		// Names only: a value may be something to keep out of a log.
		names := make([]string, 0, len(*c.Vars))
		for k := range *c.Vars {
			names = append(names, k)
		}
		sort.Strings(names)
		parts = append(parts, "variables: "+strings.Join(names, ", "))
	}
	if len(parts) == 0 {
		return what + " added"
	}
	return what + " (" + strings.Join(parts, "; ") + ")"
}

var groupName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// hostAddress is what a change may give as a host's address: a name or
// an IP address, and so nothing that ssh could read as anything else.
var hostAddress = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:_-]*[A-Za-z0-9])?$`)

// EditInventory applies changes to the text of an inventory and returns
// the new text. The result is an inventory that loads; otherwise the
// change is refused.
func EditInventory(text []byte, changes []InventoryChange) ([]byte, error) {
	for _, c := range changes {
		var err error
		if text, err = editInventory(text, c); err != nil {
			return nil, err
		}
	}
	inv, err := ParseInventory("the inventory", text)
	if err != nil {
		return nil, fmt.Errorf("the change would leave an inventory that cannot be read: %v", err)
	}
	if short := inv.ShortNames(); len(short) > 0 {
		return nil, fmt.Errorf("hosts are called by their full name, with the domain (web1.example.com); these are not: %s", strings.Join(short, ", "))
	}
	return text, nil
}

// touch is a place in the file that one change rewrites: an entry of the
// top level, or of `groups` or `hosts`.
type touch struct {
	parent string // "", "groups" or "hosts"
	name   string
}

func editInventory(text []byte, c InventoryChange) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("not an inventory")
	}
	inv, err := ParseInventory("the inventory", text)
	if err != nil && len(bytes.TrimSpace(text)) > 0 && !strings.Contains(err.Error(), "defines no hosts") {
		return nil, err
	}
	var touched []touch
	// section returns the mapping under a top-level key, made when absent.
	section := func(key string) *yaml.Node {
		v := mapGet(root, key)
		if v == nil || v.Kind != yaml.MappingNode {
			v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(root, key, v)
		}
		return v
	}
	entry := func(sec *yaml.Node, name string) *yaml.Node {
		v := mapGet(sec, name)
		if v == nil || v.Kind != yaml.MappingNode {
			v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(sec, name, v)
		}
		return v
	}
	switch c.Kind {
	case "vars":
		if c.Vars == nil {
			return text, nil
		}
		setValue(root, "vars", *c.Vars)
		touched = append(touched, touch{"", "vars"})
	case "group":
		if !groupName.MatchString(c.Name) || c.Name == "all" {
			return nil, fmt.Errorf("%q cannot be a group's name: letters, digits, _ and -, starting with a letter, and not \"all\"", c.Name)
		}
		if inv != nil {
			if _, clash := inv.Host(c.Name); clash {
				return nil, fmt.Errorf("%q is a host already", c.Name)
			}
		}
		groups := mapGet(root, "groups")
		if c.Remove {
			if groups == nil || mapGet(groups, c.Name) == nil {
				return nil, fmt.Errorf("there is no group %s", c.Name)
			}
			mapSet(groups, c.Name, nil)
			touched = append(touched, touch{"groups", c.Name})
			break
		}
		g := entry(section("groups"), c.Name)
		if c.Hosts != nil {
			for _, h := range *c.Hosts {
				if err := FullName(h); err != nil || h == "localhost" {
					return nil, fmt.Errorf("group %s: %q is not a host's full name", c.Name, h)
				}
			}
			setList(g, "hosts", *c.Hosts, true)
		}
		if c.Modules != nil {
			if err := validModules(*c.Modules); err != nil {
				return nil, err
			}
			setList(g, "modules", *c.Modules, false)
		}
		if c.Vars != nil {
			setValue(g, "vars", *c.Vars)
		}
		touched = append(touched, touch{"groups", c.Name})
	case "host":
		if err := FullName(c.Name); err != nil {
			return nil, err
		} else if c.Name == "localhost" {
			return nil, fmt.Errorf("localhost is the machine a command is run on, not a name for a host")
		}
		if c.Remove {
			found := false
			if hosts := mapGet(root, "hosts"); hosts != nil && mapHas(hosts, c.Name) {
				mapSet(hosts, c.Name, nil)
				touched, found = append(touched, touch{"hosts", c.Name}), true
			}
			// A host that is gone is in no group either.
			if groups := mapGet(root, "groups"); groups != nil && groups.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(groups.Content); i += 2 {
					g := groups.Content[i+1]
					members := mapGet(g, "hosts")
					if members == nil || members.Kind != yaml.SequenceNode {
						continue
					}
					var keep []string
					had := false
					for _, m := range members.Content {
						if m.Value == c.Name {
							had = true
						} else {
							keep = append(keep, m.Value)
						}
					}
					if had {
						setList(g, "hosts", keep, true)
						touched, found = append(touched, touch{"groups", groups.Content[i].Value}), true
					}
				}
			}
			if !found {
				return nil, fmt.Errorf("there is no host %s in the inventory file", c.Name)
			}
			break
		}
		if inv != nil && inv.HasGroup(c.Name) {
			return nil, fmt.Errorf("%q is a group already", c.Name)
		}
		hosts := section("hosts")
		if !mapHas(hosts, c.Name) {
			mapSet(hosts, c.Name, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"})
		}
		if c.Address != nil || c.Modules != nil || c.Vars != nil {
			h := entry(hosts, c.Name)
			if c.Address != nil {
				if *c.Address != "" && !hostAddress.MatchString(*c.Address) {
					return nil, fmt.Errorf("host %s: %q is not an address", c.Name, *c.Address)
				}
				if *c.Address == "" || *c.Address == c.Name {
					mapSet(h, "address", nil)
				} else {
					mapSet(h, "address", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: *c.Address})
				}
			}
			if c.Modules != nil {
				if err := validModules(*c.Modules); err != nil {
					return nil, err
				}
				setList(h, "modules", *c.Modules, false)
			}
			if c.Vars != nil {
				setValue(h, "vars", *c.Vars)
			}
			if len(h.Content) == 0 {
				mapSet(hosts, c.Name, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"})
			}
		}
		touched = append(touched, touch{"hosts", c.Name})
	default:
		return nil, fmt.Errorf("unknown kind of change %q (group, host or vars)", c.Kind)
	}
	if out, ok := spliceInventory(text, root, touched); ok {
		return out, nil
	}
	// A file laid out in a way that cannot be changed in places is
	// written anew as a whole; comments stay, blank lines do not.
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	enc.Close()
	return buf.Bytes(), nil
}

func mapIndex(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func mapHas(m *yaml.Node, key string) bool { return mapIndex(m, key) >= 0 }

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if i := mapIndex(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

// mapSet sets a key of a mapping, adds it at the end, or (nil) removes it.
func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	i := mapIndex(m, key)
	switch {
	case i >= 0 && v == nil:
		m.Content = append(m.Content[:i:i], m.Content[i+2:]...)
	case i >= 0:
		m.Content[i+1] = v
	case v != nil:
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
	}
}

// setList sets a list of names under a key, keeping the nodes (and so the
// comments) of the names that were there. An empty list removes the key,
// unless keepEmpty: a group keeps its `hosts: []`.
func setList(m *yaml.Node, key string, list []string, keepEmpty bool) {
	old := mapGet(m, key)
	if len(list) == 0 && !keepEmpty {
		mapSet(m, key, nil)
		return
	}
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	had := map[string]*yaml.Node{}
	if old != nil && old.Kind == yaml.SequenceNode {
		n.Style, n.HeadComment, n.LineComment, n.FootComment = old.Style, old.HeadComment, old.LineComment, old.FootComment
		for _, e := range old.Content {
			had[e.Value] = e
		}
	}
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s] {
			continue
		}
		seen[s] = true
		if e, ok := had[s]; ok {
			n.Content = append(n.Content, e)
		} else {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s})
		}
	}
	mapSet(m, key, n)
}

// setValue sets variables under a key; none removes the key. Variables
// that did not change keep their nodes, and with them their comments.
func setValue(m *yaml.Node, key string, vars map[string]any) {
	if len(vars) == 0 {
		mapSet(m, key, nil)
		return
	}
	n := &yaml.Node{}
	if err := n.Encode(vars); err != nil {
		return
	}
	if old := mapGet(m, key); old != nil && old.Kind == yaml.MappingNode {
		kept := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: old.Style, HeadComment: old.HeadComment, LineComment: old.LineComment, FootComment: old.FootComment}
		// In the order they were written, then the new ones by name.
		for i := 0; i+1 < len(old.Content); i += 2 {
			k := old.Content[i]
			if nv := mapGet(n, k.Value); nv != nil {
				var was any
				if old.Content[i+1].Decode(&was) == nil && sameYAML(was, vars[k.Value]) {
					nv = old.Content[i+1]
				}
				kept.Content = append(kept.Content, k, nv)
			}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if !mapHas(kept, n.Content[i].Value) {
				kept.Content = append(kept.Content, n.Content[i], n.Content[i+1])
			}
		}
		n = kept
	}
	mapSet(m, key, n)
}

func sameYAML(a, b any) bool {
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// spliceInventory writes the touched entries of a changed document into
// the text it was read from, and leaves every other line alone. It says
// no when the file is not laid out as a block of entries one below the
// other, which is what the positions it works with assume.
func spliceInventory(text []byte, root *yaml.Node, touched []touch) ([]byte, bool) {
	var orig yaml.Node
	if yaml.Unmarshal(text, &orig) != nil || len(orig.Content) == 0 || orig.Content[0].Kind != yaml.MappingNode {
		return nil, false // nothing there yet: the whole of it is new
	}
	oroot := orig.Content[0]
	if oroot.Style&yaml.FlowStyle != 0 {
		return nil, false
	}
	lines := bytes.SplitAfter(text, []byte("\n"))
	if n := len(lines); n > 0 && len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	if n := len(lines); n > 0 && !bytes.HasSuffix(lines[n-1], []byte("\n")) {
		lines[n-1] = append(append([]byte{}, lines[n-1]...), '\n')
	}
	blank := func(i int) bool { // line i (1-based) holds nothing but a comment, or nothing
		t := bytes.TrimSpace(lines[i-1])
		return len(t) == 0 || t[0] == '#'
	}
	// span gives the lines [from, to) an entry of a mapping takes, given
	// the line at which whatever follows the mapping starts.
	span := func(m *yaml.Node, i, after int) (from, to int, ok bool) {
		k := m.Content[i]
		from, to = k.Line, after
		if i+2 < len(m.Content) {
			to = m.Content[i+2].Line
		}
		if from < 1 || to > len(lines)+1 || to <= from {
			return 0, 0, false
		}
		for to-1 > from && blank(to-1) {
			to--
		}
		return from, to, true
	}
	// after gives the line at which what follows a top-level key starts.
	after := func(i int) int {
		if i+2 < len(oroot.Content) {
			return oroot.Content[i+2].Line
		}
		return len(lines) + 1
	}
	type edit struct {
		from, to int // lines [from, to) are replaced
		with     []byte
	}
	var edits []edit
	done := map[touch]bool{}
	for _, t := range touched {
		if done[t] {
			continue
		}
		done[t] = true
		om, nm, indent, end := oroot, root, 0, len(lines)+1
		var appendTo []byte // set when the section itself is new
		if t.parent != "" {
			pi := mapIndex(oroot, t.parent)
			nm = mapGet(root, t.parent)
			if nm == nil {
				return nil, false
			}
			switch {
			case pi < 0:
				// The section is new: it goes at the end of the file.
				om, appendTo = nil, []byte(t.parent+":\n")
				indent = 2
			case oroot.Content[pi+1].Kind == yaml.MappingNode && oroot.Content[pi+1].Style&yaml.FlowStyle == 0 && len(oroot.Content[pi+1].Content) > 0:
				om, end = oroot.Content[pi+1], after(pi)
				indent = om.Content[0].Column - 1
				if om.Content[0].Line == oroot.Content[pi].Line {
					return nil, false
				}
			case oroot.Content[pi+1].Kind == yaml.ScalarNode && oroot.Content[pi+1].Tag == "!!null" && oroot.Content[pi+1].Value == "":
				// `groups:` with nothing under it yet.
				om, indent = nil, 2
				end = oroot.Content[pi].Line + 1
			default:
				return nil, false
			}
		}
		ni := mapIndex(nm, t.name)
		var with []byte
		if ni >= 0 {
			k := *nm.Content[ni]
			k.HeadComment, k.FootComment = "", "" // those lines stay where they are
			v := nm.Content[ni+1]
			one := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{&k, v}}
			var buf bytes.Buffer
			enc := yaml.NewEncoder(&buf)
			enc.SetIndent(2)
			if enc.Encode(one) != nil {
				return nil, false
			}
			enc.Close()
			for _, l := range bytes.SplitAfter(buf.Bytes(), []byte("\n")) {
				if len(l) == 0 {
					continue
				}
				if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
					l = bytes.Replace(l, []byte(": null\n"), []byte(":\n"), 1)
				}
				with = append(append(with, bytes.Repeat([]byte(" "), indent)...), l...)
			}
		}
		oi := -1
		if om != nil {
			oi = mapIndex(om, t.name)
		}
		switch {
		case oi >= 0:
			from, to, ok := span(om, oi, end)
			if !ok {
				return nil, false
			}
			if ni < 0 {
				// Removed: the comment written above it goes with it.
				if hc := om.Content[oi].HeadComment; hc != "" {
					for n := strings.Count(hc, "\n") + 1; n > 0 && from > 1 && blank(from-1) && len(bytes.TrimSpace(lines[from-2])) > 0; n-- {
						from--
					}
				}
			}
			edits = append(edits, edit{from, to, with})
		case ni < 0:
			// Not there before and not there now.
		case appendTo != nil:
			edits = append(edits, edit{len(lines) + 1, len(lines) + 1, append(appendTo, with...)})
		case om == nil:
			edits = append(edits, edit{end, end, with})
		default:
			// A new entry: below the last one of its section.
			last := len(om.Content) - 2
			_, to, ok := span(om, last, end)
			if !ok {
				return nil, false
			}
			edits = append(edits, edit{to, to, with})
		}
	}
	// From the end of the file backwards, so that earlier places stay.
	sort.SliceStable(edits, func(a, b int) bool { return edits[a].from > edits[b].from })
	for i, e := range edits {
		if i > 0 && e.to > edits[i-1].from {
			return nil, false
		}
		var out [][]byte
		out = append(out, lines[:e.from-1]...)
		if len(e.with) > 0 {
			out = append(out, e.with)
		}
		lines = append(out, lines[e.to-1:]...)
	}
	return bytes.Join(lines, nil), true
}
