#!/bin/sh
# devcontainer.sh — build, run and name the devcontainer images.
#
# Usage: scripts/devcontainer.sh tag | it-tag | inputs | build | build-it | run [command] | builder-create <name> | builder-rm <name> | builder-reap [min-age-seconds]
#
#   tag     print the toolchain image's content-addressed reference,
#           go-enclave-toolchain:<12 hex> (`make toolchain-image`; lane-verify's
#           VERIFY_IMAGE). It is a hash of the files that build the toolchain
#           stage, so it names the image a checkout builds without Docker, and
#           an unchanged tag means an existing image can be reused.
#   it-tag  print the integration image's content-addressed reference,
#           go-enclave-ci-it:<12 hex> (`make -s it-image`, ci-standard.md §9).
#           It is a hash of the build arguments and the whole build context:
#           the commit's tree, the checkout's diff against it, and every
#           untracked file .gitignore does not exclude, so every job and run
#           of one tree with one APK_INDEX_SUM names one image, and a daemon
#           that holds it does not build it again.
#   inputs  print the toolchain tag's files, one per line.
#   build   build both shipped stages (`make docker-build`): the toolchain,
#           tagged <tag> and go-enclave-toolchain:latest, then the integration
#           image through compose, tagged $GO_ENCLAVE_IT_IMAGE (default
#           <it-tag>). A stage whose <tag> or integration tag the daemon holds
#           already is not built (the toolchain's :latest is still set), and a
#           build that fails while another job sets the same tag counts as built.
#   build-it
#           build the integration image alone (`make docker-build-it`), as
#           `build` builds it. Its stage starts FROM base, so the toolchain
#           image is neither built nor needed.
#   run     run a command in the toolchain image with the checkout mounted,
#           offline, as the invoking user, or as 10001 when that is root
#           (`make docker-run CMD='make lint'`);
#           the command is one string, run by bash -c. Without one, the
#           image's default command.
#   builder-create <name>
#           create a buildx builder with the docker-container driver, its
#           BuildKit container under the cgroup CI_CGROUP_PARENT (default
#           ci.slice, as scripts/in-toolchain-image.sh). CI selects it with
#           BUILDX_BUILDER on a self-hosted runner, so its image builds are
#           charged to the CI slice; `build` then loads each result.
#   builder-rm <name>
#           remove that builder; nothing to do when it does not exist.
#   builder-reap [min-age-seconds]
#           remove the builders go-enclave's CI left behind when a runner was
#           killed: each buildx_buildkit_go-enclave-ci-*0 container, its _state
#           volume and its buildx record, created at least min-age-seconds ago
#           (default 11100, as scripts/reap-stale-ci-stacks.sh: at least the
#           longest timeout of a job that reaps, plus five minutes). The
#           runner hosts are shared, and
#           a builder carries no label of ours, so the name prefix
#           go-enclave-ci- (every CI_BUILDER in ci.yml) is the scope: a younger
#           builder, or any container, volume or builder not so named (another
#           repository's ci-* builders included), is never touched. Bounded
#           as the stack reaper: every docker call runs under
#           REAP_CMD_TIMEOUT seconds (default 30), no new item starts once
#           REAP_BUDGET seconds (default 300) have passed, an object it
#           cannot inspect in time is kept, and a listing that fails or
#           does not answer is a warning: the reap exits 0 and the next
#           job's reap takes what is left.
#
# Runs from the repository root, wherever it is called from.
set -eu
# shellcheck source=lib.sh
. "${0%/*}/lib.sh"

cd "$here/.."

dockerfile=build/docker/devcontainer/Dockerfile
compose=build/docker/devcontainer/compose.yaml
project=go-enclave-devcontainer
repo=go-enclave-toolchain
# Every buildx builder go-enclave's CI creates is named with this prefix
# (CI_BUILDER in ci.yml); builder-reap removes no builder without it.
# build/ci/buildgates holds ci.yml's names and the reap to it.
ci_builder_prefix=go-enclave-ci-

# Every file a COPY in the Dockerfile's tools, base and toolchain stages reads, plus
# the Dockerfile and its context allowlist. build/ci/buildgates holds this list to
# the Dockerfile's COPY lines.
inputs() {
  printf '%s\n' \
    "$dockerfile" \
    "$dockerfile.dockerignore" \
    go.mod \
    go.sum \
    build/ci/buildgates/go.mod \
    build/ci/buildgates/go.sum \
    backends/amdsev/go.mod \
    backends/amdsev/go.sum \
    backends/inteltdx/go.mod \
    backends/inteltdx/go.sum \
    backends/armtrustzone/go.mod \
    backends/armtrustzone/go.sum \
    backends/tpm/go.mod \
    backends/tpm/go.sum \
    scripts/lib.sh \
    scripts/tool.sh \
    scripts/tool-pins.sh \
    scripts/install-tools.sh
}

# Names and contents both count: renaming an input is a different image.
image() {
  files=$(inputs)
  for f in $files; do [ -f "$f" ] || die "toolchain input $f is missing"; done
  # $files is one path per line, none with spaces.
  # shellcheck disable=SC2086
  sum=$(sha256sum $files | sha256sum | cut -c1-12)
  matches "$sum" '^[0-9a-f]{12}$' || die "could not hash the toolchain inputs"
  printf '%s:%s\n' "$repo" "$sum"
}

# The integration stage takes one build argument, APK_INDEX_SUM; its context is
# the checkout.
# Each step is checked: a hash over a failed listing would name an image that
# no tree built.
it_image() {
  command -v git >/dev/null 2>&1 || die "git is required for 'it-tag'"
  ctx=$(mktemp) || die "could not create a temporary file"
  untracked=$(mktemp) || { rm -f "$ctx"; die "could not create a temporary file"; }
  ok=1
  printf 'dockerfile %s\ntarget integration\nbuild-args APK_INDEX_SUM=%s\n' "$dockerfile" "${APK_INDEX_SUM:-}" >"$ctx" || ok=0
  [ "$ok" = 0 ] || git rev-parse 'HEAD^{tree}' >>"$ctx" || ok=0
  [ "$ok" = 0 ] || git diff --binary HEAD -- >>"$ctx" || ok=0
  [ "$ok" = 0 ] || git ls-files -z --others --exclude-standard >"$untracked" || ok=0
  if [ "$ok" = 1 ] && [ -s "$untracked" ]; then
    xargs -0 sha256sum -- <"$untracked" >>"$ctx" || ok=0
  fi
  [ "$ok" = 0 ] || sum=$(sha256sum <"$ctx" | cut -c1-12) || ok=0
  rm -f "$ctx" "$untracked"
  [ "$ok" = 1 ] || die "could not hash the integration image's build context"
  matches "$sum" '^[0-9a-f]{12}$' || die "could not hash the integration image's build context"
  printf 'go-enclave-ci-it:%s\n' "$sum"
}

docker_ok() {
  command -v docker >/dev/null 2>&1 || die "docker is required for '$1'"
}

# held <ref>: the daemon holds the tag. The tags image and it_image print are
# content addressed, so a held one is the image this tree builds; a caller that
# sets GO_ENCLAVE_IT_IMAGE to another name answers for that itself. Two jobs on one
# daemon race to the same content tag: the loser's BuildKit export fails with
# "already exists", and a tag held after a failed build counts as built.
held() {
  docker image inspect "$1" >/dev/null 2>&1
}

# build_it builds the integration image alone, tagged GO_ENCLAVE_IT_IMAGE when
# set and its content tag otherwise, unless the daemon already holds that tag.
# Its stage starts FROM base, not the toolchain image, so it needs no toolchain
# build. compose build loads its result into the image store with any builder;
# the check after it holds it to that. Sets it to the tag.
build_it() {
  if [ -n "${GO_ENCLAVE_IT_IMAGE:-}" ]; then it=$GO_ENCLAVE_IT_IMAGE; else it=$(it_image); fi
  if held "$it"; then
    echo "$it is already held"
  elif ! GO_ENCLAVE_IT_IMAGE=$it docker compose -f "$compose" -p "$project" build integration; then
    held "$it" || die "building $it failed"
    echo "$it was built by another job meanwhile"
  fi
  held "$it" || die "$it was built but is not in the daemon's image store"
}

[ $# -ge 1 ] || die "usage: $0 tag | it-tag | inputs | build | build-it | run [command] | builder-create <name> | builder-rm <name> | builder-reap [min-age-seconds]"
case $1 in
  tag)
    [ $# -eq 1 ] || die "usage: $0 tag"
    image
    ;;
  it-tag)
    [ $# -eq 1 ] || die "usage: $0 it-tag"
    it_image
    ;;
  inputs)
    [ $# -eq 1 ] || die "usage: $0 inputs"
    inputs
    ;;
  build)
    [ $# -eq 1 ] || die "usage: $0 build"
    docker_ok build
    ref=$(image)
    # The backend modules' download fetches the public root module through
    # GO_BUILD_PROXY, unset on CI's GitHub-hosted runners (#293); no forge
    # credential reaches the build. It goes in as the BuildKit secret goproxy,
    # never a build argument, which the image history would keep. Unset, the
    # Dockerfile's public default applies.
    set -- -f "$dockerfile" --target toolchain -t "$ref" -t "$repo:latest"
    if [ -n "${GO_BUILD_PROXY:-}" ]; then
      set -- "$@" --secret id=goproxy,env=GO_BUILD_PROXY
    fi
    # A selected buildx builder (BUILDX_BUILDER: CI's docker-container builder
    # on a self-hosted runner, `builder-create`) keeps its result in its own
    # store unless the build loads it into the daemon's.
    if [ -n "${BUILDX_BUILDER:-}" ]; then set -- "$@" --load; fi
    if held "$ref"; then
      docker tag "$ref" "$repo:latest"
      echo "$ref is already held; tagged $repo:latest"
    elif ! DOCKER_BUILDKIT=1 docker build "$@" .; then
      held "$ref" || die "building $ref failed"
      docker tag "$ref" "$repo:latest"
      echo "$ref was built by another job meanwhile; tagged $repo:latest"
    fi
    held "$ref" || die "$ref was built but is not in the daemon's image store"
    build_it
    echo "built $ref ($repo:latest) and $it"
    ;;
  build-it)
    [ $# -eq 1 ] || die "usage: $0 build-it"
    docker_ok build-it
    build_it
    echo "built $it"
    ;;
  run)
    [ $# -le 2 ] || die "usage: $0 run [command]"
    docker_ok run
    ref=$(image)
    GO_ENCLAVE_TOOLCHAIN_TAG=${ref#*:}
    GO_ENCLAVE_UID=$(id -u)
    GO_ENCLAVE_GID=$(id -g)
    # Root on the host is still not root in the container (compose.yaml).
    if [ "$GO_ENCLAVE_UID" = 0 ]; then GO_ENCLAVE_UID=10001 GO_ENCLAVE_GID=10001; fi
    export GO_ENCLAVE_TOOLCHAIN_TAG GO_ENCLAVE_UID GO_ENCLAVE_GID
    if [ -n "${2-}" ]; then
      docker compose -f "$compose" -p "$project" run --rm toolchain bash -c "$2"
    else
      docker compose -f "$compose" -p "$project" run --rm toolchain
    fi
    ;;
  builder-create)
    [ $# -eq 2 ] || die "usage: $0 builder-create <name>"
    docker_ok builder-create
    matches "$2" '^[A-Za-z0-9][A-Za-z0-9_.-]*$' || die "the builder name must be letters, digits, '_', '.' and '-': $2"
    # The cgroup the builder's BuildKit container runs under, as
    # scripts/in-toolchain-image.sh names it: CI_CGROUP_PARENT, default
    # ci.slice; empty for none.
    cgroup_parent=${CI_CGROUP_PARENT-ci.slice}
    if [ -n "$cgroup_parent" ] && ! matches "$cgroup_parent" '^[A-Za-z0-9][A-Za-z0-9_.@:/-]*$'; then
      die "CI_CGROUP_PARENT must be a cgroup name such as ci.slice, or empty: $cgroup_parent"
    fi
    # The builder's BuildKit image, pinned by digest in scripts/tool-pins.sh,
    # never the moby/buildkit tag buildx defaults to.
    # shellcheck source=tool-pins.sh
    BUILDKIT_IMAGE=$(. ./scripts/tool-pins.sh && printf '%s' "${BUILDKIT_IMAGE-}")
    matches "$BUILDKIT_IMAGE" '^[a-z0-9./_-]+:[A-Za-z0-9._-]+@sha256:[0-9a-f]{64}$' ||
      die "BUILDKIT_IMAGE in scripts/tool-pins.sh must be <image>:<tag>@sha256:<64 hex>: '$BUILDKIT_IMAGE'"
    name=$2
    set -- --name "$name" --driver docker-container --driver-opt "image=$BUILDKIT_IMAGE"
    if [ -n "$cgroup_parent" ]; then set -- "$@" --driver-opt "cgroup-parent=$cgroup_parent"; fi
    docker buildx create "$@" --bootstrap >/dev/null || die "creating the buildx builder $name failed"
    echo "created the buildx builder $name (docker-container, BuildKit $BUILDKIT_IMAGE, cgroup parent ${cgroup_parent:-none})"
    ;;
  builder-rm)
    [ $# -eq 2 ] || die "usage: $0 builder-rm <name>"
    docker_ok builder-rm
    if docker buildx inspect "$2" >/dev/null 2>&1; then
      docker buildx rm "$2" || die "removing the buildx builder $2 failed"
    else
      echo "no buildx builder $2; nothing to remove"
    fi
    ;;
  builder-reap)
    [ $# -le 2 ] || die "usage: $0 builder-reap [min-age-seconds]"
    docker_ok builder-reap
    # The age bound is scripts/reap-stale-ci-stacks.sh's, and at least the
    # longest timeout-minutes of any workflow job that runs builder-create or
    # builder-reap plus five minutes, so no live job's builder is ever old
    # enough. Two buildgates tests fail when it is not:
    # ci_builder_reap_test.go holds it to the stack reaper's bound, and
    # ci_builder_reap_bound_test.go to the longest job timeout. Only
    # go-enclave's own builders, named $ci_builder_prefix*, are candidates;
    # the hosts are shared.
    min_age=${2:-11100}
    matches "$min_age" '^[0-9]+$' || die "min-age-seconds must be a number: $min_age"
    cmd_timeout=${REAP_CMD_TIMEOUT:-30}
    matches "$cmd_timeout" '^[1-9][0-9]*$' || die "REAP_CMD_TIMEOUT must be a positive number: $cmd_timeout"
    budget=${REAP_BUDGET:-300}
    matches "$budget" '^[0-9]+$' || die "REAP_BUDGET must be a number: $budget"
    now=$(date +%s)
    reaped=0
    budget_spent=0
    listed=1
    # older <RFC 3339 time>: 0 when the time is at least min_age seconds ago.
    older() {
      _t=$(date -d "$1" +%s 2>/dev/null) || return 1
      [ $((now - _t)) -ge "$min_age" ]
    }
    # dk <args...>: docker under the per-call bound; a call that does not
    # answer in time fails like any other failed call.
    dk() { timeout -k 5 "$cmd_timeout" docker "$@"; }
    # in_budget: 0 while REAP_BUDGET lasts; else a warning, once, and 1.
    in_budget() {
      [ $(($(date +%s) - now)) -lt "$budget" ] && return 0
      if [ "$budget_spent" = 0 ]; then
        echo "::warning::builder-reap: the ${budget}s budget is spent; what is left goes on the next job's reap"
        budget_spent=1
      fi
      return 1
    }
    # A docker-container builder <name> runs as buildx_buildkit_<name>0 and
    # keeps its state in the volume buildx_buildkit_<name>0_state.
    if ! containers=$(dk ps -a --filter "name=buildx_buildkit_$ci_builder_prefix" --format '{{.Names}}'); then
      echo "::warning::builder-reap: listing the buildx builder containers failed or did not answer within ${cmd_timeout}s; every builder and state volume is kept"
      containers=
      listed=0
    fi
    for c in $containers; do
      case $c in "buildx_buildkit_$ci_builder_prefix"*0) ;; *) continue ;; esac
      in_budget || break
      if ! created=$(dk inspect -f '{{.Created}}' "$c" 2>/dev/null); then
        echo "warn  builder container $c kept (inspect failed or did not answer within ${cmd_timeout}s)"
        continue
      fi
      if ! older "$created"; then
        echo "keep  builder container $c (created within ${min_age}s)"
        continue
      fi
      name=${c#buildx_buildkit_}
      name=${name%0}
      echo "reap  builder $name"
      # The runner that made it may have left its buildx record here too.
      if dk buildx inspect "$name" >/dev/null 2>&1; then
        dk buildx rm "$name" >/dev/null 2>&1 || echo "warn  docker buildx rm $name failed"
      fi
      if dk inspect "$c" >/dev/null 2>&1; then
        dk rm -f "$c" >/dev/null || { echo "warn  container $c not removed"; continue; }
      fi
      if dk volume inspect "${c}_state" >/dev/null 2>&1; then
        dk volume rm "${c}_state" >/dev/null || echo "warn  volume ${c}_state not removed"
      fi
      reaped=$((reaped + 1))
    done
    # A state volume whose container is gone; none when the containers could
    # not be listed, since its container may be live.
    volumes=
    if [ "$listed" = 1 ] && in_budget && ! volumes=$(dk volume ls -q --filter "name=buildx_buildkit_$ci_builder_prefix"); then
      echo "::warning::builder-reap: listing the buildx builder state volumes failed or did not answer within ${cmd_timeout}s; every volume is kept"
      volumes=
    fi
    for v in $volumes; do
      case $v in "buildx_buildkit_$ci_builder_prefix"*0_state) ;; *) continue ;; esac
      in_budget || break
      created=$(dk volume inspect -f '{{.CreatedAt}}' "$v" 2>/dev/null) || continue
      older "$created" || continue
      if dk volume rm "$v" >/dev/null 2>&1; then
        echo "reap  builder state volume $v"
        reaped=$((reaped + 1))
      else
        echo "keep  builder state volume $v (in use)"
      fi
    done
    echo "reaped $reaped stale $ci_builder_prefix* buildx builder(s) or volume(s) older than ${min_age}s"
    ;;
  *)
    die "unknown command '$1' (tag, it-tag, inputs, build, build-it, run, builder-create, builder-rm, builder-reap)"
    ;;
esac
