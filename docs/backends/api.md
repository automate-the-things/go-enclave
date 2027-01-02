# Backends — API

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Transports

The embedded Go call is the only transport; other transports are not
applicable (see [memory-enclave/api.md](../memory-enclave/api.md#transports)).
A backend is code linked into the process; registering one remotely would let
a peer choose where the process keeps its keys.

| Capability | Embedded Go call | REST / gRPC / QUIC / MCP / Unix socket |
|---|---|---|
| Register a backend | `enclave.Register(b) error` | N/A |
| Select a backend by name | `enclave.Lookup(name) (enclave.Backend, error)` | N/A |
| List registered backends | `enclave.BackendNames() []string` | N/A |
| The default backend | `enclave.DefaultBackend()`, named `enclave.LockedMemoryBackendName` | N/A |
| The secretmem backend | `enclave.NewSecretMemory(a) (enclave.Backend, error)`, named `enclave.SecretMemoryBackendName`: see [linux-secretmem/api.md](../linux-secretmem/api.md) | N/A |
| Select the most secure usable backend | `enclave.Detect(ctx) (enclave.Backend, []enclave.ProbeResult)`: see [backend-detection/api.md](../backend-detection/api.md) | N/A |
| Use a handle | `h.Size()`, `h.IsAlive()`, `h.Destroy() error`, `h.Backend()` | N/A |
| Where a handle's material is held | `h.Backend().Name()` | N/A |
| Hold a sealer's keys in a backend | `enclave.WithBackend(b)`: see [sealing/api.md](../sealing/api.md) | N/A |
| Open sealed material into a backend | `Sealed.OpenIn(ctx, b) (Handle, error)`: see [sealing/api.md](../sealing/api.md) | N/A |
| Test a handle for a capability | `ba, ok := h.(enclave.ByteAccess)` (likewise `Freezer`, `Deriver`, `AEAD`, `crypto.Signer`, `crypto.Decrypter`) | N/A |
| Test a backend for a capability | `imp, ok := b.(enclave.Importer)` (likewise `Sweeper`, `Confiner`, `Prober`) | N/A |
| Use a handle's capability | `d.Derive(ctx, info, n)` on a `Deriver`; `a.NonceSize()`, `a.Overhead()`, `a.Seal(...)`, `a.Open(...)` on an `AEAD`; `at.Attest(ctx, nonce)` on an `Attester`: see [engineering.md](engineering.md#interface-signatures) | N/A |
| Ask whether a backend confines this process | `c.ConfinesProcess() bool` on a `Confiner` | N/A |
| Rank a backend and probe the host for it | `p.Rank() int`, `p.Probe(ctx) error` on a `Prober`; `enclave.Detect` compares them: see [backend-detection/api.md](../backend-detection/api.md) | N/A |
| Test for attestation, on either | `a, ok := h.(enclave.Attester)` (key evidence) or `a, ok := b.(enclave.Attester)` (platform evidence) | N/A |
| Import with a purpose | `imp.Import(ctx, material, enclave.WithPurpose(p), enclave.WithAlgorithm(a))`; a backend resolves the set with `enclave.NewImportSpec(opts...)` | N/A |
| Reach a native interface | `enclave.As(v, &target) bool` | N/A |
| Detect a missing capability | `var ce *enclave.CapabilityError; errors.As(err, &ce)` → `ce.Backend`, `ce.Capability` | N/A |
| Check a backend | `backendtest.TestBackend`: see [backend-conformance/api.md](../backend-conformance/api.md) | N/A |

Schemas and error mapping: [engineering.md](engineering.md#error-semantics).

## Exported symbols

Interfaces: `Handle`, `Backend`, `ByteAccess`, `Freezer`, `Deriver`, `AEAD`,
`Attester`, `Importer`, `Sweeper`, `Confiner`, `Prober`. Types and constants: `Evidence`
(fields `Format`, `Data`), `ImportSpec` (fields `Purpose`, `Algorithm`), `ImportOption`, `Purpose` (`PurposeMaterial`,
`PurposeWrappingKey`, `PurposeDataKey`), `Algorithm` (`AlgorithmAES256GCM`),
`Capability` (`CapabilityBytes`, `CapabilityFreeze`, `CapabilitySign`,
`CapabilityDecrypt`, `CapabilityAEAD`, `CapabilityDerive`, `CapabilityAttest`,
`CapabilityImport`, `CapabilitySweep`, `CapabilityConfine`, `CapabilityProbe`),
`LockedMemoryBackendName`. Functions: `WithPurpose`, `WithAlgorithm`,
`NewImportSpec`, `DefaultBackend`, `Register`, `Lookup`, `BackendNames`, `As`.
Errors: `ErrBackendNotRegistered` (`*BackendNotRegisteredError`, field
`Name`), `ErrBackendExists` (`*BackendExistsError`, field `Name`),
`ErrInvalidBackend`,
`ErrCapabilityUnsupported` (`*CapabilityError`), `ErrInvalidImport`,
`ErrInvalidNonce`, `ErrAEADAuthentication`, `ErrCleanupFailed`
(`*CleanupError`, with the fields `Failure` and `Causes`); `ErrEnclaveDestroyed` is the lifecycle sentinel for every
backend's handles ([memory-enclave](../memory-enclave/api.md#errors)).

The vault names of `backends/armtrustzone` are on `main` and not yet in a
released module: `WithVaultGroup`, `Option`, `Connector.Options`,
`Backend.Sweep`, `Backend.Vault`, `Backend.As`, `VaultBackend` and the
`ErrVault…` errors with their types. In `v0.13.0-alpha`, `Connect` takes the
device path alone.

The nested module `backends/armtrustzone` adds, beside `Connect`,
`Connector`, `Backend.Random` and `Backend.KeyProtector`: the option
`WithVaultGroup(gid)` (type `Option`, also `Connector.Options`), which opens
the vault session with `GROUP` login on a dedicated group; `Backend.Sweep`;
`VaultBackend`, which embeds `*Backend` and adds `Import`, returned by
`Backend.Vault()` (`ErrVaultGroupUnset` without a vault group) and by
`Connector.Connect` when a vault session opened; and the errors `ErrVaultGroupUnset`,
`ErrVaultGroupRefused` (`*VaultGroupError`: `GID`, `Group`, `Member`,
`Primary`, `Err`), `ErrVaultFull` (`*VaultFullError`: `Origin`), `ErrVaultItemSize`
(`*VaultItemSizeError`: `N`) and `ErrVaultItemUnknown`
(`*VaultItemUnknownError`: `Command`, `Origin`). The vault boundary is the
service account: every process in the group can list and fetch its items
([engineering.md](engineering.md#arm-trustzone)). The backend's design is in
[architecture.md](architecture.md#arm-trustzone).

`*Backend` has no `Import` method, so `b.(enclave.Importer)` is false on a
backend that cannot import, and backendtest's exact backend capabilities are
`probe` and `sweep` without a vault group. With one, the `*VaultBackend` is
the value that imports and claims `import` too; its handles report the
`*Backend` as their maker, and `enclave.As(b, &vb)` on that `*Backend`
returns the `*VaultBackend`.

`backends/armtrustzone` also exports `Name`, `Backend.Vault`, `Backend.As`,
`Backend.Rank`, `Backend.Probe`, `Backend.Close` and the `KeyProtector` type
with `Protect`, `Unprotect` and `Health`. The trusted application seals keys of
at most 8192 bytes, and `Protect` never returns a blob that `Unprotect` would
refuse for its size. The constants `OriginAPI`,
`OriginComms`, `OriginTEE` and `OriginTrustedApp` name the layer in the
`Origin` field of an error. Its other errors are `ErrUnsupportedPlatform`
(`*PlatformError`: `GOOS`), `ErrDeviceUnavailable` and `ErrNotGlobalPlatform`
(`*DeviceError`: `Endpoint`, `Op`, `Cause`), `ErrSessionRefused`
(`*SessionError`: `Code`, `Origin`), `ErrCommandFailed` (`*CommandError`:
`Command`, `Code`, `Origin`), `ErrInterfaceUnsupported` (`*InterfaceError`:
`Version`, `Flags`), `ErrRandomSize` (`*SizeError`: `N`), `ErrShortRandom`
(`*ShortRandomError`: `Want`, `Got`), `ErrInvalidUUID` (`*UUIDError`: `Text`)
and `ErrBackendClosed`.

The nested module `backends/amdsev` exports `Name` (`"sev-snp"`) and
`New(a enclave.Allocator) (enclave.Backend, error)`, and the errors
`ErrSNPGuestUnavailable` (`*GuestError`: `Path`, `Op`, `Cause`, `Next`),
`ErrWrongProvider` (`*ProviderError`: `Provider`), `ErrReportRefused`
(`*ReportError`: `Status`, `Size`) and `ErrDebugPolicy` (`*PolicyError`:
`Policy`). Its contract is in
[engineering.md](engineering.md#amd-sev-snp).

The nested module `backends/inteltdx` exports `Name` (`"tdx"`) and
`New(a enclave.Allocator) (enclave.Backend, error)`, and the errors
`ErrTDXGuestUnavailable` (`*GuestError`: `Op`, `Path`, `Cause`) and
`ErrDebugTD` (`*AttributesError`: `Attributes`). A `*ReportTypeError` (`Type`) is the cause of a `*GuestError`
when the report is not a TDX report. Its contract is in
[engineering.md](engineering.md#intel-tdx).

Exact signatures: [engineering.md](engineering.md#interface-signatures);
contracts: [engineering.md](engineering.md#exported-surface); when each error
is returned: [engineering.md](engineering.md#error-semantics).

## Versioning

Pre-1.0: see [Upgrading](../README.md#upgrading) for every breaking change to
this capability.
