package hostclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestP3CR2RecoverDispatchUsesDaemonActionGrant(t *testing.T) {
	ref := hostapi.RecoveryCommandRef{CommandNamespace: "namespace", CommandID: "command"}
	for action, cap := range map[string]string{"resume": hostapi.CapExecutionIntent, "restart": hostapi.CapExecutionIntent, "re-explore": hostapi.CapExecutionIntent, "abandon": hostapi.CapStopRun} {
		t.Run(action, func(t *testing.T) {
			tr := &p3cSDKTransport{result: json.RawMessage(`{"result":{}}`), receipt: &hostapi.CommandReceipt{
				CommandNamespace: ref.CommandNamespace, CommandID: ref.CommandID, Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded,
			}}
			c := p3cSDKClient(tr, "1.5", hostapi.TransportEmbedded)
			if _, _, err := c.RecoveryChildRecover(context.Background(), ref, hostapi.RecoveryChildRecoverRequest{Action: action}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Fatalf("Embedded transport must refuse before action capability evaluation: %v", err)
			}
			c = p3cSDKClient(tr, "1.5", hostapi.TransportDaemon, cap, hostapi.CapRecoveryChild, hostapi.CapRecoveryChildRecover, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
			if _, _, err := c.RecoveryChildRecover(context.Background(), ref, hostapi.RecoveryChildRecoverRequest{Action: "not-an-action"}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Fatalf("invalid action dispatched or checked as a capability: %v", err)
			}
			if _, receipt, err := c.RecoveryChildRecover(context.Background(), ref, hostapi.RecoveryChildRecoverRequest{Action: action}); err != nil || receipt != tr.receipt || len(tr.calls) != 1 || tr.calls[0] != hostapi.MethodRecoveryChildRecover {
				t.Fatalf("action not dispatched exactly once through its Daemon grant: receipt=%+v err=%v calls=%v", receipt, err, tr.calls)
			}
		})
	}
}
