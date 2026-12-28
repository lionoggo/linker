#!/bin/sh
# Installs the Linux .rpm in a Fedora container with dnf (which pulls in
# GTK 4 and WebKitGTK 6.0), starts the app on a virtual display and checks
# that its daemon answers (scripts/linux-app-smoke.sh), then removes the
# package and checks nothing is left:
#
#   sh scripts/rpm-install-test.sh dist/Linker_v0.4.0_linux_amd64.rpm [version]
#
# With a version (v0.4.0) the CLI must report it. Needs Docker and the
# network (Fedora's mirrors). The rpm must be for this machine's CPU.
# FEDORA_IMAGE picks the image (default fedora:45). Behind a proxy with its
# own CA, set RPM_TEST_CA to that CA's file: it is added to the container's
# trust store, and HTTP(S)_PROXY are passed on with the host's network.
# Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 on a FAIL.
set -u
RPM=${1:?usage: scripts/rpm-install-test.sh <rpm> [version]}
WANT=${2:-}
IMAGE=${FEDORA_IMAGE:-fedora:45}
[ -f "$RPM" ] || { echo "no package at $RPM" >&2; exit 2; }
command -v docker > /dev/null || { echo "needs docker" >&2; exit 2; }
ROOT=$(cd "$(dirname "$0")/.." && pwd)
DIR=$(cd "$(dirname "$RPM")" && pwd)
NAME=$(basename "$RPM")

# Docker's default seccomp profile forbids the user namespaces WebKit's
# sandbox (bubblewrap) needs, and its masked /proc stops bubblewrap from
# mounting one; Fedora itself allows both, so lift them to run
# the app as it runs there, sandbox on.
set -- --rm --security-opt seccomp=unconfined --security-opt systempaths=unconfined -v "$DIR:/dist:ro" -v "$ROOT/scripts:/scripts:ro" -e WANT="$WANT" -e NAME="$NAME"
if [ -n "${RPM_TEST_CA:-}" ]; then
	set -- "$@" -v "$RPM_TEST_CA:/extra-ca.crt:ro" --network host -e HTTPS_PROXY -e HTTP_PROXY -e NO_PROXY -e https_proxy -e http_proxy -e no_proxy
fi
docker run "$@" "$IMAGE" sh -c '
pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1"; fail=$((fail+1)); }
if [ -f /extra-ca.crt ]; then cp /extra-ca.crt /etc/pki/ca-trust/source/anchors/ && update-ca-trust; fi
# Fedora mirrors sometimes fail a metadata download (seen on the arm64
# runners: curl error 23); try three times before calling it a failure.
tries=0
until dnf install -y -q "/dist/$NAME" > /tmp/dnf.log 2>&1; do tries=$((tries+1)); [ $tries -ge 3 ] && break; echo "dnf install failed, retrying ($tries)"; tail -3 /tmp/dnf.log; dnf clean all > /dev/null 2>&1; sleep 20; done
if [ $tries -lt 3 ]; then ok "dnf install (pulls in its dependencies)"; else bad "dnf install"; tail -20 /tmp/dnf.log; echo "RESULT pass=$pass fail=$fail"; exit 1; fi
rpm -q gtk4 webkitgtk6.0 > /dev/null && ok "GTK 4 and WebKitGTK 6.0 installed with it" || bad "dependencies not installed"
v=$(linker --json version | sed -n "s/.*\"version\": \"\(.*\)\".*/\1/p")
if [ -z "$WANT" ] || [ "$v" = "$WANT" ]; then ok "linker CLI runs ($v)"; else bad "linker version $v, want $WANT"; fi
missing=$(ldd /usr/lib/linker/linker-app | grep -c "not found")
[ "$missing" = 0 ] && ok "linker-app finds every library" || { bad "linker-app: $missing libraries not found"; ldd /usr/lib/linker/linker-app | grep "not found"; }
[ -f /usr/share/applications/dev.linker.app.desktop ] && [ -f /usr/share/icons/hicolor/256x256/apps/dev.linker.app.png ] && ok "desktop entry and icon" || bad "desktop entry or icon missing"
if dnf install -y -q xorg-x11-server-Xvfb dbus-daemon > /tmp/x.log 2>&1; then
	# As an ordinary user, like on a desktop (bubblewrap treats root apart).
	useradd -m tester
	if su tester -c "sh /scripts/linux-app-smoke.sh" > /tmp/smoke.log 2>&1; then ok "the app starts on a virtual display and its daemon answers"; else bad "the app did not start"; cat /tmp/smoke.log; fi
else
	bad "could not install Xvfb"; tail -5 /tmp/x.log
fi
# The Linker Helper service enhanced mode installs (no systemd here, so
# its files are put in place as `linker helper install` would).
mkdir -p /usr/local/lib/dev.linker.helper /var/lib/dev.linker.helper /etc/systemd/system
cp /usr/lib/linker/linker /usr/local/lib/dev.linker.helper/linker
printf "[Service]\nExecStart=/usr/local/lib/dev.linker.helper/linker helper run\n" > /etc/systemd/system/dev.linker.helper.service
dnf remove -y -q linker > /dev/null 2>&1
[ ! -e /usr/lib/linker ] && [ ! -e /usr/bin/linker ] && ! rpm -q linker > /dev/null 2>&1 && ok "dnf remove leaves nothing" || bad "files left after remove"
[ ! -e /etc/systemd/system/dev.linker.helper.service ] && [ ! -e /usr/local/lib/dev.linker.helper ] && [ ! -e /var/lib/dev.linker.helper ] && ok "dnf remove also removes the Linker Helper service" || { bad "Linker Helper left after remove"; ls -d /etc/systemd/system/dev.linker.helper.service /usr/local/lib/dev.linker.helper /var/lib/dev.linker.helper 2>&1; }
echo "RESULT pass=$pass fail=$fail"
[ "$fail" = 0 ]
'
