package buildgates

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// dockerPruneRe matches a docker command that prunes: `docker image prune`,
// `docker system prune`, `docker builder prune`, `docker buildx prune`,
// `docker network prune`, `docker volume prune`, `docker container prune`,
// with any flags between, and `$DOCKER ...` forms. A prune on a shared
// runner host deletes the pull leases of every other job on that daemon, so
// their pulls fail with `lease does not exist`. `find ... -prune` does not
// match: the word must follow whitespace, not a dash, and the command must
// name docker before it in the same pipeline segment.
var dockerPruneRe = regexp.MustCompile(`(?i)\bdocker\b[^|;&]*\sprune\b`)

// dockerPruneLine reports whether one line of shell runs a docker prune. A
// comment, whole-line or trailing, is not run and does not count.
func dockerPruneLine(line string) bool {
	code := line
	if t := strings.TrimSpace(code); strings.HasPrefix(t, "#") {
		return false
	}
	for _, sep := range []string{" #", "\t#"} {
		if i := strings.Index(code, sep); i >= 0 {
			code = code[:i]
		}
	}
	return dockerPruneRe.MatchString(code)
}

// ciRunPaths returns the files the scan reads: the workflows under
// .github/workflows/, the Makefile and every file under scripts/.
func ciRunPaths(t *testing.T, root string) []string {
	t.Helper()
	paths := []string{filepath.Join(root, "Makefile")}
	for _, dir := range []string{filepath.Join(root, ".github", "workflows"), filepath.Join(root, "scripts")} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				paths = append(paths, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	return paths
}

// TestNoDockerPruneInCI fails when a workflow, the Makefile or a script runs
// any form of docker prune on one line. A job removes only what it created, by name.
func TestNoDockerPruneInCI(t *testing.T) {
	root := repoRoot(t)
	var found []string
	for _, p := range ciRunPaths(t, root) {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		rel, _ := filepath.Rel(root, p)
		for i, line := range strings.Split(string(src), "\n") {
			if dockerPruneLine(line) {
				found = append(found, rel+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	if len(found) > 0 {
		t.Fatalf("CI runs docker prune, which deletes other jobs' pull leases on a shared daemon; remove only what the job created, by name:\n%s", strings.Join(found, "\n"))
	}
}

// TestDockerPruneLine pins what the scan flags and what it leaves alone.
func TestDockerPruneLine(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"          docker image prune -af >/dev/null", true},
		{"docker system prune -af --volumes", true},
		{"docker builder prune -f", true},
		{"docker buildx prune --all --force", true},
		{"docker network prune -f", true},
		{"docker volume prune -f", true},
		{"docker image prune -f --filter dangling=true", true},
		{`"$DOCKER" image prune -f`, true},
		{"sudo docker --host unix:///run/d.sock system prune -f", true},
		{"cd x && docker image prune -f", true},
		{"find . -name .git -prune -o -type f -print", false},
		{"docker ps | find . -name .git -prune -o -print", false},
		{"# docker image prune -af", false},
		{"df -h / # do not run docker image prune here", false},
		{`pruned=$(mktemp "${changelog}.XXXXXX")`, false},
		{`cat "$pruned" > "$changelog"`, false},
		{"docker rm -f lane-builder", false},
		{"docker buildx rm lane-builder", false},
	}
	for _, c := range cases {
		if got := dockerPruneLine(c.line); got != c.want {
			t.Errorf("dockerPruneLine(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}
