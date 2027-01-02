# Public surface stability — engineering

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2027-01-02
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Exported-API diff

`build/ci/buildgates/public_surface_apidiff_test.go` holds the gate. For the
root module and each module in the `Makefile`'s `BACKEND_MODULES`:

1. It lists the module's published versions (`go list -m -versions`) from
   `https://proxy.golang.org`, whatever `GOPROXY` the caller has, and takes
   the highest as the previous release: a module cache served as a proxy
   lists only the versions it holds. With `SURFACE_FREEZE=1` the previous
   release is the highest version from `v1.0.0` on that has no pre-release
   part; a module that has none yet keeps the highest version. An empty list is a failure, except for a
   module named in the test's `surfaceUnpublished`: that one has no release
   yet, so it is skipped, and the log says why. For it, an empty list and the
   proxy's 404 or 410 both say that there is no release; any other error, or
   a 404 that reports a lookup that timed out, is a failure. A new module is
   added there and removed once its first tag exists.
2. It fetches that release with the caller's `GOPROXY` (`go mod download`), copies
   it out of the read-only module cache, loads
   every non-`internal`, non-`main` package of the release and of the working
   tree with `golang.org/x/tools/go/packages`, and compares each pair with
   `golang.org/x/exp/apidiff`.
3. A package removed from the module is incompatible; a package added is
   compatible. Each change is logged as compatible or incompatible.
4. With `SURFACE_FREEZE` unset or `0`, an incompatible change is logged and
   the gate passes. With `SURFACE_FREEZE=1` it fails, unless an
   [approved break](#approved-breaks) names the change. Any other value of
   `SURFACE_FREEZE` fails it.
5. A comparison it cannot make fails it in both states: a release it cannot
   list, fetch or load, or a working tree it cannot load. A list, a download
   and the load of either tree, which may fetch dependencies, are each tried
   three times, 10 and then 20 seconds apart, and each attempt ends after 60
   seconds. An empty list that step 1 calls a failure is tried again too.

Its go commands use the caller's module cache and a temporary `GOPATH`,
because the go command writes the checksum database's state under `GOPATH`.

`make check-public-surface` runs the gate, verbosely, so the log shows every
change it found. It needs the module proxy, and `make lint-gates` runs with no
network, so it is not part of that target, of `make ci-lint` or of
`make ci-fast`. It runs in two places, each a step with a network:

- the Lint Gates job of `.github/workflows/ci.yml`, on a pull request only, and
  not while it is held: it is a draft, conflicts with its base, has changes
  requested at its head or carries a label in the workflow's `HOLD_LABELS`. A
  merge queue run and a run on `main` depend on nothing outside the tree;
- the `gate` job of `.github/workflows/release.yml`, on a root release tag.

The comparison reads public modules, so the step passes no forge settings:
both steps set `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_0`, `GIT_CONFIG_VALUE_0`
and `GOPRIVATE` to the empty string, and `scripts/in-toolchain-image.sh`
forwards only values that are not empty.

At a release tag the proxy may already list the tag itself, and comparing it
with itself finds nothing. The release workflow therefore passes the tag as
`SURFACE_RELEASE`, and the root module is compared with the greatest listed
version below it in semantic-version order, whether or not the proxy lists
the tag yet. Frozen, step 1 chooses among the versions below the tag. The setting applies to the root module only. A value that is not
a version `vX.Y.Z[-pre]` fails the gate; empty means that no release is being
cut.

The gate's own tests are named `TestPublicSurfaceAPIDiff_*`, need no network
and run in `make check-buildgates`:

| Test | What it shows |
|---|---|
| `_Classify` | On two throwaway modules, in both states: a compatible change passes, an incompatible one is reported when unset and fails when set, and a module with no release is skipped with its reason |
| `_Unreachable` | A release that cannot be listed, fetched or loaded fails in both states |
| `_PreviousRelease` | Which listed version is the previous release, with and without `SURFACE_RELEASE`, unfrozen and frozen |
| `_Unpublished`, `_ListAnswers` | Only a module in `surfaceUnpublished` may have no version, and only on an answer that says so; a failed list and an unexpected empty one are tried again. `_ListAnswers` runs the real go command against a local proxy that gives each answer |
| `_Retries` | Three attempts, their waits, and the last error returned |
| `_AgainstAPublishedTree` | The whole path, offline: this tree, served by a local module proxy, has no change against itself. No go command uses the caller's `GOPATH`, all use the caller's module cache, and only the list is sent to the public proxy |
| `_SurvivesOneFailureEach` | The same comparison passes when the first list, the first download and the first load of each tree fail |
| `_CallersModuleCache` | A module cache that is only `GOPATH`'s default is still the one used |
| `_FreezeSetting`, `_ReleaseSetting` | The values the two settings accept |
| `_ModuleDirs` | A working tree with no module fails, and the module list holds the root and the backend modules |
| `_MakeTarget`, `_ReleaseGateStep` | The target runs the gate alone, outside the offline gates, and the release workflow's step passes the tag, runs on its exact condition and sets the four forge settings empty; `TestCIGateTiersMatchTheJobs` holds the step in `ci.yml` |
| `_GitTakesEmptySettings` | git reads an empty `GIT_CONFIG_COUNT` as no setting |

The `golang.org/x/exp` and `golang.org/x/tools` requirements are in the gates
module only; the root module still requires only `golang.org/x/sys`.

### Approved breaks

`docs/public-surface-stability/approved-breaks.json` is the list of approved
breaks; the [architecture](architecture.md#approved-breaks) says which entries
the diff reads. `build/ci/buildgates/approved_breaks_test.go` reads and checks
it. An entry is an object with six strings, all required:

| Field | What it holds |
|---|---|
| `surface` | The module's path, as in `github.com/jeremyhahn/go-enclave/backends/tpm`, or `sealing envelope` |
| `change` | For a module, the text the gate prints after `incompatible: `, as in `A: removed` or `./providertest.B: removed`. For the sealing envelope, the name of a release directory of `testdata/golden-blobs/`, as in `v1.0.0` |
| `release` | The release that ships the break, `vX.Y.Z[-pre]`. A backend module has the root's version |
| `reason` | Why the break is needed |
| `replacement` | What to use instead |
| `approval` | The reference of the project owner's approval |

To add one for a module, run `SURFACE_FREEZE=1 make check-public-surface` on the change that
makes the break, copy the text of the incompatible change, and add the entry to
`breaks` in the same pull request. Each incompatible change needs an entry of
its own. When an update of `apidiff` words a change differently, its entry
matches nothing and fails, so the update corrects the entry's text.

To add one for the sealing envelope, run `make test-enclave` on the change that
makes the break, and add an entry to `breaks` for each release directory whose
vectors `TestGoldenBlobs_Open` no longer opens. Leave the vectors as they are.
[Golden sealed blobs](#golden-sealed-blobs) says what the entry accepts.

Its tests are named `TestApprovedBreaks_*`, need no network and run in
`make check-buildgates`:

| Test | What it shows |
|---|---|
| `_AcceptsItsChange` | On two throwaway modules, frozen: a removal fails, and passes with the entry that names it. Unfrozen, it is reported as without the entry |
| `_AcceptsNoOtherChange` | An entry for another change, another package of the module, another module or the sealing envelope does not accept the removal |
| `_EntryWithoutADifferenceFails` | Frozen, an entry for the module that matches no incompatible change fails |
| `_ReleasedEntryHoldsUntilItsReleaseIsCompared` | An entry of `released` is read until its release is the one compared with, and accepts nothing from then on |
| `_MissingFieldFails` | A part or a field that is missing, empty, repeated or unknown, a release that is not a full version and an unknown surface are refused |
| `_ListOfTheTreeIsValid` | The list in the tree is valid, whatever `SURFACE_FREEZE` says |

`release.sh` runs `scripts/approved-breaks.sh` in the commit that prepares a
release. The script moves each entry whose `release` is exactly the version
from `breaks` to `released`, and leaves the others in `breaks`, in their order.
It writes each moved entry as a **BREAKING** entry under `### Changed`, for the
feature `public-surface-stability`, or `sealing` for the sealing envelope:

```
- **BREAKING** public-surface-stability: `<change>` in <surface>; reason: <reason>; use instead: <replacement>; see [Upgrading](docs/README.md#upgrading).
- **BREAKING** sealing: the blobs of release `<change>` no longer open; reason: <reason>; use instead: <replacement>; see [Upgrading](docs/README.md#upgrading).
```

A changelog entry is one line of at most two sentences, so keep `reason` and
`replacement` to one sentence each. White space becomes one space, and one
final period is dropped. The script refuses an entry that does not make a valid
changelog entry, and names it; it also refuses a list that is missing or not
valid. A refusal changes no file. Write the upgrade steps too: a release with
a **BREAKING** entry needs them under `## Upgrading` in `docs/README.md`.

`release-check-tag.sh` runs the same script with `--check`, and refuses a
version while `breaks` still holds an entry for it.

Both modes refuse a version while `breaks` holds an entry for an earlier
release, by SemVer precedence: a release that is never cut moves no entry, and
its break would ship in the later version without its notes. The message names
each such entry and its release. Change its `release` to the version being cut.
An entry for a later version stays in `breaks` and passes.

The tests of the script run in `make check-scripts` and need `jq`:

| Test | What it shows |
|---|---|
| `TestScriptsApprovedBreaks_ReleaseMovesItsEntries` | The release commit moves the entries of its version only. A release with no entry changes neither the list nor the changelog, and a refused run changes no file |
| `TestScriptsApprovedBreaks_NotesNameTheBreakTheReasonAndTheReplacement` | The release notes hold each entry whatever characters it has, and an entry that makes no valid changelog entry is refused by name. A plain release names the breaks of its prereleases |
| `TestScriptsApprovedBreaks_RefusesAnEntryOfAnEarlierRelease` | Both modes refuse an entry for an earlier release, a prerelease of the same version included, and name it. An entry for the version being cut moves, and one for a later version stays |
| `TestScriptsApprovedBreaks_TagRefusedWithAnEntryNotMoved` | `release-check-tag.sh` refuses a version with an entry left in `breaks`, and a tree with no valid list |

## Golden sealed blobs

`testdata/golden-blobs/<release>/` holds the contract-v1 vectors that
`<release>` shipped (`root-key.json`, `software-provider.json`), copied
from its module zip. Each vector carries its test key material: a fixed byte
pattern, never a real key. No file stores the HKDF output of that material
(`derived_key`): the test derives it from `root_key` when it runs, and the
copy drops the field from a release that shipped it. `testdata/golden-blobs/RECORD.md` names,
for each directory, the release and the command that produced it.

`golden_blobs_test.go` opens every vector of every directory through the
current code: the root-key path (`unprotectRootKey`) and the software-provider
path (`Unprotect`), each followed by the sealed value and then by a `Sealed`'s
`Open` of the whole envelope, and compares the plaintext. A blob it cannot open
fails the test, unless an approved break names its release, whatever
`SURFACE_FREEZE` says: the freeze setting governs only the exported-API diff.
Each release directory must hold at least four vectors, counted for each
release on its own: one release's spare vectors do not make up for another's
missing ones. A release directory that gives two vectors one name fails too.
The reader also opens envelope version 3 vectors; a release directory holding
them is added after the first release that ships them.

The test always reads both parts of the list of
[approved breaks](#approved-breaks), and fails when it cannot read it. An entry
whose `surface` is `sealing envelope` names a release directory in `change`, and
turns the test around for that directory:

- The current code must refuse every vector there. One that opens, to its
  plaintext or to other bytes, fails the test and is named. An entry covers a
  whole release: none accepts a break of only some of its vectors.
- A refusal is an error that matches `ErrSealedAuthentication`,
  `ErrUnknownSealedVersion`, `ErrUnsupportedAlgorithm` or
  `ErrAlgorithmUnavailable`. Any other failure, such as locked memory running
  out, fails the test.
- Each vector must be intact: the reference decoder of `contract_v1_test.go`,
  which uses none of the package's sealing code, still opens it. A vector file
  that is missing or malformed, or a release with fewer than four vectors, fails
  as it does without an entry.

An entry that names no release directory fails the test. The vectors of a named
release stay in the tree, and its entry keeps its effect in `released`.

The tests of these rules use temporary directories and lists:

| Test | What it shows |
|---|---|
| `TestGoldenBlobs_ApprovedBreakIsRefused` | A release whose blobs no longer open fails, and passes with the entry that names it, in either part of the list. An entry of another surface does not accept it |
| `TestGoldenBlobs_EntryForABlobThatOpensFails` | Under an entry, a vector that opens, one that opens to other bytes and a failure that is no refusal each fail |
| `TestGoldenBlobs_EntryForAnUnknownReleaseFails` | An entry has to name a release directory exactly |
| `TestGoldenBlobs_EntryHidesNoDamagedVector` | A damaged vector, a damaged or missing vector file and a release below the minimum fail under an entry |
| `TestGoldenBlobs_UnreadableListFails` | A list that is missing or is not valid JSON fails |

Every release that `scripts/release.sh` cuts is recorded: alpha, candidate
and plain. The patch alphas that `release-on-push.yml` tags do not change
`VERSION` and are not recorded. Record a release after it is published and
before the next one is prepared:

```sh
make golden-blobs TAG=vX.Y.Z-alpha
```

`scripts/golden-blobs.sh` fetches the module at `TAG` through the module
proxy, copies its `testdata/contract-v1/` vectors into
`testdata/golden-blobs/TAG/`, and adds the release's row to `RECORD.md`. It
refuses a release that ships no vectors.

`release.sh` enforces this. Before it writes anything, it runs
`scripts/golden-blobs-check.sh` on the version in `VERSION`, the release before
the one it prepares, and refuses while either of that release's vector files is
missing or empty, or it has no row in `RECORD.md`. The blobs of `rc.1` therefore have to be on `main` before
`rc.2` is prepared. A version whose pull request merged but that was never
tagged on `dev` shipped no blobs, so it is passed over; when `dev` does not
answer whether it was tagged, `release.sh` refuses. The check proves that
the files are present; that they are the bytes the release shipped rests on
`make golden-blobs` and the review of its diff.

## Consumer check

`make consumer-check TAG=...` (`scripts/consumer-check.sh`) builds and runs a
throwaway consumer of the root module at `TAG`; with `MODULE=backends/<m>` it
builds every package of that backend module at its tag and checks that it
selects the root release it requires. `MODULE` must be one of
`BACKEND_MODULES`, so the check reaches every backend module.

The root module's consumer, `scripts/testdata/consumer`, runs both conformance
suites: `providertest.TestProvider` against the software provider and
`backendtest.TestBackend` against the default backend.
`TestScriptsConsumerCheck_ProgramUsesEverySDKPackage` in `build/ci/buildgates`
fails when a public package of the root module is missing from that program.

The release workflow (`.github/workflows/release.yml`) runs it on every
release tag, and its failure fails that release:

- A root tag `vX.Y.Z` runs Verify, Gate, Integration and Consumer, then
  Publish once all four pass; job `consumer` runs `make consumer-check` with `TAG` set to the tag Verify
  resolved.
- A backend module tag `backends/<m>/vX.Y.Z`, pushed by
  `make release-tag-modules`, runs job `module-consumer` alone. It refuses a
  tag that is not of that shape and runs
  `make consumer-check MODULE=backends/<m> TAG=vX.Y.Z`. There is no root
  release to verify, so the root jobs skip.

`TestReleaseWorkflow_ModuleTags` in `build/ci/buildgates` checks that both tag
shapes start the workflow, that each job runs on exactly one of them, and that
the root Consumer step is unchanged. `TestReleaseWorkflow_ModuleConsumerStep`
runs the `module-consumer` step against a stand-in `make`: it must pass
`MODULE` and `TAG` from the tag, fail when the check fails, and refuse a
malformed tag before running `make`. The check has no unfrozen mode.

## Test strategy

```sh
SURFACE_FREEZE=1 make check-public-surface
```

`make check-public-surface` runs the exported-API diff
(`TestPublicSurfaceAPIDiff`) of the gates module in `build/ci/buildgates`, the
only reader of `SURFACE_FREEZE`. It needs the module proxy. Frozen, it fails on
any incompatible change since the previous release that no approved break names;
the freeze has not come, so such a change is allowed today, and the setting
stays unset. `make test-enclave` does not read the setting: the golden sealed-blob test fails in both states on a blob it cannot open and whose release no approved break names, and
the consumer check, which no workflow but the release workflow runs, and
which `make consumer-check TAG=...` runs by hand, has no unfrozen mode.
