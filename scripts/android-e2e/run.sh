#!/bin/sh
# Linker for Android end to end, on a running emulator (adb devices shows it).
# Installs the debug APK, connects the VPN and checks where the emulator's
# traffic goes: through the Shadowsocks node, direct, or by app.
#
# Only loopback and reserved addresses are used. The "remote server" is a
# Shadowsocks inbound on this machine (127.0.0.1:28388, the emulator's
# 10.0.2.2) whose outbound always dials 127.0.0.1, where a web server
# answers on 18080. So http://203.0.113.5:18080 (TEST-NET-3, routed
# nowhere) answers only through the node: a reply proves the request went
# through Linker's tunnel; a direct request cannot connect.
#
# The requests come from `adb shell`, whose app is com.android.shell; that
# is what the per-app and PROCESS-NAME checks name.
#
#   APK=app-debug.apk sh scripts/android-e2e/run.sh
#
# ANDROID_E2E_DIR keeps logs and screenshots (default: a new mktemp -d).
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
APK="${APK:-$ROOT/android/app/build/outputs/apk/debug/app-debug.apk}"
T="${ANDROID_E2E_DIR:-$(mktemp -d)}"
mkdir -p "$T/screens"
PKG=dev.linker.android
TAGS="${TAGS:-with_gvisor,with_quic,with_utls,with_wireguard,with_clash_api,with_dhcp}"
pass=0
fail=0
ok() { echo "PASS $1"; pass=$((pass + 1)); }
bad() { echo "FAIL $1"; fail=$((fail + 1)); }
step() { echo "$(date +%T) .. $1"; }

adb get-state > /dev/null 2>&1 || { echo "no emulator or device (adb get-state)"; exit 2; }
[ -f "$APK" ] || { echo "no APK at $APK"; exit 2; }

# The web server and the Shadowsocks server on this machine.
mkdir -p "$T/www"
echo linker-ok > "$T/www/ok"
# A subscription of two lines (TEST-NET addresses), base64 as providers serve it.
printf '%s\n%s\n' \
	"ss://$(printf 'aes-128-gcm:android-test' | base64 | tr -d '\n')@203.0.113.20:8388#SG%20Singapore%2001" \
	"ss://$(printf 'aes-128-gcm:android-test' | base64 | tr -d '\n')@203.0.113.21:8388#KR%20Seoul%2002" |
	base64 | tr -d '\n' > "$T/www/sub"
(cd "$T/www" && exec python3 -m http.server 18080 --bind 127.0.0.1 > "$T/http.log" 2>&1) &
HTTP_PID=$!
# Built outside $T, which CI uploads.
SS_BIN="$(mktemp -d)/ssserver"
(cd "$ROOT" && go build -tags "$TAGS" -o "$SS_BIN" ./scripts/android-e2e/ssserver) || { echo "build ssserver"; exit 2; }
"$SS_BIN" "$HERE/ss-server.json" > "$T/ss.log" 2>&1 &
SS_PID=$!
# On any exit (a time limit included): stop the servers, keep the logs.
cleanup() {
	kill $HTTP_PID $SS_PID 2> /dev/null
	adb logcat -d -v time 2> /dev/null | grep -iE "linker|GoLog|AndroidRuntime|Vpn" > "$T/logcat.txt"
	adb exec-out screencap -p > "$T/screens/last.png" 2> /dev/null
}
trap cleanup EXIT
trap 'exit 1' INT TERM
sleep 2

shot() { adb exec-out screencap -p > "$T/screens/$1.png"; }

# fetch: one HTTP request from adb shell (com.android.shell) to the TEST-NET
# address; prints the body when it arrived. stdin stays open a few seconds:
# Android's nc quits when its input ends, before the answer arrives; the
# server closing the connection ends it sooner.
fetch() {
	adb shell "(printf 'GET /ok HTTP/1.0\r\nHost: 203.0.113.5\r\n\r\n'; sleep 4) | nc -w 6 203.0.113.5 18080" 2> /dev/null | tr -d '\r' | grep -x linker-ok
}

# fetch_app: the same request as Linker's own app (run-as gives its uid), a
# second app for the exclude and PROCESS-NAME checks. Linker is always in
# its own VPN, whatever the per-app list says.
fetch_app() {
	adb shell "run-as $PKG sh -c \"(printf 'GET /ok HTTP/1.0\\r\\nHost: 203.0.113.5\\r\\n\\r\\n'; sleep 4) | nc -w 6 203.0.113.5 18080\"" 2> /dev/null | tr -d '\r' | grep -x linker-ok
}

# vpn_uids NAME: which apps (uids) the system routes into the VPN, for the log.
vpn_uids() {
	echo "== $1" >> "$T/vpn.txt"
	adb shell dumpsys connectivity 2> /dev/null | grep -o "VpnTransportInfo.*UnderlyingNetworks[^]]*]" | head -n 1 >> "$T/vpn.txt"
}

# profile NAME EXTRA_RULES ANDROID_SECTION: a profile with the node.
profile() {
	cat <<YAML
mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: SS, type: shadowsocks, server: 10.0.2.2, port: 28388, method: aes-128-gcm, password: android-test}
  # Two more lines for the Lines page; TEST-NET addresses, never reachable.
  - {name: "🇯🇵 Tokyo 01", type: shadowsocks, server: 203.0.113.9, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "🇺🇸 Los Angeles 02", type: shadowsocks, server: 203.0.113.10, port: 8388, method: aes-128-gcm, password: android-test}
groups:
  - {name: Proxy, type: select, proxies: [SS, Auto, "🇯🇵 Tokyo 01", "🇺🇸 Los Angeles 02", DIRECT]}
  - {name: Auto, type: url-test, proxies: [SS, "🇯🇵 Tokyo 01", "🇺🇸 Los Angeles 02"]}
  # For the policy group pages: Tokyo fails its check (it is never
  # reachable), so the fallback group is on its backup; the check URL is
  # the test server, which only SS reaches.
  - {name: Backup, type: fallback, proxies: ["🇯🇵 Tokyo 01", SS], url: "http://203.0.113.5:18080/ok", interval: 30s, timeout: 2000}
  - {name: Smart, type: smart, proxies: [SS, "🇯🇵 Tokyo 01"], url: "http://203.0.113.5:18080/ok", interval: 30s, timeout: 2000}
rules:
$1
  - MATCH,DIRECT
$2
YAML
}

# start_with PROFILE_FILE [SHOT]: fresh app data, the profile, VPN allowed,
# app opened (screenshot SHOT before connecting), Connect tapped; true once
# the app says it is connected.
start_with() {
	step "start with $1"
	adb shell am force-stop $PKG
	adb shell pm clear $PKG > /dev/null
	adb shell appops set $PKG ACTIVATE_VPN allow
	adb shell pm grant $PKG android.permission.POST_NOTIFICATIONS
	adb exec-in "run-as $PKG sh -c 'mkdir -p files/linker && cat > files/linker/profile.yaml'" < "$1"
	# Android removes the previous run's task a moment after force-stop; a
	# launch in that window can be killed with it ("remove task"). Wait it
	# out, and launch once more if the app does not come up.
	sleep 3
	for try in 1 2; do
		step "launch ($try)"
		timeout 30 adb shell am start -W -n $PKG/.MainActivity > /dev/null
		step "wait for Connect"
		i=0
		until python3 "$HERE/ui.py" has Connect; do
			i=$((i + 1)); [ $i -ge 15 ] && break; sleep 1
		done
		[ $i -lt 15 ] && break
		[ $try -eq 2 ] && return 1
		adb shell am force-stop $PKG; sleep 3
	done
	[ -n "${2:-}" ] && sleep 2 && shot "$2"
	step "tap Connect"
	i=0
	until python3 "$HERE/ui.py" tap Connect; do
		i=$((i + 1)); [ $i -ge 10 ] && return 1; sleep 1
	done
	step "wait for Disconnect"
	i=0
	until python3 "$HERE/ui.py" has Disconnect; do
		i=$((i + 1)); [ $i -ge 30 ] && return 1; sleep 1
	done
	sleep 2
}

# A slow emulator can make system apps stop responding; their dialogs
# would cover the app under test.
adb shell settings put global hide_error_dialogs 1

adb install -r -t "$APK" > "$T/install.log" 2>&1 && ok "install the APK" || { bad "install the APK"; cat "$T/install.log"; exit 1; }

# 1. Every app through the VPN; the IP rule sends the TEST-NET address
#    through the node.
# Subscription overrides (shown read only in Settings and on Rules): one
# for every subscription that adds a rule and takes one out, one waiting
# for a subscription that is gone.
OVERRIDES='overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"], delete: ["DOMAIN-SUFFIX,old.example,DIRECT"]}}
  - {name: Waiting, scope: "subscription:gone", enabled: false, rules: {append: ["DOMAIN-SUFFIX,later.example,DIRECT"]}}'
profile "  - IP-CIDR,203.0.113.0/24,Proxy
  - DOMAIN-SUFFIX,old.example,DIRECT" "$OVERRIDES" > "$T/p1.yaml"
if start_with "$T/p1.yaml" 0-home; then ok "connect"; else bad "connect"; fi
shot 1-connected
# Home scrolls: the speed cards below the line card come into view.
adb shell input swipe 540 1700 540 700 300; sleep 1
python3 "$HERE/ui.py" has Download && ok "Home scrolls to the speed cards" || bad "Home: speed cards not reachable"
shot 1-connected-scrolled
# tun_up: the VPN's interface (tun0, tun1, ...) exists. Only a running VPN
# has one (VPN permission alone does not). tunl0, the kernel's IPIP device,
# is always there and is not it.
tun_up() { adb shell ip -o link 2> /dev/null | grep -qE ": tun[0-9]+[:@]"; }
tun_up && ok "the VPN's tun interface is up" || bad "no tun interface"
[ -n "$(fetch)" ] && ok "IP-CIDR rule: request went through the tunnel and the node" || bad "IP-CIDR rule through the node"
adb shell dumpsys notification 2> /dev/null | grep -q "pkg=$PKG" && ok "the VPN's notification is shown" || bad "no notification"
adb shell cmd statusbar expand-notifications; sleep 2; shot 2-notification
adb shell cmd statusbar collapse

# Lines: the list, a speed test, the current line marked.
if python3 "$HERE/ui.py" tap Lines && sleep 2 && python3 "$HERE/ui.py" tap "Test speed"; then
	sleep 8
	shot 4-lines
	python3 "$HERE/ui.py" has "Tokyo 01" && ok "Lines: lists the lines" || bad "Lines: lines missing"
	# Sorting sits in the Filters menu, not in a row of its own (LNK-65).
	if python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" has "By speed"; then
		ok "Lines: sorting is in the Filters menu"
		shot 4-lines-menu
		# Cards: the view is in the same menu; back to the list after.
		if python3 "$HERE/ui.py" tap Cards && sleep 2; then
			shot 4-lines-cards
			python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" tap List && sleep 1
			ok "Lines: cards view"
		else
			bad "Lines: no Cards view in the menu"
			adb shell input keyevent KEYCODE_BACK; sleep 1
		fi
		# The locate button shows the line in use.
		python3 "$HERE/ui.py" tap "Show the current line: SS" && ok "Lines: locate the current line" || bad "Lines: no locate button"
		sleep 2
	else
		bad "Lines: Filters menu"
	fi
	# Pick a line: it becomes the current one. (Tokyo is unreachable, which
	# does not matter: the next step disconnects.)
	python3 "$HERE/ui.py" tap "Tokyo 01" && sleep 3
	python3 "$HERE/ui.py" has Current && ok "Lines: picking a line makes it current" || bad "Lines: picking a line"
	shot 4-lines-picked
	# Policy groups, under the lines: a fallback group on its backup, and a
	# smart group with its member scores.
	open_group() {
		for _ in 1 2 3; do adb shell input swipe 540 1900 540 400 300; sleep 1; done
		python3 "$HERE/ui.py" tap "$1" && sleep 3
	}
	if open_group Backup; then
		python3 "$HERE/ui.py" has "On backup" && ok "Policy groups: the fallback group says it is on its backup" || bad "Policy groups: On backup missing"
		shot 4-policy-fallback
		adb shell input keyevent KEYCODE_BACK; sleep 2
	else
		bad "Policy groups: no Backup group under the lines"
	fi
	if open_group Smart; then
		python3 "$HERE/ui.py" tap "Test speed"; sleep 6
		python3 "$HERE/ui.py" has "2 members · smart" && ok "Policy groups: the smart group's page" || bad "Policy groups: smart group page"
		shot 4-policy-smart
		adb shell input keyevent KEYCODE_BACK; sleep 2
	else
		bad "Policy groups: no Smart group under the lines"
	fi
	# Requests: Tokyo is unreachable, so a request through it fails and the
	# Failed filter shows it with its reason.
	fetch > /dev/null
	if python3 "$HERE/ui.py" tap Requests && sleep 3; then
		shot 6-requests
		# The emulator's own background traffic fills the list: find ours
		# with search, as a person would (the icon opens a focused field).
		python3 "$HERE/ui.py" tap "Filter by host, app or line" && adb shell input text "203.0.113.5"
		# Search closes the keyboard, which would cover the bottom bar.
		adb shell input keyevent KEYCODE_ENTER; sleep 3
		python3 "$HERE/ui.py" has "203.0.113.5:18080" && ok "Requests: search finds the request" || bad "Requests: request missing"
		python3 "$HERE/ui.py" tap Failed && sleep 3
		python3 "$HERE/ui.py" has "203.0.113.5:18080" && ok "Requests: the failed request is under Failed" || bad "Requests: no failed request"
		shot 6-requests-failed
		# Close the details sheet with Back only if it opened: Back on the
		# list would leave the app.
		if python3 "$HERE/ui.py" tap "203.0.113.5:18080" && sleep 2 && python3 "$HERE/ui.py" has "Request details"; then
			ok "Requests: details open"
			shot 6-request-details
			adb shell input keyevent KEYCODE_BACK; sleep 1
		else
			bad "Requests: details"
		fi
	else
		bad "Requests: page"
	fi
else
	bad "Lines: page or Test speed button"
fi
python3 "$HERE/ui.py" tap Home; sleep 2

# 2. Disconnect: nothing goes through any more.
tun_gone() {
	i=0
	while tun_up; do
		i=$((i + 1)); [ $i -ge 15 ] && return 1; sleep 1
	done
}
if python3 "$HERE/ui.py" tap Disconnect && sleep 2 && python3 "$HERE/ui.py" has Connect; then
	ok "disconnect: the app says not connected"
else
	bad "disconnect: the app"
fi
tun_gone && ok "disconnect: the VPN's interface is gone" || bad "disconnect: the VPN's interface stays"
adb shell ip -o link 2> /dev/null | grep -E ": tun[0-9]+[:@]" > "$T/tun-after-disconnect.txt"
[ -z "$(fetch)" ] && ok "after disconnect the address is unreachable (direct)" || bad "still proxied after disconnect"
shot 3-disconnected

# Settings: add a subscription as a person does (the VPN is off; the
# emulator reaches this machine's web server as 10.0.2.2).
if python3 "$HERE/ui.py" tap Settings && sleep 2 && python3 "$HERE/ui.py" tap "Add a subscription" && sleep 1; then
	python3 "$HERE/ui.py" tap Name && adb shell input text Test
	python3 "$HERE/ui.py" tap URL && adb shell input text "http://10.0.2.2:18080/sub"
	python3 "$HERE/ui.py" tap "Add and update"
	i=0
	until python3 "$HERE/ui.py" has "2 lines · updated just now"; do
		i=$((i + 1)); [ $i -ge 15 ] && break; sleep 1
	done
	[ $i -lt 15 ] && ok "Settings: the subscription is added and updated" || bad "Settings: subscription"
	shot 7-settings
	# Per-app VPN: "Only these" with nothing chosen opens the picker;
	# choose Chrome and save.
	if python3 "$HERE/ui.py" tap "Only these" && sleep 2 && python3 "$HERE/ui.py" tap Chrome && python3 "$HERE/ui.py" tap Save; then
		sleep 3
		python3 "$HERE/ui.py" has "Choose apps (1 selected)" && ok "Settings: per-app VPN with one app" || bad "Settings: per-app choice not saved"
		shot 7-per-app
	else
		bad "Settings: per-app picker"
	fi
else
	bad "Settings: page or Add a subscription"
fi
# Subscription overrides, read only, under the subscriptions.
for _ in 1 2 3 4 5; do
	python3 "$HERE/ui.py" has "All subscriptions" && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
python3 "$HERE/ui.py" has "gone" && ok "Settings: overrides waiting for a subscription that is gone" || bad "Settings: no row for the gone subscription"
shot 13-overrides-rows
if python3 "$HERE/ui.py" tap "All subscriptions" && sleep 2; then
	python3 "$HERE/ui.py" has "Overrides for all subscriptions" && python3 "$HERE/ui.py" has Mine && ok "Settings: overrides for all subscriptions, listed" || bad "Settings: overrides page"
	python3 "$HERE/ui.py" has "Read only here. Overrides are edited in Linker on a computer." && ok "overrides: read only" || bad "overrides: no read-only note"
	shot 13-overrides
	adb shell cmd uimode night yes; sleep 3
	shot 13-overrides-dark
	adb shell cmd uimode night no; sleep 3
	adb shell input keyevent KEYCODE_BACK; sleep 2
else
	bad "Settings: no All subscriptions overrides row"
fi
# The override that is off says it is kept without effect.
if python3 "$HERE/ui.py" tap gone && sleep 2; then
	python3 "$HERE/ui.py" has "Off: kept, without effect" && ok "overrides: an override that is off says it is kept without effect" || bad "overrides: no off hint"
	shot 13-overrides-off
	adb shell input keyevent KEYCODE_BACK; sleep 2
else
	bad "Settings: no row for the gone subscription"
fi
# Rules and modules, read only, from Settings: scroll until the row shows.
for _ in 1 2 3 4 5; do
	python3 "$HERE/ui.py" has Rules && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
if python3 "$HERE/ui.py" tap Rules && sleep 3; then
	python3 "$HERE/ui.py" has "Everything else" && ok "Settings: Rules lists the rules, the final one as Everything else" || bad "Settings: Rules page"
	python3 "$HERE/ui.py" has "From override Mine" && ok "Rules: the rule an override adds, in place" || bad "Rules: no rule from override Mine"
	python3 "$HERE/ui.py" has "Removed by override Mine" && ok "Rules: the rule an override takes out, marked" || bad "Rules: no rule removed by Mine"
	shot 10-rules
	adb shell cmd uimode night yes; sleep 3
	shot 10-rules-dark
	adb shell cmd uimode night no; sleep 3
	adb shell input keyevent KEYCODE_BACK; sleep 2
else
	bad "Settings: no Rules entry"
fi
for _ in 1 2 3; do
	python3 "$HERE/ui.py" has Modules && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
if python3 "$HERE/ui.py" tap Modules && sleep 3; then
	python3 "$HERE/ui.py" has "No modules. Add one from an address or paste its text." && ok "Settings: Modules (none in the test profile)" || bad "Settings: Modules page"
	shot 10-modules
	adb shell input keyevent KEYCODE_BACK; sleep 2
else
	bad "Settings: no Modules entry"
fi
python3 "$HERE/ui.py" tap Home; sleep 1

# The Quick Settings tile connects and disconnects (the VPN is off here).
TILE=$PKG/.LinkerTileService
adb shell cmd statusbar add-tile $TILE; sleep 2
# First in the list, so the screenshot shows it on the first page.
tiles=$(adb shell settings get secure sysui_qs_tiles | tr -d '\r')
mine="custom($TILE)"
rest=$(echo "$tiles" | tr ',' '\n' | grep -vF "$mine" | paste -sd, -)
adb shell settings put secure sysui_qs_tiles "'$mine,$rest'"; sleep 2
adb shell cmd statusbar click-tile $TILE
i=0
until tun_up; do i=$((i + 1)); [ $i -ge 20 ] && break; sleep 1; done
[ $i -lt 20 ] && ok "tile: connects" || bad "tile: did not connect"
echo "sysui_qs_tiles: $(adb shell settings get secure sysui_qs_tiles)" >> "$T/vpn.txt"
# The panel opens on the page last shown: swipe back to the first one
# (where the tile now is) until it shows. A swipe during the page
# animation can be lost, so count tries, not pages.
adb shell cmd statusbar expand-settings; sleep 3
for _ in 1 2 3 4 5 6; do
	python3 "$HERE/ui.py" has Linker && break
	adb shell input swipe 150 700 1000 700 400; sleep 2
done
shot 8-tile
python3 "$HERE/ui.py" has Linker && ok "tile: shown in Quick Settings" || bad "tile: not on the first page"
adb shell cmd statusbar collapse; sleep 1

# Connect at startup: turn it on in Settings (the VPN is on, from the tile),
# then update Linker (MY_PACKAGE_REPLACED, as after a restart: the same
# receiver): the VPN comes back by itself.
timeout 30 adb shell am start -W -n $PKG/.MainActivity > /dev/null; sleep 2
python3 "$HERE/ui.py" tap Settings; sleep 2
adb shell input swipe 540 1900 540 500 300; sleep 1
adb shell input swipe 540 1900 540 500 300; sleep 2
if python3 "$HERE/ui.py" tap "Connect at startup"; then
	sleep 2
	python3 "$HERE/ui.py" has "Always-on VPN is off." && ok "Settings: says whether Always-on VPN is on" || bad "Settings: Always-on state missing"
	shot 9-auto-connect
else
	bad "Settings: Connect at startup"
fi
reinstall() {
	adb logcat -c
	adb install -r -t "$APK" >> "$T/install.log" 2>&1
}
reinstall
i=0
until tun_up && adb logcat -d -s LinkerBoot 2> /dev/null | grep -q "connecting"; do
	i=$((i + 1)); [ $i -ge 30 ] && break; sleep 1
done
[ $i -lt 30 ] && ok "connect at startup: the VPN comes back after an update" || bad "connect at startup: VPN not back after an update"
# Turned off by the person: it stays off. After an update the system binds
# the tile again only once Quick Settings shows it.
adb shell cmd statusbar expand-settings; sleep 3
adb shell cmd statusbar click-tile $TILE; sleep 2
adb shell cmd statusbar collapse
tun_gone && ok "tile: disconnects" || bad "tile: did not disconnect"
reinstall; sleep 8
adb logcat -d -s LinkerBoot 2> /dev/null | grep -q "was not connected" && ! tun_up \
	&& ok "connect at startup: stays off when the person disconnected" || bad "connect at startup: reconnected after the person disconnected"

# 3. Per-app VPN, exclude: the shell bypasses the VPN, so it goes direct.
profile "  - IP-CIDR,203.0.113.0/24,Proxy" "android: {per_app: exclude, apps: [com.android.shell]}" > "$T/p3.yaml"
start_with "$T/p3.yaml" && ok "connect (exclude com.android.shell)" || bad "connect (exclude)"
vpn_uids exclude
[ -z "$(fetch)" ] && ok "per-app exclude: the shell goes around the VPN" || bad "per-app exclude ignored"
[ -n "$(fetch_app)" ] && ok "per-app exclude: other apps still go through the VPN" || bad "per-app exclude: other apps lost the VPN"

# 4. Per-app VPN, include: only the shell uses the VPN.
profile "  - IP-CIDR,203.0.113.0/24,Proxy" "android: {per_app: include, apps: [com.android.shell]}" > "$T/p4.yaml"
start_with "$T/p4.yaml" && ok "connect (include com.android.shell)" || bad "connect (include)"
vpn_uids include
[ -n "$(fetch)" ] && ok "per-app include: the shell goes through the VPN and the node" || bad "per-app include"
# Linker itself is always in its VPN (its TCP stack answers through it),
# so the other side is the system's list: the shell and Linker, not all apps.
uids=$(tail -n 1 "$T/vpn.txt")
case "$uids" in
*"Uids: <{0-"*|"") bad "per-app include: the system routes every app into the VPN ($uids)" ;;
*) ok "per-app include: only listed apps (and Linker) are in the VPN" ;;
esac

# 5. PROCESS-NAME with a package name: the shell's requests take the node
#    because of the app, not the address.
profile "  - PROCESS-NAME,com.android.shell,Proxy" "" > "$T/p5.yaml"
start_with "$T/p5.yaml" && ok "connect (PROCESS-NAME com.android.shell)" || bad "connect (PROCESS-NAME)"
[ -n "$(fetch)" ] && ok "PROCESS-NAME package rule matches the shell" || bad "PROCESS-NAME package rule did not match"
[ -z "$(fetch_app)" ] && ok "PROCESS-NAME rule leaves other apps to the other rules (direct)" || bad "PROCESS-NAME rule matched another app"
shot 5-process-name

# 6. The same rule for another app does not match: direct.
profile "  - PROCESS-NAME,org.example.other,Proxy" "" > "$T/p6.yaml"
start_with "$T/p6.yaml" && ok "connect (PROCESS-NAME another app)" || bad "connect (other app)"
[ -z "$(fetch)" ] && ok "PROCESS-NAME rule for another app does not match" || bad "PROCESS-NAME matched the wrong app"

# 7. The first-run guide: fresh app data, no lines. Add a subscription
#    through it, turn on, done.
step "first-run guide"
adb shell am force-stop $PKG
adb shell pm clear $PKG > /dev/null
adb shell appops set $PKG ACTIVATE_VPN allow
adb shell pm grant $PKG android.permission.POST_NOTIFICATIONS
sleep 3
timeout 30 adb shell am start -W -n $PKG/.MainActivity > /dev/null
i=0
until python3 "$HERE/ui.py" has "Get started in three steps"; do
	i=$((i + 1)); [ $i -ge 20 ] && break; sleep 1
done
if [ $i -lt 20 ]; then
	ok "guide: shown to someone with no lines"
	shot 11-guide-1
	python3 "$HERE/ui.py" tap "Add a subscription" && sleep 1
	python3 "$HERE/ui.py" tap Name && adb shell input text Guide
	python3 "$HERE/ui.py" tap URL && adb shell input text "http://10.0.2.2:18080/sub"
	python3 "$HERE/ui.py" tap "Add and update"
	i=0
	until python3 "$HERE/ui.py" has "Linker chose"; do
		i=$((i + 1)); [ $i -ge 20 ] && break; sleep 1
	done
	[ $i -lt 20 ] && ok "guide: a subscription leads to step 2" || bad "guide: step 2 after adding a subscription"
	sleep 3
	python3 "$HERE/ui.py" has DIRECT && bad "guide: Linker chose DIRECT" || ok "guide: Linker chose a line"
	shot 11-guide-2
	python3 "$HERE/ui.py" tap "Turn on"
	i=0
	until python3 "$HERE/ui.py" has "Linker is on"; do
		i=$((i + 1)); [ $i -ge 30 ] && break; sleep 1
	done
	[ $i -lt 30 ] && ok "guide: Turn on connects" || bad "guide: Turn on"
	shot 11-guide-3
	python3 "$HERE/ui.py" tap Done && sleep 2
	python3 "$HERE/ui.py" has Disconnect && ok "guide: Done leaves Home connected" || bad "guide: Done"
else
	bad "guide: not shown with no lines"
fi
# 8. The launcher's shortcuts and the home screen widget (Linker is on
#    from the guide).
step "shortcuts and widget"
adb shell dumpsys shortcut 2> /dev/null | sed -n "/Package: $PKG/,/Package: /p" > "$T/shortcuts.txt"
grep -q "id=mode-rule" "$T/shortcuts.txt" && ok "shortcuts: the mode shortcuts are published" || bad "shortcuts: no mode shortcuts"
grep -q "id=toggle" "$T/shortcuts.txt" && ok "shortcuts: the Connect/Disconnect shortcut is published" || bad "shortcuts: no Connect/Disconnect shortcut"
adb shell dumpsys appwidget 2> /dev/null | grep -q "LinkerWidgetReceiver" && ok "widget: offered to the launcher" || bad "widget: not offered"
# Long-press Linker in All apps: its menu, then Disconnect from it. The
# launcher can be slow to open All apps or the menu: wait for it, and try
# twice.
launcher_menu() {
	for _ in 1 2; do
		adb shell input keyevent KEYCODE_HOME; sleep 2
		adb shell input swipe 540 1900 540 300 300; sleep 3
		if python3 "$HERE/ui.py" hold Linker; then
			for _ in 1 2 3 4 5; do
				python3 "$HERE/ui.py" has "$1" && return 0
				sleep 1
			done
		fi
	done
	return 1
}
if launcher_menu Disconnect; then
	shot 12-shortcuts
	python3 "$HERE/ui.py" has "Rule mode" && ok "shortcuts: the modes say \"mode\"" || bad "shortcuts: no Rule mode shortcut"
	python3 "$HERE/ui.py" tap Disconnect
	tun_gone && ok "shortcuts: Disconnect from the launcher turns the VPN off" || bad "shortcuts: Disconnect did not turn the VPN off"
	# The widget, through the launcher's picker (best effort: launchers
	# differ, so only notes and screenshots).
	if launcher_menu Widgets && python3 "$HERE/ui.py" tap Widgets && sleep 3; then
		shot 12-widget-picker
		# Tapping the widget's cell shows the launcher's Add button.
		python3 "$HERE/ui.py" tap "2 × 2" "On or off, the line in use, and a switch." && sleep 2
		python3 "$HERE/ui.py" tap "Add" "Add to home screen" && sleep 3
		adb shell input keyevent KEYCODE_HOME; sleep 2
		shot 12-widget
		echo "NOTE widget: $(python3 "$HERE/ui.py" has "Not connected" && echo shown || echo "not found on the home screen")"
	else
		echo "NOTE widget: the launcher's widget picker was not reached"
	fi
else
	bad "shortcuts: the launcher menu shows no Disconnect"
fi
adb shell input keyevent KEYCODE_HOME

adb shell am force-stop $PKG
# The Linker lines only: the profile is a test one, but keep logs small.
adb logcat -d -v time 2> /dev/null | grep -iE "linker|GoLog|AndroidRuntime|Vpn" > "$T/logcat.txt"
grep -q "inbound connection" "$T/ss.log" && ok "the node saw connections" || bad "the node saw no connection"
# Android 11+ forbids apps netlink; the app's process (the daemon) must not
# keep trying (the VPN process's lines say ":vpn").
denied=$(grep "netlink_route_socket" "$T/logcat.txt" | grep "app=$PKG" | grep -vc "android:vpn")
[ "$denied" -eq 0 ] && ok "the app process does not use netlink" || bad "the app process used netlink $denied times"

echo "RESULT pass=$pass fail=$fail (logs and screenshots: $T)"
[ $fail -eq 0 ]
