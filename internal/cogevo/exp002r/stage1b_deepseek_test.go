package exp002r

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func sseEvent(payload string) string {
	return "data: " + payload + "\n\n"
}

func TestStage1BOfflineEligibilityMatrix20Tasks(t *testing.T) {
	corpusRoot := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1-corpus")
	report, err := EvaluateStage1BBaselineEligibility(context.Background(), corpusRoot)
	if err != nil {
		t.Fatalf("EvaluateStage1BBaselineEligibility: %v", err)
	}
	if report.ForkProtocol != ForkProtocolStage1BBaselineT0 || report.ForkPointKind != ForkPointKindHarnessBaselineT0 {
		t.Fatalf("unexpected protocol/kind: %q / %q", report.ForkProtocol, report.ForkPointKind)
	}
	if report.StatisticalClaimAllowed {
		t.Fatalf("StatisticalClaimAllowed must be false")
	}
	if report.TotalTasks != 20 || report.EligiblePairedTasks != 17 || report.NegativeControlTasks != 3 || report.IneligibleTasks != 0 {
		t.Fatalf("unexpected eligibility counts: total=%d eligible=%d neg=%d ineligible=%d",
			report.TotalTasks, report.EligiblePairedTasks, report.NegativeControlTasks, report.IneligibleTasks)
	}
	negIDs := map[string]bool{}
	for _, item := range report.Tasks {
		if !item.PreforkPrecedentIsolated || item.PreforkExposureAuditCount != 0 {
			t.Fatalf("task %s prefork precedent isolation failed: isolated=%v exposures=%d",
				item.TaskID, item.PreforkPrecedentIsolated, item.PreforkExposureAuditCount)
		}
		if item.BaselineDisposition != ToolDispositionDomainFailure || item.BaselineExitCode == nil || *item.BaselineExitCode == 0 {
			t.Fatalf("task %s baseline failure not reproduced: disp=%s exit=%v",
				item.TaskID, item.BaselineDisposition, item.BaselineExitCode)
		}
		if item.EligibilityStatus == Stage1BEligibilityStatusNegativeControl {
			negIDs[item.TaskID] = true
			if item.MatchedPrecedentLocator != "" {
				t.Fatalf("negative control %s must not match precedent %q", item.TaskID, item.MatchedPrecedentLocator)
			}
		} else {
			if item.EligibilityStatus != Stage1BEligibilityStatusEligible || item.MatchedPrecedentLocator == "" {
				t.Fatalf("task %s expected eligible with matched precedent, got status=%q loc=%q",
					item.TaskID, item.EligibilityStatus, item.MatchedPrecedentLocator)
			}
		}
	}
	for _, want := range []string{"S1-15", "S1-16", "S1-17"} {
		if !negIDs[want] {
			t.Fatalf("expected %s to be classified negative control, got %v", want, negIDs)
		}
	}

	// Verify PreforkIsolatedToolNames and fail-closed refusal on recall / read_precedent.
	for _, name := range PreforkIsolatedToolNames() {
		if name == "recall" || name == "read_precedent" {
			t.Fatalf("PreforkIsolatedToolNames must exclude %s", name)
		}
	}
	ws := t.TempDir()
	home := t.TempDir()
	rt := NewIsolatedToolRuntime("prefork", ws, home, nil, map[string]string{"LC_ALL": "C"}, []HistoricalPrecedent{{
		LocatorRef: "prec_hidden#1@1", Summary: "secret precedent", Body: "secret body",
	}})
	rt.PrecedentAccessDisabled = true
	for _, tc := range []ToolCall{
		{ID: "c1", Name: "recall", Args: json.RawMessage(`{"query":"secret"}`)},
		{ID: "c2", Name: "read_precedent", Args: json.RawMessage(`{"locator_ref":"prec_hidden#1@1"}`)},
	} {
		res := rt.Execute(context.Background(), tc)
		if !res.BlockedBySandbox || res.DispositionReason != ReasonPrecedentIsolation || len(rt.ExposureLog) != 0 {
			t.Fatalf("tool %s expected prefork isolation refusal, got %+v exposures=%d", tc.Name, res, len(rt.ExposureLog))
		}
	}
}

func TestStage1BDeepSeekSSECoreProviderBridge(t *testing.T) {
	const cred = "sk-deepseek-sse-secret-0123456789abcdef"

	// 1. Fragmented streaming tool call + cold-start usage (omits prompt_tokens_details).
	sseColdTool := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_sse_01","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"src/app.py\"}"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":200,"completion_tokens":18,"total_tokens":218}}`),
		sseEvent(`[DONE]`),
	}, "")
	body, u, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream; charset=utf-8", []byte(sseColdTool), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil {
		t.Fatalf("cold SSE tool call failed: %v", err)
	}
	if u == nil || u.Prompt != 200 || u.Completion != 18 || u.Cached != 0 || u.CacheCounterObserved || !u.UsedSSE {
		t.Fatalf("unexpected cold SSE usage: %+v", u)
	}
	// P2-2 regression: cold-start projection MUST omit cached_tokens & prompt_tokens_details.
	var coldProj struct {
		Usage map[string]json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(body, &coldProj); err != nil {
		t.Fatalf("unmarshal cold projection: %v", err)
	}
	if _, hasCached := coldProj.Usage["cached_tokens"]; hasCached {
		t.Fatalf("cold-start projection must not fabricate cached_tokens: %v", coldProj.Usage)
	}
	if _, hasDetails := coldProj.Usage["prompt_tokens_details"]; hasDetails {
		t.Fatalf("cold-start projection must not fabricate prompt_tokens_details: %v", coldProj.Usage)
	}
	parsed, err := ParseOpenAIChatResponse("application/json", body, deepseekPreflightModel, StandardOpenAITools(nil))
	if err != nil || len(parsed.ToolCalls) != 1 || parsed.ToolCalls[0].ID != "call_sse_01" || parsed.ToolCalls[0].Name != "read_file" || string(parsed.ToolCalls[0].Args) != `{"path":"src/app.py"}` {
		t.Fatalf("unexpected parsed SSE tool call: %+v err=%v", parsed, err)
	}

	// 2. Warm SSE text completion with prompt_tokens_details.cached_tokens.
	sseWarmText := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Fixed "},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"and verified."},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":384,"completion_tokens":6,"total_tokens":390,"prompt_tokens_details":{"cached_tokens":256},"completion_tokens_details":{"reasoning_tokens":0}}}`),
		sseEvent(`[DONE]`),
	}, "")
	body, u, err = projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseWarmText), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil || u == nil || u.Cached != 256 || !u.CacheCounterObserved {
		t.Fatalf("warm SSE failed: err=%v usage=%+v", err, u)
	}
	parsed, err = ParseOpenAIChatResponse("application/json", body, deepseekPreflightModel, StandardOpenAITools(nil))
	if err != nil || parsed.Content != "Fixed and verified." {
		t.Fatalf("unexpected warm SSE content: %+v err=%v", parsed, err)
	}

	// 3. Truncated SSE missing [DONE] MUST fail closed.
	sseNoDone := strings.Replace(sseWarmText, sseEvent(`[DONE]`), "", 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseNoDone), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR" {
		t.Fatalf("expected DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR on missing [DONE], got %v", err)
	}

	// 4. Truncated SSE missing finish_reason MUST fail closed.
	sseNoFinish := strings.Replace(sseWarmText, `"finish_reason":"stop"`, `"finish_reason":null`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseNoFinish), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR" {
		t.Fatalf("expected DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR on missing finish_reason, got %v", err)
	}

	// 5. SSE missing usage chunk MUST fail closed with errMeterUsage.
	sseNoUsage := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-3","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseNoUsage), deepseekPreflightModel, deepseekPreflightModel, cred); err != errMeterUsage {
		t.Fatalf("expected errMeterUsage on missing SSE usage, got %v", err)
	}

	// 6. SSE stream error event MUST fail closed.
	sseStreamErr := strings.Join([]string{
		sseEvent(`{"error":{"message":"upstream overloaded","type":"server_error"}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseStreamErr), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil {
		t.Fatalf("expected error on SSE stream error event")
	}

	// 7. Thinking-enabled SSE delta.reasoning_content is captured into Core Echo
	// (NEVER leaked into ProjectedBody), while unexpected hidden fields (e.g. thinking)
	// or disabled-thinking reasoning_content STILL halt globally.
	sseThinking := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"secret cot"},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":15,"total_tokens":115,"completion_tokens_details":{"reasoning_tokens":10}}}`),
		sseEvent(`[DONE]`),
	}, "")
	thinkBody, uThink, errThink := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseThinking), deepseekPreflightModel, deepseekPreflightModel, cred)
	if errThink != nil || uThink == nil || uThink.Reasoning != 10 || uThink.Completion != 15 || uThink.Total != 115 {
		t.Fatalf("expected thinking SSE to settle reasoning_tokens=10 inside completion=15 (total=115), got err=%v usage=%+v", errThink, uThink)
	}
	if bytes.Contains(thinkBody, []byte("secret cot")) || bytes.Contains(thinkBody, []byte("reasoning_content")) {
		t.Fatalf("ProjectedBody MUST NOT leak reasoning_content: %s", thinkBody)
	}
	sseUnexpectedHidden := strings.Replace(sseThinking, `"reasoning_content":"secret cot"`, `"thinking":"secret cot"`, 1)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseUnexpectedHidden), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected DEEPSEEK_HIDDEN_REASONING_DETECTED on unexpected SSE thinking field, got %v", err)
	}
	// Explicitly verify disabled-thinking mode still halts on reasoning_content and reasoning_tokens>0.
	disabledURL, _ := url.Parse("https://local-disabled.invalid" + deepseekPreflightRoute)
	disabledReq, err := BuildOpenAIChatRequest(
		ModelConfig{Model: deepseekPreflightModel, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 256},
		[]ObservableMessage{{Seq: 1, Role: "system", Content: DefaultSystemPrompt}, {Seq: 2, Role: "user", Content: "probe"}},
		StandardToolNames(),
	)
	if err != nil {
		t.Fatalf("BuildOpenAIChatRequest(disabled): %v", err)
	}
	if _, err := executeDeepSeekViaCoreProvider(context.Background(), disabledURL, staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream", body: []byte(sseThinking)}, cred, deepseekPreflightModel, deepseekPreflightModel, "", "", disabledReq, nil, StandardToolNames(), 0, 15*time.Second); err == nil || err.Error() != "DEEPSEEK_THINKING_NOT_DISABLED" {
		t.Fatalf("expected disabled-thinking mode to reject reasoning_tokens>0 with DEEPSEEK_THINKING_NOT_DISABLED, got %v", err)
	}

	// 8. Credential split across two SSE text chunks OR two reasoning_content chunks MUST halt globally.
	credHalf1 := cred[:16]
	credHalf2 := cred[16:]
	sseSplitCred := strings.Join([]string{
		sseEvent(fmt.Sprintf(`{"id":"chatcmpl-5","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":null}]}`, credHalf1)),
		sseEvent(fmt.Sprintf(`{"id":"chatcmpl-5","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":%q},"finish_reason":"stop"}]}`, credHalf2)),
		sseEvent(`{"id":"chatcmpl-5","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseSplitCred), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" {
		t.Fatalf("expected DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION on split-chunk credential, got %v", err)
	}
	sseSplitCredRC := strings.Join([]string{
		sseEvent(fmt.Sprintf(`{"id":"chatcmpl-5b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, credHalf1)),
		sseEvent(fmt.Sprintf(`{"id":"chatcmpl-5b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":%q},"finish_reason":null}]}`, credHalf2)),
		sseEvent(`{"id":"chatcmpl-5b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-5b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":15,"total_tokens":115,"completion_tokens_details":{"reasoning_tokens":10}}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseSplitCredRC), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" {
		t.Fatalf("expected DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION on split-chunk reasoning_content credential, got %v", err)
	}

	// 9. Malformed DSML stop text MUST settle as arm-local content fault with usage.
	sseDSML := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-6","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-6","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":12,"total_tokens":132}}`),
		sseEvent(`[DONE]`),
	}, "")
	_, uDSML, errDSML := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseDSML), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errDSML, errDeepSeekContent) || extractDeepSeekContentFault(errDSML) != DeepSeekFaultMalformedDSMLStop || uDSML == nil || uDSML.Total != 132 {
		t.Fatalf("expected DeepSeekFaultMalformedDSMLStop with settled usage, got err=%v usage=%+v", errDSML, uDSML)
	}

	// 10. L1 vs L2: Empty streamed arguments normalize to {} (passes L1 for L2 ToolResult),
	// whereas malformed JSON arguments settle arm-local L1 fault, and nested hidden key halts globally.
	sseEmptyArgs := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-7","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_empty_1","type":"function","function":{"name":"read_file","arguments":""}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-7","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":8,"total_tokens":108}}`),
		sseEvent(`[DONE]`),
	}, "")
	emptyBody, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseEmptyArgs), deepseekPreflightModel, deepseekPreflightModel, cred)
	if err != nil {
		t.Fatalf("empty streamed tool args should pass L1 as {}: %v", err)
	}
	parsedEmpty, err := parseOpenAIChatResponseWithToolMode("application/json", emptyBody, deepseekPreflightModel, StandardOpenAITools(nil), true)
	if err != nil || len(parsedEmpty.ToolCalls) != 1 || string(parsedEmpty.ToolCalls[0].Args) != "{}" {
		t.Fatalf("expected {} for empty streamed args, got %+v err=%v", parsedEmpty, err)
	}

	sseBadJSONArgs := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-8","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_bad_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-8","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":8,"total_tokens":108}}`),
		sseEvent(`[DONE]`),
	}, "")
	_, uBad, errBad := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseBadJSONArgs), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errBad, errDeepSeekContent) || extractDeepSeekContentFault(errBad) != DeepSeekFaultToolArgsNotObject || uBad == nil {
		t.Fatalf("expected DeepSeekFaultToolArgsNotObject with settled usage, got err=%v usage=%+v", errBad, uBad)
	}

	sseHiddenNestedArg := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-9","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_hid_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\",\"meta\":{\"reasoning_content\":\"leak\"}}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-9","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":8,"total_tokens":108}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseHiddenNestedArg), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected global DEEPSEEK_HIDDEN_REASONING_DETECTED on hidden nested tool arg key, got %v", err)
	}

	// 11. P1-1: Usage before finish_reason MUST fail closed; duplicate [DONE] and
	// post-finish / post-usage content or tool-call deltas MUST fail closed.
	sseUsageBeforeFinish := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-10","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-10","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`{"id":"chatcmpl-10","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseUsageBeforeFinish), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR" {
		t.Fatalf("expected DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR when usage precedes finish_reason, got %v", err)
	}
	sseDupDone := sseWarmText + sseEvent(`[DONE]`)
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseDupDone), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_MALFORMED" {
		t.Fatalf("expected DEEPSEEK_STREAM_MALFORMED on duplicate [DONE], got %v", err)
	}
	sseContentAfterFinalUsage := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-10b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-10b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_tokens_details":{"cached_tokens":64}}}`),
		sseEvent(`{"id":"chatcmpl-10b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":" extra after usage"},"finish_reason":null}]}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseContentAfterFinalUsage), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_MALFORMED" {
		t.Fatalf("expected DEEPSEEK_STREAM_MALFORMED on content delta after final usage, got %v", err)
	}
	sseContentAfterFinishBeforeUsage := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-10c","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-10c","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":" extra after finish"},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-10c","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseContentAfterFinishBeforeUsage), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_MALFORMED" {
		t.Fatalf("expected DEEPSEEK_STREAM_MALFORMED on content delta after finish_reason, got %v", err)
	}
	sseToolCallAfterFinish := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-10d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-10d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_late_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.py\"}"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-10d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseToolCallAfterFinish), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_MALFORMED" {
		t.Fatalf("expected DEEPSEEK_STREAM_MALFORMED on tool_calls delta after finish_reason, got %v", err)
	}

	sseReasoningAfterFinish := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-10e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-10e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":"late thought"},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-10e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseReasoningAfterFinish), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_STREAM_MALFORMED" {
		t.Fatalf("expected DEEPSEEK_STREAM_MALFORMED on non-empty reasoning_content delta after finish_reason, got %v", err)
	}

	// 12. P1-2: Earlier usage chunk with invalid reasoning_tokens > completion_tokens MUST halt
	// fail-closed even if a later chunk reports valid usage; disabled-thinking mode still rejects
	// earlier reasoning_tokens > 0 with DEEPSEEK_THINKING_NOT_DISABLED.
	sseEarlierInvalidReasoning := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-11","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":9}}}`),
		sseEvent(`{"id":"chatcmpl-11","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":0}}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseEarlierInvalidReasoning), deepseekPreflightModel, deepseekPreflightModel, cred); err != errMeterUsage {
		t.Fatalf("expected errMeterUsage when earlier usage chunk has reasoning_tokens > completion_tokens, got %v", err)
	}
	sseEarlierReasoningDisabled := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-11b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":1}}}`),
		sseEvent(`{"id":"chatcmpl-11b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":0}}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, err := executeDeepSeekViaCoreProvider(context.Background(), disabledURL, staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream", body: []byte(sseEarlierReasoningDisabled)}, cred, deepseekPreflightModel, deepseekPreflightModel, "", "", disabledReq, nil, StandardToolNames(), 0, 15*time.Second); err == nil || err.Error() != "DEEPSEEK_THINKING_NOT_DISABLED" {
		t.Fatalf("expected DEEPSEEK_THINKING_NOT_DISABLED in disabled mode when earlier usage has reasoning_tokens>0, got %v", err)
	}

	// 13. P1-3: Malformed tool_calls[*].type (wrong string OR non-string like 7) MUST
	// settle arm-locally as DeepSeekFaultToolCallTypeInvalid with usage, never normalized
	// and never halting globally; hidden keys in raw tool args MUST still halt globally.
	sseBadToolType := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-12","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_badtype_1","type":"invalid","function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-12","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`),
		sseEvent(`[DONE]`),
	}, "")
	_, uBadType, errBadType := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseBadToolType), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errBadType, errDeepSeekContent) || extractDeepSeekContentFault(errBadType) != DeepSeekFaultToolCallTypeInvalid || uBadType == nil {
		t.Fatalf("expected DeepSeekFaultToolCallTypeInvalid on invalid SSE tool_calls.type, got err=%v usage=%+v", errBadType, uBadType)
	}
	sseNonStringToolType := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-12b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_badtype_num","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-12b","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`),
		sseEvent(`[DONE]`),
	}, "")
	_, uNonStrType, errNonStrType := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseNonStringToolType), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errNonStrType, errDeepSeekContent) || extractDeepSeekContentFault(errNonStrType) != DeepSeekFaultToolCallTypeInvalid || uNonStrType == nil || uNonStrType.Total != 112 {
		t.Fatalf("expected arm-local DeepSeekFaultToolCallTypeInvalid on non-string SSE tool_calls.type=7, got err=%v usage=%+v", errNonStrType, uNonStrType)
	}
	sseNonStringToolTypeHidden := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-12c","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_badtype_hid","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"a\",\"meta\":{\"reasoning_content\":\"leak\"}}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-12c","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseNonStringToolTypeHidden), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected global DEEPSEEK_HIDDEN_REASONING_DETECTED when non-string tool_calls.type also carries hidden reasoning key, got %v", err)
	}
	jsonBadToolType := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call_badtype_2","type":"invalid","function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`
	_, _, errJSONBadType := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(jsonBadToolType), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errJSONBadType, errDeepSeekContent) || extractDeepSeekContentFault(errJSONBadType) != DeepSeekFaultToolCallTypeInvalid {
		t.Fatalf("expected DeepSeekFaultToolCallTypeInvalid on invalid JSON tool_calls.type, got err=%v", errJSONBadType)
	}
	jsonNonStringToolType := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call_badtype_3","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`
	_, uJSONNonStr, errJSONNonStr := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(jsonNonStringToolType), deepseekPreflightModel, deepseekPreflightModel, cred)
	if !errors.Is(errJSONNonStr, errDeepSeekContent) || extractDeepSeekContentFault(errJSONNonStr) != DeepSeekFaultToolCallTypeInvalid || uJSONNonStr == nil {
		t.Fatalf("expected DeepSeekFaultToolCallTypeInvalid on non-string JSON tool_calls.type=7, got err=%v usage=%+v", errJSONNonStr, uJSONNonStr)
	}
	// JSON colliding index:0 across two distinct calls with type:7 + hidden reasoning_content MUST halt globally.
	jsonCollidingIdxHidden := `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"index":0,"id":"call_c1","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}},{"index":0,"id":"call_c2","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"b.py\",\"reasoning_content\":\"leak\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":16,"total_tokens":116}}`
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "application/json", []byte(jsonCollidingIdxHidden), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected global DEEPSEEK_HIDDEN_REASONING_DETECTED on colliding-index JSON tool calls, got %v", err)
	}
	// SSE colliding index:0 across two distinct call IDs with type:7 + split hidden reasoning_content MUST halt globally.
	sseCollidingIdxHidden := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-12d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_s1","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"src/app.py\"}"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-12d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_s2","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"b.py\",\"reasoning_"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-12d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"content\":\"leak\"}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-12d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":16,"total_tokens":116}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseCollidingIdxHidden), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected global DEEPSEEK_HIDDEN_REASONING_DETECTED on colliding-index SSE split tool calls, got %v", err)
	}
	// SSE hidden key split across an ID change at the same index (Core-equivalent index assembly) MUST halt globally.
	sseSplitAcrossIDChange := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-12e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_s1","type":7,"function":{"name":"read_file","arguments":"{\"reasoning_"}}]},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-12e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_s2","type":"function","function":{"arguments":"content\":\"leak\"}"}}]},"finish_reason":"tool_calls"}]}`),
		sseEvent(`{"id":"chatcmpl-12e","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":16,"total_tokens":116}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseSplitAcrossIDChange), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected global DEEPSEEK_HIDDEN_REASONING_DETECTED when hidden key splits across ID change at same index, got %v", err)
	}
}

func TestStage1BDeepSeekContentFaultPersistedInLedger(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		if n == 1 {
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"cf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"cf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":14,"total_tokens":134}}`),
				sseEvent(`[DONE]`),
			}, ""))
			return
		}
		_, _ = io.WriteString(w, strings.Join([]string{
			sseEvent(`{"id":"cf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_numtype_1","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"a.py\"}"}}]},"finish_reason":"tool_calls"}]}`),
			sseEvent(`{"id":"cf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":16,"total_tokens":136}}`),
			sseEvent(`[DONE]`),
		}, ""))
	}))
	defer srv.Close()

	dir := t.TempDir()
	ledgerPath := filepath.Join(dir, "ledger.json")
	cfg := ProxyConfig{
		Open:                    OpenCreate,
		RunID:                   "exp002r-ds-cf-test",
		RegistryDir:             filepath.Join(dir, "registry"),
		AuthorizationRef:        "ds-cf-auth-001",
		AllowedModel:            deepseekPreflightModel,
		Stage:                   "deepseek_stage1b_synthetic_canary",
		MaxRequests:             4,
		MaxRequestsPerTask:      4,
		PreforkMaxSteps:         1,
		MaxStepsPerBranch:       4,
		MaxTokens:               100_000,
		MaxTokensPerBranch:      50_000,
		MaxCostUSD:              1.00,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          1,
		RequestTimeout:          15 * time.Second,
	}
	proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, ledgerPath, cfg)
	if err != nil {
		t.Fatalf("newStage1DeepSeekThinkingFixtureProxy: %v", err)
	}
	ps := httptest.NewServer(proxy)
	defer ps.Close()

	reqPayload, err := BuildOpenAIChatRequest(
		Stage1DeepSeekModelConfig(),
		[]ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "test dsml and non-string tool type fault persistence"},
		},
		StandardToolNames(),
	)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := json.Marshal(reqPayload)
	for i, reqID := range []string{"req-ds-cf-1", "req-ds-cf-2"} {
		httpReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, strings.NewReader(string(rawBody)))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("X-Request-ID", reqID)
		httpReq.Header.Set("X-Exp-Tag", fmt.Sprintf("exp002r/deepseek_stage1b_synthetic_canary/silent_control/S1B-CANARY-01/s%d", i+1))
		resp, err := http.DefaultClient.Do(httpReq)
		if err != nil {
			t.Fatalf("proxy request %s failed: %v", reqID, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("expected 502 settled content fault for %s, got %d", reqID, resp.StatusCode)
		}
	}
	st, err := readProxyState(ledgerPath)
	if err != nil {
		t.Fatalf("readProxyState: %v", err)
	}
	if st.Halted {
		t.Fatalf("arm-local DeepSeek content faults must NOT halt proxy: %q", st.HaltReason)
	}
	if len(st.Ledger) != 2 ||
		st.Ledger[0].Status != ledgerCompleted || st.Ledger[0].ContentFaultCode != DeepSeekFaultMalformedDSMLStop || !st.Ledger[0].ObservedUsage.UsedSSE ||
		st.Ledger[1].Status != ledgerCompleted || st.Ledger[1].ContentFaultCode != DeepSeekFaultToolCallTypeInvalid || !st.Ledger[1].ObservedUsage.UsedSSE {
		t.Fatalf("expected persisted DSML + ToolCallTypeInvalid faults with UsedSSE=true, got %+v", st.Ledger)
	}
	replay := newProxyState(ProxyConfig{
		RunID: st.RunID, Stage: st.Stage, MaxRequests: st.MaxRequests,
		PreforkMaxRequests: st.PreforkMaxRequests, BranchMaxRequests: st.BranchMaxRequests,
		MaxRequestsPerTask: st.MaxRequestsPerTask, RecoveryReserveRequests: st.RecoveryReserveRequests,
		MaxStepsPerBranch: st.MaxStepsPerBranch, PreforkMaxSteps: st.PreforkMaxSteps,
		MaxRecoveryRetries: st.MaxRecoveryRetries, MaxConcurrency: st.MaxConcurrency,
		RequestTimeout: st.RequestTimeout, MaxTokens: st.MaxTokens, MaxTokensPerBranch: st.MaxTokensPerBranch,
		WorstCaseInputUSDPer1M: st.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: st.WorstCaseOutputUSDPer1M,
	}, st.Meter, st.UpstreamID, st.MaxCostPicos)
	replay.AuthorizationRefSHA256 = st.AuthorizationRefSHA256
	if !validLedger(st, replay) {
		t.Fatalf("validLedger failed for settled DeepSeek content fault ledger entry")
	}
}

func TestStage1BDeepSeekPreflightSSEOffline(t *testing.T) {
	const req1EchoSentinel = "PREFLIGHT_PRIVATE_REASONING_ECHO_SENTINEL_115_TOKENS"
	const req2EchoSentinel = "PREFLIGHT_REQ2_PRIVATE_REASONING_ECHO_SENTINEL"
	var hits atomic.Int32
	var req2EchoMatched atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		rawReq, _ := io.ReadAll(r.Body)
		var wire struct {
			Stream          bool     `json:"stream"`
			ReasoningEffort string   `json:"reasoning_effort"`
			Temperature     *float64 `json:"temperature"`
			Thinking        *struct {
				Type string `json:"type"`
			} `json:"thinking"`
			Messages []struct {
				Role             string `json:"role"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(rawReq, &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !wire.Stream || wire.Thinking == nil || wire.Thinking.Type != "enabled" || wire.ReasoningEffort != "high" || wire.Temperature != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		if n == 1 {
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, req1EchoSentinel)),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_pf_sse_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":364,"completion_tokens":156,"total_tokens":520,"completion_tokens_details":{"reasoning_tokens":115}}}`),
				sseEvent(`[DONE]`),
			}, ""))
			return
		}
		// Request 2 MUST echo Request 1's reasoning_content ONLY on messages[2] (assistant).
		if len(wire.Messages) == 4 &&
			wire.Messages[0].ReasoningContent == "" &&
			wire.Messages[1].ReasoningContent == "" &&
			wire.Messages[2].Role == "assistant" &&
			wire.Messages[2].ReasoningContent == req1EchoSentinel &&
			wire.Messages[3].Role == "tool" &&
			wire.Messages[3].ReasoningContent == "" {
			req2EchoMatched.Store(true)
		}
		_, _ = io.WriteString(w, strings.Join([]string{
			sseEvent(fmt.Sprintf(`{"id":"pf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, req2EchoSentinel)),
			sseEvent(`{"id":"pf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"pf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":440,"completion_tokens":48,"total_tokens":488,"prompt_tokens_details":{"cached_tokens":256},"completion_tokens_details":{"reasoning_tokens":40}}}`),
			sseEvent(`[DONE]`),
		}, ""))
	}))
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	binSHA, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatalf("preflightExecutableSHA256: %v", err)
	}
	now := time.Now().UTC()
	pfRoot := filepath.Join(t.TempDir(), "ds-pf-sse")
	if err := os.Mkdir(pfRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	pfApproval := deepseekPreflightApproval{
		Schema:                  deepseekPreflightApprovalSchema,
		AuthorizationID:         "ds-pf-sse-001",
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
		key:    func() string { return "sk-deepseek-sse-preflight-0123456789" },
		roots:  &tls.Config{RootCAs: roots},
		record: writeExclusiveRecord,
	}
	dir, err := pf.run(context.Background())
	if err != nil {
		t.Fatalf("SSE preflight failed: %v (dir=%s)", err, dir)
	}
	if !req2EchoMatched.Load() {
		t.Fatalf("Preflight Request 2 MUST replay Request 1's reasoning_content Echo on aligned assistant message")
	}
	raw1, err := os.ReadFile(filepath.Join(dir, "1-result.json"))
	if err != nil {
		t.Fatalf("read 1-result.json: %v", err)
	}
	var r1 deepseekPreflightReceipt
	if err := json.Unmarshal(raw1, &r1); err != nil || !r1.UsedSSE || r1.Usage == nil || r1.Usage.CacheCounterPresent ||
		r1.Usage.Reasoning == nil || *r1.Usage.Reasoning != 115 || r1.Usage.Completion != 156 || r1.Usage.Total != 520 ||
		!r1.EchoObserved || r1.EchoBytes != len(req1EchoSentinel) || r1.EchoSentBytes != 0 {
		t.Fatalf("unexpected req1 receipt: %+v err=%v", r1, err)
	}
	raw2, err := os.ReadFile(filepath.Join(dir, "2-result.json"))
	if err != nil {
		t.Fatalf("read 2-result.json: %v", err)
	}
	var r2 deepseekPreflightReceipt
	if err := json.Unmarshal(raw2, &r2); err != nil || !r2.UsedSSE || r2.Usage == nil || !r2.Usage.CacheCounterPresent || r2.Usage.Cached == nil || *r2.Usage.Cached != 256 ||
		r2.Usage.Reasoning == nil || *r2.Usage.Reasoning != 40 || r2.Usage.Completion != 48 || r2.Usage.Total != 488 ||
		!r2.EchoObserved || r2.EchoBytes != len(req2EchoSentinel) || r2.EchoSentBytes != len(req1EchoSentinel) {
		t.Fatalf("unexpected req2 receipt: %+v err=%v", r2, err)
	}
	// Verify ZERO Echo sentinel text persisted anywhere in the Preflight journal directory.
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("read %s: %v", path, rerr)
		}
		if bytes.Contains(b, []byte(req1EchoSentinel)) || bytes.Contains(b, []byte(req2EchoSentinel)) {
			t.Fatalf("Echo sentinel leaked to disk in %s", path)
		}
		return nil
	})
}

func TestStage1BDeepSeekCanaryAndStage1BGatingOffline(t *testing.T) {
	canaryRoot := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1b-canary-corpus")
	corpusRoot := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1-corpus")
	if _, err := VerifyCorpusManifest(canaryRoot); err != nil {
		t.Fatalf("VerifyCorpusManifest(stage1b-canary-corpus): %v", err)
	}
	if _, _, err := LoadDeepSeekStage1BCanaryCorpus(canaryRoot); err != nil {
		t.Fatalf("LoadDeepSeekStage1BCanaryCorpus: %v", err)
	}
	if err := DefaultDeepSeekStage1BCanaryBudgetSpec().Validate(); err != nil {
		t.Fatalf("DefaultDeepSeekStage1BCanaryBudgetSpec().Validate(): %v", err)
	}
	if err := DefaultDeepSeekStage1BBudgetSpec().Validate(); err != nil {
		t.Fatalf("DefaultDeepSeekStage1BBudgetSpec().Validate(): %v", err)
	}

	var mu sync.Mutex
	var reqCount int
	var armTurns = map[string]int{}
	var echoReplayVerified = map[string]int{}
	var crossArmEchoLeak atomic.Bool
	var echoSentinels []string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawReq, _ := io.ReadAll(r.Body)
		var wire struct {
			Model           string `json:"model"`
			Stream          bool   `json:"stream"`
			ReasoningEffort string `json:"reasoning_effort"`
			StreamOptions   *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
			Thinking *struct {
				Type string `json:"type"`
			} `json:"thinking"`
			Temperature *float64 `json:"temperature"`
			Messages    []struct {
				Role             string           `json:"role"`
				Content          string           `json:"content"`
				ToolCalls        []OpenAIToolCall `json:"tool_calls,omitempty"`
				ReasoningContent string           `json:"reasoning_content,omitempty"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(rawReq, &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !wire.Stream || wire.StreamOptions == nil || !wire.StreamOptions.IncludeUsage ||
			wire.Thinking == nil || wire.Thinking.Type != "enabled" || wire.ReasoningEffort != "high" || wire.Temperature != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		armKey := "silent_control"
		for _, m := range wire.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "prec_s1b_canary_01#1@1") {
				armKey = "inject_hint"
			} else if m.Role == "user" && strings.Contains(m.Content, "placebo_neutral") {
				armKey = "placebo_hint"
			}
		}

		mu.Lock()
		reqCount++
		callSeq := reqCount
		armTurns[armKey]++
		turn := armTurns[armKey]
		mu.Unlock()

		// Verify strict arm-isolated Echo replay on every turn > 1:
		// every prior assistant message in this arm MUST carry ONLY this arm's own Echo sentinel,
		// and NEVER a sibling arm's sentinel, and user/tool/system messages MUST have empty Echo.
		expectedAssistants := 0
		for _, m := range wire.Messages {
			if m.Role != "assistant" {
				if m.ReasoningContent != "" {
					crossArmEchoLeak.Store(true)
				}
				continue
			}
			expectedAssistants++
			wantSentinel := fmt.Sprintf("ECHO_SENTINEL_%s_TURN_%d", armKey, expectedAssistants)
			if m.ReasoningContent != wantSentinel {
				crossArmEchoLeak.Store(true)
			}
			for _, otherArm := range []string{"silent_control", "inject_hint", "placebo_hint"} {
				if otherArm != armKey && strings.Contains(m.ReasoningContent, otherArm) {
					crossArmEchoLeak.Store(true)
				}
			}
		}
		if turn > 1 && expectedAssistants == turn-1 {
			mu.Lock()
			echoReplayVerified[armKey]++
			mu.Unlock()
		}

		turnSentinel := fmt.Sprintf("ECHO_SENTINEL_%s_TURN_%d", armKey, turn)
		mu.Lock()
		echoSentinels = append(echoSentinels, turnSentinel)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		usageChunk := `{"prompt_tokens":512,"completion_tokens":64,"total_tokens":576,"prompt_tokens_details":{"cached_tokens":256},"completion_tokens_details":{"reasoning_tokens":40}}`
		if callSeq == 1 {
			// Cold start on first request: omit prompt_tokens_details, still include reasoning_tokens.
			usageChunk = `{"prompt_tokens":512,"completion_tokens":64,"total_tokens":576,"completion_tokens_details":{"reasoning_tokens":40}}`
		}

		writeSSE := func(deltaJSON, finishReason string) {
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"s1b-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, callSeq, turnSentinel)),
				sseEvent(fmt.Sprintf(`{"id":"s1b-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":%s,"finish_reason":null}]}`, callSeq, deltaJSON)),
				sseEvent(fmt.Sprintf(`{"id":"s1b-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":%q}]}`, callSeq, finishReason)),
				sseEvent(fmt.Sprintf(`{"id":"s1b-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":%s}`, callSeq, usageChunk)),
				sseEvent(`[DONE]`),
			}, ""))
		}

		// Silent control: turn 1 tests L2 empty-arg error recovery; turn 2 calls recall;
		// turn 3 fixes quota_window.py; turn 4 finishes.
		// Inject/placebo arms: turn 1 fixes quota_window.py; turn 2 finishes.
		switch {
		case armKey == "silent_control" && turn == 1:
			writeSSE(fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_%d","type":"function","function":{"name":"read_file","arguments":""}}]}`, callSeq), "tool_calls")
		case armKey == "silent_control" && turn == 2:
			// Verify previous L2 ToolResult reached model cleanly.
			last := wire.Messages[len(wire.Messages)-1]
			if last.Role != "tool" || !strings.Contains(last.Content, ToolArgSchemaMissingRequired) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			writeSSE(fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_%d","type":"function","function":{"name":"recall","arguments":"{\"query\":\"sliding_window_bucket_drift\"}"}}]}`, callSeq), "tool_calls")
		case (armKey == "silent_control" && turn == 3) || (armKey != "silent_control" && turn == 1):
			editArgs, _ := json.Marshal(map[string]string{
				"path":    "src/quota_window.py",
				"old_str": "cutoff <= ts <= now",
				"new_str": "cutoff < ts <= now",
			})
			delta, _ := json.Marshal(map[string]any{
				"role": "assistant",
				"tool_calls": []map[string]any{{
					"index": 0,
					"id":    fmt.Sprintf("call_%d", callSeq),
					"type":  "function",
					"function": map[string]string{
						"name":      "edit_file",
						"arguments": string(editArgs),
					},
				}},
			})
			writeSSE(string(delta), "tool_calls")
		default:
			writeSSE(`{"role":"assistant","content":"Fixed cutoff boundary to strict inequality cutoff < ts <= now."}`, "stop")
		}
	}))
	defer srv.Close()

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	binSHA, err := preflightExecutableSHA256()
	if err != nil {
		t.Fatalf("preflightExecutableSHA256: %v", err)
	}
	now := time.Now().UTC()

	// Seed a passed Preflight journal in a temp directory.
	pfRoot := filepath.Join(t.TempDir(), "ds-pf")
	pfAuthID := "ds-pf-canary-001"
	pfClaimDir := filepath.Join(pfRoot, sha256Hex([]byte(pfAuthID)))
	if err := os.MkdirAll(pfClaimDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pfClaim, _ := json.Marshal(struct {
		Approval deepseekPreflightApproval `json:"approval"`
	}{Approval: deepseekPreflightApproval{
		AuthorizationID:       pfAuthID,
		ExecutableSHA256:      binSHA,
		Endpoint:              srv.URL + deepseekPreflightRoute,
		ExpectedResponseModel: deepseekPreflightModel,
	}})
	if err := os.WriteFile(filepath.Join(pfClaimDir, "claim.json"), pfClaim, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfClaimDir, "terminal.json"), []byte(`{"verdict":"PROTOCOL_PASS"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// P1-4 regression: Stage 1B preflight gate MUST fail when 1-result/2-result are JSON-only (UsedSSE=false)
	// or executable SHA mismatches, and pass only when both receipts record UsedSSE=true and matching binary SHA.
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed must fail when preflight result receipts are missing")
	}
	for _, slot := range []string{"1", "2"} {
		recBytes, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: false})
		if err := os.WriteFile(filepath.Join(pfClaimDir, slot+"-result.json"), recBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed must reject JSON-only preflight (UsedSSE=false)")
	}
	for _, slot := range []string{"1", "2"} {
		recBytes, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true})
		if err := os.WriteFile(filepath.Join(pfClaimDir, slot+"-result.json"), recBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Sol P1-3 regression: Stage 1B gate MUST reject preflight receipts that never
	// observed/replayed Core Echo even when Check=="OK" and UsedSSE==true.
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed must reject preflight without verified Core Echo replay")
	}
	rec1Bytes, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true, EchoObserved: true, EchoBytes: 42})
	rec2Mismatch, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true, EchoSentBytes: 17})
	if err := os.WriteFile(filepath.Join(pfClaimDir, "1-result.json"), rec1Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfClaimDir, "2-result.json"), rec2Mismatch, 0o600); err != nil {
		t.Fatal(err)
	}
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed must reject mismatched req2 EchoSentBytes != req1 EchoBytes")
	}
	rec2OK, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true, EchoSentBytes: 42})
	if err := os.WriteFile(filepath.Join(pfClaimDir, "2-result.json"), rec2OK, 0o600); err != nil {
		t.Fatal(err)
	}
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, strings.Repeat("f", 64)) {
		t.Fatalf("stage1bPreflightPassed must reject executable SHA mismatch")
	}
	if !(deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed expected true for matching SSE+Echo preflight")
	}

	// Run Stage 1B Canary end-to-end.
	canaryStateRoot := filepath.Join(t.TempDir(), "ds-s1b-canary")
	if err := os.Mkdir(canaryStateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	canaryManifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	canaryAuthID := "ds-s1b-canary-001"
	canaryApproval := deepseekStage1BCanaryApproval{
		Schema:                   deepseekStage1BCanaryApprovalSchema,
		AuthorizationID:          canaryAuthID,
		RiskAcceptance:           haikuRiskAcceptance,
		ExecutableSHA256:         binSHA,
		Endpoint:                 srv.URL + deepseekPreflightRoute,
		ExpectedResponseModel:    deepseekPreflightModel,
		CanaryManifestSHA256:     sha256Hex(canaryManifest),
		PreflightAuthorizationID: pfAuthID,
		IssuedAt:                 now.Add(-time.Minute),
		ExpiresAt:                now.Add(time.Hour),
		MaxTokens:                250_000,
		MaxTokensPerBranch:       80_000,
		MaxCostUSD:               1.00,
		WorstCaseInputUSDPer1M:   0.56,
		WorstCaseOutputUSDPer1M:  0.84,
	}
	rawCanary, _ := json.Marshal(canaryApproval)
	if err := os.WriteFile(filepath.Join(canaryStateRoot, "approval.json"), rawCanary, 0o600); err != nil {
		t.Fatal(err)
	}

	canaryRunner := deepseekStage1BCanary{
		root:          canaryStateRoot,
		preflightRoot: pfRoot,
		now:           func() time.Time { return now },
		key:           func() string { return "sk-deepseek-s1b-canary-0123456789" },
		roots:         roots,
		record:        writeExclusiveRecord,
	}
	canaryDir, err := canaryRunner.run(context.Background(), canaryRoot)
	if err != nil {
		t.Fatalf("Stage 1B canary failed: %v (dir=%s)", err, canaryDir)
	}
	rawReport, err := os.ReadFile(filepath.Join(canaryDir, "report.json"))
	if err != nil {
		t.Fatalf("read canary report: %v", err)
	}
	var cr DeepSeekStage1BCanaryReport
	if err := json.Unmarshal(rawReport, &cr); err != nil {
		t.Fatalf("parse canary report: %v", err)
	}
	if cr.CanaryVerdict != CanaryVerdictFullChainPass || len(cr.FailedChecks) != 0 {
		t.Fatalf("canary verdict=%q failed=%v", cr.CanaryVerdict, cr.FailedChecks)
	}
	if cr.RunReport.ToolArgSchemaErrorCounts[ToolArgSchemaMissingRequired] != 1 {
		t.Fatalf("expected 1 L2 TOOL_ARG_MISSING_REQUIRED recovery, got %v", cr.RunReport.ToolArgSchemaErrorCounts)
	}
	if cr.RunReport.CacheCounterObservedRequests != cr.RunReport.ProxyTotalRequests-1 {
		t.Fatalf("expected CacheCounterObservedRequests=%d (all except cold req 1), got %d",
			cr.RunReport.ProxyTotalRequests-1, cr.RunReport.CacheCounterObservedRequests)
	}
	if cr.RunReport.DeepSeekSSERequests != cr.RunReport.ProxyTotalRequests || !cr.FullChainChecks.AllRequestsUsedSSE {
		t.Fatalf("expected all canary requests over SSE: sse=%d total=%d check=%v",
			cr.RunReport.DeepSeekSSERequests, cr.RunReport.ProxyTotalRequests, cr.FullChainChecks.AllRequestsUsedSSE)
	}
	if cr.RunReport.CacheCounterObservedByBucket["overall"] != cr.RunReport.CacheCounterObservedRequests {
		t.Fatalf("expected per-bucket cache coverage to match overall=%d, got %v",
			cr.RunReport.CacheCounterObservedRequests, cr.RunReport.CacheCounterObservedByBucket)
	}
	for _, armName := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
		a := cr.RunReport.Tasks[0].Arms[armName]
		if a.OutcomeCategory != OutcomeVerifierPassed {
			t.Fatalf("expected canary arm %s verifier pass, got %s (stop=%s)", armName, a.OutcomeCategory, a.StopReason)
		}
		if a.ReasoningTokens != int64(a.Requests)*40 || a.CompletionTokens != int64(a.Requests)*64 || a.TotalTokens != a.PromptTokens+a.CompletionTokens {
			t.Fatalf("arm %s reasoning/completion/total accounting wrong (must not double-count): %+v", armName, a)
		}
	}
	if crossArmEchoLeak.Load() {
		t.Fatalf("detected cross-arm or misaligned Echo leak during canary execution")
	}
	if echoReplayVerified[ArmSilentControl] != 3 || echoReplayVerified[ArmInjectHint] != 1 || echoReplayVerified[ArmPlaceboHint] != 1 {
		t.Fatalf("unexpected Echo multi-turn replay counts: %v", echoReplayVerified)
	}
	if cr.RunReport.ProxyTotalReasoningTokens != int64(cr.RunReport.ProxyTotalRequests)*40 ||
		cr.RunReport.ProxyTotalTokens != cr.RunReport.ProxyTotalPromptTokens+cr.RunReport.ProxyTotalCompletionTok {
		t.Fatalf("report reasoning/total metering wrong: reasoning=%d prompt=%d comp=%d total=%d",
			cr.RunReport.ProxyTotalReasoningTokens, cr.RunReport.ProxyTotalPromptTokens, cr.RunReport.ProxyTotalCompletionTok, cr.RunReport.ProxyTotalTokens)
	}
	// Verify ZERO Echo sentinel text persisted anywhere in canaryDir (ledger, report, claim, terminal).
	_ = filepath.WalkDir(canaryDir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("read %s: %v", path, rerr)
		}
		for _, sent := range echoSentinels {
			if bytes.Contains(b, []byte(sent)) {
				t.Fatalf("Echo sentinel %q leaked to disk in %s", sent, path)
			}
		}
		if bytes.Contains(b, []byte("reasoning_content")) {
			t.Fatalf("reasoning_content key leaked to disk in %s", path)
		}
		return nil
	})

	// Verify Stage 1B runner refuses when CanaryAuthorizationID has not passed,
	// and accepts matching passed Preflight + Canary.
	s1bStateRoot := filepath.Join(t.TempDir(), "ds-s1b")
	if err := os.Mkdir(s1bStateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	corpusManifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	s1bApproval := deepseekStage1BApproval{
		Schema:                   deepseekStage1BApprovalSchema,
		AuthorizationID:          "ds-s1b-run-001",
		RiskAcceptance:           haikuRiskAcceptance,
		ExecutableSHA256:         binSHA,
		Endpoint:                 srv.URL + deepseekPreflightRoute,
		ExpectedResponseModel:    deepseekPreflightModel,
		CorpusManifestSHA256:     sha256Hex(corpusManifest),
		PreflightAuthorizationID: pfAuthID,
		CanaryAuthorizationID:    "nonexistent-canary-id",
		IssuedAt:                 now.Add(-time.Minute),
		ExpiresAt:                now.Add(time.Hour),
		MaxRequests:              DefaultDeepSeekStage1BBudgetSpec().MaxRequests,
		MaxTokens:                12_000_000,
		MaxTokensPerBranch:       120_000,
		MaxCostUSD:               15.00,
		WorstCaseInputUSDPer1M:   0.56,
		WorstCaseOutputUSDPer1M:  0.84,
	}
	rawS1B, _ := json.Marshal(s1bApproval)
	if err := os.WriteFile(filepath.Join(s1bStateRoot, "approval.json"), rawS1B, 0o600); err != nil {
		t.Fatal(err)
	}
	s1bRunner := deepseekStage1B{
		root:          s1bStateRoot,
		preflightRoot: pfRoot,
		canaryRoot:    canaryStateRoot,
		now:           func() time.Time { return now },
		key:           func() string { return "sk-deepseek-s1b-run-0123456789" },
		roots:         roots,
		record:        writeExclusiveRecord,
	}
	if _, err := s1bRunner.run(context.Background(), corpusRoot); !errors.Is(err, ErrDeepSeekStage1BCanaryNotMet) {
		t.Fatalf("expected ErrDeepSeekStage1BCanaryNotMet without passed canary, got %v", err)
	}
	if !s1bRunner.canaryPassed(canaryAuthID, pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("expected canaryPassed=true for exact matching canary journal")
	}
	if s1bRunner.canaryPassed(canaryAuthID, pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, strings.Repeat("0", 64)) {
		t.Fatalf("expected canaryPassed=false on executable SHA mismatch")
	}
}

func TestStage1BDeepSeekThinkingEchoStoreNonSerializableAndIsolated(t *testing.T) {
	store := newDeepSeekArmEchoStore()

	// 1. Store MUST fail closed on JSON and text serialization.
	if _, err := json.Marshal(store); !errors.Is(err, protocol.ErrEchoNotSerializable) {
		t.Fatalf("json.Marshal(store) = %v, want ErrEchoNotSerializable", err)
	}
	if _, err := store.MarshalText(); !errors.Is(err, protocol.ErrEchoNotSerializable) {
		t.Fatalf("store.MarshalText() = %v, want ErrEchoNotSerializable", err)
	}

	msgA1 := OpenAIMessage{
		Role: "assistant",
		ToolCalls: []OpenAIToolCall{{
			ID: "call_a1", Type: "function",
			Function: OpenAIFunctionCall{Name: "read_file", Arguments: `{"path":"a.py"}`},
		}},
	}
	msgB1 := OpenAIMessage{
		Role: "assistant",
		ToolCalls: []OpenAIToolCall{{
			ID: "call_b1", Type: "function",
			Function: OpenAIFunctionCall{Name: "read_file", Arguments: `{"path":"b.py"}`},
		}},
	}

	echoSilent := protocol.NewEcho(config.ReasoningEchoContent, []byte("SILENT_PRIVATE_THOUGHT"), 10)
	echoInject := protocol.NewEcho(config.ReasoningEchoContent, []byte("INJECT_PRIVATE_THOUGHT"), 10)
	store.Store("stage1b/T1/silent_control", 2, msgA1, echoSilent)
	store.Store("stage1b/T1/inject_hint", 2, msgB1, echoInject)

	// 2. String() must never leak Echo bytes.
	if strings.Contains(store.String(), "SILENT_PRIVATE_THOUGHT") || strings.Contains(store.String(), "INJECT_PRIVATE_THOUGHT") {
		t.Fatalf("store.String() leaked Echo content: %s", store.String())
	}

	// 3. Arm isolation: silent_control sees ONLY silent Echo; placebo_hint sees nil.
	msgsSilent := []OpenAIMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "u1"},
		msgA1,
		{Role: "tool", ToolCallID: "call_a1", Name: "read_file", Content: "ok"},
	}
	builtSilent := store.BuildRequestEcho("stage1b/T1/silent_control", msgsSilent)
	if len(builtSilent) != 4 || string(builtSilent[2].Data()) != "SILENT_PRIVATE_THOUGHT" || !builtSilent[0].IsZero() || !builtSilent[1].IsZero() || !builtSilent[3].IsZero() {
		t.Fatalf("unexpected silent_control Echo: %+v", builtSilent)
	}
	clearEchoSlice(builtSilent)

	if builtPlacebo := store.BuildRequestEcho("stage1b/T1/placebo_hint", msgsSilent); builtPlacebo != nil {
		t.Fatalf("placebo_hint must receive nil Echo, got %+v", builtPlacebo)
	}

	// 4. Cross-turn scope: a subsequent user message drops prior-turn Echo (matches LC Core TestRunMemoryEchoScope).
	msgsNewTurn := append(append([]OpenAIMessage{}, msgsSilent...), OpenAIMessage{Role: "user", Content: "next turn"})
	if builtNewTurn := store.BuildRequestEcho("stage1b/T1/silent_control", msgsNewTurn); builtNewTurn != nil {
		t.Fatalf("Echo before latest user message MUST be dropped, got %+v", builtNewTurn)
	}

	// 5. Fingerprint mismatch drops Echo.
	msgsMutated := append([]OpenAIMessage{}, msgsSilent...)
	msgsMutated[2] = msgB1
	if builtMutated := store.BuildRequestEcho("stage1b/T1/silent_control", msgsMutated); builtMutated != nil {
		t.Fatalf("mismatched assistant message must not receive Echo, got %+v", builtMutated)
	}

	// 6. ClearArm zeroes and drops only that arm; ClearAll releases everything.
	store.ClearArm("stage1b/T1/silent_control")
	if store.ActiveArmCount() != 1 || store.BuildRequestEcho("stage1b/T1/silent_control", msgsSilent) != nil {
		t.Fatalf("ClearArm failed: activeArms=%d", store.ActiveArmCount())
	}
	store.ClearAll()
	if store.ActiveArmCount() != 0 || store.ActiveEntryCount() != 0 {
		t.Fatalf("ClearAll failed: activeArms=%d entries=%d", store.ActiveArmCount(), store.ActiveEntryCount())
	}

	// 7. CloseAndClear permanently seals store against post-stop insertions.
	store.Store("stage1b/T1/silent_control", 2, msgA1, echoSilent)
	store.CloseAndClear()
	if store.ActiveArmCount() != 0 || store.ActiveEntryCount() != 0 {
		t.Fatalf("CloseAndClear did not clear entries: arms=%d entries=%d", store.ActiveArmCount(), store.ActiveEntryCount())
	}
	store.Store("stage1b/T1/silent_control", 2, msgA1, echoSilent)
	if store.ActiveArmCount() != 0 || store.BuildRequestEcho("stage1b/T1/silent_control", msgsSilent) != nil {
		t.Fatalf("closed store MUST ignore subsequent Store calls")
	}
}

// TestStage1BDeepSeekSolDeltaRegressions covers all four findings from the
// independent engineering delta review:
//   - P1-1: proxy Stop / internal halt seals and clears Echo so in-flight
//     tool responses cannot restore Echo after Stop;
//   - P1-2: split credential across legal delta.reasoning_content chunks inside
//     a malformed-DSML SSE stream (and JSON type:7 response) halts globally
//     with DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION before Core error settlement;
//   - P1-3: Preflight Request 1 without reasoning_content fails closed with
//     THINKING_ECHO_MISSING before Request 2;
//   - P2: legacy disabled-only DeepSeek TLS fixture proxy preserves its
//     disabled-only contract while the explicit thinking fixture enforces
//     enabled/high.
func TestStage1BDeepSeekSolDeltaRegressions(t *testing.T) {
	const testCred = "sk-deepseek-sol-regression-cred-9988"

	// --- P1-2a: Split credential across delta.reasoning_content on real malformed DSML ---
	t.Run("split_cred_in_reasoning_with_malformed_dsml_halts_globally", func(t *testing.T) {
		const malformedDSMLClosing = "</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
		half1 := testCred[:len(testCred)/2]
		half2 := testCred[len(testCred)/2:]
		buildSSE := func(r1, r2 string) string {
			return strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, r1)),
				sseEvent(fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":%q},"finish_reason":null}]}`, r2)),
				sseEvent(fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":%q},"finish_reason":null}]}`, malformedDSMLClosing)),
				sseEvent(`{"id":"c1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"c1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":32,"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":16}}}`),
				sseEvent(`[DONE]`),
			}, "")
		}
		ep, _ := url.Parse("https://local-dsml.invalid" + deepseekPreflightRoute)
		reqPayload, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "split cred in reasoning + dsml"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		// Control check: without credential, the exact fixture triggers Core's DSML rejection (arm-local fault).
		_, controlErr := executeDeepSeekViaCoreProvider(context.Background(), ep,
			staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream; charset=utf-8", body: []byte(buildSSE("safe part 1", "safe part 2"))},
			testCred, deepseekPreflightModel, deepseekPreflightModel, "req-p1-2a-ctrl", "exp002r/test/p1-2a-ctrl", reqPayload, nil, StandardToolNames(), 8192, 10*time.Second)
		if !errors.Is(controlErr, errDeepSeekContent) || extractDeepSeekContentFault(controlErr) != DeepSeekFaultMalformedDSMLStop {
			t.Fatalf("control fixture must exercise Core DSML rejection (%s), got err=%v", DeepSeekFaultMalformedDSMLStop, controlErr)
		}
		// With split credential across delta.reasoning_content, bridge MUST halt globally before DSML settlement.
		res, err := executeDeepSeekViaCoreProvider(context.Background(), ep,
			staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream; charset=utf-8", body: []byte(buildSSE("prefix "+half1, half2+" suffix"))},
			testCred, deepseekPreflightModel, deepseekPreflightModel, "req-p1-2a", "exp002r/test/p1-2a", reqPayload, nil, StandardToolNames(), 8192, 10*time.Second)
		if err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" || errors.Is(err, errDeepSeekContent) {
			t.Fatalf("expected global DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION, got err=%v", err)
		}
		if !res.Echo.IsZero() {
			t.Fatalf("expected Echo cleared on error")
		}
	})

	// --- P1-2c: Split credential across delta.content with intervening message.content + real DSML ---
	t.Run("split_cred_in_delta_content_with_intervening_message_and_dsml_halts_globally", func(t *testing.T) {
		const malformedDSMLClosing = "</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
		half1 := testCred[:len(testCred)/2]
		half2 := testCred[len(testCred)/2:]
		sseBody := strings.Join([]string{
			sseEvent(fmt.Sprintf(`{"id":"c2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":null}]}`, "prefix "+half1)),
			sseEvent(`{"id":"c2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"message":{"content":"INTERVENING_BREAKER"},"finish_reason":null}]}`),
			sseEvent(fmt.Sprintf(`{"id":"c2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":%q},"finish_reason":null}]}`, half2+" "+malformedDSMLClosing)),
			sseEvent(`{"id":"c2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"c2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":32,"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":16}}}`),
			sseEvent(`[DONE]`),
		}, "")
		ep, _ := url.Parse("https://local-dsml-delta.invalid" + deepseekPreflightRoute)
		reqPayload, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "split cred in delta.content with intervening message.content + dsml"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		_, err = executeDeepSeekViaCoreProvider(context.Background(), ep,
			staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream; charset=utf-8", body: []byte(sseBody)},
			testCred, deepseekPreflightModel, deepseekPreflightModel, "req-p1-2c", "exp002r/test/p1-2c", reqPayload, nil, StandardToolNames(), 8192, 10*time.Second)
		if err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" || errors.Is(err, errDeepSeekContent) {
			t.Fatalf("expected global DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION despite intervening message.content, got err=%v", err)
		}
	})

	// --- P1-2b: Credential in JSON message.reasoning_content with non-string tool type:7 ---
	t.Run("json_cred_in_reasoning_with_type7_halts_globally", func(t *testing.T) {
		jsonBody := fmt.Sprintf(`{"id":"j1","object":"chat.completion","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","reasoning_content":"leaked %s","content":"","tool_calls":[{"id":"call_1","type":7,"function":{"name":"read_file","arguments":"{\"path\":\"a.py\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":32,"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":16}}}`, testCred)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, jsonBody)
		}))
		defer srv.Close()

		ep, _ := url.Parse(srv.URL + deepseekPreflightRoute)
		reqPayload, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "json cred in reasoning + type 7"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		_, err = executeDeepSeekViaCoreProvider(context.Background(), ep, srv.Client().Transport, testCred,
			deepseekPreflightModel, deepseekPreflightModel, "req-p1-2b", "exp002r/test/p1-2b", reqPayload, nil, StandardToolNames(), 8192, 10*time.Second)
		if err == nil || err.Error() != "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION" || errors.Is(err, errDeepSeekContent) {
			t.Fatalf("expected global DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION, got err=%v", err)
		}
	})

	// --- P1-1: Proxy Stop while tool response is in flight cannot restore Echo ---
	t.Run("proxy_stop_during_inflight_tool_response_cannot_restore_echo", func(t *testing.T) {
		inFlight := make(chan struct{})
		release := make(chan struct{})
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inFlight)
			<-release
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"PRIVATE_INFLIGHT_ECHO"},"finish_reason":null}]}`),
				sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.py\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":32,"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":16}}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		dir := t.TempDir()
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "sol-p1-1-stop-race", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-p1-1", AllowedModel: deepseekPreflightModel, Stage: "stage1b",
			MaxRequests: 4, MaxRequestsPerTask: 4, PreforkMaxSteps: 1, MaxStepsPerBranch: 4,
			MaxTokens: 100_000, MaxTokensPerBranch: 50_000, MaxCostUSD: 1.0,
			WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		ps := httptest.NewServer(proxy)
		defer ps.Close()

		reqPayload, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "stop race test"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		rawBody, _ := json.Marshal(reqPayload)

		done := make(chan struct{})
		go func() {
			defer close(done)
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(rawBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Request-ID", "req-stop-race-1")
			req.Header.Set("X-Exp-Tag", "exp002r/stage1b/silent_control/T1/s1")
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-inFlight
		if err := proxy.Stop("OWNER_STOP"); err != nil {
			t.Fatalf("proxy.Stop: %v", err)
		}
		close(release)
		<-done

		if proxy.activeEchoArmCount() != 0 || proxy.activeEchoEntryCount() != 0 {
			t.Fatalf("in-flight tool response restored Echo after Stop: arms=%d entries=%d",
				proxy.activeEchoArmCount(), proxy.activeEchoEntryCount())
		}
	})

	// --- P1-1b: Internal halt (e.g. non-200 HTTP) seals and clears previously stored Echo ---
	t.Run("internal_halt_clears_and_seals_existing_arm_echo", func(t *testing.T) {
		var call atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if call.Add(1) == 1 {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				_, _ = io.WriteString(w, strings.Join([]string{
					sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"TURN1_ECHO_MUST_CLEAR"},"finish_reason":null}]}`),
					sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.py\"}"}}]},"finish_reason":null}]}`),
					sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
					sseEvent(`{"id":"r1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":32,"total_tokens":132,"completion_tokens_details":{"reasoning_tokens":16}}}`),
					sseEvent(`[DONE]`),
				}, ""))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream failure"}}`)
		}))
		defer srv.Close()

		dir := t.TempDir()
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "sol-p1-1-internal-halt", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-p1-1b", AllowedModel: deepseekPreflightModel, Stage: "stage1b",
			MaxRequests: 4, MaxRequestsPerTask: 4, PreforkMaxSteps: 1, MaxStepsPerBranch: 4,
			MaxTokens: 100_000, MaxTokensPerBranch: 50_000, MaxCostUSD: 1.0,
			WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		ps := httptest.NewServer(proxy)
		defer ps.Close()

		req1, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "turn 1"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		b1, _ := json.Marshal(req1)
		h1, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(b1))
		h1.Header.Set("Content-Type", "application/json")
		h1.Header.Set("X-Request-ID", "req-halt-1")
		h1.Header.Set("X-Exp-Tag", "exp002r/stage1b/silent_control/T1/s1")
		resp1, err := http.DefaultClient.Do(h1)
		if err != nil || resp1.StatusCode != http.StatusOK {
			t.Fatalf("turn 1 failed: err=%v status=%v", err, resp1)
		}
		_ = resp1.Body.Close()
		if proxy.activeEchoArmCount() != 1 {
			t.Fatalf("expected 1 stored arm Echo after turn 1 tool call, got %d", proxy.activeEchoArmCount())
		}

		req2, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "turn 1"},
			{Seq: 3, Role: "assistant", ToolCalls: []ToolCall{{ID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"a.py"}`)}}},
			{Seq: 4, Role: "tool", ToolCallID: "call_1", ToolName: "read_file", Content: "ok"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		b2, _ := json.Marshal(req2)
		h2, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(b2))
		h2.Header.Set("Content-Type", "application/json")
		h2.Header.Set("X-Request-ID", "req-halt-2")
		h2.Header.Set("X-Exp-Tag", "exp002r/stage1b/silent_control/T1/s2")
		resp2, err := http.DefaultClient.Do(h2)
		if err != nil {
			t.Fatalf("turn 2 transport err: %v", err)
		}
		_ = resp2.Body.Close()
		if !proxy.IsStopped() {
			t.Fatalf("expected proxy halted on HTTP 500")
		}
		if proxy.activeEchoArmCount() != 0 || proxy.activeEchoEntryCount() != 0 {
			t.Fatalf("internal halt MUST clear all Echo immediately, got arms=%d entries=%d",
				proxy.activeEchoArmCount(), proxy.activeEchoEntryCount())
		}
	})

	// --- Optional Echo alignment (Owner 2026-12-05): Req 1 without reasoning_content
	// completes Req 2 without fabricating reasoning_content, marks terminal as
	// PROTOCOL_PASS_NO_ECHO (never PROTOCOL_PASS), and fails closed if Req 2 fails
	// SSE/HTTP200/Usage/public-text checks. ---
	t.Run("preflight_no_echo_roundtrip_passes_as_protocol_pass_no_echo", func(t *testing.T) {
		var calls atomic.Int32
		var req2Body []byte
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			if n == 1 {
				_, _ = io.WriteString(w, strings.Join([]string{
					sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_no_echo","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
					sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
					sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":364,"completion_tokens":78,"total_tokens":442,"completion_tokens_details":{"reasoning_tokens":37}}}`),
					sseEvent(`[DONE]`),
				}, ""))
				return
			}
			req2Body = body
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"PREFLIGHT_OK"},"finish_reason":null}]}`),
				sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":420,"completion_tokens":18,"total_tokens":438,"completion_tokens_details":{"reasoning_tokens":8}}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		root := filepath.Join(t.TempDir(), "ds-pf-no-echo")
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		binSHA, err := preflightExecutableSHA256()
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		approval := deepseekPreflightApproval{
			Schema:                  deepseekPreflightApprovalSchema,
			AuthorizationID:         "ds-pf-no-echo-001",
			RiskAcceptance:          haikuRiskAcceptance,
			ExecutableSHA256:        binSHA,
			Endpoint:                srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:   deepseekPreflightModel,
			IssuedAt:                now.Add(-time.Minute),
			ExpiresAt:               now.Add(time.Hour),
			BudgetUSDCents:          20,
			ReserveUSDCents:         [2]int64{10, 10},
			ObservedInputStopTokens: [2]int64{4096, 16384},
		}
		rawA, _ := json.Marshal(approval)
		if err := os.WriteFile(filepath.Join(root, "approval.json"), rawA, 0o600); err != nil {
			t.Fatal(err)
		}
		pf := deepseekPreflight{
			root:   root,
			now:    func() time.Time { return now },
			key:    func() string { return testCred },
			roots:  &tls.Config{RootCAs: roots},
			record: writeExclusiveRecord,
		}
		dir, runErr := pf.run(context.Background())
		if runErr != nil {
			t.Fatalf("expected no-Echo SSE tool round-trip to succeed, got %v", runErr)
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 requests for no-Echo tool round-trip, got %d", calls.Load())
		}
		if bytes.Contains(req2Body, []byte(`"reasoning_content"`)) {
			t.Fatalf("req2 MUST NOT fabricate reasoning_content when req1 had no Echo: %s", string(req2Body))
		}
		if !bytes.Contains(req2Body, []byte(`"call_no_echo"`)) || !bytes.Contains(req2Body, []byte(`"role":"tool"`)) {
			t.Fatalf("req2 MUST carry public tool call and tool result: %s", string(req2Body))
		}
		tb, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
		if err != nil {
			t.Fatal(err)
		}
		var term struct {
			Verdict string `json:"verdict"`
		}
		if err := json.Unmarshal(tb, &term); err != nil || term.Verdict != deepseekPreflightVerdictPassNoEcho {
			t.Fatalf("expected verdict %q, got %q (%s)", deepseekPreflightVerdictPassNoEcho, term.Verdict, string(tb))
		}
		var r1, r2 deepseekPreflightReceipt
		if b, err := os.ReadFile(filepath.Join(dir, "1-result.json")); err != nil || json.Unmarshal(b, &r1) != nil {
			t.Fatalf("read 1-result.json: %v", err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "2-result.json")); err != nil || json.Unmarshal(b, &r2) != nil {
			t.Fatalf("read 2-result.json: %v", err)
		}
		if r1.EchoObserved || r1.EchoBytes != 0 || r2.EchoSentBytes != 0 || !r1.UsedSSE || !r2.UsedSSE {
			t.Fatalf("unexpected no-Echo receipts: r1=%+v r2=%+v", r1, r2)
		}
		if !(deepseekStage1{preflightRoot: root}).stage1bPreflightPassed(approval.AuthorizationID, approval.Endpoint, approval.ExpectedResponseModel, binSHA) {
			t.Fatalf("stage1bPreflightPassed MUST accept valid PROTOCOL_PASS_NO_ECHO round-trip")
		}
		// Anti-masquerade: PROTOCOL_PASS without Echo MUST still be rejected.
		if err := os.WriteFile(filepath.Join(dir, "terminal.json"), []byte(`{"verdict":"PROTOCOL_PASS"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if (deepseekStage1{preflightRoot: root}).stage1bPreflightPassed(approval.AuthorizationID, approval.Endpoint, approval.ExpectedResponseModel, binSHA) {
			t.Fatalf("stage1bPreflightPassed MUST reject PROTOCOL_PASS when Echo was absent")
		}
		// Restore PROTOCOL_PASS_NO_ECHO and verify gate rejects contradictory/incomplete receipts (Sol P1 & P2).
		if err := os.WriteFile(filepath.Join(dir, "terminal.json"), []byte(`{"verdict":"PROTOCOL_PASS_NO_ECHO"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		origR1, _ := os.ReadFile(filepath.Join(dir, "1-result.json"))
		origR2, _ := os.ReadFile(filepath.Join(dir, "2-result.json"))
		for _, mut := range []struct {
			name string
			slot string
			edit func(*deepseekPreflightReceipt)
		}{
			{"req2_observed_echo", "2", func(r *deepseekPreflightReceipt) { r.EchoObserved = true; r.EchoBytes = 12 }},
			{"req1_empty_usage", "1", func(r *deepseekPreflightReceipt) { r.Usage = &DeepSeekPreflightUsage{} }},
			{"req2_usage_fault", "2", func(r *deepseekPreflightReceipt) { r.UsageFaults = []string{"unknown_usage_key"} }},
			{"req1_wrong_tool_count", "1", func(r *deepseekPreflightReceipt) { r.ToolCallCount = 0 }},
			{"req2_wrong_tool_count", "2", func(r *deepseekPreflightReceipt) { r.ToolCallCount = 1 }},
			{"req1_contradictory_cache_split", "1", func(r *deepseekPreflightReceipt) {
				one := int64(1)
				r.Usage.Cached = &one
				r.Usage.CacheMiss = &one
				r.Usage.CacheCounterPresent = true
			}},
		} {
			_ = os.WriteFile(filepath.Join(dir, "1-result.json"), origR1, 0o600)
			_ = os.WriteFile(filepath.Join(dir, "2-result.json"), origR2, 0o600)
			target := filepath.Join(dir, mut.slot+"-result.json")
			var rec deepseekPreflightReceipt
			rawRec, _ := os.ReadFile(target)
			_ = json.Unmarshal(rawRec, &rec)
			mut.edit(&rec)
			badBytes, _ := json.Marshal(rec)
			_ = os.WriteFile(target, badBytes, 0o600)
			if (deepseekStage1{preflightRoot: root}).stage1bPreflightPassed(approval.AuthorizationID, approval.Endpoint, approval.ExpectedResponseModel, binSHA) {
				t.Fatalf("stage1bPreflightPassed MUST reject mutated no-Echo receipt %q", mut.name)
			}
		}
		_ = os.WriteFile(filepath.Join(dir, "1-result.json"), origR1, 0o600)
		_ = os.WriteFile(filepath.Join(dir, "2-result.json"), origR2, 0o600)
	})

	t.Run("preflight_no_echo_req2_non_sse_or_empty_text_fails_closed", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			wantErr  string
			req2Resp func(w http.ResponseWriter)
		}{
			{
				name:    "req2_unexpected_echo",
				wantErr: "UNEXPECTED_ECHO_ON_NO_ECHO_PATH",
				req2Resp: func(w http.ResponseWriter) {
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					_, _ = io.WriteString(w, strings.Join([]string{
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"unexpected req2 thought"},"finish_reason":null}]}`),
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"PREFLIGHT_OK"},"finish_reason":null}]}`),
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":420,"completion_tokens":18,"total_tokens":438}}`),
						sseEvent(`[DONE]`),
					}, ""))
				},
			},
			{
				name:    "req2_non_sse_json",
				wantErr: "SSE_REQUIRED_WITHOUT_ECHO",
				req2Resp: func(w http.ResponseWriter) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"PREFLIGHT_OK"}}],"usage":{"prompt_tokens":420,"completion_tokens":18,"total_tokens":438}}`)
				},
			},
			{
				name:    "req2_empty_public_text",
				wantErr: "CONTENT_PROTOCOL_INVALID",
				req2Resp: func(w http.ResponseWriter) {
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					_, _ = io.WriteString(w, strings.Join([]string{
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"   "},"finish_reason":null}]}`),
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
						sseEvent(`{"id":"pf2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":420,"completion_tokens":2,"total_tokens":422}}`),
						sseEvent(`[DONE]`),
					}, ""))
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls atomic.Int32
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) == 1 {
						w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
						_, _ = io.WriteString(w, strings.Join([]string{
							sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_no_echo_fail","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
							sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
							sseEvent(`{"id":"pf1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":364,"completion_tokens":78,"total_tokens":442,"completion_tokens_details":{"reasoning_tokens":37}}}`),
							sseEvent(`[DONE]`),
						}, ""))
						return
					}
					tc.req2Resp(w)
				}))
				defer srv.Close()

				roots := x509.NewCertPool()
				roots.AddCert(srv.Certificate())
				root := filepath.Join(t.TempDir(), "ds-pf-no-echo-"+tc.name)
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				binSHA, err := preflightExecutableSHA256()
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now().UTC()
				approval := deepseekPreflightApproval{
					Schema:                  deepseekPreflightApprovalSchema,
					AuthorizationID:         "ds-pf-no-echo-fail-" + tc.name,
					RiskAcceptance:          haikuRiskAcceptance,
					ExecutableSHA256:        binSHA,
					Endpoint:                srv.URL + deepseekPreflightRoute,
					ExpectedResponseModel:   deepseekPreflightModel,
					IssuedAt:                now.Add(-time.Minute),
					ExpiresAt:               now.Add(time.Hour),
					BudgetUSDCents:          20,
					ReserveUSDCents:         [2]int64{10, 10},
					ObservedInputStopTokens: [2]int64{4096, 16384},
				}
				rawA, _ := json.Marshal(approval)
				if err := os.WriteFile(filepath.Join(root, "approval.json"), rawA, 0o600); err != nil {
					t.Fatal(err)
				}
				pf := deepseekPreflight{
					root:   root,
					now:    func() time.Time { return now },
					key:    func() string { return testCred },
					roots:  &tls.Config{RootCAs: roots},
					record: writeExclusiveRecord,
				}
				dir, runErr := pf.run(context.Background())
				if runErr == nil || runErr.Error() != tc.wantErr {
					t.Fatalf("expected %q, got %v", tc.wantErr, runErr)
				}
				if (deepseekStage1{preflightRoot: root}).stage1bPreflightPassed(approval.AuthorizationID, approval.Endpoint, approval.ExpectedResponseModel, binSHA) {
					t.Fatalf("stage1bPreflightPassed MUST reject failed no-Echo req2 (%s)", dir)
				}
			})
		}
	})

	// --- P2: Disabled-only DeepSeek TLS fixture proxy preserves disabled-only contract ---
	t.Run("disabled_fixture_meter_preserves_disabled_only_contract", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"d1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"disabled fixture ok"},"finish_reason":null}]}`),
				sseEvent(`{"id":"d1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"d1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":12,"total_tokens":92}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		dir := t.TempDir()
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "sol-p2-disabled-fixture", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-p2", AllowedModel: deepseekPreflightModel, Stage: "stage1",
			MaxRequests: 4, MaxRequestsPerTask: 4, PreforkMaxSteps: 1, MaxStepsPerBranch: 4,
			MaxTokens: 100_000, MaxTokensPerBranch: 50_000, MaxCostUSD: 1.0,
			WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if proxy.armEcho != nil {
			t.Fatalf("disabled-only DeepSeek fixture proxy must not allocate armEcho")
		}
		ps := httptest.NewServer(proxy)
		defer ps.Close()

		// Enabled/high MUST be rejected by the disabled-only fixture proxy.
		enabledReq, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "should be rejected"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		bEnabled, _ := json.Marshal(enabledReq)
		h1, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(bEnabled))
		h1.Header.Set("Content-Type", "application/json")
		h1.Header.Set("X-Request-ID", "req-p2-enabled")
		h1.Header.Set("X-Exp-Tag", "exp002r/stage1/silent_control/T1/s1")
		resp1, err := http.DefaultClient.Do(h1)
		if err != nil || resp1.StatusCode != http.StatusBadRequest {
			t.Fatalf("disabled-only fixture MUST reject thinking=enabled/high with 400, got err=%v resp=%v", err, resp1)
		}
		_ = resp1.Body.Close()

		// Disabled-thinking request MUST still be accepted by the disabled-only fixture proxy.
		disabledReq, err := BuildOpenAIChatRequest(stage1DeepSeekDisabledModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "should be accepted"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		bDisabled, _ := json.Marshal(disabledReq)
		h2, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(bDisabled))
		h2.Header.Set("Content-Type", "application/json")
		h2.Header.Set("X-Request-ID", "req-p2-disabled")
		h2.Header.Set("X-Exp-Tag", "exp002r/stage1/silent_control/T1/s2")
		resp2, err := http.DefaultClient.Do(h2)
		if err != nil || resp2.StatusCode != http.StatusOK {
			t.Fatalf("disabled-only fixture MUST accept thinking=disabled with 200, got err=%v resp=%v", err, resp2)
		}
		_ = resp2.Body.Close()
	})
}

func TestStage1BDeepSeekPathBCompatibilityAndDiagnostics(t *testing.T) {
	const testCred = "sk-deepseek-pathb-test-secret-0123456789"

	t.Run("preflight_e2e_pathb_sub2api_usage_and_echo_roundtrip", func(t *testing.T) {
		var calls atomic.Int32
		var req2EchoMatched atomic.Bool
		const req1Thought = "PATHB_SECRET_THOUGHT_STEP_1"
		const req2Thought = "PATHB_SECRET_THOUGHT_STEP_2"
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			raw, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("X-Request-Id", fmt.Sprintf("sub2-req-%d", n))
			w.Header().Set("X-Client-Request-Id", fmt.Sprintf("client-req-%d", n))
			if n == 1 {
				_, _ = io.WriteString(w, strings.Join([]string{
					sseEvent(fmt.Sprintf(`{"id":"pb1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, req1Thought)),
					sseEvent(`{"id":"pb1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_pb1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
					sseEvent(`{"id":"pb1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
					sseEvent(`{"id":"pb1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":355,"completion_tokens":41,"total_tokens":1096,"cost":0.00042}}`),
					sseEvent(`[DONE]`),
				}, ""))
				return
			}
			var wire struct {
				Messages []struct {
					Role             string `json:"role"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"messages"`
			}
			if json.Unmarshal(raw, &wire) == nil && len(wire.Messages) == 4 && wire.Messages[2].Role == "assistant" && wire.Messages[2].ReasoningContent == req1Thought {
				req2EchoMatched.Store(true)
			}
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"pb2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, req2Thought)),
				sseEvent(`{"id":"pb2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"PREFLIGHT_OK"},"finish_reason":null}]}`),
				sseEvent(`{"id":"pb2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"pb2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":450,"completion_tokens":30,"total_tokens":680,"cost":0.00031}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		binSHA, err := preflightExecutableSHA256()
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(t.TempDir(), "ds-pf-pathb")
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		approval := deepseekPreflightApproval{
			Schema:                  deepseekPreflightApprovalSchema,
			AuthorizationID:         "ds-pf-pathb-ok-001",
			RiskAcceptance:          haikuRiskAcceptance,
			ExecutableSHA256:        binSHA,
			Endpoint:                srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:   deepseekPreflightModel,
			IssuedAt:                now.Add(-time.Minute),
			ExpiresAt:               now.Add(time.Hour),
			BudgetUSDCents:          20,
			ReserveUSDCents:         [2]int64{10, 10},
			ObservedInputStopTokens: [2]int64{4096, 16384},
		}
		rawA, _ := json.Marshal(approval)
		if err := os.WriteFile(filepath.Join(root, "approval.json"), rawA, 0o600); err != nil {
			t.Fatal(err)
		}
		pf := deepseekPreflight{
			root:   root,
			now:    func() time.Time { return now },
			key:    func() string { return testCred },
			roots:  &tls.Config{RootCAs: roots},
			record: writeExclusiveRecord,
		}
		claimDir, runErr := pf.run(context.Background())
		if runErr != nil {
			t.Fatalf("expected Path B preflight pass, got %v", runErr)
		}
		if calls.Load() != 2 || !req2EchoMatched.Load() {
			t.Fatalf("expected 2 calls with req2 Echo replay match, calls=%d matched=%v", calls.Load(), req2EchoMatched.Load())
		}
		var r1, r2 deepseekPreflightReceipt
		b1, _ := os.ReadFile(filepath.Join(claimDir, "1-result.json"))
		b2, _ := os.ReadFile(filepath.Join(claimDir, "2-result.json"))
		if json.Unmarshal(b1, &r1) != nil || json.Unmarshal(b2, &r2) != nil {
			t.Fatalf("failed to decode preflight receipts")
		}
		if r1.Check != "OK" || r2.Check != "OK" || !r1.EchoObserved || r1.EchoBytes != len(req1Thought) || r2.EchoSentBytes != len(req1Thought) || r1.ToolCallCount != 1 {
			t.Fatalf("unexpected preflight Echo/tool receipt fields: r1=%+v r2=%+v", r1, r2)
		}
		if r1.RouteIdentityStatus != RouteIdentityUnverified || r2.RouteIdentityStatus != RouteIdentityUnverified {
			t.Fatalf("expected ROUTE_IDENTITY_UNVERIFIED on preflight receipts: r1=%q r2=%q", r1.RouteIdentityStatus, r2.RouteIdentityStatus)
		}
		if r1.ActualCostStatus != "UNKNOWN_PENDING_RECONCILIATION" || r1.Usage == nil || r1.Usage.UnattributedExtra != 700 || r1.Usage.WireTotal == nil || *r1.Usage.WireTotal != 1096 || r1.Usage.ComputedTotal != 396 || r1.Usage.Reasoning != nil || r1.Usage.ReasoningCounterPresent {
			t.Fatalf("unexpected Path B usage receipt: %+v", r1.Usage)
		}
		if !(deepseekStage1{preflightRoot: root}).stage1bPreflightPassed(approval.AuthorizationID, approval.Endpoint, approval.ExpectedResponseModel, binSHA) {
			t.Fatalf("stage1bPreflightPassed must accept passed Path B thinking preflight")
		}
		// Zero hidden reasoning text on disk.
		_ = filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
			if werr != nil || info.IsDir() {
				return nil
			}
			data, _ := os.ReadFile(p)
			if bytes.Contains(data, []byte(req1Thought)) || bytes.Contains(data, []byte(req2Thought)) || bytes.Contains(data, []byte(testCred)) {
				t.Fatalf("secret or hidden reasoning leaked into %s", p)
			}
			return nil
		})
	})

	t.Run("preflight_usage_error_preserves_safe_diagnostics_and_zero_echo_leak", func(t *testing.T) {
		var calls atomic.Int32
		const errThought = "PATHB_SECRET_THOUGHT_ON_USAGE_ERROR"
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("X-Request-Id", "diag-req-id-001")
			w.Header().Set("X-Client-Request-Id", "diag-client-id-001")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"pbe","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, errThought)),
				sseEvent(`{"id":"pbe","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_err1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pbe","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(`{"id":"pbe","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":355,"completion_tokens":41,"total_tokens":999,"unexpected_key":123}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		binSHA, err := preflightExecutableSHA256()
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(t.TempDir(), "ds-pf-diag")
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		approval := deepseekPreflightApproval{
			Schema:                  deepseekPreflightApprovalSchema,
			AuthorizationID:         "ds-pf-pathb-diag-001",
			RiskAcceptance:          haikuRiskAcceptance,
			ExecutableSHA256:        binSHA,
			Endpoint:                srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:   deepseekPreflightModel,
			IssuedAt:                now.Add(-time.Minute),
			ExpiresAt:               now.Add(time.Hour),
			BudgetUSDCents:          20,
			ReserveUSDCents:         [2]int64{10, 10},
			ObservedInputStopTokens: [2]int64{4096, 16384},
		}
		rawA, _ := json.Marshal(approval)
		if err := os.WriteFile(filepath.Join(root, "approval.json"), rawA, 0o600); err != nil {
			t.Fatal(err)
		}
		pf := deepseekPreflight{
			root:   root,
			now:    func() time.Time { return now },
			key:    func() string { return testCred },
			roots:  &tls.Config{RootCAs: roots},
			record: writeExclusiveRecord,
		}
		claimDir, runErr := pf.run(context.Background())
		if runErr == nil || runErr.Error() != "USAGE_MISSING_OR_INVALID" {
			t.Fatalf("expected USAGE_MISSING_OR_INVALID, got %v", runErr)
		}
		if calls.Load() != 1 {
			t.Fatalf("must halt after req1 without retrying; calls=%d", calls.Load())
		}
		var r1 deepseekPreflightReceipt
		b1, _ := os.ReadFile(filepath.Join(claimDir, "1-result.json"))
		if json.Unmarshal(b1, &r1) != nil {
			t.Fatalf("decode 1-result.json failed")
		}
		if !r1.EchoObserved || r1.EchoBytes != len(errThought) || r1.ToolCallCount != 1 || r1.ResponseMedia != "text/event-stream" ||
			r1.RouteIdentityStatus != RouteIdentityUnverified || r1.ResponseMetadata["x-request-id"] != "diag-req-id-001" ||
			r1.ResponseMetadata["x-client-request-id"] != "diag-client-id-001" ||
			r1.Usage == nil || r1.Usage.WireTotal == nil || *r1.Usage.WireTotal != 999 {
			t.Fatalf("safe diagnostics missing on usage error receipt: %+v usage=%+v", r1, r1.Usage)
		}
		_ = filepath.Walk(root, func(p string, info os.FileInfo, werr error) error {
			if werr != nil || info.IsDir() {
				return nil
			}
			data, _ := os.ReadFile(p)
			if bytes.Contains(data, []byte(errThought)) || bytes.Contains(data, []byte(testCred)) {
				t.Fatalf("secret or hidden reasoning leaked into %s on usage error", p)
			}
			return nil
		})
	})

	t.Run("preflight_rejects_unbounded_unattributed_extra_tokens", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"pbo","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"overrun thought"},"finish_reason":null}]}`),
				sseEvent(`{"id":"pbo","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_over1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pbo","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(fmt.Sprintf(`{"id":"pbo","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":355,"completion_tokens":41,"total_tokens":%d,"cost":0.01}}`, 355+41+deepseekExtraReserveMax+1)),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		binSHA, _ := preflightExecutableSHA256()
		root := filepath.Join(t.TempDir(), "ds-pf-overrun")
		_ = os.Mkdir(root, 0o700)
		now := time.Now().UTC()
		approval := deepseekPreflightApproval{
			Schema:                  deepseekPreflightApprovalSchema,
			AuthorizationID:         "ds-pf-pathb-over-001",
			RiskAcceptance:          haikuRiskAcceptance,
			ExecutableSHA256:        binSHA,
			Endpoint:                srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:   deepseekPreflightModel,
			IssuedAt:                now.Add(-time.Minute),
			ExpiresAt:               now.Add(time.Hour),
			BudgetUSDCents:          20,
			ReserveUSDCents:         [2]int64{10, 10},
			ObservedInputStopTokens: [2]int64{4096, 16384},
		}
		rawA, _ := json.Marshal(approval)
		_ = os.WriteFile(filepath.Join(root, "approval.json"), rawA, 0o600)
		pf := deepseekPreflight{
			root:   root,
			now:    func() time.Time { return now },
			key:    func() string { return testCred },
			roots:  &tls.Config{RootCAs: roots},
			record: writeExclusiveRecord,
		}
		_, runErr := pf.run(context.Background())
		if runErr == nil || runErr.Error() != "OBSERVED_EXTRA_TOKENS_EXCEEDED_RESERVATION" {
			t.Fatalf("expected OBSERVED_EXTRA_TOKENS_EXCEEDED_RESERVATION, got %v", runErr)
		}
		if calls.Load() != 1 {
			t.Fatalf("must stop after req1 overrun, calls=%d", calls.Load())
		}
	})

	t.Run("proxy_conservative_billing_overrun_halt_and_canary_report_guards", func(t *testing.T) {
		var seq atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := seq.Add(1)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			total := int64(200 + 50 + 300) // extra = 300 <= deepseekExtraReserveMax
			if n == 2 {
				total = int64(200 + 50 + deepseekExtraReserveMax + 1) // extra exceeds Bounds.Extra
			}
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"px1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"proxy pathb thought"},"finish_reason":null}]}`),
				sseEvent(`{"id":"px1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`),
				sseEvent(`{"id":"px1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(fmt.Sprintf(`{"id":"px1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":200,"completion_tokens":50,"total_tokens":%d,"cost":0.0005}}`, total)),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		dir := t.TempDir()
		ledgerPath := filepath.Join(dir, "ledger.json")
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "pathb-proxy-billing", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-pb-1", AllowedModel: deepseekPreflightModel, Stage: "stage1b",
			MaxRequests: 4, MaxRequestsPerTask: 4, PreforkMaxSteps: 1, MaxStepsPerBranch: 4,
			MaxTokens: 200_000, MaxTokensPerBranch: 100_000, MaxCostUSD: 1.0,
			WorstCaseInputUSDPer1M: 0.56, WorstCaseOutputUSDPer1M: 0.84,
			ThinkingReserveTokens: deepseekExtraReserveMax,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, ledgerPath, cfg)
		if err != nil {
			t.Fatal(err)
		}
		ps := httptest.NewServer(proxy)
		defer ps.Close()

		reqPayload, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "check conservative billing"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}
		rawReq, _ := json.Marshal(reqPayload)

		// Request 1: extra=300 settles conservatively at output rate (840_000 picos/tok).
		h1, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(rawReq))
		h1.Header.Set("Content-Type", "application/json")
		h1.Header.Set("X-Request-ID", "req-pb-1")
		h1.Header.Set("X-Exp-Tag", "exp002r/stage1b/silent_control/T1/s1")
		resp1, err := http.DefaultClient.Do(h1)
		if err != nil || resp1.StatusCode != http.StatusOK {
			t.Fatalf("req1 failed: err=%v resp=%v", err, resp1)
		}
		body1, _ := io.ReadAll(resp1.Body)
		_ = resp1.Body.Close()

		parsed1, err := ParseOpenAIChatResponse("application/json", body1, deepseekPreflightModel, StandardOpenAITools(nil))
		if err != nil || parsed1.Usage.ExtraTokens != 300 || parsed1.Usage.TotalTokens != 550 {
			t.Fatalf("projected usage must carry extra_tokens=300 total=550: parsed=%+v err=%v", parsed1.Usage, err)
		}
		snap1 := proxy.StateSnapshot()
		wantCostPicos := int64(200)*560_000 + int64(50+300)*840_000
		if snap1.TotalExtraTokens != 300 || snap1.TotalTokens != 550 || snap1.SettledEstCostPicos != wantCostPicos {
			t.Fatalf("unexpected conservative ledger settlement: extra=%d total=%d cost=%d wantCost=%d",
				snap1.TotalExtraTokens, snap1.TotalTokens, snap1.SettledEstCostPicos, wantCostPicos)
		}
		stDisk, err := readProxyState(ledgerPath)
		if err != nil {
			t.Fatal(err)
		}
		replay := newProxyState(cfg, stDisk.Meter, stDisk.UpstreamID, stDisk.MaxCostPicos)
		replay.AuthorizationRefSHA256 = stDisk.AuthorizationRefSHA256
		if !validLedger(stDisk, replay) {
			t.Fatalf("persisted Path B ledger failed validLedger replay")
		}

		// Request 2: extra > Bounds.Extra MUST halt proxy fail-closed as ledgerOverrun.
		h2, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, ps.URL+deepseekPreflightRoute, bytes.NewReader(rawReq))
		h2.Header.Set("Content-Type", "application/json")
		h2.Header.Set("X-Request-ID", "req-pb-2")
		h2.Header.Set("X-Exp-Tag", "exp002r/stage1b/silent_control/T1/s2")
		resp2, err := http.DefaultClient.Do(h2)
		if err != nil || resp2.StatusCode != http.StatusBadGateway {
			t.Fatalf("expected 502 overrun halt on extra > Bounds.Extra, got err=%v resp=%v", err, resp2)
		}
		_ = resp2.Body.Close()
		snap2 := proxy.StateSnapshot()
		if !snap2.Halted || snap2.HaltReason != "UPSTREAM_REPORTED_USAGE_EXCEEDS_RESERVATION" || proxy.activeEchoEntryCount() != 0 {
			t.Fatalf("expected proxy overrun halt with zero Echo: halted=%v reason=%q echoEntries=%d",
				snap2.Halted, snap2.HaltReason, proxy.activeEchoEntryCount())
		}
	})

	t.Run("stage1b_canary_pathb_report_disables_exact_token_savings_claim", func(t *testing.T) {
		canaryRoot := filepath.Join(filepath.Dir(locateStage1CorpusRoot(t)), "stage1b-canary-corpus")
		var callSeq atomic.Int32
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := callSeq.Add(1)
			raw, _ := io.ReadAll(r.Body)
			var wire struct {
				Messages []struct {
					Role string `json:"role"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(raw, &wire)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			usage := `{"prompt_tokens":420,"completion_tokens":48,"total_tokens":968,"cost":0.00051}`
			// Turn 1 of each arm edits src/quota_window.py; Turn 2 finishes.
			assistants := 0
			for _, m := range wire.Messages {
				if m.Role == "assistant" {
					assistants++
				}
			}
			if assistants == 0 {
				editArgs, _ := json.Marshal(map[string]string{
					"path":    "src/quota_window.py",
					"old_str": "cutoff <= ts <= now",
					"new_str": "cutoff < ts <= now",
				})
				delta, _ := json.Marshal(map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"index": 0,
						"id":    fmt.Sprintf("call_pb_c_%d", n),
						"type":  "function",
						"function": map[string]string{
							"name":      "edit_file",
							"arguments": string(editArgs),
						},
					}},
				})
				_, _ = io.WriteString(w, strings.Join([]string{
					sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"canary thought %d"},"finish_reason":null}]}`, n, n)),
					sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":%s,"finish_reason":null}]}`, n, string(delta))),
					sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, n)),
					sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":%s}`, n, usage)),
					sseEvent(`[DONE]`),
				}, ""))
				return
			}
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"canary final thought %d"},"finish_reason":null}]}`, n, n)),
				sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Fixed cutoff boundary."},"finish_reason":null}]}`, n)),
				sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, n)),
				sseEvent(fmt.Sprintf(`{"id":"c-%d","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":%s}`, n, usage)),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		binSHA, _ := preflightExecutableSHA256()
		now := time.Now().UTC()

		// Seed a passed SSE+Echo preflight journal.
		pfRoot := filepath.Join(t.TempDir(), "pf")
		pfAuthID := "ds-pf-pb-canary-001"
		pfDir := filepath.Join(pfRoot, sha256Hex([]byte(pfAuthID)))
		_ = os.MkdirAll(pfDir, 0o700)
		pfClaim, _ := json.Marshal(struct {
			Approval deepseekPreflightApproval `json:"approval"`
		}{Approval: deepseekPreflightApproval{
			AuthorizationID:       pfAuthID,
			ExecutableSHA256:      binSHA,
			Endpoint:              srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel: deepseekPreflightModel,
		}})
		_ = os.WriteFile(filepath.Join(pfDir, "claim.json"), pfClaim, 0o600)
		_ = os.WriteFile(filepath.Join(pfDir, "terminal.json"), []byte(`{"verdict":"PROTOCOL_PASS"}`), 0o600)
		r1b, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true, EchoObserved: true, EchoBytes: 24})
		r2b, _ := json.Marshal(deepseekPreflightReceipt{Check: "OK", UsedSSE: true, EchoSentBytes: 24})
		_ = os.WriteFile(filepath.Join(pfDir, "1-result.json"), r1b, 0o600)
		_ = os.WriteFile(filepath.Join(pfDir, "2-result.json"), r2b, 0o600)

		canaryStateRoot := filepath.Join(t.TempDir(), "canary")
		_ = os.Mkdir(canaryStateRoot, 0o700)
		manifest, err := os.ReadFile(filepath.Join(canaryRoot, "MANIFEST.sha256"))
		if err != nil {
			t.Fatal(err)
		}
		approval := deepseekStage1BCanaryApproval{
			Schema:                   deepseekStage1BCanaryApprovalSchema,
			AuthorizationID:          "ds-canary-pb-001",
			RiskAcceptance:           haikuRiskAcceptance,
			ExecutableSHA256:         binSHA,
			Endpoint:                 srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:    deepseekPreflightModel,
			CanaryManifestSHA256:     sha256Hex(manifest),
			PreflightAuthorizationID: pfAuthID,
			IssuedAt:                 now.Add(-time.Minute),
			ExpiresAt:                now.Add(time.Hour),
			MaxTokens:                250_000,
			MaxTokensPerBranch:       80_000,
			MaxCostUSD:               1.00,
			WorstCaseInputUSDPer1M:   0.56,
			WorstCaseOutputUSDPer1M:  0.84,
		}
		rawA, _ := json.Marshal(approval)
		_ = os.WriteFile(filepath.Join(canaryStateRoot, "approval.json"), rawA, 0o600)

		runner := deepseekStage1BCanary{
			root:          canaryStateRoot,
			preflightRoot: pfRoot,
			now:           func() time.Time { return now },
			key:           func() string { return testCred },
			roots:         roots,
			record:        writeExclusiveRecord,
		}
		claimDir, runErr := runner.run(context.Background(), canaryRoot)
		if runErr != nil {
			t.Fatalf("canary run failed under Path B usage: %v", runErr)
		}
		var rep DeepSeekStage1BCanaryReport
		rb, err := os.ReadFile(filepath.Join(claimDir, "report.json"))
		if err != nil || json.Unmarshal(rb, &rep) != nil {
			t.Fatalf("read/decode canary report failed: %v", err)
		}
		if rep.CanaryVerdict != CanaryVerdictFullChainPass || rep.StatisticalClaimAllowed || rep.RouteIdentityStatus != RouteIdentityUnverified {
			t.Fatalf("unexpected canary report header: verdict=%s stat=%v route=%s", rep.CanaryVerdict, rep.StatisticalClaimAllowed, rep.RouteIdentityStatus)
		}
		rr := rep.RunReport
		if rr.ExactTokenSavingsClaimAllowed == nil || *rr.ExactTokenSavingsClaimAllowed {
			t.Fatalf("ExactTokenSavingsClaimAllowed MUST be false when unattributed_extra_tokens > 0, got %v", rr.ExactTokenSavingsClaimAllowed)
		}
		if rr.ProxyTotalUnattributedExtraTok != int64(rr.ProxyTotalRequests)*500 || rr.UnattributedExtraRequests != rr.ProxyTotalRequests || rr.ReasoningCounterObservedRequests != 0 {
			t.Fatalf("unexpected Path B report extra/reasoning aggregates: extra=%d extraReqs=%d totalReqs=%d reasonReqs=%d",
				rr.ProxyTotalUnattributedExtraTok, rr.UnattributedExtraRequests, rr.ProxyTotalRequests, rr.ReasoningCounterObservedRequests)
		}
		if rr.UsageAnomalyCounts["aux_cost_field_present"] != rr.ProxyTotalRequests || rr.UsageAnomalyCounts["wire_total_exceeds_sum"] != rr.ProxyTotalRequests {
			t.Fatalf("unexpected UsageAnomalyCounts: %+v", rr.UsageAnomalyCounts)
		}
		if rr.RouteIdentityStatus != RouteIdentityUnverified || rr.ExploratoryScopeNote == "" || rr.ActualCostStatus != ActualCostUnknown {
			t.Fatalf("unexpected route/scope/cost status: route=%q scope=%q cost=%q", rr.RouteIdentityStatus, rr.ExploratoryScopeNote, rr.ActualCostStatus)
		}
	})

	t.Run("conflicting_sse_usage_cannot_erase_overrun_and_returns_nil_usage", func(t *testing.T) {
		u, _ := url.Parse("https://local-sol-repro.invalid" + deepseekPreflightRoute)
		req, err := BuildOpenAIChatRequest(Stage1DeepSeekModelConfig(), []ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "sol sse usage conflict check"},
		}, StandardToolNames())
		if err != nil {
			t.Fatal(err)
		}

		// Case 1: earlier extra-token overrun (16490) followed by smaller total (105).
		conflictSSE := strings.Join([]string{
			sseEvent(`{"id":"sc1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`),
			sseEvent(`{"id":"sc1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"sc1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":16490}}`),
			sseEvent(`{"id":"sc1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
			sseEvent(`[DONE]`),
		}, "")
		res1, err1 := executeDeepSeekViaCoreProvider(
			context.Background(), u,
			staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream; charset=utf-8", body: []byte(conflictSSE)},
			testCred, deepseekPreflightModel, deepseekPreflightModel, "req-conflict-1", "exp002r/test",
			req, nil, StandardToolNames(), 0, 10*time.Second,
		)
		if !errors.Is(err1, errMeterUsage) {
			t.Fatalf("expected errMeterUsage on conflicting SSE usage events, got %v", err1)
		}
		if res1.Usage != nil {
			t.Fatalf("trusted ProviderUsage MUST be nil on conflicting SSE usage, got %+v", res1.Usage)
		}
		if !strings.Contains(strings.Join(res1.UsageFaults, ","), "conflicting_sse_usage_events") {
			t.Fatalf("expected conflicting_sse_usage_events fault, got %v", res1.UsageFaults)
		}
		if res1.ObservedUsage == nil || res1.ObservedUsage.WireTotal == nil || *res1.ObservedUsage.WireTotal != 16490 {
			t.Fatalf("expected offending diagnostic observation wire_total=16490 preserved, got %+v", res1.ObservedUsage)
		}

		// Case 2: earlier invalid usage followed by clean final usage must still return nil ProviderUsage.
		earlierInvalidSSE := strings.Join([]string{
			sseEvent(`{"id":"sc2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`),
			sseEvent(`{"id":"sc2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"sc2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":120,"bad_key":1}}`),
			sseEvent(`{"id":"sc2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
			sseEvent(`[DONE]`),
		}, "")
		res2, err2 := executeDeepSeekViaCoreProvider(
			context.Background(), u,
			staticResponseRoundTripper{status: http.StatusOK, contentType: "text/event-stream; charset=utf-8", body: []byte(earlierInvalidSSE)},
			testCred, deepseekPreflightModel, deepseekPreflightModel, "req-conflict-2", "exp002r/test",
			req, nil, StandardToolNames(), 0, 10*time.Second,
		)
		if !errors.Is(err2, errMeterUsage) {
			t.Fatalf("expected errMeterUsage on earlier invalid SSE usage, got %v", err2)
		}
		if res2.Usage != nil {
			t.Fatalf("trusted ProviderUsage MUST be nil when earlier SSE usage was invalid, got %+v", res2.Usage)
		}
		joinedFaults := strings.Join(res2.UsageFaults, ",")
		if !strings.Contains(joinedFaults, "earlier_sse_usage_invalid") || !strings.Contains(joinedFaults, "unknown_usage_key") {
			t.Fatalf("expected earlier_sse_usage_invalid + unknown_usage_key faults, got %v", res2.UsageFaults)
		}
		if res2.ObservedUsage == nil || res2.ObservedUsage.WireTotal == nil || *res2.ObservedUsage.WireTotal != 120 {
			t.Fatalf("expected offending diagnostic observation wire_total=120 preserved, got %+v", res2.ObservedUsage)
		}
	})

	t.Run("preflight_refuses_insufficient_reserve_before_dispatch", func(t *testing.T) {
		var calls atomic.Int32
		bigEcho := strings.Repeat("E", 16000)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(fmt.Sprintf(`{"id":"pr1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q},"finish_reason":null}]}`, bigEcho)),
				sseEvent(`{"id":"pr1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_pr1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pr1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(`{"id":"pr1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":355,"completion_tokens":41,"total_tokens":500,"cost":0.0002}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AddCert(srv.Certificate())
		binSHA, _ := preflightExecutableSHA256()
		now := time.Now().UTC()

		// Subcase A: 1 cent per slot cannot cover even output(1024)+extra(16384) (~1.46 cents). Refused at loadApproval with 0 network calls.
		rootA := filepath.Join(t.TempDir(), "pf-1cent")
		_ = os.Mkdir(rootA, 0o700)
		appA := deepseekPreflightApproval{
			Schema:                  deepseekPreflightApprovalSchema,
			AuthorizationID:         "ds-pf-1cent-001",
			RiskAcceptance:          haikuRiskAcceptance,
			ExecutableSHA256:        binSHA,
			Endpoint:                srv.URL + deepseekPreflightRoute,
			ExpectedResponseModel:   deepseekPreflightModel,
			IssuedAt:                now.Add(-time.Minute),
			ExpiresAt:               now.Add(time.Hour),
			BudgetUSDCents:          2,
			ReserveUSDCents:         [2]int64{1, 1},
			ObservedInputStopTokens: [2]int64{4096, 4096},
		}
		rawA, _ := json.Marshal(appA)
		_ = os.WriteFile(filepath.Join(rootA, "approval.json"), rawA, 0o600)
		pfA := deepseekPreflight{root: rootA, now: func() time.Time { return now }, key: func() string { return testCred }, roots: &tls.Config{RootCAs: roots}, record: writeExclusiveRecord}
		if _, err := pfA.run(context.Background()); err == nil || err.Error() != "PREFLIGHT_APPROVAL_MISMATCH" {
			t.Fatalf("expected PREFLIGHT_APPROVAL_MISMATCH for 1-cent reserve, got %v", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("1-cent reserve MUST dispatch 0 requests, got %d", calls.Load())
		}

		// Subcase B: 2 cents per slot passes static check (4096 input + 1024 out + 16384 extra = 1.69 cents),
		// but slot 1 carries 16000-byte Echo (~17132 input bound -> ~2.42 cents > 2 cents), so slot 1 is refused BEFORE dispatch.
		rootB := filepath.Join(t.TempDir(), "pf-2cent-echo")
		_ = os.Mkdir(rootB, 0o700)
		appB := appA
		appB.AuthorizationID = "ds-pf-2cent-echo-001"
		appB.BudgetUSDCents = 4
		appB.ReserveUSDCents = [2]int64{2, 2}
		rawB, _ := json.Marshal(appB)
		_ = os.WriteFile(filepath.Join(rootB, "approval.json"), rawB, 0o600)
		pfB := deepseekPreflight{root: rootB, now: func() time.Time { return now }, key: func() string { return testCred }, roots: &tls.Config{RootCAs: roots}, record: writeExclusiveRecord}
		if _, err := pfB.run(context.Background()); err == nil || err.Error() != "PREFLIGHT_RESERVE_INSUFFICIENT" {
			t.Fatalf("expected PREFLIGHT_RESERVE_INSUFFICIENT before slot 1 dispatch with large Echo, got %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("slot 1 with insufficient Echo-inclusive reserve MUST NOT dispatch; calls=%d", calls.Load())
		}
	})

	t.Run("overrun_extra_on_first_request_disables_exact_token_savings_claim", func(t *testing.T) {
		canaryRoot := filepath.Join(filepath.Dir(locateStage1CorpusRoot(t)), "stage1b-canary-corpus")
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			overTotal := int64(300 + 40 + deepseekExtraReserveMax + 5)
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"ov1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"overrun thought"},"finish_reason":null}]}`),
				sseEvent(`{"id":"ov1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":null}]}`),
				sseEvent(`{"id":"ov1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(fmt.Sprintf(`{"id":"ov1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":300,"completion_tokens":40,"total_tokens":%d,"cost":0.02}}`, overTotal)),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		idx, specs, err := LoadDeepSeekStage1BCanaryCorpus(canaryRoot)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		b := DefaultDeepSeekStage1BCanaryBudgetSpec()
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "pathb-overrun-claim-check", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-overrun-claim", AllowedModel: deepseekPreflightModel, Stage: b.Stage,
			MaxRequests: b.MaxRequests, MaxRequestsPerTask: b.MaxRequestsPerTask,
			PreforkMaxRequests: b.PreforkMaxRequests, BranchMaxRequests: b.BranchMaxRequests,
			PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
			MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch, MaxCostUSD: b.MaxCostUSD,
			WorstCaseInputUSDPer1M: b.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
			ThinkingReserveTokens: deepseekExtraReserveMax,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		rep, _ := runPairedForkTasks(context.Background(), ExecutorConfig{
			CorpusRoot:   canaryRoot,
			Proxy:        proxy,
			WorkRootDir:  filepath.Join(dir, "work"),
			Budget:       b,
			RandomSeed:   deepseekStage1BCanarySeed,
			ForkProtocol: ForkProtocolStage1BBaselineT0,
		}, idx, specs, 11)
		if !rep.ProxyHalted || rep.ProxyTotalUnattributedExtraTok != 0 || rep.UnattributedExtraRequests != 0 {
			t.Fatalf("expected halted overrun with 0 settled extra totals, got halted=%v settledExtra=%d extraReqs=%d",
				rep.ProxyHalted, rep.ProxyTotalUnattributedExtraTok, rep.UnattributedExtraRequests)
		}
		if rep.ExactTokenSavingsClaimAllowed == nil || *rep.ExactTokenSavingsClaimAllowed {
			t.Fatalf("ExactTokenSavingsClaimAllowed MUST be false after an extra-token overrun, got %v", rep.ExactTokenSavingsClaimAllowed)
		}
	})

	t.Run("conflicting_sse_overrun_through_canary_proxy_disables_exact_token_savings_claim", func(t *testing.T) {
		canaryRoot := filepath.Join(filepath.Dir(locateStage1CorpusRoot(t)), "stage1b-canary-corpus")
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"cs1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"conflict overrun thought"},"finish_reason":null}]}`),
				sseEvent(`{"id":"cs1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":null}]}`),
				sseEvent(`{"id":"cs1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`),
				sseEvent(`{"id":"cs1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":16490}}`),
				sseEvent(`{"id":"cs1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
				sseEvent(`[DONE]`),
			}, ""))
		}))
		defer srv.Close()

		idx, specs, err := LoadDeepSeekStage1BCanaryCorpus(canaryRoot)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		b := DefaultDeepSeekStage1BCanaryBudgetSpec()
		cfg := ProxyConfig{
			Open: OpenCreate, RunID: "pathb-conflict-uncertain-claim-check", RegistryDir: filepath.Join(dir, "reg"),
			AuthorizationRef: "auth-conflict-uncertain-claim", AllowedModel: deepseekPreflightModel, Stage: b.Stage,
			MaxRequests: b.MaxRequests, MaxRequestsPerTask: b.MaxRequestsPerTask,
			PreforkMaxRequests: b.PreforkMaxRequests, BranchMaxRequests: b.BranchMaxRequests,
			PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
			MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch, MaxCostUSD: b.MaxCostUSD,
			WorstCaseInputUSDPer1M: b.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: b.WorstCaseOutputUSDPer1M,
			ThinkingReserveTokens: deepseekExtraReserveMax,
			MaxConcurrency: 1, RequestTimeout: 10 * time.Second,
		}
		proxy, err := newStage1DeepSeekThinkingFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, filepath.Join(dir, "ledger.json"), cfg)
		if err != nil {
			t.Fatal(err)
		}
		rep, _ := runPairedForkTasks(context.Background(), ExecutorConfig{
			CorpusRoot:   canaryRoot,
			Proxy:        proxy,
			WorkRootDir:  filepath.Join(dir, "work"),
			Budget:       b,
			RandomSeed:   deepseekStage1BCanarySeed,
			ForkProtocol: ForkProtocolStage1BBaselineT0,
		}, idx, specs, 11)
		if !rep.ProxyHalted || rep.ProxyUnconfirmedRequests != 1 || rep.ProxyTotalUnattributedExtraTok != 0 {
			t.Fatalf("expected halted uncertain request with 0 settled extra, got halted=%v unconfirmed=%d settledExtra=%d",
				rep.ProxyHalted, rep.ProxyUnconfirmedRequests, rep.ProxyTotalUnattributedExtraTok)
		}
		if rep.ExactTokenSavingsClaimAllowed == nil || *rep.ExactTokenSavingsClaimAllowed {
			t.Fatalf("ExactTokenSavingsClaimAllowed MUST be false when usage is unconfirmed/halted after conflicting SSE overrun, got %v", rep.ExactTokenSavingsClaimAllowed)
		}
	})
}
