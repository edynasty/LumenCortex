package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A refused first Run is not an announced child. A failed launch may retain a
// binding only if its effects cannot be safely attributed or removed.
func TestExecutionChildAbortedBeforeFirstRun(t *testing.T) {
	for _, boundary := range []string{"before_git", "clean_binding_refused", "first_run_refused"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			initGitRepo(t, root)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			p := &executionRetryProvider{}
			parent := newParentSession(t, e, p)
			events, unsub := e.Events(128)
			defer unsub()
			trees, err := e.repo.GitWorktrees(ctx)
			if err != nil {
				t.Fatal(err)
			}
			branchList := func() string {
				t.Helper()
				v, err := exec.Command("git", "-C", root, "for-each-ref", "--format=%(refname):%(objectname)", "refs/heads").Output()
				if err != nil {
					t.Fatal(err)
				}
				return string(v)
			}
			branches := branchList()
			var sentinel, marker string
			switch boundary {
			case "before_git":
				sentinel = filepath.Join(t.TempDir(), "not-a-directory")
				if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				e.worktreeRoot = sentinel
				marker = sentinel
			case "clean_binding_refused":
				marker = "fixture clean binding refused"
				faultSQL(t, e, `CREATE TRIGGER refuse_clean_binding BEFORE UPDATE OF metadata_json ON sessions
					WHEN json_extract(OLD.metadata_json, '$.runtime.provisioning')=1
					AND json_extract(NEW.metadata_json, '$.runtime.kind')='worktree'
					BEGIN SELECT RAISE(ABORT,'fixture clean binding refused'); END`)
			case "first_run_refused":
				marker = "fixture first run refused"
				faultSQL(t, e, `CREATE TRIGGER refuse_first_child_run BEFORE UPDATE OF run_epoch ON sessions
					WHEN NEW.run_epoch>OLD.run_epoch AND json_extract(OLD.metadata_json, '$.subagent.mode')='execution'
					BEGIN SELECT RAISE(ABORT,'fixture first run refused'); END`)
			}
			_, err = s.startExecutionTask(ctx, parent, "verify the isolated checkout", "", "", AgentOptions{})
			if err == nil || !strings.Contains(err.Error(), marker) {
				t.Fatalf("expected injected %s failure, got %v", boundary, err)
			}
			if p.requests != 0 {
				t.Errorf("provider requests after refusal: %d", p.requests)
			}
			rows, err := e.ListSessions(ctx, 50, 0)
			if err != nil || len(rows) != 1 || rows[0].ID != parent {
				t.Errorf("refused launch left %d sessions instead of the parent alone: %v", len(rows), err)
			}
			edges, err := e.store.AllChildRelations(ctx, parent)
			if err != nil || len(edges) != 0 {
				t.Errorf("refused launch left %d relations: %v", len(edges), err)
			}
			after, err := e.repo.GitWorktrees(ctx)
			if err != nil || len(after) != len(trees) || branchList() != branches {
				t.Errorf("refused launch left a Git registration or branch: trees %d -> %d, err %v", len(trees), len(after), err)
			}
			if sentinel != "" {
				if b, err := os.ReadFile(sentinel); err != nil || string(b) != "keep" {
					t.Errorf("unowned sentinel changed: %v", err)
				}
			}
			for {
				select {
				case ev := <-events:
					switch ev.Type {
					case "session.start", "worktree.created", "task.started", "run.started":
						t.Errorf("aborted %s launch announced %s", boundary, ev.Type)
					}
				default:
					return
				}
			}
		})
	}
}
