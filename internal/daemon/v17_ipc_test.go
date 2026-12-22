//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/skills"
)

func TestV17GrantReloadAndLegacyHandshake(t *testing.T) {
	e := p2oNewEnv(t, nil)
	base := []string{hostapi.CapHandshake, hostapi.CapDaemonDetach, hostapi.CapWorkspace}
	id, token := e.register(t, "v17-reload", base)
	writer, err := OpenClientStore(e.daemonState, nil)
	if err != nil {
		t.Fatal(err)
	}
	gate := e.d.Clients().Gate(id)
	changed := []string{hostapi.CapTaskStateEdit, hostapi.CapGitWrite, hostapi.CapGitPush, hostapi.CapWorktreesManage, hostapi.CapFilesLocalTarget, hostapi.CapAgentsPromptRead, hostapi.CapHubControl, hostapi.CapExecutionShell, hostapi.CapSessionsToolOutputsRead, hostapi.CapSkillsWrite, hostapi.CapExecutionStart, hostapi.CapTaskStateRead}
	for _, allow := range []bool{true, false} {
		grants := slices.Clone(base)
		if allow {
			grants = append(grants, changed...)
		}
		generation := gate.Generation()
		if _, err := writer.SetGrants(id, grants); err != nil {
			t.Fatal(err)
		}
		if err := e.d.Clients().SyncFromDisk(); err != nil || gate.Generation() <= generation {
			t.Fatalf("reload: %v", err)
		}
		c := p4WP2Dial(t, context.Background(), e, token)
		if c.Handshake().HostAPI != hostapi.APIVersion {
			t.Fatalf("unexpected wire version: %s", c.Handshake().HostAPI)
		}
		for _, name := range changed {
			if gate.Permitted(name) != allow || c.Capability(name).Usable() != allow {
				t.Errorf("grant %s after reload: %+v", name, c.Capability(name))
			}
		}
		for minor := 3; minor <= 6; minor++ {
			var legacy int
			for _, v := range daemonHandshakeCapabilities(gate, minor) {
				if !slices.Contains(changed, v.Name) {
					continue
				}
				legacy++
				if v.Name == hostapi.CapTaskStateEdit {
					if v.Reason != "not in Host API v1; planned with the Task domain extension" {
						t.Errorf("1.%d task reason: %s", minor, v.Reason)
					}
				} else if v.Name != hostapi.CapExecutionStart && v.Name != hostapi.CapTaskStateRead {
					t.Errorf("1.%d exposed %s", minor, v.Name)
				}
				if v.Supported || v.Permitted || v.Available {
					t.Errorf("1.%d promoted %s", minor, v.Name)
				}
			}
			if legacy != 3 {
				t.Fatalf("1.%d lost legacy capabilities: %d", minor, legacy)
			}
		}
	}
}

func TestV17LocalTargetAndGlobalSkillUDS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, root := p4WP2TrustedDaemon(t)
	id, token := e.register(t, "v17-profile", nil)
	c := p4WP2Dial(t, ctx, e, token)
	ws, err := c.WorkspaceOpen(ctx, hostapi.WorkspaceOpenRequest{Path: root, KeepOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
	cmd := func(cid string) hostapi.IPCCommandMeta {
		return hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: cid}
	}
	path := filepath.Join(root, "target.txt")
	if err := os.WriteFile(path, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	local, err := c.FilesLocalTarget(ctx, hostapi.FilesLocalTargetRequest{Scope: scope, AttachmentID: ws.AttachmentID, Path: "target.txt"})
	if err != nil || local.Path != path {
		t.Fatalf("verified local path: %v, match=%t", err, local.Path == path)
	}
	eng := e.d.workspaces.Engines()[scope.WorkspaceID]
	save := hostapi.SkillsSaveRequest{Scope: scope, AttachmentID: ws.AttachmentID, SkillScope: "global", ID: "v17-profile", Content: "---\ndescription: Profile example\n---\nprivate-body"}
	// Establish a real 0031 namespace and a distinct local copy of the same ID.
	project := save
	project.SkillScope = "workspace"
	project.Content += "-project"
	if v, r, err := c.SkillsSave(ctx, cmd("save-project"), project); err != nil || r == nil || v.Status != "saved" {
		t.Fatalf("workspace save: %v", err)
	}
	if rec, err := eng.GetHostReceipt(ctx, cmd("save-project").CommandNamespace, "save-project", id, scope.WorkspaceID); err != nil || rec.Method != hostapi.MethodSkillsSave || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") || strings.Contains(rec.ResultJSON, "private-body") {
		t.Fatalf("workspace receipt: %v", err)
	}
	ref := cmd("save-global")
	e.d.workspaces.SetQuiescing(true)
	_, _, err = c.SkillsSave(ctx, ref, save)
	e.d.workspaces.SetQuiescing(false)
	if hostapi.CodeOf(err) != hostapi.CodeServerDraining {
		t.Fatalf("profile write under quiesce: %v", err)
	}
	if _, err := eng.SkillContent(skills.ScopeGlobal, save.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("profile changed before admission: %v", err)
	}
	v, receipt, err := c.SkillsSave(ctx, ref, save)
	if err != nil || v.Status != "saved" || receipt == nil || receipt.Outcome != hostapi.OutcomeSucceeded {
		t.Fatalf("global save: %+v %v", receipt, err)
	}
	if data, err := eng.SkillContent(skills.ScopeGlobal, save.ID); err != nil || data != save.Content {
		t.Fatalf("global content: %v", err)
	}
	stored, err := e.d.globalReceipts.Get(ctx, ref.CommandNamespace, ref.CommandID, id)
	if err != nil || stored.WorkspaceID != GlobalControlWorkspace || !strings.HasPrefix(stored.IntentDigest, "hmac-sha256:") || strings.Contains(stored.ResultJSON+stored.ErrorJSON, "private-body") {
		t.Fatalf("unbound or leaking global receipt: %v", err)
	}
	if _, err := eng.GetHostReceipt(ctx, ref.CommandNamespace, ref.CommandID, id, scope.WorkspaceID); !errors.Is(err, session.ErrHostReceiptNotFound) {
		t.Fatalf("global command used workspace ledger: %v", err)
	}
	changed := save
	changed.Content += "changed"
	if _, _, err := c.SkillsSave(ctx, ref, changed); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("changed content: %v", err)
	}
	toggle := hostapi.SkillsSetEnabledRequest{Scope: scope, AttachmentID: ws.AttachmentID, SkillScope: "global", ID: save.ID}
	if v, _, err := c.SkillsSetEnabled(ctx, cmd("disable-global"), toggle); err != nil || v.Status != "disabled" {
		t.Fatalf("disable: %+v %v", v, err)
	}
	items, err := eng.Skills(skills.ScopeGlobal)
	if err != nil || !slices.ContainsFunc(items, func(item skills.Skill) bool { return item.ID == save.ID && !item.Enabled }) {
		t.Fatalf("global enablement not persisted: %v", err)
	}
	del := hostapi.SkillsDeleteRequest{Scope: scope, AttachmentID: ws.AttachmentID, SkillScope: "global", ID: save.ID}
	e.d.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodSkillsDelete {
			return errors.New("lost reply")
		}
		return nil
	}
	lost := cmd("delete-global")
	if _, _, err := c.SkillsDelete(ctx, lost, del); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-delete failure: %v", err)
	}
	if v, _, err := c.SkillsSave(ctx, ref, save); err != nil || v.Status != "saved" {
		t.Fatalf("global replay: %v", err)
	}
	if _, err := eng.SkillContent(skills.ScopeGlobal, save.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("replay re-created profile: %v", err)
	}
	if data, err := eng.SkillContent(skills.ScopeProject, save.ID); err != nil || data != project.Content {
		t.Fatalf("profile delete changed workspace skill: %v", err)
	}
	lookup := hostapi.ReceiptRequest{CommandNamespace: lost.CommandNamespace, CommandID: lost.CommandID}
	ack := hostapi.AcknowledgeReceiptRequest{CommandNamespace: lost.CommandNamespace, CommandID: lost.CommandID}
	if r, err := c.CommandReceipt(ctx, lookup); err != nil || r.Phase != hostapi.PhaseSettled || r.Outcome != hostapi.OutcomeUnknown {
		t.Fatalf("unknown disposition: %+v %v", r, err)
	}
	remaining := slices.DeleteFunc(allIPCGrants(), func(cap string) bool { return cap == hostapi.CapWP8SkillsList })
	if _, err := e.d.Clients().SetGrants(id, remaining); err != nil {
		t.Fatal(err)
	}
	if r, err := c.CommandReceipt(ctx, lookup); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || r.CommandID != "" {
		t.Fatalf("revoked lookup: %+v %v", r, err)
	}
	if a, err := c.AcknowledgeReceipt(ctx, ack); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || a.Acknowledged || a.Receipt.CommandID != "" {
		t.Fatalf("revoked acknowledgement: %+v %v", a, err)
	}
	if _, err := e.d.Clients().SetGrants(id, allIPCGrants()); err != nil {
		t.Fatal(err)
	}
	if a, err := c.AcknowledgeReceipt(ctx, ack); err != nil || !a.Acknowledged || a.Receipt.CommandID != lost.CommandID {
		t.Fatalf("restored acknowledgement: %+v %v", a, err)
	}
}
