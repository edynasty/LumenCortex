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

// Runtime is Desktop's bridge to Core. It holds no Core runtime of its own (DT-08): every call goes to
// the local lcx daemon over its Unix socket, through the workspace attachment the daemon issued.
type Runtime struct {
	mu sync.RWMutex
	// workspace is the open project's canonical path as Core describes it (workspace.describe), never the
	// spelling it was opened by: every Desktop-side path (configuration, trust, context, Finder, checkout
	// root, terminals) stays on the project that was opened even when that spelling was an alias that later
	// points elsewhere (HB-D12, HBS08-NEON-F02).
	workspace string
	// lifecycle serializes workspace switches, Close and daemon replacement. A run never holds it.
	lifecycle       sync.Mutex
	updateWorkspace string // guarded by lifecycle; reattach if the installer cannot launch
	// generation counts the workspace attachments this Runtime installed; an open that kept the attached
	// project does not change it (Generation).
	generation uint64
	// host is the open workspace's daemon Host client (DT-04b, DT-08).
	host *hostAdapter
	// Catalog probes belong to the displayed attachment, not a durable run.
	catalogRefreshes map[<-chan struct{}]context.CancelFunc
	// welcomeMCP retains legacy global MCP read digests only for this control
	// connection. It never stands in for a workspace host.
	welcomeMCP *hostAdapter
	// eventKnown reports the event types the Hub stream handles (desktopKnowsEvent when nil); a test
	// narrows it to drive a type this Desktop does not understand through a real Core.
	eventKnown func(eventType string) bool
	// agentsMu serializes read-modify-write of the Core agent catalog in the global file.
	agentsMu sync.Mutex
	// presentationMu serializes this process's session presentation writes (UpdateSessionUI, V12-01).
	presentationMu sync.Mutex
	// presentationWriteHook, when set by a test, runs inside presentationMu before the write.
	presentationWriteHook func(SessionUIPatch)
	// worktreeCreateStageHook, when set by a test, runs at named boundaries ("after_preflight",
	// "after_create") inside CreateSessionWithRuntime to verify workspace-switch isolation (R3 E). Nil in production.
	worktreeCreateStageHook func(stage string)
	// inspectionMu guards immutable InspectSessionWorktree owner bindings for the active workspace
	// generation (R3-SOL-07). Lock order is always r.mu -> inspectionMu. Cleared on switch/rebuild/Close.
	inspectionMu        sync.Mutex
	inspectionSeq       uint64
	worktreeInspections map[string]worktreeInspectionRecord
	// deleteDispatchHook, when set by a test, fires immediately before the Host delete or worktree
	// remove executes (after target-binding validation passes). Nil in production.
	deleteDispatchHook func(op, workspace string, generation uint64, sessionID string)
	// daemon is the daemon connection, never nil: when the executable cannot be found it carries
	// daemonInitErr and every call answers that refusal, so nothing is opened and no local Core file is
	// read. attachment is the open workspace's daemon attachment.
	daemon        *daemonConn
	daemonInitErr error
	attachment    daemonAttachment
	// daemonStatusMu guards lastReleaseError, the last failed workspace.release (shown in the status).
	daemonStatusMu   sync.Mutex
	lastReleaseError string
}

type Message = lcx.Message
type Event = lcx.Event
type SearchResult = lcx.SearchResult
type FileResult = lcx.FileResult
type GitDiff = lcx.GitDiff
type GitActionResult = lcx.GitActionResult
type SessionUIPatch = lcx.SessionUIPatch

type AgentConfig struct {
	Harness         string                   `json:"harness,omitempty"`
	HarnessSettings []hostapi.HarnessSetting `json:"harnessSettings,omitempty"`
	HarnessPaths    []string                 `json:"harnessPaths,omitempty"`
	ModelRef        string                   `json:"modelRef,omitempty"`
	ServiceTier     string                   `json:"serviceTier,omitempty"`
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
// storage health is not part of it: GetHealth reads it separately through workspace.storageHealth.
type WorkspaceState struct {
	Workspace                  string      `json:"workspace"`
	WorkspaceGeneration        uint64      `json:"workspaceGeneration,omitempty"`
	Sessions                   []Session   `json:"sessions"`
	SessionsMore               bool        `json:"sessionsMore,omitempty"`
	ActiveRuns                 []ActiveRun `json:"activeRuns"`
	ActiveRunsTruncated        bool        `json:"activeRunsTruncated,omitempty"`
	HostAPI                    string      `json:"hostApi,omitempty"`
	SchedulerActivationUnknown bool        `json:"schedulerActivationUnknown,omitempty"`
	ResourceRevision           string      `json:"resourceRevision,omitempty"`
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

// New returns a Runtime over the external managed lcx daemon (DT-08): Desktop opens no Engine,
// RunSupervisor, Core store or local credential store of its own. When the executable cannot be found
// the connection carries that refusal and every call answers it; nothing falls back to an in-process
// Core.
func New() *Runtime {
	r := &Runtime{}
	r.daemon, r.daemonInitErr = newDaemonConn()
	return r
}

// WorkspaceOwner identifies the single installed Runtime generation and its canonical workspace root,
// read atomically under r.mu.RLock() so callers bind resources (Hub streams, PTYs, forwarders, worktree
// operations) to one consistent owner identity instead of splitting WorkspacePath and Generation reads.
type WorkspaceOwner struct {
	Generation uint64
	Workspace  string
}

// workspacePin captures one consistent Runtime generation, canonical workspace and Host under a single
// r.mu.RLock() so multi-step operations never split across a workspace switch (R3 E).
type workspacePin struct {
	generation   uint64
	workspace    string
	host         *hostAdapter
	attachmentID string
}

func (r *Runtime) pinWorkspace() (workspacePin, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host == nil {
		return workspacePin{}, ErrNoWorkspace
	}
	return workspacePin{generation: r.generation, workspace: r.workspace, host: r.host, attachmentID: r.attachment.AttachmentID}, nil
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

// Generation counts the workspace attachments this Runtime installed. An OpenWorkspace that kept the
// open project (the same directory under any spelling, on the same daemon instance) leaves it unchanged,
// so the app keeps that project's Hub stream and terminals; a change means the attachment was replaced.
func (r *Runtime) Generation() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.generation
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

// OpenWorkspace attaches the project at path in the daemon and answers with its state.
//
// The same project, under any spelling, is not re-attached (WS-01, HB-D01): its attachment and streams
// are kept and its state is read again. Another project is attached as a candidate first, and its state
// is read through the candidate's Host before anything is switched (HB-D10): when the attach or that
// read fails only the candidate is released, and the project that was open stays open. The previous
// attachment is then released only: what the daemon admitted for it keeps running (LIFE-01/02).
func (r *Runtime) OpenWorkspace(ctx context.Context, path string) (WorkspaceState, error) {
	if r.daemon.updating.Load() {
		return WorkspaceState{}, updateInProgress()
	}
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
	return r.openDaemonWorkspace(ctx, abs)
}

// Close releases the open attachment and drops the daemon connection. It stops nothing the daemon
// admitted (LIFE-01/02).
func (r *Runtime) Close() error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	r.updateWorkspace = ""
	r.closeDaemonSession()
	return nil
}

func (r *Runtime) State(ctx context.Context) (WorkspaceState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.host == nil {
		return WorkspaceState{WorkspaceGeneration: r.generation, Sessions: []Session{}, ActiveRuns: []ActiveRun{}}, nil
	}
	state, err := r.host.state(ctx, stateSessionPage)
	if err != nil {
		return WorkspaceState{}, err
	}
	state.WorkspaceGeneration = r.generation
	return state, nil
}

// state reads the workspace view, the newest session rows and the active runs, each through its own Host
// method and capability. Any refusal fails the whole state: nothing is filled in from the Engine.
func (h *hostAdapter) state(ctx context.Context, rows int) (WorkspaceState, error) {
	if err := h.supported(hostapi.CapWorkspace); err != nil {
		return WorkspaceState{}, err
	}
	view, err := h.client.DescribeWorkspace(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	return h.stateFromView(ctx, rows, view)
}

func (h *hostAdapter) stateCached(ctx context.Context, rows int, previous ProjectState, asked bool) (WorkspaceState, error) {
	if asked || previous.State.ResourceRevision == "" || h.apiMinor < 4 {
		return h.state(ctx, rows)
	}
	if err := h.supported(hostapi.CapWorkspace); err != nil {
		return WorkspaceState{}, err
	}
	view, err := h.client.DescribeWorkspace(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	if view.ResourceRevision != "" && view.ResourceRevision == previous.State.ResourceRevision {
		return previous.State, nil
	}
	return h.stateFromView(ctx, rows, view)
}

func (h *hostAdapter) stateFromView(ctx context.Context, rows int, view hostapi.WorkspaceView) (WorkspaceState, error) {
	page, err := h.sessionPage(ctx, rows, "")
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
		ResourceRevision:    view.ResourceRevision,
	}, nil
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

// validEffort accepts Core's concrete levels and "auto"; "" leaves Core's configured default in
// charge. Core performs the same check against the model, but refusing here keeps an unknown
// string from ever reaching a run.
func validEffort(effort string) bool {
	e := config.Effort(strings.TrimSpace(effort))
	return e == "" || e == config.EffortAuto || e.IsLevel()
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
