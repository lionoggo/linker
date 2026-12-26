#!/bin/sh
# Rebuilds third_party/xray-core: the Xray-core packages Linker links (and
# its tests use), copied from the version go.mod requires, with the patches in
# third_party/xray-core-patches applied. go.mod replaces the module with it.
#
# Run it (make xray-vendor) after changing the Xray-core version or the
# packages Linker imports from it. To drop the patches, delete the replace
# line in go.mod and both third_party directories.
set -eu
cd "$(dirname "$0")/.."

: "${TAG_SETS:?set TAG_SETS (make xray-vendor does)}"
mod=github.com/xtls/xray-core
out=third_party/xray-core

ver=$(go list -m -f '{{.Version}}' "$mod")
src=$(go mod download -json "$mod@$ver" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",$/\1/p')
[ -d "$src" ] || { echo "no source for $mod@$ver" >&2; exit 1; }

# The package list comes from the unpatched module, so it does not depend
# on what is in $out now.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp go.mod "$tmp/go.mod"
cp go.sum "$tmp/go.sum"
go mod edit -modfile "$tmp/go.mod" -dropreplace "$mod"
for tags in $TAG_SETS; do
	for target in linux/amd64 linux/arm64 darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 ios/arm64 android/arm64; do
		GOFLAGS=-mod=mod CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/} \
			go list -e -modfile "$tmp/go.mod" -deps -test -tags "$tags" \
			-f '{{if .Module}}{{if eq .Module.Path "'"$mod"'"}}{{.ImportPath}}{{end}}{{end}}' ./...
	done
done | sort -u >"$tmp/pkgs"

rm -rf "$out"
mkdir -p "$out"
cp "$src/go.mod" "$src/LICENSE" "$out/"
while read -r pkg; do
	rel=${pkg#"$mod"}
	rel=${rel#/}
	mkdir -p "$out/$rel"
	for f in "$src/$rel"/*; do
		[ -f "$f" ] || continue
		case $f in *_test.go) continue ;; esac
		cp "$f" "$out/$rel/"
	done
done <"$tmp/pkgs"
chmod -R u+w "$out"

for p in third_party/xray-core-patches/*.patch; do
	git apply --directory="$out" "$p"
done
echo "$out: $(wc -l <"$tmp/pkgs" | tr -d ' ') packages of $mod@$ver"
