package backend

import (
	"context"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

// ToolPermissions keeps the two deny-only layers separate. Disabled is the
// editable list for Scope. GlobalDigest protects global edits; Revision and
// LegacyChanged belong exclusively to Core's workspace tools.policy record.
type ToolPermissions struct {
	Scope          string   `json:"scope"`
	AttachmentID   string   `json:"attachmentId,omitempty"`
	GlobalDigest   string   `json:"globalDigest"`
	GlobalDisabled []string `json:"globalDisabled"`
	Disabled       []string `json:"disabled"`
	Revision       int64    `json:"revision"`
	LegacyChanged  bool     `json:"legacyChanged,omitempty"`
}

// ToolPermissions reads the global layer on Welcome, plus the workspace layer
// for an open project. A corrupt policy must not look like an empty one.
func (r *Runtime) ToolPermissions() (ToolPermissions, error) {
	ctx := context.Background()
	cfg, eff, err := r.daemonConfigRead(ctx, r.currentWorkspace())
	if err != nil {
		return ToolPermissions{}, err
	}
	global := eff.DisabledTools
	if global == nil {
		global = []string{}
	}
	out := ToolPermissions{Scope: hostapi.ConfigScopeGlobal, GlobalDigest: cfg.GlobalDigest, GlobalDisabled: global, Disabled: global}
	if eff.Workspace == "" {
		return out, nil
	}
	pin, err := r.pinWorkspace()
	if err != nil {
		return ToolPermissions{}, err
	}
	if pin.workspace != eff.Workspace {
		return ToolPermissions{}, ErrWorkspaceChanged
	}
	h := pin.host
	if err := h.supported(hostapi.CapToolPolicyRead); err != nil {
		return ToolPermissions{}, err
	}
	view, err := h.client.ToolPolicy(ctx, hostapi.ToolPolicyRequest{Scope: h.client.Workspace()})
	if workspaceNotOpen(err) {
		return out, nil
	}
	if err != nil {
		return ToolPermissions{}, err
	}
	out.Scope, out.Revision, out.LegacyChanged = hostapi.ConfigScopeWorkspace, view.Revision, view.LegacyChanged
	out.AttachmentID = pin.attachmentID
	out.Disabled = view.DisabledToolIDs
	if out.Disabled == nil {
		out.Disabled = []string{}
	}
	return out, nil
}

// SaveToolPermissions never infers the write scope from workspace availability.
// An omitted scope is the original workspace-only binding, not a global edit.
func (r *Runtime) SaveToolPermissions(value ToolPermissions) (ToolPermissions, error) {
	disabled := value.Disabled
	if disabled == nil {
		disabled = []string{}
	}
	switch value.Scope {
	case hostapi.ConfigScopeGlobal:
		if err := r.daemonUpdateConfig(context.Background(), value.GlobalDigest, value.Scope, func(f *config.File) { f.DisabledTools = disabled }); err != nil {
			return ToolPermissions{}, err
		}
	case "", hostapi.ConfigScopeWorkspace:
		h, att, err := r.daemonHost()
		if err != nil {
			return ToolPermissions{}, err
		}
		if (value.Scope != "" || value.AttachmentID != "") && value.AttachmentID != att.AttachmentID {
			return ToolPermissions{}, ErrWorkspaceChanged
		}
		if err := h.supported(hostapi.CapToolPolicyWrite); err != nil {
			return ToolPermissions{}, err
		}
		if _, err := h.client.UpdateToolPolicy(context.Background(), hostapi.UpdateToolPolicyRequest{
			Scope: h.client.Workspace(), ExpectedRevision: value.Revision, DisabledToolIDs: disabled,
		}); err != nil {
			return ToolPermissions{}, err
		}
	default:
		return ToolPermissions{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid tool permission scope")
	}
	return r.ToolPermissions()
}

// mergeToolDenylists trims, deduplicates and sorts the run's own denylist.
func mergeToolDenylists(values ...[]string) []string {
	seen := map[string]struct{}{}
	for _, list := range values {
		for _, name := range list {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			seen[name] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
