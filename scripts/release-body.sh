#!/bin/sh
# release-body.sh <tag> <commit>: print the notes of the tag's GitHub release, the changelog entries that apply to it and then its commits; run from the repository root of the commit's checkout.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 2 ] || die "usage: $0 <tag> <commit>"
tag=$1
matches "$tag" "$RELEASE_TAG_RE" || die "'$tag' is not vX.Y.Z, vX.Y.Z-alpha or vX.Y.Z-rc.N"
sha=$(git rev-parse --verify --quiet "$2^{commit}") || die "'$2' is not a commit of this repository"
[ -f VERSION ] || die "VERSION not found (run from the repository root)"
prepared=v$(cat VERSION)

# waiting_entries prints the entries that wait for the next prepared release,
# grouped by subsection, or nothing. changelog-assemble.sh does the grouping
# on a copy, because it rewrites CHANGELOG.md and removes the fragments.
waiting_entries() {
  _found=$(unreleased_pending CHANGELOG.md) || return 1
  for _f in changelog.d/*.md; do
    [ ! -f "$_f" ] || _found=yes
  done
  [ -n "$_found" ] || return 0
  _date=$(git log -1 --format=%cs "$sha") || return 1
  cp CHANGELOG.md "$tmp/" || return 1
  [ ! -d changelog.d ] || cp -R changelog.d "$tmp/" || return 1
  (
    cd "$tmp" || exit 1
    sh "$here/changelog-assemble.sh" "$tag" "$_date" >/dev/null || exit 1
    sh "$here/release-notes.sh" "$tag"
  )
}

# Every part is complete before the first line is printed, so a failure never
# leaves a partial body.
if [ "$prepared" = "$tag" ]; then
  changes=$(sh "$here/release-notes.sh" "$tag") || die "no changelog section to publish for $tag (see above)"
else
  # An automatic alpha: the tree carries the last prepared VERSION.
  tmp=$(mktemp -d)
  trap 'rm -rf -- "${tmp:?}"' EXIT
  changes=$(waiting_entries) || die "cannot read the changelog entries that wait for a release (see above)"
  [ -z "$changes" ] || changes="Unreleased changes since $prepared:$NL$NL$changes"
fi

# A path relative to the repository does not resolve on a release page.
if [ -n "${GITHUB_SERVER_URL-}" ] && [ -n "${GITHUB_REPOSITORY-}" ]; then
  url=$(printf '%s\n' "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/blob/$tag" | sed 's/[&|\\]/\\&/g')
  changes=$(printf '%s\n' "$changes" | sed "s|](docs/|]($url/docs/|g")
fi

# describe fails when no earlier tag exists and on a root commit; both mean
# the first commit.
prev=$(git describe --tags --abbrev=0 --match 'v[0-9]*' "$sha^" 2>/dev/null) || prev=
commits=$(git log --no-merges --format='- %s (%h)' ${prev:+"$prev.."}"$sha")

[ -z "$changes" ] || printf '%s\n\n' "$changes"
printf 'Commits since %s:\n\n%s\n' "${prev:-the first commit}" "$commits"
