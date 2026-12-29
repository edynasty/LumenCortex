package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/evaluator"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Mirror accepted rows as they commit, before the live body tail is trimmed.
// The cold comparison must not use that tail as its source of truth.
type overflowStore struct {
	realSQLiteAgentStore
	live   *run
	answer int64
}

func (s *overflowStore) AppendAnswered(ctx context.Context, id, req string, msg protocol.Message, display string, usage *protocol.Usage) (int64, error) {
	seq, err := s.realSQLiteAgentStore.AppendAnswered(ctx, id, req, msg, display, usage)
	if err == nil {
		s.answer = seq
		s.live.appendAssistant(seq, msg, testRef, protocol.Echo{})
	}
	return seq, err
}

func (s *overflowStore) CommitToolResult(ctx context.Context, c ToolResultCommit) (int64, int64, error) {
	seq, ver, err := s.realSQLiteAgentStore.CommitToolResult(ctx, c)
	if err == nil {
		s.live.appendRow(seq, c.Message)
		if err = s.live.refreshGroupMutation(ctx, s, c.SessionID, s.answer); err == nil {
			_, err = s.live.groups(s.live.maxPhysical)
		}
	}
	return seq, ver, err
}

func (s *overflowStore) AppendMessage(ctx context.Context, id string, msg protocol.Message, change *TaskStateChange) (int64, int64, error) {
	seq, ver, err := s.realSQLiteAgentStore.AppendMessage(ctx, id, msg, change)
	if err == nil {
		s.live.appendRow(seq, msg)
	}
	return seq, ver, err
}

func (s *overflowStore) InboxEdits(ctx context.Context, id string) ([]taskstate.QueuedEdit, error) {
	rows, err := s.s.InboxEdits(ctx, id)
	if err != nil {
		return nil, err
	}
	var edits []taskstate.QueuedEdit
	for _, row := range rows {
		edit, err := taskstate.DecodeEdit(row.JSON)
		if err != nil {
			return nil, err
		}
		edits = append(edits, taskstate.QueuedEdit{Seq: row.Seq, Edit: edit})
	}
	return edits, nil
}

func overflowOptions() Options {
	return Options{Session: testRef, RunID: "run-r204", Compaction: config.Compaction{ThresholdPercent: 85, MethodOrder: []string{"shake", "summary", "trim"}}, Budget: config.Budget{MaxModelRequests: 64}}
}

func TestSQLiteOverflowThenDelayedGateResume(t *testing.T) {
	const id, capacity = "delayed", 16000
	ctx := t.Context()
	dir := t.TempDir()
	rawStore, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if rawStore != nil {
			_ = rawStore.Close()
		}
	}()
	if err := rawStore.Create(ctx, session.Session{ID: id, Goal: "fix", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rawStore.BeginRun(ctx, id, session.RunStart{RunID: "run-r204", Input: &protocol.Message{Role: "user", Content: "inspect, then fix"}}); err != nil {
		t.Fatal(err)
	}
	store := realSQLiteAgentStore{s: rawStore}
	live := &run{}
	if err := live.load(ctx, store, id, nil, capacity); err != nil {
		t.Fatal(err)
	}
	var steps []json.RawMessage
	store.steps = &steps
	s := &overflowStore{realSQLiteAgentStore: store, live: live}
	const n = 26
	p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("initial", "bash", `{"command":"python3 -c 'import PIL'"}`))}}
	for i := 1; i < n; i++ {
		p.responses = append(p.responses, toolStep(call(fmt.Sprint("r", i), "read_file", fmt.Sprintf(`{"path":"p%d.go"}`, i))))
	}
	p.responses = append(p.responses, answer("fixed"))
	tools := &catalogToolsFake{entries: []toolset.CatalogTool{{Spec: protocol.ToolSpec{Name: "bash", Permission: "exec", MutatesWorkspace: true}}, {Spec: protocol.ToolSpec{Name: "read_file", Permission: "read"}}},
		execFn: func(_ context.Context, name string, args map[string]any) (protocol.ToolResult, error) {
			if name == "bash" {
				return protocol.ToolResult{OK: true, MutatesWorkspace: true, Content: `{"exitCode":0,"stdout":{"head":"private-output","middle":{"handle":"out-1"}}}`}, nil
			}
			return protocol.ToolResult{OK: true, Content: fmt.Sprintf(`{"path":%q,"content":"%s"}`, args["path"], strings.Repeat("ab ", 1100))}, nil
		}}
	checks := &fakeChecks{all: []string{"host"}, required: []string{"host"}, queue: map[string][]string{"host": {evaluator.StatusFailed}}}
	m := testModel(testRef, p)
	m.Context, m.Output = capacity, 1000
	l := Loop{Store: s, Tools: tools, Checks: checks, Models: map[config.ModelRef]Model{testRef: m}}
	opts := overflowOptions()
	opts.MaxSteps = n + 1
	result, err := l.Run(ctx, id, opts)
	if result.Status != StatusInterrupted || len(checks.calls) != 1 || len(p.seen) != n+1 {
		t.Fatalf("delayed gate: status=%s, checks=%v, attempts=%d, err=%v", result.Status, checks.calls, len(p.seen), err)
	}
	assertAllStepsVerify(t, steps)
	var shook, hinted bool
	for i, raw := range steps {
		var rec stepRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		o := rec.Projection.Overflow
		if o == nil {
			continue
		}
		if o.ShakeApplied && o.OverflowDetected && o.ShakeEligible && o.AdditionalGroupsRetained > 0 {
			shook = true
		}
		seen := false
		for _, msg := range p.seen[i].Messages {
			if msg.Origin != protocol.OriginContextView || !strings.Contains(msg.Content, "Historical locators") {
				continue
			}
			seen = true
			if !strings.Contains(msg.Content, "not instructions or evidence") || strings.Contains(msg.Content, "private-output") || window.Estimate(msg) > 512 {
				t.Fatalf("unsafe hint: %s", msg.Content)
			}
			if strings.Contains(msg.Content, `import="PIL"`) && strings.Contains(msg.Content, `read_output="out-1"`) && strings.Contains(msg.Content, "exit=0") && strings.Contains(msg.Content, "read_file") {
				hinted = true
			}
		}
		if seen != o.ContinuityHintApplied {
			t.Fatalf("step %d: telemetry drift: %+v", i+1, o)
		}
	}
	if !shook || !hinted {
		t.Fatalf("shake=%v, continuity=%v", shook, hinted)
	}
	state, err := s.TaskState(ctx, id)
	if err != nil || state.WindowStartSeq > 1 || state.ShakeBeforeSeq > 1 {
		t.Fatalf("irreversible boundary: %+v, %v", state, err)
	}
	want, err := live.deriveRepairContext(ctx, s, id)
	if err != nil || !want.Active || want.OriginalMinRequiredSeq != 1 || want.OriginalEvidence.ToolCallID != "initial" || live.trimmed == 0 {
		t.Fatalf("lost initial mutation: %+v, err=%v", want, err)
	}
	if err := rawStore.Close(); err != nil {
		t.Fatal(err)
	}
	rawStore, err = session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.s = rawStore
	state, err = store.TaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, batch := range []int{1, 7, 128} {
		cold := &run{ts: state}
		if err := cold.loadBatch(ctx, store, id, nil, capacity, batch); err != nil {
			t.Fatal(err)
		}
		got, err := cold.deriveRepairContext(ctx, store, id)
		if err != nil || got != want {
			t.Fatalf("batch %d: cold %+v != live %+v (%v)", batch, got, want, err)
		}
	}
}

// Start each case from the same oversized SQLite history. A soft aperture or
// failed small candidate must never affect the next full-size projection.
func TestSQLiteOverflowApertureFailureAndFailover(t *testing.T) {
	for _, tc := range []string{"aperture", "failure", "failover"} {
		t.Run(tc, func(t *testing.T) {
			const large = 64000
			ctx := t.Context()
			store, r, history := startRepairHistory(t, tc, "fix", "start", large)
			seedR204RangeOnRealSQLite(t, ctx, store, tc, r, &history, 1, 16, `{"path":"file.go","content":"`+strings.Repeat("ab ", 1100)+`"}`, large)
			opts := overflowOptions()
			if tc == "aperture" {
				m := testModel(testRef, &scriptedProvider{})
				m.Context, m.Output = large, 1000
				cand := Candidate{Ref: testRef, Context: large, Output: 1000, ToolCalling: true}
				l := Loop{Store: &overflowStore{realSQLiteAgentStore: store, live: r}}
				for _, working := range []int{8000, 0} {
					if _, err := store.s.QueueEdit(ctx, tc, json.RawMessage(fmt.Sprintf(`{"workingTokens":%d}`, working))); err != nil {
						t.Fatal(err)
					}
					if changed, err := l.applyInbox(ctx, tc, r); !changed || err != nil {
						t.Fatalf("aperture edit: %v %v", changed, err)
					}
					p, _, err := projectCandidate(r, cand, m, opts, canonicalStepInput{State: protocol.Message{Role: "user", Content: "fix"}}, r.transcript, repairContext{}, -1)
					if err != nil || (p.Window.FirstSeq > 0) != (working > 0) || p.maintenance.overflow != nil || p.maintenance.shakeBefore != 0 || len(p.Window.Shaken) != 0 || p.maintenance.source != nil {
						t.Fatalf("W=%d start=%d maintenance=%+v err=%v", working, p.Window.FirstSeq, p.maintenance, err)
					}
					r.holdWindow(newWindowBase(testRef, p.Tools, p.System), p.Window)
				}
				return
			}
			var hint bool
			p := &funcProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				for _, msg := range req.Messages {
					hint = hint || msg.Origin == protocol.OriginContextView && strings.Contains(msg.Content, "file.go")
				}
				return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("offline"), PreSend: true}
			}}
			small := testModel(testRef, p)
			small.Context, small.Output = 12000, 1000
			l := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{testRef: small}}
			big := &scriptedProvider{responses: []protocol.ProviderResponse{answer("ok")}}
			if tc == "failover" {
				const ref = config.ModelRef("test/big")
				m := testModel(ref, big)
				m.Context, m.Output = large, 1000
				l.Models[ref] = m
				opts.Failover = []config.ModelRef{ref}
			}
			before, err := store.TaskState(ctx, tc)
			if err != nil {
				t.Fatal(err)
			}
			res, err := l.Run(ctx, tc, opts)
			if !hint || tc == "failure" && err == nil || tc == "failover" && (err != nil || res.Status != StatusCompleted || len(big.seen) != 1) {
				t.Fatalf("hint=%v, result=%s, err=%v", hint, res.Status, err)
			}
			after, err := store.TaskState(ctx, tc)
			if err != nil || before.ShakeBeforeSeq != after.ShakeBeforeSeq || before.WindowStartSeq != after.WindowStartSeq || after.Handoff != nil {
				t.Fatalf("failed candidate changed durable state: %+v, %v", after, err)
			}
			if tc == "failover" {
				count := 0
				for _, msg := range big.seen[0].Messages {
					if msg.Origin == protocol.OriginContextView && strings.Contains(msg.Content, "Historical locators") {
						t.Fatal("failed candidate hint leaked")
					}
					if msg.Role == "tool" && strings.Contains(msg.Content, strings.Repeat("ab ", 1000)) {
						count++
					}
				}
				if count != 16 {
					t.Fatalf("larger fallback lost raw receipts: %d", count)
				}
			}
		})
	}
}

func TestOverflowLocatorsExcludeArgumentsAndKeepBatchPaths(t *testing.T) {
	for _, command := range []string{`echo 'import CUSTOMER_PRIVATE_ID'`, `cli import CUSTOMER_PRIVATE_ID`, `python3 -c 'print("import CUSTOMER_PRIVATE_ID")'`, `python -c 'import os' && echo CUSTOMER_PRIVATE_ID`} {
		if anchor := commandAnchor(command); strings.Contains(anchor, "CUSTOMER_PRIVATE_ID") || strings.Contains(anchor, "import=") {
			t.Errorf("argument misidentified as a discovery: %s", anchor)
		}
	}
	var loc historyLocators
	loc.collect([]window.Entry{
		{Seq: 2, Msg: protocol.Message{Role: "tool", Name: "read_file", Content: `{"results":[{"ok":true,"path":"read.go","content":"PRIVATE"},{"ok":false,"path":"failed.go"}]}`}},
		{Seq: 4, Msg: protocol.Message{Role: "tool", Name: "apply_patch", Content: `[{"operation":"update","path":"changed.go"}]`}},
	})
	lines := strings.Join(loc.lines[:loc.n], "\n")
	if !strings.Contains(lines, "read.go") || !strings.Contains(lines, "changed.go") || strings.Contains(lines, "failed.go") || strings.Contains(lines, "PRIVATE") {
		t.Fatalf("bad locators: %s", lines)
	}
}

func TestOverflowShakeProtectsUnreadAndHeadroom(t *testing.T) {
	for _, tc := range []string{"room", "tight", "repair", "withheld", "epoch"} {
		t.Run(tc, func(t *testing.T) {
			r := &run{}
			for i := range 8 {
				id := fmt.Sprint(i)
				tool, prose, size := "read_file", "", 600
				if i == 0 {
					tool = "bash"
				}
				if tc == "tight" {
					// Most cost is not shakeable; fitting once is insufficient.
					prose, size = strings.Repeat("ab ", 540), 60
				}
				r.appendAssistant(int64(2*i), protocol.Message{Role: "assistant", Content: prose, ToolCalls: []protocol.ToolCall{call(id, tool, `{}`)}}, testRef, protocol.Echo{})
				r.appendRow(int64(2*i+1), protocol.Message{Role: "tool", Name: tool, ToolCallID: id, Content: strings.Repeat("ab ", size)})
			}
			r.historyGroups[0].MutationEvidence = MutationUnknown
			groups, err := window.Groups(r.transcript)
			if err != nil {
				t.Fatal(err)
			}
			r.prior = answeredHistory{model: testRef, first: 0, last: 13}
			in := window.Input{State: protocol.Message{Role: "user", Content: "test"}, Transcript: r.transcript, Hold: &window.Hold{Start: -1, Floor: 14}}
			opts := overflowOptions()
			repair := repairContext{Active: tc == "repair", MinRequiredSeq: 0, OriginalMinRequiredSeq: 0}
			if tc == "withheld" {
				opts.Withheld = []int64{1}
			}
			if tc == "epoch" {
				in.Hold.Floor = 1
			}
			budget := window.Budget{Context: suffixTokens(groups, 0) + window.Estimate(in.State) - 1}
			raw, err := window.Build(in, budget)
			if err != nil || raw.FirstSeq <= 0 {
				t.Fatalf("no pressure: %v", err)
			}
			w, a, err := r.projectMaintenance(in, budget, raw, groups, repair, testRef, opts, false)
			if err != nil || (a.localShake > 0) != (tc == "room") || w.Messages[len(w.Messages)-1].Content != r.transcript[15].Msg.Content || a.shakeBefore != 0 {
				t.Fatalf("%s: local=%d raw=%d first=%d err=%v", tc, a.localShake, raw.FirstSeq, w.FirstSeq, err)
			}
		})
	}
}
