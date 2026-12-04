package host

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Host API 1.3 vault management (DT04-CR-19). Every method is scoped to this server's workspace: an item another
// workspace admitted is NOT_FOUND, and no response carries a vault path. A restore's destination is Core's choice.

func quarantineItemView(item runtime.QuarantinedWorktree) hostapi.QuarantineItemView {
	return hostapi.QuarantineItemView{
		QuarantineID: item.ID, State: item.State, SessionID: item.SessionID, Branch: item.Branch, Head: item.Head,
		Mode: item.Mode, StatusDigest: item.StatusDigest, TreeWitnessDigest: item.TreeWitnessDigest,
		CheckoutIdentity: item.CheckoutIdentity, IgnoredCount: len(item.IgnoredFiles),
		AdmittedEntries: item.EntryCount, AdmittedBytes: item.SizeBytes,
		CurrentEntries: item.CurrentEntries, CurrentBytes: item.CurrentBytes, Unaccountable: item.Unaccountable != "",
		QuarantinedAt: item.QuarantinedAt, DriftedAt: item.DriftedAt, DispositionDue: item.DispositionDue,
	}
}

func handleQuarantineList(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.QuarantineListRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	rep, err := h.engine.WorkspaceQuarantineVault(ctx)
	if err != nil {
		return nil, err
	}
	u := rep.Usage
	out := hostapi.QuarantineVaultView{Items: []hostapi.QuarantineItemView{}, Usage: hostapi.QuarantineUsageView{
		Entries: u.Entries, Bytes: u.Bytes, MaxEntries: u.MaxEntries, MaxBytes: u.MaxBytes, ReminderDays: u.ReminderDays,
		Unaccountable: u.Unaccountable, DispositionDue: u.DispositionDue,
	}}
	for i, item := range rep.Items {
		if i == hostapi.MaxPageItems {
			out.Truncated = true
			break
		}
		out.Items = append(out.Items, quarantineItemView(item))
	}
	return out, nil
}

func handleQuarantineInspect(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.QuarantineItemRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if req.QuarantineID == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "quarantineId is required")
	}
	item, err := h.engine.InspectWorkspaceQuarantinedWorktree(ctx, req.QuarantineID)
	if err != nil {
		return nil, err
	}
	return quarantineItemView(item), nil
}

func handleQuarantineRestore(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.QuarantineItemRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if req.QuarantineID == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "quarantineId is required")
	}
	guard, err := h.mutationGuard(ctx, hostapi.CapQuarantineRestore, req.Scope, false)
	if err != nil {
		return nil, err
	}
	var out hostapi.QuarantineRestoreResult
	if err := guard(ctx, func() error {
		restored, recovery, err := h.engine.RestoreWorkspaceQuarantinedWorktree(ctx, req.QuarantineID)
		if err != nil {
			return err
		}
		out = hostapi.QuarantineRestoreResult{QuarantineID: req.QuarantineID, RestoredPath: restored, Recovery: recovery, FilesOnly: true}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
