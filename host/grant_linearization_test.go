package host

// HP1C-ACC-F02 / HP1-F05: authorization changes are linearized with guarded effects without adding a
// lock-order edge to the Engine's single SQLite connection. These tests drive the real Embedded guard,
// the real Core Start (its commit runs inside BEGIN IMMEDIATE), the real session.updateUi handler and a
// direct Core write. Every wait is bounded; a fixture that detects a stall releases its barriers and
// leaves the blocked Engine unclosed so the failure is reported instead of hanging the test binary.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

const linearBound = 10 * time.Second

type countingAnswer struct{ calls atomic.Int64 }

func (*countingAnswer) Model() string { return "linear" }
func (p *countingAnswer) Complete(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
}

type linearFixture struct {
	t        *testing.T
	h        *Embedded
	engine   *runtime.Engine
	provider *countingAnswer
	stuck    atomic.Bool
	release  []func()
	mu       sync.Mutex
}

func newLinearFixture(t *testing.T) *linearFixture {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	ws := filepath.Join(home, "ws")
	for _, dir := range []string{filepath.Join(home, "xdg", "lumencortex"), ws} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	doc := `{"model": "test/m0", "providers": {"test": {"settings": {"baseURL": "http://127.0.0.1:9/v1"}, "models": {"m0": {"modelID": "m0"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "xdg", "lumencortex", config.FileName), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &linearFixture{t: t, provider: &countingAnswer{}}
	engine, err := runtime.Open(runtime.Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return f.provider, nil }})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		engine.Close()
		t.Fatal(err)
	}
	h, err := NewEmbedded(Config{Engine: engine, Supervisor: sup, Principal: Principal{Name: "linear"}})
	if err != nil {
		sup.Close()
		engine.Close()
		t.Fatal(err)
	}
	f.h, f.engine = h, engine
	t.Cleanup(func() {
		f.mu.Lock()
		for _, r := range f.release {
			r()
		}
		f.mu.Unlock()
		if f.stuck.Load() {
			t.Log("a stalled fixture is left open: closing it would block on the stall")
			return
		}
		// Close drains admitted effects; a broken drain must fail the test, not hang the binary.
		closed := make(chan struct{})
		go func() {
			h.Close()
			sup.Close()
			engine.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(linearBound):
			t.Errorf("closing the fixture did not finish within %v: an admitted effect never left", linearBound)
		}
	})
	return f
}

// barrier returns a channel and an idempotent release registered for cleanup.
func (f *linearFixture) barrier() (chan struct{}, func()) {
	ch := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(ch) }) }
	f.mu.Lock()
	f.release = append(f.release, release)
	f.mu.Unlock()
	return ch, release
}

func (f *linearFixture) session(goal string) string {
	f.t.Helper()
	s, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: goal})
	if err != nil {
		f.t.Fatal(err)
	}
	return s.ID
}

type linearOutcome struct {
	err     error
	elapsed time.Duration
}

func (f *linearFixture) wait(name string, ch <-chan linearOutcome) linearOutcome {
	f.t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(linearBound):
		f.stuck.Store(true)
		f.t.Fatalf("%s did not finish within %v: authorization and the store are deadlocked", name, linearBound)
	}
	return linearOutcome{}
}

// until waits for cond, which must not block, to hold. It reads the authorization state with TryLock so
// a guard that wrongly keeps grantsMu across an effect is reported as a stall, not a hang.
func (f *linearFixture) until(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(linearBound)
	for !cond() {
		if time.Now().After(deadline) {
			f.stuck.Store(true)
			f.t.Fatalf("barrier %q not reached within %v", what, linearBound)
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *linearFixture) env() *callEnv {
	cc := f.h.callContext()
	return &callEnv{WorkspaceFacade: f.h.facade, cc: &cc}
}

func (f *linearFixture) inflight() (int, bool) {
	if !f.h.gate.mu.TryLock() {
		return 0, false
	}
	defer f.h.gate.mu.Unlock()
	n := 0
	for _, c := range f.h.gate.inflight {
		n += c
	}
	return n, true
}

func (f *linearFixture) generation() (uint64, bool) {
	if !f.h.gate.mu.TryLock() {
		return 0, false
	}
	defer f.h.gate.mu.Unlock()
	return f.h.gate.generation, true
}

// startGuard captures execution.start's grant the way Call does and returns its real mutation guard.
func (f *linearFixture) startGuard(sessionID string) (context.Context, func(context.Context, func() error) error) {
	f.t.Helper()
	gen, err := f.h.gate.Capture(hostapi.CapExecutionStart)
	if err != nil {
		f.t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), callGrantKey{}, gen)
	guard, err := f.env().mutationGuard(ctx, hostapi.CapExecutionStart, hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sessionID}, true)
	if err != nil {
		f.t.Fatal(err)
	}
	return ctx, guard
}

func (f *linearFixture) start(ctx context.Context, sessionID string, guard func(context.Context, func() error) error) <-chan linearOutcome {
	done := make(chan linearOutcome, 1)
	go func() {
		t0 := time.Now()
		_, err := f.h.facade.supervisor.StartHostRun(ctx, sessionID, runtime.AgentOptions{Input: "hi", Policy: "read-only", MaxSteps: 2}, nil, guard, func(runtime.HostRunSettlement) {})
		done <- linearOutcome{err, time.Since(t0)}
	}()
	return done
}

func (f *linearFixture) updateUI(sessionID, title string) <-chan linearOutcome {
	done := make(chan linearOutcome, 1)
	go func() {
		t0 := time.Now()
		body, _ := json.Marshal(hostapi.UpdateSessionUIRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sessionID}, Title: &title})
		_, err := f.h.Call(context.Background(), hostapi.MethodUpdateSessionUI, body)
		done <- linearOutcome{err, time.Since(t0)}
	}()
	return done
}

func (f *linearFixture) setGrants(grants []string) <-chan linearOutcome {
	done := make(chan linearOutcome, 1)
	go func() {
		t0 := time.Now()
		f.h.SetGrants(grants)
		done <- linearOutcome{nil, time.Since(t0)}
	}()
	return done
}

func allBut(revoked string) []string {
	var out []string
	for _, c := range hostapi.SupportedCapabilities() {
		if c != revoked {
			out = append(out, c)
		}
	}
	return out
}

// A Start holds the SQLite connection inside BEGIN IMMEDIATE and has not reached its guard; another
// guarded mutation has been admitted and waits for the connection; a grant change arrives. Every party
// finishes. A grant change refuses the Start (the revocation wins): its transaction rolls back and no
// Run, epoch, input or provider request exists. Without a grant change the Start is admitted.
func TestGrantChangeDuringAStartCommitDoesNotDeadlockTheEngine(t *testing.T) {
	cases := []struct {
		name   string
		grants func() []string
		change bool
	}{
		{"control", nil, false},
		{"same grants, new generation", func() []string { return nil }, true},
		{"execution.start revoked", func() []string { return allBut(hostapi.CapExecutionStart) }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLinearFixture(t)
			ctx := context.Background()
			startID, uiID, otherID := f.session("start"), f.session("ui"), f.session("other")
			before, err := f.engine.MessagePage(ctx, startID, -1, 10)
			if err != nil {
				t.Fatal(err)
			}

			// B: paused after Core opened the Start transaction and called the Host CommitGuard,
			// before the real guard runs.
			bctx, realGuard := f.startGuard(startID)
			holding, releaseHolding := f.barrier()
			proceed, releaseB := f.barrier()
			bDone := f.start(bctx, startID, func(c context.Context, effect func() error) error {
				releaseHolding()
				<-proceed
				return realGuard(c, effect)
			})
			select {
			case <-holding:
			case o := <-bDone:
				t.Fatalf("Start finished before its commit guard: %v", o.err)
			case <-time.After(linearBound):
				t.Fatal("Start never reached its commit guard")
			}

			// A: admitted by its guard, then waiting for the connection B holds.
			aDone := f.updateUI(uiID, "renamed")
			f.until("session.updateUi admitted", func() bool { n, ok := f.inflight(); return ok && n == 1 })

			// C: a direct Core write with no Host involvement.
			cDone := make(chan linearOutcome, 1)
			go func() {
				t0 := time.Now()
				title := "other"
				_, err := f.engine.UpdateSessionUI(ctx, otherID, runtime.SessionUIPatch{Title: &title})
				cDone <- linearOutcome{err, time.Since(t0)}
			}()

			// W: the grant change publishes its generation and waits for A to leave.
			var wDone <-chan linearOutcome
			if tc.change {
				published, _ := f.generation()
				wDone = f.setGrants(tc.grants())
				f.until("SetGrants published", func() bool { g, ok := f.generation(); return ok && g > published })
				select {
				case o := <-wDone:
					t.Fatalf("SetGrants returned while an admitted effect was still running (%v)", o.elapsed)
				default:
				}
			}
			releaseB()

			a, b, c := f.wait("A session.updateUi", aDone), f.wait("B execution.start", bDone), f.wait("C direct Core write", cDone)
			if tc.change {
				f.wait("W SetGrants", wDone)
			}
			if a.err != nil || c.err != nil {
				t.Fatalf("A=%v C=%v", a.err, c.err)
			}
			identity, err := f.engine.RunIdentity(ctx, startID)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.change {
				if b.err != nil || identity.RunID == "" {
					t.Fatalf("control Start not admitted: err=%v identity=%+v", b.err, identity)
				}
				return
			}
			if hostapi.CodeOf(b.err) != hostapi.CodePermissionDenied {
				t.Fatalf("Start under a replaced grant generation: %v, want PERMISSION_DENIED", b.err)
			}
			after, err := f.engine.MessagePage(ctx, startID, -1, 10)
			if err != nil {
				t.Fatal(err)
			}
			if identity.RunID != "" || identity.Epoch != 0 || len(after.Messages) != len(before.Messages) || f.provider.calls.Load() != 0 {
				t.Fatalf("refused Start left state: identity=%+v messages %d->%d providerCalls=%d", identity, len(before.Messages), len(after.Messages), f.provider.calls.Load())
			}
		})
	}
}

// The commit wins: a Start already admitted inside its commit when execution.start is revoked keeps
// its Run under the supervisor. SetGrants returns only after that commit finished, so no effect of the
// replaced grants runs after it returns, and a new Start is refused.
func TestACommitAdmittedBeforeRevocationKeepsItsRun(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	startID := f.session("commit wins")
	bctx, realGuard := f.startGuard(startID)
	inEffect, releaseInEffect := f.barrier()
	proceed, releaseB := f.barrier()
	var committed atomic.Bool
	bDone := f.start(bctx, startID, func(c context.Context, effect func() error) error {
		return realGuard(c, func() error {
			releaseInEffect()
			<-proceed
			err := effect()
			committed.Store(true)
			return err
		})
	})
	select {
	case <-inEffect:
	case o := <-bDone:
		t.Fatalf("Start finished before its commit: %v", o.err)
	case <-time.After(linearBound):
		t.Fatal("Start never reached its commit")
	}
	published, _ := f.generation()
	committedAtReturn := make(chan bool, 1)
	wDone := make(chan linearOutcome, 1)
	go func() {
		t0 := time.Now()
		f.h.SetGrants(allBut(hostapi.CapExecutionStart))
		committedAtReturn <- committed.Load()
		wDone <- linearOutcome{nil, time.Since(t0)}
	}()
	f.until("SetGrants published", func() bool { g, ok := f.generation(); return ok && g > published })
	select {
	case <-wDone:
		t.Fatal("SetGrants returned while the admitted commit was still running")
	default:
	}
	releaseB()
	if b := f.wait("B execution.start", bDone); b.err != nil {
		t.Fatalf("admitted commit failed: %v", b.err)
	}
	f.wait("W SetGrants", wDone)
	if !<-committedAtReturn {
		t.Fatal("SetGrants returned before the admitted commit finished")
	}
	deadline := time.Now().Add(linearBound)
	for f.h.facade.supervisor.Active(startID) {
		if time.Now().After(deadline) {
			t.Fatal("the admitted Run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, info, err := f.engine.Session(ctx, startID)
	if err != nil || info.Status != "completed" || f.provider.calls.Load() == 0 {
		t.Fatalf("revoking the transport grant ended the admitted Run: status=%q calls=%d err=%v", info.Status, f.provider.calls.Load(), err)
	}
	other := f.session("after revocation")
	body, _ := json.Marshal(hostapi.StartExecutionRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: other}, CommandID: "after", Policy: hostapi.PolicyReadOnly})
	if _, err := f.h.Call(ctx, hostapi.MethodStartExecution, body); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("Start after revocation: %v", err)
	}
}

// After SetGrants returns, a step prepared under the replaced generation is refused at its final
// check, a required capability revoked meanwhile is refused, and an open stream delivers nothing more.
func TestReplacedGenerationGetsNothingAfterSetGrants(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	sessionID := f.session("stale generation")
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sessionID}
	gen, err := f.h.gate.Capture(hostapi.CapSessionsWrite)
	if err != nil {
		t.Fatal(err)
	}
	gctx := context.WithValue(ctx, callGrantKey{}, gen)
	guard, err := f.env().mutationGuard(gctx, hostapi.CapSessionsWrite, scope, true)
	if err != nil {
		t.Fatal(err)
	}
	required, err := f.env().mutationGuard(context.WithValue(ctx, callGrantKey{}, uint64(0)), hostapi.CapSessionsWrite, scope, true, hostapi.CapExecutionStart)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := f.h.Stream(ctx, hostapi.MethodSubscribeEventsScoped, mustJSON(t, hostapi.SubscribeEventsScopedRequest{Scope: scope}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Recv(ctx); err != nil { // the binding item
		t.Fatal(err)
	}

	f.h.SetGrants(allBut(hostapi.CapExecutionStart))
	ran := false
	if err := guard(gctx, func() error { ran = true; return nil }); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || ran {
		t.Fatalf("stale generation effect: ran=%v err=%v", ran, err)
	}
	if err := required(ctx, func() error { ran = true; return nil }); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || ran {
		t.Fatalf("revoked required capability: ran=%v err=%v", ran, err)
	}
	if _, err := f.h.facade.supervisor.Start(ctx, sessionID, runtime.AgentOptions{Policy: "read-only"}); err != nil {
		t.Fatal(err)
	}
	rctx, cancel := context.WithTimeout(ctx, linearBound)
	defer cancel()
	if _, err := stream.Recv(rctx); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("an open stream delivered under a replaced generation: %v", err)
	}
	if n, ok := f.inflight(); !ok || n != 0 {
		t.Fatalf("refused steps left %d in flight", n)
	}
}

// Concurrent grant changes, effects and Close neither deadlock nor leak an admitted step; a step that
// panics or is released twice is counted once; and no later SetGrants reopens a closed server.
func TestConcurrentGrantChangesAndCloseDrainAndStayClosed(t *testing.T) {
	f := newLinearFixture(t)
	ctx := context.Background()
	scope := hostapi.Scope{WorkspaceID: f.h.WorkspaceID()}

	release, err := f.h.gate.HoldGeneration(ctx, hostapi.CapSessionsWrite, 0)
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	guard, err := f.env().mutationGuard(ctx, hostapi.CapSessionsWrite, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		_ = guard(ctx, func() error { panic("effect panics") })
	}()
	if n, ok := f.inflight(); !ok || n != 0 {
		t.Fatalf("double release or a panicking effect left %d in flight", n)
	}

	done := make(chan linearOutcome, 64)
	var workers sync.WaitGroup
	for range 16 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range 50 {
				guard, err := f.env().mutationGuard(context.WithValue(ctx, callGrantKey{}, uint64(0)), hostapi.CapSessionsWrite, scope, false)
				if err != nil {
					continue
				}
				_ = guard(ctx, func() error { time.Sleep(50 * time.Microsecond); return nil })
			}
		}()
	}
	for i := range 8 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := range 20 {
				if (i+j)%2 == 0 {
					f.h.SetGrants(nil)
				} else {
					f.h.SetGrants(allBut(hostapi.CapSessionsWrite))
				}
			}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		time.Sleep(5 * time.Millisecond)
		_ = f.h.Close()
	}()
	go func() {
		t0 := time.Now()
		workers.Wait()
		done <- linearOutcome{nil, time.Since(t0)}
	}()
	f.wait("concurrent effects, grant changes and Close", done)
	if n, ok := f.inflight(); !ok || n != 0 {
		t.Fatalf("%d steps left in flight", n)
	}
	f.h.SetGrants(nil)
	if _, err := f.h.gate.HoldGeneration(ctx, hostapi.CapSessionsWrite, 0); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("a closed server was reopened by SetGrants: %v", err)
	}
	if _, err := f.h.Call(ctx, hostapi.MethodListSessions, mustJSON(t, hostapi.ListSessionsRequest{Scope: scope})); hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("Call after Close and SetGrants: %v", err)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(fmt.Errorf("marshal %T: %w", v, err))
	}
	return raw
}
