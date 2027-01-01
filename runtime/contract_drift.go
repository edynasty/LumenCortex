package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Only parent-side materialization can mint a contract revision. No provider
// field, worker message or retry option selects the work unit or the revision.
type contractKey struct{}
type taskContract struct {
	TaskID   string `json:"taskId"`
	Unit     string `json:"workUnitId"`
	Revision int64  `json:"contractRev"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
}

func contractOf(r session.Relation) taskContract {
	var c taskContract
	if r.Kind != RelationExecution || json.Unmarshal(r.Metadata, &c) != nil || c.TaskID == "" || c.Unit == "" || c.Revision <= 0 {
		return taskContract{}
	}
	return c
}
func (c taskContract) drifted() bool { return c.State == "blocked" && c.Reason == "contract_drift" }

type contractTools struct{ *toolset.Set }

func (contractTools) SentinelSpecs() []protocol.ToolSpec {
	return []protocol.ToolSpec{toolset.ContractDriftSpec()}
}

// RespawnDriftedTask serializes with StartProposedTask. If first launch won
// but the parent CAS did not commit, recover that exact child, never a third.
func (s *RunSupervisor) RespawnDriftedTask(ctx context.Context, parent, id, oldID, unit string, rev, version int64) (ExecutionTask, error) {
	var zero ExecutionTask
	if rev != 1 || version < 1 || unit == "" || oldID == "" {
		return zero, ErrHubTaskPrecondition
	}
	e := s.engine
	lock, err := e.acquireRun(ctx, parent)
	if err != nil {
		return zero, err
	}
	defer lock.Release()
	if _, err = e.store.ParentRelation(ctx, parent); !errors.Is(err, sql.ErrNoRows) {
		if err == nil {
			err = ErrHubTaskPrecondition
		}
		return zero, err
	}
	if err = e.runtimeEventAccess(ctx, parent); err != nil {
		return zero, err
	}
	state, err := e.loadTaskState(ctx, parent)
	if err != nil {
		return zero, err
	}
	task, ok := state.FindTask(id)
	if !ok || task.State != taskstate.TaskStarted || state.Version != version || task.SessionID != oldID || task.WorkUnitID != unit || s.Active(oldID) {
		return zero, ErrHubTaskPrecondition
	}
	if err = e.runtimeEventAccess(ctx, oldID); err != nil {
		return zero, err
	}
	old, err := e.store.Get(ctx, oldID)
	if err != nil {
		return zero, err
	}
	if old.Status != "interrupted" && old.Status != "failed" {
		return zero, ErrHubTaskPrecondition
	}
	links, err := e.store.AllChildRelations(ctx, parent)
	if err != nil {
		return zero, err
	}
	var child string
	var seen bool
	for _, r := range links {
		c := contractOf(r)
		if c.Unit != unit {
			continue
		}
		if c.TaskID != id {
			return zero, ErrHubTaskPrecondition
		}
		switch {
		case c.Revision == rev && r.ChildSessionID == oldID && c.drifted():
			seen = true
		case c.Revision == rev+1 && child == "":
			child = r.ChildSessionID
		default:
			return zero, ErrHubTaskPrecondition
		}
	}
	if !seen {
		return zero, ErrHubTaskPrecondition
	}
	if err = e.admitHubTask(ctx, parent, state, task); err != nil {
		return zero, err
	}
	ctx = context.WithValue(ctx, contractKey{}, taskContract{TaskID: id, Unit: unit, Revision: rev + 1})
	started, err := s.materializeProposedTask(ctx, parent, child, cmp.Or(task.Agent, config.AgentWorker), task)
	if err != nil {
		return zero, err
	}
	before := state.Clone()
	now := time.Now().UTC()
	for i := range state.Tasks {
		if state.Tasks[i].ID == id {
			state.Tasks[i].SessionID = started.SessionID
			state.Tasks[i].StartedAt = &now
			break
		}
	}
	state.Reopen(now)
	if _, err = e.putTaskState(ctx, parent, taskstate.ReasonUser, state, 0, agent.HostStateEdges(before, state)); err != nil {
		return started, err
	}
	e.events.publish("worker.task.assigned", parent, map[string]any{"workerId": started.SessionID, "taskId": id, "contractRev": rev + 1})
	return started, nil
}
