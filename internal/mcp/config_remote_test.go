package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
)

func isolatedMCPStore(t *testing.T) *config.FileCredentialStore {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		t.Fatal(err)
	}
	return config.NewFileCredentialStore(path)
}

func TestMCPFileRemoteHeadersResolvePerCall(t *testing.T) {
	for kind, transport := range map[string]Transport{"http": TransportHTTP, "sse": TransportSSE} {
		t.Run(kind, func(t *testing.T) {
			store := isolatedMCPStore(t)
			const first, second = "mcp-test-first-credential", "mcp-test-rotated-credential"
			if err := store.Set("svc.key-1", first); err != nil {
				t.Fatal(err)
			}
			t.Setenv("LCX_MCP_TEST_TENANT", "mcp-test-tenant")
			var rotated atomic.Bool
			var calls atomic.Int32
			remote, _ := remoteMCPFixture(t, transport, func(_ http.ResponseWriter, r *http.Request, msg envelope) any {
				want := first
				if rotated.Load() {
					want = second
				}
				if r.Header.Get("Authorization") != "Bearer "+want || r.Header.Get("X-Scope") != "mcp-test-tenant/"+want {
					t.Error("MCP request did not use the current header credentials")
				}
				if msg.Method == "tools/call" {
					calls.Add(1)
				}
				return remoteMCPDefault(msg)
			})
			ws := t.TempDir()
			path := filepath.Join(filepath.Dir(store.Path()), config.MCPFileName)
			doc := fmt.Sprintf(`{"servers":{
				"remote":{"type":%q,"url":%q,"headers":{"Authorization":"Bearer {secret:svc.key-1}","X-Scope":"{env:LCX_MCP_TEST_TENANT}/{secret:svc.key-1}"}},
				"legacy":{"transport":"streamable-http","url":"unix:///tmp/legacy.sock"},
				"local":{"type":"stdio","command":"local-helper"}
			}}`, kind, remote.URL)
			if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
				t.Fatal(err)
			}
			reg, err := NewLayeredRegistry(ws, path, "")
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			status, err := reg.Start(t.Context(), "remote", ws)
			if err != nil || !status.Running || status.Transport != transport || status.Scope != ScopeGlobal {
				t.Fatal("remote from global mcp.json was not started with its configured transport")
			}
			if err := store.Set("svc.key-1", second); err != nil {
				t.Fatal(err)
			}
			rotated.Store(true)
			result, err := reg.CallTool(t.Context(), ws, "remote", "echo", nil)
			if err != nil || calls.Load() != 1 || len(result.Content) != 1 || result.Content[0].Text != "ok" {
				t.Fatal("tool call after credential rotation failed")
			}
			configs, digest, err := ReadConfigDocument(path)
			if err != nil || configs["local"].transport() != TransportStdio || configs["legacy"].transport() != TransportHTTP || configs["remote"].transport() != transport {
				t.Fatal("mcp.json file aliases and legacy transports did not coexist")
			}
			if _, err := SaveConfigCAS(path, configs, digest); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			listing, err := json.Marshal(reg.Configs())
			if err != nil {
				t.Fatal(err)
			}
			for _, data := range [][]byte{raw, listing} {
				if !bytes.Contains(data, []byte("{secret:svc.key-1}")) || !bytes.Contains(data, []byte("{env:LCX_MCP_TEST_TENANT}")) ||
					bytes.Contains(data, []byte(first)) || bytes.Contains(data, []byte(second)) || bytes.Contains(data, []byte("mcp-test-tenant")) {
					t.Fatal("MCP configuration did not retain only the original credential references")
				}
			}
		})
	}
}

func TestMCPHeaderResolutionIsSinglePassAndFailsClosed(t *testing.T) {
	store := isolatedMCPStore(t)
	t.Setenv("LCX_MCP_TEST_INDIRECT", "{secret:missing}")
	if err := store.Set("indirect", "{env:LCX_MCP_TEST_INDIRECT}"); err != nil {
		t.Fatal(err)
	}
	got, err := resolveHeader("Bearer {env:LCX_MCP_TEST_INDIRECT}/{secret:indirect}")
	if err != nil || got != "Bearer {secret:missing}/{env:LCX_MCP_TEST_INDIRECT}" {
		t.Fatal("credential contents were re-interpreted as references")
	}
	if err := store.Set("unsafe", "test-only-marker\r\nX-Other: injected"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"{secret:}", "{secret:bad name}", "{env:INVALID", "{secret:unsafe}", "test-only-marker {secret:missing}"} {
		got, err := resolveHeader(value)
		if err == nil || got != "" || strings.Contains(err.Error(), "test-only-marker") {
			t.Fatal("missing, malformed or unsafe credential accepted or exposed")
		}
		if strings.Contains(value, "missing") && !errors.Is(err, config.ErrCredentialNotFound) {
			t.Fatal("missing credential is not identifiable")
		}
	}
}

func TestMCPFileRejectsInconsistentTransport(t *testing.T) {
	for _, entry := range []string{
		`{"type":"http","transport":"sse","url":"https://example.com"}`,
		`{"type":"other","command":"helper"}`,
		`{"type":"sse","url":"unix:///private.sock"}`,
		`{"type":"http","url":"https://example.com/{secret:private}"}`,
	} {
		if _, err := ParseConfigDocument(config.MCPFileName, []byte(`{"servers":{"bad":` + entry + `}}`)); err == nil || !strings.Contains(err.Error(), "bad") || strings.Contains(err.Error(), "private") {
			t.Fatal("incorrect or disclosing MCP file diagnostic")
		}
	}
}

func TestMCPClientBindingOwnsRemoteLifetimeAndReplay(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		t.Run(string(transport), func(t *testing.T) {
			var withdrawn atomic.Bool
			var calls atomic.Int32
			cfg, disconnected := remoteMCPFixture(t, transport, func(_ http.ResponseWriter, r *http.Request, msg envelope) any {
				if r.Header.Get("Authorization") != "Bearer client-binding-marker" {
					t.Error("binding did not use its original approved header")
				}
				if msg.Method == "tools/list" && withdrawn.Load() {
					return map[string]any{"tools": []Tool{}}
				}
				if msg.Method == "tools/call" {
					calls.Add(1)
				}
				return remoteMCPDefault(msg)
			})
			cfg.Headers = map[string]string{"Authorization": "Bearer client-binding-marker"}
			ws, state := t.TempDir(), t.TempDir()
			ctx, reg, err := WithClientServers(t.Context(), ws, "session", []Config{cfg})
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			reg.SetStateDir(state)
			cfg.Headers["Authorization"] = "{secret:unapproved}"
			if ClientRegistry(ctx, ws, "session") != reg || ClientRegistry(ctx, ws, "child") != nil || ClientRegistry(ctx, state, "session") != nil {
				t.Fatal("client registry did not honor both binding keys")
			}
			if got := reg.Configs(); len(got) != 1 || len(got[0].Headers) != 0 || got[0].URL != "" {
				t.Fatal("client credentials escaped into configuration listing")
			}
			if _, err := reg.Start(ctx, cfg.ID, ws); err != nil {
				t.Fatal(err)
			}
			tools, err := reg.AgentTools(ws)
			if err != nil || len(tools) != 1 || tools[0].ToolName != "echo" {
				t.Fatal("client registry did not discover its tool")
			}
			req := AgentCallRequest{Workspace: ws, AgentToolName: tools[0].Name, ServerID: cfg.ID, ToolName: "echo", SessionID: "session"}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := reg.CallAgentTool(canceled, req); !errors.Is(err, context.Canceled) {
				t.Fatal("client tool ignored caller cancellation")
			}
			if _, err := reg.CallAgentTool(ctx, req); err != nil {
				t.Fatal(err)
			}
			withdrawn.Store(true)
			req.VerifyCatalogFresh = true
			if _, err := reg.CallAgentTool(ctx, req); !errors.Is(err, ErrAgentToolDenied) || calls.Load() != 1 {
				t.Fatal("a withdrawn catalog tool reached the client server")
			}
			if err := reg.Close(); err != nil {
				t.Fatal(err)
			}
			if transport == TransportSSE {
				select {
				case <-disconnected:
				case <-time.After(2 * time.Second):
					t.Fatal("SSE stream outlived its binding")
				}
			}
			if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
				t.Fatal("client catalog was persisted")
			}
		})
	}
}

func TestMCPClientStdioEnvironmentIsPrivate(t *testing.T) {
	t.Setenv("LCX_MCP_TEST_HOST_ONLY", "test-host-only-marker")
	ws := t.TempDir()
	cfg := Config{ID: "local", ProtocolMode: ModeLegacy, Command: os.Args[0], Args: []string{"-test.run=^TestHelperMCPServer$"},
		Env: map[string]string{"LCX_MCP_HELPER": "1", "LCX_MCP_TEST_CLIENT_TOKEN": "test-client-token-marker"}}
	ctx, reg, err := WithClientServers(t.Context(), ws, "session", []Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	cfg.Env["LCX_MCP_TEST_CLIENT_TOKEN"] = "{env:LCX_MCP_TEST_HOST_ONLY}"
	cfg.Args[0] = "-test.run=^NoSuchHelper$"
	result, err := reg.CallTool(ctx, ws, cfg.ID, "host_environment", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "value=" {
		t.Fatal("client process inherited host credentials or lost its approved setup")
	}
	for _, method := range []string{"environment", "environment_error"} {
		result, err := reg.CallTool(ctx, ws, cfg.ID, method, nil)
		if err == nil || len(result.Content) != 0 || strings.Contains(err.Error(), "marker") {
			t.Fatal("client env value escaped through the result or error")
		}
	}
	if got := reg.Configs(); len(got) != 1 || len(got[0].Env) != 0 || len(got[0].Args) != 0 {
		t.Fatal("client process setup included in listing")
	}
}

func TestMCPClientServersRejectHostReferencesAndUnsafeLiterals(t *testing.T) {
	for _, cfg := range []Config{
		{Command: "local", Env: map[string]string{"KEY": "prefix{env:PRIVATE}"}},
		{Command: "local", Env: map[string]string{"KEY": "{secret:PRIVATE}"}},
		{Command: "local", Env: map[string]string{"KEY": "PRIVATE\x00"}},
		{Command: "local", Args: []string{"{secret:PRIVATE}"}},
		{Command: "local\x00PRIVATE"},
		{Transport: TransportHTTP, URL: "unix:///PRIVATE.sock"},
		{Transport: TransportSSE, URL: "ftp://PRIVATE"},
		{Transport: TransportHTTP, URL: "https://user:PRIVATE@example.com"},
		{Transport: TransportSSE, URL: "https://example.com/{env:PRIVATE}"},
		{Transport: TransportHTTP, URL: "https://example.com", Headers: map[string]string{"Authorization": "Bearer {secret:PRIVATE}"}},
		{Transport: TransportSSE, URL: "https://example.com", Headers: map[string]string{"Authorization": "Bearer {env:PRIVATE}"}},
		{Transport: TransportSSE, URL: "https://example.com", Headers: map[string]string{"X Bad": "PRIVATE"}},
		{Transport: TransportHTTP, URL: "https://example.com", Headers: map[string]string{"X-Auth": "PRIVATE\r\nX-Other: value"}},
		{Transport: TransportHTTP, URL: "https://example.com", Headers: map[string]string{"X-Auth": "PRIVATE", "x-auth": "other"}},
	} {
		cfg.ID, cfg.ProtocolMode = "test", ModeLegacy
		if err := ValidateClientServers([]Config{cfg}); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("unsafe client %s configuration accepted or disclosed", cfg.transport())
		}
	}
}
