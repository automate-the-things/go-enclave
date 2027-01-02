#!/bin/sh
# sbom.sh <outdir> <module-dir>...: write one CycloneDX 1.6 JSON SBOM per Go module, with licences and test-only dependencies (scope optional), as <outdir>/<slug>.cdx.json (slug root for ., else the directory with / as -). CYCLONEDX_GOMOD names the pinned cyclonedx-gomod.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -ge 2 ] || die "usage: $0 <outdir> <module-dir>..."
gen=${CYCLONEDX_GOMOD:-cyclonedx-gomod}
command -v "$gen" >/dev/null 2>&1 || die "cyclonedx-gomod '$gen' not found: run it through 'make sbom'"
out=$1
shift
mkdir -p "$out"
out=$(CDPATH='' cd -- "$out" && pwd)

for dir in "$@"; do
  [ -f "$dir/go.mod" ] || die "'$dir' is not a Go module: no go.mod"
  case $dir in
    .) slug=root ;;
    *) slug=$(printf '%s' "$dir" | tr '/' '-') ;;
  esac
  log=$out/$slug.log
  if ! (cd "$dir" && GOWORK=off "$gen" mod -licenses -assert-licenses -json -test \
    -type library -output-version 1.6 -output "$out/$slug.cdx.json" .) >"$log" 2>&1; then
    cat "$log" >&2
    die "cyclonedx-gomod failed for module '$dir'"
  fi
  rm -f "$log"
  echo "$prog: $dir -> $out/$slug.cdx.json"
done
