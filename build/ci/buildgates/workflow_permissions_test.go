package buildgates

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// Every workflow declares a top-level `permissions:` block, and that block
// grants no write scope. Without one, the workflow token takes the repository's
// default, which on a forge or mirror configured permissively is write on
// everything; a job that needs more says so in its own `permissions:`, where a
// reviewer sees the grant next to the job that uses it.

// workflowPermissionScopes are the scopes of a workflow token (GitHub Actions
// "Controlling permissions for GITHUB_TOKEN"). A scope not listed is refused, so
// a mistyped one cannot look like a grant that is not there.
var workflowPermissionScopes = map[string]bool{
	"actions": true, "attestations": true, "checks": true,
	"contents": true, "deployments": true, "discussions": true, "id-token": true,
	"issues": true, "models": true, "packages": true, "pages": true,
	"pull-requests": true, "security-events": true, "statuses": true,
}

// permissionsViolations returns what is wrong with one workflow's source,
// or nil when it is acceptable.
func permissionsViolations(src []byte) ([]string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	var bad []string
	perms, ok := doc["permissions"]
	switch {
	case !ok:
		bad = append(bad, "no top-level `permissions:` block")
	case perms == nil:
		bad = append(bad, "top-level `permissions:` is empty (null); write `permissions: {}` or the scopes needed")
	default:
		// Fail closed: only these shapes and values pass, so an expression,
		// a typo or a future write-capable value is refused, not waved through.
		switch p := perms.(type) {
		case string:
			if p != "read-all" {
				bad = append(bad, fmt.Sprintf("top-level `permissions: %s`; want read-all, {} or a mapping of scopes at read or none", p))
			}
		case map[string]any:
			for scope, level := range p {
				if !workflowPermissionScopes[scope] {
					bad = append(bad, fmt.Sprintf("top-level `permissions:` names %q, which is not a workflow token scope", scope))
					continue
				}
				if l, isString := level.(string); !isString || (l != "read" && l != "none") {
					bad = append(bad, fmt.Sprintf("top-level `permissions: %s: %v`; want read or none, and grant write in the one job that needs it", scope, level))
				}
			}
		default:
			bad = append(bad, fmt.Sprintf("top-level `permissions:` is a %T, want read-all, {} or a mapping of scopes", perms))
		}
	}
	return bad, nil
}

func TestWorkflowsDeclareLeastPrivilegePermissions(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	if len(files) < minWorkflowFiles {
		t.Fatalf("discovery floor: found %d workflow file(s), want at least %d; the gate would check nothing", len(files), minWorkflowFiles)
	}
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join(root, f))
			if err != nil {
				t.Fatalf("read %s: %v", f, err)
			}
			bad, err := permissionsViolations(src)
			if err != nil {
				t.Fatalf("parse %s: %v", f, err)
			}
			for _, b := range bad {
				t.Errorf("%s: %s", f, b)
			}
		})
	}
}

// TestWorkflowPermissionsGate_RefusesWhatItMustRefuse pins the check against
// hand-written workflows, so a rewrite that stops looking cannot pass.
func TestWorkflowPermissionsGate_RefusesWhatItMustRefuse(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		wantBad   bool
	}{
		{"none", "name: x\non: push\njobs: {}\n", true},
		{"null", "name: x\npermissions:\njobs: {}\n", true},
		{"write-all", "name: x\npermissions: write-all\njobs: {}\n", true},
		{"scope write", "name: x\npermissions:\n  contents: write\njobs: {}\n", true},
		{"a list", "name: x\npermissions: [contents]\njobs: {}\n", true},
		{"unknown scalar", "name: x\npermissions: read\njobs: {}\n", true},
		{"empty string", "name: x\npermissions: ''\njobs: {}\n", true},
		{"expression scalar", "name: x\npermissions: ${{ vars.PERMS }}\njobs: {}\n", true},
		{"expression level", "name: x\npermissions:\n  contents: ${{ vars.LEVEL }}\njobs: {}\n", true},
		{"unknown level", "name: x\npermissions:\n  contents: admin\njobs: {}\n", true},
		{"boolean level", "name: x\npermissions:\n  contents: true\njobs: {}\n", true},
		{"mapping level", "name: x\npermissions:\n  contents: {level: read}\njobs: {}\n", true},
		{"null level", "name: x\npermissions:\n  contents:\njobs: {}\n", true},
		{"unknown scope", "name: x\npermissions:\n  content: read\njobs: {}\n", true},
		{"one scope write among reads", "name: x\npermissions:\n  contents: read\n  id-token: write\njobs: {}\n", true},
		{"scope none", "name: x\npermissions:\n  contents: none\njobs: {}\n", false},
		{"several scopes", "name: x\npermissions:\n  contents: read\n  pull-requests: read\n  id-token: none\njobs: {}\n", false},
		{"read", "name: x\npermissions:\n  contents: read\njobs: {}\n", false},
		{"read-all", "name: x\npermissions: read-all\njobs: {}\n", false},
		{"empty mapping", "name: x\npermissions: {}\njobs: {}\n", false},
		{"write only in a job", "name: x\npermissions:\n  contents: read\njobs:\n  a:\n    permissions:\n      contents: write\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := permissionsViolations([]byte(tc.src))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if (len(bad) > 0) != tc.wantBad {
				t.Fatalf("violations = %v, want a refusal: %v", bad, tc.wantBad)
			}
		})
	}
}

// A job that calls a local reusable workflow (`uses: ./.github/workflows/f.yml`)
// grants the called workflow at most its own `permissions:` (or, when it has
// none, the caller's top-level block). A called workflow that declares a scope,
// at its top level or on a job, above what the caller grants makes GitHub refuse
// the whole calling run at startup, before any job runs.

// permissionLevels orders the levels of one scope.
var permissionLevels = map[string]int{"none": 0, "read": 1, "write": 2}

// permissionGrant reads a `permissions:` value into scope -> level. A nil
// value (key absent) grants nothing.
func permissionGrant(v any) (map[string]int, error) {
	out := map[string]int{}
	switch p := v.(type) {
	case nil:
		return out, nil
	case string:
		var level int
		switch p {
		case "read-all":
			level = permissionLevels["read"]
		case "write-all":
			level = permissionLevels["write"]
		default:
			return nil, fmt.Errorf("`permissions: %s` is not read-all, write-all or a mapping", p)
		}
		for scope := range workflowPermissionScopes {
			out[scope] = level
		}
		return out, nil
	case map[string]any:
		for scope, level := range p {
			l, isString := level.(string)
			n, known := permissionLevels[l]
			if !isString || !known || !workflowPermissionScopes[scope] {
				return nil, fmt.Errorf("`permissions: %s: %v` is not a scope at none, read or write", scope, level)
			}
			out[scope] = n
		}
		return out, nil
	default:
		return nil, fmt.Errorf("`permissions:` is a %T, want a string or a mapping", v)
	}
}

// permissionAsk is one `permissions:` block a called workflow declares.
type permissionAsk struct {
	where string
	perms any
}

// reusableCallViolations checks every local reusable-workflow call among
// workflows (repository-relative path -> source).
func reusableCallViolations(workflows map[string][]byte) ([]string, error) {
	type job struct {
		Uses        string `yaml:"uses"`
		Permissions any    `yaml:"permissions"`
	}
	type doc struct {
		Permissions any            `yaml:"permissions"`
		Jobs        map[string]job `yaml:"jobs"`
	}
	docs := map[string]doc{}
	for path, src := range workflows {
		var d doc
		if err := yaml.Unmarshal(src, &d); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		docs[filepath.ToSlash(path)] = d
	}
	var bad []string
	for _, caller := range slices.Sorted(maps.Keys(docs)) {
		d := docs[caller]
		for _, name := range slices.Sorted(maps.Keys(d.Jobs)) {
			j := d.Jobs[name]
			if !strings.HasPrefix(j.Uses, "./") {
				continue
			}
			callee := strings.TrimPrefix(j.Uses, "./")
			cd, ok := docs[callee]
			if !ok {
				bad = append(bad, fmt.Sprintf("%s job %s calls %s, which is not a workflow here", caller, name, j.Uses))
				continue
			}
			grantSrc := j.Permissions
			if grantSrc == nil {
				grantSrc = d.Permissions
			}
			granted, err := permissionGrant(grantSrc)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s job %s: %v", caller, name, err))
				continue
			}
			asks := []permissionAsk{{"top level", cd.Permissions}}
			for _, cj := range slices.Sorted(maps.Keys(cd.Jobs)) {
				asks = append(asks, permissionAsk{"job " + cj, cd.Jobs[cj].Permissions})
			}
			for _, a := range asks {
				want, err := permissionGrant(a.perms)
				if err != nil {
					bad = append(bad, fmt.Sprintf("%s %s: %v", callee, a.where, err))
					continue
				}
				for _, scope := range slices.Sorted(maps.Keys(want)) {
					if want[scope] > granted[scope] {
						bad = append(bad, fmt.Sprintf("%s job %s grants %s: %s, but %s %s asks for %s: %s; GitHub refuses the run at startup",
							caller, name, scope, levelName(granted[scope]), callee, a.where, scope, levelName(want[scope])))
					}
				}
			}
		}
	}
	return bad, nil
}

func levelName(n int) string {
	for name, l := range permissionLevels {
		if l == n {
			return name
		}
	}
	return fmt.Sprint(n)
}

func TestReusableWorkflowsAskNoMoreThanCallersGrant(t *testing.T) {
	root := repoRoot(t)
	files := workflowFiles(t, root)
	if len(files) < minWorkflowFiles {
		t.Fatalf("discovery floor: found %d workflow file(s), want at least %d; the gate would check nothing", len(files), minWorkflowFiles)
	}
	srcs := map[string][]byte{}
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		srcs[f] = src
	}
	bad, err := reusableCallViolations(srcs)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, b := range bad {
		t.Error(b)
	}
}

// TestReusableCallGate_RefusesWhatItMustRefuse pins the call check against
// hand-written caller and callee pairs.
func TestReusableCallGate_RefusesWhatItMustRefuse(t *testing.T) {
	const callee = ".github/workflows/callee.yml"
	const caller = ".github/workflows/caller.yml"
	call := func(target, jobPerms string) string {
		return "name: c\npermissions:\n  contents: read\njobs:\n  f:\n    uses: ./" + target + "\n" + jobPerms
	}
	for _, tc := range []struct {
		name, caller, callee string
		wantBad              bool
	}{
		{"callee top level above the job grant", call(callee, "    permissions:\n      issues: write\n"),
			"on: workflow_call\npermissions:\n  contents: read\njobs:\n  a:\n    permissions:\n      issues: write\n", true},
		{"callee job write above a read grant", call(callee, "    permissions:\n      issues: read\n"),
			"on: workflow_call\npermissions: {}\njobs:\n  a:\n    permissions:\n      issues: write\n", true},
		{"callee read-all against one scope", call(callee, "    permissions:\n      contents: read\n"),
			"on: workflow_call\npermissions: read-all\njobs: {}\n", true},
		{"callee not there", call(".github/workflows/gone.yml", "    permissions: {}\n"),
			"on: workflow_call\npermissions: {}\njobs: {}\n", true},
		{"no job grant, top level short", call(callee, ""),
			"on: workflow_call\npermissions: {}\njobs:\n  a:\n    permissions:\n      issues: write\n", true},
		{"empty job grant does not fall back", call(callee, "    permissions: {}\n"),
			"on: workflow_call\npermissions:\n  contents: read\njobs: {}\n", true},
		{"callee write-all against read-all", call(callee, "    permissions: read-all\n"),
			"on: workflow_call\npermissions: write-all\njobs: {}\n", true},
		{"caller grant unreadable", call(callee, "    permissions: read\n"),
			"on: workflow_call\npermissions: {}\njobs: {}\n", true},
		{"callee ask unreadable", call(callee, "    permissions: write-all\n"),
			"on: workflow_call\npermissions: read\njobs: {}\n", true},
		{"call after a job that calls nothing", "name: c\npermissions: {}\njobs:\n  a:\n    runs-on: x\n  f:\n    uses: ./" + callee + "\n",
			"on: workflow_call\npermissions:\n  contents: read\njobs: {}\n", true},
		{"callee empty top level", call(callee, "    permissions:\n      issues: write\n"),
			"on: workflow_call\npermissions: {}\njobs:\n  a:\n    permissions:\n      issues: write\n", false},
		{"write grant covers read", call(callee, "    permissions:\n      issues: write\n      contents: write\n"),
			"on: workflow_call\npermissions:\n  contents: read\njobs:\n  a:\n    permissions:\n      issues: write\n", false},
		{"no job grant falls back to top level", call(callee, ""),
			"on: workflow_call\npermissions:\n  contents: read\njobs:\n  a:\n    permissions:\n      contents: none\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := reusableCallViolations(map[string][]byte{caller: []byte(tc.caller), callee: []byte(tc.callee)})
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if (len(bad) > 0) != tc.wantBad {
				t.Fatalf("violations = %v, want a refusal: %v", bad, tc.wantBad)
			}
		})
	}
}
