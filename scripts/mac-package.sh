#!/bin/sh
# Packages the Mac app for a release (macOS only):
#
#   dist/Linker_<version>_macos.dmg            universal (Apple silicon + Intel), drag to Applications
#   dist/Linker_<version>_macos_universal.zip  the same app, zipped
#   dist/Linker_<version>_macos_arm64.zip      Apple silicon only
#   dist/Linker_<version>_macos_amd64.zip      Intel only
#
#   scripts/mac-package.sh v0.2.0
#
# Signing: with LINKER_SIGN_IDENTITY set to a "Developer ID Application"
# identity in the keychain, the apps and the DMG are signed with it (hardened
# runtime); with LINKER_NOTARY_PROFILE also set (a notarytool keychain
# profile, see `xcrun notarytool store-credentials`), Apple notarizes all
# three apps (one submission) and the DMG, the tickets are stapled, and
# Gatekeeper must accept each app before it is zipped: every zip and the
# DMG open without a warning. A notarization or assessment that fails
# fails the script. LINKER_NOTARY_KEYCHAIN names the keychain holding that
# profile (default: the login keychain). Without an identity everything is
# signed ad hoc: the first open needs right-click > Open.
set -eu

# Zips hold the files alone: no resource forks, extended attributes,
# quarantine or ACLs. A Mac that has used the files (a self-hosted runner,
# a maintainer's Mac) has extended attributes on them; ditto would store
# them as ._ files beside each one, which Finder merges back but unzip
# leaves inside the app, and the signature check then fails. The
# signature and the stapled ticket live in the files themselves.
ZIP_PLAIN="--norsrc --noextattr --noqtn --noacl"
VERSION=${1:?usage: scripts/mac-package.sh <version>}
ID=${LINKER_SIGN_IDENTITY:-}
PROFILE=${LINKER_NOTARY_PROFILE:-}
KC=${LINKER_NOTARY_KEYCHAIN:+--keychain $LINKER_NOTARY_KEYCHAIN}
cd "$(dirname "$0")/.."
rm -rf dist && mkdir -p dist
base="Linker_${VERSION}_macos"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

sign() { # sign <path> [extra codesign flags]
  p=$1; shift
  if [ -n "$ID" ]; then
    sh scripts/codesign.sh --force --options runtime --timestamp "$@" --sign "$ID" "$p"
  else
    codesign --force "$@" --sign - "$p"
  fi
}

# notarize <file>: submit, then poll until Apple decides. Each request is
# retried, so a dropped connection does not lose a submission.
notarize() {
  id=""
  for try in 1 2 3 4 5; do
    id=$(xcrun notarytool submit "$1" --keychain-profile "$PROFILE" $KC --output-format json 2>dist/notary.err |
      sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p') && [ -n "$id" ] && break
    echo "submitting $1 failed (try $try): $(tail -n 2 dist/notary.err 2>/dev/null | tr '\n' ' '); retrying" >&2
    sleep 15
  done
  [ -n "$id" ] || { echo "could not submit $1 for notarization" >&2; exit 1; }
  echo "submitted $1: $id"
  for i in $(seq 1 240); do
    st=$(xcrun notarytool info "$id" --keychain-profile "$PROFILE" $KC --output-format json 2>/dev/null |
      sed -n 's/.*"status" *: *"\([^"]*\)".*/\1/p')
    case "$st" in
      Accepted) echo "notarized $1"; rm -f dist/notary.err; return 0 ;;
      Invalid | Rejected)
        xcrun notarytool log "$id" --keychain-profile "$PROFILE" $KC >&2 || true
        echo "notarization of $1: $st" >&2
        exit 1
        ;;
    esac
    sleep 15
  done
  echo "notarization of $1 still not done after an hour: $id" >&2
  exit 1
}

# One app per architecture (make app signs each). They are zipped only
# after notarization, below.
for arch in arm64 amd64; do
  GOARCH=$arch make app VERSION="$VERSION" >/dev/null
  test "$(lipo -archs bin/Linker.app/Contents/MacOS/linker-app)" = "$(echo $arch | sed s/amd64/x86_64/)"
  rm -rf "dist/$arch.app" && ditto bin/Linker.app "dist/$arch.app"
done

# The universal app: the arm64 bundle with both executables lipo'd together.
ditto dist/arm64.app dist/Linker.app
for f in Contents/MacOS/linker-app Contents/Resources/linker; do
  lipo -create "dist/arm64.app/$f" "dist/amd64.app/$f" -output "dist/Linker.app/$f"
done
lipo -archs dist/Linker.app/Contents/MacOS/linker-app
sign dist/Linker.app/Contents/Resources/linker
sign dist/Linker.app
mv dist/Linker.app dist/universal.app
for a in universal arm64 amd64; do
  codesign --verify --strict --deep "dist/$a.app"
  sh scripts/check-mac-bundle.sh "dist/$a.app"
done

if [ -n "$ID" ] && [ -n "$PROFILE" ]; then
  # All three apps in one submission: Apple issues a ticket for each.
  echo "==> notarizing the apps"
  for a in universal arm64 amd64; do
    mkdir -p "$work/notarize/$a" && ditto "dist/$a.app" "$work/notarize/$a/Linker.app"
  done
  ditto -c -k $ZIP_PLAIN --keepParent "$work/notarize" dist/notarize.zip
  notarize dist/notarize.zip
  rm -rf dist/notarize.zip "$work/notarize"
  for a in universal arm64 amd64; do
    xcrun stapler staple "dist/$a.app"
    xcrun stapler validate "dist/$a.app"
    # Gatekeeper's verdict on the app as it will be zipped, without the
    # origin line (the identity's name).
    out=$(spctl --assess -vv --type exec "dist/$a.app" 2>&1) ||
      { echo "$out" | grep -v '^origin=' >&2; echo "Gatekeeper rejects the $a app" >&2; exit 1; }
    case "$out" in
      *"source=Notarized Developer ID"*) echo "$a app: notarized and stapled" ;;
      *) echo "$out" | grep -v '^origin=' >&2; echo "the $a app is not notarized" >&2; exit 1 ;;
    esac
  done
fi

# The zips, each holding Linker.app as it was checked above.
for a in universal arm64 amd64; do
  rm -rf "$work/zip" && mkdir -p "$work/zip"
  ditto "dist/$a.app" "$work/zip/Linker.app"
  ditto -c -k $ZIP_PLAIN --keepParent "$work/zip/Linker.app" "dist/${base}_$a.zip"
done
rm -rf "$work/zip" dist/arm64.app dist/amd64.app
mv dist/universal.app dist/Linker.app

echo "==> making the DMG"
# A window with the app on the left and Applications on the right (dmgbuild
# writes the layout without a Finder, so it works on CI); without dmgbuild
# (no network for pip) a plain DMG with the same two items.
dmg="dist/${base}.dmg"
if python3 -m venv "$work/venv" >/dev/null 2>&1 &&
  "$work/venv/bin/pip" install --quiet --disable-pip-version-check "dmgbuild>=1.6,<2" >/dev/null 2>&1 &&
  "$work/venv/bin/python" -m dmgbuild -s scripts/mac-dmg-settings.py -D app=dist/Linker.app Linker "$dmg"; then
  :
else
  echo "==> plain DMG (no dmgbuild)"
  mkdir -p "$work/stage"
  ditto dist/Linker.app "$work/stage/Linker.app"
  ln -s /Applications "$work/stage/Applications"
  hdiutil create -quiet -volname Linker -srcfolder "$work/stage" -ov -format ULMO "$dmg"
fi
if [ -n "$ID" ]; then
  sh scripts/codesign.sh --force --timestamp --sign "$ID" "$dmg"
  if [ -n "$PROFILE" ]; then
    notarize "$dmg"
    xcrun stapler staple "$dmg"
  fi
fi
hdiutil verify -quiet "$dmg"
# The app as it lands from the DMG must still verify (Finder metadata on the
# bundle, for one, breaks the signature: the "damaged app" message).
mnt="$work/mnt"
hdiutil attach -nobrowse -readonly -mountpoint "$mnt" "$dmg" >/dev/null
codesign --verify --strict --deep "$mnt/Linker.app" || { hdiutil detach "$mnt" >/dev/null; exit 1; }
hdiutil detach "$mnt" >/dev/null
rm -rf dist/Linker.app

if [ -n "$ID" ] && [ -n "$PROFILE" ]; then
  # Gatekeeper's verdict, without the origin line (the identity's name).
  out=$(spctl --assess -vv --type open --context context:primary-signature "$dmg" 2>&1) ||
    { echo "$out" | grep -v '^origin=' >&2; exit 1; }
  echo "$out" | grep -v '^origin='
fi
ls -l dist
