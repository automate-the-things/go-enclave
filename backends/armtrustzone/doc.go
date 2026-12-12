// Package armtrustzone is go-enclave's arm-trustzone backend: random bytes
// from a trusted application in OP-TEE, the secure world of Arm TrustZone,
// delivered into memory enclave handles.
//
// It is pure Go over the Linux TEE subsystem's ioctl interface on /dev/tee0
// (include/uapi/linux/tee.h) with the GP TEE Client API's semantics, so it
// builds with CGO_ENABLED=0 into a static linux/arm64 binary. On other
// platforms it compiles, and [Connect] returns a [PlatformError].
//
// [Connect] opens a session with the trusted application
// (interface version 1) and checks its interface with GET_INFO;
// [Backend.Random] fills a handle with GET_RANDOM. Register a [Connector] with
// [enclave.Register] to make the backend discoverable by name:
//
//	if err := enclave.Register(armtrustzone.Connector{}); err != nil { ... }
//	b, err := armtrustzone.Connect("/dev/tee0")
//	h, err := b.Random(ctx, 32)
//
// With [WithVaultGroup], [Connect] also opens a session on the vault
// trusted application with GROUP login on a dedicated group, and
// [Backend.Import] keeps items in its secure-world RAM; each read copies the
// item into a locked buffer for the callback only. The gid is configuration,
// never the effective gid by default: without it no vault session opens and
// every vault operation returns [ErrVaultGroupUnset]. Before any session
// opens, Connect reads /etc/group and /etc/passwd and refuses with a
// [VaultGroupError] ([ErrVaultGroupRefused]) when an account other than the
// effective uid's is in the group, or the group or a database cannot be
// read; it reads those local files only, not NSS sources. The vault boundary is that service account: every process in the
// group can list and fetch its items. Application-bound login is the end
// state once the Linux TEE core supports it; it refuses those logins today.
// A full store is [ErrVaultFull], an item outside 1 to 4096 bytes
// [ErrVaultItemSize] and an item the vault does not hold
// [ErrVaultItemUnknown]. [Backend.Sweep] never waits; [Backend.Close] waits
// out a read in flight and wipes the live items.
//
// The design is docs/backends/arm-trustzone-design.md.
package armtrustzone
