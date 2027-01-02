package buildgates

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// Image builds that download modules pass the inherited GOPROXY on as
// GO_BUILD_PROXY, with no forge credential; with GOPROXY unset or empty the
// Dockerfile's default, the public module proxy, applies.
// itBuildMakeCall builds the integration image alone (ci-template v1.85.2):
// its stage is FROM base and fetches no module, so it takes no proxy.
const (
	imageBuildMakeCall     = `make docker-build GO_BUILD_PROXY="${GOPROXY:-}"`
	toolchainBuildMakeCall = `make docker-build-toolchain GO_BUILD_PROXY="${GOPROXY:-}"`
	itBuildMakeCall        = `make docker-build-it IT_IMAGE="$IT_IMAGE"`
	buildProxyArg          = ` GO_BUILD_PROXY="${GOPROXY:-}"`
	// publishCall builds the toolchain image, when the registry lacks it, with
	// the make arguments that follow; the family may be named.
	publishCall          = `scripts/ci-image-cache.sh publish` + buildProxyArg
	publishToolchainCall = `scripts/ci-image-cache.sh publish toolchain` + buildProxyArg
	// publishModuleEnvCall is the one image build toolchainImageWorkflow may
	// run, and no other workflow may: it passes the module settings the runner
	// injects by a private file, not as GO_BUILD_PROXY.
	publishModuleEnvCall = `scripts/ci-image-cache.sh publish MODULE_ENV_FILE="$RUNNER_TEMP/gomodauth.env"`
)

const (
	nightlyWorkflow        = ".github/workflows/nightly.yml"
	scansWorkflow          = ".github/workflows/scans.yml"
	toolchainImageWorkflow = ".github/workflows/toolchain-image.yml"
	// scansTearDown is the one line of scansWorkflow that may name gomodauth:
	// it deletes the file, and no step there writes or reads one.
	scansTearDown = `        run: rm -f "$RUNNER_TEMP/gomodauth.env" it-image.tar` + "\n"
)

// The lines of toolchainImageWorkflow that may name gomodauth, once each: they
// create the file, add the module settings to it, pass it to the one publish
// call and remove it.
const (
	moduleEnvCreate   = `          ( umask 077; : > "$RUNNER_TEMP/gomodauth.env"`
	moduleEnvAppend   = `              if [ -n "${!v:-}" ]; then printf '%s=%s\n' "$v" "${!v}" >> "$RUNNER_TEMP/gomodauth.env"; fi`
	moduleEnvPublish  = `          ` + publishModuleEnvCall
	moduleEnvTearDown = `        run: rm -f "$RUNNER_TEMP/gomodauth.env"`
)

// imageBuildCommand matches a command that builds an image: a docker-build make
// target, docker build itself, or the cache script's publish. Its group matches
// for "publish it", which publishes an image the run has already built.
var imageBuildCommand = regexp.MustCompile(`docker-build|\bdocker(?:\s+(?:-\S+|buildx|image|compose|builder))*\s+build(?:[\s;&|)"']|$)|ci-image-cache\.sh["']?\s+publish\b(\s+it(?:[\s;&|)]|$))?`)

// scriptLines splits a step's script into lines as the shell reads them: a line
// that ends in an unescaped backslash and the line after it are one. The blanks
// around the break become one space. A comment line continues nothing.
func scriptLines(script string) []string {
	var lines []string
	continued := false
	for _, line := range strings.Split(script, "\n") {
		if continued {
			last := lines[len(lines)-1]
			head, tail := strings.TrimRight(last, " \t"), strings.TrimLeft(line, " \t")
			// A "#" may open a comment, which ends at the break: the space
			// keeps its last word apart from the command on the next line.
			if head != last || tail != line || strings.Contains(head, "#") {
				head += " "
			}
			lines[len(lines)-1] = head + tail
		} else {
			lines = append(lines, line)
		}
		last := lines[len(lines)-1]
		text := strings.TrimRight(last, `\`)
		continued = (len(last)-len(text))%2 == 1 && !strings.HasPrefix(strings.TrimSpace(last), "#")
		if continued {
			lines[len(lines)-1] = strings.TrimSuffix(last, `\`)
		}
	}
	return lines
}

// imageBuilds counts the image builds in one of a script's scriptLines. A
// comment line builds nothing.
func imageBuilds(line string) int {
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return 0
	}
	n := 0
	for _, m := range imageBuildCommand.FindAllStringSubmatch(line, -1) {
		if m[1] == "" {
			n++
		}
	}
	return n
}

// imageBuildsTakeTheProxy reports whether each of the n image builds in line is
// one of the calls above, with no other GO_BUILD_PROXY beside it.
func imageBuildsTakeTheProxy(line string, n int) bool {
	proxied := 0
	for _, call := range []string{imageBuildMakeCall, toolchainBuildMakeCall, publishCall, publishToolchainCall} {
		proxied += strings.Count(line, call)
	}
	return proxied+strings.Count(line, itBuildMakeCall) == n && strings.Count(line, "GO_BUILD_PROXY") == proxied
}

// proxyBuildCall is the proxied make call a workflow carries: both stages
// (release.yml), or the toolchain alone (ci.yml since v1.86.0, whose
// integration family runs itBuildMakeCall).
func proxyBuildCall(wf string) string {
	if strings.Contains(wf, imageBuildMakeCall) {
		return imageBuildMakeCall
	}
	return toolchainBuildMakeCall
}

// hostedRunner is the runner label every job in hostedWorkflows takes unless
// templateRunners names the job: no self-hosted label, no label list and no
// expression that picks a runner by event.
const hostedRunner = "ubuntu-latest"

// The runs-on expressions of the CI template's own jobs. On github.com
// dockerRunner and gateRunner take the label list preflight outputs, GitHub-hosted
// or self-hosted; off github.com each takes its forge label. preflight itself
// is GitHub-hosted on every event.
const (
	// preflightRunner (v1.76): ubuntu-latest on every event. The v1.66
	// CI_RUNNER_POOL=balanced placement and the CI_PREFLIGHT_RUNS_ON
	// fallback are withdrawn from preflight.
	preflightRunner = `ubuntu-latest`
	// preflightRunsOnLine is preflight's runs-on line in ci.yml.
	preflightRunsOnLine = "    runs-on: " + preflightRunner + "   # v1.76"
	// preflightBalancedLine is preflight's v1.66 runs-on, which v1.76
	// withdrew: self-hosted under CI_RUNNER_POOL=balanced.
	preflightBalancedLine = "    runs-on: ${{ vars.CI_RUNNER_POOL == 'balanced' && (github.server_url == 'https://github.com' && github.event_name == 'push' && github.ref == 'refs/heads/main' && vars.CI_MAIN_RUNNER_LABEL && vars.CI_MAIN_RUNNER_LABEL_DOCKER && 'ubuntu-latest' || github.server_url == 'https://github.com' && ((github.event_name == 'push' && github.ref == 'refs/heads/main') || (github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name == github.repository) || github.event_name == 'merge_group') && fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '[\"self-hosted\",\"linux\",\"x64\",\"bigdisk\"]') || 'ubuntu-latest') || 'ubuntu-latest' }}   # v1.66"
	dockerRunner          = `${{ github.server_url == 'https://github.com' && fromJSON(needs.preflight.outputs.runner_docker) || 'bigdisk' }}`
	gateRunner            = `${{ github.server_url == 'https://github.com' && fromJSON(needs.preflight.outputs.runner || '"ubuntu-latest"') || 'ci-gate' }}`
	// releaseRunner is publish-images' label list; its if runs it on
	// github.com only when RELEASE_RUNNER is true (ci_tiers_test.go).
	releaseRunner = "[self-hosted linux x64 release]"
	// templateHarnessRunner (v1.78) is the template-harness job's runs-on:
	// ubuntu-latest, which has python3, on github.com; the batch label on
	// another forge. The v1.80 gitleaks job takes the same value.
	templateHarnessRunner = `${{ github.server_url == 'https://github.com' && 'ubuntu-latest' || 'batch' }}`
	// templateHarnessJob is the v1.78 job that runs the template harness.
	templateHarnessJob = "template-harness"
)

// templateRunners names, per workflow, the jobs that take the template's
// runs-on or preflight's runner selection rather than hostedRunner, each with
// the one value it must have.
var templateRunners = map[string]map[string]string{
	".github/workflows/ci.yml": {
		"preflight": preflightRunner, "ci-gate": gateRunner, "publish-images": releaseRunner,
		"lint": dockerRunner, "lint-gates": dockerRunner, "image": dockerRunner,
		"integration": dockerRunner, "soak": dockerRunner, "fips": dockerRunner,
		"cross-build": dockerRunner, "runtimesecret": dockerRunner, "coverage": dockerRunner,
		// v1.85: integration-image builds the integration image once on
		// preflight's docker runner; toolchain and publish-integration-image
		// are hosted (hostedRunner).
		"integration-image": dockerRunner,
		templateHarnessJob:  templateHarnessRunner,
		gitleaksJob:         templateHarnessRunner, // v1.80: hosted, as template-harness
	},
}

// wantRunsOn is the one runs-on a job of a workflow whose template jobs are
// runners may take.
func wantRunsOn(runners map[string]string, job string) string {
	if r, ok := runners[job]; ok {
		return r
	}
	return hostedRunner
}

// moduleVariables are the module settings an image-build workflow leaves alone.
var moduleVariables = []string{"GOPROXY", "GOPRIVATE", "GONOPROXY", "GONOSUMDB"}

// goEnvSet matches a workflow line that sets one of the module variables with
// a shell assignment or export. The assignment may follow a quote, as in
// echo "GOPROXY=direct" >> "$GITHUB_ENV", a \n in a printf format, or an option
// joined to it, such as --env= or -e. It does not match a longer name that ends
// in one of the variables, nor env keys: moduleEnvViolations reads those from
// the parsed workflow.
var goEnvSet = regexp.MustCompile(`(?:^|[\s;&|("']|\\n)(?:--[\w-]+=|-[A-Za-z]*e=?)?(?:` + strings.Join(moduleVariables, "|") + `)=`)

// imageBuildWorkflows are the workflows that build an image.
// TestNoOtherWorkflowBuildsAnImage refuses a build in any other.
var imageBuildWorkflows = []string{
	".github/workflows/ci.yml", ".github/workflows/release.yml",
	nightlyWorkflow, scansWorkflow, toolchainImageWorkflow,
}

var hostedWorkflows = []string{".github/workflows/ci.yml", ".github/workflows/release.yml"}

// hostedRunnerViolations lists every job in one workflow whose runs-on is
// not the GitHub-hosted runner, or for a job runners names, not that value.
func hostedRunnerViolations(src []byte, runners map[string]string) ([]string, error) {
	var wf proxyWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	var bad []string
	for name, job := range wf.Jobs {
		// v1.81: the failure-issue call job runs a reusable workflow and
		// has no runs-on of its own.
		if isFailureIssueCall(name, job.Uses) && job.RunsOn == nil {
			continue
		}
		want := wantRunsOn(runners, name)
		ok := fmt.Sprint(job.RunsOn) == want
		if strings.HasPrefix(want, "[") {
			// A string, or a label that holds a space, prints as the list does.
			labels, isList := job.RunsOn.([]any)
			ok = ok && isList && len(labels) == len(strings.Fields(want))
		}
		if !ok {
			bad = append(bad, fmt.Sprintf("job %s: runs-on %#v, want %s", name, job.RunsOn, want))
		}
	}
	if len(wf.Jobs) == 0 {
		bad = append(bad, "no jobs; the check would check nothing")
	}
	slices.Sort(bad)
	return bad, nil
}

// TestEveryJobRunsOnItsExpectedRunner checks that each job of hostedWorkflows
// takes the runs-on templateRunners gives it, or hostedRunner when it has no
// entry there, and that every entry names a job of its workflow. The
// failure-issue call job, which has no runs-on, is exempt.
func TestEveryJobRunsOnItsExpectedRunner(t *testing.T) {
	for _, f := range hostedWorkflows {
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		bad, err := hostedRunnerViolations(src, templateRunners[f])
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, b := range bad {
			t.Errorf("%s: %s", f, b)
		}
		var wf proxyWorkflow
		if err := yaml.Unmarshal(src, &wf); err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for job := range templateRunners[f] {
			if _, ok := wf.Jobs[job]; !ok {
				t.Errorf("%s: templateRunners allows job %s a runner of its own, and the workflow has no such job", f, job)
			}
		}
	}
}

// TestEveryJobRunsOnItsExpectedRunner_RefusesWhatItMustRefuse pins that a job
// of the real workflows that takes hostedRunner is refused on a self-hosted
// label, the event-picked pool or an expression that picks by server.
func TestEveryJobRunsOnItsExpectedRunner_RefusesWhatItMustRefuse(t *testing.T) {
	for _, f := range hostedWorkflows {
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		wf := string(src)
		for _, tc := range []struct{ name, new string }{
			{"job on a self-hosted label", "runs-on: self-hosted\n"},
			{"job on the event-picked pool", "runs-on: " + poolRunner + "\n"},
			{"job on a server_url choice", "runs-on: ${{ github.server_url == 'https://github.com' && 'ubuntu-latest' || 'batch' }}\n"},
		} {
			t.Run(filepath.Base(f)+"/"+tc.name, func(t *testing.T) {
				old := "runs-on: " + hostedRunner + "\n"
				i := strings.Index(wf, old)
				if i < 0 {
					t.Fatalf("%s no longer contains %q; update this case", f, old)
				}
				bad, err := hostedRunnerViolations([]byte(wf[:i]+tc.new+wf[i+len(old):]), templateRunners[f])
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if len(bad) == 0 {
					t.Fatal("no violation; want a refusal")
				}
			})
		}
	}
}

// TestEveryJobRunsOnItsExpectedRunner_RefusesATemplateJobOffItsRunner pins the
// jobs templateRunners names in ci.yml to their one runs-on each: another
// label, the event-picked pool or another job's expression is refused.
func TestEveryJobRunsOnItsExpectedRunner_RefusesATemplateJobOffItsRunner(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ciWorkflowFile))
	if err != nil {
		t.Fatalf("read %s: %v", ciWorkflowFile, err)
	}
	wf := string(src)
	for _, tc := range []struct{ name, old, new string }{
		{"preflight on a bare self-hosted label", preflightRunsOnLine, "    runs-on: self-hosted"},
		{"preflight on the docker runner", preflightRunsOnLine, "    runs-on: " + dockerRunner},
		{"preflight self-hosted with the pool unset", preflightRunsOnLine, "    runs-on: ${{ github.server_url == 'https://github.com' && fromJSON(vars.CI_PREFLIGHT_RUNS_ON || '[\"self-hosted\",\"linux\",\"x64\",\"bigdisk\"]') || 'ubuntu-latest' }}"},
		// v1.76: the v1.66 balanced runs-on is withdrawn from preflight.
		{"preflight back on the balanced runs-on", preflightRunsOnLine, preflightBalancedLine},
		{"image jobs on the pool", dockerRunner, poolRunner},
		{"image jobs on a bare self-hosted label", dockerRunner, "self-hosted"},
		{"image jobs on the hosted label", dockerRunner, hostedRunner},
		{"gate on the docker runner", gateRunner, dockerRunner},
		{"publish-images off the release label", "[self-hosted, linux, x64, release]", "[self-hosted, linux, x64]"},
		// v1.81: the runs-on exemption holds for the failure-issue call only.
		{"failure-issue calls another workflow", "    uses: ./.github/workflows/failure-issue.yml\n", "    uses: ./.github/workflows/other.yml\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(wf, tc.old) {
				t.Fatalf("%s no longer contains %q; update this case", ciWorkflowFile, tc.old)
			}
			bad, err := hostedRunnerViolations([]byte(strings.ReplaceAll(wf, tc.old, tc.new)), templateRunners[ciWorkflowFile])
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(bad) == 0 {
				t.Fatal("no violation; want a refusal")
			}
		})
	}

	// Each exception allows its job one runner: with every other job on its
	// own, the job on any other runner is the one violation.
	runners := templateRunners[ciWorkflowFile]
	releaseLabels := []any{"self-hosted", "linux", "x64", "release"}
	allowed := func(job string) any {
		if runners[job] == releaseRunner {
			return releaseLabels
		}
		return runners[job]
	}
	for job := range runners {
		t.Run("only "+job+" off its runner", func(t *testing.T) {
			for _, runsOn := range []any{
				allowed(job), hostedRunner, "self-hosted", poolRunner, dockerRunner, gateRunner, templateHarnessRunner,
				releaseLabels, releaseRunner, []any{"self-hosted", "linux x64", "release"}, []any{"self-hosted", "linux", "x64"},
			} {
				jobs := map[string]any{}
				for name := range runners {
					jobs[name] = map[string]any{"runs-on": allowed(name)}
				}
				jobs[job] = map[string]any{"runs-on": runsOn}
				src, err := yaml.Marshal(map[string]any{"jobs": jobs})
				if err != nil {
					t.Fatalf("marshal: %v", err)
				}
				bad, err := hostedRunnerViolations(src, runners)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if reflect.DeepEqual(runsOn, allowed(job)) {
					if len(bad) != 0 {
						t.Errorf("runs-on %#v: violations %q, want none", runsOn, bad)
					}
				} else if len(bad) != 1 || !strings.HasPrefix(bad[0], "job "+job+":") {
					t.Errorf("runs-on %#v: violations %q, want one, of job %s", runsOn, bad, job)
				}
			}
		})
	}
}

// poolRunner is the event-picked self-hosted form ci.yml's lint and
// lint-gates jobs once took: the check refuses it on every job.
const poolRunner = `${{ ((github.event_name == 'push' && github.ref == 'refs/heads/main') || (github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name == github.repository)) && fromJSON('["self-hosted","linux","x64"]') || 'ubuntu-latest' }}`

// TestEveryJobRunsOnItsExpectedRunner_NoPoolException pins that a job with no
// entry in the runners map, lint and lint-gates included, may take no
// self-hosted runner in any form. In ci.yml templateRunners does name both.
func TestEveryJobRunsOnItsExpectedRunner_NoPoolException(t *testing.T) {
	workflow := func(lint, lintGates, image any) []byte {
		src, err := yaml.Marshal(map[string]any{"jobs": map[string]any{
			"lint":       map[string]any{"runs-on": lint},
			"lint-gates": map[string]any{"runs-on": lintGates},
			"image":      map[string]any{"runs-on": image},
		}})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return src
	}
	for _, tc := range []struct {
		name                   string
		lint, lintGates, image any
		want                   []string
	}{
		{"every job hosted", hostedRunner, hostedRunner, hostedRunner, nil},
		{"lint on the pool", poolRunner, hostedRunner, hostedRunner, []string{"job lint:"}},
		{"lint-gates on the pool", hostedRunner, poolRunner, hostedRunner, []string{"job lint-gates:"}},
		{"lint and lint-gates on the pool", poolRunner, poolRunner, hostedRunner, []string{"job lint-gates:", "job lint:"}},
		{"another job on the pool", hostedRunner, hostedRunner, poolRunner, []string{"job image:"}},
		{"bare self-hosted label", "self-hosted", hostedRunner, hostedRunner, []string{"job lint:"}},
		{"self-hosted label list", []any{"self-hosted", "linux", "x64"}, hostedRunner, hostedRunner, []string{"job lint:"}},
		{"hosted label in a list", []any{hostedRunner}, hostedRunner, hostedRunner, []string{"job lint:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := hostedRunnerViolations(workflow(tc.lint, tc.lintGates, tc.image), nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(bad) != len(tc.want) {
				t.Fatalf("violations %q, want %d starting %q", bad, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				if !strings.HasPrefix(bad[i], w) {
					t.Errorf("violation %q, want it to start %q", bad[i], w)
				}
			}
		})
	}
}

// emptyGoPrivate is the line of the exported-API diff step's env that clears
// GOPRIVATE.
const emptyGoPrivate = "          GOPRIVATE: ''"

type proxyWorkflow struct {
	Env  map[string]any      `yaml:"env"`
	Jobs map[string]proxyJob `yaml:"jobs"`
}

type proxyJob struct {
	RunsOn any            `yaml:"runs-on"`
	Uses   string         `yaml:"uses"`
	Env    map[string]any `yaml:"env"`
	// Container is an image name, or a map that may hold an env.
	Container any `yaml:"container"`
	Services  map[string]struct {
		Env map[string]any `yaml:"env"`
	} `yaml:"services"`
	Steps []proxyStep `yaml:"steps"`
}

type proxyStep struct {
	Name string         `yaml:"name"`
	Env  map[string]any `yaml:"env"`
	Run  string         `yaml:"run"`
}

// mayClearGoPrivate reports whether the step may set GOPRIVATE to the empty
// string: it runs the exported-API diff, which reads public modules and so
// takes no forge settings, and builds no image.
func (st proxyStep) mayClearGoPrivate() bool {
	return runsMakeTarget(st.Run, publicSurfaceTarget) && !st.buildsImage()
}

// buildsImage reports whether a command of the step's script builds an image.
func (st proxyStep) buildsImage() bool {
	return slices.ContainsFunc(scriptLines(st.Run), func(line string) bool { return imageBuilds(line) > 0 })
}

// moduleEnvViolations lists every module variable that is a key of an env map
// of the workflow, a job, a job's container or service, or a step. It reads
// the parsed maps, so the YAML style of a key makes no difference.
func moduleEnvViolations(wf proxyWorkflow) []string {
	var bad []string
	check := func(where string, env map[string]any, mayClearGoPrivate bool) {
		for _, name := range moduleVariables {
			v, ok := env[name]
			if !ok || (mayClearGoPrivate && name == "GOPRIVATE" && v == "") {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s: env sets %s; the image build takes the Dockerfile's default proxy", where, name))
		}
	}
	check("workflow", wf.Env, false)
	for _, name := range slices.Sorted(maps.Keys(wf.Jobs)) {
		job := wf.Jobs[name]
		check("job "+name, job.Env, false)
		if container, ok := job.Container.(map[string]any); ok {
			switch env := container["env"].(type) {
			case nil:
			case map[string]any:
				check("job "+name+" container", env, false)
			default:
				bad = append(bad, fmt.Sprintf("job %s container: env is %v, not a map; the check cannot read its keys", name, env))
			}
		}
		for _, service := range slices.Sorted(maps.Keys(job.Services)) {
			check("job "+name+" service "+service, job.Services[service].Env, false)
		}
		for i, st := range job.Steps {
			where := fmt.Sprintf("job %s step %d", name, i+1)
			if st.Name != "" {
				where += " (" + st.Name + ")"
			}
			check(where, st.Env, st.mayClearGoPrivate())
		}
	}
	return bad
}

// moduleEnvLineViolations lists the lines of toolchainImageWorkflow's text that
// name gomodauth and are not one of its accepted lines, or repeat one.
func moduleEnvLineViolations(text string) []string {
	accepted := map[string]bool{moduleEnvCreate: true, moduleEnvAppend: true, moduleEnvPublish: true, moduleEnvTearDown: true}
	var bad []string
	for i, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "gomodauth") {
			continue
		}
		if !accepted[line] {
			bad = append(bad, fmt.Sprintf("line %d: %q names gomodauth outside the lines that create, fill, publish with and remove the file, once each", i+1, strings.TrimSpace(line)))
		}
		accepted[line] = false
	}
	return bad
}

// imageBuildProxyViolations lists what in the workflow src, read from file,
// would take an image build off the runner wantRunsOn gives its job, or give it
// a module setting other than the inherited GOPROXY passed as GO_BUILD_PROXY.
// toolchainImageWorkflow takes publishModuleEnvCall in place of the proxied calls,
// and may name the credentials file on its accepted lines alone.
func imageBuildProxyViolations(file string, src []byte) ([]string, error) {
	runners := templateRunners[file]
	var bad []string
	text := string(src)
	if file == scansWorkflow {
		text = strings.ReplaceAll(text, scansTearDown, "")
	}
	if file == toolchainImageWorkflow {
		bad = append(bad, moduleEnvLineViolations(text)...)
	} else if strings.Contains(text, "gomodauth") {
		bad = append(bad, "names gomodauth; the image build takes GO_BUILD_PROXY, not the forge credentials")
	}
	if strings.Contains(string(src), "vars.GO_BUILD_PROXY") {
		bad = append(bad, "names vars.GO_BUILD_PROXY; the proxy comes from the inherited GOPROXY, not a repository variable")
	}
	var wf proxyWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	bad = append(bad, moduleEnvViolations(wf)...)
	for i, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if goEnvSet.MatchString(line) {
			bad = append(bad, fmt.Sprintf("line %d: %q sets a module variable; the image build takes the Dockerfile's default proxy", i+1, strings.TrimSpace(line)))
		}
		if strings.Contains(line, "insteadOf") {
			bad = append(bad, fmt.Sprintf("line %d: %q rewrites module URLs; the public module proxy serves the modules", i+1, strings.TrimSpace(line)))
		}
	}
	names := make([]string, 0, len(wf.Jobs))
	for name := range wf.Jobs {
		names = append(names, name)
	}
	slices.Sort(names)
	builds := 0
	for _, name := range names {
		job := wf.Jobs[name]
		for _, st := range job.Steps {
			if !st.buildsImage() {
				continue
			}
			builds++
			if want := wantRunsOn(runners, name); fmt.Sprint(job.RunsOn) != want {
				bad = append(bad, fmt.Sprintf("job %s: builds the image on runs-on %v, want %s", name, job.RunsOn, want))
			}
			for _, line := range scriptLines(st.Run) {
				n := imageBuilds(line)
				if n > 0 && file == toolchainImageWorkflow {
					if strings.TrimSpace(line) != publishModuleEnvCall {
						bad = append(bad, fmt.Sprintf("job %s: %q is not the one image build this workflow may run; want %s", name, strings.TrimSpace(line), publishModuleEnvCall))
					}
					continue
				}
				if n > 0 && !imageBuildsTakeTheProxy(line, n) {
					bad = append(bad, fmt.Sprintf("job %s: %q is not an image build that passes the inherited GOPROXY as its one GO_BUILD_PROXY; want %s, %s, %s or, for the integration image, %s with no GO_BUILD_PROXY", name, strings.TrimSpace(line), imageBuildMakeCall, toolchainBuildMakeCall, publishCall, itBuildMakeCall))
				}
			}
		}
	}
	if builds == 0 {
		bad = append(bad, "no step builds an image; the check would check nothing")
	}
	return bad, nil
}

func TestImageBuildUsesTheModuleProxy(t *testing.T) {
	for _, f := range imageBuildWorkflows {
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		bad, err := imageBuildProxyViolations(f, src)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, b := range bad {
			t.Errorf("%s: %s", f, b)
		}
	}
}

// TestImageBuildUsesTheModuleProxy_RefusesAToolchainBuildWithoutTheProxy pins the toolchain-only build's proxy.
func TestImageBuildUsesTheModuleProxy_RefusesAToolchainBuildWithoutTheProxy(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	wf := string(src)
	if !strings.Contains(wf, toolchainBuildMakeCall) {
		t.Fatalf("ci.yml no longer contains %q; update this test", toolchainBuildMakeCall)
	}
	for _, repl := range []string{"make docker-build-toolchain", `make docker-build-toolchain GO_BUILD_PROXY="${{ vars.GO_BUILD_PROXY }}"`} {
		bad, err := imageBuildProxyViolations(ciWorkflowFile, []byte(strings.ReplaceAll(wf, toolchainBuildMakeCall, repl)))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if len(bad) == 0 {
			t.Errorf("%q: no violation; want a refusal", repl)
		}
	}
}

// toolchainTargetViolations lists what is wrong with the docker-build-toolchain recipe.
func toolchainTargetViolations(mk string) []string {
	_, rest, ok := strings.Cut(mk, "\ndocker-build-toolchain:\n")
	if !ok {
		return []string{"no docker-build-toolchain target"}
	}
	var recipe []string
	for _, line := range strings.Split(rest, "\n") {
		if !strings.HasPrefix(line, "\t") {
			break
		}
		recipe = append(recipe, line)
	}
	r := strings.Join(recipe, "\n")
	var bad []string
	if !strings.Contains(r, "--target toolchain") {
		bad = append(bad, "the recipe does not build the toolchain stage (--target toolchain)")
	}
	if !strings.Contains(r, `if [ -n "$${GO_BUILD_PROXY:-}" ]; then set -- "$$@" `+proxySecretFlag+`; fi`) {
		bad = append(bad, "the recipe does not pass a set GO_BUILD_PROXY as the goproxy BuildKit secret")
	}
	if strings.Count(r, "--secret") != 1 {
		bad = append(bad, "the recipe passes a BuildKit secret other than goproxy; the image build takes GO_BUILD_PROXY, not the forge credentials")
	}
	for _, s := range []string{"gomodauth", "MODULE_ENV_FILE"} {
		if strings.Contains(r, s) {
			bad = append(bad, fmt.Sprintf("the recipe names %s; the image build takes GO_BUILD_PROXY, not the forge credentials", s))
		}
	}
	return bad
}

func TestToolchainBuildTargetUsesTheModuleProxy(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	mk := string(src)
	for _, b := range toolchainTargetViolations(mk) {
		t.Errorf("Makefile: %s", b)
	}
	for _, tc := range []struct{ name, old, new string }{
		{"proxy dropped", proxySecretFlag, `--label x=y`},
		{"proxy as a build argument", proxySecretFlag, `--build-arg "GO_BUILD_PROXY=$$GO_BUILD_PROXY"`},
		{"another secret", "\ndocker-build-toolchain:\n", "\ndocker-build-toolchain:\n\t@true --secret id=other\n"},
		{"credential staged again", "\ndocker-build-toolchain:\n", "\ndocker-build-toolchain:\n\t@true --secret id=gomodauth\n"},
		{"target renamed away", "\ndocker-build-toolchain:\n", "\ndocker-build-tools:\n"},
	} {
		if !strings.Contains(mk, tc.old) {
			t.Errorf("%s: the Makefile no longer contains %q; update this case", tc.name, tc.old)
			continue
		}
		if len(toolchainTargetViolations(strings.Replace(mk, tc.old, tc.new, 1))) == 0 {
			t.Errorf("%s: no violation; want a refusal", tc.name)
		}
	}
}

// TestModuleEnvViolations pins the levels and YAML styles the check reads env
// keys from, what a violation names, and the one step that may clear GOPRIVATE.
func TestModuleEnvViolations(t *testing.T) {
	const jobHead = "jobs:\n  a:\n    runs-on: ubuntu-latest\n"
	for _, tc := range []struct {
		name, src string
		want      []string // each "<where>: <variable>"
	}{
		{"no module variable", jobHead + "    container: golang\n    env: { GOFLAGS: -mod=mod }\n    steps:\n      - run: \"true\"\n", nil},
		{"workflow", "env: { GOPROXY: direct }\n" + jobHead, []string{"workflow: GOPROXY"}},
		{"job", jobHead + "    env:\n      GONOSUMDB: example.com\n", []string{"job a: GONOSUMDB"}},
		{"container", jobHead + "    container:\n      image: golang\n      env: { 'GONOPROXY': none }\n", []string{"job a container: GONOPROXY"}},
		{"service", jobHead + "    services:\n      db:\n        image: x\n        env:\n          GOPROXY: direct\n", []string{"job a service db: GOPROXY"}},
		{"unnamed step, inline", jobHead + "    steps:\n      - env: { GOPROXY: direct, GOPRIVATE: '' }\n        run: \"true\"\n", []string{"job a step 1: GOPROXY", "job a step 1: GOPRIVATE"}},
		{"named step, quoted key", jobHead + "    steps:\n      - run: \"true\"\n      - name: x\n        env:\n          \"GOPROXY\": direct\n", []string{"job a step 2 (x): GOPROXY"}},
		{"env shared through an alias", jobHead + "    steps:\n      - env: &e { GOPROXY: direct }\n      - env: *e\n", []string{"job a step 1: GOPROXY", "job a step 2: GOPROXY"}},
		{"API diff step clears GOPRIVATE", jobHead + "    steps:\n      - env: { \"GOPRIVATE\": \"\" }\n        run: make check-public-surface\n", nil},
		{"API diff step sets GOPRIVATE", jobHead + "    steps:\n      - env: { GOPRIVATE: example.com }\n        run: make check-public-surface\n", []string{"job a step 1: GOPRIVATE"}},
		{"API diff step clears GOPROXY", jobHead + "    steps:\n      - env: { GOPROXY: '' }\n        run: make check-public-surface\n", []string{"job a step 1: GOPROXY"}},
		{"API diff step that builds the image", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: |\n          make docker-build\n          make check-public-surface\n", []string{"job a step 1: GOPRIVATE"}},
		{"API diff step that publishes the image", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: |\n          scripts/ci-image-cache.sh publish GO_BUILD_PROXY=\"${GOPROXY:-}\"\n          make check-public-surface\n", []string{"job a step 1: GOPRIVATE"}},
		{"API diff step that runs docker build", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: |\n          docker build .\n          make check-public-surface\n", []string{"job a step 1: GOPRIVATE"}},
		{"API diff step that runs a split docker build", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: |\n          docker \\\n            build .\n          make check-public-surface\n", []string{"job a step 1: GOPRIVATE"}},
		{"API diff step that reads the image cache", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: |\n          # scripts/ci-image-cache.sh publish runs in another job\n          scripts/ci-image-cache.sh pull\n          make check-public-surface\n", nil},
		{"job of the API diff step clears GOPRIVATE", jobHead + "    env: { GOPRIVATE: '' }\n    steps:\n      - run: make check-public-surface\n", []string{"job a: GOPRIVATE"}},
		{"only the API diff step is exempt", jobHead + "    steps:\n      - env: { GOPRIVATE: '' }\n        run: make check-public-surface\n      - name: x\n        env:\n" + emptyGoPrivate + "\n        run: \"true\"\n", []string{"job a step 2 (x): GOPRIVATE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wf proxyWorkflow
			if err := yaml.Unmarshal([]byte(tc.src), &wf); err != nil {
				t.Fatalf("parse: %v", err)
			}
			var want []string
			for _, w := range tc.want {
				where, name, _ := strings.Cut(w, ": ")
				want = append(want, where+": env sets "+name+"; the image build takes the Dockerfile's default proxy")
			}
			if got := moduleEnvViolations(wf); !slices.Equal(got, want) {
				t.Errorf("violations %q, want %q", got, want)
			}
		})
	}

	var wf proxyWorkflow
	if err := yaml.Unmarshal([]byte(jobHead+"    container:\n      image: golang\n      env: ${{ fromJSON(vars.X) }}\n"), &wf); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := moduleEnvViolations(wf); len(got) != 1 || !strings.Contains(got[0], "not a map") {
		t.Errorf("container env from an expression: violations %q, want one that says it is not a map", got)
	}
}

// TestGoEnvSet pins the shell forms that set a module variable, and the lines
// that only read one or set another variable.
func TestGoEnvSet(t *testing.T) {
	for _, name := range moduleVariables {
		for _, tc := range []struct {
			line string
			want bool
		}{
			{`NAME=direct go mod download`, true},
			{`true;NAME=direct make x`, true},
			{`docker run --env NAME=direct x`, true},
			{`echo "NAME=direct" >> "$GITHUB_ENV"`, true},
			{`env "NAME=direct" make x`, true},
			{`printf 'NAME=direct\n' >> "$GITHUB_ENV"`, true},
			{`printf 'A=1\nNAME=direct\n' >> "$GITHUB_ENV"`, true},
			{`docker run --env=NAME=direct x`, true},
			{`docker run --env="NAME=direct" x`, true},
			{`docker run -eNAME=direct x`, true},
			{`docker run -e=NAME=direct x`, true},
			{`docker run -e"NAME=direct" x`, true},
			{`docker run -iteNAME=direct x`, true},
			{`make x P="${NAME:-}"`, false},
			{`echo "$NAME"`, false},
			{`docker run --env=NAME -eNAME x`, false},
			{`make x GO_BUILD_PROXY="${NAME:-}"`, false},
			{`echo "GO_BUILD_PROXY=x"`, false},
			{`docker run -eGO_BUILD_PROXY=x y`, false},
			{`echo "MY_NAME=x"`, false},
			{`docker run --env=MY_NAME=x -eMY_NAME=x y`, false},
			{`echo "NAME_2=x"`, false},
		} {
			line := strings.ReplaceAll(tc.line, "NAME", name)
			if got := goEnvSet.MatchString(line); got != tc.want {
				t.Errorf("%s: match %v, want %v", line, got, tc.want)
			}
		}
	}
}

// TestImageBuildProxyViolations_BuildCommands pins which commands count as an
// image build and the arguments each must have.
func TestImageBuildProxyViolations_BuildCommands(t *testing.T) {
	const publish = "scripts/ci-image-cache.sh publish"
	for _, tc := range []struct {
		name, run string
		want      string // a part of the one violation; empty when there is none
	}{
		{"both stages", imageBuildMakeCall + ` IT_IMAGE="$IT_IMAGE" || rc=$?`, ""},
		{"integration image", itBuildMakeCall, ""},
		{"publish", publish + buildProxyArg + "   # a comment", ""},
		{"publish, family named", publish + " toolchain" + buildProxyArg, ""},
		{"publish without the proxy", publish, "GO_BUILD_PROXY"},
		{"publish, family named, without the proxy", publish + " toolchain", "GO_BUILD_PROXY"},
		{"publish with the proxy in a comment only", publish + " #" + buildProxyArg, "GO_BUILD_PROXY"},
		{"publish with another proxy", publish + ` GO_BUILD_PROXY="${{ vars.PROXY }}"`, "GO_BUILD_PROXY"},
		{"publish with a second proxy", publish + buildProxyArg + " GO_BUILD_PROXY=direct", "GO_BUILD_PROXY"},
		{"publish without the proxy beside a proxied build", imageBuildMakeCall + " && " + publish, "GO_BUILD_PROXY"},
		{"make with an option, without the proxy", "make -s docker-build", "GO_BUILD_PROXY"},
		{"integration image with a proxy", itBuildMakeCall + buildProxyArg, "GO_BUILD_PROXY"},
		{"docker build", "docker build .", "GO_BUILD_PROXY"},
		{"docker buildx build", "docker buildx build .", "GO_BUILD_PROXY"},
		// A backslash at the end of a line continues the command.
		{"docker build, split", "docker \\\n  build .", "GO_BUILD_PROXY"},
		{"docker build, split inside a word", "dock\\\ner build .", "GO_BUILD_PROXY"},
		{"publish, split, without the proxy", "scripts/ci-image-cache.sh \\\n  publish", "GO_BUILD_PROXY"},
		{"make, split, without the proxy", "make \\\n  docker-build \\\n  IT_IMAGE=x", "GO_BUILD_PROXY"},
		{"make, split before the proxy", "make docker-build \\\n  GO_BUILD_PROXY=\"${GOPROXY:-}\" \\\n  IT_IMAGE=\"$IT_IMAGE\"", ""},
		{"publish, split twice", "scripts/ci-image-cache.sh \\\n  publish \\\n  GO_BUILD_PROXY=\"${GOPROXY:-}\"", ""},
		{"build after a comment that ends in a backslash", "# a note \\\ndocker build .", "GO_BUILD_PROXY"},
		{"build after a trailing comment that ends in a backslash", "true # a note\\\ndocker build .", "GO_BUILD_PROXY"},
		// These build nothing.
		{"publish of the built integration image, split", publish + " \\\n  it", "no step builds an image"},
		{"publish of the built integration image", publish + " it", "no step builds an image"},
		{"other cache commands", "scripts/ci-image-cache.sh pull || scripts/ci-image-cache.sh hash toolchain", "no step builds an image"},
		{"compose file under build/", "docker compose -f build/docker/compose.yaml down", "no step builds an image"},
		{"comment", "# " + publish + "\n# docker build .", "no step builds an image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, err := yaml.Marshal(map[string]any{"jobs": map[string]any{"a": map[string]any{
				"runs-on": hostedRunner, "steps": []any{map[string]any{"run": tc.run}},
			}}})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			bad, err := imageBuildProxyViolations("", src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if tc.want == "" {
				if len(bad) != 0 {
					t.Errorf("violations %q, want none", bad)
				}
			} else if len(bad) != 1 || !strings.Contains(bad[0], tc.want) {
				t.Errorf("violations %q, want one that contains %q", bad, tc.want)
			}
		})
	}
}

// TestImageBuildUsesTheModuleProxy_RefusesAPublishWithoutTheProxy pins the
// proxy of the cache script's publish call in the real ci.yml.
func TestImageBuildUsesTheModuleProxy_RefusesAPublishWithoutTheProxy(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ciWorkflowFile))
	if err != nil {
		t.Fatalf("read %s: %v", ciWorkflowFile, err)
	}
	const publish = "scripts/ci-image-cache.sh publish"
	wf := string(src)
	if !strings.Contains(wf, publish+buildProxyArg) {
		t.Fatalf("%s no longer contains %q; update this test", ciWorkflowFile, publish+buildProxyArg)
	}
	for _, repl := range []string{publish, publish + ` GO_BUILD_PROXY="${{ vars.PROXY }}"`} {
		bad, err := imageBuildProxyViolations(ciWorkflowFile, []byte(strings.ReplaceAll(wf, publish+buildProxyArg, repl)))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if len(bad) != 1 || !strings.HasPrefix(bad[0], "job publish-images:") {
			t.Errorf("%q: violations %q, want one, of job publish-images", repl, bad)
		}
	}
}

// TestImageBuildUsesTheModuleProxy_RefusesWhatItMustRefuse pins the check
// against edits of the two workflows that run the exported-API diff and the
// integration suite, whose text the cases edit.
// TestImageBuildUsesTheModuleProxy_RefusesEditsOfTheOtherWorkflows has the rest.
func TestImageBuildUsesTheModuleProxy_RefusesWhatItMustRefuse(t *testing.T) {
	for _, f := range []string{".github/workflows/ci.yml", ".github/workflows/release.yml"} {
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		wf := string(src)
		call := proxyBuildCall(wf)
		target := strings.TrimSuffix(call, buildProxyArg)
		for _, tc := range []struct{ name, old, new string }{
			{"gomodauth staged again", "      - name: ", "      - name: gomodauth\n        run: \"true\"\n      - name: "},
			{"proxy from the repository variable", call, target + ` GO_BUILD_PROXY="${{ vars.GO_BUILD_PROXY }}"`},
			{"proxy from a secret", call, target + ` GO_BUILD_PROXY="${{ secrets.GO_BUILD_PROXY }}"`},
			{"GOPROXY set as an env key", "      - name: ", "      - name: x\n        env:\n          GOPROXY: direct\n        run: \"true\"\n      - name: "},
			{"GOPRIVATE set as an env key", "      - name: ", "      - name: x\n        env:\n          GOPRIVATE: example.com/*\n        run: \"true\"\n      - name: "},
			{"GOPRIVATE cleared in another step", "      - name: ", "      - name: x\n        env:\n          GOPRIVATE: ''\n        run: \"true\"\n      - name: "},
			{"GOPRIVATE set in the API diff's step", emptyGoPrivate + "\n", "          GOPRIVATE: example.com/*\n"},
			{"GOPROXY set in an inline env map", "      - name: ", "      - name: x\n        env: { GOPROXY: direct }\n        run: \"true\"\n      - name: "},
			{"GOPROXY set as a quoted env key", "      - name: ", "      - name: x\n        env:\n          \"GOPROXY\": direct\n        run: \"true\"\n      - name: "},
			{"GOPROXY set in a job's env", "\njobs:\n", "\njobs:\n  x:\n    runs-on: ubuntu-latest\n    env:\n      GOPROXY: direct\n    steps: []\n"},
			// The diff step's inline clear must not excuse the other step's block one.
			{"GOPRIVATE cleared inline in an API diff step and in another step", "\njobs:\n", "\njobs:\n  x:\n    runs-on: ubuntu-latest\n    steps:\n      - env: { GOPRIVATE: '' }\n        run: make check-public-surface\n      - env:\n" + emptyGoPrivate + "\n        run: \"true\"\n"},
			{"GONOPROXY set in the shell", "      - name: ", "      - name: x\n        run: GONOPROXY=none go mod download\n      - name: "},
			{"GONOSUMDB exported", "      - name: ", "      - name: x\n        run: export GONOSUMDB=example.com/*\n      - name: "},
			{"url insteadOf rewrite", "      - name: ", "      - name: x\n        run: git config --global url.https://example.com/.insteadOf https://github.com/\n      - name: "},
			{"make call drops the proxy", call, target},
			{"image job on a self-hosted label", "runs-on: " + wantRunsOn(templateRunners[f], "integration"), "runs-on: self-hosted"},
			{"image job back on the server_url choice", "runs-on: " + wantRunsOn(templateRunners[f], "integration"), "runs-on: ${{ github.server_url == 'https://github.com' && 'ubuntu-latest' || 'self-hosted' }}"},
			{"image job on the pool", "runs-on: " + wantRunsOn(templateRunners[f], "integration"), "runs-on: " + poolRunner},
		} {
			t.Run(filepath.Base(f)+"/"+tc.name, func(t *testing.T) {
				if !strings.Contains(wf, tc.old) {
					t.Fatalf("%s no longer contains %q; update this case", f, tc.old)
				}
				bad, err := imageBuildProxyViolations(f, []byte(strings.ReplaceAll(wf, tc.old, tc.new)))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if len(bad) == 0 {
					t.Fatal("no violation; want a refusal")
				}
			})
		}
	}
}

// TestImageBuildUsesTheModuleProxy_RefusesEditsOfTheOtherWorkflows pins the
// check against edits of the real nightly.yml, scans.yml and toolchain-image.yml.
func TestImageBuildUsesTheModuleProxy_RefusesEditsOfTheOtherWorkflows(t *testing.T) {
	const (
		step      = "      - name: "
		publish   = "scripts/ci-image-cache.sh publish"
		notTheOne = "is not the one image build this workflow may run"
		notProxy  = "is not an image build that passes the inherited GOPROXY"
		notItsOwn = "names gomodauth outside the lines"
	)
	// want holds a part of each violation, one a line, in order.
	type edit struct{ name, old, new, want string }
	// Each of the three workflows refuses these.
	common := []edit{
		{"GOPROXY set as an env key", step, "      - name: x\n        env:\n          GOPROXY: direct\n        run: \"true\"\n" + step, "env sets GOPROXY"},
		{"GOPRIVATE set in the shell", step, "      - name: x\n        run: export GOPRIVATE=example.com/*\n" + step, "sets a module variable"},
		{"image job on a self-hosted label", "runs-on: " + hostedRunner, "runs-on: self-hosted", "builds the image on runs-on self-hosted"},
	}
	for f, edits := range map[string][]edit{
		nightlyWorkflow: {
			{"build drops the proxy", toolchainBuildMakeCall, "make docker-build-toolchain", notProxy},
			{"proxy from a secret", toolchainBuildMakeCall, `make docker-build-toolchain GO_BUILD_PROXY="${{ secrets.P }}"`, notProxy},
			{"gomodauth staged", step, "      - name: gomodauth\n        run: \"true\"\n" + step, "names gomodauth"},
		},
		scansWorkflow: {
			{"build drops the proxy", imageBuildMakeCall, "make docker-build", notProxy},
			{"proxy from a secret", imageBuildMakeCall, `make docker-build GO_BUILD_PROXY="${{ secrets.P }}"`, notProxy},
			{"gomodauth staged", step, "      - name: gomodauth\n        run: \"true\"\n" + step, "names gomodauth"},
		},
		toolchainImageWorkflow: {
			{"publish alone", publishModuleEnvCall, publish, notTheOne},
			{"publish with the proxy", publishModuleEnvCall, publishCall, notTheOne},
			{"publish with the proxy beside the file", publishModuleEnvCall, publishModuleEnvCall + buildProxyArg, notItsOwn + "\n" + notTheOne},
			{"publish with another file", publishModuleEnvCall, publish + ` MODULE_ENV_FILE="$HOME/gomodauth.env"`, notItsOwn + "\n" + notTheOne},
			{"second publish", publishModuleEnvCall, publishModuleEnvCall + "\n          " + publish + " toolchain", notTheOne},
			{"make call", publishModuleEnvCall, publishModuleEnvCall + "\n          " + toolchainBuildMakeCall, notTheOne},
			{"another step names the file", step, "      - name: x\n        run: cat \"$RUNNER_TEMP/gomodauth.env\"\n" + step, notItsOwn},
			{"another job names the file", "\njobs:\n", "\njobs:\n  x:\n    runs-on: ubuntu-latest\n    steps:\n      - run: cat \"$RUNNER_TEMP/gomodauth.env\"\n", notItsOwn},
			{"more on an accepted line", moduleEnvTearDown, moduleEnvTearDown + " other", notItsOwn},
			{"file created twice", moduleEnvCreate, moduleEnvCreate + " )\n" + moduleEnvCreate, notItsOwn},
			{"settings added twice", moduleEnvAppend, moduleEnvAppend + "\n" + moduleEnvAppend, notItsOwn},
			{"file published twice", moduleEnvPublish, moduleEnvPublish + "\n" + moduleEnvPublish, notItsOwn},
			{"file removed twice", step, "      - name: x\n" + moduleEnvTearDown + "\n" + step, notItsOwn},
		},
	} {
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		wf := string(src)
		for _, tc := range slices.Concat(common, edits) {
			t.Run(filepath.Base(f)+"/"+tc.name, func(t *testing.T) {
				if !strings.Contains(wf, tc.old) {
					t.Fatalf("%s no longer contains %q; update this case", f, tc.old)
				}
				bad, err := imageBuildProxyViolations(f, []byte(strings.Replace(wf, tc.old, tc.new, 1)))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if want := strings.Split(tc.want, "\n"); !slices.EqualFunc(bad, want, strings.Contains) {
					t.Errorf("violations %q, want one for each of %q", bad, want)
				}
			})
		}
	}
}

// TestImageBuildUsesTheModuleProxy_RefusesTheModuleEnvCallElsewhere pins that
// publishModuleEnvCall, added to any workflow but toolchain-image.yml, is refused
// as a build and for the credentials file it names.
func TestImageBuildUsesTheModuleProxy_RefusesTheModuleEnvCallElsewhere(t *testing.T) {
	for _, f := range imageBuildWorkflows {
		if f == toolchainImageWorkflow {
			continue
		}
		src, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		const jobs = "\njobs:\n"
		if !strings.Contains(string(src), jobs) {
			t.Fatalf("%s no longer contains %q; update this test", f, jobs)
		}
		edited := strings.Replace(string(src), jobs, jobs+"  x:\n    runs-on: ubuntu-latest\n    steps:\n      - run: "+publishModuleEnvCall+"\n", 1)
		bad, err := imageBuildProxyViolations(f, []byte(edited))
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		if len(bad) != 2 || !strings.HasPrefix(bad[0], "names gomodauth") || !strings.HasPrefix(bad[1], "job x: ") {
			t.Errorf("%s: violations %q, want the gomodauth one and one of job x", f, bad)
		}
	}
}

// TestScriptLines pins which line breaks a backslash removes.
func TestScriptLines(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		want         []string
	}{
		{"no continuation", "a\nb", []string{"a", "b"}},
		{"blanks around the break", "a  \\\n\t b", []string{"a b"}},
		{"break inside a word", "a\\\nb", []string{"ab"}},
		{"two breaks", "a \\\n  b \\\n  c\nd", []string{"a b c", "d"}},
		{"escaped backslash", "a \\\\\nb", []string{`a \\`, "b"}},
		{"escaped backslash, then a continuation", "a\\\\\\\nb", []string{`a\\b`}},
		{"backslash before a blank", "a \\ \nb", []string{`a \ `, "b"}},
		{"comment line", "  # a \\\nb", []string{`  # a \`, "b"}},
		{"comment line after a continued blank", "\\\n# a \\\nb", []string{`# a \`, "b"}},
		{"trailing comment", "a # b\\\nc", []string{"a # b c"}},
		{"last line", "a \\", []string{"a "}},
	} {
		if got := scriptLines(tc.script); !slices.Equal(got, tc.want) {
			t.Errorf("%s: lines %q, want %q", tc.name, got, tc.want)
		}
	}
}

// unlistedImageBuilds lists the image builds of a workflow that is not one of
// imageBuildWorkflows, so that no build goes unchecked.
func unlistedImageBuilds(file string, src []byte) ([]string, error) {
	if slices.Contains(imageBuildWorkflows, file) {
		return nil, nil
	}
	var wf proxyWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	var bad []string
	for _, name := range slices.Sorted(maps.Keys(wf.Jobs)) {
		for i, st := range wf.Jobs[name].Steps {
			if st.buildsImage() {
				bad = append(bad, fmt.Sprintf("job %s step %d builds an image, and the image-build check does not read this workflow; add it to imageBuildWorkflows", name, i+1))
			}
		}
	}
	return bad, nil
}

// TestNoOtherWorkflowBuildsAnImage checks that imageBuildWorkflows names every
// workflow that builds an image.
func TestNoOtherWorkflowBuildsAnImage(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	for _, f := range imageBuildWorkflows {
		if !slices.Contains(files, f) {
			t.Errorf("imageBuildWorkflows names %s, which is not among the workflows %q", f, files)
		}
	}
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		bad, err := unlistedImageBuilds(f, src)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, b := range bad {
			t.Errorf("%s: %s", f, b)
		}
	}
}

// TestNoOtherWorkflowBuildsAnImage_RefusesAnUnlistedBuild pins that a build in
// a workflow outside the list is refused, whether or not it takes the proxy.
func TestNoOtherWorkflowBuildsAnImage_RefusesAnUnlistedBuild(t *testing.T) {
	const other = ".github/workflows/other.yml"
	for _, tc := range []struct {
		file, run string
		want      int
	}{
		{other, "docker build .", 1},
		{other, "docker \\\n  build .", 1},
		{other, imageBuildMakeCall, 1},
		{other, publishModuleEnvCall, 1},
		{other, "scripts/ci-image-cache.sh pull", 0},
		{other, "# docker build .", 0},
		{nightlyWorkflow, toolchainBuildMakeCall, 0}, // read by the image-build check
	} {
		src, err := yaml.Marshal(map[string]any{"jobs": map[string]any{"a": map[string]any{
			"runs-on": hostedRunner, "steps": []any{map[string]any{"run": tc.run}},
		}}})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		bad, err := unlistedImageBuilds(tc.file, src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if len(bad) != tc.want {
			t.Errorf("%s, %q: violations %q, want %d", tc.file, tc.run, bad, tc.want)
		}
	}
}
