package guestcfg

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse_EachModeTakesItsDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, cmdline string
		want          Config
	}{
		{"td", "console=ttyS0 panic=-1 inteltdx.mode=td", Config{ModeTD, DefaultRun(ModeTD), DefaultHold}},
		{"td-debug", "inteltdx.mode=td-debug", Config{ModeTDDebug, DefaultRun(ModeTDDebug), DefaultHold}},
		{"plain", "inteltdx.mode=plain quiet", Config{ModePlain, DefaultRun(ModePlain), DefaultHold}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.cmdline)
			if err != nil || got != tc.want {
				t.Fatalf("Parse(%q) = %+v, %v; want %+v", tc.cmdline, got, err, tc.want)
			}
		})
	}
}

func TestParse_RunAndHoldOverrideTheDefaults(t *testing.T) {
	c := "inteltdx.mode=td inteltdx.run=^TestIntelTdx_GuestHoldNeedle$ inteltdx.hold=30"
	want := Config{ModeTD, "^TestIntelTdx_GuestHoldNeedle$", 30 * time.Second}
	if got, err := Parse(c); err != nil || got != want {
		t.Fatalf("Parse(%q) = %+v, %v; want %+v", c, got, err, want)
	}
}

func TestParse_DefaultsSelectByMode(t *testing.T) {
	if DefaultRun(ModeTD) == DefaultRun(ModePlain) {
		t.Fatal("td and plain select the same in-guest tests")
	}
	if !strings.Contains(DefaultRun(ModeTD), "Conformance") {
		t.Errorf("DefaultRun(td) = %q; want the conformance test", DefaultRun(ModeTD))
	}
	// A debuggable trust domain and a plain guest are refused by the backend:
	// they run the refusal, never conformance.
	for _, m := range []string{ModeTDDebug, ModePlain} {
		if got := DefaultRun(m); !strings.Contains(got, "Refusal") || strings.Contains(got, "Conformance") {
			t.Errorf("DefaultRun(%s) = %q; want the refusal, not conformance", m, got)
		}
	}
	if DefaultHold <= 0 {
		t.Errorf("DefaultHold = %v; want a positive hold", DefaultHold)
	}
}

func TestParse_BadHoldIsRefused(t *testing.T) {
	for _, c := range []string{"inteltdx.mode=td inteltdx.hold=0", "inteltdx.mode=td inteltdx.hold=-5", "inteltdx.mode=td inteltdx.hold=x", "inteltdx.mode=td inteltdx.hold="} {
		_, err := Parse(c)
		if err == nil || errors.Is(err, ErrNotKitGuest) || !strings.Contains(err.Error(), "inteltdx.hold") {
			t.Errorf("Parse(%q) = %v; want a refusal naming inteltdx.hold", c, err)
		}
	}
}

func TestParse_UnknownModeIsRefused(t *testing.T) {
	for _, c := range []string{"inteltdx.mode=snp", "inteltdx.mode=TD", "inteltdx.mode=td_debug", "inteltdx.mode="} {
		_, err := Parse(c)
		if err == nil || errors.Is(err, ErrNotKitGuest) || !strings.Contains(err.Error(), "inteltdx.mode") {
			t.Errorf("Parse(%q) = %v; want a refusal naming inteltdx.mode", c, err)
		}
	}
}

func TestParse_NoModeIsNotAKitGuest(t *testing.T) {
	for _, c := range []string{"", "console=ttyS0 root=/dev/sda1", "amdsev.mode=snp", "inteltdx.run=^TestX$ inteltdx.hold=30"} {
		if got, err := Parse(c); !errors.Is(err, ErrNotKitGuest) || got != (Config{}) {
			t.Errorf("Parse(%q) = %+v, %v; want ErrNotKitGuest and no config", c, got, err)
		}
	}
}

func TestParse_Modes(t *testing.T) {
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

func TestParse_Markers(t *testing.T) {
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
