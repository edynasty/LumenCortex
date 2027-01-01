package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestApplyDedicatedHostResolution(t *testing.T) {
	ctx := t.Context()
	f := newP4Fixture(t, true)
	store := v17CTaskStore(t, f)
	call := func(id string, request any, gate *GrantGate) (json.RawMessage, error) {
		cc := f.cc(id)
		cc.HostAPIMinor, cc.Gate = 22, gate
		return f.facade.Call(ctx, cc, hostapi.MethodWorktreesResolveApply, p4MustJSON(t, request))
	}
	h := &callEnv{WorkspaceFacade: f.facade, cc: f.cc("apply")}
	binding, err := h.p4Checkout(ctx, f.scope())
	if err != nil {
		t.Fatal(err)
	}
	caps := hostapi.V17RequiredCapabilities(hostapi.MethodWorktreesVerifyAndApply, false, "")
	slices.Sort(caps)
	seal, err := (&p4Call{scope: f.scope(), required: caps, checkoutDigest: binding}).p4Seal(nil)
	if err != nil {
		t.Fatal(err)
	}
	request := hostapi.WorktreesVerifyApplyRequest{Scope: f.scope(), AttachmentID: f.attachment, GoalID: "goal", TargetBranch: "refs/heads/main", ExpectedHead: strings.Repeat("2", 40), DeliveryOID: strings.Repeat("1", 40)}
	verify := func(id string) (json.RawMessage, error) {
		cc := f.cc(id)
		cc.HostAPIMinor = 22
		return f.facade.Call(ctx, cc, hostapi.MethodWorktreesVerifyAndApply, p4MustJSON(t, request))
	}
	digest := h.cc.SensitiveDigest(hostapi.MethodWorktreesVerifyAndApply, canonicalIntentPreimage(hostapi.MethodWorktreesVerifyAndApply, p4MustJSON(t, request), caps))
	r := session.HostCommandReceipt{Namespace: f.ns, PrincipalID: h.cc.ClientID, WorkspaceID: f.scope().WorkspaceID, CommandID: "apply", Method: hostapi.MethodWorktreesVerifyAndApply, IntentDigest: digest, ResultJSON: seal}
	if _, created, err := h.reserveWithContinuity(ctx, h.cc, r); err != nil || !created {
		t.Fatal(created, err)
	}
	a := session.ApplyReceipt{Receipt: r, Checkout: repository.CheckoutRootIdentity(f.ws), State: "issuing", Proof: `{"deliveryOid":"` + strings.Repeat("1", 40) + `"}`}
	if err := store.IssueApply(ctx, a); err != nil {
		t.Fatal(err)
	}
	v, err := store.FinishApply(ctx, a, "partial")
	if err != nil {
		t.Fatal(err)
	}
	p := session.DefaultHostReceiptRetentionPolicy()
	p.MaxUnresolvedTotal, p.MaxTotalReceipts = 1, 1
	f.engine.SetHostReceiptRetentionPolicy(p)
	request.AttachmentID, f.attachment = "reattached", "reattached"
	out, err := verify("apply")
	var replay hostapi.WorktreesVerifyApplyView
	if err != nil || json.Unmarshal(out, &replay) != nil || replay.State != "partial" || replay.ProofDigest != v.ProofDigest {
		t.Fatalf("lost partial reply after reconnect: %s %v", out, err)
	}
	lookup := f.cc("")
	lookup.HostAPIMinor = 22
	encoded, err := f.facade.Call(ctx, lookup, hostapi.MethodCommandReceipt, p4MustJSON(t, hostapi.ReceiptRequest{Scope: f.scope(), CommandNamespace: r.Namespace, CommandID: r.CommandID}))
	var receipt hostapi.CommandReceipt
	if err != nil || json.Unmarshal(encoded, &receipt) != nil || receipt.DispositionRef != hostapi.MethodWorktreesResolveApply+":partial:"+v.ProofDigest || receipt.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("owner receipt lookup: %s %v", encoded, err)
	}
	if _, err := verify("another"); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded {
		t.Fatalf("new verify bypassed admission: %v", err)
	} else {
		he, _ := hostapi.AsError(err)
		var details map[string]string
		if json.Unmarshal(he.Details, &details) != nil || details["capacity"] != "unresolved" || details["namespace"] != f.ns || details["commandId"] != r.CommandID || details["expectedState"] != "partial" || details["proofDigest"] != v.ProofDigest {
			t.Fatalf("owner cannot locate obligation: %s", he.Details)
		}
	}
	fenced := f.cc("")
	fenced.HostAPIMinor = 22
	// Simulate a restored workspace behind the external committed sequence.
	originalFloor := f.continuity.ns[f.ns].committed
	f.continuity.ns[f.ns].committed++
	if raw, err := f.facade.Call(ctx, fenced, hostapi.MethodWorktreesPendingApply, p4MustJSON(t, hostapi.WorktreesPendingApplyRequest{Scope: f.scope(), AttachmentID: f.attachment})); err == nil || strings.Contains(string(raw), v.ProofDigest) {
		t.Fatal("leaked fenced history", string(raw), err)
	}
	f.continuity.ns[f.ns].committed = originalFloor
	q := hostapi.ApplyResolution{Scope: f.scope(), AttachmentID: f.attachment, Namespace: f.ns, CommandID: "apply", ExpectedState: v.State, ProofDigest: v.ProofDigest}
	if _, err := call("resolve", q, NewGrantGate([]string{hostapi.CapWorktreesManage}, nil)); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("resolution without Git write: %v", err)
	}
	for range 2 {
		out, err := call("resolve", q, f.gate)
		var result hostapi.WorktreesVerifyApplyView
		if err != nil || json.Unmarshal(out, &result) != nil || result.State != "resolved" || result.ProofDigest != v.ProofDigest {
			t.Fatalf("resolution: %s %v", out, err)
		}
	}
	if n := f.continuity.ns[f.ns]; n.committed != originalFloor+1 || n.pending != 0 {
		t.Fatal("incorrect resolution floor", n.committed, n.pending)
	}
	out, err = verify("apply")
	if err != nil || json.Unmarshal(out, &replay) != nil || replay.State != "partial" || replay.ProofDigest != v.ProofDigest {
		t.Fatalf("resolution rewrote original result: %s %v", out, err)
	}
	q.CommandID = "different"
	if _, err := call("resolve", q, f.gate); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("changed original command ID was not bound: %v", err)
	}
}
