#!/bin/sh
# cloud-config.sh: decide whether the SEV-SNP provider guest job runs.
#
# Usage: AMD_SEV_CLOUD_ACCOUNT=... AMD_SEV_CLOUD_COST_CEILING=... \
#          GITHUB_OUTPUT=<file> GITHUB_STEP_SUMMARY=<file> \
#          scripts/amd-sev-snp/cloud-config.sh
#
# The job amd-sev-snp-cloud-config of .github/workflows/amd-sev.yml runs it,
# and the job amd-sev-snp-cloud runs only on its verdict, the line it appends
# to $GITHUB_OUTPUT. A variable is set when it is not empty:
#   - neither set: run=false, with a notice and a line in the job summary that
#     the cloud acceptance did not run; exits 0
#   - both set: run=true; exits 0
#   - one set: an error naming the missing one and no verdict; exits 2, since a
#     half-configured job is a defect and not a skip
# It names the variables and never prints or writes a value.
set -eu
here=${0%/*}
# shellcheck source=../lib.sh
. "$here/../lib.sh"

[ "$#" -eq 0 ] || { echo "$prog: usage: $prog (no arguments)" >&2; exit 2; }
[ -n "${GITHUB_OUTPUT:-}" ] || die "GITHUB_OUTPUT is not set: it names the file the verdict goes to"
[ -n "${GITHUB_STEP_SUMMARY:-}" ] || die "GITHUB_STEP_SUMMARY is not set: it names the file the job summary goes to"

title="SEV-SNP provider guest"
missing=
[ -n "${AMD_SEV_CLOUD_ACCOUNT:-}" ] || missing=AMD_SEV_CLOUD_ACCOUNT
[ -n "${AMD_SEV_CLOUD_COST_CEILING:-}" ] || missing="${missing:+$missing and }AMD_SEV_CLOUD_COST_CEILING"

case $missing in
  '')
    echo "run=true" >>"${GITHUB_OUTPUT:?}"
    ;;
  *' and '*)
    text="the cloud acceptance is not configured and did not run: set the repository variables $missing"
    echo "::notice title=$title::$text"
    echo "$text" >>"${GITHUB_STEP_SUMMARY:?}"
    echo "run=false" >>"${GITHUB_OUTPUT:?}"
    ;;
  *)
    echo "::error title=$title::$missing is not set: the cloud acceptance needs both AMD_SEV_CLOUD_ACCOUNT and AMD_SEV_CLOUD_COST_CEILING, or neither"
    exit 2
    ;;
esac
