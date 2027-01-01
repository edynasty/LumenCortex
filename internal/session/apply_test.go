package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestApplyResolutionRetiredFullExactIdentity(t *testing.T) {
	ctx := t.Context()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ns, err := s.EnsureActiveHostNamespace(ctx, "alice", "repo")
	if err != nil {
		t.Fatal(err)
	}
	r := HostCommandReceipt{Namespace: ns.Namespace, CommandID: "apply", PrincipalID: "alice", WorkspaceID: "repo", Method: "worktrees.verifyAndApply", IntentDigest: "original", ResultJSON: `{"required":["git.write"],"checkoutDigest":"stable"}`}
	if _, created, err := s.ReserveHostReceipt(ctx, r); err != nil || !created {
		t.Fatal(created, err)
	}
	a := ApplyReceipt{Receipt: r, Checkout: "checkout-a", State: "issuing", Proof: `{"deliveryOid":"` + strings.Repeat("1", 40) + `"}`}
	if err := s.IssueApply(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReconcileOrphanedHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	stale := a
	stale.Proof = `{}`
	if _, err := s.FinishApply(ctx, stale, "applied"); !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("wrong proof settled issuing: %v", err)
	}
	v, err := s.FinishApply(ctx, a, "partial")
	if err != nil || v.State != "partial" || v.ProofDigest == "" {
		t.Fatal(v, err)
	}
	if _, err := s.FinishApply(ctx, a, "applied"); !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("stale issuer rewrote partial: %v", err)
	}
	if _, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, ns.Namespace, r.CommandID, "alice", "repo"); !errors.Is(err, ErrHostReceiptNotAcknowledgeable) {
		t.Fatalf("generic ack: %v", err)
	}
	p := DefaultHostReceiptRetentionPolicy()
	p.MaxUnresolvedPerPrincipal, p.MaxUnresolvedTotal, p.MaxTotalReceipts, p.MaxRetiredReceipts = 1, 1, 1, 0
	s.SetHostReceiptRetentionPolicy(p)
	fresh, err := s.RotateHostNamespace(ctx, "alice", "repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompactRetiredHostReceipts(ctx, 0); err != nil {
		t.Fatal(err)
	}
	cmd := r
	cmd.Namespace, cmd.CommandID, cmd.Method, cmd.IntentDigest = fresh.Namespace, "resolve", "worktrees.resolveApply", "intent"
	if _, _, err := s.ReserveHostReceipt(ctx, cmd); !errors.Is(err, ErrHostUnresolvedCapacityExceeded) {
		t.Fatalf("not at unresolved capacity: %v", err)
	}
	q := ApplyResolution{Namespace: r.Namespace, CommandID: r.CommandID, ExpectedState: "partial", ProofDigest: v.ProofDigest}
	for _, change := range []func(*HostCommandReceipt, *ApplyResolution){
		func(c *HostCommandReceipt, _ *ApplyResolution) { c.PrincipalID = "mallory" },
		func(c *HostCommandReceipt, _ *ApplyResolution) { c.WorkspaceID = "other" },
		func(c *HostCommandReceipt, _ *ApplyResolution) { c.CommandID = r.CommandID },
		func(_ *HostCommandReceipt, q *ApplyResolution) { q.Namespace = fresh.Namespace },
		func(_ *HostCommandReceipt, q *ApplyResolution) { q.CommandID = "other" },
		func(_ *HostCommandReceipt, q *ApplyResolution) { q.ExpectedState = "outcome_unknown" },
		func(_ *HostCommandReceipt, q *ApplyResolution) { q.ProofDigest = "different" },
	} {
		c, target := cmd, q
		change(&c, &target)
		if _, err := s.ResolveApply(ctx, c, target, a.Checkout); err == nil {
			t.Fatalf("invalid resolution succeeded: %+v %+v", c, target)
		}
	}
	if _, err := s.ResolveApply(ctx, cmd, q, "different"); err == nil {
		t.Fatal("accepted a different checkout")
	}
	before, err := s.HostReceiptContinuitySeq(ctx, cmd.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := s.ResolveApply(ctx, cmd, q, a.Checkout)
		if err != nil || got.State != "resolved" || got.DeliveryOID != v.DeliveryOID {
			t.Fatal(got, err)
		}
	}
	if after, err := s.HostReceiptContinuitySeq(ctx, cmd.Namespace); err != nil || after != before+1 {
		t.Fatal("inline resolution lost continuity or replay advanced it", before, after, err)
	}
	cmd.IntentDigest = "changed"
	if _, err := s.ResolveApply(ctx, cmd, q, a.Checkout); !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("id reused for different intent: %v", err)
	}
	if _, _, err := s.ReserveHostReceipt(ctx, cmd); !errors.Is(err, ErrHostReceiptConflict) {
		t.Fatalf("generic reserve ignored dedicated receipt: %v", err)
	}
	assertApplyOriginal(t, ctx, s, r, v)
}

func assertApplyOriginal(t *testing.T, ctx context.Context, s *Store, r HostCommandReceipt, v ApplyResult) {
	t.Helper()
	orig, err := s.GetHostReceipt(ctx, r.Namespace, r.CommandID, r.PrincipalID, r.WorkspaceID)
	var saved struct{ Reply ApplyResult }
	if err != nil || orig.Disposition != "" || orig.Outcome != "outcome_unknown" || json.Unmarshal([]byte(orig.ResultJSON), &saved) != nil || saved.Reply != v {
		t.Fatalf("original outcome lost after resolution: %+v %v", orig, err)
	}
	if n := retryInt(t, s, `SELECT count(*) FROM host_command_receipts`); n != 1 {
		t.Fatalf("resolution created another receipt: %d", n)
	}
}
