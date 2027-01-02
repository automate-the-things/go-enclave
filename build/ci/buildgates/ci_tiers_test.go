package buildgates

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// CI runs in three tiers (ci-template v1.30). The PR tier runs on every
// event; the full tier runs on every event but a pull_request (a
// workflow_dispatch only on main), and on a PR labeled `ci:full` (from its
// next push or update-branch: a label event starts no run; v1.67 restores
// this after v1.41 ran it on every PR); the nightly tier runs on the
// schedule and on workflow_dispatch. A draft pull request runs no job
// (v1.26): since v1.67 preflight runs and its hold step holds the draft
// (verdict `held`), every other job skips on the guard's verdict, and CI
// Gate reports it HELD; a draft that preflight did not hold still fails the
// gate, so no skipped gate reads as passed. A PR whose every changed file is
// docs skips the `code` jobs, and the lint-gates job (v1.27.0), the
// repository's own gates, is `scoped` to LINT_GATES_PATTERN (v1.30). CI
// Gate, the one required check, needs every job but publish-images and
// names each one in a
// `check <job> <result> <tier>` line; its check() lets a skip pass only when
// the run did not select the job's tier, the PR was docs-only (code), no file
// matched (scoped), or the schedule guard proved the tree. These tests hold
// ci.yml's jobs, `if:`s and gate tags to one another, so a job cannot be
// added, moved between tiers or dropped from the gate without the rest
// following: a PR-tier job given an `if:` would be skipped and fail the gate,
// and a full-tier job tagged `pr` would fail every plain PR, but a full job
// with a looser `if:` or an untagged gate line would pass quietly.
//
// Every workflow that runs on pull_request also cancels the superseded run of
// its ref (devops §9b), and three schedules exist: ci.yml's,
// which runs the full tier and Soak weekly, nightly.yml's daily slot, and
// automerge.yml's 30-minute sweep (automerge v13.6, the template's); no
// other workflow has a schedule.

const (
	ciWorkflowFile = ".github/workflows/ci.yml"
	ciGateJob      = "ci-gate"
	// ciGateRunner is the gate's runs-on (v1.48): on github.com the runner
	// preflight picked, a GitHub-hosted one unless it says otherwise. The gate
	// uses no action (no checkout, no toolchain) and carries summary.sh inline.
	ciGateRunner = `${{ github.server_url == 'https://github.com' && fromJSON(needs.preflight.outputs.runner || '"ubuntu-latest"') || 'ci-gate' }}`
	// gateIf is the gate's `if:` (v1.29.3): on a schedule run the guard's
	// `busy` skips it, so a nightly never posts a green gate. v1.53: always()
	// on a pull request, the not-canceled check on every other event, so a
	// superseded main run posts a skipped gate, not a failed one. v1.64: a
	// merge_group run takes always() as a pull request does, so a queue run
	// stopped by cancellation posts a failing gate, never a skip. v1.67: when
	// the repository variable CI_MERGE_QUEUE is `true` a pull request takes
	// the not-canceled check; the merge_group run keeps always(). v1.73:
	// under the merge queue a draft pull request's held run skips the gate.
	gateIf = "${{ ((github.event_name == 'merge_group' || (startsWith(github.event_name, 'pull_request') && vars.CI_MERGE_QUEUE != 'true')) && always() || !cancelled()) && (github.event_name != 'schedule' || needs.preflight.outputs.verdict != 'busy') && " + gateDraftSkip + " }}" //nolint:misspell // cancelled() is the GitHub Actions expression function
	// gateDraftSkip (v1.73) skips CI Gate only on a draft's held
	// pull_request run under the merge queue.
	gateDraftSkip = "!(github.event_name == 'pull_request' && vars.CI_MERGE_QUEUE == 'true' && needs.preflight.result == 'success' && needs.preflight.outputs.verdict == 'held' && startsWith(needs.preflight.outputs.hold, 'draft'))" //nolint:misspell // GitHub Actions expression function cancelled()
	// gateCheckFunc opens the gate's check() (v1.30), which judges each job's
	// result against its tier.
	gateCheckFunc = "check() {"
	// gateHeldStep is CI Gate's first step since v1.70: it reports a held
	// pull request run, passing only under the merge queue, and the check()
	// step runs only when it skipped (gateCheckIf).
	gateHeldStep = "Report a held run (v1.70)"
	gateCheckIf  = "${{ steps.held.outcome == 'skipped' }}"
	// fullTierIf is ci.yml's workflow-level CI_FULL_TIER (v1.30), which the
	// gate's FULL_TIER reads. v1.67: true on every event but a dispatch off
	// main and ci/deps-bump, and on a pull request only when it is labeled
	// ci:full (v1.41 ran the full tier on every pull request).
	fullTierIf = "${{ (" + termFull + ") && (" + termPRFull + ") }}"
	// draftIf is the `if:` that skips a job on a draft pull request (v1.26),
	// which every PR-tier job carries or inherits through `needs:`.
	draftIf = "${{ !github.event.pull_request.draft }}"
	// fullTierJobIf is the `if:` a full-tier job carries (v1.26): the full
	// tier (v1.67: CI_FULL_TIER's two terms), never on a draft, ci:full or
	// not, and only on the schedule guard's run verdict (#277).
	fullTierJobIf = "${{ (" + termFull + ") && (" + termPRFull + ") && " + termDraft + " && " + termRun + " && " + termDocsPush + " }}"
	// guardedPRJobIf is the `if:` of a PR-tier job that reads nothing from
	// the changes job: never on a draft, and only on the guard's run verdict.
	guardedPRJobIf = "${{ " + termDraft + " && " + termRun + " }}"
	// gateDraftEnv is the gate's DRAFT value, and gateDraftCheck the guard
	// that fails the gate on a draft before it reads any result.
	gateDraftEnv   = "${{ github.event.pull_request.draft == true }}"
	gateDraftCheck = `[ "${DRAFT}" = true ]`
	// lintGatesJob is the v1.27.0 job that runs the repository's own gates.
	lintGatesJob = "lint-gates"
	// lintJob is the v1.30 job that runs lint, moved from the image job.
	lintJob = "lint"
	// preflightJob is the v1.34 job that holds the schedule guard (v1.29.3),
	// whose verdict gates the guarded jobs, the changed-files step that sets
	// the path scopes, and the architecture gates.
	preflightJob = "preflight"
	// scheduleGuardJob and changesJob are the jobs whose outputs the guard
	// and the path scopes come from: both are preflightJob since v1.34.
	scheduleGuardJob = preflightJob
	changesJob       = preflightJob
	// publishJob is the one job outside the gate (v1.30); its if holds
	// publishGuard, so on github.com it runs only where the repository
	// variable RELEASE_RUNNER says a `release` runner serves it (v1.49).
	publishJob = "publish-images"
	// publishGuard is the template's term that skips publishJob on github.com
	// (v1.77: always; toolchain-image.yml publishes to ghcr.io there, and
	// RELEASE_RUNNER no longer brings it back).
	publishGuard = "github.server_url != 'https://github.com'"
	// fullTierEnv is the gate's FULL_TIER value.
	fullTierEnv = "${{ env.CI_FULL_TIER }}"
	// nightlyTierIf is the gate's NIGHTLY value.
	nightlyTierIf = "${{ github.event_name == 'schedule' || github.event_name == 'workflow_dispatch' }}"
	// refConcurrencyGroup is ci.yml's group (v1.61): keyed by ref, so a PR's
	// newer run cancels the older; by commit for a push to main, so no later
	// push cancels an earlier commit's run; by event for any other run on
	// main; and by repository on a schedule (v1.30).
	refConcurrencyGroup = "${{ github.workflow }}-${{ github.event_name == 'schedule' && format('schedule-{0}', github.repository) || github.ref == 'refs/heads/main' && github.event_name == 'push' && format('main-push-{0}', github.sha) || github.ref == 'refs/heads/main' && format('main-{0}', github.event_name) || github.ref }}"
	// prOnlyCancel is v1.81's cancel-in-progress: true on a pull request
	// only, false on a push, on merge_group and on schedule.
	prOnlyCancel = "${{ github.event_name != 'push' && github.event_name != 'merge_group' && github.event_name != 'schedule' }}"
	// mainEventConcurrencyGroup is the v1.53 group, one per event on main.
	// A pull_request workflow other than ci.yml may still carry it.
	mainEventConcurrencyGroup = "${{ github.workflow }}-${{ github.event_name == 'schedule' && format('schedule-{0}', github.repository) || github.ref == 'refs/heads/main' && format('main-{0}', github.event_name) || github.ref }}"
	// ciSchedule is the one CI schedule, ci.yml's weekly cron: Tuesday night,
	// 04:00 UTC Wednesday.
	ciSchedule = "0 4 * * 3"
	// nightlyWorkflowFile runs on its own daily cron, nightlySchedule, by the
	// owner order of 2026-11-22 that the Nightly workflow run automatically.
	nightlyWorkflowFile = ".github/workflows/nightly.yml"
	nightlySchedule     = "25 5 * * *"
)

// The terms a job's `if:` is built from (v1.30), each without its outer
// parentheses: a tier's required terms, and the two any job may add.
// termPRFull (v1.67) is CI_FULL_TIER's second term: a pull request selects
// the full tier only when it is labeled ci:full.
const (
	termDraft   = "!github.event.pull_request.draft"
	termRun     = "needs.preflight.outputs.verdict == 'run'"
	termFull    = "github.event_name != 'workflow_dispatch' || github.ref == 'refs/heads/main' || github.ref == 'refs/heads/ci/deps-bump'"
	termNightly = "github.event_name == 'schedule' || github.event_name == 'workflow_dispatch'"
	termCode    = "needs.preflight.outputs.docs_only != 'true'"
	// termDocsPush (v1.87.0): a push to main that changes documentation only
	// builds no toolchain image and runs no full job. integrationJob holds
	// termCode, which that push sets too.
	termDocsPush = "needs.preflight.outputs.docs_push != 'true'"
	termScoped   = "needs.preflight.outputs.lint_gates != 'false'"
	termPRFull   = "github.event_name != 'pull_request' || contains(github.event.pull_request.labels.*.name, 'ci:full')"
	// termOpteePR is the optee job's termPRFull: a pull request also runs
	// it when preflight's `optee` path gate is true.
	termOpteePR = termPRFull + " || needs.preflight.outputs.optee == 'true'"
	// termIntegration (v1.76): a ci:full pull request runs the integration
	// job only when a changed file matches INTEGRATION_PATTERN. Only
	// integrationJob takes it, and it must.
	termIntegration = "needs.preflight.outputs.integration_paths != 'false'"
	// termCodePaths (v1.84.0): under the merge queue a pull request whose
	// diff misses CODE_PATTERN skips the code jobs and Integration.
	termCodePaths = "needs.preflight.outputs.code_paths != 'false'"
	// termGoPaths (ci-template v1.86.0): a pull request whose changed files
	// are all docs or declared components skips the jobs in goScopedJobs.
	termGoPaths = "needs.preflight.outputs.go_paths != 'false'"
	// termITShards (ci-template v1.86.0): the integration job skips when the
	// integration-image job selected no shard. Only integrationJob takes it,
	// and it must.
	termITShards   = "needs.integration-image.outputs.it_shards != '[]'"
	integrationJob = "integration"
	// termDiff (v1.80) is the diff tier's term: the gitleaks job scans the
	// PR diff, or the queue's base to head, and runs on no other event.
	termDiff    = "github.event_name == 'pull_request' || github.event_name == 'merge_group'"
	gitleaksJob = "gitleaks"
	// toolchainJob (v1.85.0) builds the toolchain image once, on a GitHub-
	// hosted runner, only when preflight found no published image for the
	// content hash and the image jobs run hosted; CI Gate checks it `once`:
	// a skip passes, a failure fails. Its `if:` holds exactly the once terms.
	toolchainJob        = "toolchain"
	termOnceHosted      = "github.server_url == 'https://github.com'"
	termOnceMiss        = "needs.preflight.outputs.toolchain_hit == 'false'"
	termOnceHostedJobs  = "!contains(needs.preflight.outputs.runner_docker, 'self-hosted')"
	termOnceJobsProven  = "!(contains(needs.preflight.outputs.mq_skip, ',lint,') && contains(needs.preflight.outputs.mq_skip, ',image,') && contains(needs.preflight.outputs.mq_skip, ',lint-gates,') && contains(needs.preflight.outputs.mq_skip, ',integration-image,') && contains(needs.preflight.outputs.mq_skip, ',coverage,') && contains(needs.preflight.outputs.mq_skip, ',cross-build,') && contains(needs.preflight.outputs.mq_skip, ',runtimesecret,') && contains(needs.preflight.outputs.mq_skip, ',fips,') && contains(needs.preflight.outputs.mq_skip, ',integration,') && contains(needs.preflight.outputs.mq_skip, ',optee,'))"
	integrationImageJob = "integration-image"
	// termIntegrationImageProven (v1.85.0) is the integration-image job's
	// merge queue proof term: it skips only when a green PR run proved both
	// it and the integration job, and no other job takes it.
	termIntegrationImageProven = "!(contains(needs.preflight.outputs.mq_skip, ',integration-image,') && contains(needs.preflight.outputs.mq_skip, ',integration,'))"
	// termIntegrationImageOK: a job that needs the integration image job
	// (integration, soak) runs only on that job's success (v1.85.2: soak too).
	termIntegrationImageOK = "needs.integration-image.result == 'success'"
	// publishITJob (v1.85.0) publishes the integration image on main; like
	// publish-images it is outside CI Gate.
	publishITJob = "publish-integration-image"
	// queueSweepJob and affectedAuditJob (ci-template v1.86.0) judge no
	// tree: the sweep cancels superseded merge_group runs, the audit reads
	// the day's runs on a schedule. Neither is in CI Gate's needs.
	queueSweepJob    = "queue-sweep"
	affectedAuditJob = "affected-audit"
)

// goScopedJobs (ci-template v1.86.0) are the code-tier jobs that take
// termGoPaths, and must: the image job, the integration image job, and the
// jobs that read the package selection (cross-build, runtimesecret and the
// Coverage matrix), as .github/ci-template-data.json's go_scoped_jobs lists.
var goScopedJobs = []string{"image", integrationImageJob, "cross-build", "runtimesecret", "coverage"}

// handoverTerms (v1.85.0) are the terms every job that needs the toolchain
// job carries: the toolchain job skips on a hit, and a job whose need skips
// is skipped unless its `if:` holds a status function. A job that needs the
// toolchain job must hold all three, and no other job may take them.
var handoverTerms = []string{
	"!" + cancelFunc,
	"needs.preflight.result == 'success'",
	`contains(fromJSON('["success","skipped"]'), needs.toolchain.result)`,
}

// itStatusTerms (v1.85.2) are the terms every job that needs the integration
// image job carries: that job needs the toolchain job, which skips on a hit,
// and Actions skips a job when any job up its needs chain skipped unless its
// `if:` holds a status function.
var itStatusTerms = []string{
	"!" + cancelFunc,
	"needs.preflight.result == 'success'",
	termIntegrationImageOK,
}

// mqProofJobs (v1.80) skip on a merge_group run when a green PR run of the
// same tree proved them: each must hold its mqSkipTerm, and no other job
// may take one.
var mqProofJobs = []string{lintJob, "image", lintGatesJob, templateHarnessJob, integrationJob, gitleaksJob}

// mqSkipTerm is job's v1.80 merge queue proof term.
func mqSkipTerm(job string) string {
	return "!contains(needs.preflight.outputs.mq_skip, '," + job + ",')"
}

// tierTerms are the terms each gate tier's job `if:` must hold; termDraft and
// termRun may join any of them.
var tierTerms = map[string][]string{
	"pr":      nil,
	"code":    {termCode},
	"scoped":  {termScoped},
	"full":    {termFull, termPRFull, termDraft},
	"nightly": {termNightly},
	"diff":    {termDiff},
	"once":    {termOnceHosted, termOnceMiss, termOnceHostedJobs, termOnceJobsProven, termDocsPush},
}

// ciJobTimeouts is every ci.yml job's timeout-minutes (#277): the measured
// jobs at ceil(1.5 x p95), publish-images at the template's value, the swtpm
// and OP-TEE jobs at the values they had before the template, preflight at
// the template's 10 (v1.34), the rest at 5. Lint on a cold self-hosted runner
// builds the toolchain image before make lint: ceil(1.5 x (19 + 8)) = 41, the
// cold-cache run of main fc58102.
var ciJobTimeouts = map[string]int{
	preflightJob: 10, publishJob: 60, lintJob: 41, "image": 48, "coverage": 36, "cross-build": 36, "runtimesecret": 36,
	lintGatesJob: 20, "fips": 11, "integration": 22, "soak": 56, ciGateJob: 5,
	"tpm-swtpm": 30, "optee": 180, templateHarnessJob: 15, gitleaksJob: 10,
	toolchainJob: 60, integrationImageJob: 90, publishITJob: 60,
	queueSweepJob: 5, affectedAuditJob: 15,
}

// lintSteps are go-enclave's four lint steps, which v1.30 moved from the
// image job into the lint job (#277), and v1.31's private-pattern search
// after make lint: they run there, in this order, and in no other job.
var lintSteps = []string{"make lint GO_BUILD_TAGS", privatePatternSearch, "$RELEASABILITY_TEST", "make tidy-check lint-runtimesecret lint-integration", "scripts/assert-build-tags.sh"}

// lintGatesTargets are the make targets `make lint-gates` runs (Makefile): no
// job but lint-gates runs one, so each gate runs once per PR. The last,
// check-public-surface, is not part of `make lint-gates`: it needs a network,
// so it is a step of its own beside that one.
var lintGatesTargets = []string{"lint-gates", "check-buildgates", "check-releasability", "check-changelog-assembly", "check-scripts", publicSurfaceTarget}

// publicSurfaceTarget is the exported-API diff, the lint-gates job's one step
// with a network.
const publicSurfaceTarget = "check-public-surface"

// publicSurfaceIf is the whole condition of the exported-API diff's step. The
// gate compares all of it, not the one term ifTerms would find: no tier says
// which terms a step may hold, so a check for the pull request test alone
// would pass a condition with a term added, dropped or changed beside it.
const publicSurfaceIf = "${{ !" + cancelFunc + " && github.event_name == 'pull_request' && steps.probe.outputs.has_target == 'true' && env.TOOLCHAIN_IMAGE != '' }}"

// ciPullRequestTypes are ci.yml's pull_request activity types. `labeled` is
// absent: a pull request's runs share one concurrency group, where a newer run
// cancels the older, so each label change would start a run that cancels the
// pull request's run in progress. A `ci:full` label takes effect on the pull
// request's next push or update-branch.
// `ready_for_review` runs CI when a draft is marked ready.
var ciPullRequestTypes = []string{"opened", "synchronize", "reopened", "ready_for_review"}

var (
	// gateCheckLine is one tagged result in the gate script, with an
	// optional trailing comment (v1.67 tags integration `full   # ...`):
	//   check image       "${{ needs.image.result }}" code
	gateCheckLine = regexp.MustCompile(`^\s*check\s+([A-Za-z0-9_-]+)\s+"\$\{\{ needs\.([A-Za-z0-9_-]+)\.result \}\}"\s+([a-z]+)\s*(#.*)?$`)
	// needsResult finds every result the gate reads, tagged or not.
	needsResult = regexp.MustCompile(`needs\.([A-Za-z0-9_-]+)\.result`)
)

type tieredWorkflow struct {
	On          any                  `yaml:"on"`
	Concurrency any                  `yaml:"concurrency"`
	Env         map[string]string    `yaml:"env"`
	Jobs        map[string]tieredJob `yaml:"jobs"`
}

// v1.81: failure-issue calls the reusable failure-issue.yml on a schedule
// run after every other job. A call job has no runs-on, timeout-minutes or
// steps, and it is outside CI Gate: it reports the run, it does not gate it.
const (
	failureIssueJob  = "failure-issue"
	failureIssueUses = "./.github/workflows/failure-issue.yml"
	failureIssueIf   = "${{ always() && github.server_url == 'https://github.com' && github.event_name == 'schedule' }}"
	// govulncheckStep is v1.81's one govulncheck step in the lint job, run
	// only on a pull request whose diff changes a go.mod or go.sum.
	govulncheckStep = "govulncheck (go.mod or go.sum changed, v1.81)"
	// govulncheckRun is that step's whole script: every module, one scan.
	govulncheckRun  = `scripts/in-toolchain-image.sh "$TOOLCHAIN_IMAGE" "make govulncheck"`
	govulncheckTerm = "github.event_name == 'pull_request' && needs.preflight.outputs.gomod == 'true'"
	// govulncheckHead is the step's text up to the value of IN_IMAGE_NETWORK.
	govulncheckHead = "      - name: " + govulncheckStep + "\n" +
		"        if: ${{ !cancelled() && env.TOOLCHAIN_IMAGE != '' && " + govulncheckTerm + " }}\n" + //nolint:misspell // the Actions cancelled() function
		"        env:\n          IN_IMAGE_NETWORK: "
)

// isFailureIssueCall reports whether job name is v1.81's failure-issue job,
// a call of the reusable failure-issue.yml.
func isFailureIssueCall(name, uses string) bool {
	return name == failureIssueJob && uses == failureIssueUses
}

type tieredJob struct {
	If      any      `yaml:"if"`
	RunsOn  any      `yaml:"runs-on"`
	Needs   jobNeeds `yaml:"needs"`
	Timeout int      `yaml:"timeout-minutes"`
	Uses    string   `yaml:"uses"`
	Steps   []struct {
		Name string            `yaml:"name"`
		If   any               `yaml:"if"`
		Uses string            `yaml:"uses"`
		Env  map[string]string `yaml:"env"`
		Run  string            `yaml:"run"`

		ContinueOnError any `yaml:"continue-on-error"`
	} `yaml:"steps"`
}

// jobNeeds is a job's `needs:`, in either shape: one job name or a list.
type jobNeeds []string

func (n *jobNeeds) UnmarshalYAML(unmarshal func(any) error) error {
	var one string
	if err := unmarshal(&one); err == nil {
		*n = jobNeeds{one}
		return nil
	}
	var list []string
	if err := unmarshal(&list); err != nil {
		return err
	}
	*n = list
	return nil
}

// workflowEvents returns the events a workflow's `on:` names, in any of its
// three shapes: a scalar, a list or a mapping.
func workflowEvents(on any) (map[string]any, error) {
	switch o := on.(type) {
	case string:
		return map[string]any{o: nil}, nil
	case []any:
		ev := map[string]any{}
		for _, e := range o {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("`on:` lists a %T, want event names", e)
			}
			ev[s] = nil
		}
		return ev, nil
	case map[string]any:
		return o, nil
	default:
		return nil, fmt.Errorf("`on:` is a %T, want an event, a list or a mapping", on)
	}
}

// ciTierViolations returns what is wrong with ci.yml's tiers and gate, or nil.
func ciTierViolations(src []byte) ([]string, error) {
	var wf tieredWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	var bad []string

	events, err := workflowEvents(wf.On)
	if err != nil {
		return nil, err
	}
	var types []string
	if pr, ok := events["pull_request"].(map[string]any); ok {
		if ts, ok := pr["types"].([]any); ok {
			for _, ty := range ts {
				types = append(types, fmt.Sprint(ty))
			}
		}
	}
	if !slices.Equal(types, ciPullRequestTypes) {
		bad = append(bad, fmt.Sprintf("on.pull_request.types is %v, want %v", types, ciPullRequestTypes))
	}

	if wf.Env["CI_FULL_TIER"] != fullTierIf {
		bad = append(bad, fmt.Sprintf("env CI_FULL_TIER is %q, want %s", wf.Env["CI_FULL_TIER"], fullTierIf))
	}

	gate, ok := wf.Jobs[ciGateJob]
	if !ok {
		return append(bad, fmt.Sprintf("no %s job", ciGateJob)), nil
	}
	if gate.If != gateIf {
		bad = append(bad, fmt.Sprintf("job %s: if is %v, want %s", ciGateJob, gate.If, gateIf))
	}
	if gate.RunsOn != ciGateRunner {
		bad = append(bad, fmt.Sprintf("job %s: runs-on is %v, want the hosted runner %s", ciGateJob, gate.RunsOn, ciGateRunner))
	}
	for i, st := range gate.Steps {
		if st.Uses != "" {
			bad = append(bad, fmt.Sprintf("job %s step %d: uses %s; the gate runner is too small for actions, run shell only", ciGateJob, i+1, st.Uses))
		}
		// v1.70: the held step comes first, and the check() step runs only
		// when it skipped, so a held run is judged by the held step alone.
		if i == 0 && st.Name != gateHeldStep {
			bad = append(bad, fmt.Sprintf("job %s: the first step is %q, want %q", ciGateJob, st.Name, gateHeldStep))
		}
		if strings.Contains(st.Run, gateCheckFunc) && st.If != gateCheckIf {
			bad = append(bad, fmt.Sprintf("job %s: the check() step's if is %v, want %s", ciGateJob, st.If, gateCheckIf))
		}
	}
	var jobs, gated, reported []string
	for name, job := range wf.Jobs {
		if isFailureIssueCall(name, job.Uses) {
			continue
		}
		reported = append(reported, name)
		if name != ciGateJob {
			jobs = append(jobs, name)
		}
		if name != ciGateJob && name != publishJob && name != publishITJob && name != queueSweepJob && name != affectedAuditJob {
			gated = append(gated, name)
		}
	}
	// v1.81: failure-issue, when present, needs every other job once and
	// runs on a schedule run only.
	if fi, ok := wf.Jobs[failureIssueJob]; ok {
		if !isFailureIssueCall(failureIssueJob, fi.Uses) {
			bad = append(bad, fmt.Sprintf("job %s: uses %q, want %s", failureIssueJob, fi.Uses, failureIssueUses))
		}
		slices.Sort(reported)
		fiNeeds := slices.Sorted(slices.Values(fi.Needs))
		if !slices.Equal(fiNeeds, slices.Compact(slices.Clone(fiNeeds))) || !slices.Equal(fiNeeds, reported) {
			bad = append(bad, fmt.Sprintf("job %s: needs %v, want every other job once: %v", failureIssueJob, fi.Needs, reported))
		}
		if fi.If != failureIssueIf {
			bad = append(bad, fmt.Sprintf("job %s: if is %v, want %s", failureIssueJob, fi.If, failureIssueIf))
		}
	}
	slices.Sort(jobs)
	slices.Sort(gated)
	needs := slices.Sorted(slices.Values(gate.Needs))
	if !slices.Equal(needs, slices.Compact(slices.Clone(needs))) || !slices.Equal(needs, gated) {
		bad = append(bad, fmt.Sprintf("job %s: needs %v, want every job but %s once: %v", ciGateJob, gate.Needs, publishJob, gated))
	}

	// v1.30: publish-images is the one job outside the gate; no release
	// runner serves this repository on github.com, so it never runs there (#277).
	if pub, ok := wf.Jobs[publishJob]; !ok || !slices.Contains(ifTerms(pub.If), publishGuard) {
		bad = append(bad, fmt.Sprintf("job %s: if is %v, want a top-level %s term: no release runner serves this repository on github.com (#277)", publishJob, pub.If, publishGuard))
	}
	if pre, ok := wf.Jobs[scheduleGuardJob]; !ok {
		bad = append(bad, fmt.Sprintf("no %s job", scheduleGuardJob))
	} else if pre.If != nil {
		// v1.67: a draft's run reaches preflight's hold step, which holds it.
		bad = append(bad, fmt.Sprintf("job %s: if is %v, want none: a draft must reach the hold step (v1.67)", scheduleGuardJob, pre.If))
	}

	// #277: go-enclave's lint steps run in the lint job, in order, and in no
	// other job.
	if lint, ok := wf.Jobs[lintJob]; !ok {
		bad = append(bad, fmt.Sprintf("no %s job", lintJob))
	} else {
		next := 0
		for _, st := range lint.Steps {
			if next < len(lintSteps) && strings.Contains(st.Run, lintSteps[next]) {
				next++
			}
		}
		if next < len(lintSteps) {
			bad = append(bad, fmt.Sprintf("job %s: no step runs %q after the ones before it; want %q in this order", lintJob, lintSteps[next], lintSteps))
		}
	}
	for _, name := range jobs {
		for _, st := range wf.Jobs[name].Steps {
			for _, s := range lintSteps {
				if name != lintJob && strings.Contains(st.Run, s) {
					bad = append(bad, fmt.Sprintf("job %s runs %q, which the %s job runs", name, s, lintJob))
				}
			}
		}
	}

	for _, name := range append(slices.Clone(jobs), ciGateJob) {
		if want, got := ciJobTimeouts[name], wf.Jobs[name].Timeout; want == 0 || got != want {
			bad = append(bad, fmt.Sprintf("job %s: timeout-minutes is %d, want %d (ciJobTimeouts, #277)", name, got, want))
		}
	}

	// The tagged check lines, and the FULL_TIER and NIGHTLY flags beside them.
	tier := map[string]string{}
	tierFlags := false
	draftGuard := false
	for _, st := range gate.Steps {
		// v1.26: the gate fails on a draft before it reads any result.
		if g := strings.Index(st.Run, gateDraftCheck); g >= 0 && st.Env["DRAFT"] == gateDraftEnv {
			block := st.Run[g:]
			if end := strings.Index(block, "\nfi"); end >= 0 && strings.Contains(block[:end], "exit 1") {
				if s := strings.Index(st.Run, gateCheckFunc); s < 0 || g < s {
					draftGuard = true
				}
			}
		}
		if st.Env["FULL_TIER"] == fullTierEnv && st.Env["NIGHTLY"] == nightlyTierIf && strings.Contains(st.Run, gateCheckFunc) {
			tierFlags = true
		}
		for line := range strings.SplitSeq(st.Run, "\n") {
			refs := needsResult.FindAllStringSubmatch(line, -1)
			if len(refs) == 0 {
				continue
			}
			m := gateCheckLine.FindStringSubmatch(line)
			if m == nil || len(refs) != 1 {
				bad = append(bad, fmt.Sprintf("job %s: %q is not one `check <job> \"${{ needs.<job>.result }}\" <tier>` line", ciGateJob, strings.TrimSpace(line)))
				continue
			}
			if _, ok := tierTerms[m[3]]; !ok {
				bad = append(bad, fmt.Sprintf("job %s: %s is tagged %q, want pr, code, scoped, full, nightly, diff or once", ciGateJob, m[2], m[3]))
			}
			tier[m[2]] = m[3]
		}
	}
	if !tierFlags {
		bad = append(bad, fmt.Sprintf("job %s: no step defines `%s` with env FULL_TIER: %s, NIGHTLY: %s", ciGateJob, gateCheckFunc, fullTierEnv, nightlyTierIf))
	}

	if !draftGuard {
		bad = append(bad, fmt.Sprintf("job %s: no step fails on a draft pull request first: env DRAFT: %s and a `%s` block that exits 1 before check() runs", ciGateJob, gateDraftEnv, gateDraftCheck))
	}

	// An `if:` with text outside its expression is always true, whatever terms
	// it names.
	for name, job := range wf.Jobs {
		if cond, ok := ifExpression(job.If); !ok {
			bad = append(bad, fmt.Sprintf("job %s: if (%q) has text outside one ${{ }}: Actions reads it as a string, which is always true", name, cond))
		}
		for i, st := range job.Steps {
			if cond, ok := ifExpression(st.If); !ok {
				bad = append(bad, fmt.Sprintf("job %s step %d: if (%q) has text outside one ${{ }}: Actions reads it as a string, which is always true", name, i+1, cond))
			}
		}
	}

	// v1.26: a PR-tier job is skipped on a draft by its own `if:` or by a
	// needed job that is, so no job of a draft run reaches a docker daemon.
	// v1.67: the guard's run verdict skips it too, since preflight holds a
	// draft (verdict `held`); preflight itself runs on a draft to hold it.
	var skipsOnDraft func(name string, depth int) bool
	skipsOnDraft = func(name string, depth int) bool {
		j := wf.Jobs[name]
		if terms := ifTerms(j.If); slices.Contains(terms, termDraft) || slices.Contains(terms, termRun) {
			return true
		}
		return depth < len(wf.Jobs) && slices.ContainsFunc(j.Needs, func(n string) bool { return skipsOnDraft(n, depth+1) })
	}

	// v1.27.0: the lint-gates job runs the repository's own gates, on every
	// PR whose changed files match LINT_GATES_PATTERN (v1.30: scoped), and
	// nowhere else, so each gate runs once.
	for _, name := range jobs {
		job := wf.Jobs[name]
		runsLintGates := false
		publicSurfaceSteps := 0
		for _, st := range job.Steps {
			for _, target := range lintGatesTargets {
				if name != lintGatesJob && runsMakeTarget(st.Run, target) {
					bad = append(bad, fmt.Sprintf("job %s runs `%s`, which the %s job runs; the gates would run twice", name, target, lintGatesJob))
				}
			}
			// v1.29.1: no -k, so the first failing gate ends the step.
			if name == lintGatesJob && strings.Contains(st.Run, "make lint-gates") {
				runsLintGates = true
				if got := st.Env["IN_IMAGE_NETWORK"]; got != "none" {
					bad = append(bad, fmt.Sprintf("job %s: `make lint-gates` runs with network %q, want none", name, got))
				}
			}
			// The exported-API diff: with a network, on a pull request only,
			// and its failure fails the job.
			if name == lintGatesJob && runsMakeTarget(st.Run, publicSurfaceTarget) {
				publicSurfaceSteps++
				if got := st.Env["IN_IMAGE_NETWORK"]; got != "bridge" {
					bad = append(bad, fmt.Sprintf("job %s: `make %s` runs with network %q, want bridge: it reads the module proxy", name, publicSurfaceTarget, got))
				}
				if fmt.Sprint(st.If) != publicSurfaceIf {
					bad = append(bad, fmt.Sprintf("job %s: `make %s` has if (%v), want %s, pull requests only: a merge queue run depends on nothing outside the tree", name, publicSurfaceTarget, st.If, publicSurfaceIf))
				}
				for _, v := range surfaceForgeViolations(st.Env) {
					bad = append(bad, fmt.Sprintf("job %s: `make %s`: %s", name, publicSurfaceTarget, v))
				}
				if strings.Contains(st.Run, "|| true") || st.ContinueOnError != nil {
					bad = append(bad, fmt.Sprintf("job %s: the failure of `make %s` is ignored", name, publicSurfaceTarget))
				}
			}
			if strings.Contains(st.Run, "make -k lint-gates") {
				bad = append(bad, fmt.Sprintf("job %s runs `make -k lint-gates`; v1.29.1 runs it without -k, so the first failing gate ends the step", name))
			}
			if name == lintGatesJob && strings.Contains(fmt.Sprint(st.If), "docs_only") {
				bad = append(bad, fmt.Sprintf("job %s: a step is conditioned on docs_only; a docs-only PR runs the lint class", name))
			}
		}
		if name == lintGatesJob {
			if !runsLintGates {
				bad = append(bad, fmt.Sprintf("job %s: no step runs `make lint-gates`", name))
			}
			if publicSurfaceSteps != 1 {
				bad = append(bad, fmt.Sprintf("job %s: %d steps run `make %s`, want 1", name, publicSurfaceSteps, publicSurfaceTarget))
			}
			if tier[name] != "scoped" {
				bad = append(bad, fmt.Sprintf("job %s is tagged %q, want scoped (v1.30)", name, tier[name]))
			}
		}
	}
	if _, ok := wf.Jobs[lintGatesJob]; !ok {
		bad = append(bad, fmt.Sprintf("no %s job", lintGatesJob))
	}

	// v1.42 (owner ruling 742 (1)): the CI Gate is hermetic. No step runs a
	// check whose answer changes with no change to the tree (deps-check,
	// make security, trivy image); scans.yml runs them on main. v1.80: gosec
	// and govulncheck left the lint job too; scans.yml runs them nightly, so
	// no ci.yml step runs either. v1.81: but one, the lint job's govulncheck
	// step on a pull request whose diff changes a go.mod or go.sum. It scans
	// every module: `./...` stops at a nested go.mod, and the nested modules
	// hold nearly every dependency. The second exception is the lint-gates
	// job's `make check-public-surface` step, on a pull request only: it reads
	// the module's releases from the proxy.
	hasGovulncheck := false
	for _, st := range wf.Jobs[lintJob].Steps {
		hasGovulncheck = hasGovulncheck || st.Name == govulncheckStep
	}
	if !hasGovulncheck {
		bad = append(bad, fmt.Sprintf("job %s has no step %q; a dependency change would merge unscanned", lintJob, govulncheckStep))
	}
	for _, name := range jobs {
		for _, st := range wf.Jobs[name].Steps {
			for _, advisory := range []string{"make deps-check", "make security", "trivy image", "make gosec", "govulncheck"} {
				gomodStep := advisory == "govulncheck" && name == lintJob && st.Name == govulncheckStep &&
					strings.Contains(fmt.Sprint(st.If), govulncheckTerm) &&
					strings.TrimSpace(st.Run) == govulncheckRun && st.Env["IN_IMAGE_NETWORK"] == "bridge"
				if strings.Contains(st.Run, advisory) && !gomodStep {
					bad = append(bad, fmt.Sprintf("job %s runs `%s`; ci-template v1.80 runs it in scans.yml only", name, advisory))
				}
			}
		}
	}

	// v1.29.0: every job that names the integration image reads the Alpine
	// package index into APK_INDEX_SUM first, so each names the same tag.
	for _, name := range jobs {
		readIndex := false
		for _, st := range wf.Jobs[name].Steps {
			// v1.85.0: or the sum the integration-image job read and handed over.
			handed := st.Env["SUM"] == "${{ needs.integration-image.outputs.apk_index_sum }}"
			if (strings.Contains(st.Run, "scripts/apk-index-sum.sh") || handed) && strings.Contains(st.Run, "APK_INDEX_SUM=") {
				readIndex = true
			}
			if strings.Contains(st.Run, "make -s it-image") && !readIndex {
				bad = append(bad, fmt.Sprintf("job %s names the integration image before it reads the Alpine package index (scripts/apk-index-sum.sh into APK_INDEX_SUM)", name))
			}
		}
	}

	// v1.24 and v1.26.1: the docs-only pattern and the releasability test's
	// arguments are declared, so a docs-only PR has a reduced set to run.
	for _, k := range []string{"DOCS_ONLY_PATTERN", "RELEASABILITY_TEST", "LINT_GATES_PATTERN"} {
		if _, ok := wf.Env[k]; !ok {
			bad = append(bad, fmt.Sprintf("env %s is not declared", k))
		}
	}

	// Each gated job's `if:` holds its tier's terms and adds none but the
	// draft and schedule-guard terms (v1.30).
	for _, name := range gated {
		job := wf.Jobs[name]
		t, ok := tier[name]
		if !ok {
			continue // gateCheckViolations reports the missing check line
		}
		terms := ifTerms(job.If)
		needsToolchain := slices.Contains(job.Needs, toolchainJob)
		for _, h := range handoverTerms {
			if needsToolchain && !slices.Contains(terms, h) {
				bad = append(bad, fmt.Sprintf("job %s: needs %s but its if (%v) lacks %q: it would skip whenever the toolchain image came from the registry (v1.85.0)", name, toolchainJob, job.If, h))
			}
		}
		needsIntegrationImage := slices.Contains(job.Needs, integrationImageJob)
		for _, h := range itStatusTerms {
			if needsIntegrationImage && !slices.Contains(terms, h) {
				bad = append(bad, fmt.Sprintf("job %s: needs %s but its if (%v) lacks %q: it would skip whenever the toolchain job skips on a hit (v1.85.2)", name, integrationImageJob, job.If, h))
			}
		}
		if name == integrationImageJob && !slices.Contains(terms, termIntegrationImageProven) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q (v1.85.0)", name, job.If, termIntegrationImageProven))
		}
		if name == integrationJob && !slices.Contains(terms, termIntegration) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q (v1.76)", name, job.If, termIntegration))
		}
		if name == integrationJob && !slices.Contains(terms, termITShards) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q (v1.86.0)", name, job.If, termITShards))
		}
		if slices.Contains(goScopedJobs, name) && !slices.Contains(terms, termGoPaths) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q (v1.86.0)", name, job.If, termGoPaths))
		}
		if slices.Contains(mqProofJobs, name) && !slices.Contains(terms, mqSkipTerm(name)) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q: a proven merge_group run must skip it (v1.80)", name, job.If, mqSkipTerm(name)))
		}
		for _, want := range tierTerms[t] {
			// The optee job's pull request term also runs it when its
			// path gate is true, and no other job's does.
			if want == termPRFull && name == opteeJob {
				want = termOpteePR
			}
			if !slices.Contains(terms, want) {
				bad = append(bad, fmt.Sprintf("job %s is tagged %s but its if (%v) lacks %q", name, t, job.If, want))
			}
		}
		// v1.87.0: a docs-only push to main runs no full job.
		docsPushFull := t == "full" && name != integrationJob
		if docsPushFull && !slices.Contains(terms, termDocsPush) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks %q: a docs-only push would run it (v1.87.0)", name, job.If, termDocsPush))
		}
		for _, term := range terms {
			docsPush := docsPushFull && term == termDocsPush
			// v1.67: the template's integration job, full tier again, keeps
			// the docs-only term it took as a code-tier job in v1.41.
			codeInFull := term == termCode && t == "full"
			// v1.76: the integration job's path scope, and no other job's.
			integrationScope := term == termIntegration && t == "full" && name == integrationJob
			// v1.80: a merge queue proof job's own skip term, and no other.
			mqSkip := term == mqSkipTerm(name) && slices.Contains(mqProofJobs, name)
			// v1.84.0: a code job's, and the integration job's, code path scope.
			codePaths := term == termCodePaths && (t == "code" || name == integrationJob)
			// v1.85.0: the handover terms of a job that needs the toolchain
			// job, the integration image job's own proof term, and the
			// integration job's need of that job's success.
			handover := slices.Contains(handoverTerms, term) && needsToolchain
			itProven := term == termIntegrationImageProven && name == integrationImageJob
			itOK := slices.Contains(itStatusTerms, term) && needsIntegrationImage
			// v1.86.0: a Go-scoped code job's go_paths term, and the
			// integration job's selected-shards term, and no other job's.
			goPaths := term == termGoPaths && t == "code" && slices.Contains(goScopedJobs, name)
			itShards := term == termITShards && name == integrationJob
			// The optee job's pull request term, in place of termPRFull.
			opteePR := term == termOpteePR && name == opteeJob
			if !slices.Contains(tierTerms[t], term) && !opteePR && term != termDraft && term != termRun && !codeInFull && !integrationScope && !mqSkip && !codePaths && !handover && !itProven && !itOK && !goPaths && !itShards && !docsPush {
				bad = append(bad, fmt.Sprintf("job %s is tagged %s but its if has %q, which the tier does not allow", name, t, term))
			}
		}
		if t == "full" || t == "nightly" {
			continue
		}
		if name != scheduleGuardJob && !skipsOnDraft(name, 0) {
			bad = append(bad, fmt.Sprintf("job %s is tagged %s and would run on a draft: want %s in its if, or a needed job that has it", name, t, termDraft))
		}
		for _, n := range job.Needs {
			if tier[n] == "full" || tier[n] == "nightly" {
				bad = append(bad, fmt.Sprintf("job %s is tagged %s but needs the %s-tier job %s", name, t, tier[n], n))
			}
		}
	}

	// #277: the guard refuses a workflow_dispatch off main, and a refused run
	// starts no job that checks out and runs the branch. So every gated job
	// but the changes job and the guard itself needs the guard and requires
	// its run verdict, in its own `needs:` and `if:`: a job skipped only
	// through another job's skip would run again once that job's `if:` moved.
	// What the guard answers for each kind of run is held by running its
	// script (TestScheduleGuardDecidesTheVerdict).
	for _, name := range gated {
		if name == changesJob || name == scheduleGuardJob {
			continue
		}
		job := wf.Jobs[name]
		if !slices.Contains(job.Needs, scheduleGuardJob) {
			bad = append(bad, fmt.Sprintf("job %s: needs %v, want %s in it: a refused run must not start the job", name, job.Needs, scheduleGuardJob))
		}
		if !slices.Contains(ifTerms(job.If), termRun) {
			bad = append(bad, fmt.Sprintf("job %s: if (%v) lacks the top-level term %q: a refused run must not start the job", name, job.If, termRun))
		}
	}
	return bad, nil
}

// quotedText is a quoted string of an Actions expression. A quote inside one
// is written twice, which reads here as two strings side by side.
var quotedText = regexp.MustCompile(`'[^']*'`)

// maskQuoted blanks the quoted strings of s and keeps its length, so that an
// operator or a parenthesis in the result is syntax, at its index in s.
func maskQuoted(s string) string {
	return quotedText.ReplaceAllStringFunc(s, func(q string) string { return strings.Repeat("_", len(q)) })
}

// ifExpression returns the expression an `if:` holds, without its expression
// marks, and true when the `if:` is that one expression: bare, or whole inside
// one ${{ }}. Otherwise it returns the condition as written, and false. Actions
// joins an expression and the text outside it into a string, and a string that
// is not empty is true, so the job always runs. A space or a newline is such
// text too, so the newline that ends a `|` or `>` block counts. An end mark in
// a quoted string is text. An opening mark is text only inside an expression:
// Actions looks for the first one before it reads any quotes.
func ifExpression(v any) (string, bool) {
	s := fmt.Sprint(v)
	if !strings.Contains(s, "${{") {
		return s, true
	}
	body, ok := strings.CutPrefix(s, "${{")
	_, rest, closed := strings.Cut(maskQuoted(body), "}}")
	if !ok || !closed || rest != "" {
		return s, false
	}
	return strings.TrimSuffix(body, "}}"), true
}

// ifTerms returns the terms of an `if:` that must all hold for it to hold,
// each without its outer parentheses; nil when there is no `if:`. They are its
// top-level && terms. && binds tighter than ||, so with a top-level || no term
// beside it must hold, and the whole condition is the one term. A condition
// that is not one expression has no term that must hold: it comes back whole,
// with its expression marks, which no term the gate requires has.
func ifTerms(v any) []string {
	if v == nil {
		return nil
	}
	s, ok := ifExpression(v)
	if !ok {
		return []string{s}
	}
	syntax := maskQuoted(s)
	var terms []string
	depth, start := 0, 0
	for i := 0; i < len(syntax); i++ {
		switch {
		case syntax[i] == '(':
			depth++
		case syntax[i] == ')':
			depth--
		case depth == 0 && strings.HasPrefix(syntax[i:], "||"):
			return []string{unparen(s)}
		case depth == 0 && strings.HasPrefix(syntax[i:], "&&"):
			terms = append(terms, unparen(s[start:i]))
			start = i + 2
		}
	}
	return append(terms, unparen(s[start:]))
}

// unparen trims a term and drops the parentheses that wrap all of it.
func unparen(s string) string {
	s = strings.TrimSpace(s)
	for len(s) > 1 && s[0] == '(' && s[len(s)-1] == ')' {
		syntax := maskQuoted(s)
		depth := 0
		for i := 0; i < len(s)-1; i++ {
			switch syntax[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				return s
			}
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func TestIfTerms_ReturnsOnlyTermsThatMustAllHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		want []string
	}{
		{"no if", nil, nil},
		{"one term", "${{ a }}", []string{"a"}},
		{"and", "${{ a && b && c }}", []string{"a", "b", "c"}},
		{"or after and", "${{ a && b || c }}", []string{"a && b || c"}},
		{"or before and", "${{ a || b && c }}", []string{"a || b && c"}},
		{"or after a group", "${{ (a && b) || c }}", []string{"(a && b) || c"}},
		{"or in a group", "${{ a && (b || c) }}", []string{"a", "b || c"}},
		{"or in a call", "${{ a && f(b || c) }}", []string{"a", "f(b || c)"}},
		{"operators in a quoted string", "${{ a == 'x || y && z' && b }}", []string{"a == 'x || y && z'", "b"}},
		{"a quote in a quoted string", "${{ a == 'it''s || (' && b }}", []string{"a == 'it''s || ('", "b"}},
		{"an open parenthesis in a quoted string", "${{ a == '(' && b || c }}", []string{"a == '(' && b || c"}},
		{"a close parenthesis in a quoted string", "${{ (a == ')' || b) && c }}", []string{"a == ')' || b", "c"}},
		{"groups with a quoted parenthesis", "${{ (a == '(') || (b) }}", []string{"(a == '(') || (b)"}},
		{"no expression marks", "a && (b || c)", []string{"a", "b || c"}},
		{"no expression marks, in a block", "a &&\nb\n", []string{"a", "b"}},
		{"not a string", true, []string{"true"}},
		{"quoted marks in an expression", "${{ a == '}}' && b == '${{ x }}' && c }}", []string{"a == '}}'", "b == '${{ x }}'", "c"}},
		{"a quoted end mark without expression marks", "a == '}}' && b", []string{"a == '}}'", "b"}},
		{"a term between two expressions", "${{ a }} && b && ${{ c }}", []string{"${{ a }} && b && ${{ c }}"}},
		{"two expressions", "${{ a && b }}${{ c }}", []string{"${{ a && b }}${{ c }}"}},
		{"text before the expression", "a && ${{ b && c }}", []string{"a && ${{ b && c }}"}},
		{"text after the expression", "${{ a && b }} && c", []string{"${{ a && b }} && c"}},
		{"a brace after the expression", "${{ a && b }}}", []string{"${{ a && b }}}"}},
		{"a newline after the expression", "${{ a && b }}\n", []string{"${{ a && b }}\n"}},
		{"a space before the expression", " ${{ a && b }}", []string{" ${{ a && b }}"}},
		{"an expression in a quoted string", "a == '${{ x }}' && b", []string{"a == '${{ x }}' && b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ifTerms(tc.in); !slices.Equal(got, tc.want) {
				t.Fatalf("ifTerms(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// runsMakeTarget reports whether a step's script runs target through make.
func runsMakeTarget(run, target string) bool {
	unquote := strings.NewReplacer(`"`, " ", `'`, " ")
	for line := range strings.SplitSeq(run, "\n") {
		if _, args, ok := strings.Cut(line, "make "); ok && slices.Contains(strings.Fields(unquote.Replace(args)), target) {
			return true
		}
	}
	return false
}

// gateCheckViolations returns how ci.yml's gate departs from v1.30's check()
// form (#277): one step sets BAD=0, defines check(), runs exactly one
// `check <job> "${{ needs.<job>.result }}" <tier>` line for every job in the
// gate's needs and none for a job outside them, and ends with `exit $BAD`.
// TestCIGateCheckPassesOnlyExplainedSkips drives the check() it defines.
func gateCheckViolations(src []byte) ([]string, error) {
	var wf tieredWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	gate := wf.Jobs[ciGateJob]
	var bad []string
	seen := map[string]int{}
	defs := 0
	for i, st := range gate.Steps {
		def := strings.Index(st.Run, gateCheckFunc)
		if def < 0 {
			continue
		}
		defs++
		for line := range strings.SplitSeq(st.Run[:def], "\n") {
			if gateCheckLine.MatchString(line) {
				bad = append(bad, fmt.Sprintf("job %s step %d: %q runs before %s defines it", ciGateJob, i+1, strings.TrimSpace(line), gateCheckFunc))
			}
		}
		if b := strings.Index(st.Run, "BAD=0\n"); b < 0 || b > def {
			bad = append(bad, fmt.Sprintf("job %s step %d: no BAD=0 before %s", ciGateJob, i+1, gateCheckFunc))
		}
		if !strings.HasSuffix(strings.TrimSpace(st.Run), "\nexit $BAD") {
			bad = append(bad, fmt.Sprintf("job %s step %d: the step does not end with `exit $BAD`", ciGateJob, i+1))
		}
		for line := range strings.SplitSeq(st.Run[def:], "\n") {
			m := gateCheckLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			if m[1] != m[2] {
				bad = append(bad, fmt.Sprintf("job %s: the check named %s reads needs.%s.result", ciGateJob, m[1], m[2]))
			}
			if !slices.Contains(gate.Needs, m[1]) {
				bad = append(bad, fmt.Sprintf("job %s: checks %s, which is not in its needs", ciGateJob, m[1]))
			}
			seen[m[1]]++
		}
	}
	if defs != 1 {
		bad = append(bad, fmt.Sprintf("job %s: %d steps define `%s`, want exactly one", ciGateJob, defs, gateCheckFunc))
	}
	for _, name := range gate.Needs {
		if seen[name] != 1 {
			bad = append(bad, fmt.Sprintf("job %s: the gate checks %s %d times, want exactly once", ciGateJob, name, seen[name]))
		}
	}
	return bad, nil
}

// workflowTriggerViolations returns what is wrong with one workflow's triggers
// and concurrency, or nil.
func workflowTriggerViolations(file string, src []byte) ([]string, error) {
	var wf tieredWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	events, err := workflowEvents(wf.On)
	if err != nil {
		return nil, err
	}
	var bad []string
	if _, ok := events["pull_request"]; ok {
		c, _ := wf.Concurrency.(map[string]any)
		group, _ := c["group"].(string)
		okGroup := group == refConcurrencyGroup || (filepath.Base(file) != "ci.yml" && group == mainEventConcurrencyGroup)
		// v1.81: cancel-in-progress may be the expression that is true on a
		// pull request only, so no push, queue or schedule run is canceled.
		okCancel := c["cancel-in-progress"] == true || c["cancel-in-progress"] == prOnlyCancel
		if c == nil || !okGroup || !okCancel {
			bad = append(bad, fmt.Sprintf("runs on pull_request but its workflow-level concurrency is %v, want group: %s, cancel-in-progress: true or %s", wf.Concurrency, refConcurrencyGroup, prOnlyCancel))
		}
	}
	sched, ok := events["schedule"]
	switch base := filepath.Base(file); {
	case base == filepath.Base(ciWorkflowFile):
		crons, _ := sched.([]any)
		if len(crons) != 1 || fmt.Sprint(crons[0]) != fmt.Sprint(map[string]any{"cron": ciSchedule}) {
			bad = append(bad, fmt.Sprintf("schedule is %v, want exactly one cron: '%s' (the one CI schedule)", sched, ciSchedule))
		}
	case base == filepath.Base(nightlyWorkflowFile):
		// The Nightly workflow runs automatically on its slot and stays
		// dispatchable by hand: a missing schedule is a refusal.
		crons, _ := sched.([]any)
		if !ok || len(crons) != 1 || fmt.Sprint(crons[0]) != fmt.Sprint(map[string]any{"cron": nightlySchedule}) {
			bad = append(bad, fmt.Sprintf("schedule is %v, want exactly one cron: '%s' (the Nightly slot)", sched, nightlySchedule))
		}
		if _, ok := events["workflow_dispatch"]; !ok {
			bad = append(bad, "has no workflow_dispatch: trigger; the Nightly workflow keeps its manual trigger")
		}
	case base == "codeql.yml":
		// The CodeQL template's weekly scan, outside CI Gate.
	case ok:
		// automerge v13.7 has no schedule: its sweep went with the merge job.
		bad = append(bad, fmt.Sprintf("has a schedule: trigger; the schedules are %s's and %s's", ciWorkflowFile, nightlyWorkflowFile))
	}
	return bad, nil
}

// scansWorkflowFile is the reusable scans workflow (scans-template v1.1.0).
const scansWorkflowFile = ".github/workflows/scans.yml"

// nightlyScansIf is the `if:` of nightly.yml's scans job (nightly-template
// v1.13): main only, github.com only, on the schedule or a dispatch.
const nightlyScansIf = "${{ github.server_url == 'https://github.com' && github.ref == 'refs/heads/main' && (github.event_name == 'schedule' || github.event_name == 'workflow_dispatch') }}"

// nightlyScansViolations returns what is wrong with the nightly security
// scan (ci-template v1.80): gosec, govulncheck, go mod verify, trivy fs and
// trivy image left the pull request pipeline, so nightly.yml's scans job
// must call scans.yml on main each night, and scans.yml must be callable,
// stay dispatchable, accept the caller's schedule event and run
// `make security` and `trivy image`; or nil.
func nightlyScansViolations(nightly, scans []byte) ([]string, error) {
	type job struct {
		If          any               `yaml:"if"`
		Uses        string            `yaml:"uses"`
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Run string `yaml:"run"`
		} `yaml:"steps"`
	}
	type workflow struct {
		On   any            `yaml:"on"`
		Jobs map[string]job `yaml:"jobs"`
	}
	var n, s workflow
	if err := yaml.Unmarshal(nightly, &n); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(scans, &s); err != nil {
		return nil, err
	}
	var bad []string
	call, ok := n.Jobs["scans"]
	if !ok {
		bad = append(bad, "nightly.yml has no scans job; the nightly security scan would never run")
	} else {
		if call.Uses != "./"+scansWorkflowFile {
			bad = append(bad, fmt.Sprintf("nightly.yml job scans: uses %q, want ./%s", call.Uses, scansWorkflowFile))
		}
		if fmt.Sprint(call.If) != nightlyScansIf {
			bad = append(bad, fmt.Sprintf("nightly.yml job scans: if %v, want %s", call.If, nightlyScansIf))
		}
		// A called workflow cannot raise its caller's grant.
		for name, j := range s.Jobs {
			for scope, level := range j.Permissions {
				granted := call.Permissions[scope]
				if granted != level && granted != "write" {
					bad = append(bad, fmt.Sprintf("nightly.yml job scans grants %s: %q, but scans.yml job %s asks %s: %s", scope, granted, name, scope, level))
				}
			}
		}
	}
	events, err := workflowEvents(s.On)
	if err != nil {
		return nil, err
	}
	for _, e := range []string{"workflow_call", "workflow_dispatch"} {
		if _, ok := events[e]; !ok {
			bad = append(bad, fmt.Sprintf("scans.yml has no %s: trigger", e))
		}
	}
	runs := map[string]bool{}
	for name, j := range s.Jobs {
		cond := fmt.Sprint(j.If)
		if strings.Contains(cond, "github.event_name == 'workflow_dispatch'") && !strings.Contains(cond, "github.event_name == 'schedule'") {
			bad = append(bad, fmt.Sprintf("scans.yml job %s runs on a dispatch only; nightly.yml calls it on its schedule", name))
		}
		for _, st := range j.Steps {
			for _, scan := range []string{"make security", "trivy image"} {
				if strings.Contains(st.Run, scan) {
					runs[scan] = true
				}
			}
		}
	}
	for _, scan := range []string{"make security", "trivy image"} {
		if !runs[scan] {
			bad = append(bad, fmt.Sprintf("scans.yml runs no `%s`; the nightly security scan dropped it", scan))
		}
	}
	return bad, nil
}

func TestNightlyCallsTheSecurityScans(t *testing.T) {
	root := repoRoot(t)
	read := func(f string) []byte {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		return src
	}
	nightly, scans := read(nightlyWorkflowFile), read(scansWorkflowFile)
	bad, err := nightlyScansViolations(nightly, scans)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, b := range bad {
		t.Error(b)
	}
	for _, tc := range []struct{ name, file, old, new string }{
		{"nightly drops the scans job", "nightly", "  scans:\n    name: Scans\n", "  scans-gone:\n    name: Scans\n"},
		{"nightly calls another workflow", "nightly", "uses: ./" + scansWorkflowFile, "uses: ./.github/workflows/ci.yml"},
		{"nightly scans off main", "nightly", "    if: " + nightlyScansIf, "    if: ${{ github.server_url == 'https://github.com' }}"},
		{"nightly grant below scans.yml's", "nightly", "      issues: write", "      issues: read"},
		// v1.1.1: the whole workflow_call block goes, its `issue` output too.
		{"scans.yml not callable", "scans", "  workflow_call:\n    # v1.1.1: the issues this run wrote, for failure-issue.yml.\n    outputs:\n      issue:\n        description: 'the scan issue number this run wrote'\n        value: ${{ jobs.scans.outputs.issue }}\n", ""},
		{"scans.yml not dispatchable", "scans", "  workflow_dispatch:\n", ""},
		{"scans.yml on dispatch only again", "scans", "(github.event_name == 'schedule' || github.event_name == 'workflow_dispatch')", "github.event_name == 'workflow_dispatch'"},
		{"scans.yml drops make security", "scans", "\"make security GO_BUILD_TAGS", "\"make build GO_BUILD_TAGS"},
		{"scans.yml drops trivy image", "scans", "trivy image --input", "trivy config --input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, s := string(nightly), string(scans)
			target := &n
			if tc.file == "scans" {
				target = &s
			}
			if !strings.Contains(*target, tc.old) {
				t.Fatalf("%s.yml no longer holds %q; update the case", tc.file, tc.old)
			}
			*target = strings.Replace(*target, tc.old, tc.new, 1)
			bad, err := nightlyScansViolations([]byte(n), []byte(s))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(bad) == 0 {
				t.Errorf("accepted: %s", tc.name)
			}
		})
	}
}

func TestCIGateTiersMatchTheJobs(t *testing.T) {
	root := repoRoot(t)
	src, err := os.ReadFile(filepath.Join(root, ciWorkflowFile))
	if err != nil {
		t.Fatalf("read %s: %v", ciWorkflowFile, err)
	}
	bad, err := ciTierViolations(src)
	if err != nil {
		t.Fatalf("parse %s: %v", ciWorkflowFile, err)
	}
	for _, b := range bad {
		t.Errorf("%s: %s", ciWorkflowFile, b)
	}
	bad, err = gateCheckViolations(src)
	if err != nil {
		t.Fatalf("parse %s: %v", ciWorkflowFile, err)
	}
	for _, b := range bad {
		t.Errorf("%s: %s", ciWorkflowFile, b)
	}

	files := workflowFiles(t, root)
	if len(files) < minWorkflowFiles {
		t.Fatalf("discovery floor: found %d workflow file(s), want at least %d; the gate would check nothing", len(files), minWorkflowFiles)
	}
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		bad, err := workflowTriggerViolations(f, src)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, b := range bad {
			t.Errorf("%s: %s", f, b)
		}
	}
}

// TestCIGateTiers_RefusesWhatItMustRefuse pins the checks against edits of
// the real ci.yml, so a rewrite that stops looking cannot pass.
// statusFunc is an Actions status-check function in an `if:`.
var statusFunc = regexp.MustCompile(`\b(always|success|failure|cancelled)\(\)`) //nolint:misspell // the Actions function's spelling

// fullNeedsSkippableViolations reports each job CI Gate checks as `full` that
// needs a job its tier lets skip (code, scoped or nightly) and has no status
// function in its `if:`. Actions skips such a job whenever that need skips,
// before any of its steps reports, so on a docs-only PR the gate sees a full
// job skipped while the full tier is selected, and fails.
func fullNeedsSkippableViolations(src []byte) ([]string, error) {
	var wf tieredWorkflow
	if err := yaml.Unmarshal(src, &wf); err != nil {
		return nil, err
	}
	tier := map[string]string{}
	for _, st := range wf.Jobs[ciGateJob].Steps {
		for line := range strings.SplitSeq(st.Run, "\n") {
			if m := gateCheckLine.FindStringSubmatch(line); m != nil {
				tier[m[2]] = m[3]
			}
		}
	}
	var bad []string
	for name, t := range tier {
		if t != "full" {
			continue
		}
		job := wf.Jobs[name]
		if statusFunc.MatchString(fmt.Sprint(job.If)) {
			continue
		}
		for _, n := range job.Needs {
			if nt := tier[n]; nt == "code" || nt == "scoped" || nt == "nightly" {
				bad = append(bad, fmt.Sprintf("job %s is checked as full but needs %s, which skips in its %s scope, and its if has no status function: the job skips before it reports", name, n, nt))
			}
		}
	}
	slices.Sort(bad)
	return bad, nil
}

func TestCIGateFullJobsReportWhenANeedSkips(t *testing.T) {
	src := []byte(readFile(t, filepath.Join(repoRoot(t), ciWorkflowFile)))
	bad, err := fullNeedsSkippableViolations(src)
	if err != nil {
		t.Fatalf("parse %s: %v", ciWorkflowFile, err)
	}
	for _, b := range bad {
		t.Errorf("%s: %s", ciWorkflowFile, b)
	}
	// A full job that needs the code-tier image job is refused without a
	// status function and passes with one.
	const wfFmt = `jobs:
  image:
    if: ${{ needs.preflight.outputs.docs_only != 'true' }}
  optee:
    needs: [preflight, image]
    if: ${{ %s }}
  ci-gate:
    steps:
      - run: |
          check image       "${{ needs.image.result }}" code
          check optee       "${{ needs.optee.result }}" full
`
	for _, tc := range []struct {
		cond   string
		wantOK bool
	}{
		{"needs.preflight.outputs.verdict == 'run'", false},
		{"!cancelled() && needs.image.result != 'failure'", true}, //nolint:misspell // the Actions function's spelling
	} {
		bad, err := fullNeedsSkippableViolations(fmt.Appendf(nil, wfFmt, tc.cond))
		if err != nil {
			t.Fatalf("parse the %q case: %v", tc.cond, err)
		}
		if (len(bad) == 0) != tc.wantOK {
			t.Errorf("if: %s: violations %v, want ok = %v", tc.cond, bad, tc.wantOK)
		}
	}
}

func TestCIGateTiers_RefusesWhatItMustRefuse(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), ciWorkflowFile))
	if err != nil {
		t.Fatalf("read %s: %v", ciWorkflowFile, err)
	}
	ci := string(src)
	const fullIf = "    if: " + fullTierJobIf + "\n"
	// lintHead is the lint job's head: a PR-tier job that needs the preflight
	// job for its guard (v1.34; the arch-gates job before), and lintIf its if.
	const lintIf = "    if: ${{ !" + cancelFunc + " && needs.preflight.result == 'success' && contains(fromJSON('[\"success\",\"skipped\"]'), needs.toolchain.result) && " + termDraft + " && " + termRun + " && " + "!contains(needs.preflight.outputs.mq_skip, ',lint,')" + " }}\n"
	// lintRunsOn is the lint job's runs-on line: the runner preflight picks.
	const lintRunsOn = "    runs-on: " + dockerRunner + "   # v1.48\n"
	const lintName = "    name: Lint [lint, build tags]\n"
	const lintNeeds = lintName + lintRunsOn + "    needs: [preflight, toolchain]   # v1.34; v1.85.0\n"
	const lintHead = lintNeeds + "    # v1.80: a merge_group run skips it when a green PR run of the same tree proved it.\n    # v1.85.0: it waits for the toolchain job, which skips on a hit.\n" + lintIf
	const nightlyIf = "    if: ${{ (" + termNightly + ") && " + termRun + " && !" + cancelFunc + " && needs.preflight.result == 'success' && " + termIntegrationImageOK + " }}\n"
	// surfaceHead opens the exported-API diff's step, up to its if.
	const surfaceHead = "      - name: make check-public-surface\n        if: ${{ !" + cancelFunc + " && "
	const surfaceEvent = "github.event_name == 'pull_request' && "
	const surfaceRest = "steps.probe.outputs.has_target == 'true' && env.TOOLCHAIN_IMAGE != '' }}\n        env:\n"
	const surfaceRun = "        run: scripts/in-toolchain-image.sh \"$TOOLCHAIN_IMAGE\" make check-public-surface"
	const surfaceForge = "          GIT_CONFIG_COUNT: ''\n          GIT_CONFIG_KEY_0: ''\n          GIT_CONFIG_VALUE_0: ''\n          GOPRIVATE: ''\n"
	const surfaceStep = surfaceHead + surfaceEvent + surfaceRest + "          IN_IMAGE_NETWORK: bridge\n" + surfaceForge + surfaceRun
	const publishTail = " && " + publishGuard + " }}\n"
	// publishHead opens the publish job's if.
	const publishHead = "    if: ${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && needs.preflight.result == 'success' && "
	const oredMergeGroup = " || github.event_name == 'merge_group' }}\n"
	gitleaksRest := termDraft + " && " + termRun + " && " + mqSkipTerm(gitleaksJob)
	gitleaksIf := "    if: ${{ (" + termDiff + ") && " + gitleaksRest + " }}\n"
	scopedIf := " && " + termScoped + " && " + mqSkipTerm(lintGatesJob) + " }}\n"
	for _, tc := range []struct{ name, old, new string }{
		{"full job tagged pr", `needs.fips.result }}" full`, `needs.fips.result }}" pr`},
		{"pr job tagged full", `needs.lint.result }}" pr`, `needs.lint.result }}" full`},
		{"unknown tag", `needs.image.result }}" code`, `needs.image.result }}" soon`},
		{"nightly job tagged full", `needs.soak.result }}" nightly`, `needs.soak.result }}" full`},
		{"full job tagged nightly", `needs.fips.result }}" full`, `needs.fips.result }}" nightly`},
		{"code job tagged pr", `needs.image.result }}" code`, `needs.image.result }}" pr`},
		{"untagged check", `needs.image.result }}" code`, `needs.image.result }}"`},
		{"gate misses a need", "needs: [preflight, toolchain, lint, image, integration-image, coverage, cross-build, runtimesecret, lint-gates, fips, integration, soak, tpm-swtpm, optee, template-harness, gitleaks]", "needs: [preflight, toolchain, lint, image, integration-image, coverage, cross-build, runtimesecret, lint-gates, fips, integration, tpm-swtpm, optee, template-harness, gitleaks]"},
		{"gate misses toolchain", "needs: [preflight, toolchain, lint, image,", "needs: [preflight, lint, image,"},
		{"gate misses integration-image", "image, integration-image, coverage,", "image, coverage,"},
		{"gate needs publish-integration-image", "runtimesecret, lint-gates, fips,", "runtimesecret, lint-gates, publish-integration-image, fips,"},
		{"toolchain tagged code", `needs.toolchain.result }}" once`, `needs.toolchain.result }}" code`},
		{"toolchain on a pool or a hit", " && " + termOnceMiss + " && ", " && "},
		{"integration-image tagged pr", `needs.integration-image.result }}" code`, `needs.integration-image.result }}" pr`},
		{"integration-image without its merge queue proof skip", " && " + termIntegrationImageProven + " }}", " }}"},
		{"a toolchain job's need without its handover terms", "    if: ${{ !" + cancelFunc + " && needs.preflight.result == 'success' && contains(fromJSON('[\"success\",\"skipped\"]'), needs.toolchain.result) && !github.event.pull_request.draft", "    if: ${{ !github.event.pull_request.draft"},
		{"integration names the image without the handed-over sum", "          SUM: ${{ needs.integration-image.outputs.apk_index_sum }}\n", "          SUM: none\n"},
		{"gate misses template-harness", "optee, template-harness, gitleaks]", "optee, gitleaks]"},
		{"gate misses gitleaks", "optee, template-harness, gitleaks]", "optee, template-harness]"},
		{"gate misses coverage", "image, coverage, cross-build,", "image, cross-build,"},
		{"gate misses cross-build", "coverage, cross-build, runtimesecret,", "coverage, runtimesecret,"},
		{"gate misses runtimesecret", "coverage, cross-build, runtimesecret,", "coverage, cross-build,"},
		{"gate misses lint-gates", "runtimesecret, lint-gates, fips,", "runtimesecret, fips,"},
		{"gate needs publish-images", "runtimesecret, lint-gates, fips,", "runtimesecret, lint-gates, publish-images, fips,"},
		{"lint-gates tagged pr", `needs.lint-gates.result }}" scoped`, `needs.lint-gates.result }}" pr`},
		{"lint-gates tagged full", `needs.lint-gates.result }}" scoped`, `needs.lint-gates.result }}" full`},
		{"lint-gates without its scope", scopedIf, " }}\n"},
		{"lint-gates job does not run make lint-gates", "make lint-gates GO_BUILD_TAGS", "make lint GO_BUILD_TAGS"},
		{"lint-gates job runs make -k", "make lint-gates GO_BUILD_TAGS", "make -k lint-gates GO_BUILD_TAGS"},
		{"image job names the image before reading the apk index", "          sum=$(scripts/apk-index-sum.sh)\n", "          sum=none\n"},
		{"lint-gates skipped on a docs-only PR", "      - name: make lint-gates\n        if: ${{ !cancelled() &&", "      - name: make lint-gates\n        if: ${{ needs.preflight.outputs.docs_only != 'true' && !cancelled() &&"}, //nolint:misspell // the Actions cancelled() function
		{"the lint job runs a lint-gates gate too", "\"$TOOLCHAIN_IMAGE\" make tidy-check lint-runtimesecret lint-integration\n", "\"$TOOLCHAIN_IMAGE\" make tidy-check lint-runtimesecret lint-integration check-scripts\n"},
		{"a lint step dropped", "\"$TOOLCHAIN_IMAGE\" make tidy-check lint-runtimesecret lint-integration\n", "\"$TOOLCHAIN_IMAGE\" make tidy-check\n"},
		{"a lint step back in the image job", "      - name: make build\n", "      - name: make lint\n        run: make lint GO_BUILD_TAGS=x\n      - name: make build\n"},
		{"preflight skips a draft again", "    timeout-minutes: 10       # v1.34", "    if: " + draftIf + "\n    timeout-minutes: 10       # v1.34"},
		{"lint job without its if", lintHead, lintNeeds},
		{"lint job on a draft's looser if", lintHead, lintNeeds + "    if: always()\n"},
		{"full job runs on a draft", fullIf, "    if: ${{ (" + termFull + ") && " + termRun + " }}\n"},
		{"full job runs every pull request again", fullIf, "    if: ${{ (" + termFull + ") && " + termDraft + " && " + termRun + " && " + termDocsPush + " }}\n"},
		{"full job runs on a docs-only push", fullIf, "    if: ${{ (" + termFull + ") && (" + termPRFull + ") && " + termDraft + " && " + termRun + " }}\n"},
		{"toolchain builds on a docs-only push", " && " + termOnceMiss + " && " + termDocsPush, " && " + termOnceMiss},
		{"full job runs a refused dispatch", fullIf, "    if: ${{ (" + termFull + ") && " + termDraft + " }}\n"},
		{"full job's run verdict ored away", fullIf, "    if: ${{ ((" + termFull + ") && " + termDraft + ") || " + termRun + " }}\n"},
		{"full job on a merge queue run, ored after its run verdict", fullIf, strings.Replace(fullIf, " }}\n", oredMergeGroup, 1)},
		{"full job's tier terms without their parentheses", fullIf, "    if: ${{ " + termFull + " && " + termPRFull + " && " + termDraft + " && " + termRun + " && " + termDocsPush + " }}\n"},
		{"nightly job's tier term without its parentheses", nightlyIf, strings.Replace(nightlyIf, "("+termNightly+")", termNightly, 1)},
		{"gitleaks on a merge queue run, ored after its run verdict", gitleaksIf, "    if: ${{ " + gitleaksRest + " && github.event_name == 'pull_request'" + oredMergeGroup},
		{"fips without the guard in needs", "    name: FIPS\n    needs: [preflight, toolchain]   # v1.34; v1.85.0: the run's one toolchain image\n", "    name: FIPS\n"},
		{"swtpm without the guard in needs", fullIf + "    needs: preflight   # v1.34\n", fullIf + "    needs: lint\n"},
		{"optee guarded through the image job only", "    needs: [preflight, toolchain]   # v1.34; optee reports on a docs-only PR; v1.85.0: the run's one toolchain image, which make integration-test-arm-trustzone compiles the test binary in\n", "    needs: [image]\n"},
		{"lint without the guard in needs", lintHead, lintName + lintRunsOn + lintIf},
		{"lint runs a refused dispatch", lintHead, lintNeeds + "    if: " + draftIf + "\n"},
		{"gate does not fail on a draft", gateDraftCheck, `[ "${DRAFT}" = never ]`},
		{"optee skips a pull request whose OP-TEE paths changed", " || needs.preflight.outputs.optee == 'true')", ")"},
		{"optee runs every pull request", " || needs.preflight.outputs.optee == 'true')", " || true)"},
		{"gate DRAFT flag differs", "          DRAFT: " + gateDraftEnv, "          DRAFT: ${{ github.event.pull_request.draft == false }}"},
		{"gate draft check does not exit", "            exit 1\n          fi\n          BAD=0", "            :\n          fi\n          BAD=0"},
		{"docs-only pattern undeclared", "  DOCS_ONLY_PATTERN:", "  DOCS_ONLY_PATTERN_X:"},
		{"releasability test undeclared", "  RELEASABILITY_TEST:", "  RELEASABILITY_TEST_X:"},
		{"lint-gates pattern undeclared", "  LINT_GATES_PATTERN:", "  LINT_GATES_PATTERN_X:"},
		{"gate not always", "    if: " + gateIf + "\n", "    if: ${{ success() }}\n"},
		{"gate skips every held draft", " && " + gateDraftSkip + " }}\n", " && !startsWith(needs.preflight.outputs.hold, 'draft') }}\n"},
		{"integration loses the path scope", " && " + termIntegration + " && " + termITShards + " }}\n", " && " + termITShards + " }}\n"},
		{"integration loses the selected shards", " && " + termITShards + " }}\n", " }}\n"},
		{"image loses the Go path scope", " && " + termGoPaths + " && " + mqSkipTerm("image"), " && " + mqSkipTerm("image")},
		{"lint-gates takes the Go path scope", "needs.preflight.outputs.verdict == 'run' && " + termScoped + " && ", "needs.preflight.outputs.verdict == 'run' && " + termGoPaths + " && " + termScoped + " && "},
		{"lint-gates takes the integration path scope", "needs.preflight.outputs.verdict == 'run' && " + termScoped + " && ", "needs.preflight.outputs.verdict == 'run' && " + termIntegration + " && " + termScoped + " && "},
		{"lint-gates without its merge queue proof skip", scopedIf, " && " + termScoped + " }}\n"},
		{"lint without its merge queue proof skip", lintHead, lintNeeds + "    if: " + guardedPRJobIf + "\n"},
		{"integration without its merge queue proof skip", " && " + mqSkipTerm(integrationJob) + " && " + termIntegration, " && " + termIntegration},
		{"lint-gates takes the lint job's skip", mqSkipTerm(lintGatesJob), mqSkipTerm(lintJob)},
		{"gitleaks on every event", "    if: ${{ (" + termDiff + ") && ", "    if: ${{ "},
		{"gate drops gitleaks's check", `needs.gitleaks.result }}" diff`, `needs.gitleaks.result }}" nightly`},
		{"gosec back in the lint job", "      - name: make build\n", "      - name: make gosec\n        run: scripts/in-toolchain-image.sh \"$TOOLCHAIN_IMAGE\" make gosec\n      - name: make build\n"},
		{"govulncheck back in the lint job", "      - name: make build\n", "      - name: make govulncheck\n        run: scripts/in-toolchain-image.sh \"$TOOLCHAIN_IMAGE\" make govulncheck govulncheck-runtimesecret\n      - name: make build\n"},
		{"the API diff's step removed", surfaceStep + "\n", ""},
		{"the API diff without a network", surfaceStep, surfaceHead + surfaceEvent + surfaceRest + "          IN_IMAGE_NETWORK: none\n" + surfaceForge + surfaceRun},
		{"the API diff with the runner's GIT_CONFIG_COUNT", "          GIT_CONFIG_COUNT: ''\n", ""},
		{"the API diff with the runner's GIT_CONFIG_KEY_0", "          GIT_CONFIG_KEY_0: ''\n", ""},
		{"the API diff with the runner's GIT_CONFIG_VALUE_0", "          GIT_CONFIG_VALUE_0: ''\n", ""},
		{"the API diff with the runner's GOPRIVATE", "          GOPRIVATE: ''\n", ""},
		{"the API diff with a GOPRIVATE", "          GOPRIVATE: ''\n", "          GOPRIVATE: forge.example\n"},
		{"the API diff on every event", surfaceHead + surfaceEvent, surfaceHead},
		{"the API diff on a merge queue run too", surfaceHead + surfaceEvent, surfaceHead + "(github.event_name == 'pull_request' || github.event_name == 'merge_group') && "},
		{"the API diff on every event but a pull request", surfaceHead + surfaceEvent, surfaceHead + "!(github.event_name == 'pull_request') && "},
		{"the API diff with a merge queue run ored at the end", surfaceStep, strings.Replace(surfaceStep, " }}\n", " || github.event_name == 'merge_group' }}\n", 1)},
		{"the API diff's failure ignored", surfaceStep, surfaceStep + " || true"},
		{"the API diff continues on error", surfaceStep, surfaceStep + "\n        continue-on-error: true"},
		{"the API diff in another job too", "      - name: make build\n", surfaceStep + "\n      - name: make build\n"},
		{"lint-gates with a network", "          IN_IMAGE_NETWORK: none   # CUSTOMIZE: bridge when", "          IN_IMAGE_NETWORK: bridge   # CUSTOMIZE: bridge when"},
		{"gate not always on merge_group", "(github.event_name == 'merge_group' || (startsWith(github.event_name, 'pull_request') && vars.CI_MERGE_QUEUE != 'true')) && always()", "(startsWith(github.event_name, 'pull_request') && vars.CI_MERGE_QUEUE != 'true') && always()"},
		{"gate not always on a pull request without the queue", "(startsWith(github.event_name, 'pull_request') && vars.CI_MERGE_QUEUE != 'true')", "(startsWith(github.event_name, 'pull_request') && vars.CI_MERGE_QUEUE == 'never')"},
		{"full job without its if", fullIf, ""},
		{"full job with a looser if", fullIf, "    if: github.event_name == 'push' || github.event_name == 'pull_request'\n"},
		{"nightly job without its if", nightlyIf, ""},
		{"soak without its status terms (v1.85.2)", nightlyIf, "    if: ${{ (" + termNightly + ") && " + termRun + " }}\n"},
		{"nightly job on the full tier's if", nightlyIf, fullIf},
		{"pr job needs a full job", lintNeeds, lintName + lintRunsOn + "    needs: [preflight, fips]\n"},
		{"pr job needs a nightly job", lintNeeds, lintName + lintRunsOn + "    needs: [preflight, soak]\n"},
		{"gate FULL_TIER flag differs", "          FULL_TIER: " + fullTierEnv, "          FULL_TIER: ${{ github.event_name == 'push' }}"},
		{"gate NIGHTLY flag differs", "          NIGHTLY: " + nightlyTierIf, "          NIGHTLY: ${{ github.event_name == 'schedule' }}"},
		{"gate drops check()", gateCheckFunc, "chk() {"},
		{"workflow CI_FULL_TIER back on every pull request", "  CI_FULL_TIER: " + fullTierIf, "  CI_FULL_TIER: ${{ " + termFull + " }}"},
		{"workflow CI_FULL_TIER differs", "  CI_FULL_TIER: " + fullTierIf, "  CI_FULL_TIER: ${{ github.event_name != 'pull_request' || contains(github.event.pull_request.labels.*.name, 'ci:full') }}"},
		{"labeled type added back", "types: [opened, synchronize, reopened, ready_for_review]", "types: [opened, synchronize, reopened, ready_for_review, labeled]"},
		{"gate on a self-hosted label", "    name: CI Gate\n    runs-on: " + ciGateRunner, "    name: CI Gate\n    runs-on: ci-gate"},
		{"deps-check back in the PR gate", "      - name: make build\n", "      - name: make deps-check\n        run: scripts/in-toolchain-image.sh \"$TOOLCHAIN_IMAGE\" make deps-check\n      - name: make build\n"},
		{"make security back in the image job", "      - name: make build\n", "      - name: make security\n        run: scripts/in-toolchain-image.sh \"$TOOLCHAIN_IMAGE\" make security\n      - name: make build\n"},
		{"gate without its held step", "      - name: " + gateHeldStep + "\n", "      - name: Report a hold\n"},
		{"gate checks a held run", "        if: " + gateCheckIf + "   # v1.70\n", ""},
		{"gate uses an action", "      - name: Fail closed on any non-success\n", "      - uses: actions/checkout@abc # v7\n      - name: Fail closed on any non-success\n"},
		{"publish-images runs", " && " + publishGuard + " }}\n", " }}\n"},
		{"publish-images guard ored away", " && " + publishGuard + " }}\n", " || " + publishGuard + " }}\n"},
		{"publish-images on a merge queue run, ored after the guard", publishTail, " && " + publishGuard + oredMergeGroup},
		{"publish-images on a merge queue run, ored after a term behind the guard", publishTail, " && " + publishGuard + " && " + termRun + oredMergeGroup},
		{"publish-images on a merge queue run, ored before the guard", publishHead, strings.Replace(publishHead, "${{ ", "${{ github.event_name == 'merge_group' || ", 1)},
		{"publish-images guard between two expressions", publishTail, " }} && " + publishGuard + " && ${{ true }}\n"},
		{"publish-images with text before its expression", publishHead, strings.Replace(publishHead, "${{ ", "true && ${{ ", 1)},
		{"publish-images with text after its expression", publishTail, " && " + publishGuard + " && true }} && true\n"},
		{"lint job's expression in a literal block, which ends in a newline", lintHead, lintNeeds + strings.Replace(lintIf, "if: ", "if: |\n      ", 1)},
		{"lint job's expression in a folded block, which ends in a newline", lintHead, lintNeeds + strings.Replace(lintIf, "if: ", "if: >\n      ", 1)},
		{"govulncheck step with text after its expression", " && needs.preflight.outputs.gomod == 'true' }}", " && needs.preflight.outputs.gomod == 'true' }} && true"},
		{"publish-images back on RELEASE_RUNNER", " && " + publishGuard + " }}\n", " && (" + publishGuard + " || vars.RELEASE_RUNNER == 'true') }}\n"},
		{"publish-images dropped", "  publish-images:\n", "  publish-images-x:\n"},
		{"timeout off its value", "    timeout-minutes: 56 ", "    timeout-minutes: 90 "},
		{"job without a timeout", "    timeout-minutes: 5        # v1.30\n", ""},
		{"failure-issue in CI Gate's needs", "template-harness, gitleaks]   # v1.34", "template-harness, gitleaks, failure-issue]   # v1.34"},
		{"failure-issue misses a job", "    needs: [preflight, toolchain, publish-images, lint,", "    needs: [preflight, toolchain, lint,"},
		{"failure-issue calls another workflow", "    uses: " + failureIssueUses + "\n", "    uses: ./.github/workflows/other.yml\n"},
		{"failure-issue on every event", "    if: " + failureIssueIf + "\n", "    if: ${{ always() }}\n"},
		{"govulncheck step on every pull request", " && needs.preflight.outputs.gomod == 'true' }}", " }}"},
		{"govulncheck step renamed", "      - name: " + govulncheckStep + "\n", "      - name: govulncheck\n"},
		{"govulncheck step scans the root module only", govulncheckRun, `scripts/in-toolchain-image.sh "$TOOLCHAIN_IMAGE" "govulncheck ./..."`},
		{"govulncheck step runs a second scan", govulncheckRun, `scripts/in-toolchain-image.sh "$TOOLCHAIN_IMAGE" "make govulncheck govulncheck-runtimesecret"`},
		{"govulncheck step without a network", govulncheckHead + "bridge\n", govulncheckHead + "none\n"},
		{"govulncheck step removed", govulncheckHead + "bridge\n        run: |\n          " + govulncheckRun + "\n", "      - name: nothing\n        run: |\n          true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(ci, tc.old) {
				t.Fatalf("%s no longer contains %q; update this case", ciWorkflowFile, tc.old)
			}
			bad, err := ciTierViolations([]byte(strings.Replace(ci, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(bad) == 0 {
				t.Fatal("no violation; want a refusal")
			}
		})
	}

	const imageCheck = "          check image       \"${{ needs.image.result }}\" code\n"
	for _, tc := range []struct{ name, old, new string }{
		{"job missing from the gate checks", imageCheck, ""},
		{"lint-gates missing from the gate checks", "          check lint-gates  \"${{ needs.lint-gates.result }}\" scoped\n", ""},
		{"job checked twice", imageCheck, imageCheck + imageCheck},
		{"check names another job", `check lint        "${{ needs.lint.`, `check lint        "${{ needs.image.`},
		{"check names a job outside needs", imageCheck, imageCheck + "          check publish-images \"${{ needs.publish-images.result }}\" pr\n"},
		{"check before check()", "          BAD=0\n", "          BAD=0\n" + imageCheck},
		{"check() defined twice", "      - name: Fail closed on any non-success\n", "      - name: Twice\n        run: |\n          check() { :; }\n      - name: Fail closed on any non-success\n"},
		{"no check()", gateCheckFunc, "chk() {"},
		{"no BAD=0", "          BAD=0\n", ""},
		{"no exit $BAD", "          exit $BAD\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(ci, tc.old) {
				t.Fatalf("%s no longer contains %q; update this case", ciWorkflowFile, tc.old)
			}
			bad, err := gateCheckViolations([]byte(strings.Replace(ci, tc.old, tc.new, 1)))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if len(bad) == 0 {
				t.Fatal("no violation; want a refusal")
			}
		})
	}

	const wantConc = "concurrency:\n  group: " + refConcurrencyGroup + "\n  cancel-in-progress: true\n"
	for _, tc := range []struct {
		name, file, src string
		wantBad         bool
	}{
		{"pull_request without concurrency", "x.yml", "on: [pull_request]\njobs: {}\n", true},
		{"pull_request, global group", "x.yml", "on: pull_request\nconcurrency:\n  group: ci\n  cancel-in-progress: true\njobs: {}\n", true},
		{"pull_request, no cancel", "x.yml", "on:\n  pull_request:\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\njobs: {}\n", true},
		{"pull_request, main shares the ref group", "x.yml", "on:\n  pull_request:\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\n  cancel-in-progress: true\njobs: {}\n", true},
		{"pull_request, cancel by expression", "x.yml", "on:\n  pull_request:\nconcurrency:\n  group: " + refConcurrencyGroup + "\n  cancel-in-progress: ${{ github.ref != 'refs/heads/main' }}\njobs: {}\n", true},
		{"pull_request, main pushes share a group", "x.yml", "on:\n  pull_request:\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref == 'refs/heads/main' && format('main-{0}', github.event_name) || github.ref }}\n  cancel-in-progress: true\njobs: {}\n", true},
		{"pull_request, per-commit main group", "x.yml", "on:\n  pull_request:\n" + wantConc + "jobs: {}\n", false},
		{"pull_request, v1.53 main-event group", "x.yml", "on:\n  pull_request:\nconcurrency:\n  group: " + mainEventConcurrencyGroup + "\n  cancel-in-progress: true\njobs: {}\n", false},
		{"ci.yml, v1.53 main-event group", "ci.yml", "on:\n  pull_request:\n  schedule:\n    - cron: '" + ciSchedule + "'\nconcurrency:\n  group: " + mainEventConcurrencyGroup + "\n  cancel-in-progress: true\njobs: {}\n", true},
		{"ci.yml, v1.61 group", "ci.yml", "on:\n  pull_request:\n  schedule:\n    - cron: '" + ciSchedule + "'\n" + wantConc + "jobs: {}\n", false},
		{"ci.yml, v1.81 pull-request-only cancel", "ci.yml", "on:\n  pull_request:\n  schedule:\n    - cron: '" + ciSchedule + "'\nconcurrency:\n  group: " + refConcurrencyGroup + "\n  cancel-in-progress: " + prOnlyCancel + "\njobs: {}\n", false},
		{"ci.yml, v1.81 cancel without schedule", "ci.yml", "on:\n  pull_request:\n  schedule:\n    - cron: '" + ciSchedule + "'\nconcurrency:\n  group: " + refConcurrencyGroup + "\n  cancel-in-progress: ${{ github.event_name != 'push' && github.event_name != 'merge_group' }}\njobs: {}\n", true},
		{"push only, no concurrency", "x.yml", "on:\n  push:\njobs: {}\n", false},
		{"scheduled", "x.yml", "on:\n  schedule:\n    - cron: '0 3 * * *'\n  workflow_dispatch:\njobs: {}\n", true},
		{"nightly.yml on its slot", "nightly.yml", "on:\n  schedule:\n    - cron: '" + nightlySchedule + "'\n  workflow_dispatch:\njobs: {}\n", false},
		{"nightly.yml on another cron", "nightly.yml", "on:\n  schedule:\n    - cron: '0 3 * * *'\n  workflow_dispatch:\njobs: {}\n", true},
		{"nightly.yml dispatch only", "nightly.yml", "on:\n  workflow_dispatch:\njobs: {}\n", true},
		{"nightly.yml on its slot without dispatch", "nightly.yml", "on:\n  schedule:\n    - cron: '" + nightlySchedule + "'\njobs: {}\n", true},
		{"automerge.yml on the retired sweep", "automerge.yml", "on:\n  schedule:\n    - cron: '*/30 * * * *'\njobs: {}\n", true},
		{"automerge.yml on its events", "automerge.yml", "on:\n  pull_request_target:\n    types: [unlabeled]\n  workflow_run:\n    workflows: [CI]\n    types: [completed]\njobs: {}\n", false},
		{"ci.yml scheduled", "ci.yml", "on:\n  schedule:\n    - cron: '" + ciSchedule + "'\njobs: {}\n", false},
		{"ci.yml unscheduled", "ci.yml", "on:\n  push:\njobs: {}\n", true},
		{"ci.yml scheduled twice", "ci.yml", "on:\n  schedule:\n    - cron: '" + ciSchedule + "'\n    - cron: '0 16 * * *'\njobs: {}\n", true},
		{"ci.yml on another cron", "ci.yml", "on:\n  schedule:\n    - cron: '0 3 * * *'\njobs: {}\n", true},
		{"codeql.yml on its weekly scan", "codeql.yml", "on:\n  schedule:\n    - cron: '17 4 * * 2'\njobs: {}\n", false},
		{"another workflow on the codeql cron", "scans.yml", "on:\n  schedule:\n    - cron: '17 4 * * 2'\njobs: {}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := workflowTriggerViolations(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if (len(bad) > 0) != tc.wantBad {
				t.Fatalf("violations = %v, want a refusal: %v", bad, tc.wantBad)
			}
		})
	}
}

// TestCIGateSummaryPassesOnlyUnselectedFullSkips drives build/ci/summary.sh,
// the gate's script: a skip passes only for a full or nightly job in a run
// that did not select its tier.
func TestCIGateSummaryPassesOnlyUnselectedFullSkips(t *testing.T) {
	script := filepath.Join(repoRoot(t), "build", "ci", "summary.sh")
	for _, tc := range []struct {
		name   string
		args   []string
		wantOK bool
	}{
		{"all pass, every tier", []string{"true", "true", "pr:lint=success", "full:fips=success", "nightly:soak=success"}, true},
		{"full skipped, not selected", []string{"false", "false", "pr:lint=success", "full:fips=skipped", "nightly:soak=skipped"}, true},
		{"full skipped, selected", []string{"true", "false", "pr:lint=success", "full:fips=skipped"}, false},
		{"nightly skipped, not selected", []string{"true", "false", "pr:lint=success", "full:fips=success", "nightly:soak=skipped"}, true},
		{"nightly skipped, selected", []string{"true", "true", "pr:lint=success", "nightly:soak=skipped"}, false},
		{"pr skipped", []string{"false", "false", "pr:lint=skipped", "full:fips=skipped"}, false},
		{"full failed, not selected", []string{"false", "false", "pr:lint=success", "full:fips=failure"}, false},
		{"nightly failed, not selected", []string{"false", "false", "pr:lint=success", "nightly:soak=failure"}, false},
		{"full cancelled", []string{"false", "false", "pr:lint=success", "full:fips=cancelled"}, false}, //nolint:misspell // the forge's result value is spelled "cancelled"
		{"pr failed", []string{"true", "true", "pr:lint=failure", "full:fips=success"}, false},
		{"untagged", []string{"false", "false", "lint=success"}, false},
		{"unknown tier", []string{"false", "false", "soon:fips=skipped"}, false},
		{"empty result", []string{"true", "true", "pr:lint="}, false},
		{"full flag not a boolean", []string{"", "false", "pr:lint=success"}, false},
		{"nightly flag not a boolean", []string{"false", "", "pr:lint=success"}, false},
		{"no jobs", []string{"false", "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("sh", append([]string{script, "a CI job did not pass"}, tc.args...)...)
			out, err := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			if err != nil && !errors.As(err, &exitErr) {
				t.Fatalf("running %s: %v", script, err)
			}
			if (err == nil) != tc.wantOK {
				t.Fatalf("exit ok = %v, want %v; output:\n%s", err == nil, tc.wantOK, out)
			}
		})
	}
}

// TestCIGateCheckPassesOnlyExplainedSkips drives the gate's check() as ci.yml
// carries it (v1.30): a skip passes only when the run did not select the
// job's tier, the PR was docs-only (code), no changed file matched
// LINT_GATES_PATTERN (scoped), or the schedule guard proved the tree by a
// named run (any tier but nightly), or the push to main changed documentation
// only (once, code, scoped and full); every other result but success fails.
func TestCIGateCheckPassesOnlyExplainedSkips(t *testing.T) {
	var wf tieredWorkflow
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(repoRoot(t), ciWorkflowFile))), &wf); err != nil {
		t.Fatalf("parse %s: %v", ciWorkflowFile, err)
	}
	requireTool(t, "bash")
	var fn string
	for _, st := range wf.Jobs[ciGateJob].Steps {
		if def := strings.Index(st.Run, gateCheckFunc); def >= 0 {
			if end := strings.Index(st.Run[def:], "\n}\n"); end >= 0 {
				fn = st.Run[def : def+end+3]
			}
		}
	}
	if fn == "" {
		t.Fatalf("%s: job %s defines no `%s ... }`", ciWorkflowFile, ciGateJob, gateCheckFunc)
	}
	script := fn + "BAD=0\ncheck job \"$RESULT\" \"$TIER\"\nexit $BAD\n"
	// plain is a plain PR's run: no optional tier selected, the guard's `run`.
	plain := map[string]string{"FULL_TIER": "false", "NIGHTLY": "false", "SCHEDULE_GUARD": "run", "PROOF": "", "DOCS_ONLY": "false", "DOCS_PUSH": "false", "LINT_GATES_SEL": "true"}
	docsPush := map[string]string{"FULL_TIER": "true", "DOCS_PUSH": "true"}
	proven := map[string]string{"SCHEDULE_GUARD": "proven", "PROOF": "42"}
	for _, tc := range []struct {
		name, result, tier string
		env                map[string]string
		wantOK             bool
	}{
		{"pr passed", "success", "pr", nil, true},
		{"pr skipped", "skipped", "pr", nil, false},
		{"pr failed", "failure", "pr", nil, false},
		{"full skipped, not selected", "skipped", "full", nil, true},
		{"full skipped, selected", "skipped", "full", map[string]string{"FULL_TIER": "true"}, false},
		{"full failed, not selected", "failure", "full", nil, false},
		{"full cancelled", "cancelled", "full", nil, false}, //nolint:misspell // the forge's result value is spelled "cancelled"
		{"nightly skipped, not selected", "skipped", "nightly", nil, true},
		{"nightly skipped, selected", "skipped", "nightly", map[string]string{"NIGHTLY": "true"}, false},
		{"nightly skipped on a proven tree", "skipped", "nightly", map[string]string{"NIGHTLY": "true", "SCHEDULE_GUARD": "proven", "PROOF": "42"}, false},
		{"code skipped, docs-only", "skipped", "code", map[string]string{"DOCS_ONLY": "true"}, true},
		{"code skipped, not docs-only", "skipped", "code", nil, false},
		{"scoped skipped, no file matched", "skipped", "scoped", map[string]string{"LINT_GATES_SEL": "false"}, true},
		{"scoped skipped, a file matched", "skipped", "scoped", nil, false},
		{"pr skipped on a proven tree", "skipped", "pr", proven, true},
		{"pr skipped, proven without a run", "skipped", "pr", map[string]string{"SCHEDULE_GUARD": "proven"}, false},
		{"full skipped on a docs-only push", "skipped", "full", docsPush, true},
		{"full failed on a docs-only push", "failure", "full", docsPush, false},
		{"pr skipped on a docs-only push", "skipped", "pr", docsPush, false},
		{"empty result", "", "pr", nil, false},
		{"unknown tier skipped", "skipped", "soon", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// bash, as Actions runs the step: check() uses [[ ]] since v1.87.0.
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "RESULT="+tc.result, "TIER="+tc.tier)
			for k, v := range plain {
				if o, ok := tc.env[k]; ok {
					v = o
				}
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			out, err := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			if err != nil && !errors.As(err, &exitErr) {
				t.Fatalf("running check(): %v", err)
			}
			if (err == nil) != tc.wantOK {
				t.Fatalf("exit ok = %v, want %v; output:\n%s", err == nil, tc.wantOK, out)
			}
		})
	}
}

// lintSweepsRule opens the make rule nightly.yml's Lint sweeps job looks for
// (nightly-template v1.9); the rest of the line is its prerequisites.
// shellQuoted is a quoted shell word that expands nothing.
var (
	lintSweepsRule = regexp.MustCompile(`^lint-sweeps[ \t]*:([^=].*)?$`)
	shellQuoted    = regexp.MustCompile(`'[^']*'|"[^"$` + "`" + `]*"`)
)

// printsOnly reports whether a recipe line does nothing but print or
// succeed: `true`, `:`, or one echo or printf whose words, outside quotes,
// join no second command and expand nothing.
func printsOnly(recipe string) bool {
	cmd := strings.TrimLeft(strings.TrimSpace(recipe), "@+- \t")
	if cmd == "true" || cmd == ":" {
		return true
	}
	word, rest, _ := strings.Cut(cmd, " ")
	if word != "echo" && word != "printf" {
		return false
	}
	return !strings.ContainsAny(shellQuoted.ReplaceAllString(rest, ""), ";&|$`")
}

// lintSweepsViolations lists the lint-sweeps rules of a Makefile that sweep
// nothing: no prerequisite, and a recipe that is empty or only prints. The
// nightly job builds the toolchain image whenever the rule exists, whatever
// it runs, so a rule that only prints costs an image build on every nightly
// run and checks nothing. A Makefile with no such rule has no violation: the
// job then prints that there is nothing to run and builds no image.
func lintSweepsViolations(makefile string) []string {
	lines := strings.Split(makefile, "\n")
	var bad []string
	for i, line := range lines {
		m := lintSweepsRule.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		prerequisites, _, _ := strings.Cut(m[1], "#")
		sweeps := strings.TrimSpace(prerequisites) != ""
		for _, recipe := range lines[i+1:] {
			if !strings.HasPrefix(recipe, "\t") {
				break
			}
			if strings.TrimSpace(recipe) != "" && !printsOnly(recipe) {
				sweeps = true
			}
		}
		if !sweeps {
			bad = append(bad, fmt.Sprintf("line %d: the lint-sweeps target runs no sweep; remove it until it has one, because nightly.yml builds the toolchain image whenever the target exists", i+1))
		}
	}
	return bad
}

func TestLintSweepsTargetRunsASweep(t *testing.T) {
	for _, b := range lintSweepsViolations(readFile(t, filepath.Join(repoRoot(t), "Makefile"))) {
		t.Errorf("Makefile: %s", b)
	}
	for _, tc := range []struct {
		name, makefile string
		wantBad        bool
	}{
		{"no target", "lint:\n\tgo vet ./...\n", false},
		{"a target that only prints", ".PHONY: lint-sweeps\nlint-sweeps:\n\t@echo \"OK: no lint sweep\"\n", true},
		{"a target that prints a sentence with a semicolon", "lint-sweeps:\n\t@echo \"OK: no sweep; it's all in the lint job\"\n", true},
		{"a target that prints, then runs a command", "lint-sweeps:\n\t@echo sweeping; go vet ./...\n", false},
		{"a target with no recipe", "lint-sweeps:\n\nlint:\n\tgo vet ./...\n", true},
		{"a target that only succeeds", "lint-sweeps: # nothing yet\n\t@true\n", true},
		{"a target that prints and runs a command", "lint-sweeps:\n\t@echo sweeping\n\tgo vet ./...\n", false},
		{"a target that prints a command's output", "lint-sweeps:\n\t@echo \"$$(go vet ./... 2>&1)\"\n", false},
		{"a target with a prerequisite", "lint-sweeps: lint-duplicates\n", false},
		{"a variable of the same name", "lint-sweeps := lint-duplicates\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bad := lintSweepsViolations(tc.makefile); (len(bad) > 0) != tc.wantBad {
				t.Fatalf("violations: %v, want any: %v", bad, tc.wantBad)
			}
		})
	}
}
