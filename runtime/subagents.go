package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	MaxSubagentTreeDepth = session.MaxSubagentTreeDepth
	MaxSubagentTreeNodes = session.MaxSubagentTreeNodes
)

var ErrSubagentLimitExceeded = errors.New("subagent concurrency limit exceeded for parent session")

type SubagentNode struct {
	SessionID       string `json:"sessionId"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	// Kind is the relation: RelationSubagent or RelationExecution.
	Kind string `json:"kind"`
	// Mode describes the child relation's execution provenance (for example, "imported").
	Mode string `json:"mode,omitempty"`
	// Agent is the catalog agent the child pinned at its first Start (ADR-0009 A3), "" before it.
	Agent    string          `json:"agent,omitempty"`
	Goal     string          `json:"goal"`
	Status   string          `json:"status"`
	Final    string          `json:"final,omitempty"`
	Delivery *DeliveryResult `json:"delivery,omitempty"`
	// Active means locally executing or durably running and not yet settled. It grants no control over another Engine.
	// Withdrawn is true when a revocation or privacy fence names the child: its goal and final are not
	// returned, to the host or to the list_subagents/wait_subagent tools, and no edge cites it.
	Withdrawn bool `json:"withdrawn,omitempty"`
	// Verification is the child's last completion-gate status, "" when its gate never decided.
	Verification string `json:"verification,omitempty"`
	// Review is the child's independent review, when one ran.
	Review *ReviewView `json:"review,omitempty"`
	// Completion is the child's own completion check: complete, incomplete or failed. It never
	// means the parent's task is complete.
	Completion string          `json:"completion,omitempty"`
	Active     bool            `json:"active"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
	Runtime    SessionRuntime  `json:"runtime"`
	ModelRef   string          `json:"modelRef,omitempty"`
	Usage      json.RawMessage `json:"usage,omitempty"`
	RunID      string          `json:"runId,omitempty"`
	Children   []SubagentNode  `json:"children,omitempty"`
}

// subagentNode is the node of one child session: its row, its runtime identity, and its content only
// when the child is not withdrawn.
func (s *RunSupervisor) subagentNode(ctx context.Context, childID, parentID, kind string) (SubagentNode, error) {
	value, err := s.engine.store.Get(ctx, childID)
	if err != nil {
		return SubagentNode{}, err
	}
	identity, err := s.engine.runtimeFromSession(&value)
	if err != nil {
		return SubagentNode{}, err
	}
	withdrawn, err := s.engine.store.SessionWithdrawn(ctx, value.ID)
	if err != nil {
		return SubagentNode{}, err
	}
	var state taskstate.State
	if !withdrawn {
		state, err = s.engine.loadTaskState(ctx, value.ID)
		if err != nil {
			return SubagentNode{}, err
		}
	}
	return s.describeSubagent(&value, parentID, kind, identity, withdrawn, state.DeliveryResult, state.Verification), nil
}

func (s *RunSupervisor) describeSubagent(value *session.Session, parentID, kind string, identity SessionRuntime, withdrawn bool, delivery *taskstate.DeliveryResult, verification *taskstate.VerificationRecord) SubagentNode {
	node := SubagentNode{
		SessionID: value.ID, ParentSessionID: parentID, Kind: kind, Agent: value.AgentID, Status: value.Status,
		Withdrawn: withdrawn, Active: s.Active(value.ID) || value.Status == agent.StatusRunning, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, Runtime: identity,
	}
	if !withdrawn {
		node.ModelRef, node.Usage = value.ModelRef, inspectorJSON(value.Usage)
		if value.Status == agent.StatusRunning {
			node.RunID = value.CurrentRunID
		}
		node.Delivery = delivery
		node.Goal = value.Goal
		if value.Final != nil {
			node.Final = *value.Final
		}
		if verification != nil {
			node.Verification = verification.Status
			if review := verification.Review; review != nil {
				node.Review = &ReviewView{Passed: review.Passed, Findings: review.Findings,
					Source: review.Source, Model: review.Model, RequestID: review.RequestID, At: review.At}
			}
		}
		node.Completion = subagentCompletion(value.Status, delivery, verification)
	}
	return node
}

// subagentCompletion is a child's completion check, independent of its parent's task: a child that
// ran but whose delivery or verification did not pass is incomplete, and a failed or interrupted
// child is failed. The parent's evidence rule still decides whether the child's result is accepted.
func subagentCompletion(status string, delivery *taskstate.DeliveryResult, verification *taskstate.VerificationRecord) string {
	switch status {
	case "failed", "interrupted":
		return "failed"
	case "completed":
		if delivery != nil && delivery.Status != DeliveryVerified {
			return "incomplete"
		}
		if verification != nil && verification.Status == string(verify.StatusFailed) {
			return "failed"
		}
		if verification != nil && verification.Status == string(verify.StatusUnknown) {
			return "incomplete"
		}
		return "complete"
	default:
		return "incomplete"
	}
}

type SessionCheckpoint = session.Checkpoint

type SubagentWaitResult struct {
	Node           SubagentNode          `json:"node"`
	TimedOut       bool                  `json:"timedOut"`
	MessagePending bool                  `json:"messagePending,omitempty"`
	SubtreeUsage   *protocol.UsageTotals `json:"subtreeUsage,omitempty"`
}

func (e *Engine) usageStatus(id string, limit int) func(context.Context) (protocol.UsageStatus, error) {
	return func(ctx context.Context) (protocol.UsageStatus, error) {
		self, descendants, err := e.store.UsageLedger(ctx, id)
		if err != nil {
			return protocol.UsageStatus{}, err
		}
		active, err := e.store.ActiveChildSlots(ctx, id)
		if err != nil {
			return protocol.UsageStatus{}, err
		}
		return protocol.UsageStatus{Self: self, Descendants: descendants, ActiveChildSlots: active,
			ChildSlotLimit: limit, ProviderQuota: "unknown"}, nil
	}
}

type subagentController struct {
	supervisor *RunSupervisor
	parentID   string
	// The child's provider is built by the Engine from its model reference.
	parentOpts AgentOptions
}

// Bound a model-dispatched child by the parent's ordinary tool window. Pass the
// absolute limit to Start, not a context cancelled when the tool returns.
func capChildToolDeadline(ctx context.Context, opts *AgentOptions) error {
	if until, ok := protocol.ToolDeadline(ctx); ok && (opts.Deadline == nil || until.Before(*opts.Deadline)) {
		opts.Deadline = &until
	}
	if opts.Deadline != nil && !time.Now().Before(*opts.Deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (c *subagentController) Spawn(ctx context.Context, goal, agentID string, suggestion config.Effort) (any, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, errors.New("subagent goal is required")
	}
	if c.supervisor == nil || c.supervisor.engine == nil {
		return nil, ErrRunSupervisorClosed
	}
	engine := c.supervisor.engine
	agentID = cmp.Or(strings.TrimSpace(agentID), config.AgentExplore)
	if err := engine.delegationAgent(agentID, config.AgentInfo.SpawnEligible); err != nil {
		return nil, err
	}

	identity, err := engine.SessionRuntime(ctx, c.parentID)
	if err != nil {
		return nil, err
	}

	metadata := map[string]any{
		"subagent": map[string]any{
			"parentSessionId": c.parentID,
			"mode":            "read-only",
		},
	}
	if identity.Kind == RuntimeWorktree {
		// The child borrows its parent's worktree (ADR-0005 §1): it may run there, under
		// the shared lease, but never remove, discard or apply it.
		_, owner, _, err := engine.worktreeRole(ctx, c.parentID, identity)
		if err != nil {
			return nil, err
		}
		identity.Owner = owner
		metadata["runtime"] = identity
	}

	childRef, err := engine.childModelRef(ctx, c.parentID, agentID, c.parentOpts.Source)
	if err != nil {
		return nil, err
	}

	relationMetadata, _ := json.Marshal(map[string]any{
		"mode":  "read-only",
		"agent": agentID,
	})
	spawnRef, err := childSpawnRef(ctx, c.parentID, c.parentOpts)
	if err != nil {
		return nil, err
	}
	childOpts := c.childOptions(childRef, agentID)
	childOpts.childEffortInputs.Suggestion = suggestion
	edge, old, err := engine.prepareSpawn(ctx, c.parentID, RelationSubagent, goal, agentID, identity, "", childOpts, spawnRef)
	if err != nil {
		return nil, err
	}
	if old != "" {
		return c.claimedSummary(ctx, old)
	}
	if err := capChildToolDeadline(ctx, &childOpts); err != nil {
		return nil, err
	}
	capacity, err := engine.reserveCapacity(ctx, c.parentID)
	if err != nil {
		return nil, err
	}
	defer capacity.release()
	edge.Metadata = relationMetadata
	launch, err := engine.snapshotChildLaunch(ctx, edge, agentID, childOpts, identity)
	if err != nil {
		return nil, err
	}
	edge.Launch = launch
	childOpts.Deadline = launch.Deadline
	handle, err := engine.createLinkedSession(ctx, SessionOptions{
		Goal:     goal,
		Metadata: metadata,
	}, &edge)
	if err != nil {
		if old := existingSpawnID(err); old != "" {
			return c.claimedSummary(ctx, old)
		}
		return nil, err
	}
	// The checkpoint follows the child by identifier only: the goal it was spawned for is already
	// the child's own session row and its first transcript message, and a parent-side copy of it
	// would be a second body that no deletion of the child reaches.
	_, _ = engine.store.AppendCheckpoint(context.Background(), c.parentID, "subagent.spawn", map[string]any{
		"childSessionId": handle.ID,
		"status":         "created",
		"agent":          agentID,
	})

	if _, err := c.supervisor.startWithCapacity(ctx, handle.ID, childOpts, &capacity); err != nil {
		status := "interrupted"
		errorRaw, _ := json.Marshal(map[string]any{
			"kind":    "subagent_start_failed",
			"message": err.Error(),
		})
		_ = engine.store.Update(context.Background(), handle.ID, session.Patch{
			Status: &status,
			Error:  rawMessagePtr(errorRaw),
		})
		// The failure text is already the child's Error column; the checkpoint keeps the child, how
		// it ended and which agent ran it.
		_, _ = engine.store.AppendCheckpoint(context.Background(), c.parentID, "subagent.start_failed", map[string]any{
			"childSessionId": handle.ID,
			"status":         "interrupted",
			"agent":          agentID,
		})
		return nil, err
	}

	engine.events.publish("subagent.spawned", c.parentID, map[string]any{
		"childSessionId": handle.ID,
		"goal":           goal,
		"agent":          agentID,
	})
	return c.summary(ctx, handle.ID)
}

func (c *subagentController) List(ctx context.Context) (any, error) {
	return c.supervisor.SubagentTree(ctx, c.parentID)
}

// Wait observes child completion and new input for the waiting run. Only the
// loop delivers worker content. A message never stops or acknowledges the child.
// The wait ends at the earliest of timeout
// (default 30 s, at most 60 s) and the run's tool deadline (ADR-0019 §2); a deadline already past is a
// timed-out wait, never the default timeout. A timed-out wait leaves the child running. Cancelling ctx
// ends the wait with ctx's error, even when the deadline has passed as well.
func (c *subagentController) Wait(ctx context.Context, childSessionID string, timeout time.Duration) (any, error) {
	childSessionID = strings.TrimSpace(childSessionID)
	if childSessionID == "" {
		return nil, errors.New("child session id is required")
	}
	relation, err := c.supervisor.engine.store.ParentRelation(ctx, childSessionID)
	if err != nil {
		return nil, err
	}
	if relation.Kind != RelationSubagent || relation.ParentSessionID != c.parentID {
		return nil, errors.New("subagent does not belong to this parent session")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	deadline := time.Now().Add(timeout)
	if until, ok := protocol.ToolDeadline(ctx); ok && until.Before(deadline) {
		deadline = until
	}

	waitCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	// Subscribe before inspecting durable state. The event is only a hint: it
	// can be duplicated, dropped, addressed to a sibling or published by a peer
	// Engine on another bus. Recheck periodically without polling SQL every tick.
	root := cmp.Or(c.parentOpts.parentSessionID, c.parentID)
	var runID string
	if owner := c.parentOpts.ownerRun; owner != nil {
		c.supervisor.mu.RLock()
		runID = owner.runID
		c.supervisor.mu.RUnlock()
	}
	messages, _, unsubscribe := c.supervisor.engine.events.subscribeSessionInternal(1, root, "worker.message.sent", false)
	defer unsubscribe()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var stopped <-chan struct{}
		var active, pending bool
		if waitCtx.Err() == nil {
			active, stopped, err = c.supervisor.observeRunStop(waitCtx, childSessionID)
			if active && err == nil {
				pending, err = c.supervisor.engine.store.HasPendingWorkerMessage(waitCtx, root, c.parentID, runID)
			}
			if err != nil && waitCtx.Err() == nil {
				return nil, err
			}
		}
		if !active || pending || waitCtx.Err() != nil {
			node, err := c.summary(ctx, childSessionID)
			if err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !node.Active || waitCtx.Err() != nil {
				result := SubagentWaitResult{Node: node, TimedOut: node.Active}
				if !node.Active && !node.Withdrawn {
					// Accounting must not turn a settled child into a failed wait, so read it under the
					// caller's context: a child that finished as the wait deadline passed still has a
					// receipt, and only the wait window itself ends at that deadline.
					self, below, err := c.supervisor.engine.store.UsageLedger(ctx, childSessionID)
					if err == nil {
						result.SubtreeUsage = &protocol.UsageTotals{
							Requests: self.Requests + below.Requests, InputTokens: self.InputTokens + below.InputTokens,
							CachedTokens: self.CachedTokens + below.CachedTokens, OutputTokens: self.OutputTokens + below.OutputTokens,
							PricedUSD: self.PricedUSD + below.PricedUSD, UnpricedTokens: self.UnpricedTokens + below.UnpricedTokens,
						}
					}
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				return result, nil
			}
			if pending {
				return SubagentWaitResult{Node: node, MessagePending: true}, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-waitCtx.Done():
		case <-stopped:
		case _, ok := <-messages:
			if !ok {
				messages = nil
			}
		case <-ticker.C:
		}
	}
}

// explorePrompt is the fixed prompt of a read-only child (the explore agent). The launch, not the
// model, fixes the authority: no writes, no bash, no spawning. Since ADR-0019 removed git_status and
// git_diff it cannot read Git state either: it reads the working tree as it is, and a parent that needs
// a diff examined puts it in the goal. The handoff format adapts oh-my-pi's scout prompt; see
// THIRD_PARTY_NOTICES.md.
const explorePrompt = `You are a focused read-only LumenCortex subagent. Investigate the assigned goal and report findings another agent can use without re-reading everything.
- Never modify files, run commands or spawn agents. Read, search and query language services only; you cannot run git, so you see files as they are now, not what changed (a diff you must examine is in the goal).
- Use the available read-only tools to locate relevant files and symbols. Open with a search for any behaviour you can describe.
- Issue independent searches in parallel, within the per-step call limit; this is a short investigation.
- If a search is empty, try at least one alternate strategy (different pattern, broader path, another tool) before concluding something is absent.
- Infer thoroughness from the goal and default to medium. Quick: targeted lookups, key files only. Medium: follow imports, read critical sections. Thorough: trace dependencies, tests and types.
- Never read a whole large file: read the sections that matter.
- End with a compact markdown handoff: **Summary** (findings and conclusions, brief); **Files** (each as path:start-end and what it holds); **Architecture** (how the pieces connect, brief); **Report** only when the goal asks for a report, table or enumeration: the complete deliverable, never a summary of it.`

// childOptions are a read-only child's run options. The launch fixes the authority (read-only, no
// MCP, no spawn); agentID is the agent it runs, pinned by its first Start.
func (c *subagentController) childOptions(childRef config.ModelRef, agentID string) AgentOptions {
	// A child never inherits the execution runtimes: the host grants them explicitly through the
	// parent's ChildExecution override, and a read-only child keeps explore's authority either way.
	// Its budget is the parent's copy, so a child can never exceed it.
	evalEnabled, shared, lease := childEvalGrant(c.parentOpts)
	return inheritChildExecution(AgentOptions{
		Source:            c.parentOpts.Source,
		ModelRef:          childRef,
		Policy:            toolset.PolicyReadOnly,
		EvalEnabled:       evalEnabled,
		sharedEvalSession: shared,
		sharedEvalLease:   lease,
		ToolDenylist:      append([]string(nil), c.parentOpts.ToolDenylist...),
		SystemPrompt:      explorePrompt,
		MaxTokens:         c.parentOpts.MaxTokens,
		Temperature:       c.parentOpts.Temperature,
		parentSessionID:   c.parentID,
		ownerRun:          c.parentOpts.ownerRun,
		childAgent:        agentID,
		disableSubagents:  true,
		disableMCP:        true,
	}, c.parentOpts)
}

// claimedSummary reports a child an earlier identical dispatch claimed, only once that child has a committed first Run.
func (c *subagentController) claimedSummary(ctx context.Context, id string) (any, error) {
	row, err := c.supervisor.engine.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireStartedChild(row); err != nil {
		return nil, err
	}
	return c.summary(ctx, id)
}

func (c *subagentController) summary(ctx context.Context, childID string) (SubagentNode, error) {
	return c.supervisor.subagentNode(ctx, childID, c.parentID, RelationSubagent)
}

// observesRun reports whether a child is locally executing or durably running. Local execution is what this supervisor
// owns; the durable row is aggregate observation only, so a foreign or stale run is seen but never controlled here.
func (s *RunSupervisor) observesRun(ctx context.Context, id string) (bool, error) {
	active, _, err := s.observeRunStop(ctx, id)
	return active, err
}

// Take the immutable done channel with the membership observation. It closes
// after removal, even on failed admission. A successor has a different channel;
// a peer has none. In either case a wake is a hint, never a terminal verdict.
func (s *RunSupervisor) observeRunStop(ctx context.Context, id string) (bool, <-chan struct{}, error) {
	s.mu.RLock()
	run := s.runs[id]
	s.mu.RUnlock()
	if run != nil {
		return true, run.done, nil
	}
	status, err := s.engine.store.RunStatus(ctx, id)
	return status == agent.StatusRunning, nil, err
}

func (s *RunSupervisor) HasActiveSubagents(ctx context.Context, parentSessionID string) (bool, error) {
	if s == nil || s.engine == nil {
		return false, ErrRunSupervisorClosed
	}
	relations, err := s.engine.store.AllChildRelations(ctx, parentSessionID)
	if err != nil {
		return false, err
	}
	for _, relation := range relations {
		if relation.Kind != RelationSubagent {
			continue
		}
		active, err := s.observesRun(ctx, relation.ChildSessionID)
		if err != nil {
			return false, err
		}
		if active {
			return true, nil
		}
	}
	return false, nil
}

// SubagentTree lists a session's children, read-only subagents and execution tasks (Kind), with their
// own children, bounded by MaxSubagentTreeDepth and MaxSubagentTreeNodes.
func (s *RunSupervisor) SubagentTree(ctx context.Context, parentSessionID string) ([]SubagentNode, error) {
	nodes, _, err := s.subagentTree(ctx, parentSessionID, 0)
	return nodes, err
}

func (s *RunSupervisor) subagentTree(ctx context.Context, root string, hostLimit int) ([]SubagentNode, bool, error) {
	if s == nil || s.engine == nil {
		return nil, false, ErrRunSupervisorClosed
	}
	rows, incomplete, err := s.engine.store.SubagentTree(ctx, root, hostLimit)
	if err != nil {
		return nil, incomplete, err
	}
	out := []SubagentNode{}
	// In preorder only the current ancestor path can receive another child.
	var branch [MaxSubagentTreeDepth + 1]*[]SubagentNode
	branch[0] = &out
	for i := range rows {
		row := &rows[i]
		if row.TooLarge {
			return nil, incomplete, ErrContextProjectionTooLarge
		}
		node := SubagentNode{SessionID: row.Session.ID, ParentSessionID: row.ParentID, Kind: row.Kind, Withdrawn: row.Withdrawn}
		if hostLimit == 0 || !row.Withdrawn {
			identity, err := s.engine.decodeRuntime(row.Binding)
			if err != nil {
				return nil, incomplete, err
			}
			node = s.describeSubagent(&row.Session, row.ParentID, row.Kind, identity, row.Withdrawn, row.Delivery, row.Verification)
			node.Mode = row.Mode
			if hostLimit == 0 || (row.Depth < MaxSubagentTreeDepth && i+1 < MaxSubagentTreeNodes) {
				node.Children = []SubagentNode{}
			}
		}
		level := branch[row.Depth-1]
		*level = append(*level, node)
		branch[row.Depth] = &(*level)[len(*level)-1].Children
	}
	return out, incomplete, nil
}

func (e *Engine) SessionCheckpoints(ctx context.Context, sessionID string, limit int) ([]SessionCheckpoint, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	return e.store.Checkpoints(ctx, sessionID, limit)
}

// checkpointSubagentStop records a finished child on its parent. The checkpoint carries the three
// fields a parent needs to follow a child — which child, how it ended, which agent ran it — and no
// copy of the child's final text or failure message: those live on the child's session row and in
// the event returned to the supervisor for publication after run.stopped.
func (e *Engine) checkpointSubagentStop(parentID, childID string, runErr error) map[string]any {
	event := map[string]any{"childSessionId": childID}
	checkpoint := map[string]any{"childSessionId": childID}
	if value, err := e.store.Get(context.Background(), childID); err == nil {
		event["status"] = value.Status
		checkpoint["status"] = value.Status
		if value.AgentID != "" {
			checkpoint["agent"] = value.AgentID
		}
		if value.Final != nil {
			event["final"] = *value.Final
		}
	}
	if runErr != nil {
		event["error"] = runErr.Error()
	}
	if _, err := e.store.AppendCheckpoint(context.Background(), parentID, "subagent.stopped", checkpoint); err != nil && e.log != nil {
		// The stop notification describes the terminal run, not a successful disk write.
		// Do not retain ownership forever or retry a stale generation after a store failure.
		e.log.Warn("subagent.stop_checkpoint_failed", "parentSessionId", parentID, "childSessionId", childID)
	}
	return event
}

func subagentEventData(eventType, childID string, data map[string]any) map[string]any {
	out := map[string]any{
		"childSessionId": childID,
		"eventType":      eventType,
	}
	if data != nil {
		out["data"] = data
	}
	return out
}

func validateSubagentParent(parentID string) error {
	if strings.TrimSpace(parentID) == "" {
		return fmt.Errorf("subagent parent session id is required")
	}
	return nil
}
