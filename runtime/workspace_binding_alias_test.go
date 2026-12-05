package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// HP1C-SOL-F02: an Engine opened through an alias binds the one canonical Workspace its state is
// bound to. Retargeting the alias between two complete requests must not move its file reads,
// configuration, tool selection, default checkout or Git worktree root to the new target.

// symlinkDir names dir with a fresh symlink beside it.
func symlinkDir(t *testing.T, dir string) string {
	t.Helper()
	link := filepath.Join(filepath.Dir(dir), "alias-"+filepath.Base(dir))
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	return link
}

// retargetDir points link at target, as an alias change between two requests does.
func retargetDir(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
}

func TestEngineKeepsItsBoundWorkspaceAfterAnAliasRetarget(t *testing.T) {
	isolatedState(t)
	root := physical(t, t.TempDir())
	bound := filepath.Join(root, "bound")
	if err := os.MkdirAll(bound, 0o755); err != nil {
		t.Fatal(err)
	}
	// The decoy is deliberately empty: this regression never exercises reading the new target.
	decoy := filepath.Join(root, "decoy")
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bound, "marker.txt"), "bound workspace\n")
	// A legacy residue an earlier build left in the bound workspace, protected under its canonical path.
	writeFile(t, filepath.Join(bound, legacyDirName, "backups", "old.sql"), "state file\n")
	// Desktop's deny-only policy is the configuration root the Engine must keep reading.
	writeLegacyPermissions(t, bound, `{"disabled":["write_file"]}`)
	alias := symlinkDir(t, bound)

	engine, err := Open(Options{Workspace: alias})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()

	info := engine.StateInfo()
	if info.Mode != StateExternal || info.Workspace != bound || engine.workspace != bound {
		t.Fatalf("binding through the alias: %+v, engine workspace %q; want the canonical %q", info, engine.workspace, bound)
	}
	if got := engine.Health().Workspace; got != bound {
		t.Fatalf("Health().Workspace = %q, want the canonical workspace %q", got, bound)
	}
	wantRoot := filepath.Join(filepath.Dir(bound), "."+filepath.Base(bound)+".lumencortex-worktrees")
	if engine.worktreeRoot != wantRoot {
		t.Fatalf("worktree root = %q, want the canonical %q", engine.worktreeRoot, wantRoot)
	}
	if engine.shell.Workspace != bound || engine.editing.Root() != bound {
		t.Fatalf("execution and editing roots = %q/%q, want the canonical %q", engine.shell.Workspace, engine.editing.Root(), bound)
	}
	policy, err := engine.ToolPolicy(ctx)
	if err != nil || !equalStrings(policy.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("policy through the alias: %+v, %v", policy, err)
	}
	session := newTestSession(t, engine, "bound session")
	local, err := engine.SessionRuntime(ctx, session.ID)
	if err != nil || local.Kind != RuntimeLocal || local.Path != bound {
		t.Fatalf("local runtime through the alias: %+v, %v; want local %q", local, err, bound)
	}
	marker, err := engine.ReadWorkspaceFile(ctx, "marker.txt")
	if err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("read through the alias: %+v, %v", marker, err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, filepath.Join(legacyDirName, "backups", "old.sql")); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("legacy residue under the bound workspace: %v, want ErrProtectedPath", err)
	}

	retargetDir(t, alias, decoy)
	if got, err := filepath.EvalSymlinks(alias); err != nil || got != decoy {
		t.Fatalf("fixture: alias resolves to %q, %v; want %q", got, err, decoy)
	}

	// The binding is asserted before the Engine is asked to read, load configuration or choose tools.
	if engine.StateInfo() != info || engine.Health().Workspace != bound || engine.workspace != bound || engine.worktreeRoot != wantRoot ||
		engine.shell.Workspace != bound || engine.editing.Root() != bound {
		t.Fatalf("binding drifted after the alias changed: state=%+v health=%q workspace=%q root=%q shell=%q editing=%q",
			engine.StateInfo(), engine.Health().Workspace, engine.workspace, engine.worktreeRoot, engine.shell.Workspace, engine.editing.Root())
	}
	again, err := engine.SessionRuntime(ctx, session.ID)
	if err != nil || again.Kind != RuntimeLocal || again.Path != bound {
		t.Fatalf("local runtime after the retarget: %+v, %v; want local %q", again, err, bound)
	}
	marker, err = engine.ReadWorkspaceFile(ctx, "marker.txt")
	if err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("read after the retarget: %+v, %v; an alias retarget changed the file root", marker, err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, filepath.Join(legacyDirName, "backups", "old.sql")); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("legacy residue after the retarget: %v, want ErrProtectedPath", err)
	}
	policyAgain, err := engine.ToolPolicy(ctx)
	if err != nil || policyAgain.Source != policy.Source || policyAgain.LegacyDigest != policy.LegacyDigest ||
		!equalStrings(policyAgain.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("policy after the retarget: %+v, %v; want %+v", policyAgain, err, policy)
	}

	// A permitted read tool must still read the bound workspace: selection follows the same root as
	// trust and policy, so a tool the bound workspace disables is not offered.
	provider := &toolWireProvider{responses: []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r1", Name: "read_file",
			Arguments: json.RawMessage(`{"path":"marker.txt"}`)}}}, FinishReason: "tool_calls"},
		{Message: protocol.Message{Content: "finished"}, FinishReason: "stop"},
	}}
	result, err := engine.runAgentWith(ctx, session.ID, provider, AgentOptions{Policy: "workspace", MaxSteps: 3})
	if err != nil || result.Status != "completed" {
		t.Fatalf("read through the bound workspace: status=%q err=%v", result.Status, err)
	}
	names := offeredToolNames(provider.first())
	if !toolPolicyOffers(names, "read_file") {
		t.Fatal("read_file was not offered")
	}
	if toolPolicyOffers(names, "write_file") {
		t.Error("a tool the bound workspace disables was offered after the alias retargeted")
	}
	if content := toolResultContent(t, engine, session.ID, "r1"); !strings.Contains(content, "bound workspace") {
		t.Fatalf("read_file after the retarget returned %q, not the bound workspace", content)
	}
}

// An explicit Options.RepoDir stays in the directory named at Open, even when its path
// also uses the original workspace alias.
func TestExplicitStateDirectoryKeepsTheCanonicalWorkspaceAfterAnAliasRetarget(t *testing.T) {
	isolatedState(t)
	root := physical(t, t.TempDir())
	bound := filepath.Join(root, "bound")
	if err := os.MkdirAll(bound, 0o755); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(root, "decoy")
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bound, "marker.txt"), "bound workspace\n")
	stateDir := filepath.Join(bound, "explicit-state")
	alias := symlinkDir(t, bound)

	engine, err := Open(Options{Workspace: alias, RepoDir: filepath.Join(alias, "explicit-state")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()

	info := engine.StateInfo()
	if info.Mode != StateExternal || info.Path != stateDir || info.Workspace != bound || engine.workspace != bound {
		t.Fatalf("explicit state through the alias: %+v, engine workspace %q", info, engine.workspace)
	}
	if marker, err := engine.ReadWorkspaceFile(ctx, "marker.txt"); err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("read through the explicit state: %+v, %v", marker, err)
	}

	retargetDir(t, alias, decoy)
	if engine.StateInfo() != info || engine.workspace != bound {
		t.Fatalf("explicit state changed with the alias: %+v, workspace %q", engine.StateInfo(), engine.workspace)
	}
	if marker, err := engine.ReadWorkspaceFile(ctx, "marker.txt"); err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("read after the retarget through the explicit state: %+v, %v", marker, err)
	}
	if _, err := os.Stat(filepath.Join(decoy, "explicit-state")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state appeared in the replacement workspace: %v", err)
	}
}

// A legacy database left in the workspace opens in place, stays bound to the canonical workspace
// through an alias and a retarget, and reopens unchanged at its canonical path.
func TestLegacyStateThroughAnAliasStaysBoundToItsCanonicalWorkspace(t *testing.T) {
	isolatedState(t)
	root := physical(t, t.TempDir())
	bound := filepath.Join(root, "bound")
	if err := os.MkdirAll(bound, 0o755); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(root, "decoy")
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := legacyState(t, bound, "legacy history")
	writeFile(t, filepath.Join(bound, "marker.txt"), "bound workspace\n")
	alias := symlinkDir(t, bound)

	engine, err := Open(Options{Workspace: alias})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	info := engine.StateInfo()
	if info.Mode != StateLegacy || info.Path != legacy || info.Workspace != bound {
		t.Fatalf("legacy state through the alias: %+v, want legacy at %s bound to %s", info, legacy, bound)
	}
	if goals := sessionGoals(t, engine); len(goals) != 1 || goals[0] != "legacy history" {
		t.Fatalf("legacy sessions through the alias: %v", goals)
	}
	retargetDir(t, alias, decoy)
	if engine.StateInfo() != info {
		t.Fatalf("legacy state drifted with the alias: %+v, want %+v", engine.StateInfo(), info)
	}
	if marker, err := engine.ReadWorkspaceFile(ctx, "marker.txt"); err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("read after the retarget: %+v, %v", marker, err)
	}
	if _, err := engine.ReadWorkspaceFile(ctx, filepath.Join(legacyDirName, stateDBFile)); !errors.Is(err, ErrProtectedPath) {
		t.Fatalf("legacy database after the retarget: %v, want ErrProtectedPath", err)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}

	// The alias still names the decoy; the canonical path reopens the same immutable legacy state.
	reopened, err := Open(Options{Workspace: bound})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	if info := reopened.StateInfo(); info.Mode != StateLegacy || info.Path != legacy || info.Workspace != bound {
		t.Fatalf("reopened legacy state: %+v", info)
	}
	if goals := sessionGoals(t, reopened); len(goals) != 1 || goals[0] != "legacy history" {
		t.Fatalf("reopened legacy sessions: %v", goals)
	}
	if marker, err := reopened.ReadWorkspaceFile(ctx, "marker.txt"); err != nil || marker.Content != "bound workspace\n" {
		t.Fatalf("reopened read: %+v, %v", marker, err)
	}
}

// The managed worktree root and the default checkout ride the canonical workspace. A persisted worktree
// binding is not rewritten by a retarget; it reopens by the same path and stays usable.
func TestCanonicalWorktreeRootKeepsTheBoundCheckoutAfterAnAliasRetarget(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	isolatedState(t)
	root := physical(t, t.TempDir())
	bound := filepath.Join(root, "bound")
	if err := os.MkdirAll(bound, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, bound)
	decoy := filepath.Join(root, "decoy")
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := symlinkDir(t, bound)

	engine, err := Open(Options{Workspace: alias})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()

	wantRoot := filepath.Join(filepath.Dir(bound), "."+filepath.Base(bound)+".lumencortex-worktrees")
	if engine.workspace != bound || engine.worktreeRoot != wantRoot {
		t.Fatalf("worktree root through the alias: workspace %q root %q, want %q/%q", engine.workspace, engine.worktreeRoot, bound, wantRoot)
	}
	session := newTestSession(t, engine, "isolated checkout")
	identity, err := engine.AttachWorktree(ctx, session.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Kind != RuntimeWorktree || filepath.Dir(identity.Path) != wantRoot {
		t.Fatalf("attached worktree %+v, want a directory directly under %q", identity, wantRoot)
	}
	writeFile(t, filepath.Join(identity.Path, "README.md"), "worktree view\n")
	if got, err := engine.SessionReadWorkspaceFile(ctx, session.ID, "README.md"); err != nil || got.Content != "worktree view\n" {
		t.Fatalf("worktree read before the retarget: %+v, %v", got, err)
	}
	local := newTestSession(t, engine, "local checkout")

	retargetDir(t, alias, decoy)

	// Asserted before any read: the persisted binding and the resource root did not move.
	if engine.workspace != bound || engine.worktreeRoot != wantRoot {
		t.Fatalf("worktree resources drifted after the alias changed: workspace %q root %q", engine.workspace, engine.worktreeRoot)
	}
	persisted, err := engine.SessionRuntime(ctx, session.ID)
	if err != nil || persisted != identity {
		t.Fatalf("persisted worktree binding after the retarget: %+v, %v; want %+v", persisted, err, identity)
	}
	if got, err := engine.SessionReadWorkspaceFile(ctx, session.ID, "README.md"); err != nil || got.Content != "worktree view\n" {
		t.Fatalf("worktree read after the retarget: %+v, %v", got, err)
	}
	if got, err := engine.ReadWorkspaceFile(ctx, "README.md"); err != nil || got.Content != "base\n" {
		t.Fatalf("main checkout after the retarget: %+v, %v", got, err)
	}
	if localNow, err := engine.SessionRuntime(ctx, local.ID); err != nil || localNow.Kind != RuntimeLocal || localNow.Path != bound {
		t.Fatalf("local checkout after the retarget: %+v, %v; want local %q", localNow, err, bound)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen the existing binding while the original Workspace alias names the decoy.
	reopened, err := Open(Options{Workspace: bound})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	if reopened.workspace != bound || reopened.worktreeRoot != wantRoot {
		t.Fatalf("reopened worktree root: workspace %q root %q", reopened.workspace, reopened.worktreeRoot)
	}
	again, err := reopened.SessionRuntime(ctx, session.ID)
	if err != nil || again != identity {
		t.Fatalf("reopened worktree binding: %+v, %v; want the unchanged %+v", again, err, identity)
	}
	if got, err := reopened.SessionReadWorkspaceFile(ctx, session.ID, "README.md"); err != nil || got.Content != "worktree view\n" {
		t.Fatalf("reopened worktree read: %+v, %v", got, err)
	}
}

// A binding persisted by an older build can spell the managed worktree through an alias. It is
// accepted only as the same canonical directory under the managed root, is not rewritten or moved,
// and stays usable in place; an alias that resolves outside the managed root is still refused.
func TestPersistedWorktreeSpellingThroughAnAliasStaysUsable(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	isolatedState(t)
	root := physical(t, t.TempDir())
	bound := filepath.Join(root, "bound")
	if err := os.MkdirAll(bound, 0o755); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, bound)

	engine, err := Open(Options{Workspace: bound})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	ctx := context.Background()
	handle := newTestSession(t, engine, "legacy spelling")
	identity, err := engine.AttachWorktree(ctx, handle.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(identity.Path, "README.md"), "legacy worktree view\n")

	// The fixture: a persisted row that names the same directory through a symlinked parent.
	spelledRoot := filepath.Join(root, "legacy-worktrees")
	if err := os.Symlink(filepath.Dir(identity.Path), spelledRoot); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	legacy := identity
	legacy.Path = filepath.Join(spelledRoot, filepath.Base(identity.Path))
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.store.SetCoreMetadataKey(ctx, handle.ID, session.MetadataKeyRuntime, raw); err != nil {
		t.Fatal(err)
	}

	got, err := engine.SessionRuntime(ctx, handle.ID)
	if err != nil || got != legacy {
		t.Fatalf("persisted legacy spelling: %+v, %v; want the unchanged %+v", got, err, legacy)
	}
	if read, err := engine.SessionReadWorkspaceFile(ctx, handle.ID, "README.md"); err != nil || read.Content != "legacy worktree view\n" {
		t.Fatalf("read through the persisted spelling: %+v, %v", read, err)
	}
	row, err := engine.store.Get(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(row.Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	storedRaw, err := json.Marshal(metadata[session.MetadataKeyRuntime])
	if err != nil {
		t.Fatal(err)
	}
	var stored SessionRuntime
	if err := json.Unmarshal(storedRaw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Path != legacy.Path {
		t.Fatalf("the persisted spelling was rewritten to %q, want %q", stored.Path, legacy.Path)
	}

	// An alias of the managed path is fine; one resolving anywhere else is not.
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(filepath.Join(outside, "worktree"), 0o755); err != nil {
		t.Fatal(err)
	}
	outsideLink := filepath.Join(root, "outside-link")
	if err := os.Symlink(outside, outsideLink); err != nil {
		t.Fatal(err)
	}
	if err := engine.validateManagedWorktreePath(filepath.Join(outsideLink, "worktree")); err == nil {
		t.Fatal("an alias resolving outside the managed root was accepted")
	}

	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: bound})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	if again, err := reopened.SessionRuntime(ctx, handle.ID); err != nil || again != legacy {
		t.Fatalf("reopened persisted spelling: %+v, %v; want %+v", again, err, legacy)
	}
	if read, err := reopened.SessionReadWorkspaceFile(ctx, handle.ID, "README.md"); err != nil || read.Content != "legacy worktree view\n" {
		t.Fatalf("reopened read through the persisted spelling: %+v, %v", read, err)
	}
	in, err := reopened.InspectSessionWorktree(ctx, handle.ID)
	if err != nil || in.Role != WorktreeOwner || !in.Registered || in.Path != legacy.Path {
		t.Fatalf("historical worktree did not retain ownership: %+v, %v", in, err)
	}
	_, lease, err := reopened.leaseWorkspace(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherLease, err := reopened.acquireWorktreeLease(identity.Path, true)
	if !errors.Is(err, ErrWorktreeBusy) {
		_ = otherLease.Release()
		_ = lease.Release()
		t.Fatalf("canonical spelling bypassed the historical binding's lease: %v", err)
	}
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	job := session.Job{ID: "job_old_workspace_spelling", Kind: "shell", Source: session.JobSourceHost,
		SessionID: handle.ID, Workspace: identity.Path, Command: "fixture-not-executed", State: session.JobQueued,
		RunnerID: "legacy-worktree-fixture", RunnerPID: os.Getpid(), CreatedAt: time.Now().UTC()}
	if err := reopened.store.InsertJob(ctx, job, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{Discard: &WorktreeDiscard{
		ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest,
	}}); !errors.Is(err, ErrWorktreeBusy) {
		t.Fatalf("worktree with a job under a different spelling: %v", err)
	}
	if _, err := reopened.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{Discard: &WorktreeDiscard{
		ExpectHead: in.Head, ExpectStatusDigest: in.StatusDigest,
	}}); !errors.Is(err, ErrWorktreeAutoMoveUnsupported) {
		t.Fatalf("historical worktree over existing dir: %v, want ErrWorktreeAutoMoveUnsupported", err)
	}
	gitIn(t, reopened.workspace, "worktree", "remove", "--force", identity.Path)
	inGone, err := reopened.InspectSessionWorktree(ctx, handle.ID)
	if err != nil {
		t.Fatal(err)
	}
	result, err := reopened.RemoveSessionWorktree(ctx, handle.ID, WorktreeCleanup{Discard: &WorktreeDiscard{
		ExpectHead: inGone.Head, ExpectStatusDigest: inGone.StatusDigest,
	}})
	if err != nil || result.DirectoryRemoved || !result.BranchDeleted || result.Path != legacy.Path || pathExists(identity.Path) {
		t.Fatalf("historical worktree did not clean up after local disposal: %+v, %v", result, err)
	}
}
