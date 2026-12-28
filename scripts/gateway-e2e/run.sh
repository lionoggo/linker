#!/bin/sh
# Router mode (profile gateway), end to end, on Linux. Gateway mode on a
# desktop (linker device gateway) is desktop.sh, run by make gateway-e2e too.
#
# Runs in a private network namespace that plays the router:
#
#   sudo unshare -n sh scripts/gateway-e2e/run.sh     # or: make gateway-e2e
#
# A second namespace plays a LAN device, joined to the "router" by a veth
# pair (router side lan0, the profile's gateway interface). The device
# reaches 203.0.113.5 (TEST-NET-3, routed nowhere) only if Linker captures
# its traffic on the router and sends it through the "SS" node (a second
# core on the router's loopback, its direct outbound pinned to 127.0.0.1)
# to the web server on 127.0.0.1:18080. Nothing here touches the host.
#
# Environment: LINKER_BIN (default bin/linker), GATEWAY_E2E_DIR (logs).
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 if any
# check failed, 2 if the environment is unsuitable.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
TUNE2E=$ROOT/scripts/tun-e2e
BIN=${LINKER_BIN:-$ROOT/bin/linker}

die() { echo "gateway-e2e: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ "$(id -u)" = 0 ] || die "needs root (run: sudo unshare -n sh $0)"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
[ -c /dev/net/tun ] || die "/dev/net/tun missing"
for t in curl python3 ip nft nsenter unshare; do command -v $t > /dev/null || die "$t not found"; done
ifs=$(awk -F: 'NR > 2 { gsub(/ /, "", $1); if ($1 != "lo") printf "%s ", $1 }' /proc/net/dev)
[ -z "$ifs" ] || die "not in a private network namespace (found $ifs); run under unshare -n"

T=${GATEWAY_E2E_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/linker-gateway-e2e.XXXXXX")}
mkdir -p "$T/home" "$T/www"
echo "gateway-e2e: binary $BIN, logs in $T"
PIDS=
cleanup() {
	rc=$?
	[ -n "${DAEMON:-}" ] && "$BIN" --home "$T/home" --json core stop > /dev/null 2>&1
	# shellcheck disable=SC2086
	[ -n "$PIDS" ] && kill $PIDS 2> /dev/null
	wait 2> /dev/null
	exit $rc
}
trap cleanup EXIT
trap 'exit 130' INT TERM

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1"; fail=$((fail+1)); }

python3 "$TUNE2E/lo_up.py" || die "cannot bring lo up"
sysctl -q -w net.ipv4.ip_forward=1 > /dev/null || die "cannot turn on forwarding"

# The LAN device: a namespace of its own, reached with nsenter.
unshare -n sleep 3600 &
LANPID=$!; PIDS="$PIDS $LANPID"
sleep 0.3
DEV() { nsenter -t "$LANPID" -n "$@"; }
ip link add lan0 type veth peer name eth0 || die "cannot create a veth pair"
ip link set eth0 netns "$LANPID"
ip addr add 192.168.77.1/24 dev lan0 && ip link set lan0 up
DEV ip link set lo up
DEV ip addr add 192.168.77.2/24 dev eth0
DEV ip link set eth0 up
DEV ip route add default via 192.168.77.1
# (Not /sys: it shows the host's interfaces, not this namespace's.)
DEVMAC=$(DEV ip -o link show eth0 | sed -n 's/.*link\/ether \([0-9a-f:]*\).*/\1/p')

echo hello > "$T/www/ok"
(cd "$T/www" && exec python3 -m http.server 18080 --bind 127.0.0.1 > /dev/null 2>&1) &
PIDS="$PIDS $!"
python3 "$TUNE2E/dnssrv.py" > /dev/null 2>&1 &
PIDS="$PIDS $!"
"$BIN" helper run --socket "$T/ss.sock" --dir "$T/ssdir" --owner-uid 0 --owner-home "$T" > "$T/ss.log" 2>&1 &
PIDS="$PIDS $!"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S "$T/ss.sock" ] && break; sleep 0.5; done
python3 "$TUNE2E/start_core.py" "$T/ss.sock" "$TUNE2E/ss-server.json" && ok "SS server core up" || bad "SS server"

profile() { # profile <gateway extra fields>: writes the profile to $T/profile.yaml
	cat > "$T/profile.yaml" <<YAML
mode: rule
listen: 127.0.0.1:27992
dns: {direct: ["udp://127.0.0.1:5353"], remote: []}
gateway: {enabled: true, interfaces: [lan0], dns_listen: "0.0.0.0:1053"$1}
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
}
rules() { ip rule show 2> /dev/null; ip -6 rule show 2> /dev/null; }
BEFORE=$(rules)
profile ""
cp "$T/profile.yaml" "$T/home/profile.yaml"
printf 'gateway-e2e-pw\n' | "$BIN" --home "$T/home" web password > /dev/null || bad "web password"
"$BIN" --home "$T/home" daemon run --addr 127.0.0.1:19310 --web-addr lan0:9099 > "$T/daemon.log" 2>&1 &
DAEMON=$!; PIDS="$PIDS $DAEMON"
for i in 1 2 3 4 5 6 7 8 9 10; do [ -f "$T/home/daemon.json" ] && break; sleep 0.5; done
L() { "$BIN" --home "$T/home" --json "$@"; }
get() { DEV curl -s -m 6 -o /dev/null -w "%{http_code}" "http://$1:18080/ok"; }

L core start | grep -q '"applied": true' && ok "core start with gateway on (in-process, no helper)" || { bad "core start"; L core start; tail -5 "$T/daemon.log"; }
sleep 2
nft list tables 2> /dev/null | grep -q sing-box && ok "auto_redirect: the core added its own nftables table" || bad "no nftables table"
[ "$(get 203.0.113.5)" = 200 ] && ok "LAN device: TCP to 203.0.113.5 captured on the router, through SS, 200" || bad "LAN TCP not captured"
UIP=$(DEV python3 "$TUNE2E/dnsq.py" 203.0.113.53 www.other.test 2>&1 | tail -n 1)
case "$UIP" in 198.18.*|198.19.*) ok "LAN device: UDP DNS to any server is captured and answered with a fake IP ($UIP)";; *) bad "LAN UDP DNS answered '$UIP'";; esac
FIP=$(DEV python3 -c "
import socket,struct,random,sys
q=struct.pack('>HHHHHH',random.randint(0,65535),0x0100,1,0,0,0)
for p in 'www.fake.test'.split('.'): q+=bytes([len(p)])+p.encode()
q+=b'\x00'+struct.pack('>HH',1,1)
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(4); s.sendto(q,('192.168.77.1',1053))
d=s.recvfrom(2048)[0]; print(socket.inet_ntoa(d[-4:]))" 2>&1 | tail -n 1)
case "$FIP" in 198.18.*|198.19.*) ok "LAN DNS listener on the router (where dnsmasq forwards) answers a fake IP ($FIP)";; *) bad "LAN DNS listener answered '$FIP'";; esac
[ -n "$FIP" ] && [ "$(get "$FIP")" = 200 ] && ok "fake IP maps back to the name: DOMAIN-SUFFIX rule sends it through SS" || bad "fake IP connection"
sleep 1; L request list > "$T/reqs.json" 2>&1; grep -q "192.168.77.2" "$T/reqs.json" && ok "request history shows the LAN device's address" || bad "no LAN source address in the request history"
curl -s -m 4 -o /dev/null -w "%{http_code}" http://127.0.0.1:18080/ok | grep -q 200 && ok "the router's own traffic is not captured" || bad "router's own traffic broken"

# The web page on the router's LAN address (--web-addr lan0:9099), from the
# LAN device: signed out it only gets the sign-in page; signed in, the API.
W=http://192.168.77.1:9099
[ "$(DEV curl -s -m 4 -o /dev/null -w '%{http_code} %{redirect_url}' $W/)" = "302 $W/login" ] && ok "web: the LAN device reaches the router's web page; signed out it goes to /login" || bad "web page from the LAN"
[ "$(DEV curl -s -m 4 -o /dev/null -w '%{http_code}' -X POST -d '{"password":"nope"}' $W/v1/web/login)" = 401 ] && ok "web: wrong password refused" || bad "web: wrong password"
DEV curl -s -m 4 -c "$T/jar" -o /dev/null -X POST -d '{"password":"gateway-e2e-pw"}' $W/v1/web/login
DEV curl -s -m 4 -b "$T/jar" $W/v1/status | grep -Eq '"running": ?true' && ok "web: signed in, the LAN device reads the status (core running)" || bad "web: status after sign-in"
[ "$(DEV curl -s -m 4 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $(sed -n 's/.*"token": "\(.*\)".*/\1/p' "$T/home/daemon.json")" $W/v1/status)" = 401 ] && ok "web: the loopback API token does not work there" || bad "web: bearer token accepted on the LAN"
[ "$(DEV curl -s -m 4 -o /dev/null -w '%{http_code}' http://192.168.77.1:19310/v1/status)" = 000 ] && ok "web: the token API stays on loopback, out of the LAN's reach" || bad "token API reachable from the LAN"

# Router mode off and on again from the web page (the Devices page's switch).
J='Content-Type: application/json'
DEV curl -s -m 8 -b "$T/jar" -H "$J" -X POST -d '{"enabled":false}' $W/v1/gateway | grep -q '"summary_code":"gateway.off"' && ok "web: router mode turned off from the LAN device" || bad "web: router mode off"
sleep 2
[ "$(get 203.0.113.5)" != 200 ] && ok "router mode off: the LAN device is no longer captured" || bad "still captured with router mode off"
DEV curl -s -m 8 -b "$T/jar" $W/v1/lan | grep -q '"enabled":false' && ok "web: /v1/lan shows router mode off" || bad "web: /v1/lan state"
DEV curl -s -m 8 -b "$T/jar" -H "$J" -X POST -d '{"enabled":true}' $W/v1/gateway | grep -q '"summary_code":"gateway.on"' && ok "web: router mode turned on again" || bad "web: router mode on"
sleep 2
[ "$(get 203.0.113.5)" = 200 ] && ok "router mode on: captured again" || bad "not captured after turning router mode on"
DEV curl -s -m 8 -b "$T/jar" $W/v1/devices | grep -q '"ip":"192.168.77.2"' && ok "Devices lists the LAN device (TUN traffic counts in router mode)" || bad "LAN device missing from Devices"

# A device left alone by MAC address.
profile ", exclude_mac: [\"$DEVMAC\"]"
L profile set --file "$T/profile.yaml" | grep -q '"applied": true' || bad "profile set (exclude_mac)"
sleep 2
if [ "$(get 203.0.113.5)" != 200 ]; then ok "exclude_mac: that device connects directly, so it no longer reaches the test address"; else
	bad "excluded device ($DEVMAC) still captured (see exclude-*.txt)"
	L profile compile > "$T/exclude-config.json" 2>&1; nft list ruleset > "$T/exclude-nft.txt" 2>&1
	sleep 1; L request list > "$T/exclude-reqs.json" 2>&1; ip neigh > "$T/exclude-neigh.txt" 2>&1
fi
profile ""
L profile set --file "$T/profile.yaml" | grep -q '"applied": true' || bad "profile set (no exclude_mac)"
sleep 2
[ "$(get 203.0.113.5)" = 200 ] && ok "removed from exclude_mac: captured again" || bad "not captured again"

L core stop > /dev/null 2>&1; sleep 1
nft list tables 2> /dev/null | grep -q sing-box && bad "nftables table left after stop" || ok "after stop: the nftables table is gone"
[ "$(rules)" = "$BEFORE" ] && ok "after stop: routing rules are as before" || { bad "routing rules left"; rules | grep -v -x -F "$BEFORE"; }
[ "$(get 203.0.113.5)" != 200 ] && ok "after stop: nothing is captured" || bad "still captured after stop"

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] && [ "$pass" -gt 0 ] || exit 1
