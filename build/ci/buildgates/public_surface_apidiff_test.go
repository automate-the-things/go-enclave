package buildgates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"golang.org/x/exp/apidiff"
	"golang.org/x/mod/semver"
	"golang.org/x/tools/go/packages"
)

// The exported-API diff gate: for the root module and every backend module,
// the exported API of the working tree is compared with the module's previous
// release and each change is classified compatible or incompatible. An
// incompatible change is reported while SURFACE_FREEZE is unset or 0, as in
// every release candidate; it fails once SURFACE_FREEZE is 1, from the release
// that the platform's production release of version 1 ships. A
// release that cannot be listed, fetched or loaded fails in both states, so
// the gate never passes without a comparison. Once frozen, it accepts exactly
// the changes that the list of approved breaks names. It needs the module proxy:
// `make check-public-surface` runs it, and `make lint-gates` does not.
// See docs/public-surface-stability/engineering.md.

const surfaceFreezeEnv = "SURFACE_FREEZE"

// surfaceReleaseEnv names the root release being cut, on a release tag's run.
const surfaceReleaseEnv = "SURFACE_RELEASE"

// surfaceListProxy answers the version list. A module cache served as a proxy
// lists only the versions it holds, so the list never comes from one;
// downloads keep the environment's GOPROXY.
const surfaceListProxy = "https://proxy.golang.org"

const (
	// surfaceAttempts and surfaceRetryWait bound the retries of a list,
	// a download or a load: the wait grows by surfaceRetryWait after each failure.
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

// surfaceRelease parses the release being cut: empty, or a full semantic
// version. semver sorts any other text below every version, which would read
// as "no earlier release".
func surfaceRelease(v string) (string, error) {
	if v != "" && semver.Canonical(v) != v {
		return "", fmt.Errorf("%s=%q: want empty or a version vX.Y.Z[-pre]", surfaceReleaseEnv, v)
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
	// sleep waits between two attempts to load a tree.
	sleep func(time.Duration)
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

// previousRelease returns the version to compare with: the greatest one in
// semver order, and below release when one is being cut, whether or not the
// proxy lists that release yet. Frozen, it is the last production release, the
// greatest version from v1.0.0 on with no pre-release part, when there is one:
// an alpha follows each push, and against it an approved break would be gone
// as soon as it is merged. "" means there is no earlier release.
func previousRelease(versions []string, release string, frozen bool) string {
	prev, production := "", ""
	for _, v := range versions {
		if release != "" && semver.Compare(v, release) >= 0 {
			continue
		}
		if prev == "" || semver.Compare(v, prev) > 0 {
			prev = v
		}
		if semver.Prerelease(v) == "" && semver.Compare(v, "v1.0.0") >= 0 && semver.Compare(v, production) > 0 {
			production = v
		}
	}
	if frozen && production != "" {
		return production
	}
	return prev
}

// surfaceNotFound matches the go command's report that the proxy answered the
// module's version list with 404 or 410. The proxy's own text follows on the
// next line.
var surfaceNotFound = regexp.MustCompile(`(?m)^go: module (\S+): reading \S+/@v/list: (?:404|410) .*$`)

// surfaceNoVersion reports whether err is the proxy's answer that modPath has
// no version. The public proxy also answers 404 when its own lookup timed out
// ("not found: list timed out"), which says nothing about the module.
func surfaceNoVersion(modPath string, err error) bool {
	m := surfaceNotFound.FindStringSubmatch(err.Error())
	return m != nil && m[1] == modPath && !strings.Contains(err.Error(), "timed out")
}

// surfaceVersions judges the proxy's answer for modPath. A module in
// unpublished may have no version, when the answer says so; for any other, an
// empty list is a failure. Every other error is a failure for both.
func surfaceVersions(unpublished []string, modPath string, versions []string, err error) ([]string, error) {
	listed := slices.Contains(unpublished, modPath)
	if err != nil {
		if listed && surfaceNoVersion(modPath, err) {
			return nil, nil
		}
		return nil, err
	}
	if len(versions) == 0 && !listed {
		return nil, fmt.Errorf("the module proxy lists no version of %s; add a module with no tag yet to surfaceUnpublished", modPath)
	}
	return versions, nil
}

// listReleases asks list for modPath's versions until surfaceVersions accepts
// the answer. list returns the go command's output, "path v1 v2 ...".
func listReleases(unpublished []string, modPath string, sleep func(time.Duration), list func() ([]byte, error)) ([]string, error) {
	return retry(surfaceAttempts, sleep, func() ([]string, error) {
		out, err := list()
		var versions []string
		if fields := strings.Fields(string(out)); len(fields) > 1 {
			versions = fields[1:]
		}
		return surfaceVersions(unpublished, modPath, versions, err)
	})
}

// retry runs f until it succeeds, at most attempts times, and returns its
// last error. It sleeps between attempts, longer each time.
func retry[T any](attempts int, sleep func(time.Duration), f func() (T, error)) (T, error) {
	for i := 1; ; i++ {
		out, err := f()
		if err == nil || i >= attempts {
			return out, err
		}
		sleep(time.Duration(i) * surfaceRetryWait)
	}
}

// runGo runs one go command in dir with env, for at most
// surfaceAttemptTimeout.
func runGo(dir string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), surfaceAttemptTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = 5 * time.Second // a child may still hold the pipes
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = fmt.Errorf("no answer in %s: %w", surfaceAttemptTimeout, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// proxySource asks the go command, run outside any module, as a consumer
// would. release is the root version being released, or "". frozen selects the
// release to compare with, as in previousRelease. sleep waits between two
// attempts.
func proxySource(t *testing.T, release string, frozen bool, sleep func(time.Duration)) surfaceSource {
	t.Helper()
	work := t.TempDir()
	env, err := goEnv(t)
	if err != nil {
		t.Fatal(err)
	}
	listEnv := append(slices.Clone(env), "GOPROXY="+surfaceListProxy)
	return surfaceSource{
		sleep: sleep,
		previous: func(modPath string) (string, error) {
			versions, err := listReleases(surfaceUnpublished, modPath, sleep, func() ([]byte, error) {
				return runGo(work, listEnv, "list", "-m", "-versions", modPath)
			})
			if err != nil {
				return "", err
			}
			if modPath != modulePath {
				return previousRelease(versions, "", frozen), nil // the release is a root tag
			}
			return previousRelease(versions, release, frozen), nil
		},
		fetch: func(modPath, version string) (string, error) {
			out, err := retry(surfaceAttempts, sleep, func() ([]byte, error) {
				return runGo(work, env, "mod", "download", "-json", modPath+"@"+version)
			})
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
// every package but internal and main ones, and those with no non-test file
// that builds for this platform without build tags. env is goEnv's. Loading may
// fetch the module's dependencies, so it gets the attempts of a download.
func loadSurface(dir string, env []string, sleep func(time.Duration)) ([]*types.Package, error) {
	return retry(surfaceAttempts, sleep, func() ([]*types.Package, error) {
		return loadSurfaceOnce(dir, env)
	})
}

func loadSurfaceOnce(dir string, env []string) ([]*types.Package, error) {
	ctx, cancel := context.WithTimeout(context.Background(), surfaceAttemptTimeout)
	defer cancel()
	cfg := &packages.Config{
		Context: ctx,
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
// previous release and reports what changed. A comparison it cannot make is an
// error whatever frozen is. Frozen, an incompatible change that an entry of
// approved names is accepted, and an entry read for this comparison that
// matches no incompatible change is an error. It returns the number of
// incompatible changes found, accepted or not.
func checkSurfaceModule(tb testing.TB, frozen bool, src surfaceSource, dir string, approved approvedBreaks) int {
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
	oldPkgs, err := loadSurface(oldDir, env, src.sleep)
	if err != nil {
		tb.Errorf("public surface: %s@%s: cannot load: %v", modPath, prev, err)
		return 0
	}
	newPkgs, err := loadSurface(dir, env, src.sleep)
	if err != nil {
		tb.Errorf("public surface: %s working tree: cannot load: %v", modPath, err)
		return 0
	}
	report := apidiff.ModuleChanges(
		&apidiff.Module{Path: modPath, Packages: oldPkgs},
		&apidiff.Module{Path: modPath, Packages: newPkgs},
	)
	var entries []approvedBreak
	if frozen {
		entries = approved.readBy(modPath, prev)
	}
	incompatible := 0
	for _, c := range report.Changes {
		if c.Compatible {
			tb.Logf("public surface: %s since %s, compatible: %s", modPath, prev, c.Message)
			continue
		}
		incompatible++
		if i := slices.IndexFunc(entries, func(e approvedBreak) bool { return e.change == c.Message }); i >= 0 {
			tb.Logf("public surface: %s since %s, approved break: %s (%s)", modPath, prev, c.Message, entries[i].approval)
			continue
		}
		surfaceReport(tb, frozen, "%s since %s, incompatible: %s", modPath, prev, c.Message)
	}
	for _, e := range entries {
		if !slices.ContainsFunc(report.Changes, func(c apidiff.Change) bool { return !c.Compatible && c.Message == e.change }) {
			tb.Errorf("public surface: %s since %s: the approved break %q matches no incompatible change; correct or remove its entry in %s",
				modPath, prev, e.change, approvedBreaksFile)
		}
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
	var approved approvedBreaks
	if frozen {
		approved = treeApprovedBreaks(t, root)
	}
	src := proxySource(t, release, frozen, time.Sleep)
	for _, dir := range surfaceModuleDirs(t, root) {
		rel, _ := filepath.Rel(root, dir)
		t.Run(rel, func(t *testing.T) {
			checkSurfaceModule(t, frozen, src, dir, approved)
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
		sleep:    func(time.Duration) {},
	}
}

func TestPublicSurfaceAPIDiff_Classify(t *testing.T) {
	old := writeSurfaceModule(t, "func A() {}\n\ntype T struct{ X int }\n")
	compatible := writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n\ntype T struct{ X, Y int }\n")
	incompatible := writeSurfaceModule(t, "func A(int) {}\n\ntype T struct{ X int }\n")

	for _, frozen := range []bool{false, true} {
		t.Run(fmt.Sprintf("compatible/frozen=%v", frozen), func(t *testing.T) {
			r := &surfaceRecorder{TB: t}
			if n := checkSurfaceModule(r, frozen, fixedRelease(old), compatible, approvedBreaks{}); n != 0 {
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
		if n := checkSurfaceModule(r, false, fixedRelease(old), incompatible, approvedBreaks{}); n != 1 {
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
		checkSurfaceModule(r, true, fixedRelease(old), incompatible, approvedBreaks{})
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
		if n := checkSurfaceModule(r, true, fixedRelease(withSub), old, approvedBreaks{}); n == 0 || r.errors == 0 {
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
			checkSurfaceModule(r, frozen, src, compatible, approvedBreaks{})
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
				checkSurfaceModule(r, frozen, src, mod, approvedBreaks{})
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
	production := []string{"v0.9.0", "v1.0.0-rc.1", "v1.0.0", "v1.1.0", "v1.2.0-alpha"}
	for _, tc := range []struct {
		name     string
		versions []string
		release  string
		frozen   bool
		want     string
	}{
		{"no versions", nil, "", false, ""},
		{"no versions, a release", nil, "v0.1.0", false, ""},
		{"no release", two, "", false, "v0.2.0"},
		{"the last listed", two, "v0.2.0", false, "v0.1.0"},
		{"the first", two, "v0.1.0", false, ""},
		{"the only one", two[:1], "v0.1.0", false, ""},
		{"not listed and newest", two, "v0.3.0", false, "v0.2.0"},
		{"not listed, a higher one present", []string{"v0.1.0", "v0.2.0", "v0.3.0"}, "v0.2.1", false, "v0.2.0"},
		{"not listed, below every version", two, "v0.0.1", false, ""},
		{"semver order, not text order", []string{"v0.9.0", "v0.10.0"}, "v0.11.0", false, "v0.10.0"},
		{"a pre-release is below its release", []string{"v0.2.0-rc.1", "v0.2.0"}, "v0.2.0", false, "v0.2.0-rc.1"},
		{"pre-releases", []string{"v0.2.0-alpha", "v0.2.1-alpha"}, "v0.2.1-alpha", false, "v0.2.0-alpha"},
		{"unfrozen, an alpha above the last production release", production, "", false, "v1.2.0-alpha"},
		{"frozen, an alpha above the last production release is passed over", production, "", true, "v1.1.0"},
		{"frozen, a production release being cut", production, "v1.1.0", true, "v1.0.0"},
		{"frozen, the first production release being cut", production, "v1.0.0", true, "v1.0.0-rc.1"},
		{"a module with no production release takes the highest version", []string{"v0.9.0", "v0.10.0-alpha", "v1.0.0-rc.1"}, "", true, "v1.0.0-rc.1"},
		{"frozen, a plain version below v1.0.0 is no production release", []string{"v0.9.0", "v0.10.0-alpha"}, "", true, "v0.10.0-alpha"},
	} {
		if got := previousRelease(tc.versions, tc.release, tc.frozen); got != tc.want {
			t.Errorf("%s: previousRelease(%q, %q, %v) = %q, want %q", tc.name, tc.versions, tc.release, tc.frozen, got, tc.want)
		}
	}
}

func TestPublicSurfaceAPIDiff_ReleaseSetting(t *testing.T) {
	for v, refused := range map[string]bool{"": false, "v0.1.0-alpha": false, "0.1.0": true, " v0.1.0": true, "backends/tpm/v0.1.0": true, "vnext": true, "v1": true} {
		got, err := surfaceRelease(v)
		if (err != nil) != refused || (!refused && got != v) {
			t.Errorf("surfaceRelease(%q) = %q, %v", v, got, err)
		}
	}
}

func TestPublicSurfaceAPIDiff_Unpublished(t *testing.T) {
	const mod = "example.com/surface"
	broken := errors.New("proxy unreachable")
	notFound := func(path, status, answer string) error {
		return fmt.Errorf("go list -m -versions %s: exit status 1\ngo: module %s: reading https://proxy.golang.org/%s/@v/list: %s\n\tserver response: %s", mod, path, path, status, answer)
	}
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
		{"published, 404", false, nil, notFound(mod, "404 Not Found", "not found"), nil, "404"},
		{"unpublished, error", true, nil, broken, nil, broken.Error()},
		{"unpublished, 404", true, nil, notFound(mod, "404 Not Found", "not found"), nil, ""},
		{"unpublished, 410", true, nil, notFound(mod, "410 Gone", "gone"), nil, ""},
		{"unpublished, 404 for a lookup that timed out", true, nil, notFound(mod, "404 Not Found", "not found: list timed out"), nil, "timed out"},
		{"unpublished, 500 that quotes a 404", true, nil, notFound(mod, "500 Internal Server Error", "upstream: 404 Not Found"), nil, "500"},
		{"unpublished, 404 for another module", true, nil, notFound("example.com/other", "404 Not Found", "not found"), nil, "404"},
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

// TestPublicSurfaceAPIDiff_ListAnswers holds the answers of listReleases to
// the real go command's text: a local proxy gives each status, and the go
// command reports it.
func TestPublicSurfaceAPIDiff_ListAnswers(t *testing.T) {
	const mod = "example.com/surface"
	const ok = http.StatusOK
	ten := []time.Duration{surfaceRetryWait}
	all := []time.Duration{surfaceRetryWait, 2 * surfaceRetryWait}
	type answer struct {
		status int
		body   string
	}
	one := answer{ok, "v0.1.0\n"}
	for _, tc := range []struct {
		name        string
		unpublished bool
		answers     []answer // the last one repeats
		want        []string
		slept       []time.Duration
		wantErr     string
	}{
		{"empty, then a version", false, []answer{{ok, ""}, one}, []string{"v0.1.0"}, ten, ""},
		{"empty each time", false, []answer{{ok, ""}}, nil, all, "surfaceUnpublished"},
		{"an error, then a version", false, []answer{{500, "x"}, one}, []string{"v0.1.0"}, ten, ""},
		{"published, 404", false, []answer{{404, "not found"}}, nil, all, "404 Not Found"},
		{"unpublished, empty", true, []answer{{ok, ""}}, nil, nil, ""},
		{"unpublished, 404", true, []answer{{404, "not found"}}, nil, nil, ""},
		{"unpublished, 410", true, []answer{{410, "gone"}}, nil, nil, ""},
		{"unpublished, 500 each time", true, []answer{{500, "404 Not Found"}}, nil, all, "500 Internal Server Error"},
		{"unpublished, an error, then 404", true, []answer{{503, "x"}, {404, "not found"}}, nil, ten, ""},
		{"unpublished, a lookup that timed out", true, []answer{{404, "not found: list timed out"}}, nil, all, "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempt atomic.Int32 // the handler reads it on another goroutine
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/" + mod + "/@v/list":
					a := tc.answers[min(int(attempt.Load()), len(tc.answers))-1]
					w.WriteHeader(a.status)
					fmt.Fprint(w, a.body)
				case "/" + mod + "/@v/v0.1.0.info":
					fmt.Fprint(w, `{"Version":"v0.1.0","Time":"2026-01-01T00:00:00Z"}`)
				case "/" + mod + "/@v/v0.1.0.mod":
					fmt.Fprintf(w, "module %s\n", mod)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			t.Setenv("GOENV", "off")
			env, err := goEnv(t)
			if err != nil {
				t.Fatal(err)
			}
			modcache := tempModCache(t)
			env = append(env, "GOPROXY="+srv.URL, "GOMODCACHE="+modcache,
				"GOSUMDB=off", "GOPRIVATE=", "GONOPROXY=", "GOTOOLCHAIN=local", "NO_PROXY=127.0.0.1")
			var unpublished []string
			if tc.unpublished {
				unpublished = []string{mod}
			}
			work := t.TempDir()
			var slept []time.Duration
			got, err := listReleases(unpublished, mod, func(d time.Duration) { slept = append(slept, d) }, func() ([]byte, error) {
				attempt.Add(1)
				return runGo(work, env, "list", "-m", "-versions", mod)
			})
			if !slices.Equal(got, tc.want) || !slices.Equal(slept, tc.slept) {
				t.Errorf("versions %q after waits %v, want %q after %v (error %v)", got, slept, tc.want, tc.slept, err)
			}
			if (err != nil) != (tc.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error %v, want one that says %q", err, tc.wantErr)
			}
		})
	}
}

// tempModCache returns an empty module cache and removes it after the test:
// its files are read-only, which t.TempDir cannot remove.
func tempModCache(t *testing.T) string {
	t.Helper()
	modcache := t.TempDir()
	t.Cleanup(func() {
		cmd := exec.Command("go", "clean", "-modcache")
		cmd.Env = append(os.Environ(), "GOMODCACHE="+modcache)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go clean -modcache: %v\n%s", err, out)
		}
	})
	return modcache
}

// surfaceShim is a go command that records its environment and arguments. It
// sends a version list to the test's own proxy, whatever proxy it was given.
// With SURFACE_TEST_FAIL set to a directory, the first list, the first
// download and the first load of each tree fail.
const surfaceShim = `#!/bin/sh
printf '%s\t%s\t%s\t%s\n' "$GOPATH" "$GOMODCACHE" "$GOPROXY" "$*" >>"$SURFACE_TEST_RECORD"
kind=
case "$*" in
"list -m "*) kind=list GOPROXY=$SURFACE_TEST_LIST_PROXY ;;
"mod download "*) kind=download ;;
"list "*" ./...") kind=load$(pwd | tr / _) ;;
esac
export GOPROXY
if [ -n "$kind" ] && [ -n "$SURFACE_TEST_FAIL" ] && mkdir "$SURFACE_TEST_FAIL/$kind" 2>/dev/null; then
	echo "refused once: $kind" >&2
	exit 1
fi
exec "$SURFACE_TEST_GO" "$@"
`

// surfaceCall is one go command surfaceShim recorded.
type surfaceCall struct {
	gopath, modcache, goproxy, args string
}

// kind names what the diff runs the command for, or "".
func (c surfaceCall) kind() string {
	switch {
	case strings.HasPrefix(c.args, "list -m "):
		return "list"
	case strings.HasPrefix(c.args, "mod download "):
		return "download"
	case strings.HasPrefix(c.args, "list ") && strings.HasSuffix(c.args, " ./..."):
		return "load"
	}
	return ""
}

// servePublishedTree serves the tree at root as a release from a local module
// proxy, points the environment at it with an empty module cache, and puts
// surfaceShim first in PATH. It returns the module cache and a function that
// reads the commands recorded so far.
func servePublishedTree(t *testing.T, root string) (modcache string, calls func() []surfaceCall) {
	t.Helper()
	// consumerEnv reads the real module cache, so GOMODCACHE changes after it.
	env := consumerEnv(t, writeModuleProxy(t, root, fakeModuleVer))
	for k, v := range env {
		t.Setenv(k, v)
	}
	modcache = tempModCache(t)
	t.Setenv("GOMODCACHE", modcache)

	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	record := filepath.Join(bin, "record")
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(surfaceShim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SURFACE_TEST_RECORD", record)
	t.Setenv("SURFACE_TEST_GO", realGo)
	t.Setenv("SURFACE_TEST_LIST_PROXY", env["GOPROXY"])
	t.Setenv("SURFACE_TEST_FAIL", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return modcache, func() []surfaceCall {
		var out []surfaceCall
		for _, line := range strings.Split(strings.TrimSpace(readFile(t, record)), "\n") {
			// Fewer fields: the rest of an argument that holds a newline.
			if f := strings.SplitN(line, "\t", 4); len(f) == 4 {
				out = append(out, surfaceCall{f[0], f[1], f[2], f[3]})
			}
		}
		return out
	}
}

// noSleep fails the test when the diff waits: nothing may need a second
// attempt.
func noSleep(t *testing.T) func(time.Duration) {
	return func(d time.Duration) { t.Errorf("waited %s for a second attempt", d) }
}

// TestPublicSurfaceAPIDiff_AgainstAPublishedTree runs the whole path offline:
// this tree, served as a release by a local module proxy, is listed, fetched,
// loaded and compared with itself. Every go command is recorded: none may use
// the caller's GOPATH, all use the caller's module cache, and only the list
// leaves the caller's GOPROXY, for the public proxy. It sets the environment,
// so it is not parallel.
func TestPublicSurfaceAPIDiff_AgainstAPublishedTree(t *testing.T) {
	root := repoRoot(t)
	modcache, calls := servePublishedTree(t, root)
	goproxy := os.Getenv("GOPROXY")
	caller := t.TempDir()
	t.Setenv("GOPATH", caller)
	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, true, proxySource(t, "", true, noSleep(t)), root, approvedBreaks{})
	if r.errors != 0 || !containsLog(r.logs, "against "+fakeModuleVer+": 0 change(s), 0 incompatible") {
		t.Errorf("this tree against itself: %d error(s): %q", r.errors, r.logs)
	}

	kinds := map[string]int{}
	for _, c := range calls() {
		if c.args == "env GOMODCACHE" {
			continue // asks for the caller's own setting
		}
		kind := c.kind()
		kinds[kind]++
		if c.gopath == "" || c.gopath == caller {
			t.Errorf("go %s: runs with the caller's GOPATH %q", c.args, c.gopath)
		}
		if c.modcache != modcache {
			t.Errorf("go %s: GOMODCACHE is %q, want the caller's %q", c.args, c.modcache, modcache)
		}
		want := goproxy
		if kind == "list" {
			want = "https://proxy.golang.org"
		}
		if c.goproxy != want {
			t.Errorf("go %s: GOPROXY is %q, want %q", c.args, c.goproxy, want)
		}
	}
	if kinds["list"] != 1 || kinds["download"] != 1 || kinds["load"] != 2 {
		t.Errorf("recorded %v, want 1 list, 1 download and 2 loads", kinds)
	}
}

// TestPublicSurfaceAPIDiff_SurvivesOneFailureEach runs the same comparison
// while the first list, the first download and the first load of each tree
// fail.
func TestPublicSurfaceAPIDiff_SurvivesOneFailureEach(t *testing.T) {
	root := repoRoot(t)
	_, calls := servePublishedTree(t, root)
	t.Setenv("SURFACE_TEST_FAIL", t.TempDir())
	var slept []time.Duration
	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, true, proxySource(t, "", true, func(d time.Duration) { slept = append(slept, d) }), root, approvedBreaks{})
	if r.errors != 0 || !containsLog(r.logs, "against "+fakeModuleVer+": 0 change(s), 0 incompatible") {
		t.Errorf("one failure of each fetch: %d error(s): %q", r.errors, r.logs)
	}
	if want := slices.Repeat([]time.Duration{surfaceRetryWait}, 4); !slices.Equal(slept, want) {
		t.Errorf("waits %v, want %v", slept, want)
	}
	kinds := map[string]int{}
	for _, c := range calls() {
		kinds[c.kind()]++
	}
	if kinds["list"] != 2 || kinds["download"] != 2 || kinds["load"] != 4 {
		t.Errorf("recorded %v, want 2 lists, 2 downloads and 4 loads", kinds)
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

// surfaceForgeSettings are the runner's forge settings. The comparison reads
// public modules, so the step passes no forge settings: it sets each to the
// empty string, which scripts/in-toolchain-image.sh does not forward.
var surfaceForgeSettings = []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GOPRIVATE"}

// surfaceForgeViolations returns the forge settings a step's env does not set
// to the empty string.
func surfaceForgeViolations(env map[string]string) []string {
	var bad []string
	for _, k := range surfaceForgeSettings {
		if v, ok := env[k]; !ok || v != "" {
			bad = append(bad, fmt.Sprintf("the step does not set %s to the empty string", k))
		}
	}
	return bad
}

// surfaceReleaseStepIf is the release step's condition: it runs whenever the
// job reached the toolchain image.
const surfaceReleaseStepIf = "${{ !" + cancelFunc + " && env.TOOLCHAIN_IMAGE != '' }}"

// surfaceReleaseViolations returns how release.yml's gate job departs from
// running the diff once, with a network, against the release before the tag.
func surfaceReleaseViolations(src []byte) ([]string, error) {
	var wf struct {
		Jobs map[string]struct {
			Steps []struct {
				If              any               `yaml:"if"`
				Env             map[string]string `yaml:"env"`
				Run             string            `yaml:"run"`
				ContinueOnError any               `yaml:"continue-on-error"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	var bad []string
	found := 0
	for _, st := range wf.Jobs["gate"].Steps {
		if !runsMakeTarget(st.Run, publicSurfaceTarget) {
			continue
		}
		found++
		if got := fmt.Sprint(st.If); got != surfaceReleaseStepIf {
			bad = append(bad, fmt.Sprintf("the step's if is %q, want %q", got, surfaceReleaseStepIf))
		}
		if got := st.Env["IN_IMAGE_NETWORK"]; got != "bridge" {
			bad = append(bad, fmt.Sprintf("the step's network is %q, want bridge", got))
		}
		bad = append(bad, surfaceForgeViolations(st.Env)...)
		if !strings.Contains(st.Run, `SURFACE_RELEASE="$RELEASE_TAG"`) {
			bad = append(bad, fmt.Sprintf("the step does not name the release: %q", st.Run))
		}
		if got := st.Env["RELEASE_TAG"]; got != "${{ needs.verify.outputs.tag }}" {
			bad = append(bad, fmt.Sprintf("RELEASE_TAG is %q, want the tag Verify resolved", got))
		}
		if strings.Contains(st.Run, "|| true") || st.ContinueOnError != nil {
			bad = append(bad, fmt.Sprintf("the step's failure is ignored: %q, continue-on-error %v", st.Run, st.ContinueOnError))
		}
	}
	if found != 1 {
		bad = append(bad, fmt.Sprintf("job gate has %d steps that run %s, want 1", found, publicSurfaceTarget))
	}
	return bad, nil
}

// TestPublicSurfaceAPIDiff_ReleaseGateStep holds release.yml's step to
// surfaceReleaseViolations, and shows what that refuses.
func TestPublicSurfaceAPIDiff_ReleaseGateStep(t *testing.T) {
	src := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	bad, err := surfaceReleaseViolations([]byte(src))
	if err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	for _, b := range bad {
		t.Error(b)
	}

	const head = "      - name: make check-public-surface\n"
	const stepIf = head + "        if: " + surfaceReleaseStepIf + "\n"
	at := strings.Index(src, head)
	if at < 0 || !strings.HasPrefix(src[at:], stepIf) {
		t.Fatal("release.yml: the step does not open with its name and its if")
	}
	before, step := src[:at], src[at:]
	type edit struct{ name, old, new string }
	edits := []edit{
		{"if: false", stepIf, head + "        if: false\n"},
		{"no if", stepIf, head},
		{"a narrower if", stepIf, head + "        if: ${{ success() && env.TOOLCHAIN_IMAGE != '' }}\n"},
		{"no network", "IN_IMAGE_NETWORK: bridge", "IN_IMAGE_NETWORK: none"},
	}
	for _, k := range surfaceForgeSettings {
		line := "          " + k + ": ''\n"
		edits = append(edits, edit{k + " left to the runner", line, ""},
			edit{k + " set", line, "          " + k + ": x\n"})
	}
	for _, tc := range edits {
		if !strings.Contains(step, tc.old) {
			t.Errorf("%s: the step has no %q", tc.name, tc.old)
			continue
		}
		bad, err := surfaceReleaseViolations([]byte(before + strings.Replace(step, tc.old, tc.new, 1)))
		if err != nil || len(bad) != 1 {
			t.Errorf("%s: violations %q, error %v, want one violation", tc.name, bad, err)
		}
	}
}

// TestPublicSurfaceAPIDiff_GitTakesEmptySettings shows git reads the empty
// GIT_CONFIG_COUNT the steps set as no setting, not as an error.
func TestPublicSurfaceAPIDiff_GitTakesEmptySettings(t *testing.T) {
	cmd := exec.Command("git", "config", "--list")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=", "GIT_CONFIG_KEY_0=", "GIT_CONFIG_VALUE_0=")
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Errorf("git config --list: %v: %q, want no setting", err, out)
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
	checkSurfaceModule(r, false, fixedRelease(dir), dir, approvedBreaks{})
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
