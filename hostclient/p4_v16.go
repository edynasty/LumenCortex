package hostclient

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireV16(names ...string) error {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 6 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.6")
	}
	if c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "terminal and language server hosting require the local daemon")
	}
	for _, name := range names {
		if err := c.require(name); err != nil {
			return err
		}
	}
	return nil
}

// p4Caps mirrors the exact server conjunction: the SDK preflights the identical set and never
// sends a call it cannot authorize.
func p4Caps(method string, session bool, workspace ...bool) []string {
	return hostapi.V16RequiredCapabilities(method, session, workspace...)
}

func queryV16[Resp any](ctx context.Context, c *Client, method string, req any, session bool, workspace ...bool) (Resp, error) {
	var zero Resp
	if err := c.requireV16(p4Caps(method, session, workspace...)...); err != nil {
		return zero, err
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok && (hostapi.IsV16WP2Method(method) || hostapi.IsV16WP3Method(method)) {
		return zero, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	return callAs[Resp](ctx, c, method, req)
}

// commandV16 executes one durable 1.6 command with the explicit caller-chosen identity. The SDK
// never mints a namespace or ID; a missing or malformed identity refuses before any packet, and a
// transport that cannot return durable receipts is incompatible by construction.
func commandV16[Resp any](ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any, session bool, workspace ...bool) (Resp, *hostapi.CommandReceipt, error) {
	var out Resp
	if err := c.requireV16(p4Caps(method, session, workspace...)...); err != nil {
		return out, nil, err
	}
	return durableP4Command[Resp](ctx, c, method, ref, req)
}

// callDurableP4 returns a reply only when it belongs to the caller's durable
// command. Each operation must still interpret the receipt before using it.
func callDurableP4(ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any) (json.RawMessage, *hostapi.CommandReceipt, error) {
	var out json.RawMessage
	if hostapi.IsV16WP2Method(method) || hostapi.IsV16WP3Method(method) || hostapi.IsV17Method(method) || hostapi.IsBotMethod(method) {
		if !hostapi.ValidP4ID(ref.CommandNamespace) || !hostapi.ValidP4ID(ref.CommandID) {
			return out, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		for _, name := range ref.RequiredCapabilities {
			if err := c.require(name); err != nil {
				return out, nil, err
			}
		}
	}
	if strings.TrimSpace(ref.CommandNamespace) == "" || strings.TrimSpace(ref.CommandID) == "" {
		return out, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "an explicit durable command namespace and ID are required")
	}
	t, ok := c.t.(durableRecoveryTransport)
	if !ok {
		return out, nil, hostapi.NewError(hostapi.CodeNotSupported, "transport cannot return durable command receipts")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return out, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	ctx = WithCommand(ctx, hostapi.IPCCommandMeta{
		CommandNamespace:     ref.CommandNamespace,
		CommandID:            ref.CommandID,
		RequiredCapabilities: append([]string(nil), ref.RequiredCapabilities...),
	})
	raw, receipt, err := t.CallWithReceipt(ctx, method, body)
	if err != nil {
		return out, nil, asHostError(err)
	}
	if receipt == nil || receipt.Durability != hostapi.ReceiptDurabilityDurable ||
		receipt.CommandNamespace != ref.CommandNamespace || receipt.CommandID != ref.CommandID {
		return out, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "no matching durable receipt; reconcile the original command")
	}
	if receipt.Phase == hostapi.PhaseRejected && receipt.Error != nil {
		return out, receipt, receipt.Error
	}
	return raw, receipt, nil
}

func durableP4Command[Resp any](ctx context.Context, c *Client, method string, ref hostapi.IPCCommandMeta, req any) (Resp, *hostapi.CommandReceipt, error) {
	var out Resp
	raw, receipt, err := callDurableP4(ctx, c, method, ref, req)
	if err != nil {
		return out, receipt, err
	}
	if receipt.Phase != hostapi.PhaseSettled || receipt.Outcome != hostapi.OutcomeSucceeded || receipt.DispositionRef != "" {
		return out, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "receipt has no settled successful disposition; reconcile the original command")
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		var zero Resp
		return zero, receipt, hostapi.NewError(hostapi.CodeOutcomeUnknown, "cannot decode the command result; reconcile the original command")
	}
	return out, receipt, nil
}

func (c *Client) TerminalList(ctx context.Context, req hostapi.TerminalListRequest) (hostapi.TerminalListView, error) {
	return queryV16[hostapi.TerminalListView](ctx, c, hostapi.MethodTerminalList, req, req.Scope.SessionID != "")
}

func (c *Client) TerminalStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TerminalStartRequest) (hostapi.TerminalView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.TerminalView](ctx, c, hostapi.MethodTerminalStart, ref, req, req.Scope.SessionID != "")
}

func (c *Client) TerminalControl(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TerminalControlRequest) (hostapi.TerminalControlResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.TerminalControlResult](ctx, c, hostapi.MethodTerminalControl, ref, req, req.Scope.SessionID != "")
}

func (c *Client) TerminalWrite(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TerminalWriteRequest) (hostapi.TerminalWriteResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.TerminalWriteResult](ctx, c, hostapi.MethodTerminalWrite, ref, req, req.Scope.SessionID != "")
}

func (c *Client) TerminalResize(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TerminalResizeRequest) (hostapi.TerminalSizeResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.TerminalSizeResult](ctx, c, hostapi.MethodTerminalResize, ref, req, req.Scope.SessionID != "")
}

func (c *Client) TerminalClose(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.TerminalCloseRequest) (hostapi.TerminalCloseResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.TerminalCloseResult](ctx, c, hostapi.MethodTerminalClose, ref, req, req.Scope.SessionID != "")
}

func (c *Client) LSPStatus(ctx context.Context, req hostapi.LSPStatusRequest) (hostapi.LSPStatusView, error) {
	return queryV16[hostapi.LSPStatusView](ctx, c, hostapi.MethodLSPStatus, req, req.Scope.SessionID != "")
}

func (c *Client) LSPStart(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.LSPStartRequest) (hostapi.LSPServerView, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.LSPServerView](ctx, c, hostapi.MethodLSPStart, ref, req, req.Scope.SessionID != "")
}

func (c *Client) LSPStop(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.LSPStopRequest) (hostapi.LSPStopResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.LSPStopResult](ctx, c, hostapi.MethodLSPStop, ref, req, req.Scope.SessionID != "")
}

func (c *Client) LSPSyncDisk(ctx context.Context, ref hostapi.IPCCommandMeta, req hostapi.LSPSyncDiskRequest) (hostapi.LSPSyncDiskResult, *hostapi.CommandReceipt, error) {
	return commandV16[hostapi.LSPSyncDiskResult](ctx, c, hostapi.MethodLSPSyncDisk, ref, req, req.Scope.SessionID != "")
}

func (c *Client) LSPDiagnostics(ctx context.Context, req hostapi.LSPDiagnosticsRequest) (hostapi.LSPDiagnosticsView, error) {
	return queryV16[hostapi.LSPDiagnosticsView](ctx, c, hostapi.MethodLSPDiagnostics, req, req.Scope.SessionID != "")
}

// TerminalOutputStream is the typed offset-bound PTY byte stream.
type TerminalOutputStream struct{ s hostapi.Stream }

func (s *TerminalOutputStream) Next(ctx context.Context) (hostapi.TerminalOutputItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.TerminalOutputItem{}, asHostError(err)
	}
	var item hostapi.TerminalOutputItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.TerminalOutputItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

func (s *TerminalOutputStream) Close() error { return s.s.Close() }

// LSPWatchStream is the typed server status/publication watch.
type LSPWatchStream struct{ s hostapi.Stream }

func (s *LSPWatchStream) Next(ctx context.Context) (hostapi.LSPWatchItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.LSPWatchItem{}, asHostError(err)
	}
	var item hostapi.LSPWatchItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.LSPWatchItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

func (s *LSPWatchStream) Close() error { return s.s.Close() }

func (c *Client) openP4Stream(ctx context.Context, method string, req any, session bool) (hostapi.Stream, error) {
	if err := c.requireV16(p4Caps(method, session)...); err != nil {
		return nil, err
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok && hostapi.IsV16WP2Method(method) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	s, err := c.t.Stream(ctx, method, raw)
	if err != nil {
		return nil, asHostError(err)
	}
	return s, nil
}

// TerminalOutput opens the offset-bound PTY byte stream of one exact terminal reference.
func (c *Client) TerminalOutput(ctx context.Context, req hostapi.TerminalOutputRequest) (*TerminalOutputStream, error) {
	s, err := c.openP4Stream(ctx, hostapi.MethodTerminalOutput, req, req.Scope.SessionID != "")
	if err != nil {
		return nil, err
	}
	return &TerminalOutputStream{s: s}, nil
}

// LSPWatch opens the status/publication watch of one exact server generation.
func (c *Client) LSPWatch(ctx context.Context, req hostapi.LSPWatchRequest) (*LSPWatchStream, error) {
	s, err := c.openP4Stream(ctx, hostapi.MethodLSPWatch, req, req.Scope.SessionID != "")
	if err != nil {
		return nil, err
	}
	return &LSPWatchStream{s: s}, nil
}
