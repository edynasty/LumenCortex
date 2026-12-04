package main

// OPUS-FINAL-BUDGET-01 / BUDGET-03 at the runner level: a halted experiment
// cannot be restarted under the same RunID (default or new run dir), and the
// runner exits non-zero instead of starting a drill.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

func runnerCorpusRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1-corpus"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "MANIFEST.sha256")); err != nil {
		t.Fatalf("stage1-corpus not found: %v", err)
	}
	return root
}

func readRunnerLedger(t *testing.T, path string) exp002r.ProxyState {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s exp002r.ProxyState
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// haltedRunnerExperiment creates a persistent experiment through the runner's
// own open path and durably stops it, as an Owner stop or a halt would.
func haltedRunnerExperiment(t *testing.T, corpus string) (stateRoot, runID, ledgerPath string) {
	t.Helper()
	stateRoot, runID = t.TempDir(), "exp002r-runner-halt"
	mock, err := exp002r.NewMockProvider(corpus)
	if err != nil {
		t.Fatal(err)
	}
	p, scope, err := openMockE2EProxy(mock, mockE2ELedger{StateRoot: stateRoot, RunID: runID, Experiment: "create"}, t.TempDir())
	if err != nil || scope != ledgerScopePersistent {
		t.Fatalf("create: scope=%q err=%v", scope, err)
	}
	if err := p.Stop("OWNER_STOP_RUNNER_TEST"); err != nil {
		t.Fatal(err)
	}
	return stateRoot, runID, filepath.Join(stateRoot, "runs", runID, "proxy_state.json")
}

func TestRunnerBudget_HaltedExperimentRestartRefusedBeforeDial(t *testing.T) {
	corpus := runnerCorpusRoot(t)
	stateRoot, runID, ledgerPath := haltedRunnerExperiment(t, corpus)
	before := readRunnerLedger(t, ledgerPath)
	newRunDir := filepath.Join(t.TempDir(), "fresh-run-dir")
	for _, tc := range []struct {
		name string
		l    mockE2ELedger
		want error
	}{
		{"resume", mockE2ELedger{StateRoot: stateRoot, RunID: runID, Experiment: "resume"}, exp002r.ErrExperimentHalted},
		{"resume_new_run_dir", mockE2ELedger{StateRoot: stateRoot, RunID: runID, Experiment: "resume", RunDir: newRunDir}, exp002r.ErrBudgetStateUncertain},
		{"create_same_run_id", mockE2ELedger{StateRoot: stateRoot, RunID: runID, Experiment: "create"}, exp002r.ErrExperimentExists},
		{"create_same_run_id_new_run_dir", mockE2ELedger{StateRoot: stateRoot, RunID: runID, Experiment: "create", RunDir: newRunDir}, exp002r.ErrExperimentExists},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, raw, err := runMockE2EDrill(corpus, "2026-12-03T00:00:00Z", 20261203, tc.l)
			if !errors.Is(err, tc.want) || raw != nil || report.TotalTasksAttempted != 0 {
				t.Fatalf("restart not refused: err=%v want %v rawLen=%d", err, tc.want, len(raw))
			}
			after := readRunnerLedger(t, ledgerPath)
			if after.StateChecksumSHA256 != before.StateChecksumSHA256 || after.TotalForwarded != 0 || after.NextSeq != 0 || !after.Halted {
				t.Fatalf("refused restart changed or used the ledger: fwd=%d seq=%d halted=%v", after.TotalForwarded, after.NextSeq, after.Halted)
			}
			if _, err := os.Stat(filepath.Join(newRunDir, "proxy_state.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a fresh ledger was minted in the new run dir: %v", err)
			}
		})
	}
}

func TestRunnerBudget_LedgerFlagsRequireExplicitIntent(t *testing.T) {
	abs := t.TempDir()
	for _, l := range []mockE2ELedger{
		{RunID: "r1"},
		{Experiment: "create"},
		{RunDir: abs},
		{StateRoot: "relative/root", RunID: "r1", Experiment: "create"},
		{StateRoot: filepath.Join(abs, "missing"), RunID: "r1", Experiment: "create"},
		{StateRoot: abs, Experiment: "create"},
		{StateRoot: abs, RunID: "../escape", Experiment: "create"},
		{StateRoot: abs, RunID: "r1"},
		{StateRoot: abs, RunID: "r1", Experiment: "auto"},
		{StateRoot: abs, RunID: "r1", Experiment: "resume", RunDir: "relative"},
	} {
		if err := l.validate(); err == nil {
			t.Errorf("accepted ambiguous ledger intent %+v", l)
		}
	}
}

// The runner binary itself exits non-zero when the experiment is halted.
func TestRunnerBudget_HaltedExperimentExitsNonZero(t *testing.T) {
	if args := os.Getenv("EXP002R_RUNNER_MAIN_ARGS"); args != "" {
		os.Args = append([]string{"exp002r-runner"}, strings.Split(args, "\x1f")...)
		main()
		return
	}
	corpus := runnerCorpusRoot(t)
	stateRoot, runID, _ := haltedRunnerExperiment(t, corpus)
	out := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunnerBudget_HaltedExperimentExitsNonZero$")
	cmd.Env = append(os.Environ(), "EXP002R_RUNNER_MAIN_ARGS="+strings.Join([]string{
		"-mode=mock-e2e", "-corpus=" + corpus, "-state-root=" + stateRoot, "-run-id=" + runID, "-experiment=resume", "-out=" + out,
	}, "\x1f"))
	combined, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() == 0 || !strings.Contains(string(combined), exp002r.ErrExperimentHalted.Error()) {
		t.Fatalf("halted experiment did not exit non-zero: err=%v output=%s", err, combined)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a report was written for a refused drill: %v", err)
	}
}
