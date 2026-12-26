package window

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func windowPNG(t *testing.T, w, h int, level png.CompressionLevel) protocol.Image {
	t.Helper()
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: level}
	if err := encoder.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return protocol.Image{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
}

func TestEstimateImageTilesNotEncodedBytes(t *testing.T) {
	text := user("compare these")
	msg := text
	msg.Images = []protocol.Image{windowPNG(t, 512, 512, png.DefaultCompression)}
	one := Estimate(msg) - Estimate(text)
	if one < 350 || one > 2000 {
		t.Fatalf("unreasonable single-tile cost: %d", one)
	}
	msg.Images[0] = windowPNG(t, 512, 512, png.NoCompression)
	if got := Estimate(msg) - Estimate(text); got != one {
		t.Fatalf("same canvas with different compression costs %d instead of %d", got, one)
	}
	msg.Images[0] = windowPNG(t, 513, 512, png.DefaultCompression)
	two := Estimate(msg) - Estimate(text)
	msg.Images[0] = windowPNG(t, 513, 513, png.DefaultCompression)
	four := Estimate(msg) - Estimate(text)
	if two <= one || four <= two || four < 4*350 {
		t.Fatalf("tile boundaries: one=%d two=%d four=%d", one, two, four)
	}
	msg.Images = append(msg.Images, msg.Images[0])
	other := user("still text")
	messages := []protocol.Message{other, msg, msg}
	legacy, err := json.Marshal([]protocol.Message{other, text, text})
	if err != nil {
		t.Fatal(err)
	}
	if got := Estimate(messages) - EstimateBytes(legacy); got != 4*four {
		t.Fatalf("slice image cost %d, want %d", got, 4*four)
	}
	if len(messages[1].Images) != 2 || messages[1].Images[0].Data == "" {
		t.Fatal("estimate mutated the transcript")
	}
}

func TestWindowImageBudgetAndWithholding(t *testing.T) {
	msg := protocol.Message{Role: "user", Origin: protocol.OriginSteer, Images: []protocol.Image{windowPNG(t, 1, 1, png.DefaultCompression)}}
	in := Input{State: user("state"), Transcript: entries(msg)}
	cost := Fixed(in) + Estimate(msg)
	if _, err := Build(in, Budget{Context: cost - 1}); !errors.Is(err, ErrOverflow) {
		t.Fatalf("image-only row did not exhaust the budget: %v", err)
	}
	got, err := Build(in, Budget{Context: cost})
	if err != nil || got.Tokens != cost || len(got.Messages) != 2 || len(got.Messages[1].Images) != 1 {
		t.Fatalf("lost a fitting image-only row: %+v, %v", got, err)
	}
	redacted := Withhold(msg)
	if redacted.Images != nil || redacted.Content != WithheldContent || redacted.Role != msg.Role || redacted.Origin != msg.Origin {
		t.Fatalf("withheld row leaked its image or lost metadata: %+v", redacted)
	}
	if msg.Images[0].Data == "" {
		t.Fatal("withholding mutated stored attachment")
	}
}
