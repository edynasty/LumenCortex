package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

var errDispatchChange = errors.New("dispatch change limit or witness failed")

// The sampler owns its accumulators until joined. Preserve peaks and any
// negative observation even if later work undoes the offending edit. The
// independent final measurement is performed under the same checkout lease.
func (s *RunSupervisor) watchDispatch(ctx context.Context, run *managedRun, job dispatch.Job, baseline repository.DispatchBaseline) func() *dispatch.Changes {
	watch, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var peak *dispatch.Changes
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-watch.Done():
				return
			case <-ticker.C:
			}
			t, err := s.engine.store.DispatchTicket(watch, job)
			if watch.Err() != nil {
				return
			}
			if err != nil || t.State != "running" || t.Owner != job.Owner || t.Fence != job.Fence || time.Now().UnixMilli() >= t.UntilMS {
				run.stop(session.ErrFenced)
				return
			}
			measured, err := repository.MeasureDispatchChanges(watch, baseline, job.Order.Spec)
			if watch.Err() != nil {
				return
			}
			if err != nil {
				measured.Complete = false
			}
			if peak != nil {
				measured.Files = max(measured.Files, peak.Files)
				measured.Bytes = max(measured.Bytes, peak.Bytes)
				measured.PatchBytes = max(measured.PatchBytes, peak.PatchBytes)
			}
			peak = &measured
			if !measured.Complete || !measured.WithinScope || !measured.WithinLimits {
				run.stop(errDispatchChange)
				return
			}
		}
	}()
	return func() *dispatch.Changes {
		cancel()
		<-done
		return peak
	}
}

type dispatchGuard func(context.Context, func() error) error

// Reconciliation may finish an already verified issuance, never prepare a replacement
// Session or turn. Only absence of the ticket itself proves no admission.
func (s *RunSupervisor) ReconcileDispatch(ctx context.Context, job dispatch.Job, guard dispatchGuard) (dispatch.Evidence, error) {
	if !s.engine.dispatchIdentity(job) {
		return dispatch.Evidence{}, session.ErrRunAdmission
	}
	t, err := s.engine.store.DispatchTicket(ctx, job)
	// The negative result and tombstone fence a delayed Prepare. A missing
	// row alone is never evidence that the original request did not arrive.
	if errors.Is(err, session.ErrNotFound) && job.Target.RunID == "" && (job.State == "reconciling" || job.State == "cancelling" || job.State == "admitting") {
		if err = s.CancelDispatch(ctx, job); err != nil {
			return dispatch.Evidence{}, err
		}
		return s.engine.store.DispatchResult(ctx, job)
	}
	if err != nil {
		return dispatch.Evidence{}, err
	}
	if (t.State == "running" || t.State == "cancelled") && t.Target.RunID != "" && job.Order.SpecVersion == 2 && job.Order.Harness == dispatch.Native && job.Order.AcceptanceMode() == "checks" {
		return s.engine.recoverCandidate(ctx, t, job, guard)
	}
	if t.State != "settled" {
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	e, err := s.engine.store.DispatchResult(ctx, job)
	if errors.Is(err, session.ErrNotFound) {
		return dispatch.Evidence{}, errDispatchUnconfirmed
	}
	return e, err
}

func (s *RunSupervisor) AckDispatch(ctx context.Context, job dispatch.Job, ev dispatch.Evidence) error {
	if !s.engine.dispatchIdentity(job) {
		return session.ErrRunAdmission
	}
	return s.engine.store.AckDispatchResult(ctx, job, ev)
}

func (s *RunSupervisor) RenewDispatchTarget(ctx context.Context, lease dispatch.Lease) error {
	return s.engine.store.RenewDispatchTarget(ctx, lease)
}

func (s *RunSupervisor) SteerDispatch(ctx context.Context, job dispatch.Job, id, text string) (string, error) {
	if !s.engine.dispatchIdentity(job) || job.Order.Digest != dispatch.OrderDigest(job.Order) || job.Order.Harness != dispatch.Native {
		return "rejected", session.ErrRunAdmission
	}
	return s.engine.store.SteerDispatchTarget(ctx, job, id, text)
}

// Cancellation is allowed after business authority is gone. Match the
// ticket, not the Home's possibly missing Started acknowledgement. Before
// BeginRun the reserved Session ID can only belong to that one ticket.
func (s *RunSupervisor) CancelDispatch(ctx context.Context, job dispatch.Job) error {
	if !s.engine.dispatchIdentity(job) {
		return session.ErrRunAdmission
	}
	t, err := s.engine.store.CancelDispatchTarget(ctx, job)
	if err != nil || t.State == "settled" {
		return err
	}
	r := t.Target
	if r.SessionID == "" {
		// Cancel won before preparation; there cannot be an execution, a
		// process to reap, or an unknown charge. Seal the zero-spend fact.
		return s.engine.store.RecordDispatchCancellation(ctx, t)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[r.SessionID]
	if run == nil || run.terminal {
		return nil
	}
	if r.RunID == "" && run.runID == "" || r.RunID != "" && run.admissionID == r.RunID && (run.runID == "" || run.runID == r.RunID && run.epoch == r.Epoch) {
		s.requestCancelLocked(run)
		run.hostCancelled = true
		run.stop(agent.ErrUserStopped)
	}
	return nil
}
