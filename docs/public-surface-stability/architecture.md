# Public surface stability — architecture

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2027-01-02
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## The freeze setting

One setting arms the freeze: the `SURFACE_FREEZE` make variable, defined
empty in the `Makefile` and exported to every recipe; the exported-API diff is
its only reader. The definition is a default (`?=`), so a value in the
environment or on the `make` command line, even an empty one, takes its place.
It is unset
on `main` and stays unset, through every release candidate, until the go-enclave
release that the platform's production release of version 1 ships. That release
sets it to `1` in the `Makefile` in its release commit.
Nobody else sets it, and nothing sets it in a workflow.

The setting governs the exported-API diff gate only. The golden sealed-blob
test fails on any blob it cannot open in both states.

| `SURFACE_FREEZE` | The exported-API diff gate finding an incompatible change |
|---|---|
| empty or `0` (today) | Runs, logs what it found, passes |
| `1` | Runs, logs what it found, fails the build |

The guard's own tests hand it each state as an argument, so they exercise the
frozen one whatever the setting is. Any
value other than empty, `0` or `1` fails the guard: a typo must not disarm it.
A comparison the gate cannot make fails it in both states, so a pass always
means that the APIs were compared.

## The guards

| Guard | Where | What makes it fail |
|---|---|---|
| Exported-API diff | `build/ci/buildgates` (`TestPublicSurfaceAPIDiff`), run by `make check-public-surface` | Always: a release that cannot be listed, fetched or loaded, an empty release list for a module not marked as unpublished, or a working tree that cannot be loaded. Only when frozen: an incompatible change against the previous release of the root module or of a module in the `Makefile`'s `BACKEND_MODULES`. The previous release is the highest published version, or, on a root release tag, the one before the tag |
| Golden sealed blobs | The root package (`TestGoldenBlobs_Open`), run by `make test-enclave` | A blob in `testdata/golden-blobs/` that the current code does not open to its plaintext, or a release directory there that lacks a vector file, has one with no vectors, gives two vectors one name or holds fewer than four vectors, counted for each release on its own, or no release directory there at all, frozen or not. `scripts/release.sh` also refuses to prepare a release while the one before it, if it was tagged, has no blobs there |
| Consumer check | `make consumer-check`, run by the release workflow on each root tag `vX.Y.Z` once its Verify job passes (job `consumer`) and, with `MODULE=backends/<m>`, on each backend module tag `backends/<m>/vX.Y.Z` (job `module-consumer`) | For the root: the throwaway consumer program does not build or run at the tag. For a backend module: any of its packages does not build, or it does not select the root release it requires |
| Deprecation check | `build/ci/buildgates` (`TestDeprecation_EveryDeprecatedIdentifierHasAChangelogEntry`), run by `make check-buildgates` | An exported identifier of a published package that is marked `Deprecated:` and that no entry under `### Deprecated` in `changelog.d/` or `CHANGELOG.md` names, frozen or not |

The consumer check runs on a tag that already exists, so it has no unfrozen
mode: it fails the release whenever it fails.

## Why one setting

The surfaces are promised together, so they freeze together. Only the
exported-API diff needs a switch: before the freeze an incompatible API change
is allowed, while a blob the current code cannot open, a release that does
not build or a deprecation the changelog does not name is a defect in any
state, so those three guards are always armed. The setting lives in the `Makefile`, so the commit of that release
changes one line and the commit's diff shows it.

## What the guards do not cover

Unexported identifiers, `internal/` packages and test files are not public.
The integration suite and `build/ci/buildgates` are not shipped to callers.

The exported-API diff type-checks each module for the operating system and
architecture it runs on, with no custom build tag, so it does not see a change
to a name that only another platform builds. It compares declarations, not
behavior: a function that keeps its signature and returns another error passes.
The golden sealed blobs cover the releases that have a directory in
`testdata/golden-blobs/`, not every release.
