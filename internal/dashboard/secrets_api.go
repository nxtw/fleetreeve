package dashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// Secrets in the console: admins name them, set them and remove them.
// Nothing here can show a value - the server's API has no way to read
// one back, so neither has the console.

func (d *Dashboard) secretsOK(w http.ResponseWriter, r *http.Request) (User, bool) {
	u, ok := d.identify(r)
	if d.Demo && d.Users == nil { // generated data, nobody to sign in
		u, ok = User{Name: "demo", Role: RoleAdmin}, true
	}
	switch {
	case !ok || u.Role != RoleAdmin:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "secrets are for the admin role"})
	case r.Method != http.MethodGet && r.Header.Get("X-Fleetreeve-Console") != "1":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "request refused: it did not come from the console"})
	case !d.Source.CanSecrets():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this console was not given the means to manage secrets (FLEETREEVE_SECRETS_TOKEN); `sudo fleetreeve vault secrets` on the server sets that up"})
	default:
		return u, true
	}
	return User{}, false
}

// canSecrets: the console holds the token for it, and an admin is asking.
func (d *Dashboard) canSecrets(r *http.Request) bool {
	if d.Demo && d.Users == nil {
		return true
	}
	u, ok := d.identify(r)
	return ok && u.Role == RoleAdmin && d.Source.CanSecrets()
}

func secretPath(name string) string {
	parts := strings.Split(name, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/v1/secrets/" + strings.Join(parts, "/")
}

// passOn hands the server's answer to the page: its JSON as it is, or its
// refusal as the page's kind of error.
func passOn(w http.ResponseWriter, b []byte, err error) {
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if len(b) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func (d *Dashboard) listSecrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.secretsOK(w, r); !ok {
		return
	}
	b, err := d.Source.Secrets(r.Context(), http.MethodGet, "/v1/secrets", nil)
	passOn(w, b, err)
}

func (d *Dashboard) setSecret(w http.ResponseWriter, r *http.Request) {
	u, ok := d.secretsOK(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !compile.ValidSecretName(name) {
		fail(w, errors.New("a secret's name is words of letters, digits, _ . and -, separated by / (for example mail/app-password)"))
		return
	}
	var req struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, errors.New("the request could not be read"))
		return
	}
	if req.Value == "" {
		fail(w, errors.New("enter a value"))
		return
	}
	b, err := d.Source.Secrets(r.Context(), http.MethodPut, secretPath(name), map[string]string{"value": req.Value, "by": u.Name + " (console)"})
	if err == nil {
		d.Log.Info("secret set through the console", "name", name, "by", u.Name, "remote", r.RemoteAddr)
	}
	passOn(w, b, err)
}

func (d *Dashboard) removeSecret(w http.ResponseWriter, r *http.Request) {
	u, ok := d.secretsOK(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !compile.ValidSecretName(name) {
		fail(w, errors.New("that cannot be a secret's name"))
		return
	}
	b, err := d.Source.Secrets(r.Context(), http.MethodDelete, secretPath(name)+"?by="+url.QueryEscape(u.Name+" (console)"), nil)
	if err == nil {
		d.Log.Info("secret removed through the console", "name", name, "by", u.Name, "remote", r.RemoteAddr)
	}
	passOn(w, b, err)
}
