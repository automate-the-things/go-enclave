# Sealing and the provider seam — engineering contract

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Exported surface

| Identifier | Contract |
|---|---|
| `NewSealed(ctx context.Context, data []byte) (Sealed, error)` | Seals under the process sealer (lazily the software default). Wipes `data` on every path but the `ErrSealSourceReadOnly` refusal, which leaves it as it was. `Sealed` is an interface whose implementation is internal; a failure returns a nil interface. |
| `NewSealer(opts ...SealerOption) (Sealer, error)` | No options: `SoftwareProvider`, `ModeRootKey`, cannot fail. Touches no provider and no locked memory until the first seal. Returns the `Sealer` interface, a nil one on every refusal; the implementation is internal. |
| `WithKeyProtector(kp KeyProtector) SealerOption` | Selects `ModePerOperation` over `kp`. Nil or typed-nil: `ErrInvalidProvider`. |
| `WithRootUnsealer(ru RootUnsealer) SealerOption` | Selects `ModeRootKey` over `ru`. Nil or typed-nil: `ErrInvalidProvider`. Giving both provider options is `ErrInvalidProvider` too. |
| `WithKEKRotationLimit(n uint64) SealerOption` | `ModeRootKey` only: DEK wraps per KEK generation before rotation, 1 to 2^31 (the default, half of crypto/cipher's 2^32 random-nonce bound). Out of range, or with `ModePerOperation`: `ErrInvalidRotationLimit`. |
| `SetSealer(s Sealer) error` | Installs the process sealer. One-shot. Refuses, installing nothing, a nil or typed-nil `s` (`ErrNilSealer`), one `NewSealer` did not build, another implementation included (`ErrSealerNotConstructed`), and a destroyed one (`ErrSealerDestroyed`). |
| `Sealer.Seal(ctx, data) (Sealed, error)` / `Mode() Mode` | `NewSealed` for an explicit sealer. |
| `Sealer.Destroy() error` | Ends the sealer: later seals, opens and `Openable` report `ErrSealerDestroyed`, and a `Sealed` opens only through the sealer that sealed it, so this package cannot open its values again. `ModeRootKey` releases the root, wrapping key, current KEK, retained KEK blobs and any pending root or KEK, plus the default `SoftwareProvider` it created. `ModePerOperation` holds no key of its own and releases none. It never destroys an injected provider, so that provider's key outlives the sealer. Retries every handle a `CleanupError` reported. Idempotent. |
| `Sealer.SealFrom(ctx, src Handle) (Sealed, error)` / `NewSealedFrom(ctx, src Handle)` | `Seal` for material already in an enclave, such as a frozen memory enclave that `Seal` refuses with `ErrSealSourceReadOnly`. Reads `src` under its own borrow and leaves it unwiped and undestroyed; the caller keeps it. `src` needs `ByteAccess` (`*CapabilityError`, `CapabilityBytes`). Nil or destroyed: `ErrEnclaveDestroyed`. |
| `Sealed.Open(ctx) (ByteAccess, error)` | Decrypts into a **new** enclave the caller owns and must `Destroy`. Unbudgeted. |
| `Sealed.OpenIn(ctx, b Backend) (Handle, error)` | `Open` into any backend that can hold the material; the caller owns the handle. `DefaultBackend` is `Open`; an `Allocator` from `NewAllocator` admits the destination against its budget; the secretmem backend (`NewSecretMemory`) admits it against its own budget and is decrypted into directly, its `memfd_secret` refusal an `ErrOpenFailed` with no fallback; another `Importer` receives the plaintext from a locked scratch enclave. A typed-nil allocator (a nil `*budgetAllocator`, the concrete type behind `NewAllocator`'s `Allocator`): `ErrNilAllocator`, checked before the destroyed check; any other nil or typed-nil `b`: `ErrInvalidBackend`; not an `Importer`: `*CapabilityError` (`CapabilityImport`). Backend contract: [backends](../backends/engineering.md). |
| `Sealed.Openable() error` | Diagnostic snapshot; takes no context and calls no provider other than a `ModePerOperation` provider's `HealthReporter.Health`. |
| `Sealed.IsAlive() bool` | Ciphertext still held — **not** "can be opened". |
| `Sealed.Parameters() SealingParameters` | The AEAD and KEK derivation that open the value: its header, or the headerless default ([Sealing parameters](#sealing-parameters)). No lock, no provider call; answers after `Destroy`; a nil value reports the zero value. |
| `WithAEAD(a SealingAEAD) SealerOption` | The AEAD every seal uses: `AEADAES256GCM`, the default and the only AEAD it accepts. Outside the allowed set: `ErrUnsupportedAlgorithm`; `AEADChaCha20Poly1305`: `ErrAlgorithmUnavailable`; both as `*AlgorithmError`. |
| `WithKEKDerivation(d KEKDerivation) SealerOption` | `ModeRootKey` only: the wrapping key's HKDF hash, SHA-256 (default), SHA-384 or SHA-512. Any other identifier: `ErrUnsupportedAlgorithm` as `*AlgorithmError`; with `ModePerOperation`: `ErrInvalidSealerOption`. |
| `Sealed.Destroy() error` | Idempotent; does not wait for in-flight opens; the error is always `nil`. `%v` and `%#v` print a redacted form. |
| `KeyProtector` | `Protect(ctx, key []byte) (blob []byte, err error)`; `Unprotect(ctx, blob, key []byte) error` |
| `RootUnsealer` | `UnsealRoot(ctx, dst []byte) error` |
| `HealthReporter` | `Health() error`: optional on a `KeyProtector`, found by type assertion. Non-blocking report of the provider's **in-process** sealing state: `nil` or `ErrSealerWiped`; `SoftwareProvider`'s also returns `ErrSealerDestroyed` after its `Destroy`. Believed and terminal. Not consulted in `ModeRootKey`. |
| `RootKeyBytes = 32` | Length of every root and of every key handed to a provider. |
| `SoftwareProvider`, `NewSoftwareProvider() SoftwareProvider` | An interface: `KeyProtector`, `RootUnsealer` and `HealthReporter` plus `Destroy`; the implementation is internal. root generated into a locked enclave at first use. `Protect` wraps under HKDF-SHA256 of the root (info `go-enclave v1 SoftwareProvider Protect key`), never the root `UnsealRoot` exports. State is behind a pointer: a copy shares the original's root and lock. `Health` never generates a root. |
| `SoftwareProvider.Destroy() error` | Releases the root and Protect key; later calls, on it or a copy, report `ErrSealerDestroyed`. Idempotent. |
| `WithBackend(b Backend) SealerOption` | `ModeRootKey`: the wrapping key and every KEK are imported into `b` (`PurposeWrappingKey`, `AlgorithmAES256GCM`); a handle with `AEAD` wraps inside the device, one with only `ByteAccess` wraps here. Data keys stay in this process. In `ModePerOperation` it only answers `WithRequireKeyScheduleErasure`. Nil or typed-nil: `ErrInvalidBackend`; in `ModeRootKey` only, a backend other than the locked-memory one that is not an `Importer`: `*CapabilityError` (`CapabilityImport`); in `ModePerOperation` a non-`Importer` backend is accepted. |
| `WithRequireKeyScheduleErasure() SealerOption` | `NewSealer` refuses, with `*KeyScheduleExposedError` matching `ErrKeyScheduleExposed`, a configuration where an AES key schedule would stay on the heap: each key class must be covered by `KeyScheduleErasure()` or by a backend that is a `Confiner` confining this process. Checked once, in `NewSealer`. |
| `KeyScheduleErasure() bool` | Whether this build erases AES key schedules (`GOEXPERIMENT=runtimesecret`, linux/amd64 or linux/arm64 (not Android)). See [Erasure under `runtime/secret`](#erasure-under-runtimesecret). |

## Provider contract

1. **Authenticated.** `Unprotect` refuses any blob its own `Protect` did not
   produce (tampered, truncated, forged, other provider) with an error matching
   `ErrSealedAuthentication`. A length mismatch is an authentication failure.
   Confidentiality alone (bare RSA-OAEP) does not qualify.
2. **Recover into the caller's buffer.** `Unprotect` writes into `key` (exactly
   the length `Protect` received); `UnsealRoot` writes into `dst` (exactly
   `RootKeyBytes`). Both alias locked pages.
3. **Retain nothing.** `Protect` must not keep `key`; a provider whose API
   returns a fresh slice must copy into the destination and wipe the transient.
   (`RootUnsealer` legitimately retains the root.)
4. **Blob is opaque** to go-enclave and non-empty; key IDs and versions live
   inside it. The `Sealer` copies it, so the provider keeps the slice it
   returned and may reuse it; `Unprotect` must not retain or modify the blob
   it is handed.
5. **Honor the context.** An already-ended context is refused before device work
   with an error matching `ctx.Err()`; a context ending mid-call returns
   promptly; a refused call writes no key material and, for `UnsealRoot`,
   consumes nothing a later call needs.
6. **Infrastructure failures are the provider's own errors**, not
   `ErrSealedAuthentication`.
7. **Concurrent calls.** The `Sealer` holds no lock of its own across a
   provider call, so concurrent seals and opens call the provider
   concurrently. A provider that ignores its context stalls only its own
   caller.
8. **`Health` does not block** and reports only in-process state; a provider
   whose key lives in a device returns `nil` unconditionally.

## Blob contract v1

This section is normative. It fixes the bytes the code writes today; it adds
no field to them. The known-answer vectors in
[`testdata/contract-v1`](../../testdata/contract-v1/) pin these bytes, for
this package and for a second implementer (see [Test strategy](#test-strategy)).
They cover [envelope versions](#envelope-version) 0, 2 and 3, version 3 under
each KEK derivation.

### Sealed envelope

A `Sealed` holds two byte strings side by side in memory (`sealed.go`
`sealedState`): `blob`, the wrapped data key, and `sealed`, the value under
that key. The code never concatenates them and writes no length or framing
between them: that framing is unpinned, because no serialized form exists
(see [Configuration and persistence](#configuration-and-persistence)).

Each value gets a fresh random data key (DEK) of `dekBytes` = 32 bytes
(`sealer.go` `seal`). `sealed` is AES-256-GCM (NIST SP 800-38D) under the DEK,
with a random 96-bit nonce from `cipher.NewGCMWithRandomNonce` (`aead.go`
`sealWithKey`, `openWithKeyInto`):

| Offset | Length | Field |
| --- | --- | --- |
| 0 | 12 | nonce, random |
| 12 | n | ciphertext; n is the plaintext length |
| 12 + n | 16 | GCM tag |

The AAD is the whole `blob`, byte for byte (versions 2 and 3 prefix it, and
version 3 names the AEAD in its header: see
[Envelope version](#envelope-version)). `sealedOverhead` = 12 + 16 = 28
bytes; n is at least 1 and at most `maxSealedPlaintext` = (2^32 − 2) × 16
bytes.

`blob` depends on the mode:

- `ModeRootKey`: a wrapped-key blob (below) of kind `blobKindDEK`, carrying
  the generation of the KEK that wrapped the DEK (`hierarchy.go`
  `protectRootKey`).
- `ModePerOperation`: exactly the non-empty bytes the provider's `Protect`
  returned, copied (`sealer.go` `protectPerOperation`). For a
  `SoftwareProvider` they are the [SoftwareProvider blob](#softwareprovider-blob);
  for any other provider they are [generic](#generic-providers).

#### Wrapped-key blob

`keywrap.go` `blobHeader`, `wrapKey`, `parseBlobHeader`, `unwrapKey`:

| Offset | Length | Field |
| --- | --- | --- |
| 0 | 1 | version: `blobVersion` = 1 |
| 1 | 1 | kind: `blobKindDEK` = 1, `blobKindKEK` = 2, `blobKindProvider` = 3 |
| 2 | 4 | generation, uint32, big-endian |
| 6 | 12 | nonce, random |
| 18 | k | wrapped key ciphertext; k is the key length, 32 for every key this package wraps |
| 18 + k | 16 | GCM tag |

The first `blobHeaderLen` = 6 bytes are the header, and the header is the AAD
of the wrap. That layout holds when the wrapping key is in locked memory. When
`WithBackend` puts it in a key handle with `AEAD`, the bytes after the header
are a random nonce of the handle's `NonceSize`, then the handle's `Seal`
output; their lengths are the handle's and are unpinned here.

A reader refuses, with `ErrSealedAuthentication`, a blob shorter than 6 bytes
or with a version other than 1 (`parseBlobHeader`); `unprotectRootKey` also
refuses a kind other than `blobKindDEK` and a generation the sealer does not
hold. The AEAD authenticates the rest.

#### Key hierarchy (`ModeRootKey`)

- **Root:** `RootKeyBytes` = 32 bytes from `RootUnsealer.UnsealRoot`.
- **Wrapping key:** HKDF-SHA256 (RFC 5869) of the root (SHA-384 or SHA-512
  when `WithKEKDerivation` names it: see [Sealing parameters](#sealing-parameters)), with a salt of
  `wrappingSaltBytes` = 32 random bytes drawn once per sealer, info
  `wrappingKeyInfo` = `"go-enclave v1 ModeRootKey KEK-wrapping key"`, and
  output length 32 (`hierarchy.go` `deriveWrappingKeyWith`). The salt stays in the
  sealer's memory and is written into no blob.
- **KEK:** `kekBytes` = 32 random bytes per generation, wrapped under the
  wrapping key as a blob of kind `blobKindKEK`; generations count from 1
  (`hierarchy.go` `newGeneration`, `firstGeneration`). KEK blobs stay in the
  sealer's memory; no envelope carries one.
- **Limits:** a KEK wraps at most `kekMessageLimit` = 2^31 DEKs (or the
  `WithKEKRotationLimit` value) before rotation, and `maxKEKGenerations` =
  2^31 bounds the generations.

### SoftwareProvider blob

`provider_software.go` `Protect`, `Unprotect`, `deriveProtectKey`:

- **Protect key:** HKDF-SHA256 (RFC 5869) of the provider's 32-byte root, with
  no salt, info `softwareProtectKeyInfo` =
  `"go-enclave v1 SoftwareProvider Protect key"`, and output length
  `RootKeyBytes` = 32.
- **Blob:** a [wrapped-key blob](#wrapped-key-blob) of kind
  `blobKindProvider` with generation 0, under the protect key in locked
  memory: 66 bytes for a 32-byte DEK.
- **Unprotect** accepts only version 1, kind `blobKindProvider` and
  generation 0, and only once the provider has protected a key; anything else
  is `ErrSealedAuthentication`.
- **Limit:** `softwareProtectLimit` = 2^31 `Protect` calls per provider, then
  `ErrProviderMessageLimit`.

`UnsealRoot` accepts no blob: it copies the 32-byte root into a destination
of exactly `RootKeyBytes` (otherwise `ErrInvalidSize`). A `ModeRootKey`
sealer over a `SoftwareProvider` therefore carries no provider blob.

### Generic providers

[Provider contract](#provider-contract) item 4 ("Blob is opaque") still holds for
every other provider. Contract v1 fixes only the envelope and the
SoftwareProvider blob. A provider such as the OP-TEE TA implements
SEAL/UNSEAL (0x3/0x4) against this section; go-enclave's side is the
arm-trustzone backend's `KeyProtector`
([KeyProtector](../backends/engineering.md#the-arm-trustzone-keyprotector)). The pinned
OP-TEE trusted application does not implement SEAL yet
([backend conformance](../backend-conformance/engineering.md#the-arm-trustzone-harness)).

### Versioning

Contract v1 is the format as documented here. Changing any byte of it is a
format change: it is a deliberate, reviewed decision, never a side effect,
because envelopes sealed by an older build must still open. That has happened
once, for the [envelope version](#envelope-version) alone.

## Envelope version

This section is normative. It adds one field to the [sealed
envelope](#sealed-envelope) and changes nothing else in contract v1.

- **The field.** `sealedState` holds `version` (`uint8`) beside `blob` and
  `sealed`. It is a field in memory, not a byte in either string: a reader
  recognizes contract v1 by the field, never by parsing bytes.
- **Contract v1 is the zero value**, `sealedVersionV1` = 0, the form without a
  version byte. Its `sealed`, `blob` and AAD are exactly as in
  [contract v1](#sealed-envelope); it opens unchanged.
- **Version 2**, `sealedVersionV2` = 2, binds the version byte into the AAD
  ahead of the blob: AAD = `0x02` || `blob`. Nothing else changes.
- **Version 3**, `sealedVersionV3` = 3, carries a header of three bytes,
  version || AEAD identifier || KEK derivation identifier, and binds it into
  the AAD ahead of the blob: AAD = `0x03` || AEAD || KEK derivation ||
  `blob`. `sealedState` holds the identifiers as `params` beside `version`,
  fields in memory like the version. Every new seal writes
  `sealedVersionCurrent` = 3; see [Sealing parameters](#sealing-parameters).
- **Versions 0 and 2 are headerless**: they open with AES-256-GCM and, in
  `ModeRootKey`, HKDF-SHA-256, exactly as before version 3, and report those
  parameters.
- **One function builds the AAD** for every seal and open: `sealed.go`
  `envelopeAAD(version, params, blob)`, which hands the headerless versions to
  `sealedAAD(version, blob)`.
- **An unknown version**, 1 and 4 to 255 included, is refused with
  `ErrUnknownSealedVersion` before the destination is allocated or any key is
  touched.
- **No migration.** Nothing rewrites or upgrades an existing envelope.
- If a serialized form is ever added, the version byte leads it; that form
  is a format change under [Versioning](#versioning) ([Configuration and
  persistence](#configuration-and-persistence)).

## Sealing parameters

This section is normative. The sealing AEAD and the KEK derivation are
recorded identifiers in the header of every
[version 3 envelope](#envelope-version), so a sealed value names what opens
it. Contract v1 gains no byte.

| Identifier | AEAD (`SealingAEAD`) | KEK derivation (`KEKDerivation`) |
| --- | --- | --- |
| 0 | none: refused | `KEKDerivationNone`: a `ModePerOperation` sealer, which derives no KEK |
| 1 | `AEADAES256GCM`: AES-256-GCM (SP 800-38D), the default | `KEKDerivationHKDFSHA256`: HKDF-SHA-256 (RFC 5869), the `ModeRootKey` default |
| 2 | `AEADChaCha20Poly1305`: ChaCha20-Poly1305 (RFC 8439), reserved and refused | `KEKDerivationHKDFSHA384`: HKDF-SHA-384 |
| 3 to 255 | outside the allowed set | 3: `KEKDerivationHKDFSHA512`: HKDF-SHA-512; 4 to 255 outside the allowed set |

- **Choice.** `WithAEAD` and `WithKEKDerivation` set the sealer's parameters
  (`sealerState.params`), checked by `NewSealer`. An identifier outside the
  allowed set, and `KEKDerivationNone` given to `WithKEKDerivation`, is
  `ErrUnsupportedAlgorithm`; ChaCha20-Poly1305 is `ErrAlgorithmUnavailable`;
  both as an `*AlgorithmError` naming the algorithm. `WithKEKDerivation` with
  `ModePerOperation` is `ErrInvalidSealerOption`.
- **AEAD.** The value's AEAD (`sealed`) is the one the header names. The
  [wrapped-key blobs](#wrapped-key-blob) stay AES-256-GCM: the AEAD
  identifier does not change them.
- **KEK derivation.** A `ModeRootKey` sealer derives its wrapping key with
  HKDF over the named hash, with the salt, info and 32-byte output of the
  [key hierarchy](#key-hierarchy-moderootkey) (`hierarchy.go`
  `deriveWrappingKeyWith`). HKDF-SHA-256 gives the same key as before.
- **ChaCha20-Poly1305.** go-enclave does not seal with ChaCha20-Poly1305.
  Identifier 2 stays reserved for it, so it never names another AEAD, and
  sealing and opening refuse it with `ErrAlgorithmUnavailable` before any key
  is touched.
- **Opening** (`sealer.go` `opensWith`) reads the header before the
  destination is allocated or any key is touched: an identifier outside the
  allowed set is `ErrUnsupportedAlgorithm`, an unavailable AEAD
  `ErrAlgorithmUnavailable`. A KEK derivation other than the sealer's cannot
  authenticate under its wrapping key and is `ErrSealedAuthentication`, as a
  generation the sealer does not hold is. A tampered identifier the sealer
  accepts changes the AAD, so the AEAD refuses it with
  `ErrSealedAuthentication`; so does a stripped header (version 3 read as 0
  or 2).
- **Reporting.** `Sealed.Parameters()` returns the `SealingParameters` the
  value opens with: its header, or for a headerless envelope AES-256-GCM and
  HKDF-SHA-256 (`KEKDerivationNone` in `ModePerOperation`). It takes no lock
  and answers after `Destroy`.
- **Test.** `TestAEADParameters_OpensAfterARebuiltSealer` opens a value under
  a sealer rebuilt from the same root key, in one process, for each of the
  three KEK derivations.

## Invariants

1. **Recovered plaintext only in locked pages.** `Seal` reads the caller's
   slice and wipes it on every return path but the `ErrSealSourceReadOnly`
   refusal, which cannot write it; this package makes no other copy of
   the plaintext. `Open` allocates the destination first,
   with capacity exactly the plaintext length, and decrypts in place; a length
   mismatch is refused **before** decrypting. `ErrPlaintextEscaped` guards the
   case of the AEAD reallocating: unreachable in software, and reachable when a
   `WithBackend` device key returns a recovered key outside the buffer it was
   given. **A refused open wipes the
   destination** once the AEAD, in software or in a device, has opened into
   it, and leaves it untouched if refused before: a device key's length
   cannot be checked first, its `Overhead` being only an upper bound.
2. **No `Sealer` or `Sealed` mutex across a provider call.** Two
   things do span one, by design: the init slot (a one-slot semaphore acquired
   in a `select` against `ctx.Done()`) spans `UnsealRoot`, and the read lock of
   the private, per-call enclave the provider reads from or writes into (the
   DEK, or the root destination) spans every provider call. Lock order is
   init slot, then the hierarchy mutex. The mutex is never held across a
   provider call, which is why rotation may hold it across a mint: rotation
   never calls the provider. It is held across a backend call: with
   `WithBackend` and a KEK handle that has an `AEAD`, it is held shared for a
   wrap or unwrap, and exclusive while a rotation wraps the new KEK, across the
   device's `Seal` or `Open`.
3. **At most one successful `UnsealRoot` per `Sealer`.** Success is the
   provider's result, not the caller's context: a call that returns an error
   (including one reporting the ended context) retains nothing, and a later
   seal calls `UnsealRoot` again; a call that returns `nil` succeeded even if the
   caller's context ended meanwhile — its root is retained and published, and
   only the abandoned caller is told of its context. A successful unseal
   followed by a failed KEK mint keeps the root and retries only the mint. A
   failed derivation of the wrapping key keeps nothing: the root is destroyed,
   and the sealer reports `ErrSealerWiped` from then on, that first time as a
   `*SealerWipedError` carrying the failure.
4. **A sweep overlapping a successful unseal leaves the sealer wiped.** The
   sweep generation is read before the unseal and, once a root has been
   obtained and retained, compared before the mint, after a failed mint, and at
   publication; on overlap the root (and KEK) are destroyed, the sealer reports
   `ErrSealerWiped`, and the provider is never asked again. An unseal that
   *fails* returns before that check and retains nothing, so a later seal may
   call `UnsealRoot` again even if a sweep overlapped the failed attempt.
5. **Fail closed after a sweep.** Once `WipeAll` destroys the root or current
   KEK (`ModeRootKey`), every seal and open that reaches the hierarchy reports
   `ErrSealerWiped` (an open can still fail earlier, for example on its budget
   or a refused locked page); the sealer never mints a replacement. That holds
   for a sweep that overlaps KEK **rotation** too: rotation reads the sweep
   sequence before it inspects anything, and if a sweep ran at any point
   during it — including one that skipped the root because the rotation was
   borrowing it — the new generation is discarded, the old KEK and the root
   are destroyed, and the call reports `ErrSealerWiped`. One exception: with
   `WithBackend`, if importing the new KEK into the backend fails, the call
   returns that import error before it checks the sweep, and the old keys stay
   as the sweep left them. A release the kernel
   refuses in that cleanup — or while discarding a KEK whose mint failed — is
   reported with the error, never suppressed. Key bytes are wiped before any
   unmap is attempted, so a refusal leaves locked pages, not key material: the
   sealer retries its published root and KEK on every seal or open that finds
   the hierarchy dead, and an unpublished generation is owned by the `WipeAll`
   ledger, which retries every refused release. Recovery
   is constructing a new `Sealer` (and re-sealing from source).
6. **Wrapping key and KEK rotation.** The sealer never encrypts under the
   provider's root: inside the unseal's own borrow it replaces the root with
   a wrapping key derived from it, HKDF (SHA-256 by default, or the hash
   `WithKEKDerivation` names) under a 256-bit salt drawn for
   this sealer alone. Sealers sharing a provider — or one sealer per boot of
   a hardware root that unseals the same key every time — therefore never
   share a wrapping key, and the per-sealer bound below bounds a real key.
   A KEK generation wraps at most 2^31 DEKs — or the smaller
   crypto-period `WithKEKRotationLimit` set — then a new generation is minted
   under the wrapping key (no provider call); at most 2^31 generations, then
   seals fail with `ErrSealerExhausted`. The retired KEK's
   enclave is destroyed; its blob, wrapped under the wrapping key, is kept while a live value
   sealed under that generation references it, so those values still open
   (one transient locked page per retired-generation open), and is wiped and
   deleted when the last such value is destroyed (`dropIfUnusedLocked`). A retired
   KEK whose `Destroy` the backend refuses is never dropped: the sealer keeps
   it until a `Sealer.Destroy` releases it, and the seal that rotated
   fails with a `*CleanupError`; the new generation is published, so later
   seals go on under it.
7. **`SoftwareProvider` message bound.** In `ModePerOperation` its single
   Protect key protects at most 2^31 keys, then `Protect` returns `ErrProviderMessageLimit`.
8. **Context checks.** Every provider-reaching call checks `ctx` on entry,
   again after winning the init slot (before `UnsealRoot`), and after each
   provider call returns. An already-ended context on `NewSealed` is refused
   before the process sealer is looked up, so it never installs the default.
   In `ModeRootKey`, `Open` makes no provider call and checks `ctx` on entry only.
   In both modes, an `OpenIn` that imports into a backend also checks `ctx`
   after its `Import` returns.
9. **Destroy fails closed.** `Sealer.Destroy` takes the hierarchy's write
   lock, so it waits for a data-key wrap or unwrap in progress, but not for the
   rest of a seal or open, nor for a provider. A seal or open checks the sealer
   again after it has encrypted or decrypted the value, and reports
   `ErrSealerDestroyed` if `Destroy` ran meanwhile. An
   initialization blocked in `UnsealRoot` sees the destroyed state when it
   returns, publishes nothing and releases the root it produced. An `OpenIn`
   into a backend other than locked memory checks the sealer again after its
   `Import` returns, so a plaintext handle imported while `Destroy` ran is
   destroyed, not returned. A sealer never re-keys after `Destroy`.
10. **Process sealer is one-shot.** `SetSealer` fails with `ErrSealerInstalled`
   after any install, including the lazy default from the first `NewSealed`.
11. **`Sealed.Destroy` does not wait for opens in flight.** They complete
    against the envelope they pinned; the last one out wipes the ciphertext;
    opens starting afterwards return `ErrEnclaveDestroyed`.
12. **`OpenIn` admits one reservation, first.** An open refused **before** the
    destination is allocated — destroyed value, nil allocator, context already
    ended, budget refused — allocates nothing. Once the destination is
    allocated, the DEK page (and, for a retired generation, a KEK page) follow
    unadmitted, and a later failure (provider, authentication, context) has
    already allocated them; they are destroyed before `Open` returns. Peak use
    can therefore exceed the budget by one page (two across a retired-generation
    unwrap) per open **in flight**. That bound assumes those destroys succeed: a
    transient whose release the kernel refuses stays mapped, on the `WipeAll`
    ledger, until a later retry reclaims it.
13. **A refused handle `Destroy` is never dropped.** A key or plaintext
    handle the sealer no longer needs (a retired KEK, an import that failed or
    lacked a capability, an `OpenIn` result under a destroyed sealer or an
    ended context) whose `Destroy` fails still holds its material. The sealer
    keeps it, the operation fails with a `*CleanupError`, and every
    `Sealer.Destroy` retries it, keeping the ones that refuse again.

## Error semantics

| Error | From | Meaning |
|---|---|---|
| `ErrSealFailed` (`*SealError`) | seal paths | AEAD, CSPRNG, provider or `WithBackend` device-key failure (the `Cause`), or the context ended (`Cause` matches `ctx.Err()`). |
| `ErrOpenFailed` (`*OpenError`) | `Open`, `OpenIn` | The context ended, or a `ModePerOperation` provider, a `WithBackend` device key or `OpenIn`'s destination backend failed with its own error (the `Cause`, reachable). It says nothing about the value, which is intact, and nothing about whether the provider's failure is transient. It can **also match** a verdict the provider returned as the context ended — `ErrSealedAuthentication`, `ErrSealerWiped`, `ErrEnclaveDestroyed` — so test those first, then inspect the provider's cause before retrying (see [Classifying an open failure](#classifying-an-open-failure)). |
| `ErrSealedAuthentication` | open paths, providers | Tampered, truncated, forged, re-paired or foreign. Deliberately indistinguishable between causes. |
| `ErrSealerWiped` (bare, or `*SealerWipedError` carrying the failure that met the sweep) | all sealing paths, `Openable` | **This sealer could not serve this operation because an enclave it was using is gone** — not, on its own, proof that the sealer is dead. See [Where `ErrSealerWiped` comes from](#where-errsealerwiped-comes-from). |
| `ErrOpenabilityUnknown` | `Openable` | A sweep ran since sealing (or during it), `ModePerOperation`, and the provider reports no health. Open the value to find out. |
| `ErrEnclaveDestroyed` | `Open`, `OpenIn`, `Openable`; seal paths | From `Openable`, and from `Open`/`OpenIn` before any work: the `Sealed` was destroyed (or is nil). From `SealFrom` and `NewSealedFrom` before any work: the source handle is nil or destroyed. From later in a seal or open: an enclave **this call** allocated was destroyed by a concurrent `WipeAll`, and the sealed value may be intact — the DEK while sealing the material under it (either mode), the open's destination or DEK while decrypting into it (either mode), or the DEK while a `ModePerOperation` provider uses it. A provider returning it is passed through too. In `ModeRootKey` the same holds for a per-call key destroyed during the wrap or unwrap under the KEK; only when a **hierarchy** key (the root or the current KEK) is dead does the failure become `ErrSealerWiped` (see below). |
| `ErrLockedMemoryUnavailable` | seal, open | Kernel refused a locked page; the sealed value survives an open failure. |
| `ErrBudgetExhausted` | `OpenIn` | Over budget; never falls back to an unbudgeted open. Decided before any provider call. |
| `ErrEmptyEnclave`, `ErrMaterialTooLarge` | seal | Empty input; input above AES-GCM's single-message limit, (2^32−2)·16 bytes, or whose sealed length would not fit in an `int` (about 2 GiB on 32-bit platforms). |
| `ErrSealerDestroyed` | all sealing paths, `Openable`, `SoftwareProvider` | `Destroy` ran on the sealer (or on its software provider). Permanent. |
| `ErrSealerNotConstructed` | `SetSealer` | The `Sealer` was not built by `NewSealer` (another implementation of the interface). `Open` never returns it: a `Sealed` always holds the sealer that built it, and a destroyed `Sealed` reports `ErrEnclaveDestroyed`. |
| `ErrInvalidProvider` | `NewSealer` | A provider option was given nil or a typed nil, or both provider options were given. |
| `ErrInvalidSize` | `SoftwareProvider.UnsealRoot` | The destination is not `RootKeyBytes` (32) long; nothing is written. |
| `ErrInvalidImport` | seal paths with `WithBackend`; `OpenIn` | The backend's `Import` broke its contract. Returned as is, not wrapped as a seal or open failure. |
| `ErrSealerExhausted` | `Seal` (`ModeRootKey`), as the `Cause` of a `*SealError` | A rotation would need a KEK generation past 2^31, the bound on the sealer's own wrapping key. Nothing is minted; existing values keep opening; new seals need a new `Sealer`. |
| `ErrInvalidSealerOption` | `NewSealer` | A `SealerOption` in the list was nil, or `WithKEKDerivation` was given for `ModePerOperation`, which derives no KEK. |
| `ErrInvalidBackend`, `ErrNilAllocator`, `*CapabilityError` | `NewSealer` (`WithBackend`), `OpenIn`, `SealFrom`, seal paths with `WithBackend` | A nil or typed-nil backend; a typed-nil allocator in `OpenIn`; a backend or handle without the capability the call needs: `CapabilityImport` for `NewSealer` and `OpenIn`; `CapabilityBytes` for a `SealFrom` source, or when the handle `OpenIn` imported has no `ByteAccess`; `CapabilityAEAD` when a key a seal imported has neither `AEAD` nor `ByteAccess`. See [Exported surface](#exported-surface). |
| `ErrSealSourceReadOnly` | `Seal`, `NewSealed` | The data is a view this process cannot write (such as a frozen memory enclave's bytes inside its `WithBytes`); `Seal` wipes its input, so it is refused before any key is touched and the data is left as it was. Use `SealFrom`. |
| `ErrKeyScheduleExposed` (`*KeyScheduleExposedError`) | `NewSealer` with `WithRequireKeyScheduleErasure` | A key class would leave its AES key schedule on the heap unerased. `Name` is the first one found: `wrapping-key` or `dek` ([which](../backends/architecture.md#key-schedule-exposure)). |
| `ErrInvalidRotationLimit` | `NewSealer` | `WithKEKRotationLimit` of zero, above 2^31, or given for `ModePerOperation`. |
| `ErrSealerInstalled`, `ErrNilSealer` | `SetSealer` | One-shot install; a nil or typed-nil sealer. |
| `ErrProviderMessageLimit` | `SoftwareProvider.Protect` | Per-key message bound reached. |
| `ErrProviderNotConstructed` | Every `SoftwareProvider` method but `Destroy` | The provider was not built by `NewSoftwareProvider`. Only this package can meet it: the implementation is internal. |
| `ErrUnknownSealedVersion` | `Open`, `OpenIn` | The envelope's version is neither contract v1, 2 nor 3 ([Envelope version](#envelope-version)). Refused before any allocation or key. |
| `ErrUnsupportedAlgorithm` (`*AlgorithmError`) | `NewSealer`, `Open`, `OpenIn` | An AEAD or KEK derivation identifier outside the allowed set, in an option or an envelope header ([Sealing parameters](#sealing-parameters)). An open refuses it before any allocation or key. |
| `ErrAlgorithmUnavailable` (`*AlgorithmError`) | `NewSealer`, `Open`, `OpenIn` | The reserved identifier for ChaCha20-Poly1305, which go-enclave does not provide. An open refuses it before any allocation or key. |
| `ErrPlaintextEscaped` | open | Defensive. Unreachable in software while destination capacity is exact; a `WithBackend` device key that returns the recovered key outside the destination causes it. |
| `ErrCleanupFailed` (`*CleanupError`) | `OpenIn` into an `Importer`, seals and `Destroy` of a `WithBackend` sealer | A handle the operation no longer needed refused its `Destroy` and still holds its material; the sealer keeps it for `Sealer.Destroy` to retry ([invariant 13](#invariants)). `Failure` is the operation's own error, reachable with `errors.Is`, or nil when only the cleanup failed; `Causes` holds what each refused `Destroy` or release returned. It is also how any failure that came with a failed cleanup is reported. |

### Context error shapes

Built by `contextFailure` in [errors.go](../../errors.go): a `*SealError` or
`*OpenError` matching `op` (`ErrSealFailed` or `ErrOpenFailed`), whose `Cause`
holds the context's error, any `context.Cause` and any provider error, each
reachable through `errors.Is`/`errors.As`. It renders as `<op>: <ctx.Err()>`,
then `: <cause>` when the cause is distinct, then `; provider: <error>`.

| Situation | Matches (`errors.Is`) |
|---|---|
| Context ended before or between provider calls | `op`, `ctx.Err()` |
| Provider returned an error wrapping `ctx.Err()` | `op`, the provider's error (and so `ctx.Err()`) |
| Provider returned some other error as the context ended | `op`, `ctx.Err()`, the provider's error — so a forgery verdict stays visible alongside the cancellation |
| `context.Cause` distinct from `ctx.Err()` | additionally the cause |
| Queued for the init slot when the context ended | `ErrSealFailed`, `ctx.Err()` |
| Successful unseal, then failed mint, context ended | `ErrSealFailed`, `ctx.Err()`, the mint failure; the root is kept |

While the context is live, a provider error passes through unwrapped when it
matches one of these sentinels, and becomes the `Cause` of a `*SealError` or
`*OpenError` otherwise
(`providerFailure` and its `providerVerdicts` table in [errors.go](../../errors.go)):

- open: `ErrSealedAuthentication`, `ErrSealerWiped`, `ErrSealerDestroyed`,
  `ErrOpenFailed`, `ErrLockedMemoryUnavailable`, `ErrEnclaveDestroyed`;
- seal: `ErrSealerWiped`, `ErrSealerDestroyed`, `ErrSealFailed`,
  `ErrLockedMemoryUnavailable`, `ErrProviderMessageLimit`, `ErrEnclaveDestroyed`.

### Where `ErrSealerWiped` comes from

It is a distinct error, not a reuse of `ErrSealedAuthentication`: a sealer
that silently re-keyed after a sweep would seal successfully and fail only on
older values, as apparent tampering, sending an operator after an attacker
who does not exist.

Three paths produce it. Paths 1 and 2 are permanent for that sealer; path 3 is
whatever the provider means by it:

1. **The hierarchy is dead** (`ModeRootKey`): the root or the current KEK was
   destroyed by a sweep, or a sweep overlapped initialization and the retained
   root was discarded, or deriving the wrapping key from the unsealed root
   failed ([invariant 3](#invariants)). Every later seal and open that reaches the hierarchy
   fails the same way.
2. **`SoftwareProvider`'s root or Protect key is dead** (a sweep destroyed it). Permanent for
   the PROVIDER: it refuses every later `Protect`, `Unprotect` and
   `UnsealRoot` rather than minting a new root. That makes it permanent for a
   `ModePerOperation` sealer using the provider, and for a `ModeRootKey`
   sealer that still needs a successful unseal. It does NOT reach a
   `ModeRootKey` sealer that is already initialized: `UnsealRoot` copied the
   root into the sealer's OWN locked root, and that sealer consults only its
   own root and KEK — if the sweep skipped those (they were borrowed) and no
   initialization or rotation overlap invalidated them, it keeps working.
3. **A provider or its `HealthReporter` returned it.** Its
   permanence is the provider's own statement; a hardware provider may use it
   for a key that is gone for good, or for a device that is merely unreachable.
   Inspect the provider's cause before acting on it.

A sweep that destroys only a **per-call** enclave — the call's own DEK, or a
retired KEK materialized for one unwrap — is not one of these paths:
`hierarchyFailure` ([hierarchy.go](../../hierarchy.go)) reports `ErrSealerWiped` only
when a hierarchy key the operation used (the root, or the current KEK) is
itself dead, and otherwise passes `ErrEnclaveDestroyed` through. That failure
is this call losing its working key, and the sealer keeps working.

A KEK being **minted** is the exception, deliberately. Any sweep that overlaps
initialization or rotation — even one that spared the root and the current KEK
because they were borrowed — wipes the whole hierarchy and reports
`ErrSealerWiped` (path 1): publishing a generation minted across a sweep would
hand back a working sealer after a `WipeAll`, the silent re-keying
`ErrSealerWiped` exists to prevent.

Path 3 is the one whose permanence the package cannot vouch for, so still
check the sealer's health before acting on `ErrSealerWiped` from a provider —
`Openable()` on a value it sealed reports it for path 1 or 2, or relays the provider's
`HealthReporter` answer.

### Classifying an open failure

Several sentinels can match one error, so test in this order and act on the
first match:

1. `ErrSealedAuthentication` — a forgery verdict; never retry, investigate.
2. `ErrSealerWiped` — this sealer could not serve the operation. Check
   `Openable()` before concluding anything: `ErrSealerWiped` there means the
   sealer's own keys are gone (or the provider's `HealthReporter` says so); `nil` or
   `ErrOpenabilityUnknown` means they are not known to be gone — the provider
   itself returned `ErrSealerWiped` (inspect the provider's error). A sweep
   that destroys only a per-call enclave is not reported this way; it is
   `ErrEnclaveDestroyed`. Do not retry during a shutdown sweep.
3. `ErrSealerDestroyed`, `ErrEnclaveDestroyed` — the sealer or the value was
   destroyed, or a sweep destroyed this call's working enclaves during
   shutdown; do not retry.
4. `ErrBudgetExhausted`, `ErrLockedMemoryUnavailable` —
   resource refusals; the value is intact and a later retry can succeed.
5. `ErrOpenFailed` — the context ended, or a provider failed with its own
   error. The value is intact, but `ErrOpenFailed` alone does not say the
   failure is transient: a provider's permanent errors (a deleted or disabled
   key, a revoked authorization) are wrapped under it exactly like transient
   ones, and the same error can carry a cancellation AND a provider failure
   that arrived as the context ended. Classify the provider's cause FIRST with
   `errors.Is`/`errors.As`: a permanent cause means do not retry, whatever
   else it carries; a transient one means retry. Only when no provider cause
   rules it out is a cancellation worth retrying with a live context.

### Openable

| Sealer | After no sweep | After a sweep |
|---|---|---|
| `ModeRootKey` (any provider) | `nil` | `ErrSealerWiped` if the root or current KEK was destroyed, else `nil` |
| `ModePerOperation` + `SoftwareProvider` | `nil` | `ErrSealerWiped` if the sweep destroyed the provider's root, or only its `Protect` key; `nil` if both survived (the root was borrowed when the sweep's context ended) or the root was never created |
| `ModePerOperation` + `HealthReporter` provider | `Health()` | `Health()` |
| `ModePerOperation`, no `HealthReporter` | `nil` | `ErrOpenabilityUnknown` |

After `Sealer.Destroy`, every row reports `ErrSealerDestroyed`.

`nil` is narrower than "will succeed": it does not predict authentication
failures, a refused locked page, or device availability.

## Key-schedule heap exposure

This package never writes recovered plaintext to the heap. The **keys** do
reach it, on every seal and open, and those copies outlive the call: `aes.NewCipher` returns a heap-allocated
block whose first round key is the AES-256 key itself (byte-exact on the
hardware-AES path, which is also the path taken under `GODEBUG=fips140=only`; as big-endian words on the
generic path). Go neither zeroes nor finalizes it, so the copy persists until
the allocator reuses the span — in a quiet process, effectively until exit. A
reader needs access to this process's anonymous memory (`ptrace` or
`/proc/<pid>/mem` at the same uid, a swap device, a cold-boot image, or a core
dump the hardening did not stop); `mlock` and `MADV_DONTDUMP` do not cover the
heap. Per key class, and when its schedule reaches the heap:

| Key | Schedule on the heap | A recovered copy opens |
|---|---|---|
| DEK | Every seal and every open of that value, in every mode | That value (its ciphertext is on the heap too) |
| KEK (`ModeRootKey`) | Every DEK wrap (seal) and unwrap (open) under it | Every value of its generation |
| Root (`ModeRootKey`) | Once, at initialization: the HMAC state of the wrapping-key derivation (`deriveWrappingKeyWith`) | Everything this provider's root keys, in any sealer |
| Wrapping key (`ModeRootKey`) | Every KEK mint — the first seal and each rotation (`newGeneration`) — and every open of a value under a retired generation | Everything this sealer sealed |
| `SoftwareProvider` root (`ModePerOperation`) | Once, at the first `Protect`: the HMAC state of the Protect-key derivation (`deriveProtectKey`) | Everything |
| `SoftwareProvider` Protect key (`ModePerOperation`) | Every `Protect` and `Unprotect` | Everything this provider protected |

In `ModePerOperation` with a hardware provider, the long-lived key never enters
the process, but DEK schedules still do: values sealed or opened recently remain
recoverable until their schedules' memory is reused. This is accepted rather than replacing the standard library's AES (see [architecture.md](architecture.md#rejected-alternatives)).

Measured on go1.27 linux/amd64: the `aes.NewCipher` block is 488 bytes (the
512-byte size class), one per AES operation, with the key at offset 8 —
byte-exact on the hardware path, as eight big-endian `uint32` words on the
generic path (`GODEBUG=cpu.aes=off`). Size and offset follow the block layout
and nothing depends on them; the key's presence is what matters.
`withAEAD` ([aead.go](../../aead.go)) is the only place this package builds an
AES key schedule; the two HKDF derivations in the table are the other places
it hands key bytes to the standard library. With `WithBackend`, a KEK or
wrapping key whose handle has `AEAD` builds no schedule here, but opening a
value under a retired generation unwraps that KEK into a locked page of this
process, and its schedule reaches the heap. `TestSealed_KeyScheduleReachesTheHeapAsDocumented` fails if the
key stops appearing in the schedule in either form, or `NewCipher` stops
allocating; either means this section must be re-measured. Core-dump
suppression does not close the window everywhere: `RLIMIT_CORE` may be
refused, Windows has none, and a Linux `core_pattern` pipe ignores it.

### Erasure under `runtime/secret`

Built with `GOEXPERIMENT=runtimesecret` for `linux/amd64` or `linux/arm64` (not Android),
every AES operation in the package (`withAEAD`), and the derivation of a
`ModeRootKey` sealer's wrapping key from its root (`deriveWrappingKeyWith`), and
the `SoftwareProvider`'s HKDF derivation of its Protect key from its root
(`deriveProtectKey`), runs
under `runtime/secret.Do`, which erases the operation's registers and stack when it returns
and its heap allocations — the key schedule included — once the garbage
collector finds them unreachable. No `cipher.Block` or `cipher.AEAD` outlives
the call, so nothing escapes it. In that build the table above describes a
window that closes at the next collection instead of at heap reuse.
`KeyScheduleErasure()` reports which build is running; a deployment that
relies on erasure should check it at startup.

Everywhere else (`KeyScheduleErasure() == false`) the exposure is exactly as
described above. `make test-runtimesecret` proves the claim for `withAEAD` by sweeping the
process's memory for a key after GC: a control run outside `secret.Do` must
find the schedule (so the sweep can see what it claims is erased), and the
same operations through `withAEAD` must leave nothing.

## FIPS 140-3

Three different claims, and this package makes only the first two:

1. **Approved algorithms.** Every encryption in this process is AES-256-GCM
   through `cipher.NewGCMWithRandomNonce` (a key `WithBackend` puts in a
   handle with `AEAD` wraps in the device, under the device's algorithm), and a `ModeRootKey` sealer derives its
   wrapping key with HKDF over SHA-256, SHA-384 or SHA-512 (`crypto/hkdf`,
   a 32-byte key and salt); all are approved algorithms in Go's FIPS 140-3
   module. ChaCha20-Poly1305, not approved, is refused for sealing and
   opening in every build ([Sealing parameters](#sealing-parameters)). There is no
   `NewGCM` fallback.
2. **Strict-mode compatibility, tested.** `make test-fips` (run in CI's full tier and on
   release) builds and runs the tests under `GODEBUG=fips140=only` twice: with
   `GOFIPS140=v1.26.0`, the pinned Go Cryptographic Module, and with
   `GOFIPS140=latest`. That is compatibility EVIDENCE,
   not proof: Go documents `fips140=only` as a best-effort check that can miss
   a non-approved use (false negatives) and as unsuitable for production, and
   it only sees the paths the tests execute. The v1.26.0 run
   builds on the module's frozen snapshot, which the toolchain ships;
   the `latest` run builds on the toolchain's current source, and shows a
   change in the coming module before it is pinned. A
   green run says the tested paths raised no strict-mode error; it does not
   prove that no path uses a non-approved algorithm, and it is not
   validation. `make test-fips` covers the root module only: no gate runs a
   `backends/*` module's tests in strict mode. The TPM provider does not work
   under `GODEBUG=fips140=only`: its sessions encrypt parameters with AES-128
   CFB ([TPM Protect](#tpm-protect)), and Go's `crypto/cipher` panics on CFB in
   that mode, so a seal or an open through the provider panics.
3. **A validated deployment** is the consumer's configuration: build with
   `GOFIPS140` set to a specific module snapshot version whose CMVP certificate
   status you have checked, and operate it as that module's security policy
   requires — normally `GODEBUG=fips140=on`. `fips140=only` is a testing aid,
   not a production setting. The gates build and test against the
   v1.26.0 snapshot and `latest`, and no other; this library ships no FIPS
   build of its own. A consumer whose build and operation are those above, with
   `GOFIPS140=v1.26.0`, can say: "Built on the Go Cryptographic Module v1.26.0,
   NIST certificate 5581, run in its approved mode." The sources are the
   [NIST record of certificate 5581](https://csrc.nist.gov/projects/cryptographic-module-validation-program/certificate/5581)
   and Go's [FIPS 140-3 page](https://go.dev/doc/security/fips140), which names
   that certificate for v1.26.0. The certificate covers the module, not this
   library or the consumer's product: before using the sentence, the consumer
   checks the record's current status and caveat and follows the module's
   security policy.

`GOEXPERIMENT=boringcrypto` builds fail every seal with `ErrSealFailed`
wrapping `cipher: NewGCMWithRandomNonce requires aes.Block` — deliberately;
use Go's native FIPS 140-3 module.

## Configuration and persistence

Configuration is code: `NewSealer` options or `SetSealer`. No environment
variables. **No persistence**: there is no constructor for sealed bytes, and the
envelope, laid out as [contract v1](#blob-contract-v1), is keyed to a
process-lifetime `Sealer` (an AST guard test keeps it that way).

## Test strategy

Each command runs from a clone of the repository.

- `make test-sealing` runs the unit tests: the whole root package with
  `-race` at `-cpu=1,2,8`, the same run as every other feature's unit target,
  not this feature's tests alone. It needs a soft `RLIMIT_MEMLOCK` of at least
  2 MiB ([prerequisites](../../CONTRIBUTING.md#unit-test-prerequisites)).
- `make integration-test-sealing` runs this feature's integration tests,
  selected by name, in the devcontainer; it needs Docker.
- `make integration-test-tpm` runs the TPM provider against `swtpm`, on the
  host, with `swtpm` and `swtpm-tools` installed.

- Unit and race tests for seal/open, rotation, context shapes, `Openable`,
  installation and the init slot (`make test`, `make coverage`).
- Known-answer vectors in
  [`testdata/contract-v1`](../../testdata/contract-v1/) pin [blob contract
  v1](#blob-contract-v1): `contract_v1_test.go` rebuilds every byte with a
  standard-library reference encoder written from this document and opens
  every vector, and every refusal, through the package's own paths. FIPS
  strict mode refuses a GCM with a caller's nonce, so there the reference
  opens the vectors instead of rebuilding them. The
  vectors cover envelope versions 0, 2 and 3, version 3 under each KEK
  derivation.
- Linux tests sweep the process's memory with `memscan.Find` for complete
  copies of known plaintext at chosen moments, as evidence that the tested
  executions left plaintext only in locked pages. The sweep reads every
  readable anonymous mapping, named or not, every writable mapping, and
  memfd, `/dev/shm`, SysV and unlinked mappings whatever their write
  permission; it leaves out only mappings without read permission,
  read-only views of files on disk and the locked mapping that holds the
  needle itself. A mapping it cannot read fails the whole
  sweep: it relists the mappings and retries, three listings in all, and the
  test fails if the error remains. It steps over only pages
  `/proc/self/pagemap` marks as guard regions, and never reads `[vvar]`,
  `[vvar_vclock]` or `[vsyscall]`. It is evidence, not proof: the sweep
  looks only for whole needles, and sees only the paths and moments the
  tests exercise. A test pins the documented key-schedule heap exposure.
- Package-private `resetProcessSealerForTest` exercises the one-shot install.
- Context and lock tests never sleep or race a clock: providers block on
  channels the test closes, and deadlines are contexts the test expires by
  hand, so each test fixes its interleaving.
- Counters that would take 2^31 operations to reach (KEK messages,
  generations, `SoftwareProvider`'s Protect budget) are positioned at the
  boundary by in-package tests; the integration suite cannot reach them.
- One placement has no deterministic test: the seal path translates a wrap
  failure with `hierarchyFailure` before releasing the hierarchy's read lock,
  because a rotation waiting on the write lock destroys the outgoing KEK and
  a later check would read that retirement as a sweep. No seam holds that
  window open.
- Fuzz targets feed the parsers bytes go-enclave did not produce. None may
  panic, and each refusal must leave the destination as
  [invariant 1](#invariants) states.
  `FuzzSoftwareProviderUnprotect` checks that `Unprotect` opens only its own
  `Protect` blob and refuses every other blob with `ErrSealedAuthentication`,
  or with `ctx.Err()` for an ended context. `FuzzSoftwareProviderRoundTrip`
  checks that `Unprotect` returns any protected 32-byte key exactly.
  `FuzzUnwrapKey` checks that `parseBlobHeader` refuses a short or
  wrong-version frame and that `unwrapKey` refuses every blob `wrapKey` did not
  produce. `FuzzOpenWithKeyInto` checks that a mutated ciphertext or AAD is
  refused, and that a wrong-length destination is refused before decryption.
  `FuzzUnwrapKeyDevice` and `FuzzOpenOnDeviceInto` do the same for a wrapping
  key that encrypts in its device (`openOnDeviceInto`), at every nonce size
  including 0, through a fake key that is honest or misbehaves: a plaintext
  returned outside the destination is refused with `ErrPlaintextEscaped` and
  wiped, one of the wrong length with `ErrSealedAuthentication`, and a device
  failure is an `*OpenError` carrying it.
- Provider behavior is checked by [provider-conformance](../provider-conformance/engineering.md),
  which `SoftwareProvider` passes in this repository's own tests.
- The TPM provider (`backends/tpm`) runs the same conformance suite, with its
  residue sweep, checks its sealed blob's length and checks that it reclaims
  the TPM's handles after interrupted commands
  (`TestReclaimAfterInterrupt_OnSWTPM`) against a software TPM:
  with `swtpm` and `swtpm-tools` installed, `make integration-test-tpm` starts
  a throwaway swtpm on 127.0.0.1 (`SWTPM_PORT`, default 2321, and
  `SWTPM_CTRL_PORT`, default 2322), runs the module's swtpm-tagged tests under
  `-race` against it, and stops it on exit. Without `swtpm` on `PATH` the
  target fails; it does not skip. CI runs it on the full tier; a pull request
  on that tier runs it only when it changes `backends/tpm/`,
  `scripts/swtpm-fixture.sh` or `.github/workflows/ci.yml`.
- `make test-fips` runs the suite in FIPS strict mode, once with `GOFIPS140=v1.26.0` and once with `GOFIPS140=latest` (see [FIPS 140-3](#fips-140-3)).

## TPM provider (`backends/tpm`)

The mechanism of the TPM `KeyProtector`; its design and threat model are in
[architecture.md](architecture.md#tpm-provider), its names in
[api.md](api.md#tpm-provider-backendstpm).

### TPM open

`Open("")` opens `DefaultPath`, `/dev/tpmrm0`; on Linux, `Open` also takes
another device path such as `/dev/tpm0`, or a simulator's command socket as
`unix:<path>` or `tcp:<host:port>` ([TPM transports](#tpm-transports)). A
device path must be absolute and name a character device; any other is refused
with an error matching `ErrDeviceUnavailable`. On other systems `Open` returns an error matching `ErrUnsupportedPlatform`. On
Linux, an `Open` that cannot map and lock its response buffer (typically a
too-small `RLIMIT_MEMLOCK`) returns an error matching `ErrLockedMemory`. The
retries of [TPM error mapping](#tpm-error-mapping) default to 5 attempts with a
20 ms back-off that doubles after each attempt; `WithRetry` sets both. A call
waiting for the provider when `Close` starts, and a call after `Close`, returns
`ErrClosed` without reaching the device. The checks a call makes before it
takes the provider (an ended context, a key size, a malformed blob) come first
and return their own error.

### TPM Protect

1. Refuse an ended context with `ctx.Err()`; refuse a key that is empty or
   longer than `MAX_SYM_DATA` (128 bytes, the bound of
   `TPM2B_SENSITIVE_DATA`) with `ErrKeySize`. Both happen before any device
   work.
2. Copy `key` into a locked transient; from here on the provider never reads
   the caller's slice again.
3. Create the [parent](architecture.md#tpm-parent), then start an HMAC session
   salted to it (`TPM2_StartAuthSession` with the parent as `tpmKey`, ECDH
   salt), with AES-128 CFB parameter encryption of the first command
   parameter (`decrypt` session attribute).
4. `TPM2_Create` under the parent, authorized by that session, of a sealed
   data object: a `TPM_ALG_KEYEDHASH` object with scheme `TPM_ALG_NULL`,
   nameAlg SHA-256, empty `authPolicy`, `objectAttributes` = `fixedTPM |
   fixedParent | userWithAuth | noDA`, `inSensitive.userAuth` empty and
   `inSensitive.data` = the transient. `sensitiveDataOrigin`, `sign` and
   `decrypt` stay clear: the TPM refuses a sealed data object whose
   `sensitiveDataOrigin` is set while the caller supplies the data.
5. Flush the session and the parent on every path, or reclaim them when the
   stream is out of step ([TPM concurrency](#tpm-concurrency)), and wipe the
   transient. Return the blob only as the last step: a context that ended
   returns an error matching `ctx.Err()`, a failed flush, reclaim or command
   returns the provider's own error, and the blob is discarded.

### TPM blob layout

The blob is the provider's own, opaque to go-enclave
([Generic providers](#generic-providers)). Every multi-byte integer is
big-endian, as the TPM marshals it:

| Offset | Length | Field |
| --- | --- | --- |
| 0 | 1 | version: `tpmBlobVersion` = 1 |
| 1 | 2 | p: size of `TPMT_PUBLIC` (the `TPM2B_PUBLIC` size field) |
| 3 | p | `TPMT_PUBLIC` of the sealed object, as `TPM2_Create` returned it |
| 3 + p | 2 | q: size of the private area (the `TPM2B_PRIVATE` size field) |
| 5 + p | q | `TPM2B_PRIVATE` buffer: the integrity HMAC and the encrypted sensitive area, under the parent's seed |

The length prefixes are the TPM2B size fields themselves, so the blob is the
version byte followed by the two structures exactly as the TPM marshals them.
Nothing may follow the private area. A private area over 254 bytes
(`maxPrivateBytes`), the size for a `maxKeyBytes` (128-byte) DEK, is refused as
a sealed-authentication failure before any command reaches the TPM. For an
n-byte DEK under the SHA-256, AES-128 parent the blob is 177 + n bytes, 209 for
a 32-byte DEK, and the swtpm test pins it:

| Field | Bytes |
| --- | --- |
| version | 1 |
| `TPM2B_PUBLIC` size field | 2 |
| `TPMT_PUBLIC`: type 2, nameAlg 2, objectAttributes 4, `authPolicy` 2+0, scheme 2, `unique` 2+32 | 46 |
| `TPM2B_PRIVATE` size field | 2 |
| integrity HMAC, a `TPM2B_DIGEST` of the parent's nameAlg | 2+32 |
| outer wrap IV, a `TPM2B_IV` of the AES block | 2+16 |
| `TPM2B_SENSITIVE` size field | 2 |
| `TPMT_SENSITIVE`: sensitiveType 2, `authValue` 2+32, `seedValue` 2+32, `sensitive` 2+n | 72 + n |

The private area is the reference TPM's (and libtpms'): its outer wrap carries
the CFB IV in clear, and it pads an empty `authValue` with zeros to the
nameAlg's digest size before it encrypts the sensitive area, so the area's size
does not tell the authValue's.

### TPM Unprotect

1. Refuse an ended context with `ctx.Err()`, before device work.
2. Parse the blob without the device: refuse, with an error matching
   `enclave.ErrSealedAuthentication`, a version other than 1, a size field
   that runs past the end or leaves bytes after the private area, a private
   area over 254 bytes, a `TPMT_PUBLIC` that does not unmarshal, and a public area that differs from
   the provider's sealed-object template in anything but `unique` (type,
   nameAlg, attributes, an empty `authPolicy`, the `TPM_ALG_NULL` scheme, a
   32-byte `unique`). Refuse a `key` that is empty or longer than 128 bytes the
   same way: no blob `Protect` made unseals into it.
3. Create the parent and start a session salted to it, with response
   parameter encryption (`encrypt` session attribute).
4. `TPM2_Load` the public and private areas under the parent, then
   `TPM2_Unseal` the loaded object under the session. The unsealed data is
   received into a locked transient and stays there; `key` is not touched.
5. Flush the object, the session and the parent. Every handle the call holds
   is flushed on every path, after a failure or a cancellation too, unless the
   stream is out of step: the provider then reclaims instead
   ([TPM concurrency](#tpm-concurrency)). A flush that fails does not stop the
   others; the first failure is the one returned.
6. Decide the result, in this order: a context that has ended returns an
   error matching `ctx.Err()`; a failed flush or reclaim returns the
   provider's own error, even when a command failed too; a failed command returns its error,
   which matches `enclave.ErrSealedAuthentication` when the TPM refused the
   blob; an unsealed length other than `len(key)` returns an error matching
   `enclave.ErrSealedAuthentication`. On any of these, wipe the transient and
   return.
7. Copy the transient into `key`, wipe the transient, and return nil.

`key` is written only in step 7, the last step, after cleanup succeeded and
every check passed, so every refused call (authentication, a failed flush, a
cancellation at any point) leaves `key` untouched. The transient is wiped on
every path. The blob is read, never kept or modified.

A flush that fails after a successful unseal refuses the call, even when a
lost transport's reopen and reclaim then succeed: the call returns the flush's
failure joined with the reclaim's result. The seam gives an error one meaning,
no key material written (contract item 5), so the call cannot both report the
failure and deliver the key; and returning nil would hide a handle the
provider believes it left loaded. The refusal costs nothing: the blob is
unchanged and a later call can open it.

### TPM error mapping

Results are mapped by the command that returned them, so an authorization
failure on the provider's own parent is never mistaken for a bad blob. go-tpm
reports a format-one response code with its parameter, handle or session
number; the mapping compares the code with that number masked out, except
where the table names a parameter.

| Source | Result | Error |
| --- | --- | --- |
| blob parse | wrong version, bad size field, trailing bytes, public area not the template | matches `ErrSealedAuthentication` |
| `key` length | empty, over 128 bytes, or not the unsealed length | matches `ErrSealedAuthentication` |
| `TPM2_Load` | `TPM_RC_INTEGRITY` | matches `ErrSealedAuthentication` |
| `TPM2_Load` | any other format-one code on parameter 1 (`inPrivate`) or 2 (`inPublic`), such as `TPM_RC_SIZE` | matches `ErrSealedAuthentication` |
| `TPM2_Unseal` | `TPM_RC_BAD_AUTH`, `TPM_RC_AUTH_FAIL`, `TPM_RC_POLICY_FAIL` | matches `ErrSealedAuthentication` |
| any command | `TPM_RC_RETRY`, `TPM_RC_YIELDED`, `TPM_RC_TESTING` | retried with back-off; once the retries are spent, the provider's own error |
| any command | `TPM_RC_LOCKOUT` | the provider's own error |
| `TPM2_CreatePrimary`, `TPM2_StartAuthSession`, `TPM2_Create`, `TPM2_FlushContext` | any error code | the provider's own error |
| transport | open, read or write failure on the device or socket | the provider's own error |
| any command | every other response code | the provider's own error |

Every format-one code on `TPM2_Load`'s parameters 1 and 2 maps to
`ErrSealedAuthentication`, not `TPM_RC_INTEGRITY` alone: a tampered blob can
fail to load with another code on its own parameters (`TPM_RC_SIZE`, for
example), and contract item 1 requires that refusal to match
`ErrSealedAuthentication` too. The public area is also checked against the
template before device work.

The provider's own errors wrap the go-tpm error, so a caller can still read the
response code. A failed command is a `*CommandError` matching
`ErrCommandFailed`; a transport failure is a `*DeviceError` matching
`ErrDeviceUnavailable`. A transport failure during a command is wrapped in a
`*CommandError` and matches both sentinels, so test `ErrDeviceUnavailable`
first. A command whose locked buffer the kernel refuses is a `*CommandError`
matching both `ErrCommandFailed` and `ErrLockedMemory`; a call whose own
transient is refused matches `ErrLockedMemory` alone. A key `Protect` cannot seal is a `*KeySizeError`
matching `ErrKeySize`, and `Open` on another system is a `*PlatformError`
matching `ErrUnsupportedPlatform`. A cleared TPM reports
`ErrSealedAuthentication` for every earlier blob
([TPM threat model](architecture.md#tpm-threat-model)).

### TPM provider contract

How the TPM provider meets each item of the
[provider contract](#provider-contract):

| Item | How the TPM provider meets it |
| --- | --- |
| 1. Authenticated | The private area's integrity HMAC under the label-bound parent's seed; the template check, the blob framing and the length check refuse the rest, all as `ErrSealedAuthentication` ([TPM error mapping](#tpm-error-mapping)). |
| 2. Recover into the caller's buffer | Unseal lands in a locked transient, checked against `len(key)`, then copied into `key`. |
| 3. Retain nothing | The provider marshals `TPM2_Create` and `TPM2_Unseal` itself ([TPM key residue](architecture.md#tpm-key-residue)), so the key is in clear only in locked buffers it owns (`Protect`'s transient, the parameter and command buffers, the transport's response buffer), each wiped before the call returns, on every path, cancellation included. On Linux each buffer has its own anonymous pages, locked and excluded from core dumps and forked children (`MADV_DONTDUMP`, `MADV_DONTFORK`); an allocation whose lock or exclusion the kernel refuses fails with an error matching both `ErrLockedMemory` and the kernel's error, and the command that needs the buffer is not sent; a parent or session already made is flushed; the TPM keeps no object once the flush succeeds ([TPM transports](#tpm-transports) covers a flush it refuses). |
| 4. Blob is opaque | Non-empty by construction; the provider parses a copy-free view of the blob and never writes it or keeps it. |
| 5. Honor the context | Refused at entry before device work and while waiting for the mutex; a context ending mid-command interrupts the exchange on a simulator socket or a pollable device (on a device without deadlines, the command in flight completes first), and the call returns `ctx.Err()` after the flushes or the abandonment of its handles, and the wipes, with `key` unwritten: `Unprotect` writes `key` only as its last step, after cleanup succeeded ([TPM Unprotect](#tpm-unprotect), [TPM concurrency](#tpm-concurrency)). |
| 6. Infrastructure failures | Every result outside the authentication rows of [TPM error mapping](#tpm-error-mapping) is the provider's own error. |
| 7. Concurrent calls | Safe: the mutex serializes the command sequences, and each call owns its transients and handles. |
| 8. `Health` does not block | `Health` returns nil unconditionally: the key lives in the TPM. |

### TPM concurrency

A call holds the provider's mutex for its whole command sequence (create
parent, session, create or load and unseal, flushes), because the sequence's
transient handles are only meaningful together. The mutex is a one-slot
semaphore, so a waiting call also selects on `ctx.Done()` and returns
`ctx.Err()` without touching the device. `Close` marks the provider closing
before it waits for the mutex, so a call waiting when `Close` starts, or one
that takes the mutex after, returns `ErrClosed` without reaching the device,
and `Close` takes the mutex after at most the one call it interrupts.

Every exchange with the device takes the call's context. The command sequence
runs on the calling goroutine, and the provider checks the context before every
command it sends. When the context ends during an exchange, the provider sets a
deadline in the past on the stream: a simulator socket, or a device file the
runtime can poll, ends the read or write at once. The kernel cannot cancel a
TPM command once it is sent, so on a device file without deadlines the command
in flight runs to completion first; a `TPM2_CreatePrimary` may take a large
part of a second on a discrete TPM. This is the case the seam's "as far as the
underlying API allows" covers. When the context has ended:

1. no further command of the sequence is sent: only `TPM2_FlushContext` for
   each handle the call holds (object, session, parent), under a context of
   its own bounded at 5 seconds;
2. if the context ended during an exchange, the stream is out of step (the
   interrupted command's response may still arrive, and the command may still
   create a handle), so the provider reclaims instead of flushing, within the
   same 5-second bound ([TPM transports](#tpm-transports)). A failed read or
   write of the stream does the same, with the context live. The bound covers
   the commands and a socket's dial; closing the old stream and opening a
   device file take no deadline, and on a device file without deadlines a
   command in flight still runs to completion;
3. the provider wipes every transient that holds key material: `Protect`'s
   copy of `key`, `Unprotect`'s unsealed transient, and the parameter, command
   and response buffers it marshals `TPM2_Create` and `TPM2_Unseal` in;
4. only then does the call release the mutex and return an error matching
   `ctx.Err()`.

No goroutine outlives the call, and no copy of the key survives its return. A
context that ends during a flush does not stop the remaining flushes, and the
call still returns `ctx.Err()`. A cancelled `Unprotect` never writes `key`,
even when `TPM2_Unseal` completed or the context ended only during the
flushes: the context is checked after cleanup and before the copy (step 6 of
[TPM Unprotect](#tpm-unprotect)), and the unsealed transient is wiped, not
copied.

`Close` waits up to 2 seconds for the call in progress, then interrupts its
exchange the same way and waits for it to return: at once on a socket or a
pollable device, and on a device file without deadlines within the kernel's
TPM command timeout. A command `Close` interrupts while the call's context is
live fails with an error matching `ErrDeviceUnavailable`, usually a
`*CommandError` that wraps the `*DeviceError`. If the reclaim that follows
fails, the call returns the reclaim's error instead. The interrupted call's reclaim then takes at most 5
seconds more, and without a resource manager the reclaim `Close` finishes
before it closes the stream at most 5 seconds after that. A second `Close`
returns nil.

Calls on different providers over the same TPM are serialized by the TPM
itself; the resource manager keeps their handles apart.

#### TPM transports

The reclaim depends on the transport:

- **`/dev/tpmrm0`**, or any device whose name, with links resolved, starts with
  `tpmrm`: the kernel's resource manager flushes
  every handle a closed stream held. After an interrupt or a failed read or
  write the provider closes the stream and opens a fresh one, and lists no
  handles.
- **`/dev/tpm0` and a simulator socket** (`unix:` or `tcp:`): nothing flushes
  a closed stream's handles, and an interrupted command may still create one
  in the TPM. The provider must be the TPM's only user. Before its first
  command, a call lists the TPM's transient objects and loaded sessions with
  `TPM2_GetCapability` (`TPM_CAP_HANDLES`). After an interrupt or a failed
  read or write the provider reopens the stream, lists them again, and flushes
  each handle the first list lacks; it never flushes a handle that list holds.
  A listing takes at most 256 handles of each type. One out of ascending order,
  or that promises more and adds none, is refused with a `*CommandError`. The TPM runs one command
  at a time, so the second list follows the interrupted command. A reclaim the
  TPM refuses, or that runs past the 5-second bound, stays due: the next call
  finishes it before it sends a command, and fails if it cannot. With no next
  call, `Close` finishes it within 5 seconds before it closes the stream,
  which it closes whatever the reclaim returns, and returns the reclaim's
  failure.

On every transport, a `TPM2_FlushContext` the TPM answers with an error
(`TPM_RC_RETRY` after every retry, or any other response code) leaves its
handle loaded on a stream still in step. The call returns its error and the
provider keeps the handle: the next call flushes it before it sends a command,
and fails while the TPM still lists it; one the TPM no longer lists is gone.
Without a resource manager, `Close` flushes it within the same 5 seconds as
the reclaim, since closing the stream does not drop the handle, and returns a
failure; behind one, a reopen or `Close` drops it. The provider keeps only
handles it made.

The interrupted call returns an error matching `ctx.Err()` either way.

### TPM tests

- **Unit tests, pure functions, every platform:** the blob framing (round
  trip; each truncation; a wrong version; trailing bytes; a size field past
  the end; each template field changed), and the result-code mapping (each row
  of the [TPM error mapping](#tpm-error-mapping), including a format-one code
  on a handle or session number, which must not count as a parameter).
- **Mid-command cancellation, unit test, every platform:** `providertest`
  refuses only a context already ended at entry, so the provider's own test
  measures the rest. A fake of the provider's command seam
  (`fakeDevice`) blocks inside a chosen command until the test releases it; the test cancels the context while it blocks,
  then releases it. For `Protect` and `Unprotect`, and for each command of
  their sequences in turn, the test checks that the call does not return
  before every key-bearing transient is wiped (the fake observes the wipe
  through the provider's transient allocator), that no command but the
  `TPM2_FlushContext` of the held handles reaches the device after the
  blocked one, that the error matches `ctx.Err()`, and that a cancelled
  `Unprotect` leaves `key` holding the canary bytes the test filled it with.
  The blocked command includes each `TPM2_FlushContext` after a successful
  `TPM2_Unseal`: a cancel during a flush still sends the remaining flushes,
  returns `ctx.Err()` and leaves `key` unchanged. A fake flush that fails
  after a successful unseal, with the context live, returns the provider's
  own error and also leaves `key` unchanged.
- **Interrupted exchange, unit test, Linux:** over a socket that accepts
  commands and never answers, `Protect` and `Unprotect` return `ctx.Err()`
  within 2 seconds of the context's end, `Close` interrupts a call stuck with
  a live context, and the goroutine count returns to its value before the
  test.
- **Residue, unit test, Linux** (`residue_linux_test.go`): a fake TPM checks
  the session HMACs, decrypts `TPM2_Create`'s `inSensitive` and encrypts
  `TPM2_Unseal`'s response. The tests drive the provider's `create` and
  `unseal` device calls over an unsalted session, not `Protect` and
  `Unprotect`; after each call they sweep this process's
  anonymous and writable mappings under 1 GiB through `/proc/self/mem` for the
  key, which may remain only in the fake's own locked buffer. They run with no
  skip.
- **Conformance against a software TPM** (`conformance_swtpm_test.go`, the
  `swtpm` tag): `TestProviderConformance_OnSWTPM` runs
  `providertest.TestProvider` with `Modes` = `ModePerOperation`, its residue
  sweep included with no skip. The `Forge` hook seals a key with the same TPM
  under the standard storage template (no label), and `Unprotect` must refuse
  that blob with `ErrSealedAuthentication`: the suite thereby measures the
  label binding. `TestBlobLength_OnSWTPM` checks that a 32-byte key seals into
  a blob of the fixed length the provider expects.
  `TestReclaimAfterInterrupt_OnSWTPM` interrupts each handle-bearing command
  of `Protect` and `Unprotect`, right after it reaches the TPM, more times
  than swtpm has transient-object and session slots; the counts of transient
  objects and loaded sessions must end where they began, and the next
  `Protect` and `Unprotect` must succeed. `make integration-test-tpm` runs
  them ([Test strategy](#test-strategy)).
- **No hardware TPM in CI.** A hardware TPM is a manual check, documented in
  the [user guide](user.md#install-a-hardware-provider).

## Observability

No logs or metrics. `Openable`, `Sealer.Mode`, and the error shapes above are
the diagnostic surface.
