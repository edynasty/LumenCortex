package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

// spawnClaim is the durable one-winner receipt of a parent dispatch: the single child it created and the launch
// fingerprint it was created under. v0 marks an execution admitted before the claim existed; it never proves a launch.
type spawnClaim struct {
	Version int    `json:"version"`
	ChildID string `json:"childId,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// ExistingSpawn reports that the parent dispatch already created a child: the transaction creating another child is
// refused, and the caller observes ChildID instead.
type ExistingSpawn struct {
	ChildID string
}

func (e *ExistingSpawn) Error() string { return "parent dispatch already created a child" }

// inspectSpawn is the one decision for a parent dispatch: it returns the child the dispatch already created, or "" when
// the dispatch is still unclaimed. It refuses a stale or foreign reference, a claim it cannot prove, and a child whose
// row, edge, reference or fingerprint no longer match. It never authorizes a second launch.
func inspectSpawn(ctx context.Context, q rowQuerier, r Relation) (string, error) {
	ref := *r.SpawnRef
	if ref.ParentRunID == "" || ref.ParentEpoch <= 0 || ref.ToolCallID == "" || ref.ExecutionID == "" {
		return "", ErrRunAdmission
	}
	if err := checkID("run id", ref.ParentRunID); err != nil {
		return "", err
	}
	if err := checkID("execution id", ref.ExecutionID); err != nil {
		return "", err
	}
	if err := checkLooseRef("tool call id", ref.ToolCallID, true); err != nil {
		return "", err
	}
	if r.SpawnDigest == "" {
		return "", ErrRunAdmission
	}
	if err := checkDigest("spawn digest", r.SpawnDigest); err != nil {
		return "", ErrRunAdmission
	}
	var tool string
	switch r.Kind {
	case "subagent":
		tool = "spawn_subagent"
	case "execution":
		tool = "start_task"
	default:
		return "", ErrRunAdmission
	}
	var runID, status string
	var epoch int64
	if err := q.QueryRowContext(ctx, `SELECT current_run_id, run_epoch, status FROM sessions WHERE id = ?`, r.ParentSessionID).Scan(&runID, &epoch, &status); err != nil {
		return "", err
	}
	if runID != ref.ParentRunID || epoch != ref.ParentEpoch || status != "running" {
		return "", ErrRunSuperseded
	}
	var callRef, outcome string
	var claimRaw sql.NullString
	err := q.QueryRowContext(ctx, `SELECT COALESCE(derived_from, ''), outcome, spawn_claim_json FROM derived_origins
		WHERE kind = 'execution' AND execution_id = ? AND session_id = ? AND run_id = ? AND tool_name = ?`,
		ref.ExecutionID, r.ParentSessionID, ref.ParentRunID, tool).Scan(&callRef, &outcome, &claimRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRunAdmission
	}
	if err != nil {
		return "", err
	}
	if callRef == execOverflowCallRef {
		return "", ErrRunAdmission
	}
	toolCallID, parentToolCallID := decodeExecutionCallRef(callRef)
	if toolCallID != ref.ToolCallID || parentToolCallID != "" {
		return "", ErrRunAdmission
	}
	if !claimRaw.Valid {
		if outcome != "admitted" {
			return "", ErrRunAdmission
		}
		return "", nil
	}
	var claim spawnClaim
	dec := json.NewDecoder(strings.NewReader(claimRaw.String))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&claim); err != nil || claim.Version != 1 || claim.ChildID == "" || claim.Digest != r.SpawnDigest {
		return "", ErrChildLaunchContract
	}
	if err := checkID("child session id", claim.ChildID); err != nil {
		return "", ErrChildLaunchContract
	}
	var parent, kind string
	var meta sql.NullString
	err = q.QueryRowContext(ctx, `SELECT r.parent_session_id, r.kind, r.metadata_json FROM session_relations r JOIN sessions s ON s.id = r.child_session_id WHERE r.child_session_id = ?`, claim.ChildID).Scan(&parent, &kind, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrChildLaunchContract
	}
	if err != nil {
		return "", err
	}
	if parent != r.ParentSessionID || kind != r.Kind || !meta.Valid {
		return "", ErrChildLaunchContract
	}
	var stored struct {
		SpawnRef    SpawnRef `json:"spawnRef"`
		SpawnDigest string   `json:"spawnDigest"`
	}
	if err := json.Unmarshal([]byte(meta.String), &stored); err != nil || stored.SpawnRef != ref || stored.SpawnDigest != r.SpawnDigest {
		return "", ErrChildLaunchContract
	}
	if _, fenced, err := sessionFence(ctx, q, claim.ChildID); err != nil {
		return "", err
	} else if fenced {
		return "", ErrChildLaunchContract
	}
	return claim.ChildID, nil
}

// LookupSpawn observes the child a parent dispatch already created, if any. It refuses a fenced parent and never
// creates anything. A nil reference has no dispatch to observe.
func (s *Store) LookupSpawn(ctx context.Context, r Relation) (string, error) {
	if r.SpawnRef == nil {
		return "", nil
	}
	var existing string
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if _, fenced, err := sessionFence(ctx, conn, r.ParentSessionID); err != nil {
			return err
		} else if fenced {
			return fmt.Errorf("%w: parent %s", ErrFenced, r.ParentSessionID)
		}
		id, err := inspectSpawn(ctx, conn, r)
		existing = id
		return err
	})
	return existing, err
}

// bindSpawnRef claims the parent dispatch for the child being created, inside the creation transaction. An already
// claimed dispatch returns *ExistingSpawn, which rolls the transaction back before any child row exists.
func bindSpawnRef(ctx context.Context, conn *sql.Conn, relation Relation) (Relation, error) {
	existing, err := inspectSpawn(ctx, conn, relation)
	if err != nil {
		return Relation{}, err
	}
	if existing != "" {
		return Relation{}, &ExistingSpawn{ChildID: existing}
	}
	ref := *relation.SpawnRef
	raw, err := json.Marshal(spawnClaim{Version: 1, ChildID: relation.ChildSessionID, Digest: relation.SpawnDigest})
	if err != nil {
		return Relation{}, err
	}
	res, err := conn.ExecContext(ctx, `UPDATE derived_origins SET spawn_claim_json = ?
		WHERE kind = 'execution' AND execution_id = ? AND session_id = ? AND run_id = ? AND outcome = 'admitted' AND spawn_claim_json IS NULL`,
		string(raw), ref.ExecutionID, relation.ParentSessionID, ref.ParentRunID)
	if err != nil {
		return Relation{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Relation{}, err
	} else if n != 1 {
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
	refRaw, err := json.Marshal(ref)
	if err != nil {
		return Relation{}, err
	}
	digestRaw, err := json.Marshal(relation.SpawnDigest)
	if err != nil {
		return Relation{}, err
	}
	meta["spawnRef"] = refRaw
	meta["spawnDigest"] = digestRaw
	encoded, err := json.Marshal(meta)
	if err != nil {
		return Relation{}, err
	}
	relation.Metadata = encoded
	return relation, nil
}
