package backend

import (
	"context"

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
	// The mode is the one New fixed, not the environment now.
	if !r.daemonRequested {
		return DaemonStatus{Mode: "embedded", Workspaces: []hostapi.ManagedWorkspaceView{}}, nil
	}
	out := DaemonStatus{Mode: "daemon", Workspaces: []hostapi.ManagedWorkspaceView{}}
	r.daemonStatusMu.Lock()
	out.LastReleaseError = r.lastReleaseError
	r.daemonStatusMu.Unlock()
	if r.daemonInitErr != nil {
		out.Error = r.daemonInitErr.Error()
		return out, nil
	}
	c := r.daemon.current()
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

// DrainDaemon sends one daemon.drain the user asked for: "quiesce", "cancel_quiesce" or "stop".
// commandID is the caller's identity of that one intent (one per click); it is never re-sent here.
// A stop without confirm stops only an idle daemon; with active runs, terminals, servers or debug
// sessions it answers Unconfirmed with their inventory and the user decides whether to confirm.
func (r *Runtime) DrainDaemon(ctx context.Context, action string, confirm bool, commandID string) (DaemonDrainOutcome, error) {
	if !r.daemonRequested {
		return DaemonDrainOutcome{}, errDaemonUnsupported()
	}
	switch action {
	case hostapi.DrainActionQuiesce, hostapi.DrainActionCancelQuiesce, hostapi.DrainActionStop:
	default:
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "action must be quiesce, cancel_quiesce, or stop")
	}
	if !hostapi.ValidP4ID(commandID) {
		return DaemonDrainOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "an explicit commandId is required")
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
