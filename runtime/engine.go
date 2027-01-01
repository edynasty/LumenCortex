package runtime

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/agyimport"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/debugger"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/jobs"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/internal/ompsession"
	"github.com/edynasty/LumenCortex/internal/opencodeimport"
	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/schedule"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/internal/streambuf"
	"github.com/edynasty/LumenCortex/internal/terminal"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

const GoRuntimePreviewVersion = "0.4.1-preview"

// ErrRunHeld reports that another Engine, in this process or another, holds the
// session's run lock. Nothing was written.
var ErrRunHeld = errors.New("run is active in another process or engine")

// ErrSchemaTooNew reports that the workspace database was migrated by a newer binary. Open wrote
// nothing; upgrade the binary, or run `db downgrade` with the newer one.
var ErrSchemaTooNew = migrate.ErrSchemaTooNew

// ErrLegacyNodeDatabase reports that the workspace database was created by the legacy Node runtime.
// Node databases are not supported or migrated; Open wrote nothing. Use a new state directory.
var ErrLegacyNodeDatabase = migrate.ErrLegacyNodeDatabase

// ErrDatabaseInUse reports that a schema change could not take the exclusive schema lock because
// other processes kept the workspace open for the 30 s wait. Close them and retry.
var ErrDatabaseInUse = migrate.ErrDatabaseInUse

// DowngradeSchema returns the workspace database to schema version `to` with the numbered down
// migrations, newest first, in one transaction, after the same exclusive schema lock and scrubbed
// backup as an upgrade. The workspace must be closed everywhere: otherwise it fails with
// ErrDatabaseInUse after 30 s. A version without a down migration is refused with the database
// unchanged. It returns the version the database had and the one it has now.
func DowngradeSchema(ctx context.Context, opts Options, to int) (from, now int, err error) {
	_, loc, err := locateState(ctx, opts)
	if err != nil {
		return 0, 0, err
	}
	set, err := migrate.Embedded()
	if err != nil {
		return 0, 0, err
	}
	return migrate.Downgrade(ctx, loc.Path, set, to)
}

// Budget bounds one Engine's resources. MaxAgents > 0 is a host override: it replaces the
// configuration's concurrency.maxAgents for this Engine's lifetime (tests, embedded hosts).
type Budget struct {
	SoftBytes int64 `json:"softBytes"`
	HardBytes int64 `json:"hardBytes"`
	MaxAgents int   `json:"maxAgents"`
}

type Options struct {
	Workspace string
	// ProtectedBotRoot excludes daemon-managed private Homes from workspace file access.
	ProtectedBotRoot string
	// RepoDir overrides the state directory (tests and self-checks). Leave it empty: Core decides
	// where a workspace's state lives (ADR-0016). The binding check applies to it all the same.
	RepoDir string
	Budget  Budget
	// Plugins are host-supplied in-process extensions, registered after the built-in ones and started
	// with them (ADR-0012). A plugin that fails to start is marked failed; Open still succeeds.
	Plugins []pluginapi.Plugin
	// ProviderFactory builds the client of a catalog model before a run starts. nil uses the
	// OpenAI-compatible adapter (openai.FromModel).
	ProviderFactory ProviderFactory
	// Eval opts the host into isolated runtime plugins. nil keeps the existing tool surface.
	Eval *EvalOptions
	// LifecycleHooks are host-supplied versioned hooks; invalid hooks fail Open.
	LifecycleHooks []LifecycleHook
	// Debug is an explicit host adapter catalog; nil disables DAP execution.
	Debug *DebugOptions
	// Cognition says how this Engine maintains the project's cognition once EnableCognition was called
	// (R1b/T5a); nil uses the default model, no background maintenance and the default bounds.
	Cognition *CognitionOptions
	// DeferScheduler leaves the workspace scheduler stopped when Open or OpenContext returns:
	// neither missed-occurrence handling nor the scheduling loop runs until the caller calls
	// Engine.StartScheduler after committing workspace ownership. When false (the default),
	// Open and OpenContext start the scheduler before returning.
	DeferScheduler bool
}

type Engine struct {
	// shutdownDone is closed when the one teardown started by Close or Shutdown finishes; closeErr is written before
	// that close. Both are guarded by runsMu, which also counts jobAdmissions in flight.
	shutdownDone       chan struct{}
	shutdownInv        ShutdownInventory
	closeErr           error // release/teardown result; published before shutdownDone closes
	closeCatalogErr    error // advisory MCP catalog outcome; reported separately from release proof
	jobAdmissions      int
	oneShotRuns        sync.WaitGroup                // Add under runsMu before closing; includes terminal event publication.
	harnessProbes      map[string]context.CancelFunc // bounded setup-only processes, guarded by runsMu
	harnesses          harnessPool                   // exclusive per-session ACP peers and bounded option snapshots
	workspaceEffects   int                           // effects and resource transitions in flight, guarded by runsMu
	schedulerQuiescing bool                          // blocks new occurrences, not work already admitted
	// A job/effect transition or a Run leaving resources behind invalidates an
	// earlier inventory sample. Guarded by runsMu, as are the counts above.
	admissionRevision         uint64
	workspace                 string
	botHome                   *bot.Home // set only by OpenBotHome, never by workspace Options
	repoDir                   string
	policyDir                 toolPolicyLocation
	state                     StateInfo
	protected                 toolset.Protected
	worktreeRoot              string
	quarantineVault           QuarantineVaultConfig
	renameAtNoReplaceFn       func(fromDirFD int, fromName string, toDirFD int, toName string, fromPath, toPath string) error
	testHookAfterStopServices func(path string)
	afterEffectSample         func() // per-Engine fault-injection boundary, before the receipt transaction
	store                     *session.Store
	resources                 *resource.Manager
	repo                      *repository.Service
	events                    *eventBus
	replies                   liveReplies
	plugins                   *PluginRegistry
	hooks                     *hookDispatcher
	// lifecycleHooks are separate from plugin hooks and never grant authority.
	lifecycleHooksMu sync.RWMutex
	lifecycleHooks   *verify.Registry
	shell            *shell.Runner
	evalMu           sync.Mutex
	evalOptions      *EvalOptions
	evalManager      evalruntime.Host
	dapManager       *debugger.Manager
	dapMu            sync.Mutex
	dapGrants        map[string]debugAuthority
	notebookActive   sync.Map // session ID -> struct{}; activation never grants access to another session
	dapContext       context.Context
	dapCancel        context.CancelFunc
	// jobs is the background job queue of this process (ADR-0019 §3): the workers, the recovery of the
	// jobs of a dead owner, and the retention sweep. It is closed before the store.
	jobs *jobs.Manager
	// outputs keeps the command output bash results cut, for read_output.
	outputs    *outputs.Store
	lspMu      sync.Mutex
	lspClosing bool

	terminalsMu              sync.Mutex
	terminalInstanceIDPinned string
	terminals                *terminal.Manager
	terminalsClosed          bool
	lspRetiring              sync.WaitGroup
	lspRetireErr             error
	// noteMu makes the user-note limit check and the queueing of the add one step in this Engine.
	noteMu        sync.Mutex
	lspManagers   map[string]*lsp.Manager
	mcpRegistry   *mcp.Registry
	skillRegistry *skills.Registry
	// health is the model health registry: one per Engine, advisory, never persisted.
	health          *agent.Health
	providerFactory ProviderFactory
	// fixedMaxAgents is set when the host passed Budget.MaxAgents: the configuration's
	// concurrency.maxAgents is then not applied.
	fixedMaxAgents bool
	// runs are the loops executing in this Engine now, by session; a revocation cancels the ones it
	// fences and waits for them (revoke.go). runsMu guards it.
	runsMu  sync.Mutex
	runs    map[string]*trackedRun
	titles  map[string]*trackedRun // detached first-turn work; same cancellation and drain as runs
	closing bool
	// schedules fires the workspace's timers (ADR-0019 §4). schedMu guards the job queue and the
	// supervisor it fires into: the host binds both after Open, and the scheduler is told when they
	// change so it can retry the tasks that had nowhere to run.
	schedules     *schedule.Scheduler
	schedMu       sync.Mutex
	scheduledJobs scheduledJobs
	agentRunner   *RunSupervisor
	// log is the diagnostics logger every runtime component writes to; it is never nil, a discard
	// logger stands in when the diagnostics log could not be opened (diagnostics.go).
	log *slog.Logger
	// diag is the diagnostics log; nil when it could not be opened, and diagErr says why.
	diag    *diag.Log
	diagErr error
	// bridge is the event-to-log goroutine's state; nil when the log is unavailable.
	bridge *diagBridge
	// editing is the single write path every file tool commits through: its snapshot store is per session
	// and its write leases are shared by every run, so the collaboration layer can take one.
	editing *editing.Engine
	// cognitionMu serializes pass admission with shutdown; cognitionWG joins automatic loops and
	// complete manual passes after cognitionCancel cancels their shared Engine lifetime.
	cognition       *CognitionOptions
	cognitionMu     sync.Mutex
	cognitionBusy   bool
	cognitionAgain  bool
	cognitionClosed bool
	cognitionWG     sync.WaitGroup
	cognitionCtx    context.Context
	cognitionCancel context.CancelFunc
	// clock is the maintenance lease's time source; nil is the wall clock. A test sets it to stand in
	// for time passing (a lease expiring while its holder is stuck).
	clock func() time.Time
}

type Health struct {
	Version      string `json:"version"`
	Workspace    string `json:"workspace"`
	Database     string `json:"database"`
	Budget       Budget `json:"budget"`
	UsedBytes    int64  `json:"usedBytes"`
	ActiveAgents int    `json:"activeAgents"`
	Pressure     bool   `json:"pressure"`
}

type SessionInfo struct {
	Harness   string    `json:"harness"`
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Status    string    `json:"status"`
	Provider  string    `json:"provider,omitempty"`
	Model     string    `json:"model,omitempty"`
	// ModelRef is the catalog reference ("<provider>/<model>") the session is pinned to, empty
	// before the first Start of a session created by an older build. Provider and Model are
	// the provider id and upstream model id of the last Start, for display.
	ModelRef string `json:"modelRef,omitempty"`
	// Agent is the catalog agent the session is pinned to (ADR-0009), empty before its first Start.
	Agent    string          `json:"agent,omitempty"`
	Goal     string          `json:"goal"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Final    *string         `json:"final,omitempty"`
	Usage    json.RawMessage `json:"usage,omitempty"`
	Error    json.RawMessage `json:"error,omitempty"`
}

type Message struct {
	SessionID string          `json:"sessionId"`
	Seq       int64           `json:"seq"`
	Role      string          `json:"role"`
	JSON      json.RawMessage `json:"json"`
	// Withheld marks a row whose content no run of the session sends again: it carries content of a
	// revoked source, or the whole session is withdrawn or cannot be projected (DATA_AND_FAILURES §5).
	// The host still reads the row; privacy deletion is what removes it.
	Withheld bool `json:"withheld,omitempty"`
}

type StreamSnapshot struct {
	Head      []byte `json:"head"`
	Tail      []byte `json:"tail"`
	Total     int64  `json:"total"`
	Truncated bool   `json:"truncated"`
}

type ShellResult struct {
	Command   string         `json:"command"`
	ExitCode  int            `json:"exitCode"`
	StartedAt time.Time      `json:"startedAt"`
	Duration  time.Duration  `json:"duration"`
	Stdout    StreamSnapshot `json:"stdout"`
	Stderr    StreamSnapshot `json:"stderr"`
	Cancelled bool           `json:"cancelled"`
}

type SessionOptions struct {
	Harness      string   `json:"harness,omitempty"`
	HarnessPaths []string `json:"-"` // checkout-relative context, checked again under the run lease
	Goal         string   `json:"goal"`
	// Input is the session's first transcript row, written in the transaction that
	// creates the session. When empty the goal is the first row.
	Input      string           `json:"input,omitempty"`
	Images     []protocol.Image `json:"-"` // in-process user attachments, not a Host API extension
	Metadata   map[string]any   `json:"metadata,omitempty"`
	reservedID string
}

// ReserveID lets a host announce a draft before its first input, without opening
// storage. Pass these options to NewSession once. IDs cannot be supplied on the wire.
func (o *SessionOptions) ReserveID() (string, error) {
	if o.reservedID == "" {
		id, err := newSessionID()
		if err != nil {
			return "", err
		}
		o.reservedID = id
	}
	return o.reservedID, nil
}

type SessionHandle struct {
	engine *Engine
	ID     string `json:"id"`
}

// Open opens the workspace engine. It runs any pending schema migration and holds the schema lock
// shared until Close; see OpenContext.
func Open(opts Options) (*Engine, error) {
	return OpenContext(context.Background(), opts)
}

// OpenContext opens the workspace engine. Core decides where its state lives (ADR-0016): the
// configured central or workspace location, automatic discovery when unconfigured, or Options.RepoDir.
// ErrStorageConfig refuses an indeterminate location before any writes. The state is bound to the canonical workspace path,
// and every resource of the Engine (the state, configuration, file guard, shell, editing engine,
// MCP and skill roots, Git worktree root and default checkout) is rooted at that same canonical
// path: an alias retargeted after Open cannot move them to another directory.
// ErrStateBindingMismatch refuses a database bound to another workspace and
// ErrRepositoryCarriedState one that Git tracks, in both cases without opening a new empty state.
// Every Engine holds <state>/db.lock shared from Open to Close, and an older schema is migrated
// first under the exclusive lock (backup, scrub, checkpoint). ctx bounds the wait for that lock (at
// most 30 s) and cancels a migration in progress. It returns ErrSchemaTooNew, writing nothing, for a
// database a newer binary migrated, and ErrDatabaseInUse when other processes keep the workspace
// open for the whole wait.
func OpenContext(ctx context.Context, opts Options) (*Engine, error) {
	return openContextWithCatalogDeployment(ctx, opts, nativeCatalogDeployment)
}

// Kept private: no Host/Options/CLI/environment grant can substitute for a
// platform owner issuing a verified exclusion. A controlled test may exercise
// the common Engine startup body, but never installs a resolver in this entrypoint.
type catalogDeploymentResolver func(context.Context, string, string, string, string, string) (*mcp.CatalogParticipantSet, error)

func nativeCatalogDeployment(context.Context, string, string, string, string, string) (*mcp.CatalogParticipantSet, error) {
	return nil, nil
}
func openContextWithCatalogDeployment(ctx context.Context, opts Options, resolve catalogDeploymentResolver) (*Engine, error) {
	return openWorkspaceEngine(ctx, opts, resolve, "")
}

// OpenDispatchTarget opens an already bound project for one owned execution.
// It does not start jobs, plugins, scheduler catch-up, or background recovery.
// The daemon keeps it private until shutdown, never upgrading it in place.
func OpenDispatchTarget(ctx context.Context, opts Options, incarnation string) (*Engine, error) {
	if incarnation == "" {
		return nil, errors.New("dispatch target requires a database identity")
	}
	return openWorkspaceEngine(ctx, Options{Workspace: opts.Workspace, ProtectedBotRoot: opts.ProtectedBotRoot,
		ProviderFactory: opts.ProviderFactory, DeferScheduler: true}, nil, incarnation)
}

func openWorkspaceEngine(ctx context.Context, opts Options, resolve catalogDeploymentResolver, incarnation string) (*Engine, error) {
	workspace, loc, err := locateState(ctx, opts)
	if err != nil {
		return nil, err
	}
	// One canonical authority root: locateState resolves the opened spelling to the canonical
	// workspace the state is bound to, and every resource below is rooted there, so an alias
	// retargeted after Open cannot move its reads, configuration or worktrees.
	repoDir := loc.Path
	worktreeRoot := filepath.Join(filepath.Dir(workspace), "."+filepath.Base(workspace)+".lumencortex-worktrees")
	if incarnation != "" {
		exists, err := databaseExists(repoDir)
		if err != nil {
			return nil, err
		}
		if !exists || workspace != opts.Workspace {
			return nil, errors.New("dispatch target missing or moved")
		}
	}
	if err := loc.prepare(); err != nil {
		return nil, fmt.Errorf("prepare the state directory: %w", err)
	}
	store, err := session.OpenBound(ctx, repoDir, session.Binding{CanonicalPath: loc.Workspace, CoreVersion: GoRuntimePreviewVersion})
	if err != nil {
		return nil, err
	}
	if incarnation != "" && store.DBIncarnation() != incarnation {
		_ = store.Close()
		return nil, errors.New("dispatch target identity changed")
	}
	// Never carry policy from a store that failed its workspace binding.
	if err := loc.policyDir.carryCustom(); err != nil {
		_ = store.Close()
		return nil, err
	}
	loc.StateInfo.DBIncarnation = store.DBIncarnation()
	// The diagnostics log lives beside the database. A log that cannot be opened must not fail the
	// Engine: it falls back to a discard logger and DiagnosticStats reports the reason.
	diagLog, diagErr := openDiagnostics(repoDir, workspace)
	var engine *Engine
	defer func() {
		if engine == nil && diagLog != nil {
			_ = diagLog.Close()
		}
	}()
	// A run that writes the workspace's check definition file revokes the project's check approval in
	// the transaction that records the write (ADR-0017). The global file lies outside every workspace a
	// run's snapshots cover; a change to it still changes the set digest.
	store.WatchCheckDefinitions(loc.Workspace, config.FileName)
	repoService, err := repository.New(workspace)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	globalMCPPath := ""
	var trustPath string
	skillGlobalDir := ""
	pluginStatePath := ""
	// F9: the one global directory, the same on every OS. Files in directories earlier builds
	// used are reported by config.Load and are not read.
	if globalDir, dirErr := config.GlobalDir(); dirErr == nil {
		globalMCPPath, err = configfile.Select(filepath.Join(globalDir, config.MCPFileName))
		if err == nil {
			trustPath, err = configfile.Select(filepath.Join(globalDir, config.FileName))
		}
		if err != nil {
			_ = store.Close()
			return nil, err
		}
		skillGlobalDir = globalDir
		pluginStatePath = filepath.Join(globalDir, PluginStateFileName)
	}
	projectMCPPath, err := mcp.ProjectConfigPath(workspace)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	mcpRegistry, err := mcp.NewLayeredRegistry(workspace, globalMCPPath, projectMCPPath)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	// ADR-0013: the project mcp.json is a project input. The check runs on every start and every
	// tool listing, against the Engine workspace and never a session worktree, so withdrawing trust
	// blocks a project server without reopening the workspace. A configuration that does not load is
	// not trusted.
	// Tool catalogs are remembered under the state directory, so a run can offer a server's tools
	// without starting it (ADR-0021 §3). A server the registry stops by itself (idle timeout, crash) is
	// reported like an explicit stop.
	mcpRegistry.SetProjectTrust(func() bool {
		cfg, err := config.Load(workspace)
		if err != nil {
			return false
		}
		return cfg.Effective().Trusted
	})
	catalogDir := filepath.Join(repoDir, "mcp-catalog")
	var participating *mcp.CatalogParticipantSet
	var catalogStartupErr error
	if loc.Mode == StateExternal && globalMCPPath != "" && resolve != nil {
		participating, err = resolve(ctx, workspace, catalogDir, globalMCPPath, projectMCPPath, trustPath)
	}
	if err != nil {
		mcpRegistry.DisableManagedCatalog(err)
		catalogStartupErr = err
	} else if ce := mcpRegistry.ActivateCatalog(ctx, catalogDir, participating); ce != nil {
		catalogStartupErr = ce
		// Operational Catalog failure is advisory; live discovery/Engine still work.
		// registry keeps independently observable diagnostics rather than external debt.
	}
	// Only the base roots live on the Engine. Each run applies its own configuration view.
	home, _ := os.UserHomeDir()
	globalSkills, projectSkills := skills.DefaultRoots(skillGlobalDir, home, workspace)
	skillRegistry, err := skills.NewRegistry(globalSkills, projectSkills)
	if err != nil {
		_ = mcpRegistry.Close()
		_ = store.Close()
		return nil, err
	}
	if gitRoot, rootErr := repoService.GitRoot(context.Background()); rootErr == nil {
		worktreeRoot = filepath.Join(filepath.Dir(gitRoot), "."+filepath.Base(gitRoot)+".lumencortex-worktrees")
		_ = repoService.EnsureLocalExclude(context.Background(), repoDir)
	}
	engine = newEngineCore(store, loc.StateInfo, opts.Budget, opts.ProviderFactory)
	engine.policyDir = loc.policyDir
	engine.protected = loc.protected()
	engine.protected.PrivateRoot = opts.ProtectedBotRoot
	engine.worktreeRoot = worktreeRoot
	engine.repo = repoService
	engine.shell = shell.New(workspace)
	engine.lspManagers = make(map[string]*lsp.Manager)
	engine.mcpRegistry = mcpRegistry
	engine.skillRegistry = skillRegistry
	engine.evalOptions = cloneEvalOptions(opts.Eval)
	engine.diag, engine.diagErr = diagLog, diagErr
	if opts.Cognition != nil {
		c := *opts.Cognition
		engine.cognition = &c
	}
	engine.cognitionCtx, engine.cognitionCancel = context.WithCancel(context.Background())
	if diagLog != nil {
		engine.log = diagLog.Logger()
	}
	mcpRegistry.SetExecution(engine.executionLimits)
	engine.reportCatalogCleanup("workspace.open", catalogStartupErr)
	// One editing engine per workspace: a session's read snapshots and the collaboration layer's write
	// leases outlive a run. Each commit carries its toolset's path guard (editing.Plan.Host), so this
	// engine never writes through a guard of its own.
	editingEngine, err := editing.New(editing.Options{Root: workspace})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	engine.editing = editingEngine
	if err := engine.initDebug(opts.Debug); err != nil {
		_ = engine.Close()
		return nil, err
	}
	engine.bridge = engine.startDiagnosticsBridge()
	// The scheduler opens with the store and starts once the durable state is reconciled; it logs to the
	// diagnostics log (OBS-001).
	if err := engine.initScheduler(); err != nil {
		_ = engine.Close()
		return nil, err
	}
	// A server the registry stops by itself (idle timeout, crash) is reported like an explicit stop.
	mcpRegistry.SetStopHook(func(serverID, workspace, reason string) {
		engine.events.publish("mcp.stopped", "", map[string]any{
			"serverId":  serverID,
			"workspace": workspace,
			"reason":    reason,
		})
	})
	engine.hooks = newHookDispatcher(engine.events)
	for _, hook := range opts.LifecycleHooks {
		if err := engine.RegisterLifecycleHook(hook); err != nil {
			_ = engine.Close()
			return nil, err
		}
	}
	engine.plugins = newPluginRegistry(engine.events, engine.hooks, pluginStatePath)
	if incarnation != "" {
		return engine, nil
	}
	for _, source := range []pluginapi.SessionImportSource{
		ompsession.Plugin{}, agyimport.Plugin{}, opencodeimport.Plugin{},
		chatimport.Claude, chatimport.Codex, chatimport.VSCode,
	} {
		if err := engine.plugins.Register(source, true); err != nil {
			_ = engine.Close()
			return nil, err
		}
	}
	for _, plugin := range opts.Plugins {
		if err := engine.plugins.Register(plugin, false); err != nil {
			_ = engine.Close()
			return nil, err
		}
	}
	engine.plugins.StartAll(ctx)
	if err := engine.reconcileRunning(ctx); err != nil {
		_ = engine.Close()
		return nil, err
	}
	// The queue is recovered after the run reconciliation. A native child with an unresolved job is not settled here:
	// its live owner may still hold the job, so the explicit path reports it for repair. The Engine accepts a submission
	// only after this queue recovery.
	manager, err := engine.openJobs()
	if err != nil {
		_ = engine.Close()
		return nil, err
	}
	if err := manager.Start(ctx); err != nil {
		_ = engine.Close()
		return nil, err
	}
	engine.jobs = manager
	// Shell timers fire into this queue (ADR-0019 §4): bound before the scheduler starts, so its first
	// pass can fire them.
	engine.bindScheduledJobs(engine)
	engine.resumeDeletions(ctx)
	// Reconcile orphaned durable host command receipts AFTER reconcileRunning & resumeDeletions so
	// runs interrupted by SIGKILL and resumed privacy deletions settle their receipts durably before
	// this Engine serves new Host traffic (HP-P2 / P2-ENG-02).
	if err := engine.reconcileApplies(ctx); err != nil {
		_ = engine.Close()
		return nil, fmt.Errorf("reconcile checkout application receipts: %w", err)
	}
	if _, err := store.ReconcileOrphanedHostReceipts(ctx); err != nil {
		_ = engine.Close()
		return nil, fmt.Errorf("reconcile host command receipts: %w", err)
	}
	// Enforce bounded durable host receipt retention & retired-namespace GC on startup (WP-B1).
	if _, err := store.MaintainHostReceipts(ctx); err != nil {
		_ = engine.Close()
		return nil, fmt.Errorf("maintain host command receipts: %w", err)
	}
	if err := engine.recoverCognitiveRuns(ctx); err != nil {
		_ = engine.Close()
		return nil, fmt.Errorf("recover cognition: %w", err)
	}
	if !opts.DeferScheduler {
		if err := engine.schedules.Start(ctx); err != nil {
			_ = engine.Close()
			return nil, fmt.Errorf("start the scheduler: %w", err)
		}
	}
	return engine, nil
}

// newEngineCore binds the native loop's lifetime, capacity, durable events and provider
// factory. Workspace discovery, plugins and execution services are separate grants.
func newEngineCore(store *session.Store, state StateInfo, budget Budget, factory ProviderFactory) *Engine {
	if factory == nil {
		factory = defaultProviderFactory
	}
	e := &Engine{
		workspace: state.Workspace, repoDir: state.Path, state: state, store: store,
		resources: resource.New(resource.Budget{
			SoftBytes: budget.SoftBytes, HardBytes: budget.HardBytes,
			MaxAgents: cmp.Or(budget.MaxAgents, config.DefaultMaxAgents),
		}),
		fixedMaxAgents:  budget.MaxAgents > 0,
		events:          newEventBus(),
		health:          agent.NewHealth(nil),
		providerFactory: factory,
		outputs:         outputs.New(filepath.Join(state.Path, "outputs"), outputs.DefaultLimits),
		log:             discardLogger(),
	}
	e.events.store = store
	e.events.onFailure = func(sessionID string, err error) {
		e.log.Error("runtime event persistence failed", "session_id", sessionID, "error", err)
		e.runsMu.Lock()
		for id, run := range e.runs {
			if evalRunOwner(id) == sessionID {
				run.cancel()
			}
		}
		e.runsMu.Unlock()
	}
	return e
}

func (e *Engine) initScheduler() error {
	var err error
	e.schedules, err = schedule.New(schedule.Options{
		Store:       e.store,
		Actions:     scheduleActions{engine: e},
		Logger:      e.log,
		Notify:      e.scheduleFired,
		BeginEffect: e.beginScheduleEffect,
	})
	return err
}

// runDir is where the per-session run locks live, beside the database.
func (e *Engine) runDir() string { return filepath.Join(e.repoDir, "runs") }

// acquireRun takes the session's run lock without blocking. It returns
// session.ErrNotFound for an unknown session and ErrRunHeld when the lock is held.
func (e *Engine) acquireRun(ctx context.Context, sessionID string) (*runlock.Lock, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	lock, err := runlock.TryAcquire(e.runDir(), sessionID)
	if errors.Is(err, runlock.ErrHeld) {
		return nil, ErrRunHeld
	}
	return lock, err
}

// reconcileRunning reconciles every session whose durable status is "running"
// and whose run lock is free: nobody is running it, so its status and tail gap
// are residue of a dead process. A held lock means the run is live elsewhere and
// the session is left alone.
func (e *Engine) reconcileRunning(ctx context.Context) error {
	ids, err := e.store.RunningSessionIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		lock, err := runlock.TryAcquire(e.runDir(), id)
		if errors.Is(err, runlock.ErrHeld) {
			continue
		}
		if err != nil {
			return err
		}
		err = e.store.ReconcileOnOpen(ctx, id)
		err = errors.Join(err, lock.Release())
		if err != nil {
			return fmt.Errorf("reconcile session %s: %w", id, err)
		}
	}
	return nil
}

// Close is the synchronous resource finalizer: it starts the one teardown and returns its error once that
// teardown finished. It never reports a successful shutdown while a resource is still held. The user-facing normal
// close with a confirmation step is Shutdown (shutdown.go).
func (e *Engine) Close() error {
	e.runsMu.Lock()
	done := e.beginShutdownLocked()
	e.runsMu.Unlock()
	<-done
	if e.closeCatalogErr != nil {
		return errors.Join(e.closeErr, e.closeCatalogErr)
	}
	return e.closeErr
}

// beginShutdownLocked starts the teardown once and returns the channel that closes when it has finished. The
// caller holds runsMu.
func (e *Engine) beginShutdownLocked() <-chan struct{} {
	if e.shutdownDone == nil {
		e.closing = true
		for _, job := range e.titles {
			job.cancel()
		}
		for _, cancel := range e.harnessProbes {
			cancel()
		}
		if stop := e.harnesses.stop; stop != nil {
			close(stop)
		}
		if e.schedules != nil {
			e.schedules.BeginClose()
		}
		e.shutdownDone = make(chan struct{})
		done := e.shutdownDone
		go func() {
			e.closeErr = e.close()
			close(done)
		}()
	}
	return e.shutdownDone
}

func (e *Engine) close() error {
	// Running jobs are asked to stop first, TERM before a grace period (ADR-0019 §3), before the scheduler and runs
	// stop: a run's cancellation must not bypass the graceful stop.
	if e.jobs != nil {
		e.jobs.BeginDrain()
	}
	var closeErr error
	e.InvalidateHarnesses()
	e.harnesses.watch.Wait()
	// The scheduler stops next: it starts jobs and runs, which the managers below own. The job drain began above.
	if e.schedules != nil {
		closeErr = errors.Join(closeErr, e.schedules.Close())
	}
	e.stopCognition()
	if runner := e.agentRunnerRef(); runner != nil {
		runner.Close()
	}
	closeErr = errors.Join(closeErr, e.cancelRuns(context.Background(), func(string) bool { return true }))
	// One-shot supervisors never own schedules. A tracked run leaves the map before
	// its supervisor publishes run.stopped and subagent.stopped; drain both first.
	e.oneShotRuns.Wait()
	e.runsMu.Lock()
	closeErr = errors.Join(closeErr, e.harnesses.cleanupErr)
	e.runsMu.Unlock()
	// Every admitted maintenance pass settles its lease while the store is still open, including
	// manual verification that continues after the nested model run ended.
	e.cognitionWG.Wait()
	closeErr = errors.Join(closeErr, e.closeEval())
	closeErr = errors.Join(closeErr, e.closeDebug())
	if e.plugins != nil {
		closeErr = errors.Join(closeErr, e.plugins.StopAll(context.Background()))
	}
	e.lspMu.Lock()
	e.lspClosing = true
	managers := make([]*lsp.Manager, 0, len(e.lspManagers))
	for _, manager := range e.lspManagers {
		managers = append(managers, manager)
	}
	e.lspManagers = make(map[string]*lsp.Manager)
	e.lspMu.Unlock()
	for _, manager := range managers {
		closeErr = errors.Join(closeErr, manager.Close())
	}
	closeErr = errors.Join(closeErr, e.closeTerminals())
	e.lspRetiring.Wait()
	closeErr = errors.Join(closeErr, e.lspRetireErr)
	if e.mcpRegistry != nil {
		result := e.mcpRegistry.CloseResult()
		closeErr = errors.Join(closeErr, result.ReleaseErr)
		e.closeCatalogErr = result.CatalogErr
		e.reportCatalogCleanup("workspace.close", result.CatalogErr)
	}
	// The job manager goes before the store: Close cancels the jobs this Engine runs and records their
	// state while the database is still open.
	if e.jobs != nil {
		closeErr = errors.Join(closeErr, e.jobs.Close())
	}
	e.events.close()
	// The bus is closed: the bridge drains what it was delivered and returns, so no event record is
	// lost to Close and no goroutine outlives the Engine.
	if e.bridge != nil {
		e.bridge.stop()
		<-e.bridge.done
	}
	// The diagnostics log is closed last, after the store: everything that can log during Close has
	// logged by then, and the writer flushes what is left.
	return errors.Join(closeErr, e.store.Close(), e.closeDiagnostics())
}

// Plugins lists the registered extensions with their enablement, state and failures (ADR-0012).
func (e *Engine) Plugins() PluginCatalog { return e.plugins.Catalog() }

// SetPluginEnabled records a plugin's enablement for every workspace and applies it to this Engine
// now. Other open Engines apply it when they next open.
func (e *Engine) SetPluginEnabled(ctx context.Context, id string, enabled bool) error {
	release, admitted := e.beginWorkspaceEffect()
	if !admitted {
		return errPluginClosed
	}
	defer release()
	return e.plugins.SetEnabled(ctx, id, enabled)
}

// ReconcilePluginsDesired applies a persisted global desired disabled-plugin map to this Engine
// without re-writing plugins.json (used by the HP-P2 daemon single-writer coordinator).
func (e *Engine) ReconcilePluginsDesired(ctx context.Context, disabled map[string]bool) error {
	if e.plugins == nil {
		return nil
	}
	release, admitted := e.beginWorkspaceEffect()
	if !admitted {
		return errPluginClosed
	}
	defer release()
	return e.plugins.ReconcileDesired(ctx, disabled)
}

// ReloadMCPConfig updates this Engine's in-memory MCP registry for scope ("global" or "project")
// after the daemon single-writer commits mcp.json under CAS, stopping any removed or changed servers.
func (e *Engine) ReloadMCPConfig(scope string, configs map[string]mcp.Config) error {
	if e.mcpRegistry == nil {
		return nil
	}
	return e.mcpRegistry.ReloadScope(scope, configs)
}

// PrepareReloadMCPConfig orders in-memory publication with the daemon's disk
// CAS. Its returned release must run outside the daemon coordinator lock.
func (e *Engine) PrepareReloadMCPConfig(scope string, configs map[string]mcp.Config) (func() error, error) {
	return e.PrepareReloadMCPConfigForCommand("", scope, configs)
}

// PrepareReloadMCPConfigForCommand orders in-memory publication with the daemon's disk CAS and
// attributes detached MCP server releases to commandID in addition to each detached server
// instance and generation.
func (e *Engine) PrepareReloadMCPConfigForCommand(commandID, scope string, configs map[string]mcp.Config) (func() error, error) {
	if e.mcpRegistry == nil {
		return nil, mcp.ErrScopeUnavailable
	}
	return e.mcpRegistry.PrepareReloadScopeForCommand(commandID, scope, configs)
}

// PrepareMCPReloadRelease is the two-phase reload for owners of durable external cleanup
// obligations. Only release errors invalidate their proof. The registry still retains failed
// catalog retirements for its bounded retries, and diagnostics identify the cache failure.
func (e *Engine) PrepareMCPReloadRelease(scope string, configs map[string]mcp.Config) (func() error, error) {
	return e.PrepareMCPReloadReleaseForCommand("", scope, configs)
}

// PrepareMCPReloadReleaseForCommand returns external-release evidence for the daemon's
// durable command; Catalog diagnostics remain independently observable even during shutdown.
func (e *Engine) PrepareMCPReloadReleaseForCommand(commandID, scope string, configs map[string]mcp.Config) (func() error, error) {
	if e.mcpRegistry == nil {
		return nil, mcp.ErrScopeUnavailable
	}
	finish, err := e.mcpRegistry.PrepareReloadScopeObservedForCommand(commandID, scope, configs, func(err error) {
		e.reportCatalogCleanup("mcp.config.update", err)
	})
	if err != nil {
		return nil, err
	}
	return func() error { return finish().ReleaseErr }, nil
}

// The serial distinguishes simultaneous operations, including across overlapping Engines. The
// process epoch distinguishes histories appended to the same workspace's log after a restart.
var catalogDiagnosticEpoch = fmt.Sprintf("%x-%x", time.Now().UnixNano(), os.Getpid())
var catalogDiagnosticSeq atomic.Uint64

// ReportMCPCatalogFinalization reports independent Catalog metadata failure;
// it is not evidence of external resource release.
func (e *Engine) ReportMCPCatalogFinalization(err error) {
	e.reportCatalogCleanup("mcp.config.update", err)
}

func (e *Engine) reportCatalogCleanup(operation string, err error) {
	if err != nil && e.log != nil {
		id := fmt.Sprintf("%s-%x", catalogDiagnosticEpoch, catalogDiagnosticSeq.Add(1))
		e.log.Error("mcp.catalog.persistence_failed", "failure_id", id, "operation", operation, "error", err)
	}
}

// Health reports the Engine's state. The agent limit is the configured one when the configuration
// loads, else the limit the last run start applied.
func (e *Engine) Health() Health {
	_, _ = e.concurrency()
	budget := e.resources.Budget()
	return Health{
		Version:   GoRuntimePreviewVersion,
		Workspace: e.workspace,
		Database:  e.store.Path(),
		Budget: Budget{
			SoftBytes: budget.SoftBytes,
			HardBytes: budget.HardBytes,
			MaxAgents: budget.MaxAgents,
		},
		UsedBytes:    e.resources.UsedBytes(),
		ActiveAgents: e.resources.ActiveAgents(),
		Pressure:     e.resources.UnderPressure(),
	}
}

// StateRevision is a describe-only polling hint. Never call it inside a store
// transaction or a commit guard. An absent hint requires a full read.
func (s *RunSupervisor) StateRevision(ctx context.Context) (string, error) {
	if s == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	e := s.engine
	stamp, err := e.store.ActivityStamp(ctx)
	if err != nil {
		return "", err
	}
	s.mu.RLock()
	generation, idle := s.generation, s.idleStamp == stamp
	s.mu.RUnlock()
	base := fmt.Sprintf("%s:%d:%d", stamp, e.EventStats().Published, generation)
	if idle {
		return base, nil
	}
	// Only a known-empty durable running set is reusable. A peer can die
	// without writing SQLite or publishing an event; re-probe those locks.
	rows, more, err := e.store.RunningSessions(ctx, 32)
	if err != nil || more {
		return "", err
	}
	if len(rows) == 0 {
		s.mu.Lock()
		s.idleStamp = stamp
		s.mu.Unlock()
		return base, nil
	}
	var live strings.Builder
	live.WriteString(base)
	for _, r := range rows {
		obs, err := e.observeIdentity(ctx, s, r.ID, RunIdentity{RunID: r.CurrentRunID, Epoch: r.RunEpoch, Status: "running"})
		if err != nil {
			return "", err
		}
		// The durable stamp fixes the ordered run identities. Owner changes
		// from foreign to unknown when the peer loses its OS lock.
		live.WriteByte(':')
		live.WriteString(obs.Owner)
	}
	return live.String(), nil
}

// concurrency reads the concurrency limits in force now and applies the process limit to
// resource manager, so a saved change takes effect at the next run start without reopening the
// Engine. A host-fixed Budget.MaxAgents wins over the configuration.
func (e *Engine) concurrency() (config.Concurrency, error) {
	if e.botHome != nil {
		return config.Concurrency{MaxAgents: e.resources.MaxAgents()}, nil
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return config.Concurrency{}, err
	}
	limits := cfg.Effective().Concurrency
	if e.fixedMaxAgents {
		limits.MaxAgents = e.resources.MaxAgents()
	} else {
		e.resources.SetMaxAgents(limits.MaxAgents)
	}
	return limits, nil
}

// A broken reload must not silently grant the daemon's entire environment to
// queued jobs, host shells or MCP discovery when provider bindings are unknown.
func (e *Engine) executionLimits() config.Execution {
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return config.RestrictedExecution()
	}
	return cfg.Effective().Execution
}

func (e *Engine) Events(buffer int) (<-chan Event, func()) { return e.events.subscribe(buffer) }

// EventStats returns the event bus counters (see EventStats). Publishing never
// waits for a subscriber; a subscriber that cannot keep up loses its oldest events
// and Dropped counts each loss.
func (e *Engine) EventStats() EventStats { return e.events.stats() }

func newSessionID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "session_" + hex.EncodeToString(buf), nil
}

// NewSession creates a session and writes its first transcript row (opts.Input,
// else the goal) in the same transaction. A goal that is empty after
// strings.TrimSpace is rejected. opts.Metadata is host-owned: it cannot set the
// core-owned keys or change the separately stored executor binding.
func (e *Engine) NewSession(ctx context.Context, opts SessionOptions) (*SessionHandle, error) {
	if e.botHome != nil {
		return nil, ErrHostIntentUnsupported
	}
	if opts.Metadata != nil {
		raw, err := json.Marshal(opts.Metadata)
		if err != nil {
			return nil, err
		}
		if err := session.CheckHostMetadata(raw); err != nil {
			return nil, err
		}
	}
	if err := e.validateSessionHarness(ctx, opts); err != nil {
		return nil, err
	}
	return e.createSession(ctx, opts)
}

// createSession is the core path: opts.Metadata may carry core-owned keys. When the first row is
// composed from other sessions' content, derivedFrom names them: the row is recorded as derived from
// each in the creating transaction, so revoking one of them reaches the new session.
func (e *Engine) createSession(ctx context.Context, opts SessionOptions, derivedFrom ...string) (*SessionHandle, error) {
	return e.createLinkedSession(ctx, opts, nil, derivedFrom...)
}

// createLinkedSession creates a session. With relation, the child and its edge to the parent commit in one transaction;
// a session is either linked to a parent or derived from sources, never both.
func (e *Engine) createLinkedSession(ctx context.Context, opts SessionOptions, relation *session.Relation, derivedFrom ...string) (*SessionHandle, error) {
	if relation != nil && len(derivedFrom) != 0 {
		return nil, errors.New("a linked session cannot also be derived from other sessions")
	}
	if strings.TrimSpace(opts.Goal) == "" {
		return nil, errors.New("session goal is required")
	}
	id, err := opts.ReserveID()
	if err != nil {
		return nil, err
	}
	handle, err := e.persistSession(ctx, id, opts, relation, derivedFrom...)
	if err != nil {
		return nil, err
	}
	e.announceSession(ctx, id, opts.Goal)
	return handle, nil
}

// persistSession commits the session row, its first message and, when relation is non-nil, its edge. It publishes
// nothing: the caller announces the session once the commit has happened.
func (e *Engine) persistSession(ctx context.Context, id string, opts SessionOptions, relation *session.Relation, derivedFrom ...string) (*SessionHandle, error) {
	metadata := []byte("{}")
	if opts.Metadata != nil {
		var err error
		metadata, err = json.Marshal(opts.Metadata)
		if err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	v := session.Session{
		ID: id, CreatedAt: now, UpdatedAt: now, Status: "created",
		Goal: opts.Goal, Metadata: metadata,
		Executor: session.HarnessBinding{Harness: opts.Harness, Paths: opts.HarnessPaths},
	}
	if err := protocol.ValidateImages(opts.Images); err != nil {
		return nil, err
	}
	first := opts.Input
	if first == "" && len(opts.Images) == 0 {
		first = opts.Goal
	}
	msg := protocol.Message{Role: "user", Content: first, Images: opts.Images}
	var err error
	switch {
	case relation != nil:
		edge := *relation
		edge.ChildSessionID = id
		if relation.Launch != nil {
			launch := *relation.Launch
			launch.ChildID = id
			edge.Launch = &launch
		}
		err = e.store.CreateChildWithMessage(ctx, v, msg, edge)
	case len(derivedFrom) > 0:
		err = e.store.CreateDerivedSession(ctx, v, msg, derivedFrom)
	default:
		err = e.store.CreateWithMessage(ctx, v, msg)
	}
	if err != nil {
		return nil, err
	}
	return &SessionHandle{engine: e, ID: id}, nil
}

// announceSession publishes a committed session's creation: its event and journal row.
func (e *Engine) announceSession(ctx context.Context, id, goal string) {
	e.events.publish("session.start", id, map[string]any{"goal": goal})
	_ = e.store.Journal(ctx, "session.start", map[string]any{"sessionId": id, "goal": goal})
}

func sessionInfo(v session.Session) SessionInfo {
	return SessionInfo{
		ID: v.ID, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Status: v.Status,
		Harness:  v.Executor.Harness,
		Provider: v.Provider, Model: v.Model, ModelRef: v.ModelRef, Agent: v.AgentID, Goal: v.Goal, Metadata: v.Metadata,
		Final: v.Final, Usage: v.Usage, Error: v.Error,
	}
}

func (e *Engine) Session(ctx context.Context, id string) (*SessionHandle, SessionInfo, error) {
	v, err := e.store.Get(ctx, id)
	if err != nil {
		return nil, SessionInfo{}, err
	}
	return &SessionHandle{engine: e, ID: id}, sessionInfo(v), nil
}

// RunIdentity is the durable identity of a session's current run (SR-01): the run id the newest Start
// committed and the session epoch it advanced to, with the session's status and error read in the same
// row, so the status belongs to that run. RunID and Epoch are zero before the first Start. Run ids are
// unique, so RunID alone names one run; Epoch orders the runs of one session.
type RunIdentity struct {
	RunID  string          `json:"runId,omitempty"`
	Epoch  int64           `json:"epoch,omitempty"`
	Status string          `json:"status"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// RunIdentity reads the session's durable run identity from its row, not from any process's memory: it
// names the newest run even when another Engine started it.
func (e *Engine) RunIdentity(ctx context.Context, sessionID string) (RunIdentity, error) {
	v, err := e.store.Get(ctx, sessionID)
	if err != nil {
		return RunIdentity{}, err
	}
	return RunIdentity{RunID: v.CurrentRunID, Epoch: v.RunEpoch, Status: v.Status, Error: v.Error}, nil
}

// ObservedRunInfo combines durable session run identity with live local-supervisor and cross-process
// OS run-lock observation (HP-14 / HP-G07/08). Owner is "local" from the run's admission by sup until it
// has released the session's run lock, which is after it stored its final Status. Outside sup it is
// "foreign" when the durable status is "running" and another live Engine/process holds the lock,
// "unknown" when it is "running" without a proven live owner, and "" otherwise.
type ObservedRunInfo struct {
	SessionID       string
	RunID           string
	Epoch           int64
	Status          string
	ActiveHere      bool
	Owner           string
	CancelRequested bool
	StartedAt       *time.Time
}

// ObserveRun reads the authoritative durable run identity of sessionID and classifies live ownership
// across local supervisor and foreign OS run-lock holders. A run of sup is active until it has released
// the run lock, whatever status it stored, so ActiveHere == false means that run no longer refuses a
// Start or a gate approval. A foreign run is reported while its durable status is "running"; the lock of
// an ended session is not probed, because a probe holds it for a moment and would refuse a Start.
func (e *Engine) ObserveRun(ctx context.Context, sup *RunSupervisor, sessionID string) (ObservedRunInfo, error) {
	id, err := e.RunIdentity(ctx, sessionID)
	if err != nil {
		return ObservedRunInfo{}, err
	}
	if testHookAfterObserveRead != nil {
		testHookAfterObserveRead()
	}
	return e.observeIdentity(ctx, sup, sessionID, id)
}

// observeIdentity classifies a durable row, whether read by itself or from RunningSessions.
func (e *Engine) observeIdentity(ctx context.Context, sup *RunSupervisor, sessionID string, id RunIdentity) (ObservedRunInfo, error) {
	for {
		obs := ObservedRunInfo{
			SessionID: sessionID,
			RunID:     id.RunID,
			Epoch:     id.Epoch,
			Status:    id.Status,
		}
		if sup != nil && id.RunID != "" {
			sup.mu.RLock()
			run := sup.runs[sessionID]
			if run != nil && (run.runID == id.RunID || run.admissionID == id.RunID) {
				started := run.startedAt
				obs.ActiveHere, obs.Owner = true, "local"
				obs.CancelRequested, obs.StartedAt = run.cancelRequested, &started
			}
			sup.mu.RUnlock()
			if obs.ActiveHere {
				return obs, nil
			}
		}
		if id.Status != "running" {
			return obs, nil
		}
		// The run can have left sup since the initial read. Do not take a shared probe on a
		// session already known to be idle: it could briefly refuse the next Start.
		now, err := e.RunIdentity(ctx, sessionID)
		if err != nil {
			return ObservedRunInfo{}, err
		}
		if now.RunID != id.RunID || now.Status != id.Status {
			id = now
			continue
		}
		if testHookBeforeObserveProbe != nil {
			testHookBeforeObserveProbe()
		}
		held, lockErr := runlock.ExclusiveHeld(e.runDir(), sessionID)
		// The lock could belong to a successor. Attribute it only to the same durable run.
		now, err = e.RunIdentity(ctx, sessionID)
		if err != nil {
			return ObservedRunInfo{}, err
		}
		if now.RunID != id.RunID || now.Status != id.Status {
			id = now
			continue
		}
		if lockErr == nil && held {
			obs.Owner = "foreign"
		} else {
			obs.Owner = "unknown"
		}
		return obs, nil
	}
}

// ObservedActiveRuns merges local supervisor active runs with durable SQLite running sessions owned
// by foreign Engines/processes (HP-14 / HP-G07/08), bounded by limit. As in ObserveRun, a local run is
// listed with its durable status, and only while it is still the session's newest run.
func (e *Engine) ObservedActiveRuns(ctx context.Context, sup *RunSupervisor, limit int) ([]ObservedRunInfo, bool, error) {
	if limit <= 0 {
		limit = 200
	}
	seen := make(map[string]bool, limit)
	out := make([]ObservedRunInfo, 0, limit)
	truncated := false

	if sup != nil {
		localRows, moreLocal := sup.HostActiveRuns(limit)
		if moreLocal {
			truncated = true
		}
		for _, r := range localRows {
			id, err := e.RunIdentity(ctx, r.SessionID)
			if errors.Is(err, session.ErrNotFound) {
				continue // it ended and its session was deleted
			}
			if err != nil {
				return nil, false, err
			}
			if id.RunID != r.RunID {
				continue // it released the lock to a newer run, which the durable rows below name
			}
			obs, err := e.observeIdentity(ctx, sup, r.SessionID, id)
			if errors.Is(err, session.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, false, err
			}
			if obs.ActiveHere {
				seen[r.SessionID] = true
				out = append(out, obs)
			}
		}
	}

	// Query SQLite for durable running sessions not already accounted for by sup.
	queryLimit := limit + len(seen)
	if queryLimit > 500 {
		queryLimit = 500
	}
	durableRows, moreDurable, err := e.store.RunningSessions(ctx, queryLimit)
	if err != nil {
		return nil, false, err
	}
	if moreDurable {
		truncated = true
	}
	for _, r := range durableRows {
		if seen[r.ID] {
			continue
		}
		if len(out) >= limit {
			truncated = true
			break
		}
		obs, err := e.observeIdentity(ctx, sup, r.ID, RunIdentity{RunID: r.CurrentRunID, Epoch: r.RunEpoch, Status: "running"})
		if errors.Is(err, session.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if obs.ActiveHere || obs.Status == "running" {
			out = append(out, obs)
		}
	}
	return out, truncated, nil
}

func (e *Engine) ListSessions(ctx context.Context, limit, offset int) ([]SessionInfo, error) {
	items, err := e.store.List(ctx, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(items))
	for _, item := range items {
		out = append(out, sessionInfo(item))
	}
	return out, nil
}

// SessionCursorInfo pairs a projected SessionInfo with its exact raw SQLite updated_at keyset value.
type SessionCursorInfo struct {
	Info         SessionInfo
	UpdatedAtRaw string
}

// ListSessionsKeyset returns sessions ordered by (updated_at DESC, id DESC) strictly older than
// (beforeUpdatedAtRaw, beforeID) for cursor-consistent pagination without offset drift (V12-02).
func (e *Engine) ListSessionsKeyset(ctx context.Context, beforeUpdatedAtRaw, beforeID string, limit int) ([]SessionCursorInfo, error) {
	items, err := e.store.ListKeyset(ctx, beforeUpdatedAtRaw, beforeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]SessionCursorInfo, 0, len(items))
	for _, item := range items {
		out = append(out, SessionCursorInfo{
			Info:         sessionInfo(item.Session),
			UpdatedAtRaw: item.UpdatedAtRaw,
		})
	}
	return out, nil
}

// VisitHostSessions streams a visible keyset page in one read snapshot. The
// visitor must only project its argument and return the remaining encoded byte
// budget (negative if the item did not fit). The result indicates more rows.
func (e *Engine) VisitHostSessions(ctx context.Context, beforeUpdatedAtRaw, beforeID string, limit int, details bool, visit func(SessionCursorInfo) (int, error)) (bool, error) {
	if visit == nil {
		return false, session.ErrInvalid
	}
	return e.store.VisitHostSessions(ctx, beforeUpdatedAtRaw, beforeID, limit, details, func(item session.SessionCursorItem) (int, error) {
		return visit(SessionCursorInfo{Info: sessionInfo(item.Session), UpdatedAtRaw: item.UpdatedAtRaw})
	})
}

// ConfirmSessionMembership delegates to the workspace's single authorized read snapshot.
// revision derives only the Host equality token from the projected in-memory row.
func (e *Engine) ConfirmSessionMembership(ctx context.Context, ids []string, revision func(SessionInfo) string) ([]session.SessionMembership, error) {
	if revision == nil {
		return nil, session.ErrInvalid
	}
	return e.store.ConfirmSessionMembership(ctx, ids, func(row session.Session) string {
		return revision(sessionInfo(row))
	})
}

func (s *SessionHandle) RecentMessages(ctx context.Context, limit int) ([]Message, error) {
	items, err := s.engine.store.RecentMessages(ctx, s.ID, limit)
	if err != nil {
		return nil, err
	}
	return s.engine.hostMessages(ctx, s.ID, items)
}

func streamSnapshot(v streambuf.Snapshot) StreamSnapshot {
	return StreamSnapshot{Head: v.Head, Tail: v.Tail, Total: v.Total, Truncated: v.Truncated}
}

func shellResult(v shell.Result) ShellResult {
	return ShellResult{
		Command: v.Command, ExitCode: v.ExitCode, StartedAt: v.StartedAt, Duration: v.Duration,
		Stdout: streamSnapshot(v.Stdout), Stderr: streamSnapshot(v.Stderr), Cancelled: v.Cancelled,
	}
}

func (s *SessionHandle) RunShell(ctx context.Context, command string) (ShellResult, error) {
	if s.engine.botHome != nil {
		return ShellResult{}, ErrHostIntentUnsupported
	}
	if command == "" {
		return ShellResult{}, errors.New("shell command is required")
	}
	workspace, lease, err := s.engine.leaseWorkspace(ctx, s.ID)
	if err != nil {
		return ShellResult{}, err
	}
	defer lease.Release()
	runner := *s.engine.shell
	runner.Workspace, runner.Execution = workspace, s.engine.executionLimits()
	s.engine.events.publish("tool.start", s.ID, hostShellEvent{"name": "shell", "command": command})
	result, err := runner.Run(ctx, command, func(chunk shell.StreamEvent) {
		s.engine.events.publish("tool.output", s.ID, map[string]any{
			"name": "shell", "stream": chunk.Stream, "chunk": string(chunk.Chunk),
		})
	})
	payload := hostShellEvent{
		"name": "shell", "command": command, "exitCode": result.ExitCode,
		"stdoutBytes": result.Stdout.Total, "stderrBytes": result.Stderr.Total,
		"cancelled": result.Cancelled,
	}
	if err != nil {
		payload["error"] = err.Error()
	}
	s.engine.events.publish("tool.end", s.ID, payload)
	// The journal row names the session and the outcome, never the command: the command line is
	// content, and this row is a trace. The event above still carries it for the Desktop.
	_ = s.engine.store.Journal(context.Background(), "tool.shell", map[string]any{
		"sessionId": s.ID, "name": "shell", "exitCode": result.ExitCode,
		"stdoutBytes": result.Stdout.Total, "stderrBytes": result.Stderr.Total,
		"cancelled": result.Cancelled,
	})
	return shellResult(result), err
}

func (e *Engine) ReserveWorkingMemory(bytes int64) (func(), error) {
	return e.resources.Reserve(bytes)
}

func (e *Engine) String() string {
	h := e.Health()
	return fmt.Sprintf("LumenCortex Go runtime %s (%s)", h.Version, h.Workspace)
}
