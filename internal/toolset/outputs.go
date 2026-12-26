package toolset

import (
	"context"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/streambuf"
	"github.com/edynasty/LumenCortex/protocol"
)

// ToolReadOutput reads retained bytes from a bash or MCP result.
const ToolReadOutput = "read_output"

// OutputStore keeps tool output for the session of one run.
type OutputStore interface {
	// Capture keeps the output of one call.
	Capture() *outputs.Capture
	// Read returns a page of kept output. The error is outputs.ErrUnavailable unless a result this
	// session may still see named the handle.
	Read(ctx context.Context, handle string, q outputs.Query) (outputs.Page, error)
}

type outputReaderKey struct{}

// WithOutputReader marks the call of a step that offers read_output. Only such a call's result names kept
// output: the model could not use a handle from any other.
func WithOutputReader(ctx context.Context) context.Context {
	return context.WithValue(ctx, outputReaderKey{}, protocol.ToolCallID(ctx))
}

// registerOutputTool stays under bash's permission even when reading an MCP result.
func (s *Set) registerOutputTool() {
	s.add(protocol.ToolSpec{
		Name: ToolReadOutput,
		Description: "Read retained output instead of repeating a tool call. For bash use middle.handle and an offset between from and to; " +
			"for MCP use outputId as handle and offset 0. Follow next to page through kept bytes. find skips to the next literal match. Bytes under lost are gone.",
		Permission: "exec",
		Parameters: obj(map[string]any{
			"handle": str(),
			"offset": map[string]any{"type": "integer", "minimum": 0},
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": outputs.MaxPage, "description": fmt.Sprintf("Bytes (default %d)", outputs.DefaultPage)},
			"find":   map[string]any{"type": "string", "maxLength": outputs.MaxFind},
		}, "handle", "offset"),
	}, s.readOutput)
}

func (s *Set) readOutput(ctx context.Context, args map[string]any, _ func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	for key := range args {
		switch key {
		case "handle", "offset", "limit", "find":
		default:
			return protocol.ToolResult{}, errors.New("unexpected read_output argument")
		}
	}
	handle, ok := args["handle"].(string)
	if !ok {
		return protocol.ToolResult{}, outputs.ErrUnavailable
	}
	offset, ok := wholeArg(args["offset"])
	if !ok || offset < 0 {
		return protocol.ToolResult{}, errors.New("offset must be a whole number of bytes, 0 or more")
	}
	q := outputs.Query{Offset: offset, Limit: outputs.DefaultPage}
	if value, set := args["limit"]; set {
		limit, ok := wholeArg(value)
		if !ok || limit < 1 || limit > outputs.MaxPage {
			return protocol.ToolResult{}, fmt.Errorf("limit must be a whole number of bytes from 1 to %d", outputs.MaxPage)
		}
		q.Limit = int(limit)
	}
	if value, set := args["find"]; set {
		if q.Find, ok = value.(string); !ok || len(q.Find) > outputs.MaxFind {
			return protocol.ToolResult{}, fmt.Errorf("find must be a string of at most %d bytes", outputs.MaxFind)
		}
	}
	// A page may be nothing but HTML escapes or control bytes in the nested
	// encoding. Let the store advance its byte cursor, never cut the page here.
	tokens := resultBudget(ctx)
	if tokens != math.MaxInt {
		q.Limit = min(q.Limit, max(utf8.UTFMax, (tokens-160)/5))
	}
	page, err := s.outputs.Read(ctx, handle, q)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	out := map[string]any{"offset": page.Offset, "kept": page.Kept, "total": page.Total}
	encode := func() (protocol.ToolResult, error) {
		content := string(textJSON(out))
		if !fitsResult(content, tokens) {
			return protocol.ToolResult{}, errResultBudget
		}
		return protocol.ToolResult{OK: true, Content: content}, nil
	}
	if q.Find != "" {
		if page.Match < 0 {
			out["match"] = nil
			return encode()
		}
		out["match"] = page.Match
	}
	out["encoding"], out["data"] = "utf-8", page.Data
	if page.Binary {
		out["encoding"] = "base64"
	}
	if page.Invalid > 0 {
		out["invalidBytes"] = page.Invalid
	}
	if page.Next < page.Kept {
		out["next"] = page.Next
	}
	return encode()
}

func wholeArg(value any) (int64, bool) {
	switch n := value.(type) {
	case float64:
		return int64(n), n == math.Trunc(n) && math.Abs(n) < 1<<53
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

// Fit both streams together before publishing either handle. Keep the receipt
// even if it alone exceeds the share. Each cut halves the larger retained view.
func foregroundResult(out map[string]any, stdout, stderr streambuf.Snapshot, kept *outputs.Capture, tokens int) string {
	for tokens != math.MaxInt {
		out["stdout"] = foregroundView(stdout, nil, "stdout")
		out["stderr"] = foregroundView(stderr, nil, "stderr")
		content := string(textJSON(out))
		if kept == nil || !stdout.Truncated && !stderr.Truncated {
			if fitsResult(content, tokens) {
				return content
			}
		} else if fitsResult(content, tokens-320) { // middle and lost ranges for two streams
			break
		}
		stream, name := &stdout, "stdout"
		if len(stderr.Head)+len(stderr.Tail) > len(stdout.Head)+len(stdout.Tail) {
			stream, name = &stderr, "stderr"
		}
		if len(stream.Head)+len(stream.Tail) == 0 {
			break
		}
		head, tail := len(stream.Head)/2, len(stream.Tail)/2
		cut := int64(head+tail) < stream.Total
		if cut && !stream.Truncated && kept != nil {
			// Runner.Spill starts only at the native byte limit. A first cut
			// here must seed the copy from the still overlapping buffers.
			w := kept.Writer(name)
			_, _ = w.Write(stream.Head)
			_, _ = w.Write(stream.Tail[int64(len(stream.Head)+len(stream.Tail))-stream.Total:])
		}
		stream.Head, stream.Tail = stream.Head[:head], stream.Tail[len(stream.Tail)-tail:]
		stream.Truncated = cut
	}
	out["stdout"] = foregroundView(stdout, kept, "stdout")
	out["stderr"] = foregroundView(stderr, kept, "stderr")
	return string(textJSON(out))
}

// foregroundView is streamView plus, for a stream that lost its middle, what became of the bytes between
// head and tail: middle names the range read_output can return, lost the range that was not kept.
func foregroundView(stream streambuf.Snapshot, kept *outputs.Capture, name string) map[string]any {
	if stream.Truncated && int64(len(stream.Head)+len(stream.Tail)) < stream.Total {
		// Move partial characters into the middle before JSON turns their fragments into U+FFFD.
		for n := 1; n <= min(len(stream.Head), utf8.UTFMax-1); n++ {
			if !utf8.FullRune(stream.Head[len(stream.Head)-n:]) {
				stream.Head = stream.Head[:len(stream.Head)-n]
				break
			}
		}
		for range min(len(stream.Tail), utf8.UTFMax-1) {
			if utf8.RuneStart(stream.Tail[0]) {
				break
			}
			stream.Tail = stream.Tail[1:]
		}
	}
	view := streamView(string(stream.Head), string(stream.Tail), stream.Total, stream.Truncated)
	if kept == nil || view["truncated"] != true {
		return view
	}
	from, to := int64(len(stream.Head)), stream.Total-int64(len(stream.Tail))
	if handle, n := kept.Publish(name, stream.Total, from); handle != "" {
		end := min(n, to)
		view["middle"] = map[string]any{"handle": handle, "from": from, "to": end}
		from = end
	}
	if from < to {
		view["lost"] = map[string]any{"from": from, "to": to}
	}
	return view
}
