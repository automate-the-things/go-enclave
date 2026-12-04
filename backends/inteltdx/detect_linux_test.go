//go:build linux

package inteltdx

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// TestGetReport0Number derives TDX_CMD_GET_REPORT0 from _IOWR('T', 1,
// struct tdx_report_req) as the kernel's asm-generic ioctl.h does.
func TestGetReport0Number(t *testing.T) {
	const (
		iocWrite, iocRead              = 1, 2
		dirShift, sizeShift, typeShift = 30, 16, 8
	)
	want := uint32((iocRead|iocWrite)<<dirShift | (reportDataLen+reportLen)<<sizeShift | 'T'<<typeShift | 1)
	if tdxCmdGetReport0 != want {
		t.Fatalf("tdxCmdGetReport0 = %#x, want %#x", uint32(tdxCmdGetReport0), want)
	}
}

func TestHostOSDeviceAbsent(t *testing.T) {
	path := t.TempDir() + "/absent"
	err := hostOS().detect(path)
	var ge *GuestError
	var pe *os.PathError
	if !errors.As(err, &ge) || ge.Op != "open" || ge.Path != path || !errors.Is(err, syscall.ENOENT) {
		t.Fatalf("err = %v, want the open step with ENOENT", err)
	}
	if !errors.As(ge.Cause, &pe) || pe.Path != path {
		t.Fatalf("Cause = %#v, want an *os.PathError for %s", ge.Cause, path)
	}
}

// TestHostOSReportOnNonDevice runs the real ioctl on a file that is not the
// TDX guest device: the open succeeds and the report step refuses with the
// errno in an *os.SyscallError.
func TestHostOSReportOnNonDevice(t *testing.T) {
	path := t.TempDir() + "/file"
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := hostOS().detect(path)
	var ge *GuestError
	var se *os.SyscallError
	if !errors.As(err, &ge) || ge.Op != "report" || ge.Path != path {
		t.Fatalf("err = %v, want the report step", err)
	}
	if !errors.As(ge.Cause, &se) || !errors.Is(err, unix.ENOTTY) {
		t.Fatalf("Cause = %#v, want an *os.SyscallError with ENOTTY", ge.Cause)
	}
}
