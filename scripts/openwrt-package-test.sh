#!/bin/sh
# Installs the OpenWrt package in the official OpenWrt image, booted with
# procd (/sbin/init) and no network, and checks the service end to end:
#
#   sh scripts/openwrt-package-test.sh dist/linker_<v>_openwrt_amd64.ipk
#
# Needs Docker. The package must be built with OPENWRT_DEPENDS=libc: the
# container uses the host's kernel and has no kernel module packages.
# OPENWRT_WRONG_ARCH_IPK, a package (in the same folder) whose binary
# cannot run here, checks that postinst refuses it.
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 on a FAIL.
set -u
IPK=${1:?usage: scripts/openwrt-package-test.sh <ipk>}
IMAGE=${OPENWRT_IMAGE:-openwrt/rootfs:x86-64-24.10.4}
NAME=linker-openwrt-test-$$
[ -f "$IPK" ] || { echo "no package at $IPK" >&2; exit 2; }
command -v docker > /dev/null || { echo "needs docker" >&2; exit 2; }
DIR=$(cd "$(dirname "$IPK")" && pwd)
trap 'docker rm -f "$NAME" > /dev/null 2>&1' EXIT
docker run -d --name "$NAME" --privileged --network none -v "$DIR:/dist:ro" "$IMAGE" /sbin/init > /dev/null || exit 2
sleep 6
X() { docker exec "$NAME" sh -c "$1"; }
pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1"; fail=$((fail+1)); }
running() { X 'linker --home /etc/linker --json status 2>/dev/null' | grep -q '"running": true'; }

X 'pidof procd > /dev/null' || { echo "procd did not start" >&2; exit 2; }
X "opkg install /dist/$(basename "$IPK")" > /dev/null 2>&1 && ok "opkg install" || bad "opkg install"
sleep 5
X '/etc/init.d/linker enabled' && ok "service enabled at boot" || bad "not enabled"
X '/etc/init.d/linker running' && ok "service running under procd" || bad "not running"
X 'ls -ld /etc/linker | grep -q "^drwx------"' && ok "/etc/linker is private (700)" || bad "/etc/linker mode"
X 'tr "\0" "\n" < /proc/$(pidof linker)/environ | grep -q "^GOMEMLIMIT=[0-9]*MiB$"' && ok "GOMEMLIMIT set from the RAM" || bad "no GOMEMLIMIT"
# No network here: a profile that needs no downloads.
X 'printf "mode: rule\nlisten: 127.0.0.1:7890\ndns: {direct: [system], remote: []}\nrules:\n  - MATCH,DIRECT\n" > /etc/linker/profile.yaml; /etc/init.d/linker restart'
sleep 5
running && ok "after restart the core runs" || bad "core not running after restart"
X 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr br-lan:9099"' && ok "web page on the lan network's device by default (br-lan:9099)" || bad "web not on br-lan by default"
# No br-lan in this container: the page on loopback instead.
X 'printf "openwrt-test-pw\n" | linker --home /etc/linker web password > /dev/null; ls -l /etc/linker/web-password | grep -q "^-rw-------"' && ok "linker web password: stored, private (600)" || bad "web password file"
X 'uci set linker.main.lan_dns=1; uci set linker.main.web=127.0.0.1:9099; uci commit linker; /etc/init.d/linker restart'
sleep 5
X 'wget -q -O - http://127.0.0.1:9099/login' | grep -q '<title>Linker</title>' && ok "web: sign-in page served" || bad "web: no sign-in page"
X 'wget -q -O - http://127.0.0.1:9099/v1/web/state' | grep -q '"password_set":true' && ok "web: the daemon sees the password" || bad "web: password not seen"
X 'wget -q -O /dev/null http://127.0.0.1:9099/v1/status' && bad "web: API answered without signing in" || ok "web: API refuses a browser that has not signed in"
X 'wget -q -O - --header="Content-Type: application/json" --post-data="{\"password\":\"nope\"}" http://127.0.0.1:9099/v1/web/login' && bad "web: wrong password accepted" || ok "web: wrong password refused"
X 'wget -q -O - --header="Content-Type: application/json" --post-data="{\"password\":\"openwrt-test-pw\"}" http://127.0.0.1:9099/v1/web/login' | grep -q '"signed_in":true' && ok "web: right password signs in" || bad "web: right password refused"
X 'grep -q "^server=127.0.0.1#1053$" /tmp/dnsmasq*.d/linker.conf' && ok "lan_dns: dnsmasq forwards to Linker" || bad "no dnsmasq drop-in"
X '/etc/init.d/dnsmasq running' && ok "dnsmasq still runs" || bad "dnsmasq stopped"
X 'linker --home /etc/linker --json update check --force' | grep -q '"disabled": "this Linker is updated by its package manager"' && ok "no update checks: opkg updates this Linker" || bad "update checks not off"
# The daemon dies: dnsmasq goes back to its usual upstream at once (procd
# restarts the daemon after 5 seconds, and then the forwarding is back).
X 'kill -9 $(pidof linker)'
sleep 2
X 'ls /tmp/dnsmasq*.d/linker.conf > /dev/null 2>&1' && bad "dnsmasq still forwards to a dead Linker" || ok "daemon gone: dnsmasq forwarding removed"
X '/etc/init.d/dnsmasq running' && ok "dnsmasq runs on its own upstream" || bad "dnsmasq stopped"
sleep 8
running && ok "kill -9: procd restarts the daemon and the core runs again" || bad "core not back after kill -9"
X 'grep -q "^server=127.0.0.1#1053$" /tmp/dnsmasq*.d/linker.conf' && ok "daemon back: dnsmasq forwards to Linker again" || bad "forwarding not back"
X '/etc/init.d/linker stop'
sleep 2
X 'pidof linker > /dev/null' && bad "daemon still running after stop" || ok "stop: no daemon left"
X 'ls /tmp/dnsmasq*.d/linker.conf > /dev/null 2>&1' && bad "dnsmasq drop-in left after stop" || ok "stop: dnsmasq forwarding removed"
X '/etc/init.d/linker start'
sleep 5
running && ok "start again: the core runs" || bad "core not running after start"
X 'opkg remove linker' > /dev/null 2>&1
X '[ ! -e /usr/bin/linker ] && [ ! -e /etc/init.d/linker ] && ! ls /etc/rc.d | grep -q linker' && ok "opkg remove: files and boot links gone" || bad "files left after remove"
X 'pidof linker > /dev/null' && bad "daemon still running after remove" || ok "opkg remove: daemon stopped"

# A package for another CPU: opkg takes it ("Architecture: all"), postinst
# finds the binary cannot run and fails the install with what to get instead.
if [ -n "${OPENWRT_WRONG_ARCH_IPK:-}" ]; then
	out=$(X "opkg install /dist/$(basename "$OPENWRT_WRONG_ARCH_IPK") 2>&1")
	echo "$out" | grep -q "this package is for .* CPUs and cannot run on this device (x86_64)" && ok "wrong CPU: postinst says which package to get" || { bad "wrong CPU not reported"; echo "$out"; }
	X '/etc/init.d/linker enabled' && bad "wrong CPU: service enabled anyway" || ok "wrong CPU: service not enabled"
	X 'opkg remove linker' > /dev/null 2>&1
fi

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] || exit 1
