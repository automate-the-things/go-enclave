# backends/inteltdx

The go-enclave backend for a process running inside an Intel TDX trust
domain (TD). It is its own module and requires a released go-enclave root.

The TDX module encrypts the TD's private memory with a key the host never
holds, so the whole process lies inside the trust boundary. The backend's
handles are the root package's locked-memory enclaves; it adds
`enclave.Confiner`, whose `ConfinesProcess` reports true. A `Sealer` built on it
with `enclave.WithBackend` therefore passes
`enclave.WithRequireKeyScheduleErasure` on a build that does not erase AES key
schedules. The backend's name is `tdx`.

## Install

The module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/inteltdx@v0.13.0-alpha
```

## Device

Inside a TD a kernel with the `CONFIG_TDX_GUEST_DRIVER` driver provides
`/dev/tdx_guest`, root-only by default. Check that it exists and that the
process can open it read-write:

```sh
ls -l /dev/tdx_guest
```

## First run

The program needs a TD and permission to open `/dev/tdx_guest` read-write, so
run it as root unless you changed the device's mode. It registers the backend
and prints `registered: tdx`.

The program itself locks no memory. Handles made through the backend do: they
count against the allocator's budget, 1 MiB here, and against the soft
`RLIMIT_MEMLOCK` (`ulimit -S -l`), which the kernel does not enforce on a
process that holds `CAP_IPC_LOCK` in the initial user namespace, as root
normally does.

Save this as `main.go` in the module where you ran the install step (start one
with `go mod init example.com/app` before it):

```go
package main

import (
	"fmt"
	"os"

	"github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backends/inteltdx"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	a, err := enclave.NewAllocator(1 << 20)
	if err != nil {
		return err
	}
	if err := enclave.SetAllocator(a); err != nil { // one budget for the process
		return err
	}
	b, err := inteltdx.New(a) // errors.Is(err, inteltdx.ErrTDXGuestUnavailable) outside a TD
	if err != nil {
		return err
	}
	if err := enclave.Register(b); err != nil {
		return err
	}
	fmt.Println("registered:", b.Name())
	return nil
}
```

```sh
go run .
```

Anywhere else it exits 1 with an error matching
`inteltdx.ErrTDXGuestUnavailable`. Where the device does not exist:

```text
inteltdx: not an Intel TDX trust domain: open: open /dev/tdx_guest: no such file or directory
```

## Detection

`New` proves the TD from userspace before it returns:

1. `/dev/tdx_guest` must open read-write; the kernel registers it only when it
   runs as a TD, and it is root-only by default;
2. `TDX_CMD_GET_REPORT0`, with zero REPORTDATA, must return the 1024-byte
   TDREPORT;
3. the TDREPORT's `REPORTMACSTRUCT.REPORTTYPE.TYPE` (byte 0) must be `0x81`,
   TDX; and
4. the TDREPORT's `TDINFO.ATTRIBUTES` (the little-endian 64-bit value at byte
   512) must have its `DEBUG` bit, bit 0, clear.

A CPUID flag is never taken as proof. Every refusal is a `*GuestError`
matching `ErrTDXGuestUnavailable` whose `Op` names the step: `open`, `report`,
`reporttype` (its `Cause` a `*ReportTypeError` when the report's type is not
`0x81`), `attributes` (its `Cause` an `*AttributesError` matching
`ErrDebugTD`), or `platform` off Linux. A nil allocator returns
`enclave.ErrAllocatorNotConstructed` before any step runs. The TDREPORT's MAC
is not checked and the report is not kept or returned.

The backend is not an `enclave.Prober`: `Detect` never selects it, and
`main` registers it. Attestation and key protection are not in this module.

The design is [docs/backends/architecture.md](../../docs/backends/architecture.md#intel-tdx);
the TDREPORT layout is pinned in
[docs/reference](../../docs/reference/README.md#intel-tdx-module).

## Tests

Unit tests drive every detection step and refusal through an unexported seam
and run `backendtest.TestBackend` on the success seam; no device is needed.
From the repository root, they run with the other backend modules' unit tests:

```sh
make test-backend-modules
```

No hardware suite exists yet: a run inside a real TD is planned.
