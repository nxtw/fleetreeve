package pull

import (
	"testing"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// A host's version is what the host itself last reported: a controller's
// run against it carries the controller's version, and says nothing.
func TestHostInfoVersion(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	at := func(min int) string { return now.Add(time.Duration(min) * time.Minute).Format(time.RFC3339) }
	h := &compile.Host{Name: "web1.example.com"}
	for _, c := range []struct {
		name    string
		reports []Report
		want    string
	}{
		{"no report", nil, ""},
		{"its own service", []Report{{Host: "web1.example.com", Source: "pull", Version: "0.1.7", Time: at(-5)}}, "0.1.7"},
		{"a controller's run, even a newer one, does not count", []Report{
			{Host: "web1.example.com", Manifest: "site", Source: "pull", Version: "0.1.7", Time: at(-30)},
			{Host: "web1.example.com", Manifest: "other", Source: "push", Version: "0.1.8", Time: at(-1)}}, "0.1.7"},
		{"only a controller's run", []Report{{Host: "web1.example.com", Source: "push", Version: "0.1.8", Time: at(-1)}}, ""},
		{"a run done on the host by hand counts", []Report{
			{Host: "web1.example.com", Manifest: "site", Source: "pull", Version: "0.1.7", Time: at(-30)},
			{Host: "web1.example.com", Manifest: "other", Source: "push", OnHost: true, Version: "0.1.8", Time: at(-1)}}, "0.1.8"},
		{"another host's report", []Report{{Host: "web2.example.com", Source: "pull", Version: "0.1.7", Time: at(-5)}}, ""},
	} {
		if got := hostInfo(h, nil, c.reports, now).Version; got != c.want {
			t.Errorf("%s: version %q, want %q", c.name, got, c.want)
		}
	}
}
