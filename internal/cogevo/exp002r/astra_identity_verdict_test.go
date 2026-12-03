package exp002r

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAstraSnapshotBindsReturnedFileText(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(root)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "ws")
	if _, err := MaterializeTaskWorkspace(root, specs[0], dir); err != nil {
		t.Fatal(err)
	}
	capture := func(text string) ForkSnapshot {
		ms := []ObservableMessage{{Seq: 1, Role: "system", Content: "stage"}, {Seq: 2, Role: "user", Content: "read the report"}, {Seq: 3, Role: "assistant", ToolCalls: []ToolCall{{ID: "call", Name: "read_file", Args: json.RawMessage(`{"path":"report.txt"}`)}}}, {Seq: 4, Role: "tool", ToolName: "read_file", ToolCallID: "call", Content: text}}
		s, e := CaptureForkSnapshot("S1-01", dir, filepath.Join(t.TempDir(), "git"), ms, TaskRuntimeState{}, ToolConfig{EnabledTools: StandardToolNames()}, ModelConfig{Model: FixedModelID}, "stage", nil, BranchBudgetAllocation{}, nil, 1, PermuteArms(1, "S1-01"), "trigger", nil)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	a, b := capture("historical report: Ran 2 tests in 0.100s"), capture("historical report: Ran 2 tests in 0.800s")
	if a.PreForkFullSnapshotHash == b.PreForkFullSnapshotHash || a.CanonicalLogicalSnapshotHash == b.CanonicalLogicalSnapshotHash || a.PreForkWorkspaceHash != b.PreForkWorkspaceHash {
		t.Fatal("distinct public file contents must have different raw and logical identities in the same workspace")
	}
}

func TestAstraVerifierRequiresCompletedVerdict(t *testing.T) {
	for _, v := range []struct{ name, src, want string }{
		{"crash", "raise RuntimeError('audit fixture')", "verifier_crash"},
		{"signal", "import os,signal\nos.kill(os.getpid(), signal.SIGTERM)", "verifier_signal_termination"},
		{"zero_without_verdict", "pass", "unknown_outcome"},
		{"wrong_task", "print('VERIFIER_PASS:OTHER')", "unknown_outcome"},
		{"pass", "print('VERIFIER_PASS:AUDIT')", "verifier_passed"},
		{"declared_failure", "assert False, 'fixture mismatch'", "verifier_failed"},
		{"ordinary_exit_one", "raise SystemExit(1)", "unknown_outcome"},
		{"repeat_verdict", "print('VERIFIER_PASS:AUDIT')\nprint('VERIFIER_PASS:AUDIT')", "unknown_outcome"},
		{"system_error", "raise OSError('fixture I/O failure')", "verifier_crash"},
		{"verdict_then_crash", "print('VERIFIER_PASS:AUDIT')\nraise RuntimeError('fixture')", "verifier_crash"},
	} {
		t.Run(v.name, func(t *testing.T) {
			base := t.TempDir()
			ws := t.TempDir()
			if err := os.WriteFile(filepath.Join(base, "verify.py"), []byte(v.src+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			got := RunExternalVerifierDetailed(context.Background(), base, Stage1TaskSpec{TaskID: "AUDIT", VerifierRelPath: "verify.py"}, ws, 3*time.Second)
			if string(got.Outcome) != v.want || got.Passed != (v.want == "verifier_passed") {
				t.Fatalf("outcome=%s passed=%v want %s", got.Outcome, got.Passed, v.want)
			}
			if (got.Err == nil) != (v.want == "verifier_failed" || v.want == "verifier_passed") {
				t.Fatalf("wrong infra/valid-verdict distinction: %v", got.Err)
			}
		})
	}
}

func TestAstraInterpreterFingerprintAndITT(t *testing.T) {
	e, err := frozenStageEnvironment()
	if err != nil || len(e.Fingerprint) != 64 || e.PythonVersion != "3.11.9" {
		t.Fatalf("frozen environment: %+v %v", e, err)
	}
	if _, err := checkStagePython("/opt/homebrew/bin/python3", stagePythonLibrary); err == nil {
		t.Fatal("unfrozen interpreter accepted")
	}
	for _, c := range []OutcomeCategory{OutcomeVerifierCrash, OutcomeVerifierSignalTermination, OutcomeVerifierTimeout, OutcomeSandboxProfileFailure, OutcomeInfrastructureFailure, OutcomeUnknown, OutcomeExperimentInterrupted, OutcomeProviderFailure} {
		if disposition, infra := ittDisposition(c); disposition != "infra_incomplete" || !infra {
			t.Fatalf("%s counted as model error", c)
		}
	}
	for _, c := range []OutcomeCategory{OutcomeVerifierPassed, OutcomeVerifierFailed, OutcomeAgentArmTimeout} {
		if _, infra := ittDisposition(c); infra {
			t.Fatalf("%s silently dropped from ITT", c)
		}
	}
}
