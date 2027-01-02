package armtrustzone

import (
	"context"
	"crypto/subtle"
	"errors"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

	enclave "github.com/jeremyhahn/go-enclave"
)

// liveSet is a backend's registry of the handles it made and has not yet
// released, of both kinds, for Sweep and Close.
type liveSet struct {
	mu sync.Mutex
	m  map[enclave.Handle]struct{}
}

func (s *liveSet) add(h enclave.Handle) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = make(map[enclave.Handle]struct{})
	}
	s.m[h] = struct{}{}
}

func (s *liveSet) remove(h enclave.Handle) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, h)
}

func (s *liveSet) snapshot() []enclave.Handle {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]enclave.Handle, 0, len(s.m))
	for h := range s.m {
		out = append(out, h)
	}
	return out
}

// vaultHandle is an item held by the vault TA in secure-world RAM. It keeps
// only the item's name and size; each read copies the item into a locked
// normal-world buffer that is destroyed when the read returns.
type vaultHandle struct {
	backend *Backend
	name    itemName
	size    int

	// mu serializes reads and Destroy, so Destroy waits out a read.
	mu        sync.Mutex
	destroyed atomic.Bool
}

// Size is the item's length, or 0 once destroyed.
func (h *vaultHandle) Size() int {
	if h.destroyed.Load() {
		return 0
	}
	return h.size
}

// IsAlive reports whether the handle has not been destroyed. It does not ask
// the vault, which may have lost the item.
func (h *vaultHandle) IsAlive() bool { return !h.destroyed.Load() }

// Backend is the backend that stored the item, also after Destroy.
func (h *vaultHandle) Backend() enclave.Backend { return h.backend }

// WithBytes reads the item into a locked buffer, calls fn with it, and
// destroys the buffer when fn returns.
func (h *vaultHandle) WithBytes(fn func([]byte) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.destroyed.Load() {
		return enclave.ErrEnclaveDestroyed
	}
	mem, err := enclave.NewMemorySized(h.size)
	if err != nil {
		return err
	}
	err = mem.WithBytes(func(buf []byte) error {
		if ferr := h.backend.vault.vaultFetch(context.Background(), h.name, buf); ferr != nil {
			return ferr
		}
		return fn(buf)
	})
	if derr := mem.Destroy(); derr != nil && err == nil {
		err = derr
	}
	return err
}

// EqualTo reads the item and compares it with other in constant time.
func (h *vaultHandle) EqualTo(other []byte) (bool, error) {
	var eq bool
	err := h.WithBytes(func(b []byte) error {
		eq = len(b) == len(other) && subtle.ConstantTimeCompare(b, other) == 1
		return nil
	})
	return eq, err
}

// Destroy wipes the item in the vault. It waits out a read in flight and
// is idempotent.
func (h *vaultHandle) Destroy() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.destroyLocked(true)
}

// destroyLocked wipes the item, waiting for the vault session when wait is
// set and otherwise returning errSessionBusy if a call holds it. An item
// the vault no longer holds is already destroyed.
func (h *vaultHandle) destroyLocked(wait bool) error {
	if h.destroyed.Load() {
		return nil
	}
	var err error
	if wait {
		err = h.backend.vault.vaultWipe(context.Background(), h.name)
	} else {
		err = h.backend.vault.vaultTryWipe(h.name)
	}
	if err != nil && !errors.Is(err, ErrVaultItemUnknown) {
		return err
	}
	h.destroyed.Store(true)
	h.backend.live.remove(h)
	return nil
}

// VaultBackend is a [Backend] whose vault session is open: the value that
// implements [enclave.Importer]. [Backend] itself has no Import method, so a
// backend that cannot import never claims to; [Backend.Vault] returns this
// view of a backend connected with [WithVaultGroup], and [Connector.Connect]
// returns it in place of the [Backend]. Every other method is the
// [Backend]'s, and closing either closes both.
type VaultBackend struct {
	*Backend
}

// Import stores material in the vault TA's secure-world RAM and returns a
// handle that is an [enclave.ByteAccess] whatever its purpose. material is
// wiped on every return, except that memory this process cannot write, such
// as a frozen enclave's view, is [enclave.ErrSourceReadOnly] before any other
// check or TA call and is left as it was. A nil option, an unknown purpose or
// an AES-256-GCM key that is not 32 bytes is [enclave.ErrInvalidImport], a
// done ctx its error and an empty slice [enclave.ErrEmptyEnclave], all before
// any TA call. A VaultBackend built around a [Backend] without a vault session
// returns [ErrVaultGroupUnset]. Once Close has begun, Import stores nothing
// and returns [ErrBackendClosed]; an Import already storing finishes, and
// Close wipes its item.
func (v *VaultBackend) Import(ctx context.Context, material []byte, opts ...enclave.ImportOption) (enclave.Handle, error) {
	return v.importMaterial(ctx, material, opts...)
}

// importMaterial is [VaultBackend.Import].
func (b *Backend) importMaterial(ctx context.Context, material []byte, opts ...enclave.ImportOption) (enclave.Handle, error) {
	if readOnly(material) {
		return nil, enclave.ErrSourceReadOnly
	}
	defer enclave.Wipe(material)
	spec, err := enclave.NewImportSpec(opts...)
	if err != nil {
		return nil, err
	}
	if spec.Algorithm == enclave.AlgorithmAES256GCM && len(material) != aes256KeyBytes {
		return nil, enclave.ErrInvalidImport
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(material) == 0 {
		return nil, enclave.ErrEmptyEnclave
	}
	if b.vault == nil {
		return nil, ErrVaultGroupUnset
	}
	b.imports.RLock()
	defer b.imports.RUnlock()
	if b.closing {
		return nil, ErrBackendClosed
	}
	name, err := b.vault.vaultStore(ctx, material)
	if err != nil {
		return nil, err
	}
	h := &vaultHandle{backend: b, name: name, size: len(material)}
	b.live.add(h)
	return h, nil
}

// aes256KeyBytes is an AES-256 key's length.
const aes256KeyBytes = 32

// readOnly reports whether any page of p is memory this process cannot
// write, probing each page with an unchanged write.
func readOnly(p []byte) (ro bool) {
	if len(p) == 0 {
		return false
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(runtime.Error); !ok {
			panic(r)
		}
		ro = true
	}()
	// A stride of one page from the first byte lands in each page p spans in
	// turn, short of the last one at most, which the last byte is in.
	for i := 0; i < len(p); i += os.Getpagesize() {
		rewrite(&p[i], p[i])
	}
	rewrite(&p[len(p)-1], p[len(p)-1])
	return false
}

// rewrite stores v into b. Not inlined, so the compiler cannot see that v
// was loaded from b and drop the store as a no-op.
//
//go:noinline
func rewrite(b *byte, v byte) {
	*b = v
}

// Sweep releases every live handle the backend made, vault items and
// [Backend.Random] handles, and returns how many it could not release,
// because a call in flight holds them or the vault session, or because their
// wipe failed; a failed wipe is also in the error. It waits for no call in
// flight and ignores ctx, but each vault item's wipe is a call to the TA and
// takes that call's time. On a closed backend it still releases the Random
// handles, and counts a vault item only while a call holds it.
func (b *Backend) Sweep(ctx context.Context) (int, error) {
	_ = ctx // Sweep waits for no call in flight, so there is no wait for ctx to bound.
	return b.sweep(false)
}

// sweep releases the live vault items and, unless closing, the live Random
// handles. Sweep waits for no call in flight, but each item's wipe is a call
// to the trusted application: a handle a read in flight holds, or an item
// whose wipe finds the session busy or fails, counts as held. Close (closing)
// waits out a read in flight on each item, then waits for the session as
// vaultWipe does. A closed vault session is not an error.
func (b *Backend) sweep(closing bool) (int, error) {
	held := 0
	var errs []error
	for _, h := range b.live.snapshot() {
		switch v := h.(type) {
		case *vaultHandle:
			if closing {
				// Close waits out a read: once the session ends, nothing
				// can wipe the item.
				v.mu.Lock()
			} else if !v.mu.TryLock() {
				held++
				continue
			}
			err := v.destroyLocked(closing)
			v.mu.Unlock()
			switch {
			case err == nil, errors.Is(err, ErrBackendClosed):
			case errors.Is(err, errSessionBusy):
				held++
			default:
				held++
				errs = append(errs, err)
			}
		case *handle:
			if closing {
				continue
			}
			if !v.mu.TryLock() {
				held++
				continue
			}
			err := v.destroyLocked()
			v.mu.Unlock()
			if err != nil {
				held++
				errs = append(errs, err)
			}
		}
	}
	return held, errors.Join(errs...)
}
