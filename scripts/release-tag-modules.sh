#!/bin/sh
# release-tag-modules.sh: after the root release, tag every backend module backends/<m>/VERSION on main's HEAD, whose go.mod requires the root at VERSION, pushing at most three tags at a time, each push atomic with the release lock; a rerun on the same commit pushes the tags dev lacks, and accepts one dev has only when it is annotated, names itself in its tag object and is signed by a key .github/allowed_signers registers at HEAD (make release-tag-modules VERSION=vX.Y.Z-alpha).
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

root=$(module_path go.mod)
[ -n "$root" ] || die "go.mod names no module; run from the repository root"
modules=
for d in backends/*/; do
  if [ -f "${d}go.mod" ]; then modules="$modules ${d%/}"; fi
done
[ -n "$modules" ] || die "no backends/<module>/go.mod on main; there is nothing to tag"

# Each module's go.mod requires the root at this release, on one require line
# or in a require block; a trailing comment is ignored.
for m in $modules; do
  required=$(module_requires "$root" "$m/go.mod")
  [ "$required" = "$version" ] || die "$m/go.mod requires $root at ${required:-no version}, not $version; merge the go.mod bump first"
done

tags=
refs=
for m in $modules; do
  tags="$tags $m/$version"
  refs="$refs refs/tags/$m/$version refs/tags/$m/$version^{}"
done
rc=0
# shellcheck disable=SC2086 # refs is a list of tag refs, none holding a space
found=$("$agent_git" "$repo_name" ls-remote --exit-code --tags dev $refs 2>/dev/null) || rc=$?
case $rc in
  0) ;;
  2) found= ;;
  *) die "could not query dev for the module tags (git ls-remote exit $rc) — refusing to tag on an unanswered check" ;;
esac

# remote_object REF: the object dev's REF names, or nothing. An annotated
# tag's REF^{} names what it peels to.
remote_object() {
  printf '%s\n' "$found" | awk -v r="$1" '$2 == r { print $1 }'
}

# check_signature TAG OBJECT: refuse TAG unless dev still has it as OBJECT, a
# tag object that names TAG in its header and is signed by a key HEAD's
# .github/allowed_signers registers. The fetch writes FETCH_HEAD and no local tag. git picks the verifier from the
# signature's own format, so the gpg programs are set to one that always fails:
# only an ssh signature is checked against the registry.
check_signature() {
  "$agent_git" "$repo_name" fetch --quiet --no-tags --refmap= dev "refs/tags/$1" || die "could not fetch tag $1 from dev; refusing to accept it unchecked"
  fetched=$(git rev-parse -q --verify FETCH_HEAD) || die "dev answered the fetch of tag $1 with no object"
  [ "$fetched" = "$2" ] || die "tag $1 on dev changed from $2 to $fetched since it was listed"
  git -c gpg.format=ssh -c gpg.ssh.allowedSignersFile="$signers" \
    -c gpg.program=false -c gpg.openpgp.program=false -c gpg.x509.program=false \
    verify-tag "$2" >/dev/null 2>&1 || die "tag $1 on dev has no valid signature by a key .github/allowed_signers registers"
  object=$(git cat-file tag "$2") || die "could not read the tag object $2 of tag $1"
  named=$(printf '%s\n' "$object" | awk '/^$/ { exit } /^tag / { print substr($0, 5) }')
  [ "$named" = "$1" ] || die "tag $1 on dev is a tag object that names ${named:-no tag}"
}

signers=$(mktemp) || die "could not create a temporary file"
trap 'rm -f -- "${signers:?}"' EXIT
git show HEAD:.github/allowed_signers > "${signers:?}" || die "main has no .github/allowed_signers to check the module tags against"

# A module tag that is on dev must be on this commit, annotated and signed by a
# registered key: an earlier run pushed it before a later push was refused. A
# local tag must be the same object as dev's; one dev lacks is refused.
on_dev=
missing=
elsewhere=
for t in $tags; do
  theirs=$(remote_object "refs/tags/$t")
  ours=$(git rev-parse -q --verify "refs/tags/$t") || ours=
  if [ -z "$theirs" ]; then
    [ -z "$ours" ] || die "tag $t already exists locally"
    missing="$missing $t"
    continue
  fi
  commit=$(remote_object "refs/tags/$t^{}")
  if [ "${commit:-$theirs}" != "$head_sha" ]; then
    elsewhere="$elsewhere${elsewhere:+, }$t"
  elif [ -n "$ours" ] && [ "$ours" != "$theirs" ]; then
    die "tag $t exists locally and is not dev's"
  elif [ -z "$commit" ]; then
    die "tag $t on dev is lightweight; a module tag is annotated and signed"
  else
    check_signature "$t" "$theirs"
  fi
  on_dev="$on_dev $t"
done
[ -z "$elsewhere" ] || die "a module tag already exists on dev: $elsewhere, on a commit other than $head_sha"
[ -n "$missing" ] || die "every module tag already exists on dev:$on_dev; there is nothing to tag"

# The release lock is one ref on dev, moved with the tags in a leased push.
lock_ref=refs/heads/release-lock
lock_line=$("$agent_git" "$repo_name" ls-remote dev "$lock_ref") || die "could not read dev's $lock_ref; refusing to lease on an unanswered read"
lock=$(printf '%s\n' "$lock_line" | awk -v r="$lock_ref" '$2 == r { print $1 }')
[ -z "$lock" ] || matches "$lock" '^([0-9a-f]{40}|[0-9a-f]{64})$' || die "dev's $lock_ref reads '$lock', not an object name; refusing to lease on it"

sh "$here/release-ci-gate.sh" main "$head_sha" >/dev/null

untag() {
  for t in "$@"; do git tag -d "$t" >/dev/null 2>&1 || true; done
}
made=
for t in $missing; do
  "$agent_git" "$repo_name" tag -s -m "$t" "$t" "$head_sha" || {
    # shellcheck disable=SC2086 # made is a list of tags, none holding a space
    untag $made
    die "could not create the signed tag $t; nothing was pushed"
  }
  made="$made $t"
done

# GitHub creates no event for tags when a push carries more than three, and
# release.yml would then run for none of them. The first push is leased on the
# lock value read above and leaves the lock on this commit; each later push is
# leased on this commit, so it is refused once the lock has moved.
wrote=
# shellcheck disable=SC2086 # missing is a list of tags, none holding a space
set -- $missing
while [ $# -gt 0 ]; do
  group=
  refs=
  n=0
  while [ $# -gt 0 ] && [ "$n" -lt 3 ]; do
    group="$group $1"
    refs="$refs refs/tags/$1"
    n=$((n + 1))
    shift
  done
  # shellcheck disable=SC2086 # refs and group are lists, no entry holding a space
  "$agent_git" "$repo_name" push --atomic --force-with-lease="$lock_ref:$lock" dev $refs "$head_sha:$lock_ref" || {
    untag $group "$@"
    [ -n "$wrote" ] || die "dev refused the module tags and the move of $lock_ref; nothing was written. If another release moved the lock since it was read, run make release-tag-modules again"
    die "dev refused a later push of the module tags. pushed:$on_dev; not pushed:$group${*:+ $*}; run make release-tag-modules again while main is at $head_sha to push the rest"
  }
  wrote=1
  on_dev="$on_dev$group"
  lock=$head_sha
done
echo "Tagged$missing on $head_sha (signed, annotated) and pushed them with dev's $lock_ref, at most three tags to an atomic push; run make consumer-check for each module at its tag"
