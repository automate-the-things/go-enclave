# Reference standards

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-09
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

Standards first: where a standard exists, go-enclave implements it as written
and designs nothing in its place. Each standard the code implements is copied
here, so a reader can check the code against the exact text it follows. A
draft would be adopted at one pinned revision and watched for changes;
go-enclave implements no draft.

The NIST publications are works of the US government. The RFCs are
redistributed verbatim under the IETF Trust's legal provisions. The Linux
TEE header carries Linaro's BSD-2-Clause notice, the SEV guest header its
GPL-2.0-only WITH Linux-syscall-note identifier, and the TDX guest header its
GPL-2.0 WITH Linux-syscall-note identifier, and the Intel TDX module excerpt
Intel's MIT notice; each keeps its notice. Two
standards are pinned without a copy: one because its licence forbids one
([AMD SEV-SNP](#amd-sev-snp)), the other because its publisher releases it
only to a registered reader under a licence agreement
([GlobalPlatform TEE Client API](#globalplatform-tee-client-api)).

| File | Title | Revision | Implemented by |
|---|---|---|---|
| [NIST.FIPS.197-upd1.pdf](NIST.FIPS.197-upd1.pdf) | Advanced Encryption Standard (AES) | FIPS 197, November 2001, updated May 2023 | `enclave`: `withAEAD` ([aead.go](../../aead.go)), AES-256 under a 32-byte key (`RootKeyBytes`, `kekBytes`) |
| [NIST.SP.800-38D.pdf](NIST.SP.800-38D.pdf) | Recommendation for Block Cipher Modes of Operation: Galois/Counter Mode (GCM) and GMAC | SP 800-38D, November 2007 | `enclave`: `withAEAD`, `sealWithKey`, `openWithKeyInto` ([aead.go](../../aead.go)), 96-bit random nonce and 128-bit tag; `wrapKey`, `unwrapKey` ([keywrap.go](../../keywrap.go)); the §8.3 invocation bound, halved, in `kekMessageLimit` ([hierarchy.go](../../hierarchy.go)) and `softwareProtectLimit` ([provider_software.go](../../provider_software.go)) |
| [rfc5869.txt](rfc5869.txt) | HMAC-based Extract-and-Expand Key Derivation Function (HKDF) | RFC 5869, May 2010 | `enclave`: `deriveWrappingKey` ([hierarchy.go](../../hierarchy.go)), salt and `wrappingKeyInfo`; `deriveProtectKey` ([provider_software.go](../../provider_software.go)), `softwareProtectKeyInfo` |
| [NIST.FIPS.180-4.pdf](NIST.FIPS.180-4.pdf) | Secure Hash Standard (SHS) | FIPS 180-4, August 2015 | `enclave`: SHA-256 as the HKDF hash in `deriveWrappingKey` and `deriveProtectKey` |
| [NIST.FIPS.140-3.pdf](NIST.FIPS.140-3.pdf) | Security Requirements for Cryptographic Modules | FIPS 140-3, March 2019 | `enclave`: sealing uses only approved algorithms and runs under Go's FIPS 140-3 module in strict mode, `make test-fips` ([FIPS 140-3](../sealing/engineering.md#fips-140-3)) |
| [rfc9562.txt](rfc9562.txt) | Universally Unique IDentifiers (UUIDs) | RFC 9562, May 2024 | `armtrustzone`: `parseUUID` and `teecUUID.octets` ([client.go](../../backends/armtrustzone/client.go)), the TA UUID's text form and its network-order octets |
| [linux-uapi-tee.h](linux-uapi-tee.h) | Linux TEE subsystem user API, `include/uapi/linux/tee.h` | linaro-swg/linux tag `optee-4.11.0` (commit `cf6e3218c25183cbc45551e85d0dd531f00fcc3d`), the kernel OP-TEE 4.11.0's `qemu_v8.xml` manifest pins | `armtrustzone`: the ioctl structs and numbers in [tee_linux.go](../../backends/armtrustzone/tee_linux.go), used by [client_linux.go](../../backends/armtrustzone/client_linux.go) |
| (not copied, see [GlobalPlatform TEE Client API](#globalplatform-tee-client-api)) | GlobalPlatform Technology TEE Client API Specification, GPD_SPE_007 | Version 1.0.1, August 2026, as the publisher's specification page states; no sha256 (the file was not downloaded) | `armtrustzone`: the Client API semantics reimplemented over the TEE ioctls: `TEEC_UUID` in `teecUUID`, the `TEEC_Result` values `teecSuccess` and `teecErrorCancel` and the `TEEC_ORIGIN_*` values `OriginAPI` to `OriginTrustedApp` ([client.go](../../backends/armtrustzone/client.go)); `TEEC_InitializeContext` and `TEEC_OpenSession` in `openClient`, `TEEC_InvokeCommand` in `invoke`, `TEEC_CloseSession` and `TEEC_FinalizeContext` in `close` ([client_linux.go](../../backends/armtrustzone/client_linux.go)); the GlobalPlatform capability `teeGenCapGP`, the `TEEC_Operation` parameter types and `TEEC_LOGIN_PUBLIC` ([tee_linux.go](../../backends/armtrustzone/tee_linux.go)); `ErrNotGlobalPlatform` ([errors.go](../../backends/armtrustzone/errors.go)) |
| [linux-uapi-sev-guest.h](linux-uapi-sev-guest.h) | Linux AMD SEV guest driver user API, `include/uapi/linux/sev-guest.h` | Linux tag `v6.18` (commit `7d0a66e4bb9081d75c82ec4957c50034cb0ea449`); sha256 `5d59ad10380e462d92cbb5c1d9d4773e2a0c126e7876db38e8814c9d38a082a5` | `amdsev`: `reportRequest`, `reportResponse` ([detect.go](../../backends/amdsev/detect.go)), `guestRequest` and `SNP_GET_REPORT` ([detect_linux.go](../../backends/amdsev/detect_linux.go)) |
| [linux-uapi-tdx-guest.h](linux-uapi-tdx-guest.h) | Linux Intel TDX guest driver user API, `include/uapi/linux/tdx-guest.h` | Debian package `linux-libc-dev` 6.12.117-1 (Linux 6.12), `/usr/include/linux/tdx-guest.h`; sha256 `89fd9412e07908332bfcc1562b0f96b72d82f24ff1f72dcb3ed6e4ce4952b428` | `inteltdx`: `TDX_CMD_GET_REPORT0` and `struct tdx_report_req` in `reportRequest` ([detect.go](../../backends/inteltdx/detect.go)) and `getReport` ([detect_linux.go](../../backends/inteltdx/detect_linux.go)) |
| [intel-tdx-module-tdreport.h](intel-tdx-module-tdreport.h) | Intel TDX module `TDREPORT_STRUCT`, `REPORTMACSTRUCT`, `TEE_TCB_INFO`, `TDINFO_STRUCT` and the TD `ATTRIBUTES` bits, excerpt of `include/tdx_api_defs.h` (see [Intel TDX module](#intel-tdx-module)) | Intel TDX module source release, tag `TDX_MODULE_2.0.20` (commit `abd4d8ab7e18a345ba33e32335577f550f7b0e83`, 2026-11-12); the source file's sha256 `d42d121c09ffffc1082a7ca765fb5d7727da5d68fcedb950bba35b3f2bd8057f` | `inteltdx`: `reportTypeOffset` and `reportTypeTDX`, read by `checkReportType`, and `attributesOffset` and `attributesDebug`, read by `checkAttributes` ([detect.go](../../backends/inteltdx/detect.go)) |
| (not copied, see [AMD SEV-SNP](#amd-sev-snp)) | SEV Secure Nested Paging Firmware ABI Specification, AMD publication 56860 | Revision 1.58, May 2025; sha256 `771b330961d8aa95892813cee82b782756a2943cebd33a371858c206001b6faf` | `amdsev`: `MSG_REPORT_RSP` and the `ATTESTATION_REPORT` `POLICY` field's `DEBUG` bit in `deviceReport`, `tsmEntryReport` and `checkPolicy` ([detect.go](../../backends/amdsev/detect.go)) |

## Intel TDX module

The intel-tdx backend reads two fields of the 1024-byte TDREPORT that
`TDG.MR.REPORT` returns, as the Intel TDX module defines it in its source
release at tag `TDX_MODULE_2.0.20`, file `include/tdx_api_defs.h`, at
<https://github.com/intel/confidential-computing.tdx.tdx-module>: first
`REPORTMACSTRUCT.REPORTTYPE.TYPE`, then `TDINFO.ATTRIBUTES`. The
structures are packed and little-endian. `report_mac_struct_t` opens with
`report_type`, a `td_report_type_t` whose first byte is `type`, so TYPE is
byte 0 of the TDREPORT; `checkReportType` refuses a report whose TYPE is not
`0x81`, the TDX type (`TDX_REPORT_TYPE`), before `checkAttributes` reads
ATTRIBUTES. `td_report_t` is `report_mac_struct_t`
(256 bytes), `tee_tcb_info_t` (239 bytes), 17 reserved bytes and `td_info_t`
(512 bytes), each size held by a `tdx_static_assert` in the source; so
`TDINFO_STRUCT` starts at byte 512 of the TDREPORT, and its first field,
`attributes`, the TD's 64-bit `ATTRIBUTES`, occupies bytes 512 to 519. In
`td_param_attributes_t`, bit 0 of `ATTRIBUTES` is `debug`. The copy is an
excerpt: the source's licence notice and lines 429-458 and 746-921, verbatim;
a later reader verifies the source file against the sha256 in its row and
the excerpt against those lines. The source is under the MIT licence, which
permits the copy with its notice. Linux's TDX guest driver hands the TDREPORT
to userspace unchanged ([linux-uapi-tdx-guest.h](linux-uapi-tdx-guest.h)).

## AMD SEV-SNP

The amd-sev-snp backend follows the SEV Secure Nested Paging Firmware ABI
Specification at revision 1.58, May 2025: `MSG_REPORT_RSP` carries the
status, the report size and, at offset `20h`, the `ATTESTATION_REPORT`, whose
64-bit `POLICY` at offset `08h` is the guest policy, and the policy's bit 19 is
`DEBUG`. The publisher's file is
<https://www.amd.com/content/dam/amd/en/documents/developer/56860.pdf>; a
later reader verifies a download against the sha256 in its row. Its licence
(the specification agreement at the front of the document) does not let a
reader duplicate any part of it or give it to a third party, so, unlike the
other standards here, it has no copy in this directory.

## GlobalPlatform TEE Client API

The arm-trustzone backend reimplements the GlobalPlatform TEE Client API over
the Linux TEE ioctls rather than linking a C client library: the `TEEC_UUID`
byte order, the `TEEC_Result` codes, the `TEEC_ORIGIN_*` origins, the
`TEEC_Operation` parameter types and the context and session calls, and it
refuses a TEE device that does not report the GlobalPlatform capability. The
index pins the specification's current version, 1.0.1 (GPD_SPE_007, August
2026), which, as its publisher states, incorporates the errata and
clarifications published for version 1.0 (July 2010); the copied Linux TEE
header cites one of those, "GlobalPlatform Client API v1.0c"
([linux-uapi-tee.h](linux-uapi-tee.h)). The publisher's page is
<https://globalplatform.org/specs-library/tee-client-api-specification/>. The
file is released only to a reader who registers contact details and accepts
GlobalPlatform's License Agreement, so this directory has no copy and the row
records no sha256; a reader obtains the file from the publisher and checks it
against the title, version and document reference in the row.
