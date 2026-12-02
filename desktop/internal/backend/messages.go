package backend

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// PageMessage is one transcript row the conversation shows: the row's JSON as Core stores it for
// hosts, or, for a row larger than the Host's message bound (hostapi.MaxMessageContentBytes), its size
// without the row (ContentOmitted). Withheld marks a row no run sends again; the page may still show it.
type PageMessage struct {
	SessionID      string          `json:"sessionId"`
	Seq            int64           `json:"seq"`
	Role           string          `json:"role"`
	JSON           json.RawMessage `json:"json"`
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

// MessagePage reads a page of the session's transcript through the Host (DT-04c, session.messages).
// beforeSeq <= 0 reads the newest page. The Host bounds a page by rows and bytes and keeps its newest
// rows, so the page continues from its oldest row's seq.
func (r *Runtime) MessagePage(ctx context.Context, sessionID string, beforeSeq int64, limit int) (MessagePage, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return MessagePage{}, err
	}
	if err := h.supported(hostapi.CapSessionsRead); err != nil {
		return MessagePage{}, err
	}
	page, err := h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(sessionID), Before: max(beforeSeq, 0), Limit: limit})
	if err != nil {
		return MessagePage{}, pageError(err)
	}
	out := MessagePage{Messages: make([]PageMessage, 0, len(page.Messages)), HasMore: page.HasMore, NextBefore: page.NextBefore}
	for _, m := range page.Messages {
		row := PageMessage{SessionID: sessionID, Seq: m.Seq, Role: m.Role, JSON: m.Content, Withheld: m.Withheld, ContentOmitted: m.ContentOmitted}
		if m.ContentOmitted {
			row.ContentBytes = m.ContentBytes
		}
		out.Messages = append(out.Messages, row)
	}
	return out, nil
}
