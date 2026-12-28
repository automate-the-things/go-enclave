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
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const (
	releaseOnPushFile = ".github/workflows/release-on-push.yml"
	releaseOnPushStep = "Tag head_sha and dispatch the release"
	docsPushNotice    = "::notice::CI run 42 found that the push changes documentation only"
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

// TestReleaseOnPushStartsFromAGreenPush pins the tag job's condition: only a CI
// run of a push that succeeded reaches the tag step.
func TestReleaseOnPushStartsFromAGreenPush(t *testing.T) {
	var wf tieredWorkflow
	src := readFile(t, filepath.Join(repoRoot(t), releaseOnPushFile))
	if err := yaml.Unmarshal([]byte(src), &wf); err != nil {
		t.Fatalf("parse %s: %v", releaseOnPushFile, err)
	}
	const want = "github.server_url == 'https://github.com'" +
		" && github.event.workflow_run.conclusion == 'success'" +
		" && github.event.workflow_run.event == 'push'"
	got, _ := wf.Jobs["tag"].If.(string)
	if strings.Join(strings.Fields(got), " ") != want {
		t.Errorf("%s: the tag job runs if %q, want %q", releaseOnPushFile, got, want)
	}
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

// fakeGH records its arguments in $GH_CALLS. For the job list it prints
// $GH_JOBS/1, and $GH_JOBS/2 as well when it is asked for every page; it fails
// when there is no first page, as gh does on a reply that is not 200.
const fakeGH = `#!/bin/sh
case "$*" in
*"repos/example/repo/actions/runs/42/jobs"*)
	cat "$GH_JOBS/1" || exit 1
	case "$*" in *--paginate*) if [ -e "$GH_JOBS/2" ]; then cat "$GH_JOBS/2"; fi ;; esac
	exit 0 ;;
esac
echo "$*" >> "$GH_CALLS"
`

// TestReleaseOnPushReadsTheRunsJobs runs the tag step in a scratch repository,
// with a gh that serves a job list and records every other call. The push is
// tagged unless the CI run's preflight job marked it as documentation only,
// whatever its head commit changes and whichever jobs the run skipped.
func TestReleaseOnPushReadsTheRunsJobs(t *testing.T) {
	requireTool(t, "bash")
	requireTool(t, "jq")
	script := releaseOnPushScript(t)

	// page is a page of the job list with the preflight job, whose marker step
	// has the given conclusion (JSON), and the unit test job.
	page := func(marker, unit string) string {
		return `{"total_count":101,"jobs":[{"name":"Unit tests [runtimesecret]","conclusion":"` + unit + `","steps":[]},` +
			`{"name":"Preflight [changed files, schedule guard, architecture gates]","conclusion":"success","steps":[` +
			`{"name":"Is every changed file docs or markdown?","conclusion":"success"},` +
			`{"name":"Documentation-only push","conclusion":` + marker + `}]}]}`
	}
	const (
		ran, skipped = `"success"`, `"skipped"`
		other        = `{"total_count":101,"jobs":[{"name":"CI Gate","conclusion":"success","steps":[{"name":"Documentation-only push","conclusion":"skipped"}]}]}`
		noStep       = `{"total_count":1,"jobs":[{"name":"Preflight [changed files, schedule guard, architecture gates]","conclusion":"success","steps":[]}]}`
	)
	code := func(t *testing.T, dir string) { writeScratch(t, dir, "main.go", "package main // changed\n", 0o600) }
	docs := func(t *testing.T, dir string) { writeScratch(t, dir, "docs/a.md", "x", 0o600) }
	empty := func(*testing.T, string) {}

	for _, tc := range []struct {
		name string
		// commits are the commits of the push, each an edit of the tree.
		commits []func(t *testing.T, dir string)
		// pages are the pages of the job list; none is a list that cannot be read.
		pages []string
		// want is "tag", "notice" or the text of the error.
		want string
	}{
		{"code", []func(*testing.T, string){code}, []string{page(skipped, "success")}, "tag"},
		{"code the merge queue proved", []func(*testing.T, string){code}, []string{page(skipped, "skipped")}, "tag"},
		{"code then docs", []func(*testing.T, string){code, docs}, []string{page(skipped, "success")}, "tag"},
		{"docs", []func(*testing.T, string){docs}, []string{page(ran, "skipped")}, "notice"},
		{"docs then an empty commit", []func(*testing.T, string){docs, empty}, []string{page(ran, "skipped")}, "notice"},
		{"the job is on the second page", []func(*testing.T, string){code}, []string{other, page(skipped, "success")}, "tag"},
		{"docs, the job on the second page", []func(*testing.T, string){docs}, []string{other, page(ran, "skipped")}, "notice"},
		{"the jobs cannot be read", []func(*testing.T, string){code}, nil, "could not read the jobs of CI run 42"},
		{"the reply is no job list", []func(*testing.T, string){code}, []string{`{"message":"x"}`}, "the job list of CI run 42 is not one"},
		{"the job is not in the list", []func(*testing.T, string){code}, []string{other}, "lists no job"},
		{"the step is not in the job", []func(*testing.T, string){code}, []string{noStep}, "has no step"},
		{"the step failed", []func(*testing.T, string){code}, []string{page(`"failure"`, "success")}, "ended 'failure', not success or skipped"},
		{"the step has no conclusion", []func(*testing.T, string){code}, []string{page("null", "success")}, "ended 'none', not success or skipped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, bin, jobs := t.TempDir(), t.TempDir(), t.TempDir()
			calls := filepath.Join(bin, "calls")
			writeScratch(t, bin, "gh", fakeGH, 0o700)
			for i, p := range tc.pages {
				writeScratch(t, jobs, strconv.Itoa(i+1), p, 0o600)
			}
			gitIn(t, dir, "init", "-q", "-b", "main")
			writeScratch(t, dir, "VERSION", "0.13.0-alpha\n", 0o600)
			writeScratch(t, dir, "main.go", "package main\n", 0o600)
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-q", "-m", "base")
			gitIn(t, dir, "tag", "v0.13.0-alpha")
			for _, change := range tc.commits {
				change(t, dir)
				gitIn(t, dir, "add", "-A")
				gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "change")
			}
			head := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", head)

			out, failed := runStepScript(t, script, dir, layerEnv(os.Environ(), map[string]string{
				"HEAD_SHA": head, "RUN_ID": "42", "GH_REPO": "example/repo", "GH_CALLS": calls, "GH_JOBS": jobs,
				"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			}))
			got, err := os.ReadFile(calls)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			wantTag, wantNotice := tc.want == "tag", tc.want == "notice"
			if wantFail := !wantTag && !wantNotice; failed != wantFail || wantFail && !strings.Contains(out, tc.want) {
				t.Errorf("the tag step failed: %v, want %v (%s); output:\n%s", failed, wantFail, tc.want, out)
			}
			tagged := strings.Contains(string(got), "ref=refs/tags/v0.13.1-alpha -f sha="+head)
			dispatched := strings.Contains(string(got), "workflow run release.yml --ref v0.13.1-alpha")
			if tagged != wantTag || dispatched != wantTag {
				t.Errorf("tagged %v, dispatched %v, want both %v; output:\n%s", tagged, dispatched, wantTag, out)
			}
			if !wantTag && len(got) != 0 {
				t.Errorf("gh wrote for a push that gets no tag:\n%s", got)
			}
			if said := strings.Contains(out, docsPushNotice); said != wantNotice {
				t.Errorf("the notice printed: %v, want %v; output:\n%s", said, wantNotice, out)
			}
		})
	}
}
