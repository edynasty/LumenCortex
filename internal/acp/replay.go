package acp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Only the current assistant's unanswered calls need to survive a page
// boundary. Provider call IDs can be reused by subsequent turns.
type pendingCall struct {
	protocol.ToolCall
	started bool
}

type projection struct {
	id, cwd  string
	page     func(context.Context, string, int64, int) (lcx.MessagePage, error)
	emit     func(map[string]any)
	history  bool
	seq      int64
	calls    map[string]*pendingCall
	outcomes map[string][]bool
	denied   error
	feed     *liveFeed
	live     partialMessage
}

func newProjection(ctx context.Context, e *lcx.Engine, id, cwd string, emit func(map[string]any)) *projection {
	p := &projection{id: id, cwd: cwd, page: e.MessagePage, seq: -1}
	p.emit = func(update map[string]any) {
		// A different Engine can revoke a source while this tool is still
		// running, or while earlier pages are being sent. Fail closed.
		if p.denied == nil {
			p.denied = e.HostSessionAccess(ctx, id)
		}
		if p.denied == nil {
			emit(update)
		}
	}
	return p
}

func replay(ctx context.Context, e *lcx.Engine, id, cwd string, emit func(map[string]any)) error {
	p := newProjection(ctx, e, id, cwd, emit)
	p.history = true
	p.page = e.DisplayMessagePage
	// ToolResult.OK lives in the bounded, metadata-only event journal, not
	// the message body. A pruned prefix cannot be aligned to reused call IDs.
	q := lcx.RuntimeEventQuery{SessionID: id, Type: "tool.end", Limit: 500}
	for {
		page, err := e.QueryRuntimeEvents(ctx, q)
		if err != nil {
			return err
		}
		if page.PrunedThrough != 0 {
			p.outcomes = nil
			break
		}
		if len(page.Events) > 0 && p.outcomes == nil {
			p.outcomes = make(map[string][]bool)
		}
		for _, event := range page.Events {
			var end toolEvent
			if json.Unmarshal(event.Data, &end) == nil && end.ID != "" && end.OK != nil {
				p.outcomes[end.ID] = append(p.outcomes[end.ID], *end.OK)
			}
		}
		if !page.HasMore {
			break
		}
		q.After = page.Cursor
	}
	return p.advance(ctx, nil)
}

// MessagePage reads backwards, with an exclusive upper bound, and returns
// each page oldest first. Freeze the high water mark, then walk bounded seq
// ranges forwards. A gap can pull older rows into a page; never emit them twice.
func (p *projection) advance(ctx context.Context, until *toolEvent) error {
	tail, err := p.page(ctx, p.id, -1, 1)
	if err != nil || len(tail.Messages) == 0 {
		return err
	}
	last := tail.Messages[0].Seq
	if last > p.seq && (!tail.HasMore || last == p.seq+1) {
		p.project(tail.Messages[0], tail.DisplayThoughts[last], until)
		return p.denied
	}
	for p.seq < last && p.denied == nil {
		n := min(last-p.seq, 64)
		end := p.seq + n
		page, err := p.page(ctx, p.id, end+1, int(n))
		if err != nil {
			return err
		}
		for _, row := range page.Messages {
			if row.Seq > p.seq && p.project(row, page.DisplayThoughts[row.Seq], until) {
				return p.denied
			}
		}
		p.seq = end
	}
	return p.denied
}

// project returns true at the call or result corresponding to a live event.
// Transcript JSON and provider metadata never go on the wire as a whole.
func (p *projection) project(row lcx.Message, thought string, until *toolEvent) bool {
	p.seq = row.Seq
	var m protocol.Message
	if row.Withheld || json.Unmarshal(row.JSON, &m) != nil {
		return false
	}
	if m.Origin != "" {
		// Interrupted and pre-dispatch refusals still pair with a visible call.
		// All other runtime rows are notices, not user or assistant messages.
		if m.Role != "tool" || m.Origin != protocol.OriginToolInterrupted && m.Origin != protocol.OriginToolNotStarted {
			return false
		}
	}
	switch m.Role {
	case "user":
		clear(p.calls)
		if p.history && m.Content != "" {
			p.emit(map[string]any{"sessionUpdate": "user_message_chunk", "content": textBlock(diag.MaskEventText(m.Content))})
		}
		if p.history {
			for _, image := range m.Images {
				p.emit(map[string]any{"sessionUpdate": "user_message_chunk", "content": textBlock("[Image attachment: " + image.MIMEType + "]")})
			}
		}
	case "assistant":
		clear(p.calls)
		if p.history {
			if thought != "" {
				p.emit(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": textBlock(diag.MaskEventText(thought))})
			}
			m.Content = diag.MaskEventText(m.Content)
		}
		p.assistant(row.Seq, m.Content)
		if len(m.ToolCalls) != 0 && p.calls == nil {
			p.calls = make(map[string]*pendingCall, len(m.ToolCalls))
		}
		for _, call := range m.ToolCalls {
			if call.ID == "" || call.Name == "" {
				continue
			}
			p.calls[call.ID] = &pendingCall{ToolCall: call}
			if p.history {
				p.start(call.ID, nil)
			}
		}
		return until != nil && until.OK == nil && p.calls[until.ID] != nil
	case "tool":
		matched := until != nil && until.OK != nil && until.ID == m.ToolCallID
		if p.start(m.ToolCallID, nil) {
			status := "completed"
			if m.Name == "" {
				m.Name = p.calls[m.ToolCallID].Name
			}
			var ok *bool
			if matched {
				ok = until.OK
			} else if results := p.outcomes[m.ToolCallID]; len(results) > 0 {
				ok = &results[0]
				p.outcomes[m.ToolCallID] = results[1:]
			}
			if m.Origin != "" || ok != nil && !*ok || ok == nil && failedResult(m) {
				status = "failed"
			}
			p.emit(toolUpdate(m.ToolCallID, status, resultView(m.Content)))
			delete(p.calls, m.ToolCallID)
		}
		return matched
	}
	return false
}

func (p *projection) start(id string, args map[string]any) bool {
	call := p.calls[id]
	if call == nil {
		return false
	}
	if !call.started {
		// Live args already passed Core's event redaction and before-tool hooks.
		// Apply the same private-field filtering to stored args during replay.
		if args == nil {
			if json.Unmarshal(diag.EventPayload(call.Arguments), &args) != nil || args == nil {
				args = map[string]any{}
			}
		}
		p.emit(toolCall(p.cwd, id, call.Name, args))
		call.started = true
		call.Arguments = nil
	}
	return true
}

// Project structured results as JSON, not as opaque strings: a nested MCP
// structuredContent object can contain private provider or credential fields.
func resultView(content string) string {
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return string(diag.EventPayload([]byte(trimmed)))
	}
	raw, _ := json.Marshal(content)
	clean := diag.EventPayload(raw)
	var text string
	if json.Unmarshal(clean, &text) == nil {
		return text
	}
	return string(clean)
}

// Older imports and pruned journals can only use the tool's own envelope.
func failedResult(m protocol.Message) bool {
	if len(m.Content) == 0 || m.Content[0] != '{' {
		return false
	}
	var result struct {
		Error    string `json:"error"`
		OK       *bool  `json:"ok"`
		ExitCode int    `json:"exitCode"`
		Denied   bool   `json:"denied"`
		IsError  bool   `json:"isError"`
	}
	return json.Unmarshal([]byte(m.Content), &result) == nil &&
		(result.Error != "" || result.OK != nil && !*result.OK || result.IsError || result.Denied || protocol.CanonicalToolName(m.Name) == protocol.ToolBash && result.ExitCode != 0)
}
