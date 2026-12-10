package buildgates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const goPkgsBackends = "backends/amdsev backends/armtrustzone backends/inteltdx backends/tpm"

// goPkgs runs scripts/go-pkgs.sh with the selection in GO_TEST_PKGS.
func goPkgs(t *testing.T, sel string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(repoRoot(t), "scripts", "go-pkgs.sh"), "GO_TEST_PKGS"}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "GO_TEST_PKGS="+sel)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestGoPkgsMapsEachPatternToItsModule(t *testing.T) {
	for _, tc := range []struct{ sel, want string }{
		{"./providertest ./backends/tpm/...", ".:./providertest\nbackends/tpm:./...\n"},
		{".", ".:.\n"},
		{"./backends/tpm", "backends/tpm:.\n"},
		{"./backends/armtrustzone/sub/...", "backends/armtrustzone:./sub/...\n"},
		{"./backends/...", "backends/amdsev:./...\nbackends/armtrustzone:./...\nbackends/inteltdx:./...\nbackends/tpm:./...\n"},
		{"./...", "backends/amdsev:./...\nbackends/armtrustzone:./...\nbackends/inteltdx:./...\nbackends/tpm:./...\n.:./...\n"},
		{"./build/ci/buildgates/...", ""},
	} {
		out, err := goPkgs(t, tc.sel, goPkgsBackends, "build/ci/buildgates")
		if err != nil {
			t.Errorf("GO_TEST_PKGS=%q: %v\n%s", tc.sel, err, out)
			continue
		}
		// A pattern in a module the target does not run is reported on stderr.
		lines := []string{}
		for _, l := range strings.SplitAfter(out, "\n") {
			if l != "" && !strings.HasPrefix(l, "GO_TEST_PKGS:") {
				lines = append(lines, l)
			}
		}
		if got := strings.Join(lines, ""); got != tc.want {
			t.Errorf("GO_TEST_PKGS=%q: got\n%s\nwant\n%s", tc.sel, got, tc.want)
		}
	}
}

func TestGoPkgsRefusesWhatItCannotPlace(t *testing.T) {
	for _, sel := range []string{"./nope", "./backends/nope/...", "providertest", "./x;rm", "./../x", "./a/../b", "$(shell true)", "./.git"} {
		out, err := goPkgs(t, sel, goPkgsBackends)
		if err == nil {
			t.Errorf("GO_TEST_PKGS=%q was accepted:\n%s", sel, out)
		}
	}
}

// makeN prints the recipe make would run for target with the extra arguments.
func makeN(t *testing.T, target string, args ...string) string {
	t.Helper()
	cmd := exec.Command("make", append([]string{"-n", "--no-print-directory", target}, args...)...)
	cmd.Dir = repoRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n %s %v: %v\n%s", target, args, err, out)
	}
	return string(out)
}

func requireIn(t *testing.T, what, recipe string, want, banned []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(recipe, w) {
			t.Errorf("%s does not run %q:\n%s", what, w, recipe)
		}
	}
	for _, b := range banned {
		if strings.Contains(recipe, b) {
			t.Errorf("%s runs %q, which the selection does not name:\n%s", what, b, recipe)
		}
	}
}

func TestMakeUnsetSelectionRunsEveryPackage(t *testing.T) {
	every := []string{" .\n", "./providertest", "./backendtest", "./internal/memscan", "for m in " + goPkgsBackends + ";"}
	requireIn(t, "make test", makeN(t, "test"), every, []string{"coverage-selected"})
	requireIn(t, "make coverage", makeN(t, "coverage"),
		append(every, "coverage-enclave.out", "coverage-memscan.out"), []string{"coverage-selected"})
	requireIn(t, "make lint-go", makeN(t, "lint-go"),
		[]string{"cd build/ci/buildgates", "for m in " + goPkgsBackends + ";", "./..."}, nil)
}

func TestMakeSelectionRunsOnlyTheNamedPackages(t *testing.T) {
	sel := "GO_TEST_PKGS=./providertest ./backends/tpm/..."
	others := []string{"./backendtest", "./internal/memscan", "backends/amdsev", "backends/armtrustzone", "backends/inteltdx", "for m in"}
	requireIn(t, "make test "+sel, makeN(t, "test", sel),
		[]string{"-race -count=1 -cpu=1,2,8 -timeout=900s ./providertest", "(cd backends/tpm && \"$GOCMD\" test -race -count=1 -cpu=1,2,8 -timeout=900s ./...)"},
		others)
	requireIn(t, "make coverage "+sel, makeN(t, "coverage", sel),
		[]string{"-coverprofile=coverage-selected.out ./providertest", "scripts/coverage-gate.sh \"$COVERAGE_THRESHOLD\" coverage-selected.out", "cd backends/tpm"},
		append(others, "coverage-enclave.out"))
	requireIn(t, "make lint-go GO_LINT_PKGS=./providertest", makeN(t, "lint-go", "GO_LINT_PKGS=./providertest"),
		[]string{"run --allow-serial-runners --timeout=5m ./providertest"},
		[]string{"cd ", "./...", "for m in"})
}

func TestMakeSelectionValueNeverReachesMake(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "ran")
	cmd := exec.Command("make", "-n", "--no-print-directory", "test", "GO_TEST_PKGS=$(shell touch "+mark+")")
	cmd.Dir = repoRoot(t)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Errorf("make test accepted a GO_TEST_PKGS that is no package pattern:\n%s", out)
	}
	if _, serr := os.Stat(mark); serr == nil {
		t.Errorf("make expanded the GO_TEST_PKGS value as make source")
	}
}
