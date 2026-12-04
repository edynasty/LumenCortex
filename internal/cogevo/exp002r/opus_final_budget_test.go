package exp002r

// Opus final acceptance, slice BUDGET. Independent counterexamples against the
// AdmissionProxy quota/ledger/report path. Red tests assert the correct
// behaviour and are expected to FAIL on the frozen candidate dc4d48ee.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Top-level key order deliberately differs from other suites; the canonical
// form re-sorts keys, so the reservation is 105 wire bytes + 32 + 100 = 237.
const opusBBody = `{"stream":false,"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":""}],"max_tokens":100}`
const opusBTag = "exp002r/paired_fork_pilot/prefork/opusb/s1"

// Independent picos arithmetic: $0.56/1M = 560,000 pUSD/token, $0.84/1M = 840,000 pUSD/token.
const (
	opusBInPicos   = 560_000
	opusBOutPicos  = 840_000
	opusBResTokens = 237
	opusBResPicos  = 137*opusBInPicos + 100*opusBOutPicos // 160,720,000
)

func opusBCfg() ProxyConfig {
	return ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 8, MaxTokens: 1000, MaxTokensPerBranch: 1000,
		MaxCostUSD: 15, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, RequestTimeout: 2 * time.Second, AllowedModel: FixedModelID,
	}
}

func opusBUsage(prompt, completion int) string {
	return fmt.Sprintf(`{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`,
		prompt, completion, prompt+completion)
}

func opusBPost(p *AdmissionProxy, ctx context.Context, id, tag, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, mockChatRoute, strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("X-Request-ID", id)
	r.Header.Set("X-Exp-Tag", tag)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

// opusBUpstream answers every request with a fixed status/body and counts hits.
func opusBUpstream(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(up.Close)
	return up, &hits
}

func opusBOpen(t *testing.T, url, path string, cfg ProxyConfig) *AdmissionProxy {
	t.Helper()
	p, err := NewLoopbackMockAdmissionProxy(url, path, cfg)
	if err != nil {
		t.Fatalf("open proxy: %v", err)
	}
	return p
}

func opusBDisk(t *testing.T, path string) ProxyState {
	t.Helper()
	s, err := readProxyState(path)
	if err != nil {
		t.Fatalf("read durable ledger: %v", err)
	}
	return s
}

func opusBPartitions(t *testing.T, s ProxyState) {
	t.Helper()
	tok := s.TotalTokens + s.InFlightReservedTokens + s.UncertainLockedTokens
	cost := s.SettledEstCostPicos + s.InFlightReservedCostPicos + s.UncertainLockedCostPicos
	if tok < 0 || tok > s.MaxTokens || cost < 0 || cost > s.MaxCostPicos || s.TotalForwarded > s.MaxRequests {
		t.Fatalf("partition exceeded cap: tok=%d/%d cost=%d/%d req=%d/%d", tok, s.MaxTokens, cost, s.MaxCostPicos, s.TotalForwarded, s.MaxRequests)
	}
}

// Item 2: RV-02 reproduced independently: own body, own barrier, own tariff
// arithmetic, report compared field by field with the on-disk ledger.
func TestOpusFinalBudget_Holds_RV02ReportEqualsDurableLedger(t *testing.T) {
	var hits atomic.Int64
	entered, release := make(chan struct{}, 2), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, opusBUsage(500, 100))
	}))
	defer up.Close()
	path := filepath.Join(t.TempDir(), "ledger.json")
	cfg := opusBCfg()
	p := opusBOpen(t, up.URL, path, cfg)

	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"opus-rv02-1", "opus-rv02-2"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			codes <- opusBPost(p, context.Background(), id, opusBTag, opusBBody).Code
		}(id)
	}
	<-entered
	<-entered
	// Both reservations are durable before either response exists.
	mid := opusBDisk(t, path)
	if mid.InFlightReservedTokens != 2*opusBResTokens || mid.InFlightReservedCostPicos != 2*opusBResPicos {
		t.Fatalf("in-flight reservations not durable before upstream response: tok=%d picos=%d", mid.InFlightReservedTokens, mid.InFlightReservedCostPicos)
	}
	close(release)
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusBadGateway {
			t.Fatalf("overrun response code %d, want 502", c)
		}
	}
	// A third request after the halt must not dial.
	if c := opusBPost(p, context.Background(), "opus-rv02-3", opusBTag, opusBBody).Code; c != http.StatusServiceUnavailable || hits.Load() != 2 {
		t.Fatalf("post-halt request code=%d hits=%d", c, hits.Load())
	}

	reloaded := opusBOpen(t, up.URL, path, cfg)
	srv := httptest.NewServer(reloaded)
	defer srv.Close()
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot: locateStage1CorpusRoot(t), ProxyBaseURL: srv.URL, Proxy: reloaded,
		WorkRootDir: filepath.Join(t.TempDir(), "tasks"), Budget: DefaultStage1BudgetSpec(),
		RandomSeed: 20261203, FixedTimestamp: "2026-12-03T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	disk := opusBDisk(t, path)
	opusBPartitions(t, disk)

	var observedTok, observedPicos int64
	for _, e := range disk.Ledger {
		if e.Status != ledgerOverrun || e.ObservedUsage == nil || e.ObservedUsage.Total != 600 || e.ReservedTokens != opusBResTokens ||
			e.ReservedCostPicos != opusBResPicos || e.ObservedCostPicos == nil || *e.ObservedCostPicos != 500*opusBInPicos+100*opusBOutPicos ||
			e.TotalTokens != 0 || e.SettledEstCostPicos != 0 {
			t.Fatalf("unexpected durable entry: %+v", e)
		}
		observedTok += e.ObservedUsage.Total
		observedPicos += *e.ObservedCostPicos
	}
	wantLockedUSD := float64(2*opusBResPicos) / 1e12
	checks := []struct {
		name      string
		got, want any
	}{
		{"ledgerEntries", len(disk.Ledger), 2},
		{"halted", report.ProxyHalted, true},
		{"halted==disk", report.ProxyHalted, disk.Halted},
		{"haltReason==disk", report.ProxyHaltReason, disk.HaltReason},
		{"settledTokens", report.ProxyTotalTokens, int64(0)},
		{"settledTokens==disk", report.ProxyTotalTokens, disk.TotalTokens},
		{"settledUSD", report.ProxySettledEstCostUSD, 0.0},
		{"settledUSD==disk", report.ProxySettledEstCostUSD, disk.SettledEstCostUSD},
		{"locked", report.ProxyUncertainLockedTokens, int64(474)},
		{"locked==disk", report.ProxyUncertainLockedTokens, disk.UncertainLockedTokens},
		{"lockedPicos", disk.UncertainLockedCostPicos, int64(2 * opusBResPicos)},
		{"lockedUSD==disk", report.ProxyUncertainLockedCostUSD, disk.UncertainLockedCostUSD},
		{"overrun", report.ProxyObservedOverrunTokens, int64(1200)},
		{"overrun==diskSum", report.ProxyObservedOverrunTokens, observedTok},
		{"requests==disk", report.ProxyTotalRequests, disk.TotalForwarded},
		{"inFlightDisk", disk.InFlightReservedTokens, int64(0)},
		{"actualCost", report.ActualCostStatus, ActualCostUnknown},
		{"supplierCap", report.SupplierBillCapVerified, false},
		{"meter==disk", report.MeterContract, disk.Meter},
		{"tasksAttempted", report.TotalTasksAttempted, 0},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %v want %v", c.name, c.got, c.want)
		}
	}
	if math.Abs(report.ProxyUncertainLockedCostUSD-wantLockedUSD) > 1e-18 {
		t.Errorf("locked USD %.12f not from 0.56/0.84 tariff (want %.12f)", report.ProxyUncertainLockedCostUSD, wantLockedUSD)
	}
	t.Logf("RV02 settled=%d locked=%d lockedUSD=%.8f overrunTok=%d overrunLocalTariffPicos=%d (not exported in report) halt=%s",
		report.ProxyTotalTokens, report.ProxyUncertainLockedTokens, report.ProxyUncertainLockedCostUSD, report.ProxyObservedOverrunTokens, observedPicos, report.ProxyHaltReason)
}

// Item 2 (stale snapshot): an overrun injected mid-run on the research path; the
// report must reflect the final durable ledger, including requests settled
// before the halt.
func TestOpusFinalBudget_Holds_ReportTakenAfterLastRequest(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	mp, err := NewMockProvider(root)
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		mp.ServeHTTP(rec, r)
		body := rec.Body.Bytes()
		if n.Add(1) == 5 && rec.Code == http.StatusOK {
			d := json.NewDecoder(bytes.NewReader(body))
			d.UseNumber()
			var obj map[string]any
			if d.Decode(&obj) == nil {
				u := obj["usage"].(map[string]any)
				prompt, _ := u["prompt_tokens"].(json.Number).Int64()
				u["completion_tokens"] = 70_000
				u["total_tokens"] = prompt + 70_000
				body, _ = json.Marshal(obj)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	}))
	defer up.Close()
	b := DefaultStage1BudgetSpec()
	path := filepath.Join(t.TempDir(), "ledger.json")
	p, err := NewLoopbackResearchMockAdmissionProxy(up.URL, path, ProxyConfig{
		Stage: b.Stage, MaxRequests: b.MaxRequests, PreforkMaxRequests: b.PreforkMaxRequests, BranchMaxRequests: b.BranchMaxRequests,
		MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests, MaxStepsPerBranch: b.MaxStepsPerBranch,
		PreforkMaxSteps: b.PreforkMaxSteps, MaxRecoveryRetries: b.MaxRecoveryRetries, MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch,
		MaxCostUSD: b.MaxCostUSD, WorstCaseInputUSDPer1M: b.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
		MaxConcurrency: b.MaxConcurrency, RequestTimeout: 30 * time.Second, AllowedModel: FixedModelID,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot: root, ProxyBaseURL: srv.URL, Proxy: p, WorkRootDir: filepath.Join(t.TempDir(), "tasks"),
		Budget: b, RandomSeed: 20261203, FixedTimestamp: "2026-12-03T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	disk := opusBDisk(t, path)
	opusBPartitions(t, disk)
	var overrun int64
	settled := 0
	for _, e := range disk.Ledger {
		switch e.Status {
		case ledgerOverrun:
			overrun += e.ObservedUsage.Total
		case ledgerCompleted:
			settled++
		}
	}
	if !disk.Halted || overrun == 0 || settled == 0 || disk.InFlightReservedTokens != 0 {
		t.Fatalf("fixture did not produce settled+overrun mid-run: halted=%v overrun=%d settled=%d", disk.Halted, overrun, settled)
	}
	if report.ProxyTotalRequests != disk.TotalForwarded || report.ProxyTotalTokens != disk.TotalTokens ||
		report.ProxyTotalPromptTokens != disk.TotalPromptTokens || report.ProxyTotalCachedTokens != disk.TotalCachedTokens ||
		report.ProxyTotalCompletionTok != disk.TotalCompletionTokens || report.ProxySettledEstCostUSD != disk.SettledEstCostUSD ||
		report.ProxyHalted != disk.Halted || report.ProxyHaltReason != disk.HaltReason ||
		report.ProxyUncertainLockedTokens != disk.UncertainLockedTokens || report.ProxyUncertainLockedCostUSD != disk.UncertainLockedCostUSD ||
		report.ProxyObservedOverrunTokens != overrun || report.ActualCostStatus != ActualCostUnknown || report.SupplierBillCapVerified {
		t.Fatalf("report diverges from final durable ledger:\nreport=%+v\ndisk settled=%d locked=%d overrun=%d fwd=%d",
			report, disk.TotalTokens, disk.UncertainLockedTokens, overrun, disk.TotalForwarded)
	}
	if disk.SettledEstCostPicos != disk.TotalPromptTokens*opusBInPicos+disk.TotalCompletionTokens*opusBOutPicos {
		t.Fatalf("settled picos %d not on 0.56/0.84 tariff (cached charged at full input)", disk.SettledEstCostPicos)
	}
	t.Logf("mid-run overrun: fwd=%d settledEntries=%d settledTok=%d lockedTok=%d overrunTok=%d tasks=%d halt=%s",
		disk.TotalForwarded, settled, disk.TotalTokens, disk.UncertainLockedTokens, overrun, report.TotalTasksAttempted, disk.HaltReason)
}

// Item 1 + 4: each cap independently binds under N concurrent requests while the
// other caps have slack; never over-admit; denials happen pre-dial.
func TestOpusFinalBudget_Holds_IndependentCapsUnderConcurrency(t *testing.T) {
	cases := []struct {
		name   string
		mut    func(*ProxyConfig)
		sameBr bool
		admit  int
		reason string
	}{
		{"tokens", func(c *ProxyConfig) { c.MaxRequests = 100; c.MaxTokens = 1000; c.MaxTokensPerBranch = 100_000 }, false, 4, "TOKEN_BUDGET_EXHAUSTED"},
		{"cost", func(c *ProxyConfig) {
			c.MaxRequests = 100
			c.MaxTokens = 100_000
			c.MaxTokensPerBranch = 100_000
			c.MaxCostUSD = 0.0005
		}, false, 3, "COST_BUDGET_EXHAUSTED"},
		{"requests", func(c *ProxyConfig) { c.MaxRequests = 2; c.MaxTokens = 100_000; c.MaxTokensPerBranch = 100_000 }, false, 2, "REQUEST_BUDGET_EXHAUSTED"},
		{"branchTokens", func(c *ProxyConfig) { c.MaxRequests = 100; c.MaxTokens = 100_000; c.MaxTokensPerBranch = 500 }, true, 2, "BRANCH_TOKEN_BUDGET_EXHAUSTED"},
		{"normalReserve", func(c *ProxyConfig) {
			c.MaxRequests = 10
			c.RecoveryReserveRequests = 7
			c.MaxTokens = 100_000
			c.MaxTokensPerBranch = 100_000
		}, false, 3, "NORMAL_BUDGET_EXHAUSTED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Usage equals the full reservation, so admitted count is interleaving-independent.
			up, hits := opusBUpstream(t, 200, opusBUsage(137, 100))
			cfg := opusBCfg()
			tc.mut(&cfg)
			path := filepath.Join(t.TempDir(), "ledger.json")
			p := opusBOpen(t, up.URL, path, cfg)
			const N = 24
			var ok, denied atomic.Int64
			var wg sync.WaitGroup
			for i := range N {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					tag := fmt.Sprintf("exp002r/paired_fork_pilot/prefork/t%02d/s1", i)
					if tc.sameBr {
						tag = opusBTag
					}
					w := opusBPost(p, context.Background(), fmt.Sprintf("cap-%d", i), tag, opusBBody)
					switch {
					case w.Code == 200:
						ok.Add(1)
					case w.Code == 429 && strings.Contains(w.Body.String(), tc.reason):
						denied.Add(1)
					case w.Code == 429 && tc.sameBr && strings.Contains(w.Body.String(), "BRANCH_STEP_CAP_REACHED"):
						denied.Add(1)
					default:
						t.Errorf("unexpected %d %s", w.Code, w.Body.String())
					}
				}(i)
			}
			wg.Wait()
			disk := opusBDisk(t, path)
			opusBPartitions(t, disk)
			if ok.Load() != int64(tc.admit) || denied.Load() != N-int64(tc.admit) || hits.Load() != int64(tc.admit) || disk.TotalForwarded != tc.admit {
				t.Fatalf("admitted=%d denied=%d hits=%d fwd=%d want admit=%d", ok.Load(), denied.Load(), hits.Load(), disk.TotalForwarded, tc.admit)
			}
			if disk.Halted {
				t.Fatalf("cap denial must not halt: %s", disk.HaltReason)
			}
		})
	}
}

// Item 4: state on disk while a request is in flight; a restart must not
// release the reservation as zero (it fails closed until resolved).
func TestOpusFinalBudget_Holds_CrashWithInFlightReservationFailsClosed(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, opusBUsage(100, 50))
	}))
	defer up.Close()
	path := filepath.Join(t.TempDir(), "ledger.json")
	cfg := opusBCfg()
	p := opusBOpen(t, up.URL, path, cfg)
	done := make(chan int)
	go func() { done <- opusBPost(p, context.Background(), "inflight", opusBTag, opusBBody).Code }()
	<-entered
	disk := opusBDisk(t, path)
	if len(disk.Ledger) != 1 || disk.Ledger[0].Status != ledgerInFlight || disk.InFlightReservedTokens != opusBResTokens {
		t.Fatalf("reservation not durable before upstream: %+v", disk.Ledger)
	}
	// "Crash": a fresh process sees exactly this image.
	crashDir := t.TempDir()
	raw, _ := os.ReadFile(path)
	crashPath := filepath.Join(crashDir, "ledger.json")
	if err := os.WriteFile(crashPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, crashPath, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("restart with in-flight reservation must fail closed, got %v", err)
	}
	// Same-path second attach while the first proxy is live also fails closed.
	if _, err := NewLoopbackMockAdmissionProxy(up.URL, path, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("concurrent attach must fail closed, got %v", err)
	}
	close(release)
	if c := <-done; c != 200 {
		t.Fatalf("original request code %d", c)
	}
}

// Item 4: unconfirmed requests (timeout, connection drop after send, client
// cancel) lock the full reservation, halt durably, and never settle as zero.
func TestOpusFinalBudget_Holds_UnconfirmedRequestsLockAndHalt(t *testing.T) {
	type fixture struct {
		name    string
		handler http.HandlerFunc
		cancel  bool
		code    int
		note    string
	}
	fixtures := []fixture{
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}, false, http.StatusGatewayTimeout, "TIMEOUT_BILLING_UNCONFIRMED"},
		{"connection_drop_after_send", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}, false, http.StatusBadGateway, "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED"},
		{"truncated_body", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Length", "500")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":1`)
			w.(http.Flusher).Flush()
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}, false, http.StatusBadGateway, "UPSTREAM_INCOMPLETE_RESPONSE"},
		{"client_cancel_mid_request", nil, true, http.StatusBadGateway, "UPSTREAM_TRANSPORT_ERROR_BILLING_UNCONFIRMED"},
	}
	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			var hits atomic.Int64
			entered := make(chan struct{}, 1)
			h := f.handler
			if h == nil {
				h = func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					entered <- struct{}{}
					<-r.Context().Done()
				}
			}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); h(w, r) }))
			defer up.Close()
			cfg := opusBCfg()
			if f.name == "timeout" {
				cfg.RequestTimeout = 100 * time.Millisecond
			}
			path := filepath.Join(t.TempDir(), "ledger.json")
			p := opusBOpen(t, up.URL, path, cfg)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			codeCh := make(chan int, 1)
			go func() { codeCh <- opusBPost(p, ctx, "unconfirmed", opusBTag, opusBBody).Code }()
			if f.cancel {
				<-entered
				cancel()
			}
			code := <-codeCh
			reopened := opusBOpen(t, up.URL, path, cfg)
			disk := opusBDisk(t, path)
			e := disk.Ledger[0]
			if code != f.code || !disk.Halted || disk.HaltReason != f.note || e.Status != ledgerUncertain || e.ObservedUsage != nil ||
				disk.UncertainLockedTokens != opusBResTokens || disk.UncertainLockedCostPicos != opusBResPicos ||
				disk.TotalTokens != 0 || disk.InFlightReservedTokens != 0 || !reopened.IsStopped() || hits.Load() != 1 {
				t.Fatalf("code=%d halted=%v reason=%q status=%s locked=%d settled=%d hits=%d", code, disk.Halted, disk.HaltReason, e.Status,
					disk.UncertainLockedTokens, disk.TotalTokens, hits.Load())
			}
			if c := opusBPost(reopened, context.Background(), "after", opusBTag, opusBBody).Code; c != 503 || hits.Load() != 1 {
				t.Fatalf("post-restart request code=%d hits=%d", c, hits.Load())
			}
		})
	}
}

// Item 4: duplicate request IDs are rejected (sequential, concurrent, after restart), never double-counted.
func TestOpusFinalBudget_Holds_DuplicateRequestIDRejected(t *testing.T) {
	up, hits := opusBUpstream(t, 200, opusBUsage(100, 50))
	path := filepath.Join(t.TempDir(), "ledger.json")
	cfg := opusBCfg()
	p := opusBOpen(t, up.URL, path, cfg)
	if c := opusBPost(p, context.Background(), "dup", opusBTag, opusBBody).Code; c != 200 {
		t.Fatalf("first: %d", c)
	}
	if w := opusBPost(p, context.Background(), "dup", opusBTag, opusBBody); w.Code != 409 || !strings.Contains(w.Body.String(), "DUPLICATE_REQUEST_ID") {
		t.Fatalf("sequential duplicate: %d %s", w.Code, w.Body.String())
	}
	var c200, c409 atomic.Int64
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch opusBPost(p, context.Background(), "dup-conc", opusBTag, opusBBody).Code {
			case 200:
				c200.Add(1)
			case 409:
				c409.Add(1)
			}
		}()
	}
	wg.Wait()
	re := opusBOpen(t, up.URL, path, cfg)
	if c := opusBPost(re, context.Background(), "dup", opusBTag, opusBBody).Code; c != 409 {
		t.Fatalf("duplicate after restart: %d", c)
	}
	disk := opusBDisk(t, path)
	if c200.Load() != 1 || c409.Load() != 5 || hits.Load() != 2 || disk.TotalForwarded != 2 || disk.TotalTokens != 300 {
		t.Fatalf("200=%d 409=%d hits=%d fwd=%d tok=%d", c200.Load(), c409.Load(), hits.Load(), disk.TotalForwarded, disk.TotalTokens)
	}
}

// Item 4: error responses with/without usage and invalid 200 usage.
func TestOpusFinalBudget_Holds_ErrorAndInvalidUsageMatrix(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantCode   int
		halt       bool
		wantStatus string
		settledTok int64
	}{
		{"429_with_usage", 429, `{"error":"x","usage":{"prompt_tokens":40,"completion_tokens":0,"total_tokens":40}}`, 429, false, ledgerError, 40},
		{"503_with_usage", 503, `{"error":"x","usage":{"prompt_tokens":40,"completion_tokens":5}}`, 503, false, ledgerError, 45},
		{"503_usage_over_reservation", 503, `{"error":"x","usage":{"prompt_tokens":40,"completion_tokens":101}}`, 502, true, ledgerOverrun, 0},
		{"429_no_usage", 429, `{"error":"rate limited"}`, 502, true, ledgerUncertain, 0},
		{"500_empty_body", 500, ``, 502, true, ledgerUncertain, 0},
		{"200_missing_usage", 200, `{"model":"deepseek-v4.1-flash"}`, 502, true, ledgerUncertain, 0},
		{"200_float_usage", 200, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":1.5,"completion_tokens":1}}`, 502, true, ledgerUncertain, 0},
		{"200_negative_usage", 200, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":-1,"completion_tokens":1}}`, 502, true, ledgerUncertain, 0},
		{"200_total_only", 200, `{"model":"deepseek-v4.1-flash","usage":{"total_tokens":10}}`, 502, true, ledgerUncertain, 0},
		{"200_null_usage", 200, `{"model":"deepseek-v4.1-flash","usage":null}`, 502, true, ledgerUncertain, 0},
		{"200_wrong_model", 200, `{"model":"other","usage":{"prompt_tokens":1,"completion_tokens":1}}`, 502, true, ledgerUncertain, 0},
		{"200_string_usage", 200, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":"1","completion_tokens":1}}`, 502, true, ledgerUncertain, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up, hits := opusBUpstream(t, tc.status, tc.body)
			cfg := opusBCfg()
			path := filepath.Join(t.TempDir(), "ledger.json")
			p := opusBOpen(t, up.URL, path, cfg)
			code := opusBPost(p, context.Background(), "m", opusBTag, opusBBody).Code
			re := opusBOpen(t, up.URL, path, cfg)
			disk := opusBDisk(t, path)
			e := disk.Ledger[0]
			wantLocked := int64(0)
			if tc.halt {
				wantLocked = opusBResTokens
			}
			if code != tc.wantCode || disk.Halted != tc.halt || re.IsStopped() != tc.halt || e.Status != tc.wantStatus ||
				disk.TotalTokens != tc.settledTok || disk.UncertainLockedTokens != wantLocked || hits.Load() != 1 {
				t.Fatalf("code=%d halted=%v status=%s settled=%d locked=%d hits=%d", code, disk.Halted, e.Status, disk.TotalTokens, disk.UncertainLockedTokens, hits.Load())
			}
		})
	}
}

// Item 4: persistence failure before dial halts with zero upstream hits; a
// failure at finalize keeps the reservation locked; both survive restart as refusal.
func TestOpusFinalBudget_Holds_PersistenceFailureFailsClosed(t *testing.T) {
	for _, failAt := range []int64{1, 2} { // 1 = reserve publish, 2 = finalize publish
		t.Run(fmt.Sprint(failAt), func(t *testing.T) {
			up, hits := opusBUpstream(t, 200, opusBUsage(100, 50))
			var armed atomic.Bool
			var calls atomic.Int64
			cfg := opusBCfg()
			cfg.SyncHook = func(f *os.File) error {
				if armed.Load() && calls.Add(1) == failAt {
					return errors.New("injected fsync failure")
				}
				return f.Sync()
			}
			path := filepath.Join(t.TempDir(), "ledger.json")
			p := opusBOpen(t, up.URL, path, cfg)
			armed.Store(true)
			w := opusBPost(p, context.Background(), "persist", opusBTag, opusBBody)
			snap := p.StateSnapshot()
			wantHits, wantReason := int64(0), "PERSISTENCE_FAILED_CLOSED"
			if failAt == 2 {
				wantHits, wantReason = 1, "FINALIZE_PERSISTENCE_FAILED"
			}
			if w.Code != 503 || !strings.Contains(w.Body.String(), wantReason) || hits.Load() != wantHits || !p.IsStopped() ||
				snap.UncertainLockedTokens != opusBResTokens || snap.TotalTokens != 0 {
				t.Fatalf("code=%d body=%s hits=%d stopped=%v locked=%d settled=%d", w.Code, w.Body.String(), hits.Load(), p.IsStopped(), snap.UncertainLockedTokens, snap.TotalTokens)
			}
			if _, err := os.Stat(path + ".pending"); err != nil {
				t.Fatalf("restart guard missing: %v", err)
			}
			cfg.SyncHook = nil
			if _, err := NewLoopbackMockAdmissionProxy(up.URL, path, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
				t.Fatalf("restart after persistence failure must fail closed: %v", err)
			}
			if c := opusBPost(p, context.Background(), "persist-2", opusBTag, opusBBody).Code; c != 503 || hits.Load() != wantHits {
				t.Fatalf("live proxy continued after persistence failure: %d", c)
			}
		})
	}
}

// Item 4: on-disk tampering, truncation, leftover guard/tmp all fail closed on load.
func TestOpusFinalBudget_Holds_LedgerTamperFailsClosed(t *testing.T) {
	// Ledger with one settled entry (150 tokens) and one overrun-locked entry (durable halt).
	var n atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if n.Add(1) == 1 {
			_, _ = io.WriteString(w, opusBUsage(100, 50))
			return
		}
		_, _ = io.WriteString(w, opusBUsage(500, 100))
	}))
	defer up.Close()
	cfg := opusBCfg()
	base := filepath.Join(t.TempDir(), "ledger.json")
	p := opusBOpen(t, up.URL, base, cfg)
	if c := opusBPost(p, context.Background(), "ok", opusBTag, opusBBody).Code; c != 200 {
		t.Fatal(c)
	}
	if c := opusBPost(p, context.Background(), "overrun", opusBTag, opusBBody).Code; c != 502 || !p.IsStopped() {
		t.Fatal(c)
	}
	orig, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(mut func(*ProxyState)) []byte {
		var s ProxyState
		if err := json.Unmarshal(orig, &s); err != nil {
			t.Fatal(err)
		}
		mut(&s)
		sum, err := computeStateChecksum(s)
		if err != nil {
			t.Fatal(err)
		}
		s.StateChecksumSHA256 = sum
		raw, _ := json.Marshal(s)
		return raw
	}
	cases := []struct {
		name  string
		bytes []byte
		extra string // leftover sibling
	}{
		{"edited_number_stale_checksum", bytes.Replace(orig, []byte(`"totalTokens": 150`), []byte(`"totalTokens": 15`), 1), ""},
		{"unhalt_recomputed_checksum", rewrite(func(s *ProxyState) { s.Halted, s.OwnerStopped, s.HaltReason = false, false, "" }), ""},
		{"lower_settled_recomputed_checksum", rewrite(func(s *ProxyState) { s.TotalTokens, s.SettledEstCostPicos = 0, 0 }), ""},
		{"release_locked_recomputed_checksum", rewrite(func(s *ProxyState) { s.UncertainLockedTokens, s.UncertainLockedCostPicos = 0, 0 }), ""},
		{"relabel_overrun_completed_recomputed_checksum", rewrite(func(s *ProxyState) { s.Ledger[1].Status = ledgerCompleted }), ""},
		{"drop_seen_request_id_recomputed_checksum", rewrite(func(s *ProxyState) { delete(s.SeenRequestIDs, "ok") }), ""},
		{"truncated", orig[:len(orig)/2], ""},
		{"empty", []byte{}, ""},
		{"guard_left_behind", orig, ".pending"},
		{"tmp_left_behind", orig, ".tmp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Equal(tc.bytes, orig) && tc.extra == "" {
				t.Fatal("mutation did not apply")
			}
			path := filepath.Join(t.TempDir(), "ledger.json")
			if err := os.WriteFile(path, tc.bytes, 0o600); err != nil {
				t.Fatal(err)
			}
			switch tc.extra {
			case ".pending":
				_ = os.Mkdir(path+".pending", 0o700)
			case ".tmp":
				_ = os.WriteFile(path+".tmp", nil, 0o600)
			}
			if _, err := NewLoopbackMockAdmissionProxy(up.URL, path, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
				t.Fatalf("tampered ledger accepted: %v", err)
			}
		})
	}
	// A higher cap written into the file is not an authority: config cap wins.
	raised := filepath.Join(t.TempDir(), "ledger.json")
	_ = os.WriteFile(raised, rewrite(func(s *ProxyState) { s.MaxTokens = 2000 }), 0o600)
	if rp := opusBOpen(t, up.URL, raised, cfg); rp.StateSnapshot().MaxTokens != cfg.MaxTokens || !rp.IsStopped() {
		t.Fatalf("file-raised cap became effective: %d", rp.StateSnapshot().MaxTokens)
	}
	// Control: untouched image reloads halted with the same partitions.
	path := filepath.Join(t.TempDir(), "ledger.json")
	_ = os.WriteFile(path, orig, 0o600)
	re := opusBOpen(t, up.URL, path, cfg)
	s := re.StateSnapshot()
	if !re.IsStopped() || s.TotalTokens != 150 || s.UncertainLockedTokens != opusBResTokens {
		t.Fatalf("restart after halt: stopped=%v settled=%d locked=%d", re.IsStopped(), s.TotalTokens, s.UncertainLockedTokens)
	}
	if c := opusBPost(re, context.Background(), "after-stop", opusBTag, opusBBody).Code; c != 503 || n.Load() != 2 {
		t.Fatalf("halted proxy admitted after restart: %d", c)
	}
	// Owner Stop() persists too.
	sp := filepath.Join(t.TempDir(), "stop.json")
	sproxy := opusBOpen(t, up.URL, sp, cfg)
	if err := sproxy.Stop("OWNER_STOP"); err != nil {
		t.Fatal(err)
	}
	if !opusBOpen(t, up.URL, sp, cfg).IsStopped() {
		t.Fatal("Stop() not durable")
	}
}

// Item 4 (deleted file): once a run has a durable ledger, deleting it must not
// silently grant a fresh budget and clear the halt for the same RunID.
func TestOpusFinalBudget_Red_DeletedLedgerSilentlyResetsBudget(t *testing.T) {
	up, hits := opusBUpstream(t, 200, opusBUsage(500, 100)) // overrun -> durable halt
	cfg := opusBCfg()
	cfg.RunID = "exp002r-opus-budget-run"
	path := filepath.Join(t.TempDir(), "ledger.json")
	p := opusBOpen(t, up.URL, path, cfg)
	if c := opusBPost(p, context.Background(), "halt-me", opusBTag, opusBBody).Code; c != 502 || !p.IsStopped() {
		t.Fatalf("setup: overrun did not halt (code %d)", c)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	re, err := NewLoopbackMockAdmissionProxy(up.URL, path, cfg)
	if err == nil {
		stopped, fwd := re.IsStopped(), re.StateSnapshot().TotalForwarded
		code := opusBPost(re, context.Background(), "after-delete", opusBTag, opusBBody).Code
		t.Fatalf("deleted ledger re-initialised a fresh budget for RunID %q: haltedAfterReopen=%v forwardedAfterReopen=%d nextRequestCode=%d upstreamHits=%d (2nd dial admitted)",
			cfg.RunID, stopped, fwd, code, hits.Load())
	}
}

// Item 5 + recovery: real upstreams are refused regardless of config; loopback
// constructors refuse every non-loopback/gateway form; recovery is 403 pre-dial.
func TestOpusFinalBudget_Holds_UntrustedUpstreamAndRecoveryRefused(t *testing.T) {
	dir := t.TempDir()
	for i, raw := range []string{"https://api.deepseek.com/v1", "http://127.0.0.1:1/v1/chat/completions", "http://127.0.0.1:18080", ""} {
		path := filepath.Join(dir, fmt.Sprintf("real-%d.json", i))
		cfg := opusBCfg()
		cfg.MaxCostUSD = 1e6
		cfg.MaxTokens = 1 << 40
		if p, err := NewAdmissionProxy(raw, path, cfg); p != nil || !errors.Is(err, ErrUntrustedUpstream) {
			t.Fatalf("NewAdmissionProxy(%q) = %v, %v", raw, p, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("NewAdmissionProxy touched the ledger for %q", raw)
		}
	}
	for i, raw := range []string{
		"https://api.deepseek.com/v1", "http://localhost:1234", "http://example.com:80", "https://127.0.0.1:1234",
		"http://10.0.0.1:80", "http://0.0.0.0:80", "http://127.0.0.1:18080", "http://127.0.0.1:018080",
		"http://u@127.0.0.1:1234", "http://127.1:1234", "http://127.0.0.1", "http://127.0.0.1:1234/other",
	} {
		path := filepath.Join(dir, fmt.Sprintf("mock-%d.json", i))
		if _, err := NewLoopbackMockAdmissionProxy(raw, path, opusBCfg()); err == nil {
			t.Fatalf("loopback fixture constructor accepted %q", raw)
		}
		if _, err := NewLoopbackResearchMockAdmissionProxy(raw, path, opusBCfg()); err == nil {
			t.Fatalf("research constructor accepted %q", raw)
		}
	}
	if _, err := NewInProcessMockAdmissionProxy(nil, filepath.Join(dir, "nil.json"), opusBCfg()); !errors.Is(err, ErrUntrustedUpstream) {
		t.Fatalf("nil in-process mock: %v", err)
	}
	cfg := opusBCfg()
	cfg.AllowedModel = "deepseek-chat"
	if _, err := NewLoopbackMockAdmissionProxy("http://127.0.0.1:1234", filepath.Join(dir, "model.json"), cfg); !errors.Is(err, ErrUntrustedUpstream) {
		t.Fatalf("other model: %v", err)
	}
	spec := DefaultStage1BudgetSpec()
	spec.AllowPaidNetwork = true
	if !errors.Is(spec.Validate(), ErrPaidNetworkDisabled) {
		t.Fatal("AllowPaidNetwork=true must fail Validate")
	}

	up, hits := opusBUpstream(t, 200, opusBUsage(100, 50))
	path := filepath.Join(dir, "recovery.json")
	p := opusBOpen(t, up.URL, path, opusBCfg())
	if w := opusBPost(p, context.Background(), "rec-1", "exp002r/paired_fork_pilot/recovery/opusb/s1", opusBBody); w.Code != 403 || !strings.Contains(w.Body.String(), "RECOVERY_DISABLED") {
		t.Fatalf("recovery tag: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodPost, mockChatRoute, strings.NewReader(opusBBody))
	r.Header.Set("X-Request-ID", "rec-2")
	r.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/inject_hint/opusb/s1")
	r.Header.Set("X-Recovery-Attempt", "1")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 || hits.Load() != 0 || p.StateSnapshot().TotalForwarded != 0 || p.StateSnapshot().RecoveryForwarded != 0 {
		t.Fatalf("recovery header: %d hits=%d", w.Code, hits.Load())
	}
}

// Item 6: under the frozen Stage 1 tariff the token cap binds before the $15
// local reservation threshold (max local reservation $10.08), so $15 is a
// non-binding local threshold, not a bill bound.
func TestOpusFinalBudget_Holds_LocalCostThresholdNonBindingUnderTokenCap(t *testing.T) {
	b := DefaultStage1BudgetSpec()
	tariff, err := newLocalTariff(b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M)
	if err != nil {
		t.Fatal(err)
	}
	worst := b.MaxTokens * max(tariff.input, tariff.output)
	if tariff.cap != 15*picosPerUSD || worst >= tariff.cap || worst != 10_080_000_000_000 {
		t.Fatalf("cap=%d worstTokenBoundCost=%d", tariff.cap, worst)
	}
	t.Logf("12M tokens at output rate = $%.2f < $15.00 local threshold", dollars(worst))
}
