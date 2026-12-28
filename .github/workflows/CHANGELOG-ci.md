# ci.yml changelog

The version history of `ci.yml`, newest first, from v1.88.0 back. It sits beside
the workflow, because GitHub refuses a workflow file larger than 500 KB. The
workflow's own header keeps the current version's entries and what a reader needs
to act: this repository's CUSTOMIZE notes, the module proxy rule and where the
template lives. The text of each entry is as it was in the header. A new version
adds its entry to the header, and the entries of the version before it move here.

```text
# v1.88.0: GitHub hands a runner any
# queued job whose labels it covers, so a merge queue unit ([bigdisk-docker,
# merge-queue]) took pull request and push jobs that asked only for
# bigdisk-docker, and merge_group jobs waited. With the repository variable
# CI_PR_RUNNER_LABEL set (`pr-tier`), `Balanced runner pool (ruling 1137)`
# appends it to each self-hosted list of a pull request and of a push to
# main: [self-hosted, linux, x64, bigdisk, pr-tier]. No merge queue unit
# carries that label. Unset or empty changes nothing: label the units first
# and set the variable after. A merge_group run, a
# hosted selection and the main-only lists never take it.
# testdata/runner-select-tests.py part P.
# v1.87.0: a push to main whose diff from the
# previous main commit (github.event.before) is documentation only, by
# DOCS_ONLY_PATTERN and the same file list a pull request uses, runs only the
# docs checks: preflight, and in Lint the SPEC and ROADMAP agreement and the
# releasability patterns. No toolchain image, build, test or integration job
# runs, and CI Gate counts those skips as passed (output docs_push). A
# previous commit that is missing or cannot be fetched, or an empty diff, runs
# everything, as before. signatures.yml v2.3, codeql.yml v1.4 and
# toolchain-image.yml v2.2 start no run on such a push, and
# release-on-push.yml tags no documentation-only commit. CUSTOMIZE: fips,
# tpm-swtpm and optee, which the template does not carry, skip on it too.
# testdata/ci-docs-push-tests.py.
# v1.86.3: a download-artifact step that fails or times out is retried once,
# ten minutes each try; only when the retry fails too does the job go on to
# the registry pull it already has (IMAGE_TAR is set only for a download that
# succeeded; a job that expected the handover and cannot take the image still
# fails). The job summary says which path the job took.
# testdata/ci-download-timeout-tests.py.
# v1.86.2: every actions/download-artifact step carries timeout-minutes: 10,
# so a stalled artifact download fails its step in ten minutes instead of
# holding the job to its ceiling. testdata/ci-download-timeout-tests.py.
# v1.86.1 (owner order 12-11, ruling 1959): one repository variable,
# CI_RUNNER_POOL, chooses where every movable job runs, with no workflow
# change: `hosted`, `self-hosted` or `balanced` (overflow both ways; a
# hosted backlog at CI_HOSTED_SHARE with the self-hosted pools under
# CI_SELF_HOSTED_BIGDISK and CI_SELF_HOSTED_BIGDISK_DOCKER now goes
# self-hosted, which v1.86.0 forbade). Any other value fails preflight, and
# under `balanced` so does a cap or share that is unset, 0 or not a whole
# number (no default of 150, no silent hosted run). Only `Balanced runner
# pool (ruling 1137)` changes. testdata/runner-select-tests.py T, V, C, W.
# v1.86.0 (owner ruling 1926: ONE template update with every optimisation,
# rolled out once; rulings 1906, 1910, 1914). Scoped pull-request CI, safe by
# construction, under the merge queue only: the merge_group run, a push to
# main and a schedule run test every package with the full tag set and never
# read a selection; a repository without the queue keeps every PR run full.
# (1) Component scope: CI_COMPONENTS (`name=regex`) and preflight's
# `components` and `go_paths`; a PR whose files are all docs or declared
# components skips image, integration-image and integration (CI Gate: `code`
# and `full` skips with the reason); a component go.mod or go.work points at
# locally is Go; the always-all set and CI_AFFECTED_ALL_PATTERN select every
# component; lint's component contract fails when a package embeds a
# component's file. (2) Affected-package selection (scripts/ci-affected.py
# v1): lint, image and integration-image list the module with `go list` in
# the toolchain image (one call per round, the union of the full, core and
# tested tag sets) and select the changed packages, their reverse
# dependencies and the packages whose tests import them; go.mod, go.sum,
# go.work, Makefiles, Dockerfiles, compose files, linters' configuration,
# .github/, scripts/, .devcontainer/, testdata, generated code, cgo, a Go
# file in no package, any other unplaced file, an unreadable diff, a failing
# go list or a Makefile without GO_TEST_PKGS / GO_LINT_PKGS select
# everything. A scoped PR runs `make lint GO_LINT_PKGS=...` (package
# selection, not --new-from-rev: a diff filter hides what a change does to
# unchanged lines) and `make test GO_TEST_PKGS=...`; the coverage threshold
# is the merge queue's. Repository variable CI_AFFECTED_SELECTION=off turns
# it off. (3) Build-tag scope: CI_CORE_TAGS, the core profile; a scoped PR
# adds each GO_BUILD_TAGS tag a //go:build line of a selected package names.
# (4) Integration shards by service: CI_IT_SHARDS; integration-image outputs
# it_shards, a repository's matrix reads it; no selected shard skips
# integration on the PR. (5) Proof: each selecting job annotates `ci-scope`;
# the merge queue proof (MQ_SCOPE_JOBS) never skips a job whose PR run was
# scoped. The schedule-only `affected-audit` job compares the day's failed
# merge_group runs and this nightly's full suite with the PR runs'
# selections and opens one issue per miss list ("ci: affected-package
# selection missed a failing test"). (6) Merge queue: `queue-sweep` cancels
# merge_group runs whose group was rebuilt or removed, never one whose CI
# Gate passed. (7) scripts/ci-free-disk.sh v1: hosted integration jobs free
# disk in the background, only when short. (8) ci-budget v1.3 reports the
# selection beside the critical path. (9) The template tests read
# repository data from .github/ci-template-data.json (testdata/ci_data.py):
# a port edits no test. (10) Runner pool (owner, 12-10): a hosted backlog
# keeps the run hosted, never the other way: GitHub raises the account's
# hosted limit only while hosted jobs wait, so a new run joins the hosted
# queue whenever hosted has a backlog and the Dells have none (v1.79 sent
# it to the Dells); CI_HOSTED_SHARE unset is 150, not 12 (the Infra
# Department's shares are 150 to 300; 12 capped a repository far below
# the fleet's use). Every self-hosted pool (bigdisk, bigdisk-docker)
# carries the merge-queue label, so CI_QUEUE_RUNNER_LABEL=merge-queue
# never asks for a label pair no runner has; unset, a queue job takes any
# unit of its pool. Carries every v1.85.x rule unchanged.
# testdata/ci-v186-tests.py, runner-select-tests.py (W).
# v1.85.3 (Tenant Agent security follow-up to go-quicbaas #3332: the
# devcontainer build took the runner's module cache as the GO_BUILD_PROXY
# build argument, which BuildKit records in the history of every RUN in its
# scope). (1) A proxy, mirror, registry or any other runner-provided address
# or credential reaches an image build only as a BuildKit secret or at run
# time, never as a build argument, ARG or ENV: `bp` stays a make argument,
# and the repository's Makefile hands GO_BUILD_PROXY to the build as the
# `goproxy` secret from a private temporary file (devcontainer.md §4, its
# reference fragment and test). (2) Every image a workflow lets leave the
# runner is checked first, on every runner kind: the six "Check the images
# carry no private address" steps drop the pool-only condition, and
# ci-image-cache.sh v8 checks before `save` (a hand-off artifact of a public
# repository is a publication) as before every push; ci-image-history.sh v2
# also fails on a runner-provided host name (the values ci-mask-lan.sh
# masks) and on a credential's shape. (3) in-toolchain-image.sh v8 seeds a
# nearly empty pr or mq cache volume (under 512 MiB and under a quarter of
# main's) from main's, not only an empty one. testdata/ci-v1853-tests.py.
# v1.85.2 (Tenant Agent order, rulings 1894, 1901, 1906, 1914; defects found
# porting v1.85.1 to seven repositories). (1) integration and soak carry
# `!cancelled()` and each need's success: without a status function Actions
# skipped them whenever the toolchain job skipped on a registry hit, a
# silently narrowed proof; publish-integration-image names every need too,
# and testdata/ci-v185-tests.py S1 holds the rule for every job. CI Gate's
# `once` class passes a skipped toolchain job only on a hit, a pool run, off
# github.com or a queue run whose consumers were all proven (once_skip_ok);
# a hosted miss that skipped it fails. (2) integration-image, and the
# integration and soak lease fallbacks, run `make docker-build-it` (the
# integration image alone, devcontainer.md §6), never `make docker-build`,
# which built a second toolchain image or other images. (3) The toolchain
# job's needs is a list. (4) The hosted Go cache key takes the content hash
# from `ci-image-cache.sh hash toolchain` (v7), so a `<hash>-pr` local tag
# restores main's entry. (5) Balanced runner pool: hosted first (ruling
# 1914); the Dells count as full when S2 plus this run's RUN_D
# bigdisk-docker jobs passes C2 or any self-hosted job of this repository is
# queued; a hosted backlog counts only at the hosted share (H >= HS); the
# v1.62 WAIT_LIMIT branch, now unreachable, is gone.
# (6) ci-image-cache.sh v7: publish retries a push ghcr.io refuses (the push
# that creates a new ci-it package) and fails with its own message, never
# `cfg: unbound variable`.
# (7) The host contract (trusted-firmware main red on ac91cb6d): a pull
# request pool mounts main/ and mq/ read-only, so a main, schedule or
# merge_group job placed there no longer fails the scope step; it writes a
# job-local cache under $RUNNER_TEMP, prints one ::notice::, and never
# touches another class's directory. Only a CI_CACHE_CLASS outside pr, mq
# and main fails (ci-v185-tests C4).
# CUSTOMIZE (go-enclave), v1.86.0 to v1.86.1: the selection step's
# CI_RUNNER_POOL switch and its suites came in early; this adds the header
# and comment text only, and every repository line is kept.
# v1.85.0 (Tenant Agent order, rulings 1894 and 1901: a go-quicbaas merge
# queue run started in the same minute as main's toolchain publish, so each
# of its 24 jobs missed ghcr.io and built the toolchain image, 5.8 minutes
# each; go-trusted-platform built its integration image twice per run). An
# image is built AT MOST ONCE per run, and normally not at all. (1) Preflight
# resolves main's toolchain tag for this content hash once, read-only
# (outputs toolchain_ref, toolchain_hit; packages: read). On a hit every job
# pulls that digest; on a miss the new `toolchain` job (GitHub-hosted, no
# packages permission) builds it once and hands it over as an artifact with
# its image id. lint, image and lint-gates need it and wait for it; a hosted
# job that cannot take the handover fails rather than build a second copy.
# A pool job builds from its host's cache (ruling 862). (2) The integration
# family: the new `integration-image` job resolves `ci-it:<hash>-main`, builds
# the image once on a miss and hands it to integration and soak; the image
# job no longer builds, names or leases it. (3) Trust classes, unchanged:
# every event class reads only `<hash>-main` (a pull request, a fork's too:
# the tag is keyed by the content hash of the inputs, so changed inputs miss
# and unchanged inputs get main's exact image); only a push or dispatch on
# main writes it: toolchain-image.yml, and the new publish-integration-image
# job, this workflow's one job with packages: write. (4) The ghcr.io tag is
# the content hash alone (ci-image-cache.sh v6: `make -s toolchain-hash`
# when defined), so trusted-firmware's `<hash>-pr` local tag reads
# `<hash>-main`. CI Gate needs toolchain (`once`) and integration-image
# (`code`, in MQ_PROOF_JOBS). (5) The cache trust split: CI_CACHE_CLASS is
# `main` (push, schedule), `mq` (merge_group, `pr` before) or `pr` in every
# docker job; in-toolchain-image.sh v7 seeds an empty pr or mq volume from
# main's read-only; a pool job scopes GOCACHE, GOMODCACHE and CI_HOST_CACHE
# to $CI_HOST_CACHE/<class>/; a main or mq job uses a held image tag only
# when it is main's published build (ci-image-cache.sh v6). (6) Ruling 1906,
# the hosted Go cache: lint, image and lint-gates restore the Go build, lint
# and module caches from the Actions cache in every event class and bind
# them into the toolchain container; only a run on main saves, one bounded
# entry per job class. testdata/ci-v185-tests.py holds the cases.
# v1.84.1 (Tenant Agent rollout order): SHELLCHECK 0.10.0 CLEAN. The hold
# step's `changereq= head=` (SC1007) is `changereq='' head=''`. Nothing else
# changes. Tests: testdata/workflow-shellcheck-tests.py.
# v1.84.0 (2026-12-09, Tenant Agent order, ruling 1894: pull request runs
# held most hosted slots while merge queue runs waited). Two path scopes, on
# a pull request under the merge queue (CI_MERGE_QUEUE `true`) only; the
# merge_group run, a push to main and a schedule run are unchanged and run
# every job. (1) The new CUSTOMIZE value CODE_PATTERN and preflight output
# `code_paths`: a pull request whose readable diff has no file matching it
# skips the `code` jobs (image, template-harness, the build-tag assertion,
# Integration, and a repository's own jobs that read code_paths) and runs
# the releasability test in the lint job, as a docs-only PR does; CI Gate
# reads those skips as passed. The default `.` matches every file, so a
# repository changes nothing until it narrows the value (go-quicbaas: eight
# of thirty pull request runs sampled were JavaScript lock-file bumps that
# ran the whole Go tier, about 275 job-minutes each). A grep error or an
# unreadable diff runs the jobs. (2) ci:full no longer turns the docs-only,
# lint-gates and code scopes off under the queue: the label selects the full
# tier for what the diff touches (go-xkms #2709, one docs plan file under
# ci:full, ran 472 job-minutes). Without the queue a ci:full PR keeps every
# scope off, as in v1.41, because its run is the last before main. A docs-only
# PR or one that misses CODE_PATTERN sets integration_paths false, so a
# ci:full PR's skipped Integration passes CI Gate as `full`.
# testdata/ci-v184-tests.py holds the cases.
# v1.83.1 (2026-12-09, Tenant Agent order 11:01Z: go-xkms merged nothing
# for nine hours because the reaper step hit its 15-minute timeout and
# failed CI Gate). Ships reap-stale-ci-stacks.sh v6: every docker call
# runs under REAP_CMD_TIMEOUT seconds (default 30) and the reaper starts
# nothing new, and stops waiting for the image lock, once REAP_BUDGET
# seconds (default 300) have passed. A container it cannot inspect in time
# is kept; it always exits 0. No workflow change: copy the reaper.
# v1.83.0 (2026-12-09, Tenant Agent order 05:35Z: runner capacity limits
# every merge; a pull request with a change request at its head runs
# nothing until a new head arrives). `Hold a pull request run` also reads
# the PR's reviews on github.com and holds the run when any reviewer's
# latest approve, change request or dismissal is a change request on this
# head. CI Gate reports it HELD as any other hold. A review read that fails
# holds nothing. Drafts and conflicting PRs were already held (v1.26,
# v1.67). testdata/hold-tests.py H12-H19 hold the cases.
# v1.82.0 (2026-12-09, Tenant Agent order 03:34Z: go-xkms merged nothing for
# three hours while 31 jobs queued on bigdisk and bigdisk-docker, and its
# merge queue runs waited behind pull request runs; three queue pools carry
# the `merge-queue` label and no job asked for it). On a merge_group run
# with CI_QUEUE_RUNNER_LABEL set and valid, `Balanced runner pool (ruling
# 1137)` now APPENDS the label to each self-hosted list it outputs and keeps
# the pool label: [self-hosted, linux, x64, bigdisk, merge-queue] and
# [self-hosted, linux, x64, bigdisk-docker, merge-queue]. v1.68 replaced the
# pool label with the queue label or `<label>-docker`, which no runner
# carried. Every other event is unchanged, as is a hosted selection. The
# label stays a per-repository switch (unset or empty: unchanged). The
# Infra Department sets it in a repository once that repository has
# runners carrying both labels, because a job asking for a label no runner
# carries waits for ever. A pull request job can still take a queue runner
# that carries bigdisk or bigdisk-docker. Only queue jobs are limited to
# those runners. testdata/runner-select-tests.py part Q holds the cases.
# v1.81.1 (2026-12-04, Tenant Agent order 19:35Z, defect fix found on
# trusted-firmware #1388, #1400 and #1402): ci.yml's pull_request trigger
# never takes `labeled` or `unlabeled`, and CI Gate's `name:` is the literal
# `CI Gate`, never an expression. trusted-firmware kept v1.70's `unlabeled`
# customization (the type, an `unlabeled` clause in the preflight,
# Signatures and CI Gate `if:`s and the concurrency group, and the gate
# named `CI Gate` or `CI Gate (not run)` by an expression). Removing any
# label but needs-owner started a run that skipped every job; a skipped job
# never evaluates its name expression, so the newest run on the head carried
# no `CI Gate` check and the merge queue said "Required status check CI Gate
# is expected". A held run restarts by a re-run (v1.67 (1)). The template's
# workflow text is unchanged; testdata/ci-trigger-gate-name-tests.py now
# refuses either form, in the template and, given a path, in a
# repository's own ci.yml.
# v1.81 (2026-12-04, Tenant Agent order 12:40Z): (1) govulncheck returns to
# the lint job on a pull request whose diff changes a go.mod or go.sum (the
# v1.74 step, restored): step `govulncheck (go.mod or go.sum changed,
# v1.81)`, on a pull_request run when preflight's `gomod` is true (a diff
# that cannot be read counts as a change), with the network
# (IN_IMAGE_NETWORK=bridge) for the vulnerability database. A finding exits
# non-zero and fails the lint job, so CI Gate. Every other pull request
# skips it and stays hermetic; the nightly scans.yml still covers main.
# (2) A failed scheduled run is never silent: the new job `failure-issue`
# (after CI Gate, not in it; it needs every job, `if: always()`) calls
# failure-issue.yml v1 (ships beside this file) on every schedule run on
# github.com. A failed run opens or updates the workflow's ONE issue,
# `[failure-issue] CI failed on main`, listing the failed jobs, labelled
# `main-fix` and `task:ready`, on the milestone "Dev complete" (without it,
# and saying so, where it does not exist); the next green schedule run
# closes it. It uses this run's GITHUB_TOKEN (`issues: write` on that job
# only). nightly.yml v1.14, fuzz.yml v3, codeql.yml v1.1 and
# toolchain-image.yml v2 take the same job. It never runs on pull_request
# or merge_group.
# (3) cancel-in-progress is an expression, true on a pull request only:
# false on a push, on merge_group and on schedule. A superseded pull
# request run is still cancelled (its group is its ref, refs/pull/<n>/merge);
# a push to main, a queue run or a schedule run is never cancelled even if a
# second run joins its group (a cancelled schedule run would open no failure
# issue). code-review.yml v5.14.9 and signatures.yml v2 do the same;
# docs-ci.yml v7 gets a group; the new pr-closed.yml v1 cancels a closed
# pull request's queued and running pull_request runs and code-review runs
# of that pull request only. testdata/ci-v181-tests.py holds the cases.
# v1.80 (2026-12-03): security scanning leaves
# the pull request pipeline, and the merge queue stops repeating it.
# (1) The lint job no longer runs `make gosec` (v1.42) or the v1.74
# govulncheck step; it is `Lint [lint, build tags]`. gosec, govulncheck,
# go mod verify, trivy fs and trivy image run nightly on main in
# scans.yml (scans-template v1.1, called by nightly.yml v1.13), which fails
# on a finding and opens or comments on one issue labelled `security`. trivy and CodeQL were already
# off the PR (nightly.yml, codeql.yml); the toolchain image publish keeps
# its trivy gate. preflight still exports `gomod` for a repository's own use.
# (2) The new job `gitleaks` scans the pull request's diff only (the commits
# it adds; on a merge_group run the queue's base to head) with a pinned
# gitleaks release whose SHA-256 is checked, on a hosted runner. CI Gate
# requires it on pull_request and merge_group (check class `diff`).
# (3) Merge queue proof: on a pull_request run preflight records the tree
# it tests (`::notice title=tested-tree::`). On a merge_group run whose
# head ref names one pull request, preflight reads that PR's successful
# pull_request runs of this workflow and, when one recorded this very tree
# and has a green CI Gate, lists in `mq_skip` each of lint, image,
# lint-gates, template-harness, integration and gitleaks that succeeded
# there. Those jobs skip and CI Gate passes them on that run's result
# (`mq_proof`). The tree holds the workflow too, so the proving run ran the
# same jobs on the same files. A different tree (main moved, a group of two
# or more PRs) or any read that fails leaves `mq_skip` empty: every job runs.
# Integration, which a PR run skips unless labelled ci:full, still runs in
# the queue. preflight gets `checks: read` to read the annotation.
# (4) Unit, race and coverage stay one run: `make coverage` (-race and the
# threshold, v1.23). A repository's CUSTOMIZE unit, race or coverage jobs
# fold into it when they cover the same packages and tags. CUSTOMIZE
# (go-enclave): the sharded `coverage` matrix job is that one run, split
# by package; it stays, with its CI Gate lines.
# v1.79 (2026-12-03, Tenant Agent order 05:45Z, owner: both pools full):
# two-way overflow in `Balanced runner pool (ruling 1137)`, ahead of every
# other choice, for a public repository on a pull request, a push to main
# or a merge queue run that balances. A backlog is a queued job of this
# repository that has waited more than OW (90 s): HW for hosted, W1/W2 for
# bigdisk/bigdisk-docker. Self-hosted backlogged and hosted not: the run
# goes hosted, whatever CI_HOSTED_SHARE says, because a hosted job that
# does not queue shows the account's hosted pool has room. Hosted
# backlogged and self-hosted not (and under C1 and C2): the run goes
# self-hosted. Both or neither backlogged: the v1.62 choice, unchanged. The
# per-repository shares stop capping a run while the other pool is
# backlogged, so no per-tick retarget of the variables is needed. A private
# repository keeps the v1.62 choice (no hosted spend). Jobs already queued
# keep their label; the rule places each new run. testdata/runner-select-tests.py
# part W holds the cases.
# v1.78 (2026-12-03, DS-11247, Tenant Agent order 04:47Z): the template's
# harness scripts (testdata/*-tests.py, run through the repository's Go
# wrappers) get a job of their own, `template-harness`, on a hosted
# ubuntu-latest runner with python3. The toolchain image has no python3 and
# gets none, so inside it every wrapper skipped and no CI run executed the
# scripts. The job installs Go from go.mod with actions/setup-go and runs
# `go test -count=1 -v` with the new CUSTOMIZE value TEMPLATE_HARNESS_TEST
# (the wrapper package and -run pattern; `none` when the repository has no
# wrapper; empty fails) and with CI_REQUIRE_PYTHON3=1. Under that flag a
# wrapper that finds no python3 fails instead of skipping (t.Fatalf in place
# of t.Skipf; README.md, "Template harness wrappers"). The job also fails
# when python3 is missing on the runner, when the output still reports a
# python3 skip (a wrapper that does not read the flag yet), and when the
# pattern matched no test. It runs where the image job runs (verdict `run`,
# not docs-only) and CI Gate checks it as `code`. The other jobs still run
# the wrappers in the toolchain image, where they skip as before, so nothing
# runs twice. testdata/template-harness-tests.py holds the cases. A
# repository adopts v1.78 in one CI-file PR that sets TEMPLATE_HARNESS_TEST
# and makes its wrappers read CI_REQUIRE_PYTHON3.
# v1.77 (2026-12-02, owner order 21:45Z via the Tenant Agent at 21:51Z): the
# toolchain image cache on github.com, with no new credential. The new
# workflow toolchain-image.yml (v1, ships beside this file) runs on a push to
# main and a dispatch on main only: it builds the toolchain image once per
# content hash and pushes it to ghcr.io under the repository,
# ghcr.io/<owner>/<repo>/toolchain:<hash>-main, with the workflow GITHUB_TOKEN
# (packages: write on that job alone). Here, the lint, image and lint-gates
# jobs take `packages: read`, and their pull step (scripts/ci-image-cache.sh
# v5) resolves that tag to its digest and pulls the image BY DIGEST; on a hit
# the toolchain build step does not run (lint, lint-gates) or builds the
# integration image alone (image). A miss (a pull request that changes a
# toolchain input, an unreachable registry, a fork run without the token)
# prints a notice and builds as before, so no job goes red on the cache.
# publish-images runs on a Gitea forge only now; on github.com it has no
# work. A repository adopts v1.77 in one CI-file PR that also takes
# toolchain-image.yml v1 and ci-image-cache.sh v5.
# v1.76 (2026-12-02, Tenant Agent order 17:34Z, item 412): (a) the ci:full
# label on a pull request runs the Integration job only when a changed file
# matches the new CUSTOMIZE pattern INTEGRATION_PATTERN. Preflight's
# changed-files step sets the output `integration_paths`: false only on a
# ci:full pull_request run whose diff was read, was not empty and has no
# file matching the pattern; true on every other event and on any doubt, so
# the merge_group run is always the full tier. The default pattern `.`
# matches every file, so a repository that does not narrow it behaves as
# v1.70. CI Gate reads a skipped `full` job on a pull request as passed when
# `integration_paths` is false. (b) preflight runs on ubuntu-latest on every
# event; the v1.65/v1.66 CI_RUNNER_POOL=balanced placement and the
# CI_PREFLIGHT_RUNS_ON fallback are withdrawn from preflight. The
# `Runner labels (ruling 633)` lint is unchanged. testdata/merge-queue-tests.py
# M7, M8 and M24 hold the cases.
# v1.75 (Tenant Agent order 2026-12-02 17:34Z, item 411, ruling 1744): the
# template's self-tests run in the handbook's CI, not in every repository's
# preflight. preflight's `Runner labels (ruling 633)` step lints every
# .github/workflows file; the template's own workflows are already linted by
# testdata/runner-labels-tests.py part A in the handbook's Docs Gate. It now
# runs on a pull_request run only when the diff changes a file under
# .github/workflows/ (preflight's diff step, moved before it, outputs
# `workflows`), and on every other event as before; a diff that cannot be read
# runs it. The handbook's Docs Gate also runs ci-gate-cancel-tests.py,
# concurrency-group-tests.py and job-output-handoff-tests.py, which no CI ran.
# v1.73 (2026-12-02, Tenant Agent order 17:34Z, item 408; ruling 1744):
# under the merge queue (repository variable CI_MERGE_QUEUE `true`) CI Gate
# skips a draft pull request's run instead of reporting it: the job's `if:`
# is false when preflight succeeded and held a pull_request run for a reason
# that starts `draft`. No CI Gate job runs, so a draft takes no runner for
# its gate. The ruleset requires the merge queue and CI Gate; a draft cannot
# be queued, and the queue's merge_group run is never held, so main is still
# guarded by a gate that ran. Marking the PR ready starts its own run
# (`ready_for_review`). With no merge queue a draft still fails CI Gate as in
# v1.70, because a skipped required check counts as passed. A held run that
# is not a draft (a conflict, needs-owner) is unchanged. automerge v13.7
# needs no change: a draft's run has no `Report a held run (v1.70)` step, so
# it is not restarted, and the run that marking it ready starts is the
# head's own. testdata/ci-gate-cancel-tests.py G18-G21 hold the cases.
# v1.72 (2026-12-02, ruling 1744 item 405, Tenant Agent order 17:34Z): a
# push to main on github.com skips its test jobs when a green merge_group
# run exists for the same commit. The schedule
# guard's v1.30 tree proof was forge-only; on github.com it now reads this
# workflow's successful merge_group runs on the push's SHA (the merge queue
# moves main to the commit its run tested) and takes the newest whose CI
# Gate and Integration jobs all succeeded. Verdict `proven` skips lint,
# image, lint-gates, integration and soak, and CI Gate passes on the skips
# as before. Any read that fails, or no such run, leaves `run`: the full
# tier runs (fail open). The nightly full run is the existing schedule
# (`0 4 * * *`), which is never proven, so main's full tier still runs
# every night. testdata/main-proof-tests.py P1-P11 run the guard.
# v1.70 (2026-12-01, the Codex review of go-xkms PR #2518, P1 on v1.67's
# CI Gate): a held run passed CI Gate whatever CI_MERGE_QUEUE said, so where
# main requires no merge queue an approved PR carrying a hold could merge
# with no job run. CI Gate's held branch is now its own first step, `Report
# a held run (v1.70)`, on a pull_request run whose preflight succeeded with
# verdict `held`: it prints `HELD <reason>` and passes only when the
# repository variable CI_MERGE_QUEUE is `true` (the queue's merge_group run,
# never held, guards main); otherwise it prints the hold and fails, and
# CI Gate stays not-success until a run that is not held. `Fail closed on
# any non-success` runs only when that step skipped, and no longer reads a
# held verdict. The step's name is what automerge v13.6 reads, through the
# jobs API, to know a run was held (a held gate may now be a failure). Ships
# with automerge v13.6, which also restarts a held run whose hold cleared
# while it was queued or running. testdata/hold-tests.py C1-C8 and
# testdata/ci-gate-cancel-tests.py G13-G17 hold the cases.
# v1.69 (2026-12-01, the Tenant Agent's order at 22:13Z; the owner abolished
# do-not-finish and needs-coordinator): the hold step's HOLD_LABELS is
# needs-owner only. A draft or a conflicting PR is still held. Ships with
# automerge v13.5. testdata/hold-tests.py runs the hold step (against a
# fake PR read), the guard and CI Gate's HELD branch under bash (H, V, E, C).
# v1.68 (2026-12-01, the Infra Department's report in dept-software 772 at
# 20:15Z on v1.67 item (5)): (1) a push to main whose list was main-only or
# main-only-docker plus the queue label matched no runner, because no runner
# carries both labels; (2) appending kept bigdisk(-docker) in a queue job's
# list, so pull request jobs could still take the queue units, which carry
# bigdisk(-docker) too. `Balanced runner pool (ruling 1137)` now, on a
# merge_group run with CI_QUEUE_RUNNER_LABEL set and valid, REPLACES each
# self-hosted list it outputs: a host-Docker list (bigdisk-docker) becomes
# [self-hosted, linux, x64, <label>-docker] and every other self-hosted list
# [self-hosted, linux, x64, <label>]. With `merge-queue`, a queue job asks for
# exactly merge-queue or merge-queue-docker, which the Infra Department puts
# only on the queue units, and Integration takes the -docker list through
# runner_docker. A push to main no longer takes the queue label: its lists
# are v1.66's (the main-only labels via CI_MAIN_RUNNER_LABEL and
# CI_MAIN_RUNNER_LABEL_DOCKER, or the pool). Unset or empty changes nothing;
# an invalid value changes nothing, with a ::warning; a pull request, a
# hosted selection and preflight's own runs-on are unchanged. The ::notice
# names both labels. testdata/runner-select-tests.py part Q holds the cases.
# v1.67 (2026-12-01, the Tenant Agent's order at 18:17Z: 144 queued jobs on
# the runners, and merge queue builds waiting behind pull request jobs):
# (1) Held runs. Preflight's first step, `Hold a pull request run (v1.67)`,
# ends a pull_request run early when the PR is a draft, conflicts with its
# base (mergeable_state `dirty`) or carries needs-owner (v1.69: the only
# hold label). On github.com it reads the live PR from the
# API (labels, draft, mergeable_state; `unknown` is read again, and an
# unreadable reply holds nothing), elsewhere the event payload. The guard's
# verdict is then `held`: every later preflight step and every other job
# skips, and CI Gate prints `HELD <reason>` and passes, so a held PR shows
# no failure. preflight no longer skips on a draft (v1.26) so that a draft
# gets its `held` verdict. A repository's CUSTOMIZE preflight steps take
# the same `if:` on steps.guard.outputs.verdict != 'held'. The run starts
# again on ready_for_review and synchronize (both already types), and when
# a hold label is removed:
# automerge v13.4's `Restart a held CI run` job re-runs the held run, whose
# hold step then reads the live PR. `unlabeled` is not a ci.yml type: every
# label removal (task:*, code-review) would start a run that cancels the
# PR's run in progress and posts a CI Gate over it (the v1.25.4 reason).
# merge_group, push, schedule and workflow_dispatch runs are never held.
# (2) Tier split; replaces owner ruling 742 (2) (v1.41, the full tier on
# every PR) by the Tenant Agent's order 2026-12-01 18:17Z. A pull_request
# run is the fast tier: CI_FULL_TIER is false on it unless the PR is
# labelled ci:full, so the integration job (which repeats the expression)
# skips and CI Gate reads it as `full`. The merge_group (queue) run, a push
# to main, a schedule run and a dispatch on main or ci/deps-bump are the
# full tier, as before. A repository whose CUSTOMIZE jobs copy CI_FULL_TIER's
# expression takes the new expression in its adopting PR.
# (3) automerge v13.4: when the repository variable CI_MERGE_QUEUE is
# `true`, update_branch merges nothing into a PR (go-xkms, 14:43Z: 57 PRs
# updated in two minutes); the queue builds each entry on the current base.
# (4) CI Gate: when CI_MERGE_QUEUE is `true`, a pull_request run's gate
# takes !cancelled() in place of always(), so a cancelled PR run posts no
# gate and leaves nothing waiting; the merge_group run, the one that guards
# main, keeps always(). Without CI_MERGE_QUEUE a pull request keeps
# always(), as in v1.53. testdata/merge-queue-tests.py M15-M22 and
# testdata/ci-gate-cancel-tests.py G10-G15 hold the cases. A repository
# adopts v1.67 in one CI-file PR with automerge v13.4, and sets the
# repository variable CI_MERGE_QUEUE to `true` where main requires the queue.
# (5) Queue runner label (replaced by v1.68: the queue label replaces the
# pool label on merge_group only; push to main never takes it).
# As shipped in v1.67 (the Tenant Agent's order at 19:03Z, Infra's ask in
# dept-software 772: a repository runner takes the oldest matching job, so
# merge_group and push-to-main jobs waited behind older pull request jobs).
# On a merge_group run or a push to main, `Balanced runner pool (ruling
# 1137)` adds the repository variable CI_QUEUE_RUNNER_LABEL (the Infra
# Department uses `merge-queue`) to every self-hosted list it outputs:
# `runner` and `runner_docker`, so every job that reads them, Integration's
# bigdisk-docker included, and the v1.63 main-only lists. A ::notice names
# the label. Unset or empty adds nothing, as in v1.66: a label no runner
# carries yet would leave the jobs waiting for ever. A value that does not
# match ^[a-z0-9][a-z0-9-]{0,38}$ adds nothing, with a ::warning. A pull
# request never takes it, and a hosted selection is unchanged. Preflight's
# own runs-on is unchanged: v1.66 removed every variable value from it.
# testdata/runner-select-tests.py part Q holds the cases.
# v1.66 (2026-12-01, the Tenant Agent's order at 13:43Z, handbook issue 172,
# Codex round 2 on go-trusted-platform 2585; the #150 defect): under
# CI_RUNNER_POOL=balanced, preflight no longer takes the main-only label. A
# push to main on github.com with CI_MAIN_RUNNER_LABEL and
# CI_MAIN_RUNNER_LABEL_DOCKER both non-empty runs preflight on
# ubuntu-latest, a known runner that no pull request job shares. v1.63-v1.65
# spliced the raw CI_MAIN_RUNNER_LABEL into preflight's runs-on before
# `Balanced runner pool (ruling 1137)`, which runs inside preflight, checked
# it against ^[a-z0-9][a-z0-9-]{0,38}$: an invalid value made preflight wait
# for a runner that does not exist, add labels, or fail fromJSON. Preflight's
# runs-on now tests only that both are non-empty and never reads the value.
# The selection step still validates both, and the later jobs still take the
# main-only runners through its outputs. Every other case is v1.65's
# (bigdisk or CI_PREFLIGHT_RUNS_ON for a same-repository pull request and a
# push to main without the main labels; ubuntu-latest for a fork's pull
# request and every other event, and on every event without
# `balanced`). testdata/runner-labels-tests.py parts J2 and L and
# testdata/merge-queue-tests.py M7 hold the cases.
# Also v1.66 (owner item 393 a, DS-11028): under `balanced`, a merge_group
# run is placed like a trusted same-repository pull request, in preflight's
# runs-on (bigdisk or CI_PREFLIGHT_RUNS_ON) and in `Balanced runner pool
# (ruling 1137)` (the balance, on its refs/heads/gh-readonly-queue/* ref).
# A queue entry is never a fork head. A fork's pull request and every other
# non-PR event stay hosted, and without `balanced` merge_group is hosted as
# in v1.64. testdata/runner-select-tests.py V6, V8 and V9 hold the cases.
# v1.65 (2026-12-01, the Tenant Agent's order at 04:54Z, handbook issue #159,
# the v1.64 defect: a balanced repository's preflight waited in the hosted
# queue): when the repository variable CI_RUNNER_POOL is `balanced`,
# preflight takes the v1.63 runs-on expression exactly: the main-only label
# on a push to main when CI_MAIN_RUNNER_LABEL and CI_MAIN_RUNNER_LABEL_DOCKER
# are set, otherwise bigdisk, or CI_PREFLIGHT_RUNS_ON (read again), for a
# push to main and a same-repository pull request. merge_group and every
# other event stay ubuntu-latest. Without `balanced`, preflight is
# ubuntu-latest on every event, as in v1.64. The Runner labels lint
# evaluates preflight in each state with the pool unset and balanced, and a
# runs-on that reads CI_RUNNER_POOL anywhere but beside CI_PREFLIGHT_RUNS_ON
# in preflight fails (c). testdata/runner-labels-tests.py part L and
# testdata/merge-queue-tests.py M7/M8 hold the cases.
# v1.64 (2026-12-01, owner direction relayed by the Tenant Agent: merge
# queues, and every CI job on GitHub-hosted runners): (a) a `merge_group`
# trigger (types: checks_requested), so the ruleset rule "Require merge
# queue" can be switched on. A merge_group run is the full pull request gate
# set on the queue ref (refs/heads/gh-readonly-queue/main/...): CI_FULL_TIER
# is true, docs_only is false (no pull_request diff), Row skips as `pull`
# and CI Gate reports on the queue commit. Its concurrency group is that
# ref, unique per queue entry, so one queue run never cancels another; CI
# Gate runs on always() under merge_group as under pull_request, so a
# cancelled queue run posts a failing gate, never a skip the queue could
# read as passed. A merge_group run is never a fork head: the runner
# selection takes the hosted default for it. (b) Hosted by default: on
# github.com preflight runs on ubuntu-latest, and `Balanced runner pool
# (ruling 1137)` outputs the hosted default for every event with a
# ::notice, unless the repository variable CI_RUNNER_POOL is `balanced`,
# which restores the v1.63 selection (the self-hosted balance and the
# main-only labels) unchanged. CI_PREFLIGHT_RUNS_ON is no longer read (v1.65
# reads it again under `balanced`). A job
# that needs AMD SEV or board, debugger or other hardware keeps its own
# runs-on with `# self-hosted: hardware: <reason>` (ruling 999). The release
# job is unchanged. testdata/merge-queue-tests.py holds the cases.
# v1.63 (2026-11-28, the Tenant Agent's order at 02:48Z): a push to main no
# longer queues behind pull request runs on the self-hosted pools. Two
# repository variables name main-only runner labels:
# CI_MAIN_RUNNER_LABEL (the non-docker class) and
# CI_MAIN_RUNNER_LABEL_DOCKER (the docker class). The Infra Department sets
# both and registers the runner units that carry them. When both are set
# and match ^[a-z0-9][a-z0-9-]{0,38}$, a push to refs/heads/main on
# github.com runs preflight on [self-hosted, linux, x64,
# CI_MAIN_RUNNER_LABEL], and `Balanced runner pool (ruling 1137)` makes no
# API call and outputs that list as `runner` and the CI_MAIN_RUNNER_LABEL_DOCKER
# list as `runner_docker`, with a ::notice. Either unset or empty gives the
# v1.62 behaviour; an invalid non-empty value gives the v1.62 behaviour and a
# ::warning naming it. Preflight's runs-on expression cannot check the
# pattern, so it tests only that both are non-empty. Pull requests, other
# events and the release job do not change. A runner unit that carries a
# main label must not also carry bigdisk or bigdisk-docker, or pull request
# jobs can take it. `Runner labels (ruling 633)` accepts the main label in
# ci.yml's preflight on a push to main only. testdata/runner-select-tests.py
# part F and testdata/runner-labels-tests.py part K hold the cases. Adopt as
# a ci.yml-only bump that keeps the CUSTOMIZE blocks.
# v1.62 (2026-11-27, Tenant Agent ruling at 13:41Z, pool overflow under
# ruling 1137): in `Balanced runner pool (ruling 1137)`, when this
# repository's oldest queued self-hosted job of either label (bigdisk,
# bigdisk-docker) has waited more than WAIT_LIMIT (600 s) and the hosted
# pool has a free slot (H < CI_HOSTED_SHARE), the run goes hosted with a
# ::notice naming the label and the wait. Public repositories only
# (github.event.repository.private is false), so it adds no hosted spend;
# a private repository keeps the v1.60 choice. A wait at the limit is a
# tie and stays self-hosted, as does a full hosted pool. The units are
# shared across repositories, so a repository whose own counts sit under
# its limits can still queue behind the others: 39 bigdisk-docker jobs
# waited at 12:58Z while hosted ran 8 of 40. testdata/runner-select-tests.py
# part O holds the cases.
# v1.61 (2026-11-27, the Tenant Agent's 11:34Z order, item 2): a push to
# main is its own concurrency group, `main-push-{sha}`, so a merge never
# cancels the main run in progress and every main commit gets an
# Integration verdict (go-trusted-platform had none since 2dc1543 and
# trusted-firmware none since 4fadc869, each newer push cancelling the
# older run). This supersedes v1.53's `main-{event}` for push only; a
# workflow_dispatch run on main keeps `main-workflow_dispatch`, a schedule
# run keeps `schedule-{repository}` and a pull request keeps its ref's
# group, where a newer push still cancels the older run. cancel-in-progress
# stays a literal `true`. Adopt as a ci.yml-only bump that keeps the
# CUSTOMIZE blocks.
# v1.54 (2026-11-22, Tenant Agent ruling 1137, owner order: the Dells and
# the AMD SEV host are always used for CI, and nothing sits idle): the
# preflight step `Balanced runner pool (ruling 1137)` replaces the hosted
# first rule of rulings 999 and 1024 (v1.46 to v1.53, `Hosted or overflow
# runner (ruling 1024)`) with balancing. It counts this repository's jobs,
# in progress plus queued, from one listing: H on hosted runners, S1 on
# bigdisk (not bigdisk-docker) and S2 on bigdisk-docker. The limits are
# repository variables set by the Infra Department, each a plain decimal
# integer: CI_HOSTED_SHARE (HS, its share of the account's 40 hosted
# runners; unset, 0 or not a number gives a ::warning and 12),
# CI_SELF_HOSTED_BIGDISK (C1) and CI_SELF_HOSTED_BIGDISK_DOCKER (C2), the
# self-hosted units of each label (either unset, 0 or not a number sends
# the run hosted with a ::warning: both are needed to place a run on the
# Dells). Hosted use is H/HS; self-hosted use is the larger of S1/C1 and
# S2/C2. The pool with the lower use wins, compared by cross-multiplication
# in whole numbers, and a tie goes self-hosted; a full pool (H >= HS, or
# S1 >= C1 or S2 >= C2) sends the run to the other; with both full, the run
# takes the pool with fewer queued jobs (bigdisk and bigdisk-docker
# together), and a tie goes self-hosted. The self-hosted units are shared across
# repositories, so C1 and C2 can overstate this repository's free room;
# counting its queued self-hosted jobs corrects for that: when the units
# are busy elsewhere its jobs queue, its self-hosted use rises, and its
# runs go hosted. The grace period, HOSTED_JOBS_PER_REPO and
# HOSTED_QUEUE_GRACE_SECONDS are removed. Unchanged: a fork's head takes the
# hosted default with a ::notice and no call (v1.52), off github.com there
# is no selection, the token reaches curl from a file descriptor, and a
# reply that is not 200 or a listing short of its total sends the run
# hosted with a ::warning. Every workflow that reads the outputs `runner`
# and `runner_docker` takes the same decision. testdata/runner-select-tests.py
# holds the cases. Adopt as a ci.yml-only bump that keeps the CUSTOMIZE
# blocks; CI configuration rolls out at once (ruling 443).
# v1.53 (2026-11-21, Tenant Agent ruling 1087, owner order: remove the
# bottlenecks): main has one concurrency group per event again, `main-{event}`,
# so a newer push to main cancels the older main run still queued or in
# progress, and the newest run validates every merge under it. This
# supersedes v1.26.2's `main-{event}-{sha}` (ruling 145): with hosted
# concurrency at 20 jobs on the Free plan, nothing cancelled a superseded
# main run, and trusted-firmware had 40 main runs queued ahead of PR work.
# A schedule run keeps `schedule-{repository}` and a workflow_dispatch run
# keeps `main-workflow_dispatch`, so neither shares a group with a push run.
# v1.53 also (Tenant Agent on trusted-firmware #821): (0) `Runner labels
# (ruling 633)` lets code-review.yml's API-only jobs take exactly
# [self-hosted, linux, x64, bigdisk] for a same-repository head under a PR
# event, so the Review scope job no longer waits behind the hosted queue
# (code-review.yml v5.12.12); a fork's head still takes a standard image
# (testdata/runner-labels-tests.py part I). (1) CI Gate runs on
# !cancelled() off pull_request, so a main run cancelled by a newer push
# posts a skipped gate, not a failed one; a pull request keeps always(), as
# a skipped required check counts as passed (testdata/ci-gate-cancel-tests.py).
# (2) main-green for a release or an alpha tag is a ci.yml run for the exact
# commit to be tagged, completed with conclusion success: a push run, or,
# when the newest push runs were cancelled by later pushes, a
# workflow_dispatch run on main (group main-workflow_dispatch, which no push
# cancels); the tag goes on that run's head_sha. A red, cancelled or missing
# main run never stops a pull request's merge (local-software-factory.md
# steps 11 and 12). (3) preflight takes the Dells' bigdisk pool while
# CI_PREFLIGHT_RUNS_ON is unset; the Infra Department sets it to
# `"ubuntu-latest"` on every repository when that pool has no online runner
# for 10 minutes, and unsets it when the pool is back (devops.md). (4)
# ci-mask-lan.sh masks internal host names as well as private addresses, and
# no comment names an internal repository.
# cancel-in-progress stays a literal `true`. Only the group changes. Adopt as
# a ci.yml-only PR that keeps the CUSTOMIZE blocks, together with v1.52's
# runner selection (internal pull requests run on our runners), separately
# from code-review.yml.
# v1.52 (2026-11-21, Tenant Agent order, defect fix): a fork's pull request
# under pull_request reached a self-hosted runner. preflight's runs-on had
# no fork check, so on github.com it took the Dells' bigdisk pool for a
# fork's head, and `Hosted or overflow runner (ruling 1024)` could overflow
# every other job of that run to the Dells. A pull request whose head
# repository is not this repository, a deleted fork included, now runs
# every job on ubuntu-latest: preflight's runs-on adds the clause
# `(!startsWith(github.event_name, 'pull_request') ||
# github.event.pull_request.head.repo.full_name == github.repository)`
# before the variable, so a fork takes `ubuntu-latest` whatever
# CI_PREFLIGHT_RUNS_ON holds, and the selection step outputs the hosted
# default for a fork's head with a ::notice and no API call. `Runner labels
# (ruling 633)` gives a fork's head under pull_request, as under
# pull_request_target since v1.51, no unset-variable exemption, and reads
# the selection outputs for it at their hosted default, as the step emits.
# Same-repository pull requests, pushes and Gitea are unchanged.
# testdata/runner-labels-tests.py part H and testdata/runner-select-tests.py
# part E hold the cases. Adopt as a one-file bump that keeps the CUSTOMIZE
# blocks.
# v1.51 (2026-11-21, ruling 633 hardening): `Runner labels (ruling 633)`
# also checks every runs-on under pull_request_target, same-repository and
# fork. code-review.yml and signatures.yml run on that base-defined event, so
# a runs-on that picks a self-hosted label only there was never read. In a
# workflow with that trigger a fork's head gets no overflow and no
# unset-variable exemption: a fork never reaches a self-hosted runner, and
# its finding says so. testdata/runner-labels-tests.py part G holds the
# cases. No other change.
# v1.50 (2026-11-21, rulings 999/1024 "hosted first with overflow to the
# Dells", defect fix): the overflow never fired under load. The Actions
# API's runs?status=queued listing returns fewer items than its total_count
# while runs change state (go-trusted-platform preflights 01:15Z-01:40Z on
# 11-21: "61 of 62 entries", "57 of 59"; go-quicbaas 02:23Z: "30 of 31"),
# and `Hosted or overflow runner (ruling 1024)` treated every short list as
# an unread count and picked hosted, so the longer the hosted queue, the
# surer the hosted pick. A short list is now a lower bound: the counts can
# only be under, never over, so a lower bound at or past
# HOSTED_JOBS_PER_REPO, or a hosted job of another run queued past the
# grace in it, overflows as before. A short list that does not reach either
# trigger still picks hosted with a ::warning naming the shortfall. A reply
# that is not 200, a missing total_count or list, a threshold that is not a
# number, and more than 1000 entries still pick hosted with a warning.
# testdata/runner-select-tests.py C4 and B7 hold the cases. Adopt as a
# one-file bump that keeps the CUSTOMIZE blocks.
# v1.49 (2026-11-20, Tenant Agent ruling 1047 (3) and (2), CI priority 1,
# defect fix): the preflight job ran on ubuntu-latest on github.com, about
# ten seconds of work, and with the 40 hosted runners full and about 320
# jobs queued it waited up to an hour; every other job needs it, so the
# self-hosted jobs waited behind it. v1.48's runner choice runs inside
# preflight and cannot help it, since runs-on is read before any job runs.
# On github.com preflight's runs-on is now
# `fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '["self-hosted","linux","x64","bigdisk"]')`:
# the Dells' bigdisk pool, which the overflow already uses. The repository
# variable CI_PREFLIGHT_RUNS_ON, runs-on JSON, is the fallback switch: Fleet
# Ops sets it to `"ubuntu-latest"` (quotes included; a value that is not
# JSON fails the run) while the Dells are down. Off github.com it keeps
# `ubuntu-latest`, the forge label, as before. preflight sets up no Go and
# touches no Actions cache (v1.36), builds nothing and prints no runner
# address (v1.44, v1.45), and checks out with persist-credentials false; its
# steps read the PR's tree as text and run none of it. The schedule guard's
# AGENT_TOKEN is now passed off github.com only: on github.com the guard
# never read it (no schedule check, no tree proof there), so the secret no
# longer reaches the Dells' runner. `Runner labels (ruling 633)` checks
# preflight's runs-on, and only that job's, with the variable unset (exactly
# [self-hosted, linux, x64, bigdisk] passes too) and set to the fallback (a
# standard image on every event); testdata/runner-labels-tests.py part F
# holds the cases. preflight now holds a bigdisk slot for its ten seconds,
# and the pool needs jq, curl, git and python3 on its runner. Adopt as a
# one-file bump that keeps the CUSTOMIZE blocks.
# v1.48 (2026-11-20, Tenant Agent ruling 1024 item 1, queue 250 (a), owner
# decision: the Dells' self-hosted runners supplement the 40 GitHub-hosted
# runners; hosted stays the default, and when the hosted pool is full a job
# runs on the Dells instead of queueing): a new preflight step, `Hosted or
# overflow runner (ruling 1024)`, counts this repository's jobs on
# GitHub-hosted runners (labels ubuntu-*, not self-hosted) in every queued
# and in-progress run, through the Actions API with the job token (actions:
# read; no new permission). It outputs `runner` and `runner_docker` as
# runs-on JSON: `"ubuntu-latest"` by default, and
# `["self-hosted","linux","x64","bigdisk"]` and `[...,"bigdisk-docker"]`
# when HOSTED_JOBS_PER_REPO (12, a new top-level env) or more hosted jobs of
# the repository are in progress, or a hosted job of another run has been
# queued HOSTED_QUEUE_GRACE_SECONDS (60) or more. The labels are the ones the
# Dell pools already register per repository. lint, image, lint-gates,
# integration and soak build or run images on a Docker daemon, so their
# runs-on reads runner_docker; CI Gate needs no daemon and reads runner
# (guarded with `|| '"ubuntu-latest"'`, since it also runs when preflight
# was skipped or failed, and then fails on its own). Each of them already
# needs preflight and keeps the self-hosted rules of v1.36, v1.44 and v1.45
# (no Actions cache, the LAN mask, the image history check): they run on
# bigdisk on the forge today. No fallback hides a failure, and the choice on
# error is hosted with a visible warning: when the counts cannot be read (a
# reply that is not 200, a list short of its total_count, a missing field,
# a threshold that is not a number), the step picks the hosted default and
# prints a ::warning that names why; it never sends a run to the Dells on
# an unread count. Off github.com it makes no call and each job keeps its
# forge label (bigdisk, ci-gate), as in v1.47. The preflight step `Runner
# labels (ruling 633)` accepts, in ci.yml only, a runs-on that reads exactly
# needs.preflight.outputs.runner or runner_docker: it evaluates the output at
# its default, which must give a standard image as finding (c) asks, and at
# its overflow, where exactly the matching bigdisk or bigdisk-docker list
# passes too. A self-hosted label any other way still needs its waiver.
# testdata/runner-select-tests.py runs the new step against a fake API, and
# testdata/runner-labels-tests.py part E holds the lint's cases. A
# repository adopts v1.48 as a one-file bump that keeps its CUSTOMIZE
# blocks; a CUSTOMIZE job that builds images may read runner_docker the same
# way, and one that adds `Free runner disk` runs it only when
# `runner.environment == 'github-hosted'`.
# v1.47 (2026-11-20, Tenant Agent ruling 1007; go-qrdb #1642's Codex review
# found that the v1.46 gate let `runs-on: codex  # self-hosted: hardware: ...`
# through on the waiver alone): the step `Runner labels (ruling 633)` checks
# the label and the category together. The review-only labels, `codex` and
# `qwen`, are reserved to code-review.yml whatever the waiver says: a job in
# any other workflow that names one, in its runs-on text or in what an
# expression there yields, is finding (f). In code-review.yml, `codex` takes
# only `credential:` and `qwen` only `hardware:`, and `credential:` is
# accepted only on the `codex` job; any other pairing is (f). Nothing else
# changes, and a repository that copied v1.46 unchanged passes v1.47.
# v1.46 (2026-11-20, Tenant Agent ruling 999, owner decision: GitHub-hosted
# standard runners for every CI job possible; self-hosted only for
# hardware-specific or oversize jobs, the reason recorded per job): the
# preflight step `Runner labels (ruling 633)` accepts a self-hosted runs-on
# on github.com only when its line names the category of its reason,
# `# self-hosted: hardware: <reason>` (a device, a GPU, a dedicated host or
# VM pool the job needs) or `# self-hosted: oversize: <reason>` (more than a
# standard runner's 4 vCPU, 16 GB, about 45 GB of disk after `Free runner
# disk`, or 6 hours). `# self-hosted: credential: <reason>` is accepted for
# the one job that holds a credential kept on one host (code-review.yml's
# Codex review), pending the Tenant Agent's answer on ruling 999. A v1.43
# reason with no category is now finding (e). A `release` job is the release
# rule's, unchanged. Every template job passes: batch.yml v1.3 and fuzz.yml
# v2 move to ubuntu-latest, code-review.yml v5.12.4 names its categories. A
# repository adopts v1.46 in ONE PR: each job that fits a standard runner
# moves to `ubuntu-latest` (keeping `Free runner disk` before an image
# build), and each job that stays self-hosted names its category and reason.
# v1.45 (2026-11-18, Tenant Agent ruling 901): every job that builds an image
# (lint, lint-gates, image, integration, soak) runs scripts/ci-image-history.sh
# on the images it will use, after its last build step and before its first
# use, on a pool runner: a pool build passes the LAN caches as BuildKit
# secrets, which no history entry keeps, and the check fails on any private
# address in an image's history or config. publish-images checks through
# ci-image-cache.sh v4 before the push, and masks the LAN addresses (ruling
# 887). Copy scripts/ci-image-history.sh (`chmod +x`); testdata/
# ci-image-history-tests.py holds the steps' places and publish's order.
# v1.44 (2026-11-18, Tenant Agent ruling 887; the owner's rule that internal
# addresses stay out of public repositories, and their CI logs count): every
# job that builds runs scripts/ci-mask-lan.sh right after the credential
# mask. A pool runner's environment names LAN addresses (the DEVCACHE_*
# package caches, GOPROXY's module proxy, the LAN CI registry); a BuildKit
# build echoes its build arguments and `go env` prints GOPROXY. The script
# prints ::add-mask:: for each private-address entry, its host:port and its
# host, so the runner masks them in every later line; on a GitHub-hosted
# runner the variables are unset and it prints nothing. A job a repository
# routes to a pool is therefore masked from its first build on. Copy the
# script to scripts/ci-mask-lan.sh (`chmod +x`); testdata/ci-mask-lan-tests.py
# holds the script and the step's place.
# v1.43 (2026-11-17, Tenant Agent ruling 833; the owner's 11-07 ruling that
# GitHub-hosted runners are the default, ruling 834's hosted-first phase 1):
# a job runs on a standard GitHub-hosted image unless it cannot fit one. The
# P1 repositories routed nearly every job to self-hosted pools for a push to
# main and a same-repository PR (go-qrdb 46 self-hosted references and no
# hosted runs-on), and about 250 jobs queued on the fleet while the 40
# hosted slots of a public repository's free standard runners sat idle. The
# preflight step `Runner labels (ruling 633)` gains two findings on
# github.com, for every job that does not name `release`: (c) its runs-on
# resolves, on some event, to anything but a standard GitHub-hosted image
# (ubuntu-latest, ubuntu-24.04, ubuntu-22.04, their -arm forms, ubuntu-slim),
# unless the runs-on line carries `# self-hosted: <reason>` (CUSTOMIZE: the
# jobs that cannot fit a standard runner, 4 vCPU, 16 GB, about 87 GiB of disk
# free on ubuntu-latest and about 106 GiB after `Free runner disk`: very large images or memory,
# privileged devices, hardware); (d) it names a larger runner (cores, large,
# xlarge, gpu), refused even with a reason, since a larger runner bills on a
# public repository. Every template job already passes; a repository adopts
# v1.43 by moving each job that fits to `ubuntu-latest` (keeping `Free runner
# disk` before an image build) and giving each job that stays a reason.
# v1.42 (2026-11-16, owner ruling 742 (1)): the CI Gate is hermetic. Its
# outcome depends only on the tree under test, on every event. The checks
# that fail on the state of the world rather than on a change leave ci.yml
# on every event: `make deps-check` (newer upstream releases and
# govulncheck's vulnerable requirements, both read from the network), the
# advisory half of `make security` (govulncheck and trivy fs against a fresh
# database) and `trivy image` of the integration image. Before it they turned
# mains red on their own, when an advisory or an upstream release appeared,
# and every PR cut from that main inherited the failure; v1.41's parity put
# them on every PR as well. They run only in scans.yml (scans v1.0.0, which
# replaces deps-bump.yml), on a schedule and on workflow_dispatch on main,
# never on a pull_request or a push. That workflow opens or updates ONE fix
# PR on ci/deps-bump with the bumps, and ONE issue for a finding the bump
# cannot clear. It is not the CI workflow, so a finding never reads as a red
# main. CUSTOMIZE (go-enclave): the one exception is the lint job's
# govulncheck step, which runs `make govulncheck` and `make govulncheck-runtimesecret` on every
# event, so a reachable known vulnerability fails the PR that meets it. gosec
# reads only the tree and
# stays on every event: the lint job runs `make gosec` again (v1.41 dropped
# the step and ran gosec inside `make security`). The lint job drops the
# deps-check steps and the image job drops `make security` and `trivy image`;
# the jobs, the needs list and CI Gate's check lines are unchanged.
# publish-images, on the release runner and never a PR gate, scans the
# toolchain image before it pushes it (ci-image-cache.sh v3). A repository
# adopts v1.42 in one CI-file PR that also takes ci-image-cache.sh v3,
# deletes .github/workflows/deps-bump.yml and adds scans.yml v1.0.0.
# Every other job, gate and tier is v1.41's.
# v1.41 (2026-11-16, owner ruling 742 (2)): PR/main parity. Every job and
# step that runs on a push to main also runs on a pull_request to main, with
# the same steps, so a PR never merges a change that main then fails on.
# CI_FULL_TIER is true on every event but a workflow_dispatch off main and
# off ci/deps-bump (which the preflight refuses), so a PR runs integration,
# make security and trivy image as main does; the integration job's `if:`
# no longer skips a PR. The `make gosec (PR tier)` step goes: make security
# runs gosec on every event. A PR run with a green Integration job proves its
# tree, so the squash merge of an up-to-date PR is a proven push and main
# skips its bigdisk jobs (v1.30 fix 2). `ci:full` no longer selects a tier;
# it only turns off the two PR path scopes below. The exceptions, each a job
# that cannot run on a PR by nature or a scope whose inputs a PR does not
# change: publish-images (pushes images to the registry from the release
# runner, ruling 633: no PR job may reach that runner); soak (schedule and
# workflow_dispatch only, never on a push either, so no parity gap); the
# docs-only scope (a PR whose every file matches DOCS_ONLY_PATTERN skips build
# and make coverage, whose inputs it does not touch) and the lint-gates path
# scope (LINT_GATES_PATTERN); a docs-only PR skips the image job (make security,
# trivy image) as before and now integration too, so CI Gate checks integration
# as `code`, not `full`. A repository adopts v1.41 in one CI-file PR and
# sizes its PR runner capacity for the integration job on every PR.
# Every other job, gate and tier is v1.40's.
# v1.40 (2026-11-16, owner ruling 732): a library behind a newer upstream
# release never fails CI. The deps-check step passes DEPS_CHECK_LAG=report on
# every event, so depscheck v1.1.0 (`-lag report`) reports every lag and fails
# only a vulnerable go.mod requirement, a lookup failure, and a fork replace or
# pseudo-version with no reason comment on a line the change adds or bumps
# (ruling 640). Before it, deps-check turned 11+ PRs red across three
# repositories for upstream releases the PRs never touched. The daily
# deps-bump.yml (deps-bump v1.1.0) keeps the full gate and carries every lag
# as ONE PR on ci/deps-bump. A repository adopts v1.40 in one CI-file PR with
# scripts/depscheck v1.1.0, the Makefile's `-lag $(DEPS_CHECK_LAG)` argument
# and deps-bump.yml v1.1.0. Every other job, gate and tier is v1.39's.
# v1.39 (2026-11-14, ruling 640, owner decision 222 (a)): deps-check fails a
# library behind its latest release only when the change adds that go.mod
# requirement or changes its version, or when govulncheck reports a version of
# a go.mod requirement vulnerable (stdlib, toolchain and indirect-only findings
# are reported); a lag the change did not touch is reported, not failed. A new
# lint-job step, `Base commit for deps-check (ruling 640)`, fetches one
# commit at depth 1 and exports DEPS_CHECK_BASE: the pull request's base sha
# (the merge ref's first parent) or a push's `before`; a schedule or
# workflow_dispatch run sets none and keeps the full gate. `make deps-check`
# receives it as a make variable. The preflight refusal of a workflow_dispatch
# off main exempts refs/heads/ci/deps-bump, which runs the PR tier: a PR that
# GITHUB_TOKEN opens starts no pull_request run, so deps-bump.yml dispatches
# this workflow there. The repository's deps-check is the shared
# depscheck v1.0.0 (templates/deps/depscheck) with `-vuln`, and the daily
# deps-bump.yml (deps-bump v1.0.0) opens the one PR on ci/deps-bump that
# carries the bumps. A repository adopts v1.39 in one CI-file PR with
# scripts/depscheck, its Makefile's deps-check and deps-bump targets, and
# .github/workflows/deps-bump.yml. Every other job, gate and tier is v1.38's.
# v1.38 (2026-11-14, owner ruling 633, decision 219(d)): release and publish
# jobs run only on `[self-hosted, linux, x64, release]`, and no pull request
# job ever does. A pull request's test code reached the Docker daemon that
# main's image builds and the Trivy gate also used, so it could re-tag a base
# or scan image they then trusted (go-xkms #1384). publish-images moves to
# that label; on GitHub it runs only when the repository variable
# RELEASE_RUNNER is `true`, so no run waits on a label with no runner, and on
# Gitea it runs as before. A new preflight step, `Runner labels (ruling
# 633)`, fails CI when a workflow of the repository has a job that names
# `release` and that a pull request could run, or whose `if:` does not
# restrict it to a push to main or a tag, or a workflow_dispatch on main.
# The bigdisk-docker pools get a rootless Docker daemon of their own at the
# same /var/run/docker.sock path (no workflow change; see ci-standard.md
# §3a). A repository adopts v1.38 in one CI-file PR that also moves its
# release.yml jobs to the release label, pins its build and scan images by
# @sha256 digest and pulls them by digest before docker create or run, and
# sets RELEASE_RUNNER only once Infrastructure reports the release pools
# live. Every other job, gate and tier is v1.37's.
# v1.37 (2026-11-13, ruling 580): every job in every template carries
# timeout-minutes so a hung job ends itself. Ceilings by kind: unit, race,
# lint and other test jobs 60; integration, image builds, soak and release
# 120; gates and aggregators 10. A repository sets a job at or under its
# ceiling, sized at 1.5 x the job's longest green run; a job whose green
# runs need more keeps its measured value. automerge.yml and nightly.yml
# gain the timeouts they lacked.
# v1.36 (2026-11-13, Tenant Agent, owner approval 16:1xZ: keep CI caches
# local): a self-hosted job never restores or saves the Actions cache, which
# lives in Azure blob storage behind the office's internet line. The
# self-hosted pools (the Infra Department's runner configuration) give every job persistent
# per-host caches: GOCACHE and GOMODCACHE, CI_HOST_CACHE for anything else a
# repository caches (trusted-firmware's OP-TEE stack under
# $CI_HOST_CACHE/optee/<pin>, renamed into place whole), GOPROXY and
# DEVCACHE_GOPROXY through Athens, and TRIVY_DB_REPOSITORY and
# TRIVY_JAVA_DB_REPOSITORY through the dev-cache ghcr mirror. So, in any job
# that can run self-hosted: every actions/setup-go step takes
# `cache: ${{ runner.environment != 'self-hosted' }}`, and an actions/cache
# step runs only when a CI_HOST_CACHE lookup missed (once per host and key).
# scripts/in-toolchain-image.sh v6 passes the TRIVY_* settings to a bridge
# stage. GitHub-hosted jobs are unchanged. Every job, gate and tier is
# v1.35.3's.
# v1.35.3 (2026-11-12, Tenant Agent m2586 (1)): `pull_request` also fires on
# `ready_for_review`. A draft runs no CI (v1.26), and marking it ready started
# no run, so every draft converted to ready sat with no CI until someone
# pushed or closed and reopened it (go-quicraft reopened 8 PRs by hand). The
# ready_for_review run is the PR's first real run: the draft had none in
# flight for it to cancel. This supersedes v1.26's "no ready_for_review
# trigger" and its empty-commit step. Every job, gate and tier is v1.35.2's.
# v1.35.2 (2026-11-11, Tenant Agent m2577, Codex finding on xkey-android
# #129): the `Signatures` job leaves this workflow. It ran in the pull
# request's own workflow, so the pull request's tree held the verifier that
# judged it. It is now signatures.yml (signatures-template v1), on
# pull_request_target: GitHub reads it from the base branch, it checks out
# the base only and reads the pull request's commits as objects, and it no
# longer reads the registry from the head. CI Gate drops `signatures` from
# its needs; the ruleset requires `Signatures / Signatures` beside it. A
# repository adopts v1.35.2 in one CI-file PR: ci.yml, signatures.yml and
# .github/allowed_signers. Every other job, gate and tier is v1.35.1's.
# v1.35.1 (2026-11-11, Tenant Agent m2557, Codex findings on go-luks2 #444 and
# xkey-android #129): the Signatures job fetches a named base that is not in
# the clone and fails closed when it still cannot be read (it no longer falls
# back to the head's registry and the head commit alone), and its
# signature-presence check reads the whole commit object, so a long signed
# message cannot fail under pipefail with SIGPIPE.
# v1.35 (2026-11-11, Tenant Agent m2557, owner ruling on commit signing): a
# `Signatures` job verifies every commit in the range against the
# repository's .github/allowed_signers registry, read from the base commit,
# and accepts a GitHub-made commit only when the API reports it verified as
# web-flow; it fails closed and is in CI Gate's needs as a `pr` job. A
# repository adopts v1.35 in one CI-file PR with its .github/allowed_signers
# (handbook software/templates/signing/<repo>.allowed_signers); every other
# job, gate and tier is v1.34.1's.
# v1.34.1 (2026-11-08, Tenant Agent m2226 item 2, ruling 377): one change.
# GO_BUILD_PROXY is <DEVCACHE_GOPROXY>|https://proxy.golang.org, with no
# trailing `direct`: the handbook allows no direct fetch anywhere
# (dependency-resolution.md, "No direct fetch, anywhere"). A private module
# is unaffected, because GOPRIVATE/GONOPROXY paths never use GOPROXY. Every
# job, gate and tier is v1.34's, and in-toolchain-image.sh is v5. A
# repository adopts v1.34.1 in its v1.34 adoption PR, or in one CI-file PR
# if v1.34 is already merged.
# v1.34 (2026-11-08, Tenant Agent m2211 item 2(b)): fewer jobs per run. The
# `changes`, `schedule-guard` and `arch-gates` jobs are one `preflight` job,
# in that order of concern but with the guard first and nothing checked out
# before it. The template's job count goes from 10 to 8, and a PR run starts
# two fewer hosted runners. Their outputs are needs.preflight.outputs.*, and
# CI Gate checks `preflight` in their place. The unit and race shards are
# the repositories' own CUSTOMIZE jobs: each merges its shards into one job
# in its v1.34 adoption PR. A repository adopts v1.34 in one CI-file PR.
# v1.33.2 (2026-11-08, Tenant Agent m2113 item 3, with InfoSec): the
# releasability step takes an InfoSec waiver. A matched line that carries
# `lab-string-ok: <reason>` on the same line, the colon and a reason
# required, is not a failure; a bare marker is. The step prints the path and
# line of each waived line as a notice and its count, never the value
# (go-trusted-platform #1348's mechanism, ported).
# v1.33.1 (2026-11-08, Tenant Agent m2107 item 4): comments only; the
# pattern file's source is named as the InfoSec Department's internal-names
# pattern file, not the platform configuration.
# v1.33 (2026-11-08, Tenant Agent m2104 item 2): the releasability step
# knows the five classes of the regenerated pattern file: coord-host,
# internal-email, lab-address, lab-host and owner-path (optional `/i`).
# With the v1.32 set of three, every gate run on the new secret failed on
# an unknown class. The image namespace comes from the repository variable
# CI_IMAGE_NAMESPACE (Tenant Agent m2101 item 2).
# v1.32 (2026-11-08, Tenant Agent m2098 item 2, InfoSec finding): the
# releasability step reads the private pattern file as it is written. Each
# line is `class<TAB>regex` (blank and `#` lines skipped); v1.31 grepped the
# whole line as one fixed string (-F), so no line could match and the gate
# was green for a false reason. The step now checks the class (lab-address,
# lab-host or owner-path, optional `/i`), checks each regex with grep -E,
# fails on a malformed line printing its number only, and runs
# `git grep -i -E` over the regex fields, printing path and line only.
# v1.31 (Tenant Agent m2069 item 3, owner rule 2026-11-07): the internal-name
# gate reads its patterns from the private side. A public repository never
# lists the company's names, hosts or addresses, not even as patterns to
# refuse. The lint job's `Releasability (private patterns)` step takes the
# pattern file from the Actions secret RELEASABILITY_PATTERNS (v1.32:
# class<TAB>regex lines; the source file is the InfoSec Department's
# internal-names pattern file) and fails on
# any match in the tracked tree, printing path and line only, never the
# value. RELEASABILITY_TEST keeps the repository's own test, which checks
# generic shapes only (public-hygiene.md "Internal values stay private").
# v1.30 (Tenant Agent m1804, 2026-10-31): the five fixes of the 72-hour CI
# evaluation (ci-standard.md §12). go-qrdb #1328, three comment lines, cost
# about 1100 runner-minutes over three runs, and every push to main reran the
# full tier on a tree a run had already proved.
#   1. The toolchain image is built once per content hash (Dockerfile, pin
#      file, go.mod and go.sum, ci-standard.md §9) by the new publish-images
#      job on the release runner, and pulled from the registry cache by every
#      other job (scripts/ci-image-cache.sh v1, ships beside this file). The
#      lint-class stages leave the image job for the new `lint` job, which
#      needs the toolchain image alone (`make docker-build-toolchain`), so
#      they run beside build and make coverage. lint-gates builds the
#      toolchain image alone as well.
#   2. A push to main whose tree already has a green full-tier run (a run of
#      this workflow whose Integration job succeeded) gets the schedule
#      guard's `proven` verdict: its bigdisk jobs skip, the guard records the
#      proving run id, and CI Gate reads the skips as passed. No hourly or
#      lane ci:full reruns; lint-sweeps run in nightly.yml only.
#   3. lint-gates is path-scoped on a pull request (LINT_GATES_PATTERN, the
#      changes job's `lint_gates` output). A pull request from a checkpoint
#      branch (lane-ckpt/*) is refused. cancel-in-progress stays true
#      (v1.26.2). A PR stays draft until lane-verify passes (ci-standard.md
#      §10 (f)).
#   4. Every job carries timeout-minutes; a CUSTOMIZE value is ceil(1.5 x the
#      job's 72-hour p95), with a root-cause row in ci-standard.md §12 for any
#      job at its cap. block_on_outdated_branch is off on the P1 repositories
#      (an Infrastructure setting, setup-pr-sdlc.sh; no workflow change).
#   5. gosec runs in the PR tier (`make gosec`, the lint job; make security
#      keeps it on the full tier), and a workflow_dispatch off main is
#      refused: no full tier on a PR branch, ever. CI_FULL_TIER no longer
#      selects one.
# New CUSTOMIZE values: LINT_GATES_PATTERN, the timeouts, CI_IMAGE_NAMESPACE.
# New Makefile targets: `make gosec` (devops.md §4) and
# `make docker-build-toolchain` (devcontainer.md §6). A repository adopts
# v1.30 in one CI-file PR, bottom-up in stack order.
# v1.29.5 (ruling 262(a), 2026-10-30): one change, the
# GO_BUILD_PROXY separator. Each `make docker-build` passes
# GO_BUILD_PROXY=<DEVCACHE_GOPROXY>|https://proxy.golang.org|direct, with
# `|` as everywhere else (devops.md §2a): Go falls through a `,` only on a
# 404 or 410, and through a `|` on any error, so a cache that answers the
# probe and then fails a fetch no longer fails the build. "$bp" stays one
# quoted make argument; the repository's Makefile hands the value to its
# docker build as the BuildKit secret goproxy (`--secret
# id=goproxy,env=GO_BUILD_PROXY`), never a build argument, which the image
# history would keep, so an unquoted `|` never reaches a shell. v1.29.4's `,` and its Makefile exception
# go. Every job, gate, tier and in-toolchain-image.sh v4 is v1.29.4's. A
# repository adopts v1.29.5 in the one CI-file PR that adopts v1.29.4, with
# its Makefile's quoting line.
# v1.29.4 (ruling 261(c), 2026-10-30; the factory tooling's issue 379,
# comment 157032): three changes, and no job, gate or tier change.
#   - the module fetches of the image build go through Athens first, with the
#     proxy.golang.org fallback. The toolchain image build and the Lint Gates
#     build fetched from proxy.golang.org alone and failed on its HTTP/2
#     stream errors (#379 comment 169857). Each `make docker-build` passes
#     GO_BUILD_PROXY=<DEVCACHE_GOPROXY>,https://proxy.golang.org,direct when
#     the runner sets DEVCACHE_GOPROXY (devops.md §2a) and the cache answers a
#     5-second probe; otherwise it passes none, as before, so the github.com
#     mirror is unchanged (v1.29.5 makes the separator `|`). A bridge stage
#     (scripts/in-toolchain-image.sh v4) sets GOPROXY with `|`, Athens first;
#     GOPRIVATE travels with both, so a private path never reaches a proxy;
#   - the schedule guard reads `waiting` before `in_progress`. A run moves
#     only waiting, then in_progress, then done, so the other order let a run
#     start between the two queries and be counted by neither, and a nightly
#     start beside it (trusted-firmware's fix, from its v1.29.3 adoption);
#   - scripts/in-toolchain-image.sh v4: the stage's sibling container takes
#     the job slot's memory bound (--memory from the job container's cgroup
#     memory.max, 8g with no limit, IN_IMAGE_MEMORY overrides; --memory-swap
#     the same, so no swap), and Go's build and link scratch (TMPDIR,
#     GOTMPDIR) is an anonymous volume on /var/tmp on the daemon's data disk,
#     not the 3 GB /tmp tmpfs (go-xkms #1733, from the 2026-10-26 ENOSPC).
# A repository adopts v1.29.4 in one CI-file PR that takes ci.yml and
# scripts/in-toolchain-image.sh together, keeping its CUSTOMIZE blocks; a
# repository whose copy already holds a change (go-qrdb and
# go-trusted-platform the memory bound, go-xkms the scratch volume,
# trusted-firmware the guard order) keeps it and takes the rest.
# v1.29.3 (ruling 255(10)/(11)(c), 2026-10-29): one schedule
# run per repository, skipped when a main run is in flight. The 04:00Z
# nightly cron on every repository started six main runs over the throttle
# and drove a runner disk to 93 %. Two changes:
#   - a schedule run's concurrency group is `schedule-{repository}`, with no
#     sha, so a repository has one schedule run at a time. cancel-in-progress
#     stays a literal `true`, so a newer schedule run cancels an older one
#     still in flight. The push, pull_request and workflow_dispatch groups do
#     not change;
#   - a new `schedule-guard` job on ubuntu-latest, beside `changes`, asks the
#     Gitea API on a schedule run only whether this workflow has a push run on
#     main in progress or waiting, and sets `verdict`: `run`, `busy` or
#     `unreadable`. On any other event, and on the github.com mirror, it sets
#     `run` without a call. On a schedule run every bigdisk job (image,
#     lint-gates, integration, soak, and any CUSTOMIZE job on bigdisk) runs
#     only on `run`. On `busy` CI Gate skips as well, so `CI / CI Gate
#     (schedule)` posts `skipped`, never a green nightly. On `unreadable` the
#     bigdisk jobs skip and CI Gate fails, naming the guard: the guard fails
#     closed and never passes silently.
# Gitea 1.27.1, read 2026-10-29: the guard calls
# GET /repos/{owner}/{repo}/actions/workflows/ci.yml/runs?event=push&branch=main&status=<s>
# once with waiting and then once with in_progress (v1.29.4) (`pending` and `requested`
# read as waiting; `running` is refused as an invalid status). The route
# counts this workflow only: on the repository-wide route, go-qrdb's stuck
# release-lockstep run 70835 reads in_progress and would hold every nightly
# off. The guard trusts the server's status filter, never a listed run's
# `status`: go-qrdb run 65111 lists as in_progress with every job completed,
# and no status filter returns it. It reads with the job token first, under
# `actions: read`. No workflow had read the Actions API with the job token,
# so a non-200 answer falls back to AGENT_TOKEN. The guard checks nothing out, and it receives
# AGENT_TOKEN only on a schedule run. A repository adopts v1.29.3 in one
# CI-file PR, which can ride its v1.29.2 adoption bump PR while that is open.
# v1.29.2 (ruling 239(8), 2026-10-28): comments only; no job,
# gate or tier changes. A CUSTOMIZE job gated on a changes output (a path-gated
# suite) needs the image job too and tests an output of the image job in its
# `if:`. On a pull_request, an `if:` that reads only `needs.changes.result` or
# only `needs.changes.outputs.*` left such a job skipped unstarted (two runs
# in a row); one that also tests the image job's output started it. A
# repository needs no adoption PR.
# v1.29.1 (ruling 226(15), 108 repair, 2026-10-27): lint fails
# fast. The lint-gates job runs `make lint-gates` without `-k`, so the first
# failing gate ends the step. Under `-k` make went on running the other gates
# after one had failed: in go-quicbaas run 68949 Lint took 51.5 min, 37 of
# them after the `go vet` failure. A red gate now reports as soon as it fails,
# and the gates after it run on the next push. No other job, gate or tier
# changes. A repository adopts v1.29.1 as a CI-file PR.
# v1.29.0 (ruling 220(5) and 221(4), 2026-10-27; handbook #474):
# the Alpine package index checksum joins the integration image's tag hash.
# Before v1.29 the tag hashed only the tree, so a tree whose files had not
# changed kept its cached image after Alpine shipped a fix, and `trivy image`
# stayed red on a fixed CVE until an unrelated file moved (go-enclave main
# fd83b79ce, CVE-2026-92392, libcurl 8.23.0-r0). A new step, "Read the Alpine
# package index", runs scripts/apk-index-sum.sh (v1, ships beside this file)
# and puts its value in APK_INDEX_SUM. Every job that names the integration
# image (image, lint-gates, integration, soak) runs it before "Name the
# integration image", so none waits for the image job's serial stages. The
# repository's `make -s it-image` hashes APK_INDEX_SUM, and `make
# docker-build` passes it to the integration image's build as `--build-arg
# APK_INDEX_SUM` (a package index checksum, not the module proxy: no build
# takes the proxy as a build argument; it is the goproxy BuildKit secret). The Dockerfile's `integration` stage declares the ARG and
# then, as root, runs `apk upgrade --no-cache`, so a new sum misses the cache
# from that step on (ci-standard.md §9, devcontainer.md §6); `base` and
# `toolchain` do not declare it. So a new Alpine package release changes the
# tag and forces a rebuild, with the fixed package. A base image the script
# cannot read fails the job: a missing index is never a pass. A repository
# adopts v1.29 as one PR: this file, scripts/apk-index-sum.sh (in its
# shellcheck list), the Makefile's APK_INDEX_SUM in it-image and docker-build,
# and the Dockerfile's ARG and apk upgrade. A repository whose integration
# image has no apk base gets `none`, a constant, so its tag changes only with
# its tree. The parallel stage jobs move to v1.30: `runs-on` cannot take a
# needs output on Gitea 1.27.1 (run 68501), and the registry-push question is
# with the owner (169).
# v1.28.0 (ruling 219(3), 2026-10-26): `make deps-check` joins
# the PR tier as a lint-class gate. Its step in the image job drops the
# CI_FULL_TIER condition and runs on every event, as `make lint` does, so a
# module behind its dependency floor fails the PR, not main after the merge
# (go-objstore main 8946d5f53 went red on its push run for exactly this; fixed
# by go-objstore #127). The step keeps IN_IMAGE_NETWORK=bridge for the module
# proxy and runs in seconds; it stays on the full tier too. The image job is
# already `pr` in CI Gate, so no needs or results line changes. A repository
# adopts v1.28 as a CI-file PR; none hand-patches its ci.yml ahead of it.
# v1.27.0 (Tenant Agent m1192 (6), item 27, 2026-10-25): a new `lint-gates`
# job runs a repository's `make -k lint-gates` in the toolchain image in
# parallel with the image job's `make lint`, not in series after it, so Lint's
# wall time is the longer of the two, not their sum. The job runs the target
# only when the Makefile or a tracked *.mk defines it; without one it prints
# OK, builds no image and passes. It gets the toolchain image as the image job
# does (`make docker-build`, then `make -s toolchain-image`) with the same
# cache classes, skips on a draft, is on the PR tier (a docs-only PR runs it)
# and is in CI Gate's needs and results check as `pr`. `make lint` and
# `go vet` do not change. Adopting v1.27 in a repository whose `make lint`
# lists lint-gates (or runs it from its recipe) removes lint-gates from the
# lint target in the same PR, and a repository that ran `make lint-gates` as
# a step of its lint or image job drops that step, or the gates run twice.
# A gate that needs a network sets the job's IN_IMAGE_NETWORK (CUSTOMIZE).
# v1.26.2 (Tenant Agent m1167 (5), ruling 145, 2026-10-24): main CI runs are
# keyed per sha, so a merge never cancels the main run in progress. The main
# group is `main-{event}-{sha}`: each commit's run on main is its own group
# and runs to the end, and a schedule or workflow_dispatch run still never
# shares a group with a push run. This supersedes v1.25's `main-{event}`
# group (m857, m774 option (i)). cancel-in-progress stays a literal `true`, so
# a PR's newer push still cancels its older run. Only the group changes.
# v1.26.1 (Tenant Agent m1128 (9), 2026-10-24): a docs-only PR runs the repository's
# releasability test (RELEASABILITY_TEST, CUSTOMIZE), which make coverage
# runs on every other PR, so a private value in README.md or docs/ fails the
# PR rather than the main push after it merges.
# v1.26 (Tenant Agent m804 item 3, m809 item 3; ruling 137, 2026-10-24): a
# draft pull request runs no CI. Every job but CI Gate skips when
# github.event.pull_request.draft is true (Gitea sets it on a WIP: title),
# and CI Gate fails on a draft without running anything, so no draft head
# carries a green or skipped gate into its merge. Marking the PR ready
# starts no run, and there is no edited or ready_for_review trigger (an
# edited run would join the PR's group and cancel a run in flight): the
# PR's own lane pushes an empty commit when the PR leaves draft.
# v1.25.4 (2026-10-21, from a Codex review): `pull_request` lists its types,
# [opened, synchronize, reopened], with no `labeled`, as several repositories'
# CUSTOMIZE copies already did. A `ci:full` label takes effect on the PR's
# next push or update-branch, or through workflow_dispatch; the label alone
# starts no run.
# v1.25.3 (2026-10-21, from a Codex review): the reaper's in-use check and its
# `docker image rm` were two calls, so a job could take its lease and re-tag
# between them and still lose the tag. They now share a lock with the lease
# step and every re-tag: a created, never-started container named
# <prefix>image-lock, from an empty image <prefix>image-lock:base that the
# step or the reaper imports when it is missing. The daemon allows one container of that
# name. The lease step takes the lock around the inspect, lease and second
# inspect (not around the rebuild), and writes the lock functions to
# $RUNNER_TEMP/image-lock.sh for the re-tags; a lock created more than 600 s
# ago is a dead holder's and is removed by its id. A step that cannot take
# the lock in 660 s fails. Ships reap-stale-ci-stacks.sh v5.
# v1.25.2 (2026-10-21, from a Codex review): a job keeps the integration
# image's tag while it holds the lease. Two trees that differ only in a file
# the build ignores share one image id under two tags, and the reaper's
# `docker image rm <tag>` untagged that id even while a lease held it, so a
# later `docker save` or integration run on the tag failed. The lease step
# exports the leased id as IT_LEASE_ID, and docker save, make
# integration-test and each soak iteration first run `docker tag
# "$IT_LEASE_ID" "$IT_IMAGE"`. Ships reap-stale-ci-stacks.sh v4, which keeps
# every tag of an image id a container uses.
# v1.25.1 (2026-10-20, from a Codex review): the "Lease the integration
# image" step in the image, integration and soak jobs is bounded and never
# skipped. v1.23 leased only an image it found, and a failed `docker create`
# did not fail the step, so an image reaped before its lease left the job
# unleased and green. The step now inspects the image, leases it by id with
# --pull never and inspects the tag again for the same id; if the image is
# gone it runs `make docker-build` once, leases and inspects again, and fails
# with an error if the image is still missing. Only that step changes.
# v1.25 (Tenant Agent m857, 2026-10-20; superseded by v1.26.2, ruling 145):
# main has one concurrency group per event, so a newer push to main cancels
# the older in-progress main push run.
# At 20:00Z go-qrdb had three main-push runs in progress on three commits and
# 148 jobs waited fleet-wide. The main group is `main-{event}` (m774 option
# (i), on go-qrdb main since m772), not the ref alone, so a workflow_dispatch
# or schedule run on main never cancels a push run. This reverses v1.22.1 and
# v1.23 (m636, m695): an older main commit no longer keeps its own run, and
# the newest run validates every merge under it. cancel-in-progress stays a
# literal `true`. A PR ref is one group, as before. Only the group changes.
# v1.24.1 (2026-10-20): the changelog and comments cite no internal
# repository and no internal issue number, so a repository that publishes its
# workflows passes its releasability scan. One job change: the `changes`
# job's diff takes --no-renames, so a file moved from code into docs/ lists
# its old path too and the PR is not docs-only.
# v1.24 (owner ruling 2026-10-19, Tenant Agent m749 and m751 (a), (e)):
# a PR whose every changed file is markdown or under docs/ (DOCS_ONLY_PATTERN,
# the new `changes` job) runs lint alone: build, the build-tag assertion and
# make coverage skip. Soak moves off main pushes and ci:full to the nightly
# schedule and workflow_dispatch, a `nightly` job in the Gate (ci-standard.md
# §8, §10).
# v1.23.1 (2026-10-19): ships reap-stale-ci-stacks.sh v3, which
# ages an integration image from the later of its creation and its last tag,
# so a parallel job's reaper no longer removes an image just rebuilt from
# cache (go-quicraft main runs 57389 and 57484). No job changes.
# v1.23 (owner item 101 as approved, Tenant Agent m650 item 3, 2026-10-18):
# two tiers. A pull request runs the PR tier only: lint (with
# assert-build-tags and arch-gates), build, and the unit suite under -race
# (`make coverage`, so unit test and race are one step). Integration, Soak,
# security, deps-check and trivy image do not run on a PR (v1.28 puts
# deps-check on the PR tier). The full tier runs
# on main after every merge (push), nightly (a new `schedule:` trigger), on
# workflow_dispatch, and on a PR labelled ci:full (kept as the opt-in). A new
# `soak` job loops the integration suite in the integration image for
# SOAK_MINUTES. CI Gate stays the one required check; integration and soak are
# `full` in it. A repo's
# CUSTOMIZE race job joins the PR tier (`pr` in CI Gate, no tier `if:`); its
# other CUSTOMIZE suites take CI_FULL_TIER's expression and are `full`.
# v1.23 also (Tenant Agent m674 item 3, 2026-10-18: per-run image tags filled
# a runner at 100G per 17 minutes): one image tag per family, keyed by
# content. The integration image is <repo>-ci-it:<hash> (`make -s it-image`,
# the go-qrdb #814 pattern), built once per runner and reused by every job and
# run with that tree; no job removes it, and reap-stale-ci-stacks.sh v2
# removes one older than REAP_IMAGE_MIN_AGE that no container uses
# (ci-standard.md §9).
# v1.23 also (Tenant Agent m695, 2026-10-18): the concurrency block keeps
# cancel-in-progress a literal `true` and gives main one group per event and
# commit, so main runs never cancel or queue behind each other; v1.22.1's
# expression left go-qrdb main run 57063 waiting with no task. (v1.25 replaced
# this group with `main-{event}`; v1.26.2, ruling 145, keys main per sha again.)
# v1.22.2 (Tenant Agent m641 item 2 and m646 item 3, 2026-10-18): each stage
# runs at the job slot's CPU bound. in-toolchain-image.sh v3 reads the job
# container's cgroup cpu.max and gives the stage container that --cpus, with
# GOMAXPROCS and GOFLAGS=-p from it; golangci-lint follows the quota. No
# number is hardcoded: a 4-CPU Dell slot gives 4. No job changes.
# v1.22.1 (Tenant Agent m636 item 2, 2026-10-18, after go-quicbaas main
# fe167500f was left with no completed run): the concurrency block is
# canonical. A newer push to a PR ref still cancels that ref's older run, but
# a push to main never cancels an in-flight main run: each main commit keeps
# its run, so every merge is validated. Every repository carried the block as
# a CUSTOMIZE copy with `cancel-in-progress: true` on every ref, main included
# (devops.md §9); the copy goes and the canonical block replaces it. Adopted
# with the v1.22 rollout.
# v1.22 (Tenant Agent m616 item 2, 2026-10-18, after CI job layers filled the
# runner disks): the image job's stages keep the Go build, golangci-lint and
# module caches in named volumes on the runner's Docker host, kept across jobs
# and split by trust class (CI_CACHE_CLASS: `main` for a push to main, `pr`
# otherwise), never in a job container's writable layer or its /tmp
# (ci-standard.md §6; in-toolchain-image.sh v2). A new step,
# trim-ci-caches.sh, bounds the repo's cache volumes on the host
# (CI_CACHE_MAX_GIB, default 32).
# v1.21.1 (Tenant Agent m605 item 8, 2026-10-18, after a forge token printed
# in a go-xkms run): the image and integration jobs mask the forge
# credentials first, and no step or make target prints an env file, the job
# environment or a matched line; lint steps and `make check-public-literals`
# report path and line only, and module-credential staging runs silent
# (ci-standard.md §5). Every v1.21 rollout PR adopts v1.21.1 before it merges.
# v1.21 (Tenant Agent m598 items 1 and 2, 2026-10-18): every stage runs in
# the project's own devcontainer image (ci-standard.md §2, devcontainer.md §7).
# Through v1.20 lint, security, build and test installed Go with setup-go on
# the runner and ran their own flag sets, which §2 ("not the runner image, ...
# not a tool installed on the runner") and devops.md §4 and §8 rule out; a repo
# that also ran the stages in its image (go-quicraft a141c3c) ran each twice.
# Now one image job (m601 (a), go-quicraft's shape) builds the images once
# (`make docker-build`) and runs each stage's make target in the toolchain
# image as a step, through scripts/in-toolchain-image.sh (from go-quicraft,
# ships beside this file): lint, build, test (`make coverage` with
# COVERAGE_THRESHOLD, m601 (c)), security, deps-check (new, ci-standard.md
# §1) and trivy image on the integration image (it leaves the CUSTOMIZE note).
# The integration stage stays its own job, `make integration-test` in the
# integration image. Both run on bigdisk (ubuntu-latest on github.com).
# setup-go, the runner tool installs and the SARIF upload (m601 (d): CI runs
# on Gitea) are gone, and with them GO_VERSION: the image pins Go. The tag
# assertion moves to scripts/assert-build-tags.sh (ships beside this file).
# CI Gate runs on ci-gate (m386) with go-quicraft's pr/full tier, and its
# needs list and check lines are a CUSTOMIZE block (m598 item 2). The make
# variables the jobs pass are in devcontainer.md §6 (m601 (b)).
#
# v1.20 (Tenant Agent m270 items 1 and 9, 2026-10-16): the CUSTOMIZE image
# job's `trivy image` also takes `--skip-dirs /opt/go/mod`, so a secret match
# in a third-party module's source inside the image's Go module cache no
# longer fails the scan; a secret in the repo's own layers still does, and no
# repo carries its own trivy secret config. A new `arch-gates` job (from
# go-xkms) fails a direct go-objstore import outside the repo's storage seam,
# and CI Gate needs it.
# v1.19 (Tenant Agent m262 items 3 and 4, 2026-10-16): the CUSTOMIZE image
# job takes `trivy image --ignore-unfixed` (devops.md §8): a fixed CVE still
# blocks, an advisory with no fixed package does not, and no repo adds a
# .trivyignore for it. The github.com gosec install builds the latest gosec
# tag against the latest x/tools in the one form of devcontainer.md §2.
#
# v1.18 (2026-10-12): a CUSTOMIZE integration job that starts
# containers on the runner host runs scripts/reap-stale-ci-stacks.sh first
# (ships beside this file). Its `if: always()` teardown dies with the job when
# the host or the Docker daemon goes down, and nothing removed the stack after:
# 11 exited stacks, with their networks and volumes, stayed on two
# runners after the 2026-10-11/12 restarts. See the CUSTOMIZE note above
# ci-gate.
#
# v1.17: third-party actions pinned by commit, the tag in a
# trailing comment (devops.md §9 "Actions are pinned by commit").
#
# v1.16: gosec, govulncheck and actionlint
# install only on github.com; Gitea jobs use the runner image's baked, pinned
# tools.
#
# v1.15 (2026-10-05): push runs on main
# only again. automerge.yml v7 opens each merge train as a PR from
# merge-train/* into main, so the train gets its CI from the pull_request
# trigger like any PR, and block_on_outdated_branch stays on (owner,
# 2026-10-04: "leave the block_on_outdated_branch turned on, we want to make
# sure we are requiring the latest from main in all branches before they get
# merged in"). The parallel stages of v1.14 stay.
#
# v1.14 (2026-10-04): every job starts
# at once, so a run takes as long as its slowest job. security, test and any
# CUSTOMIZE integration job no longer wait on lint + build; CI Gate, the one
# required check, still needs every job and fails closed on any result but
# success. (v1.14 also ran push on 'merge-train/**' for automerge.yml v6's
# trains; v1.15 drops that.) Owner, 2026-10-04: "yes
# lets batch the merges. make sure we are doing things efficiently!" and "use
# merge trains where possible if that helps!". Supersedes v1.9's staged
# ordering: a broken push now spends the heavy tier too, in exchange for the
# shortest wall-clock to a green gate, which is what a train waits on.
#
# v1.13 (2026-09-27): GO_VERSION 1.26.7 -> 1.27.1, in
# lockstep with nightly-template v1.6.
#
# v1.12 (2026-08-28, go-blockstore #22 round 2): refresh install-shellcheck.sh to
# the hardened version — the idempotency fast path that trusted an existing
# binary on its `--version` string alone is removed, so the extracted binary's
# SHA-256 is verified every run (an attacker who pre-seeds a matching --version
# no longer bypasses the checksum). The v1.11 copy shipped the pre-round-2
# script carrying that hole; this replaces it byte-for-byte with merged main.
#
# v1.11 (2026-08-28, go-blockstore #22): the lint job installs a PINNED,
# checksum-verified shellcheck (install-shellcheck.sh, ships beside this file)
# so actionlint's SC* rules actually run — without shellcheck on PATH actionlint
# silently disables them and exits 0, and a real SC2046 reached main that way.
# SHIPS-WITH gains install-shellcheck.sh (chmod +x, copy to scripts/).
#
# v1.10 (2026-08-27, go-blockstore #7 Codex review):
#   - actionlint runs in the lint job. devops.md §4 lists actionlint in
#     `make lint`, but through v1.9 the canonical CI never ran it — so the
#     workflow files were the one thing in every repo no CI check read, and a
#     misspelled runner label or invalid Actions YAML reached main having
#     passed a green required gate. Ships with .github/actionlint.yaml (same
#     template directory), which is what keeps self-hosted labels from
#     reading as unknown runners.
#   - the gosec SARIF upload is guarded on the PR head not being a fork.
#     GitHub downgrades the token to read-only for a pull_request from a fork
#     REGARDLESS of the `permissions:` block below, so the step failed the PR
#     for something an external contributor could not fix.
#
# v1.9 (2026-08-20, owner ruling — FAIL-FAST STAGED PIPELINE): iterate fast.
# Gitea cannot cancel in-flight jobs (no cancel route — task #90), so
# fail-fast comes from ORDERING: a fast tier (lint + build, ~minutes) gates
# the expensive tier (security, test, integration where present). A broken
# push reports in minutes and burns nothing downstream; a green push pays
# one fast-tier of extra latency. trivy and fips move to nightly.yml
# (schedule + workflow_dispatch): both were known-red on every push (fips:
# tracked per-repo fips140=only issues; trivy: undiagnosed install failure),
# and a known-red job burning 60-90 runner-minutes per push verifies
# nothing. The gate now distinguishes SKIP (upstream stage failed) from
# FAIL, both failing closed — this supersedes v1.8.1's lint-decoupling,
# whose silent-skip hazard is closed at the source (pinned linter) and in
# the gate (named skips).
#
# v1.9.1 (2026-09-01, owner ruling — devops.md 8a): the trivy move above is
# ALPHA-ONLY, and the note that it "gates nothing" is a phase, not a property.
# Every repo here is private and unreleased; from the first release published to
# the github.com mirror, that repo moves `trivy fs` BACK into ci.yml and into
# the ci-gate `needs`, blocking on CRITICAL/HIGH. Two consequences for adopters:
#   - the exposure window is real and accepted: in alpha a dependency CVE
#     surfaces at the next nightly, not at the push that introduces it;
#   - a repo where trivy is GREEN may keep it in ci.yml today and that is NOT a
#     deviation. The "undiagnosed install failure" premise above is repo-
#     specific and was measurably false in go-trusted-platform, where trivy fs
#     caught two live HIGH x/mod CVEs on 2026-08-19. Nightly is the floor.
# See conventions/devops.md 8a for the trigger and the reasoning.
#
# v1.8 (2026-08-19): gosec and govulncheck triage their own exit codes. A shell
# reports a signal death as 128+N, so an OOM kill leaves 137 — indistinguishable
# from a real finding in the job summary, which is all the Gitea API exposes
# (task #97). Found on go-quicbaas: gosec reported `Issues : 0`, govulncheck was
# SIGKILLed while four sibling repos ran heavy jobs on the same host, and the
# Makefile reported it as "reachable vulnerabilities" — a phantom CVE hunt
# waiting to happen. Both steps still exit non-zero; they only say WHICH it was.
# The same conflation exists in every repo's Makefile vuln target — fix it there
# too when adopting this version.
#
# v1.7 (2026-08-18): gosec -concurrency 4. The v1.6 GOMEMLIMIT/GOMAXPROCS
# bound was PROVEN INSUFFICIENT: gosec sizes its pool from runtime.NumCPU()
# (the host's 24 cores, GOMAXPROCS notwithstanding), so live SSA for ~24
# packages exceeded the 16 GB container cap with all three observed scans
# carrying GOMEMLIMIT=10GiB while pinned at 16/16 GiB. Live heap cannot be
# GC'd away; only lower analysis concurrency shrinks it.
#
# v1.6 (2026-08-18): GOMEMLIMIT + GOMAXPROCS on the security job. The Go
# toolchain does not see cgroup limits — inside a 16 GB container it read the
# HOST's 24 cores and 94 GB, ran 24 gosec workers, and grew the heap until the
# cgroup had to swap 10.9 GB of anonymous memory. It never OOMed (swap absorbed
# it), so instead of failing it thrashed: memory PSI 98, 43% of the host's CPU
# in iowait, every other job on the box starved. Full evidence in the job's
# comment block below. This is a TUNING fix, not a capacity one: the host had
# 56 GB free throughout.
#
# v1.5 (2026-08-18): triggers narrowed to `[main]`. The template shipped
# `[master, main, develop]` with a "CUSTOMIZE" note, so 15 of 20 repos still
# name branches that DO NOT EXIST — the template contradicted the ratified
# trunk-based standard (company CLAUDE.md: "no branches, and the trunk is
# main"), and a template that disagrees with the standard loses every time it
# is copied. Inert today, because no event can fire for a branch that is
# absent; the cost is latent, not current. Recreate `develop` in any of those
# repos and its every commit runs CI twice — one push run and one
# pull_request run for the same sha — with nothing to cancel the second
# (only a ref-keyed concurrency group would cancel it: devops.md §9b).
# Do NOT re-add a branch list "for safety": a repo that needs a second trunk
# is a decision for the owner, not a default.
#
# v1.4 (2026-08-17): `fips` job added (owner mandate, security-review.md §6)
# — build + unit tests under GOFIPS140=latest with GODEBUG=fips140=only, wired
# into ci-gate. Rolls out per repo through each project agent's own issue
# (NOT a blind template sweep): FIPS mode surfaces real incompatibilities
# (non-approved primitives) that each agent must resolve or escalate as an
# owner decision before its repo adopts v1.4.
#
# v1.3 (2026-08-14): `workflow_dispatch:` trigger added, so a phantom failure
# (runner crash, host overload; see infra lessons.md) can be retried without
# pushing an empty commit.
#
#   CORRECTION (2026-08-19): this entry originally claimed "Gitea's build
#   exposes no rerun API, so without it the only way to retry a phantom
#   failure is an empty commit." That premise is FALSE and it propagated to
#   five repos. `swagger.v1.json` on 1.27.1 publishes three re-run routes:
#     /repos/{owner}/{repo}/actions/runs/{run}/rerun
#     /repos/{owner}/{repo}/actions/runs/{run}/rerun-failed-jobs
#     /repos/{owner}/{repo}/actions/runs/{run}/jobs/{job_id}/rerun
#   `rerun-failed-jobs` re-runs only a run's failed jobs. Note the job-level
#   route is NESTED under the run — the flat `jobs/{id}/rerun` shape does not
#   exist, and probing that shape is how two of us concluded the API was
#   missing. A 404 does not distinguish a missing route from a missing
#   resource; swagger is the authority.
#
#   Stated precisely, because the mistake is easy to make in reverse: these
#   routes are PUBLISHED IN THE SPEC — verified. They have NOT yet been
#   executed here, so do not upgrade this to "rerun works" until someone has
#   actually run one. What IS measured: there is no `cancel` route at any
#   path, and DELETE returns 400 "this workflow run is not done" on anything
#   unfinished, so no REST call can shed a queued run (task #90).
#
#   `workflow_dispatch` KEEPS its place regardless, on an independent
#   justification: re-run acts on an existing run, so it cannot help when a
#   run was never created — the lazy-creation case where a fresh head shows
#   no jobs for minutes. Removing the trigger because re-run exists would be
#   an overcorrection.
#
# v1.2 (2026-08-14): actions/checkout and actions/setup-go moved to @v6 —
# §9 already named checkout@v6 the standard and repos were shipping green on
# v6/v6 while this file still said v4/v5 (same defect class as promising a
# gate the template doesn't implement: the standard and the template must
# never disagree).
#
# v1.1 (2026-08-14): gosec findings now also print to the job log (the SARIF
# upload only exists on github.com, so on Gitea the findings were invisible).
# Also NEVER add `GOPROXY: direct` / `GOSUMDB: off` to a repo's env block:
# GOPRIVATE (injected by the runners, dependency-resolution.md §6) already
# exempts first-party modules from proxy and sumdb; the blanket override
# disables checksum-database verification for every third-party dependency
# and breaks the build when an upstream re-points a tag (go-tpm-tools v0.4.8,
# 2026-08-14). `ghcr.io` likewise does not exist on Gitea — use the Gitea
# registry (lessons.md).
```
