// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxWorkflowBytes is GitHub's limit on one workflow file, 500 KB. GitHub
// starts no job from a larger file.
const maxWorkflowBytes = 500 * 1024

// workflowSizeViolations names every file directly under dir that ends .yml or
// .yaml and is larger than maxWorkflowBytes. It fails when it finds no
// workflow at all.
func workflowSizeViolations(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var bad []string
	checked := 0
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); e.IsDir() || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		fi, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		checked++
		if fi.Size() > maxWorkflowBytes {
			bad = append(bad, fmt.Sprintf("%s is %d bytes; GitHub's limit for a workflow file is %d", e.Name(), fi.Size(), maxWorkflowBytes))
		}
	}
	if checked == 0 {
		return nil, fmt.Errorf("no workflow file in %s", dir)
	}
	return bad, nil
}

func TestWorkflowFilesFitGitHubLimit(t *testing.T) {
	bad, err := workflowSizeViolations(filepath.Join(repoRoot(t), ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s; move version history from its header to its CHANGELOG file", b)
	}
}

func TestWorkflowSizeCheckCatchesALargeFile(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		size       int
		want       string
	}{
		{"yml at the limit", "a.yml", 512000, ""},
		{"yml one byte over", "a.yml", 512001, "a.yml is 512001 bytes; GitHub's limit for a workflow file is 512000"},
		{"yaml at the limit", "a.yaml", 512000, ""},
		{"yaml one byte over", "a.yaml", 512001, "a.yaml is 512001 bytes; GitHub's limit for a workflow file is 512000"},
		{"a changelog has no limit", "CHANGELOG-a.md", 512001, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, size := range map[string]int{"small.yml": 1, tc.file: tc.size} {
				if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			bad, err := workflowSizeViolations(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(bad, "\n"); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := workflowSizeViolations(t.TempDir()); err == nil {
		t.Error("a directory with no workflow passes")
	}
}
