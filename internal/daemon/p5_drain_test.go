//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type p5Owner struct {
	d       *Daemon
	cli     *http.Client
	tok, ns string
	ws      hostapi.WorkspaceOpenView
	eng     *runtime.Engine
	sup     *runtime.RunSupervisor
}

func p5Open(t *testing.T, provider protocol.Provider) *p5Owner {
	t.Helper()
	d, base, _, cli := newTestDaemonEnv(t, provider)
	tok := registerAdminClient(t, d, "p5-owner")
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "upgrade", HostAPI: "1.6"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	v, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: makeWorkspaceDir(t, base, "p5")}, &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "open"})
	if he != nil {
		t.Fatal(he)
	}
	f, _, err := d.Workspaces().ResolveWorkspace(v.Workspace.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	return &p5Owner{d, cli, tok, hs.CommandNamespace, v, d.Workspaces().Engines()[v.Workspace.WorkspaceID], f.Supervisor()}
}
func (o *p5Owner) cmd(id string) *hostapi.IPCCommandMeta {
	return &hostapi.IPCCommandMeta{CommandNamespace: o.ns, CommandID: id}
}
func (o *p5Owner) drain(t *testing.T, id, action string, wait int, confirm bool) hostapi.DaemonDrainResult {
	t.Helper()
	r, he, _ := callDaemonRPC[hostapi.DaemonDrainResult](t, o.cli, o.tok, hostapi.MethodDaemonDrain, hostapi.DaemonDrainRequest{Action: action, WaitMS: wait, Confirm: confirm}, o.cmd(id))
	if he != nil {
		t.Fatalf("%s: %v", id, he)
	}
	return r
}
func (o *p5Owner) session(t *testing.T) hostapi.Scope {
	t.Helper()
	s, err := o.eng.NewSession(context.Background(), runtime.SessionOptions{Goal: "drain"})
	if err != nil {
		t.Fatal(err)
	}
	return hostapi.Scope{WorkspaceID: o.ws.Workspace.WorkspaceID, SessionID: s.ID}
}
func p5Await(t *testing.T, ready func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal("condition not reached")
		case <-tick.C:
		}
	}
}

type p5Provider struct {
	started chan time.Time
	release chan struct{}
}

func (p *p5Provider) Model() string { return "drain" }
func (p *p5Provider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	deadline, _ := ctx.Deadline()
	select {
	case p.started <- deadline:
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	}
	select {
	case <-p.release:
		return protocol.ProviderResponse{Message: protocol.Message{Content: "natural completion"}, FinishReason: "stop"}, nil
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	}
}
func TestP5QuiesceDeadlineReleaseAndLateCancel(t *testing.T) {
	p := &p5Provider{make(chan time.Time, 2), make(chan struct{})}
	defer close(p.release)
	o := p5Open(t, p)
	peer := registerAdminClient(t, o.d, "p5-peer")
	peerHS, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, o.cli, peer, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.6", ClientName: "peer"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	s := o.session(t)
	deadline := time.Now().Add(30 * time.Second)
	start := func(input string) string {
		_, id, err := o.sup.StartRun(context.Background(), s.SessionID, runtime.AgentOptions{Policy: "read-only", Input: input, Deadline: &deadline})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case seen := <-p.started:
			if !seen.Equal(deadline) {
				t.Fatalf("deadline %v want %v", seen, deadline)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("provider did not start")
		}
		return id
	}
	first := start("first")
	for _, token := range []string{o.tok, peer} {
		view, he, _ := callDaemonRPC[hostapi.RunView](t, o.cli, token, hostapi.MethodGetExecution, hostapi.GetExecutionRequest{Scope: s}, nil)
		if he != nil || view.RunID != first || !view.ActiveHere {
			t.Fatalf("shared run %+v %v", view, he)
		}
	}
	detached, he, _ := callDaemonRPC[hostapi.WorkspaceReleaseResult](t, o.cli, o.tok, hostapi.MethodWorkspaceRelease, hostapi.WorkspaceReleaseRequest{Scope: hostapi.Scope{WorkspaceID: s.WorkspaceID}, AttachmentID: o.ws.AttachmentID}, o.cmd("release"))
	if he != nil || detached.RemainingAttachments != 0 || !o.sup.Active(s.SessionID) || o.d.Workspaces().Engines()[s.WorkspaceID] != o.eng {
		t.Fatalf("DRAIN-04 %+v %v", detached, he)
	}
	for i, w := range []int{-1, 30001} {
		_, he, _ := callDaemonRPC[hostapi.DaemonDrainResult](t, o.cli, o.tok, hostapi.MethodDaemonDrain, hostapi.DaemonDrainRequest{Action: hostapi.DrainActionStop, WaitMS: w, Confirm: true}, o.cmd([]string{"negative", "oversize"}[i]))
		if p2oCode(he) != hostapi.CodeInvalidArgument || o.d.State() != hostapi.DaemonStateReady {
			t.Fatalf("wait %d: %v %s", w, he, o.d.State())
		}
	}
	before := time.Now()
	wait := o.drain(t, "wait", hostapi.DrainActionStop, 65, false)
	if time.Since(before) < 60*time.Millisecond || wait.State != hostapi.DaemonStateQuiescing || !wait.Unconfirmed || !o.sup.Active(s.SessionID) {
		t.Fatalf("stop at timeout: %+v", wait)
	}
	_, he, _ = callDaemonRPC[hostapi.SessionView](t, o.cli, o.tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: s.WorkspaceID}, Goal: "not admitted"}, o.cmd("blocked"))
	if p2oCode(he) != hostapi.CodeServerDraining {
		t.Fatalf("admission: %v", he)
	}
	if r := o.drain(t, "resume", hostapi.DrainActionCancelQuiesce, 0, false); r.State != hostapi.DaemonStateReady || r.Unconfirmed {
		t.Fatalf("cancel: %+v", r)
	}
	if active, ok := o.sup.ActiveRun(s.SessionID); !ok || active.RunID != first || active.CancelRequested {
		t.Fatalf("changed ownership: %+v", active)
	}
	if r := o.drain(t, "pause", hostapi.DrainActionQuiesce, 0, false); r.State != hostapi.DaemonStateQuiescing {
		t.Fatal(r)
	}
	stopped, he, _ := callDaemonRPC[hostapi.CancelExecutionResult](t, o.cli, o.tok, hostapi.MethodStopRun, hostapi.StopRunRequest{Scope: s, RunID: first}, o.cmd("stop-run"))
	if he != nil || !stopped.Requested || stopped.RunID != first {
		t.Fatalf("explicit stop during quiesce: %+v %v", stopped, he)
	}
	p5Await(t, func() bool { return !o.sup.Active(s.SessionID) && o.eng.CanShutdownIdle(context.Background()) })
	ended, err := o.eng.RunIdentity(context.Background(), s.SessionID)
	if err != nil || ended.Status != "interrupted" || ended.RunID != first {
		t.Fatalf("cancel terminal: %+v %v", ended, err)
	}
	o.drain(t, "resume-2", hostapi.DrainActionCancelQuiesce, 0, false)
	second := start("second")
	_, he, _ = callDaemonRPC[hostapi.CancelExecutionResult](t, o.cli, peer, hostapi.MethodStopRun, hostapi.StopRunRequest{Scope: s, RunID: first}, &hostapi.IPCCommandMeta{CommandNamespace: peerHS.CommandNamespace, CommandID: "delayed"})
	if r, ok := o.sup.ActiveRun(s.SessionID); p2oCode(he) != hostapi.CodeStaleEpoch || !ok || r.RunID != second || r.CancelRequested || second == first {
		t.Fatalf("CLOSE-01: %+v %v", r, he)
	}
	t.Log("DRAIN-01 DRAIN-04 CLOSE-01: active owner survived detach and wait; stale cancellation refused")
}

func TestP5QuiesceWaitCanBeCancelled(t *testing.T) {
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	defer close(bp.release)
	o := p5Open(t, bp)
	s := o.session(t)
	if _, err := o.sup.Start(context.Background(), s.SessionID, runtime.AgentOptions{Policy: "read-only", Input: "wait"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("not started")
	}
	client, err := o.d.Clients().Authenticate(o.tok)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := o.d.handleDaemonDrain(context.Background(), client, hostapi.IPCRequest{Command: o.cmd("waiting-stop"), Params: []byte(`{"action":"stop","waitMs":10000}`)})
		done <- err
	}()
	p5Await(t, func() bool { return o.d.State() == hostapi.DaemonStateQuiescing })
	if r := o.drain(t, "cancel", hostapi.DrainActionCancelQuiesce, 0, false); r.State != hostapi.DaemonStateReady {
		t.Fatal(r)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not wake waiting stop")
	}
	if !o.sup.Active(s.SessionID) || o.d.State() != hostapi.DaemonStateReady {
		t.Fatal("waiting stop overrode cancel")
	}
}

func TestP5DrainTimeoutPreservesActiveJobs(t *testing.T) {
	o := p5Open(t, nil)
	ctx := context.Background()
	// A host job has a durable row but no Run to keep the inventory nonempty.
	job, err := o.eng.SubmitJob(ctx, runtime.JobRequest{Command: "exec sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := o.eng.CancelJob(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
		p5Await(t, func() bool {
			row, err := o.eng.Job(ctx, job.ID)
			return err == nil && row.State == session.JobCancelled
		})
	})
	p5Await(t, func() bool {
		row, err := o.eng.Job(ctx, job.ID)
		return err == nil && row.State == session.JobRunning
	})
	checkList := func() {
		t.Helper()
		list, he, _ := callDaemonRPC[hostapi.WorkspaceListView](t, o.cli, o.tok, hostapi.MethodWorkspaceList, hostapi.WorkspaceListRequest{}, nil)
		if he != nil || len(list.Workspaces) != 1 || list.Workspaces[0].Inventory.ActiveJobs != 1 || len(list.Workspaces[0].Inventory.ActiveRunSessions) != 0 {
			t.Fatalf("workspace.list: want one job and no active Run, got %+v err=%v", list, he)
		}
	}
	checkList()
	for _, action := range []string{hostapi.DrainActionStop, hostapi.DrainActionQuiesce} {
		t.Run(action, func(t *testing.T) {
			start := time.Now()
			r := o.drain(t, "timeout-"+action, action, 60, false)
			if time.Since(start) < 60*time.Millisecond || r.State != hostapi.DaemonStateQuiescing || !r.Unconfirmed || len(r.Workspaces) != 1 {
				t.Fatalf("expected reversible drain timeout, got %+v", r)
			}
			if got := r.Workspaces[0].Inventory.ActiveJobs; got != 1 {
				t.Fatalf("%s timeout: ActiveJobs=%d, want 1", action, got)
			}
		})
	}
	checkList()
}

func TestP5UnreadableInventoryNeedsConfirmation(t *testing.T) {
	o := p5Open(t, nil)
	restore := p2flJobsFault(t, o.eng)
	defer restore()
	ws := o.ws.Workspace.WorkspaceID
	out, he, _ := callDaemonRPC[hostapi.WorkspaceCloseResult](t, o.cli, o.tok, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: ws}}, o.cmd("unsafe-close"))
	if he != nil || out.Closed || !out.Unconfirmed || out.State != hostapi.WorkspaceStateQuiescing {
		t.Fatalf("unknown close: %+v %v", out, he)
	}
	if r := o.drain(t, "unsafe-stop", hostapi.DrainActionStop, 0, false); r.State != hostapi.DaemonStateQuiescing || !r.Unconfirmed {
		t.Fatal(r)
	}
	restore()
	if r := o.drain(t, "restored", hostapi.DrainActionCancelQuiesce, 0, false); r.State != hostapi.DaemonStateReady || o.d.Workspaces().Engines()[ws] != o.eng {
		t.Fatal(r)
	}
}

func p5CheckStopped(t *testing.T, o *p5Owner, dir string) {
	t.Helper()
	paths := o.d.Paths()
	for _, v := range [][2]string{{dir, "db"}, {dir, "checkpoint"}, {paths.RuntimeDir, daemonLockID}, {paths.StateDir, daemonStateLockID}} {
		l, err := runlock.TryAcquire(v[0], v[1])
		if err != nil {
			t.Fatalf("%s still held: %v", v[1], err)
		}
		if err = l.Release(); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{paths.EndpointPath, paths.SocketPath} {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v", filepath.Base(file), err)
		}
	}
	select {
	case <-o.d.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown not joined")
	}
	if err := o.d.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestP5StopJoinsWriterAndInstanceLocks(t *testing.T) {
	for _, id := range []string{"db", "checkpoint"} {
		t.Run(id, func(t *testing.T) {
			o := p5Open(t, nil)
			dir := o.eng.StateInfo().Path
			l, err := runlock.TryAcquireShared(dir, id)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if l != nil {
					_ = l.Release()
				}
			}()
			r := o.drain(t, "deadline", hostapi.DrainActionStop, 60, true)
			if !r.Unconfirmed || r.State != hostapi.DaemonStateStopping || o.d.State() != hostapi.DaemonStateStopping {
				t.Fatalf("DRAIN-02: %+v", r)
			}
			select {
			case <-o.d.Done():
				t.Fatal("old writer did not drain")
			default:
			}
			if inst, err := AcquireInstance(o.d.Paths()); !errors.Is(err, ErrDaemonAlreadyRunning) {
				if inst != nil {
					_ = inst.Close()
				}
				t.Fatalf("replacement: %v", err)
			}
			if err := l.Release(); err != nil {
				t.Fatal(err)
			}
			l = nil
			select {
			case <-o.d.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("background teardown stalled")
			}
			p5CheckStopped(t, o, dir)
			p5CheckUnknownReceipt(t, o, "deadline")
			t.Logf("DRAIN-02: %s lock held through deadline, no replacement, background shutdown completed", id)
		})
	}
}
func TestP5CleanStopAfterNaturalDrain(t *testing.T) {
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	o := p5Open(t, bp)
	s := o.session(t)
	dir := o.eng.StateInfo().Path
	if _, err := o.sup.Start(context.Background(), s.SessionID, runtime.AgentOptions{Policy: "read-only", Input: "finish"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not start")
	}
	releaseDone := make(chan struct{})
	go func() {
		defer close(releaseDone)
		defer close(bp.release)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		limit := time.NewTimer(4 * time.Second)
		defer limit.Stop()
		for o.d.State() != hostapi.DaemonStateQuiescing {
			select {
			case <-tick.C:
			case <-limit.C:
				return
			}
		}
	}()
	r := o.drain(t, "clean", hostapi.DrainActionStop, 4000, false)
	<-releaseDone
	if r.Unconfirmed || r.State != hostapi.DaemonStateStopping {
		t.Fatalf("clean stop: %+v", r)
	}
	p5CheckStopped(t, o, dir)
	t.Log("DRAIN-03: natural completion, endpoint gone and db, checkpoint, state and instance locks exclusively acquired after UDS reply")
}

// INTENT-01: lose the response *after* admission, not a pre-cancelled request.
// A fresh connection reconciles the original receipt without sending a new ID.
func TestP5LostIntentReconcilesAcrossConnections(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "p5-intent", nil)
	ns := e.handshake(t, tok)
	v := e.mustOpen(t, tok, ns, "open")
	s, he := e.create(t, tok, v.Workspace.WorkspaceID, ns, "session")
	if he != nil {
		t.Fatal(he)
	}
	scope := hostapi.Scope{WorkspaceID: v.Workspace.WorkspaceID, SessionID: s.SessionID}
	r := hostapi.StartIntentRequest{CommandNamespace: ns, CommandID: "one", Scope: scope, Input: "single", Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly}
	meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "one"}
	raw, err := json.Marshal(hostapi.IPCRequest{Command: meta, Params: mustMarshalJSON(t, r)})
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("unix", e.d.Endpoint().SocketPath, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = fmt.Fprintf(c, "POST /host/v1/rpc/%s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\n%s: 1.6\r\nContent-Length: %d\r\n\r\n%s", hostapi.MethodStartIntent, ExpectedIPCHost, tok, hostapi.IPCHostAPIVersionHeader, len(raw), raw); err != nil {
		t.Fatal(err)
	}
	p5Await(t, func() bool { return e.qp.calls.Load() > 0 })
	_ = c.Close() // never read the headers, receipt or body
	e.cli.CloseIdleConnections()
	if ns2 := e.handshake(t, tok); ns2 != ns {
		t.Fatalf("namespace rotated: %q vs %q", ns2, ns)
	}
	got := e.settle(t, tok, scope, ns, "one")
	if got.Outcome != hostapi.OutcomeSucceeded || got.RunID == "" || got.CommandID != "one" {
		t.Fatalf("reconciled: %+v", got)
	}
	r.Input = "different"
	_, he, _ = callDaemonRPC[hostapi.CommandReceipt](t, e.cli, tok, hostapi.MethodStartIntent, r, meta)
	if p2oCode(he) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("conflict %v", he)
	}
	after, he := e.receipt(t, tok, scope, ns, "one")
	if he != nil || after.RunID != got.RunID || after.Outcome != got.Outcome || e.qp.calls.Load() != 1 {
		t.Fatalf("original receipt overwritten or re-executed: %+v %v calls=%d", after, he, e.qp.calls.Load())
	}
	t.Log("INTENT-01: disconnected before reading, settled on new UDS connection; conflicting intent rejected, one provider admission")
}

func TestP5StopRejectsAbandonedCheckpoint(t *testing.T) {
	o := p5Open(t, nil)
	marker := filepath.Join(o.eng.StateInfo().Path, "checkpoint.pending.tmp")
	if err := os.WriteFile(marker, []byte("check"), 0600); err != nil {
		t.Fatal(err)
	}
	r := o.drain(t, "abandoned", hostapi.DrainActionStop, 2500, true)
	if !r.Unconfirmed || r.State != hostapi.DaemonStateStopping {
		t.Fatalf("incomplete checkpoint: %+v", r)
	}
	select {
	case <-o.d.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not settle")
	}
	defer o.d.instance.Close()
	if err := o.d.Shutdown(context.Background()); err == nil {
		t.Fatal("abandoned checkpoint accepted")
	}
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "check" {
		t.Fatalf("lost unpublished marker: %q %v", raw, err)
	}
	if inst, err := AcquireInstance(o.d.Paths()); !errors.Is(err, ErrDaemonAlreadyRunning) {
		if inst != nil {
			_ = inst.Close()
		}
		t.Fatalf("new writer: %v", err)
	}
}

func p5CheckUnknownReceipt(t *testing.T, o *p5Owner, id string) {
	t.Helper()
	store, err := OpenGlobalReceiptStoreForAdmin(context.Background(), o.d.Paths().StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rec, err := store.Get(context.Background(), o.ns, id, "p5-owner")
	if err != nil {
		t.Fatal(err)
	}
	receipt := globalReceiptToPublic(rec)
	if receipt.Outcome != hostapi.OutcomeUnknown || receipt.Phase != hostapi.PhaseSettled || receipt.DispositionRef != "outcome_unknown" {
		t.Fatalf("unconfirmed stop advertised success: %+v", receipt)
	}
}

func TestP5FailedStopDoesNotAdvertiseReplacement(t *testing.T) {
	o := p5Open(t, nil)
	restore := p2flJobsFault(t, o.eng)
	defer restore()
	// Unreadable job inventory prevents a verified graceful shutdown. The
	// finalizer can close the store but cannot retroactively prove that read.
	r := o.drain(t, "fault", hostapi.DrainActionStop, 2500, true)
	if !r.Unconfirmed || r.State != hostapi.DaemonStateStopping {
		t.Fatalf("unverified cleanup: %+v", r)
	}
	select {
	case <-o.d.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("stop did not settle")
	}
	if err := o.d.Shutdown(context.Background()); err == nil {
		t.Fatal("a second join reported false success")
	}
	defer o.d.instance.Close() // release test-owned fail-closed process locks only
	p5CheckUnknownReceipt(t, o, "fault")
	if other, err := AcquireInstance(o.d.Paths()); !errors.Is(err, ErrDaemonAlreadyRunning) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("cleanup error allowed a second writer: %v", err)
	}
}
