# go-enclave

[![Go Reference](https://pkg.go.dev/badge/github.com/jeremyhahn/go-enclave.svg)](https://pkg.go.dev/github.com/jeremyhahn/go-enclave)
[![CI](https://github.com/jeremyhahn/go-enclave/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jeremyhahn/go-enclave/actions/workflows/ci.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/jeremyhahn/go-enclave)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

Locked, guarded memory for key material in Go, with sealing at rest.

A memory enclave, held as a `ByteAccess`, is a region of locked memory that
holds sensitive material such as private keys, credentials, passphrases and
tokens for its whole lifetime in the process. `Sealed` holds the same kind of
material encrypted at rest, and decrypts it into a fresh memory enclave only
while a caller has it open.

The package is meant to sit at the bottom of a dependency graph, so that every
library that handles key material can share one implementation.

## Features

The [specification](docs/SPEC.md#features) lists every feature and its status.

- **Memory enclaves.** Each enclave is `mlock`ed, fenced by inaccessible guard
  pages, checked by a random canary, kept out of core dumps where the kernel
  allows it, and wiped on `Destroy`, which returns `ErrReleasedWithoutWipe`
  when the kernel refuses the access the wipe needs. `Freeze` makes an enclave
  read-only. Every mapping failure is a typed error that touches no other
  enclave.
- **Process hardening.** `HardenProcess`, which only `main` calls, lowers the
  core-dump limit to zero and, on Linux, marks the process non-dumpable.
  Windows has neither step and returns `ErrProcessHardeningUnsupported`.
- **Admission control.** An `Allocator` admits each enclave made through it
  against a budget of page-rounded locked bytes before it allocates, so a
  budget below `RLIMIT_MEMLOCK` keeps those callers from exhausting it. The
  binary installs one process allocator with `SetAllocator` and libraries draw
  on it with `ProcessAllocator`. `NewMemory`, `NewMemoryCopy`,
  `NewMemorySized` and `Sealed.Open` allocate outside any budget.
- **Sealing.** `Sealed` holds an AES-256-GCM envelope. `Open` decrypts it into
  a fresh, frozen memory enclave, and `OpenIn` into a backend the caller names.
  A `Sealer` seals under a key provider, in
  `ModeRootKey` or `ModePerOperation`. Providers ship for software
  (`NewSoftwareProvider`), TPM 2.0 ([`backends/tpm`](backends/tpm)) and
  OP-TEE on Arm TrustZone ([`backends/armtrustzone`](backends/armtrustzone)).
  The TPM and OP-TEE providers are to be removed, and their callers move to
  go-xkms ([planned](docs/SPEC.md#key-operation-api-removal)).
- **Backends.** A small `Backend` and `Handle` core with optional
  capabilities, found with `As`. Backends are registered by name with
  `Register`; importing the package registers nothing. `Detect` probes the
  registered backends and returns the most secure one the host can run, or
  the locked-memory backend when none ranks higher.
- **linux-secretmem.** `NewSecretMemory` returns a backend whose pages are
  `memfd_secret(2)` memory: locked, out of core dumps, removed from the
  kernel's direct map, and refused to `ptrace` and `/proc/<pid>/mem`.
- **arm-trustzone.** The `backends/armtrustzone` backend fills enclave handles
  with random bytes from an OP-TEE trusted application. The vault is on `main`
  and not yet in a released `backends/armtrustzone`: connected with
  `WithVaultGroup`, its `VaultBackend` is an `Importer`: `Import` stores
  material in the vault trusted application's secure-world RAM. The vault
  path has run only against a fake TEE, because the pinned OP-TEE fixture
  carries no vault trusted application. Conformance and benchmarks over vault
  handles on a fixture that carries it, and figures from i.MX 95 hardware,
  remain.
- **Confiners.** The `backends/amdsev` and `backends/inteltdx` backends
  (`New`) claim `Confiner` for a process inside an AMD SEV-SNP guest or an
  Intel TDX trust domain, and refuse with a typed error elsewhere and in a
  guest that allows debugging.
- **Shutdown sweep.** `WipeAll(ctx)`, called at exit, wipes every live enclave
  that nothing is borrowing. It waits for a borrowed one until `ctx` ends, then
  leaves it in place and counts it in the result.
- **Conformance suites.** `providertest.TestProvider` checks a key provider
  and `backendtest.TestBackend` checks a backend, each against the contract
  the package relies on.
- **FIPS 140-3 mode.** Sealing uses only approved algorithms (AES-256-GCM, and
  HKDF with SHA-256, SHA-384 or SHA-512 as `WithKEKDerivation` selects) and runs under Go's native FIPS 140-3 module in strict mode
  (`GODEBUG=fips140=only`, tested with `GOFIPS140=v1.26.0` and with
  `GOFIPS140=latest`). This is tested compatibility, not
  a validation ([details](docs/sealing/engineering.md#fips-140-3)).
  `fips140=only` is a testing aid: a deployment builds with `GOFIPS140` set
  to a module version whose certificate it has checked and runs with
  `GODEBUG=fips140=on` ([a validated deployment](docs/sealing/engineering.md#fips-140-3)).

## Install

No release is final yet: there is no plain `vX.Y.Z` tag, so name
the version. In a new module:

```sh
mkdir hello-enclave && cd hello-enclave
go mod init example.com/hello-enclave
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

Requires Go 1.27.5 or later. The root module depends only on
`golang.org/x/sys`. Four backend modules live under `backends/`. Each is its
own Go module that requires a released root module, so the root module never
pulls one in:

| Module | What it is |
|---|---|
| [`backends/amdsev`](backends/amdsev) | The backend for a process inside an AMD SEV-SNP guest; it claims `Confiner` |
| [`backends/inteltdx`](backends/inteltdx) | The backend for a process inside an Intel TDX trust domain; it claims `Confiner` |
| [`backends/tpm`](backends/tpm) | The TPM 2.0 `KeyProtector` provider for a `Sealer` |
| [`backends/armtrustzone`](backends/armtrustzone) | The OP-TEE backend on Arm TrustZone and its `KeyProtector`; the vault is on `main`, not yet released |

Each backend module has one release so far, `v0.13.0-alpha`:

```sh
go get github.com/jeremyhahn/go-enclave/backends/tpm@v0.13.0-alpha           # adds github.com/google/go-tpm
go get github.com/jeremyhahn/go-enclave/backends/armtrustzone@v0.13.0-alpha  # pure Go, no cgo
go get github.com/jeremyhahn/go-enclave/backends/amdsev@v0.13.0-alpha        # pure Go, no cgo
go get github.com/jeremyhahn/go-enclave/backends/inteltdx@v0.13.0-alpha      # pure Go, no cgo
```

## Check the locked-memory limit

Every enclave is locked memory, counted against the process's
`RLIMIT_MEMLOCK`. Check the soft limit in the shell that runs the program:

```sh
ulimit -Sl
```

It prints KiB, or `unlimited`. Raise it with `ulimit -S -l 2048`, up to the hard
limit (`ulimit -Hl`); in a systemd unit set `LimitMEMLOCK=`, and for a
container pass `--ulimit memlock=`. The
[prerequisites](docs/memory-enclave/user.md#prerequisites) say how much an
enclave needs.

## Quick start

Save this as `main.go` in the module made above:

```go
package main

import (
	"fmt"
	"log"

	enclave "github.com/jeremyhahn/go-enclave"
)

func main() {
	secret := []byte("correct horse battery staple")
	e, err := enclave.NewMemory(secret) // secret is wiped on every path; a read-only one is refused
	if err != nil {
		log.Fatal(err)
	}
	defer e.Destroy()

	fmt.Println("caller's slice wiped:", secret[0] == 0)
	if err := e.WithBytes(func(b []byte) error {
		fmt.Println("borrowed length:", len(b)) // never keep b past the callback
		return nil
	}); err != nil {
		log.Print(err)
	}
}
```

Run it:

```sh
go run .
```

```
caller's slice wiped: true
borrowed length: 28
```

The fragments below show the rest of the API. Each but the last, which goes in
`main`, is part of a function that returns an `error`. `ctx`, `keyPEM`,
`certPEM` and `credential` are your own, and most imports are left out.

```go
import "github.com/jeremyhahn/go-enclave"

// Bring existing material in. keyPEM is wiped on every path, except a
// read-only source, which is refused (ErrSourceReadOnly).
e, err := enclave.NewMemory(keyPEM)
if err != nil {
	return err
}
defer e.Destroy()

if err := e.WithBytes(func(key []byte) error {
	cert, err := tls.X509KeyPair(certPEM, key)
	if err != nil {
		return err
	}
	_ = cert // use it here; the borrow ends with the callback
	return nil
}); err != nil {
	return err
}
```

Generate new material straight into locked memory, then make it read-only:

```go
k, err := enclave.NewMemorySized(32)
if err != nil {
	return err
}
defer k.Destroy()

if err := k.WithBytes(func(b []byte) error {
	_, err := io.ReadFull(rand.Reader, b)
	return err
}); err != nil {
	return err
}
var f enclave.Freezer // NewMemorySized returns a ByteAccess; Freeze is a capability
if !enclave.As(k, &f) {
	return errors.New("not freezable")
}
if err := f.Freeze(); err != nil { // a refused Freeze leaves it writable
	return err
}
```

Seal material that is used only now and then:

```go
s, err := enclave.NewSealed(ctx, credential) // credential is wiped
if err != nil {
	return err
}
defer s.Destroy()

p, err := s.Open(ctx) // plaintext decrypted into locked pages
if err != nil {
	return err
}
defer p.Destroy() // open late, destroy early
```

Seal under a TPM instead of a software key. The process needs read and write
access to the TPM resource manager; check it with `ls -l /dev/tpmrm0`:

```go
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

s, err := sealer.Seal(ctx, credential) // credential is wiped
if err != nil {
	return err
}
defer s.Destroy()
```

Sweep at shutdown, in `main` and never in a library, with a deadline taken
then:

```go
defer func() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if n, err := enclave.WipeAll(ctx); n != 0 || err != nil {
		log.Printf("enclave: %d still held at exit: %v", n, err)
	}
}()
```

## Platforms

Linux (including Android), the BSDs, darwin, iOS, illumos, Solaris, AIX and
Windows compile. Any other GOOS (js, wasip1, plan9) fails to compile. Only
Linux runs the tests; every other platform is build-only
([test status](docs/memory-enclave/engineering.md#test-status)). On AIX,
Solaris and illumos `mlock` needs a privilege an ordinary process lacks. The per-OS
lock primitive, core-dump exclusion and `CoreDumpsDisabled()` result are in the
[platform contract](docs/memory-enclave/engineering.md#platform-contract).

The linux-secretmem backend needs Linux on 386, amd64, arm64, loong64, riscv64
or s390x, and a kernel that allows `memfd_secret`. The arm-trustzone backend
needs Linux with the TEE subsystem (`/dev/tee0`). The TPM, AMD SEV-SNP and
Intel TDX modules compile elsewhere and work only on Linux.

## Documentation

The [documentation index](docs/README.md) links the feature pages, the
[specification](docs/SPEC.md) lists every feature and its status, and the
[roadmap](ROADMAP.md) says what is done and what comes next. Each feature folder
under `docs/` holds `user.md`, `architecture.md`, `engineering.md` and
`api.md`; `docs/build-and-release/` holds `engineering.md` alone.
[`docs/reference/`](docs/reference/README.md) holds the text of each standard
the code implements, and `docs/plans/` the plans for planned work. Breaking changes
between releases are in [Upgrading](docs/README.md#upgrading). The API
reference is on [pkg.go.dev](https://pkg.go.dev/github.com/jeremyhahn/go-enclave).

## Development

```sh
make build                       # compile every package of the root module
make test                        # unit tests of every module, with the race detector
make docker-run CMD='make test'  # the same tests in the pinned toolchain image (needs Docker)
```

`make test` needs a soft `RLIMIT_MEMLOCK` of at least 2 MiB; see
[unit-test prerequisites](CONTRIBUTING.md#unit-test-prerequisites). The other
build targets, changelog fragments and naming rules are in
[CONTRIBUTING.md](CONTRIBUTING.md).

## Security

The threat model, meaning what each type protects against and what it does
not, is in
[docs/memory-enclave/architecture.md](docs/memory-enclave/architecture.md#trust-boundaries)
and
[docs/sealing/architecture.md](docs/sealing/architecture.md#what-each-mode-buys-against-a-live-memory-reader).
Report a vulnerability privately, never in a public issue, as
[SECURITY.md](SECURITY.md) describes. It also lists supported versions, scope
and the disclosure policy.

## License

Copyright 2026 Jeremy Hahn. Licensed under the Apache License, Version 2.0.
See [LICENSE](LICENSE).

Two sets of files keep their own licence: the copies of published standards
and interface headers in [docs/reference/](docs/reference/README.md), each
under the licence its publisher gave it, and
`build/docker/devcontainer/seccomp-userns.json`, adapted from the default
seccomp profile of the [Moby project](https://github.com/moby/moby) (Apache
License, Version 2.0, copyright Docker, Inc. and the Moby contributors).
Neither is part of a built package.
