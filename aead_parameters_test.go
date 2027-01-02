package enclave

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// fixedRoot is a RootUnsealer that delivers the same root on every unseal,
// as a provider restored after a restart does.
type fixedRoot []byte

func (r fixedRoot) UnsealRoot(_ context.Context, dst []byte) error {
	copy(dst, r)
	return nil
}

// deterministicRand replaces the random source with a counter. Reset before
// each sealer is built, it gives every sealer the same wrapping salt and
// first KEK, so a rebuilt sealer holds the keys of the one it replaces.
func deterministicRand(t *testing.T) (reset func()) {
	t.Helper()
	var n byte
	swapSeam(t, &randRead, func(b []byte) (int, error) {
		for i := range b {
			n++
			b[i] = n
		}
		return len(b), nil
	})
	return func() { n = 0 }
}

// atHeader is v with its version 3 header replaced by p.
func atHeader(v *sealedValue, p SealingParameters) *sealedValue {
	return &sealedValue{sealedState: &sealedState{
		sealer: v.sealer, sealed: bytes.Clone(v.sealed), blob: bytes.Clone(v.blob),
		size: v.size, version: sealedVersionV3, params: p,
	}}
}

// onSealer is v's envelope held by s, as a value handed to a rebuilt sealer.
func onSealer(v *sealedValue, s *envelopeSealer) *sealedValue {
	return &sealedValue{sealedState: &sealedState{
		sealer: s, sealed: bytes.Clone(v.sealed), blob: bytes.Clone(v.blob),
		size: v.size, version: v.version, params: v.params,
	}}
}

func newTestSealer(t *testing.T, opts ...SealerOption) *envelopeSealer {
	t.Helper()
	sealer, err := NewSealer(opts...)
	if err != nil {
		t.Fatalf("NewSealer: %v", err)
	}
	t.Cleanup(func() { _ = sealer.Destroy() })
	s, err := envelopeOf(sealer)
	if err != nil {
		t.Fatalf("envelopeOf: %v", err)
	}
	return s
}

func opensTo(t *testing.T, v Sealed, want []byte) {
	t.Helper()
	e, err := v.Open(t.Context())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer e.Destroy()
	if !holds(e, want) {
		t.Errorf("Open did not return the sealed material")
	}
}

func refusesOpen(t *testing.T, v Sealed, want error) {
	t.Helper()
	e, err := v.Open(t.Context())
	if !errors.Is(err, want) {
		t.Errorf("Open = %v, want %v", err, want)
	}
	if e != nil {
		t.Errorf("a refused Open returned an enclave")
		e.Destroy()
	}
}

// A value sealed with a chosen AEAD and KEK derivation opens under a sealer
// rebuilt from the same root and random source, and reports the parameters
// that opened it. AES-256-GCM, the AEAD this build provides, is covered with
// every HKDF derivation.
func TestAEADParameters_OpensAfterARebuiltSealer(t *testing.T) {
	root := fixedRoot(bytes.Repeat([]byte{0x5a}, RootKeyBytes))
	for _, kdf := range []KEKDerivation{KEKDerivationHKDFSHA256, KEKDerivationHKDFSHA384, KEKDerivationHKDFSHA512} {
		want := SealingParameters{AEAD: AEADAES256GCM, KEKDerivation: kdf}
		t.Run(want.AEAD.String()+"+"+kdf.String(), func(t *testing.T) {
			reset := deterministicRand(t)
			// A rotation limit of 1 retires the first KEK at the rebuilt
			// sealer's second seal, so opening the value unwraps that KEK
			// under the wrapping key, which the KEK derivation produced.
			opts := []SealerOption{WithRootUnsealer(root), WithAEAD(want.AEAD), WithKEKDerivation(kdf), WithKEKRotationLimit(1)}

			first := newTestSealer(t, opts...)
			sealed, err := first.Seal(t.Context(), append([]byte(nil), sealedMaterial...))
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			t.Cleanup(func() { _ = sealed.Destroy() })
			if got := sealed.Parameters(); got != want {
				t.Errorf("Parameters = %+v, want %+v", got, want)
			}
			sv := sealed.(*sealedValue)
			if sv.version != sealedVersionV3 {
				t.Fatalf("version = %d, want %d", sv.version, sealedVersionV3)
			}
			_ = first.Destroy()

			reset()
			again := newTestSealer(t, opts...)
			for range 2 {
				v, err := again.Seal(t.Context(), append([]byte(nil), sealedMaterial...))
				if err != nil {
					t.Fatalf("Seal on the rebuilt sealer: %v", err)
				}
				// Kept alive: a retired generation's KEK blob is dropped
				// once no value sealed under it remains.
				t.Cleanup(func() { _ = v.Destroy() })
			}
			if again.kekGen != 2 {
				t.Fatalf("rebuilt sealer at KEK generation %d, want 2", again.kekGen)
			}
			rebuilt := onSealer(sv, again)
			opensTo(t, rebuilt, sealedMaterial)
			if got := rebuilt.Parameters(); got != want {
				t.Errorf("Parameters after the rebuild = %+v, want %+v", got, want)
			}

			// A sealer deriving its wrapping key another way cannot open it.
			other := KEKDerivationHKDFSHA256
			if kdf == other {
				other = KEKDerivationHKDFSHA512
			}
			reset()
			refusesOpen(t, onSealer(sv, newTestSealer(t, WithRootUnsealer(root), WithKEKDerivation(other))), ErrSealedAuthentication)
		})
	}
}

func TestAEADParameters_Defaults(t *testing.T) {
	for name, c := range map[string]struct {
		opts []SealerOption
		want SealingParameters
	}{
		"ModeRootKey":      {nil, SealingParameters{AEADAES256GCM, KEKDerivationHKDFSHA256}},
		"ModePerOperation": {[]SealerOption{WithKeyProtector(NewSoftwareProvider())}, SealingParameters{AEADAES256GCM, KEKDerivationNone}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestSealer(t, c.opts...)
			sealed, err := s.Seal(t.Context(), append([]byte(nil), sealedMaterial...))
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			t.Cleanup(func() { _ = sealed.Destroy() })
			if got := sealed.Parameters(); got != c.want {
				t.Errorf("Parameters = %+v, want %+v", got, c.want)
			}
			// An envelope without the header opens as it always has, and
			// reports the default it opened with.
			for _, version := range []uint8{sealedVersionV1, sealedVersionV2} {
				v := sealAtVersion(t, s, version)
				opensTo(t, v, sealedMaterial)
				if got := v.Parameters(); got != c.want {
					t.Errorf("version %d Parameters = %+v, want %+v", version, got, c.want)
				}
			}
			// The value reports its parameters after Destroy too.
			_ = sealed.Destroy()
			if got := sealed.Parameters(); got != c.want {
				t.Errorf("Parameters after Destroy = %+v, want %+v", got, c.want)
			}
		})
	}
	var nilValue *sealedValue
	if got := nilValue.Parameters(); got != (SealingParameters{}) {
		t.Errorf("nil Parameters = %+v, want the zero value", got)
	}
	if got := (&sealedValue{}).Parameters(); got != (SealingParameters{}) {
		t.Errorf("empty Parameters = %+v, want the zero value", got)
	}
}

func TestAEADParameters_HeaderRefusals(t *testing.T) {
	s := newTestSealer(t)
	sealed, err := s.Seal(t.Context(), append([]byte(nil), sealedMaterial...))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	t.Cleanup(func() { _ = sealed.Destroy() })
	v := sealed.(*sealedValue)

	for _, c := range []struct {
		name string
		p    SealingParameters
		want error
	}{
		{"unknown AEAD", SealingParameters{SealingAEAD(9), KEKDerivationHKDFSHA256}, ErrUnsupportedAlgorithm},
		{"zero AEAD", SealingParameters{0, KEKDerivationHKDFSHA256}, ErrUnsupportedAlgorithm},
		{"unknown KEK derivation", SealingParameters{AEADAES256GCM, KEKDerivation(9)}, ErrUnsupportedAlgorithm},
		{"ChaCha20-Poly1305", SealingParameters{AEADChaCha20Poly1305, KEKDerivationHKDFSHA256}, ErrAlgorithmUnavailable},
		// An allowed KEK derivation other than the sealer's own is refused
		// as unauthenticated.
		{"tampered KEK derivation", SealingParameters{AEADAES256GCM, KEKDerivationHKDFSHA384}, ErrSealedAuthentication},
		{"KEK derivation none", SealingParameters{AEADAES256GCM, KEKDerivationNone}, ErrSealedAuthentication},
	} {
		t.Run(c.name, func(t *testing.T) {
			tampered := atHeader(v, c.p)
			e, err := tampered.Open(t.Context())
			if !errors.Is(err, c.want) {
				t.Fatalf("Open = %v, want %v", err, c.want)
			}
			if e != nil {
				t.Errorf("a refused Open returned an enclave")
				e.Destroy()
			}
			if c.want != ErrSealedAuthentication {
				var ae *AlgorithmError
				if !errors.As(err, &ae) {
					t.Errorf("Open = %T, want an *AlgorithmError", err)
				}
			}
		})
	}
	// The refusals left the value intact.
	opensTo(t, v, sealedMaterial)
}

func TestAEADParameters_OptionRefusals(t *testing.T) {
	for _, c := range []struct {
		name string
		opts []SealerOption
		want error
	}{
		{"ChaCha20-Poly1305", []SealerOption{WithAEAD(AEADChaCha20Poly1305)}, ErrAlgorithmUnavailable},
		{"zero AEAD", []SealerOption{WithAEAD(0)}, ErrUnsupportedAlgorithm},
		{"unknown AEAD", []SealerOption{WithAEAD(SealingAEAD(200))}, ErrUnsupportedAlgorithm},
		{"KEK derivation none", []SealerOption{WithKEKDerivation(KEKDerivationNone)}, ErrUnsupportedAlgorithm},
		{"unknown KEK derivation", []SealerOption{WithKEKDerivation(KEKDerivation(4))}, ErrUnsupportedAlgorithm},
		{"KEK derivation in ModePerOperation", []SealerOption{WithKeyProtector(NewSoftwareProvider()), WithKEKDerivation(KEKDerivationHKDFSHA384)}, ErrInvalidSealerOption},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := NewSealer(c.opts...)
			if !errors.Is(err, c.want) {
				t.Errorf("NewSealer = %v, want %v", err, c.want)
			}
			if s != nil {
				t.Errorf("a refused NewSealer returned a Sealer")
				_ = s.Destroy()
			}
		})
	}
	_, err := NewSealer(WithAEAD(AEADChaCha20Poly1305))
	if err == nil || !strings.Contains(err.Error(), "ChaCha20-Poly1305") {
		t.Errorf("the ChaCha20-Poly1305 refusal %q does not name it", err)
	}
}

func TestAEADParameters_Names(t *testing.T) {
	for v, want := range map[SealingAEAD]string{
		AEADAES256GCM: "AES-256-GCM", AEADChaCha20Poly1305: "ChaCha20-Poly1305", 0: "SealingAEAD(0)", 9: "SealingAEAD(9)",
	} {
		if got := v.String(); got != want {
			t.Errorf("SealingAEAD(%d).String() = %q, want %q", uint8(v), got, want)
		}
	}
	for v, want := range map[KEKDerivation]string{
		KEKDerivationNone: "none", KEKDerivationHKDFSHA256: "HKDF-SHA-256", KEKDerivationHKDFSHA384: "HKDF-SHA-384",
		KEKDerivationHKDFSHA512: "HKDF-SHA-512", 9: "KEKDerivation(9)",
	} {
		if got := v.String(); got != want {
			t.Errorf("KEKDerivation(%d).String() = %q, want %q", uint8(v), got, want)
		}
	}
}

func TestEnvelopeAAD_HeaderLeadsTheBlob(t *testing.T) {
	blob := []byte{0xaa, 0xbb}
	p := SealingParameters{AEADAES256GCM, KEKDerivationHKDFSHA384}
	got, err := envelopeAAD(sealedVersionV3, p, blob)
	if err != nil || !bytes.Equal(got, []byte{3, 1, 2, 0xaa, 0xbb}) {
		t.Fatalf("envelopeAAD(3) = %x, %v; want 030102aabb", got, err)
	}
	got[3] = 0
	if blob[0] != 0xaa {
		t.Errorf("envelopeAAD aliases the blob")
	}
	// Each identifier is in the AAD, so changing it changes what the AEAD
	// authenticates.
	other, _ := envelopeAAD(sealedVersionV3, SealingParameters{AEADAES256GCM, KEKDerivationHKDFSHA512}, blob)
	chacha, _ := envelopeAAD(sealedVersionV3, SealingParameters{AEADChaCha20Poly1305, KEKDerivationHKDFSHA384}, blob)
	base, _ := envelopeAAD(sealedVersionV3, p, blob)
	if bytes.Equal(base, other) || bytes.Equal(base, chacha) {
		t.Errorf("the AAD does not bind both identifiers")
	}
	// The headerless versions ignore the parameters.
	if got, err := envelopeAAD(sealedVersionV2, p, blob); err != nil || !bytes.Equal(got, []byte{2, 0xaa, 0xbb}) {
		t.Errorf("envelopeAAD(2) = %x, %v; want 02aabb", got, err)
	}
	if _, err := envelopeAAD(4, p, blob); !errors.Is(err, ErrUnknownSealedVersion) {
		t.Errorf("envelopeAAD(4) = %v, want ErrUnknownSealedVersion", err)
	}
}

func TestDeriveWrappingKeyWith_RefusesNone(t *testing.T) {
	root := make([]byte, RootKeyBytes)
	if err := deriveWrappingKeyWith(KEKDerivationNone, root, make([]byte, wrappingSaltBytes)); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Errorf("deriveWrappingKeyWith(none) = %v, want ErrUnsupportedAlgorithm", err)
	}
}
