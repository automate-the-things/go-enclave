package buildgates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goldenBlobsDir = "testdata/golden-blobs"

// goldenBlobsRow is the RECORD.md row scripts/golden-blobs.sh writes for tag.
func goldenBlobsRow(tag string) string {
	return "| `" + tag + "` | `github.com/jeremyhahn/go-enclave@" + tag + "`, its testdata/contract-v1 vectors | `make golden-blobs TAG=" + tag + "` |\n"
}

// TestScriptsGoldenBlobsCheck requires both vector files and the RECORD.md
// row of the tag, and a refusal that names what is missing and the repair.
func TestScriptsGoldenBlobsCheck(t *testing.T) {
	const (
		tag      = "v1.4.0-alpha"
		rootKey  = goldenBlobsDir + "/" + tag + "/root-key.json"
		provider = goldenBlobsDir + "/" + tag + "/software-provider.json"
		record   = goldenBlobsDir + "/RECORD.md"
		repair   = "run make golden-blobs TAG=" + tag + " and merge the result first"
	)
	for _, tc := range []struct {
		name    string
		files   map[string]string // laid over a complete record
		remove  []string
		args    []string
		wantMsg string // empty: the check passes
		usage   bool   // the refusal is about the arguments and names no repair
	}{
		{name: "complete", args: []string{tag}},
		{name: "no directory", remove: []string{rootKey, provider}, args: []string{tag}, wantMsg: rootKey + " is missing"},
		{name: "no root-key.json", remove: []string{rootKey}, args: []string{tag}, wantMsg: rootKey + " is missing"},
		{name: "no software-provider.json", remove: []string{provider}, args: []string{tag}, wantMsg: provider + " is missing"},
		{name: "empty root-key.json", files: map[string]string{rootKey: ""}, args: []string{tag}, wantMsg: rootKey + " is empty"},
		{name: "empty software-provider.json", files: map[string]string{provider: ""}, args: []string{tag}, wantMsg: provider + " is empty"},
		{name: "no row", files: map[string]string{record: "# Golden sealed blobs\n"}, args: []string{tag}, wantMsg: record + " has no row for " + tag},
		{name: "a row for a longer tag only", files: map[string]string{record: goldenBlobsRow(tag + ".1")}, args: []string{tag}, wantMsg: record + " has no row for " + tag},
		{name: "the tag in another cell only", files: map[string]string{record: "| `v1.3.0-alpha` | `" + tag + "` | the release after it |\n"}, args: []string{tag}, wantMsg: record + " has no row for " + tag},
		{name: "the tag in a line of prose only", files: map[string]string{record: "The row | `" + tag + "` | is added after the release.\n"}, args: []string{tag}, wantMsg: record + " has no row for " + tag},
		{name: "a row that a dot of the tag matches as a pattern", files: map[string]string{record: goldenBlobsRow("v1x4.0-alpha")}, args: []string{tag}, wantMsg: record + " has no row for " + tag},
		{name: "no RECORD.md", remove: []string{record}, args: []string{tag}, wantMsg: record + " is missing"},
		{name: "no argument", wantMsg: "usage:", usage: true},
		{name: "two arguments", args: []string{tag, tag}, wantMsg: "usage:", usage: true},
		{name: "unprefixed", args: []string{"1.4.0"}, wantMsg: "the tag must be vX.Y.Z[-pre], got '1.4.0'", usage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := mergeEnv(map[string]string{rootKey: "{}\n", provider: "{}\n", record: goldenBlobsRow(tag)}, tc.files)
			for _, name := range tc.remove {
				delete(files, name)
			}
			out, ok := runScript(t, writeTree(t, files), nil, "golden-blobs-check.sh", tc.args...)
			if tc.wantMsg == "" {
				if !ok || strings.Count(out, "\n") != 1 || !strings.Contains(out, tag) {
					t.Fatalf("want a pass and one line naming %s (ok=%v):\n%s", tag, ok, out)
				}
				return
			}
			if ok {
				t.Fatalf("accepted, want a refusal:\n%s", out)
			}
			if !strings.Contains(out, tc.wantMsg) {
				t.Fatalf("refusal does not say %q:\n%s", tc.wantMsg, out)
			}
			if !tc.usage && !strings.Contains(out, repair) {
				t.Fatalf("refusal does not name the repair %q:\n%s", repair, out)
			}
		})
	}
}

// recordGoldenBlobs commits the golden sealed blobs of version on main and
// pushes it to dev, as the pull request after a release does. release.sh
// requires them before it prepares the release after version.
func (r *releaseRepo) recordGoldenBlobs(version string) {
	r.t.Helper()
	dir := filepath.Join(r.dir, filepath.FromSlash(goldenBlobsDir))
	if err := os.MkdirAll(filepath.Join(dir, version), 0o755); err != nil {
		r.t.Fatalf("mkdir: %v", err)
	}
	record := filepath.Join(dir, "RECORD.md")
	rows, err := os.ReadFile(record)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatalf("read RECORD.md: %v", err)
	}
	for path, body := range map[string]string{
		filepath.Join(dir, version, "root-key.json"):          "{}\n",
		filepath.Join(dir, version, "software-provider.json"): "{}\n",
		record: string(rows) + goldenBlobsRow(version),
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			r.t.Fatalf("write %s: %v", path, err)
		}
	}
	r.git(r.dir, "add", "-A")
	r.git(r.dir, "commit", "-q", "-m", "test: golden blobs of "+version)
	r.git(r.dir, "push", "-q", "dev", "main")
}

// requireUnchanged fails if a refused release changed the repository or dev.
func (r *releaseRepo) requireUnchanged(before, out string) {
	r.t.Helper()
	if r.state() != before {
		r.t.Fatalf("a refused release changed the repository or dev:\n%s", out)
	}
	if dirty := r.git(r.dir, "status", "--porcelain"); dirty != "" {
		r.t.Fatalf("a refused release left the tree dirty:\n%s\n%s", dirty, out)
	}
}

// TestScriptsRelease_RefusesWithoutThePreviousGoldenBlobs requires release.sh
// to refuse while the tagged release before it has no golden blobs, and to
// prepare the same release once they are on main.
func TestScriptsRelease_RefusesWithoutThePreviousGoldenBlobs(t *testing.T) {
	const previous, next = "v1.4.0-alpha", "v1.5.0-alpha"
	r := newReleaseRepo(t)
	r.git(r.dir, "tag", previous)
	r.git(r.dir, "push", "-q", "dev", "refs/tags/"+previous)
	before := r.state()
	out, ok := r.run("alpha", next)
	if ok {
		t.Fatalf("prepared %s with no golden blobs of %s, want a refusal:\n%s", next, previous, out)
	}
	if want := "run make golden-blobs TAG=" + previous + " and merge the result first"; !strings.Contains(out, want) {
		t.Fatalf("refusal does not say %q:\n%s", want, out)
	}
	r.requireUnchanged(before, out)

	r.recordGoldenBlobs(previous)
	if out, ok := r.run("alpha", next); !ok {
		t.Fatalf("refused with the golden blobs of %s recorded:\n%s", previous, out)
	}
}

// TestScriptsRelease_SkipsGoldenBlobsOfAnUntaggedVersion requires release.sh
// to pass over a VERSION that was never tagged: it shipped no blobs, so none
// could ever be recorded.
func TestScriptsRelease_SkipsGoldenBlobsOfAnUntaggedVersion(t *testing.T) {
	r := newReleaseRepo(t)
	out, ok := r.run("alpha", "v1.5.0-alpha")
	if !ok {
		t.Fatalf("refused over the golden blobs of a version never tagged:\n%s", out)
	}
	if want := "v1.4.0-alpha was never tagged on dev"; !strings.Contains(out, want) {
		t.Fatalf("output does not say %q:\n%s", want, out)
	}
}

// TestScriptsRelease_RefusesWhenThePreviousTagQueryFails requires a refusal
// when dev does not answer whether the previous version was tagged.
func TestScriptsRelease_RefusesWhenThePreviousTagQueryFails(t *testing.T) {
	r := newReleaseRepo(t)
	wrapper := filepath.Join(t.TempDir(), "agent-git")
	writeExecutable(t, wrapper, []byte("#!/bin/sh\nfor a in \"$@\"; do\n"+
		"  [ \"$a\" != refs/tags/v1.4.0-alpha ] || exit 128\ndone\nexec '"+r.env["AGENT_GIT"]+"' \"$@\"\n"))
	r.env["AGENT_GIT"] = wrapper
	before := r.state()
	out, ok := r.run("alpha", "v1.5.0-alpha")
	if ok {
		t.Fatalf("released on an unanswered query, want a refusal:\n%s", out)
	}
	if want := "could not query dev for tag v1.4.0-alpha"; !strings.Contains(out, want) {
		t.Fatalf("refusal does not say %q:\n%s", want, out)
	}
	r.requireUnchanged(before, out)
}
