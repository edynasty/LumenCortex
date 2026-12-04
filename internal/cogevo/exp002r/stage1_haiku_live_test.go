package exp002r

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

const stage1LiveTestKey = "sk-exp002r-live-test-credential-0001"

type stage1LiveHarness struct {
	s        haikuStage1
	corpus   string
	server   *httptest.Server
	hits     *atomic.Int64
	approval haikuStage1Approval
}

func newStage1LiveHarness(t *testing.T) *stage1LiveHarness {
	t.Helper()
	corpus := locateStage1CorpusRoot(t)
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		ccCount := bytes.Count(body, []byte(`"cache_control"`))
		if r.URL.Path != haikuPreflightRoute || r.Header.Get("X-Api-Key") != stage1LiveTestKey ||
			!bytes.Contains(body, []byte(`"thinking":{"type":"disabled"}`)) || bytes.Contains(body, []byte(`"temperature"`)) || ccCount < 3 || ccCount > 4 {
			t.Error("live request does not match the frozen wire contract")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"done"}]`, stage1FixtureUsage))
	}))
	t.Cleanup(server.Close)
	home := t.TempDir()
	root := filepath.Join(home, haikuStage1StateDir)
	pre := filepath.Join(home, haikuStateDir)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	// The approval window and the run deadline use wall time.
	now := time.Now().UTC()
	h := &stage1LiveHarness{
		s: haikuStage1{root: root, preflightRoot: pre, now: func() time.Time { return now },
			key: func() string { return stage1LiveTestKey }, roots: roots, record: writeExclusiveRecord},
		corpus: corpus, server: server, hits: &hits,
	}
	bin, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(corpus, "MANIFEST.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	h.approval = haikuStage1Approval{Schema: haikuStage1ApprovalSchema, AuthorizationID: "owner-stage1-test", RiskAcceptance: haikuRiskAcceptance,
		ExecutableSHA256: bin, Endpoint: server.URL + haikuPreflightRoute, ExpectedResponseModel: haikuPreflightModel,
		CorpusManifestSHA256: sha256Hex(manifest), PreflightAuthorizationID: "owner-preflight-test",
		IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), MaxTokens: 12_000_000, MaxTokensPerBranch: 120_000,
		MaxCostUSD: 15, WorstCaseInputUSDPer1M: 1, WorstCaseOutputUSDPer1M: 5}
	return h
}

func (h *stage1LiveHarness) writeApproval(t *testing.T, a haikuStage1Approval) {
	t.Helper()
	if err := os.MkdirAll(h.s.root, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(a)
	path := filepath.Join(h.s.root, "approval.json")
	_ = os.Remove(path)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *stage1LiveHarness) passPreflight(t *testing.T, verdict string) {
	t.Helper()
	h.recordPreflight(t, verdict, h.approval.Endpoint, h.approval.ExpectedResponseModel)
}

// recordPreflight writes the preflight claim (its approved endpoint and model)
// and terminal verdict, as the preflight run would.
func (h *stage1LiveHarness) recordPreflight(t *testing.T, verdict, endpoint, model string) {
	t.Helper()
	dir := filepath.Join(h.s.preflightRoot, sha256Hex([]byte(h.approval.PreflightAuthorizationID)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	claim, _ := json.Marshal(struct {
		Approval haikuApproval `json:"approval"`
	}{haikuApproval{AuthorizationID: h.approval.PreflightAuthorizationID, Endpoint: endpoint, ExpectedResponseModel: model}})
	if err := os.WriteFile(filepath.Join(dir, "claim.json"), claim, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terminal.json"), []byte(`{"verdict":"`+verdict+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Every refusal happens before a claim, a credential read or a dial.
func TestStage1HaikuLiveRefusesWithoutValidApproval(t *testing.T) {
	h := newStage1LiveHarness(t)
	keyReads := 0
	h.s.key = func() string { keyReads++; return stage1LiveTestKey }
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1Locked) {
		t.Fatalf("no approval: %v", err)
	}
	mutate := map[string]func(*haikuStage1Approval){
		"expired":              func(a *haikuStage1Approval) { a.ExpiresAt = a.IssuedAt.Add(30 * time.Second) },
		"window too long":      func(a *haikuStage1Approval) { a.ExpiresAt = a.IssuedAt.Add(25 * time.Hour) },
		"other executable":     func(a *haikuStage1Approval) { a.ExecutableSHA256 = sha256Hex([]byte("other")) },
		"other model":          func(a *haikuStage1Approval) { a.ExpectedResponseModel = haikuCanonicalModel },
		"other corpus":         func(a *haikuStage1Approval) { a.CorpusManifestSHA256 = sha256Hex([]byte("other")) },
		"risk not accepted":    func(a *haikuStage1Approval) { a.RiskAcceptance = "" },
		"input under catalog":  func(a *haikuStage1Approval) { a.WorstCaseInputUSDPer1M = 0.5 },
		"output under catalog": func(a *haikuStage1Approval) { a.WorstCaseOutputUSDPer1M = 2 },
		"plain http":           func(a *haikuStage1Approval) { a.Endpoint = "http://127.0.0.1:1" + haikuPreflightRoute },
		"endpoint query":       func(a *haikuStage1Approval) { a.Endpoint += "?x=1" },
		"endpoint other path":  func(a *haikuStage1Approval) { a.Endpoint = h.server.URL + "/v1/chat/completions" },
	}
	for name, m := range mutate {
		a := h.approval
		m(&a)
		h.writeApproval(t, a)
		if _, err := h.s.run(context.Background(), h.corpus); err == nil || errors.Is(err, ErrHaikuStage1Consumed) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	h.writeApproval(t, h.approval)
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1PreflightNotMet) {
		t.Fatalf("missing preflight: %v", err)
	}
	h.passPreflight(t, "STOPPED")
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1PreflightNotMet) {
		t.Fatalf("stopped preflight: %v", err)
	}
	// A PASS approved for another endpoint or model does not unlock Stage 1.
	h.recordPreflight(t, "PROTOCOL_PASS", "https://other.invalid"+haikuPreflightRoute, h.approval.ExpectedResponseModel)
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1PreflightNotMet) {
		t.Fatalf("preflight for another endpoint: %v", err)
	}
	h.recordPreflight(t, "PROTOCOL_PASS", h.approval.Endpoint, haikuCanonicalModel)
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1PreflightNotMet) {
		t.Fatalf("preflight for another model: %v", err)
	}
	if keyReads != 0 || h.hits.Load() != 0 {
		t.Fatalf("refusal read the credential %d times / dialled %d times", keyReads, h.hits.Load())
	}
	entries, _ := os.ReadDir(h.s.root)
	if len(entries) != 1 {
		t.Fatalf("a refusal left a claim: %v", entries)
	}
}

// One approved run executes all 20 tasks over authenticated TLS, records a
// live report without the credential, and the approval is never reusable.
func TestStage1HaikuLiveRunsOnceOverTLS(t *testing.T) {
	h := newStage1LiveHarness(t)
	h.writeApproval(t, h.approval)
	h.passPreflight(t, "PROTOCOL_PASS")
	dir, err := h.s.run(context.Background(), h.corpus)
	if err != nil {
		t.Fatalf("run: %v (journal %s)", err, dir)
	}
	var r PairedForkRunReport
	raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil || json.Unmarshal(raw, &r) != nil {
		t.Fatalf("report: %v", err)
	}
	if r.TotalTasksAttempted != 20 || r.RunStatus != RunStatusCompleted || !r.AllowPaidNetwork || r.ProviderMode != haikuLiveMode ||
		r.ReferenceFixtureDriven || r.ActualCostStatus != ActualCostUnknown || r.SupplierBillCapVerified || int64(r.ProxyTotalRequests) != h.hits.Load() {
		t.Fatalf("live report: attempted=%d status=%s paid=%v mode=%s fixture=%v requests=%d hits=%d",
			r.TotalTasksAttempted, r.RunStatus, r.AllowPaidNetwork, r.ProviderMode, r.ReferenceFixtureDriven, r.ProxyTotalRequests, h.hits.Load())
	}
	_ = filepath.Walk(h.s.root, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(stage1LiveTestKey)) {
				t.Errorf("credential persisted in %s", p)
			}
		}
		return nil
	})
	hits := h.hits.Load()
	if _, err := h.s.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuStage1Consumed) || h.hits.Load() != hits {
		t.Fatalf("second run: %v hits %d→%d", err, hits, h.hits.Load())
	}
}

// A live proxy refuses any endpoint other than an HTTPS Messages URL, and a
// server certificate outside the trusted roots never receives the request.
func TestStage1HaikuLiveProxyEndpointAndTLS(t *testing.T) {
	h := newStage1LiveHarness(t)
	b := DefaultStage1BudgetSpec()
	cfg := ProxyConfig{Open: OpenCreate, RunID: "live-endpoint", RegistryDir: filepath.Join(t.TempDir(), "registry"), AuthorizationRef: "x",
		Stage: b.Stage, MaxRequests: b.MaxRequests, MaxConcurrency: 1}
	for _, ep := range []string{"http://127.0.0.1:1/v1/messages", h.server.URL, h.server.URL + "/v1/messages?x=1", h.server.URL + "/v1/chat/completions", "https://127.0.0.1:18080/v1/messages", "https://u@127.0.0.1:1/v1/messages"} {
		if _, err := newStage1HaikuLiveProxy(ep, stage1LiveTestKey, h.s.roots, filepath.Join(t.TempDir(), "s.json"), cfg); !errors.Is(err, ErrUntrustedUpstream) {
			t.Errorf("endpoint %s: %v", ep, err)
		}
	}
	p, err := newStage1HaikuLiveProxy(h.server.URL+haikuPreflightRoute, stage1LiveTestKey, x509.NewCertPool(), filepath.Join(t.TempDir(), "s.json"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res := sendStage1Fixture(t, p, "untrusted-cert"); res.Code < 500 || h.hits.Load() != 0 {
		t.Fatalf("untrusted certificate: status=%d hits=%d", res.Code, h.hits.Load())
	}
}
