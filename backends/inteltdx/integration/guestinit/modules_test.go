// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dirWith(t *testing.T, names ...string) string {
	t.Helper()
	d := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestIntelTdx_ModulesInOrder(t *testing.T) {
	d := dirWith(t, "2-tdx-guest.ko.zst", "10-j.ko.zst", "1-tsm.ko.zst", "3-c.ko.zst", "4-d.ko.zst", "5-e.ko.zst", "6-f.ko.zst", "7-g.ko.zst", "8-h.ko.zst", "9-i.ko.zst")
	got, err := modulesInOrder(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("%d modules %v; want 10", len(got), got)
	}
	for i, want := range []string{"1-tsm.ko.zst", "2-tdx-guest.ko.zst", "3-c.ko.zst"} {
		if got[i] != filepath.Join(d, want) {
			t.Fatalf("module %d = %s; want %s (order %v)", i+1, got[i], want, got)
		}
	}
	if filepath.Base(got[9]) != "10-j.ko.zst" {
		t.Fatalf("order %v; want 10-j last, not sorted as text", got)
	}
}

func TestIntelTdx_ModulesInOrderRefuses(t *testing.T) {
	withDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(withDir, "1-tsm"), 0o750); err != nil {
		t.Fatal(err)
	}
	const form = "<n>-<module>"
	for _, tc := range []struct {
		name, dir string
		want      []string // what the error names
	}{
		{"a gap", dirWith(t, "1-tsm.ko.zst", "3-tdx-guest.ko.zst"), []string{"no module 2"}},
		{"an empty directory", dirWith(t), []string{"tdx_guest"}},
		{"a missing directory", filepath.Join(t.TempDir(), "none"), []string{"modules:"}},
		{"no number", dirWith(t, "tdx-guest.ko.zst"), []string{form, "tdx-guest.ko.zst"}},
		{"number zero", dirWith(t, "0-tdx-guest.ko.zst"), []string{form, "0-tdx-guest.ko.zst"}},
		{"not a number", dirWith(t, "x-tdx-guest.ko.zst"), []string{form, "x-tdx-guest.ko.zst"}},
		{"a negative number", dirWith(t, "-1-tdx-guest.ko.zst"), []string{form, "-1-tdx-guest.ko.zst"}},
		{"a directory entry", withDir, []string{form, "1-tsm"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := modulesInOrder(tc.dir)
			if err == nil || got != nil {
				t.Fatalf("modulesInOrder = %v, %v; want a refusal and no modules", got, err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err %v; want one naming %q", err, w)
				}
			}
		})
	}
}
