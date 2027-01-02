#!/bin/sh
# release-check-tag.sh <tag>: refuse a release tag that disagrees with VERSION, CHANGELOG.md, changelog.d/, the Upgrading notes in docs/README.md or the list of approved breaks, reporting every failure.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 1 ] || { echo "usage: $0 <tag>" >&2; exit 2; }
tag=$1

bad=0
fail() { echo "$prog: $*" >&2; bad=1; }

if ! matches "$tag" "$RELEASE_TAG_RE"; then
  fail "tag '$tag' is not vX.Y.Z, vX.Y.Z-alpha or vX.Y.Z-rc.N (release-versioning §1, §1a)"
fi

if [ ! -f VERSION ]; then
  fail "VERSION not found (run from the repository root)"
else
  # Compared byte for byte, apart from the one trailing newline `echo` writes:
  # a stray space, a second line or a `v` prefix is a defect, not something to
  # normalise away.
  lines=$(wc -l < VERSION | tr -d ' ')
  version=$(cat VERSION)
  if [ "$lines" -gt 1 ]; then
    fail "VERSION holds $lines lines; it must hold the one unprefixed version"
  elif [ "v$version" != "$tag" ]; then
    fail "VERSION reads '$version' but the tag is '$tag'; the file must read '${tag#v}' (unprefixed, release-versioning §2)"
  fi
fi

if [ ! -f CHANGELOG.md ]; then
  fail "CHANGELOG.md not found"
else
  notes=$(sh "$here/release-notes.sh" "$tag" CHANGELOG.md) || fail "CHANGELOG.md has no usable section for $tag (see above)"

  pending=$(unreleased_pending CHANGELOG.md)
  [ -z "$pending" ] || fail "[Unreleased] still holds entries the $tag release leaves out: $pending"
fi

# The ### headings under `## Upgrading` in docs/README.md, one per line, with a
# leading newline so each can be matched whole from its start.
upgrading=
if [ -f docs/README.md ]; then
  upgrading=$(awk '/^## /{up = ($0 == "## Upgrading")} up && /^### /' docs/README.md)
fi
upgrading="
$upgrading"
case "$upgrading" in
  *"
### Unreleased"*) fail "docs/README.md still has an '### Unreleased' heading under '## Upgrading'; write its steps under '### Unreleased (from <previous version>)', the form release.sh stamps with the version in the release commit" ;;
esac
# A plain release folds its prereleases' sections into its own
# (changelog-assemble.sh), so a **BREAKING** entry an alpha or a candidate of
# the same version shipped keeps the steps release.sh stamped under that
# prerelease. A prerelease folds nothing and matches its own version only.
case "${notes-}" in
  *'**BREAKING**'*)
    steps=$(printf '%s\n' "$upgrading" | awk -v tag="$tag" '
      index($0, "### " tag " (from ") == 1 { ok = 1 }
      tag !~ /-/ && index($0, "### " tag "-") == 1 && substr($0, length(tag) + 6) ~ /^[0-9A-Za-z.-]+ \(from / { ok = 1 }
      END { print ok + 0 }')
    nor=
    case $tag in *-*) ;; *) nor=", nor a '### $tag-<prerelease> (from …)' heading of a prerelease it folds" ;; esac
    [ "$steps" = 1 ] || fail "the $tag section of CHANGELOG.md holds a **BREAKING** entry but docs/README.md has no '### $tag (from …)' heading under '## Upgrading'$nor" ;;
esac

if [ -d changelog.d ]; then
  for f in changelog.d/*.md; do
    [ -e "$f" ] && fail "fragment $f was never folded into the $tag section (the release targets assemble before tagging)"
  done
fi

sh "$here/approved-breaks.sh" --check "$tag" || fail "the approved breaks of $tag are not settled (see above)"

[ "$bad" -eq 0 ] || exit 1
echo "$prog: $tag agrees with VERSION and CHANGELOG.md"
