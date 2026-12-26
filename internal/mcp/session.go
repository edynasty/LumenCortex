package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"io"
	"net"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/internal/shell"
)

// session is what the registry drives: a stdio, Streamable HTTP or SSE client.
type session interface {
	Request(ctx context.Context, method string, params map[string]any, result any) error
	Notify(method string, params map[string]any) error
	ListTools(ctx context.Context) ([]Tool, error)
	CallTool(ctx context.Context, name string, arguments map[string]any) (CallToolResult, error)
	Tools() []Tool
	Status() Status
	Close() error
}

// ErrNotConnected reports that a server is configured but not running, and the call that needed it
// could not start it (disabled, untrusted project entry, or a start failure reported as lastError).
var ErrNotConnected = errors.New("mcp server is not running")

// server is the lifecycle of one configured server in one runtime workspace. Nothing starts it until
// a run needs its tool list or calls one of its tools; an idle server is stopped after its configured
// idle timeout; a start, a call and a stop are serialized per server, and a bounded number of calls
// may run at once.
//
// The lifecycle is deliberately the same for both transports: a stdio server is a child process, an
// HTTP server is a connection pool, and both must be created on demand and released when idle.
type server struct {
	registry   *Registry
	instanceID uint64
	key        string
	workspace  string

	mu        sync.Mutex
	cfg       Config
	scope     string
	current   session
	unwatch   func() bool
	removed   bool
	deleted   bool
	starting  bool
	startDone chan struct{}
	// starts counts start attempts in flight, keyed by the generation they began in, and startIdle
	// broadcasts when one settles. A stop or detach joins only the starts at or before the generation
	// it took, so it never waits for a newer start that began after it.
	startGens map[uint64]int
	startIdle *sync.Cond
	// startCleanupErr is the error closing a client a settled start could no longer attach because a
	// stop, reconfigure or Close won the race. The joiner reports it once, so that close is not a
	// silent cleanup.
	startCleanupErr error
	// gen changes whenever the running client is taken (stop, detach, reconfigure, idle, drop), so a
	// start that finishes afterwards knows its client no longer describes the entry and closes it.
	gen uint64
	// liveGeneration names the installed (instanceID, gen) pair for observers.
	// Neither component alone survives both same-entry restarts and pruning.
	liveGeneration uint64
	// lastUsed is when the last call or tool listing touched the server; the idle timer stops it.
	lastUsed           time.Time
	idleTimer          *time.Timer
	lastErr            string
	calls              int
	catalog            []Tool
	catalogSet         bool
	liveCatalog        []Tool
	liveCatalogGen     uint64
	liveCatalogValid   bool
	liveCatalogInvalid bool
	catalogGen         uint64
	pendingInvalidGen  uint64
	// Unified catalog refresh state machine (D5):
	// - notifySeq is a monotonic per-generation invalidation epoch incremented on every
	//   notifications/tools/list_changed so stale pre-notification fetches can never overwrite
	//   newer catalog state and no notification can be lost across publish/cleanup boundaries.
	// - nextFetchSeq/publishedFetchSeq order shared singleflight fetches monotonically across BOTH
	//   successes and failures so older delayed responses can never undo newer failures or successes.
	// - catalogContentRev/persistedContentRev/pendingPersist track Registry-wide catalog content
	//   revisions independently of per-connection lifecycle generations (s.gen) so Stop/Close never
	//   discard an already-published persistence obligation while Registry-owned cfgLife/bindSerial
	//   and per-path catalogRecord fence deleted, reconfigured, or superseded writers atomically.
	// - lifecycleCtx/lifecycleCancel decouple shared catalog refresh execution from individual
	//   caller cancellations while cancelling immediately on stop/reload/close.
	notifySeq                 uint64
	nextFetchSeq              uint64
	publishedFetchSeq         uint64
	catalogContentRev         uint64
	persistedContentRev       uint64
	cfgLife                   uint64
	bindSerial                uint64
	persistedLife             uint64
	persistedBindSerial       uint64
	persistedGen              uint64
	maxStartClaimGen          uint64
	persistWaiters            int
	persistGens               map[uint64]int
	persistIdle               *sync.Cond
	pendingPersist            *catalogPersistSnapshot
	pendingPersistInvalidated bool
	lifecycleCtx              context.Context
	lifecycleCancel           context.CancelFunc
	refreshInFlight           bool
	refreshDone               chan struct{}
	activeFetch               *catalogRefreshOp
	inFlightFetches           map[*catalogRefreshOp]struct{}
	fetchChanged              chan struct{}
	catalogSaveMu             sync.Mutex
	// testHookAfterRefreshPublish is an optional package-internal barrier invoked strictly after
	// a shared refresh attempt finishes and before runAutoRefresh re-acquires s.mu for cleanup.
	testHookAfterRefreshPublish func()
	// testHookBeforeCatalogCommit is an optional package-internal barrier invoked strictly after
	// persistence pre-check and temp-file staging, and strictly before the atomic commit boundary
	// (Rename/Remove). Guarded by s.mu when set/read.
	testHookBeforeCatalogCommit func(rev uint64, tools []Tool)
	// sem bounds calls in flight; it is created when the server starts and sized from its config.
	sem chan struct{}
	// boundSessions are the server-side sessions this runtime opened through the configured start
	// tool, closed when the server stops.
	boundSessions []string
	boundStarts   int
	boundUnknown  bool
	// lastStartAttempt is when a start was last tried, and lastStartFailed whether it failed: an
	// automatic catalog discovery backs off after a failure so a broken server is not started on every
	// run (an explicit call still retries immediately).
	lastStartAttempt time.Time
	lastStartFailed  bool
}

func newServer(registry *Registry, key, workspace string, cfg Config, scope string) *server {
	s := &server{
		registry:    registry,
		key:         key,
		workspace:   workspace,
		cfg:         cfg,
		scope:       scope,
		gen:         1,
		startGens:   make(map[uint64]int),
		persistGens: make(map[uint64]int),
	}
	s.startIdle = sync.NewCond(&s.mu)
	s.persistIdle = sync.NewCond(&s.mu)
	return s
}

// scopeOf returns the server's configuration scope.
func (s *server) scopeOf() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scope
}

// generation returns the server's current lifecycle generation.
func (s *server) generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// joinStarts waits for the starts that began at or before generation before to settle, and returns the
// error closing a client that start could no longer attach, once. A newer start (a Stop that is
// followed by a legitimate new start) is not waited for: the caller only owns what it displaced.
func (s *server) joinStarts(ctx context.Context, before uint64) error {
	if ctx == nil {
		ctx = context.Background()
	}
	stop := context.AfterFunc(ctx, func() {
		s.mu.Lock()
		s.startIdle.Broadcast()
		s.mu.Unlock()
	})
	defer stop()
	s.mu.Lock()
	for s.pendingStartsLocked(before) > 0 && ctx.Err() == nil {
		s.startIdle.Wait()
	}
	err := s.startCleanupErr
	s.startCleanupErr = nil
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return ctx.Err()
}

func (s *server) pendingStartsLocked(before uint64) int {
	total := 0
	for gen, count := range s.startGens {
		if gen <= before {
			total += count
		}
	}
	return total
}

// beginStartLocked records one start attempt at the current generation and advances
// maxStartClaimGen so an earlier stopped generation's drain cannot commit past a newer start claim.
// Caller holds s.mu.
func (s *server) beginStartLocked() uint64 {
	gen := s.gen
	if gen > s.maxStartClaimGen {
		s.maxStartClaimGen = gen
	}
	s.startGens[gen]++
	return gen
}

// settleStart records that the start attempt of one generation ended, waking a joiner.
func (s *server) settleStart(gen uint64) {
	s.mu.Lock()
	if s.startGens[gen] > 1 {
		s.startGens[gen]--
	} else {
		delete(s.startGens, gen)
	}
	s.startIdle.Broadcast()
	s.mu.Unlock()
}

// beginPersistLocked records one in-flight catalog persistence writer for generation gen.
// Caller holds s.mu.
func (s *server) beginPersistLocked(gen uint64) {
	s.persistWaiters++
	if s.persistGens == nil {
		s.persistGens = make(map[uint64]int)
	}
	s.persistGens[gen]++
}

// endPersistLocked marks one in-flight catalog persistence writer for generation gen complete,
// waking any release joiner waiting on persistence teardown. Caller holds s.mu.
func (s *server) endPersistLocked(gen uint64) {
	if s.persistWaiters > 0 {
		s.persistWaiters--
	}
	if s.persistGens != nil {
		if s.persistGens[gen] > 1 {
			s.persistGens[gen]--
		} else {
			delete(s.persistGens, gen)
		}
	}
	if s.persistIdle != nil {
		s.persistIdle.Broadcast()
	}
}

func (s *server) pendingPersistsLocked(before uint64) int {
	total := 0
	for gen, count := range s.persistGens {
		if gen <= before {
			total += count
		}
	}
	return total
}

// joinPersists waits for every catalog persistence writer started at or before generation before
// to finish (including writers whose fetch op was already detached by an earlier Stop).
func (s *server) joinPersists(ctx context.Context, before uint64) error {
	if ctx == nil {
		ctx = context.Background()
	}
	stop := context.AfterFunc(ctx, func() {
		s.mu.Lock()
		if s.persistIdle != nil {
			s.persistIdle.Broadcast()
		}
		s.mu.Unlock()
	})
	defer stop()
	s.mu.Lock()
	for s.pendingPersistsLocked(before) > 0 && ctx.Err() == nil {
		s.persistIdle.Wait()
	}
	s.mu.Unlock()
	return ctx.Err()
}

// configure replaces the configuration, scope, and Registry-owned lifetime/binding tokens. When
// the configuration lifetime or effective binding that produced the running client changed, the
// client is taken with the server-side sessions it opened, for the caller to close outside every lock.
func (s *server) configure(cfg Config, scope string, life, bindSerial uint64) release {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := !sameSpawnConfig(s.cfg, cfg) ||
		s.scope != scope ||
		(s.cfgLife != 0 && life != 0 && s.cfgLife != life)
	var taken release
	if changed {
		// The entry was edited, recreated, or moved between files: the process it started no longer
		// describes it. The sessions it opened are closed with the binding that opened them, before
		// s.cfg changes.
		taken = s.takeLocked()
		s.catalog = nil
		s.catalogSet = false
		s.pendingPersist = nil
		s.pendingPersistInvalidated = false
	}
	s.cfg = cfg
	s.scope = scope
	if life != 0 {
		s.cfgLife = life
	}
	if bindSerial != 0 {
		s.bindSerial = bindSerial
	}
	return taken
}

func sameSpawnConfig(a, b Config) bool {
	if (a.Session == nil) != (b.Session == nil) || (a.Session != nil && *a.Session != *b.Session) {
		return false
	}
	if a.Command != b.Command || a.URL != b.URL || a.transport() != b.transport() ||
		a.ProtocolMode != b.ProtocolMode || a.Disabled != b.Disabled ||
		a.CallTimeoutSeconds != b.CallTimeoutSeconds || a.IdleTimeoutSeconds != b.IdleTimeoutSeconds ||
		a.MaxConcurrentCalls != b.MaxConcurrentCalls || a.MaxResultBytes != b.MaxResultBytes ||
		len(a.Include) != len(b.Include) || len(a.Args) != len(b.Args) ||
		len(a.Headers) != len(b.Headers) || len(a.Env) != len(b.Env) {
		return false
	}
	for i := range a.Args {
		if a.Args[i] != b.Args[i] {
			return false
		}
	}
	for name, value := range a.Headers {
		if b.Headers[name] != value {
			return false
		}
	}
	for name, value := range a.Env {
		if b.Env[name] != value {
			return false
		}
	}
	for i := range a.Include {
		if a.Include[i] != b.Include[i] {
			return false
		}
	}
	return true
}

// config returns the current configuration and scope.
func (s *server) config() (Config, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, s.scope
}

// status reports the server without starting it.
func (s *server) status(trusted bool) Status {
	s.mu.Lock()
	cfg, scope, current, lastErr, calls, cfgLife := s.cfg, s.scope, s.current, s.lastErr, s.calls, s.cfgLife
	s.mu.Unlock()
	if lastErr == "" && s.registry != nil {
		if catPath := s.registry.catalogPath(s.key, cfg); catPath != "" {
			if diag := s.registry.catalogSlotDiagnostic(catPath, scope, cfgLife); diag != "" {
				lastErr = diag
			}
		}
	}
	if lastErr == "" && s.registry != nil && (s.registry.liveOnly.Load() || s.registry.managed.Load() != nil) {
		lastErr = s.registry.catalogHealthDiagnostic()
	}
	var status Status
	if current != nil {
		status = current.Status()
	} else {
		status = Status{
			ID:           cfg.ID,
			Name:         cfg.Name,
			Command:      cfg.Command,
			URL:          displayEndpoint(cfg),
			Transport:    cfg.transport(),
			Workspace:    s.workspace,
			ProtocolMode: cfg.ProtocolMode,
			Running:      false,
		}
	}
	if cfg.clientOwned {
		status.URL = ""
	}
	status.Scope = scope
	status.BlockedByTrust = scope == ScopeProject && !trusted
	status.CallsInFlight = calls
	if lastErr != "" {
		status.LastError = lastErr
	}
	return status
}

// cloneTools returns a defensive copy of a tool slice so callers and cached snapshots cannot alias.
func cloneTools(tools []Tool) []Tool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]Tool, len(tools))
	copy(out, tools)
	return out
}

const (
	maxCoalescedRefreshAttempts = 4
	maxInFlightCatalogFetches   = 4
	catalogPersistErrPrefix     = "mcp catalog persist failed:"
	catalogRefreshErrPrefix     = "mcp tools refresh failed:"
	catalogBudgetErrPrefix      = "mcp tools refresh budget exhausted"
)

// toolsEqual reports whether two MCP tool catalogs contain identical tool definitions.
func toolsEqual(a, b []Tool) bool {
	if len(a) != len(b) {
		return false
	}
	ra, errA := json.Marshal(a)
	rb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(ra) == string(rb)
}

// setLiveCatalogLocked binds an authoritative live tool catalog to the server's current generation.
// Caller holds s.mu.
func (s *server) setLiveCatalogLocked(gen uint64, tools []Tool) {
	s.liveCatalog = cloneTools(tools)
	s.liveCatalogGen = gen
	s.liveCatalogValid = true
	s.liveCatalogInvalid = false
	s.catalogGen++
}

// invalidateLiveCatalogLocked revokes authority of the running server's live catalog immediately.
// Caller holds s.mu.
func (s *server) invalidateLiveCatalogLocked(gen uint64) {
	s.liveCatalog = nil
	s.liveCatalogGen = gen
	s.liveCatalogValid = false
	s.liveCatalogInvalid = true
	s.catalogGen++
}

// liveToolsLocked returns the authoritative tool catalog for the currently running client and
// generation. Caller holds s.mu. Returns (_, false) whenever no client is running OR the live
// catalog has been invalidated by a transport notification or a failed refresh (never falling back
// to an older startup snapshot or disk cache).
func (s *server) liveToolsLocked() ([]Tool, bool) {
	if s.current == nil {
		return nil, false
	}
	if !s.liveCatalogValid || s.liveCatalogInvalid || s.liveCatalogGen != s.gen {
		return nil, false
	}
	return cloneTools(s.liveCatalog), true
}

// snapshot returns the server's tool catalog alongside its instance identity, lifecycle
// generation, and catalog generation without starting the server.
func (s *server) snapshot() (tools []Tool, source string, instanceID, gen, catalogGen uint64) {
	s.mu.Lock()
	if s.current != nil {
		instanceID, gen, catalogGen = s.instanceID, s.gen, s.catalogGen
		if live, ok := s.liveToolsLocked(); ok {
			s.mu.Unlock()
			return live, ToolSourceLive, instanceID, gen, catalogGen
		}
		// Running server whose live catalog is invalidated or unverified: fail closed instead of
		// serving stale s.catalog or disk cache.
		s.mu.Unlock()
		return nil, "", instanceID, gen, catalogGen
	}
	catalog, known, memRev := s.catalog, s.catalogSet, s.catalogContentRev
	cfg, scope := s.cfg, s.scope
	instanceID, gen = s.instanceID, s.gen
	s.mu.Unlock()
	if s.registry != nil && s.registry.liveOnly.Load() {
		return nil, "", instanceID, gen, 0
	}
	if s.registry != nil && s.registry.managed.Load() != nil {
		known = false
	}
	if known {
		if len(catalog) == 0 {
			return nil, "", instanceID, gen, 0
		}
		if s.registry != nil {
			if catPath := s.registry.catalogPath(s.key, cfg); s.registry.isCatalogMemorySuppressed(catPath, scope, memRev) {
				return nil, "", instanceID, gen, 0
			}
		}
		return cloneTools(catalog), ToolSourceCache, instanceID, gen, 0
	}
	if s.registry != nil {
		if cached, ok := s.registry.loadCatalog(s.key, cfg, scope); ok {
			// Never memoize disk fallback into s.catalog so pending retirements and cross-instance
			// invalidations remain immediately visible under U4.
			s.mu.Lock()
			stillStopped := s.current == nil && !s.removed && s.gen == gen && (!s.catalogSet || s.registry.managed.Load() != nil) && sameSpawnConfig(s.cfg, cfg) && s.scope == scope
			s.mu.Unlock()
			if stillStopped {
				if catPath := s.registry.catalogPath(s.key, cfg); !s.registry.isCatalogFallbackSuppressed(catPath, scope) {
					return cloneTools(cached), ToolSourceCache, instanceID, gen, 0
				}
			}
		}
	}
	return nil, "", instanceID, gen, 0
}

// tools returns the server's tool catalog without starting it: the live list when it runs, else the
// catalog persisted by an earlier start. source says which.
func (s *server) tools() ([]Tool, string) {
	tools, source, _, _, _ := s.snapshot()
	return tools, source
}

// ensure returns a running session, starting the server if it is not running. Concurrent callers
// share one start. The caller's context bounds its own wait; the start itself is bounded by the
// catalog timeout so a server that never answers cannot hold a run.
func (s *server) ensure(ctx context.Context) (session, error) {
	s.mu.Lock()
	finish, err := s.beginEnsureLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return finish()
}

// beginEnsureLocked claims or joins the single start under s.mu. The caller
// must run finish exactly once outside the registry, server and admission locks.
func (s *server) beginEnsureLocked(ctx context.Context) (func() (session, error), error) {
	if s.removed {
		return nil, ErrNotConnected
	}
	if s.cfg.Disabled {
		return nil, fmt.Errorf("%w: %s", ErrServerDisabled, s.cfg.ID)
	}
	if s.current != nil {
		current := s.current
		s.touchLocked()
		return func() (session, error) { return current, nil }, nil
	}
	if s.starting {
		done := s.startDone
		return func() (session, error) {
			select {
			case <-done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			s.mu.Lock()
			current := s.current
			lastErr := s.lastErr
			s.mu.Unlock()
			if current != nil {
				return current, nil
			}
			if lastErr == "" {
				lastErr = ErrNotConnected.Error()
			}
			return nil, fmt.Errorf("%w: %s", ErrNotConnected, lastErr)
		}, nil
	}
	s.starting = true
	s.startDone = make(chan struct{})
	gen := s.beginStartLocked()
	done := s.startDone
	cfg := s.cfg
	scope := s.scope
	cfgLife := s.cfgLife
	instanceID := s.instanceID
	workspace := s.workspace
	return func() (session, error) {
		var reservedPath string
		if s.registry != nil {
			var resErr error
			reservedPath, resErr = s.registry.reserveCatalogSlot(s.key, cfg, scope, cfgLife, instanceID)
			if resErr != nil {
				s.mu.Lock()
				s.starting = false
				s.lastStartAttempt = time.Now()
				s.lastStartFailed = true
				s.lastErr = resErr.Error()
				close(done)
				s.mu.Unlock()
				s.settleStart(gen)
				return nil, resErr
			}
		}
		return s.finishStart(ctx, done, cfg, gen, workspace, reservedPath)
	}, nil
}

// finishStart runs one start attempt and settles it. The client is installed only when the entry is
// still the one the attempt was made for; otherwise it is closed here, so a stop, reconfigure or Close
// that raced the start never leaves a process behind, and the outcome of that close is reported by
// whoever joins the start (a release, Stop or Close).
func (s *server) finishStart(ctx context.Context, done chan struct{}, cfg Config, gen uint64, workspace, reservedPath string) (session, error) {
	defer s.settleStart(gen)
	reservationReleased := false
	releaseReservation := func() {
		if !reservationReleased && s.registry != nil && reservedPath != "" {
			s.registry.releaseCatalogStartReservation(reservedPath)
			reservationReleased = true
		}
	}
	defer releaseReservation()

	ctx = safefs.WithCatalogRetry(ctx)
	origin := s.captureDiscovery(ctx, cfg, gen, 0)
	started, err := s.start(ctx, cfg, workspace, gen)

	if errors.Is(err, shell.ErrCleanup) && s.registry != nil {
		// Record before publishing completion to any joiner.
		s.registry.recordFailure("", err)
	}
	var trustSeq uint64
	var trusted bool
	if s.registry != nil {
		trustSeq, trusted = s.registry.sampleProjectTrust()
		s.registry.mu.Lock()
	}
	s.mu.Lock()
	s.starting = false
	s.lastStartAttempt = time.Now()
	s.lastStartFailed = err != nil
	stale := err == nil && (s.removed || s.cfg.Disabled || s.gen != gen || !sameSpawnConfig(s.cfg, cfg))
	if !stale && err == nil && s.registry != nil {
		effTrusted := s.registry.acceptTrustObservationLocked(trustSeq, trusted)
		curCfg, curScope, curEntry, curBind, ok := s.registry.observeBindingLocked(cfg.ID, effTrusted)
		if s.registry.closed ||
			s.registry.servers[s.key] != s ||
			!ok ||
			curScope != normalizeCatalogScope(s.scope) ||
			!sameSpawnConfig(curCfg, cfg) ||
			(s.cfgLife != 0 && curEntry.life != s.cfgLife) ||
			(s.bindSerial != 0 && curBind.bindSerial != s.bindSerial) {
			stale = true
		} else if s.cfgLife == 0 {
			s.cfgLife = curEntry.life
			s.bindSerial = curBind.bindSerial
		}
	}
	if stale {
		s.lastErr = ErrNotConnected.Error()
		s.mu.Unlock()
		if s.registry != nil {
			s.registry.mu.Unlock()
		}
		releaseReservation()
		closeErr := started.Close()
		if closeErr != nil && s.registry != nil {
			s.registry.recordFailure("", closeErr)
		}
		s.mu.Lock()
		if closeErr != nil && s.registry == nil {
			s.startCleanupErr = errors.Join(s.startCleanupErr, closeErr)
		}
		close(done)
		s.mu.Unlock()
		return nil, ErrNotConnected
	}
	pendingInvalid := false
	shouldPersistStartup := false
	var waitRetireCh <-chan struct{}
	var startTicket catalogWriteTicket
	if err == nil {
		s.current = started
		// A process or GET may exit between calls. Retire it off its reader
		// goroutine (Close joins the reader), checking the generation by identity.
		switch client := started.(type) {
		case *Client:
			s.unwatch = context.AfterFunc(client.lifetime, func() { s.dropClient(client) })
		case *HTTPClient:
			if client.stream != nil {
				s.unwatch = context.AfterFunc(client.lifetime, func() { s.dropClient(client) })
			}
		}
		if s.registry != nil {
			s.registry.liveEpoch++
			s.liveGeneration = s.registry.liveEpoch
		}
		s.ensureLifecycleCtxLocked()
		s.setLiveCatalogLocked(s.gen, started.Tools())
		s.sem = make(chan struct{}, cfg.maxConcurrent())
		s.lastErr = ""
		s.touchLocked()
		if s.pendingInvalidGen == s.gen {
			pendingInvalid = true
			s.pendingInvalidGen = 0
			s.invalidateLiveCatalogLocked(s.gen)
			s.ensureAutoRefreshLocked(s.instanceID, s.gen)
		} else {
			// Record EVERY authoritative startup catalog — including an authoritative empty catalog
			// (SOL-D5-CATALOG-EMPTY-05) — under the Registry-wide monotonic revision so empty
			// startups immediately register Registry-owned retirement debt and supersede fallback.
			startupTools := started.Tools()
			s.catalog = cloneTools(startupTools)
			s.catalogSet = true
			var rev uint64
			if s.registry != nil {
				rev = s.registry.catalogRev.Add(1)
			} else {
				rev = s.catalogContentRev + 1
			}
			s.catalogContentRev = rev
			s.pendingPersist = &catalogPersistSnapshot{
				rev:        rev,
				gen:        s.gen,
				cfgLife:    s.cfgLife,
				bindSerial: s.bindSerial,
				notifySeq:  s.notifySeq,
				fetchSeq:   s.publishedFetchSeq,
				cfg:        s.cfg,
				scope:      s.scope,
				tools:      cloneTools(startupTools),
				origin:     origin,
			}
			s.pendingPersistInvalidated = false
			if s.registry != nil {
				catPath := reservedPath
				if catPath == "" {
					catPath = s.registry.catalogPathFast(s.key, s.cfg)
				}
				if catPath != "" {
					isEmpty := len(startupTools) == 0
					fp := catalogFingerprint(s.cfg, s.scope)
					s.registry.recordCatalogPublish(catPath, s.key, s.cfg.ID, s.scope, fp, rev, s.cfgLife, s.bindSerial, isEmpty)
					admitted, waitCh := s.registry.admitPersistWriter(catPath, s.key, s.cfg.ID, isEmpty)
					if admitted {
						s.beginPersistLocked(s.gen)
						shouldPersistStartup = true
						startTicket = catalogWriteTicket{
							path:            catPath,
							cfg:             s.cfg,
							scope:           s.scope,
							instanceID:      s.instanceID,
							gen:             s.gen,
							cfgLife:         s.cfgLife,
							bindSerial:      s.bindSerial,
							publishedRev:    rev,
							admittedAsEmpty: isEmpty,
						}
					} else if isEmpty && waitCh != nil {
						s.beginPersistLocked(s.gen)
						waitRetireCh = waitCh
						startTicket = catalogWriteTicket{
							path:            catPath,
							cfg:             s.cfg,
							scope:           s.scope,
							instanceID:      s.instanceID,
							gen:             s.gen,
							cfgLife:         s.cfgLife,
							bindSerial:      s.bindSerial,
							publishedRev:    rev,
							admittedAsEmpty: true,
						}
					} else {
						capErr := fmt.Errorf("%w: %s per-slot persistence writer limit (%d) reached", errCatalogPersist, catalogPersistErrPrefix, maxPositiveWritersPerSlot)
						s.lastErr = capErr.Error()
						s.registry.recordSlotPersistError(catPath, s.key, s.cfg.ID, s.scope, s.cfgLife, rev, capErr)
					}
				}
			}
		}
	} else {
		s.lastErr = err.Error()
	}
	close(done)
	current := s.current
	s.mu.Unlock()
	if s.registry != nil {
		s.registry.mu.Unlock()
	}
	releaseReservation()
	if err != nil {
		return nil, err
	}
	if !pendingInvalid {
		if shouldPersistStartup {
			_ = s.flushCatalogPersistenceContext(ctx, startTicket)
		} else if waitRetireCh != nil {
			_ = s.waitAndFlushRetirement(waitRetireCh, startTicket)
		}
	}
	return current, nil
}

// start creates the client for the configuration. A stdio command that cannot be resolved fails here,
// before a process exists, so a missing binary is a start error rather than a spawn failure; so does a
// session binding outside the include list, which only an entry loaded from disk can carry.
func (s *server) start(ctx context.Context, cfg Config, workspace string, gen uint64) (session, error) {
	if err := cfg.bindingError(); err != nil {
		return nil, err
	}
	startCtx, cancel := context.WithTimeout(ctx, DefaultCatalogTimeout)
	defer cancel()
	spawn := cfg
	spawn.Workspace = workspace
	instanceID := s.instanceID
	opts := clientOptions{
		onToolsListChanged: func() {
			s.handleToolsListChanged(instanceID, gen)
		},
	}
	switch cfg.transport() {
	case TransportHTTP, TransportSSE:
		client, err := startHTTPClientWithOptions(startCtx, spawn, opts)
		if err != nil {
			return nil, err
		}
		return client, nil
	default:
		if path, err := exec.LookPath(cfg.Command); err != nil {
			return nil, fmt.Errorf("mcp server %s: command %q is not available: %w", cfg.ID, cfg.Command, err)
		} else {
			spawn.Command = path
		}
		client, err := startClient(startCtx, spawn, opts)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
}

// catalogPersistSnapshot captures the latest authoritative published catalog revision for disk
// persistence independently of per-connection lifecycle generations (s.gen).
type catalogPersistSnapshot struct {
	origin     *catalogCapture
	rev        uint64
	gen        uint64
	cfgLife    uint64
	bindSerial uint64
	notifySeq  uint64
	fetchSeq   uint64
	cfg        Config
	scope      string
	tools      []Tool
}

// catalogWriteTicket carries the exact immutable authority tokens admitted for one bounded disk
// persistence attempt.
type catalogWriteTicket struct {
	path            string
	cfg             Config
	scope           string
	instanceID      uint64
	gen             uint64
	cfgLife         uint64
	bindSerial      uint64
	publishedRev    uint64
	admittedAsEmpty bool
}

// catalogRefreshOp is one shared, singleflight tools/list operation bound to a specific server
// instance, lifecycle generation, spawn configuration, and pre-fetch invalidation epoch (startSeq).
type catalogRefreshOp struct {
	instanceID uint64
	gen        uint64
	cfg        Config
	startSeq   uint64
	fetchSeq   uint64
	done       chan struct{}

	// Written strictly before close(done) and immutable afterwards.
	tools      []Tool
	err        error
	persistErr error
	published  bool
	superseded bool
}

// ensureLifecycleCtxLocked lazily initializes the server-instance-owned context used by shared
// catalog refreshes. Caller holds s.mu.
func (s *server) ensureLifecycleCtxLocked() context.Context {
	if s.lifecycleCtx == nil {
		s.lifecycleCtx, s.lifecycleCancel = context.WithCancel(context.Background())
	}
	return s.lifecycleCtx
}

// fetchWaitChLocked returns a channel that is closed on the next change to in-flight fetch slots,
// activeFetch installation, or server teardown. Caller holds s.mu.
func (s *server) fetchWaitChLocked() <-chan struct{} {
	if s.fetchChanged == nil {
		s.fetchChanged = make(chan struct{})
	}
	return s.fetchChanged
}

// broadcastFetchChangedLocked wakes every goroutine waiting on a catalog fetch slot or active
// singleflight target. Caller holds s.mu.
func (s *server) broadcastFetchChangedLocked() {
	if s.fetchChanged != nil {
		close(s.fetchChanged)
		s.fetchChanged = nil
	}
}

// handleToolsListChanged synchronously advances the monotonic invalidation epoch (notifySeq),
// revokes live catalog authority for the exact (instanceID, gen) that emitted
// notifications/tools/list_changed, detaches any pre-notification singleflight fetch, and ensures
// a bounded auto-refresh driver is active without blocking the transport readLoop or resurrecting
// a stopped/replaced instance.
func (s *server) handleToolsListChanged(instanceID, gen uint64) {
	s.mu.Lock()
	if s.instanceID != instanceID || s.removed || s.gen != gen {
		s.mu.Unlock()
		return
	}
	if s.starting && s.current == nil {
		s.pendingInvalidGen = gen
		s.notifySeq++
		if s.pendingPersist != nil && s.pendingPersist.gen <= gen {
			s.pendingPersistInvalidated = true
		}
		s.mu.Unlock()
		return
	}
	if s.current == nil {
		s.mu.Unlock()
		return
	}
	s.notifySeq++
	s.activeFetch = nil
	s.invalidateLiveCatalogLocked(gen)
	if s.pendingPersist != nil && s.pendingPersist.gen <= gen {
		s.pendingPersistInvalidated = true
	}
	s.ensureAutoRefreshLocked(instanceID, gen)
	s.mu.Unlock()
}

// ensureAutoRefreshLocked guarantees that one bounded auto-refresh driver goroutine is active for
// the running client. If one is already running, it will atomically observe the incremented
// s.notifySeq under s.mu before it can ever clear s.refreshInFlight. Caller holds s.mu.
func (s *server) ensureAutoRefreshLocked(instanceID, gen uint64) {
	if s.refreshInFlight {
		return
	}
	parentCtx := s.ensureLifecycleCtxLocked()
	s.refreshInFlight = true
	done := make(chan struct{})
	s.refreshDone = done
	client := s.current
	cfg := s.cfg
	go s.runAutoRefresh(parentCtx, done, client, instanceID, gen, cfg)
}

// startFetchLocked allocates and launches one new shared catalog fetch under s.mu after the caller
// has verified capacity (len(s.inFlightFetches) < maxInFlightCatalogFetches). Caller holds s.mu.
func (s *server) startFetchLocked(ctx context.Context, client session, instanceID, gen uint64, cfg Config) *catalogRefreshOp {
	lctx := s.ensureLifecycleCtxLocked()
	s.nextFetchSeq++
	op := &catalogRefreshOp{
		instanceID: instanceID,
		gen:        gen,
		cfg:        cfg,
		startSeq:   s.notifySeq,
		fetchSeq:   s.nextFetchSeq,
		done:       make(chan struct{}),
	}
	s.activeFetch = op
	if s.inFlightFetches == nil {
		s.inFlightFetches = make(map[*catalogRefreshOp]struct{})
	}
	s.inFlightFetches[op] = struct{}{}
	s.broadcastFetchChangedLocked()
	go s.runSharedFetch(safefs.InheritCatalogRetry(lctx, ctx), client, op)
	return op
}

// acquireOrStartFetch enforces the single per-server global listing concurrency cap
// (maxInFlightCatalogFetches) across ALL refresh triggers: explicit RefreshTools, replay
// revalidation (revalidateForReplay), notification auto-refresh (runAutoRefresh), retries, and
// recovery (SOL-D5-REFRESH-CAP-06). Callers requiring post-entry freshness (replay revalidation)
// set requirePostEntry=true so they only join a same-epoch fetch started strictly after entry
// (fetchSeq > entryFetchSeq); other callers join any legal same-epoch activeFetch. Cancelled
// waiters return immediately without acquiring or leaking any slot.
func (s *server) acquireOrStartFetch(ctx context.Context, client session, instanceID, gen uint64, cfg Config, requirePostEntry bool) (*catalogRefreshOp, uint64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	if s.instanceID != instanceID || s.removed || s.current != client || s.gen != gen || !sameSpawnConfig(s.cfg, cfg) {
		s.mu.Unlock()
		return nil, 0, ErrNotConnected
	}
	var minFetchSeq uint64
	if requirePostEntry {
		minFetchSeq = s.nextFetchSeq
	}
	for {
		if s.instanceID != instanceID || s.removed || s.current != client || s.gen != gen || !sameSpawnConfig(s.cfg, cfg) {
			s.mu.Unlock()
			return nil, minFetchSeq, ErrNotConnected
		}
		if op := s.tryFetchLocked(ctx, minFetchSeq); op != nil {
			s.mu.Unlock()
			return op, minFetchSeq, nil
		}
		waitCh := s.fetchWaitChLocked()
		lctx := s.ensureLifecycleCtxLocked()
		s.mu.Unlock()
		select {
		case <-waitCh:
		case <-lctx.Done():
			return nil, minFetchSeq, ErrNotConnected
		case <-ctx.Done():
			return nil, minFetchSeq, ctx.Err()
		}
		s.mu.Lock()
	}
}

// tryFetchLocked joins or starts a fetch for the verified current client.
// Callers that hold admission authority must not wait for a free slot under it.
func (s *server) tryFetchLocked(ctx context.Context, minFetchSeq uint64) *catalogRefreshOp {
	if op := s.activeFetch; op != nil && op.instanceID == s.instanceID && op.gen == s.gen &&
		op.startSeq == s.notifySeq && op.fetchSeq > minFetchSeq && sameSpawnConfig(op.cfg, s.cfg) {
		return op
	}
	if len(s.inFlightFetches) >= maxInFlightCatalogFetches {
		return nil
	}
	return s.startFetchLocked(ctx, s.current, s.instanceID, s.gen, s.cfg)
}

func fetchClientTools(ctx context.Context, client session) ([]Tool, error) {
	if refresher, ok := client.(interface {
		RefreshTools(context.Context) ([]Tool, error)
	}); ok {
		return refresher.RefreshTools(ctx)
	}
	return client.ListTools(ctx)
}

// runSharedFetch executes one server-owned tools/list RPC bounded by DefaultCatalogTimeout and
// cancelled only by server lifecycle teardown (stop/reload/close), never by an individual caller's
// cancellation. Results (BOTH successes AND failures) are fenced by (instanceID, gen, cfg) AND
// monotonic ordering (notifySeq == startSeq && fetchSeq >= publishedFetchSeq), so a newer failed
// fetch fences delayed older successes from restoring memory authority or writing disk cache
// (SOL-D5-FETCH-FAILURE-FENCE-07). op remains registered in s.inFlightFetches until disk
// persistence finishes so Stop/Close joins both RPC execution and catalog persistence cleanly.
func (s *server) runSharedFetch(lifecycleCtx context.Context, client session, op *catalogRefreshOp) {
	defer func() {
		s.mu.Lock()
		if s.inFlightFetches != nil && s.gen == op.gen {
			delete(s.inFlightFetches, op)
			s.broadcastFetchChangedLocked()
		}
		s.mu.Unlock()
		close(op.done)
	}()

	stepCtx, stepCancel := context.WithTimeout(lifecycleCtx, DefaultCatalogTimeout)
	defer stepCancel()
	origin := s.captureDiscovery(stepCtx, op.cfg, op.gen, op.fetchSeq)
	tools, err := fetchClientTools(stepCtx, client)

	var trustSeq uint64
	var trusted bool
	if s.registry != nil {
		trustSeq, trusted = s.registry.sampleProjectTrust()
		s.registry.mu.Lock()
	}
	shouldPersist := false
	var waitRetireCh <-chan struct{}
	var ticket catalogWriteTicket
	s.mu.Lock()
	if s.activeFetch == op {
		s.activeFetch = nil
	}
	if lifecycleCtx.Err() != nil || s.instanceID != op.instanceID || s.removed || s.current != client || s.gen != op.gen || !sameSpawnConfig(s.cfg, op.cfg) {
		op.err = ErrNotConnected
		s.mu.Unlock()
		if s.registry != nil {
			s.registry.mu.Unlock()
		}
		return
	}
	// Monotonic epoch & sequence fence (OPUS-D5-F01, SOL-D5-FETCH-FAILURE-FENCE-07):
	// Any notification or newer completed fetch (success OR failure) after this fetch started
	// fences BOTH its success AND its failure without mutating liveCatalog, catalog, catalogGen,
	// lastErr, or persisted disk state.
	if s.notifySeq != op.startSeq || op.fetchSeq < s.publishedFetchSeq {
		op.superseded = true
		op.err = err
		s.mu.Unlock()
		if s.registry != nil {
			s.registry.mu.Unlock()
		}
		return
	}
	s.publishedFetchSeq = op.fetchSeq
	if err != nil {
		s.lastErr = fmt.Sprintf("%s %v", catalogRefreshErrPrefix, err)
		s.invalidateLiveCatalogLocked(op.gen)
		if s.pendingPersist != nil && s.pendingPersist.gen <= op.gen {
			s.pendingPersistInvalidated = true
		}
		op.err = err
		s.mu.Unlock()
		if s.registry != nil {
			s.registry.mu.Unlock()
		}
		return
	}
	if s.registry != nil {
		effTrusted := s.registry.acceptTrustObservationLocked(trustSeq, trusted)
		curCfg, curScope, curEntry, curBind, ok := s.registry.observeBindingLocked(s.cfg.ID, effTrusted)
		if s.registry.closed ||
			s.registry.servers[s.key] != s ||
			!ok ||
			curScope != normalizeCatalogScope(s.scope) ||
			!sameSpawnConfig(curCfg, op.cfg) ||
			(s.cfgLife != 0 && curEntry.life != s.cfgLife) ||
			(s.bindSerial != 0 && curBind.bindSerial != s.bindSerial) {
			op.err = ErrNotConnected
			s.mu.Unlock()
			s.registry.mu.Unlock()
			return
		}
		if s.cfgLife == 0 {
			s.cfgLife = curEntry.life
			s.bindSerial = curBind.bindSerial
		}
	}
	newOrigin := s.registry != nil && s.registry.managed.Load() != nil && (s.pendingPersist == nil || !sameDiscoveryOwner(s.pendingPersist.origin, origin))
	changed := newOrigin || !s.liveCatalogValid || s.liveCatalogInvalid || s.liveCatalogGen != op.gen || !toolsEqual(s.liveCatalog, tools)
	if changed {
		s.setLiveCatalogLocked(op.gen, tools)
		s.catalog = cloneTools(tools)
		s.catalogSet = true
		var rev uint64
		if s.registry != nil {
			rev = s.registry.catalogRev.Add(1)
		} else {
			rev = s.catalogContentRev + 1
		}
		s.catalogContentRev = rev
		s.pendingPersist = &catalogPersistSnapshot{
			rev:        rev,
			gen:        op.gen,
			cfgLife:    s.cfgLife,
			bindSerial: s.bindSerial,
			notifySeq:  op.startSeq,
			fetchSeq:   op.fetchSeq,
			cfg:        s.cfg,
			scope:      s.scope,
			tools:      cloneTools(tools),
			origin:     origin,
		}
		s.pendingPersistInvalidated = false
	} else if s.pendingPersist != nil && s.pendingPersist.gen == op.gen && s.pendingPersist.rev == s.catalogContentRev {
		// An identical successful refresh confirms the exact same pending content revision at the
		// newer publishedFetchSeq so an in-flight writer for this revision remains authoritative.
		s.pendingPersist.fetchSeq = op.fetchSeq
		s.pendingPersist.notifySeq = op.startSeq
		s.pendingPersistInvalidated = false
	}
	var catPath string
	if s.registry != nil {
		catPath = s.registry.catalogPathFast(s.key, s.cfg)
	}
	needsDisk := false
	if catPath != "" {
		isEmpty := len(tools) == 0
		if changed {
			fp := catalogFingerprint(s.cfg, s.scope)
			s.registry.recordCatalogPublish(catPath, s.key, s.cfg.ID, s.scope, fp, s.catalogContentRev, s.cfgLife, s.bindSerial, isEmpty)
		}
		pendingRet := s.registry.hasPendingRetirementForScope(catPath, s.scope, s.cfgLife)
		needsDisk = s.persistedLife != s.cfgLife ||
			s.persistedBindSerial != s.bindSerial ||
			s.persistedContentRev < s.catalogContentRev ||
			pendingRet
		// U1 contract: a changed publish always flushes; an identical refresh flushes iff no
		// active tracked writer already owns the pending obligation (retrying prior failures when
		// persistWaiters == 0, while returning live-only nil when an active writer owns it).
		if needsDisk && (changed || s.persistWaiters == 0) {
			admitted, waitCh := s.registry.admitPersistWriter(catPath, s.key, s.cfg.ID, isEmpty)
			if admitted {
				s.beginPersistLocked(op.gen)
				shouldPersist = true
				ticket = catalogWriteTicket{
					path:            catPath,
					cfg:             s.cfg,
					scope:           s.scope,
					instanceID:      op.instanceID,
					gen:             op.gen,
					cfgLife:         s.cfgLife,
					bindSerial:      s.bindSerial,
					publishedRev:    s.catalogContentRev,
					admittedAsEmpty: isEmpty,
				}
			} else if isEmpty && waitCh != nil {
				s.beginPersistLocked(op.gen)
				waitRetireCh = waitCh
				ticket = catalogWriteTicket{
					path:            catPath,
					cfg:             s.cfg,
					scope:           s.scope,
					instanceID:      op.instanceID,
					gen:             op.gen,
					cfgLife:         s.cfgLife,
					bindSerial:      s.bindSerial,
					publishedRev:    s.catalogContentRev,
					admittedAsEmpty: true,
				}
			} else {
				capErr := fmt.Errorf("%w: %s per-slot persistence writer limit (%d) reached", errCatalogPersist, catalogPersistErrPrefix, maxPositiveWritersPerSlot)
				s.lastErr = capErr.Error()
				s.registry.recordSlotPersistError(catPath, s.key, s.cfg.ID, s.scope, s.cfgLife, s.catalogContentRev, capErr)
				op.persistErr = capErr
			}
		}
	}
	if op.persistErr == nil && (!needsDisk || shouldPersist || waitRetireCh != nil || !strings.HasPrefix(s.lastErr, catalogPersistErrPrefix)) {
		s.lastErr = ""
	}
	s.touchLocked()
	op.tools = cloneTools(tools)
	op.published = true
	s.mu.Unlock()
	if s.registry != nil {
		s.registry.mu.Unlock()
	}

	if shouldPersist {
		op.persistErr = s.flushCatalogPersistenceContext(stepCtx, ticket)
	} else if waitRetireCh != nil {
		op.persistErr = s.waitAndFlushRetirement(waitRetireCh, ticket)
	}
}

type persistEval struct {
	snap    *catalogPersistSnapshot
	entry   cfgLifeEntry
	outcome persistOutcome
	done    bool
	err     error
}

// evaluatePersistAuthorityLocked is the SINGLE unified catalog persistence commit predicate
// (Option B: L1 definition lifetime ∧ L2 effective binding/trust ∧ E identity/replacement/start-claim
// ∧ S generation/snapshot ∧ I invalidation/notify/fetchSeq ∧ O Registry-wide commitRev/latestPubRev
// ∧ R pending retirement cutoff). Caller holds r.mu -> s.mu (and never holds catalogAuthMu).
func (s *server) evaluatePersistAuthorityLocked(ticket catalogWriteTicket, effTrusted bool) persistEval {
	r := s.registry
	normScope := normalizeCatalogScope(ticket.scope)
	recSnap := r.readCatalogRecordSnapshot(ticket.path, normScope)
	alreadyPersistedBySelf := s.persistedLife == ticket.cfgLife &&
		s.persistedBindSerial == ticket.bindSerial &&
		s.persistedGen == ticket.gen &&
		s.persistedContentRev >= ticket.publishedRev

	// L1: Registry-owned definition lifetime check (closes SOL-D5-DETACHED-CONFIG-ABA-09 & Opus E).
	curCfg, curEntry, cfgOK := r.configEntryLocked(normScope, ticket.cfg.ID)
	lifeMatch := cfgOK && curEntry.life == ticket.cfgLife && sameSpawnConfig(curCfg, ticket.cfg)

	// L2: Registry-owned effective binding & dynamic trust check (U2).
	_, effScope, _, effBind, effOK := r.observeBindingLocked(ticket.cfg.ID, effTrusted)
	bindMatch := effOK && effScope == normScope && effBind.life == ticket.cfgLife && effBind.bindSerial == ticket.bindSerial

	// E: Server deletion, instance identity, active table replacement, and newer cross-instance start claim.
	replaced := r.servers[s.key] != nil && r.servers[s.key] != s
	newerStartInstance := recSnap.latestStartLife == ticket.cfgLife && recSnap.latestStartInstance > ticket.instanceID
	if s.deleted || replaced || newerStartInstance ||
		s.instanceID != ticket.instanceID ||
		s.cfgLife != ticket.cfgLife ||
		s.bindSerial != ticket.bindSerial ||
		!sameSpawnConfig(s.cfg, ticket.cfg) ||
		!lifeMatch || !bindMatch {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeConfigurationInvalidated,
			done:    true,
			err:     fmt.Errorf("%w: %s server removed, replaced, or reconfigured before catalog could be persisted", errCatalogPersist, catalogPersistErrPrefix),
		}
	}

	// S: Snapshot validity, lifecycle generation, and same-server start-claim fence (Sol F / Persist-04).
	snap := s.pendingPersist
	if snap == nil ||
		snap.cfgLife != ticket.cfgLife ||
		snap.bindSerial != ticket.bindSerial ||
		!sameSpawnConfig(snap.cfg, ticket.cfg) ||
		normalizeCatalogScope(snap.scope) != normScope {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeConfigurationInvalidated,
			done:    true,
			err:     fmt.Errorf("%w: %s server configuration changed before catalog could be persisted", errCatalogPersist, catalogPersistErrPrefix),
		}
	}
	if snap.gen != ticket.gen || (s.current != nil && s.gen != snap.gen) || s.maxStartClaimGen > snap.gen {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeConfigurationInvalidated,
			done:    true,
			err:     fmt.Errorf("%w: %s catalog superseded by newer server generation before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
		}
	}

	// I: Invalidation, tools/list_changed epoch, and monotonic fetch sequence fence.
	if s.pendingPersistInvalidated {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeConfigurationInvalidated,
			done:    true,
			err:     fmt.Errorf("%w: %s catalog invalidated before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
		}
	}
	if s.current != nil && s.gen == snap.gen {
		if !s.liveCatalogValid || s.liveCatalogInvalid || s.notifySeq != snap.notifySeq || s.publishedFetchSeq != snap.fetchSeq {
			if alreadyPersistedBySelf {
				return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
			}
			return persistEval{
				outcome: persistOutcomeConfigurationInvalidated,
				done:    true,
				err:     fmt.Errorf("%w: %s catalog invalidated before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
			}
		}
	}

	// O: Registry-wide per-path disk commit & cross-instance publish ordering (closes OPUS-D5-DESIGN-F2).
	if recSnap.commitRev >= snap.rev {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeSupersededByNewerCommit,
			done:    true,
			err:     fmt.Errorf("%w: %s catalog superseded by newer committed revision before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
		}
	}
	if recSnap.latestPubRev > snap.rev {
		if alreadyPersistedBySelf {
			return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
		}
		return persistEval{
			outcome: persistOutcomeSupersededByNewerCommit,
			done:    true,
			err:     fmt.Errorf("%w: %s catalog superseded by newer server revision before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
		}
	}

	// R: Pending retirement cutoff forbids committing an older positive snapshot past a retirement rev.
	if len(snap.tools) > 0 && recSnap.hasScopeRetire && recSnap.scopeRetireRev >= snap.rev {
		return persistEval{
			outcome: persistOutcomeSupersededByNewerCommit,
			done:    true,
			err:     fmt.Errorf("%w: %s catalog superseded by pending retirement before persistence completed", errCatalogPersist, catalogPersistErrPrefix),
		}
	}

	// Already durably committed at or above snap.rev with no remaining retirement debt.
	if s.persistedLife == ticket.cfgLife &&
		s.persistedBindSerial == ticket.bindSerial &&
		s.persistedGen == ticket.gen &&
		s.persistedContentRev >= snap.rev &&
		!recSnap.hasScopeRetire {
		return persistEval{outcome: persistOutcomeSupersededByNewerCommit, done: true}
	}

	return persistEval{snap: snap, entry: curEntry, done: false}
}

// waitAndFlushRetirement waits outside all locks for an existing per-path retirement owner to
// complete, then either verifies the retirement revision was settled or acquires the retirement
// owner slot to flush it through flushCatalogPersistence.
func (s *server) waitAndFlushRetirement(waitCh <-chan struct{}, ticket catalogWriteTicket) error {
	const maxRetireWaits = 4
	for attempt := 0; attempt < maxRetireWaits; attempt++ {
		if waitCh != nil {
			<-waitCh
		}
		admitted, nextWait := s.registry.admitPersistWriter(ticket.path, s.key, ticket.cfg.ID, true)
		if admitted {
			return s.flushCatalogPersistence(ticket)
		}
		recSnap := s.registry.readCatalogRecordSnapshot(ticket.path, ticket.scope)
		if !recSnap.hasScopeRetire && recSnap.commitRev >= ticket.publishedRev {
			trustSeq, trusted := s.registry.sampleProjectTrust()
			s.registry.mu.Lock()
			s.mu.Lock()
			effTrusted := s.registry.acceptTrustObservationLocked(trustSeq, trusted)
			eval := s.evaluatePersistAuthorityLocked(ticket, effTrusted)
			if !eval.done {
				if ticket.publishedRev > s.persistedContentRev {
					s.persistedContentRev = ticket.publishedRev
				}
				s.persistedLife = ticket.cfgLife
				s.persistedBindSerial = ticket.bindSerial
				s.persistedGen = ticket.gen
				if s.persistedContentRev >= s.catalogContentRev && strings.HasPrefix(s.lastErr, catalogPersistErrPrefix) {
					s.lastErr = ""
				}
			}
			s.endPersistLocked(ticket.gen)
			s.mu.Unlock()
			s.registry.mu.Unlock()
			return eval.err
		}
		waitCh = nextWait
	}
	s.mu.Lock()
	s.endPersistLocked(ticket.gen)
	s.mu.Unlock()
	return fmt.Errorf("%w: %s concurrent retirement owner did not settle before wait budget exhausted", errCatalogPersist, catalogPersistErrPrefix)
}

// flushCatalogPersistence executes the unified two-phase compare-and-commit catalog write with an
// acyclic global lock order:
//
//	s.catalogSaveMu (Phase 1 entry gate only) -> r.mu -> s.mu -> r.catalogDiskMu -> r.stateMu
//	(r.catalogAuthMu is acquired only as a strict leaf with zero outgoing lock edges)
//
// Phase 1 validates authority under s.catalogSaveMu -> r.mu -> s.mu; if fenced (eval.done), it
// settles any authorized Registry-owned pending retirement on ticket.path before returning (closing
// SOL-D5-EMPTY-RETIREMENT-08, Schedule A, G-fail, and H-fail). Phase 2 stages the private temp file
// outside every lock. Phase 3 enters the atomic commit boundary (r.mu -> s.mu -> r.catalogDiskMu),
// re-evaluates the single unified predicate, executes either checked retirement (empty) or atomic
// Rename (non-empty), and advances disk commit witnesses and server persisted revisions atomically.
func (s *server) flushCatalogPersistence(ticket catalogWriteTicket) error {
	return s.flushCatalogPersistenceContext(context.Background(), ticket)
}
func (s *server) flushCatalogPersistenceContext(ctx context.Context, ticket catalogWriteTicket) error {
	ended := false
	endWaiterLocked := func() {
		if !ended {
			s.endPersistLocked(ticket.gen)
			if s.registry != nil && ticket.path != "" {
				s.registry.releasePersistWriter(ticket.path, ticket.admittedAsEmpty)
			}
			ended = true
		}
	}
	defer func() {
		if !ended {
			s.mu.Lock()
			endWaiterLocked()
			s.mu.Unlock()
		}
	}()

	if s.registry == nil || ticket.path == "" {
		return nil
	}

	if d := s.registry.managed.Load(); d != nil {
		return s.flushManaged(ctx, d, ticket)
	}
	if s.registry.liveOnly.Load() {
		return nil
	}
	const maxCommitAttempts = 8
	for attempt := 0; attempt < maxCommitAttempts; attempt++ {
		if attempt == 0 {
			s.catalogSaveMu.Lock()
		}
		trustSeq1, trusted1 := s.registry.sampleProjectTrust()
		s.registry.mu.Lock()
		s.mu.Lock()
		effTrusted1 := s.registry.acceptTrustObservationLocked(trustSeq1, trusted1)
		eval := s.evaluatePersistAuthorityLocked(ticket, effTrusted1)
		if eval.done {
			s.registry.catalogDiskMu.Lock()
			retireErr := s.registry.settlePendingRetirementsLocked(ticket.path)
			s.registry.catalogDiskMu.Unlock()
			retErr := errors.Join(eval.err, retireErr)
			endWaiterLocked()
			s.mu.Unlock()
			s.registry.mu.Unlock()
			if attempt == 0 {
				s.catalogSaveMu.Unlock()
			}
			return retErr
		}
		snap := eval.snap
		targetRev := snap.rev
		targetGen := snap.gen
		targetNotifySeq := snap.notifySeq
		targetFetchSeq := snap.fetchSeq
		targetTools := cloneTools(snap.tools)
		targetCfg := s.cfg
		targetScope := s.scope
		targetProjRev := eval.entry.projRev
		hook := s.testHookBeforeCatalogCommit
		s.mu.Unlock()
		s.registry.mu.Unlock()
		if attempt == 0 {
			s.catalogSaveMu.Unlock()
		}

		// Phase 2: stage private temp file outside r.mu, s.mu, r.catalogDiskMu, and s.catalogSaveMu.
		staged, stageErr := s.registry.stageCatalog(s.key, targetCfg, targetScope, targetTools)
		if stageErr != nil {
			wrappedStageErr := fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, stageErr)
			s.registry.mu.Lock()
			s.mu.Lock()
			stillLatest := !s.deleted &&
				s.instanceID == ticket.instanceID &&
				s.cfgLife == ticket.cfgLife &&
				s.bindSerial == ticket.bindSerial &&
				sameSpawnConfig(s.cfg, ticket.cfg) &&
				s.scope == targetScope &&
				s.catalogContentRev == targetRev &&
				!s.pendingPersistInvalidated &&
				(s.current == nil || (s.gen == targetGen && s.notifySeq == targetNotifySeq && s.publishedFetchSeq == targetFetchSeq))
			if stillLatest {
				s.lastErr = fmt.Sprintf("%s %v", catalogPersistErrPrefix, stageErr)
			}
			s.registry.recordSlotPersistError(ticket.path, s.key, targetCfg.ID, targetScope, ticket.cfgLife, targetRev, stageErr)
			endWaiterLocked()
			s.mu.Unlock()
			s.registry.mu.Unlock()
			return wrappedStageErr
		}
		staged.projRev = targetProjRev

		if hook != nil {
			hook(targetRev, cloneTools(targetTools))
		}

		// Phase 3: atomic commit boundary (sample trust outside r.mu, then r.mu -> s.mu -> r.catalogDiskMu).
		trustSeq3, trusted3 := s.registry.sampleProjectTrust()
		s.registry.mu.Lock()
		s.mu.Lock()
		effTrusted3 := s.registry.acceptTrustObservationLocked(trustSeq3, trusted3)
		commitEval := s.evaluatePersistAuthorityLocked(ticket, effTrusted3)
		if commitEval.done {
			s.registry.catalogDiskMu.Lock()
			retireErr := s.registry.settlePendingRetirementsLocked(ticket.path)
			s.registry.catalogDiskMu.Unlock()
			retErr := errors.Join(commitEval.err, retireErr)
			endWaiterLocked()
			s.mu.Unlock()
			s.registry.mu.Unlock()
			staged.cleanup()
			return retErr
		}
		commitSnap := commitEval.snap
		// If a newer authoritative revision or exposure-only edit (projRev/fingerprint) superseded
		// what we staged, discard the stale temp file and retry with the newest authoritative state.
		if commitSnap.rev != targetRev ||
			commitSnap.gen != targetGen ||
			commitEval.entry.projRev != staged.projRev ||
			commitEval.entry.fingerprint != staged.fingerprint {
			s.mu.Unlock()
			s.registry.mu.Unlock()
			staged.cleanup()
			continue
		}

		s.registry.catalogDiskMu.Lock()
		commitPath := s.registry.catalogPathFast(s.key, s.cfg)
		if commitPath != staged.path {
			s.registry.catalogDiskMu.Unlock()
			s.mu.Unlock()
			s.registry.mu.Unlock()
			staged.cleanup()
			continue
		}
		var saveErr error
		if staged.empty {
			saveErr = s.registry.settlePendingRetirementsLocked(commitPath)
		} else {
			saveErr = s.registry.commitStagedCatalogLocked(staged)
			if saveErr == nil {
				s.registry.recordDiskCommit(commitPath, s.key, s.cfg.ID, targetScope, staged.fingerprint, targetRev, ticket.cfgLife, ticket.instanceID)
			}
		}
		s.registry.catalogDiskMu.Unlock()

		if saveErr == nil {
			if targetRev > s.persistedContentRev {
				s.persistedContentRev = targetRev
			}
			s.persistedLife = ticket.cfgLife
			s.persistedBindSerial = ticket.bindSerial
			s.persistedGen = targetGen
			if s.persistedContentRev >= s.catalogContentRev && strings.HasPrefix(s.lastErr, catalogPersistErrPrefix) {
				s.lastErr = ""
			}
		} else {
			if !errors.Is(saveErr, errCatalogPersist) {
				saveErr = fmt.Errorf("%w: %s %w", errCatalogPersist, catalogPersistErrPrefix, saveErr)
			}
			stillLatest := s.catalogContentRev == targetRev &&
				!s.pendingPersistInvalidated &&
				(s.current == nil || (s.gen == targetGen && s.notifySeq == targetNotifySeq && s.publishedFetchSeq == commitSnap.fetchSeq))
			if stillLatest {
				s.lastErr = fmt.Sprintf("%s %v", catalogPersistErrPrefix, saveErr)
			}
			s.registry.recordSlotPersistError(commitPath, s.key, s.cfg.ID, targetScope, ticket.cfgLife, targetRev, saveErr)
		}
		endWaiterLocked()
		s.mu.Unlock()
		s.registry.mu.Unlock()
		staged.cleanup()
		return saveErr
	}

	s.registry.mu.Lock()
	s.mu.Lock()
	s.registry.catalogDiskMu.Lock()
	retireErr := s.registry.settlePendingRetirementsLocked(ticket.path)
	s.registry.catalogDiskMu.Unlock()
	lost := s.persistedLife != ticket.cfgLife ||
		s.persistedBindSerial != ticket.bindSerial ||
		s.persistedGen != ticket.gen ||
		s.persistedContentRev < ticket.publishedRev
	endWaiterLocked()
	s.mu.Unlock()
	s.registry.mu.Unlock()
	if lost {
		return errors.Join(fmt.Errorf("%w: %s catalog superseded repeatedly before commit completed", errCatalogPersist, catalogPersistErrPrefix), retireErr)
	}
	return retireErr
}

// runAutoRefresh drives bounded notification-triggered refreshes using the shared singleflight
// fetch engine under the same global listing concurrency cap (acquireOrStartFetch). It checks
// s.notifySeq > op.startSeq and clears s.refreshInFlight atomically inside the SAME s.mu critical
// section so a notification arriving right after publish can never be lost (OPUS-D5-F02).
func (s *server) runAutoRefresh(parentCtx context.Context, done chan struct{}, client session, instanceID, gen uint64, cfg Config) {
	clearDriverLocked := func() {
		if s.refreshDone == done {
			s.refreshInFlight = false
			s.refreshDone = nil
		}
	}
	defer close(done)

	for attempt := 0; attempt < maxCoalescedRefreshAttempts; attempt++ {
		op, _, err := s.acquireOrStartFetch(parentCtx, client, instanceID, gen, cfg, false)
		if err != nil {
			s.mu.Lock()
			clearDriverLocked()
			s.mu.Unlock()
			return
		}

		select {
		case <-op.done:
		case <-parentCtx.Done():
			s.mu.Lock()
			clearDriverLocked()
			s.mu.Unlock()
			return
		}

		if hook := s.testHookAfterRefreshPublish; hook != nil {
			hook()
		}

		s.mu.Lock()
		if parentCtx.Err() != nil || s.instanceID != instanceID || s.removed || s.current != client || s.gen != gen || !sameSpawnConfig(s.cfg, cfg) {
			clearDriverLocked()
			s.mu.Unlock()
			return
		}
		if s.notifySeq > op.startSeq {
			if attempt+1 < maxCoalescedRefreshAttempts {
				s.mu.Unlock()
				continue
			}
			s.lastErr = catalogBudgetErrPrefix + " after repeated tools/list_changed notifications"
			s.invalidateLiveCatalogLocked(gen)
			if s.pendingPersist != nil && s.pendingPersist.gen <= gen {
				s.pendingPersistInvalidated = true
			}
			clearDriverLocked()
			s.mu.Unlock()
			return
		}
		clearDriverLocked()
		s.mu.Unlock()
		return
	}
}

// refreshTools asks a running server for its tool list through the unified bounded singleflight
// refresh state machine (acquireOrStartFetch). Caller cancellation aborts only this caller's wait
// without revoking shared live catalog authority; superseded pre-notification fetches never
// overwrite newer catalogs; disk persistence failures or aborted persistence obligations are
// returned truthfully instead of claiming durable success.
func (s *server) refreshTools(ctx context.Context) ([]Tool, error) {
	client, err := s.ensure(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.removed || s.current != client {
		s.mu.Unlock()
		return nil, ErrNotConnected
	}
	instanceID := s.instanceID
	gen := s.gen
	cfg := s.cfg
	s.mu.Unlock()

	op, _, err := s.acquireOrStartFetch(ctx, client, instanceID, gen, cfg, false)
	if err != nil {
		return nil, err
	}

	select {
	case <-op.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if op.published {
		if op.persistErr != nil {
			return cloneTools(op.tools), fmt.Errorf("mcp catalog persistence failed: %w", op.persistErr)
		}
		return cloneTools(op.tools), nil
	}
	if op.superseded {
		s.mu.Lock()
		if s.instanceID == instanceID && !s.removed && s.current == client && s.gen == gen {
			if live, ok := s.liveToolsLocked(); ok {
				catPath := ""
				if s.registry != nil {
					catPath = s.registry.catalogPathFast(s.key, s.cfg)
				}
				pendingRet := catPath != "" && s.registry.hasPendingRetirementForScope(catPath, s.scope, s.cfgLife)
				slotDiag := ""
				if catPath != "" {
					slotDiag = s.registry.catalogSlotDiagnostic(catPath, s.scope, s.cfgLife)
				}
				persistFailed := (s.persistedLife != s.cfgLife || s.persistedBindSerial != s.bindSerial || s.persistedContentRev < s.catalogContentRev || pendingRet) &&
					s.persistWaiters == 0 &&
					(strings.HasPrefix(s.lastErr, catalogPersistErrPrefix) || slotDiag != "")
				errMsg := s.lastErr
				if !strings.HasPrefix(errMsg, catalogPersistErrPrefix) && slotDiag != "" {
					errMsg = slotDiag
				}
				s.mu.Unlock()
				if persistFailed {
					return live, fmt.Errorf("%w: %s", errCatalogPersist, errMsg)
				}
				return live, nil
			}
		}
		s.mu.Unlock()
		if op.err != nil {
			return nil, op.err
		}
		return nil, errors.New("mcp tools refresh superseded by newer invalidation")
	}
	if op.err != nil {
		return nil, op.err
	}
	return cloneTools(op.tools), nil
}

// revalidateForReplay performs a bounded tools/list check for transports without a persistent
// server-push channel (e.g. Streamable HTTP) during verified exact replay, using the same unified
// bounded singleflight state machine (acquireOrStartFetch). A replay MUST verify against a
// tools/list requested strictly after the replay began (op.fetchSeq > entryFetchSeq), never
// joining an older in-flight fetch. Concurrent callers beyond maxInFlightCatalogFetches wait for a
// slot and coalesce onto any legal fetch started strictly after they entered. Caller cancellation
// stops only this caller's wait without leaking a slot.
func (s *server) revalidateForReplay(ctx context.Context, client session, instanceID, gen uint64, cfg Config) error {
	op, entryFetchSeq, err := s.acquireOrStartFetch(ctx, client, instanceID, gen, cfg, true)
	if err != nil {
		return err
	}

	select {
	case <-op.done:
	case <-ctx.Done():
		return ctx.Err()
	}

	if op.superseded {
		s.mu.Lock()
		freshAlreadyPublished := !s.removed &&
			s.instanceID == instanceID &&
			s.current == client &&
			s.gen == gen &&
			sameSpawnConfig(s.cfg, cfg) &&
			s.notifySeq == op.startSeq &&
			s.publishedFetchSeq > entryFetchSeq &&
			s.liveCatalogValid &&
			!s.liveCatalogInvalid
		s.mu.Unlock()
		if freshAlreadyPublished {
			return nil
		}
		if op.err != nil {
			return op.err
		}
		return errors.New("mcp catalog revalidation superseded by newer invalidation")
	}
	return op.err
}

// callTool runs one tool call with the server's own deadline, the run's tool deadline and the
// caller's cancellation, whichever is earliest, and with a bounded number of calls in flight. The
// budget is fixed when the call arrives and covers a cold start, the wait for a call slot and the
// request: a call already past it starts and contacts nothing, and a queued call gives up its wait.
func (s *server) callTool(ctx context.Context, toolName string, sessionID string, args map[string]any) (CallToolResult, error) {
	cfg, _ := s.config()
	if cfg.HostOnly && sessionID != "" {
		return CallToolResult{}, errors.New("mcp server is reserved for typed host capabilities")
	}
	// The include list is the server's exposure (ADR-0021 D4): a name outside it is refused here, before
	// anything starts, whatever tool list the caller was built from.
	if !cfg.included(toolName) {
		return CallToolResult{}, fmt.Errorf("mcp tool %s/%s is not in the server's include list", cfg.ID, toolName)
	}
	if binding := cfg.Session; binding != nil && sessionID != "" {
		// The runtime supplies the session id; a model-supplied value is replaced, so an action cannot
		// be attributed to another session.
		copied := make(map[string]any, len(args)+1)
		for key, value := range args {
			copied[key] = value
		}
		copied[binding.Argument] = sessionID
		args = copied
	}
	callCtx, cancel := context.WithTimeout(ctx, cfg.callTimeout())
	defer cancel()
	if deadline, ok := toolDeadline(callCtx); ok {
		var deadlineCancel context.CancelFunc
		callCtx, deadlineCancel = context.WithDeadline(callCtx, deadline)
		defer deadlineCancel()
	}
	if err := callCtx.Err(); err != nil {
		return CallToolResult{}, err
	}
	client, err := s.ensure(callCtx)
	if err != nil {
		return CallToolResult{}, err
	}
	s.mu.Lock()
	sem := s.sem
	s.mu.Unlock()
	if sem != nil {
		select {
		case sem <- struct{}{}:
		case <-callCtx.Done():
			return CallToolResult{}, callCtx.Err()
		}
		defer func() { <-sem }()
		// A slot freed as the budget ran out may win the select: the call still sends nothing.
		if err := callCtx.Err(); err != nil {
			return CallToolResult{}, err
		}
	}

	s.mu.Lock()
	if s.current != client || !sameSpawnConfig(s.cfg, cfg) {
		s.mu.Unlock()
		return CallToolResult{}, ErrNotConnected
	}
	gen := s.gen
	boundStart := cfg.Session != nil && cfg.Session.StartTool != "" && toolName == cfg.Session.StartTool
	if boundStart {
		s.boundStarts++
	}
	s.calls++
	s.mu.Unlock()
	result, callErr := client.CallTool(callCtx, toolName, args)
	// A call is use whatever its outcome: the idle timer counts from its end, not from its start.
	s.mu.Lock()
	s.calls--
	if boundStart && s.gen == gen {
		s.boundStarts--
		s.recordBoundStartLocked(cfg.Session, result, callErr)
	}
	s.touchLocked()
	s.mu.Unlock()

	switch {
	case callErr == nil:
		s.clearLastError()
		return result, nil
	case errors.Is(callErr, context.DeadlineExceeded):
		err = fmt.Errorf("mcp tool %s/%s timed out: %w", cfg.ID, toolName, callErr)
	case errors.Is(callErr, ErrClosed), errors.Is(callErr, ErrToolResultTooLarge):
		err = fmt.Errorf("mcp tool %s/%s failed: %w", cfg.ID, toolName, callErr)
		// A closed client is a crashed or exited server: drop it so the next call starts a fresh one.
		s.dropClient(client)
	default:
		err = fmt.Errorf("mcp tool %s/%s failed: %w", cfg.ID, toolName, callErr)
		if isTransportFailure(callErr) {
			// The process is gone (EOF, a closed pipe): forget the client so the next call starts a
			// fresh one instead of reusing a dead session.
			s.dropClient(client)
		}
	}
	s.setLastError(err.Error())
	return CallToolResult{}, err
}

// isTransportFailure reports an error that means the connection to the server died, rather than the
// server refusing the call: an EOF, a closed client, a closed pipe or a reset connection.
func isTransportFailure(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, ErrClosed) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	message := err.Error()
	return strings.Contains(message, "broken pipe") || strings.Contains(message, "connection reset") ||
		strings.Contains(message, "use of closed network connection")
}

func (s *server) touchLocked() {
	s.lastUsed = time.Now()
	if s.current == nil {
		return
	}
	s.armIdleTimerLocked()
}

// armIdleTimerLocked (re)starts the timer that stops an idle server. The timer callback takes the
// lock, so a call that arrives first wins.
func (s *server) armIdleTimerLocked() {
	timeout := s.cfg.idleTimeout()
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(timeout, s.stopIdle)
}

func (s *server) stopIdleTimerLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

// stopIdle closes a server that has not been used for its idle timeout. It is the only place a
// server is stopped for inactivity; Stop and Close stop explicitly. A server with a call in flight is
// in use: the timer is re-armed, and the call's end counts as its last use.
//
// The registry lock is taken before the server lock, and the release is put on the registry's chain in
// the same critical section that takes the client: a concurrent Close either joins that close or sees
// the server already stopped with a clean release, never the gap between them.
func (s *server) stopIdle() {
	if s.registry == nil {
		s.stopIdleUnregistered()
		return
	}
	s.registry.mu.Lock()
	s.mu.Lock()
	if s.registry.closed || s.current == nil {
		// Close already detached this server and put its release on the chain.
		s.idleTimer = nil
		s.mu.Unlock()
		s.registry.mu.Unlock()
		return
	}
	timeout := s.cfg.idleTimeout()
	elapsed := time.Since(s.lastUsed)
	if s.calls > 0 || elapsed < timeout {
		// A call is running, or one touched the server after the timer fired: re-arm.
		wait := timeout - elapsed
		if s.calls > 0 {
			wait = timeout
		}
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.idleTimer = time.AfterFunc(wait, s.stopIdle)
		s.mu.Unlock()
		s.registry.mu.Unlock()
		return
	}
	taken := s.takeLocked()
	retryPath := s.registry.catalogPath(s.key, taken.cfg)
	link := s.registry.linkLocked(s.scope, []release{taken})
	s.mu.Unlock()
	s.registry.mu.Unlock()
	_ = s.registry.claim(link)
	if retryPath != "" {
		s.registry.retryPendingRetirementsForPaths([]string{retryPath})
	}
	s.registry.publishStopped(s, "idle")
}

// stopIdleUnregistered is the idle stop of a server that has no registry (a lifecycle unit under
// test): there is no chain to join, so the client is closed directly.
func (s *server) stopIdleUnregistered() {
	s.mu.Lock()
	if s.current == nil {
		s.idleTimer = nil
		s.mu.Unlock()
		return
	}
	timeout := s.cfg.idleTimeout()
	elapsed := time.Since(s.lastUsed)
	if s.calls > 0 || elapsed < timeout {
		wait := timeout - elapsed
		if s.calls > 0 {
			wait = timeout
		}
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.idleTimer = time.AfterFunc(wait, s.stopIdle)
		s.mu.Unlock()
		return
	}
	taken := s.takeLocked()
	s.mu.Unlock()
	_ = taken.close()
}

// dropClient forgets failed, a client whose process exited or whose connection died, without
// reporting an idle stop. A client that is no longer current was already taken by whoever replaced it
// — a late failure of a call on a crashed client must not drop the server started after it. The client
// is put on the registry's chain in the same critical section that forgets it, so a concurrent Close
// joins its close instead of observing the server stopped before the release exists.
func (s *server) dropClient(failed session) {
	if s.registry == nil {
		s.mu.Lock()
		if s.current != failed {
			s.mu.Unlock()
			return
		}
		taken := s.takeLocked()
		s.mu.Unlock()
		_ = taken.close()
		return
	}
	s.registry.mu.Lock()
	if s.registry.closed {
		s.registry.mu.Unlock()
		return
	}
	s.mu.Lock()
	if s.current != failed {
		s.mu.Unlock()
		s.registry.mu.Unlock()
		return
	}
	taken := s.takeLocked()
	retryPath := s.registry.catalogPath(s.key, taken.cfg)
	link := s.registry.linkLocked(s.scope, []release{taken})
	s.mu.Unlock()
	s.registry.mu.Unlock()
	_ = s.registry.claim(link)
	if retryPath != "" {
		s.registry.retryPendingRetirementsForPaths([]string{retryPath})
	}
}

// detach forgets the server's client without closing it, returning it with its server-side sessions
// for the caller to close outside any lock. It does not wait for a start that is in flight: the start
// sees the removal and closes the client it could no longer attach, and the caller joins it through
// the release (or Close joins it directly). Pending already-published catalog persistence obligations
// remain eligible to flush cleanly during Close/StopWorkspace.
func (s *server) detach() release {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = true
	return s.takeLocked()
}

// detachDeleted detaches a server whose configuration entry was deleted (DeleteScope or removed
// during ReloadScope). Unlike Close/StopWorkspace, a deleted server must NOT recreate its deleted
// disk catalog file and any in-flight persistence obligation aborts with a truthful error.
func (s *server) detachDeleted() release {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = true
	s.deleted = true
	s.pendingPersist = nil
	s.pendingPersistInvalidated = false
	return s.takeLocked()
}

// stopRelease takes the running client for a stop that must stay ordered with the registry's release
// chain; the caller closes the returned release.
func (s *server) stopRelease() release {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takeLocked()
}

// stop closes the server, whatever its state, after closing the server-side sessions this runtime
// opened through it and joining a start that raced the stop.
func (s *server) stop() error {
	s.mu.Lock()
	taken := s.takeLocked()
	s.mu.Unlock()
	return taken.close()
}

// release is a client taken from its server to be closed outside every lock, with the server-side
// sessions it opened and the definition whose binding closes them. gen is the lifecycle generation the
// take displaced: a start that began in it is the one this release must join.
type release struct {
	server       *server
	client       session
	cfg          Config
	scope        string
	bound        []string
	boundUnknown bool
	gen          uint64
	refreshDone  chan struct{}
	inFlightDone []chan struct{}
}

// takeLocked takes the running client and the sessions it opened; the server is stopped from then on.
// The caller holds s.mu. The generation bump tells a start that finishes afterwards that its client no
// longer describes the entry, so it closes that client instead of installing it; the release keeps the
// old generation so it joins exactly the starts that raced it.
func (s *server) takeLocked() release {
	if s.unwatch != nil {
		s.unwatch()
		s.unwatch = nil
	}
	if s.lifecycleCancel != nil {
		s.lifecycleCancel()
		s.lifecycleCancel = nil
	}
	s.lifecycleCtx = nil
	var inFlightDone []chan struct{}
	if len(s.inFlightFetches) > 0 {
		inFlightDone = make([]chan struct{}, 0, len(s.inFlightFetches))
		for op := range s.inFlightFetches {
			inFlightDone = append(inFlightDone, op.done)
		}
	}
	taken := release{
		server:       s,
		client:       s.current,
		cfg:          s.cfg,
		scope:        s.scope,
		bound:        s.boundSessions,
		boundUnknown: s.boundUnknown || s.boundStarts != 0,
		gen:          s.gen,
		refreshDone:  s.refreshDone,
		inFlightDone: inFlightDone,
	}
	s.current = nil
	s.liveGeneration = 0
	s.liveCatalog = nil
	s.liveCatalogGen = 0
	s.liveCatalogValid = false
	s.liveCatalogInvalid = false
	s.pendingInvalidGen = 0
	s.notifySeq = 0
	s.nextFetchSeq = 0
	s.publishedFetchSeq = 0
	s.refreshInFlight = false
	s.refreshDone = nil
	s.activeFetch = nil
	s.inFlightFetches = nil
	s.broadcastFetchChangedLocked()
	s.sem = nil
	s.boundSessions = nil
	s.boundStarts = 0
	s.boundUnknown = false
	s.gen++
	s.catalogGen++
	s.stopIdleTimerLocked()
	return taken
}

func joinRefreshDone(ctx context.Context, refreshDone chan struct{}, inFlightDone []chan struct{}) error {
	if refreshDone != nil {
		select {
		case <-refreshDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, ch := range inFlightDone {
		if ch == nil {
			continue
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// close asks the server to close the sessions it opened, then closes the client. Every path that stops
// a client goes through it, so no server-side session outlives the client that opened it.
func (r release) close() error {
	return r.closeContext(context.Background())
}

// closeContext closes the server-side sessions the client opened and then the client itself, joining
// both outcomes: a stop tool that could not run and a transport that did not close are both cleanup
// the registry must not report as verified.
func (r release) closeContext(ctx context.Context) error {
	if r.server == nil {
		return nil // unchanged configuration; no client or start was displaced
	}
	// A start that raced this detach closes the client it could no longer attach; join it first so
	// this release is the last work on the server and its outcome is part of this close.
	joinErr := r.server.joinStarts(ctx, r.gen)
	if r.client == nil {
		refreshErr := joinRefreshDone(ctx, r.refreshDone, r.inFlightDone)
		persistErr := r.server.joinPersists(ctx, r.gen)
		return errors.Join(joinErr, refreshErr, persistErr)
	}
	// A bounded close must also interrupt a stdio write to a server that
	// stopped reading; limiting the response wait alone cannot unblock it.
	ctx, cancel := context.WithTimeout(ctx, closeSessionTimeout)
	defer cancel()
	stdio, isStdio := r.client.(*Client)
	if isStdio && ctx.Done() != nil {
		// Close the retired client's pipe at the deadline to unblock any stop-tool write.
		stop := context.AfterFunc(ctx, func() {
			_ = stdio.stdin.Close()
			stdio.cancel()
		})
		defer stop()
	}
	boundErr := closeBoundSessions(ctx, r.client, r.cfg, r.bound)
	if r.boundUnknown {
		boundErr = errors.Join(boundErr, fmt.Errorf("mcp server %q: bound-session creation could not be verified", r.cfg.ID))
	}
	if boundErr != nil {
		r.server.setLastError(boundErr.Error())
	}
	var closeErr error
	if isStdio {
		closeErr = stdio.close(ctx)
	} else {
		closeErr = r.client.Close()
	}
	refreshErr := joinRefreshDone(ctx, r.refreshDone, r.inFlightDone)
	persistErr := r.server.joinPersists(ctx, r.gen)
	return errors.Join(joinErr, boundErr, closeErr, refreshErr, persistErr)
}

// Record under the same lock as detach. A reply that could not be joined by
// detach (or never supplied an ID) must not be mistaken for a clean release.
func (s *server) recordBoundStartLocked(binding *SessionBinding, result CallToolResult, callErr error) {
	id := result.boundID
	if id == "" {
		id = sessionIDFromResult(result, binding.SessionIDField)
	}
	if callErr != nil || (!result.IsError && id == "") {
		s.boundUnknown = true
	}
	if id == "" {
		return
	}
	for _, existing := range s.boundSessions {
		if existing == id {
			return
		}
	}
	if len(s.boundSessions) >= maxBoundSessions {
		s.boundUnknown = true
		return
	}
	s.boundSessions = append(s.boundSessions, id)
}

// maxBoundSessions bounds retained IDs; overflow makes cleanup unverified.
const maxBoundSessions = 16

// closeBoundSessions asks the server to close the sessions it opened, with the binding that opened
// them. Each call is bounded; a stop call that fails, or a stop tool the include list does not expose,
// means a bound session may still be open, so it is returned as cleanup the caller cannot call
// verified. The stop tool is called only when the server's include list exposes it: the runtime calls
// no tool a run could not. A host write cannot configure a stop tool outside the list and such an
// entry cannot start, so this is a backstop; when it skips the stop, the returned error says which
// sessions were left open.
func closeBoundSessions(ctx context.Context, client session, cfg Config, ids []string) error {
	binding := cfg.Session
	if len(ids) == 0 {
		return nil
	}
	if binding == nil || binding.StopTool == "" {
		return fmt.Errorf("mcp server %q: no stop tool for %d bound session(s)", cfg.ID, len(ids))
	}
	if !cfg.included(binding.StopTool) {
		return fmt.Errorf("mcp server %q: session.stopTool %q is not in the include list; %d bound session(s) were left open", cfg.ID, binding.StopTool, len(ids))
	}
	errs := make([]error, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		stopCtx, cancel := context.WithTimeout(ctx, closeSessionTimeout)
		result, err := client.CallTool(stopCtx, binding.StopTool, map[string]any{binding.StopArgument: id})
		cancel()
		if err == nil && result.IsError {
			err = errors.New("stop tool reported failure")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("mcp server %q: closing bound session %q: %w", cfg.ID, id, err))
		}
	}
	return errors.Join(errs...)
}

// closeSessionTimeout bounds one stop call made while a server is being closed.
const closeSessionTimeout = 5 * time.Second

// sessionIDFromResult finds the server-side session id in a tool result: the structured content
// first, then the first JSON text content.
func sessionIDFromResult(result CallToolResult, field string) string {
	if field == "" {
		return ""
	}
	if value, ok := result.StructuredContent[field].(string); ok {
		return strings.TrimSpace(value)
	}
	for _, content := range result.Content {
		if content.Type != "text" || content.Text == "" {
			continue
		}
		var decoded map[string]any
		if json.Unmarshal([]byte(content.Text), &decoded) != nil {
			continue
		}
		if value, ok := decoded[field].(string); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (s *server) setLastError(value string) {
	s.mu.Lock()
	s.lastErr = value
	s.mu.Unlock()
}

func (s *server) clearLastError() {
	s.mu.Lock()
	if !s.liveCatalogInvalid &&
		!strings.HasPrefix(s.lastErr, catalogRefreshErrPrefix) &&
		!strings.HasPrefix(s.lastErr, catalogPersistErrPrefix) &&
		!strings.HasPrefix(s.lastErr, catalogBudgetErrPrefix) {
		s.lastErr = ""
	}
	s.mu.Unlock()
}

// recentlyFailed reports a start that failed within the backoff window, so an automatic discovery does
// not retry it on every run while an explicit call still does.
func (s *server) recentlyFailed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastStartFailed && time.Since(s.lastStartAttempt) < startRetryBackoff
}

// startRetryBackoff is how long an automatic catalog discovery waits before trying a server whose start
// failed.
const startRetryBackoff = 2 * time.Minute

// lastError returns the most recent failure, "" when the last operation succeeded.
func (s *server) lastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// missingBinary reports the command a stdio server would need, "" when it resolves.
func (s *server) missingBinary() string {
	cfg, _ := s.config()
	if cfg.transport() != TransportStdio {
		return ""
	}
	if _, err := exec.LookPath(cfg.Command); err != nil {
		return cfg.Command
	}
	return ""
}

// configRequirements lists what a server needs before it can start, without starting it.
func (s *server) configRequirements() ConfigRequirements {
	cfg, scope := s.config()
	requirements := ConfigRequirements{}
	if scope == ScopeProject {
		requirements.NeedsTrust = true
	}
	for _, name := range cfg.MissingEnv() {
		requirements.MissingEnv = append(requirements.MissingEnv, name)
	}
	if binary := s.missingBinary(); binary != "" {
		requirements.MissingBinary = binary
	}
	sort.Strings(requirements.MissingEnv)
	return requirements
}
