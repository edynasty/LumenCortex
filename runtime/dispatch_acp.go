package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Pin the effective executable and child environment, not just the registry
// name. The independent checkout is bound by the ticket, not this digest.
func (e *Engine) ompLaunch(root string) (acpclient.Launch, string, error) {
	launch, err := acpclient.ResolveDispatch(e.workspace, root)
	if err != nil {
		return acpclient.Launch{}, "", err
	}
	identity, err := dispatchExecutableID(launch.Path)
	if err != nil {
		return acpclient.Launch{}, "", err
	}
	pin, err := json.Marshal(struct {
		Workspace, Incarnation, Executable, Path, Auth string
		Args, Env                                      []string
	}{e.workspace, e.state.DBIncarnation, identity, launch.Path, launch.AuthMethod, launch.Args, launch.Env})
	if err != nil {
		return acpclient.Launch{}, "", acpclient.ErrSetup
	}
	return launch, config.Digest(pin), nil
}

func (e *Engine) assessOMPDispatch(ctx context.Context, spec dispatch.Spec) (dispatch.Assessment, error) {
	a := dispatch.Assessment{Harness: dispatch.OMP}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if err := e.ValidateHarness(dispatch.OMP); err != nil {
		a.Reason = harnessStatus(err)
		return a, nil
	}
	a.Registered = true
	if spec.Limits.Requests != 0 || spec.Limits.Tools != 0 || spec.Limits != (dispatch.Limits{}) && !spec.Limits.ExternalFallback {
		a.Reason = "unsupported_budget"
		return a, nil
	}
	_, digest, err := e.ompLaunch(e.workspace)
	if err != nil {
		a.Reason = harnessStatus(err)
		return a, nil
	}
	a.ConfigDigest, a.Reason = digest, "not_probed"
	return a, ctx.Err()
}

// ProbeDispatch never creates a local session, borrows a parked peer or sends
// a business prompt. A successful probe is a snapshot, not an execution grant.
func (e *Engine) ProbeDispatch(ctx context.Context, spec dispatch.Spec) (dispatch.Assessment, error) {
	a, err := e.DispatchAssessment(ctx, spec)
	if err != nil || spec.Harness != dispatch.OMP || a.ConfigDigest == "" {
		return a, err
	}
	probe, release, err := e.beginHarnessProbe(ctx, "", dispatch.OMP)
	if err != nil {
		return a, err
	}
	defer release()
	launch, digest, err := e.ompLaunch(e.workspace)
	if err != nil || digest != a.ConfigDigest {
		a.Reason = "config_changed"
		a.ConfigDigest = ""
		return a, nil
	}
	path := catalogPath(e.workspace, launch)
	res, err := acpclient.RunDispatch(probe, launch, spec.Model, spec.Mode, "", nil, acpclient.Callbacks{})
	if probe.Err() != nil {
		return a, probe.Err()
	}
	if _, after, failure := e.ompLaunch(e.workspace); failure != nil || after != digest {
		a.Reason = "config_changed"
		a.ConfigDigest = ""
		return a, nil
	}
	if res.Probed {
		a.Probed = true
		a.ProbedMS = time.Now().UnixMilli()
	}
	if err != nil {
		a.Reason = harnessStatus(err)
		return a, nil
	}
	if !bot.SafeText(res.Model) || !bot.SafeText(res.Mode) || len(res.Model) > 256 || len(res.Mode) > 256 || strings.HasPrefix(res.Model, "/") || strings.HasPrefix(res.Mode, "/") {
		a.Reason = "setup_required"
		return a, nil
	}
	publishHarnessCatalog(probe, path, launch, acpclient.Info{Version: res.Version, ConfigOptions: res.ConfigOptions})
	a.Model, a.Mode, a.Confirmed = res.Model, res.Mode, res.Confirmed
	a.Reason = "authorization_required"
	return a, probe.Err()
}

// Permission IDs are fresh local nonces. Expose only a safe action line and
// unambiguous one-shot kinds, never raw input, diffs, paths or permanent grants.
func dispatchApproval(ctx context.Context, hooks dispatch.Hooks, target dispatch.RunRef, p acpclient.Permission) string {
	if hooks.Permission == nil {
		return ""
	}
	title, _, _ := strings.Cut(p.Title, "\n")
	if title == "" || len(title) > 512 || !bot.SafeText(title) || strings.ContainsAny(title, `/\`) || strings.HasPrefix(title, "External tool request (details unavailable)") {
		return ""
	}
	q := dispatch.Permission{ID: p.ID, Title: title, Target: target}
	var allow, deny string
	for _, o := range p.Options {
		switch o.Kind {
		case "allow_once":
			if allow != "" {
				return ""
			}
			allow = o.OptionID
		case "reject_once":
			if deny != "" {
				return ""
			}
			deny = o.OptionID
		default:
			continue
		}
		q.Options = append(q.Options, o.Kind)
	}
	if len(q.Options) == 0 {
		return ""
	}
	ask, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	chosen, err := hooks.Permission(ask, q)
	if err != nil || ask.Err() != nil {
		return ""
	}
	switch chosen {
	case "allow_once":
		return allow
	case "reject_once":
		return deny
	}
	return ""
}

// executeOMPDispatch runs only after BeginRun and the exact Home start ACK.
// The supervisor owns the exclusive checkout, deadline, meter and FinishHarness.
func (e *Engine) executeOMPDispatch(ctx context.Context, job dispatch.Job, t dispatch.Ticket, hooks dispatch.Hooks, root string, ev *dispatch.Evidence) (string, error) {
	o := job.Order
	ev.State, ev.Reason, ev.CleanupConfirmed = "blocked", "external_admission", true
	if hooks.Guard == nil || t.Harness != dispatch.OMP || t.Target != ev.Target || t.Target.Epoch != 1 || t.Target.RunID == "" || job.Instruction != "" || o.Harness != dispatch.OMP || o.ConfigDigest == "" || !o.Limits.ExternalFallback || o.Limits.Requests != 0 || o.Limits.Tools != 0 || o.Mode == "" || o.Model == "" {
		return "", session.ErrRunAdmission
	}
	messages, err := e.store.RecentMessages(ctx, t.Target.SessionID, 2)
	if err != nil {
		return "", err
	}
	var first protocol.Message
	if len(messages) != 1 || messages[0].Role != "user" || json.Unmarshal(messages[0].JSON, &first) != nil || first.Role != "user" || first.Origin != "" || first.Content != o.Objective || first.Content == "" {
		return "", session.ErrRunAdmission
	}
	launch, digest, err := e.ompLaunch(root)
	if err != nil || digest != o.ConfigDigest {
		ev.Reason = "config_changed"
		return "", acpclient.ErrSetup
	}
	owner := session.RunOwner{SessionID: t.Target.SessionID, RunID: t.Target.RunID, Epoch: t.Target.Epoch}
	stage := func(ctx context.Context, effect, phase string) error {
		return e.store.DispatchEffect(ctx, t, effect, phase)
	}
	// Joined by RunDispatch before being inspected. A failed Write or missing
	// reply after issuing is uncertain regardless of how little was written.
	var launchAttempt, promptAttempt bool
	obs := acpclient.DispatchObserver{
		Issue: func(call context.Context, effect string, write func() error) error {
			if effect != acpclient.EffectPermission {
				if err := stage(call, effect, "prepared"); err != nil {
					return err
				}
				if err := hooks.Guard(call, func() error { return stage(call, effect, "issuing") }); err != nil {
					return err
				}
			}
			// Recheck both stores and fresh executable identity AFTER the
			// issuing commit. Never hold a Home lock over a blocked pipe.
			if err := hooks.Guard(call, func() error {
				if _, pin, err := e.ompLaunch(root); err != nil || pin != digest {
					return acpclient.ErrSetup
				}
				current, err := e.store.DispatchTicket(call, job)
				if err != nil {
					return err
				}
				now := time.Now().UnixMilli()
				if current.State != "running" || current.Target != t.Target || current.Fence != t.Fence || current.Owner != t.Owner || current.UntilMS <= now || current.DeadlineMS <= now {
					return session.ErrFenced
				}
				return call.Err()
			}); err != nil {
				return err
			}
			switch effect {
			case acpclient.EffectLaunch:
				launchAttempt = true
			case acpclient.EffectPrompt:
				promptAttempt = true
			}
			if err := write(); err != nil {
				return err
			}
			if effect == acpclient.EffectPermission {
				return nil
			}
			return stage(call, effect, "issued")
		},
		Opened: func(info acpclient.Info) error {
			if err := e.store.BindHarness(ctx, owner, info.SessionID, nil); err != nil {
				return err
			}
			if err := stage(ctx, acpclient.EffectLaunch, "observed"); err != nil {
				return err
			}
			if err := stage(ctx, acpclient.EffectSession, "observed"); err != nil {
				return err
			}
			return stage(ctx, acpclient.EffectSession, "confirmed")
		},
	}
	turn, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var answer strings.Builder
	denied := false
	path := catalogPath(e.workspace, launch)
	res, err := acpclient.RunDispatch(turn, launch, o.Model, o.Mode, first.Content, &obs, acpclient.Callbacks{
		Ready: func(info acpclient.Info) error {
			settings := acpclient.Confirmed(info.ConfigOptions)
			stored := make([]session.HarnessSetting, len(settings))
			for i, s := range settings {
				stored[i] = session.HarnessSetting(s)
			}
			return e.store.BindHarness(turn, owner, info.SessionID, stored)
		},
		Text: func(chunk string) {
			if len(chunk) > harnessAnswerBytes-answer.Len() {
				cancel(errHarnessOutputLimit)
				return
			}
			answer.WriteString(chunk)
		},
		Permission: func(ask context.Context, p acpclient.Permission) string {
			choice := dispatchApproval(ask, hooks, t.Target, p)
			if choice == "" {
				denied = true
			}
			return choice
		},
	})
	if err == nil && res.Confirmed {
		if _, after, failure := e.ompLaunch(root); failure == nil && after == digest {
			publishHarnessCatalog(turn, path, launch, acpclient.Info{Version: res.Version, ConfigOptions: res.ConfigOptions})
		}
	}
	ev.ExitCode, ev.Forced, ev.CleanupConfirmed = res.Exit.ExitCode, res.Forced, !launchAttempt || res.Exit.CleanupConfirmed
	ev.SettingsConfirmed, ev.StopReason = res.Confirmed, res.StopReason
	if ctx.Err() != nil {
		ev.State, ev.Reason = "cancelled", "cancelled"
		return "", ctx.Err()
	}
	if denied {
		ev.Reason = "permission_unavailable"
		return "", session.ErrRunAdmission
	}
	if errors.Is(context.Cause(turn), errHarnessOutputLimit) {
		ev.State, ev.Reason = "failed", "output_limit"
		return "", errHarnessOutputLimit
	}
	if res.StopReason != "" {
		if phaseErr := stage(ctx, acpclient.EffectPrompt, "observed"); phaseErr != nil {
			return "", phaseErr
		}
		if phaseErr := stage(ctx, acpclient.EffectPrompt, "confirmed"); phaseErr != nil {
			return "", phaseErr
		}
	}
	if ev.CleanupConfirmed && ev.ExitCode != nil && res.Probed {
		if phaseErr := stage(ctx, acpclient.EffectLaunch, "confirmed"); phaseErr != nil {
			return "", phaseErr
		}
	}
	if err != nil {
		switch {
		case !ev.CleanupConfirmed || ev.ExitCode == nil:
			ev.Reason = "cleanup_unconfirmed"
		case promptAttempt && res.StopReason == "":
			ev.Reason = "outcome_unknown"
		case ev.Forced || *ev.ExitCode != 0:
			ev.State, ev.Reason = "failed", "external_exit"
		default:
			ev.Reason = harnessStatus(err)
		}
		return "", err
	}
	// UsageKnown here represents the approved wall/diff fallback only, not
	// knowledge of provider request counts, tool costs, or a token bill.
	ev.UsageKnown = true
	text := answer.String()
	if strings.TrimSpace(text) == "" {
		ev.State, ev.Reason = "failed", "empty_answer"
		return "", acpclient.ErrProtocol
	}
	ev.FinalSHA256 = config.Digest([]byte(text))
	ev.State, ev.Reason = "succeeded", ""
	return text, nil
}
