#!/bin/sh
# release-version-check.sh [--merged <commit>] <vX.Y.Z[-pre]> [<X.Y.Z[-pre]>]: refuse a version not strictly greater, by SemVer precedence, than the current version (the second argument, else the VERSION file) and every v* tag (with --merged, only those merged into <commit>).
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

# SemVer 2.0.0's grammar: no leading zeros in numeric parts or numeric
# pre-release identifiers, non-empty dot-separated identifiers.
NUM='(0|[1-9][0-9]*)'
ID='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
SEMVER="$NUM\\.$NUM\\.$NUM(-$ID(\\.$ID)*)?(\\+[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?"

merged=
if [ "${1-}" = --merged ]; then
  [ $# -ge 2 ] || die "usage: $0 [--merged <commit>] <vX.Y.Z[-pre]> [<current VERSION>]"
  merged=$2
  shift 2
  git rev-parse --verify --quiet "$merged^{commit}" >/dev/null || die "--merged '$merged' does not name a commit"
fi
case $# in
  1 | 2) ;;
  *) die "usage: $0 [--merged <commit>] <vX.Y.Z[-pre]> [<current VERSION>]" ;;
esac
new=$1
matches "$new" "^v$SEMVER\$" || die "'$new' is not a v-prefixed SemVer 2.0.0 version"

if [ $# -eq 2 ]; then
  current=$2
else
  [ -f VERSION ] || die "VERSION not found (run from the repository root)"
  [ "$(wc -l < VERSION | tr -d ' ')" -le 1 ] || die "VERSION holds more than one line"
  current=$(cat VERSION)
fi
matches "$current" "^$SEMVER\$" || die "VERSION reads '$current', which is not an unprefixed SemVer version; refusing to order against it"

if [ -n "$merged" ]; then
  tags=$(git tag -l --merged "$merged" 'v*') || die "could not list the tags merged into $merged (git tag -l --merged)"
  scope="every v* tag merged into $merged"
else
  tags=$(git tag -l 'v*') || die "could not list tags (git tag -l 'v*')"
  scope="every existing v* tag"
fi
list="v$current VERSION"
for t in $tags; do
  matches "$t" "^v$SEMVER\$" || die "tag '$t' is not SemVer 2.0.0, so the new version cannot be ordered against it"
  list="$list$NL$t $t"
done

# Each line: "<version> <label>". Prints every entry the new version is not
# strictly greater than. The order is a step of its own, so that its failure
# stops the script.
order=$(printf '%s\n' "$list" | semver_order "$new")
offenders=$(printf '%s\n' "$order" | awk '$1 <= 0 { print $3 " (" $2 ")" }')

if [ -n "$offenders" ]; then
  echo "$prog: $new is not greater than:" >&2
  printf '%s\n' "$offenders" | sed 's/^/  /' >&2
  die "a release never lowers VERSION or goes below an existing tag (release-versioning §3); choose a higher version"
fi
echo "$prog: $new is greater than VERSION ($current) and $scope"
