package runtime

import (
	"errors"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestVisionFallbackGroup(t *testing.T) {
	for _, mode := range []string{"fallback", "short", "direct"} {
		t.Run(mode, func(t *testing.T) {
			cfg := strings.Replace(modelConfig(`"roles":{"vision":"test/c"}`), `"modelID": "c"`, `"modelID":"c","modalities":{"input":["text","image"]}`, 1)
			cfg = strings.ReplaceAll(cfg, `"context": 8000`, `"context": 64000`)
			if mode == "direct" {
				cfg = strings.Replace(cfg, `"modelID": "a"`, `"modelID":"a","modalities":{"input":["text","image"]}`, 1)
			}
			useGlobalConfig(t, cfg)
			e := openTestEngine(t)
			main, vision := &answering{final: "main response"}, &answering{final: "unique vision caption"}
			bindRef(e, "a", main)
			bindRef(e, "c", vision)
			img := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
			ctx := t.Context()
			h, err := e.NewSession(ctx, SessionOptions{Goal: "vision", Images: []protocol.Image{img, img, img, img}})
			if err != nil {
				t.Fatal(err)
			}
			max := 1
			if mode == "fallback" {
				max = 5
			}
			_, err = e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true, Budget: &config.Budget{MaxModelRequests: max}})
			if mode == "short" {
				if err == nil || main.calls.Load() != 0 || vision.calls.Load() != 0 {
					t.Fatal("partially dispatched", err)
				}
				return
			}
			if err != nil || main.calls.Load() != 1 {
				t.Fatal("main", err, main.calls.Load())
			}
			n := 0
			for _, m := range main.last.Load().(protocol.ProviderRequest).Messages {
				if mode == "fallback" && len(m.Images) > 0 {
					t.Fatal("pixels sent to text route")
				}
				n += strings.Count(m.Content, vision.final)
			}
			if mode == "direct" && vision.calls.Load() != 0 || mode == "fallback" && (vision.calls.Load() != 4 || n != 4) {
				t.Fatal("wrong group", vision.calls.Load(), n)
			}
		})
	}
}

func TestVisionFailureStopsWithoutCaption(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(map[bool]string{true: "notSent", false: "unknown"}[before], func(t *testing.T) {
			cfg := strings.Replace(modelConfig(`"roles":{"vision":"test/c"}`), `"modelID": "c"`, `"modelID":"c","modalities":{"input":["text","image"]}`, 1)
			useGlobalConfig(t, cfg)
			e := openTestEngine(t)
			main := &answering{final: "not reached"}
			bindRef(e, "a", main)
			bindRef(e, "c", failing(&protocol.ProviderError{Class: protocol.ClassBadRequest, Err: errors.New("private provider detail"), PreSend: before}))
			img := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
			ctx := t.Context()
			h, err := e.NewSession(ctx, SessionOptions{Goal: "describe", Images: []protocol.Image{img}})
			if err != nil {
				t.Fatal(err)
			}
			result, err := e.RunAgent(ctx, h.ID, AgentOptions{Interactive: true})
			if err == nil || strings.Contains(err.Error(), "private provider detail") || main.calls.Load() != 0 {
				t.Fatal("unconfirmed vision", err)
			}
			if (result.Spend.ModelRequests == 0) != before {
				t.Fatal("wrong charge", result.Spend)
			}
			d, _ := session.ImageDigest(img)
			p := session.AttachmentProof{Ref: session.AttachmentRef(h.ID, 0, 0, d)}
			if hash, text, err := e.store.VisionCaption(ctx, p); err != nil || hash != "" || text != "" {
				t.Fatal("unconfirmed caption", err)
			}
		})
	}
}
