package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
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

// Real cwebp output for each WebP header layout.
const (
	webpVP8  = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoMAA8AAgA0JaQAA3AA/vv9UAA="
	webpVP8L = "UklGRigAAABXRUJQVlA4TBsAAAAvAAJAAAcQEf0PCAkS/6+3EdH/jP/85z//HwIA"
	webpVP8X = "UklGRlYAAABXRUJQVlA4WAoAAAAQAAAAEgAAGgAAQUxQSAoAAAABB9C/iAhERP8DVlA4ICYAAADQAgCdASoTABsAPpFEnUqlo6KhqAgAsBIJaQAAPaOgAP74zxrAAA=="
)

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
		{"VP8", "image/webp", webpVP8, 12, 15},
		{"VP8L", "image/webp", webpVP8L, 513, 257},
		{"VP8X", "image/webp", webpVP8X, 19, 27},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			img := Image{MIMEType: tc.mime, Data: tc.data}
			if err := ValidateImages([]Image{img}); err != nil {
				t.Fatal(err)
			}
			images := []Image{img}
			if err := NormalizeImages(images); err != nil || images[0] != img {
				t.Fatalf("small image was not preserved byte-for-byte: %v", err)
			}
			if w, h := img.BudgetDimensions(); w != tc.w || h != tc.h {
				t.Fatalf("canvas %dx%d, want %dx%d", w, h, tc.w, tc.h)
			}
			img.MIMEType = "image/png"
			if tc.mime == img.MIMEType {
				img.MIMEType = "image/jpeg"
			}
			if ValidateImages([]Image{img}) == nil || NormalizeImages([]Image{img}) == nil {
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

func TestNormalizeAnimatedWebP(t *testing.T) {
	// Wrap real compressed pixels in two ANMF frames. A frame contains its
	// own chunks, not a complete standalone RIFF file.
	le := binary.LittleEndian
	put24 := func(b []byte, n int) { b[0], b[1], b[2] = byte(n), byte(n>>8), byte(n>>16) }
	frame := func(encoded string, bounds image.Rectangle) []byte {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		pixels := raw[12:]
		if encoded == webpVP8X {
			pixels = raw[30:] // ALPH + VP8
		}
		b := make([]byte, 16, 16+len(pixels))
		put24(b, bounds.Min.X/2)
		put24(b[3:], bounds.Min.Y/2)
		put24(b[6:], bounds.Dx()-1)
		put24(b[9:], bounds.Dy()-1)
		put24(b[12:], 100)
		return append(b, pixels...)
	}
	animation := func(w, h int, first, second []byte) []byte {
		b := []byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x12\x00\x00\x00")
		b = append(b, make([]byte, 6)...)
		put24(b[24:], w-1)
		put24(b[27:], h-1)
		b = append(b, "ANIM\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
		for _, f := range [][]byte{first, second} {
			b = append(b, "ANMF"...)
			b = le.AppendUint32(b, uint32(len(f)))
			b = append(b, f...)
		}
		le.PutUint32(b[4:], uint32(len(b)-8))
		return b
	}
	lossy := frame(webpVP8, image.Rect(8, 4, 20, 19))
	lossless := frame(webpVP8L, image.Rect(0, 0, 513, 257))
	alpha := frame(webpVP8X, image.Rect(0, 0, 19, 27))
	for name, first := range map[string][]byte{"lossy": lossy, "lossless": lossless, "alpha": alpha} {
		raw := animation(513, 257, first, alpha)
		original := Image{MIMEType: "image/webp", Data: base64.StdEncoding.EncodeToString(raw)}
		images := []Image{original}
		if err := NormalizeImages(images); err != nil || images[0] != original {
			t.Fatalf("%s: changed or rejected a fitting animation: %v", name, err)
		}
	}
	for _, scale := range []bool{false, true} {
		w, h := 513, 257
		if scale {
			w, h = 3136, 514
		}
		raw := animation(w, h, lossy, lossless)
		x, y := 8, 4
		if scale {
			w, h, x, y = 1568, 257, 4, 2
		} else {
			raw = append(raw, "JUNK"...)
			raw = le.AppendUint32(raw, 500*1024)
			raw = append(raw, make([]byte, 500*1024)...)
			le.PutUint32(raw[4:], uint32(len(raw)-8))
		}
		got, err := NormalizeImageFile("image/webp", raw)
		if err != nil || got.MIMEType != "image/png" {
			t.Fatalf("scale=%t: expected transparent first frame: %s, %v", scale, got.MIMEType, err)
		}
		img, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(got.Data)))
		if err != nil || img.Bounds() != image.Rect(0, 0, w, h) {
			t.Fatalf("scale=%t: wrong logical canvas: %v", scale, err)
		}
		_, _, _, outside := img.At(x-1, y).RGBA()
		_, _, _, inside := img.At(x, y).RGBA()
		if outside != 0 || inside != 0xffff {
			t.Fatalf("scale=%t: misplaced first frame: outside alpha=%d, inside=%d", scale, outside, inside)
		}
	}

	corrupt := slices.Clone(lossy[:16+8+10]) // valid VP8 header without compressed pixels
	le.PutUint32(corrupt[20:], 10)
	huge := slices.Clone(lossless)
	le.PutUint32(huge[25:], 0x0fffffff) // inner VP8L claims 16384 x 16384
	badLength := slices.Clone(lossy)
	le.PutUint32(badLength[20:], 0xffffffff)
	for name, raw := range map[string][]byte{
		"invalid pixels":       animation(513, 257, corrupt, alpha),
		"inner dimensions":     animation(513, 257, huge, alpha),
		"invalid chunk length": animation(513, 257, badLength, alpha),
		"oversized canvas":     animation(16384, 16384, lossy, alpha),
		"frame outside canvas": animation(19, 27, lossy, alpha),
		"short second frame":   animation(513, 257, lossy, alpha[:8]),
	} {
		if _, err := NormalizeImageFile("image/webp", raw); err == nil {
			t.Errorf("accepted WebP with %s", name)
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
			for _, check := range []func([]Image) error{ValidateImages, NormalizeImages} {
				if err := check([]Image{img}); err == nil {
					t.Fatal("accepted invalid attachment")
				} else if len(img.Data) > 16 && strings.Contains(err.Error(), img.Data) {
					t.Fatal("error disclosed attachment")
				}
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
	if ValidateImages([]Image{img}) == nil || NormalizeImages([]Image{img}) == nil {
		t.Fatal("accepted more than 10 MiB")
	}
}

func TestNormalizeImageDimensionsAndBytes(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2400, 1600))); err != nil {
		t.Fatal(err)
	}
	img, err := NormalizeImageFile("image/png", buf.Bytes())
	if err != nil || img.MIMEType != "image/jpeg" || img.decodedSize() > 500*1024 {
		t.Fatalf("large screenshot became %s (%d bytes): %v", img.MIMEType, img.decodedSize(), err)
	}
	if w, h := img.BudgetDimensions(); w != 1568 || h != 1045 || ValidateImages([]Image{img}) != nil {
		t.Fatalf("invalid scaled JPEG or aspect ratio: %dx%d", w, h)
	}

	// Neither exact limit should trigger a lossy conversion. Exceeding just
	// the byte target must still transcode without changing the dimensions.
	buf.Reset()
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1568))); err != nil {
		t.Fatal(err)
	}
	buf.Write(make([]byte, 500*1024-buf.Len()))
	original := Image{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
	images := []Image{original}
	if err := NormalizeImages(images); err != nil || images[0] != original {
		t.Fatalf("changed a fitting attachment: %v", err)
	}
	buf.WriteByte(0)
	img, err = NormalizeImageFile("image/png", buf.Bytes())
	if w, h := img.BudgetDimensions(); err != nil || img.MIMEType != "image/jpeg" || w != 1 || h != 1568 || img.decodedSize() > 500*1024 {
		t.Fatalf("byte-only conversion: %s %dx%d: %v", img.MIMEType, w, h, err)
	}
}

func TestNormalizeImageUsesActualAlpha(t *testing.T) {
	const width = 3136
	canvas := image.NewNRGBA(image.Rect(0, 0, width, 2))
	for y := range 2 {
		canvas.SetNRGBA(0, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		canvas.SetNRGBA(1, y, color.NRGBA{R: 255}) // invisible color must not bleed
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatal(err)
	}
	img, err := NormalizeImageFile("image/png", buf.Bytes())
	if err != nil || img.MIMEType != "image/png" {
		t.Fatalf("lost transparency: %s, %v", img.MIMEType, err)
	}
	decoded, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(img.Data)))
	if err != nil || decoded.Bounds() != image.Rect(0, 0, 1568, 1) {
		t.Fatalf("bad transparent canvas: %v", err)
	}
	edge := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	if _, _, _, alpha := decoded.At(1, 0).RGBA(); alpha != 0 || edge.A < 126 || edge.A > 129 || min(edge.R, edge.G, edge.B) < 253 {
		t.Fatalf("lost alpha or introduced a dark fringe: edge=%v background alpha=%d", edge, alpha)
	}
	palette := color.Palette{color.White, color.Transparent}
	frame := image.NewPaletted(canvas.Bounds(), palette)
	for _, want := range []string{"image/jpeg", "image/png"} {
		buf.Reset()
		if err := gif.Encode(&buf, frame, nil); err != nil {
			t.Fatal(err)
		}
		img, err := NormalizeImageFile("image/gif", buf.Bytes())
		if err != nil || img.MIMEType != want {
			t.Fatalf("GIF palette: got %s, want %s: %v", img.MIMEType, want, err)
		}
		frame.SetColorIndex(0, 0, 1)
	}
}

func TestNormalizeImageKeepsQualityFloorAboveTarget(t *testing.T) {
	canvas := image.NewGray(image.Rect(0, 0, 1200, 1200))
	_, _ = rand.NewChaCha8([32]byte{}).Read(canvas.Pix)
	var raw, floor bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&raw, canvas); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&floor, canvas, &jpeg.Options{Quality: 50}); err != nil {
		t.Fatal(err)
	}
	img, err := NormalizeImageFile("image/png", raw.Bytes())
	if err != nil || img.MIMEType != "image/jpeg" || floor.Len() <= 500*1024 || img.Data != base64.StdEncoding.EncodeToString(floor.Bytes()) {
		t.Fatalf("over-budget quality floor lost: final=%d, want=%d: %v", img.decodedSize(), floor.Len(), err)
	}
}

func TestNormalizeImageRejectsCorruptPixelsAndHugeCanvas(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(pixelPNG)
	if err != nil {
		t.Fatal(err)
	}
	raw[45] ^= 1 // intact IHDR, invalid IDAT
	var gifData bytes.Buffer
	if err := gif.Encode(&gifData, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint16(gifData.Bytes()[6:8], 16384)
	binary.LittleEndian.PutUint16(gifData.Bytes()[8:10], 16384)
	for mime, data := range map[string][]byte{"image/png": raw, "image/gif": gifData.Bytes()} {
		images := []Image{{MIMEType: mime, Data: base64.StdEncoding.EncodeToString(data)}}
		if err := ValidateImages(images); err != nil {
			t.Fatalf("unexpected header-only validation error: %v", err)
		}
		if err := NormalizeImages(images); err == nil || strings.Contains(err.Error(), images[0].Data) {
			t.Fatalf("unsafe intake of %s", mime)
		}
	}
}
