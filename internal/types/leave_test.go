package types

import (
	"testing"

	"github.com/nxtw/fleetreeve/internal/core"
)

func TestServiceBrought(t *testing.T) {
	r := &core.Resource{Type: "service", Title: "app", Attrs: map[string]any{"name": "app", "ensure": "running", "enabled": true}}
	none := func(string) bool { return false }
	unit := func(id string) bool { return id == "file[/etc/systemd/system/app.service]" }
	start := core.Change{Prop: "ensure", From: "stopped", To: "running"}
	enable := core.Change{Prop: "enabled", From: "false", To: "true"}
	for _, c := range []struct {
		name    string
		changes []core.Change
		created func(string) bool
		want    bool
	}{
		{"found running", nil, none, false},
		{"only started: it was enabled, and had stopped", []core.Change{start}, none, false},
		{"only enabled", []core.Change{enable}, none, false},
		{"started and enabled", []core.Change{start, enable}, none, true},
		{"its unit is fleetreeve's", nil, unit, true},
	} {
		if got := (serviceType{}).Brought(nil, r, c.changes, true, c.created); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	a := (serviceType{}).Absent(r)
	if a["ensure"] != "stopped" || a["enabled"] != false || a["name"] != "app" {
		t.Errorf("absent: %v", a)
	}
}
