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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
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
				cost := window.Estimate(protocol.ToolImageMessage(rows[0].Name, "screen", rows[0].Images))
				if b := steps[1].ContextBudget; b == nil || b.History < cost || b.History >= 32000 {
					t.Fatal("screenshot not charged as tiles")
				}
			} else if hasImages(p.seen[1].Messages) || !strings.Contains(rows[0].Content, "omitted") {
				t.Fatal("text model did not receive a safe omission notice")
			}
		})
	}
}

func TestReadFileImageProjectionSQLite(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 23, 17))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "canvas.dat"), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	img := protocol.Image{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(raw.Bytes())}
	db, err := session.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"vision", "text"} {
		t.Run(id, func(t *testing.T) {
			if err := db.Create(ctx, session.Session{ID: id, Goal: "inspect the canvas", Status: "created"}); err != nil {
				t.Fatal(err)
			}
			runID := id + "-run"
			if _, _, err := db.BeginRun(ctx, id, session.RunStart{RunID: runID, Input: &protocol.Message{Role: "user", Content: "inspect the canvas"}}); err != nil {
				t.Fatal(err)
			}
			tools, err := toolset.New(toolset.Options{Workspace: root, Policy: toolset.PolicyReadOnly, SessionID: id})
			if err != nil {
				t.Fatal(err)
			}
			var steps []json.RawMessage
			store := realSQLiteAgentStore{s: db, steps: &steps}
			hooks, _ := verify.NewRegistry(verify.Version)
			seen := make(chan bool, 1)
			if err := hooks.Register(&lifecycleTestHook{id: "privacy", version: 1, events: []verify.Event{verify.EventAfterToolCall},
				run: func(_ context.Context, req verify.Request) (verify.Result, error) {
					seen <- req.ToolResult != nil && len(req.ToolResult.Images) == 0 && !strings.Contains(req.ToolResult.Content, img.Data[:48])
					return verify.Result{Decision: verify.DecisionContinue}, nil
				}}); err != nil {
				t.Fatal(err)
			}
			p := &scriptedProvider{responses: []protocol.ProviderResponse{toolStep(call("canvas", "read_file", `{"path":"canvas.dat"}`)), answerOf("done")}}
			m := testModel(testRef, p)
			if id == "vision" {
				m = imageModel(testRef, p)
			}
			loop := Loop{Models: map[config.ModelRef]Model{testRef: m}, Store: store, Tools: tools, Hooks: hooks, Emit: func(e Event) {
				if b, err := json.Marshal(e); err != nil || bytes.Contains(b, []byte(img.Data[:48])) {
					t.Errorf("unsafe event %s", e.Type)
				}
			}}
			res, err := loop.Run(ctx, id, Options{Session: testRef, RunID: runID, MaxSteps: 2, ToolAllowlist: []string{"read_file"}})
			if err != nil || res.Final != "done" || len(p.seen) != 2 || len(seen) != 1 || !<-seen {
				t.Fatalf("completion or tool privacy failure: %v", err)
			}
			rows := toolRows(p.seen[1].Messages)
			if len(rows) != 1 || rows[0].ToolCallID != "canvas" || !strings.Contains(rows[0].Content, `"mediaType":"image/png"`) || !strings.Contains(rows[0].Content, `"width":23`) {
				t.Fatal("missing image summary")
			}
			var want []protocol.Image
			if id == "vision" {
				want = []protocol.Image{img}
			}
			if !slices.Equal(rows[0].Images, want) || len(steps) != 2 || slices.ContainsFunc(steps, func(step json.RawMessage) bool {
				return bytes.Contains(step, []byte(img.Data[:48]))
			}) {
				t.Fatal("wrong live image projection or unsafe step history")
			}
			found := false
			if err := store.Transcript(ctx, id, 0, func(_ int64, m protocol.Message) error {
				if len(m.Images) != 0 || strings.Contains(m.Content, img.Data[:48]) {
					t.Fatal("pixels reached SQLite")
				}
				if m.ToolCallID == "canvas" {
					found = m.Content == rows[0].Content
				}
				return nil
			}); err != nil || !found {
				t.Fatalf("missing durable metadata: %v", err)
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
	calls = append(calls, call("local", "read_file", `{"path":"canvas.png"}`))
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
			want := m.ToolCallID == "local" || m.ToolCallID == "1" || m.ToolCallID == "2" || m.ToolCallID == "3"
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
	if len(rows) != len(calls) || hasImages(text.seen[0].Messages) || !strings.Contains(rows[0].Content, "image/png summary") || !strings.Contains(rows[len(rows)-2].Content, "image/png summary") {
		t.Fatal("text failover lost results or received live image bytes")
	}
}

func TestToolImageInjectionRequiresAddressedSource(t *testing.T) {
	for _, c := range []protocol.ToolCall{call("other", "bash", `{}`), call("", "read_file", `{}`), call("bad", "mcp__unfinished", `{}`)} {
		result := protocol.ToolResult{OK: true, Content: "safe", Images: imageInput().Images}
		if images, cost := takeToolImages(c, &result, nil, 1, 4096, nil); len(images) != 0 || cost != 0 || len(result.Images) != 0 {
			t.Fatalf("injected image accepted or exposed to hooks for %q", c.Name)
		}
	}
}

func TestMCPImageBudgetIncludesEscapedSourceLabel(t *testing.T) {
	c := call(`quote"id`, "mcp__s__read", `{}`)
	original := protocol.ToolResult{OK: true, Content: "summary", Images: imageInput().Images}
	cost := window.Estimate(protocol.ToolImageMessage(c.Name, c.ID, original.Images))
	share := cost + window.Estimate(original.Content)
	for _, spare := range []int{0, -1} {
		result := original
		images, charged := takeToolImages(c, &result, nil, 1, share+spare, nil)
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
	if imgs, cost := takeToolImages(c, &native, nil, 1, 1024, &preview); len(imgs) != 1 || cost <= 0 || len(native.Images) != 0 || len(native.Content) != 140000 {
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

func TestReadFileImageCapacityRetryKeepsUnreadMetadataBeforeNotice(t *testing.T) {
	r := &run{}
	r.appendRow(0, protocol.Message{Role: "user", Content: "inspect"})
	r.appendAssistant(1, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("image", "read_file", `{"path":"plot.png"}`)}}, testRef, protocol.Echo{})
	const receipt = `{"path":"plot.png","mediaType":"image/png","width":1,"height":1,"bytes":68}`
	r.appendRow(2, protocol.Message{Role: "tool", Name: "read_file", ToolCallID: "image", Content: receipt})
	r.attachToolImages(imageInput().Images)
	r.appendRow(3, protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: "job ready"})
	m := imageModel(testRef, &scriptedProvider{})
	cand := Candidate{Ref: testRef, Context: m.Context, Output: m.Output, ToolCalling: true}
	canonical := canonicalStepInput{State: protocol.Message{Role: "user", Content: "goal"}}
	project := func() candidateProjection {
		p, _, err := projectCandidateForSend(r, cand, m, Options{}, canonical, r.transcript, noRepair, -1, -1, false)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	full := project()
	if !hasImages(full.Window.Messages) {
		t.Fatal("first request omitted vision input")
	}
	retry, _ := CapacityRetryDecision(testRef, full.Budget, full.Fixed, full.Window.Tokens, full.Window.Largest)
	r.capTranscript(testRef, retry, full.Fixed)
	canonical.omitView = true
	got := project().Window
	tools := toolRows(got.Messages)
	if len(tools) != 1 || tools[0].Content != receipt || hasImages(got.Messages) || got.FirstSeq > 1 || got.LastSeq != 3 || !hasImages(full.Window.Messages) {
		t.Fatalf("retry lost the unread group or changed the original: %d..%d (%d results)", got.FirstSeq, got.LastSeq, len(tools))
	}
	// A steer ends Echo, but the image receipt must still be observable on
	// a retry that fits exactly the assistant, text-only result and asides.
	s := &steerTestStore{memoryStore: newState("image-steer")}
	s.messages = []protocol.Message{r.transcript[0].Msg, r.transcript[1].Msg, tools[0], r.transcript[3].Msg}
	s.enqueueSteer(s.state.ID, "inspect the metadata")
	if changed, err := (&Loop{Store: s}).applySteers(t.Context(), s.state.ID, r); err != nil || !changed {
		t.Fatalf("persist steer: changed=%t err=%v", changed, err)
	}
	r.transcriptCap[testRef] = window.MessageTokens(s.messages[1:])
	got = project().Window
	tools = toolRows(got.Messages)
	if len(tools) != 1 || tools[0].Content != receipt || hasImages(got.Messages) || got.FirstSeq != 1 || got.LastSeq != 4 || got.Messages[len(got.Messages)-1].Origin != protocol.OriginSteer {
		t.Fatalf("steered retry lost image metadata: %d..%d (%d results)", got.FirstSeq, got.LastSeq, len(tools))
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
