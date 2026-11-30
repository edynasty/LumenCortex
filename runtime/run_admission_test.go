package runtime

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestSyncAndAsyncShareAdmissionBeforeDurableWrites(t *testing.T) {
	for _, syncOwner := range []bool{false, true} {
		name := "async_owner"
		if syncOwner {
			name = "sync_owner"
		}
		t.Run(name, func(t *testing.T) {
			e, err := Open(Options{Workspace: t.TempDir(), Budget: Budget{MaxAgents: 1}})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			s, err := NewRunSupervisor(e)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx := context.Background()
			first, second := newTestSession(t, e, "hold"), newTestSession(t, e, "next")
			hold := &blockingProvider{started: make(chan struct{})}
			owner, stop := context.WithCancel(ctx)
			finished := make(chan struct{})
			if syncOwner {
				go func() { defer close(finished); _, _ = e.runAgentWith(owner, first.ID, hold, AgentOptions{}) }()
			} else {
				_, err = s.startWith(owner, first.ID, hold, AgentOptions{})
				if err != nil {
					stop()
					t.Fatal(err)
				}
				close(finished)
			}
			defer func() { stop(); <-finished }()
			select {
			case <-hold.started:
			case <-time.After(3 * time.Second):
				t.Fatal("first request did not arrive")
			}
			before, err := e.store.Checkpoints(ctx, second.ID, 200)
			if err != nil {
				t.Fatal(err)
			}
			if syncOwner {
				_, err = s.startWith(ctx, second.ID, &finalProvider{}, AgentOptions{})
			} else {
				_, err = e.runAgentWith(ctx, second.ID, &finalProvider{}, AgentOptions{})
			}
			if !errors.Is(err, ErrAgentLimitExceeded) {
				t.Fatalf("second run bypassed occupied Engine: %v", err)
			}
			after, err := e.store.Checkpoints(ctx, second.ID, 200)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("resource refusal wrote admission: %v -> %v, %v", before, after, err)
			}
			row, err := e.store.Get(ctx, second.ID)
			if err != nil || row.RunEpoch != 0 || row.CurrentRunID != "" || row.Status != "created" {
				t.Fatalf("refused session: %+v %v", row, err)
			}
			stop()
			<-finished
			if !syncOwner {
				s.Close()
			}
			result, err := e.runAgentWith(ctx, second.ID, &finalProvider{}, AgentOptions{})
			if err != nil || result.Status != "completed" || result.Final != "subagent done" {
				t.Fatalf("released slot unavailable: %+v, %v", result, err)
			}
		})
	}
}

// A has passed admission but has not committed BeginRun. B must not allocate a second native child,
// even though it owns a different Engine, supervisor and SQLite handle.
func TestPeerChildQuotaIncludesUncommittedStart(t *testing.T) {
	useGlobalConfig(t, withConcurrency(4, 1))
	opts := Options{Workspace: t.TempDir(), RepoDir: t.TempDir()}
	a, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	sa, err := NewRunSupervisor(a)
	if err != nil {
		t.Fatal(err)
	}
	defer sa.Close()
	sb, err := NewRunSupervisor(b)
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Close()
	ctx := context.Background()
	hold := &multiBlockingProvider{started: make(chan struct{})}
	parent := newParentSession(t, a, hold)
	bind(b, &multiBlockingProvider{})
	ca, cb := subagentController{supervisor: sa, parentID: parent}, subagentController{supervisor: sb, parentID: parent}
	entered, release := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	testHookBeforeBeginRun = func() {
		if arrivals.Add(1) == 1 {
			close(entered)
			<-release
		}
	}
	defer func() { testHookBeforeBeginRun = nil }()
	type outcome struct {
		id  string
		err error
	}
	started := make(chan outcome, 1)
	go func() {
		v, err := ca.Spawn(ctx, "first", "", "")
		if err != nil {
			started <- outcome{err: err}
			return
		}
		started <- outcome{id: v.(SubagentNode).SessionID}
	}()
	select {
	case <-entered:
	case r := <-started:
		t.Fatalf("first spawn failed before admission barrier: %v", r.err)
	case <-time.After(5 * time.Second):
		close(release)
		<-started
		t.Fatal("admission barrier was not reached")
	}
	_, secondErr := cb.Spawn(ctx, "other engine", "", "")
	close(release)
	first := <-started
	if first.err != nil {
		t.Fatal(first.err)
	}
	if !errors.Is(secondErr, ErrSubagentLimitExceeded) {
		t.Fatalf("peer allocated a child while first admission was not yet running: %v", secondErr)
	}
	relations, err := b.store.AllChildRelations(ctx, parent)
	if err != nil || len(relations) != 1 || relations[0].ChildSessionID != first.id {
		t.Fatalf("refused sibling left a relation: %+v, %v", relations, err)
	}
	select {
	case <-hold.started:
	case <-time.After(3 * time.Second):
		t.Fatal("admitted child did not execute")
	}
	p, err := b.DeletionPreview(ctx, parent)
	if err != nil || slices.Contains(p.Deleted, first.id) || !slices.ContainsFunc(p.Dependents, func(d SessionDependent) bool { return d.SessionID == first.id && d.Reason == "running" }) {
		t.Fatalf("preview does not protect live child: %+v, %v", p, err)
	}
	var dep *DependentsError
	if _, err := b.DeleteSession(ctx, parent, WorktreeCleanup{}); !errors.As(err, &dep) {
		t.Fatalf("parent deletion raced live child: %v", err)
	}
	sa.Close()
	if _, err := cb.Spawn(ctx, "after owner released", "", ""); err != nil {
		t.Fatalf("parent slot was not reusable: %v", err)
	}
}

func TestHostRecoverySharesSiblingCapacityAcrossEngines(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 1))
	ctx := context.Background()
	root := t.TempDir()
	e, sup := openTaskEngine(t, root)
	defer e.Close()
	defer sup.Close()
	peer, other := openTaskEngine(t, root)
	defer peer.Close()
	defer other.Close()
	first := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("inventory", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, first)
	id := recoveryReadChild(t, &subagentController{supervisor: sup, parentID: parent, parentOpts: AgentOptions{MaxSteps: 1}}, "one inventory")
	waitInactive(t, sup, id)
	row, err := e.store.Get(ctx, id)
	if err != nil || row.Status != "interrupted" || first.requests != 1 {
		t.Fatalf("original run: status=%s requests=%d err=%v", row.Status, first.requests, err)
	}
	hold := &multiBlockingProvider{started: make(chan struct{})}
	bindRef(peer, "b0", hold)
	ctrl := subagentController{supervisor: other, parentID: parent}
	if _, err := ctrl.Spawn(ctx, "hold sibling slot", "", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hold.started:
	case <-time.After(3 * time.Second):
		t.Fatal("sibling never reached provider")
	}
	cmd := ChildRecoveryCommand{CommandID: "retry-on-release", ParentID: parent, ChildID: id, RunID: row.CurrentRunID, Epoch: row.RunEpoch, Action: ChildResume}
	resumed := &recordingProvider{final: "done"}
	bindRef(e, "b0", resumed)
	before, err := e.store.TaskNotifications(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sup.RecoverNativeChild(ctx, cmd); !errors.Is(err, ErrSubagentLimitExceeded) {
		t.Fatalf("Host recovery bypassed live sibling: %v", err)
	}
	later, err := e.store.Get(ctx, id)
	if err != nil || later.CurrentRunID != cmd.RunID || later.RunEpoch != cmd.Epoch || later.Status != row.Status || len(resumed.requests) != 0 || len(envelopeRows(t, e, id)) != 1 {
		t.Fatalf("refusal changed the child: status=%s epoch=%d calls=%d err=%v", later.Status, later.RunEpoch, len(resumed.requests), err)
	}
	after, err := e.store.TaskNotifications(ctx, parent)
	if err != nil || !reflect.DeepEqual(before, after) || countRows(t, e, `SELECT count(*) FROM child_recovery_commands WHERE child_id=?`, id) != 0 {
		t.Fatalf("refusal wrote a recovery command or notification: %v", err)
	}
	other.Close()
	r, err := sup.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, id)
	if r.Epoch != cmd.Epoch+1 || r.FaultDebit || len(resumed.requests) != 1 {
		t.Fatalf("once the sibling released its slot: %+v, %d sends", r, len(resumed.requests))
	}
}
