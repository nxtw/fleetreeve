package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	osuser "os/user"
	"strings"
	"time"

	"github.com/nxtw/fleetreeve/internal/compile"
	"github.com/nxtw/fleetreeve/internal/pull"
)

const secretUsage = `usage: fleetreeve secret list                    the secrets there are, and when each last changed
       fleetreeve secret set <name>              set a secret; the value is asked for, or read from standard input
       fleetreeve secret rm <name>               remove one
       (all through the fleetreeve server: -server and -secret-file, or .fleetreeve.yaml)

Secrets are kept in Vault and used in manifests and data as {{ secret "<name>" }}.
A value cannot be read back here: only a catalog that asks for it gets it.`

// secretCmd names, sets and removes secrets through the server's API.
// The value never is an argument: arguments are seen by every process
// and kept in shell histories.
func secretCmd(ctx context.Context, o *options) error {
	if len(o.args) == 0 {
		return fmt.Errorf("%s", secretUsage)
	}
	verb := o.args[0]
	if verb != "list" && verb != "ls" && verb != "set" && verb != "rm" && verb != "remove" {
		return fmt.Errorf("unknown: fleetreeve secret %s\n%s", verb, secretUsage)
	}
	c, token, err := apiClient(o, "secrets")
	if err != nil {
		return err
	}
	by := "the command line"
	if u, err := osuser.Current(); err == nil && u.Username != "" {
		by = u.Username + " (command line)"
	}
	switch verb {
	case "list", "ls":
		b, err := c.Get(ctx, "/v1/secrets", token)
		if err != nil {
			return err
		}
		var list pull.SecretList
		if err := json.Unmarshal(b, &list); err != nil {
			return fmt.Errorf("unexpected answer from the server")
		}
		if !list.Available {
			return fmt.Errorf("secrets cannot be used yet: %s", list.Reason)
		}
		if len(list.Secrets) == 0 {
			fmt.Println("No secrets yet. Set one with: fleetreeve secret set <name>")
			return nil
		}
		width := 4
		for _, s := range list.Secrets {
			width = max(width, len(s.Name))
		}
		for _, s := range list.Secrets {
			when := s.Updated
			if t, err := time.Parse(time.RFC3339Nano, s.Updated); err == nil {
				when = t.Local().Format("02-01-2006 15:04")
			}
			fmt.Printf("%-*s  changed %s  (version %d)\n", width, s.Name, when, s.Version)
		}
		return nil

	case "set":
		if len(o.args) != 2 {
			return fmt.Errorf("usage: fleetreeve secret set <name>   (the value is asked for, or read from standard input)")
		}
		name := o.args[1]
		if !compile.ValidSecretName(name) {
			return fmt.Errorf("%q cannot be a secret's name: use words of letters, digits, _ . and -, separated by /", name)
		}
		value, err := readSecretValue(name)
		if err != nil {
			return err
		}
		if _, err := c.Send(ctx, "PUT", "/v1/secrets/"+secretPath(name), token, map[string]string{"value": value, "by": by}); err != nil {
			return err
		}
		fmt.Printf("Secret %s is set. Use it as {{ secret %q }}; hosts get it at their next run.\n", name, name)
		return nil

	default: // rm
		if len(o.args) != 2 {
			return fmt.Errorf("usage: fleetreeve secret rm <name>")
		}
		name := o.args[1]
		if !compile.ValidSecretName(name) {
			return fmt.Errorf("%q cannot be a secret's name", name)
		}
		if _, err := c.Send(ctx, "DELETE", "/v1/secrets/"+secretPath(name)+"?by="+url.QueryEscape(by), token, nil); err != nil {
			return err
		}
		fmt.Printf("Secret %s is removed. A manifest that still asks for it no longer compiles.\n", name)
		return nil
	}
}

func secretPath(name string) string {
	parts := strings.Split(name, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// readSecretValue takes the value from a terminal without showing it, or
// from standard input when that is a file or a pipe. One line break at
// the end is the terminal's or echo's, not the secret's.
func readSecretValue(name string) (string, error) {
	st, err := os.Stdin.Stat()
	var value string
	if err == nil && st.Mode()&os.ModeCharDevice != 0 {
		a := &asker{in: bufio.NewReader(os.Stdin)}
		value = a.secret("Value of " + name + " (not shown)")
	} else {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return "", err
		}
		value = string(b)
	}
	value = strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r")
	if value == "" {
		return "", fmt.Errorf("no value given: nothing was changed")
	}
	return value, nil
}

// secrets is how a command that compiles here reads secrets: straight
// from Vault, when it was told where Vault is and has a token for it.
// Without, a manifest that asks for a secret is told why it gets none.
func (o *options) secrets(ctx context.Context) compile.SecretFunc {
	if o.vaultAddr == "" && os.Getenv("VAULT_ADDR") == "" {
		return nil
	}
	var v *pull.Vault
	var failed error
	return func(name, field string) (string, error) {
		if v == nil && failed == nil {
			token, err := serverVaultToken(o)
			if err == nil {
				v, err = vaultClient(o, token)
			}
			failed = err
		}
		if failed != nil {
			return "", failed
		}
		return v.ReadSecret(ctx, name, field)
	}
}
