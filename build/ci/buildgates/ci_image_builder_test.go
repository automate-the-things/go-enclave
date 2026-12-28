package buildgates

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// On a self-hosted runner an image build in the daemon's default BuildKit
// builder runs outside the runner's ci.slice, charged to no CI bound. Every
// job that builds an image and may run on a self-hosted runner creates its own
// docker-container builder under the CI cgroup (scripts/devcontainer.sh
// builder-create, held to its docker buildx create call by
// TestScriptsDevcontainer_BuilderCreateChargesTheCISlice) before its first
// build, selects it through BUILDX_BUILDER, and removes it in its last step,
// whatever the result. A hosted job creates none.

// imageBuildRun matches a step that builds a CI image. A later step that
// builds only when the image is missing (make ci-integration) runs before
// the builder's removal, which must be the job's last step.
var imageBuildRun = regexp.MustCompile(`make docker-build|ci-image-cache\.sh publish|devcontainer\.sh build($|[^e])|docker (buildx )?build|docker compose [^\n]* build`)

// runsOnHostedImage reports whether runs-on names a GitHub-hosted image and
// nothing else: a literal label such as ubuntu-latest, no expression.
func runsOnHostedImage(v any) bool {
	s, ok := v.(string)
	if !ok || strings.Contains(s, "${{") {
		return false
	}
	for _, p := range []string{"ubuntu-", "windows-", "macos-"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func stepField(s map[string]any, k string) string {
	v, _ := s[k].(string)
	return v
}

// imageBuilderViolations lists the jobs of one workflow that build an image,
// may run self-hosted, and do not build through their own container builder.
func imageBuilderViolations(src []byte) ([]string, error) {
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
		job := jobs[n]
		if runsOnHostedImage(job["runs-on"]) {
			continue
		}
		steps := jobSteps(job)
		first, last, create, remove := -1, -1, -1, -1
		for i, s := range steps {
			run := stepField(s, "run")
			switch {
			case strings.Contains(run, "devcontainer.sh builder-create"):
				if create < 0 {
					create = i
				}
			case strings.Contains(run, "devcontainer.sh builder-rm"):
				remove = i
			case imageBuildRun.MatchString(run):
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first < 0 {
			continue
		}
		if create < 0 || create > first {
			out = append(out, fmt.Sprintf("job %s builds an image (step %d) with no docker-container builder made before it (`sh scripts/devcontainer.sh builder-create`)", n, first))
			continue
		}
		c := steps[create]
		if !strings.Contains(stepField(c, "if"), "runner.environment != 'github-hosted'") {
			out = append(out, fmt.Sprintf("job %s creates its builder without `if: runner.environment != 'github-hosted'`; a hosted job builds as before", n))
		}
		if !strings.Contains(stepField(c, "run"), `"BUILDX_BUILDER=$CI_BUILDER"`) || !strings.Contains(stepField(c, "run"), "GITHUB_ENV") {
			out = append(out, fmt.Sprintf("job %s creates a builder but does not select it with BUILDX_BUILDER in $GITHUB_ENV", n))
		}
		if !strings.Contains(stepField(c, "run"), `devcontainer.sh builder-create "$CI_BUILDER"`) {
			out = append(out, fmt.Sprintf("job %s does not create the builder CI_BUILDER names", n))
		}
		if text := builderNameText(c); !hasAll(text, builderNameParts) {
			out = append(out, fmt.Sprintf("job %s names its builder without all of %s; two jobs, matrix legs or attempts could share it", n, strings.Join(builderNameParts, " ")))
		}
		if env, _ := c["env"].(map[string]any); !strings.HasPrefix(fmt.Sprint(env["CI_BUILDER"]), ciBuilderPrefix) {
			out = append(out, fmt.Sprintf("job %s names its builder (CI_BUILDER) without the prefix %s; builder-reap removes only builders so named, and leaves one without it on the host", n, ciBuilderPrefix))
		}
		if remove < 0 || remove != len(steps)-1 || remove < last {
			out = append(out, fmt.Sprintf("job %s does not remove its builder in its last step (`sh scripts/devcontainer.sh builder-rm`)", n))
			continue
		}
		if !strings.Contains(stepField(steps[remove], "if"), "always()") {
			out = append(out, fmt.Sprintf("job %s removes its builder without `if: always()`", n))
		}
		if strings.Contains(stepField(steps[remove], "if"), "steps.") {
			out = append(out, fmt.Sprintf("job %s removes its builder only on a step output, which a failed create leaves unset", n))
		}
	}
	return out, nil
}

// builderNameParts are the expressions a CI builder's name carries, so that no
// two jobs, matrix legs or attempts of a run share one builder.
var builderNameParts = []string{"${{ github.run_id }}", "${{ github.run_attempt }}", "${{ github.job }}", "${{ strategy.job-index }}"}

// builderNameText is the text that names a create step's builder: its run
// script and its env values.
func builderNameText(s map[string]any) string {
	text := stepField(s, "run")
	env, _ := s["env"].(map[string]any)
	for _, v := range env {
		if sv, ok := v.(string); ok {
			text += "\n" + sv
		}
	}
	return text
}

func hasAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// buildkitImageForm is the form devcontainer.sh's builder-create requires
// of BUILDKIT_IMAGE, the BuildKit image every CI builder runs:
// <image>:<tag>@sha256:<64 hex>. Without the pin docker buildx create would
// pull whatever moby/buildkit tag buildx defaults to. scripts/tool-pins.sh
// holds the only copy of the digest; the test checks its form, so a BuildKit
// bump edits that file alone.
var buildkitImageForm = regexp.MustCompile(`^[a-z0-9./_-]+:[A-Za-z0-9._-]+@sha256:[0-9a-f]{64}$`)

// buildkitPin returns the value of the last BUILDKIT_IMAGE= line of pins.
func buildkitPin(pins string) (value string, found bool) {
	for _, line := range strings.Split(pins, "\n") {
		if v, ok := strings.CutPrefix(line, "BUILDKIT_IMAGE="); ok {
			value, found = v, true
		}
	}
	return value, found
}

// pinnedBuildkitImage returns BUILDKIT_IMAGE as scripts/tool-pins.sh pins it,
// for tests that run devcontainer.sh against the real pins.
func pinnedBuildkitImage(t *testing.T) string {
	t.Helper()
	pins, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "tool-pins.sh"))
	if err != nil {
		t.Fatal(err)
	}
	value, found := buildkitPin(string(pins))
	if !found {
		t.Fatal("scripts/tool-pins.sh has no BUILDKIT_IMAGE= line")
	}
	return value
}

// buildkitPinViolations checks that tool-pins.sh pins BUILDKIT_IMAGE as
// <image>:<tag>@sha256:<64 hex> and that devcontainer.sh's builder-create
// passes it to docker buildx create.
func buildkitPinViolations(pins, script string) []string {
	var out []string
	value, found := buildkitPin(pins)
	switch {
	case !found:
		out = append(out, "scripts/tool-pins.sh has no BUILDKIT_IMAGE= line")
	case !strings.Contains(value, "@sha256:"):
		out = append(out, fmt.Sprintf("scripts/tool-pins.sh: BUILDKIT_IMAGE=%q is not pinned by digest; want <image>:<tag>@sha256:<64 hex>", value))
	case !buildkitImageForm.MatchString(value):
		out = append(out, fmt.Sprintf("scripts/tool-pins.sh: BUILDKIT_IMAGE=%q is not of the form <image>:<tag>@sha256:<64 hex>", value))
	}
	_, create, _ := strings.Cut(script, "\n  builder-create)\n")
	create, _, _ = strings.Cut(create, "\n    ;;\n")
	if !strings.Contains(create, `--driver-opt "image=$BUILDKIT_IMAGE"`) {
		out = append(out, "scripts/devcontainer.sh builder-create does not pass --driver-opt \"image=$BUILDKIT_IMAGE\" to docker buildx create")
	}
	return out
}

func TestCIBuilderRunsThePinnedBuildkitImage(t *testing.T) {
	root := repoRoot(t)
	pins, err := os.ReadFile(filepath.Join(root, "scripts", "tool-pins.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "devcontainer.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range buildkitPinViolations(string(pins), string(script)) {
		t.Error(m)
	}
}

func TestSelfHostedImageBuildsUseTheCIBuilder(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	if len(files) == 0 {
		t.Fatal("no workflow files")
	}
	built := false
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		v, err := imageBuilderViolations(src)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, m := range v {
			t.Errorf("%s: %s", f, m)
		}
		if filepath.Base(f) == "ci.yml" && strings.Contains(string(src), "devcontainer.sh builder-create") {
			built = true
		}
	}
	if !built {
		t.Error("ci.yml creates no CI image builder; its self-hosted jobs build in the daemon's default builder")
	}
}

const builderCreateStep = `
      - name: Create the CI image builder
        if: runner.environment != 'github-hosted'
        env:
          CI_BUILDER: go-enclave-ci-${{ github.run_id }}-${{ github.run_attempt }}-${{ github.job }}-${{ strategy.job-index }}
        run: |
          echo "BUILDX_BUILDER=$CI_BUILDER" >> "$GITHUB_ENV"
          sh scripts/devcontainer.sh builder-create "$CI_BUILDER"
`

const builderRmStep = `
      - name: Remove the CI image builder
        if: ${{ always() && env.BUILDX_BUILDER != '' }}
        run: sh scripts/devcontainer.sh builder-rm "$BUILDX_BUILDER"
`

const buildStep = `
      - name: Build the toolchain image
        run: make docker-build-toolchain
`

func TestImageBuilderViolations(t *testing.T) {
	head := "jobs:\n  image:\n    runs-on: %s\n    steps:\n"
	tests := []struct {
		name    string
		runsOn  string
		steps   string
		wantBad string
	}{
		{"self-hosted with the builder", "[self-hosted, linux, x64, release]", builderCreateStep + buildStep + builderRmStep, ""},
		{"expression with the builder", "${{ fromJSON(needs.preflight.outputs.runner_docker) }}", builderCreateStep + buildStep + builderRmStep, ""},
		{"hosted without the builder", "ubuntu-latest", buildStep, ""},
		{"no image build", "[self-hosted, linux]", "\n      - run: make lint\n", ""},
		{"self-hosted without the builder", "[self-hosted, linux, x64, release]", buildStep, "no docker-container builder"},
		{"expression without the builder", "${{ fromJSON(needs.preflight.outputs.runner_docker) }}", buildStep, "no docker-container builder"},
		{"compose build without the builder", "bigdisk", "\n      - run: docker compose -f c.yaml -p p build integration\n", "no docker-container builder"},
		{"cache publish without the builder", "bigdisk", "\n      - run: sh scripts/ci-image-cache.sh publish toolchain\n", "no docker-container builder"},
		{"devcontainer build without the builder", "bigdisk", "\n      - run: sh scripts/devcontainer.sh build\n", "no docker-container builder"},
		{"docker build without the builder", "bigdisk", "\n      - run: docker build -t x .\n", "no docker-container builder"},
		{"builder made after the build", "bigdisk", buildStep + builderCreateStep + builderRmStep, "no docker-container builder"},
		{"builder on hosted runners too", "bigdisk", strings.Replace(builderCreateStep, "        if: runner.environment != 'github-hosted'\n", "", 1) + buildStep + builderRmStep, "without `if: runner.environment"},
		{"builder not selected", "bigdisk", strings.Replace(builderCreateStep, `BUILDX_BUILDER=$CI_BUILDER`, `NAME=$CI_BUILDER`, 1) + buildStep + builderRmStep, "does not select it"},
		{"another builder selected", "bigdisk", strings.Replace(builderCreateStep, `BUILDX_BUILDER=$CI_BUILDER`, `BUILDX_BUILDER=default`, 1) + buildStep + builderRmStep, "does not select it"},
		{"builder selected for its own step only", "bigdisk", strings.Replace(builderCreateStep, ` >> "$GITHUB_ENV"`, "", 1) + buildStep + builderRmStep, "does not select it"},
		{"another builder created", "bigdisk", strings.Replace(builderCreateStep, `builder-create "$CI_BUILDER"`, `builder-create default`, 1) + buildStep + builderRmStep, "does not create the builder"},
		{"fixed builder name", "bigdisk", strings.Replace(builderCreateStep, "go-enclave-ci-${{ github.run_id }}-${{ github.run_attempt }}-${{ github.job }}-${{ strategy.job-index }}", "go-enclave-ci-image", 1) + buildStep + builderRmStep, "names its builder without"},
		{"builder name another repository's reap could match", "bigdisk", strings.Replace(builderCreateStep, "CI_BUILDER: go-enclave-ci-", "CI_BUILDER: ci-", 1) + buildStep + builderRmStep, "without the prefix go-enclave-ci-"},
		{"builder name shared by matrix legs", "bigdisk", strings.Replace(builderCreateStep, "-${{ strategy.job-index }}", "", 1) + buildStep + builderRmStep, "names its builder without"},
		{"builder name shared by attempts", "bigdisk", strings.Replace(builderCreateStep, "-${{ github.run_attempt }}", "", 1) + buildStep + builderRmStep, "names its builder without"},
		{"builder name shared by runs", "bigdisk", strings.Replace(builderCreateStep, "-${{ github.run_id }}", "", 1) + buildStep + builderRmStep, "names its builder without"},
		{"builder name shared by jobs", "bigdisk", strings.Replace(builderCreateStep, "-${{ github.job }}", "", 1) + buildStep + builderRmStep, "names its builder without"},
		{"never removed", "bigdisk", builderCreateStep + buildStep, "does not remove its builder"},
		{"removed before the last step", "bigdisk", builderCreateStep + buildStep + builderRmStep + "\n      - run: make lint\n", "does not remove its builder"},
		{"removed only on success", "bigdisk", builderCreateStep + buildStep + strings.Replace(builderRmStep, "always() && ", "", 1), "without `if: always()`"},
		{"removed only after a created output", "bigdisk", builderCreateStep + buildStep + strings.Replace(builderRmStep, "env.BUILDX_BUILDER != ''", "steps.builder.outcome == 'success'", 1), "only on a step output"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(head, tc.runsOn) + tc.steps
			v, err := imageBuilderViolations([]byte(src))
			if err != nil {
				t.Fatalf("parse: %v\n%s", err, src)
			}
			if tc.wantBad == "" {
				if len(v) != 0 {
					t.Fatalf("unexpected violations %q for:\n%s", v, src)
				}
				return
			}
			if len(v) != 1 || !strings.Contains(v[0], tc.wantBad) {
				t.Fatalf("violations %q, want one containing %q for:\n%s", v, tc.wantBad, src)
			}
		})
	}

	const image = "example.org/buildkit:v1.2.3@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pins := "OPTEE_FIXTURE_IMAGE=ghcr.io/o/f@sha256:00\nBUILDKIT_IMAGE=" + image + "\n"
	script := "case $1 in\n  builder-create)\n    set -- --name \"$name\" --driver docker-container --driver-opt \"image=$BUILDKIT_IMAGE\"\n    ;;\n  builder-rm)\n    ;;\nesac\n"
	for _, tc := range []struct {
		name, pins, script, wantBad string
	}{
		{"pinned and used", pins, script, ""},
		{"no pin", "OPTEE_FIXTURE_IMAGE=ghcr.io/o/f@sha256:00\n", script, "no BUILDKIT_IMAGE= line"},
		{"tag-only pin", strings.Replace(pins, image, "example.org/buildkit:v1.2.3", 1), script, "not pinned by digest"},
		{"a later line unpinned", pins + "BUILDKIT_IMAGE=example.org/buildkit:v1.2.3\n", script, "not pinned by digest"},
		{"digest-only pin", strings.Replace(pins, ":v1.2.3@", "@", 1), script, "not of the form"},
		{"short digest", strings.Replace(pins, "0123456789abcdef\n", "\n", 1), script, "not of the form"},
		{"upper-case digest", strings.Replace(pins, "@sha256:0123456789abcdef", "@sha256:0123456789ABCDEF", 1), script, "not of the form"},
		{"pin not passed", pins, strings.Replace(script, ` --driver-opt "image=$BUILDKIT_IMAGE"`, "", 1), "does not pass --driver-opt"},
		{"pin passed outside builder-create", pins, strings.Replace(script, ` --driver-opt "image=$BUILDKIT_IMAGE"`, "", 1) + `# --driver-opt "image=$BUILDKIT_IMAGE"` + "\n", "does not pass --driver-opt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := buildkitPinViolations(tc.pins, tc.script)
			if tc.wantBad == "" {
				if len(v) != 0 {
					t.Fatalf("unexpected violations %q", v)
				}
				return
			}
			if len(v) != 1 || !strings.Contains(v[0], tc.wantBad) {
				t.Fatalf("violations %q, want one containing %q", v, tc.wantBad)
			}
		})
	}
}
