#!/bin/sh
# Packages the linker CLI as an OpenWrt package (ipk, for opkg on OpenWrt
# 23.05 and 24.10):
#
#   scripts/openwrt-package.sh <version> <arch> <binary>
#   -> dist/linker_<version>_openwrt_<arch>.ipk
#
# <arch> is the Go architecture of <binary> (arm64, armv7, amd64, ...),
# used in the file name only: the binary is static, so the package says
# "Architecture: all" and opkg installs it on any device. Pick the file
# for your router's CPU. `make openwrt` builds the binaries and packages.
#
# Contents: /usr/bin/linker, /etc/init.d/linker (procd) and the
# /usr/libexec/linker-run it runs, /etc/config/linker
# (UCI settings, kept on upgrade), /etc/linker (Linker's data: the profile,
# kept across package upgrades and sysupgrade), docs in /usr/share/doc.
# OPENWRT_DEPENDS overrides the dependencies (tests in a container, which
# has no kernel module packages).
set -eu
VERSION=${1:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
ARCH=${2:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
BIN=${3:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
cd "$(dirname "$0")/.."
[ -x "$BIN" ] || { echo "no binary at $BIN" >&2; exit 1; }
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# opkg versions have no leading v; a build between tags (v0.4.0-3-gabc)
# becomes 0.4.0+3.gabc.
pkgver=$(echo "$VERSION" | sed -E 's/^v//; s/-([0-9]+)-g/+\1.g/; s/-dirty$/+dirty/; s/[^A-Za-z0-9.+~-]/./g')
case "$pkgver" in [0-9]*) ;; *) pkgver="0.0.0+$pkgver" ;; esac

d="$work/data"
mkdir -p "$d/usr/bin" "$d/usr/libexec" "$d/etc/init.d" "$d/etc/config" "$d/etc/linker" "$d/lib/upgrade/keep.d" "$d/usr/share/doc/linker"
install -m 0755 "$BIN" "$d/usr/bin/linker"
install -m 0755 packaging/openwrt/linker-run "$d/usr/libexec/linker-run"
install -m 0755 packaging/openwrt/linker.init "$d/etc/init.d/linker"
install -m 0644 packaging/openwrt/linker.config "$d/etc/config/linker"
chmod 0700 "$d/etc/linker"
printf '/etc/linker/\n' > "$d/lib/upgrade/keep.d/linker"
install -m 0644 LICENSE "$d/usr/share/doc/linker/LICENSE"

c="$work/control"
mkdir -p "$c"
size=$(du -sk "$d" | cut -f1)
cat > "$c/control" <<CONTROL
Package: linker
Version: $pkgver
Depends: ${OPENWRT_DEPENDS:-libc, kmod-tun, kmod-nft-core, kmod-nft-nat}
Section: net
Architecture: all
Installed-Size: $((size * 1024))
Maintainer: chenhg5 <chenhg5@users.noreply.github.com>
License: GPL-3.0-or-later
URL: https://github.com/chenhg5/linker
Description: Agent-friendly proxy client. On a router, its gateway mode
 makes it a transparent proxy for the LAN (docs/profile.md, Router mode).
CONTROL
printf '/etc/config/linker\n' > "$c/conffiles"
# "Architecture: all" lets opkg install the file for another CPU, so the
# first thing postinst does is run the binary; if it cannot, the install
# fails with what to get instead.
cat > "$c/postinst" <<SCRIPT
#!/bin/sh
[ -n "\$IPKG_INSTROOT" ] && exit 0
if ! /usr/bin/linker version > /dev/null 2>&1; then
	echo "linker: this package is for $ARCH CPUs and cannot run on this device (\$(uname -m))." >&2
	echo "linker: remove it (opkg remove linker) and install the linker_*_openwrt_<arch>.ipk for this CPU: arm64 for aarch64, armv7 for armv7l, amd64 for x86_64 (see docs/openwrt.md)." >&2
	exit 1
fi
/etc/init.d/linker enable
/etc/init.d/linker restart
[ -s /etc/linker/web-password ] || echo "linker: set a password for the web page with: linker web password; then open http://<router>:9099 on the LAN"
exit 0
SCRIPT
cat > "$c/prerm" <<'SCRIPT'
#!/bin/sh
[ -n "$IPKG_INSTROOT" ] && exit 0
/etc/init.d/linker stop
/etc/init.d/linker disable
exit 0
SCRIPT
chmod 0755 "$c/postinst" "$c/prerm"

# An ipk is a gzip'd tar of debian-binary, control.tar.gz and data.tar.gz.
echo "2.0" > "$work/debian-binary"
tar --numeric-owner --owner=0 --group=0 -C "$c" -czf "$work/control.tar.gz" .
tar --numeric-owner --owner=0 --group=0 -C "$d" -czf "$work/data.tar.gz" .
out="dist/linker_${VERSION}_openwrt_${ARCH}.ipk"
tar --numeric-owner --owner=0 --group=0 -C "$work" -czf "$out" ./debian-binary ./control.tar.gz ./data.tar.gz
echo "built $out ($(du -k "$out" | cut -f1) KB)"
