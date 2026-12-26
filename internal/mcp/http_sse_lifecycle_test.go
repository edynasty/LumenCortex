package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestLegacySSEPeerEOFRetiresIdleClientAndAllowsRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var connections atomic.Int32
	endStream := make(chan struct{}, 1)
	requests := make(chan envelope)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var msg envelope
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Error(err)
				return
			}
			if len(msg.ID) > 0 {
				select {
				case requests <- msg:
				case <-r.Context().Done():
				case <-ctx.Done():
				}
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		connections.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: endpoint\ndata: /submit\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ctx.Done():
				return
			case <-endStream:
				return
			case msg := <-requests:
				result, err := json.Marshal(remoteMCPDefault(msg))
				if err != nil {
					t.Error(err)
					return
				}
				fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", msg.ID, result)
				w.(http.Flusher).Flush()
			}
		}
	}))
	t.Cleanup(peer.Close)
	root := t.TempDir()
	cfg := Config{ID: "remote", Transport: TransportSSE, URL: peer.URL, ProtocolMode: ModeLegacy}
	_, registry, err := WithClientServers(ctx, root, "run", []Config{cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	start := func() AgentTool {
		t.Helper()
		status, err := registry.Start(ctx, cfg.ID, root)
		if err != nil || !status.Running {
			t.Fatalf("start: status=%+v err=%v", status, err)
		}
		tools, err := registry.AgentTools(root)
		if err != nil || len(tools) != 1 || tools[0].ToolSource != ToolSourceLive {
			t.Fatalf("started catalog=%+v err=%v", tools, err)
		}
		return tools[0]
	}
	first := start()
	endStream <- struct{}{}
	// Observe without making a call: a failed RPC must not be needed to retire the client.
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		states, err := registry.States(root)
		if err != nil || len(states) != 1 {
			t.Fatalf("states=%+v err=%v", states, err)
		}
		if !states[0].Running {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("registry still reports a running client after peer EOF")
		case <-tick.C:
		}
	}
	tools, err := registry.AgentTools(root)
	if err != nil || (len(tools) > 0 && tools[0].ToolSource == ToolSourceLive) {
		t.Fatalf("disconnected catalog=%+v err=%v", tools, err)
	}
	if connections.Load() != 1 {
		t.Fatal("stream reconnected without an explicit start")
	}
	if next := start(); next.ServerGen == first.ServerGen || connections.Load() != 2 {
		t.Fatalf("start did not establish a fresh stream: old=%+v new=%+v connections=%d", first, next, connections.Load())
	}
	result, err := registry.CallTool(ctx, root, cfg.ID, "echo", nil)
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("call after reconnect: result=%+v err=%v", result, err)
	}
}
