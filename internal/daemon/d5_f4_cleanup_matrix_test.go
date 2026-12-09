//go:build !windows

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// Both axes are externally observed, independently, through a real RPC, real filesystem and
// SQLite. Even the success/cache-only fixture owns a bound session: stop must actually run.
func TestD5F4CleanupAttributionMatrix(t *testing.T) {
	for _, op := range []string{"workspace.close", "mcp.config.update"} {
		for _, test := range []struct {
			name                   string
			releaseFail, cacheFail bool
		}{{"success", false, false}, {"cache_only", false, true}, {"release_only", true, false}, {"mixed", true, true}} {
			t.Run(op+"/"+test.name, func(t *testing.T) {
				if test.cacheFail && os.Geteuid() == 0 {
					t.Skip("read-only directory fault requires non-root")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				var empty atomic.Bool
				var starts, stops atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var msg struct {
						ID     json.RawMessage
						Method string
						Params struct {
							Name      string
							Arguments map[string]any
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
						t.Error(err)
						w.WriteHeader(400)
						return
					}
					if len(msg.ID) == 0 {
						w.WriteHeader(http.StatusAccepted)
						return
					}
					var result json.RawMessage
					switch msg.Method {
					case "initialize":
						result = json.RawMessage(`{"protocolVersion":"2024-11-05"}`)
					case "tools/list":
						result = json.RawMessage(`{"tools":[{"name":"fixture_start","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},{"name":"fixture_stop","inputSchema":{"type":"object"}}]}`)
						if empty.Load() {
							result = json.RawMessage(`{"tools":[]}`)
						}
					case "tools/call":
						switch msg.Params.Name {
						case "fixture_start":
							starts.Add(1)
							result = json.RawMessage(`{"structuredContent":{"id":"f4-owned"}}`)
						case "fixture_stop":
							if msg.Params.Arguments["id"] != "f4-owned" {
								t.Errorf("stop targeted wrong session: %v", msg.Params.Arguments)
							}
							stops.Add(1)
							result = json.RawMessage(`{"content":[]}`)
							if test.releaseFail {
								result = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"fixture did not release"}]}`)
							}
						default:
							t.Errorf("unexpected tool %s", msg.Params.Name)
						}
					default:
						t.Errorf("unexpected fixture method %s", msg.Method)
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
				}))
				defer server.Close()
				// This deterministic in-process provider makes no external model requests.
				mock := &cleanupBindingProvider{}
				e := p2oNewEnv(t, func(ctx context.Context, ws string) (*runtime.Engine, error) {
					return runtime.OpenContext(ctx, runtime.Options{Workspace: ws, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return mock, nil }})
				})
				owner, tok := e.register(t, "F4 owner", nil)
				ns := e.handshake(t, tok)
				ws := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
				eng := e.d.Workspaces().Engines()[ws]
				cfg, err := json.Marshal(map[string]mcp.Config{"fixture": {URL: server.URL, Transport: mcp.TransportHTTP, ProtocolMode: mcp.ModeLegacy,
					Session: &mcp.SessionBinding{Argument: "session", StartTool: "fixture_start", SessionIDField: "id", StopTool: "fixture_stop", StopArgument: "id"}}})
				if err != nil {
					t.Fatal(err)
				}
				setup, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate,
					hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: cfg}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "setup"})
				if he != nil {
					t.Fatal(he)
				}
				h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "exercise local fixture lifecycle"})
				if err != nil {
					t.Fatal(err)
				}
				if res, err := eng.RunAgent(ctx, h.ID, runtime.AgentOptions{Policy: "full", MaxSteps: 4}); err != nil || res.Status != "completed" || starts.Load() != 1 {
					t.Fatalf("create session: %+v %v starts=%d", res, err, starts.Load())
				}
				paths, err := filepath.Glob(filepath.Join(eng.StateInfo().Path, "mcp-catalog", "*", "fixture.json"))
				if err != nil || len(paths) != 1 {
					t.Fatalf("expected one real catalog: %v %v", paths, err)
				}
				dir := filepath.Dir(paths[0])
				if test.cacheFail {
					if err := os.Chmod(dir, 0500); err != nil {
						t.Fatal(err)
					}
					defer func() { _ = os.Chmod(dir, 0700) }()
				}
				if op == "workspace.close" {
					empty.Store(true)
					_, err := eng.MCPRefreshTools(ctx, "", "fixture")
					if (err != nil) != test.cacheFail {
						t.Fatalf("initial retirement: %v, cacheFail=%v", err, test.cacheFail)
					}
					out, he := p2flClose(t, e, tok, ns, ws, "effect")
					if he != nil || out.Closed == test.releaseFail || out.Unconfirmed != test.releaseFail {
						t.Fatalf("workspace close %+v %v", out, he)
					}
					for i := 0; i < 2; i++ {
						res, err := eng.Shutdown(ctx, runtime.ShutdownOptions{Confirm: true})
						if (err != nil) != test.releaseFail || (res.State == runtime.ShutdownClosed) == test.releaseFail {
							t.Fatalf("repeated Shutdown: %+v %v", res, err)
						}
						full := eng.Close()
						if (full != nil) != (test.releaseFail || test.cacheFail) {
							t.Fatalf("full teardown error=%v", full)
						}
						if test.cacheFail && !strings.Contains(full.Error(), "catalog persist") {
							t.Fatalf("full teardown omitted cache error: %v", full)
						}
						if test.releaseFail && !strings.Contains(full.Error(), "stop tool reported failure") {
							t.Fatalf("full teardown omitted release error: %v", full)
						}
					}
				} else {
					_, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{
						ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: setup.Digest, Servers: json.RawMessage(`{}`)}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "effect"})
					if he != nil || len(eng.MCPConfigs()) != 0 {
						t.Fatalf("configuration not published: %v", he)
					}
				}
				if starts.Load() != 1 || stops.Load() != 1 {
					t.Fatalf("bound resource: starts=%d stops=%d", starts.Load(), stops.Load())
				}
				_, statErr := os.Stat(paths[0])
				if test.cacheFail && statErr != nil || !test.cacheFail && !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("actual disk result: %v", statErr)
				}
				rec := p2flGlobal(t, e.d, ns, "effect", owner)
				obs := p2flObligations(t, e.d)
				if rec.Phase != session.HostReceiptSettled || rec.Outcome != "succeeded" || rec.ResultJSON == "" || rec.PrincipalID != owner ||
					rec.Namespace != ns || rec.CommandID != "effect" || (rec.Disposition == session.HostDispositionCleanupPending) != test.releaseFail {
					t.Fatalf("wrong SQLite receipt: %+v", rec)
				}
				if test.releaseFail {
					if len(obs) != 1 || obs[0].Namespace != ns || obs[0].CommandID != "effect" || obs[0].StateDir != eng.StateInfo().Path || obs[0].OwnerPID != os.Getpid() {
						t.Fatalf("genuine external obligation not attributed to exact workspace and command: %+v", obs)
					}
				} else if len(obs) != 0 {
					t.Fatalf("unexpected external obligations: %+v", obs)
				}
				records, err := eng.DiagnosticLogs(ctx, runtime.DiagnosticQuery{Level: "error"})
				if err != nil {
					t.Fatal(err)
				}
				gotCacheDiagnostic := false
				for _, log := range records {
					if log.Msg == "mcp.catalog.persistence_failed" && log.Attrs["operation"] == op {
						gotCacheDiagnostic = true
					}
				}
				if gotCacheDiagnostic != test.cacheFail {
					t.Fatalf("cache diagnostic=%v, records=%+v", gotCacheDiagnostic, records)
				}
				if test.cacheFail {
					if err := os.Chmod(dir, 0700); err != nil {
						t.Fatal(err)
					}
					switch {
					case op == "mcp.config.update":
						// Outstanding retirement survives release of the external receipt. Repair the
						// filesystem and let the still-owned Registry perform its terminal retry.
						full := eng.Close()
						if (full != nil) != test.releaseFail {
							t.Fatalf("catalog retry/independent release: %v", full)
						}
					case !test.releaseFail:
						// The terminal Registry may no longer mutate this path. A fresh owner and
						// live discovery repair storage under current authority.
						freshID := e.mustOpen(t, tok, ns, "reopen").Workspace.WorkspaceID
						fresh := e.d.Workspaces().Engines()[freshID]
						if fresh == eng {
							t.Fatal("expected a reconstructed Engine")
						}
						if _, err := fresh.MCPStart(ctx, "", "fixture"); err != nil {
							t.Fatal(err)
						}
					default:
						return // genuine release remains unresolved; do not re-open or retry the old owner.
					}
					if _, err := os.Stat(paths[0]); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("catalog not repaired: %v", err)
					}
				}
			})
		}
	}
}
