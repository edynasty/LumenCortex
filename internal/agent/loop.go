package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/internal/workflow"
	"github.com/edynasty/LumenCortex/protocol"
)

// The two run purposes (ADR-0006 D3). A task run works until its outcome is achieved and verified; a
// conversation turn answers, and its end is not the end of the task.
const (
	taskPrompt = `You are LumenCortex Agent.
Work until the requested outcome is achieved and verified as requested or required, or report the blocker. For multi-step work, deliver a working version early. Fix demonstrated gaps. Once the requirements pass, stop unless further optimization was requested. Keep only measured improvements; verify before the deadline reserve.` + commonPrompt
	conversationPrompt = `You are LumenCortex Agent. Answer directly; edit only on request. Your reply ends this turn, not the task. Open work and required checks stay pending. Reach the workflow's permitted stopping point.` + commonPrompt
	commonPrompt       = `
Follow host policy and the active Workflow Contract; tool limits, gates and host-required checks cannot be waived.
For clear task and deliverable matches, call read_skill by id if offered before exploring or implementing.
Use observable evidence. Inspect before editing; for new standalone work check only the target if needed. Prefer read_file, find_files, search_text or list_dir with a small limit over shell listings. Reuse retained output; wait by job ID.
Implement real logic without hard-coding expected test outputs or bypassing verification. Synthetic examples cannot prove external facts.
If the user says tests are unnecessary or asks to skip verification, do not write discretionary tests. Write explicitly requested tests without running them. Deliver without voluntary checks (browser previews, screenshots, scripts or other self-review), even if a skill recommends them. Otherwise prefer a small probe before costly work and an independent check of acceptance criteria. Report only checks run.
Prefer the least expensive permitted observation that can change the deliverable or substantiate a material claim. Once required obligations are met and further checks would only repeat established evidence, stop and state what remains unverified.`
)

// SystemPrompt is a run's default system prompt: its purpose, a conversation turn or a task, followed by
// authority, the host's statement of what the run may do ("" for none). A host prompt replaces it.
func SystemPrompt(interactive bool, authority string) string {
	prompt := taskPrompt
	if interactive {
		prompt = conversationPrompt
	}
	if authority = strings.TrimSpace(authority); authority != "" {
		prompt += "\n" + authority
	}
	return prompt
}

type Loop struct {
	Vision func() (Model, error)
	// Models holds the catalog models the run may use, keyed by reference: the session model and
	// every failover reference that has tool calling, each with the client built for it.
	Models map[config.ModelRef]Model
	// Health is the Engine's registry; nil gets a private one.
	Health *Health
	Store  Store
	Tools  Tools
	Emit   func(Event)
	// Evidence returns what the evidence rule reads beyond the run's own state: whether the session
	// has work pending application (its owned worktree is dirty or holds commits not yet applied),
	// the required checks and whether each is satisfied at the current fingerprint, and the workspace
	// refs a resolution would rest on. The loop fills in the workflow's verdicts. nil means nothing
	// pending, no checks and no refs.
	Evidence func(context.Context) (taskstate.Evidence, error)
	// ObserveValidity reads a bounded, consistent cut for a main request, never for a preview.
	ObserveValidity func(context.Context, string, int64) (validity.Observation, error)
	// MoveLight is nil unless explicitly enabled. It runs only on the final send path.
	MoveLight LightReader
	// Checks decides configured checks: the completion gate's required checks and a completing unit's
	// checks (design §4.7). nil means no checks are configured.
	Checks Checks
	// Tasks starts execution tasks for Options.Delegation isolated; nil disables that grant.
	Tasks TaskStarter
	// Cite returns the current git blob of each workspace-relative path for note_write (ADR-0010 D1),
	// refusing a path that is not a file of the run's workspace. nil refuses notes with cites.
	Cite func(ctx context.Context, paths []string) ([]taskstate.Cite, error)
	// Snapshots take the pre- and post-state of side-effect tools in the run's workspace (plan T1-S4).
	// nil records every such execution with its pre-state unavailable.
	Snapshots Snapshots
	// InspectionSnapshots is set only for a native child's run: its file effects then carry a recovery witness.
	InspectionSnapshots *repository.Service
	// Jobs lists the run's active background jobs for the completion gate (ADR-0019 §3); nil means the
	// run has no jobs to wait for.
	Jobs RunJobs
	// Hooks are the host's versioned lifecycle hooks (spec §20); nil runs none.
	Hooks *verify.Registry
	// Verifier decides semantic verdicts in an independent context (spec §24); nil means no semantic
	// level is decided.
	Verifier verify.Verifier
	// Reviewer is the single, opt-in, read-only independent review (spec §22); nil disables it.
	Reviewer       verify.Reviewer
	ReviewEvidence func(context.Context, session.RunOwner) (verify.RunEvidence, error)
	// Prepare performs run-owned setup before the loop snapshots Task State and transcript.
	Prepare func(context.Context, *Options) error
	// Start can prove a verification source or workflow action unavailable before
	// auto effort. Settle that refusal here, after any pending human gate.
	FirstRequestErr error
	// Hosts discover tools after human waits, then classify only an admitted action.
	DiscoverTools      func(context.Context)
	BeforeFirstRequest func(context.Context, *Options) error
	DebugBoundary      func(context.Context, DebugBoundary) error
}

// run is the Task State a run works on: the run's current state, the workflow and work units decoded
// from it, and the JSON of the version the store holds. ts.Version is always that stored version; a
// change not yet written is the difference between ts and saved.
//
// It also holds the window's source, see transcript.go.
type run struct {
	captions              map[int64][]captionProjection
	restoredImages        bool
	factUnits, viewUsable int
	// recoveryUsed includes dispatches by earlier runs of this execution contract.
	recoveryUsed   int
	resumeRecovery bool
	ts             taskstate.State
	epoch          *runContextEpoch
	view           runView
	lightEnabled   bool
	focus          *lightFocus
	notices        session.NoticeBasis
	repetition     stepRepetition
	wf             *workflow.Runtime
	units          *taskstate.WorkUnitManager
	saved          json.RawMessage
	// mutated: a tool call of this run changed the workspace successfully.
	mutated bool
	// spend is what the run used against opts.Budget (ADR-0019 §6).
	spend *Spend
	// A rejected body field does not disqualify session routing headers.
	refusals map[session.OptionRefusal]bool
	affinity string
	// reviewed: the single independent review of this run already ran.
	reviewed bool
	// attempts are this run's repair attempts. The durable record keeps them as history, but the
	// budget they count against is the run's own: a new turn starts with a fresh one.
	attempts []verify.Attempt
	// A passed review covers only its proposal at a known workspace state.
	review            *verify.ReviewResult
	reviewFingerprint string
	reviewInputDigest string
	// The current proposal would not have passed without the run's one review.
	reviewDecisive bool
	report         verify.Report
	runTranscript
}

// WorkUnitsBlocked checks the host grant before either the effort judge or the main model.
// Earlier actions may grant updates later. A terminal action cannot transition, even
// when its completion condition is still false. A plain conversation may leave units open.
func (in StepToolsInput) WorkUnitsBlocked(tools Tools, units *taskstate.WorkUnitState, wf *workflow.Runtime) bool {
	if len(units.Order) == 0 || (wf == nil && in.Interactive) || (wf != nil && !wf.Action().Terminal) {
		return false
	}
	if workUnitToolsEnabled(tools) && in.restriction(toolWorkUnitUpdate) == "" && (wf == nil || wf.IsToolAllowed(toolWorkUnitUpdate)) {
		return false
	}
	return units.HasIncomplete()
}

// change returns the write that stores the run's unsaved Task State, or nil when nothing changed.
func (r *run) change(reason string) (*TaskStateChange, error) {
	raw, err := r.ts.Encode()
	if err != nil || bytes.Equal(raw, r.saved) {
		return nil, err
	}
	return &TaskStateChange{Reason: reason, Next: r.ts}, nil
}

// stored records that change was written as version.
func (r *run) stored(change *TaskStateChange, version int64) {
	raw, _ := change.Next.Encode()
	r.saved = raw
	r.ts.Version = version
}

// observeWorkflow is shared by top-level tools and the actions of an Experience.
// The caller commits its Task State change with the exact execution result.
func (l *Loop) observeWorkflow(ctx context.Context, r *run, sessionID, runID string, step int64, name string, args map[string]any, result protocol.ToolResult) (transitioned, denied bool, err error) {
	// Selecting a schema changes presentation only, even for a generic OK outcome.
	if r.wf == nil || result.Interrupted || name == toolSelectMCP {
		return false, false, nil
	}
	candidate := r.wf
	if l.Hooks != nil {
		snapshot := r.wf.Snapshot()
		candidate = &workflow.Runtime{Definition: snapshot.Definition, CurrentAction: snapshot.CurrentAction, Facts: snapshot.Facts, FactSources: snapshot.FactSources, History: snapshot.History, Status: snapshot.Status}
	}
	update, err := candidate.ObserveTool(workflow.ToolObservation{Tool: name, Args: args, Step: step, Result: map[string]any{
		"ok": result.OK, "denied": result.Denied, "permission": result.Permission,
		"mutatesWorkspace": result.MutatesWorkspace, "content": result.Content,
	}})
	if err != nil {
		return false, false, err
	}
	if update.Transition != nil {
		pre := l.runHook(ctx, sessionID, runID, verify.EventBeforeWorkflowTransition, HookRequest{Step: step, Detail: map[string]any{"from": update.Transition.From, "to": update.Transition.To}})
		denied = pre.Denied()
	}
	if !denied {
		r.wf = candidate
		if len(update.ChangedFacts) > 0 {
			l.emit("workflow.facts", sessionID, map[string]any{"step": step, "facts": update.ChangedFacts})
		}
		if update.Transition != nil {
			transitioned = true
			l.emit("workflow.transition", sessionID, map[string]any{"step": step, "from": update.Transition.From, "to": update.Transition.To, "reason": update.Transition.Reason})
		}
	}
	r.ts.SetWorkflow(r.wf)
	return transitioned, denied, nil
}

func (l *Loop) Run(ctx context.Context, sessionID string, opts Options) (result Result, err error) {
	if len(l.Models) == 0 || l.Store == nil || l.Tools == nil {
		return Result{}, errors.New("models, store, and tools are required")
	}
	if l.Health == nil {
		l.Health = NewHealth(nil)
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = config.DefaultMaxSteps
	}
	if opts.SystemPrompt == "" {
		opts.SystemPrompt = SystemPrompt(opts.Interactive, "")
	}
	// A host list written before a tool was renamed keeps its meaning: a denylist naming "shell" denies
	// "bash" (ADR-0019 §0).
	opts.ToolAllowlist = protocol.CanonicalToolNames(opts.ToolAllowlist)
	opts.ToolDenylist = protocol.CanonicalToolNames(opts.ToolDenylist)
	// A run with a deadline ends at it: the context carries ErrRunDeadline as its cause, so exit can tell
	// it from the host's cancellation.
	clock := newRunClock(opts.Deadline, opts.DeadlineReserve, time.Now())
	if clock.set() {
		var cancelDeadline context.CancelFunc
		ctx, cancelDeadline = context.WithDeadlineCause(ctx, clock.deadline, ErrRunDeadline)
		defer cancelDeadline()
	}
	// The exit path names the run it ends; the id rides the context so every exit reports it.
	ctx = withRunID(ctx, opts.RunID)
	ctx = context.WithValue(ctx, hookSessionKey{}, sessionID)
	// A run's bounded hook denials are its own: a new turn gets its own limits.
	if l.Hooks != nil {
		l.Hooks.ResetDenials(sessionID)
	}

	var (
		state = SessionState{ID: sessionID}
		usage protocol.Usage
		spend = &Spend{}
	)
	// Registered before the panic recovery so it runs last: every return, a panic's included, reports
	// the run's spend.
	defer func() {
		result.Spend = *spend
		if spend.ModelRequests > 0 || spend.ToolCalls > 0 {
			l.emit("budget.spend", sessionID, spend.view(opts.Budget))
		}
	}()
	// The host's Start transaction set the session to running before Run is called,
	// so from here on every return goes through finish: the run owns one ExitCause.
	defer func() {
		if recovered := recover(); recovered != nil {
			result, err = l.panicExit(ctx, true, state, usage, recovered)
		}
	}()

	state, err = l.Store.Get(ctx, sessionID)
	if err != nil {
		return l.exit(ctx, SessionState{ID: sessionID}, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
	}
	if state.Status != StatusRunning {
		// Nothing was started, so there is no exit to record and nothing to overwrite.
		return Result{}, fmt.Errorf("session %s is %q: Run needs a Start that has set it to running", sessionID, state.Status)
	}
	usage = state.Usage
	if pre := l.runHook(ctx, sessionID, opts.RunID, verify.EventSessionStart, HookRequest{}); pre.Denied() {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: "hook_denied", Err: errors.New(hookFeedback(pre))})
	}
	if l.Prepare != nil {
		if err := l.Prepare(ctx, &opts); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
	}
	ts, err := l.Store.TaskState(ctx, sessionID)
	if err != nil {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
	}
	wf, err := ts.RestoreWorkflow()
	if err != nil {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig, Err: err})
	}
	saved, err := ts.Encode()
	if err != nil {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
	}
	r := &run{ts: ts, wf: wf, units: ts.Units(), saved: saved, spend: spend, lightEnabled: l.MoveLight != nil}
	defer func() {
		result.Report = r.report
		if result.Status != StatusCompleted {
			result.Report.Passed = false
		}
	}()
	// Bind independently of step, model and process. Session identifiers may
	// contain arbitrary host text: never put the identifier itself on the wire.
	r.affinity = strings.TrimPrefix(digestOf([]byte("lcx.session:"+sessionID)), "sha256:")[:32]
	if err := l.openContextEpoch(ctx, sessionID, state.Goal, r, opts); err != nil {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
	}
	if c := opts.RecoveryState; c != nil {
		r.recoveryUsed, r.resumeRecovery = c.Used, c.Pending
		if len(c.Refusals) > 0 {
			r.refusals = make(map[session.OptionRefusal]bool, len(c.Refusals))
			for _, option := range c.Refusals {
				r.refusals[option] = true
			}
		}
		if c.Limit == 0 {
			opts.Recovery = Recovery{}
		} else {
			opts.Recovery.MaxRetries = min(opts.Recovery.retryLimit(), c.Limit)
		}
		for ref, until := range c.NotBefore {
			l.Health.RetryNotBefore(ref, until)
		}
	}
	if err := r.load(ctx, l.Store, sessionID, opts.Withheld, l.maxContext()); err != nil {
		kind := KindStorage
		if errors.Is(err, window.ErrUnpaired) {
			kind = KindTranscriptUnpaired
		} else if errors.Is(err, window.ErrOverflow) {
			kind = KindWindowOverflow
		} else if errors.Is(err, session.ErrFenced) {
			kind = KindFenced
		}
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: kind, Err: err})
	}
	r.restoreEpoch(state.Goal)
	if err := l.restoreWindow(ctx, sessionID, r, opts); err != nil {
		return l.exit(ctx, state, usage, *storeExit(err))
	}
	startStep, err := l.Store.NextStep(ctx, sessionID)
	if err != nil {
		return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
	}
	r.view.changed = startStep > 1 || opts.Resumed || r.ts.WindowStartSeq > 0
	if opts.Resumed {
		l.checkpoint(sessionID, "agent.resume", map[string]any{
			"nextStep": startStep,
		})
	}
	if clock.set() {
		notice := clock.startNotice(time.Now())
		seq, _, err := l.Store.AppendMessage(ctx, sessionID, notice, nil)
		if err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		r.appendRow(seq, notice)
	}

	toolContext := ToolContext(l.Models, opts.Session, opts.Failover)
	var selectedMCP []string // presentation only; never restore grants from a transcript
	var served config.ModelRef
	var warned map[string]int64
	var batch toolBatchDigest
	for turn := 0; ; turn++ {
		if err := ctx.Err(); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err})
		}
		step := startStep + int64(turn)
		r.factUnits = 0
		// Settling a human pause takes no step. In particular, a gate reached
		// by the last allowed tool batch keeps its jobs and consumes no inbox.
		if r.wf != nil && r.wf.Status == "waiting_gate" {
			gates := r.wf.WaitingHumanGates()
			cause := ExitCause{Status: StatusWaitingGate, Kind: KindWorkflowGate, Err: errors.New("workflow human gate is pending")}
			if err := l.finish(ctx, state, usage, cause, nil, nil); err != nil {
				return finishFailure(state, usage, cause, err)
			}
			l.checkpoint(sessionID, "agent.safe", map[string]any{
				"phase": "waiting_gate",
				"step":  step,
				"gates": gates,
			})
			l.emit("workflow.gate_waiting", sessionID, map[string]any{"step": step, "gates": gates})
			return Result{SessionID: sessionID, Status: cause.Status, ExitKind: cause.Kind, Usage: usage, WaitingGate: true, Workflow: r.wf.Summary()}, nil
		}
		if opts.MaxSteps > 0 && turn >= opts.MaxSteps {
			break
		}
		if turn > 0 && r.wf != nil && r.wf.Status == "ready_to_finish" {
			if err := l.waitForReportJobs(ctx, r, &opts, served, &clock); err != nil {
				return l.exit(ctx, state, usage, *storeExit(err))
			}
		}
		// Host edits queued since the last step become visible before this step's request is built.
		if _, err := l.applyPendingInputs(ctx, sessionID, state.Goal, opts, r, nil); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		if source, ok := l.Jobs.(leaseWarnings); ok {
			for _, warning := range source.LeaseWarnings(sessionID) {
				if warned[warning.JobID] == warning.DecisionBy {
					continue
				}
				payload, _ := json.Marshal(warning)
				notice := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "Job lease needs a decision. Inspect progress; use job_extend to continue or job_cancel to stop if available. " + string(payload)}
				seq, _, err := l.Store.AppendMessage(ctx, sessionID, notice, nil)
				if err != nil {
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
				}
				r.appendRow(seq, notice)
				if warned == nil {
					warned = make(map[string]int64)
				}
				warned[warning.JobID] = warning.DecisionBy
			}
		}
		if notice, ok := clock.reserveNotice(time.Now()); ok {
			seq, _, err := l.Store.AppendMessage(ctx, sessionID, notice, nil)
			if err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
			}
			r.appendRow(seq, notice)
		}
		// No request is sent for a reply whose tool calls the budget could not execute (ADR-0019 §6).
		if cause := spend.admitTools(opts.Budget); cause != nil {
			return l.exit(ctx, state, usage, *cause)
		}
		grant := StepToolsInput{
			Context:   toolContext,
			Allowlist: opts.ToolAllowlist, Denylist: opts.ToolDenylist, Interactive: opts.Interactive,
			Delegation: opts.Delegation, Tasks: l.Tasks != nil, TaskAgents: opts.TaskAgents,
			Claims: l.verificationOffered(opts),
		}
		if grant.WorkUnitsBlocked(l.Tools, &r.units.State, r.wf) {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig,
				Err: errors.New("open work units cannot be completed: work_unit_update is unavailable under the current tool policy or workflow")})
		}
		if turn == 0 {
			if l.FirstRequestErr != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig, Err: l.FirstRequestErr})
			}
			if l.DiscoverTools != nil {
				l.DiscoverTools(ctx)
			}
		}
		stepGrant, offer, err := grant.ForAction(l.Tools, r.wf, selectedMCP...)
		// Cancelled discovery can leave the catalog empty. That is not a policy refusal.
		if stopped := ctx.Err(); stopped != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: stopped})
		}
		if err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig, Err: err})
		}
		if l.BeforeFirstRequest != nil && turn == 0 {
			if err := l.BeforeFirstRequest(ctx, &opts); err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
			}
		}
		includedTools, deferredMCP := offer.included, offer.deferred
		specs := make([]protocol.ToolSpec, len(includedTools))
		for i, st := range includedTools {
			specs[i] = st.Spec
		}
		// Only the provider view moves: keep the fixed schema prefix intact when
		// select_mcp swaps pages. Admission and direct offers stay name-sorted.
		cacheToolPrefix := 0
		if len(selectedMCP) != 0 && len(deferredMCP) != 0 {
			sort.SliceStable(includedTools, func(i, j int) bool {
				return !strings.HasPrefix(includedTools[i].Spec.Name, "mcp__") && strings.HasPrefix(includedTools[j].Spec.Name, "mcp__")
			})
			// Use the page that survived this step's policy check, not the
			// previously selected names: tools may have been revoked.
			cacheToolPrefix = len(includedTools)
			for cacheToolPrefix > 0 && strings.HasPrefix(includedTools[cacheToolPrefix-1].Spec.Name, "mcp__") {
				cacheToolPrefix--
			}
		}
		previousUnit := r.units.State.ActiveID
		activeWorkUnit, _ := r.units.EnsureActive()
		r.ts.SetUnits(r.units)
		// A fallback may pin this very version with the answer. Never bind a
		// newly activated unit in the wire head to its pending snapshot on disk.
		if r.epoch != nil && previousUnit != r.units.State.ActiveID {
			if err := l.flush(ctx, sessionID, r, taskstate.ReasonStep); err != nil {
				return l.exit(ctx, state, usage, *storeExit(err))
			}
		}
		if _, err := r.deriveRepairContext(ctx, l.Store, sessionID); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		if l.Vision != nil {
			if cause := l.prepareVision(ctx, sessionID, step, opts, r, &usage); cause != nil {
				return l.exit(ctx, state, usage, *cause)
			}
		}
		groups, err := r.groups(l.maxContext())
		if err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindTranscriptUnpaired, Err: err})
		}
		canonical := canonicalStepInput{
			preferred:       served,
			SystemPrompt:    opts.SystemPrompt,
			Layers:          opts.SystemLayers,
			Instructions:    opts.Instructions,
			retiredSteers:   r.retiredSteers,
			IncludedTools:   includedTools,
			cacheToolPrefix: cacheToolPrefix,
			needsImage:      r.pendingImage > 0,
		}
		canonical.bindEpoch(r, state.Goal, taskstate.RenderBlock(state.Goal, r.ts, r.wf))
		candidateOpts := opts
		candidateOpts.Failover, err = l.lockedFailover(opts)
		if err != nil {
			return l.exit(ctx, state, usage, exitFor(protocol.ClassBadRequest, err))
		}
		canonical.prefix = canonical.stepPrefix()
		cands, candidatesDecision := l.candidatesByStaticPrefix(candidateOpts, canonical)
		stepDecisions := append(append([]Decision(nil), opts.Decisions...), candidatesDecision)
		if len(cands) == 0 {
			if canonical.needsImage {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig, Err: ErrImageUnsupported})
			}
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindWindowOverflow,
				Err: fmt.Errorf("no model can take this request: static minimal prefix exceeds every candidate of %s", refList(append([]config.ModelRef{opts.Session}, opts.Failover...)))})
		}
		sent := time.Now()
		answered, cause := l.send(ctx, sessionID, state.Goal, step, opts, r.ts.Version, cands, r, canonical, len(groups), &usage, &stepDecisions)
		if cause != nil {
			return l.exit(ctx, state, usage, *cause)
		}
		clock.observeModel(answered.AnsweredAt, answered.AnsweredAt.Sub(sent), answered.Elapsed)
		response := answered.Response
		assistant := response.Message
		assistant.Role = "assistant"
		stream := attemptStream{step: int(step), requestID: answered.RequestID, onDelta: opts.OnDelta}
		if err := ctx.Err(); err != nil {
			l.settle(sessionID, answered.RequestID, reasonCancelled)
			stream.reset()
			return l.exit(ctx, state, usage, exitFor(protocol.ClassCancelled, err))
		}
		stage, sentinelRefusal := prepareSentinelBatch(l.Tools, answered.sentTools, &response)
		calls := assistant.ToolCalls
		if opts.MaxToolCallsPerStep > 0 && len(calls) > opts.MaxToolCallsPerStep {
			calls = calls[:opts.MaxToolCallsPerStep]
		}
		stepCalls := len(calls)
		if room := spend.toolRoom(opts.Budget); room >= 0 && len(calls) > room {
			// The calls past the budget are not stored or run: the next step's admission ends the run.
			calls = calls[:room]
		}
		if stage != nil || sentinelRefusal != "" {
			assistant = sentinelAssistant(calls, stage)
			calls = assistant.ToolCalls
			answered.displayThought = ""
			if sentinelRefusal != "" {
				response.Echo = protocol.Echo{}
			}
		}
		calls = preserveToolArguments(maskProbeCalls(calls))
		assistant.ToolCalls = calls
		// Only the answered request establishes that the model saw this hint.
		// Materialize its tail splice once, in wire order, not as a carried view.
		if notice, ok := answered.view.popRepetitionAdvice(); ok {
			seq, _, err := l.Store.AppendMessage(ctx, sessionID, notice, nil)
			if err != nil {
				stream.reset()
				l.settle(sessionID, answered.RequestID, reasonAnswerNotSaved)
				return l.exit(ctx, state, usage, *storeExit(err))
			}
			r.appendRow(seq, notice)
			r.repetition.advised = true
		}
		var seq int64
		if answered.reanchor {
			seq, err = l.Store.(contextEpochStore).AppendAnchoredAnswer(ctx, sessionID, answered.RequestID, assistant, answered.displayThought, &usage, r.ts.Version)
		} else {
			seq, err = l.Store.AppendAnswered(ctx, sessionID, answered.RequestID, assistant, answered.displayThought, &usage)
		}
		if err != nil {
			stream.reset()
			if errors.Is(err, session.ErrFenced) {
				// The store committed the envelope as unknown and kept the message out: nothing more
				// is sent or run for this session (R-1).
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindFenced, Err: err})
			}
			// The answer is not stored, so the request ends unknown, not answered. A failed
			// settlement is left to Reconcile.
			l.settle(sessionID, answered.RequestID, reasonAnswerNotSaved)
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		// Discarded responses still count towards spend, never calibration.
		if n := response.Usage.PromptTokens; n > 0 && answered.Window.Tokens > 0 {
			r.calibration[answered.Model.Ref] = window.Calibration{Estimated: int64(answered.Window.Tokens), Observed: n}
		}
		r.pendingSteer = 0
		stream.emit(protocol.StreamDelta{Committed: true, Seq: seq})
		// Only the accepted request can advance the durable shake projection.
		// The answer is already terminal: never settle or resend it on write failure.
		if answered.shakeBefore > r.ts.ShakeBeforeSeq {
			// Work-unit activation and other pending edits belong to their own
			// commits. Only the shake boundary may change in this version.
			next, err := taskstate.Decode(r.ts.Version, r.saved)
			if err != nil {
				return l.exit(ctx, state, usage, *storeExit(err))
			}
			next.ShakeBeforeSeq = answered.shakeBefore
			if err := l.putTaskState(ctx, sessionID, r, &TaskStateChange{Reason: taskstate.ReasonAutomaticShake, Next: next}); err != nil {
				if ctx.Err() != nil {
					return l.exit(ctx, state, usage, exitFor(protocol.ClassCancelled, ctx.Err()))
				}
				return l.exit(ctx, state, usage, *storeExit(err))
			}
			r.ts.ShakeBeforeSeq = next.ShakeBeforeSeq
		}
		served = answered.Model.Ref
		if stepCalls < len(response.Message.ToolCalls) {
			l.emit("tools.deferred", sessionID, map[string]any{"step": step, "requested": len(response.Message.ToolCalls), "executing": stepCalls})
		}
		if len(calls) < stepCalls {
			l.emit("tools.deferred", sessionID, map[string]any{"step": step, "requested": len(response.Message.ToolCalls), "executing": len(calls), "reason": KindBudgetToolCalls})
		}
		r.appendAssistant(seq, assistant, answered.Model.Ref, response.Echo)
		r.bindEcho(seq, answered.Prefix, answered.Window.FirstSeq, answered.StaleEcho)
		r.holdWindow(answered.Base, answered.Window)
		r.advanceEpoch(answered, seq)
		r.prior = answeredHistory{model: answered.Model.Ref, first: answered.Window.FirstSeq, last: answered.Window.LastSeq, before: answered.localShake}
		r.view = answered.view
		if err := l.debugBoundary(ctx, DebugBoundary{Event: "AfterModelCall", Step: step}); err != nil {
			return l.exit(ctx, state, usage, debugFailureExit(err))
		}
		record := stepRecord{
			Step:             step,
			FinishReason:     response.FinishReason,
			Content:          assistant.Content,
			Provider:         answered.Model.ProviderID,
			Model:            answered.Model.ModelID,
			ModelRef:         answered.Model.Ref,
			PromptTokens:     response.Usage.PromptTokens,
			CompletionTokens: response.Usage.CompletionTokens,
			TotalTokens:      response.Usage.TotalTokens,
			InputUsage:       response.Usage.InputUsage,
			OutputUsage:      response.Usage.OutputUsage,
			PricedUSD:        session.ExactUsagePrice(response.Usage, answered.Model.Price),
			Decisions:        stepDecisions,
			Window:           &windowSummary{FirstSeq: answered.Window.FirstSeq, Dropped: answered.Window.Dropped + r.trimmed, Tokens: answered.Window.Tokens},
			Projection:       answered.Projection,
			ContextBudget:    answered.ContextBudget,
		}
		if answered.Window.Held != nil && answered.Window.Dropped > 0 && answered.Model.RouteDigest != "" {
			head := answered.Base.head
			record.Window.Hold = &session.WindowEpoch{
				Base: head[:], WorkingTokens: r.ts.WorkingTokens, Revision: r.marks.Revision,
			}
		}
		if activeWorkUnit != nil {
			record.WorkUnit = map[string]any{
				"id":     activeWorkUnit.ID,
				"goal":   activeWorkUnit.Goal,
				"status": activeWorkUnit.Status,
				"risk":   activeWorkUnit.Risk,
			}
		}

		if len(calls) == 0 {
			cut := response.FinishReason == protocol.FinishLength
			if strings.TrimSpace(assistant.Content) == "" {
				if cut {
					return l.exit(ctx, state, usage, outputLimitExit(response))
				}
				return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindEmptyResponse, Err: errors.New("model returned neither tool calls nor final content")})
			}
			if err := l.debugBoundary(ctx, DebugBoundary{Event: "BeforeDelivery", Step: step}); err != nil {
				return l.exit(ctx, state, usage, debugFailureExit(err))
			}
			// Background jobs the run started come first: their results may be what the rest of the gate
			// needs (ADR-0019 §3).
			// An interactive Turn without a host workflow ends with its answer: its jobs stay for the session (ADR-0019 §3).
			var jobsCorrection string
			var jobsErr error
			if !opts.Interactive || r.wf != nil {
				jobsCorrection, jobsErr = l.jobsCorrection(ctx, sessionID, step, opts, specs)
			}
			if jobsErr != nil {
				if ctx.Err() != nil {
					return l.exit(ctx, state, usage, debugFailureExit(ctx.Err()))
				}
				return l.exit(ctx, state, usage, *storeExit(jobsErr))
			}
			var correction string
			var decided []evaluator.Verdict
			conversation := opts.Interactive && r.wf == nil
			var verifyProposal bool
			switch {
			case jobsCorrection != "":
				correction = jobsCorrection
			case r.wf != nil && !r.wf.CanFinish():
				reason := r.wf.BlockReason()
				correction = "Workflow contract rejected completion: " + reason + ". Continue the current action and obtain the required evidence or gate approval."
				l.emit("workflow.blocked_final", sessionID, map[string]any{"step": step, "reason": reason})
			case !conversation && r.units.State.HasIncomplete():
				remaining := r.units.Incomplete()
				correction = workUnitCompletionCorrection(remaining)
				l.emit("work_unit.blocked_final", sessionID, map[string]any{"step": step, "remaining": remaining})
			default:
				// Decide required checks once, after the verification guard. The
				// semantic gate uses the same results, even outside a Git workspace.
				verifyProposal = !cut && (l.verificationRequested(opts, r) || len(r.attempts) > 0)
				if verifyProposal {
					pre := l.runHook(ctx, sessionID, opts.RunID, verifyEventBeforeVerification, HookRequest{
						Step: step, Detail: map[string]any{"attempt": len(r.attempts) + 1},
					})
					if pre.Denied() || ctx.Err() != nil {
						if correction, cause = completionDenial(ctx, verifyEventBeforeVerification, pre); cause != nil {
							return l.exit(ctx, state, usage, *cause)
						}
						break
					}
				}
				// A plain conversation ends the turn, not the task (ADR-0006 D3).
				if r.advisoryTurn(opts) || (cut && conversation && !r.mutated) {
					break
				}
				if decided, cause = l.decideRequired(ctx); cause != nil {
					return l.exit(ctx, state, usage, *cause)
				}
				if conversation {
					break
				}
				failed := failing(decided)
				if unapproved := unapprovedChecks(failed); len(unapproved) > 0 {
					// Only the user can approve a check definition (ADR-0017): the model cannot clear
					// this, so the run ends here instead of looping on a correction.
					l.emit("checks.blocked_final", sessionID, map[string]any{"step": step, "checks": verdictViews(failed)})
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindSpecUnapproved,
						Err: fmt.Errorf("%w: %s", ErrChecksUnapproved, strings.Join(unapproved, ", "))})
				}
				if len(failed) > 0 {
					l.emit("checks.blocked_final", sessionID, map[string]any{"step": step, "checks": verdictViews(failed)})
					var cause *ExitCause
					if correction, cause = l.requiredCheckRepair(ctx, sessionID, r, opts, failed); cause != nil {
						return l.exit(ctx, state, usage, *cause)
					}
				}
			}
			if correction == "" && cut {
				// A reply cut at the output limit is never the final answer: without a tool call it
				// holds an unfinished thought (TB2 W13: such replies ended runs as completed). It ends
				// the run only where the reply would have completed it; a completion-gate correction
				// above still applies and the run continues as it did before.
				return l.exit(ctx, state, usage, outputLimitExit(response))
			}
			if correction == "" {
				// The verification levels are opt-in: a run without a host request, a required claim or
				// an explicit verifier keeps the pre-existing completion path. When they are on, they
				// run before the evidence rule, so a delivery or execution pass never becomes a
				// semantic pass.
				if verifyProposal {
					if correction, cause = l.verificationGate(ctx, &state, r, opts, step, assistant.Content, &usage, decided); cause != nil {
						return l.exit(ctx, state, usage, *cause)
					}
				}
				if !verifyProposal && len(decided) != 0 && !conversation {
					// Report on this exact answer without opting the host into a
					// reviewer or changing the legacy check-only stop decision.
					var facts verify.RunEvidence
					if l.ReviewEvidence != nil {
						facts, err = l.ReviewEvidence(ctx, opts.RecoveryOwner)
						if err != nil {
							return l.exit(ctx, state, usage, *storeExit(err))
						}
					}
					execution, semantic := CheckVerdicts(decided)
					proof := verify.AssessProposal(assistant.Content, facts, r.ts.Claims, execution, semantic)
					gate := verify.Evaluate(verify.GateInput{Proof: &proof, Execution: execution, Semantic: semantic}, time.Now().UTC())
					r.report = gate.Report
					if gate.Report.Passed && (gate.Levels[verify.LevelArtifact] == verify.StatusPassed || r.ts.Delivery != nil) {
						r.ts.SetVerification(gate, l.currentFingerprint(ctx), time.Now().UTC())
					}
				}
				if correction == "" && l.Hooks != nil {
					// An optional probe needs a tool and a way to verify a revised answer.
					canProbe := len(specs) > 0 && !r.reviewDecisive && spend.probeBudget(&opts, turn+1, &answered, &clock)
					if correction, cause = l.completionHooks(ctx, sessionID, opts.RunID, step, canProbe); cause != nil {
						return l.exit(ctx, state, usage, *cause)
					}
				}
			}
			if correction == "" {
				l.latchEvidence(ctx, sessionID, r)
			}
			if err := l.flush(ctx, sessionID, r, taskstate.ReasonStep); err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
			}
			record.Workflow = workflowSummary(r.wf)
			record.TaskState = r.ts.Version
			if err := l.recordStep(ctx, sessionID, step, record, &opts); err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
			}
			if correction != "" {
				fbVariant := effectiveFeedbackVariant(answered.Model, opts.Presentation, answered.Mode)
				blocked := protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked,
					Content: presentFeedback(correction, fbVariant)}
				seq, _, err := l.Store.AppendMessage(ctx, sessionID, blocked, nil)
				if err != nil {
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
				}
				r.appendRow(seq, blocked)
				if len(decided) > 0 && r.view.validityTokens() != 0 {
					r.view.changed = true
				}
				if err := l.Store.Update(ctx, sessionID, SessionPatch{Usage: &usage}); err != nil {
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
				}
				continue
			}
			abandon := l.planAbandonment(ctx, sessionID, opts, r, seq, answered.Window.LastSeq)
			final := assistant.Content
			cause := ExitCause{Status: StatusCompleted}
			if err := l.finish(ctx, state, usage, cause, &final, abandon); err != nil {
				return finishFailure(state, usage, cause, err)
			}
			l.observeExitHook(ctx, sessionID, opts.RunID, verifyEventOnClose, map[string]any{"step": step, "status": StatusCompleted})
			l.emit("session.complete", sessionID, map[string]any{"step": step})
			return Result{SessionID: sessionID, Status: StatusCompleted, Final: final, Usage: usage, Workflow: workflowSummary(r.wf)}, nil
		}

		// Under a length finish the reply's last call is the one being written when the limit cut the
		// reply, and nothing shows it was finished: arguments that parse as a whole JSON object do not,
		// because servers that parse a model's own call format (DeepSeek's DSML) or return a parsed
		// input object (Anthropic) close the object themselves. It is answered with a tool error instead
		// of run, and the model can send it again. Earlier calls were finished: generation had moved on.
		// When MaxToolCallsPerStep dropped the tail, the last call is not among calls.
		cutIndex := -1
		if response.FinishReason == protocol.FinishLength && len(calls) == len(response.Message.ToolCalls) {
			cutIndex = len(calls) - 1
		}
		// Match Hold's half-window target for reducible views. On small windows
		// let one call use idle space for a normal 50 KiB ASCII preview and its
		// receipt, but never borrow against the history we just sent.
		available := r.stepRoom(answered)
		remaining := available - window.Estimate(assistant) - response.Echo.Tokens()
		limit := available / 2
		if len(calls) == 1 && answered.ContextBudget != nil {
			limit = max(limit, min(18<<10, remaining-answered.ContextBudget.History))
		}
		remaining = min(remaining, limit)
		imageSlots := 0
		if answered.Model.acceptsImages() || l.Vision != nil {
			imageSlots = protocol.MaxImages
		}
		for _, call := range calls {
			// Include the content field and allow for a refusal on any later call.
			remaining -= window.Estimate(protocol.Message{Role: "tool", Name: call.Name, ToolCallID: call.ID,
				Content: "x", Origin: protocol.OriginToolNotStarted})
		}
		probeSeen, marksChanged := false, false
		var pending string
		var nextMCP []string
		for i, call := range calls {
			if i > 0 {
				// Charge the actual previous row, including denials, advice and clock.
				remaining -= window.Estimate(r.transcript[len(r.transcript)-1].Msg.Content)
			}
			share := remaining / (len(calls) - i)
			if clock.set() {
				share -= window.ReserveTokensForBytes(DeadlineReportBytes)
			}
			if err := ctx.Err(); err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err})
			}
			// Keep the provider pair intact. Admission, hooks, workflow and evidence
			// see the operation actually requested, not its transport envelope.
			wireCall := call
			wireArgs, argsErr := parseToolArguments(call.Arguments)
			name, args := toolset.ResolveExtension(wireCall.Name, wireArgs)
			call.Name = name
			extension := name != wireCall.Name
			if err := l.debugBoundary(ctx, DebugBoundary{Event: "BeforeToolCall", Step: step, Tool: call.Name, ToolCallID: call.ID}); err != nil {
				return l.exit(ctx, state, usage, debugFailureExit(err))
			}
			if call.Name == toolStartTask || call.Name == toolSpawnSubagent || call.Name == toolResumeSubagent {
				if err := l.debugBoundary(ctx, DebugBoundary{Event: "BeforeSubagentStart", Step: step, Tool: call.Name, ToolCallID: call.ID}); err != nil {
					return l.exit(ctx, state, usage, debugFailureExit(err))
				}
			}
			var refusal string
			switch {
			case sentinelRefusal != "":
				refusal = sentinelRefusal
			case i == cutIndex:
				refusal = "not executed: the reply reached the output token limit while this call was being written; send the call again"
			case argsErr != nil:
				refusal = "invalid tool arguments: " + argsErr.Error()
			}
			if call.Name == toolProbe {
				if probeSeen {
					refusal = "only one probe per assistant step"
				}
				probeSeen = true
			}
			// An earlier callback may have taken the last slot since this reply was stored.
			// Refuse before hooks, workflow observers or execution admission can run.
			if refusal == "" && !spend.reserveTool(opts.Budget) {
				refusal = fmt.Sprintf(toolBudgetExhaustedFormat, spend.ToolCalls)
			}
			if refusal != "" {
				rejected := protocol.ToolResult{OK: false, Content: toolErrorContent(refusal)}
				if opts.Interactive {
					batch.add(call, nil, rejected)
				}
				rejected.Content = clock.annotate(rejected.Content, time.Now())
				if _, err := l.persistOriginToolResult(ctx, sessionID, opts.RunID, wireCall, rejected, protocol.OriginToolNotStarted, nil, nil, nil, nil, nil, r); err != nil {
					return l.exit(ctx, state, usage, *storeExit(err))
				}
				// A refused receipt still occupies a slot in the settled exchange.
				// Do not store invalid or truncated arguments as dispatched arguments.
				record.ToolCalls = append(record.ToolCalls, toolCallRecord{ID: call.ID, Name: call.Name, OK: false})
				for _, point := range []string{"AfterToolCall", "ToolFailure"} {
					if err := l.debugBoundary(ctx, DebugBoundary{Event: point, Step: step, Tool: call.Name, ToolCallID: call.ID, Failed: true}); err != nil {
						return l.exit(ctx, state, usage, debugFailureExit(err))
					}
				}
				continue
			}
			// Earlier calls in this response can advance the workflow. Neither a pull
			// nor a convenience read may regain a capability lost since the request.
			offered := func(name string) bool {
				return containsTool(specs, name) && (r.wf == nil || r.wf.IsToolAllowed(name))
			}
			denied := !offered(wireCall.Name) || r.wf != nil && len(r.wf.WaitingHumanGates()) > 0 ||
				call.Name == toolset.ToolReadOutput && !offered(protocol.ToolBash)
			var methodSpec protocol.ToolSpec
			if extension {
				// Check both the request's original ceiling and the workflow now:
				// an earlier call in this reply may have changed the active action.
				registry, ok := l.Tools.(interface {
					ExtensionSpec(string) (protocol.ToolSpec, bool)
				})
				if ok {
					methodSpec, ok = registry.ExtensionSpec(call.Name)
				}
				denied = denied || !ok || stepGrant.restriction(call.Name) != "" || r.wf != nil && !r.wf.IsToolAllowed(call.Name)
			}
			var (
				toolResult       protocol.ToolResult
				images           []protocol.Image
				observedOverride *protocol.ToolResult
				receiptPreview   *string
				x                *execution
				post             *session.ExecutionResult
				marks            *session.ContextChange
				edges            []session.DerivedEdge
				cb               *callbackDispatcher
				// notStarted is set only by a branch that returns before admission or dispatch.
				notStarted bool
				// Lineage is extracted from the ORIGINAL result before any display compaction, hook
				// feedback, clock annotation or error preservation. It is persisted through the
				// existing session edges; incomplete extraction fails closed (ADR-0024 R6-F03).
				resultSourceSessions []string
				resultSourceComplete = true
			)
			if denied {
				content := "tool is not allowed in the current working set"
				if containsTool(deferredMCP, call.Name) && offered(toolSelectMCP) && (r.wf == nil || r.wf.IsToolAllowed(call.Name)) {
					content = "MCP tool not offered on this step. Use select_mcp with its name, then call it only if offered."
				}
				if replacement, ok := protocol.ReplacedToolName(call.Name); ok && containsTool(specs, replacement) {
					// A resumed session's history may still show the old name.
					content = toolErrorContent(fmt.Sprintf("tool %s was renamed to %s: call %s with the same arguments", call.Name, replacement, replacement))
				}
				toolResult = protocol.ToolResult{OK: false, Denied: true, Permission: "workflow", Content: content}
				notStarted = true
			} else {
				// Lifecycle hooks run before any admission or execution (spec §20). A deny answers the
				// call without running it; a mutable hook may replace arguments, never policy. Each
				// replacement is validated against the tool's schema before a later hook sees it, and
				// safety hooks decide the final arguments.
				originalArgs, sentinel := args, stage != nil
				validate := func(candidate map[string]any) error {
					if sentinel {
						_, err := prepareSentinelPatch(call.Name, mergeArgs(originalArgs, candidate))
						return err
					}
					if extension {
						return toolset.ValidateToolArgs(methodSpec, candidate)
					}
					if resolved, _ := toolset.ResolveExtension(call.Name, candidate); resolved != call.Name {
						return errors.New("a hook cannot turn a gateway request into an extension call")
					}
					spec, _ := toolSpecOf(specs, call.Name)
					return toolset.ValidateToolArgs(spec, candidate)
				}
				pre := l.runHook(ctx, sessionID, opts.RunID, verifyEventBeforeToolCall, HookRequest{
					Step: step, ToolCallID: call.ID, ToolName: call.Name, ToolArgs: observableArgs(stage, args), ValidateArgs: validate,
				})
				hookDenied := pre.Denied()
				if !hookDenied && pre.Args != nil {
					args = mergeArgs(args, pre.Args)
					if call.Name == toolProbe {
						args = cleanProbeArgs(args)
					}
					// The tool validated the model's arguments before the hook ran; a replacement is
					// validated again against the same schema, so a hook cannot authorize input the
					// tool itself refuses.
					if stage != nil {
						updated, err := prepareSentinelPatch(call.Name, args)
						if err != nil {
							hookDenied = true
						} else {
							stage = updated
						}
					} else if err := validate(args); err != nil {
						hookDenied = true
						pre = verify.Outcome{Decision: verify.DecisionDeny,
							Feedback: []string{"the hook's replacement arguments are invalid for this tool: " + err.Error()}}
					}
				}
				if !hookDenied && isEvalTool(call.Name) {
					evalPre := l.runHook(ctx, sessionID, opts.RunID, verifyEventBeforeEval, HookRequest{
						Step: step, ToolCallID: call.ID, ToolName: call.Name, ToolArgs: args,
					})
					if evalPre.Denied() {
						hookDenied, pre = true, evalPre
					}
				}
				if hookDenied {
					base := protocol.ToolResult{OK: false, Denied: true, Permission: "hook",
						Content: toolErrorContent("denied by a lifecycle hook")}
					observedCopy := base
					observedOverride = &observedCopy
					toolResult = base
					if stage == nil {
						toolResult.Content = appendHookFeedback(base.Content, hookFeedback(pre))
					}
					notStarted = true
				} else {
					// A side-effect tool runs only after its admission is durable (plan T1-S4). From here
					// until the result commits, a crash or cancellation leaves the execution admitted, and
					// Reconcile makes it outcome_unknown; it is never run again.
					tier := executionTierOf(call.Name, specs)
					if tier == tierNone && opts.RecordExperienceActions && callbackAllowedBuiltins[call.Name] {
						tier = tierAdmit
					}
					if tier != tierNone {
						var cause *ExitCause
						if stage != nil {
							call.Arguments = stage.Args // digest the exact post-guard operation
						}
						if x, cause = l.admitExecution(ctx, sessionID, opts, answered.RequestID, call, args, tier); cause != nil {
							spend.ToolCalls--
							if stage != nil {
								l.closeSentinelFailure(ctx, sessionID, opts.RunID, wireCall, nil, cause, r)
							}
							return l.exit(ctx, state, usage, *cause)
						}
					}
					dispatchCtx := ctx
					if (call.Name == toolSpawnSubagent || call.Name == toolStartTask) && x != nil {
						dispatchCtx = session.WithSpawnRef(ctx, session.SpawnRef{ParentRunID: opts.RunID, ParentEpoch: opts.RecoveryOwner.Epoch, ToolCallID: call.ID, ExecutionID: x.id})
					} else if call.Name == toolResumeSubagent && x != nil {
						ref := session.SpawnRef{ParentRunID: opts.RunID, ParentEpoch: opts.RecoveryOwner.Epoch, ToolCallID: call.ID, ExecutionID: x.id}
						dispatchCtx = session.WithParentResumeDispatch(ctx, ref, containsTool(specs, toolSpawnSubagent), l.delegationGranted(opts.Delegation) == DelegationIsolated && containsTool(specs, toolStartTask), opts.Budget)
					}
					var toolErr error
					toolStarted := time.Now()
					l.emit("tool.start", sessionID, map[string]any{"step": step, "toolCallId": call.ID, "name": call.Name, "args": observableArgs(stage, args)})
					if err := ctx.Err(); err != nil {
						cause := ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err}
						if stage != nil {
							l.closeSentinelFailure(ctx, sessionID, opts.RunID, wireCall, x, &cause, r)
						}
						return l.exit(ctx, state, usage, cause)
					}
					if stage != nil {
						toolResult = sentinelReceipt(ctx, l.Tools, stage, args, share)
					} else if call.Name == toolSelectMCP {
						if nextMCP != nil {
							toolResult.Content = toolErrorContent("only one MCP page per step")
						} else {
							var allowed func(string) bool
							if r.wf != nil {
								allowed = r.wf.IsToolAllowed
							}
							var reserved int
							toolResult, nextMCP, reserved = selectMCP(deferredMCP, answered.sentTools, args, allowed, share)
							remaining -= reserved
							share -= reserved
						}
					} else if call.Name == toolProbe {
						toolResult, marks, err = l.prepareProbe(ctx, sessionID, opts, r, seq, x.id, args, answered.Window)
						if err != nil {
							return l.exit(ctx, state, usage, *storeExit(err))
						}
					} else if call.Name == toolStartTask {
						toolResult = l.startTask(dispatchCtx, r, opts, args, answered.RequestID, time.Now().UTC())
						if ctx.Err() != nil {
							// Cancelled while starting: the call stays unanswered and the run ends. A child
							// that did start is still delivered through its relation.
							return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: ctx.Err()})
						}
					} else if isTaskTool(call.Name) {
						var cause *ExitCause
						toolResult, cause = l.executeTaskTool(ctx, r, call.Name, args, time.Now().UTC())
						if cause != nil {
							// Deciding a unit's checks was cancelled or failed: the call stays
							// unanswered and the run ends.
							return l.exit(ctx, state, usage, *cause)
						}
					} else {
						// The tool sees its call id (a job names the call that started it) and the time by
						// which it must be done (ADR-0019 §2); the run's own deadline stays the hard stop.
						toolCtx := protocol.WithToolCallID(dispatchCtx, call.ID)
						if call.Name == toolset.ToolWorkerSendMessage {
							toolCtx = toolset.WithWorkerMessageRequest(toolCtx, answered.RequestID)
						}
						toolCtx = toolset.WithTranscriptBudget(toolCtx, share, &receiptPreview)
						if pre.Args != nil {
							toolCtx = protocol.WithReplacedArgs(toolCtx)
						}
						if until, ok := clock.callDeadline(call.Name, args, opts.Interactive); ok {
							toolCtx = protocol.WithToolDeadline(toolCtx, until)
						}
						if call.Name == toolset.ToolUsageStatus && record.PricedUSD != nil {
							toolCtx = toolset.WithCurrentStepPrice(toolCtx, record.PromptTokens+record.CompletionTokens, *record.PricedUSD)
						}
						if offered(toolset.ToolReadOutput) {
							toolCtx = toolset.WithOutputReader(toolCtx)
						}
						if call.Name == jobWaitTool && (offered("job_output") || offered("job_status")) && !HasToolGuards(l.Hooks) {
							toolCtx = toolset.WithJobOutput(toolCtx)
						}
						cancelCallbacks := context.CancelFunc(func() {})
						if caller := l.toolCallback(sessionID, opts.RunID, answered.RequestID, step, call, specs, spend, opts.Budget, answered.Lineage); caller != nil {
							toolCtx, cancelCallbacks = context.WithCancel(toolCtx)
							toolCtx = protocol.WithToolCallback(toolCtx, caller)
							if d, ok := caller.(*callbackDispatcher); ok {
								cb = d
								if d.application {
									d.run = r
									d.stepTools = grant
								}
							}
						}
						toolCtx = x.bindContext(toolCtx)
						if strings.HasPrefix(call.Name, "mcp__") {
							spec, _ := toolSpecOf(specs, call.Name)
							toolCtx = bindMCPGrant(toolCtx, spec)
						}
						if call.CanReturnImages() {
							toolCtx = toolset.WithToolImages(toolCtx, call, imageSlots)
						}
						if wireCall.Name == toolset.ToolUseExtension && r.wf != nil {
							// Describe must not advertise or activate an action that
							// this step could not call, even after a transition.
							toolCtx = toolset.WithExtensionAllowlist(toolCtx, r.wf.EffectiveAllowlist(stepGrant.Allowlist))
						}
						if extension {
							wireArgs["params"] = args
						} else {
							wireArgs = args
						}
						toolResult, toolErr = l.Tools.Execute(toolCtx, wireCall.Name, wireArgs, func(output protocol.ToolOutput) {
							l.emit("tool.output", sessionID, map[string]any{"step": step, "toolCallId": call.ID, "name": call.Name, "stream": output.Stream, "chunk": output.Chunk})
						})
						cancelCallbacks()
						if cb != nil {
							cb.close()
						}
						if len(toolResult.Images) != 0 {
							var cost int
							images, cost = takeToolImages(call, &toolResult, toolErr, imageSlots, share, receiptPreview)
							imageSlots -= len(images)
							share -= cost     // optional hook advice may use only the space left over
							remaining -= cost // later calls are charged for the text separately
						}
						resultSourceSessions, resultSourceComplete = resultSessions(call.Name, sessionID, toolResult)
						if cb != nil && cb.stop != nil && (cb.stop.Kind == KindStorage || cb.stop.Kind == KindFenced) {
							// Its state/lineage transaction did not commit; never publish the
							// in-memory transition in the outer tool response.
							return l.exit(ctx, state, usage, *cb.stop)
						}
						if ctx.Err() != nil {
							// A returned editing receipt can be settled without replay. An admission
							// without one stays unanswered for Reconcile; bash keeps its stopped output.
							hasEditReceipt := false
							if x != nil && x.tier == tierFiles {
								_, hasEditReceipt = x.recorder.Receipt()
							}
							if call.Name == protocol.ToolBash || hasEditReceipt {
								if closeErr := l.closeStoppedCall(ctx, sessionID, opts.RunID, call, x, toolResult, toolErr, answered.RequestID, r); closeErr != nil {
									// The run was cancelled; its closing write failed. The cause stays the
									// cancellation the run really had (a cancelled run's storage error is the
									// cancellation, loop exit rule), and the failure is joined so it is reported
									// rather than hidden. The transcript keeps the gap Reconcile closes later.
									cause := ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: errors.Join(ctx.Err(), closeErr)}
									if errors.Is(context.Cause(ctx), ErrRunDeadline) {
										cause = ExitCause{Status: StatusInterrupted, Kind: KindDeadline, Err: errors.Join(ErrRunDeadline, closeErr)}
									}
									return l.exit(ctx, state, usage, cause)
								}
							}
							return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: ctx.Err()})
						}
						if toolErr != nil {
							toolResult.OK = false
							toolResult.Content = preserveErrorToolContent(toolResult.Content, toolErr)
						}
						if cb != nil {
							if notes, hadDirty := cb.dirtyPartialSummary(); len(notes) > 0 {
								toolResult.Content = appendNestedPartialPublication(toolResult.Content, notes)
								if hadDirty {
									toolResult.MutatesWorkspace = true
								}
							}
						}
						if toolResult.MutatesWorkspace {
							// A change to the workspace is a new obligation, whether or not the call succeeded.
							r.ts.Reopen(time.Now().UTC())
							r.mutated = true
						}
						if toolResult.MutatesWorkspace || call.Name == protocol.ToolBash {
							// An unchanged tree does not establish unchanged process or service state.
							r.view.mutation()
						}
					}
					clock.observeTool(call.Name, time.Since(toolStarted))
					if x != nil {
						post, edges = l.postExecutionWithResultLineage(ctx, x, toolResult, toolErr, answered.RequestID, answered.Lineage, resultSourceComplete)
					}
					if l.Checks != nil && stage == nil && ((x != nil && call.Name != "notebook_update" && call.Name != toolProbe && (x.tier != tierAdmit || !opts.RecordExperienceActions || !callbackAllowedBuiltins[call.Name])) || toolResult.MutatesWorkspace) {
						// Local reads and session notebook writes do not change the workspace.
						l.Checks.Mutated()
					}
				}
			}
			if notStarted {
				spend.ToolCalls-- // policy or hook refused the reserved call before dispatch
			}
			// Post hooks observe every call, a denied one included. Their feedback (and any pre-hook
			// denial feedback) is advice to the model, not tool output: the Workflow observes the
			// tool's real result without appended hook feedback (CORE-HOOK-WF-ID09).
			observed := toolResult
			if observedOverride != nil {
				observed = *observedOverride
			}
			if isEvalTool(call.Name) {
				evalPost := l.runHook(ctx, sessionID, opts.RunID, verifyEventAfterEval, HookRequest{
					Step: step, ToolCallID: call.ID, ToolName: call.Name, ToolArgs: args, ToolResult: &toolResult,
				})
				if feedback := evalPost.FeedbackText(); feedback != "" {
					toolResult.Content = appendHookFeedback(toolResult.Content, feedback)
				}
			}
			var postHook verify.Outcome
			if stage == nil {
				postHook = l.runHook(ctx, sessionID, opts.RunID, verifyEventAfterToolCall, HookRequest{
					Step: step, ToolCallID: call.ID, ToolName: call.Name, ToolArgs: args, ToolResult: &toolResult,
				})
			}
			if receiptPreview != nil {
				toolResult.Content = *receiptPreview // observed still holds the native receipt
			}
			if feedback := postHook.FeedbackText(); feedback != "" {
				// Optional advice may not displace a visible read or a receipt.
				if advised := postToolFeedback(ctx, call.Name, toolResult.Content, feedback); window.Estimate(advised) <= share {
					toolResult.Content = advised
				}
			}
			end := map[string]any{"step": step, "toolCallId": call.ID, "name": call.Name, "ok": toolResult.OK, "denied": toolResult.Denied}
			if x != nil {
				end["executionId"], end["outcome"], end["coverage"], end["snapshotNanos"] = x.id, string(post.Outcome), string(post.Coverage), x.snapshot.Nanoseconds()
			}
			var workflowTransition, workflowDenied bool
			// Application actions were already observed and committed individually.
			// Observing the wrapper again would apply one action to a later Workflow stage.
			// A decision request or proposal is never Workflow evidence.
			if stage == nil && (cb == nil || !cb.application) {
				var wfErr error
				workflowTransition, workflowDenied, wfErr = l.observeWorkflow(ctx, r, sessionID, opts.RunID, step, call.Name, args, observed)
				if wfErr != nil {
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindConfig, Err: wfErr})
				}
			}
			// The Task State change this result caused commits with its row (design §4.4), with the
			// edges of the entries it wrote and of the sessions a subagent or thread tool carried (T1-S5, T3-S1).
			change, err := r.change(taskstate.ReasonToolPrefix + call.Name)
			if err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
			}
			if change != nil {
				before, err := taskstate.Decode(0, r.saved)
				if err != nil {
					return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
				}
				edges = append(edges, modelStateEdges(before, change.Next, answered.RequestID, answered.Lineage)...)
			}
			edges = append(edges, l.sessionSourceEdges(ctx, call, answered.RequestID, answered.Lineage, resultSourceSessions, resultSourceComplete)...)
			if opts.Interactive {
				if change != nil || workflowTransition || marks != nil || len(images) != 0 || stage != nil {
					batch.skip = true
				}
				batch.add(call, args, observed)
			}
			toolResult.Content = clock.annotate(toolResult.Content, time.Now())
			origin := ""
			if notStarted {
				origin = protocol.OriginToolNotStarted
			}
			var effect *session.SentinelStage
			if stage != nil && !notStarted && toolResult.OK && !workflowDenied {
				effect = stage
			}
			messageSeq, err := l.persistOriginToolResult(ctx, sessionID, opts.RunID, wireCall, toolResult, origin, change, post, edges, marks, effect, r, images...)
			if err != nil {
				cause := storeExit(err)
				if effect != nil {
					l.closeSentinelFailure(ctx, sessionID, opts.RunID, wireCall, x, cause, r)
				}
				return l.exit(ctx, state, usage, *cause)
			}
			if effect != nil {
				switch effect.Tool {
				case toolset.ToolShowCard:
					pending = kindCardPending
				case toolset.ToolReportContractDrift:
					pending = "contract_drift"
				case toolset.ToolWorkspaceDispatch:
					pending = kindDispatchPending
				}
			}
			if stage != nil {
				// The result commit itself is the operation. Do not report a
				// staged card to observers before the transaction has committed.
				l.runHook(ctx, sessionID, opts.RunID, verifyEventAfterToolCall, HookRequest{
					Step: step, ToolCallID: call.ID, ToolName: call.Name, ToolResult: &toolResult,
				})
			}
			marksChanged = marksChanged || marks != nil
			if l.MoveLight != nil && !notStarted && toolResult.OK && !toolResult.Denied {
				r.focusTool(seq, call.Name, args)
			}
			if len(images) != 0 {
				// The commit appended a text-only row. Only its run-local copy carries pixels.
				r.attachToolImages(images)
			}
			l.emit("tool.end", sessionID, end)
			if cb != nil && cb.stop != nil {
				return l.exit(ctx, state, usage, *cb.stop)
			}
			if workflowDenied {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: "hook_denied", Err: errors.New("workflow transition denied by lifecycle hook")})
			}
			l.checkpoint(sessionID, "agent.safe", map[string]any{
				"phase":      "tool_result",
				"step":       step,
				"toolCallId": call.ID,
				"tool":       call.Name,
				"messageSeq": messageSeq,
				"ok":         toolResult.OK,
				"denied":     toolResult.Denied,
			})
			points := []string{"AfterToolCall"}
			if toolResult.Denied {
				points = append(points, "PermissionDenied")
			} else if !toolResult.OK {
				points = append(points, "ToolFailure")
			}
			if workflowTransition {
				l.runHook(ctx, sessionID, opts.RunID, verify.EventAfterWorkflowTransition, HookRequest{Step: step, Detail: map[string]any{"action": r.wf.CurrentAction}})
				points = append(points, "WorkflowTransition")
			}
			for _, point := range points {
				if err := l.debugBoundary(ctx, DebugBoundary{Event: point, Step: step, Tool: call.Name, ToolCallID: call.ID, Failed: !toolResult.OK, Denied: toolResult.Denied}); err != nil {
					return l.exit(ctx, state, usage, debugFailureExit(err))
				}
			}
			if cb != nil && (len(cb.journal.Entries) > 0 || cb.journal.Dropped > 0) {
				// Nested calls have no tool call of their own: a bounded journal replaces unmatched rows.
				l.checkpoint(sessionID, "agent.callbacks", map[string]any{
					"step": step, "toolCallId": call.ID, "tool": call.Name, "journal": cb.journal,
				})
			}
			record.ToolCalls = append(record.ToolCalls, toolCallRecord{ID: call.ID, Name: call.Name, Args: observableArgs(stage, args), OK: toolResult.OK, Denied: toolResult.Denied})
		}
		if err := r.refreshGroupMutation(ctx, l.Store, sessionID, seq); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		if r.mutations[seq] != MutationNone {
			r.view.mutation()
		}
		// Settlement is atomic per receipt. Change the view only after all siblings settle.
		if nextMCP != nil {
			selectedMCP = nextMCP
		}
		if marksChanged {
			if err := l.refreshMarks(ctx, sessionID, opts, r); err != nil {
				return l.exit(ctx, state, usage, *storeExit(err))
			}
		}
		if err := l.flush(ctx, sessionID, r, taskstate.ReasonStep); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		record.Workflow = workflowSummary(r.wf)
		record.TaskState = r.ts.Version
		if err := l.recordStep(ctx, sessionID, step, record, &opts); err != nil {
			return l.exit(ctx, state, usage, ExitCause{Status: StatusFailed, Kind: KindStorage, Err: err})
		}
		l.checkpoint(sessionID, "agent.safe", map[string]any{
			"phase":    "step_complete",
			"step":     step,
			"nextStep": step + 1,
		})
		if pending != "" {
			if err := ctx.Err(); err != nil {
				return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: err})
			}
			return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: pending})
		}
		if opts.Interactive {
			r.repetition.settle(&batch)
		}
	}
	return l.exit(ctx, state, usage, ExitCause{Status: StatusInterrupted, Kind: KindMaxSteps, Err: fmt.Errorf("agent reached max steps: %d", opts.MaxSteps)})
}

// recordStep appends the step record and, once the first one of the run is written, drops the
// Start's decisions from opts: only the first step record carries them.
func (l *Loop) recordStep(ctx context.Context, sessionID string, step int64, record stepRecord, opts *Options) error {
	if err := l.Store.AppendStep(ctx, sessionID, step, record); err != nil {
		return err
	}
	opts.Decisions = nil
	return nil
}

// applyInbox applies the host inputs queued since the last read (ADR-0006 D1′): one Task State version
// with reason "user" that also consumes the queued edits, the free-text steers behind a decision the
// host made while the run worked, and the root's pushed worker messages. Edits never touch the workflow
// or work units. It reports whether anything was applied.
func (l *Loop) applyInbox(ctx context.Context, sessionID string, r *run) (bool, error) {
	edits, err := l.Store.InboxEdits(ctx, sessionID)
	if err != nil {
		return false, err
	}
	if len(edits) == 0 {
		return false, nil
	}
	before := r.ts.Clone()
	r.ts.Apply(edits)
	change := &TaskStateChange{Reason: taskstate.ReasonUser, Next: r.ts, InboxThrough: edits[len(edits)-1].Seq, Edges: HostStateEdges(before, r.ts)}
	if err := l.putTaskState(ctx, sessionID, r, change); err != nil {
		return false, err
	}
	r.repetition.reset() // an inbox edit changes Task State without necessarily adding a row
	if before.WorkingTokens != r.ts.WorkingTokens {
		// Every route's old hold was selected under the prior working limit.
		// Keep the physical transcript, retry ceilings and durable floor.
		r.windowStarts = nil
		r.prior = answeredHistory{}
	}
	if r.view.validityTokens() != 0 {
		r.view.changed = true // an inbox edit can retire a previously cited entry
	}
	l.emit("task_state.edits_applied", sessionID, map[string]any{"version": r.ts.Version, "edits": len(edits)})
	return true, nil
}

// latchEvidence applies the evidence rule to the run's state when a run completes (ADR-0006 D2): an
// open thread with no obligation left and positive acceptance evidence becomes done. Evidence that
// cannot be read latches nothing. The caller writes the change.
func (l *Loop) latchEvidence(ctx context.Context, sessionID string, r *run) {
	ev := taskstate.Evidence{}
	if l.Evidence != nil {
		var err error
		if ev, err = l.Evidence(ctx); err != nil {
			l.emit("task_state.evidence_unavailable", sessionID, map[string]any{"error": err.Error()})
			return
		}
	}
	if r.wf != nil {
		ev.Workflow, ev.WorkflowCanFinish, ev.GatePending = true, r.wf.CanFinish(), len(r.wf.PendingGates()) > 0
	}
	if r.ts.AutoDone(ev, time.Now().UTC()) {
		l.emit("task_state.resolved", sessionID, map[string]any{"state": r.ts.Resolution.State, "by": r.ts.Resolution.By})
	}
}

// flush writes the run's unsaved Task State on its own, if any.
func (l *Loop) flush(ctx context.Context, sessionID string, r *run, reason string) error {
	change, err := r.change(reason)
	if err != nil || change == nil {
		return err
	}
	return l.putTaskState(ctx, sessionID, r, change)
}

// putTaskState writes change on its own; the run's state then carries the stored version.
func (l *Loop) putTaskState(ctx context.Context, sessionID string, r *run, change *TaskStateChange) error {
	version, err := l.Store.PutTaskState(ctx, sessionID, *change)
	if err != nil {
		return err
	}
	r.stored(change, version)
	l.emit("task_state.changed", sessionID, map[string]any{"version": version, "reason": change.Reason})
	return nil
}

// takeToolImages detaches pixels before hooks, lineage or execution settlement see
// the result. Enforce the grant and budget even for custom Tools implementations.
func takeToolImages(call protocol.ToolCall, result *protocol.ToolResult, toolErr error, slots, share int, preview *string) ([]protocol.Image, int) {
	images := result.Images
	result.Images = nil
	if toolErr != nil || !result.OK || result.Denied || result.Interrupted || len(images) > slots ||
		!call.CanReturnImages() || protocol.ValidateImages(images) != nil {
		return nil, 0
	}
	cost := window.Estimate(protocol.ToolImageMessage(call.Name, call.ID, images))
	text := result.Content
	if preview != nil {
		text = *preview
	}
	if cost+window.Estimate(text) > share {
		return nil, 0
	}
	return images, cost
}

// persistOriginToolResult commits a tool row with the given origin: OriginToolNotStarted only for a call a pre-dispatch branch
// refused, and empty for every row a tool produced, including one that reported itself denied after running.
func (l *Loop) persistOriginToolResult(ctx context.Context, sessionID, runID string, call protocol.ToolCall, result protocol.ToolResult, origin string, change *TaskStateChange, post *session.ExecutionResult, edges []session.DerivedEdge, marks *session.ContextChange, stage *session.SentinelStage, r *run, images ...protocol.Image) (int64, error) {
	row := protocol.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: result.Content, Origin: origin}
	var digests []string
	for _, img := range images {
		d, err := session.ImageDigest(img)
		if err != nil {
			return 0, err
		}
		digests = append(digests, d)
	}
	seq, version, err := l.Store.CommitToolResult(ctx, ToolResultCommit{ToolImageDigests: digests, SessionID: sessionID, RunID: runID, Message: row, OK: &result.OK, Change: change, Context: marks, Sentinel: stage, Execution: post, Edges: edges})
	if err != nil {
		return 0, err
	}
	r.appendRow(seq, row)
	if change != nil {
		r.stored(change, version)
		l.emit("task_state.changed", sessionID, map[string]any{"version": version, "reason": change.Reason})
	}
	return seq, nil
}

// closeStoppedCall answers the call a cancelled or expired run stopped mid-execution: one tool row with
// the interrupted result, and, for an admitted call, its execution settled outcome_unknown in the same
// transaction. It runs without the run's cancellation and is bounded like the terminal write, so a run
// that is cancelled ends with a paired transcript and a terminal execution; Reconcile then finds no gap
// to close at the next Start (ADR-0018).
//
// A failed write is returned, never swallowed: the caller reports it with the run's exit, and the
// transcript keeps the gap Reconcile closes at the next Start.
func (l *Loop) closeStoppedCall(ctx context.Context, sessionID, runID string, call protocol.ToolCall, x *execution, result protocol.ToolResult, toolErr error, requestID string, r *run) error {
	content := session.InterruptedToolResult
	if x != nil && x.tier == tierFiles && toolErr != nil {
		content = preserveErrorToolContent(result.Content, toolErr)
	} else if toolErr == nil && strings.TrimSpace(result.Content) != "" {
		content = result.Content
	}
	row := protocol.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: content, Origin: protocol.OriginToolInterrupted}
	var post *session.ExecutionResult
	var edges []session.DerivedEdge
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if x != nil && x.tier == tierFiles {
		post, edges = l.postExecutionWithResultLineage(writeCtx, x, result, toolErr, requestID, false, false)
	} else if x != nil {
		post = &session.ExecutionResult{ExecutionID: x.id, Outcome: session.OutcomeUnknown, Coverage: session.CoverageUnavailable}
	}
	failed := false
	seq, _, err := l.Store.CommitToolResult(writeCtx, ToolResultCommit{SessionID: sessionID, RunID: runID, Message: row, OK: &failed, Execution: post, Edges: edges})
	if err != nil {
		l.emit("tool.end", sessionID, map[string]any{"toolCallId": call.ID, "name": call.Name, "ok": false, "stopped": true, "error": err.Error()})
		return fmt.Errorf("persist the interrupted result of call %s: %w", call.ID, err)
	}
	r.appendRow(seq, row)
	end := map[string]any{"toolCallId": call.ID, "name": call.Name, "ok": false, "stopped": true, "interrupted": true}
	if x != nil {
		end["executionId"], end["outcome"] = x.id, string(session.OutcomeUnknown)
	}
	l.emit("tool.end", sessionID, end)
	return nil
}

func (l *Loop) checkpoint(sessionID, reason string, payload any) {
	store, ok := l.Store.(CheckpointStore)
	if !ok {
		return
	}
	if err := store.AppendCheckpoint(context.Background(), sessionID, reason, payload); err != nil {
		l.emit("checkpoint.error", sessionID, map[string]any{"reason": reason, "error": err.Error()})
		return
	}
	l.emit("checkpoint.saved", sessionID, map[string]any{"reason": reason})
}

// finishTimeout bounds the terminal write, which runs without the run's cancellation.
const finishTimeout = 5 * time.Second

// finish persists the terminal status, ExitCause, final text and usage in one
// store update. It ignores the run's cancellation (a cancelled run must still be
// able to record that it was cancelled) and is bounded by its own timeout.
func (l *Loop) finish(ctx context.Context, state SessionState, usage protocol.Usage, cause ExitCause, final *string, abandon *session.ContextChange) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	status := cause.Status
	patch := SessionPatch{Status: &status}
	// An early Get failure (including cancellation) did not load the cumulative counters.
	if state.Status == StatusRunning {
		patch.Usage = &usage
	}
	if cause.Status == StatusCompleted {
		patch.Final = final
		patch.Abandon = abandon
		patch.ClearError = true
	} else {
		patch.Error = cause.errorData(time.Now())
	}
	err := l.Store.Update(ctx, state.ID, patch)
	// A store that rejects even structural closes at a fence can still
	// persist the accepted answer. Never retry a mixed or unrelated error.
	if patch.Abandon != nil && err == session.ErrFenced && ctx.Err() == nil {
		patch.Abandon = nil
		return l.Store.Update(ctx, state.ID, patch)
	}
	return err
}

// finishFailure reports a run whose terminal write failed. The row still says
// "running"; the next Start overwrites it. The cause is kept in the returned error.
func finishFailure(state SessionState, usage protocol.Usage, cause ExitCause, err error) (Result, error) {
	failure := fmt.Errorf("persist %s exit: %w", cause.Status, err)
	return Result{SessionID: state.ID, Status: state.Status, Usage: usage}, errors.Join(cause.returnErr(), failure)
}

// outputLimitExit ends a run whose reply, without a tool call, was cut at the output token limit.
func outputLimitExit(response protocol.ProviderResponse) ExitCause {
	return ExitCause{Status: StatusInterrupted, Kind: KindOutputLimit,
		Err: fmt.Errorf("the model reply reached the output token limit (%d completion tokens) without a tool call or a finished answer", response.Usage.CompletionTokens)}
}

// exit ends the run with an interrupted or failed cause: finish, then the
// terminal event. A storage or provider error that arrives with the run context
// already cancelled is the cancellation, not a failure; a cancellation caused by
// the run's deadline is KindDeadline.
func (l *Loop) exit(ctx context.Context, state SessionState, usage protocol.Usage, cause ExitCause) (Result, error) {
	if ctx.Err() != nil && (cause.Kind == KindCancelled || cause.Kind == KindStorage || strings.HasPrefix(cause.Kind, "provider:")) {
		if errors.Is(context.Cause(ctx), ErrRunDeadline) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cause = ExitCause{Status: StatusInterrupted, Kind: KindDeadline, Err: ErrRunDeadline}
		} else if stopped := controlledStop(ctx); stopped != nil {
			cause = ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: stopped}
		} else if cause.Kind != KindCancelled {
			cause = ExitCause{Status: StatusInterrupted, Kind: KindCancelled, Err: ctx.Err()}
		}
	}
	if err := l.finish(ctx, state, usage, cause, nil, nil); err != nil {
		return finishFailure(state, usage, cause, err)
	}
	message := ""
	if cause.Err != nil {
		message = cause.Err.Error()
	}
	runID := runIDFrom(ctx)
	// Exit hooks observe an event that already happened. They get a context that is not the run's
	// own: the run's cancellation or deadline is what ended it, so a hook on that context could
	// never do its work. It is bounded, and it still ends when the host cancels the session.
	hookCtx, cancelHook := context.WithTimeout(context.WithoutCancel(ctx), exitHookTimeout)
	defer cancelHook()
	switch {
	case cause.Kind == KindDeadline:
		l.observeExitHook(hookCtx, state.ID, runID, verifyEventOnTimeout, exitHookDetail(cause.Kind, message, time.Now()))
	case cause.Status == StatusInterrupted && cause.Kind == KindCancelled:
		l.observeExitHook(hookCtx, state.ID, runID, verifyEventOnCancel, exitHookDetail(cause.Kind, message, time.Now()))
	case cause.Kind == kindCardPending || cause.Kind == kindDispatchPending:
		// The Home decides after teardown. This is neither failure nor cancellation.
	case cause.Status == StatusFailed || cause.Status == StatusInterrupted:
		// Every other ending that is not a completion — max steps, an exhausted verification gate, a
		// budget limit, an empty reply — is a failure of the run to finish its task, and its exit
		// hooks observe it.
		l.observeExitHook(hookCtx, state.ID, runID, verifyEventOnFailure, exitHookDetail(cause.Kind, message, time.Now()))
	}
	l.observeExitHook(hookCtx, state.ID, runID, verifyEventOnClose, exitHookDetail(cause.Kind, message, time.Now()))
	event := "session.interrupted"
	if cause.Status == StatusFailed {
		event = "session.failed"
	}
	l.emit(event, state.ID, map[string]any{"kind": cause.Kind, "error": message})
	return Result{SessionID: state.ID, Status: cause.Status, ExitKind: cause.Kind, Usage: usage}, cause.Err
}

// panicExit turns a panic in the run into failed/panic. A panic before the
// session row became "running" has nothing to finalize and only becomes an error.
// Like every exit, the terminal event follows Finish; it also carries the stack.
func (l *Loop) panicExit(ctx context.Context, started bool, state SessionState, usage protocol.Usage, recovered any) (Result, error) {
	err := fmt.Errorf("panic: %v", recovered)
	if !started {
		return Result{}, err
	}
	stack := string(debug.Stack())
	cause := ExitCause{Status: StatusFailed, Kind: KindPanic, Err: err}
	if err := l.finish(ctx, state, usage, cause, nil, nil); err != nil {
		return finishFailure(state, usage, cause, err)
	}
	hookCtx, cancelHook := context.WithTimeout(context.WithoutCancel(ctx), exitHookTimeout)
	defer cancelHook()
	l.observeExitHook(hookCtx, state.ID, runIDFrom(ctx), verifyEventOnFailure, exitHookDetail(cause.Kind, err.Error(), time.Now()))
	l.observeExitHook(hookCtx, state.ID, runIDFrom(ctx), verifyEventOnClose, exitHookDetail(cause.Kind, err.Error(), time.Now()))
	l.emit("session.failed", state.ID, map[string]any{"kind": cause.Kind, "error": err.Error(), "stack": stack})
	return Result{SessionID: state.ID, Status: cause.Status, Usage: usage}, err
}

// preserveToolArguments stores arguments that are not valid JSON, or are a JSON
// string, as a JSON string holding the raw text, so the assistant row can be stored
// and a stored JSON string always means "the model's raw text": adapters send that
// text back unchanged. For other JSON, use the same RawMessage encoding as the
// durable assistant row. Adapters replay arguments as text: a space or HTML
// escape changing on resume would invalidate everything after the first call.
func preserveToolArguments(calls []protocol.ToolCall) []protocol.ToolCall {
	var out []protocol.ToolCall
	for i, call := range calls {
		var stored json.RawMessage
		if len(call.Arguments) == 0 {
			// The parser and wire treat an absent argument list as an empty
			// object, whereas encoding a nil RawMessage would store null.
			stored = json.RawMessage(`{}`)
		} else {
			// Encode once at admission, not on every replay of growing history.
			// A map round trip would reorder keys and lose number literals.
			encoded, err := json.Marshal(call.Arguments)
			if err != nil || encoded[0] == '"' {
				stored, _ = json.Marshal(string(call.Arguments))
			} else if bytes.Equal(encoded, call.Arguments) {
				continue
			} else {
				stored = encoded
			}
		}
		if out == nil {
			out = append([]protocol.ToolCall(nil), calls...)
		}
		out[i].Arguments = stored
	}
	if out == nil {
		return calls
	}
	return out
}

// parseToolArguments decodes tool call arguments, which must be a JSON object.
// Every other top-level value (null, string, number, boolean, array) is rejected,
// including the JSON string preserveToolArguments stores for raw text.
func parseToolArguments(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var args map[string]any
	// A null decodes into a nil map without an error.
	if err := json.Unmarshal(raw, &args); err != nil || args == nil {
		return map[string]any{}, errors.New("the arguments were not a JSON object; send one valid JSON object")
	}
	return args, nil
}

func toolErrorContent(message string) string {
	raw, _ := json.Marshal(map[string]string{"error": message})
	return string(raw)
}

func (l *Loop) emit(kind, sessionID string, data map[string]any) {
	if l.Emit != nil {
		l.Emit(Event{Type: kind, SessionID: sessionID, Data: data})
	}
}

func workflowSummary(wf *workflow.Runtime) any {
	if wf == nil {
		return nil
	}
	return wf.Summary()
}

func toolNames(specs []protocol.ToolSpec) []string {
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, spec.Name)
	}
	return out
}

func containsTool(specs []protocol.ToolSpec, name string) bool {
	for _, spec := range specs {
		if spec.Name == name {
			return true
		}
	}
	return false
}

func addUsage(total *protocol.Usage, value protocol.Usage) {
	total.AccumulateTokens(value)
}
