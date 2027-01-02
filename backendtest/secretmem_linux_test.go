//go:build linux && (386 || amd64 || arm64 || loong64 || riscv64 || s390x)

package backendtest

import (
	"context"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// The secretmem backend passes the suite. The unit suite needs a host where
// memfd_secret(2) works: enabled (on by default from Linux 6.5, not
// secretmem.enable=0), not filtered by a seccomp profile or an LSM, and with
// RLIMIT_MEMLOCK headroom. A host that refuses it fails the test, naming the
// refusal.
func TestBackendConformance_SecretMemory(t *testing.T) {
	newSecretMemory := func() (enclave.Backend, error) {
		a, err := enclave.NewAllocator(1 << 20)
		if err != nil {
			return nil, err
		}
		return enclave.NewSecretMemory(a)
	}
	b, err := newSecretMemory()
	if err != nil {
		t.Fatalf("NewSecretMemory = %v; the unit suite needs memfd_secret enabled and not filtered", err)
	}
	if err := b.(enclave.Prober).Probe(context.Background()); err != nil {
		t.Fatalf("the host refuses memfd_secret (%v); the unit suite needs memfd_secret enabled (not secretmem.enable=0), not filtered by seccomp or an LSM, and RLIMIT_MEMLOCK headroom", err)
	}
	cfg := Config{
		New:                 newSecretMemory,
		BackendCapabilities: []enclave.Capability{enclave.CapabilityImport, enclave.CapabilityProbe},
		Handles: []HandleCase{
			{
				Name:       "material",
				Import:     []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeMaterial)},
				ImportSize: materialBytes,
				Capabilities: []enclave.Capability{
					enclave.CapabilityBytes,
					enclave.CapabilityFreeze,
				},
			},
		},
		Logf: t.Logf,
		// The sweep reads the process through /proc/self/mem, which the
		// kernel refuses for secretmem pages: the property this backend adds.
		SkipResidueSweep: "memfd_secret pages are unreadable through /proc/self/mem",
	}
	if err := TestBackend(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}
