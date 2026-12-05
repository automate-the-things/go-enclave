#!/bin/sh
# release-tag-modules.sh: after the root release, tag every backend module backends/<m>/VERSION on main's HEAD, whose go.mod requires the root at VERSION, pushing the tags with the release lock atomically (make release-tag-modules VERSION=vX.Y.Z-alpha).
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 0 ] || die "usage: VERSION=vX.Y.Z[-alpha|-rc.N] $0"
version=${VERSION-}
agent_git=${AGENT_GIT-}
repo_name=${REPO_NAME-}

case $version in
  '') die "state the version explicitly: make release-tag-modules VERSION=vX.Y.Z-alpha, the root release the backend modules now require" ;;
  *[!0-9A-Za-z.-]*) die "VERSION holds characters no release version does; refusing it" ;;
esac
matches "$version" "$RELEASE_TAG_RE" || die "'$version' is not vX.Y.Z, vX.Y.Z-alpha or vX.Y.Z-rc.N"
[ -n "$agent_git" ] || die "AGENT_GIT is unset - point it at your commit-signing/release wrapper (maintainer tooling; not needed to build or test)"
[ -n "$repo_name" ] || die "REPO_NAME is empty — set it to the literal repo name in the Makefile, never \$(notdir \$(CURDIR))"
branch=$(git rev-parse --abbrev-ref HEAD)
[ "$branch" = main ] || die "nested module tags are cut from main; you are on $branch"
git remote get-url dev >/dev/null 2>&1 || die "no 'dev' remote. The GitHub remote is named dev: git remote rename origin dev"
[ -z "$(git status --porcelain)" ] || die "working tree not clean"
"$agent_git" "$repo_name" fetch --quiet dev main || die "could not fetch main from dev; refusing to tag on an unanswered check"
remote_main=$(git rev-parse -q --verify 'FETCH_HEAD^{commit}') || die "dev has no main to compare against"
head_sha=$(git rev-parse HEAD)
[ "$head_sha" = "$remote_main" ] || die "local main ($head_sha) is not dev/main ($remote_main); update it first (git pull --ff-only dev main)"

# The root release comes first: its tag is on dev.
rc=0
"$agent_git" "$repo_name" ls-remote --exit-code --tags dev "refs/tags/$version" >/dev/null 2>&1 || rc=$?
case $rc in
  0) ;;
  2) die "the root tag $version is not on dev; tag the root first (make release-tag VERSION=$version)" ;;
  *) die "could not query dev for tag $version (git ls-remote exit $rc) — refusing to tag on an unanswered check" ;;
esac

root=$(awk '$1 == "module" { print $2; exit }' go.mod 2>/dev/null) || root=
[ -n "$root" ] || die "go.mod names no module; run from the repository root"
modules=
for d in backends/*/; do
  if [ -f "${d}go.mod" ]; then modules="$modules ${d%/}"; fi
done
[ -n "$modules" ] || die "no backends/<module>/go.mod on main; there is nothing to tag"

# Each module's go.mod requires the root at this release, on one require line
# or in a require block; a trailing comment is ignored.
for m in $modules; do
  required=$(awk -v mod="$root" '
    { sub(/\/\/.*/, "") }
    $1 == "require" && $2 == "(" { block = 1; next }
    block && $1 == ")" { block = 0; next }
    block && $1 == mod { print $2; exit }
    !block && $1 == "require" && $2 == mod { print $3; exit }
  ' "$m/go.mod")
  [ "$required" = "$version" ] || die "$m/go.mod requires $root at ${required:-no version}, not $version; merge the go.mod bump first"
done

tags=
refs=
for m in $modules; do
  ! git rev-parse -q --verify "refs/tags/$m/$version" >/dev/null || die "tag $m/$version already exists locally"
  tags="$tags $m/$version"
  refs="$refs refs/tags/$m/$version"
done
rc=0
# shellcheck disable=SC2086 # refs is a list of tag refs, none holding a space
found=$("$agent_git" "$repo_name" ls-remote --exit-code --tags dev $refs 2>/dev/null) || rc=$?
case $rc in
  0) die "a module tag already exists on dev: $(printf '%s\n' "$found" | awk '{ sub("^refs/tags/", "", $2); printf "%s%s", sep, $2; sep = ", " }')" ;;
  2) ;;
  *) die "could not query dev for the module tags (git ls-remote exit $rc) — refusing to tag on an unanswered check" ;;
esac

# The release lock is one ref on dev, moved with the tags in a leased push.
lock_ref=refs/heads/release-lock
lock_line=$("$agent_git" "$repo_name" ls-remote dev "$lock_ref") || die "could not read dev's $lock_ref; refusing to lease on an unanswered read"
lock=$(printf '%s\n' "$lock_line" | awk -v r="$lock_ref" '$2 == r { print $1 }')
[ -z "$lock" ] || matches "$lock" '^([0-9a-f]{40}|[0-9a-f]{64})$' || die "dev's $lock_ref reads '$lock', not an object name; refusing to lease on it"

sh "$here/release-ci-gate.sh" main "$head_sha" >/dev/null

made=
untag() {
  for t in $made; do git tag -d "$t" >/dev/null 2>&1 || true; done
}
for t in $tags; do
  "$agent_git" "$repo_name" tag -s -m "$t" "$t" "$head_sha" || {
    untag
    die "could not create the signed tag $t; nothing was pushed"
  }
  made="$made $t"
done
# shellcheck disable=SC2086 # refs is a list of tag refs, none holding a space
"$agent_git" "$repo_name" push --atomic --force-with-lease="$lock_ref:$lock" dev $refs "$head_sha:$lock_ref" || {
  untag
  die "dev refused the module tags and the move of $lock_ref; nothing was written. If another release moved the lock since it was read, run make release-tag-modules again"
}
echo "Tagged$tags on $head_sha (signed, annotated) and pushed them with dev's $lock_ref, atomically; run make consumer-check for each module at its tag"
