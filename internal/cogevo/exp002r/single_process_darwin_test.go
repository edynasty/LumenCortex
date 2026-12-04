//go:build darwin && cgo

package exp002r

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Real Seatbelt jobs: disposition and reason come from the pre-launch
// prediction and the structured wait status; the command still runs unchanged.
func TestSingleProcessDispositionUnderAgentSandbox(t *testing.T) {
	rt, _ := opusFinalSandboxTaskRuntime(t)
	type row struct {
		cmd    string
		exit   int
		disp   ToolDisposition
		reason ToolDispositionReason
	}
	rows := []row{
		{"python3 -m unittest discover -s tests", 1, ToolDispositionDomainFailure, ""},
		{"python3 -B -m unittest discover -s tests", 1, ToolDispositionDomainFailure, ""}, // frozen runner
		{"exec python3 -m unittest discover -s tests 2>&1", 1, ToolDispositionDomainFailure, ""},
		{"python3 -m unittest discover -s tests 2>&1", 128, ToolDispositionSandboxPolicyDenied, ReasonShellProcessCreationDenied},
		{"python3 -m unittest discover -s tests | tail -n 20", 128, ToolDispositionSandboxPolicyDenied, ReasonShellProcessCreationDenied},
		{"cd tests && python3 -m unittest", 128, ToolDispositionSandboxPolicyDenied, ReasonShellProcessCreationDenied},
		{"echo $(pwd)", 128, ToolDispositionSandboxPolicyDenied, ReasonShellProcessCreationDenied},
		{"false || echo C", 0, ToolDispositionOK, ""},
		{"exit 128", 128, ToolDispositionDomainFailure, ""},
		{"true; exit 128", 128, ToolDispositionSandboxPolicyDenied, ReasonShellProcessCreationDenied},
		{"git status", 71, ToolDispositionSandboxPolicyDenied, ReasonXcselectShimUnavailable},
		{"git apply fix.patch", 71, ToolDispositionSandboxPolicyDenied, ReasonXcselectShimUnavailable},
		{"sh -c 'python3 --version | cat'", 128, ToolDispositionSandboxPolicyDenied, ReasonChildProcessProgramDenied},
		{"ls /workspace", 1, ToolDispositionDomainFailure, ""},
		{"python3 tests/test_public.py", 1, ToolDispositionDomainFailure, ""},
	}
	// A real (non-shim) git exiting 128 on "fatal:" is a domain failure.
	const cltGit = "/Library/Developer/CommandLineTools/usr/bin/git"
	if _, err := os.Stat(cltGit); err == nil {
		rows = append(rows, row{cltGit + " rev-parse --verify nosuchref", 128, ToolDispositionDomainFailure, ""})
	}
	for _, c := range rows {
		r := opusFinalBash(t, rt, c.cmd)
		t.Logf("DISPOSITION cmd=%q exit=%s disposition=%s reason=%s blocked=%v", c.cmd, opusFinalExit(r), r.Disposition, r.DispositionReason, r.BlockedBySandbox)
		if r.ExitCode == nil || *r.ExitCode != c.exit || r.Disposition != c.disp || r.DispositionReason != c.reason ||
			r.BlockedBySandbox != (c.disp == ToolDispositionSandboxPolicyDenied) || r.Infrastructure {
			t.Errorf("%q: exit=%s disposition=%s reason=%q blocked=%v, want exit=%d %s %q", c.cmd, opusFinalExit(r), r.Disposition, r.DispositionReason, r.BlockedBySandbox, c.exit, c.disp, c.reason)
		}
		if refused := strings.Contains(r.Output, singleProcessRefusalNotice); refused != (c.disp == ToolDispositionSandboxPolicyDenied) {
			t.Errorf("%q: refusal notice present=%v for disposition %s", c.cmd, refused, c.disp)
		}
	}
}

// The shim set is computed from the frozen sandbox PATH; the pinned
// interpreter (bash tool and verifier) is never classified as a shim.
func TestSingleProcessShimSetFrozenPath(t *testing.T) {
	python, err := stagePythonPath()
	if err != nil {
		t.Fatal(err)
	}
	dirs := sandboxBashPATH(python)
	check := sandboxShimCheck(t.TempDir(), dirs)
	for _, w := range []string{"python3", python, "pip3", "ls", "cat", "bash"} {
		if check(w) {
			t.Errorf("%s classified as an xcode-select shim", w)
		}
	}
	if !check("git") || !check("/usr/bin/git") || !check("make") {
		t.Errorf("/usr/bin developer-tool shims not detected (git=%v make=%v)", check("git"), check("make"))
	}
}

// A refused shape followed by the genuine failure: t* is the turn of the
// genuine failure, with its own diagnostic class (not the refusal's).
func TestSingleProcessDenialThenGenuineFailureForksAtGenuineFailure(t *testing.T) {
	const plain = "python3 -B -m unittest discover -s tests"
	run := func(t *testing.T, turns [][]string) PairedTaskResult {
		res, _, _, _ := runTurnBoundaryTask(t, context.Background(), nil, func(w http.ResponseWriter, prefork bool, n int) {
			if !prefork {
				writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "done"}))
				return
			}
			cmds := turns[min(n, len(turns))-1]
			var calls []any
			for i, c := range cmds {
				calls = append(calls, wireTool(fmt.Sprintf("call_%d_%d", n, i), "bash", map[string]string{"command": c}))
			}
			writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "content": "", "tool_calls": calls}))
		})
		return res
	}
	control := run(t, [][]string{{plain}})
	for _, tc := range []struct {
		name  string
		turns [][]string
		reqs  int
	}{
		{"next_turn", [][]string{{plain + " 2>&1"}, {"git status"}, {plain}}, 3},
		{"same_turn", [][]string{{plain + " | tail -n 30", plain}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := run(t, tc.turns)
			t.Logf("TSTAR variant=%s forkStatus=%s reason=%s prefork=%d class=%q control_class=%q", tc.name, res.ForkStatus, res.ForkTriggerReason, res.PreforkRequests, res.ObservedDiagnosticClass, control.ObservedDiagnosticClass)
			if res.ForkStatus != "forked_eligible" || res.PreforkRequests != tc.reqs ||
				res.ObservedDiagnosticClass == "" || res.ObservedDiagnosticClass == "domain_failure" ||
				res.ObservedDiagnosticClass != control.ObservedDiagnosticClass {
				t.Fatalf("t* not at the genuine failure: %+v", res)
			}
		})
	}
}

// One rule for the prefork stream and all three arms: same disposition,
// reason, status and model-visible text for the same command.
func TestSingleProcessRuleArmSymmetric(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	type outcome struct {
		disp   ToolDisposition
		reason ToolDispositionReason
		exit   string
		out    string
	}
	var first []outcome
	for i, arm := range []string{"prefork", ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
		ws := filepath.Join(root, fmt.Sprintf("slot_%d", i), "workspace")
		home := filepath.Join(root, fmt.Sprintf("slot_%d", i), "home")
		if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], ws); err != nil {
			t.Fatal(err)
		}
		rt := NewIsolatedToolRuntime(arm, ws, home, specs[0].ForbiddenPaths, map[string]string{"TZ": "UTC"}, nil)
		var got []outcome
		for _, cmd := range []string{"python3 -B -m unittest discover -s tests 2>&1", "git diff", "python3 -B -m unittest discover -s tests"} {
			r := opusFinalBash(t, rt, cmd)
			got = append(got, outcome{r.Disposition, r.DispositionReason, opusFinalExit(r), r.Output})
		}
		if first == nil {
			first = got
			continue
		}
		for j := range got {
			if got[j] != first[j] {
				t.Errorf("arm %s differs from prefork on call %d: %+v vs %+v", arm, j, got[j], first[j])
			}
		}
	}
	if first[0].disp != ToolDispositionSandboxPolicyDenied || first[1].reason != ReasonXcselectShimUnavailable || first[2].disp != ToolDispositionDomainFailure {
		t.Fatalf("unexpected rule outcome: %+v", first)
	}
}
