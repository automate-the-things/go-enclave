### Added

- **confiner-tdx**: A new module, backends/inteltdx, whose New(a) returns an enclave.Backend named "tdx" only inside an Intel TDX trust domain on Linux whose TDREPORT has the TDINFO.ATTRIBUTES DEBUG bit clear: an enclave.Confiner whose ConfinesProcess is true and an enclave.Importer whose handles are locked-memory enclaves admitted through the Allocator a. On the host, in a plain KVM guest, in an AMD guest, for a process /dev/tdx_guest refuses and in a TD launched with DEBUG set (its Cause an *AttributesError matching ErrDebugTD), New returns a *GuestError naming the refused step and matching ErrTDXGuestUnavailable, and claims nothing, as it does off Linux, and nothing registers at import.
- **confiner-tdx**: New refuses a TDREPORT whose REPORTMACSTRUCT.REPORTTYPE.TYPE is not 0x81 (TDX) with a *GuestError at the "reporttype" step, its Cause a new *ReportTypeError carrying the TYPE byte; SUBTYPE and VERSION are not checked.

### Changed

- **confiner-tdx**: GuestError's text names the device path once: when Cause is an *os.PathError for the same path, the quoted path is left out; the Path field is still set.
