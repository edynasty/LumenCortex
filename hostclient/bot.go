package hostclient

import (
	"context"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
)

func negotiatedDaemonMethod(version, method string) (hostapi.Method, error) {
	major, minor, err := hostapi.ParseVersion(version)
	m, ok := hostapi.LookupMethod(method)
	if !ok || err != nil || major != hostapi.APIMajor || !hostapi.MethodAvailableAt(m, minor) {
		return m, hostapi.NewError(hostapi.CodeNotSupported, "method unavailable at the negotiated Host API version")
	}
	return m, nil
}

func (c *Client) requireBot(method string) error {
	if c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "Bot Home operations require a local daemon")
	}
	m, err := negotiatedDaemonMethod(c.handshake.HostAPI, method)
	if err != nil {
		return err
	}
	if err := c.require(m.Capability); err != nil {
		return err
	}
	for _, name := range hostapi.BotChatRequired(method) {
		if err := c.require(name); err != nil {
			return err
		}
	}
	for _, name := range hostapi.DispatchRequired(method) {
		if err := c.require(name); err != nil {
			return err
		}
	}
	for _, name := range hostapi.SentinelRequired(method) {
		if err := c.require(name); err != nil {
			return err
		}
	}
	switch method {
	case hostapi.MethodBotTurnStart, hostapi.MethodBotTurnGet:
		return c.require(hostapi.CapBotMemoryRead)
	case hostapi.MethodGoalCreateV2, hostapi.MethodGoalBudgetUpdateV2, hostapi.MethodGoalCreateDelivery:
		return c.require(hostapi.CapGoalAuthorize)
	case hostapi.MethodGoalCreate, hostapi.MethodGoalAuthorize, hostapi.MethodGoalResume:
		if err := c.require(hostapi.CapBotInteract); err != nil {
			return err
		}
		if err := c.require(hostapi.CapBotMemoryRead); err != nil {
			return err
		}
		// Authorizing or resuming work needs both grants, not just the method's own.
		if method == hostapi.MethodGoalAuthorize {
			return c.require(hostapi.CapGoalManage)
		}
		if method == hostapi.MethodGoalResume {
			return c.require(hostapi.CapGoalAuthorize)
		}
	}
	return nil
}

func botQuery[T any](ctx context.Context, c *Client, method string, req any) (T, error) {
	var zero T
	if err := c.requireBot(method); err != nil {
		return zero, err
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok {
		return zero, hostapi.NewError(hostapi.CodeInvalidArgument, "bot queries do not accept command metadata")
	}
	return callAs[T](ctx, c, method, req)
}

func botCommand[T any](ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any) (T, *hostapi.CommandReceipt, error) {
	if err := c.requireBot(method); err != nil {
		var zero T
		return zero, nil, err
	}
	return durableP4Command[T](ctx, c, method, ref, req)
}

func (c *Client) BotList(ctx context.Context, req hostapi.BotListRequest) (hostapi.BotListView, error) {
	return botQuery[hostapi.BotListView](ctx, c, hostapi.MethodBotList, req)
}

func (c *Client) BotGet(ctx context.Context, req hostapi.BotGetRequest) (hostapi.BotView, error) {
	return botQuery[hostapi.BotView](ctx, c, hostapi.MethodBotGet, req)
}

func (c *Client) BotCreate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotCreateRequest) (hostapi.BotView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotView](ctx, c, hostapi.MethodBotCreate, ref, req)
}

func (c *Client) BotSetEnabled(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotSetEnabledRequest) (hostapi.BotView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotView](ctx, c, hostapi.MethodBotSetEnabled, ref, req)
}

func (c *Client) BotTurnStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotTurnStartRequest) (hostapi.BotTurnResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotTurnResult](ctx, c, hostapi.MethodBotTurnStart, ref, req)
}

func (c *Client) BotTurnGet(ctx context.Context, req hostapi.BotTurnGetRequest) (hostapi.BotTurnView, error) {
	return botQuery[hostapi.BotTurnView](ctx, c, hostapi.MethodBotTurnGet, req)
}

func (c *Client) BotTurnCancel(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotTurnCancelRequest) (hostapi.BotTurnResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotTurnResult](ctx, c, hostapi.MethodBotTurnCancel, ref, req)
}

func (c *Client) BotMemoryGet(ctx context.Context, req hostapi.BotMemoryGetRequest) (hostapi.BotMemoryView, error) {
	return botQuery[hostapi.BotMemoryView](ctx, c, hostapi.MethodBotMemoryGet, req)
}

func (c *Client) BotMemoryUpdate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotMemoryUpdateRequest) (hostapi.BotMemoryUpdateResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotMemoryUpdateResult](ctx, c, hostapi.MethodBotMemoryUpdate, ref, req)
}

func (c *Client) BotBindingList(ctx context.Context, req hostapi.BotBindingListRequest) (hostapi.BotBindingListView, error) {
	return botQuery[hostapi.BotBindingListView](ctx, c, hostapi.MethodBotBindingList, req)
}

func (c *Client) BotBindingPut(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotBindingPutRequest) (hostapi.BotBindingView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotBindingView](ctx, c, hostapi.MethodBotBindingPut, ref, req)
}

func (c *Client) BotBindingRevoke(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotBindingRevokeRequest) (hostapi.BotBindingView, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotBindingView](ctx, c, hostapi.MethodBotBindingRevoke, ref, req)
}

// Reject invalid text before encoding/json could silently replace bytes in a
// private document or submit a different prompt under the caller's identity.
func botTextCommand[T any](ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any, text string) (T, *hostapi.CommandReceipt, error) {
	var zero T
	if err := c.requireBot(method); err != nil {
		return zero, nil, err
	}
	if !utf8.ValidString(text) {
		return zero, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid UTF-8 in bot request")
	}
	return durableP4Command[T](ctx, c, method, ref, req)
}

func (c *Client) BotSoulGet(ctx context.Context, req hostapi.BotMemoryGetRequest) (hostapi.BotMemoryView, error) {
	return botQuery[hostapi.BotMemoryView](ctx, c, hostapi.MethodBotSoulGet, req)
}

func (c *Client) BotSoulUpdate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotMemoryUpdateRequest) (hostapi.BotMemoryUpdateResult, *hostapi.CommandReceipt, error) {
	return botTextCommand[hostapi.BotMemoryUpdateResult](ctx, c, hostapi.MethodBotSoulUpdate, ref, req, req.Content)
}

func (c *Client) BotSkillList(ctx context.Context, req hostapi.BotGetRequest) (hostapi.BotSkillListView, error) {
	return botQuery[hostapi.BotSkillListView](ctx, c, hostapi.MethodBotSkillList, req)
}

func (c *Client) BotSkillGet(ctx context.Context, req hostapi.BotSkillGetRequest) (hostapi.BotSkillView, error) {
	return botQuery[hostapi.BotSkillView](ctx, c, hostapi.MethodBotSkillGet, req)
}

func (c *Client) BotSkillPut(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotSkillPutRequest) (hostapi.BotSkillResult, *hostapi.CommandReceipt, error) {
	return botTextCommand[hostapi.BotSkillResult](ctx, c, hostapi.MethodBotSkillPut, ref, req, req.Content)
}

func (c *Client) BotSkillDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotSkillDeleteRequest) (hostapi.BotSkillResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotSkillResult](ctx, c, hostapi.MethodBotSkillDelete, ref, req)
}

func (c *Client) BotChatList(ctx context.Context, req hostapi.BotChatListRequest) (hostapi.BotChatListView, error) {
	return botQuery[hostapi.BotChatListView](ctx, c, hostapi.MethodBotChatList, req)
}

func (c *Client) BotChatCreate(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotChatCreateRequest) (hostapi.BotChatResult, *hostapi.CommandReceipt, error) {
	return botTextCommand[hostapi.BotChatResult](ctx, c, hostapi.MethodBotChatCreate, ref, req, req.Title)
}

func (c *Client) BotChatArchive(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotChatArchiveRequest) (hostapi.BotChatResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotChatResult](ctx, c, hostapi.MethodBotChatArchive, ref, req)
}

func (c *Client) BotChatDelete(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotChatDeleteRequest) (hostapi.BotChatResult, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.BotChatResult](ctx, c, hostapi.MethodBotChatDelete, ref, req)
}

func (c *Client) BotChatSend(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.BotChatSendRequest) (hostapi.BotTurnResult, *hostapi.CommandReceipt, error) {
	return botTextCommand[hostapi.BotTurnResult](ctx, c, hostapi.MethodBotChatSend, ref, req, req.Input)
}

func (c *Client) BotChatHistory(ctx context.Context, req hostapi.BotChatHistoryRequest) (hostapi.BotChatHistoryView, error) {
	return botQuery[hostapi.BotChatHistoryView](ctx, c, hostapi.MethodBotChatHistory, req)
}
