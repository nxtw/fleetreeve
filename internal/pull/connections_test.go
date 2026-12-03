package pull

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Through the server: a connection between two modules is listed with
// who offers and who takes it in, a host it is turned off for is named,
// and a collecting host is asked to run when there is something new.
func TestServerConnections(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("inv.yaml", `groups:
  agents: {hosts: [web1.example.com, web2.example.com, web3.example.com], modules: [acme.agent]}
  monitoring: {hosts: [mon1.example.com], modules: [acme.server]}
hosts:
  web1.example.com: {}
  web2.example.com: {}
  web3.example.com: {vars: {connections_off: [acme.agent/metrics]}}
  mon1.example.com: {}
`)
	write("site.yaml", "resources: []\n")
	write("modules/acme.agent/module.yaml", "name: acme.agent\nversion: 1.0.0\nconnections:\n  metrics:\n    to: acme.server\n    description: The server reads this host's metrics\n")
	write("modules/acme.agent/roles/main.yaml", "resources:\n  - file: \"/etc/targets.d/{{ .host.name }}.yaml\"\n    content: \"x\\n\"\n    connect: metrics\n")
	write("modules/acme.server/module.yaml", "name: acme.server\nversion: 1.0.0\n")
	write("modules/acme.server/roles/main.yaml", "resources:\n  - collect: file\n    connected: true\n")
	secret := []byte("0123456789abcdef0123456789abcdef")
	s := &Server{Manifest: filepath.Join(dir, "site.yaml"), Inventory: filepath.Join(dir, "inv.yaml"), Secret: secret,
		Exports: filepath.Join(dir, "exports"), Actions: filepath.Join(dir, "actions"), Log: slog.New(slog.DiscardHandler)}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	run := func(host string) int {
		t.Helper()
		c, err := NewClient(srv.URL, host, Token(secret, host), "", true)
		if err != nil {
			t.Fatal(err)
		}
		cat, err := c.Catalog(context.Background(), map[string]any{"hostname": host})
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		return len(cat.Resources)
	}
	run("web1.example.com")
	if n := run("mon1.example.com"); n != 1 {
		t.Fatalf("the server took in %d resources, expected web1's", n)
	}
	if got := s.pending("mon1.example.com"); len(got) != 0 {
		t.Fatalf("mon1 was asked to run before anything changed: %+v", got)
	}
	// A second host starts offering: the collecting host is asked to run,
	// once, and nobody else is.
	run("web2.example.com")
	run("web3.example.com") // off for this one: it offers nothing
	got := s.pending("mon1.example.com")
	if len(got) != 1 || got[0].Kind != "apply" || got[0].RequestedBy != "the server: what web2.example.com exports changed" {
		t.Fatalf("what waits for mon1: %+v", got)
	}
	if len(s.pending("web1.example.com")) != 0 {
		t.Error("web1 collects nothing and was asked to run")
	}
	run("web2.example.com") // nothing new
	if len(s.pending("mon1.example.com")) != 1 {
		t.Error("an unchanged export asked again")
	}

	c, _ := NewClient(srv.URL, "", "", "", true)
	b, err := c.Get(context.Background(), "/v1/exports", APIToken(secret, "read"))
	if err != nil {
		t.Fatal(err)
	}
	var res ExportsResponse
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Connections) != 1 {
		t.Fatalf("connections: %+v", res.Connections)
	}
	con := res.Connections[0]
	if con.ID != "acme.agent/metrics" || con.To != "acme.server" || !con.ToInstalled || con.Off || con.Resources != 2 || len(con.Exporters) != 2 {
		t.Errorf("the connection: %+v", con)
	}
	if len(con.OffFor) != 1 || con.OffFor[0].Host != "web3.example.com" || con.OffFor[0].By != "host" {
		t.Errorf("who it is off for: %+v", con.OffFor)
	}
	if len(con.Collectors) != 1 || con.Collectors[0].Host != "mon1.example.com" || con.Collectors[0].Took != 1 || !con.Collectors[0].Behind {
		t.Errorf("who takes it in: %+v", con.Collectors)
	}
}
