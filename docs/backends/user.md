# Backends — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-28
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

A backend is what holds an enclave's material. Locked memory, the
[memory enclave](../memory-enclave/user.md), is the default. This module also
ships the [linux-secretmem](../linux-secretmem/user.md) backend
(`enclave.NewSecretMemory`). Hardware backends ship as their own modules:
[arm-trustzone](#arm-trustzone), [amd-sev-snp](#amd-sev-snp) and [intel-tdx](#intel-tdx)
today. A sealer can keep its keys in a backend
(`WithBackend`) and `Sealed.OpenIn` can open into one; see
[sealing](../sealing/user.md) ([architecture](architecture.md)).

## Prerequisites

None for locked memory: it is always registered, under
`enclave.LockedMemoryBackendName` (`"locked-memory"`). A hardware backend needs
its module and the hardware. Go 1.27.5 or later.

## Install

Start from an empty directory:

```sh
go mod init example.com/app
go get github.com/jeremyhahn/go-enclave@v0.13.14-alpha
```

The root module holds locked memory and linux-secretmem. Each hardware backend
is its own module, installed by its own `go get` line (see its section below).

## Run it on any host

This program lists the registered backends, lets `Detect` pick one, looks up
locked memory by name, and opens and destroys one enclave. It needs no
hardware. Save it as `main.go`:

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/jeremyhahn/go-enclave"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	fmt.Println("registered:", enclave.BackendNames())

	backend, results := enclave.Detect(ctx)
	for _, r := range results {
		fmt.Printf("probed %s: rank %d, err %v\n", r.Backend, r.Rank, r.Err)
	}
	fmt.Println("detected:", backend.Name())

	named, err := enclave.Lookup(enclave.LockedMemoryBackendName)
	if err != nil {
		return err
	}
	fmt.Println("looked up:", named.Name())

	h, err := enclave.NewMemory([]byte("example key material")) // wipes the slice
	if err != nil {
		return err
	}
	fmt.Printf("handle from %s, %d bytes\n", h.Backend().Name(), h.Size())
	return h.Destroy()
}
```

`go run .` prints:

```text
registered: [locked-memory]
probed locked-memory: rank 0, err <nil>
detected: locked-memory
looked up: locked-memory
handle from locked-memory, 20 bytes
```

## Register a backend and select it by name

Nothing registers itself. Construct the backend in `main` and register it, so
configuration can name it. With a hardware module, here
[intel-tdx](#intel-tdx), which works only inside a TDX trust domain:

```go
a, err := enclave.NewAllocator(1 << 20)
if err != nil {
	return err
}
b, err := inteltdx.New(a) // registered as "tdx"; refuses outside a TD
if err != nil {
	return err
}
if err := enclave.Register(b); err != nil {
	return err
}

backend, err := enclave.Lookup(cfg.Backend) // e.g. "tdx" or "locked-memory"
if err != nil {
	return err
}
```

`enclave.BackendNames()` lists what is registered; log it at startup.

To let go-enclave pick instead of configuration, call `enclave.Detect(ctx)`
after registering: it selects the most secure registered backend this host
can run, locked memory when no other can
([backend detection](../backend-detection/user.md)). `Detect` considers only
a backend that is a `Prober`. The amd-sev-snp and intel-tdx backends are not,
so `Detect` never selects them: select them by name.

## Ask what a handle can do

Every enclave is an `enclave.Handle`: `Size`, `IsAlive`, `Destroy` and
`Backend`. Anything else is a capability; test for it with a type assertion:

```go
if ba, ok := h.(enclave.ByteAccess); ok {
	if err := ba.WithBytes(func(b []byte) error { return use(b) }); err != nil {
		return err
	}
}
if signer, ok := h.(crypto.Signer); ok {
	sig, err := signer.Sign(rand.Reader, digest, crypto.SHA256)
	if err != nil {
		return err
	}
	return send(sig) // use and send are your own
}
```

Material in a secure element never reaches the process, so its handles sign
(`crypto.Signer`), decrypt (`crypto.Decrypter`) or seal (`enclave.AEAD`)
instead of offering their bytes. No backend in this repository returns such a
handle today: every handle of those named on this page is an
`enclave.ByteAccess`. Once a handle is destroyed, each of those
operations returns `enclave.ErrEnclaveDestroyed`.

## Reach a backend's own API

A backend's type is its native API. Operations the seam does not name, such as
signing that takes a context or ECDH key agreement, live there. Reach it with
a type assertion, or with `enclave.As` when the value may wrap it:

```go
var tz *armtrustzone.Backend
if enclave.As(backend, &tz) {
	kp := tz.KeyProtector() // seals with the trusted application's key
	// …
}
```

`backend` here is the value `armtrustzone.Connect` returned. `enclave.As`
reports false for a registered `armtrustzone.Connector`, which holds no session,
and for a `*armtrustzone.VaultBackend`; for the latter, use it as the target type
and read its embedded `Backend` field.

## Check a backend you wrote

Run the conformance suite from your backend's tests:
[backend conformance](../backend-conformance/user.md).

## arm-trustzone

`github.com/jeremyhahn/go-enclave/backends/armtrustzone` reaches OP-TEE on
Arm through the Linux TEE driver (`/dev/tee0`), in pure Go
([design](architecture.md#arm-trustzone)). It needs Linux, an OP-TEE kernel driver
and the trusted application whose interface engineering describes
([the TA interfaces](engineering.md#the-arm-trustzone-ta-interfaces)). On Linux
without the driver `Connect` returns `*armtrustzone.DeviceError`, and on any
other system `*armtrustzone.PlatformError` (with `WithVaultGroup`, the
group check runs first and can return `*VaultGroupError`). Its handles are byte-access memory
enclaves filled from the TEE's random number generator. Install it with
`go get github.com/jeremyhahn/go-enclave/backends/armtrustzone@v0.13.0-alpha`.


```go
b, err := armtrustzone.Connect("/dev/tee0") // opens a session, probes the TA
if err != nil {
	return err
}
defer b.Close()
h, err := b.Random(ctx, 32) // 32 bytes from the secure world
if err != nil {
	return err
}
defer h.Destroy() // runs before b.Close
```

To register it by name without connecting, pass `armtrustzone.Connector{}` to
`enclave.Register`. After `Lookup`, assert the backend to
`armtrustzone.Connector` and call its `Connect`. `Connector` is no
`Prober`, so `Detect` passes it over; for `Detect` to select the backend,
register the connected `*armtrustzone.Backend`, which probes the TA and ranks
2. A failure of the device or the TA is the module's typed error:
`*DeviceError` (the device or an ioctl failed, or the TEE is not GlobalPlatform
compliant; `Op` says which step),
`*SessionError` (the TA is missing or refused the session), `*InterfaceError`
(the TA reports an interface other than version 1 with flags 0), `*CommandError`
(the TA failed), `*ShortRandomError` (the TA did not return the number of random
bytes asked for, fewer or more), `*SizeError`
(`Random` of fewer than 1 byte) and `ErrBackendClosed`. `Random` also returns the
context's error, and the root module's errors when it cannot lock the handle's
memory, such as `enclave.ErrLockedMemoryUnavailable`. The `Origin` field of a
`*SessionError` or `*CommandError` says which layer answered: `OriginAPI`,
`OriginComms`, `OriginTEE` or `OriginTrustedApp`.

### Keep items in the vault

The vault is on `main` and not yet in a released module: `v0.13.0-alpha` has no
`WithVaultGroup`, and its `Connect` takes the device path alone.

With a vault group, `Import` stores material in the vault trusted
application's secure-world RAM, and each read copies it into a locked buffer
for the callback only. Create a dedicated group whose only member is the
service account that runs your process, and pass its gid:

```go
b, err := armtrustzone.Connect("/dev/tee0", armtrustzone.WithVaultGroup(vaultGID))
if err != nil {
	return err // *VaultGroupError when another account is in the group
}
defer b.Close() // wipes the live items
vb, err := b.Vault() // the *VaultBackend, which imports
if err != nil {
	return err
}
h, err := vb.Import(ctx, key, enclave.WithPurpose(enclave.PurposeMaterial)) // key is wiped; a read-only one is refused (enclave.ErrSourceReadOnly)
if err != nil {
	return err
}
defer h.Destroy() // runs before b.Close
```

`Connector{Options: []armtrustzone.Option{armtrustzone.WithVaultGroup(gid)}}`
does the same when registered, and its `Connect` returns the
`*VaultBackend`. The gid is never taken from the process by default: without
the option no vault session opens, the `*Backend` has no `Import`, and
`Vault` returns `ErrVaultGroupUnset`. `Connect` reads `/etc/group` and `/etc/passwd` first
and refuses with `*VaultGroupError` (`ErrVaultGroupRefused`), naming the
group and the extra member, when any other account is in the group by the
member list of any group record with its gid or by its primary gid, or when
the group or a database cannot be read. The check reads those local files
only, not NSS sources such as LDAP or sssd: keep the vault group and its
account in the local files. Give the group no password (`!` in
`/etc/gshadow`): with one, `newgrp` admits any account that knows it, and
the check does not read `/etc/gshadow`. `Close` waits for every call in
flight, an `Import`'s store included, and has no time limit if the trusted
application hangs.

`Import` needs a purpose: without one it returns `enclave.ErrInvalidImport`, as
it does for an AES-256-GCM key that is not 32 bytes. A full store is
`ErrVaultFull`. With `PurposeMaterial`, an item above 4096 bytes is
`ErrVaultItemSize` and an empty one `enclave.ErrEmptyEnclave`. Reading an item the
vault no longer holds returns `ErrVaultItemUnknown`; destroying its handle
succeeds.

The vault's boundary is the service account: every process in the group can
list and fetch the group's items. Binding items to one executable waits on
the Linux TEE core, which refuses the application logins today.
`enclave.WipeAll` wipes vault items only when the connected `*Backend` or
`*VaultBackend` is itself registered. It does not reach them through a
registered `Connector` or from an unregistered backend: there, call `Sweep` or
`Close`. Check the error `Close` returns. An item whose wipe failed stays in
the vault, readable by the group, until the device reboots, the trusted
application's instance ends or the vault's maintenance identity wipes it; its
handle can no longer remove it. The vault TA ships from trusted-firmware `v0.5.2-alpha`;
the test fixture is pinned to `v0.4.2-alpha`, which has no vault TA, so the
vault path has run only against the fake TEE
([vault storage](architecture.md#arm-trustzone-vault-storage)).

### Seal keys with the TA

`(*Backend).KeyProtector()` is an `enclave.KeyProtector` whose key never
leaves the trusted application: `Protect` seals with the TA's SEAL command and
`Unprotect` opens with UNSEAL. Give it to a sealer:

```go
b, err := armtrustzone.Connect("/dev/tee0")
if err != nil {
	return err
}
defer b.Close() // the sealer's calls fail with ErrBackendClosed after this
s, err := enclave.NewSealer(enclave.WithKeyProtector(b.KeyProtector())) // ModePerOperation
if err != nil {
	return err
}
defer s.Destroy()
```

A blob opens only on the device and TA that sealed it. The TA release the
test fixture pins (`v0.4.2-alpha`) does not have SEAL and UNSEAL. The
`v0.5.2-alpha` release's [`tfw_ta.h`](../reference/tfw_ta.h) defines
`TFW_TA_CMD_SEAL` and `TFW_TA_CMD_UNSEAL` (lines 29 and 31); a fixture run at
`v0.5.2-alpha`, still to come, is the evidence that its TA answers them. Against
a TA without them, `Connect` and `Random` work but the first seal fails with a
`*CommandError` for command `0x3`.

## amd-sev-snp

`github.com/jeremyhahn/go-enclave/backends/amdsev` is the backend for a
process inside an AMD SEV-SNP guest ([design](architecture.md#amd-sev-snp)). Its handles
are the root's locked-memory enclaves, drawn on the allocator you give it;
what it adds is the claim, `enclave.Confiner`, whose `ConfinesProcess`
reports true and which it holds with `CapabilityConfine` beside
`CapabilityImport`. `New` returns `enclave.ErrAllocatorNotConstructed` for a
nil allocator. It registers under `amdsev.Name`, `"sev-snp"`. Its `Import`
returns the allocator's errors, such as `enclave.ErrBudgetExhausted`; only over
an `enclave.Allocator` of your own, whose handles lack byte access or freezing,
does it return an `*enclave.CapabilityError`, with `"sev-snp"` as its `Backend`.
Install it with `go get github.com/jeremyhahn/go-enclave/backends/amdsev@v0.13.0-alpha`.
Construct it in `main` and register it:

```go
a, err := enclave.NewAllocator(1 << 20)
if err != nil {
	return err
}
b, err := amdsev.New(a) // refuses outside an SEV-SNP guest
if err != nil {
	return err // errors.Is(err, amdsev.ErrSNPGuestUnavailable)
}
if err := enclave.Register(b); err != nil {
	return err
}
```

`New` returns the backend only when the guest kernel answers for SNP, through
`/dev/sev-guest` or else the configfs-tsm `sev_guest` provider, and the
guest's policy forbids debugging. On the host, in a plain KVM guest, in an SEV
or SEV-ES guest without SNP, in an SNP guest whose policy allows debugging and
on any system but Linux it returns a nil backend and a
`*amdsev.GuestError`, and nothing claims confinement. It is no `Prober`, so
`Detect` never selects it. To require the claim, test the backend for
`enclave.Confiner`:

```go
c, ok := b.(enclave.Confiner)
if !ok || !c.ConfinesProcess() {
	return errors.New("this program must run inside an SEV-SNP guest")
}
```

The claim covers the host: SNP encrypts the guest's memory, so the host and
its hypervisor cannot read the process's pages. It does not cover the guest
itself: the guest kernel, guest root and `ptrace` inside the guest reach the
material as they would outside a confidential VM. It does not attest the
guest; evidence and the SNP derived key are go-xkms's.

## intel-tdx

`github.com/jeremyhahn/go-enclave/backends/inteltdx` is the backend for a
process inside an Intel TDX trust domain, a TD ([design](architecture.md#intel-tdx)). Its
handles are the root's locked-memory enclaves, drawn on the allocator you give
it; what it adds is the claim, `enclave.Confiner`, whose `ConfinesProcess`
reports true. It is also an `enclave.Importer`. Construct it in `main` and
register it; it registers under `inteltdx.Name`, `"tdx"`. Its `Import` returns
the allocator's errors, such as `enclave.ErrBudgetExhausted`; only over an
`enclave.Allocator` of your own, whose handles lack byte access or freezing, does
it return an `*enclave.CapabilityError`, with `"tdx"` as its `Backend`. Install it
with `go get github.com/jeremyhahn/go-enclave/backends/inteltdx@v0.13.0-alpha`:

```go
a, err := enclave.NewAllocator(1 << 20)
if err != nil {
	return err
}
b, err := inteltdx.New(a) // refuses outside a TD
if err != nil {
	return err // errors.Is(err, inteltdx.ErrTDXGuestUnavailable)
}
if err := enclave.Register(b); err != nil {
	return err
}
```

`New` returns `enclave.ErrAllocatorNotConstructed` for a nil allocator. It
returns the backend only when `/dev/tdx_guest` opens and answers
`TDX_CMD_GET_REPORT0` with a TDREPORT whose `REPORTTYPE.TYPE` is `0x81` (TDX)
and whose `TDINFO.ATTRIBUTES` has the `DEBUG` bit clear; a CPUID flag is never
taken as proof. On the host, in a plain VM, in an AMD guest, in a TD launched
with `DEBUG` set and off Linux it returns a nil backend and a
`*inteltdx.GuestError`, and nothing claims confinement. It is no `Prober`, so
`Detect` never selects it. To require the claim, test the backend for
`enclave.Confiner` as for [amd-sev-snp](#amd-sev-snp).

The claim covers the host: the TD's private memory is encrypted with a key the
host never holds, and the TDX module, not the host's VMM, keeps its page tables
and CPU state. It does not cover the TD itself: the guest kernel, guest root
and `ptrace` inside the TD reach the material as they would outside a
confidential VM. It does not attest the TD: the TDREPORT is read only for its
type and attributes and is not returned; evidence is go-xkms's.

A program in a confidential VM that registers neither
[amd-sev-snp](#amd-sev-snp) nor intel-tdx keeps its usual backend, and nothing
claims confinement. Attestation and confidential-VM sealing are go-xkms's
(its `confidential-vm-provider` feature).

## Troubleshooting

| Error | Cause and fix |
|---|---|
| `ErrInvalidBackend` | `Register` got a nil backend, or a name that is not 1 to 64 bytes of `a-z`, `0-9`, `-` and `.`, starting and ending with a letter or digit. |
| `*BackendExistsError` | The name is taken. Register each backend once, in `main`; `"locked-memory"` is always taken. |
| `*BackendNotRegisteredError` | `Lookup` of a name nobody registered: the configuration names a backend `main` did not register. |
| `*CapabilityError` | The handle or backend lacks what the operation needs, such as byte access to a secure element's key. Choose a backend that provides it; nothing falls back silently. |
| `*armtrustzone.CommandError` with `Command` `0x3` (code `0xffff000a` or `0xffff0006`) from a seal | The trusted application has no SEAL command. Install a TA release that has SEAL and UNSEAL. |
| `enclave.ErrSealedAuthentication` from an open through the arm-trustzone `KeyProtector` | The blob was sealed by another device or TA, or was altered. It cannot be opened here; re-seal from source on this device. |
| `*armtrustzone.DeviceError` with `Op` `open` | The TEE device is missing (no OP-TEE driver in the kernel) or refused this process. Load the OP-TEE driver, and give the service account read-write access to the device through the device's group. |
| `*armtrustzone.VaultGroupError` | The vault group given to `WithVaultGroup` is not in `/etc/group`, the group or account database cannot be read, or an account other than the process's own is in the group. Correct the group: the check fails closed, and no session opens until it passes. |
| `amdsev.ErrSNPGuestUnavailable`, `*GuestError` `Op` `open` on `/dev/sev-guest` | The device is missing (`ENOENT`: the host, a plain KVM guest, an SEV or SEV-ES guest without SNP) or refused this process (`EACCES`: it is root-only by default). Give the process read-write access to the device: run as root, or grant its group through a udev rule. Run it inside an SEV-SNP guest whose kernel has `CONFIG_SEV_GUEST`. The configfs-tsm step creates a directory under `/sys/kernel/config/tsm/report`, which normally needs root. `Next` carries the configfs-tsm step's refusal. |
| `*GuestError` `Op` `report` | `SNP_GET_REPORT` failed, or the firmware answered with a non-zero status or a report of the wrong size (`ErrReportRefused`). Check the guest kernel and the host firmware. |
| `*GuestError` `Op` `policy` (`ErrDebugPolicy`) | The guest was launched with the `DEBUG` policy bit, so the host can decrypt its memory. Launch it with debugging off. When the report came from configfs-tsm, this error is the `Next` of the device step's: match it with `errors.Is(err, amdsev.ErrDebugPolicy)`. |
| `*GuestError` `Op` `mkdir`, `provider` (`ErrWrongProvider`), `privlevel`, `inblob`, `outblob` or `rmdir` | The configfs-tsm step failed at that step, after the device step: configfs or `CONFIG_TSM_REPORTS` is missing, the provider is not `sev_guest` (a TDX guest), or the report could not be read or has the wrong size (`ErrReportRefused`). It is the device step's `Next`. |
| `*GuestError` `Op` `platform` | Not Linux: the module builds everywhere, but only a Linux SEV-SNP guest can run it. |
| `enclave.ErrAllocatorNotConstructed` from `amdsev.New` or `inteltdx.New` | `New` got a nil allocator. Pass one from `enclave.NewAllocator`. |
| `inteltdx.ErrTDXGuestUnavailable`, `*inteltdx.GuestError` `Op` `open` on `/dev/tdx_guest` | The device is missing (the host, a plain VM, an AMD guest: the kernel registers it only in a TD) or refused this process (it is root-only by default). Give the process read-write access to the device: run as root, or grant its group through a udev rule. Run it inside a TD. |
| `*inteltdx.GuestError` `Op` `report` | `TDX_CMD_GET_REPORT0` failed. Check the guest kernel and the TDX module. |
| `*inteltdx.GuestError` `Op` `reporttype`, cause `*inteltdx.ReportTypeError` | The report's `REPORTTYPE.TYPE` is not `0x81`; `Type` carries the byte it has. The device answered for something other than a TD. |
| `*inteltdx.GuestError` `Op` `attributes` (`inteltdx.ErrDebugTD`, `*inteltdx.AttributesError`) | The TD was launched with the `DEBUG` attribute, so the host's VMM can read its memory. `Attributes` carries the field; launch the TD with debugging off. |
| `*inteltdx.GuestError` `Op` `platform` | Not Linux: the module builds everywhere, but only a Linux TD can run it. |

## Test it

Contributors run `make test-backends` and `make integration-test-backends`
(Docker) for this feature, `make test-backend-modules` for the backend
modules' unit tests, and `make integration-test-amd-sev`, as root on an AMD
SEV host, for the `amdsev` hardware run.

## Upgrading

See [Upgrading](../README.md#upgrading).
