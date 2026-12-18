package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/config"
)

type hostRecoveryKey struct{}

type recoveryRevisionKey struct{}
type recoveryRevisionPin struct {
	command  ChildRecoveryCommand
	revision string
}

// WithRecoveryRevision binds an explicit Host decision to the source subject.
// It does not itself confer Host authority.
func WithRecoveryRevision(ctx context.Context, c ChildRecoveryCommand, revision string) context.Context {
	return context.WithValue(ctx, recoveryRevisionKey{}, recoveryRevisionPin{c, revision})
}

func (s *Store) checkRecoveryRevisionIn(ctx context.Context, conn *sql.Conn, c ChildRecoveryCommand) error {
	p, ok := ctx.Value(recoveryRevisionKey{}).(recoveryRevisionPin)
	if !ok {
		return nil
	}
	if p.command != c || p.revision == "" {
		return ErrRunAdmission
	}
	state, err := nativeChildState(ctx, conn, c.ParentID, c.ChildID)
	if err != nil {
		return err
	}
	return s.checkNativeChildRevision(ctx, conn, c.ParentID, state, c.RunID, c.Epoch, p.revision)
}

// WithHostRecovery marks one exact command at the trusted runtime Host boundary.
// Inherited contexts confer no authority over another command, child or epoch.
func WithHostRecovery(ctx context.Context, c ChildRecoveryCommand) context.Context {
	return context.WithValue(ctx, hostRecoveryKey{}, c)
}

func isHostRecovery(ctx context.Context, c ChildRecoveryCommand) bool {
	host, ok := ctx.Value(hostRecoveryKey{}).(ChildRecoveryCommand)
	return !c.IsParentResume() && ok && host == c
}

// remainingFaultRecoveries reports the ordinary allowance. A scoped Host grant
// is not available to a parent tool and never increases this projected balance.
func remainingFaultRecoveries(ctx context.Context, q rowQuerier, child string) (int, error) {
	var debits int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM child_recovery_commands WHERE child_id=? AND fault_debit=1`, child).Scan(&debits)
	if err != nil {
		return 0, err
	}
	return max(0, DefaultChildFaultRecoveries-debits), nil
}

// Bind all public intent fields, including optional confirmations when present.
func grantIntentDigest(c ChildRecoveryCommand) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return config.Digest(raw), nil
}

// recoveryGrant checks the complete immutable tuple. Scope collisions never
// return another caller's decision; only the matching Resume can spend it.
func recoveryGrant(ctx context.Context, q rowQuerier, c ChildRecoveryCommand) (bool, error) {
	var digest string
	err := q.QueryRowContext(ctx, `SELECT intent_digest FROM child_recovery_grants WHERE command_id=?`, c.CommandID).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	want, err := grantIntentDigest(c)
	if err != nil {
		return false, err
	}
	if digest != want {
		return false, ErrRunAdmission
	}
	return true, nil
}

// AuthorizeChildRecovery records permission, not execution. A grant cannot be
// stockpiled before exhaustion, transferred, or renewed at the same epoch.
func (s *Store) AuthorizeChildRecovery(ctx context.Context, c ChildRecoveryCommand, measured string) error {
	if c.Action != ChildResume || !isHostRecovery(ctx, c) {
		return ErrRunAdmission
	}
	if err := c.valid(); err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := s.checkRecoveryRevisionIn(ctx, conn, c); err != nil {
			return err
		}
		if ok, err := recoveryGrant(ctx, conn, c); err != nil {
			return err
		} else if ok {
			_, _, err = recoveryChain(ctx, conn, c)
			return err
		}
		launch, _, fault, err := classifyRecovery(ctx, conn, c)
		if err != nil {
			return err
		}
		if !fault {
			return ErrInvalidTransition
		}
		remaining, err := remainingFaultRecoveries(ctx, conn, c.ChildID)
		if err != nil {
			return err
		}
		if remaining != 0 {
			return ErrInvalidTransition
		}
		if _, err := remainingChildBudget(ctx, conn, c.ChildID, launch.Budget); err != nil {
			return err
		}
		if launch.Kind == "execution" {
			if err := checkChildWorktree(ctx, conn, c, measured); err != nil {
				return err
			}
		} else if c.ConfirmWorktreeDigest != "" {
			return ErrRunAdmission
		}
		digest, err := grantIntentDigest(c)
		if err != nil {
			return err
		}
		res, err := conn.ExecContext(ctx, `INSERT INTO child_recovery_grants(command_id,child_id,parent_id,previous_run,previous_epoch,intent_digest)
		 SELECT ?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM child_recovery_commands WHERE command_id=?) ON CONFLICT DO NOTHING`, c.CommandID, c.ChildID, c.ParentID, c.RunID, c.Epoch, digest, c.CommandID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrRunAdmission
		}
		return nil
	})
}
