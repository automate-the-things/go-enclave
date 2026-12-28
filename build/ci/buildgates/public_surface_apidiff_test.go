package buildgates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"golang.org/x/exp/apidiff"
	"golang.org/x/tools/go/packages"
)

// The exported-API diff gate: for the root module and every backend module,
// the exported API of the working tree is compared with the module's previous
// release and each change is classified compatible or incompatible. Before
// the version 1 release-candidate freeze (SURFACE_FREEZE unset or 0) an
// incompatible change is reported; from it (SURFACE_FREEZE=1) it fails. A
// release that cannot be listed, fetched or loaded fails in both states, so
// the gate never passes without a comparison. It needs the module proxy:
// `make check-public-surface` runs it, and `make lint-gates` does not.
// See docs/public-surface-stability/engineering.md.

const surfaceFreezeEnv = "SURFACE_FREEZE"

// surfaceReleaseEnv names the root release being cut, on a release tag's run.
const surfaceReleaseEnv = "SURFACE_RELEASE"

const (
	// surfaceAttempts and surfaceRetryWait bound the retries of a proxy
	// request: the wait grows by surfaceRetryWait after each failure.
	surfaceAttempts  = 3
	surfaceRetryWait = 10 * time.Second
	// surfaceAttemptTimeout ends one attempt, so a proxy that hangs fails.
	surfaceAttemptTimeout = 60 * time.Second
)

// surfaceUnpublished are the modules with no release yet: add a new module
// here, and remove it once its first tag exists.
var surfaceUnpublished = []string{}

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

// surfaceRelease parses the release being cut: empty, or a version.
func surfaceRelease(v string) (string, error) {
	if v != "" && !strings.HasPrefix(v, "v") {
		return "", fmt.Errorf("%s=%q: want empty or a version that starts with v", surfaceReleaseEnv, v)
	}
	return v, nil
}

// surfaceReport records an incompatible change: an error when frozen, a log
// line otherwise.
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
	// previous returns the version to compare with, or "" when none exists.
	previous func(modPath string) (string, error)
	// fetch returns the directory holding modPath at version.
	fetch func(modPath, version string) (string, error)
}

// goEnv is the environment every go command here runs in: no workspace, no
// GOFLAGS from the caller steering module resolution, and a GOPATH of its own.
// The go command keeps the checksum database's state in GOPATH/pkg/sumdb,
// which the caller may not be able to write. The module cache stays the
// caller's: its default lies in GOPATH, so it is named.
func goEnv(tb testing.TB) ([]string, error) {
	tb.Helper()
	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOMODCACHE: %w", err)
	}
	return append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod",
		"GOPATH="+tb.TempDir(), "GOMODCACHE="+strings.TrimSpace(string(out))), nil
}

// previousRelease returns the version to compare with: the last listed one,
// or, when release is the tag being released, the one before it. A release
// the proxy does not list yet compares with the last listed one. "" means
// there is no earlier release.
func previousRelease(versions []string, release string) string {
	last := len(versions) - 1
	if i := slices.Index(versions, release); i >= 0 {
		last = i - 1
	}
	if last < 0 {
		return ""
	}
	return versions[last]
}

// surfaceVersions judges the proxy's answer for modPath. A module in
// unpublished may have no version; for any other, an error or an empty list
// is a failure.
func surfaceVersions(unpublished []string, modPath string, versions []string, err error) ([]string, error) {
	if slices.Contains(unpublished, modPath) {
		if err != nil {
			return nil, nil
		}
		return versions, nil
	}
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("the module proxy lists no version of %s; add a module with no tag yet to surfaceUnpublished", modPath)
	}
	return versions, nil
}

// retry runs f until it succeeds, at most attempts times, and returns its
// last error. It sleeps between attempts, longer each time.
func retry(attempts int, sleep func(time.Duration), f func() ([]byte, error)) ([]byte, error) {
	for i := 1; ; i++ {
		out, err := f()
		if err == nil || i >= attempts {
			return out, err
		}
		sleep(time.Duration(i) * surfaceRetryWait)
	}
}

// proxySource asks the go command, run outside any module, as a consumer
// would. release is the root version being released, or "".
func proxySource(t *testing.T, release string) surfaceSource {
	t.Helper()
	work := t.TempDir()
	env, err := goEnv(t)
	if err != nil {
		t.Fatal(err)
	}
	run := func(attempts int, args ...string) ([]byte, error) {
		return retry(attempts, time.Sleep, func() ([]byte, error) {
			ctx, cancel := context.WithTimeout(context.Background(), surfaceAttemptTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", args...)
			cmd.Dir = work
			cmd.Env = env
			cmd.WaitDelay = 5 * time.Second // a child may still hold the pipes
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if ctx.Err() != nil {
				err = fmt.Errorf("no answer in %s: %w", surfaceAttemptTimeout, ctx.Err())
			}
			if err != nil {
				return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
			}
			return out, nil
		})
	}
	return surfaceSource{
		previous: func(modPath string) (string, error) {
			attempts := surfaceAttempts
			if slices.Contains(surfaceUnpublished, modPath) {
				attempts = 1
			}
			out, err := run(attempts, "list", "-m", "-versions", modPath)
			// "path v1 v2 ...", ascending in semver order.
			var versions []string
			if fields := strings.Fields(string(out)); len(fields) > 1 {
				versions = fields[1:]
			}
			versions, err = surfaceVersions(surfaceUnpublished, modPath, versions, err)
			if err != nil {
				return "", err
			}
			if modPath != modulePath {
				return previousRelease(versions, ""), nil // the release is a root tag
			}
			return previousRelease(versions, release), nil
		},
		fetch: func(modPath, version string) (string, error) {
			out, err := run(surfaceAttempts, "mod", "download", "-json", modPath+"@"+version)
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
			// The module cache is read-only, and loading with -mod=mod may
			// write go.sum: load a writable copy.
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(m.Dir)); err != nil {
				return "", err
			}
			return dir, nil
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
// every package but internal and main ones. env is goEnv's.
func loadSurface(dir string, env []string) ([]*types.Package, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedTypes |
			packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir: dir,
		Env: env,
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
			continue // every file is behind a build tag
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
// previous release and reports what changed. A comparison it cannot make is an
// error whatever frozen is. It returns the number of incompatible changes
// found.
func checkSurfaceModule(tb testing.TB, frozen bool, src surfaceSource, dir string) int {
	tb.Helper()
	modPath, err := goModPath(dir)
	if err != nil {
		tb.Errorf("public surface: %v", err)
		return 0
	}
	prev, err := src.previous(modPath)
	if err != nil {
		tb.Errorf("public surface: %s: cannot list its releases: %v", modPath, err)
		return 0
	}
	if prev == "" {
		tb.Logf("public surface: %s skipped: no previous release to compare with", modPath)
		return 0
	}
	oldDir, err := src.fetch(modPath, prev)
	if err != nil {
		tb.Errorf("public surface: %s: cannot fetch %s: %v", modPath, prev, err)
		return 0
	}
	env, err := goEnv(tb)
	if err != nil {
		tb.Errorf("public surface: %s: %v", modPath, err)
		return 0
	}
	oldPkgs, err := loadSurface(oldDir, env)
	if err != nil {
		tb.Errorf("public surface: %s@%s: cannot load: %v", modPath, prev, err)
		return 0
	}
	newPkgs, err := loadSurface(dir, env)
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
	release, err := surfaceRelease(os.Getenv(surfaceReleaseEnv))
	if err != nil {
		t.Fatal(err)
	}
	root := repoRoot(t)
	src := proxySource(t, release)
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

// TestPublicSurfaceAPIDiff_Unreachable shows a release that cannot be listed,
// fetched or loaded fails, whether the freeze is unset or set.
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
		for _, frozen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/frozen=%v", name, frozen), func(t *testing.T) {
				r := &surfaceRecorder{TB: t}
				checkSurfaceModule(r, frozen, src, mod)
				if r.errors != 1 {
					t.Errorf("%d error(s), want 1: %q", r.errors, r.logs)
				}
				if containsLog(r.logs, "reported only") {
					t.Errorf("a comparison that was not made is only reported: %q", r.logs)
				}
			})
		}
	}
}

func TestPublicSurfaceAPIDiff_PreviousRelease(t *testing.T) {
	two := []string{"v0.1.0", "v0.2.0"}
	for _, tc := range []struct {
		name     string
		versions []string
		release  string
		want     string
	}{
		{"no versions", nil, "", ""},
		{"no versions, a release", nil, "v0.1.0", ""},
		{"no release", two, "", "v0.2.0"},
		{"the last listed", two, "v0.2.0", "v0.1.0"},
		{"the first", two, "v0.1.0", ""},
		{"the only one", two[:1], "v0.1.0", ""},
		{"not listed yet", two, "v0.3.0", "v0.2.0"},
		{"pre-releases", []string{"v0.2.0-alpha", "v0.2.1-alpha"}, "v0.2.1-alpha", "v0.2.0-alpha"},
	} {
		if got := previousRelease(tc.versions, tc.release); got != tc.want {
			t.Errorf("%s: previousRelease(%q, %q) = %q, want %q", tc.name, tc.versions, tc.release, got, tc.want)
		}
	}
}

func TestPublicSurfaceAPIDiff_ReleaseSetting(t *testing.T) {
	for v, refused := range map[string]bool{"": false, "v0.1.0-alpha": false, "0.1.0": true, " v0.1.0": true, "backends/tpm/v0.1.0": true} {
		got, err := surfaceRelease(v)
		if (err != nil) != refused || (!refused && got != v) {
			t.Errorf("surfaceRelease(%q) = %q, %v", v, got, err)
		}
	}
}

func TestPublicSurfaceAPIDiff_Unpublished(t *testing.T) {
	const mod = "example.com/surface"
	broken := errors.New("proxy unreachable")
	one := []string{"v0.1.0"}
	for _, tc := range []struct {
		name     string
		listed   bool
		versions []string
		err      error
		want     []string
		wantErr  string
	}{
		{"published, error", false, nil, broken, nil, broken.Error()},
		{"published, empty", false, nil, nil, nil, "surfaceUnpublished"},
		{"published, one version", false, one, nil, one, ""},
		{"unpublished, error", true, nil, broken, nil, ""},
		{"unpublished, empty", true, nil, nil, nil, ""},
		{"unpublished, one version", true, one, nil, one, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unpublished := []string{"example.com/other"}
			if tc.listed {
				unpublished = append(unpublished, mod)
			}
			got, err := surfaceVersions(unpublished, mod, tc.versions, tc.err)
			if !slices.Equal(got, tc.want) {
				t.Errorf("versions %q, want %q", got, tc.want)
			}
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("error %v, want none", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("error %v, want one that says %q", err, tc.wantErr)
			}
		})
	}
}

func TestPublicSurfaceAPIDiff_Retries(t *testing.T) {
	waits := []time.Duration{10 * time.Second, 20 * time.Second}
	for _, tc := range []struct {
		name     string
		failures int
	}{
		{"two failures, then a success", 2},
		{"three failures", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var slept []time.Duration
			out, err := retry(surfaceAttempts, func(d time.Duration) { slept = append(slept, d) }, func() ([]byte, error) {
				calls++
				if calls <= tc.failures {
					return nil, fmt.Errorf("failure %d", calls)
				}
				return []byte("answer"), nil
			})
			if calls != 3 || !slices.Equal(slept, waits) {
				t.Errorf("%d attempt(s) with waits %v, want 3 with %v", calls, slept, waits)
			}
			if tc.failures < 3 {
				if err != nil || string(out) != "answer" {
					t.Errorf("got %q, %v, want the success", out, err)
				}
			} else if err == nil || err.Error() != "failure 3" {
				t.Errorf("error %v, want the last one", err)
			}
		})
	}
}

// servePublishedTree serves the tree at root as a release from a local module
// proxy and points the environment at it, with an empty module cache, whose
// path it returns.
func servePublishedTree(t *testing.T, root string) string {
	t.Helper()
	// consumerEnv reads the real module cache, so GOMODCACHE changes after it.
	for k, v := range consumerEnv(t, writeModuleProxy(t, root, fakeModuleVer)) {
		t.Setenv(k, v)
	}
	modcache := t.TempDir()
	t.Setenv("GOMODCACHE", modcache)
	t.Cleanup(func() {
		// The cache's files are read-only, which t.TempDir cannot remove.
		cmd := exec.Command("go", "clean", "-modcache")
		cmd.Env = append(os.Environ(), "GOMODCACHE="+modcache)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go clean -modcache: %v\n%s", err, out)
		}
	})
	return modcache
}

// TestPublicSurfaceAPIDiff_AgainstAPublishedTree runs the whole path offline:
// this tree, served as a release by a local module proxy, is listed, fetched,
// loaded and compared with itself. It sets the environment, so it is not
// parallel.
func TestPublicSurfaceAPIDiff_AgainstAPublishedTree(t *testing.T) {
	root := repoRoot(t)
	servePublishedTree(t, root)
	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, true, proxySource(t, ""), root)
	if r.errors != 0 || !containsLog(r.logs, "against "+fakeModuleVer+": 0 change(s), 0 incompatible") {
		t.Errorf("this tree against itself: %d error(s): %q", r.errors, r.logs)
	}
}

// TestPublicSurfaceAPIDiff_OwnGOPATH records the environment of every go
// command of a whole comparison, through a go command placed first in PATH:
// none may use the caller's GOPATH, and all use the caller's module cache.
func TestPublicSurfaceAPIDiff_OwnGOPATH(t *testing.T) {
	root := repoRoot(t)
	modcache := servePublishedTree(t, root)
	caller := t.TempDir()
	t.Setenv("GOPATH", caller)

	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	record := filepath.Join(bin, "record")
	shim := "#!/bin/sh\nprintf '%s\\t%s\\t%s\\n' \"$GOPATH\" \"$GOMODCACHE\" \"$*\" >>\"$SURFACE_TEST_RECORD\"\nexec \"$SURFACE_TEST_GO\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SURFACE_TEST_RECORD", record)
	t.Setenv("SURFACE_TEST_GO", realGo)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, true, proxySource(t, ""), root)
	if r.errors != 0 {
		t.Errorf("this tree against itself: %q", r.logs)
	}

	lists, downloads, loads := 0, 0, 0
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, record)), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			continue // the rest of an argument that holds a newline
		}
		args := f[2]
		switch {
		case args == "env GOMODCACHE":
			continue // asks for the caller's own setting
		case strings.HasPrefix(args, "list -m "):
			lists++
		case strings.HasPrefix(args, "mod download "):
			downloads++
		case strings.HasPrefix(args, "list ") && strings.HasSuffix(args, " ./..."):
			loads++
		}
		if f[0] == "" || f[0] == caller {
			t.Errorf("go %s: runs with the caller's GOPATH %q", args, f[0])
		}
		if f[1] != modcache {
			t.Errorf("go %s: GOMODCACHE is %q, want the caller's %q", args, f[1], modcache)
		}
	}
	if lists != 1 || downloads != 1 || loads != 2 {
		t.Errorf("recorded %d list(s), %d download(s) and %d load(s), want 1, 1 and 2", lists, downloads, loads)
	}
}

// TestPublicSurfaceAPIDiff_CallersModuleCache shows a module cache that is
// only GOPATH's default is still named when GOPATH changes.
func TestPublicSurfaceAPIDiff_CallersModuleCache(t *testing.T) {
	caller := t.TempDir()
	t.Setenv("GOENV", "off")
	t.Setenv("GOPATH", caller)
	t.Setenv("GOMODCACHE", "")
	env, err := goEnv(t)
	if err != nil {
		t.Fatal(err)
	}
	if want := "GOMODCACHE=" + filepath.Join(caller, "pkg", "mod"); !slices.Contains(env, want) {
		t.Errorf("the environment does not hold %q", want)
	}
}

var buildgatesOtherLine = regexp.MustCompile(`(?m)^BUILDGATES_OTHER := (.+)$`)

// TestPublicSurfaceAPIDiff_MakeTarget holds the diff to its own target: the
// offline gates neither run it nor list the target.
func TestPublicSurfaceAPIDiff_MakeTarget(t *testing.T) {
	const target = "check-public-surface"
	mk := readFile(t, filepath.Join(repoRoot(t), "Makefile"))
	_, recipe, ok := makeRule(mk, target)
	if !ok {
		t.Fatalf("Makefile: no %s rule", target)
	}
	if want := "\t@$(call gates,-v -run '^TestPublicSurfaceAPIDiff$$')"; recipe != want {
		t.Errorf("%s runs %q, want %q", target, recipe, want)
	}
	for _, offline := range []string{"lint-gates", "ci-lint"} {
		prereqs, _, ok := makeRule(mk, offline)
		if !ok {
			t.Fatalf("Makefile: no %s rule", offline)
		}
		if slices.Contains(prereqs, target) {
			t.Errorf("%s lists %s, which needs a network", offline, target)
		}
	}
	m := buildgatesOtherLine.FindStringSubmatch(mk)
	if m == nil {
		t.Fatal("Makefile: no BUILDGATES_OTHER line")
	}
	other, err := regexp.Compile(strings.ReplaceAll(m[1], "$$", "$"))
	if err != nil {
		t.Fatalf("BUILDGATES_OTHER: %v", err)
	}
	for name, skipped := range map[string]bool{
		"TestPublicSurfaceAPIDiff":          true,
		"TestPublicSurfaceAPIDiff_Classify": false,
		"TestCIGateTiersMatchTheJobs":       false,
	} {
		if other.MatchString(name) != skipped {
			t.Errorf("check-buildgates skips %s: %v, want %v", name, !skipped, skipped)
		}
	}
}

// TestPublicSurfaceAPIDiff_ReleaseGateStep requires release.yml's gate job to
// run the diff once, with a network, against the release before the tag.
func TestPublicSurfaceAPIDiff_ReleaseGateStep(t *testing.T) {
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				Env             map[string]string `yaml:"env"`
				Run             string            `yaml:"run"`
				ContinueOnError any               `yaml:"continue-on-error"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	found := 0
	for _, st := range wf.Jobs["gate"].Steps {
		if !runsMakeTarget(st.Run, "check-public-surface") {
			continue
		}
		found++
		if got := st.Env["IN_IMAGE_NETWORK"]; got != "bridge" {
			t.Errorf("the step's network is %q, want bridge", got)
		}
		if !strings.Contains(st.Run, `SURFACE_RELEASE="$RELEASE_TAG"`) {
			t.Errorf("the step does not name the release: %q", st.Run)
		}
		if got := st.Env["RELEASE_TAG"]; got != "${{ needs.verify.outputs.tag }}" {
			t.Errorf("RELEASE_TAG is %q, want the tag Verify resolved", got)
		}
		if strings.Contains(st.Run, "|| true") || st.ContinueOnError != nil {
			t.Errorf("the step's failure is ignored: %q, continue-on-error %v", st.Run, st.ContinueOnError)
		}
	}
	if found != 1 {
		t.Errorf("job gate has %d steps that run check-public-surface, want 1", found)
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
