package buildgates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Upgrading section of docs/README.md is fixed at the cut: release.sh
// stamps its `### Unreleased (from …)` heading with the version in the
// release commit, and release-check-tag.sh refuses a tag that still carries
// that heading, or that ships a **BREAKING** entry with no upgrade steps
// under its own version.

// upgradingReadme is a docs/README.md whose Upgrading section opens with
// pending steps under the given heading. The same heading outside Upgrading
// is prose, not a release section, and is neither stamped nor refused.
func upgradingReadme(heading string) string {
	return "# docs\n\n## Features\n\n### Unreleased (from v0.1)\n\nnot a release section\n\n" +
		"## Upgrading\n\nIntro.\n\n" + heading + "\n\nThe steps.\n\n" +
		"### v0.12.0-alpha (from v0.11)\n\nOlder steps.\n"
}

const upgradingChangelog = `# Changelog

## [Unreleased]

## [v0.13.0-alpha] - 2026-12-04

### Added

- a thing

## [v0.12.0-alpha] - 2026-11-01

### Added

- an older thing
`

var breakingChangelog = strings.Replace(upgradingChangelog, "### Added\n\n- a thing\n",
	"### Changed\n\n- **BREAKING** backends: Register returns an error. See [Upgrading](docs/README.md#upgrading).\n", 1)

func TestScriptsReleaseCheckTagRefusesUnreleasedUpgrading(t *testing.T) {
	for _, tc := range []struct {
		name, readme, wantMsg string
	}{
		{"pending steps under Upgrading", upgradingReadme("### Unreleased (from v0.12)"), "### Unreleased"},
		{"stamped", upgradingReadme("### v0.13.0-alpha (from v0.12)"), ""},
		{"no pending steps", upgradingReadme("### v0.12.1-alpha (from v0.12)"), ""},
		{"a bare heading names the form release.sh stamps", upgradingReadme("### Unreleased"), "'### Unreleased (from <previous version>)'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := checkTagTree(t, "0.13.0-alpha\n", upgradingChangelog, map[string]string{"docs/README.md": tc.readme})
			out, ok := runScript(t, dir, nil, "release-check-tag.sh", "v0.13.0-alpha")
			if tc.wantMsg == "" {
				if !ok {
					t.Fatalf("refused:\n%s", out)
				}
				return
			}
			if ok {
				t.Fatalf("accepted, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, tc.wantMsg) {
				t.Fatalf("refusal does not say %q:\n%s", tc.wantMsg, out)
			}
		})
	}
}

func TestScriptsReleaseCheckTagRequiresUpgradingSectionForBreaking(t *testing.T) {
	olderBreaking := strings.Replace(upgradingChangelog, "### Added\n\n- an older thing\n",
		"### Changed\n\n- **BREAKING** backends: X. See [Upgrading](docs/README.md#upgrading).\n", 1)
	for _, tc := range []struct {
		name, tag, version, changelog string
		readme                        *string
		wantMsg                       string
	}{
		{"steps under the version", "v0.13.0-alpha", "0.13.0-alpha\n", breakingChangelog, readmeText(upgradingReadme("### v0.13.0-alpha (from v0.12)")), ""},
		{"no steps under the version", "v0.13.0-alpha", "0.13.0-alpha\n", breakingChangelog, readmeText(upgradingReadme("### v0.12.1-alpha (from v0.12)")), "### v0.13.0-alpha (from"},
		{"steps under another version", "v0.13.0-alpha", "0.13.0-alpha\n", breakingChangelog, readmeText(upgradingReadme("### v0.13.0-rc.1 (from v0.12)")), "### v0.13.0-alpha (from"},
		{"the heading only outside Upgrading", "v0.13.0-alpha", "0.13.0-alpha\n", breakingChangelog,
			readmeText("# docs\n\n## Features\n\n### v0.13.0-alpha (from v0.12)\n\n## Upgrading\n\nIntro.\n"), "### v0.13.0-alpha (from"},
		{"no docs/README.md", "v0.13.0-alpha", "0.13.0-alpha\n", breakingChangelog, nil, "### v0.13.0-alpha (from"},
		{"breaking only in an older section", "v0.13.0-alpha", "0.13.0-alpha\n", olderBreaking, nil, ""},
		// A plain release folds its prereleases' sections into its own, so the
		// steps a prerelease stamped under its own version count for it.
		{"plain release, steps under a folded prerelease", "v0.13.0", "0.13.0\n", foldedBreaking, readmeText(upgradingReadme("### v0.13.0-alpha (from v0.12)")), ""},
		{"plain release, steps under its own version", "v0.13.0", "0.13.0\n", foldedBreaking, readmeText(upgradingReadme("### v0.13.0 (from v0.12)")), ""},
		{"plain release, steps under another version's prerelease", "v0.13.0", "0.13.0\n", foldedBreaking, readmeText(upgradingReadme("### v0.13.1-alpha (from v0.12)")), "### v0.13.0 (from"},
		{"plain release, no steps", "v0.13.0", "0.13.0\n", foldedBreaking, readmeText(upgradingReadme("### v0.12.1-alpha (from v0.12)")), "### v0.13.0 (from"},
		{"candidate, steps only under its alpha", "v0.13.0-rc.1", "0.13.0-rc.1\n", candidateBreaking, readmeText(upgradingReadme("### v0.13.0-alpha (from v0.12)")), "### v0.13.0-rc.1 (from"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]string{}
			if tc.readme != nil {
				extra["docs/README.md"] = *tc.readme
			}
			dir := checkTagTree(t, tc.version, tc.changelog, extra)
			out, ok := runScript(t, dir, nil, "release-check-tag.sh", tc.tag)
			if tc.wantMsg == "" {
				if !ok {
					t.Fatalf("refused:\n%s", out)
				}
				return
			}
			if ok {
				t.Fatalf("accepted, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, tc.wantMsg) {
				t.Fatalf("refusal does not say %q:\n%s", tc.wantMsg, out)
			}
		})
	}
}

func readmeText(s string) *string { return &s }

// foldedBreaking is breakingChangelog after the plain v0.13.0 release folded
// the v0.13.0-alpha section into its own; candidateBreaking is the same entry
// shipped by a candidate, which folds nothing.
var (
	foldedBreaking    = strings.Replace(breakingChangelog, "## [v0.13.0-alpha]", "## [v0.13.0]", 1)
	candidateBreaking = strings.Replace(breakingChangelog, "## [v0.13.0-alpha]", "## [v0.13.0-rc.1]", 1)
)

// TestScriptsReleaseFoldsPrereleaseUpgradingSteps cuts an alpha that ships a
// **BREAKING** entry, with its steps under `### Unreleased (from …)`, then
// cuts later releases of the same version, each with no breaking entry of
// its own, through the real release.sh, changelog-assemble.sh,
// release-check-tag.sh and release-tag.sh. The plain release folds the
// alpha's entry into its own section; the alpha's stamped heading carries
// its steps.
func TestScriptsReleaseFoldsPrereleaseUpgradingSteps(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later []string // kind:version, cut in order after the alpha
	}{
		{"alpha then release", []string{"release:v0.13.0"}},
		{"alpha then candidate", []string{"candidate:v0.13.0-rc.1"}},
		{"alpha, candidate, release", []string{"candidate:v0.13.0-rc.1", "release:v0.13.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := upgradingReleaseRepo(t, upgradingReadme("### Unreleased (from v0.12)"))
			r.fragment("backends.md", "### Changed\n\n- **BREAKING** backends: Register returns an error. See [Upgrading](docs/README.md#upgrading).\n")
			r.cut("alpha", "v0.13.0-alpha")
			stamped := upgradingReadme("### v0.13.0-alpha (from v0.12)")
			previous := "v0.13.0-alpha"
			for _, kv := range tc.later {
				kind, version, _ := strings.Cut(kv, ":")
				r.fragment("later.md", "### Added\n\n- something after the alpha\n")
				r.recordGoldenBlobs(previous)
				r.cut(kind, version)
				previous = version
				if got := r.git(r.dir, "show", "HEAD:docs/README.md") + "\n"; got != stamped {
					t.Fatalf("%s changed docs/README.md:\n%s", version, got)
				}
			}
			if kind, _, _ := strings.Cut(tc.later[len(tc.later)-1], ":"); kind == "release" {
				if cl := r.git(r.dir, "show", "HEAD:CHANGELOG.md"); strings.Contains(cl, "## [v0.13.0-alpha]") || !strings.Contains(cl, "**BREAKING** backends") {
					t.Fatalf("the release did not fold the alpha's breaking entry:\n%s", cl)
				}
			}
		})
	}
}

// fragment commits a changelog fragment on main and pushes it to dev.
func (r *releaseRepo) fragment(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, "changelog.d", name), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git(r.dir, "add", "-A")
	r.git(r.dir, "commit", "-q", "-m", "changelog: "+name)
	r.git(r.dir, "push", "-q", "dev", "main")
}

// upgradingReleaseRepo is a releaseRepo at v0.12.0-alpha whose main carries
// the given docs/README.md.
func upgradingReleaseRepo(t *testing.T, readme string) *releaseRepo {
	t.Helper()
	r := newReleaseRepo(t)
	for name, body := range map[string]string{
		"VERSION":        "0.12.0-alpha\n",
		"CHANGELOG.md":   "# Changelog\n\n## [Unreleased]\n\n## [v0.12.0-alpha] - 2026-11-01\n\n### Added\n\n- a thing\n",
		"docs/README.md": readme,
	} {
		path := filepath.Join(r.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.git(r.dir, "add", "-A")
	r.git(r.dir, "commit", "-q", "-m", "docs")
	r.git(r.dir, "push", "-q", "dev", "main")
	return r
}

func TestScriptsReleaseStampsUpgradingHeading(t *testing.T) {
	pending := upgradingReadme("### Unreleased (from v0.12)")
	for _, tc := range []struct{ kind, version string }{
		{"alpha", "v0.13.0-alpha"},
		{"candidate", "v0.13.0-rc.1"},
		{"release", "v0.13.0"},
	} {
		t.Run(tc.kind+" "+tc.version, func(t *testing.T) {
			rel := "refs/heads/release/" + tc.version
			want := upgradingReadme("### " + tc.version + " (from v0.12)")

			r := upgradingReleaseRepo(t, pending)
			if out, ok := r.run(tc.kind, tc.version); !ok {
				t.Fatalf("refused:\n%s", out)
			}
			got := r.git(r.dir, "show", rel+":docs/README.md") + "\n"
			if got != want {
				t.Fatalf("docs/README.md on the release commit:\n%s\nwant:\n%s", got, want)
			}
			first := r.git(r.dir, "rev-parse", rel+":docs/README.md")

			// A second run on the stamped result changes no byte.
			again := upgradingReleaseRepo(t, got)
			if out, ok := again.run(tc.kind, tc.version); !ok {
				t.Fatalf("second run refused:\n%s", out)
			}
			if second := again.git(again.dir, "rev-parse", rel+":docs/README.md"); second != first {
				t.Fatalf("second run changed docs/README.md:\n%s", again.git(again.dir, "show", rel+":docs/README.md"))
			}
		})
	}

	t.Run("no heading", func(t *testing.T) {
		r := upgradingReleaseRepo(t, upgradingReadme("### v0.12.1-alpha (from v0.12)"))
		before := r.git(r.dir, "rev-parse", "HEAD:docs/README.md")
		if out, ok := r.run("alpha", "v0.13.0-alpha"); !ok {
			t.Fatalf("refused:\n%s", out)
		}
		if got := r.git(r.dir, "rev-parse", "refs/heads/release/v0.13.0-alpha:docs/README.md"); got != before {
			t.Fatalf("docs/README.md changed with no heading to stamp")
		}
	})
}
