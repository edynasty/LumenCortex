package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// A held parent enables the database from a second Engine, then launches a
// genuine child through the model tool. Parent termination waits for the child
// provider boundary, not a sleep. Task worktrees and read-only child authority
// use the existing launchers without a special test-only path.
func TestCognitionPostureChildrenAfterConcurrentEnable(t *testing.T) {
	for _, kind := range []string{"subagent", "task"} {
		for _, enabled := range []bool{false, true} {
			name := kind + "/disabled"
			if enabled {
				name = kind + "/enabled"
			}
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				root := t.TempDir()
				initGitRepo(t, root)
				e := openEngineAt(t, root)
				b := openEngineAt(t, root)
				mode := CognitionDisabled
				if enabled {
					mode = CognitionEnabled
					if err := b.EnableCognition(ctx); err != nil {
						t.Fatal(err)
					}
				}
				sup, err := NewRunSupervisor(e)
				if err != nil {
					t.Fatal(err)
				}
				defer sup.Close()
				parentRelease := make(chan struct{})
				childCalls := make(chan protocol.ProviderRequest, 1)
				parentReached := make(chan struct{})
				childRelease := make(chan struct{})
				var childSeen sync.Once
				p := &cognitionProvider{respond: func(n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
					for _, m := range req.Messages {
						if m.Role == "user" && m.Content == "POSTURE_CHILD" {
							childSeen.Do(func() { childCalls <- req })
							select {
							case <-childRelease:
							case <-ctx.Done():
								return protocol.ProviderResponse{}, ctx.Err()
							}
							if kind == "task" && lastToolResult(req, "child-complete") == "" {
								return toolCalls(tc("child-complete", "work_unit_update", `{"id":"task","status":"completed","summary":"child evidence"}`)), nil
							}
							return cogFinal("child evidence"), nil
						}
					}
					if n == 0 {
						if !enabled {
							if err := b.EnableCognition(ctx); err != nil {
								return protocol.ProviderResponse{}, err
							}
						}
						if kind == "subagent" {
							return cogCall("spawn_subagent", `{"goal":"POSTURE_CHILD"}`), nil
						}
						return cogCall("start_task", `{"objective":"POSTURE_CHILD"}`), nil
					}
					select {
					case <-parentReached:
					default:
						close(parentReached)
					}
					select {
					case <-parentRelease:
					case <-ctx.Done():
						return protocol.ProviderResponse{}, ctx.Err()
					}
					return cogFinal("parent finished"), nil
				}}
				id := newParentSession(t, e, p)
				opts := AgentOptions{Policy: "full", MaxSteps: 4, Interactive: true, Cognition: mode}
				if kind == "task" {
					opts.Delegation = DelegationIsolated
				}
				if _, err := sup.Start(ctx, id, opts); err != nil {
					t.Fatal(err)
				}
				var childReq protocol.ProviderRequest
				select {
				case childReq = <-childCalls:
				case <-ctx.Done():
					t.Fatal("child never reached provider", ctx.Err())
				}
				for _, tool := range postureCognitiveTools {
					if got := contains(toolNames(childReq), tool); got != enabled {
						t.Fatalf("child %s offered=%v, enabled=%v", tool, got, enabled)
					}
				}
				for _, forbidden := range []string{"bash", "spawn_subagent", "start_task"} {
					if contains(toolNames(childReq), forbidden) {
						t.Fatalf("child authority widened: %s", forbidden)
					}
				}
				if kind == "task" && !contains(toolNames(childReq), "write_file") {
					t.Fatal("execution child lost workspace permission")
				}
				select {
				case <-parentReached:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				sup.mu.RLock()
				parentRun := sup.runs[id]
				childDone := []<-chan struct{}{}
				for _, r := range sup.runs {
					if r.parentID == id {
						childDone = append(childDone, r.done)
					}
				}
				sup.mu.RUnlock()
				if parentRun == nil || len(childDone) != 1 {
					t.Fatal("missing live parent/child")
				}
				close(childRelease)
				for _, done := range childDone {
					select {
					case <-done:
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				close(parentRelease)
				select {
				case <-parentRun.done:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				rels, err := e.store.AllChildRelations(ctx, id)
				if err != nil || len(rels) != 1 {
					t.Fatalf("relations=%+v err=%v", rels, err)
				}
				allowed, err := e.store.RunCognitionAllowed(ctx, rels[0].ChildSessionID)
				if err != nil || allowed != enabled {
					t.Fatalf("child source posture=%v err=%v", allowed, err)
				}
				if !enabled {
					cpAssertOffDatabase(t, b)
				}
			})
		}
	}
}

func TestCognitionPostureDisabledOriginsAndPostRunWritesSurviveRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	e := openEngineAt(t, root)
	b := openEngineAt(t, root)
	h := newTestSession(t, e, "explicitly excluded source")
	p := &cognitionProvider{respond: func(n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 0 {
			if err := b.EnableCognition(ctx); err != nil {
				return protocol.ProviderResponse{}, err
			}
			return cogCall("note_write", `{"text":"ordinary durable state after enablement"}`), nil
		}
		return cogFinal("ordinary outcome"), nil
	}}
	if r, err := e.runAgentWith(ctx, h.ID, p, AgentOptions{Policy: "full", Cognition: CognitionDisabled, Interactive: true, MaxSteps: 3}); err != nil || r.Status != "completed" || r.Cognition != nil {
		t.Fatalf("run=%+v err=%v", r, err)
	}
	if got, err := e.TaskState(ctx, h.ID); err != nil || len(got.State.Notes) == 0 {
		t.Fatalf("ordinary notes lost: %+v %v", got, err)
	}
	if _, err := e.store.ExperienceOrigin(ctx, h.ID); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("explicit-disabled origin=%v", err)
	}
	if _, err := e.store.CognitiveSource(ctx, h.ID); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("explicit-disabled source=%v", err)
	}
	if _, err := e.store.AppendMessage(ctx, h.ID, "user", protocol.Message{Role: "user", Content: "post-run host message"}); err != nil {
		t.Fatal(err)
	}
	row, err := e.store.LatestTaskState(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PutTaskState(ctx, h.ID, session.TaskStateWrite{Base: row.Version, Reason: "host", JSON: row.JSON}); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openEngineAt(t, root)
	cpAssertOffDatabase(t, reopened)
	// Recovery cannot silently manufacture cognitive evidence from the excluded Run.
	if report := reopened.finalizeCognitiveRun(ctx, h.ID); report.Extracted != 0 || report.Feedback != 0 || len(report.Errors) != 0 {
		t.Fatalf("disabled finalization=%+v", report)
	}
	if _, err := reopened.DiscardUnstartedSession(ctx, h.ID, WorktreeCleanup{}); !errors.Is(err, ErrSessionStarted) {
		t.Fatalf("cleanup deleted an executed session: %v", err)
	}
	if _, err := reopened.DeleteSession(ctx, h.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.store.Get(ctx, h.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("delete did not finish: %v", err)
	}
	// Independent new and host-only sessions are not globally blocked by that Run.
	host := newTestSession(t, reopened, "host-owned source")
	status := "completed"
	if err := reopened.store.Update(ctx, host.ID, session.Patch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, reopened, `SELECT count(*) FROM maintenance_sources WHERE session_id=?`, host.ID); n != 1 {
		t.Fatalf("legitimate host source lost: %d", n)
	}
}

func TestCognitionPostureConflictsPrecedeWorkspaceAndProviderEffects(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	if err := e.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	h := newTestSession(t, e, "reject before external preparation")
	calls := 0
	e.providerFactory = func(_ config.ResolvedModel) (protocol.Provider, error) {
		calls++
		return nil, errors.New("must not construct a provider")
	}
	_, err := e.RunAgent(ctx, h.ID, AgentOptions{Cognition: CognitionDisabled, Effort: config.EffortAuto, Input: "must not append"})
	if !errors.Is(err, ErrCognitionPostureConflict) || calls != 0 {
		t.Fatalf("admission err=%v provider constructions=%d", err, calls)
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_checkpoints WHERE session_id=?`, h.ID); n != 0 {
		t.Fatalf("refused run left %d checkpoints", n)
	}
	if _, err := e.DiscardUnstartedSession(ctx, h.ID, WorktreeCleanup{}); err != nil {
		t.Fatal(err)
	}
}

// A Run admitted before enablement must still reject indirect cognition even
// when the project has real Experience data, not merely an empty catalog.
func TestCognitionPostureIndirectReaderSkipsExistingExperience(t *testing.T) {
	f := newCognitionFixture(t, false)
	n, origin := expValidated(t, f, "build marker procedure")
	h := newTestSession(t, f.engine, "ordinary reader")
	p := &cognitionProvider{respond: func(step int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if step == 0 {
			if err := f.engine.EnableCognition(context.Background()); err != nil {
				return protocol.ProviderResponse{}, err
			}
			return cogCall("read_thread", `{"id":"`+origin+`","transcript":true}`), nil
		}
		if result := cogToolResult(t, req); strings.Contains(result, n.ID) {
			t.Fatalf("excluded Run read Experience %s: %s", n.ID, result)
		}
		return cogFinal("ordinary evidence read"), nil
	}}
	if r, err := f.engine.runAgentWith(context.Background(), h.ID, p, AgentOptions{Policy: "full", Cognition: CognitionDisabled, MaxSteps: 3}); err != nil || r.Status != "completed" {
		t.Fatalf("run=%+v err=%v", r, err)
	}
}

// Optional artifact export uses VACUUM INTO; the normal test always verifies
// integrity and posture without depending on this evidence-only environment.
func TestCognitionPostureSQLiteReceipt(t *testing.T) {
	out := os.Getenv("LCX_POSTURE_RECEIPT_DIR")
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := openTestEngine(t)
	h := newTestSession(t, e, "snapshot run")
	if _, err := e.runAgentWith(context.Background(), h.ID, completingProvider("snapshot"), AgentOptions{Cognition: CognitionDisabled}); err != nil {
		t.Fatal(err)
	}
	if err := e.EnableCognition(context.Background()); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(e.store.Path())+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%q err=%v", integrity, err)
	}
	cpAssertOffDatabase(t, e)
	var version int
	// Format 32 splits experience trace step vs check truncation flags without changing cognition posture.
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 32 {
		t.Fatalf("schema version=%d err=%v", version, err)
	}
	if out == "" {
		return
	}
	path := filepath.Join(out, "posture.sqlite")
	if _, err := db.Exec("VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(map[string]any{"sessionId": h.ID, "integrity_check": integrity, "dirty": postureDirty(t, e), "maintenance_sources": countRows(t, e, `SELECT count(*) FROM maintenance_sources`), "snapshot": "posture.sqlite"}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "receipt.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}
