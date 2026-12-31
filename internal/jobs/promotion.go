package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/streambuf"
)

// The process is already running: neither a queued row nor a worker slot is
// appropriate. The same transactional session fence and active-run limit still
// apply. Insert the running row before creating files (including vs. a sweep).
func (m *Manager) promote(ctx context.Context, job Job, p *shell.Foreground, limits config.Execution, allowed bool) (Job, error) {
	cmd := &execCommand{cmd: p.Cmd, managed: p.Process, foreground: p}
	job.State, job.StartedAt, job.PID = session.JobRunning, p.StartedAt, cmd.Pid()
	if err := m.store.InsertJob(ctx, job, 0, MaxActivePerRun); err != nil {
		if errors.Is(err, ErrRunJobLimit) {
			// Refused inside the insert transaction, before any row, file or stream
			// changed hands: the foreground runner still owns the process.
			err = fmt.Errorf("%w: %w", shell.ErrPromotionDeclined, err)
		}
		return Job{}, err
	}
	out, err := newJobOutput(m.jobDir(job.ID), limits.JobOutputBytes)
	if err == nil {
		prepareLeaseOutput(job, out)
		err = p.Redirect(out.stdout, out.stderr, func(stdout, stderr streambuf.Snapshot) error {
			if err := out.stdout.seed(stdout); err != nil {
				return err
			}
			return out.stderr.seed(stderr)
		})
	}
	if err != nil {
		// We own the row, but did not switch the streams. Fence the process
		// before making its terminal failure visible. Wait releases containment;
		// the runner can still report the original bounded foreground output.
		killErr := p.Process.Kill()
		waitErr := p.Wait()
		if errors.Is(waitErr, shell.ErrCleanup) {
			err = errors.Join(err, waitErr)
		}
		if out != nil {
			err = errors.Join(err, out.Close())
		}
		err = errors.Join(err, killErr)
		persistErr := m.finish(job, out, session.JobOutcomeUnknown, intPtr(-1), err.Error())
		return Job{}, errors.Join(err, persistErr)
	}
	rj := &runningJob{jobID: job.ID, output: out, cmd: cmd, settled: make(chan struct{})}
	if job.Timeout == 0 && job.Source == session.JobSourceAgent {
		rj.lease = newLease(job, limits, allowed)
		activity := p.Activity()
		rj.lease.foreground = &activity
	}
	m.mu.Lock()
	m.active[job.ID] = rj
	closed := m.closed
	if job.Timeout > 0 {
		rj.timeout = time.AfterFunc(time.Until(p.StartedAt.Add(job.Timeout)), func() { m.terminate(rj, stopReason{kind: stopTimed, message: timedOutMessage(job.Timeout)}) })
	}
	m.wg.Add(1) // Close joins admissions before it waits for promoted monitors.
	m.mu.Unlock()
	if closed {
		m.terminate(rj, stopReason{kind: stopClosed, message: "engine closed"})
	} else if job.Timeout > 0 && !time.Now().Before(p.StartedAt.Add(job.Timeout)) {
		m.terminate(rj, stopReason{kind: stopTimed, message: timedOutMessage(job.Timeout)})
	} else if ctx.Err() != nil {
		m.terminate(rj, stopReason{kind: stopCancel, message: "foreground cancelled during promotion"})
	}
	m.emit(job.ID)
	untrack := resource.TrackChild(cmd.cmd)
	go func() {
		defer m.wg.Done()
		defer m.removeRunning(job.ID, rj)
		waitErr, monitorErr := m.waitCommand(context.Background(), job.ID, rj, cmd)
		untrack()
		m.settleProcess(job, rj, cmd, waitErr, monitorErr)
	}()
	return job, nil
}
