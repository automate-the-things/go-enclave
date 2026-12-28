#!/bin/sh
# go-pkgs.sh <var> <modules> [<other-modules>]: the packages a GO_TEST_PKGS or
# GO_LINT_PKGS selection names, one <module>:<pattern> word per line.
#
# <var> names the environment variable holding the selection: Go package
# patterns relative to the repository root, space separated (`./providertest
# ./backends/tpm/...`). <modules> are the nested modules the target runs in
# (each its own go.mod), <other-modules> nested modules it does not run
# (build/ci/buildgates for test, which lint-gates tests); both space separated.
#
# <module> is `.` for the root module, or a nested module's directory, and
# <pattern> is relative to that module. A pattern inside a nested module goes
# to it alone, and is not checked to match a package there; a recursive pattern
# above <modules> modules (`./...`, `./backends/...`) goes to each of them and,
# when it matches packages of its own, to the root. A pattern inside an
# <other-modules> module selects nothing. A pattern that is malformed, or
# matches no root package and no <modules> module, fails.
# Every word printed matches ^[A-Za-z0-9./_-]+:[A-Za-z0-9./_-]+$, so the
# Makefile may splice it into a recipe.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -ge 2 ] && [ $# -le 3 ] || die "usage: $0 <var> <modules> [<other-modules>]"
matches "$1" '^GO_[A-Z_]+$' || die "the variable name must be GO_<NAME>"
var=$1
run_mods=$2
other_mods=${3-}
pats=$(printenv "$var" || true)
cd "${0%/*}/.."
set -f

# under <rel> <dir>: <rel> is <dir> or inside it ("" is the repository root).
under() {
  [ -z "$2" ] || [ "$1" = "$2" ] || case $1 in "$2"/*) true ;; *) false ;; esac
}

out=
emit() { out="$out$1:$2$NL"; }

for p in $pats; do
  matches "$p" '^\.(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*(/\.\.\.)?$' ||
    die "$var: $p is not a package pattern relative to the repository root (./<dir>[/...])"
  rec=false
  rel=$p
  case $rel in */...) rec=true rel=${rel%/...} ;; esac
  rel=${rel#.}
  rel=${rel#/}

  owned=false
  for m in $run_mods $other_mods; do
    under "$rel" "$m" || continue
    owned=true
    run=false
    for r in $run_mods; do [ "$r" = "$m" ] && run=true; done
    $run || { echo "$var: $p is in $m, which this target does not run" >&2; break; }
    sub=.${rel#"$m"}
    $rec && sub=$sub/...
    emit "$m" "$sub"
    break
  done
  $owned && continue

  hit=false
  if $rec; then
    for m in $run_mods; do
      under "$m" "$rel" || continue
      emit "$m" ./...
      hit=true
    done
  fi
  if [ -n "$(GOWORK=off "${GO:-go}" list -find "$p" 2>/dev/null)" ]; then
    emit . "$p"
    hit=true
  fi
  $hit || die "$var: $p matches no package of the root module and no module ($run_mods)"
done

printf '%s' "$out"
