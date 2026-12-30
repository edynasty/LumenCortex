package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

func screenshotPNG(width, height int) string {
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func largeScreenshot() string {
	// A real PNG whose encoded size exceeds even the old 4 MiB frame limit.
	return screenshotPNG(2048, 1600)
}

func screenshotResult(data string) CallToolResult {
	return CallToolResult{Content: []ToolContent{{Type: "image", MimeType: "image/png", Data: data}}}
}

func TestMCPExtractImagesPreservesMixedContentAndSessionBinding(t *testing.T) {
	first, second, third := screenshotPNG(2, 3), screenshotPNG(4, 5), screenshotPNG(6, 7)
	url := "data:image/png;base64," + second
	result := CallToolResult{
		Content: []ToolContent{
			{Type: "text", Text: `{"id":"active","capture":"` + first + `"}`},
			{Type: "image", MimeType: "image/png", Data: first},
			{Type: "text", Text: "before ![shot](" + url + ") after"},
			{Type: "resource", Resource: map[string]any{"uri": "screen://s", "mimeType": "image/png", "blob": third}},
			{Type: "resource", Resource: map[string]any{"uri": url}},
			{Type: "resource_link", URI: url},
		},
		StructuredContent: map[string]any{
			"sessionId": "bound", "capture": first, "count": 42,
			"nested": []any{url, map[string]any{"type": "image", "data": third, "mimeType": "image/png"}},
		},
	}
	imgs := result.ExtractImages()
	if len(imgs) != 3 || imgs[0].Data != first || imgs[1].Data != second || imgs[2].Data != third {
		t.Fatalf("expected three distinct screenshots in content order; got %d", len(imgs))
	}
	if sessionIDFromResult(result, "sessionId") != "bound" || sessionIDFromResult(result, "id") != "active" || result.StructuredContent["count"] != 42 {
		t.Fatal("image extraction changed structured data or session binding")
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{first, second, third, "data:image/"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatal("image payload survived in serializable content")
		}
	}
	for _, want := range []string{"image/png", "2x3", "4x5", "6x7", "omitted from text", "before ![shot]", ") after", "screen://s"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("missing %q in summaries", want)
		}
	}
}

func TestMCPImagesDeduplicateBeforeNormalization(t *testing.T) {
	data := screenshotPNG(1600, 40)
	result := screenshotResult(data)
	result.Content = append(result.Content, ToolContent{Type: "text", Text: "data:image/png;base64," + data})
	result.StructuredContent = map[string]any{"mirror": data, "blob": data, "mimeType": "image/png"}
	images := result.ExtractImages()
	if len(images) != 1 || images[0].MIMEType != "image/jpeg" {
		t.Fatal("duplicated or lost a transcoded screenshot")
	}
	raw, err := json.Marshal(result)
	if err != nil || bytes.Contains(raw, []byte(data)) || bytes.Contains(raw, []byte(images[0].Data)) || bytes.Count(raw, []byte("MCP image 1:")) != 4 {
		t.Fatal("original or normalized bytes escaped the shared redaction summary")
	}
}

func TestMCPExtractImagesRejectsInvalidAndExcessImages(t *testing.T) {
	bad := "not-a-valid-image!"
	over := strings.Repeat("A", base64.StdEncoding.EncodedLen((10<<20)+3))
	wrong := screenshotPNG(6, 2)
	result := CallToolResult{IsError: true, Content: []ToolContent{
		{Type: "text", Text: "oops: data:image/png;base64," + bad},
		{Type: "image", MimeType: "image/png", Data: over},
		{Type: "image", MimeType: "image/jpeg", Data: wrong},
	}}
	for i := 1; i <= 5; i++ {
		result.Content = append(result.Content, ToolContent{Type: "image", MimeType: "image/png", Data: screenshotPNG(i, 1)})
	}
	result.StructuredContent = map[string]any{"duplicate": result.Content[len(result.Content)-1].Data, "bad": bad}
	images := result.ExtractImages()
	if len(images) != 4 || images[3].Data != screenshotPNG(4, 1) || !result.IsError {
		t.Fatalf("image rejection changed tool result or admitted invalid images: %d", len(images))
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 2048 || bytes.Contains(raw, []byte("iVBOR")) || bytes.Contains(raw, []byte(bad)) || !bytes.Contains(raw, []byte("10 MiB")) || !bytes.Contains(raw, []byte("maximum 4")) {
		t.Fatal("missing rejection summaries or image bytes leaked")
	}
}

func TestMCPImageRedactionDoesNotDropOrdinaryResources(t *testing.T) {
	data := screenshotPNG(20, 10)
	result := CallToolResult{Content: []ToolContent{
		{Type: "resource", Resource: map[string]any{"mimeType": "application/octet-stream", "uri": "file://a", "blob": "AAEC"}},
		{Type: "text", Text: "broken data:image/png;base64,\r\n" + data + " end"},
	}}
	if got := result.ExtractImages(); len(got) != 0 {
		t.Fatal("accepted a whitespace-prefixed data URL")
	}
	if result.Content[0].Resource["blob"] != "AAEC" || result.Content[0].Resource["uri"] != "file://a" {
		t.Fatal("non-image resource changed")
	}
	text := result.Content[1].Text
	if strings.Contains(text, data) || !strings.Contains(text, "omitted") || !strings.HasSuffix(text, " end") {
		t.Fatal("malformed URL was not removed from prose")
	}
}

func TestMCPResourceSniffAndUnredactedBinding(t *testing.T) {
	data := screenshotPNG(2, 3)
	result := CallToolResult{Content: []ToolContent{
		{Type: "image", MimeType: "image/png", Data: "abc"},
		{Type: "resource", Resource: map[string]any{"uri": "file:///unknown", "blob": data}},
		{Type: "resource", Resource: map[string]any{"uri": "file:///plain", "blob": "QUJDREVGR0hJSktM"}},
	}, StructuredContent: map[string]any{"id": "abc"}}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Session: &SessionBinding{SessionIDField: "id"}}
	var out CallToolResult
	if err := cfg.decodeResult(raw, 0, &out); err != nil {
		t.Fatal(err)
	}
	imgs := out.ExtractImages()
	clean, _ := json.Marshal(out)
	if len(imgs) != 1 || imgs[0].Data != data || imgs[0].MIMEType != "image/png" || bytes.Contains(clean, []byte(data)) || out.Content[2].Resource["blob"] != "QUJDREVGR0hJSktM" {
		t.Fatal("failed to distinguish image from opaque resource")
	}
	var srv server
	srv.recordBoundStartLocked(cfg.Session, out, nil)
	if out.StructuredContent["id"] != "abc" || len(srv.boundSessions) != 1 || srv.boundSessions[0] != "abc" {
		t.Fatal("invalid image changed binding ID")
	}
}

func TestMCPExtraFrameBudgetOnlyForIdentifiedMedia(t *testing.T) {
	data := largeScreenshot()
	// Account for ignored envelope fields without allocating a full 32 MiB frame.
	frameBytes := MaxMessageBytes + len(data)/2
	for _, result := range []string{`{"_meta":{"trace":"` + data + `"}}`, `{"content":[{"type":"image","data":"` + screenshotPNG(2, 2) + `","mimeType":"image/png"}],"ignored":"` + data + `"}`} {
		msg := envelope{Result: json.RawMessage(result)}
		var tool CallToolResult
		if msg.withinLimit(frameBytes) && !errors.Is((Config{}).decodeResult(msg.Result, msg.extra, &tool), ErrMessageTooLarge) {
			t.Fatal("ignored metadata borrowed the image allowance")
		}
	}
	raw, err := json.Marshal(screenshotResult(data))
	if err != nil {
		t.Fatal(err)
	}
	msg := envelope{Result: raw}
	var tool CallToolResult
	if !msg.withinLimit(frameBytes) || (Config{}).decodeResult(raw, msg.extra, &tool) != nil || len(tool.ExtractImages()) != 1 {
		t.Fatal("identified media could not use the image allowance")
	}
}

func TestMCPTextResultAtReceiveLimit(t *testing.T) {
	const prefix, suffix = `{"content":[{"type":"text","text":"`, `"}]}`
	const limit = 16 << 20
	raw := bytes.Repeat([]byte{'a'}, limit)
	copy(raw, prefix)
	copy(raw[limit-len(suffix):], suffix)
	var result CallToolResult
	if err := (Config{}).decodeResult(raw, 0, &result); err != nil || len(result.Content) != 1 || len(result.Content[0].Text) != limit-len(prefix)-len(suffix) {
		t.Fatalf("exactly fitting text result rejected or truncated: %v", err)
	}
}

func TestMCPImageRPCErrorRedaction(t *testing.T) {
	data := screenshotPNG(8, 8)
	cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
		if msg.Method == "tools/call" {
			return &rpcError{Code: -32603, Message: "failed: data:image/png;base64," + data}
		}
		return remoteMCPDefault(msg)
	})
	client, err := startHTTPClient(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, err = client.CallTool(t.Context(), "screenshot", nil)
	if err == nil || !strings.Contains(err.Error(), "omitted") || strings.Contains(err.Error(), data) || strings.Contains(client.Status().LastError, data) {
		t.Fatal("image data reached RPC error or connection status")
	}
}

func TestMCPTransportLargeScreenshot(t *testing.T) {
	data := largeScreenshot()
	for _, transport := range []Transport{TransportStdio, TransportHTTP, TransportSSE} {
		t.Run(string(transport), func(t *testing.T) {
			var client session
			if transport == TransportStdio {
				client = startHelperMCP(t, ModeLegacy)
			} else {
				cfg, _ := remoteMCPFixture(t, transport, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
					if msg.Method == "tools/call" {
						return screenshotResult(data)
					}
					return remoteMCPDefault(msg)
				})
				remote, err := startHTTPClient(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer remote.Close()
				client = remote
			}
			result, err := client.CallTool(t.Context(), "screenshot", nil)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(result)
			if err != nil || len(raw) > 256 || !bytes.Contains(raw, []byte("image/jpeg 1568x1225")) {
				t.Fatal("large screenshot not detached before serialization")
			}
			images := result.ExtractImages()
			if len(images) != 1 || images[0].MIMEType != "image/jpeg" || len(images[0].Data) > base64.StdEncoding.EncodedLen(500*1024) || len(result.ExtractImages()) != 0 {
				t.Fatal("expected to take one normalized screenshot, once")
			}
			if w, h := images[0].BudgetDimensions(); w != 1568 || h != 1225 {
				t.Fatalf("unexpected attachment dimensions: %dx%d", w, h)
			}
		})
	}
}

func TestMCPImageResultLimitsAndCredentialChecks(t *testing.T) {
	data := screenshotPNG(256, 256)
	for _, tc := range []struct {
		name  string
		limit int
		text  string
		want  error
	}{
		{"explicit cap includes image", 1024, "", ErrToolResultTooLarge},
		{"ordinary text cap still applies", 0, strings.Repeat("a", MaxToolResultBytes), ErrToolResultTooLarge},
		{"credential in image result", 0, remoteFixtureToken, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _ := remoteMCPFixture(t, TransportHTTP, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
				if msg.Method != "tools/call" {
					return remoteMCPDefault(msg)
				}
				result := screenshotResult(data)
				if tc.want != nil {
					result.Content = append(result.Content, ToolContent{Type: "text", Text: tc.text})
				} else {
					result.Content[0].Name = tc.text
				}
				return result
			})
			cfg.MaxResultBytes = tc.limit
			client, err := startHTTPClient(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			result, err := client.CallTool(t.Context(), "screenshot", nil)
			if err == nil || len(result.ExtractImages()) != 0 {
				t.Fatal("unsafe result accepted")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want == nil && (!strings.Contains(err.Error(), "withheld") || strings.Contains(client.Status().LastError, remoteFixtureToken)) {
				t.Fatal("credential reflection not withheld before image extraction")
			}
		})
	}
}
