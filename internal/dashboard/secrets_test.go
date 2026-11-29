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

// Secrets in the console are for admins, through the console's own page,
// on a console that was given the means; and a value goes one way only.
func TestConsoleSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.yaml")
	SaveUsers(path, map[string]User{
		"root1": {Role: RoleAdmin, Hash: HashPassword("the admin's password")},
		"oper1": {Role: RoleOperator, Hash: HashPassword("the operator's password")},
		"view1": {Role: RoleViewer, Hash: HashPassword("the viewer's password")},
	})
	accounts, _ := NewAccounts(path, "")
	fs := &fakeServer{operator: true, exec: true, secrets: true}
	d := &Dashboard{Source: fs, Users: accounts, Log: slog.New(slog.DiscardHandler)}
	ts := httptest.NewServer(d.Handler())
	defer ts.Close()
	d.poll(t.Context())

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
	do := func(c *http.Client, method, path, body string, fromPage bool) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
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
	admin, oper, view := session("root1", "the admin's password"), session("oper1", "the operator's password"), session("view1", "the viewer's password")

	// Not for operators or viewers, nor for someone who is not signed in.
	for name, c := range map[string]*http.Client{"operator": oper, "viewer": view, "nobody": {}} {
		for _, call := range [][2]string{{"GET", "/api/secrets"}, {"PUT", "/api/secrets/mail/app-password"}, {"DELETE", "/api/secrets/mail/app-password"}} {
			if code, _ := do(c, call[0], call[1], `{"value":"x"}`, true); code == 200 || code == 204 {
				t.Errorf("%s %s as %s: %d", call[0], call[1], name, code)
			}
		}
	}
	if len(fs.sent) != 0 {
		t.Fatalf("passed on without leave: %v", fs.sent)
	}
	var me map[string]any
	_, b := do(oper, "GET", "/api/me", "", true)
	json.Unmarshal([]byte(b), &me)
	if me["can_secrets"] != false {
		t.Errorf("an operator is offered secrets: %v", me)
	}
	_, b = do(admin, "GET", "/api/me", "", true)
	json.Unmarshal([]byte(b), &me)
	if me["can_secrets"] != true {
		t.Errorf("an admin is not offered secrets: %v", me)
	}

	// An admin lists them, sets one and removes one; who did is passed on.
	if code, body := do(admin, "GET", "/api/secrets", "", true); code != 200 || !strings.Contains(body, "mail/app-password") {
		t.Errorf("list: %d %s", code, body)
	}
	if code, body := do(admin, "PUT", "/api/secrets/shop/db-password", `{"value":"hunter2 hunter2"}`, true); code != 200 || strings.Contains(body, "hunter2") {
		t.Errorf("set: %d %s", code, body)
	}
	if code, _ := do(admin, "DELETE", "/api/secrets/shop/db-password", "", true); code != http.StatusNoContent {
		t.Errorf("remove: %d", code)
	}
	sent := strings.Join(fs.sent, "\n")
	if !strings.Contains(sent, `PUT /v1/secrets/shop/db-password {"by":"root1 (console)","value":"hunter2 hunter2"}`) || !strings.Contains(sent, "DELETE /v1/secrets/shop/db-password?by=root1+%28console%29") {
		t.Errorf("passed on:\n%s", sent)
	}

	// Another site cannot have an admin's browser do it.
	n := len(fs.sent)
	if code, _ := do(admin, "PUT", "/api/secrets/shop/db-password", `{"value":"planted"}`, false); code != http.StatusForbidden || len(fs.sent) != n {
		t.Errorf("a request not from the page: %d", code)
	}
	// Bad names and empty values stop here.
	for _, bad := range []string{"/api/secrets/-x", "/api/secrets/a%20b", "/api/secrets/..%2Fsys%2Fraw"} {
		if code, _ := do(admin, "PUT", bad, `{"value":"x"}`, true); code == 200 || len(fs.sent) != n {
			t.Errorf("PUT %s: %d", bad, code)
		}
	}
	if code, _ := do(admin, "PUT", "/api/secrets/empty", `{"value":""}`, true); code != http.StatusBadRequest || len(fs.sent) != n {
		t.Errorf("an empty value: %d", code)
	}
	// There is nothing to read a value with.
	if code, body := do(admin, "GET", "/api/secrets/shop/db-password", "", true); code == 200 && !strings.Contains(body, "<!doctype") && strings.Contains(body, "hunter2") {
		t.Errorf("a value was read: %s", body)
	}

	// A console that was not given the token offers nothing.
	fs.secrets = false
	if code, body := do(admin, "GET", "/api/secrets", "", true); code != http.StatusForbidden || !strings.Contains(body, "FLEETREEVE_SECRETS_TOKEN") {
		t.Errorf("without the token: %d %s", code, body)
	}
	_, b = do(admin, "GET", "/api/me", "", true)
	json.Unmarshal([]byte(b), &me)
	if me["can_secrets"] != false {
		t.Errorf("offered without the token: %v", me)
	}
}
