package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/protocol"
)

// RunStart is the durable write set of a Start, applied by BeginRun.
type RunStart struct {
	// RunID is the identity of the started run. When non-empty, BeginRun records an agent.start
	// checkpoint in the same transaction so sourceRunSQL resolves a started run even if it fails
	// before admitting its first main model request.
	RunID string
	// Harness must match the session's immutable binding. Empty means native LCX.
	Harness string
	// Admission is the immutable posture fixed before checks/model preparation.
	// nil keeps internal legacy callers compatible by resolving inside BeginRun.
	Admission *RunAdmission
	// Input is appended as the next user row when non-nil. Without it, a transcript whose newest row
	// is not a user row gets a runtime resume row instead, so a turn never spans runs (design §3.2, §4.6).
	Input *protocol.Message
	// Provider and Model replace the session's provider/model identity when non-nil;
	// an empty string clears the column.
	Provider *string
	Model    *string
	// ModelRef pins the session to a catalog model when non-nil. The runtime sets it for an
	// explicit change (model.user), an agent switch or first pin from the agent's list (model.agent)
	// and the first Start of a session that has no pin (model.default); a continuation on the
	// pinned model leaves it nil.
	ModelRef *string
	// AgentID pins the session to a catalog agent when non-nil (rules agent.user and agent.default).
	AgentID *string
	// TaskState is the Start's Task State version (reason "start": seeds from the run options and
	// the queued inbox edits it applied), when the Start changes Task State.
	TaskState *TaskStateWrite
	// Results are runtime rows (origin task_result) appended before Input. The Task State version
	// that advances their delivery cursor is TaskState, so rows and cursor commit together.
	Results []protocol.Message
	// Notices are runtime rows appended after Input (or the resume row): the run-start index of the
	// session's working notebooks (ADR-0020). They carry no content the session does not already hold
	// and are never the model's turn's first row.
	Notices []protocol.Message
	// NoticeSources names source sessions whose content is carried by knowledge notices.
	// Their fences and dependencies commit atomically with Start.
	NoticeSources []string
	// RetryLimit, when non-nil, sets the session's recovery contract (migration 0020). A nil value leaves the stored
	// contract as it is. A zero value disables recovery for the Start's runs.
	RetryLimit *int
	// Recovery is set only by explicit Host action or an admitted parent resume dispatch.
	Recovery     *ChildRecoveryCommand
	removedTools removedRecoveryTools // descriptive only; not read by admission
	// WorktreeDigest is the measured state under the execution child's lease, never Host input.
	WorktreeDigest string
	// CommitGuard authorizes the already prepared transaction at its commit boundary.
	CommitGuard func(context.Context, func() error) error
	// HostReceipt, when non-nil, records the durable admitted Host API receipt inside the same
	// BEGIN IMMEDIATE transaction as the Run start (P2-ENG-02).
	HostReceipt *HostCommandReceipt
	// BotTurn links a claimed manual Turn to this fresh native Run at admission, never afterwards.
	BotTurn *BotTurn
	// BotChat pins the exact chat and revision for explicit input. A Sentinel
	// continuation instead proves its destination with a consumed decision.
	BotChat *BotChat
	// Effective native ceilings are pinned on the first direct Turn. A
	// continuation may narrow these values, never grant another full budget.
	BotRequestLimit, BotToolLimit int
	BotDeadline                   time.Time
	// Dispatch reserves exactly one first Run in a dedicated target session.
	Dispatch *dispatch.Ticket
	// Goal leases are bound to a single native Run, including continuations.
	GoalLease *GoalLease
	// TaskLeaseTransfer, when non-nil, atomically validates and transfers the exact live Task Leases
	// on BeginRun's existing connection in the same BEGIN IMMEDIATE transaction as target admission.
	TaskLeaseTransfer *TaskLeaseTransfer
}

// BeginRun is the Start transaction. The caller holds the session's run lock and
// has already reconciled the transcript and validated everything that can reject
// the Start. In one BEGIN IMMEDIATE transaction it
//   - appends Results, then Input as a user row when there is one, else a resume row after a
//     non-user newest row;
//   - writes the provider/model identity;
//   - writes the Start's Task State version and consumes the inbox edits it applied;
//   - sets status = running and clears the previous cause and final.
//
// A fence on the session that no Start has projected refuses it with ErrFenced (ADR-0018 admission
// read, one indexed read): the transaction is the Start's linearization point with a revocation, so
// a revocation committed after the Start projected the thread's fences - while it decided its
// constraints or resolved its effort - leaves no running session and no Task State version behind.
//
// All of it commits or none of it does, so a Start that fails leaves no new
// transcript row and the session row as it was, and a Start that succeeds is
// already running when the loop begins. It returns the session row as committed
// (read inside the transaction, so the caller needs no read after the commit) and
// the seqs of the rows it appended, in order: one per Result, then Input or resume when appended.
//
// COMMIT runs without the caller's cancellation: once BeginRun returns, the commit
// is known to have happened, and an error means it did not.
func (s *Store) BeginRun(ctx context.Context, sessionID string, start RunStart) (Session, []int64, error) {
	if err := checkOptionalID("run id", start.RunID); err != nil {
		return Session{}, nil, err
	}
	if len(start.NoticeSources) > MaxEdgesPerCommit {
		return Session{}, nil, invalid("Start notices cite at most %d sources", MaxEdgesPerCommit)
	}
	for _, id := range start.NoticeSources {
		if err := checkID("notice source", id); err != nil {
			return Session{}, nil, err
		}
	}
	if start.TaskState != nil {
		if err := start.TaskState.validateEdges(); err != nil {
			return Session{}, nil, err
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Session{}, nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return Session{}, nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()

	var harness, status string
	var epoch int64
	var managed, target, chat bool
	if err := conn.QueryRowContext(ctx, `SELECT harness, status, run_epoch,
		EXISTS(SELECT 1 FROM session_goal_policy WHERE session_id=?1) OR EXISTS(SELECT 1 FROM goal_episodes WHERE session_id=?1),
		EXISTS(SELECT 1 FROM dispatch_tickets WHERE session_id=?1),
		EXISTS(SELECT 1 FROM bot_chats WHERE session_id=?1)
		FROM sessions WHERE id=?1`, sessionID).Scan(&harness, &status, &epoch, &managed, &target, &chat); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, nil, ErrNotFound
		}
		return Session{}, nil, err
	}
	if managed != (start.GoalLease != nil) || target != (start.Dispatch != nil) || target && (managed || start.BotTurn != nil ||
		start.RunID == "" || status != "created" || epoch != 0 || start.Recovery != nil || start.TaskLeaseTransfer != nil || len(start.Results) != 0 ||
		start.Input == nil || start.Input.Role != "user" || start.Input.Origin != "" || len(start.Notices) != 0 || len(start.NoticeSources) != 0) {
		return Session{}, nil, ErrRunAdmission
	}
	if chat && (start.BotTurn == nil || managed || target) || start.BotChat != nil && !chat ||
		(start.BotChat != nil) != (start.BotTurn != nil && start.BotTurn.ChatID != "") {
		return Session{}, nil, ErrRunAdmission
	}
	if start.Harness == "" {
		start.Harness = "lcx"
	}
	if start.Harness != harness || (harness != "lcx" && !start.validExternalStart(status, epoch)) {
		return Session{}, nil, ErrRunAdmission
	}
	checkFence := consumerFence
	if harness != "lcx" || chat {
		// Neither a peer nor a private chat may reuse a withdrawn Session.
		checkFence = sessionFence
	}
	if _, fenced, err := checkFence(ctx, conn, sessionID); err != nil {
		return Session{}, nil, err
	} else if fenced {
		return Session{}, nil, fmt.Errorf("%w: revoked before the Start committed", ErrFenced)
	}
	admission := RunAdmission{SessionID: sessionID, RunID: start.RunID}
	if start.Admission != nil {
		admission = *start.Admission
		if err := checkRunAdmission(ctx, conn, sessionID, start.RunID, admission); err != nil {
			return Session{}, nil, err
		}
	} else {
		if err := bindPosture(ctx, conn, &admission, nil, ""); err != nil {
			return Session{}, nil, err
		}
		if admission.FirstLaunch {
			return Session{}, nil, ErrRunAdmission
		}
	}
	if target && admission.ParentID != "" || harness != "lcx" && (admission.Enabled || admission.Requested != CognitionDisabled || admission.ParentID != "") {
		return Session{}, nil, ErrRunAdmission
	}
	if start.Recovery != nil {
		if err := s.checkRecoveryRevisionIn(ctx, conn, *start.Recovery); err != nil {
			return Session{}, nil, err
		}
	}
	if err := commitChildAdmission(ctx, conn, admission, start); err != nil {
		return Session{}, nil, err
	}
	runAt := time.Now().UTC().Format(time.RFC3339Nano)
	if start.RunID != "" {
		var cpSeq int64
		if err := conn.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(seq), -1) + 1 FROM session_checkpoints WHERE session_id = ?`,
			sessionID,
		).Scan(&cpSeq); err != nil {
			return Session{}, nil, err
		}
		cpRaw, err := json.Marshal(struct {
			RunID     string       `json:"runId"`
			Harness   string       `json:"harness"`
			Cognition RunAdmission `json:"cognition"`
		}{start.RunID, harness, admission})
		if err != nil {
			return Session{}, nil, err
		}
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO session_checkpoints(session_id, seq, at, reason, json) VALUES(?, ?, ?, 'agent.start', ?)`,
			sessionID, cpSeq, runAt, string(cpRaw),
		); err != nil {
			return Session{}, nil, err
		}
		if err := pruneCheckpoints(ctx, conn, sessionID); err != nil {
			return Session{}, nil, err
		}
	}
	for _, id := range start.NoticeSources {
		if err := sessionExists(ctx, conn, id); err != nil {
			return Session{}, nil, err
		}
		if _, fenced, err := sessionFence(ctx, conn, id); err != nil {
			return Session{}, nil, err
		} else if fenced {
			return Session{}, nil, fmt.Errorf("%w: a Start notice source was revoked", ErrFenced)
		}
	}
	next := int64(0)
	var newestRole sql.NullString
	if err := conn.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), -1) + 1, (SELECT role FROM session_messages WHERE session_id = ? ORDER BY seq DESC LIMIT 1)
		 FROM session_messages WHERE session_id = ?`, sessionID, sessionID,
	).Scan(&next, &newestRole); err != nil {
		return Session{}, nil, err
	}
	var decision *decisionAdmission
	if chat {
		if err := checkBotChatRun(ctx, conn, sessionID, status, epoch, start); err != nil {
			return Session{}, nil, err
		}
	}
	if start.BotTurn != nil || start.GoalLease != nil {
		decision, err = readDecisionAdmission(ctx, conn, start, sessionID, epoch)
		if err != nil {
			return Session{}, nil, err
		}
	} else if epoch > 0 {
		var direct bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turns WHERE session_id=?)`, sessionID).Scan(&direct); err != nil {
			return Session{}, nil, err
		}
		if direct {
			return Session{}, nil, ErrRunAdmission
		}
	}
	if start.BotTurn != nil && (harness != "lcx" || start.RunID == "" || admission.ParentID != "" || start.Recovery != nil ||
		epoch == 0 && (status != "created" || decision != nil) || epoch > 0 && start.BotChat == nil && (status != "interrupted" || decision == nil || start.Input != nil)) {
		return Session{}, nil, ErrRunAdmission
	}
	if (harness != "lcx" || start.BotTurn != nil || target) && epoch == 0 {
		// Start consumes exactly one initial prompt: either the existing draft
		// or (for an empty transcript) the input supplied by this transaction.
		if start.Input == nil {
			if next != 1 || newestRole.String != "user" {
				return Session{}, nil, ErrRunAdmission
			}
		} else if newestRole.Valid {
			return Session{}, nil, ErrRunAdmission
		}
	}
	rows := append([]protocol.Message(nil), start.Results...)
	if len(rows) > 0 {
		newestRole = sql.NullString{String: "user", Valid: true}
	}
	if start.Input != nil {
		rows = append(rows, *start.Input)
	} else if start.Recovery != nil && start.Recovery.Action == ChildResume {
		// Even when the predecessor left only a user row, make this a new Host
		// request, not a resend of the predecessor's unanswered envelope.
		rows = append(rows, protocol.Message{Role: "user", Origin: protocol.OriginResume, Content: "Host authorized a new Run to continue this task. Prior unanswered requests may have reached the provider. Do not repeat earlier tool effects; use the recorded results and verify current state."})
	} else if harness == "lcx" && newestRole.Valid && newestRole.String != "user" {
		rows = append(rows, protocol.Message{Role: "user", Origin: protocol.OriginResume, Content: protocol.ResumeContent})
	}
	rows = append(rows, start.Notices...)
	if start.GoalLease != nil {
		rows, err = appendDispatchNotices(ctx, conn, rows, *start.GoalLease, sessionID, start.RunID, epoch+1)
		if err != nil {
			return Session{}, nil, err
		}
	}
	if decision != nil {
		rows = append(rows, decision.notice())
	}
	var recoveryAdded bool
	if harness == "lcx" && status == "interrupted" {
		notice, ok, err := recoveryNotice(ctx, conn, sessionID, start.removedTools)
		if err != nil {
			return Session{}, nil, err
		}
		if ok {
			rows = append(rows, notice)
			recoveryAdded = true
		}
	}
	seqs := make([]int64, 0, len(rows))
	for index, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			return Session{}, nil, err
		}
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, ?, ?)`,
			sessionID, next, row.Role, string(raw)); err != nil {
			return Session{}, nil, err
		}
		if index < len(start.Results) {
			if err := stampStartResult(ctx, conn, sessionID, start.RunID, next, row); err != nil {
				return Session{}, nil, err
			}
		}
		seqs = append(seqs, next)
		if row.Origin == protocol.OriginKnowledge {
			if err := insertNoticeSources(ctx, conn, sessionID, next, start.NoticeSources); err != nil {
				return Session{}, nil, err
			}
		}
		next++
	}
	sets := `status = 'running', final = NULL, error_json = NULL, updated_at = ?, run_epoch = run_epoch + 1, current_run_id = ?`
	args := []any{runAt, start.RunID}
	if start.WorktreeDigest != "" {
		if !digestRE.MatchString(start.WorktreeDigest) {
			return Session{}, nil, ErrWorktreeUnverifiable
		}
		sets += `, metadata_json=json_set(metadata_json,'$.subagent.worktreeWitness',json_object('runId',?,'epoch',run_epoch+1,'digest',?))`
		args = append(args, start.RunID, start.WorktreeDigest)
	}
	if start.Provider != nil {
		sets += `, provider = NULLIF(?, '')`
		args = append(args, *start.Provider)
	}
	if start.Model != nil {
		sets += `, model = NULLIF(?, '')`
		args = append(args, *start.Model)
	}
	if start.ModelRef != nil {
		sets += `, model_ref = NULLIF(?, '')`
		args = append(args, *start.ModelRef)
	}
	if start.AgentID != nil {
		sets += `, agent_id = NULLIF(?, '')`
		args = append(args, *start.AgentID)
	}
	if start.RetryLimit != nil {
		current, err := getSession(ctx, conn, sessionID)
		if err != nil {
			return Session{}, nil, err
		}
		contract, err := nextRetryContract(ctx, conn, current, admission, start, time.Now().UTC())
		if err != nil {
			return Session{}, nil, err
		}
		raw, err := contract.encode()
		if err != nil {
			return Session{}, nil, err
		}
		sets += `, retry_contract_json = ?`
		args = append(args, raw)
	}
	args = append(args, sessionID)
	if _, err := conn.ExecContext(ctx, `UPDATE sessions SET `+sets+` WHERE id = ?`, args...); err != nil {
		return Session{}, nil, err
	}
	if start.TaskState != nil {
		if _, err := putTaskState(ctx, conn, sessionID, *start.TaskState); err != nil {
			return Session{}, nil, err
		}
	}
	if _, err := conn.ExecContext(ctx, `UPDATE sessions SET context_base_version=coalesce((SELECT max(version) FROM task_states WHERE session_id=?),0) WHERE id=?`, sessionID, sessionID); err != nil {
		return Session{}, nil, err
	}
	// Read the row that is about to commit; this is the last fallible step before it.
	row, err := getSession(ctx, conn, sessionID)
	if err != nil {
		return Session{}, nil, err
	}
	if row.Executor.Harness != harness {
		return Session{}, nil, ErrRunAdmission
	}
	if start.HostReceipt != nil {
		rec := *start.HostReceipt
		rec.Phase = HostReceiptAdmitted
		rec.SessionID = sessionID
		rec.RunID = row.CurrentRunID
		rec.RunEpoch = row.RunEpoch
		if err := RecordHostReceiptIn(ctx, conn, rec); err != nil {
			return Session{}, nil, err
		}
	}
	movedLeases, err := transferTaskLeasesIn(ctx, conn, sessionID, start.TaskLeaseTransfer)
	if err != nil {
		return Session{}, nil, err
	}
	commit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if target {
			if err := bindDispatchTarget(ctx, conn, *start.Dispatch, row, start.Input.Content); err != nil {
				return err
			}
		}
		if start.GoalLease != nil {
			if err := admitGoal(ctx, conn, *start.GoalLease, row, start); err != nil {
				return err
			}
		}
		if start.BotTurn != nil {
			var inputSeq *int64
			if start.BotChat != nil {
				inputSeq = &seqs[0]
			}
			if err := admitBotTurn(ctx, conn, *start.BotTurn, row, inputSeq); err != nil {
				return err
			}
		}
		if start.BotTurn != nil && decision == nil && start.BotRequestLimit > 0 {
			if err := pinTurnLimits(ctx, conn, start, sessionID); err != nil {
				return err
			}
		}
		if decision != nil {
			if err := decision.consume(ctx, conn, row); err != nil {
				return err
			}
		}
		_, err := conn.ExecContext(context.WithoutCancel(ctx), `COMMIT`)
		return err
	}
	if start.CommitGuard == nil {
		err = commit()
	} else {
		err = start.CommitGuard(ctx, commit)
	}
	if err != nil {
		return Session{}, nil, err
	}
	committed = true
	if start.TaskLeaseTransfer != nil && start.TaskLeaseTransfer.Transferred != nil {
		*start.TaskLeaseTransfer.Transferred = append([]TransferredTaskLease(nil), movedLeases...)
	}
	row.StartRecoveryNotice = recoveryAdded
	row.StartDecisionNotice = decision != nil
	return row, seqs, nil
}

func insertNoticeSources(ctx context.Context, conn *sql.Conn, id string, seq int64, sources []string) error {
	edges := make([]DerivedEdge, 0, len(sources))
	for _, source := range sources {
		var last int64
		if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), -1) FROM session_messages WHERE session_id = ?`, source).Scan(&last); err != nil {
			return err
		}
		edges = append(edges, DerivedEdge{Kind: "message", TargetRef: fmt.Sprintf("message:%s:%d", id, seq), SourceKind: SourceSession, SourceRef: source, OriginClass: OriginAgentGen, DerivedFrom: fmt.Sprintf("session:%s@%d", source, last), LineageComplete: true})
	}
	return insertEdges(ctx, conn, id, "", "", edges)
}

// FinalizeAdmittedSetup applies decisions that required executing approved checks. Publish only
// while the same Run still owns the session and no source or consumer fence prevents the write.
func (s *Store) FinalizeAdmittedSetup(ctx context.Context, owner RunOwner, state *TaskStateWrite, notice protocol.Message, sources []string) (int64, error) {
	seq := int64(-1)
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireNoticeOwner(ctx, conn, owner); err != nil {
			return err
		}
		if _, fenced, err := consumerFence(ctx, conn, owner.SessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		if state != nil {
			version, err := putTaskState(ctx, conn, owner.SessionID, *state)
			if err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `UPDATE sessions SET context_base_version=? WHERE id=?`, version, owner.SessionID); err != nil {
				return err
			}
		}
		if notice.Origin == "" {
			return nil
		}
		for _, source := range sources {
			if err := sessionExists(ctx, conn, source); err != nil {
				return err
			}
			if _, fenced, err := sessionFence(ctx, conn, source); err != nil {
				return err
			} else if fenced {
				return ErrFenced
			}
		}
		raw, err := json.Marshal(notice)
		if err != nil {
			return err
		}
		seq, err = appendMessageRow(ctx, conn, owner.SessionID, notice.Role, raw, "")
		if err != nil {
			return err
		}
		return insertNoticeSources(ctx, conn, owner.SessionID, seq, sources)
	})
	return seq, err
}
