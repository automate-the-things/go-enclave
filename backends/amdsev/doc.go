// Package amdsev is the go-enclave backend for a process running inside an
// AMD SEV-SNP guest.
//
// The platform encrypts the guest's memory against the host, so the whole
// process, its heap included, lies inside the trust boundary. The backend's
// handles are the root package's locked-memory enclaves; what it adds is
// [enclave.Confiner]: ConfinesProcess reports true, so a Sealer given the
// backend with [enclave.WithBackend] satisfies
// [enclave.WithRequireKeyScheduleErasure] in a build that does not erase key
// schedules.
//
// [New] proves SNP from userspace before it returns a backend: the guest's
// SEV-SNP device must answer an SNP_GET_REPORT request on /dev/sev-guest, or a
// configfs-tsm report entry must name the sev_guest provider and return a
// report, and the report's POLICY must have the DEBUG bit clear. A CPUID or
// /proc/cpuinfo flag is never taken as proof. On a host, a plain VM, an
// SEV or SEV-ES guest without SNP, an SNP guest whose report's POLICY has the
// DEBUG bit set, or a platform other than Linux, New returns an error matching
// [ErrSNPGuestUnavailable]. Inside an SNP guest, New also returns an error
// matching [ErrSNPGuestUnavailable] to a process that may neither open the
// device nor create the configfs-tsm entry: by default the device is open to
// root only, and creating the entry normally needs root.
//
// Attestation and key protection are not in this module: the report is read
// only for its size and policy, its signature is not verified, and it is not
// returned.
//
// Importing the package registers nothing; main calls enclave.Register with
// the backend New returns.
package amdsev
