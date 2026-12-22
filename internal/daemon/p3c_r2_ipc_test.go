//go:build darwin || linux

package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type p3cR2Provider struct {
	model    string
	complete func(protocol.ProviderRequest) (protocol.ProviderResponse, error)
}

func (p p3cR2Provider) Model() string { return p.model }
func (p p3cR2Provider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return p.complete(req)
}

func TestP3CR2DaemonExplicitMembershipAndRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	t.Setenv("LCX_COGNITION", "0")
	spawned := false
	// The runtime cancels the children of a parent run that ends (parent_ended), so the parent's model
	// answers its last turn only once the test has seen the child settle.
	childSettled := make(chan struct{})
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.ProviderFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
			return p3cR2Provider{model: string(m.Ref), complete: func(_ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if m.Ref == "test/parent" && !spawned {
					spawned = true
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "fixture-spawn", Name: "spawn_subagent", Arguments: json.RawMessage(`{"goal":"describe the fixture"}`)}}}, FinishReason: "tool_calls"}, nil
				}
				if m.Ref == "test/parent" {
					select {
					case <-childSettled:
					case <-ctx.Done():
						return protocol.ProviderResponse{}, ctx.Err()
					}
				}
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture completed"}, FinishReason: "stop"}, nil
			}}, nil
		}
	})
	wsDir := makeWorkspaceDir(t, base, "p3c-r2")
	wsCanonical, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	cfgDoc := fmt.Sprintf(`{"trustedWorkspaces":[%q],"model":"test/parent","agents":{"explore":{"models":[{"model":"test/child"}]}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"},"child":{"modelID":"synthetic-child"}}}}}`, wsCanonical)
	if err := os.WriteFile(cfgPath, []byte(cfgDoc), 0600); err != nil {
		t.Fatal(err)
	}

	_, token, err := d.Clients().Register(RegisterOptions{ClientID: "fixture-client", PrincipalName: "fixture-client", WorkspaceScopes: []string{"*"}, Grants: []string{
		hostapi.CapDaemonDetach, hostapi.CapSessionsRead, hostapi.CapSessionsConfirmMembership, hostapi.CapReceiptsDurable,
		hostapi.CapRecoveryChild, hostapi.CapRecoveryChildRead, hostapi.CapRecoveryChildRecover, hostapi.CapSubagentsRead, hostapi.CapExecutionRead, hostapi.CapExecutionIntent,
	}})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	c, err := hostclient.Dial(ctx, tr, "fixture-client", "1")
	if err != nil {
		t.Fatal(err)
	}
	hs := c.Handshake()
	if hs.Transport != hostapi.TransportDaemon || hs.HostAPI != hostapi.APIVersion || hs.WireProtocol != "1.0" || hs.Workspace.WorkspaceID != "" || hs.CommandNamespace == "" {
		t.Fatalf("expected unpinned current daemon handshake: transport=%s API=%s wire=%s workspace=%s namespace-set=%t", hs.Transport, hs.HostAPI, hs.WireProtocol, hs.Workspace.WorkspaceID, hs.CommandNamespace != "")
	}
	opened, err := c.WorkspaceOpen(hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "fixture-open"}), hostapi.WorkspaceOpenRequest{Path: wsCanonical, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	ws := opened.Workspace.WorkspaceID
	d.Workspaces().mu.Lock()
	workspace := d.Workspaces().byID[ws]
	d.Workspaces().mu.Unlock()
	if workspace == nil {
		t.Fatal("explicitly opened workspace is missing")
	}
	parent, err := workspace.engine.NewSession(ctx, runtime.SessionOptions{Goal: "Run fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("PD03_explicit_workspace_membership", func(t *testing.T) {
		confirm := hostclient.NewConfirmMembershipAdapter(c)
		if confirm == nil {
			t.Fatal("usable v1.5 Daemon route has no membership adapter")
		}
		got, err := confirm(ctx, ws, []string{"fixture-absent", parent.ID})
		if err != nil || len(got.Present) != 1 || got.Present[parent.ID] == "" || len(got.Absent) != 1 || got.Absent[0] != "fixture-absent" {
			t.Fatalf("wrong IPC membership result: %+v %v", got, err)
		}
	})
	t.Run("D10_explicit_authorized_reexplore", func(t *testing.T) {
		if _, err := workspace.supervisor.Start(ctx, parent.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 4}); err != nil {
			t.Fatal(err)
		}
		var childID string
		for childID == "" {
			nodes, err := workspace.supervisor.SubagentTree(ctx, parent.ID)
			if err != nil || len(nodes) > 1 {
				t.Fatalf("expected one synthetic child: %+v %v", nodes, err)
			}
			if len(nodes) == 1 && nodes[0].Status == "completed" && !workspace.supervisor.Active(nodes[0].SessionID) {
				childID = nodes[0].SessionID
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("first child did not settle: %+v", nodes)
			case <-time.After(5 * time.Millisecond):
			}
		}
		close(childSettled)
		for workspace.supervisor.Active(parent.ID) {
			select {
			case <-ctx.Done():
				t.Fatal("parent did not settle after its child")
			case <-time.After(5 * time.Millisecond):
			}
		}
		subject, err := workspace.engine.NativeChildSubject(ctx, parent.ID, childID)
		if err != nil {
			t.Fatal(err)
		}
		ref := hostapi.RecoveryCommandRef{CommandNamespace: hs.CommandNamespace, CommandID: "fixture-reexplore"}
		recovered, receipt, err := c.RecoveryChildRecover(ctx, ref, hostapi.RecoveryChildRecoverRequest{
			Scope: hostapi.Scope{WorkspaceID: ws, SessionID: childID}, ParentID: parent.ID, RunID: subject.RunID, RunEpoch: strconv.FormatInt(subject.RunEpoch, 10), SubjectRevision: subject.Revision, Action: "re-explore",
		})
		if err != nil || receipt == nil || receipt.CommandID != ref.CommandID || receipt.DispositionRef != "" || recovered.Result.Action != "re-explore" || recovered.Result.Stage != "admitted" || recovered.Result.ResultSessionID == "" || recovered.Result.ResultSessionID == childID || recovered.Result.ResultRunID == "" {
			t.Fatalf("authorized daemon re-explore did not settle: result=%+v receipt=%+v err=%v", recovered, receipt, err)
		}
		decision, err := c.RecoveryChildDecision(ctx, hostapi.RecoveryChildDecisionRequest{Scope: hostapi.Scope{WorkspaceID: ws, SessionID: childID}, ParentID: parent.ID, Command: ref})
		if err != nil || decision.State != "proven" || decision.Recovery == nil || *decision.Recovery != recovered.Result {
			t.Fatalf("recovery decision not readable on same daemon grant: %+v %v", decision, err)
		}
		for workspace.supervisor.Active(recovered.Result.ResultSessionID) {
			select {
			case <-ctx.Done():
				t.Fatalf("successor %s did not settle", recovered.Result.ResultSessionID)
			case <-time.After(5 * time.Millisecond):
			}
		}

		// OBS-R2-01: Live UDS IPCServer abandon using CapStopRun (without CapExecutionIntent).
		t.Run("D10_explicit_authorized_abandon", func(t *testing.T) {
			targetChild := recovered.Result.ResultSessionID
			rawDB, err := sql.Open("sqlite3", workspace.engine.Health().Database+"?_busy_timeout=5000")
			if err != nil {
				t.Fatal(err)
			}
			defer rawDB.Close()
			if _, err := rawDB.ExecContext(ctx, `UPDATE sessions SET status='running', final=NULL WHERE id=? AND status='completed'`, targetChild); err != nil {
				t.Fatal(err)
			}
			peer, err := session.Open(workspace.engine.StateInfo().Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if _, err := peer.ReconcileNativeChild(ctx, parent.ID, targetChild); err != nil {
				t.Fatal(err)
			}
			// The plan carries the checkout sample of the child's current run, and omits it for a child without one.
			worktree := "sha256:" + strings.Repeat("a", 64)
			if _, err := rawDB.ExecContext(ctx, `UPDATE sessions SET metadata_json=json_set(metadata_json,'$.subagent.worktreeWitness',json_object('runId',current_run_id,'epoch',run_epoch,'digest',?)) WHERE id=?`, worktree, targetChild); err != nil {
				t.Fatal(err)
			}
			plan, err := c.RecoveryChildPlan(ctx, hostapi.RecoveryChildPlanRequest{Scope: hostapi.Scope{WorkspaceID: ws, SessionID: parent.ID}})
			if err != nil {
				t.Fatal(err)
			}
			digests := map[string]string{}
			for _, entry := range plan.Entries {
				digests[entry.ChildID] = entry.WorktreeDigest
			}
			if want := map[string]string{childID: "", targetChild: worktree}; !maps.Equal(digests, want) {
				t.Fatalf("plan worktree digests = %v, want %v", digests, want)
			}
			interrupted, err := workspace.engine.NativeChildSubject(ctx, parent.ID, targetChild)
			if err != nil || interrupted.Status != "interrupted" {
				t.Fatalf("expected interrupted successor for abandon: %+v %v", interrupted, err)
			}
			_, abandonToken, err := d.Clients().Register(RegisterOptions{ClientID: "fixture-abandon-client", PrincipalName: "fixture-abandon-client", WorkspaceScopes: []string{"*"}, Grants: []string{
				hostapi.CapDaemonDetach, hostapi.CapSessionsRead, hostapi.CapReceiptsDurable,
				hostapi.CapRecoveryChild, hostapi.CapRecoveryChildRead, hostapi.CapRecoveryChildRecover, hostapi.CapSubagentsRead, hostapi.CapExecutionRead, hostapi.CapStopRun,
			}})
			if err != nil {
				t.Fatal(err)
			}
			tr2, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: abandonToken})
			if err != nil {
				t.Fatal(err)
			}
			defer tr2.Close()
			c2, err := hostclient.Dial(ctx, tr2, "fixture-abandon-client", "1")
			if err != nil {
				t.Fatal(err)
			}
			hs2 := c2.Handshake()
			if _, _, err := c2.RecoveryChildRecover(ctx, hostapi.RecoveryCommandRef{CommandNamespace: hs2.CommandNamespace, CommandID: "fixture-deny-resume"}, hostapi.RecoveryChildRecoverRequest{
				Scope: hostapi.Scope{WorkspaceID: ws, SessionID: targetChild}, ParentID: parent.ID, RunID: interrupted.RunID, RunEpoch: strconv.FormatInt(interrupted.RunEpoch, 10), SubjectRevision: interrupted.Revision, Action: "resume",
			}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Fatalf("client without CapExecutionIntent should be denied resume: %v", err)
			}
			abandonRef := hostapi.RecoveryCommandRef{CommandNamespace: hs2.CommandNamespace, CommandID: "fixture-abandon"}
			abandoned, abReceipt, err := c2.RecoveryChildRecover(ctx, abandonRef, hostapi.RecoveryChildRecoverRequest{
				Scope: hostapi.Scope{WorkspaceID: ws, SessionID: targetChild}, ParentID: parent.ID, RunID: interrupted.RunID, RunEpoch: strconv.FormatInt(interrupted.RunEpoch, 10), SubjectRevision: interrupted.Revision, Action: "abandon",
			})
			if err != nil || abReceipt == nil || abReceipt.CommandID != abandonRef.CommandID || abandoned.Result.Action != "abandon" || abandoned.Result.Stage != "abandoned" || abandoned.Result.ResultSessionID != targetChild {
				t.Fatalf("authorized daemon abandon did not settle: result=%+v receipt=%+v err=%v", abandoned, abReceipt, err)
			}
			abDecision, err := c2.RecoveryChildDecision(ctx, hostapi.RecoveryChildDecisionRequest{Scope: hostapi.Scope{WorkspaceID: ws, SessionID: targetChild}, ParentID: parent.ID, Command: abandonRef})
			if err != nil || abDecision.State != "proven" || abDecision.Recovery == nil || abDecision.Recovery.Action != "abandon" || abDecision.Recovery.Stage != "abandoned" {
				t.Fatalf("abandon decision not readable on same CapStopRun daemon grant: %+v %v", abDecision, err)
			}
			afterSub, err := workspace.engine.NativeChildSubject(ctx, parent.ID, targetChild)
			if err != nil || afterSub.Status != "closed" {
				t.Fatalf("abandoned child must be closed: %+v %v", afterSub, err)
			}
		})
	})
}
