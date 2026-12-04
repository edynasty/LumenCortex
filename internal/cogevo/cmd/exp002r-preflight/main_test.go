package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

const cliCanary = "sk-CLI-CANARY-41d2-DO-NOT-LEAK"

func cliProvider(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if hits.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`)
			return
		}
		_, _ = io.WriteString(w, `{"model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"DONE"}}],"usage":{"prompt_tokens":150,"completion_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// cliFiles writes a loopback copy of the shipped config and a matching
// authorization record.
func cliFiles(t *testing.T, endpoint string) (cfgPath, authPath string) {
	t.Helper()
	raw, err := os.ReadFile("preflight-config.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := exp002r.LoadProviderPreflightConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoint = endpoint + "/v1/chat/completions"
	cfg.TimeoutSeconds = 5
	f, err := exp002r.ComputeProviderPreflightFrozen(cfg)
	if err != nil || !f.PinsMatch {
		t.Fatalf("frozen: %+v %v", f, err)
	}
	now := time.Now().UTC()
	auth := exp002r.ProviderPreflightAuthorization{SchemaVersion: exp002r.PreflightAuthorizationSchema, AuthorizationID: "CLI-TEST-1",
		Endpoint: cfg.Endpoint, Model: cfg.Model, ConfigSHA256: f.ConfigSHA256, Request1SHA256: f.Request1SHA256, TemplateSHA256: f.TemplateSHA256,
		MaxRequests: cfg.MaxRequests, MaxTokens: cfg.MaxTokens, IssuedAt: now.Add(-time.Hour).Format(time.RFC3339),
		Binding: exp002r.PreflightBinding{ExecutableSHA256: strings.Repeat("a", 64), CandidateCommit: strings.Repeat("b", 40), CandidateTree: strings.Repeat("c", 40),
			ChannelID: "fixture", TLSSPKISHA256: strings.Repeat("d", 64), CostEvidenceSHA256: strings.Repeat("e", 64), PromptTokenCaps: [2]int64{1024, 2048}, RequestCostCapsPicos: [2]int64{1, 2}, TotalCostCapPicos: 3},
		ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), Signer: "cli-test"}
	dir := t.TempDir()
	cfgPath, authPath = filepath.Join(dir, "config.json"), filepath.Join(dir, "auth.json")
	cb, _ := json.Marshal(cfg)
	ab, _ := json.Marshal(auth)
	if os.WriteFile(cfgPath, cb, 0o600) != nil || os.WriteFile(authPath, ab, 0o600) != nil {
		t.Fatal("write fixtures")
	}
	return cfgPath, authPath
}

func cliRun(args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String() + errb.String()
}

func TestCLILockedByDefaultAndSingleEvidenceFile(t *testing.T) {
	srv, hits := cliProvider(t)
	t.Setenv("EXP002R_PREFLIGHT_API_KEY", cliCanary)
	cfgPath, authPath := cliFiles(t, srv.URL)
	evidence := filepath.Join(t.TempDir(), "evidence.json")
	if code, out := cliRun("-config", cfgPath, "-evidence-out", evidence); code != exitRefused || !strings.Contains(out, "PREFLIGHT_LOCKED_NO_OWNER_AUTHORIZATION") {
		t.Fatalf("run without authorization must be refused: %d %s", code, out)
	}
	if err := os.WriteFile(evidence, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliRun("-config", cfgPath, "-authorization", authPath, "-evidence-out", evidence); code != exitRefused || !strings.Contains(out, "zero requests sent") {
		t.Fatalf("existing evidence file must refuse the run: %d %s", code, out)
	}
	if hits.Load() != 0 {
		t.Fatalf("refusals dialed the provider %d time(s)", hits.Load())
	}
}

func TestCLIWellFormedAuthorizationCannotUnlockOnlineAdmission(t *testing.T) {
	srv, hits := cliProvider(t)
	t.Setenv("EXP002R_PREFLIGHT_API_KEY", cliCanary)
	cfgPath, authPath := cliFiles(t, srv.URL)
	for range 2 {
		evidence := filepath.Join(t.TempDir(), "evidence.json")
		code, out := cliRun("-config", cfgPath, "-authorization", authPath, "-evidence-out", evidence)
		if code != exitRefused || !strings.Contains(out, "PREFLIGHT_LOCKED_NO_TRUSTED_ROUTE_OR_COST_ADMISSION") || strings.Contains(out, cliCanary) {
			t.Fatalf("previously allowed CLI entry must remain offline: code=%d hits=%d %s", code, hits.Load(), out)
		}
		if _, err := os.Stat(evidence); !os.IsNotExist(err) {
			t.Fatalf("unexpected evidence file: %v", err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("blocked admission sent %d requests", hits.Load())
	}
}
