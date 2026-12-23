# intel-tdx backend — design

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-23
> Conflicts with this document are defects. The module `backends/inteltdx` is canonical: where it and this document disagree, fix this document to match it. Its hardware suite, `backends/inteltdx/integration`, is planned and does not exist yet.
> The design and test plan of SPEC row [confiner-tdx](../SPEC.md#features): a backend that implements the [backend seam](architecture.md) and `Confiner` for a process inside an Intel TDX trust domain. It follows the shape of [amd-sev-snp](architecture.md#amd-sev-snp) and the owner's [decisions for the TDX, CCA and SGX confiners](confidential-vm.md#decisions-for-the-tdx-cca-and-sgx-confiners).

## Problem

A process in a virtual machine shares its memory with the hypervisor, the host
kernel and the host's devices. An Intel TDX (Trust Domain Extensions) trust
domain, a TD, closes those paths in hardware: the TD's private pages are
encrypted with a key the host never holds (TME-MK), and the TDX module, not
the host's VMM, owns the TD's page tables and CPU state. The memory enclave and
linux-secretmem already keep material locked, guarded and out of core dumps;
inside a TD the same pages are also out of the host's reach.

The backend seam has a capability for exactly this: `Confiner`
(`ConfinesProcess`), which reports that the process runs inside the
backend's boundary. This backend claims it inside a TD, and only where it is
true.

## Scope

- **In:** detecting, from userspace, that the process runs in a TD whose
  attributes forbid debugging; the backend seam and `Confiner`; handles that
  are the root module's locked-memory enclaves; `backendtest` inside a TD;
  proof that the host cannot find the material.
- **Out:** attestation of the TD (quotes, the DCAP collateral, verification)
  and key protectors. Both belong to go-xkms ([SPEC scope](../SPEC.md#scope)).
  The TDX module gives a TD no sealing key in any case
  ([TDX has no sealing key](confidential-vm.md#tdx-has-no-sealing-key)). The
  backend requests a TDREPORT only during detection, to read its own TD's
  attributes; it verifies nothing, returns no report and requests no quote.
- **Out:** Arm CCA and Intel SGX, which are the rows `confiner-cca` and
  `confiner-sgx`, and AMD SEV-SNP, which is `confiner-sev-snp`.

## Shape

- **A nested module, `backends/inteltdx`** (package `inteltdx`), with its own
  `go.mod`. It requires a released root module and `golang.org/x/sys` only,
  never the reverse, as `backends/amdsev` does
  ([out-of-tree backend](architecture.md#an-out-of-tree-backend)). The
  backend's name is `tdx`.
- **Files:** `doc.go`, `backend.go` (the backend, its handles and
  capabilities), `detect.go` (the detection steps and the attributes check,
  over the kernel calls below), `detect_linux.go` (the device and the ioctl),
  `detect_other.go` (the stub off Linux), `errors.go`, `README.md`, and unit
  tests beside them. The hardware suite is `backends/inteltdx/integration`,
  behind the build tag `inteltdx`, and lands in a later slice.
- **`New(a enclave.Allocator) (enclave.Backend, error)`** returns the backend
  only inside a TD whose attributes forbid debugging. Its handles draw on `a`;
  a nil `a` is `enclave.ErrAllocatorNotConstructed`. Nothing happens at import,
  and nothing is registered: `main` calls `enclave.Register` with the value
  `New` returned.
- **`newBackend(a, guestOS)`** does the work. `guestOS` is a struct of
  functions, the kernel calls detection makes (open the device, issue the
  report ioctl, close the device), as in `backends/amdsev`; `New` passes the
  real ones, and unit tests pass fakes, so every step and refusal is covered
  without a device.
- **Capabilities, exactly:** `CapabilityConfine` and `CapabilityImport`.
  `ConfinesProcess()` returns true: `New` succeeded only inside a TD the host
  cannot debug, whose private memory holds the whole process. The answer is
  fixed for the backend's life and never blocks, as `Confiner` requires.
- **Handles are the root's locked-memory enclaves** that the `Import` of the
  allocator `New` was given returns; the backend makes handles only through
  `Import`. TDX
  adds nothing per handle inside the TD: the guest kernel and guest root read
  the process's memory as they would outside a confidential VM
  ([why not a backend](confidential-vm.md#why-not-a-backend)). What the
  backend adds is the claim, which a caller can require with
  `enclave.As[enclave.Confiner]`.
- **Linux only.** On any other OS a stub compiles whose `New` returns the
  typed error below, so a cross-platform `main` that links the module builds
  everywhere. On Linux off amd64 no TDX guest device exists, and `New`
  refuses as it does on a host.

## Detecting a TD from userspace

`New` accepts the environment only when the guest kernel itself runs as a TD
and the TDX module reports attributes that forbid debugging. The interface is
the Linux TDX guest driver's user API, `include/uapi/linux/tdx-guest.h`
([copy](../reference/linux-uapi-tdx-guest.h)):

1. **Open `/dev/tdx_guest`** (`CONFIG_TDX_GUEST_DRIVER`, Linux 6.2) read-write.
   The kernel registers the device only when it runs as a TD; on the host, in
   a plain KVM guest and in an AMD guest the open fails (`ENOENT`). The device
   is root-only by default, and a process it refuses gets `EACCES`.
2. **Issue `TDX_CMD_GET_REPORT0`** (`_IOWR('T', 1, struct tdx_report_req)`)
   with a `struct tdx_report_req` whose `reportdata` is `TDX_REPORTDATA_LEN`
   (64) zero bytes. The kernel runs `TDCALL[TDG.MR.REPORT]` and fills
   `tdreport` with the `TDX_REPORT_LEN` (1024) byte TDREPORT. The ioctl returns
   0 on success and `EIO` when the TDCALL fails. `New` then closes the device.
3. **Check the report type.** `New` refuses a TDREPORT whose
   `REPORTMACSTRUCT.REPORTTYPE.TYPE`, byte 0 of the report, is not `0x81`
   (TDX; `0x00` is SGX and every other value is reserved). `SUBTYPE` and
   `VERSION` are not checked, so a module that raises `VERSION` is accepted.
4. **Check the attributes.** `New` reads the TD's `ATTRIBUTES` field from the
   TDREPORT's `TDINFO` and refuses when its `DEBUG` bit is set: a TD launched
   with it lets the host's VMM read and write the TD's private memory and CPU
   state through the TDX module's debug interface. The TDREPORT is produced
   by the TDX module inside the TD, so the host cannot rewrite the attributes
   in it.

The copied header defines the ioctl and the request struct but not the
TDREPORT's layout, which the Intel TDX module defines
([excerpt](../reference/intel-tdx-module-tdreport.h), pinned at the module's
source release `TDX_MODULE_2.0.20` in the
[reference index](../reference/README.md#intel-tdx-module)). The TDREPORT is
`REPORTMACSTRUCT` (256 bytes), `TEE_TCB_INFO` (239 bytes), 17 reserved bytes
and `TDINFO_STRUCT` (512 bytes), packed. `TDINFO.ATTRIBUTES` is the first
field of `TDINFO_STRUCT`: the 64-bit little-endian value at byte offset 512 of
the TDREPORT, bytes 512 to 519. Its bit 0 is `DEBUG`.

**No quote.** Detection needs only the local TDREPORT. A quote would need the
host's DCAP stack (the TD Quoting Enclave and QGS) and the configfs-tsm
`tdx_guest` provider, and is attestation, which is go-xkms's. A TD whose host
runs no quoting service is still confined, and `New` accepts it. The TDREPORT's
MAC is not checked, and the report is not kept or returned.

**Why a CPUID flag alone does not prove a TD.** A plain KVM guest's hypervisor
chooses the CPUID values the guest sees, and can report the TDX guest leaf.
Inside a TD the TDX module answers CPUID, but userspace cannot tell those
values from a hypervisor's. The guest kernel decides that it runs as a TD with
a `TDCALL`, and `/dev/tdx_guest` is how that decision reaches userspace, so
`New` never reads CPUID.

## Error contract

Every refusal is a typed error from the module's own `errors.go`, in the shape
the root uses ([errors.go](../../errors.go)):

| Failure | Error |
|---|---|
| `/dev/tdx_guest` cannot be opened: the host, a plain KVM guest, an AMD guest (`ENOENT`), or a process the device refuses (`EACCES`) | `*GuestError{Op: "open", Path: "/dev/tdx_guest", Cause}` matching `ErrTDXGuestUnavailable`; `Cause` the `*os.PathError` |
| `TDX_CMD_GET_REPORT0` fails (`EIO` from the TDCALL, or another errno) | `*GuestError{Op: "report", Path: "/dev/tdx_guest", Cause}`; `Cause` the `*os.SyscallError` |
| The TDREPORT's `REPORTTYPE.TYPE` is not `0x81` (TDX) | `*GuestError{Op: "reporttype", Cause}` matching `ErrTDXGuestUnavailable`; `Cause` a `*ReportTypeError` carrying the `TYPE` byte |
| The TDREPORT's `TDINFO.ATTRIBUTES` has `DEBUG` set | `*GuestError{Op: "attributes", Cause}`; `Cause` an `*AttributesError` matching `ErrDebugTD`, carrying the attributes |
| Not Linux | `*GuestError{Op: "platform", Cause: errors.ErrUnsupported}` matching `ErrTDXGuestUnavailable` |
| A nil allocator | `enclave.ErrAllocatorNotConstructed` |
| The allocator's `Import` fails (budget, `mlock`, invalid spec) | the root's typed error, unchanged |
| The handle the allocator's `Import` returns lacks byte access or freezing; `Import` destroys it | `*enclave.CapabilityError{Backend: "tdx", Capability: enclave.CapabilityBytes}` |

Every `*GuestError` names the refused step in `Op` and matches
`ErrTDXGuestUnavailable`. It has `Is` and `Unwrap`, which returns `Cause`, so
`errors.Is` also matches the errno and the cause's own sentinel. A refused
`New` returns a nil backend and claims nothing: no `Confiner` value ever exists
outside a TD the host cannot debug. A refusal never falls back to another
backend; the program's `Detect` or its own code chooses.

## Test plan

The backend is proven inside a real TD on an Intel Xeon with TDX. No simulator
or emulated platform stands in for it, and QEMU drives KVM on that CPU, never
TCG. Unit tests cover only what touches no device: every detection step and
refusal, including a TDREPORT with `DEBUG` set and one whose report type is not
TDX, through a fake `guestOS`, and the error texts and unwrapping. They run in
`make test-backend-modules` and need no
hardware.

The hardware suite follows the [amd-sev-snp test plan](engineering.md#amd-sev-snp-test-plan):

1. **Record the host:** the CPU family, model and stepping, the TDX module
   version, the host kernel version (KVM with TDX), and the QEMU and TDVF
   (OVMF with TDX support) versions, in the job log.
2. **A fresh, pinned guest image per run:** a TDVF build, a direct-boot guest
   kernel with `CONFIG_INTEL_TDX_GUEST` and `CONFIG_TDX_GUEST_DRIVER`, an
   initrd that carries the test binaries and runs them, and the kernel command
   line, each pinned by version and checksum. QEMU boots it as a TD with debug
   off. Each run boots a new TD and discards it.
3. **`backendtest` in the TD.** `backendtest.TestBackend` runs inside the TD as
   root, with `BackendCapabilities` exactly `CapabilityConfine` and
   `CapabilityImport`. It passes, `ConfinesProcess()` is true and stable, and
   the same run as a non-root user gets the `open` refusal.
4. **The host scan and its control.** In the TD the test holds a fresh random
   needle in an enclave from the backend; on the host, as root, the host scan
   of the VMM process's memory must not find it. The control boots the same
   image as a plain KVM guest, where the same scan must find it. The scan is
   the `integration/hostscan` package of the released `backends/amdsev`
   module, imported by test code only.
5. **The refusal cases.** `New` returns `ErrTDXGuestUnavailable` with the step
   named, and claims nothing, on the host, in a plain KVM guest, and in a TD
   launched with `DEBUG` set.

**Hardware.** A 5th Gen Xeon Scalable or Xeon 6 CPU, with TME-MK and TDX on in
the BIOS and the TDX module loaded; a host kernel with KVM TDX support; and a
QEMU that launches TDs. No quoting service is needed. No hardware is bought for
this work: the hardware suite waits until the owner provides a TDX host, and
until then the unit tests run.

**Acceptance.** The [SPEC row](../SPEC.md#features) names three
acceptances. Fixture acceptance: guest detection and the debug-policy refusal
pass against recorded trust-domain samples, and construction outside a TD
refuses with the typed error. The unit tests today drive detection with
TDREPORTs they build, through a fake `guestOS`; the tree holds no recorded
samples. Hardware acceptance: `backendtest` passes inside a TD with debugging
off on a host of the project's own, and construction refuses in a debuggable
TD; it waits for a TDX host, and `backendtest` has not run inside a TD. Cloud
acceptance: the same inside a provider's TDX guest, in a separately named job
that runs only when an account and a cost ceiling are configured; with none
configured it skips and says so, and neither fails nor passes. No workflow
runs either hardware or cloud job yet.

## What it does not do

- It does not attest, and no TDREPORT or quote leaves the backend. Evidence of
  the TD is go-xkms's.
- It does not derive or hold keys; TDX gives a TD no sealing key.
- It does not isolate inside the TD: the guest kernel, guest root and `ptrace`
  in the TD reach the material as they would outside a confidential VM.
- It does not protect what the program writes to a socket, disk or console:
  those pass through shared pages the host reads.

## References

- Linux `include/uapi/linux/tdx-guest.h`
  ([copy](../reference/linux-uapi-tdx-guest.h), pinned in the
  [reference index](../reference/README.md)): `TDX_CMD_GET_REPORT0`,
  `struct tdx_report_req`, `TDX_REPORTDATA_LEN` and `TDX_REPORT_LEN`.
- Linux `Documentation/virt/coco/tdx-guest.rst`: `/dev/tdx_guest`.
- Intel TDX module source release `TDX_MODULE_2.0.20`, `include/tdx_api_defs.h`
  ([excerpt](../reference/intel-tdx-module-tdreport.h), pinned in the
  [reference index](../reference/README.md#intel-tdx-module)): the TDREPORT,
  `TDINFO`, `ATTRIBUTES` and its `DEBUG` bit.
- [confidential-vm proposal](confidential-vm.md): the TDX kernel interfaces
  and the threat model, and the owner's decisions for this row.
