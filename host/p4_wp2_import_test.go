//go:build unix

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ompsession"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
	"golang.org/x/sys/unix"
)

// Exercise actual API1 discovery and conversion without depending on a real
// user's OMP installation. Both the builtin and this instrumented source
// point only at synthetic data.
type p4ImportSource struct {
	ompsession.Plugin
	root             string
	hooks, loads     atomic.Int32
	beforeConversion func()
	list             []pluginapi.ImportSourceSession
	fail             bool
}

func (*p4ImportSource) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		ID: "fixture-reader", Name: "Fixture reader", Version: "1", APIVersion: pluginapi.APIVersion,
		Capabilities: []string{pluginapi.CapabilitySessionImport, pluginapi.CapabilityBeforeSessionImport},
	}
}

func (s *p4ImportSource) ImportSource() pluginapi.ImportSourceInfo {
	return pluginapi.ImportSourceInfo{ID: "fixture", Name: "Synthetic " + s.root, Converter: 7, DefaultRoot: s.root}
}

func (s *p4ImportSource) Start(_ context.Context, h pluginapi.Host) error {
	return h.RegisterBeforeSessionImportHook(pluginapi.BeforeSessionImportHook{
		Policy: pluginapi.HookFailClosed,
		Handle: func(context.Context, pluginapi.BeforeSessionImportRequest) error {
			s.hooks.Add(1)
			return nil
		},
	})
}

func (s *p4ImportSource) ListSessions(ctx context.Context, r pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	if s.list != nil {
		return s.list, nil
	}
	return s.Plugin.ListSessions(ctx, r)
}

func (s *p4ImportSource) LoadSession(ctx context.Context, r pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	s.loads.Add(1)
	if s.beforeConversion != nil {
		s.beforeConversion()
	}
	if s.fail {
		return nil, errors.New("FIXTURE_BODY " + r.Path)
	}
	bundle, err := s.Plugin.LoadSession(ctx, r)
	if err == nil {
		bundle.Warnings = append(bundle.Warnings, pluginapi.ImportWarning{Code: "fixture_warning", Message: "FIXTURE_BODY " + r.Path})
	}
	return bundle, err
}

type p4ImportFixture struct {
	*p4Fixture
	src         *p4ImportSource
	file, child string
	db          *sql.DB
}

func newP4ImportFixture(t *testing.T) *p4ImportFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", base)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, ".local", "share"))
	src := &p4ImportSource{root: filepath.Join(base, "sessions")}
	fixture := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		opts.Plugins = append(opts.Plugins, src)
	})
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(fixture.engine.StateInfo().Path, "lumencortex.db")+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	stem := filepath.Join(src.root, "project", "selected-private")
	f := &p4ImportFixture{p4Fixture: fixture, src: src, file: stem + ".jsonl", child: filepath.Join(stem, "Child.jsonl"), db: db}
	f.write(f.file, "source-root", "private="+src.root, f.ws)
	f.write(f.child, "source-child", "Child", f.ws)
	return f
}

func (f *p4ImportFixture) write(path, id, title, cwd string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	body := `{"type":"session","id":` + jsonQuote(id) + `,"cwd":` + jsonQuote(cwd) + `,"title":` + jsonQuote(title) + `}
{"type":"message","id":"u1","message":{"role":"user","content":"FIXTURE_BODY"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":[{"type":"thinking","thinking":"OMITTED_PRIVATE"},{"type":"text","text":"FIXTURE_REPLY"}]}}
`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *p4ImportFixture) call(cc *CallContext, method string, req any, out any, want hostapi.Code) json.RawMessage {
	f.t.Helper()
	raw, err := f.facade.Call(context.Background(), cc, method, p4MustJSON(f.t, req))
	if hostapi.CodeOf(err) != want {
		f.t.Fatalf("%s: got %s, want %s", method, hostapi.CodeOf(err), want)
	}
	f.noDisclosure(raw)
	if err != nil {
		f.noDisclosure(p4MustJSON(f.t, err))
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func (f *p4ImportFixture) noDisclosure(raw []byte) {
	f.t.Helper()
	for _, forbidden := range []string{f.src.root, f.ws, "defaultRoot", "selected-private", "source-root", "source-child", "FIXTURE_BODY", "FIXTURE_REPLY", "OMITTED_PRIVATE"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			f.t.Fatal("reply or proof exposed source data")
		}
	}
}

func (f *p4ImportFixture) query() hostapi.SessionImportListRequest {
	return hostapi.SessionImportListRequest{Scope: f.scope(), AttachmentID: f.attachment, Source: "fixture"}
}

func (f *p4ImportFixture) page(req hostapi.SessionImportListRequest) hostapi.SessionImportListView {
	f.t.Helper()
	var page hostapi.SessionImportListView
	f.call(f.cc(""), hostapi.MethodSessionImportList, req, &page, "")
	if page.Entries == nil {
		f.t.Fatal("list entries must be an array")
	}
	return page
}

func (f *p4ImportFixture) selected() hostapi.SessionImportEntryView {
	f.t.Helper()
	page := f.page(f.query())
	if !page.Complete || page.Omitted || page.NextCursor != "" || len(page.Entries) != 1 ||
		!page.Entries[0].WorkspaceMatch || page.Entries[0].Children != 1 || !hostapi.ValidP4ID(page.Entries[0].EntryID) {
		f.t.Fatal("missing or incomplete registered selection")
	}
	return page.Entries[0]
}

func (f *p4ImportFixture) preview(id string) hostapi.SessionImportPreviewRequest {
	return hostapi.SessionImportPreviewRequest{Scope: f.scope(), AttachmentID: f.attachment, Source: "fixture", EntryID: id}
}

func (f *p4ImportFixture) commit(id, expected string) hostapi.SessionImportCommitRequest {
	return hostapi.SessionImportCommitRequest{
		Scope: f.scope(), AttachmentID: f.attachment, Source: "fixture", EntryID: id, ExpectedSHA256: expected,
	}
}

func (f *p4ImportFixture) count(query string) int {
	f.t.Helper()
	var count int
	if err := f.db.QueryRow(query).Scan(&count); err != nil {
		f.t.Fatal(err)
	}
	return count
}

func (f *p4ImportFixture) snapshot() [9]uint64 {
	f.t.Helper()
	n := [9]uint64{f.engine.EventStats().Published, uint64(f.src.hooks.Load()), uint64(f.count("PRAGMA data_version"))}
	for i, table := range []string{"sessions", "session_messages", "session_relations", "journal", "runtime_events", "host_command_receipts"} {
		n[i+3] = uint64(f.count("SELECT count(*) FROM " + table))
	}
	return n
}

func (f *p4ImportFixture) read(path string) []byte {
	f.t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func p4ImportIDs(view hostapi.SessionImportSourcesView) string {
	var ids []string
	for _, source := range view.Sources {
		ids = append(ids, source.ID)
	}
	return strings.Join(ids, ",")
}

func TestP4WP2SessionImportPreviewAndReceipt(t *testing.T) {
	f := newP4ImportFixture(t)
	root, child := f.read(f.file), f.read(f.child)
	before := f.snapshot()
	var sources hostapi.SessionImportSourcesView
	f.call(f.cc(""), hostapi.MethodSessionImportSources, hostapi.SessionImportSourcesRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}, &sources, "")
	if p4ImportIDs(sources) != "agy,claude,codex,fixture,omp,opencode,vscode" {
		t.Fatalf("unexpected running sources: %s", p4ImportIDs(sources))
	}
	if s := sources.Sources[3]; s.Name != "fixture" || !s.Available || s.Converter != 7 {
		t.Fatal("catalogue did not project the fixture source")
	}
	entry := f.selected()
	if entry.AlreadyImported || entry.SourceChanged || entry.Title != "" || f.src.loads.Load() != 0 {
		t.Fatal("listing loaded a transcript or projected untrusted metadata")
	}
	var p hostapi.SessionImportPreviewView
	f.call(f.cc(""), hostapi.MethodSessionImportPreview, f.preview(entry.EntryID), &p, "")
	digest := sha256.Sum256(root)
	if p.SessionID != runtime.ImportedSessionID("fixture", "source-root") || p.SHA256 != "sha256:"+hex.EncodeToString(digest[:]) ||
		p.Stats.Rows != 3 || p.Stats.UserMessages != 1 || p.Stats.AssistantMessages != 1 || p.ChildrenSkipped != 0 ||
		len(p.Children) != 1 || p.Children[0].Rows != 3 || p.Children[0].SessionID != runtime.ImportedSessionID("fixture", "source-child") ||
		!slices.Contains(p.Warnings, "fixture_warning") || p.AlreadyImported || p.SourceChanged {
		t.Fatal("preview is not the selected converted tree")
	}
	if after := f.snapshot(); after != before || f.src.loads.Load() != 1 || !bytes.Equal(root, f.read(f.file)) || !bytes.Equal(child, f.read(f.child)) {
		t.Fatalf("preview changed events, hooks, SQLite or source bytes: before=%v after=%v", before, after)
	}
	req := f.commit(entry.EntryID, p.SHA256)
	const method = hostapi.MethodSessionImportCommit
	var result hostapi.SessionImportCommitResult
	cc := f.cc("first-import")
	reply := f.call(cc, method, req, &result, "")
	if result.SessionID != p.SessionID || result.Sessions != 2 || result.AlreadyImported || result.SourceChanged ||
		f.src.hooks.Load() != 1 || f.src.loads.Load() != 2 {
		t.Fatal("first commit did not import exactly one tree")
	}
	rec, err := f.engine.GetHostReceipt(context.Background(), f.ns, "first-import", cc.ClientID, f.scope().WorkspaceID)
	if err != nil || rec.Phase != session.HostReceiptSettled || rec.Outcome != "succeeded" ||
		rec.IntentDigest != cc.SensitiveDigest(method, canonicalIntentPreimage(method, p4MustJSON(t, req), r2RequiredCaps(method))) {
		t.Fatalf("missing settled HMAC-bound receipt: %v", err)
	}
	f.noDisclosure([]byte(rec.ResultJSON))
	if strings.Contains(rec.ResultJSON, entry.EntryID) || strings.Contains(rec.ResultJSON, p.SHA256) {
		t.Fatal("proof contains raw input")
	}
	// The source now refuses conversion. Replaying must not call it at all.
	f.src.fail = true
	replay := f.call(f.cc("first-import"), method, req, &result, "")
	if !bytes.Equal(reply, replay) || f.src.hooks.Load() != 1 || f.src.loads.Load() != 2 {
		t.Fatal("same command did not replay the original result")
	}
	f.src.fail = false
	f.call(f.cc("first-import"), method, f.commit(entry.EntryID, ""), nil, hostapi.CodeIdempotencyConflict)
	f.call(f.cc("second-import"), method, req, &result, "")
	if !result.AlreadyImported || result.SourceChanged || result.Sessions != 0 || result.SessionID != p.SessionID {
		t.Fatal("new command did not retain Core idempotence")
	}
	if f.count("SELECT count(*) FROM sessions") != 2 || f.count("SELECT count(*) FROM session_messages") != 6 ||
		f.count("SELECT count(*) FROM session_relations WHERE kind='subagent'") != 1 ||
		f.count("SELECT count(*) FROM journal WHERE event='session.imported'") != 1 ||
		f.count("SELECT count(*) FROM session_messages WHERE json LIKE '%FIXTURE_REPLY%'") != 2 ||
		f.count("SELECT count(*) FROM session_messages WHERE json LIKE '%OMITTED_PRIVATE%'") != 0 ||
		!bytes.Equal(root, f.read(f.file)) || !bytes.Equal(child, f.read(f.child)) {
		t.Fatal("wrong tree, duplicate effects, private material persisted, or source modified")
	}
	// Change the same source ID without changing its byte count. A new list
	// must authorize a fresh preview without erasing the original provenance.
	changed := bytes.Replace(root, []byte("FIXTURE_REPLY"), []byte("UPDATED_REPLY"), 1)
	if err := os.WriteFile(f.file, changed, 0600); err != nil {
		t.Fatal(err)
	}
	f.call(f.cc("stale-import"), method, req, nil, hostapi.CodePreconditionFailed)
	fresh := f.selected()
	if fresh.EntryID == entry.EntryID || !fresh.AlreadyImported || !fresh.SourceChanged {
		t.Fatal("same-size change was not visible on a fresh list")
	}
	f.call(f.cc(""), hostapi.MethodSessionImportPreview, f.preview(fresh.EntryID), &p, "")
	if !p.SourceChanged || !p.AlreadyImported || p.SHA256 == req.ExpectedSHA256 || !slices.Contains(p.Warnings, runtime.ImportWarnSourceChanged) {
		t.Fatal("fresh preview ignored preserved native provenance")
	}
	f.call(f.cc("wrong-digest"), method, f.commit(fresh.EntryID, req.ExpectedSHA256), nil, hostapi.CodePreconditionFailed)
	f.call(f.cc("changed-import"), method, f.commit(fresh.EntryID, p.SHA256), &result, "")
	if !result.AlreadyImported || !result.SourceChanged || result.Sessions != 0 || result.SessionID != p.SessionID ||
		f.count("SELECT count(*) FROM session_messages WHERE json LIKE '%UPDATED_REPLY%'") != 0 ||
		f.count("SELECT count(*) FROM journal WHERE event='session.imported'") != 1 || !bytes.Equal(changed, f.read(f.file)) {
		t.Fatal("reimport replaced history or lost sourceChanged")
	}
}

func TestP4WP2SessionImportAuthorization(t *testing.T) {
	f := newP4ImportFixture(t)
	entry := f.selected()
	req := f.commit(entry.EntryID, "")
	const method = hostapi.MethodSessionImportCommit
	const preview = hostapi.MethodSessionImportPreview
	for _, drop := range []string{hostapi.CapSessionsWrite, hostapi.CapSessionImportWrite, hostapi.CapSessionImportRead} {
		grants := slices.DeleteFunc(slices.Clone(hostapi.SupportedCapabilities()), func(s string) bool { return s == drop })
		f.gate.SetGrants(grants)
		f.call(f.cc("no-grant"), method, req, nil, hostapi.CodePermissionDenied)
	}
	f.gate.SetGrants(hostapi.SupportedCapabilities())
	cc := f.cc("no-authority")
	cc.SensitiveDigest = nil
	f.call(cc, method, req, nil, hostapi.CodeNotSupported)
	for _, field := range []string{"path", "root"} {
		f.call(f.cc(""), preview, map[string]any{
			"scope": f.scope(), "attachmentId": f.attachment, "source": "fixture", "entryId": entry.EntryID, field: f.file,
		}, nil, hostapi.CodeInvalidArgument)
	}
	foreign := f.cc("")
	foreign.Principal.Name = "other"
	f.call(foreign, preview, f.preview(entry.EntryID), nil, hostapi.CodeNotFound)
	foreign = f.cc("")
	foreign.ClientID = "other"
	f.call(foreign, preview, f.preview(entry.EntryID), nil, hostapi.CodeNotFound)
	for _, other := range []string{"omp", "missing"} {
		wrong := f.preview(entry.EntryID)
		wrong.Source = other
		f.call(f.cc(""), preview, wrong, nil, hostapi.CodeNotFound)
	}
	forged := []byte(entry.EntryID)
	forged[len(forged)-1] ^= 1
	f.call(f.cc(""), preview, f.preview(string(forged)), nil, hostapi.CodeNotFound)
	if f.src.loads.Load() != 0 || f.src.hooks.Load() != 0 || f.count("SELECT count(*) FROM host_command_receipts") != 0 {
		t.Fatal("a refusal reached the source, hooks or receipt store")
	}
	f.src.fail = true
	f.call(f.cc(""), preview, f.preview(entry.EntryID), nil, hostapi.CodeUnavailable)
	f.src.fail = false
	f.src.beforeConversion = func() { f.gate.SetGrants(nil) }
	f.call(f.cc("revoked"), method, req, nil, hostapi.CodePermissionDenied)
	if f.count("SELECT count(*) FROM sessions") != 0 || f.count("SELECT count(*) FROM session_messages") != 0 {
		t.Fatal("revoked in-flight conversion reached the store")
	}
}

func TestP4WP2SessionImportPagination(t *testing.T) {
	f := newP4ImportFixture(t)
	other := filepath.Join(filepath.Dir(f.file), "other.jsonl")
	f.write(other, "source-other", "Other", f.src.root)
	at := time.Unix(1_700_000_000, 0)
	for _, path := range []string{other, f.file} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	selected := f.selected()
	req := f.query()
	req.All, req.Limit = true, 1
	first := f.page(req)
	if first.Complete || first.Omitted || first.NextCursor == "" || len(first.Entries) != 1 ||
		first.Entries[0].Title != "Other" || first.Entries[0].WorkspaceMatch {
		t.Fatal("wrong first page or ordering")
	}
	req.Cursor = first.NextCursor
	last := f.page(req)
	if !last.Complete || last.Omitted || last.NextCursor != "" || len(last.Entries) != 1 || last.Entries[0].EntryID != selected.EntryID {
		t.Fatal("wrong final page or selection identity")
	}
	const method = hostapi.MethodSessionImportList
	for _, change := range []func(*hostapi.SessionImportListRequest){
		func(r *hostapi.SessionImportListRequest) { r.Query = "Other" },
		func(r *hostapi.SessionImportListRequest) { r.All = false },
		func(r *hostapi.SessionImportListRequest) { r.Source = "missing" },
	} {
		wrong := req
		change(&wrong)
		f.call(f.cc(""), method, wrong, nil, hostapi.CodeCursorScopeMismatch)
	}
	foreign := f.cc("")
	foreign.Principal.Name = "other"
	f.call(foreign, method, req, nil, hostapi.CodeCursorScopeMismatch)
	filtered := req
	filtered.Cursor, filtered.Query = "", "oThEr"
	if page := f.page(filtered); len(page.Entries) != 1 || page.Entries[0].Title != "Other" || !page.Complete {
		t.Fatal("source query was not applied")
	}
	f.write(other, "source-other", "New title", f.src.root)
	f.call(f.cc(""), method, req, nil, hostapi.CodeCursorExpired)
	req.Cursor = ""
	req.Cursor = f.page(req).NextCursor
	if err := f.engine.ReconcilePluginsDesired(context.Background(), map[string]bool{"fixture-reader": true}); err != nil {
		t.Fatal(err)
	}
	f.call(f.cc(""), method, req, nil, hostapi.CodeCursorExpired)
	var sources hostapi.SessionImportSourcesView
	f.call(f.cc(""), hostapi.MethodSessionImportSources, hostapi.SessionImportSourcesRequest{
		Scope: f.scope(), AttachmentID: f.attachment,
	}, &sources, "")
	if p4ImportIDs(sources) != "agy,claude,codex,omp,opencode,vscode" {
		t.Fatal("disabled source still present")
	}
	if err := f.engine.ReconcilePluginsDesired(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	f.call(f.cc(""), method, req, nil, hostapi.CodeCursorExpired)
	f.call(f.cc(""), hostapi.MethodSessionImportPreview, f.preview(selected.EntryID), nil, hostapi.CodeNotFound)
	if f.selected().EntryID == selected.EntryID {
		t.Fatal("a new generation reused an old handle")
	}
}

func TestP4WP2SessionImportConfinement(t *testing.T) {
	for _, kind := range []string{"fifo", "symlink", "outside", "root-symlink"} {
		t.Run(kind, func(t *testing.T) {
			f := newP4ImportFixture(t)
			entry := f.selected()
			f.src.list = []pluginapi.ImportSourceSession{{Path: f.file, ID: "source-root", Cwd: f.ws, Children: 1}}
			outside := filepath.Join(t.TempDir(), "outside.jsonl")
			f.write(outside, "source-root", "Outside", f.ws)
			var err error
			switch kind {
			case "outside":
				f.src.list[0].Path = outside
			case "root-symlink":
				if err = os.Rename(f.src.root, f.src.root+".old"); err == nil {
					err = os.Symlink(f.src.root+".old", f.src.root)
				}
			default:
				if err = os.Rename(f.file, f.file+".old"); err == nil {
					if kind == "fifo" {
						err = unix.Mkfifo(f.file, 0600)
					} else {
						err = os.Symlink(outside, f.file)
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before := f.snapshot()
			if kind == "root-symlink" {
				f.call(f.cc(""), hostapi.MethodSessionImportList, f.query(), nil, hostapi.CodeNotFound)
			} else if page := f.page(f.query()); !page.Omitted || page.Complete || len(page.Entries) != 0 {
				t.Fatal("unsafe entry was issued or omission hidden")
			}
			f.call(f.cc(""), hostapi.MethodSessionImportPreview, f.preview(entry.EntryID), nil, hostapi.CodeNotFound)
			if f.snapshot() != before || f.src.loads.Load() != 0 {
				t.Fatal("invalid preview read the source or produced effects")
			}
			f.call(f.cc("unsafe"), hostapi.MethodSessionImportCommit, f.commit(entry.EntryID, ""), nil, hostapi.CodeNotFound)
			if f.src.hooks.Load() != 0 || f.src.loads.Load() != 0 || f.count("SELECT count(*) FROM sessions") != 0 {
				t.Fatal("invalid commit invoked a converter or hook")
			}
		})
	}
}
