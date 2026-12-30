//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

type goalProvider struct {
	mu       sync.Mutex
	replies  []string
	requests []protocol.ProviderRequest
}

func (p *goalProvider) Model() string { return "local" }
func (p *goalProvider) Complete(_ context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r.Messages = slices.Clone(r.Messages)
	r.Tools = slices.Clone(r.Tools)
	p.requests = append(p.requests, r)
	answer := p.replies[min(len(p.replies), len(p.requests))-1]
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: answer}, FinishReason: "stop"}, nil
}
func (p *goalProvider) calls() []protocol.ProviderRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

func goalHome(t *testing.T, p protocol.Provider) (*botFixture, *managedBot, session.GoalSpec) {
	t.Helper()
	f := newBotFixture(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
	})
	b := f.enable(t)
	return f, b, session.GoalSpec{BotID: b.id, AuthorityRevision: b.authority.Revision, Mode: "continuous", Objective: "Return a report", Acceptance: session.GoalAcceptance{RequiredKeys: []string{"result"}}, Limits: session.CampaignLimits{Attempts: 6, Requests: 10, Tools: 3, ActiveMS: 600000, DeadlineMS: time.Now().Add(time.Hour).UnixMilli()}}
}
func authorizeTestGoal(t *testing.T, b *managedBot, p session.GoalSpec) session.Goal {
	t.Helper()
	s := b.engine.BotStore()
	g, err := s.CreateGoal(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	g, err = s.GoalControl(t.Context(), g.ID, g.Revision, "authorize")
	if err != nil {
		t.Fatal(err)
	}
	b.engine.WakeGoals()
	return g
}
func waitGoal(t *testing.T, b *managedBot, id, state string) session.Goal {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		g, err := b.engine.BotStore().Goal(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if g.State == state {
			return g
		}
		if g.State == "blocked" || g.State == "completed" || g.State == "budget_exhausted" || g.State == "failed" {
			t.Fatalf("want %s, got %s/%s, budget %+v", state, g.State, g.Reason, g.Budget)
		}
		select {
		case <-deadline.C:
			t.Fatalf("want %s, stuck %s/%s fence=%d", state, g.State, g.Reason, g.Fence)
		case <-poll.C:
		}
	}
}

// Observe the actual Responses wire, including its session routing headers,
// after a private tool read and after the controller starts a second Run.
func TestGoalWirePrefixAcrossRuns(t *testing.T) {
	const final = `{"result":"accepted"}`
	type request struct {
		Input    []json.RawMessage `json:"input"`
		Tools    json.RawMessage   `json:"tools"`
		Key      string            `json:"prompt_cache_key"`
		affinity string
		raw      []byte
	}
	var mu sync.Mutex
	var calls []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		wire := request{affinity: r.Header.Get("X-Session-ID"), raw: raw}
		if err != nil || json.Unmarshal(raw, &wire) != nil || r.URL.Path != "/v1/responses" || r.Header.Get("session_id") != wire.affinity {
			t.Error("malformed or misrouted Responses request")
			http.Error(w, "invalid request", 400)
			return
		}
		mu.Lock()
		calls = append(calls, wire)
		n := len(calls)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","name":"read_skill","call_id":"read-verse","arguments":"{\"id\":\"verse\"}"}]}`)
		case 2:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"reasoning","id":"rs_private","encrypted_content":"opaque-private","summary":[{"type":"summary_text","text":"summary-private"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"\u003cthink\u003edisplay-private\u003c/think\u003evisible-candidate"}]}]}`)
		case 3:
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}]}`, final)
		default:
			t.Error("unexpected extra provider request")
			http.Error(w, "unexpected request", 400)
		}
	}))
	defer srv.Close()
	client, err := provider.FromModel(config.ResolvedModel{Package: config.PackageOpenAIResponses, BaseURL: srv.URL, ModelID: "m0", Output: 4096}, provider.Options{DisableStreaming: true})
	if err != nil {
		t.Fatal(err)
	}
	_, b, spec := goalHome(t, client)
	file := "---\ndescription: private verse catalog\n---\n" + strings.Repeat("好\U00020000<&>\"\\\n", 8000) + "skill-end"
	dir := filepath.Join(b.home.SkillsDir, "verse")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(file), 0600); err != nil {
		t.Fatal(err)
	}
	spec.Limits.Requests = 3
	spec.Acceptance.FinalSHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(final)))
	g := authorizeTestGoal(t, b, spec)
	g = waitGoal(t, b, g.ID, "completed")
	waitBotSettlement(t, b)
	runs, err := b.engine.BotStore().GoalHistory(t.Context(), g.ID, 0, 3)
	if err != nil || len(runs) != 2 || runs[0].SessionID != runs[1].SessionID || runs[0].RunID == runs[1].RunID || runs[0].Epoch != 1 || runs[1].Epoch != 2 || g.Budget.Requests != 3 || g.Budget.Tools != 1 {
		t.Fatalf("unexpected Goal runs or charges: %+v %+v %v", runs, g.Budget, err)
	}
	if thoughts, err := b.engine.BotStore().DisplayThoughts(t.Context(), runs[0].SessionID, 0, 100); err != nil || len(thoughts) != 0 {
		t.Fatalf("private goal persisted reasoning: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 {
		t.Fatalf("got %d HTTP requests, want three", len(calls))
	}
	first := calls[0]
	if first.affinity == "" || first.affinity == runs[0].SessionID || !bytes.Contains(first.Tools, []byte(`"name":"read_skill"`)) || !bytes.Contains(first.Tools, []byte(`"parameters"`)) ||
		len(first.Input) == 0 || !bytes.Contains(first.Input[0], []byte(`"role":"developer"`)) || !bytes.Contains(first.raw, []byte("private verse catalog")) {
		t.Fatal("missing system prefix, private tool schema or opaque session affinity")
	}
	for i, call := range calls {
		if call.affinity != first.affinity || call.Key != "pc_"+first.affinity || !bytes.Equal(call.Tools, first.Tools) {
			t.Fatalf("request %d changed routing, cache key or tool schemas", i+1)
		}
		for _, private := range []string{g.Digest, g.Acceptance.FinalSHA256, "opaque-private", "rs_private", "summary-private", "display-private", "skill-end"} {
			if bytes.Contains(call.raw, []byte(private)) {
				t.Fatalf("request %d disclosed private or out-of-budget content", i+1)
			}
		}
		if bytes.Count(call.raw, []byte(spec.Objective)) != 1 || bytes.Count(call.raw, []byte(runs[0].AttemptID)) != 1 {
			t.Fatalf("request %d lost or duplicated the objective or initial notice", i+1)
		}
		if i == 0 {
			continue
		}
		prev := calls[i-1].Input
		if len(call.Input) <= len(prev) {
			t.Fatalf("request %d did not append the new evidence", i+1)
		}
		for j, item := range prev {
			if !bytes.Equal(item, call.Input[j]) {
				t.Fatalf("request %d rewrote input item %d", i+1, j)
			}
		}
	}
	var result struct{ Output string }
	for _, item := range calls[1].Input[len(first.Input):] {
		if bytes.Contains(item, []byte(`"type":"function_call_output"`)) {
			if err := json.Unmarshal(item, &result); err != nil {
				t.Fatal(err)
			}
		}
	}
	var resource skills.Resource
	if len(result.Output) > toolset.MaxSkillCatalogResponseBytes || json.Unmarshal([]byte(result.Output), &resource) != nil || !resource.Truncated || resource.ID != "verse" || resource.Path != "SKILL.md" ||
		!strings.Contains(resource.Content, "好\U00020000") || !strings.HasPrefix(file, resource.Content) || !strings.Contains(result.Output, `"deadline":`) {
		t.Fatalf("invalid private skill prefix or deadline, %d encoded bytes", len(result.Output))
	}
	tail := calls[2].Input[len(calls[1].Input):]
	if !bytes.Contains(tail[0], []byte("visible-candidate")) || !bytes.Contains(tail[0], []byte(`"role":"assistant"`)) {
		t.Fatal("continuation lost the prior public answer")
	}
	for i, items := range [][]json.RawMessage{first.Input, tail} {
		budget := []string{"requests=3 tools=3", "requests=1 tools=2"}[i]
		notices := 0
		for _, item := range items {
			if bytes.Contains(item, []byte(runs[i].AttemptID)) {
				notices++
				if !bytes.Contains(item, []byte(`"role":"user"`)) || !bytes.Contains(item, []byte(budget)) || !bytes.Contains(item, []byte(g.ID)) {
					t.Fatalf("Run %d did not append its current claim as a runtime notice", i+1)
				}
			}
		}
		if notices != 1 {
			t.Fatalf("Run %d added %d goal notices", i+1, notices)
		}
	}
}

func TestGoalContinuousCampaign(t *testing.T) {
	for _, tc := range []struct{ name, last, state, reason string }{{"exhausted", "not done", "budget_exhausted", "budget_requests"}, {"accepted-on-last", `{"result":"verified"}`, "completed", "accepted"}} {
		t.Run(tc.name, func(t *testing.T) {
			p := &goalProvider{replies: []string{"not yet", tc.last}}
			_, b, spec := goalHome(t, p)
			spec.Limits.Requests = 2
			g := authorizeTestGoal(t, b, spec)
			g = waitGoal(t, b, g.ID, tc.state)
			if g.Reason != tc.reason || g.ActiveAttempt != "" || g.Budget.Attempts != 2 || g.Budget.Requests != 2 || g.Budget.UnknownRequests != 0 || len(p.calls()) != 2 {
				t.Fatalf("campaign result: %+v; calls=%d", g, len(p.calls()))
			}
			runs, err := b.engine.BotStore().GoalHistory(t.Context(), g.ID, 0, 10)
			if err != nil || len(runs) != 2 || runs[0].SessionID != runs[1].SessionID || runs[0].RunID == runs[1].RunID || runs[0].Epoch != 1 || runs[1].Epoch != 2 || runs[0].Fence >= runs[1].Fence || runs[0].EpisodeID != runs[1].EpisodeID {
				t.Fatalf("not two exact Runs: %+v %v", runs, err)
			}
			if _, due, err := b.engine.BotStore().NextGoal(t.Context()); err != nil || !due.IsZero() {
				t.Fatalf("terminal wake: %v %v", due, err)
			}
			waitBotSettlement(t, b)
		})
	}
}
