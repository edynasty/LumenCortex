package hostapi

// Host API 1.3 (HP-P2) additive: authorized acknowledgement of outcome-unknown durable receipts
// (P2INC-OPUS-F03). Frozen v1.0, v1.1 and v1.2 are untouched; execution.receipt stays read-only.
//
// A durable command receipt that settled with an unknown outcome (crash recovery, post-effect error,
// lost reply) keeps counting against its principal's unresolved-receipt budget until the client has
// reconciled it. After reconciling from session/run state, the owning client acknowledges it:
//
//   - Acknowledging confirms that the outcome is unknown and has been reconciled; it never states that
//     the original execution succeeded or failed. The receipt keeps its original outcome, identity and
//     intent digest, and replaying its command id still returns the fenced receipt without executing.
//   - Only a settled outcome-unknown receipt of the caller's own principal is acknowledgeable. In-flight
//     receipts, rejected or clean settled receipts, and receipts with a pending cleanup obligation
//     (released only by Core after it verifies the cleanup) return PRECONDITION_FAILED.
//   - The command identity of an acknowledgement IS the target receipt identity: command.commandNamespace
//     and command.commandId must equal the request's commandNamespace and commandId. The call is
//     idempotent by that identity, writes no receipt of its own and consults no admission budget, so it
//     stays reachable when every new-command budget is spent.
//   - scope.workspaceId selects the workspace receipt domain; an empty workspaceId selects the daemon's
//     global control receipt domain (the same routing as execution.receipt).
//   - It is daemon-only and gated by CapReceiptsAcknowledge, which existing client registrations do not
//     hold until an operator grants it (no silent privilege increase).
const (
	MethodAcknowledgeReceipt = "execution.receipt.acknowledge"

	// CapReceiptsAcknowledge authorizes acknowledging one's own outcome-unknown durable receipts.
	CapReceiptsAcknowledge = "commands.receipts.acknowledge.v1"

	// ReceiptDispositionOutcomeUnknownAcknowledged is the CommandReceipt.DispositionRef of an
	// acknowledged outcome-unknown receipt: still settled with an unknown outcome, no reconciliation
	// left, reclaimable as history.
	ReceiptDispositionOutcomeUnknownAcknowledged = "outcome_unknown_acknowledged"
)

var v13ReceiptCatalog = []Method{
	{MethodAcknowledgeReceipt, KindCommand, CapReceiptsAcknowledge, "AcknowledgeReceiptRequest", "AcknowledgeReceiptResult", true, "1.3"},
}

// AcknowledgeReceiptRequest names the outcome-unknown receipt the caller has reconciled.
type AcknowledgeReceiptRequest struct {
	Scope            Scope  `json:"scope"`
	CommandNamespace string `json:"commandNamespace"`
	CommandID        string `json:"commandId"`
}

// AcknowledgeReceiptResult reports the receipt after the acknowledgement. Acknowledged is true when
// this call recorded it; AlreadyAcknowledged when an earlier call had (idempotent replay).
type AcknowledgeReceiptResult struct {
	Receipt             CommandReceipt `json:"receipt"`
	Acknowledged        bool           `json:"acknowledged"`
	AlreadyAcknowledged bool           `json:"alreadyAcknowledged,omitempty"`
}
