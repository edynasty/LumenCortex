//go:build darwin || linux

package agyimport

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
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
	return dir
}

func put(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityVisibleHistory(t *testing.T) {
	home := tempRoot(t)
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	file := filepath.Join(dir, "brain/main/.system_generated/logs/transcript_full.jsonl")
	const log = `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"2026-11-22T10:20:00Z","content":"<USER_REQUEST>\nShow the changes\n</USER_REQUEST>\n<ADDITIONAL_METADATA>private metadata</ADDITIONAL_METADATA>"}
{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","thinking":"hidden","tool_calls":[{"name":"shell","args":{"script":"sensitive"}}]}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM_SDK","status":"DONE","content":"hook"}
{"type":"GENERIC","source":"MODEL","status":"DONE","content":"tool output"}
{"type":"USER_INPUT","source":"USER_IMPLICIT","status":"DONE","content":"synthetic"}
{"type":"PLANNER_RESPONSE","source":"MODEL","status":"ERROR","content":"discarded"}
{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","content":"Visible answer","thinking":"private","model":"gemini-test","created_at":"2026-11-22T10:21:00Z"}
{malformed
`
	put(t, file, log)
	put(t, filepath.Join(filepath.Dir(file), "transcript.jsonl"), "stale compact log")
	put(t, filepath.Join(dir, "brain/child/.system_generated/logs/transcript.jsonl"), `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","content":"Child answer"}`)
	put(t, filepath.Join(dir, "conversations/opaque-only.db"), "not a transcript")
	put(t, filepath.Join(dir, "brain/internal/.system_generated/logs/transcript.jsonl"), log)
	put(t, filepath.Join(dir, "cache/conversation_metadata.json"), `{"conversations":{"main":{"summary":{"Title":"stale title"}},"internal":{"is_internal":true}}}`)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries(conversation_id,title,workspace_uris,parent_conversation_id,agent_name,status,killed,last_modified_time);
		INSERT INTO conversation_summaries VALUES('main','Review changes','["file:///workspace/One%20Two"]','','','CASCADE_RUN_STATUS_RUNNING',0,123);
		INSERT INTO conversation_summaries VALUES('internal','Private','[]','','','',0,200);
		INSERT INTO conversation_summaries VALUES('child','Check code','[]','main','reviewer','',1,234);`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	p := Plugin{}
	items, err := p.ListSessions(t.Context(), pluginapi.ImportListRequest{})
	if err != nil || len(items) != 1 || items[0].ID != "main" || items[0].Title != "Review changes" || items[0].Cwd != "/workspace/One Two" || items[0].Path != file || items[0].Children != 1 {
		t.Fatalf("catalog: %+v: %v", items, err)
	}
	bundle, err := p.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	r := bundle.Root
	sum := sha256.Sum256([]byte(log))
	if r.SHA256 != hex.EncodeToString(sum[:]) || r.Size != int64(len(log)) || r.Title != items[0].Title || r.SourceID != "main" || r.Cwd != items[0].Cwd || r.Model != "gemini-test" || r.Malformed != 1 || !bundle.MaybeRunning {
		t.Fatalf("preview: %+v", r)
	}
	if len(r.Messages) != 2 || r.Messages[0].Role != "user" || r.Messages[0].Content != "Show the changes" || r.Messages[1].Role != "assistant" || r.Messages[1].Content != "Visible answer" || len(r.Messages[1].ToolCalls) != 0 || r.FirstUser != r.Messages[0].Content || r.LastAssistant != r.Messages[1].Content {
		t.Fatalf("visible history: %+v", r.Messages)
	}
	if len(bundle.Children) != 1 || bundle.Children[0].LastAssistant != "Child answer" || !bundle.Children[0].Aborted || bundle.Children[0].Agent != "reviewer" {
		t.Fatalf("children: %+v", bundle.Children)
	}
	if _, err := p.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Path: bundle.Children[0].Path}); err == nil {
		t.Fatal("selected a subagent directly")
	}
}

func TestAntigravityConfinementAndCache(t *testing.T) {
	p := Plugin{}
	root, other := tempRoot(t), tempRoot(t)
	const rel = "brain/example/.system_generated/logs/transcript.jsonl"
	for _, dir := range []string{root, other} {
		put(t, filepath.Join(dir, rel), `{"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","content":"Visible prompt","truncated_fields":["content"]}`)
	}
	put(t, filepath.Join(root, "cache/conversation_metadata.json"), `{"conversations":{"example":{"summary":{"Title":"Stored title","WorkspaceURIs":["file:///work"]}}}}`)
	items, err := p.ListSessions(t.Context(), pluginapi.ImportListRequest{Root: root})
	if err != nil || len(items) != 1 || items[0].Title != "Stored title" || items[0].Cwd != "/work" {
		t.Fatalf("cache: %+v: %v", items, err)
	}
	req := pluginapi.ImportLoadRequest{Root: root, Path: items[0].Path}
	b, err := p.LoadSession(t.Context(), req)
	if err != nil || b.Root.FirstUser != "Visible prompt" || b.Root.Stats.TruncatedRows != 1 {
		t.Fatalf("compact log: %+v: %v", b, err)
	}
	for _, bad := range []pluginapi.ImportLoadRequest{{Root: other, Path: req.Path}, {Root: root, Path: root + "/../" + filepath.Base(root) + "/" + rel}, {Root: root, Path: filepath.Join(root, "cache/conversation_metadata.json")}} {
		if _, err := p.LoadSession(t.Context(), bad); err == nil {
			t.Fatalf("accepted escaped selection: %+v", bad)
		}
	}
	if err := os.Remove(req.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, rel), req.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LoadSession(t.Context(), req); err == nil {
		t.Fatal("followed a log symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.ListSessions(ctx, pluginapi.ImportListRequest{Root: root}); !errors.Is(err, context.Canceled) {
		t.Fatalf("list ignored cancellation: %v", err)
	}
	if _, err := p.LoadSession(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("load ignored cancellation: %v", err)
	}
}
