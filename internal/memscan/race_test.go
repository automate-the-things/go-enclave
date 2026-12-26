// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build race

package memscan

// raceEnabled reports that the race detector is on. Its instrumentation
// slows code several times over, so a test drops any wall-clock bound it
// would assert and keeps the rest of its checks.
const raceEnabled = true
