// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package buildgates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests for scripts/approved-breaks.sh: release.sh runs it to move the
// approved breaks of a release and to write them into its notes, and
// release-check-tag.sh to refuse a version whose entries have not moved.

// noApprovedBreaks is the list with no entry, in the form the tree keeps.
const noApprovedBreaks = "{\n  \"breaks\": [],\n  \"released\": []\n}\n"

// breaksSpec is a docs/SPEC.md with the two features a break can name.
const breaksSpec = "# Spec\n\n## Features\n\n| Feature | Status |\n|---|---|\n" +
	"| public-surface-stability | shipped |\n| sealing | shipped |\n"

// breaksChangelog has an entry under [Unreleased] and an older release.
const breaksChangelog = "# Changelog\n\n## [Unreleased]\n\n### Fixed\n\n- **sealing**: a fix.\n\n" +
	"## [v1.4.0] - 2026-02-01\n\n### Added\n\n- **sealing**: a thing.\n"

// breaksList writes the list as the tree keeps it: two parts, two-space
// indentation and a final newline.
func breaksList(t *testing.T, breaks, released []approvedBreak) string {
	t.Helper()
	// A struct fixes the order of the fields, which a map would sort.
	type entry struct {
		Surface     string `json:"surface"`
		Change      string `json:"change"`
		Release     string `json:"release"`
		Reason      string `json:"reason"`
		Replacement string `json:"replacement"`
		Approval    string `json:"approval"`
	}
	list := struct {
		Breaks   []entry `json:"breaks"`
		Released []entry `json:"released"`
	}{[]entry{}, []entry{}}
	for _, e := range breaks {
		list.Breaks = append(list.Breaks, entry{e.surface, e.change, e.release, e.reason, e.replacement, e.approval})
	}
	for _, e := range released {
		list.Released = append(list.Released, entry{e.surface, e.change, e.release, e.reason, e.replacement, e.approval})
	}
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(list); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// breakOf is an approved break of release on surface.
func breakOf(surface, change, release string) approvedBreak {
	return approvedBreak{
		surface: surface, change: change, release: release,
		reason: "it leaks a key", replacement: "`B`", approval: "a",
	}
}

// breaksTree is a tree scripts/approved-breaks.sh runs in.
func breaksTree(t *testing.T, list string) string {
	t.Helper()
	return writeTree(t, map[string]string{
		"CHANGELOG.md": breaksChangelog, "docs/SPEC.md": breaksSpec, approvedBreaksFile: list,
	})
}

// breaksState is the two files the script writes.
func breaksState(t *testing.T, dir string) (list, changelog string) {
	t.Helper()
	return readFile(t, filepath.Join(dir, filepath.FromSlash(approvedBreaksFile))), readFile(t, filepath.Join(dir, "CHANGELOG.md"))
}

func TestScriptsApprovedBreaks_ReleaseMovesItsEntries(t *testing.T) {
	const release = "v1.5.0-alpha"
	first, second := breakOf(testSurface, "A: removed", release), breakOf(sealingEnvelopeSurface, "v1.0.0", release)
	// Neither a later release, nor the plain release, nor a longer version moves.
	later, plain, longer := breakOf(testSurface, "B: removed", "v1.6.0"), breakOf(testSurface, "C: removed", "v1.5.0"), breakOf(testSurface, "D: removed", "v1.5.0-alpha.1")
	old := breakOf(testSurface, "Old: removed", "v1.4.0-alpha")
	before := breaksList(t, []approvedBreak{later, first, plain, second, longer}, []approvedBreak{old})
	after := breaksList(t, []approvedBreak{later, plain, longer}, []approvedBreak{old, first, second})

	breaksRepo := func(t *testing.T, list string) *releaseRepo {
		t.Helper()
		r := newReleaseRepo(t)
		r.write(map[string]string{
			approvedBreaksFile: list, "docs/SPEC.md": breaksSpec,
			"docs/README.md": upgradingReadme("### Unreleased (from v1.4)"),
		})
		r.landOnMain("a list")
		return r
	}

	t.Run("the release commit moves them", func(t *testing.T) {
		r := breaksRepo(t, before)
		if out, ok := r.run("alpha", release); !ok {
			t.Fatalf("refused:\n%s", out)
		}
		branch := "refs/heads/release/" + release
		if got := r.git(r.bare, "show", branch+":"+approvedBreaksFile) + "\n"; got != after {
			t.Errorf("the list of the release commit:\n%s\nwant:\n%s", got, after)
		}
		if got := r.git(r.dir, "show", "main:"+approvedBreaksFile) + "\n"; got != before {
			t.Errorf("main's list changed:\n%s", got)
		}
		notes := r.git(r.bare, "show", branch+":CHANGELOG.md")
		if n := strings.Count(notes, "- **BREAKING** "); n != 2 {
			t.Errorf("%d breaking entries, want 2:\n%s", n, notes)
		}
	})
	t.Run("a release with no entry changes nothing", func(t *testing.T) {
		list := breaksList(t, []approvedBreak{later, plain, longer}, []approvedBreak{old})
		dir := breaksTree(t, list)
		if out, ok := runScript(t, dir, nil, "approved-breaks.sh", release); !ok {
			t.Fatalf("refused:\n%s", out)
		}
		if gotList, gotLog := breaksState(t, dir); gotList != list || gotLog != breaksChangelog {
			t.Errorf("a file changed:\n%s\n%s", gotList, gotLog)
		}
		r := breaksRepo(t, list)
		if out, ok := r.run("alpha", release); !ok {
			t.Fatalf("release.sh refused:\n%s", out)
		}
		branch := "refs/heads/release/" + release
		if got := r.git(r.bare, "diff", "--name-only", "main", branch, "--", approvedBreaksFile); got != "" {
			t.Errorf("the release commit changes %s", got)
		}
		if got := r.git(r.bare, "show", branch+":CHANGELOG.md"); strings.Contains(got, "BREAKING") {
			t.Errorf("the notes name a break:\n%s", got)
		}
	})
	t.Run("a second run changes nothing", func(t *testing.T) {
		dir := breaksTree(t, before)
		var list, changelog string
		for i := range 2 {
			if out, ok := runScript(t, dir, nil, "approved-breaks.sh", release); !ok {
				t.Fatalf("run %d refused:\n%s", i, out)
			}
			gotList, gotLog := breaksState(t, dir)
			if i > 0 && (gotList != list || gotLog != changelog) {
				t.Errorf("the second run changed a file:\n%s\n%s", gotList, gotLog)
			}
			list, changelog = gotList, gotLog
		}
		if list != after {
			t.Errorf("the list:\n%s\nwant:\n%s", list, after)
		}
	})
	t.Run("a changelog that cannot be folded leaves the tree clean", func(t *testing.T) {
		r := breaksRepo(t, before)
		r.write(map[string]string{"CHANGELOG.md": strings.Replace(breaksChangelog, "### Fixed\n", "stray\n", 1)})
		r.landOnMain("a stray line")
		state := r.state()
		out, ok := r.run("alpha", release)
		if ok || !strings.Contains(out, "text outside a ### subsection") {
			t.Fatalf("ok=%v, want the assembly's refusal:\n%s", ok, out)
		}
		if got := r.git(r.dir, "status", "--porcelain"); got != "" || r.state() != state {
			t.Errorf("the refused release changed the tree: %q", got)
		}
	})

	valid := breaksList(t, []approvedBreak{first}, nil)
	for _, tc := range []struct{ name, list, want string }{
		{"no list", "", "not found"},
		{"an empty list", "\n", "one JSON object"},
		{"not JSON", "{", "not valid JSON"},
		{"two documents", valid + valid, "one JSON object"},
		{"an array", "[]\n", "one JSON object"},
		{"a missing part", `{"breaks": []}`, `part "released"`},
		{"an unknown part", `{"breaks": [], "released": [], "others": []}`, `unknown part "others"`},
		{"an entry that is no object", `{"breaks": ["x"], "released": []}`, "breaks[0]: not an object"},
		{"a missing field", strings.Replace(valid, `"reason"`, `"cause"`, 1), `breaks[0]: field "reason"`},
		{"an unknown field", strings.Replace(valid, `"approval": "a"`, `"approval": "a", "x": "y"`, 1), `breaks[0]: unknown field "x"`},
		{"a blank field", strings.Replace(valid, `"approval": "a"`, `"approval": " \n"`, 1), `breaks[0]: field "approval"`},
		{"a field that is no string", strings.Replace(valid, `"approval": "a"`, `"approval": 1`, 1), `breaks[0]: field "approval"`},
		{"a release that is no version", strings.Replace(valid, release, "v1.5", 1), `breaks[0]: release "v1.5"`},
		{"a release with a second line", strings.Replace(valid, release, release+`\n`, 1), `breaks[0]: release`},
		{"a fault in the released part", breaksList(t, []approvedBreak{first}, []approvedBreak{{surface: "s"}}), `released[0]: field "change"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"CHANGELOG.md": breaksChangelog, "docs/SPEC.md": breaksSpec}
			if tc.list != "" {
				files[approvedBreaksFile] = tc.list
			}
			dir := writeTree(t, files)
			for _, args := range [][]string{{release}, {"--check", release}} {
				out, ok := runScript(t, dir, nil, "approved-breaks.sh", args...)
				if ok || !strings.Contains(out, tc.want) {
					t.Errorf("%v: ok=%v, want a refusal that says %q:\n%s", args, ok, tc.want, out)
				}
			}
			if got := readFile(t, filepath.Join(dir, "CHANGELOG.md")); got != breaksChangelog {
				t.Errorf("the refused run changed CHANGELOG.md:\n%s", got)
			}
			if tc.list != "" {
				if got, _ := breaksState(t, dir); got != tc.list {
					t.Errorf("the refused run changed the list:\n%s", got)
				}
			}
		})
	}
}

func TestScriptsApprovedBreaks_NotesNameTheBreakTheReasonAndTheReplacement(t *testing.T) {
	const see = "; see [Upgrading](docs/README.md#upgrading)."
	for _, tc := range []struct {
		name string
		e    approvedBreak
		want string
	}{
		{"a module", approvedBreak{surface: testSurface, change: "./p.(*T).M: removed", reason: "M leaks a key.", replacement: "Use `T.N`."},
			"- **BREAKING** public-surface-stability: `./p.(*T).M: removed` in " + testSurface + "; reason: M leaks a key; use instead: Use `T.N`" + see},
		{"the sealing envelope", approvedBreak{surface: sealingEnvelopeSurface, change: "v1.0.0", reason: "the key is weak", replacement: "seal again"},
			"- **BREAKING** sealing: the blobs of release `v1.0.0` no longer open; reason: the key is weak; use instead: seal again" + see},
		{"two sentences", approvedBreak{surface: testSurface, change: "A: removed", reason: "It leaks. Nothing else fixes it.", replacement: "b..."},
			"- **BREAKING** public-surface-stability: `A: removed` in " + testSurface + "; reason: It leaks. Nothing else fixes it; use instead: b..." + see},
		{"white space", approvedBreak{surface: testSurface, change: "A: removed", reason: " one\n## two\r\n\tthree ", replacement: "b"},
			"- **BREAKING** public-surface-stability: `A: removed` in " + testSurface + "; reason: one ## two three; use instead: b" + see},
		{"shell, jq, awk and sed characters", approvedBreak{surface: testSurface, change: `A: $(id) "x" \(1) \n & %s 'y'`, reason: `a\b $HOME & | \1 "é"`, replacement: "- **x**: y #"},
			"- **BREAKING** public-surface-stability: `" + `A: $(id) "x" \(1) \n & %s 'y'` + "` in " + testSurface + `; reason: a\b $HOME & | \1 "é"; use instead: - **x**: y #` + see},
		{"backticks in the change", approvedBreak{surface: testSurface, change: "A: changed from struct{X int `json:\"x\"`} to ``", reason: "r", replacement: "b"},
			"- **BREAKING** public-surface-stability: ``` A: changed from struct{X int `json:\"x\"`} to `` ``` in " + testSurface + "; reason: r; use instead: b" + see},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.e.release, tc.e.approval = "v1.5.0", "a"
			dir := breaksTree(t, breaksList(t, []approvedBreak{tc.e}, nil))
			if out, ok := runScript(t, dir, nil, "approved-breaks.sh", "v1.5.0"); !ok {
				t.Fatalf("refused:\n%s", out)
			}
			if out, ok := runScript(t, dir, nil, "changelog-assemble.sh", "--check"); !ok {
				t.Errorf("the changelog breaks the entry form:\n%s", out)
			}
			if out, ok := runScript(t, dir, nil, "changelog-assemble.sh", "v1.5.0", "2026-03-01"); !ok {
				t.Fatalf("the assembly refused:\n%s", out)
			}
			notes, ok := runScript(t, dir, nil, "release-notes.sh", "v1.5.0")
			if want := "### Fixed\n\n- **sealing**: a fix.\n\n### Changed\n\n" + tc.want + "\n"; !ok || notes != want {
				t.Errorf("the notes:\n%s\nwant:\n%s", notes, want)
			}
		})
	}

	t.Run("an entry that fits no changelog entry is named", func(t *testing.T) {
		good := breakOf(testSurface, "A: removed", "v1.5.0")
		for _, tc := range []struct{ name, reason, want string }{
			{"three sentences", "One. Two. Three.", "at most two sentences"},
			{"a control character", "a\x00b", "control character"},
		} {
			bad := breakOf(testSurface, "Bad: removed", "v1.5.0")
			bad.reason = tc.reason
			list := breaksList(t, []approvedBreak{good, bad}, nil)
			dir := breaksTree(t, list)
			out, ok := runScript(t, dir, nil, "approved-breaks.sh", "v1.5.0")
			if ok || !strings.Contains(out, `breaks[1] ("`+testSurface+`", "Bad: removed")`) || !strings.Contains(out, tc.want) {
				t.Errorf("%s: ok=%v, want a refusal that names the entry and says %q:\n%s", tc.name, ok, tc.want, out)
			}
			if gotList, gotLog := breaksState(t, dir); gotList != list || gotLog != breaksChangelog {
				t.Errorf("%s: the refused run changed a file:\n%s\n%s", tc.name, gotList, gotLog)
			}
		}
	})
	t.Run("a changelog with no Unreleased heading", func(t *testing.T) {
		list := breaksList(t, []approvedBreak{breakOf(testSurface, "A: removed", "v1.5.0")}, nil)
		dir := breaksTree(t, list)
		changelog := strings.Replace(breaksChangelog, "## [Unreleased]\n", "", 1)
		if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelog), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, ok := runScript(t, dir, nil, "approved-breaks.sh", "v1.5.0"); ok || !strings.Contains(out, "no ## [Unreleased] heading") {
			t.Errorf("ok=%v, want a refusal:\n%s", ok, out)
		}
		if gotList, gotLog := breaksState(t, dir); gotList != list || gotLog != changelog {
			t.Errorf("the refused run changed a file:\n%s\n%s", gotList, gotLog)
		}
	})
	// The plain release folds the sections of its prereleases, so its notes
	// name what the alpha and the candidate shipped and what it adds itself.
	t.Run("a plain release names the breaks of its prereleases", func(t *testing.T) {
		r := newReleaseRepo(t)
		r.write(map[string]string{
			approvedBreaksFile: breaksList(t, []approvedBreak{
				breakOf(testSurface, "Plain: removed", "v1.5.0"), breakOf(testSurface, "Alpha: removed", "v1.5.0-alpha"),
				breakOf(testSurface, "Candidate: removed", "v1.5.0-rc.1"),
			}, nil),
			"docs/SPEC.md": breaksSpec, "docs/README.md": upgradingReadme("### Unreleased (from v1.4)"),
		})
		r.landOnMain("a list")
		r.cut("alpha", "v1.5.0-alpha")
		r.recordGoldenBlobs("v1.5.0-alpha")
		// A candidate matches upgrade steps under its own version only.
		readme := upgradingReadme("### Unreleased (from v1.5.0-alpha)") + "\n### v1.5.0-alpha (from v1.4)\n\nThe steps.\n"
		r.write(map[string]string{"docs/README.md": readme})
		r.landOnMain("the candidate's steps")
		r.cut("candidate", "v1.5.0-rc.1")
		r.recordGoldenBlobs("v1.5.0-rc.1")
		r.cut("release", "v1.5.0")
		notes, ok := runScript(t, r.dir, nil, "release-notes.sh", "v1.5.0")
		if !ok {
			t.Fatalf("no notes:\n%s", notes)
		}
		for _, name := range []string{"Plain", "Alpha", "Candidate"} {
			want := "- **BREAKING** public-surface-stability: `" + name + ": removed` in " + testSurface + "; reason: it leaks a key; use instead: `B`" + see
			if strings.Count(notes, want) != 1 {
				t.Errorf("the notes do not hold once: %s\n%s", want, notes)
			}
		}
	})
}

// An entry of a release that was never cut would ship in a later one without
// its notes, so both modes refuse it, by SemVer precedence.
func TestScriptsApprovedBreaks_RefusesAnEntryOfAnEarlierRelease(t *testing.T) {
	for _, tc := range []struct {
		name, version, entry string
		stale                bool
	}{
		{"an older prerelease", "v0.15.0", "v0.14.0-alpha", true},
		{"an older prerelease of the plain release", "v0.14.0", "v0.14.0-alpha", true},
		{"an older prerelease of the same version", "v0.14.0-rc.1", "v0.14.0-alpha", true},
		{"an older candidate, by number", "v0.14.0-rc.10", "v0.14.0-rc.9", true},
		{"an older plain release, by number", "v0.10.0-alpha", "v0.9.0", true},
		{"the version being cut", "v0.14.0-rc.1", "v0.14.0-rc.1", false},
		{"a later candidate, by number", "v0.14.0-rc.9", "v0.14.0-rc.10", false},
		{"the plain release of a prerelease", "v0.14.0-alpha", "v0.14.0", false},
		{"a later version, by number", "v0.9.0", "v0.10.0-alpha", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			later := breakOf(testSurface, "Later: removed", "v1.0.0")
			list := breaksList(t, []approvedBreak{later, breakOf(testSurface, "A: removed", tc.entry)}, nil)
			dir := breaksTree(t, list)
			if tc.stale {
				for _, args := range [][]string{{"--check", tc.version}, {tc.version}} {
					out, ok := runScript(t, dir, nil, "approved-breaks.sh", args...)
					name := `breaks[1] ("` + testSurface + `", "A: removed"): release ` + tc.entry + "\n"
					if ok || !strings.Contains(out, name) || !strings.Contains(out, "to "+tc.version) || strings.Contains(out, "Later") {
						t.Errorf("%v: ok=%v, want a refusal that names only that entry, its release and %s:\n%s", args, ok, tc.version, out)
					}
				}
				if gotList, gotLog := breaksState(t, dir); gotList != list || gotLog != breaksChangelog {
					t.Errorf("a refused run changed a file:\n%s\n%s", gotList, gotLog)
				}
				return
			}
			// The release moves an entry of its own version; the check then
			// passes with it in released, and with a later entry in breaks.
			for _, args := range [][]string{{tc.version}, {"--check", tc.version}} {
				if out, ok := runScript(t, dir, nil, "approved-breaks.sh", args...); !ok {
					t.Errorf("%v: refused:\n%s", args, out)
				}
			}
		})
	}
}

func TestScriptsApprovedBreaks_TagRefusedWithAnEntryNotMoved(t *testing.T) {
	const tag, version = "v1.4.0-alpha", "1.4.0-alpha\n"
	held := breakOf(testSurface, "A: removed", tag)
	for _, tc := range []struct{ name, list, wantMsg string }{
		{"not moved", breaksList(t, []approvedBreak{breakOf(testSurface, "B: removed", "v1.4.0"), held}, nil), `breaks[1] ("` + testSurface + `", "A: removed")`},
		{"moved", breaksList(t, nil, []approvedBreak{held}), ""},
		{"another release's", breaksList(t, []approvedBreak{breakOf(testSurface, "B: removed", "v1.4.0")}, nil), ""},
		{"a list that is not valid", "{}", `part "breaks"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := checkTagTree(t, version, checkTagChangelog, map[string]string{approvedBreaksFile: tc.list})
			out, ok := runScript(t, dir, nil, "release-check-tag.sh", tag)
			if ok != (tc.wantMsg == "") || !strings.Contains(out, tc.wantMsg) {
				t.Errorf("ok=%v, want the message %q:\n%s", ok, tc.wantMsg, out)
			}
		})
	}
	t.Run("no list", func(t *testing.T) {
		dir := writeTree(t, map[string]string{"VERSION": version, "CHANGELOG.md": checkTagChangelog})
		if out, ok := runScript(t, dir, nil, "release-check-tag.sh", tag); ok || !strings.Contains(out, approvedBreaksFile+" not found") {
			t.Errorf("ok=%v, want a refusal that names the list:\n%s", ok, out)
		}
	})
}
