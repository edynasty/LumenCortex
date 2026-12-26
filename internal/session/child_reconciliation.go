package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/config"
)

// ChildReconciliation reports what reconciling one native child found and did. Every decision is advisory at commit:
// reconciled means the database residue is classified, never that the child may execute again.
type ChildReconciliation struct {
	SessionID         string `json:"sessionId"`
	RunID             string `json:"runId"`
	RunEpoch          int64  `json:"runEpoch"`
	Status            string `json:"status"`
	Decision          string `json:"decision"`
	AppendedToolRows  int    `json:"appendedToolRows"`
	UnknownRequests   int    `json:"unknownRequests"`
	UnknownExecutions int    `json:"unknownExecutions"`
	// Verified after this reconciliation in the SAME transaction, for the subsequent effect CAS.
	RecoveryRevision string `json:"-"`
}

const (
	ChildReconciled      = "reconciled"
	ChildNeedsInspection = "needs_inspection"
	ChildNeedsRepair     = "needs_repair"
	ChildNotInterrupted  = "not_interrupted"
)

// ReconcileNativeChild classifies the database residue of one native child of parentID and settles it in one write
// transaction. It is advisory: reconciled classifies residue only and is not permission to start another Run. It executes
// nothing, sends nothing and cancels no job; a child with a queued, running or unknown job needs repair.
func (s *Store) ReconcileNativeChild(ctx context.Context, parentID, id string) (ChildReconciliation, error) {
	return s.reconcileNativeChild(ctx, parentID, id, "", 0, "")
}

func (s *Store) ReconcileNativeChildExpected(ctx context.Context, parentID, id, runID string, epoch int64, revision string) (ChildReconciliation, error) {
	if checkID("run id", runID) != nil || epoch < 1 || !digestRE.MatchString(revision) {
		return ChildReconciliation{}, ErrInvalid
	}
	return s.reconcileNativeChild(ctx, parentID, id, runID, epoch, revision)
}

func (s *Store) reconcileNativeChild(ctx context.Context, parentID, id, runID string, epoch int64, revision string) (ChildReconciliation, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkID("child session id", id); err != nil {
		return ChildReconciliation{}, err
	}
	var out ChildReconciliation
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		state, err := nativeChildState(ctx, conn, parentID, id)
		if err != nil {
			return err
		}
		if revision != "" {
			if err := s.checkNativeChildRevision(ctx, conn, parentID, state, runID, epoch, revision); err != nil {
				return err
			}
		}
		out = state
		if (out.Status != "interrupted" && out.Status != "running") || out.RunEpoch <= 0 || out.RunID == "" {
			out.Decision = ChildNotInterrupted
			return nil
		}
		unresolved, err := hasUnsettledChildJobs(ctx, conn, id)
		if err != nil {
			return err
		}
		if unresolved {
			out.Decision = ChildNeedsRepair
			return nil
		}
		n, err := s.reconcileIn(ctx, conn, id)
		if err != nil {
			return err
		}
		out.AppendedToolRows = n
		if err := conn.QueryRowContext(ctx, `
			SELECT s.status,
			       (SELECT count(*) FROM request_envelopes WHERE session_id = s.id AND state = 'unknown'),
			       (SELECT count(*) FROM derived_origins WHERE session_id = s.id AND kind = 'execution' AND outcome = 'outcome_unknown')
			FROM sessions s WHERE s.id = ?`, id).
			Scan(&out.Status, &out.UnknownRequests, &out.UnknownExecutions); err != nil {
			return err
		}
		if revision != "" {
			subject, err := s.nativeChildSubjectIn(ctx, conn, parentID, out)
			if err != nil {
				return err
			}
			out.RecoveryRevision = subject.Revision
		}
		out.Decision = ChildReconciled
		if out.UnknownExecutions > 0 {
			out.Decision = ChildNeedsInspection
		}
		return nil
	})
	if err != nil {
		return ChildReconciliation{}, err
	}
	return out, nil
}

var ErrChildSubjectChanged = errors.New("native child subject changed")

// NativeChildSubject is a body-free snapshot of the current native child.
type NativeChildSubject struct {
	SessionID string
	ParentID  string
	RunID     string
	RunEpoch  int64
	Status    string
	Revision  string
}

func (s *Store) NativeChildSubject(ctx context.Context, parentID, id string) (NativeChildSubject, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return NativeChildSubject{}, err
	}
	defer tx.Rollback()
	state, err := nativeChildState(ctx, tx, parentID, id)
	if err != nil {
		return NativeChildSubject{}, err
	}
	return s.nativeChildSubjectIn(ctx, tx, parentID, state)
}

func (s *Store) nativeChildSubjectIn(ctx context.Context, q rowQuerier, parentID string, state ChildReconciliation) (NativeChildSubject, error) {
	if state.RunEpoch < 1 || state.RunID == "" {
		return NativeChildSubject{}, ErrInvalidTransition
	}
	var contract, kind, stop string
	var pendingRequests, pendingEffects bool
	err := q.QueryRowContext(ctx, `SELECT COALESCE(contract_json,''), COALESCE(json_extract(error_json,'$.kind'),''),
		COALESCE(json_extract(error_json,'$.endCause'),''),
		EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=s.id AND state='admitted'),
		EXISTS(SELECT 1 FROM derived_origins WHERE session_id=s.id AND kind='execution' AND outcome='admitted')
		FROM sessions s WHERE s.id=?`, state.SessionID).Scan(&contract, &kind, &stop, &pendingRequests, &pendingEffects)
	if err != nil {
		return NativeChildSubject{}, err
	}
	body, err := json.Marshal(struct {
		Version, Incarnation, Parent, Child, Contract, Run, Status, StopKind, Stop string
		Epoch                                                                      int64
		PendingRequests, PendingEffects                                            bool
	}{"lc.d10.subject.v1", s.DBIncarnation(), parentID, state.SessionID, contract, state.RunID, state.Status, kind, stop, state.RunEpoch, pendingRequests, pendingEffects})
	if err != nil {
		return NativeChildSubject{}, err
	}
	return NativeChildSubject{SessionID: state.SessionID, ParentID: parentID, RunID: state.RunID, RunEpoch: state.RunEpoch, Status: state.Status, Revision: config.Digest(body)}, nil
}

func (s *Store) checkNativeChildRevision(ctx context.Context, q rowQuerier, parentID string, state ChildReconciliation, runID string, epoch int64, revision string) error {
	if state.RunID != runID || state.RunEpoch != epoch {
		return ErrRunSuperseded
	}
	subject, err := s.nativeChildSubjectIn(ctx, q, parentID, state)
	if err != nil {
		return err
	}
	if subject.Revision != revision {
		return ErrChildSubjectChanged
	}
	return nil
}

// NativeChildRecoveryPlanEntry includes a revision from the same snapshot as
// the read-only plan. Subject is nil when the native relation is unproven.
type NativeChildRecoveryPlanEntry struct {
	ParentRecoveryPlanEntry
	Subject *NativeChildSubject
	// WorktreeDigest is the last checkout sample Core took for Subject's run and epoch, empty when it
	// took none. It is an observation: unlike ChildWorktreeDrift.CurrentDigest it confirms nothing.
	WorktreeDigest string
}

func (s *Store) NativeChildRecoveryPlan(ctx context.Context, parent, after string) ([]NativeChildRecoveryPlanEntry, error) {
	if err := checkOptionalID("after", after); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkParentSession(ctx, tx, parent); err != nil {
		return nil, err
	}
	if fenced, err := sourceFenced(ctx, tx, SourceSession, parent); err != nil {
		return nil, err
	} else if fenced {
		return nil, ErrFenced
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.child_session_id,r.kind,s.status,s.run_epoch,s.current_run_id,COALESCE(json_extract(s.error_json,'$.kind'),''),COALESCE(json_extract(s.error_json,'$.endCause'),''),`+currentWorktreeWitness+` FROM session_relations r JOIN sessions s ON s.id=r.child_session_id WHERE r.parent_session_id=? AND r.child_session_id>? AND r.kind IN ('subagent','execution') ORDER BY r.child_session_id LIMIT 16`, parent, after)
	if err != nil {
		return nil, err
	}
	type item struct {
		ParentRecoveryPlanEntry
		run, kind, stop, worktree string
	}
	var page [16]item
	n := 0
	for rows.Next() {
		p := &page[n]
		if err = rows.Scan(&p.SessionID, &p.Kind, &p.Status, &p.Epoch, &p.run, &p.kind, &p.stop, &p.worktree); err != nil {
			rows.Close()
			return nil, err
		}
		n++
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	out := make([]NativeChildRecoveryPlanEntry, 0, n)
	for i := range n {
		p := &page[i]
		c := ChildRecoveryCommand{CommandID: "observe", ChildID: p.SessionID, ParentID: parent, Action: ChildResume, RunID: p.run, Epoch: p.Epoch}
		if fenced, err := sourceFenced(ctx, tx, SourceSession, p.SessionID); err != nil {
			return nil, err
		} else if fenced {
			out = append(out, NativeChildRecoveryPlanEntry{ParentRecoveryPlanEntry: ParentRecoveryPlanEntry{SessionID: p.SessionID, Withdrawn: true, Reason: "withdrawn"}})
			continue
		}
		remaining, err := remainingFaultRecoveries(ctx, tx, p.SessionID)
		if err != nil {
			return nil, err
		}
		p.FaultRemaining = &remaining
		switch {
		case p.Status != "interrupted":
			p.Reason = "not_interrupted"
		case p.kind == "cancelled" && p.stop != "parent_ended":
			p.Reason = "requires_host"
		default:
			launch, _, _, err := checkRecovery(ctx, tx, c)
			if err == nil {
				b, be := remainingChildBudget(ctx, tx, p.SessionID, launch.Budget)
				err = be
				if err == nil {
					p.Resources = &b
					p.Reason = "candidate"
				}
			}
			if err != nil {
				switch {
				case errors.Is(err, ErrRecoveryLimit):
					p.Reason = "budget_or_authorization"
				case errors.Is(err, ErrFenced), errors.Is(err, ErrOrphanChild), errors.Is(err, ErrChildLaunchContract), errors.Is(err, ErrInvalidTransition), errors.Is(err, ErrRunAdmission), errors.Is(err, ErrRunSuperseded), errors.Is(err, ErrNotFound):
					p.Reason = "requires_inspection_or_repair"
				default:
					return nil, err
				}
			}
		}
		view := NativeChildRecoveryPlanEntry{ParentRecoveryPlanEntry: p.ParentRecoveryPlanEntry}
		if p.run != "" && p.Epoch > 0 {
			state, err := nativeChildState(ctx, tx, parent, p.SessionID)
			if err == nil {
				subject, err := s.nativeChildSubjectIn(ctx, tx, parent, state)
				if err != nil {
					return nil, err
				}
				view.Subject = &subject
				if digestRE.MatchString(p.worktree) {
					view.WorktreeDigest = p.worktree
				}
			} else if !errors.Is(err, ErrFenced) && !errors.Is(err, ErrChildLaunchContract) && !errors.Is(err, ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		out = append(out, view)
	}
	return out, nil
}

// NativeChildGrant returns only a body-free fact about the retained native
// grant. checkIntent is required at execution; receipt readers may only learn
// the status of the exact native ID derived from their own Host receipt.
func (s *Store) NativeChildGrant(ctx context.Context, c ChildRecoveryCommand, checkIntent bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "unknown", err
	}
	defer tx.Rollback()
	state, err := nativeChildState(ctx, tx, c.ParentID, c.ChildID)
	if err != nil {
		return "unknown", err
	}
	var digest string
	var consumed bool
	err = tx.QueryRowContext(ctx, `SELECT g.intent_digest, EXISTS(
		SELECT 1 FROM child_recovery_commands r WHERE r.command_id=g.command_id
		AND r.child_id=g.child_id AND r.parent_id=g.parent_id AND r.previous_run=g.previous_run
		AND r.previous_epoch=g.previous_epoch AND r.action='resume' AND r.fault_debit=1 AND r.result_session=g.child_id)
		FROM child_recovery_grants g WHERE g.command_id=? AND g.child_id=? AND g.parent_id=? AND g.previous_run=? AND g.previous_epoch=?`,
		c.CommandID, c.ChildID, c.ParentID, c.RunID, c.Epoch).Scan(&digest, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return "unknown", nil
	}
	if err != nil {
		return "unknown", err
	}
	if checkIntent {
		if c.Action != ChildResume || c.IsParentResume() {
			return "unknown", ErrRunAdmission
		}
		want, err := grantIntentDigest(c)
		if err != nil {
			return "unknown", err
		}
		if digest != want {
			return "unknown", ErrRunAdmission
		}
	}
	if consumed {
		return "consumed", nil
	}
	if state.Status == "closed" || state.RunID != c.RunID || state.RunEpoch != c.Epoch {
		return "superseded", nil
	}
	return "recorded", nil
}

// NativeChildRecoveryDecision reads the exact authority record for an already
// authenticated Host intent, not the later status of the child or successor.
func (s *Store) NativeChildRecoveryDecision(ctx context.Context, nativeID, parentID, childID, runID string, epoch int64) (action, stage string, out ChildRecoveryResult, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", "unknown", ChildRecoveryResult{}, err
	}
	defer tx.Rollback()
	if _, err := nativeChildState(ctx, tx, parentID, childID); err != nil {
		return "", "unknown", ChildRecoveryResult{}, err
	}
	err = tx.QueryRowContext(ctx, `SELECT action, result_session, result_run, fault_debit
		FROM child_recovery_commands WHERE command_id=? AND parent_id=? AND child_id=? AND previous_run=? AND previous_epoch=?`,
		nativeID, parentID, childID, runID, epoch).Scan(&action, &out.SessionID, &out.RunID, &out.FaultDebit)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "unknown", ChildRecoveryResult{}, nil
	}
	if err != nil {
		return "", "unknown", ChildRecoveryResult{}, err
	}
	if out.SessionID != childID {
		if _, err := nativeChildState(ctx, tx, parentID, out.SessionID); err != nil {
			return "", "unknown", ChildRecoveryResult{}, err
		}
	}
	switch action {
	case ChildAbandon:
		out.RunID = ""
		return action, "abandoned", out, nil
	case ChildResume:
		if out.RunID == "" {
			return "", "unknown", ChildRecoveryResult{}, nil
		}
		out.Epoch = epoch + 1
		return action, "admitted", out, nil
	case ChildRestart, ChildReexplore:
		if out.RunID != "" {
			out.Epoch = 1
			return action, "admitted", out, nil
		}
		var aborted bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_checkpoints WHERE session_id=? AND reason='child.launch_aborted')`, out.SessionID).Scan(&aborted); err != nil {
			return "", "unknown", ChildRecoveryResult{}, err
		}
		if aborted {
			return action, "launch_aborted", out, nil
		}
		return action, "reserved", out, nil
	default:
		return "", "unknown", ChildRecoveryResult{}, ErrInvalid
	}
}

// nativeChildState reads one native child of parentID on q: its parent, fence, launch contract, marker and durable phase.
// It changes nothing and returns a zero value on any refusal.
func nativeChildState(ctx context.Context, q rowQuerier, parentID, id string) (ChildReconciliation, error) {
	if err := checkID("parent session id", parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkID("child session id", id); err != nil {
		return ChildReconciliation{}, err
	}
	if err := checkParentSession(ctx, q, parentID); err != nil {
		return ChildReconciliation{}, err
	}
	if _, fenced, err := sessionFence(ctx, q, id); err != nil {
		return ChildReconciliation{}, err
	} else if fenced {
		return ChildReconciliation{}, ErrFenced
	}
	c, err := childLaunch(ctx, q, id)
	if err != nil {
		return ChildReconciliation{}, err
	}
	if c == nil || c.ParentID != parentID || c.RouteDigest == "" {
		return ChildReconciliation{}, ErrChildLaunchContract
	}
	var out ChildReconciliation
	var marker string
	if err := q.QueryRowContext(ctx, `SELECT status, current_run_id, run_epoch, COALESCE(json_extract(metadata_json, '$.subagent.parentSessionId'), '') FROM sessions WHERE id = ?`, id).
		Scan(&out.Status, &out.RunID, &out.RunEpoch, &marker); err != nil {
		return ChildReconciliation{}, err
	}
	if marker != parentID || parentID == id {
		return ChildReconciliation{}, ErrChildLaunchContract
	}
	out.SessionID = id
	return out, nil
}

// hasUnsettledChildJobs reports whether a child still owns a queued, running or unknown job.
func hasUnsettledChildJobs(ctx context.Context, q rowQuerier, id string) (bool, error) {
	if err := checkSessionJobStates(ctx, q, id); err != nil {
		return false, err
	}
	var found bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE session_id = ? AND state IN ('queued','running','outcome_unknown'))`, id).Scan(&found)
	return found, err
}
