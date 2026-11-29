package runtime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An execution child whose binding could not be committed stays identifiable after reopen: its pending kind is the
// literal older readers do not recognize, its worktree is refused by every workspace resolver, and the default discard
// refuses to touch the pending row or its files.
func TestExecutionChildProvisionFailureRemainsIdentifiableAfterReopen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	hooks, excludes := t.TempDir(), filepath.Join(t.TempDir(), "excludes")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\nprintf '%s' preserved > retained.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(excludes, []byte("retained.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{{"core.hooksPath", hooks}, {"core.excludesFile", excludes}} {
		if out, err := exec.Command("git", "-C", root, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			t.Fatalf("git config %s: %v %s", kv[0], err, out)
		}
	}
	e, s := openTaskEngine(t, root)
	p := &executionRetryProvider{}
	parent := newParentSession(t, e, p)
	faultSQL(t, e, `CREATE TRIGGER refuse_execution_binding BEFORE UPDATE OF metadata_json ON sessions
		WHEN json_extract(OLD.metadata_json, '$.runtime.provisioning') = 1 AND COALESCE(json_extract(NEW.metadata_json, '$.runtime.provisioning'), 0) = 0
		BEGIN SELECT RAISE(ABORT, 'fixture execution binding refused'); END`)
	events, unsubscribe := e.Events(64)
	defer unsubscribe()
	_, err := s.startExecutionTask(ctx, parent, "work in a test checkout", "", "", AgentOptions{})
	if err == nil || !strings.Contains(err.Error(), "fixture execution binding refused") || !errors.Is(err, ErrWorktreeIgnored) {
		t.Fatalf("binding refusal with a retained ignored file: %v, want the fixture refusal and ErrWorktreeIgnored", err)
	}
	for drained := false; !drained; {
		select {
		case ev := <-events:
			if ev.Type == "session.start" || ev.Type == "worktree.created" || ev.Type == "task.started" {
				t.Fatalf("a pending child was announced: %s", ev.Type)
			}
		default:
			drained = true
		}
	}
	if p.requests != 0 {
		t.Fatalf("a pending execution child made %d model calls", p.requests)
	}
	rows, err := e.ListSessions(ctx, 50, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("sessions after the failed binding = %d (%v), want the parent and one child", len(rows), err)
	}
	var child string
	for _, r := range rows {
		if r.ID != parent {
			child = r.ID
		}
	}
	if got, _ := e.store.Get(ctx, child); got.Status != "created" {
		t.Fatalf("child status = %q, want created", got.Status)
	}
	plannedPath := filepath.Join(e.worktreeRoot, child)
	trees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range trees {
		if filepath.Clean(w.Path) == filepath.Clean(plannedPath) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the planned worktree %s is not observed in git", plannedPath)
	}
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := db.QueryRowContext(ctx, `SELECT json_extract(metadata_json, '$.runtime.kind') FROM sessions WHERE id = ?`, child).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if kind != runtimeWorktreeProvisioning {
		t.Fatalf("persisted pending kind = %q, want %q", kind, runtimeWorktreeProvisioning)
	}
	if body, err := os.ReadFile(filepath.Join(plannedPath, "retained.txt")); err != nil || string(body) != "preserved" {
		t.Fatalf("ignored file changed before reopen: %q %v", body, err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	if _, err := reopened.agentWorkspace(ctx, child); !errors.Is(err, ErrWorktreeMissing) {
		t.Fatalf("agentWorkspace of a pending child: %v, want ErrWorktreeMissing", err)
	}
	if _, _, err := reopened.leaseWorkspace(ctx, child); !errors.Is(err, ErrWorktreeMissing) {
		t.Fatalf("leaseWorkspace of a pending child: %v, want ErrWorktreeMissing", err)
	}
	if _, err := reopened.WorktreeHandoffPlan(ctx, child); !errors.Is(err, ErrWorktreeMissing) {
		t.Fatalf("handoff plan of a pending child: %v, want ErrWorktreeMissing", err)
	}
	if usable, err := reopened.SessionRuntime(ctx, child); !errors.Is(err, ErrWorktreeMissing) || usable.Path != "" {
		t.Fatalf("SessionRuntime of a pending child returned %+v %v, want ErrWorktreeMissing and no path", usable, err)
	}
	inspection, err := reopened.InspectSessionWorktree(ctx, child)
	if err != nil || inspection.Role != WorktreeUncertain || filepath.Clean(inspection.Path) != filepath.Clean(plannedPath) {
		t.Fatalf("inspection of a pending child: %+v %v, want uncertain at the planned path", inspection, err)
	}
	var relations int
	if err := sqlCount(ctx, reopened, `SELECT count(*) FROM session_relations WHERE parent_session_id = ? AND child_session_id = ? AND kind = 'execution'`, parent, child, &relations); err != nil || relations != 1 {
		t.Fatalf("execution relations for the pending child = %d (%v), want exactly one", relations, err)
	}
	if _, err := reopened.DiscardUnstartedSession(ctx, child, WorktreeCleanup{}); err == nil || !errors.Is(err, ErrWorktreeOwnership) {
		t.Fatalf("default discard of a pending child: %v, want ErrWorktreeOwnership", err)
	}
	if got, err := reopened.store.Get(ctx, child); err != nil || got.Status != "created" {
		t.Fatalf("pending child row after refused discard: %+v %v", got, err)
	}
	if _, err := os.Stat(plannedPath); err != nil {
		t.Fatalf("pending worktree files changed by a refused discard: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(plannedPath, "retained.txt")); err != nil || string(body) != "preserved" {
		t.Fatalf("ignored file changed after reopen and discard: %q %v", body, err)
	}
	if _, err := reopened.RemoveSessionWorktree(ctx, child, WorktreeCleanup{KeepBranch: true}); !errors.Is(err, ErrWorktreeMissing) {
		t.Fatalf("keep-branch unbind of a pending child: %v, want ErrWorktreeMissing", err)
	}
	if got, err := reopened.store.Get(ctx, child); err != nil || got.Status != "created" {
		t.Fatalf("pending child row after refused unbind: %+v %v", got, err)
	}
}

func sqlCount(ctx context.Context, e *Engine, query string, parent, child string, out *int) error {
	db, err := sql.Open("sqlite3", "file:"+e.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return err
	}
	defer db.Close()
	return db.QueryRowContext(ctx, query, parent, child).Scan(out)
}
