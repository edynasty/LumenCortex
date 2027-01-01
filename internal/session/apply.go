package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ApplyReceipt is the durable boundary between a normal Host reservation and
// the one permitted fast-forward attempt. Proof contains no checkout paths.
type ApplyReceipt struct {
	Receipt                HostCommandReceipt
	Checkout, State, Proof string
}

type ApplyResult struct {
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	DeliveryOID string `json:"deliveryOid"`
	ProofDigest string `json:"proofDigest"`
}

type ApplyResolution struct {
	ContinuityFloor                                  int64
	Namespace, CommandID, ExpectedState, ProofDigest string
}

func (a ApplyReceipt) Result() ApplyResult { return a.result(a.State) }

func (a ApplyReceipt) result(state string) ApplyResult {
	var proof struct {
		DeliveryOID string `json:"deliveryOid"`
	}
	_ = json.Unmarshal([]byte(a.Proof), &proof)
	v := ApplyResult{State: state, DeliveryOID: proof.DeliveryOID, ProofDigest: "sha256:" + sha256SumHex(a.Proof)}
	switch state {
	case "partial", "outcome_unknown":
		v.Reason = "reconciliation_required"
	case "unchanged":
		v.Reason = "not_executed"
	}
	return v
}

func applyCAS(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrHostReceiptConflict
	}
	return err
}

func (s *Store) IssueApply(ctx context.Context, a ApplyReceipt) error {
	r := a.Receipt
	if r.Method != "worktrees.verifyAndApply" || a.State != "issuing" || a.Checkout == "" || a.result(a.State).DeliveryOID == "" {
		return ErrHostReceiptConflict
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		return applyCAS(conn.ExecContext(ctx, `UPDATE host_command_receipts SET
			phase='admitted', disposition='cleanup_pending', apply_state='issuing', apply_checkout=?, apply_proof=?, updated_at=?
			WHERE namespace=? AND command_id=? AND principal_id=? AND workspace_id=? AND method=? AND intent_digest=?
			AND phase='reserved' AND apply_state IS NULL AND run_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM host_command_receipts WHERE apply_checkout=? AND apply_state IN ('issuing','partial','outcome_unknown'))`,
			a.Checkout, a.Proof, now(), r.Namespace, r.CommandID, r.PrincipalID, r.WorkspaceID, r.Method, r.IntentDigest, a.Checkout))
	})
}

// PendingApply identifies the one outstanding checkout obligation. Only its
// authenticated owner may receive the tuple and sealed projection.
func (s *Store) PendingApply(ctx context.Context, checkout, principal, workspace string) (HostCommandReceipt, error) {
	var r HostCommandReceipt
	err := s.db.QueryRowContext(ctx, `SELECT namespace,command_id,result_json FROM host_command_receipts
		WHERE apply_checkout=? AND principal_id=? AND workspace_id=? AND method='worktrees.verifyAndApply'
		AND apply_state IN ('issuing','partial','outcome_unknown') AND phase='settled'`, checkout, principal, workspace).
		Scan(&r.Namespace, &r.CommandID, &r.ResultJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return HostCommandReceipt{}, ErrHostReceiptNotFound
	}
	return r, err
}

// UnresolvedApplies closes the read cursor before any Git I/O. Settled duties
// remain visible on every restart but cannot be cleared by an observation.
func (s *Store) UnresolvedApplies(ctx context.Context) ([]ApplyReceipt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT namespace,command_id,principal_id,workspace_id,method,intent_digest,apply_checkout,apply_state,apply_proof
		FROM host_command_receipts WHERE apply_state IN ('issuing','partial','outcome_unknown')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApplyReceipt
	for rows.Next() {
		var a ApplyReceipt
		r := &a.Receipt
		if err := rows.Scan(&r.Namespace, &r.CommandID, &r.PrincipalID, &r.WorkspaceID, &r.Method, &r.IntentDigest, &a.Checkout, &a.State, &a.Proof); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) FinishApply(ctx context.Context, a ApplyReceipt, state string) (ApplyResult, error) {
	r := a.Receipt
	outcome, disposition := "succeeded", ""
	switch state {
	case "applied":
	case "unchanged":
		outcome = "failed"
	case "partial", "outcome_unknown":
		outcome, disposition = "outcome_unknown", HostDispositionOutcomeUnknown
	default:
		return ApplyResult{}, ErrHostReceiptConflict
	}
	if a.State != "issuing" {
		return ApplyResult{}, ErrHostReceiptConflict
	}
	v := a.result(state)
	reply, err := json.Marshal(v)
	if err != nil {
		return ApplyResult{}, err
	}
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		return applyCAS(conn.ExecContext(ctx, `UPDATE host_command_receipts SET
			phase='settled', disposition=?, outcome=?, apply_state=?, updated_at=?,
			result_json=json_set(coalesce(result_json,'{}'),'$.reply',json(?))
			WHERE namespace=? AND command_id=? AND principal_id=? AND workspace_id=? AND method=? AND intent_digest=?
			AND phase='admitted' AND apply_state='issuing' AND apply_checkout=? AND apply_proof=?`,
			disposition, outcome, state, now(), string(reply), r.Namespace, r.CommandID, r.PrincipalID, r.WorkspaceID, r.Method, r.IntentDigest, a.Checkout, a.Proof))
	})
	if err != nil {
		return ApplyResult{}, err
	}
	return v, nil
}

// The dedicated command lives in the original row, next to (never in place
// of) its private scope and original reply. This is not a new admission.
type applyAudit struct {
	Namespace    string          `json:"namespace"`
	CommandID    string          `json:"commandId"`
	Actor        string          `json:"actor"`
	IntentDigest string          `json:"intentDigest"`
	Result       json.RawMessage `json:"result"`
}

func lookupApplyResolution(ctx context.Context, db rowQuerier, namespace, id string) (HostCommandReceipt, error) {
	var out HostCommandReceipt
	var raw string
	err := db.QueryRowContext(ctx, `SELECT principal_id,workspace_id,json_extract(result_json,'$.resolution')
		FROM host_command_receipts WHERE apply_state='resolved' AND json_extract(result_json,'$.resolution.namespace')=?
		AND json_extract(result_json,'$.resolution.commandId')=?`, namespace, id).Scan(&out.PrincipalID, &out.WorkspaceID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrHostReceiptNotFound
	}
	if err != nil {
		return out, err
	}
	var audit applyAudit
	if json.Unmarshal([]byte(raw), &audit) != nil || audit.Actor != out.PrincipalID {
		return HostCommandReceipt{}, ErrHostReceiptConflict
	}
	out.Namespace, out.CommandID, out.IntentDigest = namespace, id, audit.IntentDigest
	out.Method, out.Phase, out.Outcome = "worktrees.resolveApply", HostReceiptSettled, "succeeded"
	out.ResultJSON = string(audit.Result)
	return out, nil
}

func (s *Store) ResolveApply(ctx context.Context, cmd HostCommandReceipt, target ApplyResolution, checkout string) (ApplyResult, error) {
	if validateReceiptKey(cmd) != nil || cmd.Method != "worktrees.resolveApply" || cmd.CommandID == target.CommandID ||
		(target.ExpectedState != "partial" && target.ExpectedState != "outcome_unknown") {
		return ApplyResult{}, ErrHostReceiptConflict
	}
	var result ApplyResult
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		ns, found, err := getHostNamespace(ctx, conn, cmd.Namespace)
		if err != nil {
			return err
		}
		if !found || ns.WorkspaceID != cmd.WorkspaceID || ns.PrincipalID != cmd.PrincipalID {
			return ErrHostReceiptForbidden
		}
		if _, exists, err := getHostReceiptRow(ctx, conn, cmd.Namespace, cmd.CommandID); err != nil {
			return err
		} else if exists {
			return ErrHostReceiptConflict
		}
		prior, err := lookupApplyResolution(ctx, conn, cmd.Namespace, cmd.CommandID)
		if err != nil && !errors.Is(err, ErrHostReceiptNotFound) {
			return err
		}
		replay := err == nil
		if replay && (prior.IntentDigest != cmd.IntentDigest || prior.PrincipalID != cmd.PrincipalID || prior.WorkspaceID != cmd.WorkspaceID) {
			return ErrHostReceiptConflict
		}
		if !replay && ns.Status != HostNamespaceActive {
			return ErrHostNamespaceUnknown
		}
		var a ApplyReceipt
		var original, resolutionNS, resolutionID string
		err = conn.QueryRowContext(ctx, `SELECT apply_state,apply_proof,coalesce(json_extract(result_json,'$.reply.state'),''),
			coalesce(json_extract(result_json,'$.resolution.namespace'),''),coalesce(json_extract(result_json,'$.resolution.commandId'),'')
			FROM host_command_receipts WHERE namespace=? AND command_id=? AND principal_id=? AND workspace_id=?
			AND method='worktrees.verifyAndApply' AND apply_checkout=? AND phase='settled'`,
			target.Namespace, target.CommandID, cmd.PrincipalID, cmd.WorkspaceID, checkout).Scan(&a.State, &a.Proof, &original, &resolutionNS, &resolutionID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHostReceiptNotFound
		}
		if err != nil {
			return err
		}
		result = a.result("resolved")
		if target.ProofDigest != result.ProofDigest || target.ExpectedState != original {
			return ErrHostReceiptNotAcknowledgeable
		}
		if replay {
			if a.State != "resolved" || resolutionNS != cmd.Namespace || resolutionID != cmd.CommandID {
				return ErrHostReceiptConflict
			}
			return nil
		}
		if a.State != target.ExpectedState {
			return ErrHostReceiptNotAcknowledgeable
		}
		reply, err := json.Marshal(result)
		if err != nil {
			return err
		}
		// The inline receipt is a new command identity even though it consumes
		// no capacity. Roll back its sequence with the proof CAS on any failure.
		if _, err = bumpHostNamespaceSeqIn(ctx, conn, cmd.Namespace, target.ContinuityFloor); err != nil {
			return err
		}
		return applyCAS(conn.ExecContext(ctx, `UPDATE host_command_receipts SET apply_state='resolved', disposition='', updated_at=?,
			result_json=json_set(result_json,'$.resolution',json_object('namespace',?,'commandId',?,'actor',?,'intentDigest',?,
			'result',json_set(json(?),'$.reply',json(?))))
			WHERE namespace=? AND command_id=? AND principal_id=? AND workspace_id=? AND phase='settled' AND disposition='outcome_unknown'
			AND apply_checkout=? AND apply_state=? AND apply_proof=?`, now(), cmd.Namespace, cmd.CommandID, cmd.PrincipalID, cmd.IntentDigest,
			cmd.ResultJSON, string(reply), target.Namespace, target.CommandID, cmd.PrincipalID, cmd.WorkspaceID, checkout, target.ExpectedState, a.Proof))
	})
	if err != nil {
		return ApplyResult{}, err
	}
	return result, nil
}
