# Sealing and the provider seam — API

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Transports

The embedded Go call is the only transport; other transports are not
applicable (see [memory-enclave/api.md](../memory-enclave/api.md#transports)). A
provider that talks to a device over a network (a cloud KMS) owns that
transport itself, behind the `KeyProtector`/`RootUnsealer` interfaces.

| Capability | Embedded Go call | REST / gRPC / QUIC / MCP / Unix socket |
|---|---|---|
| Seal under the process sealer | `enclave.NewSealed(ctx, data)`, or from an enclave `enclave.NewSealedFrom(ctx, src)` | N/A |
| Configure a sealer | `enclave.NewSealer(enclave.WithKeyProtector(kp))` or `enclave.NewSealer(enclave.WithRootUnsealer(ru), enclave.WithKEKRotationLimit(n))`; `enclave.WithBackend(b)` for where its keys live, `enclave.WithRequireKeyScheduleErasure()` for strict mode, `enclave.WithAEAD(a)` and `enclave.WithKEKDerivation(d)` for the [sealing parameters](engineering.md#sealing-parameters) | N/A |
| Read what opens a value | `Sealed.Parameters()` (a `SealingParameters`: the AEAD and the KEK derivation) | N/A |
| Install the process sealer | `enclave.SetSealer(s)` | N/A |
| Seal under an explicit sealer | `Sealer.Seal(ctx, data)`, `Sealer.SealFrom(ctx, src)`, each returning the `Sealed` interface | N/A |
| Open (locked memory / another backend) | `Sealed.Open(ctx)` (a `ByteAccess`), `Sealed.OpenIn(ctx, b)` (a `Handle`; into `NewSecretMemory` it decrypts straight into secretmem pages) | N/A |
| Read a sealer's mode | `Sealer.Mode()` | N/A |
| Probe openability | `Sealed.Openable()`, `Sealed.IsAlive()` | N/A |
| Release ciphertext | `Sealed.Destroy() error` | N/A |
| End a sealer and release its keys | `Sealer.Destroy() error` (what it releases per mode: [engineering.md](engineering.md#exported-surface)) | N/A |
| Release the software provider's root | `SoftwareProvider.Destroy() error` | N/A |
| Implement a provider | `KeyProtector`, `RootUnsealer`, optional `HealthReporter`, `RootKeyBytes` | N/A |
| Software provider | `enclave.NewSoftwareProvider()` | N/A |
| Check key-schedule erasure | `enclave.KeyScheduleErasure()` | N/A |

Schemas and error mapping: [engineering.md](engineering.md). No permission
scope; no pagination.

## Exported symbols

Every exported symbol of the feature. The contract of each is in
[engineering.md](engineering.md#exported-surface); this table names it.

### Types, constants and constructors

| Symbol | Kind | Notes |
|---|---|---|
| `Mode` | `uint8` type | How a `Sealer` uses its provider. `String()` names it (`ModeRootKey`, `ModePerOperation`, else `Mode(n)`). |
| `ModeRootKey` | `Mode` constant | The zero value: unseal a root once, run an in-memory KEK hierarchy. Selected by `WithRootUnsealer`, and by no provider option. |
| `ModePerOperation` | `Mode` constant | Protect and unprotect each value's DEK through the provider on every seal and open. Selected by `WithKeyProtector`. |
| `SealerOption` | `func(*sealerConfig)` type | An option of `NewSealer`. A nil option is `ErrInvalidSealerOption`. |
| `Sealer` | interface | Seals values. A value is opened by its own `Sealed.Open` or `OpenIn`. Returned by `NewSealer`; the implementation is internal, and `SetSealer` refuses any other with `ErrSealerNotConstructed`. |
| `Sealed` | interface | An envelope of ciphertext on the heap, returned by `NewSealed`, `NewSealedFrom`, `Seal` and `SealFrom`; the implementation is internal. Under `%v`, `%s` and `%#v` it prints a redacted form, `Sealed(sealed)` or `Sealed(destroyed)`, never the ciphertext. |
| `NewSealer`, `WithKeyProtector`, `WithRootUnsealer`, `WithKEKRotationLimit`, `WithBackend`, `WithRequireKeyScheduleErasure`, `WithAEAD`, `WithKEKDerivation` | functions | Construction and options. |
| `SealingAEAD` | `uint8` type | The AEAD that seals a value under its data key, recorded in the envelope header. `String()` names it (`AES-256-GCM`, `ChaCha20-Poly1305`, else `SealingAEAD(n)`). |
| `AEADAES256GCM`, `AEADChaCha20Poly1305` | `SealingAEAD` constants | Identifiers 1 and 2. AES-256-GCM is the default and the only AEAD; identifier 2, ChaCha20-Poly1305, is reserved and refused with `ErrAlgorithmUnavailable`. |
| `KEKDerivation` | `uint8` type | How a `ModeRootKey` sealer derives its KEK-wrapping key, recorded in the envelope header. `String()` names it (`none`, `HKDF-SHA-256`, `HKDF-SHA-384`, `HKDF-SHA-512`, else `KEKDerivation(n)`). |
| `KEKDerivationNone`, `KEKDerivationHKDFSHA256`, `KEKDerivationHKDFSHA384`, `KEKDerivationHKDFSHA512` | `KEKDerivation` constants | Identifiers 0 to 3. None is what a `ModePerOperation` sealer records, a value to read: `WithKEKDerivation(KEKDerivationNone)` is refused with `ErrUnsupportedAlgorithm` in `ModeRootKey`; with `WithKeyProtector`, `WithKEKDerivation` is refused with `ErrInvalidSealerOption` whatever its value. HKDF-SHA-256 is the `ModeRootKey` default. |
| `SealingParameters` | struct | `AEAD` and `KEKDerivation`, as `Sealed.Parameters` reports them. |
| `SetSealer`, `NewSealed`, `NewSealedFrom` | functions | The process sealer: install it, seal under it. |
| `KeyScheduleErasure` | function | Whether this build erases AES key schedules. |
| `KeyProtector`, `RootUnsealer`, `HealthReporter`, `RootKeyBytes` | interfaces, constant | The provider seam. `RootKeyBytes` is 32, the size of the root key a `RootUnsealer` returns. |
| `SoftwareProvider`, `NewSoftwareProvider` | interface, function | The shipped provider: `KeyProtector`, `RootUnsealer` and `HealthReporter` plus `Destroy`. `NewSoftwareProvider` returns the interface; the implementation is internal. |

### Methods

| Method | Notes |
|---|---|
| `Sealer.Seal`, `SealFrom`, `Mode`, `Destroy` | Seal, seal from an enclave, read the mode, end the sealer. |
| `Sealed.Open`, `OpenIn`, `Openable`, `IsAlive`, `Parameters`, `Destroy` | Open into locked memory or another backend, probe, report the sealing parameters, release. |
| `(Mode).String`, `(SealingAEAD).String`, `(KEKDerivation).String` | See above. |
| `KeyProtector.Protect`, `Unprotect` | `Protect(ctx context.Context, key []byte) (blob []byte, err error)` wraps `key` into a blob; `Unprotect(ctx context.Context, blob, key []byte) error` writes the unwrapped key into `key`. |
| `RootUnsealer.UnsealRoot` | `UnsealRoot(ctx context.Context, dst []byte) error` writes the root into `dst`, which is `RootKeyBytes` long. |
| `HealthReporter.Health` | `Health() error` reports whether a sweep took the provider's in-process key material; it must not block. |

### Errors

Sentinels: `ErrSealFailed`, `ErrOpenFailed`, `ErrSealedAuthentication`,
`ErrUnknownSealedVersion`,
`ErrPlaintextEscaped`, `ErrMaterialTooLarge`, `ErrSealerWiped`,
`ErrOpenabilityUnknown`, `ErrInvalidProvider`, `ErrSealerExhausted`,
`ErrInvalidRotationLimit`, `ErrSealerInstalled`, `ErrNilSealer`,
`ErrSealerDestroyed`, `ErrSealerNotConstructed`, `ErrInvalidSealerOption`,
`ErrSealSourceReadOnly`, `ErrKeyScheduleExposed`, `ErrProviderMessageLimit`,
`ErrProviderNotConstructed`, `ErrUnsupportedAlgorithm`, `ErrAlgorithmUnavailable`.
Types: `*SealError`, `*OpenError`, `*SealerWipedError` (each with `Cause`),
`*KeyScheduleExposedError` (`Name`) and `*AlgorithmError` (`Name`,
`Unavailable`).
Match a sentinel with `errors.Is` and read a type with `errors.As`; meaning,
origin and handling of each: [engineering.md](engineering.md#error-semantics).

The same paths also return errors defined by other features, documented where
they belong, with their meaning on a sealing path in
[engineering.md](engineering.md#error-semantics): `ErrEmptyEnclave`,
`ErrEnclaveDestroyed`, `ErrLockedMemoryUnavailable`, `ErrBudgetExhausted`, `ErrInvalidBackend`,
`ErrNilAllocator` (`OpenIn` given a typed-nil allocator),
`ErrMemfdSecretUnavailable` (`OpenIn` into `NewSecretMemory` when the kernel
refuses secretmem pages; under `ErrOpenFailed`), `ErrCleanupFailed`
(`*CleanupError`), `*CapabilityError`, `ErrInvalidSize` (`SoftwareProvider.UnsealRoot`
given a destination that is not 32 bytes) and `ErrInvalidImport` (a backend's
`Import` broke its contract; returned as is) (the [feature index](../README.md)
lists those features).

## TPM provider (`backends/tpm`)

Package `tpm`, module `github.com/jeremyhahn/go-enclave/backends/tpm`
([pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave/backends/tpm)),
its own module. Design: [architecture.md](architecture.md#tpm-provider);
mechanism and error mapping:
[engineering.md](engineering.md#tpm-provider-backendstpm).

| Symbol | Kind | Notes |
|---|---|---|
| `Open(path string, opts ...Option) (*KeyProtector, error)` | function | Opens the TPM at `path`, `DefaultPath` when it is empty; on Linux also `unix:<path>` or `tcp:<host:port>`. |
| `DefaultPath` | constant | `/dev/tpmrm0`, the kernel's TPM resource manager. |
| `Option`, `WithRetry(attempts int, backoff time.Duration)` | type, function | An option of `Open`; `WithRetry` sets the attempts (at least 1) and the first back-off for `TPM_RC_RETRY`, `TPM_RC_YIELDED` and `TPM_RC_TESTING`. The default is 5 attempts and a 20 ms first back-off, which doubles after each attempt. |
| `KeyProtector` | struct | An `enclave.KeyProtector` and `enclave.HealthReporter` for `ModePerOperation`. Methods `Protect`, `Unprotect`, `Health` and `Close`; safe for concurrent use. |

Sentinels: `ErrClosed`, `ErrCommandFailed`, `ErrDeviceUnavailable`,
`ErrKeySize`, `ErrLockedMemory`, `ErrUnsupportedPlatform`. Types:
`*CommandError` (`Command`, `Err`; matches `ErrCommandFailed`),
`*DeviceError` (`Path`, `Op`, `Err`; matches `ErrDeviceUnavailable`),
`*KeySizeError` (`Len`; matches `ErrKeySize`) and `*PlatformError` (`GOOS`;
matches `ErrUnsupportedPlatform`). A blob the provider did not make matches
`enclave.ErrSealedAuthentication`.

## Versioning

Pre-1.0: see [Upgrading](../README.md#upgrading) for every breaking change to
this capability.
