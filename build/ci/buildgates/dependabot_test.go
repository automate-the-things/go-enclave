package buildgates

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// dependabotUpdate is one entry of the updates list of .github/dependabot.yml.
type dependabotUpdate struct {
	Ecosystem   string   `yaml:"package-ecosystem"`
	Directory   string   `yaml:"directory"`
	Directories []string `yaml:"directories"`
	Labels      []string `yaml:"labels"`
}

// dependabotUpdates parses .github/dependabot.yml and returns its update
// entries; it fails the test when the file lists none.
func dependabotUpdates(t *testing.T, root string) []dependabotUpdate {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatalf("read dependabot.yml: %v", err)
	}
	var cfg struct {
		Updates []dependabotUpdate `yaml:"updates"`
	}
	if err := yaml.Unmarshal(src, &cfg); err != nil {
		t.Fatalf("parse dependabot.yml: %v", err)
	}
	if len(cfg.Updates) == 0 {
		t.Fatal("dependabot.yml: no update entries; this gate cannot check an empty list")
	}
	return cfg.Updates
}

// dependabotGomodDirs returns the directories of the one gomod update entry
// in .github/dependabot.yml, as written there.
func dependabotGomodDirs(t *testing.T, root string) []string {
	t.Helper()
	var dirs [][]string
	for _, u := range dependabotUpdates(t, root) {
		if u.Ecosystem != "gomod" {
			continue
		}
		if u.Directory != "" {
			t.Errorf("dependabot.yml: the gomod entry sets directory %q; list every module under directories", u.Directory)
		}
		dirs = append(dirs, u.Directories)
	}
	if len(dirs) != 1 {
		t.Fatalf("dependabot.yml: %d gomod update entries, want 1", len(dirs))
	}
	return dirs[0]
}

// TestDependabotCoversEveryModule fails when the gomod directories of
// .github/dependabot.yml differ, in either direction, from the directories of
// the tracked go.mod files, so a new module cannot be left out silently.
func TestDependabotCoversEveryModule(t *testing.T) {
	root := repoRoot(t)
	files, err := trackedFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, f := range files {
		if path.Base(f) != "go.mod" {
			continue
		}
		want["/"+strings.TrimSuffix(strings.TrimSuffix(f, "go.mod"), "/")] = true
	}
	if len(want) == 0 {
		t.Fatal("no tracked go.mod found; this gate cannot check an empty tree")
	}
	got := map[string]bool{}
	for _, d := range dependabotGomodDirs(t, root) {
		if got[d] {
			t.Errorf("dependabot.yml: gomod directory %q listed twice", d)
		}
		got[d] = true
	}
	var missing, extra []string
	for d := range want {
		if !got[d] {
			missing = append(missing, d)
		}
	}
	for d := range got {
		if !want[d] {
			extra = append(extra, d)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("dependabot.yml: the gomod entry leaves out the module directories %v; add them to directories", missing)
	}
	if len(extra) > 0 {
		t.Errorf("dependabot.yml: the gomod entry lists %v, which hold no tracked go.mod; remove them", extra)
	}
}

// TestDependabotHoldsEveryProposal fails unless every update entry of
// .github/dependabot.yml, of any ecosystem, labels its pull requests
// needs-owner. The review workflow approves and arms a dependency update
// without a review; needs-owner is the hold it honours, so a bot proposal
// cannot merge itself before the maintenance pass closes it.
func TestDependabotHoldsEveryProposal(t *testing.T) {
	for i, u := range dependabotUpdates(t, repoRoot(t)) {
		held := false
		for _, l := range u.Labels {
			if l == "needs-owner" {
				held = true
			}
		}
		if !held {
			t.Errorf("dependabot.yml: update entry %d (%s) does not list needs-owner under labels; its pull requests could merge themselves", i, u.Ecosystem)
		}
	}
}
