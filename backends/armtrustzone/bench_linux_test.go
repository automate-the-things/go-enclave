package armtrustzone

import (
	"testing"
)

// connectOn opens a backend on the fake TEE the way Connect does on the
// kernel driver: a session on the pinned TA, then GET_INFO, then, with the
// vault group cfg configures, the vault session under its GROUP login.
func connectOn(f *fakeTEE, cfg config) func() (*Backend, error) {
	return func() (*Backend, error) { return connectWith(fakeOpener(f), fakeEndpoint, cfg) }
}

// TestBenchHarness_Fake runs every benchmark body once against the fake TEE
// with the fake vault TA and a vault group configured, with and without
// registered memory: the Random bodies and the vault bodies of both
// benchmarks. It checks the harness, not the timings: every run completes
// iterations, reports both metrics, and the fake's cleanup fails the test on
// any device fd, session or shared-memory object left behind.
func TestBenchHarness_Fake(t *testing.T) {
	type body struct {
		name string
		fn   func(*testing.B, func() (*Backend, error))
	}
	var bodies []body
	for _, group := range []struct {
		name string
		subs []benchBody
	}{
		{"OpenUseClose", openUseCloseBodies},
		{"Access", accessBodies},
	} {
		for _, sub := range group.subs {
			bodies = append(bodies, body{group.name + "/" + sub.name, sub.fn})
		}
	}
	for _, want := range []string{"OpenUseClose/Random", "OpenUseClose/Vault", "Access/Random", "Access/Vault"} {
		found := false
		for _, bd := range bodies {
			found = found || bd.name == want
		}
		if !found {
			t.Errorf("no benchmark body %s", want)
		}
	}
	cfg := vaultConfig(t, "", WithVaultGroup(egid()))
	for _, regMem := range []bool{false, true} {
		path := "shm"
		if regMem {
			path = "regmem"
		}
		// The benchmarks the optee-tagged build runs: each runs its bodies as
		// sub-benchmarks, and a failed body fails it.
		for _, parent := range []body{{"OpenUseClose", benchOpenUseClose}, {"Access", benchAccess}} {
			t.Run(parent.name+"/all/"+path, func(t *testing.T) {
				f := newFakeTEE(t, regMem)
				if r := testing.Benchmark(func(b *testing.B) { parent.fn(b, connectOn(f, cfg)) }); r.N < 1 {
					t.Fatalf("a sub-benchmark failed: %+v", r)
				}
				if n := f.live(); n != 0 {
					t.Errorf("%d shared-memory objects outlive the benchmark", n)
				}
			})
		}
		for _, bench := range bodies {
			t.Run(bench.name+"/"+path, func(t *testing.T) {
				f := newFakeTEE(t, regMem)
				r := testing.Benchmark(func(b *testing.B) { bench.fn(b, connectOn(f, cfg)) })
				if r.N < 1 {
					t.Fatalf("the benchmark failed or ran no iterations: %+v", r)
				}
				for _, unit := range []string{"ops/s", "ns/access"} {
					if v := r.Extra[unit]; v <= 0 {
						t.Errorf("metric %s = %v, want > 0", unit, v)
					}
				}
				if n := f.live(); n != 0 {
					t.Errorf("%d shared-memory objects outlive the benchmark", n)
				}
			})
		}
	}
}
