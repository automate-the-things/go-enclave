"""Tests for ci-template v1.61 (the Tenant Agent's 11:34Z order, 11-27, item 2):
the workflow concurrency group puts each push to main in its own group,
`main-push-{sha}`, so a merge never cancels the main run in progress. A pull
request keeps its ref group (a newer head cancels the older run), a schedule
run keeps `schedule-{repository}` and a workflow_dispatch run on main keeps
`main-workflow_dispatch`. The group expression is read from ci.yml and
evaluated here for each event:

  python3 -I software/templates/github-actions/testdata/concurrency-group-tests.py
"""
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
CI = os.path.join(os.path.dirname(HERE), ".github", "workflows", "ci.yml")
failures = []


def check(cond, msg):
    if not cond:
        failures.append(msg)


def group_expr(text):
    m = re.search(r"\nconcurrency:\n  group: \$\{\{ github\.workflow \}\}-\$\{\{ (.*) \}\}\n  cancel-in-progress: (.*)\n", text)
    return (m.group(1), m.group(2)) if m else (None, None)


def evaluate(expr, ctx):
    """GitHub's && / || select a value: a && b is b when a is truthy, and
    a || b is a when a is truthy. Python's and / or do the same."""
    py = re.sub(r"format\('([^']*)', github\.([a-z_]+)\)",
                lambda m: repr(m.group(1).replace("{0}", ctx[m.group(2)])), expr)
    py = re.sub(r"github\.([a-z_]+) == '([^']*)'",
                lambda m: repr(ctx[m.group(1)] == m.group(2)), py)
    py = re.sub(r"github\.([a-z_]+)", lambda m: repr(ctx[m.group(1)]), py)
    py = py.replace("&&", " and ").replace("||", " or ")
    return eval(py, {"__builtins__": {}})


def main():
    text = open(CI).read()
    expr, cancel = group_expr(text)
    check(expr is not None, "C0 concurrency group not found in ci.yml")
    if expr is None:
        return
    # v1.81: an expression, false on push, merge_group and schedule (ci-v181-tests.py part C).
    check(cancel == "${{ github.event_name != 'push' && github.event_name != 'merge_group' && github.event_name != 'schedule' }}",
          f"C0 cancel-in-progress is v1.81's expression, got {cancel!r}")
    base = {"repository": "o/r", "sha": "aaa111", "ref": "refs/heads/main", "event_name": "push"}

    def g(**kw):
        ctx = dict(base, **kw)
        return evaluate(expr, ctx)

    a, b = g(sha="aaa111"), g(sha="bbb222")
    check(a == "main-push-aaa111", f"C1 push to main groups by sha, got {a!r}")
    check(a != b, "C2 two pushes to main share no group, so the newer never cancels the older")
    pr1 = g(event_name="pull_request", ref="refs/pull/7/merge", sha="c1")
    pr2 = g(event_name="pull_request", ref="refs/pull/7/merge", sha="c2")
    check(pr1 == pr2 == "refs/pull/7/merge", f"C3 a pull request's heads share its ref group, got {pr1!r} {pr2!r}")
    s = g(event_name="schedule")
    check(s == "schedule-o/r", f"C4 a schedule run's group is schedule-{{repository}}, got {s!r}")
    d1, d2 = g(event_name="workflow_dispatch", sha="d1"), g(event_name="workflow_dispatch", sha="d2")
    check(d1 == d2 == "main-workflow_dispatch", f"C5 a workflow_dispatch run on main keeps main-workflow_dispatch, got {d1!r}")
    check(a != d1 and a != s, "C6 a main push group is shared with no dispatch or schedule run")
    bp = g(ref="refs/heads/row/9-x", sha="e1")
    check(bp == "refs/heads/row/9-x", f"C7 a push off main keeps its ref group, got {bp!r}")


main()
for f in failures:
    print("FAIL", f)
print(f"concurrency-group-tests: {'FAILED' if failures else 'ok'} ({len(failures)} failures)")
sys.exit(1 if failures else 0)
