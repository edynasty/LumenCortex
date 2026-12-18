package session

import (
	"context"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestP3CR2RetiredH1RetentionThroughAbandon(t *testing.T) {
	for _, acknowledged := range []bool{false, true} {
		t.Run(fmt.Sprintf("acknowledged=%t", acknowledged), func(t *testing.T) {
			ctx := context.Background()
			s, c := recoveryTree(t, config.Budget{}, nil)
			c = exhaustFaults(t, s, c)
			n, err := s.EnsureActiveHostNamespace(ctx, "h1-owner", "h1-workspace")
			if err != nil {
				t.Fatal(err)
			}
			h := HostCommandReceipt{Namespace: n.Namespace, CommandID: "h1", PrincipalID: n.PrincipalID, WorkspaceID: n.WorkspaceID, Method: "recovery.child.authorize", IntentDigest: reconcileDigest, SessionID: c.ChildID, RunID: c.RunID, RunEpoch: c.Epoch}
			c.CommandID = NativeCommandID(h, s.DBIncarnation())
			h.ResultJSON = fmt.Sprintf(`{"Native":%q}`, c.CommandID)
			if _, created, err := s.ReserveHostReceipt(ctx, h); err != nil || !created {
				t.Fatalf("reserve H1: %t %v", created, err)
			}
			if got, err := s.GetHostReceipt(ctx, h.Namespace, h.CommandID, h.PrincipalID, h.WorkspaceID); err != nil || got.Phase != HostReceiptReserved || got.ResultJSON != h.ResultJSON {
				t.Fatalf("binding was not durable in reservation: %+v %v", got, err)
			}
			if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); err != nil {
				t.Fatal(err)
			}
			h.Phase, h.Outcome = HostReceiptSettled, "succeeded"
			if acknowledged {
				h.Outcome, h.Disposition = "outcome_unknown", HostDispositionOutcomeUnknown
			}
			if err := s.CommitHostReceipt(ctx, h); err != nil {
				t.Fatal(err)
			}
			if acknowledged {
				out, err := s.AcknowledgeHostReceiptOutcomeUnknown(ctx, h.Namespace, h.CommandID, h.PrincipalID, h.WorkspaceID)
				if err != nil || !out.Acknowledged {
					t.Fatalf("acknowledge H1: %+v %v", out, err)
				}
				h.Phase = HostReceiptTombstone
			}
			ordinary := h
			ordinary.CommandID, ordinary.Method, ordinary.ResultJSON = "ordinary", "session.create", `{"ordinary":true}`
			ordinary.Phase, ordinary.Outcome, ordinary.Disposition = HostReceiptSettled, "succeeded", HostDispositionNone
			if err := s.CommitHostReceipt(ctx, ordinary); err != nil {
				t.Fatal(err)
			}
			if _, err := s.RotateHostNamespace(ctx, n.PrincipalID, n.WorkspaceID); err != nil {
				t.Fatal(err)
			}
			if n, err := s.CompactRetiredHostReceipts(ctx, 0); err != nil || n != 1 {
				t.Fatalf("must compact only ordinary history: %d %v", n, err)
			}
			if got, err := s.GetHostReceipt(ctx, h.Namespace, ordinary.CommandID, h.PrincipalID, h.WorkspaceID); err != nil || got.Phase != HostReceiptTombstone || got.ResultJSON != "" {
				t.Fatalf("ordinary history not compacted: %+v %v", got, err)
			}
			policy := DefaultHostReceiptRetentionPolicy()
			policy.MaxRetiredReceipts = 0
			s.SetHostReceiptRetentionPolicy(policy)
			if _, err := s.MaintainHostReceipts(ctx); err != nil {
				t.Fatal(err)
			}
			if got, err := s.GetHostReceipt(ctx, h.Namespace, h.CommandID, h.PrincipalID, h.WorkspaceID); err != nil || got.Phase != h.Phase || got.ResultJSON != h.ResultJSON {
				t.Fatalf("live H1 proof not retained: %+v %v", got, err)
			}
			if state, err := s.NativeChildGrant(ctx, c, true); err != nil || state != "recorded" {
				t.Fatalf("unconsumed H1: %s %v", state, err)
			}
			abort := c
			abort.CommandID, abort.Action = "abandon", ChildAbandon
			if err := s.AbandonChild(WithHostRecovery(ctx, abort), abort); err != nil {
				t.Fatal(err)
			}
			if !acknowledged {
				if n, err := s.CompactRetiredHostReceipts(ctx, 0); err != nil || n != 1 {
					t.Fatalf("abandoned H1 must be compactable: %d %v", n, err)
				}
			}
			if _, err := s.MaintainHostReceipts(ctx); err != nil {
				t.Fatal(err)
			}
			if got := retryInt(t, s, `SELECT count(*) FROM host_command_receipts WHERE namespace=? AND command_id=?`, h.Namespace, h.CommandID); got != 0 {
				t.Fatalf("closed child pinned H1: %d", got)
			}
		})
	}
}
