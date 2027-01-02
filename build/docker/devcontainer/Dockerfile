# go-enclave devcontainer: one Dockerfile, the shipped stages built FROM base,
# so they share one pinned toolchain and module cache.
#
#   tools        build-only: the pinned tools, built or downloaded into /out
#   base         the Go toolchain by digest, the C compiler -race needs, a
#                non-root user and the verified module cache; GOPROXY=off
#   toolchain    base + every tool the Makefile calls. `make build`, `make test`,
#                `make security` and `make deps-check` run here, in CI too
#                (scripts/in-toolchain-image.sh). The checkout is MOUNTED or
#                COPIED in, never baked: every gate runs in it as any non-root
#                uid, offline except the scans and `make deps-check`, which
#                need a network. `make docker-run CMD='make lint'`;
#                `make toolchain-image` prints its content-addressed tag.
#   integration  base + the source, BAKED IN, and bash, git, tar and node: the
#                ONLY place the integration suite runs, so it never measures or
#                changes the host. `make docker-build`, `make docker-build-it`
#                and `make integration-test`, which builds it when its tag is
#                missing, build it through compose.yaml beside this file.
#
# Build with `make docker-build`. There is no modules stage: the one
# dependency resolves from the public proxy, so base downloads it with no forge
# credentials. GO_IMAGE keeps its default here, the pin
# build/ci/buildgates holds to go.mod, so a plain `docker build` of a stage
# builds the pinned toolchain.
#
# integration is deliberately NOT built FROM toolchain: its own image is
# scanned (`trivy image`), and the hardened runtime image ships
# no developer tool binaries for that scan to find. Only the tools stage's
# binaries leave it, and only into toolchain.
#
# WHAT IS IN BASE, AND WHY NOTHING ELSE IS
#
#   * The Go toolchain the module declares (go.mod: `go 1.27.5`), from the
#     official image PINNED BY DIGEST. The digest is the multi-arch index, so
#     amd64 and arm64 runners resolve the same release; a tag alone is an
#     unpinned toolchain, which can change what a release build compiles with.
#     Alpine, for a small image.
#     Raise: `docker buildx imagetools inspect golang:<ver>-alpine<branch>` and replace
#     the tag AND the digest together, in the same change that moves go.mod.
#   * gcc + musl-dev: `-race` is the suite's concurrency oracle (the shutdown
#     sweep's waits, the admission CAS) and the race runtime requires cgo on
#     linux. The library itself is pure Go. Pinned to the Alpine 3.25 branch's
#     major.minor with `~`, which takes that branch's security rebuilds and
#     never a new compiler; an exact `=x.y.z-rN` pin stops building the day
#     Alpine supersedes the revision, which turns a distro security fix into a
#     red gate.
#   * The user `dev` (10001), and /src owned by it: CI copies the checkout in
#     with `docker cp` (scripts/in-toolchain-image.sh), which keeps an existing
#     directory's owner, and runs as 10001. A bind mount hides it.
#   * The root module's dependencies, downloaded and VERIFIED against go.sum
#     at build time into /gomodcache, so a run needs no network (GOPROXY=off).
#     A mounted GOMODCACHE replaces it whole.
#   * A build cache at /gocache pre-warmed with the race-instrumented standard
#     library in three configurations: plain, and FIPS 140-3 with the pinned
#     module (GOFIPS140=v1.26.0) and with GOFIPS140=latest. A cold run compiles
#     only this module. The pinned module is unpacked into /gomodcache by the
#     same step: at run time only root can write there outside
#     /gomodcache/cache. /gocache is writable by every uid: the toolchain's user is
#     whoever runs it (`docker run --user <host uid>`). compose mounts a volume
#     over it; Docker seeds an empty named volume from the image, so a run
#     starts warm.
#
# FETCHING A MODULE at build time goes only through the goproxy secret
# (default the public proxy, with no `direct` entry, so no module is fetched
# straight from its origin), mounted in each step that downloads modules. The images'
# ENV is GOPROXY=off, so a gate or the suite that
# reaches for a module fails instead of fetching it, unless
# scripts/in-toolchain-image.sh runs the gate with IN_IMAGE_NETWORK=bridge,
# which sets a proxy.
#
# THE TOOLCHAIN adds, for the Makefile and scripts/:
#   * bash, make, git, curl, jq, node, python3, and the GNU userland (coreutils, grep,
#     sed, gawk, findutils, diffutils, tar, xz) the CI runners have, so a
#     script behaves here as it does there. The base digest fixes the Alpine
#     branch, and a branch moves a package only by security rebuilds, so these
#     follow the branch rather than a revision.
#   * Every tool scripts/tool-pins.sh pins, in /usr/local/bin, installed by
#     scripts/install-tools.sh through scripts/tool.sh: the same pins, hashes
#     and verification `make lint` uses, and no second copy of either.
#     tool.sh uses a verified copy on PATH, so a gate here builds and downloads
#     nothing. gosec builds in a throwaway module against XTOOLS_VERSION: the
#     x/tools its go.mod names cannot read the export data Go 1.27 writes.
#   * The dependencies of build/ci/buildgates and of the backend modules,
#     beside the root module's.
#   * HOME=/tmp: nothing a gate needs lives under a home directory.
#
# BOTH STAGES carry node, git, bash and tar. No CI job sets `container:` to
# either image: CI runs the gates through scripts/in-toolchain-image.sh and the
# suite through compose.yaml.
#
# THE INTEGRATION STAGE adds the source, BAKED IN rather than bind-mounted. On
# the CI runners `docker compose` reaches the HOST daemon through the job
# container's socket, so a bind-mount source is resolved on the host — where
# the checkout does not exist — and the daemon silently mounts an empty
# directory. The
# build context, by contrast, is sent by the client, so it is correct on a
# laptop and on a runner alike. Dockerfile.dockerignore is an ALLOWLIST of
# what any stage reads — never .git, a local.mk, a credentials file or the
# repository-local tool cache — and the stage COPYs by name only its own part
# of it, so the toolchain's inputs stay out.
#
# Both run as an unprivileged user with every capability dropped (compose.yaml
# holds the settings). Nothing here needs root at run time.
#
# There is deliberately no `# syntax=` directive: it would make every build
# pull a frontend image by a floating tag — an unpinned input, and a network
# dependency on an otherwise offline rebuild. BuildKit's built-in Dockerfile
# frontend supports everything used here, Dockerfile.dockerignore included.
#
# Every file a COPY in the tools, base or toolchain stage reads is an input of
# the toolchain's content tag (scripts/devcontainer.sh inputs); build/ci/buildgates
# fails when the two disagree.

ARG GO_IMAGE=golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa

# The module proxy is the BuildKit secret `goproxy` (docker build --secret
# id=goproxy,env=GO_BUILD_PROXY), never a build argument: Docker records a
# build argument a RUN reads in the image history, and a proxy on a private
# address must not ship in it. Each RUN that fetches mounts the secret and
# reads it into GOPROXY for that RUN alone; without the secret it fetches
# through the public proxy, with no `direct` fallback.

# ---------------------------------------------------------------------------
FROM ${GO_IMAGE} AS tools

# GOTOOLCHAIN=local: the Go tools are built by THIS toolchain, the one
# tool.sh then requires them to name. CGO_ENABLED=0: static binaries.
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0 \
    GOFLAGS=-mod=readonly

# Build-time only, and nothing of them ships: tool.sh downloads with curl and
# unpacks with tar/xz, and trusts what it fetched only through the SHA-256s
# pinned in scripts/tool-pins.sh.
RUN apk add --no-cache curl tar xz

WORKDIR /build
COPY scripts/lib.sh scripts/tool.sh scripts/tool-pins.sh scripts/install-tools.sh scripts/
RUN --mount=type=secret,id=goproxy set -eu; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    GOPROXY="$proxy" sh scripts/install-tools.sh /out

# ---------------------------------------------------------------------------
FROM ${GO_IMAGE} AS base

# The toolchain in this image is the toolchain, full stop: GOTOOLCHAIN=local
# makes a go.mod asking for a newer one FAIL rather than download it.
# CGO_ENABLED=1 is for -race only (see above). The caches sit at fixed paths
# outside any home, so a cache mounted there replaces the baked one whatever
# the user's HOME is.
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=1 \
    GOFLAGS=-mod=readonly \
    GOMODCACHE=/gomodcache \
    GOCACHE=/gocache \
    GOTMPDIR=/tmp

# `apk upgrade` first: the base is pinned by digest for a reproducible
# toolchain, but a digest also freezes its OS packages, and the image gate
# (`trivy image --ignore-unfixed`) correctly refuses a known-fixable
# HIGH/CRITICAL advisory in them — measured on an earlier base: libcrypto3/libssl3
# 3.5.7-r0, fixed in 3.5.8-r0. Applying the distribution's security updates at
# build time keeps the Go toolchain pinned while the OS layer carries every
# published fix; the scan then verifies the result rather than trusting it.
RUN set -eux; \
    apk upgrade --no-cache; \
    apk add --no-cache 'gcc~15.2' 'musl-dev~1.2.6'; \
    addgroup -S -g 10001 dev; \
    adduser -S -D -H -u 10001 -G dev -h /home/dev -s /sbin/nologin dev; \
    install -d -o root -g root -m 0755 /gomodcache; \
    install -d -m 0755 -o 10001 -g 10001 /src; \
    install -d -o root -g root -m 0777 /gocache

# Dependencies first: a source-only change reuses this layer. The module
# files are copied to a scratch directory and removed. The cache is read-only
# to everyone but root, as Go leaves it; the directories under
# /gomodcache/cache are the exception, so any uid can create Go's lock files.
WORKDIR /build
COPY go.mod go.sum ./
# The download retries: a transient proxy error must not fail the image.
RUN --mount=type=secret,id=goproxy set -eux; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" go mod download -x; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +

# Pre-warm the build cache: the race-instrumented standard library, in the
# three configurations the suites run under: plain and the Makefile's
# FIPS_MODULES. GOFIPS140 selects a different Go Cryptographic Module build,
# which is a different cache key; a pinned one is also unpacked from GOROOT
# into /gomodcache, which only root can do. Then open both to every uid, the
# module cache for reading only (see above).
RUN set -eux; \
    go build -race std; \
    GOFIPS140=v1.26.0 go build -race std; \
    GOFIPS140=latest go build -race std; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +; \
    chmod -R a+rwX /gocache

WORKDIR /src
RUN rm -rf /build

# From here on, and in both images, a module is fetched only by a step that
# sets GOPROXY itself.
ENV GOPROXY=off

# ---------------------------------------------------------------------------
FROM base AS toolchain

ENV HOME=/tmp

# safe.directory: a checkout copied or mounted in is owned by whoever ran it,
# and the releasability gates read its .git as any uid.
RUN apk add --no-cache \
        bash make git curl jq nodejs python3 \
        coreutils grep sed gawk findutils diffutils tar xz; \
    git config --system --add safe.directory '*'

COPY --from=tools /out/ /usr/local/bin/

WORKDIR /build
COPY build/ci/buildgates/go.mod build/ci/buildgates/go.sum ./
# The download retries: a transient proxy error must not fail the image.
# It downloads all, as the TPM backend does below: go mod tidy there loads the
# tests of golang.org/x/exp/apidiff, whose test dependencies (go-cmp, x/tools'
# packagestest) the bare download leaves out of the cache.
RUN --mount=type=secret,id=goproxy set -eux; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" go mod download -x all; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +

# The backend modules (Makefile BACKEND_MODULES), the same way: each requires
# a released root, which the root's own download above does not fetch. The
# root is a public module: it comes through the goproxy secret, which in CI on a
# GitHub-hosted runner is the default public proxy, so no forge
# credential reaches this build. The public checksum database cannot know the root, so
# GONOSUMDB skips it in each backend's RUN alone; go.sum still verifies every module.
WORKDIR /build/backends/armtrustzone
COPY backends/armtrustzone/go.mod backends/armtrustzone/go.sum ./
RUN --mount=type=secret,id=goproxy set -eu; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" GONOSUMDB=github.com/jeremyhahn/go-enclave go mod download; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    GONOSUMDB=github.com/jeremyhahn/go-enclave go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +
WORKDIR /build/backends/amdsev
COPY backends/amdsev/go.mod backends/amdsev/go.sum ./
RUN --mount=type=secret,id=goproxy set -eu; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" GONOSUMDB=github.com/jeremyhahn/go-enclave go mod download; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    GONOSUMDB=github.com/jeremyhahn/go-enclave go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +
WORKDIR /build/backends/inteltdx
COPY backends/inteltdx/go.mod backends/inteltdx/go.sum ./
RUN --mount=type=secret,id=goproxy set -eu; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" GONOSUMDB=github.com/jeremyhahn/go-enclave go mod download; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    GONOSUMDB=github.com/jeremyhahn/go-enclave go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +
# The TPM backend downloads all: go mod tidy there loads go-tpm's simulator
# test dependency, which the bare download leaves out of the cache.
WORKDIR /build/backends/tpm
COPY backends/tpm/go.mod backends/tpm/go.sum ./
RUN --mount=type=secret,id=goproxy set -eu; \
    proxy=https://proxy.golang.org; [ ! -s /run/secrets/goproxy ] || proxy=$(cat /run/secrets/goproxy); \
    n=0; until GOPROXY="$proxy" GONOSUMDB=github.com/jeremyhahn/go-enclave go mod download all; do n=$((n + 1)); [ "$n" -lt 3 ] || exit 1; sleep $((n * 10)); done; \
    GONOSUMDB=github.com/jeremyhahn/go-enclave go mod verify; \
    chmod -R a+rX /gomodcache; \
    find /gomodcache/cache -type d -exec chmod a+w {} +

WORKDIR /src
RUN rm -rf /build
USER dev:dev

CMD ["go", "version"]

# ---------------------------------------------------------------------------
FROM base AS integration

# The user `dev` with its own home; the source is baked in, its files owned by
# root. /src itself belongs to `dev`: compose.yaml's read-only root filesystem
# is what keeps the suite from rewriting what it tests.
ENV HOME=/home/dev
RUN install -d -o dev -g dev -m 0700 /home/dev
# No CI job runs in this image as its `container:` (see the header), and the
# suite's scripts are /bin/sh and use none of these packages. `apk upgrade` first, as in the
# base stage (see its comment): these packages pull in libcurl and friends.
# APK_INDEX_SUM (scripts/apk-index-sum.sh) is the Alpine
# package index checksum the image's tag hashes: a new sum misses the cache
# from here on, so a new Alpine release is upgraded into this stage. `base`
# and `toolchain` do not declare it.
ARG APK_INDEX_SUM
RUN set -eux; \
    apk upgrade --no-cache; \
    apk add --no-cache bash git tar nodejs
USER dev:dev
WORKDIR /src

# By name, not `COPY . .`: the context also carries the toolchain's inputs.
COPY --chown=root:root go.mod go.sum *.go ./
COPY --chown=root:root backendtest/ backendtest/
COPY --chown=root:root providertest/ providertest/
COPY --chown=root:root internal/ internal/
COPY --chown=root:root test/integration/ test/integration/
COPY --chown=root:root test/internal/ test/internal/
COPY --chown=root:root testdata/golden-blobs/ testdata/golden-blobs/
COPY --chown=root:root scripts/lib.sh scripts/coverage-gate.sh scripts/
COPY --chown=root:root build/docker/devcontainer/run-integration-tests.sh build/docker/devcontainer/

# Fail the BUILD, not the run, if the tree that arrived cannot be compiled for
# the suite — e.g. the allowlist stopped admitting a file the module needs.
# `go vet` with the tag also proves the integration files are selected by it.
RUN go vet -tags=integration ./test/integration/...
# The same for the `userns` service: the root package's test files must have
# arrived and compile under -tags=userns, or `go test` there runs nothing.
RUN go vet -tags=userns .

# A marker the suite checks, so `go test -tags=integration` run on a host
# fails saying where it must run instead of measuring the host.
ENV GO_ENCLAVE_IT_DEVCONTAINER=1

CMD ["go", "version"]
