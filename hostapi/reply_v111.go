package hostapi

// Host API 1.11 adds one stream: the answer a session's run is writing, before it is a transcript row.
const (
	MethodWatchReply = "session.reply.watch"

	// CapReplyWatch lets a client read an answer while the model writes it. The live thought may hold
	// reasoning that is never stored, so reading message views does not imply this capability.
	CapReplyWatch = "sessions.reply.watch.v1"
)

var v111Catalog = []Method{
	{MethodWatchReply, KindStream, CapReplyWatch, "WatchReplyRequest", "ReplyItem", true, "1.11"},
}

// IsV111AddedCapability reports whether Host API 1.11 introduced name. Older handshakes never list it.
func IsV111AddedCapability(name string) bool { return name == CapReplyWatch }

// WatchReplyRequest names the session to follow.
type WatchReplyRequest struct {
	Scope Scope `json:"scope"`
}

// ReplyItemKind says what an item of session.reply.watch does to the live answer a client shows.
type ReplyItemKind string

const (
	// ReplyOpen is the stream's first item: nothing from an earlier stream applies any more.
	ReplyOpen ReplyItemKind = "open"
	// ReplyAppend continues the answer Attempt names. An append of another attempt replaces it.
	ReplyAppend ReplyItemKind = "append"
	// ReplyReset withdraws the answer: the attempt failed, was cancelled or will be retried.
	ReplyReset ReplyItemKind = "reset"
	// ReplyStored ends the answer: it is the transcript row Seq now.
	ReplyStored ReplyItemKind = "stored"
)

// ReplyItem is one change of the live answer. Text and Thought are display only: a client never saves
// them, and never sends them back as input. The transcript stays the only record of an answer.
type ReplyItem struct {
	Kind    ReplyItemKind `json:"kind"`
	Attempt int64         `json:"attempt,omitempty"`
	Text    string        `json:"text,omitempty"`
	Thought string        `json:"thought,omitempty"`
	// Truncated reports that the live text reached its bound; the transcript row has the rest.
	Truncated bool `json:"truncated,omitempty"`
	// Tool names the tool call the model is writing now, and ToolBytes how much of its arguments
	// arrived. The arguments themselves are not on this stream.
	Tool      string `json:"tool,omitempty"`
	ToolBytes int64  `json:"toolBytes,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
}
