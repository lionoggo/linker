#!/bin/sh
# DIRECT through a VPN's routes (#445), end to end, on Linux.
#
#   sudo unshare -n -m sh scripts/tun-e2e/vpn.sh  # make tun-e2e runs it too
#
# This namespace plays a laptop on a corporate VPN. Two veth links lead
# to two more namespaces:
#
#   wan0 192.168.50.2/24, the default route -> "isp" (192.168.50.1; a web
#        server on 198.51.100.7, routed to it by the default route only)
#   vpn0 10.8.0.2/24, plus a route 10.16.0.0/16 via 10.8.0.1 (what an
#        OpenVPN client pushes) -> "corp" (a web server on 10.16.1.2, a DNS
#        server on 10.16.1.53 answering *.corp.test with 10.16.1.2)
#
# The isp does not forward, so 10.16.1.2 is reachable only through vpn0. A
# DIRECT connection bound to the default interface (wan0) times out, which
# is what #445 reported; one that follows the routes reaches it. Checked in
# system-proxy mode (the proxy port) and in enhanced mode (the TUN, with
# the core in a Linker Helper, as in run.sh), by an IP, by a dns.hosts
# name, by a dns.policy name whose DNS server is behind the VPN, and by a
# name only the system's hosts file has (with a mount namespace of its own,
# -m, the script puts its own file over /etc/hosts; without one those
# checks are skipped).
#
# Environment: LINKER_BIN, TUN_E2E_DIR as for run.sh.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
BIN=${LINKER_BIN:-$ROOT/bin/linker}

die() { echo "vpn-e2e: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ "$(id -u)" = 0 ] || die "needs root (run: sudo unshare -n sh $0)"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
[ -c /dev/net/tun ] || die "/dev/net/tun missing"
for t in curl python3 ip unshare nsenter; do command -v $t > /dev/null || die "$t not found"; done
ifs=$(awk -F: 'NR > 2 { gsub(/ /, "", $1); if ($1 != "lo") printf "%s ", $1 }' /proc/net/dev)
[ -z "$ifs" ] || die "not in a private network namespace (found $ifs); run under unshare -n"

T=${TUN_E2E_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/linker-vpn-e2e.XXXXXX")}
mkdir -p "$T/home" "$T/www"
echo ok > "$T/www/ok"
echo "vpn-e2e: binary $BIN, logs in $T"
LABEL=dev.linker.helper.vpne2e$$
PIDS=
cleanup() {
	rc=$?
	[ -n "${DAEMON:-}" ] && "$BIN" --home "$T/home" --json core stop > /dev/null 2>&1
	# shellcheck disable=SC2086
	[ -n "$PIDS" ] && kill $PIDS 2> /dev/null
	wait 2> /dev/null
	rm -rf "/run/$LABEL.sock" "/var/lib/$LABEL"
	exit $rc
}
trap cleanup EXIT
trap 'exit 130' INT TERM

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1"; fail=$((fail+1)); }

python3 "$HERE/lo_up.py" || die "cannot bring lo up"

# peer NAME: a namespace of its own, kept by a sleeping process.
peer() {
	unshare -n sleep 3600 &
	eval "$1=$!"; PIDS="$PIDS $!"
	sleep 0.2
}
inns() { pid=$1; shift; nsenter -t "$pid" -n "$@"; }
peer ISP
peer CORP
ip link add wan0 type veth peer name isp0 && ip link set isp0 netns "$ISP" || die "veth"
ip link add vpn0 type veth peer name corp0 && ip link set corp0 netns "$CORP" || die "veth"
ip addr add 192.168.50.2/24 dev wan0 && ip link set wan0 up
ip addr add 10.8.0.2/24 dev vpn0 && ip link set vpn0 up
ip route add default via 192.168.50.1 dev wan0
ip route add 10.16.0.0/16 via 10.8.0.1 dev vpn0
inns "$ISP" sh -c 'ip link set lo up; ip addr add 192.168.50.1/24 dev isp0; ip link set isp0 up; ip addr add 198.51.100.7/32 dev lo' || die "isp"
inns "$CORP" sh -c 'ip link set lo up; ip addr add 10.8.0.1/24 dev corp0; ip link set corp0 up; ip addr add 10.16.1.2/32 dev lo; ip addr add 10.16.1.53/32 dev lo' || die "corp"
(cd "$T/www" && exec nsenter -t "$ISP" -n python3 -m http.server 18082 --bind 198.51.100.7 > /dev/null 2>&1) &
PIDS="$PIDS $!"
(cd "$T/www" && exec nsenter -t "$CORP" -n python3 -m http.server 18081 --bind 10.16.1.2 > /dev/null 2>&1) &
PIDS="$PIDS $!"
nsenter -t "$CORP" -n python3 "$HERE/dnssrv.py" 10.16.1.53 53 corp.test 10.16.1.2 > /dev/null 2>&1 &
PIDS="$PIDS $!"
sleep 1

code() { curl -s -m 5 -o /dev/null -w "%{http_code}" "$@"; }
[ "$(code http://10.16.1.2:18081/ok)" = 200 ] && ok "no Linker: the system reaches 10.16.1.2 through vpn0" || die "topology: 10.16.1.2 unreachable without Linker"
[ "$(code --interface wan0 http://10.16.1.2:18081/ok)" != 200 ] && ok "bound to wan0, 10.16.1.2 is unreachable (the #445 failure)" || die "topology: 10.16.1.2 reachable over wan0"

# The system's hosts file, as a VPN user may edit it (#445): only in a
# mount namespace of our own, never the machine's.
HOSTS=
if [ "$(readlink /proc/self/ns/mnt)" != "$(readlink /proc/1/ns/mnt)" ]; then
	printf '127.0.0.1 localhost\n10.16.1.2 hostsfile.corp.test\n' > "$T/hosts"
	mount --bind "$T/hosts" /etc/hosts && HOSTS=1
fi
[ -n "$HOSTS" ] || echo "vpn-e2e: no mount namespace of its own (run under unshare -n -m): hosts-file checks skipped"

"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper.log" 2>&1 &
PIDS="$PIDS $!"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "/run/$LABEL.sock" ] && break; sleep 0.5; done

cat > "$T/home/profile.yaml" <<'YAML'
mode: rule
listen: 127.0.0.1:27991
tun: false
dns:
  direct: [system]
  remote: []
  hosts:
    git.corp.test: 10.16.1.2
  policy:
    - {match: wiki.corp.test, server: 10.16.1.53}
rules:
  - DOMAIN-SUFFIX,corp.test,DIRECT
  - MATCH,DIRECT
YAML
"$BIN" --home "$T/home" daemon run --addr 127.0.0.1:19301 --helper-label "$LABEL" > "$T/daemon.log" 2>&1 &
DAEMON=$!; PIDS="$PIDS $DAEMON"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -f "$T/home/daemon.json" ] && break; sleep 0.5; done
L() { "$BIN" --home "$T/home" --json "$@"; }
P="-x http://127.0.0.1:27991"

checks() {
	mode=$1
	# shellcheck disable=SC2086
	[ "$(code $P http://10.16.1.2:18081/ok)" = 200 ] && ok "$mode: DIRECT to 10.16.1.2 follows the VPN route" || bad "$mode: DIRECT to 10.16.1.2"
	# shellcheck disable=SC2086
	[ "$(code $P http://git.corp.test:18081/ok)" = 200 ] && ok "$mode: a dns.hosts name for 10.16.1.2" || bad "$mode: dns.hosts name"
	# shellcheck disable=SC2086
	[ "$(code $P http://wiki.corp.test:18081/ok)" = 200 ] && ok "$mode: a dns.policy name, its DNS server behind the VPN" || bad "$mode: dns.policy name"
	if [ -n "$HOSTS" ]; then
		# shellcheck disable=SC2086
		[ "$(code $P http://hostsfile.corp.test:18081/ok)" = 200 ] && ok "$mode: a name in the system's hosts file" || bad "$mode: hosts-file name"
	fi
	# shellcheck disable=SC2086
	[ "$(code $P http://198.51.100.7:18082/ok)" = 200 ] && ok "$mode: DIRECT by the default route still works" || bad "$mode: DIRECT by the default route"
}

L core start > /dev/null && ok "core start (system-proxy mode)" || bad "core start"
checks "system proxy"
L tun on | grep -q '"applied": true' && ok "tun on" || { bad "tun on"; L tun on; }
sleep 2
checks "enhanced mode"
[ "$(code http://198.51.100.7:18082/ok)" = 200 ] && ok "enhanced mode: an app's connection captured by the TUN goes out wan0, no loop" || bad "enhanced mode: captured connection"
[ "$(code http://10.16.1.2:18081/ok)" = 200 ] && ok "enhanced mode: an app's connection to 10.16.1.2" || bad "enhanced mode: app to 10.16.1.2"
L tun off > /dev/null
L core stop > /dev/null

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] && [ "$pass" -gt 0 ] || exit 1
