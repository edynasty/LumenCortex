package exp002r

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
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

const haikuFixtureKey = "synthetic-test-credential"

func haikuFixtureResponse(slot int, output int) string {
	content, stop := `[{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"}}]`, "tool_use"
	if slot == 2 {
		content, stop = `[{"type":"text","text":"DONE"}]`, "end_turn"
	}
	return fmt.Sprintf(`{"type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":%q,"content":%s,"usage":{"input_tokens":20,"output_tokens":%d,"cache_read_input_tokens":7,"cache_creation_input_tokens":0}}`, stop, content, output)
}

func haikuFixture(t *testing.T, h http.HandlerFunc) (haikuPreflight, haikuApproval) {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	root := filepath.Join(t.TempDir(), "trial")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	bin, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	return haikuPreflight{root: root, now: func() time.Time { return now }, key: func() string { return haikuFixtureKey }, roots: &tls.Config{RootCAs: pool}, record: writeExclusiveRecord}, haikuApproval{
		Schema: haikuApprovalSchema, AuthorizationID: "fixture-approval", RiskAcceptance: haikuRiskAcceptance, ExecutableSHA256: bin,
		Endpoint: s.URL + "/v1/messages", ExpectedResponseModel: "claude-haiku-5-5", IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute),
		ReserveUSDCents: [2]int64{10, 10}, BudgetUSDCents: 20, ObservedInputStopTokens: [2]int64{100, 100},
	}
}

func putHaikuApproval(t *testing.T, p haikuPreflight, a haikuApproval) {
	t.Helper()
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.root, "approval.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func haikuTestReceipt(t *testing.T, dir, name string) haikuReceipt {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var r haikuReceipt
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHaikuPreflightOneAuthorizationTwoSerialRequests(t *testing.T) {
	var hits atomic.Int32
	var journal string
	p, a := haikuFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := int(hits.Add(1))
		if n > 2 {
			t.Error("third request")
			return
		}
		if r.URL.Path != "/v1/messages" || r.Method != "POST" || r.Header.Get("X-Api-Key") != haikuFixtureKey {
			t.Error("bad request endpoint or auth")
		}
		read := func(name string) []byte {
			b, e := os.ReadFile(filepath.Join(journal, name))
			if e != nil {
				t.Error(e)
			}
			return b
		}
		var reservation struct {
			RequestID  string `json:"request_id"`
			BodySHA256 string `json:"body_sha256"`
		}
		if err := json.Unmarshal(read(fmt.Sprintf("%d-reserved.json", n)), &reservation); err != nil || reservation.RequestID != r.Header.Get("X-Request-Id") {
			t.Error("request not durably correlated")
		}
		if n == 2 && !strings.Contains(string(read("1-result.json")), `"check": "OK"`) {
			t.Error("request 2 preceded the first receipt")
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil || sha256Hex(raw) != reservation.BodySHA256 {
			t.Error("wire hash differs from reservation")
		}
		if n == 2 && (!strings.Contains(string(raw), `"tool_use_id":"toolu_fixture"`) || !strings.Contains(string(raw), "synthetic non-sensitive")) {
			t.Error("wire omitted synthetic tool result or supplied wrong ID")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Channel-Id", fmt.Sprintf("visible-%d", n))
		fmt.Fprint(w, haikuFixtureResponse(n, 256))
	})
	journal = filepath.Join(p.root, sha256Hex([]byte(a.AuthorizationID)))
	putHaikuApproval(t, p, a)
	var wg sync.WaitGroup
	var admitted, consumed atomic.Int32
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.run(context.Background())
			switch {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, ErrPreflightAuthorizationConsumed):
				consumed.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if admitted.Load() != 1 || consumed.Load() != 1 || hits.Load() != 2 {
		t.Fatalf("admitted=%d consumed=%d hits=%d", admitted.Load(), consumed.Load(), hits.Load())
	}
	for n := 1; n <= 2; n++ {
		r := haikuTestReceipt(t, journal, fmt.Sprintf("%d-result.json", n))
		if r.ReportedModel != "claude-haiku-5-5" || r.ResponseMetadata["X-Channel-Id"] != fmt.Sprintf("visible-%d", n) || r.Usage == nil || r.Usage.CacheWrite == nil || *r.Usage.CacheWrite != 0 || r.ActualCostStatus != "UNKNOWN_PENDING_RECONCILIATION" {
			t.Fatalf("unexpected receipt: %+v", r)
		}
	}
	if err := os.Remove(filepath.Join(journal, "claim.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.run(context.Background()); !errors.Is(err, ErrPreflightAuthorizationConsumed) || hits.Load() != 2 {
		t.Fatalf("missing claim reopened run: %v", err)
	}
}

func TestHaikuPreflightRefusesBeforeCredentialOrDial(t *testing.T) {
	for _, scenario := range []string{"missing", "risk not accepted", "wrong executable", "expired", "local budget too small", "http"} {
		t.Run(scenario, func(t *testing.T) {
			p, a := haikuFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unapproved network hit") })
			p.key = func() string { t.Error("credential read before valid approval"); return "" }
			switch scenario {
			case "risk not accepted":
				a.RiskAcceptance = ""
			case "wrong executable":
				a.ExecutableSHA256 = strings.Repeat("0", 64)
			case "expired":
				a.ExpiresAt = p.now()
			case "local budget too small":
				a.BudgetUSDCents = 19
			case "http":
				a.Endpoint = strings.Replace(a.Endpoint, "https:", "http:", 1)
			}
			if scenario != "missing" {
				putHaikuApproval(t, p, a)
			}
			if dir, err := p.run(context.Background()); dir != "" || err == nil {
				t.Fatalf("approval unexpectedly accepted: %q %v", dir, err)
			}
		})
	}
}

func TestHaikuPreflightStopsAndKeepsObservedOrUnknownUsage(t *testing.T) {
	for _, s := range []struct {
		name        string
		hits        int32
		failingSlot int
		status      int
		check       string
		mutate      func(string) string
		lost        bool
		usage       bool
	}{
		{"output 257", 1, 1, 200, "USAGE_EXCEEDS_LOCAL_STOP", func(s string) string { return strings.Replace(s, `"output_tokens":255`, `"output_tokens":257`, 1) }, false, true},
		{"input exceeded", 1, 1, 200, "USAGE_EXCEEDS_LOCAL_STOP", func(s string) string { return strings.Replace(s, `"input_tokens":20`, `"input_tokens":100`, 1) }, false, true},
		{"missing usage", 1, 1, 200, "", func(s string) string { return s[:strings.Index(s, `,"usage"`)] + `}` }, false, false},
		{"500 usage", 1, 1, 500, "PROVIDER_HTTP_STOPPED", nil, false, true},
		{"429 usage", 1, 1, 429, "PROVIDER_HTTP_STOPPED", nil, false, true},
		{"redirect", 1, 1, 307, "PROVIDER_HTTP_STOPPED", nil, false, true},
		{"response lost", 1, 1, 200, "TRANSPORT_UNCONFIRMED", nil, true, false},
		{"second tool call", 2, 2, 200, "", func(string) string { return haikuFixtureResponse(1, 255) }, false, true},
		{"different response model", 1, 1, 200, "", func(s string) string { return strings.Replace(s, "claude-haiku-5-5", "wrong-model", 1) }, false, true},
	} {
		t.Run(s.name, func(t *testing.T) {
			var hits atomic.Int32
			p, a := haikuFixture(t, func(w http.ResponseWriter, r *http.Request) {
				n := int(hits.Add(1))
				body := haikuFixtureResponse(n, 255)
				w.Header().Set("Content-Type", "application/json")
				if n == s.failingSlot {
					if s.lost {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						conn.Close()
						return
					}
					if s.status == 307 {
						w.Header().Set("Location", "/second-endpoint")
					}
					w.WriteHeader(s.status)
					if s.mutate != nil {
						body = s.mutate(body)
					}
				}
				fmt.Fprint(w, body)
			})
			putHaikuApproval(t, p, a)
			dir, err := p.run(context.Background())
			if err == nil || hits.Load() != s.hits {
				t.Fatalf("err=%v hits=%d", err, hits.Load())
			}
			r := haikuTestReceipt(t, dir, fmt.Sprintf("%d-result.json", s.failingSlot))
			if (s.check != "" && r.Check != s.check) || r.Check == "OK" || (r.Usage != nil && r.Usage.Input != nil) != s.usage || r.ActualCostStatus != "UNKNOWN_PENDING_RECONCILIATION" {
				t.Fatalf("receipt %+v", r)
			}
			if s.name == "output 257" && *r.Usage.Output != 257 {
				t.Fatal("lost overrun usage")
			}
			if b, err := os.ReadFile(filepath.Join(dir, "terminal.json")); err != nil || !strings.Contains(string(b), `"STOPPED"`) {
				t.Fatalf("no durable stop: %s %v", b, err)
			}
		})
	}
}

func TestHaikuPreflightDiagnosesUsageStopWithoutStoringUnknownFields(t *testing.T) {
	var hits atomic.Int32
	p, a := haikuFixture(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Client-Request-Id", "gateway-request-123")
		w.Header().Set("X-Request-Id", "ambiguous-one")
		w.Header().Add("X-Request-Id", "ambiguous-two")
		body := haikuFixtureResponse(1, 55)
		body = strings.Replace(body, `"input_tokens":20`, `"input_tokens":493`, 1)
		body = strings.Replace(body, `"cache_creation_input_tokens":0`, `"cache_creation_input_tokens":0,"sensitive-field-name":"sensitive-value","service_tier":42,"cache_creation":{"ephemeral_5m_input_tokens":1,"ephemeral_1h_input_tokens":0}`, 1)
		fmt.Fprint(w, body)
	})
	a.ObservedInputStopTokens[0] = 2048
	putHaikuApproval(t, p, a)
	dir, err := p.run(context.Background())
	if err == nil || err.Error() != haikuCheckUsage || hits.Load() != 1 {
		t.Fatalf("expected one request and a Usage stop: hits=%d err=%v", hits.Load(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2-reserved.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second reservation must not exist: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "1-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"sensitive-field-name", "sensitive-value", "ambiguous-one", "ambiguous-two"} {
		if strings.Contains(string(b), forbidden) {
			t.Fatal("unexpected untrusted field persisted")
		}
	}
	var evidence struct {
		haikuReceipt
		Faults []string `json:"usage_faults"`
	}
	if err := json.Unmarshal(b, &evidence); err != nil {
		t.Fatal(err)
	}
	if strings.Join(evidence.Faults, ",") != "CACHE_CREATION_BREAKDOWN_INVALID,SERVICE_TIER_INVALID" ||
		evidence.ResponseMetadata["X-Client-Request-Id"] != "gateway-request-123" ||
		evidence.Usage == nil || evidence.Usage.Input == nil || *evidence.Usage.Input != 493 ||
		evidence.ActualCostStatus != "UNKNOWN_PENDING_RECONCILIATION" {
		t.Fatalf("incomplete stop evidence: %+v", evidence)
	}
}

func TestHaikuPreflightAbortsOnDurabilityOrTLSFailure(t *testing.T) {
	for _, s := range []struct {
		name, fail string
		hits       int32
	}{{"claim", "claim.json", 0}, {"first reservation", "1-reserved.json", 0}, {"first result", "1-result.json", 1}, {"second reservation", "2-reserved.json", 1}, {"no insecure TLS fallback", "", 0}} {
		t.Run(s.name, func(t *testing.T) {
			var hits atomic.Int32
			p, a := haikuFixture(t, func(w http.ResponseWriter, r *http.Request) {
				n := int(hits.Add(1))
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, haikuFixtureResponse(n, 255))
			})
			if s.fail == "" {
				p.roots = nil
			} else {
				p.record = func(path string, b []byte) error {
					if filepath.Base(path) == s.fail {
						return errors.New("disk error")
					}
					return writeExclusiveRecord(path, b)
				}
			}
			putHaikuApproval(t, p, a)
			if _, err := p.run(context.Background()); err == nil || hits.Load() != s.hits {
				t.Fatalf("err=%v hits=%d", err, hits.Load())
			}
			if _, err := p.run(context.Background()); !errors.Is(err, ErrPreflightAuthorizationConsumed) {
				t.Fatalf("failed run restarted: %v", err)
			}
		})
	}
}
