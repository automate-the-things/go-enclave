// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build linux

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/jeremyhahn/go-enclave/backends/inteltdx/integration/guestcfg"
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

// TestIntelTdx_LoadModules checks that only the plain control goes on after the
// driver's ENODEV, and that any other failure stops the load and names the file.
func TestIntelTdx_LoadModules(t *testing.T) {
	mods := []string{"/modules/1-tsm.ko.zst", "/modules/2-tdx-guest.ko.zst", "/modules/3-last.ko.zst"}
	for _, tc := range []struct {
		name, mode string
		driver     error // what loading the second module gives
		loaded     int
		refused    bool
	}{
		{"td loads all", guestcfg.ModeTD, nil, 3, false},
		{"plain has no device", guestcfg.ModePlain, unix.ENODEV, 3, false},
		{"td has no device", guestcfg.ModeTD, unix.ENODEV, 2, true},
		{"td-debug has no device", guestcfg.ModeTDDebug, unix.ENODEV, 2, true},
		{"plain bad module", guestcfg.ModePlain, unix.ENOEXEC, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			err := loadModules(io.Discard, tc.mode, mods, func(m string) error {
				got = append(got, m)
				if m == mods[1] {
					return tc.driver
				}
				return nil
			})
			if !slices.Equal(got, mods[:tc.loaded]) {
				t.Errorf("loaded %v; want %v", got, mods[:tc.loaded])
			}
			if !tc.refused {
				if err != nil {
					t.Errorf("err %v; want none", err)
				}
				return
			}
			if !errors.Is(err, tc.driver) || !strings.Contains(err.Error(), "2-tdx-guest.ko.zst") {
				t.Errorf("err %v; want %v naming 2-tdx-guest.ko.zst", err, tc.driver)
			}
		})
	}
}

// TestIntelTdx_RunTests checks that status 0 means a test passed. The first two
// cases run this test binary itself.
func TestIntelTdx_RunTests(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		bin    string
		args   []string
		status int
		out    string // what the output holds
	}{
		{"a test passes", self, []string{"-test.run", "^TestIntelTdx_ModulesInOrder$", "-test.v"}, 0, "--- PASS: TestIntelTdx_ModulesInOrder"},
		{"no test matches", self, []string{"-test.run", "^TestIntelTdx_NoSuchTest$", "-test.v"}, 2, "no test passed"},
		{"every test skips", "/bin/sh", []string{"-c", "echo '--- SKIP: TestX (0.00s)'; echo PASS"}, 2, "no test passed"},
		{"a test fails after one passes", "/bin/sh", []string{"-c", "echo '--- PASS: TestX (0.00s)'; exit 1"}, 1, "--- PASS: TestX"},
		{"a signal", "/bin/sh", []string{"-c", "echo '--- PASS: TestX (0.00s)'; kill -9 $$"}, 2, "signal: killed"},
		{"no binary", filepath.Join(t.TempDir(), "none"), nil, 2, "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if got := runTests(&out, tc.bin, tc.args...); got != tc.status {
				t.Errorf("status %d; want %d", got, tc.status)
			}
			if !strings.Contains(out.String(), tc.out) {
				t.Errorf("output %q; want it to hold %q", out.String(), tc.out)
			}
		})
	}
}

// TestIntelTdx_PassWatch checks the line match across split writes, and that
// neither a subtest's line nor one inside a line counts.
func TestIntelTdx_PassWatch(t *testing.T) {
	for _, tc := range []struct {
		writes []string
		want   bool
	}{
		{[]string{"=== RUN   TestX\n--- PA", "SS: TestX (0.00s)\n"}, true},
		{[]string{"    --- PASS: TestX/sub (0.00s)\n"}, false},
		{[]string{"log --- PASS: TestX\n"}, false},
		{[]string{"--- FAIL: TestX (0.00s)\nFAIL\n"}, false},
	} {
		var out bytes.Buffer
		w := &passWatch{out: &out}
		for _, p := range tc.writes {
			if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
				t.Fatalf("Write(%q) = %d, %v", p, n, err)
			}
		}
		if w.passed != tc.want || out.String() != strings.Join(tc.writes, "") {
			t.Errorf("%q: passed %t, output %q; want %t and the input", tc.writes, w.passed, out.String(), tc.want)
		}
	}
}

// TestIntelTdx_StartRefusesOutsideInit checks that a process other than PID 1
// neither runs the init nor powers the machine off, and prints no exit marker.
func TestIntelTdx_StartRefusesOutsideInit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pid    int
		calls  []string
		status int
	}{
		{"init", 1, []string{"run", "power off"}, 7},
		{"another process", 4242, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			var calls []string
			marker := guestcfg.ExitMarker + "7\n"
			got := start(tc.pid, &out, func(io.Writer) int {
				calls = append(calls, "run")
				return 7
			}, func() {
				calls = append(calls, "power off")
				if out.String() != marker {
					t.Errorf("output %q at power off; want %q", out.String(), marker)
				}
			})
			if got != tc.status || !slices.Equal(calls, tc.calls) {
				t.Errorf("status %d, calls %v; want %d, %v", got, calls, tc.status, tc.calls)
			}
			if tc.pid != 1 && strings.Contains(out.String(), guestcfg.ExitMarker) {
				t.Errorf("output %q holds the exit marker", out.String())
			}
		})
	}
}
