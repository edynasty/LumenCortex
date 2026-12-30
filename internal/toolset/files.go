package toolset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// maxAnchorRows bounds how many anchored rows one read_file returns; a model pages with start_line and
// end_line, and a header names the file's real line count.
const maxAnchorRows = 4000

var errWorkerReadLimit = errors.New("read_file worker output limit; request a smaller range")

// readFile preserves the single-file views: JSON for plain reads, Hashline text for ranges and anchors.
func (s *Set) readFile(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}
	if files, batch := args["files"]; batch {
		if len(args) != 1 {
			return protocol.ToolResult{}, errors.New("read_file: pass files alone, not alongside other arguments")
		}
		return s.readBatch(ctx, files)
	}
	req, err := parseReadRequest(args)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	view, err := s.readOne(ctx, req, nil, imageSlots(ctx, "read_file") > 0)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	content := view.Content
	if evalapi.CallDepth(ctx) > 0 {
		// The worker clips longer tool results as text. Keep JSON and anchored rows intact.
		if !view.Anchors {
			content = string(encodeRead(view, view, evalapi.MaxToolContent))
		}
		if content == "" || len(content) > evalapi.MaxToolContent {
			return protocol.ToolResult{}, errWorkerReadLimit
		}
	} else if !view.Anchors {
		content = string(textJSON(view))
	}
	if limit := resultBudget(ctx); !fitsResult(content, limit) {
		content = fitRead(view, view, content, limit)
		if content == "" {
			return protocol.ToolResult{}, errResultBudget
		}
	}
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}
	s.registerFileRead(view)
	out := protocol.ToolResult{OK: true, Content: content}
	if view.pixels != nil {
		out.Images = readAttachments(ctx, content, view)
	}
	return out, nil
}

// A read is only registered once its view is known to fit in the result. The native path and
// snapshot are private; the JSON fields retain the existing plain read shape and order.
type fileView struct {
	Bytes     int64  `json:"bytes"`
	Content   string `json:"content"`
	Path      string `json:"path"`
	Rev       string `json:"rev,omitempty"`
	Truncated bool   `json:"truncated"`
	Anchors   bool   `json:"anchors,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`

	pixels      *protocol.Image
	file        string
	doc         *editing.Doc
	from, shown int
}

func (s *Set) registerFileRead(view *fileView) {
	if view.doc != nil {
		s.edit.RegisterAnchoredRead(s.actor(), view.file, *view.doc, view.from, view.shown)
	} else if view.Rev != "" {
		s.edit.RegisterRead(s.actor(), view.file, view.Rev)
	}
}

func (s *Set) readOne(ctx context.Context, req readRequest, remaining *int, wantPixels bool) (*fileView, error) {
	if remaining != nil && *remaining == 0 {
		return nil, errBatchSourceLimit
	}
	file, rel, err := s.resolve(req.path, false)
	if err != nil {
		return nil, s.sanitizeToolError(err)
	}
	f, info, err := s.openRead(file)
	if err != nil {
		return nil, s.sanitizeToolError(err)
	}
	defer f.Close()
	if !info.Mode().IsRegular() {
		return nil, errors.New("read_file target is not a regular file")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Editable files need a whole-file revision even for a short preview. Larger files
	// cannot have one: read only their plain prefix, never hash it as the full file.
	size := info.Size()
	want := size
	if size > editing.MaxFileBytes {
		if req.anchors {
			return nil, errors.New("read_file with anchors needs the whole file, which is over the 4 MiB edit limit")
		}
		want = maxReadBytes
	}
	if remaining != nil && want > int64(*remaining) {
		return nil, errBatchSourceLimit
	}
	// Check all bytes that would contribute to a revision, not just the preview.
	// Stop on the first binary block and charge only the source bytes actually read.
	raw := make([]byte, want)
	binary := false
	var img *fileView
	for offset := 0; offset < len(raw); offset += maxReadBytes {
		block := raw[offset:min(offset+maxReadBytes, len(raw))]
		n, err := io.ReadFull(f, block)
		if remaining != nil {
			*remaining -= n
		}
		if err != nil {
			return nil, s.sanitizeToolError(err)
		}
		binary = bytes.IndexByte(block, 0) >= 0
		if offset == 0 {
			switch mediaType := http.DetectContentType(block); mediaType {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
				// GIF and RIFF magic can be ordinary ASCII. Their entire
				// canvas header fits in the first block. A failed header
				// check must still scan later text blocks for binary NULs.
				if !binary && size <= protocol.MaxImageBytes && (mediaType == "image/gif" || mediaType == "image/webp") && utf8.Valid(block) {
					if _, _, err := protocol.ImageDimensions(mediaType, bytes.NewReader(block), int(size)); err != nil {
						continue
					}
				}
				if req.anchors {
					return nil, errors.New("read_file: line ranges and anchors require text, not an image")
				}
				img, err = s.readImage(ctx, f, raw, rel, mediaType, size, remaining, wantPixels)
				if err != nil {
					return nil, err
				}
			}
		}
		if binary || img != nil {
			break
		}
	}
	// Do not spend a probe byte beyond the source cap, or register a prefix if the file grew.
	current, err := f.Stat()
	if err != nil {
		return nil, s.sanitizeToolError(err)
	}
	if current.Size() != size {
		return nil, errors.New("read_file target changed size while reading; read again")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img != nil {
		return img, nil
	}
	if binary {
		return nil, binaryReadError(ctx, rel, size, remaining != nil)
	}
	view := &fileView{file: file, Path: rel, Bytes: size, Anchors: req.anchors}
	if !req.anchors {
		if size <= editing.MaxFileBytes {
			view.Rev = editing.RevOf(raw)
		}
		view.Truncated = size > maxReadBytes
		if view.Truncated {
			raw = raw[:maxReadBytes]
			// Only trim an incomplete final rune. Preserve malformed bytes for encoding/json.
			for n := 1; n < utf8.UTFMax; n++ {
				if !utf8.FullRune(raw[len(raw)-n:]) {
					raw = raw[:len(raw)-n]
					break
				}
			}
		}
		view.Content = string(raw)
		return view, nil
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("read_file with anchors needs a UTF-8 file")
	}
	doc := editing.DecodeDoc(raw)
	total := len(doc.Lines)
	from, to := max(1, req.start), req.end
	if to == 0 || to > total {
		to = total
	}
	if total > 0 && from > total {
		return nil, fmt.Errorf("start_line %d is past the end of %s (%d lines)", from, rel, total)
	}
	if to < from {
		return nil, fmt.Errorf("end_line %d is before start_line %d", to, from)
	}
	shown := min(to, from+maxAnchorRows-1)
	span := doc.Starts[shown-1] + len(doc.Lines[shown-1]) - doc.Starts[from-1]
	if evalapi.CallDepth(ctx) > 0 && span > evalapi.MaxToolContent {
		return nil, errWorkerReadLimit
	}
	if remaining != nil && span > maxReadBytes {
		return nil, errBatchOutputLimit
	}
	view.doc, view.Rev, view.from, view.shown = &doc, doc.Rev, from, shown
	view.Content = editing.Render(rel, doc, from, shown)
	view.Truncated = shown < to
	if view.Truncated {
		view.Content += fmt.Sprintf("# rows %d-%d of %d; continue with start_line=%d\n", from, shown, total, shown+1)
	}
	return view, nil
}

// The first block was already charged and sniffed on the checked descriptor.
// A metadata-only read needs at most the header, even for a long JPEG APP chain.
func (s *Set) readImage(ctx context.Context, f *os.File, raw []byte, rel, mediaType string, size int64, remaining *int, wantPixels bool) (*fileView, error) {
	if size > protocol.MaxImageBytes {
		return nil, errors.New("read_file: image exceeds 10 MiB")
	}
	head := raw[:min(len(raw), maxReadBytes)]
	tail := io.LimitedReader{R: f, N: size - int64(len(head))}
	if remaining != nil {
		if tail.N > int64(*remaining) {
			return nil, errBatchSourceLimit
		}
		defer func(start int64) { *remaining -= int(start - tail.N) }(tail.N)
	}
	view := &fileView{Path: rel, Bytes: size, MediaType: mediaType}
	var r io.Reader
	if wantPixels {
		if int64(len(raw)) < size {
			raw = slices.Grow(raw, int(size)-len(raw))[:size]
		}
		if _, err := io.ReadFull(&tail, raw[len(head):]); err != nil {
			return nil, s.sanitizeToolError(err)
		}
		r = bytes.NewReader(raw)
	} else {
		r = io.MultiReader(bytes.NewReader(head), &tail)
	}
	w, h, err := protocol.ImageDimensions(mediaType, r, int(size))
	if err != nil {
		if bytes.IndexByte(head, 0) >= 0 {
			return nil, binaryReadError(ctx, rel, size, remaining != nil)
		}
		return nil, err
	}
	view.Width, view.Height = w, h
	// The receipt always describes the file, not its live projection. Avoid a
	// pixel decode if even the normalized canvas alone cannot fit the grant.
	if wantPixels && window.ImageTokens(protocol.FileBudgetDimensions(mediaType, raw, w, h)) <= resultBudget(ctx) {
		attachment, err := protocol.NormalizeImageFile(mediaType, raw)
		if err != nil {
			return nil, fmt.Errorf("read_file: %w", err)
		}
		view.pixels = &attachment
	}
	return view, nil
}

// Fit complete receipts first. Only then attach the visible images, in file order.
func readAttachments(ctx context.Context, content string, views ...*fileView) []protocol.Image {
	slots := imageSlots(ctx, "read_file")
	tokens := resultBudget(ctx) - window.Estimate(content) - window.Estimate(protocol.ToolImageMessage("read_file", protocol.ToolCallID(ctx), nil))
	var images []protocol.Image
	for _, view := range views {
		if len(images) == slots {
			break
		}
		cost := window.ImageTokens(view.pixels.BudgetDimensions())
		if cost > tokens {
			break
		}
		images = append(images, *view.pixels)
		tokens -= cost
	}
	return images
}

// The agent wraps a single tool error in JSON. Keep the guidance and path tail
// visible even when the escaped path alone would exceed the result share.
func binaryReadError(ctx context.Context, rel string, size int64, batch bool) error {
	limit := math.MaxInt // batches fit the complete row, including its error
	if !batch {
		limit = resultBudget(ctx)
	}
	for rel != "" {
		err := fmt.Errorf("read_file: text files only; binary NUL byte detected (%d bytes). Use a script or command to inspect metadata: %q", size, rel)
		if limit == math.MaxInt {
			return err
		}
		if len(err.Error()) <= maxErrorBytesInToolResult {
			wrapped, _ := json.Marshal(map[string]string{"error": err.Error()})
			if fitsResult(string(wrapped), limit) {
				return err
			}
		}
		rel = truncatePathTail(rel, len(rel)/2)
	}
	return errResultBudget
}

func (s *Set) listDir(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	limit := maxListEntries
	if raw, ok := args["limit"]; ok {
		n, err := parseNonNegativeIntArg(raw)
		if err != nil || n < 1 || n > maxListEntries {
			return protocol.ToolResult{}, fmt.Errorf("list_dir limit must be an integer between 1 and %d", maxListEntries)
		}
		limit = n
	}
	dir, rel, err := s.resolve(fmt.Sprint(args["path"]), false)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	truncated := len(entries) > limit
	if truncated {
		entries = entries[:limit]
	}
	items := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		items = append(items, map[string]any{"name": e.Name(), "dir": e.IsDir()})
	}
	return lookupRows(ctx, len(items), func(n int) []byte {
		raw, _ := json.Marshal(map[string]any{"path": rel, "entries": items[:n], "truncated": truncated || n < len(items)})
		return raw
	})
}

// writeFile creates or replaces a file. It commits through the editing engine: when the session has read
// the file at an older revision and the file changed since, the write is refused instead of silently
// dropping the other writer's change. base_rev makes that precondition explicit.
func (s *Set) writeFile(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	content := fmt.Sprint(args["content"])
	if len(content) > maxEditBytes {
		return protocol.ToolResult{}, errors.New("write_file content exceeds 4 MiB limit")
	}
	file, rel, err := s.resolve(fmt.Sprint(args["path"]), true)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	body := []byte(content)
	result, receipt, err := s.commitPlan(ctx, editing.Plan{
		Actor: s.actor(),
		Host:  s,
		Tool:  "write_file",
		Changes: []editing.FileChange{{
			Path: file, BaseRev: stringArg(args, "base_rev"), Content: &body,
			AllowCreate: true, RejectStaleRead: true,
		}},
	})
	if err != nil {
		return s.commitOutcome(result, receipt, err)
	}
	out, _ := json.Marshal(map[string]any{"path": rel, "bytes": len(content), "rev": result.Files[0].NewRev})
	return protocol.ToolResult{OK: true, Content: string(out), MutatesWorkspace: receiptWrote(receipt)}, nil
}

// replaceFile replaces one exact text occurrence. The replacement is computed against the bytes read
// here and committed only if the file still has that revision, so a concurrent change is never lost.
func (s *Set) replaceFile(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	file, rel, err := s.resolve(fmt.Sprint(args["path"]), false)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	raw, err := s.readChecked(file)
	if err != nil {
		return protocol.ToolResult{}, s.sanitizeToolError(err)
	}
	if len(raw) > maxEditBytes {
		return protocol.ToolResult{}, errors.New("replace target exceeds 4 MiB limit")
	}
	current := editing.RevOf(raw)
	expected := stringArg(args, "base_rev")
	if expected == "" {
		var reread bool
		expected, reread = s.edit.ReplacementReadRev(s.actor(), file)
		if reread {
			return s.editOutcome(&editing.Error{Code: editing.CodeUnknownRev, Path: rel, CurrentRev: current,
				Detail: "read history is unavailable; reread this file before replacing it"})
		}
	}
	if expected != "" && expected != current {
		return s.editOutcome(&editing.Error{Code: editing.CodeConflict, Path: rel, Rev: expected, CurrentRev: current,
			Detail: "file changed; reread before replacing"})
	}
	old := fmt.Sprint(args["old_text"])
	next := fmt.Sprint(args["new_text"])
	if old == "" {
		return protocol.ToolResult{}, errors.New("old_text is required")
	}
	source := string(raw)
	first := strings.Index(source, old)
	if first < 0 {
		return protocol.ToolResult{}, errors.New("old_text not found; reread the current text including whitespace")
	}
	if strings.LastIndex(source, old) != first {
		return protocol.ToolResult{}, errors.New("old_text is ambiguous; include more surrounding text")
	}
	splices := []editing.Splice{{Start: first, End: first + len(old), Text: next}}
	result, receipt, err := s.commitPlan(ctx, editing.Plan{
		Actor: s.actor(),
		Host:  s,
		Tool:  "replace_in_file",
		Changes: []editing.FileChange{{
			Path: file, BaseRev: current, Splices: splices,
		}},
	})
	if err != nil {
		return s.commitOutcome(result, receipt, err)
	}
	out, _ := json.Marshal(map[string]any{"path": rel, "replaced": true, "rev": result.Files[0].NewRev})
	return protocol.ToolResult{OK: true, Content: string(out), MutatesWorkspace: receiptWrote(receipt)}, nil
}
