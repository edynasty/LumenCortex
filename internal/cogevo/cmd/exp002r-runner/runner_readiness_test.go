package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestReadiness_P7EXP002R01_StateSnapshotDeepCopiesRecoveryAttemptSteps verifies Carbon P7-EXP002R-01:
// mutating RecoveryAttemptSteps on StateSnapshot() MUST NOT corrupt AdmissionProxy internal state.
func TestReadiness_P7EXP002R01_StateSnapshotDeepCopiesRecoveryAttemptSteps(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer up.Close()

	statePath := filepath.Join(t.TempDir(), "state.json")
	proxy, err := NewAdmissionProxyWithConfig(up.URL, statePath, ProxyConfig{
		Stage: "paired_fork_pilot", MaxRequests: 20, RecoveryReserveRequests: 5,
		MaxStepsPerBranch: 15, PreforkMaxSteps: 10, MaxRecoveryRetries: 2,
		MaxConcurrency: 2, RequestTimeout: 10 * time.Second,
		AllowedModel: FixedModelID, RejectLocalGatewayPort: true,
	})
	if err != nil {
		t.Fatalf("NewAdmissionProxyWithConfig: %v", err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q}`, FixedModelID)))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("X-Request-ID", "req-rec-snap-1")
	req.Header.Set("X-Exp-Tag", "exp002r/paired_fork_pilot/recovery/task_01/s1")
	req.Header.Set("X-Recovery-Attempt", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for recovery step 1, got %d: %s", resp.StatusCode, string(body))
	}

	snap := proxy.StateSnapshot()
	if len(snap.RecoveryAttemptSteps) != 1 {
		t.Fatalf("expected 1 RecoveryAttemptSteps entry, got %+v", snap.RecoveryAttemptSteps)
	}
	var key string
	for k := range snap.RecoveryAttemptSteps {
		key = k
	}
	// Mutate snapshot map maliciously!
	snap.RecoveryAttemptSteps[key] = 999
	snap.RecoveryAttemptSteps["injected"] = 42

	snap2 := proxy.StateSnapshot()
	if snap2.RecoveryAttemptSteps[key] != 1 {
		t.Fatalf("P7-EXP002R-01: mutating StateSnapshot().RecoveryAttemptSteps corrupted live proxy state: got %d, want 1", snap2.RecoveryAttemptSteps[key])
	}
	if _, leaked := snap2.RecoveryAttemptSteps["injected"]; leaked {
		t.Fatalf("P7-EXP002R-01: injected key leaked into live proxy RecoveryAttemptSteps")
	}
}
