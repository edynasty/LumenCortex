package provider_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func pixelPNG(t *testing.T, pixel byte) protocol.Image {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 1, 1))
	img.Pix[0] = pixel
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return protocol.Image{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
}

func TestProviderImageWire(t *testing.T) {
	black, white := pixelPNG(t, 0), pixelPNG(t, 255)
	for _, tc := range []struct {
		pkg, response, messages string
		echo                    protocol.Echo
	}{
		{
			pkg:      config.PackageOpenAICompatible,
			response: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
			echo:     protocol.NewEcho(config.ReasoningEchoContent, []byte("opaque"), 1),
			messages: `[
				{"role":"user","content":"preface"},
				{"role":"user","content":[
					{"type":"text","text":"compare"},
					{"type":"image_url","image_url":{"url":"data:image/png;base64,%[1]s"}},
					{"type":"image_url","image_url":{"url":"data:image/png;base64,%[2]s"}}
				]},
				{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},
				{"role":"tool","tool_call_id":"c1","content":"result"},
				{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,%[1]s"}}]}
			]`,
		},
		{
			pkg:      config.PackageAnthropicMessages,
			response: `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`,
			echo:     protocol.NewEcho("anthropic-thinking", []byte(`[{"type":"redacted_thinking","data":"opaque"}]`), 1),
			messages: `[
				{"role":"user","content":[
					{"type":"text","text":"preface"},
					{"type":"text","text":"compare"},
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"%[1]s"}},
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"%[2]s"},"cache_control":{"type":"ephemeral","ttl":"1h"}}
				]},
				{"role":"assistant","content":[
					{"type":"redacted_thinking","data":"opaque"},
					{"type":"tool_use","id":"c1","name":"read","input":{}}
				]},
				{"role":"user","content":[
					{"type":"tool_result","tool_use_id":"c1","content":"result"},
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"%[1]s"},"cache_control":{"type":"ephemeral","ttl":"1h"}}
				]}
			]`,
		},
	} {
		t.Run(tc.pkg, func(t *testing.T) {
			var want any
			if err := json.Unmarshal([]byte(fmt.Sprintf(tc.messages, black.Data, white.Data)), &want); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages any `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				} else if !reflect.DeepEqual(body.Messages, want) {
					t.Errorf("wire messages = %#v, want %#v", body.Messages, want)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			model := config.ResolvedModel{Package: tc.pkg, ModelID: "m", BaseURL: server.URL, ReasoningEcho: config.ReasoningEchoContent}
			if tc.pkg == config.PackageAnthropicMessages {
				model.PromptCache = "1h"
			}
			p, err := provider.FromModel(model, provider.Options{DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.Complete(t.Context(), protocol.ProviderRequest{
				Messages: []protocol.Message{
					{Role: "user", Content: "preface"},
					{Role: "user", Content: "compare", Images: []protocol.Image{black, white}},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "read"}}},
					{Role: "tool", ToolCallID: "c1", Content: "result"},
					// A real image-only user follow-up, not a synthetic tool image: Chat must drop the prior turn's echo.
					{Role: "user", Images: []protocol.Image{black}},
				},
				Echo: []protocol.Echo{{}, tc.echo, tc.echo},
			})
			if err != nil || resp.Message.Content != "ok" {
				t.Fatalf("completion = %q, err = %v", resp.Message.Content, err)
			}
		})
	}
}

func TestProviderRejectsInvalidImagesBeforeSend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid image request reached HTTP server")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	valid := pixelPNG(t, 0)
	for _, pkg := range []string{config.PackageOpenAICompatible, config.PackageAnthropicMessages} {
		t.Run(pkg, func(t *testing.T) {
			p, err := provider.FromModel(config.ResolvedModel{Package: pkg, ModelID: "m", BaseURL: server.URL}, provider.Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				role  string
				image protocol.Image
			}{
				{"user", protocol.Image{MIMEType: "image/png", Data: "invalid-base64!"}},
				{"user", protocol.Image{MIMEType: "text/plain", Data: valid.Data}},
				{"system", valid}, {"assistant", valid}, {"tool", valid},
			} {
				_, err := p.Complete(t.Context(), protocol.ProviderRequest{Messages: []protocol.Message{
					{Role: "user", Content: "start", Images: []protocol.Image{valid}},
					{Role: tc.role, Content: "next", Images: []protocol.Image{tc.image}},
				}})
				var pe *protocol.ProviderError
				if !errors.As(err, &pe) || pe.Class != protocol.ClassBadRequest || !pe.PreSend || strings.Contains(err.Error(), tc.image.Data) {
					t.Errorf("%s %s: expected an unsent bad request without image data, got %v", tc.role, tc.image.MIMEType, err)
				}
			}
		})
	}
}
