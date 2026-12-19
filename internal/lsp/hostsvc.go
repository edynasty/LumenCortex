package lsp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Host service lifecycle states. These are the exact wire states of the Host API 1.6 disk-LSP
// surface, derived from the manager's own server state — the adapter owns no lifecycle of its own.
const (
	HostStateStarting    = "starting"
	HostStateRunning     = "running"
	HostStateIdle        = "idle"
	HostStateStopping    = "stopping"
	HostStateStopped     = "stopped"
	HostStateUnavailable = "unavailable"
)

var (
	ErrHostServiceClosed = errors.New("lsp host service is closed")
	ErrUnknownLanguage   = errors.New("lsp language is not registered")
	ErrServerNotFound    = errors.New("lsp server instance not found")
	ErrServerBusy        = errors.New("lsp server has active holders")
	ErrGenerationStale   = errors.New("lsp server generation is stale")
	ErrNotReady          = errors.New("lsp server is not ready")
	ErrLanguageMismatch  = errors.New("lsp file does not map to this language")
)

// HostServerView is the stable snapshot of one host-managed language server instance.
type HostServerView struct {
	Language    string
	Name        string
	State       string
	Ready       bool
	Generation  uint64
	StartedAt   time.Time
	LastUsedAt  time.Time
	HasStarted  bool
	HasLastUsed bool
	Reason      string
}

func (v HostServerView) String() string {
	return fmt.Sprintf("%s gen=%d state=%s ready=%t", v.Language, v.Generation, v.State, v.Ready)
}

// SyncedDoc is one confirmed (version, digest) disk-sync binding of an exact server generation.
type SyncedDoc struct {
	Version int
	Digest  string
}

// HostService is the Host API 1.6 adapter over a Manager. It is a thin wrapper only: every
// operation resolves through the manager's own server registry under Manager.mu, shares the exact
// client a tool run would use, counts holders in the same busy counter that gates idle eviction
// and server-limit eviction, and never spawns a process of its own. No second server per language
// can ever exist because the manager keys exactly one server per language.
type HostService struct {
	m *Manager
}

// hostStateLocked derives the wire state of one server from manager-owned fields.
func hostStateLocked(srv *server) string {
	if srv.hostStopping {
		return HostStateStopping
	}
	if srv.client == nil {
		if srv.starting > 0 {
			return HostStateStarting
		}
		if srv.state == StateUnavailable {
			return HostStateUnavailable
		}
		return HostStateStopped
	}
	if srv.state == StateRunning {
		return HostStateRunning
	}
	return HostStateIdle
}

func hostViewLocked(srv *server) HostServerView {
	state := hostStateLocked(srv)
	v := HostServerView{
		Language:   srv.language,
		Name:       srv.def.Name,
		State:      state,
		Generation: srv.hostGeneration,
	}
	if state == HostStateRunning || state == HostStateIdle {
		v.Ready = true
	}
	if !srv.startedAt.IsZero() && srv.client != nil {
		v.StartedAt = srv.startedAt
		v.HasStarted = true
	}
	if !srv.lastUsedAt.IsZero() && srv.client != nil {
		v.LastUsedAt = srv.lastUsedAt
		v.HasLastUsed = true
	}
	return v
}

// Languages returns the registered language keys in catalog order.
func (s *HostService) Languages() []string {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return append([]string(nil), s.m.order...)
}

// Status is the attach-only inventory: it never starts a server, never probes a process and keeps
// registration order. Unstarted languages report their catalog entry only.
func (s *HostService) Status() []HostServerView {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	out := make([]HostServerView, 0, len(s.m.order))
	for _, language := range s.m.order {
		srv := s.m.byLanguage[language]
		if srv == nil {
			continue
		}
		out = append(out, hostViewLocked(srv))
	}
	return out
}

// serverFor returns the registered server of language or nil; the adapter never registers new
// languages — the catalog is fixed by Core configuration.
func (s *HostService) serverFor(language string) *server {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return s.m.byLanguage[language]
}

// AcquireReference holds one reference of an exact server generation so neither an explicit stop,
// idle eviction nor server-limit eviction can retire it underneath the holder. The reference is a
// busy count in the manager's own counter — the exact mechanism tool activity uses.
func (s *HostService) AcquireReference(language string, generation uint64) (release func(), err error) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	if s.m.closed {
		s.m.mu.Unlock()
		return nil, ErrHostServiceClosed
	}
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil || generation == 0 || srv.hostGeneration != generation {
		s.m.mu.Unlock()
		return nil, ErrServerNotFound
	}
	s.m.beginLocked(srv)
	s.m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() { s.m.end(srv) })
	}, nil
}

// beginLocked is begin under a caller-held m.mu.
func (m *Manager) beginLocked(srv *server) {
	srv.busy++
	srv.lastUsedAt = time.Now()
	if srv.client != nil {
		srv.state = StateRunning
	}
	m.signalHostWatchersLocked(srv)
}

// Start explicitly starts the server of one registered language through the manager's own start
// path: concurrent starts merge in the manager start gate, the server-limit and backoff policy
// apply unchanged, and exactly the same process a tool run would use serves the host. The start
// holds a busy reference for its duration so the new server is never idle-reaped mid-handshake.
func (s *HostService) Start(ctx context.Context, language string) (HostServerView, error) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	if s.m.closed {
		s.m.mu.Unlock()
		return HostServerView{}, ErrHostServiceClosed
	}
	srv := s.m.byLanguage[language]
	if srv == nil {
		s.m.mu.Unlock()
		return HostServerView{}, ErrUnknownLanguage
	}
	srv.hostAdmitting++
	s.m.mu.Unlock()

	client, err := s.m.client(ctx, srv, false, byHost)
	s.m.mu.Lock()
	srv.hostAdmitting--
	s.m.mu.Unlock()
	if err != nil {
		return HostServerView{}, err
	}
	// The client is installed; hold a short busy reference while reading the view so a concurrent
	// idle tick cannot transition it underneath the caller. The returned view is only ever of the
	// exact client this start admitted: a concurrently swapped client is a stale answer.
	s.m.mu.Lock()
	s.m.beginLocked(srv)
	if srv.client != client {
		s.m.mu.Unlock()
		s.m.end(srv)
		return HostServerView{}, ErrNotReady
	}
	// The exact client the host admits is host-managed from this moment — including one a run
	// started earlier that the host now shares — so the shutdown inventory counts it.
	srv.hostManaged = true
	v := hostViewLocked(srv)
	s.m.mu.Unlock()
	s.m.end(srv)
	return v, nil
}

// Stop ends exactly the pinned generation. Active holders (watches, syncs, diagnostics reads or
// tool calls) make the stop a conflict rather than killing the server out from under them. The
// client is detached under the manager mutex and closed outside it, and no start of the language
// may overlap the stop.
func (s *HostService) Stop(ctx context.Context, language string, generation uint64) (bool, error) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	srv := s.m.byLanguage[language]
	s.m.mu.Unlock()
	if srv == nil {
		return false, ErrUnknownLanguage
	}
	// Serialize against concurrent starts of this language: a start in flight completes first.
	select {
	case srv.startGate <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-srv.startGate }()

	s.m.mu.Lock()
	if s.m.closed {
		s.m.mu.Unlock()
		return false, ErrHostServiceClosed
	}
	if srv.client == nil {
		s.m.mu.Unlock()
		return false, ErrServerNotFound
	}
	if srv.hostGeneration != generation {
		s.m.mu.Unlock()
		return false, ErrGenerationStale
	}
	if srv.busy > 0 {
		s.m.mu.Unlock()
		return false, ErrServerBusy
	}
	client := srv.client
	// Detach under the mutex BEFORE closing: the exit watcher keys on srv.client identity, so a
	// deliberate host stop is never misreported as a crash (which would poison the restart
	// backoff), and the generation is invalidated exactly once, here.
	srv.hostStopping = true
	srv.client = nil
	srv.state = StateStopped
	srv.pid = 0
	srv.lastError = ""
	s.m.invalidateHostLocked(srv)
	if s.m.liveLocked() == 0 {
		s.m.stopTickerLocked()
	}
	s.m.retiring.Add(1)
	s.m.mu.Unlock()

	// A bounded graceful close: shutdown/exit, then kill. Host stops never hang the caller on a
	// wedged server beyond the manager's own close semantics.
	err := client.Close()

	s.m.mu.Lock()
	srv.hostStopping = false
	s.m.signalHostWatchersLocked(srv)
	s.m.mu.Unlock()
	s.m.noteReleaseError(err)
	s.m.retiring.Done()
	if err != nil {
		return false, err
	}
	return true, nil
}

// Ready returns the live client of exactly this generation for a synchronized operation, or a
// typed error when the target is absent, stale or unready. It never starts anything and the
// caller must hold a reference (AcquireReference) across its operation.
func (s *HostService) Ready(language string, generation uint64) (*Client, error) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil || generation == 0 || srv.hostGeneration != generation {
		return nil, ErrServerNotFound
	}
	state := hostStateLocked(srv)
	if state != HostStateRunning && state != HostStateIdle {
		return nil, ErrNotReady
	}
	srv.lastUsedAt = time.Now()
	return srv.client, nil
}

// LiveView returns the view of one exact language instance, or false when absent.
func (s *HostService) LiveView(language string, generation uint64) (HostServerView, bool) {
	view, _, ok := s.WatchSnapshot(language, generation)
	return view, ok
}

// LiveGeneration returns the generation of the currently live instance of language, or 0 when
// nothing is live. It never starts anything.
func (s *HostService) LiveGeneration(language string) uint64 {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil {
		return 0
	}
	return srv.hostGeneration
}

// RecordSync records one confirmed (path, version, digest) binding of an exact generation. A
// binding is recorded only after the exact controlled bytes reached the server. The cache is
// bounded per instance: total entries and total path bytes are capped under true LRU eviction —
// the least-recently-used binding drops out and becomes absent, never-published — a host syncs a
// bounded working set, and an unbounded cache is a memory vector.
func (s *HostService) RecordSync(language string, generation uint64, relPath string, version int, digest string) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil || srv.hostGeneration != generation {
		return
	}
	// A single path longer than the whole byte budget can never be cached.
	if len(relPath) > maxHostSyncPathBytes {
		return
	}
	if srv.hostSyncs == nil {
		srv.hostSyncs = map[string]hostSyncEntry{}
	}
	srv.hostSyncTick++
	srv.hostSyncs[relPath] = hostSyncEntry{SyncedDoc: SyncedDoc{Version: version, Digest: digest}, used: srv.hostSyncTick}
	// True LRU eviction under both bounds: entries beyond the cap or bytes beyond the budget
	// drop the least-recently-used binding; an evicted path is absent — never-published.
	total := hostSyncPathBytes(srv)
	for len(srv.hostSyncs) > maxHostSyncEntries || total > maxHostSyncPathBytes {
		victim, minUsed := "", uint64(0)
		first := true
		for p, e := range srv.hostSyncs {
			if first || e.used < minUsed {
				victim, minUsed, first = p, e.used, false
			}
		}
		total -= len(victim)
		delete(srv.hostSyncs, victim)
	}
	s.m.signalHostWatchersLocked(srv)
}

// hostSyncPathBytes totals the path bytes of one server's sync cache; caller holds m.mu.
func hostSyncPathBytes(srv *server) int {
	total := 0
	for p := range srv.hostSyncs {
		total += len(p)
	}
	return total
}

const (
	maxHostSyncEntries   = 256
	maxHostSyncPathBytes = 1 << 20
)

// SyncedVersion returns the confirmed binding of one exact generation and path.
func (s *HostService) SyncedVersion(language string, generation uint64, relPath string) (SyncedDoc, bool) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil || srv.hostGeneration != generation || srv.hostSyncs == nil {
		return SyncedDoc{}, false
	}
	d, ok := srv.hostSyncs[relPath]
	if ok {
		srv.hostSyncTick++
		d.used = srv.hostSyncTick
		srv.hostSyncs[relPath] = d
	}
	return d.SyncedDoc, ok
}

// InvalidateSync drops one path binding of an exact generation, e.g. when a tool edited the file
// underneath the host's confirmed bytes.
func (s *HostService) InvalidateSync(language string, generation uint64, relPath string) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.hostGeneration != generation || srv.hostSyncs == nil {
		return
	}
	delete(srv.hostSyncs, relPath)
	s.m.signalHostWatchersLocked(srv)
}

// WatchNotify returns a channel signaled whenever the watched generation's observable state may
// have changed: state transitions, sync records and lifecycle invalidation. The channel is a
// coalescing signal — at most one pending notification — never a queue.
func (s *HostService) WatchNotify(language string, generation uint64) <-chan struct{} {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	if srv.hostWatchers == nil {
		srv.hostWatchers = map[chan struct{}]uint64{}
	}
	ch := make(chan struct{}, 1)
	srv.hostWatchers[ch] = generation
	ch <- struct{}{} // an open watch observes the current state immediately
	return ch
}

// WatchSnapshot atomically captures the live view AND the monotone watch signal of one exact
// generation: a stream snapshotting both never observes a signal that does not belong to the
// view it is about to emit.
func (s *HostService) WatchSnapshot(language string, generation uint64) (HostServerView, uint64, bool) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil || srv.client == nil || generation == 0 || srv.hostGeneration != generation {
		return HostServerView{}, 0, false
	}
	return hostViewLocked(srv), srv.hostSignal, true
}

// WatchSequence returns the current monotone watch signal of the exact pinned generation, or 0
// when that generation no longer exists.
func (s *HostService) WatchSequence(language string, generation uint64) uint64 {
	_, signal, ok := s.WatchSnapshot(language, generation)
	if !ok {
		return 0
	}
	return signal
}

// Unwatch detaches one watcher channel previously returned by WatchNotify.
func (s *HostService) Unwatch(language string, ch <-chan struct{}) {
	language = strings.ToLower(strings.TrimSpace(language))
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil {
		return
	}
	for c := range srv.hostWatchers {
		if c == ch {
			delete(srv.hostWatchers, c)
		}
	}
}

// MapsFile reports whether relPath's extension belongs to language's registered file set: a host
// can never synchronize or read diagnostics of a file the server would not treat as its own.
func (s *HostService) MapsFile(language string, relPath string) bool {
	language = strings.ToLower(strings.TrimSpace(language))
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(relPath)))
	if ext == "" {
		return false
	}
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	srv := s.m.byLanguage[language]
	if srv == nil {
		return false
	}
	return srv.extensions[ext]
}

// Close is a no-op: the adapter owns no lifecycle. The manager's own Close — called by Engine
// teardown — stops every server, host-started or run-started alike.
func (s *HostService) Close() {}
