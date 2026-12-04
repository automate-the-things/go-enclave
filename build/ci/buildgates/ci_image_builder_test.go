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
		if !strings.Contains(stepField(c, "run"), `BUILDX_BUILDER=`) || !strings.Contains(stepField(c, "run"), "GITHUB_ENV") {
			out = append(out, fmt.Sprintf("job %s creates a builder but does not select it with BUILDX_BUILDER in $GITHUB_ENV", n))
		}
		if remove < 0 || remove != len(steps)-1 || remove < last {
			out = append(out, fmt.Sprintf("job %s does not remove its builder in its last step (`sh scripts/devcontainer.sh builder-rm`)", n))
			continue
		}
		if !strings.Contains(stepField(steps[remove], "if"), "always()") {
			out = append(out, fmt.Sprintf("job %s removes its builder without `if: always()`", n))
		}
	}
	return out, nil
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
        run: |
          echo "BUILDX_BUILDER=ci-1" >> "$GITHUB_ENV"
          sh scripts/devcontainer.sh builder-create ci-1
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
		{"builder made after the build", "bigdisk", buildStep + builderCreateStep + builderRmStep, "no docker-container builder"},
		{"builder on hosted runners too", "bigdisk", strings.Replace(builderCreateStep, "        if: runner.environment != 'github-hosted'\n", "", 1) + buildStep + builderRmStep, "without `if: runner.environment"},
		{"builder not selected", "bigdisk", strings.Replace(builderCreateStep, `BUILDX_BUILDER=ci-1`, `NAME=ci-1`, 1) + buildStep + builderRmStep, "does not select it"},
		{"never removed", "bigdisk", builderCreateStep + buildStep, "does not remove its builder"},
		{"removed before the last step", "bigdisk", builderCreateStep + buildStep + builderRmStep + "\n      - run: make lint\n", "does not remove its builder"},
		{"removed only on success", "bigdisk", builderCreateStep + buildStep + strings.Replace(builderRmStep, "always() && ", "", 1), "without `if: always()`"},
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
}
