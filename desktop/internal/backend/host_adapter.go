package backend

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// The Host adapter is Desktop's seam onto the Stable Host Contract (DT-04b, HP-P1C, DT-08). It owns
// no runtime of its own: every binding reaches the managed lcx daemon over its UDS through the
// typed hostclient, and when the Host refuses, the refusal is the answer (there is no in-process
// Engine to fall back to).
//
// The per-binding record is docs/desktop-2.0/host-integration/direct-allowlist.json;
// host_allowlist_test.go checks it against the source.

const (
	// hostPrincipal is the principal Desktop's daemon client is registered under. The daemon derives
	// every recorded actor from it; no request names an actor of its own (M-11).
	hostPrincipal  = "desktop-user"
	hostClientName = "lumencortex-desktop"
)

// HostClientVersion is the Desktop version the handshake reports; main sets it from the build.
var HostClientVersion = "0.0.0-dev"

type hostAdapter struct {
	client     *hostclient.Client
	apiVersion string
	apiMinor   int
	// pluginDesired caches this attachment's plugin desired-state digest (DESK-W3 plugins,
	// daemon_plugins.go); it dies with the adapter on a switch or release.
	pluginDesired daemonPluginDesired
	// startIntentHook, when set by a test, replaces the execution.startIntent call (to lose an answer).
	startIntentHook func(context.Context, hostapi.StartIntentRequest) (hostapi.CommandReceipt, error)
	// rowReadHook, when set by a test, fails a session row read before it is sent (a read after a write).
	rowReadHook func(sessionID string) error
	// DESK-W3 MCP: the last physical-scope reads used by the legacy write bindings.
	mcpConfigReads sync.Map
}

// startIntent sends execution.startIntent once.
func (h *hostAdapter) startIntent(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
	if h.startIntentHook != nil {
		return h.startIntentHook(ctx, req)
	}
	return h.client.StartIntent(ctx, req)
}

// cognitionEnabled reports the Cognitive opt-in (LCX_COGNITION=1). Desktop v0.3.0 ships with it off;
// Core's handshake does not read it, so Desktop withholds the experience grant itself.
func cognitionEnabled() bool { return os.Getenv("LCX_COGNITION") == "1" }

// supported checks the negotiated capabilities. The server still enforces live authorization on
// every call; a permitted handshake is not permission to reuse a prior response.
func (h *hostAdapter) supported(capability string) error {
	status := h.client.Capability(capability)
	if !status.Supported || !status.Available {
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	if !status.Permitted {
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	return nil
}

// host returns the open workspace's adapter. The caller holds r.mu (read).
func (r *Runtime) hostLocked() (*hostAdapter, error) {
	if r.host == nil {
		return nil, ErrNoWorkspace
	}
	return r.host, nil
}

// sessionFromHost maps a session view (the create answer) onto the page's row when the row itself
// could not be read: what the view holds is kept, and the runtime, usage and cause stay unknown.
func sessionFromHost(v hostapi.SessionView) Session {
	return Session{
		ID: v.SessionID, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Status: string(v.Status), Kind: v.Kind,
		ModelRef: v.ModelRef, Agent: v.AgentID, Goal: v.Goal, Final: v.Final,
		Title: v.Title, Pinned: v.Pinned, Archived: v.Archived, Harness: v.Harness,
	}
}

// isHostCode reports err as a Host error with code.
func isHostCode(err error, code hostapi.Code) bool {
	var e *hostapi.Error
	return errors.As(err, &e) && e.Code == code
}
