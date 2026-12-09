//go:build !windows

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/mcp"
)

// Real HTTP discovery and filesystem/Engine lifecycle. No mocked diagnostics or
// provider calls. The producer's finish channel is a scheduling barrier, not a timer.
func f4rCatalogFixture(t *testing.T, ids ...string) (*Engine, map[string]mcp.Config, map[string]string, *atomic.Bool) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged uid for real filesystem failure")
	}
	var empty atomic.Bool
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]string{"protocolVersion": "2024-11-05"}
		case "tools/list":
			list := []map[string]any{{"name": "advisory", "inputSchema": map[string]string{"type": "object"}}}
			if empty.Load() {
				list = list[:0]
			}
			result = map[string]any{"tools": list}
		default:
			t.Errorf("unexpected method: %s", msg.Method)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	t.Cleanup(peer.Close)
	cfg := map[string]mcp.Config{}
	files := map[string]string{}
	serverDefs := map[string]any{}
	for _, id := range ids {
		cfg[id] = mcp.Config{ID: id, URL: peer.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy}
		serverDefs[id] = cfg[id]
	}
	useGlobalMCP(t, serverDefs)
	e := openTestEngine(t)
	for _, id := range ids {
		if _, err := e.MCPStart(context.Background(), "", id); err != nil {
			t.Fatal(err)
		}
		paths, err := filepath.Glob(filepath.Join(e.StateInfo().Path, "mcp-catalog", "*", id+".json"))
		if err != nil || len(paths) != 1 {
			t.Fatalf("fixture %s cache: %v %v", id, paths, err)
		}
		files[id] = paths[0]
	}
	return e, cfg, files, &empty
}
func f4rPerm(t *testing.T, dir string, perm os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, perm); err != nil {
		t.Fatal(err)
	}
}
func f4rDiagnosticRows(t *testing.T, e *Engine) []DiagnosticRecord {
	t.Helper()
	rows, err := e.DiagnosticLogs(context.Background(), DiagnosticQuery{Level: "error"})
	if err != nil {
		t.Fatal(err)
	}
	var got []DiagnosticRecord
	for _, row := range rows {
		if row.Msg == "mcp.catalog.persistence_failed" && row.Attrs["operation"] == "mcp.config.update" {
			got = append(got, row)
		}
	}
	return got
}

func TestD5F4R1PublicationLifecycle(t *testing.T) {
	for _, order := range []string{"shutdown-before-finish", "finish-before-shutdown", "two-failures-and-unrelated-success"} {
		t.Run(order, func(t *testing.T) {
			e, cfg, files, _ := f4rCatalogFixture(t, "first", "second")
			dir := filepath.Dir(files["first"])
			f4rPerm(t, dir, 0500)
			defer f4rPerm(t, dir, 0700)
			first, err := e.PrepareMCPReloadRelease(mcp.ScopeGlobal, map[string]mcp.Config{"second": cfg["second"]})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(files["first"]); err != nil {
				t.Fatal("retirement failure prerequisite", err)
			}
			var second func() error
			if order == "two-failures-and-unrelated-success" {
				second, err = e.PrepareMCPReloadRelease(mcp.ScopeGlobal, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(files["second"]); err != nil {
					t.Fatal("second retirement prerequisite", err)
				}
				third, err := e.PrepareMCPReloadRelease(mcp.ScopeGlobal, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err = third(); err != nil {
					t.Fatal(err)
				}
				if got := len(f4rDiagnosticRows(t, e)); got != 2 {
					t.Errorf("a later successful finish must have joined both earlier publications: got %d want 2", got)
				}
				for _, path := range files {
					if _, err := os.Stat(path); err != nil {
						t.Fatalf("unrelated finish lost pending evidence: %v", err)
					}
				}
			}
			permit, ready, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			go func() {
				close(ready)
				<-permit
				err := first()
				if second != nil {
					err = errors.Join(err, second())
				}
				done <- err
			}()
			<-ready
			f4rPerm(t, dir, 0700)
			closeAndCheck := func() {
				t.Helper()
				if err := e.Close(); err != nil {
					t.Fatalf("clean terminal retry: %v", err)
				}
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if order == "shutdown-before-finish" {
				closeAndCheck()
			}
			close(permit)
			if err := <-done; err != nil {
				t.Fatalf("cache error misattributed to release: %v", err)
			}
			if order != "shutdown-before-finish" {
				if err := first(); err != nil {
					t.Fatal(err)
				}
				closeAndCheck()
			}
			if err := first(); err != nil {
				t.Fatal(err)
			}
			if second != nil {
				if err := second(); err != nil {
					t.Fatal(err)
				}
			}
			rows := f4rDiagnosticRows(t, e)
			want := 1
			if second != nil {
				want = 2
			}
			if len(rows) != want {
				t.Fatalf("config diagnostic count=%d want=%d (no duplicates or loss): %+v", len(rows), want, rows)
			}
			seen := map[string]bool{}
			for _, row := range rows {
				id, _ := row.Attrs["failure_id"].(string)
				if id == "" || seen[id] {
					t.Errorf("missing or reused per-operation identity: %v", row.Attrs)
				}
				seen[id] = true
			}
			for id, path := range files {
				if id == "second" && second == nil {
					continue
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("terminal retry did not settle %s: %v", id, err)
				}
			}
		})
	}
}

// Hold the actual observer inside the claimant. Do not release it until the Registry
// has fenced new work in real Engine shutdown. No sleeps or timing oracle.
func TestD5F4R1ShutdownJoinsStartedPublication(t *testing.T) {
	e, _, files, _ := f4rCatalogFixture(t, "one")
	dir := filepath.Dir(files["one"])
	f4rPerm(t, dir, 0500)
	defer f4rPerm(t, dir, 0700)
	entered, allow := make(chan struct{}), make(chan struct{})
	result := make(chan mcp.CleanupResult, 1)
	doneAllow := sync.OnceFunc(func() { close(allow) })
	defer doneAllow()
	finish, err := e.mcpRegistry.PrepareReloadScopeObserved(mcp.ScopeGlobal, nil, func(err error) {
		close(entered)
		<-allow
		e.reportCatalogCleanup("mcp.config.update", err)
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { result <- finish() }()
	<-entered
	f4rPerm(t, dir, 0700)
	e.runsMu.Lock()
	shutdown := e.beginShutdownLocked()
	e.runsMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		// This unconfigured ID never opens a transport. After the close fence the
		// error changes from missing config to ErrRegistryClosed.
		_, err := e.mcpRegistry.Start(ctx, "not-configured", "")
		if errors.Is(err, mcp.ErrRegistryClosed) {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("shutdown failed to reach Registry fence: %v", err)
		}
		goruntime.Gosched()
	}
	select {
	case <-shutdown:
		t.Fatal("shutdown completed before its registered publication")
	default:
	}
	doneAllow()
	got := <-result
	if got.CatalogErr == nil || got.ReleaseErr != nil {
		t.Fatalf("wrong split: %+v", got)
	}
	<-shutdown
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if got := len(f4rDiagnosticRows(t, e)); got != 1 {
		t.Fatalf("persisted publications = %d want 1", got)
	}
}

// Fresh discovery is a real, conditional recovery path for the same service. Do
// not infer orphan retirement from it. No stale tool is called or granted here.
func TestD5F4R2ExplicitSameServiceRecovery(t *testing.T) {
	old, _, files, empty := f4rCatalogFixture(t, "same")
	path, state := files["same"], old.StateInfo().Path
	dir := filepath.Dir(path)
	empty.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := old.MCPStop(ctx, "", "same"); err != nil {
		t.Fatal(err)
	}
	f4rPerm(t, dir, 0500)
	defer f4rPerm(t, dir, 0700)
	open := func() *Engine {
		e, err := Open(Options{Workspace: old.workspace, RepoDir: state})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
		return e
	}
	failed := func(e *Engine) {
		s, err := e.MCPStart(ctx, "", "same")
		if err != nil || !strings.Contains(s.LastError, "catalog persist") {
			t.Fatalf("successful discovery must report cache failure: %+v %v", s, err)
		}
		if err := e.Close(); err == nil || !strings.Contains(err.Error(), "catalog persist") {
			t.Fatalf("terminal failure: %v", err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	failed(old)
	failed(open()) // New owner, but the medium is still not writable.
	f4rPerm(t, dir, 0700)
	fresh := open()
	s, err := fresh.MCPStart(ctx, "", "same") // the explicit fresh discovery, not Open
	if err != nil || s.LastError != "" {
		t.Fatalf("rediscovery: %+v %v", s, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fresh empty list did not retire the old cache: %v", err)
	}
	// Closed-owner operations remain refused; fresh owner's valid result stays untouched.
	if _, err := old.MCPStart(ctx, "", "same"); !errors.Is(err, mcp.ErrRegistryClosed) {
		t.Fatalf("closed owner start: %v", err)
	}
	if _, err := old.PrepareMCPReloadRelease(mcp.ScopeGlobal, nil); !errors.Is(err, mcp.ErrRegistryClosed) {
		t.Fatalf("closed owner prepare: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old owner changed fresh result: %v", err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	if err := open().Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("subsequent open recreated file: %v", err)
	}
}

// This is a characterization, not a recovery PASS. It captures the current lack
// of a retry guarantee for a removed service on a fresh process/Engine.
func TestD5F4R2RemovedServiceReconstructionEvidence(t *testing.T) {
	const mark = "LC_F4R_REOPEN_WORKSPACE"
	if ws := os.Getenv(mark); ws != "" {
		e, err := Open(Options{Workspace: ws, RepoDir: os.Getenv("LC_F4R_REOPEN_STATE")})
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		if got := e.MCPConfigs(); len(got) != 1 || got[0].ID != "other" {
			t.Fatalf("child did not open the committed replacement config: %+v", got)
		}
		for _, c := range e.MCPConfigs() {
			if c.ID == "retired" {
				t.Fatal("retired id unexpectedly configured")
			}
		}
		tools, err := e.MCPTools(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if tool.ServerID == "retired" {
				t.Fatal("unconfigured id visible")
			}
		}
		path := os.Getenv("LC_F4R_REOPEN_FILE")
		_, err = os.Stat(path)
		t.Logf("R2 fresh process/open removed_service_visible=false orphan_exists=%t", err == nil)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	e, _, files, _ := f4rCatalogFixture(t, "retired")
	path := files["retired"]
	dir := filepath.Dir(path)
	f4rPerm(t, dir, 0500)
	defer f4rPerm(t, dir, 0700)
	// Simulate the coordinator's real, already-committed replacement image, with
	// a DIFFERENT server. No rediscovery of the retired service is available.
	live := map[string]mcp.Config{"other": {ID: "other", URL: "http://127.0.0.1:1", Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy}}
	configFile := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex", "mcp.json")
	_, digest, err := mcp.ReadConfigDocument(configFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mcp.SaveConfigCAS(configFile, live, digest); err != nil {
		t.Fatal(err)
	}
	finish, err := e.PrepareMCPReloadRelease(mcp.ScopeGlobal, live)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err == nil || !strings.Contains(err.Error(), "catalog persist") {
		t.Fatalf("terminal failure not evidenced: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	f4rPerm(t, dir, 0700)
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestD5F4R2RemovedServiceReconstructionEvidence$", "-test.v")
		c.Env = append(os.Environ(), mark+"="+e.workspace, "LC_F4R_REOPEN_STATE="+e.StateInfo().Path, "LC_F4R_REOPEN_FILE="+path)
		out, err := c.CombinedOutput()
		cancel()
		t.Logf("new process %d: %s", i+1, out)
		if err != nil {
			t.Fatal(err)
		}
	}
}
