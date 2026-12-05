package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Execution tasks (ADR-0006 D4, C2): a child session with relation "execution", its own worktree based
// on the parent workspace's committed HEAD, Policy workspace without shell, MCP or spawn tools, work
// units seeded from the objective and the configured checks. It runs under its own run lock and
// worktree lease. An immediate child belongs to the launching run; a host-started proposal/resume has
// its own lifetime. Terminal transitions reach the parent as task_result rows at its next Start.

// Relation kinds of child sessions.
const (
	RelationSubagent  = "subagent"
	RelationExecution = "execution"
)

// Delegation grants (AgentOptions.Delegation).
const (
	DelegationNone     = "none"
	DelegationPropose  = agent.DelegationPropose
	DelegationIsolated = agent.DelegationIsolated
)

var (
	// ErrTaskProposalNotFound: the parent's Task State holds no task with that id.
	ErrTaskProposalNotFound = taskstate.ErrTaskNotFound
	// ErrTaskProposalStarted: the task was already started.
	ErrTaskProposalStarted = taskstate.ErrTaskAlreadyStarted
	// ErrExecutionTaskNeedsCommit: a task's worktree is based on a commit; the parent's workspace is
	// not a git repository or has none.
	ErrExecutionTaskNeedsCommit = errors.New("execution tasks need a git workspace with at least one commit")
)

// ExecutionTask is a started execution task.
type ExecutionTask struct {
	SessionID       string `json:"sessionId"`
	ParentSessionID string `json:"parentSessionId"`
	// TaskID is the parent's task id when the task was a proposal; isolated tasks get theirs from the
	// parent's run after the start.
	TaskID  string         `json:"taskId,omitempty"`
	Base    string         `json:"base"`
	Runtime SessionRuntime `json:"runtime"`
	Status  string         `json:"status"`
}

// TaskResult is the JSON of a task_result row, after protocol.TaskResultHeader and a newline. Every
// field is read from durable state when the parent starts: the child's status and cause, its final
// answer, its open work units, its checks at the worktree's current state and its worktree.
type TaskResult struct {
	TaskID    string `json:"taskId,omitempty"`
	SessionID string `json:"sessionId"`
	// Agent is the catalog agent the child ran (ADR-0009 A3).
	Agent     string `json:"agent,omitempty"`
	Objective string `json:"objective"`
	Status    string `json:"status"`
	// Withdrawn is true when a revocation or privacy fence names the child: the result carries its
	// identity and status only - no objective, error, final, units, checks or worktree - and its
	// delivery stores no edge citing the child.
	Withdrawn bool            `json:"withdrawn,omitempty"`
	ErrorKind string          `json:"errorKind,omitempty"`
	Error     string          `json:"error,omitempty"`
	Final     string          `json:"final,omitempty"`
	Delivery  *DeliveryResult `json:"delivery,omitempty"`
	// OpenUnits are the child's work units that did not reach a terminal status.
	OpenUnits []TaskResultUnit `json:"openUnits,omitempty"`
	// Checks are the configured checks against the worktree as it is now; empty when none are
	// configured. ChecksError says why they could not be read.
	Checks      []TaskResultCheck `json:"checks"`
	ChecksError string            `json:"checksError,omitempty"`
	// Handoff is the worktree the user reviews and applies; HandoffError says why it could not be read.
	Handoff      *TaskHandoff `json:"handoff,omitempty"`
	HandoffError string       `json:"handoffError,omitempty"`
}

type TaskResultUnit struct {
	ID     string `json:"id"`
	Goal   string `json:"goal"`
	Status string `json:"status"`
}

type TaskResultCheck struct {
	ID        string `json:"id"`
	Required  bool   `json:"required"`
	Satisfied bool   `json:"satisfied"`
	// Status is the newest result's status at any fingerprint, "pending" without one.
	Status     string `json:"status"`
	Provenance string `json:"provenance,omitempty"`
}

type TaskHandoff struct {
	Branch     string   `json:"branch"`
	Path       string   `json:"path"`
	Base       string   `json:"base,omitempty"`
	Head       string   `json:"head,omitempty"`
	Exists     bool     `json:"exists"`
	DirtyFiles []string `json:"dirtyFiles,omitempty"`
	// DirtyCount counts every dirty file; DirtyFiles lists at most maxResultFiles.
	DirtyCount       int `json:"dirtyCount"`
	UnappliedCommits int `json:"unappliedCommits"`
}

const (
	maxResultFinalBytes = 4096
	maxResultFiles      = 20
	maxResultUnits      = 20
)

// normalizeDelegation maps "none" to the loop's empty grant and refuses unknown grants.
func normalizeDelegation(d string) (string, error) {
	if !agent.ValidDelegation(d) {
		return "", fmt.Errorf("unknown delegation: %q", d)
	}
	if d == DelegationNone {
		return agent.DelegationNone, nil
	}
	return d, nil
}

// taskStarter is the loop's TaskStarter for a run granted delegation isolated.
type taskStarter struct {
	supervisor *RunSupervisor
	parentID   string
	parentOpts AgentOptions
}

func (t *taskStarter) StartTask(ctx context.Context, objective, agentID string, suggestion config.Effort) (string, any, error) {
	opts := t.parentOpts
	opts.childEffortInputs.Suggestion = suggestion
	task, err := t.supervisor.startExecutionTask(ctx, t.parentID, objective, "", agentID, opts)
	if err != nil {
		return "", nil, err
	}
	return task.SessionID, task, nil
}

// taskStarterFor is the loop's TaskStarter: only a run granted delegation isolated has one.
func taskStarterFor(delegation string, t agent.TaskStarter) agent.TaskStarter {
	if delegation != agent.DelegationIsolated {
		return nil
	}
	return t
}

// StartProposedTask starts the parent's proposed task taskID (ADR-0006 D4): the user's authorization
// of a proposal recorded under delegation propose. It holds the parent's run lock (ErrRunHeld while
// the parent runs), so two calls never both start it, and starts exactly the stored objective. An
// unknown id is ErrTaskProposalNotFound, a started task ErrTaskProposalStarted. A child created for the
// proposal by an earlier call that failed before recording it is reused, not duplicated.
func (s *RunSupervisor) StartProposedTask(ctx context.Context, parentID, taskID string) (ExecutionTask, error) {
	if s == nil || s.engine == nil {
		return ExecutionTask{}, ErrRunSupervisorClosed
	}
	e := s.engine
	lock, err := e.acquireRun(ctx, parentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	defer lock.Release()
	state, err := e.loadTaskState(ctx, parentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	task, ok := state.FindTask(taskID)
	if !ok {
		return ExecutionTask{}, ErrTaskProposalNotFound
	}
	if task.State != taskstate.TaskProposed {
		return ExecutionTask{}, ErrTaskProposalStarted
	}
	if err := e.admitHubTask(ctx, parentID, state, task); err != nil {
		return ExecutionTask{}, err
	}
	child, err := e.proposalChild(ctx, parentID, taskID)
	if err != nil {
		return ExecutionTask{}, err
	}
	var started ExecutionTask
	// The proposal's agent and recorded bounds apply. A proposal without a recorded deadline policy is refused, not
	// started with defaults.
	agentID := cmp.Or(task.Agent, config.AgentWorker)
	started, err = s.materializeProposedTask(ctx, parentID, child, agentID, task)
	if err != nil {
		return ExecutionTask{}, err
	}
	now := time.Now().UTC()
	before := state.Clone()
	if err := state.StartTask(taskID, started.SessionID, now); err != nil {
		return started, err
	}
	state.Reopen(now)
	// The child's objective is the proposal's text: its edge derives the child from the proposal entry.
	if _, err := e.putTaskState(ctx, parentID, taskstate.ReasonUser, state, 0, agent.HostStateEdges(before, state)); err != nil {
		// The child runs; a retry finds it through its relation and records it.
		return started, fmt.Errorf("task %s started as %s but recording it failed: %w", taskID, started.SessionID, err)
	}
	e.events.publish("worker.task.assigned", parentID, map[string]any{"workerId": started.SessionID, "taskId": task.ID})
	return started, nil
}

// proposalChild is the execution child an earlier StartProposedTask created for taskID, "" for none.
func (e *Engine) proposalChild(ctx context.Context, parentID, taskID string) (string, error) {
	relations, err := e.store.AllChildRelations(ctx, parentID)
	if err != nil {
		return "", err
	}
	for _, r := range relations {
		if r.Kind != RelationExecution {
			continue
		}
		var meta struct {
			TaskID string `json:"taskId"`
		}
		if json.Unmarshal(r.Metadata, &meta) == nil && meta.TaskID == taskID {
			return r.ChildSessionID, nil
		}
	}
	return "", nil
}

// proposalStartOptions are the run options a proposal's recorded bounds stand for. A proposal without a recorded deadline
// policy starts nothing, and a recorded deadline already past refuses before any effect. Hub work has no proposing Run.
func proposalStartOptions(task taskstate.Task) (AgentOptions, error) {
	b := task.Bounds
	if b == nil && task.WorkUnitID != "" {
		return AgentOptions{}, nil
	}
	if b == nil || !b.DeadlineKnown {
		return AgentOptions{}, fmt.Errorf("proposal %s has no recorded deadline policy: %w", task.ID, ErrChildLaunchContract)
	}
	opts := AgentOptions{MaxSteps: b.MaxSteps, MaxToolCallsPerStep: b.MaxToolCallsPerStep, MaxTokens: b.MaxTokens,
		ToolDenylist: slices.Clone(b.ToolDenylist)}
	if b.ChildEffort == nil || b.ChildEffort.RequestID == "" {
		return AgentOptions{}, fmt.Errorf("proposal %s has no recorded parent effort basis: %w", task.ID, ErrChildLaunchContract)
	}
	opts.childEffortInputs = *b.ChildEffort
	if b.Deadline != nil {
		d := b.Deadline.UTC()
		if !d.After(time.Now()) {
			return AgentOptions{}, fmt.Errorf("proposal %s: %w", task.ID, agent.ErrRunDeadline)
		}
		opts.Deadline = &d
	}
	if b.Budget == nil {
		return AgentOptions{}, fmt.Errorf("proposal %s has no recorded budget: %w", task.ID, ErrChildLaunchContract)
	}
	if !validProposalBudget(*b.Budget) {
		return AgentOptions{}, fmt.Errorf("proposal %s has a malformed budget: %w", task.ID, ErrChildLaunchContract)
	}
	ceiling := *b.Budget
	opts.proposalBudgetCeiling = &ceiling
	return opts, nil
}

// validProposalBudget reports whether every recorded ceiling is a finite, non-negative value: a malformed one must not
// become unlimited.
func validProposalBudget(b config.Budget) bool {
	finite := func(v float64) bool { return v >= 0 && !math.IsInf(v, 0) }
	return b.MaxToolCalls >= 0 && b.MaxModelRequests >= 0 && b.TokenBudget >= 0 && finite(b.CostWarningUSD) && finite(b.CostLimitUSD)
}

// materializeProposedTask starts a proposal's child, or completes an earlier start of it. A child that has left its
// unstarted state is observed and never started again; one still reserved while this process holds it is refused.
func (s *RunSupervisor) materializeProposedTask(ctx context.Context, parentID, child, agentID string, task taskstate.Task) (ExecutionTask, error) {
	var row session.Session
	if child != "" {
		var err error
		if row, err = s.engine.store.Get(ctx, child); err != nil {
			return ExecutionTask{}, err
		}
		if aborted, abortErr := s.engine.store.ChildLaunchAbort(ctx, child); abortErr != nil {
			return ExecutionTask{}, abortErr
		} else if aborted != nil {
			return ExecutionTask{}, fmt.Errorf("proposal %s child %s cannot be scheduled: %w", task.ID, child, ErrChildLaunchAborted)
		}
		if row.Status != "created" {
			return s.engine.executionTask(ctx, parentID, child, task.ID)
		}
		if s.Active(child) {
			return ExecutionTask{}, fmt.Errorf("proposal %s child %s is reserved and not started: %w", task.ID, child, ErrChildLaunchContract)
		}
	}
	opts, err := proposalStartOptions(task)
	if err != nil {
		return ExecutionTask{}, err
	}
	if opts.Deadline != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadlineCause(ctx, *opts.Deadline, agent.ErrRunDeadline)
		defer cancel()
		if ctx.Err() != nil {
			return ExecutionTask{}, context.Cause(ctx)
		}
	}
	if child == "" {
		return s.startExecutionTask(ctx, parentID, task.Objective, task.ID, agentID, opts)
	}
	basis, err := s.engine.store.ChildLaunch(ctx, child)
	if err != nil {
		return ExecutionTask{}, err
	}
	if basis == nil {
		return ExecutionTask{}, ErrChildLaunchContract
	}
	if d := basis.Deadline; d != nil && (opts.Deadline == nil || d.Before(*opts.Deadline)) {
		if !time.Now().Before(*d) {
			return ExecutionTask{}, agent.ErrRunDeadline
		}
		opts.Deadline = d
	}
	units, err := s.engine.taskUnits(row.Goal)
	if err != nil {
		return ExecutionTask{}, err
	}
	if err := s.engine.delegationAgent(agentID, config.AgentInfo.TaskEligible); err != nil {
		return ExecutionTask{}, err
	}
	ref, err := s.engine.childModelRef(ctx, parentID, agentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	if _, err := s.Start(ctx, child, executionOptions(opts, ref, units, parentID, agentID)); err != nil {
		return ExecutionTask{}, err
	}
	return s.engine.executionTask(ctx, parentID, child, task.ID)
}

// startExecutionTask creates and starts one execution child of parentID. It refuses beyond
// concurrency.maxChildrenPerParent running children. A failure before the child's row is inserted leaves nothing
// behind. After the insert, a child whose binding is not confirmed stays identifiable and unexecutable; a failed start
// after a committed binding is discarded through DiscardUnstartedSession.
func (s *RunSupervisor) startExecutionTask(ctx context.Context, parentID, objective, taskID, agentID string, parentOpts AgentOptions) (ExecutionTask, error) {
	objective, err := taskstate.ValidTaskObjective(objective)
	if err != nil {
		return ExecutionTask{}, err
	}
	e := s.engine
	// Checked before the session and worktree exist: an ineligible agent leaves nothing behind.
	agentID = cmp.Or(strings.TrimSpace(agentID), config.AgentWorker)
	if err := e.delegationAgent(agentID, config.AgentInfo.TaskEligible); err != nil {
		return ExecutionTask{}, err
	}
	parentRuntime, err := e.SessionRuntime(ctx, parentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	base, err := committedHead(ctx, parentRuntime.Path)
	if err != nil {
		return ExecutionTask{}, err
	}
	ref, err := e.childModelRef(ctx, parentID, agentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	units, err := e.taskUnits(objective)
	if err != nil {
		return ExecutionTask{}, err
	}
	var spawnRef *session.SpawnRef
	if taskID == "" {
		if spawnRef, err = childSpawnRef(ctx, parentID, parentOpts); err != nil {
			return ExecutionTask{}, err
		}
	}
	childOpts := executionOptions(parentOpts, ref, units, parentID, agentID)
	edge, claimed, err := e.prepareSpawn(ctx, parentID, RelationExecution, objective, agentID, parentRuntime, base, childOpts, spawnRef)
	if err != nil {
		return ExecutionTask{}, err
	}
	if claimed != "" {
		return e.executionTask(ctx, parentID, claimed, taskID)
	}
	capacity, err := e.reserveCapacity(ctx, parentID)
	if err != nil {
		return ExecutionTask{}, err
	}
	defer capacity.release()

	id, err := newSessionID()
	if err != nil {
		return ExecutionTask{}, err
	}
	planned, err := e.plannedWorktree(id, base)
	if err != nil {
		return ExecutionTask{}, err
	}
	// The bootstrap lock fences the new child before its first commit and is released before Start.
	bootstrap, err := runlock.TryAcquire(e.runDir(), id)
	if err != nil {
		return ExecutionTask{}, err
	}
	bootstrapHeld := true
	releaseBootstrap := func() error {
		if !bootstrapHeld {
			return nil
		}
		bootstrapHeld = false
		return bootstrap.Release()
	}
	defer func() { _ = releaseBootstrap() }()
	planned.Kind, planned.Provisioning = runtimeWorktreeProvisioning, true
	relationMeta, _ := json.Marshal(map[string]any{"taskId": taskID, "base": base, "agent": agentID, "announceOnFirstRun": true})
	edge.Metadata = relationMeta
	binding := planned
	binding.Kind, binding.Owner = RuntimeWorktree, id
	edge.ChildSessionID = id
	launch, err := s.engine.snapshotChildLaunch(ctx, edge, agentID, childOpts, binding)
	if err != nil {
		return ExecutionTask{}, err
	}
	edge.Launch = launch
	childOpts.Deadline = launch.Deadline
	handle, err := e.persistSession(ctx, id, SessionOptions{
		Goal: objective,
		Metadata: map[string]any{
			session.MetadataKeySubagent: map[string]any{"parentSessionId": parentID, "mode": RelationExecution},
			session.MetadataKeyRuntime:  planned,
		},
	}, &edge)
	if err != nil {
		// Only a refused insert with no row is safe to unlink the lock: a retained or unknown row keeps its lock.
		releaseErr := releaseBootstrap()
		_, readErr := e.store.Get(context.WithoutCancel(ctx), id)
		var unlinkErr error
		if releaseErr == nil && errors.Is(readErr, session.ErrNotFound) {
			unlinkErr = runlock.Remove(e.runDir(), id)
		}
		if claimed := existingSpawnID(err); claimed != "" && releaseErr == nil && errors.Is(readErr, session.ErrNotFound) && unlinkErr == nil {
			return e.executionTask(ctx, parentID, claimed, taskID)
		}
		return ExecutionTask{}, errors.Join(err, releaseErr, unlinkErr)
	}
	child := handle.ID
	identity, receipt, err := e.provisionWorktree(ctx, child, planned)
	if err != nil {
		cause := fmt.Errorf("execution child %s: worktree not provisioned: %w", child, err)
		if releaseErr := releaseBootstrap(); releaseErr != nil {
			return ExecutionTask{}, errors.Join(cause, releaseErr)
		}
		if _, cleanErr := e.deleteSession(context.WithoutCancel(ctx), child, WorktreeCleanup{}, true, &receipt, nil); cleanErr != nil {
			checkoutCreated := receipt.created.Path != ""
			recommended := "verify_no_checkout_exists_then_discard_keep_branch"
			if checkoutCreated {
				recommended = "dispose_checkout_and_registration_locally_then_discard_keep_branch"
			}
			abortErr := e.recordChildLaunchAbort(context.WithoutCancel(ctx), session.ChildLaunchAbort{
				SessionID:                      child,
				ParentSessionID:                parentID,
				Stage:                          session.ChildLaunchAbortStageProvisionBinding,
				Cause:                          cause.Error(),
				CleanupError:                   cleanErr.Error(),
				WorktreePath:                   cmp.Or(receipt.created.Path, planned.Path),
				Branch:                         cmp.Or(receipt.created.Branch, planned.Branch),
				Base:                           cmp.Or(receipt.created.Base, planned.Base),
				Head:                           receipt.created.Head,
				CheckoutCreated:                checkoutCreated,
				BindingCommitted:               false,
				RequiresLocalDisposal:          checkoutCreated,
				RequiresRegistrationResolution: checkoutCreated,
				RecommendedCleanup:             recommended,
			})
			return ExecutionTask{}, errors.Join(cause, fmt.Errorf("rollback of execution child %s not confirmed: %w", child, cleanErr), abortErr)
		}
		return ExecutionTask{}, cause
	}
	if err := releaseBootstrap(); err != nil {
		return ExecutionTask{}, err
	}
	if _, err := s.startWithCapacity(ctx, child, childOpts, &capacity); err != nil {
		if errors.Is(err, ErrRunHeld) || errors.Is(err, ErrSessionStarted) {
			return ExecutionTask{}, err
		}
		_, cleanupErr := e.DiscardUnstartedSession(context.WithoutCancel(ctx), child, WorktreeCleanup{})
		var abortErr error
		if cleanupErr != nil && !errors.Is(cleanupErr, ErrSessionStarted) {
			abortErr = e.recordChildLaunchAbort(context.WithoutCancel(ctx), session.ChildLaunchAbort{
				SessionID:                      child,
				ParentSessionID:                parentID,
				Stage:                          session.ChildLaunchAbortStageFirstRunRefused,
				Cause:                          err.Error(),
				CleanupError:                   cleanupErr.Error(),
				WorktreePath:                   identity.Path,
				Branch:                         identity.Branch,
				Base:                           identity.Base,
				Head:                           identity.Head,
				CheckoutCreated:                true,
				BindingCommitted:               true,
				RequiresLocalDisposal:          true,
				RequiresRegistrationResolution: true,
				RecommendedCleanup:             "dispose_checkout_and_registration_locally_then_discard",
			})
		}
		return ExecutionTask{}, errors.Join(err, cleanupErr, abortErr)
	}
	payload := map[string]any{"childSessionId": child, "taskId": taskID, "base": base, "branch": identity.Branch, "agent": agentID}
	_, _ = e.store.AppendCheckpoint(context.Background(), parentID, "task.started", payload)
	e.events.publish("task.started", parentID, payload)
	return e.executionTask(ctx, parentID, child, taskID)
}

func (e *Engine) recordChildLaunchAbort(ctx context.Context, record session.ChildLaunchAbort) error {
	lock, err := e.acquireRun(ctx, record.SessionID)
	if err != nil {
		return err
	}
	defer lock.Release()
	return e.store.RecordChildLaunchAbort(ctx, record)
}

func (e *Engine) executionTask(ctx context.Context, parentID, child, taskID string) (ExecutionTask, error) {
	row, err := e.store.Get(ctx, child)
	if err != nil {
		return ExecutionTask{}, err
	}
	if err := requireStartedChild(row); err != nil {
		if aborted, abortErr := e.store.ChildLaunchAbort(ctx, child); abortErr == nil && aborted != nil {
			return ExecutionTask{}, fmt.Errorf("%w: execution child %s", ErrChildLaunchAborted, child)
		}
		return ExecutionTask{}, err
	}
	identity, err := e.recordedRuntime(ctx, child)
	if err != nil {
		return ExecutionTask{}, err
	}
	return ExecutionTask{SessionID: child, ParentSessionID: parentID, TaskID: taskID, Base: identity.Base, Runtime: identity, Status: row.Status}, nil
}

// committedHead is the commit HEAD names in workspace.
func committedHead(ctx context.Context, workspace string) (string, error) {
	repo, err := repository.New(workspace)
	if err != nil {
		return "", err
	}
	head, err := repo.GitHead(ctx)
	if err != nil || head == "" {
		return "", ErrExecutionTaskNeedsCommit
	}
	return head, nil
}

// childModelRef is a child's model: the first model of the child agent's own list, else the
// parent's pinned model (design §4.5, ADR-0009).
func (e *Engine) childModelRef(ctx context.Context, parentID, agentID string) (config.ModelRef, error) {
	parent, err := e.store.Get(ctx, parentID)
	if err != nil {
		return "", err
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return "", err
	}
	if a, ok := cfg.Effective().Agent(agentID); ok && len(a.Models) > 0 {
		return a.Models[0].Model, nil
	}
	return config.ModelRef(parent.ModelRef), nil
}

// taskUnits is the work-unit seed of a task: one unit for the objective that lists every required
// check, so it completes only on passing evaluator verdicts.
func (e *Engine) taskUnits(objective string) (json.RawMessage, error) {
	specs, _, err := e.effectiveChecks()
	if err != nil {
		return nil, err
	}
	var checks []string
	for _, s := range specs {
		if s.Required {
			checks = append(checks, s.ID)
		}
	}
	return json.Marshal(map[string]any{"workUnits": []map[string]any{{"id": "task", "goal": objective, "checks": checks}}})
}

// workerPrompt is the fixed prompt of an execution child (the worker agent). It adapts oh-my-pi's
// task prompt (THIRD_PARTY_NOTICES.md) and keeps the default task duties: inspect, verify, record
// durable findings, obey a Workflow Contract. The authority sentence is appended here because the
// child sets its own prompt, which replaces agent.SystemPrompt's default.
const workerPrompt = `You are a LumenCortex execution worker with one assigned objective.
- Hyperfocus the objective; never deviate or add scope.
- Inspect before editing. Prefer editing existing files; do not create documentation files unless the objective asks for one.
- Avoid full-file reads: read the sections the objective names.
- Keep changes scoped to the objective, and verify with evidence before claiming completion.
- Record what later steps need, such as a root cause, a decision or an approach that failed, using the session tools available.
- When a Workflow Contract is active, obey its current action, tool boundary, outcomes, routes, and gates.
- Your final message is the minimum useful result for the parent: what changed with paths, what you verified, and anything left.`

// executionOptions are an execution child's run options. The child's authority is fixed here, not by
// the host: Policy workspace (file tools confined to its worktree, no shell), no MCP, no spawn, no
// delegation, never interactive. Step and output bounds, effort and the tool denylist come from the
// parent run when there is one. agentID is the agent the child runs, pinned by its first Start.
func executionOptions(parent AgentOptions, ref config.ModelRef, units json.RawMessage, parentID, agentID string) AgentOptions {
	evalEnabled, shared, lease := childEvalGrant(parent)
	return inheritChildExecution(AgentOptions{
		ModelRef:          ref,
		Policy:            toolset.PolicyWorkspace,
		EvalEnabled:       evalEnabled,
		sharedEvalSession: shared,
		sharedEvalLease:   lease,
		ToolDenylist:      append([]string(nil), parent.ToolDenylist...),
		WorkUnits:         units,
		SystemPrompt:      workerPrompt + "\n" + policyAuthority(toolset.PolicyWorkspace),
		MaxTokens:         parent.MaxTokens,
		Temperature:       parent.Temperature,
		parentSessionID:   parentID,
		ownerRun:          parent.ownerRun,
		sessionTask:       true,
		childAgent:        agentID,
		disableSubagents:  true,
		disableMCP:        true,
	}, parent)
}

// constrainChild applies a child's fixed authority to a Start of that child: an explicit resume by the
// host keeps the model, step bounds and input it asks for, but never a wider policy, MCP, spawn tools or
// delegation, and never another agent (the requested one is ignored, as for every child). A spawn
// child stays read-only; an execution child stays at workspace in its worktree. Other sessions are
// unchanged.
func (e *Engine) constrainChild(ctx context.Context, relation session.Relation, opts AgentOptions) (AgentOptions, error) {
	switch relation.Kind {
	case RelationExecution:
		var assignment struct {
			TaskID             string `json:"taskId"`
			AnnounceOnFirstRun bool   `json:"announceOnFirstRun"`
		}
		if err := json.Unmarshal(relation.Metadata, &assignment); err != nil {
			return opts, err
		}
		if assignment.TaskID != "" {
			state, err := e.loadTaskState(ctx, relation.ParentSessionID)
			if err != nil {
				return opts, err
			}
			if task, found := state.FindTask(assignment.TaskID); found && task.WorkUnitID != "" {
				if err := e.admitHubTask(ctx, relation.ParentSessionID, state, task); err != nil {
					return opts, err
				}
				if opts.Debug == nil {
					opts.Debug = &AgentDebugOptions{}
				}
			}
		}
		opts.Policy = toolset.PolicyWorkspace
		opts.announceExecutionLaunch = assignment.AnnounceOnFirstRun
		// The launcher's agent (unexported: never a host's) is kept for the first Start; later
		// Starts run the agent the child pinned, which outranks this default.
		opts.childAgent = cmp.Or(opts.childAgent, config.AgentWorker)
	case RelationSubagent:
		opts.Policy = toolset.PolicyReadOnly
		opts.childAgent = cmp.Or(opts.childAgent, config.AgentExplore)
	default:
		return opts, nil
	}
	opts.Delegation = ""
	opts.Interactive = false
	opts.parentSessionID = relation.ParentSessionID
	opts.disableSubagents = true
	opts.disableMCP = true
	opts.subagents = nil
	opts.tasks = nil
	return opts, nil
}

// activeChildren counts the parent's children of any kind that run: in this supervisor, or recorded
// running by another process.
func (s *RunSupervisor) activeChildren(ctx context.Context, parentID string) (int, error) {
	relations, err := s.engine.store.AllChildRelations(ctx, parentID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, r := range relations {
		active, err := s.observesRun(ctx, r.ChildSessionID)
		if err != nil {
			return 0, err
		}
		if active {
			count++
		}
	}
	return count, nil
}

// CancelSubtree is the host's Stop for a session and everything it started (ADR-0006 D4): it cancels
// the session's run and the runs of all its descendants that this supervisor executes, and returns
// the ids it cancelled. Cancel also reaches active descendants; this method enumerates durable
// relations. Runs held by another process are not reachable from here.
func (s *RunSupervisor) CancelSubtree(ctx context.Context, sessionID string) ([]string, error) {
	if s == nil || s.engine == nil {
		return nil, ErrRunSupervisorClosed
	}
	ids := []string{sessionID}
	seen := map[string]bool{sessionID: true}
	for i := 0; i < len(ids); i++ {
		relations, err := s.engine.store.AllChildRelations(ctx, ids[i])
		if err != nil {
			return nil, err
		}
		for _, r := range relations {
			if !seen[r.ChildSessionID] {
				seen[r.ChildSessionID] = true
				ids = append(ids, r.ChildSessionID)
			}
		}
	}
	var cancelled []string
	for _, id := range ids {
		if s.Cancel(id) {
			cancelled = append(cancelled, id)
		}
	}
	return cancelled, nil
}

// terminalStatus reports whether a run status is a terminal transition a task_result reports.
func terminalStatus(status string) bool {
	switch status {
	case agent.StatusCompleted, agent.StatusFailed, agent.StatusInterrupted, agent.StatusWaitingGate:
		return true
	}
	return false
}

// taskResults builds the task_result rows of a parent's Start and advances the delivery cursor in
// state: one row for each execution child whose terminal transition (its newest seq and status) the
// cursor has not seen. The caller commits the rows and state in one transaction, under the parent's
// run lock, so each transition is delivered exactly once. A child still running is delivered later.
// withdrawn are the delivered children a fence names: their rows carry no content of the child, and
// the caller stores no edge citing them.
func (e *Engine) taskResults(ctx context.Context, parentID string, state *taskstate.State) (rows []protocol.Message, withdrawn map[string]bool, err error) {
	relations, err := e.store.AllChildRelations(ctx, parentID)
	if err != nil {
		return nil, nil, err
	}
	if len(relations) == 0 {
		return nil, nil, nil
	}
	marks, err := e.store.TaskNotifications(ctx, parentID)
	if err != nil {
		return nil, nil, err
	}
	latest := make(map[string]taskstate.TaskMark)
	for _, m := range marks {
		if m.Source == RelationExecution {
			latest[m.SourceID] = m
		}
	}
	for _, r := range relations {
		if r.Kind != RelationExecution {
			continue
		}
		child, err := e.store.Get(ctx, r.ChildSessionID)
		if err != nil {
			return nil, nil, err
		}
		if !terminalStatus(child.Status) {
			continue
		}
		seq, err := e.store.NewestMessageSeq(ctx, child.ID)
		if err != nil {
			return nil, nil, err
		}
		mark := taskstate.TaskMark{Seq: seq, Status: child.Status}
		childState, err := e.loadTaskState(ctx, child.ID)
		if err != nil {
			return nil, nil, err
		}
		if childState.DeliveryResult != nil {
			raw, err := json.Marshal(childState.DeliveryResult)
			if err != nil {
				return nil, nil, err
			}
			mark.Delivery = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		if state.Delivered(child.ID, mark) {
			continue
		}
		m := latest[child.ID]
		first := m.NotificationID != "" && m.Status == child.Status && m.Generation == child.RunEpoch
		if first && (m.Attempts > 0 || m.Disposition != "") && mark.Delivery == "" {
			continue
		}
		fenced, err := e.store.SessionWithdrawn(ctx, child.ID)
		if err != nil {
			return nil, nil, err
		}
		var result TaskResult
		if fenced {
			result = withdrawnTaskResult(*state, r, child)
			if withdrawn == nil {
				withdrawn = map[string]bool{}
			}
			withdrawn[child.ID] = true
		} else if result, err = e.taskResult(ctx, *state, r, child); err != nil {
			return nil, nil, err
		}
		if !fenced {
			result.Delivery = childState.DeliveryResult
		}
		origin := protocol.OriginTaskResult
		var payload any = result
		if first && m.Attempts == 0 && m.Disposition == "" {
			origin = protocol.OriginRuntimeNotice
			payload = struct {
				TaskResult
				NotificationID string `json:"notificationId"`
				Pull           string `json:"pull"`
			}{result, m.NotificationID, "task_inspect"}
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, protocol.Message{Role: "user", Origin: origin, Content: protocol.TaskResultHeader + "\n" + string(raw)})
		state.MarkDelivered(child.ID, mark)
	}
	return rows, withdrawn, nil
}

// withdrawnTaskResult is the result of a child a fence names: which task, which child and how it
// ended, nothing the child produced.
func withdrawnTaskResult(parent taskstate.State, relation session.Relation, child session.Session) TaskResult {
	return TaskResult{TaskID: taskIDOf(parent, relation, child.ID), SessionID: child.ID, Agent: child.AgentID, Status: child.Status,
		Withdrawn: true, Checks: []TaskResultCheck{}}
}

// taskIDOf is the task id of a child: the parent's Task State entry, else the relation's metadata.
func taskIDOf(parent taskstate.State, relation session.Relation, childID string) string {
	for _, t := range parent.Tasks {
		if t.SessionID == childID {
			return t.ID
		}
	}
	var meta struct {
		TaskID string `json:"taskId"`
	}
	_ = json.Unmarshal(relation.Metadata, &meta)
	return meta.TaskID
}

// taskResult reads one child's result. Storage errors fail the Start; a worktree or checks that
// cannot be read are reported in the result instead.
func (e *Engine) taskResult(ctx context.Context, parent taskstate.State, relation session.Relation, child session.Session) (TaskResult, error) {
	out := TaskResult{TaskID: taskIDOf(parent, relation, child.ID), SessionID: child.ID, Agent: child.AgentID, Objective: truncateBytes(child.Goal, 512), Status: child.Status, Checks: []TaskResultCheck{}}
	if len(child.Error) > 0 {
		var cause struct{ Kind, Message string }
		_ = json.Unmarshal(child.Error, &cause)
		out.ErrorKind, out.Error = cause.Kind, truncateBytes(cause.Message, 512)
	}
	if child.Final != nil {
		out.Final = truncateBytes(*child.Final, maxResultFinalBytes)
	}
	state, err := e.loadTaskState(ctx, child.ID)
	if err != nil {
		return TaskResult{}, err
	}
	out.Delivery = state.DeliveryResult
	for _, u := range state.Units().Incomplete() {
		if len(out.OpenUnits) == maxResultUnits {
			break
		}
		out.OpenUnits = append(out.OpenUnits, TaskResultUnit{ID: u.ID, Goal: truncateBytes(u.Goal, 256), Status: string(u.Status)})
	}

	identity, err := e.SessionRuntime(ctx, child.ID)
	if err != nil {
		return TaskResult{}, err
	}
	if identity.Kind != RuntimeWorktree {
		// The worktree was removed: checks would be read against another workspace.
		out.ChecksError = "the task's worktree was removed"
		out.HandoffError = out.ChecksError
		return out, nil
	}
	if info, err := e.SessionChecks(ctx, child.ID); err != nil {
		out.ChecksError = err.Error()
	} else {
		for _, c := range info.Checks {
			rc := TaskResultCheck{ID: c.Spec.ID, Required: c.Spec.Required, Satisfied: c.Satisfied, Status: "pending"}
			if c.Newest != nil {
				rc.Status, rc.Provenance = c.Newest.Status, c.Newest.Provenance
			}
			out.Checks = append(out.Checks, rc)
		}
	}
	in, err := e.InspectSessionWorktree(ctx, child.ID)
	if err != nil {
		out.HandoffError = err.Error()
		return out, nil
	}
	h := &TaskHandoff{Branch: in.Branch, Path: in.Path, Base: identity.Base, Head: in.Head, Exists: in.Exists, DirtyCount: len(in.DirtyFiles), UnappliedCommits: len(in.UnappliedCommits)}
	h.DirtyFiles = in.DirtyFiles[:min(len(in.DirtyFiles), maxResultFiles)]
	out.Handoff = h
	if in.Uncertain != "" {
		out.HandoffError = in.Uncertain
	}
	return out, nil
}

// truncateBytes cuts s to at most n bytes at a rune boundary.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + " …"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }
