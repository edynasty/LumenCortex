package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/runtime"
)

// A program may be a binary. Authorize the workspace file without reading it
// as an LSP document; neither symlink aliases nor special files are accepted.
func p4DAPFile(ctx context.Context, h *callEnv, path string) error {
	if !hostapi.ValidP4RelativePath(path) {
		return p3Invalid()
	}
	absent := hostapi.NewError(hostapi.CodeNotFound, "")
	co, err := h.engine.WP8OpenCheckout(ctx, h.p4.sessionID)
	if err != nil {
		return absent
	}
	if _, err := co.Authorize(path, false); err != nil {
		return absent
	}
	root, _, err := h.engine.HostTerminalCwd(ctx, h.p4.sessionID)
	if err != nil {
		return absent
	}
	f, err := p4OpenControlledFile(root, path)
	if err != nil {
		return absent
	}
	info, err := f.Stat()
	f.Close()
	if err != nil || !info.Mode().IsRegular() {
		return absent
	}
	return nil
}

func p4DAPBreakpoints(raw json.RawMessage, requested []hostapi.DebugDAPBreakpointSpec) ([]hostapi.DebugDAPBreakpointView, error) {
	var adapter struct {
		Breakpoints []struct {
			Line     int  `json:"line"`
			Verified bool `json:"verified"`
		} `json:"breakpoints"`
	}
	if json.Unmarshal(raw, &adapter) != nil {
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	out := make([]hostapi.DebugDAPBreakpointView, max(len(requested), len(adapter.Breakpoints)))
	for i, p := range requested {
		out[i].RequestedLine = p.Line
	}
	for i, p := range adapter.Breakpoints {
		out[i].Line, out[i].Verified = p.Line, p.Verified
	}
	return out, nil
}

func handleP4DebugDAPSetBreakpoints(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPSetBreakpointsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := p4DAPFile(ctx, h, req.Path); err != nil {
		return nil, err
	}
	if len(req.Breakpoints) > 128 {
		return nil, p3Invalid()
	}
	points := make([]runtime.DebugBreakpoint, len(req.Breakpoints))
	for i, p := range req.Breakpoints {
		if len(p.Condition) > 1024 || len(p.HitCondition) > 64 {
			return nil, p3Invalid()
		}
		points[i] = runtime.DebugBreakpoint{Line: p.Line, Condition: p.Condition, HitCondition: p.HitCondition}
	}
	resp, err := h.engine.DebugSetBreakpoints(ctx, p4DAPControl(ctx, h, req.Target), req.Path, points)
	if err != nil {
		return nil, p4DAPError(err)
	}
	verified, err := p4DAPBreakpoints(resp, req.Breakpoints)
	if err != nil {
		return nil, err
	}
	return p4DAPCommitted(h, hostapi.DebugDAPBreakpointsResult{Breakpoints: verified})
}

func handleP4DebugDAPSetExceptionBreakpoints(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPSetExceptionBreakpointsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Filters) > 16 {
		return nil, p3Invalid()
	}
	resp, err := h.engine.DebugSetExceptionBreakpoints(ctx, p4DAPControl(ctx, h, req.Target), req.Filters)
	if err != nil {
		return nil, p4DAPError(err)
	}
	points, err := p4DAPBreakpoints(resp, nil)
	if err != nil {
		return nil, err
	}
	var applied struct {
		Filters []string `json:"filters"`
	}
	if json.Unmarshal(resp, &applied) != nil {
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	view := hostapi.DebugDAPExceptionBreakpointsResult{Filters: []string{}, Breakpoints: points}
	for _, f := range applied.Filters {
		if id := p4DAPID(f); id != "" {
			view.Filters = append(view.Filters, id)
		}
	}
	return p4DAPCommitted(h, view)
}

func p4DAPText(s string, omitted *bool) string {
	text, cut := p4ScrubPathful(diag.MaskSecrets(s), 2048)
	*omitted = *omitted || cut || text != s
	return text
}

func p4DAPFramePath(root, path string) string {
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return ""
		}
		path = filepath.ToSlash(rel)
	}
	if !hostapi.ValidP4RelativePath(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || diag.MaskSecrets(path) != path {
		return ""
	}
	for _, segment := range strings.Split(path, "/") {
		if strings.EqualFold(segment, ".git") || strings.EqualFold(segment, ".lumencortex") {
			return ""
		}
	}
	return path
}

// A response raced by a later continue/stop is no longer a valid reference
// source. Recheck at the shared publication guard as well as inside s.op.
func p4DAPStopGuard(h *callEnv, c runtime.DebugControl) {
	h.p4.revalidate = func(ctx context.Context) error {
		s, err := h.engine.HostDebugTarget(ctx, c)
		if err != nil {
			return p4DAPError(err)
		}
		if s.Epoch != c.Epoch || s.StopEpoch != c.Host.StopEpoch {
			return hostapi.NewError(hostapi.CodeStaleEpoch, "")
		}
		return nil
	}
}

func handleP4DebugDAPInspect(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPInspectRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if req.Count > 100 {
		return nil, p3Invalid()
	}
	c := p4DAPControl(ctx, h, req.Target)
	c.Host.StopEpoch = parseP4Pos(req.StopEpoch)
	p4DAPStopGuard(h, c)
	data, err := h.engine.DebugView(ctx, c, req.Kind, req.Reference, req.Start, req.Count)
	if err != nil {
		return nil, p4DAPError(err)
	}
	view := hostapi.DebugDAPInspectView{
		StopEpoch: req.StopEpoch, Threads: []hostapi.DebugDAPThread{}, StackFrames: []hostapi.DebugDAPFrame{},
		Scopes: []hostapi.DebugDAPScope{}, Variables: []hostapi.DebugDAPVariable{}, Omitted: data.Truncated,
	}
	text := func(s string) string { return p4DAPText(s, &view.Omitted) }
	switch req.Kind {
	case "threads":
		for _, v := range data.Threads {
			view.Threads = append(view.Threads, hostapi.DebugDAPThread{ID: v.ID, Name: text(v.Name)})
		}
	case "stackTrace":
		root, _, err := h.engine.HostTerminalCwd(ctx, h.p4.sessionID)
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		view.TotalFrames = data.TotalFrames
		for _, v := range data.StackFrames {
			path := p4DAPFramePath(root, v.Source.Path)
			view.Omitted = view.Omitted || (v.Source.Path != "" && path == "")
			view.StackFrames = append(view.StackFrames, hostapi.DebugDAPFrame{ID: v.ID, Name: text(v.Name), Line: v.Line, Path: path})
		}
		if view.TotalFrames != nil && *view.TotalFrames > len(view.StackFrames) {
			view.Omitted = true
		}
	case "scopes":
		for _, v := range data.Scopes {
			view.Scopes = append(view.Scopes, hostapi.DebugDAPScope{Name: text(v.Name), VariablesReference: v.VariablesReference})
		}
	case "variables":
		for _, v := range data.Variables {
			view.Variables = append(view.Variables, hostapi.DebugDAPVariable{
				Name: text(v.Name), Value: text(v.Value), Type: text(v.Type), VariablesReference: v.VariablesReference,
			})
		}
	}
	return p4Bounded(h.p4.method.Name, view)
}

func handleP4DebugDAPEvaluate(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
	var req hostapi.DebugDAPEvaluateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Expression) > 1024 {
		return nil, p3Invalid()
	}
	c := p4DAPControl(ctx, h, req.Target)
	c.Host.StopEpoch = parseP4Pos(req.StopEpoch)
	p4DAPStopGuard(h, c)
	result, err := h.engine.DebugEvaluate(ctx, c, req.FrameID, req.Expression, req.SideEffects)
	if err != nil {
		return nil, p4DAPError(err)
	}
	var response struct {
		Result             *string `json:"result"`
		Type               string  `json:"type"`
		VariablesReference int     `json:"variablesReference"`
		Truncated          bool    `json:"truncated"`
	}
	if json.Unmarshal(result, &response) != nil || response.Result == nil {
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	}
	view := hostapi.DebugDAPEvaluateResult{
		StopEpoch: req.StopEpoch, VariablesReference: response.VariablesReference, Omitted: response.Truncated,
	}
	view.Result = p4DAPText(*response.Result, &view.Omitted)
	view.Type = p4DAPText(response.Type, &view.Omitted)
	return p4DAPCommitted(h, view)
}

func openP4DebugDAPOutputSource(ctx context.Context, h *callEnv, raw json.RawMessage) (p4FrameSource, error) {
	var req hostapi.DebugDAPOutputRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	c := p4DAPControl(ctx, h, req.Target)
	initial := parseP4Pos(req.Offset)
	h.p4.revalidate = func(ctx context.Context) error {
		return p4DAPError(h.engine.CheckDebugOutput(ctx, c, initial))
	}
	if err := h.p4.revalidate(ctx); err != nil {
		return nil, err
	}
	open, offset := true, initial
	return func(read context.Context) (any, bool, error) {
		if open {
			open = false
			return hostapi.DebugDAPOutputItem{Kind: "open", Target: req.Target, Offset: req.Offset, NextOffset: req.Offset}, false, nil
		}
		frame, err := h.engine.ReadDebugOutput(read, c, offset)
		if err != nil {
			return nil, false, p4DAPError(err)
		}
		offset = frame.NextOffset
		return hostapi.DebugDAPOutputItem{
			Kind: frame.Kind, Target: req.Target, State: frame.State, OmissionVisible: frame.Kind == "gap",
			Offset: strconv.FormatUint(frame.Offset, 10), NextOffset: strconv.FormatUint(frame.NextOffset, 10),
			DataBase64: base64.StdEncoding.EncodeToString(frame.Data),
		}, frame.Kind == "end", nil
	}, nil
}
