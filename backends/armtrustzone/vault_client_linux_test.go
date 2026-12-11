package armtrustzone

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// eachMem runs fn once with registered memory and once with driver shared
// memory only.
func eachMem(t *testing.T, fn func(t *testing.T, f *fakeTEE)) {
	t.Helper()
	for _, regMem := range []bool{true, false} {
		name := "shm"
		if regMem {
			name = "regmem"
		}
		t.Run(name, func(t *testing.T) { fn(t, newFakeTEE(t, regMem)) })
	}
}

// openVault opens a vault client on f and closes it when the test ends.
func openVault(t *testing.T, f *fakeTEE) *client {
	t.Helper()
	c, err := openVaultClientOn(f, fakeEndpoint)
	if err != nil {
		t.Fatalf("openVaultClientOn: %v", err)
	}
	t.Cleanup(func() { _ = c.close() })
	return c
}

// shmWiped fails the test when any driver shared memory window a vault
// command used still holds a nonzero byte.
func shmWiped(t *testing.T, f *fakeTEE, cmds ...uint32) {
	t.Helper()
	for _, cmd := range cmds {
		for _, inv := range f.calls(cmd) {
			for i, p := range inv.params {
				if p.window == nil || p.registered {
					continue
				}
				if slices.ContainsFunc(p.window, func(b byte) bool { return b != 0 }) {
					t.Errorf("command %#x param %d: driver shared memory not wiped: % x", cmd, i, p.window)
				}
			}
		}
	}
}

func TestVaultClient_Wiring(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		c := openVault(t, f)
		ctx := t.Context()

		version, flags, err := c.getInfo(ctx)
		if err != nil || version != vaultInterfaceVersion || flags != vaultInfoFlags {
			t.Fatalf("getInfo = %d, %d, %v; want %d, %d", version, flags, err, vaultInterfaceVersion, vaultInfoFlags)
		}

		item := bytes.Repeat([]byte{0x5a}, 48)
		name, err := c.vaultStore(ctx, item)
		if err != nil {
			t.Fatalf("vaultStore: %v", err)
		}
		if got, ok := f.item(name); !ok || !bytes.Equal(got, item) {
			t.Fatalf("vault holds %x, %v under the returned handle; want the item", got, ok)
		}
		dst := make([]byte, len(item))
		if err := c.vaultFetch(ctx, name, dst); err != nil || !bytes.Equal(dst, item) {
			t.Fatalf("vaultFetch = %x, %v; want the item", dst, err)
		}
		if err := c.vaultWipe(ctx, name); err != nil {
			t.Fatalf("vaultWipe: %v", err)
		}
		if f.itemCount() != 0 {
			t.Fatalf("vault holds %d items after the wipe", f.itemCount())
		}

		in, out, none := uint64(teeParamAttrTypeMemrefInput), uint64(teeParamAttrTypeMemrefOutput), uint64(teeParamAttrTypeNone)
		for _, tc := range []struct {
			cmd   uint32
			attrs [teeNumParams]uint64
			sizes [teeNumParams]uint64
		}{
			{vaultCmdStore, [teeNumParams]uint64{in, out, none, none}, [teeNumParams]uint64{uint64(len(item)), vaultHandleSize}},
			{vaultCmdFetch, [teeNumParams]uint64{in, out, none, none}, [teeNumParams]uint64{vaultHandleSize, uint64(len(item))}},
			{vaultCmdWipe, [teeNumParams]uint64{in, none, none, none}, [teeNumParams]uint64{vaultHandleSize}},
		} {
			calls := f.calls(tc.cmd)
			if len(calls) != 1 {
				t.Fatalf("command %#x ran %d times; want 1", tc.cmd, len(calls))
			}
			for i, p := range calls[0].params {
				if p.attr != tc.attrs[i] || p.size != tc.sizes[i] {
					t.Errorf("command %#x param %d = attr %d size %d; want attr %d size %d", tc.cmd, i, p.attr, p.size, tc.attrs[i], tc.sizes[i])
				}
			}
			// The item travels in place when the driver registers memory,
			// the handle always through driver shared memory.
			itemParam := map[uint32]int{vaultCmdStore: 0, vaultCmdFetch: 1}
			if i, ok := itemParam[tc.cmd]; ok && calls[0].params[i].registered != f.regMem {
				t.Errorf("command %#x: item registered = %v; want %v", tc.cmd, calls[0].params[i].registered, f.regMem)
			}
		}

		for _, n := range []int{vaultItemMin - 1, vaultItemMax + 1} {
			var se *SizeError
			if _, err := c.vaultStore(ctx, make([]byte, n)); !errors.As(err, &se) || se.N != n {
				t.Errorf("vaultStore(%d bytes) = %v; want a SizeError", n, err)
			}
		}
		var ce *CommandError
		if err := c.vaultWipe(ctx, name); !errors.As(err, &ce) || ce.Code != teecErrorItemNotFound {
			t.Errorf("second vaultWipe = %v; want ITEM_NOT_FOUND", err)
		}
	})
}

func TestVaultClient_SharedMemoryWiped(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		c := openVault(t, f)
		ctx := t.Context()
		item := bytes.Repeat([]byte{0xa5}, 64)

		name, err := c.vaultStore(ctx, item)
		if err != nil {
			t.Fatalf("vaultStore: %v", err)
		}
		dst := make([]byte, len(item))
		if err := c.vaultFetch(ctx, name, dst); err != nil {
			t.Fatalf("vaultFetch: %v", err)
		}

		// A fetch into a buffer of the wrong size fails and leaves the
		// buffer cleared, whichever way the item came back.
		big := bytes.Repeat([]byte{0xcc}, len(item)+8)
		if err := c.vaultFetch(ctx, name, big); err == nil {
			t.Fatal("vaultFetch into a larger buffer succeeded")
		}
		if slices.ContainsFunc(big, func(b byte) bool { return b != 0 }) {
			t.Errorf("failed vaultFetch left % x in dst", big)
		}

		// A refused store still wipes the item's copy.
		f.fail(vaultCmdStore, fakeErrGeneric)
		if _, err := c.vaultStore(ctx, item); err == nil {
			t.Fatal("vaultStore succeeded on a failing TA")
		}

		// A cancelled fetch still wipes what it shared.
		entered := f.blockOn(vaultCmdFetch)
		cctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- c.vaultFetch(cctx, name, make([]byte, len(item))) }()
		<-entered
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled vaultFetch = %v; want context.Canceled", err)
		}

		if err := c.vaultWipe(ctx, name); err != nil {
			t.Fatalf("vaultWipe: %v", err)
		}
		shmWiped(t, f, vaultCmdStore, vaultCmdFetch, vaultCmdWipe)
	})
}

func TestVault_Cancel(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		c := openVault(t, f)
		ctx := t.Context()
		item := []byte("vault item")
		name, err := c.vaultStore(ctx, item)
		if err != nil {
			t.Fatalf("vaultStore: %v", err)
		}
		for _, tc := range []struct {
			name string
			cmd  uint32
			call func(context.Context) error
		}{
			{"STORE", vaultCmdStore, func(ctx context.Context) error { _, err := c.vaultStore(ctx, item); return err }},
			{"FETCH", vaultCmdFetch, func(ctx context.Context) error { return c.vaultFetch(ctx, name, make([]byte, len(item))) }},
		} {
			entered := f.blockOn(tc.cmd)
			cctx, cancel := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- tc.call(cctx) }()
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s never reached the TA", tc.name)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled %s = %v; want context.Canceled", tc.name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("cancelled %s never returned", tc.name)
			}
		}
		if n := f.itemCount(); n != 1 {
			t.Fatalf("vault holds %d items after a cancelled store; want 1", n)
		}
		// The session survives a cancelled command.
		dst := make([]byte, len(item))
		if err := c.vaultFetch(ctx, name, dst); err != nil || !bytes.Equal(dst, item) {
			t.Fatalf("vaultFetch after cancel = %q, %v", dst, err)
		}
		if err := c.vaultWipe(ctx, name); err != nil {
			t.Fatalf("vaultWipe: %v", err)
		}
	})
}

func TestVaultClient_DestroyOutlivesContext(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		c := openVault(t, f)
		name, err := c.vaultStore(t.Context(), []byte("destroy me"))
		if err != nil {
			t.Fatalf("vaultStore: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.vaultWipe(ctx, name); err != nil {
			t.Fatalf("vaultWipe on a done context = %v; want the wipe to run", err)
		}
		if n := f.itemCount(); n != 0 {
			t.Fatalf("vault holds %d items after a wipe on a done context", n)
		}
		if len(f.calls(vaultCmdWipe)) != 1 {
			t.Fatal("the wipe never reached the vault")
		}
	})
}

func TestVaultClient_Login(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		uuid, err := parseUUID(taUUID)
		if err != nil {
			t.Fatal(err)
		}
		ta, err := openClientOn(f, fakeEndpoint, uuid)
		if err != nil {
			t.Fatalf("openClientOn: %v", err)
		}
		defer func() { _ = ta.close() }()
		vault := openVault(t, f)
		_ = vault

		if got := f.loginsFor(taUUID); !slices.Equal(got, []uint32{teeIOCtlLoginPublic}) {
			t.Errorf("TA session logins = %v; want PUBLIC only", got)
		}
		if got := f.loginsFor(vaultUUID); !slices.Equal(got, []uint32{teeIOCtlLoginApplication}) {
			t.Errorf("vault session logins = %v; want APPLICATION only", got)
		}

		// The vault refuses PUBLIC and USER login.
		vu, err := parseUUID(vaultUUID)
		if err != nil {
			t.Fatal(err)
		}
		for _, login := range []uint32{teeIOCtlLoginPublic, 1} {
			c, err := openSessionOn(f, fakeEndpoint, vu, login)
			var se *SessionError
			if c != nil || !errors.As(err, &se) || se.Code != teecErrorAccessDenied || !errors.Is(err, ErrSessionRefused) {
				if c != nil {
					_ = c.close()
				}
				t.Errorf("vault session with login %d = %v; want ACCESS_DENIED", login, err)
			}
		}
	})
}
