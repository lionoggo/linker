#!/bin/sh
# `linker server install` end to end on a Linux machine with systemd:
#
#   sudo sh scripts/server-e2e/run.sh     # or: make server-e2e
#
# Installs the real service (user linker, /var/lib/linker, /usr/local/bin/
# linker, /etc/systemd/system/linker.service), checks it runs hardened as
# that user with its web UI behind the password, reinstalls it as an
# upgrade, then uninstalls it with --purge and checks nothing is left.
# Meant for throwaway machines (CI runners): it refuses to start when a
# Linker service is already installed.
#
# Environment: LINKER_BIN (default bin/linker), SERVER_E2E_PORT (web UI
# port, default 19099), SERVER_E2E_DIR (logs). Prints PASS/FAIL per check
# and "RESULT pass=N fail=M"; exits 1 if any check failed, 2 if the
# environment is unsuitable.
# ok and bad always succeed, so "test && ok || bad" is an if-then-else here.
# shellcheck disable=SC2015
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
BIN=${LINKER_BIN:-$ROOT/bin/linker}
PORT=${SERVER_E2E_PORT:-19099}
DIR=${SERVER_E2E_DIR:-$(mktemp -d)}
mkdir -p "$DIR"
UNIT=/etc/systemd/system/linker.service
HOME_DIR=/var/lib/linker
URL=http://127.0.0.1:$PORT
# A throwaway password for this run only.
PW="e2e-$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"

die() { echo "server-e2e: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ "$(id -u)" = 0 ] || die "needs root (run: sudo sh $0)"
[ -d /run/systemd/system ] || die "systemd is not running here"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
for t in curl systemctl; do command -v $t > /dev/null || die "$t not found"; done
[ -e "$UNIT" ] && die "$UNIT exists: run this on a throwaway machine only"
[ -e "$HOME_DIR" ] && die "$HOME_DIR exists: run this on a throwaway machine only"

pass=0 fail=0
ok() { pass=$((pass + 1)); echo "PASS $*"; }
bad() { fail=$((fail + 1)); echo "FAIL $*"; }
check() { # check "name" command...
	name=$1; shift
	if "$@" >> "$DIR/checks.log" 2>&1; then ok "$name"; else bad "$name"; fi
}

# The web UI: status code of GET $1 with the cookie jar $2 (or none).
code() {
	if [ -n "${2:-}" ]; then
		curl -s -o /dev/null -w '%{http_code}' -b "$2" "$URL$1"
	else
		curl -s -o /dev/null -w '%{http_code}' "$URL$1"
	fi
}
# Sign in with password $1, keeping the cookie in jar $2; prints the code.
login() {
	curl -s -o "$DIR/login.json" -w '%{http_code}' -c "$2" -H 'Content-Type: application/json' \
		--data-binary "{\"password\":\"$1\"}" "$URL/v1/web/login"
}
# Waits until the web UI answers at all (the service just (re)started).
wait_web() {
	i=0
	while [ $i -lt 60 ]; do
		c=$(code /v1/web/state)
		[ "$c" = 200 ] && return 0
		i=$((i + 1)); sleep 0.5
	done
	return 1
}
mainpid() { systemctl show -p MainPID --value linker.service; }
logs() { journalctl -u linker.service --no-pager > "$DIR/journal.log" 2>&1 || true; }
trap logs EXIT

# 1. Refused without a password: a web UI beyond loopback needs one.
"$BIN" server install --web-addr "0.0.0.0:$PORT" < /dev/null > "$DIR/refused.json" 2>&1
rc=$?
if [ $rc = 5 ] && grep -q server.password_required "$DIR/refused.json" && [ ! -e "$UNIT" ] && ! id linker > /dev/null 2>&1; then
	ok "install without a password is refused and changes nothing"
else
	bad "install without a password is refused and changes nothing (exit $rc)"
fi

# 2. Install, the password on stdin.
printf '%s\n' "$PW" | "$BIN" server install --web-addr "0.0.0.0:$PORT" --password-stdin > "$DIR/install.json" 2>&1
rc=$?
if [ $rc = 0 ]; then ok "server install"; else bad "server install (exit $rc)"; cat "$DIR/install.json"; fi
if grep -q "$PW" "$DIR/install.json"; then bad "the password stays out of the output"; else ok "the password stays out of the output"; fi
wait_web || true

check "systemctl is-active linker" systemctl is-active --quiet linker.service
check "systemctl is-enabled linker" systemctl is-enabled --quiet linker.service
pid=$(mainpid)
user=$(ps -o user= -p "$pid" 2> /dev/null | tr -d ' ')
[ "$user" = linker ] && ok "the daemon runs as linker" || bad "the daemon runs as linker (got '$user')"
check "/usr/local/bin/linker installed" test -x /usr/local/bin/linker
check "the unit is written by server install" grep -q "linker server install" "$UNIT"
check "the unit runs --server on 0.0.0.0:$PORT" grep -q -- "--web-addr 0.0.0.0:$PORT --server" "$UNIT"
mode=$(stat -c '%a %U' "$HOME_DIR")
[ "$mode" = "700 linker" ] && ok "home is 0700, owned by linker" || bad "home is 0700, owned by linker (got $mode)"
mode=$(stat -c '%a %U' "$HOME_DIR/web-password" 2> /dev/null)
[ "$mode" = "600 linker" ] && ok "web-password is 0600, owned by linker" || bad "web-password is 0600, owned by linker (got $mode)"
loose=$(find "$HOME_DIR" -perm /077 ! -type l 2> /dev/null)
[ -z "$loose" ] && ok "nothing in the home is readable by others" || bad "nothing in the home is readable by others: $loose"
for p in NoNewPrivileges=yes ProtectSystem=strict ProtectHome=yes PrivateTmp=yes; do
	k=${p%%=*}
	v=$(systemctl show -p "$k" --value linker.service)
	[ "$v" = "${p#*=}" ] && ok "hardening: $p" || bad "hardening: $p (got $v)"
done
caps=$(systemctl show -p CapabilityBoundingSet --value linker.service)
[ -z "$caps" ] && ok "hardening: no capabilities" || bad "hardening: no capabilities (got $caps)"
if command -v systemd-analyze > /dev/null; then
	systemd-analyze security linker.service --no-pager > "$DIR/security.txt" 2>&1 || true
	echo "info: $(grep -i 'overall exposure' "$DIR/security.txt" || tail -1 "$DIR/security.txt")"
fi
st=$("$BIN" server status 2> /dev/null)
echo "$st" > "$DIR/status.json"
echo "$st" | grep -q '"active": *"active"' && echo "$st" | grep -q '"password_set": *true' &&
	ok "server status: active, password set" || bad "server status: active, password set"

# 3. The web UI: nothing without the password, everything with it.
c=$(code /v1/status); [ "$c" = 401 ] && ok "web UI: /v1/status is 401 signed out" || bad "web UI: /v1/status is 401 signed out (got $c)"
c=$(code /); [ "$c" = 302 ] || [ "$c" = 303 ] && ok "web UI: pages go to /login signed out" || bad "web UI: pages go to /login signed out (got $c)"
c=$(login wrong-password "$DIR/wrong.jar"); [ "$c" = 401 ] && ok "web UI: a wrong password is refused" || bad "web UI: a wrong password is refused (got $c)"
c=$(login "$PW" "$DIR/jar"); [ "$c" = 200 ] && ok "web UI: sign in with the password" || bad "web UI: sign in with the password (got $c)"
c=$(code /v1/status "$DIR/jar"); [ "$c" = 200 ] && ok "web UI: /v1/status is 200 signed in" || bad "web UI: /v1/status is 200 signed in (got $c)"
app=$(curl -s -b "$DIR/jar" "$URL/v1/app")
echo "$app" | grep -q '"server":true' && ok "web UI: /v1/app reports a server" || bad "web UI: /v1/app reports a server ($app)"
c=$(code / "$DIR/jar"); [ "$c" = 200 ] && ok "web UI: the page loads signed in" || bad "web UI: the page loads signed in (got $c)"

# 4. Upgrade: install again (from another path, no flags, no password)
# keeps the address, user and password, and restarts the service.
cp "$BIN" "$DIR/linker-new"
"$DIR/linker-new" server install < /dev/null > "$DIR/upgrade.json" 2>&1
rc=$?
[ $rc = 0 ] && ok "reinstall (upgrade)" || { bad "reinstall (upgrade) (exit $rc)"; cat "$DIR/upgrade.json"; }
wait_web || true
check "upgrade keeps 0.0.0.0:$PORT" grep -q -- "--web-addr 0.0.0.0:$PORT --server" "$UNIT"
check "upgrade keeps the user" grep -q "^User=linker$" "$UNIT"
check "upgrade: still active" systemctl is-active --quiet linker.service
new=$(mainpid)
[ -n "$new" ] && [ "$new" != 0 ] && [ "$new" != "$pid" ] && ok "upgrade restarted the service" || bad "upgrade restarted the service (pid $pid -> $new)"
check "upgrade replaced the binary" cmp -s "$DIR/linker-new" /usr/local/bin/linker
c=$(login "$PW" "$DIR/jar2"); [ "$c" = 200 ] && ok "upgrade keeps the password" || bad "upgrade keeps the password (got $c)"

# 5. Uninstall --purge: nothing left.
"$BIN" server uninstall --purge < /dev/null > "$DIR/uninstall.json" 2>&1
rc=$?
[ $rc = 0 ] && ok "server uninstall --purge" || { bad "server uninstall --purge (exit $rc)"; cat "$DIR/uninstall.json"; }
logs; trap - EXIT
systemctl is-active --quiet linker.service && bad "the service is stopped" || ok "the service is stopped"
[ ! -e "$UNIT" ] && ok "the unit is gone" || bad "the unit is gone"
[ ! -e /usr/local/bin/linker ] && ok "the binary is gone" || bad "the binary is gone"
[ ! -e "$HOME_DIR" ] && ok "the home is gone" || bad "the home is gone"
id linker > /dev/null 2>&1 && bad "the user is gone" || ok "the user is gone"
c=$(code /v1/web/state); [ "$c" = 000 ] && ok "the web UI is gone" || bad "the web UI is gone (got $c)"
st=$("$BIN" server status 2> /dev/null)
echo "$st" | grep -q '"installed": *false' && ok "server status: not installed" || bad "server status: not installed ($st)"

echo "RESULT pass=$pass fail=$fail"
[ $fail = 0 ]
