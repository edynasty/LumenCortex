package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
)

type p4DeclProbe struct {
	descriptors []pluginapi.DeclarativeContribution
	reads       atomic.Int32
	calls       atomic.Int32
	effects     atomic.Int32
	revision    atomic.Uint64
	page        func(context.Context, pluginapi.DeclarativeDataRequest) (pluginapi.DeclarativePage, error)
}

func (*p4DeclProbe) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{ID: "fixture", Name: "Fixture", Version: "1", APIVersion: 1, Capabilities: []string{pluginapi.CapabilityDeclarative}}
}

func (*p4DeclProbe) Start(context.Context, pluginapi.Host) error { return nil }
func (*p4DeclProbe) Stop(context.Context) error                  { return nil }

func (p *p4DeclProbe) DeclarativeContributions(context.Context) ([]pluginapi.DeclarativeContribution, error) {
	p.reads.Add(1)
	return p.descriptors, nil
}

func (p *p4DeclProbe) DeclarativeData(ctx context.Context, req pluginapi.DeclarativeDataRequest) (pluginapi.DeclarativePage, error) {
	p.calls.Add(1)
	if p.page != nil {
		return p.page(ctx, req)
	}
	return p.rows(req), nil
}

func (p *p4DeclProbe) rows(req pluginapi.DeclarativeDataRequest) pluginapi.DeclarativePage {
	revision := p.revision.Load()
	out := pluginapi.DeclarativePage{Offset: req.Offset, Total: 3, Snapshot: revision}
	for i := req.Offset; i < min(req.Offset+req.Limit, out.Total); i++ {
		out.Rows = append(out.Rows, map[string]string{"item": strconv.FormatUint(revision, 10) + "-" + strconv.Itoa(i)})
	}
	return out
}

func (p *p4DeclProbe) DeclarativeAction(_ context.Context, req pluginapi.DeclarativeActionRequest) error {
	p.effects.Add(1)
	if req.ContributionID != "items" || req.ActionID != "change" {
		return errors.New("unregistered operation reached plugin")
	}
	switch req.Params["name"] {
	case "panic-fixture":
		panic(req.Params["name"])
	case "error-fixture":
		return errors.New(req.Params["name"])
	}
	return nil
}

func newP4DeclFixture(t *testing.T) (*p4Fixture, *p4DeclProbe, hostapi.PluginsDeclarativeDataRequest) {
	t.Helper()
	descriptor := func(id string) pluginapi.DeclarativeContribution {
		return pluginapi.DeclarativeContribution{
			ID: id, ContributionAPIVersion: 1, RequiredContributionVersion: 1, Renderer: "table",
			Actions: []pluginapi.DeclarativeAction{
				{ID: "read", Kind: "data"}, {ID: "other", Kind: "data"},
				{ID: "change", Kind: "action", Parameters: []string{"name"}},
			},
		}
	}
	future, renderer, badKind := descriptor("future"), descriptor("renderer"), descriptor("badkind")
	future.RequiredContributionVersion = 2
	renderer.Renderer = "<unsafe>"
	badKind.Actions[0].Kind = "run"
	p := &p4DeclProbe{descriptors: []pluginapi.DeclarativeContribution{descriptor("items"), renderer, future, badKind}}
	p.revision.Store(1)
	f := newP4FixtureOptions(t, true, func(opts *runtime.Options) {
		opts.Plugins = []pluginapi.Plugin{p}
	})
	for _, row := range f.engine.HostPluginsDeclarativeCatalog() {
		if row.ID == "items" && row.Available && row.InstanceGeneration != 0 {
			return f, p, hostapi.PluginsDeclarativeDataRequest{
				Scope: f.scope(), AttachmentID: f.attachment, PluginID: row.PluginID,
				PluginInstanceGeneration: strconv.FormatUint(row.InstanceGeneration, 10),
				ContributionID:           row.ID, ActionID: "read", Limit: 1,
			}
		}
	}
	t.Fatal("no running fixture contribution")
	return nil, nil, hostapi.PluginsDeclarativeDataRequest{}
}

func p4DeclAction(req hostapi.PluginsDeclarativeDataRequest) hostapi.PluginsDeclarativeActionRequest {
	return hostapi.PluginsDeclarativeActionRequest{
		Scope: req.Scope, AttachmentID: req.AttachmentID, PluginID: req.PluginID,
		PluginInstanceGeneration: req.PluginInstanceGeneration, ContributionID: req.ContributionID,
		ActionID: "change", Params: map[string]string{"name": "private-fixture-value"},
	}
}

func p4DeclPage(t *testing.T, f *p4Fixture, req hostapi.PluginsDeclarativeDataRequest) hostapi.PluginsDeclarativeDataView {
	t.Helper()
	raw, err := f.facade.Call(context.Background(), f.cc(""), hostapi.MethodPluginsDeclarativeData, p4MustJSON(t, req))
	if err != nil {
		t.Fatal(err)
	}
	var page hostapi.PluginsDeclarativeDataView
	if err := json.Unmarshal(raw, &page); err != nil || page.Rows == nil || page.PluginInstanceGeneration != req.PluginInstanceGeneration {
		t.Fatal("invalid plugin page")
	}
	return page
}

func p4DeclRefusal(t *testing.T, f *p4Fixture, cc *CallContext, method string, req any, want hostapi.Code) {
	t.Helper()
	raw, err := f.facade.Call(context.Background(), cc, method, p4MustJSON(t, req))
	if hostapi.CodeOf(err) != want || len(raw) != 0 {
		t.Fatalf("%s: code=%v bytes=%d, want %v with no result", method, hostapi.CodeOf(err), len(raw), want)
	}
}

func TestP4WP2PluginLifecycleDeclCatalog(t *testing.T) {
	f, p, req := newP4DeclFixture(t)
	ctx := context.Background()
	if _, err := f.engine.ListImportSessions(ctx, "omp", runtime.ImportListOptions{Root: t.TempDir()}); err != nil {
		t.Fatalf("API1 import source unusable: %v", err)
	}
	// Neither a mutation to the supplier's descriptors nor to an exported
	// catalog copy can change the immutable registration.
	p.descriptors[0].Actions[0].ID = "replaced"
	for _, row := range f.engine.HostPluginsDeclarativeCatalog() {
		if row.ID == "items" {
			row.Actions[0].ID = "replaced"
		}
	}
	read := func(method string) []byte {
		t.Helper()
		raw, err := f.facade.Call(ctx, f.cc(""), method, p4MustJSON(t, hostapi.PluginsDeclarativeCatalogRequest{Scope: f.scope(), AttachmentID: f.attachment}))
		if err != nil || bytes.Contains(raw, []byte("unsafe")) || bytes.Contains(raw, []byte("replaced")) || bytes.Contains(raw, []byte(":null")) {
			t.Fatalf("unsafe or failed metadata read: %v", err)
		}
		return raw
	}
	raw := read(hostapi.MethodPluginsDeclarativeCatalog)
	status := read(hostapi.MethodPluginsRuntimeStatus)
	if !bytes.Equal(raw, read(hostapi.MethodPluginsDeclarativeCatalog)) || !bytes.Equal(status, read(hostapi.MethodPluginsRuntimeStatus)) || p.reads.Load() != 1 {
		t.Fatal("observation re-entered plugin code or changed registration")
	}
	var cat hostapi.PluginsDeclarativeCatalogView
	if json.Unmarshal(raw, &cat) != nil || len(cat.Contributions) != 4 {
		t.Fatal("missing contribution descriptors")
	}
	for i, id := range []string{"badkind", "future", "items", "renderer"} {
		c := cat.Contributions[i]
		if c.ContributionID != id || c.PluginInstanceGeneration != req.PluginInstanceGeneration || c.Available != (id == "items") {
			t.Fatalf("incorrect availability or identity for %s", id)
		}
		if c.Available {
			if c.Renderer != "table" || len(c.Actions) != 3 || c.Actions[0].ID != "change" || c.Actions[2].Kind != "data" {
				t.Fatal("catalog lost registered actions")
			}
			continue
		}
		if c.Reason == "" || c.Actions == nil || len(c.Actions) != 0 || (id == "future" && c.RequiredContributionVersion != 2) {
			t.Fatalf("unavailable %s not explicitly represented", id)
		}
		bad := p4DeclAction(req)
		bad.ContributionID = id
		p4DeclRefusal(t, f, f.cc("unsupported-"+id), hostapi.MethodPluginsDeclarativeAction, bad, hostapi.CodeNotSupported)
	}
	bad := p4DeclAction(req)
	bad.ActionID = "read"
	p4DeclRefusal(t, f, f.cc("no-read-as-action"), hostapi.MethodPluginsDeclarativeAction, bad, hostapi.CodeNotSupported)
	req.ActionID = "change"
	p4DeclRefusal(t, f, f.cc(""), hostapi.MethodPluginsDeclarativeData, req, hostapi.CodeNotSupported)
	req.PluginInstanceGeneration, req.ActionID = "1", "unknown"
	p4DeclRefusal(t, f, f.cc(""), hostapi.MethodPluginsDeclarativeData, req, hostapi.CodeNotFound)
	if p.effects.Load() != 0 || p.calls.Load() != 0 {
		t.Fatal("unsupported or unknown action invoked a callback")
	}
}

func TestP4WP2PluginLifecycleDeclCursor(t *testing.T) {
	f, p, req := newP4DeclFixture(t)
	first := p4DeclPage(t, f, req)
	if len(first.Rows) != 1 || first.Rows[0]["item"] != "1-0" || first.NextCursor == "" || first.Complete || first.Omitted {
		t.Fatal("first page did not report a genuine continuation")
	}
	req.Cursor = first.NextCursor
	const method = hostapi.MethodPluginsDeclarativeData
	foreign := f.cc("")
	foreign.Principal.Name = "another"
	p4DeclRefusal(t, f, foreign, method, req, hostapi.CodeCursorScopeMismatch)
	foreign = f.cc("")
	foreign.ClientID = "other"
	p4DeclRefusal(t, f, foreign, method, req, hostapi.CodeCursorScopeMismatch)
	changed := req
	changed.ActionID = "other"
	p4DeclRefusal(t, f, f.cc(""), method, changed, hostapi.CodeCursorScopeMismatch)
	changed = req
	changed.Cursor += "x"
	p4DeclRefusal(t, f, f.cc(""), method, changed, hostapi.CodeCursorExpired)
	if p.calls.Load() != 1 {
		t.Fatal("invalid cursor reached contributor")
	}
	req.Limit = 2
	last := p4DeclPage(t, f, req)
	if len(last.Rows) != 2 || last.Rows[0]["item"] != "1-1" || last.Rows[1]["item"] != "1-2" || !last.Complete || last.Omitted || last.NextCursor != "" {
		t.Fatal("continuation did not honor its signed offset and new limit")
	}
	p.revision.Store(2)
	p4DeclRefusal(t, f, f.cc(""), method, req, hostapi.CodeCursorExpired)
	req.Cursor = ""
	second := p4DeclPage(t, f, req)
	if second.Rows[0]["item"] != "2-0" || second.NextCursor == "" {
		t.Fatal("new revision not observable")
	}
	req.Cursor = first.NextCursor
	p4DeclRefusal(t, f, f.cc(""), method, req, hostapi.CodeCursorExpired)
	req.Cursor = second.NextCursor
	ctx := context.Background()
	if err := f.engine.ReconcilePluginsDesired(ctx, map[string]bool{req.PluginID: true}); err != nil {
		t.Fatal(err)
	}
	p4DeclRefusal(t, f, f.cc(""), method, req, hostapi.CodeCursorExpired)
	p4DeclRefusal(t, f, f.cc("withdrawn"), hostapi.MethodPluginsDeclarativeAction, p4DeclAction(req), hostapi.CodeStaleEpoch)
	if err := f.engine.ReconcilePluginsDesired(ctx, nil); err != nil {
		t.Fatal(err)
	}
	p4DeclRefusal(t, f, f.cc("old-instance"), hostapi.MethodPluginsDeclarativeAction, p4DeclAction(req), hostapi.CodeStaleEpoch)
	old := req.PluginInstanceGeneration
	for _, c := range f.engine.HostPluginsDeclarativeCatalog() {
		if c.ID == req.ContributionID {
			req.PluginInstanceGeneration = strconv.FormatUint(c.InstanceGeneration, 10)
		}
	}
	if req.PluginInstanceGeneration == old || p.effects.Load() != 0 {
		t.Fatal("instance was reused or a stale action dispatched")
	}
	// Recreate even the same plugin revision, count and action under the
	// replacement instance. Generation alone must invalidate the old cursor.
	req.Cursor = ""
	p4DeclPage(t, f, req)
	req.Cursor = second.NextCursor
	p4DeclRefusal(t, f, f.cc(""), method, req, hostapi.CodeCursorExpired)
}

func TestP4WP2PluginLifecycleDeclCancel(t *testing.T) {
	f, p, req := newP4DeclFixture(t)
	req.Cursor = p4DeclPage(t, f, req).NextCursor
	entered, canceled, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	block := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(block) })
	defer unblock()
	p.page = func(ctx context.Context, r pluginapi.DeclarativeDataRequest) (pluginapi.DeclarativePage, error) {
		rows := p.rows(r)
		if r.Offset != 0 {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-block
			close(returned)
		}
		return rows, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("plugin did not reach cancellation boundary")
		}
	}
	var writes atomic.Int32
	done := make(chan struct{})
	var result error
	raw := p4MustJSON(t, req)
	go func() {
		defer close(done)
		result = f.facade.CallWithWriter(ctx, f.cc(""), hostapi.MethodPluginsDeclarativeData, raw, func(json.RawMessage) error {
			writes.Add(1)
			return nil
		})
	}()
	wait(entered)
	cancel()
	wait(canceled)
	wait(done)
	if hostapi.CodeOf(result) != hostapi.CodeCancelled {
		t.Fatalf("cancellation returned %v", hostapi.CodeOf(result))
	}
	p.revision.Store(2)
	req.Cursor = ""
	if got := p4DeclPage(t, f, req); got.Rows[0]["item"] != "2-0" {
		t.Fatal("could not read the replacement snapshot")
	}
	unblock()
	wait(returned)
	if got := p4DeclPage(t, f, req); got.Rows[0]["item"] != "2-0" || writes.Load() != 0 {
		t.Fatal("late page published or overwrote a new snapshot")
	}
	// Withdrawal after the handler returns, but before the writer, must also
	// be caught. No second invocation is needed to check the pin.
	f.facade.testEncodeHook = func(name string, _ any) error {
		if name == hostapi.MethodPluginsDeclarativeData {
			return f.engine.ReconcilePluginsDesired(context.Background(), map[string]bool{req.PluginID: true})
		}
		return nil
	}
	p4DeclRefusal(t, f, f.cc(""), hostapi.MethodPluginsDeclarativeData, req, hostapi.CodeStaleEpoch)
}

func TestP4WP2PluginLifecycleDeclDataValidation(t *testing.T) {
	f, p, req := newP4DeclFixture(t)
	for name, change := range map[string]func(*pluginapi.DeclarativePage){
		"markup":       func(page *pluginapi.DeclarativePage) { page.Rows[0]["item"] = "<script>" },
		"url":          func(page *pluginapi.DeclarativePage) { page.Rows[0]["item"] = "https://example.invalid" },
		"path":         func(page *pluginapi.DeclarativePage) { page.Rows[0]["item"] = "location=/private/fixture" },
		"concealed":    func(page *pluginapi.DeclarativePage) { page.Rows[0]["reasoning"] = "private" },
		"wrong offset": func(page *pluginapi.DeclarativePage) { page.Offset++ },
		"excess":       func(page *pluginapi.DeclarativePage) { page.Rows = append(page.Rows, page.Rows[0]) },
		"partial":      func(page *pluginapi.DeclarativePage) { page.Rows = nil },
	} {
		t.Run(name, func(t *testing.T) {
			p.page = func(_ context.Context, r pluginapi.DeclarativeDataRequest) (pluginapi.DeclarativePage, error) {
				page := p.rows(r)
				change(&page)
				return page, nil
			}
			p4DeclRefusal(t, f, f.cc(""), hostapi.MethodPluginsDeclarativeData, req, hostapi.CodeInternal)
		})
	}
}

func TestP4WP2PluginLifecycleDeclAction(t *testing.T) {
	f, p, req := newP4DeclFixture(t)
	ctx := context.Background()
	const method = hostapi.MethodPluginsDeclarativeAction
	req.Cursor = p4DeclPage(t, f, req).NextCursor
	action := p4DeclAction(req)
	payload := p4MustJSON(t, action)
	cc := f.cc("no-digest")
	cc.SensitiveDigest = nil
	p4DeclRefusal(t, f, cc, method, action, hostapi.CodeNotSupported)
	bad := action
	bad.Params = map[string]string{"extra": "unexpected"}
	p4DeclRefusal(t, f, f.cc("unknown-param"), method, bad, hostapi.CodeInvalidArgument)
	bad.Params = map[string]string{"name": "javascript:alert(1)"}
	p4DeclRefusal(t, f, f.cc("unsafe-param"), method, bad, hostapi.CodeInvalidArgument)
	if p.effects.Load() != 0 {
		t.Fatal("rejected input reached the plugin")
	}
	raw, err := f.facade.Call(ctx, f.cc("apply-once"), method, payload)
	if err != nil {
		t.Fatal(err)
	}
	var view hostapi.PluginsDeclarativeActionResult
	if json.Unmarshal(raw, &view) != nil || !view.Applied || view.PluginInstanceGeneration != req.PluginInstanceGeneration {
		t.Fatal("action acknowledgment missing generation or applied bit")
	}
	replayed, err := f.facade.Call(ctx, f.cc("apply-once"), method, payload)
	if err != nil || !bytes.Equal(replayed, raw) || p.effects.Load() != 1 {
		t.Fatal("action replay was not the original settlement")
	}
	bad.Params = map[string]string{"name": "changed"}
	p4DeclRefusal(t, f, f.cc("apply-once"), method, bad, hostapi.CodeIdempotencyConflict)
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "apply-once", "p4client", f.facade.WorkspaceID())
	if err != nil {
		t.Fatal(err)
	}
	proof, ok := p4ProofOpen(rec)
	var fields map[string]any
	if !ok || json.Unmarshal(proof.Reply, &fields) != nil || len(fields) != 2 || fields["applied"] != true ||
		fields["pluginInstanceGeneration"] != req.PluginInstanceGeneration || strings.Contains(rec.ResultJSON, action.Params["name"]) {
		t.Fatal("action receipt persisted more than the safe acknowledgment")
	}
	p4DeclRefusal(t, f, f.cc(""), hostapi.MethodPluginsDeclarativeData, req, hostapi.CodeCursorExpired)
	for i, param := range []string{"error-fixture", "panic-fixture"} {
		action.Params["name"] = param
		cmd := "uncertain-" + strconv.Itoa(i)
		p4DeclRefusal(t, f, f.cc(cmd), method, action, hostapi.CodeOutcomeUnknown)
		rec, err := f.engine.GetHostReceipt(ctx, f.ns, cmd, "p4client", f.facade.WorkspaceID())
		if err != nil || rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionOutcomeUnknown ||
			strings.Contains(rec.ResultJSON+rec.ErrorJSON, param) {
			t.Fatal("ambiguous plugin effect was rejected or leaked arguments")
		}
	}
	if p.effects.Load() != 3 {
		t.Fatalf("unexpected number of effects: %d", p.effects.Load())
	}
}
