package backend

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// PageMessage is one transcript row the conversation shows. JSON is the row in the shape the page
// renders (role, content, origin, name, tool_calls), built from the Host's typed projection
// (session.messageViews): no stored Core row crosses the daemon boundary. Text the projection does not
// carry (tool call arguments, tool output, runtime notice text) is absent, never invented. A row whose
// content the Host omits (over its size bound, or with no public shape) arrives as ContentOmitted with
// its size and a null JSON. Withheld marks a row a fence withholds; it is shown without its content.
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

// viewRow is the page's row shape. Every field is optional: an absent one is not carried by the Host.
type viewRow struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content,omitempty"`
	Origin     string         `json:"origin,omitempty"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []viewToolCall `json:"tool_calls,omitempty"`
}

type viewToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}

// viewRole is the transcript role of a projected kind. A runtime notice or task result is never the
// user's words: it is shown by its origin, whatever role Core stored it under.
func viewRole(kind string) string {
	switch kind {
	case hostapi.MessageKindUserInput:
		return "user"
	case hostapi.MessageKindAssistant:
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
	switch m.ContentState {
	case hostapi.ContentVisible, hostapi.ContentWithheld:
	default: // omitted, unavailable or a state this client does not know: the Host carried no content
		out.ContentOmitted = true
		out.ContentBytes = m.TextBytes
		if out.ContentBytes == 0 {
			out.ContentBytes = m.RowBytes
		}
		out.JSON = json.RawMessage("null")
		return out
	}
	// content is always a string (empty when withheld or not carried), except for an assistant row that
	// only calls tools: the page shows that row's calls in the work group that follows it.
	row := viewRow{Role: out.Role, Origin: m.Origin}
	text := ""
	if m.ContentState == hostapi.ContentWithheld {
		out.Withheld = true
	} else {
		text = m.Text
		// Never seed the rendered message JSON (copy, notes and answers) with display text.
		if m.Origin == "" && (m.Kind == hostapi.MessageKindAssistant || m.Kind == hostapi.MessageKindToolCall) {
			out.DisplayThought = m.DisplayThought
		}
	}
	if text != "" || m.Kind != hostapi.MessageKindAssistant || len(m.ToolCalls) == 0 {
		row.Content = &text
	}
	switch m.Kind {
	case hostapi.MessageKindToolResult:
		row.Name, row.ToolCallID = m.ToolName, m.ToolCallID
	case hostapi.MessageKindAssistant:
		for _, c := range m.ToolCalls {
			call := viewToolCall{ID: c.ID, Type: "function"}
			call.Function.Name = c.Name
			row.ToolCalls = append(row.ToolCalls, call)
		}
	case hostapi.MessageKindRuntimeNotice, hostapi.MessageKindTaskResult:
		if row.Origin == "" {
			row.Origin = m.Kind
		}
	}
	out.JSON, _ = json.Marshal(row)
	return out
}
