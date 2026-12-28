// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"math"
	"strconv"
)

// SealingAEAD identifies the AEAD that seals a value under its data key. It
// is recorded in each envelope's header. The zero value names no AEAD.
type SealingAEAD uint8

const (
	// AEADAES256GCM is AES-256-GCM (NIST SP 800-38D) with a random 96-bit
	// nonce, the default.
	AEADAES256GCM SealingAEAD = 1

	// AEADChaCha20Poly1305 is the reserved identifier of ChaCha20-Poly1305
	// (RFC 8439). It is not in the allowed set and this package does not
	// provide it: sealing and opening refuse it with
	// [ErrAlgorithmUnavailable].
	AEADChaCha20Poly1305 SealingAEAD = 2
)

// String returns the AEAD's name, or SealingAEAD(n) for an identifier that
// has none.
func (a SealingAEAD) String() string {
	switch a {
	case AEADAES256GCM:
		return "AES-256-GCM"
	case AEADChaCha20Poly1305:
		return "ChaCha20-Poly1305"
	}
	return "SealingAEAD(" + strconv.Itoa(int(a)) + ")"
}

// check refuses an AEAD this build cannot seal or open with.
func (a SealingAEAD) check() error {
	switch a {
	case AEADAES256GCM:
		return nil
	case AEADChaCha20Poly1305:
		return &AlgorithmError{Name: a.String(), Unavailable: true}
	}
	return &AlgorithmError{Name: a.String()}
}

// KEKDerivation identifies how a [ModeRootKey] sealer derives its
// KEK-wrapping key from the root (RFC 5869 HKDF over the named hash). It is
// recorded in each envelope's header.
type KEKDerivation uint8

const (
	// KEKDerivationNone is recorded by a [ModePerOperation] sealer, whose
	// KeyProtector protects each data key and which derives no KEK.
	KEKDerivationNone KEKDerivation = 0

	// KEKDerivationHKDFSHA256 is HKDF-SHA-256, the [ModeRootKey] default.
	KEKDerivationHKDFSHA256 KEKDerivation = 1

	// KEKDerivationHKDFSHA384 is HKDF-SHA-384.
	KEKDerivationHKDFSHA384 KEKDerivation = 2

	// KEKDerivationHKDFSHA512 is HKDF-SHA-512.
	KEKDerivationHKDFSHA512 KEKDerivation = 3
)

// String returns the derivation's name, or KEKDerivation(n) for an
// identifier outside the allowed set.
func (d KEKDerivation) String() string {
	switch d {
	case KEKDerivationNone:
		return "none"
	case KEKDerivationHKDFSHA256:
		return "HKDF-SHA-256"
	case KEKDerivationHKDFSHA384:
		return "HKDF-SHA-384"
	case KEKDerivationHKDFSHA512:
		return "HKDF-SHA-512"
	}
	return "KEKDerivation(" + strconv.Itoa(int(d)) + ")"
}

// hash returns the HKDF hash of an HKDF derivation, and refuses any other
// identifier, KEKDerivationNone included.
func (d KEKDerivation) hash() (func() hash.Hash, error) {
	switch d {
	case KEKDerivationHKDFSHA256:
		return sha256.New, nil
	case KEKDerivationHKDFSHA384:
		return sha512.New384, nil
	case KEKDerivationHKDFSHA512:
		return sha512.New, nil
	}
	return nil, &AlgorithmError{Name: d.String()}
}

// SealingParameters names the sealing AEAD and the KEK derivation of a
// sealed value ([Sealed.Parameters]).
type SealingParameters struct {
	AEAD          SealingAEAD
	KEKDerivation KEKDerivation
}

// headerlessParameters are what an envelope without the header (versions 0
// and 2) opens with: AES-256-GCM, and HKDF-SHA-256 in ModeRootKey.
func headerlessParameters(mode Mode) SealingParameters {
	if mode == ModeRootKey {
		return SealingParameters{AEAD: AEADAES256GCM, KEKDerivation: KEKDerivationHKDFSHA256}
	}
	return SealingParameters{AEAD: AEADAES256GCM, KEKDerivation: KEKDerivationNone}
}

// maxSealedPlaintext is AES-GCM's per-message plaintext ceiling. Typed uint64
// because it does not fit in a 32-bit int.
const maxSealedPlaintext uint64 = (1<<32 - 2) * 16

// sealedOverhead is the 12-byte nonce and 16-byte tag AES-GCM with a random
// nonce adds to every sealed message.
const sealedOverhead = 12 + 16

// sealableWithin reports whether n bytes can be sealed in one message on a
// platform whose largest int is maxInt (math.MaxInt here; a parameter so the
// 32-bit bound is testable on a 64-bit host, and without allocating 64 GiB).
func sealableWithin(n, maxInt uint64) error {
	if n > maxSealedPlaintext || n > maxInt-sealedOverhead {
		return ErrMaterialTooLarge
	}
	return nil
}

// randRead is a test seam for a CSPRNG failure.
var randRead = rand.Read

func fillRandom(b []byte) error {
	_, err := randRead(b)
	return err
}

// newKeyEnclave returns a [lockedRegion] holding n CSPRNG bytes generated directly into locked memory.
//
//nolint:unparam // n is always 32 today because dekBytes, kekBytes and RootKeyBytes are three independent decisions that happen to agree; folding them into one constant here would couple them.
func newKeyEnclave(n int) (*lockedRegion, error) {
	e, err := newMemorySized(n)
	if err != nil {
		return nil, err
	}
	if err := e.WithBytes(fillRandom); err != nil {
		return nil, destroyOnFailure(&SealError{Cause: err}, e)
	}
	return e, nil
}

// withAEAD runs fn with an AES-GCM AEAD for the key in key; the key schedule reaches the heap (see docs/sealing/engineering.md).
func withAEAD(key ByteAccess, fn func(cipher.AEAD) error) error {
	var err error
	secretDo(func() {
		err = key.WithBytes(func(k []byte) error {
			block, berr := aes.NewCipher(k)
			if berr != nil {
				return &SealError{Cause: berr}
			}
			// Random-nonce GCM only: FIPS 140-only mode refuses caller-supplied IVs.
			gcm, gerr := cipher.NewGCMWithRandomNonce(block)
			if gerr != nil {
				return &SealError{Cause: gerr}
			}
			return fn(gcm)
		})
	})
	return err
}

// sealWithKey encrypts plaintext under the key in ke, binding aad, and
// returns nonce || ciphertext || tag as an ordinary heap slice.
func sealWithKey(ke ByteAccess, plaintext, aad []byte) ([]byte, error) {
	if err := sealableWithin(uint64(len(plaintext)), math.MaxInt); err != nil {
		return nil, err
	}

	var sealed []byte
	if err := withAEAD(ke, func(gcm cipher.AEAD) error {
		// A nil nonce is legal only for an AEAD with NonceSize 0; cipher.NewGCM
		// panics on it, so a change of AEAD fails loudly.
		// TestSealWithKey_FreshNoncePerSeal catches an explicit fixed nonce.
		/* #nosec G407 -- nil is required by NewGCMWithRandomNonce, which generates the nonce itself; see above */
		sealed = gcm.Seal(nil, nil, plaintext, aad)
		return nil
	}); err != nil {
		return nil, err
	}
	return sealed, nil
}

// openWithKeyInto decrypts sealed into dst only; a plaintext of the wrong length is refused before decrypting.
func openWithKeyInto(ke ByteAccess, sealed, aad, dst []byte) error {
	return withAEAD(ke, func(gcm cipher.AEAD) error {
		return openInto(gcm, sealed, aad, dst)
	})
}

// openInto is openWithKeyInto's body for an AEAD already built, separate so
// its guards can be exercised with an AEAD that misbehaves.
func openInto(gcm cipher.AEAD, sealed, aad, dst []byte) error {
	if len(sealed) <= sealedOverhead || len(sealed)-sealedOverhead != len(dst) {
		return ErrSealedAuthentication
	}

	// dst[:0:len(dst)] pins the capacity so the AEAD's append cannot reallocate.
	// The AEAD may have written into dst before refusing, so every refusal
	// from here wipes dst.
	got, oerr := gcm.Open(dst[:0:len(dst)], nil, sealed, aad)
	if oerr != nil {
		Wipe(dst)
		return ErrSealedAuthentication
	}
	// Residency before length: a result that escaped AND has the wrong length
	// must still have its heap copy wiped.
	if len(got) > 0 && &got[0] != &dst[0] {
		Wipe(got)
		Wipe(dst)
		return ErrPlaintextEscaped
	}
	if len(got) != len(dst) {
		Wipe(dst)
		return ErrSealedAuthentication
	}
	return nil
}
