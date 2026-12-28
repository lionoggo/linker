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
# A stand-in model service for the AI assistant (OpenAI-compatible).
python3 "$HERE/fakemodel.py" 18081 > "$T/fakemodel.log" 2>&1 &
MODEL_PID=$!
TLS_PID= # started where it is needed
# Built outside $T, which CI uploads.
SS_BIN="$(mktemp -d)/ssserver"
(cd "$ROOT" && go build -tags "$TAGS" -o "$SS_BIN" ./scripts/android-e2e/ssserver) || { echo "build ssserver"; exit 2; }
"$SS_BIN" "$HERE/ss-server.json" > "$T/ss.log" 2>&1 &
SS_PID=$!
# A UDP echo on 18053: through the node, 203.0.113.5:18053 answers.
python3 "$HERE/udpecho.py" 18053 > "$T/udpecho.log" 2>&1 &
ECHO_PID=$!
# netprobe, for the emulator's CPU, makes single connections on it.
case "$(adb shell getprop ro.product.cpu.abi | tr -d '\r')" in
arm64*) PROBE_ARCH=arm64 ;;
*) PROBE_ARCH=amd64 ;;
esac
PROBE_BIN="$(mktemp -d)/netprobe"
(cd "$ROOT" && GOOS=linux GOARCH=$PROBE_ARCH CGO_ENABLED=0 go build -o "$PROBE_BIN" ./scripts/android-e2e/netprobe) || { echo "build netprobe"; exit 2; }
adb push "$PROBE_BIN" /data/local/tmp/netprobe > /dev/null && adb shell chmod 755 /data/local/tmp/netprobe
# On any exit (a time limit included): stop the servers, keep the logs.
cleanup() {
	kill $HTTP_PID $SS_PID $ECHO_PID $MODEL_PID $TLS_PID 2> /dev/null
	adb logcat -d -v time 2> /dev/null | grep -iE "linker|GoLog|AndroidRuntime|Vpn" > "$T/logcat.txt"
	adb exec-out screencap -p > "$T/screens/last.png" 2> /dev/null
}
trap cleanup EXIT
trap 'exit 1' INT TERM
sleep 2

shot() { adb exec-out screencap -p > "$T/screens/$1.png"; }

# hide_keyboard: closes the on-screen keyboard if it shows (Back without a
# keyboard would close a sheet or leave a page).
hide_keyboard() {
	if adb shell dumpsys input_method 2> /dev/null | grep -q "mInputShown=true"; then
		adb shell input keyevent KEYCODE_BACK; sleep 1
	fi
}

# wait_has TEXT [SECONDS]: TEXT shows on screen within SECONDS (default 15).
# Lists such as Requests refresh on their own schedule: a check that reads
# the screen once can run before the row it looks for is drawn.
wait_has() {
	n=${2:-15}
	while [ "$n" -gt 0 ]; do
		python3 "$HERE/ui.py" has "$1" && return 0
		sleep 1
		n=$((n - 1))
	done
	return 1
}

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

# probe ARGS / probe_app ARGS: netprobe (scripts/android-e2e/netprobe) as
# the shell, or as Linker's own app (from its files, where run-as may run
# it); prints what it printed.
probe() {
	adb shell "/data/local/tmp/netprobe $*" 2> /dev/null | tr -d '\r'
}
probe_app() {
	adb shell "run-as $PKG sh -c 'mkdir -p files && cp /data/local/tmp/netprobe files/netprobe && chmod 700 files/netprobe && ./files/netprobe $*'" 2> /dev/null | tr -d '\r'
}

# tun_name: the VPN's interface (tun0).
tun_name() {
	adb shell ip -o link 2> /dev/null | grep -oE ': tun[0-9]+[:@]' | head -n 1 | tr -d ' :@'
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
		step "wait for Turn on"
		i=0
		until python3 "$HERE/ui.py" has "Turn on"; do
			i=$((i + 1)); [ $i -ge 15 ] && break; sleep 1
		done
		[ $i -lt 15 ] && break
		[ $try -eq 2 ] && return 1
		adb shell am force-stop $PKG; sleep 3
	done
	[ -n "${2:-}" ] && sleep 2 && shot "$2"
	step "tap Turn on"
	i=0
	until python3 "$HERE/ui.py" tap "Turn on"; do
		i=$((i + 1)); [ $i -ge 10 ] && return 1; sleep 1
	done
	step "wait for Turn off"
	i=0
	until python3 "$HERE/ui.py" has "Turn off"; do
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
# Home fits one screen (docs/design/ui-standard.md §5.4): the state, a
# small Turn off button and the speeds, then the line and the mode.
# (The speeds read as one sentence, "Upload …, Download …", so the line
# card and the mode card stand for what comes after them.)
python3 "$HERE/ui.py" has "Turn off" && python3 "$HERE/ui.py" has Change && python3 "$HERE/ui.py" has "How should Linker work?" \
	&& ok "Home: the common state fits one screen" || bad "Home: the line or the mode need scrolling"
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
		# Back lands where the list was, at the groups under the lines, not
		# at the top (V2EX #214).
		if python3 "$HERE/ui.py" has Backup && ! python3 "$HERE/ui.py" has "On backup"; then
			ok "Policy groups: Back keeps the place in Lines"
		else
			bad "Policy groups: Back scrolled Lines away"
			shot 4-policy-back
		fi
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
	# Requests is under Settings → Advanced, as on the desktop.
	open_requests() {
		python3 "$HERE/ui.py" tap Settings && sleep 2 || return 1
		for _ in 1 2 3 4 5 6; do
			python3 "$HERE/ui.py" has Requests && break
			adb shell input swipe 540 1600 540 900 300; sleep 1
		done
		# Whether Settings was scrolled to reach it: Back must return there.
		settings_top=no
		python3 "$HERE/ui.py" has SUBSCRIPTIONS && settings_top=yes
		python3 "$HERE/ui.py" tap Requests && sleep 3
	}
	if open_requests; then
		shot 6-requests
		# The emulator's own background traffic fills the list: find ours
		# with search, as a person would.
		# The search icon and the field's placeholder share one label
		# (req_filter, copied from the desktop's req.filter). The first tap
		# opens the field; a later one focuses it. Text typed while the
		# field is still opening is lost: the search stays empty and our
		# row ends up under the keyboard, so check that it landed.
		search_typed=no
		for try in 1 2 3; do
			python3 "$HERE/ui.py" tap "Search (-word excludes)" && sleep 1
			adb shell input text "203.0.113.5"
			if wait_has "203.0.113.5" 3; then
				search_typed=yes
				break
			fi
			echo "search text did not land (try $try)"
			adb shell input keyevent KEYCODE_MOVE_END $(printf 'KEYCODE_DEL %.0s' $(seq 24))
		done
		echo "search typed: $search_typed"
		# Close the keyboard, which would cover the list, with Back only
		# while it shows: Enter could press the focused Back arrow, and Back
		# without a keyboard leaves the page.
		if adb shell dumpsys input_method 2> /dev/null | grep -q "mInputShown=true"; then
			adb shell input keyevent KEYCODE_BACK
		fi
		sleep 3
		wait_has "203.0.113.5:18080" && ok "Requests: search finds the request" || bad "Requests: request missing"
		python3 "$HERE/ui.py" tap Failed && sleep 3
		wait_has "203.0.113.5:18080" && ok "Requests: the failed request is under Failed" || bad "Requests: no failed request"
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
		# Back to Settings (the page has Back, as a subpage), where it was:
		# at the Advanced rows, not the top (V2EX #214).
		adb shell input keyevent KEYCODE_BACK; sleep 2
		# Off the Requests page (no search), with its row in view again.
		if ! python3 "$HERE/ui.py" has "Search (-word excludes)" && python3 "$HERE/ui.py" has Requests; then
			ok "Requests: Back returns to Settings"
		else
			bad "Requests: Back"
		fi
		if [ "$settings_top" = yes ] || ! python3 "$HERE/ui.py" has SUBSCRIPTIONS; then
			ok "Requests: Back keeps the place in Settings"
		else
			bad "Requests: Back scrolled Settings to the top"
			shot 6-settings-back
		fi
	else
		bad "Requests: page"
	fi
else
	bad "Lines: page or Test speed button"
fi
# Apps: one app's own route. A new rule goes after the person's own rules and
# before MATCH (docs/api.md), so the profile's IP-CIDR rule still decides the
# shell's request: it keeps failing through Tokyo, the current line. That a
# PROCESS-NAME rule routes an app is checked below, with rules of its own.
# The shell has no launcher entry: it is listed once it has been online.
shell_rule() { adb shell "run-as $PKG cat files/linker/profile.yaml" 2> /dev/null | grep -c "PROCESS-NAME,com.android.shell"; }
if python3 "$HERE/ui.py" tap Apps && sleep 3; then
	i=0
	until python3 "$HERE/ui.py" has com.android.shell Shell; do
		i=$((i + 1)); [ $i -ge 10 ] && break; fetch > /dev/null; sleep 1
	done
	shot 14-apps
	# The route menu's section labels are in capitals, as the desktop's.
	if python3 "$HERE/ui.py" tap com.android.shell Shell && sleep 2 && python3 "$HERE/ui.py" has "OR ALWAYS THIS LINE" && python3 "$HERE/ui.py" tap SS && sleep 5; then
		[ "$(shell_rule)" = 1 ] && ok "Apps: an app gets a rule of its own" || bad "Apps: the shell's own rule"
		[ -z "$(fetch)" ] && ok "Apps: an earlier rule still comes first" || bad "Apps: the new rule went before the person's own"
		shot 14-apps-routed
		if python3 "$HERE/ui.py" tap com.android.shell Shell && sleep 2 && python3 "$HERE/ui.py" tap "Current line" && sleep 5; then
			[ "$(shell_rule)" = 0 ] && ok "Apps: back on the current line" || bad "Apps: still has its own rule"
		else
			bad "Apps: route menu again"
			adb shell input keyevent KEYCODE_BACK; sleep 1
		fi
	else
		bad "Apps: the shell or its route menu"
		# Close the menu, if open, so the later steps see the app.
		adb shell input keyevent KEYCODE_BACK; sleep 1
	fi
else
	bad "Apps: page"
fi
python3 "$HERE/ui.py" tap Home; sleep 2

# 2. Disconnect: nothing goes through any more.
tun_gone() {
	i=0
	while tun_up; do
		i=$((i + 1)); [ $i -ge 15 ] && return 1; sleep 1
	done
}
if python3 "$HERE/ui.py" tap "Turn off" && sleep 2 && python3 "$HERE/ui.py" has "Turn on"; then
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
	hide_keyboard
	python3 "$HERE/ui.py" tap "Add and update"
	i=0
	until python3 "$HERE/ui.py" has "2 lines · updated just now"; do
		i=$((i + 1)); [ $i -ge 15 ] && break; sleep 1
	done
	[ $i -lt 15 ] && ok "Settings: the subscription is added and updated" || bad "Settings: subscription"
	shot 7-settings
	# Per-app VPN: "Only these" with nothing chosen opens the picker;
	# choose Chrome and save. It is under the subscriptions: scroll until
	# it shows.
	for _ in 1 2 3; do
		python3 "$HERE/ui.py" has "Only these" && break
		adb shell input swipe 540 1600 540 1000 300; sleep 1
	done
	if python3 "$HERE/ui.py" tap "Only these" && sleep 2 && python3 "$HERE/ui.py" tap Chrome && python3 "$HERE/ui.py" tap Save; then
		sleep 3
		python3 "$HERE/ui.py" has "Choose apps (1 selected)" && ok "Settings: per-app VPN with one app" || bad "Settings: per-app choice not saved"
		shot 7-per-app
	else
		bad "Settings: per-app picker"
	fi
	# Scan QR code opens the camera (allowed beforehand: the system's
	# permission dialog is not the app's), or says the phone has none.
	adb shell pm grant $PKG android.permission.CAMERA
	for _ in 1 2 3; do
		python3 "$HERE/ui.py" has "Scan QR code" && break
		adb shell input swipe 540 900 540 1500 300; sleep 1
	done
	if python3 "$HERE/ui.py" tap "Scan QR code" && sleep 3; then
		python3 "$HERE/ui.py" has "Point the camera at the QR code of a subscription or a line." "This phone has no camera Linker can use." \
			&& ok "Settings: Scan QR code opens the scanner" || bad "Settings: scanner"
		shot 7-scan
		adb shell input keyevent KEYCODE_BACK; sleep 2
	else
		bad "Settings: no Scan QR code button"
	fi
	# Appearance: the accent colour Linker keeps; Sage, then back to Mist blue.
	# Scroll until the swatches themselves show, not only the title above them.
	for _ in 1 2 3 4 5 6 7 8; do
		python3 "$HERE/ui.py" has Sage && break
		adb shell input swipe 540 1600 540 900 300; sleep 1
	done
	if python3 "$HERE/ui.py" tap Sage && sleep 3; then
		shot 7-appearance-sage
		python3 "$HERE/ui.py" tap Home && sleep 2 && shot 7-home-sage
		python3 "$HERE/ui.py" tap Settings && sleep 2
		for _ in 1 2 3 4 5 6 7 8; do
			python3 "$HERE/ui.py" has "Mist blue" && break
			adb shell input swipe 540 1600 540 900 300; sleep 1
		done
		python3 "$HERE/ui.py" tap "Mist blue" && sleep 2 && ok "Settings: accent colour" || bad "Settings: accent back to Mist blue"
	else
		bad "Settings: Appearance accent colours"
	fi
	# Back to the top, where the subscriptions are.
	for _ in 1 2 3 4 5 6; do adb shell input swipe 540 700 540 1900 200; done; sleep 1
else
	bad "Settings: page or Add a subscription"
fi
# The AI assistant (docs/assistant.md), from Settings, against the stand-in
# model on this machine: set up, a question gives a tool step, a reply and a
# card that changes nothing until applied; Apply adds the rule. Light and
# dark screenshots.
night() { adb shell cmd uimode night "$1" > /dev/null 2>&1; sleep 2; }
assistant_rule() { adb shell "run-as $PKG cat files/linker/profile.yaml" 2> /dev/null | grep -c "assist-e2e.example"; }
for _ in 1 2 3 4 5 6 7 8 9 10; do
	python3 "$HERE/ui.py" has "AI assistant" && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
if python3 "$HERE/ui.py" tap "AI assistant" && wait_has "Set up the assistant" 10; then
	ok "assistant: the setup card until a model is set"
	shot 13-assistant-setup-light
	night yes; shot 13-assistant-setup-dark; night no
	python3 "$HERE/ui.py" tap "OpenAI-compatible" && sleep 1
	python3 "$HERE/ui.py" tap Address && adb shell input text "http://10.0.2.2:18081/v1"
	python3 "$HERE/ui.py" tap Model && adb shell input text "e2e-model"
	hide_keyboard
	python3 "$HERE/ui.py" has "Kept encrypted with a key in this phone's Android Keystore. Linker never shows it again." \
		&& ok "assistant: the key note names the Android Keystore" || bad "assistant: key note"
	python3 "$HERE/ui.py" tap "API key" && adb shell input text "sk-e2e-0123456789abcdef"
	hide_keyboard
	python3 "$HERE/ui.py" tap Save
	if wait_has "Ask about your network…" 15; then
		ok "assistant: saved; the chat opens"
		# The key is sealed with the Keystore key in the app's preferences:
		# not in plain text anywhere in the app's data, not in a file store.
		prefs=$(adb shell "run-as $PKG cat shared_prefs/linker-secrets.xml" 2> /dev/null)
		plain=$(adb shell "run-as $PKG sh -c 'grep -rl sk-e2e-0123456789abcdef . 2> /dev/null'" 2> /dev/null | tr -d '\r')
		files=$(adb shell "run-as $PKG sh -c 'ls -R files 2> /dev/null'" 2> /dev/null | grep -c "\.secret")
		if echo "$prefs" | grep -q 'name="assistant-openai"' && [ -z "$plain" ] && [ "$files" = 0 ]; then
			ok "assistant: the key is kept with the Android Keystore, never in plain text"
		else
			bad "assistant: key storage (prefs: $(echo "$prefs" | grep -c assistant-openai), plain: $plain, secret files: $files)"
		fi
		python3 "$HERE/ui.py" tap "Ask about your network…" && adb shell input text "Send%sassist-e2e.example%sdirect"
		hide_keyboard
		python3 "$HERE/ui.py" tap Send
		if wait_has Apply 30; then
			sleep 2
			[ "$(assistant_rule)" = 0 ] && ok "assistant: the card changes nothing before Apply" || bad "assistant: the rule was added before Apply"
			python3 "$HERE/ui.py" has "Add a rule as rule 2" && ok "assistant: the pending card says what Apply will do" || bad "assistant: pending card title"
			shot 13-assistant-chat-light
			night yes; shot 13-assistant-chat-dark; night no
			python3 "$HERE/ui.py" tap Apply
			if wait_has Applied 15; then
				sleep 1
				[ "$(assistant_rule)" -ge 1 ] && ok "assistant: Apply adds the rule" || bad "assistant: Applied but no rule in the profile"
				python3 "$HERE/ui.py" has "Rule added at position 2" && ok "assistant: the applied card says what was done" || bad "assistant: applied card title"
				shot 13-assistant-applied-light
				night yes; shot 13-assistant-applied-dark; night no
			else
				bad "assistant: Apply"
			fi
		else
			bad "assistant: no proposal card"
		fi
	else
		bad "assistant: setup not saved"
	fi
	hide_keyboard
	adb shell input keyevent KEYCODE_BACK; sleep 2
	# Back to the top, where the subscriptions are.
	for _ in 1 2 3 4 5 6; do adb shell input swipe 540 700 540 1900 200; done; sleep 1
else
	bad "assistant: no AI assistant page in Settings"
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
for _ in 1 2 3 4 5 6 7 8; do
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
# Settings is back at its top after a subpage: scroll down to Advanced.
for _ in 1 2 3 4 5 6 7 8; do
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
# Data usage, under Settings → Advanced: the requests above were counted.
for _ in 1 2 3 4 5 6 7 8; do
	python3 "$HERE/ui.py" has "Data usage" && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
if python3 "$HERE/ui.py" tap "Data usage" && sleep 3; then
	# Totals once something was counted, else its empty state.
	python3 "$HERE/ui.py" has "This month" "Nothing counted yet" && ok "Settings: Data usage page" || bad "Settings: Data usage page"
	python3 "$HERE/ui.py" has "This month" && echo "NOTE usage: totals shown" || echo "NOTE usage: nothing counted"
	shot 15-usage
	adb shell input swipe 540 1600 540 800 300; sleep 1
	shot 15-usage-ranking
	adb shell cmd uimode night yes; sleep 3
	shot 15-usage-dark
	adb shell cmd uimode night no; sleep 3
	adb shell input keyevent KEYCODE_BACK; sleep 2
else
	bad "Settings: no Data usage entry"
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
for _ in 1 2 3 4 5 6; do
	python3 "$HERE/ui.py" has "Connect at startup" && break
	adb shell input swipe 540 1600 540 900 300; sleep 1
done
sleep 1
if python3 "$HERE/ui.py" tap "Connect at startup"; then
	sleep 2
	# The Always-on state is under the switch: scroll until it shows.
	for _ in 1 2 3; do
		python3 "$HERE/ui.py" has "Always-on VPN is off." && break
		adb shell input swipe 540 1600 540 1100 300; sleep 1
	done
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
# A socket bound to the VPN interface by an app outside the VPN is refused.
tun=$(tun_name)
if [ -z "$tun" ]; then
	bad "per-app exclude: no tun interface to bind to"
else
	r=$(adb shell "/data/local/tmp/netprobe tcp -iface $tun 203.0.113.5:18080" 2>&1 | tr -d '\r' | tail -n 1)
	case "$r" in
	linker-ok) bad "per-app exclude: a socket bound to $tun by an app outside the VPN went through" ;;
	"bind-refused: operation not permitted") ok "per-app exclude: the system refused to bind a socket to $tun (nothing for Linker to refuse)" ;;
	bind-refused*) bad "per-app exclude: binding to $tun failed ($r)" ;;
	*) ok "per-app exclude: a socket bound to $tun by an app outside the VPN is refused (${r#netprobe: })" ;;
	esac
fi
# Linker's own unconnected UDP (sendto, as DNS and QUIC code does) and DNS
# still go through: the app check must not refuse them.
[ "$(probe_app udp 203.0.113.5:18053)" = linker-udp ] && ok "per-app exclude: Linker's unconnected UDP goes through" || bad "per-app exclude: Linker's unconnected UDP was refused"
[ "$(probe_app dns 192.0.2.53:53)" = dns-ok ] && ok "per-app exclude: Linker's DNS is answered" || bad "per-app exclude: Linker's DNS got no answer"

# 4. Per-app VPN, include: only the shell uses the VPN.
profile "  - IP-CIDR,203.0.113.0/24,Proxy" "android: {per_app: include, apps: [com.android.shell]}" > "$T/p4.yaml"
start_with "$T/p4.yaml" && ok "connect (include com.android.shell)" || bad "connect (include)"
vpn_uids include
[ -n "$(fetch)" ] && ok "per-app include: the shell goes through the VPN and the node" || bad "per-app include"
[ "$(probe udp 203.0.113.5:18053)" = linker-udp ] && ok "per-app include: a listed app's unconnected UDP goes through" || bad "per-app include: a listed app's unconnected UDP was refused"
[ "$(probe dns 192.0.2.53:53)" = dns-ok ] && ok "per-app include: a listed app's DNS is answered" || bad "per-app include: a listed app's DNS got no answer"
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
	hide_keyboard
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
	python3 "$HERE/ui.py" has "Turn off" && ok "guide: Done leaves Home connected" || bad "guide: Done"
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

# saved_profile: the app's profile as it is now.
saved_profile() { adb exec-out run-as $PKG cat files/linker/profile.yaml | tr -d '\r'; }

# A main group without an automatic one (an imported config often has none):
# the Lines page offers to add it, and then has it as the usual first row.
sed -e 's/\[SS, Auto, /[SS, /' -e '/name: Auto, type: url-test/d' "$T/p1.yaml" > "$T/p7.yaml"
start_with "$T/p7.yaml" && ok "connect (no automatic group)" || bad "connect (no automatic group)"
ADD_AUTO="Add an automatic group (fastest line)"
if python3 "$HERE/ui.py" tap Lines && wait_has "$ADD_AUTO"; then
	shot 16-lines-add-auto
	adb shell cmd uimode night yes; sleep 3
	shot 16-lines-add-auto-dark
	adb shell cmd uimode night no; sleep 3
	python3 "$HERE/ui.py" tap "$ADD_AUTO"
	# The message shows for 2.5 s and a look at the screen takes about 3, so
	# it can be missed: the profile says whether the group was added.
	python3 "$HERE/ui.py" has "Added. Click it to use the fastest line" && echo "NOTE Lines: saw the message after adding"
	i=0
	while python3 "$HERE/ui.py" has "$ADD_AUTO" && [ $i -lt 10 ]; do i=$((i + 1)); sleep 1; done
	saved_profile | grep -qE "name: \"?Auto\"?([,} ]|$)" && ok "Lines: adds an automatic group" || bad "Lines: the automatic group was not added"
	python3 "$HERE/ui.py" tap "Automatic (fastest)" && sleep 3
	python3 "$HERE/ui.py" has "$ADD_AUTO" && bad "Lines: still offers an automatic group" || ok "Lines: the offer gives way to the group"
	shot 16-lines-auto-chosen
	adb shell cmd uimode night yes; sleep 3
	shot 16-lines-auto-chosen-dark
	adb shell cmd uimode night no; sleep 1
else
	bad "Lines: no offer to add an automatic group"
fi

# A main group made automatic leaves nothing to choose a line in: the Lines
# page says the lines are still there, and one tap brings the list back.
sed -e 's/name: Proxy, type: select/name: Proxy, type: url-test/' "$T/p7.yaml" > "$T/p8.yaml"
start_with "$T/p8.yaml" && ok "connect (main group made automatic)" || bad "connect (main group made automatic)"
if python3 "$HERE/ui.py" tap Lines && wait_has "Your lines are all still here"; then
	shot 17-lines-lost
	adb shell cmd uimode night yes; sleep 3
	shot 17-lines-lost-dark
	adb shell cmd uimode night no; sleep 3
	python3 "$HERE/ui.py" tap "Show my lines"
	python3 "$HERE/ui.py" has "Proxy now picks its line by itself, with Auto" && echo "NOTE Lines: saw the message after bringing the list back"
	wait_has "Tokyo 01" && python3 "$HERE/ui.py" has "Automatic (fastest)" && ok "Lines: the lines are back, on Automatic" || bad "Lines: the lines did not come back"
	python3 "$HERE/ui.py" has "Your lines are all still here" && bad "Lines: still says the lines are gone" || ok "Lines: the notice gives way to the list"
	shot 17-lines-back
else
	bad "Lines: nothing said about a lost main group"
fi

# Long names that share a prefix, as many providers' are (V2EX #296), on a
# narrow phone (360 dp wide): a name wraps to two lines on Lines, Home and a
# group's page rather than being cut to the same text as its neighbours.
# Screenshots only: the accessibility text holds the whole name either way.
J1="🇯🇵 Japan Premium IEPL 01 x2.0"
J2="🇯🇵 Japan Premium IEPL 02 x2.0"
J3="🇯🇵 Japan Premium IEPL 03 x2.0 Netflix Disney+"
H1="🇭🇰 Hong Kong Premium IEPL 01 x1.5"
cat > "$T/p9.yaml" <<YAML
mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: SS, type: shadowsocks, server: 10.0.2.2, port: 28388, method: aes-128-gcm, password: android-test}
  - {name: "$J1", type: shadowsocks, server: 203.0.113.31, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "$J2", type: shadowsocks, server: 203.0.113.32, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "$J3", type: shadowsocks, server: 203.0.113.33, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "$H1", type: shadowsocks, server: 203.0.113.34, port: 8388, method: aes-128-gcm, password: android-test}
groups:
  - {name: Proxy, type: select, proxies: ["$J1", "$J2", "$J3", "$H1", SS, DIRECT]}
  - {name: Japan IEPL, type: select, proxies: ["$J1", "$J2", "$J3"]}
rules:
  - MATCH,DIRECT
YAML
adb shell wm density 480
if start_with "$T/p9.yaml"; then
	ok "connect (long line names)"
	shot 18-long-names-home
	night yes; shot 18-long-names-home-dark; night no
	if python3 "$HERE/ui.py" tap Lines && wait_has "Japan Premium IEPL 02 x2.0"; then
		ok "Lines: long names listed"
		shot 18-long-names-lines-untested
		# Tested, as a user sees the list most of the time.
		python3 "$HERE/ui.py" tap "Test speed" && sleep 8
		shot 18-long-names-lines
		night yes; shot 18-long-names-lines-dark; night no
		if python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" tap Cards && sleep 2; then
			shot 18-long-names-cards
			python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" tap List && sleep 1
		fi
		for _ in 1 2 3; do adb shell input swipe 540 1900 540 400 300; sleep 1; done
		if python3 "$HERE/ui.py" tap "Japan IEPL" && sleep 3; then
			shot 18-long-names-group
			night yes; shot 18-long-names-group-dark; night no
		else
			bad "Lines: no Japan IEPL group under the lines"
		fi
	else
		bad "Lines: long names missing"
	fi
else
	bad "connect (long line names)"
fi
adb shell wm density reset

# Lines that fail the speed test, each in its own way, on a narrow phone:
# a certificate nobody signed, nothing listening on port 9, a name that never
# resolves, nothing answering at a TEST-NET address, and a web server in
# a line's place (a failure Linker has no words of its own for).
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=example.com -keyout "$T/tls.key" -out "$T/tls.crt" 2> /dev/null
python3 "$HERE/badtls.py" 18443 "$T/tls.crt" "$T/tls.key" > /dev/null 2>&1 &
TLS_PID=$!
cat > "$T/p10.yaml" <<YAML
mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: "🇯🇵 Tokyo 01", type: trojan, server: 10.0.2.2, port: 18443, password: android-test, tls: {enabled: true, sni: example.com}}
  - {name: "🇭🇰 Hong Kong 02", type: shadowsocks, server: 10.0.2.2, port: 9, method: aes-128-gcm, password: android-test}
  - {name: "🇸🇬 Singapore 03", type: shadowsocks, server: line.invalid, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "🇺🇸 Los Angeles 04", type: shadowsocks, server: 203.0.113.44, port: 8388, method: aes-128-gcm, password: android-test}
  - {name: "🇩🇪 Frankfurt 05", type: trojan, server: 10.0.2.2, port: 18080, password: android-test}
groups:
  - {name: Proxy, type: select, proxies: ["🇯🇵 Tokyo 01", "🇭🇰 Hong Kong 02", "🇸🇬 Singapore 03", "🇺🇸 Los Angeles 04", "🇩🇪 Frankfurt 05", DIRECT]}
  - {name: Backup, type: select, proxies: ["🇯🇵 Tokyo 01", "🇭🇰 Hong Kong 02", "🇸🇬 Singapore 03", "🇺🇸 Los Angeles 04", "🇩🇪 Frankfurt 05"]}
rules:
  - MATCH,DIRECT
YAML
# app_lang TAG: Linker's own language ("" follows the system).
app_lang() { adb shell "cmd locale set-app-locales $PKG --user current --locales '$1'" > /dev/null 2>&1; sleep 3; }
adb shell wm density 480
if start_with "$T/p10.yaml" && python3 "$HERE/ui.py" tap Lines && wait_has "Test speed"; then
	python3 "$HERE/ui.py" tap "Test speed" && sleep 12
	shot 20-failed-lines-en
	python3 "$HERE/ui.py" has "TLS handshake failed" && ok "Lines: a failed test says why (TLS)" || bad "Lines: a failed test does not say why (TLS)"
	python3 "$HERE/ui.py" has "Connection refused" && ok "Lines: a failed test says why (refused)" || bad "Lines: a failed test does not say why (refused)"
	night yes; shot 20-failed-lines-en-dark; night no
	if python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" tap Cards && sleep 2; then
		shot 20-failed-cards-en
		python3 "$HERE/ui.py" tap Filters && sleep 1 && python3 "$HERE/ui.py" tap List && sleep 1
	fi
	python3 "$HERE/ui.py" tap Home && sleep 2
	shot 20-failed-home-en
	night yes; shot 20-failed-home-en-dark; night no
	app_lang zh-CN
	shot 20-failed-home-zh
	night yes; shot 20-failed-home-zh-dark; night no
	python3 "$HERE/ui.py" tap 线路 && sleep 2
	shot 20-failed-lines-zh
	night yes; shot 20-failed-lines-zh-dark; night no
	app_lang ""
	for _ in 1 2 3; do adb shell input swipe 540 1900 540 400 300; sleep 1; done
	python3 "$HERE/ui.py" tap Backup && sleep 3 && shot 20-failed-group-en
else
	bad "connect (lines that fail the speed test)"
fi
kill $TLS_PID 2> /dev/null
adb shell wm density reset

# Per-app VPN picker (V2EX #307): apps with a launcher entry by default; a
# chosen app without one (the shell, from p3) still shows, checked; "Show
# system apps" adds the rest, the download manager here, and the search
# covers them. Cancelled, nothing saved.
if start_with "$T/p3.yaml"; then
	ok "connect (per-app picker)"
	python3 "$HERE/ui.py" tap Settings && sleep 2
	for _ in 1 2 3 4; do
		python3 "$HERE/ui.py" has "Choose apps (1 selected)" && break
		adb shell input swipe 540 1600 540 1000 300; sleep 1
	done
	if python3 "$HERE/ui.py" tap "Choose apps (1 selected)" && wait_has "Search apps" 10; then
		sleep 2
		shot 19-per-app-picker
		night yes; shot 19-per-app-picker-dark; night no
		# The theme change recreates the screen; the picker stays open.
		python3 "$HERE/ui.py" has "Show system apps" && ok "picker: open after a theme change" || bad "picker: closed by a theme change"
		python3 "$HERE/ui.py" has com.android.shell && ok "picker: the chosen shell shows (no launcher entry)" || bad "picker: the chosen shell is missing"
		python3 "$HERE/ui.py" tap "Search apps" && sleep 1 && adb shell input text download && sleep 2
		hide_keyboard
		shot 19-per-app-search
		python3 "$HERE/ui.py" has com.android.providers.downloads && bad "picker: a system app shows with the switch off" || ok "picker: system apps hidden by default"
		if python3 "$HERE/ui.py" tap "Show system apps" && wait_has com.android.providers.downloads 5; then
			ok "picker: Show system apps finds the download manager"
		else
			bad "picker: no download manager with Show system apps"
		fi
		shot 19-per-app-system
		night yes; shot 19-per-app-system-dark; night no
		python3 "$HERE/ui.py" tap Cancel
	else
		bad "Settings: no per-app picker"
	fi
else
	bad "connect (per-app picker)"
fi

adb shell am force-stop $PKG
# The Linker lines only: the profile is a test one, but keep logs small.
adb logcat -d -v time 2> /dev/null | grep -iE "linker|GoLog|AndroidRuntime|Vpn" > "$T/logcat.txt"
grep -q "inbound connection" "$T/ss.log" && ok "the node saw connections" || bad "the node saw no connection"
# Android 11+ forbids apps netlink; the app's process (the daemon) must not
# keep trying. The VPN process may. A line names the thread, not always the
# process, so the VPN process is told by its pid: "android:vpn(PID)".
vpn_pids=$(grep -o "android:vpn( *[0-9]*)" "$T/logcat.txt" | tr -dc '0-9\n' | sort -u | tr '\n' ' ')
denied=$(grep "netlink_route_socket" "$T/logcat.txt" | grep "app=$PKG" | awk -v pids="$vpn_pids" '
	BEGIN { n = split(pids, p, " "); for (i = 1; i <= n; i++) vpn[p[i]] = 1 }
	match($0, /\( *[0-9]+\)/) { pid = substr($0, RSTART + 1, RLENGTH - 2); gsub(/ /, "", pid); if (!(pid in vpn)) c++ }
	END { print c + 0 }')
[ "$denied" -eq 0 ] && ok "the app process does not use netlink" || bad "the app process used netlink $denied times"

echo "RESULT pass=$pass fail=$fail (logs and screenshots: $T)"
[ $fail -eq 0 ]
