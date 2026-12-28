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

// TestBenchHarness_Fake runs every benchmark body against the fake TEE
// with the fake vault TA and a vault group configured, with and without
// registered memory: the Random bodies and the vault bodies of both
// benchmarks. It also runs both benchmarks whole, with every body and with
// the Random bodies alone on a backend connected without a vault group, as
// the optee-tagged build runs them on the fixture. It checks the harness,
// not the timings: no benchmark or sub-benchmark fails (b.Failed, read
// inside the benchmark function), every body completes iterations and
// reports both metrics, the Vault bodies, run on their own, send the fake
// vault TA one STORE for each import, one FETCH for each read and one WIPE
// for each destroy, counted over every run testing.Benchmark makes, and the
// fake's cleanup fails the test on any device fd, session or shared-memory
// object left behind.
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
		// The benchmarks as the optee-tagged build runs them, the Random
		// bodies on a backend connected without a vault group, and as a
		// build with a vault group runs them, every body. Each runs its
		// bodies as sub-benchmarks, and a failed body fails it.
		for _, parent := range []struct {
			name   string
			fn     func(*testing.B, []benchBody, func() (*Backend, error))
			bodies []benchBody
			cfg    config
		}{
			{"OpenUseClose/random-only", benchOpenUseClose, openUseCloseRandomBodies, newConfig(nil)},
			{"Access/random-only", benchAccess, accessRandomBodies, newConfig(nil)},
			{"OpenUseClose/all", benchOpenUseClose, openUseCloseBodies, cfg},
			{"Access/all", benchAccess, accessBodies, cfg},
		} {
			t.Run(parent.name+"/"+path, func(t *testing.T) {
				f := newFakeTEE(t, regMem)
				failed := false
				r := testing.Benchmark(func(b *testing.B) {
					defer func() { failed = failed || b.Failed() }()
					parent.fn(b, parent.bodies, connectOn(f, parent.cfg))
				})
				if failed || r.N < 1 {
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
				// testing.Benchmark may call the body more than once and
				// reports the last run only, while the fake records the
				// commands of every run: count the runs and, from b.N,
				// which b.Loop sets to the iterations of a run it
				// completes, the iterations over all runs.
				failed := false
				runs, iters := 0, 0
				r := testing.Benchmark(func(b *testing.B) {
					defer func() {
						failed = failed || b.Failed()
						runs++
						iters += b.N
					}()
					bench.fn(b, connectOn(f, cfg))
				})
				if failed || r.N < 1 {
					t.Fatalf("the benchmark failed or ran no iterations: %+v", r)
				}
				// Each Vault body stores, fetches and wipes its item as it
				// says it does: OpenUseClose one of each per iteration,
				// Access one store and one wipe per run and one fetch per
				// iteration.
				want := map[string]map[uint32]int{
					"OpenUseClose/Vault": {vaultCmdStore: iters, vaultCmdFetch: iters, vaultCmdWipe: iters},
					"Access/Vault":       {vaultCmdStore: runs, vaultCmdFetch: iters, vaultCmdWipe: runs},
				}[bench.name]
				for _, cmd := range []struct {
					name string
					cmd  uint32
				}{{"STORE", vaultCmdStore}, {"FETCH", vaultCmdFetch}, {"WIPE", vaultCmdWipe}} {
					if w, ok := want[cmd.cmd]; ok {
						if n := len(f.calls(cmd.cmd)); n != w {
							t.Errorf("%s ran %d times over %d runs of %d iterations; want %d", cmd.name, n, runs, iters, w)
						}
					}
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
