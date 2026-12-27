// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0

package buildgates

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// requireTool returns the path of the tool name on PATH. A gate that cannot
// run its tool has checked nothing, so a missing tool fails the test.
func requireTool(t testing.TB, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("this test needs %s: %v", name, err)
	}
	return path
}

// fatalRecorder stands in for a test so that a Fatalf can be observed. Fatalf
// panics with the recorder, which stops the caller as a real one would.
type fatalRecorder struct {
	testing.TB
	fatal string
}

func (r *fatalRecorder) Helper() {}
func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	panic(r)
}

// TestRequireTool pins both answers: the path of a tool that is on PATH, and
// a failure that names the one that is not.
func TestRequireTool(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const tool = "a-gate-tool"

	r := &fatalRecorder{TB: t}
	func() {
		defer func() {
			if p := recover(); p != nil && p != any(r) {
				panic(p)
			}
		}()
		requireTool(r, tool)
	}()
	if !strings.Contains(r.fatal, tool) || !strings.Contains(r.fatal, exec.ErrNotFound.Error()) {
		t.Errorf("a missing tool failed with %q; want a failure that names %s and says it was not found", r.fatal, tool)
	}

	want := dir + "/" + tool
	writeExecutable(t, want, []byte("#!/bin/sh\n"))
	if got := requireTool(t, tool); got != want {
		t.Errorf("requireTool(%q) = %q, want %q", tool, got, want)
	}
}
