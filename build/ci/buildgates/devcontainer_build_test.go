package buildgates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// `devcontainer.sh build` (make docker-build) builds content-tagged images,
// and two jobs on one daemon race to the same tag: the loser's BuildKit export
// fails with "already exists" (main run 59297). These tests drive the real
// script against a fake docker that holds the tags listed in FAKE_HELD.

// fakeBuildDocker logs every call to FAKE_LOG. `image inspect <ref>` succeeds
// when FAKE_HELD lists ref. `build` and `compose ... build` succeed and add
// the tag they build to FAKE_HELD, as a load into the image store would,
// unless FAKE_NOLOAD is set; with FAKE_FAIL set they fail, and with FAKE_RACE
// set as well the tag is added to FAKE_HELD first, as another job on the
// daemon would. `buildx inspect` succeeds when FAKE_BUILDER is set; every
// other `buildx` call succeeds.
const fakeBuildDocker = `#!/bin/sh
echo "docker $*" >> "$FAKE_LOG"
held() {
  while IFS= read -r l; do [ "$l" = "$1" ] && return 0; done < "$FAKE_HELD"
  return 1
}
tagof() {
  if [ "$1" = compose ]; then echo "$GO_ENCLAVE_IT_IMAGE"; return; fi
  while [ $# -gt 0 ]; do
    if [ "$1" = -t ]; then echo "$2"; return; fi
    shift
  done
}
case $1 in
  image) [ "$2" = inspect ] && held "$3"; exit ;;
  buildx) [ "$2" = inspect ] || exit 0; [ -n "${FAKE_BUILDER-}" ]; exit ;;
  build|compose)
    if [ -z "${FAKE_FAIL-}" ]; then
      [ -n "${FAKE_NOLOAD-}" ] || tagof "$@" >> "$FAKE_HELD"
      exit 0
    fi
    [ -z "${FAKE_RACE-}" ] || tagof "$@" >> "$FAKE_HELD"
    echo 'ERROR: failed to build: image already exists' >&2
    exit 1 ;;
esac
exit 0
`

const fakeBuildITImage = "go-enclave-ci-it:0123456789ab"

// runDevcontainerBuild runs `devcontainer.sh build` with the fake docker,
// holding the tags in held, and returns the output, the docker calls and
// whether it succeeded.
func runDevcontainerBuild(t *testing.T, held []string, over map[string]string) (string, []string, bool) {
	t.Helper()
	return runDevcontainer(t, held, over, "build")
}

// runDevcontainer runs `devcontainer.sh <args>` with the fake docker, as
// runDevcontainerBuild. BUILDX_BUILDER is empty and CI_CGROUP_PARENT unset
// unless over sets them.
func runDevcontainer(t *testing.T, held []string, over map[string]string, args ...string) (string, []string, bool) {
	t.Helper()
	root := repoRoot(t)
	bin := t.TempDir()
	scratch := t.TempDir()
	log := filepath.Join(scratch, "calls.log")
	heldFile := filepath.Join(scratch, "held")
	writeExecutable(t, filepath.Join(bin, "docker"), []byte(fakeBuildDocker))
	body := ""
	for _, h := range held {
		body += h + "\n"
	}
	if err := os.WriteFile(heldFile, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"PATH":                bin + ":" + os.Getenv("PATH"),
		"FAKE_LOG":            log,
		"FAKE_HELD":           heldFile,
		"FAKE_FAIL":           "",
		"FAKE_RACE":           "",
		"FAKE_NOLOAD":         "",
		"FAKE_BUILDER":        "",
		"BUILDX_BUILDER":      "",
		"GO_ENCLAVE_IT_IMAGE": fakeBuildITImage,
	}
	for k, v := range over {
		env[k] = v
	}
	var base []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CI_CGROUP_PARENT=") {
			base = append(base, kv)
		}
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(root, "scripts", "devcontainer.sh")}, args...)...)
	cmd.Dir = root
	cmd.Env = layerEnv(base, env)
	out, err := cmd.CombinedOutput()
	return string(out), readCallLog(t, log), err == nil
}

func toolchainRef(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("sh", "scripts/devcontainer.sh", "tag")
	cmd.Dir = repoRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("devcontainer.sh tag: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// builds counts the toolchain and integration builds in the docker calls and
// reports whether the toolchain's :latest alias was set by `docker tag`.
func builds(calls []string, ref string) (toolchain, integration int, latest bool) {
	for _, c := range calls {
		switch {
		case strings.HasPrefix(c, "docker build "):
			toolchain++
		case strings.HasPrefix(c, "docker compose ") && strings.HasSuffix(c, " build integration"):
			integration++
		case c == "docker tag "+ref+" go-enclave-toolchain:latest":
			latest = true
		}
	}
	return toolchain, integration, latest
}

// A stage whose content tag the daemon holds is not built; the toolchain's
// :latest alias is still set.
func TestScriptsDevcontainer_BuildSkipsAHeldTag(t *testing.T) {
	ref := toolchainRef(t)
	out, calls, ok := runDevcontainerBuild(t, []string{ref, fakeBuildITImage}, nil)
	if !ok {
		t.Fatalf("build failed with both tags held:\n%s", out)
	}
	tc, it, latest := builds(calls, ref)
	if tc != 0 || it != 0 {
		t.Fatalf("built a held tag (toolchain=%d integration=%d):\n%s", tc, it, strings.Join(calls, "\n"))
	}
	if !latest {
		t.Fatalf("did not tag %s as go-enclave-toolchain:latest:\n%s", ref, strings.Join(calls, "\n"))
	}
}

// A build that fails while another job tags the same content counts as built.
func TestScriptsDevcontainer_BuildLostToARaceCountsAsBuilt(t *testing.T) {
	ref := toolchainRef(t)
	out, calls, ok := runDevcontainerBuild(t, nil, map[string]string{"FAKE_FAIL": "1", "FAKE_RACE": "1"})
	if !ok {
		t.Fatalf("a build lost to a race on its content tag failed:\n%s", out)
	}
	tc, it, latest := builds(calls, ref)
	if tc != 1 || it != 1 || !latest {
		t.Fatalf("toolchain=%d integration=%d latest=%v, want 1, 1, true:\n%s", tc, it, latest, strings.Join(calls, "\n"))
	}
}

// A build that fails with its tag not held fails, at either stage.
func TestScriptsDevcontainer_BuildFailsWhenTheTagIsNotHeld(t *testing.T) {
	ref := toolchainRef(t)
	out, calls, ok := runDevcontainerBuild(t, nil, map[string]string{"FAKE_FAIL": "1"})
	if ok || !strings.Contains(out, "building "+ref+" failed") {
		t.Fatalf("a failed toolchain build with no held tag passed (ok=%v):\n%s", ok, out)
	}
	if _, it, _ := builds(calls, ref); it != 0 {
		t.Fatalf("built the integration image after the toolchain failed:\n%s", strings.Join(calls, "\n"))
	}

	out, _, ok = runDevcontainerBuild(t, []string{ref}, map[string]string{"FAKE_FAIL": "1"})
	if ok || !strings.Contains(out, "building "+fakeBuildITImage+" failed") {
		t.Fatalf("a failed integration build with no held tag passed (ok=%v):\n%s", ok, out)
	}
}

// `devcontainer.sh build-it` (make docker-build-it) builds the integration
// image alone: never the toolchain, held or not, and not a held integration tag.
func TestScriptsDevcontainer_BuildITBuildsTheIntegrationImageAlone(t *testing.T) {
	ref := toolchainRef(t)
	for _, held := range [][]string{nil, {ref}} {
		out, calls, ok := runDevcontainer(t, held, nil, "build-it")
		if !ok {
			t.Fatalf("build-it failed (held %v):\n%s", held, out)
		}
		tc, it, latest := builds(calls, ref)
		if tc != 0 || latest || it != 1 {
			t.Fatalf("held %v: toolchain=%d latest=%v integration=%d, want 0, false, 1:\n%s", held, tc, latest, it, strings.Join(calls, "\n"))
		}
	}

	out, calls, ok := runDevcontainer(t, []string{fakeBuildITImage}, nil, "build-it")
	if !ok {
		t.Fatalf("build-it failed with its tag held:\n%s", out)
	}
	if tc, it, _ := builds(calls, ref); tc != 0 || it != 0 {
		t.Fatalf("built with the integration tag held (toolchain=%d integration=%d):\n%s", tc, it, strings.Join(calls, "\n"))
	}

	out, _, ok = runDevcontainer(t, nil, map[string]string{"FAKE_FAIL": "1"}, "build-it")
	if ok || !strings.Contains(out, "building "+fakeBuildITImage+" failed") {
		t.Fatalf("a failed integration build with no held tag passed (ok=%v):\n%s", ok, out)
	}
}

// docker-build-it runs `devcontainer.sh build-it` with IT_IMAGE as the tag,
// and no proxy or cache address as a build argument.
func TestMakefile_DockerBuildITRunsBuildIT(t *testing.T) {
	mk, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(mk), "\ndocker-build-it:\n")
	if !ok {
		t.Fatal("Makefile: no docker-build-it target")
	}
	recipe, _, _ := strings.Cut(rest, "\n\n")
	if !strings.Contains(recipe, `GO_ENCLAVE_IT_IMAGE="$$IT_IMAGE" sh scripts/devcontainer.sh build-it`) {
		t.Errorf("Makefile docker-build-it does not run devcontainer.sh build-it with IT_IMAGE:\n%s", recipe)
	}
	if strings.Contains(recipe, "--build-arg") {
		t.Errorf("Makefile docker-build-it passes a build argument:\n%s", recipe)
	}
}

// buildCall returns the toolchain's `docker build` call.
func buildCall(t *testing.T, calls []string) string {
	t.Helper()
	for _, c := range calls {
		if strings.HasPrefix(c, "docker build ") {
			return c
		}
	}
	t.Fatalf("no docker build call:\n%s", strings.Join(calls, "\n"))
	return ""
}

// A selected buildx builder keeps its result in its own store: with
// BUILDX_BUILDER set the toolchain build loads it; with none set (a developer
// host, a lane) the build is today's.
func TestScriptsDevcontainer_BuildLoadsTheResultWithASelectedBuilder(t *testing.T) {
	ref := toolchainRef(t)
	out, calls, ok := runDevcontainerBuild(t, nil, map[string]string{"BUILDX_BUILDER": "ci-1-1-image-0"})
	if !ok {
		t.Fatalf("build with a selected builder failed:\n%s", out)
	}
	if c := buildCall(t, calls); !strings.HasSuffix(c, " --load .") {
		t.Errorf("with BUILDX_BUILDER set the toolchain build does not load its result: %s", c)
	}
	if tc, it, latest := builds(calls, ref); tc != 1 || it != 1 || latest {
		t.Errorf("toolchain=%d integration=%d latest-by-tag=%v, want 1, 1, false:\n%s", tc, it, latest, strings.Join(calls, "\n"))
	}

	out, calls, ok = runDevcontainerBuild(t, nil, nil)
	if !ok {
		t.Fatalf("build with no builder set failed:\n%s", out)
	}
	if c := buildCall(t, calls); strings.Contains(c, "--load") {
		t.Errorf("with no builder set the toolchain build passes --load: %s", c)
	}
}

// A build that succeeds but leaves its tag out of the daemon's image store
// fails: later steps inspect, save and run the image.
func TestScriptsDevcontainer_BuildFailsWhenTheResultIsNotInTheStore(t *testing.T) {
	ref := toolchainRef(t)
	out, _, ok := runDevcontainerBuild(t, nil, map[string]string{"FAKE_NOLOAD": "1"})
	if ok || !strings.Contains(out, ref+" was built but is not in the daemon's image store") {
		t.Fatalf("a toolchain build that loaded nothing passed (ok=%v):\n%s", ok, out)
	}
	out, _, ok = runDevcontainerBuild(t, []string{ref}, map[string]string{"FAKE_NOLOAD": "1"})
	if ok || !strings.Contains(out, fakeBuildITImage+" was built but is not in the daemon's image store") {
		t.Fatalf("an integration build that loaded nothing passed (ok=%v):\n%s", ok, out)
	}
}

// builder-create makes a docker-container builder running the BuildKit image
// pinned in scripts/tool-pins.sh (BUILDKIT_IMAGE), under CI_CGROUP_PARENT
// (default ci.slice, empty for none), validated as in-toolchain-image.sh
// validates it.
func TestScriptsDevcontainer_BuilderCreateChargesTheCISlice(t *testing.T) {
	buildkitImage := pinnedBuildkitImage(t)
	for _, tc := range []struct {
		name   string
		over   map[string]string
		want   string
		failed bool
	}{
		{"default", nil, "docker buildx create --name ci-7-1-image-0 --driver docker-container --driver-opt image=" + buildkitImage + " --driver-opt cgroup-parent=ci.slice --bootstrap", false},
		{"named", map[string]string{"CI_CGROUP_PARENT": "build.slice"}, "docker buildx create --name ci-7-1-image-0 --driver docker-container --driver-opt image=" + buildkitImage + " --driver-opt cgroup-parent=build.slice --bootstrap", false},
		{"empty", map[string]string{"CI_CGROUP_PARENT": ""}, "docker buildx create --name ci-7-1-image-0 --driver docker-container --driver-opt image=" + buildkitImage + " --bootstrap", false},
		{"invalid", map[string]string{"CI_CGROUP_PARENT": "-x; rm"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, calls, ok := runDevcontainer(t, nil, tc.over, "builder-create", "ci-7-1-image-0")
			if tc.failed {
				if ok || !strings.Contains(out, "CI_CGROUP_PARENT must be a cgroup name") || len(calls) != 0 {
					t.Fatalf("an invalid CI_CGROUP_PARENT was accepted (ok=%v):\n%s\n%s", ok, out, strings.Join(calls, "\n"))
				}
				return
			}
			if !ok || len(calls) != 1 || calls[0] != tc.want {
				t.Fatalf("ok=%v calls=%q, want one call %q:\n%s", ok, calls, tc.want, out)
			}
		})
	}
	if out, calls, ok := runDevcontainer(t, nil, nil, "builder-create", "--name"); ok || len(calls) != 0 {
		t.Fatalf("an option as the builder name was accepted:\n%s\n%s", out, strings.Join(calls, "\n"))
	}
}

// builder-rm removes the builder, and does nothing when it does not exist,
// so the always() step after a failed create still passes.
func TestScriptsDevcontainer_BuilderRmRemovesAnExistingBuilder(t *testing.T) {
	out, calls, ok := runDevcontainer(t, nil, map[string]string{"FAKE_BUILDER": "1"}, "builder-rm", "ci-7-1-image-0")
	if !ok || len(calls) != 2 || calls[1] != "docker buildx rm ci-7-1-image-0" {
		t.Fatalf("ok=%v calls=%q, want inspect then rm:\n%s", ok, calls, out)
	}
	out, calls, ok = runDevcontainer(t, nil, nil, "builder-rm", "ci-7-1-image-0")
	if !ok || len(calls) != 1 {
		t.Fatalf("ok=%v calls=%q, want inspect alone:\n%s", ok, calls, out)
	}
}
