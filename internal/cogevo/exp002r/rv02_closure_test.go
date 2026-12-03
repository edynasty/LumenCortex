package exp002r

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestRV02_PairedReportOverrunAccountingConsistency verifies RV-02 on the exact Astra
// 1,000 cap / two 237 reservations / two 600 provider-reported overruns scenario, proving
// top-level PairedForkRunReport matches durable ProxyState without understating or double-counting.
func TestRV02_PairedReportOverrunAccountingConsistency(t *testing.T) {
	// Exact Astra 1000-cap / 2x237 reserve / 2x600 overrun -> settled=0, locked=474, observedOverrun=1200!
	entered, release := make(chan struct{}, 2), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":500,"completion_tokens":100,"total_tokens":600}}`)
	}))
	defer up.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	statePath := filepath.Join(t.TempDir(), "quota.json")
	cfg := ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 8, MaxTokens: 1000, MaxTokensPerBranch: 1000,
		MaxCostUSD: 15.0, WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency: 2, RequestTimeout: 2 * time.Second, AllowedModel: FixedModelID,
	}
	proxy, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := quotaSmall // 105 bytes + 32 framing + 100 max_tokens = 237 reserved!
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, id := range []string{"rv02-a", "rv02-b"} {
		wg.Add(1)
		go func(reqID string) {
			defer wg.Done()
			codes <- quotaPost(proxy, reqID, mockChatRoute, quotaTag, body).Code
		}(id)
	}
	<-entered
	<-entered
	close(release)
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusBadGateway {
			t.Fatalf("expected 502 overrun, got %d", c)
		}
	}

	// Reload persisted proxy to prove durability across restart, then build PairedForkRunReport summary!
	reloaded, err := NewLoopbackMockAdmissionProxy(up.URL, statePath, cfg)
	if err != nil {
		t.Fatalf("reload halted proxy: %v", err)
	}
	proxySrv := httptest.NewServer(reloaded)
	defer proxySrv.Close()

	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot:     locateStage1CorpusRoot(t),
		ProxyBaseURL:   proxySrv.URL,
		Proxy:          reloaded,
		WorkRootDir:    filepath.Join(t.TempDir(), "tasks"),
		Budget:         DefaultStage1BudgetSpec(),
		RandomSeed:     20261203,
		FixedTimestamp: "2026-12-03T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("RunStage1PairedFork on halted proxy: %v", err)
	}
	snap := reloaded.StateSnapshot()
	if !snap.Halted || snap.TotalTokens != 0 || snap.UncertainLockedTokens != 474 {
		t.Fatalf("unexpected durable proxy state: %+v", snap)
	}
	// RV-02 assertions on PairedForkRunReport:
	if !report.ProxyHalted {
		t.Fatalf("RV-02: report.ProxyHalted must be true")
	}
	if report.ProxyHaltReason != "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION" {
		t.Fatalf("RV-02: report.ProxyHaltReason=%q want UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION", report.ProxyHaltReason)
	}
	if report.ProxyTotalTokens != 0 {
		t.Fatalf("RV-02: settled ProxyTotalTokens=%d want 0 (must not mix overrun into settled)", report.ProxyTotalTokens)
	}
	if report.ProxyUncertainLockedTokens != 474 {
		t.Fatalf("RV-02: report.ProxyUncertainLockedTokens=%d want 474", report.ProxyUncertainLockedTokens)
	}
	if report.ProxyUncertainLockedCostUSD <= 0 {
		t.Fatalf("RV-02: report.ProxyUncertainLockedCostUSD=%.8f want > 0", report.ProxyUncertainLockedCostUSD)
	}
	if report.ProxyObservedOverrunTokens != 1200 {
		t.Fatalf("RV-02: report.ProxyObservedOverrunTokens=%d want 1200", report.ProxyObservedOverrunTokens)
	}
	if report.ActualCostStatus != ActualCostUnknown || report.SupplierBillCapVerified {
		t.Fatalf("RV-02: supplier billing status violated: status=%s verified=%v", report.ActualCostStatus, report.SupplierBillCapVerified)
	}
	_ = fmt.Sprintf("RV02_OK settled=%d locked=%d overrun=%d", report.ProxyTotalTokens, report.ProxyUncertainLockedTokens, report.ProxyObservedOverrunTokens)
}
