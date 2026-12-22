package backend

import (
	"context"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ToolPermissions is the workspace tool policy as the permissions pane edits it. Core owns the policy
// (Host API 1.1 tools.policy, HP-P1C C3): it imported the Desktop file once and is the only writer
// since, the policy is deny-only, and every run's catalog is filtered by it at Start. Revision is the
// compare-and-swap token of an update; LegacyChanged reports that the retired Desktop file was edited
// after Core imported it, which Core refuses to guess about (updates and Starts fail until reconciled).
type ToolPermissions struct {
	Disabled      []string `json:"disabled"`
	Revision      int64    `json:"revision"`
	LegacyChanged bool     `json:"legacyChanged,omitempty"`
}

func toolPermissionsFromHost(v hostapi.ToolPolicyView) ToolPermissions {
	disabled := v.DisabledToolIDs
	if disabled == nil {
		disabled = []string{}
	}
	return ToolPermissions{Disabled: disabled, Revision: v.Revision, LegacyChanged: v.LegacyChanged}
}

// ToolPermissions reads the policy through the Host (DT-04c, MIGRATED_HOST).
func (r *Runtime) ToolPermissions() (ToolPermissions, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return ToolPermissions{}, err
	}
	if err := h.supported(hostapi.CapToolPolicyRead); err != nil {
		return ToolPermissions{}, err
	}
	view, err := h.client.ToolPolicy(context.Background(), hostapi.ToolPolicyRequest{Scope: h.client.Workspace()})
	if err != nil {
		return ToolPermissions{}, err
	}
	return toolPermissionsFromHost(view), nil
}

// SaveToolPermissions replaces the disabled tool ids through the Host under value.Revision. A policy
// changed since that revision is PRECONDITION_FAILED and nothing is written; an invalid id or list is
// INVALID_ARGUMENT. Core validates and normalizes the ids. The update is not idempotent, so after an
// unknown failure the page reads the policy again rather than resending.
func (r *Runtime) SaveToolPermissions(value ToolPermissions) (ToolPermissions, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return ToolPermissions{}, err
	}
	if err := h.supported(hostapi.CapToolPolicyWrite); err != nil {
		return ToolPermissions{}, err
	}
	disabled := value.Disabled
	if disabled == nil {
		disabled = []string{}
	}
	view, err := h.client.UpdateToolPolicy(context.Background(), hostapi.UpdateToolPolicyRequest{
		Scope: h.client.Workspace(), ExpectedRevision: value.Revision, DisabledToolIDs: disabled,
	})
	if err != nil {
		return ToolPermissions{}, err
	}
	return toolPermissionsFromHost(view), nil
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
