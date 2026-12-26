package runtime

import (
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestVisionInputAdmissionAndPersistedModalities(t *testing.T) {
	cfg := strings.Replace(modelConfig(`"failover":["test/c"]`), `"modelID": "c"`, `"modelID":"c","modalities":{"input":["text","image"]}`, 1)
	useGlobalConfig(t, cfg)
	e := openTestEngine(t)
	text, vision := &answering{final: "should not run"}, &answering{final: "saw the image"}
	bindRef(e, "a", text)
	bindRef(e, "c", vision)
	img := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	bad := []protocol.Image{{MIMEType: "image/jpeg", Data: img.Data}}
	ctx := t.Context()
	if _, err := e.NewSession(ctx, SessionOptions{Goal: "bad", Images: bad}); err == nil {
		t.Fatal("admitted mismatched MIME type")
	}
	h, err := e.NewSession(ctx, SessionOptions{Goal: "image", Images: []protocol.Image{img}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Images: bad}); err == nil {
		t.Fatal("admitted invalid follow-up")
	}
	if rows, err := e.store.RecentMessages(ctx, h.ID, 10); err != nil || len(rows) != 1 {
		t.Fatalf("rejected input changed history: %d %v", len(rows), err)
	}
	for i, in := range []AgentOptions{{Interactive: true}, {Interactive: true, Input: "describe it again"}, {Interactive: true, Images: []protocol.Image{img}}} {
		result, err := e.RunAgent(ctx, h.ID, in)
		if err != nil || result.Final != vision.final || text.calls.Load() != 0 {
			t.Fatalf("turn %d: result=%+v err=%v text=%d", i, result, err, text.calls.Load())
		}
		count := 0
		for _, m := range vision.last.Load().(protocol.ProviderRequest).Messages {
			for _, attachment := range m.Images {
				if m.Role != "user" || attachment != img || m.Content != "" {
					t.Fatal("image-only message identity changed")
				}
				count++
			}
		}
		if count != []int{1, 1, 2}[i] {
			t.Fatalf("turn %d: %d images", i, count)
		}
	}
	turn, err := e.readAutoTurn(ctx, h.ID, "")
	if err != nil || turn.prevUser != imageOnlyLabel {
		t.Fatalf("image-only auto evidence: %+v %v", turn, err)
	}
	useGlobalConfig(t, modelConfig(""))
	_, err = e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Input: "follow up"})
	if !errors.Is(err, agent.ErrImageUnsupported) || text.calls.Load() != 0 {
		t.Fatalf("image history sent to text route: %v, %d calls", err, text.calls.Load())
	}
}
