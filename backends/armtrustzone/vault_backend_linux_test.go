package armtrustzone

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"slices"
	"sync"
	"testing"
	"time"

	enclave "github.com/jeremyhahn/go-enclave"
)

// vaultBackend connects a backend with a vault session on f and closes it
// when the test ends.
func vaultBackend(t *testing.T, f *fakeTEE) *Backend {
	t.Helper()
	b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// invokeCount is how many commands f has recorded, on any session, whether or
// not the TA ran them.
func invokeCount(f *fakeTEE) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.invokes)
}

func TestVaultHandle_NoNormalWorldCopy(t *testing.T) {
	// The handle keeps the item's name and size only: a field added to it
	// is a place a copy could live, and must be looked at here.
	var fields []string
	typ := reflect.TypeFor[vaultHandle]()
	for i := range typ.NumField() {
		fields = append(fields, typ.Field(i).Name)
	}
	if want := []string{"backend", "name", "size", "mu", "destroyed"}; !slices.Equal(fields, want) {
		t.Fatalf("vaultHandle fields = %v; want %v", fields, want)
	}
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b := vaultBackend(t, f)
		src := bytes.Repeat([]byte{0xa7}, 32)
		want := bytes.Clone(src)
		h, err := b.importer.Import(t.Context(), src, enclave.WithPurpose(enclave.PurposeMaterial))
		if err != nil {
			t.Fatal(err)
		}
		// The registered path stores from src itself, which Import wipes.
		if slices.ContainsFunc(src, func(c byte) bool { return c != 0 }) {
			t.Error("Import left the source unwiped")
		}
		if n := f.live(); n != 0 {
			t.Errorf("%d shared-memory objects live after Import", n)
		}
		shmWiped(t, f, vaultCmdStore)
		ba := h.(enclave.ByteAccess)
		for range 2 {
			if err := ba.WithBytes(func(buf []byte) error {
				if !bytes.Equal(buf, want) {
					t.Errorf("WithBytes saw % x; want the item", buf)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			// The read buffer was registered (and released) or copied
			// through driver shared memory (and wiped).
			if n := f.live(); n != 0 {
				t.Errorf("%d shared-memory objects live after a read", n)
			}
			shmWiped(t, f, vaultCmdFetch)
		}
	})
}

func TestVault_ImportRefusals(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	key := []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeDataKey), enclave.WithAlgorithm(enclave.AlgorithmAES256GCM)}
	cases := []struct {
		name string
		ctx  context.Context
		n    int
		opts []enclave.ImportOption
		want error
	}{
		{"nil option", t.Context(), 32, []enclave.ImportOption{nil}, enclave.ErrInvalidImport},
		{"31-byte AES-256-GCM key", t.Context(), 31, key, enclave.ErrInvalidImport},
		{"ended context", ended, 32, []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)}, context.Canceled},
		{"empty slice", t.Context(), 0, []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)}, enclave.ErrEmptyEnclave},
	}
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b := vaultBackend(t, f)
		before := invokeCount(f)
		for _, tc := range cases {
			src := bytes.Repeat([]byte{0x5c}, tc.n)
			h, err := b.importer.Import(tc.ctx, src, tc.opts...)
			if h != nil || !errors.Is(err, tc.want) {
				t.Errorf("%s: Import = %v, %v; want %v", tc.name, h, err, tc.want)
			}
			if slices.ContainsFunc(src, func(c byte) bool { return c != 0 }) {
				t.Errorf("%s: the source was not wiped", tc.name)
			}
		}
		if n := invokeCount(f) - before; n != 0 {
			t.Errorf("the refused imports sent %d commands; want none", n)
		}
	})
}

func TestVault_ImportRefusesAReadOnlySource(t *testing.T) {
	want := bytes.Repeat([]byte{0x3d}, 32)
	cases := []struct {
		name string
		opts []enclave.ImportOption
	}{
		{"material", []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)}},
		// The read-only refusal comes before the option checks.
		{"nil option", []enclave.ImportOption{nil}},
	}
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b := vaultBackend(t, f)
		for _, tc := range cases {
			src, err := enclave.NewMemory(bytes.Clone(want))
			if err != nil {
				t.Fatal(err)
			}
			before := invokeCount(f)
			var h enclave.Handle
			err = callWithoutFault(t, func() error {
				return src.WithBytes(func(view []byte) error {
					var err error
					h, err = b.importer.Import(t.Context(), view, tc.opts...)
					return err
				})
			})
			if h != nil || !errors.Is(err, enclave.ErrSourceReadOnly) {
				t.Errorf("%s: Import = %v, %v; want %v", tc.name, h, err, enclave.ErrSourceReadOnly)
			}
			if n := invokeCount(f) - before; n != 0 {
				t.Errorf("%s: the refused import sent %d commands; want none", tc.name, n)
			}
			if ok, err := src.EqualTo(want); err != nil || !ok {
				t.Errorf("%s: the source changed: EqualTo = %v, %v", tc.name, ok, err)
			}
			if err := src.Destroy(); err != nil {
				t.Error(err)
			}
		}
	})
}

// callWithoutFault runs fn with faults turned into panics, so a write to a
// read-only page is a test failure and not a process crash.
func callWithoutFault(t *testing.T, fn func() error) (err error) {
	t.Helper()
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("faulted on a read-only source: %v", r)
			err = fmt.Errorf("fault: %v", r)
		}
	}()
	return fn()
}

func TestVault_Limits(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b := vaultBackend(t, f)
		material := enclave.WithPurpose(enclave.PurposeMaterial)

		f.fail(vaultCmdStore, teecErrorOutOfMemory)
		var fe *VaultFullError
		if _, err := b.importer.Import(t.Context(), make([]byte, 32), material); !errors.Is(err, ErrVaultFull) || !errors.As(err, &fe) {
			t.Errorf("Import into a full store = %v; want a VaultFullError", err)
		}
		f.fail(vaultCmdStore, 0)

		stores := len(f.calls(vaultCmdStore))
		var se *VaultItemSizeError
		if _, err := b.importer.Import(t.Context(), make([]byte, vaultItemMax+1), material); !errors.Is(err, ErrVaultItemSize) || !errors.As(err, &se) || se.N != vaultItemMax+1 {
			t.Errorf("Import of %d bytes = %v; want a VaultItemSizeError", vaultItemMax+1, err)
		}
		if n := len(f.calls(vaultCmdStore)); n != stores {
			t.Errorf("an oversize item sent %d stores; want none", n-stores)
		}
		if f.itemCount() != 0 {
			t.Errorf("the vault holds %d items after the refusals", f.itemCount())
		}

		h, err := b.importer.Import(t.Context(), []byte("item"), material)
		if err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		delete(f.items, h.(*vaultHandle).name)
		f.mu.Unlock()
		var ue *VaultItemUnknownError
		err = h.(enclave.ByteAccess).WithBytes(func([]byte) error { return nil })
		if !errors.Is(err, ErrVaultItemUnknown) || !errors.As(err, &ue) || ue.Command != vaultCmdFetch {
			t.Errorf("WithBytes of an item the vault lost = %v; want a VaultItemUnknownError", err)
		}
		// An item the vault no longer holds is destroyed already.
		if err := h.Destroy(); err != nil || h.IsAlive() {
			t.Errorf("Destroy of an item the vault lost = %v, alive %v; want nil, false", err, h.IsAlive())
		}
	})
}

func TestCheckInfo_RefusesATAWithoutTheVault(t *testing.T) {
	cfg := func(t *testing.T) config { return vaultConfig(t, "", WithVaultGroup(egid())) }

	// The commands a connect without a vault sends, to count the vault's.
	base := newFakeTEE(t, true)
	plain, err := connectWith(fakeOpener(base), fakeEndpoint, vaultConfig(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	taOnly := invokeCount(base)
	if err := plain.Close(); err != nil {
		t.Fatal(err)
	}

	t.Run("no vault TA", func(t *testing.T) {
		f := newFakeTEE(t, true)
		f.noVault = true
		b, err := connectWith(fakeOpener(f), fakeEndpoint, cfg(t))
		var se *SessionError
		if b != nil || !errors.As(err, &se) || !errors.Is(err, ErrSessionRefused) {
			t.Fatalf("connect = %v, %v; want a SessionError", b, err)
		}
		if n := invokeCount(f); n != taOnly {
			t.Errorf("connect sent %d commands; want the TA's %d and none to the vault", n, taOnly)
		}
	})
	for _, pair := range [][2]uint64{{0, 0}, {2, 0}, {1, 1}} {
		t.Run("pair", func(t *testing.T) {
			f := newFakeTEE(t, true)
			f.vaultInfo = &pair
			b, err := connectWith(fakeOpener(f), fakeEndpoint, cfg(t))
			var ie *InterfaceError
			if b != nil || !errors.As(err, &ie) || ie.Version != pair[0] || ie.Flags != pair[1] {
				t.Fatalf("connect with vault GET_INFO %v = %v, %v; want an InterfaceError", pair, b, err)
			}
			if n := invokeCount(f); n != taOnly+1 {
				t.Errorf("connect sent %d commands; want the TA's %d and the vault's GET_INFO", n, taOnly)
			}
		})
	}
}

func TestBackend_SweepNeverWaits(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var noCtx context.Context // Sweep takes a nil context too
	material := enclave.WithPurpose(enclave.PurposeMaterial)
	// sweepNow fails the test when Sweep does not return: the vault's wipe
	// bound is raised far past it, so a Sweep that waits does not return.
	sweepNow := func(ctx context.Context, t *testing.T, b *Backend) (int, error) {
		t.Helper()
		type result struct {
			held int
			err  error
		}
		done := make(chan result, 1)
		go func() {
			held, err := b.Sweep(ctx)
			done <- result{held, err}
		}()
		select {
		case r := <-done:
			return r.held, r.err
		case <-time.After(30 * time.Second):
			t.Fatal("Sweep waited for a call in flight")
			return 0, nil
		}
	}
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b := vaultBackend(t, f)
		b.vault.wipeTimeout = time.Hour

		// A read in flight holds its handle.
		busy, err := b.importer.Import(t.Context(), []byte("busy"), material)
		if err != nil {
			t.Fatal(err)
		}
		in, release, out := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		endRead := sync.OnceFunc(func() { close(release) })
		defer endRead() // the backend's Close waits out the read
		go func() {
			out <- busy.(enclave.ByteAccess).WithBytes(func([]byte) error { close(in); <-release; return nil })
		}()
		receive(t, in, "the read to enter its callback")
		for _, ctx := range []context.Context{noCtx, ended} {
			free, err := b.importer.Import(t.Context(), []byte("free"), material)
			if err != nil {
				t.Fatal(err)
			}
			r, err := b.Random(t.Context(), 16)
			if err != nil {
				t.Fatal(err)
			}
			if held, err := sweepNow(ctx, t, b); held != 1 || err != nil {
				t.Errorf("Sweep(%v) with a read in flight = %d, %v; want 1, nil", ctx, held, err)
			}
			if free.IsAlive() || r.IsAlive() || !busy.IsAlive() {
				t.Errorf("after Sweep: free %v, random %v, busy %v alive; want only busy", free.IsAlive(), r.IsAlive(), busy.IsAlive())
			}
		}
		endRead()
		if err := receive(t, out, "the released read to return"); err != nil {
			t.Fatal(err)
		}

		// A vault call in flight holds the session.
		item, err := b.importer.Import(t.Context(), []byte("item"), material)
		if err != nil {
			t.Fatal(err)
		}
		fetchCtx, stop := context.WithCancel(t.Context())
		entered := f.blockOn(vaultCmdFetch)
		go func() {
			dst := make([]byte, len("busy"))
			out <- b.vault.vaultFetch(fetchCtx, busy.(*vaultHandle).name, dst)
		}()
		receive(t, entered, "the fetch to reach the TA")
		if held, err := sweepNow(ended, t, b); held != 2 || err != nil {
			t.Errorf("Sweep with the session held = %d, %v; want 2, nil", held, err)
		}
		if !item.IsAlive() || !busy.IsAlive() {
			t.Error("Sweep destroyed an item while the session was held")
		}
		stop()
		if err := receive(t, out, "the canceled fetch to return"); !errors.Is(err, context.Canceled) {
			t.Errorf("the blocked fetch = %v; want context.Canceled", err)
		}
		if held, err := sweepNow(noCtx, t, b); held != 0 || err != nil {
			t.Errorf("Sweep once nothing is in flight = %d, %v; want 0, nil", held, err)
		}
		if item.IsAlive() || busy.IsAlive() || f.itemCount() != 0 {
			t.Errorf("after the last Sweep: item %v, busy %v alive, %d in the vault", item.IsAlive(), busy.IsAlive(), f.itemCount())
		}
	})
}

func TestBackend_CloseWaitsOutARead(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
		if err != nil {
			t.Fatal(err)
		}
		h, err := b.importer.Import(t.Context(), []byte("item"), enclave.WithPurpose(enclave.PurposeMaterial))
		if err != nil {
			t.Fatal(err)
		}
		in, release, read := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		endRead := sync.OnceFunc(func() { close(release) })
		defer endRead()
		go func() {
			read <- h.(enclave.ByteAccess).WithBytes(func([]byte) error { close(in); <-release; return nil })
		}()
		receive(t, in, "the read to enter its callback")
		closed := make(chan error, 1)
		go func() { closed <- b.Close() }()
		select {
		case err := <-closed:
			t.Fatalf("Close returned %v with a read in flight; want it to wait the read out", err)
		case <-time.After(50 * time.Millisecond):
		}
		endRead()
		if err := receive(t, read, "the released read to return"); err != nil {
			t.Fatal(err)
		}
		if err := receive(t, closed, "Close to return once the read ended"); err != nil {
			t.Fatalf("Close = %v", err)
		}
		if h.IsAlive() || f.itemCount() != 0 {
			t.Errorf("after Close: alive %v, %d items in the vault; want none", h.IsAlive(), f.itemCount())
		}
	})
}

// TestBackend_ImportRacingClose runs Imports against Close: once Close
// returns the fake vault holds no item, every handle an Import returned is
// destroyed, and an Import that loses the race returns ErrBackendClosed.
func TestBackend_ImportRacingClose(t *testing.T) {
	const rounds, importers = 200, 4
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		for round := range rounds {
			b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
			if err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			type result struct {
				h   enclave.Handle
				err error
			}
			results := make(chan result, importers)
			for range importers {
				go func() {
					<-start
					h, err := b.importer.Import(t.Context(), []byte("item"), enclave.WithPurpose(enclave.PurposeMaterial))
					results <- result{h, err}
				}()
			}
			closed := make(chan error, 1)
			go func() {
				<-start
				closed <- b.Close()
			}()
			close(start)
			if err := receive(t, closed, "Close to return while Imports race it"); err != nil {
				t.Fatalf("round %d: Close = %v", round, err)
			}
			for range importers {
				r := receive(t, results, "every Import racing Close to return")
				switch {
				case r.err == nil:
					if r.h.IsAlive() {
						t.Errorf("round %d: a handle Import returned is alive after Close", round)
					}
				case !errors.Is(r.err, ErrBackendClosed):
					t.Errorf("round %d: Import racing Close = %v; want ErrBackendClosed", round, r.err)
				}
			}
			if n := f.itemCount(); n != 0 {
				t.Fatalf("round %d: %d items in the vault after Close and every Import returned; want none", round, n)
			}
		}
	})
}

// TestBackend_RandomHandleOutlivesClose pins that Close leaves a Random
// handle usable: it reads after Close, and the caller's Destroy then
// releases it and drops it from the live set.
func TestBackend_RandomHandleOutlivesClose(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
		if err != nil {
			t.Fatal(err)
		}
		h, err := b.Random(t.Context(), 32)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		if !h.IsAlive() || h.Size() != 32 {
			t.Fatalf("after Close: alive %v, size %d; want a live 32-byte handle", h.IsAlive(), h.Size())
		}
		var n int
		if err := h.(enclave.ByteAccess).WithBytes(func(p []byte) error { n = len(p); return nil }); err != nil || n != 32 {
			t.Fatalf("WithBytes after Close = %v, %d bytes; want nil, 32", err, n)
		}
		if got := len(b.live.snapshot()); got != 1 {
			t.Fatalf("live set after Close holds %d handles; want the Random handle", got)
		}
		if err := h.Destroy(); err != nil {
			t.Fatalf("Destroy after Close = %v", err)
		}
		if h.IsAlive() {
			t.Error("the handle is alive after Destroy")
		}
		if err := h.(enclave.ByteAccess).WithBytes(func([]byte) error { return nil }); !errors.Is(err, enclave.ErrEnclaveDestroyed) {
			t.Errorf("WithBytes after Destroy = %v; want ErrEnclaveDestroyed", err)
		}
		if got := len(b.live.snapshot()); got != 0 {
			t.Errorf("live set after Destroy holds %d handles; want none", got)
		}
	})
}
