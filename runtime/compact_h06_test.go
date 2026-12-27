package runtime

import (
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

func TestH06ExpansionInvalidatesSampledHold(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, modelConfig(`"title":{"enabled":false}`))
	e := openTestEngine(t)
	id := newTestSession(t, e, "expand before compact").ID
	compactHistory(t, e, id, 26)
	if _, err := e.SetContextSpace(ctx, id, 12000); err != nil {
		t.Fatal(err)
	}
	ref := bindRef(e, "c", &threadProvider{})
	if r := run(t, e, id, AgentOptions{ModelRef: ref, Input: "continue", Interactive: true, ToolAllowlist: []string{"read_file"}}); r.Status != "completed" {
		t.Fatal(r.Status)
	}
	sample, err := e.store.ReadContextWindowSample(ctx, id)
	if err != nil || projectContextWindow(sample, false).SampleStatus != "available" || !sample.FirstSeq.Valid || sample.FirstSeq.Int64 <= sample.WindowFloor {
		t.Fatalf("missing answered narrow sample: first=%v floor=%d err=%v", sample.FirstSeq, sample.WindowFloor, err)
	}
	if _, err := e.SetContextSpace(ctx, id, 0); err != nil {
		t.Fatal(err)
	}
	report, err := e.CompactContext(ctx, id, ref)
	if err != nil || report.Method != "trim" || report.FirstSeq >= sample.FirstSeq.Int64 || report.FirstSeq <= sample.WindowFloor {
		t.Fatalf("sampled soft hold became durable: sample=%d report=%+v err=%v", sample.FirstSeq.Int64, report, err)
	}
	state, err := e.loadTaskState(ctx, id)
	if err != nil || state.WorkingTokens != 0 || state.WindowStartSeq != report.FirstSeq {
		t.Fatalf("incorrect committed expansion: working=%d floor=%d err=%v", state.WorkingTokens, state.WindowStartSeq, err)
	}
	if again, err := e.CompactContext(ctx, id, ref); err != nil || again.Method != "" || again.FirstSeq != report.FirstSeq {
		t.Fatalf("second compact reinstated the old sample before inbox consumption: %+v err=%v", again, err)
	}
}

func TestH06CompactUsesPendingSpaceAndPreservesInbox(t *testing.T) {
	ctx := t.Context()
	useGlobalConfig(t, modelConfig(`"title":{"enabled":false}`))
	e := openTestEngine(t)
	for _, tc := range []struct {
		name            string
		stored, pending int
	}{
		{"shrink", 0, 8000},
		{"auto", 8000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := newTestSession(t, e, "manual compaction").ID
			compactHistory(t, e, id, 22)
			version, err := e.putTaskState(ctx, id, taskstate.ReasonUser, taskstate.State{WorkingTokens: tc.stored}, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.SetContextSpace(ctx, id, 16000); err != nil {
				t.Fatal(err)
			}
			brief := "apply at the next run"
			if _, err := e.EditTaskState(ctx, id, TaskStateEdit{Brief: &brief}); err != nil {
				t.Fatal(err)
			}
			child := newTestSession(t, e, "child").ID
			if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: id, ChildSessionID: child, Kind: RelationSubagent}); err != nil {
				t.Fatal(err)
			}
			status := "completed"
			if err := e.store.Update(ctx, child, session.Patch{Status: &status}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.SetContextSpace(ctx, id, tc.pending); err != nil {
				t.Fatal(err)
			}
			before, err := e.TaskState(ctx, id)
			if err != nil || before.PendingEdits != 3 || len(before.Notifications) != 1 {
				t.Fatalf("missing queued edits or notice: %+v, %v", before, err)
			}
			estimate, err := e.EstimateContextWindow(ctx, id, "test/c")
			if err != nil || estimate <= 0 || (estimate <= 7488) != (tc.pending == 8000) {
				t.Fatalf("estimate=%d, %v", estimate, err)
			}
			if report, err := e.CompactContextWith(ctx, id, "test/c", "remote", ""); err != nil || report.Method != "" {
				t.Fatalf("expected no-op: %+v, %v", report, err)
			}
			if state, err := e.loadTaskState(ctx, id); err != nil || state.Version != version || state.WorkingTokens != tc.stored {
				t.Fatalf("preview or no-op committed an edit: %+v, %v", state, err)
			}
			report, err := e.CompactContextWith(ctx, id, "test/c", "", "")
			if err != nil || report.Method != "trim" || report.FirstSeq <= 0 || report.After >= report.Before ||
				tc.pending == 8000 && report.After > 7488*3/10 || tc.pending == 0 && report.After < 12000 {
				t.Fatalf("wrong cut for pending W=%d: %+v, %v", tc.pending, report, err)
			}
			state, err := e.loadTaskState(ctx, id)
			if err != nil || state.Version != version+1 || state.WorkingTokens != tc.pending || state.WindowStartSeq != report.FirstSeq || state.Brief != "" {
				t.Fatalf("incorrect durable state: %+v, %v", state, err)
			}
			after, err := e.TaskState(ctx, id)
			if err != nil || after.PendingEdits != before.PendingEdits || after.State.Brief != brief || !reflect.DeepEqual(after.Notifications, before.Notifications) {
				t.Fatalf("maintenance changed the inbox: %+v, %v", after, err)
			}
		})
	}
}
