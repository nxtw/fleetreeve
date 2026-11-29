package dashboard

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A password that was made for an account - generated when it was added,
// or when it was reset - is good for one thing: choosing one's own. Until
// then the console answers the account nothing, whatever page it shows.
func TestGivenPasswordMustBeReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.yaml")
	SaveUsers(path, map[string]User{"root1": {Role: RoleAdmin, Hash: HashPassword("the admin's password")}})
	accounts, _ := NewAccounts(path, "")
	d := &Dashboard{Source: &fakeServer{operator: true}, Users: accounts, Log: slog.New(slog.DiscardHandler)}
	ts := httptest.NewServer(d.Handler())
	defer ts.Close()
	d.poll(t.Context())

	session := func(user, pw string) *http.Client {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		b, _ := json.Marshal(map[string]string{"user": user, "password": pw})
		resp, err := c.Post(ts.URL+"/api/login", "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil
		}
		return c
	}
	do := func(c *http.Client, method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("X-Fleetreeve-Console", "1")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	stored := func() string { b, _ := os.ReadFile(path); return string(b) }

	admin := session("root1", "the admin's password")
	// An account whose owner chose the password is not asked anything.
	if code, me := do(admin, "GET", "/api/me", ""); code != 200 || me["must_change"] != false {
		t.Fatalf("the admin: %d %v", code, me)
	}
	if code, _ := do(admin, "GET", "/api/overview", ""); code != 200 {
		t.Fatalf("the admin cannot see the overview: %d", code)
	}

	// A new account: its password is generated, and marked as such.
	code, out := do(admin, "POST", "/api/users", `{"name":"newbie","role":"admin"}`)
	given, _ := out["password"].(string)
	if code != 201 || given == "" || !strings.Contains(stored(), "must_change: true") {
		t.Fatalf("adding: %d %v\n%s", code, out, stored())
	}
	if _, list := do(admin, "GET", "/api/users", ""); !strings.Contains(toJSON(list), `"must_change":true`) {
		t.Errorf("the list of accounts does not say who has yet to choose a password: %v", list)
	}

	newbie := session("newbie", given)
	if newbie == nil {
		t.Fatal("the generated password does not sign in")
	}
	if code, me := do(newbie, "GET", "/api/me", ""); code != 200 || me["must_change"] != true {
		t.Fatalf("who am I, before the change: %d %v", code, me)
	}
	// Admin by role, and yet: nothing, until the password is their own.
	for _, try := range [][2]string{
		{"GET", "/api/overview"}, {"GET", "/api/users"}, {"GET", "/api/history"}, {"GET", "/api/actions"},
		{"GET", "/api/hosts/web1.example.com"}, {"POST", "/api/run"}, {"POST", "/api/users"}, {"DELETE", "/api/users/root1"},
		{"POST", "/api/hosts/web1.example.com/actions"},
	} {
		code, out := do(newbie, try[0], try[1], `{"name":"mallory","role":"admin"}`)
		if code != 403 || out["must_change"] != true {
			t.Errorf("%s %s before the change: %d %v", try[0], try[1], code, out)
		}
	}
	if !strings.Contains(stored(), "root1") || strings.Contains(stored(), "mallory") {
		t.Errorf("accounts were changed by someone who had yet to choose a password:\n%s", stored())
	}
	// The page itself loads, so that it can ask for the new password.
	if resp, err := newbie.Get(ts.URL + "/"); err != nil || resp.StatusCode != 200 {
		t.Errorf("the page: %v", err)
	}

	// The change: with the given password as the current one.
	if code, _ := do(newbie, "POST", "/api/password", `{"current":"wrong","new":"a password of my own"}`); code != 400 {
		t.Errorf("a change with the wrong current password: %d", code)
	}
	if code, _ := do(newbie, "POST", "/api/password", `{"current":"`+given+`","new":"`+given+`"}`); code != 400 {
		t.Errorf("\"changing\" to the same password: %d", code)
	}
	if code, out := do(newbie, "POST", "/api/password", `{"current":"`+given+`","new":"a password of my own"}`); code != 204 {
		t.Fatalf("the change: %d %v", code, out)
	}
	if strings.Contains(stored(), "must_change") {
		t.Errorf("the mark is still in the file:\n%s", stored())
	}
	// The same session carries on, and now may do what its role allows.
	if code, me := do(newbie, "GET", "/api/me", ""); code != 200 || me["must_change"] != false {
		t.Errorf("who am I, after the change: %d %v", code, me)
	}
	if code, _ := do(newbie, "GET", "/api/overview", ""); code != 200 {
		t.Errorf("the overview after the change: %d", code)
	}
	if code, _ := do(newbie, "GET", "/api/users", ""); code != 200 {
		t.Errorf("accounts after the change: %d", code)
	}
	if session("newbie", given) != nil {
		t.Error("the given password still signs in")
	}

	// A reset is a given password again.
	code, out = do(admin, "PATCH", "/api/users/newbie", `{"reset":true}`)
	reset, _ := out["password"].(string)
	if code != 200 || reset == "" || !strings.Contains(stored(), "must_change: true") {
		t.Fatalf("reset: %d %v", code, out)
	}
	again := session("newbie", reset)
	if code, out := do(again, "GET", "/api/overview", ""); code != 403 || out["must_change"] != true {
		t.Errorf("the overview after a reset: %d %v", code, out)
	}
	// Signing out is always possible.
	if code, _ := do(again, "POST", "/api/logout", ""); code >= 400 {
		t.Errorf("signing out before the change: %d", code)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
