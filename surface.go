// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

// blobContractVersion is the version of the sealing envelope as a public
// surface: the bytes docs/sealing/engineering.md#blob-contract-v1 fixes. The
// envelope versions this package reads (sealedVersionV1, sealedVersionV2,
// sealedVersionV3) are all within contract 1. A change to those bytes that an
// earlier release could not open is a new contract, and the golden blobs in
// testdata/golden-blobs hold the releases of this one to it.
const blobContractVersion = 1
