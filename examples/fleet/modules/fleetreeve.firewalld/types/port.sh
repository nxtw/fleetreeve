#!/bin/sh
# fleetreeve.firewalld.port: the title is <port>/<protocol>, e.g. 8080/tcp.
#
# Called as `port.sh check` and `port.sh apply`. check prints one line per
# difference and nothing when the port is as declared; it changes nothing.
#
# Without `source` the port itself is opened or closed. With it, the port
# is opened for those addresses only, by one rich rule each; the rules of
# that kind for this port are then this resource's to keep: an address
# that is no longer named loses its rule, and the port itself is closed
# if it was open to everyone - "these addresses" means these only.
set -eu
port=$FLEETREEVE_TITLE
want=${FLEETREEVE_PARAM_ENSURE:-open}
zone=${FLEETREEVE_PARAM_ZONE:+--zone=$FLEETREEVE_PARAM_ZONE}
optional=${FLEETREEVE_PARAM_OPTIONAL:-false}
sources=$(printf '%s\n' "${FLEETREEVE_PARAM_SOURCE:-}" | tr ', ' '\n\n' | sed '/^$/d' | sort -u)

case $want in open|closed) ;; *) echo "ensure must be open or closed, not $want" >&2; exit 2 ;; esac
case $port in */tcp|*/udp|*/sctp|*/dccp) ;; *) echo "the title must be <port>/<protocol>, like 8080/tcp; got $port" >&2; exit 2 ;; esac
number=${port%/*}
protocol=${port#*/}
case $number in ''|*[!0-9-]*) echo "the title must be <port>/<protocol>, like 8080/tcp; got $port" >&2; exit 2 ;; esac
for s in $sources; do
    case $s in *[!0-9A-Fa-f:./]*|[!0-9A-Fa-f:]*) echo "source must be an address or a network, like 192.0.2.10 or 192.0.2.0/24; got $s" >&2; exit 2 ;; esac
done
case ${1:-} in check|apply) ;; *) echo "unknown operation: ${1:-}" >&2; exit 2 ;; esac

# A host that does not use firewalld has nothing to open or close.
if [ "$optional" = true ] && ! firewall-cmd --state >/dev/null 2>&1; then
    exit 0
fi

# Is the port open to everyone? $1 is --permanent or empty (the running
# firewall). Before firewalld is installed or started the answer is
# "closed".
is_open() { firewall-cmd $1 $zone --query-port="$port" >/dev/null 2>&1; }
state() { if is_open "$1"; then echo open; else echo closed; fi; }

if [ -z "$sources" ]; then
    case $1 in
    check)
        [ "$(state --permanent)" = "$want" ] || echo "permanent: $(state --permanent) -> $want"
        [ "$(state '')" = "$want" ] || echo "running: $(state '') -> $want"
        ;;
    apply)
        verb=--add-port
        [ "$want" = open ] || verb=--remove-port
        [ "$(state --permanent)" = "$want" ] || firewall-cmd --permanent $zone $verb="$port" >/dev/null
        [ "$(state '')" = "$want" ] || firewall-cmd $zone $verb="$port" >/dev/null
        ;;
    esac
    exit 0
fi

# The rule that lets one address in, as firewalld writes it.
rule() {
    family=ipv4
    case $1 in *:*) family=ipv6 ;; esac
    printf 'rule family="%s" source address="%s" port port="%s" protocol="%s" accept' "$family" "$1" "$number" "$protocol"
}
# The addresses that have such a rule now. $1 is --permanent or empty.
have() {
    firewall-cmd $1 $zone --list-rich-rules 2>/dev/null |
        sed -n 's/^rule family="ipv[46]" source address="\([^"]*\)" port port="'"$number"'" protocol="'"$protocol"'" accept$/\1/p' | sort -u
}
wanted=$sources
[ "$want" = open ] || wanted=

for scope in --permanent ''; do
    label=running
    [ -z "$scope" ] || label=permanent
    now=$(have "$scope")
    # Let in first, shut out after: an address that only changes how it
    # is written is never without its rule.
    for s in $wanted; do
        printf '%s\n' "$now" | grep -qxF -- "$s" && continue
        if [ "$1" = check ]; then
            echo "$label, from $s: closed -> open"
        else
            firewall-cmd $scope $zone --add-rich-rule="$(rule "$s")" >/dev/null
        fi
    done
    for s in $now; do
        printf '%s\n' "$wanted" | grep -qxF -- "$s" && continue
        if [ "$1" = check ]; then
            echo "$label, from $s: open -> closed"
        else
            firewall-cmd $scope $zone --remove-rich-rule="$(rule "$s")" >/dev/null
        fi
    done
    # Open to everyone, the port would let in whoever the list leaves out.
    if is_open "$scope"; then
        if [ "$1" = check ]; then
            echo "$label, from everyone: open -> closed"
        else
            firewall-cmd $scope $zone --remove-port="$port" >/dev/null
        fi
    fi
done
