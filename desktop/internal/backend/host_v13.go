package backend

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Vault is read-only. Scope is derived from the current workspace, not supplied by Wails.
func (r *Runtime) ListWorktreeVault(ctx context.Context, generation uint64) (hostapi.QuarantineVaultView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.vaultHostLocked(generation)
	if err != nil {
		return hostapi.QuarantineVaultView{}, err
	}
	return h.client.QuarantineList(ctx, hostapi.QuarantineListRequest{Scope: h.client.Workspace()})
}

func (r *Runtime) InspectWorktreeVault(ctx context.Context, generation uint64, id string) (hostapi.QuarantineItemView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, err := r.vaultHostLocked(generation)
	if err != nil {
		return hostapi.QuarantineItemView{}, err
	}
	return h.client.QuarantineInspect(ctx, hostapi.QuarantineItemRequest{Scope: h.client.Workspace(), QuarantineID: id})
}

func (r *Runtime) vaultHostLocked(generation uint64) (*hostAdapter, error) {
	h, err := r.hostLocked()
	if err != nil {
		return nil, err
	}
	if r.generation != generation {
		return nil, ErrWorkspaceChanged
	}
	return h, h.supported(hostapi.CapQuarantineRead)
}

// Do not flatten an unresolved Host reply into a retryable, generic failure at the Wails boundary.
func unresolvedHostError(err error) error {
	code := hostapi.CodeOutcomeUnknown
	if he, ok := hostapi.AsError(err); ok {
		var detail struct {
			Reason         string `json:"reason"`
			DispositionRef string `json:"dispositionRef"`
		}
		if json.Unmarshal(he.Details, &detail) == nil && (detail.Reason == "cleanup_pending" || detail.DispositionRef == "cleanup_pending") {
			return fmt.Errorf("cleanup_pending: %w", err)
		}
		if he.Code == hostapi.CodeReconciliationRequired || he.Code == hostapi.CodeOutcomeUnknown {
			return err
		}
	}
	return fmt.Errorf("%s: %w", code, err)
}
