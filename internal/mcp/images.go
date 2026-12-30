package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

const (
	// Room for padded base64 files in addition to the usual JSON-RPC
	// envelope. Requests and non-image results keep their caps.
	maxEncodedImage = (protocol.MaxImageBytes + 2) / 3 * 4
	maxReplyBytes   = MaxMessageBytes + protocol.MaxImages*maxEncodedImage
)

// Only a reply's result may consume the extra space. Bound the JSON structure
// before decoding into slices and maps: a large array of tiny elements must
// not be able to turn that allowance into millions of Go objects.
func (msg *envelope) withinLimit(size int) bool {
	if size <= MaxMessageBytes {
		return true
	}
	if msg.Method != "" || msg.Error != nil || size > maxReplyBytes {
		return false
	}
	// This cheap structural preflight is only an upper bound. Charge all
	// unrecognized fields (including ignored metadata) after decoding.
	msg.extra = size - MaxMessageBytes
	run := 0
	for _, b := range msg.Result {
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '+' || b == '/' {
			run++
			if run > 1024 {
				size--
			}
		} else {
			run = 0
		}
	}
	return size <= MaxMessageBytes
}

// decodeResult runs after credential reflection checks on the original reply.
// An explicit server limit applies to the whole wire result, images included.
// Otherwise charge the text cap only after detaching the image bytes.
func (cfg Config) decodeResult(raw json.RawMessage, extra int, dst any) error {
	result, tool := dst.(*CallToolResult)
	if !tool && (extra > 0 || len(raw) > MaxMessageBytes) {
		return ErrMessageTooLarge
	}
	if tool && cfg.MaxResultBytes > 0 && len(raw) > cfg.maxResultBytes() {
		return ErrToolResultTooLarge
	}
	if dst == nil || len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var decoded CallToolResult
	if tool {
		dst = &decoded
	}
	if json.Unmarshal(raw, dst) != nil {
		return errors.New("invalid mcp response result")
	}
	if !tool {
		return nil
	}
	if cfg.Session != nil {
		decoded.boundID = sessionIDFromResult(decoded, cfg.Session.SessionIDField)
	}
	var media imageCollector
	decoded.detach(&media)
	if extra > media.payloadBytes {
		return ErrMessageTooLarge
	}
	decoded.images = media.images
	text, err := json.Marshal(decoded)
	if err != nil {
		return err
	}
	if len(text) > cfg.maxResultBytes() {
		return ErrToolResultTooLarge
	}
	*result = decoded
	return nil
}

// ExtractImages takes the validated attachments once. Clients detach them
// before exposing a result to a caller, so even direct JSON serialization is
// safe. Results supplied in memory use the same conversion on first access.
func (r *CallToolResult) ExtractImages() []protocol.Image {
	if r.images != nil {
		images := r.images
		r.images = nil
		return images
	}
	var x imageCollector
	r.detach(&x)
	return x.images
}

func (r *CallToolResult) detach(x *imageCollector) {
	for i := range r.Content {
		c := &r.Content[i]
		if c.Type == "image" || c.Data != "" && isImageMIME(c.MimeType) {
			data := c.Data
			if data == "" {
				if imageURL.MatchString(c.URI) {
					data = c.URI
				} else if imageURL.MatchString(c.Text) {
					data = c.Text
				}
			}
			*c = ToolContent{Type: "text", Text: x.payload(c.MimeType, data)}
			continue
		}
		c.Type = x.inline(c.Type)
		c.Text = x.inline(c.Text)
		c.Data = x.inline(c.Data)
		c.URI = x.inline(c.URI)
		c.Name = x.inline(c.Name)
		c.MimeType = x.inline(c.MimeType)
		x.structured(c.Resource)
	}
	x.structured(r.StructuredContent)
	// Servers commonly mirror a blob under another key, or serialize the
	// structured result into text before the corresponding image block.
	if len(x.summaries) != 0 {
		for i := range r.Content {
			c := &r.Content[i]
			c.Text = x.scrub(c.Text)
			c.Data = x.scrub(c.Data)
			c.URI = x.scrub(c.URI)
			c.Name = x.scrub(c.Name)
			c.MimeType = x.scrub(c.MimeType)
			x.scrubJSON(c.Resource)
		}
		x.scrubJSON(r.StructuredContent)
	}
}

type imageCollector struct {
	payloadBytes int
	images       []protocol.Image
	originals    [protocol.MaxImages]protocol.Image // deduplicate before transcoding
	summaries    map[string]string
}

func isImageMIME(mime string) bool {
	mime = strings.TrimSpace(mime)
	return len(mime) >= len("image/") && strings.EqualFold(mime[:len("image/")], "image/")
}

func (x *imageCollector) payload(mime, data string) string {
	var summary string
	if len(data) >= len("data:image/") && strings.EqualFold(data[:len("data:image/")], "data:image/") {
		header, body, ok := strings.Cut(data[5:], ",")
		if !ok || len(header) > 256 || !strings.HasSuffix(strings.ToLower(header), ";base64") {
			summary = "[MCP image omitted: invalid data URL]"
		}
		mime, _, _ = strings.Cut(header, ";")
		data = body
	}
	x.payloadBytes += len(data)
	if summary == "" {
		if mime == "" {
			mime = sniffBlob(data)
		}
		img := protocol.Image{MIMEType: strings.ToLower(strings.TrimSpace(mime)), Data: data}
		for _, previous := range x.originals[:len(x.images)] {
			if previous.Data == data {
				if previous.MIMEType != img.MIMEType {
					return "[MCP image omitted: MIME type mismatch]"
				}
				return x.summaries[data]
			}
		}
		attachment := []protocol.Image{img}
		if len(x.images) >= protocol.MaxImages {
			summary = fmt.Sprintf("[MCP image omitted: maximum %d images]", protocol.MaxImages)
		} else if err := protocol.NormalizeImages(attachment); err != nil {
			summary = fmt.Sprintf("[MCP image omitted: %s]", err)
			// Never echo a server-supplied type on validation failure.
			if len(data) >= maxEncodedImage {
				switch img.MIMEType {
				case "image/png", "image/jpeg", "image/gif", "image/webp":
					w, h := img.BudgetDimensions()
					summary = fmt.Sprintf("[MCP image omitted: %s (budget %dx%d); %s]", img.MIMEType, w, h, err)
				}
			}
		} else {
			x.originals[len(x.images)] = img
			x.images = append(x.images, attachment[0])
			w, h := attachment[0].BudgetDimensions()
			summary = fmt.Sprintf("[MCP image %d: %s %dx%d; image bytes omitted from text (live vision models only)]", len(x.images), attachment[0].MIMEType, w, h)
		}
	}
	// Bad, short image values are often unrelated ordinary identifiers.
	// An exact whole-field mirror must at least span the 12-byte signature
	// probe. Embedded matches below use the stricter 32-character minimum.
	if len(data) >= 16 {
		if x.summaries == nil {
			x.summaries = make(map[string]string)
		}
		x.summaries[data] = summary
	}
	return summary
}

// Include malformed and unsupported image URLs in the match: rejecting an
// attachment must not leave its payload in prose, Markdown or JSON text.
var imageURL = regexp.MustCompile(`(?i)data:image/`)

func (x *imageCollector) inline(s string) string {
	var out strings.Builder
	for {
		start := imageURL.FindStringIndex(s)
		if start == nil {
			if out.Len() == 0 {
				return s
			}
			out.WriteString(s)
			return out.String()
		}
		out.WriteString(s[:start[0]])
		s = s[start[0]:]
		const delimiters = " \t\r\n\"'<>`()[]{}"
		end := strings.IndexAny(s, delimiters)
		if end == -1 {
			end = len(s)
		}
		// A wrapped or whitespace-prefixed payload is malformed, not prose.
		// Consume its long continuations too so that rejection cannot leak them.
		for end < len(s) && (s[end] == '\n' || s[end] == '\r' || s[end-1] == ',') {
			next := strings.TrimLeft(s[end:], " \t\r\n")
			length := strings.IndexAny(next, delimiters)
			if length < 0 {
				length = len(next)
			}
			if length < 32 || encodedRun.FindString(next[:length]) != next[:length] {
				break
			}
			end = len(s) - len(next) + length
		}
		url := strings.TrimRight(s[:end], ".;,:")
		out.WriteString(x.payload("", url))
		s = s[len(url):]
	}
}

// ResourceContents.mimeType is optional. Sniff only the signature; the
// standard protocol image validator still checks the entire attachment.
func sniffBlob(data string) string {
	if len(data) < 16 {
		return ""
	}
	var prefix [12]byte
	n, err := base64.StdEncoding.Decode(prefix[:], []byte(data[:16]))
	if err != nil {
		return ""
	}
	mime := http.DetectContentType(prefix[:n])
	if isImageMIME(mime) {
		return mime
	}
	return ""
}

func (x *imageCollector) structured(value any) any {
	switch v := value.(type) {
	case map[string]any:
		mime, _ := v["mimeType"].(string)
		if blob, ok := v["blob"].(string); ok && mime == "" {
			mime = sniffBlob(blob)
		}
		if v["type"] == "image" || isImageMIME(mime) {
			for _, key := range []string{"data", "blob", "base64"} {
				if data, ok := v[key].(string); ok {
					delete(v, key)
					text, _ := v["text"].(string)
					v["text"] = strings.TrimSpace(text + " " + x.payload(mime, data))
				}
			}
		}
		// Stable ordering when more than one structured attachment is present.
		for _, key := range slices.Sorted(maps.Keys(v)) {
			item := x.structured(v[key])
			if imageURL.MatchString(key) {
				delete(v, key)
				key = x.inline(key)
			}
			v[key] = item
		}
	case []any:
		for i := range v {
			v[i] = x.structured(v[i])
		}
	case string:
		return x.inline(v)
	}
	return value
}

func (x *imageCollector) scrubJSON(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if replacement, ok := x.summaries[key]; ok && len(key) >= 32 {
				delete(v, key)
				key = replacement
			}
			v[key] = x.scrubJSON(item)
		}
	case []any:
		for i := range v {
			v[i] = x.scrubJSON(v[i])
		}
	case string:
		return x.scrub(v)
	}
	return value
}

var encodedRun = regexp.MustCompile(`[A-Za-z0-9+/]{32,}={0,2}`)

func (x *imageCollector) scrub(s string) string {
	if summary, ok := x.summaries[s]; ok {
		return summary
	}
	if len(s) < 32 || !encodedRun.MatchString(s) {
		return s
	}
	return encodedRun.ReplaceAllStringFunc(s, func(token string) string {
		if summary, ok := x.summaries[token]; ok {
			return summary
		}
		return token
	})
}
