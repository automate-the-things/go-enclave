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
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The console lines.
const (
	// ExitMarker precedes the in-guest tests' exit status, or 2 if the init
	// fails or no test passes. It opens the init's last line before it powers
	// the guest off.
	ExitMarker = "inteltdx-guest: exit "
	// NeedleMarker precedes the hex needle a guest holds in an enclave.
	NeedleMarker = "inteltdx-needle: "
	// ReleasedLine follows the hold. The guest prints it just before it
	// destroys the needle's enclave: a host scan that ends after it proves
	// nothing.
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

// maxHoldSeconds is the longest hold a time.Duration can carry.
const maxHoldSeconds = int64(math.MaxInt64 / time.Second)

// DefaultHold is how long a guest holds its needle when inteltdx.hold is unset.
const DefaultHold = 120 * time.Second

// ErrNotKitGuest is returned for a command line without inteltdx.mode: the
// process does not run in a guest the kit booted.
var ErrNotKitGuest = errors.New("guestcfg: no inteltdx.mode on the kernel command line; not a guest the kit booted")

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

// Parse reads a kernel command line (the contents of /proc/cmdline). An unset
// inteltdx.run is DefaultRun of the mode, and an unset inteltdx.hold
// DefaultHold. It returns ErrNotKitGuest without inteltdx.mode, whatever else
// the line carries, and an error for an unknown mode or a hold that is not a
// positive number of seconds.
func Parse(cmdline string) (Config, error) {
	var c Config
	var haveMode bool
	var holdErr error
	for _, f := range strings.Fields(cmdline) {
		k, v, _ := strings.Cut(f, "=")
		switch k {
		case "inteltdx.mode":
			c.Mode, haveMode = v, true
		case "inteltdx.run":
			c.Run = v
		case "inteltdx.hold":
			secs, err := strconv.ParseInt(v, 10, 64)
			if err != nil || secs <= 0 || secs > maxHoldSeconds {
				holdErr = fmt.Errorf("guestcfg: inteltdx.hold=%q is not a positive number of seconds up to %d", v, maxHoldSeconds)
				continue
			}
			c.Hold = time.Duration(secs) * time.Second
		}
	}
	switch {
	case !haveMode:
		return Config{}, ErrNotKitGuest
	case !ValidMode(c.Mode):
		return Config{}, fmt.Errorf("guestcfg: inteltdx.mode=%q, want one of %s or %s", c.Mode, strings.Join(TDModes(), ", "), ModePlain)
	case holdErr != nil:
		return Config{}, holdErr
	}
	if c.Run == "" {
		c.Run = DefaultRun(c.Mode)
	}
	if c.Hold == 0 {
		c.Hold = DefaultHold
	}
	return c, nil
}
