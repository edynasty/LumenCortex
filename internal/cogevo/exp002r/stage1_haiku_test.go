package exp002r

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const stage1FixtureUsage = `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":0}}`

func stage1NativeResponse(stop, blocks, usage string) string {
	return fmt.Sprintf(`{"type":"message","role":"assistant","model":%q,"stop_reason":%q,"content":%s,"usage":%s}`, haikuPreflightModel, stop, blocks, usage)
}

func stage1NativeFixture(t *testing.T, fixture *httptest.Server) (*AdmissionProxy, ProxyConfig, string) {
	t.Helper()
	dir := t.TempDir()
	b := DefaultStage1BudgetSpec()
	cfg := ProxyConfig{Open: OpenCreate, RunID: "haiku-offline-fixture", RegistryDir: filepath.Join(dir, "registry"), AuthorizationRef: "synthetic-fixture/g4",
		Stage: b.Stage, MaxRequests: b.MaxRequests, MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxRequests: b.PreforkMaxRequests, BranchMaxRequests: b.BranchMaxRequests, PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch, MaxConcurrency: 1}
	path := filepath.Join(dir, "ledger", "state.json")
	p, err := newStage1HaikuFixtureProxy(fixture.URL, fixture.Certificate(), path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p, cfg, path
}

func TestStage1HaikuOfflinePairedFork(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	var hits, branches atomic.Int64
	ledgerReady := make(chan struct{})
	var ledgerPath string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ledgerReady
		hits.Add(1)
		if r.URL.Path != "/v1/messages" || r.Method != "POST" || r.Header.Get("Anthropic-Version") != "2023-06-01" || r.Header.Get("X-Api-Key") != haikuFixtureCredential {
			t.Error("expected authenticated native Messages POST")
			http.Error(w, "unexpected request", 400)
			return
		}
		body, err := io.ReadAll(r.Body)
		var wire struct {
			Model     string             `json:"model"`
			MaxOutput int                `json:"max_tokens"`
			Stream    *bool              `json:"stream"`
			Thinking  haikuThinking      `json:"thinking"`
			System    []haikuSystemBlock `json:"system"`
			Tools     []haikuWireTool    `json:"tools"`
			Messages  []struct {
				Role    string
				Content []stage1MessagesBlock
			} `json:"messages"`
		}
		st, stateErr := readProxyState(ledgerPath)
		if err != nil || json.Unmarshal(body, &wire) != nil || wire.Model != haikuPreflightModel || wire.MaxOutput != haikuFixtureMaxOutput || wire.Stream == nil || *wire.Stream || wire.Thinking.Type != ThinkingDisabled || len(wire.System) != 1 || wire.System[0].Text != DefaultSystemPrompt || wire.System[0].CacheControl == nil || wire.System[0].CacheControl.Type != "ephemeral" || len(wire.Tools) != len(StandardToolNames()) || wire.Tools[len(wire.Tools)-1].CacheControl == nil || wire.Tools[len(wire.Tools)-1].CacheControl.Type != "ephemeral" || bytes.Contains(body, []byte(`"temperature"`)) || bytes.Contains(body, []byte(`"top_p"`)) || bytes.Contains(body, []byte(`"top_k"`)) || bytes.Contains(body, []byte(`"reasoning_effort"`)) || stateErr != nil || len(st.Ledger) == 0 {
			t.Error("wire contract or durable reservation missing")
			http.Error(w, "unexpected request", 400)
			return
		}
		ccCount := bytes.Count(body, []byte(`"cache_control"`))
		if last := wire.Messages[len(wire.Messages)-1].Content; ccCount < 3 || ccCount > 4 || last[len(last)-1].CacheControl == nil || last[len(last)-1].CacheControl.Type != "ephemeral" {
			t.Errorf("expected 3..4 ephemeral cache breakpoints ending on final block, got %d", ccCount)
		}
		e := st.Ledger[len(st.Ledger)-1]
		if e.RequestID != r.Header.Get("X-Request-ID") || e.Status != ledgerInFlight || e.Bounds.Input != int64(len(body))+32 || e.Bounds.Output != int64(wire.MaxOutput) {
			t.Error("reservation does not bind exact outgoing body limits")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case e.TaskID == "S1-01" && e.Branch == "prefork" && e.Step == 1:
			fmt.Fprint(w, stage1NativeResponse("tool_use", `[{"type":"tool_use","id":"toolu_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"}}]`, stage1FixtureUsage))
			return
		case e.TaskID == "S1-01" && e.Branch != "prefork":
			branches.Add(1)
			if len(wire.Messages) < 3 || wire.Messages[1].Role != "assistant" || len(wire.Messages[1].Content) != 1 || wire.Messages[1].Content[0].ID != "toolu_repro" || wire.Messages[2].Role != "user" || len(wire.Messages[2].Content) == 0 {
				t.Error("missing public assistant tool call/result pair")
				break
			}
			blocks := wire.Messages[2].Content
			if blocks[0].Type != "tool_result" || blocks[0].ToolUseID != "toolu_repro" || blocks[0].Content == nil || *blocks[0].Content == "" {
				t.Error("tool result must precede any arm-specific text and retain the tool ID")
			}
			if (e.Branch == ArmSilentControl && len(blocks) != 1) || (e.Branch != ArmSilentControl && (len(blocks) != 2 || blocks[1].Type != "text" || blocks[1].Text == nil || !strings.HasPrefix(*blocks[1].Text, "[cognitive_hint:"))) {
				t.Errorf("unexpected fork history for %s", e.Branch)
			}
		}
		fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Fixture done"}]`, stage1FixtureUsage))
	}))
	defer server.Close()
	p, _, path := stage1NativeFixture(t, server)
	ledgerPath = path
	close(ledgerReady)
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{CorpusRoot: root, Proxy: p, WorkRootDir: t.TempDir(), Budget: DefaultStage1BudgetSpec()})
	if err != nil || report.CompletionErr() != nil || report.TotalTasksAttempted != 20 || report.TotalEligibleForks != 1 || branches.Load() != 3 {
		t.Fatalf("fixture E2E: err=%v completion=%v attempted=%d eligible=%d branches=%d status=%s reason=%s", err, report.CompletionErr(), report.TotalTasksAttempted, report.TotalEligibleForks, branches.Load(), report.RunStatus, report.ProxyHaltReason)
	}
	settled, err := readProxyState(path)
	modelCfgJSON, _ := json.Marshal(report.ModelConfig)
	if err != nil || hits.Load() != 23 || settled.TotalForwarded != 23 || settled.TotalTokens != 23*225 || report.ProxyMessagesInput == nil || *report.ProxyMessagesInput != (MessagesInputTotals{Uncached: 23 * 100, CacheRead: 23 * 70, CacheWrite: 23 * 30, NonCacheReadInput: 23 * (100 + 30)}) || report.ProxyTotalCompletionTok != 23*25 || report.ProxyTotalTokens != settled.TotalTokens || !report.AllCrossArmIsolated || report.AllowPaidNetwork || report.ActualCostStatus != ActualCostUnknown || report.SupplierBillCapVerified || report.ModelConfig.Model != haikuPreflightModel || !report.ModelConfig.TemperatureOmitted || bytes.Contains(modelCfgJSON, []byte(`"temperature":`)) || !bytes.Contains(modelCfgJSON, []byte(`"provider_default_omitted"`)) || report.ProviderMode != haikuFixtureMode || report.ManifestFilesVerified != 123 {
		t.Fatalf("fixture report/ledger mismatch: err=%v hits=%d ledger=%d report tokens=%d input=%+v modelCfg=%s", err, hits.Load(), settled.TotalForwarded, report.ProxyTotalTokens, report.ProxyMessagesInput, modelCfgJSON)
	}
}

func TestStage1HaikuOfflineStopsWithoutReplay(t *testing.T) {
	const final = `[{"type":"text","text":"Fixture done"}]`
	for _, tc := range []struct {
		name         string
		code         int
		body         string
		note, status string
		observed     bool
	}{
		{"missing usage", 200, stage1NativeResponse("end_turn", final, "null"), "USAGE_MISSING_OR_INVALID", ledgerUncertain, false},
		{"invalid usage", 200, stage1NativeResponse("end_turn", final, `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":-1,"cache_creation_input_tokens":0}`), "USAGE_MISSING_OR_INVALID", ledgerUncertain, false},
		{"unknown usage counter", 200, stage1NativeResponse("end_turn", final, strings.Replace(stage1FixtureUsage, `"input_tokens":100`, `"input_tokens":100,"unknown_counter":7`, 1)), "USAGE_MISSING_OR_INVALID", ledgerUncertain, true},
		{"unknown usage label ignored, output overrun still stops", 200, stage1NativeResponse("end_turn", final, strings.Replace(stage1FixtureUsage, `"output_tokens":25`, `"output_tokens":2049,"unknown_label":true`, 1)), "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION", ledgerOverrun, true},
		{"output overrun", 200, stage1NativeResponse("end_turn", final, strings.Replace(stage1FixtureUsage, `"output_tokens":25`, `"output_tokens":2049`, 1)), "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION", ledgerOverrun, true},
		{"500 with usage", 500, stage1NativeResponse("end_turn", final, stage1FixtureUsage), "HAIKU_HTTP_BILLING_UNCONFIRMED", ledgerUncertain, true},
		{"429 with usage", 429, stage1NativeResponse("end_turn", final, stage1FixtureUsage), "HAIKU_HTTP_BILLING_UNCONFIRMED", ledgerUncertain, true},
		{"wrong model", 200, strings.Replace(stage1NativeResponse("end_turn", final, stage1FixtureUsage), haikuPreflightModel, haikuCanonicalModel, 1), "UPSTREAM_MODEL_MISMATCH", ledgerUncertain, true},
		{"private blocks", 200, stage1NativeResponse("end_turn", `[{"type":"thinking","thinking":"private-fixture-canary"}]`, stage1FixtureUsage), ErrProtocolViolation.Error(), ledgerUncertain, true},
		{"thinking billed despite disabled", 200, stage1NativeResponse("end_turn", final, strings.Replace(stage1FixtureUsage, `"output_tokens":25`, `"output_tokens":25,"output_tokens_details":{"thinking_tokens":5}`, 1)), "HAIKU_THINKING_NOT_DISABLED", ledgerUncertain, true},
		{"redirect", 307, stage1NativeResponse("end_turn", final, stage1FixtureUsage), "HAIKU_HTTP_BILLING_UNCONFIRMED", ledgerUncertain, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int64
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/redirect-target")
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			p, cfg, path := stage1NativeFixture(t, s)
			for i, want := range []int{502, 503} {
				res := sendStage1Fixture(t, p, fmt.Sprintf("fixture-%d", i))
				if res.Code != want || strings.Contains(res.Body.String(), "private-fixture-canary") {
					t.Fatalf("status=%d, want %d", res.Code, want)
				}
			}
			st, err := readProxyState(path)
			if err != nil || hits.Load() != 1 || !st.Halted || st.HaltReason != tc.note || st.TotalTokens != 0 || st.UncertainLockedTokens == 0 || len(st.Ledger) != 1 || st.Ledger[0].Status != tc.status || (st.Ledger[0].ObservedUsage != nil) != tc.observed || st.UncertainLockedCostPicos == 0 {
				t.Fatalf("unexpected stop: err=%v hits=%d reason=%s ledger=%+v", err, hits.Load(), st.HaltReason, st.Ledger)
			}
			if _, err := newStage1HaikuFixtureProxy(s.URL, s.Certificate(), path, cfg); !errors.Is(err, ErrExperimentExists) {
				t.Fatalf("recreate: %v", err)
			}
			cfg.Open = OpenResume
			if _, err := newStage1HaikuFixtureProxy(s.URL, s.Certificate(), path, cfg); !errors.Is(err, ErrUntrustedUpstream) {
				t.Fatalf("resume: %v", err)
			}
		})
	}
}

func sendStage1Fixture(t *testing.T, p *AdmissionProxy, id string) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := BuildOpenAIChatRequest(Stage1HaikuModelConfig(), []ObservableMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "synthetic"}}, StandardToolNames())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, mockChatRoute, bytes.NewReader(body))
	r.Header.Set("X-Request-ID", id)
	r.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/prefork/S1-01/s1")
	res := httptest.NewRecorder()
	p.ServeHTTP(res, r)
	return res
}

func TestStage1HaikuOfflinePaidFence(t *testing.T) {
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer server.Close()
	p, cfg, path := stage1NativeFixture(t, server)
	for _, endpoint := range []string{"https://example.invalid:443", "https://localhost:443", "https://127.0.0.1:18080", "http://127.0.0.1:443", server.URL + "/redirect", server.URL + "?a=b"} {
		if _, err := newStage1HaikuFixtureProxy(endpoint, server.Certificate(), path, cfg); !errors.Is(err, ErrUntrustedUpstream) {
			t.Errorf("endpoint not refused: %s: %v", endpoint, err)
		}
	}
	if _, err := NewAdmissionProxy(server.URL, path, cfg); !errors.Is(err, ErrUntrustedUpstream) {
		t.Fatalf("paid proxy: %v", err)
	}
	budget := DefaultStage1BudgetSpec()
	budget.AllowPaidNetwork = true
	if _, err := RunStage1PairedFork(context.Background(), ExecutorConfig{Proxy: p, Budget: budget}); !errors.Is(err, ErrPaidNetworkDisabled) || hits.Load() != 0 {
		t.Fatalf("paid run: err=%v hits=%d", err, hits.Load())
	}
}

func TestStage1HaikuOfflineNoDialIfReservationCannotPersist(t *testing.T) {
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer server.Close()
	p, _, _ := stage1NativeFixture(t, server)
	p.cfg.SyncHook = func(*os.File) error { return errors.New("synthetic fsync failure") }
	if res := sendStage1Fixture(t, p, "cannot-reserve"); res.Code != 503 || hits.Load() != 0 || !p.IsStopped() {
		t.Fatalf("reservation failure: status=%d hits=%d stopped=%v", res.Code, hits.Load(), p.IsStopped())
	}
}

func TestStage1HaikuOfflineNoMoreRequestsIfSettlementCannotPersist(t *testing.T) {
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Fixture done"}]`, stage1FixtureUsage))
	}))
	defer server.Close()
	p, cfg, path := stage1NativeFixture(t, server)
	p.cfg.SyncHook = func(f *os.File) error {
		if hits.Load() != 0 {
			return errors.New("synthetic settlement fsync failure")
		}
		return f.Sync()
	}
	if res := sendStage1Fixture(t, p, "cannot-settle"); res.Code != 503 || !p.IsStopped() {
		t.Fatalf("settlement failure: status=%d stopped=%v", res.Code, p.IsStopped())
	}
	if res := sendStage1Fixture(t, p, "next-request"); res.Code != 503 || hits.Load() != 1 {
		t.Fatalf("post-failure dispatch: status=%d hits=%d", res.Code, hits.Load())
	}
	st, err := readProxyState(path)
	if err != nil || st.InFlightReservedTokens == 0 || st.TotalTokens != 0 {
		t.Fatalf("durable pre-dispatch reservation lost: err=%v inFlight=%d settled=%d", err, st.InFlightReservedTokens, st.TotalTokens)
	}
	if _, err := os.Stat(path + ".pending"); err != nil {
		t.Fatalf("incomplete transaction guard absent: %v", err)
	}
	if _, err := newStage1HaikuFixtureProxy(server.URL, server.Certificate(), path, cfg); !errors.Is(err, ErrExperimentExists) {
		t.Fatalf("recreate after persistence failure: %v", err)
	}
}

func TestStage1HaikuOfflineMeteringStopEndsCohort(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(root)
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Fixture done"}]`, stage1FixtureUsage))
	}))
	defer server.Close()
	p, _, path := stage1NativeFixture(t, server)
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{CorpusRoot: root, Proxy: p, WorkRootDir: t.TempDir(), Budget: DefaultStage1BudgetSpec()})
	if err != nil {
		t.Fatal(err)
	}
	assertHaltedAfterFirstTask(t, report, specs, RunHaltProviderBillingUnconfirmed)
	st, err := readProxyState(path)
	if err != nil || hits.Load() != 1 || report.ProxyUnconfirmedRequests != 1 || report.ProxyTotalTokens != 0 || report.ProxyUncertainLockedTokens == 0 || report.ProxyUncertainLockedTokens != st.UncertainLockedTokens {
		t.Fatalf("report/ledger discrepancy: err=%v hits=%d unconfirmed=%d", err, hits.Load(), report.ProxyUnconfirmedRequests)
	}
}
