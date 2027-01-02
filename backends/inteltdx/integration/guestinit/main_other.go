// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build !linux

package main

import (
	"fmt"
	"os"
)

// main refuses: guestinit is the /init of a Linux guest initrd and does
// nothing elsewhere.
func main() {
	fmt.Fprintln(os.Stderr, "guestinit: runs only as /init of the kit's Linux guest")
	os.Exit(2)
}
