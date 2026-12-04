package exp002r

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	deepseekPreflightModel          = "combo/deepseek-v4.1-flash"
	deepseekPreflightRoute          = "/v1/chat/completions"
	deepseekPreflightMaxOutput      = 256
	deepseekStage1MaxOutput         = 2048
	deepseekPreflightMaxReq1Bytes   = 2048
	deepseekPreflightMaxReq2Bytes   = 8192
	deepseekPreflightApprovalSchema = "exp002r-deepseek-preflight-approval-v1"
	deepseekPreflightStateDir       = ".lumen-exp002r-deepseek-preflight"
	deepseekStage1ApprovalSchema    = "exp002r-deepseek-stage1-approval-v1"
	deepseekStage1StateDir          = ".lumen-exp002r-deepseek-stage1"
	deepseekFixtureMeter            = "deepseek-openai-tls-fixture-v1"
	deepseekLiveMeter               = "deepseek-openai-live-v1"
	deepseekFixtureMode             = "offline_deepseek_openai_tls_fixture"
	deepseekLiveMode                = "live_deepseek_openai_owner_approved"
	deepseekStage1Seed              = 20261203
	deepseekCatalogInputUSDPer1M    = 0.28
	deepseekCatalogOutputUSDPer1M   = 0.42
)

var (
	errDeepSeekContent = errors.New("DEEPSEEK_CONTENT_PROTOCOL_INVALID")
)

func isDeepSeekOpenAIMeter(version string) bool {
	return version == deepseekFixtureMeter || version == deepseekLiveMeter
}

func deepseekModelApproved(model string) bool {
	return model == deepseekPreflightModel || model == FixedModelID
}

// DeepSeekPreflightUsage records parsed DeepSeek/OpenAI usage counts without
// ever inventing zero for an omitted cache field.
type DeepSeekPreflightUsage struct {
	Prompt              int64  `json:"prompt_tokens"`
	Completion          int64  `json:"completion_tokens"`
	Total               int64  `json:"total_tokens"`
	Cached              *int64 `json:"cached_tokens,omitempty"`
	CacheMiss           *int64 `json:"cache_miss_tokens,omitempty"`
	Reasoning           *int64 `json:"reasoning_tokens,omitempty"`
	CacheCounterPresent bool   `json:"cache_counter_present"`
}

type deepseekPreflightApproval struct {
	Schema                  string    `json:"schema"`
	AuthorizationID         string    `json:"authorization_id"`
	RiskAcceptance          string    `json:"risk_acceptance"`
	ExecutableSHA256        string    `json:"executable_sha256"`
	Endpoint                string    `json:"endpoint"`
	ExpectedResponseModel   string    `json:"expected_response_model"`
	IssuedAt                time.Time `json:"issued_at"`
	ExpiresAt               time.Time `json:"expires_at"`
	ReserveUSDCents         [2]int64  `json:"reserve_usd_cents"`
	BudgetUSDCents          int64     `json:"budget_usd_cents"`
	ObservedInputStopTokens [2]int64  `json:"observed_input_stop_tokens"`
}

type deepseekPreflightReceipt struct {
	RequestID            string                   `json:"request_id"`
	ObservedAtUTC        time.Time                `json:"observed_at_utc"`
	HTTPStatus           int                      `json:"http_status,omitempty"`
	ReportedModel        string                   `json:"reported_model,omitempty"`
	FinishReason         string                   `json:"finish_reason,omitempty"`
	ToolCallCount        int                      `json:"tool_call_count,omitempty"`
	ResponseMetadata     map[string]string        `json:"response_metadata,omitempty"`
	Usage                *DeepSeekPreflightUsage  `json:"usage,omitempty"`
	UsageKeys            []string                 `json:"usage_keys,omitempty"`
	UsageFaults          []string                 `json:"usage_faults,omitempty"`
	ContentFaults        []string                 `json:"content_faults,omitempty"`
	StrippedHiddenFields []PreflightStrippedField `json:"stripped_hidden_fields,omitempty"`
	ActualCostStatus     string                   `json:"actual_cost_status"`
	Check                string                   `json:"check"`
}

type deepseekStage1Approval struct {
	Schema                   string    `json:"schema"`
	AuthorizationID          string    `json:"authorization_id"`
	RiskAcceptance           string    `json:"risk_acceptance"`
	ExecutableSHA256         string    `json:"executable_sha256"`
	Endpoint                 string    `json:"endpoint"`
	ExpectedResponseModel    string    `json:"expected_response_model"`
	CorpusManifestSHA256     string    `json:"corpus_manifest_sha256"`
	PreflightAuthorizationID string    `json:"preflight_authorization_id"`
	IssuedAt                 time.Time `json:"issued_at"`
	ExpiresAt                time.Time `json:"expires_at"`
	MaxRequests              int       `json:"max_requests"`
	MaxTokens                int64     `json:"max_tokens"`
	MaxTokensPerBranch       int64     `json:"max_tokens_per_branch"`
	MaxCostUSD               float64   `json:"max_cost_usd"`
	WorstCaseInputUSDPer1M   float64   `json:"worst_case_input_usd_per_1m"`
	WorstCaseOutputUSDPer1M  float64   `json:"worst_case_output_usd_per_1m"`
}

// buildDeepSeekPreflightRequest uses the exact same BuildOpenAIChatRequest
// builder as Stage 1 so wire fields stay 100% unified.
func buildDeepSeekPreflightRequest(toolCallID, assistantText string) ([]byte, error) {
	cfg := ModelConfig{
		Model:           deepseekPreflightModel,
		Temperature:     0,
		Thinking:        ThinkingDisabled,
		MaxOutputTokens: deepseekPreflightMaxOutput,
	}
	msgs := []ObservableMessage{
		{Seq: 1, Role: "system", Content: preflightSystemPrompt},
		{Seq: 2, Role: "user", Content: preflightUserPrompt},
	}
	limit := deepseekPreflightMaxReq1Bytes
	if toolCallID != "" {
		if !toolCallIDPattern.MatchString(toolCallID) {
			return nil, ErrPreflightRequestBytesRefused
		}
		msgs = append(msgs,
			ObservableMessage{
				Seq:     3,
				Role:    "assistant",
				Content: assistantText,
				ToolCalls: []ToolCall{{
					ID:   toolCallID,
					Name: preflightTool,
					Args: json.RawMessage(`{"path":"PREFLIGHT.txt"}`),
				}},
			},
			ObservableMessage{
				Seq:        4,
				Role:       "tool",
				ToolCallID: toolCallID,
				ToolName:   preflightTool,
				Content:    preflightToolResult,
			},
		)
		limit = deepseekPreflightMaxReq2Bytes
	}
	payload, err := BuildOpenAIChatRequest(cfg, msgs, []string{preflightTool})
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil || len(body) > limit {
		return nil, ErrPreflightRequestBytesRefused
	}
	return body, nil
}

// buildStage1DeepSeekRequest enforces the frozen Stage 1 OpenAI wire contract
// (temperature:0, thinking:{"type":"disabled"}, stream:false, max_tokens<=2048,
// valid complete observable history) and returns canonical bytes + bounds.
func buildStage1DeepSeekRequest(raw []byte, meter MeterContract) ([]byte, TokenBounds, error) {
	canonical, bound, err := meter.request(raw)
	if err != nil {
		return nil, TokenBounds{}, err
	}
	var in OpenAIChatRequest
	if json.Unmarshal(raw, &in) != nil || in.MaxTokens > deepseekStage1MaxOutput ||
		in.Thinking.Type != ThinkingDisabled || in.Stream || in.Temperature == nil || *in.Temperature != 0 {
		return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
	}
	var history []ObservableMessage
	for _, m := range in.Messages {
		obs := ObservableMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, ToolName: m.Name}
		for _, tc := range m.ToolCalls {
			if tc.Type != "function" {
				return nil, TokenBounds{}, ErrProtocolViolation
			}
			obs.ToolCalls = append(obs.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)})
		}
		history = append(history, obs)
	}
	defs := StandardOpenAITools(nil)
	if err := validateCompleteObservableHistory(history, openAIToolSchemas(defs)); err != nil {
		return nil, TokenBounds{}, err
	}
	if len(history) < 2 || history[0].Role != "system" || history[1].Role != "user" {
		return nil, TokenBounds{}, ErrProtocolViolation
	}
	return canonical, bound, nil
}

func stage1DeepSeekSampleRequest() ([]byte, error) {
	payload, err := BuildOpenAIChatRequest(
		Stage1DeepSeekModelConfig(),
		[]ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "Stage 1 binary precheck synthetic probe."},
		},
		StandardToolNames(),
	)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	meter := MeterContract{
		Version: deepseekLiveMeter,
		Model:   deepseekPreflightModel,
		Route:   deepseekPreflightRoute,
	}
	body, _, err := buildStage1DeepSeekRequest(raw, meter)
	return body, err
}

func parseStage1DeepSeekEndpoint(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Hostname() == "" ||
		endpoint.Path != deepseekPreflightRoute || endpoint.RawPath != "" ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || strings.Contains(raw, "#") ||
		endpoint.Port() == strconv.Itoa(LocalGatewayPort) {
		return nil, ErrUntrustedUpstream
	}
	return endpoint, nil
}

// parseDeepSeekUsageStrict validates DeepSeek / OpenAI Chat Completions usage.
// It supports both prompt_tokens_details.cached_tokens and DeepSeek native
// prompt_cache_hit_tokens / prompt_cache_miss_tokens, checks full consistency,
// and never double-counts or fabricates cache counters.
func parseDeepSeekUsageStrict(raw json.RawMessage) (*DeepSeekPreflightUsage, *ProviderUsage, []string, []string) {
	obj, err := parseObject(raw)
	if err != nil {
		return nil, nil, nil, []string{"usage_not_object"}
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var faults []string
	var (
		prompt, completion, total                      int64
		hasPrompt, hasComp, hasTotal                   bool
		topCached, hitTokens, missTokens, detailCached *int64
		reasoningTokens                                *int64
	)

	addFault := func(code string) {
		if !slices.Contains(faults, code) {
			faults = append(faults, code)
		}
	}

	for key, val := range obj {
		switch key {
		case "prompt_tokens":
			if n, ok := nonNegInt(val); ok {
				prompt, hasPrompt = n, true
			} else {
				addFault("prompt_tokens_invalid")
			}
		case "completion_tokens":
			if n, ok := nonNegInt(val); ok {
				completion, hasComp = n, true
			} else {
				addFault("completion_tokens_invalid")
			}
		case "total_tokens":
			if n, ok := nonNegInt(val); ok {
				total, hasTotal = n, true
			} else {
				addFault("total_tokens_invalid")
			}
		case "cached_tokens":
			if n, ok := nonNegInt(val); ok {
				v := n
				topCached = &v
			} else {
				addFault("cached_tokens_invalid")
			}
		case "prompt_cache_hit_tokens":
			if n, ok := nonNegInt(val); ok {
				v := n
				hitTokens = &v
			} else {
				addFault("prompt_cache_hit_tokens_invalid")
			}
		case "prompt_cache_miss_tokens":
			if n, ok := nonNegInt(val); ok {
				v := n
				missTokens = &v
			} else {
				addFault("prompt_cache_miss_tokens_invalid")
			}
		case "prompt_tokens_details":
			if bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
				continue
			}
			det, derr := parseObject(val)
			if derr != nil {
				addFault("prompt_tokens_details_invalid")
				continue
			}
			for dk, dv := range det {
				switch dk {
				case "cached_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if n, ok := nonNegInt(dv); ok {
						v := n
						detailCached = &v
					} else {
						addFault("prompt_tokens_details_cached_invalid")
					}
				case "text_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if _, ok := nonNegInt(dv); !ok {
						addFault("prompt_tokens_details_text_invalid")
					}
				case "audio_tokens", "cache_creation_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if n, ok := nonNegInt(dv); !ok || n != 0 {
						addFault("prompt_tokens_details_nonzero_extra")
					}
				default:
					addFault("prompt_tokens_details_unknown_key")
				}
			}
		case "completion_tokens_details":
			if bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
				continue
			}
			det, derr := parseObject(val)
			if derr != nil {
				addFault("completion_tokens_details_invalid")
				continue
			}
			for dk, dv := range det {
				switch dk {
				case "reasoning_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if n, ok := nonNegInt(dv); ok {
						v := n
						reasoningTokens = &v
					} else {
						addFault("completion_tokens_details_reasoning_invalid")
					}
				case "text_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if _, ok := nonNegInt(dv); !ok {
						addFault("completion_tokens_details_text_invalid")
					}
				case "audio_tokens", "accepted_prediction_tokens", "rejected_prediction_tokens":
					if bytes.Equal(bytes.TrimSpace(dv), []byte("null")) {
						continue
					}
					if n, ok := nonNegInt(dv); !ok || n != 0 {
						addFault("completion_tokens_details_nonzero_extra")
					}
				default:
					addFault("completion_tokens_details_unknown_key")
				}
			}
		default:
			addFault("unknown_usage_key")
		}
	}

	if !hasPrompt {
		addFault("prompt_tokens_missing")
	}
	if !hasComp {
		addFault("completion_tokens_missing")
	}

	// Reconcile cache aliases without double-counting or inventing zeros.
	var resolvedCached *int64
	checkCacheAlias := func(cand *int64) {
		if cand == nil {
			return
		}
		if resolvedCached != nil && *resolvedCached != *cand {
			addFault("cached_tokens_conflict")
			return
		}
		v := *cand
		resolvedCached = &v
	}
	checkCacheAlias(detailCached)
	checkCacheAlias(hitTokens)
	checkCacheAlias(topCached)

	if hasPrompt {
		if resolvedCached != nil && *resolvedCached > prompt {
			addFault("cached_exceeds_prompt")
		}
		if missTokens != nil {
			if *missTokens > prompt {
				addFault("cache_miss_exceeds_prompt")
			}
			if resolvedCached != nil {
				s, ok := checkedAdd(*resolvedCached, *missTokens)
				if !ok || s != prompt {
					addFault("cache_hit_plus_miss_mismatch")
				}
			} else if *missTokens <= prompt {
				v := prompt - *missTokens
				resolvedCached = &v
			}
		}
	}

	if hasComp && reasoningTokens != nil && *reasoningTokens > completion {
		addFault("reasoning_exceeds_completion")
	}

	sumTotal, sumOK := checkedAdd(prompt, completion)
	if hasPrompt && hasComp {
		if !sumOK {
			addFault("total_tokens_overflow")
		} else if hasTotal && total != sumTotal {
			addFault("total_tokens_mismatch")
		}
	}

	if resolvedCached == nil {
		addFault("cache_counter_missing")
	}
	if !hasPrompt || !hasComp || !sumOK {
		return nil, nil, keys, faults
	}

	obs := &DeepSeekPreflightUsage{
		Prompt:              prompt,
		Completion:          completion,
		Total:               sumTotal,
		Cached:              resolvedCached,
		CacheMiss:           missTokens,
		Reasoning:           reasoningTokens,
		CacheCounterPresent: resolvedCached != nil,
	}
	if resolvedCached == nil {
		return obs, nil, keys, faults
	}
	var reasoningVal int64
	if reasoningTokens != nil {
		reasoningVal = *reasoningTokens
	}
	pu := &ProviderUsage{
		Prompt:     prompt,
		Cached:     *resolvedCached,
		Completion: completion,
		Reasoning:  reasoningVal,
		Total:      sumTotal,
	}
	return obs, pu, keys, faults
}

// inspectDeepSeekHiddenFields detects any non-empty hidden reasoning fields
// while ignoring absent, null, or zero-length "" placeholders emitted when
// thinking is disabled. Returns non-empty hidden field names + byte sizes.
func inspectDeepSeekHiddenFields(obj map[string]json.RawMessage) []PreflightStrippedField {
	var found []PreflightStrippedField
	for _, key := range preflightHiddenFieldNames {
		raw, present := obj[key]
		if !present {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
			continue
		}
		found = append(found, PreflightStrippedField{Name: key, Bytes: len(trimmed)})
	}
	return found
}

// projectStage1DeepSeekResponse validates a raw DeepSeek/OpenAI Chat Completions
// response and projects only public observable content + verified usage across
// the admission proxy boundary.
func projectStage1DeepSeekResponse(status int, contentType string, raw []byte, expectedModel, projectedModel, credential string) ([]byte, *ProviderUsage, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil || media != "application/json" {
		return nil, nil, errors.New("DEEPSEEK_RESPONSE_NOT_JSON")
	}
	if credential == "" || bytes.Contains(raw, []byte(credential)) || jsonStringsContain(raw, credential) {
		return nil, nil, errors.New("DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION")
	}
	top, err := parseObject(raw)
	if err != nil {
		return nil, nil, errMeterUsage
	}
	obs, u, _, faults := parseDeepSeekUsageStrict(top["usage"])
	if status != http.StatusOK {
		return nil, u, errors.New("DEEPSEEK_HTTP_BILLING_UNCONFIRMED")
	}
	if len(faults) > 0 || obs == nil || u == nil {
		return nil, u, errMeterUsage
	}
	if obs.Reasoning != nil && *obs.Reasoning != 0 {
		return nil, u, errors.New("DEEPSEEK_THINKING_NOT_DISABLED")
	}
	var respModel string
	if json.Unmarshal(top["model"], &respModel) != nil || respModel != expectedModel {
		return nil, u, errMeterModel
	}
	if errField, ok := top["error"]; ok && !bytes.Equal(bytes.TrimSpace(errField), []byte("null")) {
		return nil, u, ErrProtocolViolation
	}
	if len(inspectDeepSeekHiddenFields(top)) > 0 {
		return nil, u, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
	}
	var rawChoices []json.RawMessage
	if json.Unmarshal(top["choices"], &rawChoices) != nil || len(rawChoices) != 1 {
		return nil, u, errDeepSeekContent
	}
	choiceObj, err := parseObject(rawChoices[0])
	if err != nil {
		return nil, u, errDeepSeekContent
	}
	if len(inspectDeepSeekHiddenFields(choiceObj)) > 0 {
		return nil, u, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
	}
	idx, idxOK := nonNegInt(choiceObj["index"])
	if !idxOK || idx != 0 {
		return nil, u, errDeepSeekContent
	}
	var finish string
	if json.Unmarshal(choiceObj["finish_reason"], &finish) != nil {
		return nil, u, errDeepSeekContent
	}
	msgObj, err := parseObject(choiceObj["message"])
	if err != nil {
		return nil, u, errDeepSeekContent
	}
	if len(inspectDeepSeekHiddenFields(msgObj)) > 0 {
		return nil, u, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
	}
	if fc, ok := msgObj["function_call"]; ok && !bytes.Equal(bytes.TrimSpace(fc), []byte("null")) {
		return nil, u, errDeepSeekContent
	}
	var role string
	if json.Unmarshal(msgObj["role"], &role) != nil || role != "assistant" {
		return nil, u, errDeepSeekContent
	}
	var content string
	if rawContent, ok := msgObj["content"]; ok && !bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
		if json.Unmarshal(rawContent, &content) != nil {
			return nil, u, errDeepSeekContent
		}
	}
	var toolCalls []OpenAIToolCall
	if rawTC, ok := msgObj["tool_calls"]; ok && !bytes.Equal(bytes.TrimSpace(rawTC), []byte("null")) {
		if json.Unmarshal(rawTC, &toolCalls) != nil {
			return nil, u, errDeepSeekContent
		}
	}
	schemas := openAIToolSchemas(StandardOpenAITools(nil))
	seen := make(map[string]bool, len(toolCalls))
	for _, tc := range toolCalls {
		if tc.Type != "function" || seen[tc.ID] {
			return nil, u, errDeepSeekContent
		}
		call := ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)}
		if validateOpenAIToolCall(call, schemas[call.Name]) != nil {
			return nil, u, errDeepSeekContent
		}
		seen[tc.ID] = true
	}
	switch finish {
	case "tool_calls":
		if len(toolCalls) == 0 {
			return nil, u, errDeepSeekContent
		}
	case "stop", "length":
		if len(toolCalls) > 0 || strings.TrimSpace(content) == "" {
			return nil, u, errDeepSeekContent
		}
	default:
		return nil, u, errDeepSeekContent
	}

	projectedMsg := OpenAIMessage{
		Role:      "assistant",
		Content:   content,
		ToolCalls: toolCalls,
	}
	body, err := json.Marshal(map[string]any{
		"model": projectedModel,
		"choices": []map[string]any{{
			"index":         0,
			"finish_reason": finish,
			"message":       projectedMsg,
		}},
		"usage": map[string]any{
			"prompt_tokens":     u.Prompt,
			"completion_tokens": u.Completion,
			"cached_tokens":     u.Cached,
			"prompt_tokens_details": map[string]int64{
				"cached_tokens": u.Cached,
			},
		},
	})
	if err != nil || len(body) > MaxBodyBytes {
		return nil, u, ErrProtocolViolation
	}
	return body, u, nil
}

// --- DeepSeek Preflight (standalone, <=2 serial requests) ---

type deepseekPreflight struct {
	root   string
	now    func() time.Time
	key    func() string
	roots  *tls.Config
	record func(string, []byte) error
}

// DescribeDeepSeekPreflight reports binary SHA-256 and frozen synthetic request
// hashes without reading approval, credentials, or opening any socket.
func DescribeDeepSeekPreflight(w io.Writer) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	const example = "call_preflight_template"
	first, err := buildDeepSeekPreflightRequest("", "")
	if err != nil {
		return err
	}
	second, err := buildDeepSeekPreflightRequest(example, "")
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(struct {
		Schema              string          `json:"schema"`
		Model               string          `json:"model"`
		ExecutableSHA256    string          `json:"executable_sha256"`
		FirstSHA256         string          `json:"first_sha256"`
		SecondExampleSHA256 string          `json:"second_example_sha256"`
		SecondExampleToolID string          `json:"second_example_tool_id"`
		FirstBytes          int             `json:"first_bytes"`
		SecondExampleBytes  int             `json:"second_example_bytes"`
		FirstJSON           json.RawMessage `json:"first_json"`
	}{
		Schema:              deepseekPreflightApprovalSchema,
		Model:               deepseekPreflightModel,
		ExecutableSHA256:    executable,
		FirstSHA256:         sha256Hex(first),
		SecondExampleSHA256: sha256Hex(second),
		SecondExampleToolID: example,
		FirstBytes:          len(first),
		SecondExampleBytes:  len(second),
		FirstJSON:           json.RawMessage(first),
	})
}

// RunDeepSeekPreflight runs the single-use Owner-approved DeepSeek preflight.
func RunDeepSeekPreflight(ctx context.Context) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("PREFLIGHT_OS_HOME_UNAVAILABLE")
	}
	p := deepseekPreflight{
		root:   filepath.Join(account.HomeDir, deepseekPreflightStateDir),
		now:    time.Now,
		key:    func() string { return os.Getenv(haikuKeyEnv) },
		record: writeExclusiveRecord,
	}
	return p.run(ctx)
}

func (p deepseekPreflight) loadApproval() (deepseekPreflightApproval, []byte, error) {
	var a deepseekPreflightApproval
	info, err := os.Lstat(p.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, errors.New("PREFLIGHT_LOCKED_PRIVATE_STATE_REQUIRED")
	}
	path := filepath.Join(p.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, errors.New("PREFLIGHT_LOCKED_OWNER_APPROVAL_REQUIRED")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_UNREADABLE")
	}
	obj, err := parseObject(b)
	if err != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
	}
	for _, name := range []string{"reserve_usd_cents", "observed_input_stop_tokens"} {
		var pair []json.RawMessage
		if json.Unmarshal(obj[name], &pair) != nil || len(pair) != 2 {
			return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
		}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
	}
	bin, binErr := preflightExecutableSHA256()
	_, urlErr := parseStage1DeepSeekEndpoint(a.Endpoint)
	total, ok := checkedAdd(a.ReserveUSDCents[0], a.ReserveUSDCents[1])
	now := p.now()
	if a.Schema != deepseekPreflightApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || binErr != nil || a.ExecutableSHA256 != bin ||
		urlErr != nil || !deepseekModelApproved(a.ExpectedResponseModel) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.ReserveUSDCents[0] <= 0 || a.ReserveUSDCents[1] <= 0 || !ok || total > a.BudgetUSDCents ||
		a.ObservedInputStopTokens[0] <= 0 || a.ObservedInputStopTokens[1] <= 0 {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_MISMATCH")
	}
	return a, b, nil
}

func (p deepseekPreflight) save(dir, name string, v any) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	return p.record(filepath.Join(dir, name+".json"), data)
}

func (p deepseekPreflight) run(ctx context.Context) (dir string, err error) {
	a, raw, err := p.loadApproval()
	if err != nil {
		return "", err
	}
	claimDir := filepath.Join(p.root, sha256Hex([]byte(a.AuthorizationID)))
	if err := os.Mkdir(claimDir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrPreflightAuthorizationConsumed
		}
		return "", errors.New("PREFLIGHT_CLAIM_FAILED")
	}
	dir = claimDir
	if syncDir(p.root) != nil || p.save(dir, "claim", struct {
		Approval       deepseekPreflightApproval `json:"approval"`
		ApprovalSHA256 string                    `json:"approval_sha256"`
	}{a, sha256Hex(raw)}) != nil {
		return dir, errors.New("PREFLIGHT_CLAIM_NOT_DURABLE")
	}
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	defer func() {
		verdict, reason := "PROTOCOL_PASS", ""
		if err != nil {
			verdict, reason = "STOPPED", err.Error()
		}
		if p.save(dir, "terminal", struct {
			Verdict string `json:"verdict"`
			Reason  string `json:"reason,omitempty"`
		}{verdict, reason}) != nil {
			err = errors.New("PREFLIGHT_TERMINAL_NOT_DURABLE_INSPECT_JOURNAL")
		}
	}()
	key := p.key()
	if !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	var reserved int64
	var toolID, assistantText string
	for slot, cents := range a.ReserveUSDCents {
		if ctx.Err() != nil {
			return dir, errors.New("PREFLIGHT_CANCELLED")
		}
		if !p.now().Before(a.ExpiresAt) {
			return dir, errors.New("PREFLIGHT_APPROVAL_EXPIRED")
		}
		if cents > a.BudgetUSDCents-reserved {
			return dir, errors.New("PREFLIGHT_LOCAL_BUDGET_EXHAUSTED")
		}
		body, err := buildDeepSeekPreflightRequest(toolID, assistantText)
		if err != nil {
			return dir, ErrPreflightRequestBytesRefused
		}
		id := fmt.Sprintf("exp002r-deepseek-%s-%d", filepath.Base(dir)[:32], slot+1)
		prefix := fmt.Sprint(slot + 1)
		if p.save(dir, prefix+"-reserved", struct {
			RequestID       string    `json:"request_id"`
			BodySHA256      string    `json:"body_sha256"`
			InputBytes      int       `json:"input_bytes"`
			MaxOutputTokens int       `json:"max_output_tokens"`
			ReservedAtUTC   time.Time `json:"reserved_at_utc"`
			ReserveUSDCents int64     `json:"reserve_usd_cents"`
		}{id, sha256Hex(body), len(body), deepseekPreflightMaxOutput, p.now().UTC(), cents}) != nil {
			return dir, errors.New("PREFLIGHT_RESERVATION_NOT_DURABLE")
		}
		reserved += cents
		if !p.now().Before(a.ExpiresAt) {
			return dir, errors.New("PREFLIGHT_APPROVAL_EXPIRED")
		}
		result, nextID, nextText := p.request(ctx, a, key, id, slot, body)
		result.ObservedAtUTC = p.now().UTC()
		if p.save(dir, prefix+"-result", result) != nil {
			return dir, errors.New("PREFLIGHT_RESULT_NOT_DURABLE")
		}
		if result.Check != "OK" {
			return dir, errors.New(result.Check)
		}
		toolID, assistantText = nextID, nextText
	}
	return dir, nil
}

func (p deepseekPreflight) request(ctx context.Context, a deepseekPreflightApproval, key, id string, slot int, body []byte) (deepseekPreflightReceipt, string, string) {
	receipt := deepseekPreflightReceipt{RequestID: id, ActualCostStatus: "UNKNOWN_PENDING_RECONCILIATION"}
	u, err := parseStage1DeepSeekEndpoint(a.Endpoint)
	if err != nil {
		receipt.Check = "ENDPOINT_INVALID"
		return receipt, "", ""
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
	if p.roots != nil {
		tlsCfg = p.roots.Clone()
		tlsCfg.MinVersion = tls.VersionTLS12
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = u.Hostname()
		}
	}
	transport := stage1HaikuTransport(host, tlsCfg)
	reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.Endpoint, bytes.NewReader(body))
	if err != nil {
		receipt.Check = "REQUEST_BUILD_FAILED"
		return receipt, "", ""
	}
	req.GetBody = nil
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Request-ID", id)

	resp, err := transport.RoundTrip(req)
	if err != nil {
		receipt.Check = "TRANSPORT_ERROR"
		return receipt, "", ""
	}
	defer resp.Body.Close()
	receipt.HTTPStatus = resp.StatusCode
	meta := map[string]string{}
	for _, h := range []string{"Request-Id", "X-Request-Id", "X-Client-Request-Id", "X-Channel-Id", "X-Upstream-Model"} {
		vals := resp.Header.Values(h)
		if len(vals) == 1 && haikuSafeMetadata.MatchString(vals[0]) && !strings.Contains(vals[0], key) {
			meta[strings.ToLower(h)] = vals[0]
		}
	}
	if len(meta) > 0 {
		receipt.ResponseMetadata = meta
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		receipt.Check = "REDIRECT_REFUSED"
		return receipt, "", ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, haikuResponseLimit+1))
	if err != nil {
		receipt.Check = "RESPONSE_READ_ERROR"
		return receipt, "", ""
	}
	if len(raw) > haikuResponseLimit {
		receipt.Check = "RESPONSE_TOO_LARGE"
		return receipt, "", ""
	}
	if bytes.Contains(raw, []byte(key)) || jsonStringsContain(raw, key) {
		receipt.Check = "CREDENTIAL_REFLECTED"
		return receipt, "", ""
	}
	media, _, merr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if merr != nil || media != "application/json" {
		receipt.Check = "NON_JSON_RESPONSE"
		return receipt, "", ""
	}
	if resp.StatusCode != http.StatusOK {
		receipt.Check = fmt.Sprintf("HTTP_%d", resp.StatusCode)
		return receipt, "", ""
	}
	top, err := parseObject(raw)
	if err != nil {
		receipt.Check = "INVALID_JSON_OBJECT"
		return receipt, "", ""
	}
	var respModel string
	if json.Unmarshal(top["model"], &respModel) == nil && haikuSafeMetadata.MatchString(respModel) {
		receipt.ReportedModel = respModel
	}
	if respModel != a.ExpectedResponseModel {
		receipt.Check = "UPSTREAM_MODEL_MISMATCH"
		return receipt, "", ""
	}
	obs, pu, usageKeys, usageFaults := parseDeepSeekUsageStrict(top["usage"])
	receipt.UsageKeys = usageKeys
	receipt.Usage = obs
	receipt.UsageFaults = usageFaults
	if len(usageFaults) > 0 || obs == nil || pu == nil {
		receipt.Check = "USAGE_MISSING_OR_INVALID"
		return receipt, "", ""
	}
	if obs.Reasoning != nil && *obs.Reasoning != 0 {
		receipt.Check = "THINKING_NOT_DISABLED"
		return receipt, "", ""
	}
	if obs.Completion > deepseekPreflightMaxOutput {
		receipt.Check = "OBSERVED_OUTPUT_EXCEEDED_MAX_TOKENS"
		return receipt, "", ""
	}
	if obs.Prompt > a.ObservedInputStopTokens[slot] {
		receipt.Check = "OBSERVED_INPUT_EXCEEDED_STOP_THRESHOLD"
		return receipt, "", ""
	}
	if hidden := inspectDeepSeekHiddenFields(top); len(hidden) > 0 {
		receipt.StrippedHiddenFields = hidden
		receipt.Check = "HIDDEN_REASONING_DETECTED"
		return receipt, "", ""
	}
	var rawChoices []json.RawMessage
	if json.Unmarshal(top["choices"], &rawChoices) != nil || len(rawChoices) != 1 {
		receipt.ContentFaults = []string{"choices_not_single"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	choiceObj, err := parseObject(rawChoices[0])
	if err != nil {
		receipt.ContentFaults = []string{"choice_not_object"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	if hidden := inspectDeepSeekHiddenFields(choiceObj); len(hidden) > 0 {
		receipt.StrippedHiddenFields = hidden
		receipt.Check = "HIDDEN_REASONING_DETECTED"
		return receipt, "", ""
	}
	idx, idxOK := nonNegInt(choiceObj["index"])
	if !idxOK || idx != 0 {
		receipt.ContentFaults = []string{"choice_index_not_zero"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	var finish string
	if json.Unmarshal(choiceObj["finish_reason"], &finish) != nil {
		receipt.ContentFaults = []string{"finish_reason_invalid"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	receipt.FinishReason = finish
	msgObj, err := parseObject(choiceObj["message"])
	if err != nil {
		receipt.ContentFaults = []string{"message_not_object"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	if hidden := inspectDeepSeekHiddenFields(msgObj); len(hidden) > 0 {
		receipt.StrippedHiddenFields = hidden
		receipt.Check = "HIDDEN_REASONING_DETECTED"
		return receipt, "", ""
	}
	var role string
	if json.Unmarshal(msgObj["role"], &role) != nil || role != "assistant" {
		receipt.ContentFaults = []string{"role_not_assistant"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	var content string
	if rawContent, ok := msgObj["content"]; ok && !bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
		if json.Unmarshal(rawContent, &content) != nil {
			receipt.ContentFaults = []string{"content_not_string"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", ""
		}
	}
	var toolCalls []OpenAIToolCall
	if rawTC, ok := msgObj["tool_calls"]; ok && !bytes.Equal(bytes.TrimSpace(rawTC), []byte("null")) {
		if json.Unmarshal(rawTC, &toolCalls) != nil {
			receipt.ContentFaults = []string{"tool_calls_invalid"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", ""
		}
	}
	receipt.ToolCallCount = len(toolCalls)
	if slot == 0 {
		if finish != "tool_calls" || len(toolCalls) != 1 {
			receipt.ContentFaults = []string{"req1_expected_single_tool_call"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", ""
		}
		tc := toolCalls[0]
		schemas := openAIToolSchemas(StandardOpenAITools([]string{preflightTool}))
		call := ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)}
		if tc.Type != "function" || tc.Function.Name != preflightTool || validateOpenAIToolCall(call, schemas[preflightTool]) != nil {
			receipt.ContentFaults = []string{"req1_tool_call_schema_invalid"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", ""
		}
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil || args.Path != "PREFLIGHT.txt" {
			receipt.ContentFaults = []string{"req1_tool_call_path_mismatch"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", ""
		}
		receipt.Check = "OK"
		return receipt, tc.ID, content
	}
	if finish != "stop" || len(toolCalls) != 0 || strings.TrimSpace(content) == "" {
		receipt.ContentFaults = []string{"req2_expected_nonempty_final_text"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", ""
	}
	receipt.Check = "OK"
	return receipt, "", ""
}

// --- DeepSeek Stage 1 Live Entry Point ---

func newStage1DeepSeekFixtureProxy(raw string, cert *x509.Certificate, expectedResponseModel, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || cert == nil || cfg.Open != OpenCreate || cfg.ThinkingReserveTokens != 0 ||
		!deepseekModelApproved(expectedResponseModel) ||
		endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || strings.Contains(raw, "#") {
		return nil, ErrUntrustedUpstream
	}
	ip, ipErr := netip.ParseAddr(endpoint.Hostname())
	port, portErr := strconv.Atoi(endpoint.Port())
	if ipErr != nil || !ip.IsLoopback() || ip.Zone() != "" || portErr != nil || port < 1 || port > 65535 || port == LocalGatewayPort {
		return nil, ErrUntrustedUpstream
	}
	endpoint.Host = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	endpoint.Path = deepseekPreflightRoute
	pin := sha256.Sum256(cert.Raw)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := stage1HaikuTransport(endpoint.Host, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || sha256.Sum256(cs.PeerCertificates[0].Raw) != pin {
			return ErrUntrustedUpstream
		}
		return nil
	}})
	return openStage1DeepSeekProxy(endpoint, transport, haikuFixtureCredential, expectedResponseModel, deepseekFixtureMeter,
		fmt.Sprintf("%s#cert-sha256=%x", endpoint, pin), statePath, cfg)
}

func newStage1DeepSeekLiveProxy(raw, credential, expectedResponseModel string, roots *x509.CertPool, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := parseStage1DeepSeekEndpoint(raw)
	if err != nil || cfg.Open != OpenCreate || cfg.ThinkingReserveTokens != 0 ||
		!deepseekModelApproved(expectedResponseModel) || len(credential) < 16 || !haikuCredential.MatchString(credential) {
		return nil, ErrUntrustedUpstream
	}
	host := endpoint.Host
	if endpoint.Port() == "" {
		host = net.JoinHostPort(endpoint.Hostname(), "443")
	}
	transport := stage1HaikuTransport(host, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: endpoint.Hostname()})
	return openStage1DeepSeekProxy(endpoint, transport, credential, expectedResponseModel, deepseekLiveMeter, endpoint.String(), statePath, cfg)
}

func openStage1DeepSeekProxy(endpoint *url.URL, transport *http.Transport, credential, expectedResponseModel, version, upstreamID, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	p, err := openFixtureProxy(statePath, cfg, version, deepseekPreflightRoute, deepseekPreflightModel, upstreamID, func(req *http.Request) (*http.Response, error) {
		req.URL = endpoint
		req.Host = ""
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		return transport.RoundTrip(req)
	})
	if err != nil {
		return nil, err
	}
	p.credential = credential
	p.expectedResponseModel = expectedResponseModel
	return p, nil
}

type deepseekStage1 struct {
	root          string
	preflightRoot string
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool
	record        func(string, []byte) error
}

// DescribeDeepSeekStage1 verifies CGO kernel sandbox, 123/123 corpus manifest,
// and emits the canonical synthetic Stage 1 wire request without touching any
// approval, credential, or network socket.
func DescribeDeepSeekStage1(w io.Writer, corpusRoot string) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	sandboxInfo, err := CurrentSandboxInfo()
	if err != nil {
		return err
	}
	verifiedFiles, err := VerifyCorpusManifest(corpusRoot)
	if err != nil {
		return err
	}
	manifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil {
		return err
	}
	sampleReq, err := stage1DeepSeekSampleRequest()
	if err != nil {
		return err
	}
	b := DefaultStage1BudgetSpec()
	usable := b.PreforkMaxRequests + b.BranchMaxRequests
	return json.NewEncoder(w).Encode(struct {
		Schema                string          `json:"schema"`
		Model                 string          `json:"model"`
		ModelConfig           ModelConfig     `json:"model_config"`
		ExecutableSHA256      string          `json:"executable_sha256"`
		CorpusManifestSHA256  string          `json:"corpus_manifest_sha256"`
		CorpusFilesVerified   int             `json:"corpus_files_verified"`
		SandboxInfo           SandboxInfo     `json:"sandbox_info"`
		SampleRequestSHA256   string          `json:"sample_request_sha256"`
		SampleRequestBytes    int             `json:"sample_request_bytes"`
		SampleRequestJSON     json.RawMessage `json:"sample_request_json"`
		MaxOutputTokens       int             `json:"max_output_tokens"`
		MaxRequests           int             `json:"max_requests"`
		UsableRequests        int             `json:"usable_requests"`
		PreforkMaxSteps       int             `json:"prefork_max_steps"`
		MaxStepsPerBranch     int             `json:"max_steps_per_branch"`
		RequestTimeoutSeconds int             `json:"request_timeout_seconds"`
	}{
		Schema:                deepseekStage1ApprovalSchema,
		Model:                 deepseekPreflightModel,
		ModelConfig:           Stage1DeepSeekModelConfig(),
		ExecutableSHA256:      executable,
		CorpusManifestSHA256:  sha256Hex(manifest),
		CorpusFilesVerified:   verifiedFiles,
		SandboxInfo:           sandboxInfo,
		SampleRequestSHA256:   sha256Hex(sampleReq),
		SampleRequestBytes:    len(sampleReq),
		SampleRequestJSON:     json.RawMessage(sampleReq),
		MaxOutputTokens:       deepseekStage1MaxOutput,
		MaxRequests:           usable,
		UsableRequests:        usable,
		PreforkMaxSteps:       b.PreforkMaxSteps,
		MaxStepsPerBranch:     b.MaxStepsPerBranch,
		RequestTimeoutSeconds: b.RequestTimeoutSeconds,
	})
}

// RunDeepSeekStage1 runs the frozen 20-task Stage 1 queue once against the
// approved DeepSeek OpenAI Chat Completions endpoint.
func RunDeepSeekStage1(ctx context.Context, corpusRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("STAGE1_OS_HOME_UNAVAILABLE")
	}
	s := deepseekStage1{
		root:          filepath.Join(account.HomeDir, deepseekStage1StateDir),
		preflightRoot: filepath.Join(account.HomeDir, deepseekPreflightStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return s.run(ctx, corpusRoot)
}

func (s deepseekStage1) loadApproval() (deepseekStage1Approval, []byte, error) {
	var a deepseekStage1Approval
	info, err := os.Lstat(s.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, ErrHaikuStage1Locked
	}
	path := filepath.Join(s.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, ErrHaikuStage1Locked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, ErrHaikuStage1Locked
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	bin, binErr := preflightExecutableSHA256()
	now := s.now()
	defB := DefaultStage1BudgetSpec()
	usable := defB.PreforkMaxRequests + defB.BranchMaxRequests
	if a.Schema != deepseekStage1ApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || !preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		binErr != nil || a.ExecutableSHA256 != bin || !deepseekModelApproved(a.ExpectedResponseModel) ||
		!preflightSHAPattern.MatchString(a.CorpusManifestSHA256) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxRequests != usable ||
		a.MaxTokens <= 0 || a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens ||
		a.WorstCaseInputUSDPer1M < deepseekCatalogInputUSDPer1M || a.WorstCaseOutputUSDPer1M < deepseekCatalogOutputUSDPer1M {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	if _, err := parseStage1DeepSeekEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	return a, b, nil
}

func (s deepseekStage1) preflightPassed(id, endpoint, model string) bool {
	dir := filepath.Join(s.preflightRoot, sha256Hex([]byte(id)))
	b, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if err != nil {
		return false
	}
	var t struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(b, &t) != nil || t.Verdict != "PROTOCOL_PASS" {
		return false
	}
	b, err = os.ReadFile(filepath.Join(dir, "claim.json"))
	if err != nil {
		return false
	}
	var c struct {
		Approval deepseekPreflightApproval `json:"approval"`
	}
	return json.Unmarshal(b, &c) == nil && c.Approval.AuthorizationID == id &&
		c.Approval.Endpoint == endpoint && c.Approval.ExpectedResponseModel == model
}

func (s deepseekStage1) budget(a deepseekStage1Approval) (StageBudgetSpec, ProxyConfig, error) {
	b := DefaultStage1BudgetSpec()
	b.RecoveryTaskAllowance = 0
	b.MaxRecoveryRetries = 0
	b.RecoveryReserveRequests = 0
	b.MaxRequests = b.PreforkMaxRequests + b.BranchMaxRequests
	b.MaxConcurrency = 1
	b.MaxTokens, b.MaxTokensPerBranch = a.MaxTokens, a.MaxTokensPerBranch
	b.MaxCostUSD, b.WorstCaseInputUSDPer1M, b.WorstCaseOutputUSDPer1M = a.MaxCostUSD, a.WorstCaseInputUSDPer1M, a.WorstCaseOutputUSDPer1M
	if err := b.Validate(); err != nil {
		return b, ProxyConfig{}, ErrHaikuStage1ApprovalInvalid
	}
	return b, ProxyConfig{
		Open:                    OpenCreate,
		AuthorizationRef:        a.AuthorizationID,
		AllowedModel:            deepseekPreflightModel,
		Stage:                   b.Stage,
		MaxRequests:             b.MaxRequests,
		MaxRequestsPerTask:      b.MaxRequestsPerTask,
		RecoveryReserveRequests: b.RecoveryReserveRequests,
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
		RequestTimeout:          time.Duration(b.RequestTimeoutSeconds) * time.Second,
	}, nil
}

func (s deepseekStage1) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("STAGE1_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return s.record(filepath.Join(dir, name+".json"), data)
}

func (s deepseekStage1) run(ctx context.Context, corpusRoot string) (dir string, err error) {
	a, raw, err := s.loadApproval()
	if err != nil {
		return "", err
	}
	b, cfg, err := s.budget(a)
	if err != nil {
		return "", err
	}
	manifest, err := os.ReadFile(filepath.Join(corpusRoot, "MANIFEST.sha256"))
	if err != nil || sha256Hex(manifest) != a.CorpusManifestSHA256 {
		return "", ErrHaikuStage1ApprovalInvalid
	}
	if !s.preflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel) {
		return "", ErrHaikuStage1PreflightNotMet
	}
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", err
	}
	claim := sha256Hex([]byte(a.AuthorizationID))
	dir = filepath.Join(s.root, claim)
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrHaikuStage1Consumed
		}
		return "", errors.New("STAGE1_CLAIM_FAILED")
	}
	if syncDir(s.root) != nil || s.save(dir, "claim", struct {
		Approval       deepseekStage1Approval `json:"approval"`
		ApprovalSHA256 string                 `json:"approval_sha256"`
		ClaimedAtUTC   time.Time              `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), s.now().UTC()}, "") != nil {
		return dir, errors.New("STAGE1_CLAIM_NOT_DURABLE")
	}
	key := s.key()
	var report *PairedForkRunReport
	defer func() {
		t := struct {
			Verdict   string `json:"verdict"`
			Reason    string `json:"reason,omitempty"`
			RunStatus string `json:"run_status,omitempty"`
			Halted    bool   `json:"proxy_halted,omitempty"`
			HaltNote  string `json:"proxy_halt_reason,omitempty"`
		}{Verdict: "COMPLETED"}
		if err != nil {
			t.Verdict, t.Reason = "STOPPED", err.Error()
		}
		if report != nil {
			t.RunStatus, t.Halted, t.HaltNote = report.RunStatus, report.ProxyHalted, report.ProxyHaltReason
		}
		if s.save(dir, "terminal", t, key) != nil {
			err = errors.New("STAGE1_TERMINAL_NOT_DURABLE_INSPECT_LEDGER")
		}
	}()
	if len(key) < 16 || !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	cfg.RunID = "exp002r-deepseek-stage1-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	proxy, err := newStage1DeepSeekLiveProxy(a.Endpoint, key, a.ExpectedResponseModel, s.roots, filepath.Join(dir, "ledger", "state.json"), cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-deepseek-stage1-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	r, runErr := RunStage1PairedFork(ctx, ExecutorConfig{
		CorpusRoot:  corpusRoot,
		Proxy:       proxy,
		WorkRootDir: filepath.Join(work, "tasks"),
		Budget:      b,
		RandomSeed:  deepseekStage1Seed,
	})
	report = &r
	if saveErr := s.save(dir, "report", r, key); saveErr != nil {
		return dir, errors.Join(runErr, saveErr)
	}
	if runErr != nil {
		return dir, runErr
	}
	if err := r.CompletionErr(); err != nil {
		return dir, err
	}
	if !r.AllCrossArmIsolated || !r.AllPlaceboEqualBytes || r.HiddenReasoningResponses != 0 {
		return dir, errors.New("STAGE1_RUN_INVARIANT_FAILED")
	}
	return dir, nil
}
