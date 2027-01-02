# Reference standards

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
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
Intel's MIT notice; each keeps its notice. Semantic Versioning is
redistributed under CC BY 3.0, and the CycloneDX schemas under Apache-2.0, whose text
([LICENSE-Apache-2.0.txt](LICENSE-Apache-2.0.txt)) goes with them. Two
standards are pinned without a copy: one because its licence forbids one
([AMD SEV-SNP](#amd-sev-snp)), the other because its publisher releases it
only to a registered reader under a licence agreement
([GlobalPlatform TEE Client API](#globalplatform-tee-client-api)).

| File | Title | Revision | Implemented by |
|---|---|---|---|
| [NIST.FIPS.197-upd1.pdf](NIST.FIPS.197-upd1.pdf) | Advanced Encryption Standard (AES) | FIPS 197, November 2001, updated May 2023 | `enclave`: `withAEAD` ([aead.go](../../aead.go)), AES-256 under a 32-byte key (`RootKeyBytes`, `kekBytes`) |
| [NIST.SP.800-38D.pdf](NIST.SP.800-38D.pdf) | Recommendation for Block Cipher Modes of Operation: Galois/Counter Mode (GCM) and GMAC | SP 800-38D, November 2007 | `enclave`: `withAEAD`, `sealWithKey`, `openWithKeyInto` ([aead.go](../../aead.go)), 96-bit random nonce and 128-bit tag; `wrapKey`, `unwrapKey` ([keywrap.go](../../keywrap.go)); the §8.3 invocation bound, halved, in `kekMessageLimit` ([hierarchy.go](../../hierarchy.go)) and `softwareProtectLimit` ([provider_software.go](../../provider_software.go)) |
| [rfc5869.txt](rfc5869.txt) | HMAC-based Extract-and-Expand Key Derivation Function (HKDF) | RFC 5869, May 2010 | `enclave`: `deriveWrappingKey` and `deriveWrappingKeyWith` ([hierarchy.go](../../hierarchy.go)), salt and `wrappingKeyInfo`, over the hash the `KEKDerivation` names ([aead.go](../../aead.go)); `deriveProtectKey` ([provider_software.go](../../provider_software.go)), `softwareProtectKeyInfo` |
| [NIST.FIPS.180-4.pdf](NIST.FIPS.180-4.pdf) | Secure Hash Standard (SHS) | FIPS 180-4, August 2015 | `enclave`: SHA-256 as the HKDF hash in `deriveProtectKey` and, by default (`KEKDerivationHKDFSHA256`), in `deriveWrappingKey`; SHA-384 and SHA-512 for `KEKDerivationHKDFSHA384` and `KEKDerivationHKDFSHA512`, chosen with `WithKEKDerivation` ([sealer.go](../../sealer.go)) and mapped to a hash by `KEKDerivation.hash` ([aead.go](../../aead.go)) |
| [NIST.FIPS.140-3.pdf](NIST.FIPS.140-3.pdf) | Security Requirements for Cryptographic Modules | FIPS 140-3, March 2019 | `enclave`: sealing uses only approved algorithms and runs under Go's FIPS 140-3 module in strict mode, `make test-fips` ([FIPS 140-3](../sealing/engineering.md#fips-140-3)) |
| [rfc9562.txt](rfc9562.txt) | Universally Unique IDentifiers (UUIDs) | RFC 9562, May 2024 | `armtrustzone`: `parseUUID` and `teecUUID.octets` ([client.go](../../backends/armtrustzone/client.go)), the TA UUID's text form and its network-order octets |
| [linux-uapi-tee.h](linux-uapi-tee.h) | Linux TEE subsystem user API, `include/uapi/linux/tee.h` | linaro-swg/linux tag `optee-4.11.0` (commit `cf6e3218c25183cbc45551e85d0dd531f00fcc3d`), the kernel OP-TEE 4.11.0's `qemu_v8.xml` manifest pins | `armtrustzone`: the ioctl structs and numbers in [tee_linux.go](../../backends/armtrustzone/tee_linux.go), used by [client_linux.go](../../backends/armtrustzone/client_linux.go) |
| [tfw_vault_ta.h](tfw_vault_ta.h) | trusted-firmware vault trusted application interface, `optee/ta/include/tfw_vault_ta.h` | trusted-firmware tag `v0.5.2-alpha` (commit `895d0871a947b9f553878d32f9faed203f900277`), the first release with the vault TA (the fixture moves to it with its image); sha256 `9e30cb8a0ff8cca0e42adebbf28f06f426d331f84c2c988e34c8d826c852cf43` | `armtrustzone`: `checkInfo` ([backend.go](../../backends/armtrustzone/backend.go)) accepts the `GET_INFO` pair it announces, version 1 with flags 0, and the client drives its `GET_INFO`, `STORE`, `FETCH` and `WIPE` (`vaultCmd*` in [client.go](../../backends/armtrustzone/client.go)); the pinned fixture has no vault TA, so that path has run only against the fake TEE ([vault storage](../backends/architecture.md#arm-trustzone-vault-storage)). The copy keeps its SPDX lines: it is held under AGPL-3.0-or-later or a commercial licence |
| [tfw_ta.h](tfw_ta.h) | trusted-firmware trusted application interface, `optee/ta/include/tfw_ta.h` | trusted-firmware tag `v0.5.2-alpha` (commit `895d0871a947b9f553878d32f9faed203f900277`); sha256 `42aaabaf67717982e9f5fe22e7d5f11fc1ba72bd175b2292a2681bd738475aef` | `armtrustzone`: the UUID, `GET_INFO`, `GET_RANDOM`, `SEAL` and `UNSEAL` ([backend.go](../../backends/armtrustzone/backend.go), [client_linux.go](../../backends/armtrustzone/client_linux.go)); `SEAL` and `UNSEAL` are lines 29 and 31. The copy keeps its SPDX lines: it is held under AGPL-3.0-or-later or a commercial licence |
| (not copied, see [GlobalPlatform TEE Client API](#globalplatform-tee-client-api)) | GlobalPlatform Technology TEE Client API Specification, GPD_SPE_007 | Version 1.0.1, August 2026, as the publisher's specification page states; no sha256 (the file was not downloaded) | `armtrustzone`: the Client API semantics reimplemented over the TEE ioctls: `TEEC_UUID` in `teecUUID`, the `TEEC_Result` values `teecSuccess` and `teecErrorCancel` and the `TEEC_ORIGIN_*` values `OriginAPI` to `OriginTrustedApp` ([client.go](../../backends/armtrustzone/client.go)); `TEEC_InitializeContext` and `TEEC_OpenSession` in `openClient`, `TEEC_InvokeCommand` in `invoke`, `TEEC_CloseSession` and `TEEC_FinalizeContext` in `close` ([client_linux.go](../../backends/armtrustzone/client_linux.go)); the GlobalPlatform capability `teeGenCapGP`, the `TEEC_Operation` parameter types and the login methods, of which `TEEC_LOGIN_PUBLIC` opens the sessions of `Random` and SEAL and `TEEC_LOGIN_GROUP` the vault's ([tee_linux.go](../../backends/armtrustzone/tee_linux.go)); `ErrNotGlobalPlatform` ([errors.go](../../backends/armtrustzone/errors.go)) |
| [linux-uapi-sev-guest.h](linux-uapi-sev-guest.h) | Linux AMD SEV guest driver user API, `include/uapi/linux/sev-guest.h` | Linux tag `v6.18` (commit `7d0a66e4bb9081d75c82ec4957c50034cb0ea449`); sha256 `5d59ad10380e462d92cbb5c1d9d4773e2a0c126e7876db38e8814c9d38a082a5` | `amdsev`: `reportRequest`, `reportResponse` ([detect.go](../../backends/amdsev/detect.go)), `guestRequest` and `SNP_GET_REPORT` ([detect_linux.go](../../backends/amdsev/detect_linux.go)) |
| [linux-uapi-tdx-guest.h](linux-uapi-tdx-guest.h) | Linux Intel TDX guest driver user API, `include/uapi/linux/tdx-guest.h` | Debian package `linux-libc-dev` 6.12.117-1 (Linux 6.12), `/usr/include/linux/tdx-guest.h`; sha256 `89fd9412e07908332bfcc1562b0f96b72d82f24ff1f72dcb3ed6e4ce4952b428` | `inteltdx`: `TDX_CMD_GET_REPORT0` and `struct tdx_report_req` in `reportRequest` ([detect.go](../../backends/inteltdx/detect.go)) and `getReport` ([detect_linux.go](../../backends/inteltdx/detect_linux.go)) |
| [intel-tdx-module-tdreport.h](intel-tdx-module-tdreport.h) | Intel TDX module `TDREPORT_STRUCT`, `REPORTMACSTRUCT`, `TEE_TCB_INFO`, `TDINFO_STRUCT` and the TD `ATTRIBUTES` bits, excerpt of `include/tdx_api_defs.h` (see [Intel TDX module](#intel-tdx-module)) | Intel TDX module source release, tag `TDX_MODULE_2.0.20` (commit `abd4d8ab7e18a345ba33e32335577f550f7b0e83`, 2026-11-12); the source file's sha256 `d42d121c09ffffc1082a7ca765fb5d7727da5d68fcedb950bba35b3f2bd8057f` | `inteltdx`: `reportTypeOffset` and `reportTypeTDX`, read by `checkReportType`, and `attributesOffset` and `attributesDebug`, read by `checkAttributes` ([detect.go](../../backends/inteltdx/detect.go)) |
| (not copied, see [AMD SEV-SNP](#amd-sev-snp)) | SEV Secure Nested Paging Firmware ABI Specification, AMD publication 56860 | Revision 1.58, May 2025; sha256 `771b330961d8aa95892813cee82b782756a2943cebd33a371858c206001b6faf` | `amdsev`: `MSG_REPORT_RSP` and the `ATTESTATION_REPORT` `POLICY` field's `DEBUG` bit in `deviceReport`, `tsmEntryReport` and `checkPolicy` ([detect.go](../../backends/amdsev/detect.go)) |
| [TCG_TPM2_r1p59_Part1_Architecture_pub.pdf](TCG_TPM2_r1p59_Part1_Architecture_pub.pdf) | Trusted Platform Module Library, Part 1: Architecture | Family 2.0, Level 00, Revision 01.59, November 2019 (see [TCG TPM 2.0](#tcg-tpm-20)); sha256 `18e393ef8f61d4c5deebb578cc4220b025fdaff2c28a7e3264f16e37796c3d9b` | `tpm`: the salted, parameter-encrypted session in `startSession` ([protector.go](../../backends/tpm/protector.go)) and the `KDFa` and CFB parameter encryption it relies on |
| [TCG_TPM2_r1p59_Part2_Structures_pub.pdf](TCG_TPM2_r1p59_Part2_Structures_pub.pdf) | Trusted Platform Module Library, Part 2: Structures | Family 2.0, Level 00, Revision 01.59, November 2019; sha256 `95b27445c8a3302bffaf0eed0e729f228698d0296a91161f51320fbe4d7c5121` | `tpm`: `TPMT_PUBLIC` in `parentTemplate`, `storageTemplate` ([blob.go](../../backends/tpm/blob.go)); the format-one response codes the error mapping reads |
| [TCG_TPM2_r1p59_Part3_Commands_pub.pdf](TCG_TPM2_r1p59_Part3_Commands_pub.pdf) | Trusted Platform Module Library, Part 3: Commands | Family 2.0, Level 00, Revision 01.59, November 2019; sha256 `d2e5e7187574d383b00ff966c33b30a96e3f5165cbfae20a4d094e5794f3b9bb` | `tpm`: `TPM2_Create` in `create` and `TPM2_Unseal` in `unseal` ([unseal.go](../../backends/tpm/unseal.go)), marshaled by the provider; `TPM2_CreatePrimary`, `TPM2_StartAuthSession`, `TPM2_Load`, `TPM2_FlushContext` in `createPrimary`, `startSession`, `load`, `flush` ([protector.go](../../backends/tpm/protector.go)); `TPM2_GetCapability` with `TPM_CAP_HANDLES`, following `moreData`, in `listType`, called by `handles` to list the transient objects and loaded sessions for handle recovery ([recover.go](../../backends/tpm/recover.go)) |
| [TCG_EK_Credential_Profile_for_TPM_Family_2_0_Level_0_Version_2_7_Pub.pdf](TCG_EK_Credential_Profile_for_TPM_Family_2_0_Level_0_Version_2_7_Pub.pdf) | TCG EK Credential Profile for TPM Family 2.0; Level 0 | Version 2.7, March 16, 2026 (see [TCG TPM 2.0](#tcg-tpm-20)); sha256 `b021106be50d5f391064ef702ca5f98249b614a90f2672931f45b79b2f441c2f` | `tpm`: the parent's template in `parentTemplate` and `storageTemplate` ([blob.go](../../backends/tpm/blob.go)), §5.3.4 Template L-2: ECC NIST P256 (Storage), except that `userWithAuth` and `noDA` are set, `adminWithPolicy` is clear, `authPolicy` is empty and `unique.x` is set from the label ([TPM parent](../sealing/architecture.md#tpm-parent)) |
| [semver-2.0.0.md](semver-2.0.0.md) | Semantic Versioning 2.0.0 | 2.0.0, file `semver.md` at tag `v2.0.0` of <https://github.com/semver/semver>; sha256 `d2b702f9e767ef75a4e0665675903a454000884b6d2171f97c1c380fef5e708a` | The version of every public surface ([public-surface-stability](../public-surface-stability/api.md#versions)): the root module's tags and each backend module's path-prefixed tags; `VERSION_RE` ([lib.sh](../../scripts/lib.sh)) and the release scripts that cut them; the exported-API diff that classes a change as compatible or incompatible (`build/ci/buildgates/public_surface_apidiff_test.go`) |
| [bom-1.6.schema.json](bom-1.6.schema.json) | CycloneDX Bill of Materials Standard, JSON format (ECMA-424, 1st edition) | CycloneDX 1.6, file `schema/bom-1.6.schema.json` at tag `1.6` (commit `55343ba19dee1785acf1ce9191540d5fd7b590db`) of <https://github.com/CycloneDX/specification>; sha256 `3e92dddbc30cf7f6a02b80f0942b1a4cfd4fb1c26f1dfc4310afa9d613cafb93` (see [CycloneDX](#cyclonedx)) | The SBOMs `make sbom` writes, one per Go module, by the pinned `cyclonedx-gomod` with `-output-version 1.6` ([sbom.sh](../../scripts/sbom.sh)); `make sbom-bundle` refuses a file whose `bomFormat` and `specVersion` are not `CycloneDX` and `1.6` ([sbom-bundle.sh](../../scripts/sbom-bundle.sh)); `make licence-check` reads each component's `name`, `version`, `scope` and `licenses` ([licence-check.sh](../../scripts/licence-check.sh)) |
| [spdx.schema.json](spdx.schema.json) | CycloneDX SPDX licence ID enumeration, referenced by the BOM schema's `license.id` | CycloneDX 1.6, file `schema/spdx.schema.json` at the same tag; sha256 `baa9d3bd1ed57b6751b0887edead6b5063ff53ff7429cf85d476c6c94af0166e` | The identifiers [licence-allowlist](../licence-allowlist) names and [licence-check.sh](../../scripts/licence-check.sh) matches |
| [jsf-0.82.schema.json](jsf-0.82.schema.json) | JSON Signature Format (JSF), referenced by the BOM schema's `signature` | JSF 0.82, file `schema/jsf-0.82.schema.json` at the same tag; sha256 `8bae002c25e723db7ee1f26afde680ae1a2b1a8f6b4b4b0fd65dc3becb090aae` | Copied so the BOM schema's references resolve; the SBOMs are not signed yet |

## CycloneDX

`make sbom` writes CycloneDX 1.6 JSON, the version ECMA-424 1st edition
standardises, and the version `cyclonedx-gomod` emits by default; the script
names it with `-output-version 1.6`, so a generator upgrade cannot move it
silently. The copies are the JSON schema of that version, the normative form
of its JSON format, and the two schemas it references, unaltered from the
CycloneDX specification repository at tag `1.6`. They are licensed under the
Apache License 2.0, the licence of that repository, which permits the copies.
Section 4(a) of that licence asks that a copy of it go with them:
[LICENSE-Apache-2.0.txt](LICENSE-Apache-2.0.txt) is the licence text,
unaltered from <https://www.apache.org/licenses/LICENSE-2.0.txt> (sha256
`cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30`).

## Semantic Versioning

The copy is the publisher's file, unaltered. It is licensed under Creative
Commons Attribution 3.0 (CC BY 3.0), as its closing section states, which
permits the copy with that attribution.

## TCG TPM 2.0

The TPM provider follows the TPM 2.0 Library at revision 01.59. The provider
builds on `github.com/google/go-tpm` v0.9.8 (`backends/tpm/go.mod`), whose
`tpm2` package defines no command code after `TPM_CC_ACT_SetTimeout`
(0x00000198) and none that revision 1.83 adds, and every command the provider
sends is defined at 01.59.

The copies are the publisher's files, as published at
<https://trustedcomputinggroup.org/resource/tpm-library-specification/>,
renamed to drop the download suffix; a later reader verifies each against the
sha256 in its row. Their licence (each document's "Licenses and Notices",
page ii) grants the rights to reproduce, distribute, display and perform the
specification for the purpose of developing products based on it, which is
the purpose of these copies.

The parent's template is the storage template of the EK credential profile,
§5.3.4 Template L-2: ECC NIST P256 (Storage), at the profile's latest
version, 2.7, which this index pins. The copy is
the publisher's file from
<https://trustedcomputinggroup.org/resources/documents/http-trustedcomputinggroup-org-wp-content-uploads-tcg-ek-credential-profile>,
renamed to drop the download suffix. Its licence (page ii, "Disclaimers,
Notices, and License Terms") permits a copy for examining or implementing TCG
specifications, distributed with its disclaimers; the file is unaltered and
carries them.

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
