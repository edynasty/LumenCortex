package main

import (
	"context"
	"errors"
	"sync"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

var errAppClosing = errors.New("application is shutting down")

type App struct {
	ctx     context.Context
	backend *backend.Runtime
	// lifecycleMu serializes App.OpenWorkspace and App.shutdown so workspace switches and teardown
	// agree on one generation owner and stale opens cannot tear down a newer workspace's streams,
	// terminals, or event forwarder (SR-01).
	lifecycleMu sync.Mutex
	closedMu    sync.RWMutex
	closed      bool

	eventMu       sync.Mutex
	stopEvents    func()
	eventOwnerGen uint64

	// hubMu guards the window's one Hub event stream (app_hub.go). Each stream is bound to the
	// Runtime workspace generation that owns it (hubOwnerGen), and hubMinOwnerGen / hubStopEpoch
	// prevent old workspace cleanup or late in-flight subscribes from disturbing a newer owner
	// (R2-SOL-01, R3 A1/A5).
	hubMu         sync.Mutex
	stopHubEvents func()
	// hubStreams numbers StartHubEvents calls; each stream's notices carry its number.
	hubStreams      int64
	hubActiveStream int64
	hubOwnerGen     uint64
	hubMinOwnerGen  uint64
	hubStopEpoch    uint64
	hubClosed       bool

	// terminals owns every pty of this window (terminal.go); shutdown and a workspace change
	// close them all.
	terminals *terminalManager

	menuMu     sync.Mutex
	menuLocale string

	// Seams for the quit path (quit.go). A test replaces them because the native dialog and a live
	// run supervisor exist only inside a running app.
	activeRuns func() int
	askToQuit  func(activeRuns int) bool

	// emitHubEvent delivers one Hub notice to the page, emitRuntimeEvent one runtime event. They are
	// fields because Wails' EventsEmit needs the lifecycle context, which a test does not have.
	emitHubEvent     func(ctx context.Context, notice backend.HubEventNotice)
	emitRuntimeEvent func(ctx context.Context, event backend.Event, generation uint64)

	// The native file pickers behind PickContextFiles and PickContextDirectory. They are fields because
	// the dialogs need the lifecycle context and a user; a test replaces them to switch the workspace
	// while a picker is open.
	openFilesDialog     func(ctx context.Context, options wailsruntime.OpenDialogOptions) ([]string, error)
	openDirectoryDialog func(ctx context.Context, options wailsruntime.OpenDialogOptions) (string, error)

	// afterBackendOpenHook, when set by a test, runs in OpenWorkspace immediately after backend.OpenWorkspace
	// succeeds (SR-01). Nil in production.
	afterBackendOpenHook func(path string)

	// afterHubSubscribeHook, when set by a test, runs in StartHubEvents immediately after
	// backend.SubscribeHubEventsOwned returns and before installing the stream (R3 A5). Nil in production.
	afterHubSubscribeHook func(stream int64)
}

func NewApp() *App {
	backend.HostClientVersion = appVersion
	app := &App{backend: backend.New()}
	app.terminals = newTerminalManager(app.emitTerminal)
	app.activeRuns = app.countActiveRuns
	app.askToQuit = app.confirmQuit
	app.emitHubEvent = func(ctx context.Context, notice backend.HubEventNotice) {
		wailsruntime.EventsEmit(ctx, hubEventName, notice)
	}
	app.openFilesDialog = wailsruntime.OpenMultipleFilesDialog
	app.openDirectoryDialog = wailsruntime.OpenDirectoryDialog
	app.emitRuntimeEvent = func(ctx context.Context, event backend.Event, generation uint64) {
		wailsruntime.EventsEmit(ctx, "runtime:event", struct {
			backend.Event
			WorkspaceGeneration uint64 `json:"workspaceGeneration"`
		}{event, generation})
	}
	return app
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	ensureCompactTitlebar()
	a.startUIProbe(ctx)
}

func (a *App) isClosed() bool {
	a.closedMu.RLock()
	defer a.closedMu.RUnlock()
	return a.closed
}

func (a *App) shutdown(context.Context) {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	a.closedMu.Lock()
	a.closed = true
	a.closedMu.Unlock()
	a.stopEventForwarder()
	a.stopHubStreamForShutdown()
	if a.terminals != nil {
		a.terminals.CloseAll()
	}
	_ = a.backend.Close()
}

func (a *App) stopEventForwarder() {
	a.eventMu.Lock()
	stop := a.stopEvents
	a.stopEvents = nil
	a.eventOwnerGen = 0
	a.eventMu.Unlock()
	if stop != nil {
		stop()
	}
}

func (a *App) startEventForwarderFor(minGen uint64) {
	events, stop, ownerGen, ok := a.backend.EventsOwned(256)
	if !ok {
		return
	}
	if a.isClosed() || ownerGen < minGen {
		stop()
		return
	}
	a.eventMu.Lock()
	if a.isClosed() || a.eventOwnerGen >= ownerGen {
		a.eventMu.Unlock()
		stop()
		return
	}
	previous := a.stopEvents
	a.stopEvents = stop
	a.eventOwnerGen = ownerGen
	a.eventMu.Unlock()
	if previous != nil {
		previous()
	}

	ctx := a.ctx
	emit := a.emitRuntimeEvent
	go func() {
		for event := range events {
			if ctx == nil || a.isClosed() || a.backend.Generation() != ownerGen {
				continue
			}
			emit(ctx, event, ownerGen)
		}
	}()
}

func (a *App) PickWorkspace() (backend.WorkspaceState, error) {
	path, err := wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "Open LumenCortex workspace",
	})
	if err != nil {
		return backend.WorkspaceState{}, err
	}
	if path == "" {
		return a.backend.State(context.Background())
	}
	return a.OpenWorkspace(path)
}

func (a *App) OpenWorkspace(path string) (backend.WorkspaceState, error) {
	a.lifecycleMu.Lock()
	defer a.lifecycleMu.Unlock()
	if a.isClosed() {
		return backend.WorkspaceState{}, errAppClosing
	}
	prevOwner := a.backend.Owner()
	state, err := a.backend.OpenWorkspace(context.Background(), path)
	if err != nil {
		// Nothing was switched (HB-D10): the open project, its streams and its terminals stay as they were.
		return backend.WorkspaceState{}, err
	}
	if a.afterBackendOpenHook != nil {
		a.afterBackendOpenHook(path)
	}
	newOwner := a.backend.Owner()
	// The open project again, under any spelling (WS-01, HB-D01): Core kept its engine, so its runs, the
	// event forwarder, the Hub stream and the terminals all stay.
	if newOwner.Generation == prevOwner.Generation {
		return state, nil
	}
	// Stop ONLY resources owned by generations older than newOwner.Generation (R2-SOL-01 / R3 A1):
	// a Hub stream or PTY already registered on the newly published workspace B MUST survive, while
	// every Hub stream and PTY owned by the departing workspace A is closed cleanly.
	a.stopHubStreamBefore(newOwner.Generation)
	// In the daemon session the generation also moves when the same project is attached again under
	// a new daemon instance; CloseOwnedBefore there only drops observers (the daemon keeps the PTYs).
	if (state.Workspace != prevOwner.Workspace || a.backend.InDaemonSession()) && a.terminals != nil {
		a.terminals.CloseOwnedBefore(newOwner.Generation)
	}
	a.startEventForwarderFor(newOwner.Generation)
	return state, nil
}

func (a *App) GetState() (backend.WorkspaceState, error) {
	return a.backend.State(context.Background())
}

func (a *App) ListSessions(limit int, pageToken string) (backend.SessionPage, error) {
	return a.backend.ListSessions(context.Background(), limit, pageToken)
}

// GetHealth reads the open workspace's symbolic storage health through workspace.storageHealth.
func (a *App) GetHealth() (*backend.Health, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.Health(ctx)
}

func (a *App) GetSession(sessionID string) (backend.Session, error) {
	return a.backend.GetSession(context.Background(), sessionID)
}

func (a *App) UpdateSessionUI(sessionID string, patch backend.SessionUIPatch) (backend.SessionPresentationResult, error) {
	return a.backend.UpdateSessionUI(context.Background(), sessionID, patch)
}

func (a *App) CreateSession(goal string) (backend.Session, error) {
	return a.backend.CreateSession(context.Background(), goal)
}

func (a *App) CreateSessionWithContext(goal string, paths []string) (backend.Session, error) {
	return a.backend.CreateSessionWithContext(context.Background(), goal, paths)
}

func (a *App) CreateSessionWithRuntime(goal string, paths []string, runtimeKind, base string) (backend.Session, error) {
	return a.backend.CreateSessionWithRuntime(context.Background(), goal, paths, runtimeKind, base)
}

func (a *App) GetSessionRuntime(sessionID string) (backend.SessionRuntime, error) {
	return a.backend.SessionRuntime(context.Background(), sessionID)
}

// InspectSessionWorktree reads what a cleanup of the session's worktree would affect and stamps
// Desktop's immutable owner identity (workspace, generation, inspection token) plus the inspected
// HEAD and status digest. The dialog confirms that identity; DeleteSession and RemoveSessionWorktree
// refuse a target that is not provably the one inspected (DT04-CR-19).
func (a *App) InspectSessionWorktree(sessionID string) (backend.WorktreeInspection, error) {
	return a.backend.InspectSessionWorktree(context.Background(), sessionID)
}

// RemoveSessionWorktree unbinds the session from its worktree; the session stays.
// Requires an immutable workspace/generation/operation/inspection target binding (R3-SOL-07), and for
// an owner checkout that still exists the inspected head and status digest (DT04-CR-19). A target that
// is already known to have changed is refused before dispatch.
func (a *App) RemoveSessionWorktree(sessionID string, cleanup backend.WorktreeCleanup) (backend.WorktreeCleanupOutcome, error) {
	return a.backend.RemoveSessionWorktreeBound(context.Background(), sessionID, cleanup)
}

// DeleteSession deletes the session and, under the same cleanup rules, its worktree.
// Requires an immutable workspace/generation/operation/inspection target binding (R3-SOL-07), and for
// an owner checkout that still exists the inspected head and status digest (DT04-CR-19). The session's
// recorded runtime kind is re-read through the Host before dispatch; a known difference is refused with
// zero mutations.
func (a *App) DeleteSession(sessionID string, cleanup backend.WorktreeCleanup) (backend.DeleteSessionOutcome, error) {
	return a.backend.DeleteSessionBound(context.Background(), sessionID, cleanup)
}

func (a *App) WorktreeConflicts() (backend.WorktreeConflictReport, error) {
	return a.backend.WorktreeConflicts(context.Background())
}

func (a *App) WorktreeHandoffPlan(sessionID string) (backend.WorktreeHandoffPlan, error) {
	return a.backend.WorktreeHandoffPlan(context.Background(), sessionID)
}

func (a *App) ApplySessionWorktree(sessionID string) (backend.WorktreeApplyResult, error) {
	return a.backend.ApplySessionWorktree(context.Background(), sessionID)
}

func (a *App) PickContextFiles() ([]string, error) {
	owner, err := a.contextPickerOwner()
	if err != nil {
		return nil, err
	}
	paths, err := a.openFilesDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Attach workspace files",
		DefaultDirectory: owner.Workspace,
	})
	if err != nil {
		return nil, err
	}
	return a.backend.NormalizeContextPathsOwned(owner, paths)
}

func (a *App) PickContextDirectory() ([]string, error) {
	owner, err := a.contextPickerOwner()
	if err != nil {
		return nil, err
	}
	path, err := a.openDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Attach workspace folder",
		DefaultDirectory: owner.Workspace,
	})
	if err != nil || path == "" {
		return nil, err
	}
	return a.backend.NormalizeContextPathsOwned(owner, []string{path})
}

// contextPickerOwner is the owner a context picker opens for. The dialog is modal for this window only:
// the workspace can change while it is open, so the chosen paths belong to this owner and are refused
// for any other. One Owner snapshot decides both whether a workspace is open and the dialog's folder
// (NEON-W1-N04); the State read stays the binding's registered Host read and passes its failure on.
func (a *App) contextPickerOwner() (backend.WorkspaceOwner, error) {
	if _, err := a.backend.State(context.Background()); err != nil {
		return backend.WorkspaceOwner{}, err
	}
	owner := a.backend.Owner()
	if owner.Workspace == "" {
		return backend.WorkspaceOwner{}, backend.ErrNoWorkspace
	}
	return owner, nil
}

func (a *App) MessagePage(sessionID string, beforeSeq int64, limit int) (backend.MessagePage, error) {
	return a.backend.MessagePage(context.Background(), sessionID, beforeSeq, limit)
}

func (a *App) RecentMessages(sessionID string, limit int) ([]backend.Message, error) {
	return a.backend.RecentMessages(context.Background(), sessionID, limit)
}

func (a *App) DiscoverProviderModels(providerID string) ([]backend.DiscoveredModel, error) {
	return a.backend.DiscoverProviderModels(providerID)
}

func (a *App) TestProviderConnection(providerID string) (backend.ProviderConnectionResult, error) {
	return a.backend.TestProviderConnection(providerID)
}

func (a *App) GetConfigState() (backend.ConfigState, error) {
	return a.backend.ConfigState()
}

// GetEffectivePrompt returns the prompt Core would send for the requested run: its layers with
// their provenance and the tools it could offer. It reads; it never starts a run, so the page can
// show what an agent actually sends without side effects.
func (a *App) GetEffectivePrompt(req backend.EffectivePromptRequest) (backend.EffectivePrompt, error) {
	ctx := a.ctx
	if ctx == nil {
		// Wails installs the context in startup; a unit test calls the method directly.
		ctx = context.Background()
	}
	return a.backend.EffectivePrompt(ctx, req)
}

func (a *App) TrustWorkspace(globalDigest string) (backend.ConfigState, error) {
	return a.backend.TrustWorkspace(globalDigest)
}

func (a *App) SaveConcurrency(globalDigest string, limits backend.AgentConcurrency) (backend.ConfigState, error) {
	return a.backend.SaveConcurrency(globalDigest, limits)
}

func (a *App) GetProviderCatalogScope(scope string) (backend.ProviderCatalogDocument, error) {
	return a.backend.ProviderCatalogScope(scope)
}

// GetReasoningFormats lists the reasoning.format values the provider package implements, the
// package default ("") first. Core owns the list; the model form fills its select from it.
func (a *App) GetReasoningFormats(pkg string) ([]string, error) {
	return backend.ReasoningFormats(pkg), nil
}

// GetReasoningEfforts lists Core's effort levels, lowest first, and the levels each reasoning
// format of the provider package accepts, for a model's efforts list.
func (a *App) GetReasoningEfforts(pkg string) (backend.ReasoningEffortChoices, error) {
	return backend.ReasoningEfforts(pkg), nil
}

func (a *App) SaveProviderCatalogScope(scope string, doc backend.ProviderCatalogDocument) (backend.ProviderCatalogDocument, error) {
	return a.backend.SaveProviderCatalogScope(scope, doc)
}

func (a *App) GetProviderCredentialStatus(scope, providerID string) (backend.CredentialStatus, error) {
	return a.backend.GetProviderCredentialStatus(scope, providerID)
}

// SaveProviderCredential stores the provider's key in the platform secret store and points its
// apiKey at a {secret:NAME} reference; the key itself is never returned or stored in the config.
func (a *App) SaveProviderCredential(scope, providerID, apiKey string) (backend.CredentialStatus, error) {
	return a.backend.SaveProviderCredential(scope, providerID, apiKey)
}

func (a *App) RemoveProviderCredential(scope, providerID string) (backend.CredentialStatus, error) {
	return a.backend.RemoveProviderCredential(scope, providerID)
}

func (a *App) StartAgent(sessionID string, config backend.AgentConfig) (backend.StartOutcome, error) {
	return a.backend.StartAgent(context.Background(), sessionID, config)
}

func (a *App) ContinueAgent(sessionID, content string, config backend.AgentConfig) (backend.StartOutcome, error) {
	return a.backend.ContinueAgent(context.Background(), sessionID, content, config)
}

func (a *App) StartProposedTask(parentSessionID, taskID string) (backend.ExecutionTask, error) {
	return a.backend.StartProposedTask(context.Background(), parentSessionID, taskID)
}

func (a *App) CancelSubtree(sessionID string) (backend.StopOutcome, error) {
	return a.backend.CancelSubtree(context.Background(), sessionID)
}

func (a *App) GetWorkflowSummary(sessionID string) (*backend.WorkflowSummary, error) {
	return a.backend.WorkflowSummary(context.Background(), sessionID)
}

// ApproveWorkflowGate approves gateID from shown, the summary the page displayed (DT-04c).
func (a *App) ApproveWorkflowGate(sessionID, gateID string, shown backend.WorkflowSummary) (*backend.WorkflowSummary, error) {
	return a.backend.ApproveWorkflowGate(context.Background(), sessionID, gateID, shown)
}

func (a *App) GetTaskState(sessionID string) (backend.TaskContextView, error) {
	return a.backend.TaskState(context.Background(), sessionID)
}

func (a *App) SetTaskBrief(sessionID, brief string) (backend.TaskStateInfo, error) {
	return a.backend.SetTaskBrief(context.Background(), sessionID, brief)
}

func (a *App) EditTaskReference(sessionID string, edit backend.TaskReferenceEdit) (backend.TaskStateInfo, error) {
	return a.backend.EditTaskReference(context.Background(), sessionID, edit)
}

func (a *App) EditTaskNote(sessionID string, edit backend.TaskNoteEdit) (backend.TaskStateInfo, error) {
	return a.backend.EditTaskNote(context.Background(), sessionID, edit)
}

// ThreadNotes returns one thread's notes with each cite's freshness (ADR-0010 D4).
func (a *App) ThreadNotes(sessionID string) ([]backend.ThreadNote, error) {
	return a.backend.ThreadNotes(context.Background(), sessionID)
}

func (a *App) ResolveThread(sessionID, state string) (backend.TaskStateInfo, error) {
	return a.backend.ResolveThread(context.Background(), sessionID, state)
}

func (a *App) ResetContext(sessionID string) (backend.TaskStateInfo, error) {
	return a.backend.ResetContext(context.Background(), sessionID)
}

func (a *App) GetSessionChecks(sessionID string) (backend.ChecksInfo, error) {
	return a.backend.SessionChecks(context.Background(), sessionID)
}

func (a *App) GetCheckResults(sessionID string, beforeSeq int64, limit int) ([]backend.CheckResult, error) {
	return a.backend.CheckResults(context.Background(), sessionID, beforeSeq, limit)
}

func (a *App) GetCheckArtifact(sessionID, hash string) (backend.CheckArtifact, error) {
	return a.backend.CheckArtifact(context.Background(), sessionID, hash)
}

func (a *App) AcceptCheck(sessionID, checkID string, target backend.CheckAcceptanceTarget) (backend.CheckResult, error) {
	return a.backend.AcceptCheck(context.Background(), sessionID, checkID, target)
}

func (a *App) SearchText(query, path string, limit int) (backend.SearchResult, error) {
	return a.backend.SearchText(context.Background(), query, path, limit)
}

func (a *App) FindFiles(pattern, path string, limit int) (backend.FileResult, error) {
	return a.backend.FindFiles(context.Background(), pattern, path, limit)
}

func (a *App) SessionSearchText(sessionID, query, path string, limit int) (backend.SearchResult, error) {
	return a.backend.SessionSearchText(context.Background(), sessionID, query, path, limit)
}

func (a *App) SessionFindFiles(sessionID, pattern, path string, limit int) (backend.FileResult, error) {
	return a.backend.SessionFindFiles(context.Background(), sessionID, pattern, path, limit)
}

func (a *App) GitStatus() (backend.GitStatus, error) {
	return a.backend.GitStatus(context.Background())
}

func (a *App) SessionGitStatus(sessionID string) (backend.GitStatus, error) {
	return a.backend.SessionGitStatus(context.Background(), sessionID)
}

func (a *App) GitDiff(path string, staged bool) (backend.GitDiff, error) {
	return a.backend.GitDiff(context.Background(), path, staged)
}

func (a *App) SessionGitDiff(sessionID, path string, staged bool) (backend.GitDiff, error) {
	return a.backend.SessionGitDiff(context.Background(), sessionID, path, staged)
}

func (a *App) GitStage(path string) (backend.GitActionResult, error) {
	return a.backend.GitStage(context.Background(), path)
}

func (a *App) SessionGitStage(sessionID, path string) (backend.GitActionResult, error) {
	return a.backend.SessionGitStage(context.Background(), sessionID, path)
}

func (a *App) GitUnstage(path string) (backend.GitActionResult, error) {
	return a.backend.GitUnstage(context.Background(), path)
}

func (a *App) SessionGitUnstage(sessionID, path string) (backend.GitActionResult, error) {
	return a.backend.SessionGitUnstage(context.Background(), sessionID, path)
}

func (a *App) GitRevert(path string) (backend.GitActionResult, error) {
	return a.backend.GitRevert(context.Background(), path)
}

func (a *App) SessionGitRevert(sessionID, path string) (backend.GitActionResult, error) {
	return a.backend.SessionGitRevert(context.Background(), sessionID, path)
}

func (a *App) GitCommit(message string) (backend.GitActionResult, error) {
	return a.backend.GitCommit(context.Background(), message)
}

func (a *App) SessionGitCommit(sessionID, message string) (backend.GitActionResult, error) {
	return a.backend.SessionGitCommit(context.Background(), sessionID, message)
}

func (a *App) GitPush() (backend.GitActionResult, error) {
	return a.backend.GitPush(context.Background())
}

func (a *App) SessionGitPush(sessionID string) (backend.GitActionResult, error) {
	return a.backend.SessionGitPush(context.Background(), sessionID)
}

func (a *App) RunShell(sessionID, command string) (backend.ShellResult, error) {
	return a.backend.RunShell(context.Background(), sessionID, command)
}

func (a *App) StartLSP(sessionID string, config backend.LSPConfig) (backend.LSPStatus, error) {
	return a.backend.StartLSP(context.Background(), sessionID, config)
}

func (a *App) StopLSP(sessionID string) error {
	return a.backend.StopLSP(context.Background(), sessionID)
}

func (a *App) GetLSPStatus(sessionID string) ([]backend.LSPServerStatus, error) {
	return a.backend.LSPStatus(context.Background(), sessionID)
}

func (a *App) GetMCPConfigs() ([]backend.MCPConfig, error) {
	return a.backend.MCPConfigs()
}

func (a *App) GetMCPConfigsScope(scope string) ([]backend.MCPConfig, error) {
	return a.backend.MCPConfigsScope(scope)
}

func (a *App) SaveMCPConfig(config backend.MCPConfig) error {
	return a.backend.MCPUpsertConfig(config)
}

func (a *App) SaveMCPConfigScope(scope string, config backend.MCPConfig) error {
	return a.backend.MCPUpsertConfigScope(scope, config)
}

func (a *App) DeleteMCPConfig(id string) error {
	return a.backend.MCPDeleteConfig(id)
}

func (a *App) DeleteMCPConfigScope(scope, id string) error {
	return a.backend.MCPDeleteConfigScope(scope, id)
}

func (a *App) StartMCP(sessionID, serverID string) (backend.MCPStatus, error) {
	return a.backend.MCPStart(context.Background(), sessionID, serverID)
}

func (a *App) StopMCP(sessionID, serverID string) error {
	return a.backend.MCPStop(context.Background(), sessionID, serverID)
}

func (a *App) GetMCPStatuses(sessionID string) ([]backend.MCPStatus, error) {
	return a.backend.MCPStatuses(context.Background(), sessionID)
}

func (a *App) GetMCPTools(sessionID string) ([]backend.MCPAgentTool, error) {
	return a.backend.MCPTools(context.Background(), sessionID)
}

func (a *App) RefreshMCPTools(sessionID, serverID string) error {
	return a.backend.MCPRefreshTools(context.Background(), sessionID, serverID)
}

func (a *App) GetSubagentTree(parentSessionID string) (backend.SubagentTreeView, error) {
	return a.backend.SubagentTree(context.Background(), parentSessionID)
}

func (a *App) GetSessionCheckpoints(sessionID string, limit int) ([]backend.SessionCheckpoint, error) {
	return a.backend.SessionCheckpoints(context.Background(), sessionID, limit)
}

func (a *App) GetSkills(scope string) ([]backend.Skill, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.Skills(ctx, scope)
}

func (a *App) GetSkillContent(identity backend.SkillContentIdentity) (string, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.SkillContent(ctx, identity)
}

func (a *App) SaveSkill(scope, id, content string) error {
	return a.backend.SaveSkill(scope, id, content)
}

func (a *App) DeleteSkill(scope, id string) error {
	return a.backend.DeleteSkill(scope, id)
}

func (a *App) SetSkillEnabled(scope, id string, enabled bool) error {
	return a.backend.SetSkillEnabled(scope, id, enabled)
}

func (a *App) GetToolPermissions() (backend.ToolPermissions, error) {
	return a.backend.ToolPermissions()
}

func (a *App) SaveToolPermissions(value backend.ToolPermissions) (backend.ToolPermissions, error) {
	return a.backend.SaveToolPermissions(value)
}

// ImportSources lists the session import sources whose plugin is running. A disabled or failed
// plugin has no source, so the import dialog shows an empty state instead of a list.
func (a *App) ImportSources() ([]backend.ImportSource, error) {
	return a.backend.ImportSources(context.Background())
}

// ListImportSessions lists one source's sessions for the import dialog. The source directory is
// always the source's default one; All widens the list from this workspace to every workspace.
func (a *App) ListImportSessions(source string, opts backend.ImportListOptions) ([]backend.ImportSessionSummary, error) {
	return a.backend.ListImportSessions(context.Background(), source, opts)
}

// PreviewImport reports what importing one session of a source would write; it writes nothing.
func (a *App) PreviewImport(source, path string) (backend.ImportPreview, error) {
	return a.backend.PreviewImport(context.Background(), source, "", path)
}

// ImportSession imports one session and its subagents as native sessions of this workspace.
// Importing a session imported before writes nothing and reports alreadyImported.
func (a *App) ImportSession(source, path string) (backend.ImportResult, error) {
	return a.backend.ImportSession(context.Background(), source, "", path)
}

// Plugins lists the registered plugins with their enablement, state and failures (ADR-0012) from
// the Host's redacted catalog (DT04-CR-04): symbolic locations and closed codes, no paths.
func (a *App) Plugins() (backend.PluginCatalog, error) {
	return a.backend.Plugins(context.Background())
}

// SetPluginEnabled enables or disables a plugin for every workspace and applies it to the open
// Engine now.
func (a *App) SetPluginEnabled(id string, enabled bool) error {
	return a.backend.SetPluginEnabled(context.Background(), id, enabled)
}

// GetBuildInfo reports the versions compiled into this binary: the Desktop app version and commit,
// the Core module (and whether it is a local replace), Core's runtime version, the toolchain and the
// build time. It reads no workspace, so Settings → About works before a project is open.
func (a *App) GetBuildInfo() buildInfo {
	return currentBuildInfo()
}

// GetAgents returns Core's merged agent catalog: the four built-ins first, then the custom agents.
// The retired Desktop agents.json is imported the first time this is read; the result rides along
// so the page can report what the import skipped.
func (a *App) GetAgents() (backend.AgentCatalog, error) {
	return a.backend.Agents()
}

// GetAgentPresets returns the compiled-in specialists the page may start a draft from. They are not
// in the catalog until the user saves one.
func (a *App) GetAgentPresets() ([]backend.AgentEntry, error) {
	return a.backend.AgentPresets()
}

// SaveAgent creates a custom agent (empty id) or updates one in the global file. A built-in keeps
// its name, description, use and ceilings; only its instructions, effort and models are written.
// globalDigest is the digest the page last read: a changed file is a conflict and nothing is written.
func (a *App) SaveAgent(globalDigest string, agent backend.AgentEntry) (backend.AgentCatalog, error) {
	return a.backend.SaveAgent(globalDigest, agent)
}

// DeleteAgent removes a custom agent from the global file; built-ins cannot be deleted.
func (a *App) DeleteAgent(globalDigest, id string) (backend.AgentCatalog, error) {
	return a.backend.DeleteAgent(globalDigest, id)
}

// DismissAgentImport closes the one-time agents.json notice; the record keeps what it says about
// the import, so the file still explains what happened.
func (a *App) DismissAgentImport() (backend.AgentCatalog, error) {
	return a.backend.DismissAgentImport()
}

// MigrateSubagentModel rewrites the retired subagentModel key in the global file and, when a
// workspace is open, in its lumencortex.json. It is the repair behind the load error that names it.
func (a *App) MigrateSubagentModel() (backend.SubagentModelMigration, error) {
	return a.backend.MigrateSubagentModel()
}
