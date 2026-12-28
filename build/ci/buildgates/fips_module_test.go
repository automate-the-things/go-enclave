package buildgates

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fipsModules are the Go Cryptographic Modules the FIPS targets run on, in
// order: the pinned one, and the toolchain's current source.
var fipsModules = []string{"v1.26.0", "latest"}

var (
	fipsModuleList  = regexp.MustCompile(`(?m)^FIPS_MODULES\s*[:?+]?=(.*)$`)
	fipsPrewarm     = regexp.MustCompile(`GOFIPS140=(\S+) go build -race std\b`)
	fipsPinnedValue = regexp.MustCompile(`GOFIPS140\s*[=:]\s*["']?(v[0-9]+(?:\.[0-9]+)*(?:-[0-9A-Za-z]+)?)`)
)

// TestFIPSTargets_RunThePinnedModuleAndLatest holds the FIPS runs to one list
// of modules: the Makefile's FIPS_MODULES is exactly fipsModules, both FIPS
// targets run what it lists, the devcontainer image is pre-warmed for the same
// modules, and neither the Makefile, the image's Dockerfile nor a workflow
// names another pinned module.
func TestFIPSTargets_RunThePinnedModuleAndLatest(t *testing.T) {
	makefile := readRepoFile(t, "Makefile")
	dockerfile := readRepoFile(t, devcontainerDockerfile)

	lists := fipsModuleList.FindAllStringSubmatch(makefile, -1)
	if len(lists) != 1 {
		t.Fatalf("the Makefile sets FIPS_MODULES %d times, want once", len(lists))
	}
	if got := strings.Fields(lists[0][1]); !slices.Equal(got, fipsModules) {
		t.Errorf("Makefile: FIPS_MODULES = %q, want %q", got, fipsModules)
	}

	// A list given on the command line reaches both recipes, and no module
	// outside it does: neither target names one itself.
	for target, runs := range map[string][]string{
		"test-fips": {
			`GOFIPS140=$module GODEBUG=fips140=only "$GOCMD" build `,
			`GOFIPS140=$module GODEBUG=fips140=only "$GOCMD" test `,
		},
		"integration-test-fips": {
			"-e GOFIPS140=$module -e GODEBUG=fips140=only -e GO_ENCLAVE_IT_FIPS_MODE=only -e GO_ENCLAVE_IT_FIPS_MODULE=$module",
		},
	} {
		cmd := exec.Command("make", "-n", "--no-print-directory", target, "FIPS_MODULES=probe-a probe-b")
		cmd.Dir = repoRoot(t)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("make -n %s: %v\n%s", target, err, out)
		}
		recipe := string(out)
		for _, want := range append([]string{"set -e; for module in probe-a probe-b; do"}, runs...) {
			if !strings.Contains(recipe, want) {
				t.Errorf("make %s does not run once per module in FIPS_MODULES: no %q in\n%s", target, want, recipe)
			}
		}
		for _, module := range fipsModules {
			if strings.Contains(recipe, module) {
				t.Errorf("make %s names the module %s itself instead of taking it from FIPS_MODULES:\n%s", target, module, recipe)
			}
		}
	}

	var prewarmed []string
	for _, instruction := range dockerfileInstructions(dockerfile) {
		for _, m := range fipsPrewarm.FindAllStringSubmatch(instruction, -1) {
			prewarmed = append(prewarmed, m[1])
		}
	}
	if !slices.Equal(prewarmed, fipsModules) {
		t.Errorf("%s pre-warms the build cache for the modules %q, want %q", devcontainerDockerfile, prewarmed, fipsModules)
	}

	sources := map[string]string{"Makefile": makefile, devcontainerDockerfile: dockerfile}
	workflows := filepath.Join(".github", "workflows")
	entries, err := os.ReadDir(filepath.Join(repoRoot(t), workflows))
	if err != nil {
		t.Fatalf("read %s: %v", workflows, err)
	}
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); ext == ".yml" || ext == ".yaml" {
			rel := filepath.Join(workflows, e.Name())
			sources[rel] = readRepoFile(t, rel)
		}
	}
	if len(sources) == 2 {
		t.Fatalf("%s holds no workflow", workflows)
	}
	for rel, src := range sources {
		for _, m := range fipsPinnedValue.FindAllStringSubmatch(src, -1) {
			if !slices.Contains(fipsModules, m[1]) {
				t.Errorf("%s names GOFIPS140 %s, want only %s", rel, m[1], fipsModules[0])
			}
		}
	}
}
