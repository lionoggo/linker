#!/bin/bash
# Renders every screen of the iOS app from fixture data and writes PNGs
# (ios/Screenshots, light and dark, 393 x 852 pt): `make ios-screenshots`.
# Needs a Mac with Xcode, XcodeGen and ios/Frameworks/Linkerkit.xcframework
# (`make ios-framework`). No UI automation: a hosted unit test draws each
# screen. OUT sets the folder (default ios/build/screenshots).
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${OUT:-$PWD/build/screenshots}"
rm -rf "$OUT"
mkdir -p "$OUT"
[ -d Linker.xcodeproj ] || xcodegen generate
# An iPhone 16 simulator if there is one, else the first available iPhone.
DEVICE=$(xcrun simctl list devices available -j | python3 -c '
import json, sys
devs = [d for r, ds in json.load(sys.stdin)["devices"].items() if "iOS" in r for d in ds if d["name"].startswith("iPhone")]
pick = next((d for d in devs if d["name"] == "iPhone 16"), None) or next((d for d in devs if "Pro" not in d["name"] and "Plus" not in d["name"]), None) or devs[0]
print(pick["udid"])')
echo "simulator: $DEVICE"
RESULT="$PWD/build/screenshots.xcresult"
rm -rf "$RESULT"
xcodebuild -project Linker.xcodeproj -scheme Linker -configuration Debug \
	-destination "id=$DEVICE" -derivedDataPath build CODE_SIGNING_ALLOWED=NO \
	-resultBundlePath "$RESULT" TEST_RUNNER_SCREENSHOTS_DIR="$OUT" test
# The simulator app may not write to the Mac's folders: the PNGs are also
# attachments of the test result; export them under their own names.
EXPORT="$PWD/build/screenshots-export"
rm -rf "$EXPORT"
xcrun xcresulttool export attachments --path "$RESULT" --output-path "$EXPORT"
python3 - "$EXPORT" "$OUT" <<'PY'
import json, os, re, shutil, sys
src, out = sys.argv[1], sys.argv[2]
n = 0
for test in json.load(open(os.path.join(src, "manifest.json"))):
    for a in test.get("attachments", []):
        name = a.get("suggestedHumanReadableName", "")
        m = re.search(r"\d\d-[a-z0-9-]+-(?:light|dark)", name)
        if m:
            shutil.copy(os.path.join(src, a["exportedFileName"]), os.path.join(out, m.group(0) + ".png"))
            n += 1
print(f"{n} screenshots in {out}")
PY
ls "$OUT"
