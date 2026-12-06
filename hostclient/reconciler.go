package hostclient

import (
	"context"
	"errors"
	"sync"
)

// ErrStaleGeneration reports that an in-flight authoritative refresh completed after the client's
// connection, workspace, or grant generation advanced, so its response was dropped without being applied.
var ErrStaleGeneration = errors.New("hostclient: refresh response dropped due to generation change")

// RevisionChanged compares two opaque resourceRevision tokens strictly for inequality (HP-10/11).
// Resource revisions are opaque equality/CAS tokens only and must never be ordered.
func RevisionChanged(prev, next string) bool {
	return prev != next
}

// ResourceKind identifies the domain of a watched resource in a client reconciler.
type ResourceKind string

const (
	ResourceWorkspace   ResourceKind = "workspace"
	ResourceSession     ResourceKind = "session"
	ResourceSessionList ResourceKind = "session_list"
	ResourceRun         ResourceKind = "run"
	ResourceTask        ResourceKind = "task"
)

// ResourceKey uniquely identifies one authoritative resource cached by a client.
type ResourceKey struct {
	WorkspaceID string
	Kind        ResourceKind
	ID          string
}

// RefreshResult is the authoritative snapshot returned by a Reconciler FetchFunc.
type RefreshResult struct {
	ResourceRevision string
	Payload          any
}

// FetchFunc reads the authoritative state for key from Core / daemon IPC.
type FetchFunc func(ctx context.Context, key ResourceKey) (RefreshResult, error)

// ApplyFunc prepares a view outside locks, then publishes it through the supplied
// fence. It must not mutate consumer state outside Commit. Return any preparation
// or Commit error; a successful commit is the final step.
type ApplyFunc func(ctx context.Context, key ResourceKey, res RefreshResult, publish *Publication) error

// Publication permits one bounded, synchronous, in-memory write. Preparation,
// I/O, and callbacks into the reconciler must happen outside Commit.
type Publication struct {
	g         *viewGeneration
	ctx       context.Context
	guards    []*viewGeneration
	committed bool // protected by g.mu
	finished  bool
}

type viewGeneration struct {
	mu     sync.Mutex // only serializes this generation's final writes and retirement
	ctx    context.Context
	cancel context.CancelFunc
}

func newViewGeneration() *viewGeneration {
	ctx, cancel := context.WithCancel(context.Background())
	return &viewGeneration{ctx: ctx, cancel: cancel}
}

func (p *Publication) Commit(write func()) error {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	for _, guard := range p.guards {
		if guard == p.g {
			continue
		}
		guard.mu.Lock()
		defer guard.mu.Unlock()
		if guard.ctx.Err() != nil {
			return ErrStaleGeneration
		}
	}
	if p.g.ctx.Err() != nil {
		return ErrStaleGeneration
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if p.finished || write == nil {
		return errors.New("hostclient: invalid publication")
	}
	if p.committed {
		return errors.New("hostclient: publication already committed")
	}
	write()
	p.committed = true
	return nil
}

func (p *Publication) finish(err error) error {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	p.finished = true
	if p.committed {
		return nil
	}
	if p.g.ctx.Err() != nil {
		return ErrStaleGeneration
	}
	if err != nil {
		return err
	}
	return errors.New("hostclient: apply returned without committing publication")
}

// ReconcilerHealth summarizes live convergence, degradation, and single-flight counters.
type ReconcilerHealth struct {
	Degraded          bool
	DegradedReason    string
	Generation        uint64
	InFlightCount     int
	DirtyCount        int
	RefreshCount      int64
	ApplyCount        int64
	DroppedStaleCount int64
}

type resourceSlot struct {
	inFlight    bool
	dirty       bool
	waiters     []chan error
	nextWaiters []chan error
	lastRev     string
	hasRev      bool
}

// Reconciler implements HP-10/11 single-flight dirty refresh with generation-drop protection and
// explicit degraded-state recovery. It is safe for concurrent use and imports only hostapi + stdlib.
type Reconciler struct {
	fetch FetchFunc
	apply ApplyFunc

	mu                sync.Mutex
	advanceMu         sync.Mutex
	generation        uint64
	view              *viewGeneration
	degraded          bool
	degradedReason    string
	degradedSeq       uint64
	slots             map[ResourceKey]*resourceSlot
	refreshCount      int64
	applyCount        int64
	droppedStaleCount int64
}

// NewReconciler constructs a Reconciler starting at generation 1.
func NewReconciler(fetch FetchFunc, apply ApplyFunc) *Reconciler {
	return &Reconciler{
		fetch:      fetch,
		apply:      apply,
		generation: 1,
		view:       newViewGeneration(),
		slots:      map[ResourceKey]*resourceSlot{},
	}
}

// Generation returns the active connection/grant/workspace generation.
func (r *Reconciler) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

// AdvanceGeneration increments the active generation (e.g., on reconnect, workspace switch, or
// grant replacement) and cancels all in-flight fetches from earlier generations so late responses
// are dropped and never overwrite newer state.
func (r *Reconciler) AdvanceGeneration(_ string) uint64 {
	r.advanceMu.Lock()
	defer r.advanceMu.Unlock()
	r.currentView().retire()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	r.view = newViewGeneration()
	r.slots = map[ResourceKey]*resourceSlot{}
	return r.generation
}

func (g *viewGeneration) retire() {
	g.mu.Lock()
	g.cancel()
	g.mu.Unlock()
}

func (r *Reconciler) currentView() *viewGeneration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.view
}

// MarkDegraded places the reconciler in an explicit degraded state until a subsequent authoritative
// refresh succeeds at the current generation.
func (r *Reconciler) MarkDegraded(reason string) {
	r.mu.Lock()
	r.degraded = true
	r.degradedReason = reason
	r.degradedSeq++
	r.mu.Unlock()
}

// Health returns a point-in-time snapshot of reconciler status and counters.
func (r *Reconciler) Health() ReconcilerHealth {
	r.mu.Lock()
	defer r.mu.Unlock()
	inFlight := 0
	dirty := 0
	for _, slot := range r.slots {
		if slot.inFlight {
			inFlight++
		}
		if slot.dirty {
			dirty++
		}
	}
	return ReconcilerHealth{
		Degraded:          r.degraded,
		DegradedReason:    r.degradedReason,
		Generation:        r.generation,
		InFlightCount:     inFlight,
		DirtyCount:        dirty,
		RefreshCount:      r.refreshCount,
		ApplyCount:        r.applyCount,
		DroppedStaleCount: r.droppedStaleCount,
	}
}

// LastRevision returns the last successfully applied opaque resourceRevision for key.
func (r *Reconciler) LastRevision(key ResourceKey) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot, ok := r.slots[key]
	if !ok || !slot.hasRev {
		return "", false
	}
	return slot.lastRev, true
}

// Invalidate marks key dirty without blocking. If a refresh is already in-flight for key, this
// coalesces into one follow-up authoritative refresh after the current cycle finishes.
func (r *Reconciler) Invalidate(key ResourceKey) {
	r.mu.Lock()
	slot := r.slotLocked(key)
	slot.dirty = true
	r.mu.Unlock()
}

// HandleStreamGap records an explicit stream_gap degraded state and executes a single-flight
// authoritative refresh for key to recover convergence.
func (r *Reconciler) HandleStreamGap(ctx context.Context, key ResourceKey) error {
	r.MarkDegraded("stream_gap")
	return r.Refresh(ctx, key)
}

// HandleCursorReset records an explicit cursor_reset degraded state and executes a single-flight
// authoritative refresh for key to rebuild the view.
func (r *Reconciler) HandleCursorReset(ctx context.Context, key ResourceKey, reason string) error {
	tag := "cursor_reset"
	if reason != "" {
		tag += ":" + reason
	}
	r.MarkDegraded(tag)
	return r.Refresh(ctx, key)
}

// Refresh ensures an authoritative fetch+apply executes for key with single-flight coalescing:
//   - At most one authoritative fetch runs concurrently per key.
//   - Concurrent Refresh calls while a fetch is running mark the key dirty and coalesce into at
//     most one follow-up fetch so all callers observe state at least as fresh as their call.
//   - Responses whose generation changed mid-flight are dropped without invoking Apply.
//   - Apply failures preserve the previous applied revision and mark the reconciler degraded.
func (r *Reconciler) Refresh(ctx context.Context, key ResourceKey) error {
	return r.refresh(ctx, key, nil)
}

func (r *Reconciler) refresh(ctx context.Context, key ResourceKey, expected *viewGeneration, guards ...*viewGeneration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.fetch == nil {
		return errors.New("hostclient: reconciler fetch function is nil")
	}

	r.mu.Lock()
	gen := r.view
	if expected != nil && gen != expected {
		r.mu.Unlock()
		return ErrStaleGeneration
	}
	slot := r.slotLocked(key)
	if slot.inFlight {
		// Mark dirty so the active single-flight runner performs one coalesced follow-up fetch
		// after its current attempt finishes; wait for that follow-up result.
		slot.dirty = true
		waitCh := make(chan error, 1)
		slot.nextWaiters = append(slot.nextWaiters, waitCh)
		r.mu.Unlock()
		select {
		case err := <-waitCh:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Become the single-flight owner for key.
	slot.inFlight = true
	slot.dirty = false
	myWait := make(chan error, 1)
	slot.waiters = append(slot.waiters, myWait)
	r.mu.Unlock()

	go r.runSingleFlight(ctx, gen, key, slot, guards)

	select {
	case err := <-myWait:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// FlushDirty refreshes all keys currently marked dirty (used after batched Invalidate calls).
func (r *Reconciler) FlushDirty(ctx context.Context) error {
	r.mu.Lock()
	var keys []ResourceKey
	for k, slot := range r.slots {
		if slot.dirty {
			keys = append(keys, k)
		}
	}
	r.mu.Unlock()

	var firstErr error
	for _, k := range keys {
		if err := r.Refresh(ctx, k); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (r *Reconciler) slotLocked(key ResourceKey) *resourceSlot {
	slot, ok := r.slots[key]
	if !ok {
		slot = &resourceSlot{}
		r.slots[key] = slot
	}
	return slot
}

func (r *Reconciler) runSingleFlight(ctx context.Context, gen *viewGeneration, key ResourceKey, slot *resourceSlot, guards []*viewGeneration) {
	for {
		r.mu.Lock()
		degSeq := r.degradedSeq
		r.refreshCount++
		r.mu.Unlock()

		fetchCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(gen.ctx, cancel)
		res, stepErr := r.fetch(fetchCtx, key)
		failure := "refresh_failed"
		if gen.ctx.Err() != nil {
			stepErr = ErrStaleGeneration
		} else if stepErr == nil {
			stepErr = fetchCtx.Err()
			if stepErr == nil && r.apply != nil {
				pub := &Publication{g: gen, ctx: fetchCtx, guards: guards}
				stepErr = pub.finish(r.apply(fetchCtx, key, res, pub))
				failure = "apply_failed"
			}
		}
		stop()
		cancel()

		r.mu.Lock()
		if gen != r.view {
			r.droppedStaleCount++
			stepErr = ErrStaleGeneration
		} else if stepErr == nil {
			slot.lastRev, slot.hasRev = res.ResourceRevision, true
			r.applyCount++
			if r.degraded && r.degradedSeq == degSeq {
				r.degraded, r.degradedReason = false, ""
			}
		} else if !errors.Is(stepErr, context.Canceled) && !errors.Is(stepErr, context.DeadlineExceeded) {
			r.degraded, r.degradedReason = true, failure
			r.degradedSeq++
		}

		if gen != r.view || ctx.Err() != nil {
			waiters, next := slot.waiters, slot.nextWaiters
			slot.waiters, slot.nextWaiters, slot.inFlight = nil, nil, false
			r.mu.Unlock()
			notifyWaiters(waiters, stepErr)
			nextErr := stepErr
			if nextErr == nil {
				nextErr = ctx.Err()
			}
			notifyWaiters(next, nextErr)
			return
		}
		waiters := slot.waiters
		slot.waiters = nil
		if slot.dirty || len(slot.nextWaiters) > 0 {
			// Coalesce all invalidations that arrived during this fetch into ONE follow-up cycle.
			slot.dirty = false
			slot.waiters = slot.nextWaiters
			slot.nextWaiters = nil
			r.mu.Unlock()
			notifyWaiters(waiters, stepErr)
			continue
		}
		slot.inFlight = false
		r.mu.Unlock()
		notifyWaiters(waiters, stepErr)
		return
	}
}

func notifyWaiters(waiters []chan error, err error) {
	for _, ch := range waiters {
		select {
		case ch <- err:
		default:
		}
	}
}
