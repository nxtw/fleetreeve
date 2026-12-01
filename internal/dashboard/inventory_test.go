package dashboard

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The inventory is for admins, from the console's own page, and only
// where the console was given the means; who made a change is the
// account that is signed in, whatever the page says.
func TestInventoryInConsole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.yaml")
	SaveUsers(path, map[string]User{
		"root1": {Role: RoleAdmin, Hash: HashPassword("the admin's password")},
		"oper1": {Role: RoleOperator, Hash: HashPassword("the operator's password")},
	})
	accounts, _ := NewAccounts(path, "")
	fs := &fakeServer{operator: true, inventory: true}
	d := &Dashboard{Source: fs, Users: accounts, Log: slog.New(slog.DiscardHandler)}
	ts := httptest.NewServer(d.Handler())
	defer ts.Close()
	session := func(user, pw string) *http.Client {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		b, _ := json.Marshal(map[string]string{"user": user, "password": pw})
		resp, err := c.Post(ts.URL+"/api/login", "application/json", strings.NewReader(string(b)))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("sign-in of %s: %v", user, err)
		}
		resp.Body.Close()
		return c
	}
	do := func(c *http.Client, method, body string, fromPage bool) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+"/api/inventory", strings.NewReader(body))
		if fromPage {
			req.Header.Set("X-Fleetreeve-Console", "1")
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	admin, oper := session("root1", "the admin's password"), session("oper1", "the operator's password")
	const change = `{"version":"v1","by":"somebody else","changes":[{"kind":"group","name":"web","hosts":["a.example.com"]}]}`
	for name, c := range map[string]*http.Client{"operator": oper, "nobody": {}} {
		for _, m := range []string{"GET", "POST"} {
			if code, _ := do(c, m, change, true); code != http.StatusForbidden && code != http.StatusUnauthorized {
				t.Errorf("%s as %s: %d", m, name, code)
			}
		}
	}
	if len(fs.sent) != 0 {
		t.Fatalf("reached the server: %v", fs.sent)
	}
	if code, _ := do(admin, "POST", change, false); code != http.StatusForbidden || len(fs.sent) != 0 {
		t.Errorf("a change from another page: %d", code)
	}
	if code, _ := do(admin, "POST", `{"version":"v1","changes":[]}`, true); code != http.StatusBadRequest || len(fs.sent) != 0 {
		t.Errorf("no changes: %d", code)
	}
	if code, body := do(admin, "POST", change, true); code != 200 || len(fs.sent) != 1 || !strings.Contains(fs.sent[0], `"by":"root1 (console)"`) || strings.Contains(fs.sent[0], "somebody else") {
		t.Errorf("a change: %d %s %v", code, body, fs.sent)
	}
	// The modules go with it: for admins, and not for the others.
	modules := func(c *http.Client) int {
		resp, err := c.Get(ts.URL + "/api/modules")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if a, o := modules(admin), modules(oper); a != 200 || o != http.StatusForbidden {
		t.Errorf("modules: admin %d, operator %d", a, o)
	}
	// A console that was not given the token offers nothing.
	fs.inventory = false
	if code, body := do(admin, "GET", "", true); code != http.StatusForbidden || !strings.Contains(body, "setup") {
		t.Errorf("without the token: %d %s", code, body)
	}
}
