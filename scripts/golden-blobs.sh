#!/bin/sh
# golden-blobs.sh <vX.Y.Z[-pre]> copies the blob contract v1 vectors that the root module's release shipped into testdata/golden-blobs/<tag>/ and records them in testdata/golden-blobs/RECORD.md. The vectors are the sealed values, wrapped keys and test key material (fixed byte patterns, never a real key) that the release's own tests produced and opened, less any derived_key, which the test derives from root_key; the root package's golden-blob test opens them with the current code. The release is fetched through the module proxy (or the module cache), as a consumer fetches it; a release that ships no testdata/contract-v1 is refused.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 1 ] || die "usage: $0 <vX.Y.Z[-pre]>"
tag=$1
matches "$tag" "$VERSION_RE" || die "TAG must be vX.Y.Z[-pre], got '$tag'"

gocmd=${GOCMD:-go}
mod=github.com/jeremyhahn/go-enclave
root=${here%/*}
out=$root/testdata/golden-blobs
files="root-key.json software-provider.json"
[ -f "$out/RECORD.md" ] || die "$out/RECORD.md is missing"

# Download outside any module so no go.mod or go.work steers it.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM
if ! (cd "$work" && GOWORK=off GOFLAGS=-mod=mod "$gocmd" mod download "$mod@$tag") >"$work/log" 2>&1; then
	cat "$work/log" >&2
	die "cannot fetch $mod@$tag"
fi
src=$("$gocmd" env GOMODCACHE)/$mod@$tag/testdata/contract-v1

for f in $files; do
	[ -f "$src/$f" ] || die "$mod@$tag ships no testdata/contract-v1/$f"
done

mkdir -p "$out/$tag"
for f in $files; do
	# derived_key, which releases up to v0.12.0-alpha stored, is an HKDF
	# output the test derives from root_key; the copy drops it so no
	# key-shaped value is stored in the tree.
	grep -v '^ *"derived_key": ' "$src/$f" >"$out/$tag/$f"
	chmod 0644 "$out/$tag/$f"
done

if ! grep -qF "| \`$tag\` |" "$out/RECORD.md"; then
	# shellcheck disable=SC2016 # the backticks are Markdown code spans
	printf '| `%s` | `%s@%s`, its testdata/contract-v1 vectors | `make golden-blobs TAG=%s` |\n' "$tag" "$mod" "$tag" "$tag" >>"$out/RECORD.md"
fi
echo "golden-blobs: testdata/golden-blobs/$tag from $mod@$tag"
