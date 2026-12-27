package buildgates

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// consumer-check.sh against a fake go driven by FAKE_GO_* and FAKE_CONSUMER_* variables.
const consumerFakeGo = `#!/bin/sh
[ -z "${FAKE_GO_LOG-}" ] || echo "$* GOFLAGS=[${GOFLAGS-unset}] GOWORK=${GOWORK-unset}" >> "$FAKE_GO_LOG"
fail() { echo "fake go: $1 failed" >&2; exit 1; }
case "$1 ${2-}" in
"clean -modcache") exit 0 ;;
"mod init")
  [ "${FAKE_GO_FAIL-}" != "mod init" ] || fail "mod init"
  echo "module $3" > go.mod ;;
"get "*)
  [ "${FAKE_GO_FAIL-}" != get ] || fail get
  echo "$2" > .fake-get ;;
"list -m")
  if [ -n "${FAKE_GO_ROOT-}" ]; then
    case "$4 $5" in
    "{{.GoMod}} "*) echo "$FAKE_GO_MOD"; exit 0 ;;
    *" $FAKE_GO_ROOT") echo "$FAKE_GO_ROOT_VERSION|"; exit 0 ;;
    esac
  fi
  asked=$(cat .fake-get); asked=${asked#*@}
  printf '%s|%s|%s\n' "${FAKE_GO_VERSION-$asked}" "${FAKE_GO_REPLACE-}" "${FAKE_GO_DIR-$GOMODCACHE/$4@$asked}" ;;
"mod verify")
  [ "${FAKE_GO_FAIL-}" != "mod verify" ] || fail "mod verify"
  echo "all modules verified" ;;
"build -o")
  [ "${FAKE_GO_FAIL-}" != build ] || fail build
  [ -f main.go ] || fail "build (no main.go)"
  printf '#!/bin/sh\nprintf "%%s\\n" "${FAKE_CONSUMER_OUT-consumer-check: ok}"\nexit "${FAKE_CONSUMER_RC-0}"\n' > "$3"
  chmod +x "$3" ;;
"build "*/...)
  [ "${FAKE_GO_FAIL-}" != build ] || fail build ;;
*) fail "unexpected go $*" ;;
esac
`

const (
	fakeConsumerModule  = "example.com/fake/consumed"
	fakeConsumerVersion = "v1.2.3"
)

// consumerFakeEnv returns an environment with only the fake go and shell utilities on PATH.
func consumerFakeEnv(t *testing.T, over map[string]string) (env map[string]string, tmp, log string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "bin")
	writeExecutableDir(t, bin)
	writeExecutable(t, filepath.Join(bin, "go"), []byte(consumerFakeGo))
	iso := isolatedPath(t)
	for _, name := range []string{"awk", "cp"} {
		p, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("%s is required: %v", name, err)
		}
		if err := os.Symlink(p, filepath.Join(iso, name)); err != nil {
			t.Fatalf("symlink %s: %v", name, err)
		}
	}
	tmp = t.TempDir()
	log = filepath.Join(t.TempDir(), "go.log")
	env = map[string]string{
		"PATH":        bin + string(os.PathListSeparator) + iso,
		"TMPDIR":      tmp,
		"GOFLAGS":     "-mod=vendor -tags=caller",
		"GOWORK":      "/caller/go.work",
		"FAKE_GO_LOG": log,
	}
	for k, v := range over {
		env[k] = v
	}
	return env, tmp, log
}

func writeExecutableDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
}

// requireWorkRemoved fails unless the scratch work directory under TMPDIR is gone.
func requireWorkRemoved(t *testing.T, tmp string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(tmp, "consumer-check.*"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("the scratch work directory was not removed: %v", left)
	}
}

func TestScriptsConsumerCheck_FakeGoRefusals(t *testing.T) {
	mv := fakeConsumerModule + "@" + fakeConsumerVersion
	for _, tc := range []struct {
		name    string
		over    map[string]string
		wantMsg string
	}{
		{"go mod init fails", map[string]string{"FAKE_GO_FAIL": "mod init"}, "go mod init failed"},
		{"go get fails", map[string]string{"FAKE_GO_FAIL": "get"}, "go get " + mv + " failed"},
		{"replaced module", map[string]string{"FAKE_GO_REPLACE": "replaced"}, "the build list does not hold " + mv + " from the module cache"},
		{"other version selected", map[string]string{"FAKE_GO_VERSION": "v1.2.4"}, "the build list does not hold " + mv + " from the module cache"},
		{"module outside the cache", map[string]string{"FAKE_GO_DIR": "/elsewhere/consumed"}, "the build list does not hold " + mv + " from the module cache"},
		{"go mod verify fails", map[string]string{"FAKE_GO_FAIL": "mod verify"}, "go mod verify failed for the consumer's dependencies"},
		{"go build fails", map[string]string{"FAKE_GO_FAIL": "build"}, "the consumer program does not build against " + mv},
		{"consumer exits non-zero", map[string]string{"FAKE_CONSUMER_RC": "3"}, "the consumer program failed against " + mv},
		{"consumer prints something else", map[string]string{"FAKE_CONSUMER_OUT": "consumer-check: ok, mostly"}, "unexpected consumer output: consumer-check: ok, mostly"},
		{"consumer prints nothing", map[string]string{"FAKE_CONSUMER_OUT": ""}, "unexpected consumer output:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, tmp, log := consumerFakeEnv(t, tc.over)
			out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule, fakeConsumerVersion)
			if ok {
				t.Fatalf("succeeded, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, "consumer-check: "+tc.wantMsg) {
				t.Fatalf("refusal does not say %q:\n%s", tc.wantMsg, out)
			}
			if strings.Contains(out, "builds and runs in a fresh consumer") {
				t.Fatalf("a refusal printed the success line:\n%s", out)
			}
			requireWorkRemoved(t, tmp)
			requireCallerEnvCleared(t, log)
		})
	}
}

func TestScriptsConsumerCheck_FakeGoSucceeds(t *testing.T) {
	env, tmp, log := consumerFakeEnv(t, nil)
	out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule, fakeConsumerVersion)
	if !ok {
		t.Fatalf("failed against a fake go that does everything right:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	want := "consumer-check: " + fakeConsumerModule + "@" + fakeConsumerVersion + " builds and runs in a fresh consumer"
	if last := lines[len(lines)-1]; last != want {
		t.Fatalf("last line = %q, want %q:\n%s", last, want, out)
	}
	requireWorkRemoved(t, tmp)
	logged := requireCallerEnvCleared(t, log)
	for _, step := range []string{"mod init ", "get " + fakeConsumerModule + "@" + fakeConsumerVersion, "list -m ", "mod verify", "build -o consumer .", "clean -modcache"} {
		if !strings.Contains(logged, step) {
			t.Fatalf("the fake go never ran %q:\n%s", step, logged)
		}
	}
}

// requireCallerEnvCleared fails unless every go invocation ran with GOFLAGS
// empty and GOWORK=off, and returns the log.
func requireCallerEnvCleared(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the fake go was never run: %v", err)
	}
	logged := string(b)
	for _, line := range strings.Split(strings.TrimRight(logged, "\n"), "\n") {
		if !strings.HasSuffix(line, " GOFLAGS=[] GOWORK=off") {
			t.Fatalf("go ran with the caller's GOFLAGS or GOWORK: %q", line)
		}
	}
	return logged
}

func TestScriptsConsumerCheck_RefusesAModuleOutsideBackendModules(t *testing.T) {
	for _, tc := range []struct {
		name, module, listed string
	}{
		{"not a listed module", "backends/nope", "backends/amdsev backends/tpm"},
		{"a path outside backends", "../backends/tpm", "backends/amdsev backends/tpm"},
		{"a multi-line value", "backends/tpm\nbackends/amdsev", "backends/amdsev backends/tpm"},
		{"the root itself", ".", "backends/amdsev backends/tpm"},
		{"no BACKEND_MODULES", "backends/tpm", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, tmp, log := consumerFakeEnv(t, map[string]string{"BACKEND_MODULES": tc.listed})
			out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule, fakeConsumerVersion, tc.module)
			if ok || !strings.Contains(out, "consumer-check: MODULE '"+tc.module+"' is not one of BACKEND_MODULES") {
				t.Fatalf("ok=%v, want the MODULE refusal:\n%s", ok, out)
			}
			if _, err := os.Stat(log); err == nil {
				t.Fatalf("go ran before MODULE was refused:\n%s", readFile(t, log))
			}
			requireWorkRemoved(t, tmp)
		})
	}
}

// writeNestedModuleProxy adds the working tree's dir to proxy as the nested
// module modulePath/dir@version, its go.mod requiring the root at rootVersion.
func writeNestedModuleProxy(t *testing.T, proxy, root, dir, version, rootVersion string) {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", dir).Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	gomod := readFile(t, filepath.Join(root, dir, "go.mod"))
	re := regexp.MustCompile(`(?m)^(\s*(?:require\s+)?)` + regexp.QuoteMeta(modulePath) + ` v\S+`)
	if n := len(re.FindAllString(gomod, -1)); n != 1 {
		t.Fatalf("%s/go.mod requires the root %d times, want once:\n%s", dir, n, gomod)
	}
	gomod = re.ReplaceAllString(gomod, "${1}"+modulePath+" "+rootVersion)
	nested := modulePath + "/" + dir
	vdir := filepath.Join(proxy, filepath.FromSlash(nested), "@v")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	zf, err := os.Create(filepath.Join(vdir, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for _, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		rel := strings.TrimPrefix(f, dir+"/")
		body := []byte(gomod)
		if rel != "go.mod" {
			if body, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(f))); errors.Is(err, os.ErrNotExist) {
				continue // deleted in the working tree, not yet in the index
			} else if err != nil {
				t.Fatal(err)
			}
		}
		w, err := zw.Create(nested + "@" + version + "/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		version + ".mod":  gomod,
		version + ".info": fmt.Sprintf(`{"Version":%q,"Time":"2026-01-01T00:00:00Z"}`, version),
		"list":            version + "\n",
	} {
		if err := os.WriteFile(filepath.Join(vdir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The backend module the backend consumer check publishes, and its version.
const (
	consumerBackend    = "backends/inteltdx"
	consumerBackendVer = "v0.999.1-buildgate"
)

func TestScriptsConsumerCheck_ABackendModuleAtItsVersionBuildsAgainstTheRootItRequires(t *testing.T) {
	root := repoRoot(t)
	proxy := writeModuleProxy(t, root, fakeModuleVer)
	writeNestedModuleProxy(t, proxy, root, consumerBackend, consumerBackendVer, fakeModuleVer)
	env := mergeEnv(consumerEnv(t, proxy), map[string]string{"BACKEND_MODULES": "backends/amdsev " + consumerBackend})
	nested := modulePath + "/" + consumerBackend
	out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", modulePath, consumerBackendVer, consumerBackend)
	if !ok {
		t.Fatalf("the backend consumer of this tree failed:\n%s", out)
	}
	if want := "consumer-check: " + nested + "@" + consumerBackendVer + " builds every package against " + modulePath + "@" + fakeModuleVer; !strings.Contains(out, want) {
		t.Fatalf("no success line %q:\n%s", want, out)
	}
	if left, err := os.ReadDir(env["TMPDIR"]); err != nil || len(left) != 0 {
		t.Fatalf("the scratch consumer was not removed: %v %v", left, err)
	}

	t.Run("version not published", func(t *testing.T) {
		out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", modulePath, "v0.999.2-missing", consumerBackend)
		if ok || !strings.Contains(out, "go get "+nested+"/...@v0.999.2-missing failed") {
			t.Fatalf("ok=%v, want the go get refusal:\n%s", ok, out)
		}
	})
	for _, tc := range []struct {
		name, selected, fail, wantMsg string
	}{
		{"another root selected", "v1.0.1", "", "the build list selects " + fakeConsumerModule + " at v1.0.1|, not the v1.0.0 "},
		{"packages that do not build", "v1.0.0", "build", "the packages of " + fakeConsumerModule + "/" + consumerBackend + "@" + fakeConsumerVersion + " do not build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gomod := filepath.Join(writeTree(t, map[string]string{
				"go.mod": "module " + fakeConsumerModule + "/" + consumerBackend + "\n\ngo 1.24\n\nrequire " + fakeConsumerModule + " v1.0.0\n",
			}), "go.mod")
			env, tmp, _ := consumerFakeEnv(t, map[string]string{
				"BACKEND_MODULES":      consumerBackend,
				"FAKE_GO_ROOT":         fakeConsumerModule,
				"FAKE_GO_ROOT_VERSION": tc.selected,
				"FAKE_GO_MOD":          gomod,
				"FAKE_GO_FAIL":         tc.fail,
			})
			out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule, fakeConsumerVersion, consumerBackend)
			if ok || !strings.Contains(out, "consumer-check: "+tc.wantMsg) {
				t.Fatalf("ok=%v, want the refusal %q:\n%s", ok, tc.wantMsg, out)
			}
			requireWorkRemoved(t, tmp)
		})
	}
	t.Run("module not listed", func(t *testing.T) {
		out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", modulePath, consumerBackendVer, "backends/tpm")
		if ok || !strings.Contains(out, "MODULE 'backends/tpm' is not one of BACKEND_MODULES") {
			t.Fatalf("ok=%v, want the MODULE refusal:\n%s", ok, out)
		}
	})
}

func TestScriptsConsumerCheck_RefusesBeforeWork(t *testing.T) {
	t.Run("wrong argument count", func(t *testing.T) {
		env, tmp, _ := consumerFakeEnv(t, nil)
		out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule)
		if ok || !strings.Contains(out, "usage: ") {
			t.Fatalf("ok=%v, want a usage refusal:\n%s", ok, out)
		}
		requireWorkRemoved(t, tmp)
	})
	t.Run("go not on PATH", func(t *testing.T) {
		env, tmp, _ := consumerFakeEnv(t, nil)
		env["PATH"] = isolatedPath(t)
		out, ok := runScript(t, t.TempDir(), env, "consumer-check.sh", fakeConsumerModule, fakeConsumerVersion)
		if ok || !strings.Contains(out, "consumer-check: go is not on PATH") {
			t.Fatalf("ok=%v, want the no-go refusal:\n%s", ok, out)
		}
		requireWorkRemoved(t, tmp)
	})
	t.Run("consumer program missing", func(t *testing.T) {
		// A copy of the script without testdata/consumer beside it.
		scripts := filepath.Join(t.TempDir(), "scripts")
		writeExecutableDir(t, scripts)
		for _, name := range []string{"consumer-check.sh", "lib.sh"} {
			b, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			writeExecutable(t, filepath.Join(scripts, name), b)
		}
		env, tmp, _ := consumerFakeEnv(t, nil)
		cmd := exec.Command("sh", filepath.Join(scripts, "consumer-check.sh"), fakeConsumerModule, fakeConsumerVersion)
		cmd.Dir = t.TempDir()
		cmd.Env = layerEnv(os.Environ(), env)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "consumer program "+filepath.Join(scripts, "testdata", "consumer", "main.go")+" not found") {
			t.Fatalf("err=%v, want the missing-program refusal:\n%s", err, out)
		}
		requireWorkRemoved(t, tmp)
	})
}
