# Locked-memory budget and admission — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Prerequisites

- Go 1.27.5 or later.
- A locked-memory allowance at least as large as the budget you set. See
  [memory-enclave prerequisites](../memory-enclave/user.md#prerequisites) for
  how to read and raise it.

## First run

Start from an empty directory:

```sh
mkdir hello-budget && cd hello-budget
go mod init example.com/hello-budget
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

Every current release is an alpha, so name the version. Save this as `main.go`:

```go
package main

import (
	"errors"
	"fmt"
	"log"

	enclave "github.com/jeremyhahn/go-enclave"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	budget, err := enclave.NewAllocatorWithinRLimit(1 << 20) // 1 MiB of locked pages
	if err != nil {
		return err // ErrBudgetExceedsRLimit: ulimit -l is below 1024
	}
	if err := enclave.SetAllocator(budget); err != nil {
		return err
	}

	a, err := enclave.ProcessAllocator() // what a library calls
	if err != nil {
		return err
	}
	key, err := a.NewSized(32)
	if err != nil {
		return err
	}
	fmt.Println("one page reserved:", a.InUse() == enclave.LockedSize(32))
	if err := key.Destroy(); err != nil {
		return err
	}
	fmt.Println("in use after Destroy:", a.InUse())

	if err := a.SetLimit(0); err != nil {
		return err
	}
	_, err = a.New([]byte("refused"))
	fmt.Println("over budget:", errors.Is(err, enclave.ErrBudgetExhausted))
	return nil
}
```

Run it with `go run .`. It prints:

```text
one page reserved: true
in use after Destroy: 0
over budget: true
```

The feature's own tests, and how to run them from a clone, are in
[engineering.md](engineering.md#test-strategy).

## Who does what

- **The binary** (the code that owns `main`) sizes one budget for the whole
  process and installs it, before anything allocates.
- **A library** never builds or installs a budget. It asks for the process
  budget and allocates through it.

## In the binary: size and install the budget

This sample asks for 64 MiB. Where the enforced soft limit is lower, it exits
with `ErrBudgetExceedsRLimit`: `ulimit -l` must print at least 65536 (or
`unlimited`) for this value, or choose a smaller one.

```go
func main() {
	budget, err := enclave.NewAllocatorWithinRLimit(64 << 20) // 64 MiB of locked pages
	if err != nil {
		log.Fatal(err) // e.g. ErrBudgetExceedsRLimit names both figures
	}
	if err := enclave.SetAllocator(budget); err != nil {
		log.Fatal(err) // ErrAllocatorInstalled: a successful ProcessAllocator or SetAllocator call installed one first
	}
	// ... construct the libraries that use locked memory ...
}
```

Install before any library calls `ProcessAllocator` — the first such call that
succeeds installs a default and locks the configuration (a call whose limit
discovery fails installs nothing and leaves `SetAllocator` available). Leave headroom below the
ceiling for locked memory taken outside the budget (unbudgeted constructors,
`Sealed.Open`, sealing keys).

If you install nothing, the default budget equals the discovered ceiling, or is
unbounded when no ceiling binds. It leaves no headroom.

The compiled form, with the library side below:
[`SetAllocator`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-SetAllocator).

## Size it in pages

Every enclave costs at least one page. Size with `LockedSize`:

```go
budget, err := enclave.NewAllocator(100 * enclave.LockedSize(32)) // 100 small credentials = 100 pages
if err != nil {
	return err
}
return enclave.SetAllocator(budget) // in the binary, before anything allocates
```

Runnable form: [`NewAllocator`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-NewAllocator).

## Derive a budget from the host

```go
limit, err := enclave.DiscoverLockedMemoryLimit()
if err != nil {
	return err // ErrLimitDiscoveryFailed: the ceiling could not be read
}
var size int64 = 64 << 20 // from configuration
if limit.Bounded {
	size = limit.Bytes / 2 // leave half for everything else
}
log.Printf("locked-memory budget %d bytes (source: %s)", size, limit.Source)
budget, err := enclave.NewAllocatorWithinRLimit(size)
if err != nil {
	return err // size is not positive or is above the ceiling, or the ceiling could not be read
}
return enclave.SetAllocator(budget) // in the binary, before anything allocates
```

When `Bounded` is false — `Source` prints as `RLIMIT_MEMLOCK unlimited`,
`RLIMIT_MEMLOCK not enforced (CAP_IPC_LOCK)` or `no locked-memory limit on this
platform` — there is no number to size against; take the budget from
configuration.

## In a library: allocate through the process budget

```go
a, err := enclave.ProcessAllocator()
if err != nil {
	return err
}
key, err := a.NewSized(32)
switch {
case errors.Is(err, enclave.ErrBudgetExhausted):
	return errBusy // your own error: refuse this request, not the process
case errors.Is(err, enclave.ErrLockedMemoryUnavailable):
	return err // admitted, but the kernel refused: the ceiling is shared
case err != nil:
	return err
}
defer key.Destroy() // returns the reservation
```

To look at the budget without allocating, such as for a health report, call
`enclave.InstalledAllocator()`: it returns the installed allocator and true,
or false if none is installed yet, and never installs the default, so the
binary can still call `SetAllocator`.

On Linux, `NewSecretMemory(a)` admits its `memfd_secret` handles through `a`, so
one budget covers them and ordinary enclaves
([linux-secretmem](../linux-secretmem/user.md)).

For a path that receives untrusted input before authentication, give it its own
smaller allocator funded from the process budget (`TransferTo`), so a flood is
refused there and authenticated work keeps its headroom.

## Retune at runtime

| Need | Call | On refusal |
|---|---|---|
| Raise or lower the budget | `a.SetLimit(n)` | `ErrBudgetInUse` (below reservations), `ErrBudgetExceedsRLimit` (raise above the ceiling, checked allocators), `ErrLimitDiscoveryFailed` (a raise whose ceiling reading failed, checked allocators), `ErrInvalidBudget` (negative `n`) — nothing changes |
| Record a ceiling that already moved | `excess, err := a.ForceLimit(n)` | Only a negative `n` (`ErrInvalidBudget`). `excess > 0` is how far reservations exceed the new budget; a request is admitted again only once reservations fall by `excess` plus that request's page-rounded size |
| Stop admitting, keep live enclaves | `excess, _ := a.ForceLimit(0)` | Cannot fail (only a negative budget is refused); `excess` is the reservations still live. `SetLimit(0)` is **not** this: lowering a positive budget to 0 with any live reservation returns `ErrBudgetInUse` and changes nothing. (On a budget that is already 0, `SetLimit(0)` is a no-op returning `nil` — equal limits change nothing.) |
| Move headroom between two budgets | `src.TransferTo(dst, n)` | `ErrBudgetInUse` if `src` cannot spare it; `ErrInvalidTransfer` for `n <= 0`, nil or same `dst`; `ErrAllocatorNotConstructed` for a `dst` this package did not build; `ErrInvalidBudget` if `dst`'s budget would overflow `int64`; `ErrBudgetExceedsRLimit` or `ErrLimitDiscoveryFailed` when `dst` is a checked allocator and the raise is above its ceiling or the reading failed — nothing changes |

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `ErrBudgetExhausted` | Budget full | Destroy enclaves sooner, raise the budget, or refuse the request. `BudgetError` shows requested/in-use/limit. |
| `ErrLockedMemoryUnavailable` with budget left | Something outside this allocator used the shared ceiling, a cgroup binds below it, or the budget is above the ceiling (`NewAllocator` and `ForceLimit` do not check it) | Leave headroom; build the budget with `NewAllocatorWithinRLimit`; raise `RLIMIT_MEMLOCK`; account for `Open` and sealing pages. |
| `ErrBudgetExceedsRLimit` at startup | Configured budget above `ulimit -l` | Lower the budget or raise the limit. |
| `ErrAllocatorInstalled` | `SetAllocator` after a library's `ProcessAllocator` call succeeded and installed the default, or after an earlier `SetAllocator` call succeeded: an allocator is installed once per process | Install once, early in `main`. |
| `Available()` is 0, `InUse() > Limit()` | `ForceLimit` over-subscribed the allocator | Wait for enclaves to be destroyed, or raise the budget. |
| `ErrNilAllocator` from `SetAllocator` or `NewSecretMemory` | The `Allocator` is nil: an unset field or a skipped configuration step | Construct the allocator, or use `ProcessAllocator()`. |
| `ErrAllocatorNotConstructed` from `SetAllocator`, `TransferTo` or `NewSecretMemory` | An `Allocator` implemented outside this package (a wrapper or a fake) | Pass the `Allocator` that `NewAllocator`, `NewAllocatorWithinRLimit` or `ProcessAllocator()` returned; every copy of it shares the same budget. |
| Budget not returned after a failed allocation | The kernel refused to unmap the rolled-back pages while they were still locked, so they stay charged until a `WipeAll` reclaims them. A refused `munlock` alone, or a refused `munmap` of pages already unlocked, keeps no charge | Expected; the shutdown sweep refunds it. |
| Budget not returned after `Destroy` | `Destroy` returned `ErrLockedMemoryUnavailable`: the kernel refused to unlock or unmap the pages, so the enclave keeps its reservation | Call `Destroy` again; a `WipeAll` also retries it. |

## Upgrading

Migration guidance lives in one place: [Upgrading](../README.md#upgrading).
