package buildgates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Tests for scripts/release-body.sh, which prints the notes of a GitHub
// release, and for the release.yml steps that publish them. The publish job
// runs after the tag exists, so a failure there cannot be taken back.

// bodyRepo is a scratch git repository release-body.sh runs in.
type bodyRepo struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newBodyRepo(t *testing.T, files map[string]string) *bodyRepo {
	t.Helper()
	r := &bodyRepo{t: t, dir: writeTree(t, files), env: map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_COUNT": "0",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		// A CI job sets both; the script takes an empty value as unset.
		"GITHUB_SERVER_URL": "", "GITHUB_REPOSITORY": "",
	}}
	r.git("init", "-q", "-b", "main")
	r.git("add", "-A")
	return r
}

func (r *bodyRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = layerEnv(os.Environ(), r.env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *bodyRepo) commit(subject string) {
	r.t.Helper()
	r.git("commit", "-q", "--allow-empty", "-m", subject)
}

// body runs the script for tag at HEAD and requires it to succeed.
func (r *bodyRepo) body(tag string) string {
	r.t.Helper()
	out, ok := runScript(r.t, r.dir, r.env, "release-body.sh", tag, "HEAD")
	if !ok {
		r.t.Fatalf("release-body.sh %s failed:\n%s", tag, out)
	}
	return out
}

// requireOrder requires each part to occur in out exactly once, in order.
func requireOrder(t *testing.T, out string, parts ...string) {
	t.Helper()
	at := -1
	for _, p := range parts {
		if n := strings.Count(out, p); n != 1 {
			t.Fatalf("%q occurs %d times, want once:\n%s", p, n, out)
		}
		i := strings.Index(out, p)
		if i < at {
			t.Fatalf("%q is out of order:\n%s", p, out)
		}
		at = i
	}
}

func requireBodyLacks(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(out, p) {
			t.Fatalf("the output holds %q:\n%s", p, out)
		}
	}
}

const (
	bodyBreaking   = "- **BREAKING** sealing: the old form is gone. Follow [Upgrading](docs/README.md#upgrading)."
	bodyDeprecated = "- **backends**: `Old` is deprecated."

	bodyPreparedChangelog = "# Changelog\n\n## [Unreleased]\n\n" +
		"## [v1.5.0-alpha] - 2026-03-01\n\n### Changed\n\n" + bodyBreaking + "\n\n### Deprecated\n\n" + bodyDeprecated + "\n\n" +
		"## [v1.4.0-alpha] - 2026-02-01\n\n### Added\n\n- **sealing**: an older thing.\n\n" +
		"[v1.5.0-alpha]: https://example.com/compare/v1.4.0-alpha...v1.5.0-alpha\n"

	bodyWaitingChangelog = "# Changelog\n\n## [Unreleased]\n\n## [v1.4.0-alpha] - 2026-02-01\n\n### Added\n\n- **sealing**: an older thing.\n"
)

func TestScriptsReleaseBody_PreparedReleasePrintsItsSection(t *testing.T) {
	r := newBodyRepo(t, map[string]string{"VERSION": "1.5.0-alpha\n", "CHANGELOG.md": bodyPreparedChangelog})
	r.commit("feat: before the last alpha")
	r.git("tag", "v1.4.9-alpha")
	r.commit("chore: release v1.5.0-alpha")
	r.git("tag", "v1.5.0-alpha")

	out := r.body("v1.5.0-alpha")
	requireOrder(t, out, "### Changed", bodyBreaking, "### Deprecated", bodyDeprecated,
		"\n\nCommits since v1.4.9-alpha:\n\n", "- chore: release v1.5.0-alpha (")
	requireBodyLacks(t, out, "older thing", "Unreleased changes", "before the last alpha", "https://example.com")
}

func TestScriptsReleaseBody_AutomaticAlphaPrintsWaitingFragments(t *testing.T) {
	r := newBodyRepo(t, map[string]string{
		"VERSION":                 "1.4.0-alpha\n",
		"CHANGELOG.md":            bodyWaitingChangelog,
		"changelog.d/backends.md": "### Changed\n\n- **backends**: a first change.\n\n### Deprecated\n\n" + bodyDeprecated + "\n",
		"changelog.d/sealing.md":  "### Changed\n\n" + bodyBreaking + "\n",
	})
	r.commit("feat: root")
	r.git("tag", "v1.4.0-alpha")
	r.commit("feat: later")
	r.git("tag", "v1.4.1-alpha")

	out := r.body("v1.4.1-alpha")
	requireOrder(t, out, "Unreleased changes since v1.4.0-alpha:\n\n### Changed\n", "a first change.", bodyBreaking,
		"### Deprecated", bodyDeprecated, "\n\nCommits since v1.4.0-alpha:\n\n", "- feat: later (")
	requireBodyLacks(t, out, "older thing", "feat: root")

	if status := r.git("status", "--porcelain"); status != "" {
		t.Fatalf("the script changed the tree:\n%s", status)
	}
	for _, f := range []string{"backends.md", "sealing.md"} {
		if _, err := os.Stat(filepath.Join(r.dir, "changelog.d", f)); err != nil {
			t.Fatalf("the fragment is gone: %v", err)
		}
	}
}

// An entry written straight under [Unreleased] waits as a fragment does.
func TestScriptsReleaseBody_AutomaticAlphaPrintsUnreleasedEntries(t *testing.T) {
	r := newBodyRepo(t, map[string]string{
		"VERSION":      "1.4.0-alpha\n",
		"CHANGELOG.md": strings.Replace(bodyWaitingChangelog, "## [Unreleased]\n", "## [Unreleased]\n\n### Deprecated\n\n"+bodyDeprecated+"\n", 1),
	})
	r.commit("feat: root")
	requireOrder(t, r.body("v1.4.1-alpha"), "Unreleased changes since v1.4.0-alpha:", bodyDeprecated, "Commits since")
}

func TestScriptsReleaseBody_NoFragmentsPrintsCommitsOnly(t *testing.T) {
	r := newBodyRepo(t, map[string]string{
		"VERSION": "1.4.0-alpha\n", "CHANGELOG.md": bodyWaitingChangelog, "changelog.d/.gitkeep": "",
	})
	r.commit("feat: before")
	r.git("tag", "v1.4.0-alpha")
	r.commit("feat: one")
	r.commit("fix: two")
	r.git("tag", "v1.4.1-alpha")

	out := r.body("v1.4.1-alpha")
	if !strings.HasPrefix(out, "Commits since v1.4.0-alpha:\n\n- fix: two (") {
		t.Fatalf("the body is not the commit list alone:\n%s", out)
	}
	requireOrder(t, out, "fix: two", "feat: one")
	requireBodyLacks(t, out, "Unreleased changes", "feat: before", "older thing")
}

func TestScriptsReleaseBody_FirstRelease(t *testing.T) {
	r := newBodyRepo(t, map[string]string{"VERSION": "1.4.0-alpha\n", "CHANGELOG.md": bodyWaitingChangelog})
	r.commit("feat: root")
	r.git("tag", "v1.4.0-alpha")
	// HEAD is a root commit, which has no parent to describe.
	requireOrder(t, r.body("v1.4.0-alpha"), "older thing", "Commits since the first commit:\n\n- feat: root (")

	r.git("tag", "-d", "v1.4.0-alpha")
	r.commit("feat: second")
	requireOrder(t, r.body("v1.4.0-alpha"), "Commits since the first commit:", "feat: second", "feat: root")
}

func TestScriptsReleaseBody_RewritesDocLinks(t *testing.T) {
	const subject = "docs: link [a page](docs/a.md)"
	r := newBodyRepo(t, map[string]string{"VERSION": "1.5.0-alpha\n", "CHANGELOG.md": bodyPreparedChangelog})
	r.commit(subject)
	for _, tc := range []struct{ name, server, repo, want string }{
		{"both set", "https://forge.example", "owner/repo", "](https://forge.example/owner/repo/blob/v1.5.0-alpha/docs/README.md#upgrading)"},
		{"no repository", "https://forge.example", "", "](docs/README.md#upgrading)"},
		{"no server", "", "owner/repo", "](docs/README.md#upgrading)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.env["GITHUB_SERVER_URL"], r.env["GITHUB_REPOSITORY"] = tc.server, tc.repo
			requireOrder(t, r.body("v1.5.0-alpha"), tc.want, "- "+subject+" (")
		})
	}
}

func TestScriptsReleaseBody_Refuses(t *testing.T) {
	const section = "## [v1.5.0-alpha] - 2026-03-01\n\n### Added\n\n- **sealing**: a thing.\n\n"
	tree := func(over map[string]string) map[string]string {
		files := map[string]string{"VERSION": "1.5.0-alpha\n", "CHANGELOG.md": "# Changelog\n\n## [Unreleased]\n\n" + section}
		for name, body := range over {
			files[name] = body
		}
		return files
	}
	good := []string{"v1.5.0-alpha", "HEAD"}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		args    []string
		wantMsg string
	}{
		{"no section", tree(map[string]string{"VERSION": "1.6.0-alpha\n"}), []string{"v1.6.0-alpha", "HEAD"}, "no section heading"},
		{"two sections", tree(map[string]string{"CHANGELOG.md": section + section}), good, "2 section headings"},
		{"empty section", tree(map[string]string{"CHANGELOG.md": "## [v1.5.0-alpha] - 2026-03-01\n\n"}), good, "is empty"},
		{"stray fragment text", tree(map[string]string{"changelog.d/sealing.md": "stray\n"}), []string{"v1.5.1-alpha", "HEAD"}, "text outside a ### subsection"},
		{"no VERSION", map[string]string{"CHANGELOG.md": section}, good, "VERSION not found"},
		{"unknown commit", tree(nil), []string{"v1.5.0-alpha", strings.Repeat("1", 40)}, "is not a commit"},
		{"malformed tag", tree(nil), []string{"v1.5", "HEAD"}, "'v1.5' is not"},
		{"one argument", tree(nil), good[:1], "usage:"},
		{"three arguments", tree(nil), append(good[:2:2], "x"), "usage:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBodyRepo(t, tc.files)
			r.commit("feat: root")
			out, ok := runScript(t, r.dir, r.env, "release-body.sh", tc.args...)
			if ok {
				t.Fatalf("the script succeeded, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, tc.wantMsg) {
				t.Fatalf("the refusal does not say %q:\n%s", tc.wantMsg, out)
			}
			requireBodyLacks(t, out, "Commits since", "feat: root", "Unreleased changes")
		})
	}
}

// TestScriptsReleaseBody_ThisTreesEntriesPrint runs the script on this
// repository's own changelog, as the next automatic alpha will. A fragment the
// script cannot read must fail here, not in the publish job of a pushed tag.
func TestScriptsReleaseBody_ThisTreesEntriesPrint(t *testing.T) {
	root := repoRoot(t)
	version := strings.TrimSpace(readFile(t, filepath.Join(root, "VERSION")))
	m := regexp.MustCompile(`^([0-9]+\.[0-9]+)\.([0-9]+)(-|$)`).FindStringSubmatch(version)
	if m == nil {
		t.Fatalf("VERSION %q has no X.Y.Z core", version)
	}
	patch, err := strconv.Atoi(m[2])
	if err != nil {
		t.Fatalf("VERSION %q: %v", version, err)
	}
	files := map[string]string{
		"VERSION":      version + "\n",
		"CHANGELOG.md": readFile(t, filepath.Join(root, "CHANGELOG.md")),
	}
	fragments, err := filepath.Glob(filepath.Join(root, "changelog.d", "*.md"))
	if err != nil {
		t.Fatalf("list the fragments: %v", err)
	}
	for _, f := range fragments {
		files["changelog.d/"+filepath.Base(f)] = readFile(t, f)
	}
	r := newBodyRepo(t, files)
	r.commit("feat: root")

	out := r.body(fmt.Sprintf("v%s.%d-alpha", m[1], patch+1))
	requireOrder(t, out, "Commits since the first commit:")
	for name, body := range files {
		if !strings.HasPrefix(name, "changelog.d/") {
			continue
		}
		for line := range strings.Lines(body) {
			if strings.HasPrefix(line, "- ") && !strings.Contains(out, line) {
				t.Errorf("the notes lack an entry of %s: %s", name, line)
			}
		}
	}
}

func TestScriptsReleaseWorkflow_NotesComeFromTheScript(t *testing.T) {
	const notes = `"$RUNNER_TEMP/notes.md"`
	job, ok := loadReleaseWorkflow(t).Jobs["publish"]
	if !ok {
		t.Fatal("release.yml has no publish job")
	}
	write, create := -1, -1
	for i, step := range job.Steps {
		if strings.Contains(step.Run, "git log") {
			t.Errorf("step %d builds notes itself with git log", i+1)
		}
		if strings.Contains(step.Run, "scripts/release-body.sh") {
			write = i
			if _, has := step.Env["GH_TOKEN"]; has {
				t.Error("the step that runs release-body.sh holds GH_TOKEN; it needs no token")
			}
			if !strings.Contains(step.Run, "> "+notes) {
				t.Errorf("the notes step does not write %s:\n%s", notes, step.Run)
			}
		}
		if strings.Contains(step.Run, "gh release create") {
			create = i
			if !strings.Contains(step.Run, "--notes-file "+notes) {
				t.Errorf("gh release create does not read %s:\n%s", notes, step.Run)
			}
		}
	}
	if write < 0 || create <= write {
		t.Fatalf("want a release-body.sh step and then a gh release create step; got steps %d and %d", write+1, create+1)
	}
}
