package exp002r

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const quotaSmall = `{"max_tokens":100,"messages":[{"content":"","role":"user"}],"model":"deepseek-v4.1-flash","stream":false}`
const quotaGood = `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60}}`
const quotaTag = "exp002r/paired_fork_pilot/prefork/task/s1"

func quotaCfg() ProxyConfig {
	return ProxyConfig{MaxRequests: 8, MaxTokens: 1000, MaxTokensPerBranch: 1000, MaxConcurrency: 2, RequestTimeout: 2 * time.Second}
}

func quotaOpen(t *testing.T, url, path string, c ProxyConfig) *AdmissionProxy {
	t.Helper()
	p, err := NewLoopbackMockAdmissionProxy(url, path, c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func quotaPost(p *AdmissionProxy, id, route, tag, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
	r.Header.Set("X-Request-ID", id)
	r.Header.Set("X-Exp-Tag", tag)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func quotaInvariants(t *testing.T, s ProxyState) {
	t.Helper()
	if tokens := s.TotalTokens + s.InFlightReservedTokens + s.UncertainLockedTokens; tokens < 0 || tokens > s.MaxTokens {
		t.Fatalf("token partitions exceeded cap: %+v", s)
	}
	if cost := s.SettledEstCostPicos + s.InFlightReservedCostPicos + s.UncertainLockedCostPicos; cost < 0 || cost > s.MaxCostPicos {
		t.Fatalf("quota partitions exceeded cap: %+v", s)
	}
}

func quotaRecv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("fixture barrier timed out")
		var zero T
		return zero
	}
}

// Astra's exact 237 + 237 reservations allow two requests. The two 600
// observations must remain visible separately, keeping the local quota at 474.
// The bounded 600 + 600 control instead sends one request and settles 600.
func TestQuotaCanonicalParallelReservations(t *testing.T) {
	for _, reserve := range []int64{237, 600} {
		t.Run(fmt.Sprint(reserve), func(t *testing.T) {
			entered, release := make(chan struct{}, 2), make(chan struct{})
			var hits atomic.Int64
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				io.WriteString(w, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":500,"completion_tokens":100,"total_tokens":600}}`)
			}))
			defer up.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			p := filepath.Join(t.TempDir(), "quota.json")
			cfg := quotaCfg()
			proxy := quotaOpen(t, up.URL, p, cfg)
			body := strings.Replace(quotaSmall, `"content":""`, `"content":"`+strings.Repeat("a", int(reserve)-32-100-len(quotaSmall))+`"`, 1)
			out := make(chan int, 2)
			post := func(id string) { out <- quotaPost(proxy, id, mockChatRoute, quotaTag, body).Code }
			go post("a")
			quotaRecv(t, entered)
			if s := proxy.StateSnapshot(); s.InFlightReservedTokens != reserve {
				t.Fatalf("first reservation=%d want %d", s.InFlightReservedTokens, reserve)
			}
			// Restart while a real reservation is in flight; a fresh handle
			// cannot resume or send a duplicate while the outcome is unknown.
			if _, err := NewLoopbackMockAdmissionProxy(up.URL, p, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
				t.Fatalf("unresolved restart: %v", err)
			}
			go post("b")
			if reserve == 600 {
				if code := quotaRecv(t, out); code != 429 {
					t.Fatalf("second request=%d, want pre-dial 429", code)
				}
				close(release)
				if code := quotaRecv(t, out); code != 200 {
					t.Fatalf("first request=%d, want 200", code)
				}
				s := proxy.StateSnapshot()
				quotaInvariants(t, s)
				if hits.Load() != 1 || s.TotalTokens != 600 || s.Halted || s.UncertainLockedTokens != 0 {
					t.Fatalf("bounded control settled incorrectly: %+v hits=%d", s, hits.Load())
				}
				return
			}
			quotaRecv(t, entered)
			if s := proxy.StateSnapshot(); s.InFlightReservedTokens != 474 || s.TotalTokens != 0 {
				t.Fatalf("in-flight partition wrong: %+v", s)
			}
			close(release)
			for range 2 {
				if code := quotaRecv(t, out); code != 502 {
					t.Fatalf("overrun request=%d, want 502", code)
				}
			}
			restart := quotaOpen(t, up.URL, p, cfg)
			s := restart.StateSnapshot()
			quotaInvariants(t, s)
			if !s.Halted || s.TotalTokens != 0 || s.UncertainLockedTokens != 474 || s.InFlightReservedTokens != 0 || len(s.Ledger) != 2 {
				t.Fatalf("incorrect overrun partition: %+v", s)
			}
			for _, e := range s.Ledger {
				if e.Status != ledgerOverrun || e.ReservedTokens != 237 || e.ObservedUsage == nil ||
					e.ObservedUsage.Prompt != 500 || e.ObservedUsage.Total != 600 || e.ObservedCostPicos == nil || *e.ObservedCostPicos != 364_000_000 {
					t.Fatalf("lost original reservation or actual observation: %+v", e)
				}
			}
			if code := quotaPost(restart, "c", mockChatRoute, quotaTag, body).Code; code != 503 || hits.Load() != 2 {
				t.Fatalf("restart after actual overrun: code=%d hits=%d", code, hits.Load())
			}
		})
	}
}

func TestQuotaAstraSettlementPaths(t *testing.T) {
	// Include both statuses for error accounting; protocol faults and losses
	// must retain the entire original reservation, including cost.
	for _, tc := range []struct {
		name         string
		status, want int
		body         string
		halt         bool
	}{
		{"4xx_with_usage", 429, 429, `{"error":"REMOTE_SECRET","usage":{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60}}`, false},
		{"5xx_with_usage", 500, 500, `{"error":"REMOTE_SECRET","usage":{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60}}`, false},
		{"4xx_unknown", 400, 502, `{"error":"REMOTE_SECRET"}`, true},
		{"429_no_usage", 429, 502, `{"error":"REMOTE_SECRET"}`, true},
		{"5xx_unknown", 503, 502, `{"error":"REMOTE_SECRET"}`, true},
		{"inconsistent_total", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":60}}`, true},
		{"extra_usage", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":6,"completion_tokens_details":{"reasoning_tokens":44}}}`, true},
		{"missing_usage", 200, 502, `{"model":"deepseek-v4.1-flash"}`, true},
		{"duplicate_usage_keys", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":20,"PRompt_tokens":30,"completion_tokens":6}}`, true},
		{"cache_exceeds_prompt", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":6,"cached_tokens":11}}`, true},
		{"cache_disagreement", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":6,"cached_tokens":2,"prompt_tokens_details":{"cached_tokens":1}}}`, true},
		{"invalid_cache", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":10,"completion_tokens":6,"cached_tokens":-1}}`, true},
		{"total_negative_zero", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":-0}}`, true},
		{"token_overflow", 200, 502, `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":9223372036854775807,"completion_tokens":1}}`, true},
		{"trailing_response_json", 200, 502, quotaGood + `{}`, true},
		{"truncated_json", 200, 502, quotaGood[:len(quotaGood)-1], true},
		{"sse_reply", 200, 502, "data: [DONE]\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int64
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					if tc.name == "sse_reply" {
						w.Header().Set("Content-Type", "text/event-stream")
					}
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.body)
					return
				}
				io.WriteString(w, quotaGood)
			}))
			defer up.Close()
			path := filepath.Join(t.TempDir(), "s.json")
			c := quotaCfg()
			p := quotaOpen(t, up.URL, path, c)
			w := quotaPost(p, "a", mockChatRoute, quotaTag, quotaSmall)
			if w.Code != tc.want || strings.Contains(w.Body.String(), "REMOTE_SECRET") {
				t.Fatalf("first reply code=%d body=%s, want %d without upstream error body", w.Code, w.Body, tc.want)
			}
			p = quotaOpen(t, up.URL, path, c)
			s := p.StateSnapshot()
			quotaInvariants(t, s)
			if tc.halt {
				if !p.IsStopped() || s.TotalTokens != 0 || s.UncertainLockedTokens != 237 || s.UncertainLockedCostPicos != 160_720_000 ||
					s.Ledger[0].Status != ledgerUncertain || s.Ledger[0].ObservedUsage != nil ||
					quotaPost(p, "b", mockChatRoute, quotaTag, quotaSmall).Code != 503 || hits.Load() != 1 {
					t.Fatalf("uncertain restart state: %+v hits=%d", s, hits.Load())
				}
			} else if p.IsStopped() || s.TotalTokens != 60 || s.SettledEstCostPicos != 36_400_000 || s.UncertainLockedTokens != 0 ||
				s.Ledger[0].Status != ledgerError || s.Ledger[0].ObservedUsage == nil || s.Ledger[0].ObservedUsage.Total != 60 ||
				quotaPost(p, "b", mockChatRoute, quotaTag, quotaSmall).Code != 200 || hits.Load() != 2 {
				t.Fatalf("billable error was not settled: %+v hits=%d", s, hits.Load())
			}
		})
	}
}

func TestQuotaRefusalAndLocalDollars(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, quotaGood)
	}))
	defer up.Close()
	path := filepath.Join(t.TempDir(), "s.json")
	c := quotaCfg()
	if _, err := NewAdmissionProxy(up.URL, path, c); !errors.Is(err, ErrUntrustedUpstream) {
		t.Fatalf("an arbitrary loopback address is not metering evidence: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown provider touched ledger: %v", err)
	}
	c.MaxCostUSD, c.WorstCaseInputUSDPer1M, c.WorstCaseOutputUSDPer1M = 15, 100_000, 100_000
	p := quotaOpen(t, up.URL, path, c)
	for _, tc := range []struct {
		name, route, tag, body string
		status                 int
	}{
		{"sse_request", mockChatRoute, quotaTag, strings.Replace(quotaSmall, "false", "true", 1), 400},
		{"recovery_without_origin", mockChatRoute, strings.Replace(quotaTag, "prefork", "recovery", 1), quotaSmall, 403},
		{"unbound_route", mockChatRoute + "?fallback=true", quotaTag, quotaSmall, 404},
		{"ambiguous_limit", mockChatRoute, quotaTag, strings.Replace(quotaSmall, `"max_tokens":100`, `"max_tokens":100,"max_completion_tokens":999`, 1), 400},
		{"multiple_completions", mockChatRoute, quotaTag, strings.Replace(quotaSmall, `"max_tokens":100`, `"max_tokens":100,"n":2`, 1), 400},
		{"local_$15", mockChatRoute, quotaTag, quotaSmall, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := quotaPost(p, tc.name, tc.route, tc.tag, tc.body)
			if w.Code != tc.status || (tc.status == 429 && !strings.Contains(w.Body.String(), "COST_BUDGET_EXHAUSTED")) {
				t.Fatalf("response %d %s, want %d", w.Code, w.Body, tc.status)
			}
		})
	}
	s := p.StateSnapshot()
	if s.MaxCostUSD != 15 || s.MaxCostPicos != 15_000_000_000_000 || s.ActualCostStatus != ActualCostUnknown || s.TotalForwarded != 0 || hits.Load() != 0 {
		t.Fatalf("local quota is not a supplier spend limit: %+v hits=%d", s, hits.Load())
	}
}

func TestQuotaRealMockMinimumAndFrozenContract(t *testing.T) {
	// The mock's synthetic prompt count is bigger than wire bytes + 32.
	// Using the generic fixture formula would reserve less than its usage.
	m := &MockProvider{}
	p := filepath.Join(t.TempDir(), "s.json")
	cfg := quotaCfg()
	proxy, err := NewInProcessMockAdmissionProxy(m, p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(quotaSmall, `"stream":false`, `"stream":false,"thinking":{"type":"disabled"},"tools":[{"type":"function","function":{"name":"bash"}}]`, 1)
	short := strings.Replace(body, `"max_tokens":100`, `"max_tokens":63`, 1)
	if w := quotaPost(proxy, "short", mockChatRoute, quotaTag, short); w.Code != 400 || m.Hits() != 0 {
		t.Fatalf("mock does not enforce max_tokens=63: %d %s", w.Code, w.Body)
	}
	if w := quotaPost(proxy, "normal", mockChatRoute, quotaTag, body); w.Code != 200 || m.Hits() != 1 {
		t.Fatalf("known mock refused: %d %s", w.Code, w.Body)
	}
	s := proxy.StateSnapshot()
	e := s.Ledger[0]
	if e.Bounds.Input != 415 || e.Bounds.Output != 100 || e.Bounds.Extra != 0 || s.TotalTokens != 479 || s.TotalCachedTokens != 240 || s.SettledEstCostPicos != 286_160_000 {
		t.Fatalf("synthetic mock bound or cache tariff incorrect: %+v", s)
	}
	for _, mutate := range []func(*ProxyConfig){
		func(c *ProxyConfig) { c.WorstCaseInputUSDPer1M = 0.55 },
		func(c *ProxyConfig) { c.WorstCaseOutputUSDPer1M = 0.83 },
		func(c *ProxyConfig) { c.ThinkingReserveTokens++ },
	} {
		changed := cfg
		mutate(&changed)
		if _, err := NewInProcessMockAdmissionProxy(m, p, changed); !errors.Is(err, ErrBudgetStateUncertain) {
			t.Fatalf("changed contract accepted on restart: %v", err)
		}
	}
	if _, err := NewLoopbackMockAdmissionProxy("http://127.0.0.1:19999", p, cfg); !errors.Is(err, ErrBudgetStateUncertain) {
		t.Fatalf("changed upstream accepted on restart: %v", err)
	}
	proxy, err = NewInProcessMockAdmissionProxy(m, p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if w := quotaPost(proxy, "normal", mockChatRoute, quotaTag, body); w.Code != 409 || m.Hits() != 1 {
		t.Fatalf("restart resent duplicate: %d %s", w.Code, w.Body)
	}
}

func TestQuotaDurabilityFaultPaths(t *testing.T) {
	for _, mode := range []string{"response_lost", "read_timeout", "interrupted_body", "admission_fsync", "commit_fsync", "owner_stop", "owner_stop_fsync"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int64
			var failSync atomic.Bool
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				switch mode {
				case "response_lost":
					panic(http.ErrAbortHandler) // connection closes without a response
				case "read_timeout":
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				case "interrupted_body":
					w.Header().Set("Content-Length", "200")
				case "commit_fsync":
					failSync.Store(true)
				}
				io.WriteString(w, quotaGood)
			}))
			defer up.Close()
			cfg := quotaCfg()
			cfg.RequestTimeout = 90 * time.Millisecond
			cfg.ThinkingReserveTokens = 55
			cfg.SyncHook = func(f *os.File) error {
				if failSync.Load() {
					return errors.New("injected state sync failure")
				}
				return f.Sync()
			}
			path := filepath.Join(t.TempDir(), "s.json")
			p := quotaOpen(t, up.URL, path, cfg)
			if mode == "admission_fsync" || mode == "owner_stop_fsync" {
				failSync.Store(true)
			}
			ownerStop := mode == "owner_stop" || mode == "owner_stop_fsync"
			if ownerStop {
				if err := p.Stop("owner stop test"); (err != nil) != failSync.Load() {
					t.Fatalf("owner stop returned unexpected persistence result: %v", err)
				}
			}
			w := quotaPost(p, "first", mockChatRoute, quotaTag, quotaSmall)
			wantCode, wantHits := 502, int64(1)
			if mode == "read_timeout" {
				wantCode = 504
			}
			if mode == "admission_fsync" || ownerStop {
				wantHits = 0
			}
			if strings.HasSuffix(mode, "_fsync") || ownerStop {
				wantCode = 503
			}
			s := p.StateSnapshot()
			quotaInvariants(t, s)
			if w.Code != wantCode || hits.Load() != wantHits || !s.Halted || s.TotalTokens != 0 || s.SettledEstCostPicos != 0 || s.InFlightReservedTokens != 0 {
				t.Fatalf("fault %s: http=%d want=%d hits=%d want=%d ledger=%+v", mode, w.Code, wantCode, hits.Load(), wantHits, s)
			}
			if !ownerStop && (s.UncertainLockedTokens != 292 || s.UncertainLockedCostPicos != 206_920_000 || s.Ledger[0].ReservedTokens != 292) {
				t.Fatalf("fault %s released original reservation: %+v", mode, s)
			}
			cfg.SyncHook = nil
			again, err := NewLoopbackMockAdmissionProxy(up.URL, path, cfg)
			if strings.HasSuffix(mode, "_fsync") {
				if !errors.Is(err, ErrBudgetStateUncertain) {
					t.Fatalf("failed fsync opened stale state: %v", err)
				}
				if mode == "commit_fsync" {
					durable, err := readProxyState(path)
					if err != nil || durable.InFlightReservedTokens != 292 || durable.SettledEstCostPicos != 0 {
						t.Fatalf("last durable state lost the reservation: in-flight=%d err=%v", durable.InFlightReservedTokens, err)
					}
				}
			} else if err != nil || !again.IsStopped() || quotaPost(again, "next", mockChatRoute, quotaTag, quotaSmall).Code != 503 || hits.Load() != wantHits {
				t.Fatalf("fault %s did not durably stop: err=%v hits=%d", mode, err, hits.Load())
			}
		})
	}
}

func TestQuotaIndependentBoundsAndNoFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		status   int
		want     int
		observed *ProviderUsage
	}{
		{"output_only_overrun", `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":1,"completion_tokens":101,"total_tokens":102}}`, 200, 502, &ProviderUsage{Prompt: 1, Completion: 101, Total: 102}},
		{"extra_only_overrun", `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":1,"completion_tokens":1,"extra_tokens":3,"total_tokens":5}}`, 200, 502, &ProviderUsage{Prompt: 1, Completion: 1, Extra: 3, Total: 5}},
		{"valid_extra_and_subsets", `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":50,"cached_tokens":20,"completion_tokens":10,"completion_tokens_details":{"reasoning_tokens":3},"extra_tokens":2,"total_tokens":62}}`, 200, 200, &ProviderUsage{Prompt: 50, Cached: 20, Completion: 10, Reasoning: 3, Extra: 2, Total: 62}},
		{"reported_bill_overflows_local_cost", `{"model":"deepseek-v4.1-flash","usage":{"prompt_tokens":9223372036854775807,"completion_tokens":0}}`, 200, 502, &ProviderUsage{Prompt: 9223372036854775807, Total: 9223372036854775807}},
		{"no_redirect_or_fallback", `{"error":"local redirect"}`, 302, 502, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits, fallback atomic.Int64
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fallback.Add(1) }))
			defer other.Close()
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tc.status == 302 {
					w.Header().Set("Location", other.URL+mockChatRoute)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer up.Close()
			path := filepath.Join(t.TempDir(), "s.json")
			cfg := quotaCfg()
			cfg.ThinkingReserveTokens = 2
			p := quotaOpen(t, up.URL, path, cfg)
			w := quotaPost(p, "a", mockChatRoute, quotaTag, quotaSmall)
			if w.Code != tc.want || hits.Load() != 1 || fallback.Load() != 0 {
				t.Fatalf("first=%d want=%d hits=%d fallback=%d", w.Code, tc.want, hits.Load(), fallback.Load())
			}
			s := quotaOpen(t, up.URL, path, cfg).StateSnapshot()
			e := s.Ledger[0]
			if (e.ObservedUsage == nil) != (tc.observed == nil) || (tc.observed != nil && *e.ObservedUsage != *tc.observed) {
				t.Fatalf("misrepresented provider usage: %+v", e.ObservedUsage)
			}
			if tc.want == 200 {
				if s.TotalTokens != 62 || s.TotalCachedTokens != 20 || s.TotalExtraTokens != 2 || s.UncertainLockedTokens != 0 || s.SettledEstCostPicos != 38_080_000 {
					t.Fatalf("invalid extra/subset settlement: %+v", s)
				}
			} else if !s.Halted || s.TotalTokens != 0 || s.UncertainLockedTokens != 239 || (tc.observed != nil && e.Status != ledgerOverrun) {
				t.Fatalf("overrun/loss not retained: %+v", s)
			}
			if tc.name == "reported_bill_overflows_local_cost" && e.ObservedCostPicos != nil {
				t.Fatalf("wrapped cost observation: %d", *e.ObservedCostPicos)
			}
			quotaInvariants(t, s)
		})
	}
}
