//go:build darwin || linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
)

func applyFixture(t *testing.T) (*candidateRun, session.HostCommandReceipt, ApplyTarget) {
	t.Helper()
	e, root := trustedProject(t, `{}`, false)
	r := &candidateRun{t: t, e: e}
	writeFile(t, filepath.Join(root, ".gitignore"), "new.txt\n")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	q := ApplyTarget{GoalID: "goal", TargetBranch: r.git("symbolic-ref", "HEAD"), ExpectedHead: r.git("rev-parse", "HEAD")}
	r.git("switch", "-qc", "incoming")
	writeFile(t, filepath.Join(root, "new.txt"), "added\n")
	writeFile(t, filepath.Join(root, "README.md"), "updated\n")
	r.git("add", "-f", "new.txt", "README.md")
	r.git("commit", "-qm", "delivery")
	q.DeliveryOID = r.git("rev-parse", "HEAD")
	r.git("switch", "-q", strings.TrimPrefix(q.TargetBranch, "refs/heads/"))
	ns, err := e.EnsureActiveHostNamespace(t.Context(), "owner", WorkspaceIDForCanonical(root))
	if err != nil {
		t.Fatal(err)
	}
	rec := session.HostCommandReceipt{Namespace: ns.Namespace, PrincipalID: ns.PrincipalID, WorkspaceID: ns.WorkspaceID, CommandID: "apply", Method: "worktrees.verifyAndApply", IntentDigest: "intent", ResultJSON: `{"required":["git.write"]}`}
	if _, created, err := e.ReserveHostReceipt(t.Context(), rec); err != nil || !created {
		t.Fatal(created, err)
	}
	return r, rec, q
}

func TestApplyCheckoutRefLockAndBranchRace(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{
		{"ref-lock", "partial"}, {"switch", "outcome_unknown"}, {"revoked", "unchanged"},
		{"lease-lost", "unchanged"}, {"ok", "applied"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			r, rec, q := applyFixture(t)
			ctx, root := t.Context(), r.e.workspace
			if tc.fault == "ref-lock" {
				writeFile(t, filepath.Join(root, ".git", q.TargetBranch+".lock"), "held")
			}
			guard := func(ctx context.Context) (func(), error) {
				if _, err := r.e.AcquireWriteLease(ctx, WriteLeaseRequest{Path: "README.md", Holder: "other"}); err == nil {
					t.Fatal("checkout write was not leased")
				}
				saved, err := r.e.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID)
				if err != nil {
					t.Fatal(err)
				}
				if saved.Phase == session.HostReceiptAdmitted {
					switch tc.fault {
					case "switch":
						r.git("switch", "-qc", "other")
					case "revoked":
						return nil, errors.New("revoked")
					case "lease-lost":
						leases, err := r.e.WriteLeases(ctx)
						if err != nil || len(leases) != 1 {
							t.Fatal(leases, err)
						}
						if err := r.e.ReleaseWriteLease(ctx, WriteLeaseRequest{Path: ".", Holder: leases[0].Holder}); err != nil {
							t.Fatal(err)
						}
					}
				}
				return func() {}, nil
			}
			events, unsubscribe := r.e.events.subscribeSession(2, "attached")
			defer unsubscribe()
			v, err := r.e.applyCheckout(ctx, rec, q, guard)
			if tc.want == "partial" {
				select {
				case e := <-events:
					if e.Type != "worktree.reconciliation_required" || strings.Contains(string(e.Data), rec.CommandID) || strings.Contains(string(e.Data), v.ProofDigest) {
						t.Fatal(e.Type, string(e.Data))
					}
				default:
					t.Fatal("no workspace invalidation")
				}
			}
			if err != nil || v.State != tc.want || v.DeliveryOID != q.DeliveryOID || v.ProofDigest == "" {
				t.Fatalf("apply: %+v %v", v, err)
			}
			got, err := r.e.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID)
			if err != nil || got.Phase != session.HostReceiptSettled || !strings.Contains(got.ResultJSON, v.ProofDigest) {
				t.Fatal(got, err)
			}
			if tc.want == "partial" || tc.want == "outcome_unknown" {
				if got.Disposition != "outcome_unknown" || r.git("rev-parse", "HEAD") != q.ExpectedHead {
					t.Fatal(got)
				}
				if _, err := r.e.applyCheckout(ctx, rec, q, guard); err == nil {
					t.Fatal("reissued unresolved checkout")
				}
			}
			if tc.want == "partial" || tc.want == "applied" {
				if data, err := os.ReadFile(filepath.Join(root, "new.txt")); err != nil || string(data) != "added\n" || r.git("write-tree") != r.git("rev-parse", q.DeliveryOID+"^{tree}") {
					t.Fatalf("postimage lost: %s %v", data, err)
				}
			} else if r.git("rev-parse", "HEAD") != q.ExpectedHead || r.git("status", "--porcelain") != "" {
				t.Fatal("modified the wrong checkout")
			}
		})
	}
}

func TestApplyRestartAfterGitBeforeSettlement(t *testing.T) {
	r, rec, q := applyFixture(t)
	ctx, root := t.Context(), r.e.workspace
	proof, err := prepareApply(ctx, root, q)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	a := session.ApplyReceipt{Receipt: rec, Checkout: proof.Checkout, State: "issuing", Proof: string(raw)}
	if err := r.e.store.IssueApply(ctx, a); err != nil {
		t.Fatal(err)
	}
	r.git("merge", "--ff-only", "--no-overwrite-ignore", q.DeliveryOID)
	if err := r.e.Close(); err != nil {
		t.Fatal(err)
	}
	e, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	got, err := e.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID)
	if err != nil || got.Phase != "settled" || got.Disposition != "" || got.Outcome != "succeeded" || !strings.Contains(got.ResultJSON, `"state":"applied"`) || r.git("rev-parse", "HEAD") != q.DeliveryOID {
		t.Fatalf("complete postimage was not recovered: %+v %v", got, err)
	}
}

func TestApplyIgnoredAndRestartWithoutRun(t *testing.T) {
	r, rec, q := applyFixture(t)
	ctx, root := t.Context(), r.e.workspace
	ignored := filepath.Join(root, "new.txt")
	writeFile(t, ignored, "local\n")
	if _, err := prepareApply(ctx, root, q); err == nil {
		t.Fatal("ignored collision was not refused")
	}
	if data, err := os.ReadFile(ignored); err != nil || string(data) != "local\n" {
		t.Fatal("ignored file overwritten")
	}
	if err := os.Remove(ignored); err != nil {
		t.Fatal(err)
	}
	proof, err := prepareApply(ctx, root, q)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(proof)
	if err != nil || strings.Contains(string(raw), root) || strings.Contains(string(raw), "new.txt") || proof.PreIndexTree != r.git("write-tree") || proof.PreDiskDigest == "" {
		t.Fatal(string(raw), err)
	}
	a := session.ApplyReceipt{Receipt: rec, Checkout: repository.CheckoutRootIdentity(root), State: "issuing", Proof: string(raw)}
	if err := r.e.store.IssueApply(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := r.e.Close(); err != nil {
		t.Fatal(err)
	}
	e, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	got, err := e.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID)
	if err != nil || got.Phase != "settled" || got.Disposition != "outcome_unknown" || !strings.Contains(got.ResultJSON, `"state":"outcome_unknown"`) || r.git("rev-parse", "HEAD") != q.ExpectedHead {
		t.Fatalf("ambiguous issuing was retried or released: %+v %v", got, err)
	}
}
