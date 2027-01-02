#!/bin/sh
# sbom.sh <outdir> <module-dir>...: write one CycloneDX 1.6 JSON SBOM per Go module, with licences and test-only dependencies (scope optional), as <outdir>/<slug>.cdx.json (slug root for ., else the directory with / as -). CYCLONEDX_GOMOD names the pinned cyclonedx-gomod.
# SBOM_ROOT_VERSION, when set, is the version the root module's SBOM records: vX.Y.Z or vX.Y.Z-<pre-release>. cyclonedx-gomod has no option for it and reads the tags of the repository around the module, so the root is then generated from a scratch copy that is its own repository with that one tag. The checkout gets no tag, and the other modules are generated in place.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

[ $# -ge 2 ] || die "usage: $0 <outdir> <module-dir>..."
gen=${CYCLONEDX_GOMOD:-cyclonedx-gomod}
command -v "$gen" >/dev/null 2>&1 || die "cyclonedx-gomod '$gen' not found: run it through 'make sbom'"
out=$1
shift

version=${SBOM_ROOT_VERSION:-}
scratch=
if [ -n "$version" ]; then
  matches "$version" '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$' ||
    die "SBOM_ROOT_VERSION '$version' is not vX.Y.Z or vX.Y.Z-<pre-release>"
  root=
  for dir in "$@"; do
    [ "$dir" != . ] || root=1
  done
  [ -n "$root" ] || die "SBOM_ROOT_VERSION '$version' is the root module's version, and . is not among the modules"
  command -v git >/dev/null 2>&1 || die "git not found: SBOM_ROOT_VERSION '$version' needs it"
  trap '[ -z "$scratch" ] || rm -rf -- "${scratch:?}"' EXIT
  trap 'exit 1' HUP INT TERM
  scratch=$(mktemp -d)
fi

# tagged_copy: copy the root module, without its .git, to $scratch/module and
# make that a repository of one commit tagged $version. The caller's git
# configuration, hooks, templates, identity and repository variables (those
# `git rev-parse --local-env-vars` lists) do not reach it.
tagged_copy() (
  # shellcheck disable=SC2046 # a list of variable names
  unset $(git rev-parse --local-env-vars)
  export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
  export GIT_AUTHOR_NAME=sbom GIT_AUTHOR_EMAIL=sbom@localhost GIT_AUTHOR_DATE='2000-01-01T00:00:00Z'
  export GIT_COMMITTER_NAME=sbom GIT_COMMITTER_EMAIL=sbom@localhost GIT_COMMITTER_DATE='2000-01-01T00:00:00Z'
  mkdir "$scratch/module" &&
    tar --exclude=./.git -cf "$scratch/module.tar" . &&
    tar -xf "$scratch/module.tar" -C "$scratch/module" &&
    cd "$scratch/module" &&
    git init -q --template= &&
    git -c core.hooksPath=/dev/null -c core.excludesFile=/dev/null add -A &&
    git -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -q -m "$version" &&
    git -c core.hooksPath=/dev/null -c tag.gpgSign=false tag "$version"
)

mkdir -p "$out"
out=$(CDPATH='' cd -- "$out" && pwd)

for dir in "$@"; do
  [ -f "$dir/go.mod" ] || die "'$dir' is not a Go module: no go.mod"
  case $dir in
    .) slug=root ;;
    *) slug=$(printf '%s' "$dir" | tr '/' '-') ;;
  esac
  log=$out/$slug.log
  src=$dir
  if [ "$dir" = . ] && [ -n "$version" ]; then
    tagged_copy || die "could not make the scratch copy tagged $version"
    src=$scratch/module
  fi
  if ! (cd "$src" && GOWORK=off "$gen" mod -licenses -assert-licenses -json -test \
    -type library -output-version 1.6 -output "$out/$slug.cdx.json" .) >"$log" 2>&1; then
    cat "$log" >&2
    die "cyclonedx-gomod failed for module '$dir'"
  fi
  rm -f "$log"
  echo "$prog: $dir -> $out/$slug.cdx.json"
done
