package backend

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// SessionToolOutput is one visible tool row of a session's newest transcript rows: the tool's name, the
// size of its result and the result as the Host shows it. In the daemon session that is Core's bounded
// session.toolOutputs projection ("[redacted]", "tool error" or one known debug refusal); never
// arbitrary payloads, call arguments or nested transcripts.
type SessionToolOutput struct {
	Role string                           `json:"role"`
	JSON hostapi.SessionToolOutputSummary `json:"json"`
}

// SessionToolOutputs reads the tool rows among the session's newest limit transcript rows. The daemon
// session asks session.toolOutputs only and never reads the transcript itself. Embedded reads the same
// rows through its in-process Host (session.messages), which already shows this window the transcript.
func (r *Runtime) SessionToolOutputs(ctx context.Context, sessionID string, limit int) ([]SessionToolOutput, error) {
	r.mu.RLock()
	if r.daemonRequested {
		h, att, err := r.daemonHostLocked()
		r.mu.RUnlock()
		if err != nil {
			return nil, err
		}
		view, err := h.client.SessionToolOutputs(ctx, hostapi.SessionToolOutputsRequest{
			Scope: h.client.Session(sessionID), AttachmentID: att.AttachmentID, Limit: limit,
		})
		if err != nil {
			return nil, err
		}
		out := make([]SessionToolOutput, 0, len(view.Outputs))
		for _, o := range view.Outputs {
			out = append(out, SessionToolOutput{Role: o.Role, JSON: o.JSON})
		}
		return out, nil
	}
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if err := h.supported(hostapi.CapSessionsRead); err != nil {
		return nil, err
	}
	page, err := h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(sessionID), Limit: limit})
	if err != nil {
		return nil, pageError(err)
	}
	out := []SessionToolOutput{}
	for _, m := range page.Messages {
		if m.Withheld || m.Role != "tool" {
			continue
		}
		if m.ContentOmitted {
			// The Host left the row out for its size: keep the row and its size, no name or text.
			out = append(out, SessionToolOutput{Role: "tool", JSON: hostapi.SessionToolOutputSummary{Bytes: m.ContentBytes}})
			continue
		}
		var row struct{ Role, Name, Content string }
		if json.Unmarshal(m.Content, &row) != nil || row.Role != "tool" {
			continue
		}
		out = append(out, SessionToolOutput{Role: "tool", JSON: hostapi.SessionToolOutputSummary{Name: row.Name, Content: row.Content, Bytes: len(row.Content)}})
	}
	return out, nil
}
