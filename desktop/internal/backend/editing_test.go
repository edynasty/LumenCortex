package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// openEditingRuntime opens a workspace whose provider writes a file on request, so an agent run
// produces a real edit commit through Core's editing engine.
type editingRun struct {
	r         *Runtime
	sessionID string
	mu        sync.Mutex
	requests  int
}

func openEditingRuntime(t *testing.T) *editingRun {
	t.Helper()
	run := &editingRun{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.ReadAll(req.Body)
		run.mu.Lock()
		run.requests++
		n := run.requests
		run.mu.Unlock()
		// One write per run: the first request of each run calls write_file, the next answers done.
		if n%2 == 1 {
			replyToolCall(w, "write-1", "write_file", `{"path":"a.txt","content":"alpha\n"}`)
			return
		}
		replyText(w, "done")
	}))
	t.Cleanup(server.Close)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	run.r = New()
	t.Cleanup(func() { run.r.Close() })
	if _, err := run.r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	session, err := run.r.CreateSession(context.Background(), "edit a file")
	if err != nil {
		t.Fatal(err)
	}
	run.sessionID = session.ID
	return run
}

// editEvent is one live edit.* event as the page reads it: the runtime event's type plus the payload
// Core put in Data. The adapter does not project it (the page does), so the test decodes it the same
// way the page's editEventOf does.
type editEvent struct {
	kind   string
	path   string
	oldRev string
	newRev string
	actor  string
	tool   string
	code   string
	hint   string
	holder string
}

// waitEditEvent reads the Desktop event stream until the wanted edit event arrives.
func waitEditEvent(t *testing.T, events <-chan Event, kind string, timeout time.Duration) (editEvent, bool) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case event, open := <-events:
			if !open {
				return editEvent{}, false
			}
			if event.Type != kind {
				continue
			}
			out := editEvent{kind: event.Type}
			var body struct {
				Path, OldRev, NewRev, Actor, Tool, Code, Hint, Holder string
			}
			if len(event.Data) > 0 {
				if err := json.Unmarshal(event.Data, &body); err != nil {
					t.Fatalf("edit event payload: %v", err)
				}
			}
			out.path, out.oldRev, out.newRev = body.Path, body.OldRev, body.NewRev
			out.actor, out.tool, out.code, out.hint, out.holder = body.Actor, body.Tool, body.Code, body.Hint, body.Holder
			return out, true
		case <-deadline:
			return editEvent{}, false
		}
	}
}

// TestEditingLeasesAndLiveEvents drives Core's editing through Desktop: a write lease held by
// another holder refuses the agent's write with edit.conflict naming the holder, the released lease
// lets the write through with edit.committed carrying both revisions, and Core then reports the
// revision and the diff of that commit.
func TestEditingLeasesAndLiveEvents(t *testing.T) {
	run := openEditingRuntime(t)
	ctx := context.Background()
	path := "a.txt"

	lease, err := run.r.AcquireWriteLease(ctx, WriteLeaseRequest{Path: path, Holder: "other-holder", TTLSeconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	if lease.Holder != "other-holder" || lease.Expires.IsZero() || !strings.HasSuffix(lease.Target, "a.txt") {
		t.Fatalf("lease = %+v", lease)
	}
	leases, err := run.r.WriteLeases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 1 || leases[0].Holder != "other-holder" {
		t.Fatalf("lease list = %+v", leases)
	}

	events, stop, ok := run.r.Events(256)
	if !ok {
		t.Fatal("no event stream")
	}
	defer stop()
	if _, err = run.r.StartAgent(ctx, run.sessionID, AgentConfig{Policy: "full", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	conflict, seen := waitEditEvent(t, events, "edit.conflict", 20*time.Second)
	if !seen {
		t.Fatal("the lease conflict never reached the Desktop subscriber")
	}
	if conflict.path != path || conflict.holder != "other-holder" || conflict.code == "" {
		t.Fatalf("conflict = %+v", conflict)
	}
	if conflict.actor != run.sessionID || conflict.tool != "write_file" {
		t.Fatalf("conflict provenance = %+v", conflict)
	}
	if conflict.hint == "" {
		t.Fatalf("conflict without a hint: %+v", conflict)
	}

	// The holder releases; the agent's next write commits and carries both revisions.
	if err = run.r.ReleaseWriteLease(ctx, WriteLeaseRequest{Path: path, Holder: "other-holder"}); err != nil {
		t.Fatal(err)
	}
	leases, err = run.r.WriteLeases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 0 {
		t.Fatalf("released lease still listed: %+v", leases)
	}
	waitDone(t, run)
	if _, err = run.r.StartAgent(ctx, run.sessionID, AgentConfig{Policy: "full", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	committed, seen := waitEditEvent(t, events, "edit.committed", 20*time.Second)
	if !seen {
		t.Fatal("the commit never reached the Desktop subscriber")
	}
	if committed.path != path || committed.newRev == "" || committed.newRev == committed.oldRev {
		t.Fatalf("commit = %+v", committed)
	}
	if committed.actor != run.sessionID || committed.tool != "write_file" {
		t.Fatalf("commit provenance = %+v", committed)
	}

	// Core reports the file's revision, and the diff of the committed change.
	rev, err := run.r.FileRevision(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if rev != committed.newRev {
		t.Fatalf("revision = %q, event newRev = %q", rev, committed.newRev)
	}
	diff, err := run.r.EditDiff(ctx, path, committed.oldRev, committed.newRev)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+alpha") {
		t.Fatalf("diff does not show the committed line: %q", diff)
	}
	snapshot, err := run.r.EditSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.LeaseCount != 0 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	encoded, _ := json.Marshal(committed)
	t.Logf("EDIT_COMMITTED: %s diff=%q", encoded, diff)
}

// waitDone lets the previous run settle so the next StartAgent is not refused as already running.
func waitDone(t *testing.T, run *editingRun) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		snapshot, err := run.r.GetRunSnapshot(context.Background(), run.sessionID)
		if err == nil && !snapshot.Active {
			return
		}
		select {
		case <-deadline:
			t.Fatal("the run never finished")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// TestEditSnapshotClaimsOnlyWhatCoreAnswered pins HB-03: the snapshot carries the lease count Core
// reported and no workspace-wide capability it never checked. Core's diff needs a revision it still
// holds for one path and it exposes no capability query, so a "diff available" flag could only be an
// assertion; a diff call reports its own refusal instead.
func TestEditSnapshotClaimsOnlyWhatCoreAnswered(t *testing.T) {
	run := openEditingRuntime(t)
	snapshot, err := run.r.EditSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 1 || fields["leaseCount"] == nil {
		t.Fatalf("the snapshot claims more than Core answered: %s", raw)
	}
}
