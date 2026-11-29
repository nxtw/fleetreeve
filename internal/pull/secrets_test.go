package pull

import (
	"bytes"
	"context"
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

// Secrets are named, set and removed through the API, with a token of
// their own; no token reads one back. The one reader is a catalog that
// asks for it, and what then holds the secret is not shown.
func TestSecrets(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "inv.yaml"), []byte("hosts:\n  web1.example.com: {}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "site.yaml"), []byte(`name: site
vars:
  db_password: '{{ secret "shop/db-password" }}'
resources:
  - file: /etc/shop.conf
    content: "password={{ .db_password }}\n"
  - file: /etc/motd
    content: "nothing to hide\n"
`), 0o644)
	secret := []byte(strings.Repeat("s", 32))
	fv, vts := newFakeVault(t)
	ctx := context.Background()
	logged := &bytes.Buffer{}
	server, _ := NewVault(vts.URL, "s.test", "", "", "", "", "")
	s := &Server{Manifest: filepath.Join(dir, "site.yaml"), Inventory: filepath.Join(dir, "inv.yaml"), Secret: secret, CA: server,
		History: filepath.Join(dir, "history"), Log: slog.New(slog.NewTextHandler(logged, nil))}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	do := func(method, path, role, body string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if role != "" {
			req.Header.Set("Authorization", "Bearer "+APIToken(secret, role))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	const value = "correct horse battery staple"

	// Before Vault has a place for them, the API says what is missing.
	if code, body := do("GET", "/v1/secrets", "secrets", ""); code != 200 || !strings.Contains(body, `"available":false`) || !strings.Contains(body, "fleetreeve vault secrets") {
		t.Fatalf("list without an engine: %d %s", code, body)
	}
	if code, _ := do("PUT", "/v1/secrets/shop/db-password", "secrets", `{"value":"x"}`); code != http.StatusConflict {
		t.Errorf("set without an engine: %d", code)
	}
	admin, _ := NewVault(vts.URL, "s.admin", "", "", "", "", "")
	if did, err := admin.EnableSecrets(ctx); err != nil || len(did) != 2 {
		t.Fatalf("enabling secrets: %v %q", err, did)
	}

	// Only the secrets token and the admin token may.
	for _, role := range []string{"", "read", "operator", "exec"} {
		if code, _ := do("GET", "/v1/secrets", role, ""); code != http.StatusUnauthorized {
			t.Errorf("list with %q: %d", role, code)
		}
		if code, _ := do("PUT", "/v1/secrets/shop/db-password", role, `{"value":"stolen"}`); code != http.StatusUnauthorized {
			t.Errorf("set with %q: %d", role, code)
		}
		if code, _ := do("DELETE", "/v1/secrets/shop/db-password", role, ""); code != http.StatusUnauthorized {
			t.Errorf("remove with %q: %d", role, code)
		}
	}
	if len(fv.kv) != 0 {
		t.Fatalf("something was written without leave: %v", fv.kv)
	}

	// Set, and listed without its value.
	if code, body := do("PUT", "/v1/secrets/shop/db-password", "secrets", `{"value":"`+value+`","by":"bas (console)"}`); code != 200 || strings.Contains(body, value) {
		t.Fatalf("set: %d %s", code, body)
	}
	if code, _ := do("PUT", "/v1/secrets/mail/app-password", "admin", `{"value":"abcd efgh"}`); code != 200 {
		t.Fatalf("set with the admin token: %d", code)
	}
	code, body := do("GET", "/v1/secrets", "secrets", "")
	var list SecretList
	json.Unmarshal([]byte(body), &list)
	if code != 200 || !list.Available || len(list.Secrets) != 2 || list.Secrets[0].Name != "mail/app-password" || list.Secrets[1].Name != "shop/db-password" || list.Secrets[1].Version != 1 || list.Secrets[1].Updated == "" {
		t.Fatalf("list: %d %s", code, body)
	}
	if strings.Contains(body, value) || strings.Contains(body, "abcd") {
		t.Fatalf("the list holds a value: %s", body)
	}
	// There is no way to read one, whatever the token.
	for _, path := range []string{"/v1/secrets/shop/db-password", "/v1/secrets/shop/db-password/value"} {
		if code, body := do("GET", path, "admin", ""); code == 200 || strings.Contains(body, value) {
			t.Errorf("GET %s answered %d %s", path, code, body)
		}
	}
	// Bad names and empty values are refused.
	for _, bad := range []string{"/v1/secrets/..%2Fsys", "/v1/secrets/a//b", "/v1/secrets/-x", "/v1/secrets/a%20b"} {
		if code, _ := do("PUT", bad, "secrets", `{"value":"x"}`); code == http.StatusOK {
			t.Errorf("PUT %s: %d", bad, code)
		}
	}
	if len(fv.kv) != 2 {
		t.Errorf("a bad name got through: %v", fv.kv)
	}
	if code, _ := do("PUT", "/v1/secrets/empty", "secrets", `{"value":""}`); code != http.StatusBadRequest {
		t.Errorf("an empty value: %d", code)
	}
	// Setting keeps what else an entry holds, written by other means.
	fv.kv["shop/db-password"]["username"] = "shop"
	if code, _ := do("PUT", "/v1/secrets/shop/db-password", "secrets", `{"value":"`+value+`"}`); code != 200 || fv.kv["shop/db-password"]["username"] != "shop" {
		t.Errorf("another field was lost: %d %v", code, fv.kv["shop/db-password"])
	}

	// A catalog that asks for the secret gets it, and the file that holds
	// it is marked, though the manifest did not say so.
	catalog := func() (int, string) {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/catalog", strings.NewReader(`{"host":"web1.example.com","facts":{}}`))
		req.Header.Set("Authorization", "Bearer "+Token(secret, "web1.example.com"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body = catalog()
	var cat struct {
		Resources []struct {
			Type, Title string
			Attrs       map[string]any
		}
	}
	json.Unmarshal([]byte(body), &cat)
	if code != 200 || len(cat.Resources) != 2 {
		t.Fatalf("catalog: %d %s", code, body)
	}
	for _, r := range cat.Resources {
		switch r.Title {
		case "/etc/shop.conf":
			if r.Attrs["content"] != "password="+value+"\n" || r.Attrs["sensitive"] != true {
				t.Errorf("the file with the secret: %v", r.Attrs)
			}
		case "/etc/motd":
			if r.Attrs["sensitive"] == true {
				t.Errorf("a file without a secret was marked: %v", r.Attrs)
			}
		}
	}

	// Removed: the catalog no longer compiles, and says which secret.
	if code, _ := do("DELETE", "/v1/secrets/shop/db-password?by=bas", "secrets", ""); code != http.StatusNoContent {
		t.Fatalf("remove: %d", code)
	}
	if code, _ := do("DELETE", "/v1/secrets/shop/db-password", "secrets", ""); code != http.StatusNotFound {
		t.Errorf("removing what is not there: %d", code)
	}
	if code, body := catalog(); code != http.StatusUnprocessableEntity || !strings.Contains(body, "shop/db-password") || !strings.Contains(body, "no secret of that name") {
		t.Errorf("catalog without the secret: %d %s", code, body)
	}
	// A sealed Vault says so.
	fv.sealed = true
	if code, body := catalog(); code != http.StatusUnprocessableEntity || !strings.Contains(body, "sealed") {
		t.Errorf("catalog with Vault sealed: %d %s", code, body)
	}
	fv.sealed = false

	// What was done is on record, by name and by whom; the values are not.
	if l := logged.String(); !strings.Contains(l, `"secret set" name=shop/db-password by="bas (console)"`) || !strings.Contains(l, `"secret removed"`) || strings.Contains(l, value) || strings.Contains(l, "abcd") {
		t.Errorf("the server's log:\n%s", l)
	}
	hist := ""
	files, _ := filepath.Glob(filepath.Join(dir, "history", "*.jsonl"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		hist += string(b)
	}
	if !strings.Contains(hist, `"kind":"secret"`) || !strings.Contains(hist, `"request":"removed"`) || strings.Contains(hist, value) {
		t.Errorf("the history:\n%s", hist)
	}
}
