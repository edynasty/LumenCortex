//go:build unix && cgo

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func runEffectProbe(t *testing.T, q recoveryProbe, e *Engine, s *RunSupervisor) {
	t.Helper()
	ctx := context.Background()
	if q.Mode == "first_child_prepare" {
		bindRef(e, "b62", &workerFake{})
		testHookBeforeBeginRun = func() { probeHold(q.Mode) }
		defer func() { testHookBeforeBeginRun = nil }()
		if _, err := s.StartProposedTask(ctx, q.Parent, "t1"); err != nil {
			t.Fatal(err)
		}
		return
	}
	if strings.HasPrefix(q.Mode, "spawn_") {
		useGlobalConfig(t, catalogWithAgents(delegationAgents))
		p := &scriptedParent{call: tc("spawn-once", "spawn_subagent", `{"goal":"inspect","agent":"audit"}`)}
		parent := newParentSession(t, e, p)
		bindRef(e, "b63", &recordingProvider{final: "checked"})
		fmt.Println(parent)
		if q.Mode == "spawn_after" {
			testHookBeforeToolCommit = func() { probeHold("spawn_after") }
		}
		if _, err := s.Start(ctx, parent, AgentOptions{Input: "delegate", MaxSteps: 3, Policy: "full", Delegation: DelegationIsolated}); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, parent)
		return
	}
	if strings.HasPrefix(q.Mode, "shell_") {
		runRecoveryShellProbe(t, q, e, s)
		return
	}
	if q.Mode == "file_not_applied" {
		testHookAfterExecAdmit = func() { probeHold(q.Mode) }
	} else if q.Mode == "file_applied" {
		testHookBeforeToolCommit = func() { probeHold(q.Mode) }
	}
	var parent string
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n != 1 {
			return protocol.ProviderResponse{}, errors.New("unexpected second request before crash")
		}
		edges, err := e.store.AllChildRelations(ctx, parent)
		if err != nil || len(edges) != 1 {
			return protocol.ProviderResponse{}, fmt.Errorf("worker binding: %v (%d)", err, len(edges))
		}
		id := edges[0].ChildSessionID
		fmt.Println(parent, id)
		return toolCalls(toolCrashCall("write_file", "", "")), nil
	}}
	parent = newParentSession(t, e, p)
	task, err := s.startExecutionTask(ctx, parent, "inspect local file", "", "", AgentOptions{MaxSteps: 2})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, task.SessionID)
}

// Killing the Run owner after the durable claim, but before BeginRun, leaves
// neither a started Run nor an invented Abort. Reopen must honor that claim.
func TestFirstChildLaunchOwnerDeath(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newFirstLaunchProposal(t, e, s)
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	p := startRecoveryProbe(t, recoveryProbe{Mode: "first_child_prepare", Root: root, Parent: parent})
	p.expect(t, "first_child_prepare")
	killHolder(t, p.cmd)
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	children := allChildren(t, reopened, parent)
	if len(children) != 1 {
		t.Fatalf("owner death lost the original reservation: %+v", children)
	}
	child := children[0].ChildSessionID
	ctx := context.Background()
	if a, err := reopened.ChildLaunchAbort(ctx, child); err != nil || a != nil {
		t.Fatalf("owner death fabricated an Abort: %+v, %v", a, err)
	}
	assertFirstLaunchHeld(t, reopened, rs, parent, child)
	if got, err := rs.StartProposedTask(ctx, parent, "t1"); !errors.Is(err, ErrChildLaunchUnsettled) || got.SessionID != "" {
		t.Fatalf("reopen did not preserve the lost owner's decision: %+v, %v", got, err)
	}
	if in, err := reopened.InspectSessionWorktree(ctx, child); err != nil || in.Owner != child || !in.Exists || !in.Registered {
		t.Fatalf("owner death lost checkout attribution: %+v, %v", in, err)
	}
}

func TestRecoverNativeWorkerAtEffectCrash(t *testing.T) {
	for _, tc := range []struct{ mode, obs string }{{"file_applied", "changed"}, {"file_not_applied", "unchanged"}} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			initGitRepo(t, root)
			marker := filepath.Join(t.TempDir(), "outside")
			p := startRecoveryProbe(t, recoveryProbe{Mode: tc.mode, Root: root, Marker: marker})
			ids := strings.Fields(p.line(t))
			if len(ids) != 2 {
				t.Fatalf("missing worker %q", ids)
			}
			parent, id := ids[0], ids[1]
			p.expect(t, tc.mode)
			killHolder(t, p.cmd)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			var resumed protocol.ProviderRequest
			rec := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					resumed = req
					return toolCallResponse("finish-unit", "work_unit_update", `{"id":"task","status":"completed","summary":"reviewed; no replay"}`), nil
				}
				return finalResponse("done"), nil
			}}
			bindRef(e, "b0", rec)
			row, err := e.store.Get(ctx, id)
			if err != nil || row.RunEpoch != 1 || row.Status != "interrupted" {
				t.Fatalf("crashed worker %+v %v", row, err)
			}
			c := ChildRecoveryCommand{CommandID: "recover", ParentID: parent, ChildID: id, Epoch: 1, RunID: row.CurrentRunID, Action: ChildResume}
			refuse := func() {
				t.Helper()
				if _, err := s.RecoverNativeChild(ctx, c); !errors.Is(err, session.ErrInvalidTransition) || rec.n != 0 {
					t.Fatalf("unreviewed effect authorized: %v requests=%d", err, rec.n)
				}
			}
			refuse()
			effects, err := e.ListNativeChildUnknownEffects(ctx, parent, id, ChildEffectQuery{RunID: c.RunID, RunEpoch: 1})
			if err != nil || len(effects.Effects) != 1 {
				t.Fatalf("inventory %+v %v", effects, err)
			}
			x := effects.Effects[0]
			r, err := e.InspectNativeChildEffect(ctx, parent, id, ChildInspectionCommand{CommandID: "inspect", ExecutionID: x.ExecutionID, RunID: c.RunID, RunEpoch: 1})
			if err != nil || r.Observation != tc.obs || r.Decision == "resumable" {
				t.Fatalf("observed %+v %v", r, err)
			}
			refuse()
			if _, err := e.ReviewNativeChildEffect(ctx, parent, id, ChildInspectionReview{CommandID: "ack", InspectionID: r.CommandID, RunID: c.RunID, RunEpoch: 1, Disposition: InspectDisposeAck}); err != nil {
				t.Fatal(err)
			}
			wt, err := e.SessionRuntime(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(wt.Path, "a.txt")
			if tc.mode == "file_applied" {
				b, err := os.ReadFile(target)
				if err != nil || string(b) != "written by the run\n" {
					t.Fatalf("applied bytes %q %v", b, err)
				}
				if err := os.WriteFile(target, []byte("host replacement"), 0600); err != nil {
					t.Fatal(err)
				}
				// Reviewing an unknown write is not consent to run in a changed checkout.
				_, err = s.RecoverNativeChild(ctx, c)
				var drift *ChildWorktreeDrift
				if !errors.As(err, &drift) || rec.n != 0 {
					t.Fatalf("review authorized a changed checkout: %v, sends=%d", err, rec.n)
				}
				c.ConfirmWorktreeDigest = drift.CurrentDigest
			} else {
				// This transaction stages both the reviewed effect notice and the fault debit.
				n := recoverySQLCount(t, e, `SELECT count(*) FROM session_messages WHERE session_id=?`, id)
				cut := startRecoveryProbe(t, recoveryProbe{Mode: "transaction", Root: root, Parent: parent, Child: id, Run: c.RunID, Marker: c.CommandID})
				cut.expect(t, "transaction")
				killHolder(t, cut.cmd)
				after, err := e.store.Get(ctx, id)
				if err != nil || after.CurrentRunID != c.RunID || after.RunEpoch != c.Epoch ||
					recoverySQLCount(t, e, `SELECT count(*) FROM child_recovery_commands WHERE child_id=?`, id) != 0 ||
					recoverySQLCount(t, e, `SELECT count(*) FROM session_messages WHERE session_id=?`, id) != n {
					t.Fatalf("pre-commit owner death exposed the staged recovery: %+v, %v", after, err)
				}
			}
			res, err := s.RecoverNativeChild(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, id)
			if res.Epoch != 2 || !res.FaultDebit || rec.n != 2 {
				t.Fatalf("resumed %+v sends=%d", res, rec.n)
			}
			assertRecoveryNoticeOnRequest(t, e, id, resumed, x.ExecutionID, tc.obs, r.CommandID, "")
			execs, _ := readProvenance(t, e, id)
			var writes int
			for _, ex := range execs {
				if ex.Tool == "write_file" {
					writes++
					if ex.ID != x.ExecutionID || ex.Outcome != string(session.OutcomeUnknown) {
						t.Fatalf("original effect rewritten: %+v", ex)
					}
				}
			}
			if writes != 1 {
				t.Fatalf("write effects after recovery: %d", writes)
			}
			b, err := os.ReadFile(target)
			if tc.mode == "file_applied" && (err != nil || string(b) != "host replacement") || tc.mode == "file_not_applied" && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("file replay %q %v", b, err)
			}
			for _, sp := range resumed.Tools {
				if sp.Name == "bash" || strings.HasPrefix(sp.Name, "mcp__") || sp.Name == "spawn_subagent" {
					t.Fatalf("resume expanded worker tools: %s", sp.Name)
				}
			}
		})
	}
}

func TestParentRecoveryAtSpawnCommit(t *testing.T) {
	for _, mode := range []string{"spawn_before", "spawn_after"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			initGitRepo(t, root)
			useGlobalConfig(t, catalogWithAgents(delegationAgents))
			p := startRecoveryProbe(t, recoveryProbe{Mode: mode, Root: root})
			id := p.line(t)
			p.expect(t, mode)
			killHolder(t, p.cmd)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			want := 0
			if mode == "spawn_after" {
				want = 1
			}
			edges, err := e.store.AllChildRelations(ctx, id)
			if err != nil || len(edges) != want || recoverySQLCount(t, e, "SELECT count(*) FROM sessions") != 1+want {
				t.Fatalf("partial spawn: edges=%d want=%d err=%v", len(edges), want, err)
			}
			xs, _ := readProvenance(t, e, id)
			if len(xs) != 1 || xs[0].Tool != "spawn_subagent" || xs[0].Outcome != string(session.OutcomeUnknown) {
				t.Fatalf("unsettled spawn: %+v", xs)
			}
			if recoverySQLCount(t, e, "SELECT count(*) FROM derived_origins WHERE execution_id=? AND spawn_claim_json IS NOT NULL", xs[0].ID) != want {
				t.Fatal("spawn claim disagrees with relation")
			}
			var child string
			if want == 1 {
				child = edges[0].ChildSessionID
				c, err := e.store.ChildLaunch(ctx, child)
				if err != nil || c == nil || c.SpawnRef == nil || c.SpawnRef.ExecutionID != xs[0].ID {
					t.Fatalf("wrong committed identity %+v %v", c, err)
				}
			}
			w, err := e.repo.GitWorktrees(ctx)
			if err != nil || len(w) != 1 {
				t.Fatalf("orphaned worktree %+v %v", w, err)
			}
			next := &recordingProvider{final: "continued"}
			bindRef(e, "b0", next)
			bindRef(e, "b63", &recordingProvider{final: "should not start"})
			if _, err := s.Start(ctx, id, AgentOptions{Input: "continue", MaxSteps: 2, Policy: "full", Delegation: DelegationIsolated}); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, id)
			after, err := e.store.AllChildRelations(ctx, id)
			if err != nil || len(after) != want || want == 1 && after[0].ChildSessionID != child || len(next.requests) != 1 {
				t.Fatalf("recovered parent replayed spawn %+v %v", after, err)
			}
			observation := "not_created"
			if want == 1 {
				observation = "child_created"
			}
			assertRecoveryNoticeOnRequest(t, e, id, next.requests[0], xs[0].ID, observation, "", child)
			if final, _ := readProvenance(t, e, id); len(final) != 1 || final[0].ID != xs[0].ID || final[0].Outcome != string(session.OutcomeUnknown) {
				t.Fatalf("spawn execution was rewritten: %+v", final)
			}
		})
	}
}

// The stored runtime notice and the one delivered to the provider must agree on
// the same effect. Finding an ID somewhere else in a conversation is not proof.
func assertRecoveryNoticeOnRequest(t *testing.T, e *Engine, id string, req protocol.ProviderRequest, execution, observation, inspection, child string) {
	t.Helper()
	var body string
	if err := e.store.EachMessageFrom(context.Background(), id, 0, func(m session.Message) error {
		var msg protocol.Message
		if err := json.Unmarshal(m.JSON, &msg); err != nil {
			return err
		}
		if msg.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(msg.Content, "[runtime] Recovery evidence:") {
			if body != "" {
				return errors.New("duplicate durable recovery notice")
			}
			body = msg.Content
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, raw, ok := strings.Cut(body, "\n")
	var note struct {
		UnknownEffects []struct{ ExecutionID, Observation, InspectionID, ChildID string }
	}
	if !ok || json.Unmarshal([]byte(raw), &note) != nil || len(note.UnknownEffects) != 1 {
		t.Fatalf("missing single durable recovery effect: %q", body)
	}
	x := note.UnknownEffects[0]
	if x.ExecutionID != execution || x.Observation != observation || x.InspectionID != inspection || x.ChildID != child {
		t.Fatalf("wrong effect or scope in recovery notice: %+v", x)
	}
	var delivered int
	for _, m := range req.Messages {
		if m.Content == body {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("first resumed request contained %d copies of the durable notice", delivered)
	}
}

// Native workers have no shell grant. Run a real full-policy root, preserving
// the production inspector's pre-execution sample separately in the test: a
// root does not persist a native child's inspection receipt. Neither the sample
// nor workspace equality establishes who produced an external side effect.
func runRecoveryShellProbe(t *testing.T, q recoveryProbe, e *Engine, s *RunSupervisor) {
	t.Helper()
	ctx := context.Background()
	command := ""
	if q.Mode == "shell_changed" {
		command = "printf m > changed.txt && "
	}
	command += fmt.Sprintf("printf x >> '%s' && exec sleep 5", q.Marker)
	id := newParentSession(t, e, &scriptedParent{call: tc("shell-once", "bash", fmt.Sprintf(`{"command":%q}`, command))})
	fmt.Println(id)
	if q.Mode == "shell_no_witness" {
		if err := os.Symlink(q.Marker, filepath.Join(e.workspace, "unsafe-link")); err != nil {
			t.Fatal(err)
		}
	}
	agent.SetTestExecutionHooks(func(tool string, _ []string) {
		if tool != "bash" {
			return
		}
		xs, _ := readProvenance(t, e, id)
		if len(xs) != 1 {
			t.Fatalf("expected admitted shell: %+v", xs)
		}
		ws := e.repo.SnapshotWorkspace(ctx)
		if xs[0].Pre.String != ws.Ref() {
			t.Fatal("sample mismatch before execution")
		}
		pre := e.repo.CaptureInspection(ctx, xs[0].ID, ws.Ref(), repository.FilesSnapshot{}, ws)
		if err := os.WriteFile(q.Marker+".pre", pre, 0600); err != nil {
			t.Fatal(err)
		}
	}, nil)
	if _, err := s.Start(ctx, id, AgentOptions{Policy: "full", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		if b, err := os.ReadFile(q.Marker); err == nil && string(b) == "x" {
			break
		}
		if !s.Active(id) || time.Now().After(deadline) {
			t.Fatal("shell did not cross external effect boundary")
		}
		time.Sleep(time.Millisecond)
	}
	probeHold(q.Mode)
}

func TestRootRecoveryShellObservationAfterOwnerDeath(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{{"shell_unchanged", "unchanged"}, {"shell_changed", "changed"}, {"shell_no_witness", "unverifiable"}} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			initGitRepo(t, root)
			marker := filepath.Join(t.TempDir(), "outside")
			p := startRecoveryProbe(t, recoveryProbe{Mode: tc.mode, Root: root, Marker: marker})
			id := p.line(t)
			p.expect(t, tc.mode)
			killHolder(t, p.cmd)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			xs, _ := readProvenance(t, e, id)
			if len(xs) != 1 || xs[0].Tool != "bash" || xs[0].Outcome != string(session.OutcomeUnknown) {
				t.Fatal(xs)
			}
			pre, err := os.ReadFile(marker + ".pre")
			if err != nil {
				t.Fatal(err)
			}
			obs, decision, _, _ := e.repo.ObserveInspection(ctx, xs[0].ID, xs[0].Pre.String, json.RawMessage(pre))
			if obs != tc.want || decision == "resumable" {
				t.Fatalf("observation=%s decision=%s want=%s", obs, decision, tc.want)
			}
			rec := &recordingProvider{final: "continued without replay"}
			bindRef(e, "b0", rec)
			if _, err := s.Start(ctx, id, AgentOptions{Input: "continue", Policy: "full", MaxSteps: 2}); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, id)
			b, err := os.ReadFile(marker)
			after, _ := readProvenance(t, e, id)
			if err != nil || string(b) != "x" || len(rec.requests) != 1 || len(after) != 1 || after[0] != xs[0] {
				t.Fatalf("replayed or rewrote shell: %q %+v %v", b, after, err)
			}
		})
	}
}
