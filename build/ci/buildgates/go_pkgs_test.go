package buildgates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const goPkgsBackends = "backends/amdsev backends/armtrustzone backends/inteltdx backends/tpm"

// goPkgs runs scripts/go-pkgs.sh with the selection in GO_TEST_PKGS and
// returns its stdout, which the Makefile splices into a recipe, and its stderr.
func goPkgs(t *testing.T, sel string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(repoRoot(t), "scripts", "go-pkgs.sh"), "GO_TEST_PKGS"}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "GO_TEST_PKGS="+sel)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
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
		got, note, err := goPkgs(t, tc.sel, goPkgsBackends, "build/ci/buildgates")
		if err != nil {
			t.Errorf("GO_TEST_PKGS=%q: %v\n%s%s", tc.sel, err, got, note)
			continue
		}
		if got != tc.want {
			t.Errorf("GO_TEST_PKGS=%q: got\n%s\nwant\n%s", tc.sel, got, tc.want)
		}
		// A pattern in a module the target does not run is reported on stderr.
		if reported := strings.Contains(note, tc.sel+" is in build/ci/buildgates, which this target does not run"); reported != (tc.want == "") {
			t.Errorf("GO_TEST_PKGS=%q: stderr reports a module the target does not run: %v, want %v:\n%s", tc.sel, reported, tc.want == "", note)
		}
	}
}

func TestGoPkgsRefusesWhatItCannotPlace(t *testing.T) {
	for _, sel := range []string{"./nope", "./backends/nope/...", "providertest", "./x;rm", "./../x", "./a/../b", "$(shell true)", "./.git", "./backends/tpm/x;rm", "./backends/tpm/../../x"} {
		out, _, err := goPkgs(t, sel, goPkgsBackends)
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
		[]string{"&& \"$bin\" run --allow-serial-runners --timeout=5m ./... && \\\n(cd build/ci/buildgates", "for m in " + goPkgsBackends + ";", "./..."}, nil)
}

func TestMakeSelectionRunsOnlyTheNamedPackages(t *testing.T) {
	sel := "GO_TEST_PKGS=./providertest ./backends/tpm/..."
	others := []string{"./backendtest", "./internal/memscan", "backends/amdsev", "backends/armtrustzone", "backends/inteltdx", "for m in"}
	requireIn(t, "make test "+sel, makeN(t, "test", sel),
		[]string{"-race -count=1 -cpu=1,2,8 -timeout=900s ./providertest", "(cd backends/tpm && \"$GOCMD\" test -race -count=1 -cpu=1,2,8 -timeout=900s ./...)"},
		append(others, " .\n"))
	requireIn(t, "make coverage "+sel, makeN(t, "coverage", sel),
		[]string{"-coverprofile=coverage-selected.out ./providertest", "scripts/coverage-gate.sh \"$COVERAGE_THRESHOLD\" coverage-selected.out", "cd backends/tpm"},
		append(others, "coverage-enclave.out"))
	requireIn(t, "make lint-go GO_LINT_PKGS=./providertest", makeN(t, "lint-go", "GO_LINT_PKGS=./providertest"),
		[]string{"run --allow-serial-runners --timeout=5m ./providertest"},
		[]string{"cd ", "./...", "for m in"})
	sel = "GO_LINT_PKGS=./backends/tpm/... ./build/ci/buildgates/..."
	requireIn(t, "make lint-go "+sel, makeN(t, "lint-go", sel),
		[]string{"(cd backends/tpm && \"$bin\" run --allow-serial-runners --timeout=5m ./...)", "(cd build/ci/buildgates && \"$bin\" run --allow-serial-runners --timeout=5m ./...)"},
		[]string{"backends/amdsev", "backends/armtrustzone", "backends/inteltdx", "for m in"})
}

func TestMakeSelectionValueNeverReachesMake(t *testing.T) {
	for _, tc := range []struct{ target, name string }{{"test", "GO_TEST_PKGS"}, {"lint-go", "GO_LINT_PKGS"}} {
		mark := filepath.Join(t.TempDir(), "ran")
		cmd := exec.Command("make", "-n", "--no-print-directory", tc.target, tc.name+"=$(shell touch "+mark+")")
		cmd.Dir = repoRoot(t)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("make %s accepted a %s that is no package pattern:\n%s", tc.target, tc.name, out)
		}
		if _, serr := os.Stat(mark); serr == nil {
			t.Errorf("make expanded the %s value as make source", tc.name)
		}
	}
}
