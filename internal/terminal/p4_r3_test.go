package terminal

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type r3ReplayFile struct {
	*fakeFile
	data *bytes.Reader
}

func (f *r3ReplayFile) Read(p []byte) (int, error) { return f.data.Read(p) }

func r3ReadOnly(t *testing.T, term *Terminal, id string) {
	t.Helper()
	if _, _, err := term.AcquireController(id, term.View().ControllerGeneration); err != ErrNotReady {
		t.Errorf("acquire on %s: %v", term.View().State, err)
	}
	if _, err := term.Write(id, 1, 1, []byte("x")); err != ErrNotReady {
		t.Errorf("write on %s: %v", term.View().State, err)
	}
	if err := term.Resize(id, 1, 99, 33); err != ErrNotReady {
		t.Errorf("resize on %s: %v", term.View().State, err)
	}
	if _, err := term.Close(id, 1); err != ErrNotReady {
		t.Errorf("close on %s: %v", term.View().State, err)
	}
}

func TestP4WP1R3RetainedReplay(t *testing.T) {
	payload := bytes.Repeat([]byte{0, 1, 2, 0xff, 0x80, 5, 6}, RingBytes/7+3)
	file := &r3ReplayFile{newFakeFile(), bytes.NewReader(payload)}
	proc := newFakeProc()
	close(proc.releaseWait)
	m := NewManager("inst", WithSpawner(func(string, int, int) (terminalFile, processHandle, error) {
		return file, proc, nil
	}))
	defer m.Close()
	v, err := m.Start(r2req())
	if err != nil {
		t.Fatal(err)
	}
	term, err := m.Lookup(v.TerminalID, v.Generation)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-term.done:
	case <-ctx.Done():
		t.Fatal("process never reaped")
	}
	v = term.View()
	first, next := uint64(len(payload)-RingBytes), uint64(len(payload))
	if v.State != StateExited || v.FirstOffset != first || v.NextOffset != next || file.closeCalls.Load() != 1 {
		t.Fatalf("not retained after master close: %s [%d,%d)", v.State, v.FirstOffset, v.NextOffset)
	}
	if _, err := term.Attach(next+1, ObserverOwner{}); err != ErrFutureOffset {
		t.Errorf("future offset: %v", err)
	}
	offsets := []uint64{0, first - 1, first, next - 9}
	for range MaxObservers + 1 {
		offsets = append(offsets, next)
	}
	for _, start := range offsets {
		o, err := term.Attach(start, ObserverOwner{})
		if err != nil {
			t.Fatalf("retained attach at %d: %v", start, err)
		}
		if start == 0 {
			r3ReadOnly(t, term, o.ID)
		}
		pos := start
		if pos < first {
			gap, err := o.Next(ctx)
			if err != nil || gap.Kind != "gap" || gap.Offset != pos ||
				gap.NextOffset != first || len(gap.Data) != 0 {
				t.Fatalf("missing exact gap [%d,%d): %v", pos, first, err)
			}
			pos = first
		}
		for pos < next {
			frame, err := o.Next(ctx)
			if err != nil || frame.Kind != "data" || frame.Offset != pos ||
				len(frame.Data) == 0 || len(frame.Data) > MaxFrameBytes ||
				frame.NextOffset != pos+uint64(len(frame.Data)) || frame.NextOffset > next ||
				!bytes.Equal(frame.Data, payload[pos:frame.NextOffset]) {
				t.Fatalf("bad retained data at %d: %v", pos, err)
			}
			pos = frame.NextOffset
		}
		end, err := o.Next(ctx)
		if err != nil || end.Kind != "end" || end.State != StateExited ||
			end.Offset != next || end.NextOffset != next || end.ExitKnown || len(end.Data) != 0 {
			t.Fatalf("missing exact end at %d: %v", next, err)
		}
		if term.ObserverLive(o.ID) {
			t.Fatal("end leaked an observer slot")
		}
		if _, err := o.Next(ctx); err != context.Canceled || ctx.Err() != nil {
			t.Fatalf("second end: %v", err)
		}
		o.Close()
	}
	if proc.killCalls.Load() != 0 {
		t.Fatal("read-only replay signalled process")
	}
}

func r3Running(t *testing.T) (*Terminal, *fakeProc, func()) {
	t.Helper()
	g := newSpawnGate()
	close(g.gate)
	m := NewManager("inst", WithSpawner(g.spawn))
	finish := sync.OnceFunc(func() { close(g.proc.releaseWait); _ = g.file.Close() })
	t.Cleanup(func() { finish(); m.Close() })
	v, err := m.Start(r2req())
	if err != nil {
		t.Fatal(err)
	}
	term, err := m.Lookup(v.TerminalID, v.Generation)
	if err != nil {
		t.Fatal(err)
	}
	return term, g.proc, finish
}

func TestP4WP1R3IdleController(t *testing.T) {
	term, proc, _ := r3Running(t)
	before := term.View()
	if _, err := term.Write("", 0, 1, []byte("x")); err != ErrNotController {
		t.Errorf("idle write: %v", err)
	}
	if err := term.Resize("", 0, 99, 33); err != ErrNotController {
		t.Errorf("idle resize: %v", err)
	}
	if _, err := term.ReleaseController("", 0); err != ErrNotController {
		t.Errorf("idle release: %v", err)
	}
	for _, tc := range []struct {
		id  string
		gen uint64
	}{{"obs", 0}, {"", 1}, {"", 0}} {
		if _, err := term.Close(tc.id, tc.gen); err != ErrNotController {
			t.Errorf("Close(%q,%d): %v, want ErrNotController", tc.id, tc.gen, err)
		}
		if v := term.View(); v.State != StateRunning || v != before || proc.killCalls.Load() != 0 {
			t.Errorf("idle effect: state=%s kills=%d", v.State, proc.killCalls.Load())
		}
	}
	if gen, held, next := term.ControllerState(); held || gen != 0 || next != 1 {
		t.Errorf("idle CAS advanced: %d/%t/%d", gen, held, next)
	}
}

func TestP4WP1R3ClosingReplay(t *testing.T) {
	term, proc, finish := r3Running(t)
	holder, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	gen, _, err := term.AcquireController(holder.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := term.Close(holder.ID, 0); err != ErrStaleGeneration {
		t.Fatalf("holder zero generation: %v", err)
	}
	closed := make(chan error, 1)
	go func() { _, err := term.Close(holder.ID, gen); closed <- err }()
	select {
	case <-proc.killCh:
	case <-time.After(3 * time.Second):
		t.Fatal("close did not signal process")
	}
	if term.View().State != StateClosing {
		t.Fatal("missing closing state")
	}
	o, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatalf("attach while closing: %v", err)
	}
	defer o.Close()
	r3ReadOnly(t, term, o.ID)
	finish()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("close did not reap")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if end, err := o.Next(ctx); err != nil || end.Kind != "end" || end.State != StateExited {
		t.Fatalf("closing replay end: %v", err)
	}
	late, err := term.Attach(0, ObserverOwner{})
	if err != nil {
		t.Fatalf("attach after explicit close: %v", err)
	}
	late.Close()
	if proc.killCalls.Load() != 1 {
		t.Fatal("repeated termination")
	}
	term.manager.Close()
	if _, err := term.Attach(0, ObserverOwner{}); err == nil {
		t.Fatal("manager shutdown allowed new observer")
	}
}

func TestP4WP1R3FailedAndEvicted(t *testing.T) {
	// A failed start is never readable. Retiring the oldest successful entry must also
	// invalidate cached pointers.
	fail := false
	m := NewManager("inst", WithSpawner(func(string, int, int) (terminalFile, processHandle, error) {
		if fail {
			return nil, nil, errors.New("spawn refused")
		}
		p := newFakeProc()
		close(p.releaseWait)
		return &shortWriteFile{}, p, nil
	}))
	defer m.Close()
	var oldest *Terminal
	for i := 0; i < MaxReapedSummaries; i++ {
		v, err := m.Start(r2req())
		if err != nil {
			t.Fatal(err)
		}
		if !goschedWait(2*time.Second, func() bool {
			_, ok := m.ReapedSummary(v.TerminalID)
			return ok
		}) {
			t.Fatal("missing summary")
		}
		if i == 0 {
			oldest, err = m.LookupAny(v.TerminalID)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	fail = true
	if _, err := m.Start(r2req()); err == nil {
		t.Fatal("failed start succeeded")
	}
	if _, err := m.LookupAny(oldest.id); err != ErrNotFound {
		t.Fatalf("not evicted: %v", err)
	}
	if _, err := oldest.Attach(0, ObserverOwner{}); err == nil {
		t.Fatal("cached pointer bypassed eviction")
	}
	for _, v := range m.List("") {
		if v.State != StateFailed {
			continue
		}
		term, err := m.LookupAny(v.TerminalID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := term.Attach(0, ObserverOwner{}); err != ErrNotReady {
			t.Fatalf("failed attach: %v", err)
		}
		return
	}
	t.Fatal("missing failed start")
}
