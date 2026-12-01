# fleetreeve.firewalld

Installs and runs firewalld, and adds a resource type for open ports.

```yaml
include:
  - module: fleetreeve.firewalld          # firewalld itself, plus every port in `open_ports`

resources:
  - fleetreeve.firewalld.port: 8443/tcp   # or declare ports where they belong
    require: service[firewalld]
```

| | |
| --- | --- |
| role `main` | package and service; opens each port in the variable `open_ports` (a list of numbers, TCP) |
| type `fleetreeve.firewalld.port` | one port, titled `<port>/<protocol>`; parameters `ensure` (`open`, `closed`), `zone`, `source` and `optional` |

The type is a shell script (`types/port.sh`) that asks `firewall-cmd` for
the port's state, permanent and running, and changes both - so a newly
declared port works at once and survives a reload, and no reload handler
is needed.

## A port for some addresses only

```yaml
resources:
  - fleetreeve.firewalld.port: 9100/tcp
    source: 192.0.2.10                    # or a network, or several: "192.0.2.10, 2001:db8::/32"
```

With `source` the port is not opened to everyone: each address or network
named gets a rule of its own that lets it in (a rich rule, in firewalld's
words). Those rules are the resource's to keep. Take an address off the
list and it is shut out again; change the address and the old one goes.
`ensure: closed` removes them all. "These addresses" means these only:
if the port was open to everyone, it is closed. Rules of any other kind
are left alone, and so is a firewalld *service* that covers the port
(`ssh` for 22): this type knows ports, not services.

## Where firewalld may or may not run

```yaml
  - fleetreeve.firewalld.port: 9100/tcp
    source: "{{ .prometheus_server_address }}"
    optional: true
```

With `optional: true` the resource does nothing on a host where firewalld
is not running, where it would otherwise fail. That is for a rule every
host should have if it uses firewalld, in a project where not every host
does. It needs only this module's type, not its role: firewalld is not
installed for it.

## Things to know

- **Taking it off a host again.** A `fleetreeve.firewalld.port` that
  leaves the configuration is closed again, and the rules for its
  addresses are removed - on a host where fleetreeve opened it. A port
  that was open already is left. It takes fleetreeve 0.5.0.
- A resource of this type that is taken out of the manifest leaves the
  port as it is. Set `ensure: closed` first, apply, and remove it then.
- One resource per port and protocol: the title is the port. Name all the
  addresses a port is for in the one resource.
