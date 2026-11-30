//go:build unix && cgo

package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// R27/R28: the first notice must already exist after the killed owner is
// reconciled, not be reconstructed from the second Run's completed result.
func TestNativeChildCrashAndResumeDeliversBothGenerations(t *testing.T) {
	ctx := context.Background()
	e, s, cmd, _ := killedRecovery(t, "inflight") // waits inside Complete, verifies SIGKILL, then opens a fresh Engine
	parent, child := cmd.ParentID, cmd.ChildID
	marks := func() []taskstate.TaskMark {
		t.Helper()
		m, err := e.store.TaskNotifications(ctx, parent)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := marks()
	if len(first) != 1 || first[0].Source != RelationSubagent || first[0].SourceID != child || first[0].SourceRunID != cmd.RunID || first[0].Generation != 1 || first[0].Status != "interrupted" || first[0].NotificationID == "" || first[0].Attempts != 0 || first[0].AckRequestID != "" || first[0].Disposition != "" {
		t.Fatalf("crash did not publish exactly one pending first generation: %+v", first)
	}
	before := envelopeRows(t, e, child)
	if len(before) != 1 || before[0].RunID != cmd.RunID || before[0].Purpose != session.PurposeMain || before[0].State != "unknown" || before[0].Answered.Valid || before[0].Reason.String != session.ReasonRestartNoAnswer {
		t.Fatalf("killed provider request: %+v", before)
	}
	if _, err := e.ReconcileNativeChild(ctx, parent, child); err != nil {
		t.Fatal(err)
	}
	if got := marks(); !slices.Equal(got, first) {
		t.Fatalf("second reconciliation changed the terminal notice: %+v", got)
	}

	const final = "inventory completed after restart"
	worker := &recordingProvider{final: final}
	bindRef(e, "b0", worker)
	r, err := s.RecoverNativeChild(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, child)
	if r.SessionID != child || r.Epoch != 2 || r.RunID == "" || r.RunID == cmd.RunID || !r.FaultDebit {
		t.Fatalf("recovery receipt: %+v", r)
	}
	pending := marks()
	if len(pending) != 2 || pending[0] != first[0] {
		t.Fatalf("lost or duplicated first terminal generation: %+v", pending)
	}
	m := pending[1]
	if m.Source != RelationSubagent || m.SourceID != child || m.SourceRunID != r.RunID || m.Generation != 2 || m.Status != "completed" || m.NotificationID == "" || m.NotificationID == first[0].NotificationID || m.Attempts != 0 || m.AckRequestID != "" || m.Disposition != "" {
		t.Fatalf("second terminal generation: %+v", m)
	}
	after := envelopeRows(t, e, child)
	if len(worker.requests) != 1 || len(after) != 2 || after[0] != before[0] || after[1].ID == before[0].ID || after[1].Purpose != session.PurposeMain || after[1].RunID != r.RunID || after[1].State != "answered" || !after[1].Answered.Valid {
		t.Fatalf("recovery sent %d calls; envelopes: %+v", len(worker.requests), after)
	}
	if p, err := e.store.Get(ctx, parent); err != nil || p.RunEpoch != 0 || s.Active(parent) || len(envelopeRows(t, e, parent)) != 0 {
		t.Fatalf("child terminal transitions woke idle parent: epoch=%d err=%v", p.RunEpoch, err)
	}

	reader := &recordingProvider{final: "noted"}
	if _, err := e.RunAgent(ctx, parent, AgentOptions{Interactive: true, ModelRef: bindRef(e, "b1", reader)}); err != nil {
		t.Fatal(err)
	}
	parentRequests := envelopeRows(t, e, parent)
	if len(reader.requests) != 1 || len(parentRequests) != 1 || parentRequests[0].Purpose != session.PurposeMain || parentRequests[0].State != "answered" {
		t.Fatalf("explicit parent turn: %d calls, envelopes %+v", len(reader.requests), parentRequests)
	}
	ack, err := e.store.Request(ctx, parentRequests[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	acked := marks()
	if len(acked) != 2 {
		t.Fatalf("ACK changed mark count: %+v", acked)
	}
	for i, m := range acked {
		if m.NotificationID != pending[i].NotificationID || m.SourceRunID != pending[i].SourceRunID || m.AckRequestID != ack.RequestID || m.Attempts != 1 || m.Disposition != "" || !slices.Contains(ack.Refs, "notice:id:"+m.NotificationID) {
			t.Fatalf("mark %d not ACKed by the actual consuming request: %+v", i, m)
		}
	}
	// Check the two identities separately in storage and in the parent's actual
	// request. Two distinct strings alone need not describe two different runs.
	checkNotices := func(where string, messages []protocol.Message) {
		t.Helper()
		seen := 0
		for _, msg := range messages {
			if msg.Origin != protocol.OriginRuntimeNotice {
				continue
			}
			_, body, ok := strings.Cut(msg.Content, "\n")
			var n taskstate.TaskMark
			if !ok || json.Unmarshal([]byte(body), &n) != nil || seen >= len(acked) || n.NotificationID != acked[seen].NotificationID || n.Generation != acked[seen].Generation || n.Status != acked[seen].Status || n.SourceID != child {
				t.Fatalf("%s: unexpected notice at %d: %q", where, seen, msg.Content)
			}
			seen++
		}
		if seen != 2 {
			t.Fatalf("%s: got %d terminal notices, want 2", where, seen)
		}
	}
	parentRows := transcriptRows(t, e, parent)
	checkNotices("transcript", parentRows)
	checkNotices("first parent request", reader.requests[0].Messages)
	childRows := len(transcriptRows(t, e, child))
	for range 2 {
		if again, err := s.RecoverNativeChild(ctx, cmd); err != nil || again != r {
			t.Fatalf("redelivered command: %+v, %v", again, err)
		}
		for i, mark := range acked {
			wantFinal := ""
			if i == 1 {
				wantFinal = final
			}
			v, err := e.InspectTaskResult(ctx, parent, mark.NotificationID)
			if err != nil || v["notificationId"] != mark.NotificationID || v["sessionId"] != child || v["generation"] != mark.Generation || v["status"] != mark.Status || v["final"] != wantFinal {
				t.Fatalf("read generation %d: %+v, %v", i+1, v, err)
			}
		}
	}
	for i := range acked {
		acked[i].Disposition = "read"
	}
	if got := marks(); !slices.Equal(got, acked) {
		t.Fatalf("repeat read/command changed more than disposition: %+v", got)
	}
	if len(transcriptRows(t, e, parent)) != len(parentRows) || len(transcriptRows(t, e, child)) != childRows || !slices.Equal(envelopeRows(t, e, child), after) || !slices.Equal(envelopeRows(t, e, parent), parentRequests) || len(worker.requests) != 1 || len(reader.requests) != 1 {
		t.Fatal("repeat read/command appended transcript rows or sent more requests")
	}
}
