package host

import (
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestLegacyReconciliationReceiptProjectionKeepsUncertainty(t *testing.T) {
	original := hostapi.NewError(hostapi.CodeOutcomeUnknown, "").WithDetails(hostapi.CommandReceipt{
		CommandNamespace: "ns", CommandID: "delete", Phase: hostapi.PhaseSettled,
		Durability: hostapi.ReceiptDurabilityDurable, DispositionRef: "cleanup_pending",
		Outcome: hostapi.OutcomeSucceeded, SessionEpoch: "7",
	})
	for _, tc := range []struct {
		minor       int
		wantEpoch   string
		wantOutcome hostapi.Outcome
		wantDurable string
	}{
		{0, "", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{1, "7", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{2, "7", hostapi.OutcomeUnknown, hostapi.ReceiptDurabilityProcess},
		{3, "7", hostapi.OutcomeSucceeded, hostapi.ReceiptDurabilityDurable},
	} {
		projected, ok := hostapi.AsError(ProjectError(tc.minor, original))
		if !ok || projected.Code != original.Code || projected.Retry != original.Retry {
			t.Fatalf("1.%d error = %+v", tc.minor, projected)
		}
		var receipt hostapi.CommandReceipt
		if err := json.Unmarshal(projected.Details, &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.CommandID != "delete" || receipt.DispositionRef != "cleanup_pending" ||
			receipt.Outcome != tc.wantOutcome || receipt.SessionEpoch != tc.wantEpoch || receipt.Durability != tc.wantDurable {
			t.Errorf("1.%d reconciliation receipt = %+v", tc.minor, receipt)
		}
	}
}
