// Package terminal owns the daemon-hosted PTY terminal lifecycle of one server instance: real
// local interactive shells in pseudo-terminals, byte-accurate output rings, observer attachment
// and single-controller input arbitration. It is a resource manager only: authorization,
// attachment validation, receipt durability and version negotiation are host concerns, and this
// package never sees grants, principals or wire DTOs.
package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

const (
	// MaxLiveTerminals bounds unreaped terminals of one workspace scope set.
	MaxLiveTerminals = 16
	// MaxObservers bounds concurrent observers of one terminal.
	MaxObservers = 8
	// MaxReapedSummaries bounds retained reaped terminal summaries.
	MaxReapedSummaries = 32
	// RingBytes is the exact per-terminal output ring capacity in raw bytes.
	RingBytes = 256 << 10
	// MaxWriteBatch bounds one decoded input write.
	MaxWriteBatch = 16384
	// MaxFrameBytes bounds the original bytes of one output data frame.
	MaxFrameBytes = 16384
	// MinDimension / MaxDimension bound terminal columns and rows.
	MinDimension = 1
	MaxDimension = 1000
)

var (
	ErrClosed             = errors.New("terminal manager is closed")
	ErrNotFound           = errors.New("terminal not found")
	ErrCapacity           = errors.New("terminal capacity exceeded")
	ErrObserverCapacity   = errors.New("terminal observer capacity exceeded")
	ErrStaleGeneration    = errors.New("terminal or controller generation is stale")
	ErrControllerConflict = errors.New("terminal control is held by another observer")
	ErrNotController      = errors.New("observer does not hold terminal control")
	ErrSequence           = errors.New("terminal input sequence is not the expected next sequence")
	ErrSequenceSealed     = errors.New("terminal input sequence outcome is unknown; re-observe before continuing")
	ErrFutureOffset       = errors.New("requested offset is beyond the terminal output head")
	ErrInvalidDimension   = errors.New("terminal dimensions must be within 1..1000")
	ErrUnavailable        = errors.New("terminal hosting is unavailable on this platform")
	ErrAmbiguous          = errors.New("terminal operation outcome is ambiguous")
	ErrNotReady           = errors.New("terminal is not ready")
)

// State is the lifecycle state of one terminal.
type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateClosing  State = "closing"
	StateExited   State = "exited"
	StateFailed   State = "failed"
	StateLost     State = "lost"
)

// CwdKind names the working-directory basis of a terminal; the wire never carries the path.
type CwdKind string

const (
	CwdWorkspace       CwdKind = "workspace"
	CwdSessionWorktree CwdKind = "session-worktree"
	CwdSessionLocal    CwdKind = "session-local"
)

// View is the stable external snapshot of one terminal.
type View struct {
	CheckoutDigest       string
	TerminalID           string
	ServerInstanceID     string
	Generation           uint64
	State                State
	CwdKind              CwdKind
	SessionID            string
	Cols, Rows           int
	ControllerGeneration uint64
	Controlled           bool
	FirstOffset          uint64
	NextOffset           uint64
	ExitKnown            bool
	ExitCode             int
}

func (t *Terminal) viewLocked() View {
	return View{
		CheckoutDigest:       t.checkoutDigest,
		TerminalID:           t.id,
		ServerInstanceID:     t.serverInstanceID,
		Generation:           t.generation,
		State:                t.state,
		CwdKind:              t.cwdKind,
		SessionID:            t.sessionID,
		Cols:                 t.cols,
		Rows:                 t.rows,
		ControllerGeneration: t.ctrlGeneration,
		Controlled:           t.controller != "",
		FirstOffset:          t.ringFirst,
		NextOffset:           t.ringNext,
		ExitKnown:            t.exitKnown,
		ExitCode:             t.exitCode,
	}
}

// ring is the exact byte-accurate output ring of one terminal. Offsets are raw byte positions.
type ring struct {
	buf   []byte
	head  int // write position modulo cap
	first uint64
	next  uint64
	cap   int
}

func newRing(capacity int) *ring { return &ring{cap: capacity} }

func (r *ring) write(p []byte) {
	for len(p) > 0 {
		if len(r.buf) < r.cap {
			grow := r.cap - len(r.buf)
			n := len(p)
			if n > grow {
				n = grow
			}
			r.buf = append(r.buf, p[:n]...)
			r.next += uint64(n)
			p = p[n:]
			continue
		}
		n := len(p)
		if space := r.cap - r.head; n > space {
			n = space
		}
		copy(r.buf[r.head:r.head+n], p[:n])
		r.head = (r.head + n) % r.cap
		r.next += uint64(n)
		if r.next-r.first > uint64(r.cap) {
			r.first = r.next - uint64(r.cap)
		}
		p = p[n:]
	}
}

// read copies the bytes of [pos, limit) where pos must be within [first, next].
func (r *ring) read(pos, limit uint64) []byte {
	if pos < r.first || pos > r.next {
		return nil
	}
	end := r.next
	if limit < end {
		end = limit
	}
	if end <= pos || len(r.buf) == 0 {
		return nil
	}
	out := make([]byte, 0, end-pos)
	for i := pos; i < end; i++ {
		back := int(r.next-1-i) + 1 // distance from write head backwards
		phys := (r.head - back + len(r.buf)*2) % len(r.buf)
		out = append(out, r.buf[phys])
	}
	return out
}

// Terminal is one managed PTY instance.
type Terminal struct {
	id               string
	serverInstanceID string
	generation       uint64
	sessionID        string
	cwdKind          CwdKind

	manager *Manager

	checkoutDigest string

	mu sync.Mutex
	// effect serializes controller transitions and all PTY I/O mutations (write/resize/close):
	// state validation and the effect form one atomic step per terminal, so a concurrent write
	// can never interleave a sequence number or outlive its controller generation.
	effect         sync.Mutex
	state          State
	cols, rows     int
	ctrlGeneration uint64
	controller     string // observerID of the control holder
	inputNext      uint64 // next expected input sequence of the current control generation
	inputSealed    bool   // an ambiguous write sealed the sequence of this control generation
	endPublished   bool   // end state finalized; late reader bytes are dropped behind it
	masterOnce     sync.Once
	ring           *ring
	ringFirst      uint64
	ringNext       uint64
	observers      map[string]*Observer
	exitKnown      bool
	exitCode       int
	closed         bool // close command issued
	retired        bool // Manager shutdown or eviction; cached handles admit no new observers or effects.
	reaped         bool
	pendingReap    bool

	ptmx  terminalFile
	proc  processHandle
	done  chan struct{} // closed when the process exited and the reader drained
	drain chan struct{} // closed by copyOutput when the reader goroutine has finished
}

// ObserverOwner is the accepted binding of one observer: the exact client, principal, live
// attachment and grant generation under which it was attached. An observer created under a
// replaced grant or a different attachment is never usable for control, input or close, however
// holder the observer id.
type ObserverOwner struct {
	ClientID     string
	Principal    string
	AttachmentID string
	Generation   uint64
}

// Observer is one active output-stream attachment of a terminal.
type Observer struct {
	ID        string
	term      *Terminal
	pos       uint64
	notify    chan struct{}
	closeOnce sync.Once
	closed    chan struct{}
	endSent   bool
	owner     ObserverOwner
}

// Frame is one pulled output item of an observer.
type Frame struct {
	Kind       string // data, gap, end
	Offset     uint64
	NextOffset uint64
	Data       []byte
	State      State
	ExitKnown  bool
	ExitCode   int
}

// Manager owns every terminal of one server instance and workspace.
type Manager struct {
	mu               sync.Mutex
	serverInstanceID string
	terms            map[string]*Terminal
	reapedOrder      []string
	reaped           map[string]View
	closed           bool
	spawn            spawner
}

// Option configures a Manager.
type Option func(*Manager)

// WithSpawner overrides process creation, for tests.
func WithSpawner(s spawner) Option {
	return func(m *Manager) { m.spawn = s }
}

// NewManager constructs the terminal manager of one server instance. serverInstanceID is the
// daemon/server instance identity embedded in every TerminalRef.
func NewManager(serverInstanceID string, opts ...Option) *Manager {
	m := &Manager{
		serverInstanceID: serverInstanceID,
		terms:            make(map[string]*Terminal),
		reaped:           make(map[string]View),
		spawn:            defaultSpawn,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

func randomID(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// StartRequest pins one terminal creation.
type StartRequest struct {
	SessionID string
	CwdKind   CwdKind
	// Cwd is the canonical, host-pinned working directory. The manager never derives it.
	Cwd  string
	Cols int
	Rows int
	// CheckoutDigest is the host's private binding of the exact checkout this terminal was
	// admitted under. It is never serialized anywhere: after a rotation the terminal is
	// invisible to pins and listings of the new checkout.
	CheckoutDigest string
}

// Start spawns one terminal in a real PTY. The interactive shell and its minimal environment are
// controlled here; a caller never chooses the shell.
func (m *Manager) Start(req StartRequest) (View, error) {
	if req.Cols < MinDimension || req.Cols > MaxDimension || req.Rows < MinDimension || req.Rows > MaxDimension {
		return View{}, ErrInvalidDimension
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return View{}, ErrClosed
	}
	live := 0
	for _, t := range m.terms {
		if !t.isReaped() {
			live++
		}
	}
	if live >= MaxLiveTerminals {
		m.mu.Unlock()
		return View{}, ErrCapacity
	}
	id := "term_" + randomID(12)
	t := &Terminal{
		id:               id,
		serverInstanceID: m.serverInstanceID,
		generation:       1,
		sessionID:        req.SessionID,
		cwdKind:          req.CwdKind,
		checkoutDigest:   req.CheckoutDigest,
		manager:          m,
		state:            StateStarting,
		cols:             req.Cols,
		rows:             req.Rows,
		ring:             newRing(RingBytes),
		observers:        make(map[string]*Observer),
		done:             make(chan struct{}),
		drain:            make(chan struct{}),
		inputNext:        1,
	}
	m.terms[id] = t
	m.mu.Unlock()

	ptmx, proc, err := m.spawn(req.Cwd, req.Cols, req.Rows)
	if err != nil {
		m.mu.Lock()
		t.mu.Lock()
		t.state = StateFailed
		t.exitKnown = false
		t.reaped = true
		t.mu.Unlock()
		// Both lifecycles are already terminal: no waiter may ever block on this instance.
		close(t.drain)
		close(t.done)
		m.finishLocked(t)
		m.mu.Unlock()
		return View{}, fmt.Errorf("terminal start failed: %w", err)
	}
	// Installation is atomic under manager-then-terminal lock order: a close that landed while
	// the spawn was in flight abandons the handles before they are ever published, so no effect
	// can reach them and no observer ever attaches to a terminal that is already dying.
	m.mu.Lock()
	t.mu.Lock()
	if m.closed || t.closed {
		t.closed = true
		t.state = StateFailed
		t.mu.Unlock()
		m.mu.Unlock()
		proc.KillGroup()
		_ = ptmx.Close()
		close(t.drain)
		// Abandoned handles are never published, so Close won't double-kill; the process is
		// reaped exactly once without blocking Start forever.
		go func() {
			_ = proc.Wait()
			t.mu.Lock()
			t.reaped = true
			t.pendingReap = false
			t.mu.Unlock()
			close(t.done)
			m.mu.Lock()
			m.finishLocked(t)
			m.mu.Unlock()
		}()
		return View{}, ErrClosed
	}
	t.ptmx, t.proc, t.state = ptmx, proc, StateRunning
	v := t.viewLocked()
	t.mu.Unlock()
	m.mu.Unlock()
	go t.copyOutput()
	go t.reap()
	return v, nil
}

// copyOutput is the single PTY reader goroutine. It closes t.drain exactly once when it
// finishes: the end frame is only ever published after every output byte the process wrote has
// entered the ring.
func (t *Terminal) copyOutput() {
	defer close(t.drain)
	buf := make([]byte, 8192)
	for {
		n, err := t.ptmx.Read(buf)
		if n > 0 {
			t.mu.Lock()
			if t.endPublished {
				// The end frame already shipped after a bounded drain timeout: late bytes can
				// never be delivered in order, so they are dropped rather than appended behind it.
				t.mu.Unlock()
				return
			}
			t.ring.write(buf[:n])
			t.ringFirst = t.ring.first
			t.ringNext = t.ring.next
			for _, o := range t.observers {
				o.poke()
			}
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// closeMaster closes the installed PTY master exactly once, outside the terminal mutex.
func (t *Terminal) closeMaster() {
	t.masterOnce.Do(func() {
		t.mu.Lock()
		ptmx := t.ptmx
		t.mu.Unlock()
		if ptmx != nil {
			_ = ptmx.Close()
		}
	})
}

// waitForReap bounds the wait for process finalization, reconciles state exactly once and forces
// the master closed only as the timeout fallback — never ahead of the drain, never under lock,
// never overwriting a reap that completed in the meantime.
func (t *Terminal) waitForReap(timeout time.Duration) View {
	reaped := false
	select {
	case <-t.done:
		reaped = true
	case <-time.After(timeout):
	}
	t.mu.Lock()
	select {
	case <-t.done:
		reaped = true
	default:
	}
	if reaped {
		t.reaped = true
		t.pendingReap = false
		if t.state != StateFailed {
			t.state = StateExited
		}
	} else {
		t.pendingReap = true
	}
	v := t.viewLocked()
	t.mu.Unlock()
	if !reaped {
		t.closeMaster()
	}
	t.manager.mu.Lock()
	t.manager.finishLocked(t)
	t.manager.mu.Unlock()
	return v
}

// reap waits the process exactly once and then finalizes state.
func (t *Terminal) reap() {
	err := t.proc.Wait()
	t.mu.Lock()
	// The process handle is consumed by Wait: it is never killed again and never waited twice.
	t.proc = nil
	if t.state == StateRunning {
		t.state = StateClosing
	}
	t.mu.Unlock()
	exitCode := -1
	exitKnown := false
	if err == nil {
		exitCode, exitKnown = 0, true
	} else if code, ok := exitCodeOf(err); ok {
		exitCode, exitKnown = code, true
	}
	// Drain before destroy: the reader gets a bounded window to move every written byte into the
	// ring; only after that does the master close, so no output can be appended after end.
	select {
	case <-t.drain:
	case <-time.After(2 * time.Second):
	}
	t.closeMaster()
	t.mu.Lock()
	t.exitKnown = exitKnown
	if exitKnown {
		t.exitCode = exitCode
	}
	if t.state != StateFailed {
		t.state = StateExited
	}
	t.endPublished = true
	// A natural exit releases any held control and advances the generation: a late write of the
	// old holder can never target a re-observed or future instance state.
	if t.controller != "" {
		t.controller = ""
		t.ctrlGeneration++
	}
	t.inputSealed = false
	for _, o := range t.observers {
		o.poke()
	}
	// Reaped, pending-cleared and done signalled in one critical section: a concurrent close
	// never observes a half-finalized terminal and never overwrites this completion.
	t.reaped = true
	t.pendingReap = false
	close(t.done)
	t.mu.Unlock()
	t.manager.mu.Lock()
	t.manager.finishLocked(t)
	t.manager.mu.Unlock()
}

// retire seals admission through cached handles under the manager -> terminal lock order.
func (t *Terminal) retire() {
	t.mu.Lock()
	t.retired = true
	t.mu.Unlock()
}

// finishLocked moves a terminal into the reaped summary registry once it is both ended and
// reaped. The summary registry is bounded; victims are forgotten entirely.
func (m *Manager) finishLocked(t *Terminal) {
	if m.terms[t.id] != t {
		return // A late second finalizer must not reinsert an evicted summary.
	}
	t.mu.Lock()
	exited := t.state == StateExited || t.state == StateFailed
	reaped := t.reaped
	t.mu.Unlock()
	if !exited || !reaped {
		return
	}
	if _, ok := m.reaped[t.id]; ok {
		return
	}
	t.mu.Lock()
	m.reaped[t.id] = t.viewLocked()
	t.mu.Unlock()
	m.reapedOrder = append(m.reapedOrder, t.id)
	for len(m.reapedOrder) > MaxReapedSummaries {
		victim := m.reapedOrder[0]
		m.reapedOrder = m.reapedOrder[1:]
		m.terms[victim].retire()
		delete(m.reaped, victim)
		delete(m.terms, victim)
	}
}

func (t *Terminal) isReaped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reaped
}

// LookupAny returns the live or retained terminal of id regardless of generation, so callers
// that must order scope checks before generation errors can pin identity first.
func (m *Manager) LookupAny(id string) (*Terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok {
		return nil, ErrNotFound
	}
	return t, nil
}

// Lookup returns the terminal exactly matching id+generation.
func (m *Manager) Lookup(id string, generation uint64) (*Terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok {
		return nil, ErrNotFound
	}
	t.mu.Lock()
	gen := t.generation
	t.mu.Unlock()
	if gen != generation {
		return nil, ErrStaleGeneration
	}
	return t, nil
}

// View returns the snapshot of one exact terminal.
func (t *Terminal) View() View {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.viewLocked()
}

// List returns every terminal of the given exact session scope in stable terminalId order.
// An empty sessionID selects workspace-root scope only; it never enumerates other sessions.
func (m *Manager) List(sessionID string) []View {
	m.mu.Lock()
	ids := make([]string, 0, len(m.terms))
	for id, t := range m.terms {
		t.mu.Lock()
		match := t.sessionID == sessionID
		t.mu.Unlock()
		if match {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	out := make([]View, 0, len(ids))
	for _, id := range ids {
		m.mu.Lock()
		t := m.terms[id]
		m.mu.Unlock()
		if t == nil {
			continue
		}
		out = append(out, t.View())
	}
	return out
}

// Attach registers one observer of a live or retained terminal at the requested byte offset.
// The observer identity is server-generated and unguessable.
func (t *Terminal) Attach(offset uint64, owner ObserverOwner) (*Observer, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Reading the ring survives process and master closure, but not failed startup or retirement.
	if t.retired || (t.state != StateRunning && t.state != StateClosing && t.state != StateExited) {
		return nil, ErrNotReady
	}
	if offset > t.ringNext {
		return nil, ErrFutureOffset
	}
	live := 0
	for _, o := range t.observers {
		select {
		case <-o.closed:
		default:
			live++
		}
	}
	if live >= MaxObservers {
		return nil, ErrObserverCapacity
	}
	o := &Observer{
		ID:     "obs_" + randomID(16),
		term:   t,
		pos:    offset,
		notify: make(chan struct{}, 1),
		closed: make(chan struct{}),
		owner:  owner,
	}
	t.observers[o.ID] = o
	return o, nil
}

// ObserverOwnedBy reports whether the named observer is live AND still bound to exactly this
// owner — same client, principal, attachment and grant generation. After a grant replacement the
// generation advances and every answer flips to false, so no effect can ride an observer of the
// old authorization.
func (t *Terminal) ObserverOwnedBy(id string, want ObserverOwner) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, ok := t.observers[id]
	if !ok || o.owner != want {
		return false
	}
	select {
	case <-o.closed:
		return false
	default:
		return true
	}
}

func (o *Observer) poke() {
	select {
	case o.notify <- struct{}{}:
	default:
	}
}

// Next pulls the next frame of this observer: exact ring bytes, a gap when the requested position
// fell out of the ring, or the terminal end frame once. It never fabricates continuity.
func (o *Observer) Next(ctx context.Context) (Frame, error) {
	t := o.term
	for {
		t.mu.Lock()
		select {
		case <-o.closed:
			t.mu.Unlock()
			return Frame{}, context.Canceled
		default:
		}
		if o.pos < t.ringFirst {
			f := Frame{Kind: "gap", Offset: o.pos, NextOffset: t.ringFirst}
			o.pos = t.ringFirst
			t.mu.Unlock()
			return f, nil
		}
		if o.pos < t.ringNext {
			end := o.pos + MaxFrameBytes
			data := t.ring.read(o.pos, end)
			f := Frame{Kind: "data", Offset: o.pos, NextOffset: o.pos + uint64(len(data)), Data: data}
			o.pos += uint64(len(data))
			t.mu.Unlock()
			return f, nil
		}
		ended := t.state == StateExited || t.state == StateFailed
		if ended && !o.endSent {
			o.endSent = true
			f := Frame{Kind: "end", Offset: o.pos, NextOffset: o.pos, State: t.state, ExitKnown: t.exitKnown, ExitCode: t.exitCode}
			t.mu.Unlock()
			o.Close() // Release the slot now; the host still holds its final frame for delivery.
			return f, nil
		}
		if ended && o.endSent {
			t.mu.Unlock()
			return Frame{}, context.Canceled
		}
		notify := o.notify
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		case <-o.closed:
			return Frame{}, context.Canceled
		case <-notify:
		}
	}
}

// Close detaches the observer: its control lease is released and the control generation advances
// if it held control. Other observers are unaffected; the process is never implicitly closed.
func (o *Observer) Close() {
	o.closeOnce.Do(func() {
		t := o.term
		t.effect.Lock()
		defer t.effect.Unlock()
		t.mu.Lock()
		if t.controller == o.ID {
			t.controller = ""
			t.ctrlGeneration++
			t.inputNext = 1
			t.inputSealed = false
		}
		delete(t.observers, o.ID)
		t.mu.Unlock()
		close(o.closed)
	})
}

func (t *Terminal) runningLocked() bool {
	return t.state == StateRunning && t.ptmx != nil && !t.closed && !t.retired
}

func (t *Terminal) checkControllerLocked(observerID string, generation uint64) error {
	if observerID == "" || t.controller == "" || t.controller != observerID {
		return ErrNotController
	}
	if generation == 0 || t.ctrlGeneration != generation {
		return ErrStaleGeneration
	}
	return nil
}

// AcquireController takes control for observer with an exact expected-generation CAS. Control
// starts idle at generation 0 and increments on every transition; an active holder is never
// preempted.
func (t *Terminal) AcquireController(observerID string, expected uint64) (generation uint64, nextInput uint64, err error) {
	t.effect.Lock()
	defer t.effect.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.runningLocked() {
		return 0, 0, ErrNotReady
	}
	o, ok := t.observers[observerID]
	if !ok {
		return 0, 0, ErrNotFound
	}
	select {
	case <-o.closed:
		return 0, 0, ErrNotFound
	default:
	}
	if t.ctrlGeneration != expected {
		return 0, 0, ErrStaleGeneration
	}
	if t.controller != "" && t.controller != observerID {
		return 0, 0, ErrControllerConflict
	}
	// Every successful transition — first acquire or same-active-holder reacquire with a valid
	// CAS — renews the generation and resets the input sequence.
	t.controller = observerID
	t.ctrlGeneration++
	t.inputNext = 1
	t.inputSealed = false
	return t.ctrlGeneration, t.inputNext, nil
}

// ReleaseController drops control held by observer at the exact generation.
func (t *Terminal) ReleaseController(observerID string, generation uint64) (uint64, error) {
	t.effect.Lock()
	defer t.effect.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.checkControllerLocked(observerID, generation); err != nil {
		return 0, err
	}
	t.controller = ""
	t.ctrlGeneration++
	t.inputNext = 1
	t.inputSealed = false
	return t.ctrlGeneration, nil
}

// ObserverLive reports whether observerID is still an attached observer of this terminal.
func (t *Terminal) ObserverLive(observerID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	o, ok := t.observers[observerID]
	if !ok {
		return false
	}
	select {
	case <-o.closed:
		return false
	default:
		return true
	}
}

// Write inputs one sequenced batch of raw bytes. Only the current control holder of the exact
// generation writes; the sequence must be the generation's next. Only a fully written batch is
// accepted; a short or ambiguous write seals the sequence and reports its outcome unknown.
// ControllerState reports the live controller generation and next input sequence.
func (t *Terminal) ControllerState() (generation uint64, held bool, nextInput uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ctrlGeneration, t.controller != "", t.inputNext
}

func (t *Terminal) Write(observerID string, generation, sequence uint64, data []byte) (int, error) {
	if len(data) == 0 || len(data) > MaxWriteBatch {
		return 0, ErrInvalidDimension
	}
	t.effect.Lock()
	defer t.effect.Unlock()
	t.mu.Lock()
	if !t.runningLocked() {
		t.mu.Unlock()
		return 0, ErrNotReady
	}
	if err := t.checkControllerLocked(observerID, generation); err != nil {
		t.mu.Unlock()
		return 0, err
	}
	if t.inputSealed {
		t.mu.Unlock()
		return 0, ErrSequenceSealed
	}
	if sequence != t.inputNext {
		t.mu.Unlock()
		return 0, ErrSequence
	}
	ptmx := t.ptmx
	t.mu.Unlock()

	n, err := ptmx.Write(data)

	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil && n == len(data) {
		t.inputNext++
		return n, nil
	}
	// Ambiguous or short write: the shell input stream position is unknowable, so the sequence
	// seals; no automatic resend.
	t.inputSealed = true
	return 0, ErrAmbiguous
}

// Resize applies a real PTY window size change. Only the current control holder resizes.
func (t *Terminal) Resize(observerID string, generation uint64, cols, rows int) error {
	if cols < MinDimension || cols > MaxDimension || rows < MinDimension || rows > MaxDimension {
		return ErrInvalidDimension
	}
	t.effect.Lock()
	defer t.effect.Unlock()
	t.mu.Lock()
	if !t.runningLocked() {
		t.mu.Unlock()
		return ErrNotReady
	}
	if err := t.checkControllerLocked(observerID, generation); err != nil {
		t.mu.Unlock()
		return err
	}
	ptmx := t.ptmx
	t.mu.Unlock()
	if err := ptmx.SetSize(cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	t.cols, t.rows = cols, rows
	t.mu.Unlock()
	return nil
}

// Close terminates this terminal exactly once under exact control: it stops input, kills only the
// process group this service owns, closes master/slave descriptors, releases control and
// registration, and waits a bounded time for reap. An unconfirmed reap is never reported reaped.
func (t *Terminal) Close(observerID string, generation uint64) (View, error) {
	t.effect.Lock()
	t.mu.Lock()
	if !t.runningLocked() {
		t.mu.Unlock()
		t.effect.Unlock()
		return View{}, ErrNotReady
	}
	if err := t.checkControllerLocked(observerID, generation); err != nil {
		t.mu.Unlock()
		t.effect.Unlock()
		return View{}, err
	}
	t.closed = true
	t.state = StateClosing
	t.controller = ""
	t.ctrlGeneration++
	t.inputNext = 1
	t.inputSealed = false
	alreadyDone := false
	select {
	case <-t.done:
		alreadyDone = true
	default:
	}
	// The process handle is captured exactly once under the mutex; the reaper nils it after
	// Wait, so a kill never targets a process that already exited.
	proc := t.proc
	t.mu.Unlock()
	// The effect lock releases right after the atomic transition — before the kill and the
	// bounded wait — so observer detach and unrelated effects never serialize behind a reap.
	t.effect.Unlock()

	if !alreadyDone && proc != nil {
		proc.KillGroup()
	}
	return t.waitForReap(5 * time.Second), nil
}

// ReapedSummary returns the retained summary of a reaped terminal.
func (m *Manager) ReapedSummary(id string) (View, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.reaped[id]
	return v, ok
}

// Snapshot is the internal inventory for resource accounting: live terminals plus counts of
// starting/ambiguous entries, never mistaking active resources for safe idle capacity.
func (m *Manager) Snapshot() (live, pending int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.terms {
		t.mu.Lock()
		if !t.reaped {
			live++
			if t.pendingReap || t.state == StateStarting {
				pending++
			}
		}
		t.mu.Unlock()
	}
	return live, pending
}

// Close shuts the manager down: every live terminal is terminated without requiring control and
// every observer is detached. Owned resources never survive the manager.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	terms := make([]*Terminal, 0, len(m.terms))
	for _, t := range m.terms {
		t.retire()
		terms = append(terms, t)
	}
	m.closed = true
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range terms {
		wg.Add(1)
		go func(t *Terminal) {
			defer wg.Done()
			// Exactly one closer wins the transition and captures the process handle in the same
			// critical section; an overlap with Terminal.Close never double-kills.
			t.mu.Lock()
			var proc processHandle
			if !t.closed {
				t.closed = true
				if t.state == StateRunning || t.state == StateStarting {
					t.state = StateClosing
				}
				proc = t.proc
			}
			observers := make([]*Observer, 0, len(t.observers))
			for _, o := range t.observers {
				observers = append(observers, o)
			}
			t.mu.Unlock()
			for _, o := range observers {
				o.Close()
			}
			if proc != nil {
				proc.KillGroup()
			}
			t.waitForReap(3 * time.Second)
		}(t)
	}
	wg.Wait()
}
