package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func revisionOf(t *testing.T, s *RunSupervisor) string {
	t.Helper()
	v, err := s.StateRevision(t.Context())
	if err != nil || v == "" {
		t.Fatalf("state revision %q: %v", v, err)
	}
	return v
}

func TestStateRevisionSeesLocalFenceAndPeerLockRelease(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	peer, ps := openTaskEngine(t, root)
	defer peer.Close()
	defer ps.Close()
	id := newTestSession(t, e, "private").ID
	other := newTestSession(t, e, "external").ID
	before := revisionOf(t, s)
	if _, err := e.store.RevokeSession(ctx, id, "privacy"); err != nil {
		t.Fatal(err)
	}
	fenced := revisionOf(t, s)
	if before == fenced || fenced != revisionOf(t, s) {
		t.Fatal("same-connection fence must advance the idle stamp exactly once")
	}
	lock, err := peer.acquireRun(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if lock != nil {
			_ = lock.Release()
		}
	}()
	a, err := peer.store.AdmitRun(ctx, other, "external-run", session.CognitionInherit, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := peer.store.BeginRun(ctx, other, session.RunStart{RunID: a.RunID, Admission: &a}); err != nil {
		t.Fatal(err)
	}
	held := revisionOf(t, s)
	if held == fenced {
		t.Fatal("peer WAL commit did not invalidate a known-empty running set")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	lock = nil // process death: no terminal write, no stop event
	if held == revisionOf(t, s) {
		t.Fatal("peer lock loss did not invalidate running snapshot")
	}
}

func TestStateRevisionSeesCancelWhileProviderBlocked(t *testing.T) {
	e, s := openTaskEngine(t, t.TempDir())
	defer e.Close()
	defer s.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	p := &postureProvider{respond: func(n int, _ protocol.ProviderRequest) protocol.ProviderResponse {
		if n == 0 {
			close(entered)
		}
		<-release
		return finalResponse("late")
	}}
	id := newTestSession(t, e, "blocked").ID
	ref := bindRef(e, fmt.Sprintf("b%d", boundModels-1), p)
	if _, _, err := s.StartRun(t.Context(), id, AgentOptions{ModelRef: ref, Policy: "read-only", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	awaitLifecycle(t, entered)
	before := revisionOf(t, s)
	if !s.Cancel(id) {
		t.Fatal("run disappeared")
	}
	if active, ok := s.ActiveRun(id); !ok || !active.CancelRequested || revisionOf(t, s) == before {
		t.Fatalf("cancel must be visible before settlement: %+v", active)
	}
}

// teardownRun starts a supervised run that ends by itself. It is a child, because the cleanup hook that
// runs under the run lock is the one before a parent's stop checkpoint.
func teardownRun(t *testing.T, e *Engine, s *RunSupervisor, opts AgentOptions) (id, runID string) {
	t.Helper()
	ctx := context.Background()
	opts.ModelRef = bindRef(e, fmt.Sprintf("b%d", boundModels-1), &finalProvider{})
	parent := newTestSession(t, e, "parent").ID
	id = newTestSession(t, e, "child").ID
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: id, Kind: RelationSubagent}); err != nil {
		t.Fatal(err)
	}
	opts.parentSessionID, opts.Policy, opts.MaxSteps = parent, "read-only", 2
	_, runID, err := s.StartRun(ctx, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	return id, runID
}

// The child Start has committed before AfterSubagentStart runs, but has not handed off to its
// goroutine. The lock belongs to this supervisor, not to a foreign process.
func TestObservedRunsDuringChildHandoff(t *testing.T) {
	root := t.TempDir()
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	peer, ps := openTaskEngine(t, root)
	defer peer.Close()
	defer ps.Close()
	type observation struct {
		local, foreign ObservedRunInfo
		rows           []ObservedRunInfo
		err            error
	}
	seen := make(chan observation, 1)
	if err := e.RegisterLifecycleHook(&platformHook{id: "observe-admission", events: []LifecycleEvent{LifecycleAfterSubagentStart},
		fn: func(ctx context.Context, r LifecycleRequest) (LifecycleResult, error) {
			id := r.Detail["childSessionId"].(string)
			local, err := e.ObserveRun(ctx, s, id)
			foreign, peerErr := peer.ObserveRun(ctx, ps, id)
			rows, _, listErr := e.ObservedActiveRuns(ctx, s, 2)
			seen <- observation{local, foreign, rows, errors.Join(err, peerErr, listErr)}
			return LifecycleResult{Decision: HookContinue}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	id, runID := teardownRun(t, e, s, AgentOptions{})
	select {
	case got := <-seen:
		if got.err != nil || got.local.SessionID != id || got.local.Status != "running" || got.local.RunID != runID ||
			!got.local.ActiveHere || got.local.Owner != "local" || got.foreign.ActiveHere || got.foreign.Owner != "foreign" ||
			got.foreign.RunID != runID || len(got.rows) != 1 || !got.rows[0].ActiveHere || got.rows[0].Owner != "local" ||
			got.rows[0].RunID != runID || got.rows[0].Epoch != got.local.Epoch {
			t.Fatalf("committed child at handoff: %+v", got)
		}
	default:
		t.Fatal("child start did not invoke the hook")
	}
}

// A run stores its final status well before it releases the run lock. Until the lock is free the run is
// reported active here, with the status it stored; once it is not, the session can be acted on at once.
func TestObserveRunStaysActiveUntilTheRunLockIsFree(t *testing.T) {
	for want, opts := range map[string]AgentOptions{
		"waiting_gate": {Workflow: json.RawMessage(humanGateWorkflow)},
		"completed":    {},
	} {
		t.Run(want, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			e, s := openTaskEngine(t, root)
			defer e.Close()
			peer, ps := openTaskEngine(t, root)
			defer peer.Close()
			defer ps.Close()
			held, left, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			proceed := sync.OnceFunc(func() { close(release) })
			testHookBeforeStopCheckpoint = func() { close(held); <-release }
			testHookAfterRunLeaves = func() { close(left) }
			defer func() { proceed(); s.Close(); testHookBeforeStopCheckpoint, testHookAfterRunLeaves = nil, nil }()

			id, runID := teardownRun(t, e, s, opts)
			awaitLifecycle(t, held)
			if durable, err := e.RunIdentity(ctx, id); err != nil || durable.Status != want || durable.RunID != runID {
				t.Fatalf("the run has not stored its end: %+v %v", durable, err)
			}
			if _, err := e.ApproveWorkflowGate(ctx, id, "ship", "alice"); !errors.Is(err, ErrRunHeld) {
				t.Fatalf("the run lock is not held: %v", err)
			}
			obs, err := e.ObserveRun(ctx, s, id)
			if err != nil || !obs.ActiveHere || obs.Owner != "local" || obs.Status != want || obs.RunID != runID || obs.StartedAt == nil {
				t.Fatalf("a run that holds its lock is reported %+v (%v)", obs, err)
			}
			rows, _, err := e.ObservedActiveRuns(ctx, s, 10)
			if err != nil || len(rows) != 1 || rows[0].SessionID != id || rows[0].RunID != runID || rows[0].Status != want || !rows[0].ActiveHere || rows[0].Owner != "local" {
				t.Fatalf("active runs %+v (%v) disagree with %+v", rows, err, obs)
			}
			if obs, err := peer.ObserveRun(ctx, ps, id); err != nil || obs.ActiveHere || obs.Status != want {
				t.Fatalf("another engine reports %+v (%v)", obs, err)
			}

			proceed()
			awaitLifecycle(t, left)
			obs, err = e.ObserveRun(ctx, s, id)
			if err != nil || obs.ActiveHere || obs.Owner != "" || obs.StartedAt != nil || obs.Status != want || obs.RunID != runID {
				t.Fatalf("an ended run is reported %+v (%v)", obs, err)
			}
			if rows, _, err := e.ObservedActiveRuns(ctx, s, 10); err != nil || len(rows) != 0 {
				t.Fatalf("active runs after the end: %+v (%v)", rows, err)
			}
			if want == "waiting_gate" {
				if _, err := e.ApproveWorkflowGate(ctx, id, "ship", "alice"); err != nil {
					t.Fatalf("an idle session refused its gate approval: %v", err)
				}
			}
		})
	}
}

// A run that ends after its row was read as running is reported with the end it stored, not as the
// residue of a dead process.
func TestObserveRunRereadsARunThatEndsMeanwhile(t *testing.T) {
	ctx := context.Background()
	e, s := openTaskEngine(t, t.TempDir())
	defer e.Close()
	left := make(chan struct{})
	testHookAfterRunLeaves = func() { close(left) }
	defer func() { s.Close(); testHookAfterRunLeaves, testHookAfterObserveRead = nil, nil }()
	hold := &lifecycleProvider{entered: make(chan struct{})}
	id := newParentSession(t, e, hold)
	_, runID, err := s.StartRun(ctx, id, AgentOptions{Policy: "read-only", MaxSteps: 2})
	if err != nil {
		t.Fatal(err)
	}
	awaitLifecycle(t, hold.entered)
	testHookAfterObserveRead = func() {
		if durable, err := e.RunIdentity(ctx, id); err != nil || durable.Status != "running" {
			t.Fatalf("the run is not running yet: %+v %v", durable, err)
		}
		s.Cancel(id)
		awaitLifecycle(t, left)
	}
	testHookBeforeObserveProbe = func() { t.Error("an already idle session's lock was probed, racing its next Start") }
	defer func() { testHookBeforeObserveProbe = nil }()
	obs, err := e.ObserveRun(ctx, s, id)
	if err != nil || obs.RunID != runID || obs.Status != "interrupted" || obs.ActiveHere || obs.Owner != "" {
		t.Fatalf("a run that ended during the observation is reported %+v (%v)", obs, err)
	}
}

// Another engine can start the session's next run as soon as the lock is free, which is just before the
// ended run leaves its own supervisor. Both observations then name the newer run.
func TestObservedRunsNameTheForeignSuccessor(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	peer, ps := openTaskEngine(t, root)
	defer peer.Close()
	defer ps.Close()
	model := fmt.Sprintf("b%d", boundModels-1)
	opts := AgentOptions{ModelRef: bindRef(e, model, &finalProvider{}), Policy: "read-only", MaxSteps: 2}
	hold := &lifecycleProvider{entered: make(chan struct{})}
	bindRef(peer, model, hold)
	id := newTestSession(t, e, "goal").ID
	_, ended, err := s.StartRun(ctx, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, id)
	opts.Input = "again"
	_, next, err := ps.StartRun(ctx, id, opts)
	if err != nil {
		t.Fatal(err)
	}
	awaitLifecycle(t, hold.entered)
	s.mu.Lock() // the ended run between the release of its lock and its removal
	s.runs[id] = &managedRun{runID: ended, epoch: 1, terminal: true}
	s.mu.Unlock()
	obs, obsErr := e.ObserveRun(ctx, s, id)
	rows, _, rowsErr := e.ObservedActiveRuns(ctx, s, 10)
	s.mu.Lock()
	delete(s.runs, id)
	s.mu.Unlock()
	if obsErr != nil || obs.RunID != next || obs.ActiveHere || obs.Owner != "foreign" {
		t.Fatalf("the newer run is reported %+v (%v)", obs, obsErr)
	}
	if rowsErr != nil || len(rows) != 1 || rows[0].RunID != next || rows[0].ActiveHere || rows[0].Owner != "foreign" {
		t.Fatalf("active runs %+v (%v), want the newer run %s", rows, rowsErr, next)
	}
}

// Polled without a pause from its start, a run is active here until it is over: it is never seen as
// another process's run or as the residue of a dead one, and the first idle answer means a free lock.
func TestObserveRunNeverLosesARunThatIsEnding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // a run that never turns idle fails
	defer cancel()
	e, s := openTaskEngine(t, t.TempDir())
	defer e.Close()
	defer s.Close()
	poll := func(id, runID string, locks *sync.Mutex) error {
		for {
			obs, err := e.ObserveRun(ctx, s, id)
			if err != nil || obs.RunID != runID {
				return fmt.Errorf("observed %+v (%v), want run %s", obs, err, runID)
			}
			if obs.ActiveHere {
				continue
			}
			if obs.Status != "completed" || obs.Owner != "" {
				return fmt.Errorf("a local run that ended is reported %+v", obs)
			}
			locks.Lock() // the pollers must not refuse each other
			defer locks.Unlock()
			lock, err := e.acquireRun(ctx, id)
			if err != nil {
				return fmt.Errorf("idle, but the run lock is not free: %w", err)
			}
			return lock.Release()
		}
	}
	for range 40 {
		id, runID := teardownRun(t, e, s, AgentOptions{})
		var locks sync.Mutex
		errs := make(chan error, 4)
		for range cap(errs) {
			go func() { errs <- poll(id, runID, &locks) }()
		}
		for range cap(errs) {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
		if t.Failed() {
			return
		}
	}
}
