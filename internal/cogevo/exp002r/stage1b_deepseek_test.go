package exp002r

import (
	"context"
	"crypto/tls"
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

	// 7. SSE hidden reasoning_content delta MUST halt globally.
	sseHidden := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"secret cot"},"finish_reason":null}]}`),
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"Done."},"finish_reason":"stop"}]}`),
		sseEvent(`{"id":"chatcmpl-4","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseHidden), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_HIDDEN_REASONING_DETECTED" {
		t.Fatalf("expected DEEPSEEK_HIDDEN_REASONING_DETECTED on SSE reasoning_content, got %v", err)
	}

	// 8. Credential split across two SSE text chunks MUST halt globally.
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

	// 12. P1-2: Earlier usage chunk with reasoning_tokens>0 MUST halt globally even if later chunk reports 0.
	sseEarlierReasoning := strings.Join([]string{
		sseEvent(`{"id":"chatcmpl-11","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":1}}}`),
		sseEvent(`{"id":"chatcmpl-11","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"completion_tokens_details":{"reasoning_tokens":0}}}`),
		sseEvent(`[DONE]`),
	}, "")
	if _, _, err := projectStage1DeepSeekResponse(http.StatusOK, "text/event-stream", []byte(sseEarlierReasoning), deepseekPreflightModel, deepseekPreflightModel, cred); err == nil || err.Error() != "DEEPSEEK_THINKING_NOT_DISABLED" {
		t.Fatalf("expected DEEPSEEK_THINKING_NOT_DISABLED when earlier usage chunk has reasoning_tokens>0, got %v", err)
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
	proxy, err := newStage1DeepSeekFixtureProxy(srv.URL, srv.Certificate(), deepseekPreflightModel, ledgerPath, cfg)
	if err != nil {
		t.Fatalf("newStage1DeepSeekFixtureProxy: %v", err)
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
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		rawReq, _ := io.ReadAll(r.Body)
		var wire map[string]any
		if err := json.Unmarshal(rawReq, &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if wire["stream"] != true {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		if n == 1 {
			_, _ = io.WriteString(w, strings.Join([]string{
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_pf_sse_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"PREFLIGHT.txt\"}"}}]},"finish_reason":null}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
				sseEvent(`{"id":"pf-1","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":320,"completion_tokens":20,"total_tokens":340}}`),
				sseEvent(`[DONE]`),
			}, ""))
			return
		}
		_, _ = io.WriteString(w, strings.Join([]string{
			sseEvent(`{"id":"pf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`),
			sseEvent(`{"id":"pf-2","object":"chat.completion.chunk","model":"combo/deepseek-v4.1-flash","choices":[],"usage":{"prompt_tokens":384,"completion_tokens":2,"total_tokens":386,"prompt_tokens_details":{"cached_tokens":256},"completion_tokens_details":{"reasoning_tokens":0}}}`),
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
	raw1, err := os.ReadFile(filepath.Join(dir, "1-result.json"))
	if err != nil {
		t.Fatalf("read 1-result.json: %v", err)
	}
	var r1 deepseekPreflightReceipt
	if err := json.Unmarshal(raw1, &r1); err != nil || !r1.UsedSSE || r1.Usage == nil || r1.Usage.CacheCounterPresent {
		t.Fatalf("unexpected req1 receipt: %+v err=%v", r1, err)
	}
	raw2, err := os.ReadFile(filepath.Join(dir, "2-result.json"))
	if err != nil {
		t.Fatalf("read 2-result.json: %v", err)
	}
	var r2 deepseekPreflightReceipt
	if err := json.Unmarshal(raw2, &r2); err != nil || !r2.UsedSSE || r2.Usage == nil || !r2.Usage.CacheCounterPresent || r2.Usage.Cached == nil || *r2.Usage.Cached != 256 {
		t.Fatalf("unexpected req2 receipt: %+v err=%v", r2, err)
	}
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

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawReq, _ := io.ReadAll(r.Body)
		var wire struct {
			Model         string `json:"model"`
			Stream        bool   `json:"stream"`
			StreamOptions *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
			Thinking *struct {
				Type string `json:"type"`
			} `json:"thinking"`
			Temperature *float64        `json:"temperature"`
			Messages    []OpenAIMessage `json:"messages"`
		}
		if err := json.Unmarshal(rawReq, &wire); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !wire.Stream || wire.StreamOptions == nil || !wire.StreamOptions.IncludeUsage ||
			wire.Thinking == nil || wire.Thinking.Type != "disabled" || wire.Temperature == nil || *wire.Temperature != 0 {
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

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		usageChunk := `{"prompt_tokens":512,"completion_tokens":24,"total_tokens":536,"prompt_tokens_details":{"cached_tokens":256},"completion_tokens_details":{"reasoning_tokens":0}}`
		if callSeq == 1 {
			// Cold start on first request: omit prompt_tokens_details.
			usageChunk = `{"prompt_tokens":512,"completion_tokens":24,"total_tokens":536}`
		}

		writeSSE := func(deltaJSON, finishReason string) {
			_, _ = io.WriteString(w, strings.Join([]string{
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
	if (deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, strings.Repeat("f", 64)) {
		t.Fatalf("stage1bPreflightPassed must reject executable SHA mismatch")
	}
	if !(deepseekStage1{preflightRoot: pfRoot}).stage1bPreflightPassed(pfAuthID, srv.URL+deepseekPreflightRoute, deepseekPreflightModel, binSHA) {
		t.Fatalf("stage1bPreflightPassed expected true for matching SSE preflight")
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
	}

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
