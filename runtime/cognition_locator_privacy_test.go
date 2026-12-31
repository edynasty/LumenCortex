package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Locators carry workspace paths even when the reader never opens a claim.
// Source withdrawal must isolate a reader that restated that path too.
func locatorPrivacyFixture(t *testing.T, qualified bool) (*cognitionFixture, string, string, string) {
	t.Helper()
	f := newCognitionFixture(t, true)
	path := "CF-BASE-001-private-project-path.txt"
	writeFile(t, filepath.Join(f.root, path), "8080")
	source := f.run(t, "inspect project", cogAnswer("configuration inspected"))
	f.propose(func(refs []string) []string {
		ref := refOf(t, refs, source)
		if qualified {
			return []string{factJSON("service port", []string{ref}, []string{path}, portFact("8080"))}
		}
		return []string{candidateJSON("procedure", "project procedure", "inspect configuration", ref, []string{path})}
	})
	report := f.maintain(t)
	if len(report.Inserted) != 1 || (qualified && report.Qualified != 1) {
		t.Fatalf("locator fixture adoption: %+v", report)
	}
	return f, source, report.Inserted[0], path
}

func TestCognitionLocatorPrivacyIsolatesRestatingReaders(t *testing.T) {
	for _, exit := range []string{"query", "list"} {
		t.Run(exit, func(t *testing.T) {
			f, source, id, path := locatorPrivacyFixture(t, exit == "query")
			p := &cognitionProvider{respond: func(n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 0 {
					assertNoCognitionNotice(t, req, path, id)
					if exit == "query" {
						return cogCall("read_knowledge", `{"query":"service port"}`), nil
					}
					return cogCall("read_knowledge", `{}`), nil
				}
				visible := cogToolResult(t, req)
				if !strings.Contains(visible, path) {
					t.Errorf("%s did not expose the locator path: %q", exit, visible)
				}
				return cogFinal("The project path is " + path), nil
			}}
			readerID := f.run(t, "use project locators", p)
			if _, err := f.engine.DeleteSession(context.Background(), source, WorktreeCleanup{}); err != nil {
				t.Fatal(err)
			}
			if withdrawn, err := f.engine.store.SessionWithdrawn(context.Background(), readerID); err != nil || !withdrawn {
				t.Fatalf("%s-only reader can re-export a deleted source path: withdrawn=%v err=%v", exit, withdrawn, err)
			}
			if view, err := f.engine.ReadThread(context.Background(), readerID); err != nil || !view.Withdrawn || strings.Contains(fmt.Sprint(view), path) {
				t.Fatalf("reader exported after deletion: %+v %v", view, err)
			}
			cont := cogAnswer("continued")
			if _, err := f.engine.runAgentWith(context.Background(), readerID, cont, AgentOptions{Input: "continue", MaxSteps: 2}); !errors.Is(err, session.ErrFenced) || len(cont.requests) != 0 {
				t.Fatalf("deleted locator reached a later request: err=%v requests=%d", err, len(cont.requests))
			}
		})
	}
}

func TestCognitionLocatorPrivacyHidesWithdrawnPaths(t *testing.T) {
	f, source, _, path := locatorPrivacyFixture(t, false)
	if _, err := f.engine.store.RevokeSession(context.Background(), source, "test"); err != nil {
		t.Fatal(err)
	}
	list, err := f.engine.ReadKnowledge(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(list), path) {
		t.Fatalf("withdrawn locator still exports its private path: %+v", list)
	}
}

func TestCognitionUnusedLocatorDoesNotFenceStart(t *testing.T) {
	f, source, id, path := locatorPrivacyFixture(t, true)
	h, err := f.engine.NewSession(context.Background(), SessionOptions{Goal: "use the service port"})
	if err != nil {
		t.Fatal(err)
	}
	testHookBeforeBeginRun = func() {
		if _, err := f.engine.store.RevokeSession(context.Background(), source, "test"); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { testHookBeforeBeginRun = nil })
	p := cogAnswer("done")
	_, err = f.engine.runAgentWith(context.Background(), h.ID, p, AgentOptions{MaxSteps: 2})
	if err != nil || len(p.requests) != 1 {
		t.Fatalf("unrequested locator blocked Start: err=%v requests=%d", err, len(p.requests))
	}
	assertNoCognitionNotice(t, p.request(t, 0), path, id)
	if n := countRows(t, f.engine, `SELECT count(*) FROM session_messages WHERE session_id=? AND instr(json,?)>0`, h.ID, path); n != 0 {
		t.Fatalf("Start persisted %d revoked notices", n)
	}
	if obs := f.observations(t, id); len(obs) != 1 || obs[0].Purpose != session.ObservationAdoption {
		t.Fatalf("unrequested revalidation: %+v", obs)
	}
}

func TestCognitionHostPreparationOnlyPullsOnRequest(t *testing.T) {
	f, source, id, path := locatorPrivacyFixture(t, true)
	maintainer := f.candidate(t, id).MaintenanceSessionID
	idle := newTestSession(t, f.engine, "use the service port").ID
	_, requests := hostToolRequests(t, f.engine, idle)
	assertNoCognitionNotice(t, requests[0], path, id, maintainer)
	if view := f.hostView(t, id); view.Applicability != knowledge.Unknown {
		t.Fatalf("diagnostic read borrowed a run's check: %+v", view)
	}
	if obs := f.observations(t, id); len(obs) != 1 || obs[0].Purpose != session.ObservationAdoption {
		t.Fatalf("host preparation or diagnostic read ran a check: %+v", obs)
	}
	const deps = `SELECT count(*) FROM derived_origins WHERE session_id=? AND source_kind='session' AND source_ref=?`
	if n := countRows(t, f.engine, deps, idle, maintainer); n != 0 {
		t.Fatalf("non-reader acquired %d dependencies", n)
	}
	active := newTestSession(t, f.engine, "use the service port").ID
	run, requests := hostToolRequests(t, f.engine, active, cogCall("read_knowledge", `{}`))
	assertNoCognitionNotice(t, requests[0], path, id, maintainer)
	list := listedKnowledge(t, requests[1], "call_1")
	if listedApplicability(list, id) != knowledge.Current || !strings.Contains(cogToolResult(t, requests[1]), path) {
		t.Fatalf("hosted pull: %+v", list)
	}
	if obs := f.observations(t, id); len(obs) != 2 || obs[0].SessionID != active || obs[0].RunID != run.RunID || obs[0].Purpose != session.ObservationRevalidation {
		t.Fatalf("hosted revalidation: %+v", obs)
	}
	if n := countRows(t, f.engine, deps, active, maintainer); n == 0 {
		t.Fatal("list-only reader lost its dependency on the maintenance session")
	}
	if n := countRows(t, f.engine, `SELECT count(*) FROM session_messages WHERE session_id IN (?,?) AND json_extract(json,'$.origin')='knowledge'`, active, idle); n != 0 {
		t.Fatalf("host preparation persisted %d notices", n)
	}
	if _, err := f.engine.RevokeSource(t.Context(), SourceSession, source, "withdraw"); err != nil {
		t.Fatal(err)
	}
	const fenced = `SELECT count(*) FROM source_fences WHERE scope_kind='session' AND scope_ref=? AND state='active'`
	if countRows(t, f.engine, fenced, active) == 0 || countRows(t, f.engine, fenced, idle) != 0 {
		t.Fatal("source fences did not distinguish the explicit reader from the non-reader")
	}
}

func TestCognitionLocatorPrivacyRefusesRevokedListCommit(t *testing.T) {
	f, source, _, path := locatorPrivacyFixture(t, false)
	h, err := f.engine.NewSession(context.Background(), SessionOptions{Goal: "list project knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	testHookBeforeToolCommit = func() {
		if _, err := f.engine.store.RevokeSession(context.Background(), source, "test"); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { testHookBeforeToolCommit = nil })
	p := scripted(func(protocol.ProviderRequest) protocol.ProviderResponse { return cogCall("read_knowledge", `{}`) })
	_, err = f.engine.runAgentWith(context.Background(), h.ID, p, AgentOptions{MaxSteps: 3})
	if !errors.Is(err, session.ErrFenced) || len(p.requests) != 1 {
		t.Fatalf("list read before revocation committed afterwards: err=%v requests=%d", err, len(p.requests))
	}
	if n := countRows(t, f.engine, `SELECT count(*) FROM session_messages WHERE session_id=? AND role='tool' AND instr(json,?)>0`, h.ID, path); n != 0 {
		t.Fatalf("refused tool commit persisted %d private list results", n)
	}
}
