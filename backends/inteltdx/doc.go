// Package inteltdx is the go-enclave backend for a process running inside an
// Intel TDX trust domain (TD).
//
// The TDX module encrypts the TD's private memory with a key the host never
// holds and keeps the TD's page tables and CPU state from the host's VMM, so
// the whole process, its heap included, lies inside the trust boundary. The
// backend's handles are the root package's locked-memory enclaves; what it
// adds is [enclave.Confiner]: ConfinesProcess reports true.
//
// [New] proves the TD from userspace before it returns a backend: the TDX
// guest device, /dev/tdx_guest, must open and answer TDX_CMD_GET_REPORT0 with
// a TDREPORT whose REPORTTYPE.TYPE is 0x81 (TDX) and whose TDINFO.ATTRIBUTES
// has the DEBUG bit clear. A CPUID flag is never taken as proof. On a host, a
// plain VM, an AMD guest, for a report that is not a TDX report, in a TD
// launched with DEBUG set, or off Linux, New returns an error matching
// [ErrTDXGuestUnavailable]. Inside a TD, New also returns an error matching
// [ErrTDXGuestUnavailable] to a process that may not open the device, which is
// open to root only by default.
//
// Attestation and key protection are not in this module: the TDREPORT is read
// only for its report type and attributes, its MAC is not checked, and it is not returned.
//
// Importing the package registers nothing; main calls enclave.Register with
// the backend New returns.
package inteltdx
