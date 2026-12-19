package backend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Workpack B3: EventsHistory MUST enforce the exact same required-unknown event classification
// as SubscribeHubEvents (hostclient.Tracker). A durable event whose type Desktop does not know
// and whose Host class is required/unpublished MUST fail closed (never return a page whose cursor
// callers could advance past). Unknown optional/hint events remain allowed; newer cursor schema
// and envelope schema fail closed.
func TestR3B3_EventsHistoryRefusesUnknownRequiredEvent(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()

	sess, err := r.CreateSession(ctx, "history required unknown check")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, sess.ID, AgentConfig{
		Policy: "workspace", MaxSteps: 2,
	}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)

	// Baseline: Desktop knows all emitted session events -> EventsHistory succeeds.
	page, err := r.EventsHistory(ctx, sess.ID, "", 100)
	if err != nil {
		t.Fatalf("baseline EventsHistory: %v", err)
	}
	var requiredType, optionalType string
	for _, ev := range page.Events {
		cls := hostapi.EventClassOf(ev.Type)
		if requiredType == "" && cls == hostapi.EventClassRequired {
			requiredType = ev.Type
		}
		if optionalType == "" && cls == hostapi.EventClassOptional {
			optionalType = ev.Type
		}
	}
	if requiredType == "" || optionalType == "" {
		t.Fatalf("expected both required and optional durable events in session history, got required=%q optional=%q events=%d", requiredType, optionalType, len(page.Events))
	}

	// Unknown optional event is allowed (matches hostclient.Tracker ActionRefresh).
	r.mu.Lock()
	r.eventKnown = func(eventType string) bool {
		if eventType == optionalType {
			return false
		}
		return desktopKnowsEvent(eventType)
	}
	r.mu.Unlock()
	if optPage, err := r.EventsHistory(ctx, sess.ID, "", 100); err != nil || len(optPage.Events) == 0 {
		t.Fatalf("EventsHistory with unknown optional event %q failed: err=%v events=%d", optionalType, err, len(optPage.Events))
	}

	// Unknown required event MUST fail closed with ErrEventTypeUnsupported and empty cursor.
	r.mu.Lock()
	r.eventKnown = func(eventType string) bool {
		if eventType == requiredType {
			return false
		}
		return desktopKnowsEvent(eventType)
	}
	r.mu.Unlock()
	if badPage, err := r.EventsHistory(ctx, sess.ID, "", 100); !errors.Is(err, ErrEventTypeUnsupported) || badPage.NextCursor != "" || len(badPage.Events) != 0 {
		t.Fatalf("EventsHistory with unknown required event %q = (%+v, %v), want ErrEventTypeUnsupported with empty page", requiredType, badPage, err)
	}

	// Direct validator checks: unpublished type and newer cursor schema fail closed.
	unpublished := hostapi.EventsHistoryPage{
		CursorSchema: hostapi.CursorSchemaV11,
		Events: []hostapi.EventEnvelope{{
			ID: "e-unpub", Type: "future.unpublished.state", SchemaVersion: 1,
			Reliability: hostapi.ReliabilityDurable, Cursor: "c1",
		}},
	}
	if err := validateHistoryPage(unpublished, desktopKnowsEvent); !errors.Is(err, ErrEventTypeUnsupported) {
		t.Fatalf("unpublished unknown type err=%v, want ErrEventTypeUnsupported", err)
	}
	futureCursor := hostapi.EventsHistoryPage{
		CursorSchema: hostapi.CursorSchemaV11 + 1,
		Events: []hostapi.EventEnvelope{{
			ID: "e-ok", Type: "session.start", SchemaVersion: 1,
			Reliability: hostapi.ReliabilityDurable, Cursor: "c1",
		}},
	}
	if err := validateHistoryPage(futureCursor, desktopKnowsEvent); !errors.Is(err, ErrEventCursorSchemaUnsupported) {
		t.Fatalf("future cursor schema err=%v, want ErrEventCursorSchemaUnsupported", err)
	}
}

// Workpack B5: Verify Core 9ccc200's actual WorkerMessage ACK contract.
// Sending a worker message yields seq=1 with delivery="queued". Calling AckWorkerMessages updates
// delivery="acked" IN PLACE without changing seq: WorkerMessages(after=1) returns empty, whereas
// WorkerMessages(after=0) returns the updated delivery="acked" & ackedAt from Core's public API.
func TestR3B5_RealCoreWorkerMessageAckReflectsOnReread(t *testing.T) {
	workspace := setupGitWorkspace(t)
	provider := &taskProvider{}
	r := openChecksWorkspace(t, workspace, provider.serve)
	ctx := context.Background()

	parent, err := r.CreateSession(ctx, "worker msg ack parent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ContinueAgent(ctx, parent.ID, "propose a task", AgentConfig{
		Policy: "read-only", MaxSteps: 4, Delegation: "propose",
	}); err != nil {
		t.Fatal(err)
	}
	waitSessionsIdle(t, r, parent.ID)

	info, err := r.TaskState(ctx, parent.ID)
	if err != nil || len(info.State.Tasks) != 1 {
		t.Fatalf("expected 1 proposed task: %+v %v", info.State.Tasks, err)
	}
	started, err := r.StartProposedTask(ctx, parent.ID, info.State.Tasks[0].ID)
	if err != nil || started.SessionID == "" {
		t.Fatalf("StartProposedTask: %+v %v", started, err)
	}
	workerID := started.SessionID
	waitSessionsIdle(t, r, workerID)

	sent, err := r.SendWorkerMessage(ctx, parent.ID, workerID, "msg-ack-1", "please check")
	if err != nil {
		t.Fatalf("SendWorkerMessage: %v", err)
	}
	if sent.Seq <= 0 || sent.Delivery != "queued" {
		t.Fatalf("initial sent message = %+v, want seq>0 delivery=queued", sent)
	}

	r.mu.RLock()
	eng := r.engine
	r.mu.RUnlock()
	if _, err := eng.AckWorkerMessages(ctx, parent.ID, workerID, sent.Seq); err != nil {
		t.Fatalf("AckWorkerMessages: %v", err)
	}

	for i := range 50 {
		if _, err := r.SendWorkerMessage(ctx, parent.ID, workerID, fmt.Sprintf("additional-%02d", i), "review this"); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.WorkerMessages(ctx, parent.ID, "")
	if err != nil || !first.HasMore || first.Cursor == "" || len(first.Messages) != 50 || first.Messages[0].ID != sent.ID || first.Messages[0].Delivery != "acked" || first.Messages[0].AckedAt == nil {
		t.Fatalf("Hub message first page: %+v, %v", first, err)
	}
	// Re-reading the last page uses the same opaque input token, since the Host returns no successor.
	reread, err := r.WorkerMessages(ctx, parent.ID, first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if reread.HasMore || reread.Cursor != "" || len(reread.Messages) != 1 || reread.Messages[0].ID != "additional-49" || reread.Messages[0].ReceivedAt != nil {
		t.Fatalf("worker message continuation: %+v", reread)
	}
	other, err := r.CreateSession(ctx, "different scope")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.WorkerMessages(ctx, other.ID, first.Cursor); hostCode(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("the Host reused a cursor in a different root: %v", err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	if page, err := r.WorkerMessages(ctx, parent.ID, first.Cursor); hostCode(err) != hostapi.CodePermissionDenied || len(page.Messages) != 0 {
		t.Fatalf("revoked Hub messages read returned %+v, %v", page, err)
	}
	_ = lcx.HubVerbSteer
}
