//go:build !windows

package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// Both paths use a real Engine, daemon IPC, and durable receipt store. The HTTP
// fixture has no bound sessions or external resources; only cache retirement fails.
func TestSolD5CatalogIOFailureIsNotDurableResourceCleanup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires writable and non-writable directories under a non-root UID")
	}
	for _, method := range []string{"workspace_close", "mcp_config_update"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			var empty atomic.Bool
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID     json.RawMessage
					Method string
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if len(req.ID) == 0 {
					w.WriteHeader(http.StatusAccepted)
					return
				}
				var result json.RawMessage
				switch req.Method {
				case "initialize":
					result = json.RawMessage(`{"protocolVersion":"2024-11-05"}`)
				case "tools/list":
					result = json.RawMessage(`{"tools":[{"name":"advisory","inputSchema":{"type":"object"}}]}`)
					if empty.Load() {
						result = json.RawMessage(`{"tools":[]}`)
					}
				default:
					t.Errorf("unexpected fixture RPC %q", req.Method)
					w.WriteHeader(http.StatusNotImplemented)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer peer.Close()
			e := p2flEnv(t)
			principal, token := e.register(t, "owner", nil)
			ns := e.handshake(t, token)
			wsID := e.mustOpen(t, token, ns, "open").Workspace.WorkspaceID
			eng := e.d.Workspaces().Engines()[wsID]
			payload, err := json.Marshal(map[string]mcp.Config{"fixture": {
				URL: peer.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
			}})
			if err != nil {
				t.Fatal(err)
			}
			setup, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, token, hostapi.MethodMCPConfigUpdate,
				hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: payload},
				&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup"})
			if he != nil {
				t.Fatal(he)
			}
			if _, err := eng.MCPStart(ctx, "", "fixture"); err != nil {
				t.Fatal(err)
			}
			paths, err := filepath.Glob(filepath.Join(eng.StateInfo().Path, "mcp-catalog", "*", "fixture.json"))
			if err != nil || len(paths) != 1 {
				t.Fatalf("fixture catalog was not persisted: paths=%v err=%v", paths, err)
			}
			if method == "workspace_close" {
				if err := eng.MCPStop(ctx, "", "fixture"); err != nil {
					t.Fatal(err)
				}
				empty.Store(true)
			}
			catalogDir := filepath.Dir(paths[0])
			if err := os.Chmod(catalogDir, 0o500); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(catalogDir, 0o700) }()
			switch method {
			case "workspace_close":
				status, err := eng.MCPStart(ctx, "", "fixture")
				if err != nil || !strings.Contains(status.LastError, "catalog persist") {
					t.Fatalf("expected successful transport start with a catalog I/O diagnostic, got %q, %v", status.LastError, err)
				}
				out, he := p2flClose(t, e, token, ns, wsID, "effect")
				if he != nil {
					t.Fatal(he)
				}
				shutdown, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true})
				t.Logf("workspace closed=%t unconfirmed=%t; engine shutdown=%s err=%v", out.Closed, out.Unconfirmed, shutdown.State, err)
				if !out.Closed || out.Unconfirmed {
					t.Error("advisory catalog I/O was reported as unconfirmed resource teardown")
				}
			case "mcp_config_update":
				_, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, token, hostapi.MethodMCPConfigUpdate,
					hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: setup.Digest, Servers: json.RawMessage(`{}`)},
					&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "effect"})
				if he != nil {
					t.Fatal(he)
				}
				if len(eng.MCPConfigs()) != 0 {
					t.Fatal("config removal did not publish")
				}
			}
			receipt := p2flGlobal(t, e.d, ns, "effect", principal)
			obligations := p2flObligations(t, e.d)
			if _, err := os.Stat(paths[0]); err != nil {
				t.Fatalf("expected old advisory file to survive failed catalog I/O: %v", err)
			}
			t.Logf("durable receipt phase=%s outcome=%s disposition=%s obligations=%d", receipt.Phase, receipt.Outcome, receipt.Disposition, len(obligations))
			if receipt.Phase != session.HostReceiptSettled || receipt.Disposition == session.HostDispositionCleanupPending || len(obligations) != 0 {
				t.Error("completed advisory catalog I/O failure was stored as a durable resource cleanup obligation")
			}
		})
	}
}
