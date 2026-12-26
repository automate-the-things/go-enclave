"""ci.yml v1.80 (Tenant Agent order 2026-12-03 15:33Z): the merge queue
proof, the gitleaks job and CI Gate's v1.80 classes.

The preflight step `Tested tree and merge queue proof (v1.80)` runs under
bash in a temporary git repository with a fake curl on PATH that answers by
URL; CI Gate's `Fail closed on any non-success` and the gitleaks scan step
run under bash with their `${{ }}` results filled in.

  Q0   the shape: preflight has checks: read and exports tree, mq_skip and
       mq_proof; lint, image, lint-gates, integration, template-harness and
       gitleaks each skip on their own `,<key>,` in mq_skip; integration-image
       (ci-template v1.85.0) skips only when both `,integration-image,` and
       `,integration,` are listed, as its image feeds integration; CI Gate
       needs gitleaks and checks it as `diff`.
  Q1   a pull_request run prints the tested-tree notice and makes no call.
  Q2   a merge_group run, one green PR run of the same tree: every job that
       succeeded there is listed, mq_proof is its id.
  Q3   a job skipped or failed in the PR run (integration on a fast-tier
       PR) is not listed.
  Q4   the PR run recorded another tree: no proof.
  Q5   the PR run's CI Gate did not succeed: no proof.
  Q6   the newest proving run wins; an older one with another tree is
       passed over.
  Q7   a read fails (HTTP 500): no proof, a warning.
  Q8   a head ref that names no pull request, and a run off github.com: no
       proof and no call.
  Q9   two tested-tree annotations on one preflight job: no proof.
  G1   CI Gate on merge_group: a job skipped and listed in mq_skip passes;
       a job skipped and not listed fails.
  G2   CI Gate on pull_request: gitleaks skipped fails; on push it passes.
  G3   mq_skip without mq_proof, or on a pull_request run, proves nothing.
  L1   gitleaks scans only the pull request's commits (HEAD^1..HEAD^2 of
       the merge checkout), with --redact and the pinned binary.
  L2   gitleaks on merge_group scans base_sha..head_sha.
  L3   a range whose commits are missing fails the job.

Run: python3 -I software/templates/github-actions/testdata/merge-queue-proof-tests.py [ci.yml]
"""
import json
import os
import re
import stat
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
CI = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(HERE), ".github", "workflows", "ci.yml")
TEXT = open(CI).read()
FAILS = []


def check(cond, msg):
    print(("ok   " if cond else "FAIL ") + msg)
    if not cond:
        FAILS.append(msg)


def job_block(name):
    i = TEXT.find("\n  " + name + ":\n")
    if i < 0:
        sys.exit("FAIL: no job " + name)
    m = re.compile(r"\n  [a-z][\w-]*:\n").search(TEXT, i + 1)
    return TEXT[i:m.start() if m else len(TEXT)]


def step_script(text, name):
    m = re.search(r"\n      - name: " + re.escape(name) + r"\n(?:        [^\n]*\n|          [^\n]*\n)*?        run: \|\n((?:          [^\n]*\n|\n)*)", text)
    if not m:
        sys.exit("FAIL: no step " + name)
    return "\n".join(line[10:] for line in m.group(1).splitlines()) + "\n"


def step_env(text, name, key):
    i = text.find("      - name: " + name + "\n")
    m = re.search(r"\n          " + re.escape(key) + r": \|\n((?:            [^\n]*\n)+)", text[i:])
    return "\n".join(line[12:] for line in m.group(1).splitlines()) + "\n"


# Q0: shape.
pre = job_block("preflight")
check("      checks: read" in pre, "Q0 preflight has checks: read")
for o in ("tree", "mq_skip", "mq_proof"):
    check(f"      {o}: ${{{{ steps.tree.outputs.{o} }}}}" in pre, f"Q0 preflight exports {o}")
for job, key in (("lint", "lint"), ("image", "image"), ("lint-gates", "lint-gates"),
                 ("integration", "integration"), ("template-harness", "template-harness"),
                 ("gitleaks", "gitleaks")):
    b = job_block(job)
    iff = re.search(r"\n    if: \$\{\{(.*)\}\}", b)
    check(iff is not None and f"!contains(needs.preflight.outputs.mq_skip, ',{key},')" in iff.group(1),
          f"Q0 {job} skips on ',{key},' in mq_skip")
iib = re.search(r"\n    if: \$\{\{(.*)\}\}", job_block("integration-image"))
check(iib is not None and "!(contains(needs.preflight.outputs.mq_skip, ',integration-image,') && contains(needs.preflight.outputs.mq_skip, ',integration,'))" in iib.group(1),
      "Q0 integration-image skips only when it and integration were both proven")
gate = job_block("ci-gate")
needs = re.search(r"needs: \[([^\]]*)\]", gate)
check(needs is not None and "gitleaks" in [s.strip() for s in needs[1].split(",")], "Q0 CI Gate needs gitleaks")
check(re.search(r'check gitleaks +"\$\{\{ needs\.gitleaks\.result \}\}" diff\b', gate) is not None,
      "Q0 CI Gate checks gitleaks as diff")
gl = job_block("gitleaks")
check("github.event_name == 'pull_request' || github.event_name == 'merge_group'" in gl,
      "Q0 gitleaks runs on pull_request and merge_group")
check(re.search(r"GITLEAKS_SHA256: '[0-9a-f]{64}'", gl) is not None and "sha256sum -c -" in gl,
      "Q0 gitleaks is a pinned release whose SHA-256 is checked")
check("persist-credentials: false" in gl and "\n    permissions:\n      contents: read\n" in gl,
      "Q0 gitleaks has a read-only token and keeps no credentials")

TREE_STEP = "Tested tree and merge queue proof (v1.80)"
SCRIPT = step_script(pre, TREE_STEP)
PROOF_JOBS = step_env(pre, TREE_STEP, "MQ_PROOF_JOBS")
SCOPE_JOBS = step_env(pre, TREE_STEP, "MQ_SCOPE_JOBS")   # v1.86.0

FAKE_CURL = r"""#!/bin/bash
out= url=
while [ $# -gt 0 ]; do
  case "$1" in -o) out=$2; shift 2;; -H|-w|--max-time) shift 2;; -*) shift;; *) url=$1; shift;; esac
done
echo "$url" >> "$FAKE_DIR/urls"
case "$url" in
  */pulls/*) f="$FAKE_DIR/pr";;
  */actions/workflows/ci.yml/runs\?*) f="$FAKE_DIR/runs";;
  */actions/runs/*/jobs\?*) id=${url%/jobs\?*}; id=${id##*/}; f="$FAKE_DIR/jobs.$id";;
  */check-runs/*/annotations\?*) id=${url%/annotations\?*}; id=${id##*/}; f="$FAKE_DIR/ann.$id";;
  *) f=/nonexistent;;
esac
# v1.86.0: a job's annotations with no fixture are GitHub's empty list.
case "$url" in */check-runs/*/annotations\?*) [ -f "$f" ] || { printf 200; echo '[]' > "${out:-/dev/null}"; exit 0; };; esac
if [ ! -f "$f" ]; then printf 404; exit 0; fi
head -1 "$f" | tr -d '\n'; tail -n +2 "$f" > "${out:-/dev/null}"
"""

HEAD = "b" * 40
ALL_GREEN = ["Preflight [changed files, schedule guard, architecture gates]", "Lint [lint, build tags]",
             "Devcontainer image [build, test]", "Lint Gates [toolchain image]",
             "Template Harness [hosted, python3]", "Gitleaks [pull request diff]", "CI Gate"]


def git(d, *a):
    return subprocess.run(["git", "-C", d, *a], check=True, capture_output=True, text=True).stdout.strip()


def repo(d):
    git(d, "init", "-q", "-b", "main")
    git(d, "config", "user.email", "t@example.invalid")
    git(d, "config", "user.name", "t")
    open(os.path.join(d, "a.txt"), "w").write("a\n")
    git(d, "add", "-A")
    git(d, "commit", "-qm", "a")
    return git(d, "rev-parse", "HEAD^{tree}")


def run_tree(event="merge_group", server="https://github.com", ref="refs/heads/gh-readonly-queue/main/pr-7-" + "c" * 40,
             pr_code=200, runs=None, jobs=None, ann=None, tree_override=None):
    """runs: (code, [run dicts]); jobs: {id: (code, [(name, conclusion, job id)])};
    ann: {job id: (code, [(title, message)])}; a message 'TREE' is this repo's tree."""
    with tempfile.TemporaryDirectory() as d:
        w = os.path.join(d, "w")
        os.mkdir(w)
        tree = repo(w)
        bindir = os.path.join(d, "bin")
        os.mkdir(bindir)
        p = os.path.join(bindir, "curl")
        open(p, "w").write(FAKE_CURL)
        os.chmod(p, stat.S_IRWXU)
        open(os.path.join(d, "pr"), "w").write(f"{pr_code}\n{json.dumps({'head': {'sha': HEAD}})}\n")
        if runs is not None:
            open(os.path.join(d, "runs"), "w").write(f"{runs[0]}\n{json.dumps({'workflow_runs': runs[1]})}\n")
        for i, (code, js) in (jobs or {}).items():
            open(os.path.join(d, f"jobs.{i}"), "w").write(
                f"{code}\n{json.dumps({'jobs': [{'name': n, 'conclusion': c, 'id': j} for n, c, j in js]})}\n")
        for i, (code, an) in (ann or {}).items():
            body = [{"title": t, "message": (tree_override or tree) if m == "TREE" else m} for t, m in an]
            open(os.path.join(d, f"ann.{i}"), "w").write(f"{code}\n{json.dumps(body)}\n")
        out = os.path.join(d, "output")
        open(out, "w").close()
        env = {"PATH": bindir + ":" + os.environ.get("PATH", "/usr/bin:/bin"),
               "FAKE_DIR": d, "RUNNER_TEMP": d, "GITHUB_OUTPUT": out, "EVENT": event, "SERVER": server,
               "MQ_REF": ref, "GH_RUNS_API": "https://api.github.com/repos/o/r/actions/workflows/ci.yml/runs",
               "GH_REPO_API": "https://api.github.com/repos/o/r", "JOB_TOKEN": "placeholder",
               "MQ_PROOF_JOBS": PROOF_JOBS, "MQ_SCOPE_JOBS": SCOPE_JOBS}
        r = subprocess.run(["bash", "-c", SCRIPT], cwd=w, env=env, capture_output=True, text=True)
        o = dict(l.split("=", 1) for l in open(out).read().splitlines() if "=" in l)
        urls = open(os.path.join(d, "urls")).read().split() if os.path.exists(os.path.join(d, "urls")) else []
    return r.returncode, o, r.stdout + r.stderr, urls, tree


def prun(i, sha=HEAD):
    return {"id": i, "event": "pull_request", "head_sha": sha, "conclusion": "success"}


def jobs_of(names, overrides=None, pre_id=900):
    overrides = overrides or {}
    out = []
    for k, n in enumerate(names):
        jid = pre_id if n.startswith("Preflight [") else pre_id + 1 + k
        out.append((n, overrides.get(n, "success"), jid))
    return out


# Q1
rc, o, log, urls, tree = run_tree(event="pull_request")
check(rc == 0 and f"::notice title=tested-tree::{tree}" in log and not urls and o.get("tree") == tree,
      "Q1 pull_request: tested-tree notice, tree output, no API call")

# Q2
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")])})
check(rc == 0 and o.get("mq_proof") == "11" and o.get("mq_skip") == ",lint,image,lint-gates,template-harness,gitleaks,",
      f"Q2 green PR run of the same tree proves its jobs (got {o.get('mq_skip')!r}, {o.get('mq_proof')!r})")

# Q10 (v1.86.0): a job whose PR run tested an affected-package selection
# (ci-scope `scoped ...`) is never proven; the rest of the run still is. An
# annotation that cannot be read gives no proof at all. CUSTOMIZE: this
# repository's image job runs make build alone and has no MQ_SCOPE_JOBS key,
# so the scoped job here is Lint (902) and a full Lint is proven.
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")]),
                                       902: (200, [("ci-scope", "scoped tests=3/40 tags=- pkgs=./a ./b ./c")])})
check(rc == 0 and o.get("mq_proof") == "11" and o.get("mq_skip") == ",image,lint-gates,template-harness,gitleaks,",
      f"Q10 a scoped Lint is not proven, the rest are (got {o.get('mq_skip')!r})")
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")]),
                                       902: (200, [("ci-scope", "full reason=go.sum")])})
check(rc == 0 and o.get("mq_skip") == ",lint,image,lint-gates,template-harness,gitleaks,",
      f"Q10 a full Lint is proven (got {o.get('mq_skip')!r})")
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")]), 902: (500, [])})
check(o.get("mq_skip") == "" and o.get("mq_proof") == "", f"Q10 an unreadable ci-scope gives no proof (got {o.get('mq_skip')!r})")

# Q3
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]),
                                  jobs={11: (200, jobs_of(ALL_GREEN + ["Integration [integration image]"],
                                                          {"Integration [integration image]": "skipped",
                                                           "Lint Gates [toolchain image]": "skipped"}))},
                                  ann={900: (200, [("tested-tree", "TREE")])})
check(o.get("mq_proof") == "11" and ",integration," not in o.get("mq_skip", "") and ",lint-gates," not in o.get("mq_skip", "")
      and ",lint," in o.get("mq_skip", ""), "Q3 a job skipped in the PR run is not listed")

# Q3b (v1.85.2): integration-image is proven with integration, by its own name.
IT_GREEN = ALL_GREEN + ["Integration image [build once, hand to the jobs]", "Integration [integration image]"]
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(IT_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")])})
check(",integration-image," in o.get("mq_skip", "") and ",integration," in o.get("mq_skip", ""),
      f"Q3b a green integration-image and integration are both listed (got {o.get('mq_skip')!r})")
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]),
                                  jobs={11: (200, jobs_of(IT_GREEN, {"Integration [integration image]": "skipped"}))},
                                  ann={900: (200, [("tested-tree", "TREE")])})
check(",integration-image," in o.get("mq_skip", "") and ",integration," not in o.get("mq_skip", ""),
      "Q3b a skipped integration is not listed beside a green integration-image (the image job then still runs)")

# Q4
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE")])}, tree_override="d" * 40)
check(rc == 0 and o.get("mq_skip") == "" and o.get("mq_proof") == "", "Q4 another tree: no proof")

# Q5
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN, {"CI Gate": "failure"}))},
                                  ann={900: (200, [("tested-tree", "TREE")])})
check(o.get("mq_skip") == "" and o.get("mq_proof") == "", "Q5 CI Gate not success: no proof")

# Q6: run 12 (newest) records another tree, run 11 this tree.
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11), prun(12)]),
                                  jobs={11: (200, jobs_of(ALL_GREEN, pre_id=900)), 12: (200, jobs_of(ALL_GREEN, pre_id=800))},
                                  ann={900: (200, [("tested-tree", "TREE")]), 800: (200, [("tested-tree", "e" * 40)])})
check(o.get("mq_proof") == "11" and any("/runs/12/jobs" in u for u in urls), "Q6 the newest proving run is found, others passed over")

# Q7
rc, o, log, urls, tree = run_tree(runs=(500, []))
check(rc == 0 and o.get("mq_skip") == "" and o.get("mq_proof") == "" and "::warning::" in log, "Q7 a failed read: no proof, a warning")
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))}, ann={900: (500, [])})
check(o.get("mq_skip") == "" and o.get("mq_proof") == "" and "::warning::" in log, "Q7 a failed annotation read: no proof, a warning")

# Q8
rc, o, log, urls, tree = run_tree(ref="refs/heads/main")
check(o.get("mq_skip") == "" and o.get("mq_proof") == "" and not urls, "Q8 a head ref with no PR: no proof, no call")
rc, o, log, urls, tree = run_tree(server="https://forge.example.invalid")
check(o.get("mq_skip") == "" and o.get("mq_proof") == "" and not urls, "Q8 off github.com: no proof, no call")

# Q9
rc, o, log, urls, tree = run_tree(runs=(200, [prun(11)]), jobs={11: (200, jobs_of(ALL_GREEN))},
                                  ann={900: (200, [("tested-tree", "TREE"), ("tested-tree", "TREE")])})
check(o.get("mq_skip") == "" and o.get("mq_proof") == "", "Q9 two tested-tree annotations: no proof")

# G: CI Gate.
GATE = step_script(gate, "Fail closed on any non-success")


def run_gate(results, event, mq_skip="", mq_proof=""):
    s = re.sub(r"\$\{\{ needs\.([\w-]+)\.result \}\}", lambda m: results.get(m.group(1), "success"), GATE)
    env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "FULL_TIER": "true", "NIGHTLY": "false",
           "DRAFT": "false", "SCHEDULE": "false", "SCHEDULE_GUARD": "run", "PROOF": "", "DOCS_ONLY": "false",
           "LINT_GATES_SEL": "true", "INTEGRATION_SEL": "true",
           "PULL": "true" if event == "pull_request" else "false",
           "DIFF_EVENT": "true" if event in ("pull_request", "merge_group") else "false",
           "QUEUE": "true" if event == "merge_group" else "false", "MQ_SKIP": mq_skip, "MQ_PROOF": mq_proof,
           "CODE_SEL": "true", "TOOLCHAIN_HIT": "true", "RUNNER_DOCKER": "", "SERVER_URL": "https://github.com"}
    r = subprocess.run(["bash", "-e", "-c", s], env=env, capture_output=True, text=True)
    return r.returncode, r.stdout + r.stderr


base = {"row": "skipped", "soak": "skipped"}
rc, log = run_gate(dict(base, lint="skipped", image="skipped", gitleaks="skipped"), "merge_group",
                   ",lint,image,gitleaks,", "11")
check(rc == 0 and "SKIP lint (tree tested by pull_request run 11)" in log, "G1 merge_group: listed skips pass")
rc, log = run_gate(dict(base, lint="skipped", image="skipped"), "merge_group", ",lint,", "11")
check(rc != 0 and "FAIL image (skipped)" in log, "G1 merge_group: an unlisted skip fails")
rc, log = run_gate(dict(base, row="success", gitleaks="skipped"), "pull_request")
check(rc != 0 and "FAIL gitleaks (skipped)" in log, "G2 pull_request: gitleaks skipped fails")
rc, log = run_gate(dict(base, gitleaks="skipped"), "push")
check(rc == 0 and "SKIP gitleaks (pull_request and merge_group only)" in log, "G2 push: gitleaks skipped passes")
rc, log = run_gate(dict(base, lint="skipped"), "merge_group", ",lint,", "")
check(rc != 0 and "FAIL lint (skipped)" in log, "G3 mq_skip without mq_proof proves nothing")
rc, log = run_gate(dict(base, row="success", lint="skipped"), "pull_request", ",lint,", "11")
check(rc != 0 and "FAIL lint (skipped)" in log, "G3 mq_skip on a pull_request run proves nothing")

rc, log = run_gate(dict(base, **{"integration-image": "skipped", "integration": "skipped"}), "merge_group",
                   ",integration-image,integration,", "11")
check(rc == 0 and "SKIP integration-image (tree tested by pull_request run 11)" in log, "G4 merge_group: both proven, both skips pass")
rc, log = run_gate(dict(base, **{"integration-image": "skipped", "integration": "skipped"}), "merge_group",
                   ",integration-image,", "11")
check(rc != 0 and "FAIL integration (skipped)" in log, "G4 merge_group: integration skipped and unproven fails")

# L: the gitleaks scan step, with a stub gitleaks that logs its arguments.
SCAN = step_script(gl, "gitleaks (the diff only)")


def run_scan(event, merge_checkout=True, missing=False):
    with tempfile.TemporaryDirectory() as d:
        w = os.path.join(d, "w")
        os.mkdir(w)
        repo(w)
        base_sha = git(w, "rev-parse", "HEAD")
        git(w, "checkout", "-qb", "pr")
        for n in ("p1", "p2"):
            open(os.path.join(w, n), "w").write(n)
            git(w, "add", "-A")
            git(w, "commit", "-qm", n)
        head_sha = git(w, "rev-parse", "HEAD")
        git(w, "checkout", "-q", "main")
        open(os.path.join(w, "m"), "w").write("m")
        git(w, "add", "-A")
        git(w, "commit", "-qm", "main moves")
        main_sha = git(w, "rev-parse", "HEAD")
        if merge_checkout:
            git(w, "merge", "-q", "--no-ff", "-m", "merge", "pr")
        gdir = os.path.join(d, "gitleaks")
        os.mkdir(gdir)
        stub = os.path.join(gdir, "gitleaks")
        open(stub, "w").write('#!/bin/bash\nprintf "%s\\n" "$@" > "$RUNNER_TEMP/args"\n')
        os.chmod(stub, stat.S_IRWXU)
        env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "RUNNER_TEMP": d, "EVENT": event,
               "PR_BASE": base_sha, "PR_HEAD": head_sha,
               "MQ_BASE": ("f" * 40 if missing else base_sha), "MQ_HEAD": head_sha}
        r = subprocess.run(["bash", "-c", SCAN], cwd=w, env=env, capture_output=True, text=True)
        args = open(os.path.join(d, "args")).read().splitlines() if os.path.exists(os.path.join(d, "args")) else []
    return r.returncode, args, r.stdout + r.stderr, base_sha, head_sha, main_sha


rc, args, log, b, h, m = run_scan("pull_request")
check(rc == 0 and args[:1] == ["git"] and "--redact" in args and f"--log-opts=--no-merges {m}..{h}" in args
      and "2 commit(s)" in log, "L1 pull_request: the PR's commits only, redacted")
rc, args, log, b, h, m = run_scan("merge_group", merge_checkout=False)
check(rc == 0 and f"--log-opts=--no-merges {b}..{h}" in args, "L2 merge_group: base_sha..head_sha")
rc, args, log, b, h, m = run_scan("merge_group", merge_checkout=False, missing=True)
check(rc != 0 and not args and "::error::" in log, "L3 missing commits: the job fails, gitleaks never runs")

print(f"merge-queue-proof-tests: {len(FAILS)} failure(s)")
sys.exit(1 if FAILS else 0)
