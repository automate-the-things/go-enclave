//go:build linux && (386 || amd64 || arm64 || loong64 || riscv64 || s390x)

package enclave

import (
	"context"
	"errors"
	"sync/atomic"
	"syscall"
	"testing"
)

// countUnlocks counts munlock calls without changing what they do.
func countUnlocks(t *testing.T) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	prev := unlockMemory
	swapSeam(t, &unlockMemory, func(b []byte) error {
		calls.Add(1)
		return prev(b)
	})
	return &calls
}

// refuseUnmap refuses munmap while *refusing is true.
func refuseUnmap(t *testing.T) *atomic.Bool {
	t.Helper()
	var refusing atomic.Bool
	refusing.Store(true)
	prev := unmapMemory
	swapSeam(t, &unmapMemory, func(b []byte) error {
		if refusing.Load() {
			return syscall.EINVAL
		}
		return prev(b)
	})
	return &refusing
}

func TestLinuxSecretmem_HeldImportKeepsItsCharge(t *testing.T) {
	requireCleanLedger(t)
	memfdStandIn(t, 0)
	b, a := newSecretMemoryForTest(t, 1<<20)
	unlocks := countUnlocks(t)
	swapSeam(t, &excludeCoreDump, func([]byte) error { return syscall.EINVAL })
	refusing := refuseUnmap(t)

	material := []byte("secretmem material")
	want := LockedSize(len(material))
	h, err := b.Import(context.Background(), material, WithPurpose(PurposeMaterial))
	if h != nil {
		t.Fatalf("Import returned a handle %v beside %v", h, err)
	}
	if !errors.Is(err, ErrLockedMemoryUnavailable) {
		t.Fatalf("Import = %v, want ErrLockedMemoryUnavailable", err)
	}
	if !pagesHeld(err) || !lockedPagesHeld(err) {
		t.Fatalf("Import = %v: pagesHeld %t, lockedPagesHeld %t, want both", err, pagesHeld(err), lockedPagesHeld(err))
	}
	if a.InUse() != want {
		t.Fatalf("InUse() = %d with the secretmem pages still mapped, want %d", a.InUse(), want)
	}
	if n := orphanCount(); n != 1 {
		t.Fatalf("orphanCount() = %d, want 1", n)
	}
	if n := unlocks.Load(); n != 0 {
		t.Fatalf("munlock called %d times on secretmem pages, want 0", n)
	}

	refusing.Store(false)
	if remaining := sweep(t); remaining != 0 {
		t.Fatalf("WipeAll left %d entries, want 0", remaining)
	}
	if a.InUse() != 0 {
		t.Fatalf("InUse() = %d after WipeAll released the pages, want 0", a.InUse())
	}
	if n := unlocks.Load(); n != 0 {
		t.Fatalf("munlock called %d times on secretmem pages by the retry, want 0", n)
	}
}

func TestLinuxSecretmem_HeldDestroyKeepsItsCharge(t *testing.T) {
	requireCleanLedger(t)
	memfdStandIn(t, 0)
	b, a := newSecretMemoryForTest(t, 1<<20)
	unlocks := countUnlocks(t)

	h, err := b.Import(context.Background(), []byte("secretmem material"), WithPurpose(PurposeMaterial))
	if err != nil {
		t.Fatalf("Import = %v", err)
	}
	charged := a.InUse()
	refusing := refuseUnmap(t)

	err = h.Destroy()
	if !lockedPagesHeld(err) {
		t.Fatalf("Destroy = %v, want locked pages held", err)
	}
	if a.InUse() != charged {
		t.Fatalf("InUse() = %d after a refused munmap, want %d", a.InUse(), charged)
	}
	if n := unlocks.Load(); n != 0 {
		t.Fatalf("munlock called %d times on secretmem pages, want 0", n)
	}

	refusing.Store(false)
	if err := h.Destroy(); err != nil {
		t.Fatalf("second Destroy = %v", err)
	}
	if a.InUse() != 0 {
		t.Fatalf("InUse() = %d after Destroy, want 0", a.InUse())
	}
	if n := unlocks.Load(); n != 0 {
		t.Fatalf("munlock called %d times on secretmem pages by the retry, want 0", n)
	}
}
