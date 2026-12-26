#!/bin/sh
# Check zstd RPM installation with RHEL 10's RPM in an isolated UBI container.
# This tests the payload and static CLI, not GUI dependency resolution:
# RHEL 10 removed WebKitGTK from its official repositories.
set -eu
rpm_file=${1:?usage: rpm-payload-test.sh <rpm>}
[ -f "$rpm_file" ] || { echo "no package at $rpm_file" >&2; exit 2; }
dir=$(cd "$(dirname "$rpm_file")" && pwd)
name=$(basename "$rpm_file")
image=${RPM_TEST_RHEL_IMAGE:-registry.access.redhat.com/ubi10/ubi:latest}
docker run --rm -v "$dir:/dist:ro" -e RPM_NAME="$name" "$image" sh -eu -c '
cat /etc/redhat-release
rpm --version
[ "$(rpm -qp --qf "%{PAYLOADCOMPRESSOR}" "/dist/$RPM_NAME")" = zstd ]
# Dependencies are intentionally not waived in the separate Fedora GUI test.
rpm -i --nodeps "/dist/$RPM_NAME"
rpm -q linker
linker --json version
rpm -e linker
[ ! -e /usr/lib/linker ] && [ ! -e /usr/bin/linker ]
echo "PASS RHEL 10 RPM: zstd payload install, CLI execution and removal"
'
