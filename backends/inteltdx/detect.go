package inteltdx

import (
	"encoding/binary"
	"errors"
)

const (
	// devicePath is the TDX guest driver's device (CONFIG_TDX_GUEST_DRIVER).
	// The kernel registers it only when it runs as a TD.
	devicePath = "/dev/tdx_guest"
	// reportDataLen is TDX_REPORTDATA_LEN, the size of the REPORTDATA a
	// report request carries.
	reportDataLen = 64
	// reportLen is TDX_REPORT_LEN, the size of the TDREPORT the kernel
	// returns.
	reportLen = 1024
	// reportTypeOffset is the byte offset of REPORTMACSTRUCT.REPORTTYPE.TYPE
	// in the TDREPORT: REPORTMACSTRUCT opens the report and REPORTTYPE opens
	// REPORTMACSTRUCT, with TYPE its first byte, then SUBTYPE, VERSION and a
	// reserved byte (Intel TDX module, report_mac_struct_t and
	// td_report_type_t; docs/reference/intel-tdx-module-tdreport.h).
	reportTypeOffset = 0
	// reportTypeTDX is the TYPE of a TDX report: 0x00 is SGX and every other
	// value is reserved (td_report_type_t). SUBTYPE and VERSION are not
	// checked, so a module that raises VERSION is still accepted.
	reportTypeTDX = 0x81
	// attributesOffset is the byte offset of TDINFO.ATTRIBUTES in the
	// TDREPORT: REPORTMACSTRUCT (256 bytes), TEE_TCB_INFO (239 bytes) and 17
	// reserved bytes precede TDINFO_STRUCT, whose first field is the TD's
	// 64-bit little-endian ATTRIBUTES (Intel TDX module, td_report_t and
	// td_info_t).
	attributesOffset = 256 + 239 + 17
	// attributesDebug is the ATTRIBUTES DEBUG bit, bit 0
	// (td_param_attributes_t). A TD launched with it lets the host's VMM
	// read and write the TD's private memory and CPU state.
	attributesDebug = 1 << 0
)

// reportRequest is the kernel's struct tdx_report_req.
type reportRequest struct {
	reportData [reportDataLen]byte
	tdReport   [reportLen]byte
}

// guestOS is the seam between detection and the kernel. Each field is one
// call; tests replace them to drive every branch without the device. A
// guestOS with a nil openDevice is a platform with no TDX guest driver.
type guestOS struct {
	openDevice  func(path string) (int, error)
	getReport   func(fd int, req *reportRequest) error
	closeDevice func(fd int) error
}

// detect checks that this process runs inside a TD that the host cannot
// debug: the guest device opens and returns a TDREPORT for zero REPORTDATA,
// the report's REPORTTYPE is TDX, and its TDINFO.ATTRIBUTES has DEBUG clear.
// It returns nil or a *GuestError.
func (g guestOS) detect(path string) error {
	if g.openDevice == nil {
		return &GuestError{Op: "platform", Cause: errors.ErrUnsupported}
	}
	fd, err := g.openDevice(path)
	if err != nil {
		return &GuestError{Op: "open", Path: path, Cause: err}
	}
	req := &reportRequest{}
	err = g.getReport(fd, req)
	_ = g.closeDevice(fd)
	if err != nil {
		return &GuestError{Op: "report", Path: path, Cause: err}
	}
	if err := checkReportType(req.tdReport[:]); err != nil {
		return err
	}
	return checkAttributes(req.tdReport[:])
}

// checkReportType refuses a TDREPORT whose REPORTTYPE.TYPE is not TDX.
func checkReportType(report []byte) error {
	if t := report[reportTypeOffset]; t != reportTypeTDX {
		return &GuestError{Op: "reporttype", Cause: &ReportTypeError{Type: t}}
	}
	return nil
}

// checkAttributes refuses a TDREPORT whose TDINFO.ATTRIBUTES has the DEBUG
// bit set. report is a TDREPORT of reportLen bytes.
func checkAttributes(report []byte) error {
	attrs := binary.LittleEndian.Uint64(report[attributesOffset : attributesOffset+8])
	if attrs&attributesDebug != 0 {
		return &GuestError{Op: "attributes", Cause: &AttributesError{Attributes: attrs}}
	}
	return nil
}
