package toolset

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/edynasty/LumenCortex/internal/outputs"
	"github.com/edynasty/LumenCortex/internal/streambuf"
	"github.com/edynasty/LumenCortex/protocol"
)

// ToolReadOutput is the model-visible name of the tool that reads what a bash result cut.
const ToolReadOutput = "read_output"

// OutputStore keeps the command output bash results cut, for the session of one run.
type OutputStore interface {
	// Capture keeps the output of one command.
	Capture() *outputs.Capture
	// Read returns a page of kept output. The error is outputs.ErrUnavailable unless a result this
	// session may still see named the handle.
	Read(ctx context.Context, handle string, q outputs.Query) (outputs.Page, error)
}

type outputReaderKey struct{}

// WithOutputReader marks the call of a step that offers read_output. Only such a call's result names kept
// output: the model could not use a handle from any other.
func WithOutputReader(ctx context.Context) context.Context {
	return context.WithValue(ctx, outputReaderKey{}, true)
}

// registerOutputTool offers read_output under bash's permission: it shows what bash printed.
func (s *Set) registerOutputTool() {
	s.add(protocol.ToolSpec{
		Name: ToolReadOutput,
		Description: "Read output a bash result cut, instead of running the command again: pass the handle its middle names and an " +
			"offset between from and to, then the returned next. find skips to the next literal match. Bytes under lost are gone.",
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
	offset, ok := wholeArg(args, "offset", 0)
	if !ok || offset < 0 {
		return protocol.ToolResult{}, errors.New("offset must be a whole number of bytes, 0 or more")
	}
	limit, ok := wholeArg(args, "limit", outputs.DefaultPage)
	if !ok || limit < 1 || limit > outputs.MaxPage {
		return protocol.ToolResult{}, fmt.Errorf("limit must be a whole number of bytes from 1 to %d", outputs.MaxPage)
	}
	q := outputs.Query{Offset: offset, Limit: int(limit), Find: stringArg(args, "find")}
	if len(q.Find) > outputs.MaxFind {
		return protocol.ToolResult{}, fmt.Errorf("find must be at most %d bytes", outputs.MaxFind)
	}
	page, err := s.outputs.Read(ctx, stringArg(args, "handle"), q)
	if err != nil {
		return protocol.ToolResult{}, err
	}
	out := map[string]any{"offset": page.Offset, "kept": page.Kept, "total": page.Total}
	if q.Find != "" {
		if page.Match < 0 {
			out["match"] = nil
			return protocol.ToolResult{OK: true, Content: string(textJSON(out))}, nil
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
	return protocol.ToolResult{OK: true, Content: string(textJSON(out))}, nil
}

// wholeArg is an integer argument, or fallback when the call leaves it out.
func wholeArg(args map[string]any, key string, fallback int64) (int64, bool) {
	switch n := args[key].(type) {
	case nil:
		return fallback, true
	case float64:
		return int64(n), n == math.Trunc(n) && math.Abs(n) < 1<<53
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

// foregroundView is streamView plus, for a stream that lost its middle, what became of the bytes between
// head and tail: middle names the range read_output can return, lost the range that was not kept.
func foregroundView(stream streambuf.Snapshot, kept *outputs.Capture, name string) map[string]any {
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
