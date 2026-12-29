# go-enclave documentation

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

What go-enclave is and every feature it has: [SPEC](SPEC.md). What is done
and what comes next: [ROADMAP](../ROADMAP.md). The generated API reference is
on [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave).

Most features have one folder with four pages: `user.md` (task-oriented usage),
`api.md` (the Go API), `architecture.md` (design, boundaries, rejected
alternatives) and `engineering.md` (exported surface, invariants, errors,
tests). `keyprotector-providers`, `arm-trustzone`, `confiner-sev-snp` and
`confiner-tdx` have no folder of their own: the `sealing` and `backends`
folders describe them. There is no CLI: this is a library
([interfaces](SPEC.md#interfaces)).

Platforms: tests run on Linux only. Every other platform is build-only: no
test runs on it. `make cross-build` compiles every module and links its test
binaries for each target in `CROSS_TARGETS`; iOS is not one of them
([test status](memory-enclave/engineering.md#test-status)).

## Features

| Feature | Pages | What it covers |
|---|---|---|
| memory-enclave | [user](memory-enclave/user.md) · [api](memory-enclave/api.md) · [architecture](memory-enclave/architecture.md) · [engineering](memory-enclave/engineering.md) | The memory enclave, held as a `ByteAccess`: constructors, borrowing, `Freeze` through `As`, `Destroy` and canary corruption, guard pages and canary, platform and core-dump matrix |
| locked-memory-budget | [user](locked-memory-budget/user.md) · [api](locked-memory-budget/api.md) · [architecture](locked-memory-budget/architecture.md) · [engineering](locked-memory-budget/engineering.md) | `Allocator`, `RLIMIT_MEMLOCK` discovery, retuning, the process allocator, refunds for failed constructions |
| sealing | [user](sealing/user.md) · [api](sealing/api.md) · [architecture](sealing/architecture.md) · [engineering](sealing/engineering.md) | `Sealed`, `Sealer` modes, the AEAD and KEK derivation (`WithAEAD`, `WithKEKDerivation`, `Sealed.Parameters`), the `KeyProtector`/`RootUnsealer` seam, contexts, `Openable`, FIPS, the key-schedule heap exposure and its erasure under `runtime/secret` |
| keyprotector-providers | [TPM provider](sealing/architecture.md#tpm-provider) | The TPM 2.0 provider (`backends/tpm`) as shipped, now to move to go-xkms ([key-operation API removal](SPEC.md#key-operation-api-removal)). Installing a hardware provider: [sealing user guide](sealing/user.md#install-a-hardware-provider) |
| shutdown-sweep | [user](shutdown-sweep/user.md) · [api](shutdown-sweep/api.md) · [architecture](shutdown-sweep/architecture.md) · [engineering](shutdown-sweep/engineering.md) | `WipeAll(ctx)`: admission, waiting for borrows, termination, the count and `SweepError` |
| provider-conformance | [user](provider-conformance/user.md) · [api](provider-conformance/api.md) · [architecture](provider-conformance/architecture.md) · [engineering](provider-conformance/engineering.md) | `providertest.TestProvider(ctx, cfg)` for `KeyProtector` and `RootUnsealer` authors |
| backends | [user](backends/user.md) · [api](backends/api.md) · [architecture](backends/architecture.md) · [engineering](backends/engineering.md) | The backend seam: `Handle`, `Backend`, capabilities, the named registry, `As`, the sealing wiring (`WithBackend`, `OpenIn`, `SealFrom`) |
| backend-conformance | [user](backend-conformance/user.md) · [api](backend-conformance/api.md) · [architecture](backend-conformance/architecture.md) · [engineering](backend-conformance/engineering.md) | `backendtest`: the conformance suite for `Backend` and `Handle` authors |
| public-surface-stability | [user](public-surface-stability/user.md) · [api](public-surface-stability/api.md) · [architecture](public-surface-stability/architecture.md) · [engineering](public-surface-stability/engineering.md) | Every public surface and its version, the rules before and from the platform's production release of version 1, and the three guards; `SURFACE_FREEZE` arms the exported-API diff |
| backend-detection | [user](backend-detection/user.md) · [api](backend-detection/api.md) · [architecture](backend-detection/architecture.md) · [engineering](backend-detection/engineering.md) | `Detect(ctx)`: the `Prober` rank and probe, selecting the most secure usable registered backend with locked memory as the floor, and why each other was passed over |
| linux-secretmem | [user](linux-secretmem/user.md) · [api](linux-secretmem/api.md) · [architecture](linux-secretmem/architecture.md) · [engineering](linux-secretmem/engineering.md) | `NewSecretMemory`: a Linux-only backend of rank 1 on `memfd_secret(2)` memory, out of the kernel direct map; what it adds over the memory enclave, kernel requirements, its probe and failure modes. Also covers open-in-secretmem |
| arm-trustzone | [design](backends/architecture.md#arm-trustzone) · [user](backends/user.md#arm-trustzone) · [engineering](backends/engineering.md#arm-trustzone) | The backend over OP-TEE in the nested module `backends/armtrustzone`, one of the hardware backends beside `backends/amdsev` and `backends/inteltdx`, and its `KeyProtector` (to move to go-xkms). `Random` allocates normal-world pages (`enclave.NewMemorySized`) and fills them from the trusted application, so those bytes stay readable by the normal-world process and kernel. Connected with `WithVaultGroup`, its `VaultBackend` is an `Importer` whose `Import` stores material in the vault trusted application's secure-world RAM. That path is on `main`, not in a released `backends/armtrustzone`, and has run only against a fake TEE |
| confiner-sev-snp | [design](backends/architecture.md#amd-sev-snp) | In progress: the nested module `backends/amdsev`, a backend claiming `Confiner` for a process inside an AMD SEV-SNP guest, with the root's locked-memory enclaves as its handles; how it detects SNP from userspace, its error contract and its hardware test plan |
| confiner-tdx | [design](backends/architecture.md#intel-tdx) | In progress: the nested module `backends/inteltdx`, a backend claiming `Confiner` for a process inside an Intel TDX trust domain with debugging off, with the root's locked-memory enclaves as its handles; how it detects a trust domain from userspace (`TDX_CMD_GET_REPORT0`, no quote), its error contract and its hardware test plan |

### Nested modules

Each is its own Go module and requires the root module, never the reverse.

| Module | Docs |
|---|---|
| `github.com/jeremyhahn/go-enclave/backends/tpm` | [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave/backends/tpm), [TPM provider](sealing/api.md#tpm-provider-backendstpm) |
| `github.com/jeremyhahn/go-enclave/backends/armtrustzone` | [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave/backends/armtrustzone), [arm-trustzone design](backends/architecture.md#arm-trustzone) |
| `github.com/jeremyhahn/go-enclave/backends/amdsev` | [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave/backends/amdsev), [AMD SEV-SNP design](backends/architecture.md#amd-sev-snp) |
| `github.com/jeremyhahn/go-enclave/backends/inteltdx` | [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave/backends/inteltdx), [Intel TDX design](backends/architecture.md#intel-tdx) |

### Project

| Page | What it covers |
|---|---|
| [build and release](build-and-release/engineering.md) | How a change is built and gated, how a signed release is cut, verified and published, and when a green push to `main` is tagged and published as an `-alpha` pre-release |
| [integration coverage](../test/integration/COVERAGE.md) | Which integration test covers which feature |
| [reference](reference/README.md) | The standards the code implements, copied and indexed by implementing symbol |

## Where go-enclave sits

go-enclave imports no other project of this stack. It is a library only: it
has no binary, no daemon and no network interface, so it always runs inside
its consumer's process, and its protection covers that process only.

An arrow means "imports":

```mermaid
flowchart TB
    tp["go-trusted-platform"] --> qb["go-quicbaas"]
    tp --> luks["go-luks2"]
    qb --> xk["go-xkms"]
    qb --> qr["go-qrdb"]
    xk --> qr
    xk --> luks
    qr --> raft["go-quicraft"]
    qb --> enc["go-enclave"]
    xk --> enc
    qr --> enc
    raft --> enc
    luks --> enc
    be["backends/: tpm, armtrustzone, amdsev, inteltdx<br/>(separate modules)"] --> enc
```

go-trusted-platform uses go-enclave only through the projects it imports.

## Upgrading

This is the only place migration guidance is written; each feature's `user.md`
and `api.md` link here. The module is pre-1.0: a breaking change lands in a
MINOR bump, and its [CHANGELOG.md](../CHANGELOG.md) entry is marked
**BREAKING** and links here. Upgrade one release at a time. Each section
describes its release under the names that release shipped. Steps for changes
not yet released go under `### Unreleased (from <previous version>)`; the
release commit stamps that heading with the version it releases, and a release
with a breaking change and no section of its own is refused.

### Unreleased (from v0.13.0-alpha)

The root module's changes below are in `v0.13.1-alpha` and every later
pre-release tag. The backend modules have no tag after `v0.13.0-alpha`, so
their changes are on `main` only.

- **Build with Go 1.27.5 or later.** The `go` line of `go.mod` is `1.27.5`
  (was `1.27.4`), for CVE-2026-97044, CVE-2026-97048, CVE-2026-97049,
  CVE-2026-97050 and CVE-2026-97053 in the go1.27.4 standard library, and
  [README.md](../README.md#install) states the same minimum. The nested
  backend modules carry the same line.
- `NewMemory`, `Allocator.New` and `Allocator.Import` return
  `ErrSourceReadOnly` for a read-only source, such as a read-only mapping,
  and leave the source unwiped; so does linux-secretmem's `Import` from
  `v0.13.14-alpha`. Pass a writable copy.
- The backend modules on `main` require the root at `v0.13.14-alpha`, and
  their `Import` refuses a read-only source with `ErrSourceReadOnly` and
  leaves it as it was.
- `WithBytes(nil)` on a destroyed enclave returns `ErrEnclaveDestroyed`, was
  `ErrNilFunc`. Match the error with `errors.Is`.
- **Nothing to change** for the envelope: every new seal writes envelope
  [version 3](sealing/engineering.md#envelope-version). No `Sealed` outlives
  the process that sealed it, so no older release ever sees one.
- `armtrustzone.Connect` takes options. A call compiles unchanged; a variable
  or parameter of its old function type does not, so give it the new type or
  wrap the call in a function literal.
- `providertest.TestProvider` fails a provider whose `Unprotect` modifies the
  protected blob it is given. Leave the caller's blob as it was passed.

### v0.13.0-alpha (from v0.12)

No exported name or signature changes. One sealing behavior changes for Go
callers: `Sealer.SealFrom` and `NewSealedFrom` refuse, with `ErrEmptyEnclave`,
a source whose `WithBytes` lends an empty view or never calls its function.
Before, they returned a `Sealed` that could not be opened. A caller that seals
from such a source handles the error; any other caller has nothing to change.

Two conformance behaviors change, and a provider or backend author should
re-run its suite:

- `providertest.TestProvider`'s residue sweep also searches for each half of
  a recovered key, so a provider that keeps the first or the last 16 bytes
  past `Unprotect` is now reported where it passed under v0.12. Wipe the
  whole key, not a prefix. The sweep also lists the mappings again, up to
  three times, when the runtime unmaps one mid-read, so such a run is no
  longer reported not measured.
- A `providertest.FindingsError` with no findings renders
  `providertest: no findings`, was an empty message. Match it with
  `errors.As`, not by its text.

#### Backend modules

This is the first tag of each backend module: `tpm` and `armtrustzone`, and
the new `amdsev` and `inteltdx`. Each has its own `go.mod` and requires the
root at `v0.13.0-alpha` or later and Go 1.27.4. The root module requires none
of them, so a caller that wants one requires it by its own module path.

| Module | What it gives | Docs |
|---|---|---|
| `github.com/jeremyhahn/go-enclave/backends/amdsev` | a backend claiming `Confiner` inside an AMD SEV-SNP guest (`amdsev.New`), refusing with a typed error elsewhere | [AMD SEV-SNP design](backends/architecture.md#amd-sev-snp) |
| `github.com/jeremyhahn/go-enclave/backends/inteltdx` | a backend claiming `Confiner` inside an Intel TDX trust domain with debugging off (`inteltdx.New`), refusing with a typed error elsewhere | [Intel TDX design](backends/architecture.md#intel-tdx) |

A caller that uses none of them has nothing to change: the root module's
dependencies are still `golang.org/x/sys` alone.

### v0.12.0-alpha (from v0.11)

#### Key-operation API removal (planned)

**Nothing to change yet.** The key-operation API is to be removed from
go-enclave: the hardware `KeyProtector` providers (`backends/tpm` and
`(*armtrustzone.Backend).KeyProtector`) and attestation (`Attester`,
`Evidence`). Keys, key operations and attestation belong to
[go-xkms](https://github.com/jeremyhahn/go-xkms), and callers of these APIs
move there ([SPEC scope](SPEC.md#scope)). This release changes no code; the
release that removes each API adds its migration steps here.

#### i.MX EdgeLock backend module moved to go-xkms

**A caller of `backends/imxele` moves to go-xkms.** The nested module
`github.com/jeremyhahn/go-enclave/backends/imxele` is removed from this
repository: the i.MX 95 EdgeLock Enclave holds keys only, so it moved to
[go-xkms](https://github.com/jeremyhahn/go-xkms) ([SPEC scope](SPEC.md#scope)).
On the i.MX 95, go-enclave's backend is `backends/armtrustzone`
(TrustZone/OP-TEE). Its `Random` handles are normal-world memory, readable by
the process and kernel. On `main`, a backend connected with `WithVaultGroup`
can also [keep items in the vault](backends/user.md#keep-items-in-the-vault):
`VaultBackend.Import` stores material in the secure-world RAM of
trusted-firmware's vault trusted application, and each use reads it into a
locked normal-world buffer that is destroyed afterwards. That path has run
only against a fake TEE, and the module's `v0.13.0-alpha` tag does not have it.

#### Go version

**Build with Go 1.27.4 or later** (was 1.27.3), for GO-2026-6859 in the
go1.27.3 standard library: the `go` line of `go.mod` is `1.27.4`.

#### Sealed envelope version 2

**Nothing to change.** Every new seal writes envelope
[version 2](sealing/engineering.md#envelope-version), which binds the version
byte into the AAD; a contract v1 envelope (version 0) still opens unchanged,
and nothing rewrites one. An envelope of any other version is refused with the
new `ErrUnknownSealedVersion` before any key is touched or anything is
decrypted.

A version 2 envelope never reaches an older release. A `Sealed` exists only in
the memory of the process that sealed it: there is no serialized form and no
constructor for sealed bytes, and a `Sealed` opens only through the `Sealer`
that sealed it ([configuration and
persistence](sealing/engineering.md#configuration-and-persistence)). A
deployment that runs this release beside v0.11 therefore needs no upgrade
order: no process can hand its envelopes to another, whatever the release.

#### Backend modules

Two backends ship as nested modules of this repository at this release, each
with its own `go.mod`: `tpm` and `armtrustzone`. The root module requires
neither, so a caller that wants one requires it by its own module path. The
first tag of each backend module is `v0.13.0-alpha`
([v0.13.0-alpha](#v0130-alpha-from-v012)).

| Module | What it gives | Docs |
|---|---|---|
| `github.com/jeremyhahn/go-enclave/backends/armtrustzone` | the `arm-trustzone` backend over OP-TEE (`Connect`, `Connector`), and a TrustZone `KeyProtector` from `(*Backend).KeyProtector()` | [backends](backends/user.md#arm-trustzone) |
| `github.com/jeremyhahn/go-enclave/backends/tpm` | a TPM 2.0 `enclave.KeyProtector` for Linux, `tpm.Open("")` on `/dev/tpmrm0` | [install a hardware provider](sealing/user.md#install-a-hardware-provider) |

A caller that uses neither has nothing to change: the root module's
dependencies are still `golang.org/x/sys` alone.

### v0.11.1-alpha (from v0.11.0)

**Nothing to change.** The tag is on the v0.11.0-alpha release commit, so
the root module's code is that of v0.11.0-alpha. The nested `arm-trustzone`
and `tpm` modules in the v0.12.0-alpha tree require the root at this tag;
their first tags require `v0.13.0-alpha`.

### v0.11.0-alpha (from v0.10)

**Nothing to change.** Every caller-visible change is an addition:

- `enclave.NewSecretMemory(a)`, the linux-secretmem backend of rank 1 on
  `memfd_secret(2)` memory. Nothing registers it on import; `main` does
  ([linux-secretmem](linux-secretmem/user.md)).
- `Sealed.OpenIn` into that backend decrypts straight into its pages. A
  refused `memfd_secret` is an `ErrOpenFailed` carrying the
  `*MemfdSecretError` (`ErrMemfdSecretUnavailable`), with no fallback to
  locked memory. `OpenIn` into every other backend is as before.
- `backendtest` gains `ErrNoEndpoint` and `EndpointError`, and
  `ErrNoRegistration` and `RegistrationError`, for a harness to report a
  missing endpoint or registration.

### v0.10.0-alpha (from v0.9)

**Build with Go 1.27.3 or later**, for GO-2026-6809 (crypto/x509). Nothing
else changes for Go callers: every other entry of the release is CI, tooling,
documentation or a `providertest` fix that makes a nondeterministic root
fail on "DIFFERENT roots" rather than on unwritten bytes.

### v0.9.0-alpha (from v0.8.0-alpha)

#### Renames

The package name already says "enclave", so the types drop the suffix. There
are no deprecated aliases; rename with a search and replace.

| v0.8 | v0.9 |
|---|---|
| `MemoryEnclave` | none: hold `ByteAccess` ([below](#constructors-return-interfaces)) |
| `NewMemoryEnclave`, `NewMemoryEnclaveCopy`, `NewMemoryEnclaveSized` | `NewMemory`, `NewMemoryCopy`, `NewMemorySized` |
| `SealedEnclave` | `Sealed` |
| `(*SealedEnclave).OpenWith(ctx, a)` | `Sealed.OpenIn(ctx, a)` |
| `providertest.AbortedError.Err` | `providertest.AbortedError.Cause` |

#### Constructors return interfaces

Every constructor hands out an interface, never a pointer to a concrete type.
`Allocator` and `SoftwareProvider` keep their names, and `SealedEnclave`
becomes `Sealed`; all three are now interfaces, and their implementations are
internal.

| Function (v0.9 name) | v0.8 returned | v0.9 returns |
|---|---|---|
| `NewMemory`, `NewMemoryCopy`, `NewMemorySized` | `*MemoryEnclave` | `ByteAccess` |
| `NewSealed`, `Sealer.Seal` | `*SealedEnclave` | `Sealed` |
| `NewSealedFrom`, `Sealer.SealFrom` | none: new in v0.9 | `Sealed` |
| `Sealed.Open` | `*MemoryEnclave` | `ByteAccess` |
| `NewAllocator`, `NewAllocatorWithinRLimit`, `ProcessAllocator` | `*Allocator` | `Allocator` |
| `Allocator.New`, `Allocator.NewSized` | `*MemoryEnclave` | `ByteAccess` |
| `NewSoftwareProvider` | `*SoftwareProvider` | `SoftwareProvider` |

`SetAllocator` and `Allocator.TransferTo` take an `Allocator`. Replace
`*enclave.SealedEnclave` with `enclave.Sealed`, `*enclave.Allocator` and
`*enclave.SoftwareProvider` with the interface name, and
`*enclave.MemoryEnclave` with `enclave.ByteAccess`. A failed call returns a nil interface, so `x == nil`
checks are unchanged.

- **`enclave.MemoryEnclave` is gone.** The type behind a memory enclave is internal;
  hold the `ByteAccess` its constructors, `Sealed.Open` and `Allocator.New`
  return, and use `As` for `Freeze`, below. A nil or zero enclave can no
  longer be declared.
- **Freeze through `Freezer`.** `ByteAccess` has no `Freeze`; reach it with
  `As`:

  ```go
  // v0.8
  err := e.Freeze()

  // v0.9
  var f enclave.Freezer
  if !enclave.As(e, &f) { return errors.New("not freezable") }
  err := f.Freeze()
  ```

- **`String` and `GoString` are not interface methods.** Printing with `%v`,
  `%s` or `%#v` is still redacted; replace a direct `s.String()` call on a
  `Sealed` with `fmt.Sprint(s)`.
- **Only this package's `Allocator` is accepted.** `SetAllocator` and
  `TransferTo` refuse another implementation (a wrapper or a test fake) with
  `ErrAllocatorNotConstructed`; nil is still `ErrNilAllocator` and
  `ErrInvalidTransfer`. A nil `Allocator` given to `Sealed.OpenIn` is a nil
  `Backend` and returns `ErrInvalidBackend`, was `ErrNilAllocator`.
- **`Sealer` is an interface.** `*enclave.Sealer` becomes `enclave.Sealer`:
  `NewSealer` returns it and `SetSealer` takes it. Callers drop the `*`, and
  nothing else changes. `SetSealer` refuses another implementation with
  `ErrSealerNotConstructed` and a typed-nil one with `ErrNilSealer`; with no
  zero `Sealer` to declare, `Seal` and `SealFrom` no longer return
  `ErrSealerNotConstructed` or `ErrNilSealer`.
- **Zero values and nil receivers are gone.** No caller can declare a zero
  `Sealed`, `Allocator` or `SoftwareProvider` any more, so
  `ErrProviderNotConstructed` and a zero `Allocator{}`'s
  `ErrAllocatorNotConstructed` no longer reach callers. Calling a method on a
  nil interface panics, as for any Go interface.

#### Memory enclave

**Importing the package no longer lowers `RLIMIT_CORE`; `HardenProcess` does.**
A library changing a process-wide limit at import was the binary's
decision taken without it. Until `HardenProcess` runs, `CoreDumpsDisabled`
returns `ErrCoreDumpLimitNotApplied`, so code that required it to be `nil`
must call `HardenProcess` first:

```go
// v0.8: importing lowered the limit
if err := enclave.CoreDumpsDisabled(); err != nil { return err }

// v0.9
if _, err := enclave.HardenProcess(); err != nil { return err }
if err := enclave.CoreDumpsDisabled(); err != nil { return err }
```

`HardenProcess` now lowers the limit everywhere but Windows (it returned
`ErrProcessHardeningUnsupported` off Linux) and also marks the process
non-dumpable on Linux, as before; `ProcessHardening.CoreDumpsDisabled` reports
the new step, and its failure is a `*ProcessHardeningError` whose `Cause` is a
`*CoreDumpLimitError` (`ErrCoreDumpLimitFailed`). A binary that wants only the
core limit, not the non-dumpable flag, must now weigh both.

**`Destroy` of a writable enclave whose `mprotect` is refused returns `nil`**,
not `ErrReleasedWithoutWipe`: its data was wiped before the `mprotect`, so
nothing was released unwiped. Only a frozen enclave reports it.

#### Locked-memory budget

**`Allocator` values share their state.** A copied value was a second,
independent budget that could admit the same headroom twice. A copy now
reaches the same budget, and `go vet` reports it. Build an `Allocator` with
`NewAllocator` and pass the interface it returns.

#### Sealing

**`OpenIn` takes a `Backend` and returns a `Handle`.** An `Allocator` is a
`Backend`, so a budgeted open keeps its argument; reach the bytes through
`ByteAccess` with `As`, or open with `DefaultBackend()` where you only wanted
`Open`:

```go
// v0.8
e, err := s.OpenWith(ctx, a)

// v0.9
h, err := s.OpenIn(ctx, a)
if err != nil { return err }
var e enclave.ByteAccess
if !enclave.As(h, &e) { return errors.New("no byte access") }
```

**Re-sealing an opened value seals from the handle.** `NewSealed(ctx, b)`
inside `e.WithBytes` used to crash on the read-only pages; it now fails with
`ErrSealSourceReadOnly`. Use `NewSealedFrom(ctx, e)`, which leaves `e`
intact.

**`Sealer` and `Sealed` values share their state too**, as `Allocator`
does above. Pass the `Sealer` and `Sealed` interfaces.

**`SetSealer` refuses a destroyed `Sealer`** with `ErrSealerDestroyed`, and
**`NewSealer` refuses a nil option** with `ErrInvalidSealerOption`.

#### Errors

**No failure is an `errors.Join` composite any more**. Where an
operation's failure came with cleanup that also failed, or a release refused
more than once, the error is a `*CleanupError` (`ErrCleanupFailed`): `Failure`
is the operation's own error and `Causes` each refusal. Every `errors.Is` and
`errors.As` match on what it carries still holds; code that tested the error
for `Unwrap() []error` should use `errors.As` with `*CleanupError` instead.
`providertest.TestProvider` returns a `*FindingsError` whose `Findings` are the
run's findings, where it returned a join.

The cause- and name-carrying error types are defined types, no longer aliases
of a generic one, so `go doc` shows their fields and methods. Struct literals,
`errors.Is` and `errors.As` are unchanged.

### v0.8.0-alpha (from v0.7.0-alpha)

#### Memory enclave

**`EqualTo` returns `(bool, error)`; `EqualToErr` is gone.**

```go
// v0.7
if e.EqualTo(x) { grant() }
ok, err := e.EqualToErr(x)

// v0.8
ok, err := e.EqualTo(x)
if err != nil { return err } // ErrEnclaveDestroyed
if ok { grant() }
```

**`Destroy` returns `ErrEnclaveCorrupted` instead of panicking.** Remove any
`recover` around `Destroy`; check the error, or rely on the next `WipeAll`,
which reports every corruption `Destroy` detected since the previous sweep.

**`Open`, `OpenString` and `NewMemoryEnclaveFromString` are removed**.
`Open`'s slice outlived the lock, so a concurrent `Destroy` or `WipeAll`
unmapped it under its reader. Move readers to `WithBytes` and string sources to
`NewMemoryEnclave([]byte(...))`:

```go
// v0.7
view, err := e.Open()
s, err := e.OpenString()
e, err := enclave.NewMemoryEnclaveFromString(secret)

// v0.8
err := e.WithBytes(func(view []byte) error { return use(view) })
err := e.WithBytes(func(b []byte) error { return useString(string(b)) })
e, err := enclave.NewMemoryEnclave([]byte(secret))
```

#### Locked-memory budget

`LimitError` is renamed `BudgetInUseError`; code that matches the
`ErrBudgetInUse` sentinel with `errors.Is` needs no change, and code using
`errors.As` changes the type name only. A nil `*Allocator` returns
`ErrNilAllocator` from every method that can fail, instead of panicking.

#### Sealing

**Typed provider options replace `WithProvider` and `WithMode`.** The option
now selects the mode, and `ErrProviderMode` and `ErrInvalidMode` are gone: a
mismatch no longer compiles.

```go
// v0.7
s, err := enclave.NewSealer(enclave.WithProvider(p), enclave.WithMode(enclave.ModePerOperation))
r, err := enclave.NewSealer(enclave.WithProvider(p)) // ModeRootKey

// v0.8
s, err := enclave.NewSealer(enclave.WithKeyProtector(p))
r, err := enclave.NewSealer(enclave.WithRootUnsealer(p))
```

A nil or typed-nil provider, or both options at once, returns
`ErrInvalidProvider`. `WithMode(ModePerOperation)` with no provider used a
software provider the sealer owned; pass one explicitly and destroy it
yourself:

```go
p := enclave.NewSoftwareProvider()
defer p.Destroy()
s, err := enclave.NewSealer(enclave.WithKeyProtector(p))
```

**`WithProviderHealth` is replaced by the `HealthReporter` interface.** Move
the callback onto the provider as a `Health() error` method; the sealer finds
it by type assertion.

```go
// v0.7
enclave.NewSealer(enclave.WithProvider(p), enclave.WithMode(enclave.ModePerOperation),
	enclave.WithProviderHealth(p.health))

// v0.8
func (p *MyProvider) Health() error { return p.health() }
enclave.NewSealer(enclave.WithKeyProtector(p))
```

**`(*SealedEnclave).Destroy` returns `error`**, like `MemoryEnclave.Destroy`
and `Sealer.Destroy`. It is always `nil`; a `defer s.Destroy()` still
compiles, and a method value passed as `func()` (for example
`t.Cleanup(s.Destroy)`) needs a wrapper.

#### Provider conformance

`TestProvider` fails closed. Off Linux, without locked memory, or with a
blind control, a residue sweep that cannot run used to be logged and return
`nil`; it now returns an error matching `ErrNotMeasured` (`*NotMeasuredError`)
unless `Config.SkipResidueSweep` is set with a reason. Every `providertest`
error message now starts with `providertest:`.

#### Errors

Every root sentinel and error type is declared in `errors.go`, and every
`providertest` one in `providertest/errors.go`.

- `LockedMemoryError.Cause` is an `error`, was `any`.
- `ProcessHardeningError` matches the new `ErrProcessHardeningFailed`.
- The cause-carrying types (`LockedMemoryError`, `UnwipedReleaseError`,
  `LimitDiscoveryError`, `ProcessHardeningError` and the sealing types) are
  aliases of one generic type with a `Cause error` field, rendering as the
  sentinel's text, `": "` and the cause. Struct literals and `errors.As`
  targets are unchanged.
- Seal and open failures are `*SealError` and `*OpenError`, not `errors.Join`
  composites. They match `ErrSealFailed` / `ErrOpenFailed` and unwrap to the
  cause, so every `errors.Is` match on the sentinels, `ctx.Err()`,
  `context.Cause` and the provider's error still holds. A sweep that meets a
  failure reports `*SealerWipedError`, matching `ErrSealerWiped`. Code that
  walked `Unwrap() []error` must use `errors.Is`/`errors.As`. A failure
  together with an independent cleanup failure is still joined, so it matches
  both.
- `BudgetError` and `BudgetInUseError` messages read `<N> bytes requested`,
  was `<N> requested`. Fields and matched sentinels are unchanged.
- `providertest.AbortedError` renders as `ErrAborted`'s text followed by the
  context's error; its `Err` field and matches are unchanged.

### v0.7.0-alpha (from v0.6.2-alpha)

#### Memory enclave

**`Destroy` returns the release report; `DestroyErr` is gone.**

```go
// v0.6
if err := e.DestroyErr(); err != nil { /* ... */ }
defer e.Destroy()

// v0.7
if err := e.Destroy(); err != nil { /* ... */ }
defer e.Destroy() // still compiles; still discards the report
```

Semantics are `DestroyErr`'s, with one correction: `nil`,
`ErrReleasedWithoutWipe` (released without the wipe), or
`ErrLockedMemoryUnavailable` (refused; retry by calling `Destroy` again).
**The two no longer overlap.** In v0.6 an unwiped release also matched
`ErrLockedMemoryUnavailable`, which reads as "pages still held" although they
were gone; in v0.7 it matches only `ErrReleasedWithoutWipe`, and
`UnwipedReleaseError.Cause` is the raw OS error rather than a
`*LockedMemoryError`. Code that treated `ErrLockedMemoryUnavailable` from
`Destroy` as "retry" no longer retries a release that already happened.

**`CoreDumpsDisabled()` on Windows returns `ErrCoreDumpLimitUnsupported`**
instead of `nil`. Code that treats any non-nil result as fatal now fails on
Windows; accept the sentinel deliberately if host policy covers dumps:

```go
if err := enclave.CoreDumpsDisabled(); err != nil &&
	!errors.Is(err, enclave.ErrCoreDumpLimitUnsupported) {
	return err
}
```

**Dependency change:** `github.com/awnumar/memcall` is no longer required; the
module depends only on `golang.org/x/sys`. Run `go mod tidy`. DragonFly now
compiles, and illumos, Solaris and AIX are supported.

#### Locked-memory budget

No source change. The budget API (`Allocator`, `SetAllocator`,
`ProcessAllocator`) is unchanged; two neighbors changed: `WipeAll()` became
`WipeAll(ctx)` and `OpenWith(a)` became `OpenWith(ctx, a)`.

#### Sealing

Every call that can reach a provider takes a `context.Context` first.

```go
// v0.6
s, err := enclave.NewSealed(data)
s2, err := sealer.Seal(data)
e, err := s.Open()
e2, err := s.OpenWith(alloc)

// v0.7
s, err := enclave.NewSealed(ctx, data)
s2, err := sealer.Seal(ctx, data)
e, err := s.Open(ctx)
e2, err := s.OpenWith(ctx, alloc)
```

Provider implementations gain a context on every method and must honor it:

```go
// v0.6
func (p *MyProvider) Protect(key []byte) ([]byte, error)
func (p *MyProvider) Unprotect(blob, key []byte) error
func (p *MyProvider) UnsealRoot(dst []byte) error

// v0.7
func (p *MyProvider) Protect(ctx context.Context, key []byte) ([]byte, error)
func (p *MyProvider) Unprotect(ctx context.Context, blob, key []byte) error
func (p *MyProvider) UnsealRoot(ctx context.Context, dst []byte) error
```

Behavior changes to check for:

- A `ModePerOperation` provider's infrastructure error on open now arrives
  wrapped under the new `ErrOpenFailed` (still reachable with `errors.Is`/`As`).
  Code that matched only the provider's error keeps working; code that treated
  "anything not `ErrSealedAuthentication`" as one class can now match
  `ErrOpenFailed`.
- `(*SealedEnclave).Destroy` no longer waits for an `Open` in flight.
- **`Open` and `OpenWith` return a FROZEN (read-only) enclave**, like every
  constructor whose material is final. Reading through `WithBytes` is
  unchanged; a write into the opened plaintext now faults. Code that edited an
  opened value must copy it into its own `NewMemoryEnclaveSized` enclave
  inside the borrow. A refused freeze fails the open closed instead of
  handing back writable plaintext: no enclave is returned and the destination
  is wiped. `OpenWith`'s reservation is returned once the destination's pages
  are; if the kernel also refuses that release, the charge stays until a
  `WipeAll` reclaims them.
- A `ModeRootKey` sealer refuses a seal that would need a KEK generation past
  2^31 (the bound on its wrapping key, which each sealer derives from the
  root under its own salt) with an error matching both `ErrSealerExhausted`
  and `ErrSealFailed`. Existing values keep opening; new seals need a new
  `Sealer`, which derives a fresh wrapping key even over the same root. Only a
  very small `WithKEKRotationLimit` can reach it.
- New option `WithKEKRotationLimit(n)` sets a `ModeRootKey` KEK generation's
  crypto-period (1 to 2^31 wraps); out-of-range values, or the option with
  `ModePerOperation`, fail `NewSealer` with `ErrInvalidRotationLimit`.
- A sweep that destroys only one call's working key reports
  `ErrEnclaveDestroyed`; `ErrSealerWiped` is for a dead hierarchy key.

#### Shutdown sweep

```go
// v0.6
n, err := enclave.WipeAll()
if err != nil && errors.Is(err, enclave.ErrEnclaveCorrupted) { /* ... */ }

// v0.7
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
n, err := enclave.WipeAll(ctx)
var sweep *enclave.SweepError
if errors.As(err, &sweep) && sweep.Corrupt > 0 { /* ... */ }
```

- `WipeAll` takes a context; it bounds every wait (for borrows, contended
  locks, and admission behind another sweep). The fixed 200 µs × 8-pass backoff
  is gone: borrows are now waited for until they end or `ctx` does.
- Findings are a typed `*SweepError{Corrupt, Unwiped}`. `errors.Is` against
  `ErrEnclaveCorrupted` and `ErrReleasedWithoutWipe` still works; `errors.As`
  now exposes the counts.
- New `ErrSweepInProgress` when the call was not admitted. Treat it as "nothing
  swept", not as a finding.
- Under `context.Background()` a sweep, and a second `Background` caller
  queued behind it, now wait for the borrows they owe for as long as those
  take. Give shutdown a deadline.

#### Provider conformance

```go
// v0.6
err := providertest.TestProvider(providertest.Config{ /* ... */ })

// v0.7
err := providertest.TestProvider(t.Context(), providertest.Config{ /* ... */ })
```

`ErrAborted` and `AbortedError` are new. Your provider's methods also take a
context first (see Sealing above), and the suite now checks that they refuse
an already-ended one: a provider that passed under v0.6 but ignores its context
now fails.
