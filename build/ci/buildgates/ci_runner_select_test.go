package buildgates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// Runner selection picks hosted or self-hosted once per run; a fork's pull request is never given a self-hosted runner.
const (
	runnerSelectStep = "Balanced runner pool (ruling 1137)"
	runnerSelectOld  = "Hosted or overflow runner (ruling 1024)"
	// ciHistoryLine is the start of the v1.89.2 history entry, the line after
	// the header.
	ciHistoryLine = "# v1.89.2: raises only the limit of the template's Row job"

	// preflightRunsOn: v1.76 runs preflight on ubuntu-latest on every event.
	preflightRunsOn = preflightRunner
	// dockerRunsOn and gateRunsOn read the step's outputs.
	dockerRunsOn = `${{ github.server_url == 'https://github.com' && fromJSON(needs.preflight.outputs.runner_docker) || 'bigdisk' }}`
	gateRunsOn   = `${{ github.server_url == 'https://github.com' && fromJSON(needs.preflight.outputs.runner || '"ubuntu-latest"') || 'ci-gate' }}`
	// publishIf: publishJob, on its own self-hosted label, runs on a push to
	// main only, never on a pull request, and (v1.77) on a Gitea forge only:
	// on github.com toolchain-image.yml publishes to ghcr.io instead.
	publishIf     = `${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && needs.preflight.result == 'success' && needs.preflight.outputs.docs_push != 'true' && github.server_url != 'https://github.com' }}`
	hostedRunsOn  = "ubuntu-latest"
	hostedDefault = `"ubuntu-latest"`
)

// runnerSelectEnv is the step's env as v1.86.3 writes it: v1.54's, the v1.62
// public-repository flag (PRIVATE), the v1.63 main-only labels (ML, MLD), the
// v1.64 pool switch (POOL), the v1.67 queue runner label (QL), the v1.79
// two-way overflow wait (OW) and v1.85.2's count of this run's
// bigdisk-docker jobs (RUN_D; the v1.62 WAIT_LIMIT branch is gone), and the
// v1.88.0 pull request runner label (PL).
var runnerSelectEnv = map[string]string{
	"OW":        "90",
	"SERVER":    "${{ github.server_url }}",
	"EVENT":     "${{ github.event_name }}",
	"HEAD_REPO": "${{ github.event.pull_request.head.repo.full_name }}",
	"REF":       "${{ github.ref }}",
	"REPO":      "${{ github.repository }}",
	"API":       "${{ github.api_url }}/repos/${{ github.repository }}/actions",
	"RUN_ID":    "${{ github.run_id }}",
	"JOB_TOKEN": "${{ github.token }}",
	"HS":        "${{ vars.CI_HOSTED_SHARE }}",
	"C1":        "${{ vars.CI_SELF_HOSTED_BIGDISK }}",
	"C2":        "${{ vars.CI_SELF_HOSTED_BIGDISK_DOCKER }}",
	"PRIVATE":   "${{ github.event.repository.private }}",
	"RUN_D":     "13",
	"POOL":      "${{ vars.CI_RUNNER_POOL }}",
	"ML":        "${{ vars.CI_MAIN_RUNNER_LABEL }}",
	"MLD":       "${{ vars.CI_MAIN_RUNNER_LABEL_DOCKER }}",
	"QL":        "${{ vars.CI_QUEUE_RUNNER_LABEL }}",
	"PL":        "${{ vars.CI_PR_RUNNER_LABEL }}",
}

type runnerSelectWorkflow struct {
	Env  map[string]any `yaml:"env"`
	Jobs map[string]struct {
		RunsOn  any               `yaml:"runs-on"`
		Uses    string            `yaml:"uses"`
		If      string            `yaml:"if"`
		Needs   any               `yaml:"needs"`
		Outputs map[string]string `yaml:"outputs"`
		Steps   []struct {
			Name string            `yaml:"name"`
			ID   string            `yaml:"id"`
			Env  map[string]string `yaml:"env"`
			Run  string            `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// needsPreflight reports whether a job's needs names preflight.
func needsPreflight(needs any) bool {
	switch n := needs.(type) {
	case string:
		return n == "preflight"
	case []any:
		for _, v := range n {
			if v == "preflight" {
				return true
			}
		}
	}
	return false
}

// runnerSelectViolations checks ci.yml's runner selection against v1.86.3 and
// returns the step's run script.
func runnerSelectViolations(src []byte) (script string, bad []string, err error) {
	var wf runnerSelectWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return "", nil, err
	}
	lines := strings.SplitN(string(src), "\n", 3)
	if len(lines) < 3 || lines[0] != ciTemplateHeader || !strings.HasPrefix(lines[1], ciHistoryLine) {
		bad = append(bad, "ci.yml does not open with the v1.89.2 header and its history block")
	}
	for _, k := range []string{"HOSTED_JOBS_PER_REPO", "HOSTED_QUEUE_GRACE_SECONDS"} {
		if _, ok := wf.Env[k]; ok {
			bad = append(bad, fmt.Sprintf("top-level env still sets %s (removed in v1.54)", k))
		}
	}
	pre, ok := wf.Jobs["preflight"]
	if !ok {
		return "", append(bad, "no preflight job"), nil
	}
	if got := fmt.Sprint(pre.RunsOn); got != preflightRunsOn {
		bad = append(bad, fmt.Sprintf("preflight runs-on is %q, want %q", got, preflightRunsOn))
	}
	for k, want := range map[string]string{
		"runner":        "${{ steps.runner.outputs.runner }}",
		"runner_docker": "${{ steps.runner.outputs.runner_docker }}",
	} {
		if pre.Outputs[k] != want {
			bad = append(bad, fmt.Sprintf("preflight output %s is %q, want %q", k, pre.Outputs[k], want))
		}
	}
	n := 0
	for _, st := range pre.Steps {
		if st.Name == runnerSelectOld {
			bad = append(bad, fmt.Sprintf("preflight still has the step %q", runnerSelectOld))
		}
		if st.Name != runnerSelectStep {
			continue
		}
		n++
		script = st.Run
		if st.ID != "runner" {
			bad = append(bad, fmt.Sprintf("step %q has id %q, want runner", runnerSelectStep, st.ID))
		}
		for k, want := range runnerSelectEnv {
			if st.Env[k] != want {
				bad = append(bad, fmt.Sprintf("step %q env %s is %q, want %q", runnerSelectStep, k, st.Env[k], want))
			}
		}
		for k := range st.Env {
			if _, ok := runnerSelectEnv[k]; !ok {
				bad = append(bad, fmt.Sprintf("step %q env sets %s, which v1.88.0 does not", runnerSelectStep, k))
			}
		}
	}
	if n != 1 || script == "" {
		bad = append(bad, fmt.Sprintf("preflight has %d steps named %q with a run script, want 1", n, runnerSelectStep))
	}
	for name, job := range wf.Jobs {
		if name == "preflight" {
			continue
		}
		got := fmt.Sprint(job.RunsOn)
		switch {
		case got == hostedRunsOn:
		case got == dockerRunsOn || got == gateRunsOn:
			if !needsPreflight(job.Needs) {
				bad = append(bad, fmt.Sprintf("job %s reads preflight's runner output without needing preflight", name))
			}
		case name == publishJob && job.If == publishIf:
		case name == templateHarnessJob && got == templateHarnessRunner:
		// v1.80: the gitleaks job runs on the same hosted runner.
		case name == gitleaksJob && got == templateHarnessRunner:
		// v1.81: failure-issue calls a reusable workflow, whose own jobs
		// name their runner; the call job has none.
		case isFailureIssueCall(name, job.Uses) && job.RunsOn == nil:
		default:
			bad = append(bad, fmt.Sprintf("job %s runs-on %q: not hosted and not preflight's runner selection", name, got))
		}
	}
	return script, bad, nil
}

func TestRunnerSelectionIsTheBalancedPool(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	if _, bad, err := runnerSelectViolations(src); err != nil || len(bad) > 0 {
		t.Fatalf("ci.yml runner selection (err %v):\n%s", err, strings.Join(bad, "\n"))
	}
}

func TestRunnerSelectionIsTheBalancedPool_RefusesWhatItMustRefuse(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	src := string(raw)
	for _, tc := range []struct{ name, old, new string }{
		{"header back at v1.53", ciTemplateHeader, "# ci-template: v1.53 — canonical CI for all first-party Go repos."},
		{"step renamed back", "- name: " + runnerSelectStep, "- name: " + runnerSelectOld},
		{"HS from env again", "HS: ${{ vars.CI_HOSTED_SHARE }}", "LIMIT: ${{ env.HOSTED_JOBS_PER_REPO }}"},
		{"preflight back on a self-hosted runner", preflightRunsOnLine, "    runs-on: [self-hosted, linux, x64, bigdisk]"},
		{"preflight on CI_PREFLIGHT_RUNS_ON without the pool switch", preflightRunsOnLine, "    runs-on: ${{ fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '\"ubuntu-latest\"') }}"},
		// v1.76: preflight is on ubuntu-latest on every event; the v1.66
		// balanced runs-on and each of its parts are withdrawn.
		{"preflight loses the balanced runs-on", preflightRunsOnLine, preflightBalancedLine},
		{"preflight splices the main-only label again", preflightRunsOnLine, `    runs-on: ${{ vars.CI_MAIN_RUNNER_LABEL_DOCKER && fromJSON(format('["self-hosted","linux","x64","{0}"]', vars.CI_MAIN_RUNNER_LABEL)) || 'ubuntu-latest' }}`},
		{"preflight drops merge_group under balanced", preflightRunsOnLine, "    runs-on: ${{ github.event_name == 'merge_group' && 'ubuntu-latest' || fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '[\"self-hosted\"]') }}"},
		{"preflight self-hosted with the pool unset", preflightRunsOnLine, "    runs-on: ${{ fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '[\"self-hosted\",\"linux\",\"x64\",\"bigdisk\"]') }}"},
		{"preflight loses the fork guard under balanced", preflightRunsOnLine, "    runs-on: ${{ github.event_name == 'pull_request' && fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '[\"self-hosted\"]') || 'ubuntu-latest' }}"},
		// v1.77: publish-images runs on a Gitea forge only.
		{"publish-images on github.com again", " && github.server_url != 'https://github.com' }}\n    timeout-minutes: 60       # CUSTOMIZE: ceil(1.5 x a cold toolchain build's p95)", " && (github.server_url != 'https://github.com' || vars.RELEASE_RUNNER == 'true') }}\n    timeout-minutes: 60       # CUSTOMIZE: ceil(1.5 x a cold toolchain build's p95)"},
		{"pool switch dropped", "POOL: ${{ vars.CI_RUNNER_POOL }}", "POOL: balanced"},
		// v1.67: the queue runner label is read from its repository variable.
		{"queue runner label dropped", "QL: ${{ vars.CI_QUEUE_RUNNER_LABEL }}", "QX: ${{ vars.CI_QUEUE_RUNNER_LABEL }}"},
		// v1.88.0: so is the pull request runner label.
		{"pull request runner label dropped", "PL: ${{ vars.CI_PR_RUNNER_LABEL }}", "PX: ${{ vars.CI_PR_RUNNER_LABEL }}"},
		{"a docker job on bigdisk outright", "    runs-on: " + dockerRunsOn, "    runs-on: [self-hosted, linux, x64, bigdisk]"},
		{"gate output renamed", "runner: ${{ steps.runner.outputs.runner }}", "runner: ${{ steps.pool.outputs.runner }}"},
		// v1.81: only the failure-issue call job runs without a runs-on.
		{"failure-issue calls another workflow without a runner", "    uses: ./.github/workflows/failure-issue.yml\n", "    uses: ./.github/workflows/other.yml\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(src, tc.old) {
				t.Fatalf("fixture: ci.yml has no %q", tc.old)
			}
			_, bad, err := runnerSelectViolations([]byte(strings.Replace(src, tc.old, tc.new, 1)))
			if err == nil && len(bad) == 0 {
				t.Fatalf("no violation for %s", tc.name)
			}
		})
	}
}

// runSelect runs the step script with env over a curl stub that records each
// call and fails; it returns the step's output file, its log and whether
// curl was called.
func runSelect(t *testing.T, script string, env map[string]string) (outputs, log string, called bool) {
	t.Helper()
	outputs, log, called, err := runSelectStatus(t, script, env)
	if err != nil {
		t.Fatalf("step failed (%v):\n%s", err, log)
	}
	return outputs, log, called
}

// runSelectStatus is runSelect that returns the step's exit error instead of
// failing the test: v1.86.1 fails the step on an invalid CI_RUNNER_POOL or,
// under balanced, an invalid cap or share.
func runSelectStatus(t *testing.T, script string, env map[string]string) (outputs, log string, called bool, runErr error) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "curl-called")
	stub := "#!/bin/sh\necho called >> " + marker + "\nexit 7\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "github-output")
	cmd := exec.Command("bash", "-e", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_OUTPUT="+out, "RUNNER_TEMP="+dir)
	base := map[string]string{
		"SERVER": "https://github.com", "EVENT": "pull_request", "HEAD_REPO": "o/r", "REF": "refs/pull/1/merge",
		"REPO": "o/r", "API": "https://api.github.invalid/repos/o/r/actions",
		"RUN_ID": "100", "JOB_TOKEN": "t", "HS": "12", "C1": "4", "C2": "4",
		// The default case is balanced, with the main-only labels unset.
		"PRIVATE": "false", "RUN_D": "13", "OW": "90", "POOL": "balanced", "ML": "", "MLD": "",
	}
	for k, v := range env {
		base[k] = v
	}
	for k, v := range base {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	logb, runErr := cmd.CombinedOutput()
	o, _ := os.ReadFile(out)
	_, statErr := os.Stat(marker)
	return string(o), string(logb), statErr == nil, runErr
}

func TestRunnerSelectionKeepsForksHosted(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	script, _, err := runnerSelectViolations(src)
	if err != nil || script == "" {
		t.Fatalf("ci.yml has no step %q (err %v)", runnerSelectStep, err)
	}
	hosted := "runner=" + hostedDefault + "\nrunner_docker=" + hostedDefault + "\n"
	for _, tc := range []struct {
		name     string
		env      map[string]string
		wantCall bool
		wantLog  string
	}{
		{"fork pull_request", map[string]string{"HEAD_REPO": "fork/r"}, false, "::notice::"},
		{"fork pull_request_target", map[string]string{"EVENT": "pull_request_target", "HEAD_REPO": "fork/r"}, false, "::notice::"},
		{"fork since deleted", map[string]string{"HEAD_REPO": ""}, false, "::notice::"},
		{"fork with all limits unset", map[string]string{"HEAD_REPO": "fork/r", "HS": "", "C1": "", "C2": ""}, false, "::notice::"},
		// v1.86.1: CI_RUNNER_POOL=hosted runs every job hosted with no call,
		// and reads neither the caps nor the share.
		{"CI_RUNNER_POOL hosted", map[string]string{"POOL": "hosted"}, false, "CI_RUNNER_POOL=hosted"},
		{"CI_RUNNER_POOL hosted, push to main, caps unset", map[string]string{"POOL": "hosted", "EVENT": "push", "REF": "refs/heads/main", "HS": "", "C1": "", "C2": ""}, false, "CI_RUNNER_POOL=hosted"},
		{"CI_RUNNER_POOL self-hosted, fork pull_request", map[string]string{"POOL": "self-hosted", "HEAD_REPO": "fork/r"}, false, "a fork"},
		{"CI_RUNNER_POOL self-hosted, schedule", map[string]string{"POOL": "self-hosted", "EVENT": "schedule", "REF": "refs/heads/main"}, false, "which the self-hosted runners refuse"},
		{"same repository, the API unreachable", nil, true, "::warning::"},
		{"schedule, which the self-hosted runners refuse", map[string]string{"EVENT": "schedule", "REF": "refs/heads/main"}, false, "which the self-hosted runners refuse"},
		{"workflow_dispatch, which the self-hosted runners refuse", map[string]string{"EVENT": "workflow_dispatch", "REF": "refs/heads/main"}, false, "which the self-hosted runners refuse"},
		{"push of another branch", map[string]string{"EVENT": "push", "REF": "refs/heads/feature"}, false, "which the self-hosted runners refuse"},
		{"off github.com", map[string]string{"SERVER": "https://forge.invalid", "HEAD_REPO": "fork/r"}, false, "no selection"},
		{"merge_group off the queue ref", map[string]string{"EVENT": "merge_group", "HEAD_REPO": "", "REF": "refs/heads/main"}, false, "which the self-hosted runners refuse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, log, called := runSelect(t, script, tc.env)
			if out != hosted {
				t.Errorf("outputs %q, want the hosted default\n%s", out, log)
			}
			if called != tc.wantCall {
				t.Errorf("curl called: %v, want %v\n%s", called, tc.wantCall, log)
			}
			if !strings.Contains(log, tc.wantLog) {
				t.Errorf("log lacks %q:\n%s", tc.wantLog, log)
			}
		})
	}
}

// TestRunnerSelectionRefusesInvalidValues: v1.86.1 (owner order 12-11, ruling
// 1959). CI_RUNNER_POOL is hosted, self-hosted or balanced; any other value,
// unset or empty included, fails the step with an ::error::, no output and no
// call (v1.64 ran such a run hosted). Under balanced an unset, 0 or
// non-numeric cap or share fails it too (v1.86.0 ran hosted or read HS 150),
// except on a run that is hosted before they are read, such as a fork's.
func TestRunnerSelectionRefusesInvalidValues(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	script, _, err := runnerSelectViolations(src)
	if err != nil || script == "" {
		t.Fatalf("ci.yml has no step %q (err %v)", runnerSelectStep, err)
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantLog string
	}{
		{"CI_RUNNER_POOL unset", map[string]string{"POOL": ""}, "CI_RUNNER_POOL='' is not hosted, self-hosted or balanced"},
		{"CI_RUNNER_POOL unset, push to main", map[string]string{"POOL": "", "EVENT": "push", "REF": "refs/heads/main"}, "CI_RUNNER_POOL='' is not hosted, self-hosted or balanced"},
		{"CI_RUNNER_POOL unset, merge_group", map[string]string{"POOL": "", "EVENT": "merge_group", "HEAD_REPO": ""}, "CI_RUNNER_POOL='' is not hosted, self-hosted or balanced"},
		{"CI_RUNNER_POOL unset, fork pull_request", map[string]string{"POOL": "", "HEAD_REPO": "fork/r"}, "CI_RUNNER_POOL='' is not hosted, self-hosted or balanced"},
		{"CI_RUNNER_POOL another value", map[string]string{"POOL": "Balanced"}, "CI_RUNNER_POOL='Balanced' is not hosted, self-hosted or balanced"},
		{"CI_RUNNER_POOL selfhosted", map[string]string{"POOL": "selfhosted"}, "CI_RUNNER_POOL='selfhosted' is not hosted, self-hosted or balanced"},
		{"balanced, CI_SELF_HOSTED_BIGDISK unset", map[string]string{"C1": ""}, "needs CI_SELF_HOSTED_BIGDISK, a whole number above 0; it is ''"},
		{"balanced, CI_SELF_HOSTED_BIGDISK_DOCKER 0", map[string]string{"C2": "0"}, "needs CI_SELF_HOSTED_BIGDISK_DOCKER, a whole number above 0; it is '0'"},
		{"balanced, CI_HOSTED_SHARE unset", map[string]string{"HS": ""}, "needs CI_HOSTED_SHARE, a whole number above 0; it is ''"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, log, called, runErr := runSelectStatus(t, script, tc.env)
			if runErr == nil {
				t.Errorf("the step passed, want it to fail\n%s", log)
			}
			if out != "" {
				t.Errorf("outputs %q, want none\n%s", out, log)
			}
			if called {
				t.Errorf("curl called, want no call\n%s", log)
			}
			if !strings.Contains(log, "::error::") || !strings.Contains(log, tc.wantLog) {
				t.Errorf("log lacks an ::error:: with %q:\n%s", tc.wantLog, log)
			}
		})
	}
}

// TestRunnerSelectionSelfHostedRunsEveryJobSelfHosted: v1.86.1, under
// CI_RUNNER_POOL=self-hosted a push to main, a same-repository pull request and
// a merge_group run take the self-hosted pool lists with no call and no cap read
// when the main-only and queue labels are unset.
func TestRunnerSelectionSelfHostedRunsEveryJobSelfHosted(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	script, _, err := runnerSelectViolations(src)
	if err != nil || script == "" {
		t.Fatalf("ci.yml has no step %q (err %v)", runnerSelectStep, err)
	}
	self := `runner=["self-hosted","linux","x64","bigdisk"]` + "\n" + `runner_docker=["self-hosted","linux","x64","bigdisk-docker"]` + "\n"
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"pull_request", nil},
		{"push to main", map[string]string{"EVENT": "push", "REF": "refs/heads/main", "HEAD_REPO": ""}},
		{"merge_group", map[string]string{"EVENT": "merge_group", "HEAD_REPO": "", "REF": "refs/heads/gh-readonly-queue/main/pr-1-0123456789abcdef0123456789abcdef01234567"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"POOL": "self-hosted", "HS": "", "C1": "", "C2": ""}
			for k, v := range tc.env {
				env[k] = v
			}
			out, log, called := runSelect(t, script, env)
			if out != self {
				t.Errorf("outputs %q, want the self-hosted pool lists\n%s", out, log)
			}
			if called {
				t.Errorf("curl called, want no call\n%s", log)
			}
			if !strings.Contains(log, "CI_RUNNER_POOL=self-hosted") {
				t.Errorf("log lacks the self-hosted notice:\n%s", log)
			}
		})
	}
}
