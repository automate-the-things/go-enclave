"""Tests of the documentation-only push to main (ci-template
v1.87.0): it runs only the docs checks, and any doubt runs
everything.

  D  the diff step of ci.yml, under bash in real git repositories
  G  the CI Gate step on such a push, and without one
  I  the job and step conditions of ci.yml
  M  the step that marks such a push for release-on-push.yml
  P  the pinned pattern, and no path filter on the push of signatures,
     codeql and toolchain-image

  python3 -I testdata/ci-docs-push-tests.py
"""
import os
import re
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
# CUSTOMIZE (go-enclave): the workflows are this repository's own.
TEMPLATES = os.path.join(os.path.dirname(HERE), ".github", "workflows")
failures = []


def read(name):
    with open(os.path.join(TEMPLATES, name)) as f:
        return f.read()


def check(cond, msg):
    print(("PASS: " if cond else "FAIL: ") + msg)
    if not cond:
        failures.append(msg)


def step(text, name):
    m = re.search(r"\n      - name: " + re.escape(name) + r"\n((?:        [^\n]*\n)*?)        run: \|\n((?:          [^\n]*\n|\n)*)", text)
    return m.group(1), "\n".join(line[10:] for line in m.group(2).splitlines())


CI = read("ci.yml")
PATTERN = re.search(r"^  DOCS_ONLY_PATTERN: '(.*)'$", CI, re.M).group(1)
# CUSTOMIZE (go-enclave): the files under docs/ that a gate reads as its input.
GATE_INPUT = re.search(r"^  DOCS_GATE_INPUT_PATTERN: '(.*)'$", CI, re.M)
GATE_INPUT = GATE_INPUT.group(1) if GATE_INPUT else ""
HEAD_ENV, DIFF = step(CI, "Is every changed file docs or markdown?")
# CUSTOMIZE (go-enclave): release-on-push.yml reads one step of ci.yml's preflight
# job, and names both.
RELEASE = read("release-on-push.yml")
MARKER, PREFLIGHT = (m.group(1) if m else "" for m in (
    re.search(r"^          " + var + r"='(.*)'$", RELEASE, re.M) for var in ("DOCS_STEP", "PREFLIGHT_JOB")))
PREFLIGHT_STEPS = re.split(r"^      - ", re.search(r"^  preflight:\n(.*?)^  toolchain:\n", CI, re.M | re.S).group(1), flags=re.M)[1:]


def runs(name, verdict, docs_push=""):
    """Whether the preflight step called name runs, by its `if:`, after a guard
    step with this verdict and a diff step with this docs_push."""
    found = [x for x in PREFLIGHT_STEPS if x.startswith(f"name: {name}\n")]
    m = re.search(r"^        if: \$\{\{ (.*?) \}\}", found[0], re.M) if len(found) == 1 else None
    if not m:
        return None
    c = m.group(1).replace("steps.guard.outputs.verdict", repr(verdict)).replace("steps.diff.outputs.docs_push", repr(docs_push))
    return eval(c.replace("&&", " and ").replace("||", " or "), {"__builtins__": {}})


def marked(r, verdict):
    """Whether a push whose diff step ended as r gets the marker step."""
    return runs("Is every changed file docs or markdown?", verdict) and runs(MARKER, verdict, r[1].get("docs_push", ""))

# ---- D: the diff step ----------------------------------------------------------
with tempfile.TemporaryDirectory() as root:
    env = {"PATH": os.environ["PATH"], "HOME": root, "GIT_CONFIG_NOSYSTEM": "1",
           "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
           "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"}
    bare, work = os.path.join(root, "remote.git"), os.path.join(root, "work")

    def git(*a, cwd=work):
        return subprocess.run(["git", *a], cwd=cwd, env=env, check=True, capture_output=True, text=True).stdout.strip()

    subprocess.run(["git", "init", "-q", "--bare", "-b", "main", bare], check=True, env=env)
    subprocess.run(["git", "init", "-q", "-b", "main", work], check=True, env=env)
    git("remote", "add", "origin", bare)
    git("config", "uploadpack.allowAnySHA1InWant", "true", cwd=bare)

    def commit(*paths):
        for p in paths:
            full = os.path.join(work, p)
            os.makedirs(os.path.dirname(full), exist_ok=True)
            with open(full, "a") as f:
                f.write("x\n")
            git("add", p)
        git("commit", "-q", "--allow-empty", "-m", " ".join(paths) or "empty")
        git("push", "-q", "origin", "main")
        return git("rev-parse", "HEAD")

    n = 0

    def run(before, sha, event="push", ref="refs/heads/main", held=False, **extra):
        """The step in a fresh checkout of sha: one commit, or, when held, the
        whole history and a remote that no longer answers."""
        global n
        n += 1
        repo, out = os.path.join(root, f"c{n}"), os.path.join(root, f"out{n}")
        subprocess.run(["git", "init", "-q", repo], check=True, env=env)
        git("remote", "add", "origin", "file://" + bare, cwd=repo)
        git("fetch", "-q", *([] if held else ["--depth=1"]), "origin", sha, cwd=repo)
        git("checkout", "-q", sha, cwd=repo)
        if held:
            git("remote", "set-url", "origin", "file://" + os.path.join(root, "gone.git"), cwd=repo)
        open(out, "w").close()
        p = subprocess.run(["bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", DIFF], cwd=repo, capture_output=True, text=True,
                           env={**env, "EVENT": event, "REF": ref, "BEFORE": before, "PUSH_SHA": sha, "READ_TOKEN": "tok",
                                "GITHUB_SERVER_URL": "https://github.com", "GITHUB_OUTPUT": out, "BASE": "", "HEAD": "",
                                "CI_FULL_LABEL": "false", "MERGE_QUEUE": "true", "DOCS_ONLY_PATTERN": PATTERN, "DOCS_GATE_INPUT_PATTERN": GATE_INPUT,
                                "INTEGRATION_PATTERN": ".", "CODE_PATTERN": ".", "LINT_GATES_PATTERN": ".",
                                "CI_COMPONENTS": "", "CI_AFFECTED_ALL_PATTERN": "", **extra})
        return p.returncode, dict(x.split("=", 1) for x in open(out).read().splitlines()), p.stdout + p.stderr

    def docs(r):
        rc, o, _ = r
        return rc == 0 and (o["docs_push"], o["docs_only"], o["lint_gates"], o["integration_paths"]) == ("true", "true", "false", "false")

    def everything(r):
        rc, o, _ = r
        return rc == 0 and (o["docs_push"], o["docs_only"], o["lint_gates"], o["integration_paths"],
                            o["code_paths"], o["go_paths"], o["components"]) == ("false", "false", "true", "true", "true", "true", ",all,")

    a = commit("main.go", "README.md")
    b = commit("README.md", "docs/README.md", "docs/a.png", "sdk/go/NOTES.md")
    c = commit("docs/b.md")
    d = commit("main.go", "docs/b.md")
    e = commit("docs/c.md")
    f = commit()
    git("mv", "main.go", "docs/main.go")
    g = commit()
    r = run(a, b)
    check(docs(r), f"D1 a docs-only push runs the docs checks: {r[1]}")
    check("tok" not in r[2].replace("x-access-token", ""), "D1 the token is not printed")
    check(docs(run(a, c)), "D2 a push of two docs-only commits")
    code = run(b, d)
    for verdict in ("run", "proven"):   # proven: a merge queue run proved the commit
        check(marked(r, verdict) is True, f"M1 the marker step runs on a docs-only push, verdict {verdict}")
        check(marked(code, verdict) is False, f"M2 the marker step is skipped on a code push, verdict {verdict}")
    check(everything(run(b, d)), "D3 a push with one code file runs everything")
    check(everything(run(b, e)), "D4 a push whose last commit is docs and an earlier one is code runs everything")
    check(everything(run(f, g)), "D5 a code file moved into docs/ is a code change (--no-renames)")
    check(everything(run(e, f)), "D6 an empty diff runs everything")
    check(docs(run(d, f)), "D18 a docs commit followed by an empty commit is a documentation push")
    check(everything(run("0" * 40, b)), "D7 no previous commit runs everything")
    check(everything(run("", b)), "D8 an empty event.before runs everything")
    check(everything(run("1" * 40, b)), "D9 a previous commit that cannot be fetched runs everything")
    check(everything(run("--upload-pack=x", b)), "D10 a value that is no commit id runs everything")
    for event in ("merge_group", "schedule", "workflow_dispatch"):
        check(everything(run(a, b, event=event)), f"D11 {event} runs everything")
    check(everything(run(a, b, ref="refs/heads/x")), "D12 a push to another branch runs everything")
    # CUSTOMIZE (go-enclave): a file list larger than a pipe holds, code first. With
    # pipefail, `printf | grep -q` fails when grep stops reading early, and that
    # failure read as "documentation only".
    before = git("rev-parse", "HEAD")
    os.makedirs(os.path.join(work, "docs", "many"))
    for i in range(3000):
        open(os.path.join(work, "docs", "many", f"{i:05d}" + "x" * 120 + ".md"), "w").close()
    git("add", "docs")
    after_docs = commit()
    check(docs(run(before, after_docs)), "D14 a large docs-only push runs the docs checks")
    with open(os.path.join(work, "a.go"), "w") as f:
        f.write("x\n")
    after_code = commit("a.go")
    check(everything(run(before, after_code)), "D14 a large push whose first path is code runs everything")
    # CUSTOMIZE (go-enclave): a gate's input, a quoted name, a commit already held.
    prev = after_code
    for path in ("docs/licence-allowlist", "docs/SPEC.md"):
        sha = commit(path)
        check(everything(run(prev, sha)), f"D15 a push that changes only {path} runs everything")
        prev = sha
    cafe = commit("docs/café.md")
    check(docs(run(prev, cafe)), "D16 a push that changes only docs/café.md is a documentation push")
    prev, cafe = cafe, commit("café.go")
    check(everything(run(prev, cafe)), "D16 a push that changes only café.go runs everything")
    r = run(a, b, held=True)
    check(docs(r) and "fatal:" not in r[2], "D17 a previous commit the checkout holds is not fetched")
    check(everything(run("1" * 40, b, held=True)), "D17 one it lacks and cannot fetch runs everything")
for line in ("REF: ${{ github.ref }}", "BEFORE: ${{ github.event.before }}", "PUSH_SHA: ${{ github.sha }}"):
    check(line in HEAD_ENV, f"D13 the step reads {line}")

# ---- G: CI Gate ----------------------------------------------------------------
gate = CI[CI.index("\n  ci-gate:\n"):]
body = gate[gate.index("          BAD=0\n"):gate.index("          exit $BAD\n")] + "          exit $BAD\n"
body = "\n".join(line[10:] for line in body.splitlines())
JOBS = re.findall(r"^ *check (\S+) +\"\$\{\{ needs\.\S+\.result \}\}\" (\w+)", body, re.M)
check(len(JOBS) >= 11 and "DOCS_PUSH: ${{ needs.preflight.outputs.docs_push == 'true' }}" in gate, f"G0 {len(JOBS)} jobs in CI Gate")


def ci_gate(results, docs_push="true"):
    script = re.sub(r"\$\{\{ needs\.(\S+)\.result \}\}", lambda m: results.get(m.group(1), "skipped"), body)
    env = {"PATH": os.environ["PATH"], "FULL_TIER": "true", "NIGHTLY": "false", "SCHEDULE": "false", "SCHEDULE_GUARD": "run",
           "PROOF": "", "DOCS_ONLY": docs_push, "DOCS_PUSH": docs_push, "LINT_GATES_SEL": "false" if docs_push == "true" else "true",
           "INTEGRATION_SEL": "true", "CODE_SEL": "true", "GO_SEL": "true", "IT_NONE": "false", "PULL": "false", "DIFF_EVENT": "false",
           "QUEUE": "false", "MQ_SKIP": "", "MQ_PROOF": "", "TOOLCHAIN_HIT": "false", "RUNNER_DOCKER": '"ubuntu-latest"',
           "SERVER_URL": "https://github.com"}
    p = subprocess.run(["bash", "-eo", "pipefail", "-c", script], env=env, capture_output=True, text=True)
    return p.returncode, p.stdout + p.stderr


ran = {"preflight": "success", "lint": "success"}
rc, out = ci_gate(ran)
check(rc == 0, f"G1 a docs-only push passes with preflight and Lint alone:\n{out}")
for job in ("preflight", "lint"):
    for result in ("skipped", "failure", "cancelled"):
        check(ci_gate({**ran, job: result})[0] != 0, f"G2 {job} {result} fails a docs-only push")
for job, _ in JOBS:
    check(ci_gate({**ran, job: "failure"})[0] != 0, f"G3 a failed {job} fails a docs-only push")
allrun = {job: "success" for job, _ in JOBS}
for job, kind in JOBS:
    if kind in ("pr", "code", "scoped", "full", "once"):
        check(ci_gate({**allrun, job: "skipped"}, "false")[0] != 0, f"G4 a skipped {job} fails any other push")

# ---- I: the conditions of ci.yml -----------------------------------------------
jobs = dict(re.findall(r"^  ([a-z-]+):\n((?:    .*\n|  *#.*\n|\n)+)", CI.split("\njobs:\n")[1], re.M))


def cond(job):
    m = re.search(r"^    if: (.*)$", jobs[job], re.M)
    return m.group(1) if m else ""


check("docs_push: ${{ steps.diff.outputs.docs_push }}" in jobs["preflight"], "I1 preflight hands docs_push on")
check("needs.preflight.outputs.docs_push != 'true'" in cond("toolchain"), "I2 no toolchain image is built")
# CUSTOMIZE (go-enclave): cross-build, runtimesecret and coverage are listed too.
for job in ("image", "integration-image", "template-harness", "cross-build", "runtimesecret", "coverage"):
    check("needs.preflight.outputs.docs_only != 'true'" in cond(job), f"I3 {job} skips")
check("needs.preflight.outputs.lint_gates != 'false'" in cond("lint-gates"), "I3 lint-gates skips")
check("needs.integration-image.result == 'success'" in cond("integration"), "I3 integration skips with its image job")
# CUSTOMIZE (go-enclave): fips, tpm-swtpm and optee are this repository's full jobs.
for job in ("fips", "tpm-swtpm", "optee"):
    check(" && needs.preflight.outputs.docs_push != 'true'" in cond(job), f"I8 {job} skips")
# Every job CI Gate lists has a case: one listed later must say what a docs-only
# push does with it. preflight and lint run (G1, I4); soak runs on a schedule or
# a dispatch and gitleaks on a pull request or a merge group, never on a push.
COVERED = {"preflight", "lint", "toolchain", "image", "integration-image", "template-harness", "cross-build",
           "runtimesecret", "coverage", "lint-gates", "integration", "fips", "tpm-swtpm", "optee", "soak", "gitleaks"}
check({job for job, _ in JOBS} == COVERED, f"I9 every job in CI Gate has a case: {sorted({job for job, _ in JOBS} ^ COVERED)}")
for job in ("soak", "gitleaks"):
    check("github.event_name == 'push'" not in cond(job) and re.search(r"\(github\.event_name == '(schedule|pull_request)' \|\| github\.event_name == '(workflow_dispatch|merge_group)'\) && ", cond(job)), f"I9 {job} runs on no push")
lint = jobs["lint"]
check("docs_only" not in cond("lint") and "docs_push" not in cond("lint"), "I4 Lint runs")
steps = {re.match(r".*", s).group(0): s for s in re.split(r"^      - (?:name: )?", lint, flags=re.M)[1:]}
for name, s in steps.items():
    s = re.sub(r"^\s*#.*\n", "", s, flags=re.M)  # the last step carries the next job's comments
    sets = 'TOOLCHAIN_IMAGE=' in s and "GITHUB_ENV" in s
    if sets:
        check("needs.preflight.outputs.docs_push != 'true'" in s, f"I5 Lint gets no image on a docs-only push: {name}")
    elif re.search(r"in-toolchain-image\.sh|^ *(?:run: )?make (?!-s)", s, re.M):
        m = re.search(r"^        if: (.*)$", s, re.M)
        check(bool(m) and "env.TOOLCHAIN_IMAGE != ''" in m.group(1), f"I6 a step that needs the image skips without it: {name}")
for name in ("SPEC and ROADMAP agree (roadmap.md §2a)", "Releasability (private patterns)"):
    m = re.search(r"^        if: (.*)$", steps[name], re.M)
    check(not m or "TOOLCHAIN_IMAGE" not in m.group(1), f"I7 the docs check runs: {name}")

# CUSTOMIZE (go-enclave): the two docs checks need no Docker, and nothing is
# published for documentation. A term is a whole `&&` part of the condition.
def terms(c):
    c = re.sub(r"\s+#.*$", "", c)
    return [] if "||" in c else [x.strip() for x in re.sub(r"^\$\{\{|\}\}$", "", c).split("&&")]


for name in ("Reap stale CI image builders", "Create the CI image builder", "Remove the CI image builder"):
    m = re.search(r"^        if: (.*)$", steps[name], re.M)
    check(bool(m) and "needs.preflight.outputs.docs_push != 'true'" in terms(m.group(1)), f"I10 Lint skips the builder step: {name}")
pub = terms(cond("publish-images"))
check("needs.preflight.outputs.docs_push != 'true'" in pub, "I11 publish-images skips")
check(re.search(r"^    needs: preflight\b", jobs["publish-images"], re.M) is not None and "needs.preflight.result == 'success'" in pub
      and not any(f in cond("publish-images") for f in ("always()", "cancelled()", "failure()")), "I12 publish-images runs only after a preflight that succeeded")

# ---- P: one rule everywhere ----------------------------------------------------
check(PATTERN == r"(\.md$|^docs/)", f"P1 the pinned pattern: {PATTERN}")
for name in ("signatures.yml", "codeql.yml", "toolchain-image.yml"):
    # CUSTOMIZE (go-enclave): GitHub matches a path filter against at most 300
    # changed files, so a filter could skip a push that has code in it.
    push = re.search(r"^  push:\n((?:    .*\n)+)", read(name).split("\non:\n")[1], re.M).group(1)
    check("branches: [main]" in push and not re.search(r"^ *[^#\n]*\bpaths", push, re.M), f"P2 {name}: its push to main has no path filter")
for path in ("docs/licence-allowlist", "docs/SPEC.md"):
    check(re.search(GATE_INPUT or "$^", path) is not None and os.path.isfile(os.path.join(os.path.dirname(HERE), path)), f"P4 {path} is a gate's input, and exists")
# CUSTOMIZE (go-enclave): release-on-push.yml tags here, not release-publish.sh. It
# reads the marker step (M) of the CI run's preflight job, both by name.
check(PREFLIGHT != "" and f"    name: {PREFLIGHT}\n" in jobs["preflight"], f"P3 release-on-push.yml reads the preflight job by its name in ci.yml: {PREFLIGHT!r}")
check(MARKER != "" and sum(x.startswith(f"name: {MARKER}\n") for x in PREFLIGHT_STEPS) == 1, f"P3 release-on-push.yml reads the marker step by its name in ci.yml: {MARKER!r}")
check("git diff" not in RELEASE, "P3 release-on-push.yml decides from no diff")

print(f"{len(failures)} failure(s)")
sys.exit(1 if failures else 0)
