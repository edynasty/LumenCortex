package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/internal/session"
)

const maxDrainWait = 30 * time.Second

type ipcRequestKey struct{}
type ipcRequest struct {
	done chan struct{}
	conn *TrackedConn
}

// Seal before taking a snapshot of admitted requests. The last drain command
// owns the final durable write and the response, so it cannot join itself.
func (s *IPCServer) sealRequests(owner *ipcRequest) {
	s.mu.Lock()
	s.draining.Store(true)
	if _, ok := s.requests[owner]; ok {
		delete(s.requests, owner)
		s.requestsDone.Done()
	}
	pending := make([]*connBinding, 0, len(s.requests))
	for r, cancel := range s.requests {
		pending = append(pending, &connBinding{tc: r.conn, cancel: cancel})
	}
	s.mu.Unlock()
	severBindings(pending)
}

type drainStop struct {
	owner                   *ipcRequest
	wait                    context.Context
	cancel                  context.CancelFunc
	work, settled, released chan struct{}
	unconfirmed             bool // published by work
	clean                   bool // only the initiating command accesses this
}

// startStoppingLocked is the point of no return, shared by RPC, Serve failure
// and process shutdown. No join or database read runs under d.mu.
func (d *Daemon) startStoppingLocked(ctx context.Context, stop *drainStop) {
	d.drainEpoch++
	d.stopping, d.quiescing = true, true
	d.workspaces.beginStop()
	var owner *ipcRequest
	if stop != nil {
		owner = stop.owner
	}
	d.ipc.mu.Lock()
	d.ipc.sealed = true
	d.ipc.mu.Unlock()
	go d.finishStop(ctx, stop, owner)
}

func (d *Daemon) finishStop(ctx context.Context, stop *drainStop, owner *ipcRequest) {
	d.ipc.sealRequests(owner)
	defer close(d.stopCh)
	// Cancellation wakes blocked streams and receipt waiters. A client cannot
	// extend the lifetime of the writer by withholding an HTTP request body.
	_ = d.instance.Listener.Close()
	<-d.serveDone
	d.ipc.requestsDone.Wait()
	bg := context.Background()
	var dirs []string
	if stop != nil {
		dirs = d.workspaces.stateDirs()
	}
	// Home supervisors own target references; join them before waiting for
	// workspace transitions. No pool lock spans settlement or SQLite close.
	unconfirmed := d.bots.close()
	unconfirmed = d.workspaces.StopAll(bg) || unconfirmed
	d.cleanup.close(bg)
	if stop != nil {
		for _, dir := range dirs {
			if err := migrate.WaitWriterDrain(bg, dir); err != nil {
				unconfirmed = true
			}
		}
		pending, err := d.globalReceipts.CleanupObligations(bg)
		stop.unconfirmed = unconfirmed || err != nil || len(pending) > 0
		close(stop.work)
		<-stop.settled
	}
	// No callback may access storage after this point. The response still
	// travels on its original authenticated connection, not the listener.
	d.stopErr = d.globalReceipts.Close()
	// Process exit retains HP-P2's durable cleanup obligations across restart.
	// Only an upgrade stop makes a replacement-readiness assertion.
	if stop != nil && stop.unconfirmed {
		d.stopErr = errors.Join(d.stopErr, errors.New("daemon: workspace teardown unconfirmed"))
	}
	// A terminal teardown failure is not permission for a second writer.
	// Retain instance ownership until process exit instead of advertising clean.
	if stop == nil || d.stopErr == nil {
		d.stopErr = errors.Join(d.stopErr, d.instance.Close())
	}
	if stop != nil {
		close(stop.released)
		if stop.owner != nil {
			<-stop.owner.done
		}
	}
	d.clients.CloseAllGates()
	httpCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := d.ipc.Shutdown(httpCtx); err != nil {
		_ = d.ipc.Close()
	}
}

func (d *Daemon) drain(ctx context.Context, client *AuthenticatedClient, p hostapi.DaemonDrainRequest, effect *GlobalEffect, initiator **drainStop) (hostapi.DaemonDrainResult, error) {
	out := hostapi.DaemonDrainResult{Workspaces: []hostapi.ManagedWorkspaceView{}}
	if p.WaitMS < 0 || p.WaitMS > int(maxDrainWait/time.Millisecond) {
		return out, hostapi.NewError(hostapi.CodeInvalidArgument, "waitMs must be between 0 and 30000")
	}
	switch p.Action {
	case hostapi.DrainActionCancelQuiesce, hostapi.DrainActionQuiesce, hostapi.DrainActionStop:
	default:
		return out, hostapi.NewError(hostapi.CodeInvalidArgument, "action must be quiesce, cancel_quiesce, or stop")
	}
	wait := time.Duration(p.WaitMS) * time.Millisecond
	stopping := p.Action == hostapi.DrainActionStop
	if stopping && wait == 0 {
		wait = 5 * time.Second
	}
	d.mu.Lock()
	if d.stopping {
		d.mu.Unlock()
		return out, hostapi.NewError(hostapi.CodePreconditionFailed, "daemon is already stopping")
	}
	d.quiescing = p.Action != hostapi.DrainActionCancelQuiesce
	d.drainEpoch++
	epoch := d.drainEpoch
	d.workspaces.SetQuiescing(d.quiescing)
	effect.MarkCommitted()
	d.mu.Unlock()
	if p.Action == hostapi.DrainActionCancelQuiesce {
		out.State = d.State()
		out.Workspaces = d.workspaces.List(ctx, client)
		return out, d.checkPostEffectHook(hostapi.MethodDaemonDrain)
	}
	var bounded context.Context
	var cancel context.CancelFunc
	if wait > 0 {
		bounded, cancel = context.WithTimeout(ctx, wait)
	} else {
		bounded, cancel = context.WithCancel(ctx)
	}
	// An unconfirmed stop never escalates after a timeout. Quiesce always
	// remains reversible, even if the last resource drains while waiting.
	clear := stopping && p.Confirm
	for !clear {
		clear = d.workspaces.canStopIdle(bounded)
		if clear {
			pending, err := d.globalReceipts.CleanupObligations(bounded)
			clear = err == nil && len(pending) == 0
		}
		if clear || p.WaitMS == 0 || bounded.Err() != nil {
			break
		}
		d.mu.Lock()
		superseded := d.drainEpoch != epoch
		d.mu.Unlock()
		if superseded {
			break
		}
		select {
		case <-bounded.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	var sealed []*host.WorkspaceFacade
	if stopping && clear && !p.Confirm {
		sealed, clear = d.workspaces.holdIdle(bounded)
	}
	d.mu.Lock()
	if stopping && clear && d.drainEpoch == epoch && (p.Confirm || bounded.Err() == nil) {
		owner, _ := ctx.Value(ipcRequestKey{}).(*ipcRequest)
		stop := &drainStop{owner: owner, wait: bounded, cancel: cancel, work: make(chan struct{}), settled: make(chan struct{}), released: make(chan struct{})}
		*initiator = stop
		d.startStoppingLocked(context.Background(), stop)
		d.mu.Unlock()
		out.State = hostapi.DaemonStateStopping
		select {
		case <-stop.work:
			stop.clean = !stop.unconfirmed && bounded.Err() == nil
		case <-bounded.Done():
		}
		out.Unconfirmed = !stop.clean
		if out.Unconfirmed {
			// A successful request is not a successful stop. Preserve the unknown
			// outcome, even if background teardown later completes.
			effect.disposition = session.HostDispositionOutcomeUnknown
		}
	} else {
		for _, f := range sealed {
			f.ResumeIdle()
		}
		d.mu.Unlock()
		out.State = d.State()
		out.Unconfirmed = stopping || !clear || bounded.Err() != nil
		out.Workspaces = d.workspaces.List(ctx, client)
		cancel()
	}
	return out, d.checkPostEffectHook(hostapi.MethodDaemonDrain)
}
