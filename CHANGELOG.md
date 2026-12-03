# Changelog

What changed for users, newest first. Versions follow
[semantic versioning](https://semver.org); while the major version is 0, a
minor version may change behaviour, and this file says where.

## 0.9.0

- **New: connections between modules.** Modules that belong together
  now find each other by themselves. A module says in its `module.yaml`
  what it connects to (`connections:`), its resources say `connect:`,
  the other module takes them in with `collect:` and `connected: true`.
  As soon as both modules are in use the connection is there: no tag to
  choose, no variable to set on either side. See
  [Connections](docs/connections.md). The modules of
  fleetreeve-modules v0.20.0 use it for Prometheus, node_exporter,
  Alertmanager, Loki and Grafana.
- **Changed: the console's page *Exports* is now *Connections*,** and you
  can change things there. It lists each connection in the module's own
  words ("Prometheus reads this host's metrics") with the hosts on both
  sides. Admins on a console that may change the inventory can turn a
  connection off or on, and leave single hosts out. What it writes is the
  variable `connections_off` in the inventory, which you can also set by
  hand. What your own manifests export is on the same page, under *From
  your own manifests*.
- **Changed: an export no longer waits for the collecting host's next
  run.** When what a host exports changes, the server asks the hosts
  whose `collect` fits to run now. This holds for connections and for
  your own `export:` and `collect:` alike, on a server that takes
  requests for hosts (`-actions`, which `fleetreeve setup` gives it).

## 0.8.0

- **New: you can see what hosts export for each other.** The console has
  a page *Exports*: per tag, the hosts that collect it, whether each is
  up to date and what it took in, and every exported resource with the
  hosts that took it. It says so when no host collects what is exported,
  when a collect has nothing to take in yet, and when a host will only
  catch up at its next run, with *Apply now* next to it. `fleetreeve
  exports [tag]` shows the same in a terminal, and `GET /v1/exports` in
  the API. Names only, never what a resource holds. A host's `collect`
  is listed from its first run on this version.
- **New: the Exports page draws it.** A lane per tag: the hosts that
  export, the server that keeps it, the hosts that collect, with lines
  that move for what was taken in and dotted ones for what waits for a
  host's next run or is collected by no host.
- **Changed: a resource taken in from another host says so** on the
  host's page, under *Resources*: "exported by web1.example.com". It is
  now listed under the manifest that collects it, where its source used
  to read as a garbled name.

## 0.7.3

- **Fixed: a change of the inventory showed in the log as
  "[object HTMLDivElement]"** instead of what was changed.

## 0.7.2

- **Changed: a host has a page with tabs.** Opening a host no longer
  slides a panel in with everything below each other. It opens as a page
  with four tabs: *Summary* (the last run in figures, what it did, and
  what is known about the host), *Resources* (everything applied),
  *Earlier versions* (what can be rolled back) and *History* (the log of
  that host). The page stays on the tab you were on after an action.
- **Changed: the pages of the console look alike.** Run is a card over
  the page's width like the parts of every other page, tags have one
  size everywhere, and everything that folds open has the same marker.
- **Fixed: Overview, Hosts and Needs attention in the menu did nothing
  while a section was open as a page.** They now close it.

## 0.7.1

- **Changed: the console's sections have room.** Log, Run, Inventory,
  Modules, Secrets and Accounts open as a page of their own beside the
  menu, over the whole width, and no longer as a narrow panel over the
  overview; the menu shows which one is open. In Inventory and Modules
  a field has its label beside it and a line between it and the next,
  and text, tags and fields are larger. A host's details still slide
  in from the side, a little wider.

## 0.7.0

- **New: a Modules page in the console.** Every module installed in
  the project: what it does, the version that was fetched and from
  where, which hosts have it and what gives it to them, the resource
  types it brings, and its settings - the module's own value of each,
  and every place where the project gives it another one, with the
  hosts that get it. It comes with the inventory in the console
  (`fleetreeve setup -console-inventory`) and is for admins. In the
  API it is `GET /v1/modules`.

## 0.6.4

- **Changed: the inventory page offers only modules that would be
  new.** A host's list of modules to give leaves out the ones it has
  already - by the manifest, a group or another module, saved or being
  changed on the page. A group's list leaves out the ones every host
  in it has.

## 0.6.3

- **Fixed: the modules a host has were not listed** where the manifest
  exports or collects resources: the inventory page showed "not known"
  for every host.

## 0.6.2

- **New: the inventory page shows the modules a host has.** Each host
  lists every module its configuration includes as things are saved,
  and what gives it: a line of the manifest, a group or the host in
  the inventory, or another module that builds on it. In the API it is
  `host_modules` of `GET /v1/inventory`.

## 0.6.1

- **Fixed: the console's overview left roles out.** "Every host, by
  role" showed each host under its first group only, so a group that
  was no host's first was not there at all. A host now shows under
  every group it is in.

## 0.6.0

- **New: the inventory in the console.** Admins find *Inventory* in the
  menu: the groups and their hosts, the modules and variables of groups
  and hosts, the hosts and their addresses - to read and to change.
  Before a change is saved the server shows what it means for every
  host: the resources it gets, and the ones that leave it and are
  removed from the host. It is saved in `inventory.yaml` itself, only
  where it changes something; your comments and layout stay, and you
  can go on editing the file by hand. It is off until
  `sudo fleetreeve setup -console-inventory` (or the question setup
  asks) turns it on: only then may the server write that one file. See
  [docs/inventory.md](docs/inventory.md#in-the-console).
- **New: modules by group.** A group or a host in the inventory can
  name the modules its hosts get (`modules: [acme.nginx,
  acme.nginx/tls]`), which is the same as including them in the
  manifest for that group. See
  [docs/inventory.md](docs/inventory.md#modules-by-group).
- **New in the API:** `GET` and `POST /v1/inventory`, with a token of
  their own (`fleetreeve token -api inventory`).
- **Changed: a host's address is checked.** An inventory with an
  address that starts with a hyphen or holds a space is refused: `ssh`
  could have read it as an option.
- The server keeps what each host last said about itself (`facts` in
  its data directory), to work out the effect of a change between
  runs.

## 0.5.0

- **Changed: removal is part of every resource type.** What fleetreeve
  gives a host, it takes back when the resource leaves the host's
  configuration - deleted from the manifest, a condition that no longer
  holds, a host that left a group. Files, packages, accounts and
  services did this; now every type does, and `fleetreeve types <type>`
  says for each what leaving means. See
  [docs/state-and-rollback.md](docs/state-and-rollback.md#removal).
  - **`line`**: a line that fleetreeve wrote is taken out of the file
    again.
  - **A module's types**: a resource is removed the way its module says,
    as a rule by applying it once more with `ensure: absent`. That also
    works after the module itself has left the project: the host keeps
    the type for it.
  - **Data stays.** A directory with files in it that fleetreeve did not
    put there, a database: kept, and the run says so.
  - **`remove` on any resource** says otherwise: `remove: all` takes the
    data too, `remove: nothing` leaves the resource as it is.
- **Changed: modules must say how their work is undone, or they are
  refused.** A type that runs a script needs `remove` (the parameters
  that take a resource away, or `keep`, or `none`), and every `exec` in
  a module needs `undo` (a command, or `none`). **Modules written for
  0.4.0 or earlier do not load until they have both**; the error names
  the file and what to add. The fleetreeve modules have them from
  v0.19.0: update the modules of a project before upgrading its server.
  See [docs/module-development.md](docs/module-development.md#removal).
- What a host remembers now includes what it takes to remove a resource:
  the parameters of a module's type, the digest of a line. A parameter
  that holds a secret is left out, and the removal is done without it.

## 0.4.0

- **Changed: a host that leaves a group loses what the group gave it.**
  Take a resource out of a host's configuration and fleetreeve removes
  what it created; for services and commands that meant only that they
  were forgotten. A host taken out of a group so kept running the
  group's service, with the unit and the user already removed, and kept
  the programs a command had installed. Now:
  - a **service** that is fleetreeve's is stopped and taken out of the
    boot: one it found stopped and not enabled and set going, or one
    whose unit is a file fleetreeve created or comes from a package
    fleetreeve installed. A service that was in use before fleetreeve
    managed it is left alone, as before;
  - an **`exec`** can say how it is undone, with `undo`: a command that
    runs once when the resource leaves, on a host where fleetreeve ran the
    exec. It is kept in the host's state without the exec's `env`; put
    no secrets in it;
  - a **directory** that fleetreeve made and that holds files fleetreeve
    did not put there - data, as a rule - is kept with them and no
    longer tracked. It used to fail at every run. Whether the data may
    go is yours to say;
  - systemd reads its units again after one was removed.

  `plan` shows all of it before it happens. See
  [docs/state-and-rollback.md](docs/state-and-rollback.md). Resources of
  a module's script type are still only forgotten.

## 0.3.1

- **Fixed: a renamed host forgot what it managed.** A host keeps a record
  of the resources it manages, and the earlier versions of what it
  changed, per host name. `fleetreeve rename-host` did not carry it over,
  so whatever the rename took out of the host's catalog was left behind
  instead of removed. On a host that collects what others export, the
  files exported under the old name stayed next to the new ones - a
  Grafana given two default data sources that way does not start. The
  rename now moves the record to the new name first.
  **If you renamed a host with 0.3.0:** look on it for files that carry
  the old name, in the directories exported resources go to, and remove
  them.

## 0.3.0

- **Changed: hosts are called by their full name.** A host is known by
  the machine's name with its domain - `web1.example.com` - everywhere:
  in the inventory, in its token and certificate, in its reports and in
  what other hosts collect from it. An inventory that names a host by a
  short name (`web1`) or by an address is refused by every command, with
  the names it objects to; the server registers no such host. `localhost`
  stays, for the machine a command is run on, and groups are named as
  before. See [docs/inventory.md](docs/inventory.md).
- **New: `fleetreeve rename-host <name> <full name>`** gives an existing
  host its full name: in the inventory (as a host and in every group,
  leaving comments and layout alone), in `data/hosts/`, on the host -
  which is enrolled anew, with a new token and certificate - and at the
  server. `-plan` says what it would do. Other places that say the old
  name, such as a condition in a manifest, are listed for you to change.
- **Upgrading a server that has hosts with short names:**
  `sudo fleetreeve upgrade` installs this version, leaves the server
  running the one it had, and names those hosts. Rename each with
  `sudo fleetreeve rename-host` - it works against the older server -
  and run `sudo fleetreeve upgrade` again to finish. A host's history
  stays in the log under its old name; its status starts anew.
- A node that is not given `-host` reports under the machine's full name
  (`hostname -f`) instead of its short one. Hosts that were enrolled have
  their name written down and are not affected. `fleetreeve pull`,
  `install` and `token` refuse a short name.
- `fleetreeve setup` names the machine itself by its full name when it
  makes it the first host.
- A host that is withdrawn from the server (`fleetreeve unenroll`) and is
  not in its inventory takes its last reports and what waited for it
  along, so that it no longer stays in `fleetreeve status`.
- `fleetreeve install` takes `-new-cert`, as `enroll` does.

## 0.2.1

- `fleetreeve vault secrets`, and the other `fleetreeve vault` commands,
  no longer need `-vault-ca` for a Vault that fleetreeve runs on the same
  machine: its certificate is recognised by itself. In 0.2.0 the step
  for an existing Vault failed there with a certificate error unless
  `-vault-ca /etc/fleetreeve/server-vault/ca.pem` was added. Only root's
  own copy of the certificate is trusted this way; for a Vault elsewhere
  with a certificate of its own authority, `-vault-ca <file>` stays.
- A Vault whose certificate cannot be verified is reported as that, with
  `-vault-ca` as the way out. `fleetreeve vault secrets` blamed the
  token for it; it now does so only when Vault answered and refused.

## 0.2.0

- **New: secrets, kept in Vault.** A manifest, a variable or data asks
  for a password, token or key by name - `{{ secret "mail/app-password" }}` -
  and the server reads it from Vault while it compiles the catalog of a
  host that uses it. Hosts never talk to Vault. A file that holds a
  secret is treated as `sensitive` by itself. See
  [docs/secrets.md](docs/secrets.md).
- **An interface for them:** *Secrets* in the console, for admins, and
  `fleetreeve secret list|set|rm`. Both name, set and remove; neither can
  show a value, because the server has no request that returns one.
  Setting and removing are logged with who did it.
- A new API token, `secrets` (`fleetreeve token -api secrets`), which may
  do that and nothing else; the console uses it.
- `fleetreeve setup` with Vault prepares all of this. **A Vault that an
  earlier version set up needs one step, once:**
  `sudo fleetreeve vault secrets -vault-addr <url>`, with a token that may
  administer Vault. Until then everything works as before, and the
  console says what is missing.
- `fleetreeve validate` and `graph` put a stand-in where a secret would
  go, so manifests can be checked where Vault is not.
- A run's reports have `(secret)` where a secret's value would have
  shown - in the error of a failed command, for one. A secret in a
  resource's title is refused when compiling. A host is sent only the
  secrets its own resources hold.
- **Security: what a host reports about itself could be evaluated as a
  template by the server.** Variables were rendered until they stopped
  changing, so a variable that used a fact - `"Welcome to
  {{ .facts.hostname }}"` - was rendered once more with the fact's text
  in it; the same went for parameters given to an include. A host that
  sent `{{ env "NAME" }}` as a fact could so read an environment variable
  of the server (or of the controller compiling for it), and with secrets
  it could have asked for any of them. Affected: every earlier version,
  for manifests that put a fact in a variable or an include parameter.
  Variables are now rendered from what was written, never from what a
  rendering produced, so a fact, a secret or a parameter is text whatever
  it holds. Nothing changes for manifests - except that a literal `{{`
  can now be carried in a variable.

## 0.1.9

- The console shows **which fleetreeve each host runs**: a column
  "Version" in the list of hosts, which can be sorted and searched, and a
  line in a host's panel. A host behind the server is marked "older". The
  version is what the host's own last run reported; a host that only a
  controller has run against shows none. `GET /v1/hosts` has it as
  `version`.

## 0.1.8

- `fleetreeve setup` now says of the password it makes for the first
  administrator that it has to be replaced at the first sign-in, as has
  been the case since 0.1.7; it still read as if that were optional.

## 0.1.7

- **A console password that was given has to be replaced at the first
  sign-in.** An account made with a generated password - by
  `fleetreeve user add`, by `fleetreeve setup`, in the console, or by a
  reset - can do nothing in the console until its owner has chosen a
  password of their own; the console's server refuses everything else,
  not only its page. `fleetreeve user add -must-change` asks the same of
  a password you pipe in. Accounts that exist are not affected.

## 0.1.6

- **New: exported resources.** A resource with `export:` is not applied on
  the host that declares it but offered to the others, and `collect:`
  takes in what was offered - every web server a line in the load
  balancer's configuration, every host a target for the monitoring
  server, without a list kept by hand. Filter by tag and by the
  exporting host (`where:`); a host that leaves the inventory takes its
  exports with it. A server keeps them next to its reports with nothing
  to set up, `plan` and `apply` on the server's machine see the same,
  and `validate` checks collected resources before any host has run.
  An exported resource is worked out without the host's facts unless it
  says `with_facts: true`: what a host reports about itself does not get
  into what other hosts apply by default. See
  [Exported resources](docs/exported-resources.md).

## 0.1.5

- **Fixed: a server with Vault did not come back after its machine had
  been off for more than a day.** The server's Vault token lived 24 hours
  without being renewed; after a longer stop Vault refused it and the
  server would not start ("the Vault token is not accepted"), so no host
  could check in. Now:
  - tokens made by `fleetreeve setup` and `fleetreeve vault setup` live 30
    days without renewal;
  - where Vault was deployed by fleetreeve, the token is checked each time
    Vault starts and replaced when it is gone, before the server starts.
    This uses the root token kept on the machine; without it the log
    says what to run.

  The token file sits in a directory that belongs to the server's own
  user. Root now writes it, and the copy of Vault's CA beside it, without
  following a symbolic link placed there, in `setup` as well.

  A server set up with an earlier version still has a 24-hour token. It
  gets a 30-day one the first time the old one has to be replaced. To
  have it at once, make a new token with `fleetreeve vault setup` and
  restart the server; [certificates](docs/certificates.md) has the
  command.

## 0.1.4

- **Conditions can be written the way they are read.**
  `when: docker_repo and facts.os.family == "redhat"` instead of
  `when: and .docker_repo (eq .facts.os.family "redhat")`, and
  `when: host.groups has "web"` instead of
  `when: contains "web" .host.groups`. There are `==`, `!=`, `<`, `<=`,
  `>`, `>=`, `has`, `in`, `not in`, `not`, `and`, `or`, brackets, and
  functions written `f(a, b)`; see
  [Manifests](docs/manifests.md). Conditions written the old way keep
  working and mean the same, so nothing has to be changed. Mistakes such
  as `=` for `==` or `&&` for `and` are explained, and so is comparing a
  number with a text or naming a variable that does not exist. The new
  section [Conditions](docs/manifests.md#conditions) has everything,
  with the older form next to the new one.

## 0.1.3

- **Hosts that have fleetreeve as a package now follow their server's
  version by themselves**, as hosts with the server's own build already
  did. A server keeps the client packages of its version
  (`/usr/share/fleetreeve/packages`, filled by `fleetreeve upgrade`) and
  offers them; at its next run a host with an older package fetches the
  new one, verifies its checksum and installs it, which restarts its
  service on the new version. Hosts never go back to an older version
  this way, and `FLEETREEVE_AUTO_UPDATE=no` in a host's
  `/etc/fleetreeve/pull.conf` keeps that host where it is. Hosts on 0.1.2
  or older need one last upgrade by hand or with
  `sudo fleetreeve upgrade -with-hosts`. A server upgraded from 0.1.2
  needs `sudo fleetreeve upgrade` run once more afterwards: only this
  version knows to keep the packages for hosts.

## 0.1.2

- **New: `sudo fleetreeve upgrade`** brings a machine to the newest
  release in one step: it fetches the release from GitHub, verifies the
  checksums, installs it the way fleetreeve was installed there (RPM,
  Debian package or the plain binary), and on a server makes the container
  image anew and restarts the server and the console on the new version.
  `-with-hosts` upgrades the hosts' packages too, `-from <dir>` works
  without access to the internet, `-plan` shows what would happen. See
  [Upgrading](docs/server-setup.md#upgrading). It takes its options from
  the command line only, never from `.fleetreeve.yaml`. Getting to this version
  from 0.1.1 is still done by hand, once: install the package and run
  `sudo fleetreeve setup -yes`.
- **New: `fleetreeve unenroll <host>`** takes a host out of pull mode. It
  is `fleetreeve enroll <host> -remove` under a name that can be found;
  that form keeps working.
- **Fixed: a host moved from one server to another could not reach its new
  server.** It kept the certificate of the old one, which the new server
  turned away before the host could ask for another ("remote error: tls:
  unknown certificate authority" in the host's log); it went on enforcing
  its last configuration and stopped reporting. `fleetreeve enroll` now
  notices such a certificate and replaces it, as `-new-cert` does. For a
  host that is stuck this way, enrol it again with this version.
- **The example module `fleetreeve.nginx` creates web roots owned by root**
  instead of by the nginx user (module version 0.2.0), so that a
  compromised nginx process cannot rewrite the content it serves. Projects
  that copied the module from `examples/` get the change when they copy it
  again; the owner of existing web roots then changes to root on the next
  run.

## 0.1.1

- **Fixed: a crash when catalogs for several hosts were compiled at the
  same moment** ("fatal error: concurrent map writes"). It could end a
  `plan` or `apply` over several hosts, and the server when hosts pulled
  together, in projects that use modules with script types. It was rare
  and a second run succeeded; nothing was left half-applied.
- `fleetreeve setup` run again keeps what the console may do (look only,
  apply and roll back, shell commands) as the default answer.
- The tests now also run under Go's race detector.

## 0.1.0

The first public release.

- **Resources and catalogs.** Manifests in YAML: `file`, `package`,
  `service`, `user`, `group`, `exec` and `line`; a dependency graph
  with `require`, `before`, `notify` and `subscribe`; variables, templates,
  conditions and loops; a catalog compiled and validated per host before
  anything is touched.
- **Agentless runs over SSH.** `plan` with real diffs and drift detection,
  `apply`, `validate`, `graph`, `lookup`, `facts`, ad-hoc `run`; hosts in
  parallel.
- **State, pruning and rollback.** What left the manifest is removed from
  the host; changes can be rolled back, per resource or per run.
- **Data layer.** Values per host, group and operating system, kept out of
  manifests.
- **Modules.** Roles and resource types - composite or script - in
  versioned, lockable modules.
- **Purging.** Directories that hold only what is managed.
- **Pull mode.** A server that compiles catalogs for hosts that fetch
  their own; enrolment with join tokens; reports, history, queued runs and
  rollbacks; self-updating clients.
- **Web console.** Fleet overview, per-host detail, a scrollable log,
  accounts with roles, apply, dry run and rollback from the browser.
- **Server API**, described in OpenAPI. Host variables and the text of queued
  shell commands are shown to the admin token only.
- **`fleetreeve setup`.** A complete server from a few questions, as systemd
  services or podman containers, with its own user and SSH key.
- **HashiCorp Vault as certificate authority.** Host certificates with
  automatic renewal; `fleetreeve vault` to prepare, check, deploy and unseal
  Vault; certificates from Vault for the web console and Vault's own
  interface.
- **Packages and images.** RPM and `.deb` packages, container images for
  the server and the console, static binaries for Linux and macOS.
