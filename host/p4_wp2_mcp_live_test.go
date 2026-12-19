package host

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/runtime"
)

type p4LiveEndpoint struct {
	starts, lists atomic.Int32
}

func (s *p4LiveEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.NewDecoder(r.Body).Decode(&msg) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var result any
	switch msg.Method {
	case "initialize":
		s.starts.Add(1)
		result = map[string]any{"protocolVersion": mcp.ProtocolLegacy}
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/list":
		n := s.lists.Add(1)
		result = map[string]any{"tools": []mcp.Tool{
			{Name: fmt.Sprintf("version_%d", n), Description: "private-description", Annotations: map[string]any{"readOnlyHint": true}},
			{Name: "excluded"},
			{Name: "/private/tool"},
		}}
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
}

func newP4LiveEndpoint(t *testing.T, trusted bool) (*p4Fixture, *p4LiveEndpoint) {
	t.Helper()
	endpoint := &p4LiveEndpoint{}
	srv := httptest.NewServer(endpoint)
	t.Cleanup(srv.Close)
	f := newP4FixtureOptions(t, trusted, func(opts *runtime.Options) {
		dir := filepath.Join(opts.Workspace, ".lumencortex")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		cfg := mcp.Config{
			Transport: mcp.TransportHTTP, URL: srv.URL + "/private-endpoint",
			Include: []string{"version_1", "version_2", "version_3", "version_4", "/private/tool"},
			Tools:   map[string]mcp.ToolConfig{"version_2": {Permission: mcp.PermissionExec}},
		}
		write := func(dir, id string) {
			raw := p4MustJSON(t, mcp.ConfigFile{Servers: map[string]mcp.Config{id: cfg}})
			if err := os.WriteFile(filepath.Join(dir, "mcp.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		write(dir, "demo")
		if !trusted {
			write(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex"), "personal")
		}
	})
	return f, endpoint
}

func p4LiveCall[T any](f *p4Fixture, cmd, method string, req any) T {
	f.t.Helper()
	raw, err := f.facade.Call(context.Background(), f.cc(cmd), method, p4MustJSON(f.t, req))
	if err != nil {
		f.t.Fatalf("%s: %v", method, err)
	}
	for _, forbidden := range []string{f.ws, "private-description", "private-endpoint", "/private/tool", `"tools":null`, `"servers":null`} {
		if bytes.Contains(raw, []byte(forbidden)) {
			f.t.Fatalf("%s: unsafe projection or null collection", method)
		}
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

func p4LiveRefusal(f *p4Fixture, cmd, method string, req any, want hostapi.Code) {
	f.t.Helper()
	raw, err := f.facade.Call(context.Background(), f.cc(cmd), method, p4MustJSON(f.t, req))
	if hostapi.CodeOf(err) != want || len(raw) != 0 {
		f.t.Fatalf("%s: got %v, %d bytes; want %s and no result", method, err, len(raw), want)
	}
}

func p4LiveStatus(f *p4Fixture, scope hostapi.Scope) hostapi.MCPLiveStatusView {
	f.t.Helper()
	view := p4LiveCall[hostapi.MCPLiveStatusesView](f, "", hostapi.MethodMCPLiveStatuses,
		hostapi.MCPLiveStatusesRequest{Scope: scope, AttachmentID: f.attachment})
	for _, server := range view.Servers {
		if server.ServerID == "demo" {
			return server
		}
	}
	f.t.Fatal("configured MCP server missing")
	return hostapi.MCPLiveStatusView{}
}

// A connection held across the reads sees any commits by the Engine, even
// when the query would have written the same values back to SQLite.
func p4LiveReadWitness(f *p4Fixture) func() {
	f.t.Helper()
	dir := f.engine.StateInfo().Path
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(dir, "lumencortex.db")+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		f.t.Fatal(err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		db.Close()
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		conn.Close()
		db.Close()
	})
	witness := func() (int64, map[string]time.Time) {
		var version int64
		if err := conn.QueryRowContext(context.Background(), "PRAGMA data_version").Scan(&version); err != nil {
			f.t.Fatal(err)
		}
		times := map[string]time.Time{}
		err := filepath.WalkDir(filepath.Join(dir, "mcp-catalog"), func(path string, d fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			stat, err := d.Info()
			if err == nil {
				times[path] = stat.ModTime()
			}
			return err
		})
		if err != nil {
			f.t.Fatal(err)
		}
		return version, times
	}
	version, files := witness()
	return func() {
		if got, after := witness(); got != version || !reflect.DeepEqual(files, after) {
			f.t.Fatalf("MCP listings wrote state: data_version %d -> %d, catalog changed=%t", version, got, !reflect.DeepEqual(files, after))
		}
	}
}

func TestP4WP2MCPConfigAndLiveReadOnlyLiveSnapshots(t *testing.T) {
	f, endpoint := newP4LiveEndpoint(t, true)
	scope := f.scope()
	path := filepath.Join(f.ws, ".lumencortex", "mcp.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tools := func(id string) []hostapi.MCPLiveToolView {
		return p4LiveCall[hostapi.MCPLiveToolsView](f, "", hostapi.MethodMCPLiveTools,
			hostapi.MCPLiveToolsRequest{Scope: scope, AttachmentID: f.attachment, ServerID: id}).Tools
	}
	verify := p4LiveReadWitness(f)
	cold := p4LiveStatus(f, scope)
	if cold.Scope != mcp.ScopeProject || !cold.Enabled || cold.Running || cold.InstanceGeneration != "0" ||
		cold.CatalogGeneration != "0" || cold.Tools != 0 || len(tools("")) != 0 || len(tools("demo")) != 0 {
		t.Fatalf("cold observer inferred a running server: %+v", cold)
	}
	verify()
	refresh := hostapi.MCPLiveRefreshToolsRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo"}
	p4LiveRefusal(f, "cold-refresh", hostapi.MethodMCPLiveRefreshTools, refresh, hostapi.CodePreconditionFailed)
	if endpoint.starts.Load() != 0 || endpoint.lists.Load() != 0 {
		t.Fatal("a read or cold refresh contacted the MCP server")
	}
	start := hostapi.MCPLiveStartRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo"}
	live := p4LiveCall[hostapi.MCPLiveStatusView](f, "start", hostapi.MethodMCPLiveStart, start)
	if !live.Running || live.Scope != mcp.ScopeProject || !hostapi.ValidP4Pos(live.InstanceGeneration) ||
		!hostapi.ValidP4Pos(live.CatalogGeneration) || live.Tools != 1 {
		t.Fatalf("live status: %+v", live)
	}
	verify = p4LiveReadWitness(f)
	first := tools("demo")
	if got := p4LiveStatus(f, scope); got != live || len(first) != 1 || first[0].Name != "version_1" ||
		!first[0].ReadOnly || !first[0].Available || first[0].Scope != live.Scope ||
		first[0].InstanceGeneration != live.InstanceGeneration || first[0].CatalogGeneration != live.CatalogGeneration ||
		!reflect.DeepEqual(first, tools("")) {
		t.Fatalf("inconsistent status/tools: %+v %+v", got, first)
	}
	verify()
	if endpoint.starts.Load() != 1 || endpoint.lists.Load() != 1 {
		t.Fatal("live observation started or refreshed the server")
	}
	refresh.ExpectedInstanceGeneration = live.InstanceGeneration
	next := p4LiveCall[hostapi.MCPLiveRefreshResult](f, "refresh", hostapi.MethodMCPLiveRefreshTools, refresh)
	replayed := p4LiveCall[hostapi.MCPLiveRefreshResult](f, "refresh", hostapi.MethodMCPLiveRefreshTools, refresh)
	if !reflect.DeepEqual(next, replayed) || next.Status != p4LiveStatus(f, scope) ||
		next.Status.InstanceGeneration != live.InstanceGeneration || next.Status.CatalogGeneration == live.CatalogGeneration ||
		len(next.Tools) != 1 || next.Tools[0].Name != "version_2" || next.Tools[0].ReadOnly ||
		next.Tools[0].CatalogGeneration != next.Status.CatalogGeneration || !reflect.DeepEqual(tools("demo"), next.Tools) ||
		endpoint.starts.Load() != 1 || endpoint.lists.Load() != 2 {
		t.Fatalf("expected exactly one refresh of the current generation: %+v", next)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("live commands rewrote desired configuration")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, config) {
		t.Fatal("desired MCP configuration changed")
	}
}

func TestP4WP2MCPConfigAndLiveExplicitLiveLifecycle(t *testing.T) {
	f, endpoint := newP4LiveEndpoint(t, true)
	scope := f.scope()
	start := func(cmd string) hostapi.MCPLiveStatusView {
		return p4LiveCall[hostapi.MCPLiveStatusView](f, cmd, hostapi.MethodMCPLiveStart,
			hostapi.MCPLiveStartRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo"})
	}
	first := start("first")
	if second := start("share"); first != second || !first.Running || endpoint.starts.Load() != 1 {
		t.Fatalf("start did not share one generation: %+v %+v", first, second)
	}
	close(f.releaseCh)
	p4LiveRefusal(f, "", hostapi.MethodMCPLiveStatuses,
		hostapi.MCPLiveStatusesRequest{Scope: scope, AttachmentID: f.attachment}, hostapi.CodeNotFound)
	f.releaseCh, f.attachment = make(chan struct{}), "reattached"
	if got := p4LiveStatus(f, scope); got != first || endpoint.starts.Load() != 1 || endpoint.lists.Load() != 1 {
		t.Fatalf("view release changed the managed server: %+v", got)
	}
	stop := hostapi.MCPLiveStopRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo", ExpectedInstanceGeneration: first.InstanceGeneration}
	result := p4LiveCall[hostapi.MCPLiveStopResult](f, "stop", hostapi.MethodMCPLiveStop, stop)
	if !result.Stopped || result.ServerID != "demo" || result.InstanceGeneration != first.InstanceGeneration || p4LiveStatus(f, scope).Running {
		t.Fatalf("wrong stop result: %+v", result)
	}
	if statuses, err := f.engine.MCPStatuses(context.Background(), ""); err != nil || len(statuses) != 0 {
		t.Fatal("registry still reports a live client after stop")
	}
	cached := p4LiveCall[hostapi.MCPLiveToolsView](f, "", hostapi.MethodMCPLiveTools,
		hostapi.MCPLiveToolsRequest{Scope: scope, AttachmentID: f.attachment})
	if len(cached.Tools) != 1 || cached.Tools[0].Available || cached.Tools[0].Name != "version_1" {
		t.Fatalf("stopped catalog lost or claimed live: %+v", cached)
	}
	restarted := start("restart")
	if !restarted.Running || restarted.InstanceGeneration == first.InstanceGeneration {
		t.Fatalf("restart reused generation: %+v", restarted)
	}
	if got := p4LiveCall[hostapi.MCPLiveStopResult](f, "stop", hostapi.MethodMCPLiveStop, stop); got != result {
		t.Fatal("stop replay did not return original receipt")
	}
	p4LiveRefusal(f, "stale-stop", hostapi.MethodMCPLiveStop, stop, hostapi.CodeStaleEpoch)
	p4LiveRefusal(f, "stale-refresh", hostapi.MethodMCPLiveRefreshTools, hostapi.MCPLiveRefreshToolsRequest{
		Scope: scope, AttachmentID: f.attachment, ServerID: "demo", ExpectedInstanceGeneration: first.InstanceGeneration,
	}, hostapi.CodeStaleEpoch)
	if got := p4LiveStatus(f, scope); got != restarted || endpoint.starts.Load() != 2 || endpoint.lists.Load() != 2 {
		t.Fatalf("stale command affected replacement: %+v", got)
	}
}

func TestP4WP2MCPConfigAndLiveProjectLiveTrust(t *testing.T) {
	f, endpoint := newP4LiveEndpoint(t, false)
	if v := p4LiveStatus(f, f.scope()); !v.BlockedByTrust || v.Running || v.Scope != mcp.ScopeProject {
		t.Fatalf("project trust status: %+v", v)
	}
	req := hostapi.MCPLiveStartRequest{Scope: f.scope(), AttachmentID: f.attachment, ServerID: "demo"}
	p4LiveRefusal(f, "deny-project", hostapi.MethodMCPLiveStart, req, hostapi.CodeWorkspaceUntrusted)
	if endpoint.starts.Load() != 0 || endpoint.lists.Load() != 0 {
		t.Fatal("project server contacted before trust")
	}
	req.ServerID = "personal"
	global := p4LiveCall[hostapi.MCPLiveStatusView](f, "allow-global", hostapi.MethodMCPLiveStart, req)
	if !global.Running || global.Scope != mcp.ScopeGlobal || global.BlockedByTrust || endpoint.starts.Load() != 1 {
		t.Fatalf("trusted global configuration incorrectly blocked: %+v", global)
	}
	got := p4LiveCall[hostapi.MCPLiveToolsView](f, "", hostapi.MethodMCPLiveTools,
		hostapi.MCPLiveToolsRequest{Scope: f.scope(), AttachmentID: f.attachment, ServerID: "demo"})
	if len(got.Tools) != 0 || endpoint.lists.Load() != 1 {
		t.Fatal("filtered project listing exposed another server or refreshed it")
	}
}

func TestP4WP2MCPConfigAndLiveSessionLiveCheckout(t *testing.T) {
	f, endpoint := newP4LiveEndpoint(t, true)
	ctx := context.Background()
	// An empty fixture HEAD is enough for a real Engine-managed worktree.
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = f.ws
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("fixture git %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	tree := git("mktree")
	head := git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit-tree", tree, "-m", "base")
	git("update-ref", "HEAD", head)
	handle, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "MCP live checkout"})
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.engine.AttachWorktree(ctx, handle.ID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = handle.ID
	live := p4LiveCall[hostapi.MCPLiveStatusView](f, "checkout-start", hostapi.MethodMCPLiveStart,
		hostapi.MCPLiveStartRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo"})
	actual, err := f.engine.MCPStatuses(ctx, handle.ID)
	if err != nil || len(actual) != 1 || actual[0].Workspace != checkout.Path || actual[0].Workspace == f.ws ||
		!live.Running || live != p4LiveStatus(f, scope) || p4LiveStatus(f, f.scope()).Running {
		t.Fatal("MCP did not bind the actual session checkout")
	}
	stop := hostapi.MCPLiveStopRequest{Scope: f.scope(), AttachmentID: f.attachment, ServerID: "demo", ExpectedInstanceGeneration: live.InstanceGeneration}
	p4LiveRefusal(f, "wrong-checkout", hostapi.MethodMCPLiveStop, stop, hostapi.CodeNotFound)
	v := p4LiveCall[hostapi.MCPLiveRefreshResult](f, "checkout-refresh", hostapi.MethodMCPLiveRefreshTools,
		hostapi.MCPLiveRefreshToolsRequest{Scope: scope, AttachmentID: f.attachment, ServerID: "demo"})
	if v.Status.InstanceGeneration != live.InstanceGeneration || endpoint.lists.Load() != 2 ||
		len(v.Tools) != 1 || v.Tools[0].Name != "version_2" {
		t.Fatal("session refresh crossed checkout or generation")
	}
	stop.Scope, stop.ExpectedInstanceGeneration = scope, ""
	if result := p4LiveCall[hostapi.MCPLiveStopResult](f, "checkout-stop", hostapi.MethodMCPLiveStop, stop); !result.Stopped || result.InstanceGeneration != live.InstanceGeneration {
		t.Fatalf("unguarded explicit stop missed session client: %+v", result)
	}
}
