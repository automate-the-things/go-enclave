// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//nolint:misspell // scripts/licence-check.sh is named in the British spelling the docs use
package buildgates

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Tests for the SBOMs a release publishes: scripts/sbom.sh with
// SBOM_ROOT_VERSION, and scripts/sbom-bundle.sh, which checksums and packs
// what sbom.sh wrote.

const minimalSBOM = `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}` + "\n"

// sbomFixture is a git repository without a tag that holds a root module,
// example.com/app, and a nested module, example.com/app/sub.
type sbomFixture struct {
	dir string
	env map[string]string // for sbom.sh; TMPDIR is a directory of its own
	git func(args ...string) string
}

func newSBOMFixture(t *testing.T) sbomFixture {
	t.Helper()
	proxy := t.TempDir()
	writeLicensedModule(t, proxy, "example.com/mitdep", mitLicence)
	writeLicensedModule(t, proxy, "example.com/testdep", zeroBSDLicence)
	env := licenceEnv(t, proxy)
	env["CYCLONEDX_GOMOD"] = cyclonedxGomod(t)
	env["TMPDIR"] = t.TempDir()
	env["SBOM_ROOT_VERSION"] = ""

	const lib = "import \"example.com/mitdep\"\n\n// N calls the dependency.\nfunc N() int { return mitdep.V() }\n"
	dir := writeTree(t, map[string]string{
		"go.mod":      "module example.com/app\n\ngo 1.21\n",
		"LICENSE":     mitLicence,
		"app.go":      "package app\n\n" + lib,
		"app_test.go": "package app\n\nimport (\n\t\"testing\"\n\n\t\"example.com/testdep\"\n)\n\nfunc TestN(t *testing.T) { _ = N() + testdep.V() }\n",
		"sub/go.mod":  "module example.com/app/sub\n\ngo 1.21\n",
		"sub/LICENSE": mitLicence,
		"sub/sub.go":  "package sub\n\n" + lib,
	})
	for _, module := range []string{".", "sub"} {
		tidy := exec.Command("go", "mod", "tidy")
		tidy.Dir = filepath.Join(dir, module)
		tidy.Env = layerEnv(os.Environ(), env)
		if out, err := tidy.CombinedOutput(); err != nil {
			t.Fatalf("go mod tidy in %s: %v\n%s", module, err, out)
		}
	}

	gitEnv := map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_COUNT": "0",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = layerEnv(os.Environ(), gitEnv)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-q", "-m", "fixture")
	return sbomFixture{dir: dir, env: env, git: git}
}

type sbomComponent struct {
	Ref      string          `json:"bom-ref"`
	Name     string          `json:"name"`
	Version  string          `json:"version"`
	Scope    string          `json:"scope"`
	PURL     string          `json:"purl"`
	Licenses json.RawMessage `json:"licenses"`
}

type sbomDocument struct {
	Metadata struct {
		Component sbomComponent `json:"component"`
	} `json:"metadata"`
	Components   []sbomComponent `json:"components"`
	Dependencies []struct {
		Ref string `json:"ref"`
	} `json:"dependencies"`
}

func readSBOM(t *testing.T, path string) sbomDocument {
	t.Helper()
	var doc sbomDocument
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return doc
}

// describe is what must not depend on the root module's version.
func (d sbomDocument) describe() []string {
	var out []string
	for _, c := range d.Components {
		out = append(out, strings.Join([]string{c.Name, c.Version, c.Scope, string(c.Licenses)}, " | "))
	}
	return append(out, "main component | "+string(d.Metadata.Component.Licenses))
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestScriptsSbom_RootVersionIsTheTag(t *testing.T) {
	const tag = "v1.2.3-alpha"
	fx := newSBOMFixture(t)
	head := fx.git("rev-parse", "HEAD")

	generate := func(version string) (root, sub sbomDocument) {
		t.Helper()
		outdir := filepath.Join(t.TempDir(), "sbom")
		env := mergeEnv(fx.env, map[string]string{"SBOM_ROOT_VERSION": version})
		if out, ok := runScript(t, fx.dir, env, "sbom.sh", outdir, ".", "sub"); !ok {
			t.Fatalf("sbom.sh with SBOM_ROOT_VERSION=%q failed:\n%s", version, out)
		}
		if got, want := dirNames(t, outdir), []string{"root.cdx.json", "sub.cdx.json"}; !slices.Equal(got, want) {
			t.Fatalf("sbom.sh wrote %v, want %v", got, want)
		}
		return readSBOM(t, filepath.Join(outdir, "root.cdx.json")), readSBOM(t, filepath.Join(outdir, "sub.cdx.json"))
	}
	plainRoot, plainSub := generate("")
	root, sub := generate(tag)

	main := root.Metadata.Component
	if main.Version != tag {
		t.Errorf("the root component's version is %q, want %q", main.Version, tag)
	}
	if main.Name != "example.com/app" {
		t.Errorf("the root component's name is %q, want example.com/app", main.Name)
	}
	for field, value := range map[string]string{"purl": main.PURL, "bom-ref": main.Ref} {
		if !strings.Contains(value, "example.com/app@"+tag) {
			t.Errorf("the root component's %s %q does not carry @%s", field, value, tag)
		}
	}
	found := false
	for _, d := range root.Dependencies {
		found = found || d.Ref == main.Ref
	}
	if !found {
		t.Errorf("no dependencies entry has the root component's ref %q", main.Ref)
	}

	if plainRoot.Metadata.Component.Version == tag {
		t.Errorf("without SBOM_ROOT_VERSION the root's version is already %s", tag)
	}
	if len(root.Components) != 2 {
		t.Errorf("the root SBOM has %d components, want 2", len(root.Components))
	}
	if got, want := root.describe(), plainRoot.describe(); !reflect.DeepEqual(got, want) {
		t.Errorf("the version changed what the root SBOM lists:\n got %q\nwant %q", got, want)
	}
	if len(main.Licenses) == 0 {
		t.Error("the root component has no licence")
	}
	if got, want := sub.Metadata.Component.Version, plainSub.Metadata.Component.Version; got != want || got == tag {
		t.Errorf("sub's version is %q with the variable and %q without; want the same, and not the tag", got, want)
	}

	for _, version := range []string{"1.2.3", "v1.2", "v01.2.3", "v1.2.3+build", "v1.2.3 x", "backends/tpm/v1.2.3"} {
		outdir := filepath.Join(t.TempDir(), "sbom")
		env := mergeEnv(fx.env, map[string]string{"SBOM_ROOT_VERSION": version})
		out, ok := runScript(t, fx.dir, env, "sbom.sh", outdir, ".", "sub")
		requireRefusedWithoutSBOM(t, version, outdir, out, ok)
	}
	outdir := filepath.Join(t.TempDir(), "sbom")
	out, ok := runScript(t, fx.dir, mergeEnv(fx.env, map[string]string{"SBOM_ROOT_VERSION": tag}), "sbom.sh", outdir, "sub")
	requireRefusedWithoutSBOM(t, tag, outdir, out, ok)

	if got := fx.git("tag", "--list"); got != "" {
		t.Errorf("sbom.sh left a tag in the checkout: %s", got)
	}
	if got := fx.git("rev-parse", "HEAD"); got != head {
		t.Errorf("sbom.sh moved HEAD from %s to %s", head, got)
	}
	if got := fx.git("status", "--porcelain"); got != "" {
		t.Errorf("sbom.sh left the checkout dirty:\n%s", got)
	}
	if left := dirNames(t, fx.env["TMPDIR"]); len(left) != 0 {
		t.Errorf("sbom.sh left %v under TMPDIR", left)
	}

	// make hands the value over in the environment, where the shell does not
	// parse it, so the recipe names the variable; the refusal shows its value
	// arrives.
	recipe := makeN(t, "sbom", "SBOM_ROOT_VERSION="+tag)
	if !strings.Contains(recipe, `SBOM_ROOT_VERSION="$SBOM_ROOT_VERSION" sh scripts/sbom.sh `) {
		t.Errorf("make sbom does not hand SBOM_ROOT_VERSION to sbom.sh:\n%s", recipe)
	}
	outdir = filepath.Join(t.TempDir(), "sbom")
	out, ok = runMake(t, map[string]string{"CYCLONEDX_GOMOD": fx.env["CYCLONEDX_GOMOD"]}, "sbom", "SBOM_DIR="+outdir, "SBOM_ROOT_VERSION=1.2.3")
	requireRefusedWithoutSBOM(t, "1.2.3", outdir, out, ok)
	if plain := makeN(t, "sbom"); strings.Contains(plain, "SBOM_ROOT_VERSION") || !strings.Contains(plain, "sh scripts/sbom.sh ") {
		t.Errorf("make sbom without the variable is not the plain command:\n%s", plain)
	}
}

func requireRefusedWithoutSBOM(t *testing.T, version, outdir, out string, ok bool) {
	t.Helper()
	if ok {
		t.Errorf("SBOM_ROOT_VERSION=%q was accepted:\n%s", version, out)
	}
	if !strings.Contains(out, "'"+version+"'") {
		t.Errorf("the refusal does not name %q:\n%s", version, out)
	}
	written, err := filepath.Glob(filepath.Join(outdir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 0 {
		t.Errorf("SBOM_ROOT_VERSION=%q was refused after %v was written", version, written)
	}
}

func bundleSBOMs(t *testing.T, dir, tarball string) {
	t.Helper()
	if out, ok := runScript(t, t.TempDir(), nil, "sbom-bundle.sh", dir, tarball); !ok {
		t.Fatalf("sbom-bundle.sh failed:\n%s", out)
	}
}

func TestScriptsSbomBundle_BundlesWhatSbomWrote(t *testing.T) {
	fx := newSBOMFixture(t)
	sboms := filepath.Join(t.TempDir(), "sbom")
	if out, ok := runScript(t, fx.dir, fx.env, "sbom.sh", sboms, ".", "sub"); !ok {
		t.Fatalf("sbom.sh failed:\n%s", out)
	}
	want := dirNames(t, sboms)
	wrote := map[string]string{}
	for _, name := range want {
		wrote[name] = readFile(t, filepath.Join(sboms, name))
	}
	tarball := filepath.Join(t.TempDir(), "dist", "sbom.tar")
	bundleSBOMs(t, sboms, tarball)

	unpacked := t.TempDir()
	if out, err := exec.Command("tar", "-xf", tarball, "-C", unpacked).CombinedOutput(); err != nil {
		t.Fatalf("unpack the bundle: %v\n%s", err, out)
	}
	if got := dirNames(t, unpacked); !slices.Equal(got, append([]string{"SHA256SUMS"}, want...)) {
		t.Fatalf("the bundle holds %v, want SHA256SUMS and %v", got, want)
	}
	for _, name := range want {
		if got := readFile(t, filepath.Join(unpacked, name)); got != wrote[name] {
			t.Errorf("the bundle's %s is not what sbom.sh wrote:\n got %s\nwant %s", name, got, wrote[name])
		}
	}
	check := exec.Command("sha256sum", "-c", "--strict", "SHA256SUMS")
	check.Dir = unpacked
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("sha256sum -c: %v\n%s", err, out)
	}
	var named []string
	for _, line := range strings.Split(strings.TrimSpace(readFile(t, filepath.Join(unpacked, "SHA256SUMS"))), "\n") {
		_, name, ok := strings.Cut(line, "  ")
		if !ok {
			t.Fatalf("SHA256SUMS line %q is not '<hash>  <name>'", line)
		}
		named = append(named, name)
	}
	if !slices.Equal(named, want) {
		t.Fatalf("SHA256SUMS names %v, want %v", named, want)
	}
}

func TestScriptsSbomBundle_IsReproducible(t *testing.T) {
	sboms := writeTree(t, map[string]string{"root.cdx.json": minimalSBOM, "backends-tpm.cdx.json": minimalSBOM})
	first := filepath.Join(t.TempDir(), "first.tar")
	bundleSBOMs(t, sboms, first)

	// Neither the time nor the mode of the files is part of the bundle, and
	// the SHA256SUMS of the first run is rewritten.
	root := filepath.Join(sboms, "root.cdx.json")
	if err := os.Chtimes(root, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sboms, "SHA256SUMS"), []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), "second.tar")
	bundleSBOMs(t, sboms, second)

	if !bytes.Equal([]byte(readFile(t, first)), []byte(readFile(t, second))) {
		t.Fatal("two runs over the same SBOMs wrote different bundles")
	}
}

func TestScriptsSbomBundle_Refuses(t *testing.T) {
	for _, tc := range []struct {
		name, named string
		files       map[string]string
	}{
		{"an empty directory", "", nil},
		{"a stray file", "notes.txt", map[string]string{"root.cdx.json": minimalSBOM, "notes.txt": "x\n"}},
		{"an empty SBOM", "root.cdx.json", map[string]string{"root.cdx.json": ""}},
		{"a CycloneDX 1.5 document", "old.cdx.json", map[string]string{
			"root.cdx.json": minimalSBOM, "old.cdx.json": `{"bomFormat":"CycloneDX","specVersion":"1.5","components":[]}`,
		}},
		{"a document of another format", "other.cdx.json", map[string]string{
			"root.cdx.json": minimalSBOM, "other.cdx.json": `{"bomFormat":"Other","specVersion":"1.6","components":[]}`,
		}},
		{"two documents in one file", "two.cdx.json", map[string]string{
			"root.cdx.json": minimalSBOM, "two.cdx.json": minimalSBOM + minimalSBOM,
		}},
		{"a hidden file", ".hidden", map[string]string{"root.cdx.json": minimalSBOM, ".hidden": "x\n"}},
		{"a directory", "nested", map[string]string{"root.cdx.json": minimalSBOM, "nested/sub.cdx.json": minimalSBOM}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeTree(t, tc.files)
			outdir := t.TempDir()
			tarball := filepath.Join(outdir, "sbom.tar")
			// A bundle from an earlier run must not outlive a refusal.
			if err := os.WriteFile(tarball, []byte("stale"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, ok := runScript(t, t.TempDir(), nil, "sbom-bundle.sh", dir, tarball)
			if ok {
				t.Errorf("%s was bundled:\n%s", tc.name, out)
			}
			if !strings.Contains(out, filepath.Join(dir, tc.named)+"'") {
				t.Errorf("the refusal does not name '%s':\n%s", filepath.Join(dir, tc.named), out)
			}
			if left := dirNames(t, outdir); len(left) != 0 {
				t.Errorf("the refusal left %v", left)
			}
		})
	}
	t.Run("a symbolic link to an SBOM", func(t *testing.T) {
		dir := writeTree(t, map[string]string{"root.cdx.json": minimalSBOM})
		link := filepath.Join(dir, "link.cdx.json")
		if err := os.Symlink(filepath.Join(dir, "root.cdx.json"), link); err != nil {
			t.Fatal(err)
		}
		out, ok := runScript(t, t.TempDir(), nil, "sbom-bundle.sh", dir, filepath.Join(t.TempDir(), "sbom.tar"))
		if ok || !strings.Contains(out, link+"'") {
			t.Fatalf("ok=%v, want a refusal that names '%s':\n%s", ok, link, out)
		}
	})
}

func TestScriptsSbomBundle_MakeTargetRunsTheLicenceCheckFirst(t *testing.T) {
	recipe := makeN(t, "sbom-bundle")
	last := -1
	for _, script := range []string{"scripts/sbom.sh ", "scripts/licence-check.sh ", "scripts/sbom-bundle.sh "} {
		at := strings.Index(recipe, script)
		if at <= last {
			t.Fatalf("make sbom-bundle does not run %sin its place (sbom.sh, licence-check.sh, sbom-bundle.sh):\n%s", script, recipe)
		}
		last = at
	}
}
