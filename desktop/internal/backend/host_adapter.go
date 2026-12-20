package backend

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The Host adapter is Desktop's seam onto the Stable Host Contract (DT-04b, HP-P1C). It owns no
// runtime of its own: host.Embedded wraps the very Engine and RunSupervisor the Runtime opened, so a
// migrated binding and a not yet migrated one act on one store, one supervisor and one set of runs.
// The typed hostclient is the only way a migrated binding reaches Core; when the Host refuses, the
// refusal is the answer (no call falls back to the Engine).
//
// Which bindings go through here and which still call the Engine directly is recorded per call in
// docs/desktop-2.0/host-integration/direct-allowlist.json; host_allowlist_test.go checks the record
// against the source.

const (
	// hostPrincipal is the actor the Host records for this process. It is the same name the direct
	// approval calls used, so a migrated approval records the actor it always did.
	hostPrincipal  = "desktop-user"
	hostClientName = "lumencortex-desktop"
)

// HostClientVersion is the Desktop version the handshake reports; main sets it from the build.
var HostClientVersion = "0.0.0-dev"

// hostIntentAuthority is the most this process may request when it starts a run: the policy and
// delegation a user can already choose in Desktop. Core still caps each run by its agent.
var hostIntentAuthority = host.IntentAuthority{Policy: hostapi.PolicyFull, Delegation: "isolated"}

type hostAdapter struct {
	embedded   *embeddedHost
	client     *hostclient.Client
	apiVersion string
	apiMinor   int
	// daemon marks an adapter over the daemon connection (no embedded host to close).
	daemon bool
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

// Embedded has no Remove RPC. Guard the legacy Remove transition through the same
// Desktop-owned grant update entry point as the Embedded transport.
type embeddedHost struct {
	*host.Embedded
	removeGate *host.GrantGate
	grantMu    sync.Mutex
}

// SetGrants replaces the grants of both gates. nil restores Desktop's own grant set
// (desktopEmbeddedGrants), not Core's nil default: Core's nil keeps every Host API 1.5 addition out.
func (h *embeddedHost) SetGrants(grants []string) {
	if grants == nil {
		grants = desktopEmbeddedGrants()
	}
	h.grantMu.Lock()
	defer h.grantMu.Unlock()
	h.removeGate.SetGrants([]string{})
	h.Embedded.SetGrants(grants)
	h.removeGate.SetGrants(grants)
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

// desktopEmbeddedGrants is the explicit grant set of the trusted in-process host: every supported
// capability except the daemon-only ones (durable receipts, configuration, credentials, the native
// child recovery commands), and the context-graph experience unless Cognitive is on. It is never nil:
// Core's embeddedGrants(nil) leaves out every Host API 1.5 addition and the native-child recovery read.
func desktopEmbeddedGrants() []string {
	grants := []string{}
	for _, c := range hostapi.SupportedCapabilities() {
		if hostapi.IsDaemonOnlyCapability(c) {
			continue
		}
		if c == hostapi.CapSessionContextExperience && !cognitionEnabled() {
			continue
		}
		grants = append(grants, c)
	}
	return grants
}

// openHostAdapter serves the Host API over engine and supervisor in process under Desktop's explicit
// grant set (desktopEmbeddedGrants); Core still applies its own authorization (scopes, fences, run
// admission, trust) behind every method.
func openHostAdapter(ctx context.Context, engine *lcx.Engine, supervisor *lcx.RunSupervisor) (*hostAdapter, error) {
	authority := hostIntentAuthority
	grants := desktopEmbeddedGrants()
	embedded, err := host.NewEmbedded(host.Config{
		Engine:          engine,
		Supervisor:      supervisor,
		Principal:       host.Principal{Name: hostPrincipal},
		Grants:          grants,
		IntentAuthority: &authority,
	})
	if err != nil {
		return nil, err
	}
	client, err := hostclient.Dial(ctx, embedded, hostClientName, HostClientVersion)
	if err != nil {
		_ = embedded.Close()
		return nil, err
	}
	selected := client.Handshake().HostAPI
	_, minor, _ := hostapi.ParseVersion(selected) // Dial validated the selected major/version.
	return &hostAdapter{embedded: &embeddedHost{Embedded: embedded, removeGate: host.NewGrantGate(grants, nil)}, client: client, apiVersion: selected, apiMinor: minor}, nil
}

// close stops admitting Host calls. It runs before the supervisor and the Engine close.
func (h *hostAdapter) close() {
	if h != nil && h.embedded != nil {
		h.embedded.removeGate.Close()
		_ = h.embedded.Close()
	}
}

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
		Title: v.Title, Pinned: v.Pinned, Archived: v.Archived,
	}
}

// isHostCode reports err as a Host error with code.
func isHostCode(err error, code hostapi.Code) bool {
	var e *hostapi.Error
	return errors.As(err, &e) && e.Code == code
}
