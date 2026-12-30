//go:build darwin || linux

package opencodeimport

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/pluginapi"
)

func tempRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB", "")
	t.Setenv("XDG_DATA_HOME", dir)
	return dir
}

func put(t *testing.T, root, rel, data string) {
	t.Helper()
	file := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func fixtureDB(t *testing.T, dir, schema string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	uri := &url.URL{Scheme: "file", Path: filepath.Join(dir, "opencode.db")}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func load(t *testing.T, req pluginapi.ImportLoadRequest) *pluginapi.ImportBundle {
	t.Helper()
	b, err := (Plugin{}).LoadSession(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	sum, size, err := Snapshot(t.Context(), req)
	if err != nil || len(sum) != 64 || size <= 0 || sum != b.Root.SHA256 || size != b.Root.Size {
		t.Fatalf("independent snapshot %s/%d vs %+v: %v", sum, size, b.Root, err)
	}
	return b
}

const v1Schema = `CREATE TABLE session(id TEXT PRIMARY KEY,title TEXT,directory TEXT,parent_id TEXT,time_created INTEGER,time_updated INTEGER,revert TEXT);
CREATE TABLE message(id TEXT PRIMARY KEY,session_id TEXT,time_created INTEGER,data TEXT);
CREATE TABLE part(id TEXT PRIMARY KEY,session_id TEXT,message_id TEXT,data TEXT);`

func TestOpenCodeSQLiteHistoryAndSnapshot(t *testing.T) {
	data := filepath.Join(tempRoot(t), "fixture #1?mode=rw")
	t.Setenv("XDG_DATA_HOME", data)
	dir := filepath.Join(data, "opencode")
	db := fixtureDB(t, dir, `PRAGMA journal_mode=WAL;`+v1Schema+`
INSERT INTO session VALUES('ses_main','Stored name','/work',NULL,1000,4000,'{"messageID":"msg_4"}'),
 ('ses_other','Other','/other',NULL,1000,2000,NULL),('ses_child','Child','/work','ses_main',2000,3000,NULL);
INSERT INTO message VALUES('msg_1','ses_main',1000,'{"role":"user","summary":{"title":"not the session title"}}'),
 ('msg_2','ses_main',2000,'{"role":"assistant","providerID":"local","modelID":"model"}'),
 ('msg_3','ses_main',3000,'{"role":"assistant","summary":true}'),
 ('msg_4','ses_main',4000,'{"role":"user"}'),
 ('msg_c','ses_child',2200,'{"role":"assistant"}'),('msg_o','ses_other',1000,'{"role":"user"}');
INSERT INTO part VALUES('prt_a','ses_main','msg_1','{"type":"text","text":"Show changes"}'),
 ('prt_b','ses_main','msg_1','{"type":"text","synthetic":true,"text":"injection"}'),
 ('prt_e','ses_main','msg_2','{"type":"text","text":"two"}'),
 ('prt_c','ses_main','msg_2','{"type":"text","text":"one"}'),
 ('prt_d','ses_main','msg_2','{"type":"reasoning","text":"hidden"}'),
 ('prt_f','ses_main','msg_2','{"type":"tool","text":"raw tool output"}'),
 ('prt_g','ses_main','msg_2','{"type":"text","ignored":true,"text":"hidden"}'),
 ('prt_h','ses_main','msg_3','{"type":"text","text":"summary"}'),
 ('prt_i','ses_main','msg_4','{"type":"text","text":"reverted"}'),
 ('prt_j','ses_child','msg_c','{"type":"text","text":"child reply"}'),
 ('prt_k','ses_other','msg_o','{"type":"text","text":"different session"}');`)
	put(t, dir, "storage/session/project/ses_main.json", `{"id":"ses_main","title":"stale copy"}`)
	p := Plugin{}
	items, err := p.ListSessions(t.Context(), pluginapi.ImportListRequest{})
	if err != nil || len(items) != 2 || items[0].ID != "ses_main" || items[0].Title != "Stored name" || items[0].Cwd != "/work" || items[0].Children != 1 || items[0].UpdatedAt.UnixMilli() != 4000 {
		t.Fatalf("catalog %+v: %v", items, err)
	}
	req := pluginapi.ImportLoadRequest{Root: dir, Path: items[0].Path}
	b := load(t, req)
	r := b.Root
	if len(r.Messages) != 2 || r.Messages[0].Content != "Show changes" || r.Messages[0].Role != "user" || r.Messages[1].Content != "one\ntwo" || r.Messages[1].Role != "assistant" || r.LastAssistant != "one\ntwo" || r.Model != "local/model" || r.OffBranch != 1 || r.Stats.ThinkingBlocks != 1 || len(r.Messages[1].ToolCalls) != 0 {
		t.Fatalf("visible history: %+v", r)
	}
	if len(b.Children) != 1 || b.Children[0].LastAssistant != "child reply" || b.Children[0].ParentSession != "ses_main" {
		t.Fatalf("child: %+v", b.Children)
	}
	child := pluginapi.ImportLoadRequest{Root: dir, Path: b.Children[0].Path}
	if _, err := p.LoadSession(t.Context(), child); err == nil {
		t.Fatal("selected a child as root")
	}
	if sum, _, err := Snapshot(t.Context(), child); err != nil || sum != b.Children[0].SHA256 {
		t.Fatalf("child verification: %s %v", sum, err)
	}
	if _, err := db.Exec(`UPDATE part SET data='{"type":"text","text":"unrelated"}' WHERE id='prt_k'`); err != nil {
		t.Fatal(err)
	}
	if sum, _, err := Snapshot(t.Context(), req); err != nil || sum != r.SHA256 {
		t.Fatalf("another session changed this snapshot: %v", err)
	}
	if _, err := db.Exec(`UPDATE part SET data='{"type":"text","text":"other reply"}' WHERE id='prt_j'`); err != nil {
		t.Fatal(err)
	}
	if sum, _, err := Snapshot(t.Context(), req); err != nil || sum == r.SHA256 {
		t.Fatalf("child edit escaped consent: %v", err)
	}
}

func TestOpenCodeCurrentSQLiteLayout(t *testing.T) {
	dir := tempRoot(t)
	db := fixtureDB(t, dir, `CREATE TABLE session_v2(id,title,directory,parent_id,time_created,time_updated,revert);
CREATE TABLE session_message(id,session_id,type,seq,data);
CREATE TABLE session_part(session_id,message_id,ordinal,type,data);
INSERT INTO session_v2 VALUES('ses_new','Current','/project',NULL,1000,2000,NULL);
INSERT INTO session_message VALUES('msg_2','ses_new','assistant',2,'{"model":{"id":"latest","providerID":"local"}}'),
 ('msg_1','ses_new','user',1,'{"text":"Hello"}'),('msg_3','ses_new','synthetic',3,'{"text":"hidden"}');
INSERT INTO session_part VALUES('ses_new','msg_2',1,'text','{"type":"text","text":"Visible"}'),
 ('ses_new','msg_2',0,'reasoning','{"type":"reasoning","text":"hidden"}');`)
	db.Close()
	b := load(t, pluginapi.ImportLoadRequest{Root: dir, Path: filepath.Join(dir, "opencode.db/ses_new")})
	if len(b.Root.Messages) != 2 || b.Root.FirstUser != "Hello" || b.Root.LastAssistant != "Visible" || b.Root.Model != "local/latest" {
		t.Fatalf("v2 history: %+v", b.Root)
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) != 1 {
		t.Fatalf("created SQLite sidecars: %+v: %v", names, err)
	}
}

func TestOpenCodeSplitStoreAndConfinement(t *testing.T) {
	root, other := tempRoot(t), tempRoot(t)
	const rel = "storage/session/proj/ses_one.json"
	for _, dir := range []string{root, other} {
		put(t, dir, rel, `{"id":"ses_one","directory":"/repo","title":"File title","time":{"created":2000,"updated":3000}}`)
		put(t, dir, "storage/message/ses_one/msg_1.json", `{"role":"user","sessionID":"ses_one"}`)
		put(t, dir, "storage/part/msg_1/prt_1.json", `{"type":"text","text":"Hello"}`)
		put(t, dir, "storage/message/ses_one/msg_2.json", `{"role":"assistant","modelID":"file-model"}`)
		put(t, dir, "storage/part/msg_2/prt_2.json", `{"type":"text","text":"Reply"}`)
		put(t, dir, "storage/part/msg_2/prt_3.json", `{"type":"tool","text":"tool payload"}`)
	}
	p := Plugin{}
	items, err := p.ListSessions(t.Context(), pluginapi.ImportListRequest{Root: root})
	if err != nil || len(items) != 1 || items[0].Title != "File title" || items[0].ID != "ses_one" || items[0].Cwd != "/repo" {
		t.Fatalf("catalog: %+v %v", items, err)
	}
	req := pluginapi.ImportLoadRequest{Root: root, Path: items[0].Path}
	b := load(t, req)
	if len(b.Root.Messages) != 2 || b.Root.FirstUser != "Hello" || b.Root.LastAssistant != "Reply" || b.Root.Title != "File title" {
		t.Fatalf("file history: %+v", b.Root)
	}
	put(t, root, "storage/part/msg_2/prt_2.json", `{"type":"text","text":"Other"}`)
	if sum, size, err := Snapshot(t.Context(), req); err != nil || sum == b.Root.SHA256 || size != b.Root.Size {
		t.Fatalf("same-size edit not bound: %v", err)
	}
	for _, bad := range []pluginapi.ImportLoadRequest{{Root: other, Path: req.Path}, {Root: root, Path: root + "/../" + filepath.Base(root) + "/" + rel}, {Root: root, Path: root + "/opencode.db/../ses_one"}, {Root: root, Path: root + "/storage/part/msg_2/prt_2.json"}} {
		if _, err := p.LoadSession(t.Context(), bad); err == nil {
			t.Fatalf("accepted escaped selection: %+v", bad)
		}
	}
	if err := os.Rename(filepath.Join(root, "storage/part/msg_2"), filepath.Join(root, "unselected")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "storage/part/msg_2"), filepath.Join(root, "storage/part/msg_2")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LoadSession(t.Context(), req); err == nil {
		t.Fatal("followed a symlinked part directory")
	}
	if err := os.Symlink(filepath.Join(other, rel), filepath.Join(root, "opencode.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ListSessions(t.Context(), pluginapi.ImportListRequest{Root: root}); err == nil {
		t.Fatal("followed a symlinked database")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Snapshot(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot ignored cancellation: %v", err)
	}
	if _, err := p.LoadSession(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("load ignored cancellation: %v", err)
	}
}
