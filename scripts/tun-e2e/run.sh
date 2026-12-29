#!/bin/sh
# Enhanced mode (TUN), end to end, on Linux.
#
# Runs in a private network namespace that has only lo and Linker's TUN
# interface, so nothing here touches the host's routes or DNS:
#
#   sudo unshare -n sh scripts/tun-e2e/run.sh     # or: make tun-e2e
#
# curl to 203.0.113.5 (TEST-NET-3, routed nowhere) must be captured by the TUN
# interface, sent through the "SS" node (a second core on loopback, started
# through its own Linker Helper, whose direct outbound is pinned to 127.0.0.1)
# and reach the web server on 127.0.0.1:18080. See README.md for the checks.
#
# Environment:
#   LINKER_BIN       linker binary (default: <repo>/bin/linker from `make build`)
#   TUN_E2E_DIR      work and log directory (default: a new mktemp -d); kept
#                    after the run so helper.log and daemon.log can be read
#
# Prints PASS/FAIL per check and a final "RESULT pass=N fail=M" line; exits 1
# if any check failed, 2 if the environment is unsuitable.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
BIN=${LINKER_BIN:-$ROOT/bin/linker}

die() { echo "tun-e2e: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ "$(id -u)" = 0 ] || die "needs root (run: sudo unshare -n sh $0)"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
[ -c /dev/net/tun ] || die "/dev/net/tun missing"
for t in curl python3 ip; do command -v $t > /dev/null || die "$t not found"; done
# Refuse to run in a namespace with real interfaces: tun on would change its
# routes and DNS. A fresh `unshare -n` namespace has only lo.
# (/proc/net follows this process's namespace; /sys/class/net does not.)
ifs=$(awk -F: 'NR > 2 { gsub(/ /, "", $1); if ($1 != "lo") printf "%s ", $1 }' /proc/net/dev)
[ -z "$ifs" ] || die "not in a private network namespace (found $ifs); run under unshare -n"

T=${TUN_E2E_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/linker-tun-e2e.XXXXXX")}
mkdir -p "$T/home" "$T/www"
echo "tun-e2e: binary $BIN, logs in $T"
# A label of our own, so a real helper's socket and folder are never touched.
LABEL=dev.linker.helper.e2e$$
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
echo hello > "$T/www/ok"
head -c 300000 /dev/zero > "$T/www/big"
echo "DST-PORT,18099" > "$T/www/blocked.txt" # a rule list; nothing uses that port
(cd "$T/www" && exec python3 -m http.server 18080 --bind 127.0.0.1 > /dev/null 2>&1) &
PIDS="$PIDS $!"
python3 "$HERE/dnssrv.py" > /dev/null 2>&1 &
DNSS=$!; PIDS="$PIDS $DNSS"
# Only the test Shadowsocks server maps this resolver's TEST-NET IP to loopback.
python3 "$HERE/dnssrv.py" 127.0.0.1 5354 "" 203.0.113.7 > /dev/null 2>&1 &
PIDS="$PIDS $!"

# The "remote server": a second helper running a Shadowsocks inbound.
"$BIN" helper run --socket "$T/ss.sock" --dir "$T/ssdir" --owner-uid 0 --owner-home "$T" > "$T/ss.log" 2>&1 &
PIDS="$PIDS $!"
# The Linker Helper under test (default socket for its label).
"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper.log" 2>&1 &
HELPER=$!; PIDS="$PIDS $HELPER"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "$T/ss.sock" ] && [ -S "/run/$LABEL.sock" ] && break; sleep 0.5; done
python3 "$HERE/start_core.py" "$T/ss.sock" "$HERE/ss-server.json" && ok "SS server core up" || bad "SS server"

cat > "$T/home/profile.yaml" <<'YAML'
mode: rule
listen: 127.0.0.1:27990
tun: false
dns:
  direct: ["udp://127.0.0.1:5353"]
  servers: [{name: bound-dns, url: "udp://203.0.113.54:5354", via: Protected}]
  policy: [{match: bound.test, resolver: bound-dns}]
proxies:
  - {name: SS, type: shadowsocks, server: 127.0.0.1, port: 28388, method: aes-128-gcm, password: tun-test}
groups:
  - {name: Proxy, type: select, proxies: [SS, DIRECT]}
  - {name: Protected, type: select, proxies: [SS, REJECT]}
rule_sets:
  - {name: Blocked, url: "http://127.0.0.1:18080/blocked.txt", format: list}
rules:
  - RULE-SET,Blocked,REJECT
  - DOMAIN-SUFFIX,bound.test,Protected
  - IP-CIDR,203.0.113.0/24,Proxy,no-resolve
  - DOMAIN-SUFFIX,fake.test,Proxy
  - IP-CIDR,127.0.0.0/8,DIRECT
  - MATCH,DIRECT
YAML
"$BIN" --home "$T/home" daemon run --addr 127.0.0.1:19300 --helper-label "$LABEL" > "$T/daemon.log" 2>&1 &
DAEMON=$!; PIDS="$PIDS $DAEMON"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -f "$T/home/daemon.json" ] && break; sleep 0.5; done
L() { "$BIN" --home "$T/home" --json "$@"; }
get() { curl -s -m 6 -o /dev/null -w "%{http_code}" http://203.0.113.5:18080/ok; }

L core start > /dev/null && ok "core start (normal mode)" || bad "core start"
# The list's first copy restarts the core once: have that done.
for i in $(seq 1 20); do L ruleset list | grep -q '"loaded": "local"' && break; sleep 0.5; done
L ruleset list | grep -q '"loaded": "local"' && ok "the rule list is downloaded and loaded" || bad "no first copy of the rule list"
[ "$(get)" != 200 ] && ok "normal mode: 203.0.113.5 unreachable (no TUN)" || bad "normal mode reached it?"
L status | grep -q '"helper": "ready"' && ok "status: helper ready" || bad "helper not ready"
L tun on | grep -q '"applied": true' && ok "tun on" || { bad "tun on"; L tun on; }
L status | grep -q '"tun": true' && ok "status: tun true" || bad "status tun"
sleep 2
[ "$(get)" = 200 ] && ok "enhanced mode: curl captured by TUN, went through SS, got 200" || bad "TUN capture failed"
FIP=$(python3 "$HERE/dnsq.py" 203.0.113.53 www.fake.test 2>/dev/null)
RIP=$(python3 "$HERE/dnsq.py" 203.0.113.53 www.real.test 2>&1 | tail -n 1)
[ "$RIP" = 127.0.0.1 ] && ok "fake IP: a name whose address hits an IP rule keeps its real answer" || bad "real.test answered '$RIP'"
OIP=$(python3 "$HERE/dnsq.py" 203.0.113.53 www.other.test 2>&1 | tail -n 1)
case "$OIP" in 198.18.*|198.19.*) ok "fake IP: other names stay fake ($OIP)";; *) bad "other.test answered '$OIP'";; esac
case "$FIP" in 198.18.*|198.19.*) ok "fake IP: DNS through the interface answers $FIP";; *) bad "fake IP answer: '$FIP'";; esac
[ -n "$FIP" ] && [ "$(curl -s -m 6 -o /dev/null -w '%{http_code}' "http://$FIP:18080/ok")" = 200 ] && ok "fake IP maps back to the name: DOMAIN-SUFFIX rule sends it through SS" || bad "fake IP connection"
PIP=$(python3 "$HERE/dnsq.py" 203.0.113.53 www.bound.test 2>/dev/null)
[ "$PIP" = 203.0.113.7 ] && ok "TUN: named DNS through SS returns a real IP before Fake IP" || bad "named DNS answered '$PIP'"
bound_get() { curl -s -m 6 --noproxy '*' --resolve "www.bound.test:18080:203.0.113.7" -o /dev/null -w '%{http_code}' http://www.bound.test:18080/ok; }
[ "$(bound_get)" = 200 ] && ok "TUN: business flow reaches the test web server via Protected" || bad "named DNS business flow"
L group select --group Protected --member REJECT > /dev/null &&
    [ "$(python3 "$HERE/dnsq.py" 203.0.113.53 www.bound.test --rcode 2>/dev/null)" = 2 ] &&
    [ "$(bound_get)" != 200 ] && ok "TUN: switching Protected to REJECT returns SERVFAIL and blocks business" || bad "named DNS or business escaped REJECT"
L group select --group Protected --member SS > /dev/null &&
    [ "$(python3 "$HERE/dnsq.py" 203.0.113.53 www.bound.test 2>/dev/null)" = 203.0.113.7 ] &&
    [ "$(bound_get)" = 200 ] && ok "TUN: DNS and business recover through the same group" || bad "named DNS did not recover"
curl -s -m 20 --limit-rate 30k -o /dev/null http://203.0.113.5:18080/big &
PIDS="$PIDS $!"
sleep 1.5
L conn list | grep -q '"curl\|/curl' && ok "connections name the app (curl) in enhanced mode" || bad "no process name"
sleep 1; L request list > "$T/reqs.json" 2>&1; grep -q "203.0.113.5\|fake.test" "$T/reqs.json" && ok "request history in enhanced mode (via the helper)" || { bad "request history"; head -c 400 "$T/reqs.json"; echo; }
L traffic show | grep -q '"down_total": [1-9]' && ok "traffic totals come from the helper" || bad "no totals"
L group select --group Proxy --member DIRECT > /dev/null && [ "$(get)" != 200 ] && ok "switch line in enhanced mode (DIRECT cannot reach it)" || bad "select in TUN"
L group select --group Proxy --member SS > /dev/null && [ "$(get)" = 200 ] && ok "switch back to SS works" || bad "select back"
# A rule list with new contents reaches the core in the helper without a
# restart: a download under way goes on, new connections follow the list.
curl -s -m 30 --limit-rate 40k -o "$T/slow" http://203.0.113.5:18080/big &
SLOW=$!; PIDS="$PIDS $SLOW"
sleep 1
list_update() { # new contents, name of the check
	echo "$1" > "$T/www/blocked.txt"
	L ruleset update --name Blocked > "$T/update.json" 2>&1
	grep -q '"changed": true' "$T/update.json" && grep -q '"reload": "none"' "$T/update.json" && ok "$2" || { bad "$2"; cat "$T/update.json"; }
}
list_update "DST-PORT,18080" "rule list update in enhanced mode: loaded without a restart"
[ "$(get)" != 200 ] && ok "rule list update: a new connection follows the new list" || bad "rule list update: the old list still applies"
list_update "DST-PORT,18099" "rule list update again: loaded without a restart"
[ "$(get)" = 200 ] && ok "rule list update again: reachable as before" || bad "rule list update again: still blocked"
kill -0 "$SLOW" 2> /dev/null || bad "the slow download ended before the updates did"
wait "$SLOW" && [ "$(wc -c < "$T/slow")" -eq 300000 ] && ok "rule list updates: the download under way was not cut" || bad "rule list updates cut a download"
# IPv6 off (#359): a connection to public IPv6 is refused as it starts
# (curl: could not connect, exit 7), not accepted and then reset on its
# first data (exit 52 or 56), which apps do not take as a reason to fall
# back to IPv4; and the refusal shows up as a request. Without IPv6 in the
# kernel the interface has no IPv6 and curl fails on its own (also exit 7).
if [ ! -e /proc/net/if_inet6 ]; then
	echo "SKIP IPv6 off: this kernel has no IPv6"
elif L settings set --no-ipv6 > "$T/ipv6off.json"; then
	sleep 2
	curl -s -m 6 -o /dev/null 'http://[2001:db8::5]:18080/ok'; rc=$?
	[ "$rc" = 7 ] && ok "IPv6 off: public IPv6 refused before the handshake (curl exit 7)" || bad "IPv6 off: curl exit $rc (7: refused at connect; 52/56: reset after the handshake)"
	sleep 1; L request list > "$T/reqs6.json" 2>&1
	grep -q 'conn.ipv6_off' "$T/reqs6.json" && ok "IPv6 off: the refusal is listed as a request (conn.ipv6_off)" || bad "IPv6 off: no refused request"
	L settings set --ipv6 > /dev/null && sleep 2 && [ "$(get)" = 200 ] && ok "IPv6 on again" || bad "IPv6 on again"
else
	bad "settings set --no-ipv6"; cat "$T/ipv6off.json"
fi
kill $DNSS 2>/dev/null; sleep 0.5
DIP=$(python3 "$HERE/dnsq.py" 203.0.113.53 www.down.test 2>&1 | tail -n 1)
case "$DIP" in 198.18.*|198.19.*) ok "direct DNS down: names still get fake IPs ($DIP)";; *) bad "direct DNS down: '$DIP'";; esac
L tun off | grep -q '"applied": true' && ok "tun off" || bad "tun off"
sleep 1
[ "$(get)" != 200 ] && ok "after tun off: no capture" || bad "still captured after off"
curl -s -m 5 -x http://127.0.0.1:27990 -o /dev/null -w "%{http_code}" http://203.0.113.5:18080/ok | grep -q 200 && ok "normal mode via proxy port still works" || bad "proxy port after off"
L event list --limit 5 | grep -q "stays in the Linker Helper" && ok "after off the core stays in the helper (no port handover)" || bad "core left the helper after off"
L tun on | grep -q '"applied": true' && [ "$(get)" = 200 ] && ok "on again from the helper's normal-mode core" || bad "second tun on"
L tun off | grep -q '"applied": true' && [ "$(get)" != 200 ] && ok "off again" || bad "second tun off"
L core stop > /dev/null; L core start > /dev/null && curl -s -m 5 -x http://127.0.0.1:27990 -o /dev/null -w "%{http_code}" http://203.0.113.5:18080/ok | grep -q 200 && ok "core stop and start: back inside Linker, proxy port works" || bad "restart after off"
L event list --limit 6 | grep -q "core runs inside Linker again" && ok "restart moved the core back into Linker" || bad "core not moved back"

# Linux DNS: Linker never edits /etc/resolv.conf. A local forwarder (what
# dnsmasq or unbound on 127.0.0.1 would be) sends its upstream queries out,
# into the TUN interface, where they are answered with fake IPs.
python3 "$HERE/dnsfwd.py" 203.0.113.53 > /dev/null 2>&1 &
PIDS="$PIDS $!"
rules() { ip rule show 2> /dev/null; ip -6 rule show 2> /dev/null; }
tunif() { awk -F: 'NR > 2 { gsub(/ /, "", $1); if ($1 != "lo") print $1 }' /proc/net/dev; }
BEFORE=$(rules)
L tun on | grep -q '"applied": true' && sleep 1.5 || bad "tun on for the DNS checks"
LIP=$(python3 "$HERE/dnsq.py" 127.0.0.1 www.local.test 2>&1 | tail -n 1)
case "$LIP" in 198.18.*|198.19.*) ok "local DNS forwarder on 127.0.0.1: its upstream query is answered in the TUN ($LIP)";; *) bad "forwarder answered '$LIP'";; esac
ADDED=$(rules | grep -v -x -F "$BEFORE")
[ -n "$ADDED" ] && ok "enhanced mode added its routing rules" || bad "no routing rules while on?"
echo "$ADDED" | grep -q -e '^900[0-9]:' -e 'lookup 2022' && bad "rules use sing-box's default range (shared with other programs)" || ok "rules use the helper's own range, not sing-box's defaults"

# The helper killed outright (no cleanup): the interface goes with it, so
# nothing it set on the link (routes, systemd-resolved's per-link DNS)
# outlives it. Its policy rules must not cut the machine off either.
INPUTS=$(ls -d "/var/lib/$LABEL"/config-inputs-* 2> /dev/null)
kill -9 "$HELPER"; wait "$HELPER" 2> /dev/null; sleep 1
[ -z "$(tunif)" ] && ok "kill -9: the TUN interface is gone" || bad "kill -9: interface left: $(tunif)"
[ "$(curl -s -m 4 -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/ok)" = 200 ] && ok "kill -9: local traffic still works" || bad "kill -9: loopback broken"
[ -n "$(rules | grep -v -x -F "$BEFORE")" ] && ok "kill -9 leaves policy rules behind (the case the next start cleans up)" || ok "kill -9 left no rules"
# systemd restarts the helper; the new one removes the old one's rules,
# and Linker, still on in enhanced mode, starts the core in it again by
# itself (WatchHelper looks every 5 seconds).
"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper2.log" 2>&1 &
HELPER=$!; PIDS="$PIDS $HELPER"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "/run/$LABEL.sock" ] && L helper status 2> /dev/null | grep -q '"answering": true' && break; sleep 0.5; done
for i in $(seq 1 30); do L event list --limit 20 | grep -q "Linker Helper restarted unexpectedly; reconnected" && break; sleep 1; done
L event list --limit 20 | grep -q "Linker Helper restarted unexpectedly; reconnected" && [ "$(get)" = 200 ] && ok "kill -9: Linker reconnected to the restarted helper by itself, traffic captured again" || bad "no reconnect after the helper restarted"
NOW=$(rules | grep -v -x -F "$BEFORE" | sort)
[ "$NOW" = "$(echo "$ADDED" | sort)" ] && ok "kill -9: the restarted helper removed the rules the killed one left (only the new core's are there)" || { bad "rules after the helper restarted are not just the new core's"; echo "$NOW"; }
[ -n "$INPUTS" ] && [ ! -e "$INPUTS" ] && [ "$(ls -d "/var/lib/$LABEL"/config-inputs-* | wc -l)" -eq 1 ] && ok "kill -9: the restarted helper removed the private copies the killed one left" || { bad "private copies after the helper restarted (before: $INPUTS)"; ls -la "/var/lib/$LABEL"; }
L core stop > /dev/null 2>&1; L core start > /dev/null 2>&1
L tun on | grep -q '"applied": true' && sleep 1.5 && [ "$(get)" = 200 ] && ok "after kill -9: a new helper turns enhanced mode on again" || bad "enhanced mode after kill -9"
L tun off | grep -q '"applied": true' && sleep 1
[ "$(rules)" = "$BEFORE" ] && ok "after tun off: routing rules are back to how they were" || { bad "rules left after tun off"; rules | grep -v -x -F "$BEFORE"; }

# The helper refuses configs that name files outside the owner's home.
python3 "$HERE/start_core.py" "$T/ss.sock" "$HERE/bad-path.json" 2>/dev/null && bad "helper accepted a path outside home" || ok "helper refuses files outside the owner's home"

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] && [ "$pass" -gt 0 ] || exit 1
