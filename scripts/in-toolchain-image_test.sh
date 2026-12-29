#!/usr/bin/env bash
# Tests for in-toolchain-image.sh's CPU bound against stub docker and tar (usage: scripts/in-toolchain-image_test.sh, or make check-in-toolchain-image).
set -eu

# shellcheck source=lib.sh
. "${0%/*}/lib.sh"
pass=0
fail=0
ok() { pass=$((pass + 1)); printf 'ok   %s\n' "$1"; }
bad() { fail=$((fail + 1)); printf 'FAIL %s\n' "$1"; }

D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
mkdir -p "$D/bin" "$D/src" "$D/state"
echo x > "$D/src/file"

cat > "$D/bin/docker" <<'STUB'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$STUB_STATE/calls"
case $1 in
  info) printf '%s\n' "${STUB_NCPU:-}"; exit "${STUB_NCPU_RC:-0}" ;;
  create | start | rm) ;;
  cp) cat > /dev/null ;;
  *) exit 1 ;;
esac
STUB
printf '#!/bin/sh\nexit 0\n' > "$D/bin/tar"
printf '#!/bin/sh\necho 128\n' > "$D/bin/nproc"
chmod +x "$D/bin/docker" "$D/bin/tar" "$D/bin/nproc"

# run [env...]: the script on a stub stage, its status in $rc. The caller's own
# CPU settings are dropped, so a case that sets none tests the defaults.
run() {
  rm -f "$D/state/calls"
  rc=0
  (cd "$D/src" && env -u IN_IMAGE_CPUS -u IN_IMAGE_CPUS_MAX PATH="$D/bin:$PATH" STUB_STATE="$D/state" CI_CACHE=off \
    IN_IMAGE_MEMORY=8g CI_CGROUP_PARENT= CI_STACK_PREFIX=p- "$@" \
    "$here/in-toolchain-image.sh" img make test) > "$D/out" 2>&1 || rc=$?
}
called() { grep -q -- "$1" "$D/state/calls"; }

# cpus_are <case> <want> <env...>: the stage's three CPU values are all <want>.
cpus_are() {
  local what=$1 want=$2
  shift 2
  run "$@"
  if [ "$rc" = 0 ] && called '^info --format {{.NCPU}}$' &&
    called "^create .*--cpus $want " && called "^create .*--env GOMAXPROCS=$want " &&
    called "^create .*--env GOFLAGS=-p=$want "; then
    ok "CPU bound $want: $what"
  else
    bad "CPU bound $want: $what (rc=$rc)"
    cat "$D/out" "$D/state/calls" 2>/dev/null || true
  fi
}

cpus_are "host 128, daemon 80" 80 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=80
cpus_are "requested 4, daemon 80" 4 IN_IMAGE_CPUS=4 STUB_NCPU=80
cpus_are "daemon equal to the bound" 16 IN_IMAGE_CPUS=16 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=16
cpus_are "daemon output empty" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=
cpus_are "daemon output 0" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=0
cpus_are "daemon output malformed" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=abc
cpus_are "docker info fails with no output" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU= STUB_NCPU_RC=1
# An unreachable daemon: the CLI still renders the template (NCPU 0) and exits 1.
cpus_are "docker info fails printing 0" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=0 STUB_NCPU_RC=1
# A failed lookup that still prints a positive count must not cap: only a zero exit counts.
cpus_are "docker info fails printing 80" 128 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=200 STUB_NCPU=80 STUB_NCPU_RC=1

# IN_IMAGE_CPUS_MAX, 8 by default, caps the count whatever its source.
cpus_are "host 128, default cap" 8 IN_IMAGE_CPUS=128 STUB_NCPU=128
cpus_are "host 128, empty cap" 8 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX= STUB_NCPU=128
cpus_are "host 128, default cap, daemon unknown" 8 IN_IMAGE_CPUS=128 STUB_NCPU=
cpus_are "host 128, lower cap" 3 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=3 STUB_NCPU=128
cpus_are "host 128, higher cap" 32 IN_IMAGE_CPUS=128 IN_IMAGE_CPUS_MAX=32 STUB_NCPU=128
cpus_are "daemon 4 under the default cap" 4 IN_IMAGE_CPUS=128 STUB_NCPU=4
# The count comes from this machine's cgroup quota or the stub nproc; a cap of 1
# gives 1 for either.
cpus_are "no IN_IMAGE_CPUS, cap 1" 1 IN_IMAGE_CPUS_MAX=1 STUB_NCPU=128
cpus_are "empty IN_IMAGE_CPUS, cap 1" 1 IN_IMAGE_CPUS= IN_IMAGE_CPUS_MAX=1 STUB_NCPU=128

# refused <variable> <value> <env...>: a bad count is refused before the daemon is asked.
refused() {
  local var=$1 value=$2
  shift 2
  run "$@" "$var=$value" STUB_NCPU=80
  if [ "$rc" = 2 ] && grep -qxF "$var must be a positive integer from 1 to 999999: $value" "$D/out" &&
    [ ! -s "$D/state/calls" ]; then
    ok "$var=$value is refused with no docker call"
  else
    bad "$var=$value is refused with no docker call (rc=$rc)"
    cat "$D/out"
  fi
}
for value in 0 abc 08 1000000; do
  refused IN_IMAGE_CPUS "$value"
  refused IN_IMAGE_CPUS_MAX "$value" IN_IMAGE_CPUS=4
done

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
