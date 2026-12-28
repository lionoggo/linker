#!/bin/sh
# Tests scripts/codesign.sh with a fake codesign: it retries only on
# "The timestamp service is not available.", at most 4 tries, and keeps
# codesign's exit status. Any POSIX shell; no macOS needed.
#
#   sh scripts/codesign-test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fails=0

# The fake answers from a script of exit codes ($dir/plan, one per call)
# and records each call's arguments in $dir/calls.
cat >"$dir/codesign" <<'EOF'
#!/bin/sh
echo "$*" >>"$FAKE_DIR/calls"
n=$(wc -l <"$FAKE_DIR/calls" | tr -d " ")
code=$(sed -n "${n}p" "$FAKE_DIR/plan")
case $code in
  0) exit 0 ;;
  ts) echo "$1: The timestamp service is not available." >&2; exit 1 ;;
  *) echo "$1: errSecInternalComponent" >&2; exit "$code" ;;
esac
EOF
chmod +x "$dir/codesign"

# run <name> <expected status> <expected calls> <expected retry lines> <plan...>
run() {
  name=$1 want=$2 calls=$3 retries=$4; shift 4
  : >"$dir/calls"
  printf '%s\n' "$@" >"$dir/plan"
  FAKE_DIR=$dir CODESIGN="$dir/codesign" CODESIGN_RETRY_PAUSES="0 0 0" \
    sh "$here/codesign.sh" --force --timestamp --sign "Test ID" "my app.app" 2>"$dir/err"
  got=$?
  n=$(wc -l <"$dir/calls" | tr -d ' ')
  r=$(grep -c "trying again" "$dir/err")
  args=$(sed -n 1p "$dir/calls")
  if [ "$got" = "$want" ] && [ "$n" = "$calls" ] && [ "$r" = "$retries" ] && [ "$args" = "--force --timestamp --sign Test ID my app.app" ]; then
    echo "PASS $name"
  else
    echo "FAIL $name: status $got (want $want), $n calls (want $calls), $r retry lines (want $retries), args [$args]"
    sed 's/^/    /' "$dir/err"
    fails=$((fails + 1))
  fi
}

run "signs at once" 0 1 0 0
run "retries the timestamp error, then signs" 0 3 2 ts ts 0
run "gives up after 4 tries" 1 4 3 ts ts ts ts
run "any other error fails at once, with its status" 3 1 0 3
run "another error after a retry still fails at once" 5 2 1 ts 5

# The defaults are 4 tries with 20, 40 and 80 s pauses: check the log line
# without waiting (a fake sleep on PATH).
cat >"$dir/sleep" <<'EOF'
#!/bin/sh
echo "slept $1" >>"$FAKE_DIR/slept"
EOF
chmod +x "$dir/sleep"
: >"$dir/calls"; : >"$dir/slept"
printf '%s\n' ts ts ts 0 >"$dir/plan"
PATH="$dir:$PATH" FAKE_DIR=$dir sh "$here/codesign.sh" --sign - x 2>"$dir/err"
got=$?
if [ "$got" = 0 ] && [ "$(tr '\n' ' ' <"$dir/slept")" = "slept 20 slept 40 slept 80 " ] &&
  grep -q "the timestamp service is not available (try 3 of 4); trying again in 80s" "$dir/err"; then
  echo "PASS default pauses 20, 40, 80 s and the log line"
else
  echo "FAIL default pauses: status $got, $(tr '\n' ' ' <"$dir/slept")"
  sed 's/^/    /' "$dir/err"
  fails=$((fails + 1))
fi

[ "$fails" -eq 0 ] && echo "RESULT pass" || { echo "RESULT $fails failed"; exit 1; }
