package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// ErrConfigConflict reports an optimistic CAS mismatch when saving mcp.json.
var ErrConfigConflict = errors.New("mcp config file changed concurrently")

// ErrSaveUnpublished certifies this attempt did not publish its target bytes.
var ErrSaveUnpublished = safefs.ErrSaveUnpublished

// ErrScopeUnavailable reports that the registry has no global configuration layer (no global config
// path was resolvable when it was created). Such a registry never loaded a global server, so it runs
// none, and a global reload has nothing to apply to it.
var ErrScopeUnavailable = errors.New("global mcp config path is unavailable")

// ErrRegistryClosed reports an operation that would publish a configuration or start a server after
// Close. Close is terminal: everything the registry ran is stopped, and nothing may start again.
var ErrRegistryClosed = errors.New("mcp registry is closed")

// ErrAgentToolDenied reports that an agent-facing MCP tool call was refused at the execution
// boundary because its live server binding, generation, exposure, or effective permission no longer
// satisfies the caller's authority.
var ErrAgentToolDenied = errors.New("mcp agent tool execution denied")

// AgentToolDeniedError carries the live permission and refusal reason for a denied agent MCP call.
type AgentToolDeniedError struct {
	Permission string
	Reason     string
}

func (e *AgentToolDeniedError) Error() string {
	if e == nil || strings.TrimSpace(e.Reason) == "" {
		return ErrAgentToolDenied.Error()
	}
	return e.Reason
}

func (e *AgentToolDeniedError) Is(target error) bool {
	return target == ErrAgentToolDenied
}

// AgentCallRequest carries the live binding assertions and caller authority predicate evaluated at
// the MCP execution boundary before invoking the underlying server client.
type AgentCallRequest struct {
	Workspace             string
	AgentToolName         string
	ServerID              string
	ToolName              string
	SessionID             string
	Args                  map[string]any
	ExpectedScope         string
	ExpectedBindingSerial uint64
	// A client tool may not displace an enabled server or alias in the engine.
	PreferredRegistry  *Registry `json:"-"`
	ExpectedInstance   uint64
	ExpectedGen        uint64
	ExpectedCatalogGen uint64
	VerifyCatalogFresh bool
	AllowTool          func(AgentTool) error
}

// maxReleaseFailures bounds the release failures a registry remembers. Every one of them keeps the
// cleanup unverified, so they are never forgotten before Close; past the bound a marker error says
// that more were dropped instead of letting an unbounded list grow.
const maxReleaseFailures = 64

var errReleaseFailuresOverflow = errors.New("mcp registry: additional release failures were not retained")

const (
	MaxServers     = 64
	MaxConfigBytes = 1 << 20
	// MaxCatalogBytes bounds one persisted tool catalog.
	MaxCatalogBytes = 1 << 20
	// maxTrackedServers bounds the per-workspace lifecycle table; over it, stopped servers are
	// forgotten oldest-first.
	maxTrackedServers = MaxServers * 4
)

var serverIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type ConfigFile struct {
	Servers map[string]Config `json:"servers"`
}

type AgentTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema"`
	ServerID    string         `json:"serverId"`
	ToolName    string         `json:"toolName"`
	ReadOnly    bool           `json:"readOnly"`
	// Permission is the effective permission (read, write or exec) the tool is exposed with;
	// PermissionSource says whether the server annotation or a user override decided it.
	Permission       string `json:"permission"`
	PermissionSource string `json:"permissionSource,omitempty"`
	Scope            string `json:"scope,omitempty"`
	// ToolSource is "live" when the server answered this listing and "cache" when the tool list comes
	// from the catalog a previous start recorded.
	ToolSource string `json:"toolSource,omitempty"`
	// ServerInstanceID, ServerGen, and CatalogGen identify the process-local server lifecycle entry,
	// generation, and validated live catalog revision that produced this AgentTool snapshot.
	// BindingSerial changes on a spawn configuration or scope change, not on
	// idle restarts or permission edits. It is meaningful only within its owner.
	BindingSerial    uint64 `json:"-"`
	FromClient       bool   `json:"-"`
	ServerInstanceID uint64 `json:"-"`
	ServerGen        uint64 `json:"-"`
	CatalogGen       uint64 `json:"-"`
}

// ConfigRequirements is what a server needs before it can start, computed from configuration and
// the environment without starting it.
type ConfigRequirements struct {
	// MissingEnv names environment variables a "{env:NAME}" reference points at that are unset.
	MissingEnv []string `json:"missingEnv,omitempty"`
	// MissingBinary is the command a stdio server needs that does not resolve on PATH.
	MissingBinary string `json:"missingBinary,omitempty"`
	// NeedsTrust reports that the entry comes from the project file, so the workspace must be trusted.
	NeedsTrust bool `json:"needsTrust,omitempty"`
	// MissingEndpoint is the Unix socket a streamable-http server points at that does not exist.
	MissingEndpoint string `json:"missingEndpoint,omitempty"`
}

// Empty reports whether nothing is missing.
func (r ConfigRequirements) Empty() bool {
	return len(r.MissingEnv) == 0 && r.MissingBinary == "" && r.MissingEndpoint == "" && !r.NeedsTrust
}

// ServerState is one configured server as the registry sees it, without starting anything.
type ServerState struct {
	ID             string             `json:"id"`
	Name           string             `json:"name,omitempty"`
	Transport      Transport          `json:"transport"`
	Scope          string             `json:"scope,omitempty"`
	Enabled        bool               `json:"enabled"`
	Running        bool               `json:"running"`
	BlockedByTrust bool               `json:"blockedByTrust,omitempty"`
	Tools          int                `json:"tools"`
	LastError      string             `json:"lastError,omitempty"`
	Requirements   ConfigRequirements `json:"configRequirements"`
}

const (
	ScopeGlobal    = "global"
	ScopeProject   = "project"
	ScopeEffective = "effective"
)

type cfgLifeKey struct {
	scope string
	id    string
}

type cfgLifeEntry struct {
	life        uint64
	projRev     uint64
	fingerprint string
}

type bindingEntry struct {
	scope      string
	life       uint64
	bindSerial uint64
}

type Registry struct {
	workspace         string
	globalConfigPath  string
	projectConfigPath string

	trustMu      sync.RWMutex
	trust        func() bool
	trustObsNext atomic.Uint64

	// onStop is told when the registry stops a server on its own (idle timeout or a crash), so the
	// host can publish the event. It is called without the registry lock held.
	onStop func(serverID, workspace, reason string)

	managed  atomic.Pointer[CatalogParticipantSet]
	liveOnly atomic.Bool
	stateMu  sync.RWMutex
	// stateDir is where tool catalogs are persisted; empty keeps them in memory only.
	stateDir       string
	stateDirFrozen bool
	// frozenStateDir mirrors stateDir atomically once stateDirFrozen becomes true so hot publish
	// and commit paths read the immutable state directory without blocking on stateMu.
	frozenStateDir atomic.Pointer[string]

	// catalogDiskMu serializes every catalog file commit (Rename/Remove), read (loadCatalog),
	// rerecord (rerecordCatalogs), retirement settlement, and deletion (forgetCatalogsFor) across
	// all server instances in this registry.
	//
	// Acyclic global lock order:
	//   s.catalogSaveMu -> r.mu -> s.mu -> r.catalogDiskMu -> r.stateMu
	//   r.catalogAuthMu is a strict leaf (zero outgoing lock edges, zero I/O, zero callbacks).
	//   r.trustMu is a strict leaf; sampleProjectTrust() is always called outside r.mu.
	catalogDiskMu sync.Mutex

	mu                sync.Mutex
	globalConfigs     map[string]Config
	projectConfigs    map[string]Config
	servers           map[string]*server
	nextInstanceID    uint64
	liveEpoch         uint64
	trustObsSeq       uint64
	trustObsVal       bool
	nextCfgLife       uint64
	cfgLife           map[cfgLifeKey]cfgLifeEntry
	nextBindSerial    uint64
	effectiveBindings map[string]bindingEntry

	// catalogRev assigns globally comparable monotonic catalog revisions across all server
	// instances and lifecycles within this Registry.
	catalogRev atomic.Uint64

	// catalogAuthMu is a STRICT LEAF mutex guarding per-physical-path persistence authority,
	// pending retirement obligations, bounded writer slots, and slot diagnostics. It MUST NEVER
	// acquire any other lock, perform filesystem/network I/O, or invoke callbacks.
	catalogAuthMu           sync.Mutex
	catalogRecs             map[string]*catalogRecord
	unverifiedScopeFallback map[string]bool
	catalogHealthErr        string
	managedHealthErr        string
	managedErrSeq           uint64
	managedChecked          [4]uint64
	managedOps              sync.WaitGroup
	maxCatalogSlots         int

	// closed is set by Close: no server may be created, started or reconfigured afterwards, and
	// closeDone closes once Close has joined every release it took and every one it inherited.
	closed      bool
	closeDone   chan struct{}
	closeResult CleanupResult
	// chain is the tail of the release chain: clients detached from the lifecycle table, closed
	// outside every lock. A later reload claims it before it reports, and Close claims it, so a
	// detached client never outlives the operation that detached it or the shutdown that joined it.
	chain *releaseLink
	// failures are the release failures this registry has seen. They are never dropped before Close:
	// a close that did not finish keeps the cleanup unverified. Each failure is attributed to the
	// detached server instance/generation (and command when available) so unrelated reloads in the
	// same scope are not poisoned while Close remains authoritative across the entire registry.
	failures             []releaseFailure
	failuresOverflow     bool
	unattributedOverflow bool
}

// releaseTarget identifies one detached server lifecycle instance and generation.
type releaseTarget struct {
	server *server
	gen    uint64
	scope  string
}

// releaseFailure is one detached release that did not close cleanly, attributed to the detached
// server instance/generation and originating command/scope when available.
type releaseFailure struct {
	commandID      string
	opScope        string
	effectiveScope string
	server         *server
	serverID       string
	gen            uint64
	link           *releaseLink
	err            error
}

// releaseOutcome pairs one detached release target with the non-nil close error it produced.
// Stored on the releaseLink that performed the close so any reload bound to that link consumes
// the authoritative outcome directly, independent of the bounded diagnostic failure history.
type releaseOutcome struct {
	target releaseTarget
	err    error
}

// releaseLink is one operation's detached clients: the work a reload, stop or Close must finish
// before it can report, and the node a later operation joins. Exactly one claimer closes it.
type releaseLink struct {
	prev      *releaseLink
	scope     string
	commandID string
	rels      []release
	targets   []releaseTarget
	done      chan struct{}
	once      sync.Once
	err       error
	outcomes  []releaseOutcome
	// Published before done by the first claimer, even if the original caller never finishes.
	publishCatalogFailure func()
}

// completed reports whether the link's releases were closed.
func (l *releaseLink) completed() bool {
	if l == nil {
		return true
	}
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

func NewRegistry(workspace, configPath string) (*Registry, error) {
	return NewLayeredRegistry(workspace, "", configPath)
}

func NewLayeredRegistry(workspace, globalConfigPath, projectConfigPath string) (*Registry, error) {
	if strings.TrimSpace(workspace) == "" {
		return nil, errors.New("mcp registry workspace is required")
	}
	root, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	if projectConfigPath == "" {
		projectConfigPath = filepath.Join(root, ".lumencortex", "mcp.json")
	}
	projectConfigPath, err = filepath.Abs(projectConfigPath)
	if err != nil {
		return nil, err
	}
	if globalConfigPath != "" {
		globalConfigPath, err = filepath.Abs(globalConfigPath)
		if err != nil {
			return nil, err
		}
	}
	r, err := newRegistry(root, globalConfigPath, projectConfigPath)
	if err != nil {
		return nil, err
	}
	if globalConfigPath != "" {
		r.globalConfigs, err = loadConfigFile(globalConfigPath)
		if err != nil {
			return nil, err
		}
	}
	r.projectConfigs, err = loadConfigFile(projectConfigPath)
	if err != nil {
		return nil, err
	}
	r.initConfigLifetimesLocked()
	return r, nil
}

func newRegistry(root, globalConfigPath, projectConfigPath string) (*Registry, error) {
	// The live API has one decimal generation, not a separate daemon ID.
	// Start a fresh sequence even when reopening the same workspace and DB.
	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	r := &Registry{
		workspace:               root,
		liveEpoch:               binary.BigEndian.Uint64(seed[:]) >> 1,
		globalConfigPath:        globalConfigPath,
		projectConfigPath:       projectConfigPath,
		globalConfigs:           make(map[string]Config),
		projectConfigs:          make(map[string]Config),
		servers:                 make(map[string]*server),
		cfgLife:                 make(map[cfgLifeKey]cfgLifeEntry),
		effectiveBindings:       make(map[string]bindingEntry),
		catalogRecs:             make(map[string]*catalogRecord),
		unverifiedScopeFallback: make(map[string]bool),
	}
	return r, nil
}

func (r *Registry) initConfigLifetimesLocked() {
	for _, scope := range []string{ScopeGlobal, ScopeProject} {
		configs := r.projectConfigs
		if scope == ScopeGlobal {
			configs = r.globalConfigs
		}
		if len(configs) == 0 {
			continue
		}
		ids := make([]string, 0, len(configs))
		for id := range configs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			cfg := configs[id]
			r.cfgLife[cfgLifeKey{scope: scope, id: id}] = cfgLifeEntry{
				life:        r.nextCfgLifeTokenLocked(),
				projRev:     1,
				fingerprint: catalogFingerprint(cfg, scope),
			}
		}
	}
}

// SetStateDir makes tool catalogs survive a restart: a run can offer a server's tools without
// starting it, from the list a previous start recorded. An empty directory keeps them in memory.
// Once managed catalog I/O has started against a non-empty stateDir, late retargeting is refused
// so active writers and pending retirement obligations cannot be redirected or orphaned.
func (r *Registry) SetStateDir(dir string) {
	clean := ""
	if strings.TrimSpace(dir) != "" {
		clean = filepath.Clean(dir)
	}
	// An unqualified or interrupted v2 installation must not silently use the
	// legacy two-component namespace. Live discovery is still available.
	var why string
	if clean != "" {
		if blocked, reason := legacyCatalogBlocked(clean); blocked {
			clean = ""
			why = reason
		}
	}
	r.mu.Lock()
	r.catalogDiskMu.Lock()
	r.stateMu.Lock()
	rejected := r.stateDirFrozen && r.stateDir != clean
	if !rejected {
		r.stateDir = clean
	}
	r.stateMu.Unlock()
	r.catalogDiskMu.Unlock()
	r.mu.Unlock()
	if why != "" {
		r.liveOnly.Store(true)
		r.catalogAuthMu.Lock()
		r.catalogHealthErr = fmt.Sprintf("%s managed cold persistence unavailable: %s", catalogPersistErrPrefix, why)
		r.catalogAuthMu.Unlock()
	}
	if rejected {
		r.catalogAuthMu.Lock()
		r.catalogHealthErr = fmt.Sprintf("%s stateDir cannot be retargeted after managed catalog use", catalogPersistErrPrefix)
		r.catalogAuthMu.Unlock()
	}
}

// SetStopHook installs the callback that reports a server the registry stopped by itself.
func (r *Registry) SetStopHook(hook func(serverID, workspace, reason string)) {
	r.mu.Lock()
	r.onStop = hook
	r.mu.Unlock()
}

func (r *Registry) publishStopped(s *server, reason string) {
	r.mu.Lock()
	hook := r.onStop
	r.mu.Unlock()
	if hook != nil {
		cfg, _ := s.config()
		hook(cfg.ID, s.workspace, reason)
	}
}

// SetProjectTrust installs the check that reports whether the workspace whose project file this
// registry reads is trusted (ADR-0013). It runs on every operation that can start a process or
// expose a tool, so withdrawing trust takes effect for a running server without reopening the
// registry. A registry without a check treats its project configuration as untrusted.
func (r *Registry) SetProjectTrust(check func() bool) {
	r.trustMu.Lock()
	r.trust = check
	r.trustMu.Unlock()
}

func (r *Registry) projectTrusted() bool {
	r.trustMu.RLock()
	check := r.trust
	r.trustMu.RUnlock()
	return check != nil && check()
}

// sampleProjectTrust evaluates the dynamic project-trust callback strictly OUTSIDE r.mu and pairs
// the observation with a monotonic sequence number so concurrent observers under r.mu apply trust
// transitions monotonically without regressing to an earlier sample.
func (r *Registry) sampleProjectTrust() (uint64, bool) {
	seq := r.trustObsNext.Add(1)
	return seq, r.projectTrusted()
}

// acceptTrustObservationLocked applies a trust sample taken outside r.mu monotonically.
// Caller holds r.mu.
func (r *Registry) acceptTrustObservationLocked(seq uint64, trusted bool) bool {
	if seq >= r.trustObsSeq {
		r.trustObsSeq = seq
		r.trustObsVal = trusted
		return trusted
	}
	return r.trustObsVal
}

func (r *Registry) Configs() []Config {
	configs, _ := r.ConfigsScope(ScopeEffective)
	return configs
}

// effectiveConfigsLocked lists the configurations that can be started, with their scope. While the
// project is untrusted its file is ignored entirely: a project entry that shadows a global id is
// replaced by the global entry, and a project-only entry is listed as blocked so the reason is
// visible instead of the server silently disappearing.
func (r *Registry) effectiveConfigsLocked(trusted bool) []Config {
	out := make([]Config, 0, len(r.globalConfigs)+len(r.projectConfigs))
	for id, cfg := range r.globalConfigs {
		if _, shadowed := r.projectConfigs[id]; shadowed && trusted {
			continue
		}
		out = append(out, listingConfig(cfg, ScopeGlobal, false))
	}
	for id, cfg := range r.projectConfigs {
		if _, shadowed := r.globalConfigs[id]; shadowed && !trusted {
			continue
		}
		out = append(out, listingConfig(cfg, ScopeProject, !trusted))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (r *Registry) ConfigsScope(scope string) ([]Config, error) {
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	var configs []Config
	switch scope {
	case ScopeGlobal:
		configs = listingConfigs(r.globalConfigs, ScopeGlobal, false)
	case ScopeProject:
		configs = listingConfigs(r.projectConfigs, ScopeProject, !effTrusted)
	case ScopeEffective, "":
		configs = r.effectiveConfigsLocked(effTrusted)
	default:
		return nil, errors.New("unknown mcp config scope")
	}
	// Client literals are private to the binding, not a host configuration export.
	for i, cfg := range configs {
		if cfg.clientOwned {
			configs[i].Env, configs[i].Headers, configs[i].Args, configs[i].URL = nil, nil, nil, ""
		}
	}
	return configs, nil
}

func (r *Registry) Upsert(cfg Config) error {
	return r.UpsertScope(ScopeProject, cfg)
}

func (r *Registry) UpsertScope(scope string, cfg Config) error {
	cfg.ID = strings.TrimSpace(cfg.ID)
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.Command = strings.TrimSpace(cfg.Command)
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Workspace = ""
	cfg.Scope = ""
	cfg.BlockedByTrust = false
	if !serverIDPattern.MatchString(cfg.ID) {
		return errors.New("mcp server id must match [A-Za-z0-9._-] and be at most 64 characters")
	}
	if cfg.ProtocolMode == "" {
		cfg.ProtocolMode = ModeLegacy
	}
	if cfg.ProtocolMode != ModeLegacy && cfg.ProtocolMode != ModeModern {
		return errors.New("unsupported mcp protocol mode")
	}
	if err := ValidateConfig(cfg); err != nil {
		return err
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrRegistryClosed
	}
	_, path, err := r.scopeLocked(scope)
	r.mu.Unlock()
	if err != nil {
		return err
	}

	// Opus F05: take the shared advisory file lock OUTSIDE r.mu, read fresh disk state, apply
	// only this server's delta, and write atomically via CreateTemp+Sync+Rename so concurrent
	// CLI/Embedded writers and Daemon SaveConfigFileCAS never suffer lost updates or deadlocks.
	var diskConfigs map[string]Config
	if path != "" {
		diskConfigs, err = mutateScoped(scope, path, func(disk map[string]Config) error {
			if _, exists := disk[cfg.ID]; !exists && len(disk) >= MaxServers {
				return errors.New("mcp server configuration limit exceeded")
			}
			disk[cfg.ID] = cfg
			return nil
		})
		if err != nil {
			return err
		}
	}

	managedErr := r.managedTrigger(context.Background())
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrRegistryClosed
	}
	target, _, err := r.scopeLocked(scope)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	var next map[string]Config
	if diskConfigs != nil {
		next = maps.Clone(diskConfigs)
	} else {
		if _, exists := target[cfg.ID]; !exists && len(target) >= MaxServers {
			r.mu.Unlock()
			return errors.New("mcp server configuration limit exceeded")
		}
		next = maps.Clone(target)
		next[cfg.ID] = cfg
	}
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	// Update Registry configuration lifetimes, effective bindings, and tracked servers BEFORE
	// reconciling disk catalogs under catalogDiskMu so any in-flight writer is fenced atomically
	// at its commit gate before rerecord/forget runs.
	stopped, catErr := r.applyScopeImageLocked(scope, next, effTrusted)
	catErr = errors.Join(catErr, managedErr)
	link := r.linkLocked(scope, stopped)
	r.mu.Unlock()
	// A process the old entry started is closed outside the registry lock, after the sessions it opened:
	// waiting for a server to exit must not block every other registry operation. The close's outcome
	// is reported, not discarded, so a failed release keeps the cleanup unverified.
	claimErr := r.claim(link)
	return errors.Join(claimErr, catErr)
}

func (r *Registry) Delete(id string) error {
	return r.DeleteScope(ScopeProject, id)
}

func (r *Registry) DeleteScope(scope, id string) error {
	id = strings.TrimSpace(id)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrRegistryClosed
	}
	_, path, err := r.scopeLocked(scope)
	r.mu.Unlock()
	if err != nil {
		return err
	}

	var diskConfigs map[string]Config
	if path != "" {
		diskConfigs, err = mutateScoped(scope, path, func(disk map[string]Config) error {
			delete(disk, id)
			return nil
		})
		if err != nil {
			return err
		}
	}

	managedErr := r.managedTrigger(context.Background())
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrRegistryClosed
	}
	target, _, err := r.scopeLocked(scope)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	var next map[string]Config
	if diskConfigs != nil {
		next = maps.Clone(diskConfigs)
	} else {
		next = maps.Clone(target)
		delete(next, id)
	}
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	// Remove only the catalogs fingerprinted for deleted entries so a shadowed server in the
	// other scope keeps its own catalog intact (MCP-002).
	stopped, catErr := r.applyScopeImageLocked(scope, next, effTrusted)
	catErr = errors.Join(catErr, managedErr)
	link := r.linkLocked(scope, stopped)
	r.mu.Unlock()
	claimErr := r.claim(link)
	return errors.Join(claimErr, catErr)
}

// PrepareReloadScope publishes the in-memory configs of scope after an external single-writer CAS
// save (HP-P2 C7 daemon coordinator) and detaches the servers the new document removed or changed.
// It returns the finish that closes those detached clients exactly once, outside every registry lock,
// so the caller can keep its own coordination lock out of the resource close. Until finish returns the
// release is part of this registry's chain, which Close and every later reload join. Its error
// includes both external release and advisory catalog failures. Receipt owners must instead
// consume PrepareReloadScopeResult. ErrScopeUnavailable and ErrRegistryClosed have no finish.
func (r *Registry) PrepareReloadScope(scope string, configs map[string]Config) (func() error, error) {
	return r.PrepareReloadScopeForCommand("", scope, configs)
}

// PrepareReloadScopeForCommand preserves the aggregate error API for callers that do not own
// durable cleanup receipts, while attributing real releases to their command and generation.
func (r *Registry) PrepareReloadScopeForCommand(commandID, scope string, configs map[string]Config) (func() error, error) {
	finish, err := r.PrepareReloadScopeObservedForCommand(commandID, scope, configs, nil)
	if err != nil {
		return nil, err
	}
	return func() error { return finish().Err() }, nil
}

// CleanupResult separates external release proof from advisory catalog I/O, at the source of
// both outcomes. Never infer release success by filtering an aggregate error: both can fail.
type CleanupResult struct {
	ReleaseErr error
	CatalogErr error
	combined   error
}

func cleanupResult(releaseErr, catalogErr error) CleanupResult {
	return CleanupResult{ReleaseErr: releaseErr, CatalogErr: catalogErr, combined: errors.Join(releaseErr, catalogErr)}
}

// Err returns the full operation error, including cache diagnostics, for legacy callers.
func (res CleanupResult) Err() error { return res.combined }

// PrepareReloadScopeResult has the same cutover and finish ordering as PrepareReloadScope;
// only the result delivered after all detached clients join is separated by responsibility.
func (r *Registry) PrepareReloadScopeResult(scope string, configs map[string]Config) (func() CleanupResult, error) {
	return r.PrepareReloadScopeObserved(scope, configs, nil)
}

// PrepareReloadScopeObserved binds advisory error publication to this operation's release link.
// observe must be a bounded, non-reentrant notification. It runs outside registry locks and only
// once, before the link is done, even when shutdown or a subsequent operation claims it first.
func (r *Registry) PrepareReloadScopeObserved(scope string, configs map[string]Config, observe func(error)) (func() CleanupResult, error) {
	return r.PrepareReloadScopeObservedForCommand("", scope, configs, observe)
}

// PrepareReloadScopeObservedForCommand keeps the Catalog observer on the joinable release link;
// only external cleanup outcomes enter the command/instance/generation settlement below.
func (r *Registry) PrepareReloadScopeObservedForCommand(commandID, scope string, configs map[string]Config, observe func(error)) (func() CleanupResult, error) {
	// Sample dynamic project trust strictly OUTSIDE r.mu.
	managedErr := r.managedTrigger(context.Background())
	trustSeq, trusted := r.sampleProjectTrust()

	// A scope this registry never had a layer for has nothing to apply, so it stays nil-equivalent even
	// after Close; any other scope refuses a reload that raced shutdown.
	r.mu.Lock()
	_, _, err := r.scopeLocked(scope)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	if r.closed {
		r.mu.Unlock()
		return nil, ErrRegistryClosed
	}
	next := make(map[string]Config, len(configs))
	for id, cfg := range configs {
		cfg.ID = id
		cfg.Workspace = ""
		cfg.Scope = ""
		cfg.BlockedByTrust = false
		next[id] = cfg
	}
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	stopped, catErr := r.applyScopeImageLocked(scope, next, effTrusted)
	catErr = errors.Join(catErr, managedErr)
	targets := make([]releaseTarget, 0, len(stopped))
	detachedServers := make(map[*server]bool, len(stopped))
	for _, rel := range stopped {
		if rel.server == nil {
			continue
		}
		targets = append(targets, releaseTarget{
			server: rel.server,
			gen:    rel.gen,
			scope:  rel.scope,
		})
		detachedServers[rel.server] = true
	}
	var inherited []*releaseLink
	for prev := r.chain; prev != nil; prev = prev.prev {
		if prev.completed() {
			continue
		}
		if commandID != "" && prev.commandID == commandID && prev.scope == scope {
			inherited = append(inherited, prev)
			continue
		}
		if prev.commandID != "" || len(detachedServers) == 0 {
			continue
		}
		matched := false
		for _, pt := range prev.targets {
			if detachedServers[pt.server] {
				targets = append(targets, pt)
				matched = true
			}
		}
		if matched {
			inherited = append(inherited, prev)
		}
	}
	link := r.linkLockedWithCommand(commandID, scope, stopped)
	if catErr != nil && observe != nil {
		link.publishCatalogFailure = func() { observe(catErr) }
	}
	r.mu.Unlock()

	var (
		once   sync.Once
		result CleanupResult
	)
	finish := func() CleanupResult {
		once.Do(func() {
			// Claiming the chain closes this reload's clients and every earlier detached one, so a
			// caller that never reached its own finish cannot leave cleanup unresolved. Claiming each
			// explicitly inherited link guarantees its authoritative outcomes are settled before
			// failuresForReload consumes them, independent of the bounded diagnostic failure history.
			r.claimChain(link)
			for _, prev := range inherited {
				_ = r.claim(prev)
			}
			result = cleanupResult(errors.Join(r.failuresForReload(link, inherited, commandID, scope, targets)...), catErr)
		})
		return result
	}
	return finish, nil
}

// ReloadScope replaces the in-memory configs for scope ("global" or "project") after an external
// single-writer CAS save (HP-P2 C7 daemon coordinator), stopping removed or changed servers cleanly
// outside the registry lock. A nil error means this scope's detached cleanup completed: the reload
// joins every release it detached and every earlier one still outstanding in this registry.
func (r *Registry) ReloadScope(scope string, configs map[string]Config) error {
	finish, err := r.PrepareReloadScope(scope, configs)
	if err != nil {
		return err
	}
	return finish()
}

func (r *Registry) scopeLocked(scope string) (map[string]Config, string, error) {
	switch scope {
	case ScopeGlobal:
		if r.globalConfigPath == "" {
			return nil, "", ErrScopeUnavailable
		}
		return r.globalConfigs, r.globalConfigPath, nil
	case ScopeProject, "":
		return r.projectConfigs, r.projectConfigPath, nil
	default:
		return nil, "", errors.New("mcp config scope must be global or project")
	}
}

func (r *Registry) nextCfgLifeTokenLocked() uint64 {
	r.nextCfgLife++
	return r.nextCfgLife
}

func (r *Registry) nextBindSerialLocked() uint64 {
	r.nextBindSerial++
	return r.nextBindSerial
}

// configEntryLocked returns the current configuration and Registry-owned lifetime entry for
// (scope, id). Caller holds r.mu.
func (r *Registry) configEntryLocked(scope, id string) (Config, cfgLifeEntry, bool) {
	normScope := normalizeCatalogScope(scope)
	var cfg Config
	var ok bool
	if normScope == ScopeGlobal {
		cfg, ok = r.globalConfigs[id]
	} else {
		cfg, ok = r.projectConfigs[id]
	}
	if !ok {
		return Config{}, cfgLifeEntry{}, false
	}
	if r.cfgLife == nil {
		r.cfgLife = make(map[cfgLifeKey]cfgLifeEntry)
	}
	key := cfgLifeKey{scope: normScope, id: id}
	entry, has := r.cfgLife[key]
	if !has {
		entry = cfgLifeEntry{
			life:        r.nextCfgLifeTokenLocked(),
			projRev:     1,
			fingerprint: catalogFingerprint(cfg, normScope),
		}
		r.cfgLife[key] = entry
	}
	return cfg, entry, true
}

// observeBindingLocked resolves the effective configuration for id under effTrusted and rotates
// r.effectiveBindings[id].bindSerial whenever the effective (scope, life) pair changes (catching
// trust flips and global->project->global transitions while leaving shadowed edits undisturbed).
// Caller holds r.mu.
func (r *Registry) observeBindingLocked(id string, effTrusted bool) (cfg Config, scope string, entry cfgLifeEntry, bind bindingEntry, ok bool) {
	cfg, scope, ok = r.resolveLocked(id, effTrusted)
	if !ok {
		delete(r.effectiveBindings, id)
		return Config{}, "", cfgLifeEntry{}, bindingEntry{}, false
	}
	normScope := normalizeCatalogScope(scope)
	_, entry, _ = r.configEntryLocked(normScope, id)
	if r.effectiveBindings == nil {
		r.effectiveBindings = make(map[string]bindingEntry)
	}
	cur, has := r.effectiveBindings[id]
	if !has || cur.scope != normScope || cur.life != entry.life {
		cur = bindingEntry{
			scope:      normScope,
			life:       entry.life,
			bindSerial: r.nextBindSerialLocked(),
		}
		r.effectiveBindings[id] = cur
	}
	return cfg, normScope, entry, cur, true
}

// advanceConfigLifeLocked updates the Registry-owned lifetime token and exposure projection rev
// for (scope, id) across create, delete, recreate, spawn edit, and exposure-only edit.
// Caller holds r.mu.
func (r *Registry) advanceConfigLifeLocked(scope, id string, prev, next Config, hadPrev, hasNext bool) (prevLife uint64, lifeChanged bool) {
	normScope := normalizeCatalogScope(scope)
	key := cfgLifeKey{scope: normScope, id: id}
	if r.cfgLife == nil {
		r.cfgLife = make(map[cfgLifeKey]cfgLifeEntry)
	}
	oldEntry, hasOld := r.cfgLife[key]
	prevLife = oldEntry.life
	if !hasNext {
		delete(r.cfgLife, key)
		return prevLife, hadPrev
	}
	newFP := catalogFingerprint(next, normScope)
	if !hadPrev {
		r.cfgLife[key] = cfgLifeEntry{
			life:        r.nextCfgLifeTokenLocked(),
			projRev:     1,
			fingerprint: newFP,
		}
		return prevLife, true
	}
	if !sameSpawnConfig(prev, next) {
		r.cfgLife[key] = cfgLifeEntry{
			life:        r.nextCfgLifeTokenLocked(),
			projRev:     1,
			fingerprint: newFP,
		}
		return prevLife, true
	}
	if !hasOld {
		r.cfgLife[key] = cfgLifeEntry{
			life:        r.nextCfgLifeTokenLocked(),
			projRev:     1,
			fingerprint: newFP,
		}
		return prevLife, false
	}
	if oldEntry.fingerprint != newFP {
		oldEntry.projRev++
		oldEntry.fingerprint = newFP
		r.cfgLife[key] = oldEntry
	}
	return prevLife, false
}

// applyScopeImageLocked atomically publishes a full scope configuration image under r.mu:
// advances Registry-owned configuration lifetimes (cfgLife) and effective bindings
// (effectiveBindings), detaches or reconfigures tracked servers, and reconciles/forgets recorded
// disk catalogs under r.catalogDiskMu without mutating HP2 release failures.
// Caller holds r.mu.
func (r *Registry) applyScopeImageLocked(scope string, nextConfigs map[string]Config, effTrusted bool) ([]release, error) {
	normScope := normalizeCatalogScope(scope)
	var prevConfigs map[string]Config
	if normScope == ScopeGlobal {
		prevConfigs = maps.Clone(r.globalConfigs)
		r.globalConfigs = nextConfigs
	} else {
		prevConfigs = maps.Clone(r.projectConfigs)
		r.projectConfigs = nextConfigs
	}
	changedSet := make(map[string]struct{}, len(prevConfigs)+len(nextConfigs))
	for id := range prevConfigs {
		changedSet[id] = struct{}{}
	}
	for id := range nextConfigs {
		changedSet[id] = struct{}{}
	}
	changedIDs := make([]string, 0, len(changedSet))
	for id := range changedSet {
		changedIDs = append(changedIDs, id)
	}
	sort.Strings(changedIDs)

	prevLifeByID := make(map[string]uint64, len(changedIDs))
	lifeChangedByID := make(map[string]bool, len(changedIDs))
	for _, id := range changedIDs {
		prevCfg, hadPrev := prevConfigs[id]
		nextCfg, hasNext := nextConfigs[id]
		prevLife, lifeChanged := r.advanceConfigLifeLocked(normScope, id, prevCfg, nextCfg, hadPrev, hasNext)
		prevLifeByID[id] = prevLife
		lifeChangedByID[id] = lifeChanged
	}

	var stopped []release
	for _, id := range changedIDs {
		_, existsGlobal := r.globalConfigs[id]
		_, existsProject := r.projectConfigs[id]
		if !existsGlobal && !existsProject {
			delete(r.effectiveBindings, id)
			stopped = append(stopped, r.stopServersLocked(id)...)
			continue
		}
		stopped = append(stopped, r.reconfigureLocked(id, effTrusted)...)
	}

	var catErrs []error
	for _, id := range changedIDs {
		prevCfg, hadPrev := prevConfigs[id]
		if !hadPrev {
			continue
		}
		afterCfg, stillExists := nextConfigs[id]
		if !stillExists {
			if err := r.forgetCatalogsFor(prevCfg, normScope, prevLifeByID[id]); err != nil {
				catErrs = append(catErrs, err)
			}
		} else {
			if err := r.reconcileCatalogsOnUpdateLocked(prevCfg, afterCfg, normScope, prevLifeByID[id], lifeChangedByID[id]); err != nil {
				catErrs = append(catErrs, err)
			}
		}
	}
	return stopped, errors.Join(catErrs...)
}

// reconcileCatalogsOnUpdateLocked updates or retires recorded disk catalogs for an edited entry
// atomically under r.mu -> r.catalogDiskMu: exposure-only project edits re-fingerprint the catalog
// (refusing to relabel retired caches), spawn/endpoint edits retire the previous definition's
// catalog without touching other scopes, and limit-only spawn edits settle/transition any pending
// retirement bound to prevLife without discarding healthy caches.
func (r *Registry) reconcileCatalogsOnUpdateLocked(previous, after Config, scope string, prevLife uint64, lifeChanged bool) error {
	if catalogFingerprint(previous, ScopeGlobal) != catalogFingerprint(after, ScopeGlobal) {
		return r.forgetCatalogsFor(previous, scope, prevLife)
	}
	if catalogFingerprint(previous, scope) != catalogFingerprint(after, scope) {
		return r.rerecordCatalogs(previous, after, scope, prevLife, lifeChanged)
	}
	if lifeChanged {
		return r.settleEndedLifeRetirementsLocked(previous, scope, prevLife)
	}
	return nil
}

// reconfigureLocked re-reads the effective configuration and binding of one id into the lifecycle
// table, so a changed entry stops the process the old one started. Caller holds r.mu and supplies
// effTrusted sampled outside r.mu. Returns the clients the caller must close outside every lock.
func (r *Registry) reconfigureLocked(id string, effTrusted bool) []release {
	cfg, scope, entry, bind, ok := r.observeBindingLocked(id, effTrusted)
	var stopped []release
	for _, srv := range r.servers {
		if !strings.HasSuffix(srv.key, "\x00"+id) {
			continue
		}
		if !ok {
			cfg = Config{ID: id, Disabled: true}
			entry = cfgLifeEntry{}
			bind = bindingEntry{}
		}
		if taken := srv.configure(cfg, scope, entry.life, bind.bindSerial); taken.server != nil {
			stopped = append(stopped, taken)
		}
	}
	return stopped
}

// stopServersLocked forgets the lifecycle entries of one deleted id, returning the clients to close
// after the registry lock is released.
func (r *Registry) stopServersLocked(id string) []release {
	var stopped []release
	for key, srv := range r.servers {
		if strings.HasSuffix(key, "\x00"+id) {
			stopped = append(stopped, srv.detachDeleted())
			delete(r.servers, key)
		}
	}
	return stopped
}

// serverLocked returns the lifecycle entry of a configured server in one workspace, creating it
// without starting anything. It returns nil once the registry is closed: nothing may be created that
// Close has already stopped.
func (r *Registry) serverLocked(cfg Config, scope, workspace string, life, bindSerial uint64) *server {
	if r.closed {
		return nil
	}
	key := instanceKey(workspace, cfg.ID)
	if existing := r.servers[key]; existing != nil {
		// The effective entry can change without an edit through this registry (trust withdrawn moves
		// an id to its global entry); the client the old entry started is closed outside the lock, on
		// the release chain, so Close and a later reload join it.
		if stale := existing.configure(cfg, scope, life, bindSerial); stale.server != nil {
			link := r.linkLocked(stale.scope, []release{stale})
			go func() { _ = r.claimChain(link) }()
		}
		return existing
	}
	if len(r.servers) >= maxTrackedServers {
		r.pruneServersLocked()
	}
	r.nextInstanceID++
	created := newServer(r, key, workspace, cfg, scope)
	created.instanceID = r.nextInstanceID
	created.cfgLife = life
	created.bindSerial = bindSerial
	r.servers[key] = created
	return created
}

// pruneServersLocked forgets stopped servers, oldest use first, when the table is over its bound.
func (r *Registry) pruneServersLocked() {
	type candidate struct {
		key  string
		used int64
	}
	candidates := make([]candidate, 0, len(r.servers))
	for key, srv := range r.servers {
		srv.mu.Lock()
		running := srv.current != nil || len(srv.startGens) != 0 || srv.startCleanupErr != nil || srv.persistWaiters > 0
		used := srv.lastUsed.UnixNano()
		srv.mu.Unlock()
		if running {
			continue
		}
		candidates = append(candidates, candidate{key: key, used: used})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].used < candidates[j].used })
	for _, entry := range candidates {
		if len(r.servers) < maxTrackedServers {
			return
		}
		// Recheck under the server lock: a caller holding a reference can
		// start without r.mu. Mark it removed before dropping the registry's reference.
		srv := r.servers[entry.key]
		srv.mu.Lock()
		if srv.current != nil || len(srv.startGens) != 0 || srv.startCleanupErr != nil || srv.persistWaiters > 0 {
			srv.mu.Unlock()
			continue
		}
		srv.removed = true
		srv.mu.Unlock()
		delete(r.servers, entry.key)
	}
}

// resolveLocked returns the configuration a start would use and the file it came from. While the
// project is untrusted its file is ignored entirely.
func (r *Registry) resolveLocked(id string, trusted bool) (Config, string, bool) {
	if cfg, ok := r.projectConfigs[id]; ok && trusted {
		return cfg, ScopeProject, true
	}
	if cfg, ok := r.globalConfigs[id]; ok {
		return cfg, ScopeGlobal, true
	}
	return Config{}, "", false
}

// server resolves the lifecycle entry for an explicit operation, refusing a project-only server of an
// untrusted workspace before anything is created.
func (r *Registry) server(id, workspace string) (*server, error) {
	id = strings.TrimSpace(id)
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.configuredServerLocked(id, workspace, trustSeq, trusted)
}

func (r *Registry) configuredServerLocked(id, workspace string, trustSeq uint64, trusted bool) (*server, error) {
	if r.closed {
		return nil, ErrRegistryClosed
	}
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	cfg, scope, entry, bind, ok := r.observeBindingLocked(id, effTrusted)
	_, projectDefined := r.projectConfigs[id]
	if !ok {
		if projectDefined && !effTrusted {
			return nil, fmt.Errorf("%w: %s", ErrUntrustedProject, id)
		}
		return nil, fmt.Errorf("%w: %s", ErrLiveNotFound, id)
	}
	if cfg.Disabled {
		return nil, fmt.Errorf("%w: %s", ErrServerDisabled, id)
	}
	return r.serverLocked(cfg, scope, workspace, entry.life, bind.bindSerial), nil
}

// Start starts one server for workspace. A server defined only by the project file of an untrusted
// workspace is refused with ErrUntrustedProject before any process is created; a global server, or
// one the project file shadows while untrusted, starts from its global entry as if the project file
// did not exist.
func (r *Registry) Start(ctx context.Context, id, workspace string) (Status, error) {
	ctx = safefs.WithCatalogRetry(ctx)
	srv, err := r.server(id, workspace)
	if err != nil {
		return Status{}, err
	}
	r.managedTrigger(ctx)
	if _, err := srv.ensure(ctx); err != nil {
		return Status{}, err
	}
	return srv.status(r.projectTrusted()), nil
}

// Discovery pins the registry and definition the run filtered. No endpoint,
// command or client credential needs to leave the registry for a cold start.
type Discovery struct {
	owner *Registry
	id    string
	life  uint64
}

// PlanDiscovery returns a start handle and only the fields used by tool filters.
func (r *Registry) PlanDiscovery(id string) (Discovery, Config, bool) {
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		trusted = r.acceptTrustObservationLocked(seq, trusted)
		cfg, scope, ok := r.resolveLocked(id, trusted)
		if ok && scope == ScopeGlobal && !cfg.Disabled && !cfg.HostOnly {
			_, entry, _ := r.configEntryLocked(scope, id)
			return Discovery{r, id, entry.life}, Config{ID: id, Include: slices.Clone(cfg.Include)}, true
		}
	}
	return Discovery{}, Config{}, false
}

// Start cannot authorize a project definition after a trust or config change.
func (d Discovery) Start(ctx context.Context, workspace string) error {
	r := d.owner
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return err
	}
	ctx = safefs.WithCatalogRetry(ctx)
	r.managedTrigger(ctx)
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	trusted = r.acceptTrustObservationLocked(seq, trusted)
	cfg, scope, ok := r.resolveLocked(d.id, trusted)
	if r.closed || !ok || scope != ScopeGlobal || cfg.HostOnly || r.cfgLife[cfgLifeKey{scope, d.id}].life != d.life {
		r.mu.Unlock()
		return ErrAgentToolDenied
	}
	srv, err := r.configuredServerLocked(d.id, workspace, seq, trusted)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	// Claim the exact definition under both locks. The handshake runs unlocked.
	srv.mu.Lock()
	finish, err := srv.beginEnsureLocked(ctx)
	srv.mu.Unlock()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = finish()
	return err
}

func (r *Registry) Stop(id, workspace string) error {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return err
	}
	trimmedID := strings.TrimSpace(id)
	key := instanceKey(workspace, trimmedID)
	r.mu.Lock()
	srv := r.servers[key]
	var link *releaseLink
	var retryPath string
	if srv != nil {
		// Taking the client under the registry lock keeps the stop ordered with a concurrent Close and
		// with the release chain: only one of them takes this client, and the stop reports its close.
		rel := srv.stopRelease()
		retryPath = r.catalogPath(srv.key, rel.cfg)
		link = r.linkLocked(rel.scope, []release{rel})
	} else {
		retryPath = r.catalogPath(key, Config{ID: trimmedID})
	}
	r.mu.Unlock()
	return r.finishStop(link, retryPath)
}

func (r *Registry) finishStop(link *releaseLink, retryPath string) error {
	claimErr := r.claim(link)
	r.managedTrigger(context.Background())
	if retryPath != "" {
		r.retryPendingRetirementsForPaths([]string{retryPath})
	}
	return claimErr
}

// StopWorkspace stops every server of one runtime workspace (a session worktree) and closes the
// clients it detached. The caller's context does not abort that close: a detached client must not
// outlive the call, and the close is bounded by each client's own grace. A close that does not finish
// stays on the registry's release chain, so Close and a later reload report it.
func (r *Registry) StopWorkspace(ctx context.Context, workspace string) {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return
	}
	defer r.managedTrigger(ctx)
	prefix := workspace + "\x00"
	r.mu.Lock()
	servers := make([]*server, 0)
	for key, srv := range r.servers {
		if strings.HasPrefix(key, prefix) {
			servers = append(servers, srv)
			delete(r.servers, key)
		}
	}
	releases := make([]release, 0, len(servers))
	retryPaths := make([]string, 0, len(servers))
	for _, srv := range servers {
		rel := srv.detach()
		if p := r.catalogPath(srv.key, rel.cfg); p != "" {
			retryPaths = append(retryPaths, p)
		}
		releases = append(releases, rel)
	}
	// One link for the workspace's servers: Close joins it, and its failures stay visible to a later
	// reload or Close even though this call has no error to return.
	link := r.linkLocked("", releases)
	r.mu.Unlock()
	_ = r.claim(link)
	if len(retryPaths) > 0 {
		r.retryPendingRetirementsForPaths(retryPaths)
	}
}

// Statuses lists the servers of the workspace that are running. It starts nothing; States is the full
// configured view, running or not.
func (r *Registry) Statuses(workspace string) ([]Status, error) {
	states, err := r.States(workspace)
	if err != nil {
		return nil, err
	}
	trusted := r.projectTrusted()
	out := make([]Status, 0, len(states))
	for _, state := range states {
		if !state.Running {
			continue
		}
		srv := r.tracked(workspace, state.ID)
		if srv == nil {
			continue
		}
		out = append(out, srv.status(trusted))
	}
	return out, nil
}

// States lists the configured servers of a workspace with what they would need to start. It creates
// no process and no lifecycle entry that outlives the call.
func (r *Registry) States(workspace string) ([]ServerState, error) {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	trustSeq, trusted := r.sampleProjectTrust()
	// Snapshot under the lock; the requirements do filesystem and environment lookups (PATH, sockets)
	// and must not run while every other registry operation waits.
	type snapshot struct {
		cfg     Config
		srv     *server
		curLife uint64
		catPath string
		running bool
		tools   int
		lastErr string
	}
	r.mu.Lock()
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	configs := r.effectiveConfigsLocked(effTrusted)
	snapshots := make([]snapshot, 0, len(configs))
	for _, cfg := range configs {
		key := instanceKey(workspace, cfg.ID)
		_, lifeEntry, _ := r.configEntryLocked(cfg.Scope, cfg.ID)
		catPath := r.catalogPath(key, cfg)
		entry := snapshot{
			cfg:     cfg,
			srv:     r.servers[key],
			curLife: lifeEntry.life,
			catPath: catPath,
		}
		if entry.srv != nil {
			entry.srv.mu.Lock()
			entry.running = entry.srv.current != nil
			entry.tools = len(entry.srv.catalog)
			memRev := entry.srv.catalogContentRev
			entry.lastErr = entry.srv.lastErr
			entry.srv.mu.Unlock()
			if !entry.running && entry.tools > 0 && r.isCatalogMemorySuppressed(catPath, cfg.Scope, memRev) {
				entry.tools = 0
			}
		}
		if entry.lastErr == "" && catPath != "" {
			if diag := r.catalogSlotDiagnostic(catPath, cfg.Scope, entry.curLife); diag != "" {
				entry.lastErr = diag
			}
		}
		if entry.lastErr == "" && workspace == r.workspace && (r.liveOnly.Load() || r.managed.Load() != nil) {
			entry.lastErr = r.catalogHealthDiagnostic()
		}
		snapshots = append(snapshots, entry)
	}
	r.mu.Unlock()

	out := make([]ServerState, 0, len(snapshots))
	for _, entry := range snapshots {
		cfg := entry.cfg
		state := ServerState{
			ID:             cfg.ID,
			Name:           cfg.Name,
			Transport:      cfg.transport(),
			Scope:          cfg.Scope,
			Enabled:        !cfg.Disabled,
			Running:        entry.running,
			BlockedByTrust: cfg.BlockedByTrust,
			Tools:          entry.tools,
			LastError:      entry.lastErr,
		}
		if entry.srv != nil {
			state.Requirements = entry.srv.configRequirements()
		} else {
			state.Requirements = requirementsFor(cfg, cfg.Scope, cfg.BlockedByTrust)
		}
		// An entry whose session binding breaks the include rule loaded from disk but cannot start; its
		// state says why before anything tries.
		if err := cfg.bindingError(); err != nil && state.LastError == "" {
			state.LastError = err.Error()
		}
		out = append(out, state)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// requirementsFor computes the static requirements of a configuration that has no lifecycle entry.
func requirementsFor(cfg Config, scope string, blocked bool) ConfigRequirements {
	requirements := ConfigRequirements{NeedsTrust: scope == ScopeProject}
	requirements.MissingEnv = cfg.MissingEnv()
	switch cfg.transport() {
	case TransportStdio:
		if _, err := exec.LookPath(cfg.Command); err != nil {
			requirements.MissingBinary = cfg.Command
		}
	case TransportHTTP:
		// A Unix socket endpoint is a local service: its absence is reported without connecting.
		if raw, err := expandEnv(cfg.URL); err == nil && strings.HasPrefix(raw, "unix://") {
			socket := strings.TrimPrefix(raw, "unix://")
			if _, statErr := os.Stat(socket); statErr != nil {
				requirements.MissingEndpoint = strings.TrimPrefix(cfg.URL, "unix://")
			}
		}
	}
	return requirements
}

// tracked returns the lifecycle entry of a server when one exists.
func (r *Registry) tracked(workspace, id string) *server {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.servers[instanceKey(workspace, id)]
}

func (r *Registry) RefreshTools(ctx context.Context, id, workspace string) ([]Tool, error) {
	ctx = safefs.WithCatalogRetry(ctx)
	srv, err := r.server(id, workspace)
	if err != nil {
		return nil, err
	}
	if e := r.managedTrigger(ctx); errors.Is(e, safefs.ErrCatalogContention) {
		return nil, e
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return srv.refreshTools(ctx)
}

// ServerTools lists the tools one server reported — live while it runs, else the catalog a previous
// start recorded — before its include list filters them, so a tool switched off can be found again by
// the name the server uses. It starts nothing; nil when the server is unknown, belongs to an untrusted
// project, or no catalog is known.
func (r *Registry) ServerTools(workspace, id string) []Tool {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil
	}
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	cfg, scope, entry, bind, ok := r.observeBindingLocked(strings.TrimSpace(id), effTrusted)
	if !ok {
		r.mu.Unlock()
		return nil
	}
	srv := r.serverLocked(cfg, scope, workspace, entry.life, bind.bindSerial)
	r.mu.Unlock()
	if srv == nil {
		return nil
	}
	tools, _ := srv.tools()
	return tools
}

// AgentTools lists the tools runs may use, without starting any server: a running server reports its
// live catalog, a stopped one the catalog a previous start recorded. A server whose configuration
// lists Include exposes only those tools.
func (r *Registry) AgentTools(workspace string) ([]AgentTool, error) {
	return r.agentTools(workspace, nil)
}

func (r *Registry) agentTools(workspace string, reserved *engineNames) ([]AgentTool, error) {
	workspace, err := r.runtimeWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	trustSeq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, nil
	}
	effTrusted := r.acceptTrustObservationLocked(trustSeq, trusted)
	configs := r.effectiveConfigsLocked(effTrusted)
	type source struct {
		server *server
		cfg    Config
		serial uint64
	}
	servers := make([]source, 0, len(configs))
	for _, cfg := range configs {
		if reserved != nil && !cfg.Disabled && !cfg.BlockedByTrust {
			reserved.ids[cfg.ID] = true
		}
		// An entry whose session binding breaks the include rule cannot start, so its catalog is not
		// offered either (States reports why).
		if cfg.Disabled || cfg.HostOnly || (cfg.Scope == ScopeProject && !effTrusted) || cfg.bindingError() != nil {
			continue
		}
		_, scope, entry, bind, ok := r.observeBindingLocked(cfg.ID, effTrusted)
		if !ok {
			continue
		}
		srv := r.serverLocked(cfg, scope, workspace, entry.life, bind.bindSerial)
		if srv == nil {
			continue
		}
		servers = append(servers, source{srv, cfg, bind.bindSerial})
	}
	r.mu.Unlock()

	out := make([]AgentTool, 0)
	// Sanitization and truncation are lossy. An alias must identify exactly
	// one exposed entry, even when a peer repeats a name with other hints.
	seen := map[string]bool{}
	ambiguous := false
	if reserved != nil {
		// Even an ambiguous engine alias (seen[name] == false) is taken.
		reserved.aliases = seen
	}
	for _, entry := range servers {
		cfg := entry.cfg
		tools, source, instanceID, gen, catalogGen := entry.server.snapshot()
		for _, tool := range tools {
			if !cfg.included(tool.Name) {
				continue
			}
			name := agentToolName(cfg.ID, tool.Name)
			if _, exists := seen[name]; exists {
				seen[name] = false
				ambiguous = true
				continue
			}
			seen[name] = true
			permission, permissionSource := effectivePermission(cfg, cfg.Scope, effTrusted, tool)
			out = append(out, AgentTool{
				Name:             name,
				Description:      tool.Description,
				InputSchema:      tool.InputSchema,
				ServerID:         cfg.ID,
				ToolName:         tool.Name,
				ReadOnly:         permission == PermissionRead,
				Permission:       permission,
				PermissionSource: permissionSource,
				Scope:            cfg.Scope,
				ToolSource:       source,
				BindingSerial:    entry.serial,
				ServerInstanceID: instanceID,
				ServerGen:        gen,
				CatalogGen:       catalogGen,
			})
		}
	}
	if ambiguous {
		out = slices.DeleteFunc(out, func(tool AgentTool) bool { return !seen[tool.Name] })
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ResolveAgentTool looks up one live AgentTool by its qualified agent tool name ("mcp__...") using
// the same trust, exposure, and effective-permission rules as AgentTools, without starting servers.
func (r *Registry) ResolveAgentTool(workspace, name string) (AgentTool, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return AgentTool{}, false, nil
	}
	tools, err := r.AgentTools(workspace)
	if err != nil {
		return AgentTool{}, false, err
	}
	for _, item := range tools {
		if item.Name == name {
			return item, true, nil
		}
	}
	return AgentTool{}, false, nil
}

// effectivePermission is the permission a tool is exposed with. The server's readOnlyHint annotation
// decides the default; an entry in the server's tools map overrides it, but only when the entry is
// user-owned (global) or comes from a trusted project, so a project file cannot claim read-only
// access its server does not declare.
func effectivePermission(cfg Config, scope string, trusted bool, tool Tool) (permission, source string) {
	permission = PermissionExec
	if readOnly, _ := tool.Annotations["readOnlyHint"].(bool); readOnly {
		permission = PermissionRead
	}
	if scope == ScopeProject && !trusted {
		return permission, PermissionSourceAnnotation
	}
	if override, ok := cfg.Tools[tool.Name]; ok && override.Permission != "" {
		return override.Permission, PermissionSourceOverride
	}
	return permission, PermissionSourceAnnotation
}

// CallTool calls one tool of one server, starting the server on demand. A failure is returned as an
// error the caller turns into a tool result; it never takes the registry down.
func (r *Registry) CallTool(ctx context.Context, workspace, serverID, toolName string, args map[string]any) (CallToolResult, error) {
	return r.CallToolForSession(ctx, workspace, serverID, toolName, "", args)
}

// CallToolForSession is CallTool with the LumenCortex session that drives the call, which a server
// configured with a Session binding receives instead of a model-supplied id.
func (r *Registry) CallToolForSession(ctx context.Context, workspace, serverID, toolName, sessionID string, args map[string]any) (CallToolResult, error) {
	srv, err := r.server(serverID, workspace)
	if err != nil {
		return CallToolResult{}, err
	}
	return srv.callTool(ctx, toolName, sessionID, args)
}

// aliasTool resolves one server's contribution, after its exposure filter but
// before permissions. Never choose a duplicate by its position in tools/list.
func aliasTool(cfg Config, tools []Tool, alias string) (match Tool, found, ambiguous bool) {
	prefix := AgentToolPrefix(cfg.ID)
	suffix, ok := strings.CutPrefix(alias, prefix)
	if !ok {
		return Tool{}, false, false
	}
	for _, t := range tools {
		if !cfg.included(t.Name) || sanitizeToolPart(t.Name, agentToolPartLimit) != suffix {
			continue
		}
		if found {
			return Tool{}, true, true
		}
		match, found = t, true
	}
	return match, found, false
}

type aliasPeer struct {
	server       *server
	config       cfgLifeEntry
	gen, catalog uint64
}

// A separator can occur inside either component, so compare complete prefixes,
// not just the first component obtained by splitting on "__". Caller holds r.mu.
func (r *Registry) aliasPeersLocked(workspace, serverID, alias string, trusted bool) []aliasPeer {
	var peers []aliasPeer
	if serverID != "" && len(r.globalConfigs)+len(r.projectConfigs) <= 1 {
		return nil
	}
	// Avoid copying and sorting every configuration for unrelated namespaces.
	collect := func(id string) {
		if id == serverID || !strings.HasPrefix(alias, AgentToolPrefix(id)) {
			return
		}
		cfg, scope, entry, bind, ok := r.observeBindingLocked(id, trusted)
		if !ok || cfg.Disabled || cfg.HostOnly || cfg.bindingError() != nil {
			return
		}
		if s := r.serverLocked(cfg, scope, workspace, entry.life, bind.bindSerial); s != nil {
			s.mu.Lock()
			peers = append(peers, aliasPeer{s, entry, s.gen, s.catalogGen})
			s.mu.Unlock()
		}
	}
	for id := range r.globalConfigs {
		collect(id)
	}
	if trusted {
		for id := range r.projectConfigs {
			if _, shadow := r.globalConfigs[id]; !shadow {
				collect(id)
			}
		}
	}
	if len(peers) > 1 {
		sort.Slice(peers, func(i, j int) bool { return peers[i].server.key < peers[j].server.key })
	}
	return peers
}

// lockAgentAlias returns with r.mu held. Only overlapping namespaces need
// peer snapshots. Disk fallback must run outside r.mu; fence the snapshot
// against a new peer, a changed exposure or a competing catalog publication
// before committing the target call under the same lock.
func (r *Registry) lockAgentAlias(workspace, serverID, alias string) (trusted, clear bool) {
	seq, trusted := r.sampleProjectTrust()
	r.mu.Lock()
	trusted = r.acceptTrustObservationLocked(seq, trusted)
	peers := r.aliasPeersLocked(workspace, serverID, alias, trusted)
	if len(peers) == 0 {
		return trusted, true
	}
	r.mu.Unlock()
	for _, peer := range peers {
		cfg, _ := peer.server.config()
		tools, _ := peer.server.tools()
		if _, found, _ := aliasTool(cfg, tools, alias); found {
			r.mu.Lock()
			return trusted, false
		}
	}
	r.mu.Lock()
	return trusted, !r.closed && trusted == r.trustObsVal && slices.Equal(peers, r.aliasPeersLocked(workspace, serverID, alias, trusted))
}

// CallAgentTool executes an agent-facing MCP tool call with an atomic execution-boundary check
// against the live registry state, server instance/generation, exposure rules, and live effective
// permission both before cold-starting and after acquiring the live server client and call slot.
func (r *Registry) CallAgentTool(ctx context.Context, req AgentCallRequest) (CallToolResult, error) {
	if r == nil {
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp registry is unavailable"}
	}
	serverID := strings.TrimSpace(req.ServerID)
	toolName := strings.TrimSpace(req.ToolName)
	expectedName := strings.TrimSpace(req.AgentToolName)
	if serverID == "" || toolName == "" || expectedName == "" || agentToolName(serverID, toolName) != expectedName {
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp agent tool identity mismatch"}
	}
	workspace, err := r.runtimeWorkspace(req.Workspace)
	if err != nil {
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: err.Error()}
	}
	srv, err := r.server(serverID, workspace)
	if err != nil {
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: err.Error()}
	}

	// Pre-ensure gate: validate binding, exposure, instance/generation, and any known catalog
	// permission BEFORE cold-starting a stopped server.
	ambiguous := &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp agent tool alias is ambiguous or changed"}
	if !req.PreferredRegistry.permitsClient(workspace, serverID, expectedName) {
		return CallToolResult{}, ambiguous
	}
	effTrusted, clear := r.lockAgentAlias(workspace, serverID, expectedName)
	if !clear {
		r.mu.Unlock()
		return CallToolResult{}, ambiguous
	}
	srv.mu.Lock()
	if r.closed || r.servers[srv.key] != srv || srv.removed || srv.workspace != workspace {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server binding is no longer active"}
	}
	preCfg, preScope, ok := r.resolveLocked(serverID, effTrusted)
	if !ok || preScope != srv.scope || !sameSpawnConfig(srv.cfg, preCfg) || (req.ExpectedBindingSerial != 0 && req.ExpectedBindingSerial != srv.bindSerial) {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server configuration changed"}
	}
	if preCfg.Disabled {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("%s: %s", ErrServerDisabled, serverID)}
	}
	if preCfg.HostOnly {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server is reserved for typed host capabilities"}
	}
	if berr := preCfg.bindingError(); berr != nil {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: berr.Error()}
	}
	if !preCfg.included(toolName) {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp tool %s/%s is not in the server's include list", serverID, toolName)}
	}
	if req.ExpectedScope != "" && preScope != req.ExpectedScope {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server scope changed"}
	}
	if req.ExpectedInstance != 0 && srv.instanceID != req.ExpectedInstance {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server instance changed"}
	}
	if req.ExpectedGen != 0 && srv.gen != req.ExpectedGen {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server generation changed"}
	}
	if req.ExpectedCatalogGen != 0 && srv.current != nil && srv.catalogGen != req.ExpectedCatalogGen {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server catalog generation changed"}
	}
	preInstance := srv.instanceID
	preGen := srv.gen
	preBinding := srv.bindSerial
	preCatalogGen := srv.catalogGen
	preCurrent := srv.current
	var preLiveTools []Tool
	preLiveOK := false
	if preCurrent != nil {
		preLiveTools, preLiveOK = srv.liveToolsLocked()
		if !preLiveOK {
			srv.mu.Unlock()
			r.mu.Unlock()
			return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp server %s catalog is invalidated or unverified", serverID)}
		}
	}
	preCatalog := srv.catalog
	preCatalogSet := srv.catalogSet
	preCatalogRev := srv.catalogContentRev
	srv.mu.Unlock()
	r.mu.Unlock()

	{
		var knownTools []Tool
		knownSource := ""
		if preCurrent != nil {
			knownTools = preLiveTools
			knownSource = ToolSourceLive
		} else if preCatalogSet && !r.liveOnly.Load() && r.managed.Load() == nil {
			catPath := r.catalogPathFast(srv.key, preCfg)
			if !r.isCatalogMemorySuppressed(catPath, preScope, preCatalogRev) {
				knownTools = preCatalog
				knownSource = ToolSourceCache
			}
		} else if cached, ok := r.loadCatalog(srv.key, preCfg, preScope); ok {
			knownTools = cached
			knownSource = ToolSourceCache
		}
		if preCurrent != nil || len(knownTools) > 0 {
			t, found, duplicate := aliasTool(preCfg, knownTools, expectedName)
			if duplicate || (found && t.Name != toolName) {
				return CallToolResult{}, ambiguous
			}
			if found && req.AllowTool != nil {
				perm, permSrc := effectivePermission(preCfg, preScope, effTrusted, t)
				cand := AgentTool{
					Name:             expectedName,
					Description:      t.Description,
					InputSchema:      t.InputSchema,
					ServerID:         preCfg.ID,
					ToolName:         t.Name,
					ReadOnly:         perm == PermissionRead,
					Permission:       perm,
					PermissionSource: permSrc,
					Scope:            preScope,
					ToolSource:       knownSource,
					ServerInstanceID: preInstance,
					ServerGen:        preGen,
					CatalogGen:       preCatalogGen,
				}
				if err := req.AllowTool(cand); err != nil {
					return CallToolResult{}, &AgentToolDeniedError{Permission: perm, Reason: err.Error()}
				}
			}
			if !found && preCurrent != nil {
				return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp tool %s/%s is not exposed by the live server", serverID, toolName)}
			}
		}
	}

	args := req.Args
	if binding := preCfg.Session; binding != nil && req.SessionID != "" {
		copied := make(map[string]any, len(args)+1)
		for key, value := range args {
			copied[key] = value
		}
		copied[binding.Argument] = req.SessionID
		args = copied
	}
	callCtx, cancel := context.WithTimeout(ctx, preCfg.callTimeout())
	defer cancel()
	if deadline, ok := toolDeadline(callCtx); ok {
		var deadlineCancel context.CancelFunc
		callCtx, deadlineCancel = context.WithDeadline(callCtx, deadline)
		defer deadlineCancel()
	}
	if err := callCtx.Err(); err != nil {
		return CallToolResult{}, err
	}
	// A policy callback or a concurrent listing can reconfigure a cold entry.
	// Never spawn that replacement before the post-slot check can reject it.
	srv.mu.Lock()
	if srv.bindSerial != preBinding || srv.gen != preGen {
		srv.mu.Unlock()
		return CallToolResult{}, ambiguous
	}
	finish, err := srv.beginEnsureLocked(callCtx)
	srv.mu.Unlock()
	if err != nil {
		return CallToolResult{}, err
	}
	client, err := finish()
	if err != nil {
		return CallToolResult{}, err
	}
	if req.VerifyCatalogFresh && (preCfg.transport() == TransportHTTP || preCfg.transport() == TransportSSE) {
		if rerr := srv.revalidateForReplay(callCtx, client, preInstance, preGen, preCfg); rerr != nil {
			if callCtx.Err() != nil {
				return CallToolResult{}, callCtx.Err()
			}
			return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp server %s catalog freshness verification failed: %v", serverID, rerr)}
		}
	}
	srv.mu.Lock()
	sem := srv.sem
	srv.mu.Unlock()
	if sem != nil {
		select {
		case sem <- struct{}{}:
		case <-callCtx.Done():
			return CallToolResult{}, callCtx.Err()
		}
		defer func() { <-sem }()
		if err := callCtx.Err(); err != nil {
			return CallToolResult{}, err
		}
	}

	// Post-ensure / post-slot atomic execution-boundary checkpoint (lock order r.mu -> srv.mu):
	// re-verify live registry membership, trust, scope, spawn config, instance/generation, live tool
	// presence, and live effective permission immediately before committing s.calls++ and CallTool.
	if !req.PreferredRegistry.permitsClient(workspace, serverID, expectedName) {
		return CallToolResult{}, ambiguous
	}
	effTrusted, clear = r.lockAgentAlias(workspace, serverID, expectedName)
	if !clear {
		r.mu.Unlock()
		return CallToolResult{}, ambiguous
	}
	srv.mu.Lock()
	if r.closed || r.servers[srv.key] != srv || srv.removed || srv.workspace != workspace || srv.current != client {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server binding changed before execution"}
	}
	liveCfg, liveScope, ok := r.resolveLocked(serverID, effTrusted)
	if !ok || liveScope != srv.scope || !sameSpawnConfig(srv.cfg, liveCfg) || !sameSpawnConfig(liveCfg, preCfg) || (req.ExpectedBindingSerial != 0 && req.ExpectedBindingSerial != srv.bindSerial) {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server configuration changed before execution"}
	}
	if liveCfg.Disabled || liveCfg.HostOnly || liveCfg.bindingError() != nil || !liveCfg.included(toolName) {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp tool is no longer exposed for agent execution"}
	}
	if srv.instanceID != preInstance || srv.gen != preGen {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server instance or generation changed before execution"}
	}
	if req.ExpectedScope != "" && liveScope != req.ExpectedScope {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server scope changed before execution"}
	}
	if req.ExpectedInstance != 0 && srv.instanceID != req.ExpectedInstance {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server instance changed before execution"}
	}
	if req.ExpectedGen != 0 && srv.gen != req.ExpectedGen {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server generation changed before execution"}
	}
	if req.ExpectedCatalogGen != 0 && srv.catalogGen != req.ExpectedCatalogGen {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: "mcp server catalog generation changed before execution"}
	}
	liveTools, liveOK := srv.liveToolsLocked()
	if !liveOK {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp server %s catalog is invalidated or unverified", serverID)}
	}
	liveTool, liveFound, duplicate := aliasTool(liveCfg, liveTools, expectedName)
	if duplicate || (liveFound && liveTool.Name != toolName) {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, ambiguous
	}
	if !liveFound {
		srv.mu.Unlock()
		r.mu.Unlock()
		return CallToolResult{}, &AgentToolDeniedError{Permission: PermissionExec, Reason: fmt.Sprintf("mcp tool %s/%s is not exposed by the live server", serverID, toolName)}
	}
	perm, permSrc := effectivePermission(liveCfg, liveScope, effTrusted, liveTool)
	liveAgentTool := AgentTool{
		Name:             expectedName,
		Description:      liveTool.Description,
		InputSchema:      liveTool.InputSchema,
		ServerID:         liveCfg.ID,
		ToolName:         liveTool.Name,
		ReadOnly:         perm == PermissionRead,
		Permission:       perm,
		PermissionSource: permSrc,
		Scope:            liveScope,
		ToolSource:       ToolSourceLive,
		ServerInstanceID: srv.instanceID,
		ServerGen:        srv.gen,
		CatalogGen:       srv.catalogGen,
	}
	if req.AllowTool != nil {
		if err := req.AllowTool(liveAgentTool); err != nil {
			srv.mu.Unlock()
			r.mu.Unlock()
			return CallToolResult{}, &AgentToolDeniedError{Permission: perm, Reason: err.Error()}
		}
	}
	gen := srv.gen
	boundStart := liveCfg.Session != nil && liveCfg.Session.StartTool != "" && toolName == liveCfg.Session.StartTool
	if boundStart {
		srv.boundStarts++
	}
	srv.calls++
	srv.mu.Unlock()
	r.mu.Unlock()

	result, callErr := client.CallTool(callCtx, toolName, args)
	srv.mu.Lock()
	srv.calls--
	if boundStart && srv.gen == gen {
		srv.boundStarts--
		srv.recordBoundStartLocked(liveCfg.Session, result, callErr)
	}
	srv.touchLocked()
	srv.mu.Unlock()

	switch {
	case callErr == nil:
		srv.clearLastError()
		return result, nil
	case errors.Is(callErr, context.DeadlineExceeded):
		err = fmt.Errorf("mcp tool %s/%s timed out: %w", liveCfg.ID, toolName, callErr)
	case errors.Is(callErr, ErrClosed), errors.Is(callErr, ErrToolResultTooLarge):
		err = fmt.Errorf("mcp tool %s/%s failed: %w", liveCfg.ID, toolName, callErr)
		srv.dropClient(client)
	default:
		err = fmt.Errorf("mcp tool %s/%s failed: %w", liveCfg.ID, toolName, callErr)
		if isTransportFailure(callErr) {
			srv.dropClient(client)
		}
	}
	srv.setLastError(err.Error())
	return CallToolResult{}, err
}

// linkLocked installs one operation's detached releases at the tail of the registry's release chain.
// The caller holds r.mu and must claim the link outside every lock, so a release is never closed with
// a registry lock held and a later reload or Close can join work whose caller was delayed. Completed
// links are dropped here: their outcome is already retained in r.failures, so only in-flight work
// keeps the chain long.
func (r *Registry) linkLocked(scope string, rels []release) *releaseLink {
	return r.linkLockedWithCommand("", scope, rels)
}

func (r *Registry) linkLockedWithCommand(commandID, scope string, rels []release) *releaseLink {
	prev := r.chain
	for prev != nil && prev.completed() {
		prev = prev.prev
	}
	var targets []releaseTarget
	for _, rel := range rels {
		if rel.server == nil {
			continue
		}
		targets = append(targets, releaseTarget{
			server: rel.server,
			gen:    rel.gen,
			scope:  rel.scope,
		})
	}
	link := &releaseLink{
		prev:      prev,
		scope:     scope,
		commandID: commandID,
		rels:      rels,
		targets:   targets,
		done:      make(chan struct{}),
	}
	r.chain = link
	return link
}

// claim closes one link's releases exactly once, outside every lock, records the outcome and reports
// it. Every path that stops a client goes through a release, so the bound sessions it opened are
// closed with the transport, and a failure here is cleanup the registry cannot call verified. A
// caller cancellation is not a release failure: the close still kills the client it owns.
func (r *Registry) claim(link *releaseLink) error {
	return r.claimContext(link, context.Background())
}

func (r *Registry) claimContext(link *releaseLink, ctx context.Context) error {
	if link == nil {
		return nil
	}
	link.once.Do(func() {
		if publish := link.publishCatalogFailure; publish != nil {
			publish()
			link.publishCatalogFailure = nil
		}
		rels := link.rels
		errs := make([]error, len(rels))
		var wg sync.WaitGroup
		for i := range rels {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = rels[i].closeContext(ctx)
			}(i)
		}
		wg.Wait()
		link.rels = nil
		// No release error is dropped: a caller cancellation can wrap a bound-session or transport
		// failure, and a stop call that timed out leaves a session unconfirmed. Only a clean nil means
		// the clients are gone.
		link.err = errors.Join(errs...)
		for i, err := range errs {
			if err == nil {
				continue
			}
			rel := rels[i]
			link.outcomes = append(link.outcomes, releaseOutcome{
				target: releaseTarget{
					server: rel.server,
					gen:    rel.gen,
					scope:  rel.scope,
				},
				err: err,
			})
			r.recordReleaseFailure(releaseFailure{
				commandID:      link.commandID,
				opScope:        link.scope,
				effectiveScope: rel.scope,
				server:         rel.server,
				serverID:       rel.cfg.ID,
				gen:            rel.gen,
				link:           link,
				err:            err,
			})
		}
		close(link.done)
		// A completed tail is no longer needed: its outcome is retained in r.failures. Drop it (and any
		// completed predecessors) so repeated failed reloads cannot grow the chain without bound.
		r.mu.Lock()
		if r.chain == link {
			prev := link.prev
			for prev != nil && prev.completed() {
				prev = prev.prev
			}
			r.chain = prev
		}
		r.mu.Unlock()
	})
	return link.err
}

// claimChain claims a link and every earlier detached release it depends on. A reload that returns
// must not report completion while an earlier cleanup in the same registry is still in flight, and
// claiming earlier links keeps progress when their caller is delayed.
func (r *Registry) claimChain(tail *releaseLink) error {
	var errs []error
	for link := tail; link != nil; link = link.prev {
		if err := r.claim(link); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// recordFailure retains one unattributed release failure (e.g., a start-race cleanup error outside
// a release link) until Close. Because it cannot be narrowed to a single server instance/generation,
// both reloads and Close treat it fail-closed.
func (r *Registry) recordFailure(scope string, err error) {
	if err == nil {
		return
	}
	r.recordReleaseFailure(releaseFailure{
		opScope:        scope,
		effectiveScope: scope,
		err:            err,
	})
}

// recordReleaseFailure retains one unverified release failure until Close.
func (r *Registry) recordReleaseFailure(failure releaseFailure) {
	if failure.err == nil {
		return
	}
	r.mu.Lock()
	if len(r.failures) < maxReleaseFailures {
		r.failures = append(r.failures, failure)
	} else {
		r.failuresOverflow = true
		if failure.server == nil {
			r.unattributedOverflow = true
		}
	}
	r.mu.Unlock()
}

// failuresForReload lists the release failures attributable to one reload operation: its own link's
// close errors, the authoritative outcomes of any in-flight release links it inherited, any retained
// diagnostic failure matching its commandID+scope or detached (server, generation, scope) targets,
// and any unattributed (server == nil) failure fail-closed.
func (r *Registry) failuresForReload(link *releaseLink, inherited []*releaseLink, commandID, scope string, targets []releaseTarget) []error {
	out := make([]error, 0, len(targets)+len(inherited)+2)
	bound := make(map[*releaseLink]bool, len(inherited)+1)
	if link != nil {
		bound[link] = true
		if link.err != nil {
			out = append(out, link.err)
		}
	}
	matchesTarget := func(target releaseTarget) bool {
		if target.server == nil {
			return false
		}
		for _, t := range targets {
			if t.server == target.server && t.gen == target.gen && (t.scope == "" || target.scope == "" || t.scope == target.scope) {
				return true
			}
		}
		return false
	}
	for _, prev := range inherited {
		if prev == nil {
			continue
		}
		bound[prev] = true
		if commandID != "" && prev.commandID == commandID && prev.scope == scope {
			if prev.err != nil {
				out = append(out, prev.err)
			}
			continue
		}
		for _, outcome := range prev.outcomes {
			if outcome.target.server == nil || matchesTarget(outcome.target) {
				out = append(out, outcome.err)
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, failure := range r.failures {
		if bound[failure.link] {
			continue
		}
		if failure.server == nil {
			out = append(out, failure.err)
			continue
		}
		if commandID != "" && failure.commandID == commandID && failure.opScope == scope {
			out = append(out, failure.err)
			continue
		}
		if matchesTarget(releaseTarget{server: failure.server, gen: failure.gen, scope: failure.effectiveScope}) {
			out = append(out, failure.err)
		}
	}
	if r.unattributedOverflow {
		out = append(out, errReleaseFailuresOverflow)
	}
	return out
}

// failuresAll lists every retained release failure.
func (r *Registry) failuresAll() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]error, 0, len(r.failures)+1)
	for _, failure := range r.failures {
		out = append(out, failure.err)
	}
	if r.failuresOverflow {
		out = append(out, errReleaseFailuresOverflow)
	}
	return out
}

// Close stops every server at once and waits for all of them, then joins every detached release this
// registry inherited from a reload, delete or workspace stop that was still closing. It reports the
// transport and bound-session failures it joined and the result of the terminal catalog pass.
// Close is terminal; a second call joins the first instead of stopping anything again.
func (r *Registry) Close() error { return r.CloseResult().Err() }

// CloseResult performs the same terminal close with separate release and catalog outcomes.
func (r *Registry) CloseResult() CleanupResult {
	r.mu.Lock()
	if r.closed {
		done := r.closeDone
		r.mu.Unlock()
		if done != nil {
			<-done
		}
		r.mu.Lock()
		result := r.closeResult
		r.mu.Unlock()
		return result
	}
	r.closed = true
	r.closeDone = make(chan struct{})
	servers := r.servers
	r.servers = make(map[string]*server)
	releases := make([]release, 0, len(servers))
	for _, srv := range servers {
		// Detach, not stop: a start that is in flight must see the removal and close the client it can
		// no longer attach instead of installing it after this Close took the table.
		releases = append(releases, srv.detach())
	}
	link := r.linkLocked("", releases)
	r.mu.Unlock()

	// Join the starts that raced shutdown before claiming the chain, so the client each one had to
	// discard is closed, and its outcome recorded, as part of this Close. The generation after the
	// detach covers every start that could have begun; nothing new may start on a removed server.
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Add(1)
		go func(srv *server) {
			defer wg.Done()
			gen := srv.generation()
			if err := srv.joinStarts(context.Background(), gen); err != nil {
				cfg, scope := srv.config()
				r.recordReleaseFailure(releaseFailure{
					effectiveScope: scope,
					server:         srv,
					serverID:       cfg.ID,
					gen:            gen,
					err:            err,
				})
			}
		}(srv)
	}
	wg.Wait()
	r.claimChain(link)
	// Perform one bounded terminal retirement pass after all in-flight starts and persistence
	// writers have been joined, while cfgLife is still intact for authorization. Keep any
	// unresolved retirement error distinct from HP2 external-resource failures (r.failures).
	retireErr := r.settlePendingRetirementsAtClose()
	if d := r.managed.Load(); d != nil {
		r.managedOps.Wait() // new admissions were stopped under r.mu above
		retireErr = errors.Join(retireErr, r.recoverManaged(context.Background(), d))
		r.liveOnly.Store(true)
		r.managed.CompareAndSwap(d, nil)
		d.Close()
	}
	result := cleanupResult(errors.Join(r.failuresAll()...), retireErr)

	r.mu.Lock()
	r.cfgLife = nil
	r.effectiveBindings = nil
	r.closeResult = result
	close(r.closeDone)
	r.mu.Unlock()

	r.catalogAuthMu.Lock()
	r.catalogRecs = nil
	r.unverifiedScopeFallback = nil
	r.catalogAuthMu.Unlock()
	return result
}

func (r *Registry) runtimeWorkspace(workspace string) (string, error) {
	if strings.TrimSpace(workspace) == "" {
		workspace = r.workspace
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("mcp runtime workspace is not a directory")
	}
	return filepath.Clean(abs), nil
}

func configDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ReadConfigDocument reads and validates an mcp.json file and returns its validated servers map and
// "sha256:..." CAS digest. A missing file returns an empty map and empty digest.
func ReadConfigDocument(path string) (map[string]Config, string, error) {
	return readBoundedScopeDocument(path)
}

// SaveConfigCAS validates servers and writes mcp.json atomically under an advisory lock and
// optimistic CAS digest check (HP-P2 C7 single-writer coordinator).
func SaveConfigCAS(path string, servers map[string]Config, expected string) (string, error) {
	return saveScopeCAS(path, servers, expected, false)
}
func SaveProjectConfigCAS(path string, servers map[string]Config, expected string) (string, error) {
	return saveScopeCAS(path, servers, expected, true)
}
func saveScopeCAS(path string, servers map[string]Config, expectedDigest string, project bool) (string, error) {
	return safefs.RetryUnpublishedCatalogSave(context.Background(), func() (string, error) { return saveScopeCASOnce(path, servers, expectedDigest, project) })
}
func saveScopeCASOnce(path string, servers map[string]Config, expectedDigest string, project bool) (digest string, retErr error) {
	p := safefs.NewPublication(path, expectedDigest, "")
	// A validation, lock or CAS failure before PublishDocument cannot have
	// changed the target or detached a live resource for this invocation.
	prepublish := true
	defer func() {
		if retErr != nil && prepublish {
			if errors.Is(retErr, ErrConfigConflict) {
				retErr = p.Conflict(retErr)
			} else {
				retErr = p.Rejected("preflight", retErr)
			}
		}
	}()

	if strings.TrimSpace(path) == "" {
		return "", errors.New("mcp config path is unavailable")
	}
	if len(servers) > MaxServers {
		return "", errors.New("mcp server configuration limit exceeded")
	}
	clean := make(map[string]Config, len(servers))
	for id, cfg := range servers {
		id = strings.TrimSpace(id)
		if cfg.ID == "" {
			cfg.ID = id
		}
		cfg.ID = strings.TrimSpace(cfg.ID)
		if cfg.ID != id || !serverIDPattern.MatchString(cfg.ID) {
			return "", fmt.Errorf("invalid mcp server id %q", id)
		}
		cfg.Name = strings.TrimSpace(cfg.Name)
		cfg.Command = strings.TrimSpace(cfg.Command)
		cfg.URL = strings.TrimSpace(cfg.URL)
		cfg.Workspace = ""
		cfg.Scope = ""
		cfg.BlockedByTrust = false
		if cfg.ProtocolMode == "" {
			cfg.ProtocolMode = ModeLegacy
		}
		if cfg.ProtocolMode != ModeLegacy && cfg.ProtocolMode != ModeModern {
			return "", errors.New("unsupported mcp protocol mode")
		}
		if err := ValidateConfig(cfg); err != nil {
			return "", err
		}
		if err := validateTools(cfg); err != nil {
			return "", err
		}
		clean[cfg.ID] = cfg
	}
	raw, err := json.MarshalIndent(ConfigFile{Servers: clean}, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	if len(raw) > MaxConfigBytes {
		return "", errors.New("mcp configuration exceeds runtime limit")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if project && typedProjectScope(abs) {
		prepublish = false
		return projectCASBytes(abs, raw, expectedDigest)
	}
	abs, err = scopeWriteTarget(abs)
	if err != nil {
		return "", err
	}
	p.Document, p.Target = abs, configDigest(raw)
	unlock, err := lockMCPConfigFile(abs)
	if err != nil {
		return "", err
	}
	defer unlock()

	if used, q, e := writeEnrolledScope(context.Background(), abs, raw, expectedDigest); used {
		prepublish = false
		if e != nil {
			return "", e
		}
		return q.Target, nil
	}
	b, there, rerr := boundedScopeBytes(abs)
	if rerr != nil {
		return "", rerr
	}
	curDigest := ""
	if there {
		curDigest = configDigest(b)
	}
	if curDigest != expectedDigest {
		return "", ErrConfigConflict
	}
	prepublish = false
	p, err = safefs.PublishDocument(p, raw)
	if err != nil {
		return "", err
	}
	return p.Target, nil
}

func lockMCPConfigFile(path string) (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("mcp config lock: %w", err)
	}
	sum := sha256.Sum256([]byte("mcp:" + path))
	dir := filepath.Join(cache, "lumencortex", "mcp-locks")
	id := hex.EncodeToString(sum[:16])
	deadline := time.Now().Add(5 * time.Second)
	for {
		l, err := runlock.TryAcquire(dir, id)
		if err == nil {
			return func() { _ = l.Release() }, nil
		}
		if !errors.Is(err, runlock.ErrHeld) {
			return nil, fmt.Errorf("mcp config lock: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("mcp config lock: %s is busy", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func loadConfigFile(path string) (map[string]Config, error) {
	c, _, e := readBoundedScopeDocument(path)
	return c, e
}

func parseConfigBytes(raw []byte) (map[string]Config, error) {
	configs := make(map[string]Config)
	if len(raw) > MaxConfigBytes {
		return nil, errors.New("mcp configuration exceeds runtime limit")
	}
	// Keep the file-only type shorthand out of the host record and the catalog
	// identity. Both spellings describe the same connection after decoding.
	var file struct {
		Servers map[string]struct {
			Config
			Type string `json:"type"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if len(file.Servers) > MaxServers {
		return nil, errors.New("mcp configuration contains too many servers")
	}
	for id, entry := range file.Servers {
		cfg := entry.Config
		if cfg.ID == "" {
			cfg.ID = id
		}
		if entry.Type != "" {
			if entry.Type != TransportStdio && entry.Type != "http" && entry.Type != TransportSSE {
				return nil, fmt.Errorf("mcp server %q: type must be stdio, http or sse", id)
			}
			transport := Config{Transport: Transport(entry.Type)}.transport()
			if cfg.Transport != "" && cfg.transport() != transport {
				return nil, fmt.Errorf("mcp server %q: conflicting type and transport", id)
			}
			cfg.Transport = transport
		}
		cfg.Workspace = ""
		cfg.Scope = ""
		cfg.BlockedByTrust = false
		if !serverIDPattern.MatchString(cfg.ID) {
			return nil, fmt.Errorf("invalid mcp server configuration: %s", id)
		}
		if cfg.ProtocolMode == "" {
			cfg.ProtocolMode = ModeLegacy
		}
		if err := validateConfig(cfg); err != nil {
			return nil, err
		}
		if err := validateTools(cfg); err != nil {
			return nil, err
		}
		configs[cfg.ID] = cfg
	}
	return configs, nil
}

// validateTools rejects a tools entry whose permission is not one this runtime can enforce, naming
// the server and the tool key so the configuration error points at the line to fix.
func validateTools(cfg Config) error {
	names := make([]string, 0, len(cfg.Tools))
	for name := range cfg.Tools {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("mcp server %q: tools keys must be non-empty tool names", cfg.ID)
		}
		switch cfg.Tools[name].Permission {
		case PermissionRead, PermissionWrite, PermissionExec:
		default:
			return fmt.Errorf("mcp server %q: tools[%q].permission must be one of read, write, exec", cfg.ID, name)
		}
	}
	return nil
}

func saveConfigFile(path string, configs map[string]Config) error {
	_, expected, e := readBoundedScopeDocument(path)
	if e != nil {
		return e
	}
	return saveConfigFileExpected(path, configs, expected)
}
func saveConfigFileExpected(path string, configs map[string]Config, expected string) error {
	p := safefs.NewPublication(path, expected, "")
	if strings.TrimSpace(path) == "" {
		return p.Rejected("target-name", errors.New("mcp config path is unavailable"))
	}
	servers := make(map[string]Config, len(configs))
	for id, cfg := range configs {
		cfg.Workspace = ""
		cfg.Scope = ""
		cfg.BlockedByTrust = false
		servers[id] = cfg
	}
	raw, err := json.MarshalIndent(ConfigFile{Servers: servers}, "", "  ")
	if err != nil {
		return p.Rejected("marshal", err)
	}
	raw = append(raw, '\n')
	if len(raw) > MaxConfigBytes {
		return p.Rejected("size", errors.New("mcp configuration exceeds runtime limit"))
	}
	p.Target = configDigest(raw)
	if handled, _, e := writeEnrolledScope(context.Background(), path, raw, expected); handled {
		return e
	}
	_, err = safefs.PublishDocument(p, raw)
	return err
}

// mutateConfigFileLocked holds the shared advisory file lock across read-current -> apply-delta ->
// atomic write so legacy UpsertScope/DeleteScope coordinate cleanly with Daemon SaveConfigFileCAS (Opus F05).
func mutateConfigFileLocked(path string, mutate func(disk map[string]Config) error) (map[string]Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	abs, err = scopeWriteTarget(abs)
	if err != nil {
		return nil, err
	}
	unlock, err := lockMCPConfigFile(abs)
	if err != nil {
		return nil, err
	}
	defer unlock()
	disk, expected, err := readBoundedScopeDocument(abs)
	if err != nil {
		return nil, err
	}
	if err := mutate(disk); err != nil {
		return nil, err
	}
	if err := saveConfigFileExpected(abs, disk, expected); err != nil {
		return nil, err
	}
	return disk, nil
}

func listingConfigs(configs map[string]Config, scope string, blocked bool) []Config {
	ids := make([]string, 0, len(configs))
	for id := range configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Config, 0, len(ids))
	for _, id := range ids {
		out = append(out, listingConfig(configs[id], scope, blocked))
	}
	return out
}

// listingConfig copies one configuration for a listing, without the fields that only describe the
// listing.
func listingConfig(cfg Config, scope string, blocked bool) Config {
	cfg.Workspace = ""
	cfg.Scope = scope
	cfg.BlockedByTrust = blocked
	return cfg
}

func instanceKey(workspace, id string) string {
	return filepath.Clean(workspace) + "\x00" + id
}

const agentToolPartLimit = 40

func agentToolName(serverID, toolName string) string {
	return AgentToolPrefix(serverID) + sanitizeToolPart(toolName, agentToolPartLimit)
}

// AgentToolPrefix is the namespace a server's tool names share: "mcp__<server>__". It lets a host turn a
// model-visible name back into a server and a tool name.
func AgentToolPrefix(serverID string) string {
	return "mcp__" + sanitizeToolPart(serverID, 16) + "__"
}

// AgentToolName is the model-visible name of a server tool, exported so a registry view can report the
// name a run would see without duplicating the rule.
func AgentToolName(serverID, toolName string) string { return agentToolName(serverID, toolName) }

func sanitizeToolPart(value string, maxLen int) string {
	if value == "" {
		return "tool"
	}
	// Calls check the entire namespace for collisions. Clean ASCII names
	// (including a truncated prefix) need no allocation during that scan.
	var b strings.Builder
	for i, r := range value {
		if b.Len() == 0 && i >= maxLen {
			return value[:maxLen]
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			if b.Len() == 0 {
				continue
			}
			b.WriteByte(byte(r))
		} else {
			if b.Len() == 0 {
				b.Grow(min(len(value), maxLen))
				b.WriteString(value[:i])
			}
			b.WriteByte('_')
		}
		if b.Len() == maxLen {
			return b.String()
		}
	}
	if b.Len() == 0 {
		return value
	}
	return b.String()
}

// catalogFingerprint identifies the definition a recorded catalog may serve, so a catalog recorded for
// one server definition is not reused for another. For every scope it covers the spawn- and
// connection-relevant part — what sameSpawnConfig compares to decide that a running process no longer
// describes its entry, minus the limits — with env and headers hashed as configured: an {env:NAME}
// reference, never the value it resolves to. For a project entry it also covers the exposure — the
// include list, the tools overrides, disabled and the session binding (which names tools the runtime
// calls itself) — because the project mcp.json is a file a run can write: an exposure edit that did not
// come through the registry withdraws the catalog until the host starts the server again, and one that
// did is re-recorded by rerecordCatalogs (ADR-0013, ADR-0021 D3).
// A global definition without env or headers keeps the fingerprint it had before they were covered.
func catalogFingerprint(cfg Config, scope string) string {
	digest := sha256.New()
	fmt.Fprintf(digest, "%s\x00%s\x00%s\x00%v\x00%v", cfg.transport(), cfg.Command, cfg.URL, cfg.Args, cfg.ProtocolMode)
	for _, section := range []struct {
		name   string
		values map[string]string
	}{{"env", cfg.Env}, {"headers", cfg.Headers}} {
		for _, key := range slices.Sorted(maps.Keys(section.values)) {
			fmt.Fprintf(digest, "\x00%s %q=%q", section.name, key, section.values[key])
		}
	}
	if scope == ScopeProject {
		fmt.Fprintf(digest, "\x00disabled %t", cfg.Disabled)
		if cfg.HostOnly {
			fmt.Fprint(digest, "\x00hostOnly true")
		}
		for _, name := range slices.Sorted(slices.Values(cfg.Include)) {
			fmt.Fprintf(digest, "\x00include %q", name)
		}
		for _, name := range slices.Sorted(maps.Keys(cfg.Tools)) {
			fmt.Fprintf(digest, "\x00tool %q=%q", name, cfg.Tools[name].Permission)
		}
		if session := cfg.Session; session != nil {
			fmt.Fprintf(digest, "\x00session %q %q %q %q %q", session.Argument, session.StartTool,
				session.SessionIDField, session.StopTool, session.StopArgument)
		}
	}
	return hex.EncodeToString(digest.Sum(nil))[:16]
}

// MissingCatalogs lists the enabled servers of a workspace whose tool catalog was never discovered, so
// a run can start exactly those and no other. A server that is disabled, blocked by trust or missing a
// requirement is not listed: it could not start anyway. It starts nothing.
func (r *Registry) MissingCatalogs(workspace string) []string {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return nil
	}
	states, err := r.States(workspace)
	if err != nil {
		return nil
	}
	var missing []string
	for _, state := range states {
		if state.Scope != ScopeGlobal || !state.Enabled || state.BlockedByTrust || !state.Requirements.Empty() {
			continue
		}
		if srv := r.tracked(workspace, state.ID); srv != nil {
			if _, source := srv.tools(); source != "" {
				continue
			}
			if srv.recentlyFailed() {
				continue
			}
		}
		missing = append(missing, state.ID)
	}
	sort.Strings(missing)
	return missing
}
