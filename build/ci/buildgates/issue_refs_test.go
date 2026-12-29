// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// shippedSourceDirs are the published places the gate must have read: the root
// package, the conformance suites and every backend module.
var shippedSourceDirs = append([]string{".", "providertest/", "backendtest/"}, registrationBackendDirs...)

// isShippedSource reports whether name, a slash-separated path from the
// repository root, is a Go file that ships in a module of this repository: any
// non-test file outside the build, test and script trees.
func isShippedSource(name string) bool {
	if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
		return false
	}
	for _, dir := range []string{"build/", "test/", "scripts/"} {
		if strings.HasPrefix(name, dir) {
			return false
		}
	}
	return true
}

// inShippedDir reports whether name lies in dir, an entry of
// shippedSourceDirs. "." holds only the root package's own files; any other
// entry holds its whole tree.
func inShippedDir(name, dir string) bool {
	if dir == "." {
		return !strings.Contains(name, "/")
	}
	return strings.HasPrefix(name, dir)
}

// issueRefPattern matches a tracker citation: a bare "#123" (not "PKCS#11"),
// "go-enclave#123", or an issue/pull URL path.
var issueRefPattern = regexp.MustCompile(`(^|[^\w#])#[0-9]+\b|go-enclave#[0-9]+|/(issues|pulls?)/[0-9]+`)

// issueRefsIn returns "text (line N)" for every comment line in src that cites
// the issue tracker.
func issueRefsIn(t *testing.T, name string, src []byte) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	var hits []string
	for _, group := range f.Comments {
		for _, c := range group.List {
			for i, line := range strings.Split(c.Text, "\n") {
				if issueRefPattern.MatchString(line) {
					pos := fset.Position(c.Slash)
					hits = append(hits, strings.TrimSpace(line)+" (line "+strconv.Itoa(pos.Line+i)+")")
				}
			}
		}
	}
	return hits
}

// TestShippedSourceCitesNoIssues pins that comments in the tracked Go files
// isShippedSource accepts carry no issue or pull-request references: history
// belongs in commits and CHANGELOG.md, rationale in docs/.
func TestShippedSourceCitesNoIssues(t *testing.T) {
	root := repoRoot(t)
	files, err := trackedFiles(root)
	if err != nil {
		t.Fatalf("list tracked files: %v", err)
	}
	read := map[string]int{}
	for _, name := range files {
		if !isShippedSource(name) {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, hit := range issueRefsIn(t, name, src) {
			t.Errorf("%s cites the issue tracker in a comment: %s", name, hit)
		}
		for _, dir := range shippedSourceDirs {
			if inShippedDir(name, dir) {
				read[dir]++
			}
		}
	}
	for _, dir := range shippedSourceDirs {
		if read[dir] == 0 {
			t.Errorf("no shipped Go file read from %s; the gate did not check it", dir)
		}
	}
}

// TestIsShippedSource pins which files the gate reads.
func TestIsShippedSource(t *testing.T) {
	for name, want := range map[string]bool{
		"enclave.go":                     true,
		"providertest/doc.go":            true,
		"backendtest/doc.go":             true,
		"backends/tpm/doc.go":            true,
		"backends/new/sub/pkg.go":        true,
		"internal/memscan/memscan.go":    true,
		"enclave_test.go":                false,
		"backends/tpm/protector_test.go": false,
		"build/ci/tool.go":               false,
		"test/integration/helper.go":     false,
		"scripts/tool.go":                false,
		"backends/tpm/README.md":         false,
	} {
		if got := isShippedSource(name); got != want {
			t.Errorf("isShippedSource(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestIssueRefPattern pins what counts as a citation.
func TestIssueRefPattern(t *testing.T) {
	cites := []string{
		"see #83", "(#102)", "#7 at line start", "go-enclave#12",
		"https://git.example.com/o/go-enclave/issues/5", "/pulls/66", "/pull/9",
	}
	for _, s := range cites {
		if !issueRefPattern.MatchString(s) {
			t.Errorf("%q should count as an issue citation", s)
		}
	}
	plain := []string{"PKCS#11 token", "C# code", "a ## heading", "x#1y", "no reference here"}
	for _, s := range plain {
		if issueRefPattern.MatchString(s) {
			t.Errorf("%q should not count as an issue citation", s)
		}
	}
}
