package buildgates

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A runner killed mid-job never reaches the step that removes the job's
// buildx builder, so its BuildKit container (buildx_buildkit_<name>0) and
// state volume stay on the host under a name no later run repeats. Every job
// that creates a CI image builder first runs `sh scripts/devcontainer.sh
// builder-reap`, which removes ci-* builders older than the longest job
// timeout, on the same self-hosted condition as the create step.

// builderReapViolations lists the jobs of one workflow that create a CI image
// builder without reaping stale builders before it.
func builderReapViolations(src []byte) ([]string, error) {
	jobs, err := workflowJobs(src)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(jobs))
	for n := range jobs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		steps := jobSteps(jobs[n])
		reap, create := -1, -1
		for i, s := range steps {
			run := stepField(s, "run")
			switch {
			case strings.Contains(run, "devcontainer.sh builder-reap"):
				if reap < 0 {
					reap = i
				}
			case strings.Contains(run, "devcontainer.sh builder-create"):
				if create < 0 {
					create = i
				}
			}
		}
		if create < 0 {
			continue
		}
		if reap < 0 || reap > create {
			out = append(out, fmt.Sprintf("job %s creates a CI image builder (step %d) without reaping stale builders before it (`sh scripts/devcontainer.sh builder-reap`)", n, create))
			continue
		}
		if !strings.Contains(stepField(steps[reap], "if"), "runner.environment != 'github-hosted'") {
			out = append(out, fmt.Sprintf("job %s reaps builders without `if: runner.environment != 'github-hosted'`", n))
		}
	}
	return out, nil
}

func TestSelfHostedJobsReapStaleCIBuilders(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	if len(files) == 0 {
		t.Fatal("no workflow files")
	}
	reaped := false
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		v, err := builderReapViolations(src)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, m := range v {
			t.Errorf("%s: %s", f, m)
		}
		if filepath.Base(f) == "ci.yml" && strings.Contains(string(src), "devcontainer.sh builder-reap") {
			reaped = true
		}
	}
	if !reaped {
		t.Error("ci.yml reaps no stale CI image builders; a killed runner's builder stays on the host")
	}
}

// TestScriptsDevcontainer_BuilderReapKeepsYoungAndForeignBuilders holds the
// sweep to its bounds: only ci-* builders, and only those older than the
// longest job timeout, the stack reaper's default age.
func TestScriptsDevcontainer_BuilderReapKeepsYoungAndForeignBuilders(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "scripts", "devcontainer.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	r, err := os.ReadFile(filepath.Join(root, "scripts", "reap-stale-ci-stacks.sh"))
	if err != nil {
		t.Fatal(err)
	}
	const stackAge = "min_age=${2:-11100}"
	if !strings.Contains(string(r), stackAge) {
		t.Fatalf("scripts/reap-stale-ci-stacks.sh no longer sets %s; set builder-reap's default age to its bound", stackAge)
	}
	for _, want := range []string{
		"  builder-reap)",
		"min_age=${2:-11100}",
		"buildx_buildkit_ci-",
		"_state",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("scripts/devcontainer.sh builder-reap lacks %q", want)
		}
	}
}

const builderReapStep = `
      - name: Reap stale CI image builders
        if: runner.environment != 'github-hosted'
        run: sh scripts/devcontainer.sh builder-reap
`

func TestBuilderReapViolations(t *testing.T) {
	head := "jobs:\n  image:\n    runs-on: bigdisk\n    steps:\n"
	other := "  lint:\n    runs-on: bigdisk\n    steps:\n" + builderReapStep + builderCreateStep + buildStep + builderRmStep
	tests := []struct {
		name    string
		yaml    string
		wantBad string
	}{
		{"reap before create", head + builderReapStep + builderCreateStep + buildStep + builderRmStep, ""},
		{"no builder", head + "\n      - run: make lint\n", ""},
		{"two jobs reap", head + builderReapStep + builderCreateStep + buildStep + builderRmStep + other, ""},
		{"no reap", head + builderCreateStep + buildStep + builderRmStep, "without reaping stale builders"},
		{"one of two jobs lacks the reap", head + builderCreateStep + buildStep + builderRmStep + other, "job image creates"},
		{"reap after create", head + builderCreateStep + builderReapStep + buildStep + builderRmStep, "without reaping stale builders"},
		{"reap on hosted runners too", head + strings.Replace(builderReapStep, "        if: runner.environment != 'github-hosted'\n", "", 1) + builderCreateStep + buildStep + builderRmStep, "reaps builders without"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, err := builderReapViolations([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(v, "\n")
			if tc.wantBad == "" {
				if got != "" {
					t.Errorf("want no violation, got %s", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantBad) {
				t.Errorf("want a violation with %q, got %q", tc.wantBad, got)
			}
			if tc.name == "one of two jobs lacks the reap" && strings.Contains(got, "job lint") {
				t.Errorf("job lint reaps and was flagged: %s", got)
			}
		})
	}
}
