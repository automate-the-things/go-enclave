// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build integration

package enclave_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/internal/memscan"
)

// Covers Sealer.Destroy and SoftwareProvider.Destroy as the kernel sees them:
// locked memory returns to its baseline however many sealers come and go,
// and a destroyed sealer or provider fails closed.

// TestSealing_DestroyedSealersReturnTheirLockedMemory creates, uses and destroys many
// sealers of each shape and requires VmLck back at its baseline.
func TestSealing_DestroyedSealersReturnTheirLockedMemory(t *testing.T) {
	isolated(t, childOpts{}, func(t *testing.T) {
		ctx := context.Background()
		a, err := enclave.NewAllocator(1 << 16)
		if err != nil {
			t.Fatalf("NewAllocator: %v", err)
		}
		// Each shape returns its options and, for an injected provider the
		// sealer does not own, the provider's own release.
		shapes := map[string]func() ([]enclave.SealerOption, func() error){
			"default": func() ([]enclave.SealerOption, func() error) { return nil, nil },
			"per-operation": func() ([]enclave.SealerOption, func() error) {
				p := enclave.NewSoftwareProvider()
				return []enclave.SealerOption{enclave.WithKeyProtector(p)}, p.Destroy
			},
			"rotating root key": func() ([]enclave.SealerOption, func() error) {
				return []enclave.SealerOption{enclave.WithKEKRotationLimit(1)}, nil
			},
		}
		base := vmLck(t)
		for name, shape := range shapes {
			for i := range 64 {
				opts, release := shape()
				s, err := enclave.NewSealer(opts...)
				if err != nil {
					t.Fatalf("%s: NewSealer: %v", name, err)
				}
				n := newNeedle(t)
				v := sealNeedle(t, ctx, s, n)
				w := sealNeedle(t, ctx, s, newNeedle(t))
				o, err := openInAllocator(t, ctx, v, a)
				if err != nil {
					t.Fatalf("%s %d: OpenIn: %v", name, i, err)
				}
				_ = o.Destroy()
				if err := s.Destroy(); err != nil {
					t.Fatalf("%s %d: Destroy: %v", name, i, err)
				}
				if _, err := v.Open(ctx); !errors.Is(err, enclave.ErrSealerDestroyed) {
					t.Errorf("%s: Open after Destroy = %v, want ErrSealerDestroyed", name, err)
				}
				if err := w.Openable(); !errors.Is(err, enclave.ErrSealerDestroyed) {
					t.Errorf("%s: Openable after Destroy = %v, want ErrSealerDestroyed", name, err)
				}
				buf := heapBytes(needleLen)
				if _, err := s.Seal(ctx, buf); !errors.Is(err, enclave.ErrSealerDestroyed) || !memscan.AllZero(buf) {
					t.Errorf("%s: Seal after Destroy = %v (wiped=%t), want ErrSealerDestroyed and a wiped slice", name, err, memscan.AllZero(buf))
				}
				if err := s.Destroy(); err != nil {
					t.Errorf("%s: second Destroy = %v", name, err)
				}
				if err := v.Destroy(); err != nil {
					t.Errorf("%s: Sealed.Destroy = %v", name, err)
				}
				_ = w.Destroy()
				if release != nil {
					if err := release(); err != nil {
						t.Errorf("%s: provider Destroy = %v", name, err)
					}
				}
			}
		}
		if got := vmLck(t); got != base {
			t.Errorf("VmLck = %d after destroying every sealer, want the baseline %d", got, base)
		}
		if held, err := enclave.WipeAll(ctx); held != 0 || err != nil {
			t.Errorf("WipeAll = (%d, %v), want (0, nil): Destroy left something on the ledger", held, err)
		}
	})
}

// TestSealing_SealerDestroyLeavesAnInjectedProviderToItsOwner: an injected
// SoftwareProvider survives the sealer's Destroy, and its own Destroy then
// fails closed a per-operation sealer over it and a root-key sealer that has
// not unsealed its root yet.
func TestSealing_SealerDestroyLeavesAnInjectedProviderToItsOwner(t *testing.T) {
	isolated(t, childOpts{}, func(t *testing.T) {
		ctx := context.Background()
		p := enclave.NewSoftwareProvider()

		first, err := enclave.NewSealer(enclave.WithKeyProtector(p))
		if err != nil {
			t.Fatalf("NewSealer: %v", err)
		}
		sealNeedle(t, ctx, first, newNeedle(t)).Destroy()
		if err := first.Destroy(); err != nil {
			t.Fatalf("Destroy: %v", err)
		}

		perOp, err := enclave.NewSealer(enclave.WithKeyProtector(p))
		if err != nil {
			t.Fatalf("NewSealer: %v", err)
		}
		n := newNeedle(t)
		v := sealNeedle(t, ctx, perOp, n)
		defer v.Destroy()
		requireOpensTo(t, ctx, v, n)

		rootKey, err := enclave.NewSealer(enclave.WithRootUnsealer(p))
		if err != nil {
			t.Fatalf("NewSealer: %v", err)
		}

		if err := p.Destroy(); err != nil {
			t.Fatalf("provider Destroy: %v", err)
		}
		if err := p.Destroy(); err != nil {
			t.Errorf("second provider Destroy = %v", err)
		}
		if _, err := perOp.Seal(ctx, heapBytes(needleLen)); !errors.Is(err, enclave.ErrSealerDestroyed) {
			t.Errorf("per-operation Seal after the provider's Destroy = %v, want ErrSealerDestroyed", err)
		}
		if _, err := v.Open(ctx); !errors.Is(err, enclave.ErrSealerDestroyed) {
			t.Errorf("Open after the provider's Destroy = %v, want ErrSealerDestroyed", err)
		}
		if err := v.Openable(); !errors.Is(err, enclave.ErrSealerDestroyed) {
			t.Errorf("Openable after the provider's Destroy = %v, want ErrSealerDestroyed", err)
		}
		if _, err := rootKey.Seal(ctx, heapBytes(needleLen)); !errors.Is(err, enclave.ErrSealerDestroyed) {
			t.Errorf("root-key Seal over a destroyed provider = %v, want ErrSealerDestroyed", err)
		}
		if held, err := enclave.WipeAll(ctx); held != 0 || err != nil {
			t.Errorf("WipeAll = (%d, %v), want (0, nil)", held, err)
		}
	})
}

// TestSealing_SealerDestroyDuringABlockedUnseal: Destroy returns while the provider
// is still unsealing, and the root it then delivers is released, never
// published.
func TestSealing_SealerDestroyDuringABlockedUnseal(t *testing.T) {
	isolated(t, childOpts{}, func(t *testing.T) {
		ctx := context.Background()
		g := &gatedUnsealer{soft: enclave.NewSoftwareProvider(), entered: make(chan struct{}), release: make(chan struct{})}
		s, err := enclave.NewSealer(enclave.WithRootUnsealer(g))
		if err != nil {
			t.Fatalf("NewSealer: %v", err)
		}
		result := make(chan error, 1)
		go func() {
			_, err := s.Seal(ctx, heapBytes(needleLen))
			result <- err
		}()
		receive(t, g.entered, "the Seal's UnsealRoot starts")
		if err := s.Destroy(); err != nil {
			t.Fatalf("Destroy: %v", err)
		}
		close(g.release)
		if err := receive(t, result, "the Seal that overlapped Destroy returns"); !errors.Is(err, enclave.ErrSealerDestroyed) {
			t.Fatalf("Seal raced by Destroy = %v, want ErrSealerDestroyed", err)
		}
		if err := g.soft.Destroy(); err != nil {
			t.Fatalf("provider Destroy: %v", err)
		}
		if held, err := enclave.WipeAll(ctx); held != 0 || err != nil {
			t.Errorf("WipeAll = (%d, %v), want (0, nil): the pending root outlived Destroy", held, err)
		}
	})
}

// TestSealing_UnconstructedSealerAndRedactedFormatting: SetSealer refuses a
// Sealer that NewSealer did not build, and a typed-nil one, installing
// nothing, and %#v never prints an enclave's contents.
func TestSealing_UnconstructedSealerAndRedactedFormatting(t *testing.T) {
	isolated(t, childOpts{}, func(t *testing.T) {
		ctx := context.Background()
		if err := enclave.SetSealer(foreignSealer{}); !errors.Is(err, enclave.ErrSealerNotConstructed) {
			t.Errorf("SetSealer(foreign Sealer) = %v, want ErrSealerNotConstructed", err)
		}
		if err := enclave.SetSealer((*foreignSealer)(nil)); !errors.Is(err, enclave.ErrNilSealer) {
			t.Errorf("SetSealer(typed-nil Sealer) = %v, want ErrNilSealer", err)
		}

		s, err := enclave.NewSealer()
		if err != nil {
			t.Fatalf("NewSealer: %v", err)
		}
		defer func() { _ = s.Destroy() }()
		// Installation is one-shot, so this succeeds only if the refusals
		// above installed nothing.
		if err := enclave.SetSealer(s); err != nil {
			t.Errorf("SetSealer after the refusals = %v, want nil: a refusal installed a sealer", err)
		}
		v := sealNeedle(t, ctx, s, newNeedle(t))
		o, err := v.Open(ctx)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		for what, got := range map[string]string{
			"Sealed": fmt.Sprintf("%#v", v),
			"Memory": fmt.Sprintf("%#v", o),
		} {
			if want := map[string]string{"Sealed": "Sealed(sealed)", "Memory": "Memory(redacted)"}[what]; got != want {
				t.Errorf("%%#v of a %s = %q, want its redacted form %q", what, got, want)
			}
		}
		_ = o.Destroy()
		v.Destroy()
		if got := fmt.Sprintf("%#v", v); got != "Sealed(destroyed)" {
			t.Errorf("%%#v of a destroyed Sealed = %q", got)
		}
	})
}

// foreignSealer is a Sealer this package did not build.
type foreignSealer struct{}

func (foreignSealer) Seal(context.Context, []byte) (enclave.Sealed, error) { return nil, nil }

func (foreignSealer) SealFrom(context.Context, enclave.Handle) (enclave.Sealed, error) {
	return nil, nil
}

func (foreignSealer) Mode() enclave.Mode { return enclave.ModeRootKey }

func (foreignSealer) Destroy() error { return nil }
