// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeProber is a registrable backend with a fixed rank and probe verdict.
type fakeProber struct {
	name   string
	rank   int
	err    error
	ranks  atomic.Int32
	probes atomic.Int32
	sawKey atomic.Bool
}

func (p *fakeProber) Name() string { return p.name }

func (p *fakeProber) Rank() int {
	p.ranks.Add(1)
	return p.rank
}

func (p *fakeProber) Probe(ctx context.Context) error {
	p.probes.Add(1)
	if ctx != nil && ctx.Value(probeKey{}) != nil {
		p.sawKey.Store(true)
	}
	return p.err
}

// probeKey marks the context a test hands Detect.
type probeKey struct{}

// errNoDevice is the fakes' own probe failure.
var errNoDevice = errors.New("fake: device absent")

// resultFor returns Detect's result for name, failing the test without one.
func resultFor(t *testing.T, results []ProbeResult, name string) ProbeResult {
	t.Helper()
	for _, r := range results {
		if r.Backend == name {
			return r
		}
	}
	t.Fatalf("no result for %q in %v", name, results)
	return ProbeResult{}
}

func TestDetect_SelectsTheHigherRankedUsableBackend(t *testing.T) {
	low := &fakeProber{name: "test-detect-low", rank: 10}
	high := &fakeProber{name: "test-detect-high", rank: 20}
	registerForTest(t, low)
	registerForTest(t, high)
	got, results := Detect(context.Background())
	if got != high {
		t.Fatalf("Detect selected %q, want %q", got.Name(), high.name)
	}
	if r := resultFor(t, results, low.name); r.Rank != 10 || r.Err != nil {
		t.Fatalf("outranked result = %+v, want rank 10, usable", r)
	}
	// high is probed before low. top is probed after both, so the first usable
	// backend is not the highest-ranked one.
	top := &fakeProber{name: "test-detect-top", rank: 30}
	registerForTest(t, top)
	if got, _ := Detect(context.Background()); got != top {
		t.Fatalf("Detect selected %q, want %q", got.Name(), top.name)
	}
}

func TestDetect_PassesOverAnUnusableHigherRankedBackend(t *testing.T) {
	usable := &fakeProber{name: "test-detect-usable", rank: 10}
	absent := &fakeProber{name: "test-detect-absent", rank: 50, err: errNoDevice}
	registerForTest(t, usable)
	registerForTest(t, absent)
	got, results := Detect(context.Background())
	if got != usable {
		t.Fatalf("Detect selected %q, want %q", got.Name(), usable.name)
	}
	r := resultFor(t, results, absent.name)
	if r.Rank != 50 || !errors.Is(r.Err, ErrBackendUnavailable) || !errors.Is(r.Err, errNoDevice) {
		t.Fatalf("passed-over result = %+v, want rank 50 and a probe error carrying the cause", r)
	}
	var pe *ProbeError
	if !errors.As(r.Err, &pe) || pe.Backend != absent.name || pe.Cause != errNoDevice {
		t.Fatalf("errors.As(%v, *ProbeError) = %+v", r.Err, pe)
	}
}

func TestDetect_FallsBackToLockedMemoryWhenNoOtherIsUsable(t *testing.T) {
	registerForTest(t, &fakeProber{name: "test-detect-gone", rank: 50, err: errNoDevice})
	registerForTest(t, &fakeProber{name: "test-detect-weaker", rank: -1})
	if got, _ := Detect(context.Background()); got != DefaultBackend() {
		t.Fatalf("Detect selected %q, want the default", got.Name())
	}
}

func TestDetect_ATieGoesToLockedMemory(t *testing.T) {
	// "a-..." sorts before "locked-memory": name order alone would pick it.
	registerForTest(t, &fakeProber{name: "a-test-detect-tie", rank: 0})
	if got, _ := Detect(context.Background()); got != DefaultBackend() {
		t.Fatalf("Detect selected %q, want the default", got.Name())
	}
}

func TestDetect_ATieGoesToTheFirstName(t *testing.T) {
	second := &fakeProber{name: "test-detect-tie-b", rank: 7}
	first := &fakeProber{name: "test-detect-tie-a", rank: 7}
	registerForTest(t, second)
	registerForTest(t, first)
	for range 8 {
		if got, _ := Detect(context.Background()); got != first {
			t.Fatalf("Detect selected %q, want %q", got.Name(), first.name)
		}
	}
}

func TestDetect_ResultsAreInNameOrder(t *testing.T) {
	registerForTest(t, &fakeProber{name: "test-detect-order-b"})
	registerForTest(t, &fakeProber{name: "test-detect-order-a"})
	_, results := Detect(context.Background())
	if len(results) < 3 {
		t.Fatalf("Detect returned %d results, want every registered backend", len(results))
	}
	for i := 1; i < len(results); i++ {
		if strings.Compare(results[i-1].Backend, results[i].Backend) >= 0 {
			t.Fatalf("results out of name order: %q before %q", results[i-1].Backend, results[i].Backend)
		}
	}
}

func TestDetect_ProbesOnlyWhenCalledAndPassesCtx(t *testing.T) {
	p := &fakeProber{name: "test-detect-ctx", rank: 1}
	registerForTest(t, p)
	if n := p.probes.Load(); n != 0 {
		t.Fatalf("Register probed %d times, want 0", n)
	}
	if n := p.ranks.Load(); n != 0 {
		t.Fatalf("Register called Rank %d times, want 0", n)
	}
	Detect(context.WithValue(context.Background(), probeKey{}, true))
	if n := p.probes.Load(); n != 1 || !p.sawKey.Load() {
		t.Fatalf("Detect probed %d times (ctx passed: %v), want once with the caller's ctx", n, p.sawKey.Load())
	}
	// A nil ctx is in the Prober contract.
	if got, _ := Detect(nil); got != p {
		t.Fatalf("Detect(nil) selected %q, want %q", got.Name(), p.name)
	}
}

// reentrantProber calls during from inside Rank and Probe.
type reentrantProber struct {
	*fakeProber
	during func()
}

func (p *reentrantProber) Rank() int {
	p.during()
	return p.fakeProber.Rank()
}

func (p *reentrantProber) Probe(ctx context.Context) error {
	p.during()
	return p.fakeProber.Probe(ctx)
}

// TestDetect_ProbesWithTheRegistryUnlocked registers a backend from inside
// Rank and Probe: that must not deadlock, and the backend waits for the next
// Detect.
func TestDetect_ProbesWithTheRegistryUnlocked(t *testing.T) {
	late := &fakeProber{name: "test-detect-late", rank: 1}
	t.Cleanup(func() {
		backendsMu.Lock()
		delete(backends, late.name)
		backendsMu.Unlock()
	})
	early := &reentrantProber{fakeProber: &fakeProber{name: "test-detect-early", rank: 1}, during: func() {
		if _, err := Lookup(LockedMemoryBackendName); err != nil {
			t.Errorf("Lookup from inside Detect = %v", err)
		}
		_ = BackendNames()
		if err := Register(late); err != nil && !errors.Is(err, ErrBackendExists) {
			t.Errorf("Register from inside Detect = %v", err)
		}
	}}
	registerForTest(t, early)

	namesLate := func(results []ProbeResult) bool {
		return slices.ContainsFunc(results, func(r ProbeResult) bool { return r.Backend == late.name })
	}
	var results []ProbeResult
	mustReturn("the first Detect", func() { _, results = Detect(t.Context()) })
	if n := late.probes.Load(); namesLate(results) || n != 0 {
		t.Fatalf("first Detect returned %v and probed the late backend %d times, want it left for the next call", results, n)
	}
	mustReturn("the second Detect", func() { _, results = Detect(t.Context()) })
	if n := late.probes.Load(); !namesLate(results) || n == 0 {
		t.Fatalf("second Detect returned %v and probed the late backend %d times, want it listed and probed", results, n)
	}
}

func TestDetect_IsSafeForConcurrentUse(t *testing.T) {
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		b := &fakeProber{name: "test-detect-concurrent-" + strconv.Itoa(i), rank: i - n}
		t.Cleanup(func() {
			backendsMu.Lock()
			delete(backends, b.name)
			backendsMu.Unlock()
		})
		wg.Go(func() {
			if err := Register(b); err != nil {
				t.Errorf("Register(%q) = %v", b.name, err)
			}
			_, results := Detect(context.Background())
			if !slices.Contains(results, ProbeResult{Backend: b.name, Rank: b.rank}) {
				t.Errorf("Detect after Register(%q) returned %v, want that backend listed", b.name, results)
			}
		})
		wg.Go(func() {
			got, results := Detect(context.Background())
			if got != DefaultBackend() {
				t.Errorf("Detect selected %q, want the default", got.Name())
			}
			if !slices.Contains(results, ProbeResult{Backend: LockedMemoryBackendName, Rank: lockedMemoryRank}) {
				t.Errorf("Detect returned %v, want the default listed", results)
			}
		})
	}
	wg.Wait()
}

func TestProbeError_Text(t *testing.T) {
	bare := &ProbeError{Backend: "tdx"}
	if got, want := bare.Error(), ErrBackendUnavailable.Error()+`: "tdx"`; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if bare.Unwrap() != nil {
		t.Fatal("Unwrap() of a ProbeError without a cause is not nil")
	}
	withCause := &ProbeError{Backend: "tdx", Cause: errNoDevice}
	if got, want := withCause.Error(), ErrBackendUnavailable.Error()+`: "tdx": `+errNoDevice.Error(); got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

func TestMemoryEnclave_RanksAndProbesAsTheDefault(t *testing.T) {
	a, err := NewAllocator(1 << 20)
	if err != nil {
		t.Fatalf("NewAllocator: %v", err)
	}
	for _, b := range []Backend{DefaultBackend(), a, (*budgetAllocator)(nil)} {
		p, ok := b.(Prober)
		if !ok {
			t.Fatalf("%T is no Prober", b)
		}
		if p.Rank() != 0 {
			t.Errorf("%T Rank() = %d, want 0", b, p.Rank())
		}
		if err := p.Probe(nil); err != nil { // A nil ctx is in the Prober contract.
			t.Errorf("%T Probe(nil) = %v", b, err)
		}
	}
}

// ctxProber is a Prober whose Probe reports the context's error.
type ctxProber struct {
	name string
	rank int
}

func (p *ctxProber) Name() string                    { return p.name }
func (p *ctxProber) Rank() int                       { return p.rank }
func (p *ctxProber) Probe(ctx context.Context) error { return ctx.Err() }

func TestDetect_ABackendWithoutProbeIsNeverSelected(t *testing.T) {
	registerForTest(t, &fakeBackend{name: "test-detect-noprobe"})
	got, results := Detect(context.Background())
	if got != DefaultBackend() {
		t.Fatalf("Detect selected %q, want the default", got.Name())
	}
	r := resultFor(t, results, "test-detect-noprobe")
	if r.Rank != 0 {
		t.Fatalf("Rank = %d, want 0 for a backend that is no Prober", r.Rank)
	}
	var capErr *CapabilityError
	if !errors.As(r.Err, &capErr) {
		t.Fatalf("Err = %v, want a *CapabilityError", r.Err)
	}
	if capErr.Capability != CapabilityProbe || capErr.Backend != "test-detect-noprobe" {
		t.Fatalf("CapabilityError = %+v, want CapabilityProbe for test-detect-noprobe", capErr)
	}
}

func TestDetect_AUsableBackendAtOrBelowTheDefaultRankIsNotSelected(t *testing.T) {
	for _, rank := range []int{-1, lockedMemoryRank} {
		t.Run(strconv.Itoa(rank), func(t *testing.T) {
			name := "test-detect-rank-" + strconv.Itoa(rank)
			registerForTest(t, &fakeProber{name: name, rank: rank})
			got, results := Detect(context.Background())
			if got != DefaultBackend() {
				t.Fatalf("Detect selected %q, want the default", got.Name())
			}
			if r := resultFor(t, results, name); r.Err != nil || r.Rank != rank {
				t.Fatalf("result = %+v, want usable at rank %d", r, rank)
			}
		})
	}
}

func TestDetect_ACanceledContextReachesTheProbe(t *testing.T) {
	registerForTest(t, &ctxProber{name: "test-detect-ctx", rank: 90})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, results := Detect(ctx)
	if got.Name() == "test-detect-ctx" {
		t.Fatal("Detect selected a backend whose probe was canceled")
	}
	r := resultFor(t, results, "test-detect-ctx")
	if !errors.Is(r.Err, context.Canceled) {
		t.Fatalf("Err = %v, want context.Canceled", r.Err)
	}
	var probeErr *ProbeError
	if !errors.As(r.Err, &probeErr) || probeErr.Backend != "test-detect-ctx" {
		t.Fatalf("Err = %v, want a *ProbeError for test-detect-ctx", r.Err)
	}
}

func TestDetect_AFailedHighRankedProbeIsListedWithItsRank(t *testing.T) {
	registerForTest(t, &fakeProber{name: "test-detect-failhigh", rank: 1000, err: errNoDevice})
	got, results := Detect(context.Background())
	if got.Name() == "test-detect-failhigh" {
		t.Fatal("Detect selected a backend whose probe failed")
	}
	r := resultFor(t, results, "test-detect-failhigh")
	if r.Rank != 1000 {
		t.Fatalf("Rank = %d, want 1000 as the Prober reported", r.Rank)
	}
	var probeErr *ProbeError
	if !errors.As(r.Err, &probeErr) || !errors.Is(r.Err, errNoDevice) {
		t.Fatalf("Err = %v, want a *ProbeError carrying errNoDevice", r.Err)
	}
}
