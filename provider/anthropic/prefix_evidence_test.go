package anthropic_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/runtime"
)

// Compare durable receipts with the actual HTTP bodies, including an unanswered primary
// request, an alternate model with different breakpoints, and a new Run in a reopened Engine.
func TestPrefixEvidenceMatchesFailoverAndReopenedWire(t *testing.T) {
	ctx := context.Background()
	server := &fakeAnthropic{script: []string{textTurn("fallback"), textTurn("reopened")}}
	answer := server.handler(t)
	var started atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !started.CompareAndSwap(false, true) {
			answer(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		server.mu.Lock()
		server.bodies = append(server.bodies, string(body))
		server.mu.Unlock()
		w.Header().Set("Retry-After", "3600")
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer api.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LCX_PREFIX_TEST_KEY", "test-only")
	cfgDir := filepath.Join(home, "lumencortex")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"model":"fake/a","failover":["fake/b"],"providers":{"fake":{"package":"anthropic-messages","settings":{"baseURL":%q,"apiKey":"{env:LCX_PREFIX_TEST_KEY}"},"models":{"a":{"modelID":"primary","promptCache":"5m","limit":{"context":32000,"output":4096}},"b":{"modelID":"alternate","promptCache":"1h","limit":{"context":32000,"output":4096}}}}}}`, api.URL)
	if err := os.WriteFile(filepath.Join(cfgDir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	engineOpts := runtime.Options{Workspace: t.TempDir(), RepoDir: t.TempDir()}
	e, err := runtime.Open(engineOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	h, err := e.NewSession(ctx, runtime.SessionOptions{Goal: "inspect the workspace"})
	if err != nil {
		t.Fatal(err)
	}
	opts := runtime.AgentOptions{ToolAllowlist: []string{"read_file", "search_text"}, MaxSteps: 2, SystemPrompt: "test system before restart"}
	if res, err := e.RunAgent(ctx, h.ID, opts); err != nil || res.Final != "fallback" {
		t.Fatalf("failover: %+v %v", res, err)
	}
	dbPath := e.Health().Database
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = runtime.Open(engineOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	opts.ModelRef, opts.SystemPrompt, opts.Input, opts.ToolAllowlist = "fake/b", "test system after restart", "continue", []string{"read_file"}
	if res, err := e.RunAgent(ctx, h.ID, opts); err != nil || res.Final != "reopened" {
		t.Fatalf("reopened: %+v %v", res, err)
	}
	server.mu.Lock()
	bodies := slices.Clone(server.bodies)
	server.mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("got %d HTTP requests; want primary, failover, reopened", len(bodies))
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(dbPath)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var named int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('request_envelopes') WHERE name='prefix_evidence_json'`).Scan(&named); err != nil || named != 1 {
		t.Fatalf("three dispatched HTTP requests, no durable prefix comparisons: column=%d err=%v", named, err)
	}
	rows, err := db.Query(`SELECT request_id,state,prefix_evidence_json FROM request_envelopes WHERE session_id=? AND purpose='main' ORDER BY rowid`, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	previous := ""
	for i, body := range bodies {
		var wire struct {
			Model    string
			System   []struct{ Text string }
			Messages []struct{ Content []struct{ Text string } }
			Tools    []struct {
				Name, Description string
				Parameters        json.RawMessage `json:"input_schema"`
				Marker            json.RawMessage `json:"cache_control"`
			}
		}
		if err := json.Unmarshal([]byte(body), &wire); err != nil || len(wire.System) == 0 || len(wire.Messages) == 0 || len(wire.Messages[0].Content) == 0 || len(wire.Tools) == 0 {
			t.Fatalf("invalid wire prefix #%d: %v", i, err)
		}
		var id, state string
		var raw []byte
		if !rows.Next() {
			t.Fatalf("missing receipt for HTTP request #%d: %v", i, rows.Err())
		}
		if err := rows.Scan(&id, &state, &raw); err != nil {
			t.Fatal(err)
		}
		var receipt struct {
			PreviousRequestID string
			Reasons           []string
			Shape             struct{ System, State, Tools, CacheTTL string }
		}
		if err := json.Unmarshal(raw, &receipt); err != nil || receipt.PreviousRequestID != previous {
			t.Fatalf("broken prefix chain at request #%d, want predecessor %q: %v", i, previous, err)
		}
		previous = id
		var systems strings.Builder
		for _, block := range wire.System {
			systems.WriteString(config.Digest([]byte(block.Text)))
		}
		type visibleTool struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		}
		var tools []visibleTool
		for _, tool := range wire.Tools {
			tools = append(tools, visibleTool{tool.Name, tool.Description, tool.Parameters})
		}
		toolBytes, err := json.Marshal(tools)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Shape.System != config.Digest([]byte(systems.String())) || receipt.Shape.State != config.Digest([]byte(wire.Messages[0].Content[0].Text)) || receipt.Shape.Tools != config.Digest(toolBytes) {
			t.Fatalf("request #%d: prefix hashes disagree with ordered HTTP blocks", i)
		}
		marker := `{"type":"ephemeral","ttl":"1h"}`
		if i == 0 {
			marker = `{"type":"ephemeral"}`
		}
		if string(wire.Tools[len(wire.Tools)-1].Marker) != marker || bytes.Contains(raw, []byte("test system")) || bytes.Contains(raw, []byte(api.URL)) {
			t.Fatalf("request #%d: wrong final tool breakpoint or unredacted receipt", i)
		}
		switch i {
		case 0:
			if state != "unknown" || wire.Model != "primary" || receipt.Shape.CacheTTL != "5m" || !slices.Equal(receipt.Reasons, []string{"first_request"}) {
				t.Fatalf("primary: state=%s model=%s receipt=%+v", state, wire.Model, receipt)
			}
		case 1:
			if state != "answered" || wire.Model != "alternate" || receipt.Shape.CacheTTL != "1h" || !slices.Equal(receipt.Reasons, []string{"route_changed", "cache_policy_changed"}) {
				t.Fatalf("failover: state=%s model=%s receipt=%+v", state, wire.Model, receipt)
			}
		case 2:
			if state != "answered" || wire.Model != "alternate" || !slices.Contains(receipt.Reasons, "system_changed") || !slices.Contains(receipt.Reasons, "tool_schema_changed") || slices.Contains(receipt.Reasons, "route_changed") {
				t.Fatalf("reopened: state=%s model=%s receipt=%+v", state, wire.Model, receipt)
			}
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("request count does not match the wire: %v", rows.Err())
	}
}
