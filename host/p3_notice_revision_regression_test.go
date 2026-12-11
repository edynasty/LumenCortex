package host_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestSolP3TaskRevisionTracksVisibleNoticeState(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	parent, child := h.session("parent"), h.session("child")
	stateDir := h.engine.StateInfo().Path
	db, err := sql.Open("sqlite3", filepath.Join(stateDir, "lumencortex.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const id = "0123456789abcdef0123456789abcdef"
	if _, err := db.ExecContext(ctx, `INSERT INTO task_state_inbox(session_id,created_at,notification_id,json)
		VALUES (?, '2026-12-06T12:00:00Z', ?, json_object('source','execution','sourceId',?,'status','completed','generation',1))`, parent.SessionID, id, child.SessionID); err != nil {
		t.Fatal(err)
	}
	ws := h.client.Workspace()
	ws.SessionID = parent.SessionID
	read := func() hostapi.TaskView {
		t.Helper()
		v, err := h.client.TaskView(ctx, hostapi.TaskViewRequest{Scope: ws})
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Notifications) != 1 || v.Notifications[0].NotificationID != id || v.ResourceRevision == "" {
			t.Fatalf("unexpected visible notice view: %+v", v)
		}
		return v
	}
	prev := read()
	if read().ResourceRevision != prev.ResourceRevision {
		t.Fatal("unchanged view has unstable revision")
	}
	for _, step := range []struct {
		key   string
		value any
		check func(hostapi.TaskNotificationView) bool
	}{
		{"$.attempts", 1, func(n hostapi.TaskNotificationView) bool { return n.Delivered && !n.Acknowledged }},
		{"$.ackRequestId", "notice-ack", func(n hostapi.TaskNotificationView) bool { return n.Delivered && n.Acknowledged && n.Disposition == "" }},
		{"$.disposition", "accepted", func(n hostapi.TaskNotificationView) bool { return n.Acknowledged && n.Disposition == "accepted" }},
	} {
		if _, err := db.ExecContext(ctx, `UPDATE task_state_inbox SET json=json_set(json,?,?) WHERE notification_id=?`, step.key, step.value, id); err != nil {
			t.Fatal(err)
		}
		next := read()
		if next.StoredVersion != prev.StoredVersion || !step.check(next.Notifications[0]) {
			t.Fatalf("fixture did not isolate the %s change: %+v", step.key, next)
		}
		if next.ResourceRevision == prev.ResourceRevision {
			t.Errorf("visible %s change did not invalidate revision", step.key)
		}
		prev = next
	}
	store, err := session.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.RevokeSession(ctx, child.SessionID, "test-source-withdrawal"); err != nil {
		t.Fatal(err)
	}
	fenced := read()
	if !fenced.Notifications[0].Withdrawn || fenced.ResourceRevision == prev.ResourceRevision {
		t.Errorf("source fence did not invalidate visible notice facet: %+v", fenced)
	}
}
