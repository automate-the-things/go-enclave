# Sealing and the provider seam — architecture

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-23
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Problem

A memory enclave holds plaintext for its whole life. Material used
intermittently — a credential opened once per request, a root key used a few
times an hour — is then readable by a live-memory adversary for the whole
process lifetime when it only needs to exist for the operation. Separately,
sealing must be rootable in a TPM, HSM or cloud KMS **without** this
bottom-layer package importing any hardware code.

## Shape chosen

A `Sealed` holds an **envelope** on the ordinary heap — both halves are
ciphertext — and decrypts it into a fresh memory enclave only for an `Open`:

- a per-value 32-byte **DEK**, generated into locked memory, seals the material
  with AES-256-GCM (`cipher.NewGCMWithRandomNonce`) and is destroyed before the
  seal returns;
- a **blob**: that DEK protected by the `Sealer`. The blob is the AEAD's
  additional authenticated data, so pairing one value's blob with another
  value's ciphertext fails the tag.

The `Sealer` decides what protects the DEK, by **mode**:

```mermaid
flowchart TB
  subgraph RK["ModeRootKey (default; zero value)"]
    RU["RootUnsealer.UnsealRoot — at most one successful call per Sealer"] --> ROOT["provider root<br/>locked enclave, replaced in place"]
    ROOT -->|"HKDF (SHA-256 default, or SHA-384 / SHA-512 by WithKEKDerivation), per-sealer salt"| WK["wrapping key<br/>locked enclave"]
    WK --> KEK["current KEK generation<br/>locked enclave"]
    WK --> RET["retired KEK generations<br/>wrapped blobs on the heap"]
    KEK --> DEK1["per-value DEK blob"]
  end
  subgraph PO["ModePerOperation"]
    KP["KeyProtector.Protect / Unprotect<br/>on every seal and open, DEK only"] --> DEK2["per-value DEK blob"]
  end
  DEK1 --> ENV["Sealed envelope<br/>ciphertext + blob (AAD)"]
  DEK2 --> ENV
  ENV -- "Open(ctx)" --> ME["new memory enclave<br/>plaintext decrypted in place"]
```

The provider seam is **two interfaces**, `KeyProtector` and `RootUnsealer`,
injected through typed options (`WithKeyProtector`, `WithRootUnsealer`) that
also select the mode, so a provider that cannot serve a mode does not compile.
A `KeyProtector` may also implement `HealthReporter`, found by type assertion,
to report whether a sweep took its in-process key material. The root package
ships one provider, `SoftwareProvider`, which implements all three; the TPM and
TrustZone providers are nested modules.

### What each mode buys against a live-memory reader

Two separate questions decide what an adversary who can read this process's
memory (live, or through swap or a core dump the hardening did not stop) can
recover between opens:

1. **Where the long-lived wrapping key lives** — the key that unwraps every
   value's DEK.
2. **Residual per-value keys on the heap.** Every AES-GCM operation expands its
   key into a heap-allocated key schedule that Go neither zeroes nor frees
   promptly ([aead.go](../../aead.go), `withAEAD`). Each seal and each open
   leaves its value's DEK schedule behind, and that schedule plus the value's
   heap ciphertext recovers the value until the allocator reuses the memory.
   This holds in **every** mode, hardware included — except in a build with
   `GOEXPERIMENT=runtimesecret` on linux/amd64 or linux/arm64 (not Android), where every
   AES operation runs under `runtime/secret.Do` and its schedule is erased at
   the next garbage collection (`KeyScheduleErasure`); the table below
   describes the default build.

| Configuration | Long-lived wrapping key | Residual heap key schedules |
|---|---|---|
| Default (`SoftwareProvider`, `ModeRootKey`) | Wrapping key (derived from the root) and current KEK in this process's locked memory: recovers every value. | DEK schedules (per seal/open), KEK schedules (per DEK wrap/unwrap), wrapping-key schedules (each KEK mint at first seal and at rotation, each retired-generation open), and the root's HMAC state once per sealer (the derivation). |
| Hardware `RootUnsealer`, `ModeRootKey` | Same as the default after the one unseal. Hardware adds only the **origin and gating** of the root (e.g. a TPM PCR policy at unseal time). | Same as the default. |
| Hardware `KeyProtector`, `ModePerOperation` | Held by the device, if the provider keeps it there; go-enclave never holds it. | DEK schedules of values sealed or opened since their memory was last reused: those values are recoverable; values never touched in that window are not. |
| `SoftwareProvider`, `ModePerOperation` | The provider's root in this process: recovers every value. For tests and shape parity only. | DEK schedules, the Protect key's schedule (derived from the root) on every `Protect`/`Unprotect`, and the root's HMAC state once (the derivation). |

So no configuration makes previously used values unrecoverable from this
process's memory. Per-operation hardware bounds the exposure to values used
recently; it does not reduce it to values open right now. What sealing does
guarantee in every mode is that this package decrypts **plaintext material**
only into locked pages, never onto the heap.

## Concurrency and lock ordering

No mutex of a `Sealer` or `Sealed` is held across a provider call.

```mermaid
flowchart LR
  IS["Sealer.initSlot<br/>one-slot channel; select on ctx.Done()<br/>serializes one initialization attempt:<br/>UnsealRoot, KEK mint, overlap cleanup,<br/>publication"] --> MU["Sealer.mu (RWMutex)<br/>read: wrap/unwrap DEKs<br/>write: publish hierarchy, rotate KEK<br/>never across a provider call"]
  MU --> EL["memoryState.mu (memory enclave)<br/>borrows of root / KEK / DEK"]
  EL --> RG["registryMu<br/>leaf: one map operation"]
  SE["Sealed.mu<br/>envelope lifecycle and snapshots<br/>(pin/unpin, Destroy, IsAlive, Openable)<br/>never held across a provider call"]
```

Arrows read "may be held while acquiring". The only lock spanning a provider
call is the init slot — and the read borrow of the private, per-call enclave the
provider writes into. A caller queued on the slot leaves when its own context
ends, so a provider stalled in `UnsealRoot` stalls only callers that need the
hierarchy it is producing, each for no longer than its own context allows.
`Sealed` pins its envelope (an in-flight counter) instead of holding its
lock across an open, so `Destroy` — which takes no context — never waits on a
provider.

### First seal in ModeRootKey

```mermaid
sequenceDiagram
  participant C as caller (ctx)
  participant S as Sealer
  participant P as RootUnsealer
  C->>S: Seal(ctx, data)
  S->>S: check ctx; record the value's sweep generation (for Openable)
  S->>S: new DEK (locked)
  S->>S: acquire initSlot (or ctx ends → ErrSealFailed + ctx.Err())
  S->>S: read sweep generation g; allocate root destination (locked)
  S->>P: UnsealRoot(ctx, dst)
  P-->>S: root written (or error → retried by a later seal)
  S->>S: same borrow: replace root with HKDF(root, fresh salt) under the sealer's KEK derivation (SHA-256 default) — the wrapping key
  S->>S: sweep since g? → destroy root, ErrSealerWiped (never asks again)
  S->>S: mint KEK gen 1 (failure keeps root for retry of the mint only)
  S->>S: mu.Lock: publish root + KEK; mu.Unlock
  S->>S: release initSlot; re-check ctx
  S->>S: wrap DEK under KEK (mu.RLock); seal data under DEK, blob as AAD
  S-->>C: Sealed (data wiped on every path but a read-only refusal)
```

## Backends and enclave sources

The sealer is not tied to locked process memory at either end. Three entry
points carry the [backend seam](../backends/architecture.md) into sealing:

- **`WithBackend(b)`** chooses where a `ModeRootKey` sealer keeps its long-lived
  keys. The wrapping key and every KEK are imported into `b`; a handle with an
  `AEAD` wraps inside the device, one with only `ByteAccess` wraps here. Data
  keys (DEKs) are generated and used in this process. When the KEK's handle has
  an `AEAD`, the DEK is handed to the device in clear to be wrapped, and comes
  back from it at an open. Without the option, the wrapping key and the KEKs
  live in locked memory. In `ModePerOperation` the sealer holds no such key, so the option only
  feeds the strict-mode check of `WithRequireKeyScheduleErasure`, which refuses
  a configuration where an AES key schedule would stay on the heap.
- **`SealFrom(ctx, src)`** seals material that already sits in an enclave
  (`NewSealedFrom` for the process sealer). It borrows `src`, leaves it
  unwiped and undestroyed, and so also seals a frozen memory enclave that `Seal`
  refuses: `Seal` wipes its input, and writing to a read-only page kills the
  process.
- **`OpenIn(ctx, b)`** opens into any backend that can hold the material
  instead of only a new memory enclave. Locked memory, an `Allocator` and the
  [linux-secretmem](../linux-secretmem/user.md) backend are decrypted into
  directly (the allocator or backend admits the destination against its
  budget), so plaintext opened into secretmem never touches direct-mapped
  pages. Any other `Importer` receives the plaintext from a locked scratch
  enclave that is destroyed once the import returns, so plaintext still never
  lands on the heap.

A provider over a device is described below: the [TPM provider](#tpm-provider),
which ships in a nested module of its own, and the
[secure-element provider](#secure-element-provider-outline), planned for
go-xkms.

## TPM provider

A `ModePerOperation` sealer hands every data key (DEK) to its provider's
`Protect` and stores the blob it gets back
([Sealed envelope](engineering.md#sealed-envelope)). `SoftwareProvider` keeps
its protect key in this process's locked memory, so a sealed value is no safer
at rest than the process that sealed it. A TPM holds a key the process can use
but never read; the TPM provider makes a sealed value openable only on the TPM
that sealed it. A TPM enters go-enclave only as a `KeyProtector`: go-enclave
protects key material at rest, and does not sign, decrypt or perform other key
operations with a device, which belong to a crypto library above it. The TPM
and TrustZone providers are planned to move to go-xkms
([removal](../SPEC.md#key-operation-api-removal)); until then they ship.

The provider meets the [provider contract](engineering.md#provider-contract)
unchanged. Its blob is a [generic provider blob](engineering.md#generic-providers),
opaque to go-enclave (contract item 4), so its
[layout](engineering.md#tpm-blob-layout) is the provider's own and contract v1
gains no byte. The mechanism, errors and tests are in
[engineering.md](engineering.md#tpm-provider-backendstpm); the exported names
in [api.md](api.md#tpm-provider-backendstpm).

### TPM module

The provider lives in its own Go module, `backends/tpm` (module path
`github.com/jeremyhahn/go-enclave/backends/tpm`), as
[`backends/armtrustzone`](../backends/architecture.md#arm-trustzone) does, so the
root module gains no dependency. It depends on the `tpm2` package of
`github.com/google/go-tpm`. It is a `KeyProtector` and a `HealthReporter`, and
serves `ModePerOperation` only; it is not a `RootUnsealer`.

### TPM device

The provider opens `/dev/tpmrm0`, the kernel's TPM resource manager, when it
is made, opens it again after an exchange that failed or that a context end
interrupted, and releases it in `Close`. The resource manager gives the
provider its own transient handle space and flushes whatever the provider left
loaded when the file closes. Another device path such as `/dev/tpm0`, or a
simulator's command socket, is accepted on Linux; there nothing flushes a
closed stream's handles, so the provider must be the TPM's only user
([TPM transports](engineering.md#tpm-transports)). One mutex per provider
serializes its command sequences on that file
([TPM concurrency](engineering.md#tpm-concurrency)).

### TPM parent

Every call creates the parent with `TPM2_CreatePrimary` under the owner
hierarchy and flushes it with `TPM2_FlushContext` before it returns
(`parentAndSession` and `cleanup` in
[protector.go](../../backends/tpm/protector.go)). The parent is an ECC P-256
storage key in the shape of the storage template of the
[TCG EK Credential Profile](../reference/TCG_EK_Credential_Profile_for_TPM_Family_2_0_Level_0_Version_2_7_Pub.pdf)
2.7, §5.3.4 Template L-2 (see [TCG TPM 2.0](../reference/README.md#tcg-tpm-20)),
built by `parentTemplate` and `storageTemplate` in
[blob.go](../../backends/tpm/blob.go):

| Field | Value |
| --- | --- |
| type, nameAlg | `TPM_ALG_ECC`, `TPM_ALG_SHA256` |
| objectAttributes | `fixedTPM`, `fixedParent`, `sensitiveDataOrigin`, `userWithAuth`, `noDA`, `restricted`, `decrypt` |
| authPolicy | empty |
| symmetric | `TPM_ALG_AES`, 128 bits, `TPM_ALG_CFB` |
| scheme, curveID, kdf | `TPM_ALG_NULL`, `TPM_ECC_NIST_P256`, `TPM_ALG_NULL` |
| unique.x | SHA-256 of the label `go-enclave v1 TPM KeyProtector` (32 bytes) |
| unique.y | 32 zero bytes |

It departs from Template L-2 in its authorization and in `unique.x`:

| Field | Template L-2 | `storageTemplate` |
| --- | --- | --- |
| `userWithAuth` | clear: use needs a policy session | set: the hierarchy's empty auth value authorizes use |
| `adminWithPolicy` | set | clear |
| `noDA` | clear | set: a failed authorization never counts toward dictionary-attack lockout |
| authPolicy | the profile's policy digest | empty |
| unique.x | the profile's value | the label (see [TPM associated data](#tpm-associated-data)) |

The provider authorizes the parent with its empty auth value and no policy
session, which Template L-2's policy-only authorization does not allow, so a
key derived from Template L-2 itself is not the parent.

- **Per call, deterministic.** A primary key is derived from the hierarchy's
  seed and its template, so the same template yields the same parent on every
  call, in every process and across reboots. The provider keeps no parent
  loaded between calls, so a resource-manager restart or a context swap cannot
  leave it a stale handle. No persistent handle is written: the provider
  changes no TPM state. The cost is one `TPM2_CreatePrimary` per call.
- **ECC, not RSA.** An ECC primary is derived without a prime search.
- **Owner authorization.** The provider takes no owner-auth option: it
  authorizes `TPM2_CreatePrimary` under the owner hierarchy with an empty
  password, as Linux distributions ship the hierarchy, so no credential enters
  its configuration. A TPM whose owner auth is set refuses the command with
  `TPM_RC_BAD_AUTH`, which the provider returns as its own error
  (`ErrCommandFailed`). An owner-auth option would be an addition to the API.

### TPM session

Every call starts an HMAC session salted to the parent (`TPM2_StartAuthSession`
with the parent as `tpmKey`, ECDH salt), with AES-128 CFB parameter encryption:
of the first command parameter for `TPM2_Create`, of the response for
`TPM2_Unseal`. The salted session is what keeps the key off the bus in clear.
An unsalted, unbound session over empty authorization values derives its
session key from the two nonces alone, which a bus observer sees, so its
parameter encryption hides nothing.

The sealed data object is created with `sensitiveDataOrigin` clear, as
[TPM 2.0 Part 3](../reference/TCG_TPM2_r1p59_Part3_Commands_pub.pdf)
(`TPM2_Create`) requires when the caller supplies the sealed data.

### TPM associated data

The label `go-enclave v1 TPM KeyProtector` is bound into the parent's `unique`
field, and through it into the parent's key and seed. The sealed object's
private area is encrypted and integrity-protected under keys derived from its
parent's seed, and a storage primary's seed is derived from the hierarchy seed
and the template, `unique` included. A blob sealed by another client of the
same TPM under the standard storage key (or any parent other than
go-enclave's) therefore fails `TPM2_Load` under the go-enclave parent with
`TPM_RC_INTEGRITY`: the TPM enforces the separation, not this process.

The label binds through the parent because nothing on the sealed object can
carry it. A sealed data object's `unique` is computed by the TPM from its
sensitive area and its name is a digest of its public area, so neither carries
a label the TPM checks at load. Its `authPolicy` is not evaluated: with
`userWithAuth` set the TPM never evaluates `authPolicy` for an unseal, so a
label there would be a field this process compares after parsing the blob,
which anyone writing a blob can set. It would also fill the field a later PCR
policy option needs.

### TPM key residue

The key is in clear only in locked buffers the provider owns, each wiped before
the call returns. go-tpm v0.9.8 marshals `TPM2_Create`'s `inSensitive` in
clear into heap buffers before it applies parameter encryption, and decrypts
`TPM2_Unseal`'s response in place in a heap buffer it does not hand back or
wipe; a heap sweep over a fake TPM found the key resident after both calls. The
provider therefore marshals those two commands itself, in locked buffers it
wipes, and uses only the session's exported `Encrypt`, `Decrypt`, `Authorize`
and `Validate`, which work in place on the provider's buffers and hash only
ciphertext. The other commands carry no key material and stay on go-tpm. The
TPM keeps no object after the flush.

### TPM threat model

- **Access to the TPM is the authority.** The label binding is domain
  separation, not authentication against a local user of the TPM: anyone who
  can open the TPM and use the owner hierarchy can derive the same parent and
  seal a blob the provider accepts, as access to the process is the authority
  for `SoftwareProvider`.
- **A passive bus observer** sees no key: the salted session encrypts it.
- **An active bus interposer is not covered.** An attacker who can rewrite TPM
  responses can hand the provider a parent public key of its own and read the
  salt. Binding the session to an endorsement-key-certified key would close
  that, at the cost of an EK certificate chain; the provider does not.
- **A cleared TPM.** `TPM2_Clear`, or anything else that changes the owner
  seed, changes the parent; every blob sealed before it then fails `TPM2_Load`
  with `TPM_RC_INTEGRITY` and reports `ErrSealedAuthentication`. The provider
  cannot tell a cleared TPM from a forged blob.

### TPM rejected alternatives

| Alternative | Why rejected |
|---|---|
| A persistent SRK handle (`TPM2_EvictControl` to `0x81000001`) | It writes TPM NV state, needs owner authorization, takes a scarce persistent slot, and collides with whatever provisioning already put a key at the well-known handle. The per-call primary is deterministic, so it loses nothing a persistent handle would keep; it costs one `TPM2_CreatePrimary` per call. |
| Sealing under a PCR policy by default | It ties every blob to one boot state: a firmware, bootloader or kernel update changes the PCRs and makes every sealed value unopenable unless a re-seal or a `TPM2_PolicyAuthorize` signing key was set up first. Which PCRs, and who holds that key, is a product decision the caller owns. A PCR policy may come later as an opt-in option; the default seals to the TPM alone. |
| The TPM provider in the root module | It would make go-tpm a dependency of every go-enclave consumer, including those that never touch a TPM. The nested-module pattern of `backends/armtrustzone` keeps the root clean. |
| The label in the sealed object's `authPolicy` | Not enforced by the TPM under `userWithAuth`; see [TPM associated data](#tpm-associated-data). |
| An RSA-2048 parent | Deriving an RSA primary searches for primes, which takes seconds on some TPMs, on every call. |
| A password session for `TPM2_Unseal` | The key would cross the bus in clear. |
| Wrapping with a TPM-resident AES key (`TPM2_EncryptDecrypt2`) | The command is optional and absent from some TPMs; sealed data objects are mandatory. |

## Secure-element provider (outline)

A PKCS#11 provider is planned for [go-xkms](https://github.com/jeremyhahn/go-xkms),
not go-enclave: keys on a secure element belong to go-xkms only
([SPEC scope](../SPEC.md#scope)). go-enclave ships no secure-element provider
and gains no module, dependency or code for it. Nothing is decided beyond the
shape; the questions go-xkms answers before it builds it are open there.

- **Key:** one AES-256 secret key in the token, `CKA_TOKEN`, `CKA_SENSITIVE`,
  `CKA_ENCRYPT` and `CKA_DECRYPT` true, `CKA_EXTRACTABLE` false, found by its
  `CKA_ID`. The provider uses the key; it never reads it.
- **Protect:** `C_EncryptInit` with `CKM_AES_GCM` (a 96-bit nonce, a 128-bit
  tag, the label `go-enclave v1 PKCS#11 KeyProtector` as AAD), then
  `C_Encrypt` of the key.
- **Unprotect:** `C_DecryptInit` and `C_Decrypt` into a locked transient,
  copied into `key` only when the tag verified and the length is `len(key)`.
  A tag failure (`CKR_ENCRYPTED_DATA_INVALID`), a `CKA_ID` the token does not
  hold, a wrong version byte and a malformed blob match
  `ErrSealedAuthentication`; every other `CKR_` code is the provider's own
  error.
- **Health:** nil unconditionally.

| Offset | Length | Field |
| --- | --- | --- |
| 0 | 1 | version = 1 |
| 1 | 1 | k: length of the key's `CKA_ID` |
| 2 | k | the key's `CKA_ID` |
| 2 + k | 12 | GCM nonce |
| 14 + k | n + 16 | ciphertext of the n-byte key, then the GCM tag |

## Data flow

Where each byte goes, in the default `ModeRootKey`:

```mermaid
flowchart LR
  SRC["caller slice, or an enclave (SealFrom)"] -->|"read under one borrow"| AEADS["AES-256-GCM seal under the DEK"]
  DEK["DEK, fresh, locked"] --> AEADS
  DEK -->|"wrapped under the current KEK"| BLOB["blob (heap)"]
  AEADS --> CT["ciphertext (heap)"]
  BLOB --> ENV["Sealed envelope"]
  CT --> ENV
  SRC -.->|"Seal: wiped unless refused as read-only"| GONE["zero"]
  ENV -->|"Open / OpenIn"| UNW["blob unwrapped: KEK, or wrapping key for a retired generation"]
  UNW --> DEK2["DEK, fresh, locked"]
  DEK2 --> DEC["AES-256-GCM open, blob as AAD"]
  CT --> DEC
  DEC -->|"decrypted in place"| DST["memory enclave, a budgeted allocation,<br/>or a scratch enclave imported into another backend"]
```

- **Seal.** The caller's slice (or the source enclave, read under its own
  borrow) is read once. The DEK is generated into locked memory, wrapped, and
  the material is sealed under it with the blob as additional authenticated
  data. The DEK is destroyed before the call returns; `Seal` also wipes the
  caller's slice on every path except the refusal of a read-only slice
  (`ErrSealSourceReadOnly`), which it leaves as it was; `SealFrom` does not
  touch its source.
- **Provider calls.** `ModeRootKey` calls the `RootUnsealer` once, at the first
  seal, then runs on the keys it derived: in locked memory, or in the backend
  `WithBackend` names (see the sequence above). `ModePerOperation`
  calls the `KeyProtector` for the DEK on every seal (`Protect`) and open
  (`Unprotect`); the material never reaches the provider, only the 32-byte DEK.
- **Open.** The destination is allocated first, with capacity exactly the
  plaintext length, then the DEK is recovered into locked memory and the
  ciphertext is decrypted in place. A length mismatch is refused before
  decrypting; a failed tag releases no plaintext.
- **What reaches the heap** is ciphertext, blobs and AES key schedules, never
  plaintext material
  ([engineering.md](engineering.md#key-schedule-heap-exposure)).

## Rejected alternatives

| Alternative | Why rejected |
|---|---|
| Send the material itself to the device | Bulk traffic across the device boundary, and the plaintext would come back into an ordinary heap buffer instead of being decrypted into locked pages. The device sees the 32-byte DEK only. |
| One provider interface | A mismatch between provider and mode would surface at the first seal, hours after boot. |
| `sync.Once` for the root unseal | One transient failure (memlock ceiling, device hiccup) would be permanent for the process. |
| A mutex for first-time initialization | A mutex wait cannot be abandoned when a caller's context ends. The init slot is a channel selected against `ctx.Done()`. |
| Holding `Sealer.mu` across `UnsealRoot` | A stalled provider stalled every `Seal`, `Open` and `Openable` on that sealer, with no way to give up. |
| `cipher.NewGCM` with caller-supplied nonces (and with it `GOEXPERIMENT=boringcrypto`) | FIPS 140-only mode refuses GCM with arbitrary IVs. `NewGCMWithRandomNonce` removes caller-managed nonces; random 96-bit nonces can still collide, so collision risk is bounded by per-key usage limits: at most 2^31 DEK wraps per KEK generation before rotation (`kekMessageLimit`, [hierarchy.go](../../hierarchy.go); `WithKEKRotationLimit` can only lower it), at most 2^31 KEK generations per sealer wrapping key (`maxKEKGenerations`; past it a seal fails with `ErrSealerExhausted`) — a key each sealer derives from the provider's root with HKDF (SHA-256 by default, SHA-384 or SHA-512 by `WithKEKDerivation`) under its own random salt, so sealers sharing a root, or restarts unsealing the same one, never share it — and 2^31 `Protect` calls per `SoftwareProvider` Protect key, itself HKDF-SHA256 of the root under its own info so it is never the root `UnsealRoot` exports (`softwareProtectLimit`, [provider_software.go](../../provider_software.go)), half of crypto/cipher's documented 2^32 bound. boringcrypto builds therefore cannot seal; Go's native FIPS 140-3 module is the supported route. |
| XSalsa20-Poly1305 / ChaCha20-Poly1305 (no key schedule) | Not FIPS-approved. ChaCha20-Poly1305 is a reserved identifier go-enclave refuses ([sealing parameters](engineering.md#sealing-parameters)). |
| A hand-written AES whose schedule lives in locked memory | Unvalidated, unreviewed cryptography; a worse class of defect than the bounded heap exposure it removes. |
| Shipping a `crypto.Decrypter` + signer composition | A generic adapter cannot know a device's guarantees. Each device gets its own provider, in its own module under `backends/` or outside go-enclave, held to the conformance suite. Confidentiality-only providers (bare RSA-OAEP) do not satisfy the seam. |
| Unmarshalling foreign sealed bytes | Would make an internal, process-scoped format accidentally permanent. There is no constructor that accepts sealed bytes. |
| Re-keying silently after a shutdown sweep | The next seal would succeed and old values would fail as `ErrSealedAuthentication`, presenting a lifecycle bug as an attack. The sealer fails closed with `ErrSealerWiped`. |
| Sweeping `Sealed` values in `WipeAll` | They hold no locked pages; in `ModePerOperation` they remain legitimately openable. `Openable` reports the state instead. |
| `WithProvider(any)` + `WithMode`, checked at construction | A mode/interface mismatch compiled and surfaced only at boot as an error. Typed options make it a compile error and leave one way to configure a sealer. |
| A `WithProviderHealth(func() error)` callback | Kept health separate from the provider that knows it. `HealthReporter` is narrowed by its contract instead: in-process sealing state only, never device liveness. |
| Charging `OpenIn`'s transient key pages to the budget | Two reservations per open let concurrent callers fragment the budget so every open fails under load. One reservation (the destination) gates the transients. |

## Component boundaries

| Concern | File |
|---|---|
| Seam interfaces, `RootKeyBytes`, provider context contract | [provider.go](../../provider.go) |
| `SoftwareProvider` | [provider_software.go](../../provider_software.go) |
| `Sealer`, modes, options, `NewSealer`, seal and open, `ModePerOperation` provider calls, lifecycle, `SetSealer` | [sealer.go](../../sealer.go) |
| `ModeRootKey` hierarchy: wrapping-key derivation, the one state check (`hierarchyStateLocked`), init slot, KEK rotation, dead-hierarchy cleanup | [hierarchy.go](../../hierarchy.go) |
| Blob framing and the one key wrap (`wrapKey` / `unwrapKey`), shared by the hierarchy and `SoftwareProvider` | [keywrap.go](../../keywrap.go) |
| AEAD primitives, the sealable-length bound, key generation, and the heap audit (`withAEAD`) | [aead.go](../../aead.go) |
| `Sealed`, envelope lifecycle | [sealed.go](../../sealed.go) |
| Error shaping (`contextFailure`, `providerFailure`) and key cleanup (`destroyOnFailure`) | [errors.go](../../errors.go) |
| Conformance suite for providers | [providertest](../../providertest/providertest.go) — see [provider-conformance](../provider-conformance/architecture.md) |

Three providers behind the `KeyProtector` seam ship in go-enclave: memory
(`SoftwareProvider`), TPM ([`backends/tpm`](../../backends/tpm), its own
module) and the TrustZone host side
([`backends/armtrustzone`](../../backends/armtrustzone), whose other half is
the OP-TEE trusted application). The TPM and TrustZone providers are nested
modules, so the root package gains no dependency from them; their removal to
go-xkms is planned. go-enclave ships no
secure-element provider: one is outlined for go-xkms
([outline](#secure-element-provider-outline)). HSM and KMS providers come from outside go-enclave and are
injected through `NewSealer(WithKeyProtector(p))`,
`NewSealer(WithRootUnsealer(p))`, or `SetSealer`; hardware key-protector
providers are out of go-enclave's [scope](../SPEC.md#scope), so the TPM and
TrustZone ones are to leave it.

Sealing is built on go-enclave's
[locked memory](../memory-enclave/architecture.md#component-boundaries), so a
provider never handles locked memory itself. The root package ships only
`SoftwareProvider` and takes every other provider through the seam.

## Trust boundaries

- **Provider boundary.** A provider must supply confidentiality **and**
  authenticity, must not retain the key it is handed or the plaintext it
  recovers, and must honor its context.
- **Process memory.** Plaintext material is decrypted only into locked pages;
  keys transit the Go heap inside AES key schedules — per-value DEKs in every
  mode, and in `ModeRootKey` the current KEK on every seal and open (see
  [engineering.md](engineering.md#key-schedule-heap-exposure)) — erased at
  the next GC only in a `runtime/secret` build. Swap and core-dump hardening
  covers the locked pages, not those schedules.
- **Sealing narrows a window; it does not close one.** No protection against a
  reader while an `Open` is in flight, or against anyone who can drive `Open`
  through the caller's own surface.

## Scope fence

No persistence or transport format; no `SealWith` (seals are unbudgeted); no
device liveness probe; no hardware code in the root package (the TPM and
TrustZone providers are nested modules); no boringcrypto support.
