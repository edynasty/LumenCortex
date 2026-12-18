package hostclient

import (
	"context"
	"errors"
	"maps"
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
	// DefaultMaxListPagesPerCycle is a global membership request budget (list pages and
	// removal confirmations) shared by all workspaces.
	DefaultMaxListPagesPerCycle = 4
	// DefaultMaxConfirmationsPerRequest bounds the IDs one ConfirmMembership call checks.
	DefaultMaxConfirmationsPerRequest = 50
	defaultWatchLimit                 = 1024
	defaultWorkspaceWatchLimit        = 64
	defaultMembershipLimit            = 50000
)

// MembershipSnapshot captures the observed session membership and opaque resourceRevisions of one workspace.
type MembershipSnapshot struct {
	// Revisions maps sessionID -> opaque SessionView.ResourceRevision.
	Revisions map[string]string
	// Truncated is true when a page is not the end of its scan. A partial
	// snapshot is never published to the consumer.
	Truncated     bool
	NextPageToken string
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

// ListMembershipFunc reads exactly one authoritative page starting at token.
// One page is one consistent read; a scan of several pages is not a snapshot.
type ListMembershipFunc func(ctx context.Context, workspaceID, token string) (MembershipSnapshot, error)

// MembershipConfirmation is the authoritative answer for the IDs passed to ConfirmMembership.
// Present carries the current opaque revision of each ID that is still a list member. Absent
// lists only IDs proven not to be members of that workspace's session list for this client,
// for example by one complete list page. An ID in neither, or in both, proves nothing and
// stays held. A per-ID refusal is not absence: Core answers session.get with
// PERMISSION_DENIED for a fenced session that can still be listed.
type MembershipConfirmation struct {
	Present map[string]string
	Absent  []string
}

// ConfirmSessionMembership issues one versioned query for this client's already attached workspace.
func (c *Client) ConfirmSessionMembership(ctx context.Context, req hostapi.SessionMembershipConfirmRequest) (hostapi.SessionMembershipConfirmResponse, error) {
	var zero hostapi.SessionMembershipConfirmResponse
	if major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || major != hostapi.APIMajor || minor < 5 {
		return zero, hostapi.NewError(hostapi.CodeNotSupported, "membership confirmation requires Host API 1.5")
	}
	for _, cap := range []string{hostapi.CapSessionsConfirmMembership, hostapi.CapSessionsRead} {
		if err := c.require(cap); err != nil {
			return zero, err
		}
	}
	if err := req.Validate(); err != nil {
		return zero, err
	}
	if workspaceID := c.Workspace().WorkspaceID; (workspaceID != "" || c.handshake.Transport != hostapi.TransportDaemon) && req.Scope.WorkspaceID != workspaceID {
		return zero, hostapi.NewError(hostapi.CodeNotFound, "the workspace is not served here")
	}
	return callAs[hostapi.SessionMembershipConfirmResponse](ctx, c, hostapi.MethodSessionConfirmMembership, req)
}

// NewConfirmMembershipAdapter returns nil on a route without both usable capabilities.
// A batch is checked in full before any individual presence or absence can be published.
func NewConfirmMembershipAdapter(client *Client) MembershipConfirmFunc {
	if client == nil || (client.Workspace().WorkspaceID == "" && client.handshake.Transport != hostapi.TransportDaemon) {
		return nil
	}
	if major, minor, err := hostapi.ParseVersion(client.handshake.HostAPI); err != nil || major != hostapi.APIMajor || minor < 5 ||
		!client.Capability(hostapi.CapSessionsConfirmMembership).Usable() || !client.Capability(hostapi.CapSessionsRead).Usable() {
		return nil
	}
	return func(ctx context.Context, workspaceID string, ids []string) (MembershipConfirmation, error) {
		got, err := client.ConfirmSessionMembership(ctx, hostapi.SessionMembershipConfirmRequest{
			Scope: hostapi.Scope{WorkspaceID: workspaceID}, SessionIDs: ids,
		})
		if err != nil {
			return MembershipConfirmation{}, err
		}
		bad := func() (MembershipConfirmation, error) {
			return MembershipConfirmation{}, hostapi.NewError(hostapi.CodeInternal, "invalid membership confirmation response")
		}
		if got.WorkspaceID != workspaceID || len(got.Entries) != len(ids) {
			return bad()
		}
		out := MembershipConfirmation{Present: make(map[string]string)}
		for i, entry := range got.Entries {
			if entry.SessionID != ids[i] || (entry.Status == hostapi.MembershipPresent) != (entry.ResourceRevision != "") {
				return bad()
			}
			switch entry.Status {
			case hostapi.MembershipPresent:
				out.Present[entry.SessionID] = entry.ResourceRevision
			case hostapi.MembershipAbsent:
				out.Absent = append(out.Absent, entry.SessionID)
			case hostapi.MembershipFenced, hostapi.MembershipUnknown:
				// Unresolved; never publish removal.
			default:
				return bad()
			}
		}
		return out, nil
	}
}

// MembershipConfirmFunc checks list membership of ids with one bounded authoritative request,
// in the same workspace and list scope and with the same client authority as ListMembership.
// Its error means the whole request failed and is handled like a ListMembership error,
// including the authorization halt.
type MembershipConfirmFunc func(ctx context.Context, workspaceID string, ids []string) (MembershipConfirmation, error)

// MembershipDiffFunc prepares a complete change, then uses Publication.Commit for
// its final in-memory write. It must not mutate consumer state outside that fence.
type MembershipDiffFunc func(ctx context.Context, workspaceID string, diff MembershipDiff, snapshot MembershipSnapshot, publish *Publication) error

type membershipWatch struct {
	view       *viewGeneration // retired when this exact watch registration is removed
	generation *viewGeneration // generation of the in-progress scan only
	applied    map[string]string
	partial    map[string]string
	next       string
	stitched   bool // the in-progress scan has read more than one page
	// held lists applied IDs that a multi-page scan did not return. Such a scan is not a
	// snapshot: a row updated mid-scan moves into pages the scan already read. A held ID
	// keeps its last applied revision until an authoritative confirmation or a one-page
	// scan proves its removal; missing from any number of scans proves nothing.
	held          map[string]struct{}
	heldNext      string // confirmation rotation cursor over held IDs
	confirmedLast bool   // the previous request for this watch was a confirmation
}

func (w *membershipWatch) resetScan() {
	w.partial, w.next, w.stitched = nil, "", false
}

// RevalidatorConfig configures the HP-11 budgeted periodic cross-engine revalidator.
type RevalidatorConfig struct {
	Interval                  time.Duration
	MaxWatchedPerCycle        int
	MaxListPagesPerCycle      int
	MaxWatchRegistrations     int
	MaxWorkspaceRegistrations int
	MaxMembershipEntries      int
	RequestTimeout            time.Duration

	Reconciler       *Reconciler
	ListMembership   ListMembershipFunc
	OnMembershipDiff MembershipDiffFunc
	// ConfirmMembership proves or refutes removal of held IDs. Each call costs one unit of
	// MaxListPagesPerCycle. Without it, held IDs stay until a one-page scan proves removal.
	ConfirmMembership          MembershipConfirmFunc
	MaxConfirmationsPerRequest int
	OnAuthError                func(err error)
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

	mu              sync.Mutex
	watched         []ResourceKey
	watchedSet      map[ResourceKey]struct{}
	watchCursor     int
	workspaces      map[string]*membershipWatch
	workspaceCursor int
	lifetime        *viewGeneration
	generation      *Reconciler // shares the resource generation, or owns a membership-only generation
	started         bool
	stopped         bool
	authHalted      bool
	stats           RevalidatorStats

	cycle     chan struct{} // cancellable single flight for explicit and scheduled cycles
	trigger   chan struct{}
	stopCh    chan struct{}
	doneCh    chan struct{}
	stoppedCh chan struct{}
	cancel    context.CancelFunc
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
	if cfg.MaxWatchRegistrations <= 0 {
		cfg.MaxWatchRegistrations = defaultWatchLimit
	}
	if cfg.MaxWorkspaceRegistrations <= 0 {
		cfg.MaxWorkspaceRegistrations = defaultWorkspaceWatchLimit
	}
	if cfg.MaxMembershipEntries <= 0 {
		cfg.MaxMembershipEntries = defaultMembershipLimit
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 5 * time.Second
	}
	if cfg.MaxConfirmationsPerRequest <= 0 {
		cfg.MaxConfirmationsPerRequest = DefaultMaxConfirmationsPerRequest
	}
	cfg.MaxConfirmationsPerRequest = min(cfg.MaxConfirmationsPerRequest, hostapi.MaxMembershipConfirmIDs)
	generation := cfg.Reconciler
	if generation == nil {
		generation = NewReconciler(nil, nil)
	}
	return &Revalidator{
		cfg:        cfg,
		watchedSet: map[ResourceKey]struct{}{},
		workspaces: map[string]*membershipWatch{},
		lifetime:   newViewGeneration(),
		generation: generation,
		cycle:      make(chan struct{}, 1),
		trigger:    make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
		stoppedCh:  make(chan struct{}),
	}
}

// Watch registers a resource key for budgeted periodic and triggered revalidation.
func (v *Revalidator) Watch(key ResourceKey) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.watchedSet[key]; exists {
		return true
	}
	if v.stopped || len(v.watched) >= v.cfg.MaxWatchRegistrations {
		return false
	}
	v.watchedSet[key] = struct{}{}
	v.watched = append(v.watched, key)
	return true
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
func (v *Revalidator) WatchWorkspace(workspaceID string) bool {
	if workspaceID == "" {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.workspaces[workspaceID]; ok {
		return true
	}
	if v.stopped || len(v.workspaces) >= v.cfg.MaxWorkspaceRegistrations {
		return false
	}
	v.workspaces[workspaceID] = &membershipWatch{view: newViewGeneration()}
	return true
}

// UnwatchWorkspace stops list-membership revalidation for workspaceID and clears cached membership.
func (v *Revalidator) UnwatchWorkspace(workspaceID string) {
	v.mu.Lock()
	w := v.workspaces[workspaceID]
	delete(v.workspaces, workspaceID)
	v.mu.Unlock()
	if w != nil {
		w.view.retire()
	}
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
		done := v.stoppedCh
		v.mu.Unlock()
		<-done
		return
	}
	v.stopped = true
	started := v.started
	cancel := v.cancel
	close(v.stopCh)
	v.mu.Unlock()
	v.lifetime.retire()

	if cancel != nil {
		cancel()
	}
	if started {
		<-v.doneCh
	}
	// Join any explicit cycle too. Cooperative callbacks receive cancellation.
	v.cycle <- struct{}{}
	<-v.cycle
	close(v.stoppedCh)
}

// TriggerReconnect schedules a coalesced immediate revalidation pass after transport reconnect.
func (v *Revalidator) TriggerReconnect() {
	v.mu.Lock()
	v.stats.ReconnectTriggers++
	v.mu.Unlock()
	v.generation.AdvanceGeneration("reconnect")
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
	select {
	case v.cycle <- struct{}{}:
		defer func() { <-v.cycle }()
	case <-ctx.Done():
		return v.Stats(), ctx.Err()
	case <-v.lifetime.ctx.Done():
		return v.Stats(), context.Canceled
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(v.lifetime.ctx, cancel)
	defer stop()
	if v.lifetime.ctx.Err() != nil {
		return v.Stats(), context.Canceled
	}
	if v.isAuthHalted() {
		return v.Stats(), nil
	}
	gen := v.generation.currentView()
	stopGen := context.AfterFunc(gen.ctx, cancel)
	defer stopGen()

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
			callCtx, cancel := context.WithTimeout(ctx, v.cfg.RequestTimeout)
			err := v.cfg.Reconciler.refresh(callCtx, key, gen, v.lifetime)
			cancel()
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

	// Round robin across all workspace watches, charging one request per page or confirmation.
	var memChecks, memDiffs int64
	if v.cfg.ListMembership != nil && len(workspaces) != 0 {
		complete := make(map[string]bool)
		for i := 0; i < v.cfg.MaxListPagesPerCycle && len(complete) < len(workspaces); {
			if ctx.Err() != nil {
				return v.Stats(), ctx.Err()
			}
			id := workspaces[v.workspaceCursor%len(workspaces)]
			v.workspaceCursor = (v.workspaceCursor + 1) % len(workspaces)
			if complete[id] {
				continue
			}
			v.mu.Lock()
			watch := v.workspaces[id]
			v.mu.Unlock()
			if watch == nil {
				complete[id] = true
				continue
			}
			i++
			memChecks++
			var done, applied bool
			var err error
			if len(watch.held) != 0 && v.cfg.ConfirmMembership != nil && !watch.confirmedLast {
				// Alternate with scan pages so unresolved IDs cannot starve scan progress.
				watch.confirmedLast = true
				applied, err = v.confirmHeld(ctx, gen, watch, id)
			} else {
				watch.confirmedLast = false
				done, applied, err = v.scanPage(ctx, gen, watch, id)
			}
			if done || err != nil {
				complete[id] = true
			}
			if applied {
				memDiffs++
			}
			if isAuthRevokedError(err) {
				v.haltOnAuthError(err)
				return v.Stats(), err
			}
			if err != nil && firstErr == nil {
				firstErr = err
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

func (v *Revalidator) scanPage(ctx context.Context, gen *viewGeneration, w *membershipWatch, id string) (bool, bool, error) {
	if w.generation != gen {
		w.generation = gen
		// A reconnect invalidates the scan, not the last consumer-visible snapshot.
		// UnwatchWorkspace discards both when the consumer drops the entire view.
		w.resetScan()
	}
	callCtx, cancel := context.WithTimeout(ctx, v.cfg.RequestTimeout)
	defer cancel()
	stop := context.AfterFunc(w.view.ctx, cancel)
	defer stop()
	page, err := v.cfg.ListMembership(callCtx, id, w.next)
	if gen.ctx.Err() != nil || w.view.ctx.Err() != nil {
		return false, false, ErrStaleGeneration
	}
	if err != nil {
		if hostapi.CodeOf(err) == hostapi.CodeCursorExpired {
			w.resetScan()
		}
		return false, false, err
	}
	if err := callCtx.Err(); err != nil {
		return false, false, err
	}
	if page.Truncated && page.NextPageToken == "" {
		w.resetScan()
		return true, false, nil // incomplete data proves neither a commit nor a removal
	}
	if w.next != "" && w.next == page.NextPageToken {
		w.resetScan()
		return false, false, errors.New("hostclient: membership cursor did not progress")
	}
	if w.partial == nil {
		w.partial = make(map[string]string)
	}
	for key, rev := range page.Revisions {
		if _, exists := w.partial[key]; !exists && len(w.partial) >= v.cfg.MaxMembershipEntries {
			w.resetScan()
			return false, false, hostapi.NewError(hostapi.CodeCapacityExceeded, "membership scan exceeds local entry budget")
		}
		w.partial[key] = rev
	}
	w.next = page.NextPageToken
	if w.next != "" {
		w.stitched = true
		return false, false, nil
	}
	next, stitched := w.partial, w.stitched
	w.resetScan()
	var held map[string]struct{}
	if stitched {
		for sid, rev := range w.applied {
			if _, ok := next[sid]; !ok {
				if len(next) >= v.cfg.MaxMembershipEntries {
					return true, false, hostapi.NewError(hostapi.CodeCapacityExceeded, "membership view with held entries exceeds local entry budget")
				}
				next[sid] = rev
				if held == nil {
					held = make(map[string]struct{})
				}
				held[sid] = struct{}{}
			}
		}
	}
	diff := membershipDiff(w.applied, next)
	pub := &Publication{g: gen, ctx: callCtx, guards: []*viewGeneration{v.lifetime, w.view}}
	if diff.Empty() || v.cfg.OnMembershipDiff == nil {
		err = pub.Commit(func() {})
	} else {
		err = pub.finish(v.cfg.OnMembershipDiff(callCtx, id, diff, MembershipSnapshot{Revisions: maps.Clone(next)}, pub))
	}
	if err != nil {
		return true, false, err
	}
	w.applied, w.held = next, held
	return true, !diff.Empty(), nil
}

// confirmHeld asks for one bounded batch of held IDs and publishes only proven changes:
// an authoritative absence removes the ID, a present answer refreshes its revision.
func (v *Revalidator) confirmHeld(ctx context.Context, gen *viewGeneration, w *membershipWatch, id string) (bool, error) {
	ids := w.nextHeldBatch(v.cfg.MaxConfirmationsPerRequest)
	callCtx, cancel := context.WithTimeout(ctx, v.cfg.RequestTimeout)
	defer cancel()
	stop := context.AfterFunc(w.view.ctx, cancel)
	defer stop()
	got, err := v.cfg.ConfirmMembership(callCtx, id, slices.Clone(ids))
	if gen.ctx.Err() != nil || w.view.ctx.Err() != nil {
		return false, ErrStaleGeneration
	}
	if err != nil {
		return false, err
	}
	if err := callCtx.Err(); err != nil {
		return false, err
	}
	absent := make(map[string]bool, len(got.Absent))
	for _, sid := range got.Absent {
		if slices.Contains(ids, sid) { // answers about IDs that were not asked prove nothing
			absent[sid] = true
		}
	}
	var diff MembershipDiff
	var resolved []string
	for _, sid := range ids {
		rev, ok := got.Present[sid]
		switch {
		case ok && absent[sid]:
			// A contradictory answer proves nothing; the ID stays held.
		case ok:
			resolved = append(resolved, sid)
			if RevisionChanged(w.applied[sid], rev) {
				diff.Changed = append(diff.Changed, sid)
			}
		case absent[sid]:
			resolved = append(resolved, sid)
			diff.Removed = append(diff.Removed, sid)
		}
	}
	next := w.applied
	if !diff.Empty() {
		next = maps.Clone(w.applied)
		for _, sid := range diff.Removed {
			delete(next, sid)
		}
		for _, sid := range diff.Changed {
			next[sid] = got.Present[sid]
		}
	}
	pub := &Publication{g: gen, ctx: callCtx, guards: []*viewGeneration{v.lifetime, w.view}}
	if diff.Empty() || v.cfg.OnMembershipDiff == nil {
		err = pub.Commit(func() {})
	} else {
		err = pub.finish(v.cfg.OnMembershipDiff(callCtx, id, diff, MembershipSnapshot{Revisions: maps.Clone(next)}, pub))
	}
	if err != nil {
		return false, err // nothing resolved: the same IDs are asked and delivered again
	}
	w.applied = next
	for _, sid := range resolved {
		delete(w.held, sid)
	}
	return !diff.Empty(), nil
}

// nextHeldBatch returns up to limit held IDs in sorted order, rotating past the last batch
// so IDs that stay unresolved cannot starve the others.
func (w *membershipWatch) nextHeldBatch(limit int) []string {
	ids := make([]string, 0, len(w.held))
	for sid := range w.held {
		ids = append(ids, sid)
	}
	sort.Strings(ids)
	if len(ids) > limit {
		start := sort.SearchStrings(ids, w.heldNext)
		if start < len(ids) && ids[start] == w.heldNext {
			start++
		}
		batch := make([]string, limit)
		for i := range batch {
			batch[i] = ids[(start+i)%len(ids)]
		}
		ids = batch
	}
	w.heldNext = ids[len(ids)-1]
	return ids
}

func membershipDiff(prev, next map[string]string) (diff MembershipDiff) {
	for id, rev := range next {
		if old, ok := prev[id]; !ok {
			diff.Added = append(diff.Added, id)
		} else if RevisionChanged(old, rev) {
			diff.Changed = append(diff.Changed, id)
		}
	}
	for id := range prev {
		if _, ok := next[id]; !ok {
			diff.Removed = append(diff.Removed, id)
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	return diff
}

func (v *Revalidator) haltOnAuthError(err error) {
	v.mu.Lock()
	already := v.authHalted
	v.authHalted = true
	v.mu.Unlock()
	if !already {
		v.generation.AdvanceGeneration("authorization revoked")
	}
	if !already && v.cfg.OnAuthError != nil {
		v.cfg.OnAuthError(err)
	}
}

func isAuthRevokedError(err error) bool {
	code := hostapi.CodeOf(err)
	return code == hostapi.CodePermissionDenied || code == hostapi.CodeNotAuthenticated
}
