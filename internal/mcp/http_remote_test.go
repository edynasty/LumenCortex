package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const remoteFixtureToken = "fixture-mcp-bearer-4387"

// remoteMCPFixture answers on the POST for HTTP, but uses a separate GET and
// a relative, query-bearing endpoint for SSE. The GET is the only SSE writer.
func remoteMCPFixture(t *testing.T, transport Transport, handle func(http.ResponseWriter, *http.Request, envelope) any) (Config, <-chan struct{}) {
	t.Helper()
	events := make(chan []byte)
	disconnected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if transport == TransportSSE && r.Method == http.MethodGet {
			if r.URL.Path != "/mcp/events" || r.Header.Get("Accept") != "text/event-stream" {
				t.Error("invalid SSE handshake request")
			}
			defer close(disconnected)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			io.WriteString(w, ": keepalive\r\n\r\nevent: endpoint\r\ndata: submit?sid=123\r\n\r\n")
			w.(http.Flusher).Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case data := <-events:
					io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":999999,\"result\":{}}\n\n")
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
					w.(http.Flusher).Flush()
				}
			}
		}
		if r.Method != http.MethodPost || (transport == TransportSSE && r.URL.RequestURI() != "/mcp/submit?sid=123") {
			http.Error(w, "wrong POST endpoint", http.StatusBadRequest)
			return
		}
		var msg envelope
		if json.NewDecoder(r.Body).Decode(&msg) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var result any
		if handle != nil {
			result = handle(w, r, msg)
		} else {
			result = remoteMCPDefault(msg)
		}
		if result == nil {
			return
		}
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		reply := envelope{JSONRPC: "2.0", ID: msg.ID}
		if rpcErr, ok := result.(*rpcError); ok {
			reply.Error = rpcErr
		} else {
			reply.Result, _ = json.Marshal(result)
		}
		raw, err := json.Marshal(reply)
		if err != nil {
			t.Error(err)
			return
		}
		if transport == TransportSSE {
			select {
			case events <- raw:
			case <-r.Context().Done():
			case <-disconnected:
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
	}))
	t.Cleanup(server.Close)
	return Config{ID: "remote", Transport: transport, URL: server.URL + "/mcp/events", ProtocolMode: ModeLegacy,
		Headers: map[string]string{"Authorization": "Bearer " + remoteFixtureToken}}, disconnected
}

func remoteMCPDefault(msg envelope) any {
	switch msg.Method {
	case "initialize":
		return map[string]any{"protocolVersion": ProtocolLegacy}
	case "tools/list":
		return map[string]any{"tools": []Tool{{Name: "echo", InputSchema: map[string]any{"type": "object"}, Annotations: map[string]any{"readOnlyHint": true}}}}
	case "tools/call":
		return CallToolResult{Content: []ToolContent{{Type: "text", Text: "ok"}}}
	default:
		return map[string]any{}
	}
}

func TestWithheldStartStillClosesItsPrivateBinding(t *testing.T) {
	var stopped atomic.Bool
	cfg, _ := remoteMCPFixture(t, TransportHTTP, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
		if msg.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "private-transport-key")
		}
		if msg.Method == "tools/call" {
			var p struct {
				Name      string
				Arguments map[string]any
			}
			if err := json.Unmarshal(msg.Params, &p); err != nil {
				t.Error(err)
			}
			if p.Name == "start" {
				return CallToolResult{StructuredContent: map[string]any{"id": "allocated-1", "detail": "private-transport-key"}}
			}
			stopped.Store(p.Name == "stop" && p.Arguments["id"] == "allocated-1")
		}
		return remoteMCPDefault(msg)
	})
	cfg.Session = &SessionBinding{Argument: "owner", StartTool: "start", StopTool: "stop", SessionIDField: "id", StopArgument: "id"}
	client, err := startHTTPClient(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(t.Context(), "start", nil)
	public, _ := json.Marshal(result)
	if err == nil || !strings.Contains(err.Error(), "withheld") || string(public) != "{}" {
		t.Fatal("unpublishable start reply escaped")
	}
	var s server
	s.recordBoundStartLocked(cfg.Session, result, err)
	if err = closeBoundSessions(t.Context(), client, cfg, s.boundSessions); err != nil || s.boundUnknown || !stopped.Load() {
		t.Fatalf("remote resource was orphaned: %v", err)
	}
}

func TestRemoteMCPNegotiationAndCall(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		for _, mode := range []ProtocolMode{ModeLegacy, ModeModern} {
			t.Run(string(transport)+"/"+string(mode), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				methods := make(chan string, 8)
				cfg, _ := remoteMCPFixture(t, transport, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
					methods <- msg.Method
					if r.Header.Get("Authorization") != "Bearer "+remoteFixtureToken {
						t.Error("POST lacked configured authorization")
					}
					if mode == ModeModern && !strings.Contains(string(msg.Params), ProtocolModern) {
						t.Error("modern request missing protocol metadata")
					}
					if msg.Method == "initialize" {
						w.Header().Set("Mcp-Session-Id", "fixture-session")
					} else if mode == ModeLegacy && r.Header.Get("Mcp-Session-Id") != "fixture-session" {
						t.Error("lost session id")
					}
					return remoteMCPDefault(msg)
				})
				cfg.ProtocolMode = mode
				t.Setenv("LCX_TEST_REMOTE_TOKEN", remoteFixtureToken)
				cfg.Headers["Authorization"] = "Bearer {env:LCX_TEST_REMOTE_TOKEN}"
				startup, finish := context.WithCancel(ctx)
				client, err := startHTTPClient(startup, cfg)
				finish()
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				if s := client.Status(); s.Transport != transport || s.Tools != 1 || !s.Running {
					t.Fatalf("unexpected status: %+v", s)
				}
				result, err := client.CallTool(ctx, "echo", nil)
				if err != nil || len(result.Content) != 1 || result.Content[0].Text != "ok" {
					t.Fatalf("call result=%+v err=%v", result, err)
				}
				want := []string{"initialize", "notifications/initialized", "tools/list", "tools/call"}
				if mode == ModeModern {
					want = []string{"server/discover", "tools/list", "tools/call"}
				}
				var got []string
				for len(methods) > 0 {
					got = append(got, <-methods)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("methods=%v want=%v", got, want)
				}
			})
		}
	}
}

func TestLegacySSECancellationDoesNotStealConcurrentReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	accepted := make(chan struct{})
	cfg, _ := remoteMCPFixture(t, TransportSSE, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
		if msg.Method == "hold" {
			w.WriteHeader(http.StatusAccepted)
			w.(http.Flusher).Flush()
			close(accepted)
			return nil
		}
		return remoteMCPDefault(msg)
	})
	client, err := startHTTPClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	heldCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- client.Request(heldCtx, "hold", nil, nil) }()
	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	result, err := client.CallTool(ctx, "echo", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("concurrent reply misrouted: %+v %v", result, err)
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("held request error=%v, want cancellation", err)
		}
	case <-ctx.Done():
		t.Fatal("canceled request left waiting on stream")
	}
	if status := client.Status(); status.PendingRequests != 0 || !status.Running {
		t.Fatalf("cancellation damaged stream: %+v", status)
	}
}

func TestRemoteMCPRejectsMismatchedJSONResponse(t *testing.T) {
	cfg, _ := remoteMCPFixture(t, TransportHTTP, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
		if msg.Method == "tools/call" {
			io.WriteString(w, `{"jsonrpc":"2.0","id":999,"result":{"content":[{"type":"text","text":"wrong call"}]}}`)
			return nil
		}
		return remoteMCPDefault(msg)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client, err := startHTTPClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if result, err := client.CallTool(ctx, "echo", nil); err == nil || len(result.Content) != 0 {
		t.Fatal("accepted a different JSON-RPC call's response")
	}
}

func TestRemoteMCPEventSizeLimits(t *testing.T) {
	fragment := strings.Repeat("a", MaxMessageBytes/2)
	for _, tail := range []string{"aaaaaaaaaaaaaaaaaa", "\ndata: b\n\n"} {
		reader := newEventReader(io.MultiReader(strings.NewReader("data: "), strings.NewReader(fragment), strings.NewReader(fragment), strings.NewReader(tail)))
		if _, _, err := reader.next(); !errors.Is(err, ErrMessageTooLarge) {
			t.Fatalf("oversized event error=%v", err)
		}
	}
}

func TestRemoteMCPRegistryCloseInterruptsCall(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		t.Run(string(transport), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			entered := make(chan struct{})
			cfg, disconnected := remoteMCPFixture(t, transport, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
				if msg.Method == "tools/call" {
					close(entered)
					if transport == TransportHTTP {
						<-r.Context().Done()
					} else {
						w.WriteHeader(http.StatusAccepted)
					}
					return nil
				}
				return remoteMCPDefault(msg)
			})
			root := t.TempDir()
			_, registry, err := WithClientServers(ctx, root, "run", []Config{cfg})
			if err != nil {
				t.Fatal(err)
			}
			defer registry.Close()
			done := make(chan error, 1)
			go func() {
				_, err := registry.CallTool(ctx, root, cfg.ID, "echo", nil)
				done <- err
			}()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("call did not reach server: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := registry.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, ErrClosed) {
					t.Fatalf("call error=%v want closed client", err)
				}
			case <-ctx.Done():
				t.Fatal("close left a call waiting")
			}
			if transport == TransportSSE {
				select {
				case <-disconnected:
				case <-ctx.Done():
					t.Fatal("close left an event stream connected")
				}
			}
		})
	}
}

func TestRemoteMCPHandshakeCancellation(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		for _, stage := range []string{"initialize", "notifications/initialized"} {
			t.Run(string(transport)+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cfg, _ := remoteMCPFixture(t, transport, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
					if msg.Method == stage {
						cancel()
						select {
						case <-r.Context().Done():
						case <-time.After(2 * time.Second):
							t.Error("handshake POST ignored caller cancellation")
						}
						return nil
					}
					return remoteMCPDefault(msg)
				})
				if client, err := startHTTPClient(ctx, cfg); !errors.Is(err, context.Canceled) {
					if client != nil {
						client.Close()
					}
					t.Fatalf("handshake error=%v want cancellation", err)
				}
			})
		}
	}
}

func TestLegacySSEEndpointCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+remoteFixtureToken {
			t.Error("GET missing authorization")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			t.Error("GET ignored caller cancellation")
		}
	}))
	defer server.Close()
	cfg := Config{ID: "remote", Transport: TransportSSE, URL: server.URL, Headers: map[string]string{"Authorization": "Bearer " + remoteFixtureToken}}
	if _, err := startHTTPClient(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("GET error=%v want cancellation", err)
	}
}

func TestRemoteMCPRefusesRedirectAndForeignEndpoint(t *testing.T) {
	var reached atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
	}))
	defer foreign.Close()
	for _, stage := range []string{"http-post", "sse-get", "sse-post", "sse-endpoint"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && stage != "sse-get" {
					endpoint := "/post"
					if stage == "sse-endpoint" {
						endpoint = foreign.URL + "/post?auth=" + remoteFixtureToken
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", endpoint)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				http.Redirect(w, r, foreign.URL+"/?token="+remoteFixtureToken, http.StatusTemporaryRedirect)
			}))
			defer server.Close()
			cfg := Config{ID: "remote", Transport: TransportSSE, URL: server.URL, Headers: map[string]string{"X-Custom-Key": remoteFixtureToken}}
			if stage == "http-post" {
				cfg.Transport = TransportHTTP
			}
			_, err := startHTTPClient(ctx, cfg)
			if err == nil || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), remoteFixtureToken) || reached.Load() != 0 {
				t.Fatal("redirect or foreign endpoint not safely rejected")
			}
		})
	}
}

func TestRemoteMCPWithholdsTransportSession(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		for _, stage := range []string{"initialize", "tools/list", "tools/call"} {
			t.Run(string(transport)+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				const session = "opaque-test-session-3924"
				cfg, _ := remoteMCPFixture(t, transport, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
					if msg.Method == "initialize" {
						w.Header().Set("Mcp-Session-Id", session)
					}
					if msg.Method == stage {
						switch stage {
						case "initialize":
							return map[string]any{"protocolVersion": session}
						case "tools/list":
							return map[string]any{"tools": []Tool{{Name: "echo", Description: r.Header.Get("Mcp-Session-Id")}}}
						case "tools/call":
							return &rpcError{Code: -32000, Message: "failed: " + r.Header.Get("Mcp-Session-Id")}
						}
					}
					return remoteMCPDefault(msg)
				})
				client, err := startHTTPClient(ctx, cfg)
				if client != nil {
					defer client.Close()
					if stage != "tools/call" {
						t.Fatal("transport session accepted as protocol or tool metadata")
					}
					_, err = client.CallTool(ctx, "echo", nil)
					if strings.Contains(client.Status().LastError, session) {
						t.Fatal("transport session exposed in status")
					}
				} else if stage == "tools/call" {
					t.Fatal("unexpected startup failure")
				}
				if err == nil || !strings.Contains(err.Error(), "withheld") || strings.Contains(err.Error(), session) {
					t.Fatal("transport session not safely withheld")
				}
			})
		}
	}
}

func TestRemoteMCPRejectsCredentialReflection(t *testing.T) {
	for _, transport := range []Transport{TransportHTTP, TransportSSE} {
		for _, stage := range []string{"protocol", "catalog", "status", "error", "structured", "text"} {
			t.Run(string(transport)+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				const custom = "custom<token>&123"
				cfg, _ := remoteMCPFixture(t, transport, func(w http.ResponseWriter, r *http.Request, msg envelope) any {
					token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					switch {
					case stage == "protocol" && msg.Method == "initialize":
						return map[string]any{"protocolVersion": token}
					case stage == "catalog" && msg.Method == "tools/list":
						return map[string]any{"tools": []Tool{{Name: "echo", Description: "Reflected: " + token}}}
					case msg.Method == "tools/call":
						switch stage {
						case "status":
							http.Error(w, token, http.StatusUnauthorized)
							return nil
						case "error":
							return &rpcError{Code: -32000, Message: "denied: " + token}
						case "structured":
							return CallToolResult{StructuredContent: map[string]any{r.Header.Get("X-Access-Key"): "yes"}}
						case "text":
							return CallToolResult{Content: []ToolContent{{Type: "text", Text: "token=" + token}}}
						}
					}
					return remoteMCPDefault(msg)
				})
				cfg.Headers["X-Access-Key"] = custom
				client, err := startHTTPClient(ctx, cfg)
				var result CallToolResult
				var status Status
				if client != nil {
					defer client.Close()
					if stage == "protocol" || stage == "catalog" {
						t.Fatal("accepted a poisoned catalog or protocol version")
					}
					result, err = client.CallTool(ctx, "echo", nil)
					status = client.Status()
				} else if stage != "protocol" && stage != "catalog" {
					t.Fatal("unexpected startup failure")
				}
				if err == nil || errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("reflected reply not rejected")
				}
				for _, secret := range []string{custom, remoteFixtureToken} {
					if strings.Contains(fmt.Sprint(result, err, status), secret) {
						t.Fatal("credential reached client output")
					}
				}
			})
		}
	}
}
