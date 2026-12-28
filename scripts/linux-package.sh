#!/bin/sh
# Packages the Linux desktop app for a release (run on Linux, after
# `make linux-app` has built bin/linux/linker-app and bin/linux/linker):
#
#   dist/Linker_<version>_linux_<arch>.deb       Debian, Ubuntu (apt install ./file.deb)
#   dist/Linker_<version>_linux_<arch>.rpm       Fedora (dnf install ./file.rpm)
#   dist/Linker_<version>_linux_<arch>.AppImage  any distribution; updates itself
#
#   scripts/linux-package.sh v0.4.0 amd64
#
# Both need GTK 4 and WebKitGTK 6.0 on the system (Ubuntu 24.04, Debian 13,
# Fedora 39 or newer); the AppImage does not bundle them (WebKit's helper
# processes do not work from inside one).
#
# The AppImage is built with appimagetool: set APPIMAGETOOL to its path
# (scripts/fetch-appimagetool.sh) and APPIMAGE_RUNTIME to the runtime it
# embeds (scripts/fetch-appimage-runtime.sh; without it appimagetool
# downloads the moving "continuous" runtime). Both are pinned releases whose
# SHA-256 the scripts check. Without APPIMAGETOOL no AppImage is made, and
# without rpmbuild (apt install rpm) no .rpm.
set -eu
VERSION=${1:?usage: scripts/linux-package.sh <version> <amd64|arm64>}
ARCH=${2:?usage: scripts/linux-package.sh <version> <amd64|arm64>}
cd "$(dirname "$0")/.."
BIN=bin/linux
ID=dev.linker.app
HELPER=dev.linker.helper # internal/helper Label
[ -x "$BIN/linker-app" ] && [ -x "$BIN/linker" ] || { echo "run make linux-app first" >&2; exit 1; }
mkdir -p dist
base="Linker_${VERSION}_linux_${ARCH}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Debian versions have no leading v; a build between tags (v0.4.0-3-gabc)
# becomes 0.4.0+3.gabc, which sorts after 0.4.0.
debver=$(echo "$VERSION" | sed -E 's/^v//; s/-([0-9]+)-g/+\1.g/; s/-dirty$/+dirty/; s/[^A-Za-z0-9.+~-]/./g')
case "$debver" in [0-9]*) ;; *) debver="0.0.0+$debver" ;; esac

desktop() { # desktop <Exec>
	cat <<EOF
[Desktop Entry]
Type=Application
Name=Linker
GenericName=Proxy client
Comment=Agent-friendly proxy client
Exec=$1 %u
Icon=$ID
Terminal=false
Categories=Network;
Keywords=proxy;vpn;network;
StartupWMClass=$ID
StartupNotify=true
MimeType=x-scheme-handler/linker;
EOF
}

# --- .deb -------------------------------------------------------------------
d="$work/deb"
mkdir -p "$d/DEBIAN" "$d/usr/lib/linker" "$d/usr/bin" "$d/usr/share/applications" \
	"$d/usr/share/icons/hicolor/256x256/apps" "$d/usr/share/doc/linker"
install -m 0755 "$BIN/linker-app" "$BIN/linker" "$d/usr/lib/linker/"
ln -s ../lib/linker/linker "$d/usr/bin/linker"
ln -s ../lib/linker/linker-app "$d/usr/bin/linker-app"
desktop /usr/bin/linker-app > "$d/usr/share/applications/$ID.desktop"
install -m 0644 cmd/linker-app/build/icon-256.png "$d/usr/share/icons/hicolor/256x256/apps/$ID.png"
install -m 0644 LICENSE "$d/usr/share/doc/linker/copyright"
# AppArmor: Ubuntu 24.04 lets only programs whose profile allows it create
# the user namespace WebKit's sandbox (bubblewrap) needs. The profile is
# installed only where AppArmor 4 is (its abi/4.0 knows "userns").
mkdir -p "$d/usr/share/linker"
cat > "$d/usr/share/linker/apparmor-$ID" <<PROFILE
abi <abi/4.0>,
include <tunables/global>

profile $ID /usr/lib/linker/linker-app flags=(unconfined) {
  userns,

  include if exists <local/$ID>
}
PROFILE
cat > "$d/DEBIAN/postinst" <<SCRIPT
#!/bin/sh
set -e
if [ "\$1" = configure ] && [ -e /etc/apparmor.d/abi/4.0 ]; then
	install -m 0644 /usr/share/linker/apparmor-$ID /etc/apparmor.d/$ID
	if command -v apparmor_parser > /dev/null && [ -d /sys/kernel/security/apparmor ]; then
		apparmor_parser -r -T -W /etc/apparmor.d/$ID || true
	fi
fi
# linker:// links (the .desktop file's MimeType) open Linker.
if [ "\$1" = configure ] && command -v update-desktop-database > /dev/null; then
	update-desktop-database -q /usr/share/applications || true
fi
SCRIPT
cat > "$d/DEBIAN/postrm" <<SCRIPT
#!/bin/sh
set -e
if [ "\$1" = remove ] || [ "\$1" = purge ]; then
	if [ -e /etc/apparmor.d/$ID ]; then
		if command -v apparmor_parser > /dev/null && [ -d /sys/kernel/security/apparmor ]; then
			apparmor_parser -R /etc/apparmor.d/$ID 2> /dev/null || true
		fi
		rm -f /etc/apparmor.d/$ID
	fi
fi
SCRIPT
# Removing Linker removes the Linker Helper service enhanced mode may have
# installed (a systemd service with its own copy of linker), as
# `linker helper uninstall` does; an upgrade keeps it.
cat > "$d/DEBIAN/prerm" <<SCRIPT
#!/bin/sh
set -e
if [ "\$1" = remove ] && [ -e /etc/systemd/system/$HELPER.service -o -e /usr/local/lib/$HELPER ]; then
	/usr/lib/linker/linker helper uninstall --label $HELPER > /dev/null 2>&1 || true
fi
SCRIPT
chmod 0755 "$d/DEBIAN/postinst" "$d/DEBIAN/postrm" "$d/DEBIAN/prerm"
size=$(du -sk "$d/usr" | cut -f1)
cat > "$d/DEBIAN/control" <<EOF
Package: linker
Version: $debver
Architecture: $ARCH
Maintainer: chenhg5 <chenhg5@users.noreply.github.com>
Installed-Size: $size
Depends: libc6, libgtk-4-1, libwebkitgtk-6.0-4
Recommends: policykit-1 | pkexec
Section: net
Priority: optional
Homepage: https://github.com/chenhg5/linker
Description: Agent-friendly proxy client
 Linker routes traffic through proxy nodes by rules. The desktop app and the
 linker command line drive the same service, so people and agents can both
 use it. Enhanced mode installs the Linker Helper as a systemd service.
EOF
dpkg-deb --root-owner-group --build "$d" "dist/$base.deb" > /dev/null
echo "built dist/$base.deb"

# --- .rpm --------------------------------------------------------------------
# The same files as the .deb (no AppArmor: Fedora uses SELinux), packaged
# from the built binaries; nothing is compiled. rpm versions have no "-":
# a build between tags (0.4.0+3.gabc) becomes 0.4.0^3.gabc, which rpm 4.15
# and later sort after 0.4.0.
if ! command -v rpmbuild > /dev/null; then
	echo "rpmbuild not found: skipping the .rpm"
else
	case "$ARCH" in amd64) rarch=x86_64 ;; arm64) rarch=aarch64 ;; *) echo "arch $ARCH" >&2; exit 1 ;; esac
	rpmver=$(echo "$debver" | sed 's/+/^/; s/+/./g')
	r="$work/rpm"
	mkdir -p "$r/root/usr" "$r/top"
	cp -a "$d/usr/." "$r/root/usr/"
	rm -rf "$r/root/usr/share/linker" "$r/root/usr/share/doc"
	install -D -m 0644 LICENSE "$r/root/usr/share/licenses/linker/LICENSE"
	cat > "$r/linker.spec" <<SPEC
Name:           linker
Version:        $rpmver
Release:        1
Summary:        Agent-friendly proxy client
License:        GPL-3.0-or-later
URL:            https://github.com/chenhg5/linker
Requires:       gtk4
Requires:       webkitgtk6.0
Recommends:     polkit
# Built binaries: no debuginfo, no stripping or other post-processing.
%define debug_package %{nil}
%define __os_install_post %{nil}
%global _build_id_links none
# zstd level 19 reduces the download without changing the installed files.
%define _binary_payload w19.zstdio

%description
Linker routes traffic through proxy nodes by rules. The desktop app and the
linker command line drive the same service, so people and agents can both
use it. Enhanced mode installs the Linker Helper as a systemd service.

%install
cp -a $r/root/. %{buildroot}/

%post
# linker:// links (the .desktop file's MimeType) open Linker.
update-desktop-database -q /usr/share/applications > /dev/null 2>&1 || :

%preun
# Removed, not upgraded: remove the Linker Helper service too (see the .deb).
if [ \$1 -eq 0 ] && [ -e /etc/systemd/system/$HELPER.service -o -e /usr/local/lib/$HELPER ]; then
	/usr/lib/linker/linker helper uninstall --label $HELPER > /dev/null 2>&1 || :
fi

%postun
update-desktop-database -q /usr/share/applications > /dev/null 2>&1 || :

%files
/usr/bin/linker
/usr/bin/linker-app
/usr/lib/linker
/usr/share/applications/$ID.desktop
/usr/share/icons/hicolor/256x256/apps/$ID.png
%license /usr/share/licenses/linker/LICENSE
SPEC
	rpmbuild -bb --quiet --target "$rarch" --define "_topdir $r/top" "$r/linker.spec" > /dev/null
	mv "$r/top/RPMS/$rarch/"linker-*.rpm "dist/$base.rpm"
	echo "built dist/$base.rpm"
fi

# --- AppImage ----------------------------------------------------------------
if [ -z "${APPIMAGETOOL:-}" ]; then
	echo "APPIMAGETOOL not set: skipping the AppImage"
	exit 0
fi
a="$work/Linker.AppDir"
mkdir -p "$a/usr/bin" "$a/usr/share/applications" "$a/usr/share/icons/hicolor/256x256/apps"
install -m 0755 "$BIN/linker-app" "$BIN/linker" "$a/usr/bin/"
desktop linker-app > "$a/$ID.desktop"
cp "$a/$ID.desktop" "$a/usr/share/applications/"
install -m 0644 cmd/linker-app/build/icon-256.png "$a/$ID.png"
cp "$a/$ID.png" "$a/usr/share/icons/hicolor/256x256/apps/"
cat > "$a/AppRun" <<'EOF'
#!/bin/sh
HERE=$(dirname "$(readlink -f "$0")")
exec "$HERE/usr/bin/linker-app" "$@"
EOF
chmod 0755 "$a/AppRun"
case "$ARCH" in amd64) aarch=x86_64 ;; arm64) aarch=aarch64 ;; *) echo "arch $ARCH" >&2; exit 1 ;; esac
ARCH=$aarch "$APPIMAGETOOL" --appimage-extract-and-run --no-appstream ${APPIMAGE_RUNTIME:+--runtime-file "$APPIMAGE_RUNTIME"} \
	"$a" "dist/$base.AppImage"
echo "built dist/$base.AppImage"
