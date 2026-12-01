# Inventory

```yaml
vars: {admin_email: ops@example.com}
defaults: {user: deploy, become: true}        # connection settings for all hosts
groups:
  web: {hosts: [web1.example.com, web2.example.com], vars: {http_port: 8080}}
hosts:
  web1.example.com: {address: 10.0.0.11}
  web2.example.com: {address: 10.0.0.12, port: 2222, vars: {http_port: 9090}}
```

Host settings: `address`, `user`, `port`, `identity`, `become` (sudo),
`connection` (`ssh` or `local`), `ssh_args`, `host_key_check`, `vars`. Your
`~/.ssh/config`, agent and jump hosts apply, because fleetreeve uses the system
`ssh`. Without `-i`, fleetreeve manages the machine it runs on.

**Names.** A host is called by its full name: the machine's name with its
domain, `web1.example.com`. That names one machine wherever the name is
read - in the inventory, in its certificate, in what it reports and in
what other hosts collect from it - and it is the name the host knows
itself by. An inventory with a short name (`web1`) or an address as a
name is refused by every command, with the names it objects to; an
address goes in the host's `address`. The one exception is `localhost`,
for the machine a command is run on. Groups are not hosts and are named
as you like.

A host that is known by a short name is given its full one with

```sh
sudo fleetreeve rename-host web1 web1.example.com      # -plan: what it would do
```

run where the inventory is. It changes the name in the inventory (as a
host and in every group, leaving comments and layout alone) and renames
`data/hosts/web1.yaml`. With a server set (`server` and `secret-file`),
it then enrols the host under the new name - the name is part of the
host's token and certificate, so it gets new ones - and has the server
forget the old name. The host keeps what it knows - which resources
it manages, and the earlier versions of what it changed - so that
anything the rename takes out of its catalog, such as a file another
host exported under the old name, is removed and not left behind. Other places that say the old name, such as a
condition `host.name == "web1"` in a manifest, are listed for you to
change: only you know which of them mean the host. When the host cannot
be reached the command says how to finish later; running it again is
safe.

**Host keys.** SSH refuses a host whose key it does not know, or whose key
changed - which is every freshly built or rebuilt machine. To connect
anyway, without verifying the key:

```sh
fleetreeve enroll web3.example.com -no-host-key-check          # this once
```

```yaml
defaults:
  host_key_check: false                       # always, for every host
hosts:
  scratch1.example.com: {host_key_check: false}   # or for one host
```

`no-host-key-check: true` in `.fleetreeve.yaml` does the same for every command
or, in a section, for one (`enroll: {no-host-key-check: true}`). Not
verifying means: whatever key the host presents now is taken for its key
and remembered, replacing any other it was known by. So with the option on
`enroll` only, a host is trusted when it is enrolled and recognised by
that key from then on - `plan` and `apply` still refuse an impostor.
With the option everywhere, nothing is ever refused. Either way the moment
of not verifying gives up what host keys are for: whoever answers for
that address then - a wrong machine, or someone in between - receives
your configuration and, with it, any secrets in it. Use it on networks you
trust, for machines that come and go; the node's own link to the server
stays verified regardless.

## Modules by group

A group or a host can name the [modules](modules.md) its hosts get,
besides what the manifest includes:

```yaml
groups:
  web:
    hosts: [web1.example.com, web2.example.com]
    modules: [acme.nginx, acme.nginx/tls]     # the module's main role, and its role tls
    vars: {nginx_worker_connections: 2048}    # settings for them
hosts:
  web2.example.com:
    modules: [acme.node_exporter]
```

It is the same as `- module: acme.nginx` under `include` in the
manifest, with `when: host.groups has "web"`: the module's variables
come from the same places, a role is included once however often it is
asked for, and a host that leaves the group loses what the module gave
it. Write it in the manifest when the order of includes matters, or
when it takes more of a condition than a group. The modules have to be
installed in the project (`fleetreeve module add`).

## In the console

Admins can change the inventory in the [web console](console.md):
groups and their hosts, the modules and variables of groups and hosts,
the hosts and their addresses. It is off until you turn it on, on the
server:

```sh
sudo fleetreeve setup -console-inventory      # or answer yes to its question
```

That gives the server's own user the right to write `inventory.yaml` -
that one file; the rest of your configuration stays root's - and gives
the console its token for it.

Things to know:

- **It is a power.** Who may change the inventory decides what runs
  on your hosts: a module, or a variable a manifest uses, is
  configuration applied as root. It is for the console's admin role
  only, and only where you turned it on.
- **The file stays the one place.** A change from the console is made
  in `inventory.yaml` itself, and only where it changes something: the
  rest is left as you wrote it, comments included. You can go on
  editing the file by hand. A change made against a file that has
  changed in the meantime is refused, and asked for again.
- **Nothing is saved unseen.** Before a change is saved, the server
  works out what it means for every host, with what each host last
  said about itself: the resources it gets, the ones that leave it,
  the ones that change. What leaves a host is removed from it at its
  next run, so that list is the one to read. A change that would leave
  a host with a configuration that cannot be worked out - a module
  that is not installed, say - is not saved.
- **It is logged.** Who changed what is in the console's log and the
  server's; the file as it was before each of the last twenty changes
  is kept on the server, in `inventory-before` in its data directory
  (`/var/lib/fleetreeve-server`).
- **What a host has already** is listed with it: every module its
  configuration includes as things are saved, and what gives it - a
  line of the manifest, a group or the host in the inventory, or
  another module that builds on it. Modules the manifest gives are
  changed in the manifest, not here.
- **Hosts follow at their next run**, as with a change by hand.
- **A variable's value** is typed as text, or as JSON for anything
  else: `8080`, `true`, `["a", "b"]`. The data files (`data/`) are not
  part of this; neither are secrets, which have a page of their own.
- **Adding a host** in the console lets it in at the server; setting
  the machine up is still `fleetreeve enroll`. Taking a host out stops
  its configuration and leaves the machine as it is.
- **Saving by rename.** An editor that saves a file by replacing it
  (`sed -i`, some settings of vim) makes a new file that is root's
  again; the console then says it may not write, and
  `sudo fleetreeve setup -yes` puts the right back.
- With your configuration in git, a change from the console is a
  change in the working tree like any other: commit it, or keep the
  console to reading by not turning this on.
