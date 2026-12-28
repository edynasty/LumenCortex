package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// solCR004EnableOnSessionInsert stands in for a second process whose EnableCognition
// commits after the CLI process has opened the workspace and read its settings, but
// before Runtime admission: the durable maintenance row is inserted by the first
// session insert. An owner-controlled trigger makes both writer orders deterministic
// without sleeps, polling or extra activation.
func solCR004EnableOnSessionInsert(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`CREATE TRIGGER sol_cr004_enable_after_setup AFTER INSERT ON sessions
BEGIN
	INSERT INTO maintenance_state(id, project_id, policy_version, updated_at)
	VALUES(1, 'sol-cr004-concurrent-project', 'test', '2026-11-17T00:00:00Z');
END`); err != nil {
		t.Fatalf("create session-insert enablement trigger: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`DROP TRIGGER IF EXISTS sol_cr004_enable_after_setup`); err != nil {
			t.Logf("drop enablement trigger: %v", err)
		}
	})
}

// TestCLICognitionDisabledAdmissionRejectsEnableAfterSetup reproduces SOL-CR-004: the
// CLI requested LCX_COGNITION=0 while cognition was off, another writer enabled the
// database during setup, and the disabled Run must be refused at Runtime admission.
// The refused invocation must make no model request and discard only its own
// still-unstarted session, leaving the concurrent enablement durable.
func TestCLICognitionDisabledAdmissionRejectsEnableAfterSetup(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "admission-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")

	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "admission race must not reach a provider"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	db, _ := openWorkspaceDB(t, ws, false)
	solCR004EnableOnSessionInsert(t, db)

	if _, errOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "agent", "must be refused at admission"); err == nil || !strings.Contains(errOut, "LCX_COGNITION=0 refused") {
		t.Fatalf("expected Runtime admission refusal for LCX_COGNITION=0 after a concurrent enable, got err=%v stderr=%s", err, errOut)
	}
	if reqs := srv.requests(); len(reqs) != 0 {
		t.Fatalf("refused disabled run made %d model requests", len(reqs))
	}
	if got := countTableRows(t, db, "sessions"); got != 0 {
		t.Fatalf("refused agent left %d sessions; only its own unstarted session may be discarded", got)
	}
	if got := countTableRows(t, db, "maintenance_state"); got != 1 {
		t.Fatalf("concurrent enablement must stay durable, maintenance_state rows=%d", got)
	}
	for _, tbl := range []string{"maintenance_sources", "cognition_nodes", "cognition_proposals", "cognition_decisions", "cognition_applications", "derived_origins"} {
		if n := countTableRows(t, db, tbl); n != 0 {
			t.Fatalf("refused disabled run wrote %s=%d", tbl, n)
		}
	}
}

// TestCLICognitionDisabledAdmissionPreservesExistingSession checks that a disabled
// invocation on an enabled database is refused without touching an unrelated existing
// session, and that resuming that session with LCX_COGNITION=0 is refused without
// deleting or rewriting it.
func TestCLICognitionDisabledAdmissionPreservesExistingSession(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	globalFile, ws := isolatedCLIEnv(t)
	initCLIGitRepo(t, ws)
	t.Setenv("LOCAL_TEST_KEY", "preserve-key")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	t.Setenv("LCX_POLICY", "full")

	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "refused runs must not reach a provider"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))

	createdOut, createdErr, err := runCLISubprocess(t, ws, nil, "session-new", "existing session")
	if err != nil {
		t.Fatalf("session-new: %v stderr=%s", err, createdErr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(createdOut), &created); err != nil || created.ID == "" {
		t.Fatalf("decode session-new output %q: %v", createdOut, err)
	}
	if _, enErr, err := runCLISubprocess(t, ws, nil, "cognition", "enable"); err != nil {
		t.Fatalf("cognition enable: %v stderr=%s", err, enErr)
	}
	db, _ := openWorkspaceDB(t, ws, true)

	// A disabled agent invocation on the now-enabled database is refused before setup
	// by the compatibility preflight; it must not touch the unrelated existing session.
	if _, agentErrOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "agent", "new disabled run"); err == nil || !strings.Contains(agentErrOut, "LCX_COGNITION=0 refused") {
		t.Fatalf("expected refusal for a new disabled agent, got err=%v stderr=%s", err, agentErrOut)
	}
	if got := countTableRows(t, db, "sessions"); got != 1 {
		t.Fatalf("refused agent changed the session set: got %d sessions, want the existing one only", got)
	}

	// Resume is a fresh admission too: it refuses and must never delete the session.
	if _, resumeErrOut, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION": "0"}, "resume", created.ID); err == nil || !strings.Contains(resumeErrOut, "LCX_COGNITION=0 refused") {
		t.Fatalf("expected resume refusal for LCX_COGNITION=0, got err=%v stderr=%s", err, resumeErrOut)
	}
	if got := countTableRows(t, db, "sessions"); got != 1 {
		t.Fatalf("refused resume deleted or duplicated the existing session: got %d sessions", got)
	}
	sessionsOut, sessionsErr, err := runCLISubprocess(t, ws, nil, "sessions")
	if err != nil {
		t.Fatalf("sessions: %v stderr=%s", err, sessionsErr)
	}
	var items []lcx.SessionInfo
	if err := json.Unmarshal([]byte(sessionsOut), &items); err != nil {
		t.Fatalf("decode sessions: %v output=%s", err, sessionsOut)
	}
	found := false
	for _, item := range items {
		if item.ID == created.ID {
			found = true
			if item.Status != "created" {
				t.Fatalf("existing session status changed to %q; the refused resume must not start or settle it", item.Status)
			}
		}
	}
	if !found {
		t.Fatalf("existing session %s missing after refused runs", created.ID)
	}
	if reqs := srv.requests(); len(reqs) != 0 {
		t.Fatalf("refused runs made %d model requests", len(reqs))
	}
}

// TestCLICognitionDisabledResumeAdmissionKeepsExistingSession drives the admission
// path a subprocess cannot reach deterministically (a resume has no session insert to
// hang a trigger on): the CLI's executeAgentRun on an already-enabled project must
// surface ErrCognitionPostureConflict, keep the LCX_COGNITION=0 refusal text, and leave
// the resumed session exactly as it found it.
func TestCLICognitionDisabledResumeAdmissionKeepsExistingSession(t *testing.T) {
	_, ws := isolatedCLIEnv(t)
	ctx := context.Background()
	eng, err := lcx.OpenContext(ctx, lcx.Options{Workspace: ws})
	if err != nil {
		t.Fatalf("open engine: %v", err)
	}
	defer eng.Close()
	h, err := eng.NewSession(ctx, lcx.SessionOptions{Goal: "existing resumable session"})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if err := eng.EnableCognition(ctx); err != nil {
		t.Fatalf("enable cognition: %v", err)
	}

	runErr := executeAgentRun(ctx, eng, h.ID, lcx.AgentOptions{}, cliCognitionConfig{}, "resume", false, false)
	if runErr == nil || !errors.Is(runErr, lcx.ErrCognitionPostureConflict) || !strings.Contains(runErr.Error(), "LCX_COGNITION=0 refused") {
		t.Fatalf("resume admission err=%v, want ErrCognitionPostureConflict with the LCX_COGNITION=0 refusal", runErr)
	}
	_, info, err := eng.Session(ctx, h.ID)
	if err != nil {
		t.Fatalf("resumed session disappeared after the refused admission: %v", err)
	}
	if info.Status != "created" {
		t.Fatalf("refused resume changed session status to %q", info.Status)
	}
}
