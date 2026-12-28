# Public surface stability — API

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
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
| `SURFACE_FREEZE=1` | Arms the exported-API diff, the only guard it controls: an incompatible change, or a release it cannot list, fetch or load, fails `make lint-gates`. Empty (as on `main`) or `0`, the diff only logs them; any other value fails it. The golden sealed blobs and the consumer check fail whatever its value |
| `make lint-gates` | Runs the exported-API diff of every module, with the other repository gates |
| `make test-enclave` | Runs the golden sealed-blob test with the root package's unit tests |
| `make golden-blobs TAG=vX.Y.Z[-pre]` | Copies the contract vectors that the release `TAG` shipped into `testdata/golden-blobs/TAG/`, less any `derived_key`, and adds the release to `testdata/golden-blobs/RECORD.md`. Refuses a release that ships no vectors |
| `make integration-test-public-surface-stability` | Checks that `RECORD.md` and the release directories beside it name the same releases, and that each directory holds its vectors |
| `make consumer-check TAG=vX.Y.Z[-pre] [MODULE=backends/<m>]` | Builds and runs a throwaway consumer of the root at `TAG`; with `MODULE`, builds every package of that backend module at version `TAG` (the version alone, without the `backends/<m>/` prefix) and checks that it selects the root release its `go.mod` requires |
