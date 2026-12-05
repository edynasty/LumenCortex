package daemon

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/procrt"
	"github.com/edynasty/LumenCortex/runtime"
)

// Cleanup obligations of cleanup_pending global receipts (SOL-P2-CONS-01 / NEON-P2-CONSOL-04).
//
// workspace.close with an unconfirmed teardown and mcp.config.update with an Engine that could not
// apply the new document commit a settled receipt whose side effect is durable but whose cleanup is
// not verified. The receipt counts against the unresolved budget, and neither a generic
// acknowledgement nor retention GC releases it. Core keeps the obligation instead: the receipt is
// committed with one durable row per Engine whose teardown it waits for (that Engine's workspace
// state directory and the pid of the daemon process that owned it), and a row is discharged only on
// verified evidence:
//
//   - In the owning daemon, once the Engine has left the workspace pool and its teardown reports
//     runtime.ShutdownClosed (finished, no cleanup error). An Engine still in the pool keeps serving,
//     so its obligation waits; a teardown that finished with an error is not verifiable in this
//     process and waits for a restart.
//   - After a restart (the exclusive daemon state lock proves the previous daemon released the
//     state), once the owning process no longer exists: a process that ends drops its in-process
//     Engines and the kernel releases their locks, and the crash guards of the processes they
//     started (shell commands, jobs, MCP servers) end those with it. A live owner pid (the same
//     process, or a reused pid) keeps the obligation protected and re-verified.
//
// When a receipt's last row is discharged its disposition is released: cleared when the original
// response was recorded, outcome_unknown when it was not (the caller never received a result, so
// only its explicit acknowledgement settles it). Phase, outcome, result, intent and command identity
// never change.
//
// A cleanup_pending global receipt without obligation rows predates obligation tracking: Commit
// refuses to write one, so no daemon of this binary leaves one behind. Its writer was an earlier
// daemon process, which the exclusive state ownership taken at startup proves has released the
// state, so startup releases it by the restart rule, the same way.

// cleanupRetryDefault is the first delay before Core re-verifies an unverified obligation; each
// failed attempt doubles it up to cleanupRetryMax.
const (
	cleanupRetryDefault = 5 * time.Second
	cleanupRetryMax     = 2 * time.Minute
)

// CleanupObligation is one Engine teardown a cleanup_pending global receipt waits for.
type CleanupObligation struct {
	Namespace string
	CommandID string
	StateDir  string
	OwnerPID  int
}

func insertCleanupObligationsIn(ctx context.Context, conn *sql.Conn, namespace, commandID string, stateDirs []string) error {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for _, dir := range stateDirs {
		if _, err := conn.ExecContext(ctx, `INSERT INTO global_cleanup_obligations(namespace, command_id, state_dir, owner_pid, created_at)
			VALUES(?, ?, ?, ?, ?)`, namespace, commandID, dir, os.Getpid(), at); err != nil {
			return err
		}
	}
	return nil
}

// CleanupObligations lists every recorded cleanup obligation.
func (g *GlobalReceiptStore) CleanupObligations(ctx context.Context) ([]CleanupObligation, error) {
	rows, err := g.db.QueryContext(ctx, `SELECT namespace, command_id, state_dir, owner_pid FROM global_cleanup_obligations
		ORDER BY created_at, namespace, command_id, state_dir`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CleanupObligation
	for rows.Next() {
		var o CleanupObligation
		if err := rows.Scan(&o.Namespace, &o.CommandID, &o.StateDir, &o.OwnerPID); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// DischargeCleanup records that the Engine teardown at stateDir that the cleanup_pending receipt
// (namespace, commandID) waits for is verified. When it was the receipt's last obligation, the
// receipt's disposition is released (cleared when a result was recorded, outcome_unknown when none
// was) and released reports true. Discharging an obligation that is no longer recorded is a no-op.
func (g *GlobalReceiptStore) DischargeCleanup(ctx context.Context, namespace, commandID, stateDir string) (released bool, err error) {
	err = g.writeTx(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `DELETE FROM global_cleanup_obligations WHERE namespace = ? AND command_id = ? AND state_dir = ?`,
			namespace, commandID, stateDir)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		var remaining int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM global_cleanup_obligations WHERE namespace = ? AND command_id = ?`,
			namespace, commandID).Scan(&remaining); err != nil {
			return err
		}
		if remaining > 0 {
			return nil
		}
		res, err = conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET disposition = CASE WHEN COALESCE(result_json, '') = '' THEN 'outcome_unknown' ELSE '' END, updated_at = ?
			WHERE namespace = ? AND command_id = ? AND disposition = 'cleanup_pending'`,
			time.Now().UTC().Format(time.RFC3339Nano), namespace, commandID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		released = n > 0
		return nil
	})
	return released, err
}

// releaseUntrackedCleanup releases every cleanup_pending global receipt that has no obligation row
// (see the comment at the top of this file), as the discharge of a last obligation would. Only daemon
// startup, under the exclusive state ownership and before any request is served, calls it.
func (g *GlobalReceiptStore) releaseUntrackedCleanup(ctx context.Context) (int64, error) {
	var n int64
	err := g.writeTx(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts
			SET disposition = CASE WHEN COALESCE(result_json, '') = '' THEN 'outcome_unknown' ELSE '' END, updated_at = ?
			WHERE disposition = 'cleanup_pending' AND NOT EXISTS (SELECT 1 FROM global_cleanup_obligations o
				WHERE o.namespace = host_command_receipts.namespace AND o.command_id = host_command_receipts.command_id)`,
			time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

type cleanupKey struct{ namespace, commandID string }

// cleanupEngine is one in-process Engine that cleanup_pending receipts wait for.
type cleanupEngine struct {
	stateDir string
	// holds counts effects that named this Engine and have not yet reported their receipt commit.
	holds int
	// keys are the committed receipts waiting for this Engine's verified teardown.
	keys     []cleanupKey
	verified bool
	// unverifiable: the teardown finished with an error; only a restart can verify it.
	unverifiable bool
	inFlight     bool
	delay        time.Duration
	next         time.Time
}

// cleanupOrphan is a durable obligation recorded by an earlier daemon (a previous process, or a
// previous Daemon in this one), verified only by the restart rule.
type cleanupOrphan struct {
	CleanupObligation
	delay time.Duration
	next  time.Time
}

// cleanupTracker verifies and discharges cleanup obligations for one Daemon.
type cleanupTracker struct {
	store *GlobalReceiptStore
	// inPool reports whether an Engine is still the live Engine of a pooled workspace.
	inPool func(*runtime.Engine) bool
	retry  time.Duration

	mu      sync.Mutex
	engines map[*runtime.Engine]*cleanupEngine
	orphans []*cleanupOrphan
	closed  bool

	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup
}

func newCleanupTracker(store *GlobalReceiptStore, inPool func(*runtime.Engine) bool, retry time.Duration) *cleanupTracker {
	if retry <= 0 {
		retry = cleanupRetryDefault
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &cleanupTracker{
		store:   store,
		inPool:  inPool,
		retry:   retry,
		engines: map[*runtime.Engine]*cleanupEngine{},
		ctx:     ctx,
		cancel:  cancel,
		wake:    make(chan struct{}, 1),
	}
}

// start loads the obligations earlier daemons recorded, discharges those the restart rule verifies
// now, and starts re-verifying the rest. It runs before the daemon serves any request.
func (t *cleanupTracker) start(ctx context.Context) error {
	if _, err := t.store.releaseUntrackedCleanup(ctx); err != nil {
		return err
	}
	recorded, err := t.store.CleanupObligations(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, o := range recorded {
		t.orphans = append(t.orphans, &cleanupOrphan{CleanupObligation: o, delay: t.retry, next: now})
	}
	t.verifyOrphans(ctx, now)
	t.wg.Add(1)
	go t.loop()
	return nil
}

// close stops re-verification and runs one last pass over the in-process Engines, which have all
// left the pool by then, so a teardown that finished is discharged before the store closes.
func (t *cleanupTracker) close(ctx context.Context) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	t.cancel()
	t.wg.Wait()

	t.mu.Lock()
	var due []*runtime.Engine
	for eng, e := range t.engines {
		if len(e.keys) > 0 && !e.unverifiable {
			due = append(due, eng)
		}
	}
	t.mu.Unlock()
	var wg sync.WaitGroup
	for _, eng := range due {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t.verifyEngine(ctx, eng)
		}()
	}
	wg.Wait()
}

// hold registers an Engine an effect names before its receipt commits, so a teardown verified in
// the meantime is not lost.
func (t *cleanupTracker) hold(eng *runtime.Engine) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.engines[eng]
	if e == nil {
		e = &cleanupEngine{stateDir: eng.StateInfo().Path, delay: t.retry}
		t.engines[eng] = e
	}
	e.holds++
}

// release drops the holds of an effect whose receipt was not committed cleanup_pending.
func (t *cleanupTracker) release(engines []*runtime.Engine) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, eng := range engines {
		if e := t.engines[eng]; e != nil {
			e.holds--
			t.forgetLocked(eng, e)
		}
	}
}

// attach hands the obligations of a committed cleanup_pending receipt to the tracker. An Engine
// already verified is discharged at once; the others are verified from one retry delay on.
func (t *cleanupTracker) attach(engines []*runtime.Engine, namespace, commandID string) {
	key := cleanupKey{namespace, commandID}
	var verified []*runtime.Engine
	t.mu.Lock()
	for _, eng := range engines {
		e := t.engines[eng]
		if e == nil {
			continue
		}
		e.holds--
		e.keys = append(e.keys, key)
		if e.verified {
			verified = append(verified, eng)
		} else if e.next.IsZero() {
			e.next = time.Now().Add(e.delay)
		}
	}
	t.mu.Unlock()
	for _, eng := range verified {
		t.discharge(t.ctx, eng)
	}
	t.signal()
}

func (t *cleanupTracker) forgetLocked(eng *runtime.Engine, e *cleanupEngine) {
	if e.holds <= 0 && len(e.keys) == 0 {
		delete(t.engines, eng)
	}
}

func (t *cleanupTracker) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// poke makes every waiting in-process Engine due now, so an Engine that just left the pool is
// verified without waiting out its retry delay. The delay itself is kept.
func (t *cleanupTracker) poke() {
	now := time.Now()
	t.mu.Lock()
	for _, e := range t.engines {
		if len(e.keys) > 0 && !e.unverifiable && !e.inFlight {
			e.next = now
		}
	}
	t.mu.Unlock()
	t.signal()
}

func (t *cleanupTracker) loop() {
	defer t.wg.Done()
	timer := time.NewTimer(t.retry)
	defer timer.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-t.wake:
		case <-timer.C:
		}
		now := time.Now()
		t.verifyOrphans(t.ctx, now)
		next := t.verifyDueEngines(now)
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(time.Until(next))
	}
}

// verifyDueEngines starts a verification for every due Engine and returns when the loop should look
// again.
func (t *cleanupTracker) verifyDueEngines(now time.Time) time.Time {
	next := now.Add(cleanupRetryMax)
	t.mu.Lock()
	defer t.mu.Unlock()
	for eng, e := range t.engines {
		if len(e.keys) == 0 || e.unverifiable || e.inFlight {
			continue
		}
		if e.next.After(now) {
			if e.next.Before(next) {
				next = e.next
			}
			continue
		}
		e.inFlight = true
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			t.verifyEngine(t.ctx, eng)
		}()
	}
	for _, o := range t.orphans {
		if o.next.Before(next) {
			next = o.next
		}
	}
	return next
}

// verifyEngine verifies one in-process Engine's teardown and discharges its receipts once verified.
// An Engine still in the pool is serving: its obligation waits for the workspace to close.
func (t *cleanupTracker) verifyEngine(ctx context.Context, eng *runtime.Engine) {
	t.mu.Lock()
	e := t.engines[eng]
	verified := e != nil && e.verified
	t.mu.Unlock()
	if e == nil {
		return
	}
	unverifiable := false
	if !verified && !t.inPool(eng) {
		// The Engine left the pool, so nothing serves through it: finishing its teardown is the
		// confirmed close the obligation is about. A finished teardown is joined, not repeated.
		res, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true})
		switch {
		case err == nil && res.State == runtime.ShutdownClosed:
			verified = true
		case res.State == runtime.ShutdownUnconfirmed:
			unverifiable = true
		}
	}
	t.mu.Lock()
	e.inFlight = false
	switch {
	case verified:
		e.verified = true
	case unverifiable:
		e.unverifiable = true
	default:
		e.next = time.Now().Add(e.delay)
		e.delay = min(2*e.delay, cleanupRetryMax)
	}
	t.mu.Unlock()
	if !verified && !unverifiable {
		t.signal()
	}
	if verified {
		t.discharge(ctx, eng)
	}
}

// discharge records each receipt of a verified Engine; a store failure keeps the receipt for the
// next pass.
func (t *cleanupTracker) discharge(ctx context.Context, eng *runtime.Engine) {
	t.mu.Lock()
	e := t.engines[eng]
	if e == nil || !e.verified {
		t.mu.Unlock()
		return
	}
	keys, dir := e.keys, e.stateDir
	e.keys = nil
	t.mu.Unlock()

	var failed []cleanupKey
	for _, k := range keys {
		if _, err := t.store.DischargeCleanup(context.WithoutCancel(ctx), k.namespace, k.commandID, dir); err != nil {
			failed = append(failed, k)
		}
	}
	t.mu.Lock()
	e.keys = append(e.keys, failed...)
	if len(failed) > 0 {
		e.next = time.Now().Add(e.delay)
	}
	t.forgetLocked(eng, e)
	t.mu.Unlock()
	if len(failed) > 0 {
		t.signal()
	}
}

// verifyOrphans applies the restart rule to every due obligation of an earlier daemon.
func (t *cleanupTracker) verifyOrphans(ctx context.Context, now time.Time) {
	t.mu.Lock()
	var due []*cleanupOrphan
	for _, o := range t.orphans {
		if !o.next.After(now) {
			due = append(due, o)
		}
	}
	t.mu.Unlock()
	if len(due) == 0 {
		return
	}
	done := map[*cleanupOrphan]bool{}
	for _, o := range due {
		if !procrt.ProcessAlive(o.OwnerPID) {
			if _, err := t.store.DischargeCleanup(context.WithoutCancel(ctx), o.Namespace, o.CommandID, o.StateDir); err == nil {
				done[o] = true
				continue
			}
		}
		o.next = now.Add(o.delay)
		o.delay = min(2*o.delay, cleanupRetryMax)
	}
	t.mu.Lock()
	kept := t.orphans[:0]
	for _, o := range t.orphans {
		if !done[o] {
			kept = append(kept, o)
		}
	}
	t.orphans = kept
	t.mu.Unlock()
}

// engineStateDirs lists the workspace state directory of each Engine.
func engineStateDirs(engines []*runtime.Engine) []string {
	out := make([]string, 0, len(engines))
	for _, eng := range engines {
		out = append(out, eng.StateInfo().Path)
	}
	return out
}
