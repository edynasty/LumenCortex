package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// SessionToolOutput is one visible tool row of a session's newest transcript rows: the tool's name, the
// size of its result and the result as the Host shows it: Core's bounded session.toolOutputs projection
// ("[redacted]", "tool error" or one known debug refusal); never arbitrary payloads, call arguments or
// nested transcripts.
type SessionToolOutput struct {
	Role string                           `json:"role"`
	JSON hostapi.SessionToolOutputSummary `json:"json"`
}

// SessionToolOutputs reads the tool rows among the session's newest limit transcript rows through
// session.toolOutputs; Desktop never reads the transcript itself for them.
func (r *Runtime) SessionToolOutputs(ctx context.Context, sessionID string, limit int) ([]SessionToolOutput, error) {
	h, att, err := r.daemonHost()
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
