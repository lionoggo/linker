#!/bin/sh
# Core benchmark: Linker against mihomo, Concord and the official sing-box,
# on this Linux machine, in private network namespaces (no real nodes, no
# internet traffic while measuring). See docs/benchmark.md.
#
#   make bench                     the full set, 5 rounds (about 6 hours)
#   make bench QUICK=1             without the memory-under-load test
#   make bench SOAK=24h            one core under steady traffic for 24 h
#
# Environment:
#   CLIENTS      cores to measure (default linker,mihomo,concord,sing-box;
#                SOAK takes the first)
#   RUNS         rounds (default 5)
#   QUICK        1: leave out the 15-minute memory-under-load test
#   TUN          0: leave out the TUN-mode measurements
#   SOAK         a duration (24h, 30m): run the soak test instead
#   BENCH_OUT    results folder (default bench-results/<UTC time>)
#   BENCH_CACHE  downloaded cores (default ~/.cache/linker-bench)
#   BENCH_FLAGS  more flags for `bench run` (--cpus, --mem-load, ...)
#   BENCH_KEEP   1: keep the work folder with the cores' logs
#   RESUME       1: go on with an interrupted run in BENCH_OUT (same settings)
#   LINKER_BIN   linker binary (default bin/linker from make build)
#
# Needs Linux, root (sudo is used when not root), iperf3, ip, nsenter,
# unshare and taskset. Downloads the pinned cores (scripts/bench/cores.json)
# before the measuring starts.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
BIN=${LINKER_BIN:-$ROOT/bin/linker}
CACHE=${BENCH_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/linker-bench}
OUT=${BENCH_OUT:-$ROOT/bench-results/$(date -u +%Y%m%d-%H%M%S)}
CLIENTS=${CLIENTS:-linker,mihomo,concord,sing-box}
RUNS=${RUNS:-5}

die() { echo "bench: $*" >&2; exit 2; }
[ "$(uname -s)" = Linux ] || die "Linux only"
[ -x "$BIN" ] || die "no linker binary at $BIN (run make build)"
for t in iperf3 ip nsenter unshare taskset go; do command -v $t > /dev/null || die "$t not found"; done
SUDO=
[ "$(id -u)" = 0 ] || SUDO=sudo

mkdir -p "$CACHE" "$OUT"
(cd "$ROOT" && go build -o "$CACHE/bench" ./scripts/bench)
"$CACHE/bench" fetch --cache "$CACHE" --clients "$CLIENTS"

set -- --linker "$BIN" --cache "$CACHE" --out "$OUT" --clients "$CLIENTS" --runs "$RUNS"
[ "${QUICK:-0}" = 1 ] && set -- "$@" --quick
[ "${TUN:-1}" = 0 ] && set -- "$@" --tun=false
[ "${RESUME:-0}" = 1 ] && set -- "$@" --resume
# shellcheck disable=SC2086
if [ -n "${SOAK:-}" ]; then
	$SUDO env BENCH_KEEP="${BENCH_KEEP:-0}" unshare -n "$CACHE/bench" soak "$@" --duration "$SOAK" ${BENCH_FLAGS:-}
else
	$SUDO env BENCH_KEEP="${BENCH_KEEP:-0}" unshare -n "$CACHE/bench" run "$@" ${BENCH_FLAGS:-}
fi
[ -z "$SUDO" ] || $SUDO chown -R "$(id -u):$(id -g)" "$OUT"
echo "bench: results in $OUT"
