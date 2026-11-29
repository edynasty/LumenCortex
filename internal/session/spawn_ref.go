package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// SpawnRef names the admitted parent tool execution that created a child. It is public evidence written by Core, not
// authority: a relation records it only when the child creation itself carries it, and it grants nothing.
type SpawnRef struct {
	ParentRunID string `json:"parentRunId"`
	ParentEpoch int64  `json:"parentEpoch"`
	ToolCallID  string `json:"toolCallId"`
	ExecutionID string `json:"executionId"`
}

type spawnRefKey struct{}

// WithSpawnRef returns ctx carrying ref for one explicit child creation. Stores never read it from ctx.
func WithSpawnRef(ctx context.Context, ref SpawnRef) context.Context {
	return context.WithValue(ctx, spawnRefKey{}, ref)
}

// SpawnRefFrom returns the reference a caller carried, if any.
func SpawnRefFrom(ctx context.Context) (SpawnRef, bool) {
	ref, ok := ctx.Value(spawnRefKey{}).(SpawnRef)
	return ref, ok
}

// bindSpawnRef verifies that the reference names the parent's current running Run and an admitted execution of the
// matching tool with exactly the referenced call, then stores it in the relation's metadata. Any mismatch refuses the
// creation in the caller's transaction, before the child row exists.
func bindSpawnRef(ctx context.Context, conn rowQuerier, relation Relation) (Relation, error) {
	ref := *relation.SpawnRef
	if ref.ParentRunID == "" || ref.ParentEpoch <= 0 || ref.ToolCallID == "" || ref.ExecutionID == "" {
		return Relation{}, ErrRunAdmission
	}
	if err := checkID("run id", ref.ParentRunID); err != nil {
		return Relation{}, err
	}
	if err := checkID("execution id", ref.ExecutionID); err != nil {
		return Relation{}, err
	}
	if err := checkLooseRef("tool call id", ref.ToolCallID, true); err != nil {
		return Relation{}, err
	}
	var tool string
	switch relation.Kind {
	case "subagent":
		tool = "spawn_subagent"
	case "execution":
		tool = "start_task"
	default:
		return Relation{}, ErrRunAdmission
	}
	var runID, status string
	var epoch int64
	if err := conn.QueryRowContext(ctx, `SELECT current_run_id, run_epoch, status FROM sessions WHERE id = ?`, relation.ParentSessionID).Scan(&runID, &epoch, &status); err != nil {
		return Relation{}, err
	}
	if runID != ref.ParentRunID || epoch != ref.ParentEpoch || status != "running" {
		return Relation{}, ErrRunSuperseded
	}
	var callRef string
	err := conn.QueryRowContext(ctx, `SELECT COALESCE(derived_from, '') FROM derived_origins
		WHERE kind = 'execution' AND execution_id = ? AND session_id = ? AND run_id = ? AND tool_name = ? AND outcome = 'admitted'`,
		ref.ExecutionID, relation.ParentSessionID, ref.ParentRunID, tool).Scan(&callRef)
	if errors.Is(err, sql.ErrNoRows) {
		return Relation{}, ErrRunAdmission
	}
	if err != nil {
		return Relation{}, err
	}
	if callRef == execOverflowCallRef {
		return Relation{}, ErrRunAdmission
	}
	toolCallID, parentToolCallID := decodeExecutionCallRef(callRef)
	if toolCallID != ref.ToolCallID || parentToolCallID != "" {
		return Relation{}, ErrRunAdmission
	}
	meta := map[string]json.RawMessage{}
	if len(relation.Metadata) > 0 {
		if err := json.Unmarshal(relation.Metadata, &meta); err != nil {
			return Relation{}, err
		}
	}
	if meta == nil {
		meta = make(map[string]json.RawMessage)
	}
	raw, err := json.Marshal(ref)
	if err != nil {
		return Relation{}, err
	}
	meta["spawnRef"] = raw
	encoded, err := json.Marshal(meta)
	if err != nil {
		return Relation{}, err
	}
	relation.Metadata = encoded
	return relation, nil
}
