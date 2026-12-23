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

// dependabotGomodDirs returns the directories of the one gomod update entry
// in .github/dependabot.yml, as written there.
func dependabotGomodDirs(t *testing.T, root string) []string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatalf("read dependabot.yml: %v", err)
	}
	var cfg struct {
		Updates []struct {
			Ecosystem   string   `yaml:"package-ecosystem"`
			Directory   string   `yaml:"directory"`
			Directories []string `yaml:"directories"`
		} `yaml:"updates"`
	}
	if err := yaml.Unmarshal(src, &cfg); err != nil {
		t.Fatalf("parse dependabot.yml: %v", err)
	}
	var dirs [][]string
	for _, u := range cfg.Updates {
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
