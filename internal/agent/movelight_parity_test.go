package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// This fixture also runs via -overlay on the pre-Light tree. Compare the
// actual request streams without pinning a mutable catalog in a golden file.
func TestMoveLightDisabledBaseline(t *testing.T) {
	store := &probeHistory{memoryStore: envStore("off-parity")}
	for i := range 160 {
		store.exchange("read_file", fmt.Sprint(i, strings.Repeat("ab ", 350)))
	}
	from := store.exchange("read_file", strings.Repeat("refuted ", 9000))
	store.marks = session.ContextState{Revision: 3, Folds: []session.ContextMark{{Revision: 3, Kind: "fold", From: from, Through: from + 1, Anchor: "frozen B1"}}}
	store.messages = append(store.messages, protocol.Message{Role: "user", Content: "continue with B2"})
	provider := &scriptedProvider{}
	for i := range 3 {
		provider.responses = append(provider.responses, protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(fmt.Sprint("b2-", i), "apply_patch", `{"patches":[{"path":"pkg/bar.go"}]}`)}}, Echo: protocol.NewEcho("test", []byte("signed"), 6).BoundToPrefix()})
	}
	provider.responses = append(provider.responses, answerOf("done"))
	models := testModels(provider)
	m := models[testRef]
	m.Context, m.Output = 40000, 2048
	models[testRef] = m
	reads := 0
	loop := Loop{Store: store, Models: models, Tools: fakeTools{}, ObserveValidity: func(_ context.Context, _ string, _ int64) (validity.Observation, error) {
		reads++
		return validity.Observation{Text: fmt.Sprintf("validity snapshot %d", reads), Watch: true}, nil
	}}
	if _, err := loop.Run(t.Context(), store.state.ID, Options{Session: testRef, Resumed: true, Interactive: true, MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	if len(provider.seen) != 4 || reads != 2 || *store.requests[0].FirstSeq <= 0 {
		t.Fatalf("incomplete trace: requests=%d, validity reads=%d", len(provider.seen), reads)
	}
	h := sha256.New()
	for i, req := range provider.seen {
		fold, valid := false, false
		for j, m := range req.Messages {
			if m.Content == "frozen B1" {
				fold = true
			}
			if strings.HasPrefix(m.Content, "validity snapshot ") {
				valid = true
			}
			if strings.Contains(m.Content, "[Light]") || strings.Contains(m.Content, "refuted refuted") {
				t.Fatalf("unexpected recall at %d/%d", i, j)
			}
		}
		if !fold || !valid {
			t.Fatalf("missing fold or observation at %d", i)
		}
		writeParityRequest(t, h, req)
	}
	t.Logf("disabled provider request trace: %x", h.Sum(nil))
}

// A route or aperture change can lower U without moving the physical start.
// Validity-only mode must preserve the already signed bytes in that case.
func TestMoveLightDisabledHeldShrink(t *testing.T) {
	r := &run{spend: &Spend{}}
	p := candidateProjection{UsableInput: 1000000, Window: window.Result{FirstSeq: 1, LastSeq: 1, Seqs: []int64{1}, Messages: []protocol.Message{{Role: "user", Content: "continue"}}}}
	p.view = r.view.forWindow(p.Window)
	l := Loop{ObserveValidity: func(context.Context, string, int64) (validity.Observation, error) {
		return validity.Observation{Text: strings.Repeat("old ", 3200)}, nil
	}}
	if err := l.observeView(t.Context(), "s", r, &p); err != nil {
		t.Fatal(err)
	}
	if p.view.tokens <= 1536 || !p.fitsView(r, Options{}, Model{}) {
		t.Fatalf("expected a held view above the small-window quota: %d", p.view.tokens)
	}
	r.view = p.view
	p.UsableInput = 60000
	p.view = r.view.forWindow(p.Window)
	if !p.fitsView(r, Options{}, Model{}) {
		t.Fatal("shrinking the append quota evicted the unchanged signed prefix")
	}
	wire, _ := p.view.wire(p.Window, nil)
	if len(wire) != 2 || wire[1].Content != strings.Repeat("old ", 3200) {
		t.Fatal("lost held correction")
	}
}

func writeParityRequest(t *testing.T, h hash.Hash, req protocol.ProviderRequest) {
	t.Helper()
	if err := json.NewEncoder(h).Encode(req); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(h, "%q:%q:%t:%t:%d\n", req.ServiceTier, req.CacheAffinity, req.DisablePromptCache, req.OmitCacheRetention, len(req.Echo))
	for _, echo := range req.Echo {
		fmt.Fprintf(h, "%t/%t;", echo.IsZero(), echo.PrefixBound())
	}
}
