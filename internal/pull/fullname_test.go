package pull

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The server knows hosts by their full name: it registers no other, and
// one that was registered under a short name before is no host to it.
// A host that left takes its reports and what waited for it along.
func TestServerKnowsFullNamesOnly(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inv.yaml")
	os.WriteFile(inv, []byte("hosts:\n  web1.example.com: {}\n"), 0o644)
	secret := []byte(strings.Repeat("s", 32))
	s := &Server{Inventory: inv, Secret: secret, Log: slog.New(slog.DiscardHandler),
		Hosts: filepath.Join(dir, "hosts"), Reports: filepath.Join(dir, "reports"), Actions: filepath.Join(dir, "actions")}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	admin := AdminToken(secret)
	client := func(host string) *Client {
		c, err := NewClient(ts.URL, host, Token(secret, host), "", false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	for _, name := range []string{"new1", "10.0.0.5", "localhost"} {
		if _, err := client(name).RegisterHost(ctx, admin, HostEntry{Name: name}); err == nil || !strings.Contains(err.Error(), "name") {
			t.Errorf("registering %s: %v", name, err)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(s.Hosts, "*")); len(files) != 0 {
		t.Fatalf("registry: %v", files)
	}
	// Registered by an earlier version under a short name.
	os.MkdirAll(s.Hosts, 0o750)
	os.WriteFile(filepath.Join(s.Hosts, "old1.yaml"), []byte("name: old1\n"), 0o640)
	if _, err := client("old1").Catalog(ctx, nil); err == nil || !strings.Contains(err.Error(), "not in the inventory") {
		t.Errorf("a host registered under a short name: %v", err)
	}
	// The others are not in its way.
	if _, err := client("web1.example.com").Join(ctx, JoinToken(secret, time.Now().Add(time.Minute))); err != nil {
		t.Errorf("a host with its full name, beside one without: %v", err)
	}

	// A registered host reports, has something waiting, and leaves.
	gone := client("gone1.example.com")
	if _, err := gone.RegisterHost(ctx, admin, HostEntry{Name: "gone1.example.com"}); err != nil {
		t.Fatal(err)
	}
	gone.Report(ctx, &Report{Host: "gone1.example.com", Mode: "apply", Manifest: "site", Source: "pull"})
	client("web1.example.com").Report(ctx, &Report{Host: "web1.example.com", Mode: "apply", Manifest: "site", Source: "pull"})
	s.storePending("gone1.example.com", []Action{{ID: "a1", Host: "gone1.example.com", Kind: "plan"}})
	s.storePending("web1.example.com", []Action{{ID: "a2", Host: "web1.example.com", Kind: "plan"}})
	if err := gone.UnregisterHost(ctx, admin, "gone1.example.com"); err != nil {
		t.Fatal(err)
	}
	// A host the inventory file lists keeps what it has when its
	// registration is withdrawn: it is still a host.
	if err := gone.UnregisterHost(ctx, admin, "web1.example.com"); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(s.Reports, "*.json"))
	if len(files) != 1 || filepath.Base(files[0]) != "site@web1.example.com.json" {
		t.Errorf("reports after a host left: %v", files)
	}
	if len(s.pending("gone1.example.com")) != 0 || len(s.pending("web1.example.com")) != 1 {
		t.Errorf("what waits: %v %v", s.pending("gone1.example.com"), s.pending("web1.example.com"))
	}

	if RemoveReports(s.Reports, "../x") != 0 || RemoveReports(s.Reports, "*") != 0 || RemoveReports("", "web1.example.com") != 0 {
		t.Error("RemoveReports took a name that is not one")
	}
	if files, _ := filepath.Glob(filepath.Join(s.Reports, "*.json")); len(files) != 1 {
		t.Errorf("reports: %v", files)
	}
}
