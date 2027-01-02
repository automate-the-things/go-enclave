#!/bin/sh
# cloud-run.sh: the SEV-SNP provider guest run behind
# make integration-test-amd-sev-cloud.
#
# Usage: scripts/amd-sev-snp/cloud-run.sh
#
# No cloud provider is supported yet, so it always fails and reads no variable:
# a job whose account and cost ceiling are configured must not pass on nothing.
set -eu
here=${0%/*}
# shellcheck source=../lib.sh
. "$here/../lib.sh"

[ "$#" -eq 0 ] || { echo "$prog: usage: $prog (no arguments)" >&2; exit 2; }

die "no cloud provider is supported yet: the SEV-SNP provider guest cannot be started"
