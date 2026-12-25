# backends/armtrustzone

The go-enclave arm-trustzone backend, module
`github.com/jeremyhahn/go-enclave/backends/armtrustzone`: random bytes from a
trusted application in OP-TEE, the secure world of Arm TrustZone, delivered
into memory enclave handles. It is its own module and requires a released
go-enclave root. It is pure Go over the Linux TEE subsystem, so it builds with
`CGO_ENABLED=0`. On other platforms it compiles, and `Connect` returns a
`*PlatformError`.

The design is [arm-trustzone](../../docs/backends/architecture.md#arm-trustzone);
its interfaces and tests are in
[engineering](../../docs/backends/engineering.md#arm-trustzone).

The module also ships a sealing provider, `(*Backend).KeyProtector`.
**Planned for removal:** that provider is to be removed from go-enclave, and
its callers move to go-xkms
([removal](../../docs/SPEC.md#key-operation-api-removal)). The backend itself
stays.

## Install

The module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/armtrustzone@v0.13.0-alpha
```

## Device

The backend talks to OP-TEE through `/dev/tee0`. Check that it exists and that
the process can open it:

```sh
ls -l /dev/tee0
```

## First run

The program needs `/dev/tee0`, permission to open it, the trusted application
installed in OP-TEE, and one page of locked memory within the soft
`RLIMIT_MEMLOCK` (`ulimit -S -l`). It prints the length of the random bytes,
never the bytes.

Save this as `main.go` in the module where you ran the install step (start one
with `go mod init example.com/app` before it):

```go
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jeremyhahn/go-enclave/backends/armtrustzone"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	b, err := armtrustzone.Connect("/dev/tee0")
	if err != nil {
		return err
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h, err := b.Random(ctx, 32) // a memory enclave handle filled by the trusted application
	if err != nil {
		return err
	}
	defer h.Destroy()
	fmt.Println("random bytes held:", h.Size())
	return nil
}
```

```sh
go run .
```

Without the device it exits 1 with an error matching
`armtrustzone.ErrDeviceUnavailable`:

```text
armtrustzone: the TEE device is unavailable: "/dev/tee0": open: open: no such file or directory
```

`Random` allocates normal-world pages and fills them from the trusted
application, so those bytes stay readable by the normal-world process and
kernel. To make the backend discoverable by name, register a `Connector` with
`enclave.Register(armtrustzone.Connector{})`.

## The vault

The vault is on `main` and not yet in a released module: `v0.13.0-alpha` has
no `WithVaultGroup`, and its `Connect` takes the device path alone. On `main`,
`Connect(path, WithVaultGroup(gid))` also opens a session on the vault trusted
application, and `Backend.Vault` returns a `VaultBackend` whose `Import` keeps
material in the vault trusted application's secure-world RAM.

## Tests

From the repository root, the unit tests of every backend module, this one
included:

```sh
make test-backend-modules
```

`backendtest` and `providertest` against the backend, in the guest of the
pinned OP-TEE fixture image. It needs Docker:

```sh
make integration-test-arm-trustzone
```
