package buildgates

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// requiredReviewContext is the review workflow's required status context.
const requiredReviewContext = "Code Review (codex)"

// cancelFunc is the GitHub Actions status function true in a canceled run.
const cancelFunc = "cancelled()" //nolint:misspell // the Actions function's spelling

// squash joins an expression's lines and runs of spaces into single spaces.
func squash(v any) string {
	if v == nil {
		return ""
	}
	return strings.Join(strings.Fields(fmt.Sprint(v)), " ")
}

// failsOnCancel reports whether a step's whole `if:` is cancelFunc, its script holds `exit 1` and it sets no continue-on-error.
func failsOnCancel(step map[string]any) bool {
	if !condIs(step, cancelFunc) {
		return false
	}
	run := fmt.Sprint(step["run"])
	return strings.Contains(run, "exit 1") && step["continue-on-error"] == nil
}

// canceledReviewViolations returns what lets a job that carries the required
// review context end skipped or successful when its run is canceled. A job
// whose `if:` has no always() is skipped in a canceled run, and a skipped
// required context passes; a job that runs but whose steps all skip succeeds.
// Each such job needs always() in its `if:` and, first, a step that fails
// when the run is canceled.
func canceledReviewViolations(src []byte) ([]string, error) {
	jobs, err := workflowJobs(src)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(jobs))
	for id := range jobs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var bad []string
	carriers := 0
	for _, id := range ids {
		job := jobs[id]
		if !strings.Contains(fmt.Sprint(job["name"]), requiredReviewContext) {
			continue
		}
		carriers++
		if !strings.Contains(squash(job["if"]), "always()") {
			bad = append(bad, fmt.Sprintf("job %s carries %q but its if: has no always(): a canceled run skips it, and the skipped context passes", id, requiredReviewContext))
		}
		steps, _ := job["steps"].([]any)
		var first map[string]any
		if len(steps) > 0 {
			first, _ = steps[0].(map[string]any)
		}
		if first == nil || !failsOnCancel(first) {
			bad = append(bad, fmt.Sprintf("job %s carries %q but its first step does not fail a canceled run: its steps skip and the job succeeds unreviewed", id, requiredReviewContext))
		}
	}
	if carriers == 0 {
		bad = append(bad, fmt.Sprintf("no job carries %q", requiredReviewContext))
	}
	return bad, nil
}

func TestCodeReviewWorkflow_CanceledRunFailsTheRequiredContext(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), codeReviewWorkflowFile))
	if err != nil {
		t.Fatalf("read %s: %v", codeReviewWorkflowFile, err)
	}
	bad, err := canceledReviewViolations(src)
	if err != nil {
		t.Fatalf("parse %s: %v", codeReviewWorkflowFile, err)
	}
	for _, b := range bad {
		t.Errorf("%s: %s", codeReviewWorkflowFile, b)
	}
}

func TestCanceledReviewViolations_RefusesWhatItMustRefuse(t *testing.T) {
	failIf := func(cond string) string {
		return "      - name: Fail a canceled run\n        if: " + cond + "\n        run: exit 1\n"
	}
	failStep := failIf(cancelFunc)
	const work = "      - name: Review\n        run: echo ok\n"
	job := func(cond, steps string) string {
		return "jobs:\n  review:\n    name: Code Review (codex)\n    if: " + cond + "\n    runs-on: x\n    steps:\n" + steps
	}
	for _, tc := range []struct {
		name, src string
		wantBad   bool
	}{
		{"always and a cancel-fail step", job("always() && github.event_name == 'merge_group'", failStep+work), false},
		{"implicit success", job("github.event_name == 'merge_group'", failStep+work), true},
		{"not canceled", job("'!"+cancelFunc+" && true'", failStep+work), true},
		{"no cancel-fail step", job("always()", work), true},
		{"cancel-fail step not first", job("always()", work+failStep), true},
		{"step on not canceled", job("always()", "      - name: x\n        if: '!"+cancelFunc+"'\n        run: exit 1\n"+work), true},
		{"cancel-fail step in expression marks", job("always()", failIf("${{ "+cancelFunc+" }}")+work), false},
		{"cancel-fail step with another term", job("always()", failIf(cancelFunc+" && github.event_name == 'push'")+work), true},
		{"cancel-fail step joined with or", job("always()", failIf(cancelFunc+" || failure()")+work), true},
		{"cancel-fail step with text outside its expression", job("always()", failIf("${{ "+cancelFunc+" }} && true")+work), true},
		{"step that cannot fail", job("always()", "      - name: x\n        if: "+cancelFunc+"\n        run: echo canceled\n"+work), true},
		{"step that continues on error", job("always()", "      - name: x\n        if: "+cancelFunc+"\n        continue-on-error: true\n        run: exit 1\n"+work), true},
		{"no carrier", "jobs:\n  review:\n    name: Codex review\n    runs-on: x\n    steps:\n" + work, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := canceledReviewViolations([]byte(tc.src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if (len(bad) > 0) != tc.wantBad {
				t.Errorf("violations %v, want bad=%v", bad, tc.wantBad)
			}
		})
	}
}
