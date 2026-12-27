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
stays. The provider needs a trusted application that has the SEAL and UNSEAL
commands; `Connect` does not check for them, and `Protect` fails without them.

## Install

The module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/armtrustzone@v0.13.0-alpha
```

## Device

The backend talks to OP-TEE through `/dev/tee0`. Check that it exists and that
the process can open it read-write:

```sh
ls -l /dev/tee0
```

## First run

The program needs `/dev/tee0`, permission to open it read-write, the trusted
application installed in OP-TEE, and one page of locked memory within the soft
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
application, and `Backend.Vault` returns a `VaultBackend` whose `Import` stores
material in the vault trusted application's secure-world RAM and wipes the
caller's slice; it refuses a slice in read-only memory with
`enclave.ErrSourceReadOnly` and leaves it as it was. A read of the handle copies
the item into a locked normal-world buffer that is destroyed when the read
returns.

`gid` names a dedicated group that the process belongs to. `Connect` refuses it
with a `*VaultGroupError` when the group has a member other than the process's
own account. Every process in the group can list and fetch the items, so the
boundary is that account.

## Tests

From the repository root, the unit tests of every backend module, this one
included:

```sh
make test-backend-modules
```

`backendtest` against the backend, in the guest of the pinned OP-TEE fixture
image. It needs Docker. The `providertest` run against the `KeyProtector` is
skipped there, because the pinned trusted application has no SEAL
([why](../../docs/backends/engineering.md#seal-on-the-pinned-ta)), and no vault
test runs, because the image holds no vault trusted application:

```sh
make integration-test-arm-trustzone
```
