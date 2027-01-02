# Backends — engineering contract

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2027-01-02
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

This contract covers the seam and its wiring into sealing: `WithBackend`,
`OpenIn`'s `Backend` parameter, `SealFrom` and `WithRequireKeyScheduleErasure`
are contracted in [sealing](../sealing/engineering.md#exported-surface). The
conformance suite `backendtest` is contracted in
[backend-conformance](../backend-conformance/engineering.md).

## Interface signatures

Exact signatures; the godoc in [backend.go](../../backend.go) is the full
contract of each method.

```go
// Core.
type Handle interface {
	Size() int        // bytes of material; 0 once destroyed
	IsAlive() bool    // still holds its material
	Destroy() error   // idempotent, waits out borrows, typed errors only
	Backend() Backend // never nil, also once destroyed
}

type Backend interface {
	Name() string // [a-z0-9]([a-z0-9.-]*[a-z0-9])?, 1 to 64 bytes, stable
}

// Handle capabilities.
type ByteAccess interface {
	Handle
	WithBytes(fn func([]byte) error) error
	EqualTo(other []byte) (bool, error)
}

type Freezer interface {
	Handle
	Freeze() error
}

type Deriver interface {
	Handle
	Derive(ctx context.Context, info []byte, n int) (Handle, error)
}

type AEAD interface {
	Handle
	NonceSize() int // constant of the algorithm, valid after Destroy
	Overhead() int  // constant of the algorithm, valid after Destroy
	Seal(dst, nonce, plaintext, additionalData []byte) ([]byte, error)
	Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error)
}

// Handle or backend capability.
type Attester interface {
	Attest(ctx context.Context, nonce []byte) (Evidence, error)
}

type Evidence struct {
	Format string // e.g. "tdx-quote", "sev-snp-report"
	Data   []byte
}

// Backend capabilities.
type Importer interface {
	Backend
	Import(ctx context.Context, material []byte, opts ...ImportOption) (Handle, error)
}

type Sweeper interface {
	Backend
	Sweep(ctx context.Context) (held int, err error)
}

type Confiner interface {
	Backend
	ConfinesProcess() bool // this whole process runs inside the backend's boundary
}

type Prober interface {
	Backend
	Rank() int                       // higher is more secure; locked memory is 0
	Probe(ctx context.Context) error // nil when usable on this host
}

// Import intent.
type Purpose string   // PurposeMaterial "material", PurposeWrappingKey "wrapping-key", PurposeDataKey "data-key"
type Algorithm string // AlgorithmAES256GCM "aes-256-gcm"; a backend module may name its own

type ImportSpec struct {
	Purpose   Purpose
	Algorithm Algorithm
}

type ImportOption func(*ImportSpec)

func WithPurpose(p Purpose) ImportOption
func WithAlgorithm(a Algorithm) ImportOption
func NewImportSpec(opts ...ImportOption) (ImportSpec, error)

// Registry.
const LockedMemoryBackendName = "locked-memory"

func DefaultBackend() Backend
func Register(b Backend) error
func Lookup(name string) (Backend, error)
func BackendNames() []string
func As(v, target any) bool

// Errors.
var ErrBackendNotRegistered, ErrBackendExists, ErrInvalidBackend, ErrCapabilityUnsupported error
var ErrInvalidImport, ErrInvalidNonce, ErrAEADAuthentication, ErrCleanupFailed error

type BackendNotRegisteredError struct{ Name string }
type BackendExistsError struct{ Name string }
type CapabilityError struct {
	Backend    string
	Capability Capability
}
type CleanupError struct {
	Failure error
	Causes  []error
}

type Capability string // "bytes", "freeze", "sign", "decrypt", "aead", "derive", "attest", "import", "sweep", "confine", "probe"
```

The memory enclave's internal type, `*lockedRegion`, satisfies `Handle`,
`ByteAccess` and `Freezer`, asserted at compile time; callers hold the
`ByteAccess` and reach `Freezer` with `As`. Every handle's dynamic type is a
pointer to shared state. The memory enclave's type carries a `noCopy` field so
`go vet`'s copylocks check reports a dereferenced copy
([architecture](architecture.md#lifetime-and-ownership)).

`Detect`, `ProbeResult` and `ProbeError` are contracted in
[backend detection](../backend-detection/engineering.md); `NewSecretMemory`
and `SecretMemoryBackendName` in [linux-secretmem](../linux-secretmem/engineering.md).

## Exported surface

| Identifier | Contract |
|---|---|
| `Handle` | The core of every backend's enclave: `Size`, `IsAlive`, `Destroy`, `Backend`. The dynamic type is a pointer; every method, the capabilities' included, is concurrency-safe and never panics on a live or destroyed handle. After `Destroy` every capability method that returns an error returns `ErrEnclaveDestroyed`; one without an error result (`AEAD`'s `NonceSize` and `Overhead`, `Public()`) keeps reporting its non-secret constant. A nil receiver is outside the contract. |
| `Backend` | The core of every backend: `Name`, valid and stable for the backend's life. A name is a registry and configuration label, not an instance identity. |
| `ByteAccess` | Handle capability: `WithBytes`, `EqualTo`, with the contract `NewMemory` documents for a memory enclave. |
| `Freezer` | Handle capability: `Freeze`, idempotent and irreversible. |
| `Deriver` | Handle capability: `Derive(ctx, info, n)` returns a new handle from the same backend. |
| `AEAD` | Handle capability: `NonceSize`, `Overhead`, and `Seal`/`Open` with `cipher.AEAD`'s arguments returning `([]byte, error)`: `ErrEnclaveDestroyed`, `ErrInvalidNonce`, `ErrAEADAuthentication` or the backend's own typed error, never a panic. |
| `Attester` | Handle or backend capability: `Attest(ctx, nonce)`, nonce 1 to 64 bytes, never truncated. |
| `Evidence{Format string; Data []byte}` | What `Attest` returned; this package never parses it. |
| `Importer` | Backend capability: `Import(ctx, material, opts...)` wipes `material` on every path except the refusal of a read-only source (`ErrSourceReadOnly`); the handle follows the contract of the purpose `opts` name. |
| `Purpose`, `PurposeMaterial`, `PurposeWrappingKey`, `PurposeDataKey` | What imported material is for; each fixes the handle's contract ([architecture](architecture.md#importing-with-a-purpose)). |
| `Algorithm`, `AlgorithmAES256GCM` | The algorithm an imported key is for; follows the name rule. |
| `ImportSpec{Purpose; Algorithm}`, `ImportOption`, `WithPurpose`, `WithAlgorithm` | An import's resolved options; every import is transient. |
| `NewImportSpec(opts ...ImportOption) (ImportSpec, error)` | Applies `opts` in order; `ErrInvalidImport` for a nil option, a missing or unknown purpose, an algorithm on `PurposeMaterial`, or a key purpose without a valid algorithm. |
| `Sweeper` | Backend capability: `Sweep(ctx)` releases every handle and returns how many it could not. `ctx` bounds only waiting; a nil or done `ctx` still releases everything not held and is not an error. |
| `Confiner` | Backend capability: `ConfinesProcess()` reports, fixed for the backend's life and without blocking, whether this whole process runs inside the backend's boundary. |
| `Prober` | Backend capability: `Rank()`, fixed for the backend's life and without blocking, reports how secure the backend is (higher is more; locked memory reports 0), and `Probe(ctx)` returns nil when the backend is usable on this host or its own typed error. `Detect` compares them ([backend detection](../backend-detection/engineering.md)). |
| `Capability`, `CapabilityBytes` … `CapabilityConfine`, `CapabilityProbe` | Names a capability in a `CapabilityError` ([all eleven](api.md#exported-symbols)); one constant per interface above and per standard opaque shape (`crypto.Signer`, `crypto.Decrypter`). |
| `LockedMemoryBackendName` | `"locked-memory"`: the default backend's name, always registered. |
| `DefaultBackend() Backend` | The locked-memory backend; a `Prober` of rank 0 whose `Probe` returns nil. |
| `Register(b Backend) error` | Adds `b` under `b.Name()`. Never rebinds a name. |
| `Lookup(name string) (Backend, error)` | The backend registered under `name`. |
| `BackendNames() []string` | Every registered name, sorted, the default included. |
| `As(v, target any) bool` | Sets `*target` to `v` when `v`'s dynamic type is assignable to it, else defers to `v`'s `As(any) bool` method. A nil or typed-nil `v` or a bad target returns `false` without panicking; a panic from `v`'s own `As` is not recovered. |
| `Handle.Backend()` of a memory enclave | The `Allocator` that admitted the enclave, else `DefaultBackend()`; unchanged by `Destroy`. |
| `Allocator` as `Backend`, `Importer` and `Prober` | Name `"locked-memory"`, ranked and probed as the default; `Import` is an admitted `New` that resolves `NewImportSpec` and refuses an `AlgorithmAES256GCM` key that is not 32 bytes with `ErrInvalidImport` ([budget](../locked-memory-budget/engineering.md)). Never registered. |
| `SweepError.Backends`, `BackendSweepFailure{Backend; Err}` | `WipeAll`'s backend phase: one entry per registered `Sweeper` that failed, in name order ([shutdown-sweep](../shutdown-sweep/engineering.md)). |
| `ErrBackendNotRegistered`, `BackendNotRegisteredError{Name}` | `Lookup` found no backend under `Name`. |
| `ErrBackendExists`, `BackendExistsError{Name}` | `Register` found `Name` taken. |
| `ErrInvalidBackend` | `Register` got a nil or typed-nil backend, or an invalid name; so did `WithBackend` and `OpenIn` for a nil or typed-nil one. |
| `ErrCapabilityUnsupported`, `CapabilityError{Backend; Capability}` | An operation needs a capability the handle or backend lacks. |
| `ErrInvalidImport` | `NewImportSpec` refused the options, or an `Importer` refused the material's length for the algorithm. |
| `ErrInvalidNonce`, `ErrAEADAuthentication` | An `AEAD` got a nonce that is not `NonceSize` bytes, or `Open` could not authenticate. |
| `ErrCleanupFailed`, `CleanupError{Failure; Causes}` | A handle the operation no longer needed refused its `Destroy`, or cleanup, a release of locked memory included, failed alongside another failure; the sealer keeps a refusing handle for retry ([sealing](../sealing/engineering.md#error-semantics)). |

## Invariants

1. **No import-time state.** The registry starts holding the default backend as
   a static map entry; no `init` adds to it, and no backend module may register
   itself in its own `init`. `Register` is always the program's explicit call.
2. **A name is bound once.** `Register` refuses a taken name, the default's
   included, and there is no unregister, so a configuration that names a
   backend resolves to the same instance for the process's life. A name is a
   label, not an instance identity: `Lookup(h.Backend().Name())` returns the
   backend that made `h` only when the registered instance made it, never
   for an injected, unregistered backend or a budgeted `Allocator`. A
   refused `Register` changes nothing.
3. **Backend code never runs under the registry lock.** `Register` calls
   `b.Name()` before taking the lock; `Lookup` and `BackendNames` call no
   backend method. A backend's `Name` may therefore call `Lookup` without
   deadlocking. `WipeAll`'s backend phase holds to it too: it
   snapshots the registered `Sweeper`s other than the default under the read
   lock, releases it, then sweeps; a backend registered after the snapshot
   waits for the next `WipeAll`
   ([architecture](architecture.md#wipeall-and-the-shutdown-sweep)).
4. **Valid names.** 1 to 64 bytes from `[a-z0-9.-]`, the first and last a
   letter or digit. The rule keeps a name safe as a configuration value, a
   file name and a metric label without escaping.
5. **Nothing panics on a malformed input.** `Register(nil)`, a typed-nil
   backend, `As` with a nil or typed-nil value, a nil target, a non-pointer
   target or a nil pointer, and `NewImportSpec` with a nil option return a
   typed error or `false`. `As` does not recover a panic from a value's own
   `As` method. Nil receivers are not part of the `Handle` contract;
   the memory enclave's internal `*lockedRegion` accepts one on every method,
   a guarantee inside the package only.
6. **A capability is its method set.** The type assertion is the only test of
   whether a handle or backend has a capability; there is no list to drift from
   it.
7. **A missing capability is refused, not substituted.** An operation that
   needs a capability returns a `*CapabilityError` naming the backend and the
   capability, and never falls back to another backend. A capability of the
   backend or of the source handle is refused before the operation does
   anything else. A capability of the handle `Import` returns (`ByteAccess`
   for `OpenIn`, `AEAD` or `ByteAccess` for a sealer's keys) can only be checked after
   `Import`: that handle is destroyed and the operation refused. A sealer keeps
   a refused handle whose `Destroy` fails, for its own `Destroy` to retry.

## Error semantics

| Error | From | Matches |
|---|---|---|
| `*BackendNotRegisteredError` | `Lookup` | `ErrBackendNotRegistered`; `Name` is the name asked for. |
| `*BackendExistsError` | `Register` | `ErrBackendExists`; `Name` is the taken name. |
| `ErrInvalidBackend` | `Register`, `NewSealer` with `WithBackend`, and `OpenIn` | Itself. Returned bare: the name may be the problem, so it is not echoed. |
| `*CapabilityError` | `NewSealer` with `WithBackend`, `OpenIn`, `SealFrom`, and sealer operations that import or use a key: operations that need a capability; and `Detect`, in the `ProbeResult.Err` of a backend that is no `Prober` | `ErrCapabilityUnsupported`; `Backend` and `Capability` name what was missing. |
| `ErrInvalidImport` | `NewImportSpec` and `Importer.Import`; `OpenIn` returns an importer's as it is | Itself: the options, or the material's length for the algorithm, were refused. |
| `*CleanupError` | A sealer operation, `OpenIn` included, after a handle it no longer needed refused its `Destroy`; or any operation whose cleanup, a release of locked memory included, failed beside another failure | `ErrCleanupFailed`; `Failure` and `Causes` as the table above says. |

Texts are the sentinel's, then the detail with every name quoted
(`strconv.Quote`), so a hostile name cannot forge a log line. A
`*CleanupError` with a `Failure` puts that error's text first. Match with
`errors.Is` and `errors.As`, never the text.

## Cost

`Lookup` and `BackendNames` take a read lock; `Register` a write lock. Each is
a configuration-time call, never on a borrow. `As` uses reflection once per
call. A memory enclave's `Backend()` takes no lock: it returns the admitting
`Allocator` or a zero-size default.

## Configuration and persistence

None. The registry lives for the process and is never persisted.

## Test strategy

`backend_test.go` covers `Register` calling `Name` with the registry
unlocked, the default backend being the only one registered on import,
concurrent registration of distinct and of
identical names under `-race` (exactly one of the identical ones wins), `As`
on a value's own `As` method, on nil and typed-nil values and on every target
that would make `errors.As` panic, distinct capability names, valid purpose and
algorithm names, and the text and sentinel of `BackendNotRegisteredError`,
`BackendExistsError` and `CapabilityError`. `backend_importspec_test.go` covers
`NewImportSpec` on valid shapes and refusals. Compile-time assertions
in `backend.go` hold `*lockedRegion` to `Handle`, `ByteAccess` and `Freezer`, the
default to `Prober`, and the backend an `Allocator` gives its memory enclaves
to `Backend`, `Importer` and `Prober`. `allocator_backend_test.go` covers
the admitting allocator as `Backend()`, `Import`, and copies of a memory enclave
and of an `Allocator` sharing state; `enclave_test.go` covers `As` reaching
`Freezer` through a constructor's `ByteAccess` and refusing a foreign one; `wipeall_backends_test.go` covers the sweep phase.

Unit tests that register a backend remove it in `t.Cleanup` by editing the
registry map directly; that is the only place a name is ever unbound.
`make integration-test-backends` runs the `TestBackends_` tests in
`test/integration/enclave`: the default backend of a memory enclave,
registration and its refusals, the name rule at both bounds, lookup and `As`
through the public API, `NewImportSpec`, and the `Allocator` as a backend that names itself,
imports into its budget and refuses an import it cannot honour.

## Testing a backend

A backend author calls `backendtest.TestBackend` from a package test. What it
checks, what it returns and how its own tests run are in
[backend-conformance](../backend-conformance/engineering.md).

## arm-trustzone

The nested module `backends/armtrustzone` requires the released root
(`v0.13.14-alpha`) and `golang.org/x/sys`, with no `replace` or `go.work`; the
root module never requires it
([a nested module](architecture.md#a-nested-module)). The other nested backend
modules, `backends/amdsev`, `backends/inteltdx` and `backends/tpm`, require
the same released root the same way. The `amdsev` and `inteltdx` contracts,
their identifiers and their errors are in [amd-sev-snp](#amd-sev-snp) and
[intel-tdx](#intel-tdx); the `tpm` provider's are in
[the sealing engineering contract](../sealing/engineering.md#tpm-provider-backendstpm).

| Identifier | Contract |
|---|---|
| `Name` | `"arm-trustzone"`, the `Backend` and `Connector` name. |
| `Connect(endpoint string, opts ...Option) (*Backend, error)` | Opens the TEE device, checks `TEE_IOC_VERSION` reports a GlobalPlatform TEE, opens a public-login session to TA `23751b49-3a76-4e49-b63c-e5853742fa1f` and probes it; closes everything on failure. With `WithVaultGroup`, also opens the vault session; without it, none. Off Linux, `*PlatformError` before any device I/O; with `WithVaultGroup` the group check runs first and can return `*VaultGroupError`. |
| `WithVaultGroup(gid uint32) Option` | The dedicated vault group. Before any session opens, `Connect` reads `/etc/group` and `/etc/passwd` and refuses with `*VaultGroupError` when any account other than the effective uid's is in the group, by the member list of every group record with `gid` or by primary gid (a second account name with the same uid counts as another account); a group with no members is accepted. A missing group or an unreadable database is a refusal. Only the local files are read, not NSS sources (LDAP, sssd). It then opens a `GROUP`-login session as `gid` to the vault TA `5d6a0cd6-896f-4bf2-853c-320dfd1fd741` and accepts only GET_INFO version 1 with flags 0. Never the effective gid by default ([decision 4](architecture.md#arm-trustzone-decisions)). |
| `Backend.Rank()`, `Backend.Probe(ctx)` | `Prober`: rank 2, above secretmem; `Probe` invokes GET_INFO (0x1) and accepts only interface version 1 with flags 0. |
| `Backend.Random(ctx, n) (enclave.Handle, error)` | A `ByteAccess` memory enclave of `n` bytes filled by GET_RANDOM (0x2) in chunks of at most 4096 bytes. `n < 1` is a `*SizeError` before the TA is called. A `ctx` that ends during a TA call issues `TEE_IOC_CANCEL`; the call still waits for the TA to answer. It returns `ctx.Err()` if the TA answered `TEE_ERROR_CANCEL`, the ioctl failed or chunks remain. Another TA error is its `*CommandError`, and a last chunk that finished anyway still gives the handle. On any failure the handle is destroyed. `Close` leaves the handle usable by design: its bytes are in normal-world locked memory, not in the TA, so they outlive the sessions. Destroying Random handles in `Close`, or tracking them with weak references, was not done because it changes what callers see. Their locked pages stay until the caller's `Destroy`, a `Sweep`, or process exit. |
| `Backend.Vault() (*VaultBackend, error)`, `Backend.As(target any) bool` | `Vault` returns the backend's `*VaultBackend` when a vault session opened, else `ErrVaultGroupUnset`; `As` sets a `**VaultBackend` target to it, so `enclave.As` finds it and a handle, which reports the `*Backend` as its maker, matches the `*VaultBackend` in backendtest. `*Backend` has no `Import` method: a backend that cannot import never satisfies `enclave.Importer`, and its exact backend capabilities are `probe` and `sweep`. `Connector.Connect` returns the `*VaultBackend` when a vault session opened and the `*Backend` otherwise. |
| `VaultBackend.Import(ctx, material, opts...) (enclave.Handle, error)` | `VaultBackend` embeds `*Backend` and adds `Import`. `enclave.Importer`: STOREs (0x2) `material` in the vault and returns a `ByteAccess` handle holding only the item's name and size; `material` is wiped on every return, except that memory the process cannot write, such as a frozen enclave's view, is `enclave.ErrSourceReadOnly` before any other check or TA call and is left as it was. A nil option, an unknown purpose or an AES-256-GCM key not 32 bytes is `enclave.ErrInvalidImport`, a done `ctx` its error and an empty slice `enclave.ErrEmptyEnclave`, all before any TA call; a `VaultBackend` around a `*Backend` without a vault session is `ErrVaultGroupUnset`. `WithBytes` FETCHes (0x3) into a locked buffer destroyed when the callback returns. Reads of one handle run one at a time, and each can fail as `enclave.NewMemorySized` does. `Destroy` WIPEs (0x4). |
| `Backend.Sweep(ctx) (int, error)` | `enclave.Sweeper`: releases every live vault item and `Random` handle and returns how many it could not release: a handle a call in flight holds, an item whose wipe finds the vault session busy, and a wipe or destroy that fails, whose error is joined into the result. It waits for no lock, but it runs one WIPE for each item, and `ctx` does not shorten them: each is cancelled after 30 seconds and returns when the TA answers. `enclave.WipeAll` calls it when the connected `*Backend` or `*VaultBackend` is registered, not through a registered `Connector`. After `Close` it still releases `Random` handles, and counts a vault item only while a call holds it. |
| `Backend.Close()` | Wipes the live vault items, waiting out a read in flight on each, then closes the sessions and the device. Each wipe has 30 seconds to get the vault session and finish, then is cancelled; `Close` as a whole has no time limit, since it waits for the TA to answer the cancel and for any call in flight. An item whose wipe fails may stay in the vault and its error is in the result. Afterwards every call that reaches the TA, `Import` and a second `Close` return `ErrBackendClosed`; the second `Close` has no other effect. `Random` handles stay usable. |
| `Connector` | A registrable `Backend` whose `Connect(endpoint) (enclave.Backend, error)` is `Connect` with its `Options`. It is no `Prober`, so `Detect` passes it over. |
| `Backend.KeyProtector() *KeyProtector` | An `enclave.KeyProtector` and `enclave.HealthReporter` for `ModePerOperation`: `Protect` runs SEAL (0x3), `Unprotect` runs UNSEAL (0x4), both under the associated data `go-enclave v1 TrustZone KeyProtector`. A failed or unauthenticated open matches `enclave.ErrSealedAuthentication`; calls after `Close` return `ErrBackendClosed` ([the KeyProtector](#the-arm-trustzone-keyprotector)). |
| `OriginAPI` … `OriginTrustedApp` | The GP return origins a `SessionError` or `CommandError` reports. |

Shared memory follows the [trust boundary](architecture.md#arm-trustzone-trust-boundary):
with the driver's `TEE_GEN_CAP_REG_MEM`, and when it accepts the pages, the
buffer itself (a `Random` handle's pages, the material `Import` stores, the
locked buffer a vault read fills or UNSEAL's destination) is registered
(`TEE_IOC_SHM_REGISTER`) and the TA reads or writes it in place. Otherwise, a
refused registration included, the bytes go through driver memory
(`TEE_IOC_SHM_ALLOC`, `mmap`), which is zeroed before `munmap` on every path;
`Random` also zeroes it after each chunk. SEAL's input, UNSEAL's blob and the
associated data always use driver memory. The ioctl structs and numbers are the pinned [`tee.h`](../reference/linux-uapi-tee.h); the TA
UUID's byte order is [RFC 9562](../reference/rfc9562.txt).

| Error | Matches |
|---|---|
| `*PlatformError{GOOS}` | `ErrUnsupportedPlatform` |
| `*DeviceError{Endpoint; Op; Cause}` | `ErrDeviceUnavailable`, and its cause (`fs.ErrNotExist`, `ErrNotGlobalPlatform`, an errno). `Op` is `open`, `version`, `open-session`, `invoke`, `shm-alloc`, `mmap`, `close-session` or `close`. |
| `*SessionError{Code; Origin}` | `ErrSessionRefused` |
| `*CommandError{Command; Code; Origin}` | `ErrCommandFailed` |
| `*InterfaceError{Version; Flags}` | `ErrInterfaceUnsupported` |
| `*SizeError{N}` | `ErrRandomSize` |
| `*ShortRandomError{Want; Got}` | `ErrShortRandom` |
| `ErrVaultGroupUnset` | Itself: no `WithVaultGroup`, so no vault session; `Backend.Vault` returns it, and so does `Import` on a `VaultBackend` built around such a backend. |
| `*VaultGroupError{GID; Group; Member; Primary; Err}` | `ErrVaultGroupRefused`, and its cause (`fs.ErrNotExist` and the like for a database not read). Names the group and the extra member. |
| `*VaultFullError{Origin}` | `ErrVaultFull`: STORE answered `TEE_ERROR_OUT_OF_MEMORY`. |
| `*VaultItemSizeError{N}` | `ErrVaultItemSize`: an item above 4096 bytes, refused before the TA is called. `Import` refuses an empty item with the root package's `ErrEmptyEnclave` instead. |
| `*VaultItemUnknownError{Command; Origin}` | `ErrVaultItemUnknown`: FETCH or WIPE answered `TEE_ERROR_ITEM_NOT_FOUND`. `Destroy` treats it as destroyed. |
| `*UUIDError{Text}` | `ErrInvalidUUID` |
| `ErrBackendClosed` | Itself. |

The vault boundary is the service account: under `GROUP` login every
process in the vault group can list and fetch the group's items. Binding
items to one executable waits on the Linux TEE core accepting the
application logins, which it refuses today with `EINVAL`
([trust boundary](architecture.md#arm-trustzone-trust-boundary)).

### The arm-trustzone TA interfaces

Both TAs are built outside this repository. The TA that serves `Random` and
the `KeyProtector` is described by its header `tfw_ta.h`
([copy at v0.5.2-alpha](../reference/tfw_ta.h)). The fixture pins v0.4.2-alpha
(`TRUSTED_FIRMWARE_TAG` in
[`scripts/tool-pins.sh`](../../scripts/tool-pins.sh)), which has GET_INFO and
GET_RANDOM but no SEAL or UNSEAL
([SEAL on the pinned TA](#seal-on-the-pinned-ta)). The interface at
v0.5.2-alpha:

| Item | Value | Parameters |
|---|---|---|
| UUID | `23751b49-3a76-4e49-b63c-e5853742fa1f` (RFC 9562, version 4) | – |
| `GET_INFO` | `0x00000001` | param 0 `VALUE_OUTPUT`: `a` the interface version, `b` the flags |
| `GET_RANDOM` | `0x00000002` | param 0 `MEMREF_OUTPUT`: 1 to 4096 bytes |
| `SEAL` | `0x00000003` | param 0 `MEMREF_INPUT`: plaintext; param 1 `MEMREF_INPUT`: associated data, may be empty; param 2 `MEMREF_OUTPUT`: the sealed blob |
| `UNSEAL` | `0x00000004` | param 0 `MEMREF_INPUT`: the sealed blob; param 1 `MEMREF_INPUT`: associated data; param 2 `MEMREF_OUTPUT`: the plaintext |
| Interface version | `1` | – |
| Info flags | `0` | – |
| Random size | `1` to `4096` | – |

SEAL and UNSEAL return `TEE_ERROR_SHORT_BUFFER` (`0xFFFF0010`) with the size
they needed in param 2's size; UNSEAL returns `TEE_ERROR_MAC_INVALID`
(`0xFFFF3071`) for a tampered blob. A TA release without SEAL answers it as
it answers any command it does not define. SEAL's plaintext is at most 8192
bytes (`TFW_TA_SEAL_MAX`); the `KeyProtector` returns and accepts a
sealed blob of at most 8238 bytes (`TFW_TA_SEAL_BLOB_MAX`), the blob of a
plaintext that long.

The client accepts only interface version 1 with flags 0, at `Connect` and in
`Probe`. Anything else is an `*InterfaceError`, so a newer TA is never driven
by an older client.

The vault TA, added at trusted-firmware `v0.5.2-alpha`, has its own header
`tfw_vault_ta.h` ([copy at v0.5.2-alpha](../reference/tfw_vault_ta.h)). The
client drives its `GET_INFO`, `STORE`, `FETCH` and `WIPE`, and sends no
`LIST`, `MAINT_STATS` or `MAINT_WIPE_ALL`. What the published interface
settles is in [vault storage](architecture.md#arm-trustzone-vault-storage).

| Item | Value | Parameters |
|---|---|---|
| UUID | `5d6a0cd6-896f-4bf2-853c-320dfd1fd741` (RFC 9562, version 4) | – |
| Logins | `GROUP`, `APPLICATION`, `USER_APPLICATION`, `GROUP_APPLICATION`; any other answers `TEE_ERROR_ACCESS_DENIED` | open session takes no parameter |
| `GET_INFO` | `0x00000001` | param 0 `VALUE_OUTPUT`: `a` the interface version, `b` the flags |
| `STORE` | `0x00000002` | param 0 `MEMREF_INPUT`: the bytes; param 1 `MEMREF_OUTPUT`: the handle |
| `FETCH` | `0x00000003` | param 0 `MEMREF_INPUT`: the handle; param 1 `MEMREF_OUTPUT`: the bytes |
| `WIPE` | `0x00000004` | param 0 `MEMREF_INPUT`: the handle |
| `LIST` | `0x00000005` | param 0 `MEMREF_OUTPUT`: the caller's handles |
| `MAINT_STATS` | `0x00000101` | param 0 `VALUE_OUTPUT`: `a` items, `b` bytes, all clients; maintenance identity only |
| `MAINT_WIPE_ALL` | `0x00000102` | param 0 `VALUE_OUTPUT`: `a` items wiped; maintenance identity only |
| Interface version | `1` | – |
| Info flags | `0` | – |
| Item size | `1` to `4096` | – |
| Handle | 16 random bytes | – |

### The arm-trustzone KeyProtector

`(*Backend).KeyProtector()` returns an `enclave.KeyProtector` and
`enclave.HealthReporter` for `ModePerOperation`: `Protect` runs SEAL on the
key and `Unprotect` runs UNSEAL on the blob. The key the blob is sealed under
lives in the TA; the blob is a generic provider blob, opaque to go-enclave.

- **Associated data.** Both commands carry the fixed ASCII label
  `go-enclave v1 TrustZone KeyProtector`, so a blob the TA sealed for another
  client never opens as a go-enclave key.
- **SEAL's output.** The output buffer starts at `len(key) + 64` bytes. On
  `TEE_ERROR_SHORT_BUFFER` it is retried once, at the size the TA reported,
  and refused above 8238 bytes. Any other failure of the command is a
  `*CommandError` (`ErrCommandFailed`). When SEAL succeeds, a reported size of
  zero, above the buffer or above 8238 bytes matches `ErrCommandFailed` but is
  not a `*CommandError`.
- **UNSEAL's output.** When the driver claims `TEE_GEN_CAP_REG_MEM` and
  registers `key`'s pages, the TA writes into the caller's `key` directly.
  Otherwise, a registration the driver refuses included, the plaintext lands
  in driver shared memory, is copied into `key` when its size is `len(key)`,
  and the shared memory is wiped.
- **Error mapping.** On UNSEAL, `TEE_ERROR_MAC_INVALID`,
  `TEE_ERROR_BAD_FORMAT` (`0xFFFF0005`), `TEE_ERROR_SHORT_BUFFER` and a
  plaintext of a length other than `len(key)` all match
  `enclave.ErrSealedAuthentication`. So do an empty blob, a blob above 8238
  bytes and an empty `key`, which are refused before the TA is called. Any
  other result, `TEE_ERROR_BAD_PARAMETERS` among them, is a `*CommandError`.
  Driver failures are a `*DeviceError`, and a closed backend is
  `ErrBackendClosed`. `key` is zeroed on every failure.

It meets the [provider contract](../sealing/engineering.md#provider-contract):

- UNSEAL authenticates every blob.
- `Unprotect` writes exactly `len(key)` bytes into the caller's `key`.
- `Protect` keeps no key, and its copy in driver shared memory is wiped.
- The blob is copied, never kept or changed.
- An ended context is refused before the TA is called, and one ending during
  the call cancels it.
- Infrastructure failures are the backend's own typed errors.
- Concurrent calls are serialized by the session lock.
- `Health` returns nil without blocking: a failure to reach the TA is
  reported by the call that needs it.

A blob opens only on the device and TA that sealed it.

### Testing arm-trustzone without the fixture

The client reaches the kernel through a small driver seam: open, ioctl,
shared-memory register, mmap, munmap and close. An ordinary `go test`
replaces it with a fake TEE driver (`faketee_linux_test.go`) whose TA seals
with AES-GCM and whose vault keeps items. The fake runs the provider suite,
the parameter wiring of SEAL and UNSEAL, the short-buffer retry, tampered
blobs, cancellation, and `backendtest` over vault handles. It runs each but the
short-buffer retry with registered memory and with driver shared memory, and fails if any shared
memory or session outlives the call. The fake proves the client's handling
of the driver ABI; it does not stand in for the TEE in conformance.

Other unit tests check the ioctl struct layouts, offsets and numbers against
the pinned [`tee.h`](../reference/linux-uapi-tee.h), the `TEEC_UUID` byte
order of [RFC 9562](../reference/rfc9562.txt), the chunk plan, the `n < 1`
refusal, GET_INFO's acceptance, and `Connect` on a missing device and off
Linux.

### arm-trustzone conformance on OP-TEE

Conformance runs against a real OP-TEE secure world.
`conformance_optee_test.go` (build tag `optee`) connects to
`GO_ENCLAVE_OPTEE_ENDPOINT` and runs:

- `TestBackendConformance_OnOPTEE`: `backendtest.TestBackend` with the probe
  and a random-filled handle case;
- `TestKeyProtectorConformance_OnOPTEE`: `providertest.TestProvider` against
  the `KeyProtector`.

`make integration-test-arm-trustzone` builds the test as a static
`linux/arm64` binary with `CGO_ENABLED=0`, shares it with the guest of the
pinned OP-TEE fixture (TF-A, OP-TEE OS and Linux on QEMU `virt`), and runs it
there. The fixture image is pinned by digest (`OPTEE_FIXTURE_IMAGE` in
[`scripts/tool-pins.sh`](../../scripts/tool-pins.sh)), so CI uses its prebuilt
stack and never builds it. A missing endpoint fails the run; it never skips.
The pinned fixture carries no vault TA, so conformance over vault handles on
OP-TEE waits on the fixture image that does
([vault storage](architecture.md#arm-trustzone-vault-storage)).

### SEAL on the pinned TA

GET_INFO cannot tell whether a TA has SEAL: a TA reports interface version 1
and flags 0 with SEAL and without it, and no error code proves SEAL absent,
since a TA with SEAL can answer `TEE_ERROR_BAD_PARAMETERS` to a malformed SEAL
call and to an unknown command alike. The fixture therefore declares it in
`GO_ENCLAVE_OPTEE_SEAL`:

| Value the test sees | Behavior of `TestKeyProtectorConformance_OnOPTEE` on a SEAL error |
|---|---|
| empty or `required` | Fails. |
| `absent:<release>` | Skips on `TEE_ERROR_BAD_PARAMETERS` or `TEE_ERROR_NOT_SUPPORTED` from SEAL, only when `<release>` is `v0.4.2-alpha` (`opteeSealAbsentRelease`), the pinned release, which does not have SEAL and UNSEAL. Fails otherwise. `v0.5.2-alpha`'s [`tfw_ta.h`](../reference/tfw_ta.h) defines `TFW_TA_CMD_SEAL` (`0x3`, line 29) and `TFW_TA_CMD_UNSEAL` (`0x4`, line 31); a fixture run at `v0.5.2-alpha`, once its image exists, is the evidence that its TA answers them. Once the pins move to it its declaration `absent:v0.5.2-alpha` never skips and a missing SEAL fails the run. A pin without SEAL must raise both. |
| anything else | Fails. |

`make integration-test-arm-trustzone` with `GO_ENCLAVE_OPTEE_SEAL` empty, the
default, makes the fixture pass `absent:<TRUSTED_FIRMWARE_TAG>`; set it to
`required` to turn the skip into a failure. A SEAL that works runs the suite
under every value. `TestSealDecision` runs this decision against the fake
TEE.

### arm-trustzone benchmark

The backend is for short-lived open/use/close of material, not hot bulk
buffers, so the benchmark measures that pattern. The bodies are in
`bench_test.go`: each benchmark has two sub-benchmarks, `Random` and
`Vault`, and each reports operations per second (`ops/s`) and time per
operation (`ns/access`):

| Benchmark | One iteration |
|---|---|
| `BenchmarkOpenUseClose/Random` | `Connect` (open session on the pinned TA, then `GET_INFO`), one `Random` of 32 bytes into locked memory, `Destroy` of the handle, `Close` (close session, close the device) |
| `BenchmarkOpenUseClose/Vault` | `Connect` with a vault group (the pinned TA's session and `GET_INFO`, then the vault TA's session under its `GROUP` login and `GET_INFO`), `Import` of 32 bytes with `WithPurpose(PurposeMaterial)`, one read of the stored item into a locked buffer, `Destroy` of the item, `Close` |
| `BenchmarkAccess/Random` | One `GET_RANDOM` of 32 bytes into a locked buffer, on one session opened before the loop |
| `BenchmarkAccess/Vault` | One read of a 32-byte item into a locked buffer, the item stored before the loop on one vault session |

The session calls are those of the GlobalPlatform TEE Client API as the
client drives them (open session, invoke, close), over the TEE subsystem's
ioctls ([copy](../reference/linux-uapi-tee.h)), with the TA named by its
`TEEC_UUID` ([RFC 9562](../reference/rfc9562.txt)). The `Vault` bodies need
a backend connected with `WithVaultGroup`; on a backend without one they
fail at `Vault`.

Where it runs:

- `TestBenchHarness_Fake` (`bench_linux_test.go`, the untagged unit build)
  runs every body, `Random` and `Vault`, once through `testing.Benchmark`
  against the fake TEE with the fake vault TA and a vault group configured,
  with and without registered memory. It also runs both benchmarks with the
  `Random` bodies alone on a backend connected without a vault group, as the
  fixture runs them. It checks the harness (iterations run, both metrics
  reported, no device fd, session or shared-memory object left); its timings
  are not results.
- `BenchmarkOpenUseClose` and `BenchmarkAccess` in `conformance_optee_test.go`
  (build tag `optee`) run on `GO_ENCLAVE_OPTEE_ENDPOINT`; a missing endpoint
  fails them. They run the `Random` bodies only: they `Connect` with no
  vault group, and the pinned fixture image holds no vault TA, so the
  `Vault` bodies would fail there at `Vault`.
  `make integration-test-arm-trustzone` runs them in the guest after the
  conformance tests, with `-test.benchtime=2s`, and a benchmark failure
  fails the target. The output records the figures.
- The `Vault` bodies join the fixture run when the fixture image holds the
  vault TA (planned): the `optee`-tagged benchmarks then connect with
  `WithVaultGroup` and run every body, and a failed body fails them as it
  does on the fake. Until then the `Vault` bodies run only on the fake TEE.

Fixture figures come from that `optee`-tagged run, for the `Random` bodies
only. The fixture is OP-TEE on QEMU `virt`, emulated: its figures are
fixture figures and say nothing about any hardware. The SPEC's targets
(thousands of open/use/close operations per second, microseconds per
access) are for an i.MX 95, and no figure from one is recorded: the harness
has run only on the fake TEE and the fixture. The i.MX 95 figures are
planned: the same `optee`-tagged benchmarks, measured on an FRDM-IMX95
development board ([decision 6](architecture.md#arm-trustzone-decisions)).

### arm-trustzone module gates

`make lint-go`, `tidy-check`, `govulncheck`, `test-backend-modules` and
`cross-build` run in the module (`BACKEND_MODULES`); `make coverage` runs its
tests but does not measure its coverage.

## amd-sev-snp

The mechanism, errors and tests of the `backends/amdsev` backend. Its design,
scope and claim are in [architecture](architecture.md#amd-sev-snp).

### Detecting an SNP guest

`New` asks two kernel interfaces for an attestation report, in order, and the
first that returns one decides:

1. **`/dev/sev-guest`** (`CONFIG_SEV_GUEST`, Linux 5.19). The kernel registers
   the `sev-guest` platform device only when SNP is active in the guest, and
   the driver binds only then: it needs the secrets page and the VM platform
   communication keys (VMPCKs) that the AMD Secure Processor places in an SNP
   guest at launch, and that encrypt and authenticate each guest request. `New`
   opens the device read-write, as its ioctls require (the device is root-only
   by default), and issues `SNP_GET_REPORT` at VMPL 3, the least privileged of
   the guest's four VM Privilege Levels, with zero report data. The firmware's
   `MSG_REPORT_RSP` must carry status 0 and a report of 1184 bytes; `New` then
   closes the device.
2. **The configfs-tsm `sev_guest` provider** (`CONFIG_TSM_REPORTS`, Linux 6.7,
   `/sys/kernel/config/tsm/report`), tried when the device step fails. `New`
   creates a report entry, reads its `provider` attribute, which must be
   `sev_guest` (a TDX guest reads `tdx_guest` here and is refused), writes
   `privlevel` 3 and 64 zero bytes to `inblob`, reads the 1184-byte report
   from `outblob`, and removes the entry. A failed `mkdir`, whether configfs
   is missing or refuses (`ENOENT`, `EACCES`, `EPERM`), is a refusal, never a
   skip. Entries are root's as the kernel creates them.

**The guest policy.** Whichever interface returns the report, `New` reads its
64-bit `POLICY` field (offset `08h` of `ATTESTATION_REPORT`) and refuses when
the `DEBUG` bit, bit 19, is set. A device report with `DEBUG` set is final;
`New` does not try configfs-tsm after it.

### amd-sev-snp errors

Every refusal is a typed error from the module's own `errors.go`, in the shape
the root uses ([errors.go](../../errors.go)):

| Failure | Error |
|---|---|
| `/dev/sev-guest` cannot be opened: the host, a plain KVM guest, an SEV or SEV-ES guest without SNP (`ENOENT`), or a process the device refuses (`EACCES`) | `*GuestError{Path: "/dev/sev-guest", Op: "open", Cause}` matching `ErrSNPGuestUnavailable`; `Cause` the `*os.PathError` |
| `SNP_GET_REPORT` fails, or the firmware answers with a non-zero status or a report of the wrong size | `*GuestError{Op: "report", Cause}`; `Cause` the `*os.SyscallError`, or a `*ReportError` matching `ErrReportRefused` |
| The report's `POLICY` has `DEBUG` set, from either interface | `*GuestError{Op: "policy", Cause}`; `Cause` a `*PolicyError` matching `ErrDebugPolicy`, carrying the policy. From configfs-tsm it is the device step's `Next`, so test with `errors.Is`, not the first error's `Op` |
| configfs-tsm missing or refused (`mkdir`), its `provider` unreadable or not `sev_guest` (`provider`, `Cause` a `*ProviderError` matching `ErrWrongProvider`), a refused `privlevel` or `inblob` write, a failed `outblob` read (`outblob`, `Cause` the read's own error) or a report there that is not 1184 bytes (`outblob`, a `*ReportError`), or an entry it cannot remove (`rmdir`) | `*GuestError` with that `Op` and the configfs path; it is the device step's `Next` |
| Not Linux | `*GuestError{Op: "platform", Cause: errors.ErrUnsupported}` matching `ErrSNPGuestUnavailable` |
| A nil allocator | `enclave.ErrAllocatorNotConstructed` |
| The allocator's `Import` fails (budget, `mlock`, invalid spec) | the root's typed error, unchanged |
| The handle the allocator's `Import` returns lacks byte access or freezing; `Import` destroys it | `*enclave.CapabilityError{Backend: "sev-snp", Capability: enclave.CapabilityBytes}` |

Every `*GuestError` matches `ErrSNPGuestUnavailable`. It has `Is` and
`Unwrap`, which returns `Cause` and `Next`, so `errors.Is` also matches the
errno and the cause's own sentinel.

### amd-sev-snp test plan

The backend is proven inside a real SEV-SNP guest on an AMD EPYC host with
SEV-SNP (Zen 3 or later: EPYC 7003, Milan, or later; EPYC 7002, Rome, has SEV
and SEV-ES only). No simulator or emulated platform stands in for it. QEMU is
the VMM driving KVM on that CPU, never TCG. `make integration-test-amd-sev`
runs the plan; the SNP items need `snp` in `AMDSEV_GUESTS`, whose default is
`sev sev-es` ([running the suite](#running-the-amd-sev-snp-suite)). Unit tests need no
device: they cover every detection step and refusal, including a report with
the `DEBUG` policy bit from each interface, through a fake of the kernel
calls, and the error texts and unwrapping. `TestNewOnThisHost` runs `New` on
the real kernel and accepts either outcome.

**Hardware.** The BIOS enables SME, SEV-SNP and the IOMMU, and the host
kernel loads AMD Secure Processor firmware with SNP support; its version is
part of the TCB a report carries. The host is untrusted by design, and is
listed because the test fixture is one: Linux 6.11 or later with KVM's SNP
support, QEMU 9.1 or later with KVM (the `sev-snp-guest` object), and OVMF
built for SNP.

1. **Record the host.** Each run records the CPU family, model and stepping,
   the AMD Secure Processor firmware's SNP API version, the host kernel
   version (KVM with SNP support, `kvm_amd` `sev_snp=1`), and the QEMU and
   OVMF versions, in the job log.
2. **A fresh, pinned guest image per run.** The image's inputs are pinned by
   version and checksum: an OVMF build with SEV-SNP support (edk2
   `OvmfPkg/AmdSev`), a direct-boot guest kernel with `CONFIG_SEV_GUEST`,
   `CONFIG_TSM_REPORTS` and `CONFIG_AMD_MEM_ENCRYPT`, an initrd that carries
   the test binaries and runs them, and the kernel command line. QEMU boots it
   with the `sev-snp-guest` object and kernel hashes on, guest policy debug
   off, no migration agent. Each run boots a new guest and discards it.
3. **`backendtest` in the guest.** `backendtest.TestBackend` runs inside the
   SNP guest as root, with `BackendCapabilities` exactly `CapabilityConfine`
   and `CapabilityImport`. It passes, `ConfinesProcess()` is true and stable,
   and the same run as a non-root user gets the `open` refusal, with the
   configfs-tsm step's refusal as its `Next`, where both deny it.
4. **The host scan and its control.** In the SNP guest the test holds a fresh
   random needle in an enclave from the backend, and signals readiness by
   printing the needle's hex on the serial console. The scan looks for the raw
   bytes, not the hex. On the host, as
   root, a scan of the VMM process's memory (`/proc/<pid>/maps` and
   `/proc/<pid>/mem`, the scan `internal/memscan` does in-process) must not
   find the needle. The control boots the same image as a plain KVM guest,
   where the same scan must find it; a control that does not find it fails
   the job, because then the scan proves nothing.
5. **The refusal cases.** `New` returns `ErrSNPGuestUnavailable` with the
   step named, and claims nothing, on the host itself, in a plain KVM guest,
   in an SEV guest and in an SEV-ES guest booted from the same image.

### Running the amd-sev-snp suite

The suite is `backends/amdsev/integration`, in the `backends/amdsev` module
behind the `amdsev` build tag. No target of the root module builds it;
`make test-backend-modules` compiles and vets it (the `kittest` package) and
never runs a test that needs the hardware.
`make integration-test-amd-sev` runs it through `scripts/amd-sev-snp/run.sh`
on the host. `AMDSEV_GUESTS` lists the encrypted guests to boot, from `sev`,
`sev-es` and `snp` (default `sev sev-es`); the plain KVM control always boots
beside them. The hardware host provides SEV and SEV-ES, so the job runs the
refusal cases (item 5) and the host scan in those guests; the SEV-SNP tests
(items 3 and 4 in an SNP guest) run where SNP is available, with `snp`
listed. A host that cannot run a listed mode fails the run naming what is
missing.

The workflow `.github/workflows/amd-sev.yml` has two hardware jobs. The
`amd-sev` job runs the target for `sev sev-es` on the self-hosted runner
labelled `amd-sev`, and starts only while the repository variable
`AMD_SEV_RUNNER` is `online`. That host has SEV and SEV-ES and no SEV-SNP,
and the job runs no SNP step.

The `amd-sev-snp` job runs the target with `AMDSEV_GUESTS=snp`, the SNP guest
and its plain KVM control, on the self-hosted runner labelled `amd-sev-snp`.
It starts only while the repository variable `AMD_SEV_SNP_RUNNER` is
`online`. After it records the host, a check fails the job, with an error
annotation, unless `kvm_amd` reports `sev_snp` as `Y` or `1`: a green run of
it is an SNP run.

Two more jobs, on hosted runners, carry the cloud acceptance.
`amd-sev-snp-cloud-config` runs `scripts/amd-sev-snp/cloud-config.sh`, which
reads the repository variables `AMD_SEV_CLOUD_ACCOUNT` and
`AMD_SEV_CLOUD_COST_CEILING` and decides whether `amd-sev-snp-cloud` runs:

| Variables set | Outcome |
|---|---|
| Neither | `amd-sev-snp-cloud` is skipped; a notice and the job summary say that the cloud acceptance did not run |
| One | `amd-sev-snp-cloud-config` fails, naming the missing variable |
| Both | `amd-sev-snp-cloud` runs `make integration-test-amd-sev-cloud`, which today fails because no provider is supported |

The test entry for a provider's guest is `TestAmdSev_CloudGuestConformance`.
No job runs it yet.

**Acceptance.** The [SPEC row](../SPEC.md#features) names three
acceptances. Hardware acceptance, SEV and SEV-ES, is what the `amd-sev` job
checks: the refusal cases (item 5) on the host and in an SEV and an SEV-ES
guest, and the host scan of item 4 in those guests, where the needle must not
be found, with the plain KVM control, where it must be. Hardware acceptance,
SEV-SNP, is the gated `amd-sev-snp` job: items 3 and 4 inside an SNP guest,
with the plain KVM control. It runs once an SEV-SNP host is registered as that
runner and the variable is set. Cloud acceptance is `backendtest.TestBackend`
inside a provider's SEV-SNP guest, in a separately named job that runs only
when an account and a cost ceiling are configured; with none configured it
skips and says so, and neither fails nor passes. That job is
`amd-sev-snp-cloud`; its acceptance is still open. There is no fixture
acceptance: the backend returns no evidence.

### amd-sev-snp references

- [AMD SEV-SNP firmware ABI specification](https://www.amd.com/en/developer/sev.html)
  (AMD publication 56860, revision 1.58, pinned in the
  [reference index](../reference/README.md#amd-sev-snp)): the guest messages,
  `MSG_REPORT_RSP`, the `ATTESTATION_REPORT` and its `POLICY` field, the
  guest policy's `DEBUG` bit and the `SEV_STATUS` MSR.
- Linux `include/uapi/linux/sev-guest.h`
  ([copy](../reference/linux-uapi-sev-guest.h)): `SNP_GET_REPORT` and its
  request and response structs.
- Linux `Documentation/virt/coco/sev-guest.rst`
  ([The Definitive SEV Guest API Documentation](https://docs.kernel.org/virt/coco/sev-guest.html)):
  `/dev/sev-guest`.
- Linux `Documentation/ABI/testing/configfs-tsm`: the configfs-tsm report
  interface and its `provider`, `privlevel`, `inblob` and `outblob`
  attributes.
- [AMD Memory Encryption](https://docs.kernel.org/arch/x86/amd-memory-encryption.html),
  the kernel's guide to SME, SEV and SNP.

## intel-tdx

The mechanism, errors and tests of the `backends/inteltdx` backend. Its
design, scope and claim are in [architecture](architecture.md#intel-tdx).

**Files:** `doc.go`, `backend.go` (the backend, its handles and capabilities),
`detect.go` (the detection steps and the attributes check, over the kernel
calls below), `detect_linux.go` (the device and the ioctl), `detect_other.go`
(the stub off Linux), `errors.go`, `README.md`, and unit tests beside them.
`newBackend(a, guestOS)` does the work. `guestOS` is a struct of functions,
the kernel calls detection makes (open the device, issue the report ioctl,
close the device), as in `backends/amdsev`; `New` passes the real ones, and
unit tests pass fakes, so every step and refusal is covered without a device.
The hardware suite, `backends/inteltdx/integration` behind the build tag
`inteltdx`, is planned.

### Detecting a TD

The interface is the Linux TDX guest driver's user API,
`include/uapi/linux/tdx-guest.h`
([copy](../reference/linux-uapi-tdx-guest.h)):

1. **Open `/dev/tdx_guest`** (`CONFIG_TDX_GUEST_DRIVER`, Linux 6.2) read-write.
   The kernel registers the device only when it runs as a TD; on the host, in
   a plain KVM guest and in an AMD guest the open fails (`ENOENT`). The device
   is root-only by default, and a process it refuses gets `EACCES`.
2. **Issue `TDX_CMD_GET_REPORT0`** (`_IOWR('T', 1, struct tdx_report_req)`)
   with a `struct tdx_report_req` whose `reportdata` is `TDX_REPORTDATA_LEN`
   (64) zero bytes. The kernel runs `TDCALL[TDG.MR.REPORT]` and fills
   `tdreport` with the `TDX_REPORT_LEN` (1024) byte TDREPORT. The ioctl returns
   0 on success and `EIO` when the TDCALL fails. `New` then closes the device.
3. **Check the report type.** `New` refuses a TDREPORT whose
   `REPORTMACSTRUCT.REPORTTYPE.TYPE`, byte 0 of the report, is not `0x81`
   (TDX; `0x00` is SGX and every other value is reserved). `SUBTYPE` and
   `VERSION` are not checked, so a module that raises `VERSION` is accepted.
4. **Check the attributes.** `New` reads the TD's `ATTRIBUTES` field from the
   TDREPORT's `TDINFO` and refuses when its `DEBUG` bit is set.

The copied header defines the ioctl and the request struct but not the
TDREPORT's layout, which the Intel TDX module defines
([excerpt](../reference/intel-tdx-module-tdreport.h), pinned at the module's
source release `TDX_MODULE_2.0.20` in the
[reference index](../reference/README.md#intel-tdx-module)). The TDREPORT is
`REPORTMACSTRUCT` (256 bytes), `TEE_TCB_INFO` (239 bytes), 17 reserved bytes
and `TDINFO_STRUCT` (512 bytes), packed. `TDINFO.ATTRIBUTES` is the first
field of `TDINFO_STRUCT`: the 64-bit little-endian value at byte offset 512 of
the TDREPORT, bytes 512 to 519. Its bit 0 is `DEBUG`.

### intel-tdx errors

Every refusal is a typed error from the module's own `errors.go`, in the shape
the root uses ([errors.go](../../errors.go)):

| Failure | Error |
|---|---|
| `/dev/tdx_guest` cannot be opened: the host, a plain KVM guest, an AMD guest (`ENOENT`), or a process the device refuses (`EACCES`) | `*GuestError{Op: "open", Path: "/dev/tdx_guest", Cause}` matching `ErrTDXGuestUnavailable`; `Cause` the `*os.PathError` |
| `TDX_CMD_GET_REPORT0` fails (`EIO` from the TDCALL, or another errno) | `*GuestError{Op: "report", Path: "/dev/tdx_guest", Cause}`; `Cause` the `*os.SyscallError` |
| The TDREPORT's `REPORTTYPE.TYPE` is not `0x81` (TDX) | `*GuestError{Op: "reporttype", Cause}` matching `ErrTDXGuestUnavailable`; `Cause` a `*ReportTypeError` carrying the `TYPE` byte |
| The TDREPORT's `TDINFO.ATTRIBUTES` has `DEBUG` set | `*GuestError{Op: "attributes", Cause}`; `Cause` an `*AttributesError` matching `ErrDebugTD`, carrying the attributes |
| Not Linux | `*GuestError{Op: "platform", Cause: errors.ErrUnsupported}` matching `ErrTDXGuestUnavailable` |
| A nil allocator | `enclave.ErrAllocatorNotConstructed` |
| The allocator's `Import` fails (budget, `mlock`, invalid spec) | the root's typed error, unchanged |
| The handle the allocator's `Import` returns lacks byte access or freezing; `Import` destroys it | `*enclave.CapabilityError{Backend: "tdx", Capability: enclave.CapabilityBytes}` |

Every `*GuestError` names the refused step in `Op` and matches
`ErrTDXGuestUnavailable`. It has `Is` and `Unwrap`, which returns `Cause`, so
`errors.Is` also matches the errno and the cause's own sentinel.

### intel-tdx test plan

The backend is proven inside a real TD on an Intel Xeon with TDX. No simulator
or emulated platform stands in for it, and QEMU drives KVM on that CPU, never
TCG. Unit tests cover only what touches no device: every detection step and
refusal, including a TDREPORT with `DEBUG` set and one whose report type is not
TDX, through a fake `guestOS`, and the error texts and unwrapping. They run in
`make test-backend-modules` and need no hardware.

**Fixture acceptance.** These unit tests cover the row's fixture acceptance as
far as it can be covered without a trust domain. A test that needs a report
builds the 1024-byte TDREPORT in code (`fakeGuest`) and hands it to the backend
through the `guestOS` seam:

| Test | What it shows |
|---|---|
| `TestLayoutMatchesTheReference` | The offsets, the TDX type value, the `DEBUG` bit and the request size the code uses equal the values written in the test from the reference headers |
| `TestDetectAcceptsTD` | A TDX report with `DEBUG` clear is accepted |
| `TestDetectRefusesDebugTD` | A report with `DEBUG` set is refused at the `attributes` step with `ErrDebugTD` |
| `TestDetectRefusesNonTDXReportType` | A report whose type is not TDX is refused at the `reporttype` step |
| `TestDetectRefuses` | A device that does not open, or a report call that fails, is refused at its own step |
| `TestNewRefusesOutsideTD` | Construction refuses with `ErrTDXGuestUnavailable` when the device does not open, the report call fails, or `DEBUG` is set |
| `TestHostOSDeviceAbsent` | The real Linux calls refuse at the `open` step when the device is absent |
| `TestNewOnThisHost` | `New` on the machine the tests run on either refuses with `ErrTDXGuestUnavailable` or returns a backend that confines; the test does not check which of the two the machine calls for |

The reports are built, not captured: no report recorded inside a trust domain
is in the tree. The tests and the code share one reading of the layout, the
copied headers in [the reference index](../reference/README.md), so they do not
show that a real TD reports what the headers say. The recorded samples the
fixture acceptance asks for are still missing; they are recorded with the first
run inside a provider's TDX guest.

The hardware suite is planned. It follows the
[amd-sev-snp test plan](#amd-sev-snp-test-plan):

1. **Record the host:** the CPU family, model and stepping, the TDX module
   version, the host kernel version (KVM with TDX), and the QEMU and TDVF
   (OVMF with TDX support) versions, in the job log.
2. **A fresh, pinned guest image per run:** a TDVF build, a direct-boot guest
   kernel with `CONFIG_INTEL_TDX_GUEST` and `CONFIG_TDX_GUEST_DRIVER`, an
   initrd that carries the test binaries and runs them, and the kernel command
   line, each pinned by version and checksum. QEMU boots it as a TD with debug
   off. Each run boots a new TD and discards it.
3. **`backendtest` in the TD.** `backendtest.TestBackend` runs inside the TD as
   root, with `BackendCapabilities` exactly `CapabilityConfine` and
   `CapabilityImport`. It passes, `ConfinesProcess()` is true and stable, and
   the same run as a non-root user gets the `open` refusal.
4. **The host scan and its control.** In the TD the test holds a fresh random
   needle in an enclave from the backend; on the host, as root, the host scan
   of the VMM process's memory must not find it. The control boots the same
   image as a plain KVM guest, where the same scan must find it. The scan is
   the `integration/hostscan` package of the released `backends/amdsev`
   module, imported by test code only.
5. **The refusal cases.** `New` returns `ErrTDXGuestUnavailable` with the step
   named, and claims nothing, on the host, in a plain KVM guest, and in a TD
   launched with `DEBUG` set.

**Hardware.** A 5th Gen Xeon Scalable or Xeon 6 CPU, with TME-MK and TDX on in
the BIOS and the TDX module loaded; a host kernel with KVM TDX support (Linux
6.16 or later); and a QEMU that launches TDs. No quoting service is needed.
The hardware suite waits for a host with Intel TDX; until then the unit tests
run.

**Acceptance.** The [SPEC row](../SPEC.md#features) names three
acceptances. Fixture acceptance: guest detection and the debug-policy refusal
pass against recorded trust-domain samples, and construction outside a TD
refuses with the typed error. What covers it today, and what is still
missing, is under **Fixture acceptance** above.
Hardware acceptance: `backendtest` passes inside a TD with debugging off on a
host of the project's own, and construction refuses in a debuggable TD; it
waits for a TDX host, and `backendtest` has not run inside a TD. Cloud
acceptance: the same inside a provider's TDX guest, in a separately named job
that runs only when an account and a cost ceiling are configured; with none
configured it skips and says so, and neither fails nor passes. No workflow
runs either hardware or cloud job yet.

### intel-tdx references

- Linux `include/uapi/linux/tdx-guest.h`
  ([copy](../reference/linux-uapi-tdx-guest.h), pinned in the
  [reference index](../reference/README.md)): `TDX_CMD_GET_REPORT0`,
  `struct tdx_report_req`, `TDX_REPORTDATA_LEN` and `TDX_REPORT_LEN`.
- Linux `Documentation/virt/coco/tdx-guest.rst`
  ([TDX guest API](https://docs.kernel.org/virt/coco/tdx-guest.html)):
  `/dev/tdx_guest`; [Intel TDX guest support](https://docs.kernel.org/arch/x86/tdx.html).
- Intel TDX module source release `TDX_MODULE_2.0.20`, `include/tdx_api_defs.h`
  ([excerpt](../reference/intel-tdx-module-tdreport.h), pinned in the
  [reference index](../reference/README.md#intel-tdx-module)): the TDREPORT,
  `TDINFO`, `ATTRIBUTES` and its `DEBUG` bit.

## Observability

`BackendNames()` reports what is registered; log it at startup next to
`HardenProcess`'s report. A handle's `Backend().Name()` says where its material
is held.
