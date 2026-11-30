package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type countingNoticeProvider struct {
	mu       sync.Mutex
	calls    atomic.Int32
	requests []protocol.ProviderRequest
	reply    string
}

func (p *countingNoticeProvider) Model() string { return "m" }

func (p *countingNoticeProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: p.reply}}, nil
}

type noticeSQLiteStore struct {
	realSQLiteAgentStore
	owner session.RunOwner
}

func (s noticeSQLiteStore) AppendTaskNotices(ctx context.Context, _ string) ([]session.RuntimeRow, session.NoticeBasis, error) {
	return s.s.AppendTaskNotices(ctx, s.owner)
}

// CARBON-FINAL-002: real agent.Loop paths that settle an admitted request to RequestFailed
// before calling Client.Complete (pre-Complete cancellation and ChargeRecovery ErrRecoveryLimit)
// must invoke the provider zero times, unbind the notice ACK atomically in SQLite, and allow
// the next run to redeliver the same logical notification.
func TestPreCompleteFailureSettlesFailedAndUnbindsNoticeAck(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantReason string
	}{
		{name: "cancelled_before_complete", wantReason: reasonCancelled},
		{name: "charge_recovery_limit_before_complete", wantReason: "recovery_not_dispatched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := session.Open(filepath.Join(t.TempDir(), "state"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()

			if err := store.Create(ctx, session.Session{
				ID: "parent-s1", Goal: "check child notice", Status: "created",
			}); err != nil {
				t.Fatal(err)
			}
			if err := store.Create(ctx, session.Session{
				ID: "child-s1", Goal: "child work", Status: "created",
			}); err != nil {
				t.Fatal(err)
			}
			if err := store.AddRelation(ctx, session.Relation{
				ParentSessionID: "parent-s1", ChildSessionID: "child-s1", Kind: "subagent",
			}); err != nil {
				t.Fatal(err)
			}
			done, final := "completed", "child finished cleanly"
			if err := store.Update(ctx, "child-s1", session.Patch{Status: &done, Final: &final}); err != nil {
				t.Fatal(err)
			}
			seedMarks, err := store.TaskNotifications(ctx, "parent-s1")
			if err != nil || len(seedMarks) != 1 {
				t.Fatalf("seed marks: %+v %v", seedMarks, err)
			}
			notifID := seedMarks[0].NotificationID

			// Run 1: trigger pre-Complete failure after AdmitRequest stamped ackRequestId.
			run1Start := session.RunStart{
				RunID: "run-1",
				Input: &protocol.Message{Role: "user", Content: "check notice"},
			}
			if tc.name == "charge_recovery_limit_before_complete" {
				limit := 1
				run1Start.RetryLimit = &limit
			}
			r1, _, err := store.BeginRun(ctx, "parent-s1", run1Start)
			if err != nil {
				t.Fatal(err)
			}
			owner1 := session.RunOwner{SessionID: "parent-s1", RunID: r1.CurrentRunID, Epoch: r1.RunEpoch}

			// For ChargeRecovery limit refusal: exhaust the durable SQLite recovery contract (used==limit==1)
			// so ChargeRecovery returns ErrRecoveryLimit right after AdmitRequest stamps ackRequestId.
			if tc.name == "charge_recovery_limit_before_complete" {
				seq := int64(0)
				if _, err := store.AdmitRequest(ctx, session.RequestAdmission{
					RequestID: "req-prior", SessionID: "parent-s1", RunID: r1.CurrentRunID,
					Step: 0, Attempt: 0, Purpose: session.PurposeMain,
					FirstSeq: &seq, LastSeq: &seq, LineageComplete: true,
				}); err != nil {
					t.Fatal(err)
				}
				if err := store.ChargeRecovery(ctx, owner1, "req-prior"); err != nil {
					t.Fatal(err)
				}
				if err := store.SettleRequest(ctx, "req-prior", session.Settlement{
					To: session.RequestUnknown, Reason: reasonProviderError,
					Retry: &session.RetryObservation{Owner: owner1, Model: testRef, AvailableFailure: true},
				}); err != nil {
					t.Fatal(err)
				}
			}

			prov1 := &countingNoticeProvider{reply: "unexpected"}
			runCtx, cancelRun1 := context.WithCancel(ctx)
			defer cancelRun1()

			var steps []json.RawMessage
			var admittedReqID string
			loop1 := &Loop{
				Store:  noticeSQLiteStore{realSQLiteAgentStore: realSQLiteAgentStore{s: store, steps: &steps}, owner: owner1},
				Tools:  fakeTools{},
				Models: testModels(prov1),
				Emit: func(ev Event) {
					if ev.Type == "llm.request" {
						if id, ok := ev.Data["requestId"].(string); ok {
							admittedReqID = id
						}
						if tc.name == "cancelled_before_complete" {
							// Cancel right after AdmitRequest (which already stamped ackRequestId) and before Client.Complete.
							cancelRun1()
						}
					}
				},
			}

			opts1 := Options{
				RunID:         r1.CurrentRunID,
				RecoveryOwner: owner1,
				Interactive:   true,
				MaxSteps:      2,
				Session:       testRef,
			}
			if tc.name == "charge_recovery_limit_before_complete" {
				opts1.Recovery = Recovery{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxOutage: time.Second}
				// In-memory state allows admission; durable SQLite contract already has used==limit (1/1).
				opts1.RecoveryState = &session.RetryContract{Limit: 2, Used: 0, Pending: true}
			}

			res1, runErr1 := loop1.Run(runCtx, "parent-s1", opts1)
			if runErr1 != nil && tc.name == "charge_recovery_limit_before_complete" {
				// Availability/recovery stop returns an error alongside interrupted status; verify below.
			} else if runErr1 != nil && tc.name == "cancelled_before_complete" {
				// Cancellation returns context.Canceled alongside interrupted status; verify below.
			}
			if res1.Status != StatusInterrupted {
				t.Fatalf("Run1 status = %q, want interrupted (err=%v)", res1.Status, runErr1)
			}
			if got := prov1.calls.Load(); got != 0 {
				t.Fatalf("fake provider was called %d times on %s, want 0", got, tc.name)
			}
			if admittedReqID == "" {
				t.Fatalf("expected llm.request event to capture admitted requestId")
			}

			// Verify the admitted notice-bearing envelope settled to RequestFailed and ACK was unbound.
			env, err := store.Request(ctx, admittedReqID)
			if err != nil {
				t.Fatalf("load admitted envelope %s: %v", admittedReqID, err)
			}
			if env.State != session.RequestFailed || env.Reason != tc.wantReason {
				t.Fatalf("envelope state=%q reason=%q, want failed/%s", env.State, env.Reason, tc.wantReason)
			}
			after1, err := store.TaskNotifications(ctx, "parent-s1")
			if err != nil || len(after1) != 1 {
				t.Fatalf("after1 marks: %+v %v", after1, err)
			}
			if after1[0].AckRequestID != "" || after1[0].Attempts != 1 || after1[0].NotificationID != notifID {
				t.Fatalf("notice ACK not unbound after %s: %+v", tc.name, after1[0])
			}

			// Run 2: redelivers the exact same logical notification and binds the answered request's ACK.
			r2, _, err := store.BeginRun(ctx, "parent-s1", session.RunStart{
				RunID: "run-2",
				Input: &protocol.Message{Role: "user", Content: "continue"},
			})
			if err != nil {
				t.Fatal(err)
			}
			owner2 := session.RunOwner{SessionID: "parent-s1", RunID: r2.CurrentRunID, Epoch: r2.RunEpoch}
			prov2 := &countingNoticeProvider{reply: "received notice cleanly"}
			loop2 := &Loop{
				Store:  noticeSQLiteStore{realSQLiteAgentStore: realSQLiteAgentStore{s: store, steps: &steps}, owner: owner2},
				Tools:  fakeTools{},
				Models: testModels(prov2),
			}
			res2, err := loop2.Run(ctx, "parent-s1", Options{
				RunID:         r2.CurrentRunID,
				RecoveryOwner: owner2,
				Interactive:   true,
				MaxSteps:      2,
				Session:       testRef,
			})
			if err != nil || res2.Status != StatusCompleted {
				t.Fatalf("Run2 failed: status=%q err=%v", res2.Status, err)
			}
			if got := prov2.calls.Load(); got != 1 {
				t.Fatalf("Run2 provider calls = %d, want 1", got)
			}
			sawNotice := false
			for _, m := range prov2.requests[0].Messages {
				if m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, notifID) {
					sawNotice = true
					break
				}
			}
			if !sawNotice {
				t.Fatalf("Run2 provider request did not contain redelivered notice %s", notifID)
			}
			after2, err := store.TaskNotifications(ctx, "parent-s1")
			if err != nil || len(after2) != 1 || after2[0].Attempts != 2 || after2[0].AckRequestID == "" || after2[0].AckRequestID == admittedReqID {
				t.Fatalf("after2 mark not redelivered & re-acknowledged: %+v (oldReq=%s) %v", after2, admittedReqID, err)
			}
		})
	}
}
