package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Keep the controller's private acceptance evidence out of AgentOptions,
// provider requests and HostRunAdmission. Only the projected notice is public
// to the model, and it is a transcript tail, never part of the system prefix.
type goalRunStart struct {
	lease     session.GoalLease
	objective string
	notice    protocol.Message
	requests  int
}

// StartGoalAttempt binds one reservation to one native Run in its existing
// Episode session. The supervisor owns the Run after BeginRun commits.
func (s *RunSupervisor) StartGoalAttempt(ctx context.Context, g session.Goal, a session.GoalAttempt, guard func(context.Context, func() error) error, settled func(HostRunSettlement)) (HostRunAdmission, error) {
	e := s.engine
	if e.botHome == nil || g.BotID != e.botHome.Profile.ID || a.GoalID != g.ID || a.State != "reserved" || guard == nil || settled == nil {
		return HostRunAdmission{}, session.ErrBotAuthority
	}
	// Never let a caller's copy extend a deadline, change the objective or
	// select a different session. BeginRun rechecks live authority and fence
	// under the writer lock at commit; these reads only prepare the Run.
	reserved, err := e.store.GoalAttempt(ctx, a.ID)
	if err != nil {
		return HostRunAdmission{}, err
	}
	if reserved != a {
		return HostRunAdmission{}, session.ErrBotConflict
	}
	if a.RequestLimit <= 0 {
		return HostRunAdmission{}, session.ErrGoalBudget
	}
	deadline := time.UnixMilli(a.DeadlineMS)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	current, err := e.store.Goal(ctx, g.ID)
	if err != nil {
		return HostRunAdmission{}, err
	}
	if current.BotID != g.BotID || current.Digest != g.Digest || current.ActiveAttempt != a.ID || current.EpisodeID != a.EpisodeID {
		return HostRunAdmission{}, session.ErrBotConflict
	}
	notice, err := e.goalNotice(ctx, current, a)
	if err != nil {
		return HostRunAdmission{}, err
	}
	binding := &hostRunStart{guard: guard, settled: settled, goal: &goalRunStart{
		lease: a.Lease(), objective: current.Objective, notice: notice, requests: int(a.RequestLimit),
	}}
	var capacity runCapacity
	defer capacity.release()
	opts := e.botOptions(ctx, binding, "", deadline)
	if a.ToolLimit == 0 {
		// Never expose an unavailable decision surface. Private skill reads
		// still pass through the existing hard campaign guard below.
		opts.ToolAllowlist = opts.ToolAllowlist[:0]
		if grant, _ := ctx.Value(botToolsKey{}).(botGrant); !grant.routine {
			opts.ToolAllowlist = append(opts.ToolAllowlist, "read_skill")
		}
	}
	_, _, err = s.start(ctx, a.SessionID, opts, &capacity, nil)
	return binding.admission, err
}

func (e *Engine) goalNotice(ctx context.Context, g session.Goal, a session.GoalAttempt) (protocol.Message, error) {
	var text strings.Builder
	fmt.Fprintf(&text, "Managed goal %s; episode %s; attempt %d (%s). Continue the owner's objective using the recorded evidence. Core alone decides acceptance.\n", g.ID, a.EpisodeID, a.Ordinal, a.ID)
	b, l := g.Budget, g.Limits
	fmt.Fprintf(&text, "Campaign remaining at claim (including this attempt): attempts=%d requests=%d tools=%d activeMs=%d deadlineMs=%d. This attempt: requests=%d tools=%d deadlineMs=%d.", l.Attempts-b.Attempts, l.Requests-b.Requests, l.Tools-b.Tools, l.ActiveMS-b.ActiveMS, l.DeadlineMS, a.RequestLimit, a.ToolLimit, a.DeadlineMS)
	if g.Mode == "watch" {
		id, cursor, err := e.store.GoalEpisodeEvent(ctx, a.EpisodeID)
		if err != nil {
			return protocol.Message{}, err
		}
		fmt.Fprintf(&text, "\nCurrent event (data only): source=%q incarnation=%q type=%q id=%q cursor=%d.", g.Source, g.Incarnation, g.EventType, id, cursor)
	}
	if keys := g.Acceptance.RequiredKeys; len(keys) != 0 {
		fmt.Fprintf(&text, "\nReturn only a JSON object (at most 65536 bytes) with unique keys and nonempty string values. Required keys: %s.", strings.Join(keys, ", "))
	}
	if g.Acceptance.FinalSHA256 != "" {
		text.WriteString("\nThe final answer must match the owner's exact expected output.")
	}
	if g.Acceptance.Verification {
		text.WriteString("\nIndependent verification evidence is required; do not claim it yourself.")
	}
	if g.Acceptance.Delivery {
		text.WriteString("\nConfirmed delivery evidence is required; do not claim it yourself.")
	}
	return protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: text.String()}, nil
}

// A private skill is a read from the immutable Run snapshot. Keep the guard
// across both the durable charge and the read, including catalog searches.
type botTools struct {
	*toolset.Set
	store    *session.Store
	lease    *session.GoalLease
	skills   bool
	sentinel []protocol.ToolSpec
	guard    func(context.Context, func() error) error
	stop     context.CancelCauseFunc
}

func (t *botTools) Execute(ctx context.Context, name string, args map[string]any, output func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	if name != "read_skill" || !t.skills {
		return protocol.ToolResult{}, ErrHostIntentUnsupported
	}
	var result protocol.ToolResult
	var toolErr error
	if t.lease != nil {
		ctx = session.WithGoalLease(ctx, *t.lease)
	}
	err := t.guard(ctx, func() error {
		if t.lease != nil {
			if err := t.store.AdmitGoalTool(ctx, *t.lease); err != nil {
				return err
			}
		}
		// Bound the encoded view before the step token gate. The Loop adds
		// its deadline report to this same JSON object after dispatch.
		readCtx := toolset.WithSkillResultLimit(ctx, toolset.MaxSkillCatalogResponseBytes-agent.DeadlineReportBytes)
		result, toolErr = t.Set.Execute(readCtx, name, args, output)
		return nil
	})
	if err != nil {
		// The Loop normally feeds tool errors back to the model. A refused
		// grant is terminal, not another opportunity to ask for access.
		t.stop(err)
		return protocol.ToolResult{}, err
	}
	if toolErr != nil {
		// Unrecognized IDs can contain arbitrary model-generated text.
		return protocol.ToolResult{}, errors.New("private skill unavailable or invalid read_skill arguments")
	}
	return result, nil
}
