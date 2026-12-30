package runtime

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

const (
	harnessIdleTimeout = 5 * time.Minute
	maxIdleHarnesses   = 4
)

// A workspace Engine owns the pool. The durable binding fixes the harness
// for a session. Only an idle child is in idle: a running turn exclusively
// owns its peer under the session run lock. All indexes use Engine.runsMu;
// never wait for process I/O or an approval while holding that lock.
type harnessPool struct {
	idle       map[string]*harnessPeer
	closing    map[string]chan struct{} // detached, still owns the process or checkout
	catalogs   []harnessCatalog
	stop       chan struct{}
	watch      sync.WaitGroup
	cleanupErr error
}

type harnessCatalog struct {
	id    string
	epoch int64
	info  acpclient.Info
}

type harnessPeer struct {
	*acpclient.Session
	launch      acpclient.Launch
	catalogPath string // pinned to the executable that actually created this peer
	checkout    string
	epoch       int64
	idleSince   time.Time
	lease       *runlock.Lock
	borrowed    bool // ownerCheckoutLease lends this peer's shared checkout lock
}

// A probe and a turn must agree on which parked peer owns the binding.
func (p *harnessPeer) matches(launch acpclient.Launch, remoteID, checkout string, epoch int64) bool {
	return remoteID != "" && p.epoch == epoch && p.checkout == checkout && p.Info().SessionID == remoteID &&
		time.Since(p.idleSince) < harnessIdleTimeout && reflect.DeepEqual(p.launch, launch) && p.Alive()
}

func (p *harnessPeer) close() (err error) {
	defer func() { err = errors.Join(err, p.lease.Release()) }()
	return p.Close()
}

// The owner holds the session run lock for this entire exchange. Lend only
// its parked peer's shared lease to an exclusive checkout operation. Other
// users of the checkout (including borrowers) still block that operation.
// A refused operation must not destroy a non-restorable conversation.
type ownerCheckoutLease struct {
	lock    *runlock.Lock
	restore func() error
}

func (l *ownerCheckoutLease) Release() error {
	if l == nil {
		return nil
	}
	err := l.lock.Release()
	if l.restore != nil {
		err = errors.Join(err, l.restore())
		l.restore = nil
	}
	return err
}

// lockHarness returns with runsMu held on success. A peer removed from idle
// is not reusable until both the process and its checkout lease have gone.
func (e *Engine) lockHarness(ctx context.Context, id string) error {
	for {
		e.runsMu.Lock()
		if err := ctx.Err(); err != nil {
			e.runsMu.Unlock()
			return err
		}
		done := e.harnesses.closing[id]
		if done == nil {
			return nil
		}
		e.runsMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
	}
}

// detachHarnessLocked transfers ownership to exactly one retireHarness.
func (e *Engine) detachHarnessLocked(id string) *harnessPeer {
	p := e.harnesses.idle[id]
	if p != nil {
		delete(e.harnesses.idle, id)
		if e.harnesses.closing == nil {
			e.harnesses.closing = make(map[string]chan struct{})
		}
		e.harnesses.closing[id] = make(chan struct{})
	}
	return p
}

func (e *Engine) retireHarness(id string, p *harnessPeer) (err error) {
	// Publish completion only after both process close and lease release have
	// unwound. Neither operation may run under runsMu.
	defer func() {
		e.runsMu.Lock()
		defer e.runsMu.Unlock()
		if err != nil {
			e.harnesses.cleanupErr = errors.Join(e.harnesses.cleanupErr, err)
		}
		done := e.harnesses.closing[id]
		delete(e.harnesses.closing, id)
		close(done)
	}()
	return p.close()
}

func (e *Engine) ownerCheckoutLease(ctx context.Context, id, path string) (*ownerCheckoutLease, error) {
	l := new(ownerCheckoutLease)
	if err := e.lockHarness(ctx, id); err != nil {
		return nil, err
	}
	p := e.harnesses.idle[id]
	var shared *runlock.Lock
	if p != nil && p.lease != nil && sameDirectory(p.launch.Dir, e.worktreeResourcePath(path)) {
		shared, p.lease, p.borrowed = p.lease, nil, true
	}
	e.runsMu.Unlock()
	if shared != nil {
		l.restore = func() error {
			e.runsMu.Lock()
			parked := e.harnesses.idle[id] == p
			e.runsMu.Unlock()
			if !parked {
				return nil
			}
			lease, err := e.acquireWorktreeLease(path, false)
			e.runsMu.Lock()
			if e.harnesses.idle[id] != p {
				e.runsMu.Unlock()
				return lease.Release()
			}
			if err != nil {
				e.detachHarnessLocked(id)
				e.runsMu.Unlock()
				return errors.Join(err, e.retireHarness(id, p))
			}
			p.lease, p.borrowed = lease, false
			e.runsMu.Unlock()
			return nil
		}
		if err := shared.Release(); err != nil {
			return nil, errors.Join(err, l.Release())
		}
	}
	var err error
	l.lock, err = e.acquireWorktreeLease(path, true)
	if err != nil {
		return nil, errors.Join(err, l.Release())
	}
	return l, nil
}

// Cache only the public catalog, never turn callbacks, history, thought or
// permissions. A different process may have advanced the durable epoch.
func (e *Engine) cachedHarness(id string, epoch int64) acpclient.Info {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	for _, entry := range e.harnesses.catalogs {
		if entry.id == id && entry.epoch == epoch {
			return entry.info
		}
	}
	return acpclient.Info{}
}

func (e *Engine) cacheHarnessLocked(id string, epoch int64, info acpclient.Info) {
	entries := slices.DeleteFunc(e.harnesses.catalogs, func(c harnessCatalog) bool { return c.id == id })
	if info.SessionID == "" {
		// A failed inspection invalidates the previous catalog for this epoch.
		e.harnesses.catalogs = entries
		return
	}
	if len(entries) == maxIdleHarnesses {
		entries = slices.Delete(entries, 0, 1)
	}
	e.harnesses.catalogs = append(entries, harnessCatalog{id: id, epoch: epoch, info: info})
}

func (e *Engine) takeHarness(ctx context.Context, id string, epoch int64, t *harnessTurn, launch acpclient.Launch) (*harnessPeer, error) {
	if err := e.lockHarness(ctx, id); err != nil {
		return nil, err
	}
	p := e.harnesses.idle[id]
	// Environment, MCP grants, executable, checkout and remote ownership
	// all have to match. The previous run might have been on another host.
	if p != nil && p.matches(launch, t.remoteID, t.checkout, epoch-1) {
		delete(e.harnesses.idle, id)
		e.runsMu.Unlock()
		p.epoch = epoch
		return p, nil
	}
	e.detachHarnessLocked(id)
	e.runsMu.Unlock()
	if p != nil {
		if err := e.retireHarness(id, p); err != nil {
			return nil, err
		}
	}
	p = &harnessPeer{launch: launch, catalogPath: catalogPath(e.workspace, launch), checkout: t.checkout, epoch: epoch}
	var err error
	// Keep an independent shared checkout lease while parked; the normal
	// per-run lease is released before the next request can arrive.
	if t.worktree {
		p.lease, err = e.acquireWorktreeLease(t.dir, false)
		if err != nil {
			return nil, err
		}
	}
	p.Session, err = acpclient.Open(ctx, launch, t.remoteID)
	if err != nil {
		return nil, errors.Join(err, p.lease.Release())
	}
	return p, nil
}

func (e *Engine) parkHarness(ctx context.Context, id string, p *harnessPeer) {
	var retire *harnessPeer
	var oldest string
	e.runsMu.Lock()
	if !e.closing && ctx.Err() == nil && p.Alive() {
		if e.harnesses.idle == nil {
			e.harnesses.idle = make(map[string]*harnessPeer)
		}
		if len(e.harnesses.idle) >= maxIdleHarnesses {
			for key, old := range e.harnesses.idle {
				if e.runs[key] != nil || e.harnessProbes[key] != nil || old.borrowed {
					continue
				}
				if retire == nil || old.idleSince.Before(retire.idleSince) {
					oldest, retire = key, old
				}
			}
			if retire == nil {
				// All slots are pinned; do not evict another owner's peer.
				e.runsMu.Unlock()
				e.closeHarnessPeer(p)
				return
			}
			e.detachHarnessLocked(oldest)
		}
		p.idleSince = time.Now()
		e.harnesses.idle[id] = p
	} else {
		e.runsMu.Unlock()
		e.closeHarnessPeer(p)
		return
	}
	e.runsMu.Unlock()
	if retire != nil {
		e.retireHarness(oldest, retire)
	}
}

func (e *Engine) closeHarnessPeer(p *harnessPeer) {
	if err := p.close(); err != nil {
		e.runsMu.Lock()
		e.harnesses.cleanupErr = errors.Join(e.harnesses.cleanupErr, err)
		e.runsMu.Unlock()
	}
}

// On explicit trust removal the daemon calls InvalidateHarnesses immediately.
// The watcher also catches edits made outside that daemon, even while the
// foreground is awaiting user input. Only one watcher per active workspace.
func (e *Engine) watchHarnessesLocked() {
	if e.harnesses.stop != nil || e.closing {
		return
	}
	stop := make(chan struct{})
	e.harnesses.stop = stop
	e.harnesses.watch.Go(func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				e.runsMu.Lock()
				active := len(e.harnessProbes) != 0 || len(e.harnesses.idle) != 0
				for _, run := range e.runs {
					if run.harness != nil {
						active = true
						break
					}
				}
				if !active {
					e.harnesses.stop = nil
				}
				e.runsMu.Unlock()
				if !active {
					return
				}
				if _, _, trusted, err := config.ReadCheckSettings(e.workspace); err != nil || !trusted {
					e.InvalidateHarnesses()
				} else {
					e.expireHarnesses(now)
				}
			}
		}
	})
}

func (e *Engine) expireHarnesses(now time.Time) {
	e.runsMu.Lock()
	var wg sync.WaitGroup
	for id, p := range e.harnesses.idle {
		if !p.borrowed && (now.Sub(p.idleSince) >= harnessIdleTimeout || !p.Alive()) {
			e.detachHarnessLocked(id)
			wg.Go(func() { e.retireHarness(id, p) })
		}
	}
	e.runsMu.Unlock()
	wg.Wait()
}

// InvalidateHarnesses revokes both outstanding and idle ACP authority without
// cancelling unrelated native runs. Active transports drain via their owner.
func (e *Engine) InvalidateHarnesses() {
	e.runsMu.Lock()
	for _, run := range e.runs {
		if run.harness != nil {
			run.cancel()
		}
	}
	for _, cancel := range e.harnessProbes {
		cancel()
	}
	e.harnesses.catalogs = nil
	for id, p := range e.harnesses.idle {
		e.detachHarnessLocked(id)
		go e.retireHarness(id, p)
	}
	pending := make([]chan struct{}, 0, len(e.harnesses.closing))
	for _, done := range e.harnesses.closing {
		pending = append(pending, done)
	}
	e.runsMu.Unlock()
	for _, done := range pending {
		<-done
	}
}

// Called only after a committed fence or authorized checkout unbind. A probe
// holds a run lock but isn't in the active-turn map that cancelRuns drains.
func (e *Engine) forgetHarness(id string) error {
	e.runsMu.Lock()
	if cancel := e.harnessProbes[id]; cancel != nil {
		cancel()
	}
	p := e.detachHarnessLocked(id)
	done := e.harnesses.closing[id]
	e.harnesses.catalogs = slices.DeleteFunc(e.harnesses.catalogs, func(entry harnessCatalog) bool { return entry.id == id })
	e.runsMu.Unlock()
	if p != nil {
		return e.retireHarness(id, p)
	}
	if done != nil {
		<-done
	}
	return nil
}
