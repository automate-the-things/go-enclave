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
test fails in both states on any blob it cannot open, unless an approved break
names the blob's release.

| `SURFACE_FREEZE` | The exported-API diff gate finding an incompatible change |
|---|---|
| empty or `0` (today) | Runs, logs what it found, passes |
| `1` | Runs, logs what it found, fails the build unless an entry of the [approved breaks](#approved-breaks) names the change |

The guard's own tests hand it each state as an argument, so they exercise the
frozen one whatever the setting is. Any
value other than empty, `0` or `1` fails the guard: a typo must not disarm it.
A comparison the gate cannot make fails it in both states, so a pass always
means that the APIs were compared.

## The guards

| Guard | Where | What makes it fail |
|---|---|---|
| Exported-API diff | `build/ci/buildgates` (`TestPublicSurfaceAPIDiff`), run by `make check-public-surface` | Always: a release that cannot be listed, fetched or loaded, an empty release list for a module not marked as unpublished, or a working tree that cannot be loaded. Only when frozen: an incompatible change, against the previous release of the root module or of a module in the `Makefile`'s `BACKEND_MODULES`, that no approved break names; an approved break that matches no such change; a list of approved breaks that is not valid. The previous release is the highest published version, and for the root module on a root release tag the highest one below the tag. Frozen, only production releases from `v1.0.0` on count, as soon as the module has one |
| Golden sealed blobs | The root package (`TestGoldenBlobs_Open`), run by `make test-enclave` | A blob in `testdata/golden-blobs/` that the current code does not open to its plaintext, unless an approved break names its release; a blob of a release an approved break names that the current code does not refuse, or that is damaged; an approved break that names no release directory there; a list of approved breaks that cannot be read; or a release directory there that lacks a vector file, has one with no vectors, gives two vectors one name or holds fewer than four vectors, counted for each release on its own, or no release directory there at all, frozen or not. `scripts/release.sh` also refuses to prepare a release while the one before it, if it was tagged, has no blobs there |
| Consumer check | `make consumer-check`, run by the release workflow on each root tag `vX.Y.Z` once its Verify job passes (job `consumer`) and, with `MODULE=backends/<m>`, on each backend module tag `backends/<m>/vX.Y.Z` (job `module-consumer`) | For the root: the throwaway consumer program does not build or run at the tag. For a backend module: any of its packages does not build, or it does not select the root release it requires |
| Deprecation check | `build/ci/buildgates` (`TestDeprecation_EveryDeprecatedIdentifierHasAChangelogEntry`), run by `make check-buildgates` | An exported identifier of a published package that is marked `Deprecated:` and that no entry under `### Deprecated` in `changelog.d/` or `CHANGELOG.md` names, frozen or not |

The consumer check runs on a tag that already exists, so it has no unfrozen
mode: it fails the release whenever it fails.

## Approved breaks

A security fix may have to break a surface after the freeze. The project owner
approves each case, and the change that makes the break adds an entry to one
list, [approved-breaks.json](approved-breaks.json). The list has two parts:
`breaks` holds the entries whose release is not prepared yet, and `released`
the others. An entry moves in the commit that prepares its release. Both parts
are empty today.

Frozen, the exported-API diff accepts an incompatible change only when an entry
for that module names it, word for word. It reads every entry of `breaks`, and
an entry of `released` while the entry's release is above the version compared
with: the difference stays until that release is the previous one. An entry it
reads that matches no incompatible change fails the gate, so the list cannot
hold an approval that nothing needs. Unfrozen, the diff does not read the list.
No entry accepts a comparison that cannot be made.

The golden sealed-blob test reads both parts, always, frozen or not. An entry
for the sealing envelope names a release whose blobs the current code no longer
opens. The test then requires the current code to refuse every golden blob of
that release, so the entry fails as soon as one opens, and an entry that names
no recorded release fails too. The blobs stay in the tree, unchanged, and the
entry keeps its effect after it moves to `released`: a later release does not
open them again. The test first opens each of these blobs with the reference
decoder, which is independent of the package, so no entry hides a damaged one.

The frozen diff compares with the last production release, not with the
highest version. An alpha follows each push, and a comparison with that alpha
would no longer show an approved break once it is merged: its entry would match
nothing.

The list is valid when every entry has its six fields, a full version as its
release and a surface that exists: a module of the tree or the sealing
envelope. `make check-buildgates` checks this in both states.

The release scripts keep the two parts and the release notes in step. The
commit that prepares a release moves the entries of exactly that release from
`breaks` to `released`, and writes each into the release's section of
`CHANGELOG.md` with the change, the reason and what to use instead. A release
with no entry changes neither file. The notes of a plain release also name the
breaks of its prereleases, because its section folds theirs. A release is not
tagged while `breaks` still holds an entry for it or for an earlier release,
one that was never cut, so no approved break ships without its notes.

## Why one setting

The surfaces are promised together, so they freeze together. Only the
exported-API diff needs a switch: before the freeze an incompatible API change
is allowed, while a blob the current code cannot open and no approved break covers, a release that does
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
