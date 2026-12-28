// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// deprecationPackages are the directories of the published packages the gate
// must have read. It reads every other published package too.
var deprecationPackages = []string{
	".", "providertest", "backendtest",
	"backends/amdsev", "backends/armtrustzone", "backends/inteltdx", "backends/tpm",
}

// deprecation is one exported identifier whose doc comment deprecates it.
type deprecation struct {
	pkg   string // the package's name
	ident string // Name, or Type.Member for a method or a field
	pos   string // file:line
}

// publishedSource reports whether name, a slash-separated path from the
// repository root, is a Go file that callers of a module can import.
func publishedSource(name string) bool {
	if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
		return false
	}
	dirs := strings.Split(path.Dir(name), "/")
	if slices.Contains([]string{"build", "docs", "scripts", "test"}, dirs[0]) {
		return false
	}
	return !slices.Contains(dirs, "internal") && !slices.Contains(dirs, "testdata")
}

// deprecatedDoc reports whether a doc comment holds a paragraph that starts
// with "Deprecated:", which is how Go marks a deprecation.
func deprecatedDoc(doc *ast.CommentGroup) bool {
	for paragraph := range strings.SplitSeq(doc.Text(), "\n\n") {
		if strings.HasPrefix(paragraph, "Deprecated:") {
			return true
		}
	}
	return false
}

// typeName returns the name of the type a receiver or an embedded field
// denotes, without its package, pointer and type arguments; "" if it has none.
func typeName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return expr.Sel.Name
	case *ast.StarExpr:
		return typeName(expr.X)
	case *ast.ParenExpr:
		return typeName(expr.X)
	case *ast.IndexExpr:
		return typeName(expr.X)
	case *ast.IndexListExpr:
		return typeName(expr.X)
	}
	return ""
}

// deprecationsIn returns the exported identifiers that src deprecates: its
// functions, types, constants, variables, and the methods and fields of its
// exported types. The doc comment of a const, var or type group covers every
// name in the group. A command exports nothing.
func deprecationsIn(name string, src []byte) ([]deprecation, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if f.Name.Name == "main" {
		return nil, nil
	}

	var found []deprecation
	add := func(ident string, pos token.Pos) {
		found = append(found, deprecation{
			pkg: f.Name.Name, ident: ident,
			pos: name + ":" + strconv.Itoa(fset.Position(pos).Line),
		})
	}

	// members adds the deprecated fields and interface methods that the type
	// expression expr declares, under the name of what has that type.
	var members func(owner string, expr ast.Expr)
	members = func(owner string, expr ast.Expr) {
		var list *ast.FieldList
		switch expr := expr.(type) {
		case *ast.StructType:
			list = expr.Fields
		case *ast.InterfaceType:
			list = expr.Methods
		case *ast.StarExpr:
			members(owner, expr.X)
			return
		case *ast.ArrayType:
			members(owner, expr.Elt)
			return
		case *ast.MapType:
			members(owner, expr.Value)
			return
		default:
			return
		}
		for _, field := range list.List {
			names := []string{typeName(field.Type)}
			if len(field.Names) > 0 {
				names = names[:0]
				for _, n := range field.Names {
					names = append(names, n.Name)
				}
			}
			for _, n := range names {
				if !ast.IsExported(n) {
					continue
				}
				if deprecatedDoc(field.Doc) {
					add(owner+"."+n, field.Pos())
				}
				members(owner+"."+n, field.Type)
			}
		}
	}

	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			ident, exported := decl.Name.Name, decl.Name.IsExported()
			if decl.Recv != nil && len(decl.Recv.List) == 1 {
				recv := typeName(decl.Recv.List[0].Type)
				ident, exported = recv+"."+ident, exported && ast.IsExported(recv)
			}
			if exported && deprecatedDoc(decl.Doc) {
				add(ident, decl.Name.Pos())
			}
		case *ast.GenDecl:
			group := deprecatedDoc(decl.Doc)
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if !spec.Name.IsExported() {
						continue
					}
					if group || deprecatedDoc(spec.Doc) {
						add(spec.Name.Name, spec.Name.Pos())
					}
					members(spec.Name.Name, spec.Type)
				case *ast.ValueSpec:
					for _, n := range spec.Names {
						if !n.IsExported() {
							continue
						}
						if group || deprecatedDoc(spec.Doc) {
							add(n.Name, n.Pos())
						}
						members(n.Name, spec.Type)
					}
				}
			}
		}
	}
	return found, nil
}

// deprecatedEntries returns the lines of a changelog or a fragment that sit
// under a "### Deprecated" heading.
func deprecatedEntries(text string) string {
	var out strings.Builder
	inside := false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "#") {
			inside = strings.TrimSpace(line) == "### Deprecated"
			continue
		}
		if inside {
			out.WriteString(line)
		}
	}
	return out.String()
}

// namedIn reports whether entries name d as a whole word, alone or after its
// package's name. `Sealed.Close` names neither Sealed nor Close: a member is
// named with its type, so that an entry for one type does not cover another's.
//
// An entry that leaves the package out covers that name in every package.
func (d deprecation) namedIn(entries string) bool {
	return regexp.MustCompile(`(?m)(?:^|[^\pL\pN_.])(?:` + regexp.QuoteMeta(d.pkg) + `\.)?` +
		regexp.QuoteMeta(d.ident) + `(?:$|[^\pL\pN_.]|\.(?:$|[^\pL\pN_]))`).MatchString(entries)
}

// undocumentedDeprecations returns one finding for each deprecated identifier
// of the published packages in files that no Deprecated entry of CHANGELOG.md
// or changelog.d/ names, and one for each directory of required that it read no
// published file from. A file that read reports as absent, a deletion in
// progress, is left out.
func undocumentedDeprecations(files, required []string, read func(string) ([]byte, error)) ([]string, error) {
	var deprecated []deprecation
	var entries strings.Builder
	seen := map[string]bool{}
	for _, name := range files {
		changelog := name == "CHANGELOG.md" || path.Dir(name) == "changelog.d" && path.Ext(name) == ".md"
		if !changelog && !publishedSource(name) {
			continue
		}
		src, err := read(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if changelog {
			entries.WriteString(deprecatedEntries(string(src)) + "\n")
			continue
		}
		found, err := deprecationsIn(name, src)
		if err != nil {
			return nil, err
		}
		deprecated = append(deprecated, found...)
		seen[path.Dir(name)] = true
	}

	var findings []string
	for _, dir := range required {
		if !seen[dir] {
			findings = append(findings, "no published Go file read from "+dir+"; the gate did not check it")
		}
	}
	for _, d := range deprecated {
		if !d.namedIn(entries.String()) {
			findings = append(findings, d.pos+": "+d.pkg+"."+d.ident+
				" is deprecated, and no entry under \"### Deprecated\" in changelog.d/ or CHANGELOG.md names `"+d.ident+"`")
		}
	}
	return findings, nil
}

// TestDeprecation_EveryDeprecatedIdentifierHasAChangelogEntry checks this
// repository: the release notes state every deprecation.
func TestDeprecation_EveryDeprecatedIdentifierHasAChangelogEntry(t *testing.T) {
	root := repoRoot(t)
	files, err := trackedFiles(root)
	if err != nil {
		t.Fatalf("list tracked files: %v", err)
	}
	findings, err := undocumentedDeprecations(files, deprecationPackages, func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		t.Error(finding)
	}
}

// TestDeprecation_RefusesAnUndocumentedDeprecation pins what counts as a
// deprecation and what documents one.
func TestDeprecation_RefusesAnUndocumentedDeprecation(t *testing.T) {
	const (
		fragment = "changelog.d/sealing.md"
		doc      = "// Old is old.\n//\n// Deprecated: use New.\n"
		fn       = doc + "func Old() {}"
		method   = "type T struct{}\n" + doc + "func (t *T) Old() {}"
	)
	entry := func(text string) string { return "### Deprecated\n\n- **sealing**: " + text + "\n" }
	for _, tc := range []struct {
		name, file, src string
		log, text       string   // a changelog file and its text
		want            []string // the identifiers refused
	}{
		{name: "function", src: fn, want: []string{"x.Old"}},
		{name: "function in a backend module", file: "backends/x/x.go", src: fn, want: []string{"x.Old"}},
		{name: "type", src: doc + "type Old struct{}", want: []string{"x.Old"}},
		{name: "type in a group", src: "type (\n" + doc + "Old int\nNew int\n)", want: []string{"x.Old"}},
		{name: "method", src: method, want: []string{"x.T.Old"}},
		{name: "method of a generic type", src: "type T[A, B any] struct{}\n" + doc + "func (T[A, B]) Old() {}", want: []string{"x.T.Old"}},
		{name: "interface method", src: "type T interface {\n" + doc + "Old()\n}", want: []string{"x.T.Old"}},
		{name: "struct field", src: "type T struct {\n" + doc + "Old, Older int\nNew int\n}", want: []string{"x.T.Old", "x.T.Older"}},
		{name: "embedded field", src: "type T struct {\n" + doc + "*Old\n}", want: []string{"x.T.Old"}},
		{name: "nested field", src: "type T struct {\nIn []struct {\n" + doc + "Old int\n}\n}", want: []string{"x.T.In.Old"}},
		{name: "constant", src: doc + "const Old = 1", want: []string{"x.Old"}},
		{name: "constant in a group", src: "const (\n" + doc + "Old = 1\nNew = 2\n)", want: []string{"x.Old"}},
		{name: "constant group", src: doc + "const (\nOld = 1\nOlder = 2\nhidden = 3\n)", want: []string{"x.Old", "x.Older"}},
		{name: "variable", src: doc + "var Old int", want: []string{"x.Old"}},
		{name: "block comment", src: "/*\nOld is old.\n\nDeprecated: use New.\n*/\nfunc Old() {}", want: []string{"x.Old"}},

		{name: "entry under another heading", src: fn, log: fragment, text: "### Changed\n\n- **sealing**: `Old` is deprecated.\n", want: []string{"x.Old"}},
		{name: "entry under the next heading", src: fn, log: fragment, text: entry("`New` is deprecated.") + "\n### Fixed\n\n- **sealing**: `Old` works.\n", want: []string{"x.Old"}},
		{name: "entry in the next release", src: fn, log: "CHANGELOG.md", text: entry("`New` is deprecated.") + "\n## [v1.0.0]\n\n`Old` works.\n", want: []string{"x.Old"}},
		{name: "entry names a longer word", src: fn, log: fragment, text: entry("`OldKey` and `ReadOld` are deprecated."), want: []string{"x.Old"}},
		{name: "entry names a member of the name", src: fn, log: fragment, text: entry("`Old.Close` is deprecated."), want: []string{"x.Old"}},
		{name: "entry names another package's", src: fn, log: fragment, text: entry("`y.Old` is deprecated."), want: []string{"x.Old"}},
		{name: "entry names a method without its type", src: method, log: fragment, text: entry("`Old` is deprecated."), want: []string{"x.T.Old"}},
		{name: "entry names another type's method", src: method, log: fragment, text: entry("`U.Old` is deprecated."), want: []string{"x.T.Old"}},
		{name: "entry in a page", src: fn, log: "docs/README.md", text: entry("`Old` is deprecated."), want: []string{"x.Old"}},

		{name: "documented in a fragment", src: fn, log: fragment, text: entry("`Old` is deprecated; use `New`.")},
		{name: "documented in the changelog", src: fn, log: "CHANGELOG.md", text: "## [v1.0.0]\n\n" + entry("`Old` is deprecated.")},
		{name: "documented with its package", src: fn, log: fragment, text: entry("`x.Old` is deprecated.")},
		{name: "documented at the end of a sentence", src: fn, log: fragment, text: entry("Use New, not Old.")},
		{name: "documented method", src: method, log: fragment, text: entry("`T.Old` is deprecated.")},
		{name: "unexported function", src: doc + "func old() {}"},
		{name: "method of an unexported type", src: "type t struct{}\n" + doc + "func (t) Old() {}"},
		{name: "field of an unexported type", src: "type t struct {\n" + doc + "Old int\n}"},
		{name: "unexported field", src: "type T struct {\n" + doc + "old int\n}"},
		{name: "test file", file: "x_test.go", src: fn},
		{name: "internal package", file: "backends/x/internal/y/y.go", src: fn},
		{name: "gate source", file: "build/ci/buildgates/y.go", src: fn},
		{name: "the word inside a paragraph", src: "// Old is old.\n// Deprecated: not a paragraph.\nfunc Old() {}"},
		{name: "a comment that is not a doc comment", src: doc + "\nfunc Old() {}"},
		{name: "a string", src: "const Old = `\n\nDeprecated: use New.`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.file == "" {
				tc.file = "x.go"
			}
			tree := map[string]string{tc.file: "package x\n\n" + tc.src + "\n"}
			files := []string{tc.file}
			if tc.log != "" {
				tree[tc.log] = tc.text
				files = append(files, tc.log)
			}
			findings, err := undocumentedDeprecations(files, nil, func(name string) ([]byte, error) {
				return []byte(tree[name]), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(findings) != len(tc.want) {
				t.Fatalf("found %q, want one finding for each of %q", findings, tc.want)
			}
			for i, ident := range tc.want {
				if !strings.HasPrefix(findings[i], tc.file+":") || !strings.Contains(findings[i], ": "+ident+" is deprecated") {
					t.Errorf("found %q, want %s refused in %s", findings[i], ident, tc.file)
				}
			}
		})
	}
}

// TestDeprecation_RefusesAnUnreadPackage pins that the gate does not pass on
// nothing: no file listed, or every listed file absent.
func TestDeprecation_RefusesAnUnreadPackage(t *testing.T) {
	absent := func(string) ([]byte, error) { return nil, fs.ErrNotExist }
	for _, files := range [][]string{nil, {"x.go", "backends/tpm/x.go"}} {
		findings, err := undocumentedDeprecations(files, deprecationPackages, absent)
		if err != nil {
			t.Fatal(err)
		}
		if len(findings) != len(deprecationPackages) {
			t.Errorf("files %q: found %q, want one finding for each of %q", files, findings, deprecationPackages)
		}
	}
}
