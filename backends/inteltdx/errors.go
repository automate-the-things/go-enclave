package inteltdx

import (
	"errors"
	"io/fs"
	"strconv"
)

// ErrTDXGuestUnavailable reports that this process could not prove it runs
// inside an Intel TDX trust domain the host cannot debug: the guest device is
// absent or refuses the process, its report request failed, the report's
// REPORTTYPE.TYPE is not 0x81 (TDX), the TD's attributes allow debugging, or
// the platform is not Linux. Every [GuestError] matches it.
var ErrTDXGuestUnavailable = errors.New("inteltdx: not an Intel TDX trust domain")

// ErrDebugTD reports a TD whose TDREPORT has the TDINFO.ATTRIBUTES DEBUG bit
// set: the TD was launched to let the host's VMM read and write its private
// memory and CPU state, so it confines nothing. It is the Cause of a
// [GuestError]; every [AttributesError] matches it.
var ErrDebugTD = errors.New("inteltdx: the TD's attributes allow debugging")

// GuestError is the error behind [ErrTDXGuestUnavailable]. It names the step
// that failed and wraps its cause.
type GuestError struct {
	// Op is the failed step: "platform" (not Linux), "open" and "report"
	// for /dev/tdx_guest, "reporttype" for the TDREPORT's report type, or
	// "attributes" for its attributes.
	Op string
	// Path is the device the step used; empty for "platform", "reporttype"
	// and "attributes".
	Path string
	// Cause is the refused call's *os.PathError or *os.SyscallError, a
	// [*ReportTypeError], an [*AttributesError], or errors.ErrUnsupported.
	Cause error
}

// Error is [ErrTDXGuestUnavailable]'s text, the step, the path and the cause.
func (e *GuestError) Error() string {
	msg := ErrTDXGuestUnavailable.Error() + ": " + e.Op
	if e.Path != "" && !causeNamesPath(e.Cause, e.Path) {
		msg += " " + strconv.Quote(e.Path)
	}
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

// Is reports every GuestError as [ErrTDXGuestUnavailable].
func (e *GuestError) Is(target error) bool { return target == ErrTDXGuestUnavailable }

// Unwrap returns Cause.
func (e *GuestError) Unwrap() error { return e.Cause }

// causeNamesPath reports whether cause is a path error that already names
// path, so the text prints the path once.
func causeNamesPath(cause error, path string) bool {
	var pe *fs.PathError
	return errors.As(cause, &pe) && pe.Path == path
}

// AttributesError is the error behind [ErrDebugTD].
type AttributesError struct {
	// Attributes is the TDREPORT's 64-bit TDINFO.ATTRIBUTES field.
	Attributes uint64
}

// Error is [ErrDebugTD]'s text with the attributes in hexadecimal.
func (e *AttributesError) Error() string {
	return ErrDebugTD.Error() + ": attributes 0x" + strconv.FormatUint(e.Attributes, 16)
}

// Is reports every AttributesError as [ErrDebugTD].
func (e *AttributesError) Is(target error) bool { return target == ErrDebugTD }

// ReportTypeError is the cause of a [GuestError] at the "reporttype" step:
// the TDREPORT's REPORTMACSTRUCT.REPORTTYPE.TYPE is not 0x81 (TDX).
type ReportTypeError struct {
	// Type is the report's REPORTTYPE.TYPE byte.
	Type uint8
}

// Error names the TYPE byte the report carries and the one TDX uses.
func (e *ReportTypeError) Error() string {
	return "REPORTTYPE.TYPE 0x" + strconv.FormatUint(uint64(e.Type), 16) + ", want 0x81 (TDX)"
}
