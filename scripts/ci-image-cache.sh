#!/usr/bin/env bash
# ci-image-cache.sh v10 caches CI's images in a container registry, so an image
# is built once for each change to its inputs and reused by other jobs.
#
# On github.com (GITHUB_SERVER_URL=https://github.com) the registry is ghcr.io.
# [toolchain|it] picks the toolchain image (default) or the integration image;
# its local tag is `make -s <family>-image`. The published name is
# ghcr.io/<owner>/<repo>/toolchain:<hash>-main, or .../ci-it:<hash>-main, in
# lower case. <hash> is `make -s <family>-hash` when a tracked Makefile or *.mk
# defines that target, else the local tag's tag. Failures exit non-zero.
#
#   resolve [toolchain|it]  prints the digest reference of <hash>-main, or exits
#                           1 on a miss; needs no Docker daemon
#   pull [toolchain|it]     leaves the image under its local tag and exits 0, or
#                           exits 1: on a miss the caller builds it. With
#                           IMAGE_TAR, loads that `save` file, checked against
#                           IMAGE_ID, and tries no registry. Else a pull request
#                           job keeps an image the daemon already holds under
#                           the tag, and any other case pulls BY DIGEST:
#                           IMAGE_REF, or the digest it looks up
#   save toolchain|it <f>   checks the daemon's image with ci-image-history.sh,
#                           writes it to <f> and prints its config digest
#   hash [toolchain|it]     prints <hash> alone; no registry lookup
#   publish [toolchain|it] [make args]
#                           on a push or dispatch on main only; does nothing when
#                           the tag exists. Builds the toolchain image, or takes
#                           the daemon's integration image without rebuilding,
#                           scans it with trivy and ci-image-history.sh, and only
#                           then pushes, retrying a refused push (CI_PUBLISH_TRIES,
#                           CI_PUBLISH_WAIT)
#
# An image's identity across jobs is its config digest: `docker image inspect`
# reports a different Id on the classic and containerd image stores. A shared
# daemon can hold any image under any tag, so a main or merge-queue job
# (CI_CACHE_CLASS, else from the event) takes main's image by digest rather
# than trust a held tag; a pull request job may use the held one. A saved file
# or a pushed image is public, hence the history check before either.
#
# On another forge the registry is GITHUB_SERVER_URL's host, the name is
# <host>/$CI_IMAGE_NAMESPACE/<toolchain tag>-main, and there are two commands:
#   pull                    exits 0 when the daemon holds the tag or the
#                           registry's image is pulled by tag, else 1
#   publish [make args]     on a push to main only, with RELEASE_REGISTRY_USER
#                           and RELEASE_REGISTRY_TOKEN: build, scan, check, push
# With no GITHUB_SERVER_URL the script does nothing and exits 0.
#
# A registry token reaches docker and curl on stdin only, never a command line,
# and docker logs in under a private DOCKER_CONFIG that is removed on exit.
set -euo pipefail

die() { echo "ci-image-cache: $*" >&2; exit 1; }

# v6: the github.com path, ghcr.io under the repository, for both image
# families. It exits; the forge path below never runs on github.com.
#
# family: toolchain (default) or it. The local tag is `make -s
# toolchain-image` or `make -s it-image`; the published name is
# ghcr.io/<owner>/<repo>/toolchain:<hash>-main or .../ci-it:<hash>-main.
# <hash> is the CONTENT hash alone: `make -s <family>-hash` when a tracked
# Makefile or *.mk defines that target, else the tag of the local name. A
# repository whose local tag carries more than the hash (trusted-firmware's
# trust-class suffix, `<hash>-pr`) defines <family>-hash, so every event
# class looks up the very tag main published, `<hash>-main`, and never
# `<hash>-pr-main`.
content_hash() {
  local fam=$1 local_tag=$2 h mk
  mapfile -t mk < <(git ls-files -- Makefile '*.mk' 2>/dev/null)
  if [ "${#mk[@]}" -gt 0 ] && grep -qE "^$fam-hash[[:space:]]*:([^=]|$)" "${mk[@]}"; then
    h=$(make -s "$fam-hash") || die "make -s $fam-hash failed"
  else
    h=${local_tag##*:}
  fi
  [[ $h =~ ^[A-Za-z0-9_.-]{1,100}$ ]] || die "the $fam content hash '$h' is not a tag"
  printf '%s' "$h"
}

# The digest of ghcr.io/$path:$tag, read-only, with the job token on stdin.
# Prints sha256:<64 hex> and returns 0, or prints nothing and returns 1.
ghcr_digest() {
  local path=$1 tag=$2 tok digest
  [ -n "${GHCR_TOKEN:-}" ] || return 1
  tok=$(printf 'user = "x-access-token:%s"\n' "$GHCR_TOKEN" \
    | curl -fsS --max-time 20 -K - "https://ghcr.io/token?scope=repository:$path:pull" 2>/dev/null \
    | sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p') || tok=''
  [ -n "$tok" ] || return 1
  digest=$(printf 'header = "Authorization: Bearer %s"\n' "$tok" \
    | curl -fsSI --max-time 20 -K - \
        -H 'Accept: application/vnd.oci.image.index.v1+json' \
        -H 'Accept: application/vnd.docker.distribution.manifest.list.v2+json' \
        -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
        -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' \
        "https://ghcr.io/v2/$path/manifests/$tag" 2>/dev/null \
    | tr -d '\r' | sed -n 's/^[Dd]ocker-[Cc]ontent-[Dd]igest:[[:space:]]*//p') || digest=''
  unset tok
  [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
  printf '%s' "$digest"
}

# v10: image_content <file> <local tag> [<store id>] prints the config digest
# (sha256:<hex>) of the one image <file>, a `docker save` archive, holds
# under <local tag>, after it checks the config blob against its own sha256.
# With <store id> (`docker image inspect -f '{{.Id}}'` of the tag), it also
# requires that id to be that image on either image store: the config digest
# (classic), or a manifest or index named in the file's index.json whose
# verified blobs lead to that config and whose every runnable manifest has
# it (containerd). Anything else exits 1 with the reason.
image_content() {
  python3 -I - "$@" <<'PY'
import hashlib, json, re, sys, tarfile

path, tag = sys.argv[1], sys.argv[2]
store_id = sys.argv[3] if len(sys.argv) > 3 else ""


def fail(msg):
    sys.exit("ci-image-cache: %s %s" % (path, msg))


try:
    tf = tarfile.open(path, "r:")
    members = {m.name.removeprefix("./"): m for m in tf.getmembers() if m.isfile()}
except (OSError, tarfile.TarError) as e:
    fail("is not a docker save archive (%s)" % e)


def read(name, digest_hex=None):
    m = members.get(name)
    if m is None or m.size > (16 << 20):
        fail("lacks %s" % name if m is None else "holds an oversized %s" % name)
    data = tf.extractfile(m).read()
    if digest_hex is not None and hashlib.sha256(data).hexdigest() != digest_hex:
        fail("holds %s whose sha256 is not its name" % name)
    return data


def blob(digest):
    m = re.fullmatch(r"sha256:([0-9a-f]{64})", digest or "")
    if not m:
        fail("names a blob that is not a sha256 digest: %r" % digest)
    return json.loads(read("blobs/sha256/" + m.group(1), m.group(1)))


try:
    entries = [e for e in json.loads(read("manifest.json")) if tag in (e.get("RepoTags") or [])]
except (ValueError, AttributeError) as e:
    fail("has an unreadable manifest.json (%s)" % e)
if len(entries) != 1:
    fail("holds %d images tagged %s, not one" % (len(entries), tag))
m = re.fullmatch(r"(?:blobs/sha256/([0-9a-f]{64}))|(?:([0-9a-f]{64})\.json)", entries[0].get("Config") or "")
if not m:
    fail("names no config blob for %s" % tag)
hexd = m.group(1) or m.group(2)
read(entries[0]["Config"], hexd)
config = "sha256:" + hexd


def runs(desc, depth=0):
    """True when desc's verified blobs lead to config and to no other runnable image."""
    if depth > 3:
        fail("nests indexes deeper than 3")
    doc = blob(desc.get("digest"))
    if isinstance(doc.get("config"), dict):
        return doc["config"].get("digest") == config
    kids = [k for k in doc.get("manifests") or []
            if (k.get("platform") or {}).get("os") != "unknown"
            and (k.get("annotations") or {}).get("vnd.docker.reference.type") != "attestation-manifest"]
    return bool(kids) and all(runs(k, depth + 1) for k in kids)


if store_id and store_id != config:
    try:
        tops = [d for d in json.loads(read("index.json")).get("manifests") or [] if d.get("digest") == store_id]
    except (ValueError, AttributeError) as e:
        fail("has an unreadable index.json (%s)" % e)
    if not tops or not all(runs(d) for d in tops):
        fail("does not hold %s as the image %s with config %s" % (store_id, tag, config))
print(config)
PY
}

ghcr() {
  # cfg is script-level: the EXIT trap reads it after this function unwinds
  # (v7; a local cfg ended every failure in `cfg: unbound variable`).
  local cmd=${1:-} fam=toolchain local_tag repo path hash tag ref digest want got loaded try
  [ $# -gt 0 ] && shift
  case ${1:-} in toolchain|it) fam=$1; shift ;; esac
  local_tag=$(make -s "$fam-image") || die "make -s $fam-image failed"
  case $local_tag in
    *:*) ;;
    *) die "make -s $fam-image printed '$local_tag', not <name>:<tag>" ;;
  esac
  repo=${GITHUB_REPOSITORY:-}
  [ -n "$repo" ] || die "GITHUB_REPOSITORY is not set"
  path="$(printf '%s' "$repo" | tr '[:upper:]' '[:lower:]')/$([ "$fam" = it ] && echo ci-it || echo toolchain)"
  hash=$(content_hash "$fam" "$local_tag") || exit 1
  # The ONE tag every event class reads, and only main writes.
  tag="$hash-main"
  ref="ghcr.io/$path:$tag"
  cfg=$(mktemp -d)
  trap 'rm -f "${cfg:-/nonexistent}/config.json"; rmdir "${cfg:-/nonexistent}" 2>/dev/null || true' EXIT
  case $cmd in
    hash)
      printf '%s\n' "$hash"
      exit 0
      ;;
    resolve)
      # v6: read-only. Prints ghcr.io/<path>@<digest> of main's tag for this
      # content hash and exits 0, or exits 1 on a miss (or no token, or an
      # unreachable registry). It needs no Docker daemon.
      if digest=$(ghcr_digest "$path" "$tag"); then
        printf 'ghcr.io/%s@%s\n' "$path" "$digest"
        exit 0
      fi
      echo "ci-image-cache: $ref is not in ghcr.io (or the lookup failed)" >&2
      exit 1
      ;;
    pull)
      # v6: the trust class (CI_CACHE_CLASS, else from the event): `main` for
      # a push or schedule, `mq` for merge_group, `pr` for the rest. On a
      # shared daemon a pull request job can leave any image under any tag,
      # so a `main` or `mq` job never relies on a tag the daemon already
      # holds: it pulls main's digest and tags that image, and when it cannot,
      # it untags the held image, unexamined, and the job builds its own.
      # A `pr` job may use the held one.
      class=${CI_CACHE_CLASS:-}
      if [ -z "$class" ]; then
        case ${GITHUB_EVENT_NAME:-} in
          push | schedule) class=main ;;
          merge_group) class=mq ;;
          *) class='pr' ;;
        esac
      fi
      case $class in pr | mq | main) ;; *) die "CI_CACHE_CLASS must be pr, mq or main: $class" ;; esac
      held=$(docker image inspect -f '{{.Id}}' "$local_tag" 2>/dev/null) || held=''
      distrust() {
        [ -n "$held" ] || return 0
        docker image rm "$local_tag" >/dev/null 2>&1 \
          || die "the daemon's $local_tag ($held) is not main's build and is in use; a $class job refuses it"
        echo "ci-image-cache: the daemon's $local_tag ($held) is not main's published build; a $class job does not use it"
        held=''
      }
      # v6: the run's one build, handed over as an artifact (IMAGE_TAR, the
      # file `save` wrote). It must load as $local_tag with the builder's
      # config digest (IMAGE_ID); anything else exits 1, with no registry
      # lookup in its place.
      if [ -n "${IMAGE_TAR:-}" ]; then
        [ -s "$IMAGE_TAR" ] || die "the handed-over $fam image $IMAGE_TAR is missing or empty"
        # v10: IMAGE_ID is the builder's config digest (`save`), the one
        # identity both image stores share; the file must hold that config
        # before it is loaded, and the loaded tag must be that image after.
        want=${IMAGE_ID:-}
        [[ $want =~ ^sha256:[0-9a-f]{64}$ ]] || die "IMAGE_ID '${want:-<no id>}' is not the builder's config digest"
        got=$(image_content "$IMAGE_TAR" "$local_tag") || exit 1
        [ "$got" = "$want" ] || die "$IMAGE_TAR holds $local_tag with config $got, not the builder's $want"
        docker load -q -i "$IMAGE_TAR" >/dev/null || die "docker load of $IMAGE_TAR failed"
        loaded=$(docker image inspect -f '{{.Id}}' "$local_tag" 2>/dev/null) || die "$IMAGE_TAR does not hold $local_tag"
        got=$(image_content "$IMAGE_TAR" "$local_tag" "$loaded") \
          || die "$local_tag loaded as $loaded, not the builder's $want"
        echo "ci-image-cache: loaded $local_tag ($loaded, config $got), built once in this run"
        exit 0
      fi
      if [ -n "$held" ] && [ "$class" = pr ]; then
        echo "ci-image-cache: the daemon holds $local_tag; no pull (a pr job)"
        exit 0
      fi
      if [ -z "${GHCR_TOKEN:-}" ]; then
        distrust
        echo "ci-image-cache: no GHCR_TOKEN (the job's GITHUB_TOKEN); the job builds $local_tag"
        exit 1
      fi
      # v6: IMAGE_REF is the digest reference the run resolved once
      # (`resolve`); without it the job looks the tag up itself.
      if [ -n "${IMAGE_REF:-}" ]; then
        case $IMAGE_REF in
          "ghcr.io/$path@sha256:"*) digest=${IMAGE_REF#*@} ;;
          *) die "IMAGE_REF '$IMAGE_REF' is not a ghcr.io/$path digest reference" ;;
        esac
        [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || die "IMAGE_REF carries no sha256 digest"
      elif ! digest=$(ghcr_digest "$path" "$tag"); then
        distrust
        echo "ci-image-cache: $ref is not in ghcr.io (or the lookup failed); the job builds $local_tag"
        exit 1
      fi
      printf '%s' "$GHCR_TOKEN" | DOCKER_CONFIG=$cfg docker login ghcr.io -u x-access-token --password-stdin >/dev/null 2>&1 \
        || { distrust; echo "ci-image-cache: the ghcr.io login failed; the job builds $local_tag"; exit 1; }
      if ! DOCKER_CONFIG=$cfg docker pull -q "ghcr.io/$path@$digest" >/dev/null 2>&1; then
        distrust
        echo "ci-image-cache: the pull of ghcr.io/$path@$digest failed; the job builds $local_tag"
        exit 1
      fi
      got=$(docker image inspect -f '{{.Id}}' "ghcr.io/$path@$digest" 2>/dev/null) || got=''
      if [ -n "$held" ] && [ "$held" != "$got" ]; then
        echo "ci-image-cache: the daemon's $local_tag ($held) is not main's build ($got); main's replaces it"
      fi
      docker tag "ghcr.io/$path@$digest" "$local_tag"
      docker image rm "ghcr.io/$path@$digest" >/dev/null 2>&1 || true   # untags only
      echo "ci-image-cache: pulled ghcr.io/$path@$digest ($tag) as $local_tag"
      exit 0
      ;;
    save)
      # v6: `save <family> <file>` writes the image the daemon holds as
      # $local_tag to <file> for the run's other jobs and prints its config
      # digest.
      [ -n "${1:-}" ] || die "usage: ci-image-cache.sh save toolchain|it <file>"
      got=$(docker image inspect -f '{{.Id}}' "$local_tag" 2>/dev/null) || die "the daemon holds no $local_tag to save"
      # v8: a hand-off is a workflow artifact, which anyone who can read a
      # public repository's runs can download: the image is checked first.
      scripts/ci-image-history.sh "$local_tag" \
        || die "$local_tag carries a private address, a runner-provided address or a credential in its history or config; refusing to save it"
      docker save -o "$1" "$local_tag" || die "docker save of $local_tag failed"
      # v10: the printed id is the saved image's config digest, which every
      # image store reports alike; the daemon's id must be that image.
      image_content "$1" "$local_tag" "$got" || die "the saved $1 is not the daemon's $local_tag ($got)"
      exit 0
      ;;
    publish)
      [ "${GITHUB_EVENT_NAME:-}" = push ] || [ "${GITHUB_EVENT_NAME:-}" = workflow_dispatch ] \
        || die "publish runs on a push to main or a dispatch on main only"
      [ "${GITHUB_REF:-}" = refs/heads/main ] || die "publish runs on main only"
      [ -n "${GHCR_TOKEN:-}" ] || die "GHCR_TOKEN is not set (the publishing job passes the workflow GITHUB_TOKEN)"
      printf '%s' "$GHCR_TOKEN" | DOCKER_CONFIG=$cfg docker login ghcr.io -u x-access-token --password-stdin >/dev/null
      if DOCKER_CONFIG=$cfg docker manifest inspect "$ref" >/dev/null 2>&1; then
        echo "ci-image-cache: ghcr.io holds $ref; nothing to publish"
        exit 0
      fi
      if [ "$fam" = toolchain ]; then
        make docker-build-toolchain "$@"
      else
        # v6: the integration image is published as the run built it (its
        # build upgrades Alpine packages, so a rebuild can differ); never
        # rebuilt here.
        docker image inspect "$local_tag" >/dev/null 2>&1 || die "the daemon holds no $local_tag to publish (load the run's build first)"
      fi
      local tar=$fam-image.tar
      docker save -o "$tar" "$local_tag"
      if ! scripts/in-toolchain-image.sh "$(make -s toolchain-image)" \
          trivy image --input "$tar" --ignore-unfixed --skip-dirs /opt/go/mod --severity CRITICAL,HIGH --exit-code 1; then
        rm -f "$tar"
        die "trivy image found a fixed CRITICAL or HIGH vulnerability in $local_tag; refusing the push"
      fi
      rm -f "$tar"
      scripts/ci-image-history.sh "$local_tag" \
        || die "$local_tag carries a private address in its history or config; refusing the push"
      docker tag "$local_tag" "$ref"
      # v7: ghcr.io at times denies the push that creates a new package and
      # takes the same push a minute later (go-quicraft, trusted-imx95 and
      # trusted-firmware on their first ci-it publish): a bounded retry,
      # then a failure that says what to check.
      try=1
      until DOCKER_CONFIG=$cfg docker push -q "$ref" >/dev/null; do
        [ "$try" -lt "${CI_PUBLISH_TRIES:-4}" ] \
          || die "ghcr.io refused the push of $ref $try times; if the package ghcr.io/$path exists, an organization owner adds this repository with the Write role under the package's Manage Actions access"
        echo "ci-image-cache: ghcr.io refused the push of $ref (attempt $try); retrying in ${CI_PUBLISH_WAIT:-30}s"
        sleep "${CI_PUBLISH_WAIT:-30}"
        try=$((try + 1))
      done
      digest=$(docker image inspect --format '{{index .RepoDigests 0}}' "$ref" 2>/dev/null || echo unknown)
      docker image rm "$ref" >/dev/null 2>&1 || true
      echo "ci-image-cache: published $local_tag as $digest"
      echo "::notice title=$fam-image::$digest"
      exit 0
      ;;
    *)
      die "usage: ci-image-cache.sh resolve|pull [toolchain|it] | save toolchain|it <file> | publish [toolchain|it] [make args]"
      ;;
  esac
}

case ${GITHUB_SERVER_URL:-} in
  '') echo "ci-image-cache: no forge on this host; nothing to do"; exit 0 ;;
  https://github.com) ghcr "$@" ;;
esac
host=${GITHUB_SERVER_URL#*://}
host=${host%%/*}
ns=${CI_IMAGE_NAMESPACE:-}
[ -n "$ns" ] || die "CI_IMAGE_NAMESPACE is not set (the repository Actions variable)"

local_tag=$(make -s toolchain-image) || die "make -s toolchain-image failed"
case $local_tag in
  *:*) ;;
  *) die "make -s toolchain-image printed '$local_tag', not <name>:<tag>" ;;
esac
remote="$host/$ns/$local_tag-main"

cfg=$(mktemp -d)
cleanup() { rm -f "$cfg/config.json"; rmdir "$cfg" 2>/dev/null || true; }
trap cleanup EXIT

case ${1:-} in
  pull)
    if docker image inspect "$local_tag" >/dev/null 2>&1; then
      echo "ci-image-cache: the daemon holds $local_tag; no pull"
      exit 0
    fi
    if ! DOCKER_CONFIG=$cfg docker pull -q "$remote" >/dev/null 2>&1; then
      echo "ci-image-cache: $remote is not in the registry (or the pull failed); the job builds it"
      exit 1
    fi
    digest=$(docker image inspect --format '{{index .RepoDigests 0}}' "$remote" 2>/dev/null || echo unknown)
    docker tag "$remote" "$local_tag"
    docker image rm "$remote" >/dev/null 2>&1 || true   # untags only; $local_tag keeps the image
    echo "ci-image-cache: pulled $digest as $local_tag"
    ;;
  publish)
    shift
    [ "${GITHUB_EVENT_NAME:-}" = push ] && [ "${GITHUB_REF:-}" = refs/heads/main ] \
      || die "publish runs on a push to main only"
    [ -n "${RELEASE_REGISTRY_USER:-}" ] || die "RELEASE_REGISTRY_USER is not set (the release runner's env file exports it)"
    [ -n "${RELEASE_REGISTRY_TOKEN:-}" ] || die "RELEASE_REGISTRY_TOKEN is not set (the release runner's env file exports it)"
    [ "${RELEASE_REGISTRY:-$host}" = "$host" ] || die "RELEASE_REGISTRY is not this forge's registry; refusing the push"
    if DOCKER_CONFIG=$cfg docker manifest inspect "$remote" >/dev/null 2>&1; then
      echo "ci-image-cache: the registry holds $remote; nothing to publish"
      exit 0
    fi
    make docker-build-toolchain "$@"
    tar=toolchain-image.tar
    trap 'cleanup; rm -f "$tar"' EXIT
    docker save -o "$tar" "$local_tag"
    scripts/in-toolchain-image.sh "$local_tag" \
      trivy image --input "$tar" --ignore-unfixed --skip-dirs /opt/go/mod --severity CRITICAL,HIGH --exit-code 1 \
      || die "trivy image found a fixed CRITICAL or HIGH vulnerability in $local_tag; refusing the push"
    rm -f "$tar"
    scripts/ci-image-history.sh "$local_tag" \
      || die "$local_tag carries a private address in its history or config; refusing the push"
    printf '%s' "$RELEASE_REGISTRY_TOKEN" | DOCKER_CONFIG=$cfg docker login "$host" -u "$RELEASE_REGISTRY_USER" --password-stdin >/dev/null
    docker tag "$local_tag" "$remote"
    DOCKER_CONFIG=$cfg docker push -q "$remote" >/dev/null
    digest=$(docker image inspect --format '{{index .RepoDigests 0}}' "$remote" 2>/dev/null || echo unknown)
    docker image rm "$remote" >/dev/null 2>&1 || true
    echo "ci-image-cache: published $local_tag as $digest"
    ;;
  *)
    die "usage: ci-image-cache.sh pull | publish [make args]"
    ;;
esac
