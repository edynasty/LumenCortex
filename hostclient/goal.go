package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// GoalCreate creates a draft in the Bot's private Home. It does not authorize work.
func (c *Client) GoalCreate(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalCreateRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	if err := c.requireBot(hostapi.MethodGoalCreate); err != nil {
		return hostapi.GoalResult{}, nil, err
	}
	if p.Mode == "watch" && p.BindingID != "" {
		if err := c.require(hostapi.CapEventsHistory); err != nil {
			return hostapi.GoalResult{}, nil, err
		}
	}
	if !p.Valid() {
		return hostapi.GoalResult{}, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid goal draft")
	}
	return durableP4Command[hostapi.GoalResult](ctx, c, hostapi.MethodGoalCreate, ref, p)
}

func (c *Client) GoalAuthorize(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalControlRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalAuthorize, ref, p)
}

func (c *Client) GoalPause(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalControlRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalPause, ref, p)
}

func (c *Client) GoalResume(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalControlRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalResume, ref, p)
}

func (c *Client) GoalCancel(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalControlRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalCancel, ref, p)
}

func (c *Client) GoalGet(ctx context.Context, p hostapi.GoalGetRequest) (hostapi.GoalView, error) {
	return botQuery[hostapi.GoalView](ctx, c, hostapi.MethodGoalGet, p)
}

func (c *Client) GoalList(ctx context.Context, p hostapi.GoalListRequest) (hostapi.GoalListView, error) {
	return botQuery[hostapi.GoalListView](ctx, c, hostapi.MethodGoalList, p)
}

func (c *Client) GoalAttempts(ctx context.Context, p hostapi.GoalHistoryRequest) (hostapi.GoalHistoryView, error) {
	return botQuery[hostapi.GoalHistoryView](ctx, c, hostapi.MethodGoalAttempts, p)
}

func (c *Client) GoalEvidence(ctx context.Context, p hostapi.GoalHistoryRequest) (hostapi.GoalHistoryView, error) {
	return botQuery[hostapi.GoalHistoryView](ctx, c, hostapi.MethodGoalEvidence, p)
}

func (c *Client) GoalDecisions(ctx context.Context, p hostapi.GoalHistoryRequest) (hostapi.GoalHistoryView, error) {
	return botQuery[hostapi.GoalHistoryView](ctx, c, hostapi.MethodGoalDecisions, p)
}

func (c *Client) GoalBudgetGet(ctx context.Context, p hostapi.GoalGetRequest) (hostapi.GoalBudgetView, error) {
	return botQuery[hostapi.GoalBudgetView](ctx, c, hostapi.MethodGoalBudgetGet, p)
}

// GoalBudgetUpdate increases limits without resuming the Goal.
func (c *Client) GoalBudgetUpdate(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalBudgetUpdateRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalBudgetUpdate, ref, p)
}

func (c *Client) GoalEffects(ctx context.Context, p hostapi.GoalGetRequest) (hostapi.GoalEffectsView, error) {
	return botQuery[hostapi.GoalEffectsView](ctx, c, hostapi.MethodGoalEffects, p)
}

func (c *Client) GoalEffectInspect(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalControlRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalEffectInspect, ref, p)
}

// GoalEffectResolve acknowledges a disposition; it never replays the effect.
func (c *Client) GoalEffectResolve(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalEffectResolveRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodGoalEffectResolve, ref, p)
}

func (c *Client) SessionContinuousGet(ctx context.Context, p hostapi.GoalGetRequest) (hostapi.GoalPolicyView, error) {
	return botQuery[hostapi.GoalPolicyView](ctx, c, hostapi.MethodSessionContinuousGet, p)
}

// SessionContinuousSet changes the Goal's control session policy, not authorization.
func (c *Client) SessionContinuousSet(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.GoalPolicyRequest) (hostapi.GoalResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.GoalResult](ctx, c, hostapi.MethodSessionContinuousSet, ref, p)
}
