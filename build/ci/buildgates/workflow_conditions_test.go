package buildgates

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// Every `if:` of a job or a step, in every workflow, is one expression. Actions
// reads any other as a string that is not empty, which is always true, so the
// job or step runs whatever the condition says.

// conditionViolations returns the job and step conditions of one workflow's
// source that ifExpression does not accept. A source without a job is an
// error: the check would read nothing.
func conditionViolations(file string, src []byte) ([]string, error) {
	var wf struct {
		Jobs map[string]struct {
			If    any `yaml:"if"`
			Steps []struct {
				Name string `yaml:"name"`
				If   any    `yaml:"if"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	if len(wf.Jobs) == 0 {
		return nil, errors.New("no jobs")
	}
	var bad []string
	check := func(where string, v any) {
		if cond, ok := ifExpression(v); !ok {
			bad = append(bad, fmt.Sprintf("%s: %s: if (%q) has text outside one ${{ }}: Actions reads it as a string, which is always true", file, where, cond))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(wf.Jobs)) {
		job := wf.Jobs[name]
		check("job "+name, job.If)
		for i, st := range job.Steps {
			check(fmt.Sprintf("job %s step %d (%q)", name, i+1, st.Name), st.If)
		}
	}
	return bad, nil
}

func TestWorkflowConditionsAreOneExpression(t *testing.T) {
	files := workflowFiles(t, repoRoot(t))
	if len(files) < minWorkflowFiles {
		t.Fatalf("discovery floor: found %d workflow file(s), want at least %d; the gate would check nothing", len(files), minWorkflowFiles)
	}
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			bad, err := conditionViolations(f, []byte(readRepoFile(t, f)))
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, b := range bad {
				t.Error(b)
			}
		})
	}
}

// TestWorkflowConditionsGate_RefusesWhatItMustRefuse runs the check on edited
// copies of this repository's workflows, so a rewrite that stops looking
// cannot pass.
func TestWorkflowConditionsGate_RefusesWhatItMustRefuse(t *testing.T) {
	const (
		stepIf  = "        if: ${{ steps.probe.outputs.has_target == 'true' }}"
		scansIf = "(github.event_name == 'schedule' || github.event_name == 'workflow_dispatch') }}"
	)
	for _, tc := range []struct{ name, file, old, new, where string }{
		{"text after a job's expression", scansWorkflowFile, scansIf, scansIf + " && false", ": job "},
		{"text after a step's expression", nightlyWorkflowFile, stepIf, stepIf + " && false", " step "},
		{"a job's expression in a block", amdsevWorkflowFile, "    if: " + cloudConfigIf, "    if: |\n      " + cloudConfigIf, ": job " + cloudConfigJob + ": "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := readRepoFile(t, tc.file)
			mutated := strings.Replace(src, tc.old, tc.new, 1)
			if mutated == src {
				t.Fatalf("the edit changed nothing: no %q in %s", tc.old, tc.file)
			}
			bad, err := conditionViolations(tc.file, []byte(mutated))
			if err != nil {
				t.Fatal(err)
			}
			if len(bad) != 1 || !strings.HasPrefix(bad[0], tc.file+": job ") || !strings.Contains(bad[0], tc.where) {
				t.Errorf("violations = %q, want one that names %s and %q", bad, tc.file, tc.where)
			}
		})
	}
	t.Run("no jobs", func(t *testing.T) {
		if _, err := conditionViolations("x.yml", []byte("name: x\non: push\n")); err == nil {
			t.Error("a workflow without a job passed")
		}
	})
}
