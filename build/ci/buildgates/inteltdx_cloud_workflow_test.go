package buildgates

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const (
	// inteltdxCloudWorkflowFile is the Intel TDX cloud workflow, relative to
	// the repository root.
	inteltdxCloudWorkflowFile = ".github/workflows/intel-tdx-cloud.yml"
	// inteltdxCloudJobID is the id of its one job.
	inteltdxCloudJobID = "intel-tdx-cloud"
)

type inteltdxCloudStep struct {
	Name            string `yaml:"name"`
	If              any    `yaml:"if"`
	Uses            string `yaml:"uses"`
	Run             string `yaml:"run"`
	ContinueOnError any    `yaml:"continue-on-error"`
}

type inteltdxCloudJob struct {
	Name            string              `yaml:"name"`
	If              string              `yaml:"if"`
	RunsOn          any                 `yaml:"runs-on"`
	Needs           any                 `yaml:"needs"`
	ContinueOnError any                 `yaml:"continue-on-error"`
	Permissions     any                 `yaml:"permissions"`
	Steps           []inteltdxCloudStep `yaml:"steps"`
}

type inteltdxCloudWorkflow struct {
	On          any                         `yaml:"on"`
	Permissions any                         `yaml:"permissions"`
	Jobs        map[string]inteltdxCloudJob `yaml:"jobs"`
}

func readIntelTDXCloudWorkflow(t *testing.T, file string) inteltdxCloudWorkflow {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), file))
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	var wf inteltdxCloudWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	return wf
}

func inteltdxCloudJobOf(t *testing.T) inteltdxCloudJob {
	t.Helper()
	job, ok := readIntelTDXCloudWorkflow(t, inteltdxCloudWorkflowFile).Jobs[inteltdxCloudJobID]
	if !ok {
		t.Fatalf("%s has no %s job", inteltdxCloudWorkflowFile, inteltdxCloudJobID)
	}
	return job
}

// The job starts only with an account and a cost ceiling both set, and never
// for a fork's pull request. The condition is the job's own: a job whose steps
// are all skipped ends green. Once started it fails, because the run inside a
// provider's guest is not written yet.
func TestIntelTDXCloudWorkflow_SkipsUnlessConfigured(t *testing.T) {
	job := inteltdxCloudJobOf(t)

	if len(job.Steps) != 1 {
		t.Errorf("the job has %d steps, want the one that fails until the cloud run exists", len(job.Steps))
	}
	for _, s := range job.Steps {
		if s.If != nil {
			t.Errorf("step %q has if %v: a job whose steps are all skipped ends green with nothing run", s.Name, s.If)
		}
		if s.Uses != "" {
			t.Errorf("step %q uses %s; the job needs no action before the cloud run exists", s.Name, s.Uses)
		}
	}
	if len(job.Steps) > 0 {
		inteltdxCloudStepFails(t, job.Steps[0])
	}

	if job.If == "" {
		t.Fatal("the job has no if: it starts with no account and no cost ceiling set")
	}
	for _, v := range []string{"vars.INTEL_TDX_CLOUD_ACCOUNT", "vars.INTEL_TDX_CLOUD_COST_CEILING"} {
		if !strings.Contains(job.If, v) {
			t.Errorf("the job's if %q does not read %s", job.If, v)
		}
	}

	const repo, fork = "owner/repo", "fork/repo"
	for _, tc := range []struct {
		name             string
		account, ceiling any
		event            string
		head             any
		want             bool
		wrong            string
	}{
		{"neither set, dispatch", nil, nil, "workflow_dispatch", nil, false, "the job starts with no account and no cost ceiling set"},
		{"account only, dispatch", "a", nil, "workflow_dispatch", nil, false, "the job starts with no cost ceiling set"},
		{"ceiling only, dispatch", nil, "1", "workflow_dispatch", nil, false, "the job starts with no account set"},
		{"empty account, dispatch", "", "1", "workflow_dispatch", nil, false, "the job starts with an empty account"},
		{"empty ceiling, dispatch", "a", "", "workflow_dispatch", nil, false, "the job starts with an empty cost ceiling"},
		{"both set, dispatch", "a", "1", "workflow_dispatch", nil, true, "a configured job is skipped"},
		{"both set, pull request, same repository", "a", "1", "pull_request", repo, true, "a configured job is skipped for this repository's own branch"},
		{"both set, pull request, fork", "a", "1", "pull_request", fork, false, "a fork's pull request starts the job that spends money"},
		{"neither set, pull request, same repository", nil, nil, "pull_request", repo, false, "a pull request starts the job with no account and no cost ceiling set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]any{
				"vars.intel_tdx_cloud_account":                  tc.account,
				"vars.intel_tdx_cloud_cost_ceiling":             tc.ceiling,
				"github.event_name":                             tc.event,
				"github.repository":                             repo,
				"github.event.pull_request.head.repo.full_name": tc.head,
			}
			got, err := evalField(job.If, func(ref string) []any {
				if v, ok := env[ref]; ok {
					return []any{v}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("evaluate the job's if %q: %v", job.If, err)
			}
			if len(got) != 1 {
				t.Fatalf("the job's if %q gave %d values, want 1", job.If, len(got))
			}
			if truthy(got[0]) != tc.want {
				t.Errorf("%s: if %q gave %v", tc.wrong, job.If, got[0])
			}
		})
	}
}

// inteltdxCloudStepFails runs the step's script and requires exit status 1 and
// an error annotation.
func inteltdxCloudStepFails(t *testing.T, s inteltdxCloudStep) {
	t.Helper()
	cmd := exec.Command("sh", "-c", s.Run)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		t.Errorf("step %q exited 0: a configured job is green with no run inside a provider's guest\n%s", s.Name, out)
	case !errors.As(err, &exit):
		t.Fatalf("run step %q: %v", s.Name, err)
	case exit.ExitCode() != 1:
		t.Errorf("step %q exited %d, want 1\n%s", s.Name, exit.ExitCode(), out)
	}
	if !strings.Contains(string(out), "::error::") {
		t.Errorf("step %q wrote no ::error:: annotation: a configured job fails and does not say why\n%s", s.Name, out)
	}
}

// A skipped check shows only the job's name, so the name says what it waits
// for. It holds no expression: a skipped job's name may not be evaluated.
func TestIntelTDXCloudWorkflow_NameSaysItSkips(t *testing.T) {
	name := inteltdxCloudJobOf(t).Name
	for _, want := range []string{"skips until", "account", "cost ceiling"} {
		if !strings.Contains(name, want) {
			t.Errorf("the job's name %q lacks %q: a skipped check does not say why", name, want)
		}
	}
	if strings.Contains(name, "${{") {
		t.Errorf("the job's name %q holds an expression: a skipped check can show it unevaluated", name)
	}
}

// The cloud job stands alone: its own file, dispatch only, read-only, never
// reported green over a failure, and not a need of CI Gate.
func TestIntelTDXCloudWorkflow_IsItsOwnJob(t *testing.T) {
	wf := readIntelTDXCloudWorkflow(t, inteltdxCloudWorkflowFile)
	job := inteltdxCloudJobOf(t)

	if len(wf.Jobs) != 1 {
		t.Errorf("%s holds %d jobs, want %s alone", inteltdxCloudWorkflowFile, len(wf.Jobs), inteltdxCloudJobID)
	}
	if job.Needs != nil {
		t.Errorf("the job needs %v: another job's result would decide whether it is skipped", job.Needs)
	}
	if job.ContinueOnError != nil {
		t.Errorf("the job sets continue-on-error %v: its failure would not fail the run", job.ContinueOnError)
	}
	for _, s := range job.Steps {
		if s.ContinueOnError != nil {
			t.Errorf("step %q sets continue-on-error %v: the job would end green when it fails", s.Name, s.ContinueOnError)
		}
	}

	events, err := workflowEvents(wf.On)
	if err != nil {
		t.Fatalf("%s: %v", inteltdxCloudWorkflowFile, err)
	}
	if _, ok := events["workflow_dispatch"]; !ok || len(events) != 1 {
		t.Errorf("the workflow runs on %v, want workflow_dispatch alone: another event could start a job that spends money", events)
	}

	for where, p := range map[string]any{"workflow": wf.Permissions, "job": job.Permissions} {
		if m, ok := p.(map[string]any); !ok || len(m) != 1 || m["contents"] != "read" {
			t.Errorf("the %s permissions are %v, want contents: read alone", where, p)
		}
	}

	ci := readIntelTDXCloudWorkflow(t, ciWorkflowFile)
	if _, ok := ci.Jobs[inteltdxCloudJobID]; ok {
		t.Errorf("%s has a job %s: the cloud job would run with every change", ciWorkflowFile, inteltdxCloudJobID)
	}
	gate, ok := ci.Jobs["ci-gate"]
	if !ok {
		t.Fatalf("%s has no ci-gate job", ciWorkflowFile)
	}
	needs, ok := gate.Needs.([]any)
	if !ok {
		t.Fatalf("%s: the ci-gate job's needs is a %T, want a list", ciWorkflowFile, gate.Needs)
	}
	for _, n := range needs {
		if n == inteltdxCloudJobID {
			t.Errorf("the ci-gate job needs %s: a skipped cloud job would decide a merge", inteltdxCloudJobID)
		}
	}
}
