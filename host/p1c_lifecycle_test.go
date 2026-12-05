package host_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestReviewCancelBeforeCommitLeavesNoRun(t *testing.T) {
	testStartRefusedBeforeCommit(t, false)
}

func TestReviewRevokeBeforeCommitLeavesNoRun(t *testing.T) {
	testStartRefusedBeforeCommit(t, true)
}

func testStartRefusedBeforeCommit(t *testing.T, revoke bool) {
	t.Helper()
	h := newHarness(t, answer("fixture"), harnessOptions{})
	s := h.session("pre-commit fixture")
	entered, release := make(chan struct{}), make(chan struct{})
	p := answer("fixture")
	var enter, unlock sync.Once
	free := func() { unlock.Do(func() { close(release) }) }
	e, err := runtime.Open(runtime.Options{Workspace: h.workspace, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
		enter.Do(func() { close(entered) })
		<-release
		return p, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sup, err := runtime.NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	emb, err := host.NewEmbedded(host.Config{Engine: e, Supervisor: sup, Principal: host.Principal{Name: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	defer emb.Close()
	defer free()
	c, err := hostclient.Dial(context.Background(), emb, "fixture", "0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	terminal := make(chan error, 1)
	go func() {
		_, err := c.StartExecution(ctx, hostapi.StartExecutionRequest{Scope: c.Session(s.SessionID), CommandID: "cancel-before-commit", Policy: hostapi.PolicyReadOnly, Effort: "none"})
		terminal <- err
	}()
	select {
	case <-entered:
	case err := <-terminal:
		t.Fatalf("fixture did not reach barrier: %v", err)
	case <-time.After(8 * time.Second):
		t.Fatal("fixture barrier timeout")
	}
	before, err := e.RunIdentity(context.Background(), s.SessionID)
	if err != nil || before.Epoch != 0 {
		t.Fatalf("fixture not pre-commit: epoch=%d err=%v", before.Epoch, err)
	}
	want := hostapi.CodeCancelled
	if revoke {
		want = hostapi.CodePermissionDenied
		emb.SetGrants([]string{hostapi.CapSessionsRead})
		emb.SetGrants(nil)
	} else {
		cancel()
	}
	free()
	select {
	case err := <-terminal:
		if codeOf(t, err) != want {
			t.Fatalf("refusal=%v, want %s", err, want)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("request did not return")
	}
	after, err := e.RunIdentity(context.Background(), s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Epoch != 0 || after.RunID != "" {
		t.Fatalf("cancelled before commit but durable epoch advanced: before=%d after=%d runPresent=%t", before.Epoch, after.Epoch, after.RunID != "")
	}
	if p.calls.Load() != 0 {
		t.Fatalf("refused Start sent %d provider calls", p.calls.Load())
	}
	page, err := e.MessagePage(context.Background(), s.SessionID, -1, 10)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("refused Start changed transcript: %+v, %v", page, err)
	}
}

// The first result need not have been read before a successor or deletion.
func TestReceiptSurvivesFirstLookupAfterSuccessorAndDeletion(t *testing.T) {
	h := newHarness(t, answer("fixture"), harnessOptions{})
	ctx := context.Background()
	s := h.session("historical receipt")
	a := must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "unobserved"))
	deadline := time.Now().Add(5 * time.Second)
	for h.supervisor.Active(s.SessionID) {
		if time.Now().After(deadline) {
			t.Fatal("first Run stayed active")
		}
		time.Sleep(5 * time.Millisecond)
	}
	b := h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "successor")))
	if b.RunID == a.RunID {
		t.Fatal("expected a separate successor Run")
	}
	must[hostapi.DeleteSessionResult](t)(h.client.DeleteSession(ctx, hostapi.DeleteSessionRequest{Scope: h.client.Session(s.SessionID)}))
	r := must[hostapi.CommandReceipt](t)(h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: h.client.Session(s.SessionID), CommandID: a.CommandID}))
	if r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeSucceeded || r.RunID != a.RunID || r.SessionEpoch != a.SessionEpoch {
		t.Fatalf("receipt lost the original Run: %+v", r)
	}
}

func TestReviewSettledReceiptDoesNotRegress(t *testing.T) {
	h := newHarness(t, answer("fixture"), harnessOptions{})
	s := h.session("receipt fixture")
	first := h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "first")))
	second := h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "second")))
	if first.Phase != hostapi.PhaseSettled || first.RunID == second.RunID {
		t.Fatal("fixture did not settle two separate runs")
	}
	got, err := h.client.CommandReceipt(context.Background(), hostapi.ReceiptRequest{Scope: h.client.Session(s.SessionID), CommandID: "first"})
	if err != nil || got.Phase != first.Phase || got.Outcome != first.Outcome {
		t.Fatalf("original receipt regressed: before=%s/%s after=%s/%s err=%v", first.Phase, first.Outcome, got.Phase, got.Outcome, err)
	}
}

func TestHostStopUsesTheObservedGenerationAcrossReopen(t *testing.T) {
	p, entered, release := blocking()
	h := newHarness(t, p, harnessOptions{})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := h.session("exact stop and active inventory")
	a := must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "run-a"))
	first := must[hostapi.CancelExecutionResult](t)(h.client.StopRun(ctx, hostapi.StopRunRequest{Scope: h.client.Session(s.SessionID), RunID: a.RunID, SessionEpoch: a.SessionEpoch}))
	if !first.Requested {
		t.Fatalf("first stop: %+v", first)
	}
	h.settle(a)
	b := must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "run-b"))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	reopened := must[*hostclient.Client](t)(hostclient.Dial(ctx, h.server, "reopen", "1", hostapi.CapActiveRuns))
	for _, req := range []hostapi.StopRunRequest{{Scope: reopened.Session(s.SessionID), RunID: a.RunID, SessionEpoch: a.SessionEpoch}, {Scope: reopened.Session(s.SessionID), RunID: b.RunID, SessionEpoch: a.SessionEpoch}} {
		if _, err := reopened.StopRun(ctx, req); codeOf(t, err) != hostapi.CodeStaleEpoch {
			t.Fatalf("stale Stop: %v", err)
		}
	}
	if _, err := reopened.CancelExecution(ctx, hostapi.CancelExecutionRequest{Scope: reopened.Session(s.SessionID)}); codeOf(t, err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unbound legacy cancel: %v", err)
	}
	active := must[hostapi.ActiveRunsView](t)(reopened.ActiveRuns(ctx))
	if active.Truncated || len(active.Runs) != 1 || active.Runs[0].RunID != b.RunID || active.Runs[0].SessionEpoch != b.SessionEpoch || active.Runs[0].CancelRequested {
		t.Fatalf("reopened inventory: %+v", active)
	}
	state := must[hostapi.RunView](t)(reopened.GetExecution(ctx, s.SessionID))
	if state.RunID != b.RunID || state.SessionEpoch != b.SessionEpoch || state.Status != hostapi.SessionRunning {
		t.Fatalf("authoritative Run: %+v", state)
	}
}

func TestHostRefusesMismatchedEngineEvenForSameWorkspace(t *testing.T) {
	h := newHarness(t, nil, harnessOptions{})
	other := must[*runtime.Engine](t)(runtime.Open(runtime.Options{Workspace: h.workspace}))
	defer other.Close()
	if server, err := host.NewEmbedded(host.Config{Engine: other, Supervisor: h.supervisor, Principal: host.Principal{Name: "mismatch"}}); err == nil {
		server.Close()
		t.Fatal("constructor accepted a supervisor from a different Engine")
	}
}
