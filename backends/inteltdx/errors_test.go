package inteltdx

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestGuestErrorContract(t *testing.T) {
	cause := &os.PathError{Op: "open", Path: devicePath, Err: syscall.EACCES}
	err := error(&GuestError{Op: "open", Path: devicePath, Cause: cause})
	want := `inteltdx: not an Intel TDX trust domain: open: open /dev/tdx_guest: permission denied`
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q (the device path once)", err.Error(), want)
	}
	if got := err.(*GuestError).Path; got != devicePath {
		t.Fatalf("Path = %q, want %q", got, devicePath)
	}
	other := &GuestError{Op: "open", Path: devicePath, Cause: &os.PathError{Op: "open", Path: "/dev/other", Err: syscall.EACCES}}
	wantOther := `inteltdx: not an Intel TDX trust domain: open "/dev/tdx_guest": open /dev/other: permission denied`
	if other.Error() != wantOther {
		t.Fatalf("Error() = %q, want %q", other.Error(), wantOther)
	}
	if !errors.Is(err, ErrTDXGuestUnavailable) || !errors.Is(err, syscall.EACCES) {
		t.Fatalf("%v does not match ErrTDXGuestUnavailable and EACCES", err)
	}
	if errors.Unwrap(err) != cause {
		t.Fatal("Unwrap does not return Cause")
	}
	if errors.Is(err, ErrDebugTD) {
		t.Fatal("an open refusal matches ErrDebugTD")
	}
}

func TestGuestErrorBare(t *testing.T) {
	err := &GuestError{Op: "platform"}
	if got, want := err.Error(), "inteltdx: not an Intel TDX trust domain: platform"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if err.Unwrap() != nil {
		t.Fatal("Unwrap of a bare GuestError is not nil")
	}
	if err.Is(errors.ErrUnsupported) {
		t.Fatal("Is matches a sentinel other than ErrTDXGuestUnavailable")
	}
}

func TestGuestErrorAttributes(t *testing.T) {
	err := error(&GuestError{Op: "attributes", Cause: &AttributesError{Attributes: 0x10000001}})
	want := "inteltdx: not an Intel TDX trust domain: attributes: inteltdx: the TD's attributes allow debugging: attributes 0x10000001"
	if err.Error() != want {
		t.Fatalf("Error() = %q, want %q", err.Error(), want)
	}
	if !errors.Is(err, ErrTDXGuestUnavailable) || !errors.Is(err, ErrDebugTD) {
		t.Fatalf("%v does not match ErrTDXGuestUnavailable and ErrDebugTD", err)
	}
}

func TestAttributesErrorContract(t *testing.T) {
	err := &AttributesError{Attributes: 1}
	if got, want := err.Error(), "inteltdx: the TD's attributes allow debugging: attributes 0x1"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(err, ErrDebugTD) || errors.Is(err, ErrTDXGuestUnavailable) {
		t.Fatalf("%v: want ErrDebugTD only", err)
	}
}

func TestReportTypeErrorContract(t *testing.T) {
	err := &GuestError{Op: "reporttype", Cause: &ReportTypeError{Type: 0x82}}
	want := "inteltdx: not an Intel TDX trust domain: reporttype: REPORTTYPE.TYPE 0x82, want 0x81 (TDX)"
	if got := err.Error(); got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(err, ErrTDXGuestUnavailable) || errors.Is(err, ErrDebugTD) {
		t.Fatalf("%v: want ErrTDXGuestUnavailable only", err)
	}
}
