#!/bin/sh
# Phase 4 of scripts/tailscale-e2e, inside its container (root, with
# NET_ADMIN and /dev/net/tun): forced DERP. Direct UDP is dropped, so the
# only path to the peer is the relay, whose node the coordination server
# gives by host name only. The Linker Helper runs as root for user "me"
# (uid 1000), and TestTailnetForcedDERP runs as "me" against it.
set -u
label=dev.linker.helper.e2e
chmod 1777 /shared
adduser -D -u 1000 me 2>/dev/null || useradd -m -u 1000 me
# WireGuard's direct path and STUN are refused: only DERP over TCP is
# left. DNS to Docker's resolver stays on loopback and is not affected.
iptables -I OUTPUT -o eth0 -p udp -j DROP
iptables -I INPUT -i eth0 -p udp -j DROP
# The system resolver points into the TUN interface: enhanced mode
# answers the queries sent through it (Docker's own resolver is on
# loopback, which the interface does not see; the profile uses it).
if [ "${LINKER_TAILNET_DERP_STUB:-0}" = 1 ]; then
	# A stub resolver on loopback, like systemd-resolved's 127.0.0.53: it
	# forwards into the TUN, so the core sees another process asking.
	apk add --no-cache dnsmasq >/dev/null 2>&1
	dnsmasq --no-resolv --no-hosts --server=203.0.113.53 --listen-address=127.0.0.53 \
		--bind-interfaces --pid-file=/tmp/dnsmasq.pid
	echo "nameserver 127.0.0.53" >/etc/resolv.conf
else
	echo "nameserver 203.0.113.53" >/etc/resolv.conf
fi
/linker helper run --label "$label" --owner-uid 1000 --owner-home /home/me >/shared/helper.log 2>&1 &
for _ in $(seq 1 40); do [ -S "/run/$label.sock" ] && break; sleep 0.5; done
su me -s /bin/sh -c "cd /home/me && HOME=/home/me LINKER_CORE_LOG=debug LINKER_SECRETS=file LINKER_TAILNET_DERP_E2E=/shared \
LINKER_HELPER_SOCKET=/run/$label.sock LINKER_TAILNET_CONTROL='$LINKER_TAILNET_CONTROL' LINKER_TAILNET_AUTHKEY='$LINKER_TAILNET_AUTHKEY' \
LINKER_TAILNET_DERP_HOSTNAME='$LINKER_TAILNET_DERP_HOSTNAME' \
/integration.test -test.run '^TestTailnetForcedDERP\$' -test.v -test.timeout 15m" >/shared/test.log 2>&1
echo "$?" >/shared/code
