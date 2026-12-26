#!/bin/sh
# The desktop app's window on Linux: silent start at login and lightweight
# mode, end to end, on a virtual display with a window manager (openbox, so
# closing sends the same request as a click on the close button) and a
# stand-in tray host (tray.py):
#
#   sh scripts/linux-window-smoke/run.sh [path/to/linker-app]
#
# Default: the installed linker-app, and `linker` next to it or on PATH.
# Whether the window's web view exists is read from WebKit's web process:
# a window closed in lightweight mode must take it away. Uses a temporary
# home and XDG config folder and the app's API port 127.0.0.1:9097: run it
# where no other Linker runs. Needs Xvfb, openbox, wmctrl, xdotool,
# dbus-run-session and Python 3 with GObject (python3-gi).
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 on a FAIL.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
APP=${1:-$(command -v linker-app)}
[ -x "${APP:-}" ] || { echo "no linker-app (install the .deb or pass its path)" >&2; exit 2; }
CLI=$(dirname "$APP")/linker
[ -x "$CLI" ] || CLI=$(command -v linker)
for t in Xvfb openbox wmctrl xdotool dbus-run-session; do command -v $t > /dev/null || { echo "$t not found" >&2; exit 2; }; done
PY=${PYTHON_GI:-python3}
"$PY" -c 'from gi.repository import Gio' 2> /dev/null || { echo "$PY has no GObject bindings (python3-gi); set PYTHON_GI" >&2; exit 2; }
# One D-Bus session for everything: the app's single-instance handoff and
# the tray host live on it.
if [ -z "${LINKER_WSMOKE_BUS:-}" ]; then
	exec env LINKER_WSMOKE_BUS=1 dbus-run-session -- sh "$0" "$APP"
fi

T=$(mktemp -d "${TMPDIR:-/tmp}/linker-window-smoke.XXXXXX")
export DISPLAY=:${LINKER_SMOKE_DISPLAY:-98} XDG_CONFIG_HOME="$T/config" LINKER_HOME="$T/home" GTK_A11Y=none
# A saved window shortcut on this private display also checks that it follows
# the current window after lightweight mode destroys the previous web view.
mkdir -p "$LINKER_HOME"
printf '%s\n' '{"global_hotkeys":{"window":"Ctrl+Alt+Shift+F10"}}' > "$LINKER_HOME/state.json"
# Root cannot use WebKit's sandbox the way a desktop user does.
[ "$(id -u)" = 0 ] && export WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1
Xvfb "$DISPLAY" -screen 0 1280x800x24 > "$T/xvfb.log" 2>&1 &
XVFB=$!
sleep 1
openbox > "$T/openbox.log" 2>&1 &
WM=$!
TRAY= APPPID=
cleanup() {
	[ -n "$APPPID" ] && kill "$APPPID" 2> /dev/null
	[ -n "$TRAY" ] && kill "$TRAY" 2> /dev/null
	kill "$WM" "$XVFB" 2> /dev/null
	wait 2> /dev/null
}
trap cleanup EXIT
echo "linux-window-smoke: $APP, logs in $T"

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1"; fail=$((fail+1)); }
# within <seconds> <command...>: true once the command is.
within() { n=$1; shift; i=0; while [ "$i" -lt "$n" ]; do "$@" && return 0; sleep 1; i=$((i+1)); done; return 1; }
not() { ! "$@"; }
visible() { xdotool search --onlyvisible --name '^Linker$' > /dev/null 2>&1; }
webview() { pgrep -f WebKitWebProcess > /dev/null; }
answers() { "$CLI" --home "$LINKER_HOME" --json status 2> /dev/null | grep -q '"core"'; }
running() { [ -n "$APPPID" ] && kill -0 "$APPPID" 2> /dev/null; }
start() { "$APP" "$@" >> "$T/app.out" 2>&1 & APPPID=$!; within 40 answers; }
again() { "$APP" >> "$T/app.out" 2>&1; } # a second launch hands over to the running app
# These are separate presses, not an auto-repeat burst (400 ms debounce).
shortcut() { sleep 0.5; xdotool key --clearmodifiers ctrl+alt+shift+F10; }
quit() { kill "$APPPID" 2> /dev/null; wait "$APPPID" 2> /dev/null; APPPID=; within 10 not webview; }
close() { wmctrl -c Linker; }
set_() { "$CLI" --home "$LINKER_HOME" --json settings set "$@" > /dev/null; }
entry="$XDG_CONFIG_HOME/autostart/dev.linker.app.desktop"

# No tray: the window is the only way in.
start --hidden || { bad "the app starts"; tail -20 "$T/app.out"; exit 1; }
within 20 visible && ok "no tray: started with --hidden, the window shows after waiting for one" || bad "no tray: no window"
close
within 10 not running && ok "no tray: closing the window quits" || bad "no tray: still running after close"
APPPID=; within 10 not webview

# A tray that comes up after the app (a desktop panel starting late): a
# silent start waits for it instead of showing the window.
start --hidden
sleep 2
"$PY" "$HERE/tray.py" > "$T/tray.log" 2>&1 &
TRAY=$!
sleep 7
not visible && running && ok "silent start, tray 2 s late: the window stays hidden" || bad "late tray: the window showed"
quit

# A tray: closing hides the window, the web view stays (quick to open).
start
within 20 visible && ok "opened normally: the window shows" || bad "no window"
within 20 webview && ok "its web view runs" || bad "no web view"
close
within 10 not visible && ok "close: the window hides" || bad "close: still visible"
sleep 2
running && answers && ok "close: the app and its daemon keep running" || bad "close: app gone"
webview && ok "close (lightweight off): the web view is kept" || bad "close: web view gone without lightweight mode"
again
within 10 visible && ok "opened again from the launcher: the window shows" || bad "not shown again"
shortcut
within 10 not visible && ok "global shortcut: hides the visible window" || bad "shortcut: window still visible"
shortcut
within 10 visible && ok "global shortcut: shows the hidden window" || bad "shortcut: window still hidden"

# Lightweight mode: closing frees the web view; opening builds it again.
set_ --lightweight-window true && ok "settings set --lightweight-window true" || bad "lightweight setting"
close
within 10 not visible && within 15 not webview && ok "lightweight close: window gone and WebKit's web process ended" || bad "lightweight close: web view still there"
running && answers && ok "lightweight close: the app (tray) and its daemon keep running" || bad "lightweight close: app gone"
again
within 20 visible && within 20 webview && ok "opened again: the window is built again with a new web view" || bad "not rebuilt"
close
within 10 not visible && within 15 not webview || bad "shortcut setup: lightweight window not closed"
shortcut
within 20 visible && within 20 webview && ok "global shortcut: rebuilds the destroyed lightweight window" || bad "shortcut: lightweight window not rebuilt"
# Again and again: one web process at a time, and the app does not grow.
rss() { ps -o rss= -p "$APPPID" | tr -d ' '; }
first=$(rss) cycles=0 most=0
for c in 1 2 3 4 5; do
	close
	within 10 not visible || { echo "  cycle $c: still visible after close"; break; }
	within 15 not webview || { echo "  cycle $c: web process still there after close"; break; }
	again
	within 20 visible || { echo "  cycle $c: not shown again"; break; }
	within 20 webview || { echo "  cycle $c: no web process after opening"; break; }
	# By process name: with WebKit's sandbox on, bubblewrap's wrappers carry
	# "WebKitWebProcess" in their command line too.
	n=$(ps -eo comm= | grep -c '^WebKitWebProce'); [ "$n" -gt "$most" ] && most=$n
	cycles=$c
done
last=$(rss)
echo "  app memory: ${first} KB before, ${last} KB after $cycles close/open cycles; at most $most web processes"
[ "$cycles" = 5 ] && [ "$most" = 1 ] && ok "5 close/open cycles: each frees and rebuilds, one web process at a time" || bad "close/open cycles: $cycles done, up to $most web processes"
[ $((last - first)) -lt 61440 ] && ok "5 cycles: the app grows less than 60 MB" || bad "the app grew $(( (last - first) / 1024 )) MB over 5 cycles"

# The login entry carries the silent start.
set_ --launch-at-login true && grep -q 'Exec=.* --hidden$' "$entry" && ok "launch at login: the entry starts it with --hidden" || { bad "login entry without --hidden"; cat "$entry"; }
set_ --launch-silently false && ! grep -q -- '--hidden' "$entry" && ok "launch silently off: the entry is written again without --hidden" || bad "entry not rewritten"
set_ --launch-silently true && grep -q -- '--hidden' "$entry" || bad "entry not rewritten back"
set_ --launch-at-login false

# Silent start: no window; in lightweight mode not even a hidden one.
quit
start --hidden
sleep 3
not visible && not webview && ok "silent start, lightweight: no window and no web view at all" || bad "silent start built a window"
answers && ok "silent start: the daemon answers" || bad "silent start: no daemon"
shortcut
within 20 visible && within 20 webview && ok "global shortcut: creates the window after a silent lightweight start" || bad "shortcut: silent window not created"
close
within 10 not visible && within 15 not webview || bad "silent start: shortcut-created window not closed"
again
within 20 visible && ok "silent start: opened from the launcher, the window shows" || bad "silent start: cannot open"
set_ --lightweight-window false
quit
start --hidden
sleep 3
not visible && within 15 webview && ok "silent start, lightweight off: the window is built hidden (opens at once)" || bad "silent start without lightweight"
set_ --launch-silently false
quit
start --hidden
within 20 visible && ok "launch silently off: opened at login, the window shows" || bad "launch silently off: no window"
quit

# With the core running, the tray has a speed to show from its first draw,
# which can come before the tray itself is up: that ended the app on about
# every second start.
start --hidden
"$CLI" --home "$LINKER_HOME" --json core start > /dev/null || bad "the core does not start"
quit
started=0
for c in 1 2 3 4 5 6 7 8 9 10; do
	start --hidden
	sleep 1
	running && started=$((started+1))
	quit
done
[ "$started" = 10 ] && ok "started 10 times with the core running: it stays up every time" || { bad "started 10 times with the core running: up only $started times"; tail -5 "$LINKER_HOME/app.log"; }

echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ] && [ "$pass" -gt 0 ]
