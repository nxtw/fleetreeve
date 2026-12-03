# Connections

Some modules only make sense together. Prometheus has to know which
hosts to read; Grafana has to know where Prometheus is; Prometheus has to
know its Alertmanager. A **connection** is one module's hosts offering
that to another module's hosts, and it needs nothing from you:

- a module says in its `module.yaml` what it can connect to;
- **when both modules are in use, the connection is there.** Give a host
  `fleetreeve.node_exporter` and the hosts with `fleetreeve.prometheus`
  start reading it. No tag to choose, no variable to set on either side;
- you can turn a connection off, for all hosts or for some.

## Seeing and changing them

**In the console**, the page *Connections* shows every connection the
installed modules can make, in the module's own words - "Prometheus reads
this host's metrics" - with the hosts on both sides and how it stands:
working, catching up, off, or waiting for a host with the other module.
On top, a moving picture shows what goes from which hosts, through the
server, to which hosts.

An admin (on a console that may change the inventory) can:

- **Turn off for all hosts** / **Turn on**: the whole connection;
- **Leave out** / **Include again**: one host.

Each asks once, in words, what will stop or start. The hosts it is about
are asked to run at once, and the server then asks the hosts on the other
side to run too, so a change is there within a minute or two.

**In a terminal**, `fleetreeve exports` lists the same
([Exported resources](exported-resources.md#seeing-what-is-exported)).

## Turning one off in the project's files

What the console writes is one variable, `connections_off`: a list of
connections, each named `<module>/<connection>`.

```yaml
# inventory.yaml
vars:
  connections_off: [fleetreeve.prometheus/datasource]   # for every host

hosts:
  lab1.example.com:
    vars:
      connections_off: [fleetreeve.node_exporter/metrics]   # for this host
```

It can also be in a group's variables, or in your data files. The levels
add up: what is off for all hosts stays off for a host that lists
something else.

For a host that a connection is off for, the resources behind it are
neither offered nor applied; what the other side got from that host is
removed there at its next run, as with anything that leaves a catalog.

## When it takes effect

A host offers what its modules connect at its run. From then on the
server knows it, and **asks the hosts that take it in to run now**
instead of leaving it to their next turn. The same when a host stops
offering something. (A server that was started without `-actions` cannot
ask; there it is the next run.)

## In a module

```yaml
# modules/acme.agent/module.yaml
connections:
  metrics:
    to: acme.server
    description: The server reads this host's metrics
```

```yaml
# modules/acme.agent/roles/main.yaml - offered, not applied here
  - file: "/etc/server/targets.d/{{ .host.name }}.yaml"
    content: "- {{ .host.address }}:9100\n"
    connect: metrics

# modules/acme.server/roles/main.yaml - takes in what is connected to it
  - collect: file
    connected: true
    notify: service[server]
```

- `description` is what people read in the console: one line that says
  what the connection does, from their side. It is required.
- `connect: <name>` on a resource makes it an
  [exported resource](exported-resources.md) for the hosts of the module
  named by `to`. Everything said there about exported resources holds:
  it is worked out on the offering host, without its facts unless it
  says `with_facts: true`, and its title must differ per host.
- `collect: <types>` with `connected: true` takes in whatever other
  modules connect to this module. `where`, `require`, `notify` and the
  rest work as on any collect.
- A connection goes to one module. A module can have several.
- `connect` and `connected` are for modules. In your own manifests, use
  `export:` and `collect:` with a tag; those show on the same page of the
  console, under *From your own manifests*.
