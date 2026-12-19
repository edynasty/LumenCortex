package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Editing is Core's: the revision store, the diff and the write leases all live there. This adapter
// exposes the host-side view the Desktop inspector shows; the live edit.* events reach the page as the
// runtime events they are, and the page projects them.

type WriteLease = lcx.WriteLease
type WriteLeaseRequest = lcx.WriteLeaseRequest

// WriteLeases lists the active leases of the workspace, expired ones already dropped.
func (r *Runtime) WriteLeases(ctx context.Context) ([]WriteLease, error) {
	e, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	leases, err := e.WriteLeases(ctx)
	if err != nil {
		return nil, err
	}
	if leases == nil {
		leases = []WriteLease{}
	}
	return leases, nil
}

// AcquireWriteLease takes or renews a lease for a holder; another holder's overlapping lease is a
// conflict naming that holder.
func (r *Runtime) AcquireWriteLease(ctx context.Context, req WriteLeaseRequest) (WriteLease, error) {
	e, err := r.currentEngine()
	if err != nil {
		return WriteLease{}, err
	}
	return e.AcquireWriteLease(ctx, req)
}

// ReleaseWriteLeaseRequest names the lease issued by the Host and its checkout scope.
// An empty SessionID selects workspace scope.
type ReleaseWriteLeaseRequest struct {
	SessionID string `json:"sessionId"`
	LeaseID   string `json:"leaseId"`
}

// ReleaseWriteLease drops a Host lease by ID under the authenticated owner and scope.
func (r *Runtime) ReleaseWriteLease(ctx context.Context, req ReleaseWriteLeaseRequest) error {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	_, err = h.client.ReleaseWriteFileLease(ctx, hostapi.WriteFileLeaseReleaseRequest{Scope: h.client.Session(req.SessionID), LeaseID: req.LeaseID})
	return err
}

// FileRevision reads the editing revision of one workspace file. Core returns "" for a file that
// does not exist and refuses a path outside the workspace; the UI shows the revision an
// edit.committed event reported next to this value.
func (r *Runtime) FileRevision(ctx context.Context, path string) (string, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return "", err
	}
	view, err := h.client.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: h.client.Workspace(), Path: path})
	return view.Revision, err
}

// EditDiff renders the unified diff of a committed change between the revisions an event reported.
// An empty afterRev means the current content, an empty beforeRev a file that did not exist. Core
// holds a bounded recent history; an evicted revision is refused (`unknown_rev`), never approximated.
func (r *Runtime) EditDiff(ctx context.Context, path, beforeRev, afterRev string) (string, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return "", err
	}
	view, err := h.client.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: h.client.Workspace(), Path: path, BeforeRev: beforeRev, AfterRev: afterRev})
	return view.Patch, err
}

// EditSnapshot reports what this host verified about editing: the live lease count Core answered.
//
// It carries no "diff available" flag. Core's diff needs a revision it still holds for one path, and
// Core exposes no workspace-wide capability query, so any such flag would be an assertion the adapter
// never checked (HB-03). A diff call reports its own refusal instead: Core's unknown_rev means the
// bounded history no longer holds that revision, and the panel shows it.
type EditSnapshot struct {
	// LeaseCount is the number of live write leases; the list itself is WriteLeases.
	LeaseCount int `json:"leaseCount"`
}

// EditSnapshot reads the live lease count from Core.
func (r *Runtime) EditSnapshot(ctx context.Context) (EditSnapshot, error) {
	leases, err := r.WriteLeases(ctx)
	if err != nil {
		return EditSnapshot{}, err
	}
	return EditSnapshot{LeaseCount: len(leases)}, nil
}
