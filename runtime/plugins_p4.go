package runtime

import (
	"context"
	"errors"
	"time"
)

var (
	ErrPluginStale  = errors.New("plugin instance was withdrawn")
	ErrPluginBusy   = errors.New("plugin calls are pending")
	errPluginClosed = errors.New("plugin registry is closed")
	errPluginFailed = errors.New("plugin is already failed")
)

// PluginRuntimeStatus is a detached observation of one registry entry, not
// the desired-state document or a grant to call the plugin.
type PluginRuntimeStatus struct {
	PluginID           string
	Enabled            bool
	State              PluginState
	InstanceGeneration uint64
	LeasedHandles      int
	Failures           int
	Pending            bool
}

// HostPluginsRuntimeStatus returns this Engine's observation counter and
// entries under one lock. A read never reconciles or calls into a plugin.
func (e *Engine) HostPluginsRuntimeStatus() (uint64, []PluginRuntimeStatus) {
	r := e.plugins
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PluginRuntimeStatus, 0, len(r.plugins))
	for _, id := range r.sortedIDsLocked() {
		p := r.plugins[id]
		enabled := !r.disabled[id]
		pending := p.drain != nil || p.workers > p.leasedHandles || r.stateErr != nil ||
			(enabled && p.state != PluginRunning) || (!enabled && p.state != PluginDisabled)
		out = append(out, PluginRuntimeStatus{
			PluginID: id, Enabled: enabled, State: p.state, InstanceGeneration: p.instanceGeneration,
			LeasedHandles: p.leasedHandles, Failures: p.failures, Pending: pending,
		})
	}
	return r.observedGeneration, out
}

// HostImportGeneration resolves the registered source, not a similarly named
// plugin, and never returns the generation of a draining or failed instance.
func (e *Engine) HostImportGeneration(sourceID string) (uint64, bool) {
	r := e.plugins
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.plugins {
		if p.source != nil && p.source.ID == sourceID && r.runningLocked(p) {
			return p.instanceGeneration, true
		}
	}
	return 0, false
}

func (r *PluginRegistry) runningLocked(p *pluginEntry) bool {
	return !r.closed && p.state == PluginRunning && !r.disabled[p.manifest.ID]
}

func (r *PluginRegistry) advanceInstanceLocked(p *pluginEntry) {
	if p.withdraw != nil {
		p.withdraw()
		p.instanceCtx, p.withdraw = nil, nil
	}
	r.nextInstance++
	p.instanceGeneration = r.nextInstance
	p.snapshots = nil
	p.dataEpoch = 0
}

type pluginDrain struct {
	idle chan struct{}
	done chan struct{}
	err  error // published by closing done
}

func (p *pluginEntry) signalIdleLocked() {
	if p.drain != nil && p.workers == 0 && p.leasedHandles == 0 {
		// Only the first idle transition wakes the drain. Its own subsequent
		// bounded Stop also has a worker, and must not close this twice.
		select {
		case <-p.drain.idle:
		default:
			close(p.drain.idle)
		}
	}
}

// finishDrain waits without holding either registry lock. Only the drain
// owner can Stop this instance; a concurrent re-enable changes desired state
// but cannot start a replacement until the old worker has actually returned.
func (r *PluginRegistry) finishDrain(p *pluginEntry, d *pluginDrain, timeout time.Duration) {
	defer close(d.done)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-d.idle:
	case <-timer.C:
	}
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.mu.RLock()
	failed := p.state == PluginFailed
	busy := p.leasedHandles != 0 || p.workers != 0
	r.mu.RUnlock()
	id := p.manifest.ID
	switch {
	case failed:
		d.err = errPluginFailed
	case busy:
		d.err = context.DeadlineExceeded
		r.fail(id, d.err)
	default:
		next := PluginDisabled
		if r.closed {
			next = PluginStopped
		}
		d.err = r.finishStop(context.Background(), p, next)
	}
	r.mu.Lock()
	p.drain = nil
	restart := !r.closed && !r.disabled[id] && d.err == nil
	r.mu.Unlock()
	if restart {
		d.err = r.start(context.Background(), id)
	}
}

type pluginLease struct {
	registry   *PluginRegistry
	entry      *pluginEntry
	generation uint64
	instance   context.Context
}

func (r *PluginRegistry) leaseLocked(p *pluginEntry) (pluginLease, error) {
	switch {
	case p == nil:
		return pluginLease{}, ErrPluginNotFound
	case p.state == PluginFailed:
		return pluginLease{}, errPluginFailed
	case !r.runningLocked(p):
		return pluginLease{}, ErrPluginStale
	case max(p.leasedHandles, p.workers) >= 32:
		return pluginLease{}, ErrPluginBusy
	}
	p.leasedHandles++
	return pluginLease{r, p, p.instanceGeneration, p.instanceCtx}, nil
}

// Both API1 import calls and declarative calls use the same lease lifetime.
// A timeout releases the caller, not the plugin goroutine. Never read a
// worker's result on error, even when it completes concurrently with cancel.
func (l pluginLease) call(ctx context.Context, op string, declarative bool, fn func(context.Context) error) error {
	r, p := l.registry, l.entry
	defer func() {
		r.mu.Lock()
		p.leasedHandles--
		p.signalIdleLocked()
		r.mu.Unlock()
	}()
	current := func() bool {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.runningLocked(p) && p.instanceGeneration == l.generation
	}
	if ctx == nil {
		ctx = context.Background()
	}
	err, panicked, timedOut := r.runBounded(ctx, p, op, func(callCtx context.Context) error {
		// Withdrawal requests cooperative shutdown without dropping the
		// outstanding lease. Caller cancellation still ends the wait at once.
		workerCtx, cancel := context.WithCancel(callCtx)
		stop := context.AfterFunc(l.instance, cancel)
		defer stop()
		defer cancel()
		if !current() {
			return ErrPluginStale
		}
		return fn(workerCtx)
	})
	if panicked || timedOut {
		if declarative && panicked {
			// A panic value may contain the entire action request.
			err = errPluginInvocation
		}
		r.fail(p.manifest.ID, err)
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !current() {
		return ErrPluginStale
	}
	return err
}
