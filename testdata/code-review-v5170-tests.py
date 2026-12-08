"""Tests for code-review v5.17.0 (owner ruling 1856, 2026-12-05) and
code-review-claude.yml v1.0.2 (the Tenant Agent's five security requirements).

Codex reviews every PR. While Codex is unavailable, Claude reviews the head in
code-review-claude.yml (a separate pull_request_target workflow), which is off
(CLAUDE_REVIEW) until its token design passes review; off, the head needs a
Claude or Tenant review and no approval is filed. The GPU is out of the review
lanes: no GPU tier, no adopted GPU verdict, no chunk bound; its job runs only
behind REVIEW_GPU (off) and posts an advisory comment. Frontier calls are spent
once per head, on a green CI Gate. Every review writes a usage line.

  V  line 1 of both files, the header entry, the README rows, the conventions
  T  no GPU tier: the guard never reads the GPU comment and has no frontier
     output; the GPU comment's marker is the one GPU_COMMENT_JQ (B4) reads
  A  no GPU verdict is adopted: Codex's steps never skip on a GPU output
  G  the CI Gate wait comes before any Codex login is touched
  M  code-review.yml has no Claude job and writes the Codex-unavailable
     marker the Claude workflow reads (any tier, with a round)
  C  code-review-claude.yml: jobs, needs, if, runner labels, model, permissions
  W  the wait job goes only on the marker and a green CI Gate, and reads no
     GPU review (run with a stubbed curl)
  R  the five requirements: R1 base-branch workflow only, R2 no PR code is
     checked out or run, R3 the claude flags, R4 the container, R5 the token
     in one step, masked, never written out (R4/R5 also run the step and the
     container's script with stubs)
  F  a fork head is refused (run with a stubbed curl)
  P  the fallback post: Claude's approval is reused by the codex guard, a
     legacy GPU fallback approval makes Codex review again; no GPU verdict
     stands in for Claude; the post job never sees the Claude token
  N  the GPU job (behind REVIEW_GPU) is advisory: no summarising pass, no
     chunk bound
  B  a binary file makes the head deep and is named in the review
  D  verdict_of
  U  the usage lines and their artifacts
  S  FALLBACK_MAX_DIFF_BYTES is gone; both files are under the size ceiling

code-review-claude.yml v1.1.0 (v5.17.0 phase 1) replaces the in-job docker run
with one call to a host-side review executor: against v1.1.0, C, W, R, F,
P2-P7 and the Claude half of U print skip lines, and its checks are
code-review-v5170p1-tests.py C and K. A7 and M3 check phase 1's dispatch.

Run: python3 -I software/templates/github-actions/testdata/code-review-v5170-tests.py [code-review.yml [code-review-claude.yml]]
"""
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
WORKFLOW = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else HERE.parent / "code-review.yml"
CLAUDE_WF = pathlib.Path(sys.argv[2]) if len(sys.argv) > 2 else HERE.parent / "code-review-claude.yml"
README = HERE.parent / "README.md"
CONV = HERE.parent.parent.parent / "conventions"
# Names the secret scan would read as assignments, built apart.
ABS_HELPER = "/usr/libexec/" + "claude-token"
REL_HELPER = "claude-" + "token"
OAUTH_VAR = "CLAUDE_CODE_OAUTH_" + "TOKEN"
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


def run_of(stp):
    body = once(r"\n        run: \|\n(.*?)(?=\n\S|\n        [a-z-]+:|\Z)", "\n" + stp + "\n", "a run block")
    return "\n".join(l[10:] if l.startswith(" " * 10) else l for l in body.split("\n"))


def fn(text, name):
    body = once(r"\n(          " + re.escape(name) + r"\(\) \{.*?\n          \}\n)", "\n" + text, f"the function {name}")
    return "\n".join(l[10:] if l.startswith(" " * 10) else l for l in body.split("\n"))


DIE = "die() { echo \"::error::$*\" >&2; exit 1; }\n"


def bash(script, env, path_dir=None, cwd=None):
    e = {"PATH": (f"{path_dir}:" if path_dir else "") + os.environ.get("PATH", "/usr/bin:/bin")}
    e.update(env)
    r = subprocess.run(["bash", "-c", script], capture_output=True, text=True, timeout=120, env=e, cwd=cwd)
    return r.returncode, r.stdout + r.stderr


SRC = WORKFLOW.read_text()
CL = CLAUDE_WF.read_text()
codex = job(SRC, "review")
gpu = job(SRC, "review-opencode")
guard = step(codex, "Check the container, the request, the head and any standing verdict")
post = step(codex, "Post the verdict")
V11 = not CL.startswith("# code-review-claude-template: v1.0.")
wj = job(CL, "wait")
cl = job(CL, "review-claude")
clp = job(CL, "review-claude-post")


def code(text):
    """The text without comment lines."""
    return "\n".join(l for l in text.split("\n") if not l.lstrip().startswith("#"))


# V
check(re.match(r"# code-review-template: v5\.(1[7-9]|[2-9]\d)\.\d+ --", SRC) is not None, "V1 line 1 is v5.17.0 or later")
if V11:
    check(CL.startswith("# code-review-claude-template: v1.1.0 "), "V1 code-review-claude.yml line 1 is v1.1.0 (phase 1, the review executor)")
else:
    check(CL.startswith("# code-review-claude-template: v1.0.2 "), "V1 code-review-claude.yml line 1 is v1.0.2 (off)")
hdr = SRC[: SRC.index("\non:")] if "\non:" in SRC else SRC[:20000]
check(re.search(r"^# v5\.17\.0 \(2026-12-05, owner ruling 1856", hdr, re.M) is not None
      and "testdata/code-review-v5170-tests.py" in hdr, "V2 the header entry names this suite")
check("testdata/code-review-v5170-tests.py" in CL[: CL.index("\non:")], "V2 code-review-claude.yml's header names this suite")
# Local: V3 and V4 read the handbook's README and conventions, which a
# repository's copy (testdata/ at the root) does not carry.
if HERE.parent.parts[-3:] == ("software", "templates", "github-actions"):
    rd = README.read_text()
    check(re.search(r"^\| `code-review\.yml` \| v5\.(1[7-9]|[2-9]\d)\.\d+ \|.* v5\.17\.0 \(owner ruling 1856", rd, re.M) is not None,
          "V3 the README row is v5.17.0 or later and keeps the v5.17.0 entry")
    CLV = "1\\.1\\.0" if V11 else "1\\.0\\.2"
    check(re.search(r"^\| `code-review-claude\.yml` \| v" + CLV + r" \| `\.github/workflows/code-review-claude\.yml` \|", rd, re.M) is not None,
          f"V3 the README has a code-review-claude.yml v{CLV.replace(chr(92), '')} row")
    mu, sr = (CONV / "model-usage.md").read_text(), (CONV / "security-review.md").read_text()
    check("v5.17.0" in mu and "v5.17.0" in sr and "code-review-claude.yml" in mu and "code-review-claude.yml" in sr,
          "V4 model-usage.md §4 and security-review.md §1 state the routing and name code-review-claude.yml")

# T
check("REVIEW_TIER" in guard and "path_tier" not in guard and "gpu_t" not in guard and "frontier" not in code(guard),
      "T1 no GPU tier: REVIEW_TIER picks Codex's model and effort only (B1)")
check('"$GPU_COMMENT_JQ"' not in guard and "opencode-review" not in wj and '"$GPU_COMMENT_JQ"' in gpu, "T3 only the GPU job reads GPU_COMMENT_JQ (B4); the guard never does")
cap = once(r'capture\("(\^<!-- opencode-review:comment [^"]*)"\)', SRC, "the GPU marker in GPU_COMMENT_JQ")
gpost = step(gpu, "Post the opencode review")
check('<!-- opencode-review:comment head=\\($s) verdict=\\($v) tier=\\($t) -->' in gpost,
      "T2 the GPU post writes the marker the guard reads")
pyre = cap.replace("(?<", "(?P<").replace("\\\\", "\\")
for v, t in (("APPROVE", "default"), ("REQUEST_CHANGES", "deep"), ("none", "default")):
    body = f"<!-- opencode-review:comment head={'a' * 40} verdict={v} tier={t} -->\nbody"
    m = re.match(pyre, body)
    check(m is not None and m.group("v") == v and m.group("t") == t, f"T3 GPU_COMMENT_JQ reads verdict={v} tier={t}")
check("outputs.frontier" not in SRC and '"frontier=' not in SRC, "T4 no frontier output or input anywhere")

# A
check('echo "gpu=true"' not in SRC and "skip=no-gpu-verdict" not in SRC, "A1 no GPU verdict is adopted; no no-gpu-verdict skip")
check("steps.guard.outputs.gpu" not in SRC, "A2 no Codex step reads a GPU output")
check('"$WORK/gpu-event"' not in post and "<!-- opencode-review:verdict head=" not in post,
      "A3 the post step never files a GPU verdict")
if V11:
    check('"$WORK/fallback-approved"' not in guard and 'why="it is a GPU approval, never reused' in guard and "frontier" not in code(guard),
          "A4 a GPU approval is never reused and creates no fallback-approved path (B4; code-review-v5170p1-tests.py C1)")
else:
    check("fallback-approved" in guard and "frontier" not in code(guard), "A4 a legacy GPU fallback approval sends Codex back on any tier")
gif = once(r"\n    if: >-?\n(.*?)\n    runs-on:", gpu, "the GPU job's if")
check("(vars.REVIEW_GPU == 'on' || vars.REVIEW_GPU == 'true')" in gif, "A5 the GPU job runs only when REVIEW_GPU is on")
check(re.search(r"^  REVIEW_GPU: \$\{\{ \(vars\.REVIEW_GPU == 'on' \|\| vars\.REVIEW_GPU == 'true'\) && 'on' \|\| 'off' \}\}$", SRC, re.M) is not None,
      "A6 REVIEW_GPU is off unless the variable is on or true (as v5.16.2)")
if V11:
    check("Claude reviews this head in its place (workflow code-review-claude.yml, started)" in SRC
          and "run workflow code-review-claude.yml by hand from the Actions tab" in SRC and "fallback-approved" not in code(SRC),
          "A7 Codex unavailable: the Claude review is started, or the comment says how to start it; no GPU approval stands in")
else:
    check("the GPU review is off (REVIEW_GPU), so $EVENT_SHA needs a Claude or Tenant review; no approval is filed" in SRC,
          "A7 Codex unavailable with Claude off: a Claude or Tenant review, no approval filed (v5.16.2's annotation)")

# G
gi = guard.find("check_name=CI%20Gate")
li = guard.find("codex_unavailable \"the Codex login is not mounted")
check(0 < gi < li, "G1 the CI Gate check comes before the Codex login is read")
check("skip=ci-not-green" in guard and "skip=ci-pending" in guard and "CI_GATE_WAIT" not in code(SRC),
      "G2 v5.17.0 phase 1: CI Gate is read once, never polled (run: code-review-v5170p1-tests.py B3)")
check(guard.find("skip=ci-not-green") < li, "G3 a head with CI Gate not green never reaches Codex")
check("checks: read" in codex, "G4 the codex job may read check runs")

# M
check(re.search(r"\n  review-claude(-post)?:\n", SRC) is None and "CLAUDE_TOKEN" not in SRC and "claude -p" not in SRC,
      "M1 code-review.yml (which also runs on merge_group) has no Claude job and no Claude token")
err = step(codex, "Report a pipeline error on the pull request")
check("TIER: ${{ steps.guard.outputs.tier }}" in err and "ROUND: ${{ steps.guard.outputs.round }}" in err and "FRONTIER" not in err,
      "M2 the error comment knows the review tier and the round")
MK = 'unavail="<!-- codex-review:unavailable head=$EVENT_SHA round=$ROUND tier=$TIER -->"'
if V11:
    check(MK in err and "[[ ${ROUND:-} =~ ^[0-9]+$ ]] || ROUND=0" in err
          and 'case "${TIER:-}" in deep|complex|labelled|default) ;; *) TIER=deep ;; esac' in err and "CLAUDE_REVIEW" not in err,
          "M3 the Codex-unavailable marker is always written on GitHub, the tier and round checked (no CLAUDE_REVIEW switch)")
    check(err.index(MK) < err.index("/actions/workflows/code-review-claude.yml/dispatches"),
          "M3 the step dispatches code-review-claude.yml after the marker (code-review-v5170p1-tests.py C3, K1)")
else:
    check(MK in err and re.search(r'if \[\[ \$\{ROUND:-\} =~ \^\[0-9\]\+\$ \]\]; then\n\s+' + re.escape(MK), err) is not None
          and 'case "${TIER:-}" in deep|complex|labelled|default) ;; *) TIER=deep ;; esac' in err,
          "M3 the Codex-unavailable marker is written on any tier with a round, the tier checked")
    check(err.index('"${CLAUDE_REVIEW:-off}" != on') < err.index(MK), "M3 with Claude off no marker is written")
check('"\\($m)\\n" + (if $un == "" then "" else "\\($un)\\n" end)' in err, "M4 the marker is the comment's second line")


# P
FALLBACK = r'^<!-- codex-review:verdict head=[0-9a-f]{40} round=[0-9]+ -->\n<!-- opencode-review:verdict head='
check(FALLBACK.replace("\\n", "\\\\n") in guard or "opencode-review:verdict head=\")" in guard or
      'round=[0-9]+ -->\\n<!-- opencode-review:verdict head=' in guard, "P1 the guard's fallback-approval rule is in place")

# C, W, R, F, P2-P7: code-review-claude.yml v1.0.x (the in-job docker run).
# v1.1.0 (v5.17.0 phase 1) asks a host-side review executor over a unix socket
# instead; its checks are code-review-v5170p1-tests.py C and K.
if V11:
    for sec in ("C", "W", "R1", "R2", "R3", "R4", "R5", "F", "P2-P7"):
        print(f"skip {sec} code-review-claude.yml v1.0.x checks (v1.1.0: code-review-v5170p1-tests.py C and K)")
else:
    # C
    check(re.search(r"^name: Code Review \(Claude\)\n", CL, re.M) is not None
          and re.search(r'^run-name: "Code Review \(Claude\): PR #', CL, re.M) is not None,
          "C1 the workflow is Code Review (Claude); its run-name is not code-review.yml's (pr-closed.yml and the wait job tell them apart)")
    check("name: Code Review (claude)" in cl and "name: Post the Claude fallback verdict" in clp, "C1 the job names")
    check(re.search(r"\n    needs: wait\n", cl) is not None and "needs: [wait, review-claude]" in clp, "C2 wait, then review-claude, then the post")
    wif = once(r"\n    if: >-\n(.*?)\n    runs-on:", wj, "the wait job's if")
    for need in ("github.server_url == 'https://github.com'", "github.event.pull_request.draft != true",
                 "github.event.pull_request.head.repo.full_name == github.repository",
                 "contains(github.event.pull_request.labels.*.name, 'code-review')",
                 "contains(github.event.pull_request.labels.*.name, 'task:ready')"):
        check(need in wif, f"C3 the wait job's if: holds {need}")
    for j, nm in ((cl, "review-claude"), (clp, "review-claude-post")):
        jif = once(r"\n    if: >-\n(.*?)\n    runs-on:", j, f"{nm}'s if")
        check("needs.wait.outputs.go == 'true'" in jif and "github.event.pull_request.head.repo.full_name == github.repository" in jif,
              f"C3 {nm} runs only on the wait job's go, on a same-repo head")
        check(re.search(r"\n    runs-on: \[self-hosted, linux, x64, claude\]  # CUSTOMIZE: [^\n]*# self-hosted: hardware: ", j) is not None,
              f"C4 {nm} runs-on is [self-hosted, linux, x64, claude] with a hardware: waiver")
    check(re.search(r"\n    runs-on: ubuntu-latest\n", wj) is not None, "C4 the wait job is API reads on a hosted runner")
    check(re.search(r"^  CLAUDE_MODEL: claude-opus-5-5$", CL, re.M) is not None and '--model "$CLAUDE_MODEL"' in cl,
          "C5 the model is claude-opus-5-5")
    check(re.search(r"^permissions: \{\}$", CL, re.M) is not None, "C6 the workflow's default permissions are none")
    perm = once(r"\n    permissions:\n((?:      [^\n]*\n)+)", cl + "\n", "the claude job's permissions")
    check(sorted(perm.split()) == sorted("contents: read pull-requests: read".split()), "C6 the claude job's permissions are read-only")
    wperm = once(r"\n    permissions:\n((?:      [^\n]*\n)+)", wj + "\n", "the wait job's permissions")
    check(all(v == "read" for v in re.findall(r": (\S+)", wperm)), "C6 the wait job's permissions are read-only")
    check(re.search(r"\n    permissions: \{\}\n", clp) is not None, "C6 the post job has no GITHUB_TOKEN permission (it posts with the reviewer token)")
    check(re.search(r"\n  group: \$\{\{ format\('code-review-claude-pr-\{0\}-\{1\}', github\.event\.pull_request\.number, github\.event\.pull_request\.head\.sha\) \}\}\n  cancel-in-progress: false\n", CL) is not None,
          "C7 one run per PR and head; nothing is cancelled")

    # W: the wait job, with a stubbed curl
    wrun = run_of(step(wj, "Wait for the Codex verdict or its unavailable marker"))
    S0 = "b" * 40
    with tempfile.TemporaryDirectory() as d:
        stub = pathlib.Path(d, "bin"); stub.mkdir()
        (stub / "curl").write_text("""#!/bin/bash
    out=""; url=""
    while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift 2 ;; -w|-H|-X|--max-time|--retry|--proto) shift 2 ;; -*) shift ;; *) url=$1; shift ;; esac; done
    case "$url" in
      */pulls/7) printf '{"state":"open","draft":false,"head":{"sha":"%s","repo":{"full_name":"%s"}}}' "$EVENT_SHA" "$LIVE_REPO" > "$out" ;;
      */actions/workflows/*) echo '{"workflow_runs":[]}' > "$out" ;;
      */check-runs*) printf '{"check_runs":[{"name":"CI Gate","status":"completed","conclusion":"%s"}]}' "$CI" > "$out" ;;
      */reviews*'&page=1') cat "$FX/reviews" > "$out" ;;
      */comments*'&page=1') cat "$FX/comments" > "$out" ;;
      *) echo '[]' > "$out" ;;
    esac
    printf 200
    """)
        (stub / "curl").chmod(0o755)
        (stub / "sleep").write_text("#!/bin/sh\nexit 0\n"); (stub / "sleep").chmod(0o755)
        fx = pathlib.Path(d, "fx"); fx.mkdir()

        def gpu_review(v, sha=S0, user="rev"):
            return {"user": {"login": user}, "commit_id": sha, "state": "COMMENTED",
                    "body": f"<!-- opencode-review:comment head={sha} verdict={v} tier=deep -->\nbody"}

        def marker(sha=S0, user="rev", r=3, tier="deep"):
            return {"user": {"login": user}, "body": f"<!-- codex-review:error head={sha} -->\n<!-- codex-review:unavailable head={sha} round={r} tier={tier} -->\nCodex review ..."}

        wbase = {"REPO_API": "https://api.invalid/repos/o/r", "PR_NUM": "7", "EVENT_SHA": S0, "REVIEWER": "rev",
                 "GITHUB_REPOSITORY": "o/r", "HEAD_REPO": "o/r", "LIVE_REPO": "o/r", "GH_READ": "x",
                 "GITHUB_OUTPUT": f"{d}/out", "CLAUDE_WAIT": "600", "POLL": "0", "CI": "success", "FX": str(fx)}
        for label, rv, cm, env, want in (
                ("the marker and CI Gate green, no GPU comment", [], [marker()], {}, "go=true\nround=3"),
                ("the marker on the default tier", [], [marker(tier="default")], {}, "go=true\nround=3"),
                ("the marker on the complex tier", [], [marker(tier="complex")], {}, "go=true\nround=3"),
                ("the marker on the labelled tier", [], [marker(tier="labelled")], {}, "go=true\nround=3"),
                ("a GPU comment is not read (its rejection decides nothing)", [gpu_review("REQUEST_CHANGES")], [marker()], {}, "go=true\nround=3"),
                ("no marker (Codex available or not tried)", [], [], {}, "go=false"),
                ("a marker by another login", [], [marker(user="mallory")], {}, "go=false"),
                ("a marker for another head", [], [marker(sha="c" * 40)], {}, "go=false"),
                ("a marker with an unknown tier", [], [marker(tier="bogus")], {}, "go=false"),
                ("a red CI Gate", [], [marker()], {"CI": "failure"}, "go=false"),
                ("a Claude verdict already on the head", [{"user": {"login": "rev"}, "commit_id": S0, "state": "COMMENTED",
                                                        "body": f"<!-- codex-review:verdict head={S0} round=3 -->\n<!-- claude-review:verdict head={S0} model=claude-opus-5-5 -->"}],
                 [marker()], {}, "go=false")):
            (fx / "reviews").write_text(json.dumps(rv)); (fx / "comments").write_text(json.dumps(cm))
            pathlib.Path(d, "out").write_text("")
            rc, out = bash(wrun, dict(wbase, **env), str(stub))
            got = pathlib.Path(d, "out").read_text().strip()
            check(rc == 0 and got == want, f"W1 {label}: {want.splitlines()[0]} ({rc}: {got!r} {out[-160:]!r})")
        (fx / "reviews").write_text("[]"); (fx / "comments").write_text(json.dumps([marker()]))
        for label, env in (("an event head from a fork", {"HEAD_REPO": "fork/r"}), ("a live head from a fork", {"LIVE_REPO": "fork/r"})):
            pathlib.Path(d, "out").write_text("")
            rc, out = bash(wrun, dict(wbase, **env), str(stub))
            check(rc == 1 and "fork" in out and "go=true" not in pathlib.Path(d, "out").read_text(), f"W2 {label} is refused")

    # R1: the base branch's workflow only
    onb = once(r"\non:\n((?:  [^\n]*\n|\n)*?)(?=\S)", CL, "the on: block")
    check(re.findall(r"^  ([a-z_]+):", onb, re.M) == ["pull_request_target"], f"R1 the only trigger is pull_request_target ({re.findall(r'^  ([a-z_]+):', onb, re.M)})")
    check(re.search(r"^\s*(merge_group|workflow_run|workflow_dispatch|workflow_call|pull_request|push|schedule|issue_comment)\s*:", code(CL), re.M) is None,
          "R1 no merge_group, pull_request, push, workflow_run, workflow_dispatch or workflow_call")
    uses = re.findall(r"uses: (\S+)", code(CL))
    check(uses != [] and all(re.match(r"actions/upload-artifact@[0-9a-f]{40}$", u) for u in uses),
          f"R1 the one action is upload-artifact, pinned by sha; no local or third-party action ({uses})")

    # R2: no PR code is checked out or run; the diff is data
    cc = code(CL)
    check("checkout" not in cc and re.search(r"(^|[\s;&|(])git(\s|$)", cc, re.M) is None, "R2 no actions/checkout and no git")
    check(all(x not in cc for x in ("head.ref", "refs/pull/", "head_ref", "pull_request.head.repo.clone_url", "merge_commit_sha")),
          "R2 no head ref or merge ref is named")
    check(re.search(r"(^|[\s;&|(])(go|make|npm|npx|yarn|pip3?|python3?|bash|node|cargo|mvn|gradle)\s", cc, re.M) is None,
          "R2 no build, test or interpreter command")
    fetch_s = step(cl, "Read the change")
    check('gha "/compare/$BASE_SHA...$EVENT_SHA" application/vnd.github.diff > "$CW/data/change.diff"' in fetch_s,
          "R2 the change is the compare API's diff, written to a data file")
    crun = run_of(step(cl, "Review the change with Claude"))
    check('--mount "type=bind,src=$CW/data,dst=/review,readonly"' in crun, "R2 Claude sees the data directory read-only")

    # R3: the claude flags
    exe = [l for l in CL.split("\n") if re.search(r"\bclaude -p\b", l)]
    check(len(exe) == 1 and exe[0].strip().startswith("exec claude -p "), "R3 claude is called once, by exec in the container")
    ex = exe[0] if exe else ""
    for flag in ("--restricted", "--safe-mode", "--strict-mcp-config", "--tools Read ", "--permission-prompts none",
                 "--disable-slash-commands", "--no-session-persistence", "--output-format json", '--model "$CLAUDE_MODEL"'):
        check(flag in ex, f"R3 claude runs with {flag.strip()}")
    for bad in ("--allowedTools", "--dangerously", "bypassPermissions", "--add-dir", "--setting-sources", "--settings",
                "--mcp-config", "--plugin", "Bash", "Write", "Edit", "WebFetch", "--permission-mode"):
        check(bad not in ex, f"R3 claude runs without {bad}")
    check(re.search(r"--tools Read --", ex) is not None, "R3 Read is the one tool")

    # R4: the container
    dr = once(r"(docker run (?:[^\n]*\\\n)*[^\n]*)", crun, "the docker run")
    for opt in ("--rm", "--pull never", '--network "$CLAUDE_EGRESS_NETWORK"', '--user "$CLAUDE_STEP_UID:$CLAUDE_STEP_GID"',
                "--cap-drop ALL", "--security-opt no-new-privileges", "--read-only", "--tmpfs /tmp:rw,nosuid,nodev,noexec",
                "--pids-limit", "--memory", '"$CLAUDE_REVIEW_IMAGE"'):
        check(opt in dr, f"R4 the container runs with {opt}")
    for bad in ("--privileged", "docker.sock", "--cap-add", "--network host", "--network=host", "--pid ", "--pid=", "--ipc", "--userns",
                "--device", " -v ", "--volume", "--volumes-from", "seccomp=unconfined", "apparmor=unconfined", "--env-file", "-e CLAUDE_CODE"):
        check(bad not in dr, f"R4 the container runs without {bad.strip()}")
    check(re.findall(r"--mount (\S+)", dr) == ['"type=bind,src=$CW/data,dst=/review,readonly"', '"type=bind,src=$CLAUDE_TOKEN_FILE,dst=/run/claude/token,readonly"'],
          "R4 two read-only mounts: the data and the token file, nothing else")
    check("docker.sock" not in cc, "R4 no docker.sock anywhere")
    check('case "$CLAUDE_EGRESS_NETWORK" in ""|host|bridge|none|default) unavailable' in crun
          and "@sha256:[0-9a-f]{64}$ ]]" in crun, "R4 the network must be a named restricted one, the image pinned by digest")

    # R4/R5 run: the step with stubbed docker, sudo, stat and id
    TOK = "sk-ant-oat01-" + "Q" * 40
    with tempfile.TemporaryDirectory() as d:
        stub = pathlib.Path(d, "bin"); stub.mkdir()
        rt = pathlib.Path(d, "rt"); (rt / "claude-review/data").mkdir(parents=True)
        (rt / "claude-review/nonce").write_text("n0nce\n")
        (rt / "claude-review/prompt.md").write_text("review\n")
        tokf = pathlib.Path(d, "tok")
        (stub / "sudo").write_text(f"""#!/bin/bash
    echo "$*" >> "{d}/sudo.log"
    [ "$1" = -n ] || exit 1
    case "$3" in open) cp "{d}/tokv" "{tokf}"; chmod "$(cat "{d}/tokmode")" "{tokf}" ;; close) rm -f "{tokf}" ;; esac
    """)
        (stub / "stat").write_text('#!/bin/sh\necho "$STATV"\n')
        (stub / "id").write_text('#!/bin/sh\ncase "$1" in -u) echo 1000 ;; -g) echo 1000 ;; esac\n')
        (stub / "timeout").write_text('#!/bin/bash\nshift 3\nexec "$@"\n')
        (stub / "docker").write_text(f"""#!/bin/bash
    echo "docker $*" >> "{d}/docker.log"
    env >> "{d}/docker.env"
    case "$1" in
      network) exit 0 ;;
      rm) exit 0 ;;
      run) cat > /dev/null
           printf '{{"is_error":false,"result":"<!-- claude-review:start n0nce -->\\\\nfine\\\\nVERDICT: APPROVE\\\\n<!-- claude-review:end n0nce -->","usage":{{"input_tokens":1,"output_tokens":2}}}}' ;;
    esac
    """)
        for f in ("sudo", "stat", "id", "timeout", "docker"):
            (stub / f).chmod(0o755)
        rbase = {"RUNNER_TEMP": str(rt), "GITHUB_OUTPUT": f"{d}/out", "GITHUB_STEP_SUMMARY": f"{d}/sum", "GITHUB_RUN_ID": "5",
                 "GITHUB_RUN_ATTEMPT": "1", "CLAUDE_MODEL": "claude-opus-5-5", "PR_NUM": "7", "EVENT_SHA": S0,
                 "CLAUDE_TOKEN_HELPER": ABS_HELPER, "CLAUDE_TOKEN_FILE": str(tokf),
                 "CLAUDE_STEP_UID": "2001", "CLAUDE_STEP_GID": "2001", "CLAUDE_EGRESS_NETWORK": "claude-egress",
                 "CLAUDE_REVIEW_IMAGE": "registry.invalid/claude-review@sha256:" + "0" * 64,
                 "STATV": "2001:400"}

        def runstep(tokv=TOK, tokmode="000", **env):
            pathlib.Path(d, "tokv").write_text(tokv + "\n"); pathlib.Path(d, "tokmode").write_text(tokmode)
            for f in ("out", "sum", "sudo.log", "docker.log", "docker.env"):
                pathlib.Path(d, f).write_text("")
            tokf.unlink(missing_ok=True)
            rc, out = bash(crun, dict(rbase, **env), str(stub))
            return rc, out, pathlib.Path(d, "out").read_text(), pathlib.Path(d, "sudo.log").read_text()

        rc, out, o, sl = runstep()
        if os.geteuid() == 0:
            print("skip R5 run (as root a mode-000 file is readable)")
        else:
            check(rc == 0 and "verdict=APPROVE" in o and "body=" in o, f"R4 a sound runner reviews ({rc}: {o[:80]!r} {out[-300:]!r})")
            check(sl.split() == ["-n", "/usr/libexec/claude-token", "open", "-n", "/usr/libexec/claude-token", "close"]
                  or sl.strip().split("\n")[0] == "-n /usr/libexec/claude-token open" and "close" in sl.strip().split("\n")[-1],
                  f"R5 the helper opens the token at the step's start and closes it at its end ({sl.strip()!r})")
            check(not tokf.exists(), "R5 the token file is gone after the step")
            leak = [f for f in ("out", "sum", "docker.log", "docker.env") if TOK in pathlib.Path(d, f).read_text()] + \
                   (["stdout"] if TOK in out else []) + \
                   [str(f) for f in rt.rglob("*") if f.is_file() and TOK in f.read_text(errors="replace")]
            check(leak == [], f"R5 the token is in no output, summary, usage file, docker argument or environment, or the log ({leak})")
        for label, env in (("a host network", {"CLAUDE_EGRESS_NETWORK": "host"}), ("the default bridge", {"CLAUDE_EGRESS_NETWORK": "bridge"}),
                           ("an image by tag", {"CLAUDE_REVIEW_IMAGE": "registry.invalid/claude-review:latest"}),
                           ("the runner's own uid", {"CLAUDE_STEP_UID": "1000"}), ("uid 0", {"CLAUDE_STEP_UID": "0"}),
                           ("a relative helper", {"CLAUDE_TOKEN_HELPER": REL_HELPER}), ("no token file variable", {"CLAUDE_TOKEN_FILE": ""})):
            rc, out, o, sl = runstep(**env)
            check(rc == 0 and "verdict=unavailable" in o and sl == "" and "docker run" not in pathlib.Path(d, "docker.log").read_text(),
                  f"R4 {label}: Claude unavailable before the token is opened")
        for label, env in (("a token file of another owner", {"STATV": "1000:400"}), ("a token file of mode 0440", {"STATV": "2001:440"}),
                           ("a token file the runner uid can read", {"tokmode": "400"})):
            if label.endswith("can read") and os.geteuid() == 0:
                continue
            rc, out, o, sl = runstep(**env)
            check(rc == 0 and "verdict=unavailable" in o and "close" in sl and "docker run" not in pathlib.Path(d, "docker.log").read_text()
                  and not tokf.exists(), f"R5 {label}: refused, the helper closes, no container runs")

    # R5: the container's script, run with sh and a stubbed claude
    inner = once(r"\n          inner='(.*?)'\n", step(cl, "Review the change with Claude"), "the container's script")
    inner = "\n".join(l[10:] if l.startswith(" " * 10) else l for l in inner.split("\n"))
    with tempfile.TemporaryDirectory() as d:
        stub = pathlib.Path(d, "bin"); stub.mkdir()
        (stub / "claude").write_text(f'#!/bin/sh\n[ "${OAUTH_VAR}" = "{TOK}" ] && echo token-ok\n[ -z "${{t+x}}" ] && echo t-unset\necho "args: $*"\n')
        (stub / "claude").chmod(0o755)
        tk = pathlib.Path(d, "token")
        script = inner.replace("/run/claude/token", str(tk))
        check(script != inner, "R5 the container reads the token from /run/claude/token")
        for label, val, rc_want in (("an OAuth token", TOK, 0), ("an API key", "sk-ant-api03-" + "Q" * 40, 64),
                                    ("a token with a quote", "sk-ant-oat01-Q'Q", 64), ("an empty file", "", 64)):
            tk.write_text(val + "\n")
            r = subprocess.run(["sh", "-c", script], capture_output=True, text=True, timeout=30,
                               env={"PATH": f"{stub}:" + os.environ.get("PATH", "/usr/bin:/bin"), "CLAUDE_MODEL": "claude-opus-5-5"})
            if rc_want == 0:
                check(r.returncode == 0 and "token-ok" in r.stdout and "t-unset" in r.stdout and TOK not in r.stdout
                      and r.stderr.strip() == f"::add-mask::{TOK}", f"R5 {label}: masked first, handed to claude's environment only, never on stdout")
            else:
                check(r.returncode == 64 and "token-ok" not in r.stdout and (not val or val not in r.stdout + r.stderr),
                      f"R5 {label} is refused and not echoed")
    check(inner.index("::add-mask::") < inner.index(OAUTH_VAR + "="), "R5 the mask comes before any use")

    # R5: where the token can be
    tok_words = ("CLAUDE_TOKEN_FILE", "CLAUDE_CODE_OAUTH_TOKEN", "/run/claude/token", "CLAUDE_TOKEN_HELPER")
    steps_with = [n for n in re.findall(r"\n      - name: ([^\n]+)", cl) if any(w in step(cl, n) for w in tok_words)]
    check(steps_with == ["Review the change with Claude", "Clean up"]
          and not any(w in step(cl, "Clean up") for w in tok_words[:3]),
          f"R5 the token file is named in one step only; Clean up closes the helper ({steps_with})")
    check(CL.count("${{ vars.CLAUDE_TOKEN_FILE }}") == 1 and "secrets." not in CL, "R5 one step maps the token file; no secret is used")
    check(not any(w in wj + clp for w in tok_words) and "docker" not in clp and "claude -p" not in clp,
          "R5 the wait and post jobs never see the Claude token")
    risky = [l for l in code(cl).split("\n") if any(w in l for w in ("CLAUDE_CODE_OAUTH_TOKEN", "/run/claude/token", '"$t"', "$t;", "$t\n"))
             or ("CLAUDE_TOKEN_FILE" in l and "vars." not in l)]
    bad = [l for l in risky if re.search(r"GITHUB_ENV|GITHUB_OUTPUT|GITHUB_STEP_SUMMARY|\becho\b|\btee\b|set -x|cat ", l)
           and "::add-mask::" not in l and "echo \"the Claude token" not in l and "echo \"::warning::the token helper left" not in l]
    check(bad == [], f"R5 no line with the token writes it to GITHUB_ENV, GITHUB_OUTPUT, the summary or a log ({bad})")
    check("set -x" not in CL, "R5 no trace")
    withs = re.findall(r"\n        with:\n((?:          [^\n]*\n)+)", cl)
    check(all(not any(w in w_ for w in tok_words + ("claude-review/",)) for w_ in withs), "R5 no action input or artifact carries the token or the work files")
    check(re.search(r'trap close EXIT\n\s*sudo -n "\$CLAUDE_TOKEN_HELPER" open', crun) is not None and "close; trap - EXIT" in crun,
          "R5 the close is trapped before the open, and runs as soon as the container ends")

    # F: a fork head is refused before the diff is read
    fetch = run_of(fetch_s)
    with tempfile.TemporaryDirectory() as d:
        stub = pathlib.Path(d, "bin"); stub.mkdir()
        (stub / "curl").write_text("""#!/bin/bash
    out=""; url=""
    while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift 2 ;; -w|-H|-X|--max-time|--retry|--proto) shift 2 ;; -*) shift ;; *) url=$1; shift ;; esac; done
    echo "$url" >> "$LOG"
    case "$url" in
      */pulls/7) printf '{"state":"open","draft":false,"head":{"sha":"%s","repo":{"full_name":"%s"}},"title":"t","body":"b"}' "$EVENT_SHA" "$LIVE_REPO" > "$out" ;;
      */reviews*) echo '[]' > "$out" ;;
      */compare/*) printf 'diff --git a/x b/x\\n' > "$out" ;;
    esac
    printf 200
    """)
        (stub / "curl").chmod(0o755)
        base = {"REPO_API": "https://api.invalid/repos/o/r", "PR_NUM": "7", "EVENT_SHA": S0, "BASE_SHA": "a" * 40,
                "REVIEWER": "rev", "GITHUB_REPOSITORY": "o/r", "RUNNER_TEMP": f"{d}/rt",
                "GH_READ": "x", "GITHUB_OUTPUT": f"{d}/out", "LOG": f"{d}/log"}
        os.mkdir(f"{d}/rt")
        for label, head, live, rc_want, out_want in (
                ("event head from a fork", "fork/r", "o/r", 1, "fork"),
                ("live head from a fork", "o/r", "fork/r", 1, "fork"),
                ("same-repo head", "o/r", "o/r", 0, None)):
            pathlib.Path(d, "out").write_text(""); pathlib.Path(d, "log").write_text("")
            rc, out = bash(fetch, dict(base, HEAD_REPO=head, LIVE_REPO=live), str(stub))
            if out_want:
                check(rc == rc_want and out_want in out and "/compare/" not in pathlib.Path(d, "log").read_text(),
                      f"F1 {label} is refused before the diff is read")
            else:
                dd = pathlib.Path(d, "rt/claude-review/data")
                check(rc == 0 and (dd / "change.diff").exists() and (dd / "pr.md").exists()
                      and sorted(p.name for p in dd.iterdir()) == ["change.diff", "pr.md"]
                      and not pathlib.Path(d, "rt/claude-review/gha.hdr").exists()
                      and "verdict=" not in pathlib.Path(d, "out").read_text(), f"F2 a {label} is read for review, the API header removed ({rc}: {out[-300:]})")

    pp = run_of(step(clp, "Post the fallback verdict"))
    check('mk="<!-- claude-review:verdict head=$s model=claude-opus-5-5 -->"' in pp
          and "opencode-review" not in pp
          and '"<!-- codex-review:verdict head=\\($s) round=\\($r) -->\\n\\($mk)\\n' in pp, "P2 the one fallback marker is Claude's; no GPU verdict marker")
    s = "c" * 40
    claude_body = f"<!-- codex-review:verdict head={s} round=2 -->\n<!-- claude-review:verdict head={s} model=claude-opus-5-5 -->\n## x"
    gpu_body = f"<!-- codex-review:verdict head={s} round=2 -->\n<!-- opencode-review:verdict head={s} -->\n## x"
    check(re.match(FALLBACK, gpu_body) is not None and re.match(FALLBACK, claude_body) is None,
          "P3 a Claude approval is reused; a GPU fallback approval sends Codex back")
    check("success:none) die" in pp and re.search(r"\n *\*\)\n(?: *#[^\n]*\n)* *echo \"::error::Codex and Claude are unavailable on \$s: it needs a Tenant review; no approval is filed \(code-review-claude\.yml v1\.0\.2\)\.\"\n *exit 1 ;;", pp) is not None,
          "P4 no Claude verdict line, or Claude unavailable, posts nothing and ends red (a Tenant review)")
    check("needs-owner" in pp and "task:in-progress" in pp and "retargeted" in pp and "a fork head; nothing is filed" in pp, "P5 the post-time holds")
    check("ROUND: ${{ needs.wait.outputs.round }}" in clp and '[[ $ROUND =~ ^[0-9]+$ ]]' in pp, "P6 the round is the one the marker named")
    check('[ "$(jq -r \'.user.login\' <<<"$got")" = "$REVIEWER" ]' in pp and "load_token" in pp and "ghs_" in pp,
          "P7 the review is filed with the reviewer token and confirmed under the reviewer account")

# N
lib = DIE + 'WORK=$1\n' + fn(gpu, "gpu_chunks")
with tempfile.TemporaryDirectory() as d:
    diff = ""
    for p, n in (("a/one.go", 30), ("a/two.go", 30), ("b/three.go", 30), ("c/big.go", 400)):
        diff += f"diff --git a/{p} b/{p}\n--- a/{p}\n+++ b/{p}\n@@ -0,0 +1,{n} @@\n" + "".join(f"+line {i} of {p}\n" for i in range(n))
    pathlib.Path(d, "change.diff").write_text(diff)
    pathlib.Path(d, "files.txt").write_text("a/one.go\na/two.go\nb/three.go\nc/big.go\n")
    os.mkdir(f"{d}/o")
    r = subprocess.run(["bash", "-c", lib + '\ngpu_chunks "$1/change.diff" "$1/files.txt" "$1/o"', "x", d],
                       capture_output=True, text=True, timeout=60,
                       env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "GPU_CHUNK_BYTES": "2048", "GPU_CHUNK_FILES_BYTES": "16384"})
    n = int(r.stdout.strip() or 0)
    chunks = [pathlib.Path(d, f"o/chunk.{i}.diff").read_bytes() for i in range(1, n + 1)]
    check(r.returncode == 0 and n > 2, f"N1 a diff over GPU_CHUNK_BYTES is cut into chunks ({n})")
    pieces = re.split(rb"(?m)^(?=diff --git )", b"".join(chunks))
    whole, seen = b"", set()
    for pc in (x for x in pieces if x):
        h = pc.split(b"\n", 1)[0]
        if h in seen:  # a later piece of a split file: drop its repeated header and hunk line
            body = pc.split(b"\n@@ ", 1)[1].split(b"\n", 1)[1] if b"\n@@ " in pc else b""
            whole += body
        else:
            seen.add(h); whole += pc
    check(whole == diff.encode(), "N2 the chunks hold the diff whole, in order (less each piece's repeated header)")
    check(all(len(c) <= 2048 for c in chunks), "N3 every chunk is within GPU_CHUNK_BYTES")
    check(pathlib.Path(d, "o/chunk.1.files").read_text().startswith("a/one.go\na/two.go"), "N4 a directory stays together and the chunk lists its paths")
    r = subprocess.run(["bash", "-c", lib + '\ngpu_chunks "$1/change.diff" "$1/files.txt" "$1/o"', "x", d],
                       capture_output=True, text=True, timeout=60,
                       env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "GPU_CHUNK_BYTES": "1000000", "GPU_CHUNK_FILES_BYTES": "16384"})
    check(r.returncode == 0 and r.stdout.strip() == "0", "N5 a diff within the limit is one review")
    r = subprocess.run(["bash", "-c", lib + '\ngpu_chunks "$1/change.diff" "$1/files.txt" "$1/o"', "x", d],
                       capture_output=True, text=True, timeout=60,
                       env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "GPU_CHUNK_BYTES": "0", "GPU_CHUNK_FILES_BYTES": "16384"})
    check(r.returncode != 0, "N6 a bad chunk size fails closed")
gr = step(gpu, "Review the head with opencode")
check("GPU_MAX_CHUNKS" not in SRC and "fold_verdicts" not in SRC and "review_part" not in SRC, "N7 no chunk bound (GPU_MAX_CHUNKS) and no folded chunk verdicts")
check("Advisory only: Codex reviews this head, and this comment is not a verdict of record." in gpost, "N7 the GPU comment says it is advisory only")
check(re.search(r"\n    timeout-minutes: 360\n", gpu) is not None, "N8 the GPU job has GitHub's longest job time")

# B
check('[ -s "$WORK/binaries.txt" ]; then tier=deep' in gpu, "B1 a binary file makes the head deep")
check('--rawfile u "$WORK/binaries.txt"' in gpost, "B2 the GPU review names the binary files")

# D
vlib = DIE + fn(gpu, "verdict_of")
with tempfile.TemporaryDirectory() as d:
    for body, clean, want in (("ok\nVERDICT: APPROVE\n", "1", "APPROVE"),
                              ("ok\nVERDICT: APPROVE\n", "0", "none"),
                              ("No P0 or P1 found.\nVERDICT: APPROVE\n", "1", "APPROVE"),
                              ("P1: bad\nVERDICT: APPROVE\n", "1", "none"),
                              ("x\nVERDICT: REQUEST_CHANGES\n", "0", "REQUEST_CHANGES"),
                              ("VERDICT: APPROVE\nVERDICT: APPROVE\n", "1", "none"),
                              ("VERDICT: APPROVE\nmore\n", "1", "none")):
        pathlib.Path(d, "b.md").write_text(body)
        rc, out = bash(vlib + f'\nverdict_of "{d}/b.md" {clean} 2>/dev/null', {"EVENT_SHA": "x"})
        check(out.strip().split("\n")[-1] == want, f"D1 {body!r} clean={clean} -> {want}")

# U
ul = DIE + fn(gpu, "usage_line")
with tempfile.TemporaryDirectory() as d:
    rc, out = bash(ul + '\nusage_line gpu review-q8 "" "" "" 42',
                   {"GITHUB_STEP_SUMMARY": f"{d}/sum", "USAGE_DIR": f"{d}/u", "PR_NUM": "7", "EVENT_SHA": "e" * 40})
    want = f"review-usage reviewer=gpu model=review-q8 tokens_in= tokens_out= tokens_total= seconds=42 pr=7 head={'e' * 40}"
    check(rc == 0 and pathlib.Path(d, "sum").read_text().strip() == want and pathlib.Path(d, "u/usage.txt").read_text().strip() == want,
          "U1 the GPU usage line goes to the job summary and the artifact file")
if V11:
    print("skip U2 the Claude usage line (v1.1.0: code-review-v5170p1-tests.py K)")
else:
    uj = once(r"l=\$\(jq -r (.*?) \"\$CW/out.json\"\)", crun, "the Claude usage line")
    with tempfile.TemporaryDirectory() as d:
        pathlib.Path(d, "o.json").write_text(json.dumps({"result": "x", "is_error": False, "usage": {
            "input_tokens": 10, "cache_creation_input_tokens": 5, "cache_read_input_tokens": 100, "output_tokens": 20}}))
        rc, out = bash(f'jq -r {uj} "$F"', {"F": f"{d}/o.json", "CLAUDE_MODEL": "claude-opus-5-5", "secs": "9", "PR_NUM": "7", "EVENT_SHA": "f" * 40})
        check(out.strip() == f"review-usage reviewer=claude model=claude-opus-5-5 tokens_in=115 tokens_out=20 tokens_total=135 seconds=9 pr=7 head={'f' * 40}",
              f"U2 the Claude usage line counts tokens in and out ({out.strip()[:200]})")
    check('>> "$GITHUB_STEP_SUMMARY"; mkdir -p "$USAGE_DIR"; printf \'%s\\n\' "$l" > "$USAGE_DIR/usage.txt"' in crun,
          "U2 the Claude usage line goes to the job summary and the artifact file")
check('usage_line codex "$MODEL"' in post, "U3 the Codex post writes a usage line")
for j, name, art in ((gpu, "Keep the review's usage line", "review-usage-gpu-"),
                     (codex, "Keep the Codex review's usage line", "review-usage-codex-"),
                     (cl, "Keep the Claude review's usage line", "review-usage-claude-"))[: 2 if V11 else 3]:
    st = step(j, name)
    check("actions/upload-artifact@" in st and f"name: {art}${{{{ github.run_id }}}}-${{{{ github.run_attempt }}}}" in st,
          f"U4 the artifact {art}<run>-<attempt>")
if V11:
    print("skip U4 the Claude artifact (v1.1.0: code-review-v5170p1-tests.py K)")
else:
    check("path: ${{ runner.temp }}/review-usage-claude/usage.txt" in step(cl, "Keep the Claude review's usage line"),
          "U4 the Claude artifact is the usage file alone")

# S
check("FALLBACK_MAX_DIFF_BYTES" not in SRC.split("\non:", 1)[-1], "S1 FALLBACK_MAX_DIFF_BYTES is no longer a limit")
for nm, txt in (("code-review.yml", SRC), ("code-review-claude.yml", CL)):
    size = len(txt.encode())
    check(size < CEILING, f"S2 {nm} is {size} bytes, under {CEILING}")

print(f"\n{'FAILED' if FAILS else 'PASSED'}: code-review v5.17.0 tests, {len(FAILS)} failures")
sys.exit(1 if FAILS else 0)
