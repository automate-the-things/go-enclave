// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// allowedRootRequirements are the modules the root go.mod may require,
// directly or not: whatever it requires lands in every importer's build.
var allowedRootRequirements = []string{"golang.org/x/sys"}

// goModFile is the part of `go mod edit -json` output the gate reads.
type goModFile struct {
	Require []struct{ Path string }
	Replace []struct {
		Old, New struct{ Path, Version string }
	}
}

// readGoMod parses the go.mod file at name with the go command, which resolves
// no module and so needs no network.
func readGoMod(name string) (goModFile, error) {
	cmd := exec.Command("go", "mod", "edit", "-json", name)
	cmd.Env = layerEnv(os.Environ(), map[string]string{"GOWORK": "off", "GOFLAGS": ""})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return goModFile{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var mod goModFile
	err = json.Unmarshal(out, &mod)
	return mod, err
}

// dependencyViolations returns how the tracked tree at root breaks the module
// boundaries, and the go.mod files it read. Untracked files do not count: a
// developer's own go.work is ignored by the build.
func dependencyViolations(t *testing.T, root string) (bad, gomods []string) {
	t.Helper()
	files, err := trackedFiles(root)
	if err != nil {
		t.Fatalf("list tracked files: %v", err)
	}
	for _, name := range files {
		switch path.Base(name) {
		case "go.work", "go.work.sum":
			bad = append(bad, fmt.Sprintf("%s is tracked: each module builds on its own, so remove it from git", name))
		case "go.mod":
			gomods = append(gomods, name)
			mod, err := readGoMod(filepath.Join(root, filepath.FromSlash(name)))
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s cannot be read, so its requirements are unchecked: %v", name, err))
				continue
			}
			for _, r := range mod.Replace {
				bad = append(bad, fmt.Sprintf("%s replaces %s with %s: importers ignore a replace directive, so require a released version instead",
					name, r.Old.Path, strings.TrimSpace(r.New.Path+" "+r.New.Version)))
			}
			if name != "go.mod" {
				continue
			}
			for _, r := range mod.Require {
				if !slices.Contains(allowedRootRequirements, r.Path) {
					bad = append(bad, fmt.Sprintf("go.mod requires %s: the root module may require only %s; put code that needs more in a nested module",
						r.Path, strings.Join(allowedRootRequirements, ", ")))
				}
			}
		}
	}
	if !slices.Contains(gomods, "go.mod") {
		bad = append(bad, "no go.mod is tracked at the root: the gate cannot check the root module's requirements")
	}
	return bad, gomods
}

func TestDependencyBoundaries_ThisTree(t *testing.T) {
	root := repoRoot(t)
	bad, gomods := dependencyViolations(t, root)
	for _, b := range bad {
		t.Error(b)
	}
	want := []string{"build/ci/buildgates/go.mod"}
	for _, dir := range surfaceModuleDirs(t, root) {
		rel, err := filepath.Rel(root, filepath.Join(dir, "go.mod"))
		if err != nil {
			t.Fatalf("relative path of %s: %v", dir, err)
		}
		want = append(want, filepath.ToSlash(rel))
	}
	for _, w := range want {
		if !slices.Contains(gomods, w) {
			t.Errorf("%s was not read; the gate read %v", w, gomods)
		}
	}
}

func TestDependencyBoundaries_RefusesWhatItMustRefuse(t *testing.T) {
	const (
		rootMod  = "module github.com/jeremyhahn/go-enclave\n\ngo 1.26\n"
		rootGood = rootMod + "\nrequire golang.org/x/sys v0.51.0\n"
		tpmMod   = "module github.com/jeremyhahn/go-enclave/backends/tpm\n\ngo 1.26\n\n" +
			"require (\n\tgithub.com/jeremyhahn/go-enclave v0.10.0\n\texample.com/tpm v1.0.0\n)\n"
		gatesMod = "module github.com/jeremyhahn/go-enclave/build/ci/buildgates\n\ngo 1.26\n"
		work     = "go 1.26\n\nuse .\n"
	)
	cases := []struct {
		name string
		// overlay replaces or adds files of the clean tree; an empty body
		// removes the file.
		overlay map[string]string
		// untracked files are written after git add.
		untracked map[string]string
		// want is a substring of the one violation; empty means no violation.
		want string
	}{
		{name: "clean tree"},
		{name: "root with no requirement", overlay: map[string]string{"go.mod": rootMod}},
		{
			name:    "a backend module with extra requirements",
			overlay: map[string]string{"backends/tpm/go.mod": tpmMod + "\nrequire example.com/more v1.0.0 // indirect\n"},
		},
		{name: "an untracked go.work", untracked: map[string]string{"go.work": work}},
		{
			name:    "root requires another module",
			overlay: map[string]string{"go.mod": rootGood + "require example.com/x v1.0.0\n"},
			want:    "go.mod requires example.com/x:",
		},
		{
			name:    "root requires another module indirectly",
			overlay: map[string]string{"go.mod": rootGood + "require example.com/x v1.0.0 // indirect\n"},
			want:    "go.mod requires example.com/x:",
		},
		{
			name:    "root requires another module in a block after x/sys",
			overlay: map[string]string{"go.mod": rootMod + "\nrequire (\n\tgolang.org/x/sys v0.51.0\n\texample.com/x v1.0.0\n)\n"},
			want:    "go.mod requires example.com/x:",
		},
		{
			name:    "root requires a module whose path starts with x/sys",
			overlay: map[string]string{"go.mod": rootGood + "require golang.org/x/sysfoo v1.0.0\n"},
			want:    "go.mod requires golang.org/x/sysfoo:",
		},
		{
			name:    "root requires a backend module",
			overlay: map[string]string{"go.mod": rootGood + "require github.com/jeremyhahn/go-enclave/backends/tpm v0.1.0\n"},
			want:    "go.mod requires github.com/jeremyhahn/go-enclave/backends/tpm:",
		},
		{
			name:    "root replaces with a local path",
			overlay: map[string]string{"go.mod": rootGood + "\nreplace golang.org/x/sys => ../sys\n"},
			want:    "go.mod replaces golang.org/x/sys with ../sys:",
		},
		{
			name:    "a backend module replaces with a local path",
			overlay: map[string]string{"backends/tpm/go.mod": tpmMod + "\nreplace github.com/jeremyhahn/go-enclave => ../..\n"},
			want:    "backends/tpm/go.mod replaces github.com/jeremyhahn/go-enclave with ../..:",
		},
		{
			name:    "the gates module replaces with another version",
			overlay: map[string]string{"build/ci/buildgates/go.mod": gatesMod + "\nreplace example.com/x => example.com/x v1.2.3\n"},
			want:    "build/ci/buildgates/go.mod replaces example.com/x with example.com/x v1.2.3:",
		},
		{
			name:    "go.work at the root",
			overlay: map[string]string{"go.work": work},
			want:    "go.work is tracked",
		},
		{
			name:    "go.work below the root",
			overlay: map[string]string{"backends/go.work": work},
			want:    "backends/go.work is tracked",
		},
		{
			name:    "go.work.sum alone",
			overlay: map[string]string{"go.work.sum": "example.com/x v1.0.0 h1:x\n"},
			want:    "go.work.sum is tracked",
		},
		{
			name:    "a go.mod that does not parse",
			overlay: map[string]string{"backends/tpm/go.mod": "module github.com/jeremyhahn/go-enclave/backends/tpm\n\nrequire (\n"},
			want:    "backends/tpm/go.mod cannot be read",
		},
		{
			name:    "no root go.mod",
			overlay: map[string]string{"go.mod": ""},
			want:    "no go.mod is tracked at the root",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := map[string]string{
				"go.mod":                     rootGood,
				"backends/tpm/go.mod":        tpmMod,
				"build/ci/buildgates/go.mod": gatesMod,
			}
			for name, body := range tc.overlay {
				if body == "" {
					delete(tree, name)
					continue
				}
				tree[name] = body
			}
			dir := writeTree(t, tree)
			gitIn(t, dir, "init", "-q")
			gitIn(t, dir, "add", "-f", ".")
			for name, body := range tc.untracked {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}
			bad, _ := dependencyViolations(t, dir)
			if tc.want == "" {
				if len(bad) != 0 {
					t.Fatalf("violations = %q, want none", bad)
				}
				return
			}
			if len(bad) != 1 {
				t.Fatalf("violations = %q, want exactly one", bad)
			}
			if !strings.Contains(bad[0], tc.want) {
				t.Errorf("violation %q does not contain %q", bad[0], tc.want)
			}
		})
	}
}
