package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/ompsession"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/protocol"
)

// The fixture is the real-format OMP session of internal/ompsession (see its test for what it holds).
const (
	ompFixtureRoot = "../internal/ompsession/testdata/sessions"
	ompFixtureRel  = "-fixture-workspace/2026-10-01T08-00-00-000Z_01a10000-0000-7000-8000-000000000001.jsonl"
	ompFixtureID   = "01a10000-0000-7000-8000-000000000001"
)

var ompSentinels = []string{
	"SECRET_THINKING_SENTINEL", "SECRET_SIGNATURE_SENTINEL", "SECRET_THINKING_SUMMARY", "SECRET_TEXTSIG_SENTINEL",
	"SECRET_PAYLOAD_SENTINEL", "SECRET_COMPACTION_SUMMARY_SENTINEL", "SECRET_SHORT_SUMMARY",
	"SECRET_BRANCH_SUMMARY_SENTINEL", "HIDDEN_REMINDER_SENTINEL", "HIDDEN_NUDGE_SENTINEL",
	"SYSTEM_PROMPT_SENTINEL", "ABANDONED_BRANCH_TEXT", "ADVISOR_TEXT",
}

// copyOMPFixture copies the fixture tree to a temporary sessions root.
func copyOMPFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	err := filepath.WalkDir(ompFixtureRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(ompFixtureRoot, path)
		target := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// treeDigest hashes every file name, mode and content under root.
func treeDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		h.Write([]byte(path + info.Mode().String() + info.ModTime().String()))
		if !d.IsDir() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			h.Write(raw)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// transcriptRows reads a session's whole stored transcript.
func transcriptRows(t *testing.T, engine *Engine, sessionID string) []protocol.Message {
	t.Helper()
	var out []protocol.Message
	err := engine.store.EachMessageFrom(context.Background(), sessionID, 0, func(m session.Message) error {
		var msg protocol.Message
		if err := json.Unmarshal(m.JSON, &msg); err != nil {
			return err
		}
		out = append(out, msg)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func openImportEngine(t *testing.T) *Engine { return openImportEngineWithPlugins(t) }

func openImportEngineWithPlugins(t *testing.T, plugins ...pluginapi.Plugin) *Engine {
	t.Helper()
	useGlobalConfig(t, modelConfig(""))
	engine, err := Open(Options{Workspace: t.TempDir(), Plugins: plugins})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	return engine
}

func importSourceIDs(e *Engine) string {
	var ids []string
	for _, s := range e.ImportSources() {
		ids = append(ids, s.ID)
	}
	return strings.Join(ids, ",")
}

func disabledBuiltins(e *Engine, extra ...string) map[string]bool {
	disabled := make(map[string]bool)
	for _, p := range e.Plugins().Plugins {
		if p.Builtin {
			disabled[p.Manifest.ID] = true
		}
	}
	for _, id := range extra {
		disabled[id] = true
	}
	return disabled
}

func TestOMPImportIsIdempotentAndLeavesSourceUntouched(t *testing.T) {
	engine := openImportEngine(t)
	if sources := importSourceIDs(engine); sources != "agy,claude,codex,omp,opencode,vscode" {
		t.Fatalf("running import sources: %s", sources)
	}
	ctx := context.Background()
	root := copyOMPFixture(t)
	file := filepath.Join(root, ompFixtureRel)
	before := treeDigest(t, root)

	preview, err := engine.PreviewImport(ctx, ompsession.SourceID, root, file)
	if err != nil {
		t.Fatal(err)
	}
	if listed, _ := engine.ListSessions(ctx, 10, 0); len(listed) != 0 {
		t.Fatalf("preview wrote %d sessions", len(listed))
	}
	wantID := ImportedSessionID(ompsession.SourceID, ompFixtureID)
	if preview.SessionID != wantID || len(preview.Children) != 3 || preview.OffBranch != 1 || preview.Source.Imported != nil {
		t.Fatalf("preview %+v", preview)
	}
	codes := map[string]bool{}
	for _, w := range preview.Warnings {
		codes[w.Code] = true
	}
	if !codes[ImportWarnWorkspaceMismatch] || !codes[ImportWarnOpenToolCalls] || codes[ImportWarnMaybeRunning] {
		t.Fatalf("warnings %+v", preview.Warnings)
	}

	first, err := engine.ImportSession(ctx, ompsession.SourceID, root, file)
	if err != nil {
		t.Fatal(err)
	}
	if first.AlreadyImported || first.Sessions != 4 || first.SessionID != wantID {
		t.Fatalf("first import %+v", first)
	}
	second, err := engine.ImportSession(ctx, ompsession.SourceID, root, file)
	if err != nil {
		t.Fatal(err)
	}
	if !second.AlreadyImported || second.SourceChanged || second.Sessions != 0 {
		t.Fatalf("second import %+v", second)
	}
	if listed, _ := engine.ListSessions(ctx, 10, 0); len(listed) != 4 {
		t.Fatalf("sessions after two imports: %d", len(listed))
	}
	if after := treeDigest(t, root); after != before {
		t.Fatal("import changed the source tree")
	}

	// The imported tree is the subagent tree of the parent, nested as in OMP.
	sup, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := sup.SubagentTree(ctx, wantID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 2 {
		t.Fatalf("tree %+v", tree)
	}
	for _, child := range tree {
		if child.Mode != "imported" {
			t.Fatalf("imported child relation mode not exposed: %+v", tree)
		}
	}
	_, info, err := engine.Session(ctx, wantID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != "completed" || info.Goal != "Fix the parser bug" {
		t.Fatalf("info %+v", info)
	}
	var meta struct {
		Import importProvenance `json:"import"`
		UI     map[string]any   `json:"ui"`
	}
	decodeJSON(t, info.Metadata, &meta)
	if meta.Import.Source != ompsession.SourceID || meta.Import.SessionID != ompFixtureID || meta.Import.SHA256 != preview.SHA256 || meta.UI["title"] != "Fix the parser bug" {
		t.Fatalf("provenance %+v ui %+v", meta.Import, meta.UI)
	}

	// The list reports the import; a later change of the source is reported, never applied.
	listed, err := engine.ListImportSessions(ctx, ompsession.SourceID, ImportListOptions{Root: root, All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Imported == nil || listed[0].Imported.SourceChanged {
		t.Fatalf("listed %+v", listed)
	}
	if none, _ := engine.ListImportSessions(ctx, ompsession.SourceID, ImportListOptions{Root: root}); len(none) != 0 {
		t.Fatalf("workspace filter kept %+v", none)
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"message","id":"e9","parentId":"e0000020","timestamp":"2026-10-01T09:00:00Z","message":{"role":"user","content":"more"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	third, err := engine.ImportSession(ctx, ompsession.SourceID, root, file)
	if err != nil {
		t.Fatal(err)
	}
	if !third.AlreadyImported || !third.SourceChanged {
		t.Fatalf("changed source %+v", third)
	}
	rows := transcriptRows(t, engine, wantID)
	for _, m := range rows {
		if m.Content == "more" {
			t.Fatal("a re-import changed the imported transcript")
		}
	}
}

func TestCodexImportWorkspacePreviewAndIsolation(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("descriptor-relative import requires Linux or macOS")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	e := openImportEngine(t)
	ctx := t.Context()
	root := filepath.Join(home, "sessions", "2026", "10", "01")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "rollout-fixture.jsonl")
	cwd := filepath.Join(e.workspace, "nested-project")
	body := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"same-id","cwd":%q,"base_instructions":{"text":"PRIVATE_IMPORT_CONTEXT"}}}
{"type":"event_msg","payload":{"type":"user_message","message":"Review changes"}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"text":"PRIVATE_IMPORT_CONTEXT"}]}}
{"type":"event_msg","payload":{"type":"agent_message","message":"Looks good"}}
`, cwd)
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := e.ListImportSessions(ctx, "codex", ImportListOptions{Query: "NESTED-project"})
	if err != nil || len(items) != 1 || !items[0].WorkspaceMatch || items[0].Title != "Review changes" || items[0].Imported != nil {
		t.Fatalf("workspace-filtered discovery: %+v, %v", items, err)
	}
	preview, err := e.PreviewImport(ctx, "codex", "", items[0].Path)
	if err != nil || preview.SessionID != ImportedSessionID("codex", "same-id") || preview.Stats.Rows != 3 || preview.LastAssistant != "Looks good" {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	if sessions, err := e.ListSessions(ctx, 1, 0); err != nil || len(sessions) != 0 {
		t.Fatalf("preview wrote sessions: %v, %v", sessions, err)
	}
	for _, repeat := range []bool{false, true} {
		result, err := e.ImportSession(ctx, "codex", "", file)
		if err != nil || result.AlreadyImported != repeat || result.SessionID != preview.SessionID || result.SourceChanged {
			t.Fatalf("import: %+v, %v", result, err)
		}
	}
	if rows := transcriptRows(t, e, preview.SessionID); len(rows) != 3 || rows[0].Content != "Review changes" || rows[1].Content != "Looks good" || rows[2].Origin != protocol.OriginImported {
		t.Fatalf("unexpected imported rows: %+v", rows)
	}
	if err := e.SetPluginEnabled(ctx, "codex-import", false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PreviewImport(ctx, "codex", "", file); !errors.Is(err, ErrImportSourceNotFound) {
		t.Fatalf("disabled source remained accessible: %v", err)
	}
	path := e.store.Path()
	e.Close()
	assertNoTextAtRest(t, path, []string{"PRIVATE_IMPORT_CONTEXT"})
}

// A fail-closed before-session-import hook refuses the import before the source is read.
func TestOMPImportHookCanRefuseWithoutWriting(t *testing.T) {
	engine := openImportEngineWithPlugins(t, &importBlockerPlugin{message: "import blocked by test policy"})
	root := copyOMPFixture(t)
	file := filepath.Join(root, ompFixtureRel)
	before := treeDigest(t, root)
	if _, err := engine.ImportSession(context.Background(), ompsession.SourceID, root, file); err == nil || !strings.Contains(err.Error(), "import blocked by test policy") {
		t.Fatalf("expected pre-import hook refusal, got %v", err)
	}
	if sessions, err := engine.ListSessions(context.Background(), 10, 0); err != nil || len(sessions) != 0 {
		t.Fatalf("hook refusal wrote sessions: %d, %v", len(sessions), err)
	}
	if after := treeDigest(t, root); after != before {
		t.Fatal("hook refusal changed OMP source files")
	}
}

// A subagent transcript and a file outside the sessions root are refused before anything is read.
func TestOMPImportRefusesPathsOutsideTopLevel(t *testing.T) {
	engine := openImportEngine(t)
	root := copyOMPFixture(t)
	child := filepath.Join(root, strings.TrimSuffix(ompFixtureRel, ".jsonl"), "Scout1.jsonl")
	if _, err := engine.ImportSession(context.Background(), ompsession.SourceID, root, child); err == nil {
		t.Fatal("a subagent transcript was imported on its own")
	}
	if _, err := engine.ImportSession(context.Background(), ompsession.SourceID, root, filepath.Join(ompFixtureRoot, ompFixtureRel)); err == nil {
		t.Fatal("a file outside the root was imported")
	}
}

// An imported session continues like a native one: the next request carries the imported history,
// the import notice and the new input; no historical call is executed and no hidden text is stored
// or sent.
func TestImportedOMPSessionContinues(t *testing.T) {
	engine := openImportEngine(t)
	ctx := context.Background()
	root := copyOMPFixture(t)
	result, err := engine.ImportSession(ctx, ompsession.SourceID, root, filepath.Join(root, ompFixtureRel))
	if err != nil {
		t.Fatal(err)
	}
	imported := transcriptRows(t, engine, result.SessionID)
	p := &answering{final: "continuing"}
	bindRef(engine, "a", p)
	if r := run(t, engine, result.SessionID, AgentOptions{Input: "What is left?"}); r.Status != "completed" || r.Final != "continuing" {
		t.Fatalf("continuation %+v", r)
	}
	if p.calls.Load() != 1 {
		t.Fatalf("provider calls %d", p.calls.Load())
	}
	req := p.last.Load().(protocol.ProviderRequest)
	var sent []protocol.Message
	for _, m := range req.Messages {
		if m.Role != "system" {
			sent = append(sent, m)
		}
	}
	if len(sent) < 3 || sent[len(sent)-1].Content != "What is left?" || sent[len(sent)-2].Content != protocol.ImportedContent {
		t.Fatalf("request tail %+v", sent[max(0, len(sent)-3):])
	}
	// After the Task State message the request replays the imported rows in order.
	history := sent[1 : len(sent)-1]
	if len(history) != len(imported) || history[0].Content != imported[0].Content || history[1].ToolCalls[0].ID != imported[1].ToolCalls[0].ID {
		t.Fatalf("request history %d rows, imported %d", len(history), len(imported))
	}
	raw, _ := json.Marshal(req.Messages)
	for _, s := range ompSentinels {
		if strings.Contains(string(raw), s) {
			t.Errorf("request holds %s", s)
		}
	}
	after := transcriptRows(t, engine, result.SessionID)
	if len(after) != len(imported)+2 || after[len(after)-2].Role != "user" || after[len(after)-1].Role != "assistant" {
		t.Fatalf("rows %d -> %d", len(imported), len(after))
	}
	for _, m := range after[len(imported):] {
		if m.Role == "tool" {
			t.Fatal("a historical tool call was executed")
		}
	}
	path := engine.store.Path()
	engine.Close()
	assertNoTextAtRest(t, path, ompSentinels)
}

// Host metadata cannot forge or remove import provenance; deleting the imported parent deletes its
// imported subagent sessions with it.
func TestImportedOMPSessionMetadataAndDelete(t *testing.T) {
	engine := openImportEngine(t)
	ctx := context.Background()
	root := copyOMPFixture(t)
	result, err := engine.ImportSession(ctx, ompsession.SourceID, root, filepath.Join(root, ompFixtureRel))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.NewSession(ctx, SessionOptions{Goal: "x", Metadata: map[string]any{"import": map[string]any{"source": "omp"}}}); err == nil {
		t.Fatal("a host session set the import key")
	}
	if err := engine.store.SetHostMetadataKey(ctx, result.SessionID, session.MetadataKeyImport, json.RawMessage(`{}`)); err == nil {
		t.Fatal("a host overwrote the import key")
	}
	deleted, err := engine.DeleteSession(ctx, result.SessionID, WorktreeCleanup{})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted.DeletedChildren) != 3 {
		t.Fatalf("deleted children %v", deleted.DeletedChildren)
	}
	if listed, _ := engine.ListSessions(ctx, 10, 0); len(listed) != 0 {
		t.Fatalf("sessions left %d", len(listed))
	}
	// After a delete the source can be imported again.
	again, err := engine.ImportSession(ctx, ompsession.SourceID, root, filepath.Join(root, ompFixtureRel))
	if err != nil || again.AlreadyImported || again.Sessions != 4 {
		t.Fatalf("re-import after delete %+v %v", again, err)
	}
}

func fakeTranscript(sourceID string, messages ...protocol.Message) pluginapi.ImportTranscript {
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	return pluginapi.ImportTranscript{
		SourceID: sourceID, Path: "/src/" + sourceID, Cwd: "/elsewhere", SHA256: "abc", Size: 10,
		ModTime: at, Goal: "goal " + sourceID, Messages: messages, CreatedAt: at, UpdatedAt: at,
	}
}

func validFakeBundle() *pluginapi.ImportBundle {
	child := fakeTranscript("child-1", protocol.Message{Role: "user", Content: "child task"})
	child.Key, child.Agent = "Child", "explore"
	return &pluginapi.ImportBundle{
		Root: fakeTranscript("root-1",
			protocol.Message{Role: "user", Content: "hello"},
			protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "call_1", Name: "rm_rf", Arguments: json.RawMessage(`{"path":"/"}`)}}},
			protocol.Message{Role: "tool", ToolCallID: "call_1", Name: "rm_rf", Content: "done"},
			protocol.Message{Role: "assistant", Content: "finished"},
		),
		Children: []pluginapi.ImportTranscript{child},
	}
}

// A new source needs only a plugin: Core lists, previews, imports and dedupes it with the same
// pipeline as OMP, and ids are scoped by source.
func TestSecondImportSourceUsesCorePipeline(t *testing.T) {
	source := &fakeSource{id: "extra-import", source: "extra", bundle: validFakeBundle(),
		sessions: []pluginapi.ImportSourceSession{{Path: "/src/root-1", ID: "root-1", Cwd: "/elsewhere"}}}
	engine := openImportEngineWithPlugins(t, source)
	ctx := context.Background()
	if ids := importSourceIDs(engine); ids != "agy,claude,codex,extra,omp,opencode,vscode" {
		t.Fatalf("sources = %v", ids)
	}
	listed, err := engine.ListImportSessions(ctx, "extra", ImportListOptions{All: true})
	if err != nil || len(listed) != 1 || listed[0].Source != "extra" || listed[0].Imported != nil {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	result, err := engine.ImportSession(ctx, "extra", "", "/src/root-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionID != ImportedSessionID("extra", "root-1") || result.SessionID == ImportedSessionID(ompsession.SourceID, "root-1") || result.Sessions != 2 {
		t.Fatalf("result = %+v", result)
	}
	rows := transcriptRows(t, engine, result.SessionID)
	if last := rows[len(rows)-1]; last.Origin != protocol.OriginImported || len(rows) != 5 || result.Preview.Stats.Rows != 5 {
		t.Fatalf("Core did not append its imported row: %d rows, last %+v", len(rows), rows[len(rows)-1])
	}
	again, err := engine.ImportSession(ctx, "extra", "", "/src/root-1")
	if err != nil || !again.AlreadyImported {
		t.Fatalf("re-import = %+v, %v", again, err)
	}
	if listed, _ := engine.ListImportSessions(ctx, "extra", ImportListOptions{All: true}); listed[0].Imported == nil {
		t.Fatal("list does not show the import")
	}
	sup, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := sup.SubagentTree(ctx, result.SessionID)
	if err != nil || len(tree) != 1 || tree[0].Mode != "imported" {
		t.Fatalf("subagent tree = %+v, %v", tree, err)
	}
	if _, err := engine.PreviewImport(ctx, "pi", "", "/x"); !errors.Is(err, ErrImportSourceNotFound) {
		t.Fatalf("unknown source error = %v", err)
	}
}

// A bundle that breaks Core's contract is refused and nothing is written.
func TestInvalidImportBundlesAreRefused(t *testing.T) {
	cases := map[string]func(b *pluginapi.ImportBundle){
		"unanswered call": func(b *pluginapi.ImportBundle) { b.Root.Messages = b.Root.Messages[:2] },
		"runtime origin": func(b *pluginapi.ImportBundle) {
			b.Root.Messages[0].Origin = protocol.OriginResume
		},
		"imported row from the source": func(b *pluginapi.ImportBundle) {
			b.Root.Messages[3] = protocol.Message{Role: "user", Content: "x", Origin: protocol.OriginImported}
		},
		"system role":         func(b *pluginapi.ImportBundle) { b.Root.Messages[0].Role = "system" },
		"notice on assistant": func(b *pluginapi.ImportBundle) { b.Root.Messages[3].Origin = protocol.OriginImportedNotice },
		"orphan parent":       func(b *pluginapi.ImportBundle) { b.Children[0].ParentKey = "Missing" },
		"duplicate source id": func(b *pluginapi.ImportBundle) { b.Children[0].SourceID = "root-1" },
		"too many children": func(b *pluginapi.ImportBundle) {
			for i := 0; i <= MaxImportChildren; i++ {
				c := fakeTranscript(fmt.Sprintf("c%d", i), protocol.Message{Role: "user", Content: "x"})
				c.Key = fmt.Sprintf("K%d", i)
				b.Children = append(b.Children, c)
			}
		},
		"invalid arguments": func(b *pluginapi.ImportBundle) { b.Root.Messages[1].ToolCalls[0].Arguments = json.RawMessage(`{`) },
		"oversized row": func(b *pluginapi.ImportBundle) {
			b.Root.Messages[0].Content = strings.Repeat("x", MaxImportRowBytes+1)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			bundle := validFakeBundle()
			mutate(bundle)
			engine := openImportEngineWithPlugins(t, &fakeSource{id: "fake-import", source: "fake", bundle: bundle})
			if _, err := engine.ImportSession(context.Background(), "fake", "", "/src/root-1"); !errors.Is(err, ErrInvalidImportBundle) {
				t.Fatalf("import error = %v", err)
			}
			if sessions, err := engine.ListSessions(context.Background(), 10, 0); err != nil || len(sessions) != 0 {
				t.Fatalf("a refused bundle wrote %d sessions (%v)", len(sessions), err)
			}
		})
	}
}

// A panicking adapter fails its plugin and its source disappears; Core and other sources go on, and
// disabling the OMP plugin removes its source.
func TestImportSourceFailureAndDisableAreIsolated(t *testing.T) {
	broken := &fakeSource{id: "broken-import", source: "broken", panicLoad: true}
	engine := openImportEngineWithPlugins(t, broken)
	ctx := context.Background()
	if _, err := engine.PreviewImport(ctx, "broken", "", "/x"); err == nil || !strings.Contains(err.Error(), "adapter bug") {
		t.Fatalf("panic was not turned into an error: %v", err)
	}
	if _, err := engine.PreviewImport(ctx, "broken", "", "/x"); !errors.Is(err, ErrImportSourceNotFound) || broken.loads != 1 {
		t.Fatalf("failed source still used: %v loads=%d", err, broken.loads)
	}
	if err := engine.SetPluginEnabled(ctx, "omp-import", false); err != nil {
		t.Fatal(err)
	}
	if sources := importSourceIDs(engine); sources != "agy,claude,codex,opencode,vscode" {
		t.Fatalf("sources after disabling OMP = %+v", sources)
	}
	root := copyOMPFixture(t)
	if _, err := engine.ImportSession(ctx, ompsession.SourceID, root, filepath.Join(root, ompFixtureRel)); !errors.Is(err, ErrImportSourceNotFound) {
		t.Fatalf("disabled OMP source still imports: %v", err)
	}
	if err := engine.SetPluginEnabled(ctx, "omp-import", true); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.PreviewImport(ctx, ompsession.SourceID, root, filepath.Join(root, ompFixtureRel)); err != nil {
		t.Fatalf("re-enabled OMP source: %v", err)
	}
}

// Native ids of OMP imports are those ADR-0011 already wrote, so a re-import after the plugin
// cutover is recognised instead of creating a second copy.
func TestImportedSessionIDKeepsADR0011IDs(t *testing.T) {
	if got := ImportedSessionID(ompsession.SourceID, "01a161a7-fcb8-7000-a3ac-1196da943da2"); got != "session_95a2063abe7e8e82367cb6e8" {
		t.Fatalf("id = %s", got)
	}
}
