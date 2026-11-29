package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// sr01eProvider counts the requests it receives and answers none of them until its run is cancelled. entered is
// closed at the first request.
type sr01eProvider struct {
	mu      sync.Mutex
	calls   int
	entered chan struct{}
	once    sync.Once
}

func newSR01eProvider() *sr01eProvider {
	return &sr01eProvider{entered: make(chan struct{})}
}

func (p *sr01eProvider) Model() string { return "sr01e" }

func (p *sr01eProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	p.once.Do(func() { close(p.entered) })
	<-ctx.Done()
	return protocol.ProviderResponse{}, ctx.Err()
}

func (p *sr01eProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// A session task launched by a parent that is already cancelled, or by a caller that is already cancelled,
// never starts: no provider request, no active run.
func TestSessionTaskRefusesAnAlreadyCancelledLaunch(t *testing.T) {
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	parent := newTestSession(t, engine, "parent")
	child := newTestSession(t, engine, "child")
	if err := engine.store.AddRelation(context.Background(), session.Relation{
		ParentSessionID: parent.ID, ChildSessionID: child.ID, Kind: RelationExecution, Metadata: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	provider := newSR01eProvider()
	base := AgentOptions{ModelRef: bind(engine, provider), Policy: "workspace", MaxSteps: 2, sessionTask: true, parentSessionID: parent.ID}

	t.Run("cancelled origin", func(t *testing.T) {
		origin := &managedRun{done: make(chan struct{}), cancelRequested: true, stop: func(error) {}}
		supervisor.mu.Lock()
		supervisor.runs[parent.ID] = origin
		supervisor.mu.Unlock()
		defer func() {
			supervisor.mu.Lock()
			delete(supervisor.runs, parent.ID)
			supervisor.mu.Unlock()
		}()
		opts := base
		opts.ownerRun = origin
		if _, err := supervisor.Start(context.Background(), child.ID, opts); !errors.Is(err, context.Canceled) {
			t.Fatalf("launch under a cancelled parent: %v", err)
		}
		if supervisor.Active(child.ID) || provider.count() != 0 {
			t.Fatalf("a refused launch started: active=%v requests=%d", supervisor.Active(child.ID), provider.count())
		}
	})

	t.Run("cancelled caller", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := supervisor.Start(ctx, child.ID, base); !errors.Is(err, context.Canceled) {
			t.Fatalf("launch with a cancelled caller: %v", err)
		}
		if supervisor.Active(child.ID) || provider.count() != 0 {
			t.Fatalf("a refused launch started: active=%v requests=%d", supervisor.Active(child.ID), provider.count())
		}
	})
}

// The child's deadline is the earlier of the caller's deadline and its own limit, so a later bound on either side
// never lengthens the run.
func TestSessionTaskDeadlineIsTheEarlierOfCallerAndChild(t *testing.T) {
	for _, tc := range []struct {
		name          string
		caller, child time.Duration
	}{
		{"earlier child limit", 5 * time.Second, 200 * time.Millisecond},
		{"earlier caller deadline", 200 * time.Millisecond, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := taskRepo(t)
			engine, supervisor := openTaskEngine(t, root)
			defer engine.Close()
			defer supervisor.Close()
			child := newTestSession(t, engine, "deadline child")
			provider := newSR01eProvider()
			childLimit := time.Now().Add(tc.child)
			ctx, cancel := context.WithTimeout(context.Background(), tc.caller)
			defer cancel()
			started := time.Now()
			if _, err := supervisor.Start(ctx, child.ID, AgentOptions{
				ModelRef: bind(engine, provider), Policy: "workspace", MaxSteps: 2, sessionTask: true, Deadline: &childLimit,
			}); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, supervisor, child.ID)
			if elapsed := time.Since(started); elapsed > 4*time.Second {
				t.Fatalf("child ran past the earlier deadline: %s", elapsed)
			}
			if fields := sessionErrorFields(t, engine, child.ID); fields["kind"] != agent.KindDeadline {
				t.Fatalf("child end = %+v, want deadline", fields)
			}
		})
	}
}

// A user stop of an isolated child is durable: after a reopen the child records its kind and its end cause
// and nothing else about the provider.
func TestSessionTaskUserStopEndCauseSurvivesReopen(t *testing.T) {
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	var closeOnce sync.Once
	var closeErr error
	closeAll := func() error {
		closeOnce.Do(func() {
			supervisor.Close()
			closeErr = engine.Close()
		})
		return closeErr
	}
	t.Cleanup(func() { _ = closeAll() })
	child := newTestSession(t, engine, "reopen child")
	provider := newSR01eProvider()
	if _, err := supervisor.Start(context.Background(), child.ID, AgentOptions{
		ModelRef: bind(engine, provider), Policy: "workspace", MaxSteps: 2, sessionTask: true,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-provider.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the child never reached its model call")
	}
	if !supervisor.Cancel(child.ID) {
		t.Fatal("cancel reached no run")
	}
	waitInactive(t, supervisor, child.ID)
	if err := closeAll(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: root, Budget: Budget{MaxAgents: 8}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if fields := sessionErrorFields(t, reopened, child.ID); fields["kind"] != "cancelled" || fields["endCause"] != "user_stopped" {
		t.Fatalf("reopened end cause = %+v, want cancelled by the user", fields)
	}
}
