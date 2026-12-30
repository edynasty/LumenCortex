package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) requireHarnessVersion(name string) error {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor || minor < 10 || c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "external harnesses require Host API 1.10 on a local daemon")
	}
	if name != "" && name != "lcx" {
		return hostapi.CheckExternalHarnessID(name, minor)
	}
	return nil
}

func (c *Client) requireHarness(ctx context.Context, method string, scope hostapi.Scope) error {
	major, minor, err := hostapi.ParseVersion(c.handshake.HostAPI)
	m, ok := hostapi.LookupMethod(method)
	if err != nil || major != hostapi.APIMajor || !ok || !hostapi.MethodAvailableAt(m, minor) || c.handshake.Transport != hostapi.TransportDaemon {
		return hostapi.NewError(hostapi.CodeNotSupported, "harness method unavailable on this host")
	}
	for _, cap := range hostapi.HarnessRequiredCapabilities(method, scope.SessionID != "") {
		if err := c.require(cap); err != nil {
			return err
		}
	}
	if _, ok := ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta); ok {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "live harness methods do not accept caller command metadata")
	}
	return nil
}

// ListHarnesses reads only display metadata. Membership is rechecked by the
// daemon on each operation, so a stale listing cannot authorize a launch.
func (c *Client) ListHarnesses(ctx context.Context, scope hostapi.Scope) ([]hostapi.HarnessDescriptor, error) {
	if err := c.requireHarness(ctx, hostapi.MethodListHarnesses, scope); err != nil {
		return nil, err
	}
	if !hostapi.ValidP4ID(scope.WorkspaceID) || scope.SessionID != "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "workspace scope required")
	}
	res, err := callAs[hostapi.ListHarnessesResponse](ctx, c, hostapi.MethodListHarnesses, hostapi.ListHarnessesRequest{Scope: scope})
	return res.Harnesses, err
}

// HarnessCatalog reads the workspace cache or explicitly refreshes it. Never
// fall back to per-agent probes when the daemon lacks the catalog method.
func (c *Client) HarnessCatalog(ctx context.Context, req hostapi.HarnessCatalogRequest) ([]hostapi.HarnessCatalogEntry, error) {
	if err := c.requireHarness(ctx, hostapi.MethodHarnessCatalog, req.Scope); err != nil {
		return nil, err
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if req.Refresh != "" {
		if err := c.require(hostapi.CapExecutionIntent); err != nil {
			return nil, err
		}
	}
	res, err := callAs[hostapi.HarnessCatalogResponse](ctx, c, hostapi.MethodHarnessCatalog, req)
	return res.Entries, err
}

func (c *Client) callHarness(ctx context.Context, method string, scope hostapi.Scope, req any) (hostapi.HarnessView, error) {
	if err := c.requireHarness(ctx, method, scope); err != nil {
		return hostapi.HarnessView{}, err
	}
	if probe, ok := req.(hostapi.ProbeHarnessRequest); ok {
		_, minor, _ := hostapi.ParseVersion(c.handshake.HostAPI)
		if err := hostapi.CheckExternalHarnessID(probe.Harness, minor); err != nil {
			return hostapi.HarnessView{}, err
		}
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
