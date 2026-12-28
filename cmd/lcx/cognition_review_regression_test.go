package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestSOLCognitionSettingsDoNotBlockInspectionOrDeletion(t *testing.T) {
	_, ws := isolatedCLIEnv(t)
	invalid := []struct {
		name, value string
	}{
		{"LCX_COGNITION", "invalid"},
		{"LCX_COGNITION_MAINTAINER", "invalid"},
		{"LCX_COGNITION_AUTO", "invalid"},
		{"LCX_COGNITION_MAX_STEPS", "-1"},
		{"LCX_COGNITION_TIMEOUT", "invalid"},
	}
	for _, setting := range invalid {
		t.Run(setting.name, func(t *testing.T) {
			env := map[string]string{setting.name: setting.value}
			out, stderr, err := runCLISubprocess(t, ws, env, "health")
			if err != nil {
				t.Fatalf("unrelated cognition setting blocked health: %v stderr=%s", err, stderr)
			}
			var health lcx.Health
			if err := json.Unmarshal([]byte(out), &health); err != nil || health.Database == "" {
				t.Fatalf("health did not report the real database: %s err=%v", out, err)
			}
			out, stderr, err = runCLISubprocess(t, ws, env, "cognition", "status")
			if err != nil || !strings.Contains(out, `"enabled": false`) {
				t.Fatalf("unrelated maintenance setting blocked durable status: %v out=%s stderr=%s", err, out, stderr)
			}
			if _, stderr, err := runCLISubprocess(t, ws, env, "cognition", "enable"); err == nil || !strings.Contains(stderr, setting.name) {
				t.Fatalf("mutating cognition command accepted invalid %s: %v stderr=%s", setting.name, err, stderr)
			}
		})
	}
	out, stderr, err := runCLISubprocess(t, ws, nil, "session-new", "delete this owned diagnostic session")
	if err != nil {
		t.Fatalf("create diagnostic session: %v stderr=%s", err, stderr)
	}
	var created lcx.SessionHandle
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" {
		t.Fatalf("decode created session: %s err=%v", out, err)
	}
	if out, stderr, err := runCLISubprocess(t, ws, map[string]string{"LCX_COGNITION_TIMEOUT": "invalid"}, "session-delete", created.ID); err != nil {
		t.Fatalf("unrelated maintenance setting blocked privacy deletion: %v out=%s stderr=%s", err, out, stderr)
	}
	db, _ := openWorkspaceDB(t, ws, true)
	if got := countTableRows(t, db, "sessions"); got != 0 {
		t.Fatalf("privacy deletion left %d sessions", got)
	}
	if got := countTableRows(t, db, "maintenance_state"); got != 0 {
		t.Fatalf("inspection or deletion enabled cognition: %d", got)
	}
}

func TestSOLCognitionEnablementWaitsForSessionCreation(t *testing.T) {
	globalFile, ws := isolatedCLIEnv(t)
	t.Setenv("LOCAL_TEST_KEY", "sol-local-fixture")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	srv := newScriptedSSEServer(t, func(int, map[string]any) sseReply {
		return sseReply{Text: "ordinary task completed"}
	})
	writeConfig(t, globalFile, globalFor32K(srv.URL))
	db, _ := openWorkspaceDB(t, ws, false)
	if _, err := db.Exec(`CREATE TRIGGER sol_session_creation_fault BEFORE INSERT ON sessions
		WHEN NEW.goal = 'SOL session creation must fail'
		BEGIN SELECT RAISE(ABORT, 'SOL session creation fault'); END`); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runCLISubprocess(t, ws, nil, "agent", "SOL session creation must fail"); err == nil || !strings.Contains(stderr, "SOL session creation fault") {
		t.Fatalf("session creation fault did not reach CLI: %v stderr=%s", err, stderr)
	}
	if got := countTableRows(t, db, "maintenance_state"); got != 0 {
		t.Fatalf("failed NewSession irreversibly enabled cognition: %d", got)
	}
	if got := countTableRows(t, db, "sessions"); got != 0 {
		t.Fatalf("failed creation left %d sessions", got)
	}
	if _, err := db.Exec(`DROP TRIGGER sol_session_creation_fault;
		CREATE TRIGGER sol_enablement_fault BEFORE INSERT ON maintenance_state
		BEGIN SELECT RAISE(ABORT, 'SOL enablement fault'); END`); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runCLISubprocess(t, ws, nil, "agent", "SOL enablement must fail"); err == nil || !strings.Contains(stderr, "SOL enablement fault") {
		t.Fatalf("enablement fault did not reach CLI: %v stderr=%s", err, stderr)
	}
	if got := countTableRows(t, db, "sessions"); got != 0 {
		t.Fatalf("failed activation left an orphan session: %d", got)
	}
	if got := len(srv.requests()); got != 0 {
		t.Fatalf("failed initialization forwarded %d model requests", got)
	}
	if _, err := db.Exec(`DROP TRIGGER sol_enablement_fault`); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := runCLISubprocess(t, ws, nil, "agent", "SOL successful activation"); err != nil {
		t.Fatalf("ordinary activation after failed initialization: %v out=%s stderr=%s", err, out, stderr)
	}
	if got := countTableRows(t, db, "maintenance_state"); got != 1 {
		t.Fatalf("successful activation did not persist exactly one state: %d", got)
	}
	if got := countTableRows(t, db, "sessions"); got != 1 {
		t.Fatalf("successful activation did not retain its session: %d", got)
	}
}

func TestSOLAutoMaintenanceHonorsAgentDeadline(t *testing.T) {
	globalFile, ws := isolatedCLIEnv(t)
	t.Setenv("LOCAL_TEST_KEY", "sol-local-fixture")
	t.Setenv("LCX_DISABLE_STREAMING", "false")
	deadline := time.Now().Add(4 * time.Second)
	maintenanceEnd := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		text := "task completed before deadline"
		if len(wireMaintenanceRefs(body)) > 0 {
			late := time.NewTimer(time.Until(deadline) + 250*time.Millisecond)
			defer late.Stop()
			select {
			case <-r.Context().Done():
				maintenanceEnd <- "cancelled"
				return
			case <-late.C:
				maintenanceEnd <- "completed_after_deadline"
				text = `{"candidates":[]}`
			}
		}
		chunk, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"delta": map[string]any{"role": "assistant", "content": text},
				"finish_reason": "stop",
			}},
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
	}))
	t.Cleanup(srv.Close)
	writeConfig(t, globalFile, globalFor32K(srv.URL))
	out, stderr, err := runCLISubprocess(t, ws, map[string]string{
		"LCX_COGNITION_AUTO": "1",
		"LCX_COGNITION_TIMEOUT": "30s",
		"LCX_DEADLINE": deadline.UTC().Format(time.RFC3339Nano),
	}, "agent", "complete before optional maintenance deadline")
	if err != nil {
		t.Fatalf("secondary maintenance changed original task result: %v out=%s stderr=%s", err, out, stderr)
	}
	var result lcx.AgentResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Status != "completed" {
		t.Fatalf("original completed task was lost: %s err=%v", out, err)
	}
	select {
	case outcome := <-maintenanceEnd:
		if outcome != "cancelled" {
			t.Fatalf("synchronous maintenance ignored LCX_DEADLINE: %s", outcome)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("maintenance request did not report cancellation")
	}
	if !strings.Contains(stderr, "cognitive maintenance warning") {
		t.Fatalf("cancelled maintenance was not observable: %s", stderr)
	}
	db, _ := openWorkspaceDB(t, ws, true)
	var cursor, dirty int64
	var lease, lastError string
	if err := db.QueryRow(`SELECT cursor_revision, dirty_revision, lease_id, last_error FROM maintenance_state`).Scan(&cursor, &dirty, &lease, &lastError); err != nil {
		t.Fatal(err)
	}
	if cursor >= dirty || lease != "" || lastError == "" {
		t.Fatalf("cancelled maintenance lost pending sources or its lease settlement: cursor=%d dirty=%d lease=%q error=%q", cursor, dirty, lease, lastError)
	}
}
