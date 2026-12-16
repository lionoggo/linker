#!/bin/sh
# Install the tested Preview Helper and capture a bounded acceptance window.
# Capture-only by default. --run-trial starts the bounded owner-user trial,
# which temporarily switches networking and restores it before returning.
set -eu
umask 077

CLI='/Users/lionoggo/Workspaces/linker/bin/Linker Preview.app/Contents/Resources/linker'
EXPECTED='3ea1383be69ea03643000d3f5e72e0ead84ef5f5e6feda20e9675ba1eacec80d'
OWNER_UID=${SUDO_UID:-0}
OWNER_GID=${SUDO_GID:-0}
case "${1:-}" in
    ''|--run-trial) ;;
    *) echo 'Usage: sudo sh tailscale-dns-capture.sh [--run-trial]' >&2; exit 1 ;;
esac
if [ "$(id -u)" -ne 0 ] || [ "$OWNER_UID" -le 0 ]; then
    echo 'Run this script with sudo from the account performing acceptance.' >&2
    exit 1
fi
ACTUAL=$(/usr/bin/shasum -a 256 "$CLI" | awk '{print $1}')
if [ "$ACTUAL" != "$EXPECTED" ]; then
    echo 'Preview binary changed; rebuild and verify the acceptance script before proceeding.' >&2
    exit 1
fi
HELPER='/Library/PrivilegedHelperTools/dev.linker.helper.preview'
if [ ! -f "$HELPER" ] || [ "$(/usr/bin/shasum -a 256 "$HELPER" | awk '{print $1}')" != "$EXPECTED" ]; then
    "$CLI" helper install --label dev.linker.helper.preview --owner-uid "$OWNER_UID"
fi

OUT=$(mktemp -d /tmp/linker-ts-capture.XXXXXX)
# Keep the directory root-owned during capture to prevent replacement of paths.
chmod 711 "$OUT"
touch "$OUT/stop" "$OUT/pid" "$OUT/capture.log" "$OUT/filter.log" \
    "$OUT/root-stop-request" "$OUT/root-stop-result"
printf '{"source_sha256":"%s","helper_sha256":"%s"}\n' "$ACTUAL" \
    "$(/usr/bin/shasum -a 256 "$HELPER" | awk '{print $1}')" >"$OUT/helper.json"
chown "$OWNER_UID:$OWNER_GID" "$OUT/stop" "$OUT/pid" "$OUT/capture.log" "$OUT/filter.log" "$OUT/helper.json" "$OUT/root-stop-request" "$OUT/root-stop-result"
chmod 600 "$OUT/stop" "$OUT/pid" "$OUT/capture.log" "$OUT/filter.log" "$OUT/helper.json" "$OUT/root-stop-request" "$OUT/root-stop-result"
CAPTURE_PID=''
FILTER_PID=''
TRIAL_PID=''
FILTER_STATUS=1
PIPELINE_OK=1
serve_stop_request() {
    if [ ! -s "$OUT/root-stop-request" ] || [ -s "$OUT/root-stop-result" ]; then
        return
    fi
    # The owner cannot choose a PID or command: only this fixed executable is
    # eligible, after the trial has checked the gateway and stopped the GUI.
    PIDS=$(/bin/ps -axo pid=,comm= | awk '$2 == "/Applications/FlClash.app/Contents/MacOS/FlClashCore" {print $1}')
    for pid in $PIDS; do
        if [ "$(/bin/ps -p "$pid" -o comm=)" = "/Applications/FlClash.app/Contents/MacOS/FlClashCore" ]; then
            /bin/kill -TERM "$pid" 2>/dev/null || true
        fi
    done
    tries=30
    while [ "$tries" -gt 0 ]; do
        remaining=$(/bin/ps -axo comm= | awk '$0 == "/Applications/FlClash.app/Contents/MacOS/FlClashCore" {print}')
        if [ -z "$remaining" ]; then
            printf 'stopped\n' >"$OUT/root-stop-result"
            return
        fi
        sleep .1
        tries=$((tries - 1))
    done
    printf 'failed\n' >"$OUT/root-stop-result"
}
wait_filter() {
    if [ -n "$FILTER_PID" ]; then
        # Drain a healthy producer for at most five seconds. A failed producer
        # may never have opened the FIFO, so terminate its blocked reader now.
        tries=50
        if [ "$PIPELINE_OK" -ne 1 ]; then tries=0; fi
        while kill -0 "$FILTER_PID" 2>/dev/null && [ "$tries" -gt 0 ]; do
            sleep .1
            tries=$((tries - 1))
        done
        if kill -0 "$FILTER_PID" 2>/dev/null; then
            PIPELINE_OK=0
            kill -TERM "$FILTER_PID" 2>/dev/null || true
            tries=10
            while kill -0 "$FILTER_PID" 2>/dev/null && [ "$tries" -gt 0 ]; do
                sleep .1
                tries=$((tries - 1))
            done
            if kill -0 "$FILTER_PID" 2>/dev/null; then
                kill -KILL "$FILTER_PID" 2>/dev/null || true
            fi
        fi
        if wait "$FILTER_PID" 2>/dev/null; then FILTER_STATUS=0; else FILTER_STATUS=$?; fi
        FILTER_PID=''
    fi
}
stop_capture() {
    if [ -n "$CAPTURE_PID" ]; then
        kill -INT "$CAPTURE_PID" 2>/dev/null || true
        tries=20
        while kill -0 "$CAPTURE_PID" 2>/dev/null && [ "$tries" -gt 0 ]; do
            sleep .1
            tries=$((tries - 1))
        done
        if kill -0 "$CAPTURE_PID" 2>/dev/null; then
            PIPELINE_OK=0
            kill -KILL "$CAPTURE_PID" 2>/dev/null || true
        fi
        if wait "$CAPTURE_PID" 2>/dev/null; then :; else PIPELINE_OK=0; fi
        CAPTURE_PID=''
    fi
    wait_filter
}
cleanup() {
    if [ -n "$TRIAL_PID" ] && kill -0 "$TRIAL_PID" 2>/dev/null; then
        kill -TERM "$TRIAL_PID" 2>/dev/null || true
        wait "$TRIAL_PID" 2>/dev/null || true
    fi
    stop_capture
    if [ "$PIPELINE_OK" -eq 1 ] && [ "$FILTER_STATUS" -eq 0 ]; then
        python3 /Users/lionoggo/Workspaces/linker/scripts/capture_receipt.py "$OUT" \
            --filter-status "$FILTER_STATUS" --complete || PIPELINE_OK=0
    fi
    if [ -p "$OUT/raw.pipe" ]; then
        rm "$OUT/raw.pipe"
    fi
    for file in headers.pcapng stop pid capture.log filter.log helper.json trial.log root-stop-request root-stop-result completion.json capture-started; do
        if [ -f "$OUT/$file" ]; then
            chown "$OWNER_UID:$OWNER_GID" "$OUT/$file"
            chmod 600 "$OUT/$file"
        fi
    done
    chown "$OWNER_UID:$OWNER_GID" "$OUT"
    chmod 700 "$OUT"
    echo "Capture finished: $OUT"
    if [ "$PIPELINE_OK" -ne 1 ] || [ "$FILTER_STATUS" -ne 0 ]; then
        echo 'Capture pipeline was incomplete; acceptance must fail.' >&2
        exit 1
    fi
}
trap cleanup EXIT
trap 'exit 130' HUP INT TERM

# PKTAP may raise snaplen. Enforce the saved header bound in a streaming filter;
# the full packet stream is never written to a regular file.
mkfifo "$OUT/raw.pipe"
python3 /Users/lionoggo/Workspaces/linker/scripts/pcapng-headers.py \
    <"$OUT/raw.pipe" >"$OUT/headers.pcapng" 2>"$OUT/filter.log" &
FILTER_PID=$!
python3 -c 'import time;print(time.time())' >"$OUT/capture-started"
python3 -c 'import os,signal,sys; signal.signal(signal.SIGINT,signal.SIG_DFL); signal.signal(signal.SIGTERM,signal.SIG_DFL); os.execv("/usr/sbin/tcpdump", ["/usr/sbin/tcpdump","-i","pktap,all","-n","-s","128","-U","-w",sys.argv[1],"port 53 or port 853 or port 443 or net 100.64.0.0/10 or net fd7a:115c:a1e0::/48"])' "$OUT/raw.pipe" \
    >"$OUT/capture.log" 2>&1 &
CAPTURE_PID=$!
printf '%s\n' "$CAPTURE_PID" >"$OUT/pid"
sleep 1
if ! kill -0 "$CAPTURE_PID" 2>/dev/null || ! kill -0 "$FILTER_PID" 2>/dev/null; then
    echo 'Capture failed to start; inspect capture.log. Network state was not changed.' >&2
    exit 1
fi
chown "$OWNER_UID:$OWNER_GID" "$OUT/headers.pcapng"
chmod 600 "$OUT/headers.pcapng"
echo "Capture started: $OUT"
if [ "${1:-}" = "--run-trial" ]; then
    echo 'Running the bounded Preview TUN trial; FlClash will be restored afterward.'
    /usr/bin/sudo -u "#$OWNER_UID" python3 \
        /Users/lionoggo/Workspaces/linker/scripts/tailscale-preview-acceptance.py \
        trial --capture "$OUT" >"$OUT/trial.log" 2>&1 &
    TRIAL_PID=$!
    while kill -0 "$TRIAL_PID" 2>/dev/null; do
        if ! kill -0 "$CAPTURE_PID" 2>/dev/null || ! kill -0 "$FILTER_PID" 2>/dev/null; then
            PIPELINE_OK=0
            kill -TERM "$TRIAL_PID" 2>/dev/null || true
            break
        fi
        serve_stop_request
        sleep .1
    done
    if wait "$TRIAL_PID"; then
        RESULT=0
    else
        RESULT=$?
    fi
    cat "$OUT/trial.log"
    exit "$RESULT"
fi
echo 'Leave this terminal open and report the path. Automatically stops after 15 minutes.'
echo 'Ctrl-C stops only this capture. The agent may also fill the stop marker.'
SECONDS_LEFT=900
while [ "$SECONDS_LEFT" -gt 0 ] && [ ! -s "$OUT/stop" ]; do
    if ! kill -0 "$CAPTURE_PID" 2>/dev/null || ! kill -0 "$FILTER_PID" 2>/dev/null; then
        PIPELINE_OK=0
        exit 1
    fi
    serve_stop_request
    sleep 1
    SECONDS_LEFT=$((SECONDS_LEFT - 1))
done
