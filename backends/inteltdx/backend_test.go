package inteltdx

import (
	"context"
	"errors"
	"syscall"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backendtest"
)

func newAllocator(t *testing.T) enclave.Allocator {
	t.Helper()
	a, err := enclave.NewAllocator(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBackendConformance(t *testing.T) {
	a := newAllocator(t)
	cfg := backendtest.Config{
		New:                 func() (enclave.Backend, error) { return newBackend(a, successGuest().os()) },
		BackendCapabilities: []enclave.Capability{enclave.CapabilityConfine, enclave.CapabilityImport},
		Handles: []backendtest.HandleCase{{
			Name:         "material",
			Import:       []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)},
			ImportSize:   32,
			Capabilities: []enclave.Capability{enclave.CapabilityBytes, enclave.CapabilityFreeze},
		}},
		Logf: t.Logf,
	}
	if err := backendtest.TestBackend(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}

func TestBackendConfinesProcess(t *testing.T) {
	b, err := newBackend(newAllocator(t), successGuest().os())
	if err != nil {
		t.Fatal(err)
	}
	if b.Name() != Name || Name != "tdx" {
		t.Fatalf("Name() = %q", b.Name())
	}
	c, ok := b.(enclave.Confiner)
	if !ok || !c.ConfinesProcess() {
		t.Fatal("backend does not confine the process")
	}
	if _, ok := b.(enclave.Prober); ok {
		t.Fatal("backend is a Prober")
	}
	h, err := b.(enclave.Importer).Import(context.Background(), []byte("0123456789abcdef0123456789abcdef"),
		enclave.WithPurpose(enclave.PurposeMaterial))
	if err != nil {
		t.Fatal(err)
	}
	if h.Backend() != b {
		t.Fatal("handle reports another backend")
	}
	if err := h.Destroy(); err != nil {
		t.Fatal(err)
	}
}

func TestBackendImportRefused(t *testing.T) {
	b, err := newBackend(newAllocator(t), successGuest().os())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.(enclave.Importer).Import(context.Background(), nil); err == nil {
		t.Fatal("empty material admitted")
	}
}

func TestBackendImportRefusesAReadOnlySource(t *testing.T) {
	b, err := newBackend(newAllocator(t), successGuest().os())
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("0123456789abcdef0123456789abcdef")
	src, err := enclave.NewMemory(append([]byte(nil), want...))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Destroy() }()
	err = src.WithBytes(func(view []byte) error {
		h, err := b.(enclave.Importer).Import(context.Background(), view, enclave.WithPurpose(enclave.PurposeMaterial))
		if h != nil {
			t.Error("Import returned a handle for a read-only source")
		}
		return err
	})
	if !errors.Is(err, enclave.ErrSourceReadOnly) {
		t.Fatalf("Import over a frozen view = %v; want %v", err, enclave.ErrSourceReadOnly)
	}
	if ok, err := src.EqualTo(want); err != nil || !ok {
		t.Fatalf("the source changed: EqualTo = %v, %v", ok, err)
	}
}

func TestNewRefusesOutsideTD(t *testing.T) {
	for name, f := range map[string]*fakeGuest{
		"host or plain VM":    {openErr: syscall.ENOENT},
		"device refuses user": {openErr: syscall.EACCES},
		"TDCALL fails":        {reportErr: syscall.EIO},
		"debug TD":            {attributes: attributesDebug},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := newBackend(newAllocator(t), f.os())
			if b != nil || !errors.Is(err, ErrTDXGuestUnavailable) {
				t.Fatalf("newBackend = %v, %v; want ErrTDXGuestUnavailable", b, err)
			}
		})
	}
	b, err := newBackend(newAllocator(t), guestOS{})
	if b != nil || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("newBackend off Linux = %v, %v", b, err)
	}
}

func TestNewRefusesNilAllocator(t *testing.T) {
	if _, err := New(nil); !errors.Is(err, enclave.ErrAllocatorNotConstructed) {
		t.Fatalf("New(nil) = %v", err)
	}
	f := successGuest()
	if _, err := newBackend(nil, f.os()); !errors.Is(err, enclave.ErrAllocatorNotConstructed) || f.path != "" {
		t.Fatalf("newBackend(nil) = %v, device opened %q", err, f.path)
	}
}

// TestNewOnThisHost runs New against the real kernel. It holds the error
// contract wherever it runs: a backend that confines the process inside a TD
// the host cannot debug, an error matching ErrTDXGuestUnavailable everywhere
// else.
func TestNewOnThisHost(t *testing.T) {
	b, err := New(newAllocator(t))
	if err != nil {
		if b != nil || !errors.Is(err, ErrTDXGuestUnavailable) {
			t.Fatalf("New = %v, %v; want ErrTDXGuestUnavailable", b, err)
		}
		return
	}
	if c, ok := b.(enclave.Confiner); !ok || !c.ConfinesProcess() {
		t.Fatal("backend does not confine the process")
	}
}

// otherImportAllocator is an Allocator whose Import makes a handle that is
// not a locked enclave.
type otherImportAllocator struct {
	enclave.Allocator
	destroyed bool
}

type bareHandle struct{ a *otherImportAllocator }

func (bareHandle) Size() int                { return 0 }
func (bareHandle) IsAlive() bool            { return true }
func (h bareHandle) Destroy() error         { h.a.destroyed = true; return nil }
func (bareHandle) Backend() enclave.Backend { return enclave.DefaultBackend() }
func (a *otherImportAllocator) Import(context.Context, []byte, ...enclave.ImportOption) (enclave.Handle, error) {
	return bareHandle{a: a}, nil
}

func TestBackendImportForeignHandle(t *testing.T) {
	a := &otherImportAllocator{Allocator: newAllocator(t)}
	b, err := newBackend(a, successGuest().os())
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.(enclave.Importer).Import(context.Background(), []byte{1})
	if !errors.Is(err, enclave.ErrCapabilityUnsupported) || !a.destroyed {
		t.Fatalf("Import = %v, destroyed %v", err, a.destroyed)
	}
}
