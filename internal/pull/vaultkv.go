package pull

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// Secrets: besides signing certificates, Vault can keep the values
// manifests must not hold themselves. They are in a key-value engine
// (version 2) of fleetreeve's own, one entry per secret, the value in
// its field "value". The server reads them when it compiles a catalog
// that asks for one ({{ secret "name" }}); hosts never talk to Vault.

// SecretsMount is where that engine is mounted unless told otherwise.
const SecretsMount = "fleetreeve"

// secretField is the field a secret's value is in.
const secretField = "value"

// SecretInfo is what can be said about a secret without saying it.
type SecretInfo struct {
	Name    string `json:"name"`
	Updated string `json:"updated,omitempty"`
	Version int    `json:"version,omitempty"`
}

// ErrNoSecret is what reading a secret that is not there returns.
type ErrNoSecret struct{ Name string }

func (e ErrNoSecret) Error() string { return "there is no secret of that name" }

func (v *Vault) secretsMount() string {
	if m := strings.Trim(v.Secrets, "/"); m != "" {
		return m
	}
	return SecretsMount
}

// kv does one request to the secrets engine and says whether the answer
// was "not there", which Vault gives for an entry, a directory and a
// mount alike.
func (v *Vault) kv(ctx context.Context, method, path string, body any) (b []byte, missing bool, err error) {
	var payload io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		payload = bytes.NewReader(j)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.Addr+"/v1/"+v.secretsMount()+"/"+path, payload)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("X-Vault-Token", v.Token)
	if v.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.Namespace)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.http.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("Vault at %s cannot be reached: %v", v.Addr, err)
	}
	defer resp.Body.Close()
	b, _ = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, true, nil
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, false, fmt.Errorf("Vault is sealed: unseal it (`fleetreeve vault unseal`) and secrets can be read again")
	case resp.StatusCode == http.StatusForbidden:
		return nil, false, fmt.Errorf("Vault does not let the server's token at its secrets (%s/): have an administrator of Vault run `fleetreeve vault secrets` once", v.secretsMount())
	case resp.StatusCode >= 300:
		// Never the body: for a write, Vault's answer can quote what was sent.
		return nil, false, fmt.Errorf("Vault refused (%s)", resp.Status)
	}
	return b, false, nil
}

// ReadSecret returns a secret's value, or another of its fields.
func (v *Vault) ReadSecret(ctx context.Context, name, field string) (string, error) {
	if !compile.ValidSecretName(name) {
		return "", fmt.Errorf("%q cannot be a secret's name", name)
	}
	if field == "" {
		field = secretField
	}
	b, missing, err := v.kv(ctx, http.MethodGet, "data/"+name, nil)
	if err != nil {
		return "", err
	}
	if missing {
		return "", ErrNoSecret{name}
	}
	var resp struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return "", fmt.Errorf("Vault's answer could not be read")
	}
	if resp.Data.Data == nil {
		return "", ErrNoSecret{name} // deleted: only its history is left
	}
	val, ok := resp.Data.Data[field]
	if !ok {
		return "", fmt.Errorf("it has no field %q", field)
	}
	if s, isText := val.(string); isText {
		return s, nil
	}
	return fmt.Sprint(val), nil
}

// WriteSecret sets a secret's value, making the secret if need be. Other
// fields it may have, written by other means, are kept.
func (v *Vault) WriteSecret(ctx context.Context, name, value string) error {
	if !compile.ValidSecretName(name) {
		return fmt.Errorf("%q cannot be a secret's name: use words of letters, digits, _ . and -, separated by /", name)
	}
	data := map[string]any{}
	if b, missing, err := v.kv(ctx, http.MethodGet, "data/"+name, nil); err != nil {
		return err
	} else if !missing {
		var resp struct {
			Data struct {
				Data map[string]any `json:"data"`
			} `json:"data"`
		}
		if json.Unmarshal(b, &resp) == nil && resp.Data.Data != nil {
			data = resp.Data.Data
		}
	}
	data[secretField] = value
	_, missing, err := v.kv(ctx, http.MethodPost, "data/"+name, map[string]any{"data": data})
	if err == nil && missing {
		err = v.noEngine()
	}
	return err
}

// DeleteSecret removes a secret and its earlier values for good.
func (v *Vault) DeleteSecret(ctx context.Context, name string) error {
	if !compile.ValidSecretName(name) {
		return fmt.Errorf("%q cannot be a secret's name", name)
	}
	_, _, err := v.kv(ctx, http.MethodDelete, "metadata/"+name, nil)
	return err
}

// ListSecrets names every secret, with when it last changed.
func (v *Vault) ListSecrets(ctx context.Context) ([]SecretInfo, error) {
	out := []SecretInfo{}
	var walk func(prefix string, depth int) error
	walk = func(prefix string, depth int) error {
		b, missing, err := v.kv(ctx, http.MethodGet, "metadata/"+prefix+"?list=true", nil)
		if err != nil || missing {
			return err
		}
		var resp struct {
			Data struct {
				Keys []string `json:"keys"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &resp); err != nil {
			return fmt.Errorf("Vault's answer could not be read")
		}
		for _, k := range resp.Data.Keys {
			// Entries put there by other means, under names fleetreeve
			// would not give, are not its secrets: they are passed over.
			if !compile.ValidSecretName(strings.TrimSuffix(prefix+k, "/")) {
				continue
			}
			if strings.HasSuffix(k, "/") {
				if depth < 12 {
					if err := walk(prefix+k, depth+1); err != nil {
						return err
					}
				}
				continue
			}
			info := SecretInfo{Name: prefix + k}
			if m, missing, err := v.kv(ctx, http.MethodGet, "metadata/"+prefix+k, nil); err == nil && !missing {
				var meta struct {
					Data struct {
						Updated string `json:"updated_time"`
						Current int    `json:"current_version"`
						Vers    map[string]struct {
							Destroyed bool   `json:"destroyed"`
							Deleted   string `json:"deletion_time"`
						} `json:"versions"`
					} `json:"data"`
				}
				if json.Unmarshal(m, &meta) == nil {
					info.Updated, info.Version = meta.Data.Updated, meta.Data.Current
				}
			}
			if len(out) < 5000 {
				out = append(out, info)
			}
		}
		return nil
	}
	if err := walk("", 0); err != nil {
		return nil, err
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

// SecretsReady reports whether the engine is there and the token may use it.
func (v *Vault) SecretsReady(ctx context.Context) error {
	b, missing, err := v.kv(ctx, http.MethodGet, "config", nil)
	if err != nil {
		return err
	}
	if missing || len(b) == 0 {
		return v.noEngine()
	}
	return nil
}

func (v *Vault) noEngine() error {
	return fmt.Errorf("Vault has no place for fleetreeve's secrets yet (%s/): have an administrator of Vault run `fleetreeve vault secrets` once", v.secretsMount())
}

// EnableSecrets makes sure of the engine and lets the server's token use
// it. It takes a token that may administer Vault. What is there is kept.
func (v *Vault) EnableSecrets(ctx context.Context) (did []string, err error) {
	mount := v.secretsMount()
	b, err := v.call(ctx, http.MethodGet, "sys/mounts", nil, true)
	var refused *errRefused
	if errors.As(err, &refused) {
		return nil, fmt.Errorf("this token may not look at Vault's secrets engines; it takes an administrator's token: %v", err)
	} else if err != nil {
		return nil, err
	}
	var mounts map[string]json.RawMessage
	json.Unmarshal(b, &mounts)
	if data, ok := mounts["data"]; ok {
		var inner map[string]json.RawMessage
		if json.Unmarshal(data, &inner) == nil && len(inner) > 0 {
			mounts = inner
		}
	}
	if raw, ok := mounts[mount+"/"]; ok {
		var m struct {
			Type    string
			Options map[string]string
		}
		json.Unmarshal(raw, &m)
		if m.Type != "kv" || m.Options["version"] != "2" {
			return nil, fmt.Errorf("%s/ in Vault is not a key-value engine of version 2 (it is %q): choose another mount with -vault-secrets", mount, m.Type)
		}
		did = append(did, "the secrets engine at "+mount+"/ was there already")
	} else {
		if _, err := v.call(ctx, http.MethodPost, "sys/mounts/"+mount, map[string]any{"type": "kv", "description": "secrets for fleetreeve manifests",
			"options": map[string]string{"version": "2"}}, true); err != nil {
			return did, err
		}
		did = append(did, "mounted a key-value engine (version 2) for secrets at "+mount+"/")
	}
	policy, err := v.writePolicy(ctx)
	if err != nil {
		return did, err
	}
	return append(did, "policy "+policy+": the server may also read, write and remove secrets in "+mount+"/, and nothing else in Vault"), nil
}
