package buildgates

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// defaultJobTimeoutMinutes is the timeout GitHub Actions gives a job that sets
// no timeout-minutes.
const defaultJobTimeoutMinutes = 360

// builderReapDefaultRE reads builder-reap's default age bound, in seconds,
// from scripts/devcontainer.sh.
var builderReapDefaultRE = regexp.MustCompile(`min_age=\$\{2:-([0-9]+)\}`)

// jobTimeoutMinutes returns a job's timeout-minutes, or GitHub's default when
// the job sets none.
func jobTimeoutMinutes(job map[string]any) (int, error) {
	v, ok := job["timeout-minutes"]
	if !ok || v == nil {
		return defaultJobTimeoutMinutes, nil
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case uint64:
		return int(n), nil
	case float64:
		// Round up: a job of 60.5 minutes outlives a 60-minute bound.
		return int(math.Ceil(n)), nil
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			return 0, fmt.Errorf("timeout-minutes %q is not a number of minutes", n)
		}
		return i, nil
	}
	return 0, fmt.Errorf("timeout-minutes %v has type %T", v, v)
}

// builderJobSteps are the devcontainer.sh commands that mark a job whose
// builder the reap must leave alone while the job lives: a job that creates a
// go-enclave-ci-* builder, and a job that reaps them.
var builderJobSteps = []string{"devcontainer.sh builder-create", "devcontainer.sh builder-reap"}

// longestBuilderJobTimeout returns the longest timeout-minutes among the
// jobs of one workflow that run `devcontainer.sh builder-create` or
// `devcontainer.sh builder-reap`, and the job that sets it. The reap is safe
// only if no live builder is older than its bound, and a builder lives as long
// as the job that created it, so a job that creates without reaping counts.
// It returns 0 when no job creates or reaps.
func longestBuilderJobTimeout(src []byte) (int, string, error) {
	jobs, err := workflowJobs(src)
	if err != nil {
		return 0, "", err
	}
	longest, which := 0, ""
	for n, job := range jobs {
		builds := false
		for _, s := range jobSteps(job) {
			run := stepField(s, "run")
			for _, cmd := range builderJobSteps {
				if strings.Contains(run, cmd) {
					builds = true
					break
				}
			}
		}
		if !builds {
			continue
		}
		m, err := jobTimeoutMinutes(job)
		if err != nil {
			return 0, "", fmt.Errorf("job %s: %w", n, err)
		}
		if m > longest || (m == longest && n < which) {
			longest, which = m, n
		}
	}
	return longest, which, nil
}

// builderReapBoundViolation reports when builder-reap's default age bound,
// read from the script source, is below the longest timeout of a job that
// creates or reaps builders plus five minutes: a builder younger than that
// may belong to a live job.
func builderReapBoundViolation(script []byte, longestMinutes int, job string) (string, error) {
	m := builderReapDefaultRE.FindSubmatch(script)
	if m == nil {
		return "", fmt.Errorf("scripts/devcontainer.sh sets no builder-reap default (min_age=${2:-N})")
	}
	got, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return "", err
	}
	want := (longestMinutes + 5) * 60
	if got < want {
		return fmt.Sprintf("builder-reap's default age bound %d s is below the longest timeout of a job that creates or reaps builders (%s, %d minutes) plus five minutes, %d s: it can reap a live job's builder", got, job, longestMinutes, want), nil
	}
	return "", nil
}

// TestScriptsDevcontainer_BuilderReapBoundCoversLongestJobTimeout holds the
// default age bound of `devcontainer.sh builder-reap` to at least the longest
// timeout-minutes of any workflow job that creates or reaps builders, plus
// five minutes.
func TestScriptsDevcontainer_BuilderReapBoundCoversLongestJobTimeout(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	if len(files) == 0 {
		t.Fatal("no workflow files")
	}
	longest, which := 0, ""
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		m, job, err := longestBuilderJobTimeout(src)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if m > longest {
			longest, which = m, f+" job "+job
		}
	}
	if longest == 0 {
		t.Fatal("no workflow job runs devcontainer.sh builder-create or builder-reap")
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "devcontainer.sh"))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := builderReapBoundViolation(script, longest, which)
	if err != nil {
		t.Fatal(err)
	}
	if msg != "" {
		t.Error(msg)
	}
}

func TestLongestBuilderJobTimeout(t *testing.T) {
	reap := "      - run: sh scripts/devcontainer.sh builder-reap\n"
	create := "      - run: sh scripts/devcontainer.sh builder-create\n"
	tests := []struct {
		name    string
		yaml    string
		want    int
		wantJob string
		wantErr bool
	}{
		{"no reaping job", "jobs:\n  a:\n    timeout-minutes: 500\n    steps:\n      - run: make lint\n", 0, "", false},
		{"longest reaping job wins", "jobs:\n  a:\n    timeout-minutes: 60\n    steps:\n" + reap + "  b:\n    timeout-minutes: 90\n    steps:\n" + reap + "  c:\n    timeout-minutes: 500\n    steps:\n      - run: make lint\n", 90, "b", false},
		{"unset timeout is the default", "jobs:\n  a:\n    steps:\n" + reap, defaultJobTimeoutMinutes, "a", false},
		{"string timeout", "jobs:\n  a:\n    timeout-minutes: '45'\n    steps:\n" + reap, 45, "a", false},
		{"expression timeout", "jobs:\n  a:\n    timeout-minutes: ${{ inputs.t }}\n    steps:\n" + reap, 0, "", true},
		{"creating job counts without a reap", "jobs:\n  a:\n    timeout-minutes: 60\n    steps:\n" + reap + "  b:\n    timeout-minutes: 500\n    steps:\n" + create, 500, "b", false},
		{"fractional timeout rounds up", "jobs:\n  a:\n    timeout-minutes: 60.5\n    steps:\n" + reap, 61, "a", false},
		{"first name wins a tie", "jobs:\n  c:\n    timeout-minutes: 90\n    steps:\n" + reap + "  a:\n    timeout-minutes: 90\n    steps:\n" + reap + "  d:\n    timeout-minutes: 90\n    steps:\n" + reap + "  b:\n    timeout-minutes: 90\n    steps:\n" + reap, 90, "a", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The jobs are ranged over as a map, so one call can return the
			// right job of a tie by chance.
			for range 50 {
				got, job, err := longestBuilderJobTimeout([]byte(tc.yaml))
				if (err != nil) != tc.wantErr {
					t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
				}
				if tc.wantErr {
					return
				}
				if got != tc.want || job != tc.wantJob {
					t.Fatalf("got %d (%s), want %d (%s)", got, job, tc.want, tc.wantJob)
				}
			}
		})
	}
}

func TestBuilderReapBoundViolation(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		longest int
		wantBad bool
		wantErr bool
	}{
		{"bound equals timeout plus five", "    min_age=${2:-3900}\n", 60, false, false},
		{"bound above", "    min_age=${2:-11100}\n", 60, false, false},
		{"bound below", "    min_age=${2:-3899}\n", 60, true, false},
		{"bound below a 180-minute job", "    min_age=${2:-10800}\n", 180, true, false},
		{"no default", "    min_age=$2\n", 60, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := builderReapBoundViolation([]byte(tc.script), tc.longest, "j")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if (msg != "") != tc.wantBad {
				t.Errorf("violation %q, wantBad %v", msg, tc.wantBad)
			}
		})
	}
}

// TestBuilderReapBoundCreateOnlyJobViolation runs the whole check on a fixture
// workflow whose job creates a builder without reaping one: its timeout, above
// the bound, must turn the check red.
func TestBuilderReapBoundCreateOnlyJobViolation(t *testing.T) {
	workflow := "jobs:\n" +
		"  reap:\n    timeout-minutes: 60\n    steps:\n      - run: sh scripts/devcontainer.sh builder-reap\n" +
		"  build:\n    timeout-minutes: 300\n    steps:\n      - run: sh scripts/devcontainer.sh builder-create\n"
	longest, job, err := longestBuilderJobTimeout([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := builderReapBoundViolation([]byte("    min_age=${2:-11100}\n"), longest, job)
	if err != nil {
		t.Fatal(err)
	}
	if msg == "" {
		t.Errorf("a builder-create-only job of %d minutes (%q) passed a bound of 11100 s", longest, job)
	}
}
