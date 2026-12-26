package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Plan T3-S2 through the real Engine and SQLite. r read x with read_thread and was cancelled by the
// revocation of x before any answer was stored after the read; s read x and answered. The Engine is
// then closed and opened again: the projection is read from the store, not from memory. The next Start
// of r projects its thread: the request it sends keeps the read's tool row, with the content withheld,
// and nothing of x; the run completes and r's later Starts are admitted. s and x are refused at the
// Start, before anything is admitted or written.
func TestStartProjectsAThreadThatReadARevokedSource(t *testing.T) {
	workspace := t.TempDir()
	engine, err := Open(Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	x := newTestSession(t, engine, "the deploy host is alpha-7")
	if res, err := engine.runAgentWith(ctx, x.ID, &threadProvider{responses: nil}, AgentOptions{Input: "the deploy host is alpha-7", MaxSteps: 2}); err != nil || res.Status != "completed" {
		t.Fatalf("source run %+v %v", res, err)
	}

	s := newTestSession(t, engine, "an exposed reader")
	reader := &threadProvider{responses: []protocol.ProviderResponse{toolCalls(tc("r1", "read_thread", `{"id":"`+x.ID+`"}`))}}
	if res, err := engine.runAgentWith(ctx, s.ID, reader, AgentOptions{Input: "read", MaxSteps: 3}); err != nil || res.Status != "completed" {
		t.Fatalf("reader run %+v %v", res, err)
	}

	r := newTestSession(t, engine, "a cancelled reader")
	blocking := &blockingReader{source: x.ID, blocked: make(chan struct{})}
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		_, _ = engine.runAgentWith(ctx, r.ID, blocking, AgentOptions{Input: "read", MaxSteps: 5})
	}()
	select {
	case <-blocking.blocked:
	case <-time.After(time.Minute):
		t.Fatal("the reader never reached its second request")
	}
	if _, err := engine.RevokeSource(ctx, SourceSession, x.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	<-ran
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	if engine, err = Open(Options{Workspace: workspace}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })

	for _, id := range []string{x.ID, s.ID} {
		p := &countingProvider{}
		if _, err := engine.runAgentWith(ctx, id, p, AgentOptions{Input: "again", MaxSteps: 2}); !errors.Is(err, session.ErrFenced) || p.calls.Load() != 0 {
			t.Fatalf("Start of %s: %v, %d calls; want ErrFenced and no request", id, err, p.calls.Load())
		}
	}
	// The host reads every row (T3-S3): s, which cannot be continued, has every row marked withheld; r
	// only the read's tool row.
	for id, want := range map[string]string{s.ID: "all", r.ID: "b1"} {
		page, err := engine.MessagePage(ctx, id, -1, 200)
		if err != nil {
			t.Fatal(err)
		}
		newest, _ := engine.store.NewestMessageSeq(ctx, id)
		if int64(len(page.Messages)) != newest+1 {
			t.Fatalf("%s: %d rows on the page, newest seq %d", id, len(page.Messages), newest)
		}
		for _, m := range page.Messages {
			var row protocol.Message
			if err := json.Unmarshal(m.JSON, &row); err != nil {
				t.Fatal(err)
			}
			if wantWithheld := want == "all" || (row.Role == "tool" && row.ToolCallID == want); m.Withheld != wantWithheld {
				t.Fatalf("%s row %d (%s %s): withheld %v", id, m.Seq, row.Role, row.ToolCallID, m.Withheld)
			}
		}
	}

	next := &threadProvider{}
	res, err := engine.runAgentWith(ctx, r.ID, next, AgentOptions{Input: "go on without it", MaxSteps: 2})
	if err != nil || res.Status != "completed" || len(next.requests) != 1 {
		t.Fatalf("projected run %+v %v, %d requests", res, err, len(next.requests))
	}
	withheld := false
	for _, m := range next.requests[0].Messages {
		if strings.Contains(m.Content, "alpha-7") {
			t.Fatalf("the projected request carries the revoked content in a %s row: %q", m.Role, m.Content)
		}
		if m.Role == "tool" && m.ToolCallID == "b1" {
			withheld = m.Content == window.WithheldContent
		}
	}
	if !withheld {
		t.Fatalf("the read's tool row is not in the request withheld: %+v", next.requests[0].Messages)
	}
	if res, err := engine.runAgentWith(ctx, r.ID, &threadProvider{}, AgentOptions{Input: "once more", MaxSteps: 2}); err != nil || res.Status != "completed" {
		t.Fatalf("later run of the projected thread %+v %v", res, err)
	}
}

func TestAutomaticShakeOnProjectedReader(t *testing.T) {
	for _, reopen := range []bool{false, true} {
		name := "acknowledged"
		if reopen {
			name = "revoked again after answer"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			useGlobalConfig(t, modelConfig(`"title":{"enabled":false},"compaction":{"thresholdPercent":45,"keepRecentTokens":1024,"methodOrder":["shake","trim"]}`))
			e := openTestEngine(t)
			source := newTestSession(t, e, "source-private-text")
			ref := bindRef(e, "c", &threadProvider{})
			if res, err := e.RunAgent(ctx, source.ID, AgentOptions{ModelRef: ref, Input: "source-private-text", MaxSteps: 2}); err != nil || res.Status != "completed" {
				t.Fatalf("source run: %s %v", res.Status, err)
			}
			r := newTestSession(t, e, "continue without withdrawn material")
			// A prior, unrelated receipt must have a recorded answer: a bare
			// assistant fixture would isolate the reader for incomplete lineage.
			seq, err := e.store.AppendMessage(ctx, r.ID, "user", protocol.Message{Role: "user", Content: "read record"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: r.ID, RequestID: "previous", Purpose: session.PurposeMain, FirstSeq: &seq, LastSeq: &seq, LineageComplete: true}); err != nil {
				t.Fatal(err)
			}
			if _, err = e.store.AppendAnswered(ctx, r.ID, "previous", toolCalls(tc("record", "read_file", `{"path":"record.go"}`)).Message); err != nil {
				t.Fatal(err)
			}
			body := `{"path":"record.go","content":"` + strings.Repeat("original-record ", 5300) + `"}`
			receipt, _, err := e.store.CommitToolResult(ctx, session.ToolCommit{SessionID: r.ID, Message: protocol.Message{Role: "tool", Name: "read_file", ToolCallID: "record", Content: body}})
			if err != nil {
				t.Fatal(err)
			}
			// Stop immediately after the read, before any answer can expose it.
			bindRef(e, "c", &threadProvider{responses: []protocol.ProviderResponse{toolCalls(tc("source", "read_thread", `{"id":"`+source.ID+`"}`))}})
			if first, err := e.RunAgent(ctx, r.ID, AgentOptions{ModelRef: ref, Input: "read thread", MaxSteps: 1}); first.Status != "interrupted" {
				t.Fatalf("expected interruption after the read: %s %v", first.Status, err)
			}
			if _, err = e.store.RevokeSession(ctx, source.ID, "user_revoked"); err != nil {
				t.Fatal(err)
			}
			if p, err := e.store.Projection(ctx, r.ID); err != nil || !p.Open || p.Isolated != "" || len(p.Withheld) != 1 {
				t.Fatalf("expected a projectable reader: %+v %v", p, err)
			}
			next := &threadProvider{}
			bindRef(e, "c", next)
			committed := 0
			res, err := e.RunAgent(ctx, r.ID, AgentOptions{ModelRef: ref, Input: "continue", Interactive: true, MaxSteps: 2, OnDelta: func(d protocol.StreamDelta) {
				if !d.Committed {
					return
				}
				committed++
				if reopen {
					// Serialize a second fence between AppendAnswered and the
					// shake transaction, without cancelling the run context.
					if _, err := e.store.RevokeSession(ctx, source.ID, "user_revoked"); err != nil {
						t.Error(err)
					}
				}
			}})
			if committed != 1 || len(next.requests) != 1 || lastToolResult(next.requests[0], "source") != window.WithheldContent || !strings.Contains(lastToolResult(next.requests[0], "record"), "omittedBytes") {
				t.Fatalf("expected one accepted, shaken and withheld request: commits=%d requests=%d status=%s err=%v", committed, len(next.requests), res.Status, err)
			}
			state, loadErr := e.loadTaskState(ctx, r.ID)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if reopen {
				if !errors.Is(err, session.ErrFenced) || res.Status != "failed" || state.ShakeBeforeSeq != 0 {
					t.Fatalf("reopened fence: status=%s shake=%d err=%v", res.Status, state.ShakeBeforeSeq, err)
				}
				return
			}
			if err != nil || res.Status != "completed" || state.ShakeBeforeSeq <= receipt || state.WindowStartSeq != 0 {
				t.Fatalf("projected continuation: status=%s shake=%d floor=%d err=%v", res.Status, state.ShakeBeforeSeq, state.WindowStartSeq, err)
			}
			state.ShakeBeforeSeq++
			state.WindowStartSeq++
			if _, err := e.putTaskState(ctx, r.ID, taskstate.ReasonContextCompact, state, 0, nil); !errors.Is(err, session.ErrFenced) {
				t.Fatalf("manual compact admitted on a withdrawn reader: %v", err)
			}
			if _, err := e.putTaskState(ctx, r.ID, taskstate.ReasonAutomaticShake, state, 0, nil); !errors.Is(err, session.ErrInvalid) {
				t.Fatalf("automatic shake admitted a manual floor change: %v", err)
			}
		})
	}
}
