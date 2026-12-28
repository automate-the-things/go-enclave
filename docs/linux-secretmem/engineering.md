# Linux secretmem backend — engineering contract

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-28
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

Design: [architecture.md](architecture.md). Code: `secretmem.go` (the
backend), `secretmem_linux.go` (the system calls),
`secretmem_unsupported.go` (the stub), and `mapBacked` in `mapping.go`.

## Exported surface

```go
const SecretMemoryBackendName = "linux-secretmem"

func NewSecretMemory(a Allocator) (Backend, error)

var ErrMemfdSecretUnavailable error

type MemfdSecretError struct {
	Cause error
}
```

| Symbol | Contract |
|---|---|
| `NewSecretMemory` | Returns the backend over `a`, or `ErrNilAllocator` / `ErrAllocatorNotConstructed` for a nil or zero `a`, or `ErrMemfdSecretUnavailable` on a build without the syscall. It makes no system call. The backend is an `Importer` and a `Prober`. |
| `Name` | `SecretMemoryBackendName`. |
| `Rank` | 1: above locked memory, below every hardware backend that reports a rank. |
| `Probe` | `ctx.Err()` when `ctx` is done (a nil `ctx` never ends), else the result of mapping, touching and releasing one secretmem page: nil, a `*MemfdSecretError`, or, when the close or the unmap fails after another failure, a `*CleanupError` that holds both. It leaves nothing behind unless the kernel refuses the close or the unmap, never panics, and is safe for concurrent use. |
| `Import` | Wipes `material` on every return path except one: a source this process cannot write, such as a frozen enclave's view inside its `WithBytes`, is refused with `ErrSourceReadOnly` and left as it was. It checks the `Allocator`, the options, the AES-256 key length, `ctx` and emptiness in that order before any system call, as the `Allocator`'s `Import` does. It then admits the length against the budget, maps it, loads the material and returns a frozen handle whose `Backend` is this backend. A failure refunds the budget and leaves no mapping, unless releasing the mapping is refused: then the pages and their charge stay held until `WipeAll` releases them. |
| `MemfdSecretError` | A refused `memfd_secret`, `ftruncate`, `mmap`, `close` or `munmap`, with `Cause` the `*os.SyscallError` naming the call. For a fault at first touch, `Cause` is the recovered `runtime.Error`. |

## Invariants

1. **Nothing registers or probes on import.** `main` builds and registers the
   backend, and `Detect` probes it.
2. **A handle is a memory enclave in secretmem.** The mapping layer reserves
   anonymous guard pages around the inner pages, `mapSecret` maps the
   secretmem file over the inner pages `MAP_SHARED|MAP_FIXED`, and the layer
   applies `MADV_DONTDUMP`, `MADV_DONTFORK`, the canary, the guards and the
   freeze. Wipe, freeze, release, canary checks and `WipeAll` are the memory
   enclave's.
3. **The material pages are never `mlock`'d.** They need no lock to stay out of
   swap, because every kernel version marks them unevictable, and `mlock` on
   them fails `ENOMEM`. Kernels without the fix for CVE-2026-93243 also map
   them `VM_LOCKED`; kernels with it do not, so nothing may rely on `lo` in
   `smaps` or on `VmLck`
   ([kernel requirements](architecture.md#kernel-requirements)). Release skips
   `munlock`, and the kernel ends the `RLIMIT_MEMLOCK` charge once the pages
   are unmapped.
4. **The descriptor never outlives construction.** It is opened `O_CLOEXEC` and
   closed once mapped, on success and on every failure.
5. **Every page is touched before material is written**, under
   `debug.SetPanicOnFault`, so a `SIGBUS` at first fault is a typed error,
   never a crash.
6. **No silent fallback.** A refused `Import` returns its error; it never
   returns a memory enclave in secretmem's place.
7. **The stub's build tag is the exact complement of the implementation's**
   (`linux` on 386, amd64, arm64, loong64, riscv64 or s390x), so every target
   of `make cross-build` compiles exactly one.

## Error semantics

| Error | Means | Matches |
|---|---|---|
| `ErrMemfdSecretUnavailable`, bare | This build has no `memfd_secret`. | — |
| `*MemfdSecretError` | The host refused a call, or a page faulted at first touch. For a refused call, `Cause` names the call and errno: `ENOSYS` disabled, too old or filtered, `EPERM` filtered, `EAGAIN` from `mmap` no `RLIMIT_MEMLOCK` headroom (kernels without the CVE-2026-93243 fix), `ENOMEM`, `EMFILE` or `ENFILE` out of memory or descriptors. For a fault, `Cause` is a `runtime.Error` with no call or errno: no memory, a direct map that cannot be split or, on kernels with the fix, no `RLIMIT_MEMLOCK` headroom. | `ErrMemfdSecretUnavailable`; it unwraps to `Cause`, so `errors.Is(err, unix.ENOSYS)` holds. Never `ErrLockedMemoryUnavailable`. |
| `*ProbeError` | `Detect` passed the backend over. It wraps what `Probe` returned: a `*MemfdSecretError`, a `*CleanupError` or `ctx.Err()`. | `ErrBackendUnavailable` and what it wraps. |
| `*OpenError` | `OpenIn` could not allocate its destination: it wraps the `*MemfdSecretError` or `*BudgetError`, never a `*LockedMemoryError` from the destination or the data key's lock. A context that has ended when `OpenIn` starts is an `*OpenError` too, carrying `ctx.Err()`, before anything is allocated. | `ErrOpenFailed` and what it wraps. |
| `*BudgetError` | The `Allocator`'s budget refused the length. | `ErrBudgetExhausted`. |
| `*LockedMemoryError` | At `Import` or `OpenIn`, the mapping layer around the secretmem pages failed: the anonymous guard reservation was refused, `MADV_DONTDUMP` or `MADV_DONTFORK` failed, the canary fill failed, a guard `mprotect` was refused, or the final freeze was refused. At `OpenIn` it also reports a refused lock for the data key, which is in ordinary locked memory outside the `Allocator`'s budget. `OpenIn` returns each of these as it is, not in an `*OpenError`, and does not check the context again first. | `ErrLockedMemoryUnavailable`; not `ErrOpenFailed`. |
| `ErrInvalidImport`, `ErrEmptyEnclave`, `ctx.Err()` | `Import`'s argument checks, before any system call. | — |
| `ErrSourceReadOnly` | `Import` got material this process cannot write. Nothing is admitted and the material is left as it was. | — |
| `ErrNilAllocator`, `ErrAllocatorNotConstructed` | `NewSecretMemory` got a nil `Allocator`, or one this package did not build. | — |
| `*CleanupError` | An operation failed and releasing what it had mapped or opened failed too. When `OpenIn` could not allocate its destination, an `*OpenError` wraps it, unless it holds a `*LockedMemoryError`, as after a refused `munmap` of the destination: then it is returned as it is, even where the first failure was a `*MemfdSecretError`. | `ErrCleanupFailed` and each error it holds. |

Texts are the sentinel's, then the cause's text. Match with `errors.Is` and
`errors.As`, never the text.

## Cost

The probe costs one secretmem page and one split of the kernel's direct map per
`Detect`. Each handle costs one `memfd_secret`, `ftruncate`, `mmap` and `close`
on top of the memory enclave's mapping calls, and one page split per material
page. The splits fragment the direct map's huge pages for the whole kernel, so
prefer a few long-lived handles to many short-lived ones.

## Configuration and persistence

None beyond the `Allocator` passed in. The backend keeps no state but the
`Allocator`; each handle's pages are released on `Destroy`.

## Test strategy

`secretmem_linux_test.go` runs on any Linux kernel. It injects refusals through
the `memfdSecret` seam: `ENOSYS`, `EPERM`, `ENOMEM` and `EMFILE` at the probe,
and `ENOSYS`, `EPERM` and `ENOMEM` at `Import`, with the budget refunded. A `memfd_create` file stands in for a
secretmem one, so the success paths and the `ftruncate` and `mmap` refusals
(by `F_SEAL_GROW` and `F_SEAL_WRITE`) run where the kernel refuses secretmem.
It also covers the name and rank, construction without a system call, the
probe's `ctx` check, `Detect` keeping locked memory on each refusal and ranking
the backend between locked memory and a rank-2 backend, `Import`'s argument
checks, a budget refusal, the handle lifecycle, `WipeAll`, and a touch fault
caught as a typed error. One test uses the real syscall and checks that
`/proc/self/mem` cannot read the material. Where the host refuses the syscall
it fails, naming the errno and the prerequisite: `memfd_secret` enabled, not
filtered by seccomp or an LSM, and memlock headroom
([prerequisites](../../CONTRIBUTING.md#unit-test-prerequisites)).

`secretmem_direct_linux_test.go` (`TestSecretmemDirect_*`) drives the system
call helpers directly over the `memfdSecret` seam: `secretFile` sizing the
file, a refused seam, and an `ftruncate` failure closing the descriptor;
`closeSecret` on an open and on a closed descriptor; `mapSecret` over a
`memfd_create` file, a refused seam and an unaligned address; and
`touchSecret` on an empty range. `secretmem_held_linux_test.go` covers a
refused `munmap`: after a failed `Import` and after `Destroy`, the pages and
their charge stay held, `munlock` is never called on them, and the sweep or a
second `Destroy` releases them. `secretmem_open_linux_test.go` covers
`Sealed.OpenIn` into secretmem: it decrypts into secret pages, refuses
tampered and forged values, honours cancellation, refuses with a typed error
and no fallback, refuses on the budget, and opens into a real
`memfd_secret`, failing with the prerequisite where the host refuses it. `secretmem_open_unsupported_test.go`
checks that the stub refuses construction and that `OpenIn` into it is
`ErrMemfdSecretUnavailable` with the budget untouched and the sealed value
alive. It builds only where the stub does, so a Linux run on an architecture
with the syscall does not include it. `make test-linux-secretmem` runs the
tests that build on the host with the rest of the root package.

`backendtest`'s `TestBackendConformance_SecretMemory` and the integration
suite's `TestLinuxSecretmem_PassesBackendConformance` run the
[conformance suite](../backend-conformance/engineering.md) against the
backend. The residue sweep is skipped, because it reads through
`/proc/self/mem`, which secretmem refuses. In an isolated child,
`TestLinuxSecretmem_DetectSelectsItAboveLockedMemory` registers the backend,
checks that `Detect` selects it, and checks that a handle reports it.
`TestLinuxSecretmem_OpenInDecryptsIntoSecretmem` seals material imported into
secretmem, opens it with `Sealed.OpenIn` into the backend, checks that the
handle is the backend's and holds the material, and checks that an ended
context is `ErrOpenFailed` carrying the context's error.
`make integration-test-linux-secretmem` runs the integration tests. Each checks
`memfd_secret` in the parent and fails, naming the refusal and the
prerequisite, where the host refuses it.

## Observability

`Detect`'s `ProbeResult` for `"linux-secretmem"` records whether the host
allows it and, if not, the errno. Every handle's `Backend().Name()` says its
material is in secretmem.
