#!/bin/sh
# release-bump-modules.sh: after the root release, move every BACKEND_MODULES module's go.mod and go.sum to require the root at VERSION, in the working tree, for the pull request that precedes release-tag-modules (make release-bump-modules VERSION=vX.Y.Z-alpha). It commits, pushes and tags nothing.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -eq 0 ] || die "usage: VERSION=vX.Y.Z[-alpha|-rc.N] BACKEND_MODULES='backends/<m> ...' $0"
version=${VERSION-}
agent_git=${AGENT_GIT-}
repo_name=${REPO_NAME-}
modules=${BACKEND_MODULES-}

case $version in
  '') die "state the version explicitly: make release-bump-modules VERSION=vX.Y.Z-alpha, the root release the backend modules move to" ;;
  *[!0-9A-Za-z.-]*) die "VERSION holds characters no release version does; refusing it" ;;
esac
matches "$version" "$RELEASE_TAG_RE" || die "'$version' is not vX.Y.Z, vX.Y.Z-alpha or vX.Y.Z-rc.N"
[ -n "$agent_git" ] || die "AGENT_GIT is unset - point it at your commit-signing/release wrapper (maintainer tooling; not needed to build or test)"
[ -n "$repo_name" ] || die "REPO_NAME is empty — set it to the literal repo name in the Makefile, never \$(notdir \$(CURDIR))"
[ -n "$modules" ] || die "BACKEND_MODULES is empty; run it through make release-bump-modules"
command -v go >/dev/null 2>&1 || die "go is not on PATH"
root=$(module_path go.mod)
[ -n "$root" ] || die "go.mod names no module; run from the repository root"
for m in $modules; do
  matches "$m" '^backends/[a-z0-9]+$' || die "'$m' in BACKEND_MODULES is not backends/<m>"
  [ -f "$m/go.mod" ] || die "$m/go.mod does not exist"
done
git remote get-url dev >/dev/null 2>&1 || die "no 'dev' remote. The GitHub remote is named dev: git remote rename origin dev"
[ -z "$(git status --porcelain)" ] || die "working tree not clean"

# The root release comes first: its tag is on dev.
rc=0
"$agent_git" "$repo_name" ls-remote --exit-code --tags dev "refs/tags/$version" >/dev/null 2>&1 || rc=$?
case $rc in
  0) ;;
  2) die "the root tag $version is not on dev; tag the root first (make release-tag VERSION=$version)" ;;
  *) die "could not query dev for tag $version (git ls-remote exit $rc) — refusing to bump on an unanswered check" ;;
esac

GOWORK=off
# The caller's GOFLAGS (-mod=vendor, -modfile) must not shape the edit.
GOFLAGS=
export GOWORK GOFLAGS

# The release must resolve, through GOPROXY or the module cache, before any go.mod
# is touched.
# shellcheck disable=SC2086 # a list of directories, none holding a space
set -- $modules
first=$1
(cd "$first" && go mod download "$root@$version") >/dev/null ||
  die "the module proxy does not resolve $root@$version; nothing was changed"

for m in $modules; do
  (cd "$m" && go get "$root@$version" && go mod tidy) ||
    die "could not move $m to $root@$version; undo the partial edit with git checkout -- backends"
  required=$(module_requires "$root" "$m/go.mod")
  [ "$required" = "$version" ] || die "$m/go.mod requires $root at ${required:-no version} after the bump, not $version"
done

echo "Moved $* to require $root@$version (go.mod and go.sum, uncommitted)."
echo "Next: open a pull request with these changes; once it merges, run make release-tag-modules VERSION=$version on main."
