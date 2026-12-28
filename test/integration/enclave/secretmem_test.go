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
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backendtest"
)

// newSecretMemory builds the secretmem backend over a fresh Allocator.
func newSecretMemory() (enclave.Backend, error) {
	a, err := enclave.NewAllocator(1 << 20)
	if err != nil {
		return nil, err
	}
	return enclave.NewSecretMemory(a)
}

// mustSecretMemory returns the secretmem backend, or fails naming why this
// host cannot run it and the prerequisite the integration suite needs:
// memfd_secret enabled (on by default from Linux 6.5, not
// secretmem.enable=0), not filtered by a seccomp profile or an LSM, and
// RLIMIT_MEMLOCK headroom. It runs in the parent process, so the refusal is
// reported there rather than as an isolated child's failure.
func mustSecretMemory(t *testing.T) enclave.Backend {
	t.Helper()
	b, err := newSecretMemory()
	if errors.Is(err, enclave.ErrMemfdSecretUnavailable) {
		t.Fatalf("this platform has no memfd_secret (%v); the integration suite needs Linux with memfd_secret enabled", err)
	}
	if err != nil {
		t.Fatalf("NewSecretMemory: %v", err)
	}
	if err := b.(enclave.Prober).Probe(t.Context()); err != nil {
		if !errors.Is(err, enclave.ErrMemfdSecretUnavailable) {
			t.Fatalf("Probe = %v, want a refusal matching ErrMemfdSecretUnavailable", err)
		}
		t.Fatalf("the host refuses memfd_secret (%v); the integration suite needs memfd_secret enabled (not secretmem.enable=0), not filtered by seccomp or an LSM, and RLIMIT_MEMLOCK headroom", err)
	}
	return b
}

func TestLinuxSecretmem_PassesBackendConformance(t *testing.T) {
	mustSecretMemory(t)
	cfg := backendtest.Config{
		New:                 newSecretMemory,
		BackendCapabilities: []enclave.Capability{enclave.CapabilityImport, enclave.CapabilityProbe},
		Handles: []backendtest.HandleCase{{
			Name:         "material",
			Import:       []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)},
			ImportSize:   32,
			Capabilities: []enclave.Capability{enclave.CapabilityBytes, enclave.CapabilityFreeze},
		}},
		Logf: t.Logf,
		// The sweep reads the process through /proc/self/mem, which the
		// kernel refuses for secretmem pages: the property this backend adds.
		SkipResidueSweep: "memfd_secret pages are unreadable through /proc/self/mem",
	}
	if err := backendtest.TestBackend(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxSecretmem_DetectSelectsItAboveLockedMemory(t *testing.T) {
	mustSecretMemory(t)
	// Registration is for the life of the process, so it happens in a child.
	isolated(t, childOpts{}, func(t *testing.T) {
		b, err := newSecretMemory()
		if err != nil {
			t.Fatalf("NewSecretMemory: %v", err)
		}
		if err := enclave.Register(b); err != nil {
			t.Fatalf("Register: %v", err)
		}
		selected, results := enclave.Detect(t.Context())
		if selected != b {
			t.Fatalf("Detect selected %q, want %q", selected.Name(), enclave.SecretMemoryBackendName)
		}
		if r := resultOf(t, results, enclave.SecretMemoryBackendName); r.Rank != 1 || r.Err != nil {
			t.Fatalf("secretmem result = %+v, want rank 1, usable", r)
		}
		if r := resultOf(t, results, enclave.LockedMemoryBackendName); r.Rank != 0 || r.Err != nil {
			t.Fatalf("locked-memory result = %+v, want rank 0, usable (outranked)", r)
		}

		want := []byte("selected by detection")
		h, err := selected.(enclave.Importer).Import(t.Context(), bytes.Clone(want), enclave.WithPurpose(enclave.PurposeMaterial))
		if err != nil {
			t.Fatalf("Import: %v", err)
		}
		t.Cleanup(func() { _ = h.Destroy() })
		if h.Backend() != b {
			t.Fatalf("the handle reports backend %q, not the one Detect selected", h.Backend().Name())
		}
		if eq, err := h.(enclave.ByteAccess).EqualTo(want); err != nil || !eq {
			t.Fatalf("EqualTo = %t, %v; want the imported material", eq, err)
		}
	})
}

func TestLinuxSecretmem_OpenInDecryptsIntoSecretmem(t *testing.T) {
	mustSecretMemory(t)
	b, err := newSecretMemory()
	if err != nil {
		t.Fatalf("NewSecretMemory: %v", err)
	}
	imp := b.(enclave.Importer)

	// The material is imported into secretmem from a heap clone, which the
	// import wipes, and sealed from that handle with no further heap copy.
	want := []byte("opened into memfd_secret pages")
	src, err := imp.Import(t.Context(), bytes.Clone(want), enclave.WithPurpose(enclave.PurposeMaterial))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	t.Cleanup(func() { _ = src.Destroy() })
	s, err := enclave.NewSealedFrom(t.Context(), src)
	if err != nil {
		t.Fatalf("NewSealedFrom: %v", err)
	}
	t.Cleanup(func() { _ = s.Destroy() })

	h, err := s.OpenIn(t.Context(), b)
	if err != nil {
		t.Fatalf("OpenIn(secretmem): %v", err)
	}
	t.Cleanup(func() { _ = h.Destroy() })
	if h.Backend() != b {
		t.Fatalf("OpenIn returned a handle of %q, want %q", h.Backend().Name(), enclave.SecretMemoryBackendName)
	}
	if eq, err := h.(enclave.ByteAccess).EqualTo(want); err != nil || !eq {
		t.Fatalf("EqualTo = %t, %v; want the sealed material", eq, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if h, err := s.OpenIn(ctx, b); h != nil || !errors.Is(err, enclave.ErrOpenFailed) || !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenIn(canceled) = %v, %v; want ErrOpenFailed carrying context.Canceled", h, err)
	}
}

// TestLinuxSecretmem_MappingsAreUndumpableAndGuarded checks the smaps flags,
// size, backing, permissions and guards of imported and opened handles.
//
// It does not check VM_LOCKED ("lo"), because kernels differ: those without
// the fix for CVE-2026-93243 set it on a secretmem mapping, and those with it
// do not. Neither swaps the pages, which every version marks unevictable.
func TestLinuxSecretmem_MappingsAreUndumpableAndGuarded(t *testing.T) {
	mustSecretMemory(t)
	isolated(t, childOpts{}, func(t *testing.T) {
		b, err := newSecretMemory()
		if err != nil {
			t.Fatalf("NewSecretMemory: %v", err)
		}

		type subject struct {
			name string
			h    enclave.Handle
			size int
		}
		var subjects []subject
		add := func(name string, size int, h enclave.Handle, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			t.Cleanup(func() {
				if err := h.Destroy(); err != nil {
					t.Errorf("%s: Destroy: %v", name, err)
				}
			})
			subjects = append(subjects, subject{name: name, h: h, size: size})
		}
		importOf := func(material []byte) (enclave.Handle, error) {
			return b.(enclave.Importer).Import(t.Context(), material, enclave.WithPurpose(enclave.PurposeMaterial))
		}

		h, err := importOf(bytes.Repeat([]byte{1}, 32))
		add("Import", 32, h, err)
		large := 3*int(enclave.LockedSize(1)) + 1
		h, err = importOf(bytes.Repeat([]byte{2}, large))
		add("Import (multi-page)", large, h, err)

		src, err := importOf(bytes.Repeat([]byte{3}, 40))
		if err != nil {
			t.Fatalf("Import of the material to seal: %v", err)
		}
		t.Cleanup(func() { _ = src.Destroy() })
		sealed, err := enclave.NewSealedFrom(t.Context(), src)
		if err != nil {
			t.Fatalf("NewSealedFrom: %v", err)
		}
		t.Cleanup(func() { _ = sealed.Destroy() })
		h, err = sealed.OpenIn(t.Context(), b)
		add("Sealed.OpenIn", 40, h, err)

		maps := readSmaps(t)
		for _, s := range subjects {
			addr := dataAddr(t, s.h.(enclave.ByteAccess))
			v, i, ok := vmaAt(maps, addr)
			if !ok {
				t.Errorf("%s: data address %#x is in no mapping", s.name, addr)
				continue
			}
			// The kernel sets VM_DONTDUMP on secretmem itself, so this does
			// not show that the module asked for the exclusion.
			if !v.flags["dd"] {
				t.Errorf("%s: mapping is not excluded from core dumps (no VM_DONTDUMP \"dd\"): %s", s.name, v)
			}
			if !v.flags["dc"] {
				t.Errorf("%s: mapping is not excluded from fork (no VM_DONTCOPY \"dc\"): %s", s.name, v)
			}
			if want := enclave.LockedSize(s.size); v.size() != want {
				t.Errorf("%s: mapping is %d bytes, want LockedSize(%d) = %d: %s", s.name, v.size(), s.size, want, v)
			}
			if !strings.Contains(v.name, "secretmem") {
				t.Errorf("%s: mapping is named %q, want the kernel's secretmem file: %s", s.name, v.name, v)
			}
			// Frozen, and shared: secretmem has no private mapping.
			if v.perms != "r--s" {
				t.Errorf("%s: permissions %s, want r--s: %s", s.name, v.perms, v)
			}
			checkGuards(t, s.name, maps, i)
		}
	})
}
