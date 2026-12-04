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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func locateHaikuCanaryCorpusRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for range 6 {
		cand := filepath.Join(dir, "docs", "cognitive-evolution", "experiments", "EXP-002-R", "haiku-canary-corpus")
		if _, err := os.Stat(filepath.Join(cand, "MANIFEST.sha256")); err == nil {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatal("could not locate haiku-canary-corpus")
	return ""
}

type haikuCanaryHarness struct {
	c        haikuCanary
	corpus   string
	server   *httptest.Server
	hits     *atomic.Int64
	approval haikuCanaryApproval
}

func newHaikuCanaryHarness(t *testing.T, handler http.HandlerFunc) *haikuCanaryHarness {
	t.Helper()
	corpus := locateHaikuCanaryCorpusRoot(t)
	var hits atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	home := t.TempDir()
	root := filepath.Join(home, haikuCanaryStateDir)
	pre := filepath.Join(home, haikuStateDir)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	now := time.Now().UTC()
	bin, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(corpus, "MANIFEST.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	h := &haikuCanaryHarness{
		c: haikuCanary{
			root:          root,
			preflightRoot: pre,
			now:           func() time.Time { return now },
			key:           func() string { return stage1LiveTestKey },
			roots:         roots,
			record:        writeExclusiveRecord,
		},
		corpus: corpus,
		server: server,
		hits:   &hits,
		approval: haikuCanaryApproval{
			Schema:                   haikuCanaryApprovalSchema,
			AuthorizationID:          "owner-canary-test",
			RiskAcceptance:           haikuRiskAcceptance,
			ExecutableSHA256:         bin,
			Endpoint:                 server.URL + haikuPreflightRoute,
			ExpectedResponseModel:    haikuPreflightModel,
			CanaryManifestSHA256:     sha256Hex(manifest),
			PreflightAuthorizationID: "owner-preflight-test",
			IssuedAt:                 now.Add(-time.Minute),
			ExpiresAt:                now.Add(time.Hour),
			MaxTokens:                250_000,
			MaxTokensPerBranch:       80_000,
			MaxCostUSD:               1.00,
			WorstCaseInputUSDPer1M:   0.625,
			WorstCaseOutputUSDPer1M:  2.5,
		},
	}
	return h
}

func (h *haikuCanaryHarness) writeApproval(t *testing.T, a haikuCanaryApproval) {
	t.Helper()
	if err := os.MkdirAll(h.c.root, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(a)
	path := filepath.Join(h.c.root, "approval.json")
	_ = os.Remove(path)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *haikuCanaryHarness) passPreflight(t *testing.T) {
	t.Helper()
	dir := filepath.Join(h.c.preflightRoot, sha256Hex([]byte(h.approval.PreflightAuthorizationID)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	claim, _ := json.Marshal(struct {
		Approval haikuApproval `json:"approval"`
	}{haikuApproval{
		AuthorizationID:       h.approval.PreflightAuthorizationID,
		Endpoint:              h.approval.Endpoint,
		ExpectedResponseModel: h.approval.ExpectedResponseModel,
	}})
	if err := os.WriteFile(filepath.Join(dir, "claim.json"), claim, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terminal.json"), []byte(`{"verdict":"PROTOCOL_PASS"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Verifies strict separation between formal 20-task Stage 1 corpus and the
// 1-task synthetic canary corpus, plus DescribeHaikuCanary precheck output.
func TestHaikuCanaryCorpusIsolationAndDescribe(t *testing.T) {
	canaryRoot := locateHaikuCanaryCorpusRoot(t)
	stage1Root := locateStage1CorpusRoot(t)

	if _, _, err := LoadStage1Corpus(canaryRoot); err == nil {
		t.Fatal("LoadStage1Corpus must reject the 1-task synthetic canary corpus")
	}
	if _, _, err := LoadHaikuCanaryCorpus(stage1Root); err == nil {
		t.Fatal("LoadHaikuCanaryCorpus must reject the 20-task formal Stage 1 corpus")
	}
	var buf strings.Builder
	if err := DescribeHaikuCanary(&buf, canaryRoot); err != nil {
		t.Fatalf("DescribeHaikuCanary: %v", err)
	}
	var desc struct {
		Schema                    string          `json:"schema"`
		Cohort                    string          `json:"cohort"`
		CanaryOnlyNotFormalSample bool            `json:"canary_only_not_formal_sample"`
		StatisticalClaimAllowed   bool            `json:"statistical_claim_allowed"`
		CanaryFilesVerified       int             `json:"canary_files_verified"`
		MaxRequests               int             `json:"max_requests"`
		SandboxInfo               SandboxInfo     `json:"sandbox_info"`
		SampleRequestJSON         json.RawMessage `json:"sample_request_json"`
	}
	if err := json.Unmarshal([]byte(buf.String()), &desc); err != nil {
		t.Fatalf("unmarshal describe: %v", err)
	}
	if desc.Schema != haikuCanaryApprovalSchema || desc.Cohort != HaikuCanaryCohort || !desc.CanaryOnlyNotFormalSample || desc.StatisticalClaimAllowed || desc.CanaryFilesVerified != 6 || desc.MaxRequests != 24 || !desc.SandboxInfo.DefaultDeny || !desc.SandboxInfo.NetworkBlocked || bytes.Contains(desc.SampleRequestJSON, []byte(`"temperature"`)) || bytes.Count(desc.SampleRequestJSON, []byte(`"cache_control"`)) != 3 {
		t.Fatalf("unexpected DescribeHaikuCanary output: %+v sample=%s", desc, desc.SampleRequestJSON)
	}
}

// End-to-end synthetic full-chain canary over pinned TLS + real OS Seatbelt
// covering all 9 required links (§6): normal text reply, tool call, tool
// failure round-trip, complete observable turn, paired fork + snapshot restore,
// 3-arm execution, external verifier, durable usage/ledger, and cache metering.
func TestHaikuCanaryFullChainPassOverTLSAndSeatbelt(t *testing.T) {
	var mu sync.Mutex
	armSteps := map[string]int{}
	h := newHaikuCanaryHarness(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != haikuPreflightRoute || r.Header.Get("X-Api-Key") != stage1LiveTestKey || bytes.Contains(body, []byte(`"temperature"`)) {
			t.Errorf("unexpected wire request")
			http.Error(w, "bad request", 400)
			return
		}
		ccCount := bytes.Count(body, []byte(`"cache_control"`))
		if ccCount < 3 || ccCount > 4 {
			t.Errorf("expected 3..4 cache_control breakpoints, got %d", ccCount)
		}
		var wire struct {
			Messages []struct {
				Role    string                `json:"role"`
				Content []stage1MessagesBlock `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Errorf("unmarshal wire: %v", err)
			http.Error(w, "bad json", 400)
			return
		}
		tag := r.Header.Get("X-Exp-Tag")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(tag, "/prefork/"):
			// Step 1: interleaved tool_use + trailing whitespace text + inert extensions.
			fmt.Fprint(w, stage1NativeResponse("tool_use",
				`[{"type":"text","text":"Reproducing failure first.","citations":[]},{"type":"tool_use","id":"toolu_canary_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"},"caller":{"type":"direct"}},{"type":"text","text":"  \n"}]`,
				`{"input_tokens":100,"output_tokens":30,"cache_read_input_tokens":0,"cache_creation_input_tokens":1800}`))
		default:
			parts := strings.Split(tag, "/")
			arm := parts[2]
			mu.Lock()
			armSteps[arm]++
			step := armSteps[arm]
			mu.Unlock()
			switch step {
			case 1:
				// Verify tool_result failure round-trip + pre-hint cache breakpoint.
				lastBlocks := wire.Messages[len(wire.Messages)-1].Content
				if lastBlocks[0].Type != "tool_result" || lastBlocks[0].ToolUseID != "toolu_canary_repro" || lastBlocks[0].Content == nil || !strings.Contains(*lastBlocks[0].Content, "sliding_window_bucket_drift") {
					t.Errorf("arm %s missing failure tool_result round-trip: %+v", arm, lastBlocks)
				}
				if arm != ArmSilentControl {
					if len(lastBlocks) != 2 || lastBlocks[0].CacheControl == nil || lastBlocks[1].CacheControl == nil {
						t.Errorf("arm %s missing pre-hint/post-hint breakpoints: %+v", arm, lastBlocks)
					}
				}
				// Apply the fix via edit_file (interleaved text after tool_use tests §4 compatibility!).
				fmt.Fprint(w, stage1NativeResponse("tool_use",
					`[{"type":"tool_use","id":"toolu_edit_`+arm+`","name":"edit_file","input":{"path":"src/quota_window.py","old_str":"cutoff <= ts <= now","new_str":"cutoff < ts <= now"},"caller":null},{"type":"text","text":"Patched cutoff comparison."}]`,
					`{"input_tokens":40,"output_tokens":35,"cache_read_input_tokens":1800,"cache_creation_input_tokens":120}`))
			default:
				fmt.Fprint(w, stage1NativeResponse("end_turn",
					`[{"type":"text","text":"Fixed cutoff boundary check in src/quota_window.py.","citations":[]}]`,
					`{"input_tokens":20,"output_tokens":25,"cache_read_input_tokens":1960,"cache_creation_input_tokens":40}`))
			}
		}
	})
	h.writeApproval(t, h.approval)
	h.passPreflight(t)

	dir, err := h.c.run(context.Background(), h.corpus)
	if err != nil {
		t.Fatalf("canary run failed: err=%v dir=%s", err, dir)
	}
	if h.hits.Load() != 7 { // 1 prefork + 3 arms * 2 steps
		t.Fatalf("expected 7 requests, got %d", h.hits.Load())
	}
	var report HaikuCanaryReport
	raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil || json.Unmarshal(raw, &report) != nil {
		t.Fatalf("read report: err=%v", err)
	}
	if report.CanaryVerdict != CanaryVerdictFullChainPass || !report.CanaryOnlyNotFormalSample || report.StatisticalClaimAllowed || len(report.FailedChecks) != 0 {
		t.Fatalf("unexpected canary verdict: %+v", report)
	}
	if report.RunReport.TotalEligibleForks != 1 || report.RunReport.CacheBreakdown == nil || report.RunReport.CacheBreakdown.Overall.Requests != 7 {
		t.Fatalf("unexpected run report summary: forks=%d cache=%+v", report.RunReport.TotalEligibleForks, report.RunReport.CacheBreakdown)
	}
	if report.RunReport.CacheBreakdown.ForkFirstTurn.Requests != 3 || report.RunReport.CacheBreakdown.ArmSubsequentTurns.Requests != 3 {
		t.Fatalf("unexpected cache breakdown phases: %+v", report.RunReport.CacheBreakdown)
	}
	for _, arm := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
		a := report.RunReport.Tasks[0].Arms[arm]
		if !a.VerifierPassed || a.OutcomeCategory != OutcomeVerifierPassed {
			t.Fatalf("arm %s expected VERIFIER_PASS, got %+v", arm, a)
		}
	}
	// Single-use claim prevents replay.
	if _, err := h.c.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuCanaryConsumed) || h.hits.Load() != 7 {
		t.Fatalf("consumed canary approval must not replay: err=%v hits=%d", err, h.hits.Load())
	}
}

// Verifies the canary fails closed if fork does not trigger (incomplete chain)
// and refuses without valid approval before reading any credential or dialing.
func TestHaikuCanaryRefusalsAndIncompleteChainFailure(t *testing.T) {
	keyReads := 0
	h := newHaikuCanaryHarness(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Skipped tests."}]`, stage1FixtureUsage))
	})
	h.c.key = func() string { keyReads++; return stage1LiveTestKey }

	if _, err := h.c.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuCanaryLocked) {
		t.Fatalf("missing approval: %v", err)
	}
	// Budget above canary hard ceilings must be rejected before claim or key read.
	tooBig := h.approval
	tooBig.MaxCostUSD = 2.00
	h.writeApproval(t, tooBig)
	h.passPreflight(t)
	if _, err := h.c.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuCanaryApprovalInvalid) {
		t.Fatalf("cost above canary ceiling: %v", err)
	}
	tooManyTok := h.approval
	tooManyTok.MaxTokens = 300_000
	h.writeApproval(t, tooManyTok)
	if _, err := h.c.run(context.Background(), h.corpus); !errors.Is(err, ErrHaikuCanaryApprovalInvalid) {
		t.Fatalf("tokens above canary ceiling: %v", err)
	}
	if keyReads != 0 || h.hits.Load() != 0 {
		t.Fatalf("refusals must not read key or dial: keyReads=%d hits=%d", keyReads, h.hits.Load())
	}

	// Valid approval but forkless model response must return ErrHaikuCanaryChainFailed.
	h.writeApproval(t, h.approval)
	dir, err := h.c.run(context.Background(), h.corpus)
	if !errors.Is(err, ErrHaikuCanaryChainFailed) || dir == "" {
		t.Fatalf("expected ErrHaikuCanaryChainFailed, got err=%v dir=%s", err, dir)
	}
	var term struct {
		Verdict      string   `json:"verdict"`
		FailedChecks []string `json:"failed_checks"`
	}
	raw, readErr := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if readErr != nil || json.Unmarshal(raw, &term) != nil || term.Verdict != CanaryVerdictIncompleteFailed || len(term.FailedChecks) == 0 {
		t.Fatalf("unexpected terminal record: err=%v raw=%s", readErr, raw)
	}
}
