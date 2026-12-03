# Exported resources

> Modules that belong together - Prometheus and the hosts it reads,
> Grafana and its data sources - find each other by themselves, through
> [connections](connections.md). This page is about the mechanism under
> that, for your own manifests.

Sometimes what one host needs depends on which other hosts there are. A
load balancer needs a line for every web server. A monitoring server
needs to know every host. A backup server needs to let every client in.
You could keep those lists by hand, in data. Exported resources let the
hosts keep them for you: each host says what it has to say, and the hosts
that care take it in.

```yaml
# site.yaml
resources:
  # On every web server: "I am a backend". Not applied there - offered.
  - line: "backend {{ .host.name }}"
    path: /etc/haproxy/backends.list
    line: "server {{ .host.name }} {{ .host.address }}:8080 check"
    export: backends
    when: host.groups has "web"

  # On the load balancer: every backend that was offered.
  - collect: line
    tag: backends
    notify: service[haproxy]
    when: host.groups has "lb"
```

Add a web server to the inventory, and at its first run it exports its
line; at the load balancer's next run after that the line is in
`backends.list` and haproxy is reloaded. Nobody edited a list.

## Exporting

Any resource can be exported, by giving it `export:`.

| | |
| --- | --- |
| `export: backends` | exported with the tag `backends`. A tag is one word of your choosing; it is what collectors ask for |
| `export: true` | exported without a tag |

An exported resource is **worked out on the host that declares it**, with
that host's variables and what the inventory says about it, and then set
aside instead of applied. What travels is the finished resource: a
`template:` or `source:` has been read and has become content.

**It does not see the host's facts**, unless it has `with_facts: true`.
Facts are what a host reports about itself, and whoever controls a host
controls what it reports. In the host's own catalog that harms nobody
else; in an exported resource it would put words of that host's choosing
into what other hosts apply as root. So `{{ .facts.… }}` in an exported
resource is an error that says so, and what you build exports from is
what the host does not get to choose: `host.name`, `host.address`, its
groups, your data.

```yaml
  - line: "known host {{ .host.name }}"
    path: /etc/ssh/ssh_known_hosts
    line: "{{ .host.name }} {{ .facts.custom.ssh_host_key }}"
    export: hostkeys
    with_facts: true      # a host's key can only come from the host
```

Use `with_facts: true` where the fact is the point, as here, and where a
made-up value could do no more than break the entry it is in.

- `when` and `each` work as on any resource, and decide what a host
  exports. They do see facts: `when: facts.os.family == "debian"` on an
  exported resource is fine, since it decides whether the host exports,
  not what.
- `require`, `before`, `notify`, `subscribe` and `rollback` are refused on
  an exported resource: it is not applied there, so there is nothing for
  them to refer to. They go on the `collect`.
- **Give exported resources a title that differs per host**: put
  `{{ .host.name }}` in it. Two hosts exporting a resource with the same
  type and title cannot both be collected by one host, and that host's
  compilation fails saying so.
- A use of a module's composite type can be exported too. It travels as
  its parameters and becomes its resources on the host that collects it,
  which therefore needs the module as well - as it does, in one project.

## Collecting

`collect:` names a resource type, or a list of them, and takes in what was
exported of it.

```yaml
  - collect: [line, file]
    tag: backends                               # only what was exported with this tag
    where: exporter.groups has "web"            # only from these hosts
    require: package[haproxy]
    notify: service[haproxy]
```

| | |
| --- | --- |
| `tag` | only resources exported with this tag. Without it: every exported resource of the type, tagged or not |
| `where` | a [condition](manifests.md#conditions) about the host a resource comes from: `exporter.name`, `exporter.groups`, `exporter.address`, next to everything a condition can see of the collecting host |
| `require`, `before`, `notify`, `subscribe`, `rollback` | apply to every resource taken in |
| `when` | whether this host collects at all |

- Collected resources are in the catalog like any other: a plan shows
  them, and they are applied, reported and tracked. Each knows the host
  and the line of the manifest it came from, which is what an error
  about one names.
- **A host collects its own exports too**, unless told otherwise:
  `where: exporter.name != host.name`.
- A collected resource and one declared on the collecting host itself
  with the same type and title is a duplicate, and an error.

## When it takes effect

What a host exports is known **from the moment its catalog is compiled**,
which is at its run. So:

- a new export reaches the hosts that collect it at their next run after
  the exporter's;
- a host that has never run has exported nothing yet;
- a change in what a host exports follows the same way.

The server does not leave that to the clock: when what a host exports
changes, it asks the hosts whose `collect` fits to run now. So a new
backend is in the load balancer a minute or two after the web server's
own run. (A server started without `-actions` cannot ask; there it is the
collecting host's next run.)

## Seeing what is exported

Exported resources happen between hosts, so no single host's report
shows the whole of it. Two places do.

**In the console**, the page *Connections* lists, under *From your own
manifests*, every tag with the hosts that collect it and the hosts that
export for it:

- on top, a moving picture with a lane per tag: the hosts that export on
  the left, the server that keeps it in the middle, the hosts that
  collect on the right. A moving line has been taken in, a dotted yellow
  one waits for that host's next run, a dotted grey one ends at "No
  host". A tag in the picture opens its part of the list, a host opens
  that host. More than four hosts on a side are drawn as one;
- per collecting host: whether it is up to date, how many resources it
  took in, when it last ran, and what its `collect` asks for;
- per exported resource: the host it comes from and the hosts that took
  it in, or that no host has yet;
- per tag, what needs your eye: *No host collects this* (it is applied
  nowhere), *Nothing is exported yet*, or how many hosts are catching
  up. For such a host, *Apply now* does it at once.

On a host's own page, under *Resources*, a resource that was taken in
from another host says which host exported it.

**On the command line:**

```
$ fleetreeve exports -secret-file /etc/fleetreeve/server.secret
backends
  exported by
    web1.example.com  line[backend web1.example.com]  taken in by lb1.example.com
    web2.example.com  line[backend web2.example.com]  not taken in yet
  collected by
    lb1.example.com  1 taken in, changes arrive at its next run (last run 19 min ago)  line, site.yaml:11
```

`fleetreeve exports backends` shows one tag. On the server's machine it
reads the server's directory; from anywhere else, give
`-server <url> -secret-file <file>` (or a read token in
`$FLEETREEVE_API_TOKEN`), as for `fleetreeve status`. The same is in the
API as `GET /v1/exports`.

Both show names and where things are declared, never what a resource
holds. What a host collected is known from its first run on 0.8.0 or
later; until then its `collect` is not listed.

## When a host goes away

A host that is taken out of the inventory **takes its exports with it at
once**: the next compilation of any other host no longer sees them. No
cleaning up, and no dead backends left in a list because someone forgot.
The same goes for a resource a host stops exporting, from that host's
next run.

What then happens on the collecting hosts is what happens to any
resource that leaves a catalog (see
[State and rollback](state-and-rollback.md)): what fleetreeve created
there is removed, and what it only changed is left as it is and no longer
tracked. In practice:

- a collected **file** that fleetreeve created is removed;
- a collected **line** stays in its file.

So for a list that must also shrink, export **one file per host** into a
directory, rather than lines into one file:

```yaml
  - file: "/etc/prometheus/targets.d/{{ .host.name }}.yaml"
    content: "- targets: ['{{ .host.address }}:9100']\n"
    export: prometheus
```

## Where they are kept

Exported resources are kept between runs in a directory, one file per
host.

- **A server** keeps them next to its reports
  (`/var/lib/fleetreeve-server/exports` after `fleetreeve setup`), by
  itself; `serve -exports <dir>` names another place.
- **`fleetreeve plan` and `apply`** on the server's machine use the
  server's directory, found next to the secret they are pointed at, so
  that a plan shows what the server would serve. Elsewhere, give
  `-exports <dir>` (or `exports:` in `.fleetreeve.yaml`). `apply` records
  what a host exports; `plan` does not - a dry run tells nobody.
- **`fleetreeve validate`** needs no directory: it compiles every host,
  takes what they export, and compiles them again with it, so a mistake
  in a collected resource shows before any host has run.

A manifest that exports or collects where there is nowhere to keep
exported resources is an error, not a silent no-op.

The directory is readable by its owner only: an exported resource may
hold what a catalog holds, a password in a file's content for instance.

## Things to know

- **Whatever a host exports is applied, as root, on the hosts that
  collect it.** That is the point, and it is why exports are only ever
  made by your manifests, compiled on the server: a host cannot hand in
  a resource of its own making, and by default nothing it reports about
  itself gets into one either (see above).
- That default has an edge you should know: a *variable* whose value
  you took from a fact - in your data, or with `each` over a fact - is a
  variable like any other by the time an exported resource uses it.
  Keep facts out of what exports are built from, or treat what comes of
  it as you would `with_facts: true`.
- A `collect` only takes in the types it names. Collecting `exec`, or a
  type that runs commands, means running what other hosts' catalogs
  said to run; name such types only where every exporting host is one
  you would let do that.
- Collecting is by type and tag, not by content: be as specific with tags
  as you would be with names.
- Exported resources are not a message bus. For a value one host should
  simply know about another - an address, a port - the
  [inventory](inventory.md) and `inventory.hosts` in a template are
  simpler.

## Coming from Puppet

| Puppet | fleetreeve |
| --- | --- |
| `@@file { ... }` | the resource, with `export: true` |
| `tag => 'backends'` on it | `export: backends` |
| `File <<| tag == 'backends' |>>` | `collect: file` with `tag: backends` |
| a query on other attributes | `where:`, about the exporting host |
| PuppetDB | a directory of files on the server |
| a decommissioned node's exports linger until `puppet node deactivate` | gone when the host leaves the inventory |
