package armtrustzone

import (
	"context"
	"errors"
	"sync"

	enclave "github.com/jeremyhahn/go-enclave"
)

// Name is the name the backend is registered under.
const Name = "arm-trustzone"

// rank places the backend above the secretmem backend: its random bytes come
// from the secure world, beyond the reach of this process's memory.
const rank = 2

// The trusted application's interface (tfw_ta.h). The backend calls GET_INFO
// and GET_RANDOM; SEAL and UNSEAL are used by the KeyProtector in protector.go.
const (
	taUUID             = "23751b49-3a76-4e49-b63c-e5853742fa1f"
	taCmdGetInfo       = 0x00000001 // TFW_TA_CMD_GET_INFO
	taCmdGetRandom     = 0x00000002 // TFW_TA_CMD_GET_RANDOM
	taInterfaceVersion = 1          // TFW_TA_INTERFACE_VERSION
	taInfoFlags        = 0          // TFW_TA_INFO_FLAGS
	taRandomMax        = 4096       // TFW_TA_RANDOM_MAX
)

// Backend is a session with the trusted application in OP-TEE, reached
// through the Linux TEE driver. It makes memory enclave handles filled with
// random bytes the secure world produced. Its methods are safe for concurrent
// use; calls to the TA are serialized on the session.
type Backend struct {
	c *client
	// vault is the vault TA's session, opened with GROUP login on the
	// configured gid; nil without [WithVaultGroup].
	vault *client
	// importer is this backend's [VaultBackend], set with vault: the value
	// that imports. nil without a vault session.
	importer *VaultBackend
	// live holds the handles not yet released, for Sweep and Close.
	live liveSet
	// imports is held shared by an Import from its store until its handle
	// is in live, and exclusively by Close to set closing, so every item
	// stored before Close is in live when Close sweeps.
	imports sync.RWMutex
	closing bool
}

// Connect opens the TEE device at endpoint (such as "/dev/tee0"), opens a
// session with the trusted application, and checks its interface with
// GET_INFO. A missing or refusing device is a [DeviceError], a missing TA or
// refused session a [SessionError], and an interface other than version 1 with
// flags 0 an [InterfaceError]. Close the Backend to end the session.
//
// With [WithVaultGroup] it first checks the group database and refuses with
// a [*VaultGroupError] before opening any session when the group has a
// member other than the process's own account; it then also opens a
// session with the vault TA, by its UUID, with GROUP login as that gid, and
// checks the vault's interface the same way; [Backend.Vault] then returns
// the [VaultBackend] that imports. Without it no vault session is opened,
// the Backend implements no Import, and [Backend.Vault] returns
// [ErrVaultGroupUnset].
func Connect(endpoint string, opts ...Option) (*Backend, error) {
	return connectWith(sessionOpener{ta: openClient, vault: openVaultClient}, endpoint, newConfig(opts))
}

// sessionOpener opens the two sessions a backend holds: the TA's and, on
// a gid, the vault's. Tests replace it with the fake TEE.
type sessionOpener struct {
	ta    func(endpoint string, uuid teecUUID) (*client, error)
	vault func(endpoint string, gid uint32) (*client, error)
}

// connectWith is [Connect] over open. The vault group is checked before
// any session opens; without a configured gid no vault session opens.
func connectWith(open sessionOpener, endpoint string, cfg config) (*Backend, error) {
	if cfg.vaultGIDSet {
		if err := checkVaultGroup(cfg.vaultGID, cfg.euid, cfg.groupPath, cfg.passwdPath); err != nil {
			return nil, err
		}
	}
	uuid, err := parseUUID(taUUID)
	if err != nil {
		return nil, err
	}
	c, err := open.ta(endpoint, uuid)
	if err != nil {
		return nil, err
	}
	b := &Backend{c: c}
	if err := b.Probe(context.Background()); err != nil {
		_ = c.close()
		return nil, err
	}
	if !cfg.vaultGIDSet {
		return b, nil
	}
	v, err := open.vault(endpoint, cfg.vaultGID)
	if err == nil {
		var version, flags uint64
		version, flags, err = v.getInfo(context.Background())
		if err == nil {
			err = checkInfo(version, flags)
		}
		if err != nil {
			_ = v.close()
		}
	}
	if err != nil {
		_ = c.close()
		return nil, err
	}
	b.vault = v
	b.importer = &VaultBackend{Backend: b}
	return b, nil
}

// Vault returns the backend's [VaultBackend], the value that implements
// [enclave.Importer], or [ErrVaultGroupUnset] when the backend was connected
// without [WithVaultGroup].
func (b *Backend) Vault() (*VaultBackend, error) {
	if b.importer == nil {
		return nil, ErrVaultGroupUnset
	}
	return b.importer, nil
}

// As sets target, a **[VaultBackend], to the backend's [VaultBackend] and
// reports whether it has one, so [enclave.As] finds the importing view of a
// backend connected with [WithVaultGroup].
func (b *Backend) As(target any) bool {
	p, ok := target.(**VaultBackend)
	if !ok || p == nil || b.importer == nil {
		return false
	}
	*p = b.importer
	return true
}

// Name is [Name].
func (b *Backend) Name() string { return Name }

// Rank is above the secretmem backend's.
func (b *Backend) Rank() int { return rank }

// Probe runs GET_INFO and accepts interface version 1 with flags 0 only. A
// ctx that ends stops the wait for the session and asks the TA to cancel a
// call under way, which still waits for the TA's answer; a nil ctx never ends.
func (b *Backend) Probe(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	version, flags, err := b.c.getInfo(ctx)
	if err != nil {
		return err
	}
	return checkInfo(version, flags)
}

// Random returns a memory enclave handle of n bytes filled by GET_RANDOM, in
// chunks of at most 4096 bytes. Each is written straight into the handle, or,
// when the driver cannot register the handle's pages, through driver shared
// memory that is cleared after each chunk. n below 1 is a [SizeError], refused
// before the TA is called. When Random returns an error, it returns no handle
// and the bytes already written are wiped. A ctx canceled during the last
// chunk can still give a handle, when the TA finishes that chunk anyway.
func (b *Backend) Random(ctx context.Context, n int) (enclave.Handle, error) {
	if n < 1 {
		return nil, &SizeError{N: n}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mem, err := enclave.NewMemorySized(n)
	if err != nil {
		return nil, err
	}
	err = mem.WithBytes(func(dst []byte) error { return b.c.fillRandom(ctx, dst, chunkPlan(n)) })
	if err != nil {
		if derr := mem.Destroy(); derr != nil {
			return nil, &enclave.CleanupError{Failure: err, Causes: []error{derr}}
		}
		return nil, err
	}
	h := &handle{ByteAccess: mem, backend: b}
	b.live.add(h)
	return h, nil
}

// Close wipes the live vault items, waiting out a read in flight on each,
// ends the TA session and the vault session, if one is open, and closes the
// device. It waits out a call in flight. A second Close, and any later call
// that reaches the TA, returns [ErrBackendClosed]. An item whose wipe fails
// may stay in the vault, and Close returns that error.
//
// Close leaves [Backend.Random] handles usable by design: their bytes are in
// normal-world locked memory, not in the TA, so they outlive the sessions.
// Destroying them in Close, or tracking them with weak references, would
// change what callers see. Their locked pages stay until the caller's
// Destroy, a Sweep, [enclave.WipeAll], or process exit.
func (b *Backend) Close() error {
	var verr error
	if b.vault != nil {
		// No Import stores an item from here on, and those already
		// storing have their handles in live before the sweep.
		b.imports.Lock()
		b.closing = true
		b.imports.Unlock()
		// Closing the session removes no item: one not wiped here can stay
		// in the vault until a reboot.
		_, werr := b.sweep(true)
		verr = errors.Join(werr, b.vault.close())
	}
	return errors.Join(b.c.close(), verr)
}

// Connector is the value to register with [enclave.Register]: it names the
// backend, and its Connect makes one.
type Connector struct {
	// Options are passed to [Connect]: [WithVaultGroup] here opens the
	// vault session for a registered backend too.
	Options []Option
}

// Name is [Name].
func (Connector) Name() string { return Name }

// Connect is [Connect], as an [enclave.Backend]: the [*VaultBackend] when a
// vault session opened, which implements [enclave.Importer], and the
// [*Backend] otherwise, which does not.
func (c Connector) Connect(endpoint string) (enclave.Backend, error) {
	return c.connect(sessionOpener{ta: openClient, vault: openVaultClient}, endpoint)
}

// connect is [Connector.Connect] over open.
func (c Connector) connect(open sessionOpener, endpoint string) (enclave.Backend, error) {
	b, err := connectWith(open, endpoint, newConfig(c.Options))
	if err != nil {
		return nil, err
	}
	if b.importer != nil {
		return b.importer, nil
	}
	return b, nil
}

// handle is a memory enclave the backend filled; it reports the backend as
// its maker.
type handle struct {
	enclave.ByteAccess
	backend *Backend
	// mu is held shared by a read and exclusively by Destroy, so Sweep can
	// pass over a handle a read holds instead of waiting for it.
	mu sync.RWMutex
}

// WithBytes calls fn with a view of the material, as the memory enclave's
// WithBytes does.
func (h *handle) WithBytes(fn func([]byte) error) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.ByteAccess.WithBytes(fn)
}

// EqualTo reports whether the handle holds exactly other, as the memory
// enclave's EqualTo does.
func (h *handle) EqualTo(other []byte) (bool, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.ByteAccess.EqualTo(other)
}

// Destroy destroys the locked pages and leaves the backend's live set,
// once no read holds the handle.
func (h *handle) Destroy() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.destroyLocked()
}

// destroyLocked is Destroy with h.mu held.
func (h *handle) destroyLocked() error {
	if err := h.ByteAccess.Destroy(); err != nil {
		return err
	}
	if h.backend != nil {
		h.backend.live.remove(h)
	}
	return nil
}

// Backend is the backend that filled the handle.
func (h *handle) Backend() enclave.Backend { return h.backend }

// chunk is one GET_RANDOM call: n bytes at off in the handle.
type chunk struct {
	off, n int
}

// chunkPlan splits n bytes into GET_RANDOM calls of at most taRandomMax bytes,
// in order.
func chunkPlan(n int) []chunk {
	plan := make([]chunk, 0, (n+taRandomMax-1)/taRandomMax)
	for off := 0; off < n; off += taRandomMax {
		plan = append(plan, chunk{off: off, n: min(taRandomMax, n-off)})
	}
	return plan
}

// checkInfo accepts GET_INFO's interface version 1 with flags 0, and nothing
// else.
func checkInfo(version, flags uint64) error {
	if version != taInterfaceVersion || flags != taInfoFlags {
		return &InterfaceError{Version: version, Flags: flags}
	}
	return nil
}
