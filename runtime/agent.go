package runtime

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

type AgentOptions struct {
	// External runs must explicitly match the engine pinned at session creation.
	Harness           string                                          `json:"harness,omitempty"`
	HarnessSettings   []HarnessSetting                                `json:"harnessSettings,omitempty"`
	HarnessPaths      []string                                        `json:"harnessPaths,omitempty"`
	ApproveHarness    func(context.Context, HarnessPermission) string `json:"-"`
	OnHarnessActivity func(HarnessActivity)                           `json:"-"`
	// Source selects a configured route for this run and its children. It
	// never rewrites the shared configuration or another session's defaults.
	Source    string `json:"-"`
	Subagents *bool  `json:"-"` // explicit host override for supervised roots
	MoveLight *bool  `json:"-"` // per-run CLI override, never part of the Host API
	// OnTitle runs after the first interactive turn's title commits. Its context
	// belongs to the Engine, not the prompt. The host must honor cancellation.
	OnTitle func(context.Context) `json:"-"`
	// TitleFromGoal uses the host's original label instead of expanded skill or review instructions.
	TitleFromGoal bool `json:"-"`
	// Both callbacks are run-local host authority, never session or child state.
	OnDelta          func(protocol.StreamDelta)                         `json:"-"`
	ApproveExec      func(context.Context, string, map[string]any) bool `json:"-"`
	observer         func(context.Context, int64, <-chan Event) error
	recoveryRevision string // exact post-reconcile subject bound to this admission
	// Cognition is resolved once at Runtime admission, before preparation can
	// execute checks or call a model. Zero inherits persistent activation.
	Cognition         CognitionMode `json:"cognition,omitempty"`
	admission         *session.RunAdmission
	parentAdmission   *session.RunAdmission
	recovery          *session.ChildRecoveryCommand
	resumeToolCeiling []string // immutable contract names, for the recovery notice only
	// Input is a user message appended to the session's transcript under the run
	// lock, after Reconcile. It is the only way a host adds to an existing
	// transcript.
	Input  string           `json:"input,omitempty"`
	Images []protocol.Image `json:"-"` // user input only, never inherited by a child launch
	// Agent selects the catalog agent (ADR-0009). When it differs from the session's pinned agent it
	// re-pins the session (rule agent.user) and, unless ModelRef names a model, re-pins the model to
	// the agent's first one; empty keeps the pinned agent, or pins "agent" on a session that has
	// none. The agent's ceilings cap Policy and Delegation, and its instructions are appended to the
	// system prompt. Child runs ignore it: their agent is fixed when they are created.
	Agent string `json:"agent,omitempty"`
	// ModelRef selects the session's model. When it differs from the session's pinned model it
	// re-pins the session (rule model.user); empty keeps the pinned model, or pins the agent's first
	// model (else the configured default) on a session that has none.
	ModelRef config.ModelRef `json:"modelRef,omitempty"`
	// ManualModel marks an explicit picker selection rather than a role's current primary.
	ManualModel bool   `json:"-"`
	ServiceTier string `json:"serviceTier,omitempty"`
	// Effort overrides the configured default reasoning effort for this run: "" (the default),
	// none, minimal, low, medium, high, xhigh, max, or auto (classify this turn before its first request; the
	// resolved level then acts as the run's default).
	Effort config.Effort `json:"effort,omitempty"`
	Policy string        `json:"policy,omitempty"`
	// MaxSteps: -1 means unlimited; zero inherits/defaults; positive is an explicit bound.
	MaxSteps            int             `json:"maxSteps,omitempty"`
	MaxToolCallsPerStep int             `json:"maxToolCallsPerStep,omitempty"`
	ToolAllowlist       []string        `json:"toolAllowlist,omitempty"`
	ToolDenylist        []string        `json:"toolDenylist,omitempty"`
	SystemPrompt        string          `json:"systemPrompt,omitempty"`
	Workflow            json.RawMessage `json:"workflow,omitempty"`
	WorkUnits           json.RawMessage `json:"workUnits,omitempty"`
	// Delivery is an explicit host contract persisted once and reused on resume.
	Delivery    *DeliveryContract `json:"delivery,omitempty"`
	MaxTokens   int               `json:"maxTokens,omitempty"`
	Temperature *float64          `json:"temperature,omitempty"`
	// Interactive marks a conversation turn (ADR-0006 D3): without a host workflow, a text answer ends
	// the run completed and leaves open work units and checks to the thread's resolution; a run that
	// changed the workspace still has its required checks decided. The default, false, keeps the full
	// completion gate. Subagent runs are never interactive.
	Interactive bool `json:"interactive,omitempty"`
	// Delegation grants the start_task tool (ADR-0006 D4): "" or "none" (the default) registers none,
	// "propose" records proposals the user starts with RunSupervisor.StartProposedTask, "isolated"
	// starts execution tasks directly and needs RunSupervisor.Start. It is independent of Policy: a
	// read-only conversation starts write-capable tasks only with this grant. Children never hold it.
	Delegation string `json:"delegation,omitempty"`
	// Deadline is an optional absolute execution deadline; nil sets no global time limit.
	// Children inherit it and caller cancellation. A child's explicit deadline may only shorten it.
	// DeadlineReserveSeconds is a delivery hint, not an earlier automatic execution stop.
	Deadline               *time.Time `json:"deadline,omitempty"`
	DeadlineReserveSeconds int        `json:"deadlineReserveSeconds,omitempty"`
	// Budget is this run's budget (ADR-0019 §6): each non-zero field overrides the global file's
	// execution.budget, which bounds every run, child runs included. The result's spend reports what
	// the run used.
	Budget *config.Budget `json:"budget,omitempty"`
	// Retry overrides the global recovery policy. Immediate children inherit a copy; a same-contract
	// Resume can narrow the durable allowance, never renew it by switching models or restarting.
	Retry *config.Retry `json:"retry,omitempty"`
	// ChildExecution overrides execution controls of immediately spawned children, not authority.
	// A host may also set AgentOptions directly when explicitly starting/resuming an existing child.
	ChildExecution *ChildExecutionOptions `json:"childExecution,omitempty"`
	// EvalEnabled opts this run into the host's execution runtimes. It is off unless the host enabled
	// Eval in Engine Options and set this flag: disabled keeps the legacy tool catalog unchanged.
	EvalEnabled bool `json:"evalEnabled,omitempty"`
	// Verification configures the completion gate's semantic level, claim coverage and bounded repair
	// loop (spec §24-25). nil keeps the existing gate.
	Verification *VerificationOptions `json:"verification,omitempty"`
	// Review opts this run into the single, read-only independent review (spec §22). nil or
	// Enabled false runs none, and no model request is made for a review.
	Review *ReviewOptions `json:"review,omitempty"`
	// Debug configures safe-boundary observation; it never grants tool authority.
	Debug         *AgentDebugOptions `json:"debug,omitempty"`
	ownerRun      *managedRun
	hostStart     *hostRunStart
	handoffLeases *session.TaskLeaseTransfer
	// sessionTask marks an execution child launched under its parent Session, not the creating Turn.
	sessionTask bool

	subagents toolset.SubagentController
	// sharedEvalSession and sharedEvalLease are the host's grant of a parent kernel to this child,
	// set by the launch, never by the child's model. The grant is created at the child's Start.
	sharedEvalSession string
	sharedEvalLease   time.Duration
	// childAgent is a child run's default agent: explore for a read-only subagent, worker for an
	// execution task. "" for a thread.
	childAgent                string
	childEffortInputs         taskstate.ChildEffortInputs
	childEffort               *session.ChildEffortPolicy
	restoredEffort            *session.RequestEffort
	restoredProfileAuthorized bool
	worktreeLaunch            *session.ChildLaunchContract
	// proposalBudgetCeiling is the effective budget a proposal recorded. It only narrows a deferred child's budget and
	// is never a host control.
	proposalBudgetCeiling *config.Budget
	// announceExecutionLaunch marks the first Run of an execution child: its session and worktree are announced only
	// after that Run commits.
	announceExecutionLaunch bool
	tasks                   agent.TaskStarter
	parentSessionID         string
	disableSubagents        bool
	disableMCP              bool
	// maintenance marks the maintainer's run (runtime/cognition.go). Only a session Core created for
	// maintenance runs with it, and such a session runs with nothing else.
	maintenance bool
}

// ChildExecutionOptions overrides inherited limits; zero/nil inherits, -1 removes a step/batch cap.
// Deadline cannot extend the parent's deadline or detach cancellation.
type ChildExecutionOptions struct {
	// Effort is an exact child lock. EffortMax can only narrow the other child ceilings.
	Effort              config.Effort `json:"effort,omitempty"`
	EffortMax           config.Effort `json:"effortMax,omitempty"`
	MaxSteps            int           `json:"maxSteps,omitempty"`
	MaxToolCallsPerStep int           `json:"maxToolCallsPerStep,omitempty"`
	Deadline            *time.Time    `json:"deadline,omitempty"`
	// EvalEnabled grants a child the host's execution tools. nil or false keeps them off: a child
	// never inherits its parent's EvalEnabled, and its model can never grant itself anything.
	EvalEnabled *bool `json:"evalEnabled,omitempty"`
	// SharedKernel grants the child read-only artifact/result access to a parent's kernel.
	// The child executes in its own authority-domain kernel; the observer lease is
	// bounded by SharedKernelLeaseSeconds and grants no control of the parent's process.
	SharedKernel string `json:"sharedKernel,omitempty"`
	// SharedKernelLeaseSeconds bounds the grant's lease. Zero or negative takes five minutes; more
	// than an hour is capped at an hour.
	SharedKernelLeaseSeconds int `json:"sharedKernelLeaseSeconds,omitempty"`
}

// childEvalGrant is the host's explicit grant for a child's execution tools. It is read only from the
// parent's ChildExecution override, never from the parent's own EvalEnabled and never from model
// input. Absent means the child has no eval tools.
func childEvalGrant(parent AgentOptions) (bool, string, time.Duration) {
	override := parent.ChildExecution
	if override == nil || override.EvalEnabled == nil || !*override.EvalEnabled {
		return false, "", 0
	}
	lease := time.Duration(override.SharedKernelLeaseSeconds) * time.Second
	if lease <= 0 {
		lease = 5 * time.Minute
	}
	if lease > time.Hour {
		lease = time.Hour
	}
	return true, strings.TrimSpace(override.SharedKernel), lease
}

func inheritChildExecution(child, parent AgentOptions) AgentOptions {
	child.parentAdmission = parent.admission
	child.childEffortInputs = parent.delegatedEffortInputs()
	child.MaxSteps, child.MaxToolCallsPerStep = parent.MaxSteps, parent.MaxToolCallsPerStep
	child.DeadlineReserveSeconds = parent.DeadlineReserveSeconds
	child.Retry = cloneRetry(parent.Retry)
	if parent.Budget != nil {
		value := *parent.Budget
		child.Budget = &value
	}
	if parent.proposalBudgetCeiling != nil {
		value := *parent.proposalBudgetCeiling
		child.proposalBudgetCeiling = &value
	}
	if parent.Deadline != nil {
		value := *parent.Deadline
		child.Deadline = &value
	}
	if override := parent.ChildExecution; override != nil {
		if override.MaxSteps != 0 {
			child.MaxSteps = override.MaxSteps
		}
		if override.MaxToolCallsPerStep != 0 {
			child.MaxToolCallsPerStep = override.MaxToolCallsPerStep
		}
		if override.Deadline != nil && (child.Deadline == nil || override.Deadline.Before(*child.Deadline)) {
			value := *override.Deadline
			child.Deadline = &value
		}
	}
	return child
}

func executionContext(ctx context.Context, opts AgentOptions) (context.Context, context.CancelFunc) {
	if opts.Deadline != nil {
		return context.WithDeadlineCause(ctx, *opts.Deadline, agent.ErrRunDeadline)
	}
	return context.WithCancel(ctx)
}

type AgentResult struct {
	SessionID string         `json:"sessionId"`
	Status    string         `json:"status"`
	ExitKind  string         `json:"-"` // in-process terminal cause, never a later run's session row
	Final     string         `json:"final,omitempty"`
	Usage     protocol.Usage `json:"usage"`
	// InitialUsage is the committed Start snapshot for RunAgentObserved.
	// Only the lock owner knows this turn's baseline across ACP bindings.
	InitialUsage json.RawMessage `json:"-"`
	WaitingGate  bool            `json:"waitingGate,omitempty"`
	Workflow     any             `json:"workflow,omitempty"`
	// Spend is what the run used against its budget: tool calls, model requests, and tokens and cost
	// split into known, estimated and unknown (ADR-0019 §6).
	Spend agent.Spend `json:"spend"`
	// Delivery is a separate verification outcome; it never changes Status or the Agent error.
	Delivery *DeliveryResult `json:"delivery,omitempty"`
	Outcome  RunOutcome      `json:"-"` // internal receipt; Host v1 is frozen
	// Cognition is a separate terminal memory outcome, never a task success claim.
	Cognition *CognitionCompletion `json:"cognition,omitempty"`
}

// RunAgent runs the agent loop to its exit on the calling goroutine. It holds the
// session's run lock for the whole call and returns ErrRunHeld, having written
// nothing, when another Engine holds it. RunSupervisor.Start is the asynchronous
// entry point with the same contract.
func (e *Engine) RunAgent(ctx context.Context, sessionID string, opts AgentOptions) (AgentResult, error) {
	return e.RunAgentObserved(ctx, sessionID, opts, nil)
}

// RunAgentObserved brackets an admitted run with a session-only event stream
// and a transcript cursor. The observer must drain until channel close and
// return before the session lock is released. As with Events, consumers must
// check HostSessionAccess before exposing content to another process.
func (e *Engine) RunAgentObserved(ctx context.Context, sessionID string, opts AgentOptions, observe func(context.Context, int64, <-chan Event) error) (_ AgentResult, err error) {
	if config.Enabled(opts.Subagents, false) {
		opts.observer = observe
		return e.RunAgentWithSubagents(ctx, sessionID, opts)
	}
	ctx, cancel := executionContext(ctx, opts)
	defer cancel()
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		return AgentResult{}, err
	}
	ctx, done := e.trackRun(ctx, sessionID)
	defer done()
	defer lock.Release()
	if err := ctx.Err(); err != nil {
		return AgentResult{}, err
	}
	var capacity runCapacity
	relation, err := e.reserveRunCapacity(ctx, sessionID, &capacity)
	if err != nil {
		return AgentResult{}, err
	}
	defer capacity.release()
	if opts, err = e.admitCognitionRun(ctx, sessionID, opts); err != nil {
		return AgentResult{}, err
	}
	preparing, committed := false, false
	defer func() {
		if !committed && err != nil && opts.admission != nil && opts.admission.FirstLaunch {
			err = e.settleFirstChildLaunch(ctx, opts.admission, preparing, err)
		}
	}()
	ctx = withFirstChildLaunch(ctx, opts.admission)
	if opts, err = e.constrainChild(ctx, relation, opts); err != nil {
		return AgentResult{}, err
	}
	_, lease, err := e.leaseWorkspace(ctx, sessionID)
	if err != nil {
		return AgentResult{}, err
	}
	defer lease.Release()
	if err := ctx.Err(); err != nil {
		return AgentResult{}, err
	}
	var after int64
	if observe != nil {
		after, err = e.store.NewestMessageSeq(ctx, sessionID)
		if err != nil {
			return AgentResult{}, err
		}
	}
	preparing = true
	run, err := e.prepareRun(ctx, sessionID, opts)
	if err != nil {
		return AgentResult{}, err
	}
	committed = true
	return run.executeObserved(ctx, after, observe)
}

func (run *preparedRun) executeObserved(ctx context.Context, after int64, observe func(context.Context, int64, <-chan Event) error) (_ AgentResult, err error) {
	if observe == nil {
		return run.execute(ctx)
	}
	// Cancellation can commit a final interrupted tool row. Give projection
	// its own bounded drain, still inside this run's ownership interval.
	events, unsubscribe := run.engine.events.subscribeSession(256, run.sessionID)
	readCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	doneReading := make(chan error, 1)
	go func() { doneReading <- observe(readCtx, after, events) }()
	defer func() {
		unsubscribe()
		timer := time.AfterFunc(5*time.Second, stop)
		readErr := <-doneReading
		timer.Stop()
		stop()
		if err == nil {
			err = readErr
		}
	}()
	result, err := run.execute(ctx)
	result.InitialUsage = run.info.Usage
	return result, err
}

// preparedRun is a Start whose pre-run writes are done: the loop only has to execute.
type preparedRun struct {
	engine    *Engine
	loop      agent.Loop
	external  *harnessTurn
	loopOpts  agent.Options
	sessionID string
	// info is the session as the Start transaction committed it: running, with the
	// new identity and the previous outcome cleared.
	info        SessionInfo
	title       *titleRequest
	hostStart   *hostRunStart
	finishOwned func()
	// delivery is the pending record the Start committed, nil without a delivery contract.
	delivery *DeliveryResult
	// runID identifies this Start's run; parentSessionID is the child's parent, "" for a thread.
	runID           string
	parentSessionID string
	admission       session.RunAdmission
	worktreeLaunch  *session.ChildLaunchContract
	// evalEnabled reports that this run could have opened execution kernels: its owner is closed on
	// an abnormal end or when the run is a child.
	evalEnabled bool
	// cognitionSource: the run's terminal status may be a cognition source (a top-level run that is not
	// maintenance), so its end triggers background maintenance when the Engine enabled it.
	cognitionSource bool
	// experienceTools: the run was offered the Experience tools (every run of a project with cognition
	// but the maintainer's, a child's included), so its end settles the uses, applications and
	// proposals they recorded. Left to the recovery pass of the next Engine open, a procedure a child
	// applied would stay unchecked, and a counterexample unrecorded, while the host keeps running.
	experienceTools bool
}

// execute runs under the caller's tracked lifetime, including preparation and owned cleanup.
func (r *preparedRun) execute(ctx context.Context) (AgentResult, error) {
	if r.external != nil {
		if r.finishOwned != nil {
			defer r.finishOwned()
		}
		result, err := r.executeHarness(ctx)
		return r.withOutcome(ctx, result, verify.Report{}, err)
	}
	ctx = withCognitionRun(ctx, r.admission.Enabled)
	result, err := func() (agent.Result, error) {
		defer r.engine.replies.begin(r.sessionID)()
		return r.loop.Run(ctx, r.sessionID, r.loopOpts)
	}()
	if r.parentSessionID != "" {
		s := result.Spend
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		spendErr := r.engine.store.RecordChildSpend(persistCtx, r.loopOpts.RecoveryOwner, session.ChildSpend{Requests: s.ModelRequests, Tools: s.ToolCalls, Tokens: s.KnownTokens + s.EstimatedTokens, Cost: s.KnownCostUSD + s.EstimatedCostUSD, Unpriced: s.UnknownCostRequests, UncertainUsage: s.UncertainUsageRequests})
		cancel()
		err = errors.Join(err, spendErr)
	}
	// Terminal observers also run after cancellation, under a separate bounded context.
	observeEnd := func(event LifecycleEvent) {
		hookCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = r.engine.DispatchExecutionHook(hookCtx, LifecycleRequest{Event: event, SessionID: r.parentSessionID, RunID: r.runID, Detail: map[string]any{"childSessionId": r.sessionID, "status": result.Status}})
	}
	if r.parentSessionID != "" {
		observeEnd(LifecycleBeforeSubagentEnd)
	}
	// A top-level run that waits at a gate, or an interactive Turn that completed without a workflow, keeps its
	// session's jobs for the next explicit Run. Every other ending cancels the run's jobs.
	keepSessionJobs := ctx.Err() == nil && r.parentSessionID == "" && (result.Status == agent.StatusWaitingGate ||
		(result.Status == agent.StatusCompleted && r.loopOpts.Interactive && result.Workflow == nil))
	if !keepSessionJobs {
		err = errors.Join(err, r.engine.endRunJobs(ctx, r.sessionID, r.loopOpts.RunID))
	}
	if r.engine.dapManager != nil {
		err = errors.Join(err, r.engine.dapManager.CloseRun(r.sessionID, r.loopOpts.RunID))
	}
	if r.finishOwned != nil {
		r.finishOwned()
	}
	// A kernel belongs to the run's owner. A completed top-level run keeps it for the next run of the
	// same session (its variables are the point of a persistent runtime); an interrupted, failed or
	// waiting run, and every child run, closes its owner's kernels here. CloseOwner is idempotent.
	var cleanupErr error
	if r.evalEnabled {
		switch {
		case r.parentSessionID != "":
			// A child's observer lease ends with its run; the parent's kernel stays intact.
			// Both teardown steps are reported, never swallowed.
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cleanupErr = errors.Join(r.engine.revokeEvalAgent(cleanupCtx, r.sessionID), r.engine.closeEvalOwner(r.sessionID))
			cancel()
		case result.Status != agent.StatusCompleted:
			cleanupErr = r.engine.closeEvalOwner(r.sessionID)
		}
	}
	if cleanupErr != nil {
		// A leaked worker is a safety failure: the run's outcome carries the cleanup error instead of
		// reporting a silent completion.
		err = errors.Join(err, fmt.Errorf("eval cleanup: %w", cleanupErr))
	}
	// Only a completed execution is verified; otherwise the result reports the pending record its
	// Start committed, so it never reads as "no contract". A run without a contract settles nothing.
	var delivery *DeliveryResult
	if r.delivery != nil {
		if result.Status == agent.StatusCompleted {
			delivery = r.engine.settleDelivery(ctx, r.loopOpts.RecoveryOwner)
		} else {
			recorded := *r.delivery
			delivery = &recorded
		}
	}
	if r.parentSessionID != "" {
		r.engine.runsMu.Lock()
		parent := r.engine.runs[r.parentSessionID]
		if parent != nil && parent.debug != nil {
			parent.debug.Observe(agent.DebugBoundary{Event: "AfterSubagentEnd", Agent: r.info.Agent, Failed: result.Status != agent.StatusCompleted})
		}
		r.engine.runsMu.Unlock()
		observeEnd(LifecycleAfterSubagentEnd)
	}
	var cognitionReport *CognitionCompletion
	if r.experienceTools {
		finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		report := r.engine.finalizeCognitiveRun(finalCtx, r.sessionID)
		cancel()
		if report.Extracted > 0 || report.Feedback > 0 || len(report.Errors) > 0 {
			cognitionReport = &report
			r.engine.events.publish("cognition.finalized", r.sessionID, map[string]any{"runId": r.runID, "extracted": report.Extracted, "feedback": report.Feedback, "errors": report.Errors})
		}
	}
	if r.cognitionSource {
		// Delivery can change the source version after the terminal status.
		// Start maintenance only after those writes have also committed.
		r.engine.triggerCognition()
	}
	if r.worktreeLaunch != nil && result.Status == agent.StatusInterrupted {
		// Sample only after owned jobs and hooks finish, before releasing the run and workspace.
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), inspectionTimeout)
		if digest, sampleErr := r.engine.childWorktreeDigest(persist, r.worktreeLaunch); sampleErr == nil {
			err = errors.Join(err, r.engine.store.RecordInterruptedWorktree(persist, r.loopOpts.RecoveryOwner, digest))
		}
		cancel()
	}
	if err == nil && result.Status == agent.StatusCompleted && r.title != nil {
		r.engine.startTitle(ctx, r.title)
	}
	return r.withOutcome(ctx, AgentResult{
		SessionID:   result.SessionID,
		Status:      result.Status,
		ExitKind:    result.ExitKind,
		Final:       result.Final,
		Usage:       result.Usage,
		WaitingGate: result.WaitingGate,
		Workflow:    result.Workflow,
		Spend:       result.Spend,
		Delivery:    delivery,
		Cognition:   cognitionReport,
	}, result.Report, err)
}

func (r *preparedRun) withOutcome(ctx context.Context, result AgentResult, report verify.Report, runErr error) (AgentResult, error) {
	outcome, err := r.engine.recordRunOutcome(ctx, r.loopOpts.RecoveryOwner, result.Status, report, result.Delivery, runErr == nil && ctx.Err() == nil, r.loop.Evidence)
	result.Outcome = outcome
	if err != nil {
		return result, errors.Join(runErr, fmt.Errorf("record run outcome: %w", err))
	}
	return result, runErr
}

// newRunID is a 128-bit random run identity in lower-case hex.
func newRunID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("run id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// prepareRun follows the short durable posture admission under the run lock:
//
//	admit posture → Reconcile → validate and build → atomic execution Start
//
// A failed preparation can leave a body-free agent.admission checkpoint, but no
// new transcript or session outcome. Only BeginRun commits agent.start and
// exposes the new Run as a cognitive source. The admission's random Run ID is
// already fixed before preparation can invoke a check or auto-effort judge.
func (e *Engine) prepareRun(ctx context.Context, sessionID string, opts AgentOptions) (prepared *preparedRun, err error) {
	if err := e.events.persistenceError(); err != nil {
		return nil, err
	}
	var launchBinding SessionRuntime
	if opts.announceExecutionLaunch {
		launchBinding, err = e.SessionRuntime(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		if launchBinding.Kind != RuntimeWorktree || launchBinding.Owner != sessionID {
			return nil, fmt.Errorf("%w: execution child %s has no owned worktree", ErrWorktreeMissing, sessionID)
		}
	}
	if opts.admission == nil {
		opts, err = e.admitCognitionRun(ctx, sessionID, opts)
		if err != nil {
			return nil, err
		}
		ctx = withFirstChildLaunch(ctx, opts.admission)
	}
	if _, err := e.store.Reconcile(ctx, sessionID); err != nil {
		return nil, err
	}
	row, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var goal *goalRunStart
	if opts.hostStart != nil {
		goal = opts.hostStart.goal
	}
	if goal != nil && row.RunEpoch == 0 {
		// A refused reservation is not a first Run. Only the first committed
		// Start receives the owner's input; continuations keep the retry contract.
		opts.Input = goal.objective
	}
	binding := row.Executor
	if binding.Harness != cmp.Or(opts.Harness, "lcx") {
		return nil, ErrHostIntentUnsupported
	}
	if binding.Harness != "lcx" {
		return e.prepareHarness(ctx, row, binding, opts)
	}
	if len(opts.HarnessSettings) != 0 || len(opts.HarnessPaths) != 0 || opts.ApproveHarness != nil {
		return nil, ErrHostIntentUnsupported
	}
	runID := opts.admission.RunID
	ctx = withCognitionRun(ctx, opts.admission.Enabled)
	debugControl, err := agent.NewDebugControl(runID, opts.Debug, func(snapshot agent.DebugSnapshot) {
		e.events.publish("debug.agent.state", sessionID, map[string]any{"runId": runID, "status": snapshot.State, "phase": snapshot.Boundary.Event, "step": snapshot.Boundary.Step, "toolCallId": snapshot.Boundary.ToolCallID, "name": snapshot.Boundary.Tool, "reason": snapshot.Reason})
		e.noteDebugState(sessionID, runID, snapshot)
	})
	if err != nil {
		return nil, err
	}
	// A pause is durable state, stored before it is shown: the Hub shows interrupted(paused) after a restart.
	debugControl.Persist = func(snapshot agent.DebugSnapshot) error {
		return e.persistDebugState(sessionID, runID, snapshot)
	}
	// The events the loop publishes carry no run id; the diagnostics bridge attaches this one so a
	// trace can group them by run (diagnostics.go).
	e.noteRunStarted(sessionID, runID)
	defer func() {
		if err != nil {
			e.events.forgetRun(sessionID, runID)
		}
	}()
	if err := protocol.ValidateImages(opts.Images); err != nil {
		return nil, err
	}
	if opts.Input != "" && strings.TrimSpace(opts.Input) == "" {
		return nil, errors.New("input must not be blank")
	}
	// A maintenance session runs only the maintainer, under the maintainer's authority: a host Start,
	// a resume or a wake-up of it is refused, and the maintainer runs on nothing else.
	purpose, err := e.store.SessionPurpose(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	maintenance := purpose == session.PurposeMaintenance
	if maintenance != opts.maintenance {
		return nil, errors.New("a maintenance session runs only as cognitive maintenance, and maintenance only on one")
	}
	cognitionOn := opts.admission.Enabled
	delegation, err := normalizeDelegation(opts.Delegation)
	if err != nil {
		return nil, err
	}
	policy := opts.Policy
	if policy == "" {
		policy = toolset.PolicyReadOnly
	}
	originalGrant := agent.AgentGrant{Policy: policy, Delegation: delegation}
	var intent *HostIntentLimits
	if opts.hostStart != nil {
		intent = opts.hostStart.limits
	}
	if intent != nil {
		originalGrant = intent.requested
		policy = agent.CapPolicy(policy, intent.PolicyCeiling)
		delegation = agent.CapDelegation(delegation, intent.DelegationCeiling)
	}
	child := opts.parentSessionID != ""
	defaultAgent, parentAgent := config.AgentDefault, ""
	if child {
		// A child of unknown kind gets the read-only explore agent: the least authority.
		defaultAgent = cmp.Or(opts.childAgent, config.AgentExplore)
		// The parent's agent only supplies a list to inherit; without a parent row the child falls
		// back through failover.
		parent, err := e.store.Get(ctx, opts.parentSessionID)
		if err != nil && !errors.Is(err, session.ErrNotFound) {
			return nil, err
		}
		parentAgent = parent.AgentID
	}
	cfg, err := e.runConfig(opts.Source)
	if err != nil {
		return nil, err
	}
	effective := cfg.Effective()
	opts.ToolDenylist, err = e.toolDenylist(ctx, opts.ToolDenylist, effective.DisabledTools)
	if err != nil {
		return nil, err
	}
	if !config.Enabled(opts.Subagents, config.Enabled(effective.Features.Subagents, true)) {
		opts.subagents, opts.tasks = nil, nil
		delegation = agent.DelegationNone
	}
	// Explicitly selecting a profile starts its own route, not the previous
	// profile's pinned model. A child keeps its verified launch pin.
	stored := config.ModelRef(row.ModelRef)
	if opts.Source != "" && !child {
		stored = ""
	}
	plan, err := resolveModelPlan(cfg, startRequest{
		model: opts.ModelRef, storedModel: stored, effort: opts.Effort,
		manual: opts.ManualModel, tier: opts.ServiceTier,
		agent: strings.TrimSpace(opts.Agent), storedAgent: row.AgentID, defaultAgent: defaultAgent, child: child, parentAgent: parentAgent,
		grant: agent.AgentGrant{Policy: policy, Delegation: delegation},
	})
	if err != nil {
		return nil, err
	}
	if err := e.verifyFirstLaunch(ctx, sessionID, cfg, plan, &opts); err != nil {
		return nil, err
	}
	resumingWorktree := opts.worktreeLaunch != nil && opts.recovery != nil && opts.recovery.Action == ChildResume
	if resumingWorktree {
		measured, err := e.childWorktreeDigest(ctx, opts.worktreeLaunch)
		if err != nil {
			return nil, err
		}
		if err := e.store.CheckChildWorktree(ctx, *opts.recovery, measured); err != nil {
			return nil, err
		}
	}
	if err := plan.bindClients(e.providerFactory); err != nil {
		return nil, err
	}
	if err := intent.constrainModel(plan, &opts); err != nil {
		return nil, err
	}
	// The agent's ceilings only narrow what the host granted (ADR-0009).
	policy, delegation = plan.grant.Policy, plan.grant.Delegation
	state, err := agentStore{store: e.store}.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if child {
		// A child's authority is at most its parent's grant, and no child delegates further (I10).
		delegation = agent.DelegationNone
	}
	if delegation == agent.DelegationIsolated && opts.tasks == nil {
		return nil, errors.New("delegation isolated needs RunSupervisor.Start to manage child execution")
	}
	agentWorkspace, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	ev, err := e.sessionEvaluator(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	checks := runChecks{engine: e, ev: ev, specs: plan.checks, store: e.store, sessionID: sessionID}
	reviewEnabled := opts.Review != nil && opts.Review.Enabled
	firstRequestErr := verificationAdmissionError(opts.Verification, reviewEnabled, plan.checks)
	// The seeds are validated here, before anything is written; the task results of the parent's
	// execution children are read here and commit with their cursor in the Start transaction. The
	// thread's constraints are decided here too, by the checks bound to them, in the session's workspace
	// (plan T4-S3): that runs commands, so only once the seeds were accepted, and the decisions commit
	// with the Start's Task State version. A pass of those checks counts for the rest of this run.
	var workUnits, notebookIndex bool
	var autoState *taskstate.State
	taskState, results, pendingDelivery, err := e.startTaskState(ctx, sessionID, runID, opts, func(ctx context.Context, state *taskstate.State) error {
		workUnits = state.Workflow != nil || state.WorkUnits != nil
		notebookIndex = notebookIndexAllowed(effective.Features.Notebooks, opts.ToolAllowlist, opts.ToolDenylist, state.Workflow)
		if opts.hostStart != nil {
			return nil // bound checks run only under the admitted owner
		}
		if workUnits {
			autoState = state
		}
		return e.decideConstraints(ctx, runID, state, checks)
	})
	if err != nil {
		return nil, err
	}
	var mcpRegistry, clientMCP *mcp.Registry
	if !opts.disableMCP && !child && !maintenance {
		mcpRegistry = e.mcpRegistry
		clientMCP = mcp.ClientRegistry(ctx, e.workspace, sessionID)
		if clientMCP != nil {
			clientMCP.SetExecution(e.executionLimits)
		}
	}
	// Execution tasks and read-only subagents are never interactive (ADR-0006 D3): a child run works its
	// goal to the completion gate whatever its options say.
	interactive := opts.Interactive && !child
	authority := policyAuthority(policy)
	approve := opts.ApproveExec
	// An approval can narrow a root's full authority to individual commands.
	// It cannot raise a configured agent, inherited child or host policy cap.
	if !interactive || opts.Policy != toolset.PolicyWorkspace || policy != toolset.PolicyWorkspace || intent != nil || maintenance {
		approve = nil
	} else if profile, ok := effective.Agent(plan.agentID); !ok || profile.Policy != config.PolicyFull {
		approve = nil
	}
	if approve != nil {
		authority = "Workspace edits are allowed. Commands require the user's approval. If denied, continue without that action."
	}
	systemPrompt := opts.SystemPrompt
	if systemPrompt == "" {
		systemPrompt = agent.SystemPrompt(interactive, authority)
	}
	// The system prefix is assembled once, from this Start's configuration: the base prompt, the
	// instruction files (project ones only in a trusted workspace), the skills catalog and the
	// agent's instructions (ADR-0013). Engine.EffectivePrompt reports the same layers for the same
	// inputs. It comes before the toolset because read_skill serves exactly the skills it lists.
	execution := effective.Execution
	budget := runBudget(plan.resolved.Profile, execution.Budget, opts.Budget)
	var prompt assembledPrompt
	if e.botHome != nil {
		budget, err = e.botBudget(ctx, sessionID, &opts, budget)
		if err != nil {
			return nil, err
		}
		prompt, err = e.botPrompt(ctx, opts.ToolAllowlist)
		if err != nil {
			return nil, err
		}
	} else {
		prompt = assemblePrompt(promptInput{
			workspace: e.workspace, globalDir: plan.globalDir, trusted: plan.trusted,
			base:              systemPrompt,
			agentID:           plan.agentID,
			agentSource:       plan.agentSource,
			agentInstructions: plan.instructions,
			skills:            e.skillRegistry.WithConfig(effective.Skills),
		})
	}
	// Pin eligible cold definitions before assembly. Another session can
	// populate a catalog between assembly and admitted Host discovery.
	// Re-enumerating only missing catalogs then would lose that binding.
	var cold []mcp.Discovery
	if firstRequestErr == nil {
		cold = e.planMCPCatalogs(mcpRegistry, clientMCP, agentWorkspace, opts.ToolAllowlist, opts.ToolDenylist)
	}
	life := ctx
	if opts.hostStart != nil {
		// StartHostRun cancels preparation when it returns, not the admitted run.
		life = opts.hostStart.owner
	} else {
		discoverMCPCatalogs(ctx, agentWorkspace, cold)
	}
	tools, err := e.assembleTools(ctx, toolPlan{
		life:        life,
		workUnits:   workUnits,
		approveExec: approve,
		cfg:         cfg, workspace: agentWorkspace, sessionID: sessionID, runID: runID, parentID: opts.parentSessionID,
		policy: policy, trusted: plan.trusted, cognition: &cognitionOn, maintenance: maintenance,
		subagents: opts.subagents, tasks: opts.tasks != nil, spawnAgents: plan.spawnAgents,
		allow: opts.ToolAllowlist, deny: opts.ToolDenylist, skills: newSkillReader(prompt.Skills.Eligible),
		eval: opts.EvalEnabled, registry: mcpRegistry, clientMCP: clientMCP, ev: ev,
	})
	if err != nil {
		return nil, err
	}
	var discoverTools func(context.Context)
	if opts.hostStart != nil && len(cold) != 0 {
		discoverTools = func(ctx context.Context) {
			discoverMCPCatalogs(ctx, agentWorkspace, cold)
			tools.AddDiscoveredMCPTools(cold)
		}
	}
	// A child never executes inside the parent's kernel: a kernel is one actor's
	// authority domain, so the child gets its own kernel (its own session
	// identity) and the two sides exchange artifacts. The parent's kernel is
	// shared read-only, which is what authorizes the child to import the parent's
	// results and artifacts as explicit, bounded, digest-checked copies.
	if opts.parentSessionID != "" && opts.EvalEnabled && opts.sharedEvalSession != "" {
		grant := evalapi.Grant{AgentID: sessionID, Role: evalapi.RoleObserver,
			ExpiresAt: time.Now().Add(opts.sharedEvalLease)}
		if err := e.GrantEvalSession(ctx, opts.parentSessionID, opts.sharedEvalSession, grant); err != nil {
			return nil, err
		}
		// A Start that fails after the grant never reaches the run that ends it, so the grant is
		// revoked here instead of surviving until its lease expires. A successful Start keeps it for
		// the child's run, which revokes it on exit (preparedRun.execute).
		defer func() {
			if err == nil {
				return
			}
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if revokeErr := e.revokeEvalAgent(cleanupCtx, sessionID); revokeErr != nil {
				err = errors.Join(err, fmt.Errorf("eval grant cleanup: %w", revokeErr))
			}
		}()
	}
	// Side-effect tools are snapshotted where they act: the run's workspace, the worktree of a session
	// that owns one (plan T1-S4).
	snapshots, err := repository.New(agentWorkspace)
	if err != nil {
		return nil, err
	}
	var inspection *repository.Service
	if child {
		inspection = snapshots.WithInspectionStateDir(e.repoDir)
	}
	// A revocation that reached the session is projected here, under the run lock and before anything
	// is admitted for this Start (the auto judge included): the run withholds the rows that carry
	// revoked content, or the Start is refused when the thread cannot be projected.
	withheld, err := e.projectRun(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// Auto effort is resolved once per Start, under the run lock and before the Start transaction:
	// the previous request and last reply are in the transcript, and a cancelled judge call leaves
	// no new row or running session behind.
	effortDefault, effortOverride, effortCeiling := plan.effort, opts.Effort, config.Effort("")
	var autoSource string
	decisions := []agent.Decision{plan.agentDecision, plan.decision}
	var candidateEfforts map[config.ModelRef]agent.CandidateEffort
	if opts.Effort == "" {
		candidateEfforts = make(map[config.ModelRef]agent.CandidateEffort, len(plan.effortFor))
		for ref, e := range plan.effortFor {
			candidateEfforts[ref] = agent.CandidateEffort{Default: e}
		}
	}
	if ceiling := opts.proposalBudgetCeiling; ceiling != nil {
		budget = intersectProposalBudget(budget, *ceiling)
	}
	budget = intent.constrainBudget(plan.resolved.Profile, budget)
	// The sender suppresses unpriced tiers under a hard ceiling. Refuse a
	// conflicting explicit Host request rather than silently changing its intent.
	if intent != nil && opts.ServiceTier == "priority" && budget.CostLimitUSD > 0 {
		return nil, ErrHostIntentUnsupported
	}
	verificationWanted := verificationVerifierWanted(opts.Verification, reviewEnabled)
	toolGrant := func() agent.StepToolsInput {
		return agent.StepToolsInput{
			Context:   agent.ToolContext(plan.models, plan.session, plan.failover),
			Allowlist: protocol.CanonicalToolNames(opts.ToolAllowlist), Denylist: opts.ToolDenylist, Interactive: interactive,
			Delegation: delegation, Tasks: opts.tasks != nil, TaskAgents: plan.taskAgents,
			Claims: verificationWanted || reviewEnabled,
		}
	}
	needsAuto := firstRequestErr == nil && plan.needsAuto(opts.Effort)
	// Ordinary Starts classify before BeginRun; host Starts classify in BeforeFirstRequest,
	// after the loop checks the same grant. Let the loop persist the actual exit in both cases.
	if needsAuto && autoState != nil {
		wf, err := autoState.RestoreWorkflow()
		if err != nil {
			return nil, err
		}
		grant := toolGrant()
		needsAuto = (wf == nil || wf.Status != "waiting_gate") &&
			(autoState.WorkUnits == nil || !grant.WorkUnitsBlocked(tools, autoState.WorkUnits, wf))
		// A host's catalog is incomplete until Loop.Run has passed the human
		// gate and run DiscoverTools. Never latch a refusal from that preview.
		if needsAuto && discoverTools == nil && wf != nil && !wf.CanFinish() {
			_, _, firstRequestErr = grant.ForAction(tools, wf)
			needsAuto = firstRequestErr == nil
		}
	}
	// A new image-only turn must not reuse the previous auto decision. The
	// text-only classifier receives a label, never the underlying attachment.
	judgeInput := opts.Input
	if judgeInput == "" && len(opts.Images) > 0 {
		judgeInput = imageOnlyLabel
	}
	var turn autoTurn
	if needsAuto && opts.hostStart != nil {
		turn, err = e.readAutoTurn(ctx, sessionID, judgeInput)
		if err != nil {
			return nil, err
		}
	}
	resolveAuto := func(ctx context.Context) error {
		if !needsAuto {
			return nil
		}
		var auto autoResolution
		var err error
		if opts.hostStart != nil {
			cappedOutput := intent != nil && intent.MaxTokens > 0
			auto, err = e.resolveAutoTurn(ctx, sessionID, runID, turn, plan.auto, budget, cappedOutput || row.Retry != nil && row.Retry.Pending)
		} else {
			auto, err = e.resolveAutoEffort(ctx, sessionID, runID, judgeInput, plan.auto, budget, row.Retry != nil && row.Retry.Pending)
		}
		if err != nil {
			return err
		}
		decisions = append(decisions, auto.decision)
		_, autoSource, _ = agent.AutoDecisionLevel(auto.decision)
		if opts.Effort == config.EffortAuto {
			effortOverride, effortDefault, effortCeiling, candidateEfforts = "", auto.level, auto.ceiling, nil
		}
		if effortDefault == config.EffortAuto {
			effortDefault, effortCeiling = auto.level, auto.ceiling
		}
		for ref, c := range candidateEfforts {
			if c.Default == config.EffortAuto {
				candidateEfforts[ref] = agent.CandidateEffort{Default: auto.level, AutoCeiling: auto.ceiling}
			}
		}
		return nil
	}
	if opts.hostStart == nil {
		if err := resolveAuto(ctx); err != nil {
			return nil, err
		}
	}
	if text := plan.instructions; strings.TrimSpace(text) != "" {
		decisions = append(decisions, instructionsDecision(text))
	}
	loopOpts := agent.Options{
		Compaction:              effective.Compaction,
		OnDelta:                 e.replies.observer(sessionID, config.Enabled(effective.Features.ReasoningStream, true), opts.OnDelta),
		PersistThoughts:         interactive && config.Enabled(effective.Reasoning.Persist, true),
		MaxSteps:                opts.MaxSteps,
		MaxToolCallsPerStep:     opts.MaxToolCallsPerStep,
		RecordExperienceActions: cognitionOn && !maintenance,
		ToolAllowlist:           opts.ToolAllowlist,
		ToolDenylist:            opts.ToolDenylist,
		SystemPrompt:            systemPrompt,
		Instructions:            plan.instructions,
		MaxTokens:               opts.MaxTokens,
		Temperature:             opts.Temperature,
		Session:                 plan.session,
		Failover:                plan.failover,
		EffortDefault:           effortDefault,
		Effort:                  effortOverride,
		EffortAutoCeiling:       effortCeiling,
		EffortAutoSource:        autoSource,
		ChildEffort:             opts.childEffort,
		RestoredEffort:          opts.restoredEffort,
		DelegatedEffort:         opts.delegatedEffortInputs(),
		CandidateEfforts:        candidateEfforts,
		Decisions:               decisions,
		Interactive:             interactive,
		Delegation:              delegation,
		DelegatedSource:         effective.ActiveSource,
		TaskAgents:              plan.taskAgents,
		RunID:                   runID,
		WorkerRoot:              cmp.Or(opts.parentSessionID, sessionID),
		Withheld:                withheld,
		DeadlineReserve:         time.Duration(opts.DeadlineReserveSeconds) * time.Second,
	}
	if loopOpts.DelegatedEffort.Max == "" || loopOpts.DelegatedEffort.Max.IsLevel() {
		loopOpts.DelegatedEffort.Max = config.MinEffort(loopOpts.DelegatedEffort.Max, plan.subagentMax)
	}
	if opts.Deadline != nil {
		loopOpts.Deadline = *opts.Deadline
	}
	// The session model's execution profile supplies the run-level defaults its runs start with: a step or
	// per-step cap when the host set none, and its default run budget. Candidate presentation lives on each
	// agent.Model independently so failover never pollutes another candidate's presentation (ADR-0024 §5).
	if profile := plan.resolved.Profile; profile != nil {
		if loopOpts.MaxSteps == 0 && profile.MaxSteps > 0 {
			loopOpts.MaxSteps = profile.MaxSteps
		}
		if loopOpts.MaxToolCallsPerStep == 0 && profile.MaxToolCallsPerStep > 0 {
			loopOpts.MaxToolCallsPerStep = profile.MaxToolCallsPerStep
		}
	}
	loopOpts.Budget = budget
	if intent != nil {
		opts.hostStart.admission.Effective = intent.effective(plan, opts, &loopOpts, originalGrant)
	}
	var retry config.Retry
	if global := execution.Retry; global != nil {
		retry = *global
	}
	if opts.Retry != nil {
		retry = retry.Over(*opts.Retry)
	}
	loopOpts.Recovery = agent.RecoveryFrom(retry)
	if opts.Verification != nil {
		loopOpts.Verification = agent.VerificationOptions{
			RequireSemantic:    opts.Verification.RequireSemantic,
			RequireIndependent: opts.Verification.RequireIndependent,
			MaxRepairs:         opts.Verification.MaxRepairs,
			Review:             reviewEnabled,
		}
	} else if reviewEnabled {
		loopOpts.Verification = agent.VerificationOptions{Review: true}
	}

	loopOpts.SystemLayers = systemLayers(prompt.Layers)
	if prompt.SkillsErr != nil {
		e.events.publish("skills.error", sessionID, map[string]any{"error": prompt.SkillsErr.Error()})
	} else if len(prompt.Skills.Eligible) > 0 || len(prompt.Skills.Withheld) > 0 {
		data := map[string]any{"skills": snapshottedSkillIDs(prompt.Skills.Eligible)}
		if len(prompt.Skills.Withheld) > 0 {
			// A project skill is repository content: it is read only in a trusted workspace (ADR-0013).
			data["excluded"] = skillIDs(prompt.Skills.Withheld)
			data["reason"] = "untrusted workspace"
		}
		e.events.publish("skills.loaded", sessionID, data)
	}
	if opts.parentSessionID != "" {
		pre, hookErr := e.DispatchExecutionHook(ctx, LifecycleRequest{Event: LifecycleBeforeSubagentStart, SessionID: opts.parentSessionID, RunID: runID, Detail: map[string]any{"childSessionId": sessionID}})
		if hookErr != nil {
			return nil, hookErr
		}
		if pre.Denied() {
			return nil, fmt.Errorf("%w: %s", errChildLaunchHookDenied, pre.FeedbackText())
		}
	}

	// A top-level Start inherits the project's cognition as one bounded index row of locators, after a
	// bounded revalidation in this session's scope (runtime/knowledge.go). It never holds a claim's
	// text. Cognition that cannot be read is reported and left out: the run starts without it.
	var knowledgeNotice *protocol.Message
	var knowledgeSources []string
	inheritKnowledge := cognitionOn && !maintenance && opts.parentSessionID == ""
	if inheritKnowledge && opts.hostStart == nil {
		notice, sources, ok, err := e.knowledgeIndexRow(ctx, sessionID, runID, agentWorkspace, row.Goal+" "+opts.Input, checks)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			e.events.publish("cognition.inheritance.failed", sessionID, map[string]any{"runId": runID, "error": err.Error()})
		case ok:
			knowledgeNotice = &notice
			knowledgeSources = sources
		}
	}
	// Execution Start atomically binds the admission, Input, identity and Task
	// State to the running transition. The earlier body-free admission alone is
	// never a started/source Run.
	start := session.RunStart{RunID: runID, Admission: opts.admission, Provider: &plan.resolved.ProviderID, Model: &plan.resolved.ModelID, TaskState: taskState, Results: results}
	if opts.hostStart != nil {
		start.CommitGuard = opts.hostStart.commit
		start.HostReceipt = opts.hostStart.durableReceipt
		start.BotTurn = opts.hostStart.botTurn
		if start.BotTurn != nil {
			start.BotRequestLimit, start.BotToolLimit = budget.MaxModelRequests, budget.MaxToolCalls
			start.BotDeadline = loopOpts.Deadline
		}
	}
	if goal != nil {
		start.GoalLease = &goal.lease
		start.Notices = append(start.Notices, goal.notice)
	}
	start.TaskLeaseTransfer = opts.handoffLeases
	start.Recovery = opts.recovery
	if opts.resumeToolCeiling != nil {
		// Compare the verified ceiling against the registry actually bound to
		// this Run. A workflow's per-step filter is not a revocation of a tool.
		specs := agent.StepSpecs(tools, toolGrant())
		start.DescribeRecoveryTools(opts.resumeToolCeiling, withExtensionMethods(specs, tools))
	}
	retryLimit := loopOpts.Recovery.MaxRetries
	start.RetryLimit = &retryLimit
	// The working notebooks of the session (ADR-0020) become one short index row in this Start: their
	// titles, versions and sections, never a body. A session without notebooks gets no row.
	if effective.Features.Notebooks != "off" && notebookIndex {
		if infos, err := e.store.ListNotebooks(ctx, sessionID); err != nil {
			return nil, err
		} else if row, ok := notebookIndexRow(infos, effective.Features.Notebooks == "auto"); ok {
			start.Notices = append(start.Notices, row)
		}
	}
	if open, err := e.store.ListJobs(ctx, session.JobFilter{SessionID: sessionID, States: jobsIndexStates, Limit: maxJobsIndexEntries + 1}); err != nil {
		return nil, err
	} else if row, ok := jobsIndexRow(open); ok {
		start.Notices = append(start.Notices, row)
	}
	if knowledgeNotice != nil {
		start.Notices = append(start.Notices, *knowledgeNotice)
		start.NoticeSources = knowledgeSources
	}
	if agent.WritesModelRef(plan.rule) {
		ref := string(plan.session)
		start.ModelRef = &ref
	}
	if agent.WritesAgent(plan.agentRule) {
		start.AgentID = &plan.agentID
	}
	if opts.Input != "" || len(opts.Images) > 0 {
		start.Input = &protocol.Message{Role: "user", Content: opts.Input, Images: opts.Images}
	}
	if !child && !maintenance && config.Enabled(effective.Compaction.Enabled, true) && len(withheld) == 0 {
		loopOpts.Summarize = e.summarizer(cfg, effective, sessionID, runID, budget)
	}
	loopOpts.Resumed = state.Status == "interrupted"
	if testHookBeforeBeginRun != nil {
		testHookBeforeBeginRun()
	}
	if opts.worktreeLaunch != nil {
		// Incomplete first-start evidence must not block an ordinary launch, but
		// can never be used to silently admit a later Resume.
		start.WorktreeDigest, err = e.childWorktreeDigest(ctx, opts.worktreeLaunch)
		if err != nil && resumingWorktree {
			return nil, err
		}
	}
	committed, seqs, err := e.store.BeginRun(ctx, sessionID, start)
	if err != nil {
		if opts.admission.FirstLaunch {
			err = firstChildRunError(err)
		}
		return nil, err
	}
	if opts.hostStart != nil {
		ctx = withCognitionRun(opts.hostStart.owner, cognitionOn)
	}
	if opts.announceExecutionLaunch && committed.RunEpoch == 1 {
		e.announceSession(ctx, sessionID, committed.Goal)
		e.announceWorktree(sessionID, launchBinding)
	}
	loopOpts.RecoveryState = committed.Retry
	loopOpts.RecoveryOwner = session.RunOwner{SessionID: sessionID, RunID: start.RunID, Epoch: committed.RunEpoch}
	noticeEnd := len(seqs)
	if committed.StartRecoveryNotice {
		noticeEnd--
	}
	if committed.StartDecisionNotice {
		noticeEnd--
	}
	noticeFrom := noticeEnd - len(start.Notices)
	for i, seq := range seqs {
		switch {
		case i < len(results):
			e.events.publish("session.message", sessionID, map[string]any{"seq": seq, "role": "user", "origin": results[i].Origin})
		case i >= noticeEnd:
			e.events.publish("session.message", sessionID, map[string]any{"seq": seq, "role": "user", "origin": protocol.OriginRuntimeNotice})
		case i >= noticeFrom:
			e.events.publish("session.message", sessionID, map[string]any{"seq": seq, "role": "user", "origin": start.Notices[i-noticeFrom].Origin})
		case start.Input != nil:
			e.events.publish("session.message", sessionID, map[string]any{"seq": seq, "role": "user"})
		default:
			e.events.publish("session.message", sessionID, map[string]any{"seq": seq, "role": "user", "origin": protocol.OriginResume})
		}
	}
	if len(results) > 0 {
		e.events.publish("task.delivered", sessionID, map[string]any{"count": len(results)})
	}

	var verifier verify.Verifier
	if verificationWanted {
		verifier = checks
	}
	var reviewer verify.Reviewer
	if reviewEnabled {
		// The reviewer runs over the real provider path, metered like any request. It is built only
		// when the host explicitly enabled it for this run.
		reviewer = providerReviewer{engine: e, sessionID: sessionID, runID: runID, model: opts.Review.Model}
	}
	e.runsMu.Lock()
	tracked := e.runs[sessionID]
	if tracked != nil {
		tracked.debug = debugControl
		if !hasModelLimit(budget) && !child && !maintenance && execution.Watchdog != nil && config.Enabled(execution.Watchdog.Enabled, false) {
			tracked.watchdogRun = runID
		}
	}
	e.runsMu.Unlock()
	if tracked == nil {
		return nil, errors.New("agent run lifetime is unavailable")
	}
	if opts.parentSessionID != "" {
		_, _ = e.DispatchExecutionHook(ctx, LifecycleRequest{Event: LifecycleAfterSubagentStart, SessionID: opts.parentSessionID, RunID: runID, Detail: map[string]any{"childSessionId": sessionID}})
	}
	var title *titleRequest
	// Title work starts only on completion. A cancelled first attempt used
	// its epoch but not its chance to label the conversation. The source and
	// final write both require the original unfenced, still-untitled session.
	if interactive && !maintenance && (committed.RunEpoch == 1 || row.Status == agent.StatusInterrupted || row.Status == agent.StatusFailed) && config.Enabled(effective.Title.Enabled, true) {
		title = newTitleRequest(cfg, effective, committed, budget, opts.TitleFromGoal, opts.OnTitle)
	}
	var light agent.LightReader
	if config.Enabled(opts.MoveLight, config.Enabled(effective.Features.MoveLight, false)) {
		light = e.moveLight
	}
	loopStore := agentStore{store: e.store, owner: loopOpts.RecoveryOwner}
	if e.botHome != nil {
		// Use the daemon authority, never the transport-linked Start guard:
		// a successful Start outlives its original request.
		loopStore.requestGuard = opts.hostStart.guard
		loopStore.goalLease = start.GoalLease
		loopStore.botTurn = start.BotTurn
	}
	prepared = &preparedRun{
		engine:          e,
		title:           title,
		sessionID:       sessionID,
		info:            sessionInfo(committed),
		hostStart:       opts.hostStart,
		delivery:        pendingDelivery,
		loopOpts:        loopOpts,
		runID:           runID,
		admission:       *opts.admission,
		parentSessionID: opts.parentSessionID,
		worktreeLaunch:  opts.worktreeLaunch,
		cognitionSource: cognitionOn && opts.parentSessionID == "" && !maintenance,
		experienceTools: cognitionOn && !maintenance,
		evalEnabled:     opts.EvalEnabled,
		loop: agent.Loop{
			Models: plan.models,
			Prepare: hostPreparation(opts.hostStart, func(ctx context.Context, loopOpts *agent.Options) error {
				return e.prepareAdmittedHost(ctx, loopOpts.RecoveryOwner, row.Goal+" "+opts.Input, agentWorkspace, checks, inheritKnowledge)
			}),
			FirstRequestErr: firstRequestErr,
			DiscoverTools:   discoverTools,
			BeforeFirstRequest: hostPreparation(opts.hostStart, func(ctx context.Context, loopOpts *agent.Options) error {
				if err := resolveAuto(ctx); err != nil {
					return err
				}
				loopOpts.Effort, loopOpts.EffortDefault = effortOverride, effortDefault
				loopOpts.EffortAutoCeiling, loopOpts.EffortAutoSource = effortCeiling, autoSource
				loopOpts.CandidateEfforts, loopOpts.Decisions = candidateEfforts, decisions
				return ctx.Err()
			}),
			Health:              e.health,
			Store:               loopStore,
			Tools:               tools,
			Snapshots:           snapshots,
			InspectionSnapshots: inspection,
			Jobs:                e.jobGate(),
			Evidence:            e.runEvidence(sessionID, checks),
			ObserveValidity:     e.observeValidity,
			MoveLight:           light,
			Checks:              checks,
			Tasks:               taskStarterFor(delegation, opts.tasks),
			Cite:                citeIn(agentWorkspace),
			Hooks:               e.hookRegistryForRun(),
			Verifier:            verifier,
			Reviewer:            reviewer,
			ReviewEvidence:      e.reviewEvidence,
			DebugBoundary: func(ctx context.Context, point agent.DebugBoundary) error {
				point.Agent = plan.agentID
				// A worker renews its Task Lease claims at the model step boundary while its run context is
				// still live: retryable/failed calls under a live context keep renewing the worker's claims,
				// whereas a cancelled run (including stopForHandoff) never renews or mutates its lease tuple.
				if point.Event == "AfterModelCall" {
					e.renewHeldLeasesIfLive(ctx, sessionID)
				}
				err := debugControl.Boundary(ctx, point, func() error { return e.runtimeEventAccess(ctx, sessionID) })
				if errors.Is(err, agent.ErrDebugPersistence) {
					e.events.publish("hub.state.error", sessionID, map[string]any{"phase": "pause", "runId": runID, "error": "pause persistence failed"})
				}
				return err
			},
			Emit: func(event agent.Event) {
				e.events.publish(event.Type, event.SessionID, event.Data)
				_ = e.store.Journal(context.Background(), event.Type, map[string]any{
					"sessionId": event.SessionID,
					"data":      event.Data,
				})
				if opts.parentSessionID != "" {
					data := subagentEventData(event.Type, event.SessionID, event.Data)
					e.events.publish("subagent.event", opts.parentSessionID, data)
					_ = e.store.Journal(context.Background(), "subagent.event", map[string]any{
						"sessionId": opts.parentSessionID,
						"data":      data,
					})
				}
			},
		},
	}
	if e.botHome != nil {
		// There is no project evidence, file history, hook or check authority
		// in a private conversation. These readers may themselves invoke Git.
		loop := &prepared.loop
		loop.Snapshots, loop.Evidence, loop.ObserveValidity = nil, nil, nil
		loop.Checks, loop.Cite, loop.ReviewEvidence, loop.Hooks = nil, nil, nil, nil
		loop.Tools = privateTools(tools, e.store, opts, start.GoalLease)
	}
	return prepared, nil
}

// policyAuthority states what a run under policy may do, for the default system prompt. toolset.New has
// already rejected any other policy.
func policyAuthority(policy string) string {
	switch policy {
	case toolset.PolicyFull:
		return "Full policy permits workspace changes and command execution, subject to the tools offered and applicable approvals."
	case toolset.PolicyWorkspace:
		return "Workspace policy permits workspace changes; it does not grant shell execution."
	default:
		return "This run is read-only: it can read and search the workspace and plan changes, but cannot change project files or run commands. Describe a needed change instead of making it. Permitted session-state updates do not grant workspace writes."
	}
}

// WorkflowSummary returns the summary of the workflow in the session's newest Task State, nil when it
// has none.
func (e *Engine) WorkflowSummary(ctx context.Context, sessionID string) (any, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	state, err := e.loadTaskState(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	wf, err := state.RestoreWorkflow()
	if err != nil || wf == nil {
		return nil, err
	}
	return wf.Summary(), nil
}

// ApproveWorkflowGate approves a human gate of the session's workflow. It takes the session's run lock
// and returns ErrRunHeld while a run holds it. It writes the next Task State version (reason user) only:
// the session's status stays (waiting_gate) and the host continues with a Start.
//
// The legacy approval decides the gate as it is; a host approval that must refuse a stale view uses
// PrepareWorkflowGateApproval with WorkflowGatePreconditions instead.
func (e *Engine) ApproveWorkflowGate(ctx context.Context, sessionID, gateID, actor string) (any, error) {
	commit, err := e.PrepareWorkflowGateApproval(ctx, WorkflowGateApproval{SessionID: sessionID, GateID: gateID, Actor: actor})
	if err != nil {
		return nil, err
	}
	defer commit.Abort()
	if _, err := commit.Commit(ctx); err != nil {
		return nil, err
	}
	commit.After(ctx)
	return commit.Summary(), nil
}

func rawMessagePtr(value []byte) *json.RawMessage {
	raw := json.RawMessage(append([]byte(nil), value...))
	return &raw
}

type agentStore struct {
	store        *session.Store
	requestGuard func(context.Context, func() error) error
	goalLease    *session.GoalLease
	botTurn      *session.BotTurn
	// owner fences this store's writes to one Run. The zero owner matches no session, so an unbound store
	// refuses every fenced write.
	owner session.RunOwner
}

func (s agentStore) Get(ctx context.Context, id string) (agent.SessionState, error) {
	value, err := s.store.Get(ctx, id)
	if err != nil {
		return agent.SessionState{}, err
	}
	usage := protocol.Usage{}
	if len(value.Usage) > 0 {
		if err := json.Unmarshal(value.Usage, &usage); err != nil {
			return agent.SessionState{}, fmt.Errorf("decode cumulative usage: %w", err)
		}
	}
	final := ""
	if value.Final != nil {
		final = *value.Final
	}
	return agent.SessionState{ID: value.ID, Goal: value.Goal, Status: value.Status, Final: final, Usage: usage}, nil
}

func (s agentStore) Transcript(ctx context.Context, id string, fromSeq int64, fn func(int64, protocol.Message) error) error {
	return s.store.EachMessageFrom(ctx, id, fromSeq, func(item session.Message) error {
		var message protocol.Message
		if err := json.Unmarshal(item.JSON, &message); err != nil {
			return err
		}
		if message.Role == "" {
			message.Role = item.Role
		}
		return fn(item.Seq, message)
	})
}

func (s agentStore) AppendMessage(ctx context.Context, id string, message protocol.Message, change *agent.TaskStateChange) (int64, int64, error) {
	write, err := agentTaskStateChange(change)
	if err != nil {
		return 0, 0, err
	}
	return s.store.AppendMessageTaskState(ctx, id, message.Role, message, write)
}

// Crash points for tests that kill the process (nil outside tests): the request is admitted but not
// yet sent, and the model has answered but the answer is not stored. A third point, mid-call, is a
// provider that never returns. For tools: the execution is admitted but the tool has not run, the
// tool has run but its result is not committed, and the result is committed. Mid-execution is a
// tool that never returns.
var (
	testHookAfterAdmit       func()
	testHookBeforeAnswer     func()
	testHookAfterExecAdmit   func()
	testHookBeforeToolCommit func()
	testHookAfterToolCommit  func()
	// testHookBeforeBeginRun runs after the Start decided and projected everything, just before the
	// Start transaction.
	testHookBeforeBeginRun func()
	// testHookAfterRunLeaves runs in a supervised run's cleanup just after the run left the supervisor
	// (Active reports false), before the rest of the cleanup.
	testHookAfterRunLeaves func()
	// testHookAfterHandoffLeaseDecision pauses cleanup after it records lease retention.
	testHookAfterHandoffLeaseDecision func()
	// testHookBeforeRunStopped runs in a supervised run's cleanup after the run released its resources,
	// just before it publishes run.stopped and closes its done channel.
	testHookBeforeRunStopped func()
	// testHookBeforeStopCheckpoint runs just before the parent's subagent.stopped checkpoint,
	// while the supervised child still owns its run lock.
	testHookBeforeStopCheckpoint func()
	// testHookAfterObserveRead runs in ObserveRun between its read of the row and the supervisor check.
	testHookAfterObserveRead func()
	// A shared probe can deny a simultaneous Start, even though it holds no exclusive lock.
	testHookBeforeObserveProbe func()
)

func (s agentStore) AdmitExecution(ctx context.Context, a session.ExecutionAdmission) error {
	var err error
	if a.ToolName == toolset.ToolShowCard || a.ToolName == toolset.ToolProposeRoutine || session.IsWorkspaceTool(a.ToolName) {
		err = s.guardSentinel(ctx, a.ToolCallID, func(ctx context.Context) error {
			return s.store.AdmitExecution(ctx, a)
		})
	} else {
		err = s.store.AdmitExecution(ctx, a)
	}
	if err == nil && testHookAfterExecAdmit != nil {
		testHookAfterExecAdmit()
	}
	return err
}

// SettleExecution commits a nested action and its Task State without a second
// transcript pairing. Source edges and state changes share its transaction.
func (s agentStore) SettleExecution(ctx context.Context, sessionID string, result session.ExecutionResult, change *agent.TaskStateChange, edges ...session.DerivedEdge) (int64, error) {
	write, err := agentTaskStateChange(change)
	if err != nil {
		return 0, err
	}
	return s.store.SettleExecution(ctx, sessionID, result, write, edges...)
}

func (s agentStore) CommitToolResult(ctx context.Context, c agent.ToolResultCommit) (int64, int64, error) {
	write, err := agentTaskStateChange(c.Change)
	if err != nil {
		return 0, 0, err
	}
	if testHookBeforeToolCommit != nil {
		testHookBeforeToolCommit()
	}
	commit := session.ToolCommit{
		Owner: s.owner, Context: c.Context, Sentinel: c.Sentinel,
		SessionID: c.SessionID, RunID: c.RunID, Message: c.Message, OK: c.OK, TaskState: write, Execution: c.Execution, Edges: c.Edges,
	}
	var seq, version int64
	if c.Sentinel != nil {
		err = s.guardSentinel(ctx, c.Message.ToolCallID, func(ctx context.Context) error {
			var commitErr error
			seq, version, commitErr = s.store.CommitToolResult(ctx, commit)
			return commitErr
		})
	} else {
		seq, version, err = s.store.CommitToolResult(ctx, commit)
	}
	if err == nil && testHookAfterToolCommit != nil {
		testHookAfterToolCommit()
	}
	return seq, version, err
}

func (s agentStore) ContextMarks(ctx context.Context, id string) (session.ContextState, error) {
	return s.store.ContextMarks(ctx, id)
}

func (s agentStore) AppendContextMarks(ctx context.Context, owner session.RunOwner, change session.ContextChange) error {
	if owner != s.owner {
		return session.ErrRunSuperseded
	}
	return s.store.AppendContextMarks(ctx, owner, change)
}

func (s agentStore) ProbeFilePaths(ctx context.Context, executionIDs []string) ([]string, error) {
	return s.store.ProbeFilePaths(ctx, s.owner.SessionID, executionIDs)
}

func (s agentStore) LatestWindowHold(ctx context.Context, id string) (session.WindowHold, error) {
	return s.store.LatestWindowHold(ctx, id)
}

func (s agentStore) LatestPromptSample(ctx context.Context, id, route string) (window.Calibration, error) {
	return s.store.LatestPromptSample(ctx, id, route)
}

func (s agentStore) ListAnsweredExecutions(ctx context.Context, sessionID string, fromSeq int64) ([]session.AnsweredExecutionSummary, error) {
	return s.store.ListAnsweredExecutions(ctx, sessionID, fromSeq)
}

func (s agentStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	var env session.RequestEnvelope
	var err error
	if s.requestGuard != nil {
		err = s.requestGuard(ctx, func() error {
			var admissionErr error
			if s.goalLease != nil {
				ctx = session.WithGoalLease(ctx, *s.goalLease)
			} else if s.botTurn != nil {
				ctx = session.WithBotTurn(ctx, *s.botTurn, s.owner)
			}
			env, admissionErr = s.store.AdmitRequest(ctx, a)
			return admissionErr
		})
	} else {
		env, err = s.store.AdmitRequest(ctx, a)
	}
	if err == nil && testHookAfterAdmit != nil {
		testHookAfterAdmit()
	}
	return env, err
}

func (s agentStore) AppendAnswered(ctx context.Context, sessionID, requestID string, message protocol.Message, displayThought string, usage *protocol.Usage) (int64, error) {
	if testHookBeforeAnswer != nil {
		testHookBeforeAnswer()
	}
	if s.owner.SessionID != sessionID {
		return 0, session.ErrRunSuperseded
	}
	return s.store.AppendAnsweredForRun(ctx, s.owner, requestID, message, displayThought, usage)
}

func (s agentStore) ChargeRecovery(ctx context.Context, owner session.RunOwner, requestID string) error {
	if s.owner != owner {
		return session.ErrRunSuperseded
	}
	return s.store.ChargeRecovery(ctx, owner, requestID)
}

func (s agentStore) SettleRequest(ctx context.Context, requestID string, st session.Settlement) error {
	return s.store.SettleRequest(ctx, requestID, st)
}

func (s agentStore) AppendStep(ctx context.Context, id string, step int64, value any) error {
	return s.store.AppendStep(ctx, id, step, value)
}

func (s agentStore) AppendCheckpoint(ctx context.Context, id, reason string, value any) error {
	_, err := s.store.AppendCheckpoint(ctx, id, reason, value)
	return err
}

func (s agentStore) NextStep(ctx context.Context, id string) (int64, error) {
	return s.store.NextStep(ctx, id)
}

func (s agentStore) TaskState(ctx context.Context, id string) (taskstate.State, error) {
	row, err := s.store.LatestTaskState(ctx, id)
	if err != nil {
		return taskstate.State{}, err
	}
	return taskstate.Decode(row.Version, row.JSON)
}

func (s agentStore) NewestMessageSeq(ctx context.Context, id string) (int64, error) {
	return s.store.NewestMessageSeq(ctx, id)
}

func (s agentStore) InboxEdits(ctx context.Context, id string) ([]taskstate.QueuedEdit, error) {
	rows, err := s.store.InboxEdits(ctx, id)
	if err != nil {
		return nil, err
	}
	return queuedEdits(rows), nil
}

// PendingSteers and PersistSteer make the store the loop's steer inbox (agent.SteerStore): the loop
// injects a queued instruction at the request window it builds next.
func (s agentStore) PendingSteers(ctx context.Context, id string, limit int) ([]session.SteerMessage, error) {
	return s.store.PendingSteerMessages(ctx, id, limit)
}

func (s agentStore) PersistSteer(ctx context.Context, m session.SteerMessage) (int64, error) {
	return s.store.PersistSteer(ctx, s.owner, m)
}

func (s agentStore) ReadSteerFloor(ctx context.Context, id string, start int64, retired func(int64, protocol.Message) error) (int64, error) {
	return s.store.ReadSteerFloor(ctx, id, start, retired)
}

// PendingWorkerMessages and MarkWorkerMessagesDelivered make the store the loop's push message queue
// (agent.WorkerMessageStore): a busy recipient reads them in its next request without calling
// worker_inbox.
func (s agentStore) PendingWorkerMessages(ctx context.Context, root, recipient, runID string, limit int) ([]session.WorkerMessage, error) {
	page, err := s.store.PendingWorkerMessages(ctx, root, recipient, runID, limit)
	if err != nil {
		return nil, err
	}
	// A fenced sender's body is not readable: the row says so and the delivery still records.
	for i := range page {
		fenced, err := s.store.SessionFenced(ctx, page[i].SenderID)
		if err != nil {
			return nil, err
		}
		if fenced {
			page[i].Withdrawn = true
			page[i].Body = ""
		}
	}
	return page, nil
}

func (s agentStore) MarkWorkerMessagesDelivered(ctx context.Context, root, recipient, runID string, messages []session.DeliveredWorkerMessage) error {
	return s.store.MarkWorkerMessagesDelivered(ctx, root, recipient, runID, messages)
}

func (s agentStore) PutTaskState(ctx context.Context, id string, change agent.TaskStateChange) (int64, error) {
	write, err := agentTaskStateChange(&change)
	if err != nil {
		return 0, err
	}
	return s.store.PutTaskState(ctx, id, *write)
}

func (s agentStore) Update(ctx context.Context, id string, patch agent.SessionPatch) error {
	value := session.Patch{
		Abandon:    patch.Abandon,
		Status:     patch.Status,
		Final:      patch.Final,
		ClearFinal: patch.ClearFinal,
		ClearError: patch.ClearError,
		Owner:      &s.owner,
	}
	if patch.Usage != nil {
		raw, err := json.Marshal(patch.Usage)
		if err != nil {
			return err
		}
		value.Usage = rawMessagePtr(raw)
	}
	if patch.Error != nil {
		raw, err := json.Marshal(patch.Error)
		if err != nil {
			return err
		}
		value.Error = rawMessagePtr(raw)
	}
	return s.store.Update(ctx, id, value)
}

// citeIn records the current blob of each path a note cites, in the run's workspace (its worktree for
// a session that owns one). A path that is not a file there refuses the note (ADR-0010 D1).
func citeIn(workspace string) func(context.Context, []string) ([]taskstate.Cite, error) {
	return func(ctx context.Context, paths []string) ([]taskstate.Cite, error) {
		repo, err := repository.New(workspace)
		if err != nil {
			return nil, err
		}
		blobs, err := repo.FileBlobs(ctx, paths)
		if err != nil {
			return nil, err
		}
		cites := make([]taskstate.Cite, 0, len(paths))
		for _, p := range paths {
			if blobs[p] == "" {
				return nil, fmt.Errorf("cannot verify cited path %q: Git must be available and able to hash a regular workspace file of at most %d bytes; no citation recorded", p, repository.MaxBlobFileBytes)
			}
			cites = append(cites, taskstate.Cite{Path: p, Blob: blobs[p]})
		}
		return cites, nil
	}
}

// cloneRetry isolates an inherited per-run override from its parent's mutable options.
func cloneRetry(r *config.Retry) *config.Retry {
	if r == nil {
		return nil
	}
	copy := *r
	return &copy
}

// runBudget is a run's effective budget (ADR-0019 §6): the session profile's, replaced by the global file's,
// then overridden field by field by the host's.
// intersectProposalBudget narrows a run's effective budget by a proposal's recorded ceiling, field by field. Zero is no
// limit, so the tighter positive value wins, and a ceiling never relaxes a limit the current configuration sets.
func intersectProposalBudget(current, ceiling config.Budget) config.Budget {
	return config.Budget{
		MaxToolCalls:     minPositiveLimit(current.MaxToolCalls, ceiling.MaxToolCalls),
		MaxModelRequests: minPositiveLimit(current.MaxModelRequests, ceiling.MaxModelRequests),
		TokenBudget:      minPositiveLimit(current.TokenBudget, ceiling.TokenBudget),
		CostWarningUSD:   minPositiveLimit(current.CostWarningUSD, ceiling.CostWarningUSD),
		CostLimitUSD:     minPositiveLimit(current.CostLimitUSD, ceiling.CostLimitUSD),
	}
}

// minPositiveLimit is the tighter of two limits, where zero or less means no limit.
func minPositiveLimit[T ~int | ~int64 | ~float64](a, b T) T {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	return min(a, b)
}

func runBudget(profile *config.ModelProfile, global *config.Budget, over *config.Budget) config.Budget {
	var budget config.Budget
	if profile != nil && profile.Budget != nil {
		budget = *profile.Budget
	}
	if global != nil {
		budget = *global
	}
	if over != nil {
		budget = budget.Over(*over)
	}
	return budget
}
