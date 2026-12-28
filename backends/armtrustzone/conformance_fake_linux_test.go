package armtrustzone

import (
	"context"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backendtest"
)

// TestBackendConformance_OnFakeTEE runs backendtest against the backend on
// the fake TEE with the vault group set: the backend claims Probe, Import and
// Sweep, and both the TA's random-filled handles and vault items pass. Its
// Sweep check with a read in flight uses the first handle case only, the
// random-filled one; TestBackend_SweepNeverWaits holds a vault item's read.
func TestBackendConformance_OnFakeTEE(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		cfg := backendtest.Config{
			New: func() (enclave.Backend, error) {
				b, err := connectWith(fakeOpener(f), fakeEndpoint, vaultConfig(t, "", WithVaultGroup(egid())))
				if err != nil {
					return nil, err
				}
				t.Cleanup(func() { _ = b.Close() })
				return b.Vault()
			},
			BackendCapabilities: []enclave.Capability{enclave.CapabilityProbe, enclave.CapabilityImport, enclave.CapabilitySweep},
			Handles: []backendtest.HandleCase{{
				Name: "rng",
				New: func(ctx context.Context, b enclave.Backend) (enclave.Handle, error) {
					return b.(*VaultBackend).Random(ctx, 32)
				},
				Capabilities: []enclave.Capability{enclave.CapabilityBytes},
			}, {
				Name:         "vault",
				Import:       []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)},
				ImportSize:   32,
				Capabilities: []enclave.Capability{enclave.CapabilityBytes},
			}},
			SkipResidueSweep: "the fake TA fills a Random handle with one repeated byte and keeps vault items in this process's memory; the fixture run measures residue",
			Logf:             t.Logf,
		}
		if err := backendtest.TestBackend(context.Background(), cfg); err != nil {
			t.Fatalf("the arm-trustzone backend fails conformance on the fake TEE: %v", err)
		}
	})
}

// TestBackendConformance_OnFakeTEEWithoutVault runs backendtest against the
// backend the way the OP-TEE conformance test makes it: no vault group, on a
// TEE with no vault TA, claiming Probe and Sweep only.
func TestBackendConformance_OnFakeTEEWithoutVault(t *testing.T) {
	eachMem(t, func(t *testing.T, f *fakeTEE) {
		f.noVault = true
		cfg := backendtest.Config{
			New: func() (enclave.Backend, error) {
				b, err := Connector{}.connect(fakeOpener(f), fakeEndpoint)
				if err == nil {
					t.Cleanup(func() { _ = b.(*Backend).Close() })
				}
				return b, err
			},
			BackendCapabilities: []enclave.Capability{enclave.CapabilityProbe, enclave.CapabilitySweep},
			Handles: []backendtest.HandleCase{{
				Name: "rng",
				New: func(ctx context.Context, b enclave.Backend) (enclave.Handle, error) {
					return b.(*Backend).Random(ctx, 32)
				},
				Capabilities: []enclave.Capability{enclave.CapabilityBytes},
			}},
			SkipResidueSweep: "the fake TA fills a Random handle with one repeated byte; the fixture run measures residue",
			Logf:             t.Logf,
		}
		if err := backendtest.TestBackend(context.Background(), cfg); err != nil {
			t.Fatalf("the arm-trustzone backend without a vault group fails conformance on the fake TEE: %v", err)
		}
	})
}
