package cli

import (
	"testing"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// A collect with a tag belongs to that tag, also when nothing is exported
// for it; one without a tag shows with every tag that has its types.
func TestGroupShared(t *testing.T) {
	s := &compile.Shared{
		Exports: []compile.SharedExport{
			{Host: "web1.example.com", Tag: "backends", Type: "line", Title: "a"},
			{Host: "web1.example.com", Tag: "keys", Type: "file", Title: "/k"},
			{Host: "web1.example.com", Type: "line", Title: "untagged"},
		},
		Collects: []compile.SharedCollect{
			{Host: "lb1.example.com", Types: []string{"line"}, Tag: "backends"},
			{Host: "db1.example.com", Types: []string{"line"}, Tag: "backups"},
			{Host: "all1.example.com", Types: []string{"line"}},
		},
	}
	got := map[string][2]int{}
	var order []string
	for _, g := range groupShared(s) {
		got[g.tag] = [2]int{len(g.exports), len(g.collects)}
		order = append(order, g.tag)
	}
	want := map[string][2]int{"backends": {1, 2}, "backups": {0, 1}, "keys": {1, 0}, "": {1, 1}}
	for tag, w := range want {
		if got[tag] != w {
			t.Errorf("tag %q: %d exported and %d collects, expected %d and %d", tag, got[tag][0], got[tag][1], w[0], w[1])
		}
	}
	if len(order) != 4 || order[0] != "backends" || order[3] != "" {
		t.Errorf("order: %q", order)
	}
}
