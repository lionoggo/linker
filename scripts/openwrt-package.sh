#!/bin/sh
# Packages the linker CLI as OpenWrt packages:
#
#   scripts/openwrt-package.sh <version> <arch> <binary>
#   -> dist/linker_<version>_openwrt_<arch>.ipk   (opkg: OpenWrt 23.05, 24.10)
#   -> dist/linker_<version>_openwrt_<arch>.apk   (apk v3: OpenWrt 25.12 and later)
#
# <arch> is the Go architecture of <binary> (arm64, armv7, amd64, ...),
# used in the file name only: the binary is static, so the packages say
# "Architecture: all" (ipk) and "noarch" (apk), and install on any device.
# Pick the file for your router's CPU. `make openwrt` builds the binaries
# and packages.
#
# Contents (the same in both): /usr/bin/linker, /etc/init.d/linker (procd)
# and the /usr/libexec/linker-run it runs, /etc/config/linker (UCI
# settings, kept on upgrade), /etc/linker (Linker's data: the profile,
# kept across package upgrades and sysupgrade), docs in /usr/share/doc,
# and LuCI's Services > Linker entry (packaging/openwrt/luci: the menu, its
# ACL, the view and the rpcd plugin that makes a one-time sign-in link;
# inert on a router without LuCI).
#
# The .apk is made by `apk mkpkg` from apk-tools 3, which OpenWrt's own
# apk lacks: an apk on PATH that has it, or else Alpine's in Docker
# (OPENWRT_APK_IMAGE). Without either the .apk is skipped with a note;
# OPENWRT_APK=required makes that an error, OPENWRT_APK=off skips it.
# OPENWRT_DEPENDS overrides the dependencies (tests in a container, which
# has no kernel module packages).
set -eu
VERSION=${1:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
ARCH=${2:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
BIN=${3:?usage: scripts/openwrt-package.sh <version> <arch> <binary>}
APK_IMAGE=${OPENWRT_APK_IMAGE:-alpine:3.23}
cd "$(dirname "$0")/.."
[ -x "$BIN" ] || { echo "no binary at $BIN" >&2; exit 1; }
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
DEPENDS=${OPENWRT_DEPENDS:-libc, kmod-tun, kmod-nft-core, kmod-nft-nat}

# opkg versions have no leading v; a build between tags (v0.4.0-3-gabc)
# becomes 0.4.0+3.gabc.
ipkver=$(echo "$VERSION" | sed -E 's/^v//; s/-([0-9]+)-g/+\1.g/; s/-dirty$/+dirty/; s/[^A-Za-z0-9.+~-]/./g')
case "$ipkver" in [0-9]*) ;; *) ipkver="0.0.0+$ipkver" ;; esac
# apk versions are stricter (digits and dots, then _suffixes, ~hash, -rN):
# v0.4.0 -> 0.4.0, v0.4.0-3-gabc -> 0.4.0_git3~abc (after 0.4.0); anything
# else that is not a release number (test builds) -> 0.0.0.
apkver=$(echo "$VERSION" | sed -E 's/^v//; s/-dirty$//; s/^([0-9]+(\.[0-9]+)*)-([0-9]+)-g([0-9a-f]+)$/\1_git\3~\4/')
echo "$apkver" | grep -Eq '^[0-9]+(\.[0-9]+)*(_git[0-9]+~[0-9a-f]+)?$' || apkver=0.0.0

# The files, staged once for both formats.
d="$work/data"
mkdir -p "$d/usr/bin" "$d/usr/libexec" "$d/etc/init.d" "$d/etc/config" "$d/etc/linker" "$d/lib/upgrade/keep.d" "$d/usr/share/doc/linker"
install -m 0755 "$BIN" "$d/usr/bin/linker"
install -m 0755 packaging/openwrt/linker-run "$d/usr/libexec/linker-run"
install -m 0755 packaging/openwrt/linker.init "$d/etc/init.d/linker"
install -m 0644 packaging/openwrt/linker.config "$d/etc/config/linker"
chmod 0700 "$d/etc/linker"
printf '/etc/linker/\n' > "$d/lib/upgrade/keep.d/linker"
install -m 0644 LICENSE "$d/usr/share/doc/linker/LICENSE"
mkdir -p "$d/usr/libexec/rpcd" "$d/usr/share/rpcd/acl.d" "$d/usr/share/luci/menu.d" "$d/www/luci-static/resources/view"
install -m 0755 packaging/openwrt/luci/luci.linker "$d/usr/libexec/rpcd/luci.linker"
install -m 0644 packaging/openwrt/luci/luci-app-linker.acl.json "$d/usr/share/rpcd/acl.d/luci-app-linker.json"
install -m 0644 packaging/openwrt/luci/luci-app-linker.menu.json "$d/usr/share/luci/menu.d/luci-app-linker.json"
install -m 0644 packaging/openwrt/luci/linker.js "$d/www/luci-static/resources/view/linker.js"

# The scripts, for <manager> (opkg or apk) and the package file's suffix.
# "Architecture: all" / "noarch" let the manager install the file for
# another CPU, so the first thing postinst does is run the binary; if it
# cannot, the install fails with what to get instead.
postinst() {
	cat <<SCRIPT
#!/bin/sh
[ -n "\$IPKG_INSTROOT" ] && exit 0
if ! /usr/bin/linker version > /dev/null 2>&1; then
	echo "linker: this package is for $ARCH CPUs and cannot run on this device (\$(uname -m))." >&2
	echo "linker: remove it ($1) and install the linker_*_openwrt_<arch>.$2 for this CPU: arm64 for aarch64, armv7 for armv7l, amd64 for x86_64 (see docs/openwrt.md)." >&2
	exit 1
fi
/etc/init.d/linker enable
/etc/init.d/linker restart
# LuCI's Services > Linker: rpcd loads the plugin and ACL, LuCI rebuilds its menu.
[ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache
[ -s /etc/linker/web-password ] || echo "linker: open the web page from LuCI (Services, Linker), or set a password with: linker web password; then open http://<router>:9099 on the LAN"
exit 0
SCRIPT
}
prerm() {
	cat <<'SCRIPT'
#!/bin/sh
[ -n "$IPKG_INSTROOT" ] && exit 0
/etc/init.d/linker stop
/etc/init.d/linker disable
exit 0
SCRIPT
}
postrm() {
	cat <<'SCRIPT'
#!/bin/sh
[ -n "$IPKG_INSTROOT" ] && exit 0
[ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache
exit 0
SCRIPT
}
DESC="Agent-friendly proxy client. On a router, its gateway mode makes it a transparent proxy for the LAN (docs/profile.md, Router mode)."

# --- ipk: a gzip'd tar of debian-binary, control.tar.gz and data.tar.gz.
c="$work/control"
mkdir -p "$c"
size=$(du -sk "$d" | cut -f1)
cat > "$c/control" <<CONTROL
Package: linker
Version: $ipkver
Depends: $DEPENDS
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
postinst "opkg remove linker" ipk > "$c/postinst"
prerm > "$c/prerm"
postrm > "$c/postrm"
chmod 0755 "$c/postinst" "$c/prerm" "$c/postrm"
echo "2.0" > "$work/debian-binary"
tar --numeric-owner --owner=0 --group=0 -C "$c" -czf "$work/control.tar.gz" .
tar --numeric-owner --owner=0 --group=0 -C "$d" -czf "$work/data.tar.gz" .
out="dist/linker_${VERSION}_openwrt_${ARCH}.ipk"
tar --numeric-owner --owner=0 --group=0 -C "$work" -czf "$out" ./debian-binary ./control.tar.gz ./data.tar.gz
echo "built $out ($(du -k "$out" | cut -f1) KB)"

# --- apk (v3), laid out as OpenWrt 25.12 builds its own: the config file
# is listed in /lib/apk/packages/linker.conffiles, and with its checksum in
# .conffiles_static, which sysupgrade reads to keep it when changed. apk
# runs post-install on a new install and post-upgrade on an upgrade: both
# get the ipk's postinst.
case "${OPENWRT_APK:-auto}" in off) exit 0 ;; esac
a="$work/apk"
mkdir -p "$a/root/lib/apk/packages" "$a/scripts"
cp -a "$d/." "$a/root/"
printf '/etc/config/linker\n' > "$a/root/lib/apk/packages/linker.conffiles"
sum=$(sha256sum "$d/etc/config/linker" | cut -d' ' -f1)
printf '/etc/config/linker %s\n' "$sum" > "$a/root/lib/apk/packages/linker.conffiles_static"
postinst "apk del linker" apk > "$a/scripts/post-install"
cp "$a/scripts/post-install" "$a/scripts/post-upgrade"
prerm > "$a/scripts/pre-deinstall"
postrm > "$a/scripts/post-deinstall"
chmod 0755 "$a/scripts/"*
cat > "$a/mkpkg.sh" <<MKPKG
#!/bin/sh
# Runs where apk mkpkg is: copies the tree so every file is root's.
set -eu
t=\$(mktemp -d)
cp -a "\$1/root" "\$t/root"
chown -R 0:0 "\$t/root"
apk version -c "$apkver" > /dev/null || { echo "bad apk version $apkver" >&2; exit 1; }
apk mkpkg \\
	--info "name:linker" \\
	--info "version:$apkver" \\
	--info "description:$DESC" \\
	--info "arch:noarch" \\
	--info "license:GPL-3.0-or-later" \\
	--info "origin:linker" \\
	--info "url:https://github.com/chenhg5/linker" \\
	--info "maintainer:chenhg5 <chenhg5@users.noreply.github.com>" \\
	--info "depends:$(echo "$DEPENDS" | tr -d ',')" \\
	--script "post-install:\$1/scripts/post-install" \\
	--script "post-upgrade:\$1/scripts/post-upgrade" \\
	--script "pre-deinstall:\$1/scripts/pre-deinstall" \\
	--script "post-deinstall:\$1/scripts/post-deinstall" \\
	--files "\$t/root" \\
	--output "\$1/linker.apk"
rm -rf "\$t"
MKPKG
out="dist/linker_${VERSION}_openwrt_${ARCH}.apk"
if command -v apk > /dev/null 2>&1 && apk mkpkg --help > /dev/null 2>&1; then
	sh "$a/mkpkg.sh" "$a"
elif command -v docker > /dev/null 2>&1 && docker info > /dev/null 2>&1; then
	docker run --rm --network none -v "$a:/pkg" "$APK_IMAGE" sh /pkg/mkpkg.sh /pkg
else
	msg="no apk mkpkg (apk-tools 3) or Docker: $out not built"
	[ "${OPENWRT_APK:-auto}" = required ] && { echo "$msg" >&2; exit 1; }
	echo "note: $msg" >&2
	exit 0
fi
cp "$a/linker.apk" "$out"
echo "built $out ($(du -k "$out" | cut -f1) KB, version $apkver)"
