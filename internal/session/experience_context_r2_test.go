package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestP3R2BoundedExperienceExecutedPostureAndSentinel(t *testing.T) {
	ctx := context.Background()
	s, _ := maintenanceStore(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"eligible", "disabled", "legacy", "unstarted", "enabled-child"} {
		createSession(t, s, id, "")
	}
	exec("INSERT INTO session_checkpoints(session_id,seq,at,reason,json) VALUES (?,0,?,'agent.start',?)", "eligible", stamp(t0), `{"runId":"test-run","cognition":{"sessionId":"eligible","runId":"test-run","requested":"enabled","enabled":true}}`)
	exec("INSERT INTO session_checkpoints(session_id,seq,at,reason,json) VALUES (?,0,?,'agent.start',?)", "disabled", stamp(t0), `{"runId":"other-run","cognition":{"sessionId":"disabled","runId":"other-run","requested":"disabled","enabled":false}}`)
	exec("INSERT INTO session_checkpoints(session_id,seq,at,reason,json) VALUES (?,0,?,'agent.start',?)", "legacy", stamp(t0), `{"runId":"legacy-run"}`)
	exec("INSERT INTO session_checkpoints(session_id,seq,at,reason,json) VALUES (?,0,?,'agent.start',?)", "enabled-child", stamp(t0), `{"runId":"child-run","cognition":{"sessionId":"enabled-child","runId":"child-run","requested":"enabled","enabled":true}}`)
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "disabled", ChildSessionID: "unstarted", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRelation(ctx, Relation{ParentSessionID: "disabled", ChildSessionID: "enabled-child", Kind: "subagent"}); err != nil {
		t.Fatal(err)
	}
	reader := knowledge.Reader{OwnerID: "owner", ProjectID: "project", WorkspaceID: "workspace", SessionID: "eligible"}
	for _, id := range []string{"disabled", "legacy", "unstarted", "enabled-child"} {
		rd := reader
		rd.SessionID = id
		if ns, more, err := s.ExperienceContextBounded(ctx, rd); !errors.Is(err, ErrRunCognitionDisabled) || len(ns) != 0 || more {
			t.Fatalf("%s: page %d more %v error %v", id, len(ns), more, err)
		}
	}
	src := knowledge.SourceRef{Kind: knowledge.KindSession, ID: "eligible", SessionID: "eligible", RunID: "test-run", Digest: knowledge.Digest("fixture"), Scope: "project", Sensitivity: knowledge.SensitivitySession, Provenance: knowledge.ProvenanceRuntime}
	xp := knowledge.Experience{
		Origin:            knowledge.ExperienceOrigin{Source: src, TaskRef: "task_state:eligible@0", Outcome: "completed", CompletedAt: t0},
		Definition:        knowledge.ExperienceProposal{ProblemPattern: "report unavailable", ProblemType: "configuration", Context: "test workspace", Preconditions: []knowledge.Assertion{{Kind: knowledge.AssertConfigValue, Target: "config/app.yaml", Key: "port", Value: "8080"}}, Strategy: []string{"update configured port"}, ExpectedOutcome: knowledge.Assertion{Kind: knowledge.AssertFileExists, Target: "build/report", Value: "present"}, ExpectedResult: "passed"},
		DefinitionVersion: 1, State: knowledge.ExperienceCandidate, Uncertainty: knowledge.ExperienceUncertainty, CreatedAt: t0,
	}
	xp.Confidence = xp.ConditionalConfidence()
	insert := func(i int) {
		n := knowledge.Node{ID: fmt.Sprintf("observation-%03d", i), Version: 1, SessionID: "eligible", Kind: "experience", Title: "fixture report", Status: "active", Scope: knowledge.Scope{Kind: knowledge.ScopeProject, OwnerID: "owner", ProjectID: "project"}, Times: knowledge.Times{RecordedAt: t0}, Sources: []knowledge.SourceRef{src}, Experience: &xp}
		if err := n.Validate(); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO cognition_nodes(id,version,session_id,project_id,kind,created_at,json) VALUES(?,1,'eligible','project','experience',?,?)", n.ID, stamp(t0), string(raw))
		exec("INSERT INTO derived_origins(session_id,kind,target_ref,source_kind,source_ref,origin_class,lineage_complete,created_at,updated_at) VALUES ('eligible','artifact',?,'session','eligible','agent_generated',1,?,?)", "cognition:"+n.ID, stamp(t0), stamp(t0))
	}
	for i := 0; i < 128; i++ {
		insert(i)
	}
	for i := 128; i <= 129; i++ {
		ns, more, err := s.ExperienceContextBounded(ctx, reader)
		if err != nil || len(ns) != 128 || more != (i == 129) {
			t.Fatalf("source count %d: page %d more %v error %v", i, len(ns), more, err)
		}
		for j, n := range ns {
			if n.ID != fmt.Sprintf("observation-%03d", j) {
				t.Fatalf("offset %d: %s", j, n.ID)
			}
		}
		if i == 128 {
			insert(128)
		}
	}
}

func TestP3R2ContextWindowMalformedLegacyScalars(t *testing.T) {
	ctx := context.Background()
	s, _ := maintenanceStore(t)
	createSession(t, s, "window", "")
	_, err := s.db.ExecContext(ctx, "INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES ('window',1,?,'context_reset',?)", stamp(t0), `{"windowStartSeq":"not an integer"}`)
	if err != nil {
		t.Fatal(err)
	}
	seq := int64(0)
	if _, err := s.AdmitRequest(ctx, RequestAdmission{SessionID: "window", RunID: "run", RequestID: "req", Step: 1, Purpose: PurposeMain, FirstSeq: &seq, LastSeq: &seq, LineageComplete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendAnswered(ctx, "window", "req", protocol.Message{Role: "assistant", Content: "sample"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendStep(ctx, "window", 1, json.RawMessage(`{"projection":{"requestId":"req","mode":"full"},"window":{"dropped":"2","tokens":21.5}}`)); err != nil {
		t.Fatal(err)
	}
	out, err := s.ReadContextWindowSample(ctx, "window")
	if err != nil || !out.StepRowExists || out.LinkedRequestID != "req" || out.ResetFloor.Valid || out.WindowFloor != -1 || out.DroppedGroups.Valid || out.Used.Valid {
		t.Fatalf("%+v: %v", out, err)
	}
}

func TestP3CR3ContextWindowNonObjectAndCorruptJSON(t *testing.T) {
	ctx := context.Background()
	s, _ := maintenanceStore(t)
	cases := []struct {
		id        string
		taskState string
		stepJSON  string
	}{
		{id: "corrupt-step-array-state", taskState: `[]`, stepJSON: `{corrupt`},
		{id: "array-step-null-state", taskState: `null`, stepJSON: `[]`},
	}
	for _, tc := range cases {
		createSession(t, s, tc.id, "")
		if _, err := s.db.ExecContext(ctx, "INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES (?,1,?,'context_reset',?)", tc.id, stamp(t0), tc.taskState); err != nil {
			t.Fatalf("%s task_states insert: %v", tc.id, err)
		}
		seq := int64(0)
		reqID := "req-" + tc.id
		if _, err := s.AdmitRequest(ctx, RequestAdmission{SessionID: tc.id, RunID: "run", RequestID: reqID, Step: 1, Purpose: PurposeMain, FirstSeq: &seq, LastSeq: &seq, LineageComplete: true}); err != nil {
			t.Fatalf("%s admit: %v", tc.id, err)
		}
		if _, err := s.AppendAnswered(ctx, tc.id, reqID, protocol.Message{Role: "assistant", Content: "sample"}); err != nil {
			t.Fatalf("%s answer: %v", tc.id, err)
		}
		if _, err := s.db.ExecContext(ctx, "INSERT INTO agent_steps(session_id,step,json) VALUES (?,1,?)", tc.id, tc.stepJSON); err != nil {
			t.Fatalf("%s agent_steps insert: %v", tc.id, err)
		}
		out, err := s.ReadContextWindowSample(ctx, tc.id)
		if err != nil {
			t.Fatalf("%s ReadContextWindowSample returned error (must degrade cleanly): %v", tc.id, err)
		}
		if out.StateVersion != 1 || out.WindowFloor != -1 || out.ResetFloor.Valid {
			t.Fatalf("%s non-object task_state produced wrong floor: %+v", tc.id, out)
		}
		if !out.StepRowExists || out.LinkedRequestID != "" || out.Mode != "" || out.Budget != "" || out.DroppedGroups.Valid || out.Used.Valid {
			t.Fatalf("%s corrupt/non-object agent_steps did not degrade cleanly: %+v", tc.id, out)
		}
	}
}
