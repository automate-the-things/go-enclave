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
	"strings"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// Behavior under the real RLIMIT_MEMLOCK ceiling is covered in
// allocator_test.go.

// TestLockedMemoryBudget_LimitSourcesDescribeThemselves: every LimitSource an operator can see
// in a log renders as a description, not a number.
func TestLockedMemoryBudget_LimitSourcesDescribeThemselves(t *testing.T) {
	for src, want := range map[enclave.LimitSource]string{
		enclave.LimitUnknown:     "unknown",
		enclave.LimitRLimit:      "RLIMIT_MEMLOCK",
		enclave.LimitUnlimited:   "RLIMIT_MEMLOCK unlimited",
		enclave.LimitNotEnforced: "RLIMIT_MEMLOCK not enforced (CAP_IPC_LOCK)",
		enclave.LimitUnsupported: "no locked-memory limit on this platform",
	} {
		if s := src.String(); s != want || strings.Contains(s, "%") {
			t.Errorf("LimitSource(%d).String() = %q, want %q", int(src), s, want)
		}
	}
}
