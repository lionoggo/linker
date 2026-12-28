#!/bin/sh
# Gateway mode on a desktop (linker device gateway), end to end, on Linux.
#
# Runs in a private network namespace that plays the desktop computer:
#
#   sudo unshare -n sh scripts/gateway-e2e/desktop.sh   # or: make gateway-e2e
#
# The computer runs enhanced mode through a Linker Helper (as on macOS and a
# Linux desktop); its LAN interface lan0 (192.168.77.1/24) carries its
# default route. A second namespace plays a phone whose gateway and DNS are
# set by hand to 192.168.77.1. The phone reaches 203.0.113.5 (TEST-NET-3,
# routed nowhere) only through Linker and the "SS" node, a second core on
# the computer's loopback. Checked: the Helper turns IPv4 forwarding on and
# puts it back, the LAN DNS listener on port 53, the fallback when port 53
# is taken, and a crashed Helper's forwarding restored at its next start.
# Nothing here touches the host: forwarding is per network namespace.
#
# Environment: LINKER_BIN (default bin/linker), GATEWAY_E2E_DIR (logs).
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 if any
# check failed, 2 if the environment is unsuitable.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
TUNE2E=$ROOT/scripts/tun-e2e
BIN=${LINKER_BIN:-$ROOT/bin/linker}

die() { echo "desktop-gateway-e2e: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ "$(id -u)" = 0 ] || die "needs root (run: sudo unshare -n sh $0)"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
[ -c /dev/net/tun ] || die "/dev/net/tun missing"
for t in curl python3 ip nsenter unshare sysctl; do command -v $t > /dev/null || die "$t not found"; done
ifs=$(awk -F: 'NR > 2 { gsub(/ /, "", $1); if ($1 != "lo") printf "%s ", $1 }' /proc/net/dev)
[ -z "$ifs" ] || die "not in a private network namespace (found $ifs); run under unshare -n"

T=${GATEWAY_E2E_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/linker-gateway-e2e.XXXXXX")}/desktop
mkdir -p "$T/home" "$T/www"
echo "desktop-gateway-e2e: binary $BIN, logs in $T"
LABEL=dev.linker.helper.gwe2e$$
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
fwd() { sysctl -n net.ipv4.ip_forward; }

python3 "$TUNE2E/lo_up.py" || die "cannot bring lo up"
sysctl -q -w net.ipv4.ip_forward=0 > /dev/null || die "cannot set forwarding"

# The phone: a namespace of its own, reached with nsenter.
unshare -n sleep 3600 &
LANPID=$!; PIDS="$PIDS $LANPID"
sleep 0.3
DEV() { nsenter -t "$LANPID" -n "$@"; }
ip link add lan0 type veth peer name eth0 || die "cannot create a veth pair"
ip link set eth0 netns "$LANPID"
ip addr add 192.168.77.1/24 dev lan0 && ip link set lan0 up
# The computer's own default route: through the home router on lan0.
ip route add default via 192.168.77.254 dev lan0
DEV ip link set lo up
DEV ip addr add 192.168.77.2/24 dev eth0
DEV ip link set eth0 up
DEV ip route add default via 192.168.77.1

echo hello > "$T/www/ok"
(cd "$T/www" && exec python3 -m http.server 18080 --bind 127.0.0.1 > /dev/null 2>&1) &
PIDS="$PIDS $!"
python3 "$TUNE2E/dnssrv.py" > /dev/null 2>&1 &
PIDS="$PIDS $!"
"$BIN" helper run --socket "$T/ss.sock" --dir "$T/ssdir" --owner-uid 0 --owner-home "$T" > "$T/ss.log" 2>&1 &
PIDS="$PIDS $!"
"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper.log" 2>&1 &
HELPER=$!; PIDS="$PIDS $HELPER"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "$T/ss.sock" ] && [ -S "/run/$LABEL.sock" ] && break; sleep 0.5; done
python3 "$TUNE2E/start_core.py" "$T/ss.sock" "$TUNE2E/ss-server.json" && ok "SS server core up" || bad "SS server"

cat > "$T/home/profile.yaml" <<'YAML'
mode: rule
listen: 127.0.0.1:27994
tun: true
dns: {direct: ["udp://127.0.0.1:5353"], remote: []}
proxies:
  - {name: SS, type: shadowsocks, server: 127.0.0.1, port: 28388, method: aes-128-gcm, password: tun-test}
groups:
  - {name: Proxy, type: select, proxies: [SS, DIRECT]}
rules:
  - IP-CIDR,203.0.113.0/24,Proxy,no-resolve
  - DOMAIN-SUFFIX,fake.test,Proxy
  - IP-CIDR,127.0.0.0/8,DIRECT
  - MATCH,DIRECT
YAML
"$BIN" --home "$T/home" daemon run --addr 127.0.0.1:19320 --helper-label "$LABEL" > "$T/daemon.log" 2>&1 &
DAEMON=$!; PIDS="$PIDS $DAEMON"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -f "$T/home/daemon.json" ] && break; sleep 0.5; done
L() { "$BIN" --home "$T/home" --json "$@"; }
get() { DEV curl -s -m 6 -o /dev/null -w "%{http_code}" "http://$1:18080/ok"; }
gw() { L device gateway status | python3 -c "import json,sys; g=json.load(sys.stdin)['desktop_gateway']; print(' '.join(str(g.get(k,'')) for k in sys.argv[1:]))" "$@"; }
dnsq() { # dnsq <server> <port> <name>: the A record a query gets
	DEV python3 -c "
import socket,struct,random,sys
q=struct.pack('>HHHHHH',random.randint(0,65535),0x0100,1,0,0,0)
for p in sys.argv[3].split('.'): q+=bytes([len(p)])+p.encode()
q+=b'\x00'+struct.pack('>HH',1,1)
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(4); s.sendto(q,(sys.argv[1],int(sys.argv[2])))
d=s.recvfrom(2048)[0]; print(socket.inet_ntoa(d[-4:]))" "$@" 2>&1 | tail -n 1
}

L core start | grep -q '"applied": true' && ok "enhanced mode on through the Helper" || { bad "core start"; tail -5 "$T/daemon.log"; }
sleep 1.5
[ "$(get 203.0.113.5)" != 200 ] && ok "gateway mode off: the phone gets nothing through this computer" || bad "phone reached the test address with gateway mode off"
[ "$(fwd)" = 0 ] && ok "gateway mode off: forwarding stays off" || bad "forwarding on before gateway mode"

L device gateway on --dry-run > /dev/null; [ $? = 10 ] && [ "$(gw enabled)" = False ] && ok "device gateway on --dry-run changes nothing" || bad "dry run"
L device gateway on | grep -q '"summary_code": "lan_gateway.on"' && ok "device gateway on" || { bad "device gateway on"; L device gateway on; }
sleep 2
[ "$(gw active dns)" = "True True" ] && ok "status: active, LAN DNS served" || { bad "status after on: $(gw active reason detail dns_error)"; tail -5 "$T/helper.log"; }
L device gateway status | grep -q '"ip": "192.168.77.1"' && ok "status: devices set 192.168.77.1" || bad "status addresses"
[ "$(fwd)" = 1 ] && ok "the Helper turned IPv4 forwarding on" || bad "forwarding not on"
[ "$(get 203.0.113.5)" = 200 ] && ok "phone: TCP to 203.0.113.5 forwarded into enhanced mode, through SS, 200" || bad "phone TCP not forwarded"
FIP=$(dnsq 192.168.77.1 53 www.fake.test)
case "$FIP" in 198.18.*|198.19.*) ok "phone: DNS on 192.168.77.1:53 answers a fake IP ($FIP)";; *) bad "LAN DNS answered '$FIP'";; esac
[ -n "$FIP" ] && [ "$(get "$FIP")" = 200 ] && ok "phone: the fake IP maps back to the name, through SS" || bad "fake IP connection"
UIP=$(dnsq 203.0.113.53 53 www.other.test)
case "$UIP" in 198.18.*|198.19.*) ok "phone: UDP DNS to any server is captured too ($UIP)";; *) bad "phone UDP DNS answered '$UIP'";; esac
sleep 1; L device list | grep -q '"ip": "192.168.77.2"' && ok "Devices lists the phone" || bad "phone missing from Devices"
curl -s -m 4 -o /dev/null -w "%{http_code}" http://127.0.0.1:18080/ok | grep -q 200 && ok "the computer's own traffic works" || bad "computer's own traffic broken"
# The proxy port (the system proxy Linker sets, a browser) works with the
# gateway on: its private-source gate is for the TUN only (#367).
curl -s -m 4 -o /dev/null -w "%{http_code}" -x http://127.0.0.1:27994 http://127.0.0.1:18080/ok | grep -q 200 && ok "the proxy port works with gateway mode on" || bad "proxy port refused with gateway mode on"

# MAC capture and matching run in the privileged Helper, not in the daemon.
# This is a private veth namespace; seed only its test neighbor entry so the
# assertion does not depend on the kernel's ARP learning timing.
PHONE_MAC=$(DEV ip -j link show dev eth0 | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["address"])')
ip neigh replace 192.168.77.2 lladdr "$PHONE_MAC" nud permanent dev lan0
[ "$(get 203.0.113.5)" = 200 ] && ok "the private test neighbor entry reaches the phone" || bad "test neighbor entry broke routing"
L device name --mac "$PHONE_MAC" --name fixture-phone > /dev/null
L device route --ip 192.168.77.2 --via reject > /dev/null
L rule list | grep -q 'SRC-MAC' && ok "device choice uses a MAC rule" || bad "MAC rule missing"
[ "$(get 203.0.113.5)" != 200 ] && ok "Helper rejects the phone by its MAC" || bad "Helper ignored MAC rule"
L device list | python3 -c 'import json,sys; m=sys.argv[1]; rows=[d for d in json.load(sys.stdin)["devices"] if d.get("mac")==m]; assert len(rows)==1 and rows[0]["name"]=="fixture-phone"' "$PHONE_MAC" && ok "Helper MAC metadata and saved name reach Devices" || bad "Helper MAC identity missing"
L device route --mac "$PHONE_MAC" --via follow > /dev/null
[ "$(get 203.0.113.5)" = 200 ] && ok "removing the MAC rule restores normal routing" || bad "MAC follow did not restore routing"

L device gateway off | grep -q '"summary_code": "lan_gateway.off"' && ok "device gateway off" || bad "device gateway off"
sleep 2
[ "$(fwd)" = 0 ] && ok "gateway off: forwarding back to off" || bad "forwarding left on"
[ "$(get 203.0.113.5)" != 200 ] && ok "gateway off: the phone no longer goes through" || bad "phone still forwarded"
python3 -c "import socket; s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(('192.168.77.1',53))" && ok "gateway off: port 53 released" || bad "port 53 still taken"

# Port 53 taken: enhanced mode still starts, status says why.
python3 -c "import socket,time; s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(('192.168.77.1',53)); time.sleep(3600)" &
HOLD=$!; PIDS="$PIDS $HOLD"
sleep 0.3
L device gateway on > /dev/null
sleep 2
[ "$(gw active dns)" = "True False" ] && [ -n "$(gw dns_error)" ] && ok "port 53 taken: gateway active without LAN DNS, status says why" || bad "port 53 taken: $(gw active reason dns dns_error)"
L status | grep -Eq '"running": ?true' && ok "port 53 taken: enhanced mode runs" || bad "core not running with port 53 taken"
[ "$(get 203.0.113.5)" = 200 ] && ok "port 53 taken: the phone's traffic still goes through" || bad "phone not forwarded with port 53 taken"
kill $HOLD 2> /dev/null

# The Helper killed outright with forwarding on: its next start puts it back.
L core stop > /dev/null; L core start > /dev/null; sleep 2
[ "$(fwd)" = 1 ] || bad "forwarding not on before the kill"
kill -9 "$HELPER"; sleep 0.5
[ "$(fwd)" = 1 ] && ok "kill -9: forwarding still on (nobody restored it yet)" || bad "forwarding changed by the kill"
# Linker turned off meanwhile, so it does not reconnect by itself (below).
L core stop > /dev/null 2>&1
"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper2.log" 2>&1 &
HELPER=$!; PIDS="$PIDS $HELPER"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "/run/$LABEL.sock" ] && L helper status 2> /dev/null | grep -q '"answering": true' && break; sleep 0.5; done
[ "$(fwd)" = 0 ] && ok "kill -9: the restarted Helper put forwarding back" || bad "forwarding left on after the Helper restarted"

# Off by someone else meanwhile, on again: forwarding is left to them.
L core start > /dev/null 2>&1; sleep 2
[ "$(fwd)" = 1 ] && [ "$(gw active)" = True ] && ok "gateway on again after the Helper restart" || bad "gateway after the Helper restart: $(gw active reason detail)"

# The Helper killed while Linker is on: Linker starts the core in the
# restarted Helper by itself (WatchHelper), gateway and forwarding included.
kill -9 "$HELPER"; sleep 0.5
"$BIN" helper run --label "$LABEL" --owner-uid 0 --owner-home "$T" > "$T/helper3.log" 2>&1 &
HELPER=$!; PIDS="$PIDS $HELPER"
for i in $(seq 1 30); do L event list --limit 30 | grep -q "Linker Helper restarted unexpectedly; reconnected" && break; sleep 1; done
sleep 2
L event list --limit 30 | grep -q "Linker Helper restarted unexpectedly; reconnected" && [ "$(fwd)" = 1 ] && [ "$(gw active)" = True ] && [ "$(get 203.0.113.5)" = 200 ] && ok "Helper restarted with Linker on: reconnected by itself, the phone goes through again" || bad "no reconnect with the gateway: $(gw active reason detail), forwarding $(fwd)"
L device gateway off > /dev/null; L core stop > /dev/null; sleep 1
[ "$(fwd)" = 0 ] && ok "after stop: forwarding off as at the start" || bad "forwarding left on after stop"

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] && [ "$pass" -gt 0 ] || exit 1
