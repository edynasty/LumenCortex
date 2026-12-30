package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func imageInput() protocol.Message {
	return protocol.Message{Role: "user", Images: []protocol.Image{{
		MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
	}}}
}

func imageModel(ref config.ModelRef, p protocol.Provider) Model {
	m := testModel(ref, p)
	m.InputModalities = []string{"text", "image"}
	return m
}

func imageHistory() []protocol.Message {
	return []protocol.Message{imageInput(), {Role: "assistant", Content: "A dot."}, {Role: "user", Content: "What color?"}}
}

func assertImageSent(t *testing.T, req protocol.ProviderRequest) {
	t.Helper()
	var count int
	for _, msg := range req.Messages {
		if len(msg.Images) != 0 {
			if msg.Role != "user" || msg.Content != "" || !slices.Equal(msg.Images, imageInput().Images) {
				t.Fatal("image-only input changed")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d image messages, want one", count)
	}
}

func TestImageRoutingDespiteTextWindowOverflow(t *testing.T) {
	const vision config.ModelRef = "test/vision"
	history := imageHistory()
	history[2].Content = strings.Repeat("x", 22500)
	for name, messages := range map[string][]protocol.Message{
		"current": {imageInput(), {Role: "user", Origin: protocol.OriginResume, Content: "Resume."}},
		"history": history,
	} {
		t.Run(name, func(t *testing.T) {
			store := newState(name)
			store.messages = messages
			store.seed(t, nil, nil)
			text, camera := &scriptedProvider{}, &scriptedProvider{responses: []protocol.ProviderResponse{answer("received")}}
			primary, fallback := testModel(testRef, text), imageModel(vision, camera)
			// A larger nominal context but less input room. Ordinary capacity
			// failover would skip the smaller, usable vision model.
			primary.Context, primary.Output = 33000, 24500
			fallback.Context, fallback.Output = 32000, 2048
			loop := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{testRef: primary, vision: fallback}}
			res, err := loop.Run(t.Context(), name, Options{Session: testRef, Failover: []config.ModelRef{vision}, MaxSteps: 1, Interactive: true})
			if err != nil || res.Final != "received" || len(text.seen) != 0 || len(camera.seen) != 1 || store.admissions != 1 {
				t.Fatalf("result=%+v err=%v text=%d vision=%d admissions=%d", res, err, len(text.seen), len(camera.seen), store.admissions)
			}
			assertImageSent(t, camera.seen[0])
			replayAll(t, store)
		})
	}
}

func TestImageUnsupportedBeforeAdmission(t *testing.T) {
	for name, messages := range map[string][]protocol.Message{"current": {imageInput()}, "history": imageHistory()} {
		t.Run(name, func(t *testing.T) {
			store := newState(name)
			store.messages = messages
			store.seed(t, nil, nil)
			text := &scriptedProvider{}
			loop := Loop{Store: store, Tools: fakeTools{}, Models: testModels(text)}
			res, err := loop.Run(t.Context(), name, Options{Session: testRef, MaxSteps: 1})
			if !errors.Is(err, ErrImageUnsupported) || res.Status != StatusFailed || store.cause["kind"] != KindConfig || len(text.seen) != 0 || store.admissions != 0 || res.Spend.ModelRequests != 0 {
				t.Fatalf("result=%+v err=%v calls=%d admissions=%d", res, err, len(text.seen), store.admissions)
			}
		})
	}
}

func TestImageFailureEventsKeepOnlyStructuredDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		kind            string
		status          int
		class           protocol.ErrorClass
		reason, failure protocol.Reason
	}{
		{"idle", 0, protocol.ClassAvailability, protocol.ReasonTimeout, "idle"},
		{"request", 0, protocol.ClassAvailability, protocol.ReasonTimeout, "request"},
		{"", 408, protocol.ClassAvailability, protocol.ReasonTimeout, protocol.ReasonTimeout},
		{"", 400, protocol.ClassBadRequest, "", ""},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.kind, tc.status), func(t *testing.T) {
			store := newState("private")
			store.messages = imageHistory()
			store.seed(t, nil, nil)
			secrets := []string{store.messages[0].Images[0].Data, store.messages[2].Content, "https://user:private@invalid.test", "upstream-raw-body"}
			p := &flakyProvider{script: []any{&protocol.ProviderError{Class: tc.class, Status: tc.status,
				Reason: tc.reason, TimeoutKind: tc.kind, Err: errors.New(strings.Join(secrets, " "))}}}
			events := &eventLog{}
			loop := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{testRef: imageModel(testRef, p)}, Emit: events.emit}
			_, err := loop.Run(t.Context(), "private", Options{Session: testRef, MaxSteps: 1, Interactive: true})
			if err == nil || len(p.seen) != 1 {
				t.Fatalf("expected one failed dispatch, got %d", len(p.seen))
			}
			assertImageSent(t, p.seen[0])
			kinds := []string{"provider.failover"}
			if tc.class == protocol.ClassAvailability {
				kinds = append(kinds, "provider.retry_stopped")
			}
			for _, kind := range kinds {
				got := events.of(kind)
				if len(got) != 1 || got[0]["class"] != tc.class || got[0]["status"] != tc.status || got[0]["failure"] != tc.failure {
					t.Fatalf("%s lost failure metadata", kind)
				}
				out := fmt.Sprint(got, err, store.cause)
				for _, s := range secrets {
					if strings.Contains(out, s) {
						t.Fatalf("%s exposed request or response data", kind)
					}
				}
			}
		})
	}
}

func TestImageHistoryFailoverAndRecovery(t *testing.T) {
	const first, second, textRef = config.ModelRef("test/first"), config.ModelRef("test/second"), config.ModelRef("test/text")
	for _, recoverFirst := range []bool{false, true} {
		name := "failover"
		if recoverFirst {
			name = "recovery"
		}
		t.Run(name, func(t *testing.T) {
			store := newState(name)
			store.messages = imageHistory()
			store.seed(t, nil, nil)
			text := &scriptedProvider{responses: []protocol.ProviderResponse{answer("unexpected")}}
			unavailable := &rejectingProvider{class: protocol.ClassAvailability}
			unavailable.responses = []protocol.ProviderResponse{answer("recovered")}
			fallback := &scriptedProvider{responses: []protocol.ProviderResponse{answer("fallback")}}
			models := map[config.ModelRef]Model{
				testRef: testModel(testRef, text), first: imageModel(first, unavailable),
				textRef: testModel(textRef, text), second: imageModel(second, fallback),
			}
			opts := Options{Session: testRef, Failover: []config.ModelRef{first, textRef}, MaxSteps: 1, Interactive: true}
			if recoverFirst {
				opts.Recovery = Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxRetries: 1}
			} else {
				opts.Failover = append(opts.Failover, second)
			}
			loop := Loop{Store: store, Tools: fakeTools{}, Models: models}
			res, err := loop.Run(t.Context(), name, opts)
			if err != nil || len(text.seen) != 0 || store.admissions != 2 || res.Spend.ModelRequests != 2 {
				t.Fatalf("result=%+v err=%v text=%d admissions=%d", res, err, len(text.seen), store.admissions)
			}
			if recoverFirst && (res.Final != "recovered" || len(unavailable.seen) != 2) || !recoverFirst && (res.Final != "fallback" || len(unavailable.seen) != 1 || len(fallback.seen) != 1) {
				t.Fatalf("final=%q first=%d second=%d", res.Final, len(unavailable.seen), len(fallback.seen))
			}
			for _, req := range slices.Concat(unavailable.seen, fallback.seen) {
				assertImageSent(t, req)
			}
			replayAll(t, store)
		})
	}
}

// Bind the answer to the current run so SQLite clears its pending recovery.
type imageRecoveryStore struct {
	realSQLiteAgentStore
	owner session.RunOwner
}

func (s imageRecoveryStore) AppendAnswered(ctx context.Context, _ string, requestID string, msg protocol.Message, displayThought string, usage *protocol.Usage) (int64, error) {
	return s.s.AppendAnsweredForRun(ctx, s.owner, requestID, msg, displayThought, usage)
}

func TestImageHistoryResumesPendingRecovery(t *testing.T) {
	ctx := t.Context()
	db, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const id = "image-recovery"
	const vision config.ModelRef = "test/vision"
	if err := db.Create(ctx, session.Session{ID: id, Goal: "describe the image", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	text := &scriptedProvider{}
	camera := &rejectingProvider{class: protocol.ClassAvailability}
	camera.responses = []protocol.ProviderResponse{answer("recovered")}
	models := map[config.ModelRef]Model{testRef: testModel(testRef, text), vision: imageModel(vision, camera)}
	history := imageHistory()
	limit := 1
	for _, runID := range []string{"first", "resume"} {
		start := session.RunStart{RunID: runID, RetryLimit: &limit}
		if runID == "first" {
			start.Input = &history[0]
		}
		started, _, err := db.BeginRun(ctx, id, start)
		if err != nil {
			t.Fatal(err)
		}
		owner := session.RunOwner{SessionID: id, RunID: runID, Epoch: started.RunEpoch}
		store := imageRecoveryStore{realSQLiteAgentStore{s: db}, owner}
		opts := Options{Session: testRef, Failover: []config.ModelRef{vision}, MaxSteps: 1, Interactive: true,
			RunID: runID, RecoveryOwner: owner, RecoveryState: started.Retry}
		if runID == "first" {
			for _, msg := range history[1:] {
				if _, _, err := store.AppendMessage(ctx, id, msg, nil); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			if started.Retry == nil || !started.Retry.Pending || started.Retry.Used != 0 {
				t.Fatalf("expected an uncharged pending retry, got %+v", started.Retry)
			}
			opts.Recovery = Recovery{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}
		}
		loop := Loop{Store: store, Tools: fakeTools{}, Models: models}
		res, err := loop.Run(ctx, id, opts)
		if runID == "first" {
			if err == nil || res.Status != StatusInterrupted || len(camera.seen) != 1 {
				t.Fatalf("first: result=%+v err=%v vision=%d", res, err, len(camera.seen))
			}
		} else if err != nil || res.Final != "recovered" || len(camera.seen) != 2 || res.Spend.ModelRequests != 1 {
			t.Fatalf("resume: result=%+v err=%v vision=%d", res, err, len(camera.seen))
		}
	}
	got, err := db.Get(ctx, id)
	if err != nil || got.Retry == nil || got.Retry.Used != 1 || got.Retry.Pending || len(text.seen) != 0 {
		t.Fatalf("retry=%+v err=%v text=%d", got.Retry, err, len(text.seen))
	}
	assertImageSent(t, camera.seen[1])
}

func TestImageFloorDistinctFromOptionalHistory(t *testing.T) {
	for _, answered := range []bool{false, true} {
		store := newState("floor")
		store.messages = []protocol.Message{imageInput()}
		if answered {
			store.messages = append(store.messages, protocol.Message{Role: "assistant", Content: "noted"})
		}
		// A trailing row too large to keep alongside the image, then a notice
		// that fits alone. An unanswered image must not disappear behind it.
		store.messages = append(store.messages, protocol.Message{Role: "user", Content: strings.Repeat("x", 30000)}, protocol.Message{Role: "user", Origin: protocol.OriginResume, Content: "Resume."})
		store.seed(t, nil, nil)
		p := &scriptedProvider{responses: []protocol.ProviderResponse{answer("done")}}
		m := testModel(testRef, p)
		if !answered {
			m = imageModel(testRef, p)
		}
		m.Context, m.Output = 8000, 512
		loop := Loop{Store: store, Tools: fakeTools{}, Models: map[config.ModelRef]Model{testRef: m}}
		res, err := loop.Run(t.Context(), "floor", Options{Session: testRef, MaxSteps: 1, Interactive: true})
		if !answered {
			if !errors.Is(err, window.ErrOverflow) || len(p.seen) != 0 {
				t.Fatalf("unanswered input dropped: err=%v calls=%d", err, len(p.seen))
			}
		} else if err != nil || res.Final != "done" || len(p.seen) != 1 || hasImages(p.seen[0].Messages) {
			t.Fatalf("history outside the window blocked text: result=%+v err=%v", res, err)
		}
	}
}
