package session

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"time"
)

// BotTurn is a body-free operation receipt. SessionID, RunID and Epoch are
// assigned together by BeginRun; neither intent nor recovery creates a Run.
type BotTurn struct {
	ID, BotID, BindingID, SessionID, RunID, State, Reason, OperationID, IntentDigest string
	ChatID                                                                           string // pinned by the claim only for explicit chat input, not a continuation
	Epoch, Fence, AuthorityRevision                                                  int64
	LeaseUntil                                                                       time.Time
}

var botIntentDigest = regexp.MustCompile(`^hmac-sha256:[0-9a-f]{64}$`)

const botTurnSelect = `SELECT turn_id,bot_id,coalesce(binding_id,''),coalesce(session_id,''),coalesce(run_id,''),
	coalesce(epoch,0),state,reason,operation_id,intent_digest,fence,authority_revision,lease_until,coalesce(chat_id,'') FROM bot_turns `

func scanBotTurn(row *sql.Row) (BotTurn, error) {
	var t BotTurn
	var until string
	err := row.Scan(&t.ID, &t.BotID, &t.BindingID, &t.SessionID, &t.RunID, &t.Epoch, &t.State, &t.Reason,
		&t.OperationID, &t.IntentDigest, &t.Fence, &t.AuthorityRevision, &until, &t.ChatID)
	if errors.Is(err, sql.ErrNoRows) {
		return BotTurn{}, ErrNotFound
	}
	if err == nil {
		t.LeaseUntil, err = time.Parse(time.RFC3339Nano, until)
	}
	return t, err
}

func botTurn(ctx context.Context, q rowQuerier, id string) (BotTurn, error) {
	return scanBotTurn(q.QueryRowContext(ctx, botTurnSelect+`WHERE turn_id=?`, id))
}

type botLeaseKey struct{}
type botLease struct {
	ID    string
	Fence int64
	Owner RunOwner
}

// WithBotTurn carries the claim issued before BeginRun and the exact committed
// owner. Neither the claim's deadline nor a fresh lookup alone proves ownership.
func WithBotTurn(ctx context.Context, t BotTurn, o RunOwner) context.Context {
	return context.WithValue(ctx, botLeaseKey{}, botLease{t.ID, t.Fence, o})
}

func liveBotTurn(ctx context.Context, c *sql.Conn, sid, rid string) error {
	l, ok := ctx.Value(botLeaseKey{}).(botLease)
	if !ok || l.Owner.SessionID != sid || l.Owner.RunID != rid {
		return ErrRunAdmission
	}
	t, err := botTurn(ctx, c, l.ID)
	if err != nil {
		return err
	}
	if t.State != "running" || t.Fence != l.Fence || t.SessionID != sid || t.RunID != rid || t.Epoch != l.Owner.Epoch || !t.LeaseUntil.After(time.Now()) {
		return ErrBotConflict
	}
	if err := requireBotAuthority(ctx, c, t.BotID, t.AuthorityRevision, t.BindingID); err != nil {
		return err
	}
	return requireOutcomeOwner(ctx, c, l.Owner, "running")
}

func (s *Store) BotTurn(ctx context.Context, id string) (BotTurn, error) {
	return botTurn(ctx, s.db, id)
}

// BotTurnByOperation resolves an admission whose daemon receipt was lost. It
// only observes the original operation; the caller must reauthorize disclosure.
func (s *Store) BotTurnByOperation(ctx context.Context, operationID string) (BotTurn, error) {
	return scanBotTurn(s.db.QueryRowContext(ctx, botTurnSelect+`WHERE operation_id=?`, operationID))
}

func (t BotTurn) sameIntent(other BotTurn) bool {
	return t.BotID == other.BotID && t.BindingID == other.BindingID && t.AuthorityRevision == other.AuthorityRevision &&
		t.OperationID == other.OperationID && t.IntentDigest == other.IntentDigest && t.ChatID == other.ChatID
}

// Shared by chat admission and the list projection. Each arm is covered by
// its single-runner partial index. A reservation counts before BeginRun, but
// only a committed direct Turn can identify a conversation.
const botRunner = `SELECT turn_id,coalesce(session_id,'') FROM bot_turns WHERE bot_id=? AND state IN ('pending','running')
 UNION ALL SELECT '','' FROM goal_attempts WHERE state!='settled'`

// ClaimBotTurn reserves the Home's single runner before any preparation. Replay
// returns the original ID and fence, not a renewal or permission to dispatch it.
// Even a past-due runner holds the slot until positively reconciled on reopen.
func (s *Store) ClaimBotTurn(ctx context.Context, t BotTurn) (BotTurn, error) {
	if !idRE.MatchString(t.ID) || !idRE.MatchString(t.OperationID) || !botIntentDigest.MatchString(t.IntentDigest) ||
		t.SessionID != "" || t.RunID != "" || t.Epoch != 0 || t.Fence != 0 || t.Reason != "" || (t.State != "" && t.State != "pending") {
		return BotTurn{}, ErrInvalid
	}
	var claimed BotTurn
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireBotAuthority(ctx, conn, t.BotID, t.AuthorityRevision, t.BindingID); err != nil {
			return err
		}
		previous, err := scanBotTurn(conn.QueryRowContext(ctx, botTurnSelect+`WHERE operation_id=?`, t.OperationID))
		if err == nil {
			if !previous.sameIntent(t) {
				return ErrBotConflict
			}
			claimed = previous
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if !t.LeaseUntil.After(time.Now()) {
			return ErrBotAuthority
		}
		var busy, reused bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(`+botRunner+`),
			EXISTS(SELECT 1 FROM bot_turns WHERE turn_id=?)`, t.BotID, t.ID).Scan(&busy, &reused); err != nil {
			return err
		}
		if reused {
			return ErrBotConflict
		}
		if busy {
			return ErrBotBusy
		}
		if t.ChatID != "" {
			b, err := readBotChat(ctx, conn, t.BotID, t.AuthorityRevision, t.ChatID)
			if err != nil {
				return err
			}
			if b.BindingID != t.BindingID || b.Archived {
				return ErrBotConflict
			}
			if err := requireIdleChat(ctx, conn, b, ""); err != nil {
				return err
			}
		}
		t.State, t.LeaseUntil = "pending", t.LeaseUntil.UTC()
		err = conn.QueryRowContext(ctx, `INSERT INTO bot_turns(turn_id,bot_id,binding_id,operation_id,intent_digest,
			authority_revision,lease_until,state,created_at,chat_id) VALUES(?,?,?,?,?,?,?,'pending',?,?) RETURNING fence`,
			t.ID, t.BotID, nullString(t.BindingID), t.OperationID, t.IntentDigest, t.AuthorityRevision,
			t.LeaseUntil.Format(time.RFC3339Nano), now(), nullString(t.ChatID)).Scan(&t.Fence)
		claimed = t
		return err
	})
	if err != nil {
		return BotTurn{}, err
	}
	return claimed, nil
}

// Inside the external commit guard, with BeginRun's writer still held. Never
// trust a caller-supplied lease deadline or allow attachment to a different Run.
func admitBotTurn(ctx context.Context, conn *sql.Conn, claim BotTurn, row Session, inputSeq *int64) error {
	t, err := botTurn(ctx, conn, claim.ID)
	if err != nil {
		return err
	}
	if !t.sameIntent(claim) || t.State != "pending" || t.Fence != claim.Fence || (t.ChatID != "") != (inputSeq != nil) ||
		(claim.SessionID != "" && claim.SessionID != row.ID) || (claim.RunID != "" && claim.RunID != row.CurrentRunID) ||
		(claim.Epoch != 0 && claim.Epoch != row.RunEpoch) {
		return ErrBotConflict
	}
	if err := requireBotAuthority(ctx, conn, t.BotID, t.AuthorityRevision, t.BindingID); err != nil {
		return err
	}
	if !t.LeaseUntil.After(time.Now()) || !t.LeaseUntil.Equal(claim.LeaseUntil) {
		return ErrBotAuthority
	}
	return updateOne(ctx, conn, `UPDATE bot_turns SET session_id=?,run_id=?,epoch=?,input_seq=?,state='running'
		WHERE turn_id=? AND fence=? AND state='pending'`, []any{row.ID, row.CurrentRunID, row.RunEpoch, inputSeq, t.ID, t.Fence})
}

// SettleBotTurn is called only after Finish, or with a short failure code on
// refused admission. A cancellation request alone does not release a live Run.
func (s *Store) SettleBotTurn(ctx context.Context, id string, fence int64, reason string) error {
	if reason != "" {
		if err := checkReason(reason); err != nil {
			return err
		}
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		t, err := botTurn(ctx, conn, id)
		if err != nil {
			return err
		}
		if t.Fence != fence {
			return ErrBotConflict
		}
		if t.State != "pending" && t.State != "running" {
			return nil
		}
		return settleBotTurn(ctx, conn, t, reason, false)
	})
}

// RecoverBotTurns requires exclusive Home ownership, after runtime reconciliation.
// The partial unique index permits at most one unsettled Turn. Never reissue it,
// even if the process died before linking a Run or recording a terminal receipt.
func (s *Store) RecoverBotTurns(ctx context.Context, botID string) error {
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		t, err := scanBotTurn(conn.QueryRowContext(ctx, botTurnSelect+`WHERE bot_id=? AND state IN ('pending','running')`, botID))
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return settleBotTurn(ctx, conn, t, "", true)
	})
}

func settleBotTurn(ctx context.Context, conn *sql.Conn, t BotTurn, reason string, recovering bool) error {
	externalStop := reason != ""
	state := "failed"
	if t.State == "running" {
		var err error
		state, reason, err = botRunTerminal(ctx, conn, t, reason)
		if err != nil {
			return err
		}
	} else if recovering {
		state, reason = "blocked", "admission_unconfirmed"
	} else if reason == "cancelled" {
		state = "cancelled"
	} else if reason == "" {
		return ErrBotBusy
	}
	if err := requireBotAuthority(ctx, conn, t.BotID, t.AuthorityRevision, t.BindingID); err != nil {
		if !errors.Is(err, ErrBotAuthority) {
			return err
		}
		if state != "cancelled" {
			state, reason = "blocked", "authority_lost"
		}
	}
	if !t.LeaseUntil.After(time.Now()) {
		if !recovering {
			return ErrBotAuthority
		}
		state, reason = "blocked", "lease_expired"
	}
	if t.State == "pending" {
		// BeginRun consumes atomically. A pending orphan therefore never
		// executed; only recovery may put its original decision back in queue.
		next := "invalidated"
		if recovering && reason == "admission_unconfirmed" {
			next = "ready"
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sentinel_continuations SET state=?,turn_id=NULL WHERE turn_id=? AND state='admitting'`, next, t.ID); err != nil {
			return err
		}
	} else {
		owner := RunOwner{SessionID: t.SessionID, RunID: t.RunID, Epoch: t.Epoch}
		var at int64
		var err error
		if !externalStop && state == "interrupted" {
			at, err = cardStopEvidence(ctx, conn, owner, recovering)
			if err != nil {
				return err
			}
		}
		card, err := publishCard(ctx, conn, owner, at > 0)
		if err != nil {
			return err
		}
		if card == "awaiting_card" {
			state, reason = card, card
		} else if card != "" {
			state, reason = "blocked", card
		}
	}
	return updateOne(ctx, conn, `UPDATE bot_turns SET state=?,reason=?,settled_at=? WHERE turn_id=? AND fence=? AND state=?`,
		[]any{state, reason, now(), t.ID, t.Fence, t.State})
}

// Read only structural terminal evidence for the exact owner. A completed
// session without a matching clean receipt is not proof of a completed Turn.
// Verification and delivery are separate results, not required for a chat answer.
func botRunTerminal(ctx context.Context, conn *sql.Conn, t BotTurn, reason string) (string, string, error) {
	var status string
	var cancelled, confirmed, fenced bool
	err := conn.QueryRowContext(ctx, `SELECT s.status,coalesce(json_extract(s.error_json,'$.kind')='cancelled',0),
		EXISTS(SELECT 1 FROM session_run_outcomes o WHERE o.session_id=s.id AND o.run_id=s.current_run_id AND o.run_epoch=s.run_epoch
			AND o.task_completed=1 AND json_extract(o.facts_json,'$.status')=s.status AND json_extract(o.facts_json,'$.clean')=1),
		EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=s.id)
		FROM sessions s WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=?`, t.SessionID, t.RunID, t.Epoch).
		Scan(&status, &cancelled, &confirmed, &fenced)
	if errors.Is(err, sql.ErrNoRows) {
		return "blocked", "run_unconfirmed", nil
	}
	if err != nil {
		return "", "", err
	}
	if status == "running" {
		return "", "", ErrBotBusy
	}
	if fenced {
		return "blocked", "source_fenced", nil
	}
	switch status {
	case "completed":
		if !confirmed {
			return "blocked", "outcome_unconfirmed", nil
		}
		if reason != "" {
			return "blocked", reason, nil
		}
		return "completed", "", nil
	case "failed":
		return "failed", "run_failed", nil
	case "interrupted":
		if cancelled {
			return "cancelled", "cancelled", nil
		}
		return "interrupted", "run_interrupted", nil
	case "waiting_gate":
		return "blocked", "waiting_gate", nil
	default:
		return "blocked", "run_unconfirmed", nil
	}
}
