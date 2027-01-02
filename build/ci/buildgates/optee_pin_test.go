package buildgates

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// opteeImagePin is the form of the OP-TEE fixture image pin: an image in
// ghcr.io, which a GitHub-hosted runner pulls without a private network,
// pinned by its manifest digest.
var opteeImagePin = regexp.MustCompile(`^ghcr\.io/[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9._-]*@sha256:[0-9a-f]{64}$`)

// TestOpteeFixtureImagePin checks OPTEE_FIXTURE_IMAGE in scripts/tool-pins.sh:
// the hosted optee job pulls it, so it names a public ghcr image by digest,
// and needs no lab-string waiver on its line or the line before it.
func TestOpteeFixtureImagePin(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "tool-pins.sh"))
	if err != nil {
		t.Fatalf("read tool-pins.sh: %v", err)
	}
	lines := strings.Split(string(src), "\n")
	found := false
	for i, line := range lines {
		value, ok := strings.CutPrefix(line, "OPTEE_FIXTURE_IMAGE=")
		if !ok {
			continue
		}
		found = true
		if !opteeImagePin.MatchString(value) {
			t.Errorf("tool-pins.sh:%d: OPTEE_FIXTURE_IMAGE=%q is not ghcr.io/<owner>/<name>@sha256:<64 hex>", i+1, value)
		}
		if strings.Contains(line, waiverPrefix) || (i > 0 && strings.Contains(lines[i-1], waiverPrefix)) {
			t.Errorf("tool-pins.sh:%d: OPTEE_FIXTURE_IMAGE carries a %s waiver; the public pin needs none", i+1, waiverPrefix)
		}
	}
	if !found {
		t.Fatal("tool-pins.sh has no OPTEE_FIXTURE_IMAGE= line")
	}
}

// opteeFixtureTag is the form of the fixture workflow's image tag:
// <trusted-firmware tag>-optee-<OP-TEE version>.
var opteeFixtureTag = regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)-optee-[0-9]+\.[0-9]+\.[0-9]+$`)

// TestCheckOpteeFixtureTag runs the tag check on a matching pair, a tag
// moved without the pins, pins moved without the tag, and a malformed tag.
func TestCheckOpteeFixtureTag(t *testing.T) {
	for _, tc := range []struct {
		name, tag, pinned string
		ok                bool
	}{
		{"matching", "v0.4.2-alpha-optee-4.11.0", "v0.4.2-alpha", true},
		{"pre-release tag", "v0.5.2-alpha-optee-4.11.0", "v0.5.2-alpha", true},
		{"release tag", "v1.0.0-optee-4.11.0", "v1.0.0", true},
		{"tag moved alone", "v0.5.2-alpha-optee-4.11.0", "v0.4.2-alpha", false},
		{"pins moved alone", "v0.4.2-alpha-optee-4.11.0", "v0.5.2-alpha", false},
		{"no OP-TEE version", "v0.4.2-alpha", "v0.4.2-alpha", false},
		{"other scheme", "v0.4.2-alpha-4.11.0", "v0.4.2-alpha", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkOpteeFixtureTag(tc.tag, tc.pinned)
			if (err == "") != tc.ok {
				t.Errorf("checkOpteeFixtureTag(%q, %q) = %q, want ok=%v", tc.tag, tc.pinned, err, tc.ok)
			}
		})
	}
}

// TestOpteeFixtureTagMatchesPins runs the tag check on the real files: the
// TAG of .github/workflows/ghcr-optee-fixture.yml against TRUSTED_FIRMWARE_TAG
// in scripts/tool-pins.sh.
func TestOpteeFixtureTagMatchesPins(t *testing.T) {
	root := repoRoot(t)
	tag := readSetting(t, filepath.Join(root, ".github", "workflows", "ghcr-optee-fixture.yml"), "  TAG: ")
	pinned := readSetting(t, filepath.Join(root, "scripts", "tool-pins.sh"), "TRUSTED_FIRMWARE_TAG=")
	if err := checkOpteeFixtureTag(tag, pinned); err != "" {
		t.Error(err)
	}
}

// readSetting returns the rest of the one line of path that starts with
// prefix, and fails the test when there is not exactly one.
func readSetting(t *testing.T, path, prefix string) string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var values []string
	for _, line := range strings.Split(string(src), "\n") {
		if value, ok := strings.CutPrefix(line, prefix); ok {
			values = append(values, strings.TrimSpace(value))
		}
	}
	if len(values) != 1 {
		t.Fatalf("%s: %d lines start with %q, want 1", path, len(values), prefix)
	}
	return values[0]
}

// checkOpteeFixtureTag returns why tag does not name a fixture build of the
// trusted-firmware release pinned, or "" when it does.
func checkOpteeFixtureTag(tag, pinned string) string {
	m := opteeFixtureTag.FindStringSubmatch(tag)
	if m == nil {
		return "ghcr-optee-fixture.yml TAG " + tag + " is not <trusted-firmware tag>-optee-<OP-TEE version>"
	}
	if m[1] != pinned {
		return "ghcr-optee-fixture.yml TAG " + tag + " builds trusted-firmware " + m[1] + ", but tool-pins.sh pins TRUSTED_FIRMWARE_TAG=" + pinned + "; move the tag, the pins and the image digest in one commit"
	}
	return ""
}
