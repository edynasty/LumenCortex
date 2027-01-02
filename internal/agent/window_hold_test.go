package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// measuredStepTokens are 40 quantiles of what one step added to the next request in 182 steps of the W13
// benchmark runs.
var measuredStepTokens = []int{270, 395, 606, 724, 835, 934, 1070, 1264, 1330, 1401, 1446, 1534, 1745, 1892, 1969, 2179,
	2253, 2382, 2440, 2547, 2640, 2729, 2959, 3207, 3386, 3602, 3939, 4170, 4298, 4648, 5072, 5476, 5717, 6215, 7438, 8467,
	10045, 10543, 15289, 26459}

// sizedTools answers the n-th read with sizes[n%len] tokens.
type sizedTools struct {
	sizes []int
	n     int
}

func (s *sizedTools) Specs([]string) []protocol.ToolSpec {
	return []protocol.ToolSpec{{Name: "read_file", Description: "read"}}
}

func (s *sizedTools) Execute(context.Context, string, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	n := s.sizes[s.n%len(s.sizes)]
	s.n++
	return protocol.ToolResult{OK: true, Content: strings.Repeat("abc", n)}, nil
}

// reads returns a provider that asks for one read per request and answers after steps of them.
func reads(steps int, seen func(protocol.ProviderRequest) error) *funcProvider {
	asked := 0
	return &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if err := seen(req); err != nil {
			return protocol.ProviderResponse{}, err
		}
		if asked++; asked > steps {
			return answerOf("done"), nil
		}
		return toolStep(call(fmt.Sprint("r", asked), "read_file", fmt.Sprintf(`{"path":"f%d"}`, asked))), nil
	}}
}

// droppedInputs returns the inputs of the window.dropped decision of a step, false when it has none.
func droppedInputs(t *testing.T, step stepRecord) (in windowDroppedInputs, out windowDroppedOutput, ok bool) {
	t.Helper()
	for _, d := range step.Decisions {
		if d.Rule != RuleWindowDropped {
			continue
		}
		if ok {
			t.Fatalf("step %d logs two windows", step.Step)
		}
		if err := errors.Join(json.Unmarshal(d.Inputs, &in), json.Unmarshal(d.Output, &out)); err != nil {
			t.Fatal(err)
		}
		ok = true
	}
	return in, out, ok
}

type holdSQLiteStore struct {
	realSQLiteAgentStore
	windowHoldStore
	contextMarkStore
	owner session.RunOwner
}

func (s holdSQLiteStore) AppendAnswered(ctx context.Context, _, request string, m protocol.Message, display string, usage *protocol.Usage) (int64, error) {
	return s.s.AppendAnsweredForRun(ctx, s.owner, request, m, display, usage)
}

func startHoldRun(t *testing.T, db *session.Store, id, runID, input string, records *[]json.RawMessage) holdSQLiteStore {
	t.Helper()
	row, _, err := db.BeginRun(t.Context(), id, session.RunStart{RunID: runID, Input: &protocol.Message{Role: "user", Content: input}})
	if err != nil {
		t.Fatal(err)
	}
	return holdSQLiteStore{realSQLiteAgentStore: realSQLiteAgentStore{s: db, steps: records}, windowHoldStore: db, contextMarkStore: db,
		owner: session.RunOwner{SessionID: id, RunID: runID, Epoch: row.RunEpoch}}
}

// The second request crosses the watermark only because the read carries an
// Echo. Removing it on reopen makes all history fit again, including row zero.
func TestAnsweredWindowHoldReopens(t *testing.T) {
	for _, method := range []string{"summary", "trim"} {
		t.Run(method, func(t *testing.T) {
			const id, display, echo = "hold", "display-only-marker", "private-echo-marker"
			ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state")
			db, err := session.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := db.Create(ctx, session.Session{ID: id, Status: "created", Goal: "g"}); err != nil {
				t.Fatal(err)
			}
			for range 19 {
				for _, msg := range []protocol.Message{{Role: "user", Content: "early-marker " + strings.Repeat("ab ", 420)}, {Role: "assistant", Content: "ack"}} {
					if _, err := db.AppendMessage(ctx, id, msg.Role, msg); err != nil {
						t.Fatal(err)
					}
				}
			}
			var records []json.RawMessage
			store := startHoldRun(t, db, id, "live", "read", &records)
			calls := 0
			opts := Options{Session: testRef, SystemPrompt: "stable", RunID: store.owner.RunID, Interactive: true, PersistThoughts: true,
				Compaction: config.Compaction{ThresholdPercent: 70, KeepRecentTokens: 900, MethodOrder: []string{"trim"}}}
			if method == "summary" {
				opts.Compaction.MethodOrder = []string{"summary", "trim"}
				opts.Summarize = func(_ context.Context, first, last int64, text, _ string) (string, error) {
					calls++
					if first != 0 || last != 38 || !strings.Contains(text, "early-marker") || strings.Contains(text, display) || strings.Contains(text, echo) {
						t.Errorf("summary source %d..%d", first, last)
					}
					return "", errors.New("summary unavailable")
				}
			}
			p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					req.OnDelta(protocol.StreamDelta{Thought: display})
					answer := toolStep(call("read", "read_file", `{"path":"f"}`))
					answer.Echo = protocol.NewEcho("fixture", []byte(echo), 5600)
					return answer, nil
				}
				wire, _ := json.Marshal(req.Messages)
				if strings.Contains(string(wire), display) || strings.Contains(string(wire), echo) || strings.Contains(string(wire), "early-marker") || !slices.ContainsFunc(req.Messages, func(m protocol.Message) bool { return m.ToolCallID == "read" }) {
					t.Errorf("request %d lost the read, restored old history, or leaked private data", n)
				}
				if n == 2 && !slices.ContainsFunc(req.Echo, func(e protocol.Echo) bool { return e.Tokens() == 5600 }) || n == 3 && len(req.Echo) != 0 {
					t.Errorf("request %d has wrong Echo", n)
				}
				return answerOf("accepted"), nil
			}}
			m := testModel(testRef, p)
			m.Context, m.Output, m.RouteDigest = 24000, 1000, digestOf([]byte("route"))
			loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: &sizedTools{sizes: []int{450}}}
			if res, err := loop.Run(ctx, id, opts); err != nil || res.Status != StatusCompleted || len(records) != 2 || (calls == 1) != (method == "summary") {
				t.Fatalf("live: %s %v, summaries=%d", res.Status, err, calls)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := session.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			db = reopened
			store = startHoldRun(t, db, id, "cold", "continue", &records)
			opts.RunID = store.owner.RunID
			loop.Store = store
			state, err := store.TaskState(ctx, id)
			if err != nil || state.WindowStartSeq != 0 || state.Handoff != nil || state.ShakeBeforeSeq != 0 {
				t.Fatalf("trim became durable: %v", err)
			}
			if got, err := db.DisplayThoughts(ctx, id, 39, 39); err != nil || got[39] != display {
				t.Fatalf("missing display-only fixture: %v", err)
			}
			var step stepRecord
			if err := json.Unmarshal(records[1], &step); err != nil || step.Window.FirstSeq != 39 {
				t.Fatalf("live cut: %+v %v", step.Window, err)
			}
			budget := window.Budget{Context: m.Context, Output: m.Output, Margin: GuardTokens(m.Context, m.ProviderPkg, 1)}
			prefix := MaintenancePrefix{Tokens: step.ContextBudget.System + step.ContextBudget.Tools, Mode: step.Projection.Mode, RouteDigest: m.RouteDigest}
			for _, tc := range []struct {
				name string
				want int64
			}{{"same", 39}, {"route", 0}, {"working", 0}, {"physical", 0}, {"compacted", 2}, {"shake", 0}} {
				b, pr, ts := budget, prefix, state
				switch tc.name {
				case "route":
					pr.RouteDigest = digestOf([]byte("other"))
				case "working":
					ts.WorkingTokens = m.Context
				case "physical":
					b.Context *= 2
				case "compacted":
					ts.WindowStartSeq = 2
				case "shake":
					ts.ShakeBeforeSeq = 2
				}
				plan, err := PlanMaintenance(ctx, store, id, &ts, "g", b, window.Calibration{}, pr, 39, opts, "estimate", "")
				if err != nil || plan.FirstSeq != tc.want {
					t.Fatalf("%s estimate: %+v %v", tc.name, plan, err)
				}
			}
			if res, err := loop.Run(ctx, id, opts); err != nil || res.Status != StatusCompleted || len(records) != 3 || p.n != 3 {
				t.Fatalf("cold: %s %v", res.Status, err)
			}
			var cold stepRecord
			if err := json.Unmarshal(records[2], &cold); err != nil || cold.Window.FirstSeq != 39 || cold.Window.Tokens >= step.Window.Tokens {
				t.Fatalf("cold lost hold or priced Echo: %+v %v", cold.Window, err)
			}
			for _, raw := range records {
				if strings.Contains(string(raw), display) || strings.Contains(string(raw), echo) {
					t.Fatal("step persisted private data")
				}
			}
			assertAllStepsVerify(t, records)

			// A different route or system must price row zero again. Stop after
			// acceptance, before the step write: the old hold cannot be revived.
			store = startHoldRun(t, db, id, "changed", "again", &records)
			opts.RunID = store.owner.RunID
			if method == "summary" {
				m.RouteDigest = digestOf([]byte("other"))
			} else {
				opts.SystemPrompt = "changed"
			}
			other := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("after change")}}
			m.Client = other
			loop.Models[testRef], loop.Store = m, store
			loop.DebugBoundary = func(_ context.Context, b DebugBoundary) error {
				if b.Event == "AfterModelCall" {
					return errors.New("interrupted before step receipt")
				}
				return nil
			}
			if _, err := loop.Run(ctx, id, opts); err == nil || len(other.seen) != 1 || !slices.ContainsFunc(other.seen[0].Messages, func(m protocol.Message) bool { return strings.Contains(m.Content, "early-marker") }) {
				t.Fatalf("changed base reused hold or failed to answer: %v", err)
			}
			if h, err := db.LatestWindowHold(ctx, id); err != nil || h.Route != "" {
				t.Fatalf("resurrected skipped hold: %d %v", h.FirstSeq, err)
			}
		})
	}
}

type steerHoldStore struct{ holdSQLiteStore }

func (s steerHoldStore) PendingSteers(ctx context.Context, id string, limit int) ([]session.SteerMessage, error) {
	return s.s.PendingSteerMessages(ctx, id, limit)
}
func (s steerHoldStore) PersistSteer(ctx context.Context, m session.SteerMessage) (int64, error) {
	return s.s.PersistSteer(ctx, s.owner, m)
}
func (s steerHoldStore) ReadSteerFloor(ctx context.Context, id string, start int64, retired func(int64, protocol.Message) error) (int64, error) {
	return s.s.ReadSteerFloor(ctx, id, start, retired)
}

func TestReopenedWindowYieldsToUnreadSteer(t *testing.T) {
	const id = "hold-steer"
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "state")
	db, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Create(ctx, session.Session{ID: id, Status: "created", Goal: "g"}); err != nil {
		t.Fatal(err)
	}
	// Reproduce a legacy client that left an already applied steer outside
	// its answered suffix. Only the reopened store exposes the 0038 reader.
	store := startHoldRun(t, db, id, "legacy", "first", nil)
	steer, err := db.QueueSteerMessage(ctx, id, "legacy", "readonly", "read only")
	if err != nil {
		t.Fatal(err)
	}
	seq, err := db.PersistSteer(ctx, store.owner, steer)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []protocol.Message{{Role: "assistant", Content: "ok"}, {Role: "user", Content: strings.Repeat("ab ", 8500)}, {Role: "assistant", Content: "last"}, {Role: "user", Content: "continue"}} {
		if _, err := db.AppendMessage(ctx, id, msg.Role, msg); err != nil {
			t.Fatal(err)
		}
	}
	p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("legacy"), answerOf("seen")}}
	m := testModel(testRef, p)
	m.Context, m.Output, m.RouteDigest = 24000, 1000, digestOf([]byte("route"))
	loop := Loop{Store: store, Models: map[config.ModelRef]Model{testRef: m}, Tools: fakeTools{}}
	opts := Options{Session: testRef, Interactive: true, RunID: "legacy", Compaction: config.Compaction{ThresholdPercent: 35, KeepRecentTokens: 1, MethodOrder: []string{"trim"}}}
	if _, err := loop.Run(ctx, id, opts); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db = reopened
	cold := steerHoldStore{startHoldRun(t, db, id, "cold", "continue", nil)}
	h, err := db.LatestWindowHold(ctx, id)
	if err != nil || h.FirstSeq <= seq {
		t.Fatalf("legacy window did not skip steer: %+v %v", h, err)
	}
	if floor, err := db.FirstUnobservedSteer(ctx, id); err != nil || floor != seq {
		t.Fatalf("unread %d: %v", floor, err)
	}
	opts.RunID = "cold"
	loop.Store = cold
	state, err := cold.TaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	budget := window.Budget{Context: m.Context, Output: m.Output, Margin: GuardTokens(m.Context, m.ProviderPkg, 0)}
	prefix := MaintenancePrefix{Mode: ProjectionMode(h.Mode), RouteDigest: m.RouteDigest}
	plan, err := PlanMaintenance(ctx, cold, id, &state, "g", budget, window.Calibration{}, prefix, h.FirstSeq, opts, "estimate", "")
	if err != nil || plan.FirstSeq != seq {
		t.Fatalf("preview ignored unread steer: %+v %v", plan, err)
	}
	if floor, err := db.FirstUnobservedSteer(ctx, id); err != nil || floor != seq {
		t.Fatal("preview acknowledged steer")
	}
	if _, err := loop.Run(ctx, id, opts); err != nil || len(p.seen) != 2 || !slices.ContainsFunc(p.seen[1].Messages, func(m protocol.Message) bool {
		return m.Origin == protocol.OriginSteer && strings.Contains(m.Content, "read only")
	}) {
		t.Fatalf("steer lost on reopen: %v", err)
	}
	if floor, err := db.FirstUnobservedSteer(ctx, id); err != nil || floor != -1 {
		t.Fatalf("accepted answer did not acknowledge steer: %d %v", floor, err)
	}
	// Even if the physical floor has the same numeric value, reset opens a
	// new context-mark epoch. Do not restore the previous step's soft cut.
	h, err = db.LatestWindowHold(ctx, id)
	if err != nil || h.FirstSeq != seq {
		t.Fatalf("answer did not replace the held start: %d %v", h.FirstSeq, err)
	}
	state, err = cold.TaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cold.PutTaskState(ctx, id, TaskStateChange{Reason: taskstate.ReasonContextReset, Next: state}); err != nil {
		t.Fatal(err)
	}
	opts.Compaction = config.Compaction{}
	plan, err = PlanMaintenance(ctx, cold, id, &state, "g", budget, window.Calibration{}, prefix, h.FirstSeq, opts, "estimate", "")
	if err != nil || plan.FirstSeq != state.WindowStartSeq {
		t.Fatalf("reset failed to invalidate hold: %+v %v", plan, err)
	}
}

// On a full window the largest suffix loses its oldest group on nearly every step, and with it the cached
// prefix of the whole history. The loop moves the start seldom, and every request between two moves
// continues the one before it byte for byte.
func TestLongRunMovesItsWindowSeldom(t *testing.T) {
	const sid, steps = "s-hold", 160
	ctx := context.Background()
	raw, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := raw.Create(ctx, session.Session{ID: sid, Goal: "a long run", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := raw.BeginRun(ctx, sid, session.RunStart{RunID: "run-hold", Input: &protocol.Message{Role: "user", Content: "go"}}); err != nil {
		t.Fatal(err)
	}

	tools := &sizedTools{}
	rng := rand.New(rand.NewPCG(13, 13))
	for len(tools.sizes) < steps {
		sizes := slices.Clone(measuredStepTokens)
		rng.Shuffle(len(sizes), func(i, j int) { sizes[i], sizes[j] = sizes[j], sizes[i] })
		tools.sizes = append(tools.sizes, sizes...)
	}
	var requests []protocol.ProviderRequest
	provider := reads(steps, func(req protocol.ProviderRequest) error { requests = append(requests, req); return nil })
	model := testModel(testRef, provider)
	model.Context, model.Output = 128000, 8000
	var rawSteps []json.RawMessage
	var admitted []string
	store := fiAdmissionStore{realSQLiteAgentStore: realSQLiteAgentStore{s: raw, steps: &rawSteps},
		before: func(a session.RequestAdmission) { admitted = append(admitted, a.RequestID) }}
	loop := Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: noNotices{store}, Tools: tools}
	if res, err := loop.Run(ctx, sid, Options{Session: testRef, RunID: "run-hold", MaxSteps: steps + 2}); err != nil || res.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", res.Status, err)
	}
	assertAllStepsVerify(t, rawSteps)
	if len(requests) != steps+1 || len(rawSteps) != len(requests) || len(admitted) != len(requests) {
		t.Fatalf("requests=%d steps=%d admitted=%d", len(requests), len(rawSteps), len(admitted))
	}

	moves, reused, sent := 0, 0, 0
	greedyMoves, greedyDropped, greedyReused, greedySent, greedyLast := 0, 0, 0, 0, 0
	prev := stepRecord{Window: &windowSummary{}}
	for i, req := range requests {
		var step stepRecord
		if err := json.Unmarshal(rawSteps[i], &step); err != nil {
			t.Fatal(err)
		}
		in, out, dropped := droppedInputs(t, step)
		greedy, greedyTokens := 0, step.Window.Tokens // what the largest suffix of the same history leaves out and holds
		if dropped {
			available := in.Budget.Context - in.Budget.Output - in.Budget.Margin - in.Fixed
			included := window.Select(in.Costs, available)
			greedy, greedyTokens = in.Groups-included, in.Fixed
			for _, cost := range in.Costs[:included] {
				greedyTokens += cost
			}
			if step.Window.FirstSeq != prev.Window.FirstSeq {
				held := 0
				for _, cost := range in.Costs[:out.Included] {
					held += cost
				}
				if in.Held != nil && held > available/2 && out.Included > in.Held.Floor {
					t.Errorf("step %d: a cut kept %d of %d tokens", i, held, available)
				}
			}
		}
		if greedy != greedyDropped {
			greedyMoves, greedyDropped = greedyMoves+1, greedy
		} else {
			greedyReused += greedyLast
		}
		greedySent, greedyLast = greedySent+greedyTokens, greedyTokens
		sent += step.Window.Tokens
		env, err := raw.Request(ctx, admitted[i])
		if err != nil {
			t.Fatal(err)
		}
		moved := slices.Contains(env.Prefix.Reasons, session.PrefixReasonWindowStart)
		if moved != (step.Window.FirstSeq != prev.Window.FirstSeq) || step.Window.FirstSeq < prev.Window.FirstSeq {
			t.Fatalf("step %d: window starts at %d after %d, reasons %v", i, step.Window.FirstSeq, prev.Window.FirstSeq, env.Prefix.Reasons)
		}
		if moved {
			moves++
		} else if i > 0 {
			before := requests[i-1].Messages
			if len(req.Messages) <= len(before) || !reflect.DeepEqual(before, req.Messages[:len(before)]) {
				t.Fatalf("step %d does not continue the request before it", i)
			}
			reused += prev.Window.Tokens
		}
		prev = step
	}
	hit, greedyHit := float64(reused)/float64(sent), float64(greedyReused)/float64(greedySent)
	t.Logf("window start moves: %d, largest suffix %d; sent tokens that continue the request before: %.1f%%, largest suffix %.1f%%; not continued per request: %d, largest suffix %d",
		moves, greedyMoves, 100*hit, 100*greedyHit, (sent-reused)/len(requests), (greedySent-greedyReused)/len(requests))
	if greedyMoves < 60 || moves < 3 || moves*5 > greedyMoves || hit < 0.85 || greedyHit > 0.7 {
		t.Fatalf("window moved %d times, the largest suffix %d times", moves, greedyMoves)
	}
}

// noNotices hides the notice reader of a store.
type noNotices struct{ Store }

// compactCounter records the groups each request left out as the hook saw them.
type compactCounter struct {
	noticeCompactHook
	dropped []int
	after   []int
}

func (h *compactCounter) Run(_ context.Context, req verify.Request) (verify.Result, error) {
	if n, ok := req.Detail["droppedGroups"].(int); ok {
		switch req.Event {
		case verify.EventBeforeCompact:
			h.dropped = append(h.dropped, n)
		case verify.EventAfterCompact:
			h.after = append(h.after, n)
		}
	}
	return verify.Result{Decision: verify.DecisionContinue}, nil
}

// advancingStore refuses the first admission of every window that starts at a new row: a notice arrived.
type advancingStore struct {
	*memoryStore
	first   int64
	notices int64
	pending []session.RuntimeRow
}

func (s *advancingStore) AppendTaskNotices(context.Context, string) ([]session.RuntimeRow, session.NoticeBasis, error) {
	rows := s.pending
	s.pending = nil
	return rows, session.NoticeBasis{Epoch: 1, TerminalID: fmt.Sprintf("%032x", s.notices)}, nil
}

func (s *advancingStore) AdmitRequest(ctx context.Context, a session.RequestAdmission) (session.RequestEnvelope, error) {
	if *a.FirstSeq == s.first {
		return s.memoryStore.AdmitRequest(ctx, a)
	}
	s.first = *a.FirstSeq
	was := fmt.Sprintf("%032x", s.notices)
	s.notices++
	m := protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "[runtime] job ended"}
	seq, _, err := s.AppendMessage(ctx, a.SessionID, m, nil)
	if err != nil {
		return session.RequestEnvelope{}, err
	}
	s.pending = append(s.pending, session.RuntimeRow{Seq: seq, Message: m})
	return session.RequestEnvelope{}, &session.TerminalNoticeAdvanceError{PrevTerminalID: was, PrevSeq: s.notices - 1, CurrTerminalID: fmt.Sprintf("%032x", s.notices), CurrSeq: s.notices}
}

// The hook, the decision, the step record, the envelope and the request count one window from the same
// rows, also after the run dropped rows from memory and after a notice made it project the window again.
func TestWindowIsCountedInOneCoordinateSystem(t *testing.T) {
	const steps = 60
	hook := &compactCounter{}
	hooks, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := hooks.Register(hook); err != nil {
		t.Fatal(err)
	}
	store := &advancingStore{memoryStore: newState("coords")}
	var requests []protocol.ProviderRequest
	provider := reads(steps, func(req protocol.ProviderRequest) error { requests = append(requests, req); return nil })
	model := testModel(testRef, provider)
	model.Context, model.Output = 16000, 1000
	tools := &sizedTools{sizes: []int{300, 900, 500, 1400, 200, 700}}
	loop := Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: tools, Hooks: hooks}
	if res, err := loop.Run(context.Background(), "coords", Options{Session: testRef, RunID: "run", MaxSteps: steps + 2}); err != nil || res.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", res.Status, err)
	}
	var transcript []window.Entry
	for seq, m := range store.messages {
		transcript = append(transcript, window.Entry{Seq: int64(seq), Msg: m})
	}
	envs, records := store.envelopes(), replayAll(t, store.memoryStore)
	if len(envs) != len(requests) || len(records) != len(requests) {
		t.Fatalf("requests=%d envelopes=%d steps=%d", len(requests), len(envs), len(records))
	}
	moves, fired := 0, 0
	first := int64(0)
	for i, step := range records {
		at := *envs[i].FirstSeq
		older, err := window.Groups(transcript[:at])
		if err != nil {
			t.Fatalf("step %d starts inside a group: %v", i, err)
		}
		_, out, dropped := droppedInputs(t, step)
		if step.Window.FirstSeq != at || step.Window.Dropped != len(older) || out.Dropped != len(older) || dropped != (at > 0) {
			t.Fatalf("step %d: envelope starts at %d behind %d groups; step %+v decision %+v", i, at, len(older), step.Window, out)
		}
		rows := requests[i].Messages[len(requests[i].Messages)-int(*envs[i].LastSeq-at)-1:]
		if want := transcript[at].Msg.Content; rows[0].Content != want || rows[0].Role != transcript[at].Msg.Role {
			t.Fatalf("step %d: first row %+v", i, rows[0])
		}
		if dropped {
			// A window projected again after an admission failed is announced once, by its first count.
			if fired >= len(hook.dropped) || hook.dropped[fired] != len(older) && at == first {
				t.Fatalf("step %d: hook counts %v, want %d at %d", i, hook.dropped, len(older), fired)
			}
			fired++
		}
		if at < first {
			t.Fatalf("step %d: window went back from %d to %d", i, first, at)
		}
		if at != first {
			moves, first = moves+1, at
		}
	}
	if fired != len(hook.dropped) || moves < 3 || moves > steps/4 || store.notices < int64(moves) {
		t.Fatalf("hooks=%d want %d, moves=%d notices=%d", len(hook.dropped), fired, moves, store.notices)
	}
}

// A request that failed did not move the start: the next one cuts from the last answered window again, and
// the model that answered instead keeps its whole history.
func TestFailedRequestMovesNoWindow(t *testing.T) {
	const small, large = config.ModelRef("test/small"), config.ModelRef("test/large")
	const steps = 40
	events := &eventLog{}
	answered := map[config.ModelRef]int64{}
	var refused []int64
	sentFirst := func(ref config.ModelRef) int64 {
		sent := events.of("llm.request")
		last := sent[len(sent)-1]
		if last["modelRef"] != ref {
			t.Fatalf("%s answers a request for %v", ref, last["modelRef"])
		}
		return last["windowFirstSeq"].(int64)
	}
	asked := 0
	next := func(ref config.ModelRef) (protocol.ProviderResponse, error) {
		answered[ref] = sentFirst(ref)
		if asked++; asked > steps {
			return answerOf("done"), nil
		}
		return toolStep(call(fmt.Sprint("r", asked), "read_file", fmt.Sprintf(`{"path":"f%d"}`, asked))), nil
	}
	retried := 0
	ps := &funcProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		first := sentFirst(small)
		if n := len(refused); n > 0 {
			// Every step is one group of equal size, so the same cut one step later starts one step later.
			if first <= refused[n-1] {
				t.Errorf("the window of a refused request was kept: %d after %d", first, refused[n-1])
			}
			retried++
			refused = nil
			return next(small)
		}
		if first != answered[small] {
			refused = append(refused, first)
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Reason: protocol.ReasonOverloaded, Err: errors.New("HTTP 503")}
		}
		return next(small)
	}}
	pl := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if first := sentFirst(large); first != 0 {
			t.Errorf("the large model starts at %d", first)
		}
		// A serving backup is now sticky. Make it unavailable on its next
		// request to force the same retry of the refused smaller window.
		if n%2 == 0 {
			return protocol.ProviderResponse{}, unavailable(protocol.ReasonServerError, 503, 0)
		}
		return next(large)
	}}
	ms, ml := testModel(small, ps), testModel(large, pl)
	ms.Context, ms.Output = 12000, 1000
	ml.Context, ml.Output = 128000, 8000
	now := time.Now()
	health := NewHealth(func() time.Time { now = now.Add(time.Hour); return now }) // no model stays cooling
	loop := Loop{Models: map[config.ModelRef]Model{small: ms, large: ml}, Store: newState("fail"), Tools: &sizedTools{sizes: []int{800}}, Health: health, Emit: events.emit}
	res, err := loop.Run(context.Background(), "fail", Options{Session: small, Failover: []config.ModelRef{large}, MaxSteps: steps + 2})
	if err != nil || res.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", res.Status, err)
	}
	if retried < 2 {
		t.Fatalf("only %d refused cuts were tried again", retried)
	}
}

// Once a switch commits OriginTurn, a same-step retry must not send it without the tool result
// that the preview protected. Only actual requests should announce their dropped groups.
func TestHeldTurnProgressSurvivesCapacityRetry(t *testing.T) {
	const small, large = config.ModelRef("test/small"), config.ModelRef("test/large")
	store := newState("turn-retry")
	for _, n := range []int{50000, 9000} {
		store.messages = append(store.messages, protocol.Message{Role: "user", Content: strings.Repeat("abc", n)})
	}
	hook := &compactCounter{}
	hooks, err := verify.NewRegistry(verify.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := hooks.Register(hook); err != nil {
		t.Fatal(err)
	}
	primary := &funcProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			res := toolStep(call("read", "read_file", `{}`))
			res.Echo = protocol.NewEcho("k", []byte("E"), 4000).BoundToPrefix()
			return res, nil
		}
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("unavailable")}
	}}
	switched := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		rows := req.Messages
		if len(req.Echo) > 0 || rows[len(rows)-1].Origin != protocol.OriginTurn || rows[len(rows)-2].ToolCallID != "read" {
			t.Errorf("switch attempt %d lost the pre-turn group or leaked an echo: roles=%s/%s echo=%d", n, rows[len(rows)-2].Role, rows[len(rows)-1].Role, len(req.Echo))
		}
		if n == 1 {
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("capacity")}
		}
		return answerOf("done"), nil
	}}
	models := map[config.ModelRef]Model{testRef: testModel(testRef, primary), small: testModel(small, switched), large: testModel(large, switched)}
	for ref, size := range map[config.ModelRef]int{testRef: 32000, small: 12000, large: 48000} {
		m := models[ref]
		m.Context, m.Output = size, 1000
		models[ref] = m
	}
	loop := Loop{Models: models, Store: store, Tools: &sizedTools{sizes: []int{4700}}, Hooks: hooks}
	res, err := loop.Run(t.Context(), "turn-retry", Options{Session: testRef, Failover: []config.ModelRef{small, large}, MaxSteps: 3})
	if err != nil || res.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", res.Status, err)
	}
	steps := replayAll(t, store)
	want := []int{2, 2, 3, 2}
	if !slices.Equal(hook.dropped, want) || !slices.Equal(hook.after, want) || steps[1].Window.Dropped != 2 || !hasRule(steps[1].Decisions, RuleFailoverPrefix+"capacity") {
		t.Fatalf("before=%v after=%v want %v; answered window=%+v", hook.dropped, hook.after, want, steps[1].Window)
	}
}

func TestHeldTurnProgressEndsAtAnswer(t *testing.T) {
	for _, reject := range []bool{true, false} {
		t.Run(fmt.Sprintf("reject=%v", reject), func(t *testing.T) {
			store := newState("one-model")
			store.messages = append(store.messages,
				protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("old", "read_file", `{}`)}},
				protocol.Message{Role: "tool", ToolCallID: "old", Name: "read_file", Content: strings.Repeat("abc", 4700)})
			p := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				rows := req.Messages
				if n == 1 {
					if rows[len(rows)-1].Origin != protocol.OriginTurn || rows[len(rows)-2].ToolCallID != "old" {
						t.Fatal("first request lacks the previous tool group and turn")
					}
					if reject {
						return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("capacity")}
					}
					return toolStep(call("next", "read_file", `{}`)), nil
				}
				if reject || rows[len(rows)-1].ToolCallID != "next" || slices.ContainsFunc(rows, func(m protocol.Message) bool { return m.ToolCallID == "old" }) {
					t.Errorf("second request sent after rejection or failed to roll: reject=%v last=%s", reject, rows[len(rows)-1].Role)
				}
				return answerOf("done"), nil
			}}
			m := testModel(testRef, p)
			m.Context, m.Output = 12000, 1000
			loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: &sizedTools{sizes: []int{4700}}}
			res, err := loop.Run(t.Context(), "one-model", Options{Session: testRef, MaxSteps: 3})
			if reject {
				if !errors.Is(err, window.ErrOverflow) || res.Status != StatusFailed || store.cause["kind"] != KindProviderCapacity || len(store.requests) != 1 {
					t.Fatalf("status=%s err=%v requests=%d", res.Status, err, len(store.requests))
				}
			} else if err != nil || res.Status != StatusCompleted || len(store.requests) != 2 {
				t.Fatalf("status=%s err=%v requests=%d", res.Status, err, len(store.requests))
			}
		})
	}
}

// The window keeps its start through withheld rows and a capacity rejection; the smaller budget of the
// retry cuts it once and holds from there.
func TestWithheldRowsAndCapacityRetryKeepTheStart(t *testing.T) {
	const secret, steps = "hidden-token", 60
	store := newState("held")
	for i := range 20 {
		id := fmt.Sprint("old", i)
		store.messages = append(store.messages,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}},
			protocol.Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: strings.Repeat(secret, 100)})
	}
	store.messages = append(store.messages, protocol.Message{Role: "assistant", Content: "answered"}, protocol.Message{Role: "user", Content: "go on"})
	var withheld []int64
	for seq := int64(2); seq <= 40; seq += 2 {
		withheld = append(withheld, seq)
	}
	n, placeholders := 0, 0
	provider := reads(steps, func(req protocol.ProviderRequest) error {
		for _, m := range req.Messages {
			if strings.Contains(m.Content, secret) {
				t.Error("a withheld row was sent")
			}
			if m.Content == window.WithheldContent {
				placeholders++
			}
		}
		if n++; n == 30 {
			return &protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("too long")}
		}
		return nil
	})
	model := testModel(testRef, provider)
	model.Context, model.Output = 16000, 1000
	loop := Loop{Models: map[config.ModelRef]Model{testRef: model}, Store: store, Tools: &sizedTools{sizes: []int{300, 100, 500}}}
	if res, err := loop.Run(context.Background(), "held", Options{Session: testRef, MaxSteps: steps + 2, Withheld: withheld}); err != nil || res.Status != StatusCompleted {
		t.Fatalf("status=%s err=%v", res.Status, err)
	}
	if placeholders == 0 {
		t.Fatal("no request held a withheld row")
	}
	moves, last := 0, *store.requests[0].FirstSeq
	var limit int
	for i, step := range replayAll(t, store) {
		if step.Window.FirstSeq < last {
			t.Fatalf("step %d: window went back from %d to %d", i, last, step.Window.FirstSeq)
		}
		if step.Window.FirstSeq != last {
			moves, last = moves+1, step.Window.FirstSeq
		}
		if hasRule(step.Decisions, RuleWindowCapacityRetry) {
			limit = step.Window.Tokens
		}
	}
	if limit == 0 || moves < 3 || moves > steps/3 {
		t.Fatalf("retried at %d tokens, moves=%d", limit, moves)
	}
}

// holdSim drives a run through projections and answers in the order the loop does.
type holdSim struct {
	*run
	t   *testing.T
	seq int64
}

func (h *holdSim) row(m protocol.Message) int64 {
	h.appendRow(h.seq, m)
	h.seq++
	return h.seq - 1
}

// answer makes proj the answered request of model and appends one step of tokens.
func (h *holdSim) answer(model config.ModelRef, proj candidateProjection, tokens int, echo protocol.Echo) {
	id := fmt.Sprint("c", h.seq)
	h.appendAssistant(h.seq, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}}, model, echo)
	chain := prefixChain(proj.Tools, proj.Window.Messages)
	h.bindEcho(h.seq, chain[len(chain)-1], proj.Window.FirstSeq, proj.StaleEcho)
	h.holdWindow(newWindowBase(model, proj.Tools, proj.System), proj.Window)
	h.seq++
	h.row(protocol.Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: strings.Repeat("abc", tokens)})
}

func (h *holdSim) must(proj candidateProjection, _ Decision, err error) candidateProjection {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
	return proj
}

func holdModel(ref config.ModelRef, size int) (Candidate, Model) {
	return Candidate{Ref: ref, Context: size, Output: 1000, ToolCalling: true}, Model{Ref: ref, Context: size, Output: 1000, ToolCalling: true}
}

var noRepair = repairContext{MinRequiredSeq: -1}

// Two models take turns. Each keeps its own start, the large one everything while it fits, and another
// system prompt starts from the largest window again.
func TestEachBaseHoldsItsOwnStart(t *testing.T) {
	small, sm := holdModel("test/small", 12000)
	large, lm := holdModel("test/large", 40000)
	h := &holdSim{run: &run{}, t: t}
	h.row(protocol.Message{Role: "user", Content: "goal"})
	canonical := canonicalStepInput{SystemPrompt: "one", State: protocol.Message{Role: "user", Content: "Goal: g"}}
	last := map[config.ModelRef]int64{}
	moves := map[config.ModelRef]int{}
	var proj candidateProjection
	for i := range 80 {
		cand, m := small, sm
		if i%2 == 1 {
			cand, m = large, lm
		}
		proj = h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
		if proj.Window.FirstSeq < last[cand.Ref] {
			t.Fatalf("step %d: %s went back from %d to %d", i, cand.Ref, last[cand.Ref], proj.Window.FirstSeq)
		}
		if proj.Window.FirstSeq != last[cand.Ref] {
			moves[cand.Ref]++
			free := canonical
			free.relaxed = true
			if most := h.must(projectCandidate(h.run, cand, m, Options{}, free, h.transcript, noRepair, -1)); most.Window.FirstSeq <= last[cand.Ref] {
				t.Fatalf("step %d: %s was cut at %d, room to %d", i, cand.Ref, last[cand.Ref], most.Window.FirstSeq)
			}
		}
		last[cand.Ref] = proj.Window.FirstSeq
		h.answer(cand.Ref, proj, 900, protocol.Echo{})
	}
	if moves[small.Ref] < 5 || moves[small.Ref] > 20 || moves[large.Ref] < 1 || moves[large.Ref] > 4 {
		t.Fatalf("moves %v", moves)
	}
	other := canonical
	other.SystemPrompt = "two"
	held := h.must(projectCandidate(h.run, large, lm, Options{}, canonical, h.transcript, noRepair, -1))
	fresh := h.must(projectCandidate(h.run, large, lm, Options{}, other, h.transcript, noRepair, -1))
	if held.Window.Held.Start == 0 || fresh.Window.Held.Start != 0 {
		t.Fatalf("held %+v, another base %+v", held.Window.Held, fresh.Window.Held)
	}
}

// heldSim returns a run some steps after its window first left groups out.
func heldSim(t *testing.T, cand Candidate, m Model, canonical canonicalStepInput) (h *holdSim, start int64) {
	h = &holdSim{run: &run{}, t: t}
	h.row(protocol.Message{Role: "user", Content: "goal"})
	for after := 0; after < 4; {
		proj := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
		if start = proj.Window.FirstSeq; start > 0 {
			after++
		}
		h.answer(cand.Ref, proj, 700, protocol.Echo{})
	}
	return h, start
}

// A held window is smaller than the largest one, so half of it may not hold the newest group. Whenever the
// largest window and its retry reach a model that takes fewer tokens than it says, the held one does too.
func TestHeldWindowSurvivesACapacityRejection(t *testing.T) {
	cand, m := holdModel("test/m", 16000)
	retried, saved := 0, 0
	for seed := uint64(1); seed <= 400; seed++ {
		rng := rand.New(rand.NewPCG(seed, 2))
		h := &holdSim{run: &run{}, t: t}
		h.row(protocol.Message{Role: "user", Content: "goal"})
		canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
		for range 4 + rng.IntN(20) {
			proj, _, err := projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1)
			if err != nil {
				t.Fatal(err)
			}
			h.answer(cand.Ref, proj, 1+rng.IntN(4500), protocol.Echo{})
		}
		floor := int64(-1)
		if rng.IntN(3) == 0 {
			floor = h.seq - 1 - int64(rng.IntN(6))
		}
		limit := 500 + rng.IntN(9000) // transcript tokens the provider really takes
		send := func(canonical canonicalStepInput) (attempts int, ok bool) {
			defer func() { h.transcriptCap = nil }()
			for attempts = 1; attempts <= 2; attempts++ {
				proj, _, err := projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, floor)
				if err != nil {
					return attempts, false
				}
				if proj.Window.Tokens-proj.Fixed <= limit {
					return attempts, true
				}
				retry, d := CapacityRetryDecision(cand.Ref, proj.Budget, proj.Fixed, proj.Window.Tokens, proj.Window.Largest)
				if err := ReplayDecision(d); err != nil {
					t.Fatal(err)
				}
				if left := retry.Context - retry.Output - retry.Margin - proj.Fixed; left >= proj.Window.Tokens-proj.Fixed {
					t.Fatalf("seed %d: the retry may repeat the rejected request", seed)
				}
				h.capTranscript(cand.Ref, retry, proj.Fixed)
			}
			return attempts, false
		}
		free := canonical
		free.relaxed = true
		_, want := send(free)
		attempts, got := send(canonical)
		if want && !got {
			t.Fatalf("seed %d: the largest window reaches a model that takes %d tokens, the held one does not", seed, limit)
		}
		if got && attempts == 2 {
			retried++
		}
		if got && !want {
			saved++
		}
	}
	if retried < 20 || saved < 20 {
		t.Fatalf("retried=%d saved=%d", retried, saved)
	}
}

// The largest suffix can have a different echo or Task State representation. Pricing its rows
// behind the held prefix instead can force a repair to relax even though a strict retry fits.
func TestHeldCapacityRetryPricesTheUnheldPrefix(t *testing.T) {
	t.Run("bound echo", func(t *testing.T) { checkHeldRepairRetry(t, false) })
	t.Run("epoch fallback", func(t *testing.T) { checkHeldRepairRetry(t, true) })
}

func checkHeldRepairRetry(t *testing.T, epoch bool) {
	cand, m := holdModel(testRef, 32000)
	cand.Output, m.Output = 8000, 8000
	h := &holdSim{run: &run{spend: &Spend{}}, t: t}
	h.transcriptCap = map[config.ModelRef]int{testRef: 10000}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	project := func() candidateProjection {
		return h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	}
	question := func(n int) int64 {
		return h.row(protocol.Message{Role: "user", Content: strings.Repeat("abc", n)})
	}
	question(4000)
	if epoch {
		canonical.current.Text = "Goal: g\nBrief: " + strings.Repeat("abc", 1500)
		canonical.epochSeq = h.row(session.ContextDelta(canonical.State.Content, canonical.current.Text, 1)) + 1
		h.answer(testRef, project(), 800, protocol.NewEcho("k", []byte("E"), 7000))
	} else {
		question(1850)
		question(2900)
	}
	floor := h.seq
	h.answer(testRef, project(), 2100, protocol.Echo{})
	cut := project()
	if cut.Window.FirstSeq != floor {
		t.Fatalf("first cut at %d, want read at %d", cut.Window.FirstSeq, floor)
	}
	echo := protocol.NewEcho("k", []byte("E"), 1100).BoundToPrefix()
	if epoch {
		// The next question clears the old echo. The delta fits again without a hold.
		h.answer(testRef, cut, 50, protocol.Echo{})
		floor = question(2050)
		cut = project()
		echo = protocol.Echo{}
	}
	h.holdWindow(newWindowBase(testRef, cut.Tools, cut.System), cut.Window)
	chain := prefixChain(cut.Tools, cut.Window.Messages)
	h.appendAssistant(h.seq, protocol.Message{Role: "assistant", Content: strings.Repeat("abc", 2250)}, testRef, echo)
	h.bindEcho(h.seq, chain[len(chain)-1], cut.Window.FirstSeq, nil)
	h.seq++
	h.row(protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
	repair := deriveRepairContext(h.transcript, nil)
	free := canonical
	free.relaxed = true
	largest := h.must(projectCandidate(h.run, cand, m, Options{}, free, h.transcript, repair, repair.MinRequiredSeq))
	wantCap := (largest.Window.Tokens - largest.Fixed) / 2
	if repair.MinRequiredSeq != floor || largest.Window.FirstSeq >= cut.Window.FirstSeq || len(largest.Echo) != 0 || wantCap < window.GroupTokens(h.transcript[floor:])-echo.Tokens() {
		t.Fatalf("largest suffix cannot retry a strict repair: first=%d floor=%d cap=%d", largest.Window.FirstSeq, repair.MinRequiredSeq, wantCap)
	}
	got := h.sendWithLimit(cand, m, canonical, wantCap, false, func(req protocol.ProviderRequest) {
		if epoch && (req.Messages[len(cut.System)].Content != canonical.current.Text || !slices.ContainsFunc(largest.Window.Messages, session.IsContextDelta)) {
			t.Fatal("held and largest windows did not use distinct Task State representations")
		}
		if !epoch && len(req.Echo) == 0 {
			t.Fatal("first request did not carry the bound echo")
		}
	})
	if got.Window.FirstSeq != floor {
		t.Fatalf("retry first=%d want repair floor %d", got.Window.FirstSeq, floor)
	}
}

// A longer suffix can cost less than the sent one: it cannot carry the held prefix's echo.
// Halving the latter would let the retry exceed even the entire unheld retry budget.
func TestHeldCapacityRetryDropsEchoPadding(t *testing.T) {
	t.Run("exchange fits", func(t *testing.T) { checkEchoPadding(t, 650, 250, false) })
	t.Run("only notice fits", func(t *testing.T) { checkEchoPadding(t, 50, 850, true) })
}

// Move the same amount of text between older history and the last notice.
// Removing the Echo must not make the unread read_file group optional.
func checkEchoPadding(t *testing.T, older, notice int, wantOverflow bool) {
	cand, m := holdModel(testRef, 32000)
	cand.Output, m.Output = 10000, 10000
	h := &holdSim{run: &run{spend: &Spend{}}, t: t}
	h.transcriptCap = map[config.ModelRef]int{testRef: 10000}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	answer := func(size int, echo protocol.Echo) {
		p := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
		h.answer(testRef, p, size, echo)
	}
	h.row(protocol.Message{Role: "user", Content: "goal"})
	answer(650, protocol.NewEcho("k", []byte("E"), 8700))
	answer(650, protocol.Echo{})
	answer(older, protocol.Echo{})
	h.row(protocol.Message{Role: "user", Content: "continue"})
	read := h.seq
	answer(1350, protocol.NewEcho("k", []byte("E"), 5100).BoundToPrefix())
	h.row(protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: strings.Repeat("abc", notice)})
	free := canonical
	free.relaxed = true
	most := h.must(projectCandidate(h.run, cand, m, Options{}, free, h.transcript, noRepair, -1))
	limit := (most.Window.Tokens - most.Fixed) / 2
	need := window.GroupTokens(h.transcript[read:]) - h.transcript[read].EchoTokens
	if (need > limit) != wantOverflow || h.transcript[h.seq-1].MessageTokens() > limit {
		t.Fatalf("unexpected retry boundary: exchange and notice=%d limit=%d", need, limit)
	}
	got := h.sendWithLimit(cand, m, canonical, limit, wantOverflow, func(req protocol.ProviderRequest) {
		if len(req.Echo) == 0 || len(most.Echo) != 0 {
			t.Fatal("expected a held-only echo")
		}
	})
	if !wantOverflow && (got.Window.FirstSeq > read || got.Window.LastSeq != h.seq-1) {
		t.Fatalf("retry lost the read or notice: %d..%d", got.Window.FirstSeq, got.Window.LastSeq)
	}
}

// sendWithLimit runs a real candidate loop against a provider with a lower transcript limit.
// These cases have only one system message and the Task State before the transcript.
func (h *holdSim) sendWithLimit(cand Candidate, m Model, canonical canonicalStepInput, limit int, wantOverflow bool, first func(protocol.ProviderRequest)) attempt {
	t := h.t
	t.Helper()
	store := newState("echo-retry")
	store.messages = nil
	for _, e := range h.transcript {
		store.messages = append(store.messages, e.Msg)
	}
	m.Client = &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			first(req)
		} else if len(req.Echo) != 0 {
			t.Fatal("retry still charges the obsolete echo")
		}
		used := 0
		for _, msg := range req.Messages[2:] {
			used += window.Estimate(msg)
		}
		for _, echo := range req.Echo {
			used += echo.Tokens()
		}
		if used > limit {
			return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCapacity, Err: errors.New("too long")}
		}
		return answerOf("done"), nil
	}}
	loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Health: NewHealth(nil)}
	groups, err := window.Groups(h.transcript)
	if err != nil {
		t.Fatal(err)
	}
	var decisions []Decision
	got, cause := loop.send(t.Context(), "echo-retry", "g", 5, Options{Session: testRef}, 0, []Candidate{cand}, h.run, canonical, len(groups), &protocol.Usage{}, &decisions)
	for _, d := range decisions {
		if err := ReplayDecision(d); err != nil {
			t.Fatal(err)
		}
	}
	ok := cause == nil && len(store.requests) == 2
	if wantOverflow {
		ok = cause != nil && cause.Kind == KindProviderCapacity && errors.Is(cause.Err, window.ErrOverflow) && len(store.requests) == 1
	}
	if !ok || h.transcriptCap[testRef] != limit || hasRule(decisions, RuleWindowFloorRelaxed) {
		t.Fatalf("retry first=%d cap=%d want %d, relaxed=%v requests=%d cause=%v", got.Window.FirstSeq, h.transcriptCap[testRef], limit, hasRule(decisions, RuleWindowFloorRelaxed), len(store.requests), cause)
	}
	return got
}

// A stale start after an unanswered attachment cannot authorize even a
// capacity retry to send the small follow-up by itself.
func TestHeldStartYieldsToUnreadImage(t *testing.T) {
	cand, m := holdModel(testRef, 24000)
	m.InputModalities = []string{"image"}
	h := &holdSim{run: &run{}, t: t}
	h.row(protocol.Message{Role: "user", Content: "old"})
	const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	image := h.row(protocol.Message{Role: "user", Images: []protocol.Image{{MIMEType: "image/png", Data: pixel}}})
	later := h.row(protocol.Message{Role: "user", Content: "use the image"})
	canonical := canonicalStepInput{SystemPrompt: "base", State: protocol.Message{Role: "user", Content: "state"}}
	initial := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	base := newWindowBase(testRef, initial.Tools, initial.System)
	h.windowStarts = map[windowBase]int64{base: later}
	project := func() (candidateProjection, Decision, error) {
		return projectCandidateForSend(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1, -1, true)
	}
	p := h.must(project())
	if p.Window.FirstSeq != image || !hasImages(p.Window.Messages) {
		t.Fatalf("held start displaced unread attachment: %d", p.Window.FirstSeq)
	}
	h.transcriptCap = map[config.ModelRef]int{testRef: window.Estimate(h.transcript[later].Msg)}
	if _, _, err := project(); !errors.Is(err, window.ErrOverflow) {
		t.Fatalf("small retry lost unread image: %v", err)
	}
}

// The rows a repair needs come before the held start. They are sent whenever they fit, without relaxing
// the floor, and a relaxed request neither follows the start nor changes it.
func TestRepairFloorMovesTheStartBack(t *testing.T) {
	cand, m := holdModel("test/m", 12000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	h, start := heldSim(t, cand, m, canonical)
	h.row(protocol.Message{Role: "assistant", Content: "done"})
	block := h.row(protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
	floor := start - 2
	repair := repairContext{Active: true, BlockSeq: block, BlockCount: 1, MinRequiredSeq: floor, OriginalMinRequiredSeq: floor, PostBlockCausalFloorSeq: -1}
	project := func(floor int64) candidateProjection {
		repair.MinRequiredSeq = floor
		return h.must(projectCandidateForSend(h.run, cand, m, Options{}, canonical, h.transcript, repair, floor, -1, true))
	}
	proj := project(floor)
	if proj.FloorRelaxed || proj.Window.FirstSeq != floor {
		t.Fatalf("relaxed=%v first=%d, want %d (start %d)", proj.FloorRelaxed, proj.Window.FirstSeq, floor, start)
	}
	// The whole history does not fit: the floor relaxes as it does without a held start.
	before := maps.Clone(h.windowStarts)
	proj = project(0)
	free := canonical
	free.relaxed = true
	want := h.must(projectCandidateForSend(&run{}, cand, m, Options{}, free, h.transcript, repair, 0, -1, true))
	if !proj.FloorRelaxed || proj.Window.Held != nil || proj.Window.FirstSeq != want.Window.FirstSeq {
		t.Fatalf("relaxed=%v window=%+v, want start %d", proj.FloorRelaxed, proj.Window.Held, want.Window.FirstSeq)
	}
	h.holdWindow(newWindowBase(cand.Ref, proj.Tools, proj.System), proj.Window)
	if !maps.Equal(before, h.windowStarts) {
		t.Fatalf("a relaxed request moved the start: %v, was %v", h.windowStarts, before)
	}
	// Once an answered window left nothing out, there is no start to go back to.
	cand.Context = 60000
	h.answer(cand.Ref, project(0), 100, protocol.Echo{})
	proj = h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	if proj.Window.FirstSeq != 0 {
		t.Fatalf("window starts at %d after one that held everything", proj.Window.FirstSeq)
	}
}

// Behind a start past the rows that amend the first block, the current block is sent. When that one does
// not fit, the start goes back to those rows.
func TestHeldStartYieldsToTheStateThatFits(t *testing.T) {
	cand, m := holdModel("test/m", 12000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	h, start := heldSim(t, cand, m, canonical)
	canonical.epochSeq = start // the update is the row before the start
	for _, c := range []struct {
		current string
		state   string
		first   int64
	}{
		{"Goal: g\nnow", "Goal: g\nnow", start},
		{"Goal: g\n" + strings.Repeat("abc", 12000), "Goal: g", start - 2},
	} {
		canonical.current = taskstate.RenderedBlock{Text: c.current}
		proj := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
		if got := proj.Window.Messages[len(proj.System)].Content; got != c.state || proj.Window.FirstSeq != c.first {
			t.Errorf("state %.20q from %d, want %.20q from %d", got, proj.Window.FirstSeq, c.state, c.first)
		}
	}
}

// A cut goes below half of the budget only as far as nothing is lost that the model has not read or that
// the Task State needs beside it.
func TestCutKeepsUnreadAndStateRows(t *testing.T) {
	cand, m := holdModel("test/m", 12000)
	build := func(tokens ...int) *holdSim {
		h := &holdSim{run: &run{}, t: t}
		h.row(protocol.Message{Role: "user", Content: "goal"})
		for _, n := range tokens {
			id := fmt.Sprint("c", h.seq)
			h.row(protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}})
			h.row(protocol.Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: strings.Repeat("abc", n)})
		}
		return h
	}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}

	h := build(3000, 3000, 3000)
	unread := h.seq - 2
	for range 4 {
		h.row(protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "[runtime] " + strings.Repeat("abc", 800)})
	}
	proj := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	if proj.Window.FirstSeq != unread {
		t.Errorf("window starts at %d, the unread rows at %d", proj.Window.FirstSeq, unread)
	}

	h = build(3000, 3000)
	canonical.epochSeq = h.row(session.ContextDelta("Goal: g", "Goal: h", 1)) + 1
	canonical.current = taskstate.RenderedBlock{Text: "Goal: h"}
	for range 3 {
		id := fmt.Sprint("c", h.seq)
		h.row(protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(id, "read_file", `{}`)}})
		h.row(protocol.Message{Role: "tool", ToolCallID: id, Name: "read_file", Content: strings.Repeat("abc", 1800)})
	}
	proj = h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
	if got := proj.Window.Messages[len(proj.System)].Content; got != "Goal: g" || proj.Window.FirstSeq != canonical.epochSeq-1 {
		t.Errorf("window starts at %d behind %q, the update is at %d", proj.Window.FirstSeq, got, canonical.epochSeq-1)
	}
}

// Between two cuts every prefix-bound echo stays valid and is sent; after a cut none of the older ones is.
func TestBoundEchoesSurviveBetweenCuts(t *testing.T) {
	cand, m := holdModel("test/m", 16000)
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "Goal: g"}}
	h := &holdSim{run: &run{}, t: t}
	h.row(protocol.Message{Role: "user", Content: "goal"})
	last, moves, whole := int64(0), 0, 0
	for i := range 120 {
		proj := h.must(projectCandidate(h.run, cand, m, Options{}, canonical, h.transcript, noRepair, -1))
		sent := 0
		for _, e := range proj.Echo {
			if !e.IsZero() {
				sent++
			}
		}
		switch {
		case proj.Window.FirstSeq < last:
			t.Fatalf("step %d: window went back from %d to %d", i, last, proj.Window.FirstSeq)
		case proj.Window.FirstSeq > last:
			moves++
			if sent != 0 {
				t.Fatalf("step %d: %d echoes behind another prefix", i, sent)
			}
		case i > 0 && len(proj.StaleEcho) == 0:
			whole++
			if proj.Echo[len(proj.Echo)-2].IsZero() {
				t.Fatalf("step %d: the newest echo is missing", i)
			}
		}
		last = proj.Window.FirstSeq
		h.answer(cand.Ref, proj, 400, protocol.NewEcho("k", []byte("E"), 200).BoundToPrefix())
	}
	if moves < 3 || moves > 15 || whole < 80 {
		t.Fatalf("moves=%d, %d requests with every echo", moves, whole)
	}
}

// Whatever happens in a run, a held start costs no request: what the largest window could send is sent,
// the repair floor included. The start moves only when its rows no longer fit, a projection changes
// nothing, and the logged decision replays.
func TestHeldWindowNeverCostsARequest(t *testing.T) {
	sizes := map[config.ModelRef]int{"test/small": 9000, "test/large": 30000}
	refs := []config.ModelRef{"test/small", "test/large"}
	var held, cuts, repaired, relaxed, overflowed, fellBack, bound, trimmed int
	for seed := uint64(1); seed <= 30; seed++ {
		rng := rand.New(rand.NewPCG(seed, 1))
		h := &holdSim{run: &run{}, t: t}
		h.row(protocol.Message{Role: "user", Content: "goal"})
		canonical := canonicalStepInput{SystemPrompt: "s", State: protocol.Message{Role: "user", Content: "Goal: g"}}
		block := canonical.State.Content
		for step := range 60 {
			switch rng.IntN(16) {
			case 0:
				h.row(protocol.Message{Role: "assistant", Content: "done"})
				h.row(protocol.Message{Role: "user", Origin: protocol.OriginCompletionBlocked, Content: "a job is still running"})
			case 1:
				h.row(protocol.Message{Role: "user", Content: "next question " + strings.Repeat("abc", rng.IntN(600))})
			case 2:
				next := "Goal: g\nBrief: " + strings.Repeat(string(rune('a'+step%26)), rng.IntN(3000))
				canonical.epochSeq = h.row(session.ContextDelta(block, next, 1)) + 1
				canonical.current = taskstate.RenderedBlock{Text: next}
			case 3:
				if rng.IntN(4) == 0 {
					h.transcriptCap = map[config.ModelRef]int{refs[rng.IntN(2)]: 2000 + rng.IntN(5000)}
				}
			}
			if _, err := h.groups(sizes["test/large"]); err != nil {
				t.Fatal(err)
			}
			repair, err := h.deriveRepairContext(context.Background(), nil, "")
			if err != nil {
				t.Fatal(err)
			}
			ref := refs[rng.IntN(2)]
			cand, m := holdModel(ref, sizes[ref])
			transcript, minSeq, progress := h.transcript, repair.MinRequiredSeq, int64(-1)
			if rng.IntN(10) == 0 {
				progress = newestGroupSeq(transcript)
				transcript, _ = (canonicalStepInput{turn: true}).previewRows(transcript)
				minSeq = minPositiveSeq(progress, minSeq)
			}
			starts, rows := maps.Clone(h.windowStarts), slices.Clone(h.transcript)
			got, _, gotErr := projectCandidateForSend(h.run, cand, m, Options{}, canonical, transcript, repair, minSeq, progress, true)
			if !maps.Equal(starts, h.windowStarts) || !reflect.DeepEqual(rows, h.transcript) {
				t.Fatalf("seed %d step %d: a projection changed the run", seed, step)
			}
			free := canonical
			free.relaxed = true
			want, _, wantErr := projectCandidateForSend(h.run, cand, m, Options{}, free, transcript, repair, minSeq, progress, true)
			if gotErr != nil {
				if wantErr == nil || !errors.Is(gotErr, window.ErrOverflow) {
					t.Fatalf("seed %d step %d: %v, without a start %v", seed, step, gotErr, wantErr)
				}
				overflowed++
				h.row(protocol.Message{Role: "user", Content: "start over"})
				continue
			}
			if got.FloorRelaxed && (wantErr != nil || !want.FloorRelaxed) {
				t.Fatalf("seed %d step %d: a start relaxed the floor", seed, step)
			}
			first := got.Window.FirstSeq
			if !got.FloorRelaxed && minSeq >= 0 && first > minSeq {
				t.Fatalf("seed %d step %d: window starts at %d past the floor %d", seed, step, first, minSeq)
			}
			if got.FloorRelaxed {
				relaxed++
			} else if repair.Active {
				repaired++
			}
			groups, err := window.Groups(transcript)
			if err != nil {
				t.Fatal(err)
			}
			total := len(groups) + h.trimmed
			dropped := got.Window.Dropped + h.trimmed
			d := WindowDroppedDecision(ref, got.Budget, got.Fixed, total, got.Window.Costs, got.Window.Held)
			var out windowDroppedOutput
			if err := errors.Join(ReplayDecision(d), json.Unmarshal(d.Output, &out)); err != nil || out.Dropped != dropped {
				t.Fatalf("seed %d step %d: decision drops %d of %d, window %d: %v", seed, step, out.Dropped, total, dropped, err)
			}
			sameState := wantErr == nil && got.Window.Messages[len(got.System)].Content == want.Window.Messages[len(want.System)].Content
			if canonical.epochSeq > 0 && !strings.HasPrefix(got.Window.Messages[len(got.System)].Content, block+"\n\n") && got.Window.Messages[len(got.System)].Content != block {
				fellBack++
			}
			start, ok := h.windowStarts[newWindowBase(ref, got.Tools, got.System)]
			if ok && !got.FloorRelaxed && sameState {
				start = minPositiveSeq(start, minSeq)
				switch fits := want.Window.FirstSeq <= start; {
				case fits && first != start && got.Mode == want.Mode && len(got.Echo) == 0 && len(want.Echo) == 0:
					t.Fatalf("seed %d step %d: window starts at %d, its start %d fits", seed, step, first, start)
				case first == start:
					held++
				default:
					cuts++
				}
			}
			if len(got.Echo) > 0 {
				bound++
			}
			if h.trimmed > 0 {
				trimmed++
			}
			if progress >= 0 || rng.IntN(5) == 0 {
				continue // a preview or a request that failed
			}
			var echo protocol.Echo
			if rng.IntN(3) == 0 {
				echo = protocol.NewEcho("k", []byte("E"), 1+rng.IntN(400)).BoundToPrefix()
			}
			tokens := rng.IntN(1500)
			if rng.IntN(20) == 0 {
				tokens *= 6
			}
			h.answer(ref, got, tokens, echo)
		}
	}
	t.Logf("held=%d cuts=%d repaired=%d relaxed=%d overflowed=%d currentBlock=%d echoes=%d trimmed=%d", held, cuts, repaired, relaxed, overflowed, fellBack, bound, trimmed)
	for name, n := range map[string]int{"held": held, "cuts": cuts, "repaired": repaired, "relaxed": relaxed, "overflowed": overflowed, "currentBlock": fellBack, "echoes": bound, "trimmed": trimmed} {
		if n < 10 {
			t.Errorf("the cases cover too little: %s=%d", name, n)
		}
	}
}
