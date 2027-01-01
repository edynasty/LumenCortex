package runtime

import (
	"bytes"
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
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Exercise the HTTP transport, actual registry, per-step grants, transcript
// projection and the session-backed output reader together. Both the screenshot
// and the separately pageable text exceed the former 1 MiB text limit.
func TestMCPImageAndPagedTextStayWithIssuingCall(t *testing.T) {
	canvas := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	_, _ = rand.NewChaCha8([32]byte{1}).Read(canvas.Pix)
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	const needle = "private-middle-of-dom"
	text := strings.Repeat("before ", 160000) + needle + strings.Repeat(" after", 7000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "image-test")
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "capture", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []mcp.Tool{{Name: "snapshot", InputSchema: map[string]any{"type": "object"}}}}
		case "tools/call":
			result = mcp.CallToolResult{Content: []mcp.ToolContent{{Type: "image", MimeType: "image/png", Data: data}, {Type: "text", Text: text}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	cfg := strings.Replace(strings.ReplaceAll(modelConfig(`"roles":{"vision":"test/c"}`), `"context": 8000`, `"context": 64000`), `"modelID": "c"`, `"modelID":"c","modalities":{"input":["text","image"]}`, 1)
	useGlobalConfig(t, cfg)
	useGlobalMCP(t, map[string]any{"browser": map[string]any{"transport": mcp.TransportHTTP, "url": srv.URL + "/mcp", "protocolMode": mcp.ModeLegacy}})
	e := openTestEngine(t)
	ctx := t.Context()
	if _, err := e.MCPRefreshTools(ctx, "", "browser"); err != nil {
		t.Fatal(err)
	}
	t.Run("VisionFallbackTools", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(e.workspace, "picture.png"), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		h := newTestSession(t, e, "describe both")
		v := &answering{final: "private caption"}
		bindRef(e, "c", v)
		p := (&scriptedTools{}).call("read", "read_file", fixed(`{"path":"picture.png"}`)).call("select", "select_mcp", fixed(`{"query":"snapshot"}`)).call("capture", mcp.AgentToolName("browser", "snapshot"), fixed(`{}`))
		result, err := e.RunAgent(ctx, h.ID, AgentOptions{ModelRef: bindRef(e, "a", p), Policy: "full", MaxSteps: 5, Input: "inspect"})
		if err != nil || result.Status != "completed" || v.calls.Load() != 2 || len(p.requests) != 4 {
			t.Fatal(result.Status, err, v.calls.Load(), len(p.requests))
		}
		visionReq := v.last.Load().(protocol.ProviderRequest)
		if units := window.Estimate(visionReq.Messages); units >= len(data)/100 || units == 0 {
			t.Fatal("not canvas-priced", units, len(data))
		}
		for _, call := range []string{"read", "capture"} {
			if !strings.Contains(lastToolResult(p.requests[3], call), v.final) {
				t.Fatal("missing caption", call)
			}
		}
		tools, err := e.store.VisionTools(ctx, h.ID, 0)
		if err != nil || len(tools) != 2 {
			t.Fatal("missing frozen identities", err)
		}
		if err = e.store.EachMessageFrom(ctx, h.ID, 0, func(row session.Message) error {
			if bytes.Contains(row.JSON, []byte(data[:64])) || bytes.Contains(row.JSON, []byte(v.final)) {
				t.Fatal("pixels or caption durable in transcript")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	owner := newTestSession(t, e, "inspect the page")
	var receipt struct {
		OutputID   string `json:"outputId"`
		ReadOutput struct {
			Handle string
			Offset int
		} `json:"read_output"`
		Head, Tail  string
		Total, Kept int
		Truncated   bool
	}
	snapshot := mcp.AgentToolName("browser", "snapshot")
	p := (&scriptedTools{}).call("select", "select_mcp", fixed(`{"query":"snapshot"}`)).
		call("capture", snapshot, fixed(`{}`)).
		call("page", "read_output", func(req protocol.ProviderRequest) string {
			content := lastToolResult(req, "capture")
			if json.Unmarshal([]byte(content), &receipt) != nil || !receipt.Truncated || receipt.Total <= 1<<20 || receipt.Kept != receipt.Total ||
				!outputs.ValidHandle(receipt.OutputID) || receipt.ReadOutput.Handle != receipt.OutputID || receipt.ReadOutput.Offset != 0 ||
				len(receipt.Head) == 0 || len(receipt.Head) > shell.DefaultHeadBytes || len(receipt.Tail) == 0 || len(receipt.Tail) > shell.DefaultTailBytes ||
				strings.Contains(content, needle) || strings.Contains(content, data[:64]) || !strings.Contains(content, "image/png") {
				t.Fatalf("bad MCP receipt (%d bytes, kept=%d total=%d)", len(content), receipt.Kept, receipt.Total)
			}
			seen := 0
			for _, m := range req.Messages {
				for _, img := range m.Images {
					if img.MIMEType != "image/png" || img.Data != data || !(m.Role == "tool" && m.ToolCallID == "capture" || m.Role == "user" && strings.Contains(m.Content, "capture")) {
						t.Fatal("wrong attachment or source call in the provider request")
					}
					seen++
				}
			}
			if seen != 1 {
				t.Fatalf("provider received %d screenshots", seen)
			}
			return mustJSON(map[string]any{"handle": receipt.OutputID, "offset": 0, "find": needle, "limit": 128})
		})
	result, err := e.RunAgent(ctx, owner.ID, AgentOptions{ModelRef: bindRef(e, "c", p), Policy: "full", MaxSteps: 5, Input: "capture"})
	if err != nil || result.Status != "completed" || len(p.requests) != 4 || !strings.Contains(lastToolResult(p.requests[3], "page"), needle) {
		t.Fatalf("reading the middle: status=%s, requests=%d, err=%v", result.Status, len(p.requests), err)
	}
	_, selector := findToolSpec(p.requests[0].Tools, "select_mcp")
	_, immediate := findToolSpec(p.requests[0].Tools, snapshot)
	_, selected := findToolSpec(p.requests[1].Tools, snapshot)
	if !selector || immediate || !selected || !strings.Contains(lastToolResult(p.requests[1], "select"), snapshot) {
		t.Fatalf("single-tool disclosure: initial=%v selected=%v", toolNames(p.requests[0]), toolNames(p.requests[1]))
	}
	rows, err := e.store.RecentMessages(ctx, owner.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if bytes.Contains(row.JSON, []byte(data[:64])) {
			t.Fatal("base64 persisted in transcript")
		}
	}
	files := keptFiles(t, e, owner.ID)
	if len(files) != 1 {
		t.Fatalf("got %d private copies", len(files))
	}
	kept, err := os.ReadFile(files[0])
	if err != nil || len(kept) != receipt.Total || !json.Valid(kept) || bytes.Contains(kept, []byte(data[:64])) || !bytes.Contains(kept, []byte(needle)) || !bytes.HasPrefix(kept, []byte(receipt.Head)) || !bytes.HasSuffix(kept, []byte(receipt.Tail)) {
		t.Fatalf("capture is not the complete sanitized result: %d bytes, err=%v", len(kept), err)
	}
	denied := func(id string) {
		t.Helper()
		page, err := e.runOutputs(id).Read(ctx, receipt.OutputID, outputs.Query{Limit: 128})
		if !errors.Is(err, outputs.ErrUnavailable) || page.Data != "" {
			t.Fatalf("unauthorized output: bytes=%d err=%v", len(page.Data), err)
		}
	}
	denied(newTestSession(t, e, receipt.OutputID).ID)
	if _, err := e.RevokeSource(ctx, SourceSession, owner.ID, "user_revoked"); err != nil {
		t.Fatal(err)
	}
	denied(owner.ID)
}
