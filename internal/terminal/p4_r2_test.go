package terminal

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProc is a channel-controlled processHandle: Wait blocks until releaseWait closes; every
// KillGroup is counted and signalled on killCh.
type fakeProc struct {
	releaseWait chan struct{}
	killCh      chan struct{}
	killOnce    sync.Once
	waitCalls   atomic.Int32
	killCalls   atomic.Int32
}

func newFakeProc() *fakeProc {
	return &fakeProc{releaseWait: make(chan struct{}), killCh: make(chan struct{})}
}

func (p *fakeProc) Wait() error {
	p.waitCalls.Add(1)
	<-p.releaseWait
	return errors.New("exit status 1")
}

func (p *fakeProc) KillGroup() {
	p.killCalls.Add(1)
	p.killOnce.Do(func() { close(p.killCh) })
}

// fakeFile is a minimal terminalFile: Read blocks until Close, then EOFs. Close is once-only.
type fakeFile struct {
	eof        chan struct{}
	closeOnce  sync.Once
	closeCalls atomic.Int32
}

func newFakeFile() *fakeFile { return &fakeFile{eof: make(chan struct{})} }

func (f *fakeFile) Read(p []byte) (int, error) {
	<-f.eof
	return 0, io.EOF
}

func (f *fakeFile) Write(p []byte) (int, error) { return len(p), nil }

func (f *fakeFile) Close() error {
	f.closeCalls.Add(1)
	f.closeOnce.Do(func() { close(f.eof) })
	return nil
}

func (f *fakeFile) SetSize(cols, rows int) error { return nil }

// spawnGate blocks the first spawn inside the gate and signals entry on entered.
type spawnGate struct {
	gate    chan struct{}
	entered chan struct{}
	once    sync.Once
	file    *fakeFile
	proc    *fakeProc
	calls   atomic.Int32
}

func newSpawnGate() *spawnGate {
	return &spawnGate{gate: make(chan struct{}), entered: make(chan struct{}), file: newFakeFile(), proc: newFakeProc()}
}

func (g *spawnGate) spawn(cwd string, cols, rows int) (terminalFile, processHandle, error) {
	g.calls.Add(1)
	g.once.Do(func() { close(g.entered) })
	<-g.gate
	return g.file, g.proc, nil
}

func r2req() StartRequest {
	return StartRequest{SessionID: "", CwdKind: CwdWorkspace, Cwd: "/tmp", Cols: 80, Rows: 24}
}

func goschedWait(deadline time.Duration, cond func() bool) bool {
	end := time.Now().Add(deadline)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		runtime.Gosched()
	}
	return cond()
}

// TestP4WP1R2StartingBlocked proves a terminal whose spawn is still in flight is listed as
// starting but refuses every effect with ErrNotReady — never a nil-fd panic, never acceptance.
func TestP4WP1R2StartingBlocked(t *testing.T) {
	g := newSpawnGate()
	m := NewManager("inst", WithSpawner(g.spawn))
	defer func() {
		close(g.gate)
		close(g.proc.releaseWait)
		g.file.Close()
		m.Close()
	}()
	go func() { _, _ = m.Start(r2req()) }()
	select {
	case <-g.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("spawn never entered the gate")
	}
	var term *Terminal
	if !goschedWait(3*time.Second, func() bool {
		for _, v := range m.List("") {
			if v.State == "starting" {
				if tt, err := m.LookupAny(v.TerminalID); err == nil {
					term = tt
					return true
				}
			}
		}
		return false
	}) {
		t.Fatal("starting terminal never listed")
	}
	if _, err := term.Attach(0, ObserverOwner{}); err != ErrNotReady {
		t.Fatalf("attach on starting terminal = %v, want ErrNotReady", err)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("effect on starting terminal panicked: %v", r)
			}
		}()
		if _, _, err := term.AcquireController("obs-x", 0); err != ErrNotReady {
			t.Fatalf("acquire on starting terminal = %v, want ErrNotReady", err)
		}
		if _, err := term.Write("obs-x", 0, 1, []byte("x")); err != ErrNotReady {
			t.Fatalf("write on starting terminal = %v, want ErrNotReady", err)
		}
		if err := term.Resize("obs-x", 0, 80, 24); err != ErrNotReady {
			t.Fatalf("resize on starting terminal = %v, want ErrNotReady", err)
		}
	}()
}

// TestP4WP1R2ShutdownDuringSpawn proves a manager close landing mid-spawn abandons the terminal:
// Start refuses ErrClosed, the process group is killed exactly once, the fd is closed, Wait
// completes exactly once and the inventory drains.
func TestP4WP1R2ShutdownDuringSpawn(t *testing.T) {
	g := newSpawnGate()
	m := NewManager("inst", WithSpawner(g.spawn))
	startRes := make(chan error, 1)
	go func() {
		_, err := m.Start(r2req())
		startRes <- err
	}()
	select {
	case <-g.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("spawn never entered the gate")
	}
	closeDone := make(chan struct{})
	go func() {
		m.Close()
		close(closeDone)
	}()
	if !goschedWait(3*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.closed
	}) {
		t.Fatal("manager close did not mark closed")
	}
	close(g.gate)
	close(g.proc.releaseWait)
	select {
	case err := <-startRes:
		if err != ErrClosed {
			t.Fatalf("start after shutdown = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("start never returned")
	}
	<-closeDone
	if got := g.proc.killCalls.Load(); got != 1 {
		t.Fatalf("KillGroup calls = %d, want exactly 1", got)
	}
	if got := g.file.closeCalls.Load(); got < 1 {
		t.Fatal("pty master never closed")
	}
	if got := g.proc.waitCalls.Load(); got != 1 {
		t.Fatalf("Wait calls = %d, want exactly 1", got)
	}
	if live, pending := m.Snapshot(); live != 0 || pending != 0 {
		t.Fatalf("inventory not drained: live=%d pending=%d", live, pending)
	}
}

// TestP4WP1R2ManagerLockOrder hammers concurrent operations against one guaranteed in-flight
// Start per round; the manager never deadlocks and every round stays bounded.
func TestP4WP1R2ManagerLockOrder(t *testing.T) {
	for round := 0; round < 120; round++ {
		g := newSpawnGate()
		m := NewManager("inst", WithSpawner(g.spawn))
		close(g.proc.releaseWait)
		g.file.Close()
		// One settled terminal first, so lookups target a real id.
		close(g.gate)
		settled, err := m.Start(r2req())
		if err != nil {
			t.Fatalf("round %d settled start: %v", round, err)
		}
		// The second spawn blocks inside a fresh gate: a guaranteed in-flight Start.
		g2 := newSpawnGate()
		m.mu.Lock()
		m.spawn = g2.spawn
		m.mu.Unlock()
		barrier := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = m.Start(r2req())
		}()
		// The second Start must genuinely be in flight inside the gate before the concurrent
		// burst, otherwise the round proves nothing about overlap.
		select {
		case <-g2.entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("round %d: second start never entered gate", round)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			_ = m.List("")
			_, _ = m.Snapshot()
			_, _ = m.LookupAny(settled.TerminalID)
			_, _ = m.Lookup(settled.TerminalID, 1)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			m.Close()
		}()
		close(barrier)
		close(g2.gate)
		close(g2.proc.releaseWait)
		g2.file.Close()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: lock-order deadlock", round)
		}
	}
}

// TestP4WP1R2ControllerCAS proves exact controller transition semantics.
func TestP4WP1R2ControllerCAS(t *testing.T) {
	g := newSpawnGate()
	close(g.gate)
	m := NewManager("inst", WithSpawner(g.spawn))
	defer func() {
		close(g.proc.releaseWait)
		g.file.Close()
		m.Close()
	}()
	v, err := m.Start(r2req())
	if err != nil {
		t.Fatal(err)
	}
	term, err := m.LookupAny(v.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	o1, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	o2, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := term.ReleaseController("", 0); err != ErrNotController {
		t.Fatalf("idle release empty id = %v, want ErrNotController", err)
	}
	if _, err := term.ReleaseController(o1.ID, 0); err != ErrNotController {
		t.Fatalf("idle release real id = %v, want ErrNotController", err)
	}
	gen, next, err := term.AcquireController(o1.ID, 0)
	if err != nil || gen != 1 || next != 1 {
		t.Fatalf("acquire = gen%d next%d %v", gen, next, err)
	}
	if _, _, err := term.AcquireController(o2.ID, gen); err != ErrControllerConflict {
		t.Fatalf("foreign acquire = %v, want conflict", err)
	}
	if _, err := term.ReleaseController(o2.ID, gen); err != ErrNotController {
		t.Fatalf("foreign release = %v, want ErrNotController", err)
	}
	if _, err := term.ReleaseController(o1.ID, 0); err != ErrStaleGeneration {
		t.Fatalf("stale release = %v, want stale", err)
	}
	gen2, err := term.ReleaseController(o1.ID, gen)
	if err != nil || gen2 <= gen {
		t.Fatalf("release = gen%d %v, want monotonic advance", gen2, err)
	}
	_, held, next2 := term.ControllerState()
	if held || next2 != 1 {
		t.Fatalf("post-release state held=%v next=%d", held, next2)
	}
	gen3, next3, err := term.AcquireController(o2.ID, gen2)
	if err != nil || next3 != 1 {
		t.Fatalf("reacquire = gen%d next%d %v", gen3, next3, err)
	}
	gen4, next4, err := term.AcquireController(o2.ID, gen3)
	if err != nil {
		t.Fatalf("same-holder reacquire with valid CAS: %v", err)
	}
	if gen4 <= gen3 || next4 != 1 {
		t.Fatalf("same-holder reacquire did not renew generation/reset sequence: gen %d -> %d next %d", gen3, gen4, next4)
	}
	if _, _, err := term.AcquireController(o2.ID, gen3); err != ErrStaleGeneration {
		t.Fatalf("reacquire with stale CAS = %v, want stale", err)
	}
}

// r2TailFile blocks its first read until ready; on unblock it emits the exact tail once with EOF
// unless the master was already closed — in which case no bytes ever surface.
type r2TailFile struct {
	entered chan struct{}
	ready   chan struct{}
	once    sync.Once
	closed  atomic.Bool
}

func newR2TailFile() *r2TailFile {
	return &r2TailFile{entered: make(chan struct{}), ready: make(chan struct{})}
}

func (f *r2TailFile) Read(p []byte) (int, error) {
	f.once.Do(func() { close(f.entered) })
	<-f.ready
	if f.closed.Load() {
		return 0, io.EOF
	}
	return copy(p, "exactly-14byte"), io.EOF
}

func (f *r2TailFile) Write(p []byte) (int, error) { return len(p), nil }

func (f *r2TailFile) Close() error {
	f.closed.Store(true)
	return nil
}

func (f *r2TailFile) SetSize(cols, rows int) error { return nil }

// TestP4WP1R2DrainBeforeEnd forces the process wait to complete BEFORE the reader is allowed any
// bytes: the end frame is published only after the exact 14-byte tail entered the ring, in order.
func TestP4WP1R2DrainBeforeEnd(t *testing.T) {
	file := newR2TailFile()
	proc := newFakeProc()
	m := NewManager("inst", WithSpawner(func(cwd string, cols, rows int) (terminalFile, processHandle, error) {
		return file, proc, nil
	}))
	defer m.Close()
	v, err := m.Start(r2req())
	if err != nil {
		t.Fatal(err)
	}
	term, err := m.LookupAny(v.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	o, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	// The reader is inside its first blocked Read before anything else happens.
	select {
	case <-file.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("reader never entered read")
	}
	// The process exits while the reader is still blocked: wait completes first, then the drain
	// window must hold the end frame back until the reader is released.
	close(proc.releaseWait)
	// R2 enters StateClosing and waits for the drain; a premature-close implementation closes the
	// master instead, which the file observes.
	closingOrClosed := goschedWait(3*time.Second, func() bool {
		if file.closed.Load() {
			return true
		}
		return term.View().State == StateClosing
	})
	if !closingOrClosed {
		t.Fatal("reaper never engaged after wait")
	}
	close(file.ready)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var data []byte
	var endOffset uint64
	gotEnd := false
	for !gotEnd {
		frame, err := o.Next(ctx)
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		switch frame.Kind {
		case "data":
			data = append(data, frame.Data...)
		case "end":
			gotEnd = true
			endOffset = frame.Offset
		}
	}
	if string(data) != "exactly-14byte" {
		t.Fatalf("end published ahead of output: got %q", data)
	}
	if endOffset != 14 {
		t.Fatalf("end offset = %d, want 14", endOffset)
	}
	if !file.closed.Load() {
		t.Fatal("master never closed after drain")
	}
}

// TestP4WP1R2ObserverCloseWhileWaiting proves observer close while a reap is blocked finishes:
// the detach never waits on the process, and everything joins once Wait unblocks.
func TestP4WP1R2ObserverCloseWhileWaiting(t *testing.T) {
	g := newSpawnGate()
	close(g.gate)
	m := NewManager("inst", WithSpawner(g.spawn))
	defer m.Close()
	v, err := m.Start(r2req())
	if err != nil {
		t.Fatal(err)
	}
	term, err := m.LookupAny(v.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	o, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	gen, _, err := term.AcquireController(o.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	closeRes := make(chan error, 1)
	go func() {
		_, err := term.Close(o.ID, gen)
		closeRes <- err
	}()
	select {
	case <-g.proc.killCh:
	case <-time.After(3 * time.Second):
		t.Fatal("close never killed the process group")
	}
	obsDone := make(chan struct{})
	go func() {
		o.Close()
		close(obsDone)
	}()
	select {
	case <-obsDone:
	case <-time.After(3 * time.Second):
		t.Fatal("observer close blocked behind process reap")
	}
	select {
	case <-closeRes:
		t.Fatal("terminal close completed before reap")
	default:
	}
	close(g.proc.releaseWait)
	g.file.Close()
	select {
	case <-closeRes:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal close never completed after reap")
	}
}
