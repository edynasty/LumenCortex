package exp002r

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
)

func TestDeepSeekWireUnifiedWithStage1AndPreflight(t *testing.T) {
	req1, err := buildDeepSeekPreflightRequest("", "")
	if err != nil {
		t.Fatalf("buildDeepSeekPreflightRequest(1): %v", err)
	}
	sample, err := stage1DeepSeekSampleRequest()
	if err != nil {
		t.Fatalf("stage1DeepSeekSampleRequest: %v", err)
	}
	for name, body := range map[string][]byte{"preflight_req1": req1, "stage1_sample": sample} {
		obj, err := parseObject(body)
		if err != nil {
			t.Fatalf("%s parseObject: %v", name, err)
		}
		if string(obj["model"]) != `"`+deepseekPreflightModel+`"` {
			t.Fatalf("%s model = %s", name, obj["model"])
		}
		if _, hasTemp := obj["temperature"]; hasTemp {
			t.Fatalf("%s temperature must be omitted (provider_default_omitted), got %s", name, obj["temperature"])
		}
		if string(obj["stream"]) != "true" {
			t.Fatalf("%s stream = %s, want true", name, obj["stream"])
		}
		streamOpts, err := parseObject(obj["stream_options"])
		if err != nil || string(streamOpts["include_usage"]) != "true" {
			t.Fatalf("%s stream_options = %s, want {\"include_usage\":true}", name, obj["stream_options"])
		}
		thinking, err := parseObject(obj["thinking"])
		if err != nil || string(thinking["type"]) != `"enabled"` {
			t.Fatalf("%s thinking = %s, want {\"type\":\"enabled\"}", name, obj["thinking"])
		}
		if string(obj["reasoning_effort"]) != `"high"` {
			t.Fatalf("%s reasoning_effort = %s, want \"high\"", name, obj["reasoning_effort"])
		}
		for _, forbidden := range []string{"thinking_effort", "top_p", "top_k"} {
			if _, ok := obj[forbidden]; ok {
				t.Fatalf("%s contains forbidden key %s", name, forbidden)
			}
		}
	}
}

func TestDeepSeekUsageParserStrict(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantOK     bool
		wantCached int64
		wantReason int64
	}{
		{
			name:       "openai_prompt_tokens_details",
			raw:        `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":60,"audio_tokens":0},"completion_tokens_details":{"reasoning_tokens":0,"audio_tokens":0}}`,
			wantOK:     true,
			wantCached: 60,
		},
		{
			name:       "deepseek_native_hit_miss",
			raw:        `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_cache_hit_tokens":75,"prompt_cache_miss_tokens":25}`,
			wantOK:     true,
			wantCached: 75,
		},
		{
			name:       "consistent_native_and_details",
			raw:        `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_cache_hit_tokens":75,"prompt_cache_miss_tokens":25,"prompt_tokens_details":{"cached_tokens":75}}`,
			wantOK:     true,
			wantCached: 75,
		},
		{
			name:   "conflicting_cache_aliases",
			raw:    `{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":75,"prompt_tokens_details":{"cached_tokens":50}}`,
			wantOK: false,
		},
		{
			name:   "hit_plus_miss_mismatch",
			raw:    `{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":75,"prompt_cache_miss_tokens":10}`,
			wantOK: false,
		},
		{
			name:   "unknown_top_level_key",
			raw:    `{"prompt_tokens":100,"completion_tokens":20,"surprise_tokens":5}`,
			wantOK: false,
		},
		{
			name:       "cold_start_missing_cache_details_not_fabricated",
			raw:        `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}`,
			wantOK:     true,
			wantCached: 0,
		},
		{
			name:       "nonzero_reasoning_parsed_for_rejection",
			raw:        `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":5}}`,
			wantOK:     true,
			wantReason: 5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs, pu, _, faults := parseDeepSeekUsageStrict(json.RawMessage(tc.raw))
			ok := len(faults) == 0 && obs != nil && pu != nil
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want=%v faults=%v", ok, tc.wantOK, faults)
			}
			if ok {
				if pu.Cached != tc.wantCached || pu.Reasoning != tc.wantReason {
					t.Fatalf("got cached=%d reason=%d, want cached=%d reason=%d", pu.Cached, pu.Reasoning, tc.wantCached, tc.wantReason)
				}
				if tc.name == "cold_start_missing_cache_details_not_fabricated" {
					if obs.Cached != nil || obs.CacheCounterPresent || pu.CacheCounterObserved {
						t.Fatalf("cold start must not fabricate cache counter: obs=%+v pu=%+v", obs, pu)
					}
				} else if obs.Cached == nil || !obs.CacheCounterPresent || !pu.CacheCounterObserved {
					t.Fatalf("expected observed cache counter: obs=%+v pu=%+v", obs, pu)
				}
			}
		})
	}
}

func TestDeepSeekProjectionHandlesHiddenReasoningAndReflection(t *testing.T) {
	const cred = "sk-deepseek-test-secret-0123456789"
	// Empty reasoning_content with reasoning_tokens=0 is stripped cleanly.
	cleanResp := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Done.","reasoning_content":""}}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_tokens_details":{"cached_tokens":80},"completion_tokens_details":{"reasoning_tokens":0}}}`
	body, u, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(cleanResp), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil || u == nil || u.Cached != 80 {
		t.Fatalf("expected clean projection, got err=%v usage=%+v", err, u)
	}
	parsed, err := ParseOpenAIChatResponse("application/json", body, deepseekPreflightModel, StandardOpenAITools(nil))
	if err != nil || parsed.HiddenReasoningStripped || parsed.Usage.PromptTokensDetails.CachedTokens != 80 {
		t.Fatalf("ParseOpenAIChatResponse unexpected: %+v err=%v", parsed, err)
	}

	// Non-empty reasoning_content on choices[0].message in thinking-enabled mode
	// MUST be captured into Core Echo (in-memory only) and NEVER appear in ProjectedBody.
	thinkingResp := strings.Replace(cleanResp, `"reasoning_content":""`, `"reasoning_content":"secret thought"`, 1)
	thinkingBody, thinkingUsage, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(thinkingResp), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil || thinkingUsage == nil {
		t.Fatalf("expected thinking-enabled reasoning_content to project cleanly without leaking, got err=%v usage=%+v", err, thinkingUsage)
	}
	if bytes.Contains(thinkingBody, []byte("secret thought")) || bytes.Contains(thinkingBody, []byte("reasoning_content")) {
		t.Fatalf("ProjectedBody MUST NOT contain reasoning_content or its text: %s", thinkingBody)
	}
	parsedThinking, err := ParseOpenAIChatResponse("application/json", thinkingBody, deepseekPreflightModel, StandardOpenAITools(nil))
	if err != nil || parsedThinking.HiddenReasoningStripped || parsedThinking.Content != "Done." {
		t.Fatalf("unexpected parsed thinking projection: %+v err=%v", parsedThinking, err)
	}

	// Non-standard hidden field (e.g. "thinking") on message MUST still halt globally.
	unexpectedHiddenResp := strings.Replace(cleanResp, `"reasoning_content":""`, `"thinking":"secret thought"`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(unexpectedHiddenResp), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected DEEPSEEK_HIDDEN_REASONING_DETECTED on unexpected hidden field, got %v", err)
	}

	// Non-empty reasoning_content directly under choices[0] MUST still halt globally.
	choiceHiddenResp := strings.Replace(cleanResp, `"index":0,`, `"index":0,"reasoning_content":"choice secret",`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(choiceHiddenResp), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected choice-level DEEPSEEK_HIDDEN_REASONING_DETECTED, got %v", err)
	}

	// Cold-start response without prompt_tokens_details MUST succeed without
	// fabricating an observed cache counter (CacheCounterObserved=false, Cached=0).
	noCacheResp := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Done."}}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`
	if _, uNoCache, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(noCacheResp), deepseekPreflightModel, deepseekPreflightModel, cred); err != nil || uNoCache == nil || uNoCache.Cached != 0 || uNoCache.CacheCounterObserved {
		t.Fatalf("expected cold-start success with CacheCounterObserved=false, got err=%v usage=%+v", err, uNoCache)
	}
	// Conflicting cache counters MUST refuse with errMeterUsage.
	conflictCacheResp := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Done."}}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_cache_hit_tokens":75,"prompt_tokens_details":{"cached_tokens":50}}}`
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(conflictCacheResp), deepseekPreflightModel, deepseekPreflightModel, cred); err != errMeterUsage {
		t.Fatalf("expected errMeterUsage on conflicting cache counters, got err=%v", err)
	}

	// Non-zero reasoning_tokens <= completion_tokens MUST succeed without double-counting.
	reasonTokResp := strings.Replace(cleanResp, `"reasoning_tokens":0`, `"reasoning_tokens":3`, 1)
	reasonBody, uReason, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(reasonTokResp), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil || uReason == nil || uReason.Reasoning != 3 || uReason.Completion != 5 || uReason.Total != 105 {
		t.Fatalf("expected valid reasoning_tokens=3 subset of completion=5 (total=105), got err=%v usage=%+v", err, uReason)
	}
	parsedReason, err := ParseOpenAIChatResponse("application/json", reasonBody, deepseekPreflightModel, StandardOpenAITools(nil))
	if err != nil || parsedReason.Usage.CompletionTokensDetails.ReasoningTokens != 3 || parsedReason.Usage.CompletionTokens != 5 || parsedReason.Usage.TotalTokens != 105 {
		t.Fatalf("expected parsed reasoning_tokens=3 without double counting, got %+v err=%v", parsedReason.Usage, err)
	}

	// reasoning_tokens > completion_tokens MUST fail closed with errMeterUsage.
	badReasonTokResp := strings.Replace(cleanResp, `"reasoning_tokens":0`, `"reasoning_tokens":6`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(badReasonTokResp), deepseekPreflightModel, deepseekPreflightModel, cred); err != errMeterUsage {
		t.Fatalf("expected errMeterUsage when reasoning_tokens > completion_tokens, got %v", err)
	}

	// Reflected credential in content OR reasoning_content MUST halt.
	reflectedResp := strings.Replace(cleanResp, `"Done."`, `"`+cred+`"`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(reflectedResp), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" {
		t.Fatalf("expected DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION, got %v", err)
	}
	reflectedRC := strings.Replace(cleanResp, `"reasoning_content":""`, `"reasoning_content":"leak `+cred+`"`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(reflectedRC), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" {
		t.Fatalf("expected DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION inside reasoning_content, got %v", err)
	}
}

func TestDeepSeekPreflightAndStage1LiveGuards(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.URL.Path != deepseekPreflightRoute || r.Header.Get("Authorization") != "Bearer sk-deepseek-live-fixture-0123456789" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Client-Request-Id", "req-ds-fixture-01")
		if n == 1 {
			_, _ = w.Write([]byte(`{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","reasoning_content":"fixture req1 private reasoning","content":null,"tool_calls":[{"id":"call_ds_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]}}],"usage":{"prompt_tokens":320,"completion_tokens":44,"total_tokens":364,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":320,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":20}}}`))
			return
		}
		reqBody, _ := io.ReadAll(r.Body)
		if !bytes.Contains(reqBody, []byte(`"reasoning_content":"fixture req1 private reasoning"`)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","reasoning_content":"fixture req2 reasoning","content":"DONE"}}],"usage":{"prompt_tokens":380,"completion_tokens":14,"total_tokens":394,"prompt_cache_hit_tokens":300,"prompt_cache_miss_tokens":80,"prompt_tokens_details":{"cached_tokens":300},"completion_tokens_details":{"reasoning_tokens":10}}}`))
	}))
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	binSHA, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatalf("preflightExecutableSHA256: %v", err)
	}
	now := time.Now().UTC()
	pfRoot := filepath.Join(t.TempDir(), "ds-pf")
	if err := os.Mkdir(pfRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	pfApproval := deepseekPreflightApproval{
		Schema:                  deepseekPreflightApprovalSchema,
		AuthorizationID:         "ds-pf-fixture-001",
		RiskAcceptance:          haikuRiskAcceptance,
		ExecutableSHA256:        binSHA,
		Endpoint:                srv.URL + deepseekPreflightRoute,
		ExpectedResponseModel:   deepseekPreflightModel,
		IssuedAt:                now.Add(-time.Minute),
		ExpiresAt:               now.Add(time.Hour),
		ReserveUSDCents:         [2]int64{10, 10},
		BudgetUSDCents:          20,
		ObservedInputStopTokens: [2]int64{4096, 8192},
	}
	rawPF, _ := json.Marshal(pfApproval)
	if err := os.WriteFile(filepath.Join(pfRoot, "approval.json"), rawPF, 0o600); err != nil {
		t.Fatal(err)
	}
	pf := deepseekPreflight{
		root:   pfRoot,
		now:    func() time.Time { return now },
		key:    func() string { return "sk-deepseek-live-fixture-0123456789" },
		roots:  &tls.Config{RootCAs: roots},
		record: writeExclusiveRecord,
	}
	dir, err := pf.run(context.Background())
	if err != nil {
		t.Fatalf("deepseek preflight run failed: %v (dir=%s)", err, dir)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected exactly 2 preflight requests, got %d", hits.Load())
	}
	// Replay of same authorization MUST be refused with zero additional dials.
	if _, err := pf.run(context.Background()); err != ErrPreflightAuthorizationConsumed {
		t.Fatalf("expected ErrPreflightAuthorizationConsumed, got %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("replay must make zero dials, got %d", hits.Load())
	}

	// Stage 1 refusal without valid approval / preflight mismatch.
	s1Root := filepath.Join(t.TempDir(), "ds-s1")
	if err := os.Mkdir(s1Root, 0o700); err != nil {
		t.Fatal(err)
	}
	s1 := deepseekStage1{
		root:          s1Root,
		preflightRoot: pfRoot,
		now:           func() time.Time { return now },
		key:           func() string { return "sk-deepseek-live-fixture-0123456789" },
		roots:         roots,
		record:        writeExclusiveRecord,
	}
	if _, err := s1.run(context.Background(), locateStage1CorpusRoot(t)); err != ErrHaikuStage1Locked {
		t.Fatalf("expected ErrHaikuStage1Locked without approval, got %v", err)
	}

	// Stage 1 describe succeeds cleanly on CGO_ENABLED=1.
	var descBuf bytes.Buffer
	if err := DescribeDeepSeekStage1(&descBuf, locateStage1CorpusRoot(t)); err != nil {
		t.Fatalf("DescribeDeepSeekStage1: %v", err)
	}
	if !strings.Contains(descBuf.String(), `"corpus_files_verified":123`) {
		t.Fatalf("DescribeDeepSeekStage1 missing corpus count: %s", descBuf.String())
	}

	// Verify Gate A NewAdmissionProxy remains strictly locked.
	if _, err := NewAdmissionProxy(srv.URL, filepath.Join(t.TempDir(), "state.json"), ProxyConfig{}); err != ErrUntrustedUpstream {
		t.Fatalf("NewAdmissionProxy must stay locked, got %v", err)
	}
}

func TestDeepSeekPreflightStopsOnRequest1Failure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
	}))
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	binSHA, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pfRoot := filepath.Join(t.TempDir(), "ds-pf-fail")
	if err := os.Mkdir(pfRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	pfApproval := deepseekPreflightApproval{
		Schema:                  deepseekPreflightApprovalSchema,
		AuthorizationID:         "ds-pf-fail-001",
		RiskAcceptance:          haikuRiskAcceptance,
		ExecutableSHA256:        binSHA,
		Endpoint:                srv.URL + deepseekPreflightRoute,
		ExpectedResponseModel:   deepseekPreflightModel,
		IssuedAt:                now.Add(-time.Minute),
		ExpiresAt:               now.Add(time.Hour),
		ReserveUSDCents:         [2]int64{10, 10},
		BudgetUSDCents:          20,
		ObservedInputStopTokens: [2]int64{4096, 8192},
	}
	rawPF, _ := json.Marshal(pfApproval)
	if err := os.WriteFile(filepath.Join(pfRoot, "approval.json"), rawPF, 0o600); err != nil {
		t.Fatal(err)
	}
	pf := deepseekPreflight{
		root:   pfRoot,
		now:    func() time.Time { return now },
		key:    func() string { return "sk-deepseek-live-fixture-0123456789" },
		roots:  &tls.Config{RootCAs: roots},
		record: writeExclusiveRecord,
	}
	dir, err := pf.run(context.Background())
	if err == nil || err.Error() != "HTTP_400" {
		t.Fatalf("expected HTTP_400 stop, got %v (dir=%s)", err, dir)
	}
	if hits.Load() != 1 {
		t.Fatalf("must stop immediately after req 1 failure, got %d hits", hits.Load())
	}
}

func TestStage1DeepSeekOfflinePairedFork(t *testing.T) {
	corpusRoot := locateStage1CorpusRoot(t)
	mock, err := NewMockProvider(corpusRoot)
	if err != nil {
		t.Fatalf("NewMockProvider: %v", err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != deepseekPreflightRoute || r.Header.Get("Authorization") != "Bearer "+haikuFixtureCredential {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		var wire map[string]any
		if err := json.Unmarshal(body.Bytes(), &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if wire["model"] != deepseekPreflightModel || wire["stream"] != true || wire["reasoning_effort"] != "high" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if _, hasTemp := wire["temperature"]; hasTemp {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// Adapt Core provider/openai thinking-enabled streaming wire request to Gate A's non-streaming mock.
		wire["model"] = FixedModelID
		wire["stream"] = false
		wire["temperature"] = 0
		wire["thinking"] = map[string]string{"type": ThinkingDisabled}
		delete(wire, "stream_options")
		delete(wire, "reasoning_effort")
		if msgs, ok := wire["messages"].([]any); ok {
			for _, rawMsg := range msgs {
				if m, ok := rawMsg.(map[string]any); ok {
					delete(m, "reasoning_content")
				}
			}
		}
		rewritten, err := json.Marshal(wire)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		r2 := r.Clone(r.Context())
		r2.Body = io.NopCloser(bytes.NewReader(rewritten))
		rec := httptest.NewRecorder()
		mock.ServeHTTP(rec, r2)
		if rec.Code != http.StatusOK {
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		var mockResp struct {
			Choices []struct {
				FinishReason string        `json:"finish_reason"`
				Message      OpenAIMessage `json:"message"`
			} `json:"choices"`
			Usage json.RawMessage `json:"usage"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &mockResp); err != nil || len(mockResp.Choices) != 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ch := mockResp.Choices[0]
		delta := map[string]any{"role": "assistant"}
		if ch.Message.Content != "" {
			delta["content"] = ch.Message.Content
		}
		if len(ch.Message.ToolCalls) > 0 {
			var tcs []map[string]any
			for i, tc := range ch.Message.ToolCalls {
				tcs = append(tcs, map[string]any{
					"index": i,
					"id":    tc.ID,
					"type":  tc.Type,
					"function": map[string]string{
						"name":      tc.Function.Name,
						"arguments": tc.Function.Arguments,
					},
				})
			}
			delta["tool_calls"] = tcs
		}
		chunk1, _ := json.Marshal(map[string]any{
			"id": "mock-sse-1", "object": "chat.completion.chunk", "model": deepseekPreflightModel,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
		})
		chunk2, _ := json.Marshal(map[string]any{
			"id": "mock-sse-1", "object": "chat.completion.chunk", "model": deepseekPreflightModel,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": ch.FinishReason}},
		})
		chunk3, _ := json.Marshal(map[string]any{
			"id": "mock-sse-1", "object": "chat.completion.chunk", "model": deepseekPreflightModel,
			"choices": []any{}, "usage": mockResp.Usage,
		})
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: " + string(chunk1) + "\n\ndata: " + string(chunk2) + "\n\ndata: " + string(chunk3) + "\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	b := DefaultStage1BudgetSpec()
	b.RecoveryTaskAllowance, b.MaxRecoveryRetries, b.RecoveryReserveRequests = 0, 0, 0
	b.MaxRequests = b.PreforkMaxRequests + b.BranchMaxRequests
	b.MaxConcurrency = 1
	cfg := ProxyConfig{
		Open:                    OpenCreate,
		RunID:                   "exp002r-ds-offline-test",
		RegistryDir:             filepath.Join(dir, "registry"),
		AuthorizationRef:        "ds-offline-auth-001",
		AllowedModel:            deepseekPreflightModel,
		Stage:                   b.Stage,
		MaxRequests:             b.MaxRequests,
		MaxRequestsPerTask:      b.MaxRequestsPerTask,
		RecoveryReserveRequests: 0,
		PreforkMaxRequests:      b.PreforkMaxRequests,
		BranchMaxRequests:       b.BranchMaxRequests,
		PreforkMaxSteps:         b.PreforkMaxSteps,
		MaxStepsPerBranch:       b.MaxStepsPerBranch,
		MaxTokens:               b.MaxTokens,
		MaxTokensPerBranch:      b.MaxTokensPerBranch,
		MaxCostUSD:              b.MaxCostUSD,
		WorstCaseInputUSDPer1M:  b.WorstCaseInputUSDPer1M,
		WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
		MaxConcurrency:          1,
		RequestTimeout:          30 * time.Second,
	}
	proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
	if err != nil {
		t.Fatalf("newStage1DeepSeekThinkingFixtureProxy: %v", err)
	}
	// Run on a 2-task mini-check? RunStage1PairedFork runs full 20-task mock fast (<15s) with real Seatbelt!
	rep, err := RunStage1PairedFork(context.Background(), ExecutorConfig{
		CorpusRoot:  locateStage1CorpusRoot(t),
		Proxy:       proxy,
		WorkRootDir: filepath.Join(dir, "work"),
		Budget:      b,
		RandomSeed:  deepseekStage1Seed,
	})
	if err != nil {
		t.Fatalf("RunStage1PairedFork(DeepSeek fixture): %v", err)
	}
	if rep.RunStatus != RunStatusCompleted || rep.TotalTasksAttempted != 20 || rep.TotalEligibleForks == 0 {
		t.Fatalf("unexpected report: status=%s tasks=%d forks=%d", rep.RunStatus, rep.TotalTasksAttempted, rep.TotalEligibleForks)
	}
	if !rep.AllCrossArmIsolated || !rep.AllPlaceboEqualBytes || rep.HiddenReasoningResponses != 0 {
		t.Fatalf("invariants failed: iso=%v placebo=%v hidden=%d", rep.AllCrossArmIsolated, rep.AllPlaceboEqualBytes, rep.HiddenReasoningResponses)
	}
	if rep.ModelConfig.Model != deepseekPreflightModel || !rep.ModelConfig.TemperatureOmitted || rep.ModelConfig.Thinking != ThinkingEnabled || rep.ModelConfig.ThinkingEffort != "high" {
		t.Fatalf("unexpected ModelConfig: %+v", rep.ModelConfig)
	}
	if proxy.activeEchoArmCount() != 0 || proxy.activeEchoEntryCount() != 0 {
		t.Fatalf("expected zero residual Echo after run, got arms=%d entries=%d", proxy.activeEchoArmCount(), proxy.activeEchoEntryCount())
	}
}

func TestDeepSeekPathBUsageCompatibility(t *testing.T) {
	t.Run("sub2api_real_shape_cost_and_unattributed_extra", func(t *testing.T) {
		raw := `{"prompt_tokens":355,"completion_tokens":41,"total_tokens":1096,"cost":0.00042}`
		obs, pu, _, faults := parseDeepSeekUsageStrict(json.RawMessage(raw))
		if len(faults) != 0 || obs == nil || pu == nil {
			t.Fatalf("expected Path B usage to pass, got faults=%v obs=%+v pu=%+v", faults, obs, pu)
		}
		if obs.Prompt != 355 || obs.Completion != 41 || obs.Total != 1096 || obs.ComputedTotal != 396 || obs.UnattributedExtra != 700 {
			t.Fatalf("unexpected obs totals: %+v", obs)
		}
		if obs.WireTotal == nil || *obs.WireTotal != 1096 {
			t.Fatalf("expected wire_total_tokens=1096, got %+v", obs.WireTotal)
		}
		if obs.Reasoning != nil || obs.ReasoningCounterPresent || pu.Reasoning != 0 || pu.ReasoningCounterObserved {
			t.Fatalf("MUST NOT auto-attribute unattributed_extra_tokens to reasoning_tokens: obs=%+v pu=%+v", obs, pu)
		}
		if obs.Cached != nil || obs.CacheCounterPresent || pu.CacheCounterObserved {
			t.Fatalf("MUST NOT fabricate cache counter: obs=%+v pu=%+v", obs, pu)
		}
		if !obs.AuxCostFieldObserved || !pu.AuxCostFieldObserved || !pu.WireTotalExceedsSum {
			t.Fatalf("expected aux_cost & wire_total_exceeds_sum flags: obs=%+v pu=%+v", obs, pu)
		}
		wantFlags := []string{"aux_cost_field_present", "wire_total_exceeds_sum"}
		if strings.Join(obs.UsageAnomalyFlags, ",") != strings.Join(wantFlags, ",") ||
			strings.Join(pu.usageAnomalyFlags(), ",") != strings.Join(wantFlags, ",") {
			t.Fatalf("unexpected anomaly flags: obs=%v pu=%v want=%v", obs.UsageAnomalyFlags, pu.usageAnomalyFlags(), wantFlags)
		}
		if pu.Extra != 700 || pu.Total != 1096 || pu.WireTotal != 1096 || pu.ComputedTotal != 396 {
			t.Fatalf("unexpected ProviderUsage: %+v", pu)
		}
	})

	t.Run("aux_cost_validation_boundaries", func(t *testing.T) {
		validCases := []string{
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":0}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":0.00018}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":10000}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":10000.0000000000000}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":1e4}`,
			`{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":null}`,
		}
		for _, raw := range validCases {
			obs, pu, _, faults := parseDeepSeekUsageStrict(json.RawMessage(raw))
			if len(faults) != 0 || obs == nil || pu == nil || !obs.AuxCostFieldObserved {
				t.Fatalf("expected valid aux cost for %s, got faults=%v obs=%+v pu=%+v", raw, faults, obs, pu)
			}
		}

		invalidCases := []struct {
			name      string
			raw       string
			wantFault string
		}{
			{"negative_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":-0.01}`, "cost_invalid"},
			{"string_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":"0.01"}`, "cost_invalid"},
			{"object_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":{"usd":0.01}}`, "cost_invalid"},
			{"array_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":[0.01]}`, "cost_invalid"},
			{"bool_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":true}`, "cost_invalid"},
			{"over_max_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":10000.01}`, "cost_invalid"},
			{"over_max_cost_float64_rounding_edge", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":10000.0000000000001}`, "cost_invalid"},
			{"over_max_cost_sci_rounding_edge", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":1.0000000000000001e4}`, "cost_invalid"},
			{"overflow_cost", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":1e999}`, "cost_invalid"},
			{"other_unknown_key_still_rejected", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"cost":0.01,"vendor_secret":"abc"}`, "unknown_usage_key"},
			{"wire_total_less_than_sum_still_rejected", `{"prompt_tokens":355,"completion_tokens":41,"total_tokens":390,"cost":0.01}`, "total_tokens_less_than_sum"},
			{"reasoning_exceeds_completion_rejected", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"completion_tokens_details":{"reasoning_tokens":6}}`, "reasoning_exceeds_completion"},
			{"cached_exceeds_prompt_rejected", `{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":11}}`, "cached_exceeds_prompt"},
		}
		for _, tc := range invalidCases {
			t.Run(tc.name, func(t *testing.T) {
				obs, pu, _, faults := parseDeepSeekUsageStrict(json.RawMessage(tc.raw))
				if pu != nil {
					t.Fatalf("invalid usage %s MUST return nil ProviderUsage, got %+v", tc.name, pu)
				}
				if !strings.Contains(strings.Join(faults, ","), tc.wantFault) {
					t.Fatalf("expected fault %q for %s, got %v", tc.wantFault, tc.name, faults)
				}
				if tc.name == "wire_total_less_than_sum_still_rejected" {
					if obs == nil || obs.WireTotal == nil || *obs.WireTotal != 390 || obs.ComputedTotal != 396 {
						t.Fatalf("expected diagnostic obs preserving wire_total=390 and computed=396, got %+v", obs)
					}
				}
			})
		}
	})

	t.Run("explicit_zero_reasoning_distinguished_from_omitted", func(t *testing.T) {
		obsOmitted, puOmitted, _, faults := parseDeepSeekUsageStrict(json.RawMessage(`{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60}`))
		if len(faults) != 0 || obsOmitted.Reasoning != nil || obsOmitted.ReasoningCounterPresent || puOmitted.ReasoningCounterObserved {
			t.Fatalf("omitted reasoning must not be fabricated: obs=%+v pu=%+v faults=%v", obsOmitted, puOmitted, faults)
		}
		obsZero, puZero, _, faults := parseDeepSeekUsageStrict(json.RawMessage(`{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60,"completion_tokens_details":{"reasoning_tokens":0}}`))
		if len(faults) != 0 || obsZero.Reasoning == nil || *obsZero.Reasoning != 0 || !obsZero.ReasoningCounterPresent || !puZero.ReasoningCounterObserved {
			t.Fatalf("explicit zero reasoning must be observed: obs=%+v pu=%+v faults=%v", obsZero, puZero, faults)
		}
	})
}
