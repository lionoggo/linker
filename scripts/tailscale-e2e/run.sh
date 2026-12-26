#!/bin/sh
# Embedded tailnet end to end: Headscale, a plain Tailscale peer and
# Linker, each in a container on a private Docker network. Phase 1 runs
# the compiler's output on the embedded core; phase 2 the daemon (login,
# exit node, Taildrop, logout); phase 3 enhanced mode (the Linker Helper as
# root, a TUN interface); phase 4 forced DERP (direct UDP refused, the
# relay's node given by host name only; every scenario with its own
# coordination server and peer). See README.md.
# TAILNET_E2E_ONLY_DERP=1 runs phase 4 alone; TAILNET_E2E_DERP_ONLY (ABC)
# picks the scenarios.
set -eu

HS_IMAGE=${HS_IMAGE:-ghcr.io/juanfont/headscale:0.26.1}
TS_IMAGE=${TS_IMAGE:-ghcr.io/tailscale/tailscale:stable}
BASE_IMAGE=${BASE_IMAGE:-$TS_IMAGE}
TAGS=${TAGS:-with_gvisor,with_quic,with_utls,with_wireguard,with_clash_api,with_dhcp,with_tailscale,with_xhttp}

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=${TAILNET_E2E_DIR:-$(mktemp -d)}
mkdir -p "$work/hs" "$work/shared" "$work/shared2"
# Public images only: pull anonymously, whatever registry logins the
# machine's docker configuration holds (DOCKER_HOST keeps the engine).
if [ -z "${TAILNET_E2E_KEEP_DOCKER_CONFIG:-}" ]; then
	export DOCKER_HOST=${DOCKER_HOST:-$(docker context inspect -f '{{.Endpoints.docker.Host}}')}
	mkdir -p "$work/docker-config"
	echo '{}' >"$work/docker-config/config.json"
	export DOCKER_CONFIG=$work/docker-config
fi
name=linker-tse2e-$$
pass=0 fail=0
# TAILNET_E2E_ONLY_DERP=1 skips phases 1-3 and runs the forced-DERP
# phase alone (the containers it needs are set up either way).
only_derp=${TAILNET_E2E_ONLY_DERP:-0}
# TAILNET_E2E_ONLY_ROUTES=1 runs phase 5 (routes) alone.
only_routes=${TAILNET_E2E_ONLY_ROUTES:-0}
derp_only=${TAILNET_E2E_DERP_ONLY:-ABC}
if [ "$only_routes" = 1 ]; then only_derp=1 derp_only=none; fi
# send_file HOST LOG [PEER]: the peer sends a file to HOST, retrying for at most
# about 100 seconds (each attempt bounded too: a node that never answers
# would otherwise keep "tailscale file cp" waiting). PEER is the container
# that sends (default: the peer of phases 1-3).
send_file() {
	docker exec "${3:-$name-peer}" sh -c 'printf from-peer >/tmp/hello.txt
end=$(($(date +%s) + 100))
while [ "$(date +%s)" -lt "$end" ]; do
	timeout 20 tailscale --socket=/tmp/ts.sock file cp /tmp/hello.txt "$1:" && exit 0
	sleep 2
done
exit 1' _ "$1" >"$2" 2>&1 || true
}
check() { # check NAME COMMAND...: one PASS/FAIL line
	n=$1
	shift
	if "$@"; then echo "PASS $n"; pass=$((pass + 1)); else echo "FAIL $n"; fail=$((fail + 1)); fi
}
cleanup() {
	for c in hs peer linker daemon outside enh \
		hsA hsB hsC peerA peerB peerC derpproxyA derpproxyB derpproxyC derpA derpB derpC \
		hs5 peer5 router5 linker5 lanB lanL1 lanL2; do
		docker logs "$name-$c" >"$work/$c.log" 2>&1 || true
	done
	docker cp "$name-enh:/shared/." "$work/shared3" >/dev/null 2>&1 || true
	docker rm -f "$name-hs" "$name-peer" "$name-linker" "$name-daemon" "$name-outside" "$name-enh" \
		"$name-hsA" "$name-hsB" "$name-hsC" "$name-peerA" "$name-peerB" "$name-peerC" \
		"$name-derpproxyA" "$name-derpproxyB" "$name-derpproxyC" "$name-derpA" "$name-derpB" "$name-derpC" \
		"$name-hs5" "$name-peer5" "$name-router5" "$name-linker5" "$name-lanB" "$name-lanL1" "$name-lanL2" >/dev/null 2>&1 || true
	docker volume rm "$name-shared3" "$name-shared4A" "$name-shared4B" "$name-shared4C" >/dev/null 2>&1 || true
	docker network rm "$name" "$name-out" "$name-5" "$name-lanB" "$name-lanL" >/dev/null 2>&1 || true
	echo "logs: $work"
}
trap cleanup EXIT

case $(docker info --format '{{.Architecture}}') in
aarch64 | arm64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) echo "unsupported Docker architecture" >&2; exit 2 ;;
esac
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -tags "$TAGS" -o "$work/singbox.test" ./internal/core/singbox)
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -tags "$TAGS" -o "$work/integration.test" ./internal/integration)
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$work/peerhttp" ./scripts/tailscale-e2e/peerhttp)
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$work/derpproxy" ./scripts/tailscale-e2e/derpproxy)
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags "$TAGS" -o "$work/linker" ./cmd/linker)
mkdir -p "$work/shared3"
cp "$here/headscale.yaml" "$work/hs/config.yaml"

# Fixed subnets: Docker's default pool hands out 172.19.0.0/16, which
# overlaps Linker's TUN address (172.19.0.1/30, compile.TUNIPv4Address) in
# phase 3: Headscale and the peer would get addresses routed into the
# TUN interface (or its broadcast address), and enhanced mode could not
# reach either.
SUBNET=${TAILNET_E2E_SUBNET:-10.203.0.0/24}
SUBNET_OUT=${TAILNET_E2E_SUBNET_OUT:-10.204.0.0/24}
docker network create --subnet "$SUBNET" "$name" >/dev/null
if [ "$only_derp" != 1 ]; then
# "Outside": a host on another network only the peer is on, so Linker
# reaches it only with the peer as exit node.
docker network create --subnet "$SUBNET_OUT" "$name-out" >/dev/null
docker run -d --name "$name-outside" --network "$name-out" -v "$work/peerhttp:/peerhttp:ro" --entrypoint /peerhttp "$BASE_IMAGE" outside >/dev/null
outside_ip=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$name-out\").IPAddress}}" "$name-outside")
docker run -d --name "$name-hs" --network "$name" --network-alias hs -v "$work/hs:/etc/headscale" "$HS_IMAGE" serve >/dev/null
hs() { docker exec "$name-hs" headscale "$@"; }
for _ in $(seq 1 30); do hs users list >/dev/null 2>&1 && break; sleep 1; done
hs users create e2e >/dev/null
user=$(hs users list -o json | sed -n 's/.*"id": *\([0-9]*\).*/\1/p' | head -n 1)
key=$(hs preauthkeys create --user "$user" --reusable --expiration 1h -o json | sed -n 's/.*"key": *"\([^"]*\)".*/\1/p' | head -n 1)
[ -n "$key" ] || { echo "no pre-auth key" >&2; exit 2; }

docker run -d --name "$name-peer" --network "$name" -v "$work/peerhttp:/peerhttp:ro" --entrypoint sh "$TS_IMAGE" -c \
	"tailscaled --tun=userspace-networking --statedir=/tmp/ts --socket=/tmp/ts.sock & /peerhttp & sleep 2; tailscale --socket=/tmp/ts.sock up --login-server=http://hs:8080 --authkey=$key --hostname=peer --advertise-exit-node && sleep 3600" >/dev/null
docker network connect "$name-out" "$name-peer"
ts() { docker exec "$name-peer" tailscale --socket=/tmp/ts.sock "$@"; }
peer_ip=
for _ in $(seq 1 60); do peer_ip=$(ts ip -4 2>/dev/null || true); [ -n "$peer_ip" ] && break; sleep 1; done
[ -n "$peer_ip" ] || { echo "peer did not join" >&2; exit 2; }
echo "$peer_ip" >"$work/shared/peer-ip"
fi

if [ "$only_derp" != 1 ]; then

docker run -d --name "$name-linker" --network "$name" -v "$work/shared:/shared" -v "$work/singbox.test:/singbox.test:ro" \
	-e LINKER_TAILNET_E2E=/shared -e LINKER_TAILNET_CONTROL=http://hs:8080 -e LINKER_TAILNET_AUTHKEY="$key" \
	-e LINKER_TAILNET_PEER=peer.tn.test --entrypoint /singbox.test "$BASE_IMAGE" -test.run '^TestTailnetEndToEnd$' -test.v >/dev/null
for _ in $(seq 1 180); do
	[ -e "$work/shared/ready" ] && break
	[ "$(docker inspect -f '{{.State.Running}}' "$name-linker")" = true ] || break
	sleep 1
done
check "outbound by address and MagicDNS name" test -e "$work/shared/ready"

nc_get() { # nc_get PORT: an HTTP GET from the peer to Linker's node
	# (stdin stays open a moment: nc stops when it ends, before the answer)
	docker exec "$name-peer" sh -c "(printf 'GET / HTTP/1.0\r\n\r\n'; sleep 3) | timeout 10 tailscale --socket=/tmp/ts.sock nc linker $1" 2>/dev/null || true
}
if [ -e "$work/shared/ready" ]; then
	check "peer reaches an allow_local_ports service" sh -c "printf '%s' \"\$1\" | grep -q allowed" _ "$(nc_get 18080)"
	check "peer refused on another loopback port" sh -c "! printf '%s' \"\$1\" | grep -q private" _ "$(nc_get 18081)"
	check "peer refused on Linker's proxy port" sh -c "! printf '%s' \"\$1\" | grep -q 'HTTP/'" _ "$(nc_get 17890)"
fi
touch "$work/shared/done"
code=$(docker wait "$name-linker")
check "embedded core test passed" test "$code" = 0

# Phase 2: the daemon. The peer offers to be an exit node; Headscale
# approves its default routes.
hs nodes list -o json >"$work/nodes.json"
peer_id=$(python3 -c 'import json,sys
for n in json.load(open(sys.argv[1])):
    if "peer" in (n.get("given_name"), n.get("name")): print(n["id"]); break' "$work/nodes.json")
[ -n "$peer_id" ] || { echo "peer not in Headscale's node list" >&2; exit 2; }
hs nodes approve-routes --identifier "$peer_id" --routes 0.0.0.0/0,::/0 >/dev/null
# Phase 1's node (offline now) would keep the name "linker".
linker_id=$(python3 -c 'import json,sys
for n in json.load(open(sys.argv[1])):
    if "linker" in (n.get("given_name"), n.get("name")): print(n["id"]); break' "$work/nodes.json")
[ -z "$linker_id" ] || hs nodes delete --identifier "$linker_id" --force >/dev/null
docker run -d --name "$name-daemon" --network "$name" -v "$work/shared2:/shared" -v "$work/integration.test:/integration.test:ro" \
	-e LINKER_TAILNET_DAEMON_E2E=/shared -e LINKER_TAILNET_CONTROL=http://hs:8080 -e LINKER_TAILNET_AUTHKEY="$key" \
	-e LINKER_TAILNET_OUTSIDE="http://$outside_ip:8000" -e LINKER_SECRETS=file \
	--entrypoint /integration.test "$BASE_IMAGE" -test.run '^TestTailnetDaemonEndToEnd$' -test.v -test.timeout 15m >/dev/null
sent=
end=$(($(date +%s) + 1200))
while [ "$(date +%s)" -lt "$end" ]; do
	[ "$(docker inspect -f '{{.State.Running}}' "$name-daemon")" = true ] || break
	if [ -e "$work/shared2/want-file" ] && [ ! -e "$work/shared2/want-file.done" ]; then
		# Right after a restart the peer may still see the old Taildrop port
		# (it changes with each start): try for a minute.
		send_file linker "$work/file-cp.log"
		touch "$work/shared2/want-file.done"
	fi
	if [ -e "$work/shared2/sent-file" ] && [ -z "$sent" ]; then
		sent=$(docker exec "$name-peer" sh -c 'mkdir -p /tmp/in && timeout 60 tailscale --socket=/tmp/ts.sock file get --wait /tmp/in >/dev/null 2>&1; cat /tmp/in/linker.txt' 2>/dev/null || true)
		[ -n "$sent" ] || sent=none
		touch "$work/shared2/done"
	fi
	sleep 1
done
code=$(docker wait "$name-daemon")
[ -e "$work/shared2/results" ] && cat "$work/shared2/results" # INFO lines are not counted
n=$(grep -c '^PASS' "$work/shared2/results" 2>/dev/null || true)
pass=$((pass + ${n:-0}))
n=$(grep -c '^FAIL' "$work/shared2/results" 2>/dev/null || true)
fail=$((fail + ${n:-0}))
check "the peer received the file Linker sent" test "$sent" = from-linker
check "daemon test passed" test "$code" = 0

# Phase 3: enhanced mode. The Helper runs as root and the test as its
# owner, in a container with a TUN device; the control server by address
# (the system resolver there points into the TUN interface).
hs_ip=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$name\").IPAddress}}" "$name-hs")
docker volume create "$name-shared3" >/dev/null
docker run -d --name "$name-enh" --network "$name" --cap-add NET_ADMIN --device /dev/net/tun \
	--sysctl net.ipv4.ping_group_range="0 2147483647" \
	-v "$name-shared3:/shared" -v "$work/linker:/linker:ro" -v "$work/integration.test:/integration.test:ro" -v "$here/enhanced.sh:/enhanced.sh:ro" \
	-e LINKER_TAILNET_CONTROL="http://$hs_ip:8080" -e LINKER_TAILNET_AUTHKEY="$key" \
	--entrypoint sh "$BASE_IMAGE" /enhanced.sh >/dev/null
ex() { docker exec "$name-enh" "$@" 2>/dev/null; }
sent= counted=
end=$(($(date +%s) + 1200))
while [ "$(date +%s)" -lt "$end" ]; do
	[ "$(docker inspect -f '{{.State.Running}}' "$name-enh")" = true ] || break
	if ex test -e /shared/want-file && ! ex test -e /shared/want-file.done; then
		send_file linker-enh "$work/file-cp3.log"
		ex touch /shared/want-file.done
	fi
	if ex test -e /shared/sent-file && [ -z "$sent" ]; then
		sent=$(docker exec "$name-peer" sh -c 'rm -rf /tmp/in3; mkdir -p /tmp/in3 && timeout 60 tailscale --socket=/tmp/ts.sock file get --wait /tmp/in3 >/dev/null 2>&1; cat /tmp/in3/linker.txt' 2>/dev/null || true)
		[ -n "$sent" ] || sent=none
		ex touch /shared/got-file
	fi
	if ex test -e /shared/count-nodes && [ -z "$counted" ]; then
		hs nodes list -o json >"$work/nodes3.json"
		counted=$(python3 -c 'import json,sys
print(sum(1 for n in json.load(open(sys.argv[1])) if "linker-enh" in (n.get("given_name"), n.get("name"))))' "$work/nodes3.json")
		ex touch /shared/done
	fi
	sleep 1
done
# The test has its own deadlines; past ours, stop the container.
[ "$(docker inspect -f '{{.State.Running}}' "$name-enh")" != true ] || docker stop -t 5 "$name-enh" >/dev/null
docker wait "$name-enh" >/dev/null
docker cp "$name-enh:/shared/." "$work/shared3" >/dev/null
# results: the test's (as the user); results.root: enhanced.sh's own checks.
for f in results results.root; do
	[ -e "$work/shared3/$f" ] || continue
	cat "$work/shared3/$f"
	n=$(grep -c '^PASS' "$work/shared3/$f" || true)
	pass=$((pass + ${n:-0}))
	n=$(grep -c '^FAIL' "$work/shared3/$f" || true)
	fail=$((fail + ${n:-0}))
done
check "enhanced: the peer received the file Linker sent" test "$sent" = from-linker
check "enhanced: one node in Headscale across mode switches" test "$counted" = 1
check "enhanced test passed" test "$(cat "$work/shared3/code" 2>/dev/null)" = 0

fi

# Phase 4: forced DERP. Inside its container the Helper drops every UDP
# packet on eth0, so WireGuard's direct path and STUN are gone and the only
# way to the peer is the relay; the coordination server's DERP map gives
# the relay's node by host name only (no IPv4/IPv6). Headscale's embedded
# relay shares the plain-HTTP control port, which a DERP client cannot use
# (it always speaks TLS), so a small TLS proxy in the coordination
# server's network namespace fronts it on :8443.
#
# Every scenario gets its own coordination server, peer and Linker
# container on a fresh Headscale database: nothing is restarted in between,
# so the peer's netmap and its control-plane presence stay healthy (a
# coordination server restarted for a new DERP map left the peer without
# peers, whether or not the peer itself was restarted).
# Phases 1-3 are over by now; their containers would answer to the same
# "hs" name on this network.
docker rm -f "$name-hs" "$name-peer" "$name-linker" "$name-daemon" "$name-enh" >/dev/null 2>&1 || true

derp_scenario() { # derp_scenario LETTER DERP_NAME STUB
	letter=$1
	derp_name=$2
	stub=$3
	hs4=$name-hs$letter
	peer4=$name-peer$letter
	proxy4=$name-derpproxy$letter
	c=$name-derp$letter
	node=linker-derp-$(echo "$letter" | tr 'A-Z' 'a-z')
	vol=$name-shared4$letter
	dir=$work/shared4$letter
	hsdir=$work/hs$letter
	mkdir -p "$dir" "$hsdir"
	# The DERP map: one region, one node, host name only.
	cat >"$hsdir/derp.yaml" <<EOF
regions:
  999:
    regionid: 999
    regioncode: e2e
    regionname: e2e
    nodes:
      - name: e2e
        regionid: 999
        hostname: $derp_name
        derpport: 8443
        stunport: -1
        insecurefortests: true
EOF
	# A coordination server of its own, with the embedded region replaced
	# by the map above.
	cat >"$hsdir/config.yaml" <<EOF
server_url: http://hs:8080
listen_addr: 0.0.0.0:8080
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
noise:
  private_key_path: /etc/headscale/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
  allocation: sequential
derp:
  server:
    enabled: true
    region_id: 999
    region_code: e2e
    region_name: e2e
    stun_listen_addr: 0.0.0.0:3478
    private_key_path: /etc/headscale/derp_server_private.key
    automatically_add_embedded_derp_region: false
  urls: []
  paths:
    - /etc/headscale/derp.yaml
  auto_update_enabled: false
  update_frequency: 24h
disable_check_updates: true
ephemeral_node_inactivity_timeout: 30m
database:
  type: sqlite
  sqlite:
    path: /etc/headscale/db.sqlite
log:
  level: info
dns:
  magic_dns: true
  base_domain: tn.test
  override_local_dns: false
  nameservers:
    global: []
taildrop:
  enabled: true
unix_socket: /tmp/headscale.sock
unix_socket_permission: "0770"
EOF
	# The coordination server of this scenario, with its own user and key.
	# "derp" is a second name for the same container: scenario B gives the
	# relay's node a name that is not the control server's.
	docker run -d --name "$hs4" --network "$name" --network-alias hs --network-alias derp -v "$hsdir:/etc/headscale" "$HS_IMAGE" serve >/dev/null
	hs4c() { docker exec "$hs4" headscale "$@"; }
	for _ in $(seq 1 30); do hs4c users list >/dev/null 2>&1 && break; sleep 1; done
	hs4c users create e2e >/dev/null
	user4=$(hs4c users list -o json | sed -n 's/.*"id": *\([0-9]*\).*/\1/p' | head -n 1)
	key4=$(hs4c preauthkeys create --user "$user4" --reusable --expiration 1h -o json | sed -n 's/.*"key": *"\([^"]*\)".*/\1/p' | head -n 1)
	[ -n "$key4" ] || { echo "no pre-auth key for scenario $letter" >&2; exit 2; }
	hs_ip=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$name\").IPAddress}}" "$hs4")
	# The TLS front end lives in the coordination server's network namespace.
	docker run -d --name "$proxy4" --network "container:$hs4" -v "$work/derpproxy:/derpproxy:ro" \
		--entrypoint /derpproxy "$BASE_IMAGE" 8443 127.0.0.1 8080 >/dev/null
	# A peer of its own, which reads this scenario's map from the start.
	docker run -d --name "$peer4" --network "$name" -v "$work/peerhttp:/peerhttp:ro" --entrypoint sh "$TS_IMAGE" -c \
		"tailscaled --tun=userspace-networking --statedir=/tmp/ts --socket=/tmp/ts.sock & /peerhttp & sleep 2; tailscale --socket=/tmp/ts.sock up --login-server=http://hs:8080 --authkey=$key4 --hostname=peer && sleep 3600" >/dev/null
	ts4() { docker exec "$peer4" tailscale --socket=/tmp/ts.sock "$@"; }
	peer_ip=
	for _ in $(seq 1 60); do peer_ip=$(ts4 ip -4 2>/dev/null || true); [ -n "$peer_ip" ] && break; sleep 1; done
	[ -n "$peer_ip" ] || { echo "scenario $letter: the peer did not join" >&2; exit 2; }
	docker volume create "$vol" >/dev/null
	docker run -d --name "$c" --network "$name" --cap-add NET_ADMIN --device /dev/net/tun \
		--sysctl net.ipv4.ping_group_range="0 2147483647" \
		-v "$vol:/shared" -v "$work/linker:/linker:ro" -v "$work/integration.test:/integration.test:ro" -v "$here/derp.sh:/derp.sh:ro" \
		-e LINKER_TAILNET_CONTROL="http://$hs_ip:8080" -e LINKER_TAILNET_AUTHKEY="$key4" \
		-e LINKER_TAILNET_DERP_HOSTNAME="$node" -e LINKER_TAILNET_DERP_STUB="$stub" \
		--entrypoint sh "$BASE_IMAGE" /derp.sh >/dev/null
	ex4() { docker exec "$c" "$@" 2>/dev/null; }
	sent= peer_done= relay= curaddr= relay2= curaddr2= nc=
	end=$(($(date +%s) + 1200))
	while [ "$(date +%s)" -lt "$end" ]; do
		[ "$(docker inspect -f '{{.State.Running}}' "$c")" = true ] || break
		if [ -z "$peer_done" ] && ex4 test -e /shared/derp-ready; then
			# The peer needs a moment to notice the relay path before
			# it answers a new connection.
			sleep 5
			ts4 status --json >"$dir/peer-status.json" 2>/dev/null || true
			relay=$(python3 -c 'import json,sys
for p in json.load(open(sys.argv[1])).get("Peer", {}).values():
    if p.get("HostName") == sys.argv[2]:
        print(p.get("Relay") or ""); break' "$dir/peer-status.json" "$node" 2>/dev/null || true)
			curaddr=$(python3 -c 'import json,sys
for p in json.load(open(sys.argv[1])).get("Peer", {}).values():
    if p.get("HostName") == sys.argv[2]:
        print(p.get("CurAddr") or ""); break' "$dir/peer-status.json" "$node" 2>/dev/null || true)
			nc=
			for _ in $(seq 1 20); do
				nc=$(docker exec "$peer4" sh -c "(printf 'GET / HTTP/1.0\r\n\r\n'; sleep 3) | timeout 20 tailscale --socket=/tmp/ts.sock nc $node 18080" 2>/dev/null || true)
				case "$nc" in *allowed*) break ;; esac
				sleep 2
			done
			ex4 ss -tnp >"$dir/ss.txt" 2>/dev/null || true
			peer_done=1
			ex4 touch /shared/peer-done
		fi
		if ex4 test -e /shared/want-file && ! ex4 test -e /shared/want-file.done; then
			send_file "$node" "$dir/file-cp.log" "$peer4"
			ex4 touch /shared/want-file.done
		fi
		if ex4 test -e /shared/sent-file && [ -z "$sent" ]; then
			sent=$(docker exec "$peer4" sh -c 'rm -rf /tmp/in4; mkdir -p /tmp/in4 && timeout 60 tailscale --socket=/tmp/ts.sock file get --wait /tmp/in4 >/dev/null 2>&1; cat /tmp/in4/linker.txt' 2>/dev/null || true)
			[ -n "$sent" ] || sent=none
			ex4 touch /shared/got-file
		fi
		sleep 1
	done
	[ "$(docker inspect -f '{{.State.Running}}' "$c")" != true ] || docker stop -t 5 "$c" >/dev/null
	docker wait "$c" >/dev/null
	docker cp "$c:/shared/." "$dir" >/dev/null 2>&1 || true
	# After the Taildrop exchange the peer has sent to Linker over the
	# relay, so its status names the region it used.
	ts4 status --json >"$dir/peer-status-end.json" 2>/dev/null || true
	relay2=$(python3 -c 'import json,sys
for p in json.load(open(sys.argv[1])).get("Peer", {}).values():
    if p.get("HostName") == sys.argv[2]:
        print(p.get("Relay") or ""); break' "$dir/peer-status-end.json" "$node" 2>/dev/null || true)
	curaddr2=$(python3 -c 'import json,sys
for p in json.load(open(sys.argv[1])).get("Peer", {}).values():
    if p.get("HostName") == sys.argv[2]:
        print(p.get("CurAddr") or ""); break' "$dir/peer-status-end.json" "$node" 2>/dev/null || true)
	[ -e "$dir/results" ] && cat "$dir/results"
	n=$(grep -c '^PASS' "$dir/results" 2>/dev/null || true)
	pass=$((pass + ${n:-0}))
	n=$(grep -c '^FAIL' "$dir/results" 2>/dev/null || true)
	fail=$((fail + ${n:-0}))
	label="derp $letter ($derp_name)"
	check "$label: the peer reaches Linker through the relay only" sh -c '[ -z "$1" ] && [ -z "$2" ] && { [ -n "$3" ] || [ -n "$4" ]; }' _ "$curaddr" "$curaddr2" "$relay" "$relay2"
	check "$label: the peer reaches the allowed local port" sh -c 'printf "%s" "$1" | grep -q allowed' _ "$nc"
	check "$label: the core dials the real relay address, never a fake one" sh -c 'grep -q "'"$hs_ip"':8443" "$1" && ! grep -q "198\.18\." "$1"' _ "$dir/ss.txt"
	check "$label: the relay's name takes the direct resolver, never fake IP" sh -c 'grep -q "process_path=.*route(dns-direct)" "$1" && ! grep -F "'"$derp_name"'." "$1" | grep -q "route(dns-fake"' _ "$dir/helper.log"
	check "$label: the peer received the file Linker sent" test "$sent" = from-linker
	check "$label: the test passed" test "$(cat "$dir/code" 2>/dev/null)" = 0
	docker rm -f "$c" "$peer4" "$proxy4" "$hs4" >/dev/null 2>&1 || true
	docker volume rm "$vol" >/dev/null 2>&1 || true
}
# A: the relay's name is the control server's own name (hs).
# B: the relay's name is another name for the same server (derp).
# C: like A, behind a stub resolver on loopback (systemd-resolved's
#    127.0.0.53): the core would otherwise see another process asking.
# TAILNET_E2E_DERP_ONLY (default ABC) picks the scenarios to run.
case "$derp_only" in *A*) derp_scenario A hs 0 ;; esac
case "$derp_only" in *B*) derp_scenario B derp 0 ;; esac
case "$derp_only" in *C*) derp_scenario C hs 1 ;; esac

# Phase 5: routes, on a fresh coordination server. router5 (a plain
# Tailscale node) offers the subnet lanB; Linker (linker5, the CLI daemon
# in normal mode) takes it with accept_routes, and offers its own subnet
# lanL and itself as exit node; peer5 uses lanL through Linker, where
# Linker's rules (a REJECT rule, a Devices route for peer5) apply to it.
if [ "${TAILNET_E2E_ONLY_DERP:-0}" != 1 ]; then
	. "$here/routes.sh"
fi
echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ]
