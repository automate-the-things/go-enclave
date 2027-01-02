# Public surface stability — API

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2027-01-02
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

This feature adds no exported identifier. Its interface is the version of
each public surface and the make targets that guard them.

## Versions

| Surface | Module path | Tag form |
|---|---|---|
| Root module, with `providertest` and `backendtest` | `github.com/jeremyhahn/go-enclave` | `vX.Y.Z[-pre]` |
| AMD SEV backend | `github.com/jeremyhahn/go-enclave/backends/amdsev` | `backends/amdsev/vX.Y.Z[-pre]` |
| OP-TEE backend | `github.com/jeremyhahn/go-enclave/backends/armtrustzone` | `backends/armtrustzone/vX.Y.Z[-pre]` |
| Intel TDX backend | `github.com/jeremyhahn/go-enclave/backends/inteltdx` | `backends/inteltdx/vX.Y.Z[-pre]` |
| TPM 2.0 provider | `github.com/jeremyhahn/go-enclave/backends/tpm` | `backends/tpm/vX.Y.Z[-pre]` |
| Sealing envelope | — | [Blob contract v1](../sealing/engineering.md#blob-contract-v1), which holds envelope versions 0, 2 and 3; a new seal writes 3 |

Versions follow [Semantic Versioning 2.0.0](../reference/semver-2.0.0.md). The
sealing envelope is numbered on its own:
see [Envelope version](../sealing/engineering.md#envelope-version).

## Make targets and settings

| Target or setting | Effect |
|---|---|
| `make check-public-surface [SURFACE_RELEASE=vX.Y.Z[-pre]]` | Runs the exported-API diff of every module against its previous release and prints what it finds; needs the module proxy. A release it cannot list, fetch or load, or a working tree it cannot load, fails it. `SURFACE_RELEASE` is the root release being cut: the root module is then compared with the version before it. The release workflow sets it. It must be a full version, `vX.Y.Z` with an optional pre-release part (`v0.13.0-alpha`); empty means that no release is being cut, and any other value, such as `v1` or `0.13.0`, fails the target |
| `SURFACE_FREEZE=1` | Arms the exported-API diff, the only guard it controls: an incompatible change fails `make check-public-surface`. Empty (as on `main`) or `0`, the diff only logs the change; any other value fails it. The golden sealed blobs, the consumer check and the deprecation check fail whatever its value |
| `make lint-gates` | Runs the diff's own tests and the deprecation check, offline, with the other repository gates; it does not compare the modules with their releases |
| `make test-enclave` | Runs the golden sealed-blob test with the root package's unit tests |
| `make golden-blobs TAG=vX.Y.Z[-pre]` | Copies the contract vectors that the release `TAG` shipped into `testdata/golden-blobs/TAG/`, less any `derived_key`, and adds the release to `testdata/golden-blobs/RECORD.md`. Refuses a release that ships no vectors. `make release-alpha`, `make release-candidate` and `make release` refuse to prepare a release while the one before it, if it was tagged, is not recorded this way |
| `make integration-test-public-surface-stability` | Checks that `RECORD.md` and the release directories beside it name the same releases, and that each directory holds its vectors |
| `make consumer-check TAG=vX.Y.Z[-pre] [MODULE=backends/<m>]` | Builds and runs a throwaway consumer of the root at `TAG`; with `MODULE`, builds every package of that backend module at version `TAG` (the version alone, without the `backends/<m>/` prefix) and checks that it selects the root release its `go.mod` requires |
