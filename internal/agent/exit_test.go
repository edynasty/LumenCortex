package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// faultStore is memoryStore with injectable failures that behave like the real store:
// writes made with a cancelled context fail.
type faultStore struct {
	*memoryStore
	failUpdate func(SessionPatch) error
	failAppend func(protocol.Message) error

	probeMu       sync.Mutex
	terminalCtxs  []context.Context // contexts of the Updates that wrote a terminal status
	terminalCalls int
}

func (s *faultStore) Update(ctx context.Context, id string, p SessionPatch) error {
	if s.failUpdate != nil {
		if err := s.failUpdate(p); err != nil {
			return err
		}
	}
	if p.Status != nil && *p.Status != StatusRunning {
		s.probeMu.Lock()
		s.terminalCalls++
		s.terminalCtxs = append(s.terminalCtxs, ctx)
		s.probeMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.memoryStore.Update(ctx, id, p)
}

func (s *faultStore) AppendMessage(ctx context.Context, id string, m protocol.Message, change *TaskStateChange) (int64, int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if s.failAppend != nil {
		if err := s.failAppend(m); err != nil {
			return 0, 0, err
		}
	}
	return s.memoryStore.AppendMessage(ctx, id, m, change)
}

// AppendAnswered is where the loop stores an assistant row now: the same fault hook applies to it.
func (s *faultStore) AppendAnswered(ctx context.Context, id, requestID string, m protocol.Message, displayThought string, usage *protocol.Usage) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.failAppend != nil {
		if err := s.failAppend(m); err != nil {
			return 0, err
		}
	}
	return s.memoryStore.AppendAnswered(ctx, id, requestID, m, displayThought, usage)
}

// CommitToolResult is where the loop stores a tool row now: the same fault hook applies to it.
func (s *faultStore) CommitToolResult(ctx context.Context, c ToolResultCommit) (int64, int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if s.failAppend != nil {
		if err := s.failAppend(c.Message); err != nil {
			return 0, 0, err
		}
	}
	return s.memoryStore.CommitToolResult(ctx, c)
}

// scriptTools runs fn for every tool call; the tool set is a single "shell" tool.
type scriptTools struct {
	fn       func(ctx context.Context, name string, args map[string]any) (protocol.ToolResult, error)
	executed int
}

func (t *scriptTools) Specs([]string) []protocol.ToolSpec {
	return []protocol.ToolSpec{{Name: "bash"}}
}

func (t *scriptTools) Execute(ctx context.Context, name string, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	t.executed++
	return t.fn(ctx, name, args)
}

// funcProvider answers every request with fn.
type funcProvider struct {
	fn func(ctx context.Context, call int, req protocol.ProviderRequest) (protocol.ProviderResponse, error)
	n  int
}

func (p *funcProvider) Model() string { return "fake" }

func (p *funcProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.n++
	return p.fn(ctx, p.n, req)
}

func shellCall(id string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call(id, "bash", `{"command":"x"}`)}}}
}

// newState is a running session as NewSession leaves it: the goal is the first transcript row.
func newState(id string) *memoryStore {
	return &memoryStore{state: SessionState{ID: id, Goal: "goal", Status: "running"}, steps: map[int64]any{},
		messages: []protocol.Message{{Role: "user", Content: "goal"}}}
}

type initialReadFailure struct {
	*memoryStore
	err error
}

func (s initialReadFailure) Get(context.Context, string) (SessionState, error) {
	return SessionState{}, s.err
}

func TestInitialReadFailurePreservesPriorUsage(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		fault := errors.New("storage read failed")
		if cancelled {
			cancel()
			fault = ctx.Err()
		}
		store := newState("prior")
		store.state.Usage = protocol.Usage{Requests: 7, TotalTokens: 271}
		loop := Loop{Models: testModels(&scriptedProvider{}), Store: initialReadFailure{store, fault}, Tools: fakeTools{}}
		res, err := loop.Run(ctx, "prior", Options{Session: testRef, MaxSteps: 1})
		cancel()
		want := StatusFailed
		if cancelled {
			want = StatusInterrupted
		}
		if !errors.Is(err, fault) || res.Status != want || store.state.Status != want || store.state.Usage.Requests != 7 || store.state.Usage.TotalTokens != 271 {
			t.Fatalf("cancelled=%v: result=%+v stored=%+v err=%v", cancelled, res, store.state, err)
		}
	}
}

// assertStoppedCallStored checks that a command-tool call stopped by the run's cancellation has exactly
// one terminal tool row, the runtime's interrupted result carrying want, and that every admitted execution
// was settled outcome_unknown - the run leaves a paired transcript and terminal provenance behind.
func assertStoppedCallStored(t *testing.T, store *memoryStore, callID, want string) {
	t.Helper()
	rows := toolRows(store.messages)
	if len(rows) != 1 || rows[0].ToolCallID != callID {
		t.Fatalf("tool rows = %+v, want one row for %s", rows, callID)
	}
	if rows[0].Origin != protocol.OriginToolInterrupted || !strings.Contains(rows[0].Content, want) {
		t.Fatalf("stopped call row = %+v, want origin tool_interrupted with %q", rows[0], want)
	}
	if last := store.messages[len(store.messages)-1]; last.Role != "tool" || last.ToolCallID != callID {
		t.Fatalf("the stopped call's row is not the last row: %+v", store.messages)
	}
	for _, x := range store.executions {
		if x.post == nil || x.post.Outcome != session.OutcomeUnknown {
			t.Fatalf("execution = %+v, want settled outcome_unknown", x)
		}
	}
}

func assertExit(t *testing.T, store *memoryStore, result Result, wantStatus, wantKind string) {
	t.Helper()
	if store.state.Status != wantStatus {
		t.Fatalf("persisted status = %q, want %q", store.state.Status, wantStatus)
	}
	if result.Status != wantStatus {
		t.Fatalf("result status = %q, want %q", result.Status, wantStatus)
	}
	if wantKind == "" {
		if store.cause != nil {
			t.Fatalf("a %s run must store no cause, got %v", wantStatus, store.cause)
		}
		return
	}
	if store.cause["kind"] != wantKind {
		t.Fatalf("persisted kind = %v, want %q (cause %v)", store.cause["kind"], wantKind, store.cause)
	}
	if message, _ := store.cause["message"].(string); message == "" {
		t.Fatalf("cause has no message: %v", store.cause)
	}
	if at, _ := store.cause["at"].(string); at == "" {
		t.Fatalf("cause has no timestamp: %v", store.cause)
	} else if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
		t.Fatalf("cause timestamp %q: %v", at, err)
	}
}

func TestEveryExitPathStoresStatusAndCause(t *testing.T) {
	storageErr := errors.New("disk I/O error")
	cases := []struct {
		name       string
		wantStatus string
		wantKind   string
		wantErr    func(error) bool
		run        func(t *testing.T) (*memoryStore, Result, error)
	}{
		{
			name: "cancelled before the first step", wantStatus: StatusInterrupted, wantKind: KindCancelled,
			wantErr: func(err error) bool { return errors.Is(err, context.Canceled) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("c1")
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				r, err := (&Loop{Models: testModels(cancelProvider{}), Store: store, Tools: fakeTools{}}).Run(ctx, "c1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "cancelled while the provider is working", wantStatus: StatusInterrupted, wantKind: KindCancelled,
			wantErr: func(err error) bool { return errors.Is(err, context.Canceled) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("c2")
				ctx, cancel := context.WithCancel(context.Background())
				provider := &funcProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					cancel()
					<-ctx.Done()
					return protocol.ProviderResponse{}, ctx.Err()
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(ctx, "c2", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "cancelled while a tool runs and the tool returns a result, not an error", wantStatus: StatusInterrupted, wantKind: KindCancelled,
			wantErr: func(err error) bool { return errors.Is(err, context.Canceled) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("c3")
				ctx, cancel := context.WithCancel(context.Background())
				// The shell runner reports a killed command like this: OK=false, no error.
				tools := &scriptTools{fn: func(ctx context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
					cancel()
					<-ctx.Done()
					return protocol.ToolResult{OK: false, Content: `{"exitCode":-1,"cancelled":true}`}, nil
				}}
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t1"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(ctx, "c3", Options{Session: testRef, MaxSteps: 3})
				assertStoppedCallStored(t, store, "t1", `"cancelled":true`)
				return store, r, err
			},
		},
		{
			name: "cancelled while a tool runs and the tool returns the context error", wantStatus: StatusInterrupted, wantKind: KindCancelled,
			wantErr: func(err error) bool { return errors.Is(err, context.Canceled) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("c4")
				ctx, cancel := context.WithCancel(context.Background())
				tools := &scriptTools{fn: func(ctx context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
					cancel()
					<-ctx.Done()
					return protocol.ToolResult{}, ctx.Err()
				}}
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t1"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(ctx, "c4", Options{Session: testRef, MaxSteps: 3})
				assertStoppedCallStored(t, store, "t1", session.InterruptedToolResult)
				return store, r, err
			},
		},
		{
			name: "a storage error that is really the cancellation", wantStatus: StatusInterrupted, wantKind: KindCancelled,
			wantErr: func(err error) bool { return errors.Is(err, context.Canceled) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("c5")
				fs := &faultStore{memoryStore: store}
				ctx, cancel := context.WithCancel(context.Background())
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					cancel() // the run is cancelled after the answer arrived; saving it fails with the context error
					return shellCall("t1"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: fs, Tools: fakeTools{}}).Run(ctx, "c5", Options{Session: testRef, MaxSteps: 3})
				return store, r, err
			},
		},
		{
			name: "max steps", wantStatus: StatusInterrupted, wantKind: KindMaxSteps,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "max steps") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("m1")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "m1", Options{Session: testRef, MaxSteps: 1})
				return store, r, err
			},
		},
		{
			name: "empty response", wantStatus: StatusInterrupted, wantKind: KindEmptyResponse,
			wantErr: func(err error) bool { return err != nil },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("e1")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant"}}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "e1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "reply cut at the output limit", wantStatus: StatusInterrupted, wantKind: KindOutputLimit,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "output token limit") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("l1")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "Let me write the patch: <｜DSML｜ invoke name=\"apply_patch\">"}, FinishReason: protocol.FinishLength}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "l1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "conversation turn cut at the output limit", wantStatus: StatusInterrupted, wantKind: KindOutputLimit,
			wantErr: func(err error) bool { return err != nil },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("l2")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "The answer is"}, FinishReason: protocol.FinishLength}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "l2", Options{Session: testRef, MaxSteps: 2, Interactive: true})
				return store, r, err
			},
		},
		{
			// N1: a cut reply with no text is output_limit, not empty_response (both are interrupted).
			name: "empty reply cut at the output limit", wantStatus: StatusInterrupted, wantKind: KindOutputLimit,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "output token limit") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("l3")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant"}, FinishReason: protocol.FinishLength}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "l3", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "provider unavailable", wantStatus: StatusInterrupted, wantKind: KindProviderAvailability,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "upstream down") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("p1")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{}, errors.New("upstream down")
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "p1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "storage error while saving the answer", wantStatus: StatusFailed, wantKind: KindStorage,
			wantErr: func(err error) bool { return errors.Is(err, storageErr) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("s1")
				fs := &faultStore{memoryStore: store, failAppend: func(m protocol.Message) error {
					if m.Role == "assistant" {
						return storageErr
					}
					return nil
				}}
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: fs, Tools: fakeTools{}}).Run(context.Background(), "s1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "storage error while saving a tool result", wantStatus: StatusFailed, wantKind: KindStorage,
			wantErr: func(err error) bool { return errors.Is(err, storageErr) },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("s2")
				fs := &faultStore{memoryStore: store, failAppend: func(m protocol.Message) error {
					if m.Role == "tool" {
						return storageErr
					}
					return nil
				}}
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t1"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: fs, Tools: fakeTools{}}).Run(context.Background(), "s2", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "panic in a tool", wantStatus: StatusFailed, wantKind: KindPanic,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "panic: tool exploded") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("k1")
				tools := &scriptTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
					panic("tool exploded")
				}}
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t1"), nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "k1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "panic in the provider after the run was cancelled", wantStatus: StatusFailed, wantKind: KindPanic,
			wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "panic: provider exploded") },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("k2")
				ctx, cancel := context.WithCancel(context.Background())
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					cancel()
					panic("provider exploded")
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(ctx, "k2", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
		{
			name: "completed", wantStatus: StatusCompleted, wantKind: "",
			wantErr: func(err error) bool { return err == nil },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("d1")
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return protocol.ProviderResponse{Message: protocol.Message{Content: "all done"}}, nil
				}}
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "d1", Options{Session: testRef, MaxSteps: 2})
				if store.state.Final != "all done" {
					t.Errorf("final = %q", store.state.Final)
				}
				return store, r, err
			},
		},
		{
			name: "workflow human gate", wantStatus: StatusWaitingGate, wantKind: KindWorkflowGate,
			wantErr: func(err error) bool { return err == nil },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("g1")
				workflow := []byte(`{"id":"approval","facts":{"ready":true},"actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"gates":[{"id":"deny","type":"human","fact":"approved","equals":false}]}}}`)
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					t.Error("the provider must not be called while a human gate is pending")
					return protocol.ProviderResponse{}, errors.New("unexpected call")
				}}
				store.seed(t, workflow, nil)
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "g1", Options{Session: testRef, MaxSteps: 2})
				if !r.WaitingGate {
					t.Errorf("result.WaitingGate = false")
				}
				return store, r, err
			},
		},
		{
			name: "workflow evaluation error", wantStatus: StatusFailed, wantKind: KindConfig,
			wantErr: func(err error) bool { return err != nil },
			run: func(t *testing.T) (*memoryStore, Result, error) {
				store := newState("w1")
				// The shell outcome completes both actions, so their routes loop until the
				// workflow's transition guard rejects the definition.
				workflow := []byte(`{"id":"cycle","entry":"a","facts":{"go":false},"actions":{` +
					`"a":{"allowedTools":["shell"],"outcomes":[{"when":{"tool":"shell"},"set":{"go":true}}],"completeWhen":{"fact":"go","equals":true},"routes":[{"to":"b"}]},` +
					`"b":{"completeWhen":{"fact":"go","equals":true},"routes":[{"to":"a"}]},` +
					`"c":{"terminal":true}}}`)
				provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					return shellCall("t1"), nil
				}}
				store.seed(t, workflow, nil)
				r, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "w1", Options{Session: testRef, MaxSteps: 2})
				return store, r, err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, result, err := tc.run(t)
			if !tc.wantErr(err) {
				t.Fatalf("unexpected error: %v", err)
			}
			assertExit(t, store, result, tc.wantStatus, tc.wantKind)
		})
	}
}

func TestFinishIgnoresRunCancellationAndHasItsOwnDeadline(t *testing.T) {
	store := newState("f1")
	fs := &faultStore{memoryStore: store}
	ctx, cancel := context.WithCancel(context.Background())
	provider := &funcProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		cancel()
		<-ctx.Done()
		return protocol.ProviderResponse{}, ctx.Err()
	}}
	if _, err := (&Loop{Models: testModels(provider), Store: fs, Tools: fakeTools{}}).Run(ctx, "f1", Options{Session: testRef, MaxSteps: 2}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(fs.terminalCtxs) != 1 {
		t.Fatalf("terminal writes = %d, want 1", len(fs.terminalCtxs))
	}
	terminal := fs.terminalCtxs[0]
	if terminal.Err() != nil && !errors.Is(terminal.Err(), context.Canceled) {
		t.Fatalf("terminal context err = %v", terminal.Err())
	}
	deadline, ok := terminal.Deadline()
	if !ok {
		t.Fatal("the terminal write must carry its own deadline")
	}
	if until := time.Until(deadline); until > finishTimeout {
		t.Fatalf("deadline %v away, want at most %v", until, finishTimeout)
	}
	if store.state.Status != StatusInterrupted || store.cause["kind"] != KindCancelled {
		t.Fatalf("status=%q cause=%v: the cancelled run was not recorded", store.state.Status, store.cause)
	}
}

func TestFinishFailureLeavesRunningRowAndNextRunRecovers(t *testing.T) {
	store := newState("ff1")
	diskFull := errors.New("database or disk is full")
	failing := true
	fs := &faultStore{memoryStore: store, failUpdate: func(p SessionPatch) error {
		if failing && p.Status != nil && *p.Status != StatusRunning {
			return diskFull
		}
		return nil
	}}
	var events []string
	emit := func(e Event) { events = append(events, e.Type) }

	ctx, cancel := context.WithCancel(context.Background())
	blocking := &funcProvider{fn: func(ctx context.Context, _ int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		cancel()
		<-ctx.Done()
		return protocol.ProviderResponse{}, ctx.Err()
	}}
	result, err := (&Loop{Models: testModels(blocking), Store: fs, Tools: fakeTools{}, Emit: emit}).Run(ctx, "ff1", Options{Session: testRef, MaxSteps: 2})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, diskFull) {
		t.Fatalf("the error must carry the exit cause and the failed write, got %v", err)
	}
	if store.state.Status != StatusRunning || result.Status != StatusRunning {
		t.Fatalf("a failed Finish must leave the row running: row=%q result=%q", store.state.Status, result.Status)
	}
	for _, e := range events {
		if strings.HasPrefix(e, "session.") {
			t.Fatalf("terminal event %q published although Finish failed", e)
		}
	}

	failing = false
	completing := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{Content: "recovered"}}, nil
	}}
	result, err = (&Loop{Models: testModels(completing), Store: fs, Tools: fakeTools{}, Emit: emit}).Run(context.Background(), "ff1", Options{Session: testRef, MaxSteps: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertExit(t, store, result, StatusCompleted, "")
	if store.state.Final != "recovered" {
		t.Fatalf("final = %q", store.state.Final)
	}
}

// A panic's terminal event follows Finish like every other exit's (design §4.1): it is
// published once the row says failed and carries the panic's stack, and a failed Finish
// publishes no session event.
func TestPanicTerminalEventFollowsFinish(t *testing.T) {
	type published struct {
		event  Event
		status string // the row's status when the event was published
	}
	record := func(store *memoryStore, out *[]published) func(Event) {
		return func(e Event) {
			if strings.HasPrefix(e.Type, "session.") {
				store.mu.Lock()
				status := store.state.Status
				store.mu.Unlock()
				*out = append(*out, published{e, status})
			}
		}
	}
	exploding := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		panic("provider exploded")
	}}

	store := newState("pe1")
	var events []published
	if _, err := (&Loop{Models: testModels(exploding), Store: store, Tools: fakeTools{}, Emit: record(store, &events)}).Run(context.Background(), "pe1", Options{Session: testRef, MaxSteps: 2}); err == nil || !strings.Contains(err.Error(), "provider exploded") {
		t.Fatalf("err = %v", err)
	}
	if len(events) != 1 || events[0].event.Type != "session.failed" || events[0].status != StatusFailed {
		t.Fatalf("session events = %+v, want one session.failed published after the row says failed", events)
	}
	if stack, _ := events[0].event.Data["stack"].(string); !strings.Contains(stack, "exit_test.go") {
		t.Fatalf("the terminal event must carry the stack of the panic, got %q", stack)
	}

	store = newState("pe2")
	diskFull := errors.New("database or disk is full")
	fs := &faultStore{memoryStore: store, failUpdate: func(p SessionPatch) error {
		if p.Status != nil && *p.Status != StatusRunning {
			return diskFull
		}
		return nil
	}}
	events = nil
	result, err := (&Loop{Models: testModels(exploding), Store: fs, Tools: fakeTools{}, Emit: record(store, &events)}).Run(context.Background(), "pe2", Options{Session: testRef, MaxSteps: 2})
	if err == nil || !strings.Contains(err.Error(), "provider exploded") || !errors.Is(err, diskFull) {
		t.Fatalf("the error must carry the panic and the failed write, got %v", err)
	}
	if store.state.Status != StatusRunning || result.Status != StatusRunning {
		t.Fatalf("a failed Finish must leave the row running: row=%q result=%q", store.state.Status, result.Status)
	}
	if len(events) != 0 {
		t.Fatalf("session events published although Finish failed: %+v", events)
	}
}

// Only a top-level JSON object runs the tool. Every other value, and text that is not
// valid JSON, gets the same tool error and is never executed. Arguments are stored so
// that a JSON string always holds the model's raw text: text that is not valid JSON and
// text that is itself a JSON string are both kept as a JSON string holding the text, and
// other JSON uses the durable encoding without changing object order or numbers.
func TestInvalidToolArgumentsAreKeptAsStringAndAnsweredWithToolError(t *testing.T) {
	const rejected = `{"error":"invalid tool arguments: the arguments were not a JSON object; send one valid JSON object"}`
	cases := []struct {
		name, raw, stored string
		executes          bool
	}{
		{"valid object", `{"command":"x"}`, `{"command":"x"}`, true},
		{"formatted object", ` { "z": 1.20e+03, "command": "a && b > c", "a": 9007199254740993 } `, `{"z":1.20e+03,"command":"a \u0026\u0026 b \u003e c","a":9007199254740993}`, true},
		{"absent arguments", ``, `{}`, true},
		{"empty object", `{}`, `{}`, true},
		{"truncated object", `{"command":`, `"{\"command\":"`, false},
		{"plain text", `rm -rf /tmp/x`, `"rm -rf /tmp/x"`, false},
		{"JSON string", `"x"`, `"\"x\""`, false},
		{"JSON string holding an object", `"{\"command\":\"x\"}"`, `"\"{\\\"command\\\":\\\"x\\\"}\""`, false},
		{"empty JSON string (arguments missing after an unproven finish)", `""`, `"\"\""`, false},
		{"null", `null`, `null`, false},
		{"null with whitespace", ` null `, `null`, false},
		{"true", `true`, `true`, false},
		{"false", `false`, `false`, false},
		{"positive number", `42`, `42`, false},
		{"negative number", `-7`, `-7`, false},
		{"exponent number", `-1.5e3`, `-1.5e3`, false},
		{"array", `["a"]`, `["a"]`, false},
		{"array of objects", `[{"command":"x"}]`, `[{"command":"x"}]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.raw
			store := newState("a1")
			tools := &scriptTools{fn: func(_ context.Context, _ string, args map[string]any) (protocol.ToolResult, error) {
				if args == nil {
					t.Error("the tool received nil arguments")
				}
				return protocol.ToolResult{OK: true, Content: `{"ran":true}`}, nil
			}}
			provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
						{ID: "bad", Name: "bash", Arguments: json.RawMessage(raw)},
					}}}, nil
				}
				return protocol.ProviderResponse{Message: protocol.Message{Content: "fixed it"}}, nil
			}}
			result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "a1", Options{Session: testRef, MaxSteps: 3})
			if err != nil {
				t.Fatal(err)
			}
			assertExit(t, store, result, StatusCompleted, "")
			want, wantContent := 0, rejected
			if tc.executes {
				want, wantContent = 1, `{"ran":true}`
			}
			if tools.executed != want {
				t.Fatalf("executed %d times, want %d", tools.executed, want)
			}
			// goal, assistant call, tool result, final answer
			if len(store.messages) != 4 {
				t.Fatalf("messages = %+v", store.messages)
			}
			if stored := string(store.messages[1].ToolCalls[0].Arguments); stored != tc.stored {
				t.Fatalf("stored arguments = %s, want %s", stored, tc.stored)
			}
			answer := store.messages[2]
			if answer.Role != "tool" || answer.ToolCallID != "bad" || answer.Content != wantContent {
				t.Fatalf("tool answer = %+v, want content %s", answer, wantContent)
			}
		})
	}
}

// A reply cut at the output limit that still holds tool calls is not an exit (output_limit applies only
// without a call): calls before the last were finished before the cut and run; the last call is the one
// being written when the limit cut the reply and is answered with a tool error, whatever its arguments
// (servers that parse the model's own call format close the JSON object themselves), and the run
// continues. When MaxToolCallsPerStep drops the tail, every call kept was finished and runs. Under a
// stop finish the last call runs, an argumentless one too.
func TestOutputLimitReplyWithToolCallsRunsOnlyFinishedCalls(t *testing.T) {
	cases := []struct {
		name, finish, lastArgs string
		maxCalls               int
		wantRan                []string
	}{
		{"arguments cut", protocol.FinishLength, `{"command":"rm -rf /tmp/x && ec`, 0, []string{"ls"}},
		{"cut before the first argument", protocol.FinishLength, `{}`, 0, []string{"ls"}},
		{"whole object closed by the server", protocol.FinishLength, `{"command":"rm -rf /tmp/bu"}`, 0, []string{"ls"}},
		{"cut call deferred by the step limit", protocol.FinishLength, `{"command":"pwd"}`, 2, []string{"ls", "pwd"}},
		{"no arguments under stop", "stop", `{}`, 0, []string{"ls", ""}},
		{"whole object under stop", "stop", `{"command":"pwd"}`, 0, []string{"ls", "pwd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newState("lt")
			var ran []string
			tools := &scriptTools{fn: func(_ context.Context, _ string, args map[string]any) (protocol.ToolResult, error) {
				command, _ := args["command"].(string)
				ran = append(ran, command)
				return protocol.ToolResult{OK: true, Content: `{"ran":true}`}, nil
			}}
			provider := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					calls := []protocol.ToolCall{call("whole", "bash", `{"command":"ls"}`), call("last", "bash", tc.lastArgs)}
					if tc.maxCalls > 0 {
						calls = append(calls, call("tail", "bash", `{"command":"rm -rf /tmp/t`))
					}
					return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: calls}, FinishReason: tc.finish}, nil
				}
				return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
			}}
			opts := Options{Session: testRef, MaxSteps: 3, MaxToolCallsPerStep: tc.maxCalls}
			result, err := (&Loop{Models: testModels(provider), Store: store, Tools: tools}).Run(context.Background(), "lt", opts)
			if err != nil {
				t.Fatal(err)
			}
			assertExit(t, store, result, StatusCompleted, "")
			if strings.Join(ran, "|") != strings.Join(tc.wantRan, "|") {
				t.Fatalf("ran %q, want %q", ran, tc.wantRan)
			}
			// goal, assistant calls, two tool answers, final answer
			refused := strings.Contains(store.messages[3].Content, "reached the output token limit while this call was being written")
			if len(store.messages) != 5 || store.messages[3].ToolCallID != "last" || refused != (len(tc.wantRan) == 1) {
				t.Fatalf("messages = %+v", store.messages)
			}
		})
	}
}

// A reply without a tool call cut at the output limit ends the run output_limit only where it would have
// completed it: a completion-gate correction (here an open work unit) still applies and the run goes on,
// as it did before output_limit existed.
func TestOutputLimitReplyKeepsTheCompletionGateCorrection(t *testing.T) {
	store := newState("lg")
	store.seed(t, nil, []byte(`{"workUnits":[{"id":"fix","goal":"fix the bug"}]}`))
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{Message: protocol.Message{Content: "I think the fix is"}, FinishReason: protocol.FinishLength}, nil
	}}
	result, _ := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "lg", Options{Session: testRef, MaxSteps: 2})
	if result.Status != StatusInterrupted || store.cause["kind"] != KindMaxSteps {
		t.Fatalf("result = %+v cause %v, want interrupted/max_steps after corrections", result, store.cause)
	}
	blocked := 0
	for _, m := range store.messages {
		if m.Origin == protocol.OriginCompletionBlocked && strings.Contains(m.Content, "fix") {
			blocked++
		}
	}
	if provider.n != 2 || blocked != 2 {
		t.Fatalf("requests %d, correction rows %d; want 2 and 2", provider.n, blocked)
	}
}

// Run never starts a session: Start's transaction does. A session that is not
// running is refused without a single write, so Run cannot overwrite a status it
// does not own.
func TestRunRefusesASessionThatStartDidNotSetRunning(t *testing.T) {
	store := newState("n1")
	store.state.Status = "completed"
	store.state.Final = "kept"
	provider := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		t.Fatal("the provider was called")
		return protocol.ProviderResponse{}, nil
	}}
	if _, err := (&Loop{Models: testModels(provider), Store: store, Tools: fakeTools{}}).Run(context.Background(), "n1", Options{Session: testRef, MaxSteps: 2}); err == nil {
		t.Fatal("Run accepted a session that is not running")
	}
	if store.state.Status != "completed" || store.state.Final != "kept" || len(store.messages) != 1 || len(store.reasons) != 0 {
		t.Fatalf("Run wrote to a session it does not own: %+v", store.state)
	}
}
