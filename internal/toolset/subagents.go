package toolset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

const MaxSubagentGoalBytes = 16 << 10

// AgentCatalogLines are the "- id: description" lines a delegation tool's description lists, one per
// agent the tool may run (ADR-0009 A3). The model picks by these; nothing else of an agent is shown.
func AgentCatalogLines(agents []config.AgentInfo) string {
	// Keep all IDs in both the description and the enum. A large Markdown
	// catalog must not cost half a megabyte on every request.
	remaining := 6 << 10
	for _, a := range agents {
		remaining -= len("\n- : ") + len(a.ID)
	}
	var b strings.Builder
	for i, a := range agents {
		b.WriteString("\n- ")
		b.WriteString(a.ID)
		b.WriteString(": ")
		line := truncateUTF8Bytes(strings.TrimSpace(a.Description), remaining/(len(agents)-i))
		line = strings.Join(strings.Fields(line), " ")
		b.WriteString(line)
		remaining -= len(line)
	}
	return b.String()
}

// AgentIDs are the ids of agents, in catalog order.
func AgentIDs(agents []config.AgentInfo) []string {
	ids := make([]string, len(agents))
	for i, a := range agents {
		ids[i] = a.ID
	}
	return ids
}

// AgentParameter is a closed enum. Without the built-in default, callers
// must choose an agent explicitly rather than silently delegating elsewhere.
func AgentParameter(agents []config.AgentInfo, defaultID string) (map[string]any, bool) {
	ids := AgentIDs(agents)
	optional := slices.Contains(ids, defaultID)
	description := "the agent that runs it"
	if optional {
		description += "; omit for " + defaultID
	}
	return map[string]any{"type": "string", "enum": ids, "description": description}, optional
}

// SubagentController runs spawn_subagent's children. agentID is a catalog agent the loop's tool
// checked against the eligible list (read-only ceiling, delegation use).
type SubagentController interface {
	Spawn(ctx context.Context, goal, agentID string, suggestion config.Effort) (any, error)
	Resume(ctx context.Context, childID string, epoch int64) (any, error)
	RecoveryPlan(ctx context.Context, after string) (any, error)
	List(ctx context.Context) (any, error)
	Wait(ctx context.Context, childSessionID string, timeout time.Duration) (any, error)
}

const ToolUsageStatus = "usage_status"

type currentStepPrice struct {
	tokens int64
	usd    float64
}

// WithCurrentStepPrice supplies only the exact quote for the already committed
// answer. Its tokens are in the session snapshot but its step closes after tools.
func WithCurrentStepPrice(ctx context.Context, tokens int64, usd float64) context.Context {
	return context.WithValue(ctx, currentStepPrice{}, currentStepPrice{tokens, usd})
}

// BindUsageStatus binds a single session. Arguments can never name a sibling,
// parent or unrelated session, including when invoked outside schema validation.
func (s *Set) BindUsageStatus(read func(context.Context) (protocol.UsageStatus, error)) {
	s.add(protocol.ToolSpec{
		Name: ToolUsageStatus, Permission: "read", Parameters: obj(map[string]any{}),
		Description: "Read self and descendant tokens, requests, catalog cost and child slots for planning; not a bill or shared budget.",
	}, func(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
		if len(args) != 0 {
			return protocol.ToolResult{}, errors.New("usage_status takes no arguments")
		}
		status, err := read(ctx)
		if err != nil {
			return protocol.ToolResult{}, err
		}
		if quote, ok := ctx.Value(currentStepPrice{}).(currentStepPrice); ok {
			status.Self.PricedUSD += quote.usd
			status.Self.UnpricedTokens -= quote.tokens
		}
		return jsonResult(status)
	})
}

// BindTaskInspector attaches the owning session's pull capability without granting a spawn capability.
func (s *Set) BindTaskInspector(inspect func(context.Context, string) (map[string]any, error)) {
	s.add(protocol.ToolSpec{Name: "task_inspect", Description: "Retrieve the recorded terminal child result named by a runtime notification and mark it read. Does not restart the child.", Permission: "read", Parameters: obj(map[string]any{"notification_id": str()}, "notification_id")}, func(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
		view, err := inspect(ctx, stringArg(args, "notification_id"))
		if err != nil {
			return protocol.ToolResult{}, err
		}
		return childReceipt(ctx, view)
	})
}

func (s *Set) registerSubagentTools() {
	if s.subagents == nil {
		return
	}
	if s.subagentAgents == nil || len(s.subagentAgents) > 0 {
		required := []string{"goal"}
		description := "Spawn one bounded read-only child agent for a focused research, search, diagnostic, or analysis task. Child agents cannot modify files or recursively spawn more agents."
		properties := map[string]any{"goal": str(), "effort": ChildEffortParameter()}
		if len(s.subagentAgents) > 0 {
			description += " Agents that can run it:" + AgentCatalogLines(s.subagentAgents)
			param, optional := AgentParameter(s.subagentAgents, config.AgentExplore)
			properties["agent"] = param
			if !optional {
				required = append(required, "agent")
			}
		}
		s.add(protocol.ToolSpec{
			Name:        "spawn_subagent",
			Description: description,
			Permission:  "read",
			Parameters:  obj(properties, required...),
		}, s.spawnSubagent)
	}
	s.add(protocol.ToolSpec{
		Name: "resume_subagent", Permission: "read",
		Description: "Resume one interrupted direct child under this running parent, using the epoch from its recovery plan. Cannot grant authority or undo a user stop. The child stops when this run ends.",
		Parameters:  obj(map[string]any{"child_session_id": str(), "epoch": map[string]any{"type": "integer", "minimum": 1}}, "child_session_id", "epoch"),
	}, s.resumeSubagent)
	s.add(protocol.ToolSpec{
		Name:        "list_subagents",
		Description: "List child sessions. Set recovery_plan to read up to 16 direct-child recovery summaries in ID order without starting anything. Pass the last sessionId as after for the next page.",
		Permission:  "read",
		Parameters:  obj(map[string]any{"recovery_plan": map[string]any{"type": "boolean"}, "after": str()}),
	}, s.listSubagents)
	s.add(protocol.ToolSpec{
		Name:        "wait_subagent",
		Description: "Wait for one direct child. A terminal node is finished. For an active node, timedOut means the wait expired; messagePending means a Hub message is due in your next step. Neither stops the child. Read the message before waiting again.",
		Permission:  "read",
		Parameters: obj(map[string]any{
			"child_session_id": str(),
			"timeout_seconds":  map[string]any{"type": "integer", "minimum": 1, "maximum": 60},
		}, "child_session_id"),
	}, s.waitSubagent)
}

func (s *Set) spawnSubagent(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	goal := strings.TrimSpace(stringArg(args, "goal"))
	if goal == "" {
		return protocol.ToolResult{}, errors.New("subagent goal is required")
	}
	if len(goal) > MaxSubagentGoalBytes {
		return protocol.ToolResult{}, errors.New("subagent goal exceeds 16 KiB limit")
	}
	// An agent outside the enum is refused before a child exists (AG5): no silent fallback to explore.
	agentID := strings.TrimSpace(stringArg(args, "agent"))
	if agentID == "" {
		agentID = config.AgentExplore
	}
	if (s.subagentAgents != nil || agentID != config.AgentExplore) && !slices.ContainsFunc(s.subagentAgents, func(a config.AgentInfo) bool { return a.ID == agentID }) {
		return protocol.ToolResult{}, fmt.Errorf("spawn_subagent cannot run agent %q; choose one of: %s",
			agentID, strings.Join(AgentIDs(s.subagentAgents), ", "))
	}
	suggestion, err := ChildEffortSuggestion(args)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	result, err := s.subagents.Spawn(ctx, goal, agentID, suggestion)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return protocol.ToolResult{OK: true, Content: string(raw)}, nil
}

func (s *Set) listSubagents(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	var result any
	var err error
	if boolArg(args, "recovery_plan") {
		result, err = s.subagents.RecoveryPlan(ctx, stringArg(args, "after"))
	} else {
		if _, ok := args["after"]; ok {
			return protocol.ToolResult{}, errors.New("after requires recovery_plan")
		}
		result, err = s.subagents.List(ctx)
	}
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return childReceipt(ctx, result)
}

func (s *Set) resumeSubagent(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	id := stringArg(args, "child_session_id")
	n, ok := args["epoch"].(float64)
	if !ok || n < 1 || n > 1<<53-1 || n != float64(int64(n)) || id == "" || len(args) != 2 {
		return protocol.ToolResult{}, errors.New("resume requires only child_session_id and a positive integer epoch")
	}
	result, err := s.subagents.Resume(ctx, id, int64(n))
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return jsonResult(result)
}

func (s *Set) waitSubagent(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	childID := strings.TrimSpace(stringArg(args, "child_session_id"))
	if childID == "" {
		return protocol.ToolResult{}, errors.New("child_session_id is required")
	}
	seconds := intArg(args, "timeout_seconds", 30)
	if seconds < 1 {
		seconds = 30
	}
	if seconds > 60 {
		seconds = 60
	}
	result, err := s.subagents.Wait(ctx, childID, time.Duration(seconds)*time.Second)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	return childReceipt(ctx, result)
}
