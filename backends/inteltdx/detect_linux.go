//go:build linux

package inteltdx

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// tdxCmdGetReport0 is TDX_CMD_GET_REPORT0: _IOWR('T', 1, struct
// tdx_report_req), a 1088-byte argument.
const tdxCmdGetReport0 = 0xC4405401

// hostOS is the kernel behind the seam.
func hostOS() guestOS {
	return guestOS{
		openDevice:  openDevice,
		getReport:   getReport,
		closeDevice: unix.Close,
	}
}

// openDevice opens the guest device read-write, as its ioctl requires.
func openDevice(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return fd, nil
}

// getReport issues TDX_CMD_GET_REPORT0 on fd. The request is Go memory the
// kernel reads and writes during the call; the collector does not move heap
// objects, and KeepAlive holds it until the call returns.
func getReport(fd int, req *reportRequest) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), tdxCmdGetReport0, uintptr(unsafe.Pointer(req))) //nolint:gosec // ioctl argument
	runtime.KeepAlive(req)
	if errno != 0 {
		return os.NewSyscallError("ioctl TDX_CMD_GET_REPORT0", errno)
	}
	return nil
}
