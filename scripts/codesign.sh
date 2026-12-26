#!/bin/sh
# codesign with retries for one error: "The timestamp service is not
# available." With --timestamp, codesign asks Apple's timestamp server,
# which now and then does not answer for a minute or two (release builds
# failed on it, and re-running the job passed). Any other error fails at
# once, with codesign's own exit status.
#
#   sh scripts/codesign.sh <codesign arguments>
#
# CODESIGN is the program to run (default codesign); CODESIGN_RETRY_PAUSES
# the seconds to wait before each retry (default "20 40 80": 4 tries).
set -u
prog=${CODESIGN:-codesign}
pauses=${CODESIGN_RETRY_PAUSES-20 40 80}
err=$(mktemp "${TMPDIR:-/tmp}/codesign.XXXXXX") || exit 1
trap 'rm -f "$err"' EXIT
tries=$(( $(echo $pauses | wc -w) + 1 ))
try=1
for pause in $pauses last; do
  "$prog" "$@" 2>"$err"
  status=$?
  cat "$err" >&2
  [ "$status" -eq 0 ] && exit 0
  if [ "$pause" = last ] || ! grep -q "timestamp service is not available" "$err"; then
    exit "$status"
  fi
  echo "codesign: the timestamp service is not available (try $try of $tries); trying again in ${pause}s" >&2
  sleep "$pause"
  try=$((try + 1))
done
