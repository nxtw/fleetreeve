# fleetreeve.nginx

Installs and runs nginx, and adds a resource type for virtual hosts.

```yaml
include:
  - module: fleetreeve.nginx              # nginx itself: package, nginx.conf, service

resources:
  - fleetreeve.nginx.vhost: www           # a site: web root, start page, server block
    server_name: www.example.com
    port: 8080
    root: /usr/share/nginx/html/www
```

| | |
| --- | --- |
| role `main` | package, `/etc/nginx/nginx.conf`, the service, and a check of the whole configuration before every reload. Reads `nginx_user`. |
| type `fleetreeve.nginx.vhost` | one site, titled by its short name. Parameters: `server_name` (required), `root` (required), `port` (default 80). |

A virtual host is written, then nginx checks the whole configuration, and
only then reloads. If the check fails the file is put back (or, if new,
removed) and nginx is not reloaded: one bad site never takes the others
down.

A site's web root belongs to root, and nginx can only read it: put content
there as root (or with fleetreeve), not as the nginx user. If something on
the host has to write into a web root, declare that directory yourself
with the owner it needs.

The type is composite: `types/vhost.yaml` is nothing but three `file`
resources with parameters, so `fleetreeve plan` shows exactly what a site
consists of.

## Things to know

- **Taking it off a host again.** Take the module out of a host's
  configuration (or the host out of the group that gets it) and the next
  run removes what the module put there: services it set going are
  stopped, and the files, packages and accounts that fleetreeve created
  go. What was on the host before fleetreeve managed it is left. It
  takes fleetreeve 0.5.0.
