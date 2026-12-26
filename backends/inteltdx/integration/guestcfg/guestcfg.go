// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

// Package guestcfg is the contract between the Intel TDX kit's host side and
// its guest: the kernel command line parameters the host sets, and the console
// lines the guest prints.
package guestcfg

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The console lines.
const (
	// ExitMarker precedes the in-guest tests' exit status, the init's last
	// line before it powers the guest off.
	ExitMarker = "inteltdx-guest: exit "
	// NeedleMarker precedes the hex needle a guest holds in an enclave.
	NeedleMarker = "inteltdx-needle: "
	// ReleasedLine follows the hold, once the needle's enclave is destroyed.
	ReleasedLine = "inteltdx-needle: released"
)

// The guest modes, the kernel command line's inteltdx.mode.
const (
	// ModeTD is a trust domain with debugging off: the backend confines.
	ModeTD = "td"
	// ModeTDDebug is a trust domain with the DEBUG attribute set: the
	// backend refuses.
	ModeTDDebug = "td-debug"
	// ModePlain is a KVM guest with no confidential-guest object: the
	// backend refuses, and the host scan must find the needle.
	ModePlain = "plain"
)

// DefaultHold is how long a guest holds its needle when inteltdx.hold is unset.
const DefaultHold = 120 * time.Second

// ErrNotKitGuest is returned for a command line without inteltdx.mode: the
// process does not run in a guest the kit booted.
var ErrNotKitGuest = errors.New("guestcfg: no inteltdx.mode on the kernel command line; not a guest booted by scripts/intel-tdx/guest.sh")

// Config is what the host told the guest.
type Config struct {
	// Mode is one of TDModes or ModePlain.
	Mode string
	// Run is the -test.run pattern for the in-guest tests.
	Run string
	// Hold is how long the needle is held.
	Hold time.Duration
}

// DefaultRun is the in-guest test selection for a mode. Only a trust domain
// with debugging off runs conformance and the refusal of a non-root process,
// and holds the needle the host scan must not find; a debuggable trust domain
// runs the refusal, and the plain control runs the refusal and holds the
// needle the host scan must find.
func DefaultRun(mode string) string {
	switch mode {
	case ModeTD:
		return "^TestIntelTdx_Guest(Conformance|NonRootRefusal|HoldNeedle)$"
	case ModeTDDebug:
		return "^TestIntelTdx_GuestRefusal$"
	default:
		return "^TestIntelTdx_Guest(Refusal|HoldNeedle)$"
	}
}

// TDModes lists the trust domains the kit boots: with debugging off, and
// with the DEBUG attribute set. Only the first gives the backend what it
// needs; in the second it refuses, as it does in the plain control.
func TDModes() []string {
	return []string{ModeTD, ModeTDDebug}
}

// ValidMode reports whether m is a mode the kit boots: one of TDModes or
// ModePlain.
func ValidMode(m string) bool {
	return m == ModePlain || slices.Contains(TDModes(), m)
}

// Parse reads a kernel command line (the contents of /proc/cmdline).
func Parse(cmdline string) (Config, error) {
	var c Config
	var haveMode bool
	for _, f := range strings.Fields(cmdline) {
		k, v, _ := strings.Cut(f, "=")
		switch k {
		case "inteltdx.mode":
			c.Mode, haveMode = v, true
		case "inteltdx.run":
			c.Run = v
		case "inteltdx.hold":
			secs, err := strconv.Atoi(v)
			if err != nil || secs <= 0 {
				return Config{}, fmt.Errorf("guestcfg: inteltdx.hold=%q is not a positive number of seconds", v)
			}
			c.Hold = time.Duration(secs) * time.Second
		}
	}
	switch {
	case !haveMode:
		return Config{}, ErrNotKitGuest
	case !ValidMode(c.Mode):
		return Config{}, fmt.Errorf("guestcfg: inteltdx.mode=%q, want one of %s or %s", c.Mode, strings.Join(TDModes(), ", "), ModePlain)
	}
	if c.Run == "" {
		c.Run = DefaultRun(c.Mode)
	}
	if c.Hold == 0 {
		c.Hold = DefaultHold
	}
	return c, nil
}
