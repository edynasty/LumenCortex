package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

type faultJobStore struct {
	*session.Store
	onUpdate func(context.Context, string, string, session.JobChange) (bool, error)
	onGet    func(context.Context, string) (Job, error)
	onQueued func(context.Context, string) (Job, error)
	onInsert func()
}

func (s *faultJobStore) InsertJob(ctx context.Context, j Job, queued, active int) error {
	if s.onInsert != nil {
		s.onInsert()
	}
	return s.Store.InsertJob(ctx, j, queued, active)
}

func (s *faultJobStore) QueuedJob(ctx context.Context, runnerID string) (Job, error) {
	if s.onQueued != nil {
		return s.onQueued(ctx, runnerID)
	}
	return s.Store.QueuedJob(ctx, runnerID)
}

func (s *faultJobStore) UpdateJob(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
	if s.onUpdate != nil {
		return s.onUpdate(ctx, id, from, c)
	}
	return s.Store.UpdateJob(ctx, id, from, c)
}

func (s *faultJobStore) GetJob(ctx context.Context, id string) (Job, error) {
	if s.onGet != nil {
		return s.onGet(ctx, id)
	}
	return s.Store.GetJob(ctx, id)
}

func faultOwner(t *testing.T, configure func(*faultJobStore)) (*Manager, *session.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := session.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	wrapped := &faultJobStore{Store: store}
	configure(wrapped)
	m, err := New(Options{Store: wrapped, StateDir: dir, Limits: func() config.Execution {
		return config.Execution{MaxConcurrentJobs: 1, MaxQueuedJobs: 8, JobOutputBytes: 65536, JobRetentionDays: 7}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, store
}

func awaitFault[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("fixture did not reach barrier")
		var zero T
		return zero
	}
}

func setFixtureRow(t *testing.T, s *session.Store, stmt string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite3", s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r, err := db.Exec(stmt, args...)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.RowsAffected(); n != 1 || err != nil {
		t.Fatalf("fixture changed %d rows: %v", n, err)
	}
}

// Park the owner at PID persistence, with an actual live handle already published. The peer
// writes a terminal/other owner/delete before this CAS or before the next monitor read.
func TestE1OwnerReapsOnLossOfAuthority(t *testing.T) {
	for _, mode := range []string{"terminal", "deleted", "unknown", "changed-owner", "pid-cas-lost", "pid-write-error", "monitor-read-error"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			pidSeen, resume := make(chan int, 1), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			fault := errors.New("injected store unavailable")
			m, store := faultOwner(t, func(s *faultJobStore) {
				s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
					if c.PID != nil {
						if mode == "pid-write-error" || mode == "pid-cas-lost" {
							pidSeen <- *c.PID
							<-resume
							if mode == "pid-write-error" {
								return false, fault
							}
						} else {
							ok, err := s.Store.UpdateJob(ctx, id, from, c)
							pidSeen <- *c.PID
							<-resume
							return ok, err
						}
					}
					return s.Store.UpdateJob(ctx, id, from, c)
				}
				if mode == "monitor-read-error" {
					s.onGet = func(ctx context.Context, id string) (Job, error) {
						select {
						case <-resume:
							return Job{}, fault
						default:
							return s.Store.GetJob(ctx, id)
						}
					}
				}
			})
			job, err := m.Submit(ctx, Spec{Command: "exec sleep 30", Workspace: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			pid := awaitFault(t, pidSeen)
			if pid <= 0 || !processAlive(pid) {
				t.Fatalf("no live owner process at barrier: %d", pid)
			}
			// A local observer already registered before either the external transition
			// or the worker's loss of the terminal CAS must wake on either exit path.
			w, unwatch := m.watch([]string{job.ID})
			defer unwatch()
			switch mode {
			case "terminal", "unknown":
				state := session.JobCancelled
				if mode == "unknown" {
					state = session.JobOutcomeUnknown
				}
				setFixtureRow(t, store, `UPDATE jobs SET state=?, error='external writer' WHERE job_id=?`, state, job.ID)
			case "deleted":
				setFixtureRow(t, store, `DELETE FROM jobs WHERE job_id=?`, job.ID)
			case "changed-owner", "pid-cas-lost":
				setFixtureRow(t, store, `UPDATE jobs SET runner_id='different-owner', pid=NULL, error='new owner' WHERE job_id=?`, job.ID)
			}
			saved, savedErr := store.GetJob(ctx, job.ID)
			release()
			awaitFault(t, w.ch)
			row, err := store.GetJob(ctx, job.ID)
			if processAlive(pid) {
				t.Fatalf("live managed group %d survived worker settlement", pid)
			}
			switch mode {
			case "deleted":
				if !errors.Is(err, session.ErrNotFound) {
					t.Fatalf("deleted row was restored: %+v %v", row, err)
				}
			case "monitor-read-error", "pid-write-error":
				if err != nil || row.State != session.JobOutcomeUnknown || !errors.Is(m.Close(), fault) {
					t.Fatalf("cleanup failure hidden: row=%+v read=%v close=%v", row, err, m.Close())
				}
			default:
				if savedErr != nil || err != nil || !reflect.DeepEqual(saved, row) {
					t.Fatalf("old owner overwrote row: before=%+v after=%+v err=%v", saved, row, err)
				}
				if mode == "unknown" && m.Close() == nil {
					t.Fatal("Close silently accepted external unknown outcome")
				}
			}
		})
	}
}

func TestWorkerRecoversStorageFaultWithoutResubmission(t *testing.T) {
	for _, phase := range []string{"read", "claim", "claim-committed", "finish", "finish-committed"} {
		t.Run(phase, func(t *testing.T) {
			fault := errors.New("temporary store failure")
			var failures, launches int
			var receipts []session.JobChange
			m, _ := faultOwner(t, func(s *faultJobStore) {
				s.onQueued = func(ctx context.Context, runner string) (Job, error) {
					row, err := s.Store.QueuedJob(ctx, runner)
					// Exhaust both the startup and submission wake-ups even
					// when one was still buffered as the insert committed.
					if err == nil && phase == "read" && failures < 3 {
						failures++
						return Job{}, fault
					}
					return row, err
				}
				s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
					if c.PID != nil {
						launches++
					}
					claim := from == session.JobQueued && c.State == session.JobRunning
					finish := from == session.JobRunning && session.JobTerminal(c.State)
					if finish {
						receipts = append(receipts, c)
					}
					if (claim && phase == "claim" || finish && phase == "finish") && failures < 3 {
						failures++
						return false, fault
					}
					moved, err := s.Store.UpdateJob(ctx, id, from, c)
					if moved && (claim && phase == "claim-committed" || finish && phase == "finish-committed") {
						failures++
						return false, fault // SQLite committed, but the acknowledgement was lost
					}
					return moved, err
				}
			})
			ws := t.TempDir()
			job, err := m.Submit(t.Context(), Spec{Workspace: ws, Command: "printf x >> calls; printf abc; printf de >&2; exit 7"})
			if err != nil {
				t.Fatal(err)
			}
			row, ended, err := m.Wait(t.Context(), []string{job.ID}, 5*time.Second)
			if err != nil || !ended || row.State != session.JobFailed || row.ExitCode == nil || *row.ExitCode != 7 || row.StdoutBytes != 3 || row.StderrBytes != 2 || row.RunnerID != m.RunnerID() {
				t.Fatalf("terminal receipt: %+v, ended=%t err=%v", row, ended, err)
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile(filepath.Join(ws, "calls"))
			if err != nil || string(calls) != "x" || launches != 1 || failures == 0 {
				t.Fatalf("faults=%d launches=%d effects=%q err=%v", failures, launches, calls, err)
			}
			if phase == "finish" && len(receipts) != 4 || phase == "finish-committed" && len(receipts) != 1 {
				t.Fatalf("unexpected write attempts: %d", len(receipts))
			}
			for _, c := range receipts {
				if !reflect.DeepEqual(c, receipts[0]) || c.ExpectedRunnerID != row.RunnerID || !row.FinishedAt.Equal(*c.FinishedAt) {
					t.Fatalf("terminal receipt or owner changed across attempts: %+v", c)
				}
			}
		})
	}
}

func TestWorkerQueueOutageIsVisibleAndSelfHealing(t *testing.T) {
	fault := errors.New("queue inaccessible")
	restored, started := make(chan struct{}), make(chan struct{})
	m, store := faultOwner(t, func(s *faultJobStore) {
		s.onQueued = func(ctx context.Context, runner string) (Job, error) {
			job, err := s.Store.QueuedJob(ctx, runner)
			if err == nil {
				select {
				case <-restored:
				default:
					return Job{}, fault
				}
			}
			return job, err
		}
		s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
			if c.PID != nil {
				close(started)
			}
			return s.Store.UpdateJob(ctx, id, from, c)
		}
	})
	ctx := t.Context()
	job, err := m.Submit(ctx, Spec{RunID: "blocked", Workspace: t.TempDir(), Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ended, err := m.Wait(ctx, []string{job.ID}, 5*time.Second); ended || !errors.Is(err, fault) {
		t.Fatalf("queue outage hidden: ended=%t err=%v", ended, err)
	}
	if _, err := m.ActiveForRun(ctx, job.RunID); !errors.Is(err, fault) || !strings.Contains(err.Error(), job.ID) {
		t.Fatalf("gate did not identify failed queue: %v", err)
	}
	if row, err := store.GetJob(ctx, job.ID); err != nil || row.State != session.JobQueued {
		t.Fatalf("job moved before recovery: %+v %v", row, err)
	}
	close(restored) // no new submission or worker signal
	awaitFault(t, started)
	if row, ended, err := m.Wait(ctx, []string{job.ID}, 5*time.Second); err != nil || !ended || row.State != session.JobCompleted {
		t.Fatalf("queue did not recover: %+v %v", row, err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDrainResolvesInterruptedClaimWithoutLaunching(t *testing.T) {
	committed, interrupted := make(chan struct{}), make(chan struct{})
	m, store := faultOwner(t, func(s *faultJobStore) {
		s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
			moved, err := s.Store.UpdateJob(ctx, id, from, c)
			if moved && from == session.JobQueued && c.State == session.JobRunning {
				close(committed)
				select {
				case <-ctx.Done():
					close(interrupted)
					return false, ctx.Err()
				case <-time.After(5 * time.Second):
					return false, errors.New("dequeue context was not cancelled")
				}
			}
			return moved, err
		}
	})
	ws := t.TempDir()
	job, err := m.Submit(t.Context(), Spec{Command: "printf x > launched", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	awaitFault(t, committed)
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-interrupted:
	default:
		t.Fatal("drain did not cancel the in-flight claim")
	}
	if row, err := store.GetJob(t.Context(), job.ID); err != nil || row.State != session.JobCancelled || row.PID != 0 {
		t.Fatalf("claim escaped drain: %+v %v", row, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "launched")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command launched while draining: %v", err)
	}
}

func failTerminalWrites(t *testing.T, fault error) (*Manager, *session.Store) {
	t.Helper()
	return faultOwner(t, func(s *faultJobStore) {
		s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
			if from == session.JobRunning && session.JobTerminal(c.State) {
				return false, fault
			}
			return s.Store.UpdateJob(ctx, id, from, c)
		}
	})
}

func assertTerminalFault(t *testing.T, m *Manager, store *session.Store, id, runID string, fault error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, wait := range []func(context.Context, []string, time.Duration) (Job, bool, error){m.Wait, m.WaitForDecision} {
		if _, ended, err := wait(ctx, []string{id}, 0); ended || !errors.Is(err, fault) || !strings.Contains(err.Error(), id) {
			t.Fatalf("unconfirmed receipt hidden: ended=%t err=%v", ended, err)
		}
	}
	if err := m.WaitRevoked(ctx, []string{id}); !errors.Is(err, fault) {
		t.Fatalf("revocation accepted missing receipt: %v", err)
	}
	if _, err := m.ActiveForRun(ctx, runID); !errors.Is(err, fault) || !strings.Contains(err.Error(), id) {
		t.Fatalf("gate failed to surface storage error: %v", err)
	}
	if rows, err := m.ActiveForRun(ctx, "unrelated"); err != nil || len(rows) != 0 {
		t.Fatalf("other run poisoned: %+v %v", rows, err)
	}
	if err := m.Close(); !errors.Is(err, fault) {
		t.Fatalf("cleanup failure lost: %v", err)
	}
	row, err := store.GetJob(ctx, id)
	if err != nil || row.State != session.JobRunning || !row.FinishedAt.IsZero() || row.PID <= 0 || processAlive(row.PID) {
		t.Fatalf("invented terminal state or live process after failed write: %+v %v", row, err)
	}
}

func TestWorkerTerminalStorageFailureReachesGateAndWaiters(t *testing.T) {
	fault := errors.New("terminal write denied")
	m, store := failTerminalWrites(t, fault)
	job, err := m.Submit(t.Context(), Spec{Command: "true", Workspace: t.TempDir(), RunID: "failed-write"})
	if err != nil {
		t.Fatal(err)
	}
	assertTerminalFault(t, m, store, job.ID, job.RunID, fault)
}

func TestE1CloseJoinsPersistenceFailuresAndDrains(t *testing.T) {
	ctx := context.Background()
	qerr, ferr := errors.New("queued cancel denied"), errors.New("finish denied")
	published := make(chan int, 1)
	m, s := faultOwner(t, func(s *faultJobStore) {
		s.onUpdate = func(ctx context.Context, id, from string, c session.JobChange) (bool, error) {
			switch {
			case from == session.JobQueued && c.State == session.JobCancelled:
				return false, qerr
			case from == session.JobRunning && session.JobTerminal(c.State):
				return false, ferr
			}
			ok, err := s.Store.UpdateJob(ctx, id, from, c)
			if c.PID != nil {
				published <- *c.PID
			}
			return ok, err
		}
	})
	spec := Spec{Command: "exec sleep 30", Workspace: t.TempDir()}
	running, err := m.Submit(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	pid := awaitFault(t, published)
	queued, err := m.Submit(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- m.Close() }()
	}
	for range 2 {
		err := awaitFault(t, results)
		if !errors.Is(err, qerr) || !errors.Is(err, ferr) || !strings.Contains(err.Error(), queued.ID) || !strings.Contains(err.Error(), running.ID) {
			t.Fatalf("incomplete Close error: %v", err)
		}
	}
	for id, state := range map[string]string{running.ID: session.JobRunning, queued.ID: session.JobQueued} {
		if row, err := s.GetJob(ctx, id); err != nil || row.State != state {
			t.Fatalf("unexpected cleanup claim for %s: %+v %v", id, row, err)
		}
	}
	if processAlive(pid) {
		t.Fatalf("own process %d survived failed close", pid)
	}
}

func TestE1CancelAllQueuedBeyondListLimit(t *testing.T) {
	m, store := faultOwner(t, func(*faultJobStore) {})
	ctx := context.Background()
	const sid = "session_big"
	if err := store.Create(ctx, session.Session{ID: sid, Goal: "batch"}); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	for i := range 501 {
		row := session.Job{ID: fmt.Sprintf("large_%d", i), SessionID: sid, Kind: "shell", Source: session.JobSourceHost,
			Workspace: workspace, Command: "true", State: session.JobQueued, RunnerID: "not-this-owner", RunnerPID: os.Getpid(), CreatedAt: time.Now().UTC()}
		if err := store.InsertJob(ctx, row, 1024, 8); err != nil {
			t.Fatal(err)
		}
	}
	n, err := m.CancelSession(ctx, sid)
	if n != 501 || err != nil {
		t.Fatalf("only %d of 501 confirmed: %v", n, err)
	}
}

func TestE1CloseWaitsForAdmittedSubmit(t *testing.T) {
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	m, s := faultOwner(t, func(s *faultJobStore) { s.onInsert = func() { close(entered); <-resume } })
	type submitResult struct {
		j   Job
		err error
	}
	result := make(chan submitResult, 1)
	go func() {
		j, err := m.Submit(context.Background(), Spec{Command: "exec sleep 30", Workspace: filepath.Dir(s.Path())})
		result <- submitResult{j, err}
	}()
	awaitFault(t, entered)
	done := make(chan error, 1)
	go func() { done <- m.Close() }()
	awaitFault(t, m.stop)
	release()
	insert := awaitFault(t, result)
	if insert.err != nil {
		t.Fatal(insert.err)
	}
	if err := awaitFault(t, done); err != nil {
		t.Fatal(err)
	}
	if j, err := s.GetJob(context.Background(), insert.j.ID); err != nil || j.State != session.JobCancelled || j.PID != 0 {
		t.Fatalf("submit escaped shutdown: %+v %v", j, err)
	}
}

func TestE1ClaimExitWakesLocalObserver(t *testing.T) {
	entered, release := blockFirstClaim(t)
	defer release()
	m, s, _ := newManager(t, defaultLimits())
	ctx := context.Background()
	job, err := m.Submit(ctx, Spec{Command: "true", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	awaitFault(t, entered)
	w, unwatch := m.watch([]string{job.ID})
	defer unwatch()
	// This watcher has no timer: a fallback poll cannot hide a missed local wake.
	if ok, err := s.UpdateJob(ctx, job.ID, session.JobRunning, session.JobChange{State: session.JobOutcomeUnknown}); err != nil || !ok {
		t.Fatalf("external move %t %v", ok, err)
	}
	release()
	awaitFault(t, w.ch)
	if row, err := s.GetJob(ctx, job.ID); err != nil || row.State != session.JobOutcomeUnknown || row.PID != 0 {
		t.Fatalf("claim cleanup %+v %v", row, err)
	}
}
