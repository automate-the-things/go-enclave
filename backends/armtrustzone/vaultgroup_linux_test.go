package armtrustzone

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// vaultConfig is a config whose databases make the effective gid, as
// group "vault", the sole group of the account of the effective uid, which
// the fake TEE, like the kernel, lets the process log in as. group, when
// not empty, replaces the group database.
func vaultConfig(t *testing.T, group string, opts ...Option) config {
	c := newConfig(opts)
	gid := strconv.FormatUint(uint64(egid()), 10)
	if group == "" {
		group = "vault:x:" + gid + ":\n"
	}
	c.groupPath = writeDB(t, "group", group)
	c.passwdPath = writeDB(t, "passwd", "svc:x:"+strconv.Itoa(os.Geteuid())+":"+gid+"::/:/bin/false\n")
	return c
}

func fakeOpener(f *fakeTEE) sessionOpener {
	return sessionOpener{
		ta:    func(ep string, u teecUUID) (*client, error) { return openClientOn(f, ep, u) },
		vault: func(ep string, gid uint32) (*client, error) { return openVaultClientOn(f, ep, gid) },
	}
}

func TestConnect_NoVaultWithoutGroup(t *testing.T) {
	t.Parallel()
	f := newFakeTEE(t, true)
	b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "vault:x:990:\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if got := f.loginsFor(vaultUUID); len(got) != 0 {
		t.Errorf("vault logins = %+v; want none without a configured gid", got)
	}
	if _, ok := any(b).(enclave.Importer); ok {
		t.Error("a backend without a vault group implements enclave.Importer")
	}
	if v, err := b.Vault(); v != nil || !errors.Is(err, ErrVaultGroupUnset) {
		t.Errorf("Vault = %v, %v; want ErrVaultGroupUnset", v, err)
	}
	var v *VaultBackend
	if enclave.As(b, &v) {
		t.Error("enclave.As found a VaultBackend on a backend without a vault group")
	}
	_, err = (&VaultBackend{Backend: b}).Import(context.Background(), []byte("material"), enclave.WithPurpose(enclave.PurposeMaterial))
	if !errors.Is(err, ErrVaultGroupUnset) {
		t.Errorf("Import = %v; want ErrVaultGroupUnset", err)
	}
}

func TestConnect_ConfiguredGIDReachesGroupLogin(t *testing.T) {
	t.Parallel()
	f := newFakeTEE(t, true)
	b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	got := f.loginsFor(vaultUUID)
	if len(got) != 1 || got[0].login != teeIOCtlLoginGroup || got[0].gid != egid() {
		t.Errorf("vault logins = %+v; want GROUP as the configured gid only", got)
	}

	// A configured gid other than the effective one is what the vault
	// session's opener is given.
	other := egid() + 1
	var asked []uint32
	open := fakeOpener(f)
	open.vault = func(_ string, gid uint32) (*client, error) { asked = append(asked, gid); return nil, ErrBackendClosed }
	cfg := vaultConfig(t, "vault:x:"+strconv.FormatUint(uint64(other), 10)+":svc\n", WithVaultGroup(other))
	if _, err := connectWith(open, fakeEndpoint, cfg); !errors.Is(err, ErrBackendClosed) {
		t.Fatalf("connect = %v; want the opener's error", err)
	}
	if len(asked) != 1 || asked[0] != other {
		t.Errorf("vault opened as gids %v; want [%d], not the effective gid", asked, other)
	}
}

func TestConnect_GroupRefusedBeforeAnySession(t *testing.T) {
	t.Parallel()
	opened := false
	open := sessionOpener{
		ta:    func(string, teecUUID) (*client, error) { opened = true; return nil, ErrBackendClosed },
		vault: func(string, uint32) (*client, error) { opened = true; return nil, ErrBackendClosed },
	}
	for _, group := range []string{"vault:x:990:alice\n", "other:x:5:\n"} {
		_, err := connectWith(open, fakeEndpoint, vaultConfig(t, group, WithVaultGroup(990)))
		if !errors.Is(err, ErrVaultGroupRefused) {
			t.Errorf("connect with group %q = %v; want ErrVaultGroupRefused", group, err)
		}
	}
	if opened {
		t.Error("a session was opened before the group check refused")
	}
}

func TestVaultHandle_Lifecycle(t *testing.T) {
	t.Parallel()
	for _, regMem := range []bool{true, false} {
		f := newFakeTEE(t, regMem)
		b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
		if err != nil {
			t.Fatal(err)
		}
		src := []byte("vault item bytes")
		want := string(src)
		h, err := b.importer.Import(context.Background(), src, enclave.WithPurpose(enclave.PurposeMaterial))
		if err != nil {
			t.Fatal(err)
		}
		if string(src) != string(make([]byte, len(src))) {
			t.Error("Import left the caller's slice unwiped")
		}
		ba := h.(enclave.ByteAccess)
		if h.Size() != len(want) || !h.IsAlive() || h.Backend() != b {
			t.Errorf("handle size %d alive %v", h.Size(), h.IsAlive())
		}
		if eq, err := ba.EqualTo([]byte(want)); err != nil || !eq {
			t.Errorf("EqualTo(exact) = %v, %v", eq, err)
		}
		if eq, _ := ba.EqualTo([]byte(want + "x")); eq {
			t.Error("EqualTo(longer) = true")
		}
		sentinel := errors.New("callback")
		if err := ba.WithBytes(func([]byte) error { return sentinel }); !errors.Is(err, sentinel) {
			t.Errorf("WithBytes = %v; want the callback's error", err)
		}
		if err := h.Destroy(); err != nil {
			t.Fatal(err)
		}
		if err := h.Destroy(); err != nil || h.IsAlive() || h.Size() != 0 || h.Backend() != b {
			t.Errorf("second Destroy = %v, alive %v", err, h.IsAlive())
		}
		if err := ba.WithBytes(func([]byte) error { return nil }); !errors.Is(err, enclave.ErrEnclaveDestroyed) {
			t.Errorf("WithBytes after Destroy = %v", err)
		}
		_ = b.Close()
	}
}

func TestBackend_SweepAndClose(t *testing.T) {
	t.Parallel()
	f := newFakeTEE(t, true)
	b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
	if err != nil {
		t.Fatal(err)
	}
	v, err := b.importer.Import(context.Background(), []byte("abc"), enclave.WithPurpose(enclave.PurposeMaterial))
	if err != nil {
		t.Fatal(err)
	}
	r, err := b.Random(context.Background(), 16)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if held, err := b.Sweep(nil); held != 0 || err != nil {
			t.Fatalf("Sweep = %d, %v; want 0, nil", held, err)
		}
	}
	if v.IsAlive() || r.IsAlive() {
		t.Error("Sweep left a handle alive")
	}
	w, err := b.importer.Import(context.Background(), []byte("def"), enclave.WithPurpose(enclave.PurposeMaterial))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if w.IsAlive() {
		t.Error("Close left a vault item alive")
	}
	if held, err := b.Sweep(context.Background()); held != 0 || err != nil {
		t.Errorf("Sweep after Close = %d, %v; want 0, nil", held, err)
	}
	if err := b.Close(); !errors.Is(err, ErrBackendClosed) {
		t.Errorf("second Close = %v; want ErrBackendClosed", err)
	}
}
