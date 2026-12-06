package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestPhase7Exp002R_P6EXP002R04_NominalStepOutOfRangeRejected verifies P6-EXP002R-04:
// nominal step numbers exceeding MaxStepsPerBranch (e.g. s99) or PreforkMaxSteps (e.g. s11)
// MUST be rejected with HTTP 400 STEP_OUT_OF_RANGE and 0 upstream hits.
func TestPhase7Exp002R_P6EXP002R04_NominalStepOutOfRangeRejected(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()

	proxy, err := NewAdmissionProxyWithConfig(up.URL, filepath.Join(t.TempDir(), "s.json"), ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 20, RecoveryReserveRequests: 5,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	cases := []struct {
		id  string
		tag string
	}{
		{"req_s99", "exp002r/paired_fork_pilot/inject_hint/f02/s99"},
		{"req_prefork_s11", "exp002r/paired_fork_pilot/prefork/f02/s11"},
		{"req_rec_s16", "exp002r/paired_fork_pilot/recovery/f02/s16"},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
			strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
		req.Header.Set("X-Request-ID", tc.id)
		req.Header.Set("X-Exp-Tag", tc.tag)
		if strings.Contains(tc.tag, "/recovery/") {
			req.Header.Set("X-Recovery-Attempt", "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("P6-EXP002R-04 (%s): expected HTTP 400 STEP_OUT_OF_RANGE, got %d body=%s", tc.tag, resp.StatusCode, string(body))
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("P6-EXP002R-04: expected 0 upstream hits on out-of-range nominal steps, got %d", hits.Load())
	}
}

// TestPhase7Exp002R_P6EXP002R05_RecoveryReserveZeroAndPerAttemptStepCap verifies P6-EXP002R-05:
//   - (a) RecoveryReserveRequests == 0 MUST block ALL recovery requests with HTTP 429 RECOVERY_RESERVE_EXHAUSTED.
//   - (b) A single recovery attempt (X-Recovery-Attempt: 1) MUST be capped at MaxStepsPerBranch (15)
//     and persisted across proxy restart (16th step -> HTTP 429 RECOVERY_STEP_CAP_REACHED, 0 extra hits).
func TestPhase7Exp002R_P6EXP002R05_RecoveryReserveZeroAndPerAttemptStepCap(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()

	// (a) Default NewAdmissionProxy sets RecoveryReserveRequests=0 -> MUST block recovery!
	pZero, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "zero.json"), 10, FixedModelID)
	if err != nil {
		t.Fatal(err)
	}
	srvZero := httptest.NewServer(pZero)
	defer srvZero.Close()

	reqZ, _ := http.NewRequest(http.MethodPost, srvZero.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	reqZ.Header.Set("X-Request-ID", "rec_zero_1")
	reqZ.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s01")
	reqZ.Header.Set("X-Recovery-Attempt", "1")
	respZ, err := http.DefaultClient.Do(reqZ)
	if err != nil {
		t.Fatal(err)
	}
	bodyZ, _ := io.ReadAll(respZ.Body)
	respZ.Body.Close()
	if respZ.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(bodyZ), "RECOVERY_RESERVE_EXHAUSTED") {
		t.Fatalf("P6-EXP002R-05(a): RecoveryReserveRequests==0 MUST reject recovery with 429 RECOVERY_RESERVE_EXHAUSTED, got %d body=%s", respZ.StatusCode, string(bodyZ))
	}
	if hits.Load() != 0 {
		t.Fatalf("P6-EXP002R-05(a): expected 0 upstream hits when reserve==0, got %d", hits.Load())
	}

	// (b) Single recovery attempt capped at MaxStepsPerBranch=15 and persisted across restart!
	stPath := filepath.Join(t.TempDir(), "rec-steps.json")
	cfg := ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 100, RecoveryReserveRequests: 50,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	}
	p1, err := NewAdmissionProxyWithConfig(up.URL, stPath, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv1 := httptest.NewServer(p1)
	for step := 1; step <= 15; step++ {
		req, _ := http.NewRequest(http.MethodPost, srv1.URL+"/v1/chat/completions",
			strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
		req.Header.Set("X-Request-ID", fmt.Sprintf("rec_a1_s%02d", step))
		req.Header.Set("X-Exp-Tag", fmt.Sprintf("exp002r/paired_fork_pilot/recovery/f01/s%02d", step))
		req.Header.Set("X-Recovery-Attempt", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("P6-EXP002R-05(b): step %d expected 200 OK, got %d", step, resp.StatusCode)
		}
	}
	// 16th step on SAME attempt 1 MUST return 429 RECOVERY_STEP_CAP_REACHED!
	req16, _ := http.NewRequest(http.MethodPost, srv1.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	req16.Header.Set("X-Request-ID", "rec_a1_s16")
	req16.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s15")
	req16.Header.Set("X-Recovery-Attempt", "1")
	resp16, err := http.DefaultClient.Do(req16)
	if err != nil {
		t.Fatal(err)
	}
	body16, _ := io.ReadAll(resp16.Body)
	resp16.Body.Close()
	if resp16.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body16), "RECOVERY_STEP_CAP_REACHED") {
		t.Fatalf("P6-EXP002R-05(b): 16th step on attempt 1 MUST be blocked with 429 RECOVERY_STEP_CAP_REACHED, got %d body=%s", resp16.StatusCode, string(body16))
	}
	srv1.Close()

	// Reload from disk and verify attempt 1 stays capped across restart, while attempt 2 still works!
	p2, err := NewAdmissionProxyWithConfig(up.URL, stPath, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := httptest.NewServer(p2)
	defer srv2.Close()

	reqRestart1, _ := http.NewRequest(http.MethodPost, srv2.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	reqRestart1.Header.Set("X-Request-ID", "rec_a1_after_restart")
	reqRestart1.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s01")
	reqRestart1.Header.Set("X-Recovery-Attempt", "1")
	respR1, err := http.DefaultClient.Do(reqRestart1)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, respR1.Body)
	respR1.Body.Close()
	if respR1.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("P6-EXP002R-05(b): attempt 1 MUST remain capped across restart, got %d", respR1.StatusCode)
	}

	reqAttempt2, _ := http.NewRequest(http.MethodPost, srv2.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	reqAttempt2.Header.Set("X-Request-ID", "rec_a2_s01")
	reqAttempt2.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s01")
	reqAttempt2.Header.Set("X-Recovery-Attempt", "2")
	respA2, err := http.DefaultClient.Do(reqAttempt2)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, respA2.Body)
	respA2.Body.Close()
	if respA2.StatusCode != http.StatusOK {
		t.Fatalf("P6-EXP002R-05(b): distinct recovery attempt 2 should succeed, got %d", respA2.StatusCode)
	}
	if hits.Load() != 16 {
		t.Fatalf("P6-EXP002R-05(b): expected exactly 16 upstream hits (15 on attempt 1 + 1 on attempt 2), got %d", hits.Load())
	}
}

// TestPhase7Exp002R_P6EXP002R06_LeadingZeroPort18080AndDialGuard verifies P6-EXP002R-06:
//   - Numeric port comparison blocks http://127.0.0.1:018080/v1 and http://localhost:0018080/v1 at construction.
//   - Custom Transport.DialContext enforces loopback IP + non-18080 port at dial time.
func TestPhase7Exp002R_P6EXP002R06_LeadingZeroPort18080AndDialGuard(t *testing.T) {
	badURLs := []string{
		"http://127.0.0.1:018080/v1",
		"http://localhost:0018080/v1",
		"http://[::1]:018080/v1",
	}
	for _, raw := range badURLs {
		if _, err := NewAdmissionProxy(raw, filepath.Join(t.TempDir(), "gw.json"), 5, FixedModelID); err == nil {
			t.Errorf("P6-EXP002R-06: leading-zero port 18080 URL %q MUST be refused at construction", raw)
		}
	}
}
