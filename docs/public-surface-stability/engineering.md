# Public surface stability — engineering

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-10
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
4. With `SURFACE_FREEZE` unset, the gate passes whatever it found. With
   `SURFACE_FREEZE=1`, an incompatible change, or releases it could not
   list, fetch or load, fails it. Any other value of `SURFACE_FREEZE` fails
   it.

`TestPublicSurfaceAPIDiff_Classify` drives the same code on two throwaway
modules in both states: a compatible change passes in both, an incompatible
change reports when unset and fails when set, and a module with no release
is skipped with its reason. `TestPublicSurfaceAPIDiff_Unreachable` shows
that a release which cannot be listed, fetched or loaded is reported when
unset and fails when set.

The gate needs the module proxy, or a module cache that already holds the
previous releases. The `golang.org/x/exp` and `golang.org/x/tools`
requirements are in the gates module only; the root module still requires
only `golang.org/x/sys`.

## Golden sealed blobs

`testdata/golden-blobs/<release>/` holds the contract-v1 vectors that
`<release>` shipped (`root-key.json`, `software-provider.json`), copied
unchanged from its module zip. Each vector carries its test key material: a
fixed byte pattern, never a real key. `testdata/golden-blobs/RECORD.md` names,
for each directory, the release and the command that produced it.

`golden_blobs_test.go` opens every vector of every directory through the
current code: the root-key path (`unprotectRootKey`, then the sealed value)
and the software-provider path (`Unprotect`, then a `Sealed`'s `Open`), and
compares the plaintext. A blob it cannot open fails the test whatever
`SURFACE_FREEZE` says: the freeze setting governs only the exported-API diff.

To add the blobs of a new release:

```sh
make golden-blobs TAG=v0.13.0-alpha
```

`scripts/golden-blobs.sh` fetches the module at `TAG` through the module
proxy, copies its `testdata/contract-v1/` vectors into
`testdata/golden-blobs/TAG/`, and adds the release's row to `RECORD.md`. It
refuses a release that ships no vectors.

## Consumer check

`make consumer-check TAG=...` (`scripts/consumer-check.sh`) builds and runs a
throwaway consumer of the root module at `TAG`; with `MODULE=backends/<m>` it
builds every package of that backend module at its tag and checks that it
selects the root release it requires. `MODULE` must be one of
`BACKEND_MODULES`, so the check reaches every backend module.

The release workflow (`.github/workflows/release.yml`, job `consumer`) runs
it on each root tag `v*`, and its failure fails the release. The workflow is
not triggered by the path-prefixed backend tags, so a backend module's tag is
checked by running `make consumer-check TAG=... MODULE=backends/<m>` after
`make release-tag-modules`; running it from the workflow on those tags is
still to do. The check has no unfrozen mode.

## Testing the frozen state

```sh
SURFACE_FREEZE=1 make lint-gates
SURFACE_FREEZE=1 make test-enclave
```

Either one fails on an incompatible change today, because the freeze has not
come; that is the expected result, and the reason the setting stays unset.
