# Build and release

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2027-01-02
> Conflicts with this document are defects. For shipped behavior the Makefile, `scripts/` and `build/ci/` are canonical: fix this document to match them.

How a change is built and gated, and how a signed release is cut, verified and
published. This page is for maintainers. The everyday targets (test, coverage,
lint, cross-build, the devcontainer) are in
[CONTRIBUTING.md](../../CONTRIBUTING.md#make-targets); this page does not repeat
them. `make help` lists the documented targets and variables.

The project is developed and published on GitHub, its only forge. The
release tooling talks to GitHub through a git remote named `dev` and through
GitHub's REST API (`https://api.github.com`).

## Design

- **The Makefile is the contract.** The gates are `make` targets, whose logic
  lives in the Makefile, `scripts/` and `build/`. CI also calls helper scripts
  directly for the image cache, package selection, disk and cleanup ([below](#ci)). What
  passes locally passes in CI.
- **One toolchain.** Most builds and tests run in the devcontainer's
  `toolchain` image (`make docker-run CMD='make test'`), which carries Go and
  every tool pinned in `scripts/tool-pins.sh`. The build, the unit tests, lint
  and `make lint-gates` run in it offline; the vulnerability scans, trivy,
  `make check-public-surface` and `make deps-check` need the network, so they
  do not run under `make docker-run`.
- **Linux runs the tests.** The BSDs and Windows are build-only: `make
  cross-build` compiles, vets and links the test binaries of every package for
  every `CROSS_TARGETS` entry, and nothing runs there. It also builds and vets
  the root module for `ios/arm64`, whose test binaries need Apple's toolchain
  to link, and checks that js, wasip1 and plan9 fail to compile with the named
  error ([test status](../memory-enclave/engineering.md#test-status)).
- **A release cut by hand is a signed tag on `main`.** Its version is explicit,
  never derived. The release commit reaches `main` through a pull request, like
  any other change, and the tag follows the merge. The tag hands off to
  `release.yml`, which gates the tagged commit again before the tag is
  announced.
- **A pre-release published on a green push has a derived version and a tag
  that is not signed** ([publish on push](#publish-on-push)).

## Release flow

```text
make release-alpha|release-candidate|release VERSION=…
  └─ scripts/release.sh: refuse, assemble CHANGELOG.md, sign, push release/<version> only
       └─ pull request release/<version> → main (the ruleset requires CI Gate)
            └─ make release-tag VERSION=…
                 └─ scripts/release-tag.sh: read dev's release lock, refuse, signed annotated tag
                    on main's HEAD, push the tag and the lock's move atomically, leased on the lock
                      └─ release.yml on the tag (a concurrency group of its own, never cancelled)
                           verify       make release-verify; resolves the tag to its commit (build/ci/release-tag.sh);
                                        release-version-check.sh --merged: the v* tags its commit descends from
                           gate         needs verify: ci-lint, check-public-surface, ci-build, ci-security trivy,
                                        ci-test test-fips,
                                        make sbom-bundle at the tag's version → artifact sbom
                           integration  needs verify and gate: make ci-integration
                           consumer     needs verify: make consumer-check
                           publish      needs all four: sha256sum -c on the artifact sbom, then
                                        gh release create (pre-release for alpha, beta, rc)
CI green on a push to main
  └─ release-on-push.yml: next PATCH -alpha tag on the pushed commit, created through the API
       └─ gh workflow run release.yml --ref <tag>: the same jobs as above
make release-tag-modules VERSION=…
  └─ release.yml on each backends/<module>/v* tag (root jobs skip: verify runs on v* tags only)
       module-consumer  make consumer-check MODULE=backends/<module> TAG=v…
```

The four gate jobs are `verify`, `gate`, `integration` and `consumer`.
`consumer` needs only `verify`, so it runs beside `gate`; `integration` waits
for both `verify` and `gate`. `publish` needs all four.

Every job after `verify` checks out the commit Verify resolved, never the moving
tag. The tag is what a Go consumer resolves; once the four gate jobs pass,
`publish` creates the GitHub release for it with `gh release create --verify-tag`,
as a pre-release when the tag contains `alpha`, `beta` or `rc`. Its notes,
printed by `scripts/release-body.sh`, start with the changelog and end with the
commits since the previous `v*` tag. A release cut by hand, whose tag is the
one `VERSION` names, starts with its own `CHANGELOG.md` section. An automatic
alpha starts with every entry still waiting in `changelog.d/` or under
`[Unreleased]`, headed by the last prepared version, so each alpha repeats the
entries of the one before it until a prepared release takes them; with nothing
waiting it lists commits only. Links into `docs/` in the changelog part point
at the tag. A changelog the script cannot read fails `publish`.
go-enclave is a library and builds no binary or image, so the release has no
assets. `gate` hands the SBOMs
of the tagged commit to `publish` as the workflow artifact `sbom`
([below](#sbom-and-licences)); `publish` checks their sums before it creates the
release and attaches nothing. A release that already
exists is left as it is, so a re-run publishes nothing twice. A red run
creates no GitHub release: `publish` runs only when every gate job passed. The
tag exists before the run and stays after a red one, so `go get` can still
resolve it.

### Publish on push

A push to `main` whose `CI` run is green is tagged as the next `-alpha`, with no
hand step, unless step 1, 2 or 3 below stops it. The GitHub pre-release follows
when `release.yml` passes on that tag. `release-on-push.yml` runs on `workflow_run` of
`CI` (completed, branch `main`) and goes on only on github.com, when the run's
conclusion is `success` and its event is `push`. It checks out the run's
`head_sha` with full history and fails when that commit is not on `main`, then:

1. If a `v*` tag already names the commit, it stops: a hand release tagged it.
2. If the commit's `VERSION` names a release with no tag yet, it stops: the
   release pull request has merged and `make release-tag` is still due.
3. It reads every page of the job list of the `CI` run that started it, and in
   the Preflight job the conclusion of the step `Documentation-only push`.
   `ci.yml` runs that step only on a push whose whole diff is documentation
   ([CI](#ci)), so `success` prints a notice and stops, and `skipped` goes on.
   A push whose commit a merge queue run already proved is judged the same way:
   code is tagged, documentation is not. A job list that cannot be read or that
   lacks the job or the step, or any other conclusion, fails the run, and
   nothing is tagged. The diff is that of the whole push, so a push that brings
   a code commit and then a documentation commit counts as code.
4. Otherwise it takes the highest `v*` tag
   (`git -c versionsort.suffix=- tag --list 'v*' --sort=-v:refname`), drops
   any pre-release suffix, adds one to PATCH and appends `-alpha`:
   `v0.13.0-alpha` and `v0.13.0` both give `v0.13.1-alpha`. A publish on push
   is never lower than the last tag and never leaves alpha (no `-rc.N`, no
   plain `vX.Y.Z`). Go module versions carry no `+metadata`, so no
   build-metadata form is used.
5. It creates that tag on `head_sha` through the API. The tag is lightweight
   and not signed. A tag that already exists fails the run; it is never moved.
6. A tag written with the workflow token starts no workflow, so it dispatches
   `release.yml` on the tag (`gh workflow run release.yml --ref <tag>`).

Only the root module's `v*` tags are read and written; the backend modules'
`backends/<module>/v*` tags are still cut by `make release-tag-modules`. The
workflow has one concurrency group, `release-on-push`, and a running job is
never cancelled, so two pushes are tagged one after the other and never take
the same version. GitHub keeps one waiting run per group: a newer run replaces
it, and the replaced run's commit gets no tag of its own. When the newer run
stops at step 3, neither gets a tag until the next push that is tagged.

On a dispatch, Verify reads the tag from `GITHUB_REF` as on a push. A tag
`VERSION` names gets the full `make release-verify`; any other must be
`vX.Y.Z-alpha` on a commit on `main`, since a publish-on-push tag leaves
`VERSION` and `CHANGELOG.md` at the last cut release. The precedence check
runs on both. A dispatch on a ref that is no tag runs no job.

The tag run has no TPM swtpm or OP-TEE job; `ci.yml` runs those before the
merge.

Hand releases work as before. A release tag pushed by `make release-tag`
starts `release.yml` itself and is published by its `publish` job; when its
commit's `CI` run completes, step 1 or 2 stops `release-on-push.yml`, so the
commit gets no second tag. The next green push after it is tagged from the hand
tag: `v0.14.0-alpha` is followed by `v0.14.1-alpha`. A publish-on-push tag does
not move `dev`'s release lock; `release-tag.sh` still orders a hand release
against every `v*` tag, these included.

### Release order: the release lock

Releases are ordered by one ref on `dev`, `refs/heads/release-lock`, which
points at the commit that the last `make release-tag` or
`make release-tag-modules` tagged. `release-tag.sh` reads it
(`git ls-remote`) before its precedence check, then orders the version against
its merged commit's first parent's `VERSION` and every `v*` tag fetched from
`dev`. It pushes the tag and the move of the lock to the tagged commit in one
push, `--atomic` and `--force-with-lease=refs/heads/release-lock:<value read>`:

- When no other release was pushed since the read, `dev` writes both refs.
- When one was (another maintainer's `release-tag` landed while this one
  waited on the forge, say), the lock moved, so the lease fails and `dev`
  writes neither ref. `release-tag.sh` deletes the local tag and says nothing
  was written; run `make release-tag` again, and the precedence check then
  sees the other release.
- The first release finds no lock: the lease is on an absent ref, so the push
  creates it, and refuses if another first release created it meanwhile.
- A lock that does not read as an object name, or a read that fails, is
  refused before anything is tagged.

`release.yml`'s `concurrency` group is keyed by the tag ref
(`release-${{ github.ref }}`, `cancel-in-progress: false`). GitHub keeps one
pending run per group and drops an older pending run when a newer one queues,
so a group shared by every tag could lose a tag's run; one group per tag
loses none. The workflow does not order releases: the lease does.

Verify still checks precedence, as defense in depth, against the release
state the tag was cut from. It fetches every `v*` tag from GitHub, sets the
pushed tag aside and runs `scripts/release-version-check.sh --merged <tagged
commit>`, which orders the tag against its commit's first parent's `VERSION`
and only the `v*` tags merged into that commit (on it or its ancestors). A
later tag on a descendant commit is not in that state: when rc.1 and then
rc.2 are pushed in order and rc.2 lands before rc.1's run reaches Verify,
rc.1 still passes, and so does a rerun of it. A tag below a tag on an
ancestor of its commit fails Verify, and every other job of a `v*` tag's run
needs Verify.
The maintainer then checks the published commit by hand with
`make release-tree-check TAG=… REF=<published ref>`: its tree must be the tag's.

## Cutting a release

### Prerequisites

- A git remote named `dev` that points at the GitHub repository
  (`git remote rename origin dev`).
- `AGENT_GIT`, the path of the commit-signing wrapper, set in the environment
  or in `local.mk` (ignored by git and refused by the releasability gate if tracked). It has no
  default: a release fails closed without it. Only a release needs it, never
  a build or a test.
- `jq`, for the release targets and `make release-verify`: they read the
  [list of approved breaks](../public-surface-stability/engineering.md#approved-breaks).
- For `make release-tag` and `make release-tag-modules`: `curl` and `jq`, to
  read the forge's `CI Gate` check runs and pull requests, and `FORGE_API_URL` (the API root,
  `https://api.github.com` on GitHub), `FORGE_REPOSITORY` (`owner/repo`) and
  `FORGE_TOKEN` (a read token). Set the three in the environment
  or on the `make` command line: the Makefile does not export them, so a plain
  assignment in `local.mk` does not reach the scripts.

### Targets

| Target | Version form |
|---|---|
| `make release-alpha VERSION=vX.Y.Z-alpha` | pre-release |
| `make release-candidate VERSION=vX.Y.Z-rc.N` | pre-release |
| `make release VERSION=vX.Y.Z` | production |
| `make release-tag VERSION=…` | any of the three, after the release pull request merged |
| `make release-bump-modules VERSION=…` | after the root tag: moves each `backends/<module>/go.mod` and `go.sum` to require the root at it, in the working tree, for the bump pull request ([the first public release](#the-first-public-release)) |
| `make release-tag-modules VERSION=…` | after the root tag, once each `backends/<module>/go.mod` requires the root at it ([the first public release](#the-first-public-release)) |

A release is two steps, because `main`'s ruleset takes a commit only through a
pull request whose `CI Gate` check passed, and nobody pushes `main` directly:

1. `make release-alpha`, `make release-candidate` or `make release` prepares
   the release commit on the branch `release/<version>` and pushes that branch
   alone. Open a pull request from it into `main` and merge it once `CI Gate`
   is green.
2. `make release-tag VERSION=…` then tags the merge commit on `main` and
   pushes the tag with a move of `dev`'s release lock, atomically, which
   starts `release.yml`.

Each of the three preparing targets accepts only its own kind and refuses the
other two; all three run `scripts/release.sh`. `make release-tag` runs
`scripts/release-tag.sh`. An `-alpha` or `-rc.N` tag is published as a
pre-release by `release.yml`'s `publish` job. Between hand releases, a green
push to `main` that changes more than documentation is tagged as the next PATCH
`-alpha` and published once its release run passes ([publish on push](#publish-on-push)).

| Variable | Meaning |
|---|---|
| `VERSION` | The version to cut, with its `v` prefix |
| `AGENT_GIT` | The signing wrapper; every git command that talks to `dev` runs as `"$AGENT_GIT" "$REPO_NAME" …` |
| `REPO_NAME` | The literal repository name, which selects the signing identity (default `go-enclave`) |
| `FORGE_API_URL`, `FORGE_REPOSITORY`, `FORGE_TOKEN` | Where and how `make release-tag` and `make release-tag-modules` read the merged pull request and its `CI Gate` check runs |

### The `CI Gate` rule

The gate on a release is the **release pull request's `CI Gate`**, never
`main`'s. Under the `main` ruleset the pull request cannot merge without it,
and `release-tag.sh` requires it again before it tags. `main` itself can be
red for exactly the reason the release fixes (a backend module tested against
the previous released root goes green only once the release exists), so a
gate on `main`'s CI would keep it red for ever:

- `release.sh` (step 1) does not read `CI Gate`, and cuts the release branch
  while `main`'s CI Gate is red.
- `release-tag.sh` (step 2) reads `CI Gate` on the release pull request's
  head, found with `GET /repos/<owner>/<repo>/commits/<main sha>/pulls`, not
  on `main`'s HEAD, whose own run of the merge commit can still be red.

The read is GitHub's check runs, not the legacy combined commit status (which
reads `pending` for ever when CI reports only check runs):
`GET /repos/<owner>/<repo>/commits/<sha>/check-runs?check_name=CI%20Gate`.
The latest `CI Gate` run (the highest id) must be completed with conclusion
`success`; no run, a run in progress, any other conclusion, an HTTP error or
an unparsable answer refuses. `scripts/release-ci-gate.sh` makes the read.

### What `release.sh` refuses

It refuses, and leaves the tree as it was:

- a missing version, or one not of the target's kind;
- an unset `AGENT_GIT`, an empty `REPO_NAME`, or no `dev` remote;
- any branch but `main`, and a local `main` that is not `dev`'s `main` as just fetched;
- a tag, or a branch `release/<version>`, that exists locally or on `dev`; an unreachable `dev` refuses too;
- a version not strictly greater than `VERSION` and every `v*` tag in the local
  clone (`release-version-check.sh`); it does not fetch `dev`'s tags;
- a previous release (the version in `VERSION`) with no golden sealed blobs in
  `testdata/golden-blobs/` (`golden-blobs-check.sh`). A previous version that
  was never tagged on `dev` shipped nothing and is passed over; see
  [Golden sealed blobs](../public-surface-stability/engineering.md#golden-sealed-blobs);
- a dirty tree;
- a [list of approved breaks](../public-surface-stability/engineering.md#approved-breaks)
  that is missing or not valid, one whose `breaks` holds an entry for an
  earlier release, or one with an entry for the version that does not make a
  valid changelog entry (`approved-breaks.sh`);
- a changelog that `changelog-assemble.sh` cannot fold: for example, one with
  nothing to release (`[Unreleased]` is empty, no fragment is waiting and, for
  a plain release, no prerelease section of that version exists), one with no
  `## [Unreleased]` heading or with text outside a `###` subsection, or one
  that already has a section for the version while entries still wait.

It does not read `main`'s `CI Gate` (see [the rule](#the-ci-gate-rule)).

Then it moves the approved breaks of the version from `breaks` to `released`
and writes each into `CHANGELOG.md` (`approved-breaks.sh`), folds
`changelog.d/` into `CHANGELOG.md` (`changelog-assemble.sh`),
writes `VERSION` unprefixed, and stamps the upgrade steps: under `## Upgrading`
in `docs/README.md`, the heading `### Unreleased (from …)` becomes
`### <version> (from …)`, for every kind. With no such heading `docs/README.md`
is left alone, and a second stamp changes no byte. It then requires the result
to pass `release-check-tag.sh`, which refuses:

- a `VERSION` that does not read the version unprefixed on one line;
- a fragment left in `changelog.d/`;
- a `CHANGELOG.md` with no `## [vX.Y.Z…]` heading for the version (the brackets
  are optional), with more than one, or with an empty section under it;
- entries still under `## [Unreleased]` in `CHANGELOG.md`;
- an `### Unreleased` heading still under `## Upgrading` in `docs/README.md`;
- a **BREAKING** entry in the version's `CHANGELOG.md` section with no
  `### <version> (from …)` heading under `## Upgrading` for that version. A
  plain release folds its prereleases' sections into its own, so for it a
  `### <version>-<prerelease> (from …)` heading, stamped when an alpha or a
  candidate of the same version shipped the entry, also counts. A
  prerelease matches its own version only;
- a list of approved breaks that is missing or not valid, or whose `breaks`
  still holds an entry for the version or for an earlier release.

`release-tag.sh` runs `release-check-tag.sh` again before it tags. `release.sh`
commits and signs on a new branch `release/<version>`, pushes that branch and nothing else (never `main`, never a tag), returns the checkout to
`main`, and prints the branch to open the pull request from. Repeating a step
leaves the same bytes.

### What `release-tag.sh` refuses

Run on `main` after the release pull request merged. Before it tags, it
refuses:

- a missing version, or one that is not a release version;
- an unset `AGENT_GIT`, an empty `REPO_NAME`, or no `dev` remote;
- any branch but `main`, a dirty tree, and a local `main` that is not `dev`'s
  `main` as just fetched;
- a `main` HEAD that is not the merged release commit: `VERSION` there must be
  the version and its parent's must not be, and the tree must pass
  `release-check-tag.sh`;
- a first parent with no `VERSION`, or a version not strictly greater than the
  first parent's `VERSION` and every existing `v*` tag
  (`release-version-check.sh`), so an older release pull request merged after a
  newer release is not tagged.
  It fetches `dev`'s `v*` tags first and refuses when that fetch fails or a
  local tag differs from `dev`'s;
- a tag that exists locally or on `dev`;
- a HEAD the forge does not name as the merge commit of a merged pull request
  from `release/<version>` into `main`;
- a `CI Gate` check run on that pull request's head that is not `success`, a
  forge it cannot reach, or an unset `FORGE_API_URL`, `FORGE_REPOSITORY` or
  `FORGE_TOKEN` (`release-ci-gate.sh merged <sha> release/<version>`);
- a `dev` whose `refs/heads/release-lock` cannot be read or does not read as
  an object name.

Then it creates the tag and pushes it, with the move of `dev`'s release lock,
in one atomic push leased on the lock it read before the precedence check
([release order](#release-order-the-release-lock)). When `dev` refuses that
push, it deletes the local tag; nothing was written. `release.yml` gates the
tagged commit again, including that it is on `main` and greater than every
`v*` tag on GitHub that its commit descends from.

### Post-tag targets

| Target | Variables | What it does |
|---|---|---|
| `make release-verify` | `TAG`, optional `MAIN_REF` | The checked-out tree passes `release-check-tag.sh` for `TAG` ([what it refuses](#what-releasesh-refuses)); with `MAIN_REF`, `HEAD` is an ancestor of it. It does not look the tag up, so run it with the tag checked out |
| `make release-tree-check` | `TAG`, `REF` | Offline, in the local clone: the tree of the published commit `REF` is byte-identical to the tree of the release tag `TAG` (SPEC release criterion 8). Refuses, naming both trees, when they differ, when either does not resolve, or when `TAG` is not a release version. Writes nothing |
| `make consumer-check` | `TAG`, optional `MODULE` | In a fresh directory with a fresh module cache and `GOWORK=off`, `go get`s the module at the tag, asserts the build list selected that version, runs `go mod verify`, and builds and runs `scripts/testdata/consumer`, which also runs `providertest.TestProvider` against the software provider and `backendtest.TestBackend` against the default backend. With `MODULE=backends/<module>`, one of `BACKEND_MODULES`, it checks that backend module at `TAG` instead: every package builds, and the build list selects the root at the version its `go.mod` requires ([the first public release](#the-first-public-release)) |
| `make golden-blobs` | `TAG` | Copies the blob contract v1 vectors that the root release `TAG` shipped into `testdata/golden-blobs/<TAG>/` and records them (`scripts/golden-blobs.sh`); needs the module proxy or a module cache that holds `TAG` |

`consumer-check` clears `GOFLAGS` and sets no `GOPRIVATE`,
`GONOSUMDB` or `GOINSECURE`: resolution is whatever the runner configured.
Off github.com (a self-hosted forge's runners), `build/ci/forge-resolution.sh`
first asserts that the runner configured it; on github.com the step is
skipped.

### Verifying a signed release

```sh
git verify-tag vX.Y.Z-alpha
git verify-commit "vX.Y.Z-alpha^{commit}"
git checkout vX.Y.Z-alpha
make release-verify TAG=vX.Y.Z-alpha MAIN_REF=dev/main
make consumer-check TAG=vX.Y.Z-alpha
```

These commands are for a tag cut by hand. A
[publish-on-push](#publish-on-push) tag is not signed and `VERSION` does not
name it, so `git verify-tag` and `make release-verify` refuse it.

### The first public release

The first public release is an alpha, `vX.Y.Z-alpha`, cut from `main` with
`make release-alpha`. The first public release was `v0.13.0-alpha`. There is no release candidate, no staging week, no
`-rc.N` and no plain `vX.Y.Z` for it. The
[SPEC release criteria](../SPEC.md#release-criteria) say when a release is cut.

- The agent instruction files (`CLAUDE.md`, `AGENTS.md`, `.claude/`) ship in
  the tag. `make check-releasability` scans them like any tracked file, and
  no file is stripped at publish ([releasability](#releasability)).
- The published commit is the alpha tag's own commit on `main`; no separate
  publication commit is made.
- Every backend module, each directory under `backends/` that holds a
  `go.mod` (`backends/amdsev`, `backends/armtrustzone`, `backends/inteltdx`
  and `backends/tpm`), gets a path-prefixed tag
  `backends/<module>/vX.Y.Z-alpha`, on the `main` commit whose
  `backends/<module>/go.mod` requires the root at that alpha.
- Nothing is announced before the tag's `release.yml` run is green.

The steps, in order:

1. `make release-alpha VERSION=vX.Y.Z-alpha` prepares `release/vX.Y.Z-alpha`;
   its pull request merges into `main` once `CI Gate` is green, and
   `make release-tag VERSION=vX.Y.Z-alpha` tags the merge commit.
2. The tag's `release.yml` run is the gate. Its jobs `verify`, `gate`,
   `integration` and `consumer` run `make release-verify`, the full gate with
   FIPS and trivy, the integration suite and `make consumer-check`.
3. On the tag, the maintainer runs `make release-verify TAG=vX.Y.Z-alpha
   MAIN_REF=dev/main`, `make consumer-check TAG=vX.Y.Z-alpha` and
   `make release-tree-check TAG=vX.Y.Z-alpha REF=vX.Y.Z-alpha`: the published
   commit is the tag's commit, so the two trees are the same tree.
4. On a maintenance branch from `main`, `make release-bump-modules
   VERSION=vX.Y.Z-alpha` moves each `backends/<module>/go.mod` and `go.sum`
   to require the root at `vX.Y.Z-alpha` in the working tree
   ([below](#what-release-bump-modulessh-does)). The maintainer commits the
   change; its pull request merges into `main`.
5. On that merge commit, `make release-tag-modules VERSION=vX.Y.Z-alpha` tags
   every backend module and pushes the tags at most three at a time
   ([below](#what-release-tag-modulessh-refuses)).
6. Each nested tag starts its own `release.yml` run, whose only job,
   `module-consumer`, runs `make consumer-check MODULE=backends/<module>
   TAG=vX.Y.Z-alpha`; a failing check fails that module's release. `TAG` is
   the module's Go version, not the git tag name: the tag
   `backends/tpm/vX.Y.Z-alpha` is `MODULE=backends/tpm TAG=vX.Y.Z-alpha`, and
   the job refuses a tag of any other shape. The check resolves `github.com/jeremyhahn/go-enclave/backends/<module>` at `TAG`
   in a fresh consumer with a fresh module cache and `GOWORK=off`, asserts
   the build list holds that version from the cache with no replace, runs
   `go mod verify`, builds every package of the module, and asserts the
   build list selects the root at the version the module's `go.mod`
   requires. A `MODULE` that is not one of `BACKEND_MODULES` is refused.

### What `release-bump-modules.sh` does

Run from the repository root, before the bump's pull request. It refuses a
missing `VERSION` or one that is not a release version, an unset `AGENT_GIT`
or an empty `REPO_NAME`, an empty `BACKEND_MODULES`, an entry in it not of
the form `backends/<m>` or without a `go.mod`, no `go` on `PATH`, no `dev`
remote, a dirty tree, a root
tag `VERSION` that is not on `dev` or a `dev` it cannot query (the same check
as `release-tag-modules.sh`), and a `VERSION` the module proxy does not
resolve. Then, with `GOWORK=off` and `GOFLAGS` cleared, it runs
`go get <root>@VERSION` and `go mod tidy` in each module, and checks that each
`go.mod` passes the require check `release-tag-modules.sh` makes (both use
`module_requires` in `scripts/lib.sh`). It commits, pushes and tags nothing,
and prints the next step.

### What `release-tag-modules.sh` refuses

Run on `main` after the root tag's workflow passed and the go.mod bump merged.
Before it tags, it refuses:

- a missing version, or one that is not a release version;
- an unset `AGENT_GIT`, an empty `REPO_NAME`, or no `dev` remote;
- any branch but `main`, a dirty tree, and a local `main` that is not `dev`'s
  `main` as just fetched;
- a root tag `VERSION` that is not on `dev`, or a `dev` it cannot query;
- a `main` with no `backends/<module>/go.mod`, since it tags every module
  found there;
- a `backends/<module>/go.mod` that does not require the root module at
  `VERSION`;
- a `backends/<module>/VERSION` tag on `dev` that does not peel to the commit
  being tagged, or a set of them that is already complete;
- a `backends/<module>/VERSION` tag on `dev` at that commit that is not an
  annotated tag with a valid SSH signature by a key `.github/allowed_signers`
  registers at HEAD, whose tag object names another tag, or that it cannot
  fetch to check;
- a HEAD with no `.github/allowed_signers`;
- a `backends/<module>/VERSION` tag that exists locally, unless `dev` has the
  same tag object;
- a HEAD the forge does not name as the merge commit of a merged pull request
  into `main`, or a `CI Gate` check run on that pull request's head that is
  not `success` (`release-ci-gate.sh main <sha>`);
- a `dev` whose `refs/heads/release-lock` cannot be read or does not read as
  an object name.

Then it creates every tag `dev` lacks, signed and annotated, and pushes them in
groups of at most three: GitHub creates no event for tags when a push carries
more than three, so `release.yml` would start for none of them. Each push is
atomic and carries `dev`'s release lock at the tagged commit
([release order](#release-order-the-release-lock)). The first push is leased on
the lock the script read, each later one on the tagged commit.

When `dev` refuses the first push, the script deletes the local tags it made;
nothing was written. When `dev` refuses a later push, the earlier groups stay
on `dev`: the script fails, names the tags that are pushed and those that are
not, and deletes only the local tags that are not pushed. A rerun while `main`
is still at that commit accepts the tags already on `dev` that pass the checks
above and pushes only the missing ones.

## Gates

The repository's own checks are Go tests in `build/ci/buildgates`, a module of
its own. `check-buildgates`, `check-releasability`, `check-changelog-assembly`,
`check-scripts` and `check-public-surface` run `vet-buildgates` first and select tests by name; the
other `check-` targets run shell or python suites and do not depend on it.

| Target | Tests | What it protects |
|---|---|---|
| `make check-releasability` | `^TestReleasability` | No tracked file names private hosts, addresses or workstation paths ([below](#releasability)) |
| `make check-changelog-assembly` | `^TestChangelogAssemble` | `changelog-assemble.sh` folds fragments into the shape `release-check-tag.sh` accepts |
| `make check-scripts` | `^TestScripts` | The release, publish, tool-resolution, feature and devcontainer scripts and the Makefile entry points, driven on scratch inputs, refuse what they must; needs `jq` |
| `make check-buildgates` | every other test | Actions pinned to commit SHAs and images to digests; least-privilege workflow permissions; checkouts that write do not persist credentials; publish waits on every gate; the CI Gate's tiers match the jobs; every source file, integration test and docs folder belongs to one feature in `scripts/features.map`; the toolchain image's Go matches `go.mod`; shipped source cites no issue numbers; the root module requires only `golang.org/x/sys`, no module has a `replace` and no `go.work` is tracked; the integration image is scanned before any suite runs on it; every relative Markdown link resolves |
| `make check-public-surface` | `^TestPublicSurfaceAPIDiff$` | Every module's exported API against its previous release: a release that cannot be listed, fetched or loaded fails it, and so does an incompatible change once `SURFACE_FREEZE=1` ([engineering](../public-surface-stability/engineering.md#exported-api-diff)). It needs the module proxy, so `make lint-gates`, `ci-lint`, `ci-fast` and `ci` leave it out; CI runs it on a pull request in the Lint Gates job, and the release workflow in its `gate` job |
| `make check-project-scripts` | `scripts/project-scripts_test.sh` | `swtpm-fixture.sh`, `test-runtimesecret.sh`, `cross-build.sh`, `platform-build.sh`, `lint-integration.sh`, `release-verify.sh` and `verify-pr.sh` refuse bad input, make exactly their calls and report every failure; stub tools on PATH, offline |
| `make check-it-runner` | `build/docker/devcontainer/run-integration-tests_test.sh` | The integration runner refuses bad input with status 2 and fails a merged profile below the floor or missing a cover package; a stub `go`, offline |
| `make check-fuzz-runner` | `build/fuzz/fuzz_test.sh` | `make fuzz` finds every target in every module, honours `FUZZ`, `FUZZ_PKG` and `FUZZTIME`, and stops at the first failure naming its input; a stub `go`, offline |
| `make check-ci-python-suites` | every `testdata/*-tests.py` suite the target lists | The CI and code-review templates' carried suites, each under `python3 -I`, run against `ci.yml` and `code-review.yml`: the LAN mask, job output hand-off, runner selection, merge queue and its proof, the artifact download limit and retry, holds, CI Gate cancellation, the toolchain image, the concurrency group, the main proof, the template harness, the trigger and gate names, the SPEC and ROADMAP agreement check (`scripts/spec-roadmap-check.py` fails on any feature of `docs/SPEC.md` outside the `ROADMAP.md` section its status names, and this repository's two files agree), and the code-review workflow, with this repository's own list of files no model reviews (documentation, changelog and licence texts only); offline |
| `make lint-gates` | the rows above but `check-public-surface`, and also `check-in-toolchain-image` and `licence-check` | Runs `check-buildgates`, `check-releasability`, `check-changelog-assembly`, `check-scripts`, `check-in-toolchain-image`, `check-project-scripts`, `check-it-runner`, `check-fuzz-runner`, `check-ci-python-suites` and `licence-check`: the repository's own gates beside lint. CI runs it as the Lint Gates job; `make lint` does not list it. `make ci-lint` runs it, so the release gate does too |
| `make licence-check` | `scripts/licence-check.sh` on the `make sbom` output | Every dependency of every Go module carries a licence [licence-allowlist](../licence-allowlist) allows for its scope ([below](#sbom-and-licences)); `check-scripts` drives it on a scratch module |
| `make changelog-check` | `scripts/changelog-assemble.sh --check` | Each `changelog.d/` fragment is named for a feature of `docs/SPEC.md` and every queued entry keeps the entry form; it changes nothing. `make verify-pr` runs it |
| `make tidy-check` | — | `go.mod` and `go.sum` are tidy (`go mod tidy -diff`), in the root, in `build/ci/buildgates` and in every `BACKEND_MODULES` module |

### Aggregates

| Target | Runs |
|---|---|
| `make ci-lint` | `tidy-check lint lint-runtimesecret lint-integration lint-gates` |
| `make ci-build` | `build cross-build` |
| `make ci-security` | `gosec gosec-runtimesecret govulncheck govulncheck-runtimesecret modverify` |
| `make ci-test` | `coverage test-runtimesecret` |
| `make ci-integration` | Builds the integration image unless the daemon holds it, scans it, and runs every integration suite on it (needs Docker) |
| `make ci-fast` | `ci-lint ci-security trivy ci-test ci-build`, without Docker. It leaves out `make test-fips` |
| `make ci` | `ci-fast ci-integration` |

The `-runtimesecret` variants build with `GOEXPERIMENT=runtimesecret`
([key-schedule erasure](../sealing/engineering.md#key-schedule-heap-exposure)).
Which integration test covers which feature: [COVERAGE.md](../../test/integration/COVERAGE.md).

### SBOM and licences

`make sbom` writes one CycloneDX 1.6 JSON SBOM per Go module into
`dist/sbom/`, which git ignores: `root.cdx.json` for the root, and
`backends-amdsev.cdx.json`, `backends-armtrustzone.cdx.json`,
`backends-inteltdx.cdx.json`, `backends-tpm.cdx.json` and
`build-ci-buildgates.cdx.json` for the others (`scripts/sbom.sh`). The
generator is `cyclonedx-gomod`, pinned by `CYCLONEDX_GOMOD_VERSION` in
`scripts/tool-pins.sh` and resolved by `scripts/tool.sh` like the other
pinned tools, so the toolchain image carries it. It runs as
`cyclonedx-gomod mod -licenses -assert-licenses -json -test -type library
-output-version 1.6` in each module: every module the module needs, its
tests included, with the licence `licensecheck` detects in the module's
files, and test-only modules marked with component scope `optional`. It
reads the module cache, so it runs offline wherever the cache holds every
module's dependencies, as the toolchain image's does. The format is the
copied [CycloneDX 1.6 schema](../reference/README.md#cyclonedx). The module
`build/ci/buildgates` ships nothing, so its SBOM is attached to no release;
`make sbom` still writes it because `make licence-check` reads it, with the
scope `build-test`.

`cyclonedx-gomod` has no option for the module's own version: it reads the
tags of the git repository around the module, and records a pseudo-version of
the commit when none applies. `make sbom SBOM_ROOT_VERSION=vX.Y.Z` (or
`vX.Y.Z-<pre-release>`) sets the version the root SBOM records.
`scripts/sbom.sh` then copies the root module, without its `.git`, to a
temporary directory, makes the copy a repository of one commit with that one
tag, and runs the generator there; the generated file is not edited and the
checkout gets no tag. A value of any other form is refused before an SBOM is
written. The other five modules are generated in place and keep their
pseudo-version: a root tag is not their version. Without the variable, every
module is generated in place.

`make sbom-bundle` runs `make licence-check`, then `scripts/sbom-bundle.sh`,
which writes `SHA256SUMS` over the SBOMs into `dist/sbom/` and packs it and
them into `dist/sbom.tar`. Owner, mode and time in the tar are fixed, so the
same SBOMs give the same bytes. It refuses an empty directory and any file
that is not one CycloneDX 1.6 document named `*.cdx.json`, and then leaves no
tar. The `gate` job of `release.yml` runs it in the toolchain image with
`SBOM_ROOT_VERSION` set to the tag, and uploads the tar as the artifact
`sbom`; the `publish` job downloads it and runs `sha256sum -c SHA256SUMS`.

`make licence-check` runs `make sbom`, then checks every component's licence
in those SBOMs against [licence-allowlist](../licence-allowlist), whose header
gives its format: `licence <SPDX id>` lines (MIT, BSD-2-Clause, BSD-3-Clause,
Apache-2.0, ISC, MPL-2.0) and `exception` lines, each naming one module,
its licence, its scope, where it is linked and why, for a dependency outside
them. A dependency is build/test only when `build/ci/buildgates` requires it
or when its SBOM scope is `optional` or `excluded`; every other dependency ships, and a
`build-test` exception does not cover it. A module with no detected licence
is recorded as `NOASSERTION`, which needs an exception. Each SBOM must be
exactly one CycloneDX 1.6 JSON document, so an empty file fails. A licence
recorded as SPDX identifiers (`license.id`) passes when all are allowed, and
one recorded as an SPDX `expression` when its OR or AND of identifiers is; a
free-form licence name (`license.name`) is never read as an expression and
always needs an exception. Exceptions need the owner's approval, and both
CODEOWNERS files make the owner a reviewer of every change to the allowlist.
The check names each
dependency, version, licence and scope it refuses, and fails after listing
them all. It is in `lint-gates`, so CI's Lint Gates job runs it on every pull
request, and the release gate runs it on the tagged commit, both in the
toolchain image and offline.

The repository's three container images have no published SBOM, because they are
inputs of CI and no release ships them. The toolchain image holds the pinned Go
and tools the gates run with, the integration image holds the source the
integration suites test, and the OP-TEE fixture image holds the prebuilt stack
the arm-trustzone harness boots. `toolchain-image.yml`, `ci.yml` and
`ghcr-optee-fixture.yml` push them to the container registry for CI to pull.
`release.yml` builds the toolchain and integration images to run its gates in,
does not use the fixture image, and neither pushes an image nor attaches one to
the release.

### Fuzzing

`make test` only replays each fuzz target's seed corpus in `testdata/fuzz/`.
`make fuzz` mutates inputs: `build/fuzz/fuzz.sh` lists every package of the
root module and of each `BACKEND_MODULES` module, finds its `Fuzz` functions
with `go test -list '^Fuzz'`, and fuzzes each target in turn, from its module,
with `go test -run '^$' -fuzz '^Name$' -fuzztime "$FUZZTIME"`.

| Variable | Default | Meaning |
|---|---|---|
| `FUZZTIME` | `30s` | How long each target fuzzes: a Go duration or an iteration count (`1000x`) |
| `FUZZ` | all | Only the targets whose name matches this extended regexp (`make fuzz FUZZ=UnwrapKey`) |
| `FUZZ_PKG` | all | Only the packages whose import path matches this extended regexp |

It prints one line per target and stops at the first failure with go's output,
the package, the target and the failing input under that package's
`testdata/fuzz/`; commit that input with the fix, as a seed. Nothing to fuzz
(no target, or none the selectors match) fails, and a bad variable is refused
before go runs. No CI job runs it. `make check-fuzz-runner`, in `lint-gates`,
drives the runner on a stub `go`.

## Test strategy

Most tests for the scripts and workflows are Go tests in
`build/ci/buildgates`; the rest are the shell and Python suites in the
[Gates](#gates) table. `make lint-gates` runs them all. Many read the real
workflow or script, and some of those have a `_RefusesWhatItMustRefuse` test
on planted bad input. The release scripts are tested on throwaway
repositories, with a stand-in for the GitHub API where they call it. The
tests publish nothing: real tags come from `make release-tag`,
`make release-tag-modules` and `release-on-push.yml`, and the GitHub release
from the `publish` job of `release.yml`.

## CI

`ci.yml` is the handbook's CI template v1.89.2, named on its first line. Where
the repository departs from the template, the line carries a `CUSTOMIZE`
comment: the FIPS, TPM swtpm and OP-TEE jobs and their CI Gate check lines;
the cross-build, runtimesecret and coverage stages as jobs of their own, in
parallel with the image job, and coverage split into shards; the job timeouts; the weekly schedule; `actions/checkout` at v7,
`actions/setup-go` at a newer v7 commit, `actions/upload-artifact` at v7.0.2
and `actions/download-artifact` at v8.0.2 (the template pins checkout v6.1.0,
an older setup-go v7 commit, upload-artifact v6.0.0 and download-artifact
v7.0.0, and an action is never moved to an older release);
image builds that take no module credential; and `TEMPLATE_HARNESS_TEST`
set to `none`, so the Template Harness job runs no wrapper (below).
GitHub runs no workflow file larger than 500 KB (512,000 bytes), so the gate
`TestWorkflowFilesFitGitHubLimit` in `build/ci/buildgates` fails on one, and
the version history of `ci.yml` lives in `.github/workflows/CHANGELOG-ci.md`.

The Preflight job runs on `ubuntu-latest` on every event; no variable moves it.
Preflight then picks the runner for every job that builds or runs images
(`runner_docker`) and for CI Gate (`runner`): `ubuntu-latest` or the
self-hosted `bigdisk` pool, as `CI_RUNNER_POOL` says (Runners, below); a pull
request from a fork always runs hosted. Off github.com those jobs keep their forge labels (`bigdisk`,
`ci-gate`).

Most stages of `ci.yml` run in the devcontainer's toolchain image, built from the commit under test. The TPM job and the template harness run on the runner, the integration suites in the integration image, and OP-TEE in its fixture image. `make
docker-build` builds the toolchain image with the integration image, and the Lint, Lint Gates, Cross-build, Unit tests [runtimesecret] and
Coverage jobs build it alone with `make docker-build-toolchain`. `make
docker-build-it` builds the integration image alone, under `IT_IMAGE` or its
content tag (`make -s it-image`) and skipped when the daemon holds that tag; its
stage starts from the base stage, not the toolchain image, so it never builds
the toolchain. On
github.com every job first pulls the toolchain image that `toolchain-image.yml`
published for its content hash, and builds only when the registry lacks it.
The TPM job, the template harness and the Gitleaks job install tools on the
runner: the first two install Go with `setup-go`, the TPM job installs `swtpm`
and `swtpm-tools`, and the Gitleaks job downloads its pinned, checksummed
`gitleaks`.
`scripts/in-toolchain-image.sh`
copies the checkout into a toolchain container, because a bind mount would
resolve on the daemon's host. The image, Integration image, Cross-build,
Unit tests [runtimesecret], Coverage, Lint Gates, FIPS, integration and soak
jobs run `scripts/reap-stale-ci-stacks.sh` before they build or test, which removes what a
dead runner left behind. Those jobs and the Lint job mask the forge
credentials before any other step. No step prints an env file or the job environment. The stages
keep the Go build, golangci-lint and module caches in named volumes on the
runner's Docker host, `go-enclave-ci-cache-<pr|main>-{gobuild,golangci,gomod}`,
and only a push to `main` writes the `main` set. After the image build,
`scripts/trim-ci-caches.sh` removes the largest unused volume while this
repository's volumes on that host exceed `CI_CACHE_MAX_GIB` (32).

| Job | Tier | Runs |
|---|---|---|
| Preflight | PR | One job and the first of every run, on `ubuntu-latest` on every event; it picks the runner of every later job (Runners, below): the schedule guard (it refuses a `workflow_dispatch` on any ref but `main` and `ci/deps-bump`, and a pull request from a reserved checkpoint branch), the changed-files step that sets the docs-only, Lint Gates, TPM and OP-TEE path scopes, the template's scoped pull request suite (`python3 -I testdata/ci-v186-tests.py`, here because the toolchain image that runs `make check-ci-python-suites` has no PyYAML), and an import-boundary check that has nothing to enforce in this repository, on the runner's shell |
| Lint [lint, build tags] | PR | One job on the runner Preflight selects, beside the image job. It takes the toolchain image from the registry cache or builds it alone (`make docker-build-toolchain`), and each stage is a step in it: `make lint`; the `Releasability (private patterns)` search ([below](#releasability)); the static checks `make ci-lint` adds beside the Lint Gates job's (`tidy-check lint-runtimesecret lint-integration`); the SPEC and ROADMAP agreement check (`scripts/spec-roadmap-check.py`). A failed step does not stop the later ones. The only security scan here is `make govulncheck`, on a pull request that changes a `go.mod` or `go.sum`. It scans all six modules, so a finding in any of them fails that pull request, also when it changes another module. The other scans run nightly, and `govulncheck` runs again with them: gosec, govulncheck, `go mod verify`, trivy fs (`make security`), trivy image and `make deps-check` run on `main` in `scans.yml`, which `nightly.yml` calls |
| Devcontainer image | PR | One job on the runner Preflight selects. It takes the toolchain image from the registry cache or builds it alone (`make docker-build-toolchain`), and runs `make build` in it. The job skips on a docs-only pull request |
| Cross-build | PR | `make cross-build` in the toolchain image, built alone (`make docker-build-toolchain`), in parallel with the image job. It skips on a docs-only pull request |
| Unit tests [runtimesecret] | PR | `make test-runtimesecret` in the toolchain image, built alone, in parallel with the image job. It skips on a docs-only pull request |
| Coverage | PR | The test stage as a matrix of shards, one runner each, `fail-fast` off so every shard reports: `make coverage-enclave`, `make coverage-providertest`, `make coverage-backendtest`, `make coverage-memscan` and `make test-backend-modules`, each in the toolchain image with `make test`'s flags, each `coverage-<pkg>` holding its package to `COVERAGE_THRESHOLD`. On a pull request whose selection is scoped, a shard runs `make test` on its own selected packages instead, without the coverage floor, and runs no test when none of its packages is selected; the merge queue then runs every shard, with the floor on each `coverage-<pkg>`. `make coverage` is unchanged for local use. It skips on a docs-only pull request |
| Lint Gates | PR | `make lint-gates` in the toolchain image on the runner Preflight selects, beside the Lint job, so lint's wall time is the longer of the two. No `-k`: the first failing gate ends the step. It builds the toolchain image alone, and only when the Makefile defines the target; the gates get no network. One step beside it has one: `make check-public-surface`, on a pull request only, which reads each module's previous release from the module proxy. On a pull request off the full tier it runs only when a changed file matches `LINT_GATES_PATTERN`. Here the pattern is `.`, which every path matches, so it runs on every pull request. A pattern that cannot be searched skips nothing |
| Template Harness [hosted, python3] | PR | The template's harness scripts (`testdata/*-tests.py`) through the repository's Go wrappers, on a hosted `ubuntu-latest` runner. It installs Go from `go.mod` with `setup-go` and runs `go test -count=1 -v $TEMPLATE_HARNESS_TEST` with `CI_REQUIRE_PYTHON3=1`, under which a wrapper that finds no python3 fails instead of skipping; it also fails when python3 is missing, when a wrapper still reports a python3 skip, or when the pattern matches no test. An empty `TEMPLATE_HARNESS_TEST` fails the job; here it is `none`, so the job prints that and passes. `make lint-gates` runs the same scripts with python3 (`check-ci-python-suites`). It skips on a docs-only pull request |
| Gitleaks [pull request diff] | diff | `gitleaks` at a pinned release, its SHA-256 checked, on a hosted `ubuntu-latest` runner (`batch` off github.com) with a read-only token. It scans only the commits the pull request adds, or on `merge_group` the queue's base to head, and fails on a finding. It runs on `pull_request` and `merge_group` only; CI Gate requires it there and accepts its skip on any other event |
| FIPS | full | `make test-fips` in the toolchain image |
| Integration | full | `make ci-integration` on the runner Preflight selects: the user-namespace, default and FIPS strict suites, on one scanned integration image |
| Soak | nightly | `make ci-integration` looped on the runner Preflight selects for 30 minutes, each iteration its own compose project |
| TPM swtpm Conformance | full | `make integration-test-tpm` on the runner host, with `swtpm` from the runner's package manager and Go from `setup-go`. On a pull request it runs only when a file under `backends/tpm/`, `scripts/swtpm-fixture.sh` or `ci.yml` changed |
| OP-TEE | full | `make integration-test-arm-trustzone` in the OP-TEE fixture image pinned by digest in `scripts/tool-pins.sh`; it fails when the pin is empty. On a pull request or a push it runs only when an OP-TEE path changed; a merge-queue, scheduled or dispatched run always runs it |
| Publish CI images | push to `main` | Off github.com only (a self-hosted forge's runners): publishes the toolchain image to the CI image registry (`CI_IMAGE_NAMESPACE`) when the registry lacks its hash. It skips on github.com |
| Toolchain image [build once, hand to the jobs] | PR | On github.com, when the registry lacks the toolchain image and the image jobs run hosted, builds it once and hands it to the later jobs by artifact (each download stops after ten minutes and is tried twice, then the job pulls from the registry). CI Gate passes its skip |
| Integration image [build once, hand to the jobs] | PR | Builds the integration image once on the runner Preflight selects, wherever the image job or Integration runs. On a hosted runner it hands the build to Integration and Soak; on a self-hosted one they build from their host's cache |
| Publish the integration image [main] | push to `main` | On github.com, on a push or dispatch on `main` whose Integration image job built the image, publishes that build to the repository's container registry after `trivy image` and the history check. Not in CI Gate |
| Queue sweep [merge_group] | merge queue | On github.com, on every merge-queue run, cancels each older queued or running merge-queue run whose queue ref is gone or whose pull request has a newer entry. API calls only; not in CI Gate |
| Selection audit [nightly] | nightly | On github.com, on the schedule when the merge queue is on, checks the day's pull request package selections against the full suite (`scripts/ci-affected.py audit`) and writes the one audit issue. Not in CI Gate |

On a pull request, the Lint, Cross-build, Unit tests [runtimesecret] and
Coverage jobs first run `scripts/ci-affected.py select`, which sets
`GO_LINT_PKGS` or `GO_TEST_PKGS` to the packages the change can reach; the
repository variable `CI_AFFECTED_SELECTION` set to `off` turns the selection
off. The selection applies only when `CI_MERGE_QUEUE` is `true`: without the
merge queue a pull request runs every package. The merge queue, a push to `main` and a schedule run always run every
package.

The **PR tier** runs on every event. The **full tier** (`CI_FULL_TIER`) runs
on the `merge_group` run, a push to `main`, a schedule run and a
`workflow_dispatch` on `main` or `ci/deps-bump`; a `pull_request` run is the
PR tier only, unless the pull request carries the `ci:full` label. A
`workflow_dispatch` on any other ref is not the full tier (the schedule guard
refuses it). The full-tier jobs repeat `CI_FULL_TIER`'s condition in their
`if:`, because a job-level `if:` cannot read the workflow's `env`. The
**nightly tier** runs on the schedule (weekly, Wednesday 04:00 UTC) and on
`workflow_dispatch` on `main` or `ci/deps-bump`. On a pull request the
`ci:full` label does two things: it selects the full tier, and it turns off
the docs-only and Lint Gates path scopes, so every job runs whatever files
changed. This holds when the repository variable `CI_MERGE_QUEUE` is not
`true`. Under the merge queue the path scopes still apply, because the queue's
run does not read them. A `ci:full` pull
request runs the Integration job only when a changed file matches
`INTEGRATION_PATTERN`: a non-markdown file under `test/integration/`,
`test/internal/`, `internal/`, `backendtest/`, `providertest/` or
`build/docker/`, a root `.go` file, `go.mod`, `go.sum`, the `Makefile`,
`ci.yml`, or one of the build and integration scripts it names. Label
a PR `ci:full` when it changes the API or fixes the integration suite. One
full-tier job also runs on a pull request without the label: the OP-TEE job
runs whenever the Preflight `optee` path scope (`scripts/optee-selected.sh`)
is true, so a change to an OP-TEE path is tested on the fixture before the
merge queue; a pull request that changes no OP-TEE path skips it, and CI Gate
accepts that skip. The label takes effect on
the PR's next push or update-branch, because a label change starts no run
(`pull_request` lists only `opened`, `synchronize`, `reopened` and
`ready_for_review`). A manual
`workflow_dispatch` runs only on `main` and `ci/deps-bump`: on any other ref the schedule guard
refuses the run, no job that checks out the branch starts and CI Gate fails.
A pull request without `ci:full` whose every changed file is markdown or
under `docs/` (a docs-only pull request) runs the Lint job and the Lint
Gates job; the Devcontainer image, Integration image, Cross-build, Unit
tests [runtimesecret], Coverage and Template Harness jobs skip, and CI Gate
accepts that skip. When `CI_MERGE_QUEUE` is `true`, the same jobs, and the
Integration job of a `ci:full` pull request, also skip on a pull request in
which no changed file matches `CODE_PATTERN` in `ci.yml`, for example one that
changes only `changelog.d/` or a workflow other than `ci.yml`. A merge-queue
run on github.com skips the Lint, Devcontainer image, Lint Gates, Template
Harness, Integration, Integration image and Gitleaks jobs that a successful
pull request run of the same tree already passed; it still runs a job whose
pull request run tested only a package selection, and it runs every job when
that proof cannot be read. A push to `main` whose commit already has a successful
merge-queue run with a green CI Gate and Integration skips every later test
job, and CI Gate passes on that proof. A proof that cannot be read runs the
full tier.

A push to `main` whose whole diff from the previous `main` commit is
documentation (the same pattern) runs only the docs checks: Preflight, and in
Lint the SPEC and ROADMAP agreement and the releasability patterns. No image is
built, every build, test, FIPS, TPM, OP-TEE and integration job skips, and CI
Gate accepts those skips. `publish-images` does not run, and neither do the steps of
Lint that reap, create and remove an image builder: the docs checks need no
Docker. `publish-images` also needs a Preflight that succeeded. `signatures.yml`, `codeql.yml` and
`toolchain-image.yml` have no path filter and run on every push to `main`: GitHub
matches a path filter against at most 300 changed files, so a large push with
code could match one. Preflight reads the file names unquoted, so a name with
non-ASCII characters counts like any other, and fetches the previous commit only
when its checkout does not hold it. A previous commit that is missing or cannot
be fetched, or an empty diff, runs everything. So does a change to a file under
`docs/` that a gate reads as its input and the docs checks do not cover
(`DOCS_GATE_INPUT_PATTERN`): `docs/licence-allowlist`, which `make licence-check`
reads, and `docs/SPEC.md`, whose feature names the changelog check reads.

**Runners.** Preflight picks the runner of every later job. On github.com the
repository variable `CI_RUNNER_POOL` decides, and a repository administrator
sets it and the other runner variables. It must be `hosted`, `self-hosted` or
`balanced`; any other value, unset or empty included, fails Preflight, so no
pool is picked by default. `hosted` runs every job on `ubuntu-latest` with no
API call. A pull request from a fork, or one whose head repository is gone,
always runs hosted: every job runs on `ubuntu-latest` with no API call, so no
fork's code reaches a self-hosted runner. The self-hosted pools take only a
push to `main`, a pull request and a `merge_group` run on its queue ref; every
other event runs hosted. A push to `main` runs on the main-only runners
`[self-hosted, linux, x64, <label>]` when both `CI_MAIN_RUNNER_LABEL` and
`CI_MAIN_RUNNER_LABEL_DOCKER` are set to valid runner labels, with no count;
an invalid one gives a warning and the pool rules below decide. `self-hosted`
then runs every job on the self-hosted `bigdisk` pool (`bigdisk-docker` for
the Docker jobs) whatever its load, with no count.

`balanced` counts this repository's jobs through the Actions API and balances
the use of two pools, read from three more repository variables:
`CI_HOSTED_SHARE` (HS, this repository's share of the account's hosted
runners), `CI_SELF_HOSTED_BIGDISK` (C1) and `CI_SELF_HOSTED_BIGDISK_DOCKER`
(C2), the units of each self-hosted label. Each must be a whole number above
0, or Preflight fails. H, S1 and S2 count this repository's jobs of other runs
that are in progress or queued: H on hosted runners, S1 on `bigdisk`, S2 on
`bigdisk-docker`. The hosted pool is full when H reaches HS. The self-hosted
pool is full when S1 reaches C1, when S2 plus this run's own `bigdisk-docker`
jobs (`RUN_D`, 13) would pass C2, or when any of this repository's jobs is
queued on it. A `merge_group` run with a valid `CI_QUEUE_RUNNER_LABEL` goes
self-hosted whatever these counts say, unless a job of this repository that
asks for that label has been queued for more than 90 seconds and longer than
every queued hosted job; then it goes hosted. On any other run, ahead of every
other choice, a public repository applies the two-way overflow: the self-hosted pool is backlogged when one of this
repository's jobs has been queued on it for more than 90 seconds (`OW`), and
the hosted pool when such a job has waited that long on it and the hosted pool
is full. Self-hosted backlogged and hosted not, the run goes hosted, whatever
`CI_HOSTED_SHARE` says; hosted backlogged, self-hosted not and the self-hosted
pool not full, the run goes self-hosted. Otherwise, and in a private
repository, the rules that follow decide. With both pools below their limit
the run goes hosted; with one pool full the jobs go to the other; with both
full they go to the pool with fewer queued jobs (`bigdisk` and
`bigdisk-docker` counted together), and a tie goes self-hosted. Self-hosted
means `bigdisk-docker` for the Docker jobs and `bigdisk` for CI Gate. An API
error, a reply it cannot read or a list short of its total picks
`ubuntu-latest` with a warning naming why.

On a `merge_group` run, a valid `CI_QUEUE_RUNNER_LABEL` is appended to every
self-hosted label list, so a queue job runs only on a runner that carries both
its pool label and the queue label; an invalid value gives a warning and is
not used. `CI_PR_RUNNER_LABEL` is appended the same way on a pull request and
on a push to `main`, but not to the main-only labels. One decision holds for every job of the run. Preflight itself runs
on `ubuntu-latest` for every event. TPM swtpm Conformance, OP-TEE, Template
Harness and Gitleaks always run on `ubuntu-latest` (Template Harness and
Gitleaks on `batch` off github.com), as do Toolchain image, Publish the
integration image, Queue sweep and Selection audit; FIPS runs on the runner Preflight
selects; Publish CI images runs on the self-hosted `release` runner. Off
github.com the jobs keep the forge's labels (`bigdisk`, `ci-gate`).
`make lint-gates` runs `testdata/runner-select-tests.py`, which runs
Preflight's selection step from `ci.yml` against a stub Actions API: forks, a
deleted fork, the balance between the pools and each lookup failure, and the
two-way overflow.

The OP-TEE job runs on a pull request only when it changes an OP-TEE path, so
it adds no work to any other pull request.

A draft pull request runs no CI: Preflight holds the run (verdict `held`,
with a hold reason that starts `draft`) and every job but CI Gate skips.
Preflight also holds a pull request that conflicts with its base, one whose
head has changes requested by a listed reviewer, and one labelled
`needs-owner`; `automerge.yml` restarts the run when the label comes off. Under a required merge queue (repository variable
`CI_MERGE_QUEUE` `true`) CI Gate skips too: a draft cannot enter the queue,
and the queue's `merge_group` run, which is never held, is the gate that
guards `main`. Without the merge queue CI Gate runs and fails on a held run,
so no skipped gate reads as passed. Marking the PR ready starts a run of its
own (`ready_for_review`).

A newer run of a pull request cancels its older run. Every group name starts with
the workflow name, `CI-`, and a pull request's group is `CI-<ref>`. A push to
`main` has a concurrency group of its own commit, `CI-main-push-<sha>`, and
other events on `main` use `CI-main-<event>` (`CI-main-workflow_dispatch`). `cancel-in-progress` is
false on a push, on `merge_group` and on the schedule, so no newer run of
the group cancels a push, merge-queue or scheduled run: every `main` commit
finishes its push run. The Queue sweep job cancels a merge-queue run that is
obsolete. A newer dispatch on `main` cancels an older one. A scheduled run's group is `CI-schedule-<repository>`, so a repository has
one scheduled run at a time, and it never shares a group with a push or a
dispatch.

`make coverage` is the test stage: the race suite across the CPU matrix, failing
when any package is below `COVERAGE_THRESHOLD` (90); CI runs it as the
Coverage job's shards. `make security` (`lint-go`, then `ci-security`'s scans and trivy) runs
in `scans.yml`, not in `ci.yml`. `ci.yml` and `scans.yml` upload nothing to
code scanning; `codeql.yml` and the Trivy job in `nightly.yml` do. The workflow
passes the make variables `GO_BUILD_PROXY`, `IT_IMAGE`, `IT_PROJECT`,
`GO_BUILD_TAGS`, `COVERAGE_THRESHOLD`, `GO_LINT_PKGS` and `GO_TEST_PKGS`, and writes no module credential file. `IT_IMAGE` is
`make -s it-image`, `go-enclave-ci-it:<hash>`: a hash of the build arguments
(`APK_INDEX_SUM`) and the build context (the commit's tree, the checkout's diff and every untracked file `.gitignore`
does not exclude). Every job of one commit names the same image and builds it
only when the runner's daemon lacks it; each job leases it, and
`reap-stale-ci-stacks.sh` removes an old unleased one. The root module needs no
module credential. The toolchain image also downloads each nested module's
graph, which includes the root module at the tag its `go.mod` requires, so
`make docker-build` passes `GO_BUILD_PROXY`, when set, to `docker build` as the
BuildKit secret `goproxy` naming the Go module proxy the image build fetches
through, never as a build argument, which the image history would keep;
unset, the Dockerfile's public proxy applies. The image jobs pass the
runner's own `GOPROXY` as `GO_BUILD_PROXY="${GOPROXY:-}"`: an `ubuntu-latest`
runner carries none, so the image build uses the Dockerfile's default public
proxy; a self-hosted runner's proxy goes in as the secret. No proxy chain has a `direct` entry.
`MODULE_ENV_FILE` serves
`integration-test` only. `GO_BUILD_TAGS` must stay empty,
because no package is gated by a tag; the Makefile refuses any other value.

The **CI Gate** is the one required check. It runs on Preflight's `runner`
(`ci-gate` off github.com) with no checkout and no action: one shell step calls an inline
`check <job> <result> <pr|code|scoped|full|nightly|diff|once>` once for each
job it needs. A skipped job passes only for the reason its class names: a `full` job
when the full tier is not selected, or Integration when no changed file of a
`ci:full` pull request matches `INTEGRATION_PATTERN`; the `nightly` job (Soak) off the schedule
and dispatch; the `code` jobs (Devcontainer image, Integration image, Cross-build, Unit
tests [runtimesecret], every Coverage shard, Template Harness) on a docs-only
pull request, or on one with no changed file that matches `CODE_PATTERN`; the `scoped` job (Lint Gates) when no changed file matches
`LINT_GATES_PATTERN`; the `code`, `scoped`, `full` and `once` jobs on a
documentation-only push to `main`; the `diff` job (Gitleaks) off `pull_request` and
`merge_group`; the `once` job (Toolchain image) when the registry holds the
image or the jobs build it on their own hosts. Any job also passes its skip
when the merge-queue proof covers it, and any but Soak on a push to `main` that
is already proven. Otherwise a skipped `pr` job (Preflight
and Lint) fails the gate, as does any other skip, failure or cancellation, a draft
pull request, and a run the schedule guard refused.

| Workflow | Trigger | Runs |
|---|---|---|
| `ci.yml` | push to `main`, pull request to `main`, merge queue, weekly schedule, dispatch on `main` or `ci/deps-bump` | The three tiers and the CI Gate; the one CI schedule |
| `signatures.yml` | pull request to `main` (`pull_request_target`), push to `main`, merge queue | The commit signature gate: every commit of the pull request or queue entry is signed by a key the registry at its base names |
| `code-review.yml` | pull request (`pull_request_target`) events and label changes, merge queue | The code review of a pull request that changes code. On github.com it needs no label: a label can ask for a round earlier or choose the model. On another forge the pull request must carry `code-review` and `task:ready`; the handbook's code-review template, named on its first line |
| `codeql.yml` | push to `main`, merge queue, weekly schedule (Tuesday 04:17 UTC), dispatch; never a pull request | CodeQL analysis; a finding goes to the repository's code scanning alerts. Not in CI Gate and not a required check. The handbook's codeql template, named on its first line |
| `code-review-claude.yml` | `workflow_dispatch` with a pull request number and its head commit | Claude reviews the pull request's head when the review route chooses Claude, or when Codex could not review it. The handbook's code-review-claude template |
| `code-review-on-ci.yml` | `workflow_run` of `CI`, completed; github.com only | Once CI Gate is green on a pull request's head, re-runs that pull request's Code Review run that waited for it. API calls only: it checks out nothing and runs no repository code. The handbook's code-review-on-ci template |
| `automerge.yml` | a label removed from a pull request (`pull_request_target`), a completed `CI` run | Restarts a pull request's CI run that Preflight held once the hold has cleared; it merges nothing |
| `release.yml` | a `v*` tag; a `backends/*/v*` tag; `workflow_dispatch` on a tag (from `release-on-push.yml`) | The [release flow](#release-flow); for a backend module tag, `make consumer-check` of that module |
| `release-on-push.yml` | `workflow_run` of `CI`, completed on `main` | [Publish on push](#publish-on-push): the next PATCH `-alpha` tag on a green push that changes more than documentation, then `release.yml` on it |
| `toolchain-image.yml` | push to `main`, dispatch | Builds the toolchain image once per content hash (`make -s toolchain-image`), scans it, and publishes it to the repository's container registry for `ci.yml` to pull by digest. Not a required check |
| `scans.yml` | called by `nightly.yml` on its schedule, dispatch; `main` only | `make deps-check`, `make security` and `trivy image` on the integration image, in the toolchain image; a finding opens or updates one issue by a fixed title and fails the run, and the first clean run closes it |
| `nightly.yml` | daily schedule (05:25 UTC), dispatch | Lint sweeps: `make -k lint-sweeps` in the toolchain image when the Makefile defines the target; this repository defines none, so the job prints `OK` and passes. Scans: calls `scans.yml` on `main`. Trivy: `trivy-misconfig`, `trivy-sarif` |
| `amd-sev.yml` | dispatch; push to `main` and pull request, when `backends/amdsev/`, `scripts/amd-sev-snp/` or the workflow changed | `make integration-test-amd-sev` on self-hosted AMD EPYC runners: SEV and SEV-ES guests when the repository variable `AMD_SEV_RUNNER` is `online`, SEV-SNP guests when `AMD_SEV_SNP_RUNNER` is `online`. On hosted runners, `amd-sev-snp-cloud-config` decides whether `amd-sev-snp-cloud` (`make integration-test-amd-sev-cloud`) runs: with neither `AMD_SEV_CLOUD_ACCOUNT` nor `AMD_SEV_CLOUD_COST_CEILING` set it is skipped with a notice, with one set the configuration job fails, and with both set it runs and fails until a provider is supported. A fork's pull request never runs it |
| `ghcr-optee-fixture.yml` | dispatch only | Publishes the OP-TEE fixture image from a `docker save` archive (modes `placeholder` and `fixture`), checking its config digest before and after the push |
| `failure-issue.yml` | called by the last job of `ci.yml` (its schedule runs), `nightly.yml`, `toolchain-image.yml` (its publish runs on `main`), `codeql.yml` (its schedule runs) and `ci-budget.yml` (merge queue and `main` runs, under `enforce` only); github.com only | Opens or updates one issue per failed workflow, by a fixed title, and closes it on the workflow's next green run; the handbook's failure-issue template |
| `pr-closed.yml` | a pull request into `main` closed or merged (`pull_request_target`); github.com only | Cancels the closed pull request's own queued and running `ci.yml` and `code-review.yml` runs on its head commit, matched by run name; it checks out nothing. The handbook's pr-closed template |
| `ci-budget.yml` | a completed `CI` run (`workflow_run`) that ended green on a pull request, the merge queue or a push to `main`; github.com only | Measures the run's critical path without runner waits against `CI_BUDGET_MINUTES` (default 30) with `scripts/ci-budget.py` from `main`, writes the table to the run summary and posts the check `CI Budget` on the run's head commit: neutral over the limit under `CI_BUDGET_MODE` `report` (the default), failure under `enforce`. Under `report` every job ends successfully, within, over or unmeasured; under `enforce` the report job fails on a breach. Under `enforce` only, a merge queue or `main` run over the limit or not measured opens or updates the one issue `ci: budget exceeded` through `failure-issue.yml` (labelled `main-fix` and `task:ready`), and the next one within closes it; under `report` no issue is opened, updated or closed. It checks out no pull request code and reads no secret. The handbook's ci-budget template; not a required check |

`TOOL_INSTALL=1`, the default, installs a missing pin into `bin/tools/`.
`TOOL_INSTALL=0` installs nothing and fails closed. `ci.yml` sets neither,
because its stages run in the toolchain image, where the pinned tools are on
`PATH`. actionlint alone ignores
`TOOL_INSTALL=0`: it uses a verified copy on `PATH` or builds it at its pin.

## Maintenance

Dependency updates and CI configuration are one standing row of
[SPEC.md](../SPEC.md): the maintenance row. It never closes and gates no
release. Its acceptance is that no dependency or CI branch lives outside it;
that is a property of the forge, and no test in the tree reads it.

### The standing branch

Every dependency update and every CI configuration change reaches `main`
through one branch, `row/551-maintenance`, one pull request at a time. No
`ci/<topic>`, `deps/<module>` or per-template branch is cut.

The branch is standing by name, not by history. `main` squash-merges a pull
request and deletes its head, so each batch cuts `row/551-maintenance` again
from the fetched `main`, commits, opens one pull request and merges it. Two
maintenance pull requests are never open together.

The one other dependency branch is a `dependabot/...` branch, for as long as
its pull request waits to be carried here. That pull request carries
`needs-owner` and is never merged, and its branch is deleted when the bump is
carried or declined ([Dependabot](#dependabot)).

A feature row still edits a `go.mod` or a workflow where its own row text
requires it. That is the feature's branch, not a dependency or CI branch.

### Batches

A batch is one kind. When several are due, the smallest goes first, and a
security bump goes before anything else, alone.

| Kind | What the pass reads | What the batch does |
|---|---|---|
| Go modules | `make deps-check` in the six modules (the root, `build/ci/buildgates`, `backends/tpm`, `backends/armtrustzone`, `backends/amdsev`, `backends/inteltdx`); `make govulncheck` and `make govulncheck-runtimesecret`; the open issue of `scans.yml` | Raises a module behind its latest release with `go get <module>@<version>` and `go mod tidy` in that module. A backend's `require` of the root moves only to a released root tag. Never a backward pin: a hold carries `// held: <reason>` and needs the owner's word |
| Tool pins and the Go image | Each pin in `scripts/tool-pins.sh` against its upstream latest; `GO_IMAGE` in `build/docker/devcontainer/Dockerfile` against the latest Go patch release | Moves a pin's version and all of its hashes together; moves `GO_IMAGE` together with the `go` line of every `go.mod` |
| Template versions | The first line of each workflow under `.github/workflows/` against the handbook template's current version | One commit per template version, with this repository's `CUSTOMIZE` lines applied again; `ciTemplateHeader`, `ciHistoryLine` and the carried `testdata/*-tests.py` suites change with it |
| Dependabot | Open Dependabot alerts and open bot pull requests | Makes each bump again on `row/551-maintenance` as this project's own signed commit, as a batch of the kind it is, and closes the bot's pull request unmerged ([Dependabot](#dependabot)) |

A changelog fragment goes with a batch only where callers can see the change
(a raised minimum Go version, a root dependency change, a security bump), by
the [fragment rules](../../CONTRIBUTING.md#changelog-fragments). A CI or docs
batch gets none.

### Dependabot

`.github/dependabot.yml` asks for weekly version updates in two ecosystems,
one group each, so a week opens at most one pull request per kind:

- `gomod` over the six modules (`/`, `backends/amdsev`,
  `backends/armtrustzone`, `backends/inteltdx`, `backends/tpm`,
  `build/ci/buildgates`). It ignores `github.com/jeremyhahn/go-enclave`: a
  backend's `require` of the root moves only through
  `scripts/release-bump-modules.sh`, to a released root tag. The buildgates
  test `TestDependabotCoversEveryModule` fails when the list and the tracked
  `go.mod` files differ.
- `github-actions` at `/`, for the workflows' action pins.

No other ecosystem is configured. The file sets no `target-branch`: security
updates ignore it, the standing branch does not exist between batches, and CI
runs only on pull requests into `main`.

Both entries set the labels `dependencies` and `needs-owner` (a `labels` list
replaces the bot's defaults, so `dependencies` is written out). The review
workflow approves a dependency update without a review and arms it to
auto-merge; `needs-owner` is the hold it honors: the gate fails every pass
while a pull request carries it, and the arm step leaves it unarmed. A bot
pull request therefore cannot merge itself. A rebase by the bot keeps the
label, and nobody takes it off: the bot's pull request is closed unmerged.
The `buildgates` test `TestDependabotHoldsEveryProposal` fails when an entry
leaves the label out. Both labels must exist in the repository under exactly
these names: Dependabot ignores a configured label the repository does not
have, and its pull request then carries no hold. The test reads only the file,
so check the repository's label list by hand before renaming or deleting one.
No reviewers or assignees are set.

A bot pull request is never merged. The maintenance pass reads the open
Dependabot alerts and the open bot pull requests, and for each bump it takes:

1. Makes the bump again on `row/551-maintenance` as this project's own signed
   commit (`go get` and `go mod tidy` in the module, or the action pin moved
   with its comment), under the batch rules above: one kind per batch, a
   security bump first and alone, and the [checks](#checks-per-batch) for its
   kind. The bot's commit is not cherry-picked.
2. Once the maintenance pull request is open, closes the bot's pull request
   unmerged with a comment that links it, and deletes the bot's branch. A
   `dependabot/...` branch is therefore never a merge source.

A version the project does not take is a hold: `// held: <reason>` and the
owner's word, by the Go modules rule above. The bot's pull request for it is
closed the same way, pointing at the hold, and its branch is deleted.

### Checks per batch

| Kind | Runs before the pull request opens |
|---|---|
| Go modules | `make tidy-check deps-check govulncheck govulncheck-runtimesecret modverify`, and `make test-<pkg>` for every package that imports the raised module (`make test-backend-modules` for a backend module). A root bump also runs `make test-fips` and `make test-runtimesecret`, and its pull request carries `ci:full` |
| Tool pins and the Go image | `make lint-gates` and `make lint` |
| Template versions | `make lint` (actionlint) and `make lint-gates` (action and image pins, the tier and permission gates, `check-ci-python-suites`) |

Every batch then passes `make verify-pr` before its pull request opens.

### Review class

A batch that changes a `go.mod`, a script or a Go test is code and gets the
code review. A batch that touches only `.github/` and the tests that pin
workflow text is configuration. A docs batch is not reviewed. A mixed batch
takes the strictest class among its files.

### A batch that cannot merge

A batch that cannot merge is reverted off the branch with a revert commit,
never rewritten, so the next batch can ship.

## Values are data

A tag, a SHA or a command-line value is never parsed as shell or make source.
The Makefile's `raw_bind` stores each of `EXTERNAL_VARS` (`TAG SHA MAIN_REF REF
VERSION MODULE TOOL_INSTALL COVERAGE_THRESHOLD SURFACE_RELEASE`) unexpanded and exports it, as it does
for paths (`GOCMD`, `AGENT_GIT`, `REPO_NAME`, `TOOLS_DIR`, `CMD`, ...).
Recipes read only `"$$VAR"`, and the scripts validate the whole string. Only
operator flag and target lists (`TESTFLAGS`, `GOLANGCI_FLAGS`, `GOSEC_FLAGS`,
`GOSEC_RUNTIMESECRET_FLAGS`, `TRIVY_FS_FLAGS`, `INTEGRATION_TESTFLAGS`,
`CROSS_TARGETS`, `BUILD_ONLY_TARGETS`, `UNSUPPORTED_TARGETS`) are spliced into
recipes. Never write
`$(TAG)` or another external variable in a recipe. Tokens never reach a command
line or a log: `curl` reads its `Authorization` header from stdin.

| Variable | Default | Meaning |
|---|---|---|
| `TOOL_INSTALL` | `1` | `0`: use a verified pinned tool on `PATH` or fail; `1`: install it into `bin/tools/` |
| `COVERAGE_THRESHOLD` | `90` | The one coverage floor, per package, for unit and integration profiles (`coverage-gate.sh`) |
| `GOCMD` | `go` | The Go command every target runs |
| `GO_ENCLAVE_IT_PROFILE_OUT` | empty | Where to write the merged integration profile (`-` prints it) |

## Releasability

`make check-releasability` refuses a tracked file that names a private host,
address or workstation path, and tracked per-machine or tool files (`local.mk`,
`scheduled_tasks.lock`, `task-worker.yml`, anything under `.serena/` or
`lane-records/`). A line that must name one carries
`lab-string-ok: <reason>` on that line or the one above it; an empty reason is
not a waiver, and there is no file-level allow list. The agent
instruction files (`CLAUDE.md`, `AGENTS.md`, `.claude/`) ship in the release
tag, and nothing is stripped from the tree at publish
([the first public release](#the-first-public-release)), so the gate scans
them like any other tracked file, under the same waiver rule.

The CI `lint` job also has a `Releasability (private patterns)` step, on every
event the job runs on. It searches the tracked tree for the patterns in the
Actions secret `RELEASABILITY_PATTERNS`, which a maintainer sets in the
repository's settings. Each line of the secret is `<class><TAB><regex>`: the
class one of `coord-host`, `internal-email`, `lab-address`, `lab-host` or
`owner-path`, optionally with an `/i` suffix, and the regex a POSIX extended
regular expression, for example `lab-host<TAB>example-private-host`. Blank
lines and lines that start with `#` are skipped. The step checks every line
first: a line without a tab, an unknown class, an empty regex or a regex
`grep -E` refuses fails the step, which prints the line number only. It then
runs `git grep -I -i -E` with the regexes: a pattern matches anywhere in a
line, without regard to case, and binary files are skipped. A matched line
that carries `lab-string-ok: <reason>` is waived; an empty reason is not a
waiver.

| The run | The step |
|---|---|
| The secret is absent or empty, on a push to `main` | Fails |
| The secret is absent or empty, on any other event (a pull request from a fork gets no secret) | Prints a notice and passes without a search |
| A line is malformed (no tab, an unknown class, an empty regex or one `grep -E` refuses) | Fails and prints the line number, never the value |
| The secret holds only blank lines and `#` lines | Fails, on every event |
| A pattern matches a line without a waiver | Fails and prints `path:line` of each match, never the value |
| A pattern matches only waived lines | Passes and prints `path:line` of each waived line and their count |
| The search cannot run (`git grep` exits above 1) | Fails |
| No pattern matches | Passes and prints the pattern count |

`make check-releasability` reads the same name differently. There the
environment variable `RELEASABILITY_PATTERNS` is the path of a site pattern
file, not the patterns: one `<class><TAB><regex>` rule per line, the class one
of `lab-address`, `lab-host` or `owner-path` and the rest a Go regular
expression, with blank lines and `#` lines skipped and any other malformed line
an error. Unset or empty, only the built-in rules run. No workflow passes the
secret to `make check-releasability`, so in CI that gate runs its built-in
rules.

## Scripts

| Script | Purpose |
|---|---|
| `lib.sh` | Shared helpers (`die`, `matches` and others) that most scripts source |
| `tool-pins.sh`, `tool.sh`, `install-tools.sh`, `clean-tools.sh` | Pinned tool versions and SHA-256s; resolve, install and remove them |
| `fmt.sh`, `scan.sh` | gofmt from the module's toolchain; run a scanner and say whether it found something or was killed |
| `cross-build.sh` | The `CROSS_TARGETS` build, vet and test link |
| `platform-build.sh` | `make cross-build`: the `BUILD_ONLY_TARGETS` build and vet, and the `UNSUPPORTED_TARGETS` builds that must fail with the named error |
| `coverage-gate.sh`, `test-runtimesecret.sh` | The coverage floor; the unit tests under `GOEXPERIMENT=runtimesecret` |
| `features.sh`, `features.map` | The features a change touches, for `test-<feature>` and `integration-test-<feature>` |
| `devcontainer.sh`, `integration-image.sh`, `integration-test.sh`, `userns-test.sh`, `lint-integration.sh` | The devcontainer images; the scanned integration image and suites; the user-namespace test; proof the `integration` tag selects the suite |
| `release.sh`, `release-tag.sh`, `release-ci-gate.sh`, `release-version-check.sh`, `golden-blobs-check.sh`, `release-check-tag.sh`, `approved-breaks.sh`, `changelog-assemble.sh`, `release-notes.sh` | Cutting a release ([above](#what-releasesh-refuses)) |
| `release-body.sh` | The notes of a GitHub release: the changelog entries that apply, then the commits ([above](#release-flow)) |
| `release-bump-modules.sh` | `make release-bump-modules`: the backend modules' go.mod and go.sum moved to the root release, uncommitted ([above](#what-release-bump-modulessh-does)) |
| `release-tag-modules.sh` | `make release-tag-modules`: the backend modules' path-prefixed tags after the root release ([above](#what-release-tag-modulessh-refuses)) |
| `release-verify.sh`, `release-tree-check.sh`, `consumer-check.sh`, `golden-blobs.sh` | The [post-tag targets](#post-tag-targets) |
| `deps-check.sh`, `deps-latest.sh` | `make deps-check`: in the root, `build/ci/buildgates` and each `BACKEND_MODULES` module, fail on a module behind its latest release, unless its line carries `// held: <reason>` or that release is under 7 days old, which is only reported; `make deps-latest`: bump every direct `github.com/jeremyhahn/` dependency to its latest tag, then tidy |
| `swtpm-fixture.sh` | `make integration-test-tpm`: a throwaway `swtpm` on loopback TCP for `backends/tpm`'s swtpm-tagged tests |
| `optee-fixture.sh`, `optee-selected.sh` | `make optee-fixture-check` and `make integration-test-arm-trustzone`: the pinned trusted-firmware OP-TEE fixture; whether a change reaches it |
| `ci-image-cache.sh`, `apk-index-sum.sh`, `in-toolchain-image_test.sh` | CI only: the toolchain image's registry cache; a checksum of the Alpine package indexes the integration image's tag hashes; the tests of `in-toolchain-image.sh` (`make check-in-toolchain-image`) |
| `verify-pr.sh`, `go-pkgs.sh` | `make verify-pr`'s steps, in order, stopping at the first failure; the packages a `GO_TEST_PKGS` or `GO_LINT_PKGS` selection names, per module |
| `sbom.sh`, `licence-check.sh`, `sbom-bundle.sh` | `make sbom`, `make licence-check` and `make sbom-bundle` ([above](#sbom-and-licences)) |
| `install-trivy.sh` | The one installer of the pinned, checksum-verified trivy |
| `amd-sev-snp/` | The amd-sev kit `make integration-test-amd-sev` runs (`run.sh`), and the cloud job's verdict (`cloud-config.sh`) and target (`cloud-run.sh`, `make integration-test-amd-sev-cloud`) |
| `assert-build-tags.sh` | Fails when a `GO_BUILD_TAGS` tag changes no selected file (the set is empty in this repository, so CI skips the step) |
| `in-toolchain-image.sh` | Runs a command in the toolchain image against a copy of the checkout, within the job slot's CPU and memory bounds; `IN_IMAGE_CPUS_MAX` (default 8) caps the CPUs |
| `project-scripts_test.sh` | `make check-project-scripts`: the tests of `swtpm-fixture.sh`, `test-runtimesecret.sh`, `cross-build.sh`, `platform-build.sh`, `lint-integration.sh`, `release-verify.sh` and `verify-pr.sh`, on stub tools |
| `reap-stale-ci-stacks.sh` | CI only: removes this repository's stale CI stacks, containers and unleased images on the runner host |
| `trim-ci-caches.sh` | CI only: removes the largest unused CI cache volume while the total exceeds the cap; never fails the job |
| `spec-roadmap-check.py` | CI only: the Lint job's check that `docs/SPEC.md` and `ROADMAP.md` agree |
| `ci-affected.py`, `ci-budget.py`, `ci-free-disk.sh`, `ci-image-history.sh`, `ci-mask-lan.sh`, `apk-mirror.sh` | CI only, from the CI template: the pull request package selection and its audit; the `ci-budget.yml` measure; free a hosted runner's disk when it is short; fail on an image whose history or config carries a private address; mask the runner's internal hosts; fetch Alpine packages through a package cache when the build has one |

`build/ci/` holds what only a workflow runs: `release-tag.sh`, `forge-resolution.sh` and
`toolchain-trivy.sh` (copies the pinned trivy out of the toolchain image). It also holds `summary.sh`, which no
workflow runs: the CI Gate carries its own check inline, and a `buildgates` test runs the script.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `AGENT_GIT is unset` | Set it in `local.mk`; only a release needs it |
| `no 'dev' remote` | `git remote rename origin dev` |
| `local main (…) is not dev/main` | `git pull --ff-only dev main`, then retry |
| `tag … already exists on dev` | Versions only move forward; pick the next one |
| `curl`/`jq is required` | Install it; `make release-verify`, `make check-scripts` and `make licence-check` need `jq` too |
| `FORGE_* is unset` or refused | Set all three; the token and URL are checked for characters a token or URL does not carry |
| The unit suite fails at startup | The soft `RLIMIT_MEMLOCK` is below 2 MiB (or, with `CAP_IPC_LOCK`, the hard one) ([unit-test prerequisites](../../CONTRIBUTING.md#unit-test-prerequisites)) |
| `devcontainer: docker is required` | The devcontainer and integration targets need Docker; `make ci-fast` does not |
| CI Gate fails on a skipped job | A PR-tier job was skipped, or a full- or nightly-tier job in a run that selected its tier |
