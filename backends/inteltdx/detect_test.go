package inteltdx

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"testing"
)

// fakeGuest drives guestOS without the device. attributes is written into
// the TDREPORT at TDINFO.ATTRIBUTES when the report succeeds.
type fakeGuest struct {
	openErr, reportErr, closeErr error
	attributes                   uint64

	path        string
	fd          int
	closed      int
	reportData  [reportDataLen]byte
	reportCalls int
}

const fakeFD = 7

func (f *fakeGuest) os() guestOS {
	return guestOS{
		openDevice: func(path string) (int, error) {
			f.path = path
			if f.openErr != nil {
				return -1, &os.PathError{Op: "open", Path: path, Err: f.openErr}
			}
			return fakeFD, nil
		},
		getReport: func(fd int, req *reportRequest) error {
			f.fd = fd
			f.reportCalls++
			f.reportData = req.reportData
			if f.reportErr != nil {
				return os.NewSyscallError("ioctl TDX_CMD_GET_REPORT0", f.reportErr)
			}
			for i := range req.tdReport {
				req.tdReport[i] = 0xA5
			}
			binary.LittleEndian.PutUint64(req.tdReport[attributesOffset:], f.attributes)
			return nil
		},
		closeDevice: func(fd int) error {
			if fd != fakeFD {
				panic("closed a descriptor detection did not open")
			}
			f.closed++
			return f.closeErr
		},
	}
}

// successGuest is a TD the host cannot debug: SEPT_VE_DISABLE (bit 28) set,
// DEBUG clear.
func successGuest() *fakeGuest { return &fakeGuest{attributes: 1 << 28} }

func TestLayoutMatchesTheReference(t *testing.T) {
	if attributesOffset != 512 {
		t.Fatalf("attributesOffset = %d, want 512", attributesOffset)
	}
	if attributesDebug != 1 {
		t.Fatalf("attributesDebug = %#x, want bit 0", attributesDebug)
	}
	var req reportRequest
	if n := binary.Size(req); n != 1088 {
		t.Fatalf("sizeof(reportRequest) = %d, want 1088", n)
	}
}

func TestDetectAcceptsTD(t *testing.T) {
	f := successGuest()
	if err := f.os().detect(devicePath); err != nil {
		t.Fatal(err)
	}
	if f.path != devicePath || f.fd != fakeFD || f.reportCalls != 1 || f.closed != 1 {
		t.Fatalf("path %q fd %d reports %d closed %d", f.path, f.fd, f.reportCalls, f.closed)
	}
	if f.reportData != [reportDataLen]byte{} {
		t.Fatal("REPORTDATA is not zero")
	}
}

func TestDetectIgnoresCloseError(t *testing.T) {
	f := successGuest()
	f.closeErr = syscall.EIO
	if err := f.os().detect(devicePath); err != nil {
		t.Fatal(err)
	}
}

func TestDetectRefuses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		f      *fakeGuest
		op     string
		errno  error
		closed int
	}{
		{"host or plain VM", &fakeGuest{openErr: syscall.ENOENT}, "open", syscall.ENOENT, 0},
		{"device refuses user", &fakeGuest{openErr: syscall.EACCES}, "open", syscall.EACCES, 0},
		{"TDCALL fails", &fakeGuest{reportErr: syscall.EIO}, "report", syscall.EIO, 1},
		{"other errno", &fakeGuest{reportErr: syscall.ENOTTY}, "report", syscall.ENOTTY, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.f.os().detect(devicePath)
			var ge *GuestError
			if !errors.As(err, &ge) || ge.Op != tc.op || ge.Path != devicePath {
				t.Fatalf("err = %v, want the %s step on %s", err, tc.op, devicePath)
			}
			if !errors.Is(err, ErrTDXGuestUnavailable) || !errors.Is(err, tc.errno) {
				t.Fatalf("err = %v, want ErrTDXGuestUnavailable and %v", err, tc.errno)
			}
			if errors.Is(err, ErrDebugTD) {
				t.Fatalf("err = %v matches ErrDebugTD", err)
			}
			var pe *os.PathError
			var se *os.SyscallError
			switch tc.op {
			case "open":
				if !errors.As(ge.Cause, &pe) {
					t.Fatalf("Cause = %T, want *os.PathError", ge.Cause)
				}
			case "report":
				if !errors.As(ge.Cause, &se) {
					t.Fatalf("Cause = %T, want *os.SyscallError", ge.Cause)
				}
			}
			if tc.f.closed != tc.closed {
				t.Fatalf("closed %d times, want %d", tc.f.closed, tc.closed)
			}
		})
	}
}

func TestDetectRefusesDebugTD(t *testing.T) {
	for _, attrs := range []uint64{attributesDebug, attributesDebug | 1<<28, ^uint64(0)} {
		f := &fakeGuest{attributes: attrs}
		err := f.os().detect(devicePath)
		var ge *GuestError
		var ae *AttributesError
		if !errors.As(err, &ge) || ge.Op != "attributes" || ge.Path != "" {
			t.Fatalf("attributes %#x: err = %v, want the attributes step", attrs, err)
		}
		if !errors.Is(err, ErrTDXGuestUnavailable) || !errors.Is(err, ErrDebugTD) {
			t.Fatalf("attributes %#x: err = %v, want ErrTDXGuestUnavailable and ErrDebugTD", attrs, err)
		}
		if !errors.As(err, &ae) || ae.Attributes != attrs {
			t.Fatalf("attributes %#x: AttributesError = %+v", attrs, ae)
		}
		if f.closed != 1 {
			t.Fatalf("attributes %#x: closed %d times, want 1", attrs, f.closed)
		}
	}
}

// TestCheckAttributesReadsOnlyTDINFO holds the read to TDINFO.ATTRIBUTES:
// DEBUG-like bits elsewhere in the report, including the TEE_TCB_INFO
// attributes and the byte after ATTRIBUTES (XFAM), are not read.
func TestCheckAttributesReadsOnlyTDINFO(t *testing.T) {
	report := make([]byte, reportLen)
	for i := range report {
		report[i] = 0xFF
	}
	for i := attributesOffset; i < attributesOffset+8; i++ {
		report[i] = 0
	}
	if err := checkAttributes(report); err != nil {
		t.Fatalf("checkAttributes = %v, want nil", err)
	}
	report[attributesOffset] = 0x01
	if err := checkAttributes(report); !errors.Is(err, ErrDebugTD) {
		t.Fatalf("checkAttributes = %v, want ErrDebugTD", err)
	}
	report[attributesOffset] = 0xFE
	if err := checkAttributes(report); err != nil {
		t.Fatalf("checkAttributes with only non-DEBUG bits = %v, want nil", err)
	}
}

func TestDetectNoDriverPlatform(t *testing.T) {
	err := guestOS{}.detect(devicePath)
	var ge *GuestError
	if !errors.As(err, &ge) || ge.Op != "platform" || ge.Path != "" {
		t.Fatalf("err = %v, want the platform step", err)
	}
	if !errors.Is(err, ErrTDXGuestUnavailable) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrTDXGuestUnavailable and errors.ErrUnsupported", err)
	}
}
