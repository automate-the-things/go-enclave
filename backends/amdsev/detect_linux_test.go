//go:build linux

package amdsev

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestHostOSOnFiles runs the kernel side of the seam against a regular file
// standing in for the device, which refuses the ioctl, and a directory
// standing in for configfs-tsm, whose entry has no provider.
func TestHostOSOnFiles(t *testing.T) {
	dir := t.TempDir()
	dev := dir + "/sev-guest"
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	g := hostOS()
	readFile := g.readFile
	entryMade := false
	g.readFile = func(path string) ([]byte, error) {
		if info, err := os.Stat(filepath.Dir(path)); err == nil && info.IsDir() {
			entryMade = true
		}
		return readFile(path)
	}
	err := g.detect(dev, dir)
	var ge *GuestError
	if !errors.As(err, &ge) || ge.Op != "report" || !errors.Is(ge.Cause, syscall.ENOTTY) {
		t.Fatalf("err = %v, want the report step refused with ENOTTY", err)
	}
	var next *GuestError
	if !errors.As(ge.Next, &next) || next.Op != "provider" || !errors.Is(next.Cause, syscall.ENOENT) {
		t.Fatalf("next = %v, want the provider step with ENOENT", ge.Next)
	}
	if !entryMade {
		t.Fatal("the configfs-tsm entry did not exist when its provider was read")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("configfs-tsm entry left behind: %d entries", len(entries))
	}
}

func TestWriteAttribute(t *testing.T) {
	path := t.TempDir() + "/inblob"
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAttribute(path, []byte("3\n")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "3\n" {
		t.Fatalf("attribute = %q, %v; want \"3\\n\"", got, err)
	}
	// The write does not truncate: what the attribute held past it stays.
	if err := writeAttribute(path, []byte("2")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "2\n" {
		t.Fatalf("attribute = %q, %v; want \"2\\n\", not truncated", got, err)
	}
	err := writeAttribute(path+"-absent", []byte("3\n"))
	var pe *os.PathError
	if !errors.As(err, &pe) || pe.Op != "open" || !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("err = %v, want open refused with ENOENT", err)
	}
}

func TestHostOSDeviceAbsent(t *testing.T) {
	dir := t.TempDir()
	err := hostOS().detect(dir+"/absent", dir+"/absent")
	var ge *GuestError
	if !errors.As(err, &ge) || ge.Op != "open" || !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("err = %v, want the open step with ENOENT", err)
	}
	// err also wraps the configfs-tsm step's ENOENT.
	if !errors.Is(ge.Cause, syscall.ENOENT) {
		t.Fatalf("cause = %v, want ENOENT", ge.Cause)
	}
}

func TestEntryNamesDiffer(t *testing.T) {
	if entryName() == entryName() {
		t.Fatal("two entry names are equal")
	}
}
