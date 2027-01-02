# Backend detection — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

`enclave.Detect` picks the most secure [backend](../backends/user.md) this
host can run from those `main` registered. It falls back to locked memory when
no other is usable, and it says why it passed each other backend over
([architecture](architecture.md)).

## Prerequisites

None for locked memory: it is always registered, and its probe always
succeeds. The probe locks nothing, so a host that refuses the lock is reported
by the constructor that asks for it. Any other backend must be registered first, and it takes part only if it is an
`enclave.Prober` (it reports a rank and probes the host). Of the shipped
backends, locked memory (rank 0), linux-secretmem (rank 1) and the
arm-trustzone module's connected `*armtrustzone.Backend` (rank 2) are
Probers. The `amdsev` and `inteltdx` backends are not, so `Detect` never
selects them; select them by name with `enclave.Lookup`. Go 1.27.5 or later.

## Install

Start from an empty directory:

```sh
go mod init example.com/app
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

## Detect the backend at startup

Register what you link in, then call `Detect` once from `main`. Nothing
detects on import. This program registers linux-secretmem, which the root
module ships, and prints what `Detect` found. Save it as `main.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jeremyhahn/go-enclave"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	alloc, err := enclave.NewAllocator(16 << 20)
	if err != nil {
		return err
	}
	b, err := enclave.NewSecretMemory(alloc)
	switch {
	case errors.Is(err, enclave.ErrMemfdSecretUnavailable):
		// Not a Linux build with memfd_secret: nothing to register.
	case err != nil:
		return err
	default:
		if err := enclave.Register(b); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	backend, results := enclave.Detect(ctx)
	for _, r := range results {
		fmt.Printf("%s: rank %d, unusable: %v\n", r.Backend, r.Rank, r.Err)
	}
	fmt.Println("selected:", backend.Name())
	return nil
}
```

On a Linux host with `memfd_secret`, `go run .` prints:

```text
linux-secretmem: rank 1, unusable: <nil>
locked-memory: rank 0, unusable: <nil>
selected: linux-secretmem
```

Where the host refuses `memfd_secret`, the secretmem line carries the
`*ProbeError`, and locked memory is selected. Hand the selection on, for
example to a sealer with `enclave.NewSealer(enclave.WithBackend(backend), ...)`.
A sealer that holds a root key (`ModeRootKey`, the default) needs a backend
that is locked memory or an `enclave.Importer`; for any other, `NewSealer`
returns a `*CapabilityError` for `"import"`. The `*armtrustzone.Backend` is no
`Importer`; the `*armtrustzone.VaultBackend` that its `Vault` method returns
is, and it is a Prober of the same rank.

`ctx` reaches every backend's probe, so bound it with a deadline when a probe
may wait on a device. A probe that gives up when `ctx` ends makes its backend
unusable for that call. With only locked memory registered, `Detect` returns
`enclave.DefaultBackend()`. Runnable form, with nothing registered:
[`Detect`](https://pkg.go.dev/github.com/jeremyhahn/go-enclave#example-Detect).

## Require a hardware backend

`Detect` never fails: locked memory is a valid result. If a deployment must
not run without hardware, compare the selection with the name of the one
hardware backend it requires, and stop on anything else. For the arm-trustzone
module:

```go
if backend.Name() != armtrustzone.Name { // "arm-trustzone"
	return errNoHardwareEnclave // your own typed error
}
```

Refusing only locked memory is not enough: linux-secretmem is software
protection, and `Detect` selects it on a host that has no hardware backend.

Before `Detect`, register the `*armtrustzone.Backend` that
`armtrustzone.Connect` returns, or its `*armtrustzone.VaultBackend`. A registered `armtrustzone.Connector` is not a
Prober, so `Detect` never selects it.

The `amdsev` and `inteltdx` backends are not Probers either, so this check can
never pass for them. A deployment that needs one checks the error of its `New`
(`amdsev.New` or `inteltdx.New`) and stops when it is not nil.

## Make a backend you wrote detectable

Implement `Rank() int` and `Probe(ctx context.Context) error` beside `Name`.
Rank above 0 when the backend is more secure than locked memory.
linux-secretmem ranks 1, so a backend that holds material outside the
process's own memory, such as a TEE or a secure element, ranks more than 1. Probe returns
nil when this host can run it and your own typed error when it cannot, such as
a missing device or a denied permission. Claim `enclave.CapabilityProbe` in the
[conformance suite](../backend-conformance/user.md), which checks that the
rank is fixed and that the probe gives one verdict, also when called
concurrently.

## Troubleshooting

| In a `ProbeResult.Err` | Cause and fix |
|---|---|
| `*ProbeError` (`ErrBackendUnavailable`) | The backend's probe says this host cannot run it; `Cause` is its reason, such as a missing device, firmware or permission, or the end of `ctx`. Fix the host, allow a longer deadline, or accept the fallback. |
| `*CapabilityError` for `"probe"` | The backend is no `Prober`, so `Detect` cannot rank it. Select it by name with `enclave.Lookup` instead. |
| nil, yet another backend was selected | It was usable and outranked, or tied with a backend that comes first: locked memory, then the name first in byte order. |

A hardware backend that does not appear in the results at all was not
registered before `Detect` was called.

## Test it

Contributors run `make test-backend-detection` for the unit tests and
`make integration-test-backend-detection` for the integration suite, which
needs Docker.

## Upgrading

See [Upgrading](../README.md#upgrading).
