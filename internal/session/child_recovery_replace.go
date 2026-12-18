package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// ReserveChildSuccessor copies only the original objective and execution ceiling.
// Identity, edge, privacy lineage and command reservation are one write. An
// execution child gets its own planned worktree; the old checkout is retained.
func (s *Store) ReserveChildSuccessor(ctx context.Context, c ChildRecoveryCommand, id string, binding LaunchBinding, runtime json.RawMessage) error {
	if (c.Action != ChildRestart && c.Action != ChildReexplore) || checkID("successor id", id) != nil || id == c.ChildID || id == c.ParentID {
		return ErrRunAdmission
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := s.checkRecoveryRevisionIn(ctx, conn, c); err != nil {
			return err
		}
		launch, cognition, _, err := checkRecovery(ctx, conn, c)
		if err != nil {
			return err
		}
		if c.Action == ChildReexplore && launch.Kind != "subagent" {
			return ErrRunAdmission
		}
		if launch.Kind == "subagent" && binding != launch.Workspace || launch.Kind == "execution" && (binding.Owner != id || binding.Base != launch.Workspace.Base || binding.Path == launch.Workspace.Path || binding.Branch == launch.Workspace.Branch) {
			return ErrChildLaunchContract
		}
		var goal string
		if err := conn.QueryRowContext(ctx, `SELECT goal FROM sessions WHERE id=?`, c.ChildID).Scan(&goal); err != nil {
			return err
		}
		mode := launch.Kind
		if mode == "subagent" {
			mode = "read-only"
		}
		meta := map[string]any{MetadataKeySubagent: map[string]string{"parentSessionId": c.ParentID, "mode": mode, "supersedes": c.ChildID}}
		if len(runtime) > 0 {
			meta[MetadataKeyRuntime] = runtime
		}
		metadata, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		at := time.Now().UTC()
		if err := insertSession(ctx, conn, Session{ID: id, CreatedAt: at, UpdatedAt: at, Status: "created", Goal: goal, ModelRef: launch.Model, AgentID: launch.Agent, Metadata: metadata}); err != nil {
			return err
		}
		body, err := json.Marshal(protocol.Message{Role: "user", Content: goal})
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO session_messages(session_id,seq,role,json) VALUES(?,0,'user',?)`, id, string(body)); err != nil {
			return err
		}
		previous, err := executedPosture(ctx, conn, c.ChildID)
		if err != nil {
			return err
		}
		cognition = cognition && previous != nil && previous.Enabled
		launch.ChildID, launch.SpawnRef, launch.Workspace = id, nil, binding
		launch.CognitionCeiling = cognition
		relationMeta, err := json.Marshal(map[string]string{"supersedes": c.ChildID, "agent": launch.Agent})
		if err != nil {
			return err
		}
		edge := Relation{ParentSessionID: c.ParentID, ChildSessionID: id, Kind: launch.Kind, Metadata: relationMeta, Launch: launch}
		if err := addRelation(ctx, conn, edge); err != nil {
			return err
		}
		if err := saveChildLaunch(ctx, conn, id, edge); err != nil {
			return err
		}
		// The creating parent may already own a fresh turn. A replacement is not a
		// new user conversation and cannot borrow its allowance.
		if _, err := conn.ExecContext(ctx, `DELETE FROM retry_members WHERE session_id=?`, id); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO retry_members SELECT ?,root_id,generation FROM retry_members WHERE session_id=?`, id, c.ChildID); err != nil {
			return err
		}
		if err := insertEdges(ctx, conn, id, "", "", []DerivedEdge{{Kind: "message", TargetRef: "message:" + id + ":0", SourceKind: SourceSession, SourceRef: c.ChildID, OriginClass: OriginAgentGen, DerivedFrom: "session:" + c.ChildID + "@0", LineageComplete: true}}); err != nil {
			return err
		}
		return recordChildCommand(ctx, conn, c, id, "", false)
	})
}
