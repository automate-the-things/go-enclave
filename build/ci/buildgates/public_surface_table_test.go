// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"unicode"
)

// The version-table gate: the "Versions" table of the page below holds one
// row for the root module, one for each backend module and one for the
// sealed-blob contract, and no other row.

const (
	surfaceTablePage   = "docs/public-surface-stability/api.md"
	surfaceTableHeader = "| Surface | Module path | Tag form |"
	surfaceTagForm     = "vX.Y.Z[-pre]"
	sealedBlobSurface  = "Sealing envelope"
	sealedBlobHeading  = "blob-contract-v" // the contract's version follows
)

// surfaceRootPackages are the root module's directories its row names.
var surfaceRootPackages = []string{"providertest", "backendtest"}

// surfaceModule is a module of the repository: its slash-separated directory
// ("." for the root) and the path its go.mod declares.
type surfaceModule struct{ dir, path string }

func (m surfaceModule) tagForm() string {
	if m.dir == "." {
		return surfaceTagForm
	}
	return m.dir + "/" + surfaceTagForm
}

// surfaceTableRows returns the cells of each row of the table under the
// page's "Versions" heading. A missing or empty table is an error.
func surfaceTableRows(page string) ([][]string, error) {
	_, section, ok := strings.Cut("\n"+page, "\n## Versions\n")
	if !ok {
		return nil, fmt.Errorf("no \"## Versions\" section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	_, table, ok := strings.Cut("\n"+section, "\n"+surfaceTableHeader+"\n")
	if !ok {
		return nil, fmt.Errorf("the Versions section has no table headed %q", surfaceTableHeader)
	}
	lines := strings.Split(table, "\n")
	if strings.Trim(lines[0], "|-: ") != "" || !strings.HasPrefix(lines[0], "|") {
		return nil, fmt.Errorf("the Versions table has no delimiter row under its header")
	}
	var rows [][]string
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			break
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 3 {
			return nil, fmt.Errorf("the Versions row %q has %d cells, want 3", line, len(cells))
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("the Versions table has no rows")
	}
	return rows, nil
}

// headingSlugs returns the link fragment of each heading in src outside
// fenced blocks.
func headingSlugs(src string) []string {
	var slugs []string
	fence := ""
	for _, line := range strings.Split(src, "\n") {
		if marker := fenceOpen(line); marker != "" {
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(marker, fence) {
				fence = ""
			}
			continue
		}
		text := strings.TrimLeft(line, "#")
		if fence != "" || text == line || !strings.HasPrefix(text, " ") {
			continue
		}
		slugs = append(slugs, strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
				return unicode.ToLower(r)
			}
			return -1
		}, strings.TrimSpace(text)))
	}
	return slugs
}

// sealedBlobProblem returns why the contract's row is wrong, or "".
func sealedBlobProblem(tree fs.FS, row []string) string {
	if row[1] != "—" {
		return fmt.Sprintf("%s: module path %s, want — (it is not a module)", sealedBlobSurface, row[1])
	}
	links := markdownLinks(row[2])
	if len(links) != 1 {
		return fmt.Sprintf("%s: %q holds %d links, want one to its contract", sealedBlobSurface, row[2], len(links))
	}
	file, heading, _ := strings.Cut(links[0].target, "#")
	if !strings.HasPrefix(heading, sealedBlobHeading) {
		return fmt.Sprintf("%s: link %s does not name a %s<n> heading", sealedBlobSurface, links[0].target, sealedBlobHeading)
	}
	src, err := fs.ReadFile(tree, path.Join(path.Dir(surfaceTablePage), file))
	if err != nil {
		return fmt.Sprintf("%s: link %s: %v", sealedBlobSurface, links[0].target, err)
	}
	if !slices.Contains(headingSlugs(string(src)), heading) {
		return fmt.Sprintf("%s: link %s names a heading its file does not have", sealedBlobSurface, links[0].target)
	}
	return ""
}

// surfaceTableProblems compares the page's Versions table with the modules
// and returns what is wrong. tree is the repository, slash-separated.
func surfaceTableProblems(tree fs.FS, page string, mods []surfaceModule) []string {
	rows, err := surfaceTableRows(page)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	byPath := map[string]surfaceModule{}
	for _, m := range mods {
		byPath["`"+m.path+"`"] = m
	}
	seen := map[string]bool{}
	for _, row := range rows {
		key := row[1]
		if row[0] == sealedBlobSurface {
			key = sealedBlobSurface
		}
		if seen[key] {
			report("%s: more than one row", key)
			continue
		}
		seen[key] = true
		if key == sealedBlobSurface {
			if why := sealedBlobProblem(tree, row); why != "" {
				report("%s", why)
			}
			continue
		}
		m, ok := byPath[key]
		if !ok {
			report("%s: a row for a module that does not exist", key)
			continue
		}
		if want := "`" + m.tagForm() + "`"; row[2] != want {
			report("%s: tag form %s, want %s", key, row[2], want)
		}
		if m.dir != "." {
			continue
		}
		for _, pkg := range surfaceRootPackages {
			if !strings.Contains(row[0], "`"+pkg+"`") {
				report("%s: its row does not name `%s`", key, pkg)
			}
			if info, err := fs.Stat(tree, pkg); err != nil || !info.IsDir() {
				report("%s: %s is not a directory of the root module", key, pkg)
			}
		}
	}
	for _, m := range mods {
		if key := "`" + m.path + "`"; !seen[key] {
			report("%s: no row", key)
		}
	}
	if !seen[sealedBlobSurface] {
		report("%s: no row", sealedBlobSurface)
	}
	return problems
}

// backendListProblems compares the backend directories the Makefile lists
// with those on disk that hold a go.mod.
func backendListProblems(listed, onDisk []string) []string {
	var problems []string
	for i, dir := range listed {
		if !slices.Contains(onDisk, dir) {
			problems = append(problems, dir+": in BACKEND_MODULES, but has no go.mod under backends/")
		}
		if slices.Contains(listed[:i], dir) {
			problems = append(problems, dir+": in BACKEND_MODULES more than once")
		}
	}
	for _, dir := range onDisk {
		if !slices.Contains(listed, dir) {
			problems = append(problems, dir+": has a go.mod, but is not in BACKEND_MODULES")
		}
	}
	return problems
}

func TestPublicSurfaceTable(t *testing.T) {
	root := repoRoot(t)
	relDir := func(dir string) string {
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(rel)
	}

	gomods, err := filepath.Glob(filepath.Join(root, "backends", "*", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk, listed []string
	for _, f := range gomods {
		onDisk = append(onDisk, relDir(filepath.Dir(f)))
	}
	dirs := surfaceModuleDirs(t, root)
	for _, dir := range dirs[1:] { // the first is the root
		listed = append(listed, relDir(dir))
	}
	for _, p := range backendListProblems(listed, onDisk) {
		t.Error(p)
	}

	var mods []surfaceModule
	for _, dir := range dirs {
		modPath, err := goModPath(dir)
		if err != nil {
			t.Fatal(err)
		}
		mods = append(mods, surfaceModule{dir: relDir(dir), path: modPath})
	}
	page, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(surfaceTablePage)))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range surfaceTableProblems(os.DirFS(root), string(page), mods) {
		t.Errorf("%s: %s", surfaceTablePage, p)
	}
}

// TestPublicSurfaceTable_Refuses changes one thing at a time in a page and a
// module list that agree, and requires a refusal that names what is wrong.
func TestPublicSurfaceTable_Refuses(t *testing.T) {
	const (
		rootRow     = "| Root, with `providertest` and `backendtest` | `example.com/m` | `vX.Y.Z[-pre]` |\n"
		backendRow  = "| Backend A | `example.com/m/backends/a` | `backends/a/vX.Y.Z[-pre]` |\n"
		contractRow = "| Sealing envelope | — | [Contract](../sealing/engineering.md#blob-contract-v1) |\n"
		rows        = rootRow + backendRow + contractRow
		header      = surfaceTableHeader + "\n|---|---|---|\n"
		page        = "# API\n\n## Versions\n\n" + header + rows + "\nText.\n\n## Other\n\n| A | B |\n|---|---|\n| c | d |\n"
	)
	tree := func() fstest.MapFS {
		return fstest.MapFS{
			"providertest/a.go":           {},
			"backendtest/a.go":            {},
			"docs/sealing/engineering.md": {Data: []byte("# Sealing\n\n## Blob contract v1\n\n```sh\n## Blob contract v2\n```\n")},
		}
	}
	mods := []surfaceModule{{".", "example.com/m"}, {"backends/a", "example.com/m/backends/a"}}
	if got := surfaceTableProblems(tree(), page, mods); len(got) != 0 {
		t.Fatalf("the unchanged page is refused: %q", got)
	}

	for _, tc := range []struct {
		name, old, new string // the page with old replaced by new
		extra          []surfaceModule
		without        string // a file the tree lacks
		want           string
	}{
		{name: "root row deleted", old: rootRow, want: "`example.com/m`: no row"},
		{name: "backend row deleted", old: backendRow, want: "`example.com/m/backends/a`: no row"},
		{name: "contract row deleted", old: contractRow, want: "Sealing envelope: no row"},
		{
			name: "backend added", extra: []surfaceModule{{"backends/b", "example.com/m/backends/b"}},
			want: "`example.com/m/backends/b`: no row",
		},
		{name: "root tag form", old: "| `vX", new: "| `m/vX", want: "`example.com/m`: tag form `m/vX.Y.Z[-pre]`, want `vX.Y.Z[-pre]`"},
		{name: "backend tag form", old: "`backends/a/vX", new: "`vX", want: "`example.com/m/backends/a`: tag form `vX.Y.Z[-pre]`, want `backends/a/vX.Y.Z[-pre]`"},
		{name: "wrong module path", old: "m/backends/a`", new: "m/a`", want: "`example.com/m/backends/a`: no row"},
		{
			name: "unknown module", old: backendRow, new: backendRow + "| B | `example.com/m/backends/b` | `backends/b/vX.Y.Z[-pre]` |\n",
			want: "`example.com/m/backends/b`: a row for a module that does not exist",
		},
		{name: "duplicate module row", old: backendRow, new: backendRow + backendRow, want: "`example.com/m/backends/a`: more than one row"},
		{name: "duplicate contract row", old: contractRow, new: contractRow + contractRow, want: "Sealing envelope: more than one row"},
		{name: "providertest not named", old: "`providertest` and ", want: "`example.com/m`: its row does not name `providertest`"},
		{name: "backendtest not named", old: " and `backendtest`", want: "`example.com/m`: its row does not name `backendtest`"},
		{name: "providertest missing", without: "providertest/a.go", want: "`example.com/m`: providertest is not a directory"},
		{name: "backendtest missing", without: "backendtest/a.go", want: "`example.com/m`: backendtest is not a directory"},
		{name: "contract with a module path", old: "| — |", new: "| `example.com/m/s` |", want: "Sealing envelope: module path"},
		{name: "contract without a link", old: "[Contract](../sealing/engineering.md#blob-contract-v1)", new: "v1", want: "Sealing envelope: \"v1\" holds 0 links"},
		{name: "contract file missing", without: "docs/sealing/engineering.md", want: "Sealing envelope: link ../sealing/engineering.md#blob-contract-v1:"},
		{name: "contract heading missing", old: "#blob-contract-v1", new: "#blob-contract-v2", want: "names a heading its file does not have"},
		{name: "contract link to another heading", old: "#blob-contract-v1", new: "#sealing", want: "Sealing envelope: link ../sealing/engineering.md#sealing does not name"},
		{name: "section missing", old: "## Versions", new: "## Releases", want: "no \"## Versions\" section"},
		{name: "table missing", old: header + rows, want: "has no table headed"},
		{name: "table empty", old: rows, want: "has no rows"},
		{name: "delimiter row missing", old: "|\n|---|---|---|\n| R", new: "|\n| R", want: "no delimiter row"},
		{name: "cell missing", old: "| Backend A ", want: "has 2 cells, want 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := page
			if tc.old != "" {
				if changed = strings.Replace(page, tc.old, tc.new, 1); changed == page {
					t.Fatalf("%q is not in the page", tc.old)
				}
			}
			files := tree()
			delete(files, tc.without)
			got := surfaceTableProblems(files, changed, slices.Concat(mods, tc.extra))
			if !containsLog(got, tc.want) {
				t.Errorf("problems %q, want one holding %q", got, tc.want)
			}
		})
	}
}

// TestPublicSurfaceTable_BackendList proves the gate refuses a Makefile list
// that differs from the backend modules on disk.
func TestPublicSurfaceTable_BackendList(t *testing.T) {
	a, b := "backends/a", "backends/b"
	for _, tc := range []struct {
		name           string
		listed, onDisk []string
		want           string // "" for no problem
	}{
		{"equal", []string{a, b}, []string{a, b}, ""},
		{"listed only", []string{a, b}, []string{a}, b + ": in BACKEND_MODULES, but has no go.mod"},
		{"on disk only", []string{a}, []string{a, b}, b + ": has a go.mod, but is not in BACKEND_MODULES"},
		{"listed twice", []string{a, a}, []string{a}, a + ": in BACKEND_MODULES more than once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := backendListProblems(tc.listed, tc.onDisk)
			if tc.want == "" && len(got) != 0 || tc.want != "" && !containsLog(got, tc.want) {
				t.Errorf("problems %q, want %q", got, tc.want)
			}
		})
	}
}
