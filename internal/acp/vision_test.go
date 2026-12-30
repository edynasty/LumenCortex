package acp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

const pngData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
const visionConfig = `{"model":"local/m","failover":["local/vision"],"providers":{"local":{"models":{"m":{},"vision":{"modalities":{"input":["text","image"]}}}}}}`

func TestImageCapabilityAndPromptHistory(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		count := 0
		for _, msg := range req.Messages {
			for _, image := range msg.Images {
				if image.Data != pngData || image.MIMEType != "image/png" || msg.Role != "user" {
					t.Error("changed image")
				}
				count++
			}
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: fmt.Sprintf("saw %d images", count)}}
	})
	pic := `{"type":"image","mimeType":"image/png","data":"` + pngData + `"}`
	denied := p.newSession(`[]`)
	p.ask(denied, pic)
	p.read(`"code":-32602`)
	p.send(`{"jsonrpc":"2.0","id":4,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	setConfig(t, visionConfig)
	p.send(`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{"protocolVersion":1}}`)
	p.read(`"image":true`)
	id := p.newSession(`[]`)
	p.ask(id, pic)
	if got := p.finish("end_turn"); !strings.Contains(got, "saw 1 images") || strings.Contains(got, pngData) {
		t.Fatalf("initial attachment: %s", got)
	}
	p.ask(id, `{"type":"text","text":"compare"},{"type":"resource","resource":{"uri":"memory:img","mimeType":"image/png","blob":"`+pngData+`"}}`)
	if got := p.finish("end_turn"); !strings.Contains(got, "saw 2 images") {
		t.Fatalf("follow-up attachment: %s", got)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":6,"method":"session/load","params":{"cwd":%q,"sessionId":%q,"mcpServers":[]}}`, p.cwd, id))
	summaries := 0
	for {
		f := p.read(`"jsonrpc":"2.0"`)
		if f.Method != "session/update" {
			if string(f.ID) != "6" || len(f.Error) != 0 {
				t.Fatal("load failed")
			}
			break
		}
		if strings.Contains(string(f.Params), pngData) {
			t.Error("replayed raw attachment")
		}
		if strings.Contains(string(f.Params), "[Image attachment: image/png]") {
			summaries++
		}
	}
	p.read("available_commands_update")
	if summaries != 2 {
		t.Fatalf("replayed %d attachments", summaries)
	}
}

func TestPromptNormalizesImagesAndResources(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 1600, 20))); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(raw.Bytes())
	got, err := parsePrompt([]json.RawMessage{
		json.RawMessage(`{"type":"image","mimeType":"image/png","data":"` + data + `"}`),
		json.RawMessage(`{"type":"text","text":"compare"}`),
		json.RawMessage(`{"type":"resource","resource":{"uri":"memory:img","mimeType":"image/png","blob":"` + data + `"}}`),
	})
	if err != nil || got.text != "compare" || len(got.images) != 2 {
		t.Fatalf("mixed prompt: %v", err)
	}
	for _, img := range got.images {
		if w, h := img.BudgetDimensions(); w != 1568 || h != 20 || img.MIMEType != "image/jpeg" {
			t.Fatalf("prompt retained original attachment: %s %dx%d", img.MIMEType, w, h)
		}
	}
}

func TestMixedImageBlocksShareOneAttachmentLimit(t *testing.T) {
	var parts []json.RawMessage
	for i := 0; i < 4; i++ {
		parts = append(parts, json.RawMessage(`{"type":"image","mimeType":"image/png","data":"`+pngData+`"}`))
	}
	parts = append(parts, json.RawMessage(`{"type":"resource","resource":{"uri":"inline:data","mimeType":"image/png","blob":"`+pngData+`"}}`))
	if _, err := parsePrompt(parts); err == nil {
		t.Fatal("mixed resources bypassed count limit")
	}
}
