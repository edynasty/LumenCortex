package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestHostFilesInventoryPagesAndReportsIncomplete(t *testing.T) {
	r, root := openHostRuntime(t)
	ctx := context.Background()
	const total = 203
	dir := filepath.Join(root, "src")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range total {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("%03d.txt", i)), "a marker\n")
	}
	listing, err := r.ListDir(ctx, "src")
	if err != nil || listing.Path != "src" || listing.Truncated || len(listing.Entries) != total {
		t.Fatalf("listing: path=%q count=%d truncated=%t err=%v", listing.Path, len(listing.Entries), listing.Truncated, err)
	}
	if last := listing.Entries[total-1]; last.Name != "202.txt" || last.Path != "src/202.txt" || last.Size != 9 || last.Kind != "file" {
		t.Fatalf("last entry = %+v", last)
	}
	// A cap inside the second page must not change the page size (the cursor binds it).
	found, err := r.FindFiles(ctx, "*.txt", "src", total-1)
	if err != nil || len(found.Paths) != total-1 || found.Paths[total-2] != "src/201.txt" || !found.Truncated {
		t.Fatalf("find: count=%d truncated=%t err=%v", len(found.Paths), found.Truncated, err)
	}
	search, err := r.SearchText(ctx, "marker", "src", total)
	if err != nil || len(search.Matches) != total || search.Truncated || search.Engine != "go" {
		t.Fatalf("search: count=%d truncated=%t engine=%q err=%v", len(search.Matches), search.Truncated, search.Engine, err)
	}
	if last := search.Matches[total-1]; last.Path != "src/202.txt" || last.Line != 1 || last.Column != 3 || last.Text != "a marker" {
		t.Fatalf("last match = %+v", last)
	}
	// Core skips over-budget files even when its returned page has no continuation.
	writeFile(t, filepath.Join(dir, "oversized.txt"), strings.Repeat("z", (128<<10)+1)+"hidden marker")
	search, err = r.SearchText(ctx, "hidden marker", "src", 1)
	if err != nil || len(search.Matches) != 0 || !search.Truncated {
		t.Fatalf("search with skipped file = %+v, err=%v", search, err)
	}
}

func TestHostFilesInventoryScopesSessionAndRefusesWithoutGrant(t *testing.T) {
	r, _ := worktreeRuntime(t)
	ctx := context.Background()
	session, tree := worktreeSession(t, r, "read only from this checkout")
	writeFile(t, filepath.Join(tree.Path, "session-only.txt"), "session marker\n")
	listing, err := r.SessionListDir(ctx, session.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, entry := range listing.Entries {
		listed = listed || entry.Path == "session-only.txt"
	}
	if !listed {
		t.Fatalf("worktree listing has no session-only file: %+v", listing)
	}
	found, err := r.SessionFindFiles(ctx, session.ID, "session-only.txt", "", 10)
	if err != nil || len(found.Paths) != 1 || found.Paths[0] != "session-only.txt" {
		t.Fatalf("worktree find = %+v, err=%v", found, err)
	}
	matches, err := r.SessionSearchText(ctx, session.ID, "session marker", "", 10)
	if err != nil || len(matches.Matches) != 1 || matches.Matches[0].Path != "session-only.txt" {
		t.Fatalf("worktree search = %+v, err=%v", matches, err)
	}

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapFilesRead})
	defer r.host.embedded.SetGrants(nil)
	list, err := r.ListDir(ctx, "")
	assertFileHostRefusal(t, err, len(list.Entries) != 0)
	list, err = r.SessionListDir(ctx, session.ID, "")
	assertFileHostRefusal(t, err, len(list.Entries) != 0)
	paths, err := r.FindFiles(ctx, "README.md", "", 10)
	assertFileHostRefusal(t, err, len(paths.Paths) != 0)
	paths, err = r.SessionFindFiles(ctx, session.ID, "session-only.txt", "", 10)
	assertFileHostRefusal(t, err, len(paths.Paths) != 0)
	search, err := r.SearchText(ctx, "readme", "", 10)
	assertFileHostRefusal(t, err, len(search.Matches) != 0)
	search, err = r.SessionSearchText(ctx, session.ID, "session marker", "", 10)
	assertFileHostRefusal(t, err, len(search.Matches) != 0)
}

func TestHostSessionFileReadRefusesWithoutScopedGrant(t *testing.T) {
	r, root := openHostRuntime(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(root, "file.txt"), "sensitive without the scoped grant\n")
	session, err := r.CreateSession(ctx, "read a file")
	if err != nil {
		t.Fatal(err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapFilesRead})
	defer r.host.embedded.SetGrants(nil)
	read, err := r.SessionReadWorkspaceFile(ctx, session.ID, "file.txt")
	if err != nil || read.Problem != FileRefused || read.File != nil || read.Size != 0 {
		t.Fatalf("scoped read returned %+v, err=%v", read, err)
	}
}

func TestHostFileRevisionAndEditDiffRefuseWithoutGrants(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	const path = "file.txt"
	client := r.host.client
	written, err := client.WriteFileCAS(ctx, hostapi.WriteFileCASRequest{Scope: client.Workspace(), Path: path, Content: "changed line\n", CreateIfMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	file, err := r.ReadWorkspaceFile(ctx, path)
	if err != nil || file.File == nil {
		t.Fatalf("read = %+v, err=%v", file, err)
	}
	rev, err := r.FileRevision(ctx, path)
	if err != nil || rev != file.File.Revision || rev == "" {
		t.Fatalf("revision = %q, err=%v", rev, err)
	}
	patch, err := r.EditDiff(ctx, path, "", written.Revision)
	if err != nil || !strings.Contains(patch, "+changed line") {
		t.Fatalf("patch=%q, err=%v", patch, err)
	}
	patch, err = r.EditDiff(ctx, path, "absent-revision", "")
	hostErr, ok := hostapi.AsError(err)
	var details struct{ Reason string }
	if patch != "" || !ok || hostErr.Code != hostapi.CodePreconditionFailed || json.Unmarshal(hostErr.Details, &details) != nil || details.Reason != "unknown_rev" {
		t.Fatalf("patch=%q, unknown revision error=%#v", patch, hostErr)
	}

	r.host.embedded.SetGrants([]string{hostapi.CapFilesRead})
	defer r.host.embedded.SetGrants(nil)
	rev, err = r.FileRevision(ctx, path)
	assertFileHostRefusal(t, err, rev != "")
	patch, err = r.EditDiff(ctx, path, "", "")
	assertFileHostRefusal(t, err, patch != "")
}

func TestHostReleaseWriteLeaseByID(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	owner, err := r.CreateSession(ctx, "own the lease")
	if err != nil {
		t.Fatal(err)
	}
	client := r.host.client
	acquire := func(path string) hostapi.WriteFileLeaseView {
		t.Helper()
		lease, err := client.AcquireWriteFileLease(ctx, hostapi.WriteFileLeaseAcquireRequest{Scope: client.Session(owner.ID), Path: path})
		if err != nil || lease.LeaseID == "" {
			t.Fatalf("acquire = %+v, err=%v", lease, err)
		}
		return lease
	}
	target := acquire("target.txt")
	other := acquire("other.txt")
	req := ReleaseWriteLeaseRequest{SessionID: owner.ID, LeaseID: target.LeaseID}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	defer r.host.embedded.SetGrants(nil)
	assertFileHostRefusal(t, r.ReleaseWriteLease(ctx, req), false)
	r.host.embedded.SetGrants(nil)
	if lease := acquire("target.txt"); lease.LeaseID != target.LeaseID {
		t.Fatalf("refused release dropped the target lease: old=%q current=%q", target.LeaseID, lease.LeaseID)
	}
	if err := r.ReleaseWriteLease(ctx, req); err != nil {
		t.Fatal(err)
	}
	if lease := acquire("target.txt"); lease.LeaseID == target.LeaseID {
		t.Fatal("target lease is still held after release")
	}
	if lease := acquire("other.txt"); lease.LeaseID != other.LeaseID {
		t.Fatal("release affected an unrelated lease")
	}
}

func assertFileHostRefusal(t *testing.T, err error, leaked bool) {
	t.Helper()
	if leaked || hostCode(err) != hostapi.CodePermissionDenied {
		t.Fatalf("want Host refusal without data: leaked=%t err=%v", leaked, err)
	}
}
