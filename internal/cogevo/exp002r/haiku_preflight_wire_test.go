package exp002r

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// haikuWireFixtureResponse builds a native Messages body with the given
// content blocks and usage. usage == "" omits the usage object entirely.
func haikuWireFixtureResponse(model, stop, content, usage string) []byte {
	if usage == "" {
		return []byte(fmt.Sprintf(`{"type":"message","role":"assistant","model":%q,"stop_reason":%q,"content":%s}`,
			model, stop, content))
	}
	return []byte(fmt.Sprintf(`{"type":"message","role":"assistant","model":%q,"stop_reason":%q,"content":%s,"usage":%s}`,
		model, stop, content, usage))
}

const (
	haikuWireToolUse = `{"type":"tool_use","id":"toolu_01abc","name":"read_file","input":{"path":"PREFLIGHT.txt"}}`
	haikuWireText    = `{"type":"text","text":"DONE"}`
	haikuWireUsage   = `{"input_tokens":12,"output_tokens":3,"cache_read_input_tokens":0,"cache_creation_input_tokens":4}`
)

func haikuWireTop(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	obj, err := parseObject(raw)
	if err != nil {
		t.Fatalf("request is not one JSON object: %v", err)
	}
	return obj
}

func TestHaikuWireRequestOneFrozenShape(t *testing.T) {
	body, err := haikuRequest("")
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > haikuRequest1MaxBytes {
		t.Fatalf("request 1 is %d bytes, cap %d", len(body), haikuRequest1MaxBytes)
	}
	obj := haikuWireTop(t, body)
	want := []string{"model", "max_tokens", "stream", "thinking", "system", "messages", "tools"}
	if len(obj) != len(want) {
		t.Fatalf("top-level fields = %v, want exactly %v", obj, want)
	}
	for _, key := range want {
		if _, ok := obj[key]; !ok {
			t.Fatalf("missing top-level field %q", key)
		}
	}
	if string(obj["model"]) != `"`+haikuPreflightModel+`"` {
		t.Fatalf("model = %s", obj["model"])
	}
	if string(obj["max_tokens"]) != fmt.Sprint(haikuPreflightMaxOutput) {
		t.Fatalf("max_tokens = %s", obj["max_tokens"])
	}
	if string(obj["stream"]) != "false" {
		t.Fatalf("stream = %s", obj["stream"])
	}
	thinking := haikuWireTop(t, obj["thinking"])
	if len(thinking) != 1 || string(thinking["type"]) != `"disabled"` {
		t.Fatalf("thinking = %s", obj["thinking"])
	}
	for _, banned := range []string{"temperature", "top_p", "top_k", "effort", "reasoning_effort", "cache_control", "metadata"} {
		if strings.Contains(string(body), `"`+banned+`"`) {
			t.Fatalf("request contains forbidden marker %q", banned)
		}
	}
	if haikuPreflightRoute != "/v1/messages" {
		t.Fatalf("route = %q", haikuPreflightRoute)
	}

	var messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(obj["messages"], &messages); err != nil || len(messages) != 1 {
		t.Fatalf("messages = %s (%v)", obj["messages"], err)
	}
	if messages[0].Role != "user" || messages[0].Content != preflightUserPrompt {
		t.Fatalf("request 1 message = %+v", messages[0])
	}

	var tools []struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"input_schema"`
	}
	if err := json.Unmarshal(obj["tools"], &tools); err != nil || len(tools) != 1 {
		t.Fatalf("tools = %s (%v)", obj["tools"], err)
	}
	if tools[0].Name != preflightTool || tools[0].Description == "" {
		t.Fatalf("tool = %+v", tools[0])
	}
	required, _ := tools[0].InputSchema["required"].([]any)
	if len(required) != 1 || required[0] != "path" {
		t.Fatalf("tool required = %v", tools[0].InputSchema["required"])
	}

	again, err := haikuRequest("")
	if err != nil || string(again) != string(body) {
		t.Fatalf("request bytes are not deterministic: %v", err)
	}
}

func TestHaikuWireRequestTwoIsCanonicalExtension(t *testing.T) {
	first, err := haikuRequest("")
	if err != nil {
		t.Fatal(err)
	}
	second, err := haikuRequest("toolu_01abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(second) > haikuRequest2MaxBytes {
		t.Fatalf("request 2 is %d bytes, cap %d", len(second), haikuRequest2MaxBytes)
	}
	o1, o2 := haikuWireTop(t, first), haikuWireTop(t, second)
	if len(o1) != len(o2) {
		t.Fatalf("request 2 changed the top-level field set")
	}
	for key, value := range o1 {
		if key == "messages" {
			continue
		}
		if string(value) != string(o2[key]) {
			t.Fatalf("request 2 changed field %q", key)
		}
	}

	var m1, m2 []json.RawMessage
	if err := json.Unmarshal(o1["messages"], &m1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(o2["messages"], &m2); err != nil {
		t.Fatal(err)
	}
	if len(m2) != len(m1)+2 || string(m1[0]) != string(m2[0]) {
		t.Fatalf("request 2 must append exactly two messages")
	}
	var assistant struct {
		Role    string `json:"role"`
		Content []struct {
			Type  string            `json:"type"`
			ID    string            `json:"id"`
			Name  string            `json:"name"`
			Input map[string]string `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(m2[1], &assistant); err != nil || assistant.Role != "assistant" || len(assistant.Content) != 1 {
		t.Fatalf("assistant turn = %s (%v)", m2[1], err)
	}
	call := assistant.Content[0]
	if call.Type != "tool_use" || call.ID != "toolu_01abc" || call.Name != preflightTool || len(call.Input) != 1 || call.Input["path"] != haikuPreflightToolPath {
		t.Fatalf("assistant tool use = %+v", call)
	}
	var result struct {
		Role    string `json:"role"`
		Content []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
			Content   string `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(m2[2], &result); err != nil || result.Role != "user" || len(result.Content) != 1 {
		t.Fatalf("tool result turn = %s (%v)", m2[2], err)
	}
	if r := result.Content[0]; r.Type != "tool_result" || r.ToolUseID != "toolu_01abc" || r.Content != preflightToolResult {
		t.Fatalf("tool result = %+v", r)
	}
}

func TestHaikuWireRequestRejectsUnsafeToolID(t *testing.T) {
	for _, id := range []string{"bad id", "a\nb", "a\tb", "路径", strings.Repeat("a", 129)} {
		if _, err := haikuRequest(id); err == nil {
			t.Fatalf("accepted unsafe tool id %q", id)
		}
	}
}

func TestHaikuWireResponseSuccess(t *testing.T) {
	t.Run("request1 alias", func(t *testing.T) {
		raw := haikuWireFixtureResponse(haikuPreflightModel, "tool_use",
			`[{"type":"text","text":"  "},`+haikuWireToolUse+`]`, haikuWireUsage)
		model, callID, usage, check := haikuResponse(raw, 1, haikuPreflightModel)
		if check != haikuCheckOK || model != haikuPreflightModel || callID != "toolu_01abc" {
			t.Fatalf("model=%q callID=%q check=%q", model, callID, check)
		}
		if usage == nil || usage.Input == nil || *usage.Input != 12 || usage.Output == nil || *usage.Output != 3 {
			t.Fatalf("usage = %+v", usage)
		}
		if usage.CacheRead == nil || *usage.CacheRead != 0 {
			t.Fatalf("explicit zero cache read must stay a zero pointer: %+v", usage.CacheRead)
		}
		if usage.CacheWrite == nil || *usage.CacheWrite != 4 {
			t.Fatalf("cache write = %+v", usage.CacheWrite)
		}
	})
	t.Run("request1 canonical", func(t *testing.T) {
		raw := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, haikuWireUsage)
		model, _, _, check := haikuResponse(raw, 1, haikuCanonicalModel)
		if check != haikuCheckOK || model != haikuCanonicalModel {
			t.Fatalf("model=%q check=%q", model, check)
		}
	})
	t.Run("request2", func(t *testing.T) {
		raw := haikuWireFixtureResponse(haikuCanonicalModel, "end_turn", `[`+haikuWireText+`]`, haikuWireUsage)
		model, callID, usage, check := haikuResponse(raw, 2, haikuCanonicalModel)
		if check != haikuCheckOK || callID != "" || model != haikuCanonicalModel || usage == nil {
			t.Fatalf("model=%q callID=%q usage=%+v check=%q", model, callID, usage, check)
		}
	})
	t.Run("request2 multiple text blocks", func(t *testing.T) {
		raw := haikuWireFixtureResponse(haikuCanonicalModel, "end_turn",
			`[{"type":"text","text":"DO"},{"type":"text","text":"NE"}]`, haikuWireUsage)
		if _, _, _, check := haikuResponse(raw, 2, haikuCanonicalModel); check != haikuCheckOK {
			t.Fatalf("check=%q", check)
		}
	})
	// Cache buckets are mandatory so a PASS proves Stage 1 metering; omitted
	// buckets stay unknown (nil), never zero, in the stop evidence.
	t.Run("omitted cache counters stop", func(t *testing.T) {
		raw := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1,"output_tokens":0}`)
		_, _, usage, check := haikuResponse(raw, 1, haikuCanonicalModel)
		if check != haikuCheckUsage || usage == nil || usage.CacheRead != nil || usage.CacheWrite != nil {
			t.Fatalf("usage=%+v check=%q", usage, check)
		}
		if usage.Output == nil || *usage.Output != 0 {
			t.Fatalf("zero output must be preserved: %+v", usage.Output)
		}
	})
	t.Run("native usage metadata and cache breakdown", func(t *testing.T) {
		for _, tc := range []struct {
			split int
			want  string
		}{{5, haikuCheckOK}, {4, haikuCheckUsage}} {
			usage := fmt.Sprintf(`{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":0},"service_tier":"standard","inference_geo":"global"}`, tc.split)
			_, _, observed, check := haikuResponse(haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, usage), 1, haikuCanonicalModel)
			if check != tc.want || observed == nil || observed.CacheWrite == nil || *observed.CacheWrite != 5 {
				t.Fatalf("split=%d check=%q usage=%+v", tc.split, check, observed)
			}
		}
	})
}

func TestHaikuWireResponseRequestOneFaults(t *testing.T) {
	good := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, haikuWireUsage)
	cases := []struct {
		name  string
		raw   []byte
		check string
	}{
		{"not json", []byte(`{`), haikuCheckJSON},
		{"duplicate key", []byte(`{"type":"message","type":"message"}`), haikuCheckJSON},
		{"error envelope", []byte(`{"error":{"type":"api_error"}}`), haikuCheckErrorEnvelope},
		{"missing type", []byte(strings.Replace(string(good), `"type":"message",`, "", 1)), haikuCheckType},
		{"wrong type", []byte(strings.Replace(string(good), `"type":"message"`, `"type":"error"`, 1)), haikuCheckType},
		{"wrong role", []byte(strings.Replace(string(good), `"role":"assistant"`, `"role":"user"`, 1)), haikuCheckRole},
		{"wrong model", []byte(strings.Replace(string(good), `"model":"`+haikuCanonicalModel+`"`, `"model":"claude-other"`, 1)), haikuCheckModel},
		{"wrong stop", []byte(strings.Replace(string(good), `"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`, 1)), haikuCheckStop},
		{"nonblank first text", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[{"type":"text","text":"hello"},`+haikuWireToolUse+`]`, haikuWireUsage), haikuCheckTextNotBlank},
		{"no tool call", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[]`, haikuWireUsage), haikuCheckToolCount},
		{"two tool calls", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`,`+haikuWireToolUse+`]`, haikuWireUsage), haikuCheckToolCount},
		{"wrong tool name", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"tool_use","id":"toolu_1","name":"bash","input":{"path":"PREFLIGHT.txt"}}]`, haikuWireUsage), haikuCheckToolName},
		{"wrong path", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"OTHER.txt"}}]`, haikuWireUsage), haikuCheckToolInput},
		{"extra input key", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"PREFLIGHT.txt","x":1}}]`, haikuWireUsage), haikuCheckToolInput},
		{"unsafe tool id", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"tool_use","id":"bad id","name":"read_file","input":{"path":"PREFLIGHT.txt"}}]`, haikuWireUsage), haikuCheckToolID},
		{"private thinking block", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"thinking","thinking":"secret"},`+haikuWireToolUse+`]`, haikuWireUsage), haikuCheckPrivate},
		{"private field on block", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use",
			`[{"type":"tool_use","id":"toolu_1","name":"read_file","input":{"path":"PREFLIGHT.txt"},"reasoning_content":"x"}]`, haikuWireUsage), haikuCheckPrivate},
		{"private top-level field", []byte(strings.Replace(string(good), `"content"`, `"reasoning":"x","content"`, 1)), haikuCheckPrivate},
		{"unknown block type", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[{"type":"mystery"}]`, haikuWireUsage), haikuCheckContent},
		{"missing usage", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, ""), haikuCheckUsage},
		{"missing input", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"output_tokens":1}`), haikuCheckUsage},
		{"missing output", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1}`), haikuCheckUsage},
		{"string counter", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1,"output_tokens":"3"}`), haikuCheckUsage},
		{"negative counter", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1,"output_tokens":-1}`), haikuCheckUsage},
		{"malformed optional counter", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1,"output_tokens":1,"cache_read_input_tokens":"0"}`), haikuCheckUsage},
		{"unknown usage counter", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
			`{"input_tokens":1,"output_tokens":1,"mystery_tokens":5}`), haikuCheckUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model, callID, _, check := haikuResponse(tc.raw, 1, haikuCanonicalModel)
			if check != tc.check {
				t.Fatalf("check = %q, want %q", check, tc.check)
			}
			if tc.check != haikuCheckOK && (model != "" || callID != "") {
				t.Fatalf("fault projected model=%q callID=%q", model, callID)
			}
		})
	}
}

func TestHaikuWireResponseRejectsUnapprovedExpectedModel(t *testing.T) {
	raw := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, haikuWireUsage)
	for _, expected := range []string{"claude-other", "claude-opus-4"} {
		model, callID, _, check := haikuResponse(raw, 1, expected)
		if check != haikuCheckExpectedModel || model != "" || callID != "" {
			t.Fatalf("expected %q: model=%q callID=%q check=%q", expected, model, callID, check)
		}
	}
	// The alias is approved but is a different spelling than the response, so
	// the chosen-before-dial exact identity must still fail closed.
	model, callID, _, check := haikuResponse(raw, 1, haikuPreflightModel)
	if check != haikuCheckModel || model != "" || callID != "" {
		t.Fatalf("alias/canonical drift: model=%q callID=%q check=%q", model, callID, check)
	}
}

func TestHaikuWireResponseRequestTwoFaults(t *testing.T) {
	cases := []struct {
		name  string
		raw   []byte
		check string
	}{
		{"tool call present", haikuWireFixtureResponse(haikuCanonicalModel, "end_turn", `[`+haikuWireToolUse+`]`, haikuWireUsage), haikuCheckUnexpectedToolUse},
		{"blank text", haikuWireFixtureResponse(haikuCanonicalModel, "end_turn", `[{"type":"text","text":"  "}]`, haikuWireUsage), haikuCheckFinalText},
		{"no content", haikuWireFixtureResponse(haikuCanonicalModel, "end_turn", `[]`, haikuWireUsage), haikuCheckFinalText},
		{"wrong stop", haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireText+`]`, haikuWireUsage), haikuCheckStop},
		{"private block", haikuWireFixtureResponse(haikuCanonicalModel, "end_turn", `[{"type":"redacted_thinking","data":"x"},`+haikuWireText+`]`, haikuWireUsage), haikuCheckPrivate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model, callID, _, check := haikuResponse(tc.raw, 2, haikuCanonicalModel)
			if check != tc.check {
				t.Fatalf("check = %q, want %q", check, tc.check)
			}
			if model != "" || callID != "" {
				t.Fatalf("fault projected model=%q callID=%q", model, callID)
			}
		})
	}
}

func TestHaikuWireResponseRejectsBadRequestIndex(t *testing.T) {
	raw := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`, haikuWireUsage)
	for _, index := range []int{0, 3, -1} {
		if _, _, _, check := haikuResponse(raw, index, haikuCanonicalModel); check != haikuCheckRequestIndex {
			t.Fatalf("index %d: check = %q", index, check)
		}
	}
}

func TestHaikuWireUsageProjection(t *testing.T) {
	t.Run("error body partial", func(t *testing.T) {
		usage := haikuUsage([]byte(`{"error":{"type":"api_error"},"usage":{"input_tokens":5,"output_tokens":0}}`))
		if usage == nil || usage.Input == nil || *usage.Input != 5 {
			t.Fatalf("usage = %+v", usage)
		}
		if usage.Output == nil || *usage.Output != 0 {
			t.Fatalf("zero output = %+v", usage.Output)
		}
		if usage.CacheRead != nil || usage.CacheWrite != nil {
			t.Fatalf("absent counters must stay nil: %+v", usage)
		}
	})
	t.Run("no usage", func(t *testing.T) {
		if usage := haikuUsage([]byte(`{"type":"error"}`)); usage != nil {
			t.Fatalf("usage = %+v", usage)
		}
	})
	t.Run("malformed input keeps output", func(t *testing.T) {
		usage := haikuUsage([]byte(`{"usage":{"input_tokens":"5","output_tokens":7}}`))
		if usage == nil || usage.Input != nil || usage.Output == nil || *usage.Output != 7 {
			t.Fatalf("usage = %+v", usage)
		}
	})
	t.Run("not json", func(t *testing.T) {
		if usage := haikuUsage([]byte(`{`)); usage != nil {
			t.Fatalf("usage = %+v", usage)
		}
	})
	t.Run("negative", func(t *testing.T) {
		usage := haikuUsage([]byte(`{"usage":{"input_tokens":-1,"output_tokens":2}}`))
		if usage == nil || usage.Input != nil || usage.Output == nil || *usage.Output != 2 {
			t.Fatalf("usage = %+v", usage)
		}
	})
}

// Omitted and malformed cache buckets both stop a successful response; an
// omitted bucket is recorded as unknown (nil), never as zero. A 1h cache
// write, which the 5m local tariff cannot price, also stops.
func TestHaikuWireUsageCacheBucketsMandatory(t *testing.T) {
	omitted := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
		`{"input_tokens":1,"output_tokens":1}`)
	if _, _, usage, check := haikuResponse(omitted, 1, haikuCanonicalModel); check != haikuCheckUsage || usage == nil || usage.CacheRead != nil {
		t.Fatalf("omitted: usage=%+v check=%q", usage, check)
	}
	longTTL := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
		`{"input_tokens":1,"output_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}}`)
	if _, _, _, check := haikuResponse(longTTL, 1, haikuCanonicalModel); check != haikuCheckUsage {
		t.Fatalf("1h cache write: check=%q", check)
	}
	malformed := haikuWireFixtureResponse(haikuCanonicalModel, "tool_use", `[`+haikuWireToolUse+`]`,
		`{"input_tokens":1,"output_tokens":1,"cache_creation_input_tokens":null}`)
	if _, _, usage, check := haikuResponse(malformed, 1, haikuCanonicalModel); check != haikuCheckUsage || usage == nil {
		t.Fatalf("malformed: usage=%+v check=%q", usage, check)
	}
}
