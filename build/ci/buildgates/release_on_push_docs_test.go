// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const (
	releaseOnPushFile = ".github/workflows/release-on-push.yml"
	releaseOnPushStep = "Tag head_sha and dispatch the release"
	docsOnlyNotice    = "changes documentation only"
)

// releaseOnPushScript returns the shell script of release-on-push.yml's tag step.
func releaseOnPushScript(t *testing.T) string {
	t.Helper()
	var wf tieredWorkflow
	src := readFile(t, filepath.Join(repoRoot(t), releaseOnPushFile))
	if err := yaml.Unmarshal([]byte(src), &wf); err != nil {
		t.Fatalf("parse %s: %v", releaseOnPushFile, err)
	}
	for _, st := range wf.Jobs["tag"].Steps {
		if st.Name == releaseOnPushStep {
			return st.Run
		}
	}
	t.Fatalf("%s has no step %q in its tag job", releaseOnPushFile, releaseOnPushStep)
	return ""
}

// writeScratch writes one file of a scratch tree, with its directories.
func writeScratch(t *testing.T, dir, name, text string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// TestReleaseOnPushTagsNoDocsOnlyCommit runs the tag step in a scratch
// repository, with a gh that records its arguments, and reads which commits it
// tags. Only a commit whose own diff is all documentation is left untagged;
// where that diff is empty or cannot be read, the commit is tagged.
func TestReleaseOnPushTagsNoDocsOnlyCommit(t *testing.T) {
	requireTool(t, "bash")
	script := releaseOnPushScript(t)

	for _, tc := range []struct {
		name string
		// change edits the tree of the commit under test; nil commits the
		// base tree again with no parent.
		change  func(t *testing.T, dir string)
		wantTag bool
	}{
		{name: "docs only", change: func(t *testing.T, dir string) {
			writeScratch(t, dir, "docs/a.png", "x", 0o600)
			writeScratch(t, dir, "sub/NOTES.md", "x", 0o600)
		}},
		{name: "code", wantTag: true, change: func(t *testing.T, dir string) {
			writeScratch(t, dir, "main.go", "package main // changed\n", 0o600)
		}},
		{name: "docs and code", wantTag: true, change: func(t *testing.T, dir string) {
			writeScratch(t, dir, "docs/a.md", "x", 0o600)
			writeScratch(t, dir, "main.go", "package main // changed\n", 0o600)
		}},
		{name: "code moved into docs", wantTag: true, change: func(t *testing.T, dir string) {
			writeScratch(t, dir, "docs/a.md", "x", 0o600)
			gitIn(t, dir, "mv", "main.go", "docs/main.go")
		}},
		{name: "empty diff", wantTag: true, change: func(*testing.T, string) {}},
		{name: "no parent", wantTag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, bin := t.TempDir(), t.TempDir()
			calls := filepath.Join(bin, "calls")
			writeScratch(t, bin, "gh", "#!/bin/sh\necho \"$*\" >> \"$GH_CALLS\"\n", 0o700)
			gitIn(t, dir, "init", "-q", "-b", "main")
			writeScratch(t, dir, "VERSION", "0.13.0-alpha\n", 0o600)
			writeScratch(t, dir, "main.go", "package main\n", 0o600)
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-q", "-m", "base")
			gitIn(t, dir, "tag", "v0.13.0-alpha")
			if tc.change == nil {
				gitIn(t, dir, "checkout", "-q", "--orphan", "root")
			} else {
				tc.change(t, dir)
				gitIn(t, dir, "add", "-A")
			}
			gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "head")
			head := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", head)

			out, failed := runStepScript(t, script, dir, layerEnv(os.Environ(), map[string]string{
				"HEAD_SHA": head, "GH_REPO": "example/repo", "GH_CALLS": calls,
				"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			}))
			if failed {
				t.Fatalf("the tag step failed:\n%s", out)
			}
			got, err := os.ReadFile(calls)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			tagged := strings.Contains(string(got), "ref=refs/tags/v0.13.1-alpha -f sha="+head)
			dispatched := strings.Contains(string(got), "workflow run release.yml --ref v0.13.1-alpha")
			if tagged != tc.wantTag || dispatched != tc.wantTag {
				t.Errorf("tagged %v, dispatched %v, want both %v; output:\n%s", tagged, dispatched, tc.wantTag, out)
			}
			if !tc.wantTag && len(got) != 0 {
				t.Errorf("gh was called for a commit that gets no tag:\n%s", got)
			}
			if said := strings.Contains(out, "::notice::"+head+" "+docsOnlyNotice); said == tc.wantTag {
				t.Errorf("the documentation-only notice printed: %v, want %v; output:\n%s", said, !tc.wantTag, out)
			}
		})
	}
}
