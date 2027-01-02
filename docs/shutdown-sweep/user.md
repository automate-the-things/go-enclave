# Shutdown sweep — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Prerequisites

- Go 1.27.5 or later.
- A locked-memory allowance. See
  [memory-enclave prerequisites](../memory-enclave/user.md#prerequisites) for
  how to read and raise it.

## Who calls it

Only the program that owns the process — `main`, or its signal handler. A
library must never call `WipeAll`: it destroys every enclave in the process,
including ones other components are still using.

A deferred call does not run on a signal the program does not handle, on
`os.Exit` or on `log.Fatal`, so turn SIGINT and SIGTERM into a normal return
from `main`, as the program below does.

## First run

Start from an empty directory:

```sh
mkdir hello-sweep && cd hello-sweep
go mod init example.com/hello-sweep
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

Every current release is an alpha, so name the version. Save this as `main.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	enclave "github.com/jeremyhahn/go-enclave"
)

func main() {
	defer wipeAtExit() // runs last, after the workers have stopped

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Print(err) // not log.Fatal: it would skip the sweep
	}
}

func run(ctx context.Context) error {
	e, err := enclave.NewMemory([]byte("still open at exit"))
	if err != nil {
		return err
	}
	fmt.Println("holding an enclave:", e.IsAlive(), "- press Ctrl-C")
	<-ctx.Done()
	return nil
}

func wipeAtExit() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	n, err := enclave.WipeAll(ctx)
	var sweep *enclave.SweepError
	switch {
	case errors.As(err, &sweep):
		log.Printf("enclave: sweep found %d corrupted, %d unwiped, %d failed backends; %d still held",
			sweep.Corrupt, sweep.Unwiped, len(sweep.Backends), n)
	case errors.Is(err, enclave.ErrSweepInProgress):
		log.Printf("enclave: another sweep was running; %d still held", n)
	case n != 0:
		log.Printf("enclave: %d still held at exit", n)
	}
}
```

Build it and run the binary, so the exit status is the program's own (`go run`
reports the signal its own way):

```sh
go build -o hello-sweep . && ./hello-sweep
```

It prints `holding an enclave: true - press Ctrl-C`. After Ctrl-C it exits
with status 0 and prints nothing more: `wipeAtExit` logs only what is left or
damaged, and the sweep destroyed the enclave `run` left open.

The feature's own tests, and how to run them from a clone, are in
[engineering.md](engineering.md#test-strategy).

## Wire it into shutdown

Take the deadline **at shutdown**, inside the deferred call; one created at the
top of `main` would have expired long before it is needed. This is
`wipeAtExit` from the first run:

```go
func wipeAtExit() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	n, err := enclave.WipeAll(ctx)
	var sweep *enclave.SweepError
	switch {
	case errors.As(err, &sweep):
		log.Printf("enclave: sweep found %d corrupted, %d unwiped, %d failed backends; %d still held",
			sweep.Corrupt, sweep.Unwiped, len(sweep.Backends), n)
	case errors.Is(err, enclave.ErrSweepInProgress):
		log.Printf("enclave: another sweep was running; %d still held", n)
	case n != 0:
		log.Printf("enclave: %d still held at exit", n)
	}
}
```

Runnable form: [`WipeAll`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-WipeAll).

Order matters: stop the goroutines that read or create enclaves **before** the
sweep. An enclave still being read is waited for until the deadline and then
left mapped; one created during the sweep may be returned to its creator
already destroyed.

## Reading the results

| Result | What to do |
|---|---|
| `0, nil` | When the count was read, nothing was on the ledgers (every registered enclave and orphaned mapping had been released), and every registered backend's `Sweep` returned a held count of zero. A constructor still running at that instant had pages mapped but not yet registered, so stop constructing before you sweep. |
| `n > 0, nil` | `n` is the enclaves and mappings still held plus every held count a registered backend's `Sweep` returned: workers outlived the shutdown (still reading or constructing), or the kernel is refusing releases. Calling again immediately rarely helps — fix the shutdown ordering. |
| `*SweepError` with `Corrupt > 0` | Something wrote into memory it did not own. Treat as a security incident. |
| `*SweepError` with `Unwiped > 0` | The kernel refused the `mprotect` that makes a frozen enclave writable; those pages were unmapped without the in-process wipe. They were locked for their whole life (never swapped), and the kernel zeroes anonymous pages before reusing them. |
| `*SweepError` with `Backends` | A registered backend's `Sweep` failed; each entry names the backend and carries its error, which `errors.Is`/`errors.As` on the `SweepError` reach. Its held count is in `n`. |
| `ErrSweepInProgress` | This call swept nothing because another sweep was running and this call's context ended (or was nil). The count is the locked-memory ledgers' at that moment; it leaves out what registered backends hold. |

## Effects on sealing

In every mode the sweep destroys enclaves that `Open` returned and any
in-process sealing key it can reclaim; an enclave still borrowed when the
sweep's context ends is skipped and survives. In `ModeRootKey` (the default)
the sealer needs **both** its root and its current KEK: if the sweep destroyed
either one, every value that sealer sealed is permanently unopenable and
further seals fail with `ErrSealerWiped`. Only if both survived does it keep
working — and a sweep that overlapped the sealer's first seal or a KEK rotation in
progress leaves the sealer wiped even if the root survived it, because each
destroys the keys it holds when it detects the overlap. A `SoftwareProvider` used in `ModePerOperation` likewise keeps working
only if its root survived. With a `ModePerOperation` provider whose key is held
by a device, sealed values stay openable. Sealed values themselves are never destroyed by the sweep and keep
reporting `IsAlive() == true`; use `Openable()` to ask. See
[sealing](../sealing/user.md#after-a-shutdown-sweep).

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| Shutdown hangs in `WipeAll` | `context.Background()` (or no deadline) and a goroutine is still borrowing an enclave, or `WipeAll` was called from inside a borrow | Pass a deadline; stop workers first; never call it inside `WithBytes`. |
| `WipeAll` runs past its deadline | A registered backend's `Sweep` ignores the context it is given: `WipeAll` passes its own on and waits for each `Sweep` to return | Fix the backend; `Sweep` must stop waiting when its context ends. |
| A crash (SIGSEGV) right after the sweep | A goroutine kept a slice past `WithBytes` and read it after the sweep unmapped it | Never retain borrowed slices; stop readers first. |
| `ErrEnclaveDestroyed` in a component after shutdown began | The sweep destroyed its enclave | Expected; stop the component before the sweep. |
| Count non-zero every time | A release the kernel keeps refusing (e.g. `vm.max_map_count` reached) | Inspect the host; the entries stay on the ledger and are retried. |

## Upgrading

Migration guidance lives in one place: [Upgrading](../README.md#upgrading).
