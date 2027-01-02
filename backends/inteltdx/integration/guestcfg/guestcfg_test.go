// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package guestcfg

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIntelTdx_Parse(t *testing.T) {
	for _, tc := range []struct {
		name, cmdline string
		want          Config
	}{
		{"td defaults", "console=ttyS0 panic=-1 inteltdx.mode=td", Config{ModeTD, DefaultRun(ModeTD), DefaultHold}},
		{"td-debug defaults", "inteltdx.mode=td-debug", Config{ModeTDDebug, DefaultRun(ModeTDDebug), DefaultHold}},
		{"plain defaults", "inteltdx.mode=plain quiet", Config{ModePlain, DefaultRun(ModePlain), DefaultHold}},
		{"run and hold", "inteltdx.mode=td inteltdx.run=^TestIntelTdx_GuestHoldNeedle$ inteltdx.hold=30", Config{ModeTD, "^TestIntelTdx_GuestHoldNeedle$", 30 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.cmdline)
			if err != nil || got != tc.want {
				t.Fatalf("Parse(%q) = %+v, %v; want %+v", tc.cmdline, got, err, tc.want)
			}
		})
	}
}

func TestIntelTdx_ParseRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, names string // names is the parameter the refusal names
		cmdlines    []string
	}{
		{"bad hold", "inteltdx.hold", []string{"inteltdx.mode=td inteltdx.hold=0", "inteltdx.mode=td inteltdx.hold=-5", "inteltdx.mode=td inteltdx.hold=x", "inteltdx.mode=td inteltdx.hold=", "inteltdx.mode=td inteltdx.hold=9223372037", "inteltdx.mode=td inteltdx.hold=18446744074"}},
		{"unknown mode", "inteltdx.mode", []string{"inteltdx.mode=snp", "inteltdx.mode=TD", "inteltdx.mode=td_debug", "inteltdx.mode="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, c := range tc.cmdlines {
				got, err := Parse(c)
				if err == nil || errors.Is(err, ErrNotKitGuest) || !strings.Contains(err.Error(), tc.names) || got != (Config{}) {
					t.Errorf("Parse(%q) = %+v, %v; want no config and a refusal naming %s", c, got, err, tc.names)
				}
			}
		})
	}
	t.Run("not a kit guest", func(t *testing.T) {
		for _, c := range []string{"", "console=ttyS0 root=/dev/sda1", "amdsev.mode=snp", "inteltdx.run=^TestX$ inteltdx.hold=30", "inteltdx.hold=x"} {
			if got, err := Parse(c); !errors.Is(err, ErrNotKitGuest) || got != (Config{}) {
				t.Errorf("Parse(%q) = %+v, %v; want ErrNotKitGuest and no config", c, got, err)
			}
		}
	})
}

// TestIntelTdx_DefaultRunSelectsByMode checks each mode's selection against
// every in-guest test. Only a trust domain with debugging off is accepted by
// the backend, so only it runs the conformance and the non-root refusal; the
// other two run the refusal. The needle is held in td and in plain, the two
// guests the host scan compares.
func TestIntelTdx_DefaultRunSelectsByMode(t *testing.T) {
	guestTests := []string{"TestIntelTdx_GuestConformance", "TestIntelTdx_GuestNonRootRefusal", "TestIntelTdx_GuestRefusal", "TestIntelTdx_GuestHoldNeedle"}
	for mode, want := range map[string][]string{
		ModeTD:      {"TestIntelTdx_GuestConformance", "TestIntelTdx_GuestNonRootRefusal", "TestIntelTdx_GuestHoldNeedle"},
		ModeTDDebug: {"TestIntelTdx_GuestRefusal"},
		ModePlain:   {"TestIntelTdx_GuestRefusal", "TestIntelTdx_GuestHoldNeedle"},
	} {
		t.Run(mode, func(t *testing.T) {
			run := regexp.MustCompile(DefaultRun(mode))
			for _, name := range guestTests {
				if got := run.MatchString(name); got != slices.Contains(want, name) {
					t.Errorf("DefaultRun(%s) = %q: selects %s = %t; want %t", mode, run, name, got, !got)
				}
			}
			if run.MatchString("TestIntelTdx_HostScan") {
				t.Errorf("DefaultRun(%s) = %q selects a host test", mode, run)
			}
		})
	}
}

func TestIntelTdx_Modes(t *testing.T) {
	want := []string{ModeTD, ModeTDDebug}
	if got := TDModes(); !slices.Equal(got, want) {
		t.Fatalf("TDModes() = %v; want %v", got, want)
	}
	if ModeTD != "td" || ModeTDDebug != "td-debug" || ModePlain != "plain" {
		t.Fatalf("modes %q %q %q; want td td-debug plain", ModeTD, ModeTDDebug, ModePlain)
	}
	for _, m := range append(want, ModePlain) {
		if !ValidMode(m) {
			t.Errorf("ValidMode(%q) = false", m)
		}
	}
	for _, m := range []string{"", "snp", "TD", "td_debug", "tdx"} {
		if ValidMode(m) {
			t.Errorf("ValidMode(%q) = true", m)
		}
	}
}

func TestIntelTdx_Markers(t *testing.T) {
	if ExitMarker != "inteltdx-guest: exit " {
		t.Errorf("ExitMarker = %q", ExitMarker)
	}
	if !strings.HasPrefix(ReleasedLine, NeedleMarker) || ReleasedLine == NeedleMarker {
		t.Errorf("ReleasedLine %q does not follow NeedleMarker %q", ReleasedLine, NeedleMarker)
	}
	if !strings.HasPrefix(NeedleMarker, "inteltdx") {
		t.Errorf("NeedleMarker = %q; want the inteltdx prefix", NeedleMarker)
	}
}
