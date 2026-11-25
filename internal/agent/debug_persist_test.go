package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// persistRecorder stands in for the store: it records what it stored, can refuse the writes of one
// state, and can hold a write until the test releases it.
type persistRecorder struct {
	mu      sync.Mutex
	stored  []DebugSnapshot
	refuse  string
	entered chan DebugSnapshot
	release chan struct{}
}

func (r *persistRecorder) persist(s DebugSnapshot) error {
	if r.entered != nil {
		r.entered <- s
	}
	if r.release != nil {
		<-r.release
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.State == r.refuse {
		return errors.New("injected persist failure")
	}
	r.stored = append(r.stored, s)
	return nil
}

func (r *persistRecorder) setRefuse(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = state
}

func (r *persistRecorder) states() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, s := range r.stored {
		out = append(out, s.State)
	}
	return out
}

// A pause is stored while the control holds its lock, so a snapshot requested meanwhile waits for the store
// and reports the pause only with its revision, and the observer is told of it only after it is stored.
func TestDebugPauseIsStoredBeforeItIsPublished(t *testing.T) {
	r := &persistRecorder{entered: make(chan DebugSnapshot, 4), release: make(chan struct{})}
	lockHeld := make(chan bool, 4)
	events := make(chan DebugSnapshot, 4)
	d, err := NewDebugControl("run-p", &DebugOptions{PauseOnStart: true}, func(s DebugSnapshot) { events <- s })
	if err != nil {
		t.Fatal(err)
	}
	d.Persist = func(s DebugSnapshot) error {
		if d.mu.TryLock() {
			d.mu.Unlock()
			lockHeld <- false
		} else {
			lockHeld <- true
		}
		return r.persist(s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	boundary := make(chan error, 1)
	go func() { boundary <- d.Boundary(ctx, DebugBoundary{Event: "BeforeModelCall", Step: 1}, nil) }()
	<-r.entered
	if !<-lockHeld {
		t.Fatal("the pause was written without the control lock held")
	}
	snapshot := make(chan DebugSnapshot, 1)
	go func() { snapshot <- d.Snapshot() }()
	close(r.release)
	published := <-events
	if published.State != "paused" || r.states()[0] != "paused" || r.stored[0].Revision != published.Revision {
		t.Fatalf("published %+v, stored %+v", published, r.stored)
	}
	if got := <-snapshot; got.State != "paused" || got.Revision != published.Revision {
		t.Fatalf("snapshot %+v before the pause was stored", got)
	}
	cancel()
	if err := <-boundary; !errors.Is(err, context.Canceled) {
		t.Fatalf("paused boundary after cancel = %v, want context.Canceled", err)
	}
}

// A refused pause is not published: the boundary fails with the persistence error, and the run is not paused.
func TestDebugRefusedPauseIsNotPublished(t *testing.T) {
	r := &persistRecorder{refuse: "paused"}
	events := make(chan DebugSnapshot, 4)
	d, err := NewDebugControl("run-r", &DebugOptions{PauseOnStart: true}, func(s DebugSnapshot) { events <- s })
	if err != nil {
		t.Fatal(err)
	}
	d.Persist = r.persist
	err = d.Boundary(context.Background(), DebugBoundary{Event: "BeforeModelCall", Step: 1}, nil)
	if !errors.Is(err, ErrDebugPersistence) {
		t.Fatalf("boundary error = %v, want the persistence error", err)
	}
	if len(events) != 0 {
		t.Fatalf("a refused pause was published: %+v", <-events)
	}
	if got := d.Snapshot(); got.State == "paused" {
		t.Fatalf("a refused pause is paused: %+v", got)
	}
}

// A refused resume keeps the pause at its revision, so the same continue can be retried and then succeeds.
func TestDebugRefusedResumeKeepsPauseAndRetries(t *testing.T) {
	r := &persistRecorder{}
	events := make(chan DebugSnapshot, 4)
	d, err := NewDebugControl("run-c", &DebugOptions{PauseOnStart: true}, func(s DebugSnapshot) { events <- s })
	if err != nil {
		t.Fatal(err)
	}
	d.Persist = r.persist
	boundary := make(chan error, 1)
	go func() {
		boundary <- d.Boundary(context.Background(), DebugBoundary{Event: "BeforeModelCall", Step: 1}, nil)
	}()
	paused := <-events
	r.setRefuse("running")
	if _, err := d.Command(paused.Revision, "continue", nil); !errors.Is(err, ErrDebugPersistence) {
		t.Fatalf("refused continue error = %v", err)
	}
	if got := d.Snapshot(); got.State != "paused" || got.Revision != paused.Revision {
		t.Fatalf("after a refused continue: %+v, want paused at revision %d", got, paused.Revision)
	}
	r.setRefuse("")
	if _, err := d.Command(paused.Revision, "continue", nil); err != nil {
		t.Fatalf("retried continue: %v", err)
	}
	if err := <-boundary; err != nil {
		t.Fatal(err)
	}
	if got := r.states(); len(got) != 2 || got[0] != "paused" || got[1] != "running" {
		t.Fatalf("stored states %v, want paused then running", got)
	}
}

// Cancelling a paused boundary ends it without a new stored state, and closing afterwards stores nothing.
func TestDebugPausedBoundaryCancelsAndClosesWithoutStoringMore(t *testing.T) {
	r := &persistRecorder{}
	events := make(chan DebugSnapshot, 4)
	d, err := NewDebugControl("run-x", &DebugOptions{PauseOnStart: true}, func(s DebugSnapshot) { events <- s })
	if err != nil {
		t.Fatal(err)
	}
	d.Persist = r.persist
	ctx, cancel := context.WithCancel(context.Background())
	boundary := make(chan error, 1)
	go func() { boundary <- d.Boundary(ctx, DebugBoundary{Event: "BeforeModelCall", Step: 1}, nil) }()
	<-events
	cancel()
	if err := <-boundary; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled boundary error = %v", err)
	}
	d.Close()
	if got := r.states(); len(got) != 1 || got[0] != "paused" {
		t.Fatalf("stored states %v, want only the pause", got)
	}
}
