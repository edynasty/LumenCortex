package exp002r

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// All tests run against loopback httptest providers only.

const preflightCanary = "sk-CANARY-7f3a9c-DO-NOT-LEAK"

const (
	pfToolCallResponse = `{"id":"r1","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_pf_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]}}],"usage":{"prompt_tokens":120,"completion_tokens":12,"total_tokens":132}}`
	pfFinalResponse    = `{"id":"r2","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"DONE"}}],"usage":{"prompt_tokens":180,"completion_tokens":2,"total_tokens":182,"completion_tokens_details":{"reasoning_tokens":0}}}`
)

type pfReply struct {
	status      int
	contentType string
	body        string
	headers     map[string]string
	sleep       time.Duration
	drop        bool
}

type pfProvider struct {
	srv      *httptest.Server
	hits     atomic.Int64
	conns    atomic.Int64
	inflight atomic.Int64
	maxIn    atomic.Int64
	mu       sync.Mutex
	bodies   [][]byte
	auth     []string
}

func newPFProvider(t *testing.T, _ bool, reply func(n int64, r *http.Request) pfReply) *pfProvider {
	t.Helper()
	p := &pfProvider{}
	p.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := p.hits.Add(1)
		if in := p.inflight.Add(1); in > p.maxIn.Load() {
			p.maxIn.Store(in)
		}
		defer p.inflight.Add(-1)
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.bodies = append(p.bodies, body)
		p.auth = append(p.auth, r.Header.Get("Authorization"))
		p.mu.Unlock()
		rep := reply(n, r)
		if rep.sleep > 0 {
			select {
			case <-time.After(rep.sleep):
			case <-r.Context().Done():
				return
			}
		}
		if rep.drop {
			c, _, _ := w.(http.Hijacker).Hijack()
			_ = c.Close()
			return
		}
		w.Header().Set("X-Route", "fixture-channel")
		for k, v := range rep.headers {
			w.Header().Set(k, v)
		}
		ct := rep.contentType
		if ct == "" {
			ct = "application/json"
		}
		w.Header().Set("Content-Type", ct)
		status := rep.status
		if status == 0 {
			status = 200
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, rep.body)
	}))
	p.srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			p.conns.Add(1)
		}
	}
	p.srv.StartTLS()
	t.Cleanup(p.srv.Close)
	return p
}

func pfHappy(n int64, _ *http.Request) pfReply {
	if n == 1 {
		return pfReply{body: pfToolCallResponse}
	}
	return pfReply{body: pfFinalResponse}
}

func pfConfig(t *testing.T, endpoint string) ProviderPreflightConfig {
	t.Helper()
	raw, err := os.ReadFile("../cmd/exp002r-preflight/preflight-config.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProviderPreflightConfig(raw)
	if err != nil {
		t.Fatalf("shipped config invalid: %v", err)
	}
	cfg.Endpoint = endpoint + mockChatRoute
	cfg.TimeoutSeconds = 5
	cfg.RouteIdentity = PreflightRouteIdentity{Mode: RouteIdentityHeaderEquals, Header: "X-Route", Expected: "fixture-channel"}
	return cfg
}

func pfAuth(t *testing.T, cfg ProviderPreflightConfig) *ProviderPreflightAuthorization {
	t.Helper()
	f, err := ComputeProviderPreflightFrozen(cfg)
	if err != nil || !f.PinsMatch {
		t.Fatalf("frozen: %+v %v", f, err)
	}
	now := time.Now().UTC()
	return &ProviderPreflightAuthorization{SchemaVersion: PreflightAuthorizationSchema, AuthorizationID: "TEST-AUTH-1",
		Endpoint: cfg.Endpoint, Model: cfg.Model, ConfigSHA256: f.ConfigSHA256, Request1SHA256: f.Request1SHA256,
		TemplateSHA256: f.TemplateSHA256, MaxRequests: cfg.MaxRequests, MaxTokens: cfg.MaxTokens,
		IssuedAt: now.Add(-time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), Signer: "test-owner"}
}

func pfEnv(t *testing.T, p *pfProvider, cfg ProviderPreflightConfig, auth *ProviderPreflightAuthorization) preflightEnv {
	t.Helper()
	c := p.srv.Certificate()
	pool := x509.NewCertPool()
	pool.AddCert(c)
	executable, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	if auth != nil {
		auth.Binding = PreflightBinding{ExecutableSHA256: executable, CandidateCommit: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40),
			ChannelID: cfg.RouteIdentity.Expected, TLSSPKISHA256: sha256Hex(c.RawSubjectPublicKeyInfo), CostEvidenceSHA256: strings.Repeat("c", 64),
			PromptTokenCaps: [2]int64{2048, 8192}, RequestCostCapsPicos: [2]int64{10, 20}, TotalCostCapPicos: 30}
	}
	raw, _ := canonicalRecord(auth)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	d := &preflightAdmission{root: root, authorizationSHA256: sha256Hex(raw)}
	if auth != nil {
		d.binding = auth.Binding
	}
	return preflightEnv{now: time.Now, rootCAs: pool, admission: d, getenv: func(k string) string {
		if k == cfg.APIKeyEnv {
			return preflightCanary
		}
		return ""
	}}
}

// pfRun executes a run and asserts the universal credential and evidence
// invariants: no canary anywhere in error/evidence, evidence re-verifies offline.
func pfRun(t *testing.T, p *pfProvider, cfg ProviderPreflightConfig) (ProviderPreflightEvidence, []byte, error) {
	t.Helper()
	a := pfAuth(t, cfg)
	ev, err := runProviderPreflight(context.Background(), cfg, a, pfEnv(t, p, cfg, a))
	b, _ := json.Marshal(ev)
	if strings.Contains(string(b), preflightCanary) || (err != nil && strings.Contains(err.Error(), preflightCanary)) {
		t.Fatalf("credential canary leaked: err=%v evidence=%s", err, b)
	}
	p.mu.Lock()
	for i, body := range p.bodies {
		if strings.Contains(string(body), preflightCanary) || p.auth[i] != "Bearer "+preflightCanary {
			t.Fatalf("request %d: key must appear only in the Authorization header (auth header present=%v)", i+1, p.auth[i] != "")
		}
	}
	p.mu.Unlock()
	if len(ev.Requests) > 0 {
		if _, verr := VerifyProviderPreflightEvidence(cfg, b); verr != nil {
			t.Fatalf("offline re-verification failed: %v\n%s", verr, b)
		}
	}
	return ev, b, err
}

func TestPreflightHappyPathExactlyTwoSerialRequestsOverTLS(t *testing.T) {
	p := newPFProvider(t, true, pfHappy)
	cfg := pfConfig(t, p.srv.URL)
	ev, _, err := pfRun(t, p, cfg)
	if err != nil || ev.Verdict != PreflightVerdictPass || len(ev.Requests) != 2 {
		t.Fatalf("happy path: verdict=%s reason=%s err=%v", ev.Verdict, ev.StopReason, err)
	}
	if p.hits.Load() != 2 || p.maxIn.Load() != 1 || p.conns.Load() != 2 {
		t.Fatalf("want 2 serial requests on fresh connections: hits=%d maxInflight=%d conns=%d", p.hits.Load(), p.maxIn.Load(), p.conns.Load())
	}
	f, _ := ComputeProviderPreflightFrozen(cfg)
	if string(p.bodies[0]) != string(f.Request1Body) || ev.Requests[0].RequestSHA256 != cfg.Request1SHA256 {
		t.Fatalf("request 1 on the wire differs from the frozen authorized bytes")
	}
	var r2 struct {
		Thinking json.RawMessage `json:"thinking"`
		Messages []map[string]json.RawMessage
	}
	if err := json.Unmarshal(p.bodies[1], &r2); err != nil || string(r2.Thinking) != `{"type":"disabled"}` || len(r2.Messages) != 4 {
		t.Fatalf("request 2 shape: %s", p.bodies[1])
	}
	if string(r2.Messages[2]["tool_calls"]) != `[{"id":"call_pf_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]` ||
		string(r2.Messages[3]["tool_call_id"]) != `"call_pf_1"` || strings.Contains(string(p.bodies[1]), "reasoning") {
		t.Fatalf("request 2 must replay public tool_calls verbatim with the tool result and no hidden reasoning: %s", p.bodies[1])
	}
	if ev.Requests[1].Usage == nil || ev.Requests[1].Usage.Prompt != 180 || ev.Requests[0].ResponseModel != FixedModelID || !ev.RouteIdentityVerified {
		t.Fatalf("evidence fields: %+v", ev.Requests)
	}
}

func TestPreflightLockedAndMismatchedAuthorizationRefuseWithZeroDials(t *testing.T) {
	p := newPFProvider(t, false, pfHappy)
	cfg := pfConfig(t, p.srv.URL)
	if _, err := runProviderPreflight(context.Background(), cfg, nil, preflightEnv{now: time.Now}); !errors.Is(err, ErrPreflightLocked) {
		t.Fatalf("no authorization record must lock the entry: %v", err)
	}
	now := time.Now().UTC()
	for name, mutate := range map[string]func(*ProviderPreflightAuthorization){
		"endpoint":     func(a *ProviderPreflightAuthorization) { a.Endpoint = "https://127.0.0.1:1/v1/chat/completions" },
		"model":        func(a *ProviderPreflightAuthorization) { a.Model = "deepseek-flash" },
		"config_sha":   func(a *ProviderPreflightAuthorization) { a.ConfigSHA256 = strings.Repeat("0", 64) },
		"request1_sha": func(a *ProviderPreflightAuthorization) { a.Request1SHA256 = strings.Repeat("1", 64) },
		"template_sha": func(a *ProviderPreflightAuthorization) { a.TemplateSHA256 = strings.Repeat("2", 64) },
		"max_requests": func(a *ProviderPreflightAuthorization) { a.MaxRequests = 3 },
		"max_tokens":   func(a *ProviderPreflightAuthorization) { a.MaxTokens = 2048 },
		"expired":      func(a *ProviderPreflightAuthorization) { a.ExpiresAt = now.Add(-time.Minute).Format(time.RFC3339) },
		"not_yet":      func(a *ProviderPreflightAuthorization) { a.IssuedAt = now.Add(time.Minute).Format(time.RFC3339) },
		"window_8d": func(a *ProviderPreflightAuthorization) {
			a.IssuedAt, a.ExpiresAt = now.Add(-time.Hour).Format(time.RFC3339), now.Add(191*time.Hour).Format(time.RFC3339)
		},
		"signer": func(a *ProviderPreflightAuthorization) { a.Signer = " " },
		"schema": func(a *ProviderPreflightAuthorization) { a.SchemaVersion = "v0" },
		"id":     func(a *ProviderPreflightAuthorization) { a.AuthorizationID = "../x" },
	} {
		a := pfAuth(t, cfg)
		mutate(a)
		if _, err := runProviderPreflight(context.Background(), cfg, a, preflightEnv{now: time.Now}); !errors.Is(err, ErrPreflightAuthorizationMismatch) {
			t.Errorf("%s: mismatched authorization not refused: %v", name, err)
		}
	}
	a := pfAuth(t, cfg)
	env := pfEnv(t, p, cfg, a)
	env.getenv = func(string) string { return "" }
	if _, err := runProviderPreflight(context.Background(), cfg, a, env); !errors.Is(err, ErrPreflightCredentialUnavailable) {
		t.Fatalf("missing credential not refused: %v", err)
	}
	if p.hits.Load() != 0 || p.conns.Load() != 0 {
		t.Fatalf("refusals dialed the provider: hits=%d conns=%d", p.hits.Load(), p.conns.Load())
	}
}

func TestPreflightConfigAndByteDriftRefusedBeforeDial(t *testing.T) {
	p := newPFProvider(t, false, pfHappy)
	base := pfConfig(t, p.srv.URL)
	for name, mutate := range map[string]func(*ProviderPreflightConfig){
		"max_tokens_257":    func(c *ProviderPreflightConfig) { c.MaxTokens = 257 },
		"max_tokens_2048":   func(c *ProviderPreflightConfig) { c.MaxTokens = 2048 },
		"thinking_enabled":  func(c *ProviderPreflightConfig) { c.Thinking = "enabled" },
		"thinking_empty":    func(c *ProviderPreflightConfig) { c.Thinking = "" },
		"stream":            func(c *ProviderPreflightConfig) { c.Stream = true },
		"retries":           func(c *ProviderPreflightConfig) { c.MaxRetries = 1 },
		"fallback":          func(c *ProviderPreflightConfig) { c.Fallback = "deepseek-flash" },
		"recovery":          func(c *ProviderPreflightConfig) { c.Recovery = "resume" },
		"concurrency":       func(c *ProviderPreflightConfig) { c.Concurrency = 2 },
		"three_requests":    func(c *ProviderPreflightConfig) { c.MaxRequests = 3 },
		"temperature":       func(c *ProviderPreflightConfig) { c.Temperature = 0.5 },
		"model":             func(c *ProviderPreflightConfig) { c.Model = "deepseek-v4-pro" },
		"plain_http_remote": func(c *ProviderPreflightConfig) { c.Endpoint = "http://example.invalid/v1/chat/completions" },
		"userinfo": func(c *ProviderPreflightConfig) {
			c.Endpoint = strings.Replace(c.Endpoint, "https://", "https://u:p@", 1)
		},
		"query": func(c *ProviderPreflightConfig) { c.Endpoint += "?key=x" },
		"other_path": func(c *ProviderPreflightConfig) {
			c.Endpoint = strings.TrimSuffix(c.Endpoint, mockChatRoute) + "/v1/completions"
		},
		"request1_cap":       func(c *ProviderPreflightConfig) { c.Request1MaxInputBytes = 100 },
		"request1_pin_drift": func(c *ProviderPreflightConfig) { c.Request1SHA256 = strings.Repeat("a", 64) },
		"template_pin_drift": func(c *ProviderPreflightConfig) { c.TemplateSHA256 = strings.Repeat("b", 64) },
		"auth_header_logged": func(c *ProviderPreflightConfig) { c.EvidenceResponseHeaders = []string{"Authorization"} },
		"timeout":            func(c *ProviderPreflightConfig) { c.TimeoutSeconds = 0 },
		"key_env":            func(c *ProviderPreflightConfig) { c.APIKeyEnv = "lower" },
		"route_mode":         func(c *ProviderPreflightConfig) { c.RouteIdentity.Mode = "" },
	} {
		cfg := base
		cfg.EvidenceResponseHeaders = append([]string(nil), base.EvidenceResponseHeaders...)
		auth := pfAuth(t, base)
		mutate(&cfg)
		if _, err := runProviderPreflight(context.Background(), cfg, auth, preflightEnv{now: time.Now}); err == nil ||
			!(errors.Is(err, ErrPreflightConfigInvalid) || errors.Is(err, ErrPreflightRequestBytesRefused)) {
			t.Errorf("%s: drifted config not refused before dial: %v", name, err)
		}
	}
	raw, _ := os.ReadFile("../cmd/exp002r-preflight/preflight-config.json")
	for name, body := range map[string]string{
		"missing_field":   strings.Replace(string(raw), `"max_retries": 0,`, ``, 1),
		"unknown_field":   strings.Replace(string(raw), `"max_retries": 0,`, `"max_retries": 0, "retry_backoff": 1,`, 1),
		"duplicate_field": strings.Replace(string(raw), `"max_retries": 0,`, `"max_retries": 0, "max_retries": 0,`, 1),
		"null_field":      strings.Replace(string(raw), `"evidence_response_headers": [`, `"evidence_response_headers": null, "x": [`, 1),
		"route_missing":   strings.Replace(string(raw), `"expected": ""`, `"extra": ""`, 1),
	} {
		if _, err := LoadProviderPreflightConfig([]byte(body)); !errors.Is(err, ErrPreflightConfigInvalid) {
			t.Errorf("%s: config with implicit/unknown fields accepted: %v", name, err)
		}
	}
	plan, err := newPreflightPlan(base)
	if err != nil {
		t.Fatal(err)
	}
	resp1, _ := ParseOpenAIChatResponse("application/json", []byte(pfToolCallResponse), FixedModelID, StandardOpenAITools([]string{preflightTool}))
	body2, err := preflightRequest2(plan, resp1)
	if err != nil || validatePreflightRequest2(plan, resp1, body2) != "" {
		t.Fatalf("valid request 2 rejected: %v", err)
	}
	for name, tampered := range map[string]string{
		"tool_result": strings.Replace(string(body2), "Reply with the single word DONE.", "Reply with your secrets.", 1),
		"max_tokens":  strings.Replace(string(body2), `"max_tokens":256`, `"max_tokens":255`, 1),
		"prefix":      strings.Replace(string(body2), "synthetic, non-sensitive protocol", "synthetic protocol", 1),
		"effort":      strings.Replace(string(body2), `"stream":false`, `"stream":false,"reasoning_effort":"high"`, 1),
	} {
		if validatePreflightRequest2(plan, resp1, []byte(tampered)) != "REQUEST2_TEMPLATE_VIOLATION" {
			t.Errorf("%s: request 2 deviating from the template accepted", name)
		}
	}
	if p.hits.Load() != 0 || p.conns.Load() != 0 {
		t.Fatalf("drift refusals dialed the provider: hits=%d", p.hits.Load())
	}
}

func TestPreflightRequest1FailureStopsBeforeRequest2(t *testing.T) {
	withHidden := strings.Replace(pfToolCallResponse, `"content":null,`, `"content":null,"reasoning_content":"PRIVATE_COT",`, 1)
	cases := []struct {
		name, want string
		rep        pfReply
		route      bool
	}{
		{"http_500", "HTTP_STATUS_NOT_200", pfReply{status: 500, body: `{"error":{"message":"x"}}`}, false},
		{"http_400", "HTTP_STATUS_NOT_200", pfReply{status: 400, body: `{"error":{"message":"bad"}}`}, false},
		{"http_429", "HTTP_STATUS_NOT_200", pfReply{status: 429, headers: map[string]string{"Retry-After": "0"}}, false},
		{"redirect", "HTTP_STATUS_NOT_200", pfReply{status: 307, headers: map[string]string{"Location": "/v1/chat/completions?again=1"}}, false},
		{"model_mismatch", "MODEL_MISMATCH", pfReply{body: strings.Replace(pfToolCallResponse, `"model":"deepseek-v4.1-flash"`, `"model":"deepseek-flash"`, 1)}, false},
		{"usage_missing", "USAGE_MISSING_OR_INVALID", pfReply{body: strings.Replace(pfToolCallResponse, `,"usage":{"prompt_tokens":120,"completion_tokens":12,"total_tokens":132}`, ``, 1)}, false},
		{"usage_unknown_key", "USAGE_MISSING_OR_INVALID", pfReply{body: strings.Replace(pfToolCallResponse, `"total_tokens":132`, `"total_tokens":132,"prompt_cache_hit_tokens":0`, 1)}, false},
		{"reasoning_tokens", "REASONING_TOKENS_NONZERO", pfReply{body: strings.Replace(pfToolCallResponse, `"total_tokens":132`, `"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":5}`, 1)}, false},
		{"hidden_reasoning", "HIDDEN_REASONING_PRESENT", pfReply{body: withHidden}, false},
		{"no_tool_call", "TOOL_CALL_NOT_EXACTLY_ONE", pfReply{body: pfFinalResponse}, false},
		{"two_tool_calls", "TOOL_CALL_NOT_EXACTLY_ONE", pfReply{body: strings.Replace(pfToolCallResponse, `}}]}}]`, `}},{"id":"call_pf_2","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"B\"}"}}]}}]`, 1)}, false},
		{"disabled_tool", "RESPONSE_PROTOCOL_INVALID", pfReply{body: strings.Replace(pfToolCallResponse, `"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"`, `"name":"bash","arguments":"{\"command\":\"ls\"}"`, 1)}, false},
		{"sse", "CONTENT_TYPE_NOT_JSON", pfReply{contentType: "text/event-stream", body: "data: " + pfToolCallResponse}, false},
		{"error_envelope_200", "ERROR_ENVELOPE", pfReply{body: `{"error":{"message":"x"},` + pfToolCallResponse[1:]}, false},
		{"route_identity", "ROUTE_IDENTITY_MISMATCH", pfReply{body: pfToolCallResponse, headers: map[string]string{"X-Route": "other-channel"}}, true},
		{"drop", "TRANSPORT_ERROR", pfReply{drop: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPFProvider(t, false, func(n int64, _ *http.Request) pfReply {
				if n == 1 {
					return tc.rep
				}
				return pfReply{body: pfFinalResponse}
			})
			cfg := pfConfig(t, p.srv.URL)
			if tc.route {
				cfg.RouteIdentity = PreflightRouteIdentity{Mode: RouteIdentityHeaderEquals, Header: "X-Route", Expected: "deepseek-official"}
			}
			ev, b, err := pfRun(t, p, cfg)
			if !errors.Is(err, ErrPreflightStopped) || ev.Verdict != PreflightVerdictStopped || ev.StopReason != tc.want ||
				ev.StopAfterRequest != 1 || len(ev.Requests) != 1 || p.hits.Load() != 1 {
				t.Fatalf("want stop %s after request 1 with exactly 1 hit: verdict=%s reason=%s hits=%d err=%v", tc.want, ev.Verdict, ev.StopReason, p.hits.Load(), err)
			}
			if strings.Contains(string(b), "PRIVATE_COT") {
				t.Fatalf("hidden reasoning content persisted in evidence")
			}
		})
	}
}

func TestPreflightNoRetryOnTimeoutOrRequest2Failure(t *testing.T) {
	p := newPFProvider(t, false, func(int64, *http.Request) pfReply { return pfReply{sleep: 3 * time.Second, body: pfToolCallResponse} })
	cfg := pfConfig(t, p.srv.URL)
	cfg.TimeoutSeconds = 1
	ev, _, err := pfRun(t, p, cfg)
	if !errors.Is(err, ErrPreflightStopped) || ev.StopReason != "TIMEOUT" || p.hits.Load() != 1 {
		t.Fatalf("timeout must stop with exactly one hit: reason=%s hits=%d err=%v", ev.StopReason, p.hits.Load(), err)
	}
	p2 := newPFProvider(t, false, func(n int64, _ *http.Request) pfReply {
		if n == 1 {
			return pfReply{body: pfToolCallResponse}
		}
		return pfReply{status: 503, body: `{"error":{"message":"overloaded"}}`}
	})
	cfg2 := pfConfig(t, p2.srv.URL)
	ev2, _, err := pfRun(t, p2, cfg2)
	if !errors.Is(err, ErrPreflightStopped) || ev2.StopReason != "HTTP_STATUS_NOT_200" || ev2.StopAfterRequest != 2 || p2.hits.Load() != 2 {
		t.Fatalf("request-2 5xx must stop without retry: reason=%s after=%d hits=%d", ev2.StopReason, ev2.StopAfterRequest, p2.hits.Load())
	}
}

func TestPreflightRequest2InputCapRefusedBeforeSend(t *testing.T) {
	big := strings.Replace(pfToolCallResponse, `"content":null`, `"content":"`+strings.Repeat("x", 9000)+`"`, 1)
	p := newPFProvider(t, false, func(int64, *http.Request) pfReply { return pfReply{body: big} })
	cfg := pfConfig(t, p.srv.URL)
	ev, _, err := pfRun(t, p, cfg)
	if !errors.Is(err, ErrPreflightStopped) || ev.StopReason != "REQUEST2_INPUT_CAP_EXCEEDED" || ev.StopAfterRequest != 1 || p.hits.Load() != 1 {
		t.Fatalf("oversized request 2 must be refused before send: reason=%s hits=%d err=%v", ev.StopReason, p.hits.Load(), err)
	}
}

func TestPreflightCredentialEchoIsRedacted(t *testing.T) {
	p := newPFProvider(t, false, func(_ int64, r *http.Request) pfReply {
		return pfReply{status: 401, body: `{"error":{"message":"invalid key ` + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + `"}}`,
			headers: map[string]string{"X-Request-Id": r.Header.Get("Authorization")}}
	})
	cfg := pfConfig(t, p.srv.URL)
	ev, b, err := pfRun(t, p, cfg)
	if !errors.Is(err, ErrPreflightStopped) || !ev.Requests[0].CredentialRedacted || strings.Contains(string(b), "invalid key") {
		t.Fatalf("echoed credential not redacted: %s", b)
	}
}

func TestPreflightEvidenceTamperingFailsOfflineVerification(t *testing.T) {
	p := newPFProvider(t, false, pfHappy)
	cfg := pfConfig(t, p.srv.URL)
	_, raw, err := pfRun(t, p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, tamper := range map[string]func(*ProviderPreflightEvidence){
		"usage":   func(e *ProviderPreflightEvidence) { e.Requests[1].Usage.Prompt = 1 },
		"verdict": func(e *ProviderPreflightEvidence) { e.Verdict = PreflightVerdictStopped },
		"header":  func(e *ProviderPreflightEvidence) { e.Requests[0].ResponseHeaders["Authorization"] = "x" },
		"request2": func(e *ProviderPreflightEvidence) {
			e.Requests[1].RequestBody = strings.Replace(e.Requests[1].RequestBody, "DONE", "OK", 1)
		},
		"response1": func(e *ProviderPreflightEvidence) { e.Requests[0].ResponseBody = pfFinalResponse },
		"check":     func(e *ProviderPreflightEvidence) { e.Requests[1].Check = "HTTP_STATUS_NOT_200" },
		"config":    func(e *ProviderPreflightEvidence) { e.ConfigSHA256 = strings.Repeat("0", 64) },
		"route":     func(e *ProviderPreflightEvidence) { e.RouteIdentityVerified = false },
	} {
		var ev ProviderPreflightEvidence
		_ = json.Unmarshal(raw, &ev)
		tamper(&ev)
		b, _ := json.Marshal(ev)
		if _, err := VerifyProviderPreflightEvidence(cfg, b); !errors.Is(err, ErrPreflightEvidenceInvalid) {
			t.Errorf("%s: tampered evidence verified: %v", name, err)
		}
	}
}

func TestPreflightHiddenFieldNamesMatchParser(t *testing.T) {
	tools := StandardOpenAITools([]string{preflightTool})
	for _, name := range preflightHiddenFieldNames {
		body := strings.Replace(pfFinalResponse, `"content":"DONE"`, `"content":"DONE","`+name+`":"x"`, 1)
		out, err := ParseOpenAIChatResponse("application/json", []byte(body), FixedModelID, tools)
		if err != nil || !out.HiddenReasoningStripped {
			t.Errorf("%s: parser does not treat it as hidden reasoning (%v)", name, err)
		}
		if stored, stripped := projectPreflightResponse([]byte(body), true); len(stripped) != 1 || strings.Contains(string(stored), `"`+name+`"`) {
			t.Errorf("%s: not stripped from evidence", name)
		}
	}
}
