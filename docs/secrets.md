# Secrets

A password, a token or a key does not belong in a manifest, in data or
in the repository they are kept in. fleetreeve keeps such values in
[HashiCorp Vault](https://developer.hashicorp.com/vault) - the same one
that can sign the hosts' certificates - and a manifest asks for one by
name:

```yaml
resources:
  - file: /etc/shop/database.conf
    content: |
      user=shop
      password={{ secret "shop/db-password" }}
    mode: 0600
```

The same works in variables and in data:

```yaml
# data/common.yaml
alertmanager_smtp_password: '{{ secret "mail/app-password" }}'
```

and in a condition: `when: secret("feature/flag") == "on"`.

## How it works

- **Only the fleetreeve server reads secrets.** It does so while it
  compiles a host's catalog, for the secrets that catalog asks for. Hosts
  never talk to Vault and hold no token for it.
- **A host gets the secrets its own resources hold**, and no others -
  not one that a variable names but nothing on that host uses - inside
  its catalog, over the connection that already carries its configuration.
  It cannot ask for others: which secrets a host gets is decided by your
  manifests and data, not by the host.
- **What holds a secret is not shown.** A `file` whose content contains
  one is treated as `sensitive: true` whether or not the manifest says
  so: no diff of it in a dry run, in reports, in the console or in the
  history. And whatever else a run reports - the error of a command that
  failed, a change line - has `(secret)` where a secret's value would
  have been: the host replaces it before the report leaves it.
- **A secret cannot be in a resource's title.** The title is the
  resource's name in every report and log and cannot be hidden, so such
  a manifest does not compile. Give the resource a title of its own and
  put the secret in an attribute (`command:`, `content:`).
- **A value goes in and does not come out.** The console and
  `fleetreeve secret` can name secrets, set them and remove them. Neither
  can show one, because the server's API has no request that returns a
  value.

## Setting it up

Secrets need the server to use Vault. `sudo fleetreeve setup` with Vault
(`-vault-deploy` runs one for you) prepares everything: a key-value
engine of fleetreeve's own (`fleetreeve/`, version 2) beside the one for
certificates, and leave for the server's token to use it.

**A Vault that an earlier fleetreeve set up** needs one step, once, with
a token that may administer Vault (the root token from when it was
deployed):

```sh
sudo fleetreeve vault secrets -vault-addr https://vault.example.com:8200
```

It asks for the token, or takes `$VAULT_TOKEN`; it is used and not kept.
A Vault that `fleetreeve setup` runs on the same machine is recognised
by its certificate without more; for a Vault elsewhere whose certificate
is not signed by an authority the system trusts, add `-vault-ca <file>`.
The step mounts the engine, extends the server's policy - the server's
own token follows at once, without a restart - and, when the console
runs on the same machine, gives it its token for secrets and restarts
it. Running it again changes nothing.

## Managing secrets

In the **console**, admins find *Secrets* in the menu: the list, when
each was last set, a form to add one, and per secret *Replace value* and
*Remove*.

On the **command line**, on the server (or anywhere with `-server` and
`-secret-file`):

```sh
fleetreeve secret list
fleetreeve secret set mail/app-password        # asks for the value, without showing it
fleetreeve secret set shop/tls-key < key.pem   # or reads it from a file or a pipe
fleetreeve secret rm mail/app-password
```

The value is never an argument: arguments are visible to every process
on the machine and end up in the shell's history.

A name is words of letters, digits, `_`, `.` and `-`, separated by `/`:
`mail/app-password`, `shop/db/password`. The slashes are only there to
keep things apart.

Hosts get a new value at their next run. Removing a secret that a
manifest still asks for makes that host's catalog fail to compile, with
the secret's name in the error; the host goes on with what it last got.

Every time a secret is set or removed is in the server's log and in the
console's log, with the name and who did it - never the value.

## Who may do what

| | may |
| --- | --- |
| a console **admin** | list, set, replace, remove |
| a console operator or viewer | nothing: the menu item is not there, and the console refuses the requests |
| the API's `secrets` token (`fleetreeve token -api secrets`) | list, set, remove; nothing else on the server |
| the API's `admin` token | the same, besides everything else |
| the `read`, `operator` and `exec` tokens | nothing |
| the server's token in Vault | the secrets engine, and signing and revoking certificates; nothing else in Vault |

The console manages secrets with a token of its own
(`FLEETREEVE_SECRETS_TOKEN` in its settings), so that it holds no more
than that.

## Commands that compile themselves

`fleetreeve plan` and `fleetreeve apply` compile on the machine they are
run on, so there they read Vault directly, when told where it is:

```yaml
# .fleetreeve.yaml
vault-addr: https://vault.example.com:8200
vault-token-file: /var/lib/fleetreeve-server/vault/token    # the server's
```

Without these, a manifest that asks for a secret is told that there is
nowhere to read it from. `fleetreeve validate` and `fleetreeve graph`
need no Vault: they put a stand-in (`<secret name>`) where a value would
go, which is enough to check a manifest - on a laptop, or in CI.

## Good to know

- **Whoever writes the manifests can use every secret.** A manifest,
  data, or a module you installed can ask for any secret by name and put
  it where it likes; secrets are not divided between them. Install
  modules you trust, as you would anyway: they run as root on your hosts.
- **Do not build a secret's name from facts**
  (`secret (print "db/" .facts.something)`): facts are what a host says
  they are, so the host would be choosing its secret.
- **A secret that has several fields** - written to Vault by other
  means - is read with the field's name: `{{ secret "shop/db" "username" }}`.
  Without one, the field is `value`, which is what the console and
  `fleetreeve secret set` write. Setting a value keeps the other fields.
- **Where a secret ends up is where you put it.** In a `file`, set a
  `mode` that fits. In the `command` of an `exec` it is kept out of
  fleetreeve's reports, but it is visible to other processes on the host
  while the command runs: have the command read it from a file instead.
- **Values shorter than four characters are not masked** or marked:
  they would be found in every other word. A secret that short is not one.
- **A host on an older fleetreeve** (before this feature) does not mask
  what it reports. Hosts installed from a package upgrade themselves at
  their next run.
- **A host keeps its last catalog** (readable by root only) so that it
  can go on when the server is away. The secrets in it are the host's own.
- **Vault sealed or away:** catalogs that ask for a secret cannot be
  compiled. Hosts keep enforcing the catalog they have, and their runs
  say the server could not be reached. `fleetreeve vault unseal`.
- **An exported resource can hold a secret**; it is then kept in the
  server's store of exports, which only the server's user reads, and the
  hosts that collect it treat it as sensitive too.
- **Earlier values** are kept by Vault as versions until the secret is
  removed, which removes them all.
- **Backup:** the secrets are in Vault's data
  (`/var/lib/fleetreeve-server/vault` when fleetreeve runs it). Without
  that directory and the unseal key there are no secrets.
- **A secret's value is text, whatever is in it.** One that holds
  `{{ ... }}` is passed on as it is and never read as a template.
