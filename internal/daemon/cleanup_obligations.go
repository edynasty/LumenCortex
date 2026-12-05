package daemon

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Global cleanup intent is durable before effects. Only the initiating daemon can
// tie an obligation to an exact Engine and a verified cleanup (or a proven no-op).
// Rows from earlier daemons, including ownerless legacy receipts, stay visible as
// cleanup_pending: neither the state lock nor a PID proves resource completion.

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

// armCleanup atomically protects a reservation and the exact set of Engines it
// may affect. No effect may run if this transaction does not commit.
func (g *GlobalReceiptStore) armCleanup(ctx context.Context, rec session.HostCommandReceipt, stateDirs []string) error {
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		res, err := conn.ExecContext(ctx, `UPDATE host_command_receipts SET disposition = 'cleanup_pending', updated_at = ?
			WHERE namespace = ? AND command_id = ? AND principal_id = ? AND method = ? AND intent_digest = ?
			AND phase = 'reserved' AND disposition = ''`, time.Now().UTC().Format(time.RFC3339Nano),
			rec.Namespace, rec.CommandID, rec.PrincipalID, rec.Method, rec.IntentDigest)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return session.ErrHostReceiptConflict
		}
		return insertCleanupObligationsIn(ctx, conn, rec.Namespace, rec.CommandID, stateDirs)
	})
}

// settleCleanup records the command result and removes only proven obligations.
func (g *GlobalReceiptStore) settleCleanup(ctx context.Context, rec session.HostCommandReceipt, verified []string) error {
	return g.writeTx(ctx, func(conn *sql.Conn) error {
		var phase, disposition string
		if err := conn.QueryRowContext(ctx, `SELECT phase, disposition FROM host_command_receipts WHERE namespace = ? AND command_id = ?`,
			rec.Namespace, rec.CommandID).Scan(&phase, &disposition); err != nil {
			return err
		}
		if phase != session.HostReceiptReserved || disposition != session.HostDispositionCleanupPending {
			return session.ErrHostReceiptConflict
		}
		for _, dir := range verified {
			res, err := conn.ExecContext(ctx, `DELETE FROM global_cleanup_obligations WHERE namespace = ? AND command_id = ? AND state_dir = ?`,
				rec.Namespace, rec.CommandID, dir)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return session.ErrHostReceiptConflict
			}
		}
		var pending bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM global_cleanup_obligations WHERE namespace = ? AND command_id = ?)`,
			rec.Namespace, rec.CommandID).Scan(&pending); err != nil {
			return err
		}
		if pending != (rec.Disposition == session.HostDispositionCleanupPending) {
			return session.ErrHostReceiptConflict
		}
		if !pending {
			if _, err := conn.ExecContext(ctx, `UPDATE host_command_receipts SET disposition = '' WHERE namespace = ? AND command_id = ?`, rec.Namespace, rec.CommandID); err != nil {
				return err
			}
		}
		if err := session.RecordHostReceiptIn(ctx, conn, rec); err != nil {
			return err
		}
		_, err := maintainGlobalIn(ctx, conn, g.RetentionPolicy())
		return err
	})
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
			SET phase = CASE WHEN phase = 'reserved' THEN 'settled' ELSE phase END,
			outcome = CASE WHEN phase = 'reserved' THEN 'outcome_unknown' ELSE outcome END,
			disposition = CASE WHEN COALESCE(result_json, '') = '' THEN 'outcome_unknown' ELSE '' END, updated_at = ?
			WHERE namespace = ? AND command_id = ? AND disposition = 'cleanup_pending'`,
			time.Now().UTC().Format(time.RFC3339Nano), namespace, commandID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return session.ErrHostReceiptConflict
		}
		released = n > 0
		return nil
	})
	return released, err
}

type cleanupKey struct{ namespace, commandID string }

// cleanupEngine is one in-process Engine that cleanup_pending receipts wait for.
type cleanupEngine struct {
	stateDir string
	// holds counts effects that named this Engine and have not yet reported their receipt commit.
	holds int
	// keys wait for exact Engine teardown; proven keys already have positive
	// proof specific to this command (e.g. a completed MCP reload).
	keys     []cleanupKey
	proven   []cleanupKey
	verified bool
	// A terminal Engine shutdown error is not a proof and cannot be retried.
	unverifiable bool
	inFlight     bool
	delay        time.Duration
	next         time.Time
}

// cleanupTracker verifies and discharges cleanup obligations for one Daemon.
type cleanupTracker struct {
	store *GlobalReceiptStore
	// inPool reports whether an Engine is still the live Engine of a pooled workspace.
	inPool func(*runtime.Engine) bool
	retry  time.Duration

	mu      sync.Mutex
	engines map[*runtime.Engine]*cleanupEngine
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

// start deliberately does not adopt another daemon's cleanup obligations.
func (t *cleanupTracker) start() {
	t.wg.Add(1)
	go t.loop()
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
		if len(e.proven) > 0 || (len(e.keys) > 0 && !e.unverifiable) {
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

// release drops the in-memory holds after that command's obligations settled.
func (t *cleanupTracker) release(eng *runtime.Engine) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.engines[eng]
	e.holds--
	t.forgetLocked(eng, e)
}

// attach hands a still-durable obligation to the tracker. A per-command proof
// (successful reload or no effect) is not a proof for other commands.
func (t *cleanupTracker) attach(eng *runtime.Engine, key cleanupKey, proven bool) {
	t.mu.Lock()
	e := t.engines[eng]
	e.holds--
	if proven || e.verified {
		e.proven = append(e.proven, key)
		e.next = time.Now()
	} else {
		e.keys = append(e.keys, key)
		if e.next.IsZero() {
			e.next = time.Now().Add(e.delay)
		}
	}
	t.mu.Unlock()
	t.signal()
}

func (t *cleanupTracker) forgetLocked(eng *runtime.Engine, e *cleanupEngine) {
	if e.holds == 0 && len(e.keys) == 0 && len(e.proven) == 0 && !e.inFlight {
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
		if e.inFlight || (len(e.proven) == 0 && (len(e.keys) == 0 || e.unverifiable)) {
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
	return next
}

// verifyEngine holds inFlight through the durable writes: an overlapping attach
// or release cannot evict this entry and orphan a key whose discharge fails.
func (t *cleanupTracker) verifyEngine(ctx context.Context, eng *runtime.Engine) {
	t.mu.Lock()
	e := t.engines[eng]
	if e == nil {
		t.mu.Unlock()
		return
	}
	e.inFlight = true
	verified, unverifiable := e.verified, e.unverifiable
	needsShutdown := len(e.keys) > 0 && !verified && !unverifiable
	t.mu.Unlock()

	if needsShutdown && !t.inPool(eng) {
		res, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true})
		verified = err == nil && res.State == runtime.ShutdownClosed
		unverifiable = res.State == runtime.ShutdownUnconfirmed
	}

	t.mu.Lock()
	e.verified, e.unverifiable = verified, unverifiable
	keys := e.proven
	e.proven = nil
	if verified {
		keys = append(keys, e.keys...)
		e.keys = nil
	}
	t.mu.Unlock()

	var failed []cleanupKey
	for _, key := range keys {
		if _, err := t.store.DischargeCleanup(context.WithoutCancel(ctx), key.namespace, key.commandID, e.stateDir); err != nil {
			failed = append(failed, key)
		}
	}
	t.mu.Lock()
	if len(e.proven) > 0 {
		e.next = time.Now()
	} else {
		e.next = time.Now().Add(e.delay)
		e.delay = min(2*e.delay, cleanupRetryMax)
	}
	e.proven = append(e.proven, failed...)
	e.inFlight = false
	t.forgetLocked(eng, e)
	t.mu.Unlock()
	t.signal()
}

// engineStateDirs lists the workspace state directory of each Engine.
func engineStateDirs(engines []*runtime.Engine) []string {
	out := make([]string, 0, len(engines))
	for _, eng := range engines {
		out = append(out, eng.StateInfo().Path)
	}
	return out
}
