package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// Both callers start from the same observed running state. The committed
// transition invalidates that revision before the second writer can settle it.
func TestChildReconciliationExpectedRevisionCAS(t *testing.T) {
	ctx := context.Background()
	s, child := reconcileFixture(t)
	settledFixture(t, s, child)
	peer, err := Open(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	sub, err := s.NativeChildSubject(ctx, "p", child)
	if err != nil || sub.Status != "running" || sub.Revision == "" {
		t.Fatalf("unexpected initial subject: %+v, %v", sub, err)
	}
	ready := make(chan struct{})
	results := make(chan error, 2)
	for _, store := range []*Store{s, peer} {
		go func() {
			<-ready
			r, err := store.ReconcileNativeChildExpected(ctx, "p", child, sub.RunID, sub.RunEpoch, sub.Revision)
			if err == nil && (r.AppendedToolRows != 1 || r.Status != "interrupted") {
				err = errors.New("reconciliation failed to settle exactly one fixture row")
			}
			results <- err
		}()
	}
	close(ready)
	accepted, stale := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			accepted++
		case errors.Is(err, ErrChildSubjectChanged):
			stale++
		default:
			t.Fatal(err)
		}
	}
	if accepted != 1 || stale != 1 {
		t.Fatalf("accepted %d, stale %d", accepted, stale)
	}
	if _, err := s.ReconcileNativeChildExpected(ctx, "p", child, sub.RunID, sub.RunEpoch+1, sub.Revision); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("epoch mismatch: %v", err)
	}
}

const reconcileDigest = "sha256:8888888888888888888888888888888888888888888888888888888888888888"

// reconcileFixture is a completed parent and a native child whose first Run (run1) is recorded as running.
func reconcileFixture(t *testing.T) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	store := provStore(t)
	gapSession(t, store, "p", "completed", "")
	gapSession(t, store, "other", "idle", "")
	contract := ChildLaunchContract{Version: 1, ChildID: "c", ParentID: "p", Kind: "subagent", Agent: "explore", Model: "test/b62",
		RoleDigest: reconcileDigest, RouteDigest: reconcileDigest, Policy: "read-only", Tools: []string{}, Deny: []string{},
		Effort: "medium", AutoCeiling: "high", NoDelegation: true, NoMCP: true,
		Workspace: LaunchBinding{Kind: "local", Path: t.TempDir()}}
	child := Session{ID: "c", Goal: "g", Status: "created", Metadata: []byte(`{"subagent":{"parentSessionId":"p","mode":"read-only"}}`)}
	rel := Relation{ParentSessionID: "p", ChildSessionID: "c", Kind: "subagent", Launch: &contract}
	if err := store.CreateChildWithMessage(ctx, child, protocol.Message{Role: "user", Content: "task"}, rel); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE sessions SET status = 'running', current_run_id = 'run1', run_epoch = 1 WHERE id = 'c'`); err != nil {
		t.Fatal(err)
	}
	return store, "c"
}

// settledFixture adds, to a running child, one answered request whose tool call is still pending and one admitted request
// with no answer: two independent unresolved records, not a model replay.
func settledFixture(t *testing.T, store *Store, child string) ExecutionAdmission {
	t.Helper()
	ctx := context.Background()
	admit(t, store, mainAdmission(child, "from-model"))
	call := protocol.ToolCall{ID: "t1", Name: "write_file", Arguments: json.RawMessage(`{"path":"note.txt","content":"fixture"}`)}
	if _, err := store.AppendAnswered(ctx, child, "from-model", protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	x := execAdmission(child, "pending-write", "from-model")
	x.ToolName, x.ToolCallID, x.PreRef = call.Name, call.ID, "files:1:"+sha("a")
	if err := store.AdmitExecution(ctx, x); err != nil {
		t.Fatal(err)
	}
	admit(t, store, mainAdmission(child, "lost-request"))
	return x
}

func transcriptRows(t *testing.T, store *Store, child string) int {
	t.Helper()
	return retryInt(t, store, `SELECT count(*) FROM session_messages WHERE session_id = ?`, child)
}

func checkReconcileState(t *testing.T, store *Store, child, status string, request RequestState, effect ExecutionOutcome, pre string, rows int) {
	t.Helper()
	ctx := context.Background()
	row, err := store.Get(ctx, child)
	if err != nil || row.Status != status || row.CurrentRunID != "run1" || row.RunEpoch != 1 {
		t.Fatalf("child row = %+v (%v), want %s on run1 epoch 1", row, err, status)
	}
	lost, err := store.Request(ctx, "lost-request")
	if err != nil || lost.State != request {
		t.Fatalf("lost request = %+v (%v), want %s", lost, err, request)
	}
	from, err := store.Request(ctx, "from-model")
	if err != nil || from.State != RequestAnswered {
		t.Fatalf("answered request = %+v (%v), want answered", from, err)
	}
	x, err := store.Execution(ctx, "pending-write")
	if err != nil || x.Outcome != effect || x.PreRef != pre {
		t.Fatalf("execution = %+v (%v), want %s with the original pre-ref", x, err, effect)
	}
	if n := transcriptRows(t, store, child); n != rows {
		t.Fatalf("transcript rows = %d, want %d", n, rows)
	}
}

func TestChildReconciliationRollsBackAndRetainsUnknownEffects(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	x := settledFixture(t, store, child)
	pre := x.PreRef
	base := transcriptRows(t, store, child)
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER refuse_recovery BEFORE UPDATE OF status ON sessions
		WHEN NEW.id = 'c' AND NEW.status = 'interrupted' BEGIN SELECT RAISE(ABORT, 'fixture refused recovery'); END`); err != nil {
		t.Fatal(err)
	}
	report, err := store.ReconcileNativeChild(ctx, "p", child)
	if err == nil || !strings.Contains(err.Error(), "fixture refused recovery") || report != (ChildReconciliation{}) {
		t.Fatalf("refused recovery returned %+v (%v), want an empty report and the fixture cause", report, err)
	}
	reader, err := Open(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	checkReconcileState(t, reader, child, "running", RequestAdmitted, OutcomeAdmitted, pre, base)
	if _, err := store.db.ExecContext(ctx, `DROP TRIGGER refuse_recovery`); err != nil {
		t.Fatal(err)
	}
	first, err := store.ReconcileNativeChild(ctx, "p", child)
	if err != nil || first.Decision != ChildNeedsInspection || first.AppendedToolRows != 1 || first.UnknownRequests != 1 ||
		first.UnknownExecutions != 1 || first.Status != "interrupted" || first.RunID != "run1" || first.RunEpoch != 1 {
		t.Fatalf("first reconciliation = %+v (%v)", first, err)
	}
	checkReconcileState(t, reader, child, "interrupted", RequestUnknown, OutcomeUnknown, pre, base+1)
	var last struct {
		ToolCallID string `json:"tool_call_id"`
		Origin     string `json:"origin"`
	}
	var raw string
	if err := reader.db.QueryRowContext(ctx, `SELECT json FROM session_messages WHERE session_id = ? ORDER BY seq DESC LIMIT 1`, child).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &last); err != nil || last.ToolCallID != "t1" || last.Origin != protocol.OriginToolInterrupted {
		t.Fatalf("last transcript row = %s (%v), want the interrupted result for t1", raw, err)
	}
	second, err := store.ReconcileNativeChild(ctx, "p", child)
	facts := first
	facts.AppendedToolRows = 0
	if err != nil || second != facts {
		t.Fatalf("second reconciliation = %+v (%v), want the same facts with nothing appended", second, err)
	}
	checkReconcileState(t, reader, child, "interrupted", RequestUnknown, OutcomeUnknown, pre, base+1)
	if _, err := store.ReconcileNativeChild(ctx, "other", child); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("wrong parent: %v, want ErrChildLaunchContract", err)
	}
	dir := filepath.Dir(store.Path())
	if err := errors.Join(reader.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	checkReconcileState(t, reopened, child, "interrupted", RequestUnknown, OutcomeUnknown, pre, base+1)
	again, err := reopened.ReconcileNativeChild(ctx, "p", child)
	if err != nil || again != facts {
		t.Fatalf("reopened reconciliation = %+v (%v), want no new rows or Run", again, err)
	}
	checkReconcileState(t, reopened, child, "interrupted", RequestUnknown, OutcomeUnknown, pre, base+1)
}

func TestChildReconciliationBlocksUnsettledJobs(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{JobQueued, JobRunning, JobOutcomeUnknown} {
		t.Run(state, func(t *testing.T) {
			store, child := reconcileFixture(t)
			job := Job{ID: "job-observed", SessionID: child, RunID: "run1", Source: JobSourceAgent, State: state,
				Command: "offline fixture", Workspace: t.TempDir(), RunnerID: "fixture-owner", RunnerPID: os.Getpid(),
				CreatedAt: time.Now().UTC()}
			if err := store.InsertJob(ctx, job, 0, 0); err != nil {
				t.Fatal(err)
			}
			base := transcriptRows(t, store, child)
			if err := store.ReconcileOnOpen(ctx, child); err != nil {
				t.Fatal(err)
			}
			row, err := store.Get(ctx, child)
			if err != nil || row.Status != "running" || row.CurrentRunID != "run1" || row.RunEpoch != 1 {
				t.Fatalf("open with %s job: status=%s run=%s epoch=%d err=%v", state, row.Status, row.CurrentRunID, row.RunEpoch, err)
			}
			report, err := store.ReconcileNativeChild(ctx, "p", child)
			if err != nil || report.Decision != ChildNeedsRepair || report.AppendedToolRows != 0 {
				t.Fatalf("reconciling with a %s job = %+v (%v), want needs_repair with nothing appended", state, report, err)
			}
			got, err := store.GetJob(ctx, "job-observed")
			if err != nil || got.State != state || got.CancelRequested {
				t.Fatalf("job after the refusal = %s cancel=%t (%v), want %s untouched", got.State, got.CancelRequested, err, state)
			}
			if n := transcriptRows(t, store, child); n != base {
				t.Fatalf("transcript changed under an unsettled job: %d -> %d", base, n)
			}
		})
	}
}

func TestChildReconciliationRefusesFencedAndCompletedChildren(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	if _, err := store.db.ExecContext(ctx, `UPDATE sessions SET status = 'completed' WHERE id = 'c'`); err != nil {
		t.Fatal(err)
	}
	done, err := store.ReconcileNativeChild(ctx, "p", child)
	if err != nil || done.Decision != ChildNotInterrupted || done.Status != "completed" {
		t.Fatalf("completed child = %+v (%v), want not_interrupted without relabeling", done, err)
	}
	if _, err := store.RevokeSession(ctx, child, "fixture"); err != nil {
		t.Fatal(err)
	}
	fenced, err := store.ReconcileNativeChild(ctx, "p", child)
	if !errors.Is(err, ErrFenced) || fenced != (ChildReconciliation{}) {
		t.Fatalf("fenced child = %+v (%v), want ErrFenced and an empty report", fenced, err)
	}
}

func TestOpenStillSettlesQuiescentNativeChild(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	x := settledFixture(t, store, child)
	base := transcriptRows(t, store, child)
	if err := store.ReconcileOnOpen(ctx, child); err != nil {
		t.Fatal(err)
	}
	checkReconcileState(t, store, child, "interrupted", RequestUnknown, OutcomeUnknown, x.PreRef, base+1)
	if err := store.ReconcileOnOpen(ctx, child); err != nil {
		t.Fatal(err)
	}
	checkReconcileState(t, store, child, "interrupted", RequestUnknown, OutcomeUnknown, x.PreRef, base+1)
}
