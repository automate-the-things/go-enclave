// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

// Command guestinit is /init of the Intel TDX kit's guest initrd. As PID 1 it
// mounts /dev, /proc and /sys, makes /tmp, lifts RLIMIT_MEMLOCK, reads the kernel
// command line (package guestcfg), loads the kit's modules (the tdx_guest driver
// and what it depends on) in order, runs /inteltdx.test as root with the
// selection the command line gives or the mode's default, prints
// `inteltdx-guest: exit <status>` and powers the guest off. If a step before the
// tests fails, or no test passes, it prints why, reports status 2 and powers the
// guest off. Any other process than PID 1 is refused before it does anything.
// The initrd has no C library, so the binary must be static.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jeremyhahn/go-enclave/backends/inteltdx/integration/guestcfg"
)

// moduleInitCompressedFile is finit_module's MODULE_INIT_COMPRESSED_FILE:
// the kernel decompresses the .ko.zst itself.
const moduleInitCompressedFile = 4

func main() {
	os.Exit(start(os.Getpid(), os.Stdout, run, powerOff))
}

// start runs the init and returns its status. It refuses a process that is not
// PID 1: on a machine that is not the kit's guest, the init would mount over
// /dev and power the machine off.
//
// Here and in run a failed print is not handled: there is no second place to
// report it. Its loss cannot pass for success, because the host accepts only an
// exit marker it has read.
func start(pid int, out io.Writer, run func(io.Writer) int, powerOff func()) int {
	if pid != 1 {
		return fail(out, "pid %d is not 1: runs only as /init of the kit's guest", pid)
	}
	status := run(out)
	_, _ = fmt.Fprintf(out, "%s%d\n", guestcfg.ExitMarker, status)
	powerOff()
	return status
}

// powerOff ends the guest. If the reboot call fails, it says so and returns: PID
// 1 then exits, and the kernel panics.
func powerOff() {
	unix.Sync()
	if err := unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF); err != nil {
		fail(os.Stdout, "power off: %v", err)
	}
}

// fail prints why the init fails and returns the status to report.
func fail(out io.Writer, format string, a ...any) int {
	_, _ = fmt.Fprintf(out, "guestinit: "+format+"\n", a...)
	return 2
}

// run does the init's work and returns the status to report.
func run(out io.Writer) int {
	for _, m := range mounts {
		if err := os.MkdirAll(m.dir, 0o750); err != nil {
			return fail(out, "mkdir %s: %v", m.dir, err)
		}
		if err := unix.Mount(m.source, m.dir, m.fstype, 0, ""); err != nil && err != unix.EBUSY {
			return fail(out, "mount %s on %s: %v", m.fstype, m.dir, err)
		}
	}
	// The tests' working and temporary directory, on the initrd's own
	// writable root. The tests run as root; one that drops its credential
	// brings its own directory.
	if err := os.MkdirAll("/tmp", 0o750); err != nil {
		return fail(out, "mkdir /tmp: %v", err)
	}
	lim := unix.Rlimit{Cur: unix.RLIM_INFINITY, Max: unix.RLIM_INFINITY}
	if err := unix.Setrlimit(unix.RLIMIT_MEMLOCK, &lim); err != nil {
		return fail(out, "RLIMIT_MEMLOCK: %v", err)
	}
	cmdline, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return fail(out, "%v", err)
	}
	cfg, err := guestcfg.Parse(string(cmdline))
	if err != nil {
		return fail(out, "%v", err)
	}
	mods, err := modulesInOrder("/modules")
	if err != nil {
		return fail(out, "%v", err)
	}
	if err := loadModules(out, cfg.Mode, mods, loadModule); err != nil {
		return fail(out, "%v", err)
	}
	_, _ = fmt.Fprintf(out, "guestinit: mode %s, %d modules, running %s\n", cfg.Mode, len(mods), cfg.Run)
	return runTests(out, "/inteltdx.test", testArgs(cfg)...)
}

// runTests runs the test binary bin and returns its exit status. It returns 2
// if bin does not start, if a signal ends it, or if it exits 0 and no test
// passed: a test binary whose selection matches nothing, or whose tests all
// skip, exits 0.
func runTests(out io.Writer, bin string, args ...string) int {
	w := &passWatch{out: out}
	// The binary is the initrd's own; its arguments are flag/value pairs from
	// the kernel command line, passed as argv without a shell.
	cmd := exec.CommandContext(context.Background(), bin, args...) //nolint:gosec // fixed binary, argv only
	cmd.Stdout, cmd.Stderr = w, w
	cmd.Env = []string{"PATH=/", "HOME=/tmp", "TMPDIR=/tmp", "GOTRACEBACK=all"}
	cmd.Dir = "/tmp"
	// A process the tests leave behind holds the output pipe open.
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.Exited() {
			return ee.ExitCode()
		}
		return fail(out, "%s: %v", bin, err)
	}
	if !w.passed {
		return fail(out, "%s: exit status 0, but no test passed", bin)
	}
	return 0
}

// passLine opens the line a test binary prints under -test.v for a top-level
// test that passed.
const passLine = "--- PASS: "

// passWatch copies a test binary's output to out and records whether a
// top-level test passed.
type passWatch struct {
	out    io.Writer
	line   []byte // the current line, up to len(passLine) bytes
	passed bool
}

func (w *passWatch) Write(p []byte) (int, error) {
	for _, b := range p {
		switch {
		case b == '\n':
			w.line = w.line[:0]
		case len(w.line) < len(passLine):
			w.line = append(w.line, b)
			w.passed = w.passed || string(w.line) == passLine
		}
	}
	return w.out.Write(p)
}

type mount struct{ source, dir, fstype string }

var mounts = []mount{
	{"devtmpfs", "/dev", "devtmpfs"},
	{"proc", "/proc", "proc"},
	{"sysfs", "/sys", "sysfs"},
}

// loadModules loads mods in order and names the one that fails. The tdx_guest
// driver refuses to load with ENODEV on a machine that is not a trust domain, so
// the plain control, and no other mode, goes on without it.
func loadModules(out io.Writer, mode string, mods []string, load func(string) error) error {
	for _, m := range mods {
		err := load(m)
		if mode == guestcfg.ModePlain && errors.Is(err, unix.ENODEV) {
			_, _ = fmt.Fprintf(out, "guestinit: load %s: %v, as a guest that is no trust domain gives\n", filepath.Base(m), err)
			continue
		}
		if err != nil {
			return fmt.Errorf("load %s: %w", filepath.Base(m), err)
		}
	}
	return nil
}

func loadModule(path string) error {
	f, err := os.Open(path) //nolint:gosec // a file of the kit's initrd
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // opened to read: a failed close loses nothing
	return unix.FinitModule(int(f.Fd()), "", moduleInitCompressedFile)
}

// testArgs are /inteltdx.test's arguments for cfg.
func testArgs(cfg guestcfg.Config) []string {
	return []string{"-test.run", cfg.Run, "-test.v", "-test.count=1", "-test.timeout=" + strconv.Itoa(int(cfg.Hold.Seconds())+1200) + "s"}
}
