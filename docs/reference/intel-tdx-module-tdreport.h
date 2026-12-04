// Copyright (C) 2023 Intel Corporation
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"),
// to deal in the Software without restriction, including without limitation
// the rights to use, copy, modify, merge, publish, distribute, sublicense,
// and/or sell copies of the Software, and to permit persons to whom
// the Software is furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included
// in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS
// OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.  IN NO EVENT SHALL
// THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES
// OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,
// ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE
// OR OTHER DEALINGS IN THE SOFTWARE.
//
// SPDX-License-Identifier: MIT
//
// Excerpt, verbatim, from include/tdx_api_defs.h of the Intel TDX module
// source release, tag TDX_MODULE_2.0.20 (commit
// abd4d8ab7e18a345ba33e32335577f550f7b0e83, 2026-11-12), at
// https://github.com/intel/confidential-computing.tdx.tdx-module.
// Lines 429-458 and 746-921 of that file; nothing else is changed. The structs
// are packed (#pragma pack(1) and PACKED) and the TDX module is x86, so every
// multi-byte field is little-endian.

/* ---- lines 429-458 ---- */
/**
 * @struct td_param_attributes_t
 *
 * @brief TD attributes.
 *
 * The value set in this field must comply with ATTRIBUTES_FIXED0 and ATTRIBUTES_FIXED1 enumerated by TDSYSINFO
 */
typedef union td_param_attributes_s {
    struct
    {
        uint64_t debug           : 1;   // Bit 0
        uint64_t reserved_tud    : 3;   // Bits 3:1
        uint64_t tup             : 2;   // Bits 5:4
        uint64_t pmt_prof        : 1;   // Bits 6
        uint64_t reserved_tup2   : 9;   // Bits 15:7
        uint64_t icssd           : 1;   // Bit 16
        uint64_t servtdext       : 1;   // Bit 17
        uint64_t reserved_p      : 5;   // Bits 22:18
        uint64_t reserved_n      : 4;   // Bits 26:23
        uint64_t lass            : 1;   // Bit 27
        uint64_t sept_ve_disable : 1;   // Bit 28 - disable #VE on pending page access
        uint64_t migratable      : 1;   // Bit 29
        uint64_t pks             : 1;   // Bit 30
        uint64_t kl              : 1;   // Bit 31
        uint64_t reserved_other  : 30;  // Bits 62:32
        uint64_t tpa             : 1;   // Bit 62
        uint64_t perfmon         : 1;   // Bit 63
    };
    uint64_t raw;
} td_param_attributes_t;

/* ---- lines 746-921 ---- */
#define TDX_REPORT_TYPE                   0x81
#define TDX_REPORT_SUBTYPE                0
#define TDX_REPORT_VERSION_NO_SERVTDS     0
#define TDX_REPORT_VERSION_WITH_SERVTDS   1
#define TDX_REPORT_VERSION_WITH_UUID_VMID 3

/**
 * @struct td_report_type_s
 *
 * @brief REPORTTYPE indicates the reported Trusted Execution Environment (TEE) type, sub-type and version.
 */
typedef union PACKED td_report_type_s
{
    struct
    {
        /**
         * Trusted Execution Environment (TEE) Type:
         *      0x00:   SGX
         *      0x7F-0x01:  Reserved (TEE implemented by CPU)
         *      0x80:   Reserved (TEE implemented by SEAM module)
         *      0x81:   TDX
         *      0xFF-0x82:  Reserved (TEE implemented by SEAM module)
         *
         */
        uint8_t type;
        uint8_t subtype; /**< TYPE-specific subtype */
        uint8_t version; /**< TYPE-specific version. */
        uint8_t reserved; /**< Reserved - must be 0 - checked by SEAMOPS  */
    };
    uint32_t raw;
} td_report_type_t;
tdx_static_assert(sizeof(td_report_type_t) == 4, td_report_type_t);


#define CPUSVN_SIZE                       16 /**< CPUSVN is a 16B Security Version Number of the CPU. */
#define SIZE_OF_REPORTDATA_IN_BYTES       64
#define SIZE_OF_REPORTMAC_STRUCT_IN_BYTES 256

/**
 * @struct report_mac_struct_s
 *
 * @brief REPORTMACSTRUCT is common to all TEEs (SGX and TDX).
 */
typedef struct PACKED report_mac_struct_s
{
    td_report_type_t  report_type; /**< Type Header Structure */
    uint8_t           reserved_0[12]; /**< Must be 0 */
    uint8_t           cpusvn[CPUSVN_SIZE]; /**< CPU SVN */
    /**
     * SHA384 of TEETCBINFO for TEEs implemented using a SEAM
     */
    uint64_t          tee_tcb_info_hash[SIZE_OF_SHA384_HASH_IN_QWORDS];
    /**
     * SHA384 of TEEINFO, which is a TEE-specific info structure (TDINFO or SGXINFO), or 0 if no TEE is represented
     */
    uint64_t          tee_info_hash[SIZE_OF_SHA384_HASH_IN_QWORDS];
    /**
     * A set of data used for communication between the caller and the target.
     */
    uint8_t           report_data[SIZE_OF_REPORTDATA_IN_BYTES];
    uint8_t           reserved_1[32];
    uint64_t          mac[SIZE_OF_SHA256_HASH_IN_QWORDS]; /**< The MAC over the REPORTMACSTRUCT with model-specific MAC */
} report_mac_struct_t;
tdx_static_assert(sizeof(report_mac_struct_t) == SIZE_OF_REPORTMAC_STRUCT_IN_BYTES, report_mac_struct_t);


#define SIZE_OF_TEE_TCB_SVN_IN_BYTES         16
#define SIZE_OF_TEE_TCB_INFO_STRUCT_IN_BYTES 239
#define SIZE_OF_TEE_TCB_SVN_STRUCT_IN_BYTES 16

/**
 * @struct tee_tcb_svn_t
 *
 * @brief
 */
typedef struct PACKED tee_tcb_svn_s
{
    uint8_t        tdx_module_svn_minor;
    uint8_t        tdx_module_svn_major;
    uint8_t        seam_last_patch_svn;
    uint8_t        reserved[13];
} tee_tcb_svn_t;
tdx_static_assert(sizeof(tee_tcb_svn_t) == SIZE_OF_TEE_TCB_SVN_STRUCT_IN_BYTES, tee_tcb_svn_t);

/**
 * @struct tee_tcb_info_t
 *
 * @brief
 */
typedef struct PACKED tee_tcb_info_s
{
    /**
     * Indicates TEE_TCB_INFO fields which are valid.
     * - 1 in the i-th significant bit reflects that the field starting at offset (8 * i)
     * - 0 in the i-th significant bit reflects that either no field starts at offset (8 * i)
     *   or that field is not populated and is set to zero.
     */
    uint64_t       valid;
    uint8_t        tee_tcb_svn[SIZE_OF_TEE_TCB_SVN_IN_BYTES];  /**< TEE_TCB_SVN Array */
    measurement_t  mr_seam;  /**< Measurement of the SEAM module */
    /**
     * Measurement of SEAM module signer if non-intel SEAM module was loaded
     */
    measurement_t  mr_signer_seam;
    uint64_t       attributes;  /**< Additional configuration ATTRIBUTES if non-intel SEAM module was loaded */
    uint8_t        tee_tcb_svn2[SIZE_OF_TEE_TCB_SVN_IN_BYTES];
    uint8_t        reserved[95];  /**< Must be 0 */
} tee_tcb_info_t;
tdx_static_assert(sizeof(tee_tcb_info_t) == SIZE_OF_TEE_TCB_INFO_STRUCT_IN_BYTES, tee_tcb_info_t);


#define NUM_OF_RTMRS                    4
#define SIZE_OF_TD_INFO_STRUCT_IN_BYTES 512

#define SERVTD_HASH_VALID_BIT 0x0
#define TD_UUID_VALID_BIT     0x8
#define VMID_VALID_BIT        0x9

/**
 * @struct td_info_s
 *
 * @brief TDINFO_STRUCT is the TDX-specific TEEINFO part of TDGMRREPORT.
 *
 * It contains the measurements and initial configuration of the TD that was locked at initialization,
 * and a set of measurement registers that are run-time extendible.
 * These values are copied from the TDCS by the TDGMRREPORT function.
 */
typedef struct PACKED td_info_s
{
    uint64_t       attributes; /**< TD’s ATTRIBUTES */
    uint64_t       xfam; /**< TD’s XFAM**/
    measurement_t  mr_td; /**< Measurement of the initial contents of the TD */
    /**
     * 48 Software defined ID for additional configuration for the software in the TD
     */
    measurement_t  mr_config_id;
    measurement_t  mr_owner; /**< Software defined ID for TD’s owner */
    /**
     * Software defined ID for owner-defined configuration of the guest TD,
     * e.g., specific to the workload rather than the runtime or OS.
     */
    measurement_t  mr_owner_config;
    measurement_t  rtmr[NUM_OF_RTMRS]; /**<  Array of NUM_RTMRS runtime extendable measurement registers */

    measurement_t  servtd_hash;
    uint256_t      tdid256;
    uint8_t        reserved0[24];
    uint8_t        vmid;
    uint8_t        reserved1[3];
    uint32_t       valid;
} td_info_t;
tdx_static_assert(sizeof(td_info_t) == SIZE_OF_TD_INFO_STRUCT_IN_BYTES, td_info_t);


#define SIZE_OF_TD_REPORT_STRUCT_IN_BYTES 1024

/**
 * @struct td_report_t
 *
 * @brief TDREPORT_STRUCT is the output of the TDGMRREPORT function.
 *
 * If is composed of a generic MAC structure, a SEAMINFO structure and
 * a TDX-specific TEE info structure.
 */
typedef struct PACKED td_report_s
{
    report_mac_struct_t  report_mac_struct; /**< REPORTMACSTRUCT for the TDGMRREPORT */
    /**
     * Additional attestable elements in the TD’s TCB not reflected in the REPORTMACSTRUCT.CPUSVN.
     * Includes the SEAM measurements.
     */
    tee_tcb_info_t       tee_tcb_info;
    uint8_t              reserved[17];
    td_info_t            td_info; /**< TD’s attestable properties */
} td_report_t;
tdx_static_assert(sizeof(td_report_t) == SIZE_OF_TD_REPORT_STRUCT_IN_BYTES, td_report_t);
