# backends/tpm

The go-enclave TPM 2.0 `KeyProtector` provider, module
`github.com/jeremyhahn/go-enclave/backends/tpm`. It is its own module and
requires a released go-enclave root, so the root module gains no dependency on
`github.com/google/go-tpm`. On platforms other than Linux it compiles, and
`Open` returns a `*PlatformError`.

A `Sealer` built with it seals each data-encryption key into a TPM sealed-data
object under a transient ECC P-256 storage primary. The provider serves
`enclave.ModePerOperation` only. The design is the
[TPM provider](../../docs/sealing/architecture.md#tpm-provider).

**Planned for removal.** This provider is to be removed from go-enclave, and
its callers move to go-xkms
([removal](../../docs/SPEC.md#key-operation-api-removal)). Nothing has changed
yet; the release that removes it adds its steps to
[Upgrading](../../docs/README.md#upgrading).

## Install

The module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/tpm@v0.13.0-alpha
```

## Device

`tpm.Open("")` opens the kernel's TPM resource manager, `/dev/tpmrm0`. The
process needs read and write access to it:

```sh
ls -l /dev/tpmrm0
```

## First run

The program needs `/dev/tpmrm0`, read and write access to it, and a few pages
of locked memory within the soft `RLIMIT_MEMLOCK` (`ulimit -S -l`). It seals 32
random bytes, opens them again and prints their length.

Save this as `main.go` in the module where you ran the install step (start one
with `go mod init example.com/app` before it):

```go
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"time"

	"github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backends/tpm"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	tp, err := tpm.Open("") // /dev/tpmrm0
	if err != nil {
		return err
	}
	defer tp.Close()
	sealer, err := enclave.NewSealer(enclave.WithKeyProtector(tp))
	if err != nil {
		return err
	}
	defer sealer.Destroy()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	material := make([]byte, 32)
	if _, err := rand.Read(material); err != nil {
		return err
	}
	sealed, err := sealer.Seal(ctx, material) // wipes material
	if err != nil {
		return err
	}
	defer sealed.Destroy()

	opened, err := sealed.Open(ctx)
	if err != nil {
		return err
	}
	defer opened.Destroy()
	fmt.Println("opened bytes:", opened.Size())
	return nil
}
```

```sh
go run .
```

Without the device it exits 1 with an error matching
`tpm.ErrDeviceUnavailable`:

```text
tpm: the TPM device is unavailable: open "/dev/tpmrm0": open /dev/tpmrm0: no such file or directory
```

The provider makes no persistent object: every call derives the parent from the
owner hierarchy's seed and flushes it before it returns. A call whose flush the
TPM refuses fails, and the next call or `Close` releases what it left.
Clearing the TPM changes the seed, and every blob sealed before then is
refused with an error matching `enclave.ErrSealedAuthentication`.

## Tests

From the repository root, the unit tests of every backend module, this one
included:

```sh
make test-backend-modules
```

`providertest` against the provider on a throwaway `swtpm`, on the host. It
needs `swtpm` and `swtpm-tools` installed, and listens on loopback ports 2321
and 2322; set `SWTPM_PORT` and `SWTPM_CTRL_PORT` to use others:

```sh
make integration-test-tpm
```
