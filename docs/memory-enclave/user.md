# Locked-memory enclaves — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Prerequisites

- Go 1.27.5 or later.
- The module, added to your own module with `go get`. Every current release
  is an alpha, so name the version:
  `go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha`.
- A locked-memory allowance. `ulimit -l` prints it in KiB, or `unlimited`.
  One enclave needs at least one page (4 KiB on most hosts, so at least
  `4`); a sealer needs several. Raise it with `LimitMEMLOCK=` in a systemd unit,
  `--ulimit memlock=<soft>:<hard>` for a container, or `CAP_IPC_LOCK` on
  Linux. Windows has no such limit: `VirtualLock` fails once the process's
  minimum working-set size is reached.
- `CAP_IPC_LOCK` lifts the limit only in the initial user namespace. In a
  rootless container a finite soft limit still binds: raise the limit itself.
  Where `/proc/self/uid_map` cannot be read, the budget checks assume that it
  binds.
- `mlock` keeps pages out of swap, not out of a hibernation image or a VM
  snapshot: disable hibernation and restrict snapshots on hosts that hold
  keys.
- On AIX, Solaris and illumos `mlock` needs privilege; an unprivileged process
  cannot create enclaves there.

## First run

Start from an empty directory:

```sh
mkdir hello-memory && cd hello-memory
go mod init example.com/hello-memory
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

Save this as `main.go`:

```go
package main

import (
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
	material := []byte("correct horse battery staple")
	e, err := enclave.NewMemory(material) // material is wiped
	if err != nil {
		return err
	}
	defer e.Destroy()

	fmt.Println("caller's slice wiped:", material[0] == 0)
	return e.WithBytes(func(b []byte) error {
		fmt.Println("borrowed length:", len(b)) // never keep b past the callback
		return nil
	})
}
```

Run it with `go run .`. It prints:

```text
caller's slice wiped: true
borrowed length: 28
```

The feature's own tests, and how to run them from a clone, are in
[engineering.md](engineering.md#test-strategy).

## Bring existing material in

The samples below are fragments of a function that returns an `error`.

```go
// keyPEM and certPEM are your own PEM-encoded key and certificate.
e, err := enclave.NewMemory(keyPEM) // keyPEM is wiped, on every path but a refusal of a read-only slice
if err != nil {
	return err
}
defer e.Destroy()

err = e.WithBytes(func(key []byte) error {
	cert, err := tls.X509KeyPair(certPEM, key)
	_ = cert // use cert here; never keep `key` past this callback
	return err
})
```

`e` is a `ByteAccess`, the type you hold and pass around; optional behaviour
such as `Freeze` is reached with `enclave.As` (below).

`tls.X509KeyPair` decodes the key into ordinary heap memory, so `cert` holds a
copy this package does not protect.

If you must keep your buffer (you do not own it), use
`NewMemoryCopy(src)` and wipe `src` yourself as soon as you can — the
heap copy is outside every protection this package gives.

Runnable forms: [`NewMemory`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-NewMemory)
and [`NewMemoryCopy`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-NewMemoryCopy).

## Generate material in place

Material that is about to be created should never touch the heap:

```go
e, err := enclave.NewMemorySized(32)
if err != nil {
	return err
}
defer e.Destroy()

if err := e.WithBytes(func(key []byte) error {
	_, err := io.ReadFull(rand.Reader, key) // straight into locked pages
	return err
}); err != nil {
	return err
}

// Make the pages read-only. A refused Freeze leaves the enclave WRITABLE,
// so check the error. The constructor returns a ByteAccess; Freeze is the
// Freezer capability of the enclave behind it.
var f enclave.Freezer
if !enclave.As(e, &f) {
	return errors.New("enclave cannot be frozen")
}
if err := f.Freeze(); err != nil {
	return err
}
```

Finish the fill before sharing the enclave with other goroutines; two borrows
writing at once is a data race. Runnable form:
[`NewMemorySized`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-NewMemorySized).

## Read and compare

- `WithBytes(fn)` — the only way to read. Do not retain the slice and do not
  call back into the same enclave from `fn`. A string-only API gets the borrowed
  bytes converted inside `fn`, knowing that string cannot be wiped.
- `EqualTo(b)` — returns `(bool, error)`: `(false, nil)` means "did not
  match", and a destroyed enclave returns `ErrEnclaveDestroyed`. The time
  taken does not depend on the contents, but it does reveal whether the lengths
  differ; compare fixed-length values (digests) if the length is secret.

There is no accessor that hands out a slice beyond a borrow: a slice that
outlives the lock is unmapped under its reader by `Destroy` or `WipeAll`.
String material comes in as `NewMemory([]byte(s))`.

## Release

`defer e.Destroy()` is the right default. Pass the `ByteAccess` the constructor
returned around; every copy of it is the same enclave, so `Destroy` through
any one ends them all. When you want to know what happened:

```go
if err := e.Destroy(); err != nil {
	switch {
	case errors.Is(err, enclave.ErrReleasedWithoutWipe):
		// Pages are gone; the environment denies mprotect (seccomp/sandbox).
	case errors.Is(err, enclave.ErrLockedMemoryUnavailable):
		// Kernel refused the release; pages are still held.
		// Call Destroy again later; a shutdown WipeAll also retries it.
	}
}
```

Runnable form: `ExampleHandle_destroy` in [`example_test.go`](../../example_test.go).

`Destroy` returns an error matching `ErrEnclaveCorrupted` if the guard canary
or a guard page was overwritten, after wiping the material and releasing the
pages. If the kernel also refuses the release, the error matches
`ErrLockedMemoryUnavailable` too, and calling `Destroy` again retries it. Treat
corruption as a security incident: something wrote into memory it did not own,
and every other key in the process is in its reach. A `defer e.Destroy()` that discards
the error does not lose it: the next `WipeAll` reports it in its `SweepError`.
A size that is a whole number of pages leaves no room for a canary; an
underflow there faults on the guard page instead.

## Fork children

On Linux, enclave pages are excluded from `fork(2)` children
(`MADV_DONTFORK`): a forked child has no mapping there, so touching an enclave
in the child faults rather than reading the material. The package applies no
fork exclusion on any other platform: a forked child there has a copy of the
enclave's pages.

## Harden the process (opt-in)

Importing the package changes no process state. `HardenProcess` applies the
process-wide protections; it is never called by the package, so call it from
`main` if your deployment accepts the trade-offs.

```go
func main() {
	if report, err := enclave.HardenProcess(); err != nil {
		log.Printf("process hardening: %v (applied: %+v)", err, report)
	}
	// ...
}
```

It does two things, and reports each one that took:

- **Lowers `RLIMIT_CORE` to 0, soft and hard** (every platform but Windows).
  No core files are written, and child processes inherit the limit, so a tool
  your binary runs will not write core files either, and cannot raise the
  limit back without privilege. On Linux hosts whose `core_pattern` pipes to a
  collector, `RLIMIT_CORE` is ignored; enclave pages are still excluded per
  mapping.
- **Marks the process non-dumpable** (Linux). That buys no core dump of any
  kind (piped collectors included), and no `ptrace` attach or `/proc/<pid>/mem`
  read by other processes of the same uid. It costs same-uid debuggers (`dlv
  attach`, `gdb -p`), profilers and crash collectors, and `/proc/<pid>` entries
  become owned by root, so same-uid monitoring that reads `maps`, `fd` or
  `environ` loses access. The flag carries into `fork` children and is reset by
  `execve`.

Every step is attempted even if another fails. A step the kernel refuses, or that
does not read back in effect, gives an error matching
`ErrProcessHardeningFailed`, and the report still names each step that took.

On Windows it returns `ErrProcessHardeningUnsupported`; govern crash dumps with
host policy. `CoreDumpsDisabled` reports what the last `HardenProcess` did to
the core limit:

```go
if err := enclave.CoreDumpsDisabled(); err != nil {
	log.Printf("core dumps not disabled process-wide: %v", err)
}
```

It returns nil once the limit is zero and an error matching
`ErrCoreDumpLimitFailed` when lowering it failed. Before `HardenProcess` it
returns `ErrCoreDumpLimitNotApplied`; on Windows, always
`ErrCoreDumpLimitUnsupported`.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `ErrLockedMemoryUnavailable` from a constructor | `RLIMIT_MEMLOCK` reached (or the minimum working-set size on Windows, or no privilege on AIX/Solaris/illumos), or a sandbox denies `mlock`/`madvise` | Raise the limit; destroy enclaves you no longer need; budget them ([locked-memory-budget](../locked-memory-budget/user.md)). |
| `ErrSourceReadOnly` from `NewMemory` | `data` is memory the process cannot write, such as a frozen enclave's view inside `WithBytes`; it was left as it was | Use `NewMemoryCopy`. |
| `ErrEmptyEnclave` from `NewMemory` or `NewMemoryCopy` | The slice is empty | Check that the material was read before you store it. |
| `ErrInvalidSize` | `NewMemorySized(n)` with `n <= 0` or absurdly large | Fix the size computation. |
| `ErrEnclaveDestroyed` on an enclave you did not destroy | A shutdown `WipeAll` ran, or the constructor raced one | Stop workers before the shutdown sweep. |
| `ErrReleasedWithoutWipe` from `Destroy` | `mprotect` denied by seccomp or a sandbox, on a frozen enclave | Allow `mprotect` on the process's own memory. The pages were released (never swapped; zeroed by the kernel before reuse), but the in-process wipe was skipped. It does not match `ErrLockedMemoryUnavailable`, which means the pages are still held. |
| Process crashes (SIGSEGV) reading a slice | A slice kept past `WithBytes` outlived the enclave | Use `WithBytes`; never retain borrowed slices. |
| Process crashes writing through a slice | Writing to a frozen enclave — including one `Sealed.Open` returned, which is always frozen | Writes are only for sized enclaves, inside `WithBytes`, before `Freeze`; to edit opened plaintext, copy it into your own sized enclave inside the borrow. |
| `ErrEnclaveCorrupted` from `Destroy` or `WipeAll` | Buffer underflow or memory corruption elsewhere | Treat as a security incident; find the writer. |
| Build error `undefined: go_enclave_does_not_support_this_GOOS` | Unsupported GOOS (js, wasip1, plan9) | Not supported by design. |

## Upgrading

Migration guidance lives in one place: [Upgrading](../README.md#upgrading).
