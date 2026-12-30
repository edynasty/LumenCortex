package runtime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// HostRunAdmission identifies the durable Start accepted by the supervisor.
type HostRunAdmission struct {
	RunID     string
	Epoch     int64
	Effective *HostEffectiveIntent
}

// HostRunSettlement is a copy of the existing durable terminal decision. An empty status
// means the original terminal decision could not be proved; it is never a success.
type HostRunSettlement struct {
	Status string
	Kind   string
}

type hostRunStart struct {
	limits         *HostIntentLimits
	owner, request context.Context
	guard          func(context.Context, func() error) error
	settled        func(HostRunSettlement)
	durableReceipt *session.HostCommandReceipt
	botTurn        *session.BotTurn
	botChat        *session.BotChat
	goal           *goalRunStart
	admission      HostRunAdmission
}

// StartHostRun admits a request using its transport lifetime until the commit boundary.
// The supervisor owns successful Starts; transport cancellation after commit cannot stop them.
// settled observes the original durable terminal state before the supervisor releases its run lock.
func (s *RunSupervisor) StartHostRun(ctx context.Context, id string, opts AgentOptions, limits *HostIntentLimits, guard func(context.Context, func() error) error, settled func(HostRunSettlement)) (HostRunAdmission, error) {
	return s.StartHostRunWithReceipt(ctx, id, opts, limits, nil, guard, settled)
}

// StartHostRunWithReceipt is StartHostRun with an optional durable HostCommandReceipt committed
// atomically inside BeginRun's SQLite BEGIN IMMEDIATE transaction and settled durably when the run
// reaches its terminal state (HP-P2 / P2-ENG-02).
func (s *RunSupervisor) StartHostRunWithReceipt(ctx context.Context, id string, opts AgentOptions, limits *HostIntentLimits, receipt *session.HostCommandReceipt, guard func(context.Context, func() error) error, settled func(HostRunSettlement)) (HostRunAdmission, error) {
	var capacity runCapacity
	defer capacity.release()
	binding := &hostRunStart{limits: limits, guard: guard, settled: settled, durableReceipt: receipt}
	if limits != nil {
		owned := *limits
		owned.requested = agent.AgentGrant{Policy: opts.Policy, Delegation: opts.Delegation}
		owned.interactive = opts.Interactive
		binding.limits = &owned
	}
	opts.hostStart = binding
	_, _, err := s.start(ctx, id, opts, &capacity, nil)
	return binding.admission, err
}

func (s *hostRunStart) commit(ctx context.Context, commit func() error) error {
	final := func() error {
		if err := s.request.Err(); err != nil {
			return err
		}
		return commit()
	}
	if s.guard != nil {
		return s.guard(ctx, final)
	}
	return final()
}

func (s *hostRunStart) captureSettlement(e *Engine, id, runID string, epoch int64) HostRunSettlement {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row, err := e.store.Get(ctx, id)
	var terminal HostRunSettlement
	if err == nil && row.CurrentRunID == runID && row.RunEpoch == epoch {
		switch row.Status {
		case agent.StatusCompleted, agent.StatusFailed, agent.StatusInterrupted, agent.StatusWaitingGate:
			terminal.Status = row.Status
			var classified struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal(row.Error, &classified) == nil {
				terminal.Kind = classified.Kind
			}
		}
	}
	return terminal
}

func hostPreparation(start *hostRunStart, prepare func(context.Context, *agent.Options) error) func(context.Context, *agent.Options) error {
	if start == nil {
		return nil
	}
	return prepare
}

func (e *Engine) prepareAdmittedHost(ctx context.Context, owner session.RunOwner, query, workspace string, checks runChecks, inherit bool) error {
	state, err := e.loadTaskState(ctx, owner.SessionID)
	if err != nil {
		return err
	}
	var update *session.TaskStateWrite
	if len(state.Constraints) != 0 {
		if err := e.decideConstraints(ctx, owner.RunID, &state, checks); err != nil {
			return err
		}
		raw, err := state.Encode()
		if err != nil {
			return err
		}
		update = &session.TaskStateWrite{Base: state.Version, Reason: taskstate.ReasonStart, JSON: raw}
	}
	var notice protocol.Message
	var sources []string
	if inherit {
		var err error
		notice, sources, _, err = e.knowledgeIndexRow(ctx, owner.SessionID, owner.RunID, workspace, query, checks)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			e.events.publish("cognition.inheritance.failed", owner.SessionID, map[string]any{"runId": owner.RunID, "error": err.Error()})
		}
	}
	if update == nil && notice.Origin == "" {
		return ctx.Err()
	}
	seq, err := e.store.FinalizeAdmittedSetup(ctx, owner, update, notice, sources)
	if err == nil && seq >= 0 {
		e.events.publish("session.message", owner.SessionID, map[string]any{"runId": owner.RunID, "seq": seq, "role": notice.Role, "origin": notice.Origin})
	}
	return err
}
