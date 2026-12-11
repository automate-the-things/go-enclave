#!/bin/sh
# git diff --name-only <range> | optee-selected.sh <pins-diff>: prints true when the change reaches the OP-TEE harness job, else false.
set -eu
# scripts/ci-image-cache.sh is selected: the job takes the toolchain image
# through it (pull, on Docker's classic image store).
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 1 ] || die "usage: $0 <pins-diff> < changed-paths"
[ -f "$1" ] || die "pins diff $1 is missing"

paths='^(backends/armtrustzone/|build/docker/devcontainer/|Makefile$|\.github/workflows/ci\.yml$|test/integration/enclave/main_optee_test\.go$|scripts/(optee-fixture|optee-selected|in-toolchain-image|ci-image-cache|devcontainer|lib|tool|install-tools)\.sh$)'
pins='^[-+](TRUSTED_FIRMWARE_[A-Z_]*|OPTEE_FIXTURE_IMAGE)='

if grep -qE "$paths" || grep -qE "$pins" "$1"; then
  echo true
else
  echo false
fi
