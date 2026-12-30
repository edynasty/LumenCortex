//go:build unix

package runtime

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHostOpenCodeRecords(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", base)
	t.Setenv("OPENCODE_DB", "")
	root := filepath.Join(base, "opencode")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(root, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE session(id TEXT PRIMARY KEY,title TEXT,directory TEXT,parent_id TEXT,time_created INTEGER,time_updated INTEGER,revert TEXT);
CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,time_created INTEGER,data TEXT);
CREATE TABLE part(id TEXT PRIMARY KEY,session_id TEXT,message_id TEXT,data TEXT);
INSERT INTO session VALUES('ses_one','Example','/work',NULL,1000,2000,NULL);
INSERT INTO message VALUES('msg_one','ses_one',1000,'{"role":"user"}');
INSERT INTO part VALUES('prt_one','ses_one','msg_one','{"type":"text","text":"Hello"}');`)
	e := openImportEngine(t)
	entry := func() HostImportEntry {
		t.Helper()
		c, err := e.HostImportEntries(ctx, "opencode", true, "Example")
		if err != nil || len(c.Entries) != 1 || c.Omitted {
			t.Fatalf("expected one controlled session: %+v, %v", c, err)
		}
		return c.Entries[0]
	}
	selected := entry()
	preview, err := e.HostPreviewImport(ctx, selected)
	if err != nil || preview.FirstUser != "Hello" {
		t.Fatalf("preview: %q, %v", preview.FirstUser, err)
	}
	plan, err := e.HostPrepareImport(ctx, selected, preview.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE part SET data='{"type":"text","text":"Later"}' WHERE id='prt_one'`)
	if _, err := plan.Commit(ctx); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("changed since prepare: %v", err)
	}
	if _, err := e.HostPrepareImport(ctx, entry(), preview.SHA256); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("stale preview: %v", err)
	}
	preview, err = e.HostPreviewImport(ctx, entry())
	if err != nil || preview.FirstUser != "Later" || preview.Source.Imported != nil {
		t.Fatalf("new preview after refusal: %+v, %v", preview, err)
	}
	plan, err = e.HostPrepareImport(ctx, entry(), preview.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO session VALUES('ses_other','Other','/two',NULL,1000,3000,NULL)`)
	if _, err := plan.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	imported := entry()
	if changed, err := e.HostImportChanged(ctx, imported); !imported.AlreadyImported || err != nil || changed {
		t.Fatalf("unrelated edit changed import: %v, %v", changed, err)
	}
	checkList := func(changed bool) {
		t.Helper()
		rows, err := e.ListImportSessions(ctx, "opencode", ImportListOptions{All: true, Query: "Example"})
		if err != nil || len(rows) != 1 || rows[0].Imported == nil || rows[0].Imported.SourceChanged != changed {
			t.Fatalf("direct list (want changed=%t): %+v, %v", changed, rows, err)
		}
	}
	checkList(false)
	exec(`UPDATE part SET data='{"type":"text","text":"Again"}' WHERE id='prt_one'`)
	checkList(true)
	exec(`DELETE FROM part WHERE id='prt_one'`)
	if changed, err := e.HostImportChanged(ctx, imported); err == nil && !changed {
		t.Fatal("removed message part was not detected")
	}
}

func TestHostImportAntigravityChildConsent(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	put := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const child = "brain/sub/.system_generated/logs/transcript.jsonl"
	put("brain/main/.system_generated/logs/transcript.jsonl", `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","content":"Review"}`)
	put("cache/conversation_metadata.json", `{"conversations":{"sub":{"summary":{"ParentConversationID":"main"}}}}`)
	put(child, `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","content":"Prior"}`)
	e := openImportEngine(t)
	ctx := t.Context()
	list, err := e.HostImportEntries(ctx, "agy", true, "")
	if err != nil || len(list.Entries) != 1 {
		t.Fatalf("catalog: %+v, %v", list, err)
	}
	entry := list.Entries[0]
	preview, err := e.HostPreviewImport(ctx, entry)
	if err != nil || len(preview.Children) != 1 {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	put(child, `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","content":"Later"}`)
	if _, err := e.HostPrepareImport(ctx, entry, preview.SHA256); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("changed child accepted: %v", err)
	}
	fresh, err := e.HostPreviewImport(ctx, entry)
	if err != nil || fresh.SHA256 == preview.SHA256 || fresh.Source.Imported != nil {
		t.Fatalf("refreshed preview: %+v, %v", fresh, err)
	}
	plan, err := e.HostPrepareImport(ctx, entry, fresh.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := plan.Commit(ctx); err != nil || result.Sessions != 2 {
		t.Fatalf("commit: %+v, %v", result, err)
	}
}
