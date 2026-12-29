package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type wireMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id"`
	ToolCalls  []struct {
		ID string `json:"id"`
	} `json:"tool_calls"`
	Origin string `json:"origin"`
}

// recentRows is the newest transcript page through the Host (session.messages), the path the
// conversation reads; it replaced the retired RecentMessages Engine adapter (C58).
func recentRows(ctx context.Context, r *Runtime, sessionID string, limit int) ([]PageMessage, error) {
	page, err := r.MessagePage(ctx, sessionID, 0, limit)
	return page.Messages, err
}

func decodeRows(t *testing.T, rows []PageMessage) []wireMessage {
	t.Helper()
	out := make([]wireMessage, 0, len(rows))
	for _, row := range rows {
		var m wireMessage
		if err := json.Unmarshal(row.JSON, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func waitIdle(t *testing.T, r *Runtime, ctx context.Context) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		state, err := r.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(state.ActiveRuns) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not stop")
}

// F8 end to end: cancel during a tool, then ContinueAgent. Core reconciles the
// stranded call under the run lock before appending the follow-up, so the
// transcript is paired and the model never sees an unanswered tool call.
func TestContinueAgentAfterCancelledToolLeavesPairedTranscript(t *testing.T) {
	var mu sync.Mutex
	var requests [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		requests = append(requests, body)
		n := len(requests)
		mu.Unlock()
		if n == 1 {
			replyToolCall(w, "sleep-1", "bash", `{"command":"echo ready && exec sleep 5"}`)
			return
		}
		replyText(w, "resumed")
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	ctx := context.Background()
	r := newTestRuntime(t)
	defer r.Close()
	if _, err := r.OpenWorkspace(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	session, err := r.CreateSession(ctx, "run a slow command")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{}, 1)
	stop, err := r.SubscribeHubEvents(ctx, session.ID, "", 256, func(notice HubEventNotice) {
		for _, event := range notice.Events {
			if event.Type == "tool.output" && strings.Contains(string(event.Data), "ready") {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cfg := AgentConfig{Policy: "full", MaxSteps: 4}
	if _, err := r.StartAgent(ctx, session.ID, cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the tool never produced output")
	}
	if cancelled, err := r.CancelSubtree(ctx, session.ID); err != nil || len(cancelled.Requested) == 0 {
		t.Fatalf("Stop reported no active run: %v %v", cancelled, err)
	}
	waitIdle(t, r, ctx)

	if _, err := r.ContinueAgent(ctx, session.ID, "now check the result", cfg); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)

	rows, err := recentRows(ctx, r, session.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeRows(t, rows)
	roles := make([]string, len(got))
	for i, m := range got {
		roles[i] = m.Role
	}
	// Core 1ef291d (HB-RC3-03): the continued run records one runtime notice (role user, origin
	// runtime_notice) after the user's follow-up: Core's recovery evidence that the cancelled command's
	// outcome is unknown. It is never the user's words; the page shows it as a runtime record, and the
	// follow-up stays the only user turn after the tool row.
	if want := "user,assistant,tool,user,system,assistant"; strings.Join(roles, ",") != want {
		for i, m := range got {
			t.Logf("row %d role=%s origin=%q content=%.80q", i, m.Role, m.Origin, m.Content)
		}
		t.Fatalf("roles = %v, want %s", roles, want)
	}
	// The row names the command it ran on one masked line; the arguments themselves stay in Core.
	if len(got[1].ToolCalls) != 1 || got[1].ToolCalls[0].ID != "sleep-1" || got[1].Content != "" || strings.Contains(string(rows[1].JSON), "arguments") {
		t.Fatalf("assistant row lost its call or exposed arguments: %s", rows[1].JSON)
	}
	if rows[2].ContentOmitted || got[2].ToolCallID != "sleep-1" || got[2].Origin != "tool_interrupted" || got[2].Content != "" {
		t.Fatalf("interrupted result lost its identity or exposed output: %s", rows[2].JSON)
	}
	if got[3].Content != "now check the result" || got[3].Origin != "" {
		t.Fatalf("follow-up row = %+v", got[3])
	}
	if rows[4].ContentOmitted || got[4].Origin != "runtime_notice" || got[4].Content != "" {
		t.Fatalf("recovery notice lost its origin or exposed its body: %s", rows[4].JSON)
	}

	mu.Lock()
	second := string(requests[len(requests)-1])
	mu.Unlock()
	if strings.Contains(second, `"origin"`) {
		t.Fatalf("origin reached the provider wire: %s", second)
	}
	if strings.Index(second, `"tool_call_id":"sleep-1"`) < 0 || strings.Index(second, `"tool_call_id":"sleep-1"`) > strings.Index(second, "now check the result") {
		t.Fatalf("provider request does not pair the call before the follow-up: %s", second)
	}
}

// A session another Engine owns stays running, Start reports ErrRunHeld, and
// opening a workspace never rewrites a held run to interrupted.
func TestRunHeldElsewhereIsNotRecovered(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-req.Context().Done():
		}
		http.Error(w, "released", http.StatusGatewayTimeout)
	}))
	defer server.Close()
	defer close(release)
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")

	ctx := context.Background()
	workspace := t.TempDir()
	owner := newTestRuntime(t)
	defer owner.Close()
	if _, err := owner.OpenWorkspace(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	session, err := owner.CreateSession(ctx, "held run")
	if err != nil {
		t.Fatal(err)
	}
	cfg := AgentConfig{Policy: "read-only"}
	if _, err := owner.StartAgent(ctx, session.ID, cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider request did not start")
	}

	other := newTestRuntime(t)
	defer other.Close()
	if _, err := other.OpenWorkspace(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	current, err := other.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != "running" {
		t.Fatalf("opening the workspace changed a held run to %q", current.Status)
	}
	if _, err := other.StartAgent(ctx, session.ID, cfg); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("StartAgent err = %v, want ErrRunHeld", err)
	}
	if _, err := other.ContinueAgent(ctx, session.ID, "follow up", cfg); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("ContinueAgent err = %v, want ErrRunHeld", err)
	}
	rows, err := recentRows(ctx, other, session.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("a refused Start appended rows: %d", len(rows))
	}
}
