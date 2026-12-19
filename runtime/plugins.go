package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// Plugin platform (ADR-0012). Core owns registration, lifecycle, enablement, capability lookup and
// diagnostics. A plugin reaches Core only through pluginapi.Host; Core recovers a panic in any
// plugin call, marks that plugin failed and keeps running without it.

var (
	ErrPluginRegistryStarted = errors.New("plugin registry has already started")
	ErrPluginAPIVersion      = errors.New("unsupported plugin API version")
	ErrPluginCapability      = errors.New("unsupported plugin capability")
	ErrPluginNotFound        = errors.New("plugin not found")
	ErrPluginStateInvalid    = errors.New("plugin state file is invalid")
	ErrPluginStateConflict   = errors.New("plugin state file changed concurrently")
)

// ValidPluginID reports whether id matches Core's plugin manifest identifier grammar.
func ValidPluginID(id string) bool {
	return pluginIDPattern.MatchString(strings.TrimSpace(id))
}

// PluginStateDocument describes the global plugins.json desired-state document and its CAS digest.
type PluginStateDocument struct {
	Path     string
	Digest   string
	Disabled []string
}

// PluginStateFileName is the global file that records disabled plugins.
const PluginStateFileName = "plugins.json"

// maxPluginStateBytes bounds the plugin state file.
const maxPluginStateBytes = 64 << 10

// defaultPluginLifecycleTimeout bounds every plugin Start, Stop, ListSessions, and LoadSession call
// so a hung plugin cannot wedge Engine.Open, Engine.Close, or session import (PLUGIN-003).
const defaultPluginLifecycleTimeout = 10 * time.Second

var (
	pluginIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	pluginIconPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// knownCapabilities are the capabilities this Core understands. A manifest that declares another
// one was built for a different contract and is refused.
var knownCapabilities = map[string]bool{
	pluginapi.CapabilitySessionImport:       true,
	pluginapi.CapabilityEvents:              true,
	pluginapi.CapabilityBeforeSessionImport: true,
	pluginapi.CapabilityDeclarative:         true,
}

// PluginState is a plugin's lifecycle state.
type PluginState string

const (
	PluginRegistered PluginState = "registered"
	PluginRunning    PluginState = "running"
	PluginDraining   PluginState = "draining"
	PluginDisabled   PluginState = "disabled"
	PluginStopped    PluginState = "stopped"
	PluginFailed     PluginState = "failed"
)

// PluginInfo is one plugin as diagnostics show it.
type PluginInfo struct {
	Manifest pluginapi.Manifest `json:"manifest"`
	// Builtin plugins ship with Core; the others were supplied by the host through Options.Plugins.
	Builtin bool        `json:"builtin"`
	Enabled bool        `json:"enabled"`
	State   PluginState `json:"state"`
	// Error is the last start, stop, hook or panic failure; Failures counts them since Open.
	Error         string     `json:"error,omitempty"`
	Failures      int        `json:"failures,omitempty"`
	LastFailureAt *time.Time `json:"lastFailureAt,omitempty"`
	// ImportSource describes the source a session-import plugin provides.
	ImportSource *pluginapi.ImportSourceInfo `json:"importSource,omitempty"`
}

// PluginCatalog is every registered plugin, by id, with the enablement file they were read with.
type PluginCatalog struct {
	APIVersion int          `json:"apiVersion"`
	Plugins    []PluginInfo `json:"plugins"`
	StatePath  string       `json:"statePath,omitempty"`
	// StateError is set when the enablement file cannot be read; every plugin then counts as enabled
	// and changing enablement is refused until the file is fixed or removed.
	StateError string `json:"stateError,omitempty"`
}

type pluginEntry struct {
	plugin        pluginapi.Plugin
	manifest      pluginapi.Manifest
	builtin       bool
	source        *pluginapi.ImportSourceInfo
	state         PluginState
	lastErr       string
	failures      int
	lastFailureAt time.Time
	host          *pluginHost

	instanceGeneration uint64
	instanceCtx        context.Context
	withdraw           context.CancelFunc
	leasedHandles      int
	workers            int
	drain              *pluginDrain
	contributions      []pluginContribution
	dataEpoch          uint64
	snapshots          map[PluginActionRef]PluginDataSnapshot
}

// PluginRegistry owns deterministic registration and lifecycle of in-process extensions.
type PluginRegistry struct {
	mu                 sync.RWMutex
	lifecycleMu        sync.Mutex
	lifecycleTimeout   time.Duration
	plugins            map[string]*pluginEntry
	started            bool
	closed             bool
	observedGeneration uint64
	nextInstance       uint64
	statePath          string
	disabled           map[string]bool
	stateErr           error
	events             *eventBus
	hooks              *hookDispatcher
}

func (r *PluginRegistry) callTimeout() time.Duration {
	r.mu.RLock()
	d := r.lifecycleTimeout
	r.mu.RUnlock()
	if d <= 0 {
		return defaultPluginLifecycleTimeout
	}
	return d
}

// The caller's lease can end before an uncooperative in-process worker exits.
// Count the latter separately so neither Stop nor a new Start can race it.
func (r *PluginRegistry) runBounded(ctx context.Context, entry *pluginEntry, op string, fn func(context.Context) error) (err error, panicked bool, timedOut bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err, false, false
	}
	timeout := r.callTimeout()
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type callResult struct {
		err      error
		panicked bool
	}
	done := make(chan callResult, 1)
	r.mu.Lock()
	entry.workers++
	r.mu.Unlock()
	go func() {
		var p bool
		cerr := recoverCallReport(func() error {
			if err := callCtx.Err(); err != nil {
				return err
			}
			return fn(callCtx)
		}, &p)
		r.workerDone(entry)
		done <- callResult{err: cerr, panicked: p}
	}()

	var res callResult
	select {
	case res = <-done:
	case <-callCtx.Done():
	}
	// Cancellation wins even if a late result was also ready in the select.
	if err := callCtx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s timed out after %s: %w", op, timeout, err), false, true
		}
		return fmt.Errorf("%s cancelled: %w", op, err), false, false
	}
	return res.err, res.panicked, false
}

func (r *PluginRegistry) workerDone(entry *pluginEntry) {
	r.mu.Lock()
	entry.workers--
	entry.signalIdleLocked()
	r.mu.Unlock()
}

func newPluginRegistry(events *eventBus, hooks *hookDispatcher, statePath string) *PluginRegistry {
	r := &PluginRegistry{plugins: map[string]*pluginEntry{}, events: events, hooks: hooks, statePath: statePath}
	// Disjoint starting points across workspaces and reopens. Generations
	// identify instances; they are not credentials or an enablement store.
	r.nextInstance = rand.Uint64() >> 1
	hooks.onFailure = func(pluginID string, err error, panicked bool) {
		if panicked {
			r.fail(pluginID, err)
			return
		}
		r.noteFailure(pluginID, err)
	}
	return r
}

// ValidWP8PluginManifest is the WP8 read-projection validator: the manifest must already be
// acceptable to the registry, carry no trimming ambiguity, and its text fields must be safe
// to render. Unlike the registry validator this never mutates or normalizes.
func ValidWP8PluginManifest(m pluginapi.Manifest) bool {
	if _, err := validatePluginManifest(m); err != nil {
		return false
	}
	if m.ID != strings.TrimSpace(m.ID) || m.Name != strings.TrimSpace(m.Name) ||
		m.Version != strings.TrimSpace(m.Version) || m.Icon != strings.TrimSpace(m.Icon) {
		return false
	}
	if !pluginIDPattern.MatchString(m.ID) {
		return false
	}
	for _, value := range []string{m.Name, m.Version, m.Description, m.Icon} {
		if validatePluginTextField("field", value) != nil {
			return false
		}
	}
	return true
}

// ValidWP8PluginText reports whether manifest or import text is safe for a WP8 read
// projection: valid UTF-8 without control or format characters (including bidi overrides),
// no markup, no active URLs and no absolute filesystem paths, embedded or leading.
func ValidWP8PluginText(value string) bool {
	return validatePluginTextField("field", value) == nil
}

// validatePluginTextField rejects manifest text that could act as markup, a control sequence,
// or an active locator when a host renders it: control and format characters (including bidi
// overrides), angle brackets, URL schemes, and absolute filesystem paths.
func validatePluginTextField(name, value string) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", name)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("%s contains a control or format character", name)
		}
	}
	if strings.ContainsAny(value, "<>") {
		return fmt.Errorf("%s contains markup", name)
	}
	lower := strings.ToLower(value)
	for _, scheme := range []string{"http:", "https:", "javascript:", "data:", "file:"} {
		if strings.Contains(lower, scheme) {
			return fmt.Errorf("%s contains an active URL", name)
		}
	}
	for _, word := range strings.Fields(value) {
		if strings.HasPrefix(word, "/") || strings.HasPrefix(word, "\\") || (len(word) > 2 && word[1] == ':' && ((word[0] >= 'a' && word[0] <= 'z') || (word[0] >= 'A' && word[0] <= 'Z'))) {
			return fmt.Errorf("%s contains an absolute path", name)
		}
	}
	return nil
}

func validatePluginManifest(m pluginapi.Manifest) (pluginapi.Manifest, error) {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.Icon = strings.TrimSpace(m.Icon)
	if m.Icon != "" && !pluginIconPattern.MatchString(m.Icon) {
		return pluginapi.Manifest{}, fmt.Errorf("plugin %s: icon %q must match [a-z][a-z0-9-] and be at most 32 bytes", m.ID, m.Icon)
	}
	m.Capabilities = slices.Clone(m.Capabilities)
	if !pluginIDPattern.MatchString(m.ID) {
		return pluginapi.Manifest{}, fmt.Errorf("plugin id %q must match [a-z][a-z0-9._-] and be at most 64 bytes", m.ID)
	}
	if m.Name == "" || m.Version == "" {
		return pluginapi.Manifest{}, fmt.Errorf("plugin %s: name and version are required", m.ID)
	}
	if m.APIVersion != pluginapi.APIVersion {
		return pluginapi.Manifest{}, fmt.Errorf("%w: plugin %s requires %d, Core implements %d", ErrPluginAPIVersion, m.ID, m.APIVersion, pluginapi.APIVersion)
	}
	seen := make(map[string]bool, len(m.Capabilities))
	for i, capability := range m.Capabilities {
		capability = strings.TrimSpace(capability)
		m.Capabilities[i] = capability
		if !knownCapabilities[capability] {
			return pluginapi.Manifest{}, fmt.Errorf("%w %q in plugin %s", ErrPluginCapability, capability, m.ID)
		}
		if seen[capability] {
			return pluginapi.Manifest{}, fmt.Errorf("duplicate capability %q in plugin %s", capability, m.ID)
		}
		seen[capability] = true
	}
	sort.Strings(m.Capabilities)
	return m, nil
}

// Register adds a plugin before the registry starts. The manifest must be valid, the id unused,
// and every declared capability implemented by the value.
func (r *PluginRegistry) Register(plugin pluginapi.Plugin, builtin bool) error {
	if plugin == nil {
		return errors.New("plugin is required")
	}
	var manifest pluginapi.Manifest
	if err := recoverCall(func() error { manifest = plugin.Manifest(); return nil }); err != nil {
		return fmt.Errorf("plugin manifest: %w", err)
	}
	manifest, err := validatePluginManifest(manifest)
	if err != nil {
		return err
	}
	entry := &pluginEntry{plugin: plugin, manifest: manifest, builtin: builtin, state: PluginRegistered}
	if slices.Contains(manifest.Capabilities, pluginapi.CapabilityDeclarative) {
		if err := r.registerContributions(entry); err != nil {
			return err
		}
	}
	if slices.Contains(manifest.Capabilities, pluginapi.CapabilitySessionImport) {
		source, ok := plugin.(pluginapi.SessionImportSource)
		if !ok {
			return fmt.Errorf("plugin %s declares %s but does not implement pluginapi.SessionImportSource", manifest.ID, pluginapi.CapabilitySessionImport)
		}
		var info pluginapi.ImportSourceInfo
		if err := recoverCall(func() error { info = source.ImportSource(); return nil }); err != nil {
			return fmt.Errorf("plugin %s import source: %w", manifest.ID, err)
		}
		if !pluginIDPattern.MatchString(info.ID) || strings.TrimSpace(info.Name) == "" || info.Converter < 1 {
			return fmt.Errorf("plugin %s: import source needs an id matching [a-z][a-z0-9._-], a name and a converter version >= 1", manifest.ID)
		}
		entry.source = &info
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.closed {
		return ErrPluginRegistryStarted
	}
	if _, exists := r.plugins[manifest.ID]; exists {
		return fmt.Errorf("plugin already registered: %s", manifest.ID)
	}
	if entry.source != nil {
		for _, other := range r.plugins {
			if other.source != nil && other.source.ID == entry.source.ID {
				return fmt.Errorf("plugin %s: import source %q is already provided by %s", manifest.ID, entry.source.ID, other.manifest.ID)
			}
		}
	}
	r.plugins[manifest.ID] = entry
	return nil
}

// StartAll reads the enablement file and starts every enabled plugin in id order. A plugin that
// fails to start is marked failed and the others still start: one broken extension never stops
// Core from opening.
func (r *PluginRegistry) StartAll(ctx context.Context) {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.mu.Lock()
	if r.started || r.closed {
		r.mu.Unlock()
		return
	}
	r.started = true
	r.disabled, r.stateErr = readPluginState(r.statePath)
	r.observedGeneration++
	ids := r.sortedIDsLocked()
	r.mu.Unlock()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		r.mu.RLock()
		disabled := r.disabled[id]
		r.mu.RUnlock()
		if disabled {
			r.setState(id, PluginDisabled)
			continue
		}
		_ = r.start(ctx, id)
	}
}

// start runs one plugin's Start with a fresh host. The caller holds lifecycleMu.
func (r *PluginRegistry) start(ctx context.Context, id string) error {
	r.mu.RLock()
	entry := r.plugins[id]
	busy := entry.workers != 0 || entry.leasedHandles != 0 || entry.drain != nil
	r.mu.RUnlock()
	if busy {
		return ErrPluginBusy
	}
	capabilities := make(map[string]bool, len(entry.manifest.Capabilities))
	for _, capability := range entry.manifest.Capabilities {
		capabilities[capability] = true
	}
	host := &pluginHost{pluginID: id, capabilities: capabilities, events: r.events, registry: r}
	if err, _, _ := r.runBounded(ctx, entry, "start", func(callCtx context.Context) error {
		return entry.plugin.Start(callCtx, host)
	}); err != nil {
		host.close()
		r.hooks.removePlugin(id)
		r.fail(id, fmt.Errorf("start: %w", err))
		return fmt.Errorf("start plugin %s: %w", id, err)
	}
	r.mu.Lock()
	entry.host = host
	r.advanceInstanceLocked(entry)
	entry.instanceCtx, entry.withdraw = context.WithCancel(context.Background())
	entry.state = PluginRunning
	r.mu.Unlock()
	return nil
}

// stop withdraws this instance before any wait or callback. A pending
// disable must not block reconciliation of other plugins or Engines.
func (r *PluginRegistry) stop(ctx context.Context, id string, next PluginState) error {
	r.mu.Lock()
	entry := r.plugins[id]
	if entry.state != PluginRunning {
		r.mu.Unlock()
		return nil
	}
	host := entry.host
	entry.host = nil
	entry.state = PluginDraining
	r.advanceInstanceLocked(entry)
	var drain *pluginDrain
	if entry.leasedHandles != 0 || entry.workers != 0 {
		drain = &pluginDrain{idle: make(chan struct{}), done: make(chan struct{})}
		entry.drain = drain
	}
	r.mu.Unlock()
	if host != nil {
		host.close()
	}
	r.hooks.removePlugin(id)
	if drain != nil {
		go r.finishDrain(entry, drain, r.callTimeout())
		return nil
	}
	return r.finishStop(ctx, entry, next)
}

func (r *PluginRegistry) finishStop(ctx context.Context, entry *pluginEntry, next PluginState) error {
	id := entry.manifest.ID
	if err, _, _ := r.runBounded(ctx, entry, "stop", func(callCtx context.Context) error {
		return entry.plugin.Stop(callCtx)
	}); err != nil {
		r.fail(id, fmt.Errorf("stop: %w", err))
		return fmt.Errorf("stop plugin %s: %w", id, err)
	}
	r.setState(id, next)
	return nil
}

// StopAll stops running plugins in reverse id order.
func (r *PluginRegistry) StopAll(ctx context.Context) error {
	r.lifecycleMu.Lock()
	r.mu.Lock()
	r.closed = true
	ids := r.sortedIDsLocked()
	r.mu.Unlock()
	var joined error
	var drains []*pluginDrain
	for i := len(ids) - 1; i >= 0; i-- {
		joined = errors.Join(joined, r.stop(ctx, ids[i], PluginStopped))
		r.mu.RLock()
		if drain := r.plugins[ids[i]].drain; drain != nil {
			drains = append(drains, drain)
		}
		r.mu.RUnlock()
	}
	r.lifecycleMu.Unlock()
	for _, drain := range drains {
		select {
		case <-drain.done:
			joined = errors.Join(joined, drain.err)
		case <-ctx.Done():
			return errors.Join(joined, ctx.Err())
		}
	}
	// A previous drain may already have timed out and cleared its handle.
	// Failure withdraws the plugin but cannot kill an in-process worker.
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, entry := range r.plugins {
		if entry.workers != 0 || entry.leasedHandles != 0 || entry.drain != nil {
			return errors.Join(joined, ErrPluginBusy)
		}
	}
	return joined
}

// SetEnabled records the plugin's enablement in the global state file and applies it now: an
// enabled plugin is started (a start failure is returned and the plugin stays enabled but failed,
// so the next Open retries it), a disabled one is stopped.
// Opus F05: coordinates writes via the same advisory file lock used by SavePluginStateCAS, reading
// current disk state under the lock and applying only this plugin's delta so concurrent CLI/Daemon
// writers never suffer lost updates.
func (r *PluginRegistry) SetEnabled(ctx context.Context, id string, enabled bool) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	if r.closed {
		return errPluginClosed
	}
	r.mu.RLock()
	entry := r.plugins[id]
	if entry == nil {
		r.mu.RUnlock()
		return fmt.Errorf("%w: %s", ErrPluginNotFound, id)
	}
	if r.stateErr != nil {
		stateErr := r.stateErr
		r.mu.RUnlock()
		return fmt.Errorf("%w: %v", ErrPluginStateInvalid, stateErr)
	}
	statePath := r.statePath
	r.mu.RUnlock()

	var disabled map[string]bool
	if statePath != "" {
		abs, err := filepath.Abs(statePath)
		if err != nil {
			return err
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		unlock, err := lockPluginStateFile(abs)
		if err != nil {
			return err
		}
		diskDisabled, rerr := readPluginState(abs)
		if rerr != nil {
			unlock()
			return rerr
		}
		if enabled {
			delete(diskDisabled, id)
		} else {
			diskDisabled[id] = true
		}
		_, werr := writePluginStateAtomic(abs, diskDisabled)
		unlock()
		if werr != nil {
			return werr
		}
		disabled = diskDisabled
	}

	r.mu.Lock()
	if disabled == nil {
		disabled = make(map[string]bool, len(r.disabled)+1)
		for k, v := range r.disabled {
			disabled[k] = v
		}
		if enabled {
			delete(disabled, id)
		} else {
			disabled[id] = true
		}
	}
	r.disabled = disabled
	r.observedGeneration++
	r.mu.Unlock()
	return r.reconcilePlugin(ctx, id)
}

// ReconcileDesired applies an already-persisted desired disabled map to this PluginRegistry WITHOUT
// writing plugins.json. Used by the HP-P2 single-writer daemon coordinator so plugins.json is
// written once under CAS and every open workspace Engine reconciles its own live plugins.
func (r *PluginRegistry) ReconcileDesired(ctx context.Context, disabled map[string]bool) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	if r.closed {
		return errPluginClosed
	}

	r.mu.Lock()
	r.disabled = maps.Clone(disabled)
	if r.disabled == nil {
		r.disabled = map[string]bool{}
	}
	r.stateErr = nil
	r.observedGeneration++
	ids := r.sortedIDsLocked()
	r.mu.Unlock()

	var joined error
	for _, id := range ids {
		joined = errors.Join(joined, r.reconcilePlugin(ctx, id))
	}
	return errors.Join(joined, ctx.Err())
}

func (r *PluginRegistry) reconcilePlugin(ctx context.Context, id string) error {
	r.mu.RLock()
	entry := r.plugins[id]
	state, disabled := entry.state, r.disabled[id]
	draining := entry.drain != nil
	busy := entry.workers != 0 || entry.leasedHandles != 0
	r.mu.RUnlock()
	switch {
	case draining:
		// The drain owner applies the latest desired state after Stop.
		return nil
	case disabled && state == PluginRunning:
		return r.stop(ctx, id, PluginDisabled)
	case state != PluginRunning && busy:
		return ErrPluginBusy
	case disabled:
		r.setState(id, PluginDisabled)
	case state != PluginRunning && ctx.Err() == nil:
		return r.start(ctx, id)
	}
	return ctx.Err()
}

func (r *PluginRegistry) setState(id string, state PluginState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if entry := r.plugins[id]; entry != nil {
		entry.state = state
	}
}

// fail records a plugin failure, marks the plugin failed, drops what its host registered and
// publishes plugin.failed. Stop is not called: the plugin is assumed broken.
func (r *PluginRegistry) fail(id string, err error) {
	r.mu.Lock()
	entry := r.plugins[id]
	if entry == nil || (entry.state == PluginFailed && entry.drain != nil) {
		r.mu.Unlock()
		return
	}
	if entry.state == PluginRunning {
		r.advanceInstanceLocked(entry)
	}
	entry.state = PluginFailed
	entry.lastErr = err.Error()
	entry.failures++
	entry.lastFailureAt = time.Now().UTC()
	host := entry.host
	entry.host = nil
	r.mu.Unlock()
	// A failed plugin keeps nothing registered: its subscriptions close and its hooks stop running.
	if host != nil {
		host.close()
	}
	r.hooks.removePlugin(id)
	r.publishFailure(id, err)
}

// noteFailure records a failure that leaves the plugin running (a fail-open hook error).
func (r *PluginRegistry) noteFailure(id string, err error) {
	r.mu.Lock()
	if entry := r.plugins[id]; entry != nil {
		entry.lastErr = err.Error()
		entry.failures++
		entry.lastFailureAt = time.Now().UTC()
	}
	r.mu.Unlock()
}

func (r *PluginRegistry) publishFailure(id string, err error) {
	if r.events != nil {
		r.events.publish("plugin.failed", "", map[string]any{"pluginId": id, "error": err.Error()})
	}
}

func (r *PluginRegistry) sortedIDsLocked() []string {
	ids := make([]string, 0, len(r.plugins))
	for id := range r.plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Catalog lists every registered plugin by id.
func (r *PluginRegistry) Catalog() PluginCatalog {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := PluginCatalog{APIVersion: pluginapi.APIVersion, Plugins: []PluginInfo{}, StatePath: r.statePath}
	if r.stateErr != nil {
		out.StateError = r.stateErr.Error()
	}
	for _, id := range r.sortedIDsLocked() {
		entry := r.plugins[id]
		manifest := entry.manifest
		manifest.Capabilities = slices.Clone(manifest.Capabilities)
		info := PluginInfo{
			Manifest: manifest, Builtin: entry.builtin, Enabled: !r.disabled[id], State: entry.state,
			Error: entry.lastErr, Failures: entry.failures,
		}
		if !entry.lastFailureAt.IsZero() {
			at := entry.lastFailureAt
			info.LastFailureAt = &at
		}
		if entry.source != nil {
			source := *entry.source
			info.ImportSource = &source
		}
		out.Plugins = append(out.Plugins, info)
	}
	return out
}

// importSources returns the running session import sources by source id order.
func (r *PluginRegistry) importSources() []registeredSource {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []registeredSource
	for _, id := range r.sortedIDsLocked() {
		entry := r.plugins[id]
		if !r.runningLocked(entry) || entry.source == nil {
			continue
		}
		out = append(out, registeredSource{pluginID: id, info: *entry.source, source: entry.plugin.(pluginapi.SessionImportSource)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].info.ID < out[j].info.ID })
	return out
}

type registeredSource struct {
	pluginID string
	info     pluginapi.ImportSourceInfo
	source   pluginapi.SessionImportSource
}

// call runs fn, a call into plugin code, turning a panic into an error that marks the plugin failed.
func (r *PluginRegistry) call(pluginID string, fn func() error) error {
	var panicked bool
	err := recoverCallReport(fn, &panicked)
	if panicked {
		r.fail(pluginID, err)
	}
	return err
}

// callBounded runs one context-bound plugin call (such as ListSessions/LoadSession) under the
// registry's per-call timeout, marking the plugin failed on panic or deadline timeout (PLUGIN-003).
// Opus O06: fails fast without spawning additional goroutines once a plugin has transitioned to
// PluginFailed (bounding uncooperative in-process goroutines to <= 1 per hung plugin until HP-P4
// out-of-process isolation; Go cannot forcibly kill an uncooperative in-process goroutine).
func (r *PluginRegistry) callBounded(ctx context.Context, pluginID, op string, fn func(context.Context) error) error {
	r.mu.Lock()
	lease, err := r.leaseLocked(r.plugins[pluginID])
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return lease.call(ctx, op, false, fn)
}

func recoverCall(fn func() error) error {
	var panicked bool
	return recoverCallReport(fn, &panicked)
}

func recoverCallReport(fn func() error, panicked *bool) (err error) {
	defer func() {
		if v := recover(); v != nil {
			*panicked = true
			err = fmt.Errorf("plugin panic: %v", v)
		}
	}()
	return fn()
}

type pluginStateFile struct {
	Version  int      `json:"version"`
	Disabled []string `json:"disabled"`
}

func readPluginState(path string) (map[string]bool, error) {
	disabled := map[string]bool{}
	if path == "" {
		return disabled, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return disabled, nil
	}
	if err != nil {
		return disabled, err
	}
	if len(raw) > maxPluginStateBytes {
		return disabled, fmt.Errorf("%s exceeds %d bytes", path, maxPluginStateBytes)
	}
	var file pluginStateFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return disabled, fmt.Errorf("%s: %w", path, err)
	}
	if file.Version != 1 {
		return disabled, fmt.Errorf("%s: unsupported version %d", path, file.Version)
	}
	for _, id := range file.Disabled {
		disabled[id] = true
	}
	return disabled, nil
}

func writePluginState(path string, disabled map[string]bool) error {
	_, err := writePluginStateAtomic(path, disabled)
	return err
}

func writePluginStateAtomic(path string, disabled map[string]bool) (string, error) {
	if path == "" {
		return "", errors.New("plugin state path is unavailable")
	}
	file := pluginStateFile{Version: 1, Disabled: []string{}}
	for id, off := range disabled {
		if off {
			file.Disabled = append(file.Disabled, id)
		}
	}
	sort.Strings(file.Disabled)
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".plugins.json.tmp-*")
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return "", err
	}
	if _, err := tmp.Write(raw); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	committed = true
	return config.Digest(raw), nil
}

// ReadPluginStateDocument reads plugins.json and returns its sorted disabled plugin list and CAS digest.
// A missing file returns an empty document with an empty digest.
func ReadPluginStateDocument(path string) (PluginStateDocument, error) {
	doc := PluginStateDocument{Path: path, Disabled: []string{}}
	if strings.TrimSpace(path) == "" {
		return doc, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return PluginStateDocument{}, err
	}
	if len(raw) > maxPluginStateBytes {
		return PluginStateDocument{}, fmt.Errorf("%w: %s exceeds %d bytes", ErrPluginStateInvalid, path, maxPluginStateBytes)
	}
	var file pluginStateFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return PluginStateDocument{}, fmt.Errorf("%w: %v", ErrPluginStateInvalid, err)
	}
	if file.Version != 1 {
		return PluginStateDocument{}, fmt.Errorf("%w: unsupported version %d", ErrPluginStateInvalid, file.Version)
	}
	doc.Digest = config.Digest(raw)
	seen := make(map[string]bool, len(file.Disabled))
	for _, id := range file.Disabled {
		if !seen[id] {
			seen[id] = true
			doc.Disabled = append(doc.Disabled, id)
		}
	}
	sort.Strings(doc.Disabled)
	return doc, nil
}

// SavePluginStateCAS atomically updates one plugin's desired enabled state in plugins.json under an
// advisory file lock and optimistic CAS digest check (HP-P2 C7 single-writer coordinator).
func SavePluginStateCAS(path, pluginID string, enabled bool, expectedDigest string) (string, map[string]bool, error) {
	pluginID = strings.TrimSpace(pluginID)
	if !ValidPluginID(pluginID) {
		return "", nil, fmt.Errorf("invalid plugin id %q", pluginID)
	}
	if strings.TrimSpace(path) == "" {
		return "", nil, errors.New("plugin state path is unavailable")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	unlock, err := lockPluginStateFile(abs)
	if err != nil {
		return "", nil, err
	}
	defer unlock()

	doc, err := ReadPluginStateDocument(abs)
	if err != nil {
		return "", nil, err
	}
	if doc.Digest != expectedDigest {
		return "", nil, ErrPluginStateConflict
	}
	disabled := make(map[string]bool, len(doc.Disabled)+1)
	for _, id := range doc.Disabled {
		disabled[id] = true
	}
	if enabled {
		delete(disabled, pluginID)
	} else {
		disabled[pluginID] = true
	}
	newDigest, err := writePluginStateAtomic(abs, disabled)
	if err != nil {
		return "", nil, err
	}
	return newDigest, disabled, nil
}

func lockPluginStateFile(path string) (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("plugin state lock: %w", err)
	}
	sum := sha256.Sum256([]byte("plugins:" + path))
	dir := filepath.Join(cache, "lumencortex", "plugin-locks")
	id := hex.EncodeToString(sum[:16])
	deadline := time.Now().Add(5 * time.Second)
	for {
		l, err := runlock.TryAcquire(dir, id)
		if err == nil {
			return func() { _ = l.Release() }, nil
		}
		if !errors.Is(err, runlock.ErrHeld) {
			return nil, fmt.Errorf("plugin state lock: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("plugin state lock: %s is busy", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// pluginHost is the Host one started plugin receives; it is closed when the plugin stops.
type pluginHost struct {
	pluginID     string
	capabilities map[string]bool
	events       *eventBus
	registry     *PluginRegistry
	mu           sync.Mutex
	closed       bool
	cleanups     []func()
}

func (h *pluginHost) SubscribeEvents(buffer int) (<-chan Event, func(), error) {
	if !h.capabilities[pluginapi.CapabilityEvents] {
		return nil, func() {}, fmt.Errorf("plugin %s did not declare capability %s", h.pluginID, pluginapi.CapabilityEvents)
	}
	closedStream := func() (<-chan Event, func(), error) {
		ch := make(chan Event)
		close(ch)
		return ch, func() {}, nil
	}
	if h.events == nil {
		return closedStream()
	}
	ch, cancel := h.events.subscribe(buffer)
	var once sync.Once
	stop := func() { once.Do(cancel) }
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		stop()
		return closedStream()
	}
	h.cleanups = append(h.cleanups, stop)
	return ch, stop, nil
}

func (h *pluginHost) RegisterBeforeSessionImportHook(hook pluginapi.BeforeSessionImportHook) error {
	if !h.capabilities[pluginapi.CapabilityBeforeSessionImport] {
		return fmt.Errorf("plugin %s did not declare capability %s", h.pluginID, pluginapi.CapabilityBeforeSessionImport)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("plugin host is closed")
	}
	return h.registry.hooks.registerBeforeSessionImport(h, hook)
}

func (h *pluginHost) close() {
	h.mu.Lock()
	h.closed = true
	cleanups := h.cleanups
	h.cleanups = nil
	h.mu.Unlock()
	for _, cleanup := range cleanups {
		cleanup()
	}
}

type beforeSessionImportEntry struct {
	*pluginHost
	sequence uint64
	hook     pluginapi.BeforeSessionImportHook
}

// hookDispatcher runs the explicit hook points. Failures are reported to onFailure (the registry)
// and published as plugin.hook.failed with no error text from the request.
type hookDispatcher struct {
	mu        sync.RWMutex
	nextSeq   uint64
	hooks     []beforeSessionImportEntry
	events    *eventBus
	onFailure func(pluginID string, err error, panicked bool)
}

func newHookDispatcher(events *eventBus) *hookDispatcher {
	return &hookDispatcher{events: events}
}

func (d *hookDispatcher) registerBeforeSessionImport(host *pluginHost, hook pluginapi.BeforeSessionImportHook) error {
	if hook.Handle == nil {
		return errors.New("hook handler is required")
	}
	if hook.Timeout <= 0 {
		hook.Timeout = pluginapi.DefaultHookTimeout
	}
	if hook.Timeout > pluginapi.MaxHookTimeout {
		return fmt.Errorf("hook timeout cannot exceed %s", pluginapi.MaxHookTimeout)
	}
	if hook.Policy != pluginapi.HookFailClosed && hook.Policy != pluginapi.HookFailOpen {
		return errors.New("hook failure policy must be fail-closed or fail-open")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextSeq++
	d.hooks = append(d.hooks, beforeSessionImportEntry{pluginHost: host, sequence: d.nextSeq, hook: hook})
	return nil
}

func (d *hookDispatcher) removePlugin(pluginID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hooks = slices.DeleteFunc(d.hooks, func(h beforeSessionImportEntry) bool { return h.pluginID == pluginID })
}

// beforeSessionImport runs the hooks in order. A fail-closed failure refuses the import; a
// fail-open one is recorded and the next hook runs. Caller cancellation always aborts. A hook that
// ignores its context keeps running in its goroutine after the timeout: in-process code cannot be
// killed.
func (d *hookDispatcher) beforeSessionImport(ctx context.Context, request pluginapi.BeforeSessionImportRequest) error {
	d.mu.RLock()
	hooks := slices.Clone(d.hooks)
	d.mu.RUnlock()
	sort.SliceStable(hooks, func(i, j int) bool {
		a, b := hooks[i], hooks[j]
		if a.hook.Priority != b.hook.Priority {
			return a.hook.Priority < b.hook.Priority
		}
		if a.pluginID != b.pluginID {
			return a.pluginID < b.pluginID
		}
		return a.sequence < b.sequence
	})
	for _, entry := range hooks {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A copied hook can outlive its registration. Pin this exact instance
		// before launching the callback, and count it until the goroutine
		// returns, even if the caller has already timed out or canceled.
		r := entry.registry
		r.mu.Lock()
		owner := r.plugins[entry.pluginID]
		if owner.host != entry.pluginHost || !r.runningLocked(owner) {
			r.mu.Unlock()
			return ErrPluginStale
		}
		owner.workers++
		r.mu.Unlock()
		hookCtx, cancel := context.WithTimeout(ctx, entry.hook.Timeout)
		type outcome struct {
			err      error
			panicked bool
		}
		done := make(chan outcome, 1)
		go func(handle func(context.Context, pluginapi.BeforeSessionImportRequest) error) {
			var o outcome
			o.err = recoverCallReport(func() error { return handle(hookCtx, request) }, &o.panicked)
			r.workerDone(owner)
			done <- o
		}(entry.hook.Handle)
		var result outcome
		select {
		case result = <-done:
		case <-hookCtx.Done():
			result.err = hookCtx.Err()
		}
		cancel()
		if result.err == nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		timedOut := errors.Is(result.err, context.DeadlineExceeded)
		// An error a fail-closed hook returns in time is its decision, not a failure.
		refused := entry.hook.Policy == pluginapi.HookFailClosed && !timedOut && !result.panicked
		if !refused {
			if d.onFailure != nil {
				d.onFailure(entry.pluginID, fmt.Errorf("before-session-import hook: %w", result.err), result.panicked)
			}
			if d.events != nil {
				d.events.publish("plugin.hook.failed", "", map[string]any{
					"pluginId": entry.pluginID, "hook": "before_session_import", "policy": entry.hook.Policy,
					"timedOut": timedOut, "panicked": result.panicked,
				})
			}
		}
		if entry.hook.Policy == pluginapi.HookFailClosed {
			return fmt.Errorf("plugin %s refused the import: %w", entry.pluginID, result.err)
		}
	}
	return nil
}
