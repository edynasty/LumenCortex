package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDeliveryAttachedApply(t *testing.T) {
	ctx := t.Context()
	ref := hostapi.RecoveryCommandRef{CommandNamespace: "current", CommandID: "apply"}
	req := WorktreeVerifyApplyRequest{
		GoalID: "goal", DeliveryOID: strings.Repeat("a", 40),
		TargetBranch: "refs/heads/main", ExpectedHead: strings.Repeat("b", 40),
	}
	proof := "sha256:" + strings.Repeat("c", 64)
	resolution := WorktreeApplyResolution{Namespace: "retired", CommandID: "original", ExpectedState: "partial", ProofDigest: proof}
	for _, tc := range []struct {
		version string
		denied  string
		code    hostapi.Code
	}{
		{"1.21", "", hostapi.CodeNotSupported},
		{"1.22", hostapi.CapGitWrite, hostapi.CodePermissionDenied},
		{"1.22", hostapi.CapWorktreesManage, hostapi.CodePermissionDenied},
	} {
		c, tr := deliveryClient(t, tc.version, tc.denied)
		r := &Runtime{host: &hostAdapter{client: c}, generation: 3, attachment: daemonAttachment{AttachmentID: "attached"}}
		_, applyErr := r.VerifyAndApplySessionWorktree(ctx, 3, ref, req)
		_, resolveErr := r.ResolveWorktreeApply(ctx, 3, ref, resolution)
		if !isHostCode(applyErr, tc.code) || !isHostCode(resolveErr, tc.code) || len(tr.calls) != 0 {
			t.Fatalf("%+v: apply=%v resolve=%v sent=%v", tc, applyErr, resolveErr, tr.calls)
		}
	}
	c, tr := deliveryClient(t, "1.22")
	r := &Runtime{host: &hostAdapter{client: c}, generation: 3, attachment: daemonAttachment{AttachmentID: "attached"}}
	if _, err := r.VerifyAndApplySessionWorktree(ctx, 2, ref, req); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("stale workspace: %v", err)
	}
	if _, err := r.ResolveWorktreeApply(ctx, 3, hostapi.RecoveryCommandRef{CommandNamespace: "retired", CommandID: "resolve"}, resolution); !isHostCode(err, hostapi.CodeStaleEpoch) || len(tr.calls) != 0 {
		t.Fatalf("stale command namespace: %v sent=%v", err, tr.calls)
	}
	tr.receipt = &hostapi.CommandReceipt{CommandNamespace: "current", CommandID: "apply", Durability: hostapi.ReceiptDurabilityDurable, Phase: hostapi.PhaseSettled, Outcome: hostapi.OutcomeUnknown}
	tr.result, _ = json.Marshal(hostapi.WorktreesVerifyApplyView{State: "partial", DeliveryOID: req.DeliveryOID, ProofDigest: proof})
	got, err := r.VerifyAndApplySessionWorktree(ctx, 3, ref, req)
	var apply hostapi.WorktreesVerifyApplyRequest
	wantApply := hostapi.WorktreesVerifyApplyRequest{
		Scope: c.Workspace(), AttachmentID: "attached", GoalID: req.GoalID,
		DeliveryOID: req.DeliveryOID, TargetBranch: req.TargetBranch, ExpectedHead: req.ExpectedHead,
	}
	if err != nil || got.State != "partial" || got.ProofDigest != proof || json.Unmarshal(tr.body, &apply) != nil || apply != wantApply {
		t.Fatalf("partial result lost or retargeted: %+v %v body=%s", got, err, tr.body)
	}
	ref.CommandID = "resolve"
	tr.receipt.CommandID, tr.receipt.Outcome = "resolve", hostapi.OutcomeSucceeded
	tr.result = json.RawMessage(`{"state":"resolved"}`)
	got, err = r.ResolveWorktreeApply(ctx, 3, ref, resolution)
	var settled hostapi.ApplyResolution
	wantResolution := hostapi.ApplyResolution{
		Scope: c.Workspace(), AttachmentID: "attached", Namespace: "retired",
		CommandID: "original", ExpectedState: "partial", ProofDigest: proof,
	}
	if err != nil || got.State != "resolved" || json.Unmarshal(tr.body, &settled) != nil || settled != wantResolution {
		t.Fatalf("resolution changed original identity or proof: %+v %v body=%s", got, err, tr.body)
	}
	ref.CommandID = "lost"
	tr.receipt = nil
	wantCalls := []string{"worktrees.verifyAndApply", "worktrees.resolveApply", "worktrees.verifyAndApply"}
	if _, err := r.VerifyAndApplySessionWorktree(ctx, 3, ref, req); !isHostCode(err, hostapi.CodeOutcomeUnknown) || !slices.Equal(tr.calls, wantCalls) {
		t.Fatalf("lost receipt must not succeed or be retried: %v calls=%v", err, tr.calls)
	}
	tr.refusal = hostapi.NewError(hostapi.CodeCapacityExceeded, "pending").WithDetails(map[string]string{"reason": "reconciliation_required", "namespace": "retired", "commandId": "original", "expectedState": "partial", "proofDigest": proof, "deliveryOid": req.DeliveryOID})
	got, err = r.VerifyAndApplySessionWorktree(ctx, 3, ref, req)
	raw, _ := json.Marshal(got)
	var hint struct {
		Namespace string
		CommandID string
	}
	_ = json.Unmarshal(raw, &hint)
	if err != nil || hint.Namespace != "retired" || hint.CommandID != "original" || got.State != "partial" || got.ProofDigest != proof {
		t.Fatalf("lost recovery identity: %s %v", raw, err)
	}
}

func setupGitWorkspace(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	// t.TempDir() can sit behind a symlink (macOS default TMPDIR: /var →
	// /private/var). Core's EnsureLocalExclude cannot write the .lumencortex
	// exclude entry for a workspace reached through a symlink (design F3,
	// fixed in core M0.2), so resolve the path here and assert the exclude
	// behavior on the canonical path users open.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial")
	return root
}

func TestDesktopWorktreeRuntimeLifecycle(t *testing.T) {
	root := setupGitWorkspace(t)
	r := newTestRuntime(t)
	defer r.Close()

	if _, err := r.OpenWorkspace(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	session, err := r.CreateSessionWithRuntime(context.Background(), "isolated task", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := r.SessionRuntime(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	identity.Path = sessionWorktreePath(t, r, session.ID)
	if identity.Kind != RuntimeWorktree || identity.Path == "" || identity.Branch == "" {
		t.Fatalf("runtime=%#v", identity)
	}
	if identity.Path == root {
		t.Fatalf("worktree path must differ from main workspace")
	}

	if err := os.WriteFile(filepath.Join(identity.Path, "README.md"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, err := r.SessionGitStatus(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) == 0 {
		t.Fatal("expected session worktree changes")
	}
	mainStatus, err := r.GitStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(mainStatus.Files) != 0 {
		t.Fatalf("main workspace should stay clean: %#v", mainStatus.Files)
	}

	outcome, err := r.RemoveSessionWorktree(context.Background(), session.ID, WorktreeCleanup{})
	if err != nil || outcome.Refusal == nil || outcome.Refusal.Code != WorktreeRefusalDirty {
		t.Fatalf("safe cleanup of a dirty worktree: outcome=%+v err=%v", outcome, err)
	}
	refuseInspectedDiscard(t, r, session.ID)
	resolveFixtureCheckout(t, root, identity.Path)
	if out, err := r.RemoveSessionWorktree(context.Background(), session.ID, WorktreeCleanup{}); err != nil || out.Result == nil || out.Result.DirectoryRemoved {
		t.Fatalf("detach after local resolution: %+v %v", out, err)
	}
	after, err := r.SessionRuntime(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Kind != RuntimeLocal || after.Path != "" {
		t.Fatalf("runtime after cleanup=%#v", after)
	}
}

// The IDE tethered to a worktree (module-3-ide/DESIGN.md §4.5) searches, finds and reveals in that
// worktree, not the project checkout; a local session's checkout is the workspace.
func TestSessionCheckoutScopesSearchFindAndReveal(t *testing.T) {
	root := setupGitWorkspace(t)
	r := newTestRuntime(t)
	defer r.Close()
	ctx := context.Background()
	if _, err := r.OpenWorkspace(ctx, root); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	isolated, err := r.CreateSessionWithRuntime(ctx, "isolated task", nil, RuntimeWorktree, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	local, err := r.CreateSession(ctx, "local task")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := r.SessionRuntime(ctx, isolated.ID)
	if err != nil {
		t.Fatal(err)
	}
	identity.Path = sessionWorktreePath(t, r, isolated.ID)
	if err := os.WriteFile(filepath.Join(identity.Path, "only_here.go"), []byte("package tether // marker-7f3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := sessionWorktreePath(t, r, isolated.ID); got != identity.Path {
		t.Fatalf("worktree root=%q want %q", got, identity.Path)
	}
	if got := sessionWorktreePath(t, r, local.ID); got != root {
		t.Fatalf("local root=%q want %q", got, root)
	}

	found, err := r.SessionSearchText(ctx, isolated.ID, "marker-7f3", "", 20)
	if err != nil || len(found.Matches) != 1 || found.Matches[0].Path != "only_here.go" {
		t.Fatalf("worktree search=%+v err=%v", found, err)
	}
	if project, err := r.SearchText(ctx, "marker-7f3", "", 20); err != nil || len(project.Matches) != 0 {
		t.Fatalf("project search must not see the worktree: %+v err=%v", project, err)
	}
	files, err := r.SessionFindFiles(ctx, isolated.ID, "only_here*", "", 20)
	if err != nil || len(files.Paths) != 1 {
		t.Fatalf("worktree find=%+v err=%v", files, err)
	}
	if project, err := r.FindFiles(ctx, "only_here*", "", 20); err != nil || len(project.Paths) != 0 {
		t.Fatalf("project find must not see the worktree: %+v err=%v", project, err)
	}

	original := finderOpenHook
	defer func() { finderOpenHook = original }()
	var revealed []string
	finderOpenHook = func(_ context.Context, path string, _ bool) error {
		revealed = append(revealed, path)
		return nil
	}
	if err := r.SessionRevealInFinder(ctx, isolated.ID, "only_here.go"); err != nil {
		t.Fatal(err)
	}
	if err := r.RevealInFinder(ctx, "only_here.go"); err == nil {
		t.Fatal("the project checkout has no only_here.go to reveal")
	}
	// Refused because the path leaves the worktree, not for some other reason (I3T-IR-O08).
	if err := r.SessionRevealInFinder(ctx, isolated.ID, "../"+filepath.Base(root)+"/README.md"); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("a path out of the worktree must be refused as escaping it, got %v", err)
	}
	if len(revealed) != 1 || revealed[0] != filepath.Join(identity.Path, "only_here.go") {
		t.Fatalf("revealed=%v", revealed)
	}
}
