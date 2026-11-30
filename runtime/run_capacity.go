package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
)

// A launch owns these slots before creating a child, writing an admission or preparing a provider.
// A successful asynchronous Start moves both into its goroutine; a refusal returns both to the pool.
type runCapacity struct {
	parent string
	child  *runlock.Lock
	agent  func()
}

func (c *runCapacity) release() {
	if c.agent != nil {
		_ = c.child.Release()
		c.agent()
		*c = runCapacity{}
	}
}

func (e *Engine) reserveCapacity(ctx context.Context, parent string) (runCapacity, error) {
	limits, err := e.concurrency()
	if err != nil {
		return runCapacity{}, err
	}
	c := runCapacity{parent: parent}
	if parent != "" {
		var used int
		c.child, used, err = e.store.AcquireChildSlot(ctx, parent, limits.MaxChildrenPerParent)
		if err != nil {
			return runCapacity{}, err
		}
		if c.child == nil {
			return runCapacity{}, fmt.Errorf("%w (%d running, limit %d): let a running child finish (wait_subagent waits for a read-only one), then retry", ErrSubagentLimitExceeded, used, limits.MaxChildrenPerParent)
		}
	}
	c.agent, err = e.resources.AcquireAgent()
	if err != nil {
		_ = c.child.Release()
		return runCapacity{}, err
	}
	return c, nil
}

// A relation identifies whose resource slot this run occupies. It is not a
// launch credential: ordinary Host Start must still pass posture admission
// with its original options, before any child constraints are applied.
func (e *Engine) reserveRunCapacity(ctx context.Context, id string, c *runCapacity) (session.Relation, error) {
	rel, err := e.store.ParentRelation(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return session.Relation{}, err
	}
	parent := ""
	if rel.Kind == RelationExecution || rel.Kind == RelationSubagent {
		parent = rel.ParentSessionID
	}
	if c.agent != nil {
		if c.parent != parent {
			return session.Relation{}, ErrChildLaunchContract
		}
		return rel, nil
	}
	*c, err = e.reserveCapacity(ctx, parent)
	return rel, err
}
