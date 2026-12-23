package armtrustzone

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeremyhahn/go-enclave"
)

// benchSize is the length in bytes of the material each benchmark iteration
// draws or stores: one GET_RANDOM, well under the TA's per-call limit, and
// one vault item.
const benchSize = 32

// benchBody is one sub-benchmark: a name under its benchmark and the body,
// which opens its sessions with connect.
type benchBody struct {
	name string
	fn   func(*testing.B, func() (*Backend, error))
}

// openUseCloseRandomBodies and accessRandomBodies are the bodies a backend
// connected without a vault group runs: Random, the body earlier figures
// were measured with. The optee-tagged benchmarks run these, since the
// pinned fixture image holds no vault TA and Connect there sets no vault
// group.
var (
	openUseCloseRandomBodies = []benchBody{{"Random", benchOpenUseCloseRandom}}
	accessRandomBodies       = []benchBody{{"Random", benchAccessRandom}}
)

// openUseCloseBodies and accessBodies are every body, Random and Vault. The
// Vault bodies need a backend connected with WithVaultGroup and fail at
// Vault on one without it, so they run only where a vault group is
// configured.
var (
	openUseCloseBodies = []benchBody{{"Random", benchOpenUseCloseRandom}, {"Vault", benchOpenUseCloseVault}}
	accessBodies       = []benchBody{{"Random", benchAccessRandom}, {"Vault", benchAccessVault}}
)

// benchOpenUseClose measures the short-lived pattern the backend is for, one
// sub-benchmark per body in bodies. Each reports the cycles per second as
// ops/s and the time per cycle as ns/access.
func benchOpenUseClose(b *testing.B, bodies []benchBody, connect func() (*Backend, error)) {
	b.Helper()
	runBodies(b, bodies, connect)
}

// benchAccess measures one access on an open session, one sub-benchmark per
// body in bodies. Each reports the accesses per second as ops/s and the time
// per access as ns/access.
func benchAccess(b *testing.B, bodies []benchBody, connect func() (*Backend, error)) {
	b.Helper()
	runBodies(b, bodies, connect)
}

// runBodies runs each body as a sub-benchmark of b.
func runBodies(b *testing.B, bodies []benchBody, connect func() (*Backend, error)) {
	b.Helper()
	for _, body := range bodies {
		b.Run(body.name, func(b *testing.B) { body.fn(b, connect) })
	}
}

// benchOpenUseCloseRandom: each iteration opens a session (Connect, which
// also runs GET_INFO), draws benchSize bytes into locked memory with one
// Random, destroys the handle and closes the session.
func benchOpenUseCloseRandom(b *testing.B, connect func() (*Backend, error)) {
	b.Helper()
	ctx := context.Background()
	n := 0
	for b.Loop() {
		be, err := connect()
		if err != nil {
			b.Fatalf("open: %v", err)
		}
		h, err := be.Random(ctx, benchSize)
		if err != nil {
			_ = be.Close()
			b.Fatalf("use: Random(%d): %v", benchSize, err)
		}
		if err := h.Destroy(); err != nil {
			_ = be.Close()
			b.Fatalf("use: Destroy: %v", err)
		}
		if err := be.Close(); err != nil {
			b.Fatalf("close: %v", err)
		}
		n++
	}
	reportRate(b, n)
}

// benchOpenUseCloseVault: each iteration connects with the vault group
// (both sessions and their GET_INFO), imports benchSize bytes into the vault
// as material, reads the stored item once, destroys it and closes the
// backend.
func benchOpenUseCloseVault(b *testing.B, connect func() (*Backend, error)) {
	b.Helper()
	ctx := context.Background()
	material := make([]byte, benchSize)
	n := 0
	for b.Loop() {
		be, err := connect()
		if err != nil {
			b.Fatalf("open: %v", err)
		}
		v, err := be.Vault()
		if err != nil {
			_ = be.Close()
			b.Fatalf("open: Vault: %v", err)
		}
		fillMaterial(material)
		h, err := v.Import(ctx, material, enclave.WithPurpose(enclave.PurposeMaterial))
		if err != nil {
			_ = be.Close()
			b.Fatalf("use: Import(%d): %v", benchSize, err)
		}
		if err := readItem(h); err != nil {
			_ = h.Destroy()
			_ = be.Close()
			b.Fatalf("use: read: %v", err)
		}
		if err := h.Destroy(); err != nil {
			_ = be.Close()
			b.Fatalf("use: Destroy: %v", err)
		}
		if err := be.Close(); err != nil {
			b.Fatalf("close: %v", err)
		}
		n++
	}
	reportRate(b, n)
}

// benchAccessRandom: each iteration is one GET_RANDOM of benchSize bytes
// into the same locked buffer.
func benchAccessRandom(b *testing.B, connect func() (*Backend, error)) {
	b.Helper()
	be, err := connect()
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	defer func() {
		if err := be.Close(); err != nil {
			b.Errorf("close: %v", err)
		}
	}()
	mem, err := enclave.NewMemorySized(benchSize)
	if err != nil {
		b.Fatalf("NewMemorySized(%d): %v", benchSize, err)
	}
	defer func() {
		if err := mem.Destroy(); err != nil {
			b.Errorf("Destroy: %v", err)
		}
	}()
	ctx := context.Background()
	plan := chunkPlan(benchSize)
	n := 0
	err = mem.WithBytes(func(dst []byte) error {
		for b.Loop() {
			if err := be.c.fillRandom(ctx, dst, plan); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		b.Fatalf("access: GET_RANDOM(%d): %v", benchSize, err)
	}
	reportRate(b, n)
}

// benchAccessVault: one item of benchSize bytes is stored before the loop on
// one open vault session, and each iteration is one read of it.
func benchAccessVault(b *testing.B, connect func() (*Backend, error)) {
	b.Helper()
	be, err := connect()
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	defer func() {
		if err := be.Close(); err != nil {
			b.Errorf("close: %v", err)
		}
	}()
	v, err := be.Vault()
	if err != nil {
		b.Fatalf("open: Vault: %v", err)
	}
	material := make([]byte, benchSize)
	fillMaterial(material)
	h, err := v.Import(context.Background(), material, enclave.WithPurpose(enclave.PurposeMaterial))
	if err != nil {
		b.Fatalf("Import(%d): %v", benchSize, err)
	}
	defer func() {
		if err := h.Destroy(); err != nil {
			b.Errorf("Destroy: %v", err)
		}
	}()
	n := 0
	for b.Loop() {
		if err := readItem(h); err != nil {
			b.Fatalf("access: read: %v", err)
		}
		n++
	}
	reportRate(b, n)
}

// fillMaterial writes a fixed pattern into material, which Import wipes.
func fillMaterial(material []byte) {
	for i := range material {
		material[i] = byte(i + 1)
	}
}

// readItem reads h's item once and checks its length.
func readItem(h enclave.Handle) error {
	ba, ok := h.(enclave.ByteAccess)
	if !ok {
		return fmt.Errorf("handle %T has no byte access", h)
	}
	return ba.WithBytes(func(buf []byte) error {
		if len(buf) != benchSize {
			return fmt.Errorf("read %d bytes, want %d", len(buf), benchSize)
		}
		return nil
	})
}

// reportRate reports n operations over the benchmark's elapsed time as
// ops/s and ns/access.
func reportRate(b *testing.B, n int) {
	b.Helper()
	elapsed := b.Elapsed()
	if n == 0 || elapsed <= 0 {
		b.Fatalf("no operations measured (n=%d, elapsed=%v)", n, elapsed)
	}
	b.ReportMetric(float64(n)/elapsed.Seconds(), "ops/s")
	b.ReportMetric(float64(elapsed.Nanoseconds())/float64(n), "ns/access")
}
