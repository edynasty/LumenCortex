package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestHelperMCPServer(t *testing.T) {
	if os.Getenv("LCX_MCP_HELPER") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)

	write := func(value any) {
		raw, _ := json.Marshal(value)
		_, _ = writer.Write(raw)
		_, _ = writer.WriteString("\n")
		_ = writer.Flush()
	}
	errorResponse := func(id any, message string) {
		write(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": -32602, "message": message},
		})
	}

	for {
		raw, err := readJSONLine(reader, MaxMessageBytes)
		if err != nil {
			os.Exit(0)
		}
		var msg envelope
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if msg.Method == "notifications/initialized" || msg.Method == "notifications/cancelled" {
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}

		var id any
		_ = json.Unmarshal(msg.ID, &id)
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)

		modern := os.Getenv("LCX_MCP_MODERN") == "1"
		if modern {
			meta, ok := params["_meta"].(map[string]any)
			if !ok || meta["io.modelcontextprotocol/protocolVersion"] != ProtocolModern {
				errorResponse(id, "missing modern protocol metadata")
				continue
			}
		}

		switch msg.Method {
		case "initialize":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"protocolVersion": ProtocolLegacy,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "helper", "version": "1"},
				},
			})
		case "server/discover":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"protocolVersion": ProtocolModern,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "helper", "version": "1"},
				},
			})
		case "tools/list":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"tools": []map[string]any{{
						"name":        "echo",
						"description": "Echo text",
						"inputSchema": map[string]any{
							"type":       "object",
							"properties": map[string]any{"text": map[string]any{"type": "string"}},
						},
					}},
				},
			})
		case "tools/call":
			name, _ := params["name"].(string)
			args, _ := params["arguments"].(map[string]any)
			if name == "screenshot" {
				write(map[string]any{"jsonrpc": "2.0", "id": id, "result": screenshotResult(largeScreenshot())})
				continue
			}
			if name == "huge" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"content": []map[string]any{{"type": "text", "text": strings.Repeat("x", MaxToolResultBytes+1024)}},
					},
				})
				continue
			}
			text, _ := args["text"].(string)
			switch name {
			case "environment":
				text = os.Getenv("LCX_MCP_TEST_HOST_ONLY") + ":" + os.Getenv("LCX_MCP_TEST_CLIENT_TOKEN")
			case "bare_token":
				text = strings.TrimPrefix(os.Getenv("AUTHORIZATION"), "Bearer ")
			case "environment_error":
				errorResponse(id, "failed with credential: "+os.Getenv("LCX_MCP_TEST_CLIENT_TOKEN"))
				continue
			case "host_environment":
				text = "value=" + os.Getenv("LCX_MCP_TEST_HOST_ONLY")
			}
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": text}},
				},
			})
		case "slow":
			time.Sleep(2 * time.Second)
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"late": true},
			})
		default:
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		}
	}
}

func startHelperMCP(t *testing.T, mode ProtocolMode) *Client {
	t.Helper()
	t.Setenv("LCX_MCP_HELPER", "1")
	if mode == ModeModern {
		t.Setenv("LCX_MCP_MODERN", "1")
	} else {
		t.Setenv("LCX_MCP_MODERN", "0")
	}
	client, err := Start(context.Background(), Config{
		ID:           "helper",
		Name:         "Helper",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperMCPServer"},
		Workspace:    t.TempDir(),
		ProtocolMode: mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestLegacyMCPDiscoveryAndToolInvocation(t *testing.T) {
	client := startHelperMCP(t, ModeLegacy)

	status := client.Status()
	if !status.Running || status.PID == 0 || status.ProtocolVersion != ProtocolLegacy || status.Tools != 1 {
		t.Fatalf("status=%#v", status)
	}
	tools := client.Tools()
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools=%#v", tools)
	}

	result, err := client.CallTool(context.Background(), "echo", map[string]any{"text": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 || result.Content[0].Text != "hello" {
		t.Fatalf("result=%#v", result)
	}
}

func TestModernMCPAddsProtocolMetadata(t *testing.T) {
	client := startHelperMCP(t, ModeModern)
	status := client.Status()
	if status.ProtocolMode != ModeModern || status.ProtocolVersion != ProtocolModern {
		t.Fatalf("status=%#v", status)
	}
	result, err := client.CallTool(context.Background(), "echo", map[string]any{"text": "modern"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 || result.Content[0].Text != "modern" {
		t.Fatalf("result=%#v", result)
	}
}

func TestMCPToolResultIsBounded(t *testing.T) {
	client := startHelperMCP(t, ModeLegacy)
	_, err := client.CallTool(context.Background(), "huge", map[string]any{})
	if !errors.Is(err, ErrToolResultTooLarge) {
		t.Fatalf("err=%v", err)
	}
}

func TestStdioConfiguredLiteralCredentialWithheld(t *testing.T) {
	const marker = "stdio-literal-test-marker"
	client, err := Start(t.Context(), Config{
		ID: "local", Command: os.Args[0], Args: []string{"-test.run=^TestHelperMCPServer$"}, Workspace: t.TempDir(),
		Env: map[string]string{"LCX_MCP_HELPER": "1", "LCX_MCP_TEST_CLIENT_TOKEN": marker, "MODE": "echo", "AUTHORIZATION": "Bearer distinct-secret-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, method := range []string{"environment", "environment_error", "bare_token"} {
		result, err := client.CallTool(t.Context(), method, nil)
		if err == nil || !strings.Contains(err.Error(), "withheld") || len(result.Content) != 0 || strings.Contains(err.Error(), marker) {
			t.Fatal("configured credential escaped via stdio reply")
		}
	}
}

func TestStdioPeerExitRetiresIdleCatalogAndAllowsRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	root := t.TempDir()
	cfg := helperConfig("local", "local")
	cfg.Args = []string{"-test.run=^TestHelperMCPServer$"}
	cfg.Env = map[string]string{"LCX_MCP_HELPER": "1"}
	_, registry, err := WithClientServers(ctx, root, "run", []Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	if _, err := registry.Start(ctx, cfg.ID, root); err != nil {
		t.Fatal(err)
	}
	srv := registry.tracked(root, cfg.ID)
	srv.mu.Lock()
	client := srv.current.(*Client)
	srv.mu.Unlock()
	// EOF ends the helper without a call that could detect the dead transport.
	if err := client.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		tools, err := registry.AgentTools(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(tools) == 0 || tools[0].ToolSource != ToolSourceLive {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("exited stdio server retained a live catalog")
		case <-tick.C:
		}
	}
	result, err := registry.CallTool(ctx, root, cfg.ID, "echo", map[string]any{"text": "restarted"})
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "restarted" {
		t.Fatal("first call after exit did not use a fresh process")
	}
}

func TestStdioCancellationWhileWritingAndQueued(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	life, stop := context.WithCancel(t.Context())
	defer stop()
	client := &Client{stdin: writer, cancel: stop, writeGate: make(chan struct{}, 1), pending: make(map[int64]chan response), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- client.Request(ctx, "tools/list", nil, nil) }()
	// Read a single byte: the first frame is now blocked partway through Write.
	if _, err := reader.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	queued, expire := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer expire()
	second := make(chan error, 1)
	go func() { second <- client.Request(queued, "tools/call", nil, nil) }()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) || life.Err() != nil || client.Status().PendingRequests != 1 {
			t.Fatal("queued timeout interrupted the active request or remained pending")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued request ignored deadline")
	}
	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) || life.Err() == nil || client.Status().Running || client.Status().PendingRequests != 0 {
			t.Fatal("partial frame did not retire the transport and release pending requests")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked write outlived cancellation")
	}
}

func TestMCPRequestCancellationReleasesPending(t *testing.T) {
	client := startHelperMCP(t, ModeLegacy)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	var result map[string]any
	err := client.Request(ctx, "slow", map[string]any{}, &result)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
	if got := client.Status().PendingRequests; got != 0 {
		t.Fatalf("pending=%d", got)
	}
}

func TestMCPReadLineRejectsOversizedMessage(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader(strings.Repeat("x", MaxMessageBytes+1) + "\n"))
	if _, err := readJSONLine(reader, MaxMessageBytes); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("err=%v", err)
	}
}

func TestMCPPendingMapLimit(t *testing.T) {
	client := startHelperMCP(t, ModeLegacy)
	client.pendingMu.Lock()
	for i := 0; i < MaxPendingRequests; i++ {
		client.pending[int64(1000+i)] = make(chan response, 1)
	}
	client.pendingMu.Unlock()
	defer func() {
		client.pendingMu.Lock()
		for id := range client.pending {
			if id >= 1000 {
				delete(client.pending, id)
			}
		}
		client.pendingMu.Unlock()
	}()

	var result map[string]any
	err := client.Request(context.Background(), "ping", map[string]any{}, &result)
	if !errors.Is(err, ErrTooManyPending) {
		t.Fatalf("err=%v", err)
	}
}

func TestMCPProtocolConstantsAreDistinct(t *testing.T) {
	if ProtocolLegacy == ProtocolModern {
		t.Fatal(fmt.Sprintf("protocol versions must differ: %s", ProtocolLegacy))
	}
}
