package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/runtime"
)

func validV17D(req any) bool {
	switch r := req.(type) {
	case *hostapi.HubConfigureRequest:
		if len(r.Specs) == 0 || len(r.Specs) > taskstate.MaxTasks {
			return false
		}
		units := make([]taskstate.WorkUnit, len(r.Specs))
		for i, spec := range r.Specs {
			if !p3ID.MatchString(spec.ID) || !hubOptionalID(spec.Agent) || !hubText(spec.Goal, taskstate.MaxTaskObjectiveBytes) || len(spec.DependsOn) >= len(r.Specs) {
				return false
			}
			seen := make(map[string]bool, len(spec.DependsOn))
			for _, dep := range spec.DependsOn {
				if !p3ID.MatchString(dep) || seen[dep] {
					return false
				}
				seen[dep] = true
			}
			units[i] = taskstate.WorkUnit{ID: spec.ID, Goal: spec.Goal, DependsOn: spec.DependsOn}
		}
		// Use the same DAG checks as ConfigureHub before looking up any resource.
		return taskstate.NewWorkUnitManager(nil).Seed(units) == nil
	case *hostapi.HubControlRequest:
		return hubOptionalID(r.RunID) && validHubArgs(r)
	case *hostapi.HubMessagesSendRequest:
		return p3ID.MatchString(r.Recipient) && p3ID.MatchString(r.ID) && r.Recipient != r.Scope.SessionID && hubText(r.Body, 8192)
	case *hostapi.TaskProposedStartRequest:
		return p3ID.MatchString(r.TaskID)
	}
	return false
}

func hubOptionalID(s string) bool { return s == "" || p3ID.MatchString(s) }

func hubText(s string, limit int) bool {
	return len(s) <= limit && strings.TrimSpace(s) != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validHubArgs(r *hostapi.HubControlRequest) bool {
	var a hostapi.HubControlArgs
	if r.Args != nil {
		a = *r.Args
	}
	if !hubOptionalID(a.Agent) {
		return false
	}
	// A field meaningful for another verb is never a silent policy or targeting override.
	if r.Verb != runtime.HubVerbStart && (a.Input != "" || a.Policy != "" || a.MaxSteps != 0) ||
		r.Verb != runtime.HubVerbHandoff && (a.Target != "" || a.Note != "" || a.Mode != "" || a.Leases != nil) ||
		r.Verb != runtime.HubVerbStart && r.Verb != runtime.HubVerbHandoff && a.Agent != "" ||
		r.Verb != runtime.HubVerbSteer && a.Text != "" || r.Verb != runtime.HubVerbStep && a.Unit != "" {
		return false
	}
	switch r.Verb {
	case runtime.HubVerbStart:
		return (a.Policy == "" || a.Policy == hostapi.PolicyReadOnly || a.Policy == hostapi.PolicyWorkspace) && a.MaxSteps >= 0 && a.MaxSteps <= hostapi.MaxIntentCount && (a.Input == "" || hubText(a.Input, 64<<10))
	case runtime.HubVerbSteer:
		return hubText(a.Text, session.MaxSteerBytes)
	case runtime.HubVerbStep:
		return a.Unit == "" || a.Unit == "model" || a.Unit == "tool" || a.Unit == "turn" || a.Unit == "agent"
	case runtime.HubVerbHandoff:
		if !hubOptionalID(a.Target) || a.Note != "" && !hubText(a.Note, taskstate.MaxNoteTextBytes) {
			return false
		}
		switch runtime.HubHandoffMode(a.Mode) {
		case "", runtime.HubHandoffModeConversation:
			return len(a.Leases) == 0
		case runtime.HubHandoffModeTaskTransfer:
			if len(a.Leases) == 0 || len(a.Leases) > taskstate.MaxTasks {
				return false
			}
			seen := make(map[[2]string]bool, len(a.Leases))
			for _, ref := range a.Leases {
				key := [2]string{ref.RootID, ref.UnitID}
				if seen[key] || !p3ID.MatchString(ref.RootID) || !p3ID.MatchString(ref.UnitID) || !p3ID.MatchString(ref.LeaseID) || ref.Holder != "" && ref.Holder != r.Scope.SessionID || ref.ExpiresAt.IsZero() || ref.UpdatedAt.IsZero() {
					return false
				}
				seen[key] = true
			}
			return true
		}
	case runtime.HubVerbPause, runtime.HubVerbResume, runtime.HubVerbCancel, runtime.HubVerbRetry, runtime.HubVerbAttach, runtime.HubVerbDetach:
		return true
	}
	return false
}

func handleV17D(ctx context.Context, h *callEnv, req any) (any, error) {
	switch r := req.(type) {
	case *hostapi.HubConfigureRequest:
		sid := r.Scope.SessionID
		if err := h.engine.WP8RootAccess(ctx, sid); err != nil {
			return nil, hubHostError(h, err)
		}
		specs := make([]runtime.HubTaskSpec, len(r.Specs))
		for i, s := range r.Specs {
			specs[i] = runtime.HubTaskSpec(s)
		}
		h.markEffectInProgress()
		if err := h.engine.ConfigureHub(ctx, sid, specs); err != nil {
			return nil, hubHostError(h, err)
		}
		return hostapi.HubConfigureView{Configured: true}, nil
	case *hostapi.HubControlRequest:
		return controlV17Hub(ctx, h, r)
	case *hostapi.HubMessagesSendRequest:
		root := r.Scope.SessionID
		if err := h.engine.WP8RootAccess(ctx, root); err != nil {
			return nil, hubHostError(h, err)
		}
		h.markEffectInProgress()
		m, err := h.engine.SendWorkerMessage(ctx, root, root, r.Recipient, r.ID, r.Body)
		if err != nil {
			return nil, hubHostError(h, err)
		}
		return hostapi.HubMessagesSendView{Message: hostapi.WP8HubMessage{Seq: m.Seq, SenderID: m.SenderID, RecipientID: m.RecipientID, ID: m.ID, Body: v17Sanitize(m.Body), CreatedAt: m.CreatedAt, ReceivedAt: m.ReceivedAt, Delivery: m.Delivery}}, nil
	case *hostapi.TaskProposedStartRequest:
		// A proposed task always gets workspace authority in an isolated checkout.
		if !hubWorkspaceAllowed(h) {
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
		h.markEffectInProgress()
		if err := ctx.Err(); err != nil {
			return nil, h.p4Error(err)
		}
		t, err := h.supervisor.StartProposedTask(context.WithoutCancel(ctx), r.Scope.SessionID, r.TaskID)
		if err != nil {
			return nil, hubHostError(h, err)
		}
		return hostapi.ExecutionTaskView{SessionID: t.SessionID, ParentSessionID: t.ParentSessionID, TaskID: t.TaskID, Base: t.Base, Runtime: hostapi.SessionRuntimeView{Kind: t.Runtime.Kind, Branch: v17Sanitize(t.Runtime.Branch)}, Status: t.Status}, nil
	}
	return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
}

func hubWorkspaceAllowed(h *callEnv) bool {
	return h.cc.IntentAuthority.Policy == hostapi.PolicyWorkspace || h.cc.IntentAuthority.Policy == hostapi.PolicyFull
}

func hubHostError(h *callEnv, err error) error {
	switch {
	case errors.Is(err, session.ErrFenced), errors.Is(err, session.ErrNotFound), errors.Is(err, runtime.ErrTaskProposalNotFound):
		return hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, session.ErrExists):
		return hostapi.NewError(hostapi.CodeIdempotencyConflict, "")
	case errors.Is(err, runtime.ErrHubTaskPrecondition), errors.Is(err, runtime.ErrTaskProposalStarted), errors.Is(err, runtime.ErrExecutionTaskNeedsCommit):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	return h.p4Error(err)
}

// Native hub_commands has one database-wide primary key, unlike IPC's per-client namespace.
// Bind that key to the same identity while keeping the original ID on the wire.
func nativeHubCommandID(h *callEnv) string {
	m := h.cc.CommandMeta
	identity, _ := json.Marshal([5]string{h.engine.StateInfo().DBIncarnation, h.workspaceID, h.cc.ClientID, m.CommandNamespace, m.CommandID})
	sum := sha256.Sum256(identity)
	return "host:" + hex.EncodeToString(sum[:])
}

func controlV17Hub(ctx context.Context, h *callEnv, r *hostapi.HubControlRequest) (hostapi.HubCommandOutcomeView, error) {
	sid := r.Scope.SessionID
	out := hostapi.HubCommandOutcomeView{CommandID: h.cc.CommandMeta.CommandID, Verb: r.Verb, ExpectedRevision: r.ExpectedRevision, Status: runtime.HubRejected}
	if r.Verb == runtime.HubVerbStart || r.Verb == runtime.HubVerbRetry || r.Verb == runtime.HubVerbHandoff {
		target := sid
		if r.Args != nil && r.Args.Target != "" {
			target = r.Args.Target
		}
		_, info, err := h.engine.Session(ctx, target)
		if err != nil {
			return out, hubHostError(h, err)
		}
		if err := h.engine.HostSessionAccess(ctx, target); err != nil {
			return out, hubHostError(h, err)
		}
		row := sessionRow(info)
		// HB-D08 precedes HB-D14. Neither refusal may reserve a native command or start a run.
		if row.ParentID != "" || row.Session.Kind == "child" {
			out.Code, out.Error = "child_requires_parent", "Start this child from its parent's task."
			return out, nil
		}
		if r.Verb == runtime.HubVerbRetry {
			out.Code, out.Error = "retry_in_thread", "Continue in the conversation with current settings; Hub retry cannot preserve the original limits."
			return out, nil
		}
		if target != sid {
			// The common checkout fence covers the source. A cross-session handoff
			// must also resolve the destination before the source can be stopped.
			if _, err := h.engine.WP8OpenCheckout(ctx, target); err != nil {
				return out, hostapi.NewError(hostapi.CodeNotFound, "")
			}
		}
		if r.Verb == runtime.HubVerbHandoff && r.Args != nil {
			for _, ref := range r.Args.Leases {
				if err := h.engine.WP8SessionAccess(ctx, ref.RootID); err != nil {
					return out, hubHostError(h, err)
				}
			}
		}
		if r.Args != nil && r.Args.Policy == hostapi.PolicyWorkspace && !hubWorkspaceAllowed(h) {
			return out, hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
		if err := ctx.Err(); err != nil {
			return out, h.p4Error(err)
		}
		ctx = context.WithoutCancel(ctx)
	}
	cmd := runtime.HubCommand{SessionID: sid, RunID: r.RunID, Verb: r.Verb, ExpectedRevision: r.ExpectedRevision, CommandID: nativeHubCommandID(h)}
	if r.Args != nil {
		args, err := json.Marshal(r.Args)
		if err != nil {
			return out, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		cmd.Args = args
	}
	h.markEffectInProgress()
	result, err := h.supervisor.Command(ctx, cmd)
	out, err = hubV17Outcome(out, result, err)
	if err != nil {
		return out, hubHostError(h, err)
	}
	return out, nil
}

// Never copy a native error string: a journal failure can wrap a path or provider body.
func hubV17Outcome(out hostapi.HubCommandOutcomeView, result runtime.HubCommandResult, err error) (hostapi.HubCommandOutcomeView, error) {
	out.Status, out.Target, out.Note = result.Status, result.Target, v17Sanitize(result.Note)
	a := result.Agent
	out.Revision = a.Revision
	out.Agent = hostapi.WP8HubAgent{SessionID: a.SessionID, ParentSessionID: a.ParentSessionID, Role: a.Role, RunID: a.RunID, Agent: p4AgentMetadataID(a.Agent), Model: v17Sanitize(consumerID(a.Model)), State: a.State, Active: a.Live, Boundary: a.Boundary.Event, JobsState: "withheld", DebugState: "withheld", EvalState: "withheld"}
	if a.Live {
		out.Agent.Revision = strconv.FormatUint(a.Revision, 10)
	}
	if a.Paused != nil {
		out.Agent.PausedAt = &a.Paused.PausedAt
	}
	if a.Spend != nil {
		out.Agent.Usage = &hostapi.WP8Usage{Requests: a.Spend.Requests, PromptTokens: a.Spend.PromptTokens, CompletionTokens: a.Spend.CompletionTokens, TotalTokens: a.Spend.TotalTokens}
	}
	if err == nil {
		if out.Status == "" {
			out.Status = runtime.HubAccepted
		}
		if out.Status == runtime.HubDuplicate {
			out.Code, out.Duplicate = "duplicate", true
		}
		return out, nil
	}
	if out.Status == "" {
		out.Status = runtime.HubRejected
	}
	switch {
	case errors.Is(err, runtime.ErrHubStaleRevision):
		out.Code, out.Error = "stale_revision", "Refresh the agent view."
	case errors.Is(err, runtime.ErrHubRunInactive):
		out.Code, out.Error = "run_inactive", "A live run is required."
	case errors.Is(err, runtime.ErrRunHeld):
		out.Code, out.Error = "run_held", "The session is busy."
	case errors.Is(err, runtime.ErrHubWorktreeOwned):
		out.Code, out.Error = "worktree_owned", "Apply the worktree handoff first."
	case errors.Is(err, runtime.ErrHubCommandInvalid), errors.Is(err, runtime.ErrHubHandoffInvalid):
		out.Code, out.Error = "invalid", "Invalid Hub command."
	case errors.Is(err, runtime.ErrHubRejected), errors.Is(err, runtime.ErrHubLeaseNotHeld), errors.Is(err, runtime.ErrHubLeaseHeld):
		out.Code, out.Error = "rejected", "The current state does not allow this command."
	case errors.Is(err, runtime.ErrHubCommandPending):
		out.Code, out.Error = "pending", "The outcome is pending; refresh the agent view."
	case errors.Is(err, runtime.ErrHubCommandUnrecorded) && result.Status != runtime.HubRejected:
		out.Code, out.Error = "unrecorded", "The outcome was not recorded; refresh the agent view."
	default:
		return out, err
	}
	return out, nil
}
