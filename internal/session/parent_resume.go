package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/edynasty/LumenCortex/config"
)

// The caller supplies only a child and its observed epoch. The loop supplies the
// actual admitted execution and the delegation capabilities of that request.
type parentResumeKey struct{}
type ParentResumeDispatch struct {
	Ref                    SpawnRef
	CanExplore, CanExecute bool
	Budget                 config.Budget
}

func WithParentResumeDispatch(ctx context.Context, ref SpawnRef, explore, execute bool, budget config.Budget) context.Context {
	return context.WithValue(ctx, parentResumeKey{}, ParentResumeDispatch{ref, explore, execute, budget})
}
func ParentResumeDispatchFrom(ctx context.Context) (ParentResumeDispatch, bool) {
	d, ok := ctx.Value(parentResumeKey{}).(ParentResumeDispatch)
	return d, ok
}

const parentResumePrefix = "parent-resume:"

func NewParentResumeCommand(parent, child, run string, epoch int64, ref SpawnRef) ChildRecoveryCommand {
	return ChildRecoveryCommand{CommandID: parentResumePrefix + ref.ExecutionID, ParentID: parent, ChildID: child, RunID: run, Epoch: epoch, Action: ChildResume, parentDispatch: &ref}
}
func (c ChildRecoveryCommand) IsParentResume() bool { return c.parentDispatch != nil }
func (c ChildRecoveryCommand) validParentOrigin() error {
	ref := c.parentDispatch
	if ref == nil {
		if strings.HasPrefix(c.CommandID, parentResumePrefix) {
			return ErrRunAdmission
		}
		return nil
	}
	if c.Action != ChildResume || c.CommandID != parentResumePrefix+ref.ExecutionID || ref.ExecutionID == "" || ref.ToolCallID == "" || ref.ParentRunID == "" || ref.ParentEpoch < 1 {
		return ErrRunAdmission
	}
	return nil
}

// checkParentResumeDispatch runs again inside BeginRun. The admitted execution
// must still be open, owned by the parent's current epoch and backed by precisely
// one answered main call for this child and previous epoch. A callback, a
// mutable hook redirect and a historical/sibling execution are not authority.
func checkParentResumeDispatch(ctx context.Context, q rowQuerier, c ChildRecoveryCommand) error {
	ref := c.parentDispatch
	if ref == nil {
		return nil
	}
	call := encodeExecutionCallRef(ref.ToolCallID, "")
	if call == execOverflowCallRef {
		return ErrRunAdmission
	}
	var n, matches int
	err := q.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(json_extract(t.value,'$.name')='resume_subagent'
 AND json_type(t.value,'$.arguments.child_session_id')='text' AND json_extract(t.value,'$.arguments.child_session_id')=?
 AND json_type(t.value,'$.arguments.epoch')='integer' AND json_extract(t.value,'$.arguments.epoch')=?
 AND (SELECT count(*) FROM json_each(t.value,'$.arguments'))=2),0)
 FROM sessions p JOIN derived_origins d ON d.session_id=p.id AND d.run_id=p.current_run_id
 JOIN request_envelopes e ON e.request_id=d.source_ref AND e.session_id=p.id AND e.run_id=p.current_run_id
 JOIN session_messages m ON m.session_id=p.id AND m.seq=e.answered_seq, json_each(m.json,'$.tool_calls') t
 WHERE p.id=? AND p.current_run_id=? AND p.run_epoch=? AND p.status='running' AND d.kind='execution'
 AND d.execution_id=? AND d.derived_from=? AND d.tool_name='resume_subagent' AND d.outcome='admitted'
 AND e.state='answered' AND e.purpose=? AND m.role='assistant' AND json_extract(t.value,'$.id')=?`, c.ChildID, c.Epoch, c.ParentID, ref.ParentRunID, ref.ParentEpoch, ref.ExecutionID, call, PurposeMain, ref.ToolCallID).Scan(&n, &matches)
	if err != nil {
		return err
	}
	if n != 1 || matches != 1 {
		return ErrRunAdmission
	}
	return nil
}

// CheckParentResume performs the same eligibility check before reconciliation
// can write anything. A parent cannot use resume as a stale-run repair command.
func (s *Store) CheckParentResume(ctx context.Context, c ChildRecoveryCommand) error {
	if !c.IsParentResume() {
		return ErrRunAdmission
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _, _, err = checkRecovery(ctx, tx, c)
	return err
}

// ParentRecoveryPlanEntry is an observation, not authority or a content feed.
// No goals, errors, transcripts, model responses, workspace paths or commands.
type ParentRecoveryPlanEntry struct {
	SessionID      string         `json:"sessionId"`
	Kind           string         `json:"kind,omitempty"`
	Status         string         `json:"status,omitempty"`
	Epoch          int64          `json:"epoch,omitempty"`
	Reason         string         `json:"reason"`
	Withdrawn      bool           `json:"withdrawn,omitempty"`
	FaultRemaining *int           `json:"faultRecoveriesRemaining,omitempty"`
	Resources      *config.Budget `json:"remainingBudget,omitempty"`
}

// ParentRecoveryPlan pages direct children in one read snapshot. Unbounded
// resources are zero in Budget as at admission. Missing balances are unknown.
func (s *Store) ParentRecoveryPlan(ctx context.Context, parent, after string) ([]ParentRecoveryPlanEntry, error) {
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
	rows, err := tx.QueryContext(ctx, `SELECT r.child_session_id,r.kind,s.status,s.run_epoch,s.current_run_id,COALESCE(json_extract(s.error_json,'$.kind'),''),COALESCE(json_extract(s.error_json,'$.endCause'),'') FROM session_relations r JOIN sessions s ON s.id=r.child_session_id WHERE r.parent_session_id=? AND r.child_session_id>? AND r.kind IN ('subagent','execution') ORDER BY r.child_session_id LIMIT 16`, parent, after)
	if err != nil {
		return nil, err
	}
	type item struct {
		ParentRecoveryPlanEntry
		run, kind, stop string
	}
	var page [16]item
	n := 0
	for rows.Next() {
		p := &page[n]
		if err = rows.Scan(&p.SessionID, &p.Kind, &p.Status, &p.Epoch, &p.run, &p.kind, &p.stop); err != nil {
			rows.Close()
			return nil, err
		}
		n++
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	out := make([]ParentRecoveryPlanEntry, 0, n)
	for i := range n {
		p := &page[i]
		c := ChildRecoveryCommand{CommandID: "observe", ChildID: p.SessionID, ParentID: parent, Action: ChildResume, RunID: p.run, Epoch: p.Epoch}
		if fenced, err := sourceFenced(ctx, tx, SourceSession, p.SessionID); err != nil {
			return nil, err
		} else if fenced {
			out = append(out, ParentRecoveryPlanEntry{SessionID: p.SessionID, Withdrawn: true, Reason: "withdrawn"})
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
		out = append(out, p.ParentRecoveryPlanEntry)
	}
	return out, nil
}
