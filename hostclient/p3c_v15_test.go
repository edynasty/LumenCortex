package hostclient

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

type p3cSDKTransport struct {
	calls       []string
	commandMeta hostapi.IPCCommandMeta
	raw         json.RawMessage
	receipt     *hostapi.CommandReceipt
	result      json.RawMessage
	err         error
}

func (t *p3cSDKTransport) Call(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	t.calls = append(t.calls, method)
	t.raw = raw
	return t.result, t.err
}

func (t *p3cSDKTransport) CallWithReceipt(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	t.calls = append(t.calls, method)
	t.raw = raw
	t.commandMeta, _ = ctx.Value(commandMetaKey{}).(hostapi.IPCCommandMeta)
	return t.result, t.receipt, t.err
}

func (t *p3cSDKTransport) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("recovery/query never starts a stream")
}

func p3cSDKClient(tr *p3cSDKTransport, version, transport string, grants ...string) *Client {
	c := &Client{t: tr, handshake: hostapi.HandshakeResponse{HostAPI: version, Transport: transport}}
	for _, name := range grants {
		c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{
			Name: name, Supported: true, Available: true, Permitted: true,
		})
	}
	return c
}

func TestP3CSDKNegotiationAndExperience(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage("{}")}
	c := p3cSDKClient(tr, "1.4", hostapi.TransportEmbedded, hostapi.CapSessionContextGraph, hostapi.CapSessionsRead)
	req := hostapi.ContextGraphRequest{Scope: hostapi.Scope{WorkspaceID: "w", SessionID: "s"}}
	if _, err := c.SessionContextGraph(ctx, req); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
		t.Fatalf("old protocol must not dispatch: %v, calls=%v", err, tr.calls)
	}
	c.handshake.HostAPI = "1.5"
	c.handshake.Capabilities = append(c.handshake.Capabilities, hostapi.CapabilityStatus{
		Name: hostapi.CapSessionContextExperience, Supported: true, Available: true, Permitted: false,
	})
	req.IncludeExperience = true
	if _, err := c.SessionContextGraph(ctx, req); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(tr.calls) != 0 {
		t.Fatalf("explicit XP request needs XP grant: %v, calls=%v", err, tr.calls)
	}
	req.IncludeExperience = false
	if _, err := c.SessionContextGraph(ctx, req); err != nil || len(tr.calls) != 1 || tr.calls[0] != hostapi.MethodSessionContextGraph {
		t.Fatalf("base read does not depend on XP grant: %v, calls=%v", err, tr.calls)
	}
}

func TestP3CSDKExplicitCommandIdentityAndReceipts(t *testing.T) {
	ctx := context.Background()
	tr := &p3cSDKTransport{result: json.RawMessage("{}")}
	c := p3cSDKClient(tr, "1.5", hostapi.TransportEmbedded, hostapi.CapRecoveryChild,
		hostapi.CapRecoveryChildReconcile, hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead,
		hostapi.CapSubagentsRead, hostapi.CapExecutionRead, hostapi.CapReceiptsDurable)
	ref := hostapi.RecoveryCommandRef{CommandNamespace: "issued-namespace", CommandID: "requested-id"}
	req := hostapi.RecoveryChildReconcileRequest{
		Scope: hostapi.Scope{WorkspaceID: "w", SessionID: "child"}, ParentID: "p", RunID: "run", RunEpoch: "9007199254740993",
	}
	if _, _, err := c.RecoveryChildReconcile(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(tr.calls) != 0 {
		t.Fatalf("embedded must not dispatch: %v, calls=%v", err, tr.calls)
	}
	c.handshake.Transport = hostapi.TransportDaemon
	if _, _, err := c.RecoveryChildReconcile(ctx, hostapi.RecoveryCommandRef{}, req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
		t.Fatalf("missing identity must not generate an ID: %v, calls=%v", err, tr.calls)
	}
	if _, _, err := c.RecoveryChildReconcile(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(tr.calls) != 1 {
		t.Fatalf("missing receipt must be unknown without replay: %v, calls=%v", err, tr.calls)
	}
	if tr.commandMeta.CommandNamespace != ref.CommandNamespace || tr.commandMeta.CommandID != ref.CommandID {
		t.Fatalf("different command envelope: %+v", tr.commandMeta)
	}
	var body map[string]any
	if err := json.Unmarshal(tr.raw, &body); err != nil || body["runEpoch"] != req.RunEpoch || body["commandId"] != nil {
		t.Fatalf("invalid normalized request or epoch representation: %v", tr.raw)
	}

	tr.receipt = &hostapi.CommandReceipt{
		CommandNamespace: ref.CommandNamespace, CommandID: "other",
		Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeSucceeded,
	}
	if _, _, err := c.RecoveryChildReconcile(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("mismatched receipt accepted: %v", err)
	}
	tr.receipt.CommandID = ref.CommandID
	tr.receipt.Outcome = hostapi.OutcomeUnknown
	if _, _, err := c.RecoveryChildReconcile(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("unsettled outcome accepted: %v", err)
	}
	tr.receipt.Outcome = hostapi.OutcomeSucceeded
	for _, disposition := range []string{"tombstone", "cleanup_pending", "outcome_unknown"} {
		t.Run(disposition, func(t *testing.T) {
			tr.receipt.DispositionRef = disposition
			before := len(tr.calls)
			if _, got, err := c.RecoveryChildReconcile(ctx, ref, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || got != tr.receipt || len(tr.calls) != before+1 {
				t.Fatalf("special receipt disposition not reconciled without retry: got=%+v err=%v calls=%v", got, err, tr.calls)
			}
		})
	}
	tr.receipt.DispositionRef = ""
	if _, got, err := c.RecoveryChildReconcile(ctx, ref, req); err != nil || got != tr.receipt || len(tr.calls) != 7 {
		t.Fatalf("authoritative matched receipt not returned or retried: %v, calls=%v", err, tr.calls)
	}
}
