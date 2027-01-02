#!/bin/sh
# verify-pr.sh: the checks a branch passes before its pull request opens; run
# from the repository root (make verify-pr). Six steps, in order, stopping at
# the first failure; each prints what it ran, skipped (and why) or FAIL.
#   1 fmt       make fmt-check
#   2 lint      golangci-lint --new-from-rev=<merge base>, root and every
#               touched nested module; the whole root module, and no nested
#               one, when there is no merge base
#   3 spec      make changelog-check: changelog.d/ against docs/SPEC.md; a
#               changelog: line also notes shipped Go code changed with no
#               fragment, and never fails for it
#   4 workflows make check-ci-python-suites check-buildgates, only when the
#               diff touches .github/ or testdata/*-tests.*, or when there
#               is no merge base (steps 5 and 6 are then skipped)
#   5 coverage  each root-module package new since the merge base meets the
#               floor (coverage-gate.sh), as in make coverage; a new backend
#               or test-only package is left to step 6
#   6 tests     go test -race on each touched package (deleted .go files
#               included; a changed testdata/ file touches the package above
#               it, a go.mod or go.sum every package of its module); one
#               that runs past the timeout, with no failure, race or panic
#               reported before it, is left to CI and named. A
#               touched build/ci/buildgates runs its make targets, and a
#               change to a script, a build/ runner or the Makefile the
#               suites that test it (check-changelog-assembly,
#               check-ci-python-suites, check-fuzz-runner,
#               check-in-toolchain-image, check-it-runner,
#               check-project-scripts, check-scripts). Any change runs
#               check-buildgates and check-releasability, whose tests read
#               files across the tree, once
# Environment: VERIFY_BASE (default main, then origin/main), GOLANGCI
# (golangci-lint; make verify-pr passes the pinned binary), GOLANGCI_FLAGS
# (run), COVERAGE_THRESHOLD (90),
# VERIFY_TEST_TIMEOUT (120s), GOCMD (go), MAKE (make).
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

go_cmd=${GOCMD:-go}
mk=${MAKE:-make}
floor=${COVERAGE_THRESHOLD:-90}
timeout=${VERIFY_TEST_TIMEOUT:-120s}
lint_bin=${GOLANGCI:-golangci-lint}
lint_flags=${GOLANGCI_FLAGS:-run}
[ -f go.mod ] || die "no go.mod here (run from the repository root)"

say() { printf 'verify-pr: %s\n' "$*"; }
fail() { say "$1: FAIL${2:+ ($2)}"; exit 1; }

# The merge base of HEAD and VERIFY_BASE, else origin/main; empty when
# neither names a commit that shares history with HEAD.
base=
for ref in "${VERIFY_BASE:-main}" origin/main; do
  if git rev-parse -q --verify "$ref^{commit}" >/dev/null 2>&1; then
    base=$(git merge-base "$ref" HEAD) || base=
    [ -z "$base" ] || { base_ref=$ref; break; }
  fi
done

changed=
[ -z "$base" ] || changed=$(git diff --name-only --no-renames "$base" HEAD --)

# module_of DIR: the directory of the nearest go.mod at or above DIR ("." for
# the root module).
module_of() {
  _d=$1
  while [ "$_d" != . ]; do
    [ ! -f "$_d/go.mod" ] || { printf '%s\n' "$_d"; return; }
    case $_d in */*) _d=${_d%/*} ;; *) _d=. ;; esac
  done
  echo .
}

# has_go REV DIR: DIR (. for the root) holds a .go file directly in it at REV,
# that is, held a Go package there.
has_go() {
  if [ "$2" = . ]; then _t=$(git ls-tree --name-only "$1" 2>/dev/null); else _t=$(git ls-tree --name-only "$1" -- "$2/" 2>/dev/null); fi
  case $_t in *.go|*.go"$NL"*) return 0 ;; esac
  return 1
}

# has_src DIR: DIR (. for the root) holds a non-test .go file directly in it at
# HEAD, so a coverage profile of it has statements to count.
has_src() {
  if [ "$1" = . ]; then _t=$(git ls-tree --name-only HEAD); else _t=$(git ls-tree --name-only HEAD -- "$1/"); fi
  for _f in $_t; do
    case $_f in *_test.go) ;; *.go) return 0 ;; esac
  done
  return 1
}

# module_pkgs MODULE: every package directory of MODULE at HEAD, testdata/
# and nested modules excluded.
module_pkgs() {
  if [ "$1" = . ]; then git ls-files -- '*.go'; else git ls-files -- "$1/*.go"; fi | while IFS= read -r _f; do
    case /$_f in */testdata/*) continue ;; esac
    case $_f in */*) _d=${_f%/*} ;; *) _d=. ;; esac
    [ "$(module_of "$_d")" != "$1" ] || printf '%s\n' "$_d"
  done | sort -u
}

# The touched package directories, each once: those of the changed .go files,
# added, changed or deleted, whose directory still holds Go files at HEAD; the
# package above a changed file under testdata/, which go test reads (the fuzz
# seed corpus included; the Python suites testdata/*-tests.* are step 4's);
# every package of a module whose go.mod or go.sum changed; and the kit's
# kittest package, which drives scripts/amd-sev-snp/ and so scripts/lib.sh.
pkgs=$(printf '%s\n' "$changed" | while IFS= read -r f; do
  case $f in
    go.mod|go.sum) module_pkgs .; continue ;;
    */go.mod|*/go.sum) module_pkgs "${f%/*}"; continue ;;
    scripts/amd-sev-snp/*|scripts/lib.sh) d=backends/amdsev/integration/kittest ;;
    testdata/*-tests.*) continue ;;
    testdata/*) d=. ;;
    */testdata/*) d=${f%%/testdata/*} ;;
    *.go) case $f in */*) d=${f%/*} ;; *) d=. ;; esac
      [ ! -f "$f" ] || { printf '%s\n' "$d"; continue; } ;;
    *) continue ;;
  esac
  has_go HEAD "$d" || continue
  printf '%s\n' "$d"
done | sort -u)

# The nested modules the diff touches (any changed file, not only .go, and
# deleted ones too).
nested=$(printf '%s\n' "$changed" | while IFS= read -r f; do
  [ -n "$f" ] || continue
  case $f in */*) d=${f%/*} ;; *) d=. ;; esac
  m=$(module_of "$d")
  [ "$m" = . ] || printf '%s\n' "$m"
done | sort -u)

# rel MODULE DIR: DIR as a ./ path inside MODULE.
rel() { if [ "$1" = . ]; then echo "./$2"; elif [ "$1" = "$2" ]; then echo .; else echo "./${2#"$1"/}"; fi; }

# 1. Format.
"$mk" --no-print-directory -s fmt-check || fail fmt "make fmt-check"
say "fmt: ran make fmt-check"

# 2. Lint, on the diff.
if [ -n "$base" ]; then
  # shellcheck disable=SC2086 # GOLANGCI_FLAGS is a word list
  "$lint_bin" $lint_flags --new-from-rev="$base" ./... || fail lint "golangci-lint, root module"
  for m in $nested; do
    # shellcheck disable=SC2086
    (cd "$m" && "$lint_bin" $lint_flags --new-from-rev="$base" ./...) || fail lint "golangci-lint, $m"
  done
  # shellcheck disable=SC2086 # one word per module
  say "lint: ran golangci-lint on the diff from $base_ref (root${nested:+$(printf ' %s' $nested)})"
else
  say "lint: neither ${VERIFY_BASE:-main} nor origin/main names a commit; linting everything"
  # shellcheck disable=SC2086
  "$lint_bin" $lint_flags ./... || fail lint "golangci-lint, root module"
  say "lint: ran golangci-lint on the whole root module (no base)"
fi

# 3. SPEC agreement.
"$mk" --no-print-directory -s changelog-check || fail spec "make changelog-check"
say "spec: ran make changelog-check"
# Whether callers can see a change is for the author and the reviewer to
# judge, so a missing fragment is a note, not a failure. -G leaves out a file
# whose only changed lines are blank or start with "/" (comments).
if [ -z "$base" ]; then
  say "changelog: skipped (no base)"
else
  src=$(git diff --name-only --no-renames -G'^[[:space:]]*[^/[:space:]]' "$base" HEAD -- \
    '*.go' ':!*_test.go' ':!build' ':!scripts' ':!test' ':!internal' ':!*/internal/*' \
    ':!backends/*/integration/*' ':!*testdata/*')
  frag=$(git diff --name-only --no-renames --diff-filter=d "$base" HEAD -- 'changelog.d/*.md')
  if [ -z "$src" ]; then
    say "changelog: skipped (no shipped Go code changed)"
  elif [ -n "$frag" ]; then
    say "changelog: the diff edits a fragment"
  else
    # shellcheck disable=SC2086 # one word per file
    say "changelog: NOTE no changelog.d/ fragment for" $src "- add one, or say in the pull request body why callers see no change"
  fi
fi

# 4. Workflow pin tests.
if [ -z "$base" ]; then
  wf=yes why="no base"
else
  wf=$(printf '%s\n' "$changed" | while IFS= read -r f; do
    case $f in .github/*|testdata/*-tests.*) echo yes; break ;; esac
  done)
  why="the diff touches .github/ or testdata/*-tests.*"
fi
if [ -n "$wf" ]; then
  "$mk" --no-print-directory -s check-ci-python-suites check-buildgates || fail workflows "make check-ci-python-suites check-buildgates"
  say "workflows: ran make check-ci-python-suites check-buildgates ($why)"
else
  say "workflows: skipped (the diff touches neither .github/ nor testdata/*-tests.*)"
fi

# 5 and 6 need the diff.
if [ -z "$base" ]; then
  say "coverage: skipped (no base to tell new packages from)"
  say "tests: skipped (no base to tell touched packages from; run make test)"
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
left=

# golist MODULE DIR: go list DIR in MODULE, its import path on stdout. Returns
# 0 when the package loads, 2 when no file of it builds without build tags,
# 1 on any other error (printed).
golist() {
  if (cd "$1" && "$go_cmd" list "$(rel "$1" "$2")") > "$tmp/list" 2> "$tmp/list.err"; then
    cat "$tmp/list"
    return 0
  fi
  cat "$tmp/list" >> "$tmp/list.err"
  if grep -Eq 'build constraints exclude all Go files|no Go files in' "$tmp/list.err"; then
    return 2
  fi
  cat "$tmp/list.err" >&2
  return 1
}

# gotest MODULE DIR LOG [FLAG...]: go test -race in MODULE on DIR. Returns 0
# on a pass, 2 when the tests ran past the timeout and reported nothing else
# (named in $left), 1 on a failure (the log printed). A test failure, a race
# or a panic reported before the timeout is a failure: the timeout does not
# hide it. Every caller passes -cpu=1,2,8, as the
# Makefile's TESTFLAGS do: some races show only with more than one CPU, and
# a new package's coverage run is its only test run.
gotest() {
  _m=$1 _d=$2 _log=$3
  shift 3
  if (cd "$_m" && "$go_cmd" test -race -count=1 -timeout="$timeout" "$@" "$(rel "$_m" "$_d")") > "$_log" 2>&1; then
    return 0
  fi
  if grep -q 'test timed out after' "$_log" &&
    ! grep -v 'test timed out after' "$_log" |
    grep -Eq '^[[:space:]]*--- FAIL|^WARNING: DATA RACE|race detected during execution of test|^panic: '; then
    left="$left $_d"
    return 2
  fi
  cat "$_log"
  return 1
}

# 5. Coverage on new packages.
new=
for d in $pkgs; do
  has_go "$base" "$d" && continue
  m=$(module_of "$d")
  # The floor binds the root module's packages, as make coverage does. The
  # backend modules run under test-backend-modules with no floor, and a package
  # with no non-test Go file has no statement to count: step 6 tests both.
  case $m in
    .) ;;
    backends/*) say "coverage: $d skipped (module $m has no floor; step 6 tests it)"; continue ;;
    *) continue ;;
  esac
  has_src "$d" || { say "coverage: $d skipped (no non-test Go file; step 6 tests it)"; continue; }
  rc=0
  ip=$(golist "$m" "$d") || rc=$?
  case $rc in
    0) ;;
    2) say "coverage: $d skipped (no package without build tags)"; continue ;;
    *) fail coverage "go list $d" ;;
  esac
  prof="$tmp/cover.out"
  rc=0
  gotest "$m" "$d" "$tmp/log" -cpu=1,2,8 -covermode=atomic -coverprofile="$prof" || rc=$?
  case $rc in
    0) sh "${0%/*}/coverage-gate.sh" "$floor" "$prof" "$ip" || fail coverage "$d is below the $floor% floor" ;;
    2) say "coverage: $d left to CI (its tests run past $timeout)" ;;
    *) fail coverage "go test $d" ;;
  esac
  new="$new $d"
done
if [ -n "$new" ]; then
  say "coverage: ran on the new packages:$new"
else
  say "coverage: skipped (no new package since $base_ref)"
fi

# 6. Touched-package tests. The build/ci/buildgates module runs under the make
# targets that, together, run every one of its tests (check-buildgates once
# only: step 4 may have run it).
ran=
gated=
bg=
for m in $nested; do
  [ "$m" = build/ci/buildgates ] || continue
  gates="check-releasability check-changelog-assembly check-scripts"
  [ -n "$wf" ] || gates="check-buildgates $gates"
  # shellcheck disable=SC2086 # a list of targets
  "$mk" --no-print-directory -s $gates || fail tests "make $gates"
  say "tests: ran make $gates ($m)"
  gated=yes bg=yes
done
# A change to a script, a build/ runner or the Makefile runs the make targets
# that test it: check-changelog-assembly for changelog-assemble.sh,
# check-ci-python-suites for ci-mask-lan.sh and spec-roadmap-check.py,
# check-in-toolchain-image for
# in-toolchain-image*.sh, check-it-runner for the integration runner, its
# test and coverage-gate.sh, which it runs, check-fuzz-runner for build/fuzz/,
# check-project-scripts for the scripts project-scripts_test.sh drives and
# those they run (coverage-gate.sh, release-check-tag.sh, release-notes.sh,
# approved-breaks.sh);
# lib.sh, which most of the scripts source, runs all but
# check-fuzz-runner, and the Makefile all of them. TestScripts reads every
# script under scripts/, so any change there runs check-scripts as well.
# check-changelog-assembly and check-scripts are left out when the buildgates
# targets above ran them.
suites=$(printf '%s\n' "$changed" | while IFS= read -r f; do
  case $f in
    Makefile|scripts/lib.sh)
      printf '%s\n' check-changelog-assembly check-ci-python-suites check-in-toolchain-image \
        check-it-runner check-project-scripts check-scripts
      [ "$f" != Makefile ] || echo check-fuzz-runner ;;
    scripts/changelog-assemble.sh) echo check-changelog-assembly ;;
    scripts/ci-mask-lan.sh|scripts/spec-roadmap-check.py) echo check-ci-python-suites ;;
    scripts/coverage-gate.sh) printf '%s\n' check-it-runner check-project-scripts ;;
    build/docker/devcontainer/run-integration-tests.sh|build/docker/devcontainer/run-integration-tests_test.sh) echo check-it-runner ;;
    build/fuzz/*) echo check-fuzz-runner ;;
    scripts/in-toolchain-image*.sh) echo check-in-toolchain-image ;;
    scripts/swtpm-fixture.sh|scripts/test-runtimesecret.sh|scripts/cross-build.sh|scripts/platform-build.sh|scripts/lint-integration.sh) echo check-project-scripts ;;
    scripts/release-verify.sh|scripts/release-check-tag.sh|scripts/release-notes.sh|scripts/approved-breaks.sh) echo check-project-scripts ;;
    scripts/verify-pr.sh|scripts/project-scripts_test.sh) echo check-project-scripts ;;
  esac
  case $f in scripts/*) echo check-scripts ;; esac
done | sort -u)
targets=
for t in $suites; do
  case $t in check-changelog-assembly|check-scripts) [ -z "$bg" ] || continue ;; esac
  targets="$targets $t"
done
if [ -n "$targets" ]; then
  # shellcheck disable=SC2086 # a list of targets
  "$mk" --no-print-directory -s $targets || fail tests "make$targets"
  say "tests: ran make$targets (the suites of the changed scripts)"
  gated=yes
fi
# The buildgates module's tests read files across the tree: the feature map
# reads scripts/features.map, docs/, go.mod, the root module's Go files and
# test/integration/; the markdown-link check every tracked .md; the Makefile,
# scripts and devcontainer checks their files; check-releasability every
# tracked file. So any change runs check-buildgates and check-releasability,
# each once: step 4 ran check-buildgates for .github/ or testdata/ changes,
# and the buildgates targets above both.
tree=
[ -n "$wf" ] || [ -n "$bg" ] || tree=check-buildgates
[ -n "$bg" ] || tree="${tree:+$tree }check-releasability"
if [ -n "$changed" ] && [ -n "$tree" ]; then
  # shellcheck disable=SC2086 # a list of targets
  "$mk" --no-print-directory -s $tree || fail tests "make $tree"
  say "tests: ran make $tree (every tracked file is a build/ci/buildgates input)"
  gated=yes
fi
for d in $pkgs; do
  case " $new " in *" $d "*) continue ;; esac
  m=$(module_of "$d")
  case $m in
    .|backends/*) ;;
    build/ci/buildgates) continue ;;
    *) say "tests: $d skipped (module $m runs under its own make target)"; continue ;;
  esac
  rc=0
  golist "$m" "$d" >/dev/null || rc=$?
  case $rc in
    0) ;;
    2) continue ;;
    *) fail tests "go list $d" ;;
  esac
  rc=0
  gotest "$m" "$d" "$tmp/log" -cpu=1,2,8 || rc=$?
  [ "$rc" -ne 1 ] || fail tests "go test $d"
  [ "$rc" -ne 0 ] || ran="$ran $d"
done
if [ -n "$ran" ]; then
  say "tests: ran go test -race on:$ran"
elif [ -z "$left" ] && [ -z "$gated" ]; then
  say "tests: skipped (no touched package${new:+ beyond the new ones})"
fi
[ -z "$left" ] || say "tests: left to CI (past $timeout):$left"
