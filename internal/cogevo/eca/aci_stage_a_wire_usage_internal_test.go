package eca

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestStageA_WireObserverCrossRequestCorrelationAndDuplicateRoundTrip(t *testing.T) {
	obs := newStageAWireUsageObserver("req-A", "route-1", StageAModelDeepSeekV41Flash)

	// Wrong request ID, route ID, or expected model ID MUST be rejected before forwarding.
	if err := obs.beginRoundTrip("req-B", "route-1", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected mismatch error for wrong requestID")
	}
	obs2 := newStageAWireUsageObserver("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := obs2.beginRoundTrip("req-A", "route-2", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected mismatch error for wrong routeID")
	}
	obs3 := newStageAWireUsageObserver("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := obs3.beginRoundTrip("req-A", "route-1", "deepseek-v4.1-flash-economy"); err == nil {
		t.Fatalf("expected mismatch error for wrong modelID")
	}

	// Single valid round-trip succeeds; duplicate round-trip on the same observer MUST fail.
	obs4 := newStageAWireUsageObserver("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := obs4.beginRoundTrip("req-A", "route-1", StageAModelDeepSeekV41Flash); err != nil {
		t.Fatalf("first valid beginRoundTrip failed: %v", err)
	}
	if err := obs4.beginRoundTrip("req-A", "route-1", StageAModelDeepSeekV41Flash); err == nil {
		t.Fatalf("expected duplicate beginRoundTrip to fail")
	}

	// Valid positive-discrepancy observation bound to req-A MUST NOT validate when evaluated for req-B or route-2.
	obs5 := newStageAWireUsageObserver("req-A", "route-1", StageAModelDeepSeekV41Flash)
	if err := obs5.beginRoundTrip("req-A", "route-1", StageAModelDeepSeekV41Flash); err != nil {
		t.Fatalf("beginRoundTrip obs5: %v", err)
	}
	body := `data: {"id":"r1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140}}` + "\n\ndata: [DONE]\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
	obs5.attachResponse(resp, "text/event-stream", nil)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("read wrapped body: %v", err)
	}
	_ = resp.Body.Close()

	coreUsage := protocol.Usage{
		PromptTokens:     80,
		CompletionTokens: 1,
		TotalTokens:      140,
		InputUsage: &protocol.InputUsage{
			CompleteInputs:  1,
			CompleteOutputs: 1,
			InvalidTotals:   1,
		},
	}
	if chk := obs5.evaluateSettlement("req-B", "route-1", StageAModelDeepSeekV41Flash, coreUsage); chk.Confirmed {
		t.Fatalf("cross-request evaluation for req-B must NOT confirm")
	}
	if chk := obs5.evaluateSettlement("req-A", "route-2", StageAModelDeepSeekV41Flash, coreUsage); chk.Confirmed {
		t.Fatalf("cross-route evaluation for route-2 must NOT confirm")
	}
	if chk := obs5.evaluateSettlement("req-A", "route-1", "deepseek-v4.1-flash-sg", coreUsage); chk.Confirmed {
		t.Fatalf("cross-model evaluation must NOT confirm")
	}
	chk := obs5.evaluateSettlement("req-A", "route-1", StageAModelDeepSeekV41Flash, coreUsage)
	if !chk.Confirmed || !chk.PositiveTotalDiscrepancy || chk.ExtraTokens != 59 || chk.ReasoningTokens == nil || *chk.ReasoningTokens != 1 {
		t.Fatalf("expected exact req-A/route-1 evaluation to confirm with extra=59, got %+v", chk)
	}

	// Non-streaming JSON response with positive discrepancy also confirms cleanly when EOF is reached.
	obsJSON := newStageAWireUsageObserver("req-JSON", "route-1", StageAModelDeepSeekV41Flash)
	if err := obsJSON.beginRoundTrip("req-JSON", "route-1", StageAModelDeepSeekV41Flash); err != nil {
		t.Fatalf("beginRoundTrip obsJSON: %v", err)
	}
	jsonResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(`{"id":"j1","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"total_tokens":140}}`)),
	}
	obsJSON.attachResponse(jsonResp, "application/json", nil)
	if _, err := io.ReadAll(jsonResp.Body); err != nil {
		t.Fatalf("read json body: %v", err)
	}
	_ = jsonResp.Body.Close()
	chkJSON := obsJSON.evaluateSettlement("req-JSON", "route-1", StageAModelDeepSeekV41Flash, coreUsage)
	if !chkJSON.Confirmed || !chkJSON.PositiveTotalDiscrepancy || chkJSON.ExtraTokens != 59 {
		t.Fatalf("expected non-stream JSON positive discrepancy to confirm, got %+v", chkJSON)
	}
}

func TestStageA_TrailingSSEAuditTimeoutBeforeEOFFailsClosed(t *testing.T) {
	origWait := stageATrailingDrainWait
	stageATrailingDrainWait = 60 * time.Millisecond
	t.Cleanup(func() { stageATrailingDrainWait = origWait })

	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, `data: {"id":"hang-1","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}],"usage":{"prompt_tokens":80,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":1},"total_tokens":140}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Keep body open past the drain deadline without sending chunked EOF.
		select {
		case <-r.Context().Done():
		case <-unblock:
		}
	}))
	t.Cleanup(func() {
		close(unblock)
		srv.Close()
	})

	obs := newStageAWireUsageObserver("req-hang", "route-1", StageAModelDeepSeekV41Flash)
	if err := obs.beginRoundTrip("req-hang", "route-1", StageAModelDeepSeekV41Flash); err != nil {
		t.Fatalf("beginRoundTrip: %v", err)
	}
	rtCtx, rtCancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(rtCtx, http.MethodPost, srv.URL, nil)
	if err != nil {
		rtCancel()
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		rtCancel()
		t.Fatalf("RoundTrip: %v", err)
	}
	obs.attachResponse(resp, "text/event-stream", rtCancel)

	// Mimic Core provider/openai stopping immediately on [DONE] and calling resp.Body.Close().
	br := bufio.NewReader(resp.Body)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("unexpected read error before [DONE]: %v", err)
		}
		if strings.TrimSpace(line) == "data: [DONE]" {
			break
		}
	}
	_ = resp.Body.Close()

	coreUsage := protocol.Usage{
		PromptTokens:     80,
		CompletionTokens: 1,
		TotalTokens:      140,
		InputUsage: &protocol.InputUsage{
			CompleteInputs:  1,
			CompleteOutputs: 1,
			InvalidTotals:   1,
		},
	}
	if chk := obs.evaluateSettlement("req-hang", "route-1", StageAModelDeepSeekV41Flash, coreUsage); chk.Confirmed {
		t.Fatalf("SSE stream whose trailing audit timed out before EOF MUST fail closed, got %+v", chk)
	}
}
