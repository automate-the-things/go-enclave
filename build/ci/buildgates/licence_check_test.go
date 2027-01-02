//nolint:misspell // docs/licence-allowlist, its `licence` directive and scripts/licence-check.sh are named in the British spelling the docs use
package buildgates

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Tests for scripts/sbom.sh and scripts/licence-check.sh: the pinned
// cyclonedx-gomod (CYCLONEDX_GOMOD, which make check-scripts sets) writes the
// SBOM of a scratch module whose dependencies come from a local module proxy,
// and licence-check.sh judges it against the repository's allowlist.

const mitLicence = `MIT License

Copyright (c) 2026 Example

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`

// 0BSD is a real SPDX licence the allowlist does not carry.
const zeroBSDLicence = `Permission to use, copy, modify, and/or distribute this software for
any purpose with or without fee is hereby granted.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL
WARRANTIES WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES
OF MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE
FOR ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY
DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN
AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT
OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
`

// cyclonedxGomod returns the generator CYCLONEDX_GOMOD names, else the one on
// PATH. It checks no version; make check-scripts passes the pinned one.
// Without it the test fails; it does not skip.
func cyclonedxGomod(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("CYCLONEDX_GOMOD"); p != "" {
		return p
	}
	p, err := exec.LookPath("cyclonedx-gomod")
	if err != nil {
		t.Fatal("cyclonedx-gomod not found: set CYCLONEDX_GOMOD (make check-scripts does) or put it on PATH")
	}
	return p
}

// writeLicensedModule adds module path@v1.0.0, licensed under licence, to the
// file proxy at proxy.
func writeLicensedModule(t *testing.T, proxy, path, licence string) {
	t.Helper()
	const version = "v1.0.0"
	gomod := "module " + path + "\n\ngo 1.21\n"
	pkg := path[strings.LastIndex(path, "/")+1:]
	vdir := filepath.Join(proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	zf, err := os.Create(filepath.Join(vdir, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for name, body := range map[string]string{
		"go.mod":    gomod,
		"LICENSE":   licence,
		pkg + ".go": "package " + pkg + "\n\n// V is the fixture's one export.\nfunc V() int { return 1 }\n",
	} {
		w, err := zw.Create(path + "@" + version + "/" + name)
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
	for name, body := range map[string]string{
		version + ".mod":  gomod,
		version + ".info": `{"Version":"` + version + `","Time":"2026-01-01T00:00:00Z"}`,
		"list":            version + "\n",
	} {
		if err := os.WriteFile(filepath.Join(vdir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// licenceEnv is the go environment of a scratch module: the file proxy, a
// private module cache (emptied before its directory is removed, since the
// go command writes it read-only) and nothing from the caller's go env file. A
// Go variable the caller exports and this map does not name still applies.
func licenceEnv(t *testing.T, proxy string) map[string]string {
	t.Helper()
	cache := t.TempDir()
	t.Cleanup(func() {
		c := exec.Command("go", "clean", "-modcache")
		c.Env = layerEnv(os.Environ(), map[string]string{"GOMODCACHE": cache, "GOENV": "off", "GOFLAGS": ""})
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("go clean -modcache: %v\n%s", err, out)
		}
	})
	return map[string]string{
		"GOENV":       "off",
		"GOPROXY":     "file://" + filepath.ToSlash(proxy),
		"GOSUMDB":     "off",
		"GOFLAGS":     "",
		"GOTOOLCHAIN": "local",
		"GOWORK":      "off",
		"GOMODCACHE":  cache,
		"GOPATH":      filepath.Join(cache, "gopath"),
		"GOCACHE":     filepath.Join(cache, "gocache"),
	}
}

// scratchSBOM writes a module that imports shipped from its library and
// testOnly from its tests only, resolves it against a proxy holding
// example.com/mitdep (MIT), example.com/bsd0 and example.com/testdep (both
// 0BSD), and returns the SBOM path scripts/sbom.sh wrote for it.
func scratchSBOM(t *testing.T, shipped, testOnly []string) string {
	t.Helper()
	proxy := t.TempDir()
	writeLicensedModule(t, proxy, "example.com/mitdep", mitLicence)
	writeLicensedModule(t, proxy, "example.com/bsd0", zeroBSDLicence)
	writeLicensedModule(t, proxy, "example.com/testdep", zeroBSDLicence)
	env := licenceEnv(t, proxy)
	env["CYCLONEDX_GOMOD"] = cyclonedxGomod(t)

	imports := func(paths []string) (string, string) {
		var imp, use strings.Builder
		for _, p := range paths {
			imp.WriteString("\t\"" + p + "\"\n")
			use.WriteString(" + " + p[strings.LastIndex(p, "/")+1:] + ".V()")
		}
		return imp.String(), use.String()
	}
	libImp, libUse := imports(shipped)
	testImp, testUse := imports(testOnly)
	app := writeTree(t, map[string]string{
		"go.mod":      "module example.com/app\n\ngo 1.21\n",
		"LICENSE":     mitLicence,
		"app.go":      "package app\n\nimport (\n" + libImp + ")\n\n// N sums the dependencies.\nfunc N() int { return 0" + libUse + " }\n",
		"app_test.go": "package app\n\nimport (\n\t\"testing\"\n" + testImp + ")\n\nfunc TestN(t *testing.T) { _ = N()" + testUse + " }\n",
	})
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = app
	tidy.Env = layerEnv(os.Environ(), env)
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy in the scratch module: %v\n%s", err, out)
	}
	outdir := filepath.Join(t.TempDir(), "sbom")
	if out, ok := runScript(t, app, env, "sbom.sh", outdir, "."); !ok {
		t.Fatalf("sbom.sh failed:\n%s", out)
	}
	sbom := filepath.Join(outdir, "root.cdx.json")
	var bom struct {
		BOMFormat   string `json:"bomFormat"`
		SpecVersion string `json:"specVersion"`
	}
	if err := json.Unmarshal([]byte(readFile(t, sbom)), &bom); err != nil {
		t.Fatalf("SBOM is not JSON: %v", err)
	}
	if bom.BOMFormat != "CycloneDX" || bom.SpecVersion != "1.6" {
		t.Fatalf("SBOM is %s %s, want CycloneDX 1.6", bom.BOMFormat, bom.SpecVersion)
	}
	return sbom
}

// allowlist returns the repository's allowlist with extra lines appended.
func allowlist(t *testing.T, extra ...string) string {
	t.Helper()
	body := readFile(t, filepath.Join(repoRoot(t), "docs", "licence-allowlist"))
	p := filepath.Join(t.TempDir(), "licence-allowlist")
	if err := os.WriteFile(p, []byte(body+strings.Join(extra, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func licenceCheck(t *testing.T, list string, args ...string) (string, bool) {
	t.Helper()
	return runScript(t, t.TempDir(), nil, "licence-check.sh", append([]string{list}, args...)...)
}

const testdepException = "exception example.com/testdep | 0BSD | build-test | the scratch module's tests | a test fixture"

func TestScriptsLicenceCheck_AllowedDependencyPasses(t *testing.T) {
	sbom := scratchSBOM(t, []string{"example.com/mitdep"}, nil)
	if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); !ok {
		t.Fatalf("an MIT dependency failed the check:\n%s", out)
	}
}

func TestScriptsLicenceCheck_Scopes(t *testing.T) {
	sbom := scratchSBOM(t, []string{"example.com/mitdep", "example.com/bsd0"}, []string{"example.com/testdep"})

	t.Run("disallowed licence fails naming the dependency", func(t *testing.T) {
		out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom)
		if ok {
			t.Fatalf("a 0BSD dependency passed:\n%s", out)
		}
		if !strings.Contains(out, "example.com/bsd0@v1.0.0: licence '0BSD' is not allowed for shipped use") {
			t.Fatalf("the failure does not name example.com/bsd0 and 0BSD as shipped:\n%s", out)
		}
		if !strings.Contains(out, "example.com/testdep@v1.0.0: licence '0BSD' is not allowed for build-test use") {
			t.Fatalf("the test-only dependency is not reported as build-test:\n%s", out)
		}
		if strings.Contains(out, "example.com/mitdep") {
			t.Fatalf("the MIT dependency was reported:\n%s", out)
		}
	})

	t.Run("a build-test exception covers a test-only dependency", func(t *testing.T) {
		out, _ := licenceCheck(t, allowlist(t, testdepException), "shipped="+sbom)
		if strings.Contains(out, "example.com/testdep") {
			t.Fatalf("the excepted test-only dependency was reported:\n%s", out)
		}
		if !strings.Contains(out, "example.com/bsd0@v1.0.0") {
			t.Fatalf("the shipped 0BSD dependency was not reported:\n%s", out)
		}
	})

	t.Run("a build-test exception does not cover a shipped use", func(t *testing.T) {
		out, ok := licenceCheck(t, allowlist(t, testdepException,
			"exception example.com/bsd0 | 0BSD | build-test | the scratch module | a test fixture"), "shipped="+sbom)
		if ok || !strings.Contains(out, "example.com/bsd0@v1.0.0: licence '0BSD' is not allowed for shipped use") {
			t.Fatalf("a build-test exception passed a shipped dependency:\n%s", out)
		}
	})

	t.Run("a build-test module makes every dependency build-test", func(t *testing.T) {
		list := allowlist(t, testdepException,
			"exception example.com/bsd0 | 0BSD | build-test | the scratch module | a test fixture")
		if out, ok := licenceCheck(t, list, "build-test="+sbom); !ok {
			t.Fatalf("build-test exceptions did not pass a build-test module:\n%s", out)
		}
	})

	t.Run("a shipped exception passes", func(t *testing.T) {
		list := allowlist(t, "exception example.com/bsd0 | 0BSD | shipped | the scratch module | a test fixture",
			"exception example.com/testdep | 0BSD | shipped | the scratch module's tests | a test fixture")
		if out, ok := licenceCheck(t, list, "shipped="+sbom); !ok {
			t.Fatalf("shipped exceptions did not pass:\n%s", out)
		}
	})
}

func TestScriptsLicenceCheck_RefusesAMalformedAllowlist(t *testing.T) {
	sbom := filepath.Join(t.TempDir(), "bom.json")
	if err := os.WriteFile(sbom, []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"allow MIT",
		"licence MIT OR 0BSD",
		"exception example.com/x | 0BSD | build-test | somewhere",
		"exception example.com/x | 0BSD | always | somewhere | why",
		"exception example.com/x | 0BSD | shipped |  | why",
	} {
		if out, ok := licenceCheck(t, allowlist(t, line), "shipped="+sbom); ok {
			t.Errorf("allowlist line %q was accepted:\n%s", line, out)
		}
	}
	if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); !ok {
		t.Fatalf("the repository's allowlist was refused:\n%s", out)
	}
	if out, ok := licenceCheck(t, allowlist(t), "release="+sbom); ok {
		t.Fatalf("an unknown module scope was accepted:\n%s", out)
	}
}

// rawSBOM writes body as an SBOM file and returns its path.
func rawSBOM(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bom.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// componentSBOM is a CycloneDX 1.6 document with one component whose
// licenses array is licenses (JSON).
func componentSBOM(t *testing.T, name, licenses string) string {
	t.Helper()
	return rawSBOM(t, `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"name":"`+name+`","version":"v1.0.0","licenses":`+licenses+`}]}`)
}

func TestScriptsLicenceCheck_RequiresOneCycloneDX16Document(t *testing.T) {
	for name, body := range map[string]string{
		"an empty file":              "",
		"a whitespace-only file":     " \n\t\n",
		"two documents":              `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]} {"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`,
		"another spec version":       `{"bomFormat":"CycloneDX","specVersion":"1.5","components":[]}`,
		"a document of another kind": `{"spdxVersion":"SPDX-2.3"}`,
		"a JSON array":               `[{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			if out, ok := licenceCheck(t, allowlist(t), "shipped="+rawSBOM(t, body)); ok {
				t.Fatalf("%s passed the licence check:\n%s", name, out)
			}
		})
	}
	t.Run("a document with no components", func(t *testing.T) {
		sbom := rawSBOM(t, `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`)
		if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); !ok {
			t.Fatalf("a valid document with an empty component array failed:\n%s", out)
		}
	})
}

func TestScriptsLicenceCheck_LicenceKinds(t *testing.T) {
	const acme = `[{"license":{"name":"Acme Terms OR MIT"}}]`

	t.Run("a licence name is not an SPDX expression", func(t *testing.T) {
		out, ok := licenceCheck(t, allowlist(t), "shipped="+componentSBOM(t, "example.com/acme", acme))
		if ok || !strings.Contains(out, "example.com/acme@v1.0.0: licence 'Acme Terms OR MIT' is not allowed for shipped use") {
			t.Fatalf("a custom licence name passed without an exception:\n%s", out)
		}
	})
	t.Run("an exception covers a licence name", func(t *testing.T) {
		list := allowlist(t, "exception example.com/acme | Acme Terms OR MIT | shipped | the scratch module | a test fixture")
		if out, ok := licenceCheck(t, list, "shipped="+componentSBOM(t, "example.com/acme", acme)); !ok {
			t.Fatalf("an excepted licence name failed:\n%s", out)
		}
	})
	t.Run("a licence name equal to an allowed identifier still needs an exception", func(t *testing.T) {
		sbom := componentSBOM(t, "example.com/named", `[{"license":{"name":"MIT"}}]`)
		if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); ok {
			t.Fatalf("a licence name passed as an identifier:\n%s", out)
		}
	})
	t.Run("a licence id is one identifier, not an expression", func(t *testing.T) {
		sbom := componentSBOM(t, "example.com/id", `[{"license":{"id":"0BSD OR MIT"}}]`)
		if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); ok {
			t.Fatalf("a licence id was read as an expression:\n%s", out)
		}
	})
	t.Run("a mix of a name and an id needs an exception", func(t *testing.T) {
		sbom := componentSBOM(t, "example.com/mix", `[{"license":{"id":"MIT"}},{"license":{"name":"Acme Terms"}}]`)
		if out, ok := licenceCheck(t, allowlist(t), "shipped="+sbom); ok {
			t.Fatalf("a component with a licence name passed:\n%s", out)
		}
	})
	for name, licenses := range map[string]string{
		"an allowed id":                    `[{"license":{"id":"MIT"}}]`,
		"allowed ids":                      `[{"license":{"id":"MIT"}},{"license":{"id":"Apache-2.0"}}]`,
		"an OR expression":                 `[{"expression":"0BSD OR MIT"}]`,
		"an AND expression of allowed ids": `[{"expression":"MIT AND Apache-2.0"}]`,
	} {
		t.Run(name+" passes", func(t *testing.T) {
			if out, ok := licenceCheck(t, allowlist(t), "shipped="+componentSBOM(t, "example.com/ok", licenses)); !ok {
				t.Fatalf("%s failed:\n%s", name, out)
			}
		})
	}
}

// The checker trusts the allowlist from the change under review, so an edit
// to it must need the owner's review in both ownership files.
func TestCodeownersCoverLicenceAllowlist(t *testing.T) {
	for file, want := range map[string]string{
		filepath.Join(".github", "CODEOWNERS"): "/docs/licence-allowlist @jeremyhahn",
		filepath.Join(".gitea", "CODEOWNERS"):  `docs/licence-allowlist @jeremyhahn`,
	} {
		found := false
		for _, line := range strings.Split(readFile(t, filepath.Join(repoRoot(t), file)), "\n") {
			if strings.TrimSpace(line) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no line %q", file, want)
		}
	}
}
