#!/bin/sh
# golden-blobs-check.sh <vX.Y.Z[-pre]>: refuse a release whose golden sealed blobs are not recorded in testdata/golden-blobs/. Run it from the root of the tree it checks.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

# This proves that the files and the RECORD.md row are present, not that the
# files are the bytes the release shipped: `make golden-blobs` and the review
# of its diff cover the content. It uses no network and writes nothing.

[ $# -eq 1 ] || die "usage: $0 <vX.Y.Z[-pre]>"
tag=$1
matches "$tag" "$VERSION_RE" || die "the tag must be vX.Y.Z[-pre], got '$tag'"

blobs=testdata/golden-blobs
repair="run make golden-blobs TAG=$tag and merge the result first"
for f in root-key.json software-provider.json; do
  [ -f "$blobs/$tag/$f" ] || die "$blobs/$tag/$f is missing; $repair"
  [ -s "$blobs/$tag/$f" ] || die "$blobs/$tag/$f is empty; $repair"
done
[ -f "$blobs/RECORD.md" ] || die "$blobs/RECORD.md is missing; $repair"
golden_blobs_recorded "$tag" "$blobs/RECORD.md" || die "$blobs/RECORD.md has no row for $tag; $repair"
echo "$prog: $blobs/$tag is recorded"
