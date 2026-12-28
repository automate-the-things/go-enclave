package buildgates

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// The two cloud jobs of amdsevWorkflowFile, the make target the acceptance job
// runs, and the variables that configure it.
const (
	cloudConfigJob  = "amd-sev-snp-cloud-config"
	cloudJob        = "amd-sev-snp-cloud"
	cloudTarget     = "integration-test-amd-sev-cloud"
	cloudAccountVar = "AMD_SEV_CLOUD_ACCOUNT"
	cloudCeilingVar = "AMD_SEV_CLOUD_COST_CEILING"
)

// The conditions the two jobs carry, with single spaces.
const (
	cloudForkGuard = "github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository"
	cloudConfigIf  = "${{ " + cloudForkGuard + " }}"
	cloudIf        = "${{ needs." + cloudConfigJob + ".outputs.run == 'true' && (" + cloudForkGuard + ") }}"
)

type cloudWorkflowStep struct {
	ID              string            `yaml:"id"`
	If              string            `yaml:"if"`
	Run             string            `yaml:"run"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError any               `yaml:"continue-on-error"`
}

type cloudWorkflowJob struct {
	Needs           jobNeeds            `yaml:"needs"`
	If              string              `yaml:"if"`
	RunsOn          []string            `yaml:"runs-on"`
	Outputs         map[string]string   `yaml:"outputs"`
	ContinueOnError any                 `yaml:"continue-on-error"`
	Steps           []cloudWorkflowStep `yaml:"steps"`
}

func cloudJobs(src []byte) (map[string]cloudWorkflowJob, error) {
	var wf struct {
		Jobs map[string]cloudWorkflowJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	for _, name := range []string{cloudConfigJob, cloudJob} {
		if _, ok := wf.Jobs[name]; !ok {
			return nil, fmt.Errorf("no %s job", name)
		}
	}
	return wf.Jobs, nil
}

// cloudJobViolations returns how the workflow's cloud jobs depart from this:
// the acceptance job runs on the configuration job's verdict and nothing else,
// on a hosted runner, never for a fork, and no failure in either job is hidden.
func cloudJobViolations(src []byte) ([]string, error) {
	jobs, err := cloudJobs(src)
	if err != nil {
		return nil, err
	}
	var bad []string
	for name, wantIf := range map[string]string{cloudConfigJob: cloudConfigIf, cloudJob: cloudIf} {
		job := jobs[name]
		if got := strings.Join(strings.Fields(job.If), " "); got != wantIf {
			bad = append(bad, fmt.Sprintf("job %s: if is %q, want %q", name, got, wantIf))
		}
		if !slices.Equal(job.RunsOn, []string{"ubuntu-latest"}) {
			bad = append(bad, fmt.Sprintf("job %s: runs-on %v, want ubuntu-latest only", name, job.RunsOn))
		}
		if job.ContinueOnError != nil {
			bad = append(bad, fmt.Sprintf("job %s: has continue-on-error", name))
		}
		for i, st := range job.Steps {
			if st.ContinueOnError != nil {
				bad = append(bad, fmt.Sprintf("job %s step %d: has continue-on-error", name, i+1))
			}
			if st.If != "" {
				bad = append(bad, fmt.Sprintf("job %s step %d: has an if, so the job can pass without it", name, i+1))
			}
			if strings.Contains(st.Run, "||") {
				bad = append(bad, fmt.Sprintf("job %s step %d: `||` hides a failure", name, i+1))
			}
		}
	}
	if needs := jobs[cloudJob].Needs; !slices.Equal(needs, jobNeeds{cloudConfigJob}) {
		bad = append(bad, fmt.Sprintf("job %s: needs %v, want %s", cloudJob, needs, cloudConfigJob))
	}
	if got := jobs[cloudConfigJob].Outputs["run"]; got != "${{ steps.config.outputs.run }}" {
		bad = append(bad, fmt.Sprintf("job %s: the run output is %q, not the config step's", cloudConfigJob, got))
	}
	targets := 0
	for _, st := range jobs[cloudJob].Steps {
		if runsMakeTarget(st.Run, cloudTarget) {
			targets++
		}
	}
	if targets != 1 {
		bad = append(bad, fmt.Sprintf("job %s: %d steps run make %s, want one", cloudJob, targets, cloudTarget))
	}
	return bad, nil
}

// cloudConfigStep returns the configuration job's deciding step.
func cloudConfigStep(t *testing.T, src []byte) cloudWorkflowStep {
	t.Helper()
	jobs, err := cloudJobs(src)
	if err != nil {
		t.Fatalf("%s: %v", amdsevWorkflowFile, err)
	}
	steps := jobs[cloudConfigJob].Steps
	i := slices.IndexFunc(steps, func(st cloudWorkflowStep) bool { return st.ID == "config" })
	if i < 0 {
		t.Fatalf("%s: job %s has no step with id config", amdsevWorkflowFile, cloudConfigJob)
	}
	return steps[i]
}

// runCloudConfig runs the deciding step's script in the repository with vars
// and nothing of this process's environment but PATH. It returns what the
// script printed, the path of its step output and whether it failed.
func runCloudConfig(t *testing.T, script string, vars ...string) (out, output string, failed bool) {
	t.Helper()
	tmp := t.TempDir()
	output = filepath.Join(tmp, "output")
	env := append([]string{
		"PATH=" + os.Getenv("PATH"), "GITHUB_OUTPUT=" + output, "GITHUB_STEP_SUMMARY=" + filepath.Join(tmp, "summary"),
	}, vars...)
	out, failed = runStepScript(t, script, repoRoot(t), env)
	return out, output, failed
}

func TestAMDSEVWorkflow_CloudJobSkipsOnlyOnTheConfigVerdict(t *testing.T) {
	src := readRepoFile(t, amdsevWorkflowFile)
	bad, err := cloudJobViolations([]byte(src))
	if err != nil {
		t.Fatalf("%s: %v", amdsevWorkflowFile, err)
	}
	for _, b := range bad {
		t.Errorf("%s: %s", amdsevWorkflowFile, b)
	}

	// Each mutation edits the first match of old after the named job's key.
	const makeRun = "run: make " + cloudTarget
	for _, m := range []struct{ name, job, old, new string }{
		{"no fork guard on the configuration job", cloudConfigJob, "    if: " + cloudConfigIf + "\n", ""},
		{"no fork guard on the acceptance job", cloudJob, " && (" + cloudForkGuard + ")", ""},
		{"always()", cloudJob, "if: ${{ needs.", "if: ${{ always() && needs."},
		{"no needs", cloudJob, "    needs: " + cloudConfigJob + "\n", ""},
		{"a self-hosted configuration job", cloudConfigJob, "[ubuntu-latest]", "[self-hosted, amd-sev-snp]"},
		{"a self-hosted acceptance job", cloudJob, "[ubuntu-latest]", "[self-hosted, amd-sev-snp]"},
		{"a verdict that is not the step's", cloudConfigJob, "${{ steps.config.outputs.run }}", "true"},
		{"no target", cloudJob, makeRun, "run: make help"},
		{"|| true", cloudJob, makeRun, makeRun + " || true"},
		{"continue-on-error on the target step", cloudJob, makeRun, makeRun + "\n        continue-on-error: true"},
		{"continue-on-error on the acceptance job", cloudJob, "    timeout-minutes:", "    continue-on-error: true\n    timeout-minutes:"},
		{"a condition on the target step", cloudJob, makeRun, makeRun + "\n        if: github.event_name == 'schedule'"},
	} {
		t.Run(m.name, func(t *testing.T) {
			before, job, ok := strings.Cut(src, "\n  "+m.job+":\n")
			mutated := strings.Replace(job, m.old, m.new, 1)
			if !ok || mutated == job {
				t.Fatalf("the mutation changed nothing: no %q in job %s", m.old, m.job)
			}
			bad, err := cloudJobViolations([]byte(before + "\n  " + m.job + ":\n" + mutated))
			if err != nil {
				t.Fatal(err)
			}
			if len(bad) == 0 {
				t.Error("the mutated workflow has no violation")
			}
		})
	}

	script := cloudConfigStep(t, []byte(src)).Run
	for _, tc := range []struct {
		name, verdict string
		notice        bool
		vars          []string
	}{
		{"not configured", "false", true, nil},
		{"configured", "true", false, []string{cloudAccountVar + "=account", cloudCeilingVar + "=ceiling"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, output, failed := runCloudConfig(t, script, tc.vars...)
			if failed {
				t.Fatalf("the config step failed:\n%s", out)
			}
			outs, err := stepOutputs(output)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(outs["run"], []string{tc.verdict}) {
				t.Errorf("the config step wrote run=%v, want %s once", outs["run"], tc.verdict)
			}
			if got := strings.Contains(out, "::notice"); got != tc.notice {
				t.Errorf("a notice was printed: %v, want %v\n%s", got, tc.notice, out)
			}
		})
	}
}

// The two variables reach the script through the step's env, so a value is
// data to it: never parsed as shell, printed, or able to add a step output.
func TestAMDSEVWorkflow_CloudVariablesReachTheScriptAsData(t *testing.T) {
	src := []byte(readRepoFile(t, amdsevWorkflowFile))
	step := cloudConfigStep(t, src)
	for _, name := range []string{cloudAccountVar, cloudCeilingVar} {
		if want := "${{ vars." + name + " }}"; step.Env[name] != want {
			t.Errorf("the config step's env %s is %q, want %q", name, step.Env[name], want)
		}
	}
	jobs, err := cloudJobs(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{cloudConfigJob, cloudJob} {
		for i, st := range jobs[name].Steps {
			if strings.Contains(st.Run, "${{") {
				t.Errorf("job %s step %d interpolates an expression into its script: %q", name, i+1, st.Run)
			}
		}
	}

	marker := t.TempDir()
	for i, value := range hostileValues(marker) {
		account, ceiling := cloudAccountVar+"="+value, cloudCeilingVar+"="+value
		for _, tc := range []struct {
			name   string
			vars   []string
			output string // the whole step output; empty when the script must fail
		}{
			{"both", []string{account, ceiling}, "run=true\n"},
			{"only the account", []string{account}, ""},
			{"only the ceiling", []string{ceiling}, ""},
		} {
			context := fmt.Sprintf("payload %d in %s", i, tc.name)
			out, output, failed := runCloudConfig(t, step.Run, tc.vars...)
			requireNoMarkers(t, marker, context, out)
			if wantFail := tc.output == ""; failed != wantFail {
				t.Errorf("%s: failed %v, want %v\n%s", context, failed, wantFail, out)
			}
			if strings.Contains(out, value) || strings.Contains(out, marker) {
				t.Errorf("%s: the script printed the value:\n%s", context, out)
			}
			b, err := os.ReadFile(output)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if string(b) != tc.output {
				t.Errorf("%s: step output %q, want %q", context, b, tc.output)
			}
		}
	}
}
