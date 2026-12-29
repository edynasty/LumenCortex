package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Auxiliary calls are distinct from main answers. The request ledger records
// identity, source range, delivery state and numeric usage, never input or model output.
type auxiliaryRequest struct {
	SessionID, RunID, Purpose string
	Candidates                []config.AgentModel
	FirstSeq, LastSeq         *int64
	Instruction, Data         string
	MaxTokens                 int
	Budget                    config.Budget
}

func hasModelLimit(b config.Budget) bool {
	return b.MaxModelRequests > 0 || b.TokenBudget > 0 || b.CostLimitUSD > 0
}

var errAuxiliaryUnavailable = errors.New("bounded auxiliary request unavailable")

func (e *Engine) auxiliaryCompletion(ctx context.Context, cfg *config.Config, r auxiliaryRequest) (string, error) {
	if len(r.Candidates) == 0 || hasModelLimit(r.Budget) || ctx.Err() != nil {
		return "", errAuxiliaryUnavailable
	}
	var timeout time.Duration
	switch r.Purpose {
	case session.PurposeTitle:
		timeout = 10 * time.Second
	case session.PurposeCompaction:
		timeout = 30 * time.Second
	default:
		return "", errAuxiliaryUnavailable // Lease assessment is local only.
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	global := cfg.Effective().Execution.Budget
	var input, capacity, attempt int
	for i, candidate := range r.Candidates {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		model, err := cfg.Resolve(candidate.Model)
		if err != nil {
			return "", err
		}
		if model.Context <= capacity {
			continue // After a capacity refusal, only a larger window can help.
		}
		// A hard spending ceiling is a denial, not a reason to try elsewhere.
		if hasModelLimit(runBudget(model.Profile, global, nil)) {
			return "", errAuxiliaryUnavailable
		}
		client, err := e.providerFactory(model)
		if err != nil {
			return "", errAuxiliaryUnavailable
		}
		// Each adapter gets a fresh message list. Never forward a previous
		// attempt's mutations, reply, stream fragments or Echo.
		messages := []protocol.Message{{Role: "system", Content: r.Instruction}, {Role: "user", Content: r.Data}}
		if input == 0 {
			input = window.Estimate(messages)
		}
		req, effort := r.plan(client, model, candidate.Effort, input)
		if req.MaxTokens == 0 {
			continue
		}
		req.Messages = messages
		refs, err := agent.EncodeEnvelopeModelRef(model.Ref)
		if err != nil {
			return "", err
		}
		id, err := newAutoRequestID()
		if err != nil {
			return "", err
		}
		a := session.RequestAdmission{
			RequestID: id, SessionID: r.SessionID, RunID: r.RunID, Purpose: r.Purpose, Attempt: attempt,
			Effort: effort, Refs: refs, FirstSeq: r.FirstSeq, LastSeq: r.LastSeq, LineageComplete: r.FirstSeq != nil,
		}
		if _, err := e.store.AdmitRequest(ctx, a); err != nil {
			return "", err
		}
		attempt++ // A locally skipped route is not an admitted request.
		if err := ctx.Err(); err != nil {
			return "", errors.Join(err, e.settleAuxiliary(id, session.Settlement{To: session.RequestFailed, Reason: "cancelled"}))
		}
		reply, timedOut, err := auxiliaryCall(ctx, client, req, len(r.Candidates)-i)
		conflict := agent.ResponseIdentityConflict(&reply, err)
		if conflict != nil {
			err = conflict
		}
		if err == nil {
			return e.finishAuxiliary(ctx, a, model.Cost, reply, timedOut)
		}
		var pe *protocol.ProviderError
		errors.As(err, &pe)
		if pe != nil && conflict == nil && !pe.PreSend && pe.RejectedToolUsage != nil {
			// The adapter saw a complete but unusable answer. Charge it once.
			return e.finishAuxiliary(ctx, a, model.Cost, protocol.ProviderResponse{Usage: *pe.RejectedToolUsage}, true)
		}
		state := session.RequestUnknown
		if pe != nil && pe.PreSend {
			state = session.RequestFailed
		}
		if err := e.settleAuxiliary(id, session.Settlement{To: state, Reason: "auxiliary_request"}); err != nil {
			return "", err
		}
		if conflict != nil || ctx.Err() != nil {
			return "", errAuxiliaryUnavailable
		}
		// A child deadline can be reported as adapter cancellation. Other
		// cancellations, auth errors and unclassified failures are terminal.
		if pe == nil {
			if !errors.Is(err, context.DeadlineExceeded) {
				return "", errAuxiliaryUnavailable
			}
			continue
		}
		switch pe.Class {
		case protocol.ClassCapacity:
			capacity = model.Context
		case protocol.ClassAvailability:
			continue
		case protocol.ClassCancelled:
			if !timedOut {
				return "", errAuxiliaryUnavailable
			}
		default:
			return "", errAuxiliaryUnavailable
		}
	}
	return "", errAuxiliaryUnavailable
}

// Each route gets its own wire effort, receipt and output reservation. A zero
// request means this candidate cannot fit the input or the adapter minimum.
func (r auxiliaryRequest) plan(client protocol.Provider, model config.ResolvedModel, effort config.Effort, input int) (protocol.ProviderRequest, *session.RequestEffort) {
	var receipt *session.RequestEffort
	if effort != "" {
		supported := agent.WireEfforts(client, model.Efforts)
		if effort == config.EffortAuto {
			// An auxiliary call cannot recursively classify itself.
			effort = config.Effort(agent.JudgeEffort(supported))
		}
		sent, _ := agent.EffortDecision(effort, "", 0, supported, "")
		receipt = &session.RequestEffort{Requested: effort, Effective: sent, Source: "candidate"}
		if sent != "" {
			receipt.Encoding = client.(protocol.EffortEncoder).EffortEncoding(string(sent))
		}
		effort = sent
	}
	// Output ceilings include reasoning. Keep the small text-only default,
	// but leave space for thinking and honor known adapter minima before
	// admitting a request. A model's configured limit is never raised.
	maxOut := r.MaxTokens
	if r.Purpose == session.PurposeTitle && effort != config.EffortNone && len(model.Efforts) > 0 {
		maxOut = max(maxOut, 1024)
	}
	if planner, ok := client.(protocol.EffortOutputPlanner); ok {
		if need, known := planner.MinimumOutputForEffort(string(effort)); known {
			if need > model.Output {
				return protocol.ProviderRequest{}, nil
			}
			maxOut = max(maxOut, need)
		}
	}
	maxOut = min(model.Output, maxOut)
	if maxOut <= 0 || input+maxOut+agent.GuardTokens(model.Context, model.Package, 0) > model.Context {
		return protocol.ProviderRequest{}, nil
	}
	// Request visible text only. No streamed output reaches the host.
	return protocol.ProviderRequest{
		MaxTokens: maxOut, ReasoningEffort: string(effort), DisablePromptCache: true,
		OnDelta: func(protocol.StreamDelta) {},
	}, receipt
}

func (e *Engine) finishAuxiliary(ctx context.Context, a session.RequestAdmission, price *config.Cost, reply protocol.ProviderResponse, discard bool) (string, error) {
	answer, err := session.AuxiliaryAnswer(reply.Usage, price)
	if err != nil {
		return "", errors.Join(err, e.settleAuxiliary(a.RequestID, session.Settlement{To: session.RequestUnknown, Reason: "auxiliary_receipt"}))
	}
	if err := e.settleAuxiliary(a.RequestID, answer); err != nil {
		return "", err
	}
	if a.Purpose == session.PurposeCompaction {
		// Like the envelope's charge, usage follows delivery, not the later
		// acceptance of a handoff. No main modelRef, window or Spend: ACP
		// must not replace the main run's meter with this independent call.
		e.events.publish("llm.complete", a.SessionID, map[string]any{
			"sessionId": a.SessionID, "runId": a.RunID, "requestId": a.RequestID,
			"purpose": a.Purpose, "step": a.Step, "attempt": a.Attempt, "usage": reply.Usage,
		})
	}
	if discard || ctx.Err() != nil || reply.FinishReason == protocol.FinishLength || len(reply.Message.ToolCalls) > 0 || len(reply.Message.Content) > 64<<10 {
		return "", errAuxiliaryUnavailable
	}
	if err := e.HostSessionAccess(ctx, a.SessionID); err != nil {
		return "", err
	}
	return strings.TrimSpace(reply.Message.Content), nil
}

// Background calls run outside the main loop's panic boundary. Do not log
// a provider panic value (it can contain the wire body), or leave the
// envelope admitted when its delivery is unknown.
func auxiliaryCall(ctx context.Context, client protocol.Provider, req protocol.ProviderRequest, remaining int) (reply protocol.ProviderResponse, timedOut bool, err error) {
	// Share the original deadline, not a new timeout per candidate. Give a
	// stalled non-final route at most five seconds; the last gets the rest.
	if remaining > 1 {
		deadline, _ := ctx.Deadline()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, min(5*time.Second, time.Until(deadline)/time.Duration(remaining)))
		defer cancel()
	}
	defer func() {
		if recover() != nil {
			err = errAuxiliaryUnavailable
		}
	}()
	reply, err = client.Complete(ctx, req)
	return reply, ctx.Err() == context.DeadlineExceeded, err
}

func (e *Engine) settleAuxiliary(id string, st session.Settlement) error {
	ctx, cancel := context.WithTimeout(context.Background(), autoSettleTimeout)
	defer cancel()
	return e.store.SettleRequest(ctx, id, st)
}

// AuxiliaryCost returns the cumulative reference USD for auxiliary calls and
// whether every possibly delivered request has an exact catalog price.
func (e *Engine) AuxiliaryCost(ctx context.Context, sessionID string) (float64, bool, error) {
	if err := e.HostSessionAccess(ctx, sessionID); err != nil {
		return 0, false, err
	}
	return e.store.AuxiliaryCost(ctx, sessionID)
}
