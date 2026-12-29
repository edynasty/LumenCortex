package hostclient

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ReplyWatch follows the answer one session's run is writing.
type ReplyWatch struct{ s hostapi.Stream }

// WatchReply opens session.reply.watch. It needs Host API 1.11; an older server refuses it here with
// NOT_SUPPORTED, and the client keeps showing answers when they are stored.
func (c *Client) WatchReply(ctx context.Context, req hostapi.WatchReplyRequest) (*ReplyWatch, error) {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 11 {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.11")
	}
	if err := c.require(hostapi.CapReplyWatch); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	s, err := c.t.Stream(ctx, hostapi.MethodWatchReply, raw)
	if err != nil {
		return nil, asHostError(err)
	}
	return &ReplyWatch{s: s}, nil
}

// Next waits for the next change of the answer.
func (w *ReplyWatch) Next(ctx context.Context) (hostapi.ReplyItem, error) {
	raw, err := w.s.Recv(ctx)
	if err != nil {
		return hostapi.ReplyItem{}, asHostError(err)
	}
	var item hostapi.ReplyItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.ReplyItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

func (w *ReplyWatch) Close() error { return w.s.Close() }
