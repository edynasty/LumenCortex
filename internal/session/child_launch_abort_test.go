package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestChildLaunchAbortPersistsObligationAndFencesScheduling(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), ".lumencortex")
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{ID: "parent_1", Goal: "parent", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{
		ID:     "child_1",
		Goal:   "child",
		Status: "created",
		Metadata: json.RawMessage(`{
			"subagent": {"parentSessionId": "parent_1", "mode": "execution"},
			"runtime": {"kind": "worktree_provisioning", "provisioning": true, "path": "/wt/child_1", "branch": "lumencortex/child_1", "owner": "child_1"}
		}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddRelation(ctx, Relation{
		ParentSessionID: "parent_1",
		ChildSessionID:  "child_1",
		Kind:            "execution",
		Metadata:        json.RawMessage(`{"taskId":"t1"}`),
	}); err != nil {
		t.Fatal(err)
	}

	// Record launch abort while unstarted; must preserve $.runtime untouched.
	want := ChildLaunchAbort{
		SessionID:                      "child_1",
		ParentSessionID:                "parent_1",
		Stage:                          ChildLaunchAbortStageProvisionBinding,
		Cause:                          "binding refused",
		CleanupError:                   "worktree auto move unsupported",
		WorktreePath:                   "/wt/child_1",
		Branch:                         "lumencortex/child_1",
		Base:                           "abc123",
		Head:                           "abc123",
		CheckoutCreated:                true,
		BindingCommitted:               false,
		RequiresLocalDisposal:          true,
		RequiresRegistrationResolution: true,
		RecommendedCleanup:             "dispose_checkout_and_registration_locally_then_discard_keep_branch",
	}
	if err := store.RecordChildLaunchAbort(ctx, want); err != nil {
		t.Fatalf("RecordChildLaunchAbort: %v", err)
	}

	// Write >205 ordinary checkpoints to prove pruneCheckpoints preserves child.launch_aborted.
	for i := range 205 {
		if _, err := store.AppendCheckpoint(ctx, "child_1", "note", map[string]int{"i": i}); err != nil {
			t.Fatalf("AppendCheckpoint %d: %v", i, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify durability, runtime preservation, and scheduling fence.
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	got, err := reopened.ChildLaunchAbort(ctx, "child_1")
	if err != nil {
		t.Fatalf("ChildLaunchAbort after reopen: %v", err)
	}
	if got == nil {
		t.Fatal("ChildLaunchAbort returned nil after reopen")
	}
	if got.SessionID != want.SessionID || got.ParentSessionID != want.ParentSessionID || got.Stage != want.Stage ||
		got.WorktreePath != want.WorktreePath || got.Branch != want.Branch || !got.CheckoutCreated ||
		!got.RequiresLocalDisposal || !got.RequiresRegistrationResolution || got.RecommendedCleanup != want.RecommendedCleanup ||
		got.AbortedAt.IsZero() {
		t.Fatalf("persisted ChildLaunchAbort mismatch: got=%+v want=%+v", *got, want)
	}

	// $.runtime must remain completely untouched.
	row, err := reopened.Get(ctx, "child_1")
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]map[string]any
	if err := json.Unmarshal(row.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	if meta["runtime"]["kind"] != "worktree_provisioning" || meta["runtime"]["provisioning"] != true {
		t.Fatalf("runtime metadata mutated: %+v", meta["runtime"])
	}
	if meta["subagent"]["parentSessionId"] != "parent_1" || meta["subagent"]["mode"] != "execution" {
		t.Fatalf("subagent metadata lost sibling fields: %+v", meta["subagent"])
	}

	// Checkpoint must survive pruneCheckpoints (>200 newer checkpoints).
	var cpCount int
	if err := reopened.db.QueryRowContext(ctx, `SELECT count(*) FROM session_checkpoints WHERE session_id='child_1' AND reason=?`, CheckpointChildLaunchAborted).Scan(&cpCount); err != nil {
		t.Fatal(err)
	}
	if cpCount != 1 {
		t.Fatalf("launch-abort checkpoint pruned: count=%d, want 1", cpCount)
	}

	// Scheduling admission and BeginRun must both fail closed with ErrChildLaunchAborted (which wraps ErrChildLaunchContract).
	if _, err := reopened.AdmitLaunch(ctx, "child_1", "run_1", CognitionInherit, nil, "parent_1"); !errors.Is(err, ErrChildLaunchAborted) || !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("AdmitLaunch on aborted child: err=%v, want ErrChildLaunchAborted/ErrChildLaunchContract", err)
	}
	if _, _, err := reopened.BeginRun(ctx, "child_1", RunStart{RunID: "run_2"}); !errors.Is(err, ErrChildLaunchAborted) {
		t.Fatalf("BeginRun on aborted child: err=%v, want ErrChildLaunchAborted", err)
	}
	if on, err := reopened.PreviewCognition(ctx, "child_1"); err != nil || on {
		t.Fatalf("PreviewCognition on aborted child: on=%v err=%v, want false, nil", on, err)
	}

	// Started session must refuse RecordChildLaunchAbort with ErrSessionStarted.
	if err := reopened.Create(ctx, Session{ID: "child_started", Goal: "started", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.AddRelation(ctx, Relation{ParentSessionID: "parent_1", ChildSessionID: "child_started", Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reopened.BeginRun(ctx, "child_started", RunStart{RunID: "run_started"}); err != nil {
		t.Fatal(err)
	}
	startedRec := want
	startedRec.SessionID = "child_started"
	if err := reopened.RecordChildLaunchAbort(ctx, startedRec); !errors.Is(err, ErrSessionStarted) {
		t.Fatalf("RecordChildLaunchAbort on started child: err=%v, want ErrSessionStarted", err)
	}
}
