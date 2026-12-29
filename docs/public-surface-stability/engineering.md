# Public surface stability — engineering

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Exported-API diff

`build/ci/buildgates/public_surface_apidiff_test.go` holds the gate. For the
root module and each module in the `Makefile`'s `BACKEND_MODULES`:

1. It lists the module's published versions (`go list -m -versions`) and
   takes the highest as the previous release. A module with no published
   version is skipped, and the log says why.
2. It fetches that release from the module proxy (`go mod download`), loads
   every non-`internal`, non-`main` package of the release and of the working
   tree with `golang.org/x/tools/go/packages`, and compares each pair with
   `golang.org/x/exp/apidiff`.
3. A package removed from the module is incompatible; a package added is
   compatible. Each change is logged as compatible or incompatible.
4. With `SURFACE_FREEZE` unset or `0`, the gate passes whatever it found.
   With `SURFACE_FREEZE=1`, an incompatible change, or releases it could not
   list, fetch or load, fails it. Any other value of `SURFACE_FREEZE` fails
   it. A working tree it cannot load fails it in both states.

`TestPublicSurfaceAPIDiff_Classify` drives the same code on two throwaway
modules in both states: a compatible change passes in both, an incompatible
change reports when unset and fails when set, and a module with no release
is skipped with its reason. `TestPublicSurfaceAPIDiff_Unreachable` shows
that a release which cannot be listed, fetched or loaded is reported when
unset and fails when set. `TestPublicSurfaceAPIDiff_FreezeSetting` checks
that only empty, `0` and `1` are accepted, and
`TestPublicSurfaceAPIDiff_ModuleDirs` that a working tree with no module
fails and that the module list holds the root and the backend modules.

The gate needs the module proxy, or a module cache that already holds the
previous releases. The `golang.org/x/exp` and `golang.org/x/tools`
requirements are in the gates module only; the root module still requires
only `golang.org/x/sys`.

## Golden sealed blobs

`testdata/golden-blobs/<release>/` holds the contract-v1 vectors that
`<release>` shipped (`root-key.json`, `software-provider.json`), copied
from its module zip. Each vector carries its test key material: a fixed byte
pattern, never a real key. No file stores the HKDF output of that material
(`derived_key`): the test derives it from `root_key` when it runs, and the
copy drops the field from a release that shipped it. `testdata/golden-blobs/RECORD.md` names,
for each directory, the release and the command that produced it.

`golden_blobs_test.go` opens every vector of every directory through the
current code: the root-key path (`unprotectRootKey`, then the sealed value)
and the software-provider path (`Unprotect`, then a `Sealed`'s `Open`), and
compares the plaintext. A blob it cannot open fails the test whatever
`SURFACE_FREEZE` says: the freeze setting governs only the exported-API diff.
The reader also opens envelope version 3 vectors; a release directory holding
them is added after the first release that ships them.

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
the one it prepares, and refuses while that release has no vector files or no
row in `RECORD.md`. The blobs of `rc.1` therefore have to be on `main` before
`rc.2` is prepared. A version whose pull request merged but that was never
tagged on `dev` shipped no blobs, so it is passed over. The check proves that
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
SURFACE_FREEZE=1 make lint-gates
```

`make lint-gates` runs the gates module in `build/ci/buildgates`, whose
exported-API diff (`TestPublicSurfaceAPIDiff`) is the only reader of
`SURFACE_FREEZE`. Frozen, it fails on an incompatible change today, because
the freeze has not come; that is the expected result, and the reason the
setting stays unset. `make test-enclave` does not read the setting: the
golden sealed-blob test fails on a blob it cannot open in both states, and
the consumer check, which no workflow but the release workflow runs, and
which `make consumer-check TAG=...` runs by hand, has no unfrozen mode.
