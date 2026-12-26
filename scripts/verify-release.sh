#!/usr/bin/env bash
# verify-release.sh checks a published release's packages on this machine:
# checksums, build attestations (each file was built by this repository's
# release workflow: `gh attestation verify`), the version every binary
# reports, and per platform the
# packaging (macOS: notarized DMG and app; Linux: .deb metadata, AppImage
# contents; Windows: the CLI runs). Every check is run and reported, then
# the script fails if any of them failed.
#
#   scripts/verify-release.sh v0.3.5                 # download and check
#   scripts/verify-release.sh v0.3.5 --dir ./dl      # check files already there
#   scripts/verify-release.sh v0.3.5 --signed false  # no Developer ID build: notarization only warned
#   scripts/verify-release.sh v0.5.0 --attested false  # a release before attestations: only warned
#
# Downloads use the REST API through `gh api` (GH_TOKEN in Actions), never
# `gh release download`. --repo defaults to $GITHUB_REPOSITORY, then the
# origin remote. The results go to $GITHUB_STEP_SUMMARY when set, and to
# the terminal always.
set -u

VERSION=${1:-}
case "$VERSION" in v[0-9]*.[0-9]*.[0-9]*) ;; *)
  echo "usage: $0 vX.Y.Z [--dir DIR] [--signed true|false] [--attested true|false] [--repo OWNER/NAME]" >&2; exit 2 ;;
esac
shift
DIR="" SIGNED=true ATTESTED=true REPO=${GITHUB_REPOSITORY:-}
while [ $# -gt 0 ]; do
  case "$1" in
    --dir) DIR=$2; shift 2 ;;
    --signed) SIGNED=$2; shift 2 ;;
    --attested) ATTESTED=$2; shift 2 ;;
    --repo) REPO=$2; shift 2 ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
done
if [ -z "$REPO" ]; then
  REPO=$(git remote get-url origin 2>/dev/null | sed -E 's#^.*github\.com[:/]##; s#\.git$##; s#^.*/git/##')
fi
PLAIN=${VERSION#v}

case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  MINGW* | MSYS* | CYGWIN*) OS=windows ;;
  *) echo "unsupported system $(uname -s)" >&2; exit 2 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  arm64 | aarch64) ARCH=arm64 ;;
  *) echo "unsupported architecture $(uname -m)" >&2; exit 2 ;;
esac

WORK=$(mktemp -d)
trap 'cleanup' EXIT
MOUNT=""
cleanup() {
  [ -n "$MOUNT" ] && hdiutil detach -quiet "$MOUNT" >/dev/null 2>&1
  rm -rf "$WORK"
}

ROWS="" FAILED=0
# result STATUS CHECK DETAIL: STATUS is ok, fail or warn.
result() {
  local icon
  case "$1" in ok) icon="✅" ;; warn) icon="⚠️" ;; *) icon="❌"; FAILED=$((FAILED + 1)) ;; esac
  printf '%s %s: %s\n' "$icon" "$2" "$3"
  ROWS="$ROWS| $icon | $2 | ${3//|/\\|} |
"
}

# The files this machine checks.
CLI="linker_${VERSION}_${OS}_${ARCH}.tar.gz"
[ "$OS" = windows ] && CLI="linker_${VERSION}_${OS}_${ARCH}.zip"
FILES="SHA256SUMS $CLI"
case "$OS" in
  # Every Mac zip, whatever this Mac is: Gatekeeper and the ticket can be
  # checked for another architecture's app too.
  darwin) FILES="$FILES Linker_${VERSION}_macos.dmg Linker_${VERSION}_macos_universal.zip Linker_${VERSION}_macos_arm64.zip Linker_${VERSION}_macos_amd64.zip" ;;
  linux) FILES="$FILES Linker_${VERSION}_linux_${ARCH}.deb Linker_${VERSION}_linux_${ARCH}.rpm Linker_${VERSION}_linux_${ARCH}.AppImage linker_${VERSION}_openwrt_${ARCH}.ipk linker_${VERSION}_openwrt_${ARCH}.apk" ;;
  windows) FILES="$FILES Linker_${VERSION}_windows_${ARCH}.exe" ;;
esac

# Download through REST: the release by tag, then each asset by id.
if [ -z "$DIR" ]; then
  DIR="$WORK/dl"
  mkdir -p "$DIR"
  assets=$(gh api "repos/$REPO/releases/tags/$VERSION" --jq '.assets[] | "\(.id) \(.name)"') ||
    { result fail "release" "cannot read release $VERSION of $REPO"; assets=""; }
  for f in $FILES; do
    id=$(printf '%s\n' "$assets" | awk -v n="$f" '$2 == n {print $1}')
    if [ -z "$id" ]; then
      continue # reported as missing below
    fi
    gh api -H "Accept: application/octet-stream" "repos/$REPO/releases/assets/$id" > "$DIR/$f" ||
      { rm -f "$DIR/$f"; result fail "$f" "download failed"; }
  done
fi

have() { [ -s "$DIR/$1" ]; }
for f in $FILES; do
  have "$f" || result fail "$f" "not in the release"
done

# Checksums: each file against its SHA256SUMS line.
if have SHA256SUMS; then
  for f in $FILES; do
    [ "$f" = SHA256SUMS ] && continue
    have "$f" || continue
    want=$(awk -v n="$f" '$2 == n || $2 == "*"n {print $1}' "$DIR/SHA256SUMS")
    if command -v sha256sum >/dev/null; then got=$(sha256sum "$DIR/$f" | cut -d' ' -f1); else got=$(shasum -a 256 "$DIR/$f" | cut -d' ' -f1); fi
    if [ -z "$want" ]; then
      result fail "checksum $f" "no line in SHA256SUMS"
    elif [ "$want" = "$got" ]; then
      result ok "checksum $f" "matches SHA256SUMS"
    else
      result fail "checksum $f" "SHA256 $got, SHA256SUMS says $want"
    fi
  done
fi

# Attestations: each file was built by this repository's release workflow
# (the signature's certificate names the repository and the workflow).
# Without --attested true a missing one is only warned about.
if [ "$ATTESTED" = true ] && ! gh attestation verify --help >/dev/null 2>&1; then
  result fail "attestations" "this gh cannot verify attestations (gh attestation verify, gh 2.49 or newer)"
elif [ "$ATTESTED" = true ] || gh attestation verify --help >/dev/null 2>&1; then
  for f in $FILES; do
    have "$f" || continue
    if out=$(gh attestation verify "$DIR/$f" --repo "$REPO" --signer-workflow "$REPO/.github/workflows/release.yml" 2>&1); then
      result ok "attestation $f" "built by $REPO's release workflow"
    elif [ "$ATTESTED" = true ]; then
      result fail "attestation $f" "$(printf '%s' "$out" | tr '\n' ' ' | cut -c1-160)"
    else
      result warn "attestation $f" "none that verifies (--attested false)"
    fi
  done
fi

# version_of BIN LABEL: BIN reports this release's version.
version_of() {
  local out
  if [ ! -x "$1" ]; then
    result fail "$2" "no executable at ${1#"$WORK"/}"
    return
  fi
  out=$("$1" version 2>&1)
  case "$out" in
    *"\"$VERSION\""* | *" $VERSION"* | "$VERSION") result ok "$2" "reports $VERSION" ;;
    *) result fail "$2" "reports $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-120), want $VERSION" ;;
  esac
}

unzip_to() { # unzip_to ZIP DIR
  mkdir -p "$2"
  if command -v unzip >/dev/null; then
    unzip -q "$1" -d "$2"
  else
    powershell -NoProfile -Command "Expand-Archive -LiteralPath '$(cygpath -w "$1")' -DestinationPath '$(cygpath -w "$2")'"
  fi
}

# The CLI package.
if have "$CLI"; then
  mkdir -p "$WORK/cli"
  base="linker_${VERSION}_${OS}_${ARCH}"
  if [ "$OS" = windows ]; then
    unzip_to "$DIR/$CLI" "$WORK/cli" && version_of "$WORK/cli/$base/linker-windows-$ARCH.exe" "CLI $CLI"
  else
    tar -xzf "$DIR/$CLI" -C "$WORK/cli" && version_of "$WORK/cli/$base/linker-$OS-$ARCH" "CLI $CLI"
  fi
fi

# check_app APP LABEL [ARCHS]: a Linker.app's version and, with ARCHS (as
# lipo prints them, e.g. "x86_64" or "x86_64 arm64"), its architectures;
# with a Developer ID build its notarization. An app this Mac cannot run
# is not run: its CLI's architecture is checked instead.
check_app() {
  local app=$1 label=$2 want=${3:-} v out got host
  v=$(/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" "$app/Contents/Info.plist" 2>/dev/null)
  if [ "$v" = "$PLAIN" ]; then result ok "$label version" "CFBundleShortVersionString $v"; else result fail "$label version" "CFBundleShortVersionString '$v', want $PLAIN"; fi
  if [ -n "$want" ]; then
    got=$(lipo -archs "$app/Contents/MacOS/linker-app" 2>/dev/null)
    if [ "$(printf '%s\n' $got | sort | tr '\n' ' ')" = "$(printf '%s\n' $want | sort | tr '\n' ' ')" ]; then
      result ok "$label architecture" "$got"
    else
      result fail "$label architecture" "'$got', want $want"
    fi
  fi
  host=$(echo "$ARCH" | sed s/amd64/x86_64/)
  case " $(lipo -archs "$app/Contents/Resources/linker" 2>/dev/null) " in
    *" $host "*) version_of "$app/Contents/Resources/linker" "$label bundled CLI" ;;
    *) result ok "$label bundled CLI" "$(lipo -archs "$app/Contents/Resources/linker" 2>/dev/null) (not run on this $ARCH Mac)" ;;
  esac
  if [ "$SIGNED" != true ]; then
    result warn "$label notarization" "skipped: built without signing secrets (ad hoc)"
    return
  fi
  out=$(spctl -a -vv -t exec "$app" 2>&1)
  case "$out" in
    *accepted*"source=Notarized Developer ID"*) result ok "$label Gatekeeper" "accepted, Notarized Developer ID" ;;
    *) result fail "$label Gatekeeper" "$(printf '%s' "$out" | tr '\n' ' ' | cut -c1-160)" ;;
  esac
  if xcrun stapler validate "$app" >/dev/null 2>&1; then result ok "$label ticket" "stapled"; else result fail "$label ticket" "xcrun stapler validate failed"; fi
}

case "$OS" in
  darwin)
    dmg="Linker_${VERSION}_macos.dmg"
    if have "$dmg"; then
      if [ "$SIGNED" = true ]; then
        out=$(spctl -a -vv -t open --context context:primary-signature "$DIR/$dmg" 2>&1)
        case "$out" in
          *accepted*"source=Notarized Developer ID"*) result ok "DMG Gatekeeper" "accepted, Notarized Developer ID" ;;
          *) result fail "DMG Gatekeeper" "$(printf '%s' "$out" | tr '\n' ' ' | cut -c1-160)" ;;
        esac
        if xcrun stapler validate "$DIR/$dmg" >/dev/null 2>&1; then result ok "DMG ticket" "stapled"; else result fail "DMG ticket" "xcrun stapler validate failed"; fi
      else
        result warn "DMG notarization" "skipped: built without signing secrets (ad hoc)"
      fi
      MOUNT="$WORK/dmg"
      mkdir -p "$MOUNT"
      if hdiutil attach -nobrowse -readonly -quiet -mountpoint "$MOUNT" "$DIR/$dmg"; then
        if [ -d "$MOUNT/Linker.app" ]; then check_app "$MOUNT/Linker.app" "DMG Linker.app"; else result fail "DMG contents" "no Linker.app"; fi
      else
        MOUNT=""
        result fail "DMG" "hdiutil attach failed"
      fi
    fi
    for z in universal:"x86_64 arm64" arm64:arm64 amd64:x86_64; do
      a=${z%%:*}
      zip="Linker_${VERSION}_macos_$a.zip"
      if have "$zip"; then
        unzip_to "$DIR/$zip" "$WORK/zip-$a"
        if [ -d "$WORK/zip-$a/Linker.app" ]; then check_app "$WORK/zip-$a/Linker.app" "$a zip Linker.app" "${z#*:}"; else result fail "$zip" "no Linker.app"; fi
      fi
    done
    ;;
  linux)
    deb="Linker_${VERSION}_linux_${ARCH}.deb"
    if have "$deb"; then
      v=$(dpkg-deb -f "$DIR/$deb" Version 2>/dev/null)
      if [ "$v" = "$PLAIN" ]; then result ok "deb version" "$v"; else result fail "deb version" "'$v', want $PLAIN"; fi
      deps=$(dpkg-deb -f "$DIR/$deb" Depends 2>/dev/null)
      case "$deps" in
        *libgtk-4*libwebkitgtk-6.0* | *libwebkitgtk-6.0*libgtk-4*) result ok "deb dependencies" "$deps" ;;
        *) result fail "deb dependencies" "'$deps' lacks GTK 4 or WebKitGTK 6.0" ;;
      esac
      a=$(dpkg-deb -f "$DIR/$deb" Architecture 2>/dev/null)
      if [ "$a" = "$ARCH" ]; then result ok "deb architecture" "$a"; else result fail "deb architecture" "'$a', want $ARCH"; fi
      mkdir -p "$WORK/deb" && dpkg-deb -x "$DIR/$deb" "$WORK/deb" && version_of "$WORK/deb/usr/lib/linker/linker" "deb CLI"
    fi
    rpmf="Linker_${VERSION}_linux_${ARCH}.rpm"
    if have "$rpmf"; then
      if command -v rpm > /dev/null; then
        v=$(rpm -qp --qf '%{VERSION}' "$DIR/$rpmf" 2>/dev/null)
        if [ "$v" = "$PLAIN" ]; then result ok "rpm version" "$v"; else result fail "rpm version" "'$v', want $PLAIN"; fi
        reqs=$(rpm -qpR "$DIR/$rpmf" 2>/dev/null | tr '\n' ' ')
        case "$reqs" in
          *gtk4*webkitgtk6.0* | *webkitgtk6.0*gtk4*) result ok "rpm dependencies" "gtk4, webkitgtk6.0" ;;
          *) result fail "rpm dependencies" "lacks gtk4 or webkitgtk6.0: $reqs" ;;
        esac
        a=$(rpm -qp --qf '%{ARCH}' "$DIR/$rpmf" 2>/dev/null)
        case "$ARCH:$a" in amd64:x86_64 | arm64:aarch64) result ok "rpm architecture" "$a" ;; *) result fail "rpm architecture" "'$a' for $ARCH" ;; esac
      else
        result warn "rpm metadata" "rpm not installed here (apt install rpm)"
      fi
      # Installed for real: dnf in a Fedora container, the app started.
      if command -v docker > /dev/null && docker info > /dev/null 2>&1; then
        if out=$(sh "$(dirname "$0")/rpm-install-test.sh" "$DIR/$rpmf" "$VERSION" 2>&1); then
          result ok "rpm in Fedora" "$(echo "$out" | grep -c '^PASS') checks: dnf install, CLI version, the app starts, dnf remove"
        else
          result fail "rpm in Fedora" "$(echo "$out" | grep '^FAIL' | tr '\n' ';')"
          echo "$out" | tail -n 40
        fi
      else
        result warn "rpm in Fedora" "no Docker here: not installed"
      fi
    fi
    img="Linker_${VERSION}_linux_${ARCH}.AppImage"
    if have "$img"; then
      cp "$DIR/$img" "$WORK/app.AppImage" && chmod +x "$WORK/app.AppImage"
      if (cd "$WORK" && ./app.AppImage --appimage-extract >/dev/null 2>&1); then
        if [ -x "$WORK/squashfs-root/usr/bin/linker-app" ] && [ -x "$WORK/squashfs-root/AppRun" ]; then
          result ok "AppImage contents" "extracts; AppRun and usr/bin/linker-app are executable"
        else
          result fail "AppImage contents" "AppRun or usr/bin/linker-app missing"
        fi
        version_of "$WORK/squashfs-root/usr/bin/linker" "AppImage CLI"
      else
        result fail "AppImage" "--appimage-extract failed"
      fi
    fi
    ipk="linker_${VERSION}_openwrt_${ARCH}.ipk"
    if have "$ipk"; then
      mkdir -p "$WORK/ipk/control" "$WORK/ipk/data"
      if tar -xzf "$DIR/$ipk" -C "$WORK/ipk" ./debian-binary ./control.tar.gz ./data.tar.gz 2>/dev/null &&
        tar -xzf "$WORK/ipk/control.tar.gz" -C "$WORK/ipk/control" && tar -xzf "$WORK/ipk/data.tar.gz" -C "$WORK/ipk/data"; then
        v=$(sed -n 's/^Version: //p' "$WORK/ipk/control/control")
        if [ "$v" = "$PLAIN" ]; then result ok "ipk version" "$v"; else result fail "ipk version" "'$v', want $PLAIN"; fi
        if [ -x "$WORK/ipk/data/etc/init.d/linker" ] && [ -x "$WORK/ipk/data/usr/libexec/linker-run" ] && [ -f "$WORK/ipk/data/etc/config/linker" ] && grep -qx /etc/config/linker "$WORK/ipk/control/conffiles"; then
          result ok "ipk contents" "procd init script and runner, UCI config kept as conffile"
        else
          result fail "ipk contents" "init script, linker-run, /etc/config/linker or conffiles missing"
        fi
        version_of "$WORK/ipk/data/usr/bin/linker" "ipk CLI"
      else
        result fail "ipk" "not an OpenWrt package (debian-binary, control.tar.gz, data.tar.gz)"
      fi
    fi
    # The apk (OpenWrt 25.12): an APKv3 file (it starts with "ADB"); with
    # apk-tools 3 at hand, also its version and that it holds the binary.
    apk="linker_${VERSION}_openwrt_${ARCH}.apk"
    if have "$apk"; then
      if [ "$(head -c 3 "$DIR/$apk")" = ADB ]; then
        result ok "$apk" "an APKv3 package"
        if command -v apk > /dev/null 2>&1 && apk adbdump --help > /dev/null 2>&1; then
          dump=$(apk adbdump "$DIR/$apk" 2>/dev/null)
          v=$(echo "$dump" | sed -n 's/^  version: //p' | head -1)
          if [ "$v" = "$PLAIN" ]; then result ok "apk version" "$v"; else result fail "apk version" "'$v', want $PLAIN"; fi
          if echo "$dump" | grep -q "name: linker$" && echo "$dump" | grep -q "name: linker.conffiles_static$"; then
            result ok "apk contents" "the binary, UCI config listed for sysupgrade"
          else
            result fail "apk contents" "linker or linker.conffiles_static missing"
          fi
        fi
      else
        result fail "$apk" "not an APKv3 package"
      fi
    fi
    ;;
  windows)
    exe="Linker_${VERSION}_windows_${ARCH}.exe"
    if have "$exe"; then
      case "$(head -c 2 "$DIR/$exe")" in MZ) result ok "$exe" "a Windows executable" ;; *) result fail "$exe" "not a Windows executable" ;; esac
    fi
    ;;
esac

{
  echo "### Release $VERSION on $OS/$ARCH"
  echo
  echo "| | Check | Result |"
  echo "|---|---|---|"
  printf '%s' "$ROWS"
  echo
  if [ "$FAILED" -gt 0 ]; then echo "**$FAILED check(s) failed.**"; else echo "All checks passed."; fi
} > "$WORK/summary.md"
[ -n "${GITHUB_STEP_SUMMARY:-}" ] && cat "$WORK/summary.md" >> "$GITHUB_STEP_SUMMARY"
if [ "$FAILED" -gt 0 ]; then
  echo "$FAILED check(s) failed" >&2
  exit 1
fi
echo "all checks passed"
