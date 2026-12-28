package backend

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

var errInvalidHarness = errors.New("unknown external harness")

func externalHarness(name string) bool { return name == "omp" || name == "agy" }

func harnessIntent(sessionID, input string, cfg AgentConfig) (hostapi.StartIntentRequest, error) {
	if !externalHarness(cfg.Harness) {
		return hostapi.StartIntentRequest{}, errInvalidHarness
	}
	if len(cfg.HarnessPaths) > maxContextPaths {
		return hostapi.StartIntentRequest{}, errors.New("too many harness context paths")
	}
	// The session may be in a different checkout. Check the picker's relative form here;
	// only Core can resolve the paths and symlinks under the leased checkout.
	for _, p := range cfg.HarnessPaths {
		if !filepath.IsLocal(p) || p == "." || path.Clean(p) != p || strings.ContainsAny(p, ":\\\x00\r\n") {
			return hostapi.StartIntentRequest{}, errors.New("invalid harness context path")
		}
	}
	return hostapi.StartIntentRequest{
		Scope: hostapi.Scope{SessionID: sessionID}, CommandID: newCommandID(), Input: input,
		Mode: hostapi.ModeInteractive, Harness: cfg.Harness, HarnessSettings: cfg.HarnessSettings, HarnessPaths: cfg.HarnessPaths,
		RequiredCapabilities: []string{hostapi.CapStartRefusals, hostapi.CapExternalHarness},
	}, nil
}

// Match the displayed workspace against the very pin used for dispatch. Only native creation
// and live run calls have no generation argument; a supplied zero is never a wildcard.
func (r *Runtime) pinHarnessWorkspace(expected *uint64) (workspacePin, error) {
	pin, err := r.pinWorkspace()
	if err != nil {
		return workspacePin{}, err
	}
	if expected != nil && (*expected == 0 || *expected != pin.generation) {
		return workspacePin{}, ErrWorkspaceChanged
	}
	return pin, nil
}

func (r *Runtime) ownsWorkspacePin(pin workspacePin) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.host == pin.host && r.generation == pin.generation && r.attachment.AttachmentID == pin.attachmentID
}

// A probe may take seconds. Keep the original client but never hold the workspace lock across
// the RPC or expose a stale result in another attachment, even on an A → B → A switch.
func (r *Runtime) harnessCall(ctx context.Context, expected *uint64, call func(*hostAdapter) (hostapi.HarnessView, error)) (hostapi.HarnessView, error) {
	pin, err := r.pinHarnessWorkspace(expected)
	if err != nil {
		return hostapi.HarnessView{}, err
	}
	if err := pin.host.supported(hostapi.CapExternalHarness); err != nil {
		return hostapi.HarnessView{}, err
	}
	if err := ctx.Err(); err != nil {
		return hostapi.HarnessView{}, err
	}
	view, err := call(pin.host)
	if !r.ownsWorkspacePin(pin) {
		return hostapi.HarnessView{}, ErrWorkspaceChanged
	}
	if err != nil {
		return hostapi.HarnessView{}, err
	}
	return view, nil
}

// ProbeHarness accepts an empty session ID for a draft. It never submits a prompt.
func (r *Runtime) ProbeHarness(ctx context.Context, sessionID, harness string, settings []hostapi.HarnessSetting, generation uint64) (hostapi.HarnessView, error) {
	if !externalHarness(harness) {
		return hostapi.HarnessView{}, errInvalidHarness
	}
	return r.harnessCall(ctx, &generation, func(h *hostAdapter) (hostapi.HarnessView, error) {
		return h.client.ProbeHarness(ctx, hostapi.ProbeHarnessRequest{
			Scope: h.client.Session(sessionID), Harness: harness, Settings: settings,
		})
	})
}

// HarnessState is a live snapshot, not session history or a cached run registry.
func (r *Runtime) HarnessState(ctx context.Context, sessionID string) (hostapi.HarnessView, error) {
	return r.harnessCall(ctx, nil, func(h *hostAdapter) (hostapi.HarnessView, error) {
		return h.client.HarnessState(ctx, hostapi.HarnessStateRequest{Scope: h.client.Session(sessionID)})
	})
}

// AnswerHarnessPermission sends the presented option once. Empty means cancel; a lost answer is
// never replayed, even if the caller has not seen the permission disappear yet.
func (r *Runtime) AnswerHarnessPermission(ctx context.Context, sessionID, runID, permissionID, optionID string) (hostapi.HarnessView, error) {
	return r.harnessCall(ctx, nil, func(h *hostAdapter) (hostapi.HarnessView, error) {
		return h.client.AnswerHarnessPermission(ctx, hostapi.AnswerHarnessPermissionRequest{
			Scope: h.client.Session(sessionID), RunID: runID, PermissionID: permissionID, OptionID: optionID,
		})
	})
}
