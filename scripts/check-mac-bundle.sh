#!/bin/sh
# Checks a built Linker.app for the Linker Helper the app registers with
# SMAppService (macOS 13+):
#
#   sh scripts/check-mac-bundle.sh bin/Linker.app
#
# - Contents/Library/LaunchDaemons holds exactly one <label>.daemon.plist,
#   valid, whose Label is its file name;
# - BundleProgram is the bundled linker CLI, present and executable, run as
#   `helper run --label <label> --managed`;
# - AssociatedBundleIdentifiers names this app's bundle id;
# - the app and the CLI pass codesign --verify --strict; signed with a
#   Developer ID, both carry the same Team ID and the hardened runtime
#   (SMAppService runs only a daemon signed like its app).
# make app runs it; CI runs make app. macOS only (plutil, codesign).
set -eu
app=${1:?usage: check-mac-bundle.sh <path to .app>}
fail() { echo "check-mac-bundle: $*" >&2; exit 1; }
[ "$(uname)" = Darwin ] || fail "macOS only"
[ -d "$app" ] || fail "no app at $app"

dir="$app/Contents/Library/LaunchDaemons"
set -- "$dir"/*.daemon.plist
[ $# -eq 1 ] && [ -f "$1" ] || fail "want exactly one <label>.daemon.plist in $dir"
plist=$1
plutil -lint "$plist" >/dev/null || fail "$plist is not a valid plist"
get() { plutil -extract "$1" raw -o - "$plist" 2>/dev/null || true; }

label=$(get Label)
[ "$label.plist" = "$(basename "$plist")" ] || fail "Label $label does not match the file name $(basename "$plist")"
case "$label" in *.daemon) ;; *) fail "Label $label does not end in .daemon" ;; esac
helper_label=${label%.daemon}

prog=$(get BundleProgram)
[ "$prog" = Contents/Resources/linker ] || fail "BundleProgram is $prog, want Contents/Resources/linker"
[ -x "$app/$prog" ] || fail "BundleProgram $prog is not an executable in the app"
args=""
i=0
while a=$(plutil -extract "ProgramArguments.$i" raw -o - "$plist" 2>/dev/null); do
  args="$args $a"
  i=$((i + 1))
done
[ "$args" = " linker helper run --label $helper_label --managed" ] || fail "ProgramArguments are \"$args\""

id=$(plutil -extract CFBundleIdentifier raw -o - "$app/Contents/Info.plist")
assoc=$(get AssociatedBundleIdentifiers.0)
[ "$assoc" = "$id" ] || fail "AssociatedBundleIdentifiers names $assoc, the app is $id"
[ "$(get RunAtLoad)" = true ] && [ "$(get KeepAlive)" = true ] || fail "RunAtLoad and KeepAlive must be true"

codesign --verify --strict "$app" || fail "the app's signature does not verify"
codesign --verify --strict "$app/$prog" || fail "the CLI's signature does not verify"
team() { codesign -dv "$1" 2>&1 | sed -n 's/^TeamIdentifier=//p'; }
flags() { codesign -dv "$1" 2>&1 | sed -n 's/^CodeDirectory.*flags=\([^ ]*\).*/\1/p'; }
app_team=$(team "$app")
cli_team=$(team "$app/$prog")
if [ -n "$app_team" ] && [ "$app_team" != "not set" ]; then
  [ "$cli_team" = "$app_team" ] || fail "the CLI is signed by another team than the app"
  case "$(flags "$app/$prog")" in *runtime*) ;; *) fail "the CLI is signed without the hardened runtime" ;; esac
  echo "check-mac-bundle: $label ok (Developer ID signed)"
else
  echo "check-mac-bundle: $label ok (ad hoc signed: SMAppService may refuse it; the app falls back to the password install)"
fi
