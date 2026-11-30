package session

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

func (s *Store) childSlotDir(slot int) string {
	return filepath.Join(filepath.Dir(s.path), "child-slots", strconv.Itoa(slot))
}

// AcquireChildSlot serializes the bounded selection with other store writers, not the run.
// Only a live kernel lock occupies a slot; owner death needs no heartbeat or stale-row cleanup.
// A nil lock and nil error mean the limit was reached. Count even slots above a newly lowered limit.
func (s *Store) AcquireChildSlot(ctx context.Context, parent string, limit int) (*runlock.Lock, int, error) {
	if limit < 1 || limit > config.MaxMaxChildrenPerParent {
		return nil, 0, fmt.Errorf("invalid child limit %d", limit)
	}
	var slot *runlock.Lock
	used := 0
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := sessionExists(ctx, conn, parent); err != nil {
			return err
		}
		if _, fenced, err := sessionFence(ctx, conn, parent); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		free := -1
		for i := range config.MaxMaxChildrenPerParent {
			held, err := runlock.ExclusiveHeld(s.childSlotDir(i), parent)
			if err != nil {
				return err
			}
			if held {
				used++
			} else if free < 0 {
				free = i
			}
		}
		if used < limit {
			acquired, err := runlock.TryAcquire(s.childSlotDir(free), parent)
			slot = acquired
			return err
		}
		return nil
	})
	if err != nil {
		_ = slot.Release()
		return nil, used, err
	}
	return slot, used, nil
}

// RemoveChildSlots drops the diagnostic lock files only after the parent has been deleted.
func (s *Store) RemoveChildSlots(parent string) {
	for i := range config.MaxMaxChildrenPerParent {
		_ = runlock.Remove(s.childSlotDir(i), parent)
	}
}
