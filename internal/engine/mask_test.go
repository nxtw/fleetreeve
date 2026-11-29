package engine

import (
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/core"
)

// Whatever a run reports about a resource, a secret of the catalog is
// not in it: an exec that fails quotes its command and its output.
func TestRunMasksSecrets(t *testing.T) {
	const secret = "tok-12345"
	cat := &core.Catalog{Version: core.ProtocolVersion, Host: "web1.example.com", Mask: []string{secret},
		Resources: []*core.Resource{{Type: "exec", Title: "call the API", Attrs: map[string]any{
			"command": "echo using " + secret + " >&2; exit 3"}}}}
	var results []Result
	sum, err := Run(core.NewCtx(t.Context(), nil, false), cat, func(r Result) { results = append(results, r) })
	if err != nil {
		t.Fatal(err)
	}
	if sum.Failed != 1 || len(results) != 1 {
		t.Fatalf("summary %+v, results %+v", sum, results)
	}
	r := results[0]
	if strings.Contains(r.Error, secret) || !strings.Contains(r.Error, Masked) {
		t.Errorf("the error shows the secret, or lost its text: %q", r.Error)
	}
	for _, c := range r.Changes {
		if strings.Contains(c.From+c.To+c.Diff, secret) {
			t.Errorf("a change line shows the secret: %+v", c)
		}
	}
	// Without a mask nothing is touched.
	if got := masked(Result{Error: "plain " + secret}, nil); got.Error != "plain "+secret {
		t.Errorf("masked without secrets: %q", got.Error)
	}
	if got := maskText("a tok-12345-and-more b tok-12345 c", []string{"tok-12345-and-more", "tok-12345"}); got != "a (secret) b (secret) c" {
		t.Errorf("one value inside another: %q", got)
	}
}
