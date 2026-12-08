"""Tests for code-review v5.17.0 (owner ruling 1856, 2026-12-05),
code-review-on-ci.yml v1.0.0 and code-review-claude.yml v1.1.0 (phase 1).

Behavioural: each test runs the workflow's own jq or bash, extracted from the
file, with stubbed commands; a text check is used only for wiring (triggers,
permissions, an `if:`).

  T  B1: REVIEW_TIER run over real inputs: the built-in always-sensitive list
     (CI, release, signing, ownership, lockfiles), binaries, renames out of a
     sensitive path, an empty or missing list (every PR deep), the four new
     repositories' entries; the tier picks Codex's model and effort only
     (the guard has no GPU tier); changed_files marks a file with no patch
     binary
  G  B3: ci_gate_state (only the GitHub Actions app's CI Gate counts); the
     guard's CI block ends red with [ci-gate] at once, never polling
  O  B3: code-review-on-ci.yml: its trigger, its decide function, and its
     whole step against a stubbed API (re-runs only a [ci-gate] guard failure)
  D  B4: GPU_COMMENT_JQ marks a GPU verdict spent once a review filed from it
     is dismissed; the GPU job (behind REVIEW_GPU) reviews again; the guard
     never reads it
  N  the GPU is out of the review lanes: REVIEW_GPU off, no GPU verdict
     adopted, no chunk bound (GPU_MAX_CHUNKS), no folded chunk verdicts
  C  the Claude fallback (phase 1): no CLAUDE_REVIEW switch, no
     fallback-approved; codex_unavailable; the guard never reuses a GPU
     approval (B4); the error step's marker and its dispatch of
     code-review-claude.yml, run against a stub curl
  K  code-review-claude.yml v1.1.0, run against a stub curl: the trigger,
     the wait job (marker, F5 app filter, F6 dismissed reviews, Infra's
     variables), the one executor call over a real unix socket (B2), the
     post job (no verdict filed as a COMMENT), the finish job (a re-run on
     an approval, else one error comment and red)
  U  the usage line of each review
  S  the size ceiling

Run: python3 -I software/templates/github-actions/testdata/code-review-v5170p1-tests.py
"""
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
# Local: the suite lives in testdata/ at the root; the workflow paths are the
# arguments, as for the other suites, and code-review-on-ci.yml is beside
# code-review.yml. The handbook's conventions are read only in the template.
WORKFLOW = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else HERE.parent / "code-review.yml"
CLAUDE_WF = pathlib.Path(sys.argv[2]) if len(sys.argv) > 2 else HERE.parent / "code-review-claude.yml"
ONCI_WF = WORKFLOW.parent / "code-review-on-ci.yml"
CONV = HERE.parent.parent.parent / "conventions"
TEMPLATE = HERE.parent.parts[-3:] == ("software", "templates", "github-actions")
CEILING = 480_000
FAILS = []


def fatal(msg):
    print(f"FATAL: {msg}")
    sys.exit(2)


def check(ok, what):
    print(f"{'ok  ' if ok else 'FAIL'} {what}")
    if not ok:
        FAILS.append(what)


def once(pattern, text, what):
    m = re.findall(pattern, text, re.S)
    if len(m) != 1:
        fatal(f"{what}: {len(m)} matches")
    return m[0]


def job(src, name):
    return once(r"\n  " + re.escape(name) + r":\n(.*?)(?=\n  [a-z][a-z0-9-]*:\n|\Z)", src, f"the job '{name}'")


def step(text, name):
    return once(r"\n      - name: " + re.escape(name) + r"\n(.*?)(?=\n      - name: |\Z)", text, f"the step '{name}'")


def dedent(body, n=10):
    return "\n".join(l[n:] if l.startswith(" " * n) else l for l in body.split("\n"))


def run_of(stp):
    """The run block, its indentation kept (bash does not mind; fn and the extractions match on it)."""
    return once(r"\n        run: \|\n(.*?)(?=\n\S|\n        [a-z-]+:|\Z)", "\n" + stp + "\n", "a run block")


def fn(text, name):
    return dedent(once(r"\n(          " + re.escape(name) + r"\(\) \{.*?\n          \}\n)", "\n" + text, f"the function {name}"))


def sq_env(src, name):
    """A workflow-level env value written as one YAML single-quoted line."""
    return once(r"\n  " + name + r": '((?:[^']|'')*)'\n", src, f"the env {name}").replace("''", "'")


def block_env(src, name):
    return dedent(once(r"\n  " + name + r": \|\n((?:    [^\n]*\n|\n)*)", src, f"the env {name}"), 4)


DIE = 'die() { echo "::error::$*" >&2; [ -z "${WORK:-}" ] || printf \'%s\\n\' "$*" >> "$WORK/error"; exit 1; }\n'


def bash(script, env, path_dir=None):
    e = {"PATH": (f"{path_dir}:" if path_dir else "") + os.environ.get("PATH", "/usr/bin:/bin")}
    e.update(env)
    r = subprocess.run(["bash", "-c", script], capture_output=True, text=True, timeout=120, env=e)
    return r.returncode, r.stdout + r.stderr


def jq(prog, inp, args=(), env=None):
    e = {"PATH": os.environ.get("PATH", "/usr/bin:/bin")}
    e.update(env or {})
    r = subprocess.run(["jq", "-c", *args, prog], input=inp, capture_output=True, text=True, timeout=60, env=e)
    return r.returncode, r.stdout.strip(), r.stderr


SRC = WORKFLOW.read_text()
CL = CLAUDE_WF.read_text()
OC = ONCI_WF.read_text()
codex = job(SRC, "review")
gpu = job(SRC, "review-opencode")
guard = step(codex, "Check the container, the request, the head and any standing verdict")
grun = run_of(guard)
RT = sq_env(SRC, "REVIEW_TIER")
DRP = block_env(SRC, "DEEP_REVIEW_PATHS")
GCJ = sq_env(SRC, "GPU_COMMENT_JQ")
LARGE = once(r"\n  REVIEW_LARGE_FILES: '(\d+)'\n", SRC, "REVIEW_LARGE_FILES")


# T: B1, the tier
def tier(files, repo="demo", labels=(), paths=None):
    env = {"DEEP_REVIEW_PATHS": DRP if paths is None else paths, "REVIEW_LARGE_FILES": LARGE}
    inp = json.dumps({"labels": list(labels), "files": files, "repo": repo, "deep_model": "gpt-deep"})
    rc, out, err = jq(RT, inp, env=env)
    return json.loads(out)["tier"] if rc == 0 and out else f"error:{rc}:{err.strip()[:80]}"


def f(name, prev=None, binary=False):
    d = {"filename": name, "binary": binary}
    if prev:
        d["previous_filename"] = prev
    return d


OWN = "demo pkg/crypto/\n"
check(tier([f("pkg/api/handler.go")], paths=OWN) == "default", "T1 a plain change in a repository with entries is default")
check(tier([f("pkg/crypto/aead.go")], paths=OWN) == "deep", "T1 a listed path is deep")
for p in (".github/workflows/ci.yml", ".github/workflows/code-review.yml", ".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS",
          ".gitea/workflows/ci.yml", "go.mod", "go.sum", "sdk/go/go.mod", "go.work", "package-lock.json", "web/yarn.lock",
          "pnpm-lock.yaml", "Cargo.lock", "gradle/libs.versions.toml", "app/build.gradle.kts", "gradle/wrapper/gradle-wrapper.jar",
          "allowed_signers", ".github/allowed_signers", ".goreleaser.yaml", "release.yaml", "cosign.pub", "signing.json",
          "scripts/release.sh", "scripts/ci-image-cache.sh", "scripts/sign-artifacts.sh", "Makefile", "build/publish.sh",
          "Dockerfile", "Dockerfile.builder", "ci/run.sh", "VERSION", ".trivyignore", ".golangci.yml", "keys/root.pem"):
    check(tier([f("pkg/api/handler.go"), f(p)], paths=OWN) == "deep", f"T2 built in: {p} is always deep")
check(tier([f("docs/ci.md", prev=".github/workflows/ci.yml")], paths=OWN) == "deep", "T3 a rename out of .github/ is deep")
check(tier([f("pkg/api/aead.go", prev="pkg/crypto/aead.go")], paths=OWN) == "deep", "T3 a rename out of a listed path is deep")
check(tier([f("pkg/api/x.go", prev="go.sum")], paths=OWN) == "deep", "T3 a rename out of a lockfile is deep")
check(tier([f("pkg/api/handler.go"), f("assets/logo.png", binary=True)], paths=OWN) == "deep", "T4 a binary file is deep")
check(tier([f("pkg/api/handler.go"), "pkg/raw.go"], paths=OWN) == "deep", "T4 an entry that is not a file object is deep")
check(tier([f("pkg/api/handler.go")], paths="") == "deep", "T5 an empty DEEP_REVIEW_PATHS makes every PR deep")
check(tier([f("README.md")], repo="no-entries", paths=OWN) == "deep", "T5 a repository with no entry is deep (fails closed)")
check(tier([f("README.md")], paths="* vendor/\n") == "deep", "T5 only wildcard entries: the repository has no entry, deep")
check(tier([], paths=OWN) == "deep" and tier(None, paths=OWN) == "deep", "T5 an empty or unread file list is deep")
check(tier([f("README.md")], paths="demo pkg/x/\ndemo bad entry with spaces\n").startswith("error:"),
      "T5 a malformed entry is an error (the guard dies), never a pass")
check(tier([f(".github/x.yml")], paths="demo docs/\n") == "deep" and tier([f("go.sum")], paths="demo docs/\n") == "deep",
      "T6 no entry removes a built-in path")
many = [f(f"pkg/api/f{i}.go") for i in range(int(LARGE))]
check(tier(many, paths=OWN) == "complex" and tier(many + [f("go.sum")], paths=OWN) == "deep", "T7 many files are complex; with go.sum deep")
for repo, plain, deep in (("go-luks2", "docs/usage.md", "internal/kdf/argon2.go"),
                          ("trusted-firmware", "README.md", "src/crypto/aes.c"),
                          ("xkey-android", "app/src/main/kotlin/com/automatethethings/xkey/ui/Home.kt",
                           "app/src/main/kotlin/com/automatethethings/xkey/crypto/Aead.kt"),
                          ("handbook", "software/docs/02-dependency-graph.md", "software/templates/github-actions/ci.yml")):
    check(tier([f(plain)], repo=repo) == "default" and tier([f(deep)], repo=repo) == "deep",
          f"T8 {repo} has real entries: {plain} default, {deep} deep")
check(tier([f("README.md")], repo="go-enclave") == "deep", "T8 go-enclave: every path is deep")
check(tier([f("app/src/main/AndroidManifest.xml")], repo="xkey-android") == "deep", "T8 xkey-android's manifest is deep")
check(tier([f(".github/workflows/ci.yml")], paths=OWN, labels=["model:gpt-small"]) == "labelled",
      "T9 a model: label still picks Codex's model (the codex tier)")
# No GPU tier: the guard reads REVIEW_TIER for Codex's model and effort only.
check("REVIEW_TIER" in grun and "path_tier" not in grun and "frontier" not in "\n".join(
      l for l in grun.split("\n") if not l.lstrip().startswith("#")), "T9 the guard has no path tier or frontier routing")
# changed_files: a file with no patch is binary (GitHub)
cf = fn(grun, "changed_files")
with tempfile.TemporaryDirectory() as d:
    stub = pathlib.Path(d, "bin"); stub.mkdir()
    (stub / "curl").write_text("""#!/bin/bash
out=""; url=""
while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift 2 ;; -w|-H|--max-time|--retry|--proto) shift 2 ;; -*) shift ;; *) url=$1; shift ;; esac; done
case "$url" in *page=1) cat "$FX" > "$out" ;; *) echo '[]' > "$out" ;; esac
printf 200
""")
    (stub / "curl").chmod(0o755)
    pathlib.Path(d, "fx").write_text(json.dumps([{"filename": "a.go", "patch": "@@ -1 +1 @@\n-x\n+y"},
                                                 {"filename": "logo.png"},
                                                 {"filename": "b.go", "previous_filename": "c.go", "patch": ""}]))
    rc, out = bash(cf + "\nchanged_files", {"FORGE": "github", "WORK": d, "HDR": f"{d}/h", "REPO_API": "https://api.invalid/repos/o/r",
                                             "PR_NUM": "7", "FX": f"{d}/fx"}, str(stub))
    got = json.loads(out.strip() or "null")
    check(rc == 0 and got is not None and [x["binary"] for x in got] == [False, True, True] and got[2]["previous_filename"] == "c.go",
          f"T10 changed_files marks a file with no patch binary, keeps the rename's old name ({rc} {out.strip()[:200]!r})")

# G: B3 in the guard
cgs = fn(grun, "ci_gate_state")


def run_cgs(lib, runs):
    r = subprocess.run(["bash", "-c", lib + "\nci_gate_state"], input=json.dumps({"check_runs": runs}), capture_output=True, text=True, timeout=30)
    return r.stdout.strip()


GHA = {"slug": "github-actions"}
EVIL = {"slug": "evil-app"}
CASES = (
    ("no check run", [], "none"),
    ("in progress", [{"name": "CI Gate", "status": "in_progress", "conclusion": None, "app": GHA}], "pending"),
    ("green", [{"name": "CI Gate", "status": "completed", "conclusion": "success", "app": GHA}], "success"),
    ("red", [{"name": "CI Gate", "status": "completed", "conclusion": "failure", "app": GHA}], "failure"),
    ("another App's green alone", [{"name": "CI Gate", "status": "completed", "conclusion": "success", "app": EVIL}], "none"),
    ("another App's green beside a red", [{"name": "CI Gate", "status": "completed", "conclusion": "success", "app": EVIL},
                                          {"name": "CI Gate", "status": "completed", "conclusion": "failure", "app": GHA}], "failure"),
    ("another App's red beside a green", [{"name": "CI Gate", "status": "completed", "conclusion": "failure", "app": EVIL},
                                          {"name": "CI Gate", "status": "completed", "conclusion": "success", "app": GHA}], "success"),
    ("a green with no app", [{"name": "CI Gate", "status": "completed", "conclusion": "success"}], "none"),
    ("another check's green", [{"name": "CI", "status": "completed", "conclusion": "success", "app": GHA}], "none"),
)
for label, runs, want in CASES:
    check(run_cgs(cgs, runs) == want, f"G1 ci_gate_state: {label} -> {want}")
cib = once(r"\n(          if \[ \"\$FORGE\" = github \]; then\n            ci=\$\(gha .*?\n          fi\n)", "\n" + grun, "the guard's CI block")
with tempfile.TemporaryDirectory() as d:
    for label, runs, rc_want, skip in (("green", CASES[2][1], 0, ""), ("pending", CASES[1][1], 1, "ci-pending"),
                                       ("absent", [], 1, "ci-pending"), ("red", CASES[3][1], 1, "ci-not-green"),
                                       ("another App's green", CASES[4][1], 1, "ci-pending")):
        pathlib.Path(d, "out").write_text(""); pathlib.Path(d, "verdict").unlink(missing_ok=True)
        pathlib.Path(d, "runs").write_text(json.dumps({"check_runs": runs}))
        script = DIE + cgs + 'gha() { echo "$1" >> "$WORK/calls"; cat "$WORK/runs"; }\nsleep() { echo SLEPT; }\n' + dedent(cib) + "\necho PASSED-ON"
        rc, out = bash(script, {"FORGE": "github", "WORK": d, "EVENT_SHA": "a" * 40, "GITHUB_OUTPUT": f"{d}/out"})
        o = pathlib.Path(d, "out").read_text()
        if rc_want == 0:
            check(rc == 0 and "PASSED-ON" in out and o == "", f"G2 a {label} CI Gate passes on to the frontier review")
        else:
            check(rc == 1 and f"skip={skip}" in o and "[ci-gate]" in out and "code-review-on-ci.yml" in out
                  and pathlib.Path(d, "verdict").exists() and "SLEPT" not in out and "PASSED-ON" not in out,
                  f"G2 a {label} CI Gate ends red at once with [ci-gate], skip={skip}, no poll ({rc} {out[-200:]!r})")
    check(pathlib.Path(d, "calls").read_text().count("check_name=CI%20Gate") == 5, "G2 one CI Gate read per run")
check("CI_GATE_WAIT" not in "\n".join(l for l in SRC.split("\n") if not l.lstrip().startswith("#")), "G3 CI_GATE_WAIT is gone")
for c in ("ci-pending", "ci-not-green"):
    sc = fn(codex, "skip_cause") if codex.count("          skip_cause() {") == 1 else None
    if sc:
        rc, out = bash(sc + f"\nskip_cause {c}", {})
        check(rc == 0 and out.strip() and "unknown" not in out.lower(), f"G4 skip_cause names {c}")

# O: code-review-on-ci.yml
onb = once(r"\non:\n((?:  [^\n]*\n|\n)*?)(?=\S)", OC, "on-ci's on: block")
check(re.findall(r"^  ([a-z_]+):", onb, re.M) == ["workflow_run"] and "workflows: [CI]" in onb and "types: [completed]" in onb,
      "O1 on-ci runs on workflow_run of CI, completed (the default branch's workflow)")
OCX = "\n".join(l for l in OC.split("\n") if not l.lstrip().startswith("#"))
check(re.search(r"^permissions: \{\}$", OC, re.M) is not None and "checkout" not in OCX and "uses:" not in OCX,
      "O1 no default permissions, no checkout, no action")
oj = job(OC, "rerun")
check("github.event.workflow_run.conclusion == 'success'" in oj and "github.server_url == 'https://github.com'" in oj,
      "O1 only a successful CI run on GitHub")
operm = once(r"\n    permissions:\n((?:      [^\n]*\n)+)", oj + "\n", "on-ci's permissions")
check(sorted(operm.split()) == sorted("actions: write checks: read contents: read pull-requests: read".split()), "O1 the job's permissions")
orun = run_of(step(oj, "Re-run the Code Review runs that waited for CI Gate"))
ocgs = fn(orun, "ci_gate_state")
check(all(run_cgs(ocgs, runs) == run_cgs(cgs, runs) for _, runs, _ in CASES), "O2 on-ci's ci_gate_state decides as the guard's")
check(re.search(r"(^|\n)    name: Re-run the Codex review held for CI\n", oj) is not None, "O1 the job is named for the Codex review")
check(GUARD := once(r"\n      GUARD_STEP: ([^\n]+)\n", oj, "GUARD_STEP"), "O2 GUARD_STEP is set")
check("      - name: " + GUARD + "\n" in codex, "O2 GUARD_STEP is the codex job's guard step name")
dec = fn(orun, "decide")
with tempfile.TemporaryDirectory() as d:
    def decide(job_status, guard_status, guard_concl, ann, run_status, attempt=1):
        steps = [] if guard_status is None else [{"name": GUARD, "status": guard_status, "conclusion": guard_concl}]
        pathlib.Path(d, "j").write_text(json.dumps({"status": job_status, "steps": steps}))
        pathlib.Path(d, "a").write_text(ann)
        pathlib.Path(d, "r").write_text(json.dumps({"status": run_status, "run_attempt": attempt}))
        rc, out = bash(dec + f'\ndecide "{d}/j" "{d}/a" "{d}/r"', {"GUARD_STEP": GUARD, "RERUN_MAX_ATTEMPT": "5"})
        return out.strip()
    CI_ERR = "[ci-gate] CI Gate on x is pending: no frontier review"
    for label, args, want in (
            ("the guard failed on [ci-gate], the run completed", ("completed", "completed", "failure", CI_ERR, "completed"), "rerun"),
            ("the guard failed on [ci-gate], the run still finishing", ("completed", "completed", "failure", CI_ERR, "in_progress"), "wait"),
            ("the guard failed for another reason", ("completed", "completed", "failure", "the token is not mounted", "completed"), "done"),
            ("the guard passed", ("completed", "completed", "success", "", "completed"), "done"),
            ("the guard is running", ("in_progress", "in_progress", None, "", "in_progress"), "wait"),
            ("the job is queued (its guard reads the gate)", ("queued", None, None, "", "in_progress"), "done"),
            ("the job is in progress before its steps are listed", ("in_progress", None, None, "", "in_progress"), "wait"),
            ("the attempt cap", ("completed", "completed", "failure", CI_ERR, "completed", 5), "capped")):
        check(decide(*args) == want, f"O3 decide: {label} -> {want}")
# the whole step against a stubbed API
S = "d" * 40
with tempfile.TemporaryDirectory() as d:
    stub = pathlib.Path(d, "bin"); stub.mkdir()
    (stub / "curl").write_text("""#!/bin/bash
url=""; post=0
while [ $# -gt 0 ]; do case "$1" in -X) [ "$2" = POST ] && post=1; shift 2 ;; -H) shift 2 ;; -*) shift ;; *) url=$1; shift ;; esac; done
echo "$post $url" >> "$FX/log"
n=$(grep -c . "$FX/log")
case "$url" in
  */rerun-failed-jobs) echo '{}' ;;
  */check-runs/*/annotations*) cat "$FX/ann" ;;
  */check-runs*) cat "$FX/ci" ;;
  */pulls*) cat "$FX/pulls" ;;
  */jobs*) j=${url%%/jobs*}; j=${j##*/}; if [ -s "$FX/jobs.$j" ]; then cat "$FX/jobs.$j"; else cat "$FX/jobs"; fi ;;
  */runs*) if [ -s "$FX/runs.later" ] && [ "$(grep -c '/runs?' "$FX/log")" -gt 1 ]; then cat "$FX/runs.later"; else cat "$FX/runs"; fi ;;
  *) exit 22 ;;
esac
""")
    (stub / "curl").chmod(0o755)
    (stub / "sleep").write_text("#!/bin/sh\nexit 0\n"); (stub / "sleep").chmod(0o755)
    fx = pathlib.Path(d, "fx"); fx.mkdir()

    def scenario(ci=CASES[2][1], pulls=None, run_status="completed", later=None, attempt=1, guard_concl="failure", ann=CI_ERR, head=S, wait="1800",
                 newer=None):
        # newer: the guard conclusion of a later run 14 on the same PR and head (v1.1.0).
        for f in fx.glob("jobs.*"):
            f.unlink()
        (fx / "log").write_text("")
        (fx / "ci").write_text(json.dumps({"check_runs": ci}))
        (fx / "pulls").write_text(json.dumps(pulls if pulls is not None else [{"number": 7, "state": "open", "head": {"sha": S}}]))
        mk = lambda st: json.dumps({"workflow_runs": [
            {"id": 11, "run_number": 1, "display_title": f"Code Review: PR #7 into main at {S}", "status": "completed", "run_attempt": 1},
            {"id": 12, "run_number": 2, "display_title": f"Code Review: PR #7 into main at {S}", "status": st, "run_attempt": attempt},
            {"id": 13, "run_number": 3, "display_title": f"Code Review: PR #70 into main at {S}", "status": "completed", "run_attempt": 1}]
            + ([{"id": 14, "run_number": 4, "display_title": f"Code Review: PR #7 into main at {S}", "status": "completed", "run_attempt": 1}]
               if newer else [])})
        (fx / "runs").write_text(mk(run_status))
        (fx / "runs.later").write_text(mk(later) if later else "")
        (fx / "jobs").write_text(json.dumps({"jobs": [{"id": 90, "status": "completed", "steps": [{"name": "Set up job", "status": "completed", "conclusion": "success"}]},
                                                       {"id": 91, "status": "completed", "steps": [{"name": GUARD, "status": "completed", "conclusion": guard_concl}]}]}))
        if newer:
            (fx / "jobs.14").write_text(json.dumps({"jobs": [{"id": 94, "status": "completed", "steps": [
                {"name": GUARD, "status": "completed", "conclusion": newer}]}]}))
        (fx / "ann").write_text(json.dumps([{"message": ann}]))
        rc, out = bash(orun, {"HEAD_SHA": head, "API": "https://api.invalid/repos/o/r", "GUARD_STEP": GUARD,
                              "RERUN_WAIT": wait, "RERUN_MAX_ATTEMPT": "5", "POLL": "1", "FX": str(fx),
                              "GH_TOKEN": "placeholder"
                              }, str(stub))
        log = (fx / "log").read_text()
        posts = [l.split(" ", 1)[1] for l in log.splitlines() if l.startswith("1 ")]
        return rc, out, posts, log

    rc, out, posts, log = scenario()
    check(rc == 0 and posts == ["https://api.invalid/repos/o/r/actions/runs/12/rerun-failed-jobs"] and "/check-runs/91/annotations" in log,
          f"O4 a [ci-gate] guard failure on the latest run of the PR is re-run ({rc} {posts} {out[-200:]!r})")
    rc, out, posts, log = scenario(run_status="in_progress", later="completed")
    check(rc == 0 and posts == ["https://api.invalid/repos/o/r/actions/runs/12/rerun-failed-jobs"], f"O4 it waits for the run to complete, then re-runs ({rc} {posts})")
    rc, out, posts, log = scenario(run_status="in_progress", wait="0")
    check(rc == 1 and posts == [] and "::error::" in out, "O4 a run still finishing past RERUN_WAIT ends red, naming the remedy")
    rc, out, posts, log = scenario(guard_concl="success")
    check(rc == 0 and posts == [], "O5 a guard that passed is not re-run")
    rc, out, posts, log = scenario(ann="the reviewer token is not mounted")
    check(rc == 0 and posts == [], "O5 a guard that failed for another reason is not re-run")
    rc, out, posts, log = scenario(attempt=5)
    check(rc == 1 and posts == [] and "attempt 5" in out, "O5 the attempt cap ends red, no re-run")
    # v1.1.0 (code-review.yml v5.18.0): a later run on the head that has
    # nothing to do (a label or push run, skip=not-ready) does not hide the
    # run that waited for CI Gate.
    rc, out, posts, log = scenario(newer="success")
    check(rc == 0 and posts == ["https://api.invalid/repos/o/r/actions/runs/12/rerun-failed-jobs"] and "/runs/14/jobs" in log,
          f"O7 v1.1.0: a later run that is done does not hide the [ci-gate] run; run 12 is re-run ({rc} {posts} {out[-200:]!r})")
    rc, out, posts, log = scenario(newer="success", guard_concl="success")
    check(rc == 0 and posts == [] and "waits for CI Gate" in out, f"O7 v1.1.0: no run waits: nothing re-run ({rc} {posts} {out[-200:]!r})")
    rc, out, posts, log = scenario(ci=CASES[4][1])
    check(rc == 0 and posts == [] and "/pulls" not in log, "O6 another App's green CI Gate starts nothing")
    rc, out, posts, log = scenario(ci=CASES[3][1])
    check(rc == 0 and posts == [], "O6 a red CI Gate starts nothing")
    rc, out, posts, log = scenario(pulls=[{"number": 7, "state": "open", "head": {"sha": "e" * 40}}, {"number": 8, "state": "closed", "head": {"sha": S}}])
    check(rc == 0 and posts == [] and "/actions/" not in log, "O6 a PR whose head moved, or a closed PR, is left alone")
    rc, out, posts, log = scenario(head="main; rm -rf /")
    check(rc == 1 and log == "", "O6 a head that is not a sha is refused before any call")

# D: B4
U, H = "rev", "a" * 40


def comment(v="APPROVE", t="default", at="2026-12-05T10:00:00Z", sha=H, user=U):
    return {"user": {"login": user}, "commit_id": sha, "state": "COMMENTED", "submitted_at": at,
            "body": f"<!-- opencode-review:comment head={sha} verdict={v} tier={t} -->\nbody"}


def filed(state="DISMISSED", at="2026-12-05T11:00:00Z", user=U, gpu_marker=True, **extra):
    body = f"<!-- codex-review:verdict head={H} round=2 -->\n" + (f"<!-- opencode-review:verdict head={H} -->\n" if gpu_marker else "") + "## x"
    return dict({"user": {"login": user}, "commit_id": H, "state": state, "submitted_at": at, "body": body}, **extra)


def gpu_c(reviews):
    rc, out, err = jq(GCJ, json.dumps(reviews), ["--arg", "u", U, "--arg", "s", H])
    return json.loads(out) if rc == 0 and out else {"error": err}


for label, revs, want in (
        ("a comment alone", [comment()], False),
        ("a comment whose filed approval was dismissed", [comment(), filed()], True),
        ("a comment whose filed approval stands", [comment(), filed(state="APPROVED")], False),
        ("a dismissal before a newer comment (the GPU reviewed again)", [filed(at="2026-12-05T09:00:00Z"), comment()], False),
        ("a dismissed review by another login", [comment(), filed(user="mallory")], False),
        ("a dismissed Codex review (no GPU marker)", [comment(), filed(gpu_marker=False)], False),
        ("Gitea's dismissed flag", [comment(), filed(state="APPROVED", dismissed=True)], True)):
    got = gpu_c(revs)
    check(got.get("v") == "APPROVE" and got.get("spent") is want, f"D1 GPU_COMMENT_JQ: {label} -> spent {want} ({got})")
check(gpu_c([comment(sha="b" * 40)]) == {} and gpu_c([comment(user="mallory")]) == {}, "D1 another head's or login's comment is not read")
check(gpu_c([comment(v="none", t="deep")]).get("t") == "deep", "D1 the tier is read")
check('"$GPU_COMMENT_JQ"' not in grun and "gpu-event" not in grun and "gpu-fallback" not in grun,
      "D2 the guard never reads the GPU comment: no GPU verdict is filed or used as a fallback")
# The GPU job's once-per-head check, run: a spent verdict is reviewed again
gpr = run_of(step(gpu, once(r"\n      - name: ([^\n]*)\n(?:(?!\n      - name: ).)*?reviewed=\$\(my_verdicts", gpu, "the GPU guard step")))
rv = once(r"\n(          reviewed=\$\(my_verdicts .*?\n          fi\n          standing=.*?\n          fi\n)", "\n" + gpr, "the GPU reviewed check")
with tempfile.TemporaryDirectory() as d:
    for label, revs, mine, skip in (("an unspent GPU approval", [comment()], [], True),
                                    ("a spent GPU approval", [comment(), filed()], [], False),
                                    ("a GPU comment of none", [comment(v="none")], [], False),
                                    ("no GPU comment", [], [], False),
                                    ("a decisive review standing", [], [{"state": "APPROVED"}], True)):
        pathlib.Path(d, "out").write_text("")
        pathlib.Path(d, "revs").write_text(json.dumps(revs)); pathlib.Path(d, "mine").write_text(json.dumps(mine))
        script = DIE + 'api_all() { cat "$WORK/revs"; }\nmy_verdicts() { cat "$WORK/mine"; }\ndecided() { cat "$WORK/mine"; }\n' + dedent(rv) + "echo REVIEWS"
        rc, out = bash(script, {"WORK": d, "REVIEWER": U, "EVENT_SHA": H, "PR_NUM": "7", "GITHUB_OUTPUT": f"{d}/out", "GPU_COMMENT_JQ": GCJ})
        o = pathlib.Path(d, "out").read_text()
        check(rc == 0 and (("skip=reviewed" in o and "REVIEWS" not in out) if skip else ("skip=reviewed" not in o and "REVIEWS" in out)),
              f"D5 the GPU job: {label} -> {'skips' if skip else 'reviews the head again'}")

# N: the GPU out of the review lanes
gif = once(r"\n    if: >-?\n(.*?)\n    runs-on:", gpu, "the GPU job's if")
check(gif.rstrip().endswith("&& (vars.REVIEW_GPU == 'on' || vars.REVIEW_GPU == 'true')"), "N1 the GPU job runs only when REVIEW_GPU is on or true")
REXPR = once(r"\n  REVIEW_GPU: (\$\{\{[^\n]*\}\})\n", SRC, "the REVIEW_GPU env")
check(REXPR == "${{ (vars.REVIEW_GPU == 'on' || vars.REVIEW_GPU == 'true') && 'on' || 'off' }}", "N1 REVIEW_GPU is off unless set on (as v5.16.2)")
check(all(x not in SRC for x in ("GPU_MAX_CHUNKS", "fold_verdicts", "review_part", '"$WORK/over"', "gpu-fallback", "gpu=true", "no-gpu-verdict")),
      "N2 no chunk bound, folded chunk verdicts, GPU fallback or adopted GPU verdict")
check("steps.guard.outputs.gpu" not in SRC and "outputs.frontier" not in SRC, "N3 no step reads a GPU or frontier output")
gpost = step(gpu, "Post the opencode review")
check(re.findall(r'\bevent: "?([$A-Za-z_]+)', gpost) == ["COMMENT"], "N4 the GPU job files a COMMENT only, never an approval")
check("Advisory only: Codex reviews this head" in gpost, "N4 the GPU comment says it is advisory")

# C: Claude is the fallback (phase 1): no CLAUDE_REVIEW switch, no fallback-approved
check(re.search(r"\n  CLAUDE_REVIEW:", SRC) is None and '"$WORK/fallback-approved"' not in SRC,
      "C1 no CLAUDE_REVIEW switch and no fallback-approved file: the Claude fallback is on, no GPU approval stands in (B4)")
cu = fn(grun, "codex_unavailable")
with tempfile.TemporaryDirectory() as d:
    for planted in (False, True):
        for x in ("verdict", "codex-unavailable"):
            pathlib.Path(d, x).unlink(missing_ok=True)
        pathlib.Path(d, "out").write_text("")
        if planted:
            pathlib.Path(d, "fallback-approved").write_text("")
        rc, out = bash(cu + '\ncodex_unavailable "a usage limit"; echo RETURNED', {"WORK": d, "EVENT_SHA": H, "GITHUB_OUTPUT": f"{d}/out"})
        o = pathlib.Path(d, "out").read_text()
        check(rc == 0 and "RETURNED" in out and "unavailable=true" in o and "skip=" not in o and not pathlib.Path(d, "verdict").exists()
              and "code-review-claude.yml reviews" in out and pathlib.Path(d, "codex-unavailable").read_text() == "a usage limit\n",
              f"C2 Codex unavailable{' (a legacy fallback-approved file planted)' if planted else ''}: the caller ends red, Claude is named, nothing stands in")
# C4: a GPU-marked approval is not reused by the guard (B4)
gb = once(r"\n(                if \[ \"\$why\" = ok \] && \[ \"\$FORGE\" = github \] &&\n.*?\n                fi\n)", "\n" + grun, "the guard's GPU-approval check")
GPU_BODY = f"<!-- codex-review:verdict head={H} round=1 -->\n<!-- opencode-review:verdict head={H} -->\nok"
CLA_BODY = f"<!-- codex-review:verdict head={H} round=1 -->\n<!-- claude-review:verdict head={H} model=claude-opus-5-5 -->\nok"
with tempfile.TemporaryDirectory() as d:
    for label, body, reused in (("a GPU approval", GPU_BODY, False), ("a Claude approval", CLA_BODY, True),
                                ("a Codex approval", f"<!-- codex-review:verdict head={H} round=1 -->\nok", True)):
        pathlib.Path(d, "mine").write_text(json.dumps([{"state": "APPROVED", "body": body}]))
        rc, out = bash('why=ok; mine=$(cat "$WORK/mine")\n' + dedent(gb, 16) + 'echo "WHY=$why"', {"WORK": d, "FORGE": "github"})
        check(rc == 0 and (("WHY=ok" in out) is reused) and not pathlib.Path(d, "fallback-approved").exists(),
              f"C4 the guard: {label} is {'reused' if reused else 'not reused, Codex reviews'} ({out.strip()[-120:]!r})")


def stub_dir(d, routes):
    """A curl stub on PATH: answers from routes [[method, url-substring, status, body]], first match;
    logs each call (method, url, --unix-socket, data file copy) to calls.jsonl."""
    sd = pathlib.Path(d, "bin")
    sd.mkdir(exist_ok=True)
    pathlib.Path(d, "routes.json").write_text(json.dumps(routes))
    pathlib.Path(d, "calls.jsonl").write_text("")
    st = sd / "curl"
    st.write_text("#!/usr/bin/env python3\n" + r'''
import json, os, shutil, sys
a = sys.argv[1:]
d = os.environ["STUB_DIR"]
m, url, out, data, sock, i = "GET", "", None, None, None, 0
while i < len(a):
    x = a[i]
    if x == "-X": m = a[i + 1]; i += 1
    elif x == "-o": out = a[i + 1]; i += 1
    elif x == "--data-binary": data = a[i + 1][1:]; i += 1
    elif x == "--unix-socket": sock = a[i + 1]; i += 1
    elif x.startswith("http"): url = x
    i += 1
n = sum(1 for _ in open(f"{d}/calls.jsonl"))
copy = None
if data:
    copy = f"{d}/data-{n}"; shutil.copy(data, copy)
with open(f"{d}/calls.jsonl", "a") as f:
    f.write(json.dumps({"m": m, "url": url, "sock": sock, "data": copy, "args": a}) + "\n")
st, body = 404, "{}"
for rm, sub, s, b in json.load(open(f"{d}/routes.json")):
    if rm == m and sub in url:
        st, body = s, (b if isinstance(b, str) else json.dumps(b)); break
if out: open(out, "w").write(body)
else: sys.stdout.write(body)
sys.stdout.write(str(st))
''')
    st.chmod(0o755)
    return str(sd)


def calls(d):
    return [json.loads(l) for l in pathlib.Path(d, "calls.jsonl").read_text().splitlines() if l.strip()]


# C3: the error step's fallback block, run: the marker, the dispatch, the text
err = run_of(step(codex, "Report a pipeline error on the pull request"))
eb = once(r"\n(          fallback=\"\"\n          unavail=\"\"\n.*?\n          fi\n)", "\n" + err, "the error step's fallback block")
errenv = step(codex, "Report a pipeline error on the pull request")
check("ACTIONS_TOKEN: ${{ github.token }}" in errenv and "DEFAULT_BRANCH: ${{ github.event.repository.default_branch }}" in errenv,
      "C3 the error step gets the job's own token and the default branch for the dispatch")
check(re.search(r"\n    permissions:\n      contents: read\n      actions: write\n", codex) is not None, "C3 the codex job may dispatch a workflow (actions: write)")
with tempfile.TemporaryDirectory() as d:
    pathlib.Path(d, "codex-unavailable").write_text("a usage limit\n")
    for tier_, round_, status, branch, want_t, want_r, started in (
            ("deep", "3", 204, "main", "deep", "3", True), ("complex", "3", 204, "main", "complex", "3", True),
            ("default", "3", 204, "main", "default", "3", True), ("bogus", "3", 204, "main", "deep", "3", True),
            ("default", "", 204, "main", "default", "0", True), ("deep", "3", 500, "main", "deep", "3", False),
            ("deep", "3", 204, "", "deep", "3", False), ("deep", "3", 204, "x y", "deep", "3", False)):
        pd = stub_dir(d, [["POST", "/actions/workflows/code-review-claude.yml/dispatches", status, ""]])
        rc, out = bash(dedent(eb) + '\nprintf "%s" "$unavail" > "$WORK/un"; printf "%s" "$fallback" > "$WORK/fb"',
                       {"WORK": d, "FORGE": "github", "TIER": tier_, "ROUND": round_, "EVENT_SHA": H, "PR_NUM": "7",
                        "REPO_API": "https://api.github.com/repos/o/r", "ACTIONS_TOKEN": "<tok-actions>", "DEFAULT_BRANCH": branch,
                        "STUB_DIR": d}, pd)
        un, fb, cs = pathlib.Path(d, "un").read_text(), pathlib.Path(d, "fb").read_text(), calls(d)
        ok = rc == 0 and un == f"<!-- codex-review:unavailable head={H} round={want_r} tier={want_t} -->" and "GPU" not in fb
        ok = ok and not pathlib.Path(d, "dispatch.hdr").exists() and all("<tok-actions>" not in " ".join(c["args"]) for c in cs)
        if branch in ("main",):
            req = json.loads(pathlib.Path(cs[0]["data"]).read_text()) if cs else {}
            ok = ok and len(cs) == 1 and cs[0]["url"] == "https://api.github.com/repos/o/r/actions/workflows/code-review-claude.yml/dispatches" \
                and req == {"ref": "main", "inputs": {"pr": "7", "head": H}}
        else:
            ok = ok and cs == []
        ok = ok and (("Claude reviews this head in its place (workflow code-review-claude.yml, started)" in fb) if started
                     else ("run workflow code-review-claude.yml by hand" in fb and f"pr 7 and head {H}" in fb))
        check(ok, f"C3 tier {tier_!r} round {round_!r} dispatch HTTP {status} branch {branch!r}: marker tier={want_t} round={want_r}, "
                  f"{'Claude started' if started else 'run it by hand'} ({rc} {out[-160:]!r})")
    pathlib.Path(d, "codex-unavailable").unlink()
    pd = stub_dir(d, [])
    rc, out = bash(dedent(eb) + '\nprintf "%s" "$unavail" > "$WORK/un"; printf "%s" "$fallback" > "$WORK/fb"',
                   {"WORK": d, "FORGE": "github", "TIER": "deep", "ROUND": "1", "EVENT_SHA": H, "PR_NUM": "7", "REPO_API": "x",
                    "ACTIONS_TOKEN": "<actions-tok>", "DEFAULT_BRANCH": "main", "STUB_DIR": d}, pd)
    check(rc == 0 and pathlib.Path(d, "un").read_text() == "" and pathlib.Path(d, "fb").read_text() == "" and calls(d) == [],
          "C3 an ordinary failure: no marker, no dispatch")
if TEMPLATE:
    sr = (CONV / "security-review.md").read_text()
    check("always security-sensitive" in sr and "code-review-on-ci.yml" in sr and "review executor" in sr,
          "C5 security-review.md states the built-in list, the CI trigger and the review executor")

# K: code-review-claude.yml v1.1.0, run
CLX = "\n".join(l for l in CL.split("\n") if not l.lstrip().startswith("#"))
check(CL.startswith("# code-review-claude-template: v1.1.0 "), "K1 code-review-claude.yml is v1.1.0")
onb = once(r"\non:\n(.*?)\n\n", CL, "the on: block")
check(re.findall(r"^  ([a-z_]+):", onb, re.M) == ["workflow_dispatch"] and "pull_request_target" not in CLX
      and re.findall(r"^      ([a-z]+):\n", onb, re.M) == ["pr", "head"],
      "K1 workflow_dispatch is the only trigger, inputs pr and head (round 30 B3: a re-run raises no pull_request_target)")
disp = once(r"--arg r \"\$DEFAULT_BRANCH\" --arg p \"\$PR_NUM\" --arg h \"\$EVENT_SHA\" '(\{[^']*\})'", err, "the dispatch body")
check(disp == "{ref: $r, inputs: {pr: $p, head: $h}}", "K1 code-review.yml dispatches exactly the inputs the Claude workflow takes")
wj = job(CL, "wait")
wif = once(r"\n    if: >-\n(.*?)\n    runs-on:", wj, "the wait job's if")
check("github.ref == format('refs/heads/{0}', github.event.repository.default_branch)" in wif and "false" not in wif
      and "github.server_url == 'https://github.com'" in wif,
      "K1 the wait job runs only from the default branch, on GitHub, and is on")
check(re.search(r"\n  group: \$\{\{ format\('code-review-claude-pr-\{0\}-\{1\}', inputs\.pr, inputs\.head\) \}\}\n  cancel-in-progress: false\n", CL)
      is not None, "K1 one run per PR and head, never cancelled")
for w in ("CLAUDE_TOKEN_HELPER", "CLAUDE_TOKEN_FILE", "CLAUDE_STEP_UID", "CLAUDE_STEP_GID", "CLAUDE_EGRESS_NETWORK", "docker", "sudo",
          "actions/checkout", "git ", "sk-ant-oat", "CLAUDE_CODE_OAUTH_TOKEN"):
    check(w not in CLX, f"K2 B2: the workflow's code never names {w!r}: the Claude token stays in the executor")
rcj = job(CL, "review-claude")
check(re.search(r"\n    permissions:\n      contents: read\n      pull-requests: read\n    timeout", rcj) is not None,
      "K2 the Claude job reads only (contents, pull-requests)")
check(once(r"\n    if: ([^\n]*)\n", rcj, "review-claude's if") == "needs.wait.outputs.state == 'review'", "K2 the Claude job runs only on the wait job's review state")

PRJ = {"state": "open", "draft": False, "head": {"sha": H, "repo": {"full_name": "o/r"}}, "base": {"sha": "b" * 40, "ref": "main"},
       "labels": [{"name": "code-review"}, {"name": "task:ready"}], "title": "T", "body": "B"}
MARK = {"user": {"login": U}, "body": f"<!-- codex-review:error head={H} -->\n<!-- codex-review:unavailable head={H} round=2 tier=deep -->\nx"}
GREEN = {"check_runs": [{"name": "CI Gate", "status": "completed", "conclusion": "success", "app": {"slug": "github-actions"}}]}
EVILG = {"check_runs": [{"name": "CI Gate", "status": "completed", "conclusion": "success", "app": {"slug": "evil-app"}}]}
CRUN = {"workflow_runs": [{"display_title": "Code Review: PR #7 into main", "status": "completed", "conclusion": "failure", "id": 11, "run_number": 3}]}
IMG = "ghcr.io/o/claude-review@sha256:" + "a" * 64


def wait_routes(pr=PRJ, reviews=(), comments=(MARK,), ci=GREEN, runs=CRUN):
    return [["GET", "/pulls/7/reviews?per_page=100&page=1", 200, list(reviews)], ["GET", "/pulls/7/reviews", 200, []],
            ["GET", "/issues/7/comments?per_page=100&page=1", 200, list(comments)], ["GET", "/issues/7/comments", 200, []],
            ["GET", "/pulls/7", 200, pr], ["GET", "/check-runs", 200, ci], ["GET", "/actions/workflows/code-review.yml/runs", 200, runs]]


wrun = run_of(step(wj, "Wait for the Codex verdict or its unavailable marker"))
WENV = {"REPO_API": "https://api.github.com/repos/o/r", "GITHUB_REPOSITORY": "o/r", "PR_NUM": "7", "EVENT_SHA": H, "REVIEWER": U,
        "GH_READ": "tok-read", "CLAUDE_REVIEW_SOCKET": "/run/review-executor.sock", "CLAUDE_REVIEW_IMAGE": IMG,
        "CLAUDE_WAIT": "5", "POLL": "0"}
CLAUDE_C = {"user": {"login": U}, "commit_id": H, "state": "COMMENTED", "body": f"<!-- codex-review:verdict head={H} round=2 -->\n<!-- claude-review:verdict head={H} model=claude-opus-5-5 -->\nx"}
with tempfile.TemporaryDirectory() as d:
    for label, routes, env, want in (
            ("the marker, a green gate, the labels", wait_routes(), {}, "review"),
            ("no unavailable marker", wait_routes(comments=()), {}, "stop"),
            ("the marker by another login", wait_routes(comments=({**MARK, "user": {"login": "mallory"}},)), {}, "stop"),
            ("CI Gate only from another App (F5)", wait_routes(ci=EVILG), {}, "stop"),
            ("a Claude review standing on the head (F6)", wait_routes(reviews=(CLAUDE_C,)), {}, "stop"),
            ("a dismissed Claude review (F6)", wait_routes(reviews=({**CLAUDE_C, "state": "DISMISSED"},)), {}, "review"),
            ("a standing approval", wait_routes(reviews=({**CLAUDE_C, "state": "APPROVED", "body": "x"},)), {}, "stop"),
            ("the head moved", wait_routes(pr={**PRJ, "head": {"sha": "c" * 40, "repo": {"full_name": "o/r"}}}), {}, "stop"),
            ("a draft", wait_routes(pr={**PRJ, "draft": True}), {}, "stop"),
            ("no task:ready", wait_routes(pr={**PRJ, "labels": [{"name": "code-review"}]}), {}, "stop"),
            ("Code Review still running", wait_routes(runs={"workflow_runs": [{**CRUN["workflow_runs"][0], "status": "in_progress"}]}), {"CLAUDE_WAIT": "1"}, "stop"),
            ("no executor socket variable", wait_routes(), {"CLAUDE_REVIEW_SOCKET": ""}, "unavailable"),
            ("a relative socket path", wait_routes(), {"CLAUDE_REVIEW_SOCKET": "run/x.sock"}, "unavailable"),
            ("an image not pinned by digest", wait_routes(), {"CLAUDE_REVIEW_IMAGE": "ghcr.io/o/claude-review:latest"}, "unavailable"),
            ("a fork head", wait_routes(pr={**PRJ, "head": {"sha": H, "repo": {"full_name": "fork/r"}}}), {}, "fail"),
            ("a malformed head input", wait_routes(), {"EVENT_SHA": "HEAD"}, "fail")):
        pd = stub_dir(d, routes)
        pathlib.Path(d, "out").write_text("")
        rc, out = bash(wrun, {**WENV, **env, "GITHUB_OUTPUT": f"{d}/out", "STUB_DIR": d}, pd)
        o = pathlib.Path(d, "out").read_text()
        ok = (rc != 0 and "state=" not in o) if want == "fail" else (rc == 0 and f"state={want}\n" in o)
        if want == "review":
            ok = ok and "round=2\n" in o and f"base_sha={'b' * 40}\n" in o and "base_ref=main\n" in o
        if want == "unavailable":
            ok = ok and "why=vars.CLAUDE_REVIEW_" in o
        ok = ok and all("tok-read" not in " ".join(c["args"]) for c in calls(d))
        check(ok, f"K3 the wait job: {label} -> {want} ({rc} {o!r} {out[-200:]!r})")

# K4: the Claude step, run against a stub executor on a real unix socket
crun = run_of(step(rcj, "Review the change with Claude"))
check("curl -sS --unix-socket \"$CLAUDE_REVIEW_SOCKET\" --connect-timeout 10 --max-time \"$CLAUDE_EXEC_TIMEOUT\"" in crun
      and crun.count("curl ") == 1 and "http://review-executor/v1/review" in crun,
      "K4 one call to the executor socket, bounded by a connect timeout and CLAUDE_EXEC_TIMEOUT (no hang)")
check("CLAUDE_EXEC_TIMEOUT: 1860" in step(rcj, "Review the change with Claude") and "timeout-minutes: 35" in step(rcj, "Review the change with Claude"),
      "K4 the executor wait (1860 s) sits inside the step's 35 minutes")
import socket as _socket
NONCE = "0123456789abcdef01234567"


def review_text(body):
    return f"prose\n<!-- claude-review:start {NONCE} -->\n{body}\n<!-- claude-review:end {NONCE} -->\n"


def exec_ok(text, rc=0, is_error=False):
    return {"exit": rc, "stdout": json.dumps({"is_error": is_error, "result": text, "usage": {"input_tokens": 10, "output_tokens": 5}})}


with tempfile.TemporaryDirectory() as d:
    sock = os.path.join(d, "x.sock")
    srv = _socket.socket(_socket.AF_UNIX)
    srv.bind(sock)
    cw = pathlib.Path(d, "claude-review")
    for label, status, resp, env, want, why in (
            ("APPROVE", 200, exec_ok(review_text("- none\nVERDICT: APPROVE")), {}, "APPROVE", None),
            ("REQUEST_CHANGES", 200, exec_ok(review_text("- a.go:1 P1 bad\nVERDICT: REQUEST_CHANGES")), {}, "REQUEST_CHANGES", None),
            ("no VERDICT line", 200, exec_ok(review_text("- looked")), {}, "none", None),
            ("two VERDICT lines", 200, exec_ok(review_text("- x\nVERDICT: REQUEST_CHANGES\nVERDICT: APPROVE")), {}, "none", None),
            ("an unmarked body", 200, exec_ok("VERDICT: APPROVE"), {}, "unavailable", "no marked review body"),
            ("a credential in the body", 200, exec_ok(review_text("sk-ant-abcdefghijkl\nVERDICT: APPROVE")), {}, "unavailable", "credential"),
            ("the executor refuses (HTTP 403)", 403, "image not pinned", {}, "unavailable", "HTTP 403 (image not pinned"),
            ("the executor is down (HTTP 503)", 503, "", {}, "unavailable", "HTTP 503"),
            ("the container exited 1", 200, exec_ok("", rc=1), {}, "unavailable", "exited 1"),
            ("claude reported an error", 200, exec_ok("x", is_error=True), {}, "unavailable", "an error or no result"),
            ("a malformed answer", 200, {"out": "x"}, {}, "unavailable", "not {exit, stdout}"),
            ("no socket mounted", 200, {}, {"CLAUDE_REVIEW_SOCKET": os.path.join(d, "none.sock")}, "unavailable", "not mounted"),
            ("no socket variable", 200, {}, {"CLAUDE_REVIEW_SOCKET": ""}, "unavailable", "CLAUDE_REVIEW_SOCKET"),
            ("an unpinned image", 200, {}, {"CLAUDE_REVIEW_IMAGE": "x:latest"}, "unavailable", "pinned by digest")):
        shutil_rm = __import__("shutil").rmtree
        shutil_rm(cw, ignore_errors=True)
        (cw / "data").mkdir(parents=True)
        (cw / "nonce").write_text(NONCE + "\n"); (cw / "prompt.md").write_text("P\n")
        (cw / "data/change.diff").write_text("diff\n"); (cw / "data/pr.md").write_text("Title: T\n")
        pd = stub_dir(d, [["POST", "http://review-executor/v1/review", status, resp]])
        for x in ("out", "sum"):
            pathlib.Path(d, x).write_text("")
        rc, out = bash(crun, {"RUNNER_TEMP": d, "GITHUB_OUTPUT": f"{d}/out", "GITHUB_STEP_SUMMARY": f"{d}/sum", "GITHUB_REPOSITORY": "o/r",
                              "PR_NUM": "7", "EVENT_SHA": H, "GITHUB_RUN_ID": "99", "GITHUB_RUN_ATTEMPT": "1", "CLAUDE_MODEL": "claude-opus-5-5",
                              "CLAUDE_REVIEW_SOCKET": sock, "CLAUDE_REVIEW_IMAGE": IMG, "CLAUDE_EXEC_TIMEOUT": "1860", "STUB_DIR": d, **env}, pd)
        o = pathlib.Path(d, "out").read_text()
        ok = rc == 0 and f"verdict={want}\n" in o
        if why:
            ok = ok and why in o and "body=" not in o
        else:
            b = __import__("base64").b64decode(once(r"body=([A-Za-z0-9+/=]*)\n", o, "the body output")).decode()
            ok = ok and b.startswith("- ") and NONCE not in b and "review-usage reviewer=claude model=claude-opus-5-5 tokens_in=10 tokens_out=5 tokens_total=15" in pathlib.Path(d, "sum").read_text()
        cs = calls(d)
        if label == "APPROVE":
            import tarfile
            c = cs[0]
            with tarfile.open(c["data"]) as t:
                names = sorted(t.getnames())
                req = json.load(t.extractfile("request.json"))
            ok = ok and c["sock"] == sock and "--max-time" in c["args"] and c["args"][c["args"].index("--max-time") + 1] == "1860"
            ok = ok and names == ["change.diff", "pr.md", "prompt.md", "request.json"]
            ok = ok and req == {"v": 1, "repo": "o/r", "pr": 7, "head": H, "run_id": "99", "run_attempt": "1", "model": "claude-opus-5-5", "image": IMG, "nonce": NONCE}
            ok = ok and not (cw / "request.tar").exists()
        if env:
            ok = ok and cs == []
        check(ok, f"K4 the Claude step: {label} -> {want} ({rc} {o[:160]!r} {out[-200:]!r})")
    srv.close()

# K5: the post job, run: APPROVE, REQUEST_CHANGES, and no verdict as a COMMENT that spends Claude on the head
pj = job(CL, "review-claude-post")
pif = once(r"\n    if: >-\n(.*?)\n    runs-on:", pj, "the post job's if")
check("needs.review-claude.outputs.verdict == 'none'" in pif and "needs.review-claude.result == 'success'" in pif,
      "K5 the post job also files a no-verdict review (success:none no longer dies, round 30)")
prun = run_of(step(pj, "Post the fallback verdict"))
with tempfile.TemporaryDirectory() as d:
    tok = pathlib.Path(d, "token"); tok.write_text("ghs_" + "x" * 36 + "\n")
    for verdict, event, state, mk in (("APPROVE", "APPROVE", "APPROVED", f"<!-- claude-review:verdict head={H} model=claude-opus-5-5 -->"),
                                      ("REQUEST_CHANGES", "REQUEST_CHANGES", "CHANGES_REQUESTED", f"<!-- claude-review:verdict head={H} model=claude-opus-5-5 -->"),
                                      ("none", "COMMENT", "COMMENTED", f"<!-- claude-review:verdict head={H} model=claude-opus-5-5 verdict=none -->")):
        pd = stub_dir(d, [["GET", "/pulls/7", 200, PRJ], ["POST", "/pulls/7/reviews", 200, {"state": state, "user": {"login": U}}]])
        pathlib.Path(d, "out").write_text("")
        rc, out = bash(prun, {"RUNNER_TEMP": d, "GITHUB_OUTPUT": f"{d}/out", "GITHUB_REPOSITORY": "o/r", "REPO_API": "https://api.github.com/repos/o/r",
                              "PR_NUM": "7", "EVENT_SHA": H, "REVIEWER": U, "TOKEN_FILE": str(tok), "CLAUDE_MODEL": "claude-opus-5-5",
                              "CLAUDE_VERDICT": verdict, "CLAUDE_BODY": __import__("base64").b64encode(b"- f\n").decode(), "ROUND": "2",
                              "BASE_REF": "main", "RUN_URL": "https://x/run", "STUB_DIR": d}, pd)
        cs = calls(d)
        post = [c for c in cs if c["m"] == "POST"]
        rv = json.loads(pathlib.Path(post[0]["data"]).read_text()) if post else {}
        check(rc == 0 and f"filed={state}\n" in pathlib.Path(d, "out").read_text() and rv.get("event") == event and rv.get("commit_id") == H
              and rv.get("body", "").startswith(f"<!-- codex-review:verdict head={H} round=2 -->\n{mk}\n")
              and all("ghs_" not in " ".join(c["args"]) for c in cs),
              f"K5 the post job: {verdict} -> a {event} review, filed={state} ({rc} {out[-200:]!r})")

# K6: the finish job, run: a re-run on a Claude approval, else one error comment and red
fj = job(CL, "finish")
fif = once(r"\n    if: >-\n(.*?)\n    runs-on:", fj, "the finish job's if")
check(fif.split("\n")[0].strip() == "always()" and "needs.wait.outputs.state != 'stop'" in fif and "needs.wait.result != 'skipped'" in fif,
      "K6 the finish job runs after any outcome but a stop")
check(re.search(r"\n    permissions:\n      actions: write\n      issues: write\n      pull-requests: read\n", fj) is not None,
      "K6 the finish job may re-run a run and comment, nothing else")
frun = run_of(step(fj, "Re-run the required check, or report why Claude gave no verdict"))
ERRM = f"<!-- claude-review:error head={H} -->"
OLD = {"id": 5, "user": {"login": "github-actions[bot]"}, "body": ERRM + "\nold"}
RUNS2 = {"workflow_runs": [CRUN["workflow_runs"][0], {**CRUN["workflow_runs"][0], "id": 12, "run_number": 4},
                           {**CRUN["workflow_runs"][0], "display_title": "Code Review: PR #77 into main", "id": 13, "run_number": 9}]}
with tempfile.TemporaryDirectory() as d:
    for label, env, runs, comments, rc_want, want in (
            ("a Claude approval, the run red", {"POST_FILED": "APPROVED"}, RUNS2, [], 0, "rerun 12"),
            ("a Claude approval, the run green", {"POST_FILED": "APPROVED"}, {"workflow_runs": [{**RUNS2["workflow_runs"][1], "conclusion": "success"}]}, [], 0, "none"),
            ("a Claude approval, the run still going", {"POST_FILED": "APPROVED"}, {"workflow_runs": [{**RUNS2["workflow_runs"][1], "status": "in_progress"}]}, [], 0, "none"),
            ("a Claude approval, no run", {"POST_FILED": "APPROVED"}, {"workflow_runs": []}, [], 1, "comment"),
            ("a Claude change request", {"POST_FILED": "CHANGES_REQUESTED", "CLAUDE_VERDICT": "REQUEST_CHANGES"}, RUNS2, [], 0, "none"),
            ("no VERDICT line", {"POST_FILED": "COMMENTED", "CLAUDE_VERDICT": "none"}, RUNS2, [], 1, "comment"),
            ("no VERDICT line, an old error comment", {"POST_FILED": "COMMENTED", "CLAUDE_VERDICT": "none"}, RUNS2, [OLD], 1, "patch"),
            ("Claude unavailable", {"CLAUDE_VERDICT": "unavailable", "CLAUDE_WHY": "the review executor answered HTTP 503", "POST_RESULT": "skipped", "POST_FILED": ""}, RUNS2, [], 1, "comment"),
            ("no socket variable (wait)", {"WAIT_STATE": "unavailable", "WAIT_WHY": "vars.CLAUDE_REVIEW_SOCKET is not set", "CLAUDE_RESULT": "skipped", "POST_RESULT": "skipped"}, RUNS2, [], 1, "comment"),
            ("the Claude job failed", {"CLAUDE_RESULT": "failure", "CLAUDE_VERDICT": "", "POST_RESULT": "skipped"}, RUNS2, [], 1, "comment"),
            ("the post job failed", {"POST_RESULT": "failure", "POST_FILED": ""}, RUNS2, [], 1, "comment"),
            ("the head already reviewed", {"CLAUDE_VERDICT": "reviewed", "POST_RESULT": "skipped"}, RUNS2, [], 0, "none")):
        pd = stub_dir(d, [["GET", "/actions/workflows/code-review.yml/runs", 200, runs], ["POST", "/rerun-failed-jobs", 201, ""],
                          ["GET", "/issues/7/comments", 200, comments], ["POST", "/issues/7/comments", 201, {}], ["PATCH", "/issues/comments/5", 200, {}]])
        base = {"REPO_API": "https://api.github.com/repos/o/r", "PR_NUM": "7", "EVENT_SHA": H, "GH_TOKEN": "<tok-finish>", "RUN_URL": "https://x/run",
                "WAIT_RESULT": "success", "WAIT_STATE": "review", "WAIT_WHY": "", "CLAUDE_RESULT": "success", "CLAUDE_VERDICT": "APPROVE",
                "CLAUDE_WHY": "", "POST_RESULT": "success", "POST_FILED": "", "STUB_DIR": d}
        rc, out = bash(frun, {**base, **env}, pd)
        cs = [c for c in calls(d) if c["m"] != "GET"]
        if want == "none":
            ok = cs == []
        elif want.startswith("rerun"):
            ok = len(cs) == 1 and cs[0]["url"].endswith(f"/actions/runs/{want.split()[1]}/rerun-failed-jobs")
        else:
            body = json.loads(pathlib.Path(cs[0]["data"]).read_text())["body"] if cs and cs[0]["data"] else ""
            ok = len(cs) == 1 and cs[0]["m"] == ("PATCH" if want == "patch" else "POST") and body.startswith(ERRM + "\n") \
                and "stays red" in body and "Tenant review" in body
        ok = ok and rc == rc_want and all("<tok-finish>" not in " ".join(c["args"]) for c in calls(d))
        check(ok, f"K6 the finish job: {label} -> {want}, rc {rc_want} ({rc} {out[-200:]!r})")

# U: the usage line
ul = fn(codex, "usage_line")
with tempfile.TemporaryDirectory() as d:
    rc, out = bash(ul + '\nusage_line codex gpt-deep "" "" 1234 42',
                   {"GITHUB_STEP_SUMMARY": f"{d}/sum", "USAGE_DIR": f"{d}/u", "PR_NUM": "7", "EVENT_SHA": H})
    want = f"review-usage reviewer=codex model=gpt-deep tokens_in= tokens_out= tokens_total=1234 seconds=42 pr=7 head={H}"
    got = pathlib.Path(d, "u/usage.txt").read_text().strip() if pathlib.Path(d, "u/usage.txt").exists() else ""
    check(rc == 0 and got == want and want in pathlib.Path(d, "sum").read_text(), f"U1 the Codex usage line ({rc} {got!r} {out[-200:]!r})")

# S
check(re.match(r"# code-review-template: v5\.(1[7-9]|[2-9]\d)\.\d+ ", SRC) is not None
      and re.match(r"# code-review-on-ci-template: v1\.\d+\.\d+ ", OC) is not None, "S1 the versions: v5.17.0 and v1.0.0 or later")
for nm, txt in (("code-review.yml", SRC), ("code-review-claude.yml", CL), ("code-review-on-ci.yml", OC)):
    check(len(txt.encode()) < CEILING, f"S2 {nm} is {len(txt.encode())} bytes, under {CEILING}")

print(f"\n{'FAILED' if FAILS else 'PASSED'}: code-review v5.17.0 phase 1 tests, {len(FAILS)} failures")
sys.exit(1 if FAILS else 0)
