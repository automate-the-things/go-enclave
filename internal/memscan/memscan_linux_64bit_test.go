// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build linux && (amd64 || arm64 || loong64 || mips64 || mips64le || ppc64 || ppc64le || riscv64 || s390x)

package memscan

import (
	"math"
	"testing"
)

// TestMappingContainsStopsAtAnOffsetReadAtCannotTake pins the overflow guard:
// an address above math.MaxInt64 is never handed to ReadAt as a negative
// offset; the scan fails without a read. A 32-bit uintptr cannot exceed
// math.MaxInt64, so there the guard never fires, and this file builds only on
// the 64-bit Linux architectures.
func TestMappingContainsStopsAtAnOffsetReadAtCannotTake(t *testing.T) {
	r := &scratchingReader{}
	maxOffset := uint64(math.MaxInt64) // a variable, so the conversion below is not a constant overflow check
	lo := uintptr(maxOffset + 1)
	found, err := mappingContains(r, lo, lo+4096, []byte("x"), scratch(64, 1))
	if found {
		t.Fatal("reported a match above the largest file offset")
	}
	if err == nil {
		t.Error("an address ReadAt cannot take was reported as scanned clean")
	}
	if r.calls != 0 {
		t.Errorf("ReadAt was called %d time(s) for an address above math.MaxInt64", r.calls)
	}
}
