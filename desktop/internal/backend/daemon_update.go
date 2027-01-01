package backend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func updateInProgress() error {
	// This is a local refusal before dispatch, not a lost command to reconcile.
	return hostapi.NewError(hostapi.CodePreconditionFailed, "Desktop is draining for an update; new work is paused")
}

func turnCount(workspaces []hostapi.ManagedWorkspaceView) int {
	n := 0
	for _, w := range workspaces {
		i := w.Inventory
		n += len(i.ActiveRunSessions) + i.ActiveJobs + i.AdmittingJobs
	}
	return n
}

// updateTarget is a snapshot, not an attachment. Discovery and inspection must never
// ensure a daemon, register a client, open a workspace or trigger a pending restart.
type updateTarget struct {
	client   *hostclient.Client
	endpoint daemonEndpoint
	token    string // only for a verified default daemon
	version  string
	peer     *drainPeer
}

func (d *daemonConn) updateTarget(ctx context.Context) (updateTarget, error) {
	var target updateTarget
	if err := ctx.Err(); err != nil {
		return target, err
	}
	d.mu.Lock()
	control, endpoint, blocked := d.control, d.endpoint, d.restartBlocked
	target.token = d.record.Token
	d.mu.Unlock()
	if !d.managed {
		return updateTarget{client: control, endpoint: endpoint}, nil
	}
	if blocked == "unconfirmed" {
		return target, hostapi.NewError(hostapi.CodeOutcomeUnknown, "the previous daemon stop is unconfirmed; check its status before updating")
	}
	live, err := d.discovery(ctx)
	if err != nil {
		return target, err
	}
	if live.Running != nil && !*live.Running {
		// Settings can leave a cached client after a clean stop. The profile lock
		// is authoritative only for its own directory, and a still-answering
		// resident contradicts discovery even if its rendezvous files vanished.
		if live.Endpoint.ServerInstanceID != "" || (endpoint.SocketPath != "" && live.RuntimeDir != filepath.Dir(endpoint.SocketPath)) {
			return target, hostapi.NewError(hostapi.CodePreconditionFailed, "cannot verify the stopped daemon profile for update")
		}
		if control != nil {
			if _, err := control.DaemonHealth(ctx); err == nil {
				return target, hostapi.NewError(hostapi.CodePreconditionFailed, "the connected daemon is still running despite stopped discovery")
			} else if !isHostCode(err, hostapi.CodeUnavailable) {
				return target, err
			}
		}
		return target, nil
	}
	if !live.VerifiedDefault || live.Endpoint.ServerInstanceID == "" {
		return target, hostapi.NewError(hostapi.CodePreconditionFailed, "cannot verify the default daemon for update")
	}
	if endpoint.ServerInstanceID != "" {
		d.mu.Lock()
		err := d.verifyDiscovery(live)
		d.mu.Unlock()
		if err != nil {
			return target, err
		}
	}
	target.endpoint = live.Endpoint
	if target.token == "" {
		record, err := d.readRecord()
		if err != nil {
			return target, err
		}
		target.token = record.Token
	}
	if control != nil {
		target.version = control.Handshake().ProductVersion
	}
	peer, err := pinDrainPeer(ctx, target.endpoint, target.token, target.version)
	if err != nil {
		return target, err
	}
	target.version = peer.health.ProductVersion
	// The Welcome screen can have a resident daemon but no control connection yet.
	// Apply the same no-downgrade rule even when no workspace was ever attached.
	resident := daemonConn{endpoint: live.Endpoint, companion: live.Companion, verified: true}
	if _, refusal := resident.buildMismatch(target.version); refusal != "" || blocked == "unverified" || blocked == "newer" {
		peer.transport.Close()
		return target, hostapi.NewError(hostapi.CodePreconditionFailed, "cannot retire a newer or unverified daemon for update")
	}
	target.peer, target.client = peer, peer.Client
	return target, nil
}

func (t *updateTarget) activity(ctx context.Context, quiescing bool) (int, error) {
	var health hostapi.DaemonHealthView
	if t.peer != nil && !quiescing {
		health = t.peer.health
	} else {
		var err error
		health, err = t.client.DaemonHealth(ctx)
		if err != nil {
			return 0, err
		}
	}
	if health.ServerInstanceID != t.endpoint.ServerInstanceID || (quiescing && health.State != hostapi.DaemonStateQuiescing) ||
		(!quiescing && health.State != hostapi.DaemonStateReady && health.State != hostapi.DaemonStateDegraded) {
		return 0, hostapi.NewError(hostapi.CodePreconditionFailed, "daemon changed during update")
	}
	list, err := t.client.WorkspaceList(ctx)
	if err != nil {
		return 0, err
	}
	if health.WorkspaceCount != len(list.Workspaces) {
		return 0, hostapi.NewError(hostapi.CodePreconditionFailed, "cannot inspect every active workspace; check the daemon before updating")
	}
	return turnCount(list.Workspaces), nil
}

// UpdateActivity samples turns and jobs across the daemon, including detached workspaces.
// Observers are not turns. Core alone decides whether other resources permit a clean stop.
func (r *Runtime) UpdateActivity(ctx context.Context) (int, error) {
	target, err := r.daemon.updateTarget(ctx)
	if err != nil || target.client == nil {
		return 0, err
	}
	if target.peer != nil {
		defer target.peer.transport.Close()
	}
	pending := int(r.daemon.submitting.Load())
	n, err := target.activity(ctx, false)
	return max(n, pending), err
}

// DrainForUpdate keeps the local fence until app exit or a failed installer launch.
// Serialize with workspace switches and explicit restarts, not with active turns.
func (r *Runtime) DrainForUpdate(ctx context.Context, progress func(int)) (err error) {
	d := r.daemon
	if !r.lifecycle.TryLock() {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "workspace or daemon is changing; retry the update")
	}
	defer r.lifecycle.Unlock()
	// Never overlap an ensure or automatic restart already inside client().
	if !d.mu.TryLock() {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "daemon connection is changing; retry the update")
	}
	alreadyUpdating := d.updating.Swap(true)
	d.mu.Unlock()
	if alreadyUpdating {
		return updateInProgress()
	}
	defer func() {
		if err != nil {
			d.updating.Store(false)
			if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
				err = errors.Join(ctx.Err(), err)
			}
		}
	}()
	target, err := d.updateTarget(ctx)
	if err != nil || target.client == nil {
		return err
	}
	if target.peer == nil {
		// External daemon: wait read-only, then let normal shutdown release our attachment.
		return target.wait(ctx, d, progress)
	}
	defer target.peer.transport.Close()
	if _, err := target.activity(ctx, false); err != nil {
		return err
	}
	// Even a cancelled request can already have committed quiesce. Re-check the same
	// instance on an independent pinned connection when unwinding a lost response.
	defer func() {
		if err != nil {
			err = errors.Join(err, target.resume())
		}
	}()
	q, err := updateDrain(ctx, target.client, hostapi.DrainActionQuiesce)
	if err != nil {
		return err
	}
	if q.State != hostapi.DaemonStateQuiescing {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "daemon did not enter update quiesce")
	}
	if err := target.wait(ctx, d, progress); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	result, err := updateDrain(ctx, target.client, hostapi.DrainActionStop)
	if err != nil || result.Unconfirmed || result.State != hostapi.DaemonStateStopping {
		if err == nil && result.State == hostapi.DaemonStateQuiescing {
			return hostapi.NewError(hostapi.CodePreconditionFailed, "daemon still has active resources; close terminals, servers or debug sessions and retry")
		}
		d.mu.Lock()
		d.restartBlocked = "unconfirmed"
		d.mu.Unlock()
		return errors.Join(hostapi.NewError(hostapi.CodeOutcomeUnknown, "daemon stop was not confirmed; check its status before updating"), err)
	}
	// A settled idle stop includes Core's writer drain and socket release. Never infer
	// either from a disconnect, unlink the socket ourselves, or start a replacement.
	d.close()
	r.updateWorkspace = r.detachRetiredWorkspace()
	return nil
}

func (t *updateTarget) wait(ctx context.Context, d *daemonConn, progress func(int)) error {
	for {
		// Snapshot after all local pre-fence submissions have returned, never before.
		if d.submitting.Load() == 0 {
			n, err := t.activity(ctx, t.peer != nil)
			if err == nil && progress != nil {
				progress(n)
			}
			if err != nil || n == 0 {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func updateDrain(ctx context.Context, c *hostclient.Client, action string) (hostapi.DaemonDrainResult, error) {
	meta := newCommandMeta(c, "update")
	var receipt *hostapi.CommandReceipt
	ctx = hostclient.WithReceiptSink(hostclient.WithCommand(ctx, meta), func(r *hostapi.CommandReceipt) { receipt = r })
	result, err := c.DaemonDrain(ctx, hostapi.DaemonDrainRequest{Action: action})
	if err != nil {
		return result, err
	}
	if receipt == nil || receipt.CommandNamespace != meta.CommandNamespace || receipt.CommandID != meta.CommandID ||
		receipt.Durability != hostapi.ReceiptDurabilityDurable || receipt.Phase != hostapi.PhaseSettled || receipt.Outcome != hostapi.OutcomeSucceeded {
		return result, hostapi.NewError(hostapi.CodeOutcomeUnknown, "no matching successful daemon drain receipt")
	}
	return result, nil
}

func (t *updateTarget) resume() error {
	ctx, cancel := context.WithTimeout(context.Background(), ReleaseTimeout)
	defer cancel()
	peer, err := pinDrainPeer(ctx, t.endpoint, t.token, t.version)
	if err != nil {
		return fmt.Errorf("could not verify daemon after drain: %w", err)
	}
	defer peer.transport.Close()
	if peer.health.State != hostapi.DaemonStateQuiescing {
		return nil
	}
	result, err := updateDrain(ctx, peer.Client, hostapi.DrainActionCancelQuiesce)
	if err != nil {
		return fmt.Errorf("could not resume daemon after update: %w", err)
	}
	if result.Unconfirmed || (result.State != hostapi.DaemonStateReady && result.State != hostapi.DaemonStateDegraded) {
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "daemon did not confirm that it resumed")
	}
	return nil
}

// ResumeAfterUpdateFailure reopens only the workspace retired by a confirmed stop.
// Close clears that intent so an app that is quitting cannot relaunch the daemon.
func (r *Runtime) ResumeAfterUpdateFailure() {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if !r.daemon.updating.Swap(false) || r.updateWorkspace == "" {
		return
	}
	path := r.updateWorkspace
	r.updateWorkspace = ""
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := r.openDaemonWorkspace(ctx, path); err != nil {
		r.daemon.mu.Lock()
		r.daemon.connectErr = err
		r.daemon.mu.Unlock()
	}
}
