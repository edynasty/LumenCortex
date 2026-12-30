package toolset

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const maxBatchReads = 8

// MaxBatchReadBytes caps the entire encoded batch, including optional hook feedback.
const MaxBatchReadBytes = maxReadBytes

var (
	errBatchSourceLimit = errors.New("read_file batch source limit (4 MiB); read separately")
	errBatchOutputLimit = errors.New("read_file batch output limit; read separately")
)

// Some providers require a plain object at the root. Dispatch enforces the two exclusive forms.
func readFileParameters(batch bool) map[string]any {
	fields := map[string]any{
		"path":       str(),
		"start_line": map[string]any{"type": "integer", "minimum": 1},
		"end_line":   map[string]any{"type": "integer", "minimum": 1},
		"anchors":    map[string]any{"type": "boolean"},
	}
	if !batch {
		return obj(fields, "path")
	}
	props := maps.Clone(fields)
	props["files"] = map[string]any{"type": "array", "minItems": 1, "maxItems": maxBatchReads, "items": obj(fields, "path")}
	return obj(props)
}

type readRequest struct {
	path       string
	start, end int
	anchors    bool
}

func parseReadRequest(args map[string]any) (readRequest, error) {
	for key := range args {
		switch key {
		case "path", "start_line", "end_line", "anchors":
		default:
			return readRequest{}, errors.New("read_file accepts only path, start_line, end_line and anchors per file")
		}
	}
	path, ok := args["path"].(string)
	if !ok || strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return readRequest{}, errors.New("read_file requires a non-empty path string")
	}
	req := readRequest{path: path}
	if value, present := args["start_line"]; present {
		start, err := parseNonNegativeIntArg(value)
		if err != nil || start == 0 {
			return readRequest{}, errors.New("start_line must be a positive integer")
		}
		req.start = start
	}
	if value, present := args["end_line"]; present {
		end, err := parseNonNegativeIntArg(value)
		if err != nil || end == 0 {
			return readRequest{}, errors.New("end_line must be a positive integer")
		}
		if end < req.start {
			return readRequest{}, fmt.Errorf("end_line %d is before start_line %d", end, req.start)
		}
		req.end = end
	}
	req.anchors = req.start != 0 || req.end != 0
	if value, present := args["anchors"]; present {
		anchors, ok := value.(bool)
		if !ok {
			return readRequest{}, errors.New("anchors must be a boolean")
		}
		if !anchors && req.anchors {
			return readRequest{}, errors.New("start_line and end_line show anchored rows; drop anchors=false or set anchors=true")
		}
		req.anchors = anchors
	}
	return req, nil
}

type batchReadResult struct {
	Index int    `json:"index"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	*fileView

	encoded []byte
	reserve int
}

// Reserve small results exactly and a useful preview for each later plain file.
// Anchor pages are indivisible: protect any that fit their equal share of the
// budget. Larger pages can still use spare room when their turn comes.
func (row *batchReadResult) prepare(share int) {
	const preview = 4 << 10 // even eight previews leave half the worker budget free
	switch {
	case row.fileView == nil || len(row.Content) <= preview:
		row.encoded = textJSON(row)
	case row.Anchors && len(row.Content) <= share:
		row.encoded = encodeRead(row.fileView, row, share)
	}
	if row.encoded != nil && len(row.encoded) <= share {
		row.reserve = len(row.encoded)
		return
	}
	if row.fileView != nil && !row.Anchors {
		row.reserve = preview
	} else {
		row.reserve = len(textJSON(batchReadResult{Index: row.Index, Error: errBatchOutputLimit.Error()}))
	}
}

// encodeRead fits the longest complete plain prefix into a JSON result. Measure
// metadata with the actual encoder (payload is the view or its enclosing row),
// then count textJSON's non-HTML-escaped string bytes without encoding rejected text.
// Nil means even the first rune or the entire requested anchor page cannot fit.
func encodeRead(view *fileView, payload any, room int) []byte {
	text := view.Content
	view.Content = ""
	left := room - len(textJSON(payload))
	view.Content = text
	if left < 0 {
		return nil
	}
	// A cut changes false to true, saving one byte, but a complete file must keep false.
	bonus := 0
	if !view.Truncated && !view.Anchors {
		bonus = 1
	}
	for i := 0; i < len(text); {
		r, width := utf8.DecodeRuneInString(text[i:])
		cost := width
		switch r {
		case '\\', '"', '\b', '\f', '\n', '\r', '\t':
			cost = 2
		case '\u2028', '\u2029':
			cost = 6
		default:
			if r < 0x20 || r == utf8.RuneError && width == 1 {
				cost = 6
			}
		}
		if cost > left+bonus || i+width == len(text) && cost > left {
			if view.Anchors || i == 0 {
				return nil
			}
			view.Content, view.Truncated = text[:i], true
			break
		}
		left -= cost
		i += width
	}
	return textJSON(payload)
}

// fitRead shortens a plain preview, never an anchor page, using the same UTF-8
// and full-file revision rules as the native byte cap. Recheck after scaling:
// the prefix may escape much more heavily than the rest of the file.
func fitRead(view *fileView, payload any, content string, tokens int) string {
	if view == nil || view.Anchors || tokens <= 0 {
		return ""
	}
	// The path and revision are fixed costs. Preserve at least the first rune
	// whenever it fits, even when the rest is mostly expensive HTML escapes.
	text, truncated := view.Content, view.Truncated
	_, first := utf8.DecodeRuneInString(text)
	if first == len(text) { // The over-budget view is already indivisible.
		return ""
	}
	view.Content, view.Truncated = text[:first], true
	minimum := string(textJSON(payload))
	view.Content, view.Truncated = text, truncated
	base := window.Estimate(minimum)
	if base > tokens {
		return ""
	}
	for cost := window.Estimate(content); cost > tokens; cost = window.Estimate(content) {
		room := len(minimum) + int(int64(len(content)-len(minimum))*int64(tokens-base)/int64(cost-base))
		content = string(encodeRead(view, payload, room))
	}
	return content
}

func (s *Set) readBatch(ctx context.Context, files any) (protocol.ToolResult, error) {
	// Validate the whole request before opening anything, including for direct Go callers.
	items, _ := files.([]any)
	if typed, ok := files.([]map[string]any); ok && len(typed) <= maxBatchReads {
		items = make([]any, len(typed))
		for i := range typed {
			items[i] = typed[i]
		}
	}
	if len(items) < 1 || len(items) > maxBatchReads {
		return protocol.ToolResult{}, fmt.Errorf("read_file: files must be an array of 1 to %d objects", maxBatchReads)
	}
	var requests [maxBatchReads]readRequest
	for i, item := range items {
		args, ok := item.(map[string]any)
		if !ok {
			return protocol.ToolResult{}, fmt.Errorf("files[%d] must be an object", i)
		}
		req, err := parseReadRequest(args)
		if err != nil {
			return protocol.ToolResult{}, fmt.Errorf("files[%d]: %w", i, err)
		}
		requests[i] = req
	}

	limit := MaxBatchReadBytes
	if evalapi.CallDepth(ctx) > 0 {
		limit = min(limit, evalapi.MaxToolContent)
	}
	remaining := editing.MaxFileBytes
	// Subtract the envelope and one comma between adjacent objects.
	available := limit - len(`{"results":[]}`) - (len(items) - 1)
	var rows [maxBatchReads]batchReadResult
	reserved := 0
	slots := imageSlots(ctx, "read_file")
	for i, req := range requests[:len(items)] {
		if err := ctx.Err(); err != nil {
			return protocol.ToolResult{}, err
		}
		view, err := s.readOne(ctx, req, &remaining, slots > 0)
		// A failed batch never carries attachments. They have no row IDs,
		// so a metadata-only image must also end the attachment prefix.
		if err != nil || view.MediaType != "" && view.pixels == nil {
			slots = 0
		} else if view.pixels != nil {
			slots--
		}
		row := &rows[i]
		row.Index, row.OK, row.fileView = i, err == nil, view
		if err != nil {
			row.Error = err.Error()
			if len(row.Error) > available {
				row.Error = errBatchOutputLimit.Error()
			}
		}
		row.prepare(available / len(items))
		reserved += row.reserve
	}

	for i := range rows[:len(items)] {
		row := &rows[i]
		reserved -= row.reserve
		room := available - reserved
		raw := row.encoded
		if raw == nil || len(raw) > room && row.fileView != nil && !row.Anchors {
			raw = encodeRead(row.fileView, row, room)
		}
		if raw == nil || len(raw) > room {
			*row = batchReadResult{Index: i, Error: errBatchOutputLimit.Error()}
			raw = textJSON(row)
		}
		row.encoded = raw
		available -= len(raw)
	}
	// Preserve the native allocation if the entire batch fits. Otherwise
	// share the call's tokens between rows, carrying unused tokens forward.
	content, ok := encodeBatch(rows[:len(items)])
	if tokens := resultBudget(ctx); !fitsResult(content, tokens) {
		tokens -= window.Estimate(`{"results":[]}`) + len(items) - 1
		for i := range rows[:len(items)] {
			row := &rows[i]
			share := tokens / (len(items) - i)
			if raw := string(row.encoded); !fitsResult(raw, share) {
				if cut := fitRead(row.fileView, row, raw, share); cut != "" {
					row.encoded = []byte(cut)
				} else {
					*row = batchReadResult{Index: i, Error: errResultBudget.Error()}
					row.encoded = textJSON(row)
				}
			}
			tokens -= window.Estimate(string(row.encoded))
		}
		if tokens < 0 {
			return protocol.ToolResult{}, errResultBudget
		}
		content, ok = encodeBatch(rows[:len(items)])
	}
	// A canceled call has no returned rows. Publish only completed, visible reads in input order.
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}
	var images []*fileView
	for i := range rows[:len(items)] {
		if view := rows[i].fileView; view != nil {
			s.registerFileRead(view)
			if ok && view.pixels != nil {
				images = append(images, view)
			}
		}
	}
	out := protocol.ToolResult{OK: ok, Content: content}
	if len(images) > 0 {
		out.Images = readAttachments(ctx, content, images...)
	}
	return out, nil
}

func encodeBatch(rows []batchReadResult) (string, bool) {
	var out strings.Builder
	out.WriteString(`{"results":[`)
	ok := true
	for i := range rows {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(rows[i].encoded)
		ok = ok && rows[i].OK
	}
	out.WriteString("]}")
	return out.String(), ok
}
