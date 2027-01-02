# Linux secretmem backend — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-28
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

`enclave.NewSecretMemory` is a software [backend](../backends/user.md) that
holds material in `memfd_secret(2)` memory. That memory is never swapped,
because every kernel version marks its pages unevictable, and it is kept out of
core dumps, as the memory enclave's is. Kernels without the fix for
CVE-2026-93243 also lock the mapping (`VM_LOCKED`); kernels with it do not, and
the pages stay out of swap all the same. The memory is also removed from the
kernel's direct map, and `/proc/<pid>/mem`, `ptrace` and `process_vm_readv`
cannot read it. It ranks 1: [detection](../backend-detection/user.md) prefers
it to locked memory, and prefers a usable hardware backend that reports a higher
rank, such as arm-trustzone's 2, to it ([architecture](architecture.md)). The
amd-sev and intel-tdx backends report no rank, so detection never selects them.

## Prerequisites

- Linux 5.14 or later on 386, amd64, arm64, loong64, riscv64 or s390x, with
  `memfd_secret` enabled: on by default from 6.5, and before that only when the
  kernel boots with `secretmem.enable=1`.
- A seccomp profile or LSM that allows `memfd_secret`. Docker's default
  profile allows it.
- `RLIMIT_MEMLOCK` headroom for the material, as for locked memory
  ([locked-memory budget](../locked-memory-budget/user.md)). Kernels with the
  fix for CVE-2026-93243 count the secretmem pages of all the user's processes
  together against it, and `CAP_IPC_LOCK` does not lift it. Older kernels count
  each process alone, and `CAP_IPC_LOCK` lifts it
  ([kernel requirements](architecture.md#kernel-requirements)).
- A host that does not hibernate: the kernel refuses to hibernate while any
  secretmem mapping exists. On a laptop or VM host that hibernates, do not
  register the backend.

On another operating system or Linux architecture the backend still builds, and
`NewSecretMemory` returns `enclave.ErrMemfdSecretUnavailable`. On a Linux host
that refuses `memfd_secret`, `NewSecretMemory` succeeds and the probe fails.
Either way detection does not select it.

## Install

Start from an empty directory:

```sh
go mod init example.com/app
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

The backend is part of the root module. It needs Go 1.27.5 or later.

## Register it, detect and import

Nothing registers the backend on import. `main` installs an `Allocator` as
the process allocator with `SetAllocator`, so the backend and locked memory
share its one budget, builds the backend over it, registers it, calls
`Detect`, and moves material into the backend `Detect` returns. Save it as
`main.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/jeremyhahn/go-enclave"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	alloc, err := enclave.NewAllocator(16 << 20)
	if err != nil {
		return err
	}
	if err := enclave.SetAllocator(alloc); err != nil {
		return err // ErrAllocatorInstalled: a ProcessAllocator call came first
	}
	secretmem, err := enclave.NewSecretMemory(alloc)
	switch {
	case errors.Is(err, enclave.ErrMemfdSecretUnavailable):
		// Not a Linux build with memfd_secret: locked memory serves.
	case err != nil:
		return err
	default:
		if err := enclave.Register(secretmem); err != nil {
			return err
		}
	}

	backend, results := enclave.Detect(ctx)
	for _, r := range results {
		fmt.Printf("%s rank %d err %v\n", r.Backend, r.Rank, r.Err)
	}

	material := []byte("example key material")
	var h enclave.Handle
	if imp, ok := backend.(enclave.Importer); ok {
		h, err = imp.Import(ctx, material, enclave.WithPurpose(enclave.PurposeMaterial))
	} else {
		// Locked memory, the fallback Detect returns, is not an Importer:
		// allocate through the Allocator instead.
		h, err = alloc.New(material)
	}
	if err != nil {
		return err
	}
	fmt.Printf("handle from %s, %d bytes\n", h.Backend().Name(), h.Size())
	return h.Destroy()
}
```

Run it with `go run .`. On a host with `memfd_secret` it prints:

```text
linux-secretmem rank 1 err <nil>
locked-memory rank 0 err <nil>
handle from linux-secretmem, 20 bytes
```

Where the host refuses `memfd_secret`, `Detect` returns locked memory, the
secretmem `ProbeResult.Err` says why, and the handle comes from
`locked-memory`. Construction makes no system call; only the probe, `Import`
and `OpenIn` do.

`Import` needs a purpose. Without an `enclave.WithPurpose` option it returns
`enclave.ErrInvalidImport`, and it still wipes `material` (unless `material` is
read-only, below). `enclave.PurposeWrappingKey` and `enclave.PurposeDataKey`
also need `enclave.WithAlgorithm`; a key for `enclave.AlgorithmAES256GCM` that
is not 32 bytes is `enclave.ErrInvalidImport` too.

## Use its handles

A handle is a memory enclave with its material pages in secretmem: it is a
`ByteAccess` and a `Freezer`, it is returned frozen, and `Destroy` wipes and
releases it. `WipeAll` sweeps it. `handle.Backend().Name()` is
`enclave.SecretMemoryBackendName` (`"linux-secretmem"`). The program above
makes one with `Import`, or with `Allocator.New` when `Detect` returned
locked memory.

`Import` and `Allocator.New` wipe `material` on every return path but one: a
source this process cannot write, such as a frozen enclave's view inside its
`WithBytes`, is refused with `enclave.ErrSourceReadOnly` and left as it was.
A refused
`memfd_secret`, `ftruncate`, `mmap` or first touch is a
`*enclave.MemfdSecretError`; a refusal in the steps the backend shares with
locked memory (guard pages, `madvise`, freeze) matches
`enclave.ErrLockedMemoryUnavailable`. Neither returns a memory enclave in its
place.

## Open sealed values into it

```go
h, err := sealed.OpenIn(ctx, backend)
if err != nil {
	return err
}
defer h.Destroy()
```

`OpenIn` decrypts straight into a new handle's secretmem pages, admitted
against the backend's `Allocator` before anything is decrypted. The plaintext
never passes through a locked-memory scratch enclave or the heap, and
`Import` is not called. A refused `memfd_secret` or a spent budget is an
`ErrOpenFailed` carrying the `*enclave.MemfdSecretError` or the
`*enclave.BudgetError`. A refusal in the steps shared with locked memory, or of
the lock for the data key, matches `enclave.ErrLockedMemoryUnavailable` and not
`ErrOpenFailed`; so does a refused `memfd_secret` when releasing the
destination's pages is refused too. The sealed value stays intact each time, and
nothing falls back to locked memory.

## Troubleshooting

| Error | Cause and fix |
|---|---|
| `ErrMemfdSecretUnavailable` with no cause, from `NewSecretMemory` | Not Linux, or a Linux architecture without the syscall. Locked memory serves. |
| `*MemfdSecretError`, cause `memfd_secret: function not implemented` | The kernel is older than 5.14, lacks `CONFIG_SECRETMEM`, or booted without `secretmem.enable=1` (before 6.5) or with `secretmem.enable=0`; or a seccomp filter answers `ENOSYS`. |
| `*MemfdSecretError`, cause `memfd_secret: operation not permitted` | A seccomp profile or LSM filters the call. Allow `memfd_secret` in the profile. |
| `*MemfdSecretError`, cause `mmap: resource temporarily unavailable` | `RLIMIT_MEMLOCK` is exhausted, on a kernel without the CVE-2026-93243 fix. Raise it, or grant `CAP_IPC_LOCK`. |
| `*MemfdSecretError`, cause `runtime error: invalid memory address or nil pointer dereference` | The first touch of a page faulted, and the backend recovered it; it is not a nil pointer in your program. On a kernel with the CVE-2026-93243 fix, the usual cause is that `RLIMIT_MEMLOCK` is exhausted, counting the user's other processes: raise it, or release secretmem in those processes. `CAP_IPC_LOCK` does not help. On any kernel, it can also mean that the page could not be allocated or the direct map could not be split. |
| `*MemfdSecretError`, cause ending `cannot allocate memory` | The kernel is out of memory for the call the cause names. |
| `*BudgetError` | The `Allocator`'s budget is spent, as for locked memory. |

Each `*MemfdSecretError` matches `enclave.ErrMemfdSecretUnavailable`; inside
`Detect`'s results it is wrapped in a `*ProbeError`.

## Test it

Contributors run `make test-linux-secretmem` for the unit tests and
`make integration-test-linux-secretmem` for the integration suite, which
needs Docker.

## Upgrading

See [Upgrading](../README.md#upgrading).
