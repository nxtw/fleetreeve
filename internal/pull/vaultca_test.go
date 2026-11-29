package pull

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Vault whose certificate cannot be verified is said to be that, with
// the way out, and is not blamed on the token; a Vault that says no is.
func TestVaultUnknownAuthorityIsNotTheTokensFault(t *testing.T) {
	answer := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer != http.StatusOK {
			w.WriteHeader(answer)
			w.Write([]byte(`{"errors":["permission denied"]}`))
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	ctx := context.Background()

	v, err := NewVault(srv.URL, "t", "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.EnableSecrets(ctx)
	if err == nil || !strings.Contains(err.Error(), "-vault-ca") || strings.Contains(err.Error(), "token") {
		t.Fatalf("an unverifiable Vault: %v", err)
	}

	// With its authority also trusted, Vault is reached.
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	if err := v.AlsoTrust(ca); err != nil {
		t.Fatal(err)
	}
	if _, err := v.call(ctx, http.MethodGet, "sys/mounts", nil, true); err != nil {
		t.Fatalf("with the authority trusted: %v", err)
	}

	answer = http.StatusForbidden
	_, err = v.EnableSecrets(ctx)
	if err == nil || !strings.Contains(err.Error(), "administrator's token") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a token that may not: %v", err)
	}

	if err := v.AlsoTrust(filepath.Join(t.TempDir(), "none.pem")); err == nil {
		t.Fatal("a missing file was accepted")
	}
}
