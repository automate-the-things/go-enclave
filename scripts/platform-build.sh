#!/bin/sh
# platform-build.sh: the targets cross-build.sh cannot take, because no test
# binary links for them here or because the build must fail.
#
#   platform-build.sh builds  <goos/goarch>... -- <package>...
#       go build and go vet pass per target. No test binary is linked: Go
#       links ios binaries externally, which needs Apple's toolchain.
#   platform-build.sh refuses <goos/goarch>... -- <package>...
#       go build fails per target, and every compiler error is the undefined
#       identifier osmem_unsupported.go names the reason with.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

go=${GOCMD:-go}
CGO_ENABLED=0
export CGO_ENABLED
usage="usage: $0 builds|refuses <goos/goarch>... -- <package>..."
refusal='undefined: go_enclave_does_not_support_this_GOOS'

mode=${1-}
case $mode in
  builds|refuses) shift ;;
  *) die "$usage" ;;
esac
targets=
while [ $# -gt 0 ] && [ "$1" != -- ]; do
  targets="$targets $1"
  shift
done
# With no target or no package there is nothing to check: a usage error, not a pass.
[ $# -gt 1 ] && [ -n "$targets" ] || die "$usage"
shift

# builds_on TARGET PACKAGE...: go vet loads the test main, and for a target
# that links externally the go command refuses to load it with cgo off. So vet
# runs with cgo on and a C compiler that always fails: vet compiles no C, and
# a package that needs some fails here instead of using the host's compiler.
builds_on() {
  _t=$1
  shift
  GOOS=${_t%/*} GOARCH=${_t#*/} "$go" build "$@"
  GOOS=${_t%/*} GOARCH=${_t#*/} CGO_ENABLED=1 CC=false CXX=false "$go" vet "$@"
}

refuses_on() {
  _t=$1
  shift
  if out=$(GOOS=${_t%/*} GOARCH=${_t#*/} "$go" build "$@" 2>&1); then
    die "$_t builds; it must not"
  fi
  # The compiler's errors are the lines "file.go:line:col: message".
  errors=$(printf '%s\n' "$out" | grep -E '\.go:[0-9]+:[0-9]+: ' || true)
  others=$(printf '%s\n' "$errors" | grep -v ": $refusal\$" || true)
  if [ -z "$errors" ] || [ -n "$others" ]; then
    printf '%s\n' "$out" >&2
    die "$_t fails for another reason"
  fi
}

for t in $targets; do
  echo "$prog $mode $t"
  "${mode}_on" "$t" "$@"
done
