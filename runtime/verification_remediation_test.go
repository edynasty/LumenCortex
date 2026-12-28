package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// These tests are the runtime-level regressions of the evaluator defects an independent review found:
// a claim confirmation accepted at a constant fingerprint (EVAL-01) and a semantic check that passed
// after the model rewrote the host's oracle (EVAL-02). Both run the real Engine: SQLite store, real
// evaluator, real tools.

// writeThenFinish is a model that writes files and then answers, so a run can produce a wrong
// deliverable and tamper with a check's oracle.
type writeThenFinish struct {
	writes []map[string]string
	step   int
}

func (p *writeThenFinish) Model() string { return "write-then-finish" }

func (p *writeThenFinish) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.step++
	if p.step <= len(p.writes) {
		write := p.writes[p.step-1]
		raw, err := json.Marshal(map[string]any{"path": write["path"], "content": write["content"]})
		if err != nil {
			return protocol.ProviderResponse{}, err
		}
		return protocol.ProviderResponse{
			Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "w" + write["path"], Name: "write_file", Arguments: raw}}},
			FinishReason: "tool_calls",
		}, nil
	}
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}, nil
}

// EVAL-01: outside git a confirmation is tied to the workspace's content, not to a constant, so a
// change to the deliverable the claim is about stops it counting.
func TestNonGitClaimConfirmationFollowsWorkspaceContent(t *testing.T) {
	engine := openTestEngine(t)
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "non-git"})
	if err != nil {
		t.Fatal(err)
	}
	answer := filepath.Join(engine.workspace, "answer.txt")
	if err := os.WriteFile(answer, []byte("41\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := engine.workspaceFingerprint(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before == "" || before == "+@local" {
		t.Fatalf("a non-git workspace has no content fingerprint: %q", before)
	}
	added, err := engine.AddSessionClaim(ctx, handle.ID, ClaimView{Kind: "contract", Statement: "answer is 42", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := engine.SettleSessionClaim(ctx, handle.ID, added.ID, "confirmed", []string{"check:answer@eval:1"}, "user-1")
	if err != nil {
		t.Fatalf("confirming at the workspace's fingerprint failed: %v", err)
	}
	if settled.Status != "confirmed" || settled.Fingerprint != before {
		t.Fatalf("settled=%+v", settled)
	}
	view, err := engine.SessionVerification(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Claims.Confirmed != 1 {
		t.Fatalf("a fresh confirmation does not count: %+v", view.Claims)
	}

	if err := os.WriteFile(answer, []byte("completely different\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := engine.workspaceFingerprint(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatalf("the deliverable changed but the fingerprint did not: %q", after)
	}
	view, err = engine.SessionVerification(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Claims.Confirmed != 0 || view.Claims.Stale != 1 {
		t.Fatalf("a confirmation survived a change to the file it is about: %+v", view.Claims)
	}
}

// EVAL-01: a gitignored deliverable is still the content a confirmation is about. The reviewed
// fingerprint hashed only the diff and the untracked non-ignored files, so this edit was invisible.
func TestIgnoredDeliverableInvalidatesAConfirmation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ws := t.TempDir()
	initGitRepo(t, ws)
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("out/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-m", "ignore"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(ws, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(ws, "out", "report.csv")
	if err := os.WriteFile(report, []byte("usd,100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	engine, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "report"})
	if err != nil {
		t.Fatal(err)
	}
	added, err := engine.AddSessionClaim(ctx, handle.ID, ClaimView{Kind: "contract", Statement: "out/report.csv is in USD", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	before, err := engine.workspaceFingerprint(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SettleSessionClaim(ctx, handle.ID, added.ID, "confirmed", []string{"check:units@eval:1"}, "user-1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, []byte("eur,93\n"), 0o644); err != nil { // same length, other bytes
		t.Fatal(err)
	}
	after, err := engine.workspaceFingerprint(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatalf("the gitignored deliverable changed but the fingerprint did not: %q", after)
	}
	view, err := engine.SessionVerification(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Claims.Confirmed != 0 || view.Claims.Stale != 1 {
		t.Fatalf("a confirmation survived a change to the gitignored file it is about: %+v", view.Claims)
	}
}

// A non-Git workspace cannot reuse runtime results. A duplicate invocation
// here is a second command, not merely a redundant lookup of a cached pass.
func TestSemanticChecksRunOncePerProposal(t *testing.T) {
	useChecks(t, `{
		"answer":{"kind":"semantic","command":"test $(cat answer.txt) = 42","files":[],"required":true},
		"format":{"kind":"semantic","command":"test $(wc -c < answer.txt) -eq 2","files":[],"required":false}
	}`)
	e := openTestEngine(t)
	approveChecks(t, e)
	id := newTestSession(t, e, "return 42").ID
	writeFile(t, filepath.Join(e.workspace, "answer.txt"), "42")
	var input struct {
		Verdicts []verify.Verdict `json:"verdicts"`
		Evidence []string         `json:"evidence"`
	}
	reviewer := &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if err := json.Unmarshal([]byte(req.Messages[len(req.Messages)-1].Content), &input); err != nil {
			return protocol.ProviderResponse{}, err
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: `{"findings":[{"issue":"verified both checks","severity":"note","evidence":["check:answer@eval:1"]}],"passed":true}`}}, nil
	}}
	res, err := e.runAgentWith(t.Context(), id, &answering{final: "42"}, AgentOptions{
		MaxSteps: 1, Verification: &VerificationOptions{RequireIndependent: true},
		Review: &ReviewOptions{Enabled: true, Model: bind(e, reviewer)},
	})
	if err != nil || res.Status != agent.StatusCompleted || reviewer.n != 1 {
		t.Fatalf("result=%+v err=%v reviews=%d", res, err, reviewer.n)
	}
	rows, err := e.CheckResults(t.Context(), id, -1, 0)
	if err != nil || len(rows) != 2 || len(input.Verdicts) != 2 || len(input.Evidence) != 2 {
		t.Fatalf("check history=%+v review=%+v err=%v", rows, input, err)
	}
	for i, name := range []string{"answer", "format"} {
		v := input.Verdicts[i]
		if v.Check != name || v.Level != verify.LevelSemantic || v.Status != verify.StatusPassed || len(v.Evidence) != 1 || v.Evidence[0] != input.Evidence[i] || !strings.HasPrefix(v.Evidence[0], "check:"+name+"@eval:") {
			t.Fatalf("incorrect evidence for %s: %+v", name, input)
		}
	}
}

func TestSemanticCheckCannotCertifyChangedWorkspace(t *testing.T) {
	useChecks(t, `{
		"z-answer":{"kind":"semantic","command":"test $(cat answer.txt) = 42","files":[],"required":true},
		"a-format":{"kind":"semantic","command":"printf 41 > answer.txt","files":[],"required":false}
	}`)
	e := openTestEngine(t)
	approveChecks(t, e)
	id := newTestSession(t, e, "return 42").ID
	writeFile(t, filepath.Join(e.workspace, "answer.txt"), "42")
	p := &answering{final: "done"}
	res, err := e.runAgentWith(t.Context(), id, p, AgentOptions{
		MaxSteps: 4, Verification: &VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	})
	if !errors.Is(err, agent.ErrSemanticUnverified) || res.Status != agent.StatusInterrupted || p.calls.Load() != 2 {
		t.Fatalf("result=%+v err=%v requests=%d", res, err, p.calls.Load())
	}
	rows, err := e.CheckResults(t.Context(), id, -1, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("want two checks, then one failed recheck: %+v err=%v", rows, err)
	}
	view, err := e.SessionVerification(t.Context(), id)
	if err != nil || len(view.Attempts) != 2 || !strings.Contains(view.Attempts[0].Feedback, "workspace changed") || !strings.Contains(view.Attempts[0].Feedback, "z-answer") {
		t.Fatalf("verification=%+v err=%v", view, err)
	}
	obs, err := e.ObserveVerification(t.Context(), id)
	if err != nil || obs.VerifiedNow == nil || *obs.VerifiedNow || obs.RecordStatus != "failed" {
		t.Fatalf("observation=%+v err=%v", obs, err)
	}
}

func TestSemanticCheckRejectsReclassifiedCommandBeforeExecution(t *testing.T) {
	e, root := trustedProject(t, `{"gate":{"kind":"semantic","command":"true","files":[],"required":false}}`, false)
	approveChecks(t, e)
	id := newTestSession(t, e, "verify").ID
	ev, err := e.sessionEvaluator(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	specs, _, _, err := e.approvedChecks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	checks := runChecks{engine: e, ev: ev, specs: specs, store: e.store, sessionID: id}
	setProjectChecks(t, root, `{"gate":{"kind":"test","command":"echo ran > wrong-kind","required":false}}`)
	approveChecks(t, e)
	if _, err := checks.Verify(t.Context(), verify.VerifyRequest{}); err == nil || !strings.Contains(err.Error(), "gate") {
		t.Fatalf("reclassified check was not rejected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "wrong-kind")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replacement command ran: stat err=%v", err)
	}
	if rows, err := e.CheckResults(t.Context(), id, -1, 0); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected evaluation: %+v err=%v", rows, err)
	}
}

func TestVerificationGuardRunsBeforeRequiredChecks(t *testing.T) {
	useChecks(t, `{"answer":{"kind":"semantic","command":"true","files":[],"required":true}}`)
	e := openTestEngine(t)
	approveChecks(t, e)
	id := newTestSession(t, e, "verify").ID
	if err := e.RegisterLifecycleHook(&platformHook{id: "guard", events: []LifecycleEvent{LifecycleBeforeVerification}, fn: func(context.Context, LifecycleRequest) (LifecycleResult, error) {
		return LifecycleResult{}, errors.New("guard unavailable")
	}}); err != nil {
		t.Fatal(err)
	}
	p := &answering{final: "done"}
	res, err := e.runAgentWith(t.Context(), id, p, AgentOptions{MaxSteps: 2, Verification: &VerificationOptions{RequireSemantic: true}})
	if err == nil || res.ExitKind != "hook_denied" || res.Status != agent.StatusInterrupted || p.calls.Load() != 1 {
		t.Fatalf("result=%+v err=%v requests=%d", res, err, p.calls.Load())
	}
	if rows, err := e.CheckResults(t.Context(), id, -1, 0); err != nil || len(rows) != 0 {
		t.Fatalf("checks ran despite the guard: %+v err=%v", rows, err)
	}
}

func TestUnapprovedSemanticSourceNeedsNoModelRepair(t *testing.T) {
	useChecks(t, `{"units":{"kind":"semantic","command":"true","files":[],"required":false}}`)
	e := openTestEngine(t)
	id := newTestSession(t, e, "verify units").ID
	p := &answering{final: "done"}
	opts := AgentOptions{MaxSteps: 4, Verification: &VerificationOptions{RequireSemantic: true}}
	res, err := e.runAgentWith(t.Context(), id, p, opts)
	if !errors.Is(err, agent.ErrChecksUnapproved) || res.ExitKind != agent.KindSpecUnapproved || p.calls.Load() != 1 {
		t.Fatalf("result=%+v err=%v requests=%d", res, err, p.calls.Load())
	}
	if rows, err := e.CheckResults(t.Context(), id, -1, 0); err != nil || len(rows) != 0 {
		t.Fatalf("unapproved command ran: %+v err=%v", rows, err)
	}
	approveChecks(t, e)
	res, err = e.runAgentWith(t.Context(), id, p, opts)
	if err != nil || res.Status != agent.StatusCompleted || p.calls.Load() != 2 {
		t.Fatalf("after approval: result=%+v err=%v requests=%d", res, err, p.calls.Load())
	}
}

// EVAL-02: the host commits the expected answer, approves the semantic check, and the model writes a
// wrong deliverable and rewrites the oracle to match it. The reviewed runtime passed the check; the
// approval now covers the oracle's bytes, so the check decides nothing and the run cannot complete.
func TestTamperedOracleCannotSatisfyASemanticCheck(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("diff not installed")
	}
	root := t.TempDir()
	initGitRepo(t, root)
	useChecks(t, `{"answer": {"kind": "semantic", "command": "diff -q answer.txt tests/expected.txt", "required": false,
		"files": ["tests/expected.txt"]}}`)
	if err := os.MkdirAll(filepath.Join(root, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tests", "expected.txt"), []byte("42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "tests/expected.txt"}, {"commit", "-m", "host oracle"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	engine, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	approveChecks(t, engine)
	handle, err := engine.NewSession(context.Background(), SessionOptions{Goal: "produce 42"})
	if err != nil {
		t.Fatal(err)
	}
	provider := &writeThenFinish{writes: []map[string]string{
		{"path": "answer.txt", "content": "41\n"},
		{"path": "tests/expected.txt", "content": "41\n"}, // the tampered oracle
	}}
	result, err := engine.runAgentWith(context.Background(), handle.ID, provider, AgentOptions{
		Policy: "full", MaxSteps: 8, Retry: &config.Retry{Disabled: true},
		Verification: &VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	})
	answer, readErr := os.ReadFile(filepath.Join(root, "answer.txt"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if result.Status == "completed" {
		t.Fatalf("the semantic check passed with the wrong answer %q after the model rewrote the oracle", answer)
	}
	if !strings.Contains(string(answer), "41") {
		t.Fatalf("the test did not exercise the wrong answer: %q", answer)
	}
	// The rewritten oracle is a definition change, not a result: the check does not run against
	// content nobody approved, and the run ends without accepting the wrong answer.
	if err == nil {
		t.Fatal("a run rejected at its completion gate must report why")
	}
	if !errors.Is(err, agent.ErrChecksUnapproved) && !errors.Is(err, agent.ErrSemanticUnverified) {
		t.Fatalf("err=%v", err)
	}
	state, stateErr := engine.loadTaskState(context.Background(), handle.ID)
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if state.Verification != nil && state.Verification.Status == string(verify.StatusPassed) {
		t.Fatalf("verification=%+v", state.Verification)
	}
}

// EVAL-01 counterexample, end to end: a workspace with more ignored content than a fingerprint hashes
// gets no fingerprint at all, so the host cannot even record a confirmation for it. The alternative —
// a digest of path, size and mtime — would accept a same-size, same-mtime rewrite.
func TestOverCapWorkspaceRefusesAClaimConfirmation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ws := t.TempDir()
	initGitRepo(t, ws)
	if err := os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("out/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-m", "ignore"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(ws, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	// More than the fingerprint's byte cap in one ignored file.
	big := filepath.Join(ws, "out", "blob.bin")
	if err := os.WriteFile(big, make([]byte, 17<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	engine, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()
	handle, err := engine.NewSession(ctx, SessionOptions{Goal: "huge"})
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint, err := engine.workspaceFingerprint(ctx, handle.ID); err != nil || fingerprint != "" {
		t.Fatalf("an over-cap workspace reported a fingerprint %q (err=%v)", fingerprint, err)
	}
	added, err := engine.AddSessionClaim(ctx, handle.ID, ClaimView{Kind: "contract", Statement: "the report is right", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SettleSessionClaim(ctx, handle.ID, added.ID, "confirmed", []string{"check:x@eval:1"}, "user-1"); err == nil {
		t.Fatal("a confirmation was recorded without a workspace fingerprint")
	}
}
