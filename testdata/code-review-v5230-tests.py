#!/usr/bin/env python3
"""code-review.yml v5.23.0: CODEX_REVIEW=off makes no `codex` job.

  R  the reader of the workflow's fields (CUSTOMIZE) fails on a missing one
  P  the probe step's own script: `off` reads absent with no API call; unset
     or any other value goes on to the reads
  E  the outputs and the review job's condition, evaluated: with `off` the
     review job is skipped on every route and every scope, and the check
     named `Code Review (codex)` is the gate, which runs, never a skipped job
  V  version, changelog, README and Docs Gate name this suite

Run: python3 -I software/templates/github-actions/testdata/code-review-v5230-tests.py
"""
import itertools
import os
import pathlib
import re
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve()
WORKFLOW = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else HERE.parent.parent / "code-review.yml"
SRC = WORKFLOW.read_text()


# CUSTOMIZE: the template's suite reads the workflow with PyYAML, which this
# repository's toolchain image does not have. This reads only the fields the
# suite needs, in only the YAML forms this file uses for them: block mappings,
# plain scalars, `|` and `>-`. Any other form, and anything missing, is an error.
class Unread(Exception):
    pass


def indent_of(line):
    return len(line) - len(line.lstrip(" "))


def mapping(lines, n, what):
    """The block mapping at indent n: {key: (the text after the colon, the lines below it)}."""
    out, below = {}, None
    for line in lines:
        if not line.strip() or indent_of(line) > n:
            if below is not None:
                below.append(line)
            elif line.strip() and not line.lstrip().startswith("#"):
                raise Unread(f"{what}: no key above {line!r}")
            continue
        if line.lstrip().startswith("#"):
            continue
        m = re.fullmatch(r" {%d}([A-Za-z_][A-Za-z0-9_-]*):(?: +(.*))?" % n, line)
        if not m:
            raise Unread(f"{what}: not a key at indent {n}: {line!r}")
        if m[1] in out:
            raise Unread(f"{what}: {m[1]} is there twice")
        below = []
        out[m[1]] = ((m[2] or "").strip(), below)
    if not out:
        raise Unread(f"{what}: empty")
    return out


def need(fields, key, what):
    if key not in fields:
        raise Unread(f"{what}: no {key}")
    return fields[key]


def nested(fields, key, n, what):
    head, below = need(fields, key, what)
    if head and not head.startswith("#"):
        raise Unread(f"{what}.{key}: not a block: {head!r}")
    return below if n is None else mapping(below, n, f"{what}.{key}")


def scalar(fields, key, what):
    head, below = need(fields, key, what)
    what = f"{what}.{key}"
    if head in ("|", ">-"):
        while below and not below[-1].strip():
            below = below[:-1]
        if not below or not below[0].strip():
            raise Unread(f"{what}: an empty block, or one that starts with an empty line")
        n = indent_of(below[0])
        if any(l.strip() and indent_of(l) < n for l in below):
            raise Unread(f"{what}: a line left of the block")
        text = [l[n:] for l in below]
        if head == "|":
            return "\n".join(text) + "\n"
        if any(not l.strip() or l[0] in " \t" for l in text):
            raise Unread(f"{what}: an empty or a deeper line in a folded block")
        return " ".join(text)
    value = re.split(r"(?:^|\s+)#", head, maxsplit=1)[0]
    if not value or value[0] in "'\"[]{}&*!|>%@`" or any(l.strip() and not l.lstrip().startswith("#") for l in below):
        raise Unread(f"{what}: not a plain scalar on one line: {head!r}")
    return value


def read_jobs(src):
    """The fields this suite needs, in the shape yaml.safe_load gives them."""
    top = nested(mapping(src.splitlines(), 0, "the workflow"), "jobs", 2, "the workflow")
    jobs = {}
    for name in top:
        body = nested(top, name, 4, "jobs")
        jobs[name] = {"runs-on": scalar(body, "runs-on", name)}
        for key in {"review": ("if", "name"), "gate": ("if", "name"), "norunner": ("if",)}.get(name, ()):
            jobs[name][key] = scalar(body, key, name)
        if name != "runner":
            continue
        outputs = nested(body, "outputs", 6, name)
        jobs[name]["outputs"] = {k: scalar(outputs, k, "runner.outputs") for k in outputs}
        for key in ("codex_runner", "route"):
            need(outputs, key, "runner.outputs")
        steps = []
        for line in nested(body, "steps", None, name):
            if line.startswith("      - "):
                steps.append(["        " + line[8:]])
            elif steps and (not line.strip() or indent_of(line) >= 8):
                steps[-1].append(line)
            elif line.strip() and not line.lstrip().startswith("#"):
                raise Unread(f"runner.steps: not a step: {line!r}")
        steps = [m for m in (mapping(l, 8, "a runner step") for l in steps) if "id" in m and scalar(m, "id", "a runner step") == "probe"]
        if len(steps) != 1:
            raise Unread(f"runner.steps: {len(steps)} steps with the id probe, want 1")
        env = nested(steps[0], "env", 10, "probe")
        jobs[name]["steps"] = [{"id": "probe", "run": scalar(steps[0], "run", "probe"), "env": {k: scalar(env, k, "probe.env") for k in env}}]
    for name in ("runner", "review", "gate", "norunner"):
        need(jobs, name, "jobs")
    return jobs


JOBS = read_jobs(SRC)
FAILS = []


def check(name, ok, detail=""):
    print(("PASS: " if ok else "FAIL: ") + name)
    if not ok:
        FAILS.append(name)
        print("  " + str(detail)[:600])


# ---- R: the reader refuses a workflow without what the suite reads ----------
def unread(old, new):
    if SRC.count(old) < 1:
        return f"{old!r} is not in the workflow"
    try:
        read_jobs(SRC.replace(old, new))
    except Unread:
        return ""
    return "read without an error"


for what, old, new in (("job", "\n  norunner:\n", "\n  other:\n"), ("step", "\n        id: probe\n", "\n        id: other\n"),
                       ("output", "\n      codex_runner: ", "\n      other: "), ("field", "\n          CODEX_REVIEW: ${{ vars.CODEX_REVIEW }}\n", "\n"),
                       ("runner label", "\n    runs-on: ", "\n    runs-at: "), ("known scalar form", "\n    if: >-\n", "\n    if: >+\n")):
    why = unread(old, new)
    check(f"R1 a workflow with no such {what} is an error", why == "", why)


# ---- P ---------------------------------------------------------------------
STEP = next(s for s in JOBS["runner"]["steps"] if s.get("id") == "probe")


def probe(value):
    with tempfile.TemporaryDirectory() as d:
        b = pathlib.Path(d, "bin")
        b.mkdir()
        curl = b / "curl"
        curl.write_text(f"#!/bin/sh\necho call >> {d}/calls\nexit 22\n")
        curl.chmod(0o755)
        out = pathlib.Path(d, "out")
        out.touch()
        env = {"PATH": f"{b}:{os.environ['PATH']}", "GITHUB_OUTPUT": str(out), "GITHUB_RUN_ID": "500", "GH_API_TOKEN": "x",
               "REPO_API": "https://api.test/repos/o/r", "NO_RUNNER_AFTER": "600", "CODEX_ATTEMPT_JQ": ""}
        if value is not None:
            env["CODEX_REVIEW"] = value
        r = subprocess.run(["bash", "-c", STEP["run"]], cwd=d, env=env, capture_output=True, text=True, timeout=60)
        return r.returncode, out.read_text(), pathlib.Path(d, "calls").exists(), r.stdout + r.stderr


rc, out, called, log = probe("off")
check("P1 off: absent, no API call", rc == 0 and out == "codex_runner=absent\n" and not called, (rc, out, called, log))
for v in (None, "", "on", "OFF", "off "):
    rc, out, called, log = probe(v)
    check(f"P2 {v!r}: the reads go on, and an unread API is present", rc == 0 and out == "codex_runner=present\n" and called, (rc, out, called, log))
check("P3 the step reads the variable", STEP["env"]["CODEX_REVIEW"] == "${{ vars.CODEX_REVIEW }}")


# ---- E: a small evaluator of the expressions these jobs use -----------------
def strip(e):
    e = str(e).strip()
    return e[3:-2].strip() if e.startswith("${{") and e.endswith("}}") else e


FUNCS = {"startsWith": lambda s, x: str(s).lower().startswith(x.lower()), "contains": lambda s, x: x in s}


def ev(expr, ctx):
    toks = re.findall(r"'[^']*'|&&|\|\||==|!=|!|\(|\)|[A-Za-z_][\w.\-*]*|\S", strip(expr))
    py = []
    i = 0
    while i < len(toks):
        t = toks[i]
        if t in ("always", "cancelled") and toks[i + 1:i + 3] == ["(", ")"]:
            py.append("True" if t == "always" else "False")
            i += 3
            continue
        if t in FUNCS and toks[i + 1:i + 2] == ["("]:
            py.append(t)
        elif t in ("true", "false"):
            py.append(t.capitalize())
        elif re.match(r"[A-Za-z_]", t):
            if t not in ctx:
                raise KeyError(t)
            py.append(repr(ctx[t]))
        else:
            py.append({"&&": " and ", "||": " or ", "!": " not "}.get(t, t))
        i += 1
    return eval("".join(py), {"__builtins__": {}, **FUNCS})


EVENTS = [("ready_for_review", ""), ("synchronize", ""), ("labeled", "code-review"), ("labeled", "bug"),
          ("unlabeled", "needs-owner"), ("opened", ""), ("reopened", "")]


def heads(var):
    for (action, label), chosen, probed, code in itertools.product(EVENTS, ("codex", "claude"), ("present", "absent"), ("true", "false")):
        skipped = chosen == "claude"
        ctx = {"vars.CODEX_REVIEW": var, "steps.route.outputs.reviewer": chosen,
               "steps.probe.outputs.codex_runner": "" if skipped else ("absent" if var == "off" else probed),
               "github.server_url": "https://github.com", "github.event_name": "pull_request_target", "github.repository": "o/r",
               "github.event.action": action, "github.event.label.name": label, "github.event.pull_request.draft": False,
               "github.event.pull_request.labels.*.name": ["code-review", "task:ready"], "needs.scope.outputs.trusted": "true",
               "needs.scope.outputs.row": "true", "github.event.pull_request.state": "open", "github.event.pull_request.head.repo.full_name": "o/r",
               "needs.scope.outputs.code": code, "needs.scope.outputs.skip": "", "needs.scope.result": "success"}
        o = JOBS["runner"]["outputs"]
        ctx["needs.runner.outputs.codex_runner"] = ev(o["codex_runner"], ctx)
        ctx["needs.runner.outputs.route"] = ev(o["route"], ctx)
        yield (action, label, chosen, probed, code), ctx


ran = 0
bad = []
for key, ctx in heads("off"):
    if ctx["needs.runner.outputs.route"] != "claude" or ctx["needs.runner.outputs.codex_runner"] != "absent":
        bad.append((key, "route"))
    if ev(JOBS["review"]["if"], ctx):
        bad.append((key, "a codex job"))
    if ev(JOBS["review"]["name"], ctx) == "Code Review (codex)":
        bad.append((key, "a skipped job has the required name"))
    if ev(JOBS["gate"]["name"], ctx) != "Code Review (codex)" or not ev(JOBS["gate"]["if"], ctx):
        bad.append((key, "the gate does not hold the required name"))
    if not ev(JOBS["norunner"]["if"], ctx):
        bad.append((key, "Claude is not started"))
    ran += 1
check(f"E1 off: no codex job, the gate holds the required name and Claude's job runs, in all {ran} cases", ran == 56 and not bad, bad[:5])
on = {v: [bool(ev(JOBS["review"]["if"], c)) for _, c in heads(v)] for v in ("", "on")}
check("E2 unset or another value: a codex job is made where the route is codex", any(on[""]) and on[""] == on["on"], on)
check("E3 the review job alone runs on the codex runner", [n for n, j in JOBS.items() if strip(j.get("runs-on", "")) == "codex"] == ["review"])

# ---- V ---------------------------------------------------------------------
check("V1 the version", re.match(r"# code-review-template: v5\.(2[3-9]|[3-9]\d)\.\d+ ", SRC) is not None)
cl = WORKFLOW.parent / "CHANGELOG-code-review.md"
e = cl.read_text().split("\n# v5.23.0 ", 1) if cl.is_file() else []
check("V2 the changelog entry names this suite", len(e) == 2 and "code-review-v5230-tests.py" in e[1].split("\n# v5.22.0 ")[0])
if HERE.parents[1].name == "github-actions" and HERE.parents[2].name == "templates":
    check("V3 the README names this suite", "testdata/code-review-v5230-tests.py" in (WORKFLOW.parent / "README.md").read_text())
    docs = HERE.parents[4] / ".github" / "workflows" / "docs-ci.yml"
    check("V4 Docs Gate runs this suite", docs.is_file() and "testdata/code-review-v5230-tests.py" in docs.read_text())

print(f"{'ALL PASS' if not FAILS else f'{len(FAILS)} FAILED'} (code-review v5.23.0)")
sys.exit(1 if FAILS else 0)
