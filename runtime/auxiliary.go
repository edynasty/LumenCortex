package runtime

import (
	"context"
	"errors"
	"strings"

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
	Model                     config.ModelRef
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
	if r.Model == "" || hasModelLimit(r.Budget) || ctx.Err() != nil {
		return "", errAuxiliaryUnavailable
	}
	model, err := cfg.Resolve(r.Model)
	if err != nil {
		return "", err
	}
	// Like the Auto judge, an auxiliary operation has no separate authority
	// to spend beyond a request, token or cost ceiling.
	global := cfg.Effective().Execution.Budget
	if hasModelLimit(runBudget(model.Profile, global, nil)) {
		return "", errAuxiliaryUnavailable
	}
	messages := []protocol.Message{{Role: "system", Content: r.Instruction}, {Role: "user", Content: r.Data}}
	maxOut := min(model.Output, r.MaxTokens)
	if maxOut <= 0 || window.Estimate(messages)+maxOut+agent.GuardTokens(model.Context, model.Package, 0) > model.Context {
		return "", errAuxiliaryUnavailable
	}
	client, err := e.providerFactory(model)
	if err != nil {
		return "", errAuxiliaryUnavailable
	}
	refs, err := agent.EncodeEnvelopeModelRef(model.Ref)
	if err != nil {
		return "", err
	}
	id, err := newAutoRequestID()
	if err != nil {
		return "", err
	}
	a := session.RequestAdmission{RequestID: id, SessionID: r.SessionID, RunID: r.RunID, Purpose: r.Purpose, Refs: refs, FirstSeq: r.FirstSeq, LastSeq: r.LastSeq, LineageComplete: r.FirstSeq != nil}
	if _, err = e.store.AdmitRequest(ctx, a); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", errors.Join(ctx.Err(), e.settleAuxiliary(id, session.Settlement{To: session.RequestFailed, Reason: "cancelled"}))
	}
	reply, err := auxiliaryCall(ctx, client, protocol.ProviderRequest{Messages: messages, MaxTokens: maxOut, DisablePromptCache: true})
	if conflict := agent.ResponseIdentityConflict(&reply, err); conflict != nil {
		err = conflict
	}
	if err != nil {
		state := session.RequestUnknown
		var pe *protocol.ProviderError
		if errors.As(err, &pe) && pe.PreSend {
			state = session.RequestFailed
		}
		return "", errors.Join(errAuxiliaryUnavailable, e.settleAuxiliary(id, session.Settlement{To: state, Reason: "auxiliary_request"}))
	}
	answer, err := session.AuxiliaryAnswer(reply.Usage, model.Cost)
	if err != nil {
		return "", err
	}
	if err := e.settleAuxiliary(id, answer); err != nil {
		return "", err
	}
	if ctx.Err() != nil || reply.FinishReason == protocol.FinishLength || len(reply.Message.ToolCalls) > 0 || len(reply.Message.Content) > 64<<10 {
		return "", errAuxiliaryUnavailable
	}
	if err := e.HostSessionAccess(ctx, r.SessionID); err != nil {
		return "", err
	}
	return strings.TrimSpace(reply.Message.Content), nil
}

// Background calls run outside the main loop's panic boundary. Do not log
// a provider panic value (it can contain the wire body), or leave the
// envelope admitted when its delivery is unknown.
func auxiliaryCall(ctx context.Context, client protocol.Provider, req protocol.ProviderRequest) (reply protocol.ProviderResponse, err error) {
	defer func() {
		if recover() != nil {
			err = errAuxiliaryUnavailable
		}
	}()
	return client.Complete(ctx, req)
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
