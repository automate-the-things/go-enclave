//go:build linux

package backendtest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// missizedHandle is a locked region whose Size is not the length of the view
// its WithBytes lends.
type missizedHandle struct {
	enclave.ByteAccess
	size int
}

func (h missizedHandle) Size() int { return h.size }

// viewCase is a case whose handles claim size bytes and lend a view of view
// random bytes. It appends each region it makes to made.
func viewCase(name string, size, view int, made *[]enclave.Handle) HandleCase {
	return HandleCase{
		Name: name,
		New: func(context.Context, enclave.Backend) (enclave.Handle, error) {
			m, err := enclave.NewMemorySized(view)
			if err != nil {
				return nil, err
			}
			*made = append(*made, m)
			if err := m.WithBytes(func(b []byte) error {
				_, err := rand.Read(b)
				return err
			}); err != nil {
				_ = m.Destroy()
				return nil, err
			}
			return missizedHandle{ByteAccess: m, size: size}, nil
		},
		Capabilities: []enclave.Capability{enclave.CapabilityBytes},
	}
}

// TestBackendConformance_ResidueReportsViewLength proves the residue check
// reports a view whose length is not Size with both lengths, releases the
// handle, and still sweeps the case that follows.
func TestBackendConformance_ResidueReportsViewLength(t *testing.T) {
	const size = 32
	for _, tc := range []struct {
		name string
		view int
	}{
		{name: "longer", view: size + 1},
		{name: "shorter", view: size - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var made []enclave.Handle
			cfg := Config{
				New: func() (enclave.Backend, error) { return enclave.DefaultBackend(), nil },
				Handles: []HandleCase{
					viewCase("missized", size, tc.view, &made),
					viewCase("valid", size, size, &made),
				},
			}
			var notes []string
			r := &report{ctx: context.Background(), logf: func(format string, args ...any) {
				notes = append(notes, fmt.Sprintf(format, args...))
			}}
			r.run(checkResidue, cfg)

			if len(r.findings) != 1 {
				t.Fatalf("findings = %v; want only the view length of the first case", r.findings)
			}
			var pe *PropertyError
			if !errors.As(r.findings[0], &pe) || pe.Property != "residue" {
				t.Fatalf("finding = %v; want a residue *PropertyError", r.findings[0])
			}
			for _, want := range []string{
				"missized: ", fmt.Sprintf("view of %d bytes", tc.view), fmt.Sprintf("Size is %d", size),
			} {
				if !strings.Contains(pe.Detail, want) {
					t.Errorf("detail = %q; want it to contain %q", pe.Detail, want)
				}
			}
			if !slices.ContainsFunc(notes, func(n string) bool {
				return strings.HasPrefix(n, "backendtest: valid: residue sweep ran")
			}) {
				t.Errorf("notes = %q; want one that the second case was swept", notes)
			}
			if len(made) != 2 {
				t.Fatalf("the check made %d handles; want 2", len(made))
			}
			for i, h := range made {
				if h.IsAlive() {
					t.Errorf("handle %d is alive after the check", i)
				}
			}
		})
	}
}
