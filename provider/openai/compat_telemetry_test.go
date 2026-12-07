package openai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func waitGoroutines(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > before+4 {
		t.Fatalf("goroutine leak: before=%d after=%d", before, got)
	}
}

func TestContentTypeValidationAndMislabeledSSE(t *testing.T) {
	const apiKey = "sk-ct-secret-999"

	t.Run("CT-01_valid_event_stream_with_charset", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-1\",\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
		resp, err := c.Complete(context.Background(), request())
		if err != nil || resp.Message.Content != "ok" {
			t.Fatalf("CT-01 resp=%+v err=%v", resp, err)
		}
	})

	t.Run("CT-02_ERR-03_mislabeled_SSE_body_errors_redacted", func(t *testing.T) {
		cases := []struct {
			name   string
			body   string
			reason protocol.Reason
		}{
			{"429_rate_limit", "429 Too Many Requests for " + apiKey, protocol.ReasonRateLimited},
			{"502_html", "<html>502 Bad Gateway key=" + apiKey + "</html>", protocol.ReasonServerError},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, tc.body)
				}))
				defer srv.Close()
				c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
				_, err := c.Complete(context.Background(), request())
				pe := providerError(t, err)
				if pe.Class != protocol.ClassAvailability || pe.Reason != tc.reason || pe.Diagnostic != protocol.DiagnosticMislabeledSSEBodyError {
					t.Fatalf("CT-02 got class=%s reason=%s diag=%s err=%v", pe.Class, pe.Reason, pe.Diagnostic, err)
				}
				if hits.Load() != 1 || strings.Contains(err.Error(), apiKey) {
					t.Fatalf("hits=%d or secret leaked in %v", hits.Load(), err)
				}
			})
		}
	})

	t.Run("CT-03_wrong_content_type_html_rejected_before_SSE", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html>503 Service Unavailable</html>")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonServerError || pe.Diagnostic != protocol.DiagnosticWrongContentType || hits.Load() != 1 {
			t.Fatalf("CT-03 class=%s reason=%s diag=%s hits=%d err=%v", pe.Class, pe.Reason, pe.Diagnostic, hits.Load(), err)
		}
	})

	t.Run("CT-04_wrong_content_type_text_plain", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "upstream malfunction")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != protocol.DiagnosticWrongContentType {
			t.Fatalf("CT-04 class=%s reason=%s diag=%s err=%v", pe.Class, pe.Reason, pe.Diagnostic, err)
		}
	})

	t.Run("CT-05_application_json_on_stream_true", func(t *testing.T) {
		t.Run("a_json_error_envelope", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"error":{"type":"authentication_error","message":"bad key %s"}}`, apiKey)
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAuth || pe.Diagnostic != protocol.DiagnosticWrongContentTypeJSONError || strings.Contains(err.Error(), apiKey) {
				t.Fatalf("CT-05a class=%s diag=%s err=%v", pe.Class, pe.Diagnostic, err)
			}
		})
		t.Run("b_non_stream_completion_fails_closed", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != protocol.DiagnosticWrongContentTypeNonStreamJSON {
				t.Fatalf("CT-05b class=%s reason=%s diag=%s err=%v", pe.Class, pe.Reason, pe.Diagnostic, err)
			}
		})
	})

	t.Run("CT-06_missing_and_malformed_content_type", func(t *testing.T) {
		for _, stream := range []bool{true, false} {
			for _, malformedCT := range []bool{false, true} {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if malformedCT {
						w.Header().Set("Content-Type", "text/event-stream; charset=")
					} else {
						w.Header()["Content-Type"] = nil
					}
					w.WriteHeader(http.StatusOK)
				}))
				c, _ := New(Config{BaseURL: srv.URL, Model: "m", DisableStreaming: !stream})
				_, err := c.Complete(context.Background(), request())
				srv.Close()
				pe := providerError(t, err)
				wantDiag := protocol.DiagnosticMissingContentTypeHeader
				if malformedCT {
					wantDiag = protocol.DiagnosticMalformedContentTypeHeader
				}
				if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != wantDiag {
					t.Fatalf("CT-06 stream=%v malformed=%v got class=%s reason=%s diag=%s err=%v", stream, malformedCT, pe.Class, pe.Reason, pe.Diagnostic, err)
				}
			}
		}
	})

	t.Run("CT-07_wrong_content_type_on_non_streaming", func(t *testing.T) {
		for _, ct := range []string{"text/html", "text/event-stream"} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", ct)
				fmt.Fprint(w, "<html>502 Bad Gateway</html>")
			}))
			c, _ := New(Config{BaseURL: srv.URL, Model: "m", DisableStreaming: true})
			_, err := c.Complete(context.Background(), request())
			srv.Close()
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Diagnostic != protocol.DiagnosticWrongContentType {
				t.Fatalf("CT-07 ct=%s class=%s reason=%s diag=%s err=%v", ct, pe.Class, pe.Reason, pe.Diagnostic, err)
			}
		}
	})
}

func TestTerminalDrainTrickleAndProxyReuse(t *testing.T) {
	t.Run("TRM-01-R2_R12-01-R2_reverse_proxy_clean_drain_and_r1_r2_shape", func(t *testing.T) {
		var upstreamCtxErrs atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"id":"chatcmpl-redacted-r2","model":"deepseek-v4.1-flash","choices":[{"delta":{"reasoning_content":"Hi!","content":""},"finish_reason":null}]}`+"\n\n")
			flusher.Flush()
			fmt.Fprint(w, `data: {"id":"chatcmpl-redacted-r2","model":"deepseek-v4.1-flash","choices":[{"delta":{},"finish_reason":"length"}]}`+"\n\n")
			flusher.Flush()
			fmt.Fprint(w, `data: {"id":"chatcmpl-redacted-r2","model":"deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140,"cost":0.00001}}`+"\n\n")
			flusher.Flush()
			fmt.Fprint(w, "data: [DONE]\n\n")
			flusher.Flush()
			if r.Context().Err() != nil {
				upstreamCtxErrs.Add(1)
			}
		}))
		defer upstream.Close()

		target, _ := url.Parse(upstream.URL)
		var proxyLogs bytes.Buffer
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.ErrorLog = log.New(&proxyLogs, "", 0)
		proxySrv := httptest.NewServer(proxy)
		defer proxySrv.Close()

		httpClient := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 4}}
		defer httpClient.CloseIdleConnections()
		c, _ := New(Config{BaseURL: proxySrv.URL, Model: "alias-model", HTTPClient: httpClient, ReasoningEcho: "reasoning_content"})

		// First request verifies all R12-01 assertions.
		resp1, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("R12-01 err=%v", err)
		}
		if resp1.FinishReason != protocol.FinishLength || resp1.Message.Content != "" || string(resp1.Echo.Data()) != "Hi!" {
			t.Fatalf("R12-01 message/echo=%+v finish=%q echo=%q", resp1.Message, resp1.FinishReason, string(resp1.Echo.Data()))
		}
		if resp1.Meta == nil || resp1.Meta.Model != "deepseek-v4.1-flash" || resp1.Meta.ResponseIDSHA256 != sha256Hex("chatcmpl-redacted-r2") ||
			resp1.Meta.Termination != protocol.TerminationDoneSentinel || resp1.Meta.DrainStatus != protocol.DrainStatusEOFClean {
			t.Fatalf("R12-01 meta=%+v", resp1.Meta)
		}
		metaJSON, _ := json.Marshal(resp1.Meta)
		if strings.Contains(string(metaJSON), "chatcmpl-redacted-r2") {
			t.Fatalf("raw response ID leaked into ResponseMeta JSON: %s", metaJSON)
		}
		if resp1.Usage.PromptTokens != 80 || resp1.Usage.CompletionTokens != 1 || resp1.Usage.TotalTokens != 140 ||
			resp1.Usage.InputUsage.InvalidTotals != 1 || resp1.Usage.InputUsage.ReportedTotals != 0 ||
			resp1.Usage.InputUsage.RawWireTotal.Tokens != 140 || resp1.Usage.InputUsage.RawWireTotal.Known != 1 ||
			resp1.Usage.InputUsage.PositiveTotalDiscrepancyCount != 1 || resp1.Usage.InputUsage.PositiveTotalDiscrepancyTokens != 59 ||
			resp1.Usage.InputUsage.Read.Known != 0 || resp1.Usage.InputUsage.Read.Tokens != 0 {
			t.Fatalf("R12-01 usage=%+v input=%+v", resp1.Usage, resp1.Usage.InputUsage)
		}
		if resp1.Usage.OutputUsage == nil || resp1.Usage.OutputUsage.Reasoning != (protocol.TokenBucket{Tokens: 1, Known: 1}) {
			t.Fatalf("R12-01 reasoning=%+v", resp1.Usage.OutputUsage)
		}
		if resp1.Meta.ProviderInlineCostHintUSD == nil || *resp1.Meta.ProviderInlineCostHintUSD != 0.00001 {
			t.Fatalf("R12-01 inline cost hint=%v", resp1.Meta.ProviderInlineCostHintUSD)
		}
		for _, wantDiag := range []string{
			protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed,
			protocol.DiagnosticCacheFieldsAbsent,
			protocol.DiagnosticUnverifiedInlineCostPresent,
		} {
			if !slices.Contains(resp1.Meta.Diagnostics, wantDiag) {
				t.Fatalf("R12-01 missing diagnostic %s in %v", wantDiag, resp1.Meta.Diagnostics)
			}
		}

		// Second request proves HTTP/1.1 keep-alive connection reuse and zero proxy context canceled.
		var reused atomic.Bool
		traceCtx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				if info.Reused {
					reused.Store(true)
				}
			},
		})
		if _, err := c.Complete(traceCtx, request()); err != nil {
			t.Fatalf("2nd request err=%v", err)
		}
		if !reused.Load() {
			t.Fatalf("TRM-01 expected HTTP/1.1 connection reuse on 2nd request")
		}
		if upstreamCtxErrs.Load() != 0 || strings.Contains(proxyLogs.String(), "context canceled") {
			t.Fatalf("TRM-01 proxy saw context canceled: upstreamErrs=%d logs=%q", upstreamCtxErrs.Load(), proxyLogs.String())
		}
	})

	t.Run("TRM-02_lingering_socket_after_DONE_returns_success_on_drain_timeout", func(t *testing.T) {
		before := runtime.NumGoroutine()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostTerminalDrainTimeout: 50 * time.Millisecond})
		start := time.Now()
		resp, err := c.Complete(context.Background(), request())
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("TRM-02 expected success, got err=%v", err)
		}
		if elapsed > 800*time.Millisecond {
			t.Fatalf("TRM-02 took too long: %v", elapsed)
		}
		if resp.Meta.DrainStatus != protocol.DrainStatusTimeoutClosed || !slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostTerminalDrainTimeout) {
			t.Fatalf("TRM-02 meta=%+v", resp.Meta)
		}
		waitGoroutines(t, before)
	})

	t.Run("TRM-03_trailing_garbage_past_4KiB_drain_cap", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			fmt.Fprint(w, strings.Repeat(": trailing-junk\n", 600)) // >8 KiB
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostTerminalDrainMaxBytes: 4096})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("TRM-03 err=%v", err)
		}
		if resp.Meta.DrainStatus != protocol.DrainStatusCapExceeded || !slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostTerminalDrainCapExceeded) {
			t.Fatalf("TRM-03 meta=%+v", resp.Meta)
		}
	})

	t.Run("TRM-04_TRM-05_TRM-06_termination_variants", func(t *testing.T) {
		t.Run("TRM-04_trailing_usage_before_DONE", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil || resp.Message.Content != "hi" || resp.Usage.TotalTokens != 15 || resp.Meta.Termination != protocol.TerminationDoneSentinel {
				t.Fatalf("TRM-04 resp=%+v err=%v", resp, err)
			}
		})
		t.Run("TRM-05_finish_reason_EOF_without_DONE", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`+"\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil || resp.Meta.Termination != protocol.TerminationFinishReasonEOF || resp.Meta.DrainStatus != protocol.DrainStatusEOFClean {
				t.Fatalf("TRM-05 resp=%+v err=%v", resp, err)
			}
		})
		t.Run("TRM-06_DONE_without_finish_reason", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil || resp.Meta.Termination != protocol.TerminationDoneSentinel {
				t.Fatalf("TRM-06 resp=%+v err=%v", resp, err)
			}
		})
	})

	t.Run("TRM-07_truncated_JSON_tail_at_EOF_fails_closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"cmd\":\"rm`)
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		resp, err := c.Complete(context.Background(), request())
		if err == nil {
			t.Fatalf("TRM-07 returned partial response: %+v", resp)
		}
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonStreamIncomplete {
			t.Fatalf("TRM-07 class=%s reason=%s err=%v", pe.Class, pe.Reason, err)
		}
	})

	t.Run("TRK-01_continuous_trickle_after_finish_reason_hits_non_resettable_grace_cap", func(t *testing.T) {
		var hits atomic.Int32
		before := runtime.NumGoroutine()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"final"},"finish_reason":"stop"}]}`+"\n\n")
			flusher.Flush()
			ticker := time.NewTicker(15 * time.Millisecond)
			defer ticker.Stop()
			deadline := time.After(2 * time.Second)
			for {
				select {
				case <-r.Context().Done():
					return
				case <-deadline:
					return
				case <-ticker.C:
					fmt.Fprint(w, ": ping\n\n")
					flusher.Flush()
				}
			}
		}))
		defer srv.Close()
		c, _ := New(Config{
			BaseURL:                srv.URL,
			Model:                  "m",
			IdleTimeout:            100 * time.Millisecond,
			PostFinishGraceTimeout: 80 * time.Millisecond,
		})
		start := time.Now()
		resp, err := c.Complete(context.Background(), request())
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("TRK-01 expected capped success, got err=%v", err)
		}
		if elapsed > 800*time.Millisecond {
			t.Fatalf("TRK-01 grace timer was reset by trickle: elapsed=%v", elapsed)
		}
		if resp.Message.Content != "final" || hits.Load() != 1 ||
			resp.Meta.Termination != protocol.TerminationFinishReasonGraceCapped ||
			resp.Meta.DrainStatus != protocol.DrainStatusTimeoutClosed ||
			!slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostFinishGraceTimeout) {
			t.Fatalf("TRK-01 resp=%+v meta=%+v hits=%d", resp, resp.Meta, hits.Load())
		}
		waitGoroutines(t, before)
	})

	t.Run("TRK-02_post_finish_byte_flood_hits_byte_cap_including_buffered", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"final"},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprint(w, strings.Repeat(": padding-flood\n", 600))
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostFinishMaxBytes: 4096})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("TRK-02 err=%v", err)
		}
		if hits.Load() != 1 || resp.Meta.Termination != protocol.TerminationFinishReasonGraceCapped ||
			resp.Meta.DrainStatus != protocol.DrainStatusCapExceeded ||
			!slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostFinishGraceCapExceeded) {
			t.Fatalf("TRK-02 meta=%+v hits=%d", resp.Meta, hits.Load())
		}
	})

	t.Run("TRK-03_trailing_usage_and_DONE_inside_grace_window", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\n")
			flusher.Flush()
			time.Sleep(25 * time.Millisecond)
			fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\ndata: [DONE]\n\n")
			flusher.Flush()
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostFinishGraceTimeout: 200 * time.Millisecond})
		resp, err := c.Complete(context.Background(), request())
		if err != nil || resp.Usage.PromptTokens != 10 || resp.Usage.CompletionTokens != 5 || resp.Usage.TotalTokens != 15 ||
			resp.Meta.Termination != protocol.TerminationDoneSentinel || resp.Meta.DrainStatus != protocol.DrainStatusEOFClean {
			t.Fatalf("TRK-03 resp=%+v meta=%+v err=%v", resp, resp.Meta, err)
		}
	})

	t.Run("TRK-04_pre_terminal_error_after_finish_reason_fails_closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\n")
			flusher.Flush()
			time.Sleep(15 * time.Millisecond)
			fmt.Fprint(w, `data: {"error":{"type":"overloaded_error","message":"upstream abort"}}`+"\n\n")
			flusher.Flush()
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostFinishGraceTimeout: 300 * time.Millisecond})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonOverloaded {
			t.Fatalf("TRK-04 class=%s reason=%s err=%v", pe.Class, pe.Reason, err)
		}
	})

	t.Run("TRK-05_parent_cancel_during_grace_and_during_drain", func(t *testing.T) {
		for _, afterDone := range []bool{false, true} {
			name := "phase1_grace"
			if afterDone {
				name = "phase2_drain"
			}
			t.Run(name, func(t *testing.T) {
				entered := make(chan struct{}, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					w.Header().Set("Content-Type", "text/event-stream")
					flusher := w.(http.Flusher)
					fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\n")
					if afterDone {
						fmt.Fprint(w, "data: [DONE]\n\n")
					}
					flusher.Flush()
					entered <- struct{}{}
					<-r.Context().Done()
				}))
				defer srv.Close()
				c, _ := New(Config{
					BaseURL:                  srv.URL,
					Model:                    "m",
					PostFinishGraceTimeout:   time.Second,
					PostTerminalDrainTimeout: time.Second,
				})
				ctx, cancel := context.WithCancel(context.Background())
				go func() {
					<-entered
					time.Sleep(15 * time.Millisecond)
					cancel()
				}()
				_, err := c.Complete(ctx, request())
				pe := providerError(t, err)
				if pe.Class != protocol.ClassCancelled {
					t.Fatalf("TRK-05 %s class=%s err=%v", name, pe.Class, err)
				}
				var to *TimeoutError
				if errors.As(err, &to) {
					t.Fatalf("TRK-05 %s misclassified as TimeoutError: %v", name, err)
				}
			})
		}
	})

	t.Run("TRK-06_continuous_trickle_after_DONE_hits_non_resettable_drain_timeout", func(t *testing.T) {
		var hits atomic.Int32
		before := runtime.NumGoroutine()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			flusher.Flush()
			ticker := time.NewTicker(15 * time.Millisecond)
			defer ticker.Stop()
			deadline := time.After(2 * time.Second)
			for {
				select {
				case <-r.Context().Done():
					return
				case <-deadline:
					return
				case <-ticker.C:
					fmt.Fprint(w, ": keep-alive\n")
					flusher.Flush()
				}
			}
		}))
		defer srv.Close()
		c, _ := New(Config{
			BaseURL:                  srv.URL,
			Model:                    "m",
			IdleTimeout:              100 * time.Millisecond,
			PostTerminalDrainTimeout: 60 * time.Millisecond,
		})
		start := time.Now()
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("TRK-06 err=%v", err)
		}
		if time.Since(start) > 800*time.Millisecond || hits.Load() != 1 ||
			resp.Meta.DrainStatus != protocol.DrainStatusTimeoutClosed ||
			!slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostTerminalDrainTimeout) {
			t.Fatalf("TRK-06 elapsed=%v meta=%+v hits=%d", time.Since(start), resp.Meta, hits.Load())
		}
		waitGoroutines(t, before)
	})
}

func TestToolCallsProvenanceDriftErrorsAndCapSafety(t *testing.T) {
	const apiKey = "sk-err-secret-777"

	t.Run("TC-01_interleaved_indexed_cross_chunk_UTF8_tool_calls", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{
				`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c1","type":"function","function":{"name":"write","arguments":"{\"msg\":\"你"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"read","arguments":"{\"path\":\"/tmp/a"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"好 \\\"world\\\"\"}"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":".txt\"}"}}]},"finish_reason":"tool_calls"}]}`,
			}
			for _, ch := range chunks {
				fmt.Fprintf(w, "data: %s\n\n", ch)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Message.ToolCalls) != 2 {
			t.Fatalf("tool calls=%+v", resp.Message.ToolCalls)
		}
		if resp.Message.ToolCalls[0].ID != "c0" || resp.Message.ToolCalls[0].Name != "read" || string(resp.Message.ToolCalls[0].Arguments) != `{"path":"/tmp/a.txt"}` {
			t.Fatalf("call0=%+v", resp.Message.ToolCalls[0])
		}
		if resp.Message.ToolCalls[1].ID != "c1" || resp.Message.ToolCalls[1].Name != "write" || !json.Valid(resp.Message.ToolCalls[1].Arguments) || string(resp.Message.ToolCalls[1].Arguments) != `{"msg":"你好 \"world\""}` {
			t.Fatalf("call1=%+v", resp.Message.ToolCalls[1])
		}
	})

	t.Run("TC-03_empty_or_whitespace_tool_name_refused_stream_and_non_stream", func(t *testing.T) {
		for _, stream := range []bool{true, false} {
			for _, badName := range []string{"", "   "} {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":%q,"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n", badName)
					} else {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c0","type":"function","function":{"name":%q,"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, badName)
					}
				}))
				c, _ := New(Config{BaseURL: srv.URL, Model: "m", DisableStreaming: !stream})
				_, err := c.Complete(context.Background(), request())
				srv.Close()
				pe := providerError(t, err)
				if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != protocol.DiagnosticMalformedToolCallMissingName {
					t.Fatalf("TC-03 stream=%v name=%q got class=%s reason=%s diag=%s err=%v", stream, badName, pe.Class, pe.Reason, pe.Diagnostic, err)
				}
			}
		}
	})

	t.Run("TC-05_cut_stream_mid_tool_call_returns_error_with_observed_output_estimate", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"read","arguments":"{\"path\":\"/tmp/a\"}"}}]}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c1","type":"function","function":{"name":"write","arguments":"{\"path\":\"/tmp/x`)
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonStreamIncomplete {
			t.Fatalf("TC-05 class=%s reason=%s err=%v", pe.Class, pe.Reason, err)
		}
		if pe.ObservedOutputTokensEstimate <= 0 {
			t.Fatalf("expected positive ObservedOutputTokensEstimate on cut stream, got %d", pe.ObservedOutputTokensEstimate)
		}
	})

	t.Run("TC-06_TC-07_truncated_or_invalid_args_never_auto_healed", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			finish string
			args   string
			want   string
		}{
			{"length_empty", "length", "", `""`},
			{"length_truncated", "length", `{"path":"/tmp/x`, `{"path":"/tmp/x`},
			{"tool_calls_invalid", "tool_calls", `{"path":`, `{"path":`},
			{"tool_calls_non_object", "tool_calls", `[1,2]`, `[1,2]`},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"read","arguments":%q}}]},"finish_reason":%q}]}`+"\n\ndata: [DONE]\n\n", tc.args, tc.finish)
			}))
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			srv.Close()
			if err != nil {
				t.Fatalf("%s err=%v", tc.name, err)
			}
			if string(resp.Message.ToolCalls[0].Arguments) != tc.want {
				t.Fatalf("%s args=%s, want %s", tc.name, resp.Message.ToolCalls[0].Arguments, tc.want)
			}
		}
	})

	t.Run("CAP-TC-01_grace_cap_discards_in_flight_partial_frame", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`+"\n\n")
			// Partial frame without newline or [DONE], stalling past grace timeout.
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"shell","arguments":"{\"cmd\":\"echo`)
			flusher.Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostFinishGraceTimeout: 60 * time.Millisecond})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("CAP-TC-01 err=%v", err)
		}
		if resp.Message.Content != "done" || len(resp.Message.ToolCalls) != 0 || resp.Meta.Termination != protocol.TerminationFinishReasonGraceCapped {
			t.Fatalf("CAP-TC-01 partial frame leaked or wrong termination: resp=%+v meta=%+v", resp.Message, resp.Meta)
		}
	})

	t.Run("CAP-TC-02_grace_cap_after_length_truncated_tool_call_stays_invalid", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":"{\"path\":\"/tmp/x"}}]},"finish_reason":"length"}]}`+"\n\n")
			flusher.Flush()
			ticker := time.NewTicker(15 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-r.Context().Done():
					return
				case <-ticker.C:
					fmt.Fprint(w, ": keep-alive\n\n")
					flusher.Flush()
				}
			}
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostFinishGraceTimeout: 60 * time.Millisecond})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("CAP-TC-02 err=%v", err)
		}
		if resp.FinishReason != protocol.FinishLength || len(resp.Message.ToolCalls) != 1 || json.Valid(resp.Message.ToolCalls[0].Arguments) {
			t.Fatalf("CAP-TC-02 resp=%+v", resp)
		}
	})

	t.Run("PRV-01_DRF-01_META-05_consistent_alias_and_inline_cost_isolation", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"id":"chatcmpl-1","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"a"}}]}`+"\n\n")
			fmt.Fprint(w, `data: {"id":"chatcmpl-1","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"b"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,"cost":0.00001}}`+"\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "alias-model"})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatal(err)
		}
		if resp.Meta.Model != "deepseek-v4.1-flash" || resp.Meta.ResponseIDSHA256 != sha256Hex("chatcmpl-1") {
			t.Fatalf("PRV-01 consistent provenance not preserved: %+v", resp.Meta)
		}
		for _, d := range resp.Meta.Diagnostics {
			if strings.HasPrefix(d, "RESPONSE_") || d == protocol.DiagnosticConflictingResponseModel || d == protocol.DiagnosticConflictingResponseID {
				t.Fatalf("unexpected conflict/alias diagnostic %q emitted", d)
			}
		}
		// DRF-01: folding into protocol.Usage never folds inline cost hint.
		var agg protocol.Usage
		agg.AccumulateTokens(resp.Usage)
		rawUsage, _ := json.Marshal(agg)
		if strings.Contains(string(rawUsage), "0.00001") || strings.Contains(string(rawUsage), "CostHint") {
			t.Fatalf("DRF-01 inline cost hint leaked into Usage JSON: %s", rawUsage)
		}
	})

	t.Run("SOL-PROV-01_post_finish_choices_rejected_while_usage_only_accepted", func(t *testing.T) {
		t.Run("usage_only_after_finish_reason_passes", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil {
				t.Fatalf("usage-only after finish_reason must pass: %v", err)
			}
			if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].Name != "list_dir" || resp.Usage.TotalTokens != 13 {
				t.Fatalf("unexpected resp=%+v", resp)
			}
		})

		postFinishRejects := []struct {
			name   string
			chunks []string
		}{
			{
				name: "late_content",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"extra"},"finish_reason":null}]}`,
				},
			},
			{
				name: "late_reasoning",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
					`{"id":"r1","model":"m","choices":[{"delta":{"reasoning_content":"late thought"},"finish_reason":null}]}`,
				},
			},
			{
				name: "late_tool_call_discards_prior_tool_call",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"valid","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`,
					`{"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":1,"id":"late","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"late.txt\",\"content\":\"bad\"}"}}]},"finish_reason":null}]}`,
					`{"id":"r1","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
				},
			},
			{
				name: "late_finish_reason_change",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
					`{"id":"r1","model":"m","choices":[{"delta":{},"finish_reason":"length"}]}`,
				},
			},
			{
				name: "late_multiple_choices",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"a"}},{"delta":{"content":"b"}}]}`,
				},
			},
			{
				name: "same_chunk_second_choice_after_finish",
				chunks: []string{
					`{"id":"r1","model":"m","choices":[{"delta":{"content":"done"},"finish_reason":"stop"},{"delta":{"content":"extra"}}]}`,
				},
			},
		}
		for _, tc := range postFinishRejects {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					for _, ch := range tc.chunks {
						fmt.Fprintf(w, "data: %s\n\n", ch)
					}
					fmt.Fprint(w, "data: [DONE]\n\n")
				}))
				defer srv.Close()
				c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
				resp, err := c.Complete(context.Background(), request())
				if err == nil {
					t.Fatalf("%s expected rejection, got resp=%+v", tc.name, resp)
				}
				if len(resp.Message.ToolCalls) != 0 || resp.Message.Content != "" {
					t.Fatalf("%s leaked partial response on rejection: %+v", tc.name, resp)
				}
				pe := providerError(t, err)
				if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse ||
					pe.Diagnostic != protocol.DiagnosticPostFinishNonEmptyChoices || pe.PreSend {
					t.Fatalf("%s unexpected error: class=%s reason=%s diag=%s preSend=%v err=%v", tc.name, pe.Class, pe.Reason, pe.Diagnostic, pe.PreSend, err)
				}
			})
		}

		t.Run("upstream_error_after_finish_still_rejected", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"r1","model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"list_dir","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, "event: error\ndata: {\"error\":{\"type\":\"server_error\",\"message\":\"backend crashed\"}}\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err == nil || len(resp.Message.ToolCalls) != 0 {
				t.Fatalf("expected error without partial tool calls, resp=%+v err=%v", resp, err)
			}
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonServerError || pe.PreSend {
				t.Fatalf("unexpected error classification: %+v", pe)
			}
		})
	})

	t.Run("SOL-PROV-02_openai_identity_drift_rejected_and_initial_missing_allowed", func(t *testing.T) {
		t.Run("model_drift_rejected_without_tool_calls", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"r1","model":"cheap-model","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call1","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"r1","model":"expensive-model","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "main"})
			resp, err := c.Complete(context.Background(), request())
			if err == nil || len(resp.Message.ToolCalls) != 0 || resp.Usage.TotalTokens != 0 {
				t.Fatalf("model drift must be rejected without partial tool calls or usage: resp=%+v err=%v", resp, err)
			}
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse ||
				pe.Diagnostic != protocol.DiagnosticConflictingResponseModel || pe.PreSend || pe.ObservedOutputTokensEstimate <= 0 {
				t.Fatalf("unexpected model drift error: %+v", pe)
			}
		})

		t.Run("response_id_drift_rejected_without_raw_id_leak", func(t *testing.T) {
			const rawID1 = "chatcmpl-secret-id-one"
			const rawID2 = "chatcmpl-secret-id-two"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, `data: {"id":%q,"model":"m","choices":[{"delta":{"tool_calls":[{"index":0,"id":"c0","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"x\"}"}}]}}]}`+"\n\n", rawID1)
				fmt.Fprintf(w, `data: {"id":%q,"model":"m","choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\n", rawID2)
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			resp, err := c.Complete(context.Background(), request())
			if err == nil || len(resp.Message.ToolCalls) != 0 || resp.Usage.TotalTokens != 0 {
				t.Fatalf("id drift must be rejected without partial tool calls or usage: resp=%+v err=%v", resp, err)
			}
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse ||
				pe.Diagnostic != protocol.DiagnosticConflictingResponseID || pe.PreSend {
				t.Fatalf("unexpected id drift error: %+v", pe)
			}
			if strings.Contains(err.Error(), rawID1) || strings.Contains(err.Error(), rawID2) {
				t.Fatalf("raw response ID leaked into error: %v", err)
			}
		})

		t.Run("initial_missing_identity_later_populated_passes", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hello "}}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"chatcmpl-late-id","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"world"},"finish_reason":"stop"}]}`+"\n\n")
				fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "configured-alias"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil {
				t.Fatalf("initial missing identity must not trigger false conflict: %v", err)
			}
			if resp.Message.Content != "hello world" || resp.Meta.Model != "deepseek-v4.1-flash" ||
				resp.Meta.ResponseIDSHA256 != sha256Hex("chatcmpl-late-id") || resp.Meta.IdentityConflictDiagnostic() != "" {
				t.Fatalf("unexpected resp=%+v meta=%+v", resp, resp.Meta)
			}
		})
	})

	t.Run("ERR-01_ERR-02_SEC-01_SEC-02_structured_stream_errors_and_redaction", func(t *testing.T) {
		cases := []struct {
			name     string
			sseFrame string
			class    protocol.ErrorClass
			reason   protocol.Reason
		}{
			{"auth", `data: {"error":{"type":"authentication_error","code":"invalid_api_key","param":"key=` + apiKey + `","message":"bad ` + apiKey + `"}}` + "\n\n", protocol.ClassAuth, ""},
			{"capacity", `data: {"error":{"type":"context_length_exceeded","message":"too long"}}` + "\n\n", protocol.ClassCapacity, ""},
			{"rate_limit", `data: {"error":{"type":"rate_limit_error","message":"slow"}}` + "\n\n", protocol.ClassAvailability, protocol.ReasonRateLimited},
			{"overloaded_event_error", "event: error\ndata: {\"error\":{\"type\":\"overloaded_error\",\"message\":\"busy " + apiKey + "\"}}\n\n", protocol.ClassAvailability, protocol.ReasonOverloaded},
			{"server_error", `data: {"error":{"type":"server_error","status":502,"message":"boom"}}` + "\n\n", protocol.ClassAvailability, protocol.ReasonServerError},
			{"timeout_error", `data: {"error":{"type":"timeout_error","message":"timed out"}}` + "\n\n", protocol.ClassAvailability, protocol.ReasonTimeout},
			{"invalid_request", `data: {"error":{"type":"invalid_request_error","code":"model_not_found","message":"missing"}}` + "\n\n", protocol.ClassBadRequest, ""},
			{"upstream_error_legacy", `data: {"error":{"type":"upstream_error","message":"died"}}` + "\n\n", protocol.ClassAvailability, protocol.ReasonStreamIncomplete},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, tc.sseFrame)
				}))
				defer srv.Close()
				c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
				_, err := c.Complete(context.Background(), request())
				pe := providerError(t, err)
				if pe.Class != tc.class || pe.Reason != tc.reason || hits.Load() != 1 {
					t.Fatalf("ERR-01/02 %s class=%s reason=%s hits=%d err=%v", tc.name, pe.Class, pe.Reason, hits.Load(), err)
				}
				if strings.Contains(err.Error(), apiKey) {
					t.Fatalf("SEC-01 %s leaked secret in error: %v", tc.name, err)
				}
			})
		}
	})
}

func BenchmarkOpenAIStreamNormal(b *testing.B) {
	payload := strings.Join([]string{
		`data: {"id":"chatcmpl-bench","model":"deepseek-v4.1-flash","choices":[{"delta":{"role":"assistant","reasoning_content":"step 1 reasoning"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-bench","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"hello "},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-bench","model":"deepseek-v4.1-flash","choices":[{"delta":{"content":"world"},"finish_reason":"stop"}]}`,
		`data: {"id":"chatcmpl-bench","model":"deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":12,"total_tokens":92,"prompt_tokens_details":{"cached_tokens":64},"completion_tokens_details":{"reasoning_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Model: "deepseek-v4.1-flash", ReasoningEcho: "reasoning_content"})
	if err != nil {
		b.Fatal(err)
	}
	req := request()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		resp, err := c.Complete(context.Background(), req)
		if err != nil || resp.Usage.TotalTokens != 92 {
			b.Fatalf("bench failed: resp=%+v err=%v", resp, err)
		}
	}
}

func BenchmarkOpenAIStreamLongOutput(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&sb, "data: {\"id\":\"chatcmpl-long\",\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"delta\":{\"content\":\"token-%03d \"},\"finish_reason\":null}]}\n\n", i)
	}
	sb.WriteString("data: {\"id\":\"chatcmpl-long\",\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":500,\"total_tokens\":1500}}\n\ndata: [DONE]\n\n")
	payload := sb.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Model: "deepseek-v4.1-flash"})
	if err != nil {
		b.Fatal(err)
	}
	req := request()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		resp, err := c.Complete(context.Background(), req)
		if err != nil || resp.Usage.CompletionTokens != 500 {
			b.Fatalf("long bench failed: resp=%+v err=%v", resp, err)
		}
	}
}

func BenchmarkOpenAIStreamConcurrent(b *testing.B) {
	payload := "data: {\"id\":\"chatcmpl-par\",\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":4,\"total_tokens\":24}}\n\ndata: [DONE]\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Model: "m"})
	if err != nil {
		b.Fatal(err)
	}
	req := request()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			resp, err := c.Complete(context.Background(), req)
			if err != nil || resp.Usage.TotalTokens != 24 {
				b.Fatalf("parallel bench failed: resp=%+v err=%v", resp, err)
			}
		}
	})
}
