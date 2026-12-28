"""code-review-not-code-read-tests.py -- this repository's own check of the
not-code list in .github/workflows/code-review.yml.

  R. cr_not_code_re reads .github/ci-template-data.json through the contents
     API, whose base64 is wrapped every 60 characters. Wrapped content is read
     like unwrapped content; an answer that is unread, malformed or over-broad
     still makes every changed file code.
  L. NON_CODE_PATHS names documentation, the changelog and licence texts only.
     Code, build and CI files, dependency manifests, test data and the
     instructions agents follow are code, so a model reads them.

NOT_CODE_SH and NON_CODE_PATHS are read out of the workflow and run under bash
and jq against a curl stub. Nothing reaches the network.

Run: python3 -I testdata/code-review-not-code-read-tests.py [workflow]
"""
import base64
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
WORKFLOW = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else HERE.parent / ".github" / "workflows" / "code-review.yml"
SRC = WORKFLOW.read_text()
BASE = "a" * 40
EVERY_FILE_IS_CODE = "^$"
FAILS = []


def check(ok, what):
    print(("ok   " if ok else "FAIL ") + what)
    if not ok:
        FAILS.append(what)


def only(rx, what):
    found = re.findall(rx, SRC, re.M)
    if len(found) != 1:
        print(f"FATAL: {what} found {len(found)} times in {WORKFLOW}, want 1")
        sys.exit(9)
    return found[0]


NON_CODE = only(r"^  NON_CODE_PATHS: '([^']*)'$", "NON_CODE_PATHS")
SHELL = "".join(line[4:] for line in only(r"^  NOT_CODE_SH: \|\n((?:^    .*\n|^\n)+)", "NOT_CODE_SH").splitlines(True))

# The stub answers every request with $STATUS and copies $BODY to the -o file.
STUB = r"""
curl() {
  local out=''
  while [ $# -gt 0 ]; do
    case "$1" in -o) out=$2; shift ;; esac
    shift
  done
  cp "$BODY" "$out"
  printf '%s' "$STATUS"
}
"""


def answer(document, wrapped=True, status="200"):
    """The list cr_not_code_re prints when the API answers with document."""
    raw = document if isinstance(document, bytes) else json.dumps(document).encode()
    text = base64.b64encode(raw).decode()
    if wrapped:
        text = "".join(text[i:i + 60] + "\n" for i in range(0, len(text), 60))
    with tempfile.TemporaryDirectory() as d:
        body = os.path.join(d, "body.json")
        with open(body, "w") as f:
            json.dump({"content": text, "encoding": "base64"}, f)
        r = subprocess.run(["bash", "-c", STUB + SHELL + '\ncr_not_code_re "$BASE_SHA" -H x'], capture_output=True, text=True,
                           env={"PATH": os.environ["PATH"], "TMPDIR": d, "FORGE": "github", "REPO_API": "https://api.invalid",
                                "NON_CODE_PATHS": NON_CODE, "BODY": body, "STATUS": status, "BASE_SHA": BASE})
    return r.stdout.strip() if r.returncode == 0 else f"exit {r.returncode}: {r.stderr}"


# Longer than one base64 line, as the real file is.
DATA = {"note": "x" * 200}
LISTED = dict(DATA, review_not_code_paths=[r"^gen/tables/[^/]+\.txt$"])

for wrapped in (True, False):
    how = "wrapped" if wrapped else "unwrapped"
    check(answer(DATA, wrapped) == NON_CODE, f"R1 {how} base64, no list of its own: NON_CODE_PATHS")
    check(answer(LISTED, wrapped) == NON_CODE + r"|^((^gen/tables/[^/]+\.txt$))$", f"R2 {how} base64, a valid list: added to NON_CODE_PATHS")
    for what, document in (("a pattern that is not anchored", dict(DATA, review_not_code_paths=["gen/"])),
                           ("a pattern that matches anything", dict(DATA, review_not_code_paths=["^.*$"])),
                           ("a list that is not a list", dict(DATA, review_not_code_paths="^gen/x$")),
                           ("a document that is not JSON", b"{" * 200)):
        check(answer(document, wrapped) == EVERY_FILE_IS_CODE, f"R3 {how} base64, {what}: every file is code")
check(answer(DATA, status="404") == NON_CODE, "R4 no data file (404): NON_CODE_PATHS")
for status in ("403", "500", "000"):
    check(answer(DATA, status=status) == EVERY_FILE_IS_CODE, f"R5 status {status}: every file is code")

for path in ("docs/SPEC.md", "docs/sealing/api.md", "README.md", "backends/tpm/README.md", "CHANGELOG.md", "changelog.d/sealing.md",
             "LICENSE", "NOTICE"):
    check(re.search(NON_CODE, path) is not None, f"L1 {path} is not code")
for path in ("sealer.go", "Makefile", "build/docker/devcontainer/Dockerfile", "build/docker/devcontainer/compose.yaml", "scripts/ci-mask-lan.sh",
             "scripts/ci-affected.py", ".github/workflows/ci.yml", ".github/workflows/code-review.yml", ".github/CODEOWNERS",
             ".github/sensitive-paths", ".github/dependabot.yml", ".github/ci-template-data.json", ".golangci.yml", ".trivyignore", ".trivy-version",
             ".gitignore", "go.mod", "go.sum", "backends/tpm/go.mod", "testdata/ci_data.py", "testdata/code-review-v5220-tests.py",
             "testdata/fuzz/FuzzOpen/seed", "docs/licence-allowlist", "docs/x.sh", "docs/x.json", "AGENTS.md", "CLAUDE.md"):
    check(re.search(NON_CODE, path) is None, f"L2 {path} is code")

if FAILS:
    print(f"{len(FAILS)} failed")
    sys.exit(1)
print("code-review-not-code-read-tests: all checks passed")
