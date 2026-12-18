package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/workflow"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestP3R2ContextWindowProofEdges(t *testing.T) {
	ni := func(i int64) sql.NullInt64 { return sql.NullInt64{Int64: i, Valid: true} }
	s := session.ContextWindowSample{RequestID: "req", RunID: "run", CurrentRunID: "run", Status: "running", Step: ni(1), AnswerRetained: true, AnsweredSeq: ni(5)}
	if v := projectContextWindow(s, true); v.SampleStatus != "pending_record" {
		t.Fatalf("missing live step: %+v", v)
	}
	s.StepRowExists = true
	s.LinkedRequestID = "different"
	if v := projectContextWindow(s, true); v.SampleStatus != "unknown" {
		t.Fatalf("mismatched step: %+v", v)
	}
	s.LinkedRequestID = s.RequestID
	s.Mode = "full"
	s.Used = ni(40)
	s.Budget = `{"version":1,"contextLimit":100,"limitSource":"default","outputReserve":10,"effectiveMargin":10,"usableLimit":80,"windowStartSeq":0,"system":10,"state":10,"tools":10,"history":10}`
	if v := projectContextWindow(s, true); v.SampleStatus != "available" || v.SampleRelation != "unknown" || v.Occupancy != nil {
		t.Fatalf("state-free sample: %+v", v)
	}
	s.StateVersion = 1
	if v := projectContextWindow(s, true); v.SampleRelation != "current_window" || v.Occupancy == nil || *v.Occupancy != 0.5 {
		t.Fatalf("control: %+v", v)
	}
	for _, floor := range []int64{1, 6} {
		s.WindowFloor = floor
		if v := projectContextWindow(s, true); v.SampleRelation != "prior_window" || v.Occupancy != nil || v.LastReset != nil {
			t.Fatalf("floor %d: %+v", floor, v)
		}
	}
}

func TestP3R2VerificationMissingRecordWithIncompleteClaims(t *testing.T) {
	for _, status := range []verify.ClaimStatus{verify.ClaimProposed, verify.ClaimRejected, verify.ClaimConfirmed} {
		s := taskstate.State{Claims: []verify.Claim{{Required: true, Status: status, Fingerprint: "old", Source: verify.ClaimSource{Kind: verify.SourceKindUser}}}}
		if v := projectVerificationObservation(s, "now"); v.Claims.Complete || v.VerifiedNow == nil || *v.VerifiedNow || v.RecordStatus != "unknown" {
			t.Fatalf("%s: %+v", status, v)
		}
	}
}

func TestP3R2ContextGraphReadsWithExecutedPosture(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "controlled context read"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ObserveContextGraph(ctx, h.ID, true, "scope"); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("active feature alone provided a posture: %v", err)
	}
	const run = "context-test-run"
	admission, err := e.store.AdmitRun(ctx, h.ID, run, CognitionEnabled, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.BeginRun(ctx, h.ID, session.RunStart{RunID: run, Admission: &admission}); err != nil {
		t.Fatal(err)
	}
	v, err := e.ObserveContextGraph(ctx, h.ID, true, "scope")
	if err != nil || v.ExperienceStatus != "included" || v.AlertCoverage != "complete_for_snapshot" || len(v.Nodes) != 1 {
		t.Fatalf("explicit executed posture: %+v %v", v, err)
	}
}

func TestP3R2ContextGraphRetainsCounterexamplesAtBothCaps(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "context capacity"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.loadTaskState(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxAttentionItems; i++ {
		s.Claims = append(s.Claims, verify.Claim{ID: fmt.Sprintf("claim-%d", i), Required: true, Status: verify.ClaimProposed})
	}
	notes := make([]ThreadNote, MaxContextNodes)
	for i := range notes {
		notes[i].ID = fmt.Sprintf("note-%d", i)
	}
	p := contextProjectionOptions{includeExperience: true, locators: []knowledge.Node{{ID: "retained", SessionID: h.ID, Version: 1, Experience: &knowledge.Experience{State: knowledge.ExperienceNeedsRevision, Origin: knowledge.ExperienceOrigin{Source: knowledge.SourceRef{SessionID: h.ID}}}}}}
	graph, err := e.contextGraphSelected(ctx, h.ID, s, notes, &p)
	if err != nil {
		t.Fatal(err)
	}
	v, err := projectContextGraph(graph, p, "test key")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Nodes) != MaxContextNodes || len(v.Attention) != MaxAttentionItems || !v.Truncated || !p.nodeTruncated || v.AlertCoverage != "partial" {
		t.Fatalf("bounds: nodes %d attention %d truncated %v partial %v", len(v.Nodes), len(v.Attention), v.Truncated, v.PartialReasons)
	}
	got := v.Attention[0]
	if got.Reason != "experience_counterexample" || got.NodeID != v.Nodes[1].ID || v.Nodes[1].LabelCode != "experience_counterexample" {
		t.Fatalf("alert/item link %+v and node %+v", got, v.Nodes[1])
	}
}

func TestP3R2ContextGraphPublicStatuses(t *testing.T) {
	for _, tc := range [][3]string{
		{"verification", "proposed", "proposed"},
		{"verification", "invalidated", "invalidated"},
		{"tool", "outcome_unknown", "outcome_unknown"},
		{"delivery", DeliveryUnavailable, "unavailable"},
		{"delivery", "future", "unknown"},
		{"workflow", "waiting_gate", "waiting_gate"},
		{"workflow", "ready_to_finish", "ready_to_finish"},
	} {
		if got := publicContextStatus(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%v: %s", tc, got)
		}
	}
}

func TestP3CR3WorkflowStatusesAndLegacyJSONWindow(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "workflow statuses"})
	if err != nil {
		t.Fatal(err)
	}
	base, err := e.loadTaskState(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"waiting_gate", "ready_to_finish"} {
		st := base
		st.Workflow = &workflow.Snapshot{CurrentAction: "review", Status: want}
		var opts contextProjectionOptions
		graph, err := e.contextGraphSelected(ctx, h.ID, st, nil, &opts)
		if err != nil {
			t.Fatalf("status %s graph: %v", want, err)
		}
		view, err := projectContextGraph(graph, opts, "test key")
		if err != nil {
			t.Fatalf("status %s project: %v", want, err)
		}
		found := false
		for _, n := range view.Nodes {
			if n.Kind == "workflow" {
				found = true
				if n.Status != want {
					t.Fatalf("workflow node status=%q, want %q", n.Status, want)
				}
			}
		}
		if !found {
			t.Fatalf("workflow node missing for status %q", want)
		}
	}

	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tc := range []struct {
		name      string
		taskState string
		stepJSON  string
	}{
		{name: "corrupt_step_array_state", taskState: `[]`, stepJSON: `{corrupt`},
		{name: "array_step_null_state", taskState: `null`, stepJSON: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, err := e.NewSession(ctx, SessionOptions{Goal: tc.name})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES(?,1,'2026-12-17T00:00:00Z','context_reset',?)`, sess.ID, tc.taskState); err != nil {
				t.Fatal(err)
			}
			seq := int64(0)
			reqID := "req-" + tc.name
			if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: sess.ID, RunID: "r1", RequestID: reqID, Step: 1, Purpose: session.PurposeMain, FirstSeq: &seq, LastSeq: &seq, LineageComplete: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.store.AppendAnswered(ctx, sess.ID, reqID, protocol.Message{Role: "assistant", Content: "ok"}); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO agent_steps(session_id,step,json) VALUES(?,1,?)`, sess.ID, tc.stepJSON); err != nil {
				t.Fatal(err)
			}
			w, err := e.ObserveContextWindow(ctx, sess.ID)
			if err != nil {
				t.Fatalf("ObserveContextWindow failed on legacy JSON: %v", err)
			}
			if w.SampleStatus != "unknown" || w.SampleRelation != "unknown" || w.Occupancy != nil {
				t.Fatalf("unexpected context window degradation: %+v", w)
			}
		})
	}
}
