package session

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestH07FenceAfterAnswerRetiresOnlyProbeStructure(t *testing.T) {
	ctx, s := t.Context(), provStore(t)
	owner := contextRun(t, s, "reader")
	before := markCommit(t, s, prepareMark(t, s, owner, "open", "inspect"))
	if _, err := answer(t, s, "reader", "final", 0, assistant("done")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeSession(ctx, "reader", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	close := ContextMark{Kind: "close", OpenSeq: 1, From: 1, Through: 2, Outcome: "abandoned"}
	fold := close
	fold.Kind, fold.Anchor, fold.WitnessJSON = "fold", "private anchor", json.RawMessage(`{"unknown":0}`)
	change := ContextChange{Expected: before.Revision, Cause: "finish:3", Marks: []ContextMark{close, fold}}
	finish := func(run RunOwner) error {
		return s.Update(ctx, "reader", Patch{Owner: &run, Status: ptr("completed"), Final: ptr("done"), Abandon: &change})
	}
	stale := owner
	stale.Epoch++
	if err := finish(stale); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("stale owner: %v", err)
	}
	change.Expected--
	if err := finish(owner); !errors.Is(err, ErrContextConflict) {
		t.Fatalf("stale marks: %v", err)
	}
	change.Expected++
	if err := finish(owner); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "reader")
	if err != nil || got.Status != "completed" || got.Final == nil || *got.Final != "done" {
		t.Fatalf("terminal answer not durable: status=%s err=%v", got.Status, err)
	}
	if state := markState(t, s, "reader"); len(state.Open) != 0 || len(state.Folds) != 0 || state.Revision != before.Revision+1 {
		t.Fatalf("fence must allow only a structural close: %+v", state)
	}
	if count(t, s, `SELECT count(*) FROM session_context_marks WHERE session_id='reader' AND kind='close'
		AND outcome='abandoned' AND goal='' AND finding='' AND anchor='' AND witness_json='{}' AND source_count=0`) != 1 {
		t.Fatal("fenced close retained certificate data or source references")
	}
}
