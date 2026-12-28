package buildgates

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// The job-level conditions that split release.yml between the two tag shapes.
const (
	rootTagJobIf   = "startsWith(github.ref, 'refs/tags/v')"
	moduleTagJobIf = "startsWith(github.ref, 'refs/tags/backends/')"
)

type releaseStep struct {
	Uses string            `yaml:"uses"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

type releaseJob struct {
	If    string        `yaml:"if"`
	Needs []string      `yaml:"needs"`
	Steps []releaseStep `yaml:"steps"`
}

type releaseWorkflow struct {
	On struct {
		Push struct {
			Tags []string `yaml:"tags"`
		} `yaml:"push"`
	} `yaml:"on"`
	Jobs map[string]releaseJob `yaml:"jobs"`
}

func loadReleaseWorkflow(t *testing.T) releaseWorkflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read release.yml: %v", err)
	}
	var wf releaseWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	if len(wf.Jobs) < 5 {
		t.Fatalf("release.yml has %d jobs; the discovery is broken", len(wf.Jobs))
	}
	return wf
}

// tagTriggers reports whether a push of tag starts release.yml. A tag filter's
// * stops at /, as path.Match's does.
func tagTriggers(t *testing.T, filters []string, tag string) bool {
	t.Helper()
	for _, f := range filters {
		ok, err := path.Match(f, tag)
		if err != nil {
			t.Fatalf("release.yml tag filter %q: %v", f, err)
		}
		if ok {
			return true
		}
	}
	return false
}

// jobRuns evaluates a job-level condition of release.yml for a pushed ref.
// Only the conditions the workflow uses are understood.
func jobRuns(t *testing.T, name, cond, ref string) bool {
	t.Helper()
	switch cond {
	case "":
		return true
	case rootTagJobIf:
		return strings.HasPrefix(ref, "refs/tags/v")
	case moduleTagJobIf:
		return strings.HasPrefix(ref, "refs/tags/backends/")
	}
	t.Fatalf("job %s has condition %q, which this gate does not understand", name, cond)
	return false
}

// runsAfterVerify reports whether a job runs for ref: its own condition holds
// and every job it needs, directly or through another, runs too.
func runsAfterVerify(t *testing.T, wf releaseWorkflow, name, ref string) bool {
	t.Helper()
	j := wf.Jobs[name]
	if !jobRuns(t, name, j.If, ref) {
		return false
	}
	for _, n := range j.Needs {
		if !runsAfterVerify(t, wf, n, ref) {
			return false
		}
	}
	return true
}

func consumerCheckStep(t *testing.T, name string, j releaseJob) releaseStep {
	t.Helper()
	for _, s := range j.Steps {
		if strings.Contains(s.Run, "make consumer-check") {
			return s
		}
	}
	t.Fatalf("job %s runs no make consumer-check", name)
	return releaseStep{}
}

// A root tag runs Verify, Gate, Integration, Consumer and Publish and no module
// job; a backend module tag runs only Module consumer.
func TestReleaseWorkflow_ModuleTags(t *testing.T) {
	wf := loadReleaseWorkflow(t)
	root := repoRoot(t)
	var modules []string
	for _, d := range surfaceModuleDirs(t, root)[1:] {
		rel, err := filepath.Rel(root, d)
		if err != nil {
			t.Fatal(err)
		}
		modules = append(modules, filepath.ToSlash(rel))
	}
	if len(modules) == 0 {
		t.Fatal("Makefile: BACKEND_MODULES is empty")
	}

	tags := []string{"v1.2.3"}
	for _, m := range modules {
		tags = append(tags, m+"/v1.2.3")
	}
	for _, tag := range tags {
		if !tagTriggers(t, wf.On.Push.Tags, tag) {
			t.Errorf("a push of tag %s does not start release.yml (tags: %v)", tag, wf.On.Push.Tags)
		}
	}

	if got := wf.Jobs["verify"].If; got != rootTagJobIf {
		t.Errorf("verify runs if %q, want %q", got, rootTagJobIf)
	}
	modJobs := 0
	for name, j := range wf.Jobs {
		if j.If == moduleTagJobIf {
			modJobs++
			if name != "module-consumer" {
				t.Errorf("job %s runs on backend module tags; only module-consumer may", name)
			}
		}
	}
	if modJobs != 1 {
		t.Errorf("%d jobs run on backend module tags, want module-consumer alone", modJobs)
	}

	for _, name := range []string{"verify", "gate", "integration", "consumer"} {
		if _, ok := wf.Jobs[name]; !ok {
			t.Fatalf("release.yml has no %s job", name)
		}
	}
	for name := range wf.Jobs {
		onRoot := runsAfterVerify(t, wf, name, "refs/tags/v1.2.3")
		onModule := runsAfterVerify(t, wf, name, "refs/tags/"+modules[0]+"/v1.2.3")
		if onRoot == onModule {
			t.Errorf("job %s runs on a root tag: %v, on a backend module tag: %v; want exactly one", name, onRoot, onModule)
		}
		if onModule != (name == "module-consumer") {
			t.Errorf("job %s runs on a backend module tag: %v", name, onModule)
		}
	}

	c := consumerCheckStep(t, "consumer", wf.Jobs["consumer"])
	if c.Env["TAG"] != "${{ needs.verify.outputs.tag }}" || c.Env["MODULE"] != "" || strings.Contains(c.Run, "MODULE") {
		t.Errorf("the root Consumer step changed: env %v, run %q", c.Env, c.Run)
	}
}

// The Module consumer step, run with a stand-in make, hands consumer-check the
// module and version the tag names, fails when consumer-check fails, and
// without running make refuses a root tag, a tag with no module or a nested
// one, a version that does not start with v, and shell characters.
func TestReleaseWorkflow_ModuleConsumerStep(t *testing.T) {
	wf := loadReleaseWorkflow(t)
	step := consumerCheckStep(t, "module-consumer", wf.Jobs["module-consumer"])
	if strings.Contains(step.Run, "${{") {
		t.Fatalf("the Module consumer step expands an expression into its script; the ref must reach it only through GITHUB_REF:\n%s", step.Run)
	}

	bin := t.TempDir()
	fakeMake := "#!/bin/sh\nprintf 'MODULE=%s TAG=%s %s\\n' \"$MODULE\" \"$TAG\" \"$*\" >> \"$MAKE_LOG\"\nexit \"${MAKE_RC:-0}\"\n"
	if err := os.WriteFile(filepath.Join(bin, "make"), []byte(fakeMake), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(ref, rc string) (string, error) {
		log := filepath.Join(t.TempDir(), "make.log")
		cmd := exec.Command("bash", "-e", "-c", step.Run)
		cmd.Env = []string{
			"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"GITHUB_REF=" + ref,
			"MAKE_LOG=" + log,
			"MAKE_RC=" + rc,
		}
		out, err := cmd.CombinedOutput()
		got, rerr := os.ReadFile(log)
		if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			t.Fatal(rerr)
		}
		if err != nil {
			t.Logf("%s: %s", ref, strings.TrimSpace(string(out)))
		}
		return string(got), err
	}

	got, err := run("refs/tags/backends/tpm/v0.14.0-alpha", "0")
	if err != nil {
		t.Fatalf("backends/tpm/v0.14.0-alpha: step failed: %v", err)
	}
	if want := "MODULE=backends/tpm TAG=v0.14.0-alpha consumer-check\n"; got != want {
		t.Fatalf("backends/tpm/v0.14.0-alpha ran make as %q, want %q", got, want)
	}

	if got, err := run("refs/tags/backends/tpm/v0.14.0-alpha", "2"); err == nil {
		t.Fatalf("a failing consumer-check did not fail the step (make ran as %q)", got)
	}

	for _, ref := range []string{
		"refs/tags/v0.14.0-alpha",
		"refs/tags/backends/v0.14.0-alpha",
		"refs/tags/backends/tpm/sub/v0.14.0-alpha",
		"refs/tags/backends/tpm/0.14.0",
		"refs/tags/backends/tpm/v0.14.0;true",
		"refs/tags/backends/$(true)/v0.14.0",
	} {
		got, err := run(ref, "0")
		if err == nil {
			t.Errorf("%s: the step accepted it", ref)
		}
		if got != "" {
			t.Errorf("%s: make ran as %q", ref, got)
		}
	}
}
