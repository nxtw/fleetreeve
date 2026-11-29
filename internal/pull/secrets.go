package pull

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// The API for secrets (see vaultkv.go for where they are kept). It can
// name them, set them and remove them - with the admin token - and it
// cannot read one back: the only reader of a secret's value is the
// compilation of a catalog that asks for it.

// SecretList is the answer of GET /v1/secrets.
type SecretList struct {
	// Available: this server has a Vault with a place for secrets. When
	// it is false, Reason says what is missing.
	Available bool         `json:"available"`
	Reason    string       `json:"reason,omitempty"`
	Secrets   []SecretInfo `json:"secrets"`
}

// mayManageSecrets checks for the token that may name, set and remove
// secrets: one of its own, so that a console given it holds nothing else
// (the admin token counts as always).
func (s *Server) mayManageSecrets(w http.ResponseWriter, r *http.Request) bool {
	if s.holds(r, "secrets") {
		return true
	}
	s.Log.Warn("request refused", "remote", r.RemoteAddr, "path", r.URL.Path, "status", http.StatusUnauthorized, "reason", "invalid API token")
	apiError(w, "this request needs the secrets or admin API token (fleetreeve token -api secrets|admin)", http.StatusUnauthorized)
	return false
}

// secretFunc is how a compilation reads secrets: from Vault, or not at all.
func (s *Server) secretFunc(ctx context.Context) compile.SecretFunc {
	if s.CA == nil {
		return nil
	}
	return func(name, field string) (string, error) { return s.CA.ReadSecret(ctx, name, field) }
}

func (s *Server) noSecrets(ctx context.Context) string {
	if s.CA == nil {
		return "this server has no Vault: secrets are kept in Vault (see docs/secrets.md)"
	}
	if err := s.CA.SecretsReady(ctx); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.mayManageSecrets(w, r) {
		return
	}
	list := SecretList{Secrets: []SecretInfo{}}
	if list.Reason = s.noSecrets(r.Context()); list.Reason == "" {
		secrets, err := s.CA.ListSecrets(r.Context())
		if err != nil {
			list.Reason = err.Error()
		} else {
			list.Available, list.Secrets = true, secrets
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func secretNameOf(r *http.Request) (string, bool) {
	name, err := url.PathUnescape(r.PathValue("name"))
	return name, err == nil && compile.ValidSecretName(name)
}

func (s *Server) setSecret(w http.ResponseWriter, r *http.Request) {
	if !s.mayManageSecrets(w, r) {
		return
	}
	name, ok := secretNameOf(r)
	if !ok {
		apiError(w, "a secret's name is words of letters, digits, _ . and -, separated by /", http.StatusBadRequest)
		return
	}
	var req struct {
		Value *string `json:"value"`
		By    string  `json:"by"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Value == nil {
		apiError(w, `bad request: expected {"value": "..."}`, http.StatusBadRequest)
		return
	}
	if *req.Value == "" {
		apiError(w, "a secret cannot be empty; remove it instead", http.StatusBadRequest)
		return
	}
	if reason := s.noSecrets(r.Context()); reason != "" {
		apiError(w, reason, http.StatusConflict)
		return
	}
	if err := s.CA.WriteSecret(r.Context(), name, *req.Value); err != nil {
		s.Log.Error("secret not set", "name", name, "error", err.Error())
		apiError(w, err.Error(), http.StatusBadGateway)
		return
	}
	s.Log.Info("secret set", "name", name, "by", req.By, "remote", r.RemoteAddr)
	s.record(Event{Time: time.Now().UTC().Format(time.RFC3339), Kind: "secret", Request: "set", Resource: name, RequestedBy: req.By})
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "status": "set"})
}

func (s *Server) dropSecret(w http.ResponseWriter, r *http.Request) {
	if !s.mayManageSecrets(w, r) {
		return
	}
	name, ok := secretNameOf(r)
	if !ok {
		apiError(w, "a secret's name is words of letters, digits, _ . and -, separated by /", http.StatusBadRequest)
		return
	}
	if reason := s.noSecrets(r.Context()); reason != "" {
		apiError(w, reason, http.StatusConflict)
		return
	}
	// Vault removes what is not there without a word; say so instead.
	if _, err := s.CA.ReadSecret(r.Context(), name, ""); errors.As(err, &ErrNoSecret{}) {
		apiError(w, "there is no secret "+name, http.StatusNotFound)
		return
	}
	if err := s.CA.DeleteSecret(r.Context(), name); err != nil {
		s.Log.Error("secret not removed", "name", name, "error", err.Error())
		apiError(w, err.Error(), http.StatusBadGateway)
		return
	}
	by := r.URL.Query().Get("by")
	s.Log.Info("secret removed", "name", name, "by", by, "remote", r.RemoteAddr)
	s.record(Event{Time: time.Now().UTC().Format(time.RFC3339), Kind: "secret", Request: "removed", Resource: name, RequestedBy: by})
	w.WriteHeader(http.StatusNoContent)
}
