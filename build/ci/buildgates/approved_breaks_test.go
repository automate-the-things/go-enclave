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
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

// The list of approved breaks: each entry names one incompatible change that
// the project owner approved under the security rule. The frozen exported-API
// diff accepts exactly the changes its entries name.
// See docs/public-surface-stability/engineering.md.

// approvedBreaksFile is the list, from the repository root.
const approvedBreaksFile = "docs/public-surface-stability/approved-breaks.json"

// sealingEnvelopeSurface is the one surface of the list that is no module.
const sealingEnvelopeSurface = "sealing envelope"

// approvedBreak is one entry of the list.
type approvedBreak struct {
	surface     string // a module path, or sealingEnvelopeSurface
	change      string // what the guard prints for the change, without the version compared with
	release     string // the release that ships the break
	reason      string
	replacement string // what to use instead
	approval    string // the reference of the approval
}

// approvedBreaks is the list. An entry moves from breaks to released in the
// commit that prepares its release.
type approvedBreaks struct {
	breaks, released []approvedBreak
}

// parseApprovedBreaks reads the list and refuses a part or a field that is
// missing, empty, repeated or unknown, a release that is not a full version, and a
// surface that is not in surfaces. It decodes into maps, because encoding/json
// matches the fields of a struct without regard to case.
func parseApprovedBreaks(src []byte, surfaces []string) (approvedBreaks, error) {
	var list approvedBreaks
	var parts map[string][]map[string]string
	if err := json.Unmarshal(src, &parts); err != nil {
		return list, err
	}
	if err := refuseRepeatedKeys(json.NewDecoder(bytes.NewReader(src)), ""); err != nil {
		return list, err
	}
	var errs []error
	for _, name := range []string{"breaks", "released"} {
		into := &list.breaks
		if name == "released" {
			into = &list.released
		}
		part := parts[name]
		delete(parts, name)
		if part == nil {
			errs = append(errs, fmt.Errorf("no part %q", name))
		}
		for i, fields := range part {
			entry, err := parseApprovedBreak(fields, surfaces)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s[%d]: %w", name, i, err))
			}
			*into = append(*into, entry)
		}
	}
	for name := range parts {
		errs = append(errs, fmt.Errorf("unknown part %q", name))
	}
	if len(errs) > 0 {
		return approvedBreaks{}, errors.Join(errs...)
	}
	return list, nil
}

// refuseRepeatedKeys reads one value from dec and refuses an object in it that
// names a key twice, of which json.Unmarshal keeps the last value only. It
// compares decoded keys, so an escaped spelling is the same key. path is where
// the value is, as in breaks[1], and empty for the whole input.
func refuseRepeatedKeys(dec *json.Decoder, path string) error {
	start, err := dec.Token()
	if err != nil {
		return err
	}
	switch start {
	case json.Delim('{'):
		seen := map[json.Token]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			if seen[key] {
				if path == "" {
					return fmt.Errorf("repeated key %q", key)
				}
				return fmt.Errorf("%s: repeated key %q", path, key)
			}
			seen[key] = true
			if err := refuseRepeatedKeys(dec, fmt.Sprintf("%s%s", path, key)); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for i := 0; dec.More(); i++ {
			if err := refuseRepeatedKeys(dec, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token() // the closing delimiter
	return err
}

func parseApprovedBreak(fields map[string]string, surfaces []string) (approvedBreak, error) {
	var e approvedBreak
	known := map[string]*string{
		"surface": &e.surface, "change": &e.change, "release": &e.release,
		"reason": &e.reason, "replacement": &e.replacement, "approval": &e.approval,
	}
	for _, name := range slices.Sorted(maps.Keys(known)) {
		if strings.TrimSpace(fields[name]) == "" {
			return e, fmt.Errorf("field %q is missing or empty", name)
		}
		*known[name] = fields[name]
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if known[name] == nil {
			return e, fmt.Errorf("unknown field %q", name)
		}
	}
	if semver.Canonical(e.release) != e.release {
		return e, fmt.Errorf("release %q: want a version vX.Y.Z[-pre]", e.release)
	}
	if !slices.Contains(surfaces, e.surface) {
		return e, fmt.Errorf("surface %q: want one of %q", e.surface, surfaces)
	}
	return e, nil
}

// readBy returns the entries the diff of modPath against the release prev
// reads: every one of breaks, and one of released while prev is older than its
// release, because the difference stays until then.
func (l approvedBreaks) readBy(modPath, prev string) []approvedBreak {
	var out []approvedBreak
	for _, e := range l.breaks {
		if e.surface == modPath {
			out = append(out, e)
		}
	}
	for _, e := range l.released {
		if e.surface == modPath && semver.Compare(e.release, prev) > 0 {
			out = append(out, e)
		}
	}
	return out
}

// treeApprovedBreaks reads the list of the tree at root. A surface is a module
// of that tree or the sealing envelope.
func treeApprovedBreaks(t *testing.T, root string) approvedBreaks {
	t.Helper()
	surfaces := []string{sealingEnvelopeSurface}
	for _, dir := range surfaceModuleDirs(t, root) {
		modPath, err := goModPath(dir)
		if err != nil {
			t.Fatal(err)
		}
		surfaces = append(surfaces, modPath)
	}
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(approvedBreaksFile)))
	if err != nil {
		t.Fatal(err)
	}
	list, err := parseApprovedBreaks(src, surfaces)
	if err != nil {
		t.Fatalf("%s: %v", approvedBreaksFile, err)
	}
	return list
}

// testSurface is the module writeSurfaceModule writes.
const testSurface = "example.com/surface"

// approve returns an entry for v1.0.1 that names change on surface.
func approve(surface, change string) approvedBreak {
	return approvedBreak{surface: surface, change: change, release: "v1.0.1", reason: "r", replacement: "p", approval: "a"}
}

// wantSurfaceErrors runs the diff and requires the given number of failures.
func wantSurfaceErrors(t *testing.T, want int, frozen bool, src surfaceSource, dir string, list approvedBreaks) []string {
	t.Helper()
	r := &surfaceRecorder{TB: t}
	checkSurfaceModule(r, frozen, src, dir, list)
	if r.errors != want {
		t.Errorf("frozen=%v: %d error(s), want %d: %q", frozen, r.errors, want, r.logs)
	}
	return r.logs
}

func TestApprovedBreaks_AcceptsItsChange(t *testing.T) {
	old := fixedRelease(writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n"))
	removed := writeSurfaceModule(t, "func B() {}\n")
	list := approvedBreaks{breaks: []approvedBreak{approve(testSurface, "A: removed")}}

	logs := wantSurfaceErrors(t, 1, true, old, removed, approvedBreaks{})
	if !containsLog(logs, "incompatible: A: removed") {
		t.Errorf("the removal was not reported: %q", logs)
	}
	logs = wantSurfaceErrors(t, 0, true, old, removed, list)
	if !containsLog(logs, "approved break: A: removed") {
		t.Errorf("the accepted removal was not reported: %q", logs)
	}
	logs = wantSurfaceErrors(t, 0, false, old, removed, list)
	if !containsLog(logs, "reported only") || !containsLog(logs, "incompatible: A: removed") {
		t.Errorf("unfrozen, the removal was not reported as before: %q", logs)
	}
}

func TestApprovedBreaks_AcceptsNoOtherChange(t *testing.T) {
	old := fixedRelease(writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n\nfunc C() {}\n"))
	oneRemoved := writeSurfaceModule(t, "func B() {}\n\nfunc C() {}\n")
	twoRemoved := writeSurfaceModule(t, "func C() {}\n")
	for _, tc := range []struct {
		name   string
		dir    string
		entry  approvedBreak
		errors int
		want   string
	}{
		// The change and the entry that matches nothing both fail.
		{"another change", oneRemoved, approve(testSurface, "B: removed"), 2, "incompatible: A: removed"},
		{"part of the text", oneRemoved, approve(testSurface, "A"), 2, "incompatible: A: removed"},
		{"a second change", twoRemoved, approve(testSurface, "A: removed"), 1, "incompatible: B: removed"},
		{"another module", oneRemoved, approve(testSurface+"/other", "A: removed"), 1, "incompatible: A: removed"},
		{"the sealing envelope", oneRemoved, approve(sealingEnvelopeSurface, "A: removed"), 1, "incompatible: A: removed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := wantSurfaceErrors(t, tc.errors, true, old, tc.dir, approvedBreaks{breaks: []approvedBreak{tc.entry}})
			if !containsLog(logs, tc.want) {
				t.Errorf("no report says %q: %q", tc.want, logs)
			}
		})
	}

	// The same change in each of three packages of one module.
	write := func(src string) string {
		dir := writeSurfaceModule(t, src)
		for _, pkg := range []string{"one", "two"} {
			if err := os.Mkdir(filepath.Join(dir, pkg), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, pkg, pkg+".go"), []byte("package "+pkg+"\n\n"+src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	oldPackages := fixedRelease(write("func A() {}\n\nfunc B() {}\n"))
	newPackages := write("func B() {}\n")
	changes := []string{"A: removed", "./one.A: removed", "./two.A: removed"}
	for _, approved := range changes {
		t.Run("another package/"+approved, func(t *testing.T) {
			list := approvedBreaks{breaks: []approvedBreak{approve(testSurface, approved)}}
			logs := wantSurfaceErrors(t, len(changes)-1, true, oldPackages, newPackages, list)
			for _, change := range changes {
				want := "incompatible: " + change
				if change == approved {
					want = "approved break: " + change
				}
				if !containsLog(logs, want) {
					t.Errorf("no report says %q: %q", want, logs)
				}
			}
		})
	}
}

func TestApprovedBreaks_EntryWithoutADifferenceFails(t *testing.T) {
	old := fixedRelease(writeSurfaceModule(t, "func A() {}\n"))
	same := writeSurfaceModule(t, "func A() {}\n")
	added := writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n")
	for _, tc := range []struct {
		name   string
		dir    string
		frozen bool
		entry  approvedBreak
		errors int
	}{
		{"no change", same, true, approve(testSurface, "A: removed"), 1},
		{"a compatible change", added, true, approve(testSurface, "B: added"), 1},
		{"unfrozen", same, false, approve(testSurface, "A: removed"), 0},
		{"an entry for another module", same, true, approve(testSurface+"/other", "A: removed"), 0},
		{"an entry for the sealing envelope", same, true, approve(sealingEnvelopeSurface, "v1.0.0"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := wantSurfaceErrors(t, tc.errors, tc.frozen, old, tc.dir, approvedBreaks{breaks: []approvedBreak{tc.entry}})
			if tc.errors > 0 && !containsLog(logs, "matches no incompatible change") {
				t.Errorf("the failure does not name its cause: %q", logs)
			}
		})
	}
}

func TestApprovedBreaks_ReleasedEntryHoldsUntilItsReleaseIsCompared(t *testing.T) {
	with := writeSurfaceModule(t, "func A() {}\n\nfunc B() {}\n")
	without := writeSurfaceModule(t, "func B() {}\n")
	against := func(version, dir string) surfaceSource {
		src := fixedRelease(dir)
		src.previous = func(string) (string, error) { return version, nil }
		return src
	}
	list := approvedBreaks{released: []approvedBreak{approve(testSurface, "A: removed")}}

	// The release before the entry's own: the difference is still there.
	wantSurfaceErrors(t, 0, true, against("v1.0.0", with), without, list)
	wantSurfaceErrors(t, 1, true, against("v1.0.0", with), with, list)
	// The entry's release: the difference is gone and the entry is not read.
	wantSurfaceErrors(t, 0, true, against("v1.0.1", without), without, list)
	// From then on the entry accepts nothing, so a second removal fails.
	wantSurfaceErrors(t, 1, true, against("v1.0.1", with), without, list)
	wantSurfaceErrors(t, 1, true, against("v1.1.0", with), without, list)
}

func TestApprovedBreaks_MissingFieldFails(t *testing.T) {
	surfaces := []string{sealingEnvelopeSurface, testSurface}
	entry := func(edit func(map[string]string)) map[string]string {
		e := map[string]string{
			"surface": testSurface, "change": "A: removed", "release": "v1.0.1",
			"reason": "r", "replacement": "p", "approval": "a",
		}
		edit(e)
		return e
	}
	parse := func(t *testing.T, list any) (approvedBreaks, error) {
		t.Helper()
		src, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		return parseApprovedBreaks(src, surfaces)
	}
	type parts = map[string][]map[string]string
	none := []map[string]string{}

	for _, surface := range surfaces {
		e := entry(func(e map[string]string) { e["surface"] = surface })
		list, err := parse(t, parts{"breaks": {e}, "released": {e}})
		want := approve(surface, "A: removed")
		if err != nil || !slices.Equal(list.breaks, []approvedBreak{want}) || !slices.Equal(list.released, list.breaks) {
			t.Errorf("a complete entry for %q: %+v, %v", surface, list, err)
		}
	}

	type refusal struct {
		name string
		edit func(map[string]string)
		want string
	}
	set := func(field, value string) func(map[string]string) {
		return func(e map[string]string) { e[field] = value }
	}
	refusals := []refusal{
		{"unknown field", set("note", "x"), `unknown field "note"`},
		{"a field in another case", set("Change", "x"), `unknown field "Change"`},
		{"release without a patch", set("release", "v1.0"), `release "v1.0"`},
		{"release without the v", set("release", "1.0.1"), `release "1.0.1"`},
		{"misspelled surface", set("surface", testSurface+"s"), `surface "` + testSurface + `s"`},
	}
	for field := range entry(func(map[string]string) {}) {
		want := fmt.Sprintf("field %q is missing or empty", field)
		refusals = append(refusals,
			refusal{field + " missing", func(e map[string]string) { delete(e, field) }, want},
			refusal{field + " empty", set(field, ""), want},
			refusal{field + " blank", set(field, " \n"), want})
	}
	for _, tc := range refusals {
		for _, part := range []string{"breaks", "released"} {
			t.Run(tc.name+"/"+part, func(t *testing.T) {
				list := parts{"breaks": none, "released": none}
				list[part] = []map[string]string{entry(func(map[string]string) {}), entry(tc.edit)}
				_, err := parse(t, list)
				if err == nil || !strings.Contains(err.Error(), part+"[1]: "+tc.want) {
					t.Errorf("error %v, want one that says %q", err, part+"[1]: "+tc.want)
				}
			})
		}
	}

	// repeated returns a list whose second entry is complete and then has field.
	repeated := func(field string) string {
		e := `{"surface": "` + testSurface + `", "change": "A: removed", "release": "v1.0.1", "reason": "r", "replacement": "p", "approval": "a"`
		return `{"breaks": [` + e + `}, ` + e + `, ` + field + `}], "released": []}`
	}
	for name, tc := range map[string]struct{ src, want string }{
		"no released":    {`{"breaks": []}`, `no part "released"`},
		"no breaks":      {`{"released": []}`, `no part "breaks"`},
		"null part":      {`{"breaks": null, "released": []}`, `no part "breaks"`},
		"unknown part":   {`{"breaks": [], "released": [], "planned": []}`, `unknown part "planned"`},
		"null entry":     {`{"breaks": [null], "released": []}`, "breaks[0]: "},
		"not a string":   {`{"breaks": [{"surface": 1}], "released": []}`, "cannot unmarshal"},
		"empty file":     {"", "unexpected end"},
		"a second value": {`{"breaks": [], "released": []} {}`, "after top-level value"},

		"repeated part":             {`{"breaks": [{"surface": "s"}], "released": [], "breaks": []}`, `repeated key "breaks"`},
		"repeated part, escaped":    {`{"breaks": [], "released": [], "\u0072eleased": []}`, `repeated key "released"`},
		"repeated field":            {repeated(`"change": "B: removed"`), `breaks[1]: repeated key "change"`},
		"repeated field, escaped":   {repeated(`"\u0063hange": "B: removed"`), `breaks[1]: repeated key "change"`},
		"repeated field, same text": {repeated(`"change": "A: removed"`), `breaks[1]: repeated key "change"`},
	} {
		if _, err := parseApprovedBreaks([]byte(tc.src), surfaces); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one that says %q", name, err, tc.want)
		}
	}
}

// TestApprovedBreaks_ListOfTheTreeIsValid reads the tree's own list offline and
// unfrozen, so a faulty entry fails before the frozen diff reads it.
func TestApprovedBreaks_ListOfTheTreeIsValid(t *testing.T) {
	treeApprovedBreaks(t, repoRoot(t))
}
