// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

const (
	// nonceTestSeals is how many times the nonce tests seal under one key.
	nonceTestSeals = 256
	// nonceTestSize is the GCM nonce length.
	nonceTestSize = 12
)

// requireDistinctNonces fails if a nonce has the wrong length or repeats.
func requireDistinctNonces(t *testing.T, nonces [][]byte) {
	t.Helper()
	if len(nonces) != nonceTestSeals {
		t.Fatalf("got %d nonces, want %d", len(nonces), nonceTestSeals)
	}
	seen := make(map[string]int, len(nonces))
	for i, n := range nonces {
		if len(n) != nonceTestSize {
			t.Fatalf("seal %d: nonce is %d bytes, want %d", i, len(n), nonceTestSize)
		}
		if first, ok := seen[string(n)]; ok {
			t.Fatalf("seals %d and %d under one key share the nonce %x", first, i, n)
		}
		seen[string(n)] = i
	}
}

// TestSealWithKey_FreshNoncePerSeal seals one plaintext and AAD repeatedly
// under one key, so only the nonce can differ between the outputs.
func TestSealWithKey_FreshNoncePerSeal(t *testing.T) {
	key, err := newKeyEnclave(dekBytes)
	if err != nil {
		t.Fatalf("newKeyEnclave: %v", err)
	}
	defer func() { _ = key.Destroy() }()

	plaintext, aad := []byte("same plaintext"), []byte("same aad")
	nonces := make([][]byte, 0, nonceTestSeals)
	for i := range nonceTestSeals {
		sealed, err := sealWithKey(key, plaintext, aad)
		if err != nil {
			t.Fatalf("seal %d: %v", i, err)
		}
		if len(sealed) < nonceTestSize {
			t.Fatalf("seal %d: output is %d bytes, shorter than a nonce", i, len(sealed))
		}
		nonces = append(nonces, sealed[:nonceTestSize])
	}
	requireDistinctNonces(t, nonces)
}

// nonceRecordingKey is a device key that keeps a copy of each nonce it is
// handed.
type nonceRecordingKey struct {
	*fuzzDeviceKey
	nonces [][]byte
}

func (k *nonceRecordingKey) Seal(dst, nonce, plaintext, additionalData []byte) ([]byte, error) {
	k.nonces = append(k.nonces, bytes.Clone(nonce))
	return k.fuzzDeviceKey.Seal(dst, nonce, plaintext, additionalData)
}

// TestSealOnDevice_FreshNoncePerSeal compares the nonces the device key is
// handed: one wrapping key seals many DEKs, so a repeat breaks GCM.
func TestSealOnDevice_FreshNoncePerSeal(t *testing.T) {
	key := &nonceRecordingKey{fuzzDeviceKey: newFuzzDeviceKey(t).withNonceSize(nonceTestSize)}

	plaintext, aad := []byte("same plaintext"), []byte("same aad")
	for i := range nonceTestSeals {
		if _, err := sealOnDevice(key, plaintext, aad); err != nil {
			t.Fatalf("seal %d: %v", i, err)
		}
	}
	requireDistinctNonces(t, key.nonces)
}

// TestSealed_AADBindsBlobAlone changes only the wrapped DEK blob of a sealed
// value. The replacement recovers the same DEK and the envelope header is the
// same, so only the blob's place in the AAD can refuse the open.
func TestSealed_AADBindsBlobAlone(t *testing.T) {
	kp := newMapKeyProtector(t)
	s, err := newEnvelopeSealer(WithKeyProtector(kp))
	if err != nil {
		t.Fatalf("newEnvelopeSealer: %v", err)
	}
	defer func() { _ = s.Destroy() }()

	want := []byte("blob-binding-material")
	v, err := s.sealData(t.Context(), bytes.Clone(want))
	if err != nil {
		t.Fatalf("sealData: %v", err)
	}
	defer func() { _ = v.Destroy() }()

	aliasBlob := []byte("alias-of-the-original-blob")
	if !kp.alias(v.blob, aliasBlob) {
		t.Fatal("the provider does not hold the sealed value's blob")
	}

	// The alias recovers the same DEK, so the refusal below is no key mismatch.
	deks, err := newMemorySized(2 * dekBytes)
	if err != nil {
		t.Fatalf("newMemorySized: %v", err)
	}
	defer func() { _ = deks.Destroy() }()
	if err := deks.WithBytes(func(b []byte) error {
		original, alias := b[:dekBytes:dekBytes], b[dekBytes:]
		if err := kp.Unprotect(t.Context(), v.blob, original); err != nil {
			return fmt.Errorf("Unprotect(original): %w", err)
		}
		if err := kp.Unprotect(t.Context(), aliasBlob, alias); err != nil {
			return fmt.Errorf("Unprotect(alias): %w", err)
		}
		if !bytes.Equal(original, alias) {
			return errors.New("the alias recovers a different DEK")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Each rebuild has its own ciphertext, so nothing the control open does to
	// its copy can be why the second open is refused.
	rebuild := func(blob []byte) *sealedValue {
		return &sealedValue{sealedState: &sealedState{
			sealer:      v.sealer,
			sealed:      bytes.Clone(v.sealed),
			blob:        blob,
			version:     v.version,
			params:      v.params,
			size:        v.size,
			sealedAtGen: v.sealedAtGen,
		}}
	}

	// Control: the same rebuild with the original blob opens.
	e, err := rebuild(bytes.Clone(v.blob)).Open(t.Context())
	if err != nil {
		t.Fatalf("Open with the original blob: %v", err)
	}
	if !holds(e, want) {
		t.Error("Open with the original blob returned the wrong material")
	}
	_ = e.Destroy()

	e, err = rebuild(aliasBlob).Open(t.Context())
	if !errors.Is(err, ErrSealedAuthentication) {
		t.Errorf("Open with only the blob replaced = %v, want ErrSealedAuthentication", err)
	}
	if e != nil {
		_ = e.Destroy()
	}
}
