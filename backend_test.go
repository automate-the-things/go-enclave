// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fakeBackend is a backend with a chosen name.
type fakeBackend struct{ name string }

func (b *fakeBackend) Name() string { return b.name }

// registerForTest registers b and unregisters it when t ends, which only a
// test may do: the registry never rebinds a name.
func registerForTest(t *testing.T, b Backend) {
	t.Helper()
	if err := Register(b); err != nil {
		t.Fatalf("Register(%q) = %v", b.Name(), err)
	}
	t.Cleanup(func() {
		backendsMu.Lock()
		delete(backends, b.Name())
		backendsMu.Unlock()
	})
}

// mustReturn runs fn and ends the process if fn does not return in time. A
// stuck fn may hold the registry lock, which the test's cleanups need, and a
// panic on the test's own goroutine runs those cleanups first. So the panic
// comes from the timer's goroutine, where nothing recovers it.
func mustReturn(what string, fn func()) {
	timer := time.AfterFunc(10*time.Second, func() {
		panic(what + " did not return: the registry lock is held across a call into a backend")
	})
	defer timer.Stop()
	fn()
}

// lookupNamer is a backend whose Name reads the registry and calls Register,
// so it deadlocks if Register calls it with the registry locked, for reading
// or for writing.
type lookupNamer struct{ lookupErr, registerErr error }

const lookupNamerName = "test-name-uses-registry"

func (b *lookupNamer) Name() string {
	_, b.lookupErr = Lookup(LockedMemoryBackendName)
	_ = BackendNames()
	// The name is taken, so this takes the write lock and changes nothing.
	b.registerErr = Register(&fakeBackend{name: LockedMemoryBackendName})
	return lookupNamerName
}

func TestRegister_CallsNameWithTheRegistryUnlocked(t *testing.T) {
	b := &lookupNamer{}
	// Not registerForTest: its cleanup calls Name with the registry locked.
	t.Cleanup(func() {
		backendsMu.Lock()
		delete(backends, lookupNamerName)
		backendsMu.Unlock()
	})
	var err error
	mustReturn("Register", func() { err = Register(b) })
	if err != nil {
		t.Fatalf("Register = %v", err)
	}
	if b.lookupErr != nil {
		t.Fatalf("Lookup from inside Name = %v", b.lookupErr)
	}
	if !errors.Is(b.registerErr, ErrBackendExists) {
		t.Fatalf("Register of a taken name from inside Name = %v, want ErrBackendExists", b.registerErr)
	}
	if got, err := Lookup(lookupNamerName); err != nil || got != b {
		t.Fatalf("Lookup(%q) = (%v, %v), want the registered instance", lookupNamerName, got, err)
	}
}

// TestImport_RegistersOnlyTheDefaultBackend checks what the registry held when
// TestMain started: after every package initializer, before any test.
func TestImport_RegistersOnlyTheDefaultBackend(t *testing.T) {
	if want := []string{LockedMemoryBackendName}; !slices.Equal(backendsAtStart, want) {
		t.Fatalf("importing the package registered %q, want %q", backendsAtStart, want)
	}
}

func TestRegister_ConcurrentRegistrationsAndLookups(t *testing.T) {
	const n = 16
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		b := &fakeBackend{name: "test-concurrent-" + strconv.Itoa(i)}
		t.Cleanup(func() {
			backendsMu.Lock()
			delete(backends, b.name)
			backendsMu.Unlock()
		})
		wg.Go(func() {
			errs[i] = Register(b)
			if got, err := Lookup(b.name); err == nil && got != b {
				errs[i] = errors.New("lookup returned another backend")
			} else if err != nil && errs[i] == nil {
				errs[i] = fmt.Errorf("lookup after its Register returned nil: %w", err)
			}
			_ = BackendNames()
		})
	}
	// Meanwhile n more race to register one name; exactly one may win.
	var dup sync.WaitGroup
	won := make(chan struct{}, n)
	for range n {
		dup.Go(func() {
			if Register(&fakeBackend{name: "test-concurrent-dup"}) == nil {
				won <- struct{}{}
			}
		})
	}
	t.Cleanup(func() {
		backendsMu.Lock()
		delete(backends, "test-concurrent-dup")
		backendsMu.Unlock()
	})
	wg.Wait()
	dup.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: %v", i, err)
		}
	}
	if len(won) != 1 {
		t.Fatalf("%d concurrent Registers of one name succeeded, want exactly 1", len(won))
	}
}

func TestBackendErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		sentinel error
		text     string
	}{
		{"BackendNotRegisteredError", &BackendNotRegisteredError{Name: "tdx"}, ErrBackendNotRegistered,
			`enclave: no backend is registered under this name: "tdx"`},
		{"BackendExistsError", &BackendExistsError{Name: "locked-memory"}, ErrBackendExists,
			`enclave: a backend is already registered under this name: "locked-memory"`},
		{"CapabilityError", &CapabilityError{Backend: "se050", Capability: CapabilityBytes}, ErrCapabilityUnsupported,
			`enclave: the backend does not provide a capability this operation needs: backend "se050" does not provide "bytes"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.text {
				t.Errorf("Error() = %q, want %q", got, tc.text)
			}
			if !errors.Is(tc.err, tc.sentinel) {
				t.Errorf("does not match its sentinel %v", tc.sentinel)
			}
			for _, other := range []error{
				ErrBackendNotRegistered, ErrBackendExists, ErrInvalidBackend, ErrCapabilityUnsupported,
				ErrInvalidImport, ErrInvalidNonce, ErrAEADAuthentication,
			} {
				if other != tc.sentinel && errors.Is(tc.err, other) {
					t.Errorf("matches the unrelated %v", other)
				}
			}
		})
	}
}

func TestCapability_NamesAreDistinct(t *testing.T) {
	seen := map[Capability]bool{}
	for _, c := range []Capability{
		CapabilityBytes, CapabilityFreeze, CapabilitySign, CapabilityDecrypt, CapabilityAEAD,
		CapabilityDerive, CapabilityAttest, CapabilityImport, CapabilitySweep, CapabilityConfine,
		CapabilityProbe,
	} {
		if c == "" || seen[c] {
			t.Errorf("capability %q is empty or named twice", c)
		}
		seen[c] = true
	}
}

func TestPurposeAndAlgorithm_NamesAreValid(t *testing.T) {
	seen := map[Purpose]bool{}
	for _, p := range []Purpose{PurposeMaterial, PurposeWrappingKey, PurposeDataKey} {
		if !validName(string(p)) || seen[p] {
			t.Errorf("purpose %q is invalid or named twice", p)
		}
		seen[p] = true
	}
	if !validName(string(AlgorithmAES256GCM)) {
		t.Errorf("algorithm %q is not a valid name", AlgorithmAES256GCM)
	}
}

// asProbe is a value with its own As method. The method reads its receiver,
// so a call on a nil *asProbe would panic, and it counts its calls in
// asProbeCalls.
type asProbe struct {
	match bool
}

var asProbeCalls int

func (p *asProbe) As(target any) bool {
	asProbeCalls++
	if !p.match {
		return false
	}
	out, ok := target.(*string)
	if !ok {
		return false
	}
	*out = "matched"
	return true
}

// TestAs_RefusesNilValuesAndNonPointerTargets pins the refusals As documents:
// a nil or typed-nil value, a nil target, a non-pointer target and a nil
// pointer target each return false without panicking and leave the target
// unchanged, and a typed-nil value is refused before its own As method runs.
// The value's As method is reached only for a live value.
func TestAs_RefusesNilValuesAndNonPointerTargets(t *testing.T) {
	const unset = "unset"
	var typedNil *asProbe
	var nilErrPtr *error
	tests := []struct {
		name      string
		v         any
		target    func(out *string) any
		want      bool
		wantOut   string
		wantCalls int
	}{
		{name: "untyped nil value", v: nil, target: func(out *string) any { return out }, wantOut: unset},
		{name: "typed-nil value", v: typedNil, target: func(out *string) any { return out }, wantOut: unset},
		{name: "nil target", v: &asProbe{match: true}, target: func(*string) any { return nil }, wantOut: unset},
		{name: "non-pointer target", v: &asProbe{match: true}, target: func(out *string) any { return *out }, wantOut: unset},
		{name: "nil pointer target", v: &asProbe{match: true}, target: func(*string) any { return nilErrPtr }, wantOut: unset},
		{name: "method matches", v: &asProbe{match: true}, target: func(out *string) any { return out }, want: true, wantOut: "matched", wantCalls: 1},
		{name: "method declines", v: &asProbe{match: false}, target: func(out *string) any { return out }, wantOut: unset, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asProbeCalls = 0
			out := unset
			target := tt.target(&out)
			var got bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("As panicked: %v", r)
					}
				}()
				got = As(tt.v, target)
			}()
			if got != tt.want {
				t.Errorf("As = %v, want %v", got, tt.want)
			}
			if out != tt.wantOut {
				t.Errorf("target = %q, want %q", out, tt.wantOut)
			}
			if asProbeCalls != tt.wantCalls {
				t.Errorf("value's As method ran %d times, want %d", asProbeCalls, tt.wantCalls)
			}
			if nilErrPtr != nil {
				t.Errorf("nil pointer target was replaced")
			}
		})
	}
}
