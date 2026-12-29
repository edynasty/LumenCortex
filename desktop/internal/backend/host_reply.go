package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ReplyClosed is the notice Desktop adds to the Host's reply kinds: the stream ended without the window
// stopping it, so what it showed is no longer kept up to date.
const ReplyClosed = "closed"

// ReplyNotice is one change of the answer a session's run is writing (session.reply.watch). It is
// display only: the page never stores it and never sends it back.
type ReplyNotice struct {
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	Attempt   int64  `json:"attempt,omitempty"`
	Text      string `json:"text,omitempty"`
	Thought   string `json:"thought,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Tool      string `json:"tool,omitempty"`
	ToolBytes int64  `json:"toolBytes,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
}

// FollowReply delivers the changes of the answer sessionID's run is writing until ctx or the stream
// ends. It returns why it ended. generation is the workspace the caller shows; a workspace opened
// since is refused, never followed.
func (r *Runtime) FollowReply(ctx context.Context, sessionID string, generation uint64, deliver func(ReplyNotice)) error {
	r.mu.RLock()
	h, err := r.hostLocked()
	current := r.generation
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	if current != generation {
		return ErrWorkspaceChanged
	}
	watch, err := h.client.WatchReply(ctx, hostapi.WatchReplyRequest{Scope: h.client.Session(sessionID)})
	if err != nil {
		return err
	}
	defer func() { _ = watch.Close() }()
	for {
		item, err := watch.Next(ctx)
		if err != nil {
			return err
		}
		deliver(ReplyNotice{
			SessionID: sessionID, Kind: string(item.Kind), Attempt: item.Attempt, Text: item.Text, Thought: item.Thought,
			Truncated: item.Truncated, Tool: item.Tool, ToolBytes: item.ToolBytes, Seq: item.Seq,
		})
	}
}
