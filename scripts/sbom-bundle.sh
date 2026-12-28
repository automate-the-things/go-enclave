#!/bin/sh
# sbom-bundle.sh <sbom-dir> <out.tar>: write SHA256SUMS over the SBOMs scripts/sbom.sh left in <sbom-dir>, then pack it and them into <out.tar>. The same SBOMs give the same bytes. Anything in <sbom-dir> that is not one CycloneDX 1.6 document named *.cdx.json is refused (a SHA256SUMS from an earlier run is rewritten), and that refusal leaves no <out.tar>, not even an earlier one.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 2 ] || die "usage: $0 <sbom-dir> <out.tar>"
dir=$1
out=$2
case $out in
  *.tar) ;;
  *) die "'$out' is not a .tar file name" ;;
esac
[ -d "$dir" ] || die "'$dir' is not a directory"
mkdir -p -- "$(dirname -- "$out")"
out=$(CDPATH='' cd -- "$(dirname -- "$out")" && pwd)/$(basename -- "$out")
rm -f -- "${out:?}"
CDPATH='' cd -- "$dir"

# lib.sh sets LC_ALL=C, so the glob gives the names in byte order.
set --
for f in .[!.]* ..?* *; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  if [ -L "$f" ] || [ ! -f "$f" ]; then
    die "not a regular file: '$dir/$f'"
  fi
  case $f in
    SHA256SUMS) continue ;;
    .* | -*) die "not an SBOM that scripts/sbom.sh writes: '$dir/$f'" ;;
    *.cdx.json) ;;
    *) die "not a *.cdx.json file: '$dir/$f'" ;;
  esac
  jq -e -s 'length == 1 and (.[0] | type == "object" and .bomFormat == "CycloneDX" and .specVersion == "1.6")' "$f" >/dev/null 2>&1 ||
    die "not one CycloneDX 1.6 document: '$dir/$f'"
  set -- "$@" "$f"
done
[ $# -gt 0 ] || die "no SBOM in '$dir'"

sha256sum -- "$@" >SHA256SUMS
# Owner, mode and time are fixed, so only the names and the bytes count.
if ! tar --format=ustar --owner=0 --group=0 --numeric-owner --mode=0644 --mtime='1980-01-01 00:00:00Z' \
  -cf "$out" -- SHA256SUMS "$@"; then
  rm -f -- "${out:?}"
  die "could not write '$out'"
fi
echo "$prog: $# SBOMs and SHA256SUMS -> $out"
