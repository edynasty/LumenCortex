package backend

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// openChecksWorkspace configures the global check "status" (passes only when ok.txt exists) and opens
// workspace; reply answers each provider request (nil: every request is answered "done").
func openChecksWorkspace(t *testing.T, workspace string, reply http.HandlerFunc) *Runtime {
	t.Helper()
	if reply == nil {
		reply = func(w http.ResponseWriter, _ *http.Request) { replyText(w, "done") }
	}
	server := httptest.NewServer(reply)
	t.Cleanup(server.Close)
	writeFile(t, useConfigDir(t), fmt.Sprintf(`{
  "model": "test/a",
  "checks": {"status": {"kind": "test", "command": "echo checking status; test -f ok.txt"}},
  "providers": {"test": {"settings": {"baseURL": %q}, "models": {"a": {"modelID": "upstream-a", "limit": {"context": 65536, "output": 8192}}}}}
}`, server.URL+"/v1"))
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
		t.Fatal(err)
	}
	// ADR-0017: a check definition the host has not approved decides nothing, so a test that exercises
	// a configured check approves the current set first, exactly as the user does.
	approveChecks(t, r)
	return r
}

// approveChecks approves the workspace's current check set at the digest the daemon reports for it.
func approveChecks(t *testing.T, r *Runtime) {
	t.Helper()
	ctx := context.Background()
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	state, err := h.client.CheckApproval(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Approved {
		return
	}
	expectedState := ""
	if state.Previous != nil {
		expectedState = state.Previous.State
	}
	if _, err := h.client.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{
		Scope:         h.client.Workspace(),
		SetDigest:     state.SetDigest,
		ExpectedEpoch: state.ApprovalRevision,
		ExpectedState: expectedState,
		DecisionRef:   "test-approve-checks",
	}); err != nil {
		t.Fatal(err)
	}
}

func statusCheck(t *testing.T, r *Runtime, sessionID string) CheckInfo {
	t.Helper()
	info, err := r.SessionChecks(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Checks) != 1 || info.Checks[0].Spec.ID != "status" {
		t.Fatalf("checks=%+v", info.Checks)
	}
	return info.Checks[0]
}

// M4.2 acceptance (design §8.2): "accept" records a human:<id> result for the current fingerprint. The
// completion gate then takes it without running the check, and it stops counting once the workspace
// changes.
func TestAcceptRecordsAHumanResultAtTheCurrentFingerprint(t *testing.T) {
	workspace := setupGitWorkspace(t)
	r := openChecksWorkspace(t, workspace, nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "accept the status check")
	if err != nil {
		t.Fatal(err)
	}
	shown := statusCheck(t, r, session.ID)
	if shown.Satisfied || shown.Deciding != nil || shown.Acceptance == nil || !strings.HasPrefix(shown.Acceptance.Fingerprint, "sha256:") || len(shown.Acceptance.Fingerprint) != 71 {
		t.Fatalf("before accepting: %+v", shown)
	}
	target := CheckAcceptanceTarget{SpecDigest: shown.Acceptance.SpecDigest, ApprovalEpoch: shown.Acceptance.ApprovalEpoch, Fingerprint: shown.Acceptance.Fingerprint, DecisionRef: "displayed-check-1"}
	spy := recordCheckAcceptance(t, r)
	accepted, err := r.AcceptCheck(ctx, session.ID, shown.Spec.ID, target)
	if err != nil {
		t.Fatal(err)
	}
	want := hostapi.AcceptCheckResultRequest{Scope: r.host.client.Session(session.ID), CheckID: shown.Spec.ID,
		ExpectedSpecDigest: shown.Acceptance.SpecDigest, ExpectedApprovalEpoch: shown.Acceptance.ApprovalEpoch,
		ExpectedFingerprint: shown.Acceptance.Fingerprint, DecisionRef: "displayed-check-1"}
	if len(spy.accepted) != 1 || spy.accepted[0] != want {
		t.Fatalf("acceptResult sent %+v, expected the rendered target %+v", spy.accepted, want)
	}
	if accepted.Provenance != "human:"+hostPrincipal || accepted.Status != "passed" || accepted.Check != shown.Spec.ID ||
		accepted.SpecDigest != target.SpecDigest || accepted.ApprovalEpoch != target.ApprovalEpoch || accepted.Fingerprint != target.Fingerprint {
		t.Fatalf("acceptance=%+v", accepted)
	}
	c := statusCheck(t, r, session.ID)
	if !c.Satisfied || c.Deciding == nil || c.Deciding.Seq != accepted.Seq || c.Deciding.Fingerprint != accepted.Fingerprint {
		t.Fatalf("the acceptance is not the current fingerprint's deciding result: %+v", c)
	}

	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	results, err := r.CheckResults(ctx, session.ID, -1, 0)
	if err != nil || len(results) != 1 {
		t.Fatalf("the gate ran the accepted check: results=%+v err=%v", results, err)
	}
	ts, err := r.TaskState(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ts.State.Resolution.State != "done" || ts.State.Resolution.By != "evidence" {
		t.Fatalf("resolution=%+v", ts.State.Resolution)
	}

	if err := os.WriteFile(filepath.Join(workspace, "README.md"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := statusCheck(t, r, session.ID); c.Satisfied || c.Newest == nil || c.Newest.Seq != accepted.Seq {
		t.Fatalf("the acceptance outlived a workspace change: %+v", c)
	}
	if _, err := r.AcceptCheck(ctx, session.ID, shown.Spec.ID, target); hostCode(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("Host must refuse the stale rendered fingerprint: %v", err)
	}
	if len(spy.accepted) != 2 || spy.accepted[1] != want {
		t.Fatalf("stale click must not refresh or substitute its expectations: %+v", spy.accepted)
	}
	if results, err := r.CheckResults(ctx, session.ID, -1, 0); err != nil || len(results) != 1 || results[0].Seq != accepted.Seq {
		t.Fatalf("stale acceptance wrote a result: %+v, %v", results, err)
	}
}

// A failing required check leaves results and artifacts the UI pages through and reads as text. Each of
// the two conversation turns edits the workspace, so its end decides the check (ADR-0006 D3, Core
// internal/agent/loop.go: a conversation turn decides the required checks only when the run mutated the
// workspace — a turn whose write changes nothing runs none). The content therefore differs per turn:
// writing identical bytes is not an edit, and Core's write_file reports MutatesWorkspace=false for it.
func TestCheckResultsPageAndArtifactsReadAsText(t *testing.T) {
	workspace := setupGitWorkspace(t)
	var requests atomic.Int32
	r := openChecksWorkspace(t, workspace, func(w http.ResponseWriter, _ *http.Request) {
		if n := requests.Add(1); n%2 == 1 {
			replyToolCall(w, fmt.Sprintf("w-%d", n), "write_file", fmt.Sprintf(`{"path":"README.md","content":"edited by the run %d\n"}`, n))
			return
		}
		replyText(w, "done")
	})
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "fail the status check")
	if err != nil {
		t.Fatal(err)
	}
	cfg := AgentConfig{Policy: "workspace", MaxSteps: 3}
	if _, err := r.StartAgent(ctx, session.ID, cfg); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	waitUntil(t, "the first run to release its lease", func() bool {
		r.mu.RLock()
		h := r.host
		r.mu.RUnlock()
		if h == nil {
			return false
		}
		v, err := h.client.GetExecution(ctx, session.ID)
		return err == nil && !v.ActiveHere
	})
	if _, err := r.ContinueAgent(ctx, session.ID, "again", cfg); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	all, err := r.CheckResults(ctx, session.ID, -1, 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("results=%+v err=%v (each editing turn decides the check once)", all, err)
	}
	first, err := r.CheckResults(ctx, session.ID, -1, 1)
	if err != nil || len(first) != 1 || first[0].Seq != all[0].Seq {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	second, err := r.CheckResults(ctx, session.ID, first[0].Seq, 1)
	if err != nil || len(second) != 1 || second[0].Seq != all[1].Seq {
		t.Fatalf("second page=%+v err=%v", second, err)
	}

	failed := all[0]
	if failed.Status != "failed" || failed.Provenance != "runtime" || len(failed.Artifacts) != 2 {
		t.Fatalf("result=%+v", failed)
	}
	texts := map[string]string{}
	for _, hash := range failed.Artifacts {
		a, err := r.CheckArtifact(ctx, session.ID, hash)
		if err != nil {
			t.Fatal(err)
		}
		if a.Hash != hash || a.Size == 0 {
			t.Fatalf("artifact=%+v", a)
		}
		texts[a.Kind] = a.Text
	}
	if !strings.Contains(texts["log"], "checking status") || !strings.Contains(texts["diff"], "edited by the run") {
		t.Fatalf("artifact texts=%q", texts)
	}
	if _, err := r.CheckArtifact(ctx, session.ID, "sha256:"+strings.Repeat("0", 64)); !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("missing artifact: %v", err)
	}
}

// Outside git there is no fingerprint to accept, even with a well-formed expectation from the UI.
func TestAcceptOutsideGitIsRefused(t *testing.T) {
	r := openChecksWorkspace(t, t.TempDir(), nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "no git")
	if err != nil {
		t.Fatal(err)
	}
	shown := statusCheck(t, r, session.ID)
	if shown.Acceptance != nil || shown.Refused != "no_fingerprint" {
		t.Fatalf("outside Git check view: %+v", shown)
	}
	target := CheckAcceptanceTarget{SpecDigest: shown.SpecDigest}
	if _, err := r.AcceptCheck(ctx, session.ID, shown.Spec.ID, target); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("empty expected fingerprint: %v", err)
	}
	target.Fingerprint = "sha256:" + strings.Repeat("0", 64)
	if _, err := r.AcceptCheck(ctx, session.ID, shown.Spec.ID, target); hostCode(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("accept outside git: %v", err)
	}
	if _, err := r.AcceptCheck(ctx, session.ID, "nope", target); hostCode(err) != hostapi.CodeNotFound {
		t.Fatalf("accept of an unknown check: %v", err)
	}
	if results, _ := r.CheckResults(ctx, session.ID, -1, 0); len(results) != 0 {
		t.Fatalf("a refused acceptance wrote %+v", results)
	}
}
