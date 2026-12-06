package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPhase6Exp002R_P5LOOP10_ADM09_PersistFailClosedAndEmptyState(t *testing.T) {
	tmp := t.TempDir()

	// 1. Existing zero-byte state file MUST be rejected on startup (not silently reset to 0).
	emptyPath := filepath.Join(tmp, "empty-state.json")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdmissionProxy("http://127.0.0.1:19999", emptyPath, 5, FixedModelID); err == nil {
		t.Fatalf("ADM-09/P5-LOOP-10: zero-byte existing state file MUST fail startup rather than silently resetting count to 0")
	}

	// 2. Runtime persistence failure MUST fail closed (HTTP 503) BEFORE forwarding to upstream (0 upstream hits!).
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()

	roDir := filepath.Join(tmp, "state-dir")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(roDir, "proxy-state.json")
	proxy, err := NewAdmissionProxy(up.URL, statePath, 5, FixedModelID)
	if err != nil {
		t.Fatalf("NewAdmissionProxy: %v", err)
	}
	// Make state directory read-only so writing proxy-state.json.tmp fails at runtime!
	if err := os.Chmod(roDir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(roDir, 0o755)

	srv := httptest.NewServer(proxy)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	req.Header.Set("X-Request-ID", "req_persist_fail_1")
	req.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/inject_hint/f01/s01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable || hits.Load() != 0 {
		t.Fatalf("ADM-09/P5-LOOP-10: persist failure MUST fail closed with HTTP 503 and 0 upstream hits; got status=%d hits=%d",
			resp.StatusCode, hits.Load())
	}
}

func TestPhase6Exp002R_P5LOOP11_DuplicateAndCaseFoldedModelKeysRejected(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer up.Close()

	proxy, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "s.json"), 10, FixedModelID)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	bodies := []struct {
		name string
		body string
	}{
		{"dup_model_evil_first", fmt.Sprintf(`{"model":"claude-opus-4","model":%q}`, FixedModelID)},
		{"casefold_MODEL_shadow", fmt.Sprintf(`{"model":%q,"MODEL":"claude-opus-4"}`, FixedModelID)},
		{"uppercase_MODEL_only", fmt.Sprintf(`{"MODEL":%q}`, FixedModelID)},
	}
	for i, tc := range bodies {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(tc.body))
		req.Header.Set("X-Request-ID", fmt.Sprintf("req_dup_%d", i))
		req.Header.Set("X-Exp-Tag", fmt.Sprintf("exp002r/paired_fork_pilot/inject_hint/f01/s%02d", i+1))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("P5-LOOP-11 (%s): ambiguous/duplicate JSON model key MUST be rejected, got 200 OK", tc.name)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("P5-LOOP-11: expected 0 upstream hits on ambiguous JSON bodies, got %d", hits.Load())
	}
}

func TestPhase6Exp002R_ADM10_ADM11_P5LOOP12_UniqueIDTagValidationGateway18080AndBudgetBounds(t *testing.T) {
	// 1. P5-LOOP-12: Offline proxy MUST refuse local gateway port :18080!
	if _, err := NewAdmissionProxy("http://127.0.0.1:18080/v1", filepath.Join(t.TempDir(), "gw.json"), 5, FixedModelID); err == nil {
		t.Fatalf("P5-LOOP-12: offline runner MUST refuse local Sub2API gateway port :18080")
	}

	// 2. ADM-11: BudgetConfig.Validate MUST reject MaxConcurrency > 2 and TrialTimeoutSec != 900.
	badConc := DefaultPilotBudget()
	badConc.MaxConcurrency = 64
	if err := badConc.Validate(); err == nil {
		t.Fatalf("ADM-11: BudgetConfig.Validate MUST reject MaxConcurrency=64")
	}
	badTimeout := DefaultPilotBudget()
	badTimeout.TrialTimeoutSec = 1
	if err := badTimeout.Validate(); err == nil {
		t.Fatalf("ADM-11: BudgetConfig.Validate MUST reject TrialTimeoutSec=1")
	}

	// 3. ADM-10: Duplicate X-Request-ID and malformed X-Exp-Tag MUST be rejected before upstream!
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()

	proxy, err := NewAdmissionProxy(up.URL, filepath.Join(t.TempDir(), "u.json"), 10, FixedModelID)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	send := func(reqID, tag string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
			strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
		req.Header.Set("X-Request-ID", reqID)
		req.Header.Set("X-Exp-Tag", tag)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := send("req_bad_tag", "arbitrary_unstructured_tag"); code != http.StatusBadRequest {
		t.Fatalf("ADM-10: malformed X-Exp-Tag MUST be rejected with 400, got %d", code)
	}
	if code := send("req_dup_id", "exp002r/paired_fork_pilot/inject_hint/f01/s01"); code != http.StatusOK {
		t.Fatalf("expected first valid request 200, got %d", code)
	}
	if code := send("req_dup_id", "exp002r/paired_fork_pilot/inject_hint/f01/s02"); code != http.StatusConflict {
		t.Fatalf("ADM-10: duplicate X-Request-ID MUST be rejected with 409 Conflict, got %d", code)
	}
	if hits.Load() != 1 {
		t.Fatalf("ADM-10: expected exactly 1 upstream hit, got %d", hits.Load())
	}
}

func TestPhase6Exp002R_ADM21_SurvivesAmbientGitGPGSign(t *testing.T) {
	// Astra ADM-21: ambient GIT_CONFIG_GLOBAL with commit.gpgsign=true MUST NOT break offline dry-run!
	cfgPath := filepath.Join(t.TempDir(), "evil-gitconfig")
	if err := os.WriteFile(cfgPath, []byte("[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/gpg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfgPath)
	if _, err := RunPairedForkV1V2V3DryRun(); err != nil {
		t.Fatalf("ADM-21: RunPairedForkV1V2V3DryRun MUST isolate git config and survive ambient commit.gpgsign=true; err=%v", err)
	}
}

func TestPhase6Exp002R_P5LOOP08_ADM03_UnconditionalPowerAndFullStudySizing(t *testing.T) {
	// Pilot N=20 at discRate=0.30, pWin=0.75, alpha=0.05 -> ~0.0990 (engineering pilot only!)
	u20 := ExactUnconditionalPairedPower(20, 0.30, 0.75, 0.05)
	if math.Abs(u20.UnconditionalPower-0.0990) > 0.005 {
		t.Fatalf("ADM-03: unexpected N=20 unconditional power: got %.4f want ~0.0990", u20.UnconditionalPower)
	}
	// N=100 at discRate=0.30, pWin=0.75, alpha=0.05 -> ~0.7466 (< 0.80; proves P5-LOOP-08/ADM-03!)
	u100 := ExactUnconditionalPairedPower(100, 0.30, 0.75, 0.05)
	if math.Abs(u100.UnconditionalPower-0.7466) > 0.005 {
		t.Fatalf("P5-LOOP-08/ADM-03: unexpected N=100 unconditional power: got %.4f want ~0.7466", u100.UnconditionalPower)
	}
	// Phase 6 full study N=120 achieves >= 80% UNCONDITIONAL power at alpha=0.05 primary contrast!
	u120 := ExactUnconditionalPairedPower(120, 0.30, 0.75, 0.05)
	if u120.UnconditionalPower < 0.80 {
		t.Fatalf("P5-LOOP-08: expected N=120 unconditional power >= 0.80, got %.4f", u120.UnconditionalPower)
	}
	t.Logf("Unconditional power (disc=0.30, pWin=0.75): N=20=%.4f N=100=%.4f N=120=%.4f (alpha=0.025: %.4f)",
		u20.UnconditionalPower, u100.UnconditionalPower, u120.UnconditionalPower,
		ExactUnconditionalPairedPower(120, 0.30, 0.75, 0.025).UnconditionalPower)
}

func TestPhase6Exp002R_ADM05_ADM09_ADM12_StageMismatchBody413AuthToggleAndDeterministicOutput(t *testing.T) {
	tmp := t.TempDir()
	var seenAuth atomic.Value
	seenAuth.Store("")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()

	// 1. Stage mismatch on restart MUST be rejected (P5-LOOP-10 / ADM-09).
	stPath := filepath.Join(tmp, "stage-bound.json")
	if _, err := NewAdmissionProxyWithConfig(up.URL, stPath, ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 10, MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdmissionProxyWithConfig(up.URL, stPath, ProxyConfig{
		Stage: "paired_fork_full", MaxRequests: 10, MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	}); err == nil {
		t.Fatalf("P5-LOOP-10: proxy reload with mismatched Stage MUST be rejected")
	}

	// 2. ADM-12: Body > MaxRequestBodyBytes returns explicit 413 Request Entity Too Large;
	// ForwardAuthHeader=true forwards Authorization when explicitly enabled for authorized transport.
	authProxy, err := NewAdmissionProxyWithConfig(up.URL, filepath.Join(tmp, "auth.json"), ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 10, RecoveryReserveRequests: 2, MaxRecoveryRetries: 2,
		MaxConcurrency: 2, RequestTimeout: 30 * time.Second, AllowedModel: FixedModelID,
		ForwardAuthHeader: true, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(authProxy)
	defer srv.Close()

	huge := bytes.Repeat([]byte("a"), MaxRequestBodyBytes+10)
	reqHuge, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", bytes.NewReader(huge))
	reqHuge.Header.Set("X-Request-ID", "req_huge")
	reqHuge.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/inject_hint/f01/s01")
	respHuge, err := http.DefaultClient.Do(reqHuge)
	if err != nil {
		t.Fatal(err)
	}
	respHuge.Body.Close()
	if respHuge.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("ADM-12: expected HTTP 413 for oversized body, got %d", respHuge.StatusCode)
	}

	reqAuth, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	reqAuth.Header.Set("X-Request-ID", "req_auth_ok")
	reqAuth.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s01")
	reqAuth.Header.Set("X-Recovery-Attempt", "1")
	reqAuth.Header.Set("Authorization", "Bearer test-only-token")
	respAuth, err := http.DefaultClient.Do(reqAuth)
	if err != nil {
		t.Fatal(err)
	}
	respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK || seenAuth.Load().(string) != "Bearer test-only-token" {
		t.Fatalf("ADM-12: expected ForwardAuthHeader=true to pass Authorization, got code=%d auth=%q",
			respAuth.StatusCode, seenAuth.Load().(string))
	}
	// ADM-05: X-Recovery-Attempt=3 exceeds Owner max 2 -> rejected!
	reqRec3, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	reqRec3.Header.Set("X-Request-ID", "req_rec_3")
	reqRec3.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/f01/s02")
	reqRec3.Header.Set("X-Recovery-Attempt", "3")
	respRec3, err := http.DefaultClient.Do(reqRec3)
	if err != nil {
		t.Fatal(err)
	}
	respRec3.Body.Close()
	if respRec3.StatusCode != http.StatusBadRequest {
		t.Fatalf("ADM-05: X-Recovery-Attempt=3 (>2) MUST be rejected with 400, got %d", respRec3.StatusCode)
	}

	// 3. ADM-20: Fixed timestamp produces byte-identical deterministic JSON across reruns!
	rep1, err := buildDryRunReport("2026-12-03T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := buildDryRunReport("2026-12-03T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := json.Marshal(rep1)
	b2, _ := json.Marshal(rep2)
	if !bytes.Equal(b1, b2) {
		t.Fatalf("ADM-20: deterministic fixed-timestamp dry-run outputs differed!")
	}
}
