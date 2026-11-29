package pull

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/core"
)

// Through the server: what a host exports when it fetches its catalog is
// what the next host to fetch one collects.
func TestServerExportsBetweenHosts(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inventory := "groups:\n  web: {hosts: [web1.example.com, web2.example.com]}\n  lb: {hosts: [lb1.example.com]}\nhosts:\n  web1.example.com: {address: 10.0.0.11}\n  web2.example.com: {address: 10.0.0.12}\n  lb1.example.com: {address: 10.0.0.1}\n"
	write("inv.yaml", inventory)
	write("site.yaml", `
resources:
  - line: "backend {{ .host.name }}"
    path: /etc/haproxy/backends.list
    line: "server {{ .host.name }} {{ .host.address }}:8080"
    export: backends
    when: host.groups has "web"
  - collect: line
    tag: backends
    when: host.groups has "lb"
`)
	secret := []byte("0123456789abcdef0123456789abcdef")
	store := filepath.Join(dir, "exports")
	s := &Server{Manifest: filepath.Join(dir, "site.yaml"), Inventory: filepath.Join(dir, "inv.yaml"), Secret: secret, Exports: store, Log: slog.New(slog.DiscardHandler)}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	catalog := func(host string) *core.Catalog {
		t.Helper()
		c, err := NewClient(srv.URL, host, Token(secret, host), "", true)
		if err != nil {
			t.Fatal(err)
		}
		cat, err := c.Catalog(context.Background(), map[string]any{"hostname": host})
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		return cat
	}
	titles := func(cat *core.Catalog) string {
		var ids []string
		for _, r := range cat.Resources {
			ids = append(ids, r.ID())
		}
		return strings.Join(ids, " ")
	}
	// Before any web server has been by, there is nothing to collect.
	if got := titles(catalog("lb1.example.com")); got != "" {
		t.Errorf("the load balancer before anyone exported: %q", got)
	}
	catalog("web1.example.com")
	if got := titles(catalog("lb1.example.com")); got != "line[backend web1.example.com]" {
		t.Errorf("after web1.example.com: %q", got)
	}
	catalog("web2.example.com")
	if got := titles(catalog("lb1.example.com")); got != "line[backend web1.example.com] line[backend web2.example.com]" {
		t.Errorf("after web2.example.com: %q", got)
	}
	// A host taken out of the inventory takes its exports with it, at once.
	write("inv.yaml", strings.Replace(strings.Replace(inventory, "[web1.example.com, web2.example.com]", "[web1.example.com]", 1), "  web2.example.com: {address: 10.0.0.12}\n", "", 1))
	if got := titles(catalog("lb1.example.com")); got != "line[backend web1.example.com]" {
		t.Errorf("after web2.example.com left the inventory: %q", got)
	}
	// A host that stops exporting is forgotten when it next fetches its catalog.
	write("site.yaml", "resources:\n  - collect: line\n    tag: backends\n    when: host.groups has \"lb\"\n")
	catalog("web1.example.com")
	if got := titles(catalog("lb1.example.com")); got != "" {
		t.Errorf("after web1.example.com stopped exporting: %q", got)
	}
	if _, err := os.Stat(filepath.Join(store, "web1.example.com.json")); !os.IsNotExist(err) {
		t.Error("what web1.example.com exported is still kept")
	}

	// A server without a place for them says so, instead of dropping exports.
	s.Exports = ""
	write("site.yaml", "resources:\n  - file: /a\n    content: a\n    export: true\n")
	c, _ := NewClient(srv.URL, "web1.example.com", Token(secret, "web1.example.com"), "", true)
	if _, err := c.Catalog(context.Background(), map[string]any{}); err == nil || !strings.Contains(err.Error(), "need a place where they are kept") {
		t.Errorf("exporting on a server without a store: %v", err)
	}
}
