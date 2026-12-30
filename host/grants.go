package host

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/edynasty/LumenCortex/hostapi"
)

// GrantGate holds one principal's dynamic capability grants and linearizes grant replacement and
// shutdown against in-flight admitted effects (HP1C-ACC-F02, P2-ENG-03).
//
// mu guards only short, non-blocking critical sections: no SQL, file, provider, network or stream
// wait ever runs while mu is held. When a generation advances, onAdvance is called AFTER mu is
// released and BEFORE drainLocked waits, allowing the daemon IPC layer to sever older-generation
// sockets immediately without risking lock-order inversion.
type GrantGate struct {
	mu         sync.Mutex
	drained    sync.Cond
	grants     map[string]bool // nil: all supported (trusted Embedded only; IPC always passes non-nil slice)
	generation uint64
	signal     chan struct{}
	inflight   map[uint64]int
	onAdvance  func(newGen uint64)
	closed     atomic.Bool
}

// NewGrantGate builds a GrantGate initialized with grants at generation 1 without invoking
// onAdvance during construction. Passing a nil slice grants every supported capability (used by
// trusted in-process Embedded); passing a non-nil slice (including an empty slice) grants only the
// named capabilities plus host.handshake.v1.
func NewGrantGate(grants []string, onAdvance func(newGen uint64)) *GrantGate {
	var m map[string]bool
	if grants != nil {
		m = make(map[string]bool, len(grants))
		for _, name := range grants {
			m[name] = true
		}
	}
	g := &GrantGate{
		grants:     m,
		generation: 1,
		signal:     make(chan struct{}),
		inflight:   map[uint64]int{},
		onAdvance:  onAdvance,
	}
	g.drained.L = &g.mu
	return g
}

// SetOnAdvance replaces the callback invoked (outside mu, before drain) whenever the grant
// generation advances or the gate closes.
func (g *GrantGate) SetOnAdvance(fn func(newGen uint64)) {
	g.mu.Lock()
	g.onAdvance = fn
	g.mu.Unlock()
}

// SetGrants replaces the principal's grants atomically, advances the generation, invokes onAdvance
// outside mu to sever older-generation connections, and blocks until every effect admitted under an
// older generation has left. It must not be called from inside a guarded effect.
func (g *GrantGate) SetGrants(grants []string) {
	var m map[string]bool
	if grants != nil {
		m = make(map[string]bool, len(grants))
		for _, name := range grants {
			m[name] = true
		}
	}
	g.mu.Lock()
	g.grants = m
	g.advanceAndDrainLocked()
}

// Invalidate fences captured authorizations after a scope change without
// writing a possibly stale copy of a concurrent capability replacement.
func (g *GrantGate) Invalidate() {
	g.mu.Lock()
	g.advanceAndDrainLocked()
}

// Called with mu held; returns unlocked.
func (g *GrantGate) advanceAndDrainLocked() {
	newGen, cb := g.advanceGenerationLocked()
	g.mu.Unlock()

	if cb != nil {
		cb(newGen)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.drainLocked(newGen)
}

// Close closes the gate, refuses all further admissions with SERVER_DRAINING, invokes onAdvance
// outside mu, and drains every admitted in-flight effect. A later SetGrants does not reopen it.
func (g *GrantGate) Close() {
	g.mu.Lock()
	var newGen uint64
	var cb func(uint64)
	if g.closed.CompareAndSwap(false, true) {
		newGen, cb = g.advanceGenerationLocked()
	} else {
		newGen = g.generation
	}
	g.mu.Unlock()

	if cb != nil {
		cb(newGen)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.drainLocked(newGen)
}

// Closed reports whether Close has been called.
func (g *GrantGate) Closed() bool { return g.closed.Load() }

// Generation returns the current grant generation.
func (g *GrantGate) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

// Permitted reports whether capability is currently granted to this principal.
func (g *GrantGate) Permitted(capability string) bool {
	if capability == hostapi.CapHandshake {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.grantedLocked(capability)
}

// CaptureWatch captures the current generation and replacement wake signal in one critical section.
func (g *GrantGate) CaptureWatch(capability string) (uint64, <-chan struct{}, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed.Load() {
		return 0, nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if !g.grantedLocked(capability) {
		return 0, nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	return g.generation, g.signal, nil
}

// Capture captures the current generation for capability.
func (g *GrantGate) Capture(capability string) (uint64, error) {
	gen, _, err := g.CaptureWatch(capability)
	return gen, err
}

// HoldGeneration admits one bounded step (a commit, side effect, response write or stream item)
// under the grant generation captured before preparation. It never blocks waiting for SetGrants; a
// replaced generation is refused immediately. The returned release function is idempotent and must
// be deferred so panics still drain cleanly.
func (g *GrantGate) HoldGeneration(ctx context.Context, capability string, generation uint64, required ...string) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed.Load() {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	if !g.grantedLocked(capability) || (generation != 0 && generation != g.generation) {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, name := range required {
		if !g.grantedLocked(name) {
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "a required capability was revoked")
		}
	}
	admitted := g.generation
	g.inflight[admitted]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if g.inflight[admitted]--; g.inflight[admitted] == 0 {
				delete(g.inflight, admitted)
				g.drained.Broadcast()
			}
			g.mu.Unlock()
		})
	}, nil
}

func (g *GrantGate) grantedLocked(capability string) bool {
	return capability == hostapi.CapHandshake || g.grants == nil || g.grants[capability]
}

func (g *GrantGate) advanceGenerationLocked() (uint64, func(uint64)) {
	g.generation++
	close(g.signal)
	g.signal = make(chan struct{})
	return g.generation, g.onAdvance
}

func (g *GrantGate) drainLocked(generation uint64) {
	for {
		busy := false
		for gen := range g.inflight {
			if gen < generation {
				busy = true
				break
			}
		}
		if !busy {
			return
		}
		g.drained.Wait()
	}
}
