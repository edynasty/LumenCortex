package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoteMCPLiteralURLReflection(t *testing.T) {
	const raw = "url%2Bprivate%26value+marker"
	decoded, _ := url.QueryUnescape(raw)
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		t.Run(string(transport), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			cfg, _ := remoteMCPFixture(t, transport, func(_ http.ResponseWriter, _ *http.Request, msg envelope) any {
				if msg.Method != "tools/call" {
					return remoteMCPDefault(msg)
				}
				var params struct{ Name string }
				if err := json.Unmarshal(msg.Params, &params); err != nil {
					t.Error(err)
				}
				if params.Name == "error" {
					return &rpcError{Code: -32000, Message: "bad key: " + decoded}
				}
				return CallToolResult{Content: []ToolContent{{Type: "text", Text: "wire value: " + raw}}}
			})
			cfg.Headers = nil
			cfg.URL += "?key=first-value&key=" + raw
			root := t.TempDir()
			ctx, registry, err := WithClientServers(ctx, root, "binding", []Config{cfg})
			if err != nil {
				t.Fatal(err)
			}
			defer registry.Close()
			for _, name := range []string{"error", "result"} {
				result, err := registry.CallTool(ctx, root, cfg.ID, name, nil)
				if err == nil || !strings.Contains(err.Error(), "response withheld") || len(result.Content) != 0 {
					t.Fatalf("did not withhold reflected %s", name)
				}
				statuses, statusErr := registry.Statuses(root)
				if statusErr != nil || len(statuses) != 1 || statuses[0].URL != "" {
					t.Fatal("client-owned endpoint visible or client lost after reflection")
				}
				text := fmt.Sprint(result, err, statuses)
				if strings.Contains(text, raw) || strings.Contains(text, decoded) {
					t.Fatal("client endpoint credential escaped in a diagnostic")
				}
			}
		})
	}
}

func TestRemoteMCPURLDiagnosticsExcludeLiteralQuery(t *testing.T) {
	_, server := startHTTPTestServer(t, false)
	const marker = "literal-query-marker"
	cfg := Config{ID: "remote", Transport: TransportHTTP, URL: server.URL + "/mcp?token=" + marker}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client, err := startHTTPClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server.Close()
	_, err = client.CallTool(ctx, "echo", nil)
	if err == nil || strings.Contains(fmt.Sprint(err, client.Status()), marker) {
		t.Fatal("literal query leaked through the transport failure or status")
	}
	t.Setenv("LCX_TEST_BAD_PORT", "!invalid")
	cfg.URL = "https://example.test:{env:LCX_TEST_BAD_PORT}/mcp?token=" + marker
	if _, err := startHTTPClient(ctx, cfg); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("invalid expanded URL disclosed its literal query")
	}
}

func TestLegacySSEServerRequestsDuringDiscovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	workspace := t.TempDir()
	const endpoint = "/submit?sid=server%2Bsession%26marker"
	events := make(chan envelope)
	answers := make(chan envelope, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", endpoint)
			w.(http.Flusher).Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-events:
					raw, _ := json.Marshal(msg)
					fmt.Fprintf(w, "data: %s\n\n", raw)
					w.(http.Flusher).Flush()
				}
			}
		}
		var msg envelope
		if r.Method != http.MethodPost || r.URL.RequestURI() != endpoint || r.Header.Get("Authorization") != "Bearer "+remoteFixtureToken || json.NewDecoder(r.Body).Decode(&msg) != nil {
			t.Error("unexpected POST endpoint, headers or body")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		if msg.Method == "" {
			select {
			case answers <- msg:
			case <-ctx.Done():
			}
			return
		}
		if len(msg.ID) == 0 {
			return
		}
		if msg.Method == "tools/list" {
			// The server holds discovery until all three calls are answered.
			for _, request := range []envelope{
				{JSONRPC: "2.0", ID: msg.ID, Method: "roots/list"},
				{JSONRPC: "2.0", ID: json.RawMessage(`"ping-id"`), Method: "ping"},
				{JSONRPC: "2.0", ID: json.RawMessage(`9007199254740993`), Method: "unsupported"},
			} {
				select {
				case events <- request:
				case <-ctx.Done():
					return
				}
				var reply envelope
				select {
				case reply = <-answers:
				case <-ctx.Done():
					return
				}
				if string(reply.ID) != string(request.ID) || reply.JSONRPC != "2.0" {
					t.Error("server request ID or protocol version changed")
				}
				switch request.Method {
				case "roots/list":
					var result struct{ Roots []struct{ URI, Name string } }
					if reply.Error != nil || json.Unmarshal(reply.Result, &result) != nil || len(result.Roots) != 1 || result.Roots[0].URI != fileURI(workspace) || result.Roots[0].Name != filepath.Base(workspace) {
						t.Error("roots did not describe the configured workspace")
					}
				case "ping":
					if reply.Error != nil || string(reply.Result) != "{}" {
						t.Error("ping not acknowledged")
					}
				default:
					if reply.Error == nil || reply.Error.Code != -32601 || reply.Result != nil {
						t.Error("unsupported server request did not return Method not found")
					}
				}
			}
		}
		reply := envelope{JSONRPC: "2.0", ID: msg.ID}
		if msg.Method == "tools/call" {
			reply.Error = &rpcError{Code: -32000, Message: "reflected " + r.URL.Query().Get("sid")}
		} else {
			reply.Result, _ = json.Marshal(remoteMCPDefault(msg))
		}
		select {
		case events <- reply:
		case <-ctx.Done():
		}
	}))
	defer server.Close()
	client, err := startHTTPClient(ctx, Config{ID: "remote", Transport: TransportSSE, URL: server.URL + "/events", Workspace: workspace,
		Headers: map[string]string{"Authorization": "Bearer " + remoteFixtureToken}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if tools := client.Tools(); len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatal("a server request consumed the discovery reply")
	}
	if _, err := client.CallTool(ctx, "echo", nil); err == nil || !strings.Contains(err.Error(), "response withheld") || strings.Contains(client.Status().LastError, "server+session") {
		t.Fatal("server-advertised endpoint credential was not protected")
	}
}

func TestLegacySSEAcceptedRequestCancellation(t *testing.T) {
	for _, stage := range []string{"call", "initialize", "shutdown"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			caller, stop := context.WithCancel(ctx)
			defer stop()
			accepted := make(chan json.RawMessage, 1)
			cancelled := make(chan envelope, 2)
			cfg, _ := remoteMCPFixture(t, TransportSSE, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
				if msg.Method == "notifications/cancelled" {
					cancelled <- msg
					return remoteMCPDefault(msg)
				}
				if msg.Method == "tools/call" || (stage == "initialize" && msg.Method == "initialize") {
					// Keep the chunked response open until the client closes its
					// body. Flushing alone would race the receipt of the 202.
					w.WriteHeader(http.StatusAccepted)
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						accepted <- msg.ID
					case <-ctx.Done():
					}
					return nil
				}
				return remoteMCPDefault(msg)
			})
			done := make(chan error, 1)
			var client *HTTPClient
			if stage == "initialize" {
				go func() {
					c, err := startHTTPClient(caller, cfg)
					if c != nil {
						c.Close()
					}
					done <- err
				}()
			} else {
				var err error
				client, err = startHTTPClient(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				go func() {
					_, err := client.CallTool(caller, "echo", nil)
					done <- err
				}()
			}
			var id json.RawMessage
			select {
			case id = <-accepted:
			case <-ctx.Done():
				t.Fatal("client did not accept the 202")
			}
			want := context.Canceled
			if stage == "shutdown" {
				client.Close()
				want = ErrClosed
			} else {
				stop()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("request error=%v want=%v", err, want)
				}
			case <-ctx.Done():
				t.Fatal("request remained blocked after cancellation")
			}
			if stage == "call" {
				select {
				case notice := <-cancelled:
					var params struct{ RequestID json.RawMessage }
					if len(notice.ID) != 0 || json.Unmarshal(notice.Params, &params) != nil || string(params.RequestID) != string(id) {
						t.Fatal("cancelled notification did not identify the accepted request")
					}
				case <-ctx.Done():
					t.Fatal("no cancellation sent for an accepted tool call")
				}
			}
			if len(cancelled) != 0 {
				t.Fatal("spurious cancellation notification")
			}
		})
	}
}
