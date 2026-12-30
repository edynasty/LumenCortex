package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// DaemonStatus is what Settings → About shows of the Host this window talks to (DT-08, LIFE-01/02).
// In the Embedded session Mode is "embedded" and nothing else is set. In the daemon session Health
// and Workspaces are the daemon's own answers (daemon.health, workspace.list); Error is the refusal
// of either read, verbatim, while the rest stays what could be read.
type DaemonStatus struct {
	Mode string `json:"mode"`
	// Connected is false when this window holds no live daemon connection. The status read never
	// starts the daemon: after an explicit stop it stays stopped until the window next needs it.
	Connected  bool                           `json:"connected"`
	Health     *hostapi.DaemonHealthView      `json:"health,omitempty"`
	Workspaces []hostapi.ManagedWorkspaceView `json:"workspaces"`
	Error      string                         `json:"error,omitempty"`
	// LastReleaseError is the refusal of the last workspace.release (a project switch, window close or
	// quit), verbatim; a later successful release clears it. The switch itself never failed on it.
	LastReleaseError string `json:"lastReleaseError,omitempty"`
	// A pending upgrade is advisory: users can still inspect and finish work on the old host.
	RestartRequired  bool   `json:"restartRequired,omitempty"`
	RestartReason    string `json:"restartReason,omitempty"`
	RestartBlocked   string `json:"restartBlocked,omitempty"`
	CompanionVersion string `json:"companionVersion,omitempty"`
	CompanionCommit  string `json:"companionCommit,omitempty"`
	DaemonCommit     string `json:"daemonCommit,omitempty"`
}

// DaemonDrainOutcome is the answer of one explicit daemon.drain: the resulting state, whether the
// daemon confirmed it (Unconfirmed means a stop or quiesce that did not finish, or a stop refused
// because resources are still active), and the remaining inventory the user must confirm against.
type DaemonDrainOutcome struct {
	State       string                         `json:"state"`
	Unconfirmed bool                           `json:"unconfirmed,omitempty"`
	Workspaces  []hostapi.ManagedWorkspaceView `json:"workspaces"`
}

// DaemonStatus reads the daemon's health and managed workspaces over the live connection. It never
// starts (ensures) the daemon and never opens a workspace.
func (r *Runtime) DaemonStatus(ctx context.Context) (DaemonStatus, error) {
	out := DaemonStatus{Mode: "daemon", Workspaces: []hostapi.ManagedWorkspaceView{}}
	r.daemonStatusMu.Lock()
	out.LastReleaseError = r.lastReleaseError
	r.daemonStatusMu.Unlock()
	if r.daemonInitErr != nil {
		out.Error = r.daemonInitErr.Error()
		return out, nil
	}
	d := r.daemon
	d.mu.Lock()
	c, instance := d.control, d.endpoint.ServerInstanceID
	out.RestartRequired, out.RestartReason, out.RestartBlocked = d.restartReason != "", d.restartReason, d.restartBlocked
	out.CompanionVersion, out.CompanionCommit, out.DaemonCommit = d.companion.Version, d.companion.Commit, d.endpoint.Commit
	if d.connectErr != nil {
		out.Error = d.connectErr.Error()
	}
	d.mu.Unlock()
	if c == nil {
		return out, nil
	}
	health, err := c.DaemonHealth(ctx)
	if isHostCode(err, hostapi.CodeUnavailable) {
		return out, nil
	}
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	if health.ServerInstanceID != instance {
		out.Error = "daemon instance changed; reconnect to refresh its status"
		out.RestartBlocked = "unverified"
		return out, nil
	}
	out.Connected, out.Health = true, &health
	list, err := c.WorkspaceList(ctx)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	if list.Workspaces != nil {
		out.Workspaces = list.Workspaces
	}
	return out, nil
}

// DrainDaemon sends one explicit drain or retries a pending Desktop upgrade. Restart is a local
// orchestration of an idle-only stop and ensure; it is never a new Host action or a forced stop.
// commandID is the caller's identity of that one intent (one per click); it is never re-sent here.
// A stop without confirm stops only an idle daemon; with active runs, terminals, servers or debug
// sessions it answers Unconfirmed with their inventory and the user decides whether to confirm.
func (r *Runtime) DrainDaemon(ctx context.Context, action string, confirm bool, commandID string) (DaemonDrainOutcome, error) {
	switch action {
	case hostapi.DrainActionQuiesce, hostapi.DrainActionCancelQuiesce, hostapi.DrainActionStop, "restart":
	default:
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "action must be quiesce, cancel_quiesce, stop, or restart")
	}
	if !hostapi.ValidP4ID(commandID) {
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "an explicit commandId is required")
	}
	if r.daemon.updating.Load() {
		return DaemonDrainOutcome{}, updateInProgress()
	}
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if r.daemon.updating.Load() {
		return DaemonDrainOutcome{}, updateInProgress()
	}
	if action == "restart" {
		if confirm {
			return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "restart cannot force a stop")
		}
		return r.restartDaemon(ctx, commandID)
	}
	// A drain goes to the daemon this window is connected to; it never starts one to stop it.
	c := r.daemon.current()
	if c == nil {
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeUnavailable, "the background service is not connected")
	}
	meta := hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: commandID}
	res, err := c.DaemonDrain(hostclient.WithCommand(ctx, meta), hostapi.DaemonDrainRequest{Action: action, Confirm: confirm})
	if err != nil {
		return DaemonDrainOutcome{}, err
	}
	out := DaemonDrainOutcome{State: res.State, Unconfirmed: res.Unconfirmed, Workspaces: res.Workspaces}
	if out.Workspaces == nil {
		out.Workspaces = []hostapi.ManagedWorkspaceView{}
	}
	return out, nil
}

// Only stable and preview product versions are ordered. A different, unknown version is not
// evidence of an upgrade, and a newer resident must not be silently downgraded.
func daemonVersion(s string) (v [4]int, valid bool) {
	s = strings.TrimPrefix(s, "v")
	base, suffix, preview := strings.Cut(s, "-")
	if preview && suffix != "preview" {
		return v, false
	}
	if !preview {
		v[3] = 1
	}
	_, err := fmt.Sscanf(base, "%d.%d.%d", &v[0], &v[1], &v[2])
	return v, err == nil && base == fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) && v[0] >= 0 && v[1] >= 0 && v[2] >= 0
}

func (d *daemonConn) buildMismatch(version string) (reason, blocked string) {
	a, aOK := daemonVersion(version)
	b, bOK := daemonVersion(d.companion.Version)
	if !aOK || !bOK {
		return "stale", "unverified"
	}
	cmp := slices.Compare(a[:], b[:])
	if cmp == 0 && d.endpoint.Commit == d.companion.Commit && d.endpoint.Modified == d.companion.Modified {
		return "", ""
	}
	resident, _ := time.Parse(time.RFC3339, d.endpoint.CommitTime)
	bundled, _ := time.Parse(time.RFC3339, d.companion.CommitTime)
	if cmp > 0 || (cmp == 0 && !bundled.IsZero() && resident.After(bundled)) {
		return "stale", "newer"
	}
	// A legacy resident lacks revision metadata. A stamped companion can replace it, but not
	// vice versa: never replace a known revision with an unidentified build at the same version.
	if !d.verified || d.started || (cmp == 0 && d.companion.Commit == "") {
		return "stale", "unverified"
	}
	return "stale", ""
}

func (d *daemonConn) recoverSchema(ctx context.Context, c *hostclient.Client, refusal error) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// A freshly ensured companion already failed to open the store. Preserve the actual schema
	// error instead of looping or trying to change the database.
	if !d.managed || d.control != c || d.started || d.restartReason != "" {
		return false, refusal
	}
	d.restartReason = "schema_too_new"
	if !d.verified {
		d.restartBlocked = "unverified"
		return false, refusal
	}
	result, err := d.restartLocked(ctx, newCommandMeta(c, "schema").CommandID)
	if err != nil {
		d.connectErr = err
		return false, err
	}
	if result.Unconfirmed {
		return false, refusal
	}
	return true, nil
}

func (r *Runtime) restartDaemon(ctx context.Context, commandID string) (DaemonDrainOutcome, error) {
	d := r.daemon
	d.mu.Lock()
	if d.control == nil || !d.managed || d.restartBlocked != "busy" {
		d.mu.Unlock()
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "no pending idle restart")
	}
	out, err := d.restartLocked(ctx, commandID)
	d.connectErr = err
	retired := d.control == nil
	d.mu.Unlock()
	if retired {
		// Stop was confirmed but replacement failed; the old workspace no longer exists.
		r.detachRetiredWorkspace()
	}
	if err != nil || out.Unconfirmed {
		return out, err
	}
	return out, r.reattachDaemonWorkspace(ctx)
}

// A replacement has no attachments. Never leave an adapter targeting the old generation.
// The caller holds r.lifecycle, including across a switch to a schema-blocked project.
func (r *Runtime) detachRetiredWorkspace() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := r.workspace
	if r.host != nil {
		// Even a failed reattach invalidates every observer of the old instance.
		r.generation++
	}
	r.cancelCatalogRefreshesLocked()
	r.host, r.attachment, r.workspace = nil, daemonAttachment{}, ""
	r.clearWorktreeInspections()
	return path
}

func (r *Runtime) reattachDaemonWorkspace(ctx context.Context) error {
	path := r.detachRetiredWorkspace()
	if path == "" {
		return nil
	}
	_, err := r.openDaemonWorkspace(ctx, path)
	return err
}

// Observers can remain attached after a run ends, and every workspace starts an idle built-in
// plugin. Only Core can distinguish idle built-ins from plugins with active workers or leases.
func daemonBusy(health hostapi.DaemonHealthView, workspaces []hostapi.ManagedWorkspaceView) bool {
	if health.State != hostapi.DaemonStateReady && health.State != hostapi.DaemonStateDegraded ||
		health.WorkspaceCount != len(workspaces) {
		return true
	}
	for _, w := range workspaces {
		i := w.Inventory
		if w.State == hostapi.WorkspaceStateOpening || w.State == hostapi.WorkspaceStateStopping ||
			len(i.ActiveRunSessions) != 0 || i.ActiveJobs != 0 || i.AdmittingJobs != 0 || i.LSPServers != 0 ||
			i.MCPServers != 0 || i.ActiveDebugSessions != 0 {
			return true
		}
	}
	return false
}

// A pinned peer cannot transparently redial the socket path after a successor takes over.
type drainPeer struct {
	*hostclient.Client
	transport *hostclient.IPCTransport
	health    hostapi.DaemonHealthView
}

func (d *daemonConn) discovery(ctx context.Context) (daemonDiscovery, error) {
	var live daemonDiscovery
	raw, err := d.cli(ctx, []string{"daemon", "status"})
	if err != nil {
		return live, err
	}
	if err := json.Unmarshal(raw, &live); err != nil {
		return live, err
	}
	return live, nil
}

func (d *daemonConn) verifyDiscovery(live daemonDiscovery) error {
	if !d.managed || !d.verified || !live.VerifiedDefault || live.Endpoint != d.endpoint {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "cannot verify the original default daemon")
	}
	if live.Companion != d.companion {
		return hostapi.NewError(hostapi.CodePreconditionFailed, "the bundled companion changed; reopen Desktop before restarting")
	}
	return nil
}

func pinDrainPeer(ctx context.Context, endpoint daemonEndpoint, token, version string) (*drainPeer, error) {
	var used atomic.Bool
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{Token: token, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		if used.Swap(true) {
			return nil, net.ErrClosed
		}
		var dial net.Dialer
		return dial.DialContext(ctx, "unix", endpoint.SocketPath)
	}})
	if err != nil {
		return nil, err
	}
	c, err := hostclient.Dial(ctx, tr, hostClientName, HostClientVersion, hostapi.CapDaemonAdmin, hostapi.CapDaemonDetach)
	if err != nil {
		tr.Close()
		return nil, err
	}
	health, err := c.DaemonHealth(ctx)
	if err != nil {
		tr.Close()
		return nil, err
	}
	if c.Handshake().ServerInstanceID != endpoint.ServerInstanceID || health.ServerInstanceID != endpoint.ServerInstanceID ||
		!health.StartedAt.Equal(endpoint.StartedAt) || health.ProductVersion != c.Handshake().ProductVersion ||
		(version != "" && health.ProductVersion != version) {
		tr.Close()
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "daemon changed before restart")
	}
	return &drainPeer{Client: c, transport: tr, health: health}, nil
}

// restartLocked is serialized with ensure and authentication. Only a clean receipt authorizes
// replacement: neither a timeout nor a disconnected socket proves that teardown completed.
func (d *daemonConn) restartLocked(ctx context.Context, commandID string) (DaemonDrainOutcome, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out DaemonDrainOutcome
	retry := d.restartBlocked == "busy"
	d.restartBlocked = "unverified"
	live, err := d.discovery(ctx)
	if err != nil {
		return out, err
	}
	if err := d.verifyDiscovery(live); err != nil {
		return out, err
	}
	peer, err := pinDrainPeer(ctx, d.endpoint, d.record.Token, d.control.Handshake().ProductVersion)
	if err != nil {
		return out, err
	}
	defer peer.transport.Close()
	c, health := peer.Client, peer.health
	list, err := c.WorkspaceList(ctx)
	if err != nil {
		return out, err
	}
	if (!retry && health.ActiveStreams != 0) || daemonBusy(health, list.Workspaces) {
		d.restartBlocked = "busy"
		return DaemonDrainOutcome{State: health.State, Unconfirmed: true, Workspaces: list.Workspaces}, nil
	}
	// Inventory is advisory. Only Core can atomically fence admissions, terminals, kernels and
	// other resources not represented in the wire inventory. Never pass confirm, even on retry.
	d.restartBlocked = "unconfirmed"
	meta := hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: commandID}
	result, err := c.DaemonDrain(hostclient.WithCommand(ctx, meta), hostapi.DaemonDrainRequest{Action: hostapi.DrainActionStop})
	if err != nil {
		return out, err
	}
	if result.Unconfirmed || result.State != hostapi.DaemonStateStopping {
		if result.State != hostapi.DaemonStateQuiescing {
			return out, hostapi.NewError(hostapi.CodeOutcomeUnknown, "daemon did not confirm a clean stop; check its status before restarting")
		}
		// An admission raced the probe. Undo only a reversible refusal on our pinned socket.
		resumed, err := c.DaemonDrain(hostclient.WithCommand(ctx, newCommandMeta(c, "resume")), hostapi.DaemonDrainRequest{Action: hostapi.DrainActionCancelQuiesce})
		if err != nil {
			return out, err
		}
		d.restartBlocked = "busy"
		return DaemonDrainOutcome{State: resumed.State, Unconfirmed: true, Workspaces: result.Workspaces}, nil
	}
	previous, expected, reason := d.endpoint.ServerInstanceID, d.companion, d.restartReason
	d.closeTransportsLocked()
	if err := d.ensureLocked(ctx); err != nil {
		return out, err
	}
	if !d.started || !d.verified || d.endpoint.ServerInstanceID == previous || d.companion != expected || d.restartReason != "" {
		d.restartReason, d.restartBlocked = reason, "unverified"
		d.closeTransportsLocked()
		return out, hostapi.NewError(hostapi.CodePreconditionFailed, "could not verify replacement daemon identity")
	}
	health, err = d.control.DaemonHealth(ctx)
	if err != nil || health.ServerInstanceID != d.endpoint.ServerInstanceID {
		d.closeTransportsLocked()
		if err != nil {
			return out, err
		}
		return out, hostapi.NewError(hostapi.CodeUnavailable, "replacement daemon changed after authentication")
	}
	return DaemonDrainOutcome{State: health.State, Workspaces: []hostapi.ManagedWorkspaceView{}}, nil
}
