//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type candidateWriter struct{ *goalProvider }

func (p candidateWriter) Complete(ctx context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	answer, err := p.goalProvider.Complete(ctx, r)
	if err != nil {
		return answer, err
	}
	var call protocol.ToolCall
	switch len(p.calls()) {
	case 1:
		call = protocol.ToolCall{ID: "write", Name: "write_file", Arguments: []byte(`{"path":"result.txt","content":"verified"}`)}
	case 2:
		call = protocol.ToolCall{ID: "feedback", Name: "run_pinned_checks", Arguments: []byte(`{}`)}
	default:
		return answer, nil
	}
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call}}, FinishReason: "tool_calls"}, nil
}

func candidateHome(t *testing.T, provider protocol.Provider) *dispatchFixture {
	t.Helper()
	d, base, cli := newTestDaemonWithConfig(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }
	})
	_, token, err := d.clients.Register(RegisterOptions{ClientID: "operator", PrincipalName: "operator", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}, IntentAuthority: &host.IntentAuthority{Policy: hostapi.PolicyWorkspace, Delegation: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	f := &botFixture{d: d, base: base, cli: cli, token: token}
	f.ns = botRPC[hostapi.HandshakeResponse](t, f, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "control", HostAPI: hostapi.APIVersion}, "").CommandNamespace
	botRPC[hostapi.BotView](t, f, hostapi.MethodBotCreate, hostapi.BotCreateRequest{BotID: "muse", DisplayName: "Muse"}, "create")
	b := f.enable(t)
	path := dispatchRepo(t, base)
	spec := session.GoalSpec{BotID: b.id, AuthorityRevision: b.authority.Revision, Mode: "continuous", Objective: "return report", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 6, Requests: 10, Tools: 3, ActiveMS: 600000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}}
	return prepareDispatchFixture(t, f, b, spec, path, "ready_only")
}

func advanceDelivery(t *testing.T, f *dispatchFixture, j dispatch.Job, git func(...string) string) string {
	t.Helper()
	ctx := t.Context()
	tmp := t.TempDir()
	spec := j.Order.Spec
	spec.Paths = []string{"sibling.txt"}
	git("worktree", "add", "--quiet", "--detach", tmp, spec.Candidate.BaseOID)
	baseline, err := repository.CaptureDispatchBaseline(ctx, tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(tmp, "sibling.txt"), []byte("independent"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := repository.MeasureDispatchWitness(ctx, baseline, spec)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixMilli()
	c, err := repository.SealCandidateTree(ctx, w, "sibling", stamp)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.PinCandidate(ctx, f.path, "sibling", c.CommitOID); err != nil {
		t.Fatal(err)
	}
	l, err := repository.AcquireDelivery(ctx, f.path, spec.GoalID, j.Order.Incarnation)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err = l.Synthesize(ctx, spec.Candidate.BaseOID, c.CommitOID, spec, stamp); err != nil {
		t.Fatal(err)
	}
	if err = l.Publish(ctx, spec.Candidate.BaseOID, c.CommitOID, func(start func() error) error { return start() }); err != nil {
		t.Fatal(err)
	}
	return c.CommitOID
}

func applyPublished(t *testing.T, f *dispatchFixture, engine *runtime.Engine, m dispatch.Merge, branch, base string, git func(...string) string) {
	t.Helper()
	ctx := t.Context()
	home := f.bot.engine.BotStore()
	if err := engine.CollectDeliveryRefs(ctx, home, m.ID, time.Millisecond); err == nil {
		t.Fatal("lost unapplied evidence")
	}
	// Only the isolated test checkout is made clean. Never repair an apply failure.
	if status := git("status", "--porcelain"); status != "" {
		t.Fatalf("pre-apply checkout: %q", status)
	}
	ns, err := engine.EnsureActiveHostNamespace(ctx, "operator", f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	rec := session.HostCommandReceipt{Namespace: ns.Namespace, PrincipalID: ns.PrincipalID, WorkspaceID: ns.WorkspaceID, CommandID: "apply_delivery", Method: hostapi.MethodWorktreesVerifyAndApply, IntentDigest: "intent", ResultJSON: `{"required":["git.write"]}`}
	if _, created, err := engine.ReserveHostReceipt(ctx, rec); err != nil || !created {
		t.Fatal(created, err)
	}
	q := runtime.ApplyTarget{GoalID: m.GoalID, ExpectedHead: base, TargetBranch: branch, DeliveryOID: m.CandidateOID}
	r, err := engine.VerifyAndApply(ctx, rec, q, func(context.Context) (func(), error) { return func() {}, nil })
	if err != nil || r.State != "applied" || git("rev-parse", "HEAD") != m.CandidateOID {
		t.Fatal(r, err)
	}
	if err = engine.CollectDeliveryRefs(ctx, home, m.ID, 24*time.Hour); err == nil {
		t.Fatal("ignored retention window")
	}
	if err = engine.CollectDeliveryRefs(ctx, home, m.ID, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if refs := git("for-each-ref", "--format=%(refname)", m.TargetRef, "refs/lcx/dispatch/"+m.DispatchID); refs != "" || git("rev-parse", branch) != m.CandidateOID {
		t.Fatalf("incorrect ref collection %q", refs)
	}
}

func reconcileCheckoutIPC(t *testing.T, f *dispatchFixture, engine *runtime.Engine, goal, base, branch, tip string, git func(...string) string) {
	t.Helper()
	ctx := t.Context()
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	att, err := f.d.workspaces.Open(ctx, client, f.path, false)
	if err != nil {
		t.Fatal(err)
	}
	q := hostapi.WorktreesVerifyApplyRequest{Scope: hostapi.Scope{WorkspaceID: f.workspace}, AttachmentID: att.AttachmentID, GoalID: goal, ExpectedHead: base, TargetBranch: branch, DeliveryOID: tip}
	if err = os.WriteFile(filepath.Join(f.path, ".git", branch+".lock"), []byte("held"), 0600); err != nil {
		t.Fatal(err)
	}
	apply := func() hostapi.WorktreesVerifyApplyView {
		return botRPC[hostapi.WorktreesVerifyApplyView](t, f.botFixture, hostapi.MethodWorktreesVerifyAndApply, q, "apply_solo")
	}
	v := apply()
	if v.State != "partial" || v.ProofDigest == "" || apply() != v || git("rev-parse", "HEAD") != base {
		t.Fatalf("repaired a partial checkout: %+v", v)
	}
	r := hostapi.ApplyResolution{Scope: q.Scope, AttachmentID: q.AttachmentID, Namespace: f.ns, CommandID: "apply_solo", ExpectedState: "partial", ProofDigest: v.ProofDigest}
	lookup := hostapi.WorktreesPendingApplyRequest{Scope: q.Scope, AttachmentID: att.AttachmentID}
	pending := botRPC[hostapi.WorktreesVerifyApplyView](t, f.botFixture, hostapi.MethodWorktreesPendingApply, lookup, "")
	if pending.Namespace != f.ns || pending.CommandID != "apply_solo" || pending.State != v.State || pending.ProofDigest != v.ProofDigest {
		t.Fatalf("lost pending evidence: %+v", pending)
	}
	before, err := engine.HostReceiptContinuitySeq(ctx, f.ns)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		res := botRPC[hostapi.WorktreesVerifyApplyView](t, f.botFixture, hostapi.MethodWorktreesResolveApply, r, "resolve_solo")
		if res.State != "resolved" {
			t.Fatalf("resolution: %+v", res)
		}
	}
	if _, he, _ := callDaemonRPC[hostapi.WorktreesVerifyApplyView](t, f.cli, f.token, hostapi.MethodWorktreesPendingApply, lookup, nil); he == nil || he.Code != hostapi.CodeNotFound {
		t.Fatalf("resolved duty still visible: %v", he)
	}
	if seq, err := engine.HostReceiptContinuitySeq(ctx, f.ns); err != nil || seq != before+1 || git("rev-parse", "HEAD") != base {
		t.Fatal("wrong resolution sequence or checkout", seq, before, err)
	}
}

func testIssuedPublicationRecovery(t *testing.T, f *dispatchFixture, j dispatch.Job, approval hostapi.DispatchMergeRequest, cas hostapi.OrderCASV2, mode string) {
	missingHistory := mode == "delivery_unknown"
	t.Helper()
	ctx := t.Context()
	s := f.bot.engine.BotStore()
	// Reserve the real job before the scheduler can see it, then interrupt at the
	// durable issuing boundary. Git is still at the old OID in both histories.
	issue := func() dispatch.Merge {
		f.bot.mu.Lock()
		defer f.bot.mu.Unlock()
		q, err := s.MergeCommand(ctx, dispatch.MergeCommand{Action: hostapi.MethodDispatchMerge, Actor: j.Order.Issuer, OperationID: "test_issued", IntentDigest: "hmac-" + config.Digest([]byte("duplicate")), AuthorityRevision: j.Order.AuthorityRevision, BotID: approval.BotID, GoalID: approval.GoalID, DispatchID: j.ID, SourceCommit: approval.SourceCommit, TargetRef: approval.TargetRef, ExpectedOldOID: approval.ExpectedOldOID, ExpectedRevision: approval.ExpectedRevision, VerifyMS: approval.VerifyMS, ExpiryMS: approval.ExpiryMS})
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.ClaimMerge(ctx, "interrupted", 60000)
		if err != nil || m.ID != q.ID {
			t.Fatal(m.ID, err)
		}
		if mode == "delivery_boundary" || mode == "delivery_spawn" {
			return m
		}
		m.Certificate, m.AcceptanceCertificate = j.Evidence.Certificate, j.Evidence.AcceptanceCertificate
		m.CandidateOID, m.CandidateTree = m.SourceCommit, m.SourceTree
		m.VerificationPolicy = j.Order.DeliveryPolicy
		if err = s.IssueMerge(ctx, m); err != nil {
			t.Fatal(err)
		}
		m, err = s.Merge(ctx, m.ID)
		if err != nil || m.State != "issuing" {
			t.Fatal(m.State, err)
		}
		return m
	}
	m := issue()
	if mode == "delivery_boundary" || mode == "delivery_spawn" {
		client, err := f.d.clients.Authenticate(f.token)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := f.d.workspaces.acquireReference(client, f.workspace, j.Order.Incarnation, "boundary")
		if err != nil {
			t.Fatal(err)
		}
		defer ref.release()
		e := ref.entry.engine
		guards := 0
		at, want := 2, "blocked"
		if mode == "delivery_spawn" {
			at, want = 3, "cancelled"
		}
		gate := func(step context.Context, commit func() error) error {
			guards++
			if guards == at {
				if at == 3 {
					if d, ok := step.Deadline(); !ok || d.UnixMilli() > m.DeadlineMS {
						t.Fatal("Git spawn may outlive approval")
					}
				}
				if _, err := e.RevokeApproval(step, runtime.RevokeApprovalRequest{Kind: runtime.RevokeChecks}); err != nil {
					return err
				}
			}
			return commit()
		}
		if err = e.VerifyAndPublishDeliveryRef(ctx, s, m, gate); err != nil {
			t.Fatal(err)
		}
		saved, err := s.Merge(ctx, m.ID)
		if err != nil || saved.State != want || saved.Reason != "proof_changed" || guards < at {
			t.Fatal("published under revoked verification", saved.State, saved.Reason, guards, err)
		}
		if now, err := e.DeliveryHead(ctx, m.GoalID, nil); err != nil || now != m.ExpectedOldOID {
			t.Fatal("wrote without proof", now, err)
		}
		return
	}
	revoke := botRPC[hostapi.OrderReceiptV2](t, f.botFixture, hostapi.MethodDispatchRevokeV2, cas, "stop_after_issue")
	if revoke.State != "revoked" {
		t.Fatal(revoke.State)
	}
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := f.d.workspaces.acquireReference(client, f.workspace, j.Order.Incarnation, "recover")
	if err != nil {
		t.Fatal(err)
	}
	defer ref.release()
	path := filepath.Join(f.path, ".git", "logs", m.TargetRef)
	log, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if missingHistory {
		if err = os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := ref.entry.engine.VerifyAndPublishDeliveryRef(ctx, s, m, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Merge(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if missingHistory {
		if got.State != "outcome_unknown" || got.EvidenceDigest == "" {
			t.Fatal("invented cancellation from equality", got.State)
		}
		if err = os.WriteFile(path, log, 0600); err != nil {
			t.Fatal(err)
		}
		if err = ref.entry.engine.CollectDeliveryRefs(ctx, s, m.ID, time.Millisecond); err == nil {
			t.Fatal("collected an unresolved operation")
		}
		if pinned, err := repository.CandidatePinned(ctx, f.path, j.ID, m.SourceCommit); !pinned || err != nil {
			t.Fatal("lost candidate pin", err)
		}
		r := hostapi.MergeResolution{BotID: approval.BotID, GoalID: m.GoalID, MergeID: m.ID, ExpectedFence: got.Fence, ActualOID: m.ExpectedOldOID, EvidenceDigest: got.EvidenceDigest}
		bad := r
		bad.EvidenceDigest = config.Digest([]byte("stale"))
		if _, he, _ := callDaemonRPC[hostapi.DispatchMergeView](t, f.cli, f.token, hostapi.MethodDispatchResolveMerge, bad, f.meta("wrong_observation")); he == nil {
			t.Fatal("accepted wrong evidence digest")
		}
		result := botRPC[hostapi.DispatchMergeView](t, f.botFixture, hostapi.MethodDispatchResolveMerge, r, "resolve_issued")
		if result.State != "cancelled" {
			t.Fatalf("manual reconciliation: %+v", result)
		}
	} else if got.State != "cancelled" {
		t.Fatalf("proven old tip remained %s", got.State)
	}
	if now, err := ref.entry.engine.DeliveryHead(ctx, m.GoalID, nil); err != nil || now != m.ExpectedOldOID {
		t.Fatalf("resolution wrote a ref: %s %v", now, err)
	}
}

func TestDispatchCandidateNative(t *testing.T) {
	for _, mode := range []string{"final_sha256", "report_keys", "checks", "baseline_red", "partial_acceptance", "revoke", "already_green", "guard_only", "progress", "unknown_baseline", "delivery", "delivery_rebase", "delivery_revoked", "delivery_unknown", "delivery_boundary", "delivery_spawn", "delivery_partial"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			delivery := strings.HasPrefix(mode, "delivery")
			p := &goalProvider{replies: []string{`{"result":"accepted"}`}}
			var provider protocol.Provider = p
			wantCalls := 1
			if mode == "checks" || mode == "progress" || delivery {
				provider = candidateWriter{p}
				wantCalls = 3
			}
			f := candidateHome(t, provider)
			git := func(args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(ctx, "git", args...)
				cmd.Dir = f.path
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatal(err, string(out))
				}
				return strings.TrimSpace(string(out))
			}
			branch := git("symbolic-ref", "HEAD")
			base := git("rev-parse", "HEAD")
			c := hostapi.Candidate{BaseOID: base, TargetBranch: branch, Mode: mode}
			final := ""
			var verify int64
			switch mode {
			case "final_sha256", "revoke":
				c.Mode = "final_sha256"
				final = config.Digest([]byte(p.replies[0]))
			case "report_keys":
				c.RequiredKeys = []string{"result"}
			default:
				c.Mode = "checks"
				verify = 60000
				red := config.Check{Kind: "test", Command: "exit 1"}
				switch mode {
				case "progress", "delivery", "delivery_rebase", "delivery_revoked", "delivery_unknown", "delivery_boundary", "delivery_spawn", "delivery_partial":
					red.Command = "test -s result.txt"
				case "unknown_baseline":
					red.Command = `if test "$(git rev-parse HEAD)" = ` + base + `; then sleep 8; fi`
					red.TimeoutSeconds = 1
				}
				settings, err := json.Marshal(map[string]map[string]config.Check{"checks": {"green": {Kind: "test", Command: "exit 0"}, "red": red}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.path, config.FileName), settings, 0600); err != nil {
					t.Fatal(err)
				}
				client, err := f.d.clients.Authenticate(f.token)
				if err != nil {
					t.Fatal(err)
				}
				o, err := f.bot.engine.BotStore().DispatchOrder(ctx, f.order.OrderID)
				if err != nil {
					t.Fatal(err)
				}
				ref, err := f.d.workspaces.acquireReference(client, f.workspace, o.Incarnation, "approval")
				if err != nil {
					t.Fatal(err)
				}
				defer ref.release()
				engine := ref.entry.engine
				state, err := engine.CheckApprovalState(ctx)
				if err != nil {
					t.Fatal(err)
				}
				state, err = engine.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: state.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "owner"})
				if err != nil {
					t.Fatal(err)
				}
				for _, check := range state.Checks {
					pin := hostapi.PinnedCheck{ID: check.Spec.ID, ApprovalEpoch: state.Epoch, SpecDigest: check.SpecDigest}
					c.AllowedChecks = append(c.AllowedChecks, pin)
					if check.Spec.ID == "green" || mode == "baseline_red" {
						c.GuardChecks = append(c.GuardChecks, pin)
					}
					business := "green"
					if mode == "progress" || delivery || mode == "unknown_baseline" {
						business = "red"
					}
					if mode != "guard_only" && (check.Spec.ID == business || mode == "partial_acceptance") {
						c.AcceptanceChecks = append(c.AcceptanceChecks, pin)
					}
				}
				c.AllowPrePassingAcceptance = mode == "checks" || mode == "delivery_rebase"
				if mode == "checks" || mode == "progress" || delivery {
					c.Tools = []string{"run_pinned_checks", "write_file"}
				}
			}
			id := f.bot.id
			create := hostapi.GoalCreateRequestV2{BotID: id, BindingID: f.start.BindingID, Mode: "continuous", Objective: "return report", FinalSHA256: final, Acceptance: c, Limits: hostapi.CampaignLimits(f.goal.Limits)}
			if mode == "final_sha256" {
				// Abort only the global handoff, after the Home transaction has committed.
				db := f.d.globalReceipts.db
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER lose_creation BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='create_v2' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost goal'); END`); err != nil {
					t.Fatal(err)
				}
				if _, he, _ := callDaemonRPC[hostapi.GoalResult](t, f.cli, f.token, hostapi.MethodGoalCreateV2, create, f.meta("create_v2")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
					t.Fatalf("lost Home receipt: %v", he)
				}
				if _, err := db.ExecContext(ctx, `DROP TRIGGER lose_creation`); err != nil {
					t.Fatal(err)
				}
				if err := f.d.recoverGlobalReceipts(ctx); err != nil {
					t.Fatal(err)
				}
			}
			createMethod := hostapi.MethodGoalCreateV2
			if delivery {
				createMethod = hostapi.MethodGoalCreateDelivery
			}
			g := botRPC[hostapi.GoalResult](t, f.botFixture, createMethod, create, "create_v2")
			spec := hostapi.WorkOrderSpecV2{SpecVersion: 2, GoalID: g.GoalID, BindingID: f.start.BindingID, Harness: "lcx", Activation: "ready_only", Objective: "return report", Candidate: c, FinalSHA256: final, Paths: []string{}, Limits: hostapi.DispatchLimitsV2{Requests: 2, WallMS: 30000, VerifyMS: verify, DeadlineMS: f.goal.Limits.DeadlineMS}}
			if mode == "checks" || mode == "progress" || delivery {
				spec.Paths = []string{"result.txt"}
				spec.Limits.Requests = 4
				// ADR-0019 checks tool room before the final model request.
				spec.Limits.Tools = 3
				spec.Limits.Files = 1
				spec.Limits.Bytes = 1024
				spec.Limits.PatchBytes = 1024
			}
			o := botRPC[hostapi.OrderReceiptV2](t, f.botFixture, hostapi.MethodDispatchPrepareOrderV2, hostapi.PrepareOrderRequestV2{BotID: id, Spec: spec}, "prepare_v2")
			reread := botRPC[hostapi.WorkOrderV2](t, f.botFixture, hostapi.MethodDispatchWorkOrderV2, hostapi.OrderQueryV2{BotID: id, OrderID: o.OrderID}, "")
			if reread.Digest != o.Digest || reread.Spec.Limits.VerifyMS != verify || reread.Spec.Objective != spec.Objective || !reflect.DeepEqual(reread.Spec.Candidate, c) {
				t.Fatalf("incomplete approval: %+v", reread)
			}
			if c.Mode == "checks" {
				// Read the actual approval material before Authorize, never a later evidence view.
				if mode == "guard_only" {
					if !o.NoBusinessAcceptanceCriterion || !reread.NoBusinessAcceptanceCriterion || reread.BaselineAcceptance != nil || o.BaselineStatus != "" {
						t.Fatal("approval hides missing business criterion")
					}
				} else {
					want := "green"
					switch mode {
					case "partial_acceptance", "progress", "delivery", "delivery_rebase", "delivery_revoked", "delivery_unknown", "delivery_boundary", "delivery_spawn", "delivery_partial":
						want = "not_green"
					case "unknown_baseline":
						want = "unknown"
					}
					b := reread.BaselineAcceptance
					expectedSet := dispatch.CheckSetDigest(host.DispatchSpecV2(spec).Candidate.AcceptanceChecks)
					if b == nil || b.Status != want || o.BaselineStatus != want || o.NoBusinessAcceptanceCriterion || reread.NoBusinessAcceptanceCriterion || b.BaseOID != base || b.ApprovalEpoch != c.AcceptanceChecks[0].ApprovalEpoch || b.CheckSetDigest != expectedSet {
						t.Errorf("approval before authorization: want %s for %s, got %+v", want, base, b)
					}
				}
				if len(p.calls()) != 0 {
					t.Fatal("preparation called provider")
				}
			}
			cas := hostapi.OrderCASV2{BotID: id, OrderID: o.OrderID, ExpectedRevision: o.Revision, ExpectedDigest: o.Digest}
			botRPC[hostapi.OrderReceiptV2](t, f.botFixture, hostapi.MethodDispatchAuthorizeV2, cas, "authorize_v2")
			if mode == "revoke" {
				r := botRPC[hostapi.OrderReceiptV2](t, f.botFixture, hostapi.MethodDispatchRevokeV2, cas, "revoke_v2")
				if r.State != "revoked" || len(p.calls()) != 0 {
					t.Fatal(r)
				}
				return
			}
			if mode == "report_keys" {
				db := f.d.globalReceipts.db
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER lose_start BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='start_v2' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost start'); END`); err != nil {
					t.Fatal(err)
				}
				if _, he, _ := callDaemonRPC[hostapi.DispatchReceiptV2](t, f.cli, f.token, hostapi.MethodDispatchStartV2, cas, f.meta("start_v2")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
					t.Fatalf("lost dispatch receipt: %v", he)
				}
				if _, err := db.ExecContext(ctx, `DROP TRIGGER lose_start`); err != nil {
					t.Fatal(err)
				}
				if err := f.d.recoverGlobalReceipts(ctx); err != nil {
					t.Fatal(err)
				}
			}
			start := botRPC[hostapi.DispatchReceiptV2](t, f.botFixture, hostapi.MethodDispatchStartV2, cas, "start_v2")
			job := f.waitWithin(t, start.DispatchID, time.Duration(spec.Limits.WallMS+verify)*time.Millisecond)
			ev := botRPC[hostapi.EvidenceV2](t, f.botFixture, hostapi.MethodDispatchEvidenceV2, hostapi.DispatchQueryV2{BotID: id, DispatchID: job.ID}, "")
			if mode == "baseline_red" {
				if job.Reason != "baseline_guard_failed" || len(p.calls()) != 0 || ev.Certificate != nil {
					t.Fatalf("baseline: %+v calls=%d", job.Evidence, len(p.calls()))
				}
				return
			}
			if job.State != "succeeded" || len(p.calls()) != wantCalls || !ev.Verified {
				t.Fatalf("dispatch %s/%s evidence=%+v calls=%d", job.State, job.Reason, job.Evidence, len(p.calls()))
			}
			q := hostapi.GoalQuery{BotID: id, GoalID: g.GoalID}
			goal := botRPC[hostapi.GoalViewV2](t, f.botFixture, hostapi.MethodGoalGetV2, q, "")
			budget := botRPC[hostapi.GoalBudgetViewV2](t, f.botFixture, hostapi.MethodGoalBudgetGetV2, q, "")
			wantComplete := mode == "checks" || mode == "progress" || mode == "report_keys" || mode == "final_sha256"
			if (goal.State == "completed") != wantComplete || budget.Requests != int64(wantCalls) || budget.ActiveMS != ev.WallMS {
				t.Fatalf("goal: %+v receipt: %+v", goal, ev)
			}
			if c.Mode == "checks" {
				if ev.Certificate == nil || (ev.AcceptanceCertificate == nil) != (mode == "guard_only") || ev.VerifyMSUsed <= 0 || git("rev-parse", "refs/lcx/dispatch/"+job.ID) != ev.Certificate.SubjectOID || git("rev-parse", "HEAD") != base {
					t.Fatal("missing candidate", ev)
				}
			}
			if (mode == "checks" || mode == "progress") && (git("show", ev.Certificate.SubjectOID+":result.txt") != "verified" || budget.Tools != 2 || !strings.Contains(p.calls()[2].Messages[len(p.calls()[2].Messages)-1].Content, "green")) {
				t.Fatal("feedback, billing or sealed file missing")
			}
			if delivery {
				if goal.State != "waiting_publish" || ev.Certificate == nil {
					t.Fatalf("expected pending manual candidate, got %+v", goal)
				}
				rebase := mode == "delivery_rebase"
				clean := rebase || mode == "delivery_partial"
				if clean {
					if err := os.WriteFile(filepath.Join(f.path, ".git", "info", "exclude"), []byte("/"+config.FileName+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				for i := 0; !clean && i < 105; i++ {
					if err := os.WriteFile(filepath.Join(f.path, fmt.Sprintf("dirty%d", i)), []byte("draft"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				target := "refs/lcx/delivery/" + g.GoalID
				if got := git("rev-parse", target); got != base {
					t.Fatal("delivery before approval", got)
				}
				for range 3 {
					f.bot.engine.WakeGoals()
				}
				head := base
				if rebase {
					head = advanceDelivery(t, f, job, git)
				}
				query := hostapi.MergeQuery{BotID: id, GoalID: g.GoalID, Limit: 8}
				list := func() []hostapi.DispatchMergeView {
					return botRPC[hostapi.MergePage](t, f.botFixture, hostapi.MethodDispatchMerges, query, "").Items
				}
				if items := list(); len(items) != 1 || items[0].MergeID != "" || items[0].ExpectedOldOID != head || items[0].SourceCommit != ev.Certificate.SubjectOID || items[0].State != "pending" {
					t.Fatalf("missing candidate: %+v", items)
				}
				approval := hostapi.DispatchMergeRequest{BotID: id, GoalID: g.GoalID, DispatchID: job.ID, SourceCommit: ev.Certificate.SubjectOID, TargetRef: target, ExpectedOldOID: head, ExpectedRevision: goal.Revision, VerifyMS: 30000, ExpiryMS: time.Now().Add(time.Minute).UnixMilli()}
				if mode == "delivery_revoked" || mode == "delivery_unknown" || mode == "delivery_boundary" || mode == "delivery_spawn" {
					testIssuedPublicationRecovery(t, f, job, approval, cas, mode)
					if len(p.calls()) != wantCalls {
						t.Fatal("reconciliation started a model")
					}
					return
				}
				db := f.d.globalReceipts.db
				if _, err := db.ExecContext(ctx, `CREATE TRIGGER lose_merge BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='merge_once' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'lost publication'); END`); err != nil {
					t.Fatal(err)
				}
				if _, he, _ := callDaemonRPC[hostapi.DispatchMergeView](t, f.cli, f.token, hostapi.MethodDispatchMerge, approval, f.meta("merge_once")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
					t.Fatalf("lost approval receipt: %v", he)
				}
				if _, err := db.ExecContext(ctx, `DROP TRIGGER lose_merge`); err != nil {
					t.Fatal(err)
				}
				if err := f.d.recoverGlobalReceipts(ctx); err != nil {
					t.Fatal(err)
				}
				receipt := botRPC[hostapi.DispatchMergeView](t, f.botFixture, hostapi.MethodDispatchMerge, approval, "merge_once")
				if receipt.MergeID == "" || receipt.State != "queued" {
					t.Fatalf("non-original receipt %+v", receipt)
				}
				until := time.Now().Add(15 * time.Second)
				for {
					items := list()
					if len(items) != 1 || items[0].MergeID != receipt.MergeID {
						t.Fatal("duplicate publication", items)
					}
					if items[0].State == "applied" {
						if !rebase && items[0].CandidateOID != ev.Certificate.SubjectOID {
							t.Fatal("unnecessary merge commit", items)
						}
						break
					}
					if time.Now().After(until) || !slices.Contains([]string{"queued", "verifying", "issuing"}, items[0].State) {
						t.Fatalf("publication stalled: %+v", items)
					}
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(40 * time.Millisecond):
					}
				}
				published, err := f.bot.engine.BotStore().Merge(ctx, receipt.MergeID)
				if err != nil {
					t.Fatal(err)
				}
				tip := published.CandidateOID
				if rebase {
					if git("show", "-s", "--format=%P", tip) != head+" "+ev.Certificate.SubjectOID || git("show", tip+":sibling.txt") != "independent" || git("show", tip+":result.txt") != "verified" || published.Certificate == nil || published.AcceptanceCertificate == nil || published.Certificate.SubjectOID != tip || published.AcceptanceCertificate.SubjectOID != tip || published.RemainingMS >= published.VerifyMS {
						t.Fatal("integration not independently verified", published)
					}
				} else if published.RemainingMS != published.VerifyMS {
					t.Fatal("verified fast path spent publication budget")
				}
				g2 := botRPC[hostapi.GoalViewV2](t, f.botFixture, hostapi.MethodGoalGetV2, q, "")
				if g2.State != "completed" || len(p.calls()) != wantCalls || git("rev-parse", target) != tip || git("rev-parse", "HEAD") != base || git("symbolic-ref", "HEAD") != branch {
					t.Fatalf("wrong terminal state: %+v calls=%d", g2, len(p.calls()))
				}
				if data, err := os.ReadFile(filepath.Join(f.path, "dirty104")); !clean && (err != nil || string(data) != "draft") {
					t.Fatal("touched dirty tree", err)
				}
				if replay := botRPC[hostapi.DispatchMergeView](t, f.botFixture, hostapi.MethodDispatchMerge, approval, "merge_once"); replay != receipt {
					t.Fatal("receipt mutated", replay)
				}
				client, err := f.d.clients.Authenticate(f.token)
				if err != nil {
					t.Fatal(err)
				}
				attached, err := f.d.workspaces.acquireReference(client, f.workspace, job.Order.Incarnation, "inspect-delivery")
				if err != nil {
					t.Fatal(err)
				}
				defer attached.release()
				engine := attached.entry.engine
				if err = engine.CheckPublishedDelivery(ctx, g.GoalID, tip, branch); err != nil {
					t.Fatal("missing Target apply authority", err)
				}
				if err = engine.CheckPublishedDelivery(ctx, g.GoalID, tip, "refs/heads/wrong"); err == nil {
					t.Fatal("apply changed approved branch")
				}
				if mode == "delivery_partial" {
					reconcileCheckoutIPC(t, f, engine, g.GoalID, base, branch, tip, git)
					return
				}
				if rebase {
					applyPublished(t, f, engine, published, branch, base, git)
					return
				}
				if _, err := engine.RevokeApproval(ctx, runtime.RevokeApprovalRequest{Kind: runtime.RevokeChecks}); err != nil {
					t.Fatal(err)
				}
				if err = engine.CheckPublishedDelivery(ctx, g.GoalID, tip, branch); err == nil {
					t.Fatal("apply trusted a revoked verification")
				}
			}
			if again := botRPC[hostapi.GoalResult](t, f.botFixture, createMethod, create, "create_v2"); again != g {
				t.Fatal("changed receipt", again)
			}
		})
	}
}
