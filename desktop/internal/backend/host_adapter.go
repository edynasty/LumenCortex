package backend

import (
	"context"
	"errors"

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
	embedded *host.Embedded
	client   *hostclient.Client
}

// openHostAdapter serves the Host API over engine and supervisor in process. Grants are nil: Desktop
// is the trusted in-process host and may use every supported capability; Core still applies its own
// authorization (scopes, fences, run admission, trust) behind every method.
func openHostAdapter(ctx context.Context, engine *lcx.Engine, supervisor *lcx.RunSupervisor) (*hostAdapter, error) {
	authority := hostIntentAuthority
	embedded, err := host.NewEmbedded(host.Config{
		Engine:          engine,
		Supervisor:      supervisor,
		Principal:       host.Principal{Name: hostPrincipal},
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
	return &hostAdapter{embedded: embedded, client: client}, nil
}

// close stops admitting Host calls. It runs before the supervisor and the Engine close.
func (h *hostAdapter) close() {
	if h != nil {
		_ = h.embedded.Close()
	}
}

// supported refuses a capability this server does not implement or cannot serve now, before the
// call. Whether the principal may use it is the Host's decision at the call, never a cached one.
func (h *hostAdapter) supported(capability string) error {
	status := h.client.Capability(capability)
	if !status.Supported || !status.Available {
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	return nil
}

// permittedNow asks the Host whether capability is granted at this moment. A PERMISSION_DENIED answer
// means either a withheld grant or Core's own refusal of the target (a protected path, a fence); only
// a fresh handshake tells them apart without reading error text.
func (h *hostAdapter) permittedNow(ctx context.Context, capability string) bool {
	fresh, err := hostclient.Dial(ctx, h.embedded, hostClientName, HostClientVersion)
	if err != nil {
		return false
	}
	return fresh.Capability(capability).Permitted
}

// host returns the open workspace's adapter. The caller holds r.mu (read).
func (r *Runtime) hostLocked() (*hostAdapter, error) {
	if r.host == nil {
		return nil, ErrNoWorkspace
	}
	return r.host, nil
}

// sessionFromHost maps the Host's view of a session the Host just created onto the bridge's Session.
// A created session has no metadata, usage or error yet, so the view carries everything it holds;
// sessions read later still come from the Engine until the Host projects them fully (BLOCKED in the
// allowlist).
func sessionFromHost(v hostapi.SessionView) Session {
	return Session{
		ID:        v.SessionID,
		CreatedAt: v.CreatedAt,
		UpdatedAt: v.UpdatedAt,
		Status:    string(v.Status),
		ModelRef:  v.ModelRef,
		Agent:     v.AgentID,
		Goal:      v.Goal,
		Final:     v.Final,
	}
}

// isHostCode reports err as a Host error with code.
func isHostCode(err error, code hostapi.Code) bool {
	var e *hostapi.Error
	return errors.As(err, &e) && e.Code == code
}
