package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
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
			replyToolCall(w, fmt.Sprintf("write-%d", n), "write_file", `{"path":"a.txt","content":"alpha\n"}`)
			return
		}
		replyText(w, "done")
	}))
	t.Cleanup(server.Close)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	run.r = newTestRuntime(t)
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
// Core put in Data.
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

// waitEditEvent reads the Hub event stream until the wanted edit event arrives.
func waitEditEvent(t *testing.T, events <-chan HostEvent, kind string, timeout time.Duration) (editEvent, bool) {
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

	client := run.r.host.client
	lease, err := client.AcquireWriteFileLease(ctx, hostapi.WriteFileLeaseAcquireRequest{Scope: client.Workspace(), Path: path, TTLSeconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	leases, err := run.r.WriteLeases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 1 || !strings.HasSuffix(leases[0].Target, "a.txt") || leases[0].Expires.IsZero() {
		t.Fatalf("lease list = %+v", leases)
	}

	events := make(chan HostEvent, 256)
	stop, err := run.r.SubscribeHubEvents(ctx, run.sessionID, "", 256, func(n HubEventNotice) {
		for _, e := range n.Events {
			select {
			case events <- e:
			default:
			}
		}
	})
	if err != nil {
		t.Fatalf("subscribe hub events: %v", err)
	}
	defer stop()
	if _, err = run.r.StartAgent(ctx, run.sessionID, AgentConfig{Policy: "full", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	conflict, seen := waitEditEvent(t, events, "edit.conflict", 20*time.Second)
	if !seen {
		t.Fatal("the lease conflict never reached the Desktop subscriber")
	}
	// The Host lease list returns a display holder while Core's edit.conflict event carries the raw lease holder token.
	if conflict.path != path || conflict.holder == "" || conflict.code == "" {
		t.Fatalf("conflict = %+v", conflict)
	}
	if conflict.actor != run.sessionID || conflict.tool != "write_file" {
		t.Fatalf("conflict provenance = %+v", conflict)
	}
	if conflict.hint == "" {
		t.Fatalf("conflict without a hint: %+v", conflict)
	}

	// The holder releases; the agent's next write commits and carries both revisions.
	if err = run.r.ReleaseWriteLease(ctx, ReleaseWriteLeaseRequest{LeaseID: lease.LeaseID}); err != nil {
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
	leases, err = run.r.WriteLeases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 0 {
		t.Fatalf("live write leases after the committed edit = %+v", leases)
	}
	encoded, _ := json.Marshal(committed)
	t.Logf("EDIT_COMMITTED: %s diff=%q", encoded, diff)
}

// waitDone lets the previous run settle so the next StartAgent is not refused as already running.
func waitDone(t *testing.T, run *editingRun) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		run.r.mu.RLock()
		h := run.r.host
		run.r.mu.RUnlock()
		if h != nil {
			v, err := h.client.GetExecution(context.Background(), run.sessionID)
			if err == nil && !v.ActiveHere {
				return
			}
		}
		select {
		case <-deadline:
			t.Fatal("the run never finished")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
