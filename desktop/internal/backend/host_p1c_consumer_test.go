package backend

// HP-P1C safety regressions as the Desktop consumer reaches them (DT04 §16), against Core 9ccc2007
// through the in-process Host. What a public consumer cannot trigger deterministically - a job active
// at Delete without a live run, a process killed between purge steps (cleanup_pending), a lease taken
// under another spelling of the same checkout - is Core's evidence (1ef291d1 and its HP-P1C
// handoff), not claimed here.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Delete through the Host: a discard formed from an inspection that no longer matches the worktree is
// refused and removes nothing (no fallback to the Engine's own deletion); a deleted session deleted
// again is Core's NOT_FOUND, never a second success.
func TestHostDeleteStaleDiscardAndRedelete(t *testing.T) {
	writeTestCatalog(t, useConfigDir(t), "http://127.0.0.1:1/v1", "test/a")
	r, root := worktreeRuntime(t)
	ctx := context.Background()
	session, identity := worktreeSession(t, r, "a stale discard")
	writeFile(t, filepath.Join(identity.Path, "draft.txt"), "first\n")
	stale := inspected(t, r, session.ID)
	writeFile(t, filepath.Join(identity.Path, "draft.txt"), "changed after the inspection\n")

	outcome, err := r.DeleteSession(ctx, session.ID, stale)
	if err != nil || outcome.Result != nil || outcome.Refusal == nil {
		t.Fatalf("Delete with a stale discard = %+v, %v; want a refusal", outcome, err)
	}
	if _, err := r.GetSession(ctx, session.ID); err != nil || !exists(filepath.Join(identity.Path, "draft.txt")) {
		t.Fatalf("a refused Delete removed something: session err=%v, draft exists=%v", err, exists(filepath.Join(identity.Path, "draft.txt")))
	}

	outcome, err = r.DeleteSession(ctx, session.ID, inspected(t, r, session.ID))
	if err != nil || outcome.Result != nil || outcome.Refusal == nil || outcome.Refusal.Code != WorktreeRefusalAutoMoveUnsupported || !exists(filepath.Join(identity.Path, "draft.txt")) {
		t.Fatalf("Delete with the current inspection = %+v, %v; checkout must stay", outcome, err)
	}
	resolveFixtureCheckout(t, root, identity.Path)
	outcome, err = r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
	if err != nil || outcome.Result == nil || outcome.Result.Worktree.DirectoryRemoved {
		t.Fatalf("Delete after local resolution = %+v, %v", outcome, err)
	}
	again, err := r.DeleteSession(ctx, session.ID, WorktreeCleanup{})
	if hostCode(err) != hostapi.CodeNotFound || again.Result != nil || again.Refusal != nil {
		t.Fatalf("a second Delete of the deleted session = %+v, %v; want NOT_FOUND", again, err)
	}
}

// Canonical workspace through Desktop: a project opened through a symlink is bound to the directory it
// named when it was opened. Retargeting the link afterwards does not move the open project: its state,
// its new sessions and its tool policy stay with the original directory. Opening the link again then
// opens the other directory, whose sessions and tool policy are its own.
func TestDesktopWorkspaceAliasRetargetKeepsTheBinding(t *testing.T) {
	writeTestCatalog(t, useConfigDir(t), "http://127.0.0.1:1/v1", "test/a")
	ctx := context.Background()
	first, second := canonicalDir(t), canonicalDir(t)
	alias := filepath.Join(canonicalDir(t), "project")
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	r := newTestRuntime(t)
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.OpenWorkspace(ctx, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"write_file"}}); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, alias); err != nil {
		t.Fatal(err)
	}
	created, err := r.CreateSession(ctx, "made after the retarget")
	if err != nil {
		t.Fatal(err)
	}
	state, err := r.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Workspace != first || !slices.ContainsFunc(state.Sessions, func(s Session) bool { return s.ID == created.ID }) {
		t.Fatalf("after the retarget the open project is %q with %d sessions; want %q with %s", state.Workspace, len(state.Sessions), first, created.ID)
	}
	policy, err := r.ToolPermissions()
	if err != nil || !slices.Contains(policy.Disabled, "write_file") {
		t.Fatalf("the open project's tool policy after the retarget: %+v, %v", policy, err)
	}

	other := newTestRuntime(t)
	t.Cleanup(func() { _ = other.Close() })
	opened, err := other.OpenWorkspace(ctx, alias)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Workspace != second || slices.ContainsFunc(opened.Sessions, func(s Session) bool { return s.ID == created.ID }) {
		t.Fatalf("the retargeted link opened %q with %d sessions; want %q without %s", opened.Workspace, len(opened.Sessions), second, created.ID)
	}
	policy, err = other.ToolPermissions()
	if err != nil || slices.Contains(policy.Disabled, "write_file") {
		t.Fatalf("the other project inherited the first one's tool policy: %+v, %v", policy, err)
	}

	reread := newTestRuntime(t)
	t.Cleanup(func() { _ = reread.Close() })
	again, err := reread.OpenWorkspace(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(again.Sessions, func(s Session) bool { return s.ID == created.ID }) {
		t.Fatalf("the session made after the retarget is not the first project's: %+v", again.Sessions)
	}
}

// Scoped history: a session's history holds that session's events only, and a cursor of one session's
// history is not accepted for another session's.
func TestHostEventsHistoryIsScopedToTheSession(t *testing.T) {
	r := openHubWorkspace(t, nil)
	ctx := context.Background()
	a, err := r.CreateSession(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.CreateSession(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		attach(t, r, a.ID, fmt.Sprintf("a-%d", i))
		attach(t, r, b.ID, fmt.Sprintf("b-%d", i))
	}
	page, err := r.EventsHistory(ctx, a.ID, "", 2)
	if err != nil || page.Reset != "" || len(page.Events) == 0 || !page.HasMore {
		t.Fatalf("first page of a: %+v, %v", page, err)
	}
	for cursor := ""; ; {
		page, err := r.EventsHistory(ctx, a.ID, cursor, 2)
		if err != nil || page.Reset != "" {
			t.Fatalf("a after %q: %+v, %v", cursor, page, err)
		}
		for _, e := range page.Events {
			if e.SessionID != a.ID {
				t.Fatalf("the history of %s carries an event of %s: %+v", a.ID, e.SessionID, e)
			}
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	crossed, err := r.EventsHistory(ctx, b.ID, page.NextCursor, 2)
	if hostCode(err) != hostapi.CodeCursorScopeMismatch || len(crossed.Events) != 0 {
		t.Fatalf("a cursor of %s's history read for %s = %+v, %v; want CURSOR_SCOPE_MISMATCH", a.ID, b.ID, crossed, err)
	}
}
