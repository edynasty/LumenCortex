//go:build darwin || linux

package chatimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

func testHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

func writeSession(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

const claudeFile = `{"type":"file-history-snapshot","snapshot":{"title":"PRIVATE"}}
{"type":"user","sessionId":"native","uuid":"u","cwd":"/work dir","timestamp":"2025-02-01T00:00:00Z","message":{"role":"user","content":"Review this"}}
{"type":"assistant","sessionId":"native","uuid":"old","parentUuid":"u","message":{"role":"assistant","content":"PRIVATE discarded"}}
{"type":"assistant","sessionId":"native","uuid":"tool","parentUuid":"u","message":{"role":"assistant","content":[{"type":"tool_use","input":{"text":"PRIVATE"}},{"type":"thinking","thinking":"PRIVATE"}]}}
{"type":"user","sessionId":"native","uuid":"result","parentUuid":"tool","message":{"role":"user","content":[{"type":"tool_result","content":"PRIVATE"}]}}
{"type":"user","sessionId":"native","uuid":"hidden","parentUuid":"result","isMeta":true,"message":{"role":"user","content":"PRIVATE"}}
{"type":"assistant","sessionId":"native","uuid":"a","parentUuid":"hidden","timestamp":"2025-02-01T00:00:01Z","message":{"role":"assistant","model":"test","content":[{"type":"text","text":"Looks good","signature":"PRIVATE"}]}}
{"type":"custom-title","sessionId":"native","customTitle":"Review changes"}
`

const codexFile = `{"type":"session_meta","payload":{"id":"native","timestamp":"2025-02-01T00:00:00Z","cwd":"/work dir","base_instructions":{"text":"PRIVATE"}}}
{"type":"turn_context","payload":{"model":"test","developer_instructions":"PRIVATE"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for PRIVATE"}]}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"PRIVATE"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Review this"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"Review this"}}
{"type":"response_item","payload":{"type":"function_call_output","output":"PRIVATE"}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"text":"PRIVATE"}],"encrypted_content":"PRIVATE"}}
{"type":"event_msg","payload":{"type":"agent_reasoning","message":"PRIVATE"}}
{"type":"response_item","timestamp":"2025-02-01T00:00:01Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Looks good"}]}}
{"type":"event_msg","payload":{"type":"agent_message","message":"Looks good"}}
`

const vsLog = `{"kind":0,"v":{"version":3,"creationDate":1738368000000,"sessionId":"native","requests":[],"inputState":{"inputText":"PRIVATE"}}}
{"kind":2,"k":["requests"],"v":[{"message":{"text":"Review this"},"modelId":"test","response":[{"kind":"thinking","value":"PRIVATE"},{"value":"PRIVATE uncommitted"}]},{"message":{"text":"PRIVATE"}}]}
{"kind":2,"k":["requests"],"i":1}
{"kind":2,"k":["requests",0,"response"],"i":1,"v":[{"kind":"toolInvocationSerialized","value":"PRIVATE"},{"value":"Looks "},{"value":"bad"}]}
{"kind":1,"k":["requests",0,"response",3,"value"],"v":"good"}
{"kind":1,"k":["requests",0,"responseTimestamp"],"v":1738368001000}
{"kind":2,"k":["requests"],"v":[{"message":{"text":"PRIVATE"},"response":[{"value":"PRIVATE"}]}]}
{"kind":1,"k":["requests",1,"hiddenFromTranscript"],"v":true}
{"kind":1,"k":["customTitle"],"v":"PRIVATE"}
{"kind":3,"k":["customTitle"]}
`

func TestLocalVisibleHistory(t *testing.T) {
	for _, tc := range []struct {
		src              source
		path, data, name string
	}{
		{Claude, "-work/native.jsonl", claudeFile, "Review changes"},
		{Codex, "2025/02/01/rollout-native.jsonl", codexFile, "Review this"},
		{VSCode, "workspaceStorage/ws/chatSessions/native.jsonl", vsLog, "Review this"},
		{VSCode, "globalStorage/emptyWindowChatSessions/native.json", `{
			"version":3,"sessionId":"native","creationDate":1738368000000,"workingDirectory":"file:///work%20dir",
			"requests":[{"message":{"text":"Review this"},"modelId":"test","responseTimestamp":1738368001000,
			"response":[{"kind":"thinking","value":"PRIVATE"},{"kind":"markdownContent","content":{"value":"Looks good"}}]}]}`, "Review this"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			home := testHome(t)
			root := tc.src.ImportSource().DefaultRoot
			if !strings.HasPrefix(root, home+"/") {
				t.Fatal("default root was not confined to test home")
			}
			ctx := t.Context()
			if items, err := tc.src.ListSessions(ctx, pluginapi.ImportListRequest{}); err != nil || len(items) != 0 {
				t.Fatalf("missing root: %+v, %v", items, err)
			}
			file := writeSession(t, root, tc.path, tc.data)
			if strings.HasPrefix(tc.path, "workspaceStorage/") {
				writeSession(t, root, "workspaceStorage/ws/workspace.json", `{"folder":"file:///work%20dir"}`)
			}
			items, err := tc.src.ListSessions(ctx, pluginapi.ImportListRequest{})
			if err != nil || len(items) != 1 || items[0].ID != "native" || items[0].Path != file || items[0].Cwd != "/work dir" || strings.Contains(items[0].Title, "PRIVATE") {
				t.Fatalf("list: %+v, %v", items, err)
			}
			if tc.src != VSCode && items[0].Title != tc.name {
				t.Fatalf("catalog title %q, want %q", items[0].Title, tc.name)
			}
			b, err := tc.src.LoadSession(ctx, pluginapi.ImportLoadRequest{Path: file})
			if err != nil {
				t.Fatal(err)
			}
			r := b.Root
			if r.SourceID != items[0].ID || r.Title != tc.name || r.Cwd != items[0].Cwd || r.Model != "test" || r.FirstUser != "Review this" || r.LastAssistant != "Looks good" ||
				r.Stats.UserMessages != 1 || r.Stats.AssistantMessages != 1 || r.Stats.ThinkingBlocks != 1 || len(r.Messages) != 2 || r.Messages[0].Role != "user" || r.Messages[1].Role != "assistant" {
				t.Fatalf("incorrect visible history: %+v", r)
			}
			if tc.src == Claude && r.OffBranch != 1 {
				t.Fatalf("abandoned branch: %d", r.OffBranch)
			}
			if !r.CreatedAt.Equal(time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)) || r.UpdatedAt.Sub(r.CreatedAt) != time.Second {
				t.Fatalf("timestamps: %v to %v", r.CreatedAt, r.UpdatedAt)
			}
			raw, err := json.Marshal(b)
			if err != nil || strings.Contains(string(raw), "PRIVATE") {
				t.Fatal("hidden context escaped into the bundle")
			}
			digest := sha256.Sum256([]byte(tc.data))
			after, err := os.ReadFile(file)
			if err != nil || string(after) != tc.data || r.SHA256 != hex.EncodeToString(digest[:]) || r.Size != int64(len(tc.data)) {
				t.Fatal("import modified the source or reported a different snapshot")
			}
		})
	}
}

func TestLocalDiscoveryAndConfinement(t *testing.T) {
	home := testHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "alt"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "custom"))
	root := filepath.Join(home, "alt", "projects")
	if Claude.ImportSource().DefaultRoot != root || Codex.ImportSource().DefaultRoot != filepath.Join(home, "custom", "sessions") {
		t.Fatal("config overrides not used")
	}
	first := writeSession(t, root, "project/one.jsonl", claudeFile)
	last := writeSession(t, root, "project/copy.jsonl", claudeFile)
	old := time.Unix(1, 0)
	if err := os.Chtimes(first, old, old); err != nil {
		t.Fatal(err)
	}
	child := writeSession(t, root, "project/s/subagents/agent-child.jsonl", claudeFile)
	outside := writeSession(t, home, "elsewhere/other.jsonl", strings.ReplaceAll(claudeFile, "native", "external"))
	link := filepath.Join(root, "project", "symlink.jsonl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(root, "project", "hard.jsonl")
	if err := os.Link(outside, hard); err != nil {
		t.Fatal(err)
	}
	bad := writeSession(t, root, "project/bad.jsonl", `{"type":"user","sessionId":"../bad","message":{"role":"user","content":"x"}}`)
	items, err := Claude.ListSessions(t.Context(), pluginapi.ImportListRequest{})
	if err != nil || len(items) != 1 || items[0].Path != last {
		t.Fatalf("expected only newest copy: %+v %v", items, err)
	}
	for _, path := range []string{outside, child, link, hard, bad, "project/../project/one.jsonl"} {
		if _, err := Claude.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Path: path}); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Claude.ListSessions(ctx, pluginapi.ImportListRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored list cancellation")
	}
	if _, err := Claude.LoadSession(ctx, pluginapi.ImportLoadRequest{Path: first}); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored load cancellation")
	}
}

func TestLocalCodexRollbackAndHiddenInput(t *testing.T) {
	root := testHome(t)
	data := `{"type":"session_meta","payload":{"id":"legacy","cwd":"/project"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>PRIVATE"},{"type":"input_text","text":"Hello"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hi"}]}}
{"type":"event_msg","payload":{"type":"agent_message","phase":"analysis","message":"PRIVATE"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"PRIVATE"}]}}
{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}`
	path := writeSession(t, root, "2025/02/01/rollout-legacy.jsonl", data)
	b, err := Codex.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Root: root, Path: path})
	if err != nil || len(b.Root.Messages) != 2 || b.Root.Messages[0].Content != "Hello" || b.Root.Messages[1].Content != "Hi" {
		t.Fatalf("invalid historical branch: %+v, %v", b, err)
	}
}

func TestCatalogTitlesUseOnlyActivePrompts(t *testing.T) {
	for _, tc := range []struct {
		src                       source
		path, prefix, replacement string
	}{
		{Codex, "2025/02/01/rollout-native.jsonl", `{"type":"session_meta","payload":{"id":"native"}}
{"type":"event_msg","payload":{"type":"user_message","message":"PRIVATE discarded"}}
`, `{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}
{"type":"event_msg","payload":{"type":"user_message","message":"Active question"}}`},
		{Claude, "project/native.jsonl", `{"type":"user","sessionId":"native","uuid":"old","message":{"role":"user","content":"PRIVATE discarded"}}
{"type":"assistant","sessionId":"native","uuid":"old-reply","parentUuid":"old","message":{"role":"assistant","content":"Discarded reply"}}
`, `{"type":"user","sessionId":"native","uuid":"new","message":{"role":"user","content":"Active question"}}
{"type":"assistant","sessionId":"native","uuid":"new-reply","parentUuid":"new","message":{"role":"assistant","content":"Active reply"}}`},
	} {
		t.Run(string(tc.src), func(t *testing.T) {
			root := testHome(t)
			for _, data := range []string{
				tc.prefix + tc.replacement,
				tc.prefix + `{"type":"padding","data":"` + strings.Repeat("x", maxHeader) + `"}` + "\n" + tc.replacement,
				tc.prefix + `{"type":`,
			} {
				writeSession(t, root, tc.path, data)
				items, err := tc.src.ListSessions(t.Context(), pluginapi.ImportListRequest{Root: root})
				if err != nil || len(items) != 1 {
					t.Fatalf("list: %+v, %v", items, err)
				}
				if data == tc.prefix+tc.replacement {
					if items[0].Title != "Active question" {
						t.Fatalf("active title: %q", items[0].Title)
					}
				} else if !strings.HasPrefix(items[0].Title, tc.src.ImportSource().Name+" · ") {
					t.Fatalf("unverified prompt in title: %q", items[0].Title)
				}
			}
		})
	}
}

func TestVSCodeLargeSnapshotAndSystemInitiatedRequest(t *testing.T) {
	root := testHome(t)
	data := `{"version":3,"requests":[{"isSystemInitiated":true,"message":{"text":"PRIVATE ` + strings.Repeat("x", maxHeader) + `"},"response":[{"value":"Visible reply"}],"metadata":{"sessionId":"wrong","customTitle":"PRIVATE"}}],"sessionId":"native","customTitle":"Workspace chat"}`
	path := writeSession(t, root, "workspaceStorage/ws/chatSessions/native.json", data)
	items, err := VSCode.ListSessions(t.Context(), pluginapi.ImportListRequest{Root: root})
	if err != nil || len(items) != 1 || items[0].ID != "native" || items[0].Title != "Workspace chat" {
		t.Fatalf("large flat snapshot: %+v, %v", items, err)
	}
	b, err := VSCode.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Root: root, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	r := b.Root
	if r.FirstUser != "" || r.Stats.UserMessages != 0 || len(r.Messages) != 1 || r.Messages[0].Role != "assistant" || r.Messages[0].Content != "Visible reply" {
		t.Fatal("system-initiated request text leaked or the independently visible reply was lost")
	}
}

func TestLocalTruncationAndCorruptHistory(t *testing.T) {
	root := testHome(t)
	data := strings.Replace(claudeFile, "Looks good", strings.Repeat("字", 100000), 1) + `{"type":`
	path := writeSession(t, root, "project/one.jsonl", data)
	b, err := Claude.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Root: root, Path: path})
	if err != nil || !b.MaybeRunning || b.Root.Malformed != 1 || b.Root.Stats.TruncatedRows != 1 || len(b.Root.Messages) != 2 {
		t.Fatalf("truncation: %v %v", b, err)
	}
	if text := b.Root.Messages[1].Content; !utf8.ValidString(text) || len(text) > 256<<10 || !strings.HasSuffix(text, "…") {
		t.Fatal("invalid clipped text")
	}
	if err := os.Truncate(path, maxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Claude.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Root: root, Path: path}); !errors.Is(err, safefs.ErrLimit) {
		t.Fatalf("oversize input: %v", err)
	}
	for _, bad := range []string{`{"kind":2,"k":["requests"],"i":-1}`, `{"kind":1,"k":["requests",1000000000],"v":{}}`, `{"kind":`} {
		path := writeSession(t, root, "workspaceStorage/ws/chatSessions/native.jsonl", vsLog+bad)
		if _, err := VSCode.LoadSession(t.Context(), pluginapi.ImportLoadRequest{Root: root, Path: path}); err == nil {
			t.Fatal("a malformed VS Code patch exposed an unverified snapshot")
		}
	}
}
