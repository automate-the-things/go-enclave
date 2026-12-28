// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// enclaveImportPath is the root module, whose Register the gate looks for.
const enclaveImportPath = "github.com/jeremyhahn/go-enclave"

// registrationBackendDirs are the backend modules the gate must have read.
var registrationBackendDirs = []string{
	"backends/amdsev/", "backends/inteltdx/", "backends/tpm/", "backends/armtrustzone/",
}

// importTimeRegistrations returns "file:line: what" for every call to this
// module's Register that runs when the package in src is imported: in an init
// function or in the initializer of a package-level variable. name is the
// file's slash-separated path from the repository root.
//
// It reads one file's syntax, so it does not follow a call into a helper
// function that registers, or a function literal that is stored or passed to
// another function.
// TestImport_RegistersOnlyTheDefaultBackend catches those for the root package.
func importTimeRegistrations(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	// What this file calls the root package, and whether a bare Register is
	// the root's: in the root itself, or under a dot import.
	qualifiers := map[string]bool{}
	bare := !strings.Contains(name, "/")
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		switch {
		case path != enclaveImportPath:
		case imp.Name == nil:
			qualifiers["enclave"] = true
		case imp.Name.Name == ".":
			bare = true
		default:
			qualifiers[imp.Name.Name] = true
		}
	}
	isRegister := func(fun ast.Expr) bool {
		switch fun := fun.(type) {
		case *ast.Ident:
			return bare && fun.Name == "Register"
		case *ast.SelectorExpr:
			x, ok := fun.X.(*ast.Ident)
			return ok && qualifiers[x.Name] && fun.Sel.Name == "Register"
		}
		return false
	}

	var found []string
	scan := func(root ast.Node, where string) {
		// Only a function literal called on the spot is read; one that is stored
		// or passed on is not, even when it is called later in root.
		called := map[*ast.FuncLit]bool{}
		ast.Inspect(root, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				fun := ast.Unparen(n.Fun)
				if lit, ok := fun.(*ast.FuncLit); ok {
					called[lit] = true
				}
				if isRegister(fun) {
					line := fset.Position(n.Pos()).Line
					found = append(found, name+":"+strconv.Itoa(line)+": Register called in "+where)
				}
			case *ast.FuncLit:
				return called[n]
			}
			return true
		})
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil && decl.Name.Name == "init" && decl.Body != nil {
				scan(decl.Body, "an init function")
			}
		case *ast.GenDecl:
			if decl.Tok != token.VAR {
				continue
			}
			for _, spec := range decl.Specs {
				if spec, ok := spec.(*ast.ValueSpec); ok {
					for _, value := range spec.Values {
						scan(value, "a package-level variable's initializer")
					}
				}
			}
		}
	}
	return found, nil
}

// TestRegistration_NoPackageRegistersAtImport checks every shipped Go file:
// importing a package makes no Register call that importTimeRegistrations
// finds; registering is left to main.
func TestRegistration_NoPackageRegistersAtImport(t *testing.T) {
	root := repoRoot(t)
	files, err := trackedFiles(root)
	if err != nil {
		t.Fatalf("list tracked files: %v", err)
	}
	read := map[string]int{}
	for _, name := range files {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			strings.HasPrefix(name, "build/") || strings.HasPrefix(name, "test/") || strings.HasPrefix(name, "scripts/") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		found, err := importTimeRegistrations(name, src)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, hit := range found {
			t.Errorf("%s: importing a package must register nothing; main calls Register", hit)
		}
		if !strings.Contains(name, "/") {
			read["the repository root"]++
		}
		for _, dir := range registrationBackendDirs {
			if strings.HasPrefix(name, dir) {
				read[dir]++
			}
		}
	}
	for _, dir := range append([]string{"the repository root"}, registrationBackendDirs...) {
		if read[dir] == 0 {
			t.Errorf("no shipped Go file read from %s; the gate did not check it", dir)
		}
	}
}

// TestRegistration_RefusesImportTimeRegistration pins what counts as
// registering at import.
func TestRegistration_RefusesImportTimeRegistration(t *testing.T) {
	const (
		module  = "backends/x/x.go"
		plain   = `import "` + enclaveImportPath + `"`
		aliased = `import ge "` + enclaveImportPath + `"`
		dotted  = `import . "` + enclaveImportPath + `"`
	)
	for _, tc := range []struct {
		name, file, imports, body string
		refused                   bool
	}{
		{"root var", "x.go", "", `var _ = Register(b)`, true},
		{"root init", "x.go", "", `func init() { _ = Register(b) }`, true},
		{"module var", module, plain, `var _ = enclave.Register(b)`, true},
		{"module var, alias", module, aliased, `var _ = ge.Register(b)`, true},
		{"module var, dot import", module, dotted, `var _ = Register(b)`, true},
		{"var, literal called on the spot", module, plain, `var _ = func() error { return enclave.Register(b) }()`, true},
		{"init", module, plain, `func init() { _ = enclave.Register(b) }`, true},
		{"init, go literal", module, plain, `func init() { go func() { _ = enclave.Register(b) }() }`, true},
		{"init, defer literal", module, plain, `func init() { defer func() { _ = enclave.Register(b) }() }`, true},
		{"init, defer call", module, plain, `func init() { defer enclave.Register(b) }`, true},

		{"empty init", module, plain, `func init() {}`, false},
		{"method named init", module, plain, `func (x T) init() { _ = enclave.Register(b) }`, false},
		{"main", module, plain, `func main() { _ = enclave.Register(b) }`, false},
		{"function taken, not called", module, plain, `var register = enclave.Register`, false},
		{"literal stored", module, plain, `var hook = func(b enclave.Backend) error { return enclave.Register(b) }`, false},
		{"literal stored in init", module, plain, `func init() { hook = func() { _ = enclave.Register(b) } }`, false},
		{"another package's Register", module, `import "encoding/gob"`, `func init() { gob.Register(b) }`, false},
		{"a module's own Register", module, plain, `func init() { Register(b) }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package x\n" + tc.imports + "\n" + tc.body + "\n"
			found, err := importTimeRegistrations(tc.file, []byte(src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if !tc.refused {
				if len(found) != 0 {
					t.Fatalf("found %q, want nothing", found)
				}
				return
			}
			if len(found) != 1 || !strings.HasPrefix(found[0], tc.file+":3: ") {
				t.Fatalf("found %q, want one finding at %s:3", found, tc.file)
			}
		})
	}
}
