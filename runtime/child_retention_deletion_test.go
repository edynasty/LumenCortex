package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// V11: use the same native child throughout. A cold reopen must not forget its
// first result or recovery authority; a privacy deletion must forget both.
func TestNativeChildRetentionAndLateResumeAfterDeletion(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	open := func() (*Engine, *RunSupervisor, func()) {
		e, s := openTaskEngine(t, root)
		closePair := sync.OnceFunc(func() {
			s.Close()
			if err := e.Close(); err != nil {
				t.Error(err)
			}
		})
		t.Cleanup(closePair)
		return e, s, closePair
	}
	e, s, closeFirst := open()
	first := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("inventory", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, first)
	ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}
	spawned, err := ctrl.Spawn(ctx, privacySentinel, "", "")
	if err != nil {
		t.Fatal(err)
	}
	child := spawned.(SubagentNode).SessionID
	waitInactive(t, s, child)
	contract, err := e.store.ChildLaunch(ctx, child)
	if err != nil || contract == nil || contract.Kind != RelationSubagent || contract.ParentID != parent || contract.ChildID != child || contract.Policy != "read-only" {
		t.Fatalf("native reservation: %+v, %v", contract, err)
	}
	marks, err := e.store.TaskNotifications(ctx, parent)
	if err != nil || len(marks) != 1 {
		t.Fatalf("first terminal marks: %+v, %v", marks, err)
	}
	old := marks[0]
	if old.Status != "interrupted" || old.Generation != 1 || old.SourceID != child || old.SourceRunID == "" || old.NotificationID == "" || old.Disposition != "" {
		t.Fatalf("first terminal: %+v", old)
	}
	cmd := ChildRecoveryCommand{CommandID: "retained-resume", Action: ChildResume, ParentID: parent, ChildID: child, RunID: old.SourceRunID, Epoch: old.Generation}
	prune := func(e *Engine, phase string) {
		t.Helper()
		for _, id := range []string{parent, child} {
			for i := range 202 {
				if _, err := e.store.AppendCheckpoint(ctx, id, phase, i); err != nil {
					t.Fatal(err)
				}
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason=? AND CAST(json AS INTEGER)<2`, id, phase); n != 0 {
				t.Fatalf("%s: oldest ordinary checkpoints survived", phase)
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason=?`, id, phase); n != 200 {
				t.Fatalf("%s: retained %d ordinary checkpoints", phase, n)
			}
		}
	}
	prune(e, "before-resume")
	closeFirst()

	owner, runs, closeOwner := open()
	peer, _, closePeer := open()
	checkContract := func(e *Engine) {
		t.Helper()
		got, err := e.store.ChildLaunch(ctx, child)
		if err != nil || !reflect.DeepEqual(got, contract) {
			t.Fatalf("launch contract changed across reopen: %v", err)
		}
	}
	checkContract(owner)
	// A real parent turn pulls the old notification, binding its ACK to an
	// admitted request, not merely to a host-side database query.
	pull := &scriptedParent{call: call("pull-old", "task_inspect", fmt.Sprintf(`{"notification_id":%q}`, old.NotificationID))}
	if _, err := owner.RunAgent(ctx, parent, AgentOptions{ModelRef: bindRef(owner, "b1", pull), Input: "read the child's previous result", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	if len(pull.results) != 1 {
		t.Fatalf("task_inspect results: %v", pull.results)
	}
	var viewed struct {
		SessionID, NotificationID, Status string
		Generation                        int64
	}
	if err := json.Unmarshal([]byte(pull.results[0]), &viewed); err != nil || viewed.NotificationID != old.NotificationID || viewed.SessionID != child || viewed.Generation != old.Generation || viewed.Status != old.Status {
		t.Fatalf("wrong result on the parent request: %q (%v)", pull.results[0], err)
	}
	read, err := peer.store.TaskNotifications(ctx, parent)
	if err != nil || len(read) != 1 || read[0].Disposition != "read" || read[0].AckRequestID == "" || read[0].NotificationID != old.NotificationID {
		t.Fatalf("read/ACK: %+v, %v", read, err)
	}
	ack, err := peer.store.Request(ctx, read[0].AckRequestID)
	if err != nil || ack.SessionID != parent || !slices.Contains(ack.Refs, "notice:id:"+old.NotificationID) {
		t.Fatalf("missing old notification on acknowledged request: %v", err)
	}

	hold := &lifecycleProvider{entered: make(chan struct{})}
	bindRef(owner, "b0", hold)
	resumed, err := runs.RecoverNativeChild(ctx, cmd)
	if err != nil || resumed.Epoch != 2 || resumed.RunID == cmd.RunID || resumed.SessionID != child {
		t.Fatalf("retained Host Resume: %+v, %v", resumed, err)
	}
	awaitLifecycle(t, hold.entered)
	preview, err := peer.DeletionPreview(ctx, parent)
	wantDeps := []SessionDependent{{SessionID: child, Kind: RelationSubagent, Reason: "running"}}
	if err != nil || !slices.Equal(preview.Deleted, []string{parent}) || !slices.Equal(preview.Dependents, wantDeps) {
		t.Fatalf("live peer preview: deleted=%v dependents=%v err=%v", preview.Deleted, preview.Dependents, err)
	}
	_, err = peer.DeleteSession(ctx, parent, WorktreeCleanup{})
	var deps *DependentsError
	if !errors.As(err, &deps) || deps.SessionID != parent || !slices.Equal(deps.Dependents, wantDeps) {
		t.Fatalf("live peer deletion: %v", err)
	}
	if row, err := peer.store.Get(ctx, child); err != nil || row.Status != "running" || row.CurrentRunID != resumed.RunID || !runs.Active(child) {
		t.Fatalf("refused deletion changed live owner: %s %v", row.Status, err)
	}
	if !runs.Cancel(child) {
		t.Fatal("no live child to stop")
	}
	waitInactive(t, runs, child)
	stopped, err := peer.store.TaskNotifications(ctx, parent)
	if err != nil || len(stopped) != 2 || stopped[0] != read[0] || stopped[1].Generation != resumed.Epoch || stopped[1].SourceRunID != resumed.RunID || stopped[1].Status != "interrupted" {
		t.Fatalf("wrong generations after stop: %+v, %v", stopped, err)
	}
	prune(peer, "after-resume")
	closeOwner()
	closePeer()

	stale, lateRuns, _ := open()
	deleter, _, _ := open()
	checkContract(stale)
	if rows := countRows(t, stale, `SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='agent.admission' AND json->>'$.runId'=? AND json->>'$.recoveryCommand'=? AND json->>'$.parentId'=?`, child, resumed.RunID, cmd.CommandID, parent); rows != 1 {
		t.Fatal("lost the executed recovery credential after pruning")
	}
	counter := &recordingProvider{final: "unexpected dispatch"}
	bindRef(stale, "b0", counter)
	if replay, err := lateRuns.RecoverNativeChild(ctx, cmd); err != nil || replay != resumed || len(counter.requests) != 0 {
		t.Fatalf("duplicate after cold reopen: %+v, %v", replay, err)
	}
	retained, err := stale.store.TaskNotifications(ctx, parent)
	if err != nil || !slices.Equal(retained, stopped) {
		t.Fatalf("cold reopen changed terminal results: %+v, %v", retained, err)
	}
	for _, m := range retained {
		view, err := stale.InspectTaskResult(ctx, parent, m.NotificationID)
		if err != nil || view["sessionId"] != child || view["generation"] != m.Generation || view["status"] != m.Status {
			t.Fatalf("generation %d after retention: %+v, %v", m.Generation, view, err)
		}
	}
	preview, err = deleter.DeletionPreview(ctx, parent)
	if err != nil || len(preview.Dependents) != 0 || !slices.Equal(preview.Deleted, []string{parent, child}) {
		t.Fatalf("stopped preview: deleted=%v dependents=%v err=%v", preview.Deleted, preview.Dependents, err)
	}
	if len(sentinelAtRest(t, stale.store.Path())) == 0 {
		t.Fatal("privacy sentinel missing before deletion")
	}
	erased, err := deleter.DeleteSession(ctx, parent, WorktreeCleanup{})
	if err != nil || !slices.Equal(erased.DeletedChildren, []string{child}) {
		t.Fatalf("explicit deletion: %+v, %v", erased, err)
	}
	fresh := cmd
	fresh.CommandID, fresh.RunID, fresh.Epoch = "late-current", resumed.RunID, resumed.Epoch
	for _, late := range []ChildRecoveryCommand{cmd, fresh} {
		if result, err := lateRuns.RecoverNativeChild(ctx, late); !errors.Is(err, session.ErrNotFound) || result != (ChildRecoveryResult{}) {
			t.Fatalf("late %s: %+v, %v", late.CommandID, result, err)
		}
	}
	if lateRuns.Active(child) || len(counter.requests) != 0 || hold.calls.Load() != 1 {
		t.Fatalf("unexpected dispatch: held=%d late=%d", hold.calls.Load(), len(counter.requests))
	}
	for _, m := range stopped {
		if view, err := stale.InspectTaskResult(ctx, parent, m.NotificationID); !errors.Is(err, session.ErrNotFound) || view != nil {
			t.Fatalf("orphan result: %+v, %v", view, err)
		}
	}
	for _, q := range []string{
		`SELECT count(*) FROM sessions WHERE id IN (?,?)`,
		`SELECT count(*) FROM session_relations WHERE parent_session_id=? OR child_session_id=?`,
		`SELECT count(*) FROM child_recovery_commands WHERE parent_id=? OR child_id=?`,
		`SELECT count(*) FROM session_checkpoints WHERE session_id IN (?,?)`,
		`SELECT count(*) FROM request_envelopes WHERE session_id IN (?,?)`,
		`SELECT count(*) FROM session_messages WHERE session_id IN (?,?)`,
		`SELECT count(*) FROM task_state_inbox WHERE session_id=? OR json->>'$.sourceId'=?`,
	} {
		if n := countRows(t, stale, q, parent, child); n != 0 {
			t.Fatalf("%d rows survived late calls: %s", n, q)
		}
	}
	if paths := sentinelAtRest(t, stale.store.Path()); len(paths) != 0 {
		t.Fatalf("erased fixture content survived in %v", paths)
	}
}
