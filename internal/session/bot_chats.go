package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// BotChat holds private navigation metadata only. Runs, messages and their
// provenance belong to the native Session, never to a parallel transcript.
type BotChat struct {
	ID, BotID, SessionID, Title, BindingID string
	AuthorityRevision, Revision            int64
	Archived, BindingBlocked               bool
}

func (s *Store) CreateBotChat(ctx context.Context, chat BotChat) (BotChat, error) {
	if !idRE.MatchString(chat.ID) || strings.ContainsAny(chat.ID, ".:") || chat.SessionID != "" || chat.Archived ||
		chat.Revision < 0 || chat.Revision > 1 || chat.ID == "main" && chat.BindingID != "" ||
		len(chat.Title) > 160 || !utf8.ValidString(chat.Title) || strings.TrimSpace(chat.Title) == "" || strings.IndexFunc(chat.Title, unicode.IsControl) >= 0 {
		return BotChat{}, ErrInvalid
	}
	chat.Revision, chat.SessionID, chat.BindingBlocked = 1, chat.ID, false
	if chat.ID == "main" {
		chat.SessionID = newGoalID("session_")
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		if err := requireBotAuthority(ctx, c, chat.BotID, chat.AuthorityRevision, chat.BindingID); err != nil {
			return err
		}
		var exists, fenced bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?1)
		 OR EXISTS(SELECT 1 FROM bot_chats WHERE bot_id=?2 AND authority_revision=?3 AND chat_id=?4),
		 EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=?1)`,
			chat.SessionID, chat.BotID, chat.AuthorityRevision, chat.ID).Scan(&exists, &fenced); err != nil {
			return err
		}
		if fenced {
			return ErrFenced
		}
		if exists {
			return ErrBotConflict
		}
		if err := insertSession(ctx, c, Session{ID: chat.SessionID, Status: "created", Goal: "Private conversation"}); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO bot_chats(bot_id,authority_revision,chat_id,session_id,binding_id,title) VALUES(?,?,?,?,?,?)`,
			chat.BotID, chat.AuthorityRevision, chat.ID, chat.SessionID, nullString(chat.BindingID), chat.Title)
		return err
	})
	if err != nil {
		return BotChat{}, err
	}
	return chat, nil
}

// Authorize the title in the same snapshot as the read. The daemon separately
// checks the live client grant and target scope before disclosing a bound chat.
const botChatSelect = `SELECT b.chat_id,b.bot_id,b.session_id,b.title,coalesce(b.binding_id,''),b.authority_revision,b.revision,b.archived,coalesce(w.state='blocked',0)
 FROM bot_chats b JOIN bot_authority a ON a.bot_id=b.bot_id AND a.revision=b.authority_revision
 LEFT JOIN bot_workspace_bindings w ON w.binding_id=b.binding_id AND w.bot_id=b.bot_id AND w.authority_revision=b.authority_revision
 WHERE a.revoked=0 AND (a.expires_at IS NULL OR julianday(a.expires_at)>julianday('now'))
 AND (b.binding_id IS NULL OR w.state IN ('active','blocked')) `

func scanBotChat(row interface{ Scan(...any) error }) (BotChat, error) {
	var b BotChat
	var title sql.NullString
	err := row.Scan(&b.ID, &b.BotID, &b.SessionID, &title, &b.BindingID, &b.AuthorityRevision, &b.Revision, &b.Archived, &b.BindingBlocked)
	if errors.Is(err, sql.ErrNoRows) {
		return BotChat{}, ErrNotFound
	}
	if err != nil {
		return BotChat{}, err
	}
	if !title.Valid {
		return BotChat{}, ErrFenced
	}
	b.Title = title.String
	return b, nil
}

func readBotChat(ctx context.Context, q rowQuerier, botID string, authorityRevision int64, id string) (BotChat, error) {
	return scanBotChat(q.QueryRowContext(ctx, botChatSelect+`AND b.bot_id=? AND b.authority_revision=? AND b.chat_id=?`, botID, authorityRevision, id))
}

func (s *Store) BotChat(ctx context.Context, botID string, authorityRevision int64, id string) (BotChat, error) {
	return readBotChat(ctx, s.db, botID, authorityRevision, id)
}

// Filter by the caller's scoped bindings before LIMIT, so even a pagination
// cursor cannot reveal an out-of-scope chat ID. No IDs means Home-only.
func (s *Store) BotChats(ctx context.Context, botID string, authorityRevision int64, after string, limit int, bindingIDs []string) ([]BotChat, error) {
	if limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	allowed, err := json.Marshal(bindingIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, botChatSelect+`AND b.bot_id=? AND b.authority_revision=? AND b.title IS NOT NULL AND b.chat_id>?
 AND (b.binding_id IS NULL OR b.binding_id IN (SELECT value FROM json_each(?))) ORDER BY b.chat_id LIMIT ?`, botID, authorityRevision, after, string(allowed), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chats []BotChat
	for rows.Next() {
		b, err := scanBotChat(rows)
		if err != nil {
			return nil, err
		}
		chats = append(chats, b)
	}
	return chats, rows.Err()
}

// A ready decision owns the next Run even before a worker claims it. An
// explicit pending claim has no Session link until BeginRun, so match it by
// chat identity. Only that claim itself may enter its admission transaction.
func requireIdleChat(ctx context.Context, c *sql.Conn, b BotChat, admitting string) error {
	var busy bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?1 AND status='running')
	 OR EXISTS(SELECT 1 FROM bot_turns WHERE bot_id=?2 AND state IN ('pending','running') AND turn_id<>?5
	 AND (session_id=?1 OR (authority_revision=?3 AND chat_id=?4)))
	 OR EXISTS(SELECT 1 FROM sentinel_cards WHERE session_id=?1 AND state IN ('staged','pending'))
	 OR EXISTS(SELECT 1 FROM sentinel_continuations n JOIN sentinel_cards k USING(card_id) WHERE k.session_id=?1 AND n.state IN ('ready','admitting'))`,
		b.SessionID, b.BotID, b.AuthorityRevision, b.ID, admitting).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return ErrBotBusy
	}
	return nil
}

// BeginRun holds the writer. Check the persisted destination, not just the
// caller's copy. A continuation must additionally match the exact prior Run
// and decision in readDecisionAdmission; it cannot carry fresh user input.
func checkBotChatRun(ctx context.Context, c *sql.Conn, sid, status string, epoch int64, start RunStart) error {
	t := start.BotTurn
	if err := requireBotAuthority(ctx, c, t.BotID, t.AuthorityRevision, t.BindingID); err != nil {
		return err
	}
	b, err := scanBotChat(c.QueryRowContext(ctx, botChatSelect+`AND b.session_id=?`, sid))
	if err != nil {
		return err
	}
	if b.Archived || b.BotID != t.BotID || b.AuthorityRevision != t.AuthorityRevision || b.BindingID != t.BindingID {
		return ErrBotConflict
	}
	if start.BotChat == nil {
		if epoch == 0 || start.Input != nil {
			return ErrRunAdmission
		}
		return nil
	}
	if b.ID != t.ChatID || b != *start.BotChat {
		return ErrBotConflict
	}
	if start.Input == nil || start.Input.Role != "user" || start.Input.Origin != "" || len(start.Results) != 0 ||
		len(start.Input.Content) > 8192 || !utf8.ValidString(start.Input.Content) || strings.TrimSpace(start.Input.Content) == "" ||
		start.BotRequestLimit <= 0 || epoch > 0 && status != "completed" && status != "interrupted" && status != "failed" {
		return ErrRunAdmission
	}
	if err := requireIdleChat(ctx, c, b, t.ID); err != nil || epoch == 0 {
		return err
	}
	// Cancellation may leave an unknown provider send, but fresh input never
	// replays that envelope. An unsettled tool effect is not safe to continue.
	var previous RunOwner
	err = c.QueryRowContext(ctx, `SELECT t.session_id,t.run_id,t.epoch FROM bot_turns t JOIN sessions s
	 ON s.id=t.session_id AND s.run_epoch=t.epoch AND s.current_run_id=t.run_id
	 WHERE s.id=? AND t.settled_at IS NOT NULL AND t.state!='awaiting_card'
	 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE session_id=s.id AND kind='execution' AND outcome='outcome_unknown')`, sid).
		Scan(&previous.SessionID, &previous.RunID, &previous.Epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBotConflict
	}
	if err != nil {
		return err
	}
	ok, err := outcomeSettled(ctx, c, previous, -1)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBotBusy
	}
	return nil
}

func chatForChange(ctx context.Context, c *sql.Conn, expected BotChat) (BotChat, error) {
	if expected.ID == "main" {
		return BotChat{}, ErrInvalidTransition
	}
	// Archiving and erasure are privacy controls, not execution. Keep the
	// current Home authority and binding identity, including blocked targets.
	if err := requireBotAuthority(ctx, c, expected.BotID, expected.AuthorityRevision, ""); err != nil {
		return BotChat{}, err
	}
	b, err := readBotChat(ctx, c, expected.BotID, expected.AuthorityRevision, expected.ID)
	if err != nil {
		return BotChat{}, err
	}
	if b.SessionID != expected.SessionID || b.BindingID != expected.BindingID || b.Revision != expected.Revision || b.Archived != expected.Archived {
		return BotChat{}, ErrBotConflict
	}
	return b, requireIdleChat(ctx, c, b, "")
}

func (s *Store) SetBotChatArchived(ctx context.Context, chat BotChat, archived bool) (BotChat, error) {
	var updated BotChat
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		b, err := chatForChange(ctx, c, chat)
		if err != nil {
			return err
		}
		if !archived && b.BindingBlocked {
			return ErrBotAuthority
		}
		if b.Archived == archived {
			return ErrInvalidTransition
		}
		if err := updateOne(ctx, c, `UPDATE bot_chats SET archived=?,revision=revision+1 WHERE session_id=? AND revision=?`, []any{archived, b.SessionID, b.Revision}); err != nil {
			return err
		}
		b.Archived, b.Revision = archived, b.Revision+1
		updated = b
		return nil
	})
	if err != nil {
		return BotChat{}, err
	}
	return updated, nil
}

// CheckBotChatDelete is a preflight under the daemon's Home lock. Keep that
// lock through Engine.DeleteSession; the native privacy fence owns cleanup.
func (s *Store) CheckBotChatDelete(ctx context.Context, chat BotChat) error {
	return s.writeTx(ctx, func(c *sql.Conn) error {
		b, err := chatForChange(ctx, c, chat)
		if err != nil {
			return err
		}
		if !b.Archived {
			return ErrInvalidTransition
		}
		return nil
	})
}
