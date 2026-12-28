package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireHarnessVersion() error {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 10 || c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "external harnesses require Host API 1.10 on a local daemon")
	}
	return nil
}

func (c *Client) callHarness(ctx context.Context, method string, scope hostapi.Scope, req any) (hostapi.HarnessView, error) {
	if err := c.requireHarnessVersion(); err != nil {
		return hostapi.HarnessView{}, err
	}
	for _, cap := range hostapi.HarnessRequiredCapabilities(method, scope.SessionID != "") {
		if err := c.require(cap); err != nil {
			return hostapi.HarnessView{}, err
		}
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok {
		return hostapi.HarnessView{}, hostapi.NewError(hostapi.CodeInvalidArgument, "live harness methods do not accept caller command metadata")
	}
	if decision, ok := req.(hostapi.AnswerHarnessPermissionRequest); ok {
		if !hostapi.ValidP4ID(decision.PermissionID) {
			return hostapi.HarnessView{}, hostapi.NewError(hostapi.CodeInvalidArgument, "")
		}
		ctx = WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: c.handshake.CommandNamespace, CommandID: decision.PermissionID})
	}
	return callAs[hostapi.HarnessView](ctx, c, method, req)
}

// ProbeHarness negotiates an agent catalog without sending a model turn.
func (c *Client) ProbeHarness(ctx context.Context, req hostapi.ProbeHarnessRequest) (hostapi.HarnessView, error) {
	return c.callHarness(ctx, hostapi.MethodProbeHarness, req.Scope, req)
}

// HarnessState reads a snapshot, not a transcript or proof of completion.
func (c *Client) HarnessState(ctx context.Context, req hostapi.HarnessStateRequest) (hostapi.HarnessView, error) {
	return c.callHarness(ctx, hostapi.MethodHarnessState, req.Scope, req)
}

// AnswerHarnessPermission consumes a callback once. After a lost response,
// refresh HarnessState; no durable command receipt contains this display data.
func (c *Client) AnswerHarnessPermission(ctx context.Context, req hostapi.AnswerHarnessPermissionRequest) (hostapi.HarnessView, error) {
	return c.callHarness(ctx, hostapi.MethodAnswerHarnessPermission, req.Scope, req)
}
