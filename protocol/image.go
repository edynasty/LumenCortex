package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"regexp"
	"strings"
)

// Image is an inline attachment. Data is standard padded base64, not a data URL.
type Image struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

const (
	// MaxImages bounds one user message or one assistant group of tool results.
	MaxImages = 4
	// MaxImageBytes is the per-attachment limit after base64 decoding.
	MaxImageBytes = 10 << 20
	maxImageSide  = 16384
)

var strictBase64 = base64.StdEncoding.Strict()

var mcpImageSource = regexp.MustCompile(`^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$`)

// CanReturnImages restricts live attachments to addressed MCP and local file reads.
func (c ToolCall) CanReturnImages() bool {
	return strings.TrimSpace(c.ID) != "" && (c.Name == "read_file" || mcpImageSource.MatchString(c.Name))
}

// ToolImageMessage is the labelled wire projection for adapters whose tool role
// only accepts text. Budget it even on adapters with native tool-result images.
func ToolImageMessage(name, toolCallID string, images []Image) Message {
	source := "MCP tool"
	if name == "read_file" {
		source = name
	}
	return Message{Role: "user", Content: fmt.Sprintf("[%s images, toolCallId=%q]", source, toolCallID), Images: images}
}

// ValidateMessageImages admits user attachments and live tool results only. An
// image on a tool row must belong to the adjacent, paired assistant call; a
// tool name alone is not sufficient. The window pairs all rows before dispatch.
func ValidateMessageImages(messages []Message, index int) error {
	m := messages[index]
	if len(m.Images) == 0 || m.Role == "user" {
		return ValidateImages(m.Images)
	}
	if m.Role == "tool" && m.Origin == "" {
		start := index - 1
		for start >= 0 && messages[start].Role == "tool" {
			start--
		}
		// Adapters validate image rows, not text siblings. Check the whole
		// contiguous result group regardless of the attachment's position.
		count := 0
		for i := start + 1; i < len(messages) && messages[i].Role == "tool"; i++ {
			if i != index && messages[i].ToolCallID == m.ToolCallID {
				return errors.New("duplicate image tool result")
			}
			count += len(messages[i].Images)
		}
		if count > MaxImages {
			return fmt.Errorf("at most %d images per tool group", MaxImages)
		}
		if start >= 0 && messages[start].Role == "assistant" {
			matched := false
			for _, c := range messages[start].ToolCalls {
				if c.ID != m.ToolCallID {
					continue
				}
				if matched || c.Name != m.Name || !c.CanReturnImages() {
					return errors.New("invalid or ambiguous image tool call")
				}
				matched = true
			}
			if matched {
				return ValidateImages(m.Images)
			}
		}
	}
	return errors.New("images require a user message or a paired MCP or read_file result")
}

// ValidateImages checks a single message's attachments without materializing the
// decoded files or decompressing pixels. Errors never contain attachment data.
func ValidateImages(images []Image) error {
	if len(images) > MaxImages {
		return fmt.Errorf("at most %d images per message", MaxImages)
	}
	for i, img := range images {
		if err := img.validate(); err != nil {
			return fmt.Errorf("image %d: %w", i+1, err)
		}
	}
	return nil
}

func (img Image) decodedSize() int {
	size := len(img.Data) / 4 * 3
	if strings.HasSuffix(img.Data, "==") {
		return size - 2
	}
	if strings.HasSuffix(img.Data, "=") {
		return size - 1
	}
	return size
}

func (img Image) header() (int, int, error) {
	if len(img.Data) == 0 || len(img.Data)%4 != 0 {
		return 0, 0, errors.New("expected non-empty padded base64")
	}
	return img.dimensions(img.Data)
}

func (img Image) validate() error {
	if _, _, err := img.header(); err != nil {
		return err
	}
	size := img.decodedSize()
	// Strict checks unused trailing bits. Compare the byte count too: the
	// streaming decoder ignores CR/LF and can accept padding at a read boundary.
	n, err := io.Copy(io.Discard, base64.NewDecoder(strictBase64, strings.NewReader(img.Data)))
	if err != nil || n != int64(size) {
		return errors.New("invalid base64 image data")
	}
	return nil
}

const budgetImagePrefix = 256 << 10 // encoded bytes

// BudgetDimensions reads only a bounded header prefix on repeated window builds.
// If metadata (notably JPEG APP segments) hides the dimensions, reserve the
// maximum accepted canvas. This is not a substitute for admission validation.
func (img Image) BudgetDimensions() (width, height int) {
	w, h, err := img.dimensions(img.Data[:min(len(img.Data), budgetImagePrefix)])
	if err != nil {
		return maxImageSide, maxImageSide
	}
	return w, h
}

// FileBudgetDimensions predicts the normalized canvas before decoding pixels.
// Only a pass-through JPEG can hide dimensions behind long metadata.
func FileBudgetDimensions(mediaType string, data []byte, w, h int) (int, int) {
	if max(w, h) > imageTargetSide || len(data) > imageTargetBytes {
		return scaledDimensions(w, h)
	}
	prefix := base64.StdEncoding.DecodedLen(budgetImagePrefix)
	if mediaType == "image/jpeg" && len(data) > prefix {
		if _, _, err := ImageDimensions(mediaType, bytes.NewReader(data[:prefix]), len(data)); err != nil {
			return maxImageSide, maxImageSide
		}
	}
	return w, h
}

func (img Image) dimensions(data string) (int, int, error) {
	r := base64.NewDecoder(strictBase64, strings.NewReader(data))
	return ImageDimensions(img.MIMEType, r, img.decodedSize())
}

// ImageDimensions validates the declared type and canvas without decoding pixels.
// size is the complete file length, even when r supplies only a bounded prefix.
func ImageDimensions(mediaType string, r io.Reader, size int) (int, int, error) {
	if size > MaxImageBytes {
		return 0, 0, errors.New("decoded image exceeds 10 MiB")
	}
	var cfg image.Config
	var err error
	switch mediaType {
	case "image/png":
		cfg, err = png.DecodeConfig(r)
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(r)
	case "image/gif":
		cfg, err = gif.DecodeConfig(r)
	case "image/webp":
		cfg, err = webpConfig(r, size)
	default:
		return 0, 0, errors.New("unsupported image MIME type (expected image/png, image/jpeg, image/gif or image/webp)")
	}
	if err != nil {
		return 0, 0, errors.New("invalid image header or base64, or MIME type mismatch")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		return 0, 0, fmt.Errorf("image dimensions must be between 1 and %d pixels per side", maxImageSide)
	}
	return cfg.Width, cfg.Height, nil
}

// WebP has no standard library DecodeConfig. Read the RIFF envelope and just
// the first frame header (simple files) or canvas (extended/animated files).
func webpConfig(r io.Reader, size int) (image.Config, error) {
	var b [30]byte
	if _, err := io.ReadFull(r, b[:20]); err != nil {
		return image.Config{}, err
	}
	le := binary.LittleEndian
	chunk := le.Uint32(b[16:20])
	if string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" ||
		le.Uint32(b[4:8]) != uint32(size-8) || chunk > uint32(size-20) {
		return image.Config{}, errors.New("invalid WebP container")
	}
	if _, err := io.ReadFull(r, b[20:20+min(chunk, 10)]); err != nil {
		return image.Config{}, err
	}
	if string(b[12:16]) == "VP8X" && chunk == 10 && size > len(b) && le.Uint32(b[20:24])&^0x3e == 0 {
		return image.Config{Width: int(le.Uint32(b[24:28])&0xffffff) + 1, Height: int(le.Uint32(b[26:30])>>8) + 1}, nil
	}
	return webpFrameConfig(string(b[12:16]), b[20:20+min(chunk, 10)])
}

// The same compressed frame headers occur in simple WebP files and inside ANMF.
func webpFrameConfig(kind string, b []byte) (image.Config, error) {
	le := binary.LittleEndian
	switch kind {
	case "VP8 ":
		if len(b) >= 10 && b[0]&1 == 0 && string(b[3:6]) == "\x9d\x01\x2a" {
			return image.Config{Width: int(le.Uint16(b[6:8]) & 0x3fff), Height: int(le.Uint16(b[8:10]) & 0x3fff)}, nil
		}
	case "VP8L":
		if len(b) >= 5 && b[0] == 0x2f && b[4]&0xe0 == 0 {
			bits := le.Uint32(b[1:5])
			return image.Config{Width: int(bits&0x3fff) + 1, Height: int(bits>>14&0x3fff) + 1}, nil
		}
	}
	return image.Config{}, errors.New("invalid WebP frame header")
}
