package exp002r

import (
	"context"
	"encoding/json"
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
)

// Regression tests for the independent review of 0f46a219 (doc 37 §7).

// A response with confirmed billing (HTTP 200, approved model, valid usage)
// whose public content cannot be replayed settles its usage with a fixed-enum
// contentFaultCode and fails only the arm; it neither halts the run nor locks
// the reservation as uncertain.
func TestStage1HaikuContentFaultSettlesWithoutHalt(t *testing.T) {
	for name, c := range map[string]struct{ stop, content, fault string }{
		"empty end_turn":              {"end_turn", `[]`, HaikuFaultContentEmpty},
		"blank text":                  {"end_turn", `[{"type":"text","text":"  \n"}]`, HaikuFaultEndTurnEmptyText},
		"tool arg array not object":   {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":[]}]`, HaikuFaultToolArgsNotObject},
		"tool arg null not object":    {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":null}]`, HaikuFaultToolArgsNotObject},
		"tool arg duplicate key":      {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls","command":"pwd"}}]`, HaikuFaultToolArgsDuplicateKey},
		"tool arg escaped dup key":    {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls","\u0063ommand":"pwd"}}]`, HaikuFaultToolArgsDuplicateKey},
		"tool arg deep unprojectable": {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"a":{"b":{"c":{"d":{"e":{"f":{"g":{"h":{"i":1}}}}}}}}}}]`, HaikuFaultToolArgsUnprojectable},
		"duplicate tool id":           {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"}},{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"pwd"}}]`, HaikuFaultToolIDDuplicate},
		"disabled tool":               {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"web_search","input":{"query":"x"}}]`, HaikuFaultToolDisabled},
		"max_tokens with a call":      {"max_tokens", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"}}]`, HaikuFaultMaxTokensWithCalls},
		"end_turn with a call":        {"end_turn", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"}}]`, HaikuFaultEndTurnWithCalls},
		"tool_use without calls":      {"tool_use", `[{"type":"text","text":"oops"}]`, HaikuFaultToolUseWithoutCalls},
		"refusal":                     {"refusal", `[{"type":"text","text":"no"}]`, HaikuFaultStopReasonRefusal},
		"unknown tool_use field":      {"tool_use", `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"},"secret_key":"secret_val"}]`, HaikuFaultToolUseFieldUnknown},
		"nonempty citations":          {"end_turn", `[{"type":"text","text":"hi","citations":[{"type":"char_location"}]}]`, HaikuFaultTextCitationsNotNull},
		"non-null cache_control":      {"end_turn", `[{"type":"text","text":"hi","cache_control":{"type":"ephemeral"}}]`, HaikuFaultTextCacheControlNotNull},
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int64
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, stage1NativeResponse(c.stop, c.content, stage1FixtureUsage))
			}))
			defer s.Close()
			p, _, path := stage1NativeFixture(t, s)
			wantErr := errHaikuContent.Error() + ":" + c.fault
			for _, id := range []string{"a", "b"} {
				res := sendStage1Fixture(t, p, id)
				if res.Code != http.StatusBadGateway || !strings.Contains(res.Body.String(), wantErr) || strings.Contains(res.Body.String(), "secret_key") || strings.Contains(res.Body.String(), "secret_val") {
					t.Fatalf("request %s: status=%d body=%s want=%s", id, res.Code, res.Body.String(), wantErr)
				}
			}
			st, err := readProxyState(path)
			if err != nil || hits.Load() != 2 || st.Halted || st.TotalTokens != 2*225 || st.UncertainLockedTokens != 0 || len(st.Ledger) != 2 {
				t.Fatalf("err=%v hits=%d halted=%v reason=%s settled=%d uncertain=%d", err, hits.Load(), st.Halted, st.HaltReason, st.TotalTokens, st.UncertainLockedTokens)
			}
			for _, e := range st.Ledger {
				if e.Status != ledgerCompleted || e.ObservedUsage == nil || e.ObservedUsage.Total != 225 || e.ContentFaultCode != c.fault {
					t.Fatalf("entry not settled with fault=%s: %+v", c.fault, e)
				}
			}
			replay := newProxyState(ProxyConfig{RunID: st.RunID, Stage: st.Stage, MaxRequests: st.MaxRequests, PreforkMaxRequests: st.PreforkMaxRequests, BranchMaxRequests: st.BranchMaxRequests, MaxRequestsPerTask: st.MaxRequestsPerTask, RecoveryReserveRequests: st.RecoveryReserveRequests, MaxStepsPerBranch: st.MaxStepsPerBranch, PreforkMaxSteps: st.PreforkMaxSteps, MaxRecoveryRetries: st.MaxRecoveryRetries, MaxConcurrency: st.MaxConcurrency, RequestTimeout: st.RequestTimeout, MaxTokens: st.MaxTokens, MaxTokensPerBranch: st.MaxTokensPerBranch, WorstCaseInputUSDPer1M: st.WorstCaseInputUSDPer1M, WorstCaseOutputUSDPer1M: st.WorstCaseOutputUSDPer1M}, st.Meter, st.UpstreamID, st.MaxCostPicos)
			replay.AuthorizationRefSHA256 = st.AuthorizationRefSHA256
			if !validLedger(st, replay) {
				t.Fatalf("validLedger rejected entry with known ContentFaultCode %s", c.fault)
			}
		})
	}
}

// One empty end_turn in a hint arm ends that arm only; the cohort completes.
func TestStage1HaikuContentFaultEndsOnlyThatArm(t *testing.T) {
	root := locateStage1CorpusRoot(t)
	ledgerReady := make(chan struct{})
	var ledgerPath string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ledgerReady
		_, _ = io.ReadAll(r.Body)
		st, _ := readProxyState(ledgerPath)
		e := st.Ledger[len(st.Ledger)-1]
		w.Header().Set("Content-Type", "application/json")
		switch {
		case e.TaskID == "S1-01" && e.Branch == "prefork" && e.Step == 1:
			fmt.Fprint(w, stage1NativeResponse("tool_use", `[{"type":"tool_use","id":"toolu_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"}}]`, stage1FixtureUsage))
		case e.TaskID == "S1-01" && e.Branch == ArmInjectHint:
			fmt.Fprint(w, stage1NativeResponse("end_turn", `[]`, stage1FixtureUsage))
		default:
			fmt.Fprint(w, stage1NativeResponse("end_turn", `[{"type":"text","text":"Fixture done"}]`, stage1FixtureUsage))
		}
	}))
	defer server.Close()
	p, _, path := stage1NativeFixture(t, server)
	ledgerPath = path
	close(ledgerReady)
	report, err := RunStage1PairedFork(context.Background(), ExecutorConfig{CorpusRoot: root, Proxy: p, WorkRootDir: t.TempDir(), Budget: DefaultStage1BudgetSpec()})
	if err != nil || report.TotalTasksAttempted != 20 || report.ProxyHalted || report.RunHaltReason != "" || report.ProxyUnconfirmedRequests != 0 || report.ProxyUncertainLockedTokens != 0 {
		t.Fatalf("err=%v attempted=%d halted=%v haltReason=%s/%s unconfirmed=%d", err, report.TotalTasksAttempted, report.ProxyHalted, report.RunHaltReason, report.ProxyHaltReason, report.ProxyUnconfirmedRequests)
	}
	failed := 0
	for _, tr := range report.Tasks {
		for arm, a := range tr.Arms {
			if a.StopReason == "provider_failure" {
				failed++
				if tr.TaskID != "S1-01" || arm != ArmInjectHint || a.OutcomeCategory != OutcomeProviderFailure {
					t.Errorf("unexpected failed arm: task=%s arm=%s outcome=%s", tr.TaskID, arm, a.OutcomeCategory)
				}
			}
		}
	}
	if failed != 1 {
		t.Fatalf("want exactly the S1-01 inject arm failed, got %d", failed)
	}
}

// Usage dimensions the local tariff cannot price stop the run, and the
// preflight applies the same strictness, so a PASS proves Stage 1 metering.
func TestStage1HaikuUsageRejectsUnpricedDimensions(t *testing.T) {
	const final = `[{"type":"text","text":"done"}]`
	for name, usage := range map[string]string{
		"unknown nested counter":  `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"output_tokens_details":{"new_billed_counter":1}}`,
		"unknown cache TTL key":   `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_24h_input_tokens":30}}`,
		"1h cache write":          `{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":30}}`,
		"cache buckets omitted":   `{"input_tokens":20,"output_tokens":25}`,
		"cache write omitted":     `{"input_tokens":20,"output_tokens":25,"cache_read_input_tokens":0}`,
		"thinking with other key": `{"input_tokens":100,"output_tokens":25,"cache_read_input_tokens":70,"cache_creation_input_tokens":30,"output_tokens_details":{"thinking_tokens":0,"x":0}}`,
	} {
		if _, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse("end_turn", final, usage)), haikuPreflightModel, stage1LiveTestKey); !errors.Is(err, errMeterUsage) {
			t.Errorf("%s: Stage 1 accepted (%v)", name, err)
		}
	}
	omitted := strings.ReplaceAll(haikuFixtureResponse(1, 25), `,"cache_read_input_tokens":7,"cache_creation_input_tokens":0`, "")
	if _, _, _, check := haikuResponse([]byte(omitted), 1, haikuCanonicalModel); check != haikuCheckUsage {
		t.Fatalf("preflight accepted omitted cache buckets: %q", check)
	}
	if _, _, _, check := haikuResponse([]byte(haikuFixtureResponse(1, 25)), 1, haikuCanonicalModel); check != haikuCheckOK {
		t.Fatalf("preflight rejected complete usage: %q", check)
	}
}

// A credential reflected in an escaped JSON spelling is still detected.
func TestStage1HaikuEscapedCredentialReflectionHalts(t *testing.T) {
	const key = "synthetic-fixture-token-end"
	for name, blocks := range map[string]string{
		"tool input": `[{"type":"tool_use","id":"toolu_fixture","name":"write_file","input":{"path":"canary.txt","content":"synthetic-fixture-token\u002dend"}}]`,
		"text":       `[{"type":"text","text":"synthetic\u002dfixture-token-end"}]`,
	} {
		stop := "tool_use"
		if name == "text" {
			stop = "end_turn"
		}
		if _, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse(stop, blocks, stage1FixtureUsage)), haikuPreflightModel, key); err == nil || err.Error() != "HAIKU_RESPONSE_CREDENTIAL_REFLECTION" {
			t.Errorf("%s: escaped credential not detected (%v)", name, err)
		}
	}
}

// Live preflight afc793f8 (2026-12-04) stopped with CONTENT_PROTOCOL_INVALID on
// a billed 200 response. Documented output-only block fields are accepted in
// their inert form only, by both preflight and Stage 1; anything else stops
// with fixed diagnostic codes and no response field names or values.
func TestHaikuDocumentedBlockExtras(t *testing.T) {
	const usage = `{"input_tokens":20,"output_tokens":25,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`
	msg := func(stop, content string) []byte {
		return []byte(fmt.Sprintf(`{"type":"message","role":"assistant","model":%q,"stop_reason":%q,"content":%s,"usage":%s}`, haikuCanonicalModel, stop, content, usage))
	}
	callDirect := `{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"},"caller":{"type":"direct"}}`
	if _, id, _, check := haikuResponse(msg("tool_use", `[`+callDirect+`]`), 1, haikuCanonicalModel); check != haikuCheckOK || id != "toolu_fixture" {
		t.Fatalf("direct caller rejected: %q", check)
	}
	if _, _, _, check := haikuResponse(msg("end_turn", `[{"type":"text","text":"DONE","citations":null}]`), 2, haikuCanonicalModel); check != haikuCheckOK {
		t.Fatalf("null citations rejected: %q", check)
	}
	stage1Call := `{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"},"caller":{"type":"direct"}}`
	data, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse("tool_use", `[{"type":"text","text":"ok","citations":null},`+stage1Call+`]`, stage1FixtureUsage)), haikuPreflightModel, stage1LiveTestKey)
	if err != nil || strings.Contains(string(data), "caller") || strings.Contains(string(data), "citations") {
		t.Fatalf("Stage 1 documented extras: err=%v body=%s", err, data)
	}
	for name, tc := range map[string]struct {
		content string
		code    string
	}{
		"caller not direct":  {`[{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"},"caller":{"type":"code_execution_20250825","tool_id":"srvtoolu_1"}}]`, "TOOL_USE_CALLER_NOT_DIRECT"},
		"unknown tool field": {`[{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"},"secret_name_x":1}]`, "TOOL_USE_FIELD_UNKNOWN"},
		"tool field missing": {`[{"type":"tool_use","id":"toolu_fixture","name":"read_file"}]`, "TOOL_USE_FIELD_MISSING"},
		"citations present":  {`[{"type":"text","text":"","citations":[{"type":"x"}]},{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"}}]`, "TEXT_CITATIONS_NOT_NULL"},
		"unknown block":      {`[{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}]`, "BLOCK_TYPE_UNKNOWN"},
		// JSON null must not decode as "": preflight and Stage 1 must agree.
		"text null":      {`[{"type":"text","text":null},{"type":"tool_use","id":"toolu_fixture","name":"read_file","input":{"path":"PREFLIGHT.txt"}}]`, "TEXT_NOT_STRING"},
		"tool id null":   {`[{"type":"tool_use","id":null,"name":"read_file","input":{"path":"PREFLIGHT.txt"}}]`, "TOOL_USE_ID_OR_NAME_INVALID"},
		"tool name null": {`[{"type":"tool_use","id":"toolu_fixture","name":null,"input":{"path":"PREFLIGHT.txt"}}]`, "TOOL_USE_ID_OR_NAME_INVALID"},
		"type null":      {`[{"type":null,"text":""}]`, "BLOCK_TYPE_INVALID"},
	} {
		raw := msg("tool_use", tc.content)
		if _, _, _, check := haikuResponse(raw, 1, haikuCanonicalModel); check != haikuCheckContent {
			t.Errorf("%s: check=%q", name, check)
		}
		top, _ := parseObject(raw)
		if got := strings.Join(haikuContentStopDetails(top), ","); got != tc.code {
			t.Errorf("%s: codes=%q want %q", name, got, tc.code)
		}
	}
	if _, _, _, check := haikuResponse(msg("end_turn", `[{"type":"text","text":null},{"type":"text","text":"DONE"}]`), 2, haikuCanonicalModel); check != haikuCheckContent {
		t.Errorf("request 2 null text: check=%q", check)
	}
	if _, _, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse("end_turn", `[{"type":"text","text":null}]`, stage1FixtureUsage)), haikuPreflightModel, stage1LiveTestKey); !errors.Is(err, errHaikuContent) {
		t.Errorf("Stage 1 null text: err=%v", err)
	}
	// End to end: the receipt names the fault by fixed code only.
	var hits atomic.Int32
	p, a := haikuFixture(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, strings.Replace(haikuFixtureResponse(1, 25), `"input":{"path":"PREFLIGHT.txt"}}`, `"input":{"path":"PREFLIGHT.txt"},"secret_name_x":"secret-value-x"}`, 1))
	})
	putHaikuApproval(t, p, a)
	dir, err := p.run(context.Background())
	if err == nil || err.Error() != haikuCheckContent || hits.Load() != 1 {
		t.Fatalf("expected one request and a content stop: hits=%d err=%v", hits.Load(), err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "1-result.json"))
	if err != nil || !strings.Contains(string(b), `"TOOL_USE_FIELD_UNKNOWN"`) || strings.Contains(string(b), "secret_name_x") || strings.Contains(string(b), "secret-value-x") {
		t.Fatalf("receipt: %s %v", b, err)
	}
}

// Regression test for Stage 1 #2 HTTP 400 (Sub2API rejects temperature!=1 on
// claude-haiku-5-5): Stage 1 Haiku omits temperature, rejects any caller that
// supplies one, shares the exact top-level wire envelope with Haiku preflight,
// and binds temperatureOmitted into ForkSnapshot and report JSON identity.
func TestStage1HaikuOmitsTemperatureAndUnifiesWireWithPreflight(t *testing.T) {
	// 1. Sample Stage 1 request omits temperature and matches Preflight top-level keys.
	stage1Body, err := stage1HaikuSampleRequest()
	if err != nil {
		t.Fatalf("stage1HaikuSampleRequest: %v", err)
	}
	preflightBody, err := haikuRequest("")
	if err != nil {
		t.Fatalf("haikuRequest: %v", err)
	}
	stage1Obj, err := parseObject(stage1Body)
	if err != nil {
		t.Fatalf("parse stage1 body: %v", err)
	}
	preflightObj, err := parseObject(preflightBody)
	if err != nil {
		t.Fatalf("parse preflight body: %v", err)
	}
	if len(stage1Obj) != len(preflightObj) {
		t.Fatalf("top-level key count mismatch: stage1=%d preflight=%d", len(stage1Obj), len(preflightObj))
	}
	for k := range preflightObj {
		if _, ok := stage1Obj[k]; !ok {
			t.Fatalf("stage1 missing preflight key %q", k)
		}
	}
	for _, banned := range []string{"temperature", "top_p", "top_k", "effort", "reasoning_effort", "metadata"} {
		if _, present := stage1Obj[banned]; present {
			t.Fatalf("stage1 wire request must omit %q: %s", banned, stage1Body)
		}
	}

	// 2. Any caller that injects temperature into buildStage1HaikuRequest fails closed.
	cfgWithTemp := ModelConfig{Model: haikuPreflightModel, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: haikuFixtureMaxOutput}
	payloadWithTemp, err := BuildOpenAIChatRequest(cfgWithTemp, []ObservableMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "hi"},
	}, StandardToolNames())
	if err != nil {
		t.Fatalf("BuildOpenAIChatRequest(temp=0): %v", err)
	}
	rawWithTemp, _ := json.Marshal(payloadWithTemp)
	if _, _, err := buildStage1HaikuRequest(rawWithTemp, MeterContract{Version: haikuLiveMeter, Model: haikuPreflightModel, Route: haikuPreflightRoute}); err == nil || err.Error() != "HAIKU_TEMPERATURE_NOT_SUPPORTED" {
		t.Fatalf("expected HAIKU_TEMPERATURE_NOT_SUPPORTED, got %v", err)
	}

	// 3. ModelConfig JSON omits "temperature" when TemperatureOmitted=true, preserves
	// exact Gate A JSON when false, rejects contradictions, and changes snapshot hashes.
	haikuCfg := Stage1HaikuModelConfig()
	haikuRaw, err := json.Marshal(haikuCfg)
	if err != nil {
		t.Fatalf("marshal Stage1HaikuModelConfig: %v", err)
	}
	if strings.Contains(string(haikuRaw), `"temperature":`) || !strings.Contains(string(haikuRaw), `"temperatureOmitted":true`) || !strings.Contains(string(haikuRaw), `"temperatureMode":"provider_default_omitted"`) {
		t.Fatalf("unexpected Haiku ModelConfig JSON: %s", haikuRaw)
	}
	var roundTrip ModelConfig
	if err := json.Unmarshal(haikuRaw, &roundTrip); err != nil || roundTrip != haikuCfg {
		t.Fatalf("round-trip mismatch: err=%v got=%+v want=%+v", err, roundTrip, haikuCfg)
	}
	if err := json.Unmarshal([]byte(`{"model":"combo/claude-haiku-5-5","temperature":0,"temperatureOmitted":true,"thinking":"disabled","maxOutputTokens":2048}`), &roundTrip); err == nil {
		t.Fatal("contradictory ModelConfig JSON must be rejected")
	}
	dsRaw, err := json.Marshal(Stage1ModelConfig())
	if err != nil || string(dsRaw) != `{"model":"deepseek-v4.1-flash","temperature":0,"thinking":"disabled","maxOutputTokens":2048}` {
		t.Fatalf("Gate A DeepSeek ModelConfig JSON drifted: err=%v json=%s", err, dsRaw)
	}

	// 4. ForkSnapshot hashes bind TemperatureOmitted distinctly from Temperature:0.
	ws := t.TempDir()
	initSyntheticRepoForTest(t, ws)
	msgs := []ObservableMessage{{Seq: 1, Role: "system", Content: "sys"}, {Seq: 2, Role: "user", Content: "u"}}
	snapDefault, err := CaptureForkSnapshot("S1-01", ws, filepath.Join(t.TempDir(), "g1"), msgs, TaskRuntimeState{}, ToolConfig{EnabledTools: StandardToolNames()}, haikuCfg, "sys", nil, BranchBudgetAllocation{}, map[string]string{"TZ": "UTC"}, 1, PermuteArms(1, "S1-01"), "trigger", nil)
	if err != nil {
		t.Fatalf("CaptureForkSnapshot(haiku): %v", err)
	}
	snapZero, err := CaptureForkSnapshot("S1-01", ws, filepath.Join(t.TempDir(), "g2"), msgs, TaskRuntimeState{}, ToolConfig{EnabledTools: StandardToolNames()}, cfgWithTemp, "sys", nil, BranchBudgetAllocation{}, map[string]string{"TZ": "UTC"}, 1, PermuteArms(1, "S1-01"), "trigger", nil)
	if err != nil {
		t.Fatalf("CaptureForkSnapshot(temp0): %v", err)
	}
	if snapDefault.PreForkFullSnapshotHash == snapZero.PreForkFullSnapshotHash || snapDefault.CanonicalLogicalSnapshotHash == snapZero.CanonicalLogicalSnapshotHash {
		t.Fatal("snapshot hashes must distinguish omitted temperature from temperature:0")
	}

	// 5. DescribeHaikuStage1 verifies sandbox, 123/123 corpus manifest, and sample wire JSON.
	var descBuf strings.Builder
	if err := DescribeHaikuStage1(&descBuf, locateStage1CorpusRoot(t)); err != nil {
		t.Fatalf("DescribeHaikuStage1: %v", err)
	}
	var desc struct {
		CorpusFilesVerified int             `json:"corpus_files_verified"`
		ModelConfig         ModelConfig     `json:"model_config"`
		SandboxInfo         SandboxInfo     `json:"sandbox_info"`
		SampleRequestJSON   json.RawMessage `json:"sample_request_json"`
	}
	if err := json.Unmarshal([]byte(descBuf.String()), &desc); err != nil {
		t.Fatalf("unmarshal DescribeHaikuStage1: %v", err)
	}
	if desc.CorpusFilesVerified != 123 || !desc.ModelConfig.TemperatureOmitted || desc.SandboxInfo.Backend == "" || !desc.SandboxInfo.DefaultDeny || !desc.SandboxInfo.NetworkBlocked || strings.Contains(string(desc.SampleRequestJSON), `"temperature"`) {
		t.Fatalf("DescribeHaikuStage1 precheck mismatch: %+v sample=%s", desc, desc.SampleRequestJSON)
	}
}

// Regression test for Provider Compatibility Consolidation (§3-§5):
//   - Legal interleaved/trailing text + tool_use blocks and inert documented
//     extensions (citations:[], caller:null, cache_control:null, stop_sequence,
//     model_context_window_exceeded) project cleanly matching Core provider/anthropic.
//   - Static prefix prompt cache breakpoints stay <= 4, freeze tools[last] and
//     system, place a fork-boundary breakpoint on pre-hint tool_result without
//     writing Cognitive Hint into the shared prefix, and leave legacy preflight
//     wire bytes untouched.
func TestStage1HaikuProjectionCompatibilityAndStaticCacheBreakpoints(t *testing.T) {
	// 1. Legal block orderings and inert extensions accepted cleanly.
	for name, tc := range map[string]struct {
		stop        string
		content     string
		wantFinish  string
		wantContent string
		wantCalls   int
	}{
		"text after tool_use": {
			stop:        "tool_use",
			content:     `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls"},"caller":null},{"type":"text","text":"running ls","citations":[]}]`,
			wantFinish:  "tool_calls",
			wantContent: "running ls",
			wantCalls:   1,
		},
		"interleaved text and multi tool_use with whitespace tail": {
			stop:        "tool_use",
			content:     `[{"type":"text","text":"Step 1. ","citations":null,"cache_control":null},{"type":"tool_use","id":"toolu_a","name":"read_file","input":{"path":"README.md"},"caller":{"type":"direct"},"cache_control":null},{"type":"text","text":"Step 2."},{"type":"tool_use","id":"toolu_b","name":"bash","input":{"command":"pwd"}},{"type":"text","text":"   \n"}]`,
			wantFinish:  "tool_calls",
			wantContent: "Step 1. Step 2.   \n",
			wantCalls:   2,
		},
		"whitespace only text alongside tool_use normalized to empty": {
			stop:        "tool_use",
			content:     `[{"type":"tool_use","id":"toolu_a","name":"bash","input":{"command":"ls"}},{"type":"text","text":"  \n"}]`,
			wantFinish:  "tool_calls",
			wantContent: "",
			wantCalls:   1,
		},
		"stop_sequence end": {
			stop:        "stop_sequence",
			content:     `[{"type":"text","text":"Fixed.","citations":[]}]`,
			wantFinish:  "stop",
			wantContent: "Fixed.",
			wantCalls:   0,
		},
		"model_context_window_exceeded end": {
			stop:        "model_context_window_exceeded",
			content:     `[{"type":"text","text":"Truncated answer."}]`,
			wantFinish:  "length",
			wantContent: "Truncated answer.",
			wantCalls:   0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			raw, usage, err := projectStage1HaikuResponse(200, "application/json", []byte(stage1NativeResponse(tc.stop, tc.content, stage1FixtureUsage)), haikuPreflightModel, stage1LiveTestKey)
			if err != nil || usage == nil || usage.Total != 225 {
				t.Fatalf("err=%v usage=%+v", err, usage)
			}
			var projected struct {
				Choices []struct {
					FinishReason string        `json:"finish_reason"`
					Message      OpenAIMessage `json:"message"`
				} `json:"choices"`
			}
			if err := json.Unmarshal(raw, &projected); err != nil || len(projected.Choices) != 1 {
				t.Fatalf("unmarshal projected: err=%v body=%s", err, raw)
			}
			ch := projected.Choices[0]
			if ch.FinishReason != tc.wantFinish || ch.Message.Content != tc.wantContent || len(ch.Message.ToolCalls) != tc.wantCalls {
				t.Fatalf("got finish=%q content=%q calls=%d, want %q %q %d", ch.FinishReason, ch.Message.Content, len(ch.Message.ToolCalls), tc.wantFinish, tc.wantContent, tc.wantCalls)
			}
			if strings.Contains(string(raw), "citations") || strings.Contains(string(raw), "caller") || strings.Contains(string(raw), "cache_control") {
				t.Fatalf("inert extras leaked into projected body: %s", raw)
			}
		})
	}

	// 2. Static prefix & fork-aware cache breakpoints: always <= 4, tools[last] + system[0] + dynamic.
	meter := MeterContract{Version: haikuLiveMeter, Model: haikuPreflightModel, Route: haikuPreflightRoute}
	buildWire := func(msgs []ObservableMessage) (raw []byte, wire struct {
		System   []haikuSystemBlock `json:"system"`
		Tools    []haikuWireTool    `json:"tools"`
		Messages []struct {
			Role    string                `json:"role"`
			Content []stage1MessagesBlock `json:"content"`
		} `json:"messages"`
	}) {
		t.Helper()
		payload, err := BuildOpenAIChatRequest(Stage1HaikuModelConfig(), msgs, StandardToolNames())
		if err != nil {
			t.Fatalf("BuildOpenAIChatRequest: %v", err)
		}
		inRaw, _ := json.Marshal(payload)
		raw, _, err = buildStage1HaikuRequest(inRaw, meter)
		if err != nil {
			t.Fatalf("buildStage1HaikuRequest: %v", err)
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatalf("unmarshal wire: %v", err)
		}
		return raw, wire
	}

	// Turn 1: tools[last] + system[0] + messages[0].last = 3 breakpoints.
	t1Raw, t1 := buildWire([]ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "user", Content: "Task CANARY-01"},
	})
	if got := strings.Count(string(t1Raw), `"cache_control"`); got != 3 {
		t.Fatalf("turn 1 cache_control count = %d, want 3", got)
	}
	if len(t1.Tools) != len(StandardToolNames()) || t1.Tools[len(t1.Tools)-1].CacheControl == nil || t1.Tools[len(t1.Tools)-1].CacheControl.Type != "ephemeral" {
		t.Fatalf("tools[last] missing ephemeral cache_control")
	}
	for i := 0; i < len(t1.Tools)-1; i++ {
		if t1.Tools[i].CacheControl != nil {
			t.Fatalf("only tools[last] may carry cache_control, found on tools[%d]", i)
		}
	}
	if len(t1.System) != 1 || t1.System[0].Text != DefaultSystemPrompt || t1.System[0].CacheControl == nil || t1.System[0].CacheControl.Type != "ephemeral" {
		t.Fatalf("system block missing ephemeral cache_control: %+v", t1.System)
	}

	// Fork turn 1 across silent_control vs inject_hint vs placebo_hint:
	baseFork := []ObservableMessage{
		{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
		{Seq: 2, Role: "user", Content: "Task CANARY-01"},
		{Seq: 3, Role: "assistant", Content: "Running tests.", ToolCalls: []ToolCall{{ID: "toolu_1", Name: "bash", Args: json.RawMessage(`{"command":"python3 -B -m unittest"}`)}}},
		{Seq: 4, Role: "tool", ToolCallID: "toolu_1", ToolName: "bash", Content: "ValueError: drift"},
	}
	silentRaw, silent := buildWire(baseFork)
	injectRaw, inject := buildWire(append(append([]ObservableMessage(nil), baseFork...), ObservableMessage{Seq: 5, Role: "user", Origin: "cognitive_hint", Content: "[cognitive_hint:v1 locator=prec_1#1@1]"}))
	placeboRaw, placebo := buildWire(append(append([]ObservableMessage(nil), baseFork...), ObservableMessage{Seq: 5, Role: "user", Origin: "cognitive_hint", Content: "[cognitive_hint:placebo_neutral ......]"}))
	for name, raw := range map[string][]byte{"silent": silentRaw, "inject": injectRaw, "placebo": placeboRaw} {
		if got := strings.Count(string(raw), `"cache_control"`); got != 4 {
			t.Fatalf("%s fork turn 1 cache_control count = %d, want 4", name, got)
		}
	}
	// Shared tools, system, and pre-fork tool_result block (with breakpoint!) must match across all 3 arms.
	silentToolsJSON, _ := json.Marshal(silent.Tools)
	injectToolsJSON, _ := json.Marshal(inject.Tools)
	placeboToolsJSON, _ := json.Marshal(placebo.Tools)
	if string(silentToolsJSON) != string(injectToolsJSON) || string(silentToolsJSON) != string(placeboToolsJSON) {
		t.Fatal("tools differ across 3 arms")
	}
	if len(inject.Messages[2].Content) != 2 || inject.Messages[2].Content[0].Type != "tool_result" || inject.Messages[2].Content[0].CacheControl == nil || inject.Messages[2].Content[1].Type != "text" || inject.Messages[2].Content[1].CacheControl == nil {
		t.Fatalf("inject_hint fork turn 1 must mark pre-hint tool_result and trailing hint block: %+v", inject.Messages[2].Content)
	}
	if len(placebo.Messages[2].Content) != 2 || placebo.Messages[2].Content[0].CacheControl == nil || placebo.Messages[2].Content[1].CacheControl == nil {
		t.Fatalf("placebo_hint fork turn 1 must mark pre-hint tool_result and trailing hint block: %+v", placebo.Messages[2].Content)
	}
	silentMsgsJSON, _ := json.Marshal(silent.Messages)
	if strings.Contains(string(silentMsgsJSON), "[cognitive_hint:") {
		t.Fatal("silent_control messages must never contain a cognitive_hint block")
	}

	// 3. Whole-response fail-closed pre-scan (Sol P1 regression): an earlier
	// malformed block must NEVER mask a later hidden-reasoning, private-field,
	// or unknown semantic block and allow settlement.
	for name, content := range map[string]string{
		"null type before thinking":                      `[{"type":null},{"type":"thinking","thinking":"synthetic-private"}]`,
		"bad tool args before thinking":                  `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":1}},{"type":"thinking","thinking":"synthetic-private"}]`,
		"unknown field before signature":                 `[{"type":"text","text":"hi","unknown_x":1},{"type":"text","text":"ok","signature":"sig-private"}]`,
		"bad text before server_tool_use":                `[{"type":"text","text":null},{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{}}]`,
		"hidden key inside tool_use input":               `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls","reasoning":"synthetic-private"}}]`,
		"escaped nested hidden key after bad text block": `[{"type":"text","text":null},{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"extra":{"\u0072easoning":"synthetic-private"}}}]`,
		"hidden key after duplicate key in tool input":   `[{"type":"tool_use","id":"toolu_x1","name":"bash","input":{"command":"ls","command":"pwd","signature":"sig-private"}}]`,
	} {
		t.Run("prescan/"+name, func(t *testing.T) {
			var hits atomic.Int64
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, stage1NativeResponse("tool_use", content, stage1FixtureUsage))
			}))
			defer s.Close()
			p, _, path := stage1NativeFixture(t, s)
			res1 := sendStage1Fixture(t, p, "req-1")
			res2 := sendStage1Fixture(t, p, "req-2")
			if res1.Code != http.StatusBadGateway || res2.Code != http.StatusServiceUnavailable || strings.Contains(res1.Body.String(), "synthetic-private") || strings.Contains(res1.Body.String(), "sig-private") {
				t.Fatalf("expected halt without leak: res1=%d %s res2=%d", res1.Code, res1.Body.String(), res2.Code)
			}
			st, err := readProxyState(path)
			if err != nil || hits.Load() != 1 || !st.Halted || st.HaltReason != ErrProtocolViolation.Error() || st.TotalTokens != 0 || st.UncertainLockedTokens == 0 || len(st.Ledger) != 1 || st.Ledger[0].Status != ledgerUncertain {
				t.Fatalf("expected protocol violation halt with zero settlement: err=%v hits=%d halted=%v reason=%s settled=%d ledger=%+v", err, hits.Load(), st.Halted, st.HaltReason, st.TotalTokens, st.Ledger)
			}
		})
	}
}

func initSyntheticRepoForTest(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@example.invalid"},
		{"add", "app.py"},
		{"commit", "-m", "init"},
	} {
		if _, err := runTrustedGit(dir, nil, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
}

// TestStage1HaikuLayeredToolErrorSemantics verifies the 3-layer tool error
// architecture (L1 protocol/security -> L2 schema ToolResult self-correction
// -> L3 normal tool execution) and corrected cache metrics end-to-end.
func TestStage1HaikuLayeredToolErrorSemantics(t *testing.T) {
	t.Run("prefork_and_arm_l2_self_correction_full_chain", func(t *testing.T) {
		var armSteps = map[string]int{}
		var preforkStep int
		h := newHaikuCanaryHarness(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var wire struct {
				Messages []struct {
					Role    string                `json:"role"`
					Content []stage1MessagesBlock `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Errorf("invalid native wire request: %v", err)
			}
			reqID := r.Header.Get("X-Request-ID")
			w.Header().Set("Content-Type", "application/json")

			switch {
			case strings.Contains(reqID, "-prefork-"):
				preforkStep++
				switch preforkStep {
				case 1:
					// L2: missing required `command` in prefork must NOT trigger t* or infra_incomplete.
					fmt.Fprint(w, stage1NativeResponse("tool_use",
						`[{"type":"tool_use","id":"toolu_prefork_missing","name":"bash","input":{}}]`,
						`{"input_tokens":5,"output_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":1000}`))
				default:
					// Verify ToolResult error preserved tool_use_id and gave safe schema guidance.
					lastBlocks := wire.Messages[len(wire.Messages)-1].Content
					if len(lastBlocks) == 0 || lastBlocks[0].Type != "tool_result" || lastBlocks[0].ToolUseID != "toolu_prefork_missing" ||
						lastBlocks[0].Content == nil || !strings.Contains(*lastBlocks[0].Content, ToolArgSchemaMissingRequired) {
						t.Errorf("prefork step 2 missing L2 ToolResult: %+v", lastBlocks)
					}
					// Model self-corrects and reproduces real domain failure to trigger t*.
					fmt.Fprint(w, stage1NativeResponse("tool_use",
						`[{"type":"tool_use","id":"toolu_prefork_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"}}]`,
						`{"input_tokens":4,"output_tokens":30,"cache_read_input_tokens":1000,"cache_creation_input_tokens":120}`))
				}
			default:
				arm := ArmSilentControl
				switch {
				case strings.Contains(reqID, ArmInjectHint):
					arm = ArmInjectHint
				case strings.Contains(reqID, ArmPlaceboHint):
					arm = ArmPlaceboHint
				}
				armSteps[arm]++
				step := armSteps[arm]
				switch step {
				case 1:
					// Exercise all 3 distinct L2 schema errors across the 3 arms on step 1.
					switch arm {
					case ArmSilentControl:
						// Unexpected extra key on write_file: MUST NOT mutate workspace or echo secret value.
						fmt.Fprint(w, stage1NativeResponse("tool_use",
							`[{"type":"tool_use","id":"toolu_bad_silent","name":"write_file","input":{"path":"src/quota_window.py","content":"CORRUPTED","secret_extra_key":"secret_extra_val"}}]`,
							`{"input_tokens":2,"output_tokens":25,"cache_read_input_tokens":1120,"cache_creation_input_tokens":90}`))
					case ArmInjectHint:
						// Wrong argument type (integer instead of string) on read_precedent.
						fmt.Fprint(w, stage1NativeResponse("tool_use",
							`[{"type":"tool_use","id":"toolu_bad_inject","name":"read_precedent","input":{"locator_ref":123}}]`,
							`{"input_tokens":2,"output_tokens":25,"cache_read_input_tokens":1210,"cache_creation_input_tokens":60}`))
					case ArmPlaceboHint:
						// Missing required argument on read_precedent (realistic placebo edge).
						fmt.Fprint(w, stage1NativeResponse("tool_use",
							`[{"type":"tool_use","id":"toolu_bad_placebo","name":"read_precedent","input":{}}]`,
							`{"input_tokens":2,"output_tokens":25,"cache_read_input_tokens":1210,"cache_creation_input_tokens":30}`))
					}
				case 2:
					// Confirm ToolResult error arrived with exact ToolUseID and NO leaked unknown key/value.
					lastBlocks := wire.Messages[len(wire.Messages)-1].Content
					wantID, wantCode := "toolu_bad_silent", ToolArgSchemaUnexpectedKey
					if arm == ArmInjectHint {
						wantID, wantCode = "toolu_bad_inject", ToolArgSchemaWrongType
					} else if arm == ArmPlaceboHint {
						wantID, wantCode = "toolu_bad_placebo", ToolArgSchemaMissingRequired
					}
					if len(lastBlocks) == 0 || lastBlocks[0].Type != "tool_result" || lastBlocks[0].ToolUseID != wantID ||
						lastBlocks[0].Content == nil || !strings.Contains(*lastBlocks[0].Content, wantCode) {
						t.Errorf("arm %s step 2 missing L2 ToolResult (%s/%s): %+v", arm, wantID, wantCode, lastBlocks)
					}
					if lastBlocks[0].Content != nil && (strings.Contains(*lastBlocks[0].Content, "secret_extra_key") || strings.Contains(*lastBlocks[0].Content, "secret_extra_val")) {
						t.Errorf("arm %s ToolResult leaked unknown key/value: %s", arm, *lastBlocks[0].Content)
					}
					// Model self-corrects with valid edit_file.
					fmt.Fprint(w, stage1NativeResponse("tool_use",
						`[{"type":"tool_use","id":"toolu_fix_`+arm+`","name":"edit_file","input":{"path":"src/quota_window.py","old_str":"cutoff <= ts <= now","new_str":"cutoff < ts <= now"}}]`,
						`{"input_tokens":2,"output_tokens":40,"cache_read_input_tokens":1280,"cache_creation_input_tokens":100}`))
				default:
					fmt.Fprint(w, stage1NativeResponse("end_turn",
						`[{"type":"text","text":"Self-corrected tool arguments and fixed cutoff check."}]`,
						`{"input_tokens":2,"output_tokens":20,"cache_read_input_tokens":1380,"cache_creation_input_tokens":50}`))
				}
			}
		})
		h.writeApproval(t, h.approval)
		h.passPreflight(t)

		dir, err := h.c.run(context.Background(), h.corpus)
		if err != nil {
			t.Fatalf("canary with L2 self-correction failed: err=%v dir=%s", err, dir)
		}
		var report HaikuCanaryReport
		raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
		if err != nil || json.Unmarshal(raw, &report) != nil {
			t.Fatalf("read report: err=%v", err)
		}
		if report.CanaryVerdict != CanaryVerdictFullChainPass || len(report.FailedChecks) != 0 {
			t.Fatalf("expected CANARY_FULL_CHAIN_PASS after L2 recovery, got verdict=%s failed=%v", report.CanaryVerdict, report.FailedChecks)
		}
		if report.RunReport.ContentFaultCounts != nil {
			t.Fatalf("L2 schema errors must NOT be recorded as L1 content faults: %+v", report.RunReport.ContentFaultCounts)
		}
		gotSchema := report.RunReport.ToolArgSchemaErrorCounts
		if gotSchema[ToolArgSchemaMissingRequired] != 2 || gotSchema[ToolArgSchemaUnexpectedKey] != 1 || gotSchema[ToolArgSchemaWrongType] != 1 {
			t.Fatalf("unexpected L2 schema error counts: %+v", gotSchema)
		}
		tr := report.RunReport.Tasks[0]
		if tr.PreforkRequests != 2 || tr.PreforkToolArgSchemaErrors[ToolArgSchemaMissingRequired] != 1 {
			t.Fatalf("prefork should not have triggered t* on L2 error: reqs=%d errs=%+v", tr.PreforkRequests, tr.PreforkToolArgSchemaErrors)
		}
		for _, armName := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
			a := tr.Arms[armName]
			if !a.VerifierPassed || a.InfraIncomplete || a.OutcomeCategory != OutcomeVerifierPassed || a.StopReason != "completed" {
				t.Fatalf("arm %s expected clean VERIFIER_PASS after self-correction, got %+v", armName, a)
			}
			if armName == ArmInjectHint && a.ExposureAuditCount != 0 {
				t.Fatalf("invalid read_precedent must have zero exposure audit side effects, got %d", a.ExposureAuditCount)
			}
		}
		// Verify corrected cache metrics (Owner §5): uncached, cacheWrite, cacheRead, nonCacheReadInput, outputTokens, hitRate.
		mi := report.RunReport.ProxyMessagesInput
		cb := report.RunReport.CacheBreakdown
		if mi == nil || cb == nil {
			t.Fatal("missing ProxyMessagesInput or CacheBreakdown")
		}
		if mi.NonCacheReadInput != mi.Uncached+mi.CacheWrite || cb.Overall.NonCacheReadInputTokens != mi.NonCacheReadInput ||
			cb.Overall.OutputTokens != report.RunReport.ProxyTotalCompletionTok || cb.Overall.OutputTokens <= 0 {
			t.Fatalf("corrected cache/output accounting mismatch: mi=%+v overall=%+v completion=%d", mi, cb.Overall, report.RunReport.ProxyTotalCompletionTok)
		}
	})

	t.Run("l2_step_exhaustion_preserves_itt_contract_not_infra", func(t *testing.T) {
		h := newHaikuCanaryHarness(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			reqID := r.Header.Get("X-Request-ID")
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(reqID, "-prefork-") {
				fmt.Fprint(w, stage1NativeResponse("tool_use",
					`[{"type":"tool_use","id":"toolu_repro","name":"bash","input":{"command":"python3 -B -m unittest discover -s tests"}}]`,
					`{"input_tokens":4,"output_tokens":30,"cache_read_input_tokens":0,"cache_creation_input_tokens":1000}`))
				return
			}
			// Every arm repeats missing-arg calls until BranchMaxSteps (6) is exhausted.
			callID := "toolu_rep_" + strings.ReplaceAll(reqID, "-", "_")
			fmt.Fprint(w, stage1NativeResponse("tool_use",
				fmt.Sprintf(`[{"type":"tool_use","id":%q,"name":"read_file","input":{}}]`, callID),
				`{"input_tokens":2,"output_tokens":20,"cache_read_input_tokens":1000,"cache_creation_input_tokens":40}`))
		})
		h.writeApproval(t, h.approval)
		h.passPreflight(t)

		dir, err := h.c.run(context.Background(), h.corpus)
		if !errors.Is(err, ErrHaikuCanaryChainFailed) || dir == "" {
			t.Fatalf("expected ErrHaikuCanaryChainFailed (no arm reached normal_text_reply), got err=%v dir=%s", err, dir)
		}
		var report HaikuCanaryReport
		raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
		if err != nil || json.Unmarshal(raw, &report) != nil {
			t.Fatalf("read report: err=%v", err)
		}
		if report.RunReport.ProxyHalted || report.RunReport.RunStatus != RunStatusCompleted {
			t.Fatalf("step exhaustion on L2 schema errors must not halt run: status=%s halted=%v", report.RunReport.RunStatus, report.RunReport.ProxyHalted)
		}
		for _, armName := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
			a := report.RunReport.Tasks[0].Arms[armName]
			if a.StopReason != "max_branch_steps_reached" || a.InfraIncomplete || a.OutcomeCategory != OutcomeVerifierFailed || a.VerifierPassed || a.Requests != 6 || len(a.MutatedFiles) != 0 {
				t.Fatalf("arm %s step exhaustion violated ITT contract: %+v", armName, a)
			}
			if a.ToolArgSchemaErrors[ToolArgSchemaMissingRequired] != 6 {
				t.Fatalf("arm %s expected 6 missing-arg schema errors, got %+v", armName, a.ToolArgSchemaErrors)
			}
		}
	})

	t.Run("direct_tool_runtime_zero_side_effects_and_strict_openai_preserved", func(t *testing.T) {
		ws := t.TempDir()
		home := t.TempDir()
		orig := "original-content\n"
		if err := os.WriteFile(filepath.Join(ws, "target.py"), []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		rt := NewIsolatedToolRuntime(ArmInjectHint, ws, home, nil, map[string]string{"TZ": "UTC"}, []HistoricalPrecedent{
			{LocatorRef: "prec#1@1", SessionID: "prec", Body: "body", Summary: "sum", ErrorClass: "ValueError"},
		})

		cases := []struct {
			name string
			call ToolCall
			want string
		}{
			{"write_extra_key", ToolCall{ID: "c1", Name: "write_file", Args: json.RawMessage(`{"path":"target.py","content":"HACKED","mode":"0777"}`)}, ToolArgSchemaUnexpectedKey},
			{"edit_missing_req", ToolCall{ID: "c2", Name: "edit_file", Args: json.RawMessage(`{"path":"target.py","old_str":"original"}`)}, ToolArgSchemaMissingRequired},
			{"bash_wrong_type", ToolCall{ID: "c3", Name: "bash", Args: json.RawMessage(`{"command":123}`)}, ToolArgSchemaWrongType},
			{"read_missing_req", ToolCall{ID: "c4", Name: "read_file", Args: json.RawMessage(`{}`)}, ToolArgSchemaMissingRequired},
			{"recall_wrong_type", ToolCall{ID: "c5", Name: "recall", Args: json.RawMessage(`{"query":null}`)}, ToolArgSchemaWrongType},
			{"precedent_missing_req", ToolCall{ID: "c6", Name: "read_precedent", Args: json.RawMessage(`{}`)}, ToolArgSchemaMissingRequired},
			{"non_object_defensive", ToolCall{ID: "c7", Name: "bash", Args: json.RawMessage(`[]`)}, ToolArgSchemaInvalidObject},
		}
		for _, tc := range cases {
			res := rt.Execute(context.Background(), tc.call)
			if res.OK || res.Infrastructure || res.Disposition != ToolDispositionUnsupportedCapability || res.SchemaErrorCode != tc.want || res.CallID != tc.call.ID {
				t.Fatalf("%s: unexpected result: %+v", tc.name, res)
			}
			if strings.Contains(res.Output, "HACKED") || strings.Contains(res.Output, "0777") {
				t.Fatalf("%s: ToolResult leaked untrusted argument value: %s", tc.name, res.Output)
			}
		}
		// Verify zero file mutation and zero exposure audit side effects.
		got, err := os.ReadFile(filepath.Join(ws, "target.py"))
		if err != nil || string(got) != orig || len(rt.MutatedFiles) != 0 || len(rt.ExposureLog) != 0 {
			t.Fatalf("side effect detected: file=%q mutated=%v exposure=%v", string(got), rt.MutatedFiles, rt.ExposureLog)
		}
		// Legitimate write_file whose string content mentions "reasoning" MUST still pass L1 + L2 + L3.
		validRes := rt.Execute(context.Background(), ToolCall{
			ID: "c8", Name: "write_file",
			Args: json.RawMessage(`{"path":"note.json","content":"{\"reasoning\":\"literal file content\"}"}`),
		})
		if !validRes.OK || validRes.Disposition != ToolDispositionOK {
			t.Fatalf("legitimate file write containing literal reasoning text failed: %+v", validRes)
		}
		// Historical TOOL_ARGS_INVALID remains recognized for ledger backward compatibility.
		if !isKnownHaikuContentFault(HaikuFaultToolArgsInvalid) {
			t.Fatal("historical TOOL_ARGS_INVALID must remain recognized in knownHaikuContentFaults")
		}
		// Non-Haiku callers of validateOpenAIToolCall MUST retain strict schema rejection unchanged.
		schemas := openAIToolSchemas(StandardOpenAITools(nil))
		for _, strictBad := range []ToolCall{
			{ID: "s1", Name: "bash", Args: json.RawMessage(`{}`)},
			{ID: "s2", Name: "read_file", Args: json.RawMessage(`{"path":"target.py","offset":"1"}`)},
			{ID: "s3", Name: "bash", Args: json.RawMessage(`{"command":1}`)},
		} {
			if err := validateOpenAIToolCall(strictBad, schemas[strictBad.Name]); !errors.Is(err, ErrProtocolViolation) {
				t.Fatalf("validateOpenAIToolCall was unexpectedly relaxed for %+v: err=%v", strictBad, err)
			}
		}
	})
}
