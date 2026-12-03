package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
	"github.com/nxtw/fleetreeve/internal/pull"
)

const exportsUsage = "usage: fleetreeve exports [tag] -secret-file <file>                 (on the server)\n" +
	"       fleetreeve exports [tag] -exports <dir> [-i inventory]\n" +
	"       fleetreeve exports [tag] -server <url> -secret-file <file>   (from anywhere)"

// exportsCmd shows the exported resources: who exports what, who took it
// in, and what is still waiting for a host's next run.
func exportsCmd(ctx context.Context, o *options) (int, error) {
	var shared *compile.Shared
	switch {
	case o.server != "":
		token := os.Getenv("FLEETREEVE_API_TOKEN")
		if token == "" && o.secretFile != "" {
			secret, _, err := pull.LoadSecret(o.secretFile, false)
			if err != nil {
				return 1, err
			}
			token = pull.APIToken(secret, "read")
		}
		if token == "" {
			return 1, fmt.Errorf("exports -server needs an API token: $FLEETREEVE_API_TOKEN, or -secret-file to derive it")
		}
		client, err := pull.NewClient(o.server, "", "", o.ca, o.insecure)
		if err != nil {
			return 1, err
		}
		b, err := client.Get(ctx, "/v1/exports", token)
		if err != nil {
			return 1, err
		}
		var res pull.ExportsResponse
		if err := json.Unmarshal(b, &res); err != nil {
			return 1, err
		}
		if !res.Enabled {
			return 1, fmt.Errorf("that server keeps no exported resources (serve -exports <dir>)")
		}
		shared = &compile.Shared{Exports: res.Exports, Collects: res.Collects}
	case o.exportStore() != "":
		var known func(string) bool
		if o.inventory != "" {
			inv, _, err := o.hosts()
			if err != nil {
				return 1, err
			}
			if o.hostsDir != "" {
				if err := pull.MergeHosts(inv, o.hostsDir); err != nil {
					return 1, err
				}
			}
			known = func(name string) bool { _, ok := inv.Host(name); return ok }
		}
		var err error
		if shared, err = compile.LoadShared(o.exportStore(), known); err != nil {
			return 1, err
		}
	default:
		return 1, fmt.Errorf("%s", exportsUsage)
	}
	only := ""
	if len(o.args) > 1 {
		return 1, fmt.Errorf("%s", exportsUsage)
	}
	if len(o.args) == 1 {
		only = o.args[0]
	}
	printShared(newUI(o), shared, only, time.Now())
	return 0, nil
}

// connKey marks a group that is a connection between modules, not a tag;
// it sorts them first.
const connKey = "\x01"

// sharedGroup is a tag, with what is exported under it and the collects
// that ask for it.
type sharedGroup struct {
	tag      string
	exports  []compile.SharedExport
	collects []compile.SharedCollect
}

// groupShared sorts exported resources and collects by tag. A collect
// without a tag takes every exported resource of its types, so it is
// listed with each tag that has one of those.
func groupShared(s *compile.Shared) []*sharedGroup {
	by := map[string]*sharedGroup{}
	group := func(tag string) *sharedGroup {
		if by[tag] == nil {
			by[tag] = &sharedGroup{tag: tag}
		}
		return by[tag]
	}
	for _, e := range s.Exports {
		key := e.Tag
		if e.Connection != "" {
			key = connKey + e.Connection + " (to " + e.To + ")"
		}
		g := group(key)
		g.exports = append(g.exports, e)
	}
	for _, c := range s.Collects {
		// What is connected to a module: with every connection to it.
		if c.Module != "" {
			placed := false
			for _, g := range by {
				if len(g.exports) > 0 && g.exports[0].To == c.Module {
					g.collects = append(g.collects, c)
					placed = true
				}
			}
			if !placed {
				g := group(connKey + "what is connected to " + c.Module)
				g.collects = append(g.collects, c)
			}
			continue
		}
		if c.Tag != "" {
			g := group(c.Tag)
			g.collects = append(g.collects, c)
			continue
		}
		placed := false
		for _, g := range by {
			for _, e := range g.exports {
				if e.To == "" && has(c.Types, e.Type) {
					g.collects = append(g.collects, c)
					placed = true
					break
				}
			}
		}
		if !placed {
			g := group("")
			g.collects = append(g.collects, c)
		}
	}
	out := make([]*sharedGroup, 0, len(by))
	for _, g := range by {
		sort.SliceStable(g.collects, func(a, b int) bool { return g.collects[a].Host < g.collects[b].Host })
		out = append(out, g)
	}
	// Tags by name, what has no tag last.
	sort.Slice(out, func(a, b int) bool {
		if (out[a].tag == "") != (out[b].tag == "") {
			return out[b].tag == ""
		}
		return out[a].tag < out[b].tag
	})
	return out
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func printShared(ui *ui, s *compile.Shared, only string, now time.Time) {
	groups := groupShared(s)
	if len(groups) == 0 {
		fmt.Println("No host exports or collects anything yet. A host's exports are known from its first run.")
		return
	}
	shown := 0
	for _, g := range groups {
		if only != "" && strings.TrimPrefix(g.tag, connKey) != only && !strings.HasPrefix(strings.TrimPrefix(g.tag, connKey), only+" ") {
			continue
		}
		if shown > 0 {
			fmt.Println()
		}
		shown++
		name := strings.TrimPrefix(g.tag, connKey)
		if name == "" {
			name = "(without a tag)"
		}
		fmt.Println(ui.c(bold, name))

		fmt.Println("  exported by")
		if len(g.exports) == 0 {
			fmt.Println("    " + ui.c(yellow, "nothing yet") + ": no host that has run exports this")
		}
		hw, rw := 0, 0
		for _, e := range g.exports {
			hw, rw = max(hw, len(e.Host)), max(rw, len(e.Type)+len(e.Title)+2)
		}
		for _, e := range g.exports {
			to := ui.c(yellow, "not taken in by any host")
			if len(g.collects) > 0 {
				to = ui.c(yellow, "not taken in yet")
			}
			if len(e.TakenBy) > 0 {
				to = "taken in by " + strings.Join(e.TakenBy, ", ")
			}
			fmt.Printf("    %-*s  %-*s  %s\n", hw, e.Host, rw, e.Type+"["+e.Title+"]", to)
		}

		fmt.Println("  collected by")
		if len(g.collects) == 0 {
			fmt.Println("    " + ui.c(yellow, "nobody") + ": no host that has run collects this")
		}
		hw = 0
		for _, c := range g.collects {
			hw = max(hw, len(c.Host))
		}
		for _, c := range g.collects {
			state := ui.c(green, "up to date")
			if c.Behind {
				state = ui.c(yellow, "changes arrive at its next run")
			}
			what := strings.Join(c.Types, ", ")
			if c.Where != "" {
				what += " where " + c.Where
			}
			fmt.Printf("    %-*s  %d taken in, %s (last run %s)  %s, %s\n", hw, c.Host, len(c.Took), state, ago(c.Time, now), what, c.Origin)
		}
	}
	if shown == 0 {
		fmt.Printf("Nothing is exported or collected with the tag %q.\n", only)
	}
}

// ago says how long ago a time was, roughly.
func ago(stamp string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "at an unknown time"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
