# go-enclave specification

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-23
> What the project is and every feature it has. [ROADMAP.md](../ROADMAP.md) carries what is complete and what remains; the two agree.
> A feature listed here, in any status, is never deleted: not its docs, code or issues. Removing or re-scoping one is a change to this file.

## Purpose

go-enclave is an enclave abstraction layer for Go, plus a software memory
enclave for hosts without enclave hardware. Callers consume one interface, the
handle plus its capabilities, and never a concrete type. `Detect` selects the
most secure backend the program registered. It is the base layer of its stack:
go-quicraft and every project above it consume and re-export this interface.

## Boundaries

go-enclave owns:

- **Locked-memory handling**: `mlock`, guard pages, canary, wipe on release
  ([ownership](memory-enclave/architecture.md#component-boundaries)).
- **Admission against a locked-memory budget**
  ([budget](locked-memory-budget/architecture.md#component-boundaries)).
- **The sealing envelope and the provider seam** (`KeyProtector`,
  `RootUnsealer`), with the memory provider `SoftwareProvider` in the root
  module ([sealing](sealing/architecture.md#component-boundaries)). The TPM
  and TrustZone providers still in the nested modules are key operations and
  are to move to go-xkms ([removal](#key-operation-api-removal)).
- **The backend seam**: the `Backend`, `Handle` and capability interfaces
  every backend implements, in this repository or out of tree
  ([backends](backends/architecture.md#component-boundaries)). Attestation
  is go-xkms's: the `Attester` capability is part of the planned
  [removal](#key-operation-api-removal), and the host's platform attestation
  covers the memory enclave, linux-secretmem and arm-trustzone.
- **The process-wide teardown**, `WipeAll`, which the consuming binary calls
  ([shutdown sweep](shutdown-sweep/architecture.md#component-boundaries)).
- **The conformance suites** it ships to provider and backend authors.
- **The enclave interface** as the SDK of the base layer ([purpose](#purpose)).

go-enclave never:

- **Takes process-wide lifecycle decisions.** `WipeAll` and `HardenProcess`
  are called by the program that owns the process, never by a library, which
  wipes only its own material with `Destroy`. Importing the package changes no
  process state.
- **Purges on failure.** A failed allocation fails that allocation with a
  typed error and never touches another enclave.
- **Adds a dependency to the root module.** The root module requires only
  `golang.org/x/sys`. Device code that needs more lives in a nested module
  (`backends/tpm`, `backends/armtrustzone`, `backends/amdsev`,
  `backends/inteltdx`) or out of tree, which requires the
  root and never the reverse.
- **Holds keys, performs key operations or attests.** Keys, key operations
  on a device (signing, decryption, key wrapping) and attestation belong to
  go-xkms ([scope](#scope)); the hardware providers and `Attester` still in
  the tree are to be removed ([removal](#key-operation-api-removal)).
- **Keeps material on anything that wears out**, such as persistent
  secure-element or flash-backed storage ([design limits](#scope)).
- **Persists or transports material.** No persistence or transport format, no
  cross-process sharing.
- **Is a database, cluster, engine, store, service or network client.**
- **Destroys automatically.** No finalizer, fault handler or garbage
  collection of enclaves; nothing is destroyed except by its owner's
  `Destroy` or an explicit `WipeAll`.
- **Supports boringcrypto builds** for sealing.
- **Builds where it cannot lock memory**: an unsupported GOOS fails to compile.
- **Names types for their contents**: no `Secret`, `SecureString`,
  `SecureBytes` or `ProtectedBuffer`.

### Scope

go-enclave backends hold arbitrary bytes in protected memory outside the
normal world, at RAM speed, on nothing that wears out. Any hardware that does
so is a go-enclave backend. Keys, key operations and attestation are out of
scope: they belong to [go-xkms](https://github.com/jeremyhahn/go-xkms).
Persistent secure-element storage (for example NXP SE05x) wears and is slow,
so keys on it belong to go-xkms only. The NXP i.MX 95 EdgeLock Enclave holds
keys only and gives applications no protected memory, so it moved to go-xkms.
On the i.MX 95, TrustZone/OP-TEE (`backends/armtrustzone`) stays go-enclave's
backend. With `WithVaultGroup`, its `VaultBackend.Import` keeps material in
the secure-world RAM of trusted-firmware's vault trusted application; that
path has run only against a fake TEE. Its `Random` handles are normal-world
memory, readable by the process and kernel.

Two design limits govern every feature:

- **Nothing that wears out.** No backend keeps material in persistent
  secure-element or flash-backed storage.
- **Thousands of calls per second.** Every backend performs at thousands of
  calls per second.

### Key-operation API removal

**Planned.** The key-operation API is to be removed from go-enclave, and its
callers move to go-xkms: the hardware `KeyProtector` providers (`backends/tpm`
and `(*armtrustzone.Backend).KeyProtector`) and attestation (`Attester`,
`Evidence`). No code has changed yet; the rows that remove it follow this
scope change, and each ships its migration in
[Upgrading](README.md#key-operation-api-removal-planned).

Order: go-xkms first defines its own evidence and attester types and moves
its confidential-VM attester onto them; go-enclave removes `Attester`,
`Evidence` and `CapabilityAttest` only after no consumer implements them.
Until then they stay exported and go-xkms's attester implements
`enclave.Attester`.

## Features

| Feature | Status | Requirements | Detail |
|---|---|---|---|
| memory-enclave | shipped | The default software backend. The memory enclave (a `ByteAccess` from `NewMemory`, `NewMemoryCopy` or `NewMemorySized`) keeps material in `mlock`'d pages between guard pages with a canary, out of core dumps and `fork` children where the OS allows, read only through the `WithBytes` borrow, read-only after `Freeze` through the `Freezer` capability, and wiped before release. Every failure is a typed error that touches no other enclave. Opt-in `HardenProcess`. Compiles on every GOOS in the [platform contract](memory-enclave/engineering.md#platform-contract). | [memory-enclave/](memory-enclave/user.md) |
| locked-memory-budget | shipped | `Allocator` admits against a budget in page-rounded locked bytes before allocating, by compare-and-swap; refunds failed constructions; discovers `RLIMIT_MEMLOCK`; retunes at runtime; one process allocator installed by the binary and drawn on by libraries. | [locked-memory-budget/](locked-memory-budget/user.md) |
| sealing | shipped | `Sealed` holds a versioned AES-256-GCM envelope at rest and decrypts only into a fresh, frozen memory enclave on `Open`. `Sealer` (from `NewSealer`) has modes `ModeRootKey` and `ModePerOperation`, selected by the typed `KeyProtector` / `RootUnsealer` options; `WithKEKRotationLimit` sets how many data keys one KEK generation wraps before a `ModeRootKey` sealer rotates; provider calls take a context. Works under FIPS 140-only mode; opt-in strict key-schedule erasure. | [sealing/](sealing/user.md) |
| keyprotector-providers | in progress | The memory provider behind the `KeyProtector` seam, meeting [blob contract v1](sealing/engineering.md#blob-contract-v1): **Memory** (`SoftwareProvider`) and the seam itself ship. Hardware key-protector providers are not part of go-enclave ([scope](#scope)); the TPM provider (`backends/tpm`) and the TrustZone provider (`(*armtrustzone.Backend).KeyProtector`) still in the tree are to be removed, and their callers move to go-xkms ([removal](#key-operation-api-removal), planned). Named consumer: go-xkms's `EnclaveBackend`. [#264](../../../issues/264). | [sealing/](sealing/architecture.md#tpm-provider) |
| shutdown-sweep | shipped | `WipeAll(ctx)` reclaims every live enclave and orphaned mapping, never unmapping one a reader holds, waiting only as long as `ctx` allows, then sweeps registered `Sweeper` backends; findings are one typed `*SweepError`. | [shutdown-sweep/](shutdown-sweep/user.md) |
| provider-conformance | shipped | `providertest.TestProvider(ctx, cfg)` checks that a provider retains nothing, refuses tampered and forged blobs, honors its context and implements only the modes it claims; it fails closed where it cannot measure. | [provider-conformance/](provider-conformance/user.md) |
| backends | shipped | A small core (`Handle`, `Backend`) plus optional capabilities found by type assertion; a named registry beside explicit injection, with nothing registered at import; a missing capability is a `*CapabilityError`, never a fallback. Sealing opens into and seals from any backend. | [backends/](backends/user.md) |
| backend-conformance | shipped | `backendtest.TestBackend(ctx, cfg)` holds a backend to the seam: handle lifecycle, exact capability claims in both directions, import wiping, nonce binding through the author's `VerifyEvidence`; it fails closed. `backendtest.CheckRefusal(ctx, cfg)` checks that a hardware backend module, on a host without its hardware, refuses in `New` and `Probe` with its typed error naming the failing step, registers nothing and leaves the locked-memory budget unchanged. | [backend-conformance/](backend-conformance/user.md) |
| build-and-release | shipped | Every gate is a Makefile target that passes offline in the devcontainer, with pinned, checksum-verified tools. A change callers can see adds a changelog fragment. `make release`, `make release-candidate` and `make release-alpha` each prepare one kind of release on a `release/<version>` branch, and after its pull request merges `make release-tag` signs and pushes the tag; the tag's workflow runs the full gate (FIPS and trivy included) and a consumer check, and the commit and tag are signed. A green push to `main` is also published as an `-alpha` pre-release of the root module: `release-on-push.yml` tags the pushed commit with the next PATCH `-alpha` through the API, unless a `v*` tag names it or its `VERSION` names a release not yet tagged, and runs the release workflow on that tag. [build and release](build-and-release/engineering.md). | none |
| enclave-interface | shipped | The one public interface callers consume: the handle plus capabilities. Constructors return it; concrete types are backend-internal. [#138](../../../issues/138). | none |
| backend-detection | shipped | `Detect` runs only on an explicit call from `main`, over only the backends the binary registered; probing the host is each backend's own code. Each backend reports its rank, and go-enclave fixes no ranking of its own. It selects the most secure usable backend, the memory enclave when nothing else is usable, and reports why each other was passed over. [#190](../../../issues/190). | [backend-detection/](backend-detection/user.md) |
| public-release | shipped | The first public release is `v0.13.0-alpha`, an alpha tag cut from `main` with `make release-alpha`; its tag's release workflow passed. Each backend module requires the root at `v0.13.0-alpha` and carries the path-prefixed alpha tag `backends/<module>/v0.13.0-alpha`, and the consumer checks passed for the root and every backend module. The published tree is the tag's tree and names no private host (`make check-releasability`). From that release on, a breaking change ships with its migration in [Upgrading](README.md#upgrading). [#548](../../../issues/548). | [build and release](build-and-release/engineering.md) |
| linux-secretmem | shipped | A Linux-only software backend (`NewSecretMemory`) holding material in `memfd_secret(2)` memory, which is locked, out of core dumps and the kernel direct map, and refuses `/proc/<pid>/mem`, `process_vm_readv` and other GUP access. It passes `backendtest` and reports rank 1, above the memory enclave and below every hardware backend. On a host that refuses `memfd_secret` (`ENOSYS`, `EPERM`, `ENOMEM`) detection keeps the memory enclave and reports why. Off Linux it is a build-only stub. [#261](../../../issues/261). | [linux-secretmem/](linux-secretmem/user.md) |
| open-in-secretmem | shipped | `Sealed.OpenIn` into a linux-secretmem backend decrypts straight into the new handle's `memfd_secret(2)` pages, admitted against that backend's budget first: no scratch enclave, import or heap buffer holds the plaintext. A tampered value is refused with `ErrSealedAuthentication` and a cancelled context with `ErrOpenFailed`. A refused `memfd_secret` fails the open; it never falls back to a weaker destination. [#263](../../../issues/263). | [linux-secretmem/](linux-secretmem/user.md) |
| arm-trustzone | in progress | The secure-world memory backend, the only backend that keeps material outside the normal world. Material lives in secure-world RAM, reached through trusted-firmware's vault trusted application over OP-TEE; the vault storage is on main, and microseconds per access is the target. It is for short-lived open/use/close of secrets, not hot bulk buffers. It is the nested module `backends/armtrustzone`, pure Go over the Linux TEE driver (`/dev/tee0`) with the GlobalPlatform TEE Client API's semantics, at rank 2, and passes `backendtest` on an OP-TEE fixture (`make integration-test-arm-trustzone`). **Bench targets**: a benchmark on the i.MX 95 measures open/use/close operations per second (target: thousands per second) and per-access latency (target: microseconds); the measured figures are to be recorded by the benchmark. **Today** the backend probes the trusted application, and `Random` allocates normal-world pages (`enclave.NewMemorySized`) and fills them from the trusted application's random-number command, so those bytes stay readable by the normal-world process and kernel. The vault client builds to the vault trusted application's published interface ([vault storage](backends/architecture.md#arm-trustzone-vault-storage)): with `WithVaultGroup`, `VaultBackend.Import` keeps material in the vault trusted application's secure-world RAM, one item of 1 to 4096 bytes per handle (`ErrVaultItemSize` outside it, `ErrVaultFull` for a full store), and each `WithBytes` reads the item into a locked normal-world buffer that is destroyed when the callback returns. The vault path has run only against the fake TEE: `backendtest` passes over vault handles there, and the pinned OP-TEE fixture carries no vault trusted application. The benchmark harness ships: `BenchmarkOpenUseClose` and `BenchmarkAccess` record ops/s and ns/access over the commands the trusted application has today, on the OP-TEE fixture on QEMU, whose figures are fixture figures, not hardware figures. Conformance and benchmarks over vault handles on a fixture that carries the vault, and the i.MX 95 figures, remain, planned: the fixture image that carries the vault trusted application, and the i.MX 95 figures. [Design](backends/architecture.md#arm-trustzone), [engineering](backends/engineering.md#arm-trustzone). [#549](../../../issues/549). | [backends/](backends/user.md#arm-trustzone) |
| confiner-tdx | in progress | The `Confiner` capability (`ConfinesProcess`) for a process inside an Intel TDX trust domain: the process runs inside the protected environment, at RAM speed, so its ordinary memory is the platform's protected memory. It is the nested module `backends/inteltdx` (its own `go.mod`), which requires a released root and never the reverse, implements the backend seam and `Confiner`, and passes `backendtest` on a confidential VM of the class, a TDX guest ([out-of-tree backend](backends/architecture.md#an-out-of-tree-backend)). `ConfinesProcess()` is true only inside a trust domain whose attributes have debugging off; on the host, in a plain KVM guest and in a debuggable trust domain, construction refuses with a typed error and claims nothing. Attestation of the trust domain is go-xkms's ([scope](#scope)). The module is in the tree with its unit tests; its hardware suite (`backends/inteltdx/integration`) is not written, and `backendtest` has not run inside a trust domain. Acceptances: fixture acceptance, provable now: guest detection and the debug-policy refusal pass against recorded trust-domain samples (report attributes read through a fake report-interface tree), and construction outside a trust domain refuses with the typed error; hardware acceptance, hardware blocked while the project has no TDX host and no cloud spend: `backendtest` passes inside a TDX trust domain with debugging off on a host of the project's own, and construction refuses in a debuggable trust domain; cloud acceptance, a separately named job: the same inside a provider's TDX guest, run only when an account and a cost ceiling are configured; a job with none configured skips and says so, and neither fails nor passes. The backend detects the guest and its debug policy and returns no evidence; evidence is go-xkms `confidential-vm-provider`. [Design](backends/architecture.md#intel-tdx). [#550](../../../issues/550). | [backends/](backends/api.md) |
| confiner-cca | future | The `Confiner` capability (`ConfinesProcess`) for a process inside an Arm CCA Realm: the process runs inside the protected environment, at RAM speed, so its ordinary memory is the platform's protected memory. Its backend implements the backend seam and `Confiner` and passes `backendtest` on the hardware ([out-of-tree backend](backends/architecture.md#an-out-of-tree-backend)). `ConfinesProcess()` is true only inside a Realm with debugging off; elsewhere construction refuses with a typed error and claims nothing. Attestation of the Realm is go-xkms's ([scope](#scope)). Testing needs the hardware: an Armv9-A host with the Realm Management Extension (RME); no emulator stands in for it. [#550](../../../issues/550). | [backends/](backends/api.md) |
| confiner-sgx | future | The `Confiner` capability (`ConfinesProcess`) for a process inside an Intel SGX enclave under a library OS: the process runs inside the protected environment, at RAM speed, so its ordinary memory is the platform's protected memory. Its backend implements the backend seam and `Confiner` and passes `backendtest` on the hardware ([out-of-tree backend](backends/architecture.md#an-out-of-tree-backend)). `ConfinesProcess()` is true only inside a production (non-debug) enclave; elsewhere construction refuses with a typed error and claims nothing. Attestation of the enclave is go-xkms's ([scope](#scope)). Testing needs the hardware: a Xeon Scalable CPU (Ice Lake-SP or newer) with Flexible Launch Control; client CPUs no longer have SGX. [#550](../../../issues/550). | [backends/](backends/api.md) |
| confiner-sev-snp | in progress | The `Confiner` capability for a process inside an AMD SEV-SNP guest. It is the nested module `backends/amdsev` (its own `go.mod`), which requires a released root and never the reverse, implements the backend seam and `Confiner` (`ConfinesProcess`), and passes `backendtest` ([out-of-tree backend](backends/architecture.md#an-out-of-tree-backend)). Inside an SEV-SNP guest `ConfinesProcess()` is true and `CapabilityConfine` is claimed, and the backend's handles are the root's locked-memory enclaves, whose pages SNP encrypts against the host. On the host, in a plain KVM guest and in an SEV or SEV-ES guest without SNP, construction refuses with a typed error and claims nothing. **Acceptances.** Hardware acceptance, SEV and SEV-ES: the `amd-sev` job (`make integration-test-amd-sev` for `sev sev-es`, on the project's own SEV host): in an SEV guest and an SEV-ES guest booted from the same image, and on the host, construction refuses with the step named and claims nothing; and a needle each of those guests holds is not found by a root scan of its VMM process's memory on the host, while the control, the same image booted as a plain KVM guest, is found. Hardware acceptance, SEV-SNP: the gated `amd-sev-snp` job on the project's own SEV-SNP host: `backendtest.TestBackend` passes inside an SNP guest, and the host scan does not find the SNP guest's needle while the plain KVM control's is found. Cloud acceptance, a separately named job: `backendtest.TestBackend` passes inside a provider's SEV-SNP guest; it runs only when an account and a cost ceiling are configured, and a job with none configured skips and says so, and neither fails nor passes. There is no fixture acceptance: the backend returns no evidence. Attestation of the guest and hardware key protectors are go-xkms's ([scope](#scope)). The backend detects the guest and its debug policy and returns no evidence; evidence is go-xkms `confidential-vm-provider`. [Design](backends/architecture.md#amd-sev-snp). [#523](../../../issues/523). | [backends/](backends/architecture.md#amd-sev-snp) |
| public-surface-stability | shipped | Every public surface is listed with its version: the exported API of the root module and of each nested backend module (semantic versioning, one tag per module), the sealing envelope ([blob contract v1](sealing/engineering.md#blob-contract-v1)), and the conformance suites `providertest` and `backendtest` that out-of-tree providers and backends build against. Until the platform's version 1 release-candidate freeze any surface may change with no compatibility or migration code. From the freeze: no removal or incompatible change within a major version, additive change only, a deprecation period stated in the release notes, and an upgrade from the previous release tested in CI. Guards, each failing the build on an incompatible change: an exported-API diff against the previous release for every module, golden sealed blobs from earlier releases that the current code opens, and the consumer check of each release tag. The exported-API diff only reports what it finds until `SURFACE_FREEZE` is set (`Makefile`); set to 1, it fails the build. [#681](../../../issues/681). | [public-surface-stability/](public-surface-stability/user.md) |
| enclave-aead-parameters | in progress | The sealing AEAD and the KEK derivation are recorded identifiers in each sealed blob's header (defaults AES-256-GCM, HKDF-SHA-256), chosen from the allowed set (AES-256-GCM, ChaCha20-Poly1305 outside FIPS; HKDF-SHA-256/384/512), and an unsealed blob names what opened it. Acceptance: a blob sealed with ChaCha20-Poly1305 and HKDF-SHA-384 unseals after restart; a blob without the header unseals as today. **Today** `WithAEAD` and `WithKEKDerivation` (sealer options) select the parameters and `Sealed.Parameters` reports what opens a value, for a blob without the header the default it opens with. AES-256-GCM works. ChaCha20-Poly1305 has a reserved identifier (`AEADChaCha20Poly1305`) and `NewSealer` refuses it with `ErrAlgorithmUnavailable`; an identifier outside the set is `ErrUnsupportedAlgorithm`. HKDF-SHA-256, HKDF-SHA-384 and HKDF-SHA-512 work for `ModeRootKey`; `ModePerOperation` derives no KEK and refuses `WithKEKDerivation`. ChaCha20-Poly1305 remains. [#688](../../../issues/688). | [sealing/](sealing/engineering.md#sealing-parameters) |
| sbom | in progress | Every release publishes a signed CycloneDX JSON SBOM for each artifact it ships, attached to the GitHub release; every PR checks the licences of all resolved dependencies against `docs/licence-allowlist` (MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, MPL-2.0 file-level, plus owner-approved exceptions with reason), and a licence off the list fails the PR. [#712](../../../issues/712). | [build and release](build-and-release/engineering.md) |
| maintenance | in progress | The standing maintenance row. Dependency updates (dependabot and manual bumps) and CI configuration (`ci.yml` template adoptions, workflow fixes) land from its standing row branch. The row never closes and gates no release. Acceptance: no dependency or CI branch lives outside this row. [#551](../../../issues/551). | [build and release](build-and-release/engineering.md) |
| docs-match-main | planned | The SPEC statuses, every docs/<feature>/ folder, the README, the API and SDK reference and the operator guides describe what main does today. [#729](../../../issues/729). | [docs/](README.md) |

## Interfaces

- **SDK**: the Go package `github.com/jeremyhahn/go-enclave` (package
  `enclave`); [documentation index](README.md), API reference on
  [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave).
- **SDK, nested modules**: `backends/tpm` (package `tpm`),
  `backends/armtrustzone` (package `armtrustzone`), `backends/amdsev`
  (package `amdsev`) and `backends/inteltdx` (package `inteltdx`), each its
  own Go module.
- **SDK, provider authors**: `providertest`;
  [provider-conformance](provider-conformance/api.md).
- **SDK, backend authors**: `backendtest`;
  [backend-conformance](backend-conformance/api.md).
- **CLI**: none; this is a library.
- **API transport**: none; callers reach it only through the exported Go API.

## Release criteria

The first public release (public-release) shipped as `v0.13.0-alpha`,
with the nested backend tags `backends/<module>/v0.13.0-alpha`. It was cut,
and each later release is cut, when:

1. Every feature marked shipped holds on `main`. The confiner-tdx,
   confiner-cca, confiner-sgx and confiner-sev-snp rows and the arm-trustzone
   vault storage are not part of it.
   The maintenance row is standing and gates no release.
2. Every change since the last release passed CI and one review.
3. CI runs build, unit, integration, security and dependency checks
   (`make build`, `make test`, `make integration-test`, `make security`,
   `make deps-check`), all in the project devcontainer image.
4. Every module's dependencies are at their latest release (`make deps-check`).
5. `make check-releasability` passes on `main`: no tracked file names a
   private host, address or workstation path. The agent instruction files
   (`CLAUDE.md`, `AGENTS.md`, `.claude/`) are in the published tree and are
   scanned like any tracked file.
6. A maintainer confirms the version, and
   `make release-alpha VERSION=vX.Y.Z-alpha` prepares the release branch
   `release/<version>` from `main`; after its pull request merges,
   `make release-tag` signs and pushes the tag on `main`; its tag's
   release workflow passes (`make release-verify`, the full gate with FIPS
   and trivy, and `make consumer-check`), and `make release-tree-check`
   passes on the tag.
7. After `make release-bump-modules` moves each `backends/<module>/go.mod` to
   require the root at that alpha and its pull request merges,
   each backend module (`backends/tpm`, `backends/armtrustzone`,
   `backends/amdsev`, `backends/inteltdx`) is tagged `backends/<module>/vX.Y.Z-alpha` on that
   `main` commit by `make release-tag-modules`, and `make consumer-check` passes for each.
8. The published commit is the alpha tag's own commit on `main`; no
   separate publication commit is made.
