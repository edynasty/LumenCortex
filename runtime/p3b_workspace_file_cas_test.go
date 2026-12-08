package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

func TestP3BWriteWorkspaceFileCASCoreLifecycleAndEncoding(t *testing.T) {
	ws := t.TempDir()
	eng, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	// 1. Absent file without CreateIfMissing returns CodeNotFound (distinct from empty file).
	_, err = eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "note.txt",
		Content:          "hello\n",
		ExpectedRevision: editing.RevOf(nil),
	})
	if editing.CodeOf(err) != editing.CodeNotFound {
		t.Fatalf("absent file without createIfMissing: got %v, want code %s", err, editing.CodeNotFound)
	}

	// 2. Blind overwrite without expectedRevision refused.
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal: "alice",
		Path:      "note.txt",
		Content:   "hello\n",
	}); !errors.Is(err, ErrInvalidHostWriteRequest) {
		t.Fatalf("blind overwrite must fail with ErrInvalidHostWriteRequest, got %v", err)
	}

	// 3. CreateIfMissing + ExpectedRevision refused.
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "note.txt",
		Content:          "hello\n",
		CreateIfMissing:  true,
		ExpectedRevision: editing.RevOf(nil),
	}); !errors.Is(err, ErrInvalidHostWriteRequest) {
		t.Fatalf("createIfMissing with expectedRevision must fail, got %v", err)
	}

	// 4. Explicit create with BOM=true, EOL=crlf, multibyte UTF-8.
	wantBOM := true
	created, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:       "alice",
		Path:            "sub/note.txt",
		Content:         "你好\nworld\n",
		CreateIfMissing: true,
		BOM:             &wantBOM,
		EOL:             "crlf",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if !created.Created || !created.Changed || !created.BOM || created.EOL != "crlf" || created.Path != "sub/note.txt" {
		t.Fatalf("unexpected create result: %+v", created)
	}
	diskBytes, err := os.ReadFile(filepath.Join(ws, "sub", "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	expectedDisk := append([]byte("\xef\xbb\xbf"), []byte("你好\r\nworld\r\n")...)
	if !bytes.Equal(diskBytes, expectedDisk) {
		t.Fatalf("disk bytes mismatch: got %q want %q", diskBytes, expectedDisk)
	}
	readBack, err := eng.ReadWorkspaceFile(ctx, "sub/note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if readBack.Revision != created.Revision || !readBack.BOM || readBack.EOL != "crlf" || readBack.Content != "你好\r\nworld\r\n" {
		t.Fatalf("ReadWorkspaceFile round-trip mismatch: %+v vs %+v", readBack, created)
	}

	// 5. CreateIfMissing on existing file fails with CodeExists.
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:       "alice",
		Path:            "sub/note.txt",
		Content:         "again\n",
		CreateIfMissing: true,
	}); editing.CodeOf(err) != editing.CodeExists {
		t.Fatalf("create existing: got %v, want code %s", err, editing.CodeExists)
	}

	// 6. Update with BOM=nil preserves existing BOM; stale revision rejected.
	updated, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "sub/note.txt",
		Content:          "第二版\nline2\n",
		ExpectedRevision: created.Revision,
		EOL:              "lf",
	})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if !updated.BOM || updated.EOL != "lf" || updated.PreviousRevision != created.Revision || updated.Revision == created.Revision {
		t.Fatalf("unexpected update result: %+v", updated)
	}
	_, err = eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "sub/note.txt",
		Content:          "stale\n",
		ExpectedRevision: created.Revision,
	})
	editErr, ok := editing.AsError(err)
	if !ok || editErr.Code != editing.CodeStale || editErr.CurrentRev != updated.Revision {
		t.Fatalf("stale write must report CodeStale with current rev %q, got %v", updated.Revision, err)
	}

	// 7. Binary content and binary target refused.
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "sub/note.txt",
		Content:          "bad\x00bytes",
		ExpectedRevision: updated.Revision,
	}); !errors.Is(err, ErrFileBinary) {
		t.Fatalf("NUL content must fail with ErrFileBinary, got %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "bin.dat"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "bin.dat",
		Content:          "text",
		ExpectedRevision: editing.RevOf([]byte{0x00, 0x01, 0x02}),
	}); !errors.Is(err, ErrFileBinary) {
		t.Fatalf("binary target must fail with ErrFileBinary, got %v", err)
	}

	// 8. Oversized payload refused.
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "sub/note.txt",
		Content:          strings.Repeat("a", editing.MaxFileBytes+1),
		ExpectedRevision: updated.Revision,
	}); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("oversized write must fail with ErrFileTooLarge, got %v", err)
	}

	// 9. Path escape, symlink escape, and protected state refused.
	outside := filepath.Join(t.TempDir(), "escape.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "escape.txt",
		Content:          "pwn\n",
		ExpectedRevision: editing.RevOf([]byte("secret\n")),
	}); !errors.Is(err, toolset.ErrPathEscape) {
		t.Fatalf("symlink escape must fail with ErrPathEscape, got %v", err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:       "alice",
		Path:            "../escape.txt",
		Content:         "pwn\n",
		CreateIfMissing: true,
	}); !errors.Is(err, toolset.ErrPathEscape) {
		t.Fatalf("parent traversal must fail with ErrPathEscape, got %v", err)
	}
}

func TestP3BWriteLeaseLifecycleHolderIsolationAndConcurrentCAS(t *testing.T) {
	ws := t.TempDir()
	eng, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(ws, "shared.txt"), []byte("v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v0 := editing.RevOf([]byte("v0\n"))

	// Alice acquires lease; Bob cannot acquire, renew, release, or write.
	lease, err := eng.AcquireHostWriteLease(ctx, HostWriteLeaseAcquireRequest{
		Principal:  "alice",
		Path:       "shared.txt",
		TTLSeconds: 60,
	})
	if err != nil {
		t.Fatalf("alice acquire: %v", err)
	}
	if lease.ID == "" || lease.Path != "shared.txt" || lease.Prefix {
		t.Fatalf("unexpected lease: %+v", lease)
	}
	var lc *editing.LeaseConflict
	if _, err := eng.AcquireHostWriteLease(ctx, HostWriteLeaseAcquireRequest{Principal: "bob", Path: "shared.txt"}); !errors.As(err, &lc) {
		t.Fatalf("bob acquire must fail with LeaseConflict, got %v", err)
	}
	if _, err := eng.RenewHostWriteLease(ctx, HostWriteLeaseRenewRequest{Principal: "bob", LeaseID: lease.ID}); !errors.As(err, &lc) {
		t.Fatalf("bob renew must fail with LeaseConflict, got %v", err)
	}
	if _, err := eng.ReleaseHostWriteLease(ctx, HostWriteLeaseReleaseRequest{Principal: "bob", LeaseID: lease.ID}); !errors.As(err, &lc) {
		t.Fatalf("bob release must fail with LeaseConflict, got %v", err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "bob",
		Path:             "shared.txt",
		Content:          "bob\n",
		ExpectedRevision: v0,
	}); editing.CodeOf(err) != editing.CodeLeaseConflict {
		t.Fatalf("bob write under alice lease must fail with CodeLeaseConflict, got %v", err)
	}

	// Alice cannot use lease for a different file (scope mismatch).
	if err := os.WriteFile(filepath.Join(ws, "other.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "other.txt",
		Content:          "y\n",
		ExpectedRevision: editing.RevOf([]byte("x\n")),
		LeaseID:          lease.ID,
	}); editing.CodeOf(err) != editing.CodeLeaseConflict {
		t.Fatalf("scope mismatch must fail with CodeLeaseConflict, got %v", err)
	}

	// Alice renews and writes with exact lease ID.
	renewed, err := eng.RenewHostWriteLease(ctx, HostWriteLeaseRenewRequest{
		Principal:  "alice",
		LeaseID:    lease.ID,
		TTLSeconds: 120,
	})
	if err != nil || renewed.ID != lease.ID || !renewed.ExpiresAt.After(lease.ExpiresAt) {
		t.Fatalf("renew failed: %+v err=%v", renewed, err)
	}
	res, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "shared.txt",
		Content:          "alice-v1\n",
		ExpectedRevision: v0,
		LeaseID:          lease.ID,
	})
	if err != nil {
		t.Fatalf("alice fenced write: %v", err)
	}

	// Release lease (first true, second idempotent false), then writing with old LeaseID fails.
	released, err := eng.ReleaseHostWriteLease(ctx, HostWriteLeaseReleaseRequest{Principal: "alice", LeaseID: lease.ID})
	if err != nil || !released {
		t.Fatalf("first release: released=%v err=%v", released, err)
	}
	releasedAgain, err := eng.ReleaseHostWriteLease(ctx, HostWriteLeaseReleaseRequest{Principal: "alice", LeaseID: lease.ID})
	if err != nil || releasedAgain {
		t.Fatalf("second release: released=%v err=%v", releasedAgain, err)
	}
	if _, err := eng.RenewHostWriteLease(ctx, HostWriteLeaseRenewRequest{Principal: "alice", LeaseID: lease.ID}); !errors.Is(err, editing.ErrLeaseNotFound) {
		t.Fatalf("renew after release must fail with ErrLeaseNotFound, got %v", err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "shared.txt",
		Content:          "alice-v2\n",
		ExpectedRevision: res.Revision,
		LeaseID:          lease.ID,
	}); editing.CodeOf(err) != editing.CodeLeaseConflict {
		t.Fatalf("write with released leaseId must fail with CodeLeaseConflict, got %v", err)
	}

	// Deterministic concurrent CAS race: 8 writers race on the same ExpectedRevision -> exactly 1 wins.
	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	var wins atomic.Int32
	var staleFailures atomic.Int32
	var winnerRev atomic.Value
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			out, werr := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
				Principal:        fmt.Sprintf("worker-%d", id),
				Path:             "shared.txt",
				Content:          fmt.Sprintf("winner-%d\n", id),
				ExpectedRevision: res.Revision,
			})
			if werr == nil {
				wins.Add(1)
				winnerRev.Store(out.Revision)
				return
			}
			code := editing.CodeOf(werr)
			if code == editing.CodeStale || code == editing.CodeConflict || code == editing.CodeConcurrentWrite {
				staleFailures.Add(1)
				return
			}
			t.Errorf("worker %d unexpected error: %v", id, werr)
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 || staleFailures.Load() != workers-1 {
		t.Fatalf("concurrent CAS race: wins=%d stale=%d", wins.Load(), staleFailures.Load())
	}
	finalFile, err := eng.ReadWorkspaceFile(ctx, "shared.txt")
	if err != nil {
		t.Fatal(err)
	}
	if finalFile.Revision != winnerRev.Load().(string) {
		t.Fatalf("final file rev %q != winner rev %q", finalFile.Revision, winnerRev.Load().(string))
	}
}

func TestP3BWriteWorkspaceFileCASUncertainPublication(t *testing.T) {
	ws := t.TempDir()
	eng, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	// 1. Create path: PublishUncertainErr produces CommitStatePublicationUncertain.
	eng.editing.SetPublishFaultHooks(editing.PublishFaultHooks{
		PublishUncertainErr: func(dstPath string) error {
			return errors.New("injected uncertain create publication failure")
		},
	})
	_, err = eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:       "alice",
		Path:            "u-create.txt",
		Content:         "new\n",
		CreateIfMissing: true,
	})
	eng.editing.SetPublishFaultHooks(editing.PublishFaultHooks{})
	var outcomeErr *FileWriteOutcomeError
	if !errors.Is(err, ErrFileWriteOutcomeUnknown) || !errors.As(err, &outcomeErr) {
		t.Fatalf("create uncertain: expected ErrFileWriteOutcomeUnknown, got %v", err)
	}
	if outcomeErr.State != editing.CommitStatePublicationUncertain {
		t.Fatalf("create uncertain: expected CommitStatePublicationUncertain, got %q", outcomeErr.State)
	}

	// 2. Update path: AfterInPlaceWriteClose fails after swap -> DirtyFailure / ErrFileWriteOutcomeUnknown.
	if err := os.WriteFile(filepath.Join(ws, "u-update.txt"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.editing.SetPublishFaultHooks(editing.PublishFaultHooks{
		AfterInPlaceWriteClose: func(dstPath string) error {
			return errors.New("injected post-swap close fault")
		},
	})
	defer eng.editing.SetPublishFaultHooks(editing.PublishFaultHooks{})
	_, err = eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "u-update.txt",
		Content:          "next\n",
		ExpectedRevision: editing.RevOf([]byte("orig\n")),
	})
	var updateErr *FileWriteOutcomeError
	if !errors.Is(err, ErrFileWriteOutcomeUnknown) || !errors.As(err, &updateErr) {
		t.Fatalf("update post-error: expected ErrFileWriteOutcomeUnknown, got %v", err)
	}
	if updateErr.State == editing.CommitStatePrePublishFailure || updateErr.State == editing.CommitStateCommitted {
		t.Fatalf("update post-error: unexpected commit state %q", updateErr.State)
	}
}

func TestP3BSessionIsolatedWorktreeWriteCASAndDiffPair(t *testing.T) {
	root := physical(t, t.TempDir())
	initGitRepo(t, root)

	eng, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	sess, err := eng.NewSession(ctx, SessionOptions{Goal: "p3b worktree isolation"})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := eng.AttachWorktree(ctx, sess.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	// Acquire a host write lease scoped to the session worktree; main workspace remains free.
	lease, err := eng.AcquireHostWriteLease(ctx, HostWriteLeaseAcquireRequest{
		Principal: "alice",
		SessionID: sess.ID,
		Path:      "README.md",
	})
	if err != nil {
		t.Fatalf("session lease acquire: %v", err)
	}
	if lease.Path != "README.md" {
		t.Fatalf("session lease path leaked non-relative value: %q", lease.Path)
	}

	// Another principal CANNOT acquire or write to the same session worktree file.
	var lc *editing.LeaseConflict
	if _, err := eng.AcquireHostWriteLease(ctx, HostWriteLeaseAcquireRequest{
		Principal: "bob",
		SessionID: sess.ID,
		Path:      "README.md",
	}); !errors.As(err, &lc) {
		t.Fatalf("bob session lease acquire: got %v, want *editing.LeaseConflict", err)
	}

	// Main workspace write by bob succeeds without conflicting with the isolated worktree lease!
	baseRev := editing.RevOf([]byte("base\n"))
	mainWrite, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "bob",
		Path:             "README.md",
		Content:          "main-only\n",
		ExpectedRevision: baseRev,
	})
	if err != nil {
		t.Fatalf("main workspace write should be isolated from session worktree lease: %v", err)
	}

	// Session worktree write by alice updates ONLY the worktree copy.
	sessWrite, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		SessionID:        sess.ID,
		Path:             "README.md",
		Content:          "worktree-only\n",
		ExpectedRevision: baseRev,
		LeaseID:          lease.ID,
	})
	if err != nil {
		t.Fatalf("session worktree write: %v", err)
	}

	// Verify physical isolation and independent GitDiffPair on main vs session worktree.
	mainPair, err := eng.GitDiffPair(ctx, GitDiffPairRequest{Path: "README.md", Mode: GitDiffPairMode("head_to_worktree")})
	if err != nil {
		t.Fatalf("main GitDiffPair: %v", err)
	}
	sessPair, err := eng.SessionGitDiffPair(ctx, sess.ID, GitDiffPairRequest{Path: "README.md", Mode: GitDiffPairMode("head_to_worktree")})
	if err != nil {
		t.Fatalf("session GitDiffPair: %v", err)
	}
	if mainPair.Right.Content != "main-only\n" || mainPair.Right.Revision != mainWrite.Revision {
		t.Fatalf("main diff pair mismatch: %+v", mainPair)
	}
	if sessPair.Right.Content != "worktree-only\n" || sessPair.Right.Revision != sessWrite.Revision {
		t.Fatalf("session diff pair mismatch: %+v", sessPair)
	}
	gotWT, err := os.ReadFile(filepath.Join(wt.Path, "README.md"))
	if err != nil || string(gotWT) != "worktree-only\n" {
		t.Fatalf("worktree file mismatch: %q err=%v", string(gotWT), err)
	}
}

func TestP3BWriteLeaseExpiryRefusesStaleLeaseID(t *testing.T) {
	ws := t.TempDir()
	eng, err := Open(Options{Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	if err := os.WriteFile(filepath.Join(ws, "exp.txt"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lease, err := eng.AcquireHostWriteLease(ctx, HostWriteLeaseAcquireRequest{
		Principal:  "alice",
		Path:       "exp.txt",
		TTLSeconds: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)

	if _, err := eng.RenewHostWriteLease(ctx, HostWriteLeaseRenewRequest{
		Principal: "alice",
		LeaseID:   lease.ID,
	}); !errors.Is(err, editing.ErrLeaseNotFound) {
		t.Fatalf("expired lease renew must return ErrLeaseNotFound, got %v", err)
	}
	if _, err := eng.WriteWorkspaceFileCAS(ctx, WriteWorkspaceFileRequest{
		Principal:        "alice",
		Path:             "exp.txt",
		Content:          "next\n",
		ExpectedRevision: editing.RevOf([]byte("orig\n")),
		LeaseID:          lease.ID,
	}); editing.CodeOf(err) != editing.CodeLeaseConflict {
		t.Fatalf("expired lease write must fail with CodeLeaseConflict, got %v", err)
	}
}

func TestP3BWP5HostWriteLeaseHolderInjectivity(t *testing.T) {
	// Distinct authenticated daemon clients (including adversarial display names and clientID="embedded")
	// and embedded principals must always map to distinct lease holder strings.
	p1, err := FormatHostWritePrincipal("daemon", "embedded", "alice@bob")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := FormatHostWritePrincipal("daemon", "bob", "alice")
	if err != nil {
		t.Fatal(err)
	}
	p3, err := FormatHostWritePrincipal("daemon", "alice", "alice")
	if err != nil {
		t.Fatal(err)
	}
	p4, err := FormatHostWritePrincipal("embedded", "embedded", "alice")
	if err != nil {
		t.Fatal(err)
	}
	p5, err := FormatHostWritePrincipal("daemon", "cli_1", "shared-principal")
	if err != nil {
		t.Fatal(err)
	}
	p6, err := FormatHostWritePrincipal("daemon", "cli_2", "shared-principal")
	if err != nil {
		t.Fatal(err)
	}
	// Changing display name on reconnect for same daemon ClientID preserves exact authority.
	p5Reconnect, err := FormatHostWritePrincipal("daemon", "cli_1", "renamed-display-label")
	if err != nil {
		t.Fatal(err)
	}
	if p5 != p5Reconnect {
		t.Fatalf("daemon authority must stay stable across display-name changes: %q != %q", p5, p5Reconnect)
	}

	seen := map[string]string{}
	for name, p := range map[string]string{
		"daemon-embedded": p1,
		"daemon-bob":      p2,
		"daemon-alice":    p3,
		"embedded-alice":  p4,
		"daemon-cli1":     p5,
		"daemon-cli2":     p6,
	} {
		h, err := HostWriteLeaseHolder(p, "")
		if err != nil {
			t.Fatalf("%s holder: %v", name, err)
		}
		if prev, dup := seen[h]; dup {
			t.Fatalf("holder collision between %s and %s: %q", prev, name, h)
		}
		seen[h] = name
	}

	// Session delimiter injection must not collide across session boundaries.
	hDelimNoSess, err := HostWriteLeaseHolder("alice:session:s1", "")
	if err != nil {
		t.Fatal(err)
	}
	hDelimWithSess, err := HostWriteLeaseHolder("alice", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if hDelimNoSess == hDelimWithSess {
		t.Fatalf("session delimiter injection collided: %q", hDelimNoSess)
	}

	// Missing/unknown domain or empty identity must fail closed.
	if _, err := FormatHostWritePrincipal("", "cli_1", "alice"); !errors.Is(err, ErrInvalidHostWriteRequest) {
		t.Fatalf("empty domain must fail closed, got %v", err)
	}
	if _, err := FormatHostWritePrincipal("daemon", "", "alice"); !errors.Is(err, ErrInvalidHostWriteRequest) {
		t.Fatalf("daemon without clientID must fail closed, got %v", err)
	}
	if _, err := FormatHostWritePrincipal("embedded", "embedded", ""); !errors.Is(err, ErrInvalidHostWriteRequest) {
		t.Fatalf("embedded without principal must fail closed, got %v", err)
	}
}
