#!/bin/sh
# Tests for seven scripts that decide a gate: swtpm-fixture.sh,
# test-runtimesecret.sh, cross-build.sh, platform-build.sh, lint-integration.sh,
# release-verify.sh and verify-pr.sh (its step selection, on a scratch git
# tree with stub make, golangci-lint and go). Each runs on stub tools on a temporary PATH (go, swtpm,
# swtpm_ioctl and sleep record every call; a knob in the environment makes one
# fail), so no toolchain, TPM, network or Docker is needed. Per script: its
# refusal of bad input, the success path with the exact calls (targets, tags,
# flags, GOEXPERIMENT, CGO_ENABLED), each failure it reports and, for the ones
# that make them, that no temporary directory or swtpm process is left.
# release-verify runs the real release-check-tag.sh on a scratch git tree.
#
#   usage: scripts/project-scripts_test.sh   (also: make check-project-scripts)
#
# A case's conditions are single-quoted strings that `all` evaluates after the
# run, so their expansions are meant to wait and the values they read look
# unused to shellcheck.
# shellcheck disable=SC2016,SC2034
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

pass=0
fail=0
ok() { pass=$((pass + 1)); printf 'ok   %s\n' "$1"; }
bad() {
  fail=$((fail + 1))
  printf 'FAIL %s (rc=%s)\n' "$1" "$rc"
  cat "$D/out" 2>/dev/null || true
  [ ! -f "$D/want" ] || diff "$D/want" "$D/calls" || true
}

# The caller's toolchain settings must not reach the scripts or the stubs.
unset GOOS GOARCH CGO_ENABLED CC CXX GOEXPERIMENT GOFLAGS GOCMD GO_ENCLAVE_SWTPM SWTPM_PORT SWTPM_CTRL_PORT

SH=$(command -v sh)
SLEEP=$(command -v sleep)
D=$(mktemp -d)
cleanup() {
  if [ -f "$D/swtpm.pid" ]; then kill "$(cat "$D/swtpm.pid")" 2>/dev/null || true; fi
  rm -rf "$D"
}
trap cleanup EXIT
mkdir -p "$D/bin" "$D/goroot/bin" "$D/tmp" "$D/empty" "$D/only" "$D/root/backends/tpm"
echo 'module example.com/tpm' > "$D/root/backends/tpm/go.mod"

# rec FILE PREFIX ARG...: append "PREFIX ARG..." to FILE, any path under
# TMPDIR shown as <tmp>, so a mktemp name never reaches a comparison.
cat > "$D/rec.sh" <<'STUB'
rec() {
  _f=$1 _line=$2
  shift 2
  for _a in "$@"; do
    case $_a in
      *"$TMPDIR"/*)
        _pre=${_a%%"$TMPDIR"/*}
        _rest=${_a#*"$TMPDIR"/}
        _a="$_pre<tmp>${_rest#"${_rest%%/*}"}"
        ;;
    esac
    _line="$_line $_a"
  done
  printf '%s\n' "$_line" >> "$_f"
}
STUB

# go: records its environment and arguments. STUB_FAIL is a pattern over
# "GOOS/GOARCH ARGS"; a match prints STUB_FAIL_OUT, when set, to stderr and
# exits STUB_FAIL_RC (3). `env GOROOT` names
# $D/goroot, whose bin/go is this same stub. `list` answers the file selection
# (secret_erase.go on the targets in STUB_ERASE) or the integration file
# counts (STUB_WITH with the tag, STUB_WITHOUT without, each with an _RC).
# STUB_GO_HOLD makes `test` wait for HOLD.release after creating HOLD.started.
cat > "$D/bin/go" <<'STUB'
#!/bin/sh
. "$STUB_D/rec.sh"
env="${GOOS-}/${GOARCH-} cgo=${CGO_ENABLED-} exp=${GOEXPERIMENT-}"
[ -z "${GO_ENCLAVE_SWTPM-}" ] || env="$env swtpm=$GO_ENCLAVE_SWTPM dir=${PWD##*/}"
[ -z "${CC-}" ] || env="$env cc=$CC"
rec "$STUB_CALLS" "${0#"$STUB_D"/} $env :" "$@"
# shellcheck disable=SC2254
case "${GOOS-}/${GOARCH-} $*" in
  ${STUB_FAIL:-no-failure})
    [ -z "${STUB_FAIL_OUT-}" ] || printf '%s\n' "$STUB_FAIL_OUT" >&2
    exit "${STUB_FAIL_RC:-3}" ;;
esac
case $1 in
  env) printf '%s\n' "$STUB_D/goroot" ;;
  list)
    case "$*" in
      *join*)
        case " ${STUB_ERASE-linux/amd64 linux/arm64} " in
          *" $GOOS/$GOARCH "*) echo 'secret.go secret_erase.go' ;;
          *) echo 'secret.go secret_noerase.go' ;;
        esac ;;
      *-tags=integration*) printf '%s\n' "${STUB_WITH-10}"; exit "${STUB_WITH_RC:-0}" ;;
      *) printf '%s\n' "${STUB_WITHOUT-00}"; exit "${STUB_WITHOUT_RC:-0}" ;;
    esac ;;
  test)
    if [ -n "${STUB_GO_HOLD-}" ]; then
      : > "$STUB_GO_HOLD.started"
      n=0
      until [ -e "$STUB_GO_HOLD.release" ] || [ "$n" -ge 30 ]; do "$STUB_SLEEP" 1; n=$((n + 1)); done
    fi ;;
esac
exit 0
STUB
cp "$D/bin/go" "$D/goroot/bin/go"

# swtpm: records its arguments in swtpm.calls (it runs in the background, so
# apart from the other calls), its pid in swtpm.pid, then runs until killed;
# STUB_SWTPM_EXIT makes it exit at once instead.
cat > "$D/bin/swtpm" <<'STUB'
#!/bin/sh
. "$STUB_D/rec.sh"
rec "$STUB_D/swtpm.calls" swtpm "$@"
echo "$$" > "$STUB_D/swtpm.pid"
[ -z "${STUB_SWTPM_EXIT-}" ] || exit "$STUB_SWTPM_EXIT"
exec "$STUB_SLEEP" 300
STUB
# swtpm_ioctl: fails its first STUB_IOCTL_FAILS calls, then answers.
cat > "$D/bin/swtpm_ioctl" <<'STUB'
#!/bin/sh
. "$STUB_D/rec.sh"
rec "$STUB_CALLS" swtpm_ioctl "$@"
n=$(cat "$STUB_D/ioctl.n" 2>/dev/null || echo 0)
echo $((n + 1)) > "$STUB_D/ioctl.n"
[ "$n" -ge "${STUB_IOCTL_FAILS:-0}" ]
STUB
# sleep: records, never waits.
cat > "$D/bin/sleep" <<'STUB'
#!/bin/sh
. "$STUB_D/rec.sh"
rec "$STUB_CALLS" sleep "$@"
STUB
chmod +x "$D/bin/go" "$D/goroot/bin/go" "$D/bin/swtpm" "$D/bin/swtpm_ioctl" "$D/bin/sleep"
cp "$D/bin/swtpm" "$D/only/swtpm"

reset() {
  rm -f "$D/calls" "$D/want" "$D/swtpm.calls" "$D/swtpm.pid" "$D/ioctl.n" "$D/hold".*
  : > "$D/calls"
  rc=0
}
# run DIR [VAR=VALUE...] CMD...: CMD in DIR on the stub PATH, its status in
# $rc, its output in $D/out.
run() {
  reset
  _dir=$1
  shift
  (cd "$_dir" && env PATH="$D/bin:$PATH" TMPDIR="$D/tmp" STUB_D="$D" STUB_CALLS="$D/calls" \
    STUB_SLEEP="$SLEEP" "$@") > "$D/out" 2>&1 || rc=$?
}
rc_is() { [ "$rc" = "$1" ]; }
says() { grep -qF -- "$1" "$D/out"; }
no_calls() { [ ! -s "$D/calls" ]; }
# calls_are LINE...: the recorded calls are exactly these lines, in order.
calls_are() { printf '%s\n' "$@" > "$D/want"; cmp -s "$D/want" "$D/calls"; }
tmp_empty() { [ -z "$(ls -A "$D/tmp")" ]; }
swtpm_gone() { [ -f "$D/swtpm.pid" ] && ! kill -0 "$(cat "$D/swtpm.pid")" 2>/dev/null; }
check() { if "$@"; then ok "$what"; else bad "$what"; fi; }
all() { for _c in "$@"; do eval "$_c" || return 1; done; }

# --- swtpm-fixture.sh ---------------------------------------------------------
fixture="$here/swtpm-fixture.sh"
tpm_test='test -race -count=1 -tags swtpm -run OnSWTPM -v ./...'
swtpm_line() {
  echo "swtpm socket --tpm2 --tpmstate dir=<tmp> --server type=tcp,port=$1,bindaddr=127.0.0.1 --ctrl type=tcp,port=$2,bindaddr=127.0.0.1 --flags not-need-init,startup-clear --log file=<tmp>/swtpm.log,level=1"
}
swtpm_started() { [ "$(cat "$D/swtpm.calls")" = "$(swtpm_line "$1" "$2")" ]; }

for p in abc 0 0123 -1 65536 123456; do
  run "$D/root" SWTPM_PORT="$p" "$SH" "$fixture"
  what="swtpm-fixture: SWTPM_PORT '$p' is refused before swtpm starts"
  check all 'rc_is 1' 'says "port '"'$p'"' is"' no_calls '[ ! -f "$D/swtpm.calls" ]'
done
run "$D/root" SWTPM_CTRL_PORT=99999 "$SH" "$fixture"
what="swtpm-fixture: an out-of-range SWTPM_CTRL_PORT is refused"
check all 'rc_is 1' 'says "out of range"' '[ ! -f "$D/swtpm.calls" ]'
run "$D/root" SWTPM_PORT=4000 SWTPM_CTRL_PORT=4000 "$SH" "$fixture"
what="swtpm-fixture: equal command and control ports are refused"
check all 'rc_is 1' 'says "must differ"' '[ ! -f "$D/swtpm.calls" ]'
run "$D/root" PATH="$D/empty" "$SH" "$fixture"
what="swtpm-fixture: no swtpm on PATH fails the run"
check all 'rc_is 1' 'says "swtpm is not on PATH"'
run "$D/root" PATH="$D/only" "$SH" "$fixture"
what="swtpm-fixture: no swtpm_ioctl on PATH fails the run"
check all 'rc_is 1' 'says "swtpm_ioctl is not on PATH"' '[ ! -f "$D/swtpm.calls" ]'
run "$D" "$SH" "$fixture"
what="swtpm-fixture: outside the repository root it refuses"
check all 'rc_is 1' 'says "no backends/tpm/go.mod"' '[ ! -f "$D/swtpm.calls" ]'

run "$D/root" STUB_IOCTL_FAILS=2 "$SH" "$fixture"
what="swtpm-fixture: polls the control port, runs the swtpm suite, stops swtpm, removes its state"
check all 'rc_is 0' 'swtpm_started 2321 2322' 'calls_are \
  "swtpm_ioctl --tcp 127.0.0.1:2322 -g" "sleep 1" \
  "swtpm_ioctl --tcp 127.0.0.1:2322 -g" "sleep 1" \
  "swtpm_ioctl --tcp 127.0.0.1:2322 -g" \
  "bin/go / cgo= exp= swtpm=tcp:127.0.0.1:2321 dir=tpm : $tpm_test"' \
  'says "swtpm on 127.0.0.1:2321 (control 2322)"' swtpm_gone tmp_empty

run "$D/root" SWTPM_PORT=4001 SWTPM_CTRL_PORT=4002 "$SH" "$fixture"
what="swtpm-fixture: SWTPM_PORT and SWTPM_CTRL_PORT reach swtpm, the poll and the suite"
check all 'rc_is 0' 'swtpm_started 4001 4002' 'calls_are \
  "swtpm_ioctl --tcp 127.0.0.1:4002 -g" \
  "bin/go / cgo= exp= swtpm=tcp:127.0.0.1:4001 dir=tpm : $tpm_test"' swtpm_gone tmp_empty

run "$D/root" STUB_FAIL='/ test*' STUB_FAIL_RC=7 "$SH" "$fixture"
what="swtpm-fixture: a failing suite fails the run with its status, and cleans up"
check all 'rc_is 7' swtpm_gone tmp_empty

run "$D/root" STUB_IOCTL_FAILS=99 "$SH" "$fixture"
what="swtpm-fixture: a swtpm that never answers fails after 30 polls, and cleans up"
check all 'rc_is 1' 'says "did not answer on 127.0.0.1:2322 within 30 s"' swtpm_gone tmp_empty \
  '! grep -q "^bin/go" "$D/calls"'

run "$D/root" STUB_IOCTL_FAILS=99 STUB_SWTPM_EXIT=1 "$SH" "$fixture"
what="swtpm-fixture: a swtpm that exits before it answers fails the run, and cleans up"
check all 'rc_is 1' 'says "swtpm exited before it answered"' tmp_empty '! grep -q "^bin/go" "$D/calls"'

# TERM while the suite runs: the trap stops swtpm and removes its state.
reset
(cd "$D/root" && exec env PATH="$D/bin:$PATH" TMPDIR="$D/tmp" STUB_D="$D" STUB_CALLS="$D/calls" \
  STUB_SLEEP="$SLEEP" STUB_GO_HOLD="$D/hold" "$SH" "$fixture") > "$D/out" 2>&1 &
bg=$!
n=0
until [ -e "$D/hold.started" ] || [ "$n" -ge 30 ]; do "$SLEEP" 1; n=$((n + 1)); done
kill -TERM "$bg" 2>/dev/null || true
: > "$D/hold.release"
wait "$bg" || rc=$?
what="swtpm-fixture: TERM during the suite exits 143, stops swtpm and removes its state"
check all 'rc_is 143' swtpm_gone tmp_empty

# --- test-runtimesecret.sh ----------------------------------------------------
rts="$here/test-runtimesecret.sh"
proof='^TestWithAEAD_ErasesTheKeyScheduleUnderRuntimeSecret$'
sel() { echo "goroot/bin/go $1 cgo=0 exp=runtimesecret : list -f {{join .GoFiles \" \"}} ."; }
selection="$(sel linux/amd64)$NL$(sel linux/arm64)$NL$(sel linux/386)$NL$(sel android/amd64)$NL$(sel android/arm64)$NL$(sel darwin/arm64)"

run "$D/root" GOEXPERIMENT=bogus CGO_ENABLED=1 "$SH" "$rts" -race -count=1
what="test-runtimesecret: resolves the toolchain with the experiment unset, checks six targets, runs suite and proof"
check all 'rc_is 0' 'calls_are "bin/go / cgo=1 exp= : env GOROOT" "$selection" \
  "goroot/bin/go / cgo=1 exp=runtimesecret : test -race -count=1 -skip $proof ./..." \
  "goroot/bin/go / cgo=1 exp=runtimesecret : test -count=5 -cpu=1,2,8 -run $proof ."' \
  'says "erasure selection darwin/arm64: secret_noerase.go"'

run "$D/root" STUB_ERASE=linux/amd64 "$SH" "$rts" -count=1
what="test-runtimesecret: linux/arm64 without secret_erase.go fails before any test"
check all 'rc_is 1' 'says "on linux/arm64 does not build secret_erase.go"' '! grep -q " : test" "$D/calls"'

run "$D/root" STUB_ERASE='linux/amd64 linux/arm64 linux/386' "$SH" "$rts" -count=1
what="test-runtimesecret: linux/386 with secret_erase.go fails before any test"
check all 'rc_is 1' 'says "on linux/386 does not build secret_noerase.go"' '! grep -q " : test" "$D/calls"'

run "$D/root" STUB_FAIL='/ env*' "$SH" "$rts" -count=1
what="test-runtimesecret: a failing go env GOROOT fails the run before any build"
check all '! rc_is 0' 'calls_are "bin/go / cgo= exp= : env GOROOT"'

run "$D/root" STUB_FAIL='/ test -count=1*' "$SH" "$rts" -count=1
what="test-runtimesecret: a failing suite fails the run and the proof does not run"
check all 'rc_is 3' '! grep -q -- "-cpu=1,2,8" "$D/calls"'

run "$D/root" STUB_FAIL='/ test -count=5*' "$SH" "$rts" -count=1
what="test-runtimesecret: a failing erasure proof fails the run"
check all 'rc_is 3' 'grep -q -- "-cpu=1,2,8" "$D/calls"'

# --- cross-build.sh -----------------------------------------------------------
xb="$here/cross-build.sh"
xcalls() {
  for _t in "$@"; do
    printf '%s\n' "bin/go $_t cgo=0 exp= : build ./... ./cmd/x" "bin/go $_t cgo=0 exp= : vet ./... ./cmd/x" \
      "bin/go $_t cgo=0 exp= : test -c -o <tmp>/ ./... ./cmd/x"
  done
}

run "$D/root" "$SH" "$xb" linux/amd64 ./...
what="cross-build: no -- is a usage error"
check all 'rc_is 1' 'says "usage:"' no_calls

run "$D/root" "$SH" "$xb" -- ./...
what="cross-build: no target is a usage error"
check all 'rc_is 1' 'says "usage:"' no_calls

run "$D/root" "$SH" "$xb" linux/amd64 --
what="cross-build: no package is a usage error"
check all 'rc_is 1' 'says "usage:"' no_calls

run "$D/root" CGO_ENABLED=1 "$SH" "$xb" linux/amd64 darwin/arm64 -- ./... ./cmd/x
what="cross-build: builds, vets and links tests per target with cgo off, and removes its output"
check all 'rc_is 0' 'calls_are "$(xcalls linux/amd64 darwin/arm64)"' 'says "cross-build darwin/arm64"' tmp_empty

run "$D/root" STUB_FAIL='darwin/arm64 vet*' "$SH" "$xb" linux/amd64 darwin/arm64 -- ./... ./cmd/x
what="cross-build: a failing vet on one target fails the run there, and removes its output"
check all 'rc_is 3' 'calls_are "$(xcalls linux/amd64)" "bin/go darwin/arm64 cgo=0 exp= : build ./... ./cmd/x" \
  "bin/go darwin/arm64 cgo=0 exp= : vet ./... ./cmd/x"' tmp_empty

run "$D/root" STUB_FAIL='linux/amd64 test*' "$SH" "$xb" linux/amd64 darwin/arm64 -- ./... ./cmd/x
what="cross-build: a test binary that does not link fails the run"
check all 'rc_is 3' '! grep -q darwin "$D/calls"' tmp_empty

# --- platform-build.sh --------------------------------------------------------
pb="$here/platform-build.sh"
# vet has cgo on, with a C compiler that always fails.
pcalls() {
  for _t in "$@"; do
    printf '%s\n' "bin/go $_t cgo=0 exp= : build ./... ./cmd/x" "bin/go $_t cgo=1 exp= cc=false : vet ./... ./cmd/x"
  done
}
pusage() {
  what="platform-build: $1 is a usage error"
  shift
  run "$D/root" "$SH" "$pb" "$@"
  check all 'rc_is 1' 'says "usage:"' no_calls
}
pusage "no argument"
pusage "no mode" ios/arm64 -- .
pusage "an unknown mode" links ios/arm64 -- .
for m in builds refuses; do
  pusage "$m with no --" "$m" ios/arm64 .
  pusage "$m with no target" "$m" -- .
  pusage "$m with no package" "$m" ios/arm64 --
done

run "$D/root" CGO_ENABLED=1 "$SH" "$pb" builds ios/arm64 ios/amd64 -- ./... ./cmd/x
what="platform-build: builds runs build and vet per target, with no C compiler, and links no test"
check all 'rc_is 0' 'calls_are "$(pcalls ios/arm64 ios/amd64)"' 'says "platform-build builds ios/amd64"'

run "$D/root" STUB_FAIL='ios/arm64 build*' "$SH" "$pb" builds ios/arm64 ios/amd64 -- ./... ./cmd/x
what="platform-build: builds with a failing build fails there"
check all 'rc_is 3' 'calls_are "bin/go ios/arm64 cgo=0 exp= : build ./... ./cmd/x"'

run "$D/root" STUB_FAIL='ios/arm64 vet*' "$SH" "$pb" builds ios/arm64 ios/amd64 -- ./... ./cmd/x
what="platform-build: builds with a failing vet fails there and does not reach the next target"
check all 'rc_is 3' 'calls_are "$(pcalls ios/arm64)"'

refused='# example.com/x
./osmem_unsupported.go:22:11: undefined: go_enclave_does_not_support_this_GOOS'
run "$D/root" CGO_ENABLED=1 STUB_FAIL='* build*' STUB_FAIL_OUT="$refused" "$SH" "$pb" refuses js/wasm plan9/amd64 -- .
what="platform-build: refuses passes when every target fails with the named identifier"
check all 'rc_is 0' 'calls_are "bin/go js/wasm cgo=0 exp= : build ." "bin/go plan9/amd64 cgo=0 exp= : build ."' \
  'says "platform-build refuses plan9/amd64"'

run "$D/root" STUB_FAIL='js/wasm build*' STUB_FAIL_OUT="$refused" "$SH" "$pb" refuses js/wasm plan9/amd64 -- .
what="platform-build: refuses fails when a target builds"
check all 'rc_is 1' 'says "plan9/amd64 builds; it must not"'

for c in 'a compiler error with other text:./x.go:1:2: undefined: other' \
  'a longer identifier:./x.go:1:2: undefined: go_enclave_does_not_support_this_GOOS_yet' \
  'no compiler error:go: no such tool "compile"' \
  "a second compiler error beside the identifier:$refused$NL./x.go:1:2: undefined: other"; do
  text=${c#*:}
  run "$D/root" STUB_FAIL='* build*' STUB_FAIL_OUT="$text" "$SH" "$pb" refuses js/wasm plan9/amd64 -- .
  what="platform-build: refuses fails on ${c%%:*}, and prints the output"
  check all 'rc_is 1' 'says "js/wasm fails for another reason"' 'says "${text##*"$NL"}"' '! grep -q plan9 "$D/calls"'
done

# --- lint-integration.sh ------------------------------------------------------
li="$here/lint-integration.sh"
fmt='{{len .TestGoFiles}}{{len .XTestGoFiles}}'
lcalls() {
  for _p in "$@"; do
    printf '%s\n' "bin/go / cgo= exp= : list -tags=integration -f $fmt ./test/integration/$_p" \
      "bin/go / cgo= exp= : list -e -f $fmt ./test/integration/$_p"
  done
}

run "$D/root" "$SH" "$li"
what="lint-integration: no package is a usage error"
check all 'rc_is 1' 'says "usage:"' no_calls

run "$D/root" "$SH" "$li" enclave other
what="lint-integration: every package's suite needs the integration tag"
check all 'rc_is 0' 'calls_are "$(lcalls enclave other)"'

run "$D/root" STUB_WITHOUT= STUB_WITHOUT_RC=1 "$SH" "$li" enclave
what="lint-integration: a package that fails to list without the tag passes"
check all 'rc_is 0' 'calls_are "$(lcalls enclave)"'

run "$D/root" STUB_WITH=00 "$SH" "$li" enclave
what="lint-integration: a tag that selects no test files fails"
check all 'rc_is 1' 'says "-tags=integration selects no test files in test/integration/enclave"'

run "$D/root" STUB_WITH= STUB_WITH_RC=1 "$SH" "$li" enclave
what="lint-integration: a package that fails to list with the tag fails"
check all '! rc_is 0' 'calls_are "bin/go / cgo= exp= : list -tags=integration -f $fmt ./test/integration/enclave"'

run "$D/root" STUB_WITHOUT=01 "$SH" "$li" enclave
what="lint-integration: test files that build without the tag fail"
check all 'rc_is 1' 'says "test/integration/enclave has test files that build WITHOUT the integration tag (01)"'

# --- release-verify.sh --------------------------------------------------------
rv="$here/release-verify.sh"
GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
export GIT_CONFIG_GLOBAL GIT_CONFIG_NOSYSTEM GIT_AUTHOR_NAME GIT_AUTHOR_EMAIL GIT_COMMITTER_NAME GIT_COMMITTER_EMAIL
R="$D/rel"
git init -q -b main "$R"
echo scratch > "$R/README"
git -C "$R" add README
git -C "$R" commit -q -m first
git -C "$R" branch old
echo 1.2.3 > "$R/VERSION"
printf '# Changelog\n\n## [Unreleased]\n\n## [v1.2.3] - 2026-01-01\n\n### Added\n\n- A thing.\n' > "$R/CHANGELOG.md"
mkdir -p "$R/docs/public-surface-stability"
printf '{\n  "breaks": [],\n  "released": []\n}\n' > "${R:?}/docs/public-surface-stability/approved-breaks.json"
git -C "$R" add VERSION CHANGELOG.md docs
git -C "$R" commit -q -m release

run "$R" "$SH" "$rv"
what="release-verify: no tag is a usage error"
check all 'rc_is 1' 'says "usage:"'

run "$R" "$SH" "$rv" ''
what="release-verify: an empty tag is refused"
check all 'rc_is 1' 'says "TAG=vX.Y.Z[-pre] is required"'

for ref in -x 'main branch' 'main;true' 'main$(id)'; do
  run "$R" "$SH" "$rv" v1.2.3 "$ref"
  what="release-verify: MAIN_REF '$ref' is refused before any check"
  check all 'rc_is 1' 'says "MAIN_REF is not a plain ref name"' '! says "agrees"'
done

run "$R" "$SH" "$rv" v1.2.3
what="release-verify: a tag that agrees with VERSION and CHANGELOG.md passes"
check all 'rc_is 0' 'says "v1.2.3 agrees with VERSION and CHANGELOG.md"' '! says "HEAD is on"'

run "$R" "$SH" "$rv" v1.2.3 main
what="release-verify: HEAD on MAIN_REF passes"
check all 'rc_is 0' 'says "release-verify: HEAD is on main"'

run "$R" "$SH" "$rv" v1.2.4 main
what="release-verify: a tag that disagrees with VERSION fails before the ref check"
check all 'rc_is 1' "says \"VERSION reads '1.2.3' but the tag is 'v1.2.4'\"" '! says "HEAD is on"'

run "$R" "$SH" "$rv" v1.2.3 nosuch
what="release-verify: a MAIN_REF that names no commit fails"
check all 'rc_is 1' "says \"MAIN_REF 'nosuch' does not name a commit\""

run "$R" "$SH" "$rv" v1.2.3 old
what="release-verify: HEAD not on MAIN_REF fails"
check all 'rc_is 1' 'says "is not on old"'

# --- verify-pr.sh -------------------------------------------------------------
# Stub make, golangci-lint and go in $D/vbin record "NAME DIR : ARGS"; a call
# whose "NAME ARGS" matches STUB_FAIL exits 1, printing first the lines of
# STUB_LOG, then a test timeout when STUB_TIMEOUT is set. go list answers example.com/m/<dir>; go test
# -coverprofile writes one statement of that package, hit STUB_HITS times (1).
vp="$here/verify-pr.sh"
mkdir -p "$D/vbin"
for t in make golangci-lint go; do
  cat > "$D/vbin/$t" <<'STUB'
#!/bin/sh
. "$STUB_D/rec.sh"
rec "$STUB_CALLS" "${0##*/} ${PWD##*/} :" "$@"
# shellcheck disable=SC2254
case "${0##*/} $*" in
  ${STUB_FAIL:-no-failure})
    [ -z "${STUB_LOG-}" ] || printf '%s\n' "$STUB_LOG"
    [ -z "${STUB_TIMEOUT-}" ] || echo 'panic: test timed out after 2m0s'
    exit 1 ;;
esac
[ "${0##*/}" = go ] || exit 0
for a; do
  case $a in -coverprofile=*) prof=${a#-coverprofile=} ;; esac
  pkg=${a#./}
done
case $1 in
  list) echo "example.com/m/$pkg" ;;
  test) [ -z "${prof-}" ] || printf 'mode: atomic\nexample.com/m/%s/a.go:1.1,2.2 1 %s\n' "$pkg" "${STUB_HITS-1}" > "$prof" ;;
esac
STUB
  chmod +x "$D/vbin/$t"
done
V="$D/vr"
git init -q -b main "$V"
echo 'module example.com/m' > "$V/go.mod"
mkdir -p "$V/old" "$V/gone" "$V/backends/b" "$V/build/ci/buildgates"
echo 'package old' > "$V/old/old.go"
echo 'package old' > "$V/old/keep.go"
echo 'package gone' > "$V/gone/gone.go"
echo 'package m' > "$V/root.go"
mkdir -p "$V/notgo" "$V/par/child"
echo notes > "$V/notgo/README.md"
echo 'package child' > "$V/par/child/c.go"
echo 'module example.com/g' > "$V/build/ci/buildgates/go.mod"
echo 'package buildgates' > "$V/build/ci/buildgates/gates.go"
echo 'module example.com/b' > "$V/backends/b/go.mod"
echo 'package b' > "$V/backends/b/b.go"
mkdir -p "$V/backends/amdsev/integration/kittest"
echo 'module example.com/a' > "$V/backends/amdsev/go.mod"
echo 'package kittest' > "$V/backends/amdsev/integration/kittest/k.go"
mkdir -p "$V/changelog.d"
echo '### Fixed' > "$V/changelog.d/old.md"
git -C "$V" add -A
git -C "$V" commit -q -m base
vbase=$(git -C "$V" rev-parse HEAD)
# topic FILE...: branch topic from main, adding or changing each FILE.
topic() {
  git -C "$V" checkout -q -B topic main
  for _f in "$@"; do
    case $_f in */*) mkdir -p "$V/${_f%/*}" ;; esac
    case $_f in *.go) _p=${_f%/*}; echo "package ${_p##*/} // $_f" ;; *) echo changed ;; esac >> "$V/$_f"
  done
  git -C "$V" add -A
  git -C "$V" commit -q -m topic
}
vrun() { run "$V" PATH="$D/vbin:$PATH" MAKE=make GOCMD=go GOLANGCI=golangci-lint GOLANGCI_FLAGS=run \
  COVERAGE_THRESHOLD=90 VERIFY_BASE= "$@" "$SH" "$vp"; }
called() { grep -qxF -- "$1" "$D/calls"; }
lint_diff="golangci-lint vr : run --new-from-rev=$vbase ./..."
wf_make='make vr : --no-print-directory -s check-ci-python-suites check-buildgates'
gotest_old='go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 ./old'

topic old/old.go
vrun
what="verify-pr: a Go change runs fmt, the diff lint, changelog-check and the package's tests; workflows and coverage skip"
check all 'rc_is 0' 'called "make vr : --no-print-directory -s fmt-check"' 'called "$lint_diff"' \
  'called "make vr : --no-print-directory -s changelog-check"' '! called "$wf_make"' 'called "$gotest_old"' \
  'says "workflows: skipped"' 'says "coverage: skipped (no new package since main)"' 'says "tests: ran go test -race on: old"' \
  'says "tests: ran make check-buildgates check-releasability"' '[ "$(grep -c "^verify-pr: " "$D/out")" -eq 8 ]'

for f in old/old.go backends/b/b.go; do
  topic "$f"
  vrun
  what="verify-pr: a change to $f with no changelog fragment is noted, not failed"
  check all 'rc_is 0' 'says "changelog: NOTE no changelog.d/ fragment for $f - add one"'
done

topic old/old.go changelog.d/sealing.md
vrun
what="verify-pr: a shipped Go change with a changelog fragment gets no note"
check all 'rc_is 0' 'says "changelog: the diff edits a fragment"' '! says "changelog: NOTE"'

topic old/old_test.go build/ci/buildgates/gates.go backends/amdsev/integration/kittest/k.go docs/x.md
vrun
what="verify-pr: tests, build gates, the hardware suite and docs need no changelog fragment"
check all 'rc_is 0' 'says "changelog: skipped (no shipped Go code changed)"'

topic docs/x.md
echo '// note' >> "$V/old/old.go"
git -C "$V" commit -q -a -m comment
vrun
what="verify-pr: a comment-only Go change needs no changelog fragment"
check all 'rc_is 0' 'says "changelog: skipped (no shipped Go code changed)"'

topic old/old.go
git -C "$V" rm -q changelog.d/old.md
git -C "$V" commit -q -m "delete the fragment"
vrun
what="verify-pr: a deleted changelog fragment does not count as one"
check all 'rc_is 0' 'says "changelog: NOTE no changelog.d/ fragment for old/old.go - add one"'

for f in .github/workflows/x.yml testdata/x-tests.py; do
  topic "$f"
  vrun
  what="verify-pr: a diff touching $f runs the workflow suites; no package is tested"
  check all 'rc_is 0' 'called "$wf_make"' 'says "workflows: ran make check-ci-python-suites check-buildgates"' \
    'says "tests: ran make check-releasability (every tracked file"' '[ "$(grep -c "check-buildgates" "$D/calls")" -eq 1 ]' \
    '! grep -q "test -race" "$D/calls"'
done

topic docs/x.md testdata/other.txt
vrun
what="verify-pr: a diff outside .github/ and testdata/*-tests.* skips the workflow suites"
check all 'rc_is 0' '! called "$wf_make"' 'says "workflows: skipped"'

topic notgo/a.go par/a.go
vrun
what="verify-pr: a first package in a directory that held no Go file at the base is new"
check all 'rc_is 0' 'says "coverage: ran on the new packages: notgo par"' \
  'called "go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 -covermode=atomic -coverprofile=<tmp>/cover.out ./par"'

topic root.go
vrun
what="verify-pr: the root package, with Go files at the base, is not new"
check all 'rc_is 0' 'says "coverage: skipped (no new package since main)"' '! grep -q "coverprofile" "$D/calls"'

topic newpkg/a.go old/old.go
vrun
what="verify-pr: a new package is held to the floor, and tested once"
check all 'rc_is 0' 'called "go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 -covermode=atomic -coverprofile=<tmp>/cover.out ./newpkg"' \
  'says "example.com/m/newpkg coverage: 100.00%"' 'says "coverage: ran on the new packages: newpkg"' \
  'says "tests: ran go test -race on: old"' '[ "$(grep -c "test -race.*newpkg" "$D/calls")" -eq 1 ]' tmp_empty

vrun STUB_HITS=0
what="verify-pr: a new package below the floor fails the run before the tests"
check all 'rc_is 1' 'says "is below the 90% floor"' 'says "coverage: FAIL (newpkg is below the 90% floor)"' '! called "$gotest_old"' tmp_empty

topic old/old.go
vrun STUB_FAIL='make*fmt-check'
what="verify-pr: a format failure stops the run before the lint"
check all 'rc_is 1' 'says "fmt: FAIL (make fmt-check)"' '! grep -q "^golangci-lint" "$D/calls"'

vrun STUB_FAIL='golangci-lint*'
what="verify-pr: a lint failure stops the run before changelog-check"
check all 'rc_is 1' 'says "lint: FAIL (golangci-lint, root module)"' '! called "make vr : --no-print-directory -s changelog-check"'

vrun STUB_FAIL='make*changelog-check'
what="verify-pr: a changelog-check failure stops the run before the tests"
check all 'rc_is 1' 'says "spec: FAIL (make changelog-check)"' '! called "$gotest_old"'

vrun STUB_FAIL='go test*./old'
what="verify-pr: a failing touched package fails the run"
check all 'rc_is 1' 'says "tests: FAIL (go test old)"' tmp_empty

vrun STUB_FAIL='go test*./old' STUB_TIMEOUT=1
what="verify-pr: a package whose tests run past the timeout is left to CI and named"
check all 'rc_is 0' 'says "tests: left to CI (past 120s): old"' tmp_empty

# A run that fails or races and then hangs is a failure: the timeout does not
# hide what came before it, and the log is printed.
for l in '--- FAIL: TestA (0.00s)' '    --- FAIL: TestA/sub (0.00s)' 'WARNING: DATA RACE' \
  'testing.go:1490: race detected during execution of test' 'panic: boom'; do
  vrun STUB_FAIL='go test*./old' STUB_LOG="$l" STUB_TIMEOUT=1
  what="verify-pr: a package that reports \"$l\" and then runs past the timeout fails the run"
  check all 'rc_is 1' 'says "tests: FAIL (go test old)"' 'says "$l"' 'says "panic: test timed out after"' \
    '! says "left to CI"' tmp_empty
done

vrun STUB_FAIL='go list*./old' STUB_LOG='go: errors parsing go.mod'
what="verify-pr: a touched package go list cannot load fails the run, its error printed"
check all 'rc_is 1' 'says "tests: FAIL (go list old)"' 'says "go: errors parsing go.mod"' '! called "$gotest_old"' tmp_empty

vrun STUB_FAIL='go list*./old' STUB_LOG='package example.com/m/old: build constraints exclude all Go files in old'
what="verify-pr: a touched package with no file outside build tags is passed over"
check all 'rc_is 0' '! called "$gotest_old"' '! says "FAIL"' tmp_empty

topic newpkg/a.go
vrun STUB_FAIL='go test*./newpkg' STUB_LOG='--- FAIL: TestA (0.00s)' STUB_TIMEOUT=1
what="verify-pr: a new package that fails and then runs past the timeout fails coverage"
check all 'rc_is 1' 'says "coverage: FAIL (go test newpkg)"' 'says "--- FAIL: TestA"' '! says "left to CI"' tmp_empty

vrun STUB_FAIL='go test*./newpkg' STUB_TIMEOUT=1
what="verify-pr: a new package whose tests only run past the timeout is left to CI"
check all 'rc_is 0' 'says "coverage: newpkg left to CI"' tmp_empty

vrun STUB_FAIL='go list*./newpkg' STUB_LOG='go: errors parsing go.mod'
what="verify-pr: a new package go list cannot load fails coverage, its error printed"
check all 'rc_is 1' 'says "coverage: FAIL (go list newpkg)"' 'says "go: errors parsing go.mod"' tmp_empty

vrun STUB_FAIL='go list*./newpkg' STUB_LOG='package example.com/m/newpkg: build constraints exclude all Go files in newpkg'
what="verify-pr: a new package with no file outside build tags skips coverage"
check all 'rc_is 0' 'says "coverage: newpkg skipped (no package without build tags)"' tmp_empty

topic backends/b/b.go
vrun
what="verify-pr: a nested module under backends/ is linted and tested from its own go.mod"
check all 'rc_is 0' 'called "$lint_diff"' 'called "golangci-lint b : run --new-from-rev=$vbase ./..."' \
  'called "go b : test -race -count=1 -timeout=120s -cpu=1,2,8 ."' 'says "tests: ran go test -race on: backends/b"'

# The floor binds the root module's packages, as make coverage does; the
# backend modules run under test-backend-modules without it, so a new package there
# has its tests run in its own module and is held to no floor.
topic backends/b/newp/a.go
vrun STUB_HITS=0
what="verify-pr: a new package of a backend module is tested in its module and not held to the floor"
check all 'rc_is 0' '! grep -q "coverprofile" "$D/calls"' 'says "coverage: backends/b/newp skipped"' \
  'called "go b : test -race -count=1 -timeout=120s -cpu=1,2,8 ./newp"' 'says "tests: ran go test -race on: backends/b/newp"' tmp_empty

topic newpkg/a.go backends/b/newp/a.go
vrun
what="verify-pr: beside a new backend package, a new root-module package is still held to the floor"
check all 'rc_is 0' 'says "coverage: ran on the new packages: newpkg"' \
  'called "go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 -covermode=atomic -coverprofile=<tmp>/cover.out ./newpkg"' \
  '[ "$(grep -c "coverprofile" "$D/calls")" -eq 1 ]' 'called "go b : test -race -count=1 -timeout=120s -cpu=1,2,8 ./newp"' \
  'says "tests: ran go test -race on: backends/b/newp"'

vrun STUB_HITS=0
what="verify-pr: a new root-module package below the floor fails beside a new backend package"
check all 'rc_is 1' 'says "coverage: FAIL (newpkg is below the 90% floor)"' tmp_empty

# A package with no non-test Go file has no statement to count, and
# coverage-gate.sh rejects such a profile: its tests run in step 6.
for f in tonly/a_test.go:vr:./tonly:tonly backends/b/tonly/a_test.go:b:./tonly:backends/b/tonly; do
  r=$f tf=${f%%:*}
  r=${r#*:} tm=${r%%:*}
  r=${r#*:} tp=${r%%:*} td=${r#*:}
  topic "$tf"
  vrun
  what="verify-pr: a new test-only package ($tf) is tested and not held to the floor"
  check all 'rc_is 0' '! grep -q "coverprofile" "$D/calls"' "says \"coverage: $td skipped\"" \
    "called \"go $tm : test -race -count=1 -timeout=120s -cpu=1,2,8 $tp\"" "says \"tests: ran go test -race on: $td\""
done

topic build/ci/buildgates/gates_test.go
vrun
what="verify-pr: a change only in build/ci/buildgates runs that module's make targets"
check all 'rc_is 0' 'called "golangci-lint buildgates : run --new-from-rev=$vbase ./..."' \
  'called "make vr : --no-print-directory -s check-buildgates check-releasability check-changelog-assembly check-scripts"' \
  'says "tests: ran make check-buildgates check-releasability check-changelog-assembly check-scripts (build/ci/buildgates)"' \
  '! grep -q "test -race" "$D/calls"'

suites='check-(project-scripts|in-toolchain-image|scripts|changelog-assembly|ci-python-suites|it-runner|fuzz-runner)'
lib_suites='check-changelog-assembly check-ci-python-suites check-in-toolchain-image check-it-runner check-project-scripts check-scripts'
all_suites='check-changelog-assembly check-ci-python-suites check-fuzz-runner check-in-toolchain-image check-it-runner check-project-scripts check-scripts'
# TestScripts reads every script under scripts/, so each of them runs
# check-scripts beside its own suite. A script another suite's script runs
# (release-verify.sh runs release-check-tag.sh, which runs release-notes.sh
# and approved-breaks.sh;
# verify-pr.sh and the integration runner run coverage-gate.sh) runs that
# suite too.
for c in 'scripts/verify-pr.sh:check-project-scripts check-scripts' \
  'scripts/project-scripts_test.sh:check-project-scripts check-scripts' \
  'scripts/platform-build.sh:check-project-scripts check-scripts' \
  'scripts/release-check-tag.sh:check-project-scripts check-scripts' \
  'scripts/release-notes.sh:check-project-scripts check-scripts' \
  'scripts/approved-breaks.sh:check-project-scripts check-scripts' \
  'scripts/in-toolchain-image.sh:check-in-toolchain-image check-scripts' \
  'scripts/in-toolchain-image_test.sh:check-in-toolchain-image check-scripts' \
  'scripts/other.sh:check-scripts' 'scripts/features.map:check-scripts' \
  'scripts/changelog-assemble.sh:check-changelog-assembly check-scripts' \
  'scripts/ci-mask-lan.sh:check-ci-python-suites check-scripts' \
  'scripts/spec-roadmap-check.py:check-ci-python-suites check-scripts' \
  'scripts/coverage-gate.sh:check-it-runner check-project-scripts check-scripts' \
  'build/docker/devcontainer/run-integration-tests.sh:check-it-runner' \
  'build/docker/devcontainer/run-integration-tests_test.sh:check-it-runner' \
  'build/fuzz/fuzz.sh:check-fuzz-runner' 'build/fuzz/fuzz_test.sh:check-fuzz-runner' \
  "Makefile:$all_suites"; do
  topic "${c%%:*}"
  vrun
  what="verify-pr: a diff touching ${c%%:*} runs make ${c#*:}"
  check all 'rc_is 0' 'called "make vr : --no-print-directory -s ${c#*:}"' \
    'says "tests: ran make ${c#*:} (the suites of the changed scripts)"' '[ "$(grep -cE "$suites" "$D/calls")" -eq 1 ]' \
    '! says "tests: skipped"' '! grep -q "test -race" "$D/calls"'
done

# The kit's scripts under scripts/amd-sev-snp/ source scripts/lib.sh, and
# backends/amdsev/integration/kittest drives them with go test.
kittest='go amdsev : test -race -count=1 -timeout=120s -cpu=1,2,8 ./integration/kittest'
topic scripts/lib.sh
vrun
what="verify-pr: a diff touching scripts/lib.sh runs make $lib_suites and the kit's go test"
check all 'rc_is 0' 'called "make vr : --no-print-directory -s $lib_suites"' 'called "$kittest"' \
  '[ "$(grep -cE "$suites" "$D/calls")" -eq 1 ]' 'says "tests: ran go test -race on: backends/amdsev/integration/kittest"'
topic scripts/amd-sev-snp/run.sh
vrun
what="verify-pr: a diff touching scripts/amd-sev-snp/ runs check-scripts and the kit's go test"
check all 'rc_is 0' 'called "make vr : --no-print-directory -s check-scripts"' 'called "$kittest"' \
  'says "tests: ran go test -race on: backends/amdsev/integration/kittest"'

# go test reads a package's testdata/ (the fuzz seed corpus included), so a
# change there tests the package above it; module files test every package
# of their module.
gotest_root='go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 ./.'
for c in "testdata/fuzz/FuzzOpenOnDeviceInto/seed:$gotest_root" "testdata/contract-v1/x.json:$gotest_root" \
  "old/testdata/fuzz/FuzzOld/seed:$gotest_old" \
  'backends/b/testdata/fuzz/FuzzB/seed:go b : test -race -count=1 -timeout=120s -cpu=1,2,8 .' \
  'backends/b/go.sum:go b : test -race -count=1 -timeout=120s -cpu=1,2,8 .'; do
  topic "${c%%:*}"
  vrun
  what="verify-pr: a diff touching only ${c%%:*} runs ${c#*:}"
  check all 'rc_is 0' 'called "${c#*:}"' '[ "$(grep -c "test -race" "$D/calls")" -eq 1 ]' \
    '! says "coverage: ran"'
done
topic notgo/testdata/x.json
vrun
what="verify-pr: testdata/ under a directory with no package tests nothing"
check all 'rc_is 0' '! grep -q "test -race" "$D/calls"'
topic go.mod go.sum
vrun
what="verify-pr: a diff touching the root go.mod tests every package of the root module, and no other"
check all 'rc_is 0' 'called "$gotest_root"' 'called "$gotest_old"' \
  'called "go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 ./par/child"' \
  'called "go vr : test -race -count=1 -timeout=120s -cpu=1,2,8 ./gone"' \
  '[ "$(grep -c "test -race" "$D/calls")" -eq 4 ]' 'says "tests: ran go test -race on: . gone old par/child"'

topic old/old.go
vrun
what="verify-pr: a diff touching only a Go package runs no script suite"
check all 'rc_is 0' '! grep -qE "$suites" "$D/calls"'

topic build/ci/buildgates/gates_test.go scripts/other.sh scripts/verify-pr.sh
vrun
what="verify-pr: check-scripts runs once when build/ci/buildgates and scripts/ both change"
check all 'rc_is 0' '[ "$(grep -c "check-scripts" "$D/calls")" -eq 1 ]' \
  'called "make vr : --no-print-directory -s check-project-scripts"'

topic build/ci/buildgates/gates_test.go scripts/changelog-assemble.sh scripts/coverage-gate.sh
vrun
what="verify-pr: check-changelog-assembly runs once when build/ci/buildgates and changelog-assemble.sh both change"
check all 'rc_is 0' '[ "$(grep -c "check-changelog-assembly" "$D/calls")" -eq 1 ]' \
  'called "make vr : --no-print-directory -s check-it-runner check-project-scripts"'

# The buildgates module's tests read files across the tree: the feature map
# reads scripts/features.map, docs/, go.mod, the root module's Go files and
# test/integration/; the markdown-link check every tracked .md; the Makefile,
# scripts and devcontainer checks their files; check-releasability every
# tracked file. Any change runs check-buildgates and check-releasability, once.
tree='check-buildgates check-releasability'
for f in scripts/features.map docs/SPEC.md ROADMAP.md changelog.d/sealing.md docs/sealing/user.md \
  AGENTS.md CLAUDE.md CHANGELOG.md README.md go.mod Makefile scripts/lib.sh test/integration/COVERAGE.md \
  build/docker/devcontainer/Dockerfile old/old.go; do
  topic "$f"
  vrun
  what="verify-pr: a diff touching $f runs make $tree"
  check all 'rc_is 0' 'called "make vr : --no-print-directory -s $tree"' \
    'says "tests: ran make $tree (every tracked file is a build/ci/buildgates input)"' \
    '[ "$(grep -c "check-buildgates" "$D/calls")" -eq 1 ]' '[ "$(grep -c "check-releasability" "$D/calls")" -eq 1 ]'
done
for f in build/ci/buildgates/gates_test.go .github/workflows/x.yml; do
  topic "$f"
  vrun
  what="verify-pr: a diff touching $f runs check-buildgates and check-releasability once"
  check all 'rc_is 0' '[ "$(grep -c "check-buildgates" "$D/calls")" -eq 1 ]' \
    '[ "$(grep -c "check-releasability" "$D/calls")" -eq 1 ]'
done

git -C "$V" checkout -q -B topic main
git -C "$V" rm -q old/keep.go gone/gone.go
git -C "$V" commit -q -m topic
vrun
what="verify-pr: deleting a Go file tests its package when the package survives, and not when it is gone"
check all 'rc_is 0' 'called "$gotest_old"' '! grep -q "test.*gone" "$D/calls"' 'says "tests: ran go test -race on: old"'

topic old/old.go
vrun VERIFY_BASE=nosuch
what="verify-pr: a VERIFY_BASE that names no commit falls back to origin/main, then to a full lint without tests"
check all 'rc_is 0' 'says "neither nosuch nor origin/main names a commit; linting everything"' \
  'called "golangci-lint vr : run ./..."' 'called "$wf_make"' 'says "coverage: skipped (no base"' \
  'says "changelog: skipped (no base)"' 'says "tests: skipped (no base"' '! grep -q "test -race" "$D/calls"'

git -C "$V" update-ref refs/remotes/origin/main main
vrun VERIFY_BASE=nosuch
what="verify-pr: origin/main is the base when VERIFY_BASE names no commit"
check all 'rc_is 0' 'called "$lint_diff"' 'says "the diff from origin/main"' 'called "$gotest_old"'

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
