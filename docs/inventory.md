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
