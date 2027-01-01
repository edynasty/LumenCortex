package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const kindCardPending = "sentinel:card_pending"
const kindDispatchPending = "sentinel:dispatch_pending"

type workspaceReceipts interface {
	WorkspaceReceipt(context.Context, *session.SentinelStage) (string, error)
}

// This capability exists only on the native Bot Home tool binding, not on
// workspaces, eval callbacks, child agents or auxiliary model clients.
type sentinelCatalog interface {
	SentinelSpecs() []protocol.ToolSpec
}

// A malformed call still needs a paired rejection. Do not copy an unbounded
// provider id or control characters into the audit log or an execution ref.
var sentinelCallID = regexp.MustCompile(`^[A-Za-z0-9_.:|@+-]{1,160}$`)

// Inspect the original batch before any step or budget truncation. In a
// rejected batch no sibling is dispatched, even when it precedes the card.
func prepareSentinelBatch(tools Tools, specs []protocol.ToolSpec, response *protocol.ProviderResponse) (*session.SentinelStage, string) {
	calls := response.Message.ToolCalls
	for _, call := range calls {
		if call.Name != toolset.ToolShowCard && call.Name != toolset.ToolProposeRoutine && call.Name != toolset.ToolReportContractDrift && !session.IsWorkspaceTool(call.Name) {
			continue
		}
		if len(calls) != 1 {
			if call.Name == toolset.ToolReportContractDrift {
				return nil, "not executed: report contract drift alone"
			}
			if session.IsWorkspaceTool(call.Name) {
				return nil, "not executed: send a workspace operation alone"
			}
			return nil, "not executed: send show_card or propose_routine alone, without any other tool call"
		}
		if response.FinishReason == protocol.FinishLength {
			return nil, "not executed: the reply reached the output token limit; send the complete call alone"
		}
		if _, private := tools.(sentinelCatalog); !private || !containsTool(specs, call.Name) {
			return nil, "tool is not allowed in the current working set"
		}
		if sentinelCallID.MatchString(call.ID) && probeIdentity(call.ID) {
			if stage, err := session.PrepareSentinel(call.Name, call.Arguments); err == nil {
				return stage, ""
			}
		}
		return nil, "invalid Sentinel request: use the offered schema, plain text and no secrets"
	}
	return nil, ""
}

func sentinelAssistant(calls []protocol.ToolCall, stage *session.SentinelStage) protocol.Message {
	if stage != nil {
		return protocol.Message{Role: "assistant", ToolCalls: calls}
	}
	out := make([]protocol.ToolCall, len(calls))
	seen := make(map[string]bool, len(calls))
	for i, call := range calls {
		if seen[call.ID] || !sentinelCallID.MatchString(call.ID) || !probeIdentity(call.ID) {
			for n := i; ; n++ {
				call.ID = fmt.Sprintf("rejected_%d", n)
				if !seen[call.ID] {
					break
				}
			}
		}
		seen[call.ID] = true
		if !sentinelCallID.MatchString(call.Name) || !probeIdentity(call.Name) {
			call.Name = "rejected_tool"
		}
		call.Arguments = json.RawMessage(`{}`)
		out[i] = call
	}
	return protocol.Message{Role: "assistant", ToolCalls: out}
}

// Only the validated private transcript and the domain transaction need the
// body. Lifecycle observers, step records and tool.start get no copy of it.
func observableArgs(stage *session.SentinelStage, args map[string]any) map[string]any {
	if stage != nil {
		return nil
	}
	return args
}

func prepareSentinelPatch(name string, args map[string]any) (*session.SentinelStage, error) {
	raw, err := json.Marshal(args)
	if err == nil {
		if stage, err := session.PrepareSentinel(name, raw); err == nil {
			return stage, nil
		}
	}
	return nil, errors.New("invalid Sentinel replacement")
}

func sentinelReceipt(ctx context.Context, tools Tools, stage *session.SentinelStage, args map[string]any, share int) protocol.ToolResult {
	if stage.Tool == toolset.ToolReportContractDrift {
		return protocol.ToolResult{OK: true, Content: `{"state":"blocked","reason":"contract_drift"}`}
	}
	if session.IsWorkspaceTool(stage.Tool) {
		if t, ok := tools.(workspaceReceipts); ok {
			if content, err := t.WorkspaceReceipt(ctx, stage); err == nil && window.Estimate(content) <= share {
				return protocol.ToolResult{OK: true, Content: content}
			}
		}
		return protocol.ToolResult{Content: toolErrorContent("workspace request unavailable, stale, or over result budget")}
	}
	var receipt string
	if stage.Tool == toolset.ToolShowCard {
		receipt = fmt.Sprintf(`{"cardId":%q,"status":"staged","kind":%q,"requiresHumanDecision":true}`, stage.ID, args["kind"])
	} else {
		receipt = fmt.Sprintf(`{"proposalId":%q,"status":"proposed","requiresAuthorization":true,"enabled":false}`, stage.ID)
	}
	return protocol.ToolResult{OK: true, Content: receipt}
}

// The only possible effect is the atomic result transaction. Close a refused
// admission or rolled-back stage with a body-free failure, never another
// stage. The execution CAS prevents a second receipt after an ambiguous commit.
func (l *Loop) closeSentinelFailure(ctx context.Context, sessionID, runID string, call protocol.ToolCall, x *execution, cause *ExitCause, r *run) {
	if errors.Is(cause.Err, session.ErrFenced) {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	var post *session.ExecutionResult
	origin := protocol.OriginToolNotStarted
	if x != nil {
		post = &session.ExecutionResult{ExecutionID: x.id, Outcome: session.OutcomeFailed, Coverage: session.CoverageComplete}
		origin = ""
	}
	failed := protocol.ToolResult{Content: toolErrorContent("Sentinel request not committed")}
	if _, err := l.persistOriginToolResult(cleanup, sessionID, runID, call, failed, origin, nil, post, nil, nil, nil, r); err != nil {
		cause.Err = errors.Join(cause.Err, err)
	}
	if errors.Is(cause.Err, session.ErrGoalBudget) {
		cause.Status, cause.Kind = StatusInterrupted, KindBudgetToolCalls
	}
}
