# Backends — architecture

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> The backend seam. The declarations in [backend.go](../../backend.go) and [errors.go](../../errors.go) are canonical; exact signatures are in [engineering.md](engineering.md#interface-signatures) and the conformance suite is [backend-conformance](../backend-conformance/architecture.md). Conflicts with this document are defects.

## Problem

go-enclave holds bytes in protected memory, and hardware offers that in
several forms ([scope](../SPEC.md#scope)). A TEE such as OP-TEE on Arm
TrustZone, or Intel SGX, has memory the normal world cannot read. A secure
element or a TPM holds keys that never leave it: the seam fits one, but this
repository plans no such backend, because keys belong to go-xkms. A confidential
VM (AMD SEV-SNP, Intel TDX) protects every page of the guest alike: its
backends hold no material of their own and add the `Confiner` claim
([confidential-VM guest backends](#confidential-vm-guest-backends)), and its
attestation and sealing are go-xkms's. Locked, guarded, zeroized memory (the memory enclave) is the strategy
for a node that has none of them, and stands in as its enclave. The API must
not freeze around that one memory-backed implementation. It needs a seam that:

- lets another backend's enclave stand where a memory enclave stands (sealing
  into it, opening into it, sweeping it at shutdown);
- lets a caller reach a backend's own, richer interface;
- keeps the core module at one dependency (`golang.org/x/sys`), with every
  hardware backend in its own module;
- changes nothing at import: no backend registers itself.

## Shape chosen

A **small core plus optional capabilities**, discovered by type assertion, and
a **named registry** beside explicit injection.

```mermaid
classDiagram
  class Handle {
    <<interface>>
    Size() int
    IsAlive() bool
    Destroy() error
    Backend() Backend
  }
  class Backend {
    <<interface>>
    Name() string
  }
  class ByteAccess {
    <<capability>>
    WithBytes(fn) error
    EqualTo(other) (bool, error)
  }
  class Freezer {
    <<capability>>
    Freeze() error
  }
  class Deriver {
    <<capability>>
    Derive(ctx, info, n) (Handle, error)
  }
  class AEAD {
    <<capability>>
    NonceSize() int
    Overhead() int
    Seal(dst, nonce, plaintext, ad) ([]byte, error)
    Open(dst, nonce, ciphertext, ad) ([]byte, error)
  }
  class Attester {
    <<capability>>
    Attest(ctx, nonce) (Evidence, error)
  }
  class Importer {
    <<capability>>
    Import(ctx, material, opts...) (Handle, error)
  }
  class Sweeper {
    <<capability>>
    Sweep(ctx) (int, error)
  }
  class Confiner {
    <<capability>>
    ConfinesProcess() bool
  }
  class Prober {
    <<capability>>
    Rank() int
    Probe(ctx) error
  }
  Handle <|-- ByteAccess
  Handle <|-- Freezer
  Handle <|-- Deriver
  Handle <|-- AEAD
  Backend <|-- Importer
  Backend <|-- Sweeper
  Backend <|-- Confiner
  Backend <|-- Prober
  Handle --> Backend : made by
  lockedRegion ..|> ByteAccess
  lockedRegion ..|> Freezer
```

- **Handle** is the core every enclave provides: size, liveness, destroy, and
  the backend that made it.
- **Backend** is the core every backend provides: its name.
- **Capabilities** are separate interfaces. A handle's: `ByteAccess`,
  `Freezer`, `Deriver`, `AEAD`, and the standard library's `crypto.Signer` and
  `crypto.Decrypter`. A backend's: `Importer`, `Sweeper`, `Confiner`, `Prober`. Either's:
  `Attester`. A capability that embeds `Handle` or `Backend` yields a usable
  value from one assertion.
- **A missing capability** is a `*CapabilityError` from any operation of this
  package that needs it: never a panic, never a fallback to another backend.
- **The registry** maps a name to a backend. The locked-memory backend is in it
  from the start, as a value; anything else is added by an explicit
  `Register(b)`. Injection (`WithBackend(b)`) needs no registration; the
  registry exists so configuration can select a backend by name. A name is a
  configuration label, not an instance identity
  ([registry semantics](#registry-semantics)).
- **Detection.** `Detect(ctx)` probes every registered backend that
  implements `Prober` and returns the highest-ranked one usable on this host,
  or the locked-memory backend when none ranks above it
  ([backend detection](../backend-detection/architecture.md)).
- **Native interfaces** are reached by type assertion, or by `As(v, target)`
  when a backend or handle wraps another and exposes it through an
  `As(any) bool` method.

## Naming

Names follow Effective Go: the package name is part of every identifier, so
nothing repeats it, and types are named for their mechanism, never their
contents (no `Secret`, `SecureBytes`).

| Name | Rationale | Rejected |
|---|---|---|
| `Handle` | What the caller holds is a reference to material a backend holds: pages for locked memory, a key slot for a secure element. `enclave.Handle` names that and claims nothing about the contents. | `Enclave` (`enclave.Enclave` stutters; revive's `exported` rule reports it). `Region` (memory only). `Key` (names the contents; not all material is a key). `Slot` (device only). |
| `Backend` | What makes and holds handles; `enclave.Backend` reads as "an enclave backend". | `Provider` (the `KeyProtector`/`RootUnsealer` seam's word, a different role). `Device` (locked memory is not one). `Strategy` (a pattern, not a mechanism). |
| `ByteAccess`, `Freezer`, `Deriver`, `Attester`, `Importer`, `Sweeper`, `Confiner`, `Prober` | One verb each takes the `-er` form; byte access is a property, not a verb. | `Reader` (implies `io.Reader`'s stream). |
| `AEAD` | The construction's own name, as `cipher.AEAD` uses it; `enclave.AEAD` is a handle that is one. | `Sealer` (taken by the sealing type). `Cipher` (not every cipher authenticates). |
| `Purpose`, `Algorithm`, `ImportSpec`, `ImportOption`, `WithPurpose`, `WithAlgorithm`, `NewImportSpec` | What an import asks for; the options follow `SealerOption`'s `With…` form. | `KeyUsage` (material is not always a key). |
| `Register`, `Lookup` | Their `Backend` parameter or result says what they register; compare `sql.Register`. | `RegisterBackend`, `LookupBackend` (repeat the signature). |
| `BackendNames`, `DefaultBackend`, `LockedMemoryBackendName` | Nouns need the qualifier: `enclave.Names()` would not say whose. | |
| `Capability`, `CapabilityError`, `Evidence` | Named for what they carry. | |

`Sealed` carries no `Enclave` suffix because `enclave.SealedEnclave` would
repeat the package; the memory enclave's type is internal, and callers hold
its `ByteAccess`.

### What each backend class provides

| Capability | On | Locked memory | TEE memory (SGX)[^sgx] | Secure element, TPM[^tpm] |
|---|---|---|---|---|
| `ByteAccess` | handle | yes | yes | no: material never leaves the device |
| `Freezer` | handle | yes | where the platform can protect pages | no: read-only by nature |
| `AEAD`, `crypto.Signer`, `crypto.Decrypter` | handle | no | no (byte access suffices) | per key type |
| `Deriver` | handle | no | no | where the device has a KDF |
| `Attester` | handle or backend | no: the host's platform attests its environment ([SPEC boundaries](../SPEC.md#boundaries)) | backend: platform evidence | handle: key attestation |
| `Importer` | backend | yes (`Allocator`) | yes | where policy allows import, per purpose |
| `Sweeper` | backend | no: `WipeAll`'s first phase sweeps every locked-memory enclave, an `Allocator`'s included | yes | releases sessions and transient objects |
| `Confiner` | backend | no | yes, when this process runs inside the TEE | no: the process is outside the device |
| `Prober` | backend | yes: rank 0, always usable | yes: ranks itself, probes for the TEE | yes: ranks itself, probes for the device |

[^sgx]: no SGX backend ships. The column says what one would provide. The
    shipped backends that implement `Confiner` are `backends/amdsev` and
    `backends/inteltdx`.

[^tpm]: no secure-element or TPM backend ships, and none is planned here. The
    column says what one would provide. The TPM support in this repository is a
    `KeyProtector` provider, the nested module `backends/tpm`
    ([TPM provider](../sealing/architecture.md#tpm-provider)).

No backend in this repository provides `AEAD`, `crypto.Signer`,
`crypto.Decrypter`, `Deriver` or `Attester`: they are declared for a backend
outside it.

Four backends ship beside the locked-memory default:

- The [secretmem backend](../linux-secretmem/architecture.md)
  (`NewSecretMemory`, in this module) is locked memory in `memfd_secret(2)`
  pages. It provides what the locked-memory column does, except that its
  `Prober` ranks 1 and probes for `memfd_secret`.
- The [arm-trustzone backend](#arm-trustzone) (the nested module
  `backends/armtrustzone`) reaches a trusted application in OP-TEE. Its
  `Prober` ranks 2. Its handles are `ByteAccess` memory enclaves filled with
  random bytes from the secure world by its native `Random`. Its `*Backend`
  is no `Importer`, so `OpenIn`, and `NewSealer` for a `ModeRootKey` sealer
  given it by `WithBackend`, refuse it with a `*CapabilityError`. With a vault group, its `*VaultBackend` is an
  `Importer` too. Its key sealing is a separate `KeyProtector`.
- The [amd-sev-snp backend](#amd-sev-snp) (the nested module
  `backends/amdsev`, named `"sev-snp"`) and the
  [intel-tdx backend](#intel-tdx) (the nested module `backends/inteltdx`,
  named `"tdx"`) are `Importer`s that claim `Confiner`. Their handles are the
  root's locked-memory enclaves. Neither is a `Prober`.

### Opaque operations

Opaque signing and decryption handles implement the standard library's
shapes, so they plug into what already takes them: `tls.Certificate{PrivateKey: h}`,
`x509.CreateCertificate`. Every method of those two that can fail returns an
error, so a destroyed handle answers `ErrEnclaveDestroyed`; `Public()`, which
cannot, keeps returning the public key after `Destroy`, since a public key is
not secret. `AEAD` and `Deriver` are this package's own: no standard shape
exists for derivation, and `cipher.AEAD`'s `Seal` has no error result, so a
destroyed or failing device key could only panic, fail silently or stay
usable. `AEAD` keeps `cipher.AEAD`'s arguments and adds the error;
`NonceSize` and `Overhead` are constants of the algorithm and stay valid
after `Destroy`. The seam's opaque shapes take no `context.Context`; a backend
bounds those device calls with its own configured timeout. A hardware module that needs
context-taking signing or decryption, or key agreement such as ECDH, exposes
it as its native interface, reached through `As`.

### Attestation

`Attester` is one interface with two placements: a backend attests the
platform (a TDX quote, an SEV-SNP report), a handle attests one key (TPM2
certification, a secure element's key attestation). `Evidence` is a `Format`
name the backend documents plus the raw `Data`. The nonce is 1 to 64 bytes,
the report-data size of TDX and SEV-SNP; a backend that cannot bind every byte
refuses rather than truncating. Verification belongs to the format's verifier,
outside this module, which never parses evidence. `Attester` does not embed
`Backend`, so a value outside any backend can implement it too.

**Planned:** `Attester` and `Evidence` are to be removed, and attestation moves
to go-xkms ([removal](../SPEC.md#key-operation-api-removal)).

### A missing capability

A type assertion answers "does it have it" with `ok`. An operation of this
package that needs a capability (sealing from a handle, opening into a
backend) returns `&CapabilityError{Backend: h.Backend().Name(), Capability: …}`,
matching `ErrCapabilityUnsupported`. A capability of the backend or of the
source handle is refused before anything is touched; a capability of the
handle `Import` returns is refused once that handle exists, as below. It never
substitutes another backend: a sealed value opened into a secure element that
cannot import fails; it does not quietly open into locked memory.

A handle's capabilities are known only once the handle exists, so each
operation checks them where it obtains the handle: after `Import`, `Derive`
or a module's own constructor returns, before the handle is used. A
`Backend` declares nothing about the handles it will make, so a backend
passed to a constructor can be refused eagerly only for a backend capability
it lacks, such as `Importer`, never for a handle capability.

### Importing with a purpose

A raw byte slice cannot tell arbitrary 32-byte material from an AES-256 key,
and a secure element needs an object class, an algorithm and a usage policy
to accept either. `Import` therefore takes an `ImportOption` set, which the
backend resolves with `NewImportSpec` (`ErrInvalidImport` for a nil option, a
missing or unknown purpose, or an algorithm the purpose does not take). The
purpose fixes the contract of the handle `Import` returns:

| Purpose | Algorithm | Who imports it | The handle |
|---|---|---|---|
| `PurposeMaterial` (`"material"`) | none | `OpenIn`, for arbitrary opened material | `ByteAccess`; the view holds exactly the material; `Size` is its length. |
| `PurposeWrappingKey` (`"wrapping-key"`) | required, e.g. `AlgorithmAES256GCM` | `NewSealer(…, WithBackend(b))`, for the wrapping key and each KEK | `AEAD` for that algorithm (wraps in the device), or `ByteAccess` (wraps in this process), or both; `Size` is the key length; a device that enforces usage limits it to wrapping. |
| `PurposeDataKey` (`"data-key"`) | required | a caller holding a DEK in a backend | As `PurposeWrappingKey`, with usage limited to encrypting data. |

- **Refusals.** A backend that cannot hold a purpose and algorithm refuses
  with `*CapabilityError{Capability: CapabilityImport}`, and material whose
  length the algorithm does not take is `ErrInvalidImport`, both before any
  device work. `material` is wiped on every path except the refusal of a
  read-only source (`ErrSourceReadOnly`), which is left as it was.
- **Persistence.** Every import is transient: it lives until `Destroy` or the
  backend's `Sweep`, and is never persisted on the device. Persistent
  provisioning is a module's own API.
- **Room to grow.** Usage and persistence attributes join `ImportSpec` as new
  fields with new `With…` options, each defaulting to what the purpose implies
  and to transient, so an existing call keeps its meaning.
- **A handle that misses its purpose's contract** is refused where it is
  obtained: the operation destroys it and returns a `*CapabilityError` naming
  the capability the purpose needed (`CapabilityBytes` for material,
  `CapabilityAEAD` for a key with neither).

## Registry semantics

| Question | Answer |
|---|---|
| Concurrency | One `sync.RWMutex`. `Register` takes it for writing, `Lookup` and `BackendNames` for reading. `Name()` is called before the lock, so backend code never runs under it. |
| Duplicate name | `*BackendExistsError{Name}`, matching `ErrBackendExists`. The name is never rebound. Registering the same backend twice is also a duplicate: telling "the same backend" apart would need `==` on arbitrary dynamic types, which panics for uncomparable ones. |
| Unknown name | `*BackendNotRegisteredError{Name}`, matching `ErrBackendNotRegistered`. |
| Invalid backend | `ErrInvalidBackend` for a nil or typed-nil backend or an invalid name, as `ErrInvalidProvider` treats a nil provider: a lost configuration step, never a request for the default. |
| Default | `"locked-memory"` (`LockedMemoryBackendName`), in the map from the start as a static value, not through `init`. It cannot be registered again. |
| Name | A configuration and registry label, not an instance identity. Two instances may share a name (two devices of one module; an `Allocator` and the default), and at most one is registered. A handle's identity is the value `h.Backend()` returns; `Lookup(h.Backend().Name())` returns it only when the registered instance made `h`. |
| Unregister | None, so a configuration binding is stable: once `main` registers a backend, every `Lookup` of that name, from any subsystem and at any time, resolves to the same instance, and a component that read `backend: tdx` at startup cannot later be handed a different backend under it. A backend's lifetime is its owner's: closing it is the module's own API, which says what becomes of its handles (arm-trustzone's `Close` wipes vault items and leaves `Random` handles usable); the registry keeps only the reference. Tests use injection, or a unique name. |
| Cost | A map read under a read lock. Selection happens at configuration time, never on a borrow. |

Registration is optional. A backend passed by `WithBackend(b)` is used
without being registered; the registry is for selecting by name, as a
configuration file does (`backend: tdx`). An injected backend's name may
equal a registered one's; nothing compares them.

## How the existing types map onto the seam

| Type | Role in the seam |
|---|---|
| `ByteAccess` from `NewMemory` | The locked-memory backend's handle, a memory enclave whose internal type is `Handle`, `ByteAccess` and `Freezer` (`Freezer` reached with `As`). Its `Backend()` returns the admitting `Allocator`, else `DefaultBackend()`. |
| `Allocator` | The locked-memory backend's budget, and the locked-memory backend type itself (below). |
| `Sealer`, `Sealed` | Open into a chosen backend; seal from any handle with byte access. |
| `KeyProtector`, `RootUnsealer`, `HealthReporter` | A separate seam a hardware module may also implement. |
| `WipeAll` | Sweeps locked memory, then a snapshot of the registered `Sweeper`s other than the default ([below](#wipeall-and-the-shutdown-sweep)). |
| `HardenProcess` | The locked-memory backend's process hardening ([below](#hardenprocess)). |

The default backend's type stays unexported: callers name it by
`DefaultBackend()` or `LockedMemoryBackendName`, and the exported
locked-memory backend type is `Allocator`.

### `Allocator`: a locked-memory budget

The budget is **specific to locked memory**. Its unit is page-rounded locked
bytes (`LockedSize`), its ceiling is `RLIMIT_MEMLOCK`, and `ForceLimit` and
`TransferTo` are defined against that ceiling. Other backends' scarce resources
have other units: SGX EPC pages, a secure element's key slots, a TPM's
transient-object slots. A generic budget would either fake one unit for all
or need a per-backend cost function, and its `NewAllocatorWithinRLimit` would
mean nothing outside locked memory. A backend with a scarce resource budgets
it in its own module, in its own unit.

`Allocator` is the locked-memory backend: it implements `Backend`
(name `"locked-memory"`) and `Importer`, and the value the constructors return
is a `Prober` too. So a budgeted locked memory is
injected like any other backend, `WithBackend(a)`. A memory enclave's
`Backend()` then returns the admitting `Allocator`, or `DefaultBackend()` for an
unbudgeted enclave. An `Allocator` is not registered: the registered
`"locked-memory"` stays the unbudgeted default, so `Lookup("locked-memory")`
for a budgeted enclave returns the default, not its `Allocator`; the name is
a label ([registry semantics](#registry-semantics)). The budget's own design is
in [locked-memory-budget](../locked-memory-budget/architecture.md).

### `Sealer` and `Sealed`

- **Open into a backend.** `(*Sealed).Open(ctx)` returns a locked-memory
  enclave, the common case, statically typed. Beside it,
  `OpenIn(ctx, b Backend) (Handle, error)` opens into any backend. For locked
  memory (`DefaultBackend()` or an `Allocator`) it decrypts in place, as
  `Open` does. For the [linux-secretmem](../linux-secretmem/architecture.md)
  backend, whose handles are locked regions over its own pages, it decrypts
  straight into a region that backend admits. For any other backend that
  implements `Importer` it decrypts
  into a locked scratch enclave, left writable (never frozen) because the
  importer wipes it, and imports from inside a borrow of it:

  ```go
  imp := b.(enclave.Importer) // checked above
  var h enclave.Handle
  err := scratch.WithBytes(func(p []byte) error {
  	var err error
  	h, err = imp.Import(ctx, p, enclave.WithPurpose(enclave.PurposeMaterial))
  	return err // Import wiped p on every path
  })
  scratch.Destroy() // its pages are already zero
  ```

  The plaintext still never reaches the heap. A backend without `Importer` is
  a `*CapabilityError{Capability: CapabilityImport}` before anything is
  decrypted; a returned handle without `ByteAccess` is destroyed and refused
  with `CapabilityBytes`. If that handle's `Destroy` fails, the sealer keeps
  the handle for its own `Destroy` to retry.
- **The sealer's own keys.** `NewSealer(…, WithBackend(b))` chooses where a
  `ModeRootKey` sealer holds its wrapping key and KEKs (default: locked
  memory), importing each with `PurposeWrappingKey` and
  `AlgorithmAES256GCM`. A key handle that implements `AEAD` wraps inside the
  device; one with only `ByteAccess` wraps in-process. For such a sealer
  `NewSealer` refuses a `b` without `Importer` eagerly (`DefaultBackend()` is
  accepted and keeps the keys in locked memory), but it cannot refuse one whose handles will
  lack both: no handle exists at construction, and a `Backend` declares
  nothing about future handles. That check runs where each key is imported,
  when the sealer first unseals its root or creates a KEK, which destroys the
  handle and fails with `*CapabilityError{Capability: CapabilityAEAD}`. In
  `ModePerOperation` the provider holds every key: `b` need not be an
  `Importer`, and only its `Confiner` claim is read.
- **Seal from an enclave.** `Sealer.SealFrom(ctx, src Handle)` and
  `NewSealedFrom(ctx, src Handle)`, named to pair with `Seal` and `NewSealed`.
  `src` needs `ByteAccess` (else `CapabilityBytes`), is read under its own
  borrow, and is left intact: not destroyed and, unlike `Seal`'s `data`, not
  wiped, since it may be frozen. Material that never leaves its device cannot
  be sealed here; exporting it wrapped is the device's own feature, reached
  through its native interface.
- **A frozen source.** `Seal` and `NewSealed` wipe `data` on every path except the refusal
  of a read-only slice. A
  `data` that is a view into a frozen enclave (passed from inside `WithBytes`)
  makes that wipe fault, and a fault on a protected page kills the process.
  `Seal` first probes `data`: it writes one byte of each page `data` spans, and
  its last byte, back unchanged with `debug.SetPanicOnFault` set, so a read-only page panics recoverably instead,
  and refuses it with `ErrSealSourceReadOnly`, wiping nothing, before any key
  is touched. Any read-only memory is caught, not only an enclave's. The
  remedy it names is `SealFrom`.

### `KeyProtector`, `RootUnsealer` and `HealthReporter`

The provider seam and the backend seam answer different questions. A provider
protects the keys sealing uses (wrap a DEK, unseal a root); a backend holds
material and hands out handles. Neither embeds the other, so neither is
duplicated: a hardware module that does both, such as a TPM that seals a root
under a PCR policy and also holds signing keys, implements both, on one value
or on two values from one constructor. A sealer takes them independently:
`WithKeyProtector(p)` or `WithRootUnsealer(r)` for its provider,
`WithBackend(b)` for its keys. `HealthReporter` stays a provider capability:
it reports whether a sweep took in-process key material the provider depends
on, which is a sealing question.

### `WipeAll` and the shutdown sweep

One sweep runs at a time in a process. A `WipeAll` that finds another running
waits for it as long as `ctx` allows (a nil `ctx` does not wait), and if it is
never admitted it sweeps nothing and returns `ErrSweepInProgress` with the
number of memory enclaves in the ledger. An admitted `WipeAll(ctx)` runs in two
phases:

1. **Locked memory**: every memory enclave in the ledger, an `Allocator`'s
   included. The built-in backend does not implement `Sweeper`, so it is never
   swept twice and `WipeAll` never recurses.
2. **Registered sweepers.** Under the registry's read lock, `WipeAll`
   snapshots every registered backend other than the default that implements
   `Sweeper`, sorted by name, and releases the lock before calling any of
   them, so backend code never runs under it and a `Sweep` may call `Lookup`.
   A backend registered after the snapshot is not swept by this call; the
   next `WipeAll` includes it. Each `Sweep(ctx)` runs in turn, under the same
   `ctx`; a failing one does not stop the rest.

`ctx` means for each `Sweep` what it means for `WipeAll`: it bounds only
waiting, everything not held is released even under a done or nil `ctx`, a
nil `ctx` never waits and never panics, and a `ctx` ending mid-sweep is not an
error. `WipeAll` passes `ctx` through unchanged, `nil` included, so every
`Sweeper` handles a nil `ctx` itself ([backend.go](../../backend.go)). The
count it returns is the number of memory enclaves still in the ledger plus
every backend's held count; a negative held count adds nothing.

Backend failures extend the existing `*SweepError` with `Backends
[]BackendSweepFailure` (one entry per backend whose `Sweep` failed, in name
order) and `Unwrap() []error`; there is no second error type, so one
`errors.As(err, &se)` covers the whole sweep. `Is` keeps matching
`ErrEnclaveCorrupted` and `ErrReleasedWithoutWipe` from the counts; `Unwrap`
makes each backend's own typed error reachable with `errors.Is` and
`errors.As`. An admitted `WipeAll` returns a `*SweepError` when it found a
corrupt enclave, one released without a wipe, or a failed backend, and
nil otherwise, even with a non-zero count. `Error()` adds one line per failed backend, its name quoted. The
sweep's own design is in [shutdown-sweep](../shutdown-sweep/architecture.md).

`Sweep` releases what lives for the process: TEE memory, device sessions,
transient objects. It never deletes persistent device material, such as a key
provisioned in a secure element before the process started; that is the
module's explicit API. A backend that was injected but never registered is its
owner's to sweep, by calling its `Sweep` directly.

### `HardenProcess`

Hardening is a package function specific to locked memory, not a backend
capability; its design is in
[memory-enclave/architecture.md](../memory-enclave/architecture.md). A backend
that needs device setup does it in its own constructor, which `main` calls
explicitly.

## Key-schedule exposure

Every in-process AES operation leaves its key schedule on the heap
([sealing](../sealing/architecture.md#what-each-mode-buys-against-a-live-memory-reader)).
Three things close that exposure, and a backend can supply two of them:

| How | Mechanism | Reported by |
|---|---|---|
| **Erase** | `runtime/secret` erases the schedule at the next collection. | `KeyScheduleErasure()`, a property of the build. |
| **Confine** | The process runs inside a TEE whose boundary includes its heap (TDX, SEV-SNP, SGX under a library OS): a schedule left there is unreadable from outside. | The sealer's backend implements `Confiner` and `ConfinesProcess()` reports true (`CapabilityConfine`). |
| **Offload** | The AEAD runs in the device: the key handle implements `AEAD` and its key never enters the process. | The handle's type (`CapabilityAEAD`). |

`KeyScheduleErasure()` reports the build. `WithRequireKeyScheduleErasure()` is
the opt-in strict mode, with `ErrKeyScheduleExposed` and the typed error
`KeyScheduleExposedError`, whose `Name` is the key class: `"wrapping-key"` or
`"dek"`. With the option, `NewSealer` refuses a configuration in which any key
class's schedule would be exposed. A class is
covered when the build erases, the sealer's backend confines, or, for the
wrapping key and the KEKs, their handles offload. DEKs are generated per value
in the process, so only erasure or confinement covers them.

A `ModeRootKey` sealer with no importing backend (no `WithBackend`, or
`DefaultBackend()`) is refused naming `"wrapping-key"`; every other
configuration is refused naming `"dek"`. An `Allocator` and the
linux-secretmem backend are importing backends, so a sealer over one is refused
naming `"dek"` although its wrapping key is used in this process too: no handle
exists yet to ask.

**Offload alone never satisfies the option.** Offloading the wrapping key and
KEKs still leaves every DEK's schedule in-process, so a sealer without
erasure or confinement is refused (naming `"dek"`) whatever its keys'
handles do. Strict mode therefore needs a build with erasure or a confining
backend; offload narrows the exposure but never closes it. That is also why
the check needs no handle: erasure is a property of the build and
confinement a backend capability, both known at construction, and offload
cannot change the outcome. It runs once, in `NewSealer`; nothing on the seal
and open path changes.

## Lifetime and ownership

- **Ownership.** Whoever constructed a handle owns it and destroys it. A
  backend is owned by whoever constructed it; registering it lends the
  registry a reference, not ownership.
- **Shared state.** Every handle's dynamic type is a pointer to shared state,
  so every copy of a `Handle` is the same enclave and one `Destroy` reaches
  all. The memory enclave's internal type carries a `noCopy` field, so
  `go vet`'s copylocks check reports a dereferenced copy; a backend module's
  handle struct can do the same. `backendtest` checks the pointer kind.
- **Destroy** is idempotent, safe for concurrent use, waits out in-flight
  borrows and device operations, and returns only typed errors. A nil error
  means the material is gone. After it: `IsAlive` is false, `Size` is 0,
  every capability method that returns an error returns `ErrEnclaveDestroyed`
  (one sentinel for every backend), the methods without one keep reporting
  their non-secret constants (`AEAD`'s `NonceSize` and `Overhead`, the public
  key from `Public()`), and `Backend()` is unchanged.
- **Nil receivers** are outside the `Handle` contract: a handle is bound to
  the backend instance that made it, which a nil pointer cannot recover.
  A type that supports one documents it; the memory enclave's type is
  internal, so callers never hold a nil one. A backend documents which errors
  leave material held and whether `Destroy` again resumes, as `NewMemory`
  does for a memory enclave; held material stays in the backend's `Sweep`.
- **What Destroy deletes.** What the handle owns. A handle over persistent
  device material it did not create (a loaded, provisioned key) releases its
  reference, not the key.
- **Freeze and read-only.** `Freezer` is a capability. A handle whose material
  is final when it is returned (moved, copied, imported, opened) is frozen
  where the backend can freeze, as locked memory is; opaque handles are
  read-only by nature and do not implement `Freezer`.
- **Borrows.** A `WithBytes` view is valid only inside `fn`, on every backend.
- **No panics.** No function or method of the seam panics on the inputs its
  contract covers: live and destroyed handles, a nil or typed-nil backend, an
  invalid name, a nil or typed-nil `As` value, a bad `As` target, invalid import
  options and a missing capability all return typed errors or `false`. A nil
  receiver is outside the `Handle` contract; the memory enclave's internal
  `*lockedRegion` accepts one, a guarantee inside the package only. A panic raised by a backend's own `As` method is the backend's
  defect and is not recovered. Out-of-tree backends are held to it by
  [backend conformance](../backend-conformance/architecture.md).

## Trust boundaries

A backend is trusted code that `main` linked in. go-enclave hands it material
and cannot check what it does with it, so registering a backend, or passing
one to a sealer, is the trust decision. Importing a package registers nothing.

| At the seam | What the code does | Test |
|---|---|---|
| A name is taken over | `Register` refuses a taken name (`*BackendExistsError`), an invalid one (`ErrInvalidBackend`) and a nil or typed-nil backend. It never rebinds, and there is no unregister | `TestBackends_RegisterRefusesADuplicate`, `TestBackends_RegisterRefusesAnInvalidName`, `TestBackends_RegisterRefusesANilBackend` |
| A backend calls back into the registry | Backend code never runs under the registry lock | `TestWipeAll_SnapshotsSweepersOutsideTheRegistryLock` (sweepers) |
| A backend lacks a capability | `OpenIn` returns a `*CapabilityError` and never opens into another backend. A missing `Importer` is refused before anything is decrypted; a returned handle without `ByteAccess` is destroyed and refused. A capability that is optional is passed over instead: `Detect` does not select a backend without `Prober`, and `WipeAll` does not sweep one without `Sweeper` | `TestSealed_OpenInRefusals` |
| Plaintext crosses into an importing backend | `OpenIn` decrypts into a locked scratch enclave, imports it inside a borrow and destroys the scratch. A nil handle is refused; one without `ByteAccess`, or one whose sealer was destroyed during the import, is destroyed and refused. linux-secretmem needs no import: `OpenIn` decrypts straight into its pages | `TestSealedOpenTargets_OpenImportedNilHandle`, `TestSealedOpenTargets_OpenImportedNoByteAccess`, `TestSealedOpenTargets_OpenImportedSealerDestroyedMeanwhile` |
| A backend claims to confine the process | `WithRequireKeyScheduleErasure` accepts `Confiner`, which is the backend's own claim and is not checked ([key-schedule exposure](#key-schedule-exposure)) | `TestSealer_StrictModeRefusesAnExposedKeySchedule` |
| A sweep fails | `WipeAll` calls each registered `Sweeper` in name order, and one that returns an error does not stop the rest | `TestShutdownSweep_WipeAllSweepsEveryRegisteredBackendAndReportsTheFailures` |

**Not covered.**

- An injected backend's name is not compared with the registered ones: a name
  is a label, not proof of identity ([registry semantics](#registry-semantics)).
- A panic in backend code is not recovered, and a backend that is injected but
  not registered is its owner's to sweep
  ([WipeAll](#wipeall-and-the-shutdown-sweep)).
- `backendtest` checks the contract, not isolation
  ([conformance](../backend-conformance/architecture.md#trust-boundaries)).

What detection trusts a backend's rank and probe for is in
[backend detection](../backend-detection/architecture.md#trust-boundaries), and
what secretmem adds is in
[linux-secretmem](../linux-secretmem/architecture.md#trust-boundaries).

## Data flow

Three paths cross the seam. Nothing is persisted by the seam, and nothing
crosses a process or host boundary except through a backend's own device
interface.

**Selection, at configuration time.** `main` constructs a backend and calls
`Register`; configuration later names it and `Lookup` resolves the name to the
registered instance. The registry is a map under a read-write lock and never
runs backend code under it.

```mermaid
flowchart LR
  M["main"] -->|"Register(b)"| R[("registry: name → Backend")]
  C["configuration: backend: tdx"] -->|"Lookup(name)"| R
  R -->|"Backend"| S["WithBackend(b) / OpenIn(ctx, b)"]
```

**Sealing and opening, per request.** A sealed value moves between a handle and
ciphertext without the plaintext reaching the heap.

```mermaid
flowchart TD
  H["source Handle with ByteAccess"] -->|"SealFrom: read under a borrow"| SL["Sealer"]
  SL -->|"wrap with key handles from WithBackend(b)<br/>(AEAD in the device, or ByteAccess in-process)"| SV["Sealed (ciphertext at rest)"]
  SV -->|"OpenIn(ctx, b)"| D{"b is locked memory?"}
  D -- yes --> LM["decrypt in place into a memory enclave"]
  D -- no --> R{"b is linux-secretmem?"}
  R -- yes --> SM["decrypt in place into its memfd_secret pages"]
  R -- no --> SC["decrypt into a locked scratch enclave"]
  SC -->|"Importer.Import inside a borrow,<br/>wipes the scratch"| BH["Handle of b"]
```

A missing capability of `b` is a `*CapabilityError` before anything is
decrypted. A handle from `Import` without `ByteAccess` is destroyed, and the
open returns a `*CapabilityError` naming `CapabilityBytes`.

**Shutdown.** `WipeAll` sweeps locked memory, then calls each registered
non-default `Sweeper` outside the registry lock and folds their failures into
one `*SweepError`.

```mermaid
sequenceDiagram
  participant P as program
  participant W as WipeAll
  participant L as locked-memory ledger
  participant G as registry
  participant S as registered Sweeper
  P->>W: WipeAll(ctx)
  W->>L: wipe every memory enclave
  W->>G: snapshot non-default Sweepers (read lock)
  G-->>W: sorted by name, lock released
  loop each backend
    W->>S: Sweep(ctx)
    S-->>W: held count, error
  end
  W-->>P: total held, *SweepError if anything failed
```

## arm-trustzone

The backend that reaches OP-TEE through this seam, the nested module
[`backends/armtrustzone`](../../backends/armtrustzone), whose code is
canonical. Its API is in [user](user.md#arm-trustzone) and
[engineering](engineering.md#arm-trustzone); its integration harness is
[backend-conformance](../backend-conformance/engineering.md#the-arm-trustzone-harness).

### The secure world

The locked-memory and secretmem backends keep material in the memory of the
process that uses it. On Arm, TrustZone splits the processor into a normal
world, which runs Linux and the program, and a secure world, which runs a
Trusted Execution Environment (TEE) such as OP-TEE. Code and keys in the
secure world are out of reach of the normal-world kernel and of every process.

The backend connects go-enclave to two Trusted Applications (TAs) in OP-TEE,
both built by trusted-firmware outside this repository. It provides three
things:

- **Random bytes from the secure world.** `Random(ctx, n)` fills a memory
  enclave handle with bytes the TA's random number generator produced.
- **Key sealing in the secure world.** `KeyProtector()` returns an
  `enclave.KeyProtector` whose sealing key lives in the TA, so a sealer's
  data-encryption keys are wrapped by a key the normal world never holds.
- **Material held in the secure world.** With `WithVaultGroup(gid)`, the
  `*VaultBackend`'s `Import` stores material in the RAM of trusted-firmware's
  vault TA ([vault storage](#arm-trustzone-vault-storage)).

Neither of the first two keeps the caller's bytes in the secure world. A
handle from `Random` is normal-world memory from `enclave.NewMemorySized`,
readable by the normal-world process and kernel like any memory enclave. The
`KeyProtector` is to move to go-xkms
([removal](../SPEC.md#key-operation-api-removal)).

### arm-trustzone shape

| Piece | What it is |
|---|---|
| `Connect(endpoint, opts...) (*Backend, error)` | Opens the TEE device, checks it is a GlobalPlatform TEE, opens a session with the TA by UUID and checks its interface with GET_INFO. With `WithVaultGroup`, it also opens the vault session. |
| `WithVaultGroup(gid) Option` | The gid of the dedicated group the vault session logs in with. Without it no vault session opens. |
| `*Backend` | An `enclave.Backend`, `enclave.Prober` and `enclave.Sweeper` named `arm-trustzone`, rank 2. Its native API is `Random`, `KeyProtector`, `Vault`, `Sweep` and `Close`. |
| `*VaultBackend` | The `*Backend` with its vault session open, from `Backend.Vault`, `Connector.Connect` or `enclave.As`. It adds `Import`, so it is an `enclave.Importer`. |
| `Connector` | A value to register by name before connecting. Its `Options` are passed to `Connect`. Its `Connect` returns the `*VaultBackend` when the vault session is open and the `*Backend` otherwise, as an `enclave.Backend`. It is no `Prober`. |
| handles from `Random` | Memory enclaves (`ByteAccess`) whose `Backend()` is the `*Backend` that filled them. They stay writable: they do not implement `Freezer`. |
| handles from `Import` | `ByteAccess` handles that hold only the vault item's handle and size. Their `Backend()` is the `*Backend`, not the `*VaultBackend` that imported them; `enclave.As` on it reaches the `*VaultBackend`. |
| `*KeyProtector` | An `enclave.KeyProtector` and `enclave.HealthReporter` for `ModePerOperation`, over the TA's SEAL and UNSEAL commands. |

The backend implements `Prober`, so [`Detect`](../backend-detection/architecture.md)
can select it. Rank 2 places it above secretmem (1) and locked memory (0):
its random bytes come from the secure world, beyond the reach of this
process's memory. `*Backend` is a `Sweeper`, but not an `Importer`,
`Attester` or `Confiner`, so `OpenIn`, and `NewSealer` for a `ModeRootKey`
sealer given it by `WithBackend`, refuse it with a `*CapabilityError` ([a missing capability](#a-missing-capability)).
The `*VaultBackend` is an `Importer`.

### arm-trustzone data flow

1. `Connect(endpoint)` opens the device (`/dev/tee0`), checks
   `TEE_IOC_VERSION` reports a GlobalPlatform TEE, opens a public-login session
   with the TA by its UUID, and runs GET_INFO. A missing or refusing device is
   a `*DeviceError`, a missing TA or a refused session a `*SessionError`, and
   an interface other than version 1 with flags 0 an `*InterfaceError`;
   everything opened so far is closed.
2. `Probe(ctx)` runs GET_INFO again. `Detect` calls it.
3. `Random(ctx, n)` refuses `n < 1` before the TA is called, allocates a
   memory enclave of `n` bytes and fills it through GET_RANDOM in chunks of
   at most 4096 bytes. On any failure the enclave is destroyed and no handle
   is returned. A `ctx` that ends before the last chunk's call is made returns
   no handle, and so does one that ends during that call when the trusted
   application answers `TEE_ERROR_CANCEL` or the ioctl fails. A cancel that
   arrives during the last chunk can come too late: if the trusted application
   finishes that chunk anyway, the handle is returned.
4. Calls are serialized on each session: the TA's and the vault's have a lock
   each, so a vault call does not wait for `Random`. A caller waiting for a
   session leaves with its context's error as soon as the context ends. A
   `ctx` that ends during a call issues `TEE_IOC_CANCEL`, but the call returns
   only when the ioctl does. It returns the context's error when the trusted
   application answers `TEE_ERROR_CANCEL` or the ioctl fails; a command that
   finished anyway keeps its result. `Connect` and a vault handle's
   `WithBytes`, `EqualTo` and `Destroy` take no context, so a caller cannot
   cancel them. `Destroy` waits out a read in flight on its item, then gives
   its WIPE the 30 seconds of step 8; `Connect` and the reads have no limit.
5. With `WithVaultGroup(gid)`, `Connect` first reads `/etc/group` and
   `/etc/passwd` and refuses with `*VaultGroupError` (`ErrVaultGroupRefused`)
   when any account other than the effective uid's is in the group, by the
   member list of every group record with the gid or by primary gid. The
   account is the first `/etc/passwd` record with the effective uid: a second
   name for the same uid counts as another account. A group with no members is
   accepted. A missing group or an unreadable database is a refusal too. It then opens the TA's session (step 1) and a second one, on
   the vault TA's UUID with `GROUP` login as that gid, and checks the vault's
   GET_INFO pair. The check does not ask whether the process itself is in the
   group: the Linux TEE core does, and its refusal is a `*DeviceError`. Without
   the option no vault session opens and `Backend.Vault` returns
   `ErrVaultGroupUnset`; with it, `Backend.Vault` and `Connector.Connect`
   return the `*VaultBackend` that imports. `*Backend` itself never has an
   `Import`.
6. `Import(ctx, material, opts...)` checks the options, the context and the
   length before any call, STOREs the item and wipes `material` on every
   return. Read-only `material` is the exception: it is refused with the root
   package's `ErrSourceReadOnly` and left as it was. Each `WithBytes` FETCHes
   the item into a locked buffer that is destroyed when the callback returns;
   `Destroy` WIPEs it, and succeeds when the vault no longer holds it. An
   invalid option, or an AES-256-GCM key that is not 32 bytes, is the root
   package's `ErrInvalidImport`, an empty import its `ErrEmptyEnclave`, a size above 4096 bytes `ErrVaultItemSize` and a full
   store `ErrVaultFull`. A read of an item the vault does not hold is
   `ErrVaultItemUnknown`.
7. `Sweep(ctx)` releases every live handle, vault items and `Random`
   handles. It waits for no lock: a handle a call in flight holds, or an item
   whose wipe finds the vault session busy or fails, counts as held. It runs
   one WIPE for each item and `ctx` does not shorten them; each is cancelled
   after 30 seconds and returns when the trusted application answers.
8. `Close` wipes the live vault items, waiting out a read in flight on each,
   ends the sessions and closes the device. Each wipe has 30 seconds to get the
   vault session and finish; then it is cancelled. `Close` as a whole has no
   time limit: it waits for the trusted application to answer the cancel, and
   for any call in flight. An item whose wipe fails may stay in the vault, and
   `Close` returns the failure. `Random` handles stay usable. A second
   `Close` changes nothing; it and later calls that reach a trusted
   application return `ErrBackendClosed`.

### arm-trustzone trust boundary

The bytes cross a buffer shared between the secure world and the normal
world: the `MEMREF` parameter. Whatever the TA holds in the secure world
before it writes that buffer is the TA's to wipe. On the go-enclave side:

- **Registered memory.** Where the driver claims `TEE_GEN_CAP_REG_MEM` and
  accepts the handle's own locked, guarded pages through
  `TEE_IOC_SHM_REGISTER`, the TA writes into them. There is no copy, and
  the handle's own zeroization on `Destroy` wipes the bytes. A registered
  buffer is pinned (`runtime.Pinner`) until its registration is closed.
- **Driver shared memory.** Otherwise, when the driver does not claim the
  capability or refuses to register the pages (secretmem pages, for one,
  cannot be pinned), the backend allocates driver shared memory
  (`TEE_IOC_SHM_ALLOC`, `mmap`), copies each chunk into the handle, and
  zeroes the shared buffer after each copy and before `munmap`, on every path,
  an error or a cancelled `ctx` included.

A vault item (STORE and FETCH) and the key UNSEAL writes take the same two
routes. The key SEAL reads always crosses driver shared memory, which is
zeroed before `munmap`.

`Random` keeps nothing in the secure world. The bytes leave it as soon as
they are produced, and the handle in the normal world is their only holder.

**The vault boundary is the service account.** The vault TA keys its items
to the client identity the Linux TEE core computes for the session, and the
vault session logs in with `GROUP` on a dedicated group whose only member is
the service account of the process that holds the backend. Every process in
that group, which is every process of that service account, can list and
fetch the group's items: the vault does not tell one process from another
inside the account. The group check refuses a group that holds any other
account when `Connect` runs; it does not see an account added later, and it
does not keep another process of the same account out. It reads the local
files `/etc/group` and `/etc/passwd` only: a member that an NSS source such as
LDAP or sssd adds is not seen, so the vault group and the service account
belong in the local files.
Application-bound login (`APPLICATION` and its variants), which binds the
items to one executable, is the intended end state once the Linux TEE core
computes a client identity for it; today the core refuses those logins with
`EINVAL`.

A blob the `KeyProtector` seals opens only on the device and TA that sealed
it. The `KeyProtector` meets the
[provider contract](../sealing/engineering.md#provider-contract); how it does
is in [engineering](engineering.md#the-arm-trustzone-keyprotector). The pinned
fixture's TA has no SEAL or UNSEAL, so its conformance has run only against the
fake TEE.

### arm-trustzone vault storage

Material held in secure-world RAM by trusted-firmware's vault TA, reached
over OP-TEE, ships: the client's vault commands and the backend's vault
handle (`WithVaultGroup`, `Vault`, `VaultBackend.Import`, `Sweep`, `Close`)
build to the interface trusted-firmware publishes at `v0.5.2-alpha` in
`tfw_vault_ta.h` ([copy](../reference/tfw_vault_ta.h)), as written. It has
run only against the fake TEE, where `backendtest` passes over vault handles.
Two things remain, both planned:

- **A fixture image that carries the vault TA.** The pinned fixture's
  trusted-firmware release, `v0.4.2-alpha`, has no vault TA, so conformance
  over vault handles and the `Vault` benchmark bodies on OP-TEE wait on the
  `v0.5.2-alpha` fixture image ([decision 5](#arm-trustzone-decisions)).
  The `Vault` bodies already run on the fake TEE.
- **The i.MX 95 figures.** The benchmark has run only on the fake TEE and the
  emulated fixture; no figure from an i.MX 95 is recorded
  ([benchmark](engineering.md#arm-trustzone-benchmark)).

The published interface settles:

| Item | Published value |
|---|---|
| UUID | A TA of its own, `5d6a0cd6-896f-4bf2-853c-320dfd1fd741`, beside the TA that serves `Random` and SEAL |
| Logins | A session opens only with `GROUP`, `APPLICATION`, `USER_APPLICATION` or `GROUP_APPLICATION` (`tfw_vault_ta.h` lines 17 to 19 and 56 to 59); `PUBLIC` and `USER` answer `TEE_ERROR_ACCESS_DENIED`. The Linux TEE user API defines all six as the login classes a client passes in `clnt_login` ([`linux-uapi-tee.h`](../reference/linux-uapi-tee.h) lines 187 to 192 and 248) and withholds from user space only the range `0x80000000` to `0xBFFFFFFF` (lines 194 to 196): the header does not refuse the application logins. The Linux TEE core refuses the three application logins with `EINVAL` ([trust boundary](#arm-trustzone-trust-boundary)). So the vault's trust boundary is that identity (`tfw_vault_ta.h` lines 20 and 21): every client OP-TEE reports with the same login and UUID opens the vault as the same identity and reaches the same items |
| Commands | `GET_INFO`, `STORE`, `FETCH`, `WIPE`, `LIST`; `MAINT_STATS` and `MAINT_WIPE_ALL` for the one maintenance identity fixed at the TA's build. go-enclave calls the first four |
| Parameters | `STORE` takes the bytes and answers a handle; `FETCH` takes the handle and fills a buffer the client allocates (a short one answers `TEE_ERROR_SHORT_BUFFER` with the size); `WIPE` takes the handle. The TA names an item: a handle is 16 random bytes from the TA, never a counter, and the caller gives none |
| Limits | An item is 1 to 4096 bytes (outside: `TEE_ERROR_BAD_PARAMETERS`); how many fit is the TA's heap, set at its build, not a count; a store that does not fit answers `TEE_ERROR_OUT_OF_MEMORY` and keeps nothing |
| Version and flags | `GET_INFO` answers interface version 1 and flags 0, the same pair as the other TA: the UUID, not the pair, tells the two apart |
| Error codes | `TEE_ERROR_ITEM_NOT_FOUND` for a handle never handed out, wiped or another client's; `TEE_ERROR_OUT_OF_MEMORY` for a full store; `TEE_ERROR_SHORT_BUFFER`; `TEE_ERROR_BAD_PARAMETERS`; `TEE_ERROR_ACCESS_DENIED`; `TEE_ERROR_GENERIC` when the TA's random source fails |
| Binding | An item is bound to the login and UUID of the client that stored it; `FETCH`, `WIPE` and `LIST` act on the caller's own items only |
| Lifetime | An item lives until `WIPE`, `MAINT_WIPE_ALL`, a reboot or the end of the TA instance. The TA is one instance kept alive across sessions, so an item outlives the session that stored it and a client crash; any session of the same client identity may use its handle |

### arm-trustzone decisions

1. **The interface comes from trusted-firmware.** trusted-firmware publishes
   the vault TA interface at `v0.5.2-alpha`. Every part of the vault in
   go-enclave (the client commands, the backend handle, conformance and
   benchmarks) builds to that header as written.
2. **RAM only.** Items are held in secure-world RAM and never in flash: no
   RPMB and no REE file system. An item does not outlive the secure world
   that holds it.
3. **Use is a read.** Using an item reads it out: `ByteAccess.WithBytes`
   copies the item into a locked normal-world buffer for the callback, and
   wipes the buffer when the callback returns. No operation on the item runs
   in the secure world on the caller's behalf.
4. **The vault is its own TA, and its session logs in with `GROUP` on a
   dedicated group.** The vault answers on its own UUID and announces the
   same GET_INFO pair as the other TA, so only the UUID tells the two apart.
   The vault has no random command: `Random` stays on the other TA, and its
   bytes are held in locked normal-world pages. The backend holds two
   sessions: one on the other TA, for `Random` and the `KeyProtector`, which
   keeps `PUBLIC` login, and one on the vault, for items. Neither needs a
   trusted-firmware change.
   The vault session opens with `GROUP` login on a dedicated group whose
   only member is the service account of the process that holds the
   backend. The reason: the vault refuses `PUBLIC` and `USER` with
   `TEE_ERROR_ACCESS_DENIED`, and the Linux TEE core computes a client
   identity only for `PUBLIC`, `USER` and `GROUP`, refusing the three
   application logins with `EINVAL` before the driver opens a session.
   `GROUP` is the one login both accept, and a group with one member keeps
   every other account out of the items. The gid is configuration the
   caller passes (`WithVaultGroup`), never the effective gid by default, so
   no process reaches a vault by accident of its group: without it no vault
   session opens and every vault operation returns `ErrVaultGroupUnset`.
   At start the backend refuses, fail closed, with `*VaultGroupError`
   (`ErrVaultGroupRefused`) naming the group and the extra member, when any
   account other than the effective uid's is in the group by the member list
   or by primary gid; a missing group or an unreadable database is a refusal
   too ([trust boundary](#arm-trustzone-trust-boundary)). `APPLICATION`
   logins are the intended end state.
5. **The fixture image is built from the trusted-firmware release.**
   trusted-firmware publishes no prebuilt image at `v0.5.2-alpha`: this
   repository's `ghcr-optee-fixture` workflow, dispatched by hand, publishes
   an image of the release's stack from a `docker save` archive, checked
   against its `CONFIG_DIGEST`, and go-enclave pins it by digest
   ([the fixture image](#the-fixture-runs-in-its-own-image)). The fixture
   stays on `v0.4.2-alpha` until that image exists: `TRUSTED_FIRMWARE_TAG`,
   `TRUSTED_FIRMWARE_COMMIT` and `OPTEE_FIXTURE_IMAGE` in
   [`scripts/tool-pins.sh`](../../scripts/tool-pins.sh) then move to
   `v0.5.2-alpha` together, in the commit that carries the new image's
   digest, and the workflow's `TAG` and `CONFIG_DIGEST` move with them.
6. **The i.MX 95 hardware is an FRDM-IMX95 development board.** The hardware
   figures are measured on it, with the vault TA and OP-TEE that
   trusted-firmware builds for the i.MX 95. Nothing permanent is written to
   the board: no fuse, SRK hash, AHAB closure or enclave lifecycle change,
   so the board stays a development board any later build can use.

### A nested module

The backend is the nested module `backends/armtrustzone`, with its own
`go.mod`, released under prefixed tags (`backends/armtrustzone/vX.Y.Z`). It
requires the root module, never the reverse, with no `replace` or `go.work`.

- **Why not the root module.** The root module holds no hardware-specific
  code and keeps `golang.org/x/sys` as its only dependency.
- **Why not a separate repository.** The backend, the seam it implements and
  the `backendtest` harness change together in one pull request and one CI
  run. A separate repository would need a second CI and a cross-repository
  version bump for every seam change.
- **Cost.** A release that changes the backend cuts a second, prefixed tag. A
  root API change must be tagged before the nested module can require it. The
  build gates cover each module listed in `BACKEND_MODULES`.

### Pure Go over the TEE ioctls

The client speaks the Linux TEE subsystem's ioctl interface
(`include/uapi/linux/tee.h`) through `golang.org/x/sys/unix`, with the
GlobalPlatform TEE Client API's semantics (`TEEC_InitializeContext`,
`TEEC_OpenSession`, `TEEC_InvokeCommand`, the `TEEC_Operation` parameter
types, `TEEC_UUID`). It does not use cgo over OP-TEE's `libteec`.

- **Why.** The test binary stays static and runs in the guest as built. The
  build needs no cross C toolchain or arm64 sysroot. The module adds no
  dependency beyond `golang.org/x/sys`. Registered shared memory (the
  [trust boundary](#arm-trustzone-trust-boundary)) is reachable directly.
- **Cost.** The module carries its own client of the ioctl ABI. Its struct
  layouts and ioctl numbers are checked against the pinned kernel header, and
  a kernel bump re-checks them. `libteec`'s behavior (session login, parameter
  encoding, the RFC 9562 byte order of `TEEC_UUID`) is reimplemented rather
  than inherited.

### The fixture runs in its own image

The `optee` CI job runs in a prebuilt OP-TEE QEMU fixture image, not in
go-enclave's toolchain image. The `ghcr-optee-fixture` workflow publishes that
image, built from the trusted-firmware release, and go-enclave pins it by
digest. The fixture's host packages belong to the fixture; copying them into
the toolchain image would grow every other job's image and drift from the
pin. A local run with `OPTEE_FIXTURE_IMAGE` set empty builds the stack on the
host instead, which fetches and builds several GB on its first run.

### What arm-trustzone does not do

- A `RootUnsealer`: the `KeyProtector` serves `ModePerOperation` only.
- `Attester` or `Confiner`.
- Run on any platform but Linux: elsewhere `Connect` returns a
  `*PlatformError` before any device I/O (with `WithVaultGroup`, the group
  check runs first and can return `*VaultGroupError`).
- Run conformance on a hardware board in CI. CI runs OP-TEE on QEMU `virt`.
- Hold `Random`'s bytes in the secure world: the vault has no random
  command, so they stay in locked normal-world pages.
- Bind vault items to one executable or one process: under `GROUP` login
  every process of the service account reaches them, until the Linux TEE
  core accepts the application logins ([trust boundary](#arm-trustzone-trust-boundary)).
- Find items an earlier process left: the backend does not call `LIST`, so an
  item whose process ended without `Destroy`, `Sweep` or `Close` stays until
  `MAINT_WIPE_ALL`, a reboot or the end of the TA instance.
- Reach vault items from `enclave.WipeAll` through a registered `Connector`,
  which is no `Sweeper`: `WipeAll` sweeps a registered `*Backend` or
  `*VaultBackend`, and otherwise `Sweep` or `Close` wipes them.

### arm-trustzone references

- GlobalPlatform, *TEE Client API Specification* v1.0 (GPD_SPE_007):
  <https://globalplatform.org/specs-library/tee-client-api-specification/>.
  Its licence forbids a copy; it is referenced by title and URL only.
- RFC 9562, *Universally Unique IDentifiers (UUIDs)*: the TA's UUID (version
  4) and its byte layout in `TEEC_UUID`
  ([copy](../reference/rfc9562.txt)).
- Linux, `include/uapi/linux/tee.h`: the TEE subsystem's ioctl interface, at
  the kernel the fixture pins ([copy](../reference/linux-uapi-tee.h)).
- trusted-firmware, `tfw_ta.h` and `tfw_vault_ta.h`: the two TAs' interfaces
  ([copy](../reference/tfw_ta.h), [copy](../reference/tfw_vault_ta.h)); their
  values are in [engineering](engineering.md#the-arm-trustzone-ta-interfaces).

## Confidential-VM guest backends

A process in a virtual machine shares its memory with the hypervisor, the host
kernel and the host's devices. A confidential VM closes those paths in
hardware. The memory enclave and linux-secretmem already keep material locked,
guarded and out of core dumps; inside a confidential VM the same pages are also
out of the host's reach.

The seam has a capability for exactly this: `Confiner` (`ConfinesProcess`),
which reports that the process runs inside the backend's boundary. Of the
tree's backends, only the guest backends below claim it, and each claims it
only where it is true.

### amd-sev-snp

The backend for a process inside an AMD SEV-SNP (Secure Encrypted
Virtualization with Secure Nested Paging) guest, SPEC row
[confiner-sev-snp](../SPEC.md#features). The module `backends/amdsev` is
canonical: where it and this section disagree, this section is fixed to match
it. An SNP guest encrypts every private page with a key the host never holds,
and the Reverse Map Table refuses host writes, remaps and replays. Its hardware
suite, `backends/amdsev/integration`, has two CI jobs, each off while no host
is registered for it. `amd-sev` runs the refusals and the host scan for SEV and
SEV-ES guests. `amd-sev-snp` runs `backendtest` and the host scan for an SNP
guest; until it has a host, `backendtest` inside an SNP guest is unproven
([running the suite](engineering.md#running-the-amd-sev-snp-suite)).

**Scope.**

- **In:** detecting, from userspace, that the process runs in an SEV-SNP
  guest whose policy forbids debugging; the backend seam and `Confiner`;
  handles that are the root module's locked-memory enclaves; `backendtest`
  inside an SNP guest; proof that the host cannot find the material.
- **Out:** attestation of the guest (SNP attestation reports, certificate
  chains, verification) and hardware key protectors (the SNP derived key).
  Both belong to go-xkms ([SPEC scope](../SPEC.md#scope)). The backend
  requests a report only during detection, to read its own guest's policy;
  it verifies no signature, returns no report and derives no key.
- **Out:** Intel TDX, Arm CCA and Intel SGX, which are the rows `confiner-tdx`,
  `confiner-cca` and `confiner-sgx`.

**Shape.**

- **A nested module, `backends/amdsev`** (package `amdsev`), with its own
  `go.mod`. It requires a released root module and `golang.org/x/sys`, never
  the reverse, as `backends/armtrustzone` does
  ([out-of-tree backend](#an-out-of-tree-backend)).
- **`New(a enclave.Allocator) (enclave.Backend, error)`** returns the backend
  only inside an SNP guest whose policy forbids debugging. Its handles draw
  on `a`; a nil `a` is `enclave.ErrAllocatorNotConstructed`. Nothing happens
  at import, and nothing is registered: `main` calls `enclave.Register` with
  the value `New` returned.
- **The name `sev-snp`** (`amdsev.Name`): the name the backend registers
  under and the `Backend` field of the `*enclave.CapabilityError` its `Import`
  returns. Its `*GuestError` has no `Backend` field.
- **Capabilities, exactly:** `CapabilityConfine` and `CapabilityImport`.
  `ConfinesProcess()` returns true: `New` succeeded only inside an SNP guest
  the host cannot debug, whose private memory holds the whole process. The
  answer is fixed for the backend's life and never blocks, as `Confiner`
  requires.
- **Handles are the root's locked-memory enclaves** that the `Import` of the
  allocator `New` was given returns, each wrapped so that its `Backend()` is
  this backend; the backend makes handles only through `Import`. SNP adds
  nothing per handle inside the guest: the guest kernel and guest root read the
  process's memory as they would outside a confidential VM. What the backend
  adds is the claim, which a caller can require with a type assertion to
  `enclave.Confiner`.
- **Linux only.** On any other OS a stub compiles whose `New` returns a typed
  error, so a cross-platform `main` that links the module builds everywhere.
  On Linux off amd64 no SNP guest interface exists, and `New` refuses as it
  does on a host.

**What `New` accepts.** `New` accepts the environment only when the guest
kernel itself has enabled SNP and the firmware reports a guest policy that
forbids debugging. It asks the kernel for an attestation report, through
`/dev/sev-guest` or else the configfs-tsm `sev_guest` provider
([mechanism](engineering.md#detecting-an-snp-guest)), and refuses when the
report's `POLICY` has the `DEBUG` bit set: a guest launched with it allows the
host to debug it, which decrypts its memory. The report reaches the guest
through the firmware's encrypted guest messages, so the host cannot rewrite the
policy in it. The report's signature is not verified, and the report is not
kept or returned: verifying evidence is attestation, which is go-xkms's. A
refused `New` returns a nil backend and claims nothing: no `Confiner` value
ever exists outside an SNP guest. A refusal never falls back to another
backend; the program's `Detect` or its own code chooses.

**Why a CPUID flag alone does not prove SNP.** CPUID leaf `0x8000001F`
reports what the processor supports (SME, SEV, SEV-ES, SEV-SNP), not what this
guest runs under. Outside SNP the hypervisor intercepts CPUID and returns
whatever it chooses, so a plain KVM guest, or an SEV or SEV-ES guest, can see
the SNP bit set. The guest's actual state is the `SEV_STATUS` MSR
(`0xC0010131`), which only the guest kernel reads; the kernel acts on it, and
`/dev/sev-guest` and the `sev_guest` provider are how that decision reaches
userspace. Inside an SNP guest the kernel's CPUID values come from the
firmware-checked SNP CPUID page, but userspace cannot tell those values from
a hypervisor's, so `New` never reads CPUID.

**What it does not do.**

- It does not attest. Evidence of the guest is go-xkms's.
- It does not derive or hold keys; the SNP derived key is go-xkms's.
- It does not isolate inside the guest: the guest kernel, guest root and
  `ptrace` in the guest reach the material as they would outside a
  confidential VM.
- It does not protect what the program writes to a socket, disk or console:
  those pass through shared pages the host reads.

### intel-tdx

The backend for a process inside an Intel TDX (Trust Domain Extensions) trust
domain, a TD, SPEC row [confiner-tdx](../SPEC.md#features). The module
`backends/inteltdx` is canonical: where it and this section disagree, this
section is fixed to match it. It follows the shape of
[amd-sev-snp](#amd-sev-snp) and the
[decisions for the TDX, CCA and SGX confiners](#decisions-for-the-tdx-cca-and-sgx-confiners).
A TD's private pages are encrypted with a key the host never holds (TME-MK),
and the TDX module, not the host's VMM, owns the TD's page tables and CPU
state. Its hardware suite, `backends/inteltdx/integration`, is planned: it
waits for a host with Intel TDX, and until then the unit tests run.

**Scope.**

- **In:** detecting, from userspace, that the process runs in a TD whose
  attributes forbid debugging; the backend seam and `Confiner`; handles that
  are the root module's locked-memory enclaves; `backendtest` inside a TD;
  proof that the host cannot find the material.
- **Out:** attestation of the TD (quotes, the DCAP collateral, verification)
  and key protectors. Both belong to go-xkms ([SPEC scope](../SPEC.md#scope)).
  The TDX module gives a TD no sealing key in any case
  ([TDX has no sealing key](#tdx-has-no-sealing-key)). The backend requests a
  TDREPORT only during detection, to read its own TD's attributes; it
  verifies nothing, returns no report and requests no quote.
- **Out:** Arm CCA and Intel SGX, which are the rows `confiner-cca` and
  `confiner-sgx`, and AMD SEV-SNP, which is `confiner-sev-snp`.

**Shape.**

- **A nested module, `backends/inteltdx`** (package `inteltdx`), with its own
  `go.mod`. It requires a released root module and `golang.org/x/sys` only,
  never the reverse, as `backends/amdsev` does
  ([out-of-tree backend](#an-out-of-tree-backend)).
- **`New(a enclave.Allocator) (enclave.Backend, error)`** returns the backend
  only inside a TD whose attributes forbid debugging. Its handles draw on `a`;
  a nil `a` is `enclave.ErrAllocatorNotConstructed`. Nothing happens at
  import, and nothing is registered: `main` calls `enclave.Register` with the
  value `New` returned.
- **The name `tdx`** (`inteltdx.Name`): the name the backend registers under
  and the `Backend` field of the `*enclave.CapabilityError` its `Import`
  returns. Its `*GuestError` has no `Backend` field.
- **Capabilities, exactly:** `CapabilityConfine` and `CapabilityImport`.
  `ConfinesProcess()` returns true: `New` succeeded only inside a TD the host
  cannot debug, whose private memory holds the whole process. The answer is
  fixed for the backend's life and never blocks, as `Confiner` requires.
- **Handles are the root's locked-memory enclaves** that the `Import` of the
  allocator `New` was given returns, each wrapped so that its `Backend()` is
  this backend; the backend makes handles only through `Import`. TDX adds
  nothing per handle inside the TD: the guest kernel and guest root read the
  process's memory as they would outside a confidential VM. What the backend
  adds is the claim, which a caller can require with a type assertion to
  `enclave.Confiner`.
- **Linux only.** On any other OS a stub compiles whose `New` returns a typed
  error, so a cross-platform `main` that links the module builds everywhere.
  On Linux off amd64 no TDX guest device exists, and `New` refuses as it does
  on a host.

**What `New` accepts.** `New` accepts the environment only when the guest
kernel itself runs as a TD and the TDX module reports attributes that forbid
debugging. It reads a TDREPORT through `/dev/tdx_guest`
([mechanism](engineering.md#detecting-a-td)), refuses a report whose type is
not TDX, and refuses when the TD's `ATTRIBUTES` has the `DEBUG` bit set: a TD
launched with it lets the host's VMM read and write the TD's private memory
and CPU state through the TDX module's debug interface. The TDREPORT is
produced by the TDX module inside the TD, so the host cannot rewrite the
attributes in it. A refused `New` returns a nil backend and claims nothing: no
`Confiner` value ever exists outside a TD the host cannot debug. A refusal
never falls back to another backend; the program's `Detect` or its own code
chooses.

**No quote.** Detection needs only the local TDREPORT. A quote would need the
host's DCAP stack (the TD Quoting Enclave and QGS) and the configfs-tsm
`tdx_guest` provider, and is attestation, which is go-xkms's. A TD whose host
runs no quoting service is still confined, and `New` accepts it. The
TDREPORT is MAC'd for the local platform only, so a remote peer cannot check
it: its MAC is not checked, and the report is not kept or returned.

**Why a CPUID flag alone does not prove a TD.** A plain KVM guest's
hypervisor chooses the CPUID values the guest sees, and can report the TDX
guest leaf. Inside a TD the TDX module answers CPUID, but userspace cannot
tell those values from a hypervisor's. The guest kernel decides that it runs
as a TD with a `TDCALL`, and `/dev/tdx_guest` is how that decision reaches
userspace, so `New` never reads CPUID.

**What it does not do.**

- It does not attest, and no TDREPORT or quote leaves the backend. Evidence of
  the TD is go-xkms's.
- It does not derive or hold keys; TDX gives a TD no sealing key.
- It does not isolate inside the TD: the guest kernel, guest root and `ptrace`
  in the TD reach the material as they would outside a confidential VM.
- It does not protect what the program writes to a socket, disk or console:
  those pass through shared pages the host reads.

### Handles add nothing inside the guest

A confidential VM protects every page of the guest against the host, and adds
nothing inside the guest: the guest kernel, guest root and other guest
processes read a process's memory exactly as they would outside a confidential
VM. A guest backend's handle is therefore a locked-memory enclave in ordinary
guest memory, the same thing the memory enclave or linux-secretmem already
gives. What a guest backend adds is the `Confiner` claim, not a place to hold
material. Neither guest backend is a `Prober`, so `Detect` never selects one.

A program in a confidential VM that registers neither guest backend keeps
whichever backend it already uses (linux-secretmem where the guest kernel
allows `memfd_secret`, the memory enclave otherwise), and every page of it is
still encrypted against the host; nothing then claims confinement, so strict
key-schedule mode there needs a build with erasure
([key-schedule exposure](#key-schedule-exposure)). Attestation of the guest and
sealing bound to it are go-xkms's.

### Confidential-VM threat model

| Path to the material | Memory enclave or linux-secretmem, plain VM | The same, in a confidential VM |
|---|---|---|
| Hypervisor or host kernel reads guest RAM | plaintext | ciphertext: encrypted with the guest's key, which the host never holds |
| Host writes, remaps or replays a guest page | possible | refused (SNP's Reverse Map Table; the TDX module) |
| Host device DMA into guest RAM | possible | refused for private pages |
| DIMM or bus read, cold boot | plaintext | ciphertext |
| Guest kernel, guest root, `ptrace` in the guest | as the backend allows | unchanged: a confidential VM does not isolate inside the guest |
| Swap, core dump, hibernation in the guest | as the backend allows | unchanged; the guest's swap is a virtual disk the host reads, so `mlock` and `MADV_DONTDUMP` matter more, not less |
| Evidence of the environment | through the host's platform ([SPEC boundaries](../SPEC.md#boundaries)) | the confidential VM's own (an SNP attestation report or a TD quote), which go-xkms requests; the guest backends return none |

A confidential VM does not stop the guest kernel or code inside the process,
side channels the platform's TCB version does not mitigate, or material the
program sends out of the guest. Network and disk I/O pass through shared
(unencrypted) bounce buffers, so anything written to a socket or a file leaves
the encrypted boundary in whatever form the program wrote it.

### TDX has no sealing key

The TDX module gives a TD no sealing key and no key derivation. A TD that
needs a key after attestation gets it from a key broker service (KBS) that
appraises its quote first. That broker and its protocol are the caller's,
outside go-enclave.

### Decisions for the TDX, CCA and SGX confiners

1. **One SPEC row per platform.** Each platform is its own row, as AMD
   SEV-SNP is row `confiner-sev-snp`, and each is accepted on its own. The
   order is TDX, then CCA, then SGX. The SPEC has the rows `confiner-tdx`,
   `confiner-cca` and `confiner-sgx`.
2. **No hardware is bought for this work.** Each platform's hardware suite
   waits until a host for it exists. The design and the unit work of a
   platform may go ahead before then; only the hardware acceptance waits.
3. **SGX runs under the Gramine library OS.** The program is an unmodified
   static Go binary, built without cgo, which Gramine loads into the enclave.
   No SGX SDK and no enclave-specific build of the program.
4. **SGX passes the backend contract unchanged, or SGX is dropped.** If
   `backendtest.TestBackend` cannot pass unchanged inside a Gramine enclave,
   the SGX row is dropped. The backend contract is never relaxed, skipped or
   special-cased for it.
5. **Arm CCA admits no emulator.** Neither Arm's Fixed Virtual Platform (FVP)
   nor QEMU's TCG emulation stands in for a Realm. CCA waits for hardware with
   the Realm Management Extension (RME): every platform is proven on its own
   hardware, never an emulator.
6. **The host scan is reused, not copied.** Each new module's hardware suite
   imports the host scan of the released `backends/amdsev` module, its
   `integration/hostscan` package, from test code only. No module copies it,
   and no shipped package of a new module imports it.

## An out-of-tree backend

A sketch of `go-enclave-tdx`: a backend for code running inside an Intel TDX
trust domain. Guest memory is already private to the TD, so its handles are
locked-memory enclaves; what it adds is attestation and confinement. It
depends on go-enclave, never the reverse. A backend can equally be a nested
module in this repository, as `backends/armtrustzone` is; the dependency rule
is the same. The sketch shows the seam's mechanics only. go-enclave's TDX
backend is the nested module `backends/inteltdx` ([design](#intel-tdx)):
`inteltdx.New(a)` proves a trust domain through `/dev/tdx_guest`
(`TDX_CMD_GET_REPORT0`, a TDX report type and the `DEBUG` attribute clear) and
returns an `Importer` that claims `Confiner`, named `"tdx"` and no
`Prober`. Unlike the sketch, it does not attest, because attestation is
go-xkms's. The sketch's `New()` takes no argument, while the shipped
`inteltdx.New` takes the `enclave.Allocator` its handles come from. Its handles
are the root's locked-memory enclaves, which inside a trust domain are
ordinary guest memory ([handles add nothing inside the guest](#handles-add-nothing-inside-the-guest)).

```go
package tdx // module github.com/jeremyhahn/go-enclave-tdx

// Backend is the TDX backend. Its own methods are its native interface.
type Backend struct {
	quotes *configfsTSM // /sys/kernel/config/tsm/report
}

// New opens the TD's quote interface. Nothing happens at import.
func New() (*Backend, error) { /* … */ }

func (b *Backend) Name() string { return "tdx" }

// ConfinesProcess satisfies enclave.Confiner: New succeeded only inside a TD,
// whose private memory holds this whole process.
func (b *Backend) ConfinesProcess() bool { return true }

// Import satisfies enclave.Importer: the material goes into locked memory
// inside the TD. A locked-memory handle has ByteAccess, which meets every
// purpose's contract, so any valid spec is accepted; an AES-256-GCM key
// that is not 32 bytes is refused, as every Importer refuses a length the
// algorithm does not take. Memory this process cannot write, such as a frozen
// enclave's view, is refused first: wiping it would fault. readOnly probes it
// as the one in backends/armtrustzone does.
func (b *Backend) Import(ctx context.Context, material []byte, opts ...enclave.ImportOption) (enclave.Handle, error) {
	if readOnly(material) {
		return nil, enclave.ErrSourceReadOnly
	}
	spec, err := enclave.NewImportSpec(opts...)
	if err != nil {
		enclave.Wipe(material)
		return nil, err
	}
	if spec.Algorithm == enclave.AlgorithmAES256GCM && len(material) != 32 {
		enclave.Wipe(material)
		return nil, enclave.ErrInvalidImport
	}
	if err := ctx.Err(); err != nil {
		enclave.Wipe(material)
		return nil, err
	}
	m, err := enclave.NewMemory(material)
	if err != nil {
		return nil, err
	}
	var f enclave.Freezer
	enclave.As(m, &f) // every memory enclave is a Freezer
	return &Handle{m: m, f: f, b: b}, nil
}

// Attest satisfies enclave.Attester with a TD quote over nonce.
func (b *Backend) Attest(ctx context.Context, nonce []byte) (enclave.Evidence, error) { /* … */ }

// Report is native: a raw TDREPORT, which the seam does not model.
func (b *Backend) Report(reportData [64]byte) (*Report, error) { /* … */ }

// Handle wraps a locked-memory enclave and reports the TDX backend instance
// that made it. Its methods dereference h: a nil *Handle is outside the
// contract.
type Handle struct {
	noCopy noCopy
	m      enclave.ByteAccess
	f      enclave.Freezer
	b      *Backend
}

func (h *Handle) Size() int                             { return h.m.Size() }
func (h *Handle) IsAlive() bool                         { return h.m.IsAlive() }
func (h *Handle) Destroy() error                        { return h.m.Destroy() }
func (h *Handle) Backend() enclave.Backend              { return h.b }
func (h *Handle) WithBytes(fn func([]byte) error) error { return h.m.WithBytes(fn) }
func (h *Handle) EqualTo(o []byte) (bool, error)        { return h.m.EqualTo(o) }
func (h *Handle) Freeze() error                         { return h.f.Freeze() }

// As exposes the wrapped enclave, so enclave.As reaches its capabilities.
func (h *Handle) As(target any) bool { return enclave.As(h.m, target) }

// noCopy makes go vet's copylocks check report a copied Handle.
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

var (
	_ enclave.Importer   = (*Backend)(nil)
	_ enclave.Attester   = (*Backend)(nil)
	_ enclave.Confiner   = (*Backend)(nil)
	_ enclave.ByteAccess = (*Handle)(nil)
	_ enclave.Freezer    = (*Handle)(nil)
)
```

A program registers it explicitly, selects it by name, and reaches the native
interface:

```go
b, err := tdx.New()
if err != nil {
	return err // not in a TD: fall back deliberately, or stop
}
if err := enclave.Register(b); err != nil {
	return err
}

be, err := enclave.Lookup(cfg.Backend) // "tdx" from configuration
if err != nil {
	return err
}
var t *tdx.Backend
if enclave.As(be, &t) {
	report, err := t.Report(bindingFor(peer))
	// …
}
```

## Conformance: `backendtest`

`backendtest.TestBackend` holds a backend to this contract. Its design, checks,
errors and use are in [backend-conformance](../backend-conformance/architecture.md).

## Component boundaries

| Concern | File |
|---|---|
| Interfaces, capabilities, `Evidence`, import intent (`Purpose`, `Algorithm`, `ImportSpec`, its options), registry, `As`, the locked-memory backend value | [backend.go](../../backend.go) |
| Sentinels (`ErrInvalidImport`, `ErrInvalidNonce`, `ErrAEADAuthentication` among them), `BackendNotRegisteredError`, `BackendExistsError`, `CapabilityError`, `CleanupError` | [errors.go](../../errors.go) |
| The memory enclave's `Backend()` | [enclave.go](../../enclave.go) |
| `Detect`, `ProbeResult` | [detection.go](../../detection.go) |
| The secretmem backend | [secretmem.go](../../secretmem.go), [secretmem_linux.go](../../secretmem_linux.go) |
| Conformance suite | [backendtest](../../backendtest/doc.go) |
| Hardware backends and providers | nested modules under [backends/](../../backends), never the root module |

go-enclave owns this seam (the `Backend`, `Handle` and capability interfaces)
along with [locked memory](../memory-enclave/architecture.md#component-boundaries).
Hardware support ships as nested modules, each with its own `go.mod` that
requires the root module and never the reverse:
[`backends/armtrustzone`](../../backends/armtrustzone) (a backend and a
`KeyProtector`), [`backends/amdsev`](../../backends/amdsev) and
[`backends/inteltdx`](../../backends/inteltdx) (backends), and
[`backends/tpm`](../../backends/tpm) (a `KeyProtector`).
A hardware module implements this seam rather than extending it. This module
carries attestation evidence as `Evidence` and never parses or appraises it.

## Rejected alternatives

| Alternative | Why rejected |
|---|---|
| Backends register themselves in `init`, as `database/sql` drivers do | An import with a side effect. |
| One wide interface with every operation, unsupported ones returning an error | Every backend implements methods it cannot serve, and a caller cannot ask what a handle can do without calling it. |
| A `Capabilities() []Capability` method | It can disagree with the method set; the type assertion is the truth. |
| Name the core `Enclave` | Stutters. |
| A generic `Allocator` over every backend, `NewAllocator(WithBackend(b))` | Scarce resources differ in unit from backend to backend ([above](#allocator-a-locked-memory-budget)). |
| `Unregister` | A configuration binding must be stable: a name resolves to one instance for the process's life. |
| A second error type for backend sweep failures | One `errors.As` covers the whole sweep. |
| A `Hardener` capability that `HardenProcess` calls on registered backends | Only locked memory's protection depends on process state. |
| `Open(ctx, opts ...OpenOption)` returning `Handle` | Every existing caller would need an assertion to read what it opened. |
| Context-taking copies of `crypto.Signer` and `crypto.Decrypter` in the seam | They would not plug into existing callers; a hardware module exposes them natively through `As`. |
| Key the registry by type | Configuration carries names. |
| Require every backend to implement `As` | Boilerplate for the common unwrapped case, where a type assertion suffices. |
| Use `errors.As` for backends | It panics on a bad target and is about error chains. |
| `cipher.AEAD` as the AEAD capability, or exempting it from the lifecycle rule | Its `Seal` has no error result: a destroyed device key could only panic, fail silently or stay usable. |
| Nil-receiver safety on every `Handle` | A nil pointer cannot recover the instance that made it (two devices, an `Allocator`). |
| `Import(ctx, material)` with no intent | A secure element cannot tell material from a key, nor which algorithm and usage. |
| A `Backend` method declaring its future handles' capabilities | A second list that can drift from the method set, as `Capabilities()` would. |
| Recovering a panic from a custom `As` | Hides a backend defect; `As` refuses only the malformed inputs it can see. |
| Calling `Sweep` under the registry lock | Backend code under the lock could deadlock on `Lookup` and stalls `Register`. |
| Offload alone satisfying strict key-schedule mode | DEKs stay in-process. |
| A simulator, emulator, or mock AMD Secure Processor or TDX module for a guest backend's hardware tests | Only real hardware encrypts the guest against the host, so a stand-in proves nothing. |
| Accepting SEV or SEV-ES without SNP as confinement | Memory is encrypted, but nothing stops the host remapping or replaying pages, and the guest cannot ask for a report at run time. `amdsev.New` refuses them. |
| A CPUID flag as proof of a confidential VM | The hypervisor can set it; only the guest kernel knows, and its device is how userspace learns ([amd-sev-snp](#amd-sev-snp), [intel-tdx](#intel-tdx)). |
| A TDREPORT as evidence | Only the local platform can check its MAC. |
| A key broker client in go-enclave | Key release after attestation is a protocol between the caller and its broker. |

## What it does not do

No hardware-specific code and no new dependency in the root module: hardware
backends live in nested modules. The seam does not parse evidence, persist device material, or model a
device's native operations (key agreement, context-taking signing); those are
the backend module's own API, reached through `As`.
