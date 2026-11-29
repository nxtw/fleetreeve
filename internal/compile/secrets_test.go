package compile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func secretsProject(t *testing.T, manifest string) Input {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "site.yaml"), []byte(manifest), 0o644)
	inv := &Inventory{}
	h := &Host{Name: "web1.example.com"}
	return Input{Manifest: filepath.Join(dir, "site.yaml"), Host: h, Inventory: inv, Facts: map[string]any{}}
}

func TestSecretFunction(t *testing.T) {
	const manifest = `name: site
vars:
  token: '{{ secret "api/token" }}'
resources:
  - file: /etc/app.conf
    content: |
      token={{ .token }} user={{ secret "api/login" "username" }}
  - file: /etc/plain
    content: "plain\n"
  - exec: "echo hello"
    when: secret("api/token") != ""
`
	in := secretsProject(t, manifest)
	asked := []string{}
	in.Secrets = func(name, field string) (string, error) {
		asked = append(asked, name+"#"+field)
		switch name + "#" + field {
		case "api/token#":
			return "tok-12345", nil
		case "api/login#username":
			return "deploy", nil
		}
		return "", errors.New("there is no secret of that name")
	}
	cat, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	var conf, plain map[string]any
	for _, r := range cat.Resources {
		switch r.Title {
		case "/etc/app.conf":
			conf = r.Attrs
		case "/etc/plain":
			plain = r.Attrs
		}
	}
	if conf["content"] != "token=tok-12345 user=deploy\n" || conf["sensitive"] != true {
		t.Errorf("the file with secrets: %v", conf)
	}
	if plain["sensitive"] == true {
		t.Errorf("a file without one was marked: %v", plain)
	}
	if len(cat.Resources) != 3 {
		t.Errorf("a condition could not use a secret: %d resources", len(cat.Resources))
	}
	// Each secret is read once per catalog, however often it is used.
	if strings.Count(strings.Join(asked, " "), "api/token#") != 1 {
		t.Errorf("asked: %v", asked)
	}

	// Checking manifests needs no values: stand-ins do.
	in.Secrets, in.SecretPlaceholders = nil, true
	cat, err = Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range cat.Resources {
		if r.Title == "/etc/app.conf" && r.Attrs["content"] != "token=<secret api/token> user=<secret api/login>\n" {
			t.Errorf("with stand-ins: %v", r.Attrs["content"])
		}
	}

	// Nowhere to read them from is said, not passed over.
	in.SecretPlaceholders = false
	if _, err = Compile(in); err == nil || !strings.Contains(err.Error(), `secret "api/token"`) || !strings.Contains(err.Error(), "Vault") {
		t.Errorf("without a store: %v", err)
	}

	// A secret that is not there names itself, and a lookup's error
	// never carries a value.
	in.Secrets = func(name, _ string) (string, error) { return "", errors.New("there is no secret of that name") }
	if _, err = Compile(in); err == nil || !strings.Contains(err.Error(), `secret "api/token": there is no secret of that name`) {
		t.Errorf("a missing secret: %v", err)
	}
}

func TestSecretNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"mail/app-password": true, "a": true, "shop/db/password_2": true, "v1.2": true,
		"": false, "/a": false, "a/": false, "a//b": false, "../sys": false, "a/../b": false, "a b": false, "-a": false, "a?list=true": false, "a/.b": false,
		strings.Repeat("a", 201): false,
	} {
		if ValidSecretName(name) != ok {
			t.Errorf("%q: valid %v, want %v", name, !ok, ok)
		}
	}
	in := secretsProject(t, "name: site\nresources:\n  - file: /etc/x\n    content: '{{ secret \"../sys/raw\" }}'\n")
	in.Secrets = func(string, string) (string, error) { t.Error("a bad name was looked up"); return "", nil }
	if _, err := Compile(in); err == nil || !strings.Contains(err.Error(), "a secret's name is") {
		t.Errorf("a bad name: %v", err)
	}
}

// What a host says about itself is text. A fact that holds a template
// must not be evaluated by the server - not through a variable that
// uses the fact, and not through a parameter of an include - or a host
// could have any secret (or anything else a template can reach) sent to it.
func TestFactsAreNeverTemplates(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "site.yaml"), []byte(`name: site
vars:
  greeting: "Welcome to {{ .facts.hostname }}"
  banner: "{{ .greeting }}!"
  chain_c: plain
  chain_b: "{{ .chain_c }}"
  chain_a: "{{ .chain_b }}"
  from_vault: '{{ secret "odd/value" }}'
  uses_vault: "<{{ .from_vault }}>"
include:
  - manifest: inner.yaml
    vars:
      passed: "{{ .facts.hostname }}"
resources:
  - file: /etc/motd
    content: "{{ .banner }}"
  - file: /etc/chain
    content: "{{ .chain_a }}"
  - file: /etc/odd
    content: "{{ .uses_vault }}"
`), 0o644)
	os.WriteFile(filepath.Join(dir, "inner.yaml"), []byte(`vars:
  wrapped: "[{{ .passed }}]"
resources:
  - file: /etc/inner
    content: "{{ .wrapped }}"
`), 0o644)
	const attack = `{{ secret "other/hosts-password" }}{{ env "HOME" }}`
	asked := []string{}
	in := Input{Manifest: filepath.Join(dir, "site.yaml"), Host: &Host{Name: "web1.example.com"}, Inventory: &Inventory{},
		Facts: map[string]any{"hostname": attack},
		Secrets: func(name, _ string) (string, error) {
			asked = append(asked, name)
			if name == "odd/value" {
				return `a value with {{ secret "other/hosts-password" }} in it`, nil
			}
			return "STOLEN", nil
		}}
	cat, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range cat.Resources {
		got[r.Title], _ = r.Attrs["content"].(string)
	}
	want := map[string]string{
		"/etc/motd":  "Welcome to " + attack + "!",
		"/etc/inner": "[" + attack + "]",
		"/etc/chain": "plain",
		"/etc/odd":   `<a value with {{ secret "other/hosts-password" }} in it>`,
	}
	for title, w := range want {
		if got[title] != w {
			t.Errorf("%s:\n got %q\nwant %q", title, got[title], w)
		}
	}
	for _, name := range asked {
		if name != "odd/value" {
			t.Errorf("a secret was read that no manifest asks for: %s", name)
		}
	}
	for title, content := range got {
		if strings.Contains(content, "STOLEN") {
			t.Errorf("%s holds a secret the host chose: %q", title, content)
		}
	}

	// Variables that go round in a circle are still found out.
	os.WriteFile(filepath.Join(dir, "loop.yaml"), []byte("name: loop\nvars:\n  a: \"{{ .b }}\"\n  b: \"{{ .a }}\"\nresources: []\n"), 0o644)
	in.Manifest = filepath.Join(dir, "loop.yaml")
	if _, err := Compile(in); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Errorf("a loop of variables: %v", err)
	}
}

// A title is shown everywhere, so a secret in one is refused; and the
// catalog says which values the host must keep out of what it reports.
func TestSecretsInTitlesAndMask(t *testing.T) {
	in := secretsProject(t, `name: site
resources:
  - exec: 'curl -H "Token: {{ secret "api/token" }}" https://example.com'
`)
	in.Secrets = func(string, string) (string, error) { return "tok-12345", nil }
	if _, err := Compile(in); err == nil || !strings.Contains(err.Error(), "title") || strings.Contains(err.Error(), "tok-12345") {
		t.Errorf("a secret in a title: %v", err)
	}
	in = secretsProject(t, `name: site
resources:
  - exec: call the API
    command: 'curl -H "Token: {{ secret "api/token" }}" -u "{{ secret "api/long-one" }}" https://example.com'
`)
	in.Secrets = func(name, _ string) (string, error) {
		if name == "api/token" {
			return "tok-12345", nil
		}
		return "tok-12345-and-more", nil
	}
	cat, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	// Longest first, so that one value inside another is replaced whole.
	if len(cat.Mask) != 2 || cat.Mask[0] != "tok-12345-and-more" || cat.Mask[1] != "tok-12345" {
		t.Errorf("mask: %q", cat.Mask)
	}
	in.Secrets, in.SecretPlaceholders = nil, true
	if cat, err = Compile(in); err != nil || len(cat.Mask) != 0 {
		t.Errorf("with stand-ins there is nothing to mask: %v %q", err, cat.Mask)
	}
}

// The catalog goes to the host, so it must hold no secret the host's own
// resources do not: not one read for a variable nothing uses, for a
// condition, or for a resource that is only exported to other hosts.
func TestCatalogHoldsOnlyItsOwnSecrets(t *testing.T) {
	in := secretsProject(t, `name: site
vars:
  unused: '{{ secret "other/unused-variable" }}'
resources:
  - file: /etc/app.conf
    content: 'token={{ secret "app/token" }}'
  - file: /etc/flag
    content: "on"
    when: secret("other/only-a-condition") != ""
  - file: /etc/for-others
    content: 'key={{ secret "other/only-exported" }}'
    export: monitoring
`)
	values := map[string]string{"app/token": "value-of-app-token", "other/unused-variable": "value-of-unused", "other/only-a-condition": "value-of-condition", "other/only-exported": "value-of-exported"}
	in.Secrets = func(name, _ string) (string, error) { return values[name], nil }
	cat, exports, err := CompileExports(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Mask) != 1 || cat.Mask[0] != "value-of-app-token" {
		t.Errorf("mask: %q", cat.Mask)
	}
	whole, _ := json.Marshal(cat)
	for name, v := range values {
		if name != "app/token" && strings.Contains(string(whole), v) {
			t.Errorf("the catalog holds %s, which none of the host's resources uses", name)
		}
	}
	if !strings.Contains(string(whole), "value-of-app-token") {
		t.Error("the catalog lost the secret it does use")
	}
	// The exported resource has its secret, and is marked for those who collect it.
	if len(exports) != 1 || exports[0].Attrs["content"] != "key=value-of-exported" || exports[0].Attrs["sensitive"] != true {
		t.Errorf("exports: %+v", exports)
	}
}
