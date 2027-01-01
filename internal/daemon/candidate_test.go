//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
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

func TestDispatchCandidateNative(t *testing.T) {
	for _, mode := range []string{"final_sha256", "report_keys", "checks", "baseline_red", "partial_acceptance", "revoke", "already_green", "guard_only", "progress", "unknown_baseline"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			p := &goalProvider{replies: []string{`{"result":"accepted"}`}}
			var provider protocol.Provider = p
			wantCalls := 1
			if mode == "checks" || mode == "progress" {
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
				case "progress":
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
					if mode == "progress" || mode == "unknown_baseline" {
						business = "red"
					}
					if mode != "guard_only" && (check.Spec.ID == business || mode == "partial_acceptance") {
						c.AcceptanceChecks = append(c.AcceptanceChecks, pin)
					}
				}
				c.AllowPrePassingAcceptance = mode == "checks"
				if mode == "checks" || mode == "progress" {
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
			g := botRPC[hostapi.GoalResult](t, f.botFixture, hostapi.MethodGoalCreateV2, create, "create_v2")
			spec := hostapi.WorkOrderSpecV2{SpecVersion: 2, GoalID: g.GoalID, BindingID: f.start.BindingID, Harness: "lcx", Activation: "ready_only", Objective: "return report", Candidate: c, FinalSHA256: final, Paths: []string{}, Limits: hostapi.DispatchLimitsV2{Requests: 2, WallMS: 30000, VerifyMS: verify, DeadlineMS: f.goal.Limits.DeadlineMS}}
			if mode == "checks" || mode == "progress" {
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
					case "partial_acceptance", "progress":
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
			if again := botRPC[hostapi.GoalResult](t, f.botFixture, hostapi.MethodGoalCreateV2, create, "create_v2"); again != g {
				t.Fatal("changed receipt", again)
			}
		})
	}
}
