package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Engine durable host command receipt facade methods (HP-P2 / P2-ENG-02).
// These delegate directly to the Engine's single SQLite session.Store without exposing *sql.DB.

func (e *Engine) EnsureActiveHostNamespace(ctx context.Context, principalID, workspaceID string) (session.HostCommandNamespace, error) {
	return e.store.EnsureActiveHostNamespace(ctx, principalID, workspaceID)
}

func (e *Engine) RotateHostNamespace(ctx context.Context, principalID, workspaceID string) (session.HostCommandNamespace, error) {
	return e.store.RotateHostNamespace(ctx, principalID, workspaceID)
}

func (e *Engine) SyncHostNamespace(ctx context.Context, namespace, principalID, workspaceID, status string) error {
	return e.store.SyncHostNamespace(ctx, namespace, principalID, workspaceID, status)
}

func (e *Engine) RetireHostNamespaceIfPresent(ctx context.Context, namespace, principalID, workspaceID string) error {
	return e.store.RetireHostNamespaceIfPresent(ctx, namespace, principalID, workspaceID)
}

func (e *Engine) ActiveSyncedHostNamespaces(ctx context.Context, workspaceID string) ([]string, error) {
	return e.store.ActiveSyncedHostNamespaces(ctx, workspaceID)
}

func (e *Engine) RetireHostNamespaces(ctx context.Context, workspaceID string, namespaces []string) (int, error) {
	return e.store.RetireHostNamespaces(ctx, workspaceID, namespaces)
}

func (e *Engine) HostReceiptStoreID() string {
	return e.store.HostReceiptStoreID()
}

func (e *Engine) HostReceiptContinuitySeq(ctx context.Context, namespace string) (int64, error) {
	return e.store.HostReceiptContinuitySeq(ctx, namespace)
}

func (e *Engine) GetHostReceipt(ctx context.Context, namespace, commandID, principalID, workspaceID string) (session.HostCommandReceipt, error) {
	return e.store.GetHostReceipt(ctx, namespace, commandID, principalID, workspaceID)
}

func (e *Engine) ReserveHostReceipt(ctx context.Context, rec session.HostCommandReceipt) (*session.HostCommandReceipt, bool, error) {
	return e.store.ReserveHostReceipt(ctx, rec)
}

func (e *Engine) ReserveHostReceiptWithContinuity(ctx context.Context, rec session.HostCommandReceipt, minSeq int64) (*session.HostCommandReceipt, bool, int64, error) {
	return e.store.ReserveHostReceiptWithContinuity(ctx, rec, minSeq)
}

func (e *Engine) CommitHostReceipt(ctx context.Context, rec session.HostCommandReceipt) error {
	return e.store.CommitHostReceipt(ctx, rec)
}

func (e *Engine) AttachHostReceiptDisposition(ctx context.Context, namespace, commandID, disposition string) error {
	return e.store.AttachHostReceiptDisposition(ctx, namespace, commandID, disposition)
}

func (e *Engine) CompactRetiredHostReceipts(ctx context.Context, keepRows int) (int, error) {
	return e.store.CompactRetiredHostReceipts(ctx, keepRows)
}

func (e *Engine) SetHostReceiptRetentionPolicy(p session.HostReceiptRetentionPolicy) {
	e.store.SetHostReceiptRetentionPolicy(p)
}

func (e *Engine) HostReceiptRetentionPolicy() session.HostReceiptRetentionPolicy {
	return e.store.HostReceiptRetentionPolicy()
}

func (e *Engine) AcknowledgeRetiredHostReceiptOutcomeUnknown(ctx context.Context, namespace, commandID, principalID string) (bool, error) {
	return e.store.AcknowledgeRetiredHostReceiptOutcomeUnknown(ctx, namespace, commandID, principalID)
}

// AcknowledgeHostReceiptOutcomeUnknown records the owning principal's acknowledgement of a settled
// outcome-unknown receipt in an active or retired namespace (P2INC-OPUS-F03).
func (e *Engine) AcknowledgeHostReceiptOutcomeUnknown(ctx context.Context, namespace, commandID, principalID, workspaceID string) (session.HostReceiptAcknowledgement, error) {
	return e.store.AcknowledgeHostReceiptOutcomeUnknown(ctx, namespace, commandID, principalID, workspaceID)
}

// HostReclaimCandidates lists active namespaces holding reclaimable clean receipts in victim order
// (P2INC-OPUS-F05).
func (e *Engine) HostReclaimCandidates(ctx context.Context) ([]session.HostCommandNamespace, error) {
	return e.store.HostReclaimCandidates(ctx)
}

func (e *Engine) MaintainHostReceipts(ctx context.Context) (session.HostReceiptMaintenanceResult, error) {
	return e.store.MaintainHostReceipts(ctx)
}

func (e *Engine) ActiveHostNamespaceSaturated(ctx context.Context, namespace string) (bool, error) {
	return e.store.ActiveHostNamespaceSaturated(ctx, namespace)
}

func (e *Engine) HostReceiptStats(ctx context.Context) (session.HostReceiptStats, error) {
	return e.store.HostReceiptStats(ctx)
}

func mapHostSettlementOutcome(status string) string {
	switch status {
	case agent.StatusCompleted:
		return "succeeded"
	case agent.StatusFailed:
		return "failed"
	case agent.StatusInterrupted:
		return "interrupted"
	case agent.StatusWaitingGate:
		return "waiting_gate"
	default:
		return "outcome_unknown"
	}
}

// HostTerminalStartProofs reads the sealed terminal.start proofs of one exact terminal id of
// this principal and scope; the host layer uses the unique proof to authorize a lost-terminal
// listing after a server instance restart. It is a read-only query.
func (e *Engine) HostTerminalStartProofs(ctx context.Context, principalID, workspaceID, sessionID, terminalID string) ([]string, error) {
	return e.store.HostTerminalStartProofs(ctx, principalID, workspaceID, sessionID, terminalID)
}
