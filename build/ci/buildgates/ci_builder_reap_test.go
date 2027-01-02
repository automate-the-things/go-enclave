package buildgates

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// A runner killed mid-job never reaches the step that removes the job's
// buildx builder, so its BuildKit container (buildx_buildkit_<name>0) and
// state volume stay on the host under a name no later run repeats. Every job
// that creates a CI image builder first runs `sh scripts/devcontainer.sh
// builder-reap`, which removes go-enclave's own builders (named
// ciBuilderPrefix*) older than its age bound, on the same self-hosted
// condition as the create step.

// builderReapViolations lists the jobs of one workflow that create a CI image
// builder without reaping stale builders before it, or whose reap step has a
// condition other than the self-hosted one.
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
		if !builderCondIs(steps[reap], selfHostedCond, skipsDocsPush(steps[create])) {
			out = append(out, fmt.Sprintf("job %s reaps builders without `if: %s` as the whole condition (`if: %s`); it must reap whenever it creates a builder", n, selfHostedCond, squash(steps[reap]["if"])))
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

// ciBuilderPrefix starts the name of every buildx builder go-enclave's CI
// creates (CI_BUILDER in ci.yml), and is the only prefix builder-reap removes.
// The self-hosted runner hosts are shared, and other repositories name their
// builders too: the reap must never reach theirs.
const ciBuilderPrefix = "go-enclave-ci-"

// fakeReapDocker stands in for docker in `devcontainer.sh builder-reap`. It
// logs every call to FAKE_LOG and answers from FAKE_FIXTURE, whose lines are
// `container <name> <created>`, `volume <name> <created>` and `builder <name>`.
// A removal (`rm -f`, `volume rm`, `buildx rm`) appends the name to FAKE_GONE,
// and a removed object is gone from every later answer. `ps` and `volume ls`
// list every object, whatever the filter, so the script's own name check is
// what scopes the reap; with FAKE_PS_FAIL set `ps` fails.
const fakeReapDocker = `#!/bin/sh
echo "docker $*" >> "$FAKE_LOG"
gone() {
  while IFS= read -r g; do [ "$g" = "$1" ] && return 0; done < "$FAKE_GONE"
  return 1
}
# list <kind>: the names of that kind not removed.
list() {
  while read -r k n c; do
    [ "$k" = "$1" ] || continue
    gone "$n" || echo "$n"
  done < "$FAKE_FIXTURE"
}
# created <kind> <name>: its creation time; fails when there is none.
created() {
  gone "$2" && return 1
  while read -r k n c; do
    if [ "$k" = "$1" ] && [ "$n" = "$2" ]; then echo "$c"; return 0; fi
  done < "$FAKE_FIXTURE"
  return 1
}
last() { eval "echo \"\${$#}\""; }
case $1 in
  ps) [ -z "${FAKE_PS_FAIL-}" ] || exit 1; list container ;;
  inspect) created container "$(last "$@")" ;;
  rm) echo "$(last "$@")" >> "$FAKE_GONE" ;;
  volume)
    case $2 in
      ls) list volume ;;
      inspect) created volume "$(last "$@")" ;;
      rm) echo "$3" >> "$FAKE_GONE" ;;
      *) exit 1 ;;
    esac ;;
  buildx)
    case $2 in
      inspect) gone "$3" && exit 1; while read -r k n c; do [ "$k" = builder ] && [ "$n" = "$3" ] && exit 0; done < "$FAKE_FIXTURE"; exit 1 ;;
      rm) echo "$3" >> "$FAKE_GONE" ;;
      *) exit 1 ;;
    esac ;;
  *) exit 1 ;;
esac
`

// runBuilderReap runs the real `sh scripts/devcontainer.sh builder-reap args`
// against fakeReapDocker, first on PATH, answering from fixture. It returns
// the combined output, the exit code and the fake's call log.
func runBuilderReap(t *testing.T, fixture string, over map[string]string, args ...string) (string, int, []string) {
	t.Helper()
	root := repoRoot(t)
	bin := t.TempDir()
	scratch := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "docker"), []byte(fakeReapDocker))
	logPath := filepath.Join(scratch, "calls.log")
	fix := filepath.Join(scratch, "fixture")
	goneFile := filepath.Join(scratch, "gone")
	for p, body := range map[string]string{fix: fixture, goneFile: "", logPath: ""} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{
		"PATH":         bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FAKE_LOG":     logPath,
		"FAKE_FIXTURE": fix,
		"FAKE_GONE":    goneFile,
		"FAKE_PS_FAIL": "",
	}
	for k, v := range over {
		env[k] = v
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(root, "scripts", "devcontainer.sh"), "builder-reap"}, args...)...)
	cmd.Dir = root
	cmd.Env = layerEnv(os.Environ(), env)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running builder-reap: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return string(out), code, readCallLog(t, logPath)
}

// reapRemovals returns the calls in log that remove anything, sorted.
func reapRemovals(log []string) []string {
	var out []string
	for _, l := range log {
		f := strings.Fields(l)
		if slices.Contains(f, "rm") || slices.Contains(f, "prune") || slices.Contains(f, "kill") || slices.Contains(f, "stop") {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// reapFixture is a shared runner host: go-enclave's own builders, old and
// young, beside other repositories' ci-* builders and unrelated objects.
func reapFixture() string {
	now := time.Now().UTC()
	old := now.Add(-5 * time.Hour).Format(time.RFC3339Nano)
	young := now.Add(-10 * time.Minute).Format(time.RFC3339Nano)
	p := "buildx_buildkit_" + ciBuilderPrefix
	lines := []string{
		// go-enclave's: old with its volume and buildx record, young, an
		// orphan old state volume, a young orphan volume, and a name not
		// ending in 0 (no BuildKit node container of buildx's).
		"container " + p + "1-1-image-00 " + old,
		"volume " + p + "1-1-image-00_state " + old,
		"builder " + ciBuilderPrefix + "1-1-image-0",
		"container " + p + "2-1-image-00 " + young,
		"volume " + p + "2-1-image-00_state " + young,
		"builder " + ciBuilderPrefix + "2-1-image-0",
		"volume " + p + "5-1-image-00_state " + old,
		"volume " + p + "6-1-image-00_state " + young,
		"container " + p + "4-1-image-01 " + old,
		"volume " + p + "4-1-image-01_state " + old,
		// Another repository's ci-* builders, old, with records and volumes.
		"container buildx_buildkit_ci-9-1-build-00 " + old,
		"volume buildx_buildkit_ci-9-1-build-00_state " + old,
		"builder ci-9-1-build-0",
		"volume buildx_buildkit_ci-8-1-lint-00_state " + old,
		"container buildx_buildkit_other-" + ciBuilderPrefix + "3-1-a-00 " + old,
		"builder other-" + ciBuilderPrefix + "3-1-a-0",
		// Unrelated objects.
		"container postgres-old " + old,
		"volume postgres-data " + old,
	}
	return strings.Join(lines, "\n") + "\n"
}

// TestScriptsDevcontainer_BuilderReapRemovesOnlyOwnOldBuilders runs the real
// builder-reap on a shared host and holds it, from the calls docker got, to
// go-enclave's own builders older than the bound.
func TestScriptsDevcontainer_BuilderReapRemovesOnlyOwnOldBuilders(t *testing.T) {
	p := "buildx_buildkit_" + ciBuilderPrefix
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"default bound", nil, []string{
			"docker buildx rm " + ciBuilderPrefix + "1-1-image-0",
			"docker rm -f " + p + "1-1-image-00",
			"docker volume rm " + p + "1-1-image-00_state",
			"docker volume rm " + p + "5-1-image-00_state",
		}},
		{"bound of a minute", []string{"60"}, []string{
			"docker buildx rm " + ciBuilderPrefix + "1-1-image-0",
			"docker buildx rm " + ciBuilderPrefix + "2-1-image-0",
			"docker rm -f " + p + "1-1-image-00",
			"docker rm -f " + p + "2-1-image-00",
			"docker volume rm " + p + "1-1-image-00_state",
			"docker volume rm " + p + "2-1-image-00_state",
			"docker volume rm " + p + "5-1-image-00_state",
			"docker volume rm " + p + "6-1-image-00_state",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, code, log := runBuilderReap(t, reapFixture(), nil, tc.args...)
			if code != 0 {
				t.Fatalf("builder-reap exited %d:\n%s", code, out)
			}
			want := slices.Clone(tc.want)
			sort.Strings(want)
			if got := reapRemovals(log); !slices.Equal(got, want) {
				t.Errorf("builder-reap removed\n  %s\nwant\n  %s\noutput:\n%s", strings.Join(got, "\n  "), strings.Join(want, "\n  "), out)
			}
		})
	}
}

// TestScriptsDevcontainer_BuilderReapListFailureKeepsEverything holds the
// bounded reap to keeping every builder, warning and exiting 0, when docker
// cannot list the builder containers: a failed listing does not fail the job.
func TestScriptsDevcontainer_BuilderReapListFailureKeepsEverything(t *testing.T) {
	out, code, log := runBuilderReap(t, reapFixture(), map[string]string{"FAKE_PS_FAIL": "1"})
	if code != 0 {
		t.Errorf("builder-reap exited %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "listing the buildx builder containers failed") {
		t.Errorf("output lacks the listing warning:\n%s", out)
	}
	for _, l := range reapRemovals(log) {
		if strings.Contains(l, "docker rm -f") || strings.Contains(l, "buildx rm") {
			t.Errorf("builder-reap removed a builder with no container list: %s", l)
		}
	}
}

// TestScriptsDevcontainer_BuilderReapRefusals holds the reap to removing
// nothing when an argument, REAP_CMD_TIMEOUT or REAP_BUDGET is not valid.
func TestScriptsDevcontainer_BuilderReapRefusals(t *testing.T) {
	tests := []struct {
		name string
		over map[string]string
		args []string
		want string
	}{
		{"age with a unit", nil, []string{"1h"}, "min-age-seconds must be a number"},
		{"zero call timeout", map[string]string{"REAP_CMD_TIMEOUT": "0"}, nil, "REAP_CMD_TIMEOUT must be a positive number"},
		{"budget with a unit", map[string]string{"REAP_BUDGET": "5m"}, nil, "REAP_BUDGET must be a number"},
		{"negative age", nil, []string{"-5"}, "min-age-seconds must be a number"},
		{"two ages", nil, []string{"60", "60"}, "usage:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, code, log := runBuilderReap(t, reapFixture(), tc.over, tc.args...)
			if code == 0 {
				t.Errorf("builder-reap exited 0, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if got := reapRemovals(log); len(got) != 0 {
				t.Errorf("builder-reap removed %v on a refusal", got)
			}
		})
	}
}

// TestScriptsDevcontainer_BuilderReapAgeIsTheStackReapersBound holds
// builder-reap's default age to scripts/reap-stale-ci-stacks.sh's, 11100 s.
// ci_builder_reap_bound_test.go holds that age to the job timeouts.
func TestScriptsDevcontainer_BuilderReapAgeIsTheStackReapersBound(t *testing.T) {
	root := repoRoot(t)
	const stackAge = "min_age=${2:-11100}"
	for _, f := range []string{"reap-stale-ci-stacks.sh", "devcontainer.sh"} {
		b, err := os.ReadFile(filepath.Join(root, "scripts", f))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), stackAge) {
			t.Errorf("scripts/%s no longer sets %s; the two reapers share one bound", f, stackAge)
		}
	}
}

const builderReapStep = `
      - name: Reap stale CI image builders
        if: runner.environment != 'github-hosted'
        run: sh scripts/devcontainer.sh builder-reap
`

func TestBuilderReapViolations(t *testing.T) {
	const docs = "runner.environment != 'github-hosted' && needs.preflight.outputs.docs_push != 'true'"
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
		{"no reap or builder on a docs-only push", head + withIf(builderReapStep, docs) + withIf(builderCreateStep, docs) + buildStep + builderRmStep, ""},
		{"reap on a docs-only push without a builder", head + builderReapStep + withIf(builderCreateStep, docs) + buildStep + builderRmStep, ""},
		{"no reap on a docs-only push that makes a builder", head + withIf(builderReapStep, docs) + builderCreateStep + buildStep + builderRmStep, "reaps builders without"},
		{"reap with another term", head + withIf(builderReapStep, "runner.environment != 'github-hosted' && github.event_name == 'push'") + builderCreateStep + buildStep + builderRmStep, "reaps builders without"},
		{"reap joined with or", head + withIf(builderReapStep, "runner.environment != 'github-hosted' || always()") + builderCreateStep + buildStep + builderRmStep, "reaps builders without"},
		{"reap with text outside its expression", head + withIf(builderReapStep, "${{ runner.environment != 'github-hosted' }} && true") + builderCreateStep + buildStep + builderRmStep, "reaps builders without"},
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
