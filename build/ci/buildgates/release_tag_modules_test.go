package buildgates

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The root module's path and release in a tagModulesRepo, and the backend
// modules it holds. backends/docs has no go.mod: it is not a module and is
// never tagged.
const (
	tagModulesRoot    = "example.com/root"
	tagModulesVersion = "v1.4.0-alpha"
)

var tagModulesModules = []string{"backends/alpha", "backends/beta"}

// tagModulesMore is the modules a test adds to tagModulesModules to have more
// than one push carries, in the order the script tags them.
var tagModulesMore = []string{"backends/gamma", "backends/kappa", "backends/omega", "backends/sigma", "backends/zeta"}

// newTagModulesRepo is a releaseRepo after the root's release: the root tag
// tagModulesVersion is on dev, and main's HEAD is the merged pull request
// that bumped every backend module's go.mod to require the root at it. The
// forge names that pull request, from a branch that is not a release
// branch, with a green CI Gate on its head. Tags are signed with a stand-in
// ssh-keygen (signaturesFakeKeygen), so git verify-tag checks them; main
// registers the signing key KEYT in signaturesRegistry. more names the modules
// the repository holds beside tagModulesModules.
func newTagModulesRepo(t *testing.T, more ...string) *releaseRepo {
	t.Helper()
	r := newReleaseRepo(t)
	keys := t.TempDir()
	keygen := filepath.Join(keys, "ssh-keygen")
	writeExecutable(t, keygen, []byte(signaturesFakeKeygen))
	key := filepath.Join(keys, "key")
	signers := filepath.Join(keys, "allowed-signers")
	for path, body := range map[string]string{key: "KEYT", signers: "t@example.com ssh-ed25519 KEYT\n"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i, kv := range [][2]string{
		{"gpg.format", "ssh"}, {"gpg.ssh.program", keygen},
		{"user.signingkey", key}, {"gpg.ssh.allowedSignersFile", signers},
	} {
		r.env["GIT_CONFIG_KEY_"+string(rune('0'+i))] = kv[0]
		r.env["GIT_CONFIG_VALUE_"+string(rune('0'+i))] = kv[1]
	}
	r.env["GIT_CONFIG_COUNT"] = "4"

	rootSHA := r.git(r.dir, "rev-parse", "HEAD")
	r.git(r.bare, "tag", tagModulesVersion, rootSHA)
	r.write(map[string]string{
		"go.mod":                "module " + tagModulesRoot + "\n\ngo 1.24\n",
		"backends/alpha/go.mod": "module " + tagModulesRoot + "/backends/alpha\n\ngo 1.24\n\nrequire " + tagModulesRoot + " " + tagModulesVersion + "\n",
		"backends/beta/go.mod": "module " + tagModulesRoot + "/backends/beta\n\ngo 1.24\n\nrequire (\n" +
			"\tgolang.org/x/sys v0.30.0 // indirect\n\t" + tagModulesRoot + " " + tagModulesVersion + " // the root\n)\n",
		"backends/docs/README.md": "not a module\n",
		signaturesRegistry:        "t@example.com ssh-ed25519 KEYT\n",
	})
	for _, m := range more {
		r.write(map[string]string{m + "/go.mod": "module " + tagModulesRoot + "/" + m + "\n\ngo 1.24\n\nrequire " + tagModulesRoot + " " + tagModulesVersion + "\n"})
	}
	r.landOnMain("chore(deps): require the root at " + tagModulesVersion + " (#9)")
	return r
}

// write writes files (path, content) under the repository.
func (r *releaseRepo) write(files map[string]string) {
	r.t.Helper()
	for name, body := range files {
		p := filepath.Join(r.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
}

// landOnMain commits the working tree on main, pushes it to dev's main and
// has the forge name it the merge commit of a merged pull request into main
// whose head has a green CI Gate.
func (r *releaseRepo) landOnMain(msg string) string {
	r.t.Helper()
	r.git(r.dir, "add", "-A")
	r.git(r.dir, "commit", "-q", "-m", msg)
	r.git(r.dir, "push", "-q", "dev", "main")
	head := r.git(r.dir, "rev-parse", "HEAD")
	prHead := strings.Repeat("ab", 20)
	merged := "2026-11-17T00:00:00Z"
	r.forge.setState(prHead, "success")
	r.forge.setPulls(head, fakePull{
		Number: 9, State: "closed", MergeCommitSHA: head, MergedAt: &merged,
		Head: fakePullRe{Ref: "maintenance/bump", SHA: prHead}, Base: fakePullRe{Ref: "main"},
	})
	return head
}

func (r *releaseRepo) tagModules(version string) (string, bool) {
	r.t.Helper()
	return runScript(r.t, r.dir, mergeEnv(r.env, map[string]string{"VERSION": version}), "release-tag-modules.sh")
}

// moduleTags is every backends/ tag in dir.
func (r *releaseRepo) moduleTags(dir string) string {
	r.t.Helper()
	return r.git(dir, "tag", "-l", "backends/*")
}

// setConfig sets a git configuration value for every git the test and the
// script run, after those already set.
func (r *releaseRepo) setConfig(key, value string) {
	r.t.Helper()
	n, err := strconv.Atoi(r.env["GIT_CONFIG_COUNT"])
	if err != nil {
		r.t.Fatal(err)
	}
	r.env["GIT_CONFIG_KEY_"+strconv.Itoa(n)] = key
	r.env["GIT_CONFIG_VALUE_"+strconv.Itoa(n)] = value
	r.env["GIT_CONFIG_COUNT"] = strconv.Itoa(n + 1)
}

// signOnDev puts module's release tag on dev at main's HEAD, annotated and
// signed with the stand-in key id.
func (r *releaseRepo) signOnDev(module, id string) {
	r.t.Helper()
	key := filepath.Join(r.t.TempDir(), "key")
	if err := os.WriteFile(key, []byte(id), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.git(r.bare, "-c", "user.signingkey="+key, "tag", "-s", "-m", "x", module+"/"+tagModulesVersion, "main")
}

// beforeTagFetch makes the script's AGENT_GIT run script before it fetches a
// tag; a script that fails makes that fetch fail.
func (r *releaseRepo) beforeTagFetch(script string) {
	r.t.Helper()
	wrapper := filepath.Join(r.t.TempDir(), "agent-git")
	writeExecutable(r.t, wrapper, []byte("#!/bin/sh\nset -e\ncase \"$*\" in *\" fetch \"*refs/tags/*)\n"+script+"\n;; esac\nexec '"+r.env["AGENT_GIT"]+"' \"$@\"\n"))
	r.env["AGENT_GIT"] = wrapper
}

// tagModulesFakeGPG stands in for a gpg whose keyring trusts every signature.
// It reads all of its standard input before it answers: git pipes the payload
// to it, and takes a pipe closed early for a failed verification.
const tagModulesFakeGPG = `#!/bin/sh
case "$*" in
  *--verify*)
    cat >/dev/null
    printf '[GNUPG:] NEWSIG\n[GNUPG:] GOODSIG 0123456789ABCDEF t\n[GNUPG:] TRUST_ULTIMATE 0 pgp\n' ;;
  *)
    cat >/dev/null
    printf '[GNUPG:] SIG_CREATED \n' >&2
    printf -- '-----BEGIN PGP SIGNATURE-----\n\nx\n-----END PGP SIGNATURE-----\n' ;;
esac
`

// moduleTagNames is the release tag of each module, one per line, as
// moduleTags lists them.
func moduleTagNames(modules []string) string {
	tags := make([]string, 0, len(modules))
	for _, m := range modules {
		tags = append(tags, m+"/"+tagModulesVersion)
	}
	return strings.Join(tags, "\n")
}

// devHook installs script as a hook of dev.
func (r *releaseRepo) devHook(name, script string) {
	r.t.Helper()
	hooks := filepath.Join(r.bare, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		r.t.Fatal(err)
	}
	writeExecutable(r.t, filepath.Join(hooks, name), []byte("#!/bin/sh\nset -e\n"+script))
}

// countPushes makes dev record how many tags each push carries, and refuse
// the push number refuse, counted from 1; 0 refuses none. The returned
// function reads the counts, one per push.
func (r *releaseRepo) countPushes(refuse int) func() string {
	r.t.Helper()
	log := filepath.Join(r.t.TempDir(), "pushes")
	r.devHook("pre-receive", "n=0\nwhile read -r _ _ ref; do\n\tcase $ref in refs/tags/*) n=$((n + 1)) ;; esac\ndone\n"+
		"echo \"$n\" >>'"+log+"'\n[ \"$(wc -l <'"+log+"')\" -ne "+strconv.Itoa(refuse)+" ]\n")
	return func() string {
		r.t.Helper()
		body, err := os.ReadFile(log)
		if err != nil {
			r.t.Fatalf("dev recorded no push: %v", err)
		}
		return strings.Join(strings.Fields(string(body)), " ")
	}
}

// wantModuleTags fails unless dir holds the release tags of modules and no
// other backend tag.
func (r *releaseRepo) wantModuleTags(dir string, modules []string, out string) {
	r.t.Helper()
	if got, want := r.moduleTags(dir), moduleTagNames(modules); got != want {
		r.t.Fatalf("%s holds backend tags %q, want %q:\n%s", dir, got, want, out)
	}
}

func TestScriptsReleaseTagModules_TagsEveryBackendModule(t *testing.T) {
	r := newTagModulesRepo(t)
	head := r.git(r.dir, "rev-parse", "HEAD")
	out, ok := r.tagModules(tagModulesVersion)
	if !ok {
		t.Fatalf("release-tag-modules refused:\n%s", out)
	}
	var want []string
	for _, m := range tagModulesModules {
		tag := m + "/" + tagModulesVersion
		want = append(want, tag)
		for _, dir := range []string{r.dir, r.bare} {
			if got := r.git(dir, "cat-file", "-t", "refs/tags/"+tag); got != "tag" {
				t.Fatalf("%s in %s is a %q, want an annotated tag:\n%s", tag, dir, got, out)
			}
			if got := r.git(dir, "rev-parse", tag+"^{commit}"); got != head {
				t.Fatalf("%s in %s tags %s, want main's HEAD %s", tag, dir, got, head)
			}
		}
		if body := r.git(r.bare, "cat-file", "tag", tag); !strings.Contains(body, "-----BEGIN SSH SIGNATURE-----") {
			t.Fatalf("%s on dev is not signed:\n%s", tag, body)
		}
		r.git(r.bare, "verify-tag", tag)
	}
	if got := r.moduleTags(r.bare); got != strings.Join(want, "\n") {
		t.Fatalf("dev holds backend tags %q, want %q (backends/docs has no go.mod)", got, want)
	}
	if got := r.git(r.bare, "rev-parse", releaseLock); got != head {
		t.Fatalf("dev's release lock is %s, want the tagged commit %s", got, head)
	}
}

func TestScriptsReleaseTagModules_RefusesBeforeItTags(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		setup         func(r *releaseRepo)
		wantMsg       string
	}{
		{"no version", "", nil, "state the version explicitly"},
		{"not a release version", "v1.4.0-beta", nil, "is not vX.Y.Z"},
		{"another branch", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.dir, "checkout", "-q", "-b", "other")
		}, "nested module tags are cut from main; you are on other"},
		{"a dirty tree", tagModulesVersion, func(r *releaseRepo) {
			r.write(map[string]string{"stray": "x\n"})
		}, "working tree not clean"},
		{"main behind dev", tagModulesVersion, func(r *releaseRepo) {
			r.advanceDev("a later change")
		}, "is not dev/main"},
		{"no root tag on dev", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "-d", tagModulesVersion)
		}, "the root tag " + tagModulesVersion + " is not on dev"},
		{"a module requires an older root", tagModulesVersion, func(r *releaseRepo) {
			r.write(map[string]string{"backends/beta/go.mod": "module " + tagModulesRoot + "/backends/beta\n\ngo 1.24\n\nrequire " + tagModulesRoot + " v1.3.0-alpha\n"})
			r.landOnMain("chore: an older root")
		}, "backends/beta/go.mod requires " + tagModulesRoot + " at v1.3.0-alpha, not " + tagModulesVersion},
		{"a module does not require the root", tagModulesVersion, func(r *releaseRepo) {
			r.write(map[string]string{"backends/alpha/go.mod": "module " + tagModulesRoot + "/backends/alpha\n\ngo 1.24\n"})
			r.landOnMain("chore: no root")
		}, "backends/alpha/go.mod requires " + tagModulesRoot + " at no version, not " + tagModulesVersion},
		{"a module tag exists locally", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.dir, "tag", "backends/beta/"+tagModulesVersion)
		}, "tag backends/beta/" + tagModulesVersion + " already exists locally"},
		{"a module tag exists on dev", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "backends/alpha/"+tagModulesVersion, "main^")
		}, "already exists on dev: backends/alpha/" + tagModulesVersion},
		{"an annotated module tag exists on dev on another commit", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "-m", "x", "backends/beta/"+tagModulesVersion, "main^")
		}, "already exists on dev: backends/beta/" + tagModulesVersion},
		{"every module tag exists on dev", tagModulesVersion, func(r *releaseRepo) {
			for _, m := range tagModulesModules {
				r.signOnDev(m, "KEYT")
			}
		}, "every module tag already exists on dev"},
		{"a local module tag is not dev's", tagModulesVersion, func(r *releaseRepo) {
			r.signOnDev("backends/alpha", "KEYT")
			r.git(r.dir, "tag", "backends/alpha/"+tagModulesVersion)
		}, "tag backends/alpha/" + tagModulesVersion + " exists locally and is not dev's"},
		{"a module tag exists only locally beside one on dev", tagModulesVersion, func(r *releaseRepo) {
			r.signOnDev("backends/alpha", "KEYT")
			r.git(r.dir, "tag", "backends/beta/"+tagModulesVersion)
		}, "tag backends/beta/" + tagModulesVersion + " already exists locally"},
		{"a lightweight module tag is on dev at HEAD", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "backends/alpha/"+tagModulesVersion, "main")
		}, "tag backends/alpha/" + tagModulesVersion + " on dev is lightweight"},
		{"an unsigned module tag is on dev at HEAD", tagModulesVersion, func(r *releaseRepo) {
			r.git(r.bare, "tag", "-m", "x", "backends/beta/"+tagModulesVersion, "main")
		}, "tag backends/beta/" + tagModulesVersion + " on dev has no valid signature"},
		{"a module tag on dev is signed by a key main does not register", tagModulesVersion, func(r *releaseRepo) {
			// The maintainer's own git configuration trusts the key; main's
			// registry does not name it.
			signers := filepath.Join(r.t.TempDir(), "signers")
			if err := os.WriteFile(signers, []byte("t@example.com ssh-ed25519 KEYU\n"), 0o600); err != nil {
				r.t.Fatal(err)
			}
			r.setConfig("gpg.ssh.allowedSignersFile", signers)
			r.signOnDev("backends/alpha", "KEYU")
			r.git(r.bare, "verify-tag", "backends/alpha/"+tagModulesVersion)
		}, "tag backends/alpha/" + tagModulesVersion + " on dev has no valid signature"},
		{"a module tag on dev is signed with a key of the local gpg keyring", tagModulesVersion, func(r *releaseRepo) {
			gpg := filepath.Join(r.t.TempDir(), "gpg")
			writeExecutable(r.t, gpg, []byte(tagModulesFakeGPG))
			r.setConfig("gpg.program", gpg)
			tag := "backends/alpha/" + tagModulesVersion
			r.git(r.bare, "-c", "gpg.format=openpgp", "tag", "-s", "-m", "x", tag, "main")
			r.git(r.bare, "verify-tag", tag)
		}, "tag backends/alpha/" + tagModulesVersion + " on dev has no valid signature"},
		{"a module tag on dev is the signed tag of another module", tagModulesVersion, func(r *releaseRepo) {
			r.signOnDev("backends/beta", "KEYT")
			beta := "refs/tags/backends/beta/" + tagModulesVersion
			r.git(r.bare, "update-ref", "refs/tags/backends/alpha/"+tagModulesVersion, beta)
			r.git(r.bare, "update-ref", "-d", beta)
		}, "tag backends/alpha/" + tagModulesVersion + " on dev is a tag object that names backends/beta/" + tagModulesVersion},
		{"a module tag cannot be fetched from dev", tagModulesVersion, func(r *releaseRepo) {
			r.signOnDev("backends/alpha", "KEYT")
			r.beforeTagFetch("exit 1")
		}, "could not fetch tag backends/alpha/" + tagModulesVersion + " from dev"},
		{"a module tag moves on dev after it is listed", tagModulesVersion, func(r *releaseRepo) {
			r.signOnDev("backends/alpha", "KEYT")
			r.beforeTagFetch("git --git-dir='" + r.bare + "' tag -f -m moved backends/alpha/" + tagModulesVersion + " main >/dev/null")
		}, "tag backends/alpha/" + tagModulesVersion + " on dev changed"},
		{"no merged pull request names HEAD", tagModulesVersion, func(r *releaseRepo) {
			r.forge.setPulls(r.git(r.dir, "rev-parse", "HEAD"))
		}, "no pull request into main was merged as"},
		{"CI Gate failed on the pull request", tagModulesVersion, func(r *releaseRepo) {
			r.forge.setState(strings.Repeat("ab", 20), "failure")
		}, "CI Gate is not success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTagModulesRepo(t)
			if tc.setup != nil {
				tc.setup(r)
			}
			before := r.state()
			lock := r.git(r.bare, "for-each-ref", "--format=%(objectname)", releaseLock)
			out, ok := r.tagModules(tc.version)
			if ok {
				t.Fatalf("release-tag-modules passed, want a refusal naming %q:\n%s", tc.wantMsg, out)
			}
			if !strings.Contains(out, tc.wantMsg) {
				t.Fatalf("refusal does not name %q:\n%s", tc.wantMsg, out)
			}
			if after := r.state(); after != before {
				t.Fatalf("a refused run changed the repository or dev:\n%s", out)
			}
			if got := r.git(r.bare, "for-each-ref", "--format=%(objectname)", releaseLock); got != lock {
				t.Fatalf("a refused run moved dev's release lock from %q to %q", lock, got)
			}
		})
	}
}

func TestScriptsReleaseTagModules_LeavesNoTagWhenThePushIsRefused(t *testing.T) {
	r := newTagModulesRepo(t)
	// Another release moves the lock, to the root's release commit, after
	// every read and before the push.
	other := r.git(r.bare, "rev-parse", "main^")
	r.beforePush("set -e\ngit --git-dir='" + r.bare + "' update-ref " + releaseLock + " " + other + "\n")
	out, ok := r.tagModules(tagModulesVersion)
	if _, err := os.Stat(r.env["AGENT_GIT"] + ".before-push"); err == nil {
		t.Fatalf("release-tag-modules never pushed, so nothing interleaved:\n%s", out)
	}
	if ok {
		t.Fatalf("release-tag-modules passed after dev's release lock moved, want a refusal:\n%s", out)
	}
	if !strings.Contains(out, "nothing was written") {
		t.Fatalf("refusal does not say nothing was written:\n%s", out)
	}
	for _, dir := range []string{r.dir, r.bare} {
		if got := r.moduleTags(dir); got != "" {
			t.Fatalf("a refused push left tags %q in %s:\n%s", got, dir, out)
		}
	}
	if got := r.git(r.bare, "rev-parse", releaseLock); got != other {
		t.Fatalf("dev's release lock is %s, want the other release's %s", got, other)
	}
}

// GitHub starts no workflow for the tags of a push that carries more than
// three, so the script never makes one.
func TestScriptsReleaseTagModules_PushesAtMostThreeTagsAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		more       []string
	}{
		{"three modules", "3", tagModulesMore[:1]},
		{"four modules", "3 1", tagModulesMore[:2]},
		{"seven modules", "3 3 1", tagModulesMore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTagModulesRepo(t, tc.more...)
			modules := append(append([]string{}, tagModulesModules...), tc.more...)
			head := r.git(r.dir, "rev-parse", "HEAD")
			pushes := r.countPushes(0)
			out, ok := r.tagModules(tagModulesVersion)
			if !ok {
				t.Fatalf("release-tag-modules refused:\n%s", out)
			}
			if got := pushes(); got != tc.want {
				t.Fatalf("the pushes carried %q tags, want %q:\n%s", got, tc.want, out)
			}
			r.wantModuleTags(r.dir, modules, out)
			r.wantModuleTags(r.bare, modules, out)
			for _, m := range modules {
				tag := m + "/" + tagModulesVersion
				r.git(r.bare, "verify-tag", tag)
				if got := r.git(r.bare, "rev-parse", tag+"^{commit}"); got != head {
					t.Fatalf("%s on dev tags %s, want main's HEAD %s", tag, got, head)
				}
			}
			if got := r.git(r.bare, "rev-parse", releaseLock); got != head {
				t.Fatalf("dev's release lock is %s, want the tagged commit %s", got, head)
			}
		})
	}
}

func TestScriptsReleaseTagModules_ARerunCompletesARefusedLaterPush(t *testing.T) {
	modules := append(append([]string{}, tagModulesModules...), tagModulesMore...)
	for _, tc := range []struct {
		name string
		// keepLocal is whether the rerun has the tags the first run pushed.
		keepLocal bool
	}{
		{"in the same clone", true},
		{"without the pushed tags", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTagModulesRepo(t, tagModulesMore...)
			head := r.git(r.dir, "rev-parse", "HEAD")
			r.countPushes(2)
			out, ok := r.tagModules(tagModulesVersion)
			if ok {
				t.Fatalf("release-tag-modules passed after dev refused the second push:\n%s", out)
			}
			for _, want := range []string{
				"pushed: " + strings.ReplaceAll(moduleTagNames(modules[:3]), "\n", " ") + ";",
				"not pushed: " + strings.ReplaceAll(moduleTagNames(modules[3:]), "\n", " ") + ";",
			} {
				if !strings.Contains(out, want) {
					t.Fatalf("the refusal does not say %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "nothing was written") {
				t.Fatalf("the refusal says nothing was written, but the first push was:\n%s", out)
			}
			r.wantModuleTags(r.dir, modules[:3], out)
			r.wantModuleTags(r.bare, modules[:3], out)
			if got := r.git(r.bare, "rev-parse", releaseLock); got != head {
				t.Fatalf("dev's release lock is %s, want the tagged commit %s", got, head)
			}

			first := r.git(r.bare, "for-each-ref", "refs/tags/backends/")
			wantLocal := modules
			if !tc.keepLocal {
				for _, m := range modules[:3] {
					r.git(r.dir, "tag", "-d", m+"/"+tagModulesVersion)
				}
				wantLocal = modules[3:]
			}
			pushes := r.countPushes(0)
			if out, ok = r.tagModules(tagModulesVersion); !ok {
				t.Fatalf("the rerun refused:\n%s", out)
			}
			if got := pushes(); got != "3 1" {
				t.Fatalf("the rerun's pushes carried %q tags, want the four missing ones as \"3 1\":\n%s", got, out)
			}
			r.wantModuleTags(r.dir, wantLocal, out)
			r.wantModuleTags(r.bare, modules, out)
			if got := r.git(r.bare, "for-each-ref", "refs/tags/backends/"); !strings.HasPrefix(got, first) {
				t.Fatalf("the rerun changed the tags dev had:\n%s\nwere:\n%s", got, first)
			}

			before := r.state()
			out, ok = r.tagModules(tagModulesVersion)
			if ok || !strings.Contains(out, "every module tag already exists on dev") {
				t.Fatalf("a run on a complete set passed, or does not say the set is complete:\n%s", out)
			}
			if after := r.state(); after != before {
				t.Fatalf("a refused run changed the repository or dev:\n%s", out)
			}
		})
	}
}

func TestScriptsReleaseTagModules_ARerunAcceptsATagARegisteredKeySigned(t *testing.T) {
	r := newTagModulesRepo(t)
	r.signOnDev("backends/alpha", "KEYT")
	before := r.git(r.bare, "rev-parse", "refs/tags/backends/alpha/"+tagModulesVersion)
	out, ok := r.tagModules(tagModulesVersion)
	if !ok {
		t.Fatalf("release-tag-modules refused:\n%s", out)
	}
	r.wantModuleTags(r.dir, []string{"backends/beta"}, out)
	r.wantModuleTags(r.bare, tagModulesModules, out)
	r.git(r.bare, "verify-tag", "backends/beta/"+tagModulesVersion)
	if got := r.git(r.bare, "rev-parse", "refs/tags/backends/alpha/"+tagModulesVersion); got != before {
		t.Fatalf("the rerun moved alpha's tag on dev from %s to %s", before, got)
	}
}

func TestScriptsReleaseTagModules_RefusesALockMovedBetweenPushes(t *testing.T) {
	r := newTagModulesRepo(t, tagModulesMore[:2]...)
	modules := append(append([]string{}, tagModulesModules...), tagModulesMore[:2]...)
	// Another release moves the lock once the first push has landed.
	other := r.git(r.bare, "rev-parse", "main^")
	r.devHook("post-receive", "git update-ref "+releaseLock+" "+other+"\n")
	out, ok := r.tagModules(tagModulesVersion)
	if ok {
		t.Fatalf("release-tag-modules passed after dev's release lock moved between two pushes:\n%s", out)
	}
	if want := "not pushed: " + moduleTagNames(modules[3:]) + ";"; !strings.Contains(out, want) {
		t.Fatalf("the refusal does not say %q:\n%s", want, out)
	}
	r.wantModuleTags(r.dir, modules[:3], out)
	r.wantModuleTags(r.bare, modules[:3], out)
	if got := r.git(r.bare, "rev-parse", releaseLock); got != other {
		t.Fatalf("dev's release lock is %s, want the other release's %s", got, other)
	}
}
