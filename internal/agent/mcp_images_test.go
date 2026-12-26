package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// A real tools/call response, large enough that treating the PNG as text would
// exceed both the native result limit and this model's entire context.
func screenshotTools(t *testing.T) (*toolset.Set, protocol.Image) {
	t.Helper()
	canvas := image.NewGray(image.Rect(0, 0, 512, 512))
	_, _ = rand.NewChaCha8([32]byte{}).Read(canvas.Pix)
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatal(err)
	}
	img := protocol.Image{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "screenshot-session")
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "s", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "read", "inputSchema": map[string]string{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]string{"type": "image", "mimeType": img.MIMEType, "data": img.Data}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	reg, err := mcp.NewLayeredRegistry(root, "", filepath.Join(root, ".lumencortex", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	reg.SetProjectTrust(func() bool { return true })
	if err := reg.UpsertScope(mcp.ScopeProject, mcp.Config{
		ID: "s", Transport: mcp.TransportHTTP, URL: server.URL + "/mcp", ProtocolMode: mcp.ModeLegacy,
		Tools: map[string]mcp.ToolConfig{"read": {Permission: mcp.PermissionRead}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.RefreshTools(t.Context(), "s", root); err != nil {
		t.Fatal(err)
	}
	set, err := toolset.New(toolset.Options{Workspace: root, Policy: toolset.PolicyReadOnly, MCP: reg, SessionID: "capture"})
	if err != nil {
		t.Fatal(err)
	}
	return set, img
}

func TestMCPImageProjectionIsLiveAndBudgeted(t *testing.T) {
	tools, img := screenshotTools(t)
	for _, vision := range []bool{true, false} {
		name := "text"
		if vision {
			name = "vision"
		}
		t.Run(name, func(t *testing.T) {
			store := envStore("capture")
			hooks, _ := verify.NewRegistry(verify.Version)
			seen := make(chan bool, 1)
			if err := hooks.Register(&lifecycleTestHook{id: "privacy", version: 1, events: []verify.Event{verify.EventAfterToolCall},
				run: func(_ context.Context, req verify.Request) (verify.Result, error) {
					seen <- req.ToolResult != nil && len(req.ToolResult.Images) == 0 && !strings.Contains(req.ToolResult.Content, img.Data[:64])
					return verify.Result{Decision: verify.DecisionContinue}, nil
				}}); err != nil {
				t.Fatal(err)
			}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("screen", "mcp__s__read", `{}`)), answerOf("done")}}
			m := testModel(testRef, p)
			if vision {
				m = imageModel(testRef, p)
			}
			m.Context, m.Output = 32000, 2048
			loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: tools, Hooks: hooks,
				Emit: func(e Event) {
					if b, err := json.Marshal(e); err != nil || bytes.Contains(b, []byte(img.Data[:64])) {
						t.Errorf("unsafe event %s", e.Type)
					}
				}}
			res, err := loop.Run(t.Context(), "capture", Options{Session: testRef, MaxSteps: 2, RunID: "run", ToolAllowlist: []string{"mcp__s__read"}})
			if err != nil || res.Final != "done" || len(p.seen) != 2 {
				t.Fatalf("completion failed: %v", err)
			}
			rows := toolRows(p.seen[1].Messages)
			durable := toolRows(store.messages)
			if len(rows) != 1 || len(durable) != 1 || rows[0].ToolCallID != "screen" || !strings.Contains(rows[0].Content, img.MIMEType) || rows[0].Content != durable[0].Content {
				t.Fatal("missing corresponding screenshot summary")
			}
			if len(seen) != 1 || !<-seen || len(durable[0].Images) != 0 || strings.Contains(durable[0].Content, img.Data[:64]) {
				t.Fatal("hook or transcript received image bytes")
			}
			steps := replayAll(t, store)
			if raw, err := json.Marshal(steps); err != nil || bytes.Contains(raw, []byte(img.Data[:64])) {
				t.Fatal("unsafe step record")
			}
			if vision {
				if !slices.Equal(rows[0].Images, []protocol.Image{img}) {
					t.Fatal("missing live PNG")
				}
				// The ledger must include the labelled image projection, not its transport bytes.
				cost := window.Estimate(protocol.MCPImageMessage("screen", rows[0].Images))
				if b := steps[1].ContextBudget; b == nil || b.History < cost || b.History >= 32000 {
					t.Fatal("screenshot not charged as tiles")
				}
			} else if hasImages(p.seen[1].Messages) || !strings.Contains(rows[0].Content, "omitted") {
				t.Fatal("text model did not receive a safe omission notice")
			}
		})
	}
}

func TestMCPImageGroupAndTextFailover(t *testing.T) {
	store := envStore("group")
	const name = "mcp__s__read"
	img := imageInput().Images[0]
	tools := &tierTools{fn: func(ctx context.Context, _ string, _ map[string]any) (protocol.ToolResult, error) {
		id := protocol.ToolCallID(ctx)
		result := protocol.ToolResult{OK: true, Content: "image/png summary", Images: []protocol.Image{img}}
		switch id {
		case "denied":
			result.Denied = true
		case "invalid":
			result.Images[0].Data = "bad"
		case "interrupted":
			result.Interrupted = true
		case "failed":
			return result, errors.New("tool error")
		}
		return result, nil
	}}
	var calls []protocol.ToolCall
	calls = append(calls, call("local", "read_file", `{}`))
	for _, id := range []string{"denied", "invalid", "interrupted", "failed", "1", "2", "3", "4", "5"} {
		calls = append(calls, call(id, name, `{}`))
	}
	vision := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return toolStep(calls...), nil
		}
		rows := toolRows(req.Messages)
		if len(rows) != len(calls) {
			t.Fatalf("paired rows = %d", len(rows))
		}
		for i, m := range rows {
			want := m.ToolCallID == "1" || m.ToolCallID == "2" || m.ToolCallID == "3" || m.ToolCallID == "4"
			if m.ToolCallID != calls[i].ID || want != slices.Equal(m.Images, []protocol.Image{img}) || !want && len(m.Images) != 0 {
				t.Fatalf("unexpected attachment for %s", m.ToolCallID)
			}
		}
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Err: errors.New("offline")}
	}}
	const fallback config.ModelRef = "test/text"
	text := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("fallback")}}
	loop := Loop{Models: map[config.ModelRef]Model{testRef: imageModel(testRef, vision), fallback: testModel(fallback, text)}, Store: store, Tools: tools}
	res, err := loop.Run(t.Context(), "group", Options{Session: testRef, Failover: []config.ModelRef{fallback}, RunID: "run", MaxSteps: 2})
	if err != nil || res.Final != "fallback" || vision.n != 2 || len(text.seen) != 1 {
		t.Fatalf("text failover: %s, %v", res.Status, err)
	}
	rows := toolRows(text.seen[0].Messages)
	if len(rows) != len(calls) || hasImages(text.seen[0].Messages) || !strings.Contains(rows[len(rows)-2].Content, "image/png summary") {
		t.Fatal("text failover lost results or received live image bytes")
	}
}

func TestMCPImageBudgetIncludesEscapedSourceLabel(t *testing.T) {
	c := call(`quote"id`, "mcp__s__read", `{}`)
	original := protocol.ToolResult{OK: true, Content: "summary", Images: imageInput().Images}
	cost := window.Estimate(protocol.MCPImageMessage(c.ID, original.Images))
	share := cost + window.Estimate(original.Content)
	for _, spare := range []int{0, -1} {
		result := original
		images, charged := takeMCPImages(c, &result, nil, 1, share+spare, nil)
		if len(result.Images) != 0 || result.Content != original.Content {
			t.Fatal("result no longer safe for observers")
		}
		if spare < 0 && (len(images) != 0 || charged != 0) || spare == 0 && (!slices.Equal(images, original.Images) || charged != cost) {
			t.Fatalf("spare=%d, charged=%d, images=%d", spare, charged, len(images))
		}
	}
}

func TestMCPImageUsesDisplayBudgetNotHookResult(t *testing.T) {
	c := call("capture", "mcp__s__read", `{}`)
	native := protocol.ToolResult{OK: true, Content: strings.Repeat("report ", 20000), Images: imageInput().Images}
	preview := `{"truncated":true}`
	if imgs, cost := takeMCPImages(c, &native, nil, 1, 1024, &preview); len(imgs) != 1 || cost <= 0 || len(native.Images) != 0 || len(native.Content) != 140000 {
		t.Fatal("display cap dropped a fitting screenshot or shortened the hook result")
	}
}

func TestMCPGatewayRejectionWithholdsPixelsAndRetriesText(t *testing.T) {
	for _, class := range []protocol.ErrorClass{protocol.ClassCapacity, protocol.ClassBadRequest} {
		t.Run(string(class), func(t *testing.T) {
			const name = "mcp__s__read"
			img := imageInput().Images[0]
			store := envStore("camera")
			tools := &tierTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
				return protocol.ToolResult{OK: true, Content: "screenshot summary", Images: []protocol.Image{img}}, nil
			}}
			provider := &funcProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					return toolStep(call("snap", name, `{}`)), nil
				}
				rows := toolRows(req.Messages)
				if len(rows) != 1 || rows[0].Content != "screenshot summary" || (n == 2) != (len(rows[0].Images) == 1) {
					t.Fatalf("request %d: wrong group or attachment", n)
				}
				if n == 2 {
					return protocol.ProviderResponse{}, &protocol.ProviderError{Class: class, Status: 400, Err: errors.New("echo: " + img.Data)}
				}
				return answerOf("using text"), nil
			}}
			l := Loop{Models: map[config.ModelRef]Model{testRef: imageModel(testRef, provider)}, Tools: tools, Store: store, Emit: func(e Event) {
				b, _ := json.Marshal(e)
				if bytes.Contains(b, []byte(img.Data)) {
					t.Errorf("gateway image echo in %s", e.Type)
				}
			}}
			res, err := l.Run(t.Context(), "camera", Options{Session: testRef, RunID: "run", MaxSteps: 2})
			saved, _ := json.Marshal(store.cause)
			if bytes.Contains(saved, []byte(img.Data)) || err != nil && strings.Contains(err.Error(), img.Data) {
				t.Fatal("error retained screen data")
			}
			if class == protocol.ClassBadRequest {
				if err == nil || provider.n != 2 || res.Status != StatusFailed {
					t.Fatalf("classification lost: %v %s", err, res.Status)
				}
			} else if err != nil || res.Final != "using text" || provider.n != 3 {
				t.Fatalf("retry: %v %s requests=%d", err, res.Status, provider.n)
			}
		})
	}
}

func TestMCPImagesCannotResumeFromStoredToolRows(t *testing.T) {
	const name = "mcp__s__read"
	for _, withheld := range [][]int64{nil, {2}} {
		store := envStore("resume-images")
		store.messages = append(store.messages,
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("capture", name, `{}`)}},
			protocol.Message{Role: "tool", Name: name, ToolCallID: "capture", Content: "summary", Images: imageInput().Images},
			protocol.Message{Role: "user", Content: "continue"})
		p := &scriptedProvider{responses: []protocol.ProviderResponse{answerOf("done")}}
		loop := Loop{Store: store, Tools: &tierTools{}, Models: map[config.ModelRef]Model{testRef: imageModel(testRef, p)}}
		if _, err := loop.Run(t.Context(), "resume-images", Options{Session: testRef, MaxSteps: 1, Withheld: withheld}); err != nil {
			t.Fatal(err)
		}
		want := "summary"
		if len(withheld) != 0 {
			want = window.WithheldContent
		}
		rows := toolRows(p.seen[0].Messages)
		if len(rows) != 1 || len(rows[0].Images) != 0 || rows[0].Content != want {
			t.Fatal("restored image or leaked revoked summary")
		}
	}
}

func TestCallbackCannotReturnLiveMCPImages(t *testing.T) {
	tools := &tierTools{fn: func(context.Context, string, map[string]any) (protocol.ToolResult, error) {
		return protocol.ToolResult{OK: true, Content: "summary", Images: imageInput().Images}, nil
	}}
	store := &settlingStore{}
	loop := &Loop{Tools: tools, Store: store}
	caller := loop.toolCallback("nested", "run", "req", 1, call("outer", "eval", `{}`), tools.Specs(nil), &Spend{}, config.Budget{}, true)
	result, err := caller.Call(t.Context(), "mcp__s__read", map[string]any{})
	if err != nil || !result.OK || result.Content != "summary" || len(result.Images) != 0 || store.settled != 1 {
		t.Fatalf("nested image reached caller or settlement failed: %v", err)
	}
}
