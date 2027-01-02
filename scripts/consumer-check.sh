#!/bin/sh
# consumer-check.sh <module> <vX.Y.Z[-pre]> [backends/<m>] builds and runs a throwaway consumer of the published version in a fresh module cache. With backends/<m>, one of BACKEND_MODULES, it checks the nested module <module>/backends/<m> at that version instead: every package builds, and the build list selects <module> at the version its go.mod requires.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 2 ] || [ $# -eq 3 ] || die "usage: $0 <module> <vX.Y.Z[-pre]> [backends/<m>]"
module=$1
version=$2
backend=${3-}
matches "$module" '^[a-z0-9.-]+\.[a-z]{2,}(/[A-Za-z0-9._~-]+)+$' || die "'$module' is not a module path"
matches "$version" "$VERSION_RE" || die "'$version' is not vX.Y.Z[-pre]"
root=
if [ $# -eq 3 ]; then
  listed=
  if matches "$backend" '^backends/[a-z0-9]+$'; then
    for m in ${BACKEND_MODULES-}; do
      [ "$m" != "$backend" ] || listed=1
    done
  fi
  [ -n "$listed" ] || die "MODULE '$backend' is not one of BACKEND_MODULES (${BACKEND_MODULES:-none set})"
  root=$module
  module=$root/$backend
fi

program=$here/testdata/consumer/main.go
[ -f "$program" ] || die "consumer program $program not found"
command -v go >/dev/null 2>&1 || die "go is not on PATH"

work=$(mktemp -d "${TMPDIR:-/tmp}/consumer-check.XXXXXX")
# The module cache is written read-only; `go clean -modcache` is the supported
# way to remove one.
cleanup() {
  GOMODCACHE=$work/modcache go clean -modcache >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

GOWORK=off
GOMODCACHE=$work/modcache
# The runner's GOFLAGS (-mod=vendor, -modfile, -tags) must not shape the consumer.
GOFLAGS=
export GOWORK GOMODCACHE GOFLAGS

mkdir "$work/consumer"
cd "$work/consumer"
echo "$prog: resolving $module@$version in a scratch module (GOWORK=off, fresh module cache)"
go mod init example.com/go-enclave-consumer-check >/dev/null 2>&1 || die "go mod init failed"
if [ -n "$root" ]; then
  # Every package of the nested module, so go.sum holds what each one imports.
  go get "$module/...@$version" || die "go get $module/...@$version failed"
else
  go get "$module@$version" || die "go get $module@$version failed"
fi

selected=$(go list -m -f '{{.Version}}|{{if .Replace}}replaced{{end}}|{{.Dir}}' "$module")
case $selected in
  "$version||$GOMODCACHE/"*) ;;
  *) die "the build list does not hold $module@$version from the module cache: $selected" ;;
esac

go mod verify || die "go mod verify failed for the consumer's dependencies"

if [ -n "$root" ]; then
  gomod=$(go list -m -f '{{.GoMod}}' "$module") || die "go list could not name the go.mod of $module@$version"
  required=$(module_requires "$root" "$gomod")
  [ -n "$required" ] || die "$module@$version does not require $root"
  rootsel=$(go list -m -f '{{.Version}}|{{if .Replace}}replaced{{end}}' "$root") || die "go list could not read $root from the build list"
  [ "$rootsel" = "$required|" ] || die "the build list selects $root at $rootsel, not the $required $module@$version requires"
  go build "$module/..." || die "the packages of $module@$version do not build"
  echo "consumer-check: $module@$version builds every package against $root@$required in a fresh consumer"
  exit 0
fi

cp "$program" main.go
go build -o consumer . || die "the consumer program does not build against $module@$version"
out=$(./consumer) || die "the consumer program failed against $module@$version: $out"
[ "$out" = "consumer-check: ok" ] || die "unexpected consumer output: $out"
echo "consumer-check: $module@$version builds and runs in a fresh consumer"
