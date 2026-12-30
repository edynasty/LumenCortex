package session

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"time"
)

var (
	ErrBotAuthority = errors.New("bot authority or workspace binding is no longer valid")
	ErrBotBusy      = errors.New("bot already has an unsettled turn")
	ErrBotConflict  = errors.New("bot identity, operation or fence conflicts with durable state")
)

// BotAuthority pins the issuer's grant generation, not a copy of its credentials.
// Revision is local to the Home and advances on every explicit enable.
type BotAuthority struct {
	BotID, ClientID string
	Generation      uint64
	Revision        int64
	ExpiresAt       time.Time
	Revoked         bool
}

type BotBinding struct {
	ID, BotID, WorkspaceID, CanonicalPath, DBIncarnation, State, Reason string
	AuthorityRevision, ScopeGeneration                                  int64
}

func botAuthority(ctx context.Context, q rowQuerier, botID string) (BotAuthority, error) {
	var a BotAuthority
	var expiry sql.NullString
	err := q.QueryRowContext(ctx, `SELECT bot_id,client_id,generation,revision,expires_at,revoked
		FROM bot_authority WHERE bot_id=?`, botID).Scan(&a.BotID, &a.ClientID, &a.Generation, &a.Revision, &expiry, &a.Revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return BotAuthority{}, ErrNotFound
	}
	if err == nil && expiry.Valid {
		a.ExpiresAt, err = time.Parse(time.RFC3339Nano, expiry.String)
	}
	return a, err
}

func (s *Store) BotAuthority(ctx context.Context, botID string) (BotAuthority, error) {
	return botAuthority(ctx, s.db, botID)
}

// EnableBot never retargets a Home or transfers bindings to a replacement grant.
func (s *Store) EnableBot(ctx context.Context, botID, clientID string, generation uint64, expiresAt time.Time) (BotAuthority, error) {
	if !idRE.MatchString(botID) || !idRE.MatchString(clientID) || generation == 0 {
		return BotAuthority{}, ErrInvalid
	}
	var a BotAuthority
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		var expiry any
		if !expiresAt.IsZero() {
			if !expiresAt.After(time.Now()) {
				return ErrBotAuthority
			}
			expiry = expiresAt.UTC().Format(time.RFC3339Nano)
		}
		// Generation is an unsigned 64-bit grant counter, not a signed SQLite integer.
		err := updateOne(ctx, conn, `INSERT INTO bot_authority(singleton,bot_id,client_id,generation,revision,expires_at,revoked)
			VALUES(1,?,?,?,1,?,0) ON CONFLICT(singleton) DO UPDATE SET client_id=excluded.client_id,
			generation=excluded.generation,revision=revision+1,expires_at=excluded.expires_at,revoked=0,reason=''
			WHERE bot_id=excluded.bot_id`, []any{botID, clientID, strconv.FormatUint(generation, 10), expiry})
		if errors.Is(err, ErrNotFound) {
			return ErrBotConflict
		}
		if err != nil {
			return err
		}
		if err := blockBotBindings(ctx, conn, botID, "authority_replaced"); err != nil {
			return err
		}
		a, err = botAuthority(ctx, conn, botID)
		return err
	})
	if err != nil {
		return BotAuthority{}, err
	}
	return a, nil
}

func (s *Store) RevokeBot(ctx context.Context, botID string, rev int64, reason string) error {
	if err := checkReason(reason); err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		err := updateOne(ctx, conn, `UPDATE bot_authority SET revoked=1,reason=CASE WHEN revoked THEN reason ELSE ? END
			WHERE bot_id=? AND revision=?`, []any{reason, botID, rev})
		if errors.Is(err, ErrNotFound) {
			return ErrBotAuthority
		}
		if err != nil {
			return err
		}
		return blockBotBindings(ctx, conn, botID, reason)
	})
}

func blockBotBindings(ctx context.Context, conn *sql.Conn, botID, reason string) error {
	if _, err := conn.ExecContext(ctx, `UPDATE bot_workspace_bindings SET state='blocked',reason=? WHERE bot_id=? AND state='active'`, reason, botID); err != nil {
		return err
	}
	return invalidateGoals(ctx, conn, botID, "", reason)
}

// The daemon checks the external grant/trust under its guard. These reads use
// only the existing Home transaction, serializing revocation with admission.
func requireBotAuthority(ctx context.Context, conn *sql.Conn, botID string, rev int64, bindingID string) error {
	a, err := botAuthority(ctx, conn, botID)
	if errors.Is(err, ErrNotFound) {
		return ErrBotAuthority
	}
	if err != nil {
		return err
	}
	if a.Revoked || a.Revision != rev || (!a.ExpiresAt.IsZero() && !a.ExpiresAt.After(time.Now())) {
		return ErrBotAuthority
	}
	if bindingID != "" {
		var active bool
		err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_workspace_bindings WHERE binding_id=?
			AND bot_id=? AND authority_revision=? AND state='active')`, bindingID, botID, rev).Scan(&active)
		if err != nil {
			return err
		}
		if !active {
			return ErrBotAuthority
		}
	}
	return nil
}

// A binding ID denotes exactly one incarnation under exactly one authority.
// Blocking it permits a new ID for that workspace, never revival of the old ID.
func (s *Store) PutBotBinding(ctx context.Context, b BotBinding) error {
	if !idRE.MatchString(b.ID) || !idRE.MatchString(b.WorkspaceID) || !idRE.MatchString(b.DBIncarnation) ||
		!filepath.IsAbs(b.CanonicalPath) || filepath.Clean(b.CanonicalPath) != b.CanonicalPath ||
		b.ScopeGeneration < 0 || (b.State != "" && b.State != "active") || b.Reason != "" {
		return ErrInvalid
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireBotAuthority(ctx, conn, b.BotID, b.AuthorityRevision, ""); err != nil {
			return err
		}
		var same bool
		err := conn.QueryRowContext(ctx, `SELECT binding_id=?1 AND bot_id=?2 AND workspace_id=?3 AND canonical_path=?4
			AND db_incarnation=?5 AND authority_revision=?6 AND scope_generation=?7 AND state='active' FROM bot_workspace_bindings
			WHERE binding_id=?1 OR (bot_id=?2 AND workspace_id=?3 AND state='active')`,
			b.ID, b.BotID, b.WorkspaceID, b.CanonicalPath, b.DBIncarnation, b.AuthorityRevision, b.ScopeGeneration).Scan(&same)
		if err == nil && !same {
			return ErrBotConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO bot_workspace_bindings(binding_id,bot_id,workspace_id,canonical_path,
			db_incarnation,authority_revision,scope_generation,state) VALUES(?,?,?,?,?,?,?,'active')`,
			b.ID, b.BotID, b.WorkspaceID, b.CanonicalPath, b.DBIncarnation, b.AuthorityRevision, b.ScopeGeneration)
		return err
	})
}

func (s *Store) BotBindings(ctx context.Context, botID string) ([]BotBinding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT binding_id,bot_id,workspace_id,canonical_path,db_incarnation,authority_revision,scope_generation,state,reason
		FROM bot_workspace_bindings WHERE bot_id=? ORDER BY workspace_id,binding_id`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var bindings []BotBinding
	for rows.Next() {
		var b BotBinding
		if err := rows.Scan(&b.ID, &b.BotID, &b.WorkspaceID, &b.CanonicalPath, &b.DBIncarnation, &b.AuthorityRevision, &b.ScopeGeneration, &b.State, &b.Reason); err != nil {
			return nil, err
		}
		bindings = append(bindings, b)
	}
	return bindings, rows.Err()
}

// AdvanceBotScope acknowledges exactly one observed change after the daemon
// verifies the target remains in scope. It cannot revive a blocked binding.
func (s *Store) AdvanceBotScope(ctx context.Context, b BotBinding) error {
	return updateOne(ctx, s.db, `UPDATE bot_workspace_bindings SET scope_generation=scope_generation+1
		WHERE binding_id=? AND authority_revision=? AND scope_generation=? AND state='active'`,
		[]any{b.ID, b.AuthorityRevision, b.ScopeGeneration})
}

func (s *Store) BlockBotBinding(ctx context.Context, id string, rev int64, reason string) error {
	if err := checkReason(reason); err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		err := updateOne(ctx, conn, `UPDATE bot_workspace_bindings SET state='blocked',reason=CASE WHEN state='active' THEN ? ELSE reason END
			WHERE binding_id=? AND authority_revision=?`, []any{reason, id, rev})
		if errors.Is(err, ErrNotFound) {
			return ErrBotAuthority
		}
		if err != nil {
			return err
		}
		return invalidateGoals(ctx, conn, "", id, reason)
	})
}
