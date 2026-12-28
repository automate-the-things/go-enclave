package backendtest

import (
	"context"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// purposeImporter is a fake whose Import holds only the purposes holds
// accepts: it refuses any other purpose with a *CapabilityError naming
// CapabilityImport, before it looks at the context, as Importer.Import
// allows a backend that cannot hold a purpose to do.
type purposeImporter struct {
	f     *fakeBackend
	holds func(enclave.Purpose) bool
	// capShortKey refuses an AES-256-GCM key of the wrong length with a
	// *CapabilityError instead of ErrInvalidImport.
	capShortKey bool
}

func (p *purposeImporter) fake() *fakeBackend { return p.f }
func (p *purposeImporter) Name() string       { return p.f.Name() }
func (p *purposeImporter) Rank() int          { return p.f.Rank() }
func (p *purposeImporter) Probe(ctx context.Context) error {
	return p.f.Probe(ctx)
}

func (p *purposeImporter) Import(ctx context.Context, material []byte, opts ...enclave.ImportOption) (enclave.Handle, error) {
	spec, err := enclave.NewImportSpec(opts...)
	if err != nil {
		enclave.Wipe(material)
		return nil, err
	}
	refuse := !p.holds(spec.Purpose) ||
		(p.capShortKey && spec.Algorithm == enclave.AlgorithmAES256GCM && len(material) != materialBytes)
	if refuse {
		enclave.Wipe(material)
		return nil, &enclave.CapabilityError{Backend: p.Name(), Capability: enclave.CapabilityImport}
	}
	return p.f.Import(ctx, material, opts...)
}

// keyOnlyImporter holds every key purpose and refuses PurposeMaterial, as a
// secure element whose keys never become ByteAccess does.
type keyOnlyImporter struct{ purposeImporter }

// materialOnlyImporter holds PurposeMaterial and refuses every key purpose.
type materialOnlyImporter struct{ purposeImporter }

func newKeyOnly(flt faults, capShortKey bool) enclave.Backend {
	f := fakeOf(newFake(flt))
	k := &keyOnlyImporter{purposeImporter{
		f:           f,
		holds:       func(p enclave.Purpose) bool { return p != enclave.PurposeMaterial },
		capShortKey: capShortKey,
	}}
	f.self = k
	return k
}

func newMaterialOnly(flt faults) enclave.Backend {
	f := fakeOf(newFake(flt))
	m := &materialOnlyImporter{purposeImporter{
		f:     f,
		holds: func(p enclave.Purpose) bool { return p == enclave.PurposeMaterial },
	}}
	f.self = m
	return m
}

// partialConfig is the fake's config cut to the one import case name, with
// Import and Probe the only backend capabilities and New building the
// wrapper.
func partialConfig(caseName string, build func() enclave.Backend) Config {
	return edit(fakeConfig(faults{}), func(c *Config) {
		c.New = func() (enclave.Backend, error) { return build(), nil }
		c.BackendCapabilities = []enclave.Capability{enclave.CapabilityImport, enclave.CapabilityProbe}
		var hs []HandleCase
		for _, hc := range c.Handles {
			if hc.Name == caseName {
				hs = append(hs, hc)
			}
		}
		c.Handles = hs
	})
}

func TestBackendConformance_PartialImporterPasses(t *testing.T) {
	cases := []struct {
		name  string
		cfg   Config
		fails bool
	}{
		{
			name: "key-only",
			cfg:  partialConfig("key", func() enclave.Backend { return newKeyOnly(faults{}, false) }),
		},
		{
			name: "material-only",
			cfg:  partialConfig("material", func() enclave.Backend { return newMaterialOnly(faults{}) }),
		},
		{
			name:  "key-only accepts a short AES-256-GCM key",
			cfg:   partialConfig("key", func() enclave.Backend { return newKeyOnly(faults{acceptBadAESSize: true}, false) }),
			fails: true,
		},
		{
			name:  "key-only refuses a short AES-256-GCM key as a capability",
			cfg:   partialConfig("key", func() enclave.Backend { return newKeyOnly(faults{}, true) }),
			fails: true,
		},
		{
			name:  "key-only ignores a canceled context",
			cfg:   partialConfig("key", func() enclave.Backend { return newKeyOnly(faults{importIgnoresCanceled: true}, false) }),
			fails: true,
		},
		{
			name:  "material-only ignores a canceled context",
			cfg:   partialConfig("material", func() enclave.Backend { return newMaterialOnly(faults{importIgnoresCanceled: true}) }),
			fails: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runFake(context.Background(), tc.cfg)
			if !tc.fails {
				if err != nil {
					t.Fatalf("a backend that refuses a purpose it holds no case for failed: %v", err)
				}
				return
			}
			if !hasProperty(err, "Importer") {
				t.Fatalf("got %v, want an Importer PropertyError", err)
			}
		})
	}
}
