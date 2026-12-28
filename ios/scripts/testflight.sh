#!/bin/sh
# Archives Linker for iOS (the app, its Packet Tunnel and its widgets) as a
# signed Release build and uploads it to App Store Connect for TestFlight.
# Runs on a Mac with Xcode, XcodeGen and Go. See ios/README.md, "Releasing
# to TestFlight".
#
#   TEAM=ABCDE12345 ios/scripts/testflight.sh            archive and upload
#   TEAM=ABCDE12345 UPLOAD=0 ios/scripts/testflight.sh   archive only (a check)
#
# TEAM      the Apple developer team ID (required)
# BUILD     the build number, CFBundleVersion; default the UTC time,
#           YYYYMMDDHHMM, so every upload is higher than the last
# UPLOAD    0 archives and exports nothing (no upload); default 1
# OUT       where the archive goes; default ios/build/testflight
#
# Signing is automatic (-allowProvisioningUpdates): Xcode creates or updates
# the profiles for dev.linker.ios, dev.linker.ios.tunnel and
# dev.linker.ios.widgets with their capabilities (Network Extensions, App
# Groups: group.dev.linker.ios). It signs in with the Apple ID added in
# Xcode > Settings > Accounts, or, when these are set, an App Store Connect
# API key (Admin role, or App Manager with access to certificates):
#
# ASC_KEY_ID      the key's ID
# ASC_ISSUER_ID   the issuer ID (Users and Access > Integrations)
# ASC_KEY_PATH    the AuthKey_<id>.p8 file; never commit it
#
# Nothing secret is printed. VERSION and MARKETING_VERSION are not changed:
# the app's version comes from ios/project.yml.
set -eu

: "${TEAM:?set TEAM to the Apple developer team ID (Membership details in the developer account)}"
BUILD=${BUILD:-$(date -u +%Y%m%d%H%M)}
UPLOAD=${UPLOAD:-1}

cd "$(dirname "$0")/../.."
root=$(pwd)
OUT=${OUT:-$root/ios/build/testflight}
archive="$OUT/Linker.xcarchive"

auth=""
if [ -n "${ASC_KEY_ID:-}" ] || [ -n "${ASC_ISSUER_ID:-}" ] || [ -n "${ASC_KEY_PATH:-}" ]; then
	: "${ASC_KEY_ID:?ASC_KEY_ID is needed with an API key}"
	: "${ASC_ISSUER_ID:?ASC_ISSUER_ID is needed with an API key}"
	: "${ASC_KEY_PATH:?ASC_KEY_PATH is needed with an API key}"
	[ -f "$ASC_KEY_PATH" ] || { echo "testflight: no key file at ASC_KEY_PATH" >&2; exit 1; }
	auth="-authenticationKeyPath $ASC_KEY_PATH -authenticationKeyID $ASC_KEY_ID -authenticationKeyIssuerID $ASC_ISSUER_ID"
fi

echo "testflight: team $TEAM, build $BUILD"
rm -rf "$archive"
mkdir -p "$OUT"

# The Go core for devices (and the simulator), then the Xcode project.
make ios-framework ios-project

# shellcheck disable=SC2086 # $auth is several arguments, or none
xcodebuild \
	-project ios/Linker.xcodeproj \
	-scheme Linker \
	-configuration Release \
	-destination 'generic/platform=iOS' \
	-archivePath "$archive" \
	-allowProvisioningUpdates $auth \
	DEVELOPMENT_TEAM="$TEAM" \
	CODE_SIGN_STYLE=Automatic \
	CURRENT_PROJECT_VERSION="$BUILD" \
	archive

# The archive must hold the app and both extensions, each with the encryption
# answer and a privacy manifest that App Store Connect checks on upload.
app="$archive/Products/Applications/Linker.app"
for bundle in "$app" "$app/PlugIns/LinkerTunnel.appex" "$app/PlugIns/LinkerWidgets.appex"; do
	[ -d "$bundle" ] || { echo "testflight: missing $(basename "$bundle") in the archive" >&2; exit 1; }
	[ -f "$bundle/PrivacyInfo.xcprivacy" ] || { echo "testflight: no PrivacyInfo.xcprivacy in $(basename "$bundle")" >&2; exit 1; }
	# Export compliance is answered per build in App Store Connect (ios/README.md):
	# a declaration in the Info.plist without Apple's approved code is refused at upload.
	if /usr/libexec/PlistBuddy -c 'Print :ITSAppUsesNonExemptEncryption' "$bundle/Info.plist" >/dev/null 2>&1; then
		echo "testflight: $(basename "$bundle") declares ITSAppUsesNonExemptEncryption; answer in App Store Connect instead" >&2
		exit 1
	fi
done
echo "testflight: archived $archive"

if [ "$UPLOAD" = 0 ]; then
	echo "testflight: UPLOAD=0, not uploading"
	exit 0
fi

# Export for App Store Connect and upload in one step.
options="$OUT/ExportOptions.plist"
cat >"$options" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>method</key>
	<string>app-store-connect</string>
	<key>destination</key>
	<string>upload</string>
	<key>teamID</key>
	<string>$TEAM</string>
	<key>signingStyle</key>
	<string>automatic</string>
	<key>uploadSymbols</key>
	<true/>
	<key>manageAppVersionAndBuildNumber</key>
	<false/>
</dict>
</plist>
EOF

# shellcheck disable=SC2086
xcodebuild \
	-exportArchive \
	-archivePath "$archive" \
	-exportPath "$OUT/export" \
	-exportOptionsPlist "$options" \
	-allowProvisioningUpdates $auth

echo "testflight: uploaded build $BUILD; it shows in App Store Connect > TestFlight once processed (about 10-30 minutes)"
