package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/config"
)

const (
	ChildResume                 = "resume"
	ChildAbandon                = "abandon"
	ChildRestart                = "restart"
	ChildReexplore              = "re-explore"
	DefaultChildFaultRecoveries = 5
	MaxRecoveryDepth            = 4
)

// ChildRecoveryCommand carries Host intent or a private, single-dispatch parent resume.
// The previous Run and epoch are mandatory even for a terminal action.
type ChildRecoveryCommand struct {
	CommandID string `json:"commandId"`
	ParentID  string `json:"parentId"`
	ChildID   string `json:"childId"`
	RunID     string `json:"runId"`
	Epoch     int64  `json:"epoch"`
	Action    string `json:"action"`
	// ConfirmWorktreeDigest is explicit Host acceptance of one measured retained checkout.
	ConfirmWorktreeDigest string `json:"confirmWorktreeDigest,omitempty"`
	parentDispatch *SpawnRef
}
type ChildRecoveryResult struct {
	SessionID  string `json:"sessionId"`
	RunID      string `json:"runId,omitempty"`
	Epoch      int64  `json:"epoch"`
	FaultDebit bool   `json:"faultDebit"`
}

func (c ChildRecoveryCommand) valid() error {
	if err := c.validParentOrigin(); err != nil {
		return err
	}
	for _, id := range [...]string{c.CommandID, c.ParentID, c.ChildID, c.RunID} {
		if err := checkID("recovery identity", id); err != nil {
			return err
		}
	}
	if c.Epoch < 1 || c.ParentID == c.ChildID {
		return ErrRunAdmission
	}
	if c.ConfirmWorktreeDigest != "" && (c.Action != ChildResume || c.IsParentResume() || !digestRE.MatchString(c.ConfirmWorktreeDigest)) {
		return ErrRunAdmission
	}
	switch c.Action {
	case ChildResume, ChildAbandon, ChildRestart, ChildReexplore:
		return nil
	}
	return invalid("unknown child recovery action")
}

// recoveryChain checks every edge, not merely the caller's asserted parent. It
// rejects a broken native marker/contract even if the relation vanished, and
// checks the historical dispatch without requiring its Run to remain active.
func recoveryChain(ctx context.Context, q rowQuerier, c ChildRecoveryCommand) (*ChildLaunchContract, bool, error) {
	var launch *ChildLaunchContract
	cognition := true
	id := c.ChildID
	for depth := range MaxRecoveryDepth + 1 {
		var marker, parent, status string
		var version int
		err := q.QueryRowContext(ctx, `SELECT COALESCE(json_extract(s.metadata_json,'$.subagent.parentSessionId'),''),COALESCE(r.parent_session_id,''),s.status,s.contract_version FROM sessions s LEFT JOIN session_relations r ON r.child_session_id=s.id WHERE s.id=?`, id).Scan(&marker, &parent, &status, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrNotFound
		}
		if err != nil {
			return nil, false, err
		}
		if fenced, err := sourceFenced(ctx, q, SourceSession, id); err != nil {
			return nil, false, err
		} else if fenced {
			return nil, false, ErrFenced
		}
		if aborted, err := hasChildLaunchAbort(ctx, q, id); err != nil {
			return nil, false, err
		} else if aborted {
			return nil, false, ErrChildLaunchAborted
		}
		if depth > 0 {
			if status == "closed" {
				return nil, false, ErrRunAdmission
			}
			if err := checkReviewedEffects(ctx, q, id, parent); err != nil {
				return nil, false, err
			}
			a, err := executedPosture(ctx, q, id)
			if err != nil {
				return nil, false, err
			}
			cognition = cognition && a != nil && a.Enabled && a.Requested != CognitionDisabled
		}
		if parent == "" {
			if depth == 0 || marker != "" || version != 0 {
				return nil, false, ErrOrphanChild
			}
			return launch, cognition, nil
		}
		if depth == 0 && parent != c.ParentID || marker != parent {
			return nil, false, ErrOrphanChild
		}
		contract, err := childLaunch(ctx, q, id)
		if err != nil {
			return nil, false, err
		}
		if contract == nil || contract.RouteDigest == "" {
			return nil, false, ErrChildLaunchContract
		}
		cognition = cognition && contract.CognitionCeiling
		if ref := contract.SpawnRef; ref != nil {
			tool := "spawn_subagent"
			if contract.Kind == "execution" {
				tool = "start_task"
			}
			var matches int
			err := q.QueryRowContext(ctx, `SELECT count(*) FROM derived_origins d JOIN session_relations r ON r.child_session_id=? WHERE d.kind='execution' AND d.execution_id=? AND d.session_id=r.parent_session_id AND d.run_id=? AND d.tool_name=? AND d.derived_from=? AND json_extract(d.spawn_claim_json,'$.version')=1 AND json_extract(d.spawn_claim_json,'$.childId')=r.child_session_id AND json_extract(d.spawn_claim_json,'$.digest')=json_extract(r.metadata_json,'$.spawnDigest')`, id, ref.ExecutionID, ref.ParentRunID, tool, encodeExecutionCallRef(ref.ToolCallID, "")).Scan(&matches)
			if err != nil {
				return nil, false, err
			}
			if matches != 1 {
				return nil, false, ErrChildLaunchContract
			}
		}
		if depth == 0 {
			launch = contract
		}
		id = parent
	}
	return nil, false, ErrOrphanChild
}

// Every unknown effect requires an explicit acknowledgement of its latest
// inspection, at the inspected epoch. A later repair/auth request supersedes
// that acknowledgement. Neither a receipt nor this predicate authorizes a Run.
func checkReviewedEffects(ctx context.Context, q rowQuerier, id, parent string) error {
	// Read one source at a time; a corrupt or superseded receipt never grants authority.
	var after int64
	for {
		var origin int64
		var execution, args, run, inspection, review string
		var epoch int64
		err := q.QueryRowContext(ctx, `SELECT d.id,d.execution_id,d.args_digest,s.current_run_id,s.run_epoch,
   COALESCE((SELECT i.command_id FROM hub_commands i WHERE i.session_id=s.id AND i.run_id=s.current_run_id AND i.verb='effect.inspect' AND json_extract(i.result,'$.executionId')=d.execution_id ORDER BY i.rowid DESC LIMIT 1),''),
   COALESCE((SELECT r.command_id FROM hub_commands r WHERE r.session_id=s.id AND r.run_id=s.current_run_id AND r.verb='effect.review' AND json_extract(r.result,'$.executionId')=d.execution_id ORDER BY r.rowid DESC LIMIT 1),'')
   FROM derived_origins d JOIN sessions s ON s.id=d.session_id WHERE d.session_id=? AND d.kind='execution' AND d.outcome='outcome_unknown' AND d.id>? ORDER BY d.id LIMIT 1`, id, after).Scan(&origin, &execution, &args, &run, &epoch, &inspection, &review)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if inspection == "" || review == "" {
			return fmt.Errorf("%w: unknown effect requires inspection and Host disposition", ErrInvalidTransition)
		}
		for _, cmd := range [...]string{inspection, review} {
			receipt, ok, err := storedReceipt(ctx, q, id, cmd)
			if err != nil {
				return err
			}
			if !ok || receipt.ParentID != parent || receipt.RunID != run || receipt.RunEpoch != epoch || receipt.ExecutionID != execution || receipt.ArgsDigest != args || receipt.OriginID != origin {
				return ErrRunAdmission
			}
			if cmd == review && (receipt.Disposition != InspectDisposeAck || receipt.InspectionID != inspection) {
				return fmt.Errorf("%w: Host has not accepted the latest inspection", ErrInvalidTransition)
			}
		}
		after = origin
	}
}

func checkRecovery(ctx context.Context, q rowQuerier, c ChildRecoveryCommand) (*ChildLaunchContract, bool, bool, error) {
	launch, on, fault, err := classifyRecovery(ctx, q, c)
	if err != nil || !fault {
		return launch, on, fault, err
	}
	remaining, err := remainingFaultRecoveries(ctx, q, c.ChildID)
	if err != nil {
		return nil, false, false, err
	}
	if remaining == 0 {
		if !isHostRecovery(ctx, c) {
			return nil, false, false, ErrRecoveryLimit
		}
		ok, err := recoveryGrant(ctx, q, c)
		if err != nil {
			return nil, false, false, err
		}
		if !ok {
			return nil, false, false, ErrRecoveryLimit
		}
	}
	return launch, on, fault, nil
}

func classifyRecovery(ctx context.Context, q rowQuerier, c ChildRecoveryCommand) (*ChildLaunchContract, bool, bool, error) {
	if err := c.valid(); err != nil {
		return nil, false, false, err
	}
	if c.ConfirmWorktreeDigest != "" && !isHostRecovery(ctx, c) {
		return nil, false, false, ErrRunAdmission
	}
	if err := checkParentResumeDispatch(ctx, q, c); err != nil {
		return nil, false, false, err
	}
	launch, cognition, err := recoveryChain(ctx, q, c)
	if err != nil {
		return nil, false, false, err
	}
	var status, run, kind, stop string
	var epoch int64
	err = q.QueryRowContext(ctx, `SELECT status,current_run_id,run_epoch,COALESCE(json_extract(error_json,'$.kind'),''),COALESCE(json_extract(error_json,'$.endCause'),'') FROM sessions WHERE id=?`, c.ChildID).Scan(&status, &run, &epoch, &kind, &stop)
	if err != nil {
		return nil, false, false, err
	}
	if run != c.RunID || epoch != c.Epoch {
		return nil, false, false, ErrRunSuperseded
	}
	if busy, err := hasUnsettledChildJobs(ctx, q, c.ChildID); err != nil {
		return nil, false, false, err
	} else if busy {
		return nil, false, false, fmt.Errorf("%w: child Jobs are not quiescent", ErrInvalidTransition)
	}
	var admitted bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=? AND state='admitted') OR EXISTS(SELECT 1 FROM derived_origins WHERE session_id=? AND kind='execution' AND outcome='admitted')`, c.ChildID, c.ChildID).Scan(&admitted); err != nil {
		return nil, false, false, err
	}
	if admitted {
		return nil, false, false, ErrInvalidTransition
	}
	if c.Action == ChildAbandon {
		if status != "interrupted" {
			return nil, false, false, ErrInvalidTransition
		}
		return launch, false, false, nil
	}
	if err := checkReviewedEffects(ctx, q, c.ChildID, c.ParentID); err != nil {
		return nil, false, false, err
	}
	if launch.Deadline != nil && !time.Now().Before(*launch.Deadline) {
		return nil, false, false, fmt.Errorf("%w: child deadline expired", ErrChildLaunchContract)
	}
	if c.Action != ChildResume {
		if status != "completed" && status != "failed" && status != "closed" {
			return nil, false, false, ErrInvalidTransition
		}
		return launch, cognition, false, nil
	}
	if status != "interrupted" {
		return nil, false, false, ErrInvalidTransition
	}
	fault := false
	switch kind {
	case KindStaleRunRecovered, "provider:availability", "storage":
		fault = true
	case "cancelled":
		if c.parentDispatch != nil && stop != "parent_ended" {
			return nil, false, false, ErrInvalidTransition
		}
		switch stop {
		case "parent_ended":
		case "", "user_stopped", "host_cancelled":
			if !isHostRecovery(ctx, c) {
				return nil, false, false, ErrRunAdmission
			}
		default:
			return nil, false, false, ErrInvalidTransition
		}
	case "max_steps", "budget:model_requests", "budget:tool_calls", "budget:tokens", "budget:cost", "output_limit":
	default:
		return nil, false, false, fmt.Errorf("%w: interruption does not admit resume", ErrInvalidTransition)
	}
	return launch, cognition, fault, nil
}

func (s *Store) AdmitChildRecovery(ctx context.Context, c ChildRecoveryCommand, newRun string) (RunAdmission, config.Budget, error) {
	var a RunAdmission
	var budget config.Budget
	if c.Action != ChildResume || checkID("new run", newRun) != nil || newRun == c.RunID {
		return a, budget, ErrRunAdmission
	}
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		launch, on, _, err := checkRecovery(ctx, conn, c)
		if err != nil {
			return err
		}
		old, err := executedPosture(ctx, conn, c.ChildID)
		if err != nil {
			return err
		}
		if old == nil || old.ParentID != c.ParentID || old.RunID != c.RunID {
			return ErrRunAdmission
		}
		a = RunAdmission{SessionID: c.ChildID, RunID: newRun, ParentID: c.ParentID, ParentRun: old.ParentRun, RecoveryCommand: c.CommandID}
		if c.parentDispatch != nil {
			a.ParentRun = c.parentDispatch.ParentRunID
		}
		a.Enabled, a.Requested, err = resumeCognition(ctx, conn, CognitionInherit, *old)
		if err != nil {
			return err
		}
		a.Enabled = a.Enabled && on
		budget, err = remainingChildBudget(ctx, conn, c.ChildID, launch.Budget)
		if err != nil {
			return err
		}
		return recordRunAdmission(ctx, conn, a)
	})
	if err != nil {
		return RunAdmission{}, config.Budget{}, err
	}
	return a, budget, nil
}

func commitChildAdmission(ctx context.Context, conn *sql.Conn, a RunAdmission, start RunStart) error {
	c := start.Recovery
	if c == nil {
		if a.RecoveryCommand != "" {
			return ErrRunAdmission
		}
		if a.ParentID != "" {
			// The reserved successor is not a normal first Start: only its
			// reserving Host command may commit the first Run.
			var pending bool
			if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM child_recovery_commands WHERE result_session=? AND action IN ('restart','re-explore') AND result_run='')`, a.SessionID).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrRunAdmission
			}
		}
		return nil
	}
	if c.Action == ChildRestart || c.Action == ChildReexplore {
		if c.ParentID != a.ParentID || c.ChildID == a.SessionID || a.RecoveryCommand != "" {
			return ErrRunAdmission
		}
		_, on, _, err := checkRecovery(ctx, conn, *c)
		if err != nil {
			return err
		}
		if a.Enabled && !on {
			return ErrRunAdmission
		}
		res, err := conn.ExecContext(ctx, `UPDATE child_recovery_commands SET result_run=? WHERE command_id=? AND action=? AND child_id=? AND parent_id=? AND previous_run=? AND previous_epoch=? AND result_session=? AND result_run=''`, start.RunID, c.CommandID, c.Action, c.ChildID, c.ParentID, c.RunID, c.Epoch, a.SessionID)
		if err != nil {
			return err
		}
		return requireOne(res, c.CommandID)
	}
	if c.Action != ChildResume || c.CommandID != a.RecoveryCommand || c.ChildID != a.SessionID || c.ParentID != a.ParentID || start.RunID == c.RunID {
		return ErrRunAdmission
	}
	launch, on, fault, err := checkRecovery(ctx, conn, *c)
	if err != nil {
		return err
	}
	if a.Enabled && !on {
		return ErrRunAdmission
	}
	if launch.Kind == "execution" {
		if err := checkChildWorktree(ctx, conn, *c, start.WorktreeDigest); err != nil {
			return err
		}
	} else if c.ConfirmWorktreeDigest != "" {
		return ErrRunAdmission
	}
	if _, err := remainingChildBudget(ctx, conn, c.ChildID, launch.Budget); err != nil {
		return err
	}
	return recordChildCommand(ctx, conn, *c, c.ChildID, start.RunID, fault)
}
func recordChildCommand(ctx context.Context, conn *sql.Conn, c ChildRecoveryCommand, resultID, run string, debit bool) error {
	_, err := conn.ExecContext(ctx, `INSERT INTO child_recovery_commands(command_id,child_id,parent_id,previous_run,previous_epoch,action,result_session,result_run,fault_debit,confirm_worktree_digest) VALUES(?,?,?,?,?,?,?,?,?,NULLIF(?,''))`, c.CommandID, c.ChildID, c.ParentID, c.RunID, c.Epoch, c.Action, resultID, run, debit, c.ConfirmWorktreeDigest)
	return err
}

// ChildCommandResult returns the committed decision, not the child's current
// lifecycle projection. Re-delivery never re-runs a command, even after reopen.
func (s *Store) ChildCommandResult(ctx context.Context, c ChildRecoveryCommand) (ChildRecoveryResult, bool, error) {
	if err := c.valid(); err != nil {
		return ChildRecoveryResult{}, false, err
	}
	if c.ConfirmWorktreeDigest != "" && !isHostRecovery(ctx, c) {
		return ChildRecoveryResult{}, false, ErrRunAdmission
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildRecoveryResult{}, false, err
	}
	defer tx.Rollback()
	if _, _, err := recoveryChain(ctx, tx, c); err != nil {
		return ChildRecoveryResult{}, false, err
	}
	var stored ChildRecoveryCommand
	stored.CommandID = c.CommandID
	var r ChildRecoveryResult
	err = tx.QueryRowContext(ctx, `SELECT child_id,parent_id,previous_run,previous_epoch,action,result_session,result_run,fault_debit,COALESCE(confirm_worktree_digest,'') FROM child_recovery_commands WHERE command_id=?`, c.CommandID).Scan(&stored.ChildID, &stored.ParentID, &stored.RunID, &stored.Epoch, &stored.Action, &r.SessionID, &r.RunID, &r.FaultDebit, &stored.ConfirmWorktreeDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return ChildRecoveryResult{}, false, err
	}
	stored.parentDispatch = c.parentDispatch // Private dispatch evidence is verified at Start, not deserialized.
	if stored != c {
		return ChildRecoveryResult{}, false, ErrRunAdmission
	}
	switch c.Action {
	case ChildResume:
		r.Epoch = c.Epoch + 1
	case ChildAbandon:
		r.Epoch = c.Epoch
	default:
		if r.RunID != "" {
			r.Epoch = 1
		}
	}
	return r, true, nil
}
func (s *Store) AbandonChild(ctx context.Context, c ChildRecoveryCommand) error {
	if c.Action != ChildAbandon {
		return ErrRunAdmission
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if _, _, _, err := checkRecovery(ctx, conn, c); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sessions SET status='closed',error_json='{"kind":"abandoned"}',updated_at=? WHERE id=?`, now(), c.ChildID); err != nil {
			return err
		}
		return recordChildCommand(ctx, conn, c, c.ChildID, c.RunID, false)
	})
}
