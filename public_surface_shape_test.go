// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
)

// plainDataResults is every exported struct an exported function may return by
// value: each is a report or a request the caller reads, and holds no memory.
var plainDataResults = []string{"ImportSpec", "ProcessHardening", "LockedMemoryLimit", "ProbeResult"}

// surfaceShape is what the parsed files of one package declare: the exported
// functions seen, and every declaration of each type name. A per-OS type has
// one declaration for each file that states it.
type surfaceShape struct {
	functions []string
	types     map[string][]ast.Expr
}

// scanSurface reads files, whatever their build constraints, and returns their
// shape and one message for every result of an exported function that is not
// an interface, a function type, a predeclared type, plain data or a slice of
// one of these. It reads syntax only.
func scanSurface(fset *token.FileSet, files []*ast.File) (surfaceShape, []string) {
	shape := surfaceShape{types: map[string][]ast.Expr{}}
	var functions []*ast.FuncDecl
	for _, f := range files {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						shape.types[ts.Name.Name] = append(shape.types[ts.Name.Name], ts.Type)
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					functions = append(functions, d)
				}
			}
		}
	}
	var violations []string
	for _, d := range functions {
		shape.functions = append(shape.functions, d.Name.Name)
		if d.Type.Results == nil {
			continue
		}
		for _, result := range d.Type.Results.List {
			if !shape.allows(result.Type) {
				violations = append(violations, fmt.Sprintf("%s: %s returns %s",
					fset.Position(d.Pos()).Filename, d.Name.Name, types.ExprString(result.Type)))
			}
		}
	}
	return shape, violations
}

// allows reports whether an exported function may return the type expr names.
func (s surfaceShape) allows(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.ArrayType:
		return e.Len == nil && s.allows(e.Elt)
	case *ast.Ident:
		decls := s.types[e.Name]
		if len(decls) == 0 {
			_, predeclared := types.Universe.Lookup(e.Name).(*types.TypeName)
			return predeclared
		}
		if !e.IsExported() {
			return false
		}
		return slices.Contains(plainDataResults, e.Name) || !slices.ContainsFunc(decls, func(decl ast.Expr) bool {
			switch decl.(type) {
			case *ast.InterfaceType, *ast.FuncType:
				return false
			}
			return true
		})
	}
	return false
}

// TestPublicSurface_ConstructorsReturnInterfaces holds every exported function
// of the package, on every platform, to the rule that constructors return
// interfaces and concrete types stay unexported.
func TestPublicSurface_ConstructorsReturnInterfaces(t *testing.T) {
	names, err := globGo("")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	shape, violations := scanSurface(fset, files)
	for _, v := range violations {
		t.Errorf("%s; return an interface, or list a plain-data struct in plainDataResults", v)
	}
	for _, name := range []string{
		"NewMemory", "NewAllocator", "NewSealed", "NewSealer", "NewSoftwareProvider", "NewSecretMemory",
	} {
		if !slices.Contains(shape.functions, name) {
			t.Errorf("the scan did not see %s", name)
		}
	}
	for _, name := range plainDataResults {
		decls := shape.types[name]
		if len(decls) == 0 {
			t.Errorf("plainDataResults lists %s, which the package does not declare", name)
		}
		for _, decl := range decls {
			if _, ok := decl.(*ast.StructType); !ok {
				t.Errorf("plainDataResults lists %s, which is declared as %s, not a struct", name, types.ExprString(decl))
			}
		}
	}
}

// TestPublicSurface_ShapeCheckRefuses pins what scanSurface refuses and accepts.
func TestPublicSurface_ShapeCheckRefuses(t *testing.T) {
	const decls = `
type region struct{}
type Exported struct{}
type Iface interface{ M() }
type Option func(*region)
`
	for _, tc := range []struct {
		name       string
		constraint string
		source     string
		want       string // the refused type; empty when accepted
	}{
		{name: "pointer to an unexported struct", source: "func New() *region { return nil }", want: "*region"},
		{name: "unexported struct", source: "func New() region { return region{} }", want: "region"},
		{name: "pointer to an exported struct", source: "func New() *Exported { return nil }", want: "*Exported"},
		{name: "exported struct not listed", source: "func New() Exported { return Exported{} }", want: "Exported"},
		{name: "slice of pointers", source: "func New() []*Exported { return nil }", want: "[]*Exported"},
		{name: "anonymous struct", source: "func New() struct{ N int } { return struct{ N int }{} }", want: "struct{N int}"},
		{name: "second result", source: "func New() (Iface, *region) { return nil, nil }", want: "*region"},
		{name: "another platform's file", constraint: "//go:build windows\n\n", source: "func New() *region { return nil }", want: "*region"},
		{name: "another package's type", source: "func New() os.FileMode { return 0 }", want: "os.FileMode"},

		{name: "interface", source: "func New() Iface { return nil }"},
		{name: "function type", source: "func New() Option { return nil }"},
		{name: "error", source: "func New() error { return nil }"},
		{name: "interface and error", source: "func New() (Iface, error) { return nil, nil }"},
		{name: "slice of a predeclared type", source: "func New() []string { return nil }"},
		{name: "unexported function", source: "func open() *region { return nil }"},
		{name: "method", source: "func (*region) Self() *region { return nil }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "case.go", tc.constraint+"package p\n"+decls+tc.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			_, violations := scanSurface(fset, []*ast.File{f})
			var want []string
			if tc.want != "" {
				want = []string{"case.go: New returns " + tc.want}
			}
			if !slices.Equal(violations, want) {
				t.Errorf("violations = %q, want %q", strings.Join(violations, "; "), want)
			}
		})
	}
}
