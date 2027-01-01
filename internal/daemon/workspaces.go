package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/migrate"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

const (
	// Default daemon-wide workspace pool budgets and idle-close timings (HP-14).
	DefaultMaxWorkspaces           = 16
	DefaultMaxMemoryBytes          = 2 << 30 // 2 GiB daemon-wide heap admission cap
	DefaultPerWorkspaceMemoryBytes = 64 << 20
	DefaultIdleWorkspaceTimeout    = 5 * time.Minute
	DefaultIdleSweepInterval       = 30 * time.Second
)

// WorkspaceManagerConfig configures how the daemon opens Core Engines for canonical workspaces.
type WorkspaceManagerConfig struct {
	debugStateDir      string
	botRoot            string // canonical private tree, never an attachment target
	ProductVersion     string
	ProviderFactory    func(config.ResolvedModel) (protocol.Provider, error)
	CredentialResolver config.CredentialResolver
	Eval               *runtime.EvalOptions
	// OpenEngine overrides runtime.Open in tests when needed; nil uses runtime.Open with canonical
	// workspace path and zero RepoDir override.
	OpenEngine func(ctx context.Context, canonicalPath string) (*runtime.Engine, error)
	// OnWorkspaceOpened, when set, runs after a workspace Engine is opened (before clients can
	// submit commands to it) so the daemon can verify external receipt continuity (P2-FINAL-01).
	OnWorkspaceOpened func(ctx context.Context, workspaceID string, eng *runtime.Engine) error

	// HP-14 daemon-wide budgets & idle eviction policy.
	// MaxWorkspaces caps concurrently open/opening workspaces (zero defaults to DefaultMaxWorkspaces).
	MaxWorkspaces int
	// MaxMemoryBytes caps estimated daemon heap + incoming workspace headroom before refusing new
	// workspace opens (zero defaults to DefaultMaxMemoryBytes; negative disables the memory cap).
	MaxMemoryBytes int64
	// PerWorkspaceMemoryBytes is the admission headroom reserved per newly opened workspace Engine
	// (zero defaults to DefaultPerWorkspaceMemoryBytes).
	PerWorkspaceMemoryBytes int64
	// MemoryUsage returns current daemon memory bytes for admission checks (nil reads Go HeapInuse).
	MemoryUsage func() uint64
	// IdleTimeout closes a ready workspace when attachments == 0, !keepOpen, and no active execution
	// work exists for at least IdleTimeout. Zero uses DefaultIdleWorkspaceTimeout; negative disables
	// automatic idle closing.
	IdleTimeout time.Duration
	// IdleSweepInterval controls how often the background idle reaper runs.
	IdleSweepInterval time.Duration
	// Clock overrides time.Now in tests.
	Clock func() time.Time
}

// WorkspaceBudgetStats reports live pool occupancy and HP-14 budget counters.
type WorkspaceBudgetStats struct {
	ActiveWorkspaces int
	MaxWorkspaces    int
	MemoryBytes      uint64
	MaxMemoryBytes   uint64
	IdleClosedCount  int64
}

type managedAttachment struct {
	ID       string
	ClientID string
	// released closes exactly once when the attachment is released or the workspace torn down;
	// it wakes idle P4 streams bound to the attachment.
	released chan struct{}
}

type managedWorkspace struct {
	debugSource   string
	debugFailed   bool
	workspaceID   string
	canonicalPath string
	state         string
	faultCode     hostapi.Code
	faultErr      error
	keepOpen      bool
	dbIncarnation string
	idleSince     time.Time
	idleClosing   bool // one idle-only attempt is active or its teardown remains unverified
	idleChecking  bool

	openDone       chan struct{}
	managedOpening chan struct{}
	managedReady   *dispatchTarget

	engine      *runtime.Engine
	supervisor  *runtime.RunSupervisor
	facade      *host.WorkspaceFacade
	attachments map[string]managedAttachment
	references  map[*engineReference]struct{}
}

// WorkspaceManager owns the daemon's canonical workspace pool: at most one live Engine,
// RunSupervisor, and WorkspaceFacade per canonical workspace path, shared across authenticated
// clients with strict fault isolation and explicit lifecycle transitions.
type WorkspaceManager struct {
	cfg WorkspaceManagerConfig

	maxWorkspaces           int
	maxMemoryBytes          uint64
	memoryCapEnabled        bool
	perWorkspaceMemoryBytes uint64
	idleTimeout             time.Duration
	idleSweepInterval       time.Duration

	mu              sync.Mutex
	byID            map[string]*managedWorkspace
	residentHomes   int // shares pool capacity, never enumerated as public projects
	botWork         int // admissions and unsettled Turns, including those without a target
	quiescing       bool
	stopping        bool
	transitions     sync.WaitGroup // added under mu before publishing an opening or close
	idleClosedCount int64

	// Test observer, snapshotted under mu and called after the decision, outside mu.
	observeIdleShutdown func(string, runtime.ShutdownResult, error)

	reaperStop chan struct{}
	reaperDone chan struct{}
	reaperOnce sync.Once
}

// Admission estimates Go span bytes, not current resident memory. Keep OS,
// process-tree and SQLite observations on the separate ResourceSnapshot path.
func defaultProcessMemoryBytes() uint64 {
	var ms goruntime.MemStats
	goruntime.ReadMemStats(&ms)
	return ms.HeapInuse
}

// NewWorkspaceManager constructs an empty WorkspaceManager and starts its idle reaper when enabled.
func NewWorkspaceManager(cfg WorkspaceManagerConfig) *WorkspaceManager {
	// Pin the daemon's startup config for both global reads and future engine opens.
	cfg.Eval = runtime.CloneEvalOptions(cfg.Eval)
	maxWS := cfg.MaxWorkspaces
	if maxWS <= 0 {
		maxWS = DefaultMaxWorkspaces
	}
	memCapEnabled := cfg.MaxMemoryBytes >= 0
	var maxMem uint64
	if cfg.MaxMemoryBytes > 0 {
		maxMem = uint64(cfg.MaxMemoryBytes)
	} else if cfg.MaxMemoryBytes == 0 {
		maxMem = DefaultMaxMemoryBytes
	}
	perWS := uint64(DefaultPerWorkspaceMemoryBytes)
	if cfg.PerWorkspaceMemoryBytes > 0 {
		perWS = uint64(cfg.PerWorkspaceMemoryBytes)
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout == 0 {
		idleTimeout = DefaultIdleWorkspaceTimeout
	}
	sweepInterval := cfg.IdleSweepInterval
	if idleTimeout > 0 && sweepInterval <= 0 {
		sweepInterval = DefaultIdleSweepInterval
		if half := idleTimeout / 2; half < sweepInterval {
			sweepInterval = half
		}
		if sweepInterval < 10*time.Millisecond {
			sweepInterval = 10 * time.Millisecond
		}
	}
	m := &WorkspaceManager{
		cfg:                     cfg,
		maxWorkspaces:           maxWS,
		maxMemoryBytes:          maxMem,
		memoryCapEnabled:        memCapEnabled,
		perWorkspaceMemoryBytes: perWS,
		idleTimeout:             idleTimeout,
		idleSweepInterval:       sweepInterval,
		byID:                    map[string]*managedWorkspace{},
		reaperStop:              make(chan struct{}),
		reaperDone:              make(chan struct{}),
	}
	if idleTimeout > 0 {
		go m.runIdleReaper()
	} else {
		close(m.reaperDone)
	}
	return m
}

func (m *WorkspaceManager) now() time.Time {
	if m.cfg.Clock != nil {
		return m.cfg.Clock()
	}
	return time.Now()
}

func (m *WorkspaceManager) memoryUsageBytes() uint64 {
	if m.cfg.MemoryUsage != nil {
		return m.cfg.MemoryUsage()
	}
	return defaultProcessMemoryBytes()
}

func (m *WorkspaceManager) activeWorkspacesLocked() int {
	n := m.residentHomes
	for _, entry := range m.byID {
		switch entry.state {
		case hostapi.WorkspaceStateOpening, hostapi.WorkspaceStateReady, hostapi.WorkspaceStateQuiescing, hostapi.WorkspaceStateStopping:
			n++
		}
	}
	return n
}

func (m *WorkspaceManager) overMemoryBudget() bool {
	if !m.memoryCapEnabled || m.maxMemoryBytes == 0 {
		return false
	}
	cur := m.memoryUsageBytes()
	return cur >= m.maxMemoryBytes || cur+m.perWorkspaceMemoryBytes > m.maxMemoryBytes
}

// BudgetStats returns live daemon-wide workspace pool occupancy and budget counters.
func (m *WorkspaceManager) BudgetStats() WorkspaceBudgetStats {
	m.mu.Lock()
	active := m.activeWorkspacesLocked()
	idleClosed := m.idleClosedCount
	m.mu.Unlock()
	return WorkspaceBudgetStats{
		ActiveWorkspaces: active,
		MaxWorkspaces:    m.maxWorkspaces,
		MemoryBytes:      m.memoryUsageBytes(),
		MaxMemoryBytes:   m.maxMemoryBytes,
		IdleClosedCount:  idleClosed,
	}
}

func (m *WorkspaceManager) runIdleReaper() {
	defer close(m.reaperDone)
	ticker := time.NewTicker(m.idleSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.reaperStop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			m.SweepIdle(ctx)
			cancel()
		}
	}
}

func (m *WorkspaceManager) stopReaper() {
	m.reaperOnce.Do(func() {
		close(m.reaperStop)
	})
	<-m.reaperDone
}

// SweepIdle closes every ready workspace that has attachments == 0, !keepOpen, no active execution
// work, and has remained idle for at least IdleTimeout. Returns the number of workspaces closed.
func (m *WorkspaceManager) SweepIdle(ctx context.Context) int {
	if m.idleTimeout <= 0 {
		return 0
	}
	return m.sweepIdle(ctx)
}

func (m *WorkspaceManager) sweepIdle(ctx context.Context) int {
	type candidate struct {
		wsID      string
		entry     *managedWorkspace
		eng       *runtime.Engine
		facade    *host.WorkspaceFacade
		idleSince time.Time
	}
	now := m.now()
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return 0
	}
	var cands []candidate
	for wsID, entry := range m.byID {
		if (entry.state != hostapi.WorkspaceStateReady && !entry.idleClosing) || entry.idleChecking || entry.engine == nil {
			continue
		}
		if entry.keepOpen || entry.inUse() || entry.idleSince.IsZero() {
			continue
		}
		if !entry.idleClosing && now.Sub(entry.idleSince) < m.idleTimeout {
			continue
		}
		cands = append(cands, candidate{
			wsID:      wsID,
			entry:     entry,
			eng:       entry.engine,
			facade:    entry.facade,
			idleSince: entry.idleSince,
		})
	}
	m.mu.Unlock()

	// Evict oldest-idle workspaces first (deterministic tie-break by workspaceID).
	slices.SortFunc(cands, func(a, b candidate) int {
		if !a.idleSince.Equal(b.idleSince) {
			if a.idleSince.Before(b.idleSince) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.wsID, b.wsID)
	})

	closedCount := 0
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		m.mu.Lock()
		if m.stopping || m.byID[c.wsID] != c.entry || c.entry.idleChecking ||
			(c.entry.state != hostapi.WorkspaceStateReady && !c.entry.idleClosing) ||
			c.entry.keepOpen || c.entry.inUse() || c.entry.idleSince != c.idleSince ||
			(!c.entry.idleClosing && m.now().Sub(c.entry.idleSince) < m.idleTimeout) {
			m.mu.Unlock()
			continue
		}
		// Serialize attachments and closes while the Engine makes the idle-only
		// decision. No Supervisor shutdown or SQLite wait under the pool mutex.
		if !c.entry.idleClosing && !c.facade.TrySealIdle() {
			m.mu.Unlock()
			continue
		}
		c.entry.state = hostapi.WorkspaceStateStopping
		c.entry.idleClosing, c.entry.idleChecking = true, true
		c.entry.setQuiescing(true)
		observe := m.observeIdleShutdown
		m.mu.Unlock()

		res, err := c.eng.ShutdownIdle(ctx)
		if res.State == runtime.ShutdownClosed || res.State == runtime.ShutdownDraining || res.State == runtime.ShutdownUnconfirmed {
			// Stream cleanup may re-enter the attachment registry.
			_ = c.facade.Close()
		}
		m.mu.Lock()
		c.entry.idleChecking = false
		switch res.State {
		case runtime.ShutdownClosed, runtime.ShutdownDraining, runtime.ShutdownUnconfirmed:
			if res.State == runtime.ShutdownClosed && m.byID[c.wsID] == c.entry && !m.stopping {
				delete(m.byID, c.wsID)
				m.idleClosedCount++
				closedCount++
			}
		default:
			if m.byID[c.wsID] == c.entry && !m.stopping {
				c.entry.idleClosing = false
				c.entry.idleSince = now
				if m.quiescing {
					c.entry.state = hostapi.WorkspaceStateQuiescing
				} else {
					c.entry.state = hostapi.WorkspaceStateReady
				}
				c.entry.setQuiescing(m.quiescing)
				c.facade.ResumeIdle()
			}
		}
		m.mu.Unlock()
		if observe != nil {
			observe(c.wsID, res, err)
		}
	}
	return closedCount
}

// Open attaches clientID to the canonical workspace at rawPath, opening a single Engine +
// RunSupervisor + WorkspaceFacade on first open (single-flight across concurrent aliases).
func (m *WorkspaceManager) Open(ctx context.Context, client *AuthenticatedClient, rawPath string, keepOpen bool) (hostapi.WorkspaceOpenView, error) {
	canonical, err := runtime.CanonicalWorkspacePath(rawPath)
	if err != nil {
		return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodeInvalidArgument, "workspace path does not exist or is not a directory"))
	}
	wsID := runtime.WorkspaceIDForCanonical(canonical)
	if overlapsBotRoot(canonical, m.cfg.botRoot) || !client.WorkspaceAllowed(canonical, wsID) {
		return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace"))
	}

	for {
		m.mu.Lock()
		if m.stopping {
			m.mu.Unlock()
			return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodeServerDraining, "daemon is stopping"))
		}
		// Revocation closes the gate before sweeping attachments under this same lock.
		// A request can already have passed IPC admission when the sweep finishes.
		if client.Gate != nil && client.Gate.Closed() {
			m.mu.Unlock()
			return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodePermissionDenied, ""))
		}
		entry, exists := m.byID[wsID]
		if exists {
			switch entry.state {
			case hostapi.WorkspaceStateOpening:
				wait := entry.openDone
				m.mu.Unlock()
				select {
				case <-wait:
					continue
				case <-ctx.Done():
					// This caller only waited on another opener's single-flight attempt: it created no
					// attachment and opened no Engine, so its own command provably had no effect.
					return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodeCancelled, ""))
				}
			case hostapi.WorkspaceStateStopping:
				m.mu.Unlock()
				return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodeServerDraining, "workspace is stopping"))
			case hostapi.WorkspaceStateReady, hostapi.WorkspaceStateQuiescing:
				if keepOpen {
					entry.keepOpen = true
				}
				entry.idleSince = time.Time{}
				attID := newAttachmentID()
				entry.attachments[attID] = managedAttachment{ID: attID, ClientID: client.ClientID, released: make(chan struct{})}
				view := m.openViewLocked(entry, attID)
				m.mu.Unlock()
				return view, nil
			default:
				// Previously failed (open_failed / blocked_schema / needs_repair): allow retry by
				// replacing the fault record with a fresh single-flight opening attempt.
			}
		}

		if m.quiescing {
			m.mu.Unlock()
			return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(hostapi.CodeServerDraining, "new workspaces are paused"))
		}
		// Admission has no eviction side effect. The independent idle reaper owns reclamation.
		atWorkspaceCap := m.activeWorkspacesLocked() >= m.maxWorkspaces
		atMemoryCap := !atWorkspaceCap && m.overMemoryBudget()
		if atWorkspaceCap || atMemoryCap {
			m.mu.Unlock()
			if atWorkspaceCap {
				return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(
					hostapi.CodeCapacityExceeded,
					fmt.Sprintf("daemon workspace capacity limit (%d) reached; close or release an idle workspace", m.maxWorkspaces),
				))
			}
			return hostapi.WorkspaceOpenView{}, markPreEffect(hostapi.NewError(
				hostapi.CodeCapacityExceeded,
				"daemon memory budget reached; close or release an idle workspace before opening another",
			))
		}

		opening := &managedWorkspace{
			workspaceID:   wsID,
			canonicalPath: canonical,
			state:         hostapi.WorkspaceStateOpening,
			keepOpen:      keepOpen,
			openDone:      make(chan struct{}),
			attachments:   map[string]managedAttachment{},
		}
		m.transitions.Add(1)
		defer m.transitions.Done()
		m.byID[wsID] = opening
		m.mu.Unlock()

		debug, source, failed := p4DebugOptions(m.cfg.debugStateDir)
		eng, sup, facade, dbInc, openErr := m.openWorkspaceRuntime(ctx, canonical, debug)
		if openErr != nil {
			faultState, faultCode := classifyWorkspaceOpenFault(openErr)
			m.mu.Lock()
			opening.state = faultState
			opening.faultCode = faultCode
			opening.faultErr = openErr
			close(opening.openDone)
			m.mu.Unlock()
			faultErr := error(faultErrorForOpen(faultCode, openErr))
			var pre *preEffectError
			if errors.As(openErr, &pre) {
				faultErr = markPreEffect(faultErr)
			}
			return hostapi.WorkspaceOpenView{}, faultErr
		}

		m.mu.Lock()
		if m.stopping {
			delete(m.byID, wsID)
			close(opening.openDone)
			m.mu.Unlock()
			_ = facade.Close()
			sup.Close()
			_ = eng.Close()
			// Open can write state before scheduler activation; this is not a proven no-op.
			return hostapi.WorkspaceOpenView{}, markEffectUncertain(hostapi.NewError(hostapi.CodeServerDraining, "daemon is stopping"))
		}
		opening.engine = eng
		opening.debugSource, opening.debugFailed = source, failed
		opening.supervisor = sup
		opening.facade = facade
		opening.dbIncarnation = dbInc
		// The pool owns this exact Engine now, but no attachment or RPC can reach it
		// until scheduler startup completes. Startup may do SQL or admit missed work;
		// never run it while holding the pool mutex.
		m.mu.Unlock()
		startErr := eng.StartScheduler(ctx)
		m.mu.Lock()
		if m.stopping || startErr != nil {
			// StopAll may already own teardown. Otherwise keep the failed open
			// serialized until this caller joins teardown.
			ownsTeardown := !m.stopping && m.byID[wsID] == opening
			if ownsTeardown {
				opening.state = hostapi.WorkspaceStateStopping
			}
			close(opening.openDone)
			m.mu.Unlock()
			if ownsTeardown {
				_ = facade.Close()
				sup.Close()
				closeErr := eng.Close()
				m.mu.Lock()
				if m.byID[wsID] == opening {
					if closeErr == nil {
						delete(m.byID, wsID)
					} else {
						opening.faultErr = closeErr
					}
				}
				m.mu.Unlock()
			}
			if startErr != nil {
				return hostapi.WorkspaceOpenView{}, markEffectUncertain(hostapi.NewError(hostapi.CodeUnavailable, "workspace scheduler activation did not complete"))
			}
			return hostapi.WorkspaceOpenView{}, markEffectUncertain(hostapi.NewError(hostapi.CodeServerDraining, "daemon is stopping"))
		}
		if m.quiescing {
			opening.state = hostapi.WorkspaceStateQuiescing
			opening.setQuiescing(true)
		} else {
			opening.state = hostapi.WorkspaceStateReady
		}
		// Scheduler startup released the pool lock. The engine is live, but a
		// revoked opener must neither pin it nor impose its keep-open policy.
		if client.Gate != nil && client.Gate.Closed() {
			opening.keepOpen = false
			opening.idleSince = m.now()
			close(opening.openDone)
			m.mu.Unlock()
			return hostapi.WorkspaceOpenView{}, markEffectUncertain(hostapi.NewError(hostapi.CodePermissionDenied, ""))
		}
		attID := newAttachmentID()
		opening.attachments[attID] = managedAttachment{ID: attID, ClientID: client.ClientID, released: make(chan struct{})}
		view := m.openViewLocked(opening, attID)
		close(opening.openDone)
		m.mu.Unlock()
		return view, nil
	}
}

func (m *WorkspaceManager) openWorkspaceRuntime(ctx context.Context, canonical string, debug *runtime.DebugOptions) (*runtime.Engine, *runtime.RunSupervisor, *host.WorkspaceFacade, string, error) {
	var (
		eng *runtime.Engine
		err error
	)
	if m.cfg.OpenEngine != nil {
		eng, err = m.cfg.OpenEngine(ctx, canonical)
	} else {
		// Never allow callers to supply RepoDir: Core always resolves canonical state dir.
		eng, err = runtime.OpenContext(ctx, runtime.Options{
			Workspace:        canonical,
			ProtectedBotRoot: m.cfg.botRoot,
			Debug:            debug,
			Eval:             m.cfg.Eval,
			ProviderFactory:  m.cfg.ProviderFactory,
			DeferScheduler:   true,
		})
	}
	if err != nil {
		// Only runtime.OpenContext's documented no-write refusals are pre-effect: each is returned while
		// locating/binding the state or taking the schema lock, before the store, scheduler, jobs,
		// plugins or MCP start. Any other failure may follow started subsystems (DT04-CR-18) and is
		// left unclassified, which the durable command layer settles as outcome_unknown.
		if isNoWriteEngineOpenRefusal(err) {
			return nil, nil, nil, "", markPreEffect(err)
		}
		return nil, nil, nil, "", err
	}
	sup, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		_ = eng.Close()
		return nil, nil, nil, "", err
	}
	// CursorInstance binds daemon event cursors to the persistent db_incarnation stored in
	// metadata['db_incarnation'], so cursors survive normal daemon restarts and reset on DB rebuild.
	dbInc := eng.StateInfo().DBIncarnation
	facade, err := host.NewWorkspaceFacade(host.FacadeConfig{
		Engine:         eng,
		Supervisor:     sup,
		ProductVersion: m.cfg.ProductVersion,
		CursorInstance: dbInc,
	})
	if err != nil {
		sup.Close()
		_ = eng.Close()
		return nil, nil, nil, "", err
	}
	if m.cfg.OnWorkspaceOpened != nil {
		if cerr := m.cfg.OnWorkspaceOpened(ctx, facade.WorkspaceID(), eng); cerr != nil {
			_ = facade.Close()
			sup.Close()
			_ = eng.Close()
			return nil, nil, nil, "", cerr
		}
	}
	return eng, sup, facade, dbInc, nil
}

// Release removes one client attachment without closing the workspace or stopping active runs.
func (m *WorkspaceManager) Release(client *AuthenticatedClient, wsID, attachmentID string) (hostapi.WorkspaceReleaseResult, error) {
	if strings.TrimSpace(wsID) == "" || strings.TrimSpace(attachmentID) == "" {
		return hostapi.WorkspaceReleaseResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId and attachmentId are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.byID[wsID]
	if !ok {
		return hostapi.WorkspaceReleaseResult{}, hostapi.NewError(hostapi.CodeNotFound, "workspace is not open")
	}
	if !client.WorkspaceAllowed(entry.canonicalPath, wsID) {
		return hostapi.WorkspaceReleaseResult{}, hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace")
	}
	att, ok := entry.attachments[attachmentID]
	if !ok || att.ClientID != client.ClientID {
		return hostapi.WorkspaceReleaseResult{}, hostapi.NewError(hostapi.CodeNotFound, "attachment not found")
	}
	m.releaseLocked(entry, attachmentID, att)
	return hostapi.WorkspaceReleaseResult{
		WorkspaceID:          wsID,
		AttachmentID:         attachmentID,
		RemainingAttachments: len(entry.attachments),
	}, nil
}

func (m *WorkspaceManager) releaseLocked(entry *managedWorkspace, id string, att managedAttachment) {
	delete(entry.attachments, id)
	if att.released != nil {
		close(att.released)
	}
	if !entry.inUse() {
		entry.idleSince = m.now()
	}
}

// A permanently revoked client cannot release its own attachments, and another
// identity must never be allowed to do so. Open checks the closed gate under m.mu.
func (m *WorkspaceManager) releaseRevokedClient(clientID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, entry := range m.byID {
		for id, att := range entry.attachments {
			if att.ClientID == clientID {
				m.releaseLocked(entry, id, att)
			}
		}
	}
}

// Close requires confirmation for protected work or an incomplete inventory.
// Refusal quiesces the workspace without beginning teardown.
// When idle or confirmed, arm registers cleanup before any irreversible teardown.
// proven releases this command's intent when teardown succeeds or no effect starts.
func (m *WorkspaceManager) Close(ctx context.Context, client *AuthenticatedClient, wsID string, confirm bool,
	arm func(*runtime.Engine) error, proven func(*runtime.Engine)) (hostapi.WorkspaceCloseResult, error) {
	if strings.TrimSpace(wsID) == "" {
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required")
	}
	m.mu.Lock()
	entry, ok := m.byID[wsID]
	if !ok {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeNotFound, "workspace is not open")
	}
	if client != nil && !client.WorkspaceAllowed(entry.canonicalPath, wsID) {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace")
	}
	if entry.state == hostapi.WorkspaceStateOpening {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodePreconditionFailed, "workspace is currently opening")
	}
	if entry.state == hostapi.WorkspaceStateStopping {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeServerDraining, "workspace is already stopping")
	}
	if len(entry.references) != 0 {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeLeaseConflict, "workspace has active internal references")
	}
	// Faulted workspace with no live Engine: remove entry cleanly.
	if entry.engine == nil {
		delete(m.byID, wsID)
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{
			WorkspaceID: wsID,
			State:       hostapi.WorkspaceStateClosed,
			Closed:      true,
			Inventory:   hostapi.HostResourceInventoryView{ActiveRunSessions: []string{}},
		}, nil
	}
	if m.stopping {
		m.mu.Unlock()
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	m.transitions.Add(1)
	defer m.transitions.Done()
	eng, sup, facade := entry.engine, entry.supervisor, entry.facade
	m.mu.Unlock()
	invView := toInventoryView(eng.ResourceInventory(ctx))
	waiting := hostapi.WorkspaceCloseResult{WorkspaceID: wsID, State: hostapi.WorkspaceStateQuiescing, Unconfirmed: true, Inventory: invView}
	if !confirm && (facade.Mutating() || !eng.CanShutdownIdle(ctx)) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.byID[wsID] != entry || m.stopping || entry.state == hostapi.WorkspaceStateStopping {
			return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeServerDraining, "")
		}
		entry.state = hostapi.WorkspaceStateQuiescing
		entry.setQuiescing(true)
		return waiting, nil
	}
	if err := arm(eng); err != nil {
		return hostapi.WorkspaceCloseResult{}, err
	}
	m.mu.Lock()
	if m.byID[wsID] != entry || entry.state == hostapi.WorkspaceStateStopping || m.stopping {
		m.mu.Unlock()
		proven(eng)
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeServerDraining, "workspace is already stopping")
	}
	if len(entry.references) != 0 {
		m.mu.Unlock()
		proven(eng)
		return hostapi.WorkspaceCloseResult{}, hostapi.NewError(hostapi.CodeLeaseConflict, "workspace acquired an internal reference during close")
	}
	entry.setQuiescing(true)
	if !confirm && !facade.TrySealIdle() {
		entry.state = hostapi.WorkspaceStateQuiescing
		m.mu.Unlock()
		proven(eng)
		return waiting, nil
	}
	entry.state = hostapi.WorkspaceStateStopping
	m.mu.Unlock()
	// A late admission can win during the durable arm above. No supervisor
	// cancellation is permitted until the Engine itself has committed to idle close.
	if !confirm {
		r, _ := eng.ShutdownIdle(ctx)
		if r.State == "" || r.State == runtime.ShutdownConfirmationRequired {
			m.mu.Lock()
			entry.state = hostapi.WorkspaceStateQuiescing
			facade.ResumeIdle()
			m.mu.Unlock()
			proven(eng)
			waiting.Inventory = toInventoryView(eng.ResourceInventory(ctx))
			return waiting, nil
		}
	}
	res := m.teardownWorkspace(ctx, wsID, entry, eng, sup, facade, invView)
	if res.Closed {
		proven(eng)
	}
	return res, nil
}

// teardownWorkspace joins the exact Engine's shutdown, never inferring the
// result from membership in the pool. Its caller already stopped admissions.
func (m *WorkspaceManager) teardownWorkspace(
	ctx context.Context,
	wsID string,
	entry *managedWorkspace,
	eng *runtime.Engine,
	sup *runtime.RunSupervisor,
	facade *host.WorkspaceFacade,
	invView hostapi.HostResourceInventoryView,
) hostapi.WorkspaceCloseResult {
	_ = facade.Close()
	sup.Close()
	res, shutErr := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true})
	unconfirmed := shutErr != nil || res.State != runtime.ShutdownClosed

	m.mu.Lock()
	if cur, still := m.byID[wsID]; still && cur == entry {
		delete(m.byID, wsID)
	}
	// Release uses the same mutex and removes its attachment first.
	for id, att := range entry.attachments {
		if att.released != nil {
			close(att.released)
		}
		delete(entry.attachments, id)
	}
	m.mu.Unlock()

	return hostapi.WorkspaceCloseResult{
		WorkspaceID: wsID,
		State:       hostapi.WorkspaceStateClosed,
		Closed:      !unconfirmed,
		Unconfirmed: unconfirmed,
		Inventory:   invView,
	}
}

// holdsEngine reports whether eng is the live Engine of a workspace in the pool. An Engine that left
// the pool was torn down or is tearing down, and nothing serves through it.
func (m *WorkspaceManager) holdsEngine(eng *runtime.Engine) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, entry := range m.byID {
		if entry.engine == eng {
			return true
		}
	}
	return false
}

// ResolveWorkspace implements WorkspaceResolver for IPCServer.
func (m *WorkspaceManager) ResolveWorkspace(wsID string) (*host.WorkspaceFacade, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.byID[wsID]
	if !ok {
		return nil, "", hostapi.NewError(hostapi.CodeNotFound, "workspace is not open")
	}
	switch entry.state {
	case hostapi.WorkspaceStateReady, hostapi.WorkspaceStateQuiescing:
		return entry.facade, entry.canonicalPath, nil
	case hostapi.WorkspaceStateStopping:
		return nil, "", hostapi.NewError(hostapi.CodeServerDraining, "workspace is stopping")
	case hostapi.WorkspaceStateBlockedSchema:
		return nil, "", hostapi.NewError(hostapi.CodeSchemaTooNew, "workspace database schema is newer than this daemon")
	case hostapi.WorkspaceStateNeedsRepair:
		return nil, "", hostapi.NewError(hostapi.CodePreconditionFailed, "workspace state requires manual repair")
	case hostapi.WorkspaceStateOpening:
		return nil, "", hostapi.NewError(hostapi.CodeUnavailable, "workspace is still opening")
	default:
		return nil, "", hostapi.NewError(hostapi.CodeUnavailable, "workspace failed to open")
	}
}

func (entry *managedWorkspace) setQuiescing(q bool) {
	entry.facade.SetQuiescing(q)
	entry.engine.SetSchedulerQuiescing(q)
}

// SetQuiescing toggles reversible quiesce across all open workspaces. Returns false if stopping.
func (m *WorkspaceManager) SetQuiescing(quiesce bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return false
	}
	m.quiescing = quiesce
	for _, entry := range m.byID {
		if entry.facade == nil {
			continue
		}
		if quiesce && entry.state == hostapi.WorkspaceStateReady {
			entry.state = hostapi.WorkspaceStateQuiescing
			entry.setQuiescing(true)
		} else if !quiesce && entry.state == hostapi.WorkspaceStateQuiescing {
			entry.state = hostapi.WorkspaceStateReady
			entry.setQuiescing(false)
		}
	}
	return true
}

// canStopIdle is advisory during reversible waiting. No pool lock spans
// SQLite or broker I/O. Openers and unfinished closes are not empty slots.
func (m *WorkspaceManager) canStopIdle(ctx context.Context) bool {
	m.mu.Lock()
	if m.stopping || !m.quiescing || m.botWork != 0 {
		m.mu.Unlock()
		return false
	}
	entries := make([]*managedWorkspace, 0, len(m.byID))
	for _, e := range m.byID {
		if len(e.references) != 0 || e.state == hostapi.WorkspaceStateOpening || e.state == hostapi.WorkspaceStateStopping {
			m.mu.Unlock()
			return false
		}
		if e.engine != nil {
			entries = append(entries, e)
		}
	}
	m.mu.Unlock()
	for _, e := range entries {
		if e.facade.Mutating() || !e.engine.CanShutdownIdle(ctx) {
			return false
		}
	}
	return ctx.Err() == nil
}

// holdIdle seals each facade while the final check runs. On a failed
// attempt no Engine has been shut down and cancel_quiesce remains legal.
func (m *WorkspaceManager) holdIdle(ctx context.Context) ([]*host.WorkspaceFacade, bool) {
	m.mu.Lock()
	if !m.quiescing || m.stopping || m.botWork != 0 {
		m.mu.Unlock()
		return nil, false
	}
	var engines []*runtime.Engine
	var sealed []*host.WorkspaceFacade
	for _, e := range m.byID {
		if len(e.references) != 0 || e.state == hostapi.WorkspaceStateOpening || e.state == hostapi.WorkspaceStateStopping || (e.engine != nil && !e.facade.TrySealIdle()) {
			m.mu.Unlock()
			return sealed, false
		}
		if e.engine != nil {
			sealed = append(sealed, e.facade)
			engines = append(engines, e.engine)
		}
	}
	m.mu.Unlock()
	for _, e := range engines {
		if !e.CanShutdownIdle(ctx) {
			return sealed, false
		}
	}
	return sealed, ctx.Err() == nil
}

func (m *WorkspaceManager) stateDirs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var dirs []string
	for _, e := range m.byID {
		if e.engine != nil {
			dirs = append(dirs, e.engine.StateInfo().Path)
		}
	}
	return dirs
}

func (m *WorkspaceManager) beginStop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopping, m.quiescing = true, true
	for _, e := range m.byID {
		for ref := range e.references {
			ref.revoke()
		}
		if e.facade != nil && e.state != hostapi.WorkspaceStateOpening {
			e.setQuiescing(true)
		}
	}
}

// StopAll joins openers, the reaper and the exact Engines before returning.
// A timed-out Engine.Shutdown is not evidence of release: Close joins that
// same teardown, even if the RPC has already reported Unconfirmed.
func (m *WorkspaceManager) StopAll(ctx context.Context) (unconfirmed bool) {
	m.beginStop()
	m.stopReaper()
	m.transitions.Wait()
	m.mu.Lock()
	var targets []*managedWorkspace
	for id, e := range m.byID {
		if e.engine == nil {
			delete(m.byID, id)
			continue
		}
		e.state = hostapi.WorkspaceStateStopping
		targets = append(targets, e)
	}
	m.mu.Unlock()
	for _, e := range targets {
		res := m.teardownWorkspace(ctx, e.workspaceID, e, e.engine, e.supervisor, e.facade, hostapi.HostResourceInventoryView{})
		if res.Unconfirmed {
			// Join past the per-call shutdown bound. A terminal cleanup error or
			// an unreadable initial inventory is never a clean receipt.
			_ = e.engine.Close()
			unconfirmed = true
		}
	}
	return unconfirmed
}

// List returns managed workspace views visible to client (or all workspaces when client == nil).
func (m *WorkspaceManager) List(ctx context.Context, client *AuthenticatedClient) []hostapi.ManagedWorkspaceView {
	type snapshot struct {
		wsID      string
		canonical string
		state     string
		attCount  int
		keepOpen  bool
		dbInc     string
		faultCode hostapi.Code
		eng       *runtime.Engine
	}
	m.mu.Lock()
	snaps := make([]snapshot, 0, len(m.byID))
	for _, entry := range m.byID {
		if client != nil && !client.WorkspaceAllowed(entry.canonicalPath, entry.workspaceID) {
			continue
		}
		snaps = append(snaps, snapshot{
			wsID:      entry.workspaceID,
			canonical: entry.canonicalPath,
			state:     entry.state,
			attCount:  len(entry.attachments),
			keepOpen:  entry.keepOpen,
			dbInc:     entry.dbIncarnation,
			faultCode: entry.faultCode,
			eng:       entry.engine,
		})
	}
	m.mu.Unlock()

	out := make([]hostapi.ManagedWorkspaceView, 0, len(snaps))
	for _, s := range snaps {
		var wsView hostapi.WorkspaceView
		wsView.WorkspaceID = s.wsID
		invView := hostapi.HostResourceInventoryView{ActiveRunSessions: []string{}}
		if s.eng != nil {
			wsView = workspaceViewForEngine(s.wsID, s.eng)
			invView = toInventoryView(s.eng.ResourceInventory(ctx))
		}
		out = append(out, hostapi.ManagedWorkspaceView{
			Workspace:     wsView,
			State:         s.state,
			Attachments:   s.attCount,
			KeepOpen:      s.keepOpen,
			DBIncarnation: s.dbInc,
			FaultCode:     s.faultCode,
			Inventory:     invView,
		})
	}
	slices.SortFunc(out, func(a, b hostapi.ManagedWorkspaceView) int {
		return strings.Compare(a.Workspace.WorkspaceID, b.Workspace.WorkspaceID)
	})
	return out
}

// Counts returns total managed workspaces and faulted/degraded workspace count.
func (m *WorkspaceManager) Counts() (total, degraded int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, entry := range m.byID {
		total++
		switch entry.state {
		case hostapi.WorkspaceStateOpenFailed, hostapi.WorkspaceStateBlockedSchema, hostapi.WorkspaceStateNeedsRepair:
			degraded++
		}
	}
	return total, degraded
}

// Engines returns a snapshot of all currently open ready/quiescing Engines (used by C7 plugin
// coordinator for multi-workspace desired-state reconciliation).
func (m *WorkspaceManager) Engines() map[string]*runtime.Engine {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]*runtime.Engine, len(m.byID))
	for wsID, entry := range m.byID {
		if entry.engine != nil && (entry.state == hostapi.WorkspaceStateReady || entry.state == hostapi.WorkspaceStateQuiescing) {
			out[wsID] = entry.engine
		}
	}
	return out
}

// AuthorizeWorkspace verifies client access to an open workspace and returns its canonical path and
// Engine (if live). Used by C7 single-writer config/trust/MCP handlers.
func (m *WorkspaceManager) AuthorizeWorkspace(client *AuthenticatedClient, wsID string) (string, *runtime.Engine, error) {
	wsID = strings.TrimSpace(wsID)
	if wsID == "" {
		return "", nil, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.byID[wsID]
	if !ok {
		return "", nil, hostapi.NewError(hostapi.CodeNotFound, "workspace is not open")
	}
	if client != nil && !client.WorkspaceAllowed(entry.canonicalPath, wsID) {
		return "", nil, hostapi.NewError(hostapi.CodePermissionDenied, "client is not authorized for this workspace")
	}
	if entry.state == hostapi.WorkspaceStateStopping {
		return "", nil, hostapi.NewError(hostapi.CodeServerDraining, "workspace is stopping")
	}
	return entry.canonicalPath, entry.engine, nil
}

func (m *WorkspaceManager) openViewLocked(entry *managedWorkspace, attID string) hostapi.WorkspaceOpenView {
	return hostapi.WorkspaceOpenView{
		Workspace:     workspaceViewForEngine(entry.workspaceID, entry.engine),
		AttachmentID:  attID,
		State:         entry.state,
		DBIncarnation: entry.dbIncarnation,
	}
}

func workspaceViewForEngine(wsID string, eng *runtime.Engine) hostapi.WorkspaceView {
	info := eng.StateInfo()
	cfg, err := config.Load(info.Workspace)
	trusted := err == nil && cfg.Effective().Trusted
	v := hostapi.WorkspaceView{
		WorkspaceID: wsID,
		Path:        info.Workspace,
		DisplayName: filepath.Base(info.Workspace),
		StateMode:   string(info.Mode),
		Trusted:     trusted,
	}
	v.ResourceRevision = host.WorkspaceResourceRevision(v, info.DBIncarnation)
	return v
}

func toInventoryView(inv runtime.HostResourceInventory) hostapi.HostResourceInventoryView {
	sessions := inv.ActiveRunSessions
	if sessions == nil {
		sessions = []string{}
	}
	return hostapi.HostResourceInventoryView{
		ActiveRunSessions:   sessions,
		ActiveJobs:          inv.ActiveJobs,
		AdmittingJobs:       inv.AdmittingJobs,
		LSPServers:          inv.LSPServers,
		MCPServers:          inv.MCPServers,
		RunningPlugins:      inv.RunningPlugins,
		ActiveDebugSessions: inv.ActiveDebugSessions,
	}
}

func classifyWorkspaceOpenFault(err error) (string, hostapi.Code) {
	switch {
	case errors.Is(err, migrate.ErrSchemaTooNew):
		return hostapi.WorkspaceStateBlockedSchema, hostapi.CodeSchemaTooNew
	case errors.Is(err, runtime.ErrStateBindingMismatch), errors.Is(err, runtime.ErrRepositoryCarriedState), errors.Is(err, runtime.ErrStorageConfig):
		return hostapi.WorkspaceStateNeedsRepair, hostapi.CodePreconditionFailed
	default:
		return hostapi.WorkspaceStateOpenFailed, hostapi.CodeUnavailable
	}
}

func faultErrorForOpen(code hostapi.Code, err error) *hostapi.Error {
	switch code {
	case hostapi.CodeSchemaTooNew:
		return hostapi.NewError(hostapi.CodeSchemaTooNew, "workspace database schema is newer than this daemon")
	case hostapi.CodePreconditionFailed:
		if errors.Is(err, runtime.ErrStorageConfig) {
			return hostapi.NewError(code, "cannot determine storage location; repair the global or workspace configuration before opening")
		}
		return hostapi.NewError(hostapi.CodePreconditionFailed, "workspace state binding or repository state requires repair")
	default:
		return hostapi.NewError(hostapi.CodeUnavailable, fmt.Sprintf("failed to open workspace: %v", sanitizeOpenError(err)))
	}
}

func sanitizeOpenError(err error) string {
	if err == nil {
		return "unknown error"
	}
	return "workspace open failed"
}

// preEffectError marks a workspace.open refusal proven to precede every effect of THIS command: no
// attachment was created and this call started no Engine subsystem (P2INC-OPUS-F04). The durable
// command layer settles it as rejected even when the request context was cancelled.
type preEffectError struct{ err error }

func (e *preEffectError) Error() string { return e.err.Error() }
func (e *preEffectError) Unwrap() error { return e.err }

// effectUncertainError marks a failure that happened after this command may have produced an effect
// (for example an Engine was opened, so its scheduler may have run, and then torn down). It overrides
// code-based pre-effect classification so the receipt stays outcome_unknown.
type effectUncertainError struct{ err error }

func (e *effectUncertainError) Error() string { return e.err.Error() }
func (e *effectUncertainError) Unwrap() error { return e.err }

func markPreEffect(err error) error {
	if err == nil {
		return nil
	}
	return &preEffectError{err: err}
}

func markEffectUncertain(err error) error {
	if err == nil {
		return nil
	}
	return &effectUncertainError{err: err}
}

// isNoWriteEngineOpenRefusal reports runtime.OpenContext refusals documented as writing nothing and
// opening no Engine: schema too new, schema lock unavailable, state bound to another workspace, and
// repository-carried state or an indeterminate storage configuration.
func isNoWriteEngineOpenRefusal(err error) bool {
	return errors.Is(err, runtime.ErrStorageConfig) ||
		errors.Is(err, runtime.ErrSchemaTooNew) ||
		errors.Is(err, runtime.ErrDatabaseInUse) ||
		errors.Is(err, runtime.ErrStateBindingMismatch) ||
		errors.Is(err, runtime.ErrRepositoryCarriedState)
}

func newAttachmentID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "att_" + hex.EncodeToString(b[:])
}

// CheckAttachment validates that workspaceID/attachmentID is a live attachment of clientID and
// returns its release signal channel. All failure shapes collapse to the same byte-identical
// NOT_FOUND so existence probing leaks nothing.
func (m *WorkspaceManager) CheckAttachment(clientID, wsID, attachmentID string) (<-chan struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.byID[wsID]
	if !ok {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	att, ok := entry.attachments[attachmentID]
	if !ok || att.ClientID != clientID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	if att.released == nil {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	select {
	case <-att.released:
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	default:
	}
	return att.released, nil
}
