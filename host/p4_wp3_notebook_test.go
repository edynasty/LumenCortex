package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/runtime"
)

const notebookUpload = `{"nbformat":4,"nbformat_minor":5,"metadata":{},"cells":[{"id":"c","cell_type":"code","source":["never()"],"metadata":{},"outputs":[],"execution_count":null}]}`

func TestP4WP3NotebookStaticValidation(t *testing.T) {
	code := hostapi.NotebookCellInput{CellID: "b-1", CellType: "code", Source: "line 1\nline 2"}
	for _, bad := range []any{
		&hostapi.NotebooksCreateRequest{Title: " \t"}, &hostapi.NotebooksCreateRequest{Title: "title\n"},
		&hostapi.NotebooksCreateRequest{Title: strings.Repeat("a", 97)}, &hostapi.NotebooksCreateRequest{Title: "ok", Language: "../python"},
		&hostapi.NotebooksGetRequest{NotebookID: "a/b"}, &hostapi.NotebooksExportRequest{NotebookID: ".."},
		&hostapi.NotebooksDeleteRequest{NotebookID: strings.Repeat("a", 129)}, &hostapi.NotebooksInterruptRequest{NotebookID: "a b"},
		&hostapi.NotebooksCellRunRequest{NotebookID: "n", CellID: "c.d"}, &hostapi.NotebooksRunRequest{},
		&hostapi.NotebooksCellAddRequest{NotebookID: "n", Cell: code, ExpectedVersion: 0},
		&hostapi.NotebooksCellAddRequest{NotebookID: "n", Cell: code, ExpectedVersion: 1, Index: ipynb.MaxCells},
		&hostapi.NotebooksCellUpdateRequest{NotebookID: "n", Cell: code, ExpectedVersion: -2},
		&hostapi.NotebooksCellUpdateRequest{NotebookID: "n", Cell: hostapi.NotebookCellInput{CellType: "code"}, ExpectedVersion: 1},
		&hostapi.NotebooksCellMoveRequest{NotebookID: "n", CellID: "c", ExpectedVersion: 1, Index: -1},
		&hostapi.NotebooksCellMoveRequest{NotebookID: "n", CellID: "c", ExpectedVersion: -1},
		&hostapi.NotebooksCellDeleteRequest{NotebookID: "n", CellID: "c", ExpectedVersion: 0},
		&hostapi.NotebooksKernelControlRequest{Language: "python", Action: "restart"},
		&hostapi.NotebooksArtifactLiveRequest{EvalSessionID: "../k", ArtifactID: "a"},
		&hostapi.NotebooksArtifactLiveRequest{EvalSessionID: "k", ArtifactID: "a\x00"},
		&hostapi.NotebooksArtifactStoredRequest{ArtifactID: strings.Repeat("g", 64)},
	} {
		if validP4NotebookRequest(bad) {
			t.Fatalf("accepted %#v", bad)
		}
	}
	for _, bad := range []hostapi.NotebookCellInput{
		{CellType: "code", Source: strings.Repeat("x", ipynb.MaxCellSourceBytes+1)}, {CellType: "code", Source: "\x00"},
		{CellType: "code", CellID: strings.Repeat("x", 65)}, {CellType: "other"}, {CellType: "code", Language: "a/b"},
	} {
		if notebookValidCell(bad, true) {
			t.Fatalf("accepted invalid %q cell", bad.CellType)
		}
	}
	for _, bad := range []string{"/private/x.ipynb", "null", "{}", "{", strings.Repeat("a", runtime.ExecutionNotebookMaxImportBytes+1),
		strings.Replace(notebookUpload, "never()", "\\u0000", 1), strings.Replace(notebookUpload, "code", "unknown", 1),
		strings.Replace(notebookUpload, "never()", strings.Repeat("x", ipynb.MaxCellSourceBytes+1), 1),
		strings.Replace(notebookUpload, "\"id\":\"c\"", "\"id\":\"../c\"", 1)} {
		if validP4NotebookRequest(&hostapi.NotebooksImportRequest{Title: "x", Data: bad}) {
			t.Errorf("accepted malformed import (%d bytes)", len(bad))
		}
	}
	if !notebookValidImport(notebookUpload) || !notebookValidCell(hostapi.NotebookCellInput{CellType: "raw", Source: strings.Repeat("x", ipynb.MaxCellSourceBytes)}, true) || !notebookValidTitle(strings.Repeat("\u65e5", 96)) {
		t.Fatal("valid boundary rejected")
	}
}

func notebookScope(t *testing.T, f *p4Fixture) hostapi.Scope {
	t.Helper()
	session, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "notebooks"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = session.ID
	return scope
}

func notebookCall(t *testing.T, f *p4Fixture, cmd, method string, req, dst any) {
	t.Helper()
	raw, err := f.facade.Call(context.Background(), f.cc(cmd), method, p4MustJSON(t, req))
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if dst != nil {
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
}

func TestP4WP3NotebookCASAndOfflineEditing(t *testing.T) {
	f := newP4Fixture(t, true)
	scope := notebookScope(t, f)
	a := f.attachment
	ctx := context.Background()
	var n hostapi.NotebookView
	create := hostapi.NotebooksCreateRequest{Scope: scope, AttachmentID: a, Title: "../private\\title", Language: "python"}
	notebookCall(t, f, "nb-create", hostapi.MethodNotebooksCreate, create, &n)
	id := n.NotebookID
	if id == "" || n.Version != 1 || n.DefaultLanguage != "python" {
		t.Fatalf("create: %+v", n)
	}
	var replay hostapi.NotebookView
	notebookCall(t, f, "nb-create", hostapi.MethodNotebooksCreate, create, &replay)
	if !replay.Omitted || replay.NotebookID != id || replay.Title != "" || replay.Document != "" {
		t.Fatalf("receipt leaked content or created another notebook: %+v", replay)
	}
	code := hostapi.NotebookCellInput{CellID: "a", CellType: "code", Source: "must_not_execute()"}
	add := hostapi.NotebooksCellAddRequest{Scope: scope, AttachmentID: a, NotebookID: id, ExpectedVersion: 1, Cell: code}
	notebookCall(t, f, "nb-add", hostapi.MethodNotebooksCellAdd, add, &n)
	update := hostapi.NotebooksCellUpdateRequest{Scope: scope, AttachmentID: a, NotebookID: id, ExpectedVersion: 1, Cell: code}
	update.Cell.Source = "edited"
	move := hostapi.NotebooksCellMoveRequest{Scope: scope, AttachmentID: a, NotebookID: id, ExpectedVersion: 1, CellID: "a", Index: 1}
	del := hostapi.NotebooksCellDeleteRequest{Scope: scope, AttachmentID: a, NotebookID: id, ExpectedVersion: 1, CellID: "a"}
	add.Cell = hostapi.NotebookCellInput{CellType: "markdown", CellID: "b", Source: "note"}
	for _, tc := range []struct {
		method string
		req    any
	}{
		{hostapi.MethodNotebooksCellAdd, add}, {hostapi.MethodNotebooksCellUpdate, update}, {hostapi.MethodNotebooksCellMove, move}, {hostapi.MethodNotebooksCellDelete, del},
	} {
		_, err := f.facade.Call(ctx, f.cc("stale-"+tc.method), tc.method, p4MustJSON(t, tc.req))
		if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
			t.Fatalf("stale %s: %v", tc.method, err)
		}
	}
	update.ExpectedVersion = 2
	notebookCall(t, f, "nb-update", hostapi.MethodNotebooksCellUpdate, update, &n)
	add.ExpectedVersion = 3
	add.Index = 1
	notebookCall(t, f, "nb-add-note", hostapi.MethodNotebooksCellAdd, add, &n)
	move.ExpectedVersion = 4
	notebookCall(t, f, "nb-move", hostapi.MethodNotebooksCellMove, move, &n)
	if len(n.Cells) != 2 || n.Cells[1].Source != "edited" || n.Cells[0].CellID != "b" {
		t.Fatalf("moved: %+v", n)
	}
	del.ExpectedVersion = 5
	del.CellID = "b"
	notebookCall(t, f, "nb-delete-cell", hostapi.MethodNotebooksCellDelete, del, &n)
	var got hostapi.NotebookView
	notebookCall(t, f, "", hostapi.MethodNotebooksGet, hostapi.NotebooksGetRequest{Scope: scope, AttachmentID: a, NotebookID: id}, &got)
	if got.Version != 6 || len(got.Cells) != 1 || got.Cells[0].ExecutionCount != nil || !strings.Contains(got.Document, "edited") {
		t.Fatalf("document: %+v", got)
	}
	var exported hostapi.NotebookExportView
	notebookCall(t, f, "", hostapi.MethodNotebooksExport, hostapi.NotebooksExportRequest{Scope: scope, AttachmentID: a, NotebookID: id}, &exported)
	if !strings.HasSuffix(exported.Filename, ".ipynb") || strings.ContainsAny(exported.Filename, "/\\\r\n") || !json.Valid([]byte(exported.Data)) {
		t.Fatalf("export: %+v", exported)
	}
	var imported hostapi.NotebookView
	notebookCall(t, f, "nb-import", hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{Scope: scope, AttachmentID: a, Title: "copy", Data: exported.Data}, &imported)
	if len(imported.Cells) != 1 || imported.Cells[0].Source != "edited" || imported.Cells[0].ExecutionCount != nil {
		t.Fatalf("import: %+v", imported)
	}
	var idle hostapi.NotebookInterruptResult
	notebookCall(t, f, "nb-idle", hostapi.MethodNotebooksInterrupt, hostapi.NotebooksInterruptRequest{Scope: scope, AttachmentID: a, NotebookID: id}, &idle)
	if idle.Status != "idle" || idle.RequestID != "" {
		t.Fatalf("idle interrupt: %+v", idle)
	}
	var removed hostapi.NotebookDeleteResult
	notebookCall(t, f, "nb-delete", hostapi.MethodNotebooksDelete, hostapi.NotebooksDeleteRequest{Scope: scope, AttachmentID: a, NotebookID: id}, &removed)
	var list hostapi.NotebooksListView
	notebookCall(t, f, "", hostapi.MethodNotebooksList, hostapi.NotebooksListRequest{Scope: scope, AttachmentID: a}, &list)
	if !removed.Deleted || len(list.Notebooks) != 1 || list.Notebooks[0].NotebookID != imported.NotebookID {
		t.Fatalf("delete/list: %+v %+v", removed, list)
	}
	_, err := f.facade.Call(ctx, f.cc(""), hostapi.MethodNotebooksRuntimes, p4MustJSON(t, hostapi.NotebooksRuntimesRequest{Scope: f.scope(), AttachmentID: a}))
	if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("disabled runtimes: %v", err)
	}
}

func TestP4WP3NotebookReadOnlyAndFenced(t *testing.T) {
	f := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		opts.Eval = &runtime.EvalOptions{Python: "/missing/private/python", JavaScript: "/missing/private/node"}
	})
	scope := notebookScope(t, f)
	a := f.attachment
	var n hostapi.NotebookView
	notebookCall(t, f, "import", hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{Scope: scope, AttachmentID: a, Title: "sensitive", Data: notebookUpload}, &n)
	var runtimes hostapi.NotebookRuntimesView
	notebookCall(t, f, "", hostapi.MethodNotebooksRuntimes, hostapi.NotebooksRuntimesRequest{Scope: f.scope(), AttachmentID: a}, &runtimes)
	var kernels hostapi.NotebooksKernelsView
	notebookCall(t, f, "", hostapi.MethodNotebooksKernels, hostapi.NotebooksKernelsRequest{Scope: scope, AttachmentID: a}, &kernels)
	var runs hostapi.NotebooksRunsView
	notebookCall(t, f, "", hostapi.MethodNotebooksRuns, hostapi.NotebooksRunsRequest{Scope: scope, AttachmentID: a}, &runs)
	var resources hostapi.NotebooksResourcesView
	notebookCall(t, f, "", hostapi.MethodNotebooksResources, hostapi.NotebooksResourcesRequest{Scope: scope, AttachmentID: a}, &resources)
	if runs.Runs == nil || kernels.Kernels == nil || resources.Kernels == nil || runtimes.Runtimes == nil || len(runs.Runs)+len(kernels.Kernels)+len(resources.Kernels) != 0 {
		t.Fatal("implicit activity or missing result arrays")
	}
	for _, action := range []hostapi.KernelAction{hostapi.KernelActionReset, hostapi.KernelActionClose} {
		var control hostapi.NotebookKernelControlResult
		notebookCall(t, f, "control-"+string(action), hostapi.MethodNotebooksKernelControl, hostapi.NotebooksKernelControlRequest{Scope: scope, AttachmentID: a, Language: "python", Action: action}, &control)
		if control.Applied {
			t.Fatal("reported action on nonexistent kernel")
		}
	}
	ctx := context.Background()
	if _, err := f.engine.RevokeSource(ctx, runtime.SourceSession, scope.SessionID, "privacy"); err != nil {
		t.Fatal(err)
	}
	legacy, err := f.engine.ExecutionNotebooks(ctx, scope.SessionID)
	if err != nil || len(legacy) != 1 || !legacy[0].Withdrawn || legacy[0].Title != "" {
		t.Fatalf("legacy contract: %+v %v", legacy, err)
	}
	for _, method := range []string{hostapi.MethodNotebooksGet, hostapi.MethodNotebooksList} {
		var first []byte
		for _, id := range []string{scope.SessionID, "missing"} {
			s := scope
			s.SessionID = id
			req := map[string]any{"scope": s, "attachmentId": a}
			if method == hostapi.MethodNotebooksGet {
				req["notebookId"] = n.NotebookID
			}
			raw, err := f.facade.Call(ctx, f.cc(""), method, p4MustJSON(t, req))
			if len(raw) != 0 || hostapi.CodeOf(err) != hostapi.CodeNotFound {
				t.Fatalf("%s disclosure: %s %v", method, raw, err)
			}
			encoded := p4MustJSON(t, err)
			if first != nil && !bytes.Equal(first, encoded) {
				t.Fatalf("distinguishable errors: %s vs %s", first, encoded)
			}
			first = encoded
		}
	}
}

func TestP4WP3NotebookRunReceiptAndUnavailableArtifacts(t *testing.T) {
	f := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		opts.Eval = &runtime.EvalOptions{Python: "/missing/private/python", JavaScript: "/missing/private/node"}
	})
	scope := notebookScope(t, f)
	a := f.attachment
	var n hostapi.NotebookView
	notebookCall(t, f, "import-run", hostapi.MethodNotebooksImport, hostapi.NotebooksImportRequest{Scope: scope, AttachmentID: a, Title: "plain", Data: notebookUpload}, &n)
	// No language has been chosen. The failure is recorded for this invocation
	// without resolving an interpreter, and replay of its receipt must not run again.
	r := hostapi.NotebooksCellRunRequest{Scope: scope, AttachmentID: a, NotebookID: n.NotebookID, CellID: "c"}
	var first, again hostapi.NotebookRunResult
	notebookCall(t, f, "run-once", hostapi.MethodNotebooksCellRun, r, &first)
	notebookCall(t, f, "run-once", hostapi.MethodNotebooksCellRun, r, &again)
	if !first.Partial || len(first.Cells) != 1 || first.Cells[0].Status != ipynb.StatusError || first.Cells[0].CellID != "c" || first.Notebook.Version != n.Version+1 || !again.Notebook.Omitted || again.Notebook.Version != first.Notebook.Version || len(again.Notebook.Cells) != 0 || len(again.Cells) != 1 || again.Cells[0] != first.Cells[0] {
		t.Fatalf("execution/receipt: %+v / %+v", first, again)
	}
	var run hostapi.NotebookRunResult
	notebookCall(t, f, "replay", hostapi.MethodNotebooksRun, hostapi.NotebooksRunRequest{Scope: scope, AttachmentID: a, NotebookID: n.NotebookID, Replay: true}, &run)
	if !run.Replay || !run.Partial || run.Notebook.Version != first.Notebook.Version+2 || len(run.Cells) != 1 || run.Cells[0].Status != ipynb.StatusError {
		t.Fatalf("whole replay: %+v", run)
	}
	for method, req := range map[string]any{
		hostapi.MethodNotebooksArtifactLive:   hostapi.NotebooksArtifactLiveRequest{Scope: scope, AttachmentID: a, EvalSessionID: "unknown", ArtifactID: "missing"},
		hostapi.MethodNotebooksArtifactStored: hostapi.NotebooksArtifactStoredRequest{Scope: scope, AttachmentID: a, ArtifactID: strings.Repeat("f", 64)},
	} {
		raw, err := f.facade.Call(context.Background(), f.cc(""), method, p4MustJSON(t, req))
		if hostapi.CodeOf(err) != hostapi.CodeNotFound || len(raw) != 0 {
			t.Fatalf("%s: %v %s", method, err, raw)
		}
	}
}

func TestP4WP3NotebookArtifactBoundsAndResources(t *testing.T) {
	h := &callEnv{p4: &p4Call{sessionID: "owner", method: hostapi.Method{Name: hostapi.MethodNotebooksArtifactLive}}}
	a := runtime.ExecutionArtifact{SessionID: "kernel", ArtifactID: "a", Data: []byte{0, 1, 255}, Size: 3, MIME: "image/png"}
	raw, err := notebookArtifactReply(h, a, "kernel", nil)
	if err != nil {
		t.Fatal(err)
	}
	view := raw.(hostapi.NotebookArtifactView)
	if view.SessionID != "owner" || view.EvalSessionID != "kernel" || view.DataBase64 != base64.StdEncoding.EncodeToString(a.Data) {
		t.Fatalf("artifact: %+v", view)
	}
	a.Data = make([]byte, hostapi.MaxProjectionPageBytes*3/4)
	a.Size = int64(len(a.Data))
	if _, err := notebookArtifactReply(h, a, "kernel", nil); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("base64 plus metadata exceeds wire budget: %v", err)
	}
	k := evalapi.Session{ID: "k", Workspace: "private", LastError: "private", ActiveRequestID: "q", Generation: 7, State: evalapi.StateReady, Enforcement: evalapi.EnforcementView{Memory: "hard", Notes: []string{"private"}}}
	v := notebookResource(k, []evalapi.Result{{SessionID: "foreign", RequestID: "private"}, {SessionID: "k", RequestID: "r", Stdout: "private", Usage: evalapi.Usage{CPUMs: 9}, Artifacts: []evalapi.Artifact{{ID: "a", SessionID: "k", Path: "private"}}}})
	if len(v.Results) != 1 || v.Results[0].Usage.CPUMS != 9 || v.ActiveRequestID != "q" || v.Generation != "7" || v.Enforcement.Memory != "hard" || bytes.Contains(p4MustJSON(t, v), []byte("private")) {
		t.Fatalf("resource projection: %+v", v)
	}
}
