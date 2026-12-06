package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

var (
	ErrNoWorkspace = errors.New("no workspace is open")
	// ErrWorkspaceChanged reports that the open workspace switched or closed while a multi-step
	// operation (such as worktree preflight -> session create -> worktree attach) was in flight (R3 E).
	ErrWorkspaceChanged = errors.New("workspace changed during operation")
	// ErrDeleteTargetStale refuses a DeleteSession or RemoveSessionWorktree call whose bound
	// workspace, generation, operation, inspection token, Host/Engine owner, or checkout path no
	// longer matches the active workspace state (R3-SOL-07). Zero mutating Host calls are issued.
	ErrDeleteTargetStale = errors.New("delete/remove target no longer matches active workspace or inspected checkout")
	// ErrRunHeld means another Engine (this process or another) owns the session's
	// run. Start wrote nothing; the UI shows "running elsewhere".
	ErrRunHeld       = lcx.ErrRunHeld
	ErrInvalidPolicy = errors.New("invalid agent policy")
	ErrArchiveActive = errors.New("cannot archive an active agent run")
	// ErrGoalTooLarge refuses, before anything is written, a new thread whose text Core could not carry
	// through the Host (HB-D11). Nothing was created.
	ErrGoalTooLarge = errors.New("the message is larger than Core accepts")
	// ErrUntrustedWorkspace is Core's refusal to use a project input (an MCP server, project skills,
	// project instructions) of a workspace the user has not trusted (ADR-0013). Nothing was started
	// and nothing was written; the UI offers to trust the workspace instead of showing the raw error.
	ErrUntrustedWorkspace = lcx.ErrUntrustedWorkspace
)

type Runtime struct {
	mu         sync.RWMutex
	engine     *lcx.Engine
	supervisor *lcx.RunSupervisor
	// workspace is the open project's canonical path as Core describes it (workspace.describe), never the
	// spelling it was opened by: every Desktop-side path (configuration, trust, context, Finder, checkout
	// root, terminals) stays on the project that was opened even when that spelling was an alias that later
	// points elsewhere (HB-D12, HBS08-NEON-F02).
	workspace string
	// lifecycle serializes OpenWorkspace and Close, so two opens cannot both decide they replace the
	// same project. It is never held by a run or a Host call.
	lifecycle sync.Mutex
	// generation counts the engines this Runtime installed; an open that kept the running project does
	// not change it (Generation).
	generation uint64
	// activeHandoffs counts in-flight Hub handoff commands on the current supervisor (R3 A4). While a
	// handoff is active, the source run may have stopped before the target run is admitted (ActiveRuns == 0);
	// a same-project debug rebuild must treat activeHandoffs > 0 as busy so it never closes the supervisor
	// mid-handoff. Cross-project switches and Close still proceed immediately under r.mu.Lock().
	activeHandoffs int
	// host serves the Stable Host Contract over engine and supervisor (DT-04b); it is opened and
	// closed with them and never owns a runtime of its own.
	host                       *hostAdapter
	ownerCancel                context.CancelFunc
	beforeOwnerCommit          func()
	activateScheduler          func(context.Context, *lcx.Engine) error
	schedulerActivationUnknown bool
	// eventKnown reports the event types the Hub stream handles (desktopKnowsEvent when nil); a test
	// narrows it to drive a type this Desktop does not understand through a real Core.
	eventKnown func(eventType string) bool
	// debugDiscover is the app's "find this Mac's debuggers" setting; debugSource is what the open
	// project's debugger was configured from (module-4-debug DESIGN §3.1).
	debugDiscover bool
	debugSource   string
	// credentials is Core's file-backed secret store behind {secret:NAME} provider references. It is set
	// once, before the Runtime opens a workspace (New, or a test), and never changed: the provider factory
	// reads it without r.mu (HB-D09).
	credentials credentialStore
	// agentsMu serializes read-modify-write of the Core agent catalog in the global file, and the
	// one-time import of the retired agents.json.
	agentsMu sync.Mutex
	// presentationMu serializes this process's session presentation writes (UpdateSessionUI, V12-01).
	presentationMu sync.Mutex
	// presentationWriteHook, when set by a test, runs inside presentationMu before the write.
	presentationWriteHook func(SessionUIPatch)
	// providerHook, when set by a test, runs as Core asks the provider factory for a run's client: inside
	// the Start's Host call, before the credential resolver is built (HB-D09).
	providerHook func()
	// debugRebuildHook, when set by a test, runs during a same-project debug rebuild after the candidate
	// Engine/Host is built and right before acquiring r.mu.Lock() to swap (SR-01).
	debugRebuildHook func()
	// attachWorktreeHook, when set by a test, replaces engine.AttachWorktree in CreateSessionWithRuntime
	// to exercise post-write worktree provisioning failure (SR-06). Nil in production.
	attachWorktreeHook func(ctx context.Context, sessionID, base string) error
	// worktreeCreateStageHook, when set by a test, runs at named boundaries ("after_preflight",
	// "after_create") inside CreateSessionWithRuntime to verify workspace-switch isolation (R3 E). Nil in production.
	worktreeCreateStageHook func(stage string)
	// inspectionMu guards immutable InspectSessionWorktree owner bindings for the active workspace
	// generation (R3-SOL-07). Lock order is always r.mu -> inspectionMu. Cleared on switch/rebuild/Close.
	inspectionMu        sync.Mutex
	inspectionSeq       uint64
	worktreeInspections map[string]worktreeInspectionRecord
	// deleteDispatchHook, when set by a test, fires immediately before h.client.DeleteSession or
	// engine.RemoveSessionWorktree executes (after target-binding validation passes). Nil in production.
	deleteDispatchHook func(op, workspace string, generation uint64, sessionID string)
}

type Health = lcx.Health
type Message = lcx.Message
type ShellResult = lcx.ShellResult
type Event = lcx.Event
type SearchResult = lcx.SearchResult
type FileResult = lcx.FileResult
type GitStatus = lcx.GitStatus
type GitDiff = lcx.GitDiff
type GitActionResult = lcx.GitActionResult
type SessionUIPatch = lcx.SessionUIPatch

type AgentConfig struct {
	ModelRef string `json:"modelRef,omitempty"`
	// Effort is one of Core's five levels, "auto" (Core classifies each turn and resolves one level
	// before its first request), or "" for the configured default. Core validates it per model; the
	// bridge refuses an unknown string before the run starts.
	Effort              string   `json:"effort,omitempty"`
	Policy              string   `json:"policy,omitempty"`
	MaxSteps            int      `json:"maxSteps,omitempty"`
	MaxToolCallsPerStep int      `json:"maxToolCallsPerStep,omitempty"`
	ToolDenylist        []string `json:"toolDenylist,omitempty"`
	MaxTokens           int      `json:"maxTokens,omitempty"`
	Temperature         *float64 `json:"temperature,omitempty"`
	// Delegation is the thread's grant for start_task: "" or none, propose, isolated (ADR-0006 D4).
	// Core validates it and enforces it; Desktop only passes the user's choice. The thread's agent
	// caps it further (ADR-0009), so this is the grant, never the effective authority.
	Delegation string `json:"delegation,omitempty"`
	// Agent names the Core catalog agent the turn runs (ADR-0009). Empty keeps the session's pinned
	// agent, or pins "agent" on a session that has none. Switching agent re-pins the model to the
	// agent's first model unless ModelRef names one in the same Start. The agent's instructions and
	// ceilings are Core's: the frontend names an agent, it never sends their text.
	Agent string                 `json:"agent,omitempty"`
	Debug *lcx.AgentDebugOptions `json:"debug,omitempty"`
}

// WorkspaceState is the open project as the page first shows it, read through the Host (DT-04 GetState,
// MIGRATED_HOST): Workspace is Core's canonical workspace path (workspace.describe), Sessions the first
// page of session rows (SessionsMore when Core has more), ActiveRuns the runs this server observes
// (ActiveRunsTruncated when Core bounded the list). Both lists are [] when empty, never null. Core's
// storage health is not part of it: GetHealth reads it separately (the registered Embedded read, CR-14).
type WorkspaceState struct {
	Workspace                  string      `json:"workspace"`
	WorkspaceGeneration        uint64      `json:"workspaceGeneration,omitempty"`
	Sessions                   []Session   `json:"sessions"`
	SessionsMore               bool        `json:"sessionsMore,omitempty"`
	ActiveRuns                 []ActiveRun `json:"activeRuns"`
	ActiveRunsTruncated        bool        `json:"activeRunsTruncated,omitempty"`
	HostAPI                    string      `json:"hostApi,omitempty"`
	SchedulerActivationUnknown bool        `json:"schedulerActivationUnknown,omitempty"`
}

// ActiveRun is a run the Host observes: its session, run id and session epoch, and whether a stop was
// requested. The run's end is reported by Core's session status and events, not by this entry.
type ActiveRun struct {
	SessionID       string `json:"sessionId"`
	RunID           string `json:"runId"`
	SessionEpoch    string `json:"sessionEpoch"`
	CancelRequested bool   `json:"cancelRequested,omitempty"`
}

// stateSessionPage is how many session rows the workspace state carries: the page's live window.
const stateSessionPage = 100

func New() *Runtime {
	r := &Runtime{}
	if store, err := defaultCredentialStore(); err == nil {
		r.credentials = store
	}
	return r
}

// providerFactory builds each run's provider client through Core's package dispatcher, so the
// provider's own wire protocol (openai-compatible or anthropic-messages) is honored and
// {secret:NAME} references resolve from the credential store instead of the environment only.
// It is what runtime.Options.ProviderFactory exists for; Core's default factory would stay
// environment-only.
func (r *Runtime) providerFactory(m config.ResolvedModel) (protocol.Provider, error) {
	if r.providerHook != nil {
		r.providerHook()
	}
	return provider.FromModel(m, provider.Options{Credentials: r.credentialResolver()})
}

// credentialResolver returns the resolver over the credential store. Runs, the picker's
// availability, connection tests and model discovery all read {secret:NAME} references through
// it; {env:NAME} references never consult it. A Runtime whose default store path could not be
// resolved has none: every secret reference reports unset, and saving one fails.
//
// It takes no lock (HB-D09). Core builds a run's provider inside execution.startIntent, and the Start
// holds r.mu's read lock for the Host call; a second read lock taken here would deadlock against a
// workspace switch or shutdown that queued for the write lock between the two (Go's RWMutex lets no new
// reader in while a writer waits). credentials never changes once the Runtime is in use.
func (r *Runtime) credentialResolver() credentialResolver {
	return credentialResolver{store: r.credentials}
}

// WorkspaceOwner identifies the single installed Runtime generation and its canonical workspace root,
// read atomically under r.mu.RLock() so callers bind resources (Hub streams, PTYs, forwarders, worktree
// operations) to one consistent owner identity instead of splitting WorkspacePath and Generation reads.
type WorkspaceOwner struct {
	Generation uint64
	Workspace  string
}

// workspacePin captures one consistent Runtime generation, canonical workspace, Engine, and Host
// under a single r.mu.RLock() so multi-step operations never split across a workspace switch (R3 E).
type workspacePin struct {
	generation uint64
	workspace  string
	engine     *lcx.Engine
	host       *hostAdapter
}

func (r *Runtime) pinWorkspace() (workspacePin, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil || r.host == nil {
		return workspacePin{}, ErrNoWorkspace
	}
	return workspacePin{
		generation: r.generation,
		workspace:  r.workspace,
		engine:     r.engine,
		host:       r.host,
	}, nil
}

// Owner returns the active workspace generation and canonical root atomically.
func (r *Runtime) Owner() WorkspaceOwner {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host == nil {
		return WorkspaceOwner{}
	}
	return WorkspaceOwner{Generation: r.generation, Workspace: r.workspace}
}

// Generation counts the workspace engines this Runtime installed. An OpenWorkspace that kept the open
// project (the same directory under any spelling) leaves it unchanged, so the app keeps that project's
// event forwarder, Hub stream and terminals; a change means the engine was replaced.
func (r *Runtime) Generation() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.generation
}

func (r *Runtime) hasActiveHandoffs() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activeHandoffs > 0
}

// sameDirectory reports whether a and b name one directory: os.SameFile after following symlinks, so an
// alias, a case variant or another Unicode spelling of the open project matches it, and an alias that now
// points elsewhere does not.
func sameDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ai, err := os.Stat(a)
	if err != nil || !ai.IsDir() {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// OpenWorkspace opens the project at path and answers with its state.
//
// The same project, under any spelling, is not reopened (WS-01, HB-D01): its Engine, supervisor, Host,
// runs and streams are kept and its state is read again. The one exception is a changed debugger setting
// with no run active, which rebuilds the engine as an open of that project always did. Another project is opened as a candidate first,
// and its state is read through the candidate's Host before anything is switched (HB-D10): when the open
// or that read fails only the candidate is released, and the project that was open stays open with its
// runs. Only then does the switch commit and close the previous project's Host, supervisor and Engine,
// which stops that project's runs (LIFE-01, Embedded).
func (r *Runtime) OpenWorkspace(ctx context.Context, path string) (WorkspaceState, error) {
	if path == "" {
		return WorkspaceState{}, errors.New("workspace path is required")
	}
	if err := ctx.Err(); err != nil {
		return WorkspaceState{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return WorkspaceState{}, err
	}
	// Pre-validate that path is an existing directory before opening any candidate Engine (R3 A3).
	info, err := os.Stat(abs)
	if err != nil {
		return WorkspaceState{}, err
	}
	if !info.IsDir() {
		return WorkspaceState{}, errors.New("workspace path is not a directory")
	}
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if err := ctx.Err(); err != nil {
		return WorkspaceState{}, err
	}
	r.mu.RLock()
	current, open := r.workspace, r.host != nil
	discover, openedDebugSource := r.debugDiscover, r.debugSource
	r.mu.RUnlock()
	debug, debugSource, err := hostDebugOptions(discover)
	if err != nil {
		return WorkspaceState{}, err
	}
	sameProject := open && sameDirectory(abs, current)
	if sameProject {
		state, err := r.State(ctx)
		// The debugger is built when a project opens (module-4-debug §3.1), so a changed setting is what
		// reopening the same project still applies: Core is rebuilt, as before WS-01, but only while no run
		// or Hub handoff is active. A run or handoff keeps the engine it runs in and the setting waits for
		// the next open.
		if err != nil || debugSource == openedDebugSource || len(state.ActiveRuns) > 0 || r.hasActiveHandoffs() {
			return state, err
		}
		execution, err := EvalOptions()
		if err != nil {
			return WorkspaceState{}, err
		}
		if r.debugRebuildHook != nil {
			r.debugRebuildHook()
		}
		if err := ctx.Err(); err != nil {
			return WorkspaceState{}, err
		}
		// Linearize same-project debug rebuild under r.mu.Lock() BEFORE opening any candidate Engine
		// (SR-01 + R3 A3/A4): if a run or handoff entered before r.mu.Lock(), abort immediately with
		// zero candidate Engine/Scheduler ever created; if idle, hold r.mu.Lock() so no Start/Handoff
		// can slip in during rebuild, then swap atomically.
		r.mu.Lock()
		if r.host != nil {
			if r.activeHandoffs > 0 {
				r.mu.Unlock()
				return r.State(ctx)
			}
			observed, activeErr := r.host.client.ActiveRuns(ctx)
			if activeErr != nil {
				r.mu.Unlock()
				return WorkspaceState{}, activeErr
			}
			if len(observed.Runs) > 0 || observed.Truncated {
				r.mu.Unlock()
				return r.State(ctx)
			}
		}
		defer r.mu.Unlock()
		return r.openPreparedWorkspace(ctx, abs, execution, debug, debugSource, true)
	}
	execution, err := EvalOptions()
	if err != nil {
		return WorkspaceState{}, err
	}
	if err := ctx.Err(); err != nil {
		return WorkspaceState{}, err
	}
	return r.openPreparedWorkspace(ctx, abs, execution, debug, debugSource, false)
}

// The lifecycle lock is held by the caller. For same-project rebuilds, the caller also
// holds mu so a new run cannot enter the old owner after the idle check.
func (r *Runtime) openPreparedWorkspace(ctx context.Context, path string, execution *lcx.EvalOptions, debug *lcx.DebugOptions, debugSource string, locked bool) (WorkspaceState, error) {
	next, err := lcx.Open(lcx.Options{Workspace: path, ProviderFactory: r.providerFactory, Eval: execution, Debug: debug, DeferScheduler: true})
	if err != nil {
		return WorkspaceState{}, err
	}
	supervisor, err := lcx.NewRunSupervisor(next)
	if err != nil {
		_ = next.Close()
		return WorkspaceState{}, err
	}
	adapter, err := openHostAdapter(ctx, next, supervisor)
	if err != nil {
		_ = closeWorkspace(next, supervisor, nil, nil)
		return WorkspaceState{}, err
	}
	state, err := adapter.state(ctx)
	if err != nil {
		_ = closeWorkspace(next, supervisor, adapter, nil)
		return WorkspaceState{}, err
	}
	if r.beforeOwnerCommit != nil {
		r.beforeOwnerCommit()
	}
	if !locked {
		r.mu.Lock()
		defer r.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		_ = closeWorkspace(next, supervisor, adapter, nil)
		return WorkspaceState{}, err
	}
	oldEngine, oldSupervisor, oldHost, oldCancel := r.engine, r.supervisor, r.host, r.ownerCancel
	ownerCtx, cancel := context.WithCancel(context.Background())
	r.engine, r.supervisor, r.host, r.ownerCancel = next, supervisor, adapter, cancel
	r.workspace, r.debugSource = state.Workspace, debugSource
	r.generation++
	state.WorkspaceGeneration = r.generation
	r.clearWorktreeInspections()
	// Gate new callers until the old owner drains and activation returns. After commit, failure
	// is a warning on the new owner, not a failed switch or evidence of zero admissions.
	err = closeWorkspace(oldEngine, oldSupervisor, oldHost, oldCancel)
	if err == nil {
		if r.activateScheduler != nil {
			err = r.activateScheduler(ownerCtx, next)
		} else {
			err = next.StartScheduler(ownerCtx)
		}
	}
	r.schedulerActivationUnknown = err != nil
	state.SchedulerActivationUnknown = r.schedulerActivationUnknown
	return state, nil
}

func closeWorkspace(engine *lcx.Engine, supervisor *lcx.RunSupervisor, adapter *hostAdapter, cancel context.CancelFunc) error {
	if cancel != nil {
		cancel()
	}
	adapter.close()
	if supervisor != nil {
		supervisor.Close()
	}
	if engine != nil {
		return engine.Close()
	}
	return nil
}

func (r *Runtime) Close() error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	r.mu.Lock()
	engine := r.engine
	supervisor := r.supervisor
	closingHost := r.host
	cancel := r.ownerCancel
	r.ownerCancel = nil
	r.engine = nil
	r.supervisor = nil
	r.host = nil
	r.workspace = ""
	r.debugSource = ""
	r.clearWorktreeInspections()
	r.mu.Unlock()

	return closeWorkspace(engine, supervisor, closingHost, cancel)
}

func (r *Runtime) State(ctx context.Context) (WorkspaceState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host == nil {
		return WorkspaceState{Sessions: []Session{}, ActiveRuns: []ActiveRun{}}, nil
	}
	state, err := r.host.state(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	state.WorkspaceGeneration = r.generation
	state.SchedulerActivationUnknown = r.schedulerActivationUnknown
	return state, nil
}

// state reads the workspace view, the first page of session rows and the active runs, each through its
// own Host method and capability. Any refusal fails the whole state: nothing is filled in from the Engine.
func (h *hostAdapter) state(ctx context.Context) (WorkspaceState, error) {
	if err := h.supported(hostapi.CapWorkspace); err != nil {
		return WorkspaceState{}, err
	}
	view, err := h.client.DescribeWorkspace(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	page, err := h.sessionPage(ctx, stateSessionPage, "")
	if err != nil {
		return WorkspaceState{}, err
	}
	if err := h.supported(hostapi.CapActiveRuns); err != nil {
		return WorkspaceState{}, err
	}
	observed, err := h.client.ActiveRuns(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	runs := make([]ActiveRun, 0, len(observed.Runs))
	for _, run := range observed.Runs {
		runs = append(runs, ActiveRun{SessionID: run.SessionID, RunID: run.RunID, SessionEpoch: run.SessionEpoch, CancelRequested: run.CancelRequested})
	}
	return WorkspaceState{
		Workspace:           view.Path,
		Sessions:            page.Sessions,
		SessionsMore:        page.NextPageToken != "",
		ActiveRuns:          runs,
		ActiveRunsTruncated: observed.Truncated,
		HostAPI:             h.apiVersion,
	}, nil
}

// Health reads Core's storage health of the open workspace. It is the registered Embedded read of the
// GetHealth binding (CR-14: a minimal daemon health is HP-P2, the storage projection HP-P3); nothing
// else is read through it.
func (r *Runtime) Health() (*Health, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return nil, nil
	}
	health := r.engine.Health()
	return &health, nil
}

// CreateSession creates a session through the Host (DT-04b, MIGRATED_HOST). A Host refusal is the
// answer: nothing falls back to the Engine.
func (r *Runtime) CreateSession(ctx context.Context, goal string) (Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.hostLocked()
	if err != nil {
		return Session{}, err
	}
	if err := h.supported(hostapi.CapSessionsWrite); err != nil {
		return Session{}, err
	}
	if err := composerFits(goal, ""); err != nil {
		return Session{}, err
	}
	view, err := h.client.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: h.client.Workspace(), Goal: goal})
	if err != nil {
		return Session{}, err
	}
	// The created row is read back through the same Host; a failed read keeps the session Core created,
	// with what the create answer holds and everything else unknown.
	if row, err := h.sessionRow(ctx, view.SessionID); err == nil {
		return row, nil
	}
	return sessionFromHost(view), nil
}

func (r *Runtime) RecentMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return nil, ErrNoWorkspace
	}
	handle, _, err := r.engine.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return handle.RecentMessages(ctx, limit)
}

func (r *Runtime) SearchText(ctx context.Context, query, path string, limit int) (SearchResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return SearchResult{}, ErrNoWorkspace
	}
	return engine.SearchText(ctx, query, path, limit)
}

func (r *Runtime) FindFiles(ctx context.Context, pattern, path string, limit int) (FileResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return FileResult{}, ErrNoWorkspace
	}
	return engine.FindFiles(ctx, pattern, path, limit)
}

// SessionSearchText and SessionFindFiles search the session's checkout (its worktree, or the
// workspace for a local session); Core applies the same confinement and bounds.
func (r *Runtime) SessionSearchText(ctx context.Context, sessionID, query, path string, limit int) (SearchResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return SearchResult{}, ErrNoWorkspace
	}
	return engine.SessionSearchText(ctx, sessionID, query, path, limit)
}

func (r *Runtime) SessionFindFiles(ctx context.Context, sessionID, pattern, path string, limit int) (FileResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return FileResult{}, ErrNoWorkspace
	}
	return engine.SessionFindFiles(ctx, sessionID, pattern, path, limit)
}

func (r *Runtime) GitStatus(ctx context.Context) (GitStatus, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitStatus{}, ErrNoWorkspace
	}
	return engine.GitStatus(ctx)
}

func (r *Runtime) GitDiff(ctx context.Context, path string, staged bool) (GitDiff, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitDiff{}, ErrNoWorkspace
	}
	return engine.GitDiff(ctx, path, staged)
}

func (r *Runtime) GitStage(ctx context.Context, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.GitStage(ctx, path)
}

func (r *Runtime) GitUnstage(ctx context.Context, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.GitUnstage(ctx, path)
}

func (r *Runtime) GitRevert(ctx context.Context, path string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.GitRevert(ctx, path)
}

func (r *Runtime) GitCommit(ctx context.Context, message string) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.GitCommit(ctx, message)
}

func (r *Runtime) GitPush(ctx context.Context) (GitActionResult, error) {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return GitActionResult{}, ErrNoWorkspace
	}
	return engine.GitPush(ctx)
}

func (r *Runtime) RunShell(ctx context.Context, sessionID, command string) (ShellResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return ShellResult{}, ErrNoWorkspace
	}
	handle, _, err := r.engine.Session(ctx, sessionID)
	if err != nil {
		return ShellResult{}, err
	}
	return handle.RunShell(ctx, command)
}

// agentOptionsFor maps the bridge's AgentConfig onto Core's AgentOptions. The agent is named, never
// described: Core applies its instructions and caps Policy and Delegation by its ceilings
// (ADR-0009), which is why a read-only agent such as Ask needs no Desktop-side guard. What is sent
// here is the user's own grant; the effective authority is the lower of it and the agent's ceiling.
func agentOptionsFor(cfg AgentConfig, toolDenylist []string, input string) lcx.AgentOptions {
	return lcx.AgentOptions{
		// Empty Agent keeps the session's pinned agent; empty ModelRef continues it on its pinned
		// model. Core resolves everything else.
		Agent:               strings.TrimSpace(cfg.Agent),
		ModelRef:            config.ModelRef(strings.TrimSpace(cfg.ModelRef)),
		Effort:              config.Effort(strings.TrimSpace(cfg.Effort)),
		Input:               input,
		Policy:              normalizedPolicy(cfg.Policy),
		MaxSteps:            cfg.MaxSteps,
		MaxToolCallsPerStep: cfg.MaxToolCallsPerStep,
		ToolDenylist:        toolDenylist,
		MaxTokens:           cfg.MaxTokens,
		Temperature:         cfg.Temperature,
		Delegation:          strings.TrimSpace(cfg.Delegation),
		Debug:               cfg.Debug,
		// Every Desktop thread is a conversation (ADR-0006 D3): an answer ends the turn, and the thread's
		// resolution, not the run status, says whether the task is done.
		Interactive: true,
	}
}

// validEffort accepts Core's concrete levels and "auto"; "" leaves Core's configured default in
// charge. Core performs the same check against the model, but refusing here keeps an unknown
// string from ever reaching a run.
func validEffort(effort string) bool {
	e := config.Effort(strings.TrimSpace(effort))
	return e == "" || e == config.EffortAuto || e.IsLevel()
}

func (r *Runtime) Events(buffer int) (<-chan Event, func(), bool) {
	ch, stop, _, ok := r.EventsOwned(buffer)
	return ch, stop, ok
}

// EventsOwned subscribes to the active Engine's event bus and returns the exact Runtime generation
// that owns that Engine, read atomically under r.mu.RLock() (R3 A1).
func (r *Runtime) EventsOwned(buffer int) (<-chan Event, func(), uint64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.engine == nil {
		return nil, func() {}, 0, false
	}
	ch, stop := r.engine.Events(buffer)
	return ch, stop, r.generation, true
}

func normalizedPolicy(policy string) string {
	if strings.TrimSpace(policy) == "" {
		return "read-only"
	}
	return strings.TrimSpace(policy)
}

func validPolicy(policy string) bool {
	switch normalizedPolicy(policy) {
	case "read-only", "workspace", "full":
		return true
	default:
		return false
	}
}
