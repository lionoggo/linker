# Phase 5 of scripts/tailscale-e2e/run.sh (sourced; uses its name, work,
# check, HS_IMAGE, TS_IMAGE, BASE_IMAGE): routes through the tailnet.
#
#   lanB (10.205.0.0/24) -- router5 (Tailscale, offers lanB)
#   lanL (10.206.0.0/24) -- linker5 (Linker's CLI daemon, normal mode:
#                           accept_routes, offers lanL and itself as exit node)
#   peer5 (Tailscale, accepts routes)
#
# Checks: Linker reaches a host in a subnet another node offers; the peer
# sees Linker as an exit node and reaches a host behind it; Linker's rules
# apply to the peer's traffic (a REJECT rule, a Devices route for the peer).
# Exit-node traffic itself is not checked here (see README.md).

docker network create --subnet 10.207.0.0/24 "$name-5" >/dev/null
docker network create --subnet 10.205.0.0/24 "$name-lanB" >/dev/null
docker network create --subnet 10.206.0.0/24 "$name-lanL" >/dev/null
mkdir -p "$work/hs5" "$work/home5"
cp "$here/headscale.yaml" "$work/hs5/config.yaml"
docker run -d --name "$name-hs5" --network "$name-5" --network-alias hs -v "$work/hs5:/etc/headscale" "$HS_IMAGE" serve >/dev/null
hs5() { docker exec "$name-hs5" headscale "$@"; }
for _ in $(seq 1 30); do hs5 users list >/dev/null 2>&1 && break; sleep 1; done
hs5 users create e2e >/dev/null
user5=$(hs5 users list -o json | sed -n 's/.*"id": *\([0-9]*\).*/\1/p' | head -n 1)
key5=$(hs5 preauthkeys create --user "$user5" --reusable --expiration 1h -o json | sed -n 's/.*"key": *"\([^"]*\)".*/\1/p' | head -n 1)

# Hosts that answer their name on :8000: one behind the router, two behind Linker.
for h in lanB:lanB:10.205.0.10 lanL1:lanL:10.206.0.11 lanL2:lanL:10.206.0.12; do
	hn=${h%%:*} rest=${h#*:}
	docker run -d --name "$name-$hn" --network "$name-${rest%%:*}" --ip "${rest#*:}" \
		-v "$work/peerhttp:/peerhttp:ro" --entrypoint /peerhttp "$BASE_IMAGE" "$hn" >/dev/null
done

ts_node() { # ts_node NAME FLAGS: a plain Tailscale node on the phase's network
	docker run -d --name "$name-$1" --network "$name-5" --entrypoint sh "$TS_IMAGE" -c \
		"tailscaled --tun=userspace-networking --statedir=/tmp/ts --socket=/tmp/ts.sock & sleep 2; tailscale --socket=/tmp/ts.sock up --login-server=http://hs:8080 --authkey=$key5 --hostname=$1 $2 && sleep 3600" >/dev/null
}
ts_node router5 "--advertise-routes=10.205.0.0/24 --accept-routes"
docker network connect --ip 10.205.0.2 "$name-lanB" "$name-router5"
ts_node peer5 --accept-routes
ts5() { c=$1; shift; docker exec "$name-$c" tailscale --socket=/tmp/ts.sock "$@"; }

cat >"$work/home5/profile.yaml" <<'EOF'
mode: rule
listen: 127.0.0.1:17890
dns:
  remote: []
  direct: [system]
tailscale:
  control_url: http://hs:8080
  hostname: linker5
  accept_routes: true
  advertise_routes: [10.206.0.0/24]
  advertise_exit_node: true
rules:
  - IP-CIDR,10.206.0.12/32,REJECT
  - MATCH,DIRECT
EOF
docker run -d --name "$name-linker5" --network "$name-5" -v "$work/home5:/home5" -v "$work/linker:/linker:ro" \
	-e LINKER_SECRETS=file --entrypoint /linker "$BASE_IMAGE" --home /home5 daemon run --no-updates >/dev/null
docker network connect --ip 10.206.0.2 "$name-lanL" "$name-linker5"
lk() { docker exec -e LINKER_SECRETS=file "$name-linker5" /linker --home /home5 "$@"; }
for _ in $(seq 1 30); do lk status >/dev/null 2>&1 && break; sleep 1; done
lk core start >"$work/linker5-start.log" 2>&1 || true
printf '%s' "$key5" | docker exec -i -e LINKER_SECRETS=file "$name-linker5" /linker --home /home5 tailscale login --auth-key-stdin >"$work/linker5-login.log" 2>&1 || true
joined=
for _ in $(seq 1 60); do
	if lk tailscale status 2>/dev/null | grep -q '"state": "Running"'; then joined=1; break; fi
	sleep 1
done
check "routes: Linker joins with routes on offer" test -n "$joined"

# Headscale offers routes only once approved.
node_id5() {
	hs5 nodes list -o json | python3 -c 'import json,sys
for n in json.load(sys.stdin):
    if sys.argv[1] in (n.get("given_name"), n.get("name")): print(n["id"]); break' "$1"
}
# approve NODE ROUTES: once the node is registered (it may still be
# joining), approve what it offers.
approve() {
	for _ in $(seq 1 60); do
		id=$(node_id5 "$1")
		[ -z "$id" ] || hs5 nodes approve-routes --identifier "$id" --routes "$2" >/dev/null 2>&1 || true
		# Approved once the first route shows twice on the node's row
		# (approved and available).
		if hs5 nodes list-routes 2>/dev/null | tr -d '\033' | sed 's/\[[0-9;]*m//g' | grep -w "$1" | grep -o "${2%%,*}" | sed -n 2p | grep -q .; then return 0; fi
		sleep 1
	done
	echo "could not approve $2 for $1" >&2
}
approve router5 10.205.0.0/24
approve linker5 10.206.0.0/24,0.0.0.0/0,::/0

# until SECONDS CMD...: retry CMD until it succeeds.
until_ok() {
	end=$(($(date +%s) + $1))
	shift
	while [ "$(date +%s)" -lt "$end" ]; do
		"$@" && return 0
		sleep 2
	done
	return 1
}
linker_gets() { # linker_gets URL WANT: through Linker's proxy port, inside its container
	lk_out=$(docker exec "$name-linker5" sh -c "http_proxy=http://127.0.0.1:17890 wget -qO- -T 5 '$1'" 2>/dev/null || true)
	[ "$lk_out" = "$2" ]
}
node_gets() { # node_gets NODE IP WANT: a Tailscale node asks a host for its name through the tailnet
	nd=$1
	shift
	p_out=$(docker exec "$name-$nd" sh -c "(printf 'GET / HTTP/1.0\r\n\r\n'; sleep 3) | timeout 10 tailscale --socket=/tmp/ts.sock nc $1 8000" 2>/dev/null || true)
	printf '%s' "$p_out" | grep -q "$2"
}
peer_gets() { node_gets peer5 "$@"; }
peer_refused() { ! peer_gets "$@"; }

check "routes: the peer reaches the host behind router5 (control)" until_ok 90 node_gets peer5 10.205.0.10 lanB
check "routes: Linker reaches a host in a subnet another node offers (accept_routes)" until_ok 90 linker_gets http://10.205.0.10:8000/ lanB
{
	echo "== wget through Linker =="; docker exec "$name-linker5" sh -c "http_proxy=http://127.0.0.1:17890 wget -O- -T 5 http://10.205.0.10:8000/" 2>&1 || true
	echo "== route explain =="; lk route explain --host 10.205.0.10 2>&1 || true
	echo "== Headscale's routes =="; hs5 nodes list-routes 2>&1 || true
	echo "== router5 =="; ts5 router5 status 2>&1 || true; ts5 router5 debug prefs 2>&1 | grep -iE "AdvertiseRoutes|RouteAll" || true
	echo "== peer5 =="; ts5 peer5 status --json 2>&1 | python3 -c 'import json,sys
for p in (json.load(sys.stdin).get("Peer") or {}).values(): print(p.get("HostName"), p.get("PrimaryRoutes"), p.get("AllowedIPs"))' || true
	echo "== Linker's recent log =="; lk log list --limit 80 2>&1 || true
} >"$work/linker5-accept.txt" 2>&1
offers_exit() {
	ts5 peer5 status --json | python3 -c 'import json,sys
for p in (json.load(sys.stdin).get("Peer") or {}).values():
    if p.get("HostName") == "linker5" and p.get("ExitNodeOption"): sys.exit(0)
sys.exit(1)'
}
check "routes: the peer sees Linker as an exit node (advertise_exit_node)" until_ok 60 offers_exit
check "routes: the peer reaches a host behind Linker (advertise_routes)" until_ok 90 peer_gets 10.206.0.11 lanL1
direct_l2=$(docker exec "$name-linker5" sh -c "wget -qO- -T 5 http://10.206.0.12:8000/" 2>/dev/null || true)
check "routes: Linker's container reaches lanL2 itself (control)" test "$direct_l2" = lanL2
check "routes: Linker's REJECT rule applies to the peer's traffic" peer_refused 10.206.0.12 lanL2

peer_ip5=$(ts5 peer5 ip -4 2>/dev/null | head -n 1)
listed() {
	lk device list | python3 -c 'import json,sys
d = json.load(sys.stdin)
sys.exit(0 if any(x.get("ip") == sys.argv[1] and x.get("source") == "tailnet" for x in d.get("devices") or []) else 1)' "$peer_ip5"
}
check "devices: the peer is listed as a tailnet device" until_ok 30 listed
lk device route --ip "$peer_ip5" --via reject >"$work/linker5-route.log" 2>&1 || true
# The route restarts the core: wait until another node (router5) gets
# through Linker again, so a refusal is the route's doing, not the restart.
check "devices: another node still gets through Linker (control)" until_ok 90 node_gets router5 10.206.0.11 lanL1
check "devices: a reject route for the peer stops its traffic through Linker" peer_refused 10.206.0.11 lanL1
lk device route --ip "$peer_ip5" --via direct >>"$work/linker5-route.log" 2>&1 || true
check "devices: with a direct route the peer gets through again" until_ok 90 peer_gets 10.206.0.11 lanL1
lk tailscale status >"$work/linker5-status.json" 2>&1 || true
for c in hs5 peer5 router5 linker5 lanB lanL1 lanL2; do docker logs "$name-$c" >"$work/$c.log" 2>&1 || true; done
docker rm -f "$name-linker5" "$name-peer5" "$name-router5" "$name-hs5" "$name-lanB" "$name-lanL1" "$name-lanL2" >/dev/null 2>&1 || true
