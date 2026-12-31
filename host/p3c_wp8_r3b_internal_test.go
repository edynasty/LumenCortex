package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// TestWP8R315PreflightCancelMapping proves a canceled or deadline context inside the
// WP8 preflight grant hold maps to CANCELED/DEADLINE_EXCEEDED, never INTERNAL.
func TestWP8R315PreflightCancelMapping(t *testing.T) {
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	raw := mustJSON(t, struct {
		Scope hostapi.Scope `json:"scope"`
	}{Scope: hostapi.Scope{WorkspaceID: "ws"}})
	for _, method := range []string{"workspace.storageHealth", "checks.sessionDetail", "hub.view"} {
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		scopeRaw := raw
		if method != "workspace.storageHealth" {
			scopeRaw = mustJSON(t, struct {
				Scope hostapi.Scope `json:"scope"`
			}{Scope: hostapi.Scope{WorkspaceID: "ws", SessionID: "s1"}})
		}
		if _, err := PreflightWP8Read(canceled, 5, gate, method, scopeRaw, nil, hostapi.TransportEmbedded); hostapi.CodeOf(err) != hostapi.CodeCancelled {
			t.Fatalf("%s canceled preflight = %v, want CANCELED", method, err)
		}
		expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel2()
		if _, err := PreflightWP8Read(expired, 5, gate, method, scopeRaw, nil, hostapi.TransportEmbedded); hostapi.CodeOf(err) != hostapi.CodeDeadlineExceeded {
			t.Fatalf("%s expired preflight = %v, want DEADLINE_EXCEEDED", method, err)
		}
	}
}

// TestWP8R316PluginManifestValidation proves unsafe identifiers, markup, bidi/control
// text and non-pluginID import sources are rejected in the WP8 projection.
func TestWP8R316PluginManifestValidation(t *testing.T) {
	valid := func() runtime.PluginCatalog {
		return runtime.PluginCatalog{APIVersion: 1, Plugins: []runtime.PluginInfo{
			{Manifest: pluginapi.Manifest{ID: "safe", Name: "Safe", Version: "1", APIVersion: 1}, Enabled: true, State: runtime.PluginRunning},
		}}
	}
	if _, err := wp8ProjectPluginCatalog(valid()); err != nil {
		t.Fatalf("safe catalog refused: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(c *runtime.PluginCatalog)
	}{
		{"empty id row zero", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.ID = "" }},
		{"id with space", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.ID = "has space" }},
		{"id uppercase", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.ID = "Upper" }},
		{"markup in name", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.Name = "<script>alert(1)</script>" }},
		{"bidi control in description", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.Description = "abc\u202edef" }},
		{"active url in name", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.Name = "see https://evil.example" }},
		{"absolute path text", func(c *runtime.PluginCatalog) { c.Plugins[0].Manifest.Description = "reads /etc/passwd" }},
		{"unsafe import source id", func(c *runtime.PluginCatalog) {
			c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "../escape", Name: "x", Converter: 1}
		}},
		{"nonempty import source markup", func(c *runtime.PluginCatalog) {
			c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "safe-id", Name: "<b>bold</b>", Converter: 1}
		}},
	}
	for _, tc := range cases {
		c := valid()
		tc.mutate(&c)
		if _, err := wp8ProjectPluginCatalog(c); err == nil {
			t.Errorf("%s: unsafe manifest accepted", tc.name)
		}
	}
	// A zero LastFailureAt must be omitted, not serialized as a zero timestamp.
	c := valid()
	zero := time.Time{}
	c.Plugins[0].State = runtime.PluginFailed
	c.Plugins[0].LastFailureAt = &zero
	out, err := wp8ProjectPluginCatalog(c)
	if err != nil {
		t.Fatal(err)
	}
	resp := out.(hostapi.WP8PluginsCatalogInspectResponse)
	if resp.Plugins[0].LastFailureAt != "" {
		t.Fatalf("zero LastFailureAt serialized: %q", resp.Plugins[0].LastFailureAt)
	}
}

// TestWP8R317SafeRelativeCasefold proves protected components are rejected in any case,
// nested, and that invalid UTF-8 never passes.
func TestWP8R317SafeRelativeCasefold(t *testing.T) {
	for _, bad := range []string{".git", ".git/x", ".GIT/x", ".Git/config", "a/.git/x", "a/.GIT/x", ".lumencortex/x", ".LUMENCORTEX/x", "a/.lumencortex/state", "a/b/.git", "\xff\xfe", "", ".", "..", "../x", "a\\b"} {
		if wp8SafeRelative(bad) {
			t.Errorf("wp8SafeRelative(%q) accepted", bad)
		}
	}
	for _, good := range []string{"a/b.txt", "README.md", "git/config", "x.gitignore", ".gitx/y"} {
		if !wp8SafeRelative(good) {
			t.Errorf("wp8SafeRelative(%q) rejected", good)
		}
	}
}

func wp8SkillPageEnv() *callEnv {
	return &callEnv{
		WorkspaceFacade: &WorkspaceFacade{workspaceID: "ws"},
		cc:              &CallContext{ClientID: "client"},
		p3:              &p3Call{method: hostapi.Method{Name: hostapi.MethodWP8SkillsList}},
	}
}

func BenchmarkWP8SkillPage(b *testing.B) {
	for _, tc := range []struct{ name, description string }{
		{"200", strings.Repeat("describe this skill ", 8)},
		{"escaped_overflow", strings.Repeat("<&>", 256)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h := wp8SkillPageEnv()
			cat := skills.WP8Catalog{Entries: make([]skills.WP8CatalogEntry, 200), Cut: "cut"}
			for i := range cat.Entries {
				id := "skill-" + strconv.Itoa(1000+i)
				cat.Entries[i].Skill = skills.Skill{ID: id, Name: id, Scope: "project", Source: "lumencortex", Enabled: true, Description: tc.description}
			}
			for b.Loop() {
				if _, err := h.wp8SkillPage(cat, "project", "", 200); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestWP8SkillPageByteBoundary(t *testing.T) {
	h := wp8SkillPageEnv()
	cat := skills.WP8Catalog{Cut: "cut", Incomplete: true}
	basis := p3Key(h.p3ScopeKey(), "wp8.skill-catalog-basis.v1", "project", cat.Cut)
	cursor := func(pos string) string {
		return pos + "." + p3Key(h.p3ScopeKey(), hostapi.MethodWP8SkillsList, "project", basis, "10", pos)
	}
	read := func(after string) hostapi.WP8SkillsListResponse {
		t.Helper()
		v, err := h.wp8SkillPage(cat, "project", after, 10)
		if err != nil {
			t.Fatal(err)
		}
		return v.(hostapi.WP8SkillsListResponse)
	}
	if got := read(""); got.Items == nil || len(got.Items) != 0 || got.HasMore || got.Next != "" || got.Basis != basis {
		t.Fatalf("empty page: %+v", got)
	}
	cat.Entries = make([]skills.WP8CatalogEntry, 11)
	for i := range cat.Entries {
		cat.Entries[i].ID = strconv.Itoa(i)
	}
	cat.Entries[9].Error = "private source path"
	cat.Entries[9].Description = "<&>\"\n"
	cat.Entries[10].Description = "x"
	first := read("")
	if first.Next != cursor("10") || !first.HasMore || len(first.Items) != 10 || first.Basis != basis ||
		first.IncompleteReason != "CATALOG_SOURCE_LIMIT" || first.Items[9].Error != "SKILL_SOURCE_UNAVAILABLE" {
		t.Fatalf("limited page: %+v", first)
	}
	// Fill the signed page exactly, then force a byte cut at the 9 -> 10 digit change.
	fill := func(index int, page hostapi.WP8SkillsListResponse) {
		t.Helper()
		wire, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		cat.Entries[index].Description += strings.Repeat("x", (512<<10)-len(wire))
	}
	fill(9, first)
	if got := read(""); len(got.Items) != 10 || got.Next != cursor("10") {
		t.Fatalf("exact fit: n=%d next=%q", len(got.Items), got.Next)
	}
	cat.Entries[9].Description += "x"
	cut := read("")
	if len(cut.Items) != 9 || !cut.HasMore || cut.Next != cursor("9") || cut.Items[8].ID != "8" {
		t.Fatalf("byte cut: n=%d next=%q", len(cut.Items), cut.Next)
	}
	last := read(cut.Next)
	if len(last.Items) != 2 || last.Items[0].ID != "9" || last.Items[1].ID != "10" || last.HasMore || last.Next != "" {
		t.Fatalf("final page: n=%d next=%q", len(last.Items), last.Next)
	}
	if _, err := h.wp8SkillPage(cat, "project", cut.Next, 9); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("changed limit: %v", err)
	}
	// At EOF the last item fits only without the continuation field.
	fill(10, last)
	if got := read(cut.Next); got.HasMore || got.Next != "" || len(got.Items) != 2 {
		t.Fatalf("exact EOF fit: n=%d next=%q", len(got.Items), got.Next)
	}
	cat.Entries[10].Description += "x"
	if got := read(cut.Next); !got.HasMore || got.Next != cursor("10") || len(got.Items) != 1 {
		t.Fatalf("EOF byte cut: n=%d next=%q", len(got.Items), got.Next)
	}
	cat.Entries[9].Description = strings.Repeat("&", 90<<10)
	if _, err := h.wp8SkillPage(cat, "project", cut.Next, 10); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("unfit first row: %v", err)
	}
}

// TestWP8R314ZeroProgress proves an unfit-first item in any paged section fails typed
// instead of emitting a page that cannot make progress.
func TestWP8R314ZeroProgress(t *testing.T) {
	big := strings.Repeat("a", 600<<10)
	mk := func() runtime.HostTaskContextWP8 {
		var v runtime.HostTaskContextWP8
		v.SessionID = "s"
		return v
	}
	// Oversized obligations.
	v := mk()
	v.Obligations = []string{big}
	if _, _, err := wp8ProjectTaskContext(v, 0, 1); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("oversized obligations = %v, want PAYLOAD_TOO_LARGE", err)
	}
	// First reference unfit.
	v = mk()
	var zero int64
	v.WindowStart = &zero
	v.References = []runtime.HostTaskReferenceWP8{{ID: big}}
	if _, _, err := wp8ProjectTaskContext(v, 0, 1); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("unfit first reference = %v, want PAYLOAD_TOO_LARGE", err)
	}
	// First notification unfit.
	v = mk()
	v.Notifications = []runtime.HostTaskNotice{{Seq: 1, NotificationID: big}}
	if _, _, err := wp8ProjectTaskContext(v, 0, 1); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("unfit first notification = %v, want PAYLOAD_TOO_LARGE", err)
	}
	// Two fitting references page forward with progress.
	v = mk()
	v.WindowStart = &zero
	v.References = []runtime.HostTaskReferenceWP8{{ID: "r1", Kind: "k"}, {ID: "r2", Kind: "k"}}
	out1, next1, err := wp8ProjectTaskContext(v, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !out1.ReferenceHasMore || next1 != 1 {
		t.Fatalf("first ref page: hasMore=%v next=%d", out1.ReferenceHasMore, next1)
	}
	out2, next2, err := wp8ProjectTaskContext(v, next1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out2.ReferenceHasMore || next2 != 0 || out2.References == nil || len(*out2.References) != 1 || (*out2.References)[0].ID != "r2" {
		t.Fatalf("second ref page lost progress: %+v next=%d", out2, next2)
	}
}

// TestWP8R307BoundedProjectionRefusal proves the shared atomic bound refuses oversized
// concrete DTOs for the atomic handlers.
func TestWP8R307BoundedProjectionRefusal(t *testing.T) {
	big := strings.Repeat("w", hostapi.MaxProjectionPageBytes)
	detail := hostapi.WP8ChecksSessionDetailResponse{WarningCodes: []string{big}}
	if _, err := wp8BoundedProjection(detail); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("oversized checks detail = %v, want PAYLOAD_TOO_LARGE", err)
	}
	hub := hostapi.WP8HubViewResponse{Root: big}
	if _, err := wp8BoundedProjection(hub); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("oversized hub view = %v, want PAYLOAD_TOO_LARGE", err)
	}
	if _, err := wp8BoundedProjection(hostapi.WP8HubViewResponse{Root: "small"}); err != nil {
		t.Fatalf("small projection refused: %v", err)
	}
}

// TestWP8R316ImportAndTextRows proves WP8 plugin text validation rejects paths, invalid
// UTF-8, control and format characters in import sources and manifest fields.
func TestWP8R316ImportAndTextRows(t *testing.T) {
	valid := func() runtime.PluginCatalog {
		return runtime.PluginCatalog{APIVersion: 1, Plugins: []runtime.PluginInfo{
			{Manifest: pluginapi.Manifest{ID: "safe", Name: "Safe", Version: "1", APIVersion: 1}, Enabled: true, State: runtime.PluginRunning},
		}}
	}
	cases := []struct {
		name   string
		mutate func(c *runtime.PluginCatalog)
	}{
		{"import id embedded path", func(c *runtime.PluginCatalog) {
			c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "safe-id", Name: "reads /etc/passwd", Converter: 1}
		}},
		{"import name invalid utf8", func(c *runtime.PluginCatalog) {
			c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "safe-id", Name: "\xff\xfe", Converter: 1}
		}},
		{"manifest description invalid utf8", func(c *runtime.PluginCatalog) {
			c.Plugins[0].Manifest.Description = "\xff\xfe"
		}},
		{"manifest name embedded unix path", func(c *runtime.PluginCatalog) {
			c.Plugins[0].Manifest.Name = "see /var/lib/secret"
		}},
		{"import id with uppercase", func(c *runtime.PluginCatalog) {
			c.Plugins[0].ImportSource = &pluginapi.ImportSourceInfo{ID: "Upper", Name: "x", Converter: 1}
		}},
	}
	for _, tc := range cases {
		c := valid()
		tc.mutate(&c)
		if _, err := wp8ProjectPluginCatalog(c); err == nil {
			t.Errorf("%s: unsafe row accepted", tc.name)
		}
	}
}

// TestWP8R315CompositeModifiers proves compound capabilities require their implied base
// grant in preflight and embedded-only required capabilities are refused on the daemon
// transport before grant evaluation.
func TestWP8R315CompositeModifiers(t *testing.T) {
	ctx := context.Background()
	scopeRaw := json.RawMessage(`{"scope":{"workspaceId":"ws"}}`)
	grants := []string{hostapi.CapWP8WorkspaceStorageHealth, hostapi.CapWorkspace, hostapi.CapSessionDeleteConfirm}
	gate := NewGrantGate(grants, nil)
	meta := &hostapi.IPCCommandMeta{RequiredCapabilities: []string{hostapi.CapSessionDeleteConfirm}}
	if _, err := PreflightWP8Read(ctx, 5, gate, hostapi.MethodWP8WorkspaceStorageHealth, scopeRaw, meta, hostapi.TransportDaemon); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("missing delete base: %v", err)
	}
	gate.SetGrants(append(grants, hostapi.CapSessionsDelete))
	if _, err := PreflightWP8Read(ctx, 5, gate, hostapi.MethodWP8WorkspaceStorageHealth, scopeRaw, meta, hostapi.TransportDaemon); err != nil {
		t.Fatalf("complete grant: %v", err)
	}
	// An embedded-only capability as a daemon requirement fails typed before grants.
	meta = &hostapi.IPCCommandMeta{RequiredCapabilities: []string{hostapi.CapExecutionStart}}
	if _, err := PreflightWP8Read(ctx, 5, gate, "workspace.storageHealth", scopeRaw, meta, hostapi.TransportDaemon); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("embedded-only over daemon = %v, want NOT_SUPPORTED", err)
	}
	// CapConfigTrustWrite is daemon-only: required over embedded transport fails typed.
	meta = &hostapi.IPCCommandMeta{RequiredCapabilities: []string{hostapi.CapConfigTrustWrite}}
	if _, err := PreflightWP8Read(ctx, 5, gate, "workspace.storageHealth", scopeRaw, meta, hostapi.TransportEmbedded); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatalf("daemon-only over embedded = %v, want NOT_SUPPORTED", err)
	}
}

// TestWP8R311PublicationRevocationBarrier proves a concurrent revoke of the files.read
// grant between handler return and guarded publication refuses the worktrees.inspect answer.
func TestWP8R311PublicationRevocationBarrier(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const method = "worktrees.inspect"
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		t.Fatal("worktrees.inspect not in catalog")
	}
	caps := []string{"worktrees.inspect.v1", "sessions.read.v1", "files.read.v1", hostapi.CapWorkspace}
	gate := NewGrantGate(caps, nil)
	gen, err := gate.Capture(m.Capability)
	if err != nil {
		t.Fatal(err)
	}
	cc := &CallContext{ClientID: "wp8-fixture", Principal: Principal{Name: "wp8-fixture"}, Gate: gate, TransportKind: hostapi.TransportEmbedded, HostAPIMinor: 5, StrictGrantErrors: true}
	env := &callEnv{WorkspaceFacade: f.h.facade, cc: cc}
	sess, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "wp8 r311 barrier"})
	if err != nil {
		t.Fatal(err)
	}
	raw := mustJSON(t, hostapi.WP8WorktreesInspectRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sess.ID}, Kind: "runtime"})
	ctx, err = PreflightWP8Read(ctx, 5, gate, method, raw, nil, hostapi.TransportEmbedded)
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if err := env.admitP3(ctx, m, raw, gen, nil); err != nil {
		t.Fatalf("admit: %v", err)
	}
	response, err := handlers[m.Name](ctx, env, raw)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	out, err := env.encodeChecked(m.Name, response)
	if err != nil || len(out) == 0 {
		t.Fatalf("response encoding: %s: %v", out, err)
	}
	revoked := make(chan struct{})
	go func() {
		gate.SetGrants([]string{"worktrees.inspect.v1", "sessions.read.v1", hostapi.CapWorkspace})
		close(revoked)
	}()
	select {
	case <-revoked:
	case <-ctx.Done():
		t.Fatal("replacing the grant blocked after the read completed")
	}
	written := false
	err = env.deliverGuardedResponse(ctx, gate, m.Capability, gen, env.p3.required, out, nil, env.p3GuardedWrite(ctx, func(json.RawMessage, *hostapi.CommandReceipt) error {
		written = true
		return nil
	}))
	if written || hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("publication after files.read removal: write=%t err=%v", written, err)
	}
}

// TestWP8R304PublicationDrift proves a config change between the checks.sessionDetail
// handler read and guarded publication refuses delivery without writing.
func TestWP8R304PublicationDrift(t *testing.T) {
	f := wp8AdmissionTestFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const method = "checks.sessionDetail"
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		t.Fatal("checks.sessionDetail not in catalog")
	}
	caps := []string{"checks.session.detail.v1", "checks.session.read.v1", "sessions.read.v1", hostapi.CapWorkspace}
	gate := NewGrantGate(caps, nil)
	gen, err := gate.Capture(m.Capability)
	if err != nil {
		t.Fatal(err)
	}
	cc := &CallContext{ClientID: "wp8-fixture", Principal: Principal{Name: "wp8-fixture"}, Gate: gate, TransportKind: hostapi.TransportEmbedded, HostAPIMinor: 5, StrictGrantErrors: true}
	env := &callEnv{WorkspaceFacade: f.h.facade, cc: cc}
	sess, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "wp8 r304 drift"})
	if err != nil {
		t.Fatal(err)
	}
	raw := mustJSON(t, hostapi.WP8ChecksSessionDetailRequest{Scope: hostapi.Scope{WorkspaceID: f.h.WorkspaceID(), SessionID: sess.ID}})
	ctx, err = PreflightWP8Read(ctx, 5, gate, method, raw, nil, hostapi.TransportEmbedded)
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if err := env.admitP3(ctx, m, raw, gen, nil); err != nil {
		t.Fatalf("admit: %v", err)
	}
	response, err := handlers[m.Name](ctx, env, raw)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	out, err := env.encodeChecked(m.Name, response)
	if err != nil || len(out) == 0 {
		t.Fatalf("response encoding: %s: %v", out, err)
	}
	// Drift the configuration between the read and publication.
	cfgPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", config.FileName)
	if err := os.WriteFile(cfgPath, mustJSON(t, map[string]any{
		"trustedWorkspaces": []string{f.h.facade.WorkspacePath()},
		"checks":            map[string]any{"drifted": map[string]any{"kind": "test", "command": "exit 1"}},
	}), 0600); err != nil {
		t.Fatal(err)
	}
	written := false
	err = env.deliverGuardedResponse(ctx, gate, m.Capability, gen, env.p3.required, out, nil, env.p3GuardedWrite(ctx, func(json.RawMessage, *hostapi.CommandReceipt) error {
		written = true
		return nil
	}))
	if written || hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("publication after config drift: write=%t err=%v, want PRECONDITION_FAILED without write", written, err)
	}
}
