package runtime

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestExecutionChildRelationRefusalDoesNotAnnounceTask(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{}
	parent := newParentSession(t, e, p)
	runNames := runDirNames(t, e)
	trees, err := e.repo.GitWorktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events, unsub := e.Events(64)
	defer unsub()
	faultSQL(t, e, `CREATE TRIGGER refuse_execution_edge BEFORE INSERT ON session_relations
		WHEN NEW.kind='execution' BEGIN SELECT RAISE(ABORT,'fixture execution edge refused'); END`)
	_, err = s.startExecutionTask(ctx, parent, "work in a test checkout", "", "", AgentOptions{})
	if err == nil || !strings.Contains(err.Error(), "fixture execution edge refused") {
		t.Fatalf("did not reach edge refusal: %v", err)
	}
	rows, err := e.ListSessions(ctx, 50, 0)
	if err != nil || len(rows) != 1 || rows[0].ID != parent || p.requests != 0 {
		t.Fatalf("sessions=%d calls=%d err=%v", len(rows), p.requests, err)
	}
	after, err := e.repo.GitWorktrees(ctx)
	if err != nil || len(after) != len(trees) {
		t.Fatalf("worktrees before=%d after=%d: %v", len(trees), len(after), err)
	}
	if got := runDirNames(t, e); !slices.Equal(got, runNames) {
		t.Fatalf("run directory changed by a refused launch: before=%v after=%v", runNames, got)
	}
	var announced []string
	for {
		select {
		case ev := <-events:
			switch ev.Type {
			case "session.start", "worktree.created", "task.started":
				announced = append(announced, ev.Type)
			}
		default:
			if len(announced) > 0 {
				t.Fatalf("failed execution child was announced before its edge committed: %v", announced)
			}
			return
		}
	}
}

// runDirNames lists the run lock directory; a missing directory has no names.
func runDirNames(t *testing.T, e *Engine) []string {
	t.Helper()
	entries, err := os.ReadDir(e.runDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}
