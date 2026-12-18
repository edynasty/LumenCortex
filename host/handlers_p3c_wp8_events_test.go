package host

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestWP8EventsSearchVisibleLiteralProjection(t *testing.T) {
	rawPayload, err := json.Marshal(map[string]any{
		"label": "Alpha [done] 通过",
		"city":  "МОСКВА ÜBER",
		"expr":  `a < b & c > d "quoted" x\y % _`,
	})
	if err != nil {
		t.Fatal(err)
	}
	event := hostapi.EventEnvelope{
		ID:            "evt-visible-1",
		Type:          "tool.completed",
		SchemaVersion: 1,
		Reliability:   hostapi.ReliabilityDurable,
		SessionID:     "sess-visible-1",
		RunID:         "run-visible-1",
		Data:          rawPayload,
	}
	for _, term := range []string{
		"alpha", "ALPHA", "[done]", "通过", "tool.completed",
		"МОСКВА", "ÜBER", `a < b & c > d`, `"quoted"`, `x\y`, "%", "_",
		"evt-visible-1", "run-visible-1",
	} {
		if !wp8EventMatches(event, term) {
			t.Errorf("visible literal missing: %q", term)
		}
	}
	for _, forbidden := range []string{"[.*]", "u003c", "u0026", "schemaVersion", "sessionId", "dataOmitted", "dataBytes", "resourceRevision", "cursor"} {
		if wp8EventMatches(event, forbidden) {
			t.Errorf("structural or escaped token unexpectedly matched: %q", forbidden)
		}
	}
	event.DataOmitted = true
	event.DataBytes = 70000
	for _, withheld := range []string{"alpha", "МОСКВА", "a < b", "dataOmitted", "dataomitted", "dataBytes", "databytes", "70000"} {
		if wp8EventMatches(event, withheld) {
			t.Fatalf("omitted data or omission metadata matched: %q", withheld)
		}
	}
	if !wp8EventMatches(event, "tool.completed") {
		t.Fatal("visible type skipped together with omitted data")
	}
}
func TestWP8EventsCursorFilterBinding(t *testing.T) {
	facade := &WorkspaceFacade{}
	h := &callEnv{WorkspaceFacade: facade}
	raw, err := h.wp8EventCursor("one", 31337)
	if err != nil {
		t.Fatal(err)
	}
	if pos, err := h.wp8EventPosition("one", raw); err != nil || pos != 31337 {
		t.Fatalf("position: %d %v", pos, err)
	}
	if _, err := h.wp8EventPosition("two", raw); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("wrong filter did not return cursor scope mismatch: %v", err)
	}
}
func TestWP8EventsTaskContextPaginationAndUnavailable(t *testing.T) {
	window := int64(4)
	v := runtime.HostTaskContextWP8{
		HostTaskView: runtime.HostTaskView{SessionID: "s", Version: 1, Resolution: "open", ReadyForReview: true},
		WindowStart:  &window, References: []runtime.HostTaskReferenceWP8{{Kind: "path", Target: "README.md"}, {TargetWithheld: true}},
	}
	out, next, err := wp8ProjectTaskContext(v, 0, 1)
	if err != nil || next != 1 || out.References == nil || len(*out.References) != 1 || (*out.References)[0].Target != "README.md" || out.WindowStartSeq == nil || *out.WindowStartSeq != 4 || !out.ReferenceHasMore {
		t.Fatalf("first page: %+v pos=%d err=%v", out, next, err)
	}
	out, next, err = wp8ProjectTaskContext(v, 1, 1)
	if err != nil || next != 0 || out.References == nil || len(*out.References) != 1 || !(*out.References)[0].TargetWithheld || out.ReferenceHasMore {
		t.Fatalf("last page: %+v pos=%d err=%v", out, next, err)
	}
	v.StateUnavailable = true
	v.WindowStart = nil
	out, next, err = wp8ProjectTaskContext(v, 0, 1)
	if err != nil || next != 0 || !out.StateUnavailable || out.References != nil || out.WindowStartSeq != nil || out.ReadyForReview != nil || out.Resolution != "" {
		t.Fatalf("dependency was not withheld: %+v pos=%d err=%v", out, next, err)
	}
}

func TestWP8EventsHistorySearchEndToEndByteCutRedactionAndCursorOpacity(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx := context.Background()
	if _, err := f.h.Call(ctx, hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: "1.5", ClientName: "WP8 events"})); err != nil {
		t.Fatal(err)
	}
	f.h.SetGrants([]string{hostapi.CapWP8EventsHistorySearch, hostapi.CapSessionsRead, hostapi.CapEventsHistory})
	sid := f.session("events-search")

	db, err := sql.Open("sqlite3", "file:"+filepath.Join(f.engine.StateInfo().Path, "lumencortex.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	type sqlExecer interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	}
	seq := int64(0)
	insertEventOn := func(exec sqlExecer, id, typ string, data map[string]any) {
		t.Helper()
		seq++
		payload, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := json.Marshal(map[string]any{
			"id":            id,
			"schemaVersion": 1,
			"runId":         "run-1",
			"parentRunId":   "raw-parent-only-99",
			"correlationId": "raw-corr-only-99",
			"causationId":   "raw-cause-only-99",
			"sensitivity":   "metadata",
			"reliability":   "durable",
			"sequence":      seq,
			"seq":           seq,
			"at":            time.Date(2026, 12, 18, 1, 2, 3, 0, time.UTC),
			"type":          typ,
			"sessionId":     sid,
			"data":          json.RawMessage(payload),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := exec.ExecContext(ctx, `INSERT INTO runtime_events(id,session_id,run_id,sequence,type,event_json) VALUES(?,?,?,?,?,?)`,
			id, sid, "run-1", seq, typ, string(doc)); err != nil {
			t.Fatal(err)
		}
	}

	insertEventOn(db, "e-meta", "tool.completed", map[string]any{"msg": `МОСКВА <tag> & "q" 通过`})
	if _, err := conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}
	insertEventOn(conn, "e-omitted", "tool.completed", map[string]any{
		"secret": "WITHHELD_NEEDLE_991",
		"pad":    strings.Repeat("x", hostapi.MaxEventDataBytes+256),
	})
	_, _ = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = OFF`)
	const totalBig = 45
	for i := 0; i < totalBig; i++ {
		insertEventOn(db, fmt.Sprintf("e-big-%02d", i), "tool.big", map[string]any{
			"hit": "BYTE_CUT_NEEDLE",
			"pad": strings.Repeat("p", 13<<10),
		})
	}

	search := func(req hostapi.WP8EventsHistorySearchRequest) (hostapi.WP8EventsHistorySearchResponse, error) {
		t.Helper()
		req.Scope = hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sid}
		raw, err := f.h.Call(ctx, hostapi.MethodWP8EventsHistorySearch, mustJSON(t, req))
		if err != nil {
			return hostapi.WP8EventsHistorySearchResponse{}, err
		}
		var out hostapi.WP8EventsHistorySearchResponse
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out, nil
	}

	// Non-Latin uppercase & HTML metacharacter matching + cursor opacity check.
	for _, needle := range []string{"МОСКВА", `<tag> & "q"`, "通过"} {
		res, err := search(hostapi.WP8EventsHistorySearchRequest{Search: needle})
		if err != nil || len(res.Events) != 1 || res.Events[0].ID != "e-meta" {
			t.Fatalf("needle %q: got=%+v err=%v", needle, res.Events, err)
		}
		encodings := []string{
			needle,
			strings.ToLower(needle),
			hex.EncodeToString([]byte(needle)),
			base64.StdEncoding.EncodeToString([]byte(needle)),
			base64.RawURLEncoding.EncodeToString([]byte(needle)),
		}
		for _, token := range []string{res.NextCursor, res.HighWatermark, res.PrunedThrough, res.Filter, res.Events[0].Cursor} {
			for _, enc := range encodings {
				if enc != "" && strings.Contains(token, enc) {
					t.Fatalf("cursor/filter token %q leaked search term %q (%q)", token, needle, enc)
				}
			}
		}
	}

	// Omitted payload, omission metadata, and underlying raw event_json wrapper keys must NEVER match.
	for _, forbidden := range []string{"WITHHELD_NEEDLE_991", "dataOmitted", "dataBytes", "raw-parent-only-99", "raw-corr-only-99", "raw-cause-only-99", "parentRunId", "correlationId", "sensitivity", "metadata"} {
		res, err := search(hostapi.WP8EventsHistorySearchRequest{Search: forbidden})
		if err != nil || len(res.Events) != 0 {
			t.Fatalf("forbidden needle %q matched %d events (err=%v)", forbidden, len(res.Events), err)
		}
	}

	// Byte-cut pagination: 45 x ~13 KiB > 512 KiB cap; NextCursor must equal last kept hit's Cursor and resume cleanly.
	p1, err := search(hostapi.WP8EventsHistorySearchRequest{Search: "BYTE_CUT_NEEDLE", Type: "tool.big", Limit: 100})
	if err != nil || !p1.HasMore || len(p1.Events) == 0 || len(p1.Events) >= totalBig {
		t.Fatalf("expected byte-cut first page: count=%d hasMore=%t err=%v", len(p1.Events), p1.HasMore, err)
	}
	if p1.NextCursor != p1.Events[len(p1.Events)-1].Cursor {
		t.Fatalf("byte-cut NextCursor %q != last kept hit cursor %q", p1.NextCursor, p1.Events[len(p1.Events)-1].Cursor)
	}
	if _, err := search(hostapi.WP8EventsHistorySearchRequest{Search: "CHANGED_NEEDLE", Type: "tool.big", After: p1.NextCursor}); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("changed search term must fail CURSOR_SCOPE_MISMATCH, got %v", err)
	}
	if _, err := search(hostapi.WP8EventsHistorySearchRequest{Search: "BYTE_CUT_NEEDLE", Type: "tool.completed", After: p1.NextCursor}); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("changed type filter must fail CURSOR_SCOPE_MISMATCH, got %v", err)
	}
	p2, err := search(hostapi.WP8EventsHistorySearchRequest{Search: "BYTE_CUT_NEEDLE", Type: "tool.big", After: p1.NextCursor, Limit: 100})
	if err != nil || p2.HasMore || len(p1.Events)+len(p2.Events) != totalBig {
		t.Fatalf("second page did not complete exact %d hits: p1=%d p2=%d hasMore=%t err=%v", totalBig, len(p1.Events), len(p2.Events), p2.HasMore, err)
	}
	for i, ev := range append(p1.Events, p2.Events...) {
		want := fmt.Sprintf("e-big-%02d", i)
		if ev.ID != want {
			t.Fatalf("hit %d ID=%q, want %q", i, ev.ID, want)
		}
	}

	// Retention gap -> CURSOR_EXPIRED.
	if _, err := db.ExecContext(ctx, `INSERT INTO runtime_event_retention(session_id, pruned_through) VALUES(?, 10)`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := search(hostapi.WP8EventsHistorySearchRequest{Search: "BYTE_CUT_NEEDLE", Type: "tool.big", After: p1.Events[0].Cursor}); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("pruned cursor must fail CURSOR_EXPIRED, got %v", err)
	}
}

func TestWP8ReadScopedAndWorktreesInspectAllFormsAndMissingCheckout(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx := context.Background()
	ws := f.h.facade.WorkspacePath()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "wp8@example.com"},
		{"config", "user.name", "wp8"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "shared.txt"), []byte("main-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "shared.txt"}, {"commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	if _, err := f.h.Call(ctx, hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: "1.5", ClientName: "WP8 worktrees"})); err != nil {
		t.Fatal(err)
	}
	f.h.SetGrants([]string{
		hostapi.CapWP8ReadScoped, hostapi.CapWP8WorktreesInspect,
		hostapi.CapSessionsRead, hostapi.CapFilesRead,
	})

	s1 := f.session("wt-owner")
	wt1, err := f.engine.AttachWorktree(ctx, s1, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt1.Path, "shared.txt"), []byte("wt-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "shared.txt"), []byte("main-dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// CR-05: valid bound checkout read + ordinary missing file -> NOT_FOUND.
	rawRead, err := f.h.Call(ctx, hostapi.MethodWP8ReadScoped, mustJSON(t, hostapi.WP8ReadScopedRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: s1},
		Path:  "shared.txt",
	}))
	if err != nil {
		t.Fatalf("readScoped valid: %v", err)
	}
	if strings.Contains(string(rawRead), ws) || strings.Contains(string(rawRead), wt1.Path) {
		t.Fatalf("readScoped leaked physical path: %s", rawRead)
	}
	var readOut hostapi.WP8ReadScopedResponse
	if err := json.Unmarshal(rawRead, &readOut); err != nil || readOut.CheckoutRef == "" || readOut.File.Content != "wt-v2\n" {
		t.Fatalf("unexpected readScoped response: %+v err=%v", readOut, err)
	}
	if _, err := f.h.Call(ctx, hostapi.MethodWP8ReadScoped, mustJSON(t, hostapi.WP8ReadScopedRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: s1},
		Path:  "does-not-exist.txt",
	})); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("missing file in valid checkout must return NOT_FOUND, got %v", err)
	}

	// worktrees.inspect: S-scoped runtime, inspection, plan + W-scoped conflicts.
	for _, kind := range []string{"runtime", "inspection", "plan"} {
		rawWT, err := f.h.Call(ctx, hostapi.MethodWP8WorktreesInspect, mustJSON(t, hostapi.WP8WorktreesInspectRequest{
			Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: s1},
			Kind:  kind,
		}))
		if err != nil {
			t.Fatalf("worktrees.inspect(%s): %v", kind, err)
		}
		if strings.Contains(string(rawWT), ws) || strings.Contains(string(rawWT), wt1.Path) {
			t.Fatalf("worktrees.inspect(%s) leaked physical path: %s", kind, rawWT)
		}
	}
	rawConflicts, err := f.h.Call(ctx, hostapi.MethodWP8WorktreesInspect, mustJSON(t, hostapi.WP8WorktreesInspectRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID()},
		Kind:  "conflicts",
	}))
	if err != nil {
		t.Fatalf("worktrees.inspect(conflicts): %v", err)
	}
	var conflictsOut hostapi.WP8WorktreesInspectResponse
	if err := json.Unmarshal(rawConflicts, &conflictsOut); err != nil || !conflictsOut.Incomplete || conflictsOut.Conflicts == nil || len(*conflictsOut.Conflicts) != 1 || (*conflictsOut.Conflicts)[0].Path != "shared.txt" {
		t.Fatalf("unexpected conflicts output: %s err=%v", rawConflicts, err)
	}

	// Proven deleted worktree directory -> PRECONDITION_FAILED{reason:"worktree_missing"}, zero path/branch leak.
	if err := os.RemoveAll(wt1.Path); err != nil {
		t.Fatal(err)
	}
	_, err = f.h.Call(ctx, hostapi.MethodWP8ReadScoped, mustJSON(t, hostapi.WP8ReadScopedRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: s1},
		Path:  "shared.txt",
	}))
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("deleted worktree must return PRECONDITION_FAILED, got %v", err)
	}
	errBytes, _ := json.Marshal(err)
	if !strings.Contains(string(errBytes), `"worktree_missing"`) || strings.Contains(string(errBytes), wt1.Path) || strings.Contains(string(errBytes), wt1.Branch) {
		t.Fatalf("deleted worktree error details wrong or leaked path/branch: %s", errBytes)
	}

	// Pending provisioning worktree -> PRECONDITION_FAILED{reason:"worktree_not_ready"}.
	sPending := f.session("wt-pending")
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(f.engine.StateInfo().Path, "lumencortex.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pendingPath := filepath.Join(filepath.Dir(wt1.Path), sPending)
	pendingMeta, _ := json.Marshal(map[string]any{
		"runtime": map[string]any{
			"kind":         "worktree_provisioning",
			"path":         pendingPath,
			"branch":       "lcx/pending",
			"owner":        sPending,
			"provisioning": true,
		},
	})
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET metadata_json=? WHERE id=?`, string(pendingMeta), sPending); err != nil {
		t.Fatal(err)
	}
	_, err = f.h.Call(ctx, hostapi.MethodWP8ReadScoped, mustJSON(t, hostapi.WP8ReadScopedRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sPending},
		Path:  "shared.txt",
	}))
	if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("provisioning worktree must return PRECONDITION_FAILED, got %v", err)
	}
	errBytes, _ = json.Marshal(err)
	if !strings.Contains(string(errBytes), `"worktree_not_ready"`) || strings.Contains(string(errBytes), pendingPath) || strings.Contains(string(errBytes), "lcx/pending") {
		t.Fatalf("provisioning worktree error details wrong or leaked path/branch: %s", errBytes)
	}
}

func TestWP8MalformedSQLiteJSONAcrossTaskSubagentsAndChecks(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx := context.Background()
	ws := f.h.facade.WorkspacePath()
	const rawSecretArgv = "echo SECRET_CHECK_ARGV_9001"
	if err := os.WriteFile(filepath.Join(ws, config.FileName), []byte(`{"checks":{"gate":{"kind":"test","command":"`+rawSecretArgv+`"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.Call(ctx, hostapi.MethodHandshake, mustJSON(t, hostapi.HandshakeRequest{HostAPI: "1.5", ClientName: "WP8 json-guards"})); err != nil {
		t.Fatal(err)
	}
	f.h.SetGrants([]string{
		hostapi.CapWP8TaskContextView, hostapi.CapWP8SubagentsTreeDetail, hostapi.CapWP8ChecksSessionDetail,
		hostapi.CapSessionsRead, hostapi.CapTaskView, hostapi.CapSubagentsRead, hostapi.CapChecksSessionRead,
	})

	// CR-10 checks.sessionDetail: inert commandSummary, zero raw argv leakage.
	parent := f.session("parent-checks")
	rawChecks, err := f.h.Call(ctx, hostapi.MethodWP8ChecksSessionDetail, mustJSON(t, hostapi.WP8ChecksSessionDetailRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: parent},
	}))
	if err != nil {
		t.Fatalf("checks.sessionDetail: %v", err)
	}
	if strings.Contains(string(rawChecks), rawSecretArgv) || strings.Contains(string(rawChecks), ws) {
		t.Fatalf("checks.sessionDetail leaked raw argv or workspace path: %s", rawChecks)
	}
	var checksOut hostapi.WP8ChecksSessionDetailResponse
	if err := json.Unmarshal(rawChecks, &checksOut); err != nil || len(checksOut.Checks) != 1 || checksOut.Checks[0].CommandSummary != "configured command" || checksOut.TrustActionAllowed {
		t.Fatalf("unexpected checks.sessionDetail projection: %+v err=%v", checksOut, err)
	}

	// Seed '{bad', '[]', 'null', '123' across CR-03 subagents and CR-12 task.contextView SQLite JSON columns.
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(f.engine.StateInfo().Path, "lumencortex.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	noticeBad := []string{`{"source":999,"status":["bad"]}`, `[]`, `null`, `123`}
	for i, bad := range []string{`{bad`, `[]`, `null`, `123`} {
		child := f.session(fmt.Sprintf("child-%d", i))
		if _, err := conn.ExecContext(ctx, `INSERT INTO session_relations(child_session_id,parent_session_id,kind,created_at,metadata_json) VALUES(?,?,'subagent',?,?)`,
			child, parent, now, bad); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sessions SET usage_json=? WHERE id=?`, bad, child); err != nil {
			t.Fatal(err)
		}
		taskSess := f.session(fmt.Sprintf("task-bad-%d", i))
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_states(session_id,version,created_at,reason,json) VALUES(?,1,?,'user',?)`,
			taskSess, now, bad); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id,notification_id,created_at,json) VALUES(?,?,?,?)`,
			taskSess, fmt.Sprintf("%032x", i+1), now, noticeBad[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id,notification_id,created_at,json) VALUES(?,NULL,?,?)`,
			taskSess, now, bad); err != nil {
			t.Fatal(err)
		}
		rawTask, err := f.h.Call(ctx, hostapi.MethodWP8TaskContextView, mustJSON(t, hostapi.WP8TaskContextViewRequest{
			Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: taskSess},
		}))
		if err != nil {
			t.Fatalf("task.contextView failed on malformed JSON %q: %v", bad, err)
		}
		var taskOut hostapi.WP8TaskContextViewResponse
		if err := json.Unmarshal(rawTask, &taskOut); err != nil || !taskOut.StateUnavailable || taskOut.NotificationsOmitted != 1 {
			t.Fatalf("task.contextView wrong degraded response for %q: %+v err=%v", bad, taskOut, err)
		}
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA ignore_check_constraints = OFF`)

	rawTree, err := f.h.Call(ctx, hostapi.MethodWP8SubagentsTreeDetail, mustJSON(t, hostapi.WP8SubagentsTreeDetailRequest{
		Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: parent},
	}))
	if err != nil {
		t.Fatalf("subagents.tree.detail failed on malformed relation/usage JSON: %v", err)
	}
	var treeOut hostapi.WP8SubagentsTreeDetailResponse
	if err := json.Unmarshal(rawTree, &treeOut); err != nil || len(treeOut.Nodes) != 4 {
		t.Fatalf("unexpected subagents.tree.detail output: %+v err=%v", treeOut, err)
	}
}
