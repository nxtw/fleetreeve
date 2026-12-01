package pull

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The modules of a project: what each is, who has it, and where its
// settings get another value than the module's own.
func TestModulesAPI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("modules/acme.motd/module.yaml", "name: acme.motd\nversion: 1.2.0\ndescription: A message.\nvars:\n  motd_text: hello      # what it says\n  # where it goes,\n  # as a path\n  motd_path: /etc/motd\n")
	write("modules/acme.motd/roles/main.yaml", "resources:\n  - file: \"{{ .motd_path }}\"\n    content: \"{{ .motd_text }}\"\n")
	write("modules/acme.motd/types/banner.yaml", "description: A banner.\nparams:\n  text: {required: true, description: What it says.}\n  mode: {default: \"0644\"}\nresources:\n  - file: \"/etc/banner.{{ .title }}\"\n    content: \"{{ .text }}\"\n")
	write("modules/acme.unused/module.yaml", "name: acme.unused\nversion: 0.1.0\ndescription: Nobody has it.\n")
	write("modules/acme.unused/roles/main.yaml", "resources: []\n")
	write("modules.lock", "modules:\n    - name: acme.motd\n      source: https://example.com/modules.git\n      version: v3\n      commit: abc123\n")
	write("data/common.yaml", "motd_text: for everyone\n")
	write("data/hosts/b.example.com.yaml", "motd_text: for b\n")
	write("site.yaml", "data:\n  dir: data\nresources:\n  - file: /etc/site\n    content: x\n  - acme.motd.banner: top\n    text: hi\n    when: host.name == \"c.example.com\"\n")
	write("inv.yaml", "groups:\n  web:\n    hosts: [a.example.com, b.example.com]\n    modules: [acme.motd]\nhosts:\n  a.example.com:\n  b.example.com:\n  c.example.com:\n")
	secret := []byte(strings.Repeat("s", 40))
	s := &Server{Manifest: filepath.Join(dir, "site.yaml"), Inventory: filepath.Join(dir, "inv.yaml"), Secret: secret, Log: slog.New(slog.DiscardHandler)}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	get := func(role string, into any) int {
		req, _ := http.NewRequest("GET", ts.URL+"/v1/modules", nil)
		req.Header.Set("Authorization", "Bearer "+APIToken(secret, role))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if into != nil {
			json.Unmarshal(b, into)
		}
		return resp.StatusCode
	}
	if code := get("read", nil); code != http.StatusUnauthorized {
		t.Errorf("with the read token: %d", code)
	}
	var res ModulesResponse
	if code := get("inventory", &res); code != 200 || len(res.Modules) != 2 || res.Hosts != 3 {
		t.Fatalf("modules: %d %+v", code, res)
	}
	m, unused := res.Modules[0], res.Modules[1]
	if m.Name != "acme.motd" || m.Version != "1.2.0" || m.Pinned != "v3" || m.Commit != "abc123" || len(m.UsedBy) != 2 || m.UsedBy[0].From != "inventory, group web" {
		t.Errorf("the module: %+v", m)
	}
	if len(unused.UsedBy) != 0 || len(unused.Settings) != 0 {
		t.Errorf("a module nobody has: %+v", unused)
	}
	if len(m.Types) != 1 || m.Types[0].Name != "acme.motd.banner" || m.Types[0].Kind != "composite" || len(m.Types[0].Params) != 2 || !m.Types[0].Params[1].Required ||
		strings.Join(m.Types[0].Hosts, " ") != "c.example.com" {
		t.Errorf("its types: %+v", m.Types)
	}
	if len(m.Settings) != 2 {
		t.Fatalf("its settings: %+v", m.Settings)
	}
	path, text := m.Settings[0], m.Settings[1]
	if path.Name != "motd_path" || path.Description != "where it goes, as a path" || path.Default != "/etc/motd" || len(path.Set) != 0 {
		t.Errorf("a setting nobody set: %+v", path)
	}
	if text.Description != "what it says" || len(text.Set) != 2 ||
		text.Set[0].Where != "data/common.yaml" || text.Set[0].Value != "for everyone" || strings.Join(text.Set[0].Hosts, " ") != "a.example.com" ||
		text.Set[1].Where != "data/hosts/b.example.com.yaml" || strings.Join(text.Set[1].Hosts, " ") != "b.example.com" {
		t.Errorf("a setting the project sets: %+v", text)
	}
}
