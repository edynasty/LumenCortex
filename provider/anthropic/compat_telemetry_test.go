package anthropic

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

func TestAnthropicContentTypeDrainToolsAndProvenance(t *testing.T) {
	const apiKey = "sk-ant-compat-secret-888"

	t.Run("CT-01_to_CT-07_content_type_and_mislabeled_SSE", func(t *testing.T) {
		t.Run("CT-02_mislabeled_SSE_body_error", func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "<html>502 Bad Gateway key=%s</html>", apiKey)
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonServerError ||
				pe.Diagnostic != protocol.DiagnosticMislabeledSSEBodyError || hits.Load() != 1 || strings.Contains(err.Error(), apiKey) {
				t.Fatalf("CT-02 class=%s reason=%s diag=%s hits=%d err=%v", pe.Class, pe.Reason, pe.Diagnostic, hits.Load(), err)
			}
		})

		t.Run("CT-03_html_wrong_content_type", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>503 Service Unavailable</html>")
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonServerError || pe.Diagnostic != protocol.DiagnosticWrongContentType {
				t.Fatalf("CT-03 class=%s reason=%s diag=%s err=%v", pe.Class, pe.Reason, pe.Diagnostic, err)
			}
		})

		t.Run("CT-05a_json_error_on_stream_true", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key %s"}}`, apiKey)
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAuth || pe.Diagnostic != protocol.DiagnosticWrongContentTypeJSONError || strings.Contains(err.Error(), apiKey) {
				t.Fatalf("CT-05a class=%s diag=%s err=%v", pe.Class, pe.Diagnostic, err)
			}
		})

		t.Run("CT-05b_non_stream_json_on_stream_true_fails_closed", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
			_, err := c.Complete(context.Background(), request())
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != protocol.DiagnosticWrongContentTypeNonStreamJSON {
				t.Fatalf("CT-05b class=%s reason=%s diag=%s err=%v", pe.Class, pe.Reason, pe.Diagnostic, err)
			}
		})

		t.Run("CT-06_missing_and_malformed_content_type", func(t *testing.T) {
			for _, malformedCT := range []bool{false, true} {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if malformedCT {
						w.Header().Set("Content-Type", "text/event-stream; charset=")
					} else {
						w.Header()["Content-Type"] = nil
					}
					w.WriteHeader(http.StatusOK)
				}))
				c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
				_, err := c.Complete(context.Background(), request())
				srv.Close()
				pe := providerError(t, err)
				wantDiag := protocol.DiagnosticMissingContentTypeHeader
				if malformedCT {
					wantDiag = protocol.DiagnosticMalformedContentTypeHeader
				}
				if pe.Diagnostic != wantDiag || pe.Reason != protocol.ReasonMalformedResponse {
					t.Fatalf("CT-06 malformed=%v diag=%s reason=%s", malformedCT, pe.Diagnostic, pe.Reason)
				}
			}
		})
	})

	t.Run("TRM-08_message_stop_proxy_clean_drain_and_keepalive_reuse", func(t *testing.T) {
		var upstreamCtxErrs atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, sseEvents(
				`{"type":"message_start","message":{"id":"msg_abc","model":"claude-sonnet-4-6","usage":{"input_tokens":10,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			))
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
		c, _ := New(Config{BaseURL: proxySrv.URL, Model: "alias-claude", HTTPClient: httpClient})

		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatal(err)
		}
		if resp.Meta == nil || resp.Meta.Model != "claude-sonnet-4-6" ||
			resp.Meta.ResponseIDSHA256 != sha256Hex("msg_abc") ||
			resp.Meta.Termination != protocol.TerminationMessageStop ||
			resp.Meta.DrainStatus != protocol.DrainStatusEOFClean {
			t.Fatalf("PRV-02/TRM-08 meta=%+v", resp.Meta)
		}
		metaJSON, _ := json.Marshal(resp.Meta)
		if strings.Contains(string(metaJSON), "msg_abc") {
			t.Fatalf("PRV-02 raw msg_abc leaked into ResponseMeta JSON: %s", metaJSON)
		}

		var reused atomic.Bool
		traceCtx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				if info.Reused {
					reused.Store(true)
				}
			},
		})
		if _, err := c.Complete(traceCtx, request()); err != nil {
			t.Fatal(err)
		}
		if !reused.Load() {
			t.Fatalf("TRM-08 expected HTTP/1.1 connection reuse on 2nd request")
		}
		if upstreamCtxErrs.Load() != 0 || strings.Contains(proxyLogs.String(), "context canceled") {
			t.Fatalf("TRM-08 proxy saw context canceled: errs=%d logs=%q", upstreamCtxErrs.Load(), proxyLogs.String())
		}
	})

	t.Run("TRM-09_TRK-06_lingering_and_trickling_socket_after_message_stop", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, sseEvents(
				`{"type":"message_start","message":{"id":"msg_1","model":"m","usage":{"input_tokens":5,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			))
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
					fmt.Fprint(w, ": ping\n")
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
		before := goroutines()
		start := time.Now()
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatalf("TRM-09/TRK-06 err=%v", err)
		}
		if time.Since(start) > 800*time.Millisecond || resp.Meta.DrainStatus != protocol.DrainStatusTimeoutClosed ||
			!slices.Contains(resp.Meta.Diagnostics, protocol.DiagnosticPostTerminalDrainTimeout) {
			t.Fatalf("TRM-09/TRK-06 elapsed=%v meta=%+v", time.Since(start), resp.Meta)
		}
		if leak := waitForGoroutines(before, 2*time.Second); leak > 0 {
			t.Fatalf("%d goroutines leaked", leak)
		}
	})

	t.Run("TRK-05b_parent_cancel_during_drain_is_ClassCancelled", func(t *testing.T) {
		entered := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, sseEvents(
				`{"type":"message_start","message":{"id":"msg_1","model":"m","usage":{"input_tokens":5,"output_tokens":1}}}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			))
			w.(http.Flusher).Flush()
			entered <- struct{}{}
			<-r.Context().Done()
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", PostTerminalDrainTimeout: time.Second})
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-entered
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
		_, err := c.Complete(ctx, request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassCancelled {
			t.Fatalf("TRK-05b class=%s err=%v", pe.Class, err)
		}
		var to *TimeoutError
		if errors.As(err, &to) {
			t.Fatalf("TRK-05b misclassified as TimeoutError: %v", err)
		}
	})

	t.Run("TC-02_interleaved_thinking_tool_use_text_tool_use", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, sseEvents(
				`{"type":"message_start","message":{"id":"msg_tc2","model":"claude-sonnet-4-6","usage":{"input_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"read"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"working"}}`,
				`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"t3","name":"write"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"a.go\"}"}}`,
				`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"ok\":true}"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`,
				`{"type":"message_stop"}`,
			))
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		resp, err := c.Complete(context.Background(), request())
		if err != nil {
			t.Fatal(err)
		}
		if resp.Message.Content != "working" || len(resp.Message.ToolCalls) != 2 || resp.Echo.Kind() != echoThinking {
			t.Fatalf("TC-02 resp=%+v echo=%q", resp.Message, resp.Echo.Kind())
		}
		if resp.Message.ToolCalls[0].ID != "t1" || string(resp.Message.ToolCalls[0].Arguments) != `{"path":"a.go"}` ||
			resp.Message.ToolCalls[1].ID != "t3" || string(resp.Message.ToolCalls[1].Arguments) != `{"ok":true}` {
			t.Fatalf("TC-02 toolCalls=%+v", resp.Message.ToolCalls)
		}
	})

	t.Run("TC-03_TC-04_malformed_tool_name_and_bad_input_json_delta", func(t *testing.T) {
		badStreams := []struct {
			name string
			body string
			diag string
		}{
			{"empty_name", sseEvents(
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t1","name":"  "}}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
				`{"type":"message_stop"}`,
			), protocol.DiagnosticMalformedToolCallMissingName},
			{"delta_on_text_block", sseEvents(
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
				`{"type":"message_stop"}`,
			), protocol.DiagnosticMalformedToolCallDelta},
			{"delta_on_unopened_block", sseEvents(
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
				`{"type":"message_stop"}`,
			), protocol.DiagnosticMalformedToolCallDelta},
			{"negative_index", sseEvents(
				`{"type":"content_block_start","index":-1,"content_block":{"type":"tool_use","id":"t1","name":"read"}}`,
				`{"type":"message_stop"}`,
			), protocol.DiagnosticMalformedToolCallDelta},
		}
		for _, tc := range badStreams {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, tc.body)
				}))
				defer srv.Close()
				c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
				_, err := c.Complete(context.Background(), request())
				pe := providerError(t, err)
				if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse || pe.Diagnostic != tc.diag {
					t.Fatalf("TC-03/04 %s class=%s reason=%s diag=%s err=%v", tc.name, pe.Class, pe.Reason, pe.Diagnostic, err)
				}
			})
		}
	})

	t.Run("ERR-04_multiline_event_error_and_redaction", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: error\ndata: {\"type\":\"error\",\ndata: \"error\":{\"type\":\"overloaded_error\",\"message\":\"busy %s\"}}\n\n", apiKey)
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m", APIKey: apiKey})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonOverloaded || strings.Contains(err.Error(), apiKey) {
			t.Fatalf("ERR-04 class=%s reason=%s err=%v", pe.Class, pe.Reason, err)
		}
	})

	t.Run("SOL-PROV-02_DRF-02_anthropic_identity_drift_rejected_and_consistent_allowed", func(t *testing.T) {
		t.Run("model_drift_rejected_without_tool_calls", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, sseEvents(
					`{"type":"message_start","message":{"id":"msg_1","model":"claude-haiku-4-5","usage":{"input_tokens":5,"output_tokens":1}}}`,
					`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"write_file"}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"x.txt\"}"}}`,
					`{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-4-6","usage":{"output_tokens":20}}}`,
					`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`,
					`{"type":"message_stop"}`,
				))
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "alias-claude"})
			resp, err := c.Complete(context.Background(), request())
			if err == nil || len(resp.Message.ToolCalls) != 0 || resp.Usage.TotalTokens != 0 {
				t.Fatalf("anthropic model drift must be rejected without partial tool calls or usage: resp=%+v err=%v", resp, err)
			}
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse ||
				pe.Diagnostic != protocol.DiagnosticConflictingResponseModel || pe.PreSend || pe.ObservedOutputTokensEstimate <= 0 {
				t.Fatalf("unexpected anthropic model drift error: %+v", pe)
			}
		})

		t.Run("response_id_drift_rejected_without_raw_id_leak", func(t *testing.T) {
			const rawID1 = "msg_secret_one"
			const rawID2 = "msg_secret_two"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, sseEvents(
					fmt.Sprintf(`{"type":"message_start","message":{"id":%q,"model":"claude-sonnet-4-6","usage":{"input_tokens":5,"output_tokens":1}}}`, rawID1),
					`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"list_dir"}}`,
					fmt.Sprintf(`{"type":"message_start","message":{"id":%q,"model":"claude-sonnet-4-6","usage":{"output_tokens":2}}}`, rawID2),
					`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`,
					`{"type":"message_stop"}`,
				))
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "alias-claude"})
			resp, err := c.Complete(context.Background(), request())
			if err == nil || len(resp.Message.ToolCalls) != 0 || resp.Usage.TotalTokens != 0 {
				t.Fatalf("anthropic id drift must be rejected without partial tool calls or usage: resp=%+v err=%v", resp, err)
			}
			pe := providerError(t, err)
			if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonMalformedResponse ||
				pe.Diagnostic != protocol.DiagnosticConflictingResponseID || pe.PreSend {
				t.Fatalf("unexpected anthropic id drift error: %+v", pe)
			}
			if strings.Contains(err.Error(), rawID1) || strings.Contains(err.Error(), rawID2) {
				t.Fatalf("raw response ID leaked into anthropic error: %v", err)
			}
		})

		t.Run("consistent_identity_and_initial_missing_allowed", func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, sseEvents(
					`{"type":"message_start","message":{"id":"","model":"","usage":{"input_tokens":5,"output_tokens":1}}}`,
					`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
					`{"type":"message_delta","id":"msg_late_1","model":"claude-sonnet-4-6","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
					`{"type":"message_stop"}`,
				))
			}))
			defer srv.Close()
			c, _ := New(Config{BaseURL: srv.URL, Model: "configured-alias"})
			resp, err := c.Complete(context.Background(), request())
			if err != nil {
				t.Fatalf("consistent late identity must pass: %v", err)
			}
			if resp.Message.Content != "ok" || resp.Meta.Model != "claude-sonnet-4-6" ||
				resp.Meta.ResponseIDSHA256 != sha256Hex("msg_late_1") || resp.Meta.IdentityConflictDiagnostic() != "" {
				t.Fatalf("unexpected resp=%+v meta=%+v", resp, resp.Meta)
			}
		})
	})

	t.Run("TC-05_cut_stream_reports_observed_output_estimate", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, sseEvents(
				`{"type":"message_start","message":{"id":"msg_cut","model":"m","usage":{"input_tokens":5,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+strings.Repeat("a", 400)+`"}}`,
			))
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassAvailability || pe.Reason != protocol.ReasonStreamIncomplete || pe.ObservedOutputTokensEstimate != 100 {
			t.Fatalf("TC-05 class=%s reason=%s obsOut=%d err=%v", pe.Class, pe.Reason, pe.ObservedOutputTokensEstimate, err)
		}
	})

	t.Run("ERR-05_stream_invalid_request_capacity_classifies_as_ClassCapacity", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"prompt is too long: 210000 tokens > 200000 maximum\"}}\n\n")
		}))
		defer srv.Close()
		c, _ := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := c.Complete(context.Background(), request())
		pe := providerError(t, err)
		if pe.Class != protocol.ClassCapacity {
			t.Fatalf("ERR-05 expected ClassCapacity, got class=%s reason=%s err=%v", pe.Class, pe.Reason, err)
		}
	})
}

func BenchmarkAnthropicStreamNormal(b *testing.B) {
	payload := sseEvents(
		`{"type":"message_start","message":{"id":"msg_bench","model":"claude-sonnet-4-6","usage":{"input_tokens":80,"cache_read_input_tokens":40,"cache_creation_input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello world"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":12}}`,
		`{"type":"message_stop"}`,
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Model: "claude-sonnet-4-6"})
	if err != nil {
		b.Fatal(err)
	}
	req := request()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		resp, err := c.Complete(context.Background(), req)
		if err != nil || resp.Usage.TotalTokens != 142 {
			b.Fatalf("anthropic bench failed: resp=%+v err=%v", resp, err)
		}
	}
}
