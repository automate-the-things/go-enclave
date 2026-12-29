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
	"fmt"
	"strings"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// sealOpenReport seals want through s, opens it and returns the parameters
// the value reports; it fails the test unless the plaintext round-trips.
func sealOpenReport(t *testing.T, s enclave.Sealer, want []byte) enclave.SealingParameters {
	t.Helper()
	ctx := context.Background()
	v, err := s.Seal(ctx, bytes.Clone(want))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	t.Cleanup(func() { _ = v.Destroy() })
	e, err := v.Open(ctx)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer e.Destroy()
	if ok, err := e.EqualTo(want); err != nil || !ok {
		t.Fatalf("opened value EqualTo = (%t, %v), want (true, nil)", ok, err)
	}
	return v.Parameters()
}

func TestSealing_ParametersRoundTripEveryAllowedPair(t *testing.T) {
	for _, kdf := range []enclave.KEKDerivation{
		enclave.KEKDerivationHKDFSHA256,
		enclave.KEKDerivationHKDFSHA384,
		enclave.KEKDerivationHKDFSHA512,
	} {
		t.Run(kdf.String(), func(t *testing.T) {
			s, err := enclave.NewSealer(
				enclave.WithAEAD(enclave.AEADAES256GCM),
				enclave.WithKEKDerivation(kdf),
				enclave.WithKEKRotationLimit(1),
			)
			if err != nil {
				t.Fatalf("NewSealer(AES-256-GCM, %s): %v", kdf, err)
			}
			t.Cleanup(func() { _ = s.Destroy() })
			if s.Mode() != enclave.ModeRootKey {
				t.Fatalf("Mode = %v, want ModeRootKey", s.Mode())
			}
			want := enclave.SealingParameters{AEAD: enclave.AEADAES256GCM, KEKDerivation: kdf}
			// With a rotation limit of 1 every seal starts a new KEK generation,
			// so opening the earlier values unwraps retired KEKs through the
			// chosen derivation.
			ctx := context.Background()
			var values []enclave.Sealed
			for i := range 3 {
				plain := []byte(fmt.Sprintf("value %d sealed under %s", i, kdf))
				v, err := s.Seal(ctx, bytes.Clone(plain))
				if err != nil {
					t.Fatalf("Seal %d: %v", i, err)
				}
				t.Cleanup(func() { _ = v.Destroy() })
				values = append(values, v)
			}
			for i, v := range values {
				if got := v.Parameters(); got != want {
					t.Errorf("value %d Parameters = %+v, want %+v", i, got, want)
				}
				e, err := v.Open(ctx)
				if err != nil {
					t.Fatalf("Open %d: %v", i, err)
				}
				plain := []byte(fmt.Sprintf("value %d sealed under %s", i, kdf))
				ok, err := e.EqualTo(plain)
				e.Destroy()
				if err != nil || !ok {
					t.Errorf("value %d EqualTo = (%t, %v), want (true, nil)", i, ok, err)
				}
			}
			got := values[0].Parameters()
			if a, d := got.AEAD.String(), got.KEKDerivation.String(); a != "AES-256-GCM" || d != kdf.String() || !strings.HasPrefix(d, "HKDF-SHA-") {
				t.Errorf("Parameters names = (%q, %q), want (AES-256-GCM, %s)", a, d, kdf)
			}

			// A backend that holds the keys sees every KEK generation minted
			// under the same options: the wrapping key, then one KEK a seal.
			dev := newDeviceBackend()
			held, err := enclave.NewSealer(
				enclave.WithAEAD(enclave.AEADAES256GCM),
				enclave.WithKEKDerivation(kdf),
				enclave.WithKEKRotationLimit(1),
				enclave.WithBackend(dev),
			)
			if err != nil {
				t.Fatalf("NewSealer(AES-256-GCM, %s, WithBackend): %v", kdf, err)
			}
			t.Cleanup(func() { _ = held.Destroy() })
			for i := range 3 {
				if got := sealOpenReport(t, held, []byte("counted by the backend")); got != want {
					t.Errorf("Parameters with a backend = %+v, want %+v", got, want)
				}
				if n := len(dev.imports()); n != i+2 {
					t.Errorf("the backend holds %d imported keys after seal %d, want %d: one KEK generation a seal", n, i, i+2)
				}
			}
		})
	}
}

func TestSealing_ParametersDefaults(t *testing.T) {
	root, err := enclave.NewSealer()
	if err != nil {
		t.Fatalf("NewSealer: %v", err)
	}
	t.Cleanup(func() { _ = root.Destroy() })
	got := sealOpenReport(t, root, []byte("default root-key value"))
	if want := (enclave.SealingParameters{AEAD: enclave.AEADAES256GCM, KEKDerivation: enclave.KEKDerivationHKDFSHA256}); got != want {
		t.Errorf("default ModeRootKey Parameters = %+v, want %+v", got, want)
	}

	soft := enclave.NewSoftwareProvider()
	t.Cleanup(func() { _ = soft.Destroy() })
	perOp, err := enclave.NewSealer(enclave.WithKeyProtector(soft), enclave.WithAEAD(enclave.AEADAES256GCM))
	if err != nil {
		t.Fatalf("NewSealer(WithKeyProtector, WithAEAD): %v", err)
	}
	t.Cleanup(func() { _ = perOp.Destroy() })
	got = sealOpenReport(t, perOp, []byte("per-operation value"))
	if want := (enclave.SealingParameters{AEAD: enclave.AEADAES256GCM, KEKDerivation: enclave.KEKDerivationNone}); got != want {
		t.Errorf("ModePerOperation Parameters = %+v, want %+v", got, want)
	}
	if got.KEKDerivation.String() != "none" {
		t.Errorf("KEKDerivationNone.String() = %q, want none", got.KEKDerivation.String())
	}

	// A value reports its parameters for as long as it exists, and a destroyed
	// one still names what sealed it.
	v, err := root.Seal(context.Background(), []byte("short-lived"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	v.Destroy()
	if p, want := v.Parameters(), (enclave.SealingParameters{AEAD: enclave.AEADAES256GCM, KEKDerivation: enclave.KEKDerivationHKDFSHA256}); p != want {
		t.Errorf("Parameters after Destroy = %+v, want %+v", p, want)
	}
}

func TestSealing_ParametersRefuseAlgorithmsOutsideTheBuild(t *testing.T) {
	cases := []struct {
		name     string
		opts     []enclave.SealerOption
		sentinel error
		other    error
		algo     string
	}{
		{
			name:     "ChaCha20-Poly1305 is not in this build",
			opts:     []enclave.SealerOption{enclave.WithAEAD(enclave.AEADChaCha20Poly1305)},
			sentinel: enclave.ErrAlgorithmUnavailable,
			other:    enclave.ErrUnsupportedAlgorithm,
			algo:     "ChaCha20-Poly1305",
		},
		{
			name:     "an unknown AEAD identifier",
			opts:     []enclave.SealerOption{enclave.WithAEAD(enclave.SealingAEAD(200))},
			sentinel: enclave.ErrUnsupportedAlgorithm,
			other:    enclave.ErrAlgorithmUnavailable,
			algo:     "SealingAEAD(200)",
		},
		{
			name:     "the zero AEAD identifier",
			opts:     []enclave.SealerOption{enclave.WithAEAD(enclave.SealingAEAD(0))},
			sentinel: enclave.ErrUnsupportedAlgorithm,
			other:    enclave.ErrAlgorithmUnavailable,
			algo:     "SealingAEAD(0)",
		},
		{
			name:     "an unknown KEK derivation identifier",
			opts:     []enclave.SealerOption{enclave.WithKEKDerivation(enclave.KEKDerivation(77))},
			sentinel: enclave.ErrUnsupportedAlgorithm,
			other:    enclave.ErrAlgorithmUnavailable,
			algo:     "KEKDerivation(77)",
		},
		{
			name:     "no KEK derivation for a root-key sealer",
			opts:     []enclave.SealerOption{enclave.WithKEKDerivation(enclave.KEKDerivationNone)},
			sentinel: enclave.ErrUnsupportedAlgorithm,
			other:    enclave.ErrAlgorithmUnavailable,
			algo:     "none",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := enclave.NewSealer(tc.opts...)
			if s != nil {
				_ = s.Destroy()
				t.Fatalf("NewSealer returned a sealer with error %v", err)
			}
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("NewSealer = %v, want %v", err, tc.sentinel)
			}
			if errors.Is(err, tc.other) {
				t.Errorf("NewSealer = %v also matches %v", err, tc.other)
			}
			var ae *enclave.AlgorithmError
			if !errors.As(err, &ae) {
				t.Fatalf("NewSealer = %T, want an *AlgorithmError", err)
			}
			if ae.Name != tc.algo {
				t.Errorf("AlgorithmError.Name = %q, want %q", ae.Name, tc.algo)
			}
			if ae.Unavailable != (tc.sentinel == enclave.ErrAlgorithmUnavailable) {
				t.Errorf("AlgorithmError.Unavailable = %t for %v", ae.Unavailable, tc.sentinel)
			}
			if msg := err.Error(); !strings.Contains(msg, tc.algo) {
				t.Errorf("error text %q does not name %q", msg, tc.algo)
			}
		})
	}
}

func TestSealing_ParametersKEKDerivationNeedsRootKeyMode(t *testing.T) {
	soft := enclave.NewSoftwareProvider()
	t.Cleanup(func() { _ = soft.Destroy() })
	s, err := enclave.NewSealer(enclave.WithKeyProtector(soft), enclave.WithKEKDerivation(enclave.KEKDerivationHKDFSHA512))
	if s != nil {
		_ = s.Destroy()
	}
	if !errors.Is(err, enclave.ErrInvalidSealerOption) {
		t.Fatalf("NewSealer(WithKeyProtector, WithKEKDerivation) = %v, want ErrInvalidSealerOption", err)
	}
}

func TestSealing_ParametersNameEveryIdentifier(t *testing.T) {
	for id, want := range map[enclave.SealingAEAD]string{
		enclave.AEADAES256GCM:        "AES-256-GCM",
		enclave.AEADChaCha20Poly1305: "ChaCha20-Poly1305",
		enclave.SealingAEAD(9):       "SealingAEAD(9)",
	} {
		if got := id.String(); got != want {
			t.Errorf("SealingAEAD(%d).String() = %q, want %q", uint8(id), got, want)
		}
	}
	for id, want := range map[enclave.KEKDerivation]string{
		enclave.KEKDerivationNone:       "none",
		enclave.KEKDerivationHKDFSHA256: "HKDF-SHA-256",
		enclave.KEKDerivationHKDFSHA384: "HKDF-SHA-384",
		enclave.KEKDerivationHKDFSHA512: "HKDF-SHA-512",
		enclave.KEKDerivation(9):        "KEKDerivation(9)",
	} {
		if got := id.String(); got != want {
			t.Errorf("KEKDerivation(%d).String() = %q, want %q", uint8(id), got, want)
		}
	}
}

// wrongKeyProtector hands back a data key that differs from the one it
// protected, as a device holding the wrong key would.
type wrongKeyProtector struct{ enclave.KeyProtector }

func (p wrongKeyProtector) Unprotect(ctx context.Context, blob []byte, key []byte) error {
	if err := p.KeyProtector.Unprotect(ctx, blob, key); err != nil {
		return err
	}
	key[0] ^= 0x01
	return nil
}

func TestSealing_ParametersOpenUnderTheWrongKeyFailsAuthentication(t *testing.T) {
	soft := enclave.NewSoftwareProvider()
	t.Cleanup(func() { _ = soft.Destroy() })
	s, err := enclave.NewSealer(enclave.WithKeyProtector(wrongKeyProtector{soft}), enclave.WithAEAD(enclave.AEADAES256GCM))
	if err != nil {
		t.Fatalf("NewSealer: %v", err)
	}
	t.Cleanup(func() { _ = s.Destroy() })
	ctx := context.Background()
	v, err := s.Seal(ctx, []byte("sealed under one key, opened under another"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	t.Cleanup(func() { _ = v.Destroy() })
	if e, err := v.Open(ctx); !errors.Is(err, enclave.ErrSealedAuthentication) {
		if e != nil {
			_ = e.Destroy()
		}
		t.Fatalf("Open under the wrong key = %v, want ErrSealedAuthentication", err)
	}
	if !v.IsAlive() {
		t.Error("a refused open destroyed the value")
	}
	if got, want := v.Parameters(), (enclave.SealingParameters{AEAD: enclave.AEADAES256GCM}); got != want {
		t.Errorf("Parameters = %+v, want %+v", got, want)
	}
}
