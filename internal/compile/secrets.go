package compile

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/nxtw/fleetreeve/internal/core"
)

// Secrets are values a manifest must not hold itself - a password, a
// token - and so asks for by name: {{ secret "mail/password" }}. Where
// they are kept is not this package's business: whoever compiles hands
// it a way to look one up (the server reads them from Vault).

// SecretFunc returns the value of a secret. field is "" for the value
// itself, or the name of another field of a secret that has several.
type SecretFunc func(name, field string) (string, error)

var secretName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*(/[A-Za-z0-9][A-Za-z0-9_.-]*)*$`)

// ValidSecretName says whether name can be a secret's: words of letters,
// digits, "_", "." and "-", separated by "/".
func ValidSecretName(name string) bool {
	return len(name) <= 200 && secretName.MatchString(name) && !strings.Contains(name, "..")
}

// secretsKey is where templates find the secrets of the compilation they
// are part of. It travels with the data, since that is all a template
// function gets to see.
const secretsKey = "__secrets"

// secretBox is one compilation's access to secrets. It remembers every
// value it handed out, so that what holds one can be treated as such.
type secretBox struct {
	lookup      SecretFunc
	placeholder bool
	mu          sync.Mutex
	got         map[string]string // name and field -> value
	values      map[string]bool   // every value handed out
}

// MarshalJSON keeps the box out of anything the data is written to.
func (b *secretBox) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func (b *secretBox) get(name, field string) (string, error) {
	if !ValidSecretName(name) {
		return "", fmt.Errorf("secret %q: a secret's name is words of letters, digits, _ . and -, separated by /", name)
	}
	if b == nil {
		return "", fmt.Errorf("secret %q: secrets cannot be used here", name)
	}
	if b.placeholder {
		return "<secret " + name + ">", nil
	}
	if b.lookup == nil {
		return "", fmt.Errorf("secret %q: there is nowhere to read secrets from. They are kept in Vault and read by the fleetreeve server (or by a command given -vault-addr and -vault-token-file); see docs/secrets.md", name)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := name + "\x00" + field
	if v, ok := b.got[key]; ok {
		return v, nil
	}
	v, err := b.lookup(name, field)
	if err != nil {
		return "", fmt.Errorf("secret %q: %v", name, err)
	}
	if b.got == nil {
		b.got, b.values = map[string]string{}, map[string]bool{}
	}
	b.got[key] = v
	// A value this short is in every other string; it marks nothing.
	if len(v) >= 4 {
		b.values[v] = true
	}
	return v, nil
}

// holds reports whether v, or anything in it, contains a secret's value.
func (b *secretBox) holds(v any) bool {
	switch x := v.(type) {
	case string:
		for s := range b.values {
			if strings.Contains(x, s) {
				return true
			}
		}
	case map[string]any:
		for _, e := range x {
			if b.holds(e) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if b.holds(e) {
				return true
			}
		}
	case []string:
		for _, e := range x {
			if b.holds(e) {
				return true
			}
		}
	}
	return false
}

// guard marks what holds a secret: a file's content is then never shown,
// whether or not the manifest thought of saying so. A title cannot be
// hidden - it is the resource's name in every report, log and console -
// so a secret in one is refused.
func (b *secretBox) guard(res []*core.Resource) error {
	if b == nil || len(b.values) == 0 {
		return nil
	}
	for _, r := range res {
		if b.holds(r.Title) {
			return fmt.Errorf("%s: the title of this %s holds a secret; a title is shown everywhere and cannot be hidden. Give it a title of its own and put the secret in an attribute", r.Origin, r.Type)
		}
		if r.Type == "file" && !r.Bool("sensitive") && b.holds(map[string]any(r.Attrs)) {
			r.Attrs["sensitive"] = true
		}
	}
	return nil
}

// mask lists, longest first, the secrets that are in these resources:
// the host that runs them replaces those values in whatever the run
// reports (an error that quotes a command, a change line) before that
// leaves the host. Only those: a secret that was read for a variable the
// host's resources do not use, for a condition, or for a resource that
// is exported to others, is not this host's to have, and the list goes
// to the host.
func (b *secretBox) mask(res []*core.Resource) []string {
	if b == nil || len(b.values) == 0 {
		return nil
	}
	var out []string
	for v := range b.values {
		one := &secretBox{values: map[string]bool{v: true}}
		for _, r := range res {
			if one.holds(map[string]any(r.Attrs)) {
				out = append(out, v)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}
