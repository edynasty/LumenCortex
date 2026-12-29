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
	launch    acpclient.Launch
	checkout  string
	epoch     int64
	idleSince time.Time
	lease     *runlock.Lock
}

func (p *harnessPeer) matches(launch acpclient.Launch) bool {
	return reflect.DeepEqual(p.launch, launch)
}

func (p *harnessPeer) close() error {
	return errors.Join(p.Close(), p.lease.Release())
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

func (e *Engine) ownerCheckoutLease(id, path string) (*ownerCheckoutLease, error) {
	l := new(ownerCheckoutLease)
	e.runsMu.Lock()
	p := e.harnesses.idle[id]
	var shared *runlock.Lock
	if p != nil && p.launch.Dir == path {
		shared, p.lease = p.lease, nil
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
				delete(e.harnesses.idle, id)
				e.runsMu.Unlock()
				return errors.Join(err, p.close())
			}
			p.lease = lease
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
	if len(entries) == maxIdleHarnesses {
		entries = slices.Delete(entries, 0, 1)
	}
	e.harnesses.catalogs = append(entries, harnessCatalog{id: id, epoch: epoch, info: info})
}

func (e *Engine) takeHarness(ctx context.Context, id string, epoch int64, t *harnessTurn, launch acpclient.Launch) (*harnessPeer, error) {
	e.runsMu.Lock()
	p := e.harnesses.idle[id]
	delete(e.harnesses.idle, id)
	e.runsMu.Unlock()
	if p != nil {
		// Environment, MCP grants, executable, checkout and remote ownership
		// all have to match. The previous run might have been on another host.
		if p.epoch+1 == epoch && p.checkout == t.checkout && p.Info().SessionID == t.remoteID &&
			time.Since(p.idleSince) < harnessIdleTimeout && p.matches(launch) && p.Alive() {
			p.epoch = epoch
			return p, nil
		}
		if err := p.close(); err != nil {
			return nil, err
		}
	}
	p = &harnessPeer{launch: launch, checkout: t.checkout, epoch: epoch}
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
	e.runsMu.Lock()
	if !e.closing && ctx.Err() == nil && p.Alive() {
		if e.harnesses.idle == nil {
			e.harnesses.idle = make(map[string]*harnessPeer)
		}
		if len(e.harnesses.idle) >= maxIdleHarnesses {
			var oldest string
			for key, old := range e.harnesses.idle {
				if retire == nil || old.idleSince.Before(retire.idleSince) {
					oldest, retire = key, old
				}
			}
			delete(e.harnesses.idle, oldest)
		}
		p.idleSince = time.Now()
		e.harnesses.idle[id] = p
	} else {
		retire = p
	}
	e.runsMu.Unlock()
	if retire != nil {
		e.closeHarnessPeer(retire)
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
	var expired []*harnessPeer
	for id, p := range e.harnesses.idle {
		if now.Sub(p.idleSince) >= harnessIdleTimeout || !p.Alive() {
			delete(e.harnesses.idle, id)
			expired = append(expired, p)
		}
	}
	e.runsMu.Unlock()
	for _, p := range expired {
		e.closeHarnessPeer(p)
	}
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
	idle := e.harnesses.idle
	e.harnesses.idle, e.harnesses.catalogs = nil, nil
	e.runsMu.Unlock()
	var wg sync.WaitGroup
	for _, p := range idle {
		wg.Go(func() { e.closeHarnessPeer(p) })
	}
	wg.Wait()
}

// Called only after a committed fence or authorized checkout unbind. A probe
// holds a run lock but isn't in the active-turn map that cancelRuns drains.
func (e *Engine) forgetHarness(id string) error {
	e.runsMu.Lock()
	if cancel := e.harnessProbes[id]; cancel != nil {
		cancel()
	}
	p := e.harnesses.idle[id]
	delete(e.harnesses.idle, id)
	e.harnesses.catalogs = slices.DeleteFunc(e.harnesses.catalogs, func(entry harnessCatalog) bool { return entry.id == id })
	e.runsMu.Unlock()
	if p != nil {
		return p.close()
	}
	return nil
}
