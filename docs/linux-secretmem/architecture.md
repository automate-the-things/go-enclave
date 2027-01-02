# Linux secretmem backend — architecture

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-28
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Problem

The memory enclave keeps material in `mlock`'d pages between guard pages, with
`MADV_DONTDUMP` and `MADV_DONTFORK` ([platform contract](../memory-enclave/engineering.md#platform-contract)).
Those pages stay in the kernel's direct map, the kernel's own mapping of all
physical memory, and stay reachable through the kernel's paths into another
process's memory:

- `/proc/<pid>/mem` and `ptrace(PTRACE_PEEKDATA)`, for a same-user process or
  root that passes the ptrace access check;
- `process_vm_readv(2)`, under the same check;
- any kernel path that pins user pages (GUP: `get_user_pages`, `pin_user_pages`),
  such as `O_DIRECT` I/O or a driver;
- a kernel exploit with an arbitrary read, which finds the pages through the
  direct map without walking the process's page tables.

`memfd_secret(2)` (Linux 5.14) creates memory that closes these paths, with no
special hardware. The secretmem backend holds material in it, so a Linux host
that allows it gets a stronger software floor than the memory enclave, while
a hardware backend that detection can select still ranks above it.

## What secretmem adds over the memory enclave

| Path to the material | Memory enclave | secretmem |
|---|---|---|
| Swap | locked (`mlock`) | never swapped: the kernel marks the pages unevictable |
| Core dump | `MADV_DONTDUMP` | `VM_DONTDUMP`, set by the kernel |
| `fork` child | `MADV_DONTFORK` | a `MAP_SHARED` mapping a child would share: needs `MADV_DONTFORK` too |
| `/proc/<pid>/mem`, `ptrace` peek, `process_vm_readv` | readable | refused: the pages refuse GUP |
| Kernel GUP paths (`O_DIRECT`, drivers) | reachable | refused |
| Kernel direct map | mapped | removed while allocated, restored and zeroed on free |
| Hibernation image | written to it | hibernation is refused while any secretmem mapping exists |

It does not stop code running inside the process (an injected library, a
`ptrace` attacher that rewrites the process's code), a kernel exploit that
walks the process's own page tables, or heap copies the program makes outside
the enclave ([key-schedule exposure](../backends/architecture.md#key-schedule-exposure)).
It is a narrower kernel attack surface, not an isolation boundary, and its
environment is attested through the host's platform as the memory enclave's is
([SPEC boundaries](../SPEC.md#boundaries)).

## Kernel requirements

Sources: [memfd_secret(2)](https://man7.org/linux/man-pages/man2/memfd_secret.2.html),
the kernel's [mm/secretmem.c](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/tree/mm/secretmem.c)
and its [kernel-parameters](https://www.kernel.org/doc/html/latest/admin-guide/kernel-parameters.html)
(`secretmem.enable`).

- **Linux 5.14 or later**, built with `CONFIG_SECRETMEM`, on an architecture
  that can remove pages from the direct map (x86-64, arm64, riscv64, s390x among
  them). `golang.org/x/sys/unix` carries the syscall number
  (`SYS_MEMFD_SECRET`) but no wrapper, so the call is a raw syscall. x/sys has
  the number on 386, amd64, arm64, loong64, riscv64 and s390x only; every other
  Linux architecture builds the stub.
- **Enabled.** From 5.14 to 6.4 it is off unless the kernel boots with
  `secretmem.enable=1`; from 6.5 it is on unless booted with
  `secretmem.enable=0`. Disabled, the syscall fails `ENOSYS`.
- **Not filtered.** A seccomp profile or LSM that does not allow
  `memfd_secret` refuses it (`EPERM` or `ENOSYS`, as the filter chooses).
  Docker's default seccomp profile allows it on the toolchain image's host
  (Linux 7.0); other runtimes' profiles may not.
- **Counted against `RLIMIT_MEMLOCK`,** in one of two ways. The fix for
  CVE-2026-93243, in mainline and in the stable series that carry it, changed
  the accounting:

  | | Kernels without the fix | Kernels with the fix |
  |---|---|---|
  | Charged | at `mmap`, for the whole mapping | page by page, at each page's first fault |
  | Counted in | the process's locked memory (`VmLck`) | the user's locked-page count, which all the user's processes share; `VmLck` does not show it |
  | Past the limit | `mmap` fails `EAGAIN` | the fault raises `SIGBUS` |
  | `CAP_IPC_LOCK` | lifts the limit | does not lift it |
  | Charge ends | at `munmap` | when the file's last descriptor and mapping are gone |

- **Never swapped, on any version.** The kernel marks the file's pages
  unevictable, so reclaim never writes them to swap. Kernels without the fix
  also set `VM_LOCKED` on the mapping (`lo` in `smaps`); kernels with it do
  not, and the pages stay out of swap all the same.
- **Never `mlock`'d.** `mlock` on the mapping fails `ENOMEM` on every version:
  its populate step is the GUP path secretmem refuses. The backend therefore
  does not `mlock` or `munlock` the material pages.
- **Shared mapping only.** The file is sized with `ftruncate` and mapped
  `MAP_SHARED`; a private mapping is `EINVAL`.
- **Allocation at first touch.** A page is allocated and removed from the
  direct map when first faulted. A failure there (no memory, the direct map
  cannot be split or, on kernels with the fix above, `RLIMIT_MEMLOCK` is
  reached) is a `SIGBUS`, not an error return, so the backend touches
  every page while Go's `debug.SetPanicOnFault` turns the fault into a
  recoverable panic, as `Seal` already does for a read-only source
  ([sealing](../backends/architecture.md#sealer-and-sealed)).
- **Hibernation blocked.** While any secretmem mapping exists the kernel
  refuses to hibernate. A laptop or VM host that hibernates must not select it.
- **Direct-map fragmentation.** Removing single pages splits the direct map's
  huge pages, which costs TLB reach for the whole kernel. Many small,
  short-lived enclaves cost more than a few long-lived ones.

## Design

```mermaid
flowchart LR
  main -->|Register| reg[(registry)]
  main -->|Detect ctx| detect[Detect]
  detect -->|"Rank 0, Probe nil"| lm[locked memory]
  detect -->|"Rank 1, Probe: one-page memfd_secret"| sm[secretmem backend]
  detect -->|"Rank > 1, Probe"| hw[hardware backend]
  sm -->|"Import: memfd_secret, ftruncate, mmap MAP_SHARED, touch, mprotect"| h[Handle: ByteAccess, Freezer]
```

- A separate backend ([D2](#d2-a-separate-backend)) in the root package
  ([D1](#d1-in-tree)), registered by `main` like any other; nothing registers
  it at import.
- It implements `Backend`, `Importer` and `Prober`, and its handles implement
  `ByteAccess` and `Freezer`, as locked memory's do
  ([what each backend class provides](../backends/architecture.md#what-each-backend-class-provides)).
- Each handle is one secretmem mapping between anonymous guard pages, with the
  memory enclave's canary, wipe, freeze and release rules: the mapping layer
  reserves the guarded region, the backend maps the secretmem file over its
  inner pages with `MAP_FIXED`, and the layer then applies `MADV_DONTDUMP`,
  `MADV_DONTFORK`, the canary and the guards as it does for locked memory. The
  fd is opened `O_CLOEXEC` and closed once mapped. [`WipeAll`](../shutdown-sweep/user.md)
  sweeps each handle.
- Each handle is admitted through an `Allocator`, so one budget covers this
  backend and locked memory. The charge is the material's whole pages, which is
  what the kernel counts against `RLIMIT_MEMLOCK`. The budget cannot see what
  the user's other processes hold, which kernels with the CVE-2026-93243 fix
  count too ([kernel requirements](#kernel-requirements)).
- Rank 1 ([D3](#d3-rank-1)); the package runs the probe only from `Detect` ([D4](#d4-the-detection-probe)).
- It passes `backendtest`.
- It builds on every GOOS of the platform contract: off Linux, and on a Linux
  architecture without `SYS_MEMFD_SECRET`, a stub compiles whose constructor
  returns `ErrMemfdSecretUnavailable`, so a cross-platform `main` that
  registers it builds everywhere and selects the memory enclave.

## Failure modes

Every failure is a typed error, named for the mechanism (the syscall), not the
contents; the root package's existing errors are reused where their meaning
holds.

| Failure | Where | Error |
|---|---|---|
| `memfd_secret` unimplemented or disabled (`ENOSYS`), filtered (`EPERM`), out of descriptors (`EMFILE`, `ENFILE`) or memory (`ENOMEM`) | probe, `Import`, `OpenIn` | `*MemfdSecretError{Cause}` matching `ErrMemfdSecretUnavailable`; `Cause` is the `*os.SyscallError` |
| `ftruncate`, `mmap`, `close` or the probe's `munmap` refused; on kernels without the CVE-2026-93243 fix, `mmap` past `RLIMIT_MEMLOCK` included (`EAGAIN`) | probe, `Import`, `OpenIn` | the same, `Cause` naming the call |
| A page fault at first touch (`SIGBUS` caught as a panic); on kernels with the fix, past `RLIMIT_MEMLOCK` included | probe, `Import`, `OpenIn` | the same, its `Cause` the recovered fault, a `runtime.Error` that names no call or errno |
| Non-Linux build, or a Linux architecture without the syscall | `NewSecretMemory` | `ErrMemfdSecretUnavailable` with no cause |
| Budget refused by an `Allocator` | `Import`, `OpenIn` | the existing `*BudgetError` |
| Anonymous guard reservation refused; `MADV_DONTDUMP`, `MADV_DONTFORK`, the canary fill or a guard `mprotect` failed; the final freeze refused | `Import`, `OpenIn` | the memory enclave's existing `*LockedMemoryError`, matching `ErrLockedMemoryUnavailable` |
| `mprotect`, `munmap` refused; canary mismatch | `Freeze`, `Destroy` | the memory enclave's existing `ErrLockedMemoryUnavailable`, `ErrReleasedWithoutWipe`, `ErrEnclaveCorrupted` |

A probe failure reaches `main` wrapped in `Detect`'s `*ProbeError`, and
`Detect` does not select the backend. When `OpenIn` cannot allocate its
destination, it wraps a `*MemfdSecretError` or a `*BudgetError` in an
`*OpenError`, which matches `ErrOpenFailed`. Every `*LockedMemoryError` in the
table is returned unwrapped: a refused guard reservation, a failed `madvise`,
canary fill or guard `mprotect`, and a refused final freeze. So is a refused
lock for the data key, and a `*CleanupError` that holds a `*LockedMemoryError`,
as when the `munmap` after a refused `memfd_secret` is refused too.

`Import` and `OpenIn` never fall back to the memory enclave: a backend that
probed usable and then fails returns its error
([a missing capability](../backends/architecture.md#a-missing-capability)),
and the budget it charged is refunded, unless a refused `munmap` leaves the
pages held until `WipeAll` releases them.

## Trust boundaries

**Assets.** The material in a secretmem handle, the plaintext `OpenIn` writes
there, the canary, and the process's lock budget.

**Boundaries.**

1. This process and the other processes on the host, those of the same user
   and of root included.
2. This process and the kernel. The kernel is trusted to enforce the mapping;
   its general paths for reading memory are not trusted with the bytes.
3. The caller's buffer and the handle. `Import` takes ownership of the source
   and wipes it, except a read-only source, which it refuses.
4. Sealed bytes and the handle. Sealed bytes are untrusted until they
   authenticate.

There is no boundary inside the process.

| An attacker can try to | What the code does | Test |
|---|---|---|
| Read the pages through `/proc/<pid>/mem`, a ptrace peek, `process_vm_readv` or another kernel path that pins pages | The material is only in `memfd_secret` pages, which the kernel refuses to pin | `TestLinuxSecretmem_RealMemfdSecret` (`/proc/self/mem`) |
| Read them through the kernel's direct map | The kernel removes the pages from it while they are mapped | None: a kernel property, not visible from user space |
| Take the file descriptor and map the pages again | It is close-on-exec and closed right after the map, before any material is written; a failed close fails the call | `TestSecretmemDirect_MapSecretOverMemfd`, `TestSecretmemDirect_CloseSecretOnClosedFD`, `TestSecretmemDirect_SecretFileFtruncateClosesFD` |
| Read them in a forked child | `MADV_DONTFORK`; a refusal fails the allocation | `TestExcludeFromFork_ReportsRefusal`, `TestNewMapping_EveryConstructionStepRollsBack` (a refusal fails the allocation) |
| Read them in a core dump or in swap | `MADV_DONTDUMP`, whose refusal fails the allocation; the kernel keeps the pages out of swap | `TestExcludeFromCoreDump_ReportsRefusal`, `TestNewMapping_EveryConstructionStepRollsBack` (a refusal fails the allocation). Swap: none, a kernel property |
| Make the host refuse `memfd_secret`, to get weaker memory | `Import` and `OpenIn` return a typed error and never fall back; `Detect` selects the memory enclave and reports why | `TestLinuxSecretmem_ImportRefusalIsTypedAndRefunded`, `TestLinuxSecretmem_OpenInRefusalIsTypedAndFallsBackToNothing`, `TestLinuxSecretmem_DetectKeepsLockedMemoryOnRefusal` |
| Exhaust memory, so that the first touch faults | Every page is touched, with the fault recovered, before material is written | `TestLinuxSecretmem_TouchFaultIsTyped` (the recovered fault, not the order) |
| Exhaust the lock limit | The budget is checked before anything is mapped; a refused allocation is refunded unless its pages are still held. Where the kernel counts per user, another process of the same user can use up the limit: the call then fails with a typed error before material is written | `TestLinuxSecretmem_ImportBudgetRefusal`, `TestLinuxSecretmem_OpenInBudgetRefusal`, `TestLinuxSecretmem_HeldImportKeepsItsCharge` |
| Find a copy in the caller's buffer | A read-only source is refused first and left as it was; every other source is wiped on every path | `TestLinuxSecretmem_ImportRefusesAReadOnlySource`, `TestLinuxSecretmem_ImportRefusalIsTypedAndRefunded` (wiped on refusal), `TestLinuxSecretmem_HandleLifecycle` (wiped on success) |
| Find a copy of the plaintext made during `OpenIn` | It decrypts straight into the pages, with no scratch enclave or heap buffer; a result outside them is wiped and refused (`ErrPlaintextEscaped`) | `TestLinuxSecretmem_OpenInDecryptsIntoSecretPages`, `TestOpenInto_Guards` (`ErrPlaintextEscaped`) |
| Alter the sealed bytes | They are authenticated; on failure the destination is wiped and destroyed | `TestLinuxSecretmem_OpenInRefusesTamperedAndForgedValues`, `TestOpenInto_Guards` (the wipe) |
| Run past a neighbouring buffer into the material | Guard pages on both sides fault, and the pages are read-only once loaded. A write into the slack ahead of the data, where there is any, is detected by a random canary, but only at release | `TestMapping_GuardPagesFault`, `TestMapping_CanaryDetectsUnderflow`, `TestMemory_CopyConstructedPagesAreReadOnly` |
| Read the bytes after release | They are wiped before the unmap. Pages that cannot be made writable are unmapped unwiped, the error says so (`ErrReleasedWithoutWipe`), and the kernel zeroes them when it frees them | `TestLinuxSecretmem_OpenInDecryptsIntoSecretPages`, `TestMapping_FrozenRegionIsStillWiped`, `TestFrozenReleaseUnmapsWhenMprotectIsDenied` |

The `TestMapping_`, `TestNewMapping_`, `TestMemory_` and `TestFrozenRelease`
tests run on ordinary locked memory. secretmem uses the same code.

**Not covered.**

- Code in the process, and any process allowed to attach to it with ptrace.
  `HardenProcess` narrows who may attach.
- A kernel exploit that walks the process's page tables.
- Copies the program makes, and the AES key schedules on the heap
  ([key-schedule exposure](../backends/architecture.md#key-schedule-exposure)).
- The keys that seal and open. The data key is in ordinary locked memory during
  `OpenIn`. With `ModeRootKey` the sealer's own keys are there for as long as it
  lives, unless `WithBackend` puts them elsewhere, and the software provider
  keeps its root in the process. A reader who reaches one of these keys and has
  the sealed value can decrypt it
  ([what each mode buys](../sealing/architecture.md#what-each-mode-buys-against-a-live-memory-reader)).
- Hardware attacks on RAM, and side channels.
- Availability: a mapping blocks hibernation and splits the direct map's huge
  pages.
- Hosts without `memfd_secret`: they have the memory enclave's protection and
  nothing more.

## Decisions

### D1: in tree

A `secretmem_linux.go` backend in the root package with a
`secretmem_unsupported.go` stub, one implementation per GOOS as the
[platform contract](../memory-enclave/engineering.md#platform-contract)
requires. It is software on a stock kernel, needs nothing but
`golang.org/x/sys`, and shares the memory enclave's mapping, canary, wipe and
ledger code, which is unexported. The boundary "device code that needs more
lives in a nested module" ([SPEC](../SPEC.md#boundaries)) does not reach it. Out of tree, it would
have to re-implement the mapping layer from exported API only, or the root
package would have to export it.

### D2: a separate backend

Detection selects it by rank and reports why it was passed over, `main`
chooses it, and the memory enclave stays the always-usable floor at rank 0. A
failure is its own typed error, never a silent downgrade. A mode of the memory
enclave was rejected: the choice would be invisible to `Detect`, the same call
would give different protection on different hosts, and a mid-run secretmem
failure would either fail allocations the floor must always serve or fall back
silently, which the [backend seam](../backends/architecture.md#a-missing-capability)
forbids. Because the pages count against `RLIMIT_MEMLOCK`, the backend admits
through an `Allocator`, so one budget covers both.

### D3: rank 1

Above locked memory (0) and below every hardware backend that implements
`Prober`, each of which then reports a rank above 1. The amd-sev and intel-tdx
backends do not implement it: their handles are locked memory, and `Detect`
never selects them. Rank stays each backend's own property, as detection
requires; "0 is locked memory" gains "1 is secretmem", so hardware rows know
the value to beat. A wider gap was rejected: a number with no meaning but its
order.

### D4: the detection probe

`Probe(ctx)` checks `ctx`, then calls `memfd_secret(O_CLOEXEC)`, `ftruncate`
to one page, `mmap` it `MAP_SHARED`, closes the fd, touches the page under
`debug.SetPanicOnFault`, and unmaps it, leaving nothing behind. This package
calls it only from `Detect`. A refused system call returns `*MemfdSecretError` naming the
call and its errno, and a fault on the first touch returns one whose `Cause`
is the recovered fault and names neither, so the `ProbeResult` says why the
memory enclave was kept (`ENOSYS`: disabled or too old; `EPERM`: filtered;
`EAGAIN`: no lock headroom, on kernels without the CVE-2026-93243 fix;
`ENOMEM`: no memory; a recovered fault: no memory, a direct map that cannot be
split or, on kernels with the fix, no lock headroom). An ended context returns
`ctx.Err()`. It costs one secretmem page, charged against `RLIMIT_MEMLOCK`
until the probe unmaps it, and one split of the direct map once per `Detect`. A syscall-only probe was rejected: it passes a
host whose `mmap` or first fault would fail, such as one at its
`RLIMIT_MEMLOCK`. The probe cannot see whether the host hibernates; a
deployment that does must not register the backend ([user guide](user.md#prerequisites)).

### D5: no consumer row

No seam changes: the backend implements the existing `Backend`, `Importer` and
`Prober`, so a consumer that takes the enclave interface and calls `Detect`
gains it when its `main` registers it, with no code change. No consumer's SPEC
gains a row. A consumer that still holds a concrete memory enclave
([ROADMAP dependencies](../../ROADMAP.md#dependencies)) gains nothing until it
moves to the interface, which its existing enclave-interface work already
covers.

`OpenIn` into a non-locked-memory backend decrypts into a locked-memory
scratch enclave and imports from it
([`Sealer` and `Sealed`](../backends/architecture.md#sealer-and-sealed)), so
opened plaintext passes briefly through direct-mapped pages. This backend is
the exception: its handles are locked regions
over its own pages, so `OpenIn` admits one against its budget and decrypts
straight into it. No scratch enclave, import or heap buffer holds the
plaintext, and a refused `memfd_secret` fails the open rather than falling
back to the scratch path. The data key that decrypts it is not in secretmem.
During the call it is in ordinary locked memory, as in every open, so anything
that can read a memory enclave can read it. It is wiped when the call ends.

## Rejected alternatives

- **Replacing the memory enclave with secretmem on Linux.** The floor must be
  usable on every host; secretmem is off by default before 6.5 and filtered in
  many containers.
- **A copy of memfd_secret(2) in `docs/reference/`.** A man page documents a
  kernel interface; it is not a standard under the standards-first rule, so it
  is cited by URL.

## What it does not do

No new dependency, no hardware code, no attestation, no protection against
code inside the process or a kernel that walks its page tables, and no change
to the memory enclave's behavior.
