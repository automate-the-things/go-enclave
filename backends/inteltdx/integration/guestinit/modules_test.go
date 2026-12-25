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

func TestModulesInOrder_LoadsByNumber(t *testing.T) {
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

func TestModulesInOrder_AGapIsRefused(t *testing.T) {
	d := dirWith(t, "1-tsm.ko.zst", "3-tdx-guest.ko.zst")
	if _, err := modulesInOrder(d); err == nil || !strings.Contains(err.Error(), "no module 2") {
		t.Fatalf("err %v; want one naming the missing module 2", err)
	}
}

func TestModulesInOrder_AnEmptyDirectoryNamesTheDriver(t *testing.T) {
	if _, err := modulesInOrder(dirWith(t)); err == nil || !strings.Contains(err.Error(), "tdx_guest") {
		t.Fatalf("err %v; want one naming the tdx_guest driver", err)
	}
}

func TestModulesInOrder_AMissingDirectoryIsRefused(t *testing.T) {
	if _, err := modulesInOrder(filepath.Join(t.TempDir(), "none")); err == nil || !strings.Contains(err.Error(), "modules:") {
		t.Fatalf("err %v; want a modules: error", err)
	}
}

func TestModulesInOrder_AMisnamedFileIsRefused(t *testing.T) {
	for _, name := range []string{"tdx-guest.ko.zst", "0-tdx-guest.ko.zst", "x-tdx-guest.ko.zst", "-1-tdx-guest.ko.zst"} {
		t.Run(name, func(t *testing.T) {
			if _, err := modulesInOrder(dirWith(t, name)); err == nil || !strings.Contains(err.Error(), "<n>-<module>") || !strings.Contains(err.Error(), name) {
				t.Fatalf("err %v; want one naming %s and <n>-<module>", err, name)
			}
		})
	}
}

func TestModulesInOrder_ADirectoryIsRefused(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "1-tsm"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := modulesInOrder(d); err == nil || !strings.Contains(err.Error(), "1-tsm") {
		t.Fatalf("err %v; want one naming 1-tsm", err)
	}
}
