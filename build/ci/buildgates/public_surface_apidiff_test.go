package buildgates

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/exp/apidiff"
	"golang.org/x/tools/go/packages"
)

// The exported-API diff gate: for the root module and every backend module,
// the exported API of the working tree is compared with the module's previous
// release and each change is classified compatible or incompatible. Before
// the version 1 release-candidate freeze (SURFACE_FREEZE unset or 0) an
// incompatible change is reported; from it (SURFACE_FREEZE=1) it fails.
// See docs/public-surface-stability/engineering.md.

const surfaceFreezeEnv = "SURFACE_FREEZE"

// surfaceFreeze parses the freeze setting. Any value but "", "0" and "1" is
// refused, so a typo cannot disarm the gate.
func surfaceFreeze(v string) (bool, error) {
	switch v {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, fmt.Errorf("%s=%q: want empty, 0 or 1", surfaceFreezeEnv, v)
}

// surfaceReport records a finding: an error when frozen, a log line otherwise.
func surfaceReport(tb testing.TB, frozen bool, format string, args ...any) {
	tb.Helper()
	msg := fmt.Sprintf(format, args...)
	if frozen {
		tb.Errorf("public surface: %s", msg)
		return
	}
	tb.Logf("public surface (%s unset, reported only): %s", surfaceFreezeEnv, msg)
}

// surfaceSource finds and fetches a module's previous release.
type surfaceSource struct {
	// previous returns the highest released version, or "" when none exists.
	previous func(modPath string) (string, error)
	// fetch returns the directory holding modPath at version.
	fetch func(modPath, version string) (string, error)
}

// goEnv is the environment every go command here runs in: no workspace, and
// no GOFLAGS from the caller steering module resolution.
func goEnv() []string {
	return append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
}

// proxySource asks the go command, run outside any module, as a consumer would.
func proxySource(t *testing.T) surfaceSource {
	work := t.TempDir()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command("go", args...)
		cmd.Dir = work
		cmd.Env = goEnv()
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
	return surfaceSource{
		previous: func(modPath string) (string, error) {
			out, err := run("list", "-m", "-versions", modPath)
			if err != nil {
				return "", err
			}
			// "path v1 v2 ...", ascending in semver order.
			fields := strings.Fields(string(out))
			if len(fields) < 2 {
				return "", nil
			}
			return fields[len(fields)-1], nil
		},
		fetch: func(modPath, version string) (string, error) {
			out, err := run("mod", "download", "-json", modPath+"@"+version)
			if err != nil {
				return "", err
			}
			var m struct{ Dir, Error string }
			if err := json.Unmarshal(out, &m); err != nil {
				return "", err
			}
			if m.Error != "" || m.Dir == "" {
				return "", fmt.Errorf("go mod download %s@%s: %s", modPath, version, m.Error)
			}
			return m.Dir, nil
		},
	}
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)\s*$`)

// goModPath reads the module path from dir/go.mod.
func goModPath(dir string) (string, error) {
	src, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", err
	}
	m := moduleLine.FindSubmatch(src)
	if m == nil {
		return "", fmt.Errorf("%s/go.mod has no module line", dir)
	}
	return string(m[1]), nil
}

// loadSurface type-checks the module in dir and returns its public packages:
// every package but internal and main ones, and those with no non-test file
// that builds for this platform without build tags.
func loadSurface(dir string) ([]*types.Package, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedTypes |
			packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir: dir,
		Env: goEnv(),
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, err
	}
	var out []*types.Package
	for _, p := range pkgs {
		if p.Name == "main" || isInternal(p.PkgPath) {
			continue
		}
		if len(p.GoFiles) == 0 && len(p.CompiledGoFiles) == 0 {
			continue // every file is a test or excluded by a build constraint
		}
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("%s: %v", p.PkgPath, p.Errors[0])
		}
		out = append(out, p.Types)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s holds no public package", dir)
	}
	return out, nil
}

func isInternal(pkgPath string) bool {
	return strings.HasSuffix(pkgPath, "/internal") || strings.Contains(pkgPath, "/internal/")
}

// checkSurfaceModule compares the working-tree module in dir with its
// previous release and reports what changed. It returns the number of
// incompatible changes found.
func checkSurfaceModule(tb testing.TB, frozen bool, src surfaceSource, dir string) int {
	tb.Helper()
	modPath, err := goModPath(dir)
	if err != nil {
		tb.Errorf("public surface: %v", err)
		return 0
	}
	prev, err := src.previous(modPath)
	if err != nil {
		surfaceReport(tb, frozen, "%s: cannot list its releases: %v", modPath, err)
		return 0
	}
	if prev == "" {
		tb.Logf("public surface: %s skipped: no previous release to compare with", modPath)
		return 0
	}
	oldDir, err := src.fetch(modPath, prev)
	if err != nil {
		surfaceReport(tb, frozen, "%s: cannot fetch %s: %v", modPath, prev, err)
		return 0
	}
	oldPkgs, err := loadSurface(oldDir)
	if err != nil {
		surfaceReport(tb, frozen, "%s@%s: cannot load: %v", modPath, prev, err)
		return 0
	}
	newPkgs, err := loadSurface(dir)
	if err != nil {
		tb.Errorf("public surface: %s working tree: cannot load: %v", modPath, err)
		return 0
	}
	report := apidiff.ModuleChanges(
		&apidiff.Module{Path: modPath, Packages: oldPkgs},
		&apidiff.Module{Path: modPath, Packages: newPkgs},
	)
	incompatible := 0
	for _, c := range report.Changes {
		if c.Compatible {
			tb.Logf("public surface: %s since %s, compatible: %s", modPath, prev, c.Message)
			continue
		}
		incompatible++
		surfaceReport(tb, frozen, "%s since %s, incompatible: %s", modPath, prev, c.Message)
	}
	tb.Logf("public surface: %s against %s: %d change(s), %d incompatible", modPath, prev, len(report.Changes), incompatible)
	return incompatible
}

var backendModulesLine = regexp.MustCompile(`(?m)^BACKEND_MODULES := (.+)$`)

// surfaceModuleDirs returns the root module and every backend module the
// Makefile lists.
func surfaceModuleDirs(t *testing.T, root string) []string {
	t.Helper()
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	m := backendModulesLine.FindSubmatch(mk)
	if m == nil {
		t.Fatal("Makefile: no BACKEND_MODULES line")
	}
	dirs := []string{root}
	for _, b := range strings.Fields(string(m[1])) {
		dirs = append(dirs, filepath.Join(root, b))
	}
	return dirs
}

func TestPublicSurfaceAPIDiff(t *testing.T) {
	frozen, err := surfaceFreeze(os.Getenv(surfaceFreezeEnv))
	if err != nil {
		t.Fatal(err)
	}
	root := repoRoot(t)
	src := proxySource(t)
	for _, dir := range surfaceModuleDirs(t, root) {
		rel, _ := filepath.Rel(root, dir)
		t.Run(rel, func(t *testing.T) {
			checkSurfaceModule(t, frozen, src, dir)
		})
	}
}

// surfaceRecorder stands in for a test so the gate's verdict can be observed.
type surfaceRecorder struct {
	testing.TB
	errors int
	logs   []string
}

func (r *surfaceRecorder) Helper() {}
func (r *surfaceRecorder) Errorf(format string, args ...any) {
	r.errors++
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}
func (r *surfaceRecorder) Logf(format string, args ...any) {
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}

// writeSurfaceModule writes a one-package module with the given source.
func writeSurfaceModule(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/surface\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "surface.go"), []byte("package surface\n\n"+src), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fixedRelease serves oldDir as the module's only previous release.
func fixedRelease(oldDir string) surfaceSource {
	return surfaceSource{
		previous: func(string) (string, error) { return "v1.0.0", nil },
		fetch:    func(string, string) (string, error) { return oldDir, nil },
	}
}

func TestPublicSurfaceAPIDiff_Classify(t *testing.T) {
	old := writeSurfaceModule(t, "func A() {}\n\ntype T struct{ X int }\n")
	compatible := writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n\ntype T struct{ X, Y int }\n")
	incompatible := writeSurfaceModule(t, "func A(int) {}\n\ntype T struct{ X int }\n")

	for _, frozen := range []bool{false, true} {
		t.Run(fmt.Sprintf("compatible/frozen=%v", frozen), func(t *testing.T) {
			r := &surfaceRecorder{TB: t}
			if n := checkSurfaceModule(r, frozen, fixedRelease(old), compatible); n != 0 {
				t.Errorf("%d incompatible change(s) in a compatible one: %q", n, r.logs)
			}
			if r.errors != 0 {
				t.Errorf("a compatible change failed: %q", r.logs)
			}
			if !containsLog(r.logs, "compatible: B: added") {
				t.Errorf("the added function was not reported: %q", r.logs)
			}
		})
	}

	t.Run("incompatible/unset", func(t *testing.T) {
		r := &surfaceRecorder{TB: t}
		if n := checkSurfaceModule(r, false, fixedRelease(old), incompatible); n != 1 {
			t.Errorf("%d incompatible change(s), want 1: %q", n, r.logs)
		}
		if r.errors != 0 {
			t.Errorf("unset, an incompatible change failed: %q", r.logs)
		}
		if !containsLog(r.logs, "reported only") || !containsLog(r.logs, "incompatible: A: changed") {
			t.Errorf("unset, the incompatible change was not reported: %q", r.logs)
		}
	})

	t.Run("incompatible/set", func(t *testing.T) {
		r := &surfaceRecorder{TB: t}
		checkSurfaceModule(r, true, fixedRelease(old), incompatible)
		if r.errors != 1 {
			t.Errorf("set, %d error(s), want the failure: %q", r.errors, r.logs)
		}
	})

	t.Run("removed package is incompatible", func(t *testing.T) {
		withSub := writeSurfaceModule(t, "func A() {}\n\ntype T struct{ X int }\n")
		if err := os.MkdirAll(filepath.Join(withSub, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(withSub, "sub", "sub.go"), []byte("package sub\n\nfunc S() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		r := &surfaceRecorder{TB: t}
		if n := checkSurfaceModule(r, true, fixedRelease(withSub), old); n == 0 || r.errors == 0 {
			t.Errorf("a removed package passed: %q", r.logs)
		}
	})

	for _, frozen := range []bool{false, true} {
		t.Run(fmt.Sprintf("no release/frozen=%v", frozen), func(t *testing.T) {
			r := &surfaceRecorder{TB: t}
			src := surfaceSource{
				previous: func(string) (string, error) { return "", nil },
				fetch: func(string, string) (string, error) {
					t.Error("fetched a release that does not exist")
					return "", nil
				},
			}
			checkSurfaceModule(r, frozen, src, compatible)
			if r.errors != 0 || !containsLog(r.logs, "skipped: no previous release") {
				t.Errorf("a module with no release was not skipped with its reason: %q", r.logs)
			}
		})
	}
}

// TestPublicSurfaceAPIDiff_Unreachable shows a release that cannot be listed
// or fetched is reported when unset and fails when set.
func TestPublicSurfaceAPIDiff_Unreachable(t *testing.T) {
	mod := writeSurfaceModule(t, "func A() {}\n")
	broken := errors.New("proxy unreachable")
	for name, src := range map[string]surfaceSource{
		"list": {previous: func(string) (string, error) { return "", broken }},
		"fetch": {
			previous: func(string) (string, error) { return "v1.0.0", nil },
			fetch:    func(string, string) (string, error) { return "", broken },
		},
		"load": fixedRelease(t.TempDir()),
	} {
		t.Run(name, func(t *testing.T) {
			unset, set := &surfaceRecorder{TB: t}, &surfaceRecorder{TB: t}
			checkSurfaceModule(unset, false, src, mod)
			checkSurfaceModule(set, true, src, mod)
			if unset.errors != 0 || !containsLog(unset.logs, "reported only") {
				t.Errorf("unset: %q", unset.logs)
			}
			if set.errors != 1 {
				t.Errorf("set: %d error(s), want 1: %q", set.errors, set.logs)
			}
		})
	}
}

func TestPublicSurfaceAPIDiff_FreezeSetting(t *testing.T) {
	for _, tc := range []struct {
		in              string
		frozen, refused bool
	}{
		{"", false, false}, {"0", false, false}, {"1", true, false},
		{"yes", false, true}, {"true", false, true}, {" 1", false, true},
	} {
		frozen, err := surfaceFreeze(tc.in)
		if frozen != tc.frozen || (err != nil) != tc.refused {
			t.Errorf("surfaceFreeze(%q) = %v, %v", tc.in, frozen, err)
		}
	}
}

func TestPublicSurfaceAPIDiff_ModuleDirs(t *testing.T) {
	dir := t.TempDir()
	if _, err := goModPath(dir); err == nil {
		t.Error("a directory with no go.mod has a module path")
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("go 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := goModPath(dir); err == nil {
		t.Error("a go.mod with no module line has a module path")
	}
	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, false, fixedRelease(dir), dir)
	if r.errors != 1 {
		t.Errorf("a working tree with no module passed: %q", r.logs)
	}
	dirs := surfaceModuleDirs(t, repoRoot(t))
	if len(dirs) < 2 {
		t.Errorf("modules %q: want the root and the backends", dirs)
	}
}

func containsLog(logs []string, s string) bool {
	for _, l := range logs {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}
