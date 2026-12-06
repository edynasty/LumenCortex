package hostclient

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

const (
	// DefaultRevalidationInterval is the HP-11 periodic authoritative cross-engine revalidation cadence.
	DefaultRevalidationInterval = 5 * time.Second
	// DefaultMaxWatchedPerCycle bounds how many watched resources one revalidation cycle probes.
	DefaultMaxWatchedPerCycle = 32
	// DefaultMaxListPagesPerCycle bounds how many pages a workspace membership scan reads per cycle.
	DefaultMaxListPagesPerCycle = 4
)

// MembershipSnapshot captures the observed session membership and opaque resourceRevisions of one workspace.
type MembershipSnapshot struct {
	// Revisions maps sessionID -> opaque SessionView.ResourceRevision.
	Revisions map[string]string
	// Truncated is true when the scan stopped early due to MaxListPagesPerCycle; when truncated,
	// missing IDs are NOT treated as deleted to avoid false removals.
	Truncated bool
}

// MembershipDiff describes additions, removals, and opaque revision changes discovered during
// periodic or triggered cross-engine list-membership revalidation.
type MembershipDiff struct {
	Added   []string
	Removed []string
	Changed []string
}

// Empty reports whether no membership differences were detected.
func (d MembershipDiff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0
}

// ListMembershipFunc reads up to maxPages of session list membership for workspaceID.
type ListMembershipFunc func(ctx context.Context, workspaceID string, maxPages int) (MembershipSnapshot, error)

// MembershipDiffFunc applies discovered session-list additions, removals, and changes.
type MembershipDiffFunc func(ctx context.Context, workspaceID string, diff MembershipDiff, snapshot MembershipSnapshot) error

// RevalidatorConfig configures the HP-11 budgeted periodic cross-engine revalidator.
type RevalidatorConfig struct {
	Interval             time.Duration
	MaxWatchedPerCycle   int
	MaxListPagesPerCycle int

	Reconciler       *Reconciler
	ListMembership   ListMembershipFunc
	OnMembershipDiff MembershipDiffFunc
	OnAuthError      func(err error)
}

// RevalidatorStats exposes live observability counters for periodic and triggered revalidation.
type RevalidatorStats struct {
	Cycles            int64
	ReconnectTriggers int64
	RefocusTriggers   int64
	WatchedChecked    int64
	MembershipChecks  int64
	MembershipDiffs   int64
	AuthHalted        bool
}

// Revalidator executes budgeted periodic cross-engine revalidation (default 5s) plus coalesced
// immediate reconnect/refocus checks across watched resources and workspace list membership (HP-11).
// Because another local Engine can write directly to SQLite without emitting events on the daemon's
// in-memory bus, bus silence never implies unchanged state.
type Revalidator struct {
	cfg RevalidatorConfig

	mu             sync.Mutex
	watched        []ResourceKey
	watchedSet     map[ResourceKey]struct{}
	watchCursor    int
	workspaces     map[string]struct{}
	lastMembership map[string]MembershipSnapshot
	started        bool
	stopped        bool
	authHalted     bool
	stats          RevalidatorStats

	cycleMu sync.Mutex
	trigger chan struct{}
	stopCh  chan struct{}
	doneCh  chan struct{}
	cancel  context.CancelFunc
}

// NewRevalidator constructs a Revalidator with bounded HP-11 defaults.
func NewRevalidator(cfg RevalidatorConfig) *Revalidator {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultRevalidationInterval
	}
	if cfg.MaxWatchedPerCycle <= 0 {
		cfg.MaxWatchedPerCycle = DefaultMaxWatchedPerCycle
	}
	if cfg.MaxListPagesPerCycle <= 0 {
		cfg.MaxListPagesPerCycle = DefaultMaxListPagesPerCycle
	}
	return &Revalidator{
		cfg:            cfg,
		watchedSet:     map[ResourceKey]struct{}{},
		workspaces:     map[string]struct{}{},
		lastMembership: map[string]MembershipSnapshot{},
		trigger:        make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
	}
}

// Watch registers a resource key for budgeted periodic and triggered revalidation.
func (v *Revalidator) Watch(key ResourceKey) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.watchedSet[key]; exists {
		return
	}
	v.watchedSet[key] = struct{}{}
	v.watched = append(v.watched, key)
}

// Unwatch removes a resource key from periodic revalidation.
func (v *Revalidator) Unwatch(key ResourceKey) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.watchedSet[key]; !exists {
		return
	}
	delete(v.watchedSet, key)
	for i, k := range v.watched {
		if k == key {
			v.watched = slices.Delete(v.watched, i, i+1)
			if v.watchCursor > i {
				v.watchCursor--
			}
			break
		}
	}
}

// WatchWorkspace registers a workspace for periodic session-list membership revalidation.
func (v *Revalidator) WatchWorkspace(workspaceID string) {
	if workspaceID == "" {
		return
	}
	v.mu.Lock()
	v.workspaces[workspaceID] = struct{}{}
	v.mu.Unlock()
}

// UnwatchWorkspace stops list-membership revalidation for workspaceID and clears cached membership.
func (v *Revalidator) UnwatchWorkspace(workspaceID string) {
	v.mu.Lock()
	delete(v.workspaces, workspaceID)
	delete(v.lastMembership, workspaceID)
	v.mu.Unlock()
}

// Start launches the periodic revalidation goroutine. Safe to call at most once.
func (v *Revalidator) Start(ctx context.Context) {
	v.mu.Lock()
	if v.started || v.stopped {
		v.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	v.started = true
	v.cancel = cancel
	v.mu.Unlock()

	go v.loop(runCtx)
}

// Stop terminates the background revalidation loop and waits until it exits cleanly.
func (v *Revalidator) Stop() {
	v.mu.Lock()
	if v.stopped {
		v.mu.Unlock()
		return
	}
	v.stopped = true
	started := v.started
	cancel := v.cancel
	close(v.stopCh)
	v.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if started {
		<-v.doneCh
	}
}

// TriggerReconnect schedules a coalesced immediate revalidation pass after transport reconnect.
func (v *Revalidator) TriggerReconnect() {
	v.mu.Lock()
	v.stats.ReconnectTriggers++
	v.mu.Unlock()
	v.signalTrigger()
}

// TriggerRefocus schedules a coalesced immediate revalidation pass when the client regains focus.
func (v *Revalidator) TriggerRefocus() {
	v.mu.Lock()
	v.stats.RefocusTriggers++
	v.mu.Unlock()
	v.signalTrigger()
}

func (v *Revalidator) signalTrigger() {
	select {
	case v.trigger <- struct{}{}:
	default:
	}
}

// Stats returns a snapshot of revalidation counters.
func (v *Revalidator) Stats() RevalidatorStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.stats
	st.AuthHalted = v.authHalted
	return st
}

func (v *Revalidator) loop(ctx context.Context) {
	defer close(v.doneCh)
	ticker := time.NewTicker(v.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-v.stopCh:
			return
		case <-ticker.C:
			if v.isAuthHalted() {
				return
			}
			_, _ = v.RevalidateNow(ctx)
			if v.isAuthHalted() {
				return
			}
		case <-v.trigger:
			if v.isAuthHalted() {
				return
			}
			_, _ = v.RevalidateNow(ctx)
			if v.isAuthHalted() {
				return
			}
		}
	}
}

func (v *Revalidator) isAuthHalted() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.authHalted
}

// RevalidateNow runs one budgeted, coalesced authoritative revalidation pass synchronously.
func (v *Revalidator) RevalidateNow(ctx context.Context) (RevalidatorStats, error) {
	v.cycleMu.Lock()
	defer v.cycleMu.Unlock()

	if err := ctx.Err(); err != nil {
		return v.Stats(), err
	}
	if v.isAuthHalted() {
		return v.Stats(), nil
	}

	var startGen uint64
	if v.cfg.Reconciler != nil {
		startGen = v.cfg.Reconciler.Generation()
	}

	batch := v.nextWatchedBatch()
	workspaces := v.snapshotWorkspaces()

	var firstErr error
	var checked int64

	// 1. Revalidate budgeted slice of watched resources through Reconciler (single-flight + gen drop).
	if v.cfg.Reconciler != nil {
		for _, key := range batch {
			if ctx.Err() != nil {
				return v.Stats(), ctx.Err()
			}
			err := v.cfg.Reconciler.Refresh(ctx, key)
			checked++
			if err != nil {
				if isAuthRevokedError(err) {
					v.haltOnAuthError(err)
					return v.Stats(), err
				}
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	// 2. Revalidate workspace session-list membership (bounded pages per cycle).
	var memChecks int64
	var memDiffs int64
	if v.cfg.ListMembership != nil {
		for _, wsID := range workspaces {
			if ctx.Err() != nil {
				return v.Stats(), ctx.Err()
			}
			snap, err := v.cfg.ListMembership(ctx, wsID, v.cfg.MaxListPagesPerCycle)
			memChecks++
			if err != nil {
				if isAuthRevokedError(err) {
					v.haltOnAuthError(err)
					return v.Stats(), err
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if v.cfg.Reconciler != nil && v.cfg.Reconciler.Generation() != startGen {
				// Generation changed mid-cycle: drop stale membership snapshot without overwriting state.
				continue
			}
			diff, hasDiff := v.compareAndStoreMembership(wsID, snap)
			if hasDiff {
				memDiffs++
				if v.cfg.OnMembershipDiff != nil {
					if err := v.cfg.OnMembershipDiff(ctx, wsID, diff, snap); err != nil {
						if firstErr == nil {
							firstErr = err
						}
					}
				}
			}
		}
	}

	v.mu.Lock()
	v.stats.Cycles++
	v.stats.WatchedChecked += checked
	v.stats.MembershipChecks += memChecks
	v.stats.MembershipDiffs += memDiffs
	st := v.stats
	st.AuthHalted = v.authHalted
	v.mu.Unlock()
	return st, firstErr
}

func (v *Revalidator) nextWatchedBatch() []ResourceKey {
	v.mu.Lock()
	defer v.mu.Unlock()
	total := len(v.watched)
	if total == 0 {
		return nil
	}
	n := min(total, v.cfg.MaxWatchedPerCycle)
	out := make([]ResourceKey, 0, n)
	if v.watchCursor >= total {
		v.watchCursor = 0
	}
	for i := 0; i < n; i++ {
		idx := (v.watchCursor + i) % total
		out = append(out, v.watched[idx])
	}
	v.watchCursor = (v.watchCursor + n) % total
	return out
}

func (v *Revalidator) snapshotWorkspaces() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]string, 0, len(v.workspaces))
	for wsID := range v.workspaces {
		out = append(out, wsID)
	}
	sort.Strings(out)
	return out
}

func (v *Revalidator) compareAndStoreMembership(wsID string, next MembershipSnapshot) (MembershipDiff, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	prev, hadPrev := v.lastMembership[wsID]
	nextCopy := MembershipSnapshot{
		Revisions: make(map[string]string, len(next.Revisions)),
		Truncated: next.Truncated,
	}
	for id, rev := range next.Revisions {
		nextCopy.Revisions[id] = rev
	}
	v.lastMembership[wsID] = nextCopy

	if !hadPrev {
		var added []string
		for id := range nextCopy.Revisions {
			added = append(added, id)
		}
		sort.Strings(added)
		diff := MembershipDiff{Added: added}
		return diff, !diff.Empty()
	}

	var diff MembershipDiff
	for id, nextRev := range nextCopy.Revisions {
		prevRev, existed := prev.Revisions[id]
		if !existed {
			diff.Added = append(diff.Added, id)
		} else if RevisionChanged(prevRev, nextRev) {
			diff.Changed = append(diff.Changed, id)
		}
	}
	if !nextCopy.Truncated {
		for id := range prev.Revisions {
			if _, stillPresent := nextCopy.Revisions[id]; !stillPresent {
				diff.Removed = append(diff.Removed, id)
			}
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	return diff, !diff.Empty()
}

func (v *Revalidator) haltOnAuthError(err error) {
	v.mu.Lock()
	already := v.authHalted
	v.authHalted = true
	v.mu.Unlock()
	if !already && v.cfg.OnAuthError != nil {
		v.cfg.OnAuthError(err)
	}
}

func isAuthRevokedError(err error) bool {
	code := hostapi.CodeOf(err)
	return code == hostapi.CodePermissionDenied || code == hostapi.CodeNotAuthenticated
}
