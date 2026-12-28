package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"slices"
	"strings"
	"testing"
)

const pixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestMessageImageJSON(t *testing.T) {
	const legacy = `{"role":"user","content":"look","origin":"steer"}`
	var msg Message
	if err := json.Unmarshal([]byte(legacy), &msg); err != nil {
		t.Fatal(err)
	}
	for _, empty := range [][]Image{nil, {}} {
		msg.Images = empty
		if data, err := json.Marshal(msg); err != nil || string(data) != legacy {
			t.Fatalf("legacy JSON changed: %s, %v", data, err)
		}
	}
	msg.Images = []Image{{MIMEType: "image/png", Data: pixelPNG}}
	data, err := json.Marshal(msg)
	if err != nil || !bytes.Contains(data, []byte(`"images":[{"mimeType":"image/png","data":"`+pixelPNG+`"}]`)) {
		t.Fatalf("attachment JSON: %s, %v", data, err)
	}
	var restored Message
	if err := json.Unmarshal(data, &restored); err != nil || !slices.Equal(restored.Images, msg.Images) {
		t.Fatalf("attachment round trip: %v, %v", restored, err)
	}
}

func TestMCPImagesNeverSerializeAsToolResults(t *testing.T) {
	result := ToolResult{OK: true, Content: "1x1 image/png", Images: []Image{{MIMEType: "image/png", Data: pixelPNG}}}
	data, err := json.Marshal(result)
	if err != nil || bytes.Contains(data, []byte(pixelPNG)) || !bytes.Contains(data, []byte(result.Content)) {
		t.Fatalf("expected a summary without image bytes: %v", err)
	}
	var decoded ToolResult
	if err := json.Unmarshal([]byte(`{"ok":true,"images":[{"mimeType":"image/png","data":"`+pixelPNG+`"}]}`), &decoded); err != nil || len(decoded.Images) != 0 {
		t.Fatal("serialized tool data supplied a live attachment")
	}
}

func TestToolImagesRequireAddressedResult(t *testing.T) {
	const name = "mcp__browser__capture"
	image := Image{MIMEType: "image/png", Data: pixelPNG}
	assistant := Message{Role: "assistant", ToolCalls: []ToolCall{{ID: "a", Name: name}, {ID: "b", Name: name}, {ID: "c", Name: "read_file"}, {ID: "d", Name: "bash"}}}
	result := Message{Role: "tool", ToolCallID: "a", Name: name, Images: []Image{image}}
	local := Message{Role: "tool", ToolCallID: "c", Name: "read_file", Images: []Image{image}}
	group := []Message{assistant, result, {Role: "tool", ToolCallID: "b", Name: name}, local, {Role: "tool", ToolCallID: "d", Name: "bash"}}
	for _, index := range []int{1, 3} {
		if err := ValidateMessageImages(group, index); err != nil {
			t.Fatalf("paired %s result rejected: %v", group[index].Name, err)
		}
	}
	for _, call := range []ToolCall{{Name: "read_file"}, {ID: " ", Name: name}, {ID: "c", Name: "read_file_extra"}, {ID: "c", Name: "mcp__incomplete"}} {
		if call.CanReturnImages() {
			t.Fatalf("unexpected image authority: %+v", call)
		}
	}
	text := local
	text.Images = nil
	for i, rows := range [][]Message{{assistant, local, text}, {assistant, text, local}} {
		if err := ValidateMessageImages(rows, i+1); err == nil {
			t.Errorf("duplicate id with image at %d accepted", i+1)
		}
	}
	for reason, rows := range map[string][]Message{
		"orphan":          {result},
		"duplicate":       {assistant, local, local},
		"ambiguous":       {{Role: "assistant", ToolCalls: []ToolCall{{ID: "c", Name: "read_file"}, {ID: "c", Name: "bash"}}}, local},
		"wrong source":    {assistant, {Role: "tool", ToolCallID: "a", Name: name + "2", Images: result.Images}},
		"not started":     {assistant, {Role: "tool", ToolCallID: "a", Name: name, Origin: OriginToolNotStarted, Images: result.Images}},
		"builtin":         {assistant, {Role: "tool", ToolCallID: "d", Name: "bash", Images: result.Images}},
		"misaddressed":    {assistant, {Role: "tool", ToolCallID: "a", Name: "read_file", Images: result.Images}},
		"interrupted":     {assistant, {Role: "tool", ToolCallID: "c", Name: "read_file", Origin: OriginToolInterrupted, Images: result.Images}},
		"mixed limit":     {assistant, result, {Role: "tool", ToolCallID: "c", Name: "read_file", Images: []Image{image, image, image, image}}},
		"different group": {assistant, {Role: "user", Content: "next"}, result},
		"group limit":     {assistant, result, {Role: "tool", ToolCallID: "b", Name: name, Images: []Image{image, image, image, image}}},
	} {
		if err := ValidateMessageImages(rows, len(rows)-1); err == nil || strings.Contains(err.Error(), pixelPNG) {
			t.Errorf("%s: expected a safe rejection", reason)
		}
	}
}

func TestImageHeaders(t *testing.T) {
	var jpg, g bytes.Buffer
	canvas := image.NewGray(image.Rect(0, 0, 17, 11))
	if err := jpeg.Encode(&jpg, canvas, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&g, canvas, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, mime, data string
		w, h             int
	}{
		{"PNG", "image/png", pixelPNG, 1, 1},
		{"JPEG", "image/jpeg", base64.StdEncoding.EncodeToString(jpg.Bytes()), 17, 11},
		{"GIF", "image/gif", base64.StdEncoding.EncodeToString(g.Bytes()), 17, 11},
		// Real cwebp output for each WebP header layout.
		{"VP8", "image/webp", "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoMAA8AAgA0JaQAA3AA/vv9UAA=", 12, 15},
		{"VP8L", "image/webp", "UklGRigAAABXRUJQVlA4TBsAAAAvAAJAAAcQEf0PCAkS/6+3EdH/jP/85z//HwIA", 513, 257},
		{"VP8X", "image/webp", "UklGRlYAAABXRUJQVlA4WAoAAAAQAAAAEgAAGgAAQUxQSAoAAAABB9C/iAhERP8DVlA4ICYAAADQAgCdASoTABsAPpFEnUqlo6KhqAgAsBIJaQAAPaOgAP74zxrAAA==", 19, 27},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			img := Image{MIMEType: tc.mime, Data: tc.data}
			if err := ValidateImages([]Image{img}); err != nil {
				t.Fatal(err)
			}
			if w, h := img.BudgetDimensions(); w != tc.w || h != tc.h {
				t.Fatalf("canvas %dx%d, want %dx%d", w, h, tc.w, tc.h)
			}
			img.MIMEType = "image/png"
			if tc.mime == img.MIMEType {
				img.MIMEType = "image/jpeg"
			}
			if err := ValidateImages([]Image{img}); err == nil {
				t.Fatal("accepted mismatched MIME type")
			}
		})
	}
	for _, width := range []uint16{0, 65535} {
		binary.LittleEndian.PutUint16(g.Bytes()[6:8], width)
		if err := ValidateImages([]Image{{MIMEType: "image/gif", Data: base64.StdEncoding.EncodeToString(g.Bytes())}}); err == nil {
			t.Fatalf("accepted GIF width %d", width)
		}
	}
}

func TestImageRejectsBadEnvelopeAndNoncanonicalBase64(t *testing.T) {
	for name, img := range map[string]Image{
		"empty":                 {MIMEType: "image/png"},
		"unsupported":           {MIMEType: "image/svg+xml", Data: pixelPNG},
		"parameters":            {MIMEType: "image/png; charset=binary", Data: pixelPNG},
		"short PNG":             {MIMEType: "image/png", Data: "iVBORw0KGgo="},
		"short JPEG":            {MIMEType: "image/jpeg", Data: "/9j/"},
		"short GIF":             {MIMEType: "image/gif", Data: "R0lGODlh"},
		"invalid WebP frame":    {MIMEType: "image/webp", Data: "UklGRiQAAABXRUJQVlA4IBgAAAAwAQAAAAAMAA8AAgA0JaQAA3AA/vv9UAA="},
		"line breaks":           {MIMEType: "image/png", Data: pixelPNG + "\r\n\r\n"},
		"padding inside stream": {MIMEType: "image/png", Data: pixelPNG + pixelPNG},
		"omitted padding":       {MIMEType: "image/png", Data: strings.TrimSuffix(pixelPNG, "=")},
		"nonzero pad bits":      {MIMEType: "image/png", Data: strings.TrimSuffix(pixelPNG, "I=") + "J="},
		"invalid tail":          {MIMEType: "image/png", Data: pixelPNG[:len(pixelPNG)-4] + strings.Repeat("A", 4096) + "!!!="},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateImages([]Image{img}); err == nil {
				t.Fatal("accepted invalid attachment")
			} else if len(img.Data) > 16 && strings.Contains(err.Error(), img.Data) {
				t.Fatal("error disclosed attachment")
			}
		})
	}
}

func TestImageLimits(t *testing.T) {
	img := Image{MIMEType: "image/png", Data: pixelPNG}
	if err := ValidateImages(nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateImages([]Image{img, img, img, img}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateImages([]Image{img, img, img, img, img}); err == nil {
		t.Fatal("accepted five images")
	}
	// PNG followed by zero padding. Exactly 10 MiB and one byte more have
	// identical encoded lengths, but different numbers of '=' characters.
	const limit = 10 << 20
	n := base64.StdEncoding.EncodedLen(limit)
	prefix := strings.TrimSuffix(pixelPNG, "=")
	body := prefix + strings.Repeat("A", n-len(prefix)-2)
	img.Data = body + "=="
	if err := ValidateImages([]Image{img}); err != nil {
		t.Fatalf("10 MiB: %v", err)
	}
	img.Data = body + "A="
	if err := ValidateImages([]Image{img}); err == nil {
		t.Fatal("accepted more than 10 MiB")
	}
}
