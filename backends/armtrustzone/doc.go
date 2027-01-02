// Package armtrustzone is go-enclave's arm-trustzone backend: random bytes
// from a trusted application in OP-TEE, the secure world of Arm TrustZone,
// delivered into memory enclave handles.
//
// It is pure Go over the Linux TEE subsystem's ioctl interface on /dev/tee0
// (include/uapi/linux/tee.h) with the GP TEE Client API's semantics, so it
// builds with CGO_ENABLED=0 into a static linux/arm64 binary. On other
// platforms it compiles, and [Connect] returns a [PlatformError]. With
// [WithVaultGroup] the vault group check runs first there too, and a refusal
// is its [VaultGroupError] instead.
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
// [VaultBackend.Import] keeps items in its secure-world RAM; each read copies
// the item into a locked buffer for the callback only. The gid is
// configuration, never the effective gid by default: without it no vault
// session opens and [Backend.Vault] returns [ErrVaultGroupUnset].
//
// Random bytes and vault items move directly between the trusted application
// and the caller's or the handle's buffer when the driver can register that
// buffer's pages as shared memory. When it cannot, as with secretmem pages,
// they pass through the driver's own shared memory, in normal-world RAM, on
// an import and on each read of an item as well as in [Backend.Random]; that
// memory is wiped before it is released, also when the call fails.
//
// The value that imports is the one that claims to. [Backend] has no Import
// method, so a backend without a vault session is no [enclave.Importer] and
// its backend capabilities are Probe and Sweep. [VaultBackend] embeds the
// [Backend] and adds Import; [Backend.Vault] returns it once a vault session
// opened, [Connector.Connect] returns it in place of the [Backend], and
// [enclave.As] on the [Backend] finds it. Handles report the [Backend] as
// their maker either way:
//
//	b, err := armtrustzone.Connect("/dev/tee0", armtrustzone.WithVaultGroup(gid))
//	vb, err := b.Vault()
//	h, err := vb.Import(ctx, key, enclave.WithPurpose(enclave.PurposeMaterial))
//
// With [WithVaultGroup], before any session opens, Connect reads /etc/group
// and /etc/passwd and refuses with a [VaultGroupError] ([ErrVaultGroupRefused]) when an account
// other than the effective uid's is in the group, or the group or a database
// cannot be read; it reads those local files only, not NSS sources. The vault
// boundary is that service account: every process in the group can list and
// fetch its items. Application-bound login is the end state once the Linux
// TEE core supports it; it refuses those logins today. A full store is
// [ErrVaultFull] and a read of an item the vault does not hold
// [ErrVaultItemUnknown].
// With PurposeMaterial, an item over 4096 bytes is [ErrVaultItemSize] and an
// empty one [enclave.ErrEmptyEnclave]. [Backend.Sweep] waits for no call in
// flight; [Backend.Close] waits out a read in flight and wipes the live items.
//
// The design is docs/backends/architecture.md, section arm-trustzone.
package armtrustzone
