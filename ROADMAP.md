# go-enclave roadmap

> **Status: REFERENCE** · Last verified: 2026-12-23
> Changes are proposed by docs-only PR. Agrees with [docs/SPEC.md](docs/SPEC.md), which lists every feature named below.

## Mission

go-enclave is an enclave abstraction layer for Go, plus a software memory enclave for hosts without enclave hardware; callers consume one interface and never a concrete type.
`Sealed` keeps contents encrypted at rest and opens them into a fresh enclave.
Its backends hold bytes in protected memory outside the normal world, at RAM speed, on nothing that wears out; keys, key operations and attestation belong to go-xkms ([SPEC scope](docs/SPEC.md#scope)).
What it owns and never does: [SPEC purpose](docs/SPEC.md#purpose) and [SPEC boundaries](docs/SPEC.md#boundaries).

## Milestones

- First public release — shipped as `v0.13.0-alpha` with the backend alpha tags — criteria: [SPEC release criteria](docs/SPEC.md#release-criteria)
- [v0.10.0 dev complete](../../milestone/39) — target kind: dev complete

## Complete

- **memory-enclave** — `Memory`: sized and copying constructors, `Freeze`, typed `Destroy` and release reporting, the OS layer on `golang.org/x/sys`, fork exclusion and opt-in `HardenProcess` — [#1](../../issues/1) — done
- **locked-memory-budget** — mandatory admission in locked pages, `RLIMIT_MEMLOCK` discovery, runtime retune, the process allocator, a guarded refusal path — [#2](../../issues/2) — done
- **sealing** — `Sealed` encrypted at rest, the two-mode provider seam, budgeted and frozen opens, context-taking provider calls, KEK rotation, key-schedule erasure, typed provider options, FIPS 140-only fakes — [#15](../../issues/15) — done
- **shutdown-sweep** — cooperative `WipeAll(ctx)` that waits on borrows and reports a typed `SweepError` — [#18](../../issues/18) — done
- **provider-conformance** — `providertest` verifies a provider retains nothing, sweeps file-backed mappings and fails closed — [#64](../../issues/64) — done
- **backends** — the backend seam: registry, injection, capabilities, `Allocator` as the locked-memory backend, sealing wiring — [#135](../../issues/135) — done
- **backend-conformance** — `backendtest`, typed errors and `memscan` fail closed — [#146](../../issues/146) — done
- **build-and-release** — pinned tools and Makefile-driven CI, changelog fragments, the integration suite, `make release`, `make release-candidate` and `make release-alpha`, one per release kind, with `make release-tag` after the merge, an `-alpha` pre-release of the root module for each green push to `main` (`release-on-push.yml`), release safety and build gates, signed releases — [#48](../../issues/48) — done
- **backend-detection** — `Detect`, on an explicit call from `main`, selects the most secure of the registered backends by the rank each reports, the memory enclave when nothing else is usable — [#190](../../issues/190) — done
- **enclave-interface** — the one public interface callers consume; constructors return it — [#138](../../issues/138) — done
- **linux-secretmem** — a Linux-only software backend on `memfd_secret(2)`, ranked above the memory enclave and below every hardware backend — [#261](../../issues/261) — done
- **open-in-secretmem** — `Sealed.OpenIn` decrypts straight into a linux-secretmem handle's pages, with no scratch enclave or import — [#263](../../issues/263) — done
- **public-release** — the first public release shipped as `v0.13.0-alpha`, cut from `main` with `make release-alpha` through its tag workflow, with the nested backend alpha tags `backends/<module>/v0.13.0-alpha` for every backend module; the published commit is the tag's commit on `main` ([release criteria](docs/SPEC.md#release-criteria)) — [#548](../../issues/548) — done
- **public-surface-stability** — exported API of every module, the sealing envelope and the conformance suites listed with versions; additive-only from the platform's version 1 freeze; guarded by an exported-API diff (it only reports until `SURFACE_FREEZE` is set), golden sealed blobs and the consumer check of every release tag — [#681](../../issues/681) — done

## Now

- **keyprotector-providers** — narrowed to the memory provider (`SoftwareProvider`) and the `KeyProtector` seam, both shipped; next is removing the TPM and TrustZone providers, whose callers move to go-xkms ([key-operation API removal](docs/SPEC.md#key-operation-api-removal), planned) — [#264](../../issues/264) — open
- **arm-trustzone** — the secure-world memory backend, the only backend that keeps material outside the normal world: secure-world RAM through trusted-firmware's vault trusted application, on main, at a target of microseconds per access, for short-lived open/use/close; today the nested module `backends/armtrustzone` passes `backendtest` on an OP-TEE fixture, and `Random` fills normal-world pages from the trusted application, readable by the normal-world process and kernel; with `WithVaultGroup`, `VaultBackend.Import` keeps material, 1 to 4096 bytes per item, in the vault trusted application's secure-world RAM, run so far only against the fake TEE; the benchmark harness records open/use/close per second and per-access latency on the OP-TEE fixture (fixture figures, not hardware figures); next, planned, are the fixture image that carries the vault trusted application, conformance and benchmarks over vault handles on it, and the i.MX 95 figures (targets: thousands of open/use/close per second, microseconds per access); design [docs/backends/architecture.md](docs/backends/architecture.md#arm-trustzone) — [#549](../../issues/549) — open
- **confiner-sev-snp** — the `Confiner` capability for a process inside an AMD SEV-SNP guest: the nested module `backends/amdsev`, whose handles are the root's locked-memory enclaves, refusing with a typed error outside an SNP guest; it returns no evidence (go-xkms `confidential-vm-provider`); hardware acceptance on SEV and SEV-ES guests is the `amd-sev` job (`make integration-test-amd-sev`): the refusal there and on the host, and a host scan of the VMM's memory that does not find the guest's needle, with a plain KVM control that does; hardware acceptance on SEV-SNP is `backendtest` and the host scan inside an SNP guest on the project's own SEV-SNP host (`amd-sev-snp` job); cloud acceptance in a provider SEV-SNP guest runs only when an account is configured; design [docs/backends/architecture.md](docs/backends/architecture.md#amd-sev-snp) — [#523](../../issues/523) — open
- **confiner-tdx** — the `Confiner` capability for a process inside an Intel TDX trust domain: the nested module `backends/inteltdx`, whose handles are the root's locked-memory enclaves, refusing with a typed error outside a trust domain with debugging off; it returns no evidence (go-xkms `confidential-vm-provider`); the module is in the tree, its hardware suite is not written; design [docs/backends/architecture.md](docs/backends/architecture.md#intel-tdx) — [#550](../../issues/550) — open: fixture acceptance on recorded trust-domain samples; hardware acceptance in a trust domain on a host of the project's own; cloud acceptance in a provider TDX guest when an account is configured
- **maintenance** — the standing maintenance row: dependency updates (dependabot and manual bumps) and CI configuration (`ci.yml` template adoptions, workflow fixes) land from its standing row branch; no dependency or CI branch lives outside it; it never closes and gates no release — [#551](../../issues/551) — open
- **enclave-aead-parameters** — the sealing AEAD and KEK derivation recorded in every sealed blob: `WithAEAD`, `WithKEKDerivation` and `Sealed.Parameters` work today with AES-256-GCM and HKDF-SHA-256/384/512; ChaCha20-Poly1305 has a reserved identifier and is refused with `ErrAlgorithmUnavailable`, and remains — [docs/sealing/engineering.md](docs/sealing/engineering.md#sealing-parameters) — [#688](../../issues/688) — open
- **sbom** — every release publishes a signed CycloneDX JSON SBOM for each artifact it ships, attached to the GitHub release; every PR checks the licences of all resolved dependencies against `docs/licence-allowlist`, and a licence off the list fails the PR — [#712](../../issues/712) — open

## Next

None.

## Later

- **docs-match-main** — the SPEC statuses, every docs/<feature>/ folder, the README, the API and SDK reference and the operator guides describe what main does today — [#729](../../issues/729) — open

## Future

- **confiner-cca** — the `Confiner` capability for a process inside an Arm CCA Realm: the process runs inside the protected environment at RAM speed; attestation is go-xkms's — [#550](../../issues/550) — blocked: needs the hardware to test on (an Armv9-A host with RME; no emulator)
- **confiner-sgx** — the `Confiner` capability for a process inside an Intel SGX enclave under a library OS: the process runs inside the protected environment at RAM speed; attestation is go-xkms's — [#550](../../issues/550) — blocked: needs the hardware to test on (Xeon Scalable, Ice Lake-SP or newer, with Flexible Launch Control; client CPUs have no SGX)

## Dependencies

- Up: the root module requires only `golang.org/x/sys` v0.51.0; `backends/tpm` adds `github.com/google/go-tpm` v0.9.8; the four nested modules (`backends/tpm`, `backends/armtrustzone`, `backends/amdsev`, `backends/inteltdx`) require the root at v0.13.0-alpha — memory-enclave, keyprotector-providers, arm-trustzone.
- Down: every layer above, from go-quicraft up, consumes the enclave interface and re-exports it through its own SDK — enclave-interface, sealing.
- go-xkms: its `EnclaveBackend` keeps key material in `Sealed` envelopes; keys, key operations (TPM, PKCS#11, secure elements, cloud KMS) and attestation live in go-xkms, which takes over the hardware providers go-enclave is to remove — keyprotector-providers.
- trusted-firmware: supplies the OP-TEE trusted application the TrustZone backend binds to, pinned at v0.4.2-alpha in `scripts/tool-pins.sh`; its vault trusted application holds the secure-world memory — arm-trustzone.
- Out of tree: the confiner backends depend on go-enclave, never the reverse; `backends/amdsev` and `backends/inteltdx` are nested modules that require a released root — confiner-tdx, confiner-cca, confiner-sgx, confiner-sev-snp.
- Standards watch: none; go-enclave implements no draft standard ([reference](docs/reference/README.md)).
