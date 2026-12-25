# backends/amdsev

The go-enclave backend for a process running inside an AMD SEV-SNP guest.
It is its own module and requires a released go-enclave root.

The platform encrypts guest memory against the host, so the whole process
lies inside the trust boundary. The backend's handles are the root package's
locked-memory enclaves; it adds `enclave.Confiner`, whose `ConfinesProcess`
reports true.

## Install

The module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/amdsev@v0.13.0-alpha
```

## Device

Inside an SEV-SNP guest the kernel provides `/dev/sev-guest`, root-only by
default. Check that it exists and that the process can open it:

```sh
ls -l /dev/sev-guest
```

## First run

The program needs an SEV-SNP guest and permission to open `/dev/sev-guest`, so
run it as root unless you changed the device's mode. It registers the backend
and prints its name.

The program itself locks no memory. Handles made through the backend do: they
count against the allocator's budget, 1 MiB here, and against the soft
`RLIMIT_MEMLOCK` (`ulimit -S -l`).

Save this as `main.go` in the module where you ran the install step (start one
with `go mod init example.com/app` before it):

```go
package main

import (
	"fmt"
	"os"

	"github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backends/amdsev"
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
	b, err := amdsev.New(a) // errors.Is(err, amdsev.ErrSNPGuestUnavailable) off SNP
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
`amdsev.ErrSNPGuestUnavailable`. Where the device does not exist, the message
starts:

```text
amdsev: not an SEV-SNP guest: open "/dev/sev-guest": open /dev/sev-guest: no such file or directory
```

The rest of it is the configfs-tsm step's error.

## Detection

`New` proves SNP from userspace before it returns:

1. `/dev/sev-guest` must open and answer `SNP_GET_REPORT` (requested at
   VMPL 3) with firmware status 0 and a 1184-byte report; else
2. a configfs-tsm entry under `/sys/kernel/config/tsm/report` must name the
   `sev_guest` provider and return a 1184-byte report from `outblob`.

Whichever step returns the report, `New` reads its `POLICY` field and
refuses when the `DEBUG` bit, bit 19, is set: a guest the host may debug has
memory the host can decrypt. That refusal is a `*GuestError` with `Op`
`policy` whose `Cause` is a `*PolicyError` matching `ErrDebugPolicy`; a
device report with `DEBUG` set is final, and `New` does not try configfs-tsm
after it. The report's signature is not verified and the report is not kept:
attestation is not in this module.

A CPUID or `/proc/cpuinfo` flag is never taken as proof. On a host, a plain
VM, or an SEV or SEV-ES guest without SNP, `New` returns a `*GuestError`
matching `ErrSNPGuestUnavailable`; `Op` names the failed step and `Next`
carries the configfs-tsm step's error. The device is root-only by default.

The backend is not an `enclave.Prober`: `Detect` never selects it, and
`main` registers it. Attestation and key protection are not in this module.

## Tests

Unit tests drive every detection branch through an unexported seam and run
`backendtest.TestBackend` on the success seam; no device is needed. From the
repository root, they run with the other backend modules' unit tests:

```sh
make test-backend-modules
```

The hardware suite boots a fresh guest per mode and a plain KVM control. It
runs as root, or with sudo, on an AMD EPYC host. The default,
`AMDSEV_GUESTS='sev sev-es'`, boots no SNP guest; on an SEV-SNP host name it:

```sh
sudo make integration-test-amd-sev AMDSEV_GUESTS=snp
```

A listed mode the host cannot run fails the run.
