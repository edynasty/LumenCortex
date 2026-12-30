package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// The OMP fixture copied from Core (internal/ompsession/testdata): a real-format 18.12 session with
// an abandoned branch, thinking blocks, a compaction, an unanswered call, a subagent tree and a
// killed subagent. Its content is kept as is; a test only rewrites the header's cwd, so the session
// belongs to the temporary workspace the test opens.
const (
	ompFixtureRoot    = "testdata/omp/sessions"
	ompFixtureID      = "01a10000-0000-7000-8000-000000000001"
	ompFixtureProject = "-fixture-workspace"
	ompFixtureName    = "2026-10-01T08-00-00-000Z_" + ompFixtureID + ".jsonl"
	ompOtherID        = "01a10000-0000-7000-8000-000000000002"
	ompOtherName      = "2026-10-02T08-00-00-000Z_" + ompOtherID + ".jsonl"
	ompSourceID       = "omp"
	ompPluginID       = "omp-import"
)

// useOMPFixture copies the fixture into a private agent directory, points PI_CODING_AGENT_DIR at it
// and returns the agent directory. The session's cwd is set to workspace, and a second session of
// another directory is added, so the workspace filter has something to exclude.
func useOMPFixture(t *testing.T, workspace string) string {
	t.Helper()
	// Core's safefs.Open (internal/safefs/root_unix.go:40) opens every path component with
	// O_NOFOLLOW; on macOS t.TempDir() sits under /var -> /private/var, so canonicalize it.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(base, "agent")
	sessions := filepath.Join(agentDir, "sessions")
	if err := copyTree(ompFixtureRoot, sessions); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sessions, ompFixtureProject, ompFixtureName)
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := withRecordField(body, "session", "cwd", workspace)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, mine, 0o600); err != nil {
		t.Fatal(err)
	}

	otherDir := filepath.Join(sessions, "-other-workspace")
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatal(err)
	}
	other, err := withRecordField(body, "session", "id", ompOtherID)
	if err != nil {
		t.Fatal(err)
	}
	if other, err = withRecordField(other, "title", "title", "Retire the old indexer"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, ompOtherName), other, 0o600); err != nil {
		t.Fatal(err)
	}
	// The sort is by mtime, not filename. Separate by more than a coarse timestamp tick.
	for i, path := range []string{source, filepath.Join(otherDir, ompOtherName)} {
		stamp := time.Unix(1_790_000_000+int64(i)*60, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	return agentDir
}

// withRecordField rewrites one field of the first record of the given type, leaving every other byte.
func withRecordField(body []byte, recordType, field, value string) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(body, []byte("\n"))
	for i, line := range lines {
		var probe struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &probe) != nil || probe.Type != recordType {
			continue
		}
		var record map[string]json.RawMessage
		if err := json.Unmarshal(bytes.TrimSpace(line), &record); err != nil {
			return nil, err
		}
		record[field] = encoded
		replaced, err := json.Marshal(record)
		if err != nil {
			return nil, err
		}
		trailing := []byte("\n")
		if !bytes.HasSuffix(line, trailing) {
			trailing = nil
		}
		lines[i] = append(replaced, trailing...)
		return bytes.Join(lines, nil), nil
	}
	return nil, os.ErrInvalid
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, body, 0o600)
	})
}

func openImportRuntime(t *testing.T, workspace string) *Runtime {
	t.Helper()
	useConfigDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), workspace); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	return r
}

// The dialog's default list is this workspace's sessions; the toggle widens it to every workspace.
func TestListImportSessionsFiltersByWorkspace(t *testing.T) {
	workspace := canonicalDir(t)
	useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := context.Background()

	mine, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 {
		t.Fatalf("workspace list = %+v", mine)
	}
	session := mine[0]
	// Core's Host API redacted view (host/p4_wp2_import.go:158-163) returns opaque entryId handles
	// and never exposes source session IDs, cwd, or file sizes.
	if session.Source != ompSourceID || !session.Redacted || session.ID == "" || session.Title != "Fix the parser bug" || !session.WorkspaceMatch {
		t.Fatalf("summary %+v", session)
	}
	if session.Cwd != "" || session.Size != 0 || session.Children != 2 || session.Imported != nil {
		t.Fatalf("summary %+v", session)
	}

	all, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("all = %+v", all)
	}
	// All is newest first (ompOtherID was touched later).
	if all[0].Title != "Retire the old indexer" || all[1].Title != "Fix the parser bug" {
		t.Fatalf("all is newest first: %+v", all)
	}

	query, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{All: true, Query: "parser"})
	if err != nil {
		t.Fatal(err)
	}
	if len(query) != 1 || query[0].Title != "Fix the parser bug" {
		t.Fatalf("query = %+v", query)
	}
	other, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{All: true, Query: "indexer"})
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 1 || other[0].Title != "Retire the old indexer" {
		t.Fatalf("query = %+v", other)
	}

	limited, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{All: true, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 {
		t.Fatalf("limit = %+v", limited)
	}
}

// Preview reads the source and the workspace, and writes neither.
func TestPreviewImportWritesNothing(t *testing.T) {
	workspace := canonicalDir(t)
	agentDir := useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := context.Background()
	path := filepath.Join(agentDir, "sessions", ompFixtureProject, ompFixtureName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	listed, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 {
		t.Fatalf("workspace list = %+v", listed)
	}
	entryID := listed[0].ID

	preview, err := r.PreviewImport(ctx, ompSourceID, "", entryID)
	if err != nil {
		t.Fatal(err)
	}
	// Core's redacted preview view (host/p4_wp2_import.go:211-229) omits goal, source session ID,
	// off-branch count, thinking blocks, images and compactions; it returns sessionId, sha256,
	// redacted stats, opaque child views and warning codes.
	if preview.SessionID == "" || !preview.Redacted || preview.SHA256 == "" || preview.Source.ID != entryID {
		t.Fatalf("preview %+v", preview)
	}
	if len(preview.Children) != 3 || preview.Stats.Rows == 0 {
		t.Fatalf("preview %+v", preview)
	}
	if preview.Source.Imported != nil {
		t.Fatalf("preview %+v", preview)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("preview changed the source file")
	}
	if page, err := r.ListSessions(ctx, 100, ""); err != nil || len(page.Sessions) != 0 {
		t.Fatalf("preview wrote sessions: %d, %v", len(page.Sessions), err)
	}
}

// Import writes the tree once; importing the same source again reports it and writes nothing.
func TestImportSessionIsIdempotent(t *testing.T) {
	workspace := canonicalDir(t)
	agentDir := useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := context.Background()
	_ = agentDir

	listed, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 {
		t.Fatalf("workspace list = %+v", listed)
	}
	entryID := listed[0].ID

	first, err := r.ImportSession(ctx, ompSourceID, "", entryID)
	if err != nil {
		t.Fatal(err)
	}
	if first.AlreadyImported || first.SourceChanged || first.Sessions != 4 || first.SessionID == "" {
		t.Fatalf("first import %+v", first)
	}
	session, err := r.GetSession(ctx, first.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if session.Status != "completed" || session.Goal != "Fix the parser bug" {
		t.Fatalf("session %+v", session)
	}

	listedAfter, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// SessionImportEntryView (host/p4_wp2_import.go:158-163) carries alreadyImported/sourceChanged
	// without exposing the native sessionId.
	if len(listedAfter) != 1 || listedAfter[0].Imported == nil || listedAfter[0].Imported.SourceChanged {
		t.Fatalf("listed after import %+v", listedAfter)
	}

	second, err := r.ImportSession(ctx, ompSourceID, "", entryID)
	if err != nil {
		t.Fatal(err)
	}
	if !second.AlreadyImported || second.SourceChanged || second.Sessions != 0 || second.SessionID != first.SessionID {
		t.Fatalf("second import %+v", second)
	}
	if page, err := r.ListSessions(ctx, 100, ""); err != nil || len(page.Sessions) != 4 {
		t.Fatalf("sessions after two imports: %d, %v", len(page.Sessions), err)
	}
}

// No source directory (a fresh machine) is refused by Core 1.7 with NOT_FOUND (not an empty list).
func TestListImportSessionsWithoutSourceDirectory(t *testing.T) {
	workspace := canonicalDir(t)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(t.TempDir(), "missing"))
	r := openImportRuntime(t, workspace)

	// Core's Host API (runtime/session_import_p4.go:94-99, host/p4_wp2_import.go:19-20) maps a
	// missing source root to ErrImportSourceNotFound -> CodeNotFound.
	sessions, err := r.ListImportSessions(context.Background(), ompSourceID, ImportListOptions{All: true})
	if !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("expected NOT_FOUND for missing source dir, got sessions=%+v err=%v", sessions, err)
	}
}

// The adapter needs an open workspace: the import writes into it, and the plugins are its Engine's.
func TestSessionImportRequiresWorkspace(t *testing.T) {
	useConfigDir(t)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	ctx := context.Background()
	if _, err := r.ImportSources(ctx); err != ErrNoWorkspace {
		t.Fatalf("sources error = %v", err)
	}
	if _, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{}); err != ErrNoWorkspace {
		t.Fatalf("list error = %v", err)
	}
	if _, err := r.PreviewImport(ctx, ompSourceID, "", "x.jsonl"); err != ErrNoWorkspace {
		t.Fatalf("preview error = %v", err)
	}
	if _, err := r.ImportSession(ctx, ompSourceID, "", "x.jsonl"); err != ErrNoWorkspace {
		t.Fatalf("import error = %v", err)
	}
	if _, err := r.Plugins(ctx); err != ErrNoWorkspace {
		t.Fatalf("plugins error = %v", err)
	}
	if err := r.SetPluginEnabled(ctx, ompPluginID, false); err != ErrNoWorkspace {
		t.Fatalf("set enabled error = %v", err)
	}
}

// The fixture has only an OMP history directory, but several importers are installed. Disabling
// OMP must remove that source without changing the other importers.
func TestDisablingImportPluginRemovesItsSource(t *testing.T) {
	workspace := canonicalDir(t)
	useOMPFixture(t, workspace)
	r := openImportRuntime(t, workspace)
	ctx := context.Background()

	sources, err := r.ImportSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v", sources)
	}
	// Core's Host API redacted view (host/p4_wp2_import.go:67-69) omits DefaultRoot.
	if got := sources[0]; got.ID != ompSourceID || got.Name != "OMP" || got.Converter < 1 || got.DefaultRoot != "" {
		t.Fatalf("source = %+v", got)
	}
	listed, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil || len(listed) != 1 {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	entryID := listed[0].ID

	catalog, err := r.Plugins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.APIVersion < 1 || catalog.StatePath == nil || catalog.StatePath.Kind != "global_plugins_file" || !catalog.StateReadable || catalog.StateError != "" {
		t.Fatalf("catalog = %+v", catalog)
	}
	ompPlugin := func(catalog PluginCatalog) PluginInfo {
		t.Helper()
		for _, row := range catalog.Plugins {
			if row.Manifest.ID == ompPluginID {
				return row
			}
		}
		t.Fatal("missing OMP plugin")
		return PluginInfo{}
	}
	plugin := ompPlugin(catalog)
	if plugin.Manifest.ID != ompPluginID || !plugin.Builtin || !plugin.Enabled || plugin.State != string(lcx.PluginRunning) {
		t.Fatalf("plugin = %+v", plugin)
	}
	if len(plugin.Manifest.Capabilities) != 1 || plugin.Manifest.Capabilities[0] != "session-import" {
		t.Fatalf("capabilities = %+v", plugin.Manifest.Capabilities)
	}
	if plugin.ImportSource == nil || plugin.ImportSource.ID != ompSourceID {
		t.Fatalf("import source = %+v", plugin.ImportSource)
	}

	if err := r.SetPluginEnabled(ctx, ompPluginID, false); err != nil {
		t.Fatal(err)
	}
	if sources, err := r.ImportSources(ctx); err != nil || len(sources) != 0 {
		t.Fatalf("sources after disabling = %+v, %v", sources, err)
	}
	if _, err := r.ImportSession(ctx, ompSourceID, "", entryID); !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("disabled source still imports: %v", err)
	}
	if _, err := r.ListImportSessions(ctx, ompSourceID, ImportListOptions{}); !isHostCode(err, hostapi.CodeNotFound) {
		t.Fatalf("disabled source still lists: %v", err)
	}
	if page, err := r.ListSessions(ctx, 100, ""); err != nil || len(page.Sessions) != 0 {
		t.Fatalf("a refused import wrote %d sessions (%v)", len(page.Sessions), err)
	}
	if catalog, err := r.Plugins(ctx); err != nil {
		t.Fatal(err)
	} else if disabled := ompPlugin(catalog); disabled.Enabled || disabled.State != string(lcx.PluginDisabled) {
		t.Fatalf("disabled plugin = %+v", disabled)
	} else {
		for _, row := range catalog.Plugins {
			if row.Manifest.ID != ompPluginID && row.ImportSource != nil && (!row.Enabled || row.State != string(lcx.PluginRunning)) {
				t.Fatalf("disabling OMP also disabled %q", row.Manifest.ID)
			}
		}
	}

	if err := r.SetPluginEnabled(ctx, ompPluginID, true); err != nil {
		t.Fatal(err)
	}
	sources, err = r.ImportSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0].ID != ompSourceID {
		t.Fatalf("sources after enabling = %+v", sources)
	}
	listed, err = r.ListImportSessions(ctx, ompSourceID, ImportListOptions{})
	if err != nil || len(listed) != 1 {
		t.Fatalf("re-enabled list = %+v, %v", listed, err)
	}
	if _, err := r.PreviewImport(ctx, ompSourceID, "", listed[0].ID); err != nil {
		t.Fatalf("re-enabled source: %v", err)
	}
}
