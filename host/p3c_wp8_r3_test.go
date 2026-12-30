package host_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func wp8R3Harness(t *testing.T, git bool) *harness {
	t.Helper()
	return newHarness(t, nil, harnessOptions{trusted: true, git: git, grants: hostapi.SupportedCapabilities()})
}

func TestWP8R301HostGitSymlinkPermissionDenied(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	if err := os.Symlink(filepath.Join(".git", "config"), filepath.Join(h.workspace, "git-config-link")); err != nil {
		t.Fatal(err)
	}
	sess := h.session("wp8 r3 read scope")
	sessionScope := h.client.Session(sess.SessionID)
	for _, method := range []string{"read", "revision", "editDiff"} {
		var err error
		switch method {
		case "read":
			_, err = h.client.WP8ReadScoped(ctx, hostapi.WP8ReadScopedRequest{Scope: sessionScope, Path: "git-config-link"})
		case "revision":
			_, err = h.client.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: h.client.Workspace(), Path: "git-config-link"})
		case "editDiff":
			_, err = h.client.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: h.client.Workspace(), Path: "git-config-link"})
		}
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("%s through .git symlink = %v, want PERMISSION_DENIED", method, err)
		}
		if err != nil && strings.Contains(err.Error(), h.workspace) {
			t.Fatalf("%s disclosed physical path: %v", method, err)
		}
	}
	if err := os.Symlink(".git", filepath.Join(h.workspace, "leak")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"leak/config", "sub/.GiT/config", "sub/.LuMeNcOrTeX/state"} {
		if _, err := h.client.WP8ReadScoped(ctx, hostapi.WP8ReadScopedRequest{Scope: sessionScope, Path: path}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("read %q = %v, want PERMISSION_DENIED", path, err)
		}
		if _, err := h.client.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: h.client.Workspace(), Path: path}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("revision %q = %v, want PERMISSION_DENIED", path, err)
		}
		if _, err := h.client.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: h.client.Workspace(), Path: path}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("editDiff %q = %v, want PERMISSION_DENIED", path, err)
		}
		if _, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "list", Path: path}); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("inventory %q = %v, want PERMISSION_DENIED", path, err)
		}
	}
}

func TestGitHistoryAdmissionAndProjection(t *testing.T) {
	ctx := t.Context()
	h := wp8R3Harness(t, true)
	const secret = "sk-abcdefghijklmnopqrstuvwxy"
	runGitHostTest(t, h.workspace, "commit", "--allow-empty", "-m", "fix "+secret, "-m", "body "+h.workspace)
	scope := h.client.Session(h.session("history").SessionID)
	req := hostapi.GitHistoryRequest{Scope: scope, Limit: 1}
	got, err := h.client.GitHistory(ctx, req)
	if err != nil || len(got.Commits) != 1 || strings.Contains(got.Commits[0].Subject, secret) || !strings.HasPrefix(got.Commits[0].Subject, "fix ") {
		t.Fatalf("history: %+v, %v", got, err)
	}
	detail := hostapi.GitCommitDetailRequest{Scope: scope, Hash: got.Commits[0].Hash}
	v, err := h.client.GitCommitDetail(ctx, detail)
	if err != nil || v.Hash != detail.Hash || v.Body != "body [local]" || v.Files == nil {
		t.Fatalf("detail: %+v, %v", v, err)
	}
	for _, ref := range []string{"--all", "HEAD~1", "refs/heads/a..b", "refs/archive/private"} {
		if _, err := h.client.GitHistory(ctx, hostapi.GitHistoryRequest{Scope: scope, Ref: ref, Limit: 2}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("ref %q: %v", ref, err)
		}
	}
	for _, drop := range []string{hostapi.CapGitHistory, hostapi.CapFilesRead, hostapi.CapWP8GitStatus, hostapi.CapSessionsRead} {
		var grants []string
		for _, cap := range hostapi.SupportedCapabilities() {
			if cap != drop {
				grants = append(grants, cap)
			}
		}
		h.server.SetGrants(grants)
		if _, err := h.client.GitHistory(ctx, req); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("history without %s: %v", drop, err)
		}
		if _, err := h.client.GitCommitDetail(ctx, detail); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("detail without %s: %v", drop, err)
		}
	}
	untrusted := newHarness(t, nil, harnessOptions{git: true, grants: hostapi.SupportedCapabilities()})
	if _, err := untrusted.client.GitHistory(ctx, hostapi.GitHistoryRequest{Scope: untrusted.client.Workspace(), Limit: 2}); hostapi.CodeOf(err) != hostapi.CodeWorkspaceUntrusted {
		t.Fatalf("untrusted history: %v", err)
	}
}

func TestWP8R302HostNonGitNotSupported(t *testing.T) {
	h := wp8R3Harness(t, false)
	ctx := context.Background()
	if _, err := h.client.WP8GitStatus(ctx, hostapi.WP8GitStatusRequest{Scope: h.client.Workspace()}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("non-git status = %v, want NOT_SUPPORTED", err)
	}
	if _, err := h.client.WP8GitPatch(ctx, hostapi.WP8GitPatchRequest{Scope: h.client.Workspace()}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("non-git patch = %v, want NOT_SUPPORTED", err)
	}
}

func TestWP8R308HostDirectoryAndNULPatch(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	if err := os.Mkdir(filepath.Join(h.workspace, "plain-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.WP8FilesRevision(ctx, hostapi.WP8FilesRevisionRequest{Scope: h.client.Workspace(), Path: "plain-dir"}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("directory revision = %v, want INVALID_ARGUMENT", err)
	}

	written, err := h.engine.WriteWorkspaceFileCAS(ctx, runtime.WriteWorkspaceFileRequest{Principal: "operator", Path: "target", Content: "text\n", CreateIfMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.workspace, "target"), []byte{'t', 'e', 'x', 't', 0, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.WP8FilesEditDiff(ctx, hostapi.WP8FilesEditDiffRequest{Scope: h.client.Workspace(), Path: "target", BeforeRev: written.Revision}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("NUL patch = %v, want NOT_SUPPORTED", err)
	}
}

func TestWP8R318InventoryStatusPaginationAndPatchBytes(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(h.workspace, "real", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.workspace, "real", "sub", "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(h.workspace, "linked-root")); err != nil {
		t.Fatal(err)
	}
	found, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "find", Path: "linked-root", Query: "linked-root/sub/*.txt"})
	if err != nil || len(found.Items) != 1 || found.Items[0].Path != "linked-root/sub/a.txt" {
		t.Fatalf("slash glob through safe symlink root: %+v err=%v", found, err)
	}
	if _, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "list", Path: "README.md"}); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("list regular file = %v, want INVALID_ARGUMENT", err)
	}

	for _, name := range []string{"s1.txt", "s2.txt"} {
		if err := os.WriteFile(filepath.Join(h.workspace, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p1, err := h.client.WP8GitStatus(ctx, hostapi.WP8GitStatusRequest{Scope: h.client.Workspace(), Limit: 1})
	if err != nil || !p1.HasMore || p1.Next == "" {
		t.Fatalf("page1: %+v err=%v", p1, err)
	}
	page := p1
	for i := 0; page.HasMore && i < 10; i++ {
		page, err = h.client.WP8GitStatus(ctx, hostapi.WP8GitStatusRequest{Scope: h.client.Workspace(), Limit: 1, Cursor: page.Next})
		if err != nil {
			t.Fatalf("status page %d: %v", i+2, err)
		}
	}
	if page.HasMore || !page.Complete {
		t.Fatalf("final untruncated page: %+v", page)
	}

	// A reason-only snapshot drift is cursor expiration, not a scope mismatch. real/sub
	// holds two ordinary files plus one withheld protected link; removing the link leaves
	// the visible enumeration identical while the reason clears.
	if err := os.WriteFile(filepath.Join(h.workspace, "real", "sub", "b.txt"), []byte("beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", ".git", "config"), filepath.Join(h.workspace, "real", "sub", "drift-git-link")); err != nil {
		t.Fatal(err)
	}
	first, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "list", Path: "real/sub", Limit: 1})
	if err != nil || first.Next == "" || first.IncompleteReason != "entries_withheld" {
		t.Fatalf("first drift inventory page: %+v err=%v", first, err)
	}
	if err := os.Remove(filepath.Join(h.workspace, "real", "sub", "drift-git-link")); err != nil {
		t.Fatal(err)
	}
	fresh, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "list", Path: "real/sub"})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.IncompleteReason != "" {
		t.Fatalf("reason did not clear after link removal: %+v", fresh)
	}
	names := make([]string, 0, len(fresh.Items))
	for _, item := range fresh.Items {
		names = append(names, item.Path)
	}
	if strings.Join(names, ",") != "real/sub/a.txt,real/sub/b.txt" {
		t.Fatalf("visible enumeration changed beyond withheld link: %v", names)
	}
	if _, err := h.client.WP8FilesInventory(ctx, hostapi.WP8FilesInventoryRequest{Scope: h.client.Workspace(), Operation: "list", Path: "real/sub", Limit: 1, Cursor: first.Next}); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("reason-only drift = %v, want CURSOR_EXPIRED", err)
	}

	large := strings.Repeat("x12345\n", 80000)
	if err := os.WriteFile(filepath.Join(h.workspace, "README.md"), []byte("base\n"+large), 0o644); err != nil {
		t.Fatal(err)
	}
	patch, err := h.client.WP8GitPatch(ctx, hostapi.WP8GitPatchRequest{Scope: h.client.Workspace(), Path: "README.md"})
	if err != nil {
		t.Fatal(err)
	}
	if patch.Content != "" || !patch.Truncated {
		t.Fatalf("oversized patch was not omitted as truncated: content=%d truncated=%v err=%v", len(patch.Content), patch.Truncated, err)
	}
	if patch.Bytes != 0 {
		t.Fatalf("omitted patch retained non-zero Bytes: %+v", patch)
	}
}
