package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nxtw/fleetreeve/internal/compile"
	"github.com/nxtw/fleetreeve/internal/pull"
	"gopkg.in/yaml.v3"
)

// renameHost gives a host another name: in the inventory and the data
// that is the host's own, on the host (its token, its certificate, the
// name it reports under) and at the server. It is what a host that was
// known by a short name is given its full name with.
//
// It leaves no step that cannot be done again: when the host cannot be
// reached, the inventory already has the new name and `fleetreeve enroll
// <new> -new-cert` finishes the work.
func renameHost(ctx context.Context, o *options) error {
	if len(o.args) != 2 {
		return fmt.Errorf("usage: fleetreeve rename-host <name> <full name> [-i inventory] [-plan]")
	}
	old, name := o.args[0], o.args[1]
	if err := compile.FullName(name); err != nil {
		return err
	}
	if name == "localhost" {
		return fmt.Errorf("localhost is the machine a command is run on, not a name for a host")
	}
	if o.inventory == "" {
		// Where the settings file is, is where the inventory is.
		dir := "."
		if o.config != "" {
			dir = filepath.Dir(o.config)
		}
		if p := filepath.Join(dir, "inventory.yaml"); isRegular(p) {
			o.inventory = p
		} else {
			return fmt.Errorf("which inventory? give -i <file>, or run this where inventory.yaml is")
		}
	}
	inv, err := compile.LoadInventoryAnyNames(o.inventory)
	if err != nil {
		return err
	}
	if _, ok := inv.Host(name); ok {
		if _, both := inv.Host(old); both {
			return fmt.Errorf("%s: there is a host %s already, besides %s", o.inventory, name, old)
		}
		// Done before, as far as the inventory goes: the rest again.
		fmt.Printf("%s has %s already; finishing what is left.\n", o.inventory, name)
	} else if _, ok := inv.Host(old); !ok {
		return fmt.Errorf("%s has no host %s", o.inventory, old)
	}
	h, renamed := inv.Host(name)
	hadAddress := true
	if !renamed {
		h, _ = inv.Host(old)
		hadAddress = h.Address != old
	}

	text, err := os.ReadFile(o.inventory)
	if err != nil {
		return err
	}
	edited := text
	if !renamed {
		if edited, err = renameInInventory(text, old, name); err != nil {
			return fmt.Errorf("%s: %v", o.inventory, err)
		}
	}
	dir := filepath.Dir(o.inventory)
	var dataFrom, dataTo string
	for _, ext := range []string{".yaml", ".yml"} {
		p := filepath.Join(dir, "data", "hosts", old+ext)
		if isRegular(p) {
			dataFrom, dataTo = p, filepath.Join(dir, "data", "hosts", name+ext)
			if _, err := os.Lstat(dataTo); err == nil {
				return fmt.Errorf("%s is there already; it would be replaced by %s", dataTo, dataFrom)
			}
		}
	}
	serverKnown := o.server != "" && o.secretFile != ""

	if o.plan {
		fmt.Printf("Would rename %s to %s:\n", old, name)
		if !renamed {
			fmt.Printf("  - %s: the host and its place in the groups\n", o.inventory)
		}
		if dataFrom != "" {
			fmt.Printf("  - %s becomes %s\n", dataFrom, dataTo)
		}
		if serverKnown {
			fmt.Printf("  - the host itself: enrolled as %s, with a new token and certificate (fleetreeve enroll %s -new-cert)\n", name, name)
			fmt.Printf("  - the server at %s: %s is forgotten\n", o.server, old)
		}
		return nil
	}

	if !renamed {
		if err := writeLike(o.inventory, edited, o.inventory, 0o644); err != nil {
			return err
		}
		step("%s: %s is now %s", o.inventory, old, name)
	}
	if dataFrom != "" {
		if err := os.Rename(dataFrom, dataTo); err != nil {
			return err
		}
		step("%s is now %s", dataFrom, dataTo)
	}
	// Other places that say the old name are for a person to judge: a
	// condition, a target, an address.
	if left := mentions(dir, old, name); len(left) > 0 {
		fmt.Printf("  ! The old name is still written here; change it where the host is meant:\n")
		for _, l := range left {
			fmt.Printf("      %s\n", l)
		}
	}
	if !serverKnown {
		fmt.Printf("\nNo server is set here (server and secret-file), so the host itself was not touched.\n")
		return nil
	}

	// The host: its name is in its token and its certificate, so it is
	// enrolled anew. That also makes the new name known to the server.
	if !hadAddress {
		fmt.Printf("  · The host was reached as %s and is now reached as %s.\n", old, name)
	}
	args := []string{"enroll", name, "-new-cert"}
	fmt.Printf("\nThe host itself (fleetreeve %s):\n", strings.Join(args, " "))
	enroll := exec.CommandContext(ctx, selfPath(), args...)
	enroll.Dir = dir
	enroll.Env = append(os.Environ(), renamingEnv+"="+old)
	enroll.Stdin, enroll.Stdout, enroll.Stderr = os.Stdin, os.Stdout, os.Stderr
	enrollErr := enroll.Run()

	// The server: the old name has no host any more. Its certificate is
	// revoked and its registration, if it had one, withdrawn.
	secret, _, err := pull.LoadSecret(o.secretFile, false)
	if err == nil {
		var c *pull.Client
		if c, err = pull.NewClient(o.server, old, "", o.ca, o.insecure); err == nil {
			err = c.UnregisterHost(ctx, pull.AdminToken(secret), old)
		}
	}
	if err != nil {
		fmt.Printf("  ! The server was not told to forget %s: %v\n", old, err)
	} else {
		step("The server has forgotten %s", old)
	}
	// A server older than this command keeps the host's last reports
	// under the old name; where it runs on this machine they are within
	// reach.
	pull.RemoveReports(setupData+"/reports", old)
	if enrollErr != nil {
		return fmt.Errorf("%s is called %s here now, but the host itself was not reached (see above), and until it is it runs from what it had. When it can be reached:\n  fleetreeve enroll %s -new-cert\n(in %s). A host that is not reached over SSH takes, on the host: sudo fleetreeve install -server %s -host %s -new-cert -join <fleetreeve token -join>", old, name, name, dir, o.server, name)
	}
	fmt.Printf("\n%s is %s now. What it reported under its old name stays in the log; its status starts anew with its next run.\n", old, name)
	return nil
}

// renameInInventory changes a host's name where an inventory names it:
// as a key under `hosts` and as a member of groups. Only those words
// change; comments and layout stay as they were written.
func renameInInventory(text []byte, old, name string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("not an inventory")
	}
	var at []*yaml.Node
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i].Value, root.Content[i+1]
		switch key {
		case "hosts":
			for j := 0; j+1 < len(val.Content); j += 2 {
				if val.Content[j].Value == old {
					at = append(at, val.Content[j])
				}
			}
		case "groups":
			for j := 0; j+1 < len(val.Content); j += 2 {
				g := val.Content[j+1]
				for k := 0; k+1 < len(g.Content); k += 2 {
					if g.Content[k].Value != "hosts" {
						continue
					}
					for _, m := range g.Content[k+1].Content {
						if m.Kind == yaml.ScalarNode && m.Value == old {
							at = append(at, m)
						}
					}
				}
			}
		}
	}
	if len(at) == 0 {
		return nil, fmt.Errorf("host %s is not written in it", old)
	}
	// From the end of the file backwards, so that places found earlier
	// stay where they were.
	sort.Slice(at, func(a, b int) bool {
		if at[a].Line != at[b].Line {
			return at[a].Line > at[b].Line
		}
		return at[a].Column > at[b].Column
	})
	lines := bytes.SplitAfter(text, []byte("\n"))
	for _, n := range at {
		if n.Line < 1 || n.Line > len(lines) {
			return nil, fmt.Errorf("line %d: cannot change %s here by itself; change it by hand", n.Line, old)
		}
		line := lines[n.Line-1]
		col := n.Column - 1
		if col < len(line) && (line[col] == '"' || line[col] == '\'') {
			col++
		}
		if col < 0 || col > len(line) || !bytes.HasPrefix(line[col:], []byte(old)) {
			return nil, fmt.Errorf("line %d: cannot change %s here by itself; change it by hand", n.Line, old)
		}
		lines[n.Line-1] = append(append(append([]byte{}, line[:col]...), name...), line[col+len(old):]...)
	}
	out := bytes.Join(lines, nil)
	// What was written must say what was meant.
	var check yaml.Node
	if err := yaml.Unmarshal(out, &check); err != nil {
		return nil, fmt.Errorf("cannot change %s here by itself; change it by hand", old)
	}
	return out, nil
}

// mentions lists the lines of the project's own files that still say the
// old name: for a person to look at, since only they know which of them
// mean the host. Modules are other people's and are left out.
func mentions(dir, old, name string) []string {
	word := regexp.MustCompile(`(^|[^A-Za-z0-9.-])` + regexp.QuoteMeta(old) + `($|[^A-Za-z0-9-])`)
	var files []string
	for _, pat := range []string{"*.yaml", "*.yml", "data/*.yaml", "data/*/*.yaml", "data/*/*/*.yaml"} {
		m, _ := filepath.Glob(filepath.Join(dir, pat))
		files = append(files, m...)
	}
	sort.Strings(files)
	var out []string
	for _, f := range files {
		base := filepath.Base(f)
		if base == "modules.yaml" || base == "modules.lock" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(b), "\n") {
			// The new name starts with the old one more often than not.
			if word.MatchString(strings.ReplaceAll(line, name, "")) {
				out = append(out, fmt.Sprintf("%s:%d: %s", f, i+1, strings.TrimSpace(line)))
				if len(out) == 20 {
					return append(out, "…")
				}
			}
		}
	}
	return out
}

// renamingEnv tells the enrolment that a rename runs, and from which
// name: the inventory may still have other hosts waiting to be renamed,
// and the host is to keep what it knows under its new name.
const renamingEnv = "FLEETREEVE_RENAMING"

// shortNamesOf lists the hosts of a server's configuration that are not
// called by their full name: those of its inventory and those that were
// registered with it.
func shortNamesOf(inventory, registry string) []string {
	var out []string
	if inv, err := compile.LoadInventoryAnyNames(inventory); err == nil {
		out = inv.ShortNames()
	}
	entries, _ := pull.LoadHosts(registry)
	for _, e := range entries {
		if compile.FullName(e.Name) != nil && !contains(out, e.Name) {
			out = append(out, e.Name)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}
