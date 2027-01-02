# shellcheck shell=sh disable=SC2034
# lib.sh: helpers the shell scripts in scripts/ share by sourcing it (here, prog, NL, die, require_scanned_image, matches, VERSION_RE, RELEASE_TAG_RE, semver_order, module_path, module_requires, version_anchor, unreleased_pending, golden_blobs_recorded).
LC_ALL=C
export LC_ALL

here=$(CDPATH='' cd -- "${0%/*}" && pwd)
prog=${0##*/}
prog=${prog%.sh}

NL='
'

die() { echo "$prog: $*" >&2; exit 1; }

# require_scanned_image: fail unless GO_ENCLAVE_IT_IMAGE, set by
# scripts/integration-image.sh, still has the ID that script recorded
# (GO_ENCLAVE_IT_IMAGE_ID). That script scans the image unless IT_SCAN=0, and
# a suite runs only on the image with the recorded ID.
require_scanned_image() {
  [ -n "${GO_ENCLAVE_IT_IMAGE-}" ] && [ -n "${GO_ENCLAVE_IT_IMAGE_ID-}" ] ||
    die "GO_ENCLAVE_IT_IMAGE and GO_ENCLAVE_IT_IMAGE_ID are required: the suite runs on the image scripts/integration-image.sh scanned"
  _got=$(docker image inspect --format '{{.Id}}' "$GO_ENCLAVE_IT_IMAGE" 2>/dev/null) ||
    die "the integration image $GO_ENCLAVE_IT_IMAGE does not exist"
  [ "$_got" = "$GO_ENCLAVE_IT_IMAGE_ID" ] ||
    die "the integration image $GO_ENCLAVE_IT_IMAGE is $_got, not the $GO_ENCLAVE_IT_IMAGE_ID that was scanned"
}

# `grep` alone is line-oriented, so a value with an embedded newline would pass
# on any one matching line.
matches() {
  case $1 in *"$NL"*) return 1 ;; esac
  printf '%s\n' "$1" | grep -Eq "$2"
}

VERSION_RE='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'

# The release tags this repository cuts (release-versioning §1/§1a): vX.Y.Z,
# vX.Y.Z-alpha or vX.Y.Z-rc.N, with no leading zeros, and N from 1. Anything
# else is a typo or an unsanctioned kind.
RELEASE_TAG_RE='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-alpha|-rc\.[1-9][0-9]*)?$'

# semver_order <version>: read lines that start with a version and print each
# behind 1, 0 or -1: <version> has higher, equal or lower SemVer 2.0.0
# precedence than the line's. The caller checks that every version is valid.
semver_order() {
  NEW=$1 awk '
function strip(v) { sub(/^v/, "", v); sub(/\+.*/, "", v); return v }
function isnum(s) { return s ~ /^[0-9]+$/ }
# Every comparison goes through cmpstr: split() yields strnums, which AWK
# compares as doubles ("1e10" vs "1e2", numerics past 2^53).
function cmpstr(a, b) {
  a = a ""; b = b ""
  return a < b ? -1 : (a > b ? 1 : 0)
}
# cmpnum compares two decimal strings without leading zeros, of any length.
function cmpnum(a, b) {
  if (length(a) != length(b)) return length(a) < length(b) ? -1 : 1
  return cmpstr(a, b)
}
function cmp(a, b,    pa, pb, ca, cb, na, nb, ia, ib, i, n, c) {
  a = strip(a); b = strip(b)
  pa = index(a, "-"); pb = index(b, "-")
  ca = pa ? substr(a, 1, pa - 1) : a
  cb = pb ? substr(b, 1, pb - 1) : b
  split(ca, na, "."); split(cb, nb, ".")
  for (i = 1; i <= 3; i++) if ((c = cmpnum(na[i], nb[i])) != 0) return c
  if (!pa && !pb) return 0
  if (!pa) return 1
  if (!pb) return -1
  n = split(substr(a, pa + 1), ia, "."); m = split(substr(b, pb + 1), ib, ".")
  for (i = 1; i <= n && i <= m; i++) {
    if (isnum(ia[i]) && isnum(ib[i])) { if ((c = cmpnum(ia[i], ib[i])) != 0) return c; continue }
    if (isnum(ia[i])) return -1
    if (isnum(ib[i])) return 1
    if ((c = cmpstr(ia[i], ib[i])) != 0) return c
  }
  return n < m ? -1 : (n > m ? 1 : 0)
}
{ print cmp(ENVIRON["NEW"], $1), $0 }
'
}

# module_path <go.mod>: the module path the go.mod declares, or nothing.
module_path() {
  awk '$1 == "module" { print $2; exit }' "$1" 2>/dev/null || true
}

# module_requires <module> <go.mod>: the version the go.mod requires <module>
# at, on one require line or in a require block, or nothing. A trailing
# comment is ignored.
module_requires() {
  awk -v mod="$1" '
    { sub(/\/\/.*/, "") }
    $1 == "require" && $2 == "(" { block = 1; next }
    block && $1 == ")" { block = 0; next }
    block && $1 == mod { print $2; exit }
    !block && $1 == "require" && $2 == mod { print $3; exit }
  ' "$2"
}

# The version heading, bracketed or not, so a version is never matched by a
# longer one that starts with it (v0.6.2 is not v0.6.20).
version_anchor() {
  printf '^## +\\[?%s\\]?( |$)\n' "$(printf '%s' "$1" | sed 's/[.]/\\./g')"
}

# golden_blobs_recorded <tag> <RECORD.md>: whether a table row has the tag in
# backquotes as its first cell. The tag is compared literally, at the start of
# the line, so the tag in another cell or in prose is no record.
golden_blobs_recorded() {
  awk -v row="| \`$1\` |" 'index($0, row) == 1 { found = 1; exit } END { exit !found }' "$2"
}

# A bare `### ` heading is not an entry (assembly drops empty subsections), but
# any other non-blank line under `## [Unreleased]` is, stray text included.
unreleased_pending() {
  awk '
    /^## +\[Unreleased\][ \t]*$/ { inside = 1; next }
    inside && /^## / { exit }
    inside && /^### / { next }
    inside && !/^[ \t]*$/ { print; exit }
  ' "$1"
}
