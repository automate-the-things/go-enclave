package armtrustzone

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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

// receive returns the next value from ch, or the zero value once ch is closed.
// It fails the test when neither comes within 30 seconds; what names the event
// waited for. Call it from the test's own goroutine only: it ends the test.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	const limit = 30 * time.Second
	select {
	case v := <-ch:
		return v
	case <-time.After(limit):
		t.Fatalf("waited %v for %s", limit, what)
		panic("unreachable")
	}
}

// openVault opens a vault client on f and closes it when the test ends.
func openVault(t *testing.T, f *fakeTEE) *client {
	t.Helper()
	c, err := openVaultClientOn(f, fakeEndpoint, egid())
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
			var se *VaultItemSizeError
			if _, err := c.vaultStore(ctx, make([]byte, n)); !errors.As(err, &se) || se.N != n {
				t.Errorf("vaultStore(%d bytes) = %v; want a VaultItemSizeError", n, err)
			}
		}
		var ue *VaultItemUnknownError
		if err := c.vaultWipe(ctx, name); !errors.As(err, &ue) || ue.Command != vaultCmdWipe {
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

		// A canceled fetch still wipes what it shared.
		entered := f.blockOn(vaultCmdFetch)
		cctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- c.vaultFetch(cctx, name, make([]byte, len(item))) }()
		receive(t, entered, "the fetch to reach the TA")
		cancel()
		if err := receive(t, done, "the canceled fetch to return"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled vaultFetch = %v; want context.Canceled", err)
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
					t.Fatalf("canceled %s = %v; want context.Canceled", tc.name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("canceled %s never returned", tc.name)
			}
		}
		if n := f.itemCount(); n != 1 {
			t.Fatalf("vault holds %d items after a canceled store; want 1", n)
		}
		// The session survives a canceled command.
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
		openVault(t, f)

		if got := f.loginsFor(taUUID); len(got) != 1 || got[0].login != teeIOCtlLoginPublic {
			t.Errorf("TA session logins = %+v; want PUBLIC only", got)
		}
		if got := f.loginsFor(vaultUUID); len(got) != 1 || got[0].login != teeIOCtlLoginGroup || got[0].gid != egid() {
			t.Errorf("vault session logins = %+v; want GROUP as gid %d only", got, egid())
		}

		vu, err := parseUUID(vaultUUID)
		if err != nil {
			t.Fatal(err)
		}
		// The vault refuses PUBLIC and USER login.
		for _, login := range []uint32{teeIOCtlLoginPublic, teeIOCtlLoginUser} {
			c, err := openSessionOn(f, fakeEndpoint, vu, login)
			var se *SessionError
			if c != nil || !errors.As(err, &se) || se.Code != teecErrorAccessDenied || !errors.Is(err, ErrSessionRefused) {
				if c != nil {
					_ = c.close()
				}
				t.Errorf("vault session with login %d = %v; want ACCESS_DENIED", login, err)
			}
		}
		// The kernel's TEE core refuses the application logins with EINVAL
		// before the vault sees them.
		for _, login := range []uint32{teeIOCtlLoginApplication, teeIOCtlLoginUserApplication, teeIOCtlLoginGroupApplication} {
			c, err := openSessionOn(f, fakeEndpoint, vu, login)
			var de *DeviceError
			if c != nil || !errors.As(err, &de) || !errors.Is(err, unix.EINVAL) {
				if c != nil {
					_ = c.close()
				}
				t.Errorf("vault session with login %d = %v; want EINVAL from the kernel", login, err)
			}
		}
		// ... and GROUP as a group the caller is not in with EPERM.
		other := egid() + 1
		for inEgroup(other) {
			other++
		}
		if c, err := openVaultClientOn(f, fakeEndpoint, other); c != nil || !errors.Is(err, unix.EPERM) {
			if c != nil {
				_ = c.close()
			}
			t.Errorf("vault session as gid %d = %v; want EPERM from the kernel", other, err)
		}
	})
}

// egid is the process's effective gid, the group the vault session logs in as.
func egid() uint32 {
	return uint32(os.Getegid())
}

func TestVaultClient_WipeBounded(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		c := openVault(t, f)
		name, err := c.vaultStore(t.Context(), []byte("held"))
		if err != nil {
			t.Fatalf("vaultStore: %v", err)
		}
		// A TA that hangs until it is asked to cancel: the wipe gives up at
		// its bound, even though the caller's context never ends.
		c.wipeTimeout = 50 * time.Millisecond
		f.blockOn(vaultCmdWipe)
		done := make(chan error, 1)
		go func() { done <- c.vaultWipe(context.Background(), name) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("vaultWipe on a hung TA = %v; want context.DeadlineExceeded", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("vaultWipe on a hung TA never returned")
		}
		// The bound also covers waiting for the session.
		if err := c.lock(t.Context()); err != nil {
			t.Fatal(err)
		}
		err = c.vaultWipe(context.Background(), name)
		c.unlock()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("vaultWipe behind a held session = %v; want context.DeadlineExceeded", err)
		}
		// Once the TA answers again, the wipe goes through.
		c.wipeTimeout = 0
		if err := c.vaultWipe(context.Background(), name); err != nil {
			t.Fatalf("vaultWipe: %v", err)
		}
		if n := f.itemCount(); n != 0 {
			t.Fatalf("vault holds %d items after the wipe", n)
		}
	})
}
