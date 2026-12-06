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

// ApplyFunc commits an authoritative RefreshResult into the client's local view/store.
// Returning a non-nil error marks the Reconciler degraded and prevents advancing the applied revision.
type ApplyFunc func(ctx context.Context, key ResourceKey, res RefreshResult) error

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
	cancel      context.CancelFunc
	lastRev     string
	hasRev      bool
}

// Reconciler implements HP-10/11 single-flight dirty refresh with generation-drop protection and
// explicit degraded-state recovery. It is safe for concurrent use and imports only hostapi + stdlib.
type Reconciler struct {
	fetch FetchFunc
	apply ApplyFunc

	mu                sync.Mutex
	generation        uint64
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
func (r *Reconciler) AdvanceGeneration(reason string) uint64 {
	r.mu.Lock()
	r.generation++
	gen := r.generation
	var cancels []context.CancelFunc
	for _, slot := range r.slots {
		if slot.inFlight && slot.cancel != nil {
			cancels = append(cancels, slot.cancel)
		}
	}
	r.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	_ = reason
	return gen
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
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.fetch == nil {
		return errors.New("hostclient: reconciler fetch function is nil")
	}

	r.mu.Lock()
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

	go r.runSingleFlight(key, slot)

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

func (r *Reconciler) runSingleFlight(key ResourceKey, slot *resourceSlot) {
	for {
		r.mu.Lock()
		gen := r.generation
		degSeq := r.degradedSeq
		fetchCtx, cancel := context.WithCancel(context.Background())
		slot.cancel = cancel
		r.refreshCount++
		r.mu.Unlock()

		res, fetchErr := r.fetch(fetchCtx, key)
		cancel()

		var stepErr error
		r.mu.Lock()
		slot.cancel = nil
		if gen != r.generation {
			// Generation changed while fetch was in flight: drop stale response completely!
			r.droppedStaleCount++
			stepErr = ErrStaleGeneration
			waiters := slot.waiters
			slot.waiters = nil
			if slot.dirty || len(slot.nextWaiters) > 0 {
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
		r.mu.Unlock()

		if fetchErr != nil {
			stepErr = fetchErr
		} else if r.apply != nil {
			// Re-verify generation immediately before apply and guard apply outcome.
			r.mu.Lock()
			stale := gen != r.generation
			if stale {
				r.droppedStaleCount++
			}
			r.mu.Unlock()
			if stale {
				stepErr = ErrStaleGeneration
			} else if applyErr := r.apply(context.Background(), key, res); applyErr != nil {
				r.MarkDegraded("apply_failed")
				stepErr = applyErr
			} else {
				r.mu.Lock()
				if gen != r.generation {
					r.droppedStaleCount++
					stepErr = ErrStaleGeneration
				} else {
					slot.lastRev = res.ResourceRevision
					slot.hasRev = true
					r.applyCount++
					// Clear degraded only if no newer degradation happened during this fetch.
					if r.degraded && r.degradedSeq == degSeq {
						r.degraded = false
						r.degradedReason = ""
					}
				}
				r.mu.Unlock()
			}
		} else {
			r.mu.Lock()
			if gen != r.generation {
				r.droppedStaleCount++
				stepErr = ErrStaleGeneration
			} else {
				slot.lastRev = res.ResourceRevision
				slot.hasRev = true
				r.applyCount++
				if r.degraded && r.degradedSeq == degSeq {
					r.degraded = false
					r.degradedReason = ""
				}
			}
			r.mu.Unlock()
		}

		r.mu.Lock()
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
