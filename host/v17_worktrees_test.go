package host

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
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func v17BGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func v17BInitialCommit(t *testing.T, f *p4Fixture) {
	t.Helper()
	v17BGit(t, f.ws, "config", "user.name", "V17 Worktree")
	v17BGit(t, f.ws, "config", "user.email", "v17@example.invalid")
	if err := os.WriteFile(filepath.Join(f.ws, ".gitignore"), []byte("ignored.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v17BGit(t, f.ws, "add", "main.go", ".gitignore")
	v17BGit(t, f.ws, "commit", "-qm", "initial")
}

func v17BCall[T any](t *testing.T, f *p4Fixture, method, id string, req any) T {
	t.Helper()
	raw, err := v17Call(t, f, method, id, req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func TestV17BPreflightReadOnly(t *testing.T) {
	f := newP4Fixture(t, true)
	q := hostapi.WorktreesPreflightRequest{Scope: f.scope(), AttachmentID: f.attachment}
	fail := func(base string, want hostapi.Code) {
		t.Helper()
		q.Base = base
		if _, err := v17Call(t, f, hostapi.MethodWorktreesPreflight, "", q); hostapi.CodeOf(err) != want {
			t.Fatalf("%q: %v, want %s", base, err, want)
		}
	}
	fail("", hostapi.CodePreconditionFailed)
	v17BGit(t, f.ws, "init", "-q", "-b", "main")
	fail("HEAD", hostapi.CodePreconditionFailed)
	v17BInitialCommit(t, f)
	head := v17BGit(t, f.ws, "rev-parse", "HEAD")
	for _, flag := range []string{"--detach", "-f", "  --output=unexpected"} {
		fail(flag, hostapi.CodeInvalidArgument)
	}
	fail("unknown-base", hostapi.CodePreconditionFailed)
	fail("-", hostapi.CodePreconditionFailed)
	q.Base = ""
	if v := v17BCall[hostapi.WorktreesPreflightView](t, f, hostapi.MethodWorktreesPreflight, "", q); v.Commit != head {
		t.Fatalf("default HEAD: %+v", v)
	}
	v17BGit(t, f.ws, "checkout", "-qb", "next")
	v17BGit(t, f.ws, "commit", "--allow-empty", "-qm", "next")
	q.Base = "-"
	if v := v17BCall[hostapi.WorktreesPreflightView](t, f, hostapi.MethodWorktreesPreflight, "", q); v.Commit != head {
		t.Fatalf("previous branch: %+v", v)
	}
	if rows, err := f.engine.ListSessions(context.Background(), 10, 0); err != nil || len(rows) != 0 {
		t.Fatalf("preflight persisted a session: %v %v", rows, err)
	}
	if got := v17BGit(t, f.ws, "status", "--porcelain"); got != "" {
		t.Fatalf("preflight wrote checkout: %s", got)
	}
}

func TestV17BAtomicContextAndReveal(t *testing.T) {
	f := newP4Fixture(t, true)
	if err := os.Symlink("main.go", filepath.Join(f.ws, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(f.ws, "escape")); err != nil {
		t.Fatal(err)
	}
	req := hostapi.SessionCreateWithContextRequest{Scope: f.scope(), AttachmentID: f.attachment, Goal: "review"}
	for i, paths := range [][]string{{"main.go", "escape"}, {".lumencortex"}, make([]string, 33), {"missing.go"}, {"../outside"}, {filepath.Join(f.ws, "main.go")}} {
		req.ContextPaths = paths
		if _, err := v17Call(t, f, hostapi.MethodSessionCreateWithContext, "bad-context-"+string(rune('a'+i)), req); err == nil {
			t.Fatalf("accepted %v", paths)
		}
	}
	if rows, err := f.engine.ListSessions(context.Background(), 10, 0); err != nil || len(rows) != 0 {
		t.Fatalf("refusal wrote session: %v %v", rows, err)
	}
	req.ContextPaths = []string{"alias", ".", "main.go", "  "}
	view := v17BCall[hostapi.SessionView](t, f, hostapi.MethodSessionCreateWithContext, "create-context", req)
	handle, info, err := f.engine.Session(context.Background(), view.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct {
		ContextPaths []string `json:"contextPaths"`
	}
	if json.Unmarshal(info.Metadata, &metadata) != nil || !slices.Equal(metadata.ContextPaths, []string{"main.go"}) || info.Goal != req.Goal {
		t.Fatalf("wrong session: %+v %s", info, info.Metadata)
	}
	msgs, err := handle.RecentMessages(context.Background(), 10)
	var msg protocol.Message
	if err != nil || len(msgs) != 1 || json.Unmarshal(msgs[0].JSON, &msg) != nil || msg.Role != "user" || msg.Content != "review\n\nWorkspace context attachments:\n- @main.go" {
		t.Fatalf("wrong initial message: %+v %v", msgs, err)
	}
	q := hostapi.FilesLocalTargetRequest{Scope: f.scope(), AttachmentID: f.attachment}
	for input, want := range map[string]string{"": f.ws, ".": f.ws, "alias": filepath.Join(f.ws, "main.go")} {
		q.Path = input
		if got := v17BCall[hostapi.FilesLocalTargetView](t, f, hostapi.MethodFilesLocalTarget, "", q); got.Path != want {
			t.Fatalf("%q resolved to %q", input, got.Path)
		}
	}
	for _, input := range []string{"escape", ".git", ".lumencortex", "../main.go", filepath.Join(f.ws, "main.go"), "absent"} {
		q.Path = input
		if _, err := v17Call(t, f, hostapi.MethodFilesLocalTarget, "", q); err == nil || strings.Contains(err.Error(), f.ws) {
			t.Fatalf("unauthorized reveal %q: %v", input, err)
		}
	}
}

func v17BAttach(t *testing.T, f *p4Fixture) (hostapi.Scope, runtime.SessionRuntime) {
	t.Helper()
	v17BGit(t, f.ws, "init", "-q", "-b", "main")
	v17BInitialCommit(t, f)
	created := v17BCall[hostapi.SessionView](t, f, hostapi.MethodSessionCreateWithContext, "create-worktree", hostapi.SessionCreateWithContextRequest{Scope: f.scope(), AttachmentID: f.attachment, Goal: "worktree"})
	scope := f.scope()
	scope.SessionID = created.SessionID
	req := hostapi.WorktreesAttachRequest{Scope: scope, AttachmentID: f.attachment, Base: "--detach"}
	if _, err := v17Call(t, f, hostapi.MethodWorktreesAttach, "bad-attach", req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("option base: %v", err)
	}
	req.Base = "missing-ref"
	if _, err := v17Call(t, f, hostapi.MethodWorktreesAttach, "unresolved-attach", req); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("unknown ref: %v", err)
	}
	if r, err := f.engine.SessionRuntime(context.Background(), scope.SessionID); err != nil || r.Kind != runtime.RuntimeLocal {
		t.Fatalf("failed attach lost session: %+v %v", r, err)
	}
	req.Base = "HEAD"
	v := v17BCall[hostapi.WP8WorktreeRuntime](t, f, hostapi.MethodWorktreesAttach, "attach", req)
	identity, err := f.engine.SessionRuntime(context.Background(), scope.SessionID)
	if err != nil || v.Kind != runtime.RuntimeWorktree || v.Owner != scope.SessionID || v.Head != v17BGit(t, f.ws, "rev-parse", "HEAD") || v.Branch != identity.Branch || identity.Path == f.ws {
		t.Fatalf("wrong binding %+v %+v %v", v, identity, err)
	}
	return scope, identity
}

func v17BExpect(t *testing.T, f *p4Fixture, scope hostapi.Scope) hostapi.WorktreeExpectation {
	t.Helper()
	in, err := f.engine.InspectSessionWorktree(context.Background(), scope.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	e := in.Expectation()
	return hostapi.WorktreeExpectation{RuntimeKind: e.RuntimeKind, Role: e.Role, Branch: e.Branch, Head: e.Head, StatusDigest: e.StatusDigest, CheckoutIdentity: e.CheckoutIdentity, HasIgnored: e.HasIgnored}
}

func TestV17BWorktreeApplyAndRemove(t *testing.T) {
	f := newP4Fixture(t, true)
	scope, identity := v17BAttach(t, f)
	p := filepath.Join(identity.Path, "feature.txt")
	q := hostapi.FilesLocalTargetRequest{Scope: scope, AttachmentID: f.attachment, Path: "main.go"}
	if v := v17BCall[hostapi.FilesLocalTargetView](t, f, hostapi.MethodFilesLocalTarget, "", q); v.Path != filepath.Join(identity.Path, "main.go") {
		t.Fatalf("session reveal used wrong checkout: %q", v.Path)
	}
	remove := hostapi.WorktreesRemoveRequest{Scope: scope, AttachmentID: f.attachment}
	for _, e := range []hostapi.WorktreeExpectation{{}, {RuntimeKind: runtime.RuntimeWorktree, Role: runtime.WorktreeOwner, Branch: identity.Branch, Head: identity.Head, CheckoutIdentity: "partial"}} {
		remove.Expect = e
		if _, err := v17Call(t, f, hostapi.MethodWorktreesRemove, "partial-"+e.Role, remove); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("accepted incomplete witness: %v", err)
		}
	}
	refuse := func(id, reason string) *hostapi.WP8WorktreeInspection {
		t.Helper()
		out := v17BCall[hostapi.WorktreesRemoveView](t, f, hostapi.MethodWorktreesRemove, id, remove)
		if out.Result != nil || out.Refusal == nil || out.Refusal.Reason != reason || out.Refusal.Inspection == nil {
			t.Fatalf("%s: want %s, got %+v", id, reason, out.Refusal)
		}
		wire, err := json.Marshal(out)
		if err != nil || strings.Contains(string(wire), identity.Path) {
			t.Fatalf("unsanitized refusal: %s %v", wire, err)
		}
		return out.Refusal.Inspection
	}
	remove.Expect = v17BExpect(t, f, scope)
	refuse("existing", "auto_move_unsupported")
	apply := hostapi.WorktreesApplyRequest{Scope: scope, AttachmentID: f.attachment}
	for _, tc := range []struct {
		key, reason string
		code        hostapi.Code
	}{{scope.SessionID, "runHeld", hostapi.CodeRunHeld}, {"wt_" + filepath.Base(identity.Path), "busy", hostapi.CodeLeaseConflict}} {
		lock, err := runlock.TryAcquire(filepath.Join(f.engine.StateInfo().Path, "runs"), tc.key)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer lock.Release()
			if _, err := v17Call(t, f, hostapi.MethodWorktreesApply, "apply-"+tc.reason, apply); hostapi.CodeOf(err) != tc.code {
				t.Fatalf("apply lock: %v want %s", err, tc.code)
			}
			refuse("remove-"+tc.reason, tc.reason)
		}()
	}
	ignored := filepath.Join(identity.Path, "ignored.txt")
	if err := os.WriteFile(ignored, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	remove.Expect = v17BExpect(t, f, scope)
	if in := refuse("ignored", "ignored"); !slices.Contains(in.IgnoredFiles, "ignored.txt") {
		t.Fatalf("ignored entry not reported: %+v", in)
	}
	if err := os.Remove(ignored); err != nil {
		t.Fatal(err)
	}
	remove.Expect = v17BExpect(t, f, scope)
	if err := os.WriteFile(p, []byte("from worktree\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fresh := refuse("stale", "stale")
	if fresh.StatusDigest == remove.Expect.StatusDigest || !slices.Contains(fresh.DirtyFiles, "feature.txt") {
		t.Fatalf("stale inspection not refreshed: %+v", fresh)
	}
	remove.Expect = v17BExpect(t, f, scope)
	refuse("dirty", "dirty")
	remove.Discard = &hostapi.WorktreeDiscard{ExpectHead: remove.Expect.Head, ExpectStatusDigest: remove.Expect.StatusDigest}
	refuse("confirmed-discard", "auto_move_unsupported")
	if contents, err := os.ReadFile(p); err != nil || string(contents) != "from worktree\n" {
		t.Fatalf("checkout changed: %q %v", contents, err)
	}
	remove.Discard = nil
	v17BGit(t, identity.Path, "add", "feature.txt")
	v17BGit(t, identity.Path, "commit", "-qm", "add feature")
	remove.Expect = v17BExpect(t, f, scope)
	refuse("unapplied", "unapplied")
	result := v17BCall[hostapi.WorktreesApplyView](t, f, hostapi.MethodWorktreesApply, "apply", apply)
	if !result.Applied || result.TargetHead != v17BGit(t, f.ws, "rev-parse", "HEAD") {
		t.Fatalf("apply: %+v", result)
	}
	if contents, err := os.ReadFile(filepath.Join(f.ws, "feature.txt")); err != nil || string(contents) != "from worktree\n" {
		t.Fatalf("missing applied file: %q %v", contents, err)
	}
	// Model manual local disposal. The Host must never remove the directory or prune git registrations.
	if err := os.RemoveAll(identity.Path); err != nil {
		t.Fatal(err)
	}
	remove.Expect = v17BExpect(t, f, scope)
	if in := refuse("registration", "registration_pending"); in.Registered == nil || !*in.Registered {
		t.Fatalf("missing registration witness: %+v", in)
	}
	v17BGit(t, f.ws, "worktree", "prune", "--expire", "now")
	remove.Expect = v17BExpect(t, f, scope)
	done := v17BCall[hostapi.WorktreesRemoveView](t, f, hostapi.MethodWorktreesRemove, "remove", remove)
	if done.Result == nil || done.Refusal != nil || !done.Result.BranchDeleted || done.Result.DirectoryRemoved || done.Result.Action != "removed" {
		t.Fatalf("remove: %+v", done.Result)
	}
	if r, err := f.engine.SessionRuntime(context.Background(), scope.SessionID); err != nil || r.Kind != runtime.RuntimeLocal {
		t.Fatalf("session not retained locally: %+v %v", r, err)
	}
}

func TestV17BWorktreeConflict(t *testing.T) {
	f := newP4Fixture(t, true)
	scope, identity := v17BAttach(t, f)
	for _, root := range []string{identity.Path, f.ws} {
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package "+filepath.Base(root)+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		v17BGit(t, root, "commit", "-qam", "change shared file")
	}
	before := v17BGit(t, f.ws, "rev-parse", "HEAD")
	out := v17BCall[hostapi.WorktreesApplyView](t, f, hostapi.MethodWorktreesApply, "conflict", hostapi.WorktreesApplyRequest{Scope: scope, AttachmentID: f.attachment})
	if out.Applied || !slices.Equal(out.Conflicts, []string{"main.go"}) || out.BlockedReason != "conflicts" || v17BGit(t, f.ws, "rev-parse", "HEAD") != before {
		t.Fatalf("conflict not preserved: %+v", out)
	}
}

func TestV17BRemoveRefusalClassification(t *testing.T) {
	for cause, want := range map[error]string{runtime.ErrWorktreeOwnership: "ownership", runtime.ErrWorktreeBorrowed: "borrowed", runtime.ErrSessionHasDependents: "dependents", runtime.ErrDiscardStale: "stale", runtime.ErrWorktreeUnbindable: "stale"} {
		if got := v17RemovalReason(errors.Join(errors.New("untrusted detail"), cause)); got != want {
			t.Errorf("%v: %q want %q", cause, got, want)
		}
	}
}
