package backend

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// PageMessage is one transcript row the conversation shows. JSON is the row in the shape the page
// renders (role, content, origin, name, tool_calls), built from the Host's typed projection
// (session.messageViews): no stored Core row crosses the daemon boundary. Text the projection does not
// carry (tool call arguments, tool output, runtime notice text) is absent, never invented. A public
// tool identity, with what the call acts on and how it ended, or a notice origin still forms a row. ContentOmitted and null JSON mean there is no
// renderable row (size bound or unavailable). Withheld marks content hidden by a fence.
type PageMessage struct {
	SessionID      string          `json:"sessionId"`
	Seq            int64           `json:"seq"`
	Role           string          `json:"role"`
	JSON           json.RawMessage `json:"json"`
	DisplayThought string          `json:"displayThought,omitempty"`
	Withheld       bool            `json:"withheld,omitempty"`
	ContentOmitted bool            `json:"contentOmitted,omitempty"`
	ContentBytes   int             `json:"contentBytes,omitempty"`
}

// MessagePage is one page of a transcript, oldest first. When HasMore is false there is nothing older.
type MessagePage struct {
	Messages   []PageMessage `json:"messages"`
	HasMore    bool          `json:"hasMore"`
	NextBefore int64         `json:"nextBefore"`
}

// MessagePage reads a page of the session's transcript through the Host (session.messageViews; the raw
// session.messages page is embedded-only and not served over daemon IPC). beforeSeq <= 0 reads the
// newest page. The Host bounds a page by rows and bytes and keeps its newest rows, so the page continues
// from its oldest row's seq.
func (r *Runtime) MessagePage(ctx context.Context, sessionID string, beforeSeq int64, limit int) (MessagePage, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return MessagePage{}, err
	}
	page, err := h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(sessionID), Before: max(beforeSeq, 0), Limit: limit})
	if err != nil {
		return MessagePage{}, pageError(err)
	}
	out := MessagePage{Messages: make([]PageMessage, 0, len(page.Messages)), HasMore: page.HasMore, NextBefore: page.NextBefore}
	for _, m := range page.Messages {
		out.Messages = append(out.Messages, pageMessage(sessionID, m))
	}
	return out, nil
}

// viewRow is the page's row shape. Null content denotes a tool-only assistant turn.
type viewRow struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	Kind       string         `json:"kind,omitempty"`
	Origin     string         `json:"origin,omitempty"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []viewToolCall `json:"tool_calls,omitempty"`
	// How a tool result ended (hostapi.ToolOutcome); absent on a Host before 1.11.
	Outcome    string `json:"outcome,omitempty"`
	ExitCode   *int   `json:"exitCode,omitempty"`
	DurationMS int64  `json:"durationMs,omitempty"`
}

type viewToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
	// Target is the path, command, query or goal the call acts on, masked by Core; MoreTargets counts the
	// other files of a batch.
	Target      string `json:"target,omitempty"`
	MoreTargets int    `json:"moreTargets,omitempty"`
}

// viewRole is the transcript role of a projected kind. A runtime notice or task result is never the
// user's words: it is shown by its origin, whatever role Core stored it under.
func viewRole(kind string) string {
	switch kind {
	case hostapi.MessageKindUserInput:
		return "user"
	case hostapi.MessageKindAssistant, hostapi.MessageKindToolCall:
		return "assistant"
	case hostapi.MessageKindToolResult:
		return "tool"
	case hostapi.MessageKindRuntimeNotice, hostapi.MessageKindTaskResult:
		return "system"
	}
	return kind
}

func pageMessage(sessionID string, m hostapi.MessageViewEntry) PageMessage {
	out := PageMessage{SessionID: sessionID, Seq: m.Seq, Role: viewRole(m.Kind)}
	text := ""
	row := viewRow{Role: out.Role, Content: &text, Origin: m.Origin}
	// Only these two omissions have public metadata the conversation can render. A size
	// omission, an unavailable row or a future content state must not take either path.
	visible := m.ContentState == hostapi.ContentVisible
	switch {
	case m.ContentState == hostapi.ContentWithheld:
		out.Withheld = true
	case m.Kind == hostapi.MessageKindToolResult && (visible || m.ContentState == hostapi.ContentOmitted && m.Omitted == "detail_required"):
		row.Name, row.ToolCallID = m.ToolName, m.ToolCallID
		row.Outcome, row.ExitCode, row.DurationMS = m.ToolOutcome, m.ToolExitCode, m.ToolDurationMS
	case m.Kind == hostapi.MessageKindRuntimeNotice && (visible || m.ContentState == hostapi.ContentOmitted && m.Omitted == "not_public_text"),
		m.Kind == hostapi.MessageKindTaskResult && visible:
		// A task result's first delivery shares the runtime_notice origin with other records.
		row.Kind = m.Kind
		if row.Origin == "" {
			row.Origin = m.Kind
		}
	case visible && m.Kind == hostapi.MessageKindUserInput:
		text = m.Text
	case visible && out.Role == "assistant":
		text = m.Text
		if m.Origin == "" {
			out.DisplayThought = m.DisplayThought
		}
		if text == "" && len(m.ToolCalls) > 0 {
			row.Content = nil
		}
		for _, c := range m.ToolCalls {
			call := viewToolCall{ID: c.ID, Type: "function", Target: c.Target, MoreTargets: c.MoreTargets}
			call.Function.Name = c.Name
			row.ToolCalls = append(row.ToolCalls, call)
		}
	default:
		out.ContentOmitted = true
		out.ContentBytes = m.TextBytes
		if out.ContentBytes == 0 {
			out.ContentBytes = m.RowBytes
		}
		out.JSON = json.RawMessage("null")
		return out
	}
	out.JSON, _ = json.Marshal(row)
	return out
}
