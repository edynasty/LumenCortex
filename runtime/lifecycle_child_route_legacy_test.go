package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

// A child whose contract predates the recorded model route is inspectable but never acquires a route at first start.
func TestLegacyChildRouteCannotBeReconstructedAtFirstStart(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &recordingProvider{final: "done"}
	parent := newParentSession(t, e, p)
	ctrl := subagentController{supervisor: s, parentID: parent}
	opts := ctrl.childOptions("test/b0", config.AgentExplore)
	edge := session.Relation{Kind: RelationSubagent, ParentSessionID: parent}
	contract, err := e.snapshotChildLaunch(ctx, edge, config.AgentExplore, opts, SessionRuntime{Kind: RuntimeLocal, Path: e.workspace})
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.createLinkedSession(ctx, SessionOptions{Goal: "legacy route", Metadata: map[string]any{
		session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": "read-only"},
	}}, &session.Relation{Kind: RelationSubagent, ParentSessionID: parent})
	if err != nil {
		t.Fatal(err)
	}
	contract.ChildID = child.ID
	contract.RouteDigest = ""
	raw, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET contract_version = 1, contract_digest = ?, contract_json = ? WHERE id = ?`,
		config.Digest(raw), string(raw), child.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.ChildLaunch(ctx, child.ID)
	if err != nil || got == nil || got.RouteDigest != "" || got.ChildID != child.ID {
		t.Fatalf("legacy contract read back as %+v (%v), want intact without a route", got, err)
	}
	_, err = s.Start(ctx, child.ID, opts)
	if !errors.Is(err, ErrChildLaunchContract) || len(p.requests) != 0 {
		t.Fatalf("legacy route started: err=%v requests=%d", err, len(p.requests))
	}
	row, err := e.store.Get(ctx, child.ID)
	if err != nil || row.RunEpoch != 0 || row.CurrentRunID != "" {
		t.Fatalf("refused legacy start left a Run: epoch=%d run=%q err=%v", row.RunEpoch, row.CurrentRunID, err)
	}
}
