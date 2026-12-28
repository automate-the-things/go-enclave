package buildgates

import (
	"archive/zip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The backend modules release-bump-modules moves, named as the repository's
// own BACKEND_MODULES are, and the root release they require before the bump.
var bumpModulesModules = []string{"backends/amdsev", "backends/armtrustzone", "backends/inteltdx", "backends/tpm"}

const bumpModulesOld = "v1.3.0-alpha"

// writeRootModuleProxy lays out a GOPROXY=file:// directory serving
// tagModulesRoot at each version: one package, root, with a constant V.
func writeRootModuleProxy(t *testing.T, versions ...string) string {
	t.Helper()
	proxy := t.TempDir()
	vdir := filepath.Join(proxy, filepath.FromSlash(tagModulesRoot), "@v")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	gomod := "module " + tagModulesRoot + "\n\ngo 1.24\n"
	for _, v := range versions {
		zf, err := os.Create(filepath.Join(vdir, v+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(zf)
		for name, body := range map[string]string{"go.mod": gomod, "root.go": "package root\n\nconst V = 1\n"} {
			w, err := zw.Create(tagModulesRoot + "@" + v + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := zf.Close(); err != nil {
			t.Fatal(err)
		}
		for ext, body := range map[string]string{
			".mod":  gomod,
			".info": fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, v),
		} {
			if err := os.WriteFile(filepath.Join(vdir, v+ext), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(vdir, "list"), []byte(strings.Join(versions, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return proxy
}

// newBumpModulesRepo is a tagModulesRepo whose main also holds the four
// backend modules, each importing the root and requiring it at
// bumpModulesOld, and whose go command resolves modules only through a local
// proxy that serves the root at bumpModulesOld and tagModulesVersion.
func newBumpModulesRepo(t *testing.T) *releaseRepo {
	t.Helper()
	r := newTagModulesRepo(t)
	files := map[string]string{}
	for i, m := range bumpModulesModules {
		name := filepath.Base(m)
		gomod := "module " + tagModulesRoot + "/" + m + "\n\ngo 1.24\n\nrequire " + tagModulesRoot + " " + bumpModulesOld + "\n"
		if i%2 == 1 {
			gomod = "module " + tagModulesRoot + "/" + m + "\n\ngo 1.24\n\nrequire (\n\t" + tagModulesRoot + " " + bumpModulesOld + " // the root\n)\n"
		}
		files[m+"/go.mod"] = gomod
		files[m+"/"+name+".go"] = "package " + name + "\n\nimport \"" + tagModulesRoot + "\"\n\nconst V = root.V\n"
	}
	r.write(files)
	r.landOnMain("chore: the backend modules on the older root (#9)")

	modcache := t.TempDir()
	// The module cache is written read-only; remove it the supported way.
	t.Cleanup(func() {
		cmd := exec.Command("go", "clean", "-modcache")
		cmd.Env = layerEnv(os.Environ(), map[string]string{"GOMODCACHE": modcache, "GOENV": "off", "GOFLAGS": ""})
		_ = cmd.Run()
	})
	r.env = mergeEnv(r.env, map[string]string{
		"BACKEND_MODULES": strings.Join(bumpModulesModules, " "),
		"GOENV":           "off",
		"GOPROXY":         "file://" + writeRootModuleProxy(t, bumpModulesOld, tagModulesVersion),
		"GOSUMDB":         "off",
		"GOPRIVATE":       "",
		"GONOPROXY":       "",
		"GONOSUMDB":       "",
		"GOFLAGS":         "-mod=vendor",
		"GOWORK":          "/caller/go.work",
		"GOTOOLCHAIN":     "local",
		"GOMODCACHE":      modcache,
	})
	return r
}

func (r *releaseRepo) bumpModules(version string, args ...string) (string, bool) {
	r.t.Helper()
	return runScript(r.t, r.dir, mergeEnv(r.env, map[string]string{"VERSION": version}), "release-bump-modules.sh", args...)
}

func TestScriptsReleaseBumpModules_MovesEveryBackendModuleToTheRootRelease(t *testing.T) {
	r := newBumpModulesRepo(t)
	head := r.git(r.dir, "rev-parse", "HEAD")
	out, ok := r.bumpModules(tagModulesVersion)
	if !ok {
		t.Fatalf("release-bump-modules refused:\n%s", out)
	}
	if !strings.Contains(out, "make release-tag-modules VERSION="+tagModulesVersion) {
		t.Fatalf("the output does not name the next step:\n%s", out)
	}
	if got := r.git(r.dir, "rev-parse", "HEAD"); got != head {
		t.Fatalf("release-bump-modules committed: HEAD moved from %s to %s", head, got)
	}
	if got := r.git(r.dir, "tag", "-l"); got != "" {
		t.Fatalf("release-bump-modules tagged: %q", got)
	}
	var want []string
	for _, m := range bumpModulesModules {
		want = append(want, "M "+m+"/go.mod", "?? "+m+"/go.sum")
		gomod := readFile(t, filepath.Join(r.dir, m, "go.mod"))
		if strings.Contains(gomod, bumpModulesOld) || !strings.Contains(gomod, tagModulesRoot+" "+tagModulesVersion) {
			t.Fatalf("%s/go.mod does not require the root at %s:\n%s", m, tagModulesVersion, gomod)
		}
		if sum := readFile(t, filepath.Join(r.dir, m, "go.sum")); !strings.Contains(sum, tagModulesRoot+" "+tagModulesVersion+" h1:") {
			t.Fatalf("%s/go.sum holds no sum for the root at %s:\n%s", m, tagModulesVersion, sum)
		}
	}
	changed := strings.Split(r.git(r.dir, "status", "--porcelain", "--untracked-files=all"), "\n")
	for i := range changed {
		changed[i] = strings.TrimSpace(changed[i]) // r.git trims the first line's leading blank
	}
	slices.Sort(changed)
	slices.Sort(want)
	if got := strings.Join(changed, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("the working tree changed %q, want only each module's go.mod and go.sum %q", got, want)
	}

	// The pull request merges; release-tag-modules then accepts every go.mod.
	r.landOnMain("chore(deps): require the root at " + tagModulesVersion + " (#10)")
	if out, ok := r.tagModules(tagModulesVersion); !ok {
		t.Fatalf("release-tag-modules refused the bumped go.mod files:\n%s", out)
	}
	for _, m := range bumpModulesModules {
		if got := r.git(r.bare, "tag", "-l", m+"/"+tagModulesVersion); got != m+"/"+tagModulesVersion {
			t.Fatalf("dev has no tag %s/%s after the bump merged", m, tagModulesVersion)
		}
	}
}

func TestScriptsReleaseBumpModules_RefusesBeforeItEdits(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		setup         func(r *releaseRepo)
		wantMsg       string
	}{
		{"no version", "", nil, "state the version explicitly"},
		{"not a release version", "v1.4.0-beta", nil, "'v1.4.0-beta' is not vX.Y.Z"},
		{"characters no version holds", "v1.4.0;id", nil, "VERSION holds characters no release version does"},
		{"no backend modules", tagModulesVersion, func(r *releaseRepo) {
			r.env["BACKEND_MODULES"] = ""
		}, "BACKEND_MODULES is empty"},
		{"a backend module without a go.mod", tagModulesVersion, func(r *releaseRepo) {
			r.env["BACKEND_MODULES"] = "backends/amdsev backends/absent"
		}, "backends/absent/go.mod does not exist"},
		{"the root among the backend modules", tagModulesVersion, func(r *releaseRepo) {
			r.env["BACKEND_MODULES"] = "backends/amdsev ."
		}, "'.' in BACKEND_MODULES is not backends/<m>"},
		{"no repository name", tagModulesVersion, func(r *releaseRepo) {
			r.env["REPO_NAME"] = ""
		}, "REPO_NAME is empty"},
		{"a dirty tree", tagModulesVersion, func(r *releaseRepo) {
			r.write(map[string]string{"stray": "x\n"})
		}, "working tree not clean"},
		{"no root tag on dev", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "-d", tagModulesVersion)
		}, "the root tag " + tagModulesVersion + " is not on dev"},
		{"dev does not answer", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.dir, "remote", "set-url", "dev", "ssh://git@unrouted.invalid/dev.git")
		}, "could not query dev for tag " + tagModulesVersion},
		{"the proxy does not serve the version", "v1.5.0-alpha", func(r *releaseRepo) {
			r.git(r.bare, "tag", "v1.5.0-alpha", "main")
		}, "the module proxy does not resolve " + tagModulesRoot + "@v1.5.0-alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBumpModulesRepo(t)
			if tc.setup != nil {
				tc.setup(r)
			}
			before := r.state()
			status := r.git(r.dir, "status", "--porcelain", "--untracked-files=all")
			out, ok := r.bumpModules(tc.version)
			if ok {
				t.Fatalf("release-bump-modules passed, want a refusal naming %q:\n%s", tc.wantMsg, out)
			}
			if !strings.Contains(out, "release-bump-modules: "+tc.wantMsg) {
				t.Fatalf("refusal does not name %q:\n%s", tc.wantMsg, out)
			}
			if after := r.state(); after != before {
				t.Fatalf("a refused run changed the repository or dev:\n%s", out)
			}
			if got := r.git(r.dir, "status", "--porcelain", "--untracked-files=all"); got != status {
				t.Fatalf("a refused run edited the working tree: %q, was %q", got, status)
			}
		})
	}
	t.Run("an argument", func(t *testing.T) {
		r := newBumpModulesRepo(t)
		out, ok := r.bumpModules(tagModulesVersion, bumpModulesModules[0])
		if ok || !strings.Contains(out, "release-bump-modules: usage: ") {
			t.Fatalf("ok=%v, want the usage refusal:\n%s", ok, out)
		}
		if got := r.git(r.dir, "status", "--porcelain", "--untracked-files=all"); got != "" {
			t.Fatalf("a refused run edited the working tree: %q", got)
		}
	})
}
