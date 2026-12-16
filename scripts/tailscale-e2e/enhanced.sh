#!/bin/sh
# Phase 3 of scripts/tailscale-e2e, inside its container (root, with
# NET_ADMIN and /dev/net/tun): the Linker Helper runs as root for user
# "me" (uid 1000), and TestTailnetEnhancedEndToEnd runs as "me" against it.
# Afterwards, as root, the Helper's own folders are checked.
set -u
label=dev.linker.helper.e2e
dir=/var/lib/$label
chmod 1777 /shared
adduser -D -u 1000 me 2>/dev/null || useradd -m -u 1000 me
/linker helper run --label "$label" --owner-uid 1000 --owner-home /home/me >/shared/helper.log 2>&1 &
for _ in $(seq 1 40); do [ -S "/run/$label.sock" ] && break; sleep 0.5; done
# The system resolver points into the TUN interface: on Linux, enhanced
# mode answers DNS queries sent through it (Docker's own resolver is on
# loopback, which the interface does not see; the profile uses it).
echo "nameserver 203.0.113.53" >/etc/resolv.conf
su me -s /bin/sh -c "cd /home/me && HOME=/home/me LINKER_SECRETS=file LINKER_TAILNET_ENHANCED_E2E=/shared \
LINKER_HELPER_SOCKET=/run/$label.sock LINKER_TAILNET_CONTROL='$LINKER_TAILNET_CONTROL' LINKER_TAILNET_AUTHKEY='$LINKER_TAILNET_AUTHKEY' \
/integration.test -test.run '^TestTailnetEnhancedEndToEnd\$' -test.v -test.timeout 15m" >/shared/test.log 2>&1
code=$?
# Root's own results file: /shared is world-writable and sticky, and with
# fs.protected_regular (on in most Linux kernels, Colima's included) even
# root may not open the test's "results", which belongs to "me", with
# O_CREAT, so ">>" to it fails.
result() { # result NAME CONDITION...
	n=$1
	shift
	if "$@"; then echo "PASS $n" >>/shared/results.root; else echo "FAIL $n" >>/shared/results.root; fi
}
tn=$dir/tailscale/1000/tailnet
result "root: the Helper keeps the node in its own folder, per user" test -s "$tn/state/tailscaled.state"
result "root: the Helper's folder is root's alone" sh -c "[ \"\$(stat -c %u:%a '$tn/state')\" = 0:700 ]"
result "root: nothing left in the Helper's Taildrop folder" sh -c "[ -z \"\$(find '$tn/taildrop' -type f ! -name '*.deleted' 2>/dev/null)\" ]"
result "root: the Helper never wrote into the user's folders" sh -c "[ -z \"\$(find /home/me -uid 0 2>/dev/null)\" ]"
echo "$code" >/shared/code
