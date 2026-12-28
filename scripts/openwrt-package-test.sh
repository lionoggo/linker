#!/bin/sh
# Installs the OpenWrt package in the official OpenWrt image, booted with
# procd (/sbin/init) on an internal network (eth0, as the LAN; nothing
# beyond it), and checks the service end to end:
#
#   sh scripts/openwrt-package-test.sh dist/linker_<v>_openwrt_amd64.ipk   (opkg, OpenWrt 24.10)
#   sh scripts/openwrt-package-test.sh dist/linker_<v>_openwrt_amd64.apk   (apk, OpenWrt 25.12)
#
# Needs Docker. The package must be built with OPENWRT_DEPENDS=libc: the
# container uses the host's kernel and has no kernel module packages.
# OPENWRT_IMAGE overrides the image picked for the package type.
# OPENWRT_WRONG_ARCH_PKG (or OPENWRT_WRONG_ARCH_IPK), a package of the same
# type (in the same folder) whose binary cannot run here, checks that
# postinst refuses it.
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 on a FAIL.
set -u
PKG=${1:?usage: scripts/openwrt-package-test.sh <ipk or apk>}
WRONG=${OPENWRT_WRONG_ARCH_PKG:-${OPENWRT_WRONG_ARCH_IPK:-}}
case "$PKG" in
*.ipk)
	IMAGE=${OPENWRT_IMAGE:-openwrt/rootfs:x86-64-24.10.4}
	PM=opkg
	INSTALL="opkg install"
	REMOVE="opkg remove linker"
	HINT="opkg remove linker" ;;
*.apk)
	# Local packages are unsigned: --allow-untrusted, as for any package
	# not from OpenWrt's feeds. No network here: no feed index updates.
	IMAGE=${OPENWRT_IMAGE:-openwrt/rootfs:x86-64-25.12.6}
	PM=apk
	INSTALL="apk add --no-network --allow-untrusted"
	REMOVE="apk del --no-network linker"
	HINT="apk del linker" ;;
*) echo "not an .ipk or .apk: $PKG" >&2; exit 2 ;;
esac
NAME=linker-openwrt-test-$$
[ -f "$PKG" ] || { echo "no package at $PKG" >&2; exit 2; }
command -v docker > /dev/null || { echo "needs docker" >&2; exit 2; }
DIR=$(cd "$(dirname "$PKG")" && pwd)
echo "# $PM: $(basename "$PKG") in $IMAGE"
trap 'docker rm -f "$NAME" > /dev/null 2>&1; docker network rm "$NAME" > /dev/null 2>&1' EXIT
# An internal network: the container gets an eth0 to put the LAN on, and
# no way out.
docker network create --internal "$NAME" > /dev/null || exit 2
# /proc/kmsg is masked before procd starts. --privileged lifts Docker's
# usual mask on it, and OpenWrt's logd reads it: the host kernel's one log
# queue, shared with any reader on the host (rsyslog's imklog, say). When
# the host's reader takes a message first, logd blocks in that read until
# the next kernel message; the syslog socket fills, and procd, relaying a
# service's output to it, blocks too, and every ubus call to it hangs
# (seen on CI as "dnsmasq stopped" or a LAN that never came up). The
# container's own log (logread) is unaffected; it has no kernel messages.
docker run -d --name "$NAME" --privileged --network "$NAME" -v "$DIR:/dist:ro" "$IMAGE" /bin/sh -c 'mount --bind /dev/null /proc/kmsg && exec /sbin/init' > /dev/null || exit 2
# Every command in the container is bounded: a stuck procd or ubusd must
# fail the test, not hang the job (logread, for one, waits on ubus with
# no timeout of its own).
X() { timeout 60 docker exec "$NAME" sh -c "$1"; }
# A probe in a wait: bounded at 5 s. `ubus -t` bounds a call but not the
# connection: with ubusd stuck, ubus itself never returns.
probe() { timeout 5 docker exec "$NAME" sh -c "$1"; }
pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
# diag prints what tells a Linker fault from a stuck system daemon: each
# daemon's kernel state and the processes (from /proc, which needs no
# ubus), which of ubusd, procd, netifd and logd still answer on ubus, the
# system log when logd does, and the host kernel's last messages.
answers() {
	if probe "$2" > /dev/null 2>&1; then echo "| $1 answers on ubus"; else echo "| $1 does NOT answer on ubus"; fi
}
diag() {
	echo "--- diagnostics: $1"
	timeout 15 docker exec "$NAME" sh -c '
		for n in procd ubusd netifd rpcd logd dnsmasq linker; do
			for p in $(pidof $n); do
				echo "$n pid $p: $(sed -n "s/^State:[[:space:]]*//p" /proc/$p/status), wchan $(cat /proc/$p/wchan 2>/dev/null)"
			done
		done
		ps w' 2>&1 | sed 's/^/| /'
	answers ubusd 'ubus -t 2 list'
	answers procd 'ubus -t 2 call system board'
	answers netifd 'ubus -t 2 call network.interface.lan status'
	logd=$(answers logd "ubus -t 2 call log read '{\"lines\":1,\"stream\":false}'")
	echo "$logd"
	case "$logd" in
	*" answers "*) timeout 20 docker exec "$NAME" logread -l 60 2>&1 | sed 's/^/| /' ;;
	esac
	(sudo -n dmesg 2> /dev/null || dmesg 2> /dev/null) | tail -n 15 | sed 's/^/| host: /'
	# Who reads the host's /proc/kmsg (not the container's logd: it has
	# /dev/null there).
	sudo -n sh -c 'for f in /proc/[0-9]*/fd/*; do [ "$(readlink "$f")" = /proc/kmsg ] && [ ! -c "$f" ] || continue; p=${f#/proc/}; p=${p%%/*}; echo "$(cat /proc/$p/comm) (pid $p)"; done' 2> /dev/null | sort -u | sed 's/^/| host: \/proc\/kmsg read by /'
	echo "---"
}
# A FAIL counts; the first one prints the diagnostics. When procd no longer
# answers on ubus, every check after it would only time out: stop there.
bad() {
	echo "FAIL $1"; fail=$((fail+1))
	[ "$fail" = 1 ] || return 0
	diag "after the first FAIL"
	if ! probe 'ubus -t 3 call system board' > /dev/null 2>&1; then
		echo "procd does not answer on ubus: the remaining checks would only time out"
		echo "RESULT pass=$pass fail=$fail (stopped)"
		exit 1
	fi
}
# Waits up to $2 seconds (default 20) for the shell command $1 to succeed in
# the container, instead of sleeping for a fixed time: CI machines differ.
# Each try is a probe (5 s at most); ubus calls in $1 pass -t 3.
wait_for() {
	end=$(($(date +%s) + ${2:-20}))
	while :; do
		probe "$1" > /dev/null 2>&1 && return 0
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 1
	done
}
pid() { probe 'pidof linker' 2>/dev/null; }
# Waits for a daemon other than PID $1, the one before a restart ("" for
# any): the old one can still answer for a moment after `restart` returns.
new_daemon() {
	end=$(($(date +%s) + ${2:-20}))
	while :; do
		p=$(pid)
		[ -n "$p" ] && ! echo " $p " | grep -q " ${1:-none} " && return 0
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 1
	done
}
# ... and for its core to run.
core_up() { new_daemon "$1" "${2:-20}" && wait_for "linker --home /etc/linker --json status 2>/dev/null | grep -q '\"running\": true'" "${2:-20}"; }
# procd runs the linker instance (the daemon itself, not yet the core).
svc_up() { wait_for "ubus -t 3 call service list '{\"name\":\"$1\"}' | grep -q '\"running\": true'" "${2:-20}"; }
lan_up() { wait_for "ip addr show eth0 | grep -q 'inet $1/' && ubus -t 3 call network.interface.lan status | grep -q '\"up\": true'" "${2:-20}"; }

# procd's boot first: it logs "init complete" once the boot scripts have
# run, and netifd answers. Before that, the first-boot scripts may not have
# written /etc/config/network yet (uci set fails), and a network restart
# races S20network: the LAN never comes up, or procd and netifd get stuck
# and every ubus call times out (seen on CI with OpenWrt 25.12).
wait_for 'logread | grep -q "procd: - init complete -" && ubus -t 3 call network.interface.lan status' 60 || { echo "procd did not finish booting" >&2; diag "boot" >&2; exit 2; }
# The LAN on eth0 (as on a one-port x86 box: no bridge here), at OpenWrt's
# usual address.
X 'uci set network.lan.device=eth0; uci set network.lan.ipaddr=192.168.1.1/24; uci commit network; /etc/init.d/network restart'
lan_up 192.168.1.1 30 || { echo "the LAN did not come up on eth0" >&2; diag "LAN" >&2; exit 2; }
# The web page answers (sign-in page) on an address, within a few seconds.
web_on() { wait_for "wget -T 2 -q -O - http://$1:9099/login 2>/dev/null | grep -q '<title>Linker</title>'" 15; }
X "$INSTALL /dist/$(basename "$PKG")" > /dev/null 2>&1 && ok "$PM install" || bad "$PM install"
X '/etc/init.d/linker enabled' && ok "service enabled at boot" || bad "not enabled"
svc_up linker && X '/etc/init.d/linker running' && ok "service running under procd" || bad "not running"
X 'ls -ld /etc/linker | grep -q "^drwx------"' && ok "/etc/linker is private (700)" || bad "/etc/linker mode"
X 'tr "\0" "\n" < /proc/$(pidof linker)/environ | grep -q "^GOMEMLIMIT=[0-9]*MiB$"' && ok "GOMEMLIMIT set from the RAM" || bad "no GOMEMLIMIT"
# Nothing beyond the LAN here: a profile that needs no downloads.
old=$(pid)
X 'printf "mode: rule\nlisten: 127.0.0.1:7890\ndns: {direct: [system], remote: []}\nrules:\n  - MATCH,DIRECT\n" > /etc/linker/profile.yaml; /etc/init.d/linker restart'
core_up "$old" && ok "after restart the core runs" || bad "core not running after restart"
X 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr eth0:9099"' && ok "web page on the lan network's device by default (eth0:9099 here)" || bad "web not on the lan device by default"
web_on 192.168.1.1 && ok "web: the page answers on the LAN address" || bad "web: no page on the LAN address"
X 'ubus call luci.linker login_link' | tr -d ' \n\t' | grep -q '"hosts":\["192.168.1.1"' && ok "luci: the plugin lists the LAN address the page is on" || bad "luci: no LAN address listed"
# #317: the LAN address changes while Linker runs (a setup wizard, LuCI):
# the page moves with it.
X 'uci set network.lan.ipaddr=192.168.2.1/24; uci commit network; /etc/init.d/network restart'
lan_up 192.168.2.1 30 || bad "the LAN did not move to 192.168.2.1"
web_on 192.168.2.1 && ok "web: the page follows a new LAN address" || bad "web: the page stayed on the old LAN address"
X 'wget -T 2 -q -O /dev/null http://192.168.1.1:9099/login 2>/dev/null' && bad "web: still served on the old LAN address" || ok "web: the old LAN address let go"
# #317: Linker starts while the LAN is down (a boot): the device comes
# from UCI, and the page comes once the LAN is up.
old=$(pid)
X 'ifdown lan; sleep 1; /etc/init.d/linker restart'
new_daemon "$old" && wait_for 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr eth0:9099"' && ok "LAN down at start: the lan device from UCI (eth0)" || bad "LAN down at start: not the lan device"
X 'ifup lan'
web_on 192.168.2.1 && ok "LAN up later: the page answers on it" || bad "LAN up later: no page"
# Loopback for the rest: the page given as address:port.
X 'printf "openwrt-test-pw\n" | linker web password > /dev/null; ls -l /etc/linker/web-password | grep -q "^-rw-------"' && ok "linker web password (no --home): stored in /etc/linker, private (600)" || bad "web password file"
old=$(pid)
X 'uci set linker.main.lan_dns=1; uci set linker.main.web=127.0.0.1:9099; uci commit linker; /etc/init.d/linker restart'
core_up "$old" && wait_for 'wget -q -O /dev/null http://127.0.0.1:9099/login' || bad "web: the page did not come back on 127.0.0.1:9099"
X 'wget -q -O - http://127.0.0.1:9099/login' | grep -q '<title>Linker</title>' && ok "web: sign-in page served" || bad "web: no sign-in page"
X 'wget -q -O - http://127.0.0.1:9099/v1/web/state' | grep -q '"password_set":true' && ok "web: the daemon sees the password" || bad "web: password not seen"
X 'wget -q -O /dev/null http://127.0.0.1:9099/v1/status' && bad "web: API answered without signing in" || ok "web: API refuses a browser that has not signed in"
X 'wget -q -O - --header="Content-Type: application/json" --post-data="{\"password\":\"nope\"}" http://127.0.0.1:9099/v1/web/login' && bad "web: wrong password accepted" || ok "web: wrong password refused"
X 'wget -q -O - --header="Content-Type: application/json" --post-data="{\"password\":\"openwrt-test-pw\"}" http://127.0.0.1:9099/v1/web/login' | grep -q '"signed_in":true' && ok "web: right password signs in" || bad "web: right password refused"
# LuCI's Services > Linker: the menu, its ACL, the view, and the rpcd plugin
# that makes a one-time sign-in link (this image has rpcd, not LuCI).
X '[ "$(jsonfilter -i /usr/share/luci/menu.d/luci-app-linker.json -e "@[\"admin/services/linker\"].action.path")" = linker ] && [ -s /www/luci-static/resources/view/linker.js ]' && ok "luci: Services > Linker menu entry and view" || bad "luci: no menu entry or view"
X '[ "$(jsonfilter -i /usr/share/rpcd/acl.d/luci-app-linker.json -e "@[\"luci-app-linker\"].write.ubus[\"luci.linker\"][0]")" = login_link ] && [ -x /usr/libexec/rpcd/luci.linker ]' && ok "luci: ACL and rpcd plugin" || bad "luci: no ACL or rpcd plugin"
code=$(X 'ubus call luci.linker login_link' | sed -n 's/.*"code": "\([0-9a-f]*\)".*/\1/p')
X 'ubus call luci.linker login_link' | grep -q '"port": "9099"' && ok "luci: the plugin gives the web port" || bad "luci: no web port"
[ ${#code} = 64 ] && ok "luci: the plugin makes a sign-in code" || bad "luci: no sign-in code"
X "wget -q -O - --header='Content-Type: application/json' --post-data='{\"code\":\"$code\"}' http://127.0.0.1:9099/v1/web/login" | grep -q '"signed_in":true' && ok "web: the sign-in link signs in" || bad "web: sign-in link refused"
X "wget -q -O - --header='Content-Type: application/json' --post-data='{\"code\":\"$code\"}' http://127.0.0.1:9099/v1/web/login" && bad "web: a sign-in link worked twice" || ok "web: a sign-in link works once"
X 'wget -q -O - --header="Content-Type: application/json" --post-data="{}" http://127.0.0.1:9099/v1/web/login-link' && bad "web: the LAN address made a sign-in link" || ok "web: the LAN address cannot make sign-in links"
X 'uci set linker.main.web=off; ubus call luci.linker login_link; uci revert linker' | grep -q '"error": "web_off"' && ok "luci: web page off is reported" || bad "luci: web off not reported"
wait_for 'grep -q "^server=127.0.0.1#1053$" /tmp/dnsmasq*.d/linker.conf' && ok "lan_dns: dnsmasq forwards to Linker" || bad "no dnsmasq drop-in"
X '/etc/init.d/dnsmasq running' && ok "dnsmasq still runs" || bad "dnsmasq stopped"
X 'linker --home /etc/linker --json update check --force' | grep -q '"disabled": "this Linker is updated by its package manager"' && ok "no update checks: $PM updates this Linker" || bad "update checks not off"
# sysupgrade keeps the changed UCI settings (listed as the package's
# conffiles: opkg's status, or apk's /lib/apk/packages/linker.conffiles_static)
# and Linker's data (/lib/upgrade/keep.d/linker).
X 'sysupgrade -l | grep -qx /etc/config/linker && sysupgrade -l | grep -qx /etc/linker/profile.yaml' && ok "sysupgrade keeps /etc/config/linker and /etc/linker" || bad "sysupgrade would drop the settings or data"
# The daemon dies: dnsmasq goes back to its usual upstream at once (procd
# restarts the daemon after 5 seconds, and then the forwarding is back).
old=$(pid)
X "kill -9 $old"
sleep 2
X 'ls /tmp/dnsmasq*.d/linker.conf > /dev/null 2>&1' && bad "dnsmasq still forwards to a dead Linker" || ok "daemon gone: dnsmasq forwarding removed"
X '/etc/init.d/dnsmasq running' && ok "dnsmasq runs on its own upstream" || bad "dnsmasq stopped"
# procd waits 5 s (respawn timeout) before it starts the daemon again.
core_up "$old" 30 && ok "kill -9: procd restarts the daemon and the core runs again" || bad "core not back after kill -9"
wait_for 'grep -q "^server=127.0.0.1#1053$" /tmp/dnsmasq*.d/linker.conf' && ok "daemon back: dnsmasq forwards to Linker again" || bad "forwarding not back"
X '/etc/init.d/linker stop'
wait_for '! pidof linker' 10
X 'pidof linker > /dev/null' && bad "daemon still running after stop" || ok "stop: no daemon left"
X 'ls /tmp/dnsmasq*.d/linker.conf > /dev/null 2>&1' && bad "dnsmasq drop-in left after stop" || ok "stop: dnsmasq forwarding removed"
X '/etc/init.d/linker start'
core_up "" && ok "start again: the core runs" || bad "core not running after start"
# #317: a router with no "lan" network (ImmortalWrt, a custom setup). The
# LAN comes from the "lan" firewall zone's networks, else from a private
# address that is not the WAN's; with none, the log says the page is off
# and how to serve it. An interface:port that names no interface waits for
# it, and says so. LuCI's plugin says where the page is served.
zone() { echo "firewall.@zone[$(uci_zone "$1")]"; }
uci_zone() { X "uci show firewall | sed -n 's/^firewall\.@zone\[\([0-9]*\)\]\.name=.$1.\$/\1/p'"; }
restart_linker() { old=$(pid); X '/etc/init.d/linker restart'; new_daemon "$old"; }
cmdline() { X 'tr "\0" " " < /proc/$(pidof linker)/cmdline'; }
LANZ=$(zone lan); WANZ=$(zone wan)
X "uci rename network.lan=home; uci set $LANZ.network=home; uci set linker.main.web=lan; uci commit network; uci commit firewall; uci commit linker; /etc/init.d/network restart"
wait_for 'ip addr show eth0 | grep -q "inet 192.168.2.1/" && ubus -t 3 call network.interface.home status | grep -q "\"up\": true"' 30 || bad "no lan network: the LAN (now \"home\") did not come up"
restart_linker && wait_for 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr eth0:9099"' && ok "no lan network: the page on the lan firewall zone's network (eth0)" || bad "no lan network: not on the zone's network ($(cmdline))"
X 'logread -e linker | grep -q "web page on eth0 (network home, in firewall zone lan)"' && ok "no lan network: the log says where the page is" || bad "no lan network: nothing logged about the zone"
web_on 192.168.2.1 && ok "no lan network: the page answers on the LAN" || bad "no lan network: no page"
X 'ubus call luci.linker login_link' | tr -d ' \n\t' | grep -q '"hosts":\["192.168.2.1"[^]]*\],"any":false' && ok "luci: lists the address the page is served on" || bad "luci: not the served address ($(X 'ubus call luci.linker login_link' | tr -d '\n' | sed 's/"code": "[0-9a-f]*"/"code": "-"/'))"
X "uci set $LANZ.network=guest; uci commit firewall"
restart_linker && wait_for 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr eth0:9099"' && X 'logread -e linker | grep -q "web page on eth0 (a private address, not the WAN'"'"'s)"' && ok "no lan network or zone: the page on the private address's device" || bad "no lan network or zone: not on eth0 ($(cmdline))"
X "uci add_list $WANZ.network=home; uci commit firewall"
restart_linker && wait_for 'logread -e linker | grep -q "web page off: no LAN found"' && ok "only a WAN: the log says the page is off and how to serve it" || bad "only a WAN: nothing logged"
cmdline | grep -q -- --web-addr && bad "only a WAN: served anyway ($(cmdline))" || ok "only a WAN: not served on the WAN"
X 'ubus call luci.linker login_link' | grep -q '"web_error": "Linker found no LAN' && ok "luci: says no LAN was found" || bad "luci: no LAN not reported"
X "uci set linker.main.web=all; uci commit linker"
restart_linker && wait_for 'tr "\0" " " < /proc/$(pidof linker)/cmdline | grep -q -- "--web-addr :9099"' && web_on 192.168.2.1 && ok "web all: the page on every address" || bad "web all: not served ($(cmdline))"
X 'ubus call luci.linker login_link' | grep -q '"any": true' && ok "luci: web all is every address" || bad "luci: web all not every address"
X "uci set linker.main.web=br-lan:9099; uci commit linker"
restart_linker && wait_for 'logread -e linker | grep -q "no interface named br-lan (waiting for it)"' && ok "an interface not there: the log says so (no DNS lookup error)" || bad "an interface not there: not said ($(X 'logread -e linker | tail -n 3'))"
X 'ubus call luci.linker login_link' | grep -q '"web_error": "no interface named br-lan (waiting for it)"' && ok "luci: says the page waits for br-lan" || bad "luci: the wait not reported"
X 'ip link add br-lan type bridge && ip addr add 192.168.9.1/24 dev br-lan && ip link set br-lan up'
web_on 192.168.9.1 && ok "the interface comes later: the page answers on it" || bad "the interface comes later: no page"
X "$REMOVE" > /dev/null 2>&1
X '[ ! -e /usr/bin/linker ] && [ ! -e /etc/init.d/linker ] && ! ls /etc/rc.d | grep -q linker' && ok "$PM remove: files and boot links gone" || bad "files left after remove"
X '[ ! -e /usr/share/luci/menu.d/luci-app-linker.json ] && [ ! -e /usr/libexec/rpcd/luci.linker ] && ! ubus list luci.linker > /dev/null 2>&1' && ok "$PM remove: LuCI entry and rpcd plugin gone" || bad "LuCI files left after remove"
# The prerm stop can return before the daemon has exited: give it up to 10s.
X 'i=0; while pidof linker > /dev/null && [ $i -lt 10 ]; do sleep 1; i=$((i+1)); done; pidof linker > /dev/null' && bad "daemon still running after remove" || ok "$PM remove: daemon stopped"

# A package for another CPU: the manager takes it ("Architecture: all" /
# "noarch"), postinst finds the binary cannot run and fails the install
# with what to get instead.
if [ -n "$WRONG" ]; then
	out=$(X "$INSTALL /dist/$(basename "$WRONG") 2>&1")
	echo "$out" | grep -q "this package is for .* CPUs and cannot run on this device (x86_64)" && ok "wrong CPU: postinst says which package to get" || { bad "wrong CPU not reported"; echo "$out"; }
	echo "$out" | grep -q "remove it ($HINT)" && ok "wrong CPU: says how to remove it with $PM" || bad "wrong CPU: no $PM remove hint"
	X '/etc/init.d/linker enabled' && bad "wrong CPU: service enabled anyway" || ok "wrong CPU: service not enabled"
	X "$REMOVE" > /dev/null 2>&1
fi

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] || exit 1
