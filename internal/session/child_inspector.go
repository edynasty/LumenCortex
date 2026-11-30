package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
)

// Inspection receipts are immutable host-command records in hub_commands under reserved verbs. Every read and write pins the
// native child first: its parent, fence, run and epoch. A duplicate command id returns the stored receipt only when its
// intent matches, never before the subject is pinned. The observer runs outside writer transactions and reads no secret.

const (
	verbInspect = "effect.inspect"
	verbReview  = "effect.review"

	InspectDisposeAck    = "acknowledge"
	InspectDisposeRepair = "request_repair"
	InspectDisposeAuthz  = "request_authorization"

	InspectorVersion     = 1
	maxInspectionReceipt = 8 << 10
	defaultInspectionPg  = 32
	maxInspectionPg      = 100
)

// ChildInspectionCommand names one unknown effect of a native child, pinned to its Run and epoch.
type ChildInspectionCommand struct {
	CommandID   string `json:"commandId"`
	RunID       string `json:"runId"`
	RunEpoch    int64  `json:"runEpoch"`
	ExecutionID string `json:"executionId"`
}

// ChildInspectionReview is a host disposition of one committed inspection of the same child, Run and epoch.
type ChildInspectionReview struct {
	CommandID    string `json:"commandId"`
	RunID        string `json:"runId"`
	RunEpoch     int64  `json:"runEpoch"`
	InspectionID string `json:"inspectionId"`
	Disposition  string `json:"disposition"`
}

// ChildInspectionQuery pages a child's inspections and reviews of one Run and epoch, keyset-ordered by command id.
type ChildInspectionQuery struct {
	RunID    string `json:"runId"`
	RunEpoch int64  `json:"runEpoch"`
	After    string `json:"after,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

// ChildInspectionReceipt is the body-free projection of one inspection or review. It holds identifiers and digests only.
type ChildInspectionReceipt struct {
	Kind             string `json:"kind"`
	CommandID        string `json:"commandId"`
	SessionID        string `json:"sessionId"`
	ParentID         string `json:"parentId"`
	RunID            string `json:"runId"`
	RunEpoch         int64  `json:"runEpoch"`
	OriginID         int64  `json:"originId,omitempty"`
	SourceRunID      string `json:"sourceRunId,omitempty"`
	RequestID        string `json:"requestId,omitempty"`
	ExecutionID      string `json:"executionId,omitempty"`
	Tool             string `json:"tool,omitempty"`
	ToolCallDigest   string `json:"toolCallDigest,omitempty"`
	ArgsDigest       string `json:"argsDigest,omitempty"`
	PreRefDigest     string `json:"preRefDigest,omitempty"`
	WitnessDigest    string `json:"witnessDigest,omitempty"`
	SideEffectTier   string `json:"sideEffectTier,omitempty"`
	Observation      string `json:"observation,omitempty"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason"`
	CurrentDigest    string `json:"currentDigest,omitempty"`
	ChildID          string `json:"childId,omitempty"`
	ChildStatus      string `json:"childStatus,omitempty"`
	ChildRunID       string `json:"childRunId,omitempty"`
	ChildRunEpoch    int64  `json:"childRunEpoch,omitempty"`
	InspectionID     string `json:"inspectionId,omitempty"`
	Disposition      string `json:"disposition,omitempty"`
	InspectorVersion int    `json:"inspectorVersion"`
	EvidenceDigest   string `json:"evidenceDigest"`
	CreatedAt        string `json:"createdAt"`
}

// ChildInspectionPage is one page; Next is the last returned command id when more follow.
type ChildInspectionPage struct {
	Inspections []ChildInspectionReceipt `json:"inspections"`
	Next        string                   `json:"next,omitempty"`
}

// InspectorSource is the stored source of one unknown effect, as an observer may read it. It is never a raw argument.
type InspectorSource struct {
	ExecutionID   string
	SessionID     string
	RunID         string
	RunEpoch      int64
	Tool          string
	ArgsDigest    string
	PreRef        string
	Witness       json.RawMessage
	WitnessDigest string
}

// InspectorObservation is the advisory result of one observation: fixed codes and a digest of the current state.
type InspectorObservation struct {
	Observation   string
	Decision      string
	Reason        string
	CurrentDigest string
}

// ledgerSource is the fingerprinted source row of one execution.
type ledgerSource struct {
	OriginID       int64           `json:"originId"`
	SourceRunID    string          `json:"sourceRunId"`
	RequestID      string          `json:"requestId"`
	ExecutionID    string          `json:"executionId"`
	Tool           string          `json:"tool"`
	ToolCallDigest string          `json:"toolCallDigest"`
	ArgsDigest     string          `json:"argsDigest"`
	PreRef         string          `json:"preRef"`
	PreUnavailable bool            `json:"preUnavailable"`
	Witness        json.RawMessage `json:"witness,omitempty"`
	Outcome        string          `json:"outcome"`
	Claim          string          `json:"claim,omitempty"`
	BindingDigest  string          `json:"bindingDigest"`
	directCallID   string
}

func (c ChildInspectionCommand) valid() error {
	if err := checkID("command id", c.CommandID); err != nil {
		return err
	}
	if err := checkID("run id", c.RunID); err != nil {
		return err
	}
	if err := checkID("execution id", c.ExecutionID); err != nil {
		return err
	}
	if c.RunEpoch <= 0 {
		return fmt.Errorf("%w: run epoch", ErrInvalid)
	}
	return nil
}

// pin reads the child's identity in q: the native child of parentID, not fenced, on the named Run and epoch. An interrupted
// child must be quiescent (no unsettled job, no admission awaiting reconciliation); a completed child is pinned as closed.
func pin(ctx context.Context, q rowQuerier, parentID, childID, runID string, epoch int64) (ChildReconciliation, error) {
	if checkID("run id", runID) != nil || epoch <= 0 {
		return ChildReconciliation{}, ErrInvalid
	}
	state, err := nativeChildState(ctx, q, parentID, childID)
	if err != nil {
		return ChildReconciliation{}, err
	}
	if state.RunID != runID || state.RunEpoch != epoch {
		return ChildReconciliation{}, ErrRunSuperseded
	}
	switch state.Status {
	case "interrupted", "completed":
	default:
		return ChildReconciliation{}, fmt.Errorf("%w: native child is %s", ErrInvalidTransition, state.Status)
	}
	unsettled, err := hasUnsettledChildJobs(ctx, q, childID)
	if err != nil {
		return ChildReconciliation{}, err
	}
	if unsettled {
		return ChildReconciliation{}, fmt.Errorf("%w: native child has unsettled jobs", ErrInvalidTransition)
	}
	var unreconciled bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins WHERE session_id = ? AND kind = 'execution' AND outcome = 'admitted')
		OR EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = ? AND state = 'admitted')`, childID, childID).Scan(&unreconciled); err != nil {
		return ChildReconciliation{}, err
	}
	if unreconciled {
		return ChildReconciliation{}, fmt.Errorf("%w: reconciliation required", ErrInvalidTransition)
	}
	return state, nil
}

// loadSource reads the execution row of childID named executionID, with no narrowing to the current Run: an older or legacy
// row is inventory, and its run identity is reported as recorded.
func loadSource(ctx context.Context, q rowQuerier, childID, executionID string) (ledgerSource, error) {
	var src ledgerSource
	var originID int64
	var runID, requestID, callRef, preRef, witness, claim sql.NullString
	var preUnavailable int
	var identities int
	err := q.QueryRowContext(ctx, `SELECT d.id, d.run_id, source_ref, derived_from, tool_name, args_digest, pre_ref, pre_unavailable,
		inspection_pre_json, outcome, spawn_claim_json, COALESCE(json_extract(s.metadata_json,'$.runtime'),'') || ':' || COALESCE(s.contract_digest,''),
		(SELECT count(*) FROM (SELECT 1 FROM derived_origins WHERE session_id=? AND kind='execution' AND execution_id=? LIMIT 2))
		FROM derived_origins d JOIN sessions s ON s.id=d.session_id WHERE d.session_id = ? AND d.kind = 'execution' AND d.execution_id = ?`, childID, executionID, childID, executionID).
		Scan(&originID, &runID, &requestID, &callRef, &src.Tool, &src.ArgsDigest, &preRef, &preUnavailable, &witness, &src.Outcome, &claim, &src.BindingDigest, &identities)
	if errors.Is(err, sql.ErrNoRows) {
		return ledgerSource{}, ErrNotFound
	}
	if err != nil {
		return ledgerSource{}, err
	}
	if identities != 1 {
		return ledgerSource{}, fmt.Errorf("%w: ambiguous execution identity", ErrInvalid)
	}
	src.OriginID, src.SourceRunID, src.RequestID, src.ExecutionID = originID, runID.String, requestID.String, executionID
	src.PreRef, src.PreUnavailable = preRef.String, preUnavailable == 1
	src.BindingDigest = config.Digest([]byte(src.BindingDigest))
	if callRef.Valid && callRef.String != "" {
		src.ToolCallDigest = config.Digest([]byte(callRef.String))
		call, parent := decodeExecutionCallRef(callRef.String)
		if parent == "" && encodeExecutionCallRef(call, "") == callRef.String {
			src.directCallID = call
		}
	}
	if witness.Valid {
		src.Witness = json.RawMessage(witness.String)
	}
	if claim.Valid {
		src.Claim = claim.String
	}
	if err := checkID("execution id", src.ExecutionID); err != nil {
		return ledgerSource{}, err
	}
	if src.Tool == "" || len(src.Tool) > 128 || !validToolName(src.Tool) {
		return ledgerSource{}, fmt.Errorf("%w: malformed tool identity", ErrInvalid)
	}
	if src.ArgsDigest == "" || checkDigest("args digest", src.ArgsDigest) != nil || checkID("request", src.RequestID) != nil ||
		checkOptionalID("source run", src.SourceRunID) != nil {
		return ledgerSource{}, ErrInvalid
	}
	return src, nil
}

// validToolName accepts the printable identifiers tools are registered under, never free text.
func validToolName(name string) bool {
	for _, r := range name {
		if !(r == '_' || r == '-' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func sourceFingerprint(src ledgerSource, parentID, childID, runID string, epoch int64) (string, error) {
	raw, err := json.Marshal(struct {
		Src    ledgerSource `json:"src"`
		Child  string       `json:"child"`
		Parent string       `json:"parent"`
		Run    string       `json:"run"`
		Epoch  int64        `json:"epoch"`
	}{src, childID, parentID, runID, epoch})
	if err != nil {
		return "", err
	}
	return config.Digest(raw), nil
}

// sealReceipt computes the evidence digest over the receipt with its own digest empty.
func sealReceipt(r ChildInspectionReceipt) (ChildInspectionReceipt, error) {
	if !validInspectionSummary(r) {
		return ChildInspectionReceipt{}, ErrInvalid
	}
	r.EvidenceDigest = ""
	raw, err := json.Marshal(r)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	r.EvidenceDigest = config.Digest(raw)
	return r, nil
}

// Only fixed observation codes cross the Host boundary. Paths, tool stderr, arguments and
// workspace snapshots cannot be substituted for these fields, even by a faulty observer.
func validInspectionSummary(r ChildInspectionReceipt) bool {
	switch r.Observation {
	case "changed", "missing", "unchanged", "unverifiable", "drifted", "child_created", "not_created":
	default:
		return false
	}
	switch r.Decision {
	case "needs_inspection", "needs_authorization", "needs_repair", "drifted":
	default:
		return false
	}
	switch r.Reason {
	case "bounded_match", "missing_target", "partial_change", "unattributed_change", "inconsistent_observation",
		"head_changed", "branch_changed", "index_changed", "worktree_change", "untracked_change", "ignored_change",
		"ancestor", "ancestor_not_directory", "ancestor_symlink", "symlink", "forbidden_path", "state_dir", "root",
		"open", "read", "unstable", "not_regular", "too_large", "total_budget", "too_many_entries", "platform_unsupported",
		"head", "branch", "git", "index", "index_conflict", "list_truncated", "read_error", "root_mismatch",
		"missing_witness", "malformed_witness", "unsupported_witness", "witness_mismatch", "seal_mismatch", "ref_mismatch",
		"binding_unproven", "external_call", "unproven_spawn", "dispatch_unclaimed", "child_reserved_not_started", "child_started":
	default:
		return false
	}
	for _, d := range []string{r.CurrentDigest, r.PreRefDigest, r.ArgsDigest, r.WitnessDigest, r.ToolCallDigest} {
		if checkDigest("digest", d) != nil {
			return false
		}
	}
	return true
}

// decodeReceipt reads a stored body strictly: known fields, a valid evidence digest, and the kind of its verb.
func decodeReceipt(raw, verb string) (ChildInspectionReceipt, error) {
	var r ChildInspectionReceipt
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > maxInspectionReceipt || !json.Valid([]byte(raw)) || dec.Decode(&r) != nil || r.Kind != verb || r.InspectorVersion != InspectorVersion {
		return ChildInspectionReceipt{}, fmt.Errorf("%w: malformed stored receipt", ErrInvalid)
	}
	sealed, err := sealReceipt(r)
	if err != nil || sealed.EvidenceDigest != r.EvidenceDigest {
		return ChildInspectionReceipt{}, fmt.Errorf("%w: receipt digest mismatch", ErrInvalid)
	}
	return r, nil
}

// storedReceipt reads a receipt by command id on q. A foreign session, a non-receipt verb or a corrupt body is refused.
func storedReceipt(ctx context.Context, q rowQuerier, childID, commandID string) (ChildInspectionReceipt, bool, error) {
	var raw, session, verb, runID, created string
	err := q.QueryRowContext(ctx, `SELECT result, session_id, verb, run_id, created_at FROM hub_commands WHERE command_id = ?`, commandID).
		Scan(&raw, &session, &verb, &runID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return ChildInspectionReceipt{}, false, nil
	}
	if err != nil {
		return ChildInspectionReceipt{}, false, err
	}
	if verb != verbInspect && verb != verbReview {
		return ChildInspectionReceipt{}, false, fmt.Errorf("%w: command id names another command", ErrInvalid)
	}
	if session != childID {
		return ChildInspectionReceipt{}, false, fmt.Errorf("%w: command id names another session", ErrInvalid)
	}
	r, err := decodeReceipt(raw, verb)
	if err != nil {
		return ChildInspectionReceipt{}, false, err
	}
	if r.CommandID != commandID || r.SessionID != childID || r.RunID != runID || r.CreatedAt != created {
		return ChildInspectionReceipt{}, false, fmt.Errorf("%w: receipt columns disagree with its body", ErrInvalid)
	}
	return r, true, nil
}

// sameIntent reports whether a stored receipt and a request name the same subject and disposition.
func sameIntent(stored, want ChildInspectionReceipt) bool {
	return stored.Kind == want.Kind && stored.CommandID == want.CommandID && stored.SessionID == want.SessionID &&
		stored.ParentID == want.ParentID && stored.RunID == want.RunID && stored.RunEpoch == want.RunEpoch &&
		stored.ExecutionID == want.ExecutionID && stored.InspectionID == want.InspectionID && stored.Disposition == want.Disposition
}

// closedReceipt is the no-op answer for a completed native child: nothing observed and nothing stored.
func closedReceipt(parentID, childID string, c ChildInspectionCommand) ChildInspectionReceipt {
	return ChildInspectionReceipt{Kind: verbInspect, CommandID: c.CommandID, SessionID: childID, ParentID: parentID,
		RunID: c.RunID, RunEpoch: c.RunEpoch, ExecutionID: c.ExecutionID, Observation: "closed", Decision: "closed",
		Reason: "child_completed", InspectorVersion: InspectorVersion}
}

// resolveSpawn decides what a spawn or start_task produced, from the claim, the matching relation edges and the child's
// persisted state, in q. It never samples the filesystem and never calls Start.
func resolveSpawn(ctx context.Context, q rowQuerier, owner string, src ledgerSource, r *ChildInspectionReceipt) error {
	r.Observation, r.Decision, r.Reason = "unverifiable", "needs_inspection", "unproven_spawn"
	if src.SourceRunID != r.RunID || src.directCallID == "" {
		return nil
	}
	// The original dispatch belongs to the inspected session, not the Host's parent scope.
	var count int
	var child, kind, digest string
	err := q.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(child_session_id),''),COALESCE(min(kind),''),
		COALESCE(min(json_extract(metadata_json,'$.spawnDigest')),'') FROM
		(SELECT child_session_id,kind,metadata_json FROM session_relations WHERE parent_session_id=?
		AND json_extract(metadata_json,'$.spawnRef.executionId')=? LIMIT 2)`, owner, src.ExecutionID).Scan(&count, &child, &kind, &digest)
	if err != nil {
		return err
	}
	if src.Claim == "" && count == 0 {
		r.Observation, r.Reason = "not_created", "dispatch_unclaimed"
		return nil
	}
	var c spawnClaim
	if count != 1 || json.Unmarshal([]byte(src.Claim), &c) != nil || c.Version != 1 || c.ChildID != child || digest == "" ||
		checkDigest("spawn digest", digest) != nil || c.Digest != digest || checkID("child", child) != nil ||
		(src.Tool == "spawn_subagent" && kind != "subagent") || (src.Tool == "start_task" && kind != "execution") {
		return nil
	}
	contract, err := childLaunch(ctx, q, child)
	if err != nil {
		if errors.Is(err, ErrChildLaunchContract) || errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	want := SpawnRef{ParentRunID: r.RunID, ParentEpoch: r.RunEpoch, ExecutionID: src.ExecutionID, ToolCallID: src.directCallID}
	if contract == nil || contract.ParentID != owner || contract.SpawnRef == nil || *contract.SpawnRef != want {
		return nil
	}
	state, err := nativeChildState(ctx, q, owner, child)
	if err != nil {
		if errors.Is(err, ErrFenced) || errors.Is(err, ErrChildLaunchContract) || errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	switch state.Status {
	case "created", "running", "interrupted", "completed", "failed", "awaiting_approval", "idle":
	default:
		return nil
	}
	if state.RunEpoch == 0 && state.RunID == "" && (state.Status == "created" || state.Status == "interrupted") {
		r.Reason = "child_reserved_not_started"
	} else if state.RunEpoch > 0 && checkID("spawned run", state.RunID) == nil {
		r.Reason = "child_started"
	} else {
		return nil
	}
	r.Observation, r.ChildID, r.ChildStatus = "child_created", child, state.Status
	r.ChildRunID, r.ChildRunEpoch = state.RunID, state.RunEpoch
	return nil
}

// buildReceipt assembles one inspection's body from the pinned state and its source, observing unless the tier forbids it.
func buildReceipt(ctx context.Context, parentID, childID string, c ChildInspectionCommand, src ledgerSource,
	observe func(context.Context, InspectorSource) (InspectorObservation, error)) (ChildInspectionReceipt, error) {
	r := ChildInspectionReceipt{Kind: verbInspect, CommandID: c.CommandID, SessionID: childID, ParentID: parentID,
		RunID: c.RunID, RunEpoch: c.RunEpoch, OriginID: src.OriginID, SourceRunID: src.SourceRunID, RequestID: src.RequestID,
		ExecutionID: src.ExecutionID, Tool: src.Tool, ToolCallDigest: src.ToolCallDigest, ArgsDigest: src.ArgsDigest,
		PreRefDigest: digestOrEmpty(src.PreRef), InspectorVersion: InspectorVersion, SideEffectTier: tierOf(src)}
	switch {
	case strings.HasPrefix(src.Tool, "mcp__"):
		r.SideEffectTier, r.Observation, r.Decision, r.Reason = "external", "unverifiable", "needs_authorization", "external_call"
	case src.Tool == "spawn_subagent" || src.Tool == "start_task":
		// The final writer reads the claim, edge, contract and child state at one SQLite cut.
	case len(src.Witness) == 0 || src.PreUnavailable || src.PreRef == "":
		r.Observation, r.Decision, r.Reason = "unverifiable", "needs_inspection", "missing_witness"
	default:
		r.WitnessDigest = config.Digest(src.Witness)
		obs, err := observe(ctx, InspectorSource{ExecutionID: src.ExecutionID, SessionID: childID, RunID: src.SourceRunID,
			RunEpoch: c.RunEpoch, Tool: src.Tool, ArgsDigest: src.ArgsDigest, PreRef: src.PreRef, Witness: src.Witness, WitnessDigest: r.WitnessDigest})
		if err != nil {
			return ChildInspectionReceipt{}, err
		}
		r.Observation, r.Decision, r.Reason, r.CurrentDigest = obs.Observation, obs.Decision, obs.Reason, obs.CurrentDigest
	}
	return r, nil
}

func digestOrEmpty(v string) string {
	if v == "" {
		return ""
	}
	return config.Digest([]byte(v))
}

// InspectChild records one inspection of an unknown effect. The child is pinned before any stored receipt is disclosed; a
// duplicate returns its receipt only when the intent matches. The observer runs outside writer transactions, and the final
// write re-reads the source and refuses any change since sampling.
func (s *Store) InspectChild(ctx context.Context, parentID, childID string, c ChildInspectionCommand, observe func(context.Context, InspectorSource) (InspectorObservation, error)) (ChildInspectionReceipt, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := checkID("child session id", childID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := c.valid(); err != nil {
		return ChildInspectionReceipt{}, err
	}
	snap, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	st, err := pin(ctx, snap, parentID, childID, c.RunID, c.RunEpoch)
	if err != nil {
		_ = snap.Rollback()
		return ChildInspectionReceipt{}, err
	}
	stored, found, err := storedReceipt(ctx, snap, childID, c.CommandID)
	if err != nil {
		_ = snap.Rollback()
		return ChildInspectionReceipt{}, err
	}
	if found {
		_ = snap.Rollback()
		if stored.Kind != verbInspect || stored.ParentID != parentID || stored.ExecutionID != c.ExecutionID || stored.RunID != c.RunID || stored.RunEpoch != c.RunEpoch {
			return ChildInspectionReceipt{}, fmt.Errorf("%w: command id names another inspection", ErrInvalid)
		}
		return stored, nil
	}
	if st.Status == "completed" {
		_ = snap.Rollback()
		return closedReceipt(parentID, childID, c), nil
	}
	src, err := loadSource(ctx, snap, childID, c.ExecutionID)
	if err != nil {
		_ = snap.Rollback()
		return ChildInspectionReceipt{}, err
	}
	if src.Outcome != "outcome_unknown" {
		_ = snap.Rollback()
		return ChildInspectionReceipt{}, fmt.Errorf("%w: effect is not an unknown outcome", ErrInvalid)
	}
	_ = snap.Rollback()
	fp, err := sourceFingerprint(src, parentID, childID, c.RunID, c.RunEpoch)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	r, err := buildReceipt(ctx, parentID, childID, c, src, observe)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	return s.commitInspection(ctx, parentID, childID, c.CommandID, r, fp)
}

func tierOf(src ledgerSource) string {
	switch {
	case strings.HasPrefix(src.Tool, "mcp__"):
		return "external"
	case src.Tool == "spawn_subagent" || src.Tool == "start_task":
		return "spawn"
	case strings.HasPrefix(src.PreRef, "files:"):
		return "files"
	case strings.HasPrefix(src.PreRef, "ws:"):
		return "workspace"
	}
	return "unknown"
}

// commitInspection rechecks the subject and the source in one write transaction and inserts the receipt. A source that changed
// since sampling yields ErrInvalid and no receipt. A concurrent identical command returns the stored receipt.
func (s *Store) commitInspection(ctx context.Context, parentID, childID, commandID string, r ChildInspectionReceipt, fingerprint string) (ChildInspectionReceipt, error) {
	var out ChildInspectionReceipt
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		state, err := pin(ctx, conn, parentID, childID, r.RunID, r.RunEpoch)
		if err != nil {
			return err
		}
		if state.Status != "interrupted" {
			return ErrInvalidTransition
		}
		src, err := loadSource(ctx, conn, childID, r.ExecutionID)
		if err != nil {
			return err
		}
		if fp, err := sourceFingerprint(src, parentID, childID, r.RunID, r.RunEpoch); err != nil || fp != fingerprint {
			return fmt.Errorf("%w: source changed since sampling", ErrInvalid)
		}
		if r.SideEffectTier == "spawn" {
			if err := resolveSpawn(ctx, conn, childID, src, &r); err != nil {
				return err
			}
		}
		r.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		r, err = sealReceipt(r)
		if err != nil {
			return err
		}
		body, err := json.Marshal(r)
		if err != nil || len(body) > maxInspectionReceipt {
			return ErrInvalid
		}
		res, err := conn.ExecContext(ctx, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(command_id) DO NOTHING`, commandID, childID, r.RunID, verbInspect, string(body), r.CreatedAt)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 1 {
			out = r
			return nil
		}
		stored, found, err := storedReceipt(ctx, conn, childID, commandID)
		if err != nil || !found {
			return fmt.Errorf("%w: command id names another command", ErrInvalid)
		}
		if !sameIntent(stored, r) {
			return fmt.Errorf("%w: command id names another inspection", ErrInvalid)
		}
		out = stored
		return nil
	})
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	return out, nil
}

// ReviewChildInspection records one host disposition of a committed inspection of the same child, Run and epoch. It names the
// receipt it reviews and changes no execution, receipt or observation.
func (s *Store) ReviewChildInspection(ctx context.Context, parentID, childID string, c ChildInspectionReview) (ChildInspectionReceipt, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := checkID("child session id", childID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := checkID("command id", c.CommandID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := checkID("inspection id", c.InspectionID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if err := checkID("run id", c.RunID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	if c.RunEpoch <= 0 || (c.Disposition != InspectDisposeAck && c.Disposition != InspectDisposeRepair && c.Disposition != InspectDisposeAuthz) {
		return ChildInspectionReceipt{}, fmt.Errorf("%w: review", ErrInvalid)
	}
	var out ChildInspectionReceipt
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if _, err := pin(ctx, conn, parentID, childID, c.RunID, c.RunEpoch); err != nil {
			return err
		}
		stored, found, err := storedReceipt(ctx, conn, childID, c.CommandID)
		if err != nil {
			return err
		}
		target, ok, err := storedReceipt(ctx, conn, childID, c.InspectionID)
		if err != nil {
			return err
		}
		if !ok || target.Kind != verbInspect || target.ParentID != parentID || target.RunID != c.RunID || target.RunEpoch != c.RunEpoch {
			return ErrNotFound
		}
		want := ChildInspectionReceipt{Kind: verbReview, CommandID: c.CommandID, SessionID: childID, ParentID: parentID,
			RunID: c.RunID, RunEpoch: c.RunEpoch, InspectionID: c.InspectionID, Disposition: c.Disposition,
			ExecutionID: target.ExecutionID, InspectorVersion: InspectorVersion}
		if found {
			if !sameIntent(stored, want) {
				return fmt.Errorf("%w: review id names another disposition", ErrInvalid)
			}
			out = stored
			return nil
		}
		r := want
		r.Decision, r.Reason, r.Observation = target.Decision, target.Reason, target.Observation
		r.OriginID, r.SourceRunID, r.RequestID, r.Tool = target.OriginID, target.SourceRunID, target.RequestID, target.Tool
		r.SideEffectTier, r.ToolCallDigest, r.ArgsDigest, r.PreRefDigest = target.SideEffectTier, target.ToolCallDigest, target.ArgsDigest, target.PreRefDigest
		r.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if r, err = sealReceipt(r); err != nil {
			return err
		}
		body, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES(?,?,?,?,?,?)`,
			c.CommandID, childID, c.RunID, verbReview, string(body), r.CreatedAt); err != nil {
			return err
		}
		out = r
		return nil
	})
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	return out, nil
}

// GetChildInspection returns one stored inspection or review of the named Run and epoch, from one read snapshot.
func (s *Store) GetChildInspection(ctx context.Context, parentID, childID, runID string, epoch int64, commandID string) (ChildInspectionReceipt, error) {
	if err := checkID("command id", commandID); err != nil {
		return ChildInspectionReceipt{}, err
	}
	snap, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	defer snap.Rollback()
	if _, err := pin(ctx, snap, parentID, childID, runID, epoch); err != nil {
		return ChildInspectionReceipt{}, err
	}
	r, found, err := storedReceipt(ctx, snap, childID, commandID)
	if err != nil {
		return ChildInspectionReceipt{}, err
	}
	if !found || r.ParentID != parentID || r.RunID != runID || r.RunEpoch != epoch {
		return ChildInspectionReceipt{}, ErrNotFound
	}
	return r, nil
}

// ListChildInspections pages the child's inspections and reviews of one Run and epoch, from one read snapshot. A corrupt row is
// refused, never skipped.
func (s *Store) ListChildInspections(ctx context.Context, parentID, childID string, q ChildInspectionQuery) (ChildInspectionPage, error) {
	if q.After != "" {
		if err := checkID("cursor", q.After); err != nil {
			return ChildInspectionPage{}, err
		}
	}
	if q.Limit < 0 || q.Limit > maxInspectionPg || q.RunEpoch <= 0 {
		return ChildInspectionPage{}, fmt.Errorf("%w: page query", ErrInvalid)
	}
	if err := checkID("run id", q.RunID); err != nil {
		return ChildInspectionPage{}, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = defaultInspectionPg
	}
	snap, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildInspectionPage{}, err
	}
	defer snap.Rollback()
	if _, err := pin(ctx, snap, parentID, childID, q.RunID, q.RunEpoch); err != nil {
		return ChildInspectionPage{}, err
	}
	rows, err := snap.QueryContext(ctx, `SELECT command_id, result, verb, run_id, created_at FROM hub_commands
		WHERE session_id = ? AND verb IN (?, ?) AND run_id = ? AND command_id > ? ORDER BY command_id LIMIT ?`,
		childID, verbInspect, verbReview, q.RunID, q.After, limit+1)
	if err != nil {
		return ChildInspectionPage{}, err
	}
	defer rows.Close()
	page := ChildInspectionPage{Inspections: make([]ChildInspectionReceipt, 0, limit)}
	for rows.Next() {
		var id, raw, verb, runID, created string
		if err := rows.Scan(&id, &raw, &verb, &runID, &created); err != nil {
			return ChildInspectionPage{}, err
		}
		r, err := decodeReceipt(raw, verb)
		if err != nil || r.CommandID != id || r.ParentID != parentID || r.RunID != q.RunID || r.RunEpoch != q.RunEpoch || r.CreatedAt != created || r.SessionID != childID {
			return ChildInspectionPage{}, fmt.Errorf("%w: corrupt receipt in list", ErrInvalid)
		}
		if len(page.Inspections) == limit {
			page.Next = page.Inspections[limit-1].CommandID
			break
		}
		page.Inspections = append(page.Inspections, r)
	}
	if err := rows.Err(); err != nil {
		return ChildInspectionPage{}, err
	}
	return page, nil
}
