package hostclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// TestP4WP3SDK proves the WP3 typed wrappers refuse before any packet on wrong transport, wrong
// version, missing conjunction capabilities or malformed explicit identity, and that the EvalConfig
// global form needs only eval.read + daemon.detach.
func TestP4WP3SDK(t *testing.T) {
	ctx := context.Background()
	good := hostapi.IPCCommandMeta{CommandNamespace: "n1", CommandID: "i1"}

	// Embedded transport and pre-1.6 handshakes refuse before any packet.
	for _, c := range []*Client{
		p3cSDKClient(&p3cSDKTransport{result: json.RawMessage(`{}`)}, "1.6", hostapi.TransportEmbedded, hostapi.SupportedCapabilities()...),
		p3cSDKClient(&p3cSDKTransport{result: json.RawMessage(`{}`)}, "1.5", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...),
	} {
		tr := c.t.(*p3cSDKTransport)
		if _, err := c.NotebooksList(ctx, hostapi.NotebooksListRequest{}); err == nil || len(tr.calls) != 0 {
			t.Errorf("list dispatched on incompatible transport/version: %v", err)
		}
		if _, _, err := c.NotebooksRun(ctx, good, hostapi.NotebooksRunRequest{}); err == nil || len(tr.calls) != 0 {
			t.Errorf("run dispatched on incompatible transport/version: %v", err)
		}
	}

	// notebooks.run requires the full execute conjunction incl. eval.execute and receipts.
	tr := &p3cSDKTransport{result: json.RawMessage(`{}`)}
	c := p3cSDKClient(tr, "1.6", hostapi.TransportDaemon,
		hostapi.CapNotebooksExecute, hostapi.CapNotebooksRead, hostapi.CapWorkspace, hostapi.CapDaemonDetach,
		hostapi.CapSessionsRead, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead)
	if _, _, err := c.NotebooksRun(ctx, good, hostapi.NotebooksRunRequest{}); err == nil || len(tr.calls) != 0 {
		t.Errorf("run dispatched without eval.execute: %v", err)
	}
	c2 := p3cSDKClient(tr, "1.6", hostapi.TransportDaemon,
		hostapi.CapNotebooksExecute, hostapi.CapNotebooksRead, hostapi.CapEvalExecute, hostapi.CapWorkspace,
		hostapi.CapDaemonDetach, hostapi.CapSessionsRead, hostapi.CapExecutionRead)
	if _, _, err := c2.NotebooksRun(ctx, good, hostapi.NotebooksRunRequest{}); err == nil || len(tr.calls) != 0 {
		t.Errorf("run dispatched without durable receipts: %v", err)
	}

	// Malformed explicit identities refuse before any packet.
	c3 := p3cSDKClient(tr, "1.6", hostapi.TransportDaemon, hostapi.SupportedCapabilities()...)
	for _, bad := range []string{"", " id", "id ", "id\x00", strings.Repeat("a", 129)} {
		for _, ref := range []hostapi.IPCCommandMeta{{CommandNamespace: bad, CommandID: "i"}, {CommandNamespace: "n", CommandID: bad}} {
			if _, _, err := c3.EvalKernelExecute(ctx, ref, hostapi.EvalKernelExecuteRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
				t.Errorf("execute accepted malformed identity: %v, %v", err, tr.calls)
				tr.calls = nil
			}
		}
	}

	// A query carrying a command reference refuses before any packet.
	ctxq := WithCommand(ctx, good)
	if _, err := c3.EvalKernelsList(ctxq, hostapi.EvalKernelsListRequest{}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || len(tr.calls) != 0 {
		t.Errorf("query accepted command ref: %v, %v", err, tr.calls)
	}

	// A future state must be readable without calling it a successful execution.
	// The SDK must not automatically resend the command to resolve ambiguity.
	tr.result = json.RawMessage(`{"status":"future_state","futureField":true}`)
	tr.receipt = &hostapi.CommandReceipt{CommandNamespace: good.CommandNamespace, CommandID: good.CommandID,
		Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: "future"}
	execute := hostapi.EvalKernelExecuteRequest{Scope: hostapi.Scope{WorkspaceID: "w", SessionID: "s"}, AttachmentID: "att", KernelID: "k", ExpectedGeneration: "2", Code: "1"}
	if _, rec, err := c3.EvalKernelExecute(ctx, good, execute); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || rec == nil || rec.CommandID != good.CommandID || len(tr.calls) != 1 {
		t.Fatalf("indeterminate receipt: %v, calls=%v", err, tr.calls)
	}
	tr.receipt.Outcome = hostapi.OutcomeSucceeded
	view, _, err := c3.EvalKernelExecute(ctx, good, execute)
	if err != nil || view.Status != "future_state" || len(tr.calls) != 2 || !strings.Contains(string(tr.raw), `"expectedGeneration":"2"`) {
		t.Fatalf("lost state or execution constraint: %v, calls=%v", err, tr.calls)
	}
	// EvalConfig global form works with only eval.read + daemon.detach.
	tr4 := &p3cSDKTransport{result: json.RawMessage(`{}`)}
	c4 := p3cSDKClient(tr4, "1.6", hostapi.TransportDaemon, hostapi.CapEvalRead, hostapi.CapDaemonDetach)
	if _, err := c4.EvalConfig(ctx, hostapi.EvalConfigRequest{}); err != nil || len(tr4.calls) != 1 || tr4.calls[0] != hostapi.MethodEvalConfig {
		t.Errorf("global eval.config: %v calls=%v", err, tr4.calls)
	}
}
