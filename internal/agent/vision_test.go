package agent

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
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
