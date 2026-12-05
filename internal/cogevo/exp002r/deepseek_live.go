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
	"math"
	"math/big"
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

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	deepseekPreflightModel          = "combo/deepseek-v4.1-flash"
	deepseekPreflightRoute          = "/v1/chat/completions"
	deepseekPreflightMaxOutput       = 1024
	deepseekStage1MaxOutput          = 8192
	deepseekExtraReserveMax          = 16384
	deepseekAuxCostMaxValue          = int64(10000)
	deepseekDisabledFixtureMaxOutput = 4096
	deepseekPreflightMaxReq1Bytes    = 2048
	deepseekPreflightMaxReq2Bytes    = 32768
	deepseekStage1EchoPolicy           = "in_memory_core_echo_arm_isolated_non_persistent"
	deepseekPreflightVerdictPass       = "PROTOCOL_PASS"
	deepseekPreflightVerdictPassNoEcho = "PROTOCOL_PASS_NO_ECHO"
	RouteIdentityUnverified            = "ROUTE_IDENTITY_UNVERIFIED"
	deepseekPreflightApprovalSchema  = "exp002r-deepseek-preflight-approval-v1"
	deepseekPreflightStateDir        = ".lumen-exp002r-deepseek-preflight"
	deepseekStage1ApprovalSchema     = "exp002r-deepseek-stage1-approval-v1"
	deepseekStage1StateDir           = ".lumen-exp002r-deepseek-stage1"
	deepseekStage1BApprovalSchema    = "exp002r-deepseek-stage1b-approval-v1"
	deepseekStage1BStateDir          = ".lumen-exp002r-deepseek-stage1b"
	deepseekFixtureMeter             = "deepseek-openai-tls-fixture-v1"
	deepseekThinkingFixtureMeter     = "deepseek-openai-tls-thinking-fixture-v1"
	deepseekLiveMeter                = "deepseek-openai-live-v1"
	deepseekFixtureMode             = "offline_deepseek_openai_tls_fixture"
	deepseekLiveMode                = "live_deepseek_openai_owner_approved"
	deepseekStage1Seed              = 20261203
	deepseekStage1BSeed             = 20261205
	deepseekCatalogInputUSDPer1M    = 0.28
	deepseekCatalogOutputUSDPer1M   = 0.42
)

var (
	errDeepSeekContent               = errors.New("DEEPSEEK_CONTENT_PROTOCOL_INVALID")
	ErrDeepSeekStage1BCanaryNotMet   = errors.New("DEEPSEEK_STAGE1B_CANARY_NOT_PASSED")
)

func isDeepSeekOpenAIMeter(version string) bool {
	return version == deepseekFixtureMeter || version == deepseekThinkingFixtureMeter || version == deepseekLiveMeter
}

func isDeepSeekThinkingMeter(version string) bool {
	return version == deepseekThinkingFixtureMeter || version == deepseekLiveMeter
}

func deepseekModelApproved(model string) bool {
	return model == deepseekPreflightModel || model == FixedModelID
}

// DeepSeekPreflightUsage records parsed DeepSeek/OpenAI usage counts without
// ever inventing zero for an omitted optional counter (cache or reasoning), and
// preserves raw wire_total_tokens alongside computed_total_tokens and
// unattributed_extra_tokens when the gateway reports wire_total > prompt+completion.
type DeepSeekPreflightUsage struct {
	Prompt                  int64    `json:"prompt_tokens"`
	Completion              int64    `json:"completion_tokens"`
	Total                   int64    `json:"total_tokens"`
	WireTotal               *int64   `json:"wire_total_tokens,omitempty"`
	ComputedTotal           int64    `json:"computed_total_tokens,omitempty"`
	UnattributedExtra       int64    `json:"unattributed_extra_tokens,omitempty"`
	Cached                  *int64   `json:"cached_tokens,omitempty"`
	CacheMiss               *int64   `json:"cache_miss_tokens,omitempty"`
	Reasoning               *int64   `json:"reasoning_tokens,omitempty"`
	CacheCounterPresent     bool     `json:"cache_counter_present"`
	ReasoningCounterPresent bool     `json:"reasoning_counter_present"`
	AuxCostFieldObserved    bool     `json:"aux_cost_field_observed,omitempty"`
	UsageAnomalyFlags       []string `json:"usage_anomaly_flags,omitempty"`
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
	ResponseMedia        string                   `json:"response_media,omitempty"`
	UsedSSE              bool                     `json:"used_sse,omitempty"`
	ReportedModel        string                   `json:"reported_model,omitempty"`
	FinishReason         string                   `json:"finish_reason,omitempty"`
	ToolCallCount        int                      `json:"tool_call_count,omitempty"`
	ResponseMetadata     map[string]string        `json:"response_metadata,omitempty"`
	Usage                *DeepSeekPreflightUsage  `json:"usage,omitempty"`
	UsageKeys            []string                 `json:"usage_keys,omitempty"`
	UsageFaults          []string                 `json:"usage_faults,omitempty"`
	UsageAnomalyFlags    []string                 `json:"usage_anomaly_flags,omitempty"`
	ContentFaults        []string                 `json:"content_faults,omitempty"`
	StrippedHiddenFields []PreflightStrippedField `json:"stripped_hidden_fields,omitempty"`
	EchoObserved         bool                     `json:"echo_observed,omitempty"`
	EchoBytes            int                      `json:"echo_bytes,omitempty"`
	EchoSentBytes        int                      `json:"echo_sent_bytes,omitempty"`
	RouteIdentityStatus  string                   `json:"route_identity_status,omitempty"`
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

// buildDeepSeekPreflightChatRequest constructs the OpenAIChatRequest shared by
// DeepSeek preflight and the Core provider/openai bridge using the frozen
// thinking-enabled Stage 1B model contract (thinking=enabled, reasoning_effort=high,
// temperature omitted).
func buildDeepSeekPreflightChatRequest(toolCallID, assistantText string) (OpenAIChatRequest, int, error) {
	cfg := Stage1DeepSeekModelConfig()
	cfg.MaxOutputTokens = deepseekPreflightMaxOutput
	msgs := []ObservableMessage{
		{Seq: 1, Role: "system", Content: preflightSystemPrompt},
		{Seq: 2, Role: "user", Content: preflightUserPrompt},
	}
	limit := deepseekPreflightMaxReq1Bytes
	if toolCallID != "" {
		if !toolCallIDPattern.MatchString(toolCallID) {
			return OpenAIChatRequest{}, 0, ErrPreflightRequestBytesRefused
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
		return OpenAIChatRequest{}, 0, err
	}
	return payload, limit, nil
}

// buildDeepSeekPreflightRequest returns the exact outbound streaming JSON bytes
// produced by LC Core's provider/openai.Client for the preflight turn.
func buildDeepSeekPreflightRequest(toolCallID, assistantText string) ([]byte, error) {
	payload, limit, err := buildDeepSeekPreflightChatRequest(toolCallID, assistantText)
	if err != nil {
		return nil, err
	}
	body, err := buildDeepSeekCoreWirePreview(payload)
	if err != nil || len(body) > limit {
		return nil, ErrPreflightRequestBytesRefused
	}
	return body, nil
}

// buildStage1DeepSeekRequest enforces the frozen Stage 1 / Stage 1B OpenAI
// internal request contract (thinking:{"type":"enabled"}, reasoning_effort:"high",
// temperature omitted, max_tokens<=8192, complete observable history with L2
// tool-arg replay support) and bounds reservation against the actual outbound
// Core streaming wire payload.
func buildStage1DeepSeekRequest(raw []byte, meter MeterContract) ([]byte, TokenBounds, error) {
	return buildStage1DeepSeekRequestWithEcho(raw, meter, nil)
}

func buildStage1DeepSeekRequestWithEcho(raw []byte, meter MeterContract, reqEcho []protocol.Echo) ([]byte, TokenBounds, error) {
	canonical, bound, err := meter.request(raw)
	if err != nil {
		return nil, TokenBounds{}, err
	}
	obj, perr := parseObject(raw)
	if perr != nil {
		return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
	}
	if _, hasTemp := obj["temperature"]; hasTemp {
		return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
	}
	var in OpenAIChatRequest
	if json.Unmarshal(raw, &in) != nil || in.Stream || in.Temperature != nil {
		return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
	}
	if isDeepSeekThinkingMeter(meter.Version) {
		if in.MaxTokens > deepseekStage1MaxOutput ||
			in.Thinking.Type != ThinkingEnabled || in.ReasoningEffort != string(config.EffortHigh) {
			return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
		}
	} else {
		if in.MaxTokens > deepseekDisabledFixtureMaxOutput ||
			in.Thinking.Type != ThinkingDisabled || in.ReasoningEffort != "" {
			return nil, TokenBounds{}, errors.New("INVALID_DEEPSEEK_STAGE1_REQUEST")
		}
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
	if err := validateCompleteObservableHistoryWithMode(history, openAIToolSchemas(defs), true); err != nil {
		return nil, TokenBounds{}, err
	}
	if len(history) < 2 || history[0].Role != "system" || history[1].Role != "user" {
		return nil, TokenBounds{}, ErrProtocolViolation
	}
	wirePreview, werr := buildDeepSeekCoreWirePreviewWithEcho(in, reqEcho)
	if werr != nil {
		return nil, TokenBounds{}, werr
	}
	bound.Input = max(bound.Input, int64(len(wirePreview))+32)
	return canonical, bound, nil
}

func stage1DeepSeekSampleRequest() ([]byte, error) {
	payload, err := BuildOpenAIChatRequest(
		Stage1DeepSeekModelConfig(),
		[]ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "Stage 1B binary precheck synthetic probe."},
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
	if _, _, err := buildStage1DeepSeekRequest(raw, meter); err != nil {
		return nil, err
	}
	return buildDeepSeekCoreWirePreview(payload)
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
	var anomalies []string
	var (
		prompt, completion, total                      int64
		hasPrompt, hasComp, hasTotal                   bool
		auxCostObserved                                bool
		topCached, hitTokens, missTokens, detailCached *int64
		reasoningTokens                                *int64
	)

	addFault := func(code string) {
		if !slices.Contains(faults, code) {
			faults = append(faults, code)
		}
	}
	addAnomaly := func(code string) {
		if !slices.Contains(anomalies, code) {
			anomalies = append(anomalies, code)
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
		case "cost":
			// Auxiliary provider/gateway field only (Owner Path B §3.1): strictly
			// allow null or finite non-negative JSON number in [0, 10000]. Never
			// trust as actual USD billing, never assume currency/unit, and never
			// persist raw arbitrary objects or text.
			trimmed := bytes.TrimSpace(val)
			if bytes.Equal(trimmed, []byte("null")) {
				auxCostObserved = true
				addAnomaly("aux_cost_field_present")
			} else if validNonNegBoundedJSONNumber(trimmed, deepseekAuxCostMaxValue) {
				auxCostObserved = true
				addAnomaly("aux_cost_field_present")
			} else {
				addFault("cost_invalid")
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
	var unattributedExtra int64
	conservativeTotal := sumTotal
	var wireTotalPtr *int64
	if hasTotal {
		v := total
		wireTotalPtr = &v
	}
	if hasPrompt && hasComp {
		if !sumOK {
			addFault("total_tokens_overflow")
		} else if hasTotal {
			if total < sumTotal {
				addFault("total_tokens_less_than_sum")
			} else if total > sumTotal {
				// Owner Path B §3.2: retain unattributed_extra_tokens without
				// auto-attributing to reasoning_tokens, and budget conservatively
				// using max(wire_total_tokens, computed_total_tokens).
				unattributedExtra = total - sumTotal
				conservativeTotal = total
				addAnomaly("wire_total_exceeds_sum")
			}
		}
	}
	slices.Sort(anomalies)

	if !hasPrompt || !hasComp || !sumOK {
		var diag *DeepSeekPreflightUsage
		if hasPrompt || hasComp || hasTotal {
			diag = &DeepSeekPreflightUsage{
				Prompt:                  prompt,
				Completion:              completion,
				WireTotal:               wireTotalPtr,
				Cached:                  resolvedCached,
				CacheMiss:               missTokens,
				Reasoning:               reasoningTokens,
				CacheCounterPresent:     resolvedCached != nil,
				ReasoningCounterPresent: reasoningTokens != nil,
				AuxCostFieldObserved:    auxCostObserved,
				UsageAnomalyFlags:       slices.Clone(anomalies),
			}
		}
		return diag, nil, keys, faults
	}

	// On cold-start or gateway-projected turns, optional cache/reasoning counters
	// may be omitted. Keep obs.Cached / obs.Reasoning nil and *Present == false
	// (never fabricate a reported zero counter).
	obs := &DeepSeekPreflightUsage{
		Prompt:                  prompt,
		Completion:              completion,
		Total:                   conservativeTotal,
		WireTotal:               wireTotalPtr,
		ComputedTotal:           sumTotal,
		UnattributedExtra:       unattributedExtra,
		Cached:                  resolvedCached,
		CacheMiss:               missTokens,
		Reasoning:               reasoningTokens,
		CacheCounterPresent:     resolvedCached != nil,
		ReasoningCounterPresent: reasoningTokens != nil,
		AuxCostFieldObserved:    auxCostObserved,
		UsageAnomalyFlags:       slices.Clone(anomalies),
	}
	if len(faults) > 0 {
		return obs, nil, keys, faults
	}
	var cachedVal int64
	if resolvedCached != nil {
		cachedVal = *resolvedCached
	}
	var reasoningVal int64
	if reasoningTokens != nil {
		reasoningVal = *reasoningTokens
	}
	pu := &ProviderUsage{
		Prompt:                   prompt,
		Cached:                   cachedVal,
		CacheCounterObserved:     resolvedCached != nil,
		ReasoningCounterObserved: reasoningTokens != nil,
		Completion:               completion,
		Reasoning:                reasoningVal,
		Extra:                    unattributedExtra,
		Total:                    conservativeTotal,
		WireTotal:                total,
		ComputedTotal:            sumTotal,
		AuxCostFieldObserved:     auxCostObserved,
		WireTotalExceedsSum:      unattributedExtra > 0,
	}
	return obs, pu, keys, faults
}

func validNonNegBoundedJSONNumber(trimmed []byte, maxInt int64) bool {
	if len(trimmed) == 0 || len(trimmed) > 64 || trimmed[0] < '0' || trimmed[0] > '9' || !json.Valid(trimmed) {
		return false
	}
	s := string(trimmed)
	if idx := strings.IndexAny(s, "eE"); idx >= 0 {
		exp, err := strconv.Atoi(s[idx+1:])
		if err != nil || exp > 12 || exp < -64 {
			return false
		}
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() < 0 {
		return false
	}
	return r.Cmp(new(big.Rat).SetInt64(maxInt)) <= 0
}

func deepseekPreflightReserveCovers(cents, inputBound, outputCap, extraCap int64) bool {
	if cents <= 0 || inputBound < 0 || outputCap < 0 || extraCap < 0 {
		return false
	}
	const picosPerCent = picosPerUSD / 100
	if cents > math.MaxInt64/picosPerCent {
		return false
	}
	// Conservative local worst-case tariff (not supplier billing):
	// prompt at 0.56/1M, completion + unattributed_extra at 0.84/1M.
	tariff := MeterContract{
		InputPicosPerToken:  560_000,
		OutputPicosPerToken: 840_000,
	}
	costPicos, ok := tariff.cost(inputBound, outputCap, extraCap)
	return ok && costPicos <= cents*picosPerCent
}

// inspectDeepSeekHiddenFields detects any non-empty hidden reasoning fields
// while ignoring absent, null, or zero-length "" placeholders.
func inspectDeepSeekHiddenFields(obj map[string]json.RawMessage) []PreflightStrippedField {
	return inspectDeepSeekHiddenFieldsWithMode(obj, false)
}

// inspectDeepSeekHiddenFieldsWithMode detects unexpected hidden reasoning fields.
// When allowReasoningContent is true (ONLY for choices[0].delta / choices[0].message
// in thinking-enabled mode, where Core captures reasoning_content exclusively into
// in-memory protocol.Echo), "reasoning_content" is skipped while all other hidden
// field names remain rejected fail-closed.
func inspectDeepSeekHiddenFieldsWithMode(obj map[string]json.RawMessage, allowReasoningContent bool) []PreflightStrippedField {
	var found []PreflightStrippedField
	for _, key := range preflightHiddenFieldNames {
		if allowReasoningContent && key == "reasoning_content" {
			continue
		}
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
// response (SSE text/event-stream or JSON application/json) through LC Core's
// provider/openai.Client bridge and projects only public observable content +
// verified usage across the admission proxy boundary.
func projectStage1DeepSeekResponse(status int, contentType string, raw []byte, expectedModel, projectedModel, credential string) ([]byte, *ProviderUsage, error) {
	if credential == "" {
		return nil, nil, errors.New("DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION")
	}
	u, _ := url.Parse("https://local-projection.invalid" + deepseekPreflightRoute)
	sampleReq, err := BuildOpenAIChatRequest(
		Stage1DeepSeekModelConfig(),
		[]ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "projection"},
		},
		StandardToolNames(),
	)
	if err != nil {
		return nil, nil, err
	}
	res, err := executeDeepSeekViaCoreProvider(
		context.Background(),
		u,
		staticResponseRoundTripper{status: status, contentType: contentType, body: raw},
		credential,
		expectedModel,
		projectedModel,
		"",
		"",
		sampleReq,
		nil,
		StandardToolNames(),
		0,
		15*time.Second,
	)
	clearProtocolEcho(&res.Echo)
	if err != nil {
		return nil, res.Usage, err
	}
	return res.ProjectedBody, res.Usage, nil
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
	preflightModelCfg := Stage1DeepSeekModelConfig()
	preflightModelCfg.MaxOutputTokens = deepseekPreflightMaxOutput
	return json.NewEncoder(w).Encode(struct {
		Schema              string          `json:"schema"`
		Model               string          `json:"model"`
		ModelConfig         ModelConfig     `json:"model_config"`
		EchoPolicy          string          `json:"echo_policy"`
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
		ModelConfig:         preflightModelCfg,
		EchoPolicy:          deepseekStage1EchoPolicy,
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
		a.ObservedInputStopTokens[0] <= 0 || a.ObservedInputStopTokens[1] <= 0 ||
		!deepseekPreflightReserveCovers(a.ReserveUSDCents[0], a.ObservedInputStopTokens[0], deepseekPreflightMaxOutput, deepseekExtraReserveMax) ||
		!deepseekPreflightReserveCovers(a.ReserveUSDCents[1], a.ObservedInputStopTokens[1], deepseekPreflightMaxOutput, deepseekExtraReserveMax) {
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
	req1EchoObserved := false
	defer func() {
		verdict, reason := deepseekPreflightVerdictPass, ""
		if err != nil {
			verdict, reason = "STOPPED", err.Error()
		} else if !req1EchoObserved {
			verdict = deepseekPreflightVerdictPassNoEcho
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
	var prevEcho protocol.Echo
	defer clearProtocolEcho(&prevEcho)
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
		payload, limit, err := buildDeepSeekPreflightChatRequest(toolID, assistantText)
		if err != nil {
			return dir, ErrPreflightRequestBytesRefused
		}
		publicBody, err := buildDeepSeekCoreWirePreview(payload)
		if err != nil {
			return dir, ErrPreflightRequestBytesRefused
		}
		var reqEcho []protocol.Echo
		echoSentBytes := 0
		if slot == 1 {
			if req1EchoObserved {
				if prevEcho.IsZero() || prevEcho.Kind() != config.ReasoningEchoContent || len(prevEcho.Data()) == 0 {
					return dir, errors.New("PREFLIGHT_MISSING_PREV_ECHO")
				}
				// Aligned with [0:system, 1:user, 2:assistant, 3:tool] in RAM only.
				reqEcho = []protocol.Echo{{}, {}, cloneProtocolEcho(prevEcho), {}}
				echoSentBytes = len(prevEcho.Data())
			} else {
				if !prevEcho.IsZero() {
					clearProtocolEcho(&prevEcho)
					return dir, errors.New("PREFLIGHT_UNEXPECTED_PREV_ECHO")
				}
				// Upstream omitted reasoning_content on Req 1: send the public
				// tool call and tool result without fabricating reasoning_content.
				reqEcho = nil
				echoSentBytes = 0
			}
		}
		outboundBody, err := buildDeepSeekCoreWirePreviewWithEcho(payload, reqEcho)
		if err != nil || len(outboundBody) > limit {
			clearEchoSlice(reqEcho)
			return dir, ErrPreflightRequestBytesRefused
		}
		inputBound := max(int64(len(outboundBody))+32, a.ObservedInputStopTokens[slot])
		if !deepseekPreflightReserveCovers(cents, inputBound, deepseekPreflightMaxOutput, deepseekExtraReserveMax) {
			clearEchoSlice(reqEcho)
			return dir, errors.New("PREFLIGHT_RESERVE_INSUFFICIENT")
		}
		id := fmt.Sprintf("exp002r-deepseek-%s-%d", filepath.Base(dir)[:32], slot+1)
		prefix := fmt.Sprint(slot + 1)
		if p.save(dir, prefix+"-reserved", struct {
			RequestID       string    `json:"request_id"`
			BodySHA256      string    `json:"body_sha256"`
			InputBytes      int       `json:"input_bytes"`
			EchoSentBytes   int       `json:"echo_sent_bytes,omitempty"`
			MaxOutputTokens int       `json:"max_output_tokens"`
			ReservedAtUTC   time.Time `json:"reserved_at_utc"`
			ReserveUSDCents int64     `json:"reserve_usd_cents"`
		}{id, sha256Hex(publicBody), len(outboundBody), echoSentBytes, deepseekPreflightMaxOutput, p.now().UTC(), cents}) != nil {
			clearEchoSlice(reqEcho)
			return dir, errors.New("PREFLIGHT_RESERVATION_NOT_DURABLE")
		}
		reserved += cents
		if !p.now().Before(a.ExpiresAt) {
			clearEchoSlice(reqEcho)
			return dir, errors.New("PREFLIGHT_APPROVAL_EXPIRED")
		}
		result, nextID, nextText, nextEcho := p.request(ctx, a, key, id, slot, payload, reqEcho)
		clearEchoSlice(reqEcho)
		result.EchoSentBytes = echoSentBytes
		result.ObservedAtUTC = p.now().UTC()
		if p.save(dir, prefix+"-result", result) != nil {
			clearProtocolEcho(&nextEcho)
			return dir, errors.New("PREFLIGHT_RESULT_NOT_DURABLE")
		}
		if result.Check != "OK" {
			clearProtocolEcho(&nextEcho)
			return dir, errors.New(result.Check)
		}
		if slot == 0 {
			req1EchoObserved = result.EchoObserved && result.EchoBytes > 0
		}
		clearProtocolEcho(&prevEcho)
		toolID, assistantText, prevEcho = nextID, nextText, nextEcho
	}
	return dir, nil
}

func (p deepseekPreflight) request(ctx context.Context, a deepseekPreflightApproval, key, id string, slot int, payload OpenAIChatRequest, reqEcho []protocol.Echo) (deepseekPreflightReceipt, string, string, protocol.Echo) {
	receipt := deepseekPreflightReceipt{
		RequestID:           id,
		RouteIdentityStatus: RouteIdentityUnverified,
		ActualCostStatus:    "UNKNOWN_PENDING_RECONCILIATION",
	}
	u, err := parseStage1DeepSeekEndpoint(a.Endpoint)
	if err != nil {
		receipt.Check = "ENDPOINT_INVALID"
		return receipt, "", "", protocol.Echo{}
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
	res, callErr := executeDeepSeekViaCoreProvider(
		ctx,
		u,
		transport,
		key,
		a.ExpectedResponseModel,
		a.ExpectedResponseModel,
		id,
		"exp002r/preflight/deepseek",
		payload,
		reqEcho,
		[]string{preflightTool},
		deepseekPreflightMaxOutput,
		120*time.Second,
	)
	receipt.HTTPStatus = res.HTTPStatus
	receipt.ResponseMedia = res.ResponseMedia
	receipt.UsedSSE = res.UsedSSE
	receipt.ResponseMetadata = res.ResponseMetadata
	receipt.ReportedModel = res.ReportedModel
	receipt.FinishReason = res.FinishReason
	receipt.Usage = res.ObservedUsage
	receipt.UsageKeys = res.UsageKeys
	receipt.UsageFaults = res.UsageFaults
	receipt.UsageAnomalyFlags = res.UsageAnomalyFlags
	receipt.StrippedHiddenFields = res.StrippedHiddenFields
	receipt.EchoObserved = res.EchoObserved
	receipt.EchoBytes = res.EchoBytes
	receipt.ToolCallCount = res.ToolCallCount
	if callErr != nil {
		clearProtocolEcho(&res.Echo)
		switch {
		case res.HTTPStatus == 0:
			receipt.Check = "TRANSPORT_ERROR"
		case callErr.Error() == "DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION":
			receipt.Check = "CREDENTIAL_REFLECTED"
		case callErr.Error() == "DEEPSEEK_HIDDEN_REASONING_DETECTED":
			receipt.Check = "HIDDEN_REASONING_DETECTED"
		case callErr.Error() == "DEEPSEEK_THINKING_NOT_DISABLED":
			receipt.Check = "THINKING_NOT_DISABLED"
		case callErr.Error() == "DEEPSEEK_HTTP_BILLING_UNCONFIRMED" && res.HTTPStatus != http.StatusOK:
			receipt.Check = fmt.Sprintf("HTTP_%d", res.HTTPStatus)
		case errors.Is(callErr, errDeepSeekContent):
			receipt.ContentFaults = []string{extractDeepSeekContentFault(callErr)}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
		default:
			receipt.Check = callErr.Error()
		}
		return receipt, "", "", protocol.Echo{}
	}
	if res.ObservedUsage != nil && res.ObservedUsage.Prompt > a.ObservedInputStopTokens[slot] {
		clearProtocolEcho(&res.Echo)
		receipt.Check = "OBSERVED_INPUT_EXCEEDED_STOP_THRESHOLD"
		return receipt, "", "", protocol.Echo{}
	}
	if res.Usage != nil {
		if res.Usage.Extra > deepseekExtraReserveMax {
			clearProtocolEcho(&res.Echo)
			receipt.Check = "OBSERVED_EXTRA_TOKENS_EXCEEDED_RESERVATION"
			return receipt, "", "", protocol.Echo{}
		}
		if !deepseekPreflightReserveCovers(a.ReserveUSDCents[slot], res.Usage.Prompt, res.Usage.Completion, res.Usage.Extra) {
			clearProtocolEcho(&res.Echo)
			receipt.Check = "OBSERVED_USAGE_EXCEEDED_RESERVE"
			return receipt, "", "", protocol.Echo{}
		}
	}
	if slot == 0 {
		if res.FinishReason != "tool_calls" || len(res.Message.ToolCalls) != 1 {
			clearProtocolEcho(&res.Echo)
			receipt.ContentFaults = []string{"req1_expected_single_tool_call"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", "", protocol.Echo{}
		}
		tc := res.Message.ToolCalls[0]
		schemas := openAIToolSchemas(StandardOpenAITools([]string{preflightTool}))
		call := ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)}
		if tc.Type != "function" || tc.Function.Name != preflightTool || validateOpenAIToolCall(call, schemas[preflightTool]) != nil {
			clearProtocolEcho(&res.Echo)
			receipt.ContentFaults = []string{"req1_tool_call_schema_invalid"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", "", protocol.Echo{}
		}
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil || args.Path != "PREFLIGHT.txt" {
			clearProtocolEcho(&res.Echo)
			receipt.ContentFaults = []string{"req1_tool_call_path_mismatch"}
			receipt.Check = "CONTENT_PROTOCOL_INVALID"
			return receipt, "", "", protocol.Echo{}
		}
		if !res.Echo.IsZero() || res.EchoObserved || res.EchoBytes > 0 {
			if res.Echo.IsZero() || res.Echo.Kind() != config.ReasoningEchoContent || len(res.Echo.Data()) == 0 || !res.EchoObserved || res.EchoBytes != len(res.Echo.Data()) {
				clearProtocolEcho(&res.Echo)
				receipt.ContentFaults = []string{"req1_invalid_thinking_echo"}
				receipt.Check = "THINKING_ECHO_INVALID"
				return receipt, "", "", protocol.Echo{}
			}
			receipt.Check = "OK"
			return receipt, tc.ID, res.Message.Content, res.Echo
		}
		// Optional Echo alignment with LC Core: when upstream omits
		// reasoning_content on Req 1, require verified SSE + HTTP 200 + Usage
		// and continue without fabricating Echo.
		if res.HTTPStatus != http.StatusOK || !res.UsedSSE || res.Usage == nil || res.ObservedUsage == nil {
			clearProtocolEcho(&res.Echo)
			receipt.ContentFaults = []string{"req1_no_echo_requires_sse"}
			receipt.Check = "SSE_REQUIRED_WITHOUT_ECHO"
			return receipt, "", "", protocol.Echo{}
		}
		receipt.Check = "OK"
		return receipt, tc.ID, res.Message.Content, protocol.Echo{}
	}
	req2SawEcho := !res.Echo.IsZero() || res.EchoObserved || res.EchoBytes > 0
	clearProtocolEcho(&res.Echo)
	if len(reqEcho) == 0 {
		if req2SawEcho {
			receipt.ContentFaults = []string{"req2_unexpected_echo_on_no_echo_path"}
			receipt.Check = "UNEXPECTED_ECHO_ON_NO_ECHO_PATH"
			return receipt, "", "", protocol.Echo{}
		}
		if res.HTTPStatus != http.StatusOK || !res.UsedSSE || res.Usage == nil || res.ObservedUsage == nil {
			receipt.ContentFaults = []string{"req2_no_echo_requires_sse"}
			receipt.Check = "SSE_REQUIRED_WITHOUT_ECHO"
			return receipt, "", "", protocol.Echo{}
		}
	}
	if res.FinishReason != "stop" || len(res.Message.ToolCalls) != 0 || strings.TrimSpace(res.Message.Content) == "" {
		receipt.ContentFaults = []string{"req2_expected_nonempty_final_text"}
		receipt.Check = "CONTENT_PROTOCOL_INVALID"
		return receipt, "", "", protocol.Echo{}
	}
	receipt.Check = "OK"
	return receipt, "", "", protocol.Echo{}
}

// --- DeepSeek Stage 1 Live Entry Point ---

func newStage1DeepSeekFixtureProxy(raw string, cert *x509.Certificate, expectedResponseModel, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	return newStage1DeepSeekFixtureProxyWithMeter(raw, cert, expectedResponseModel, deepseekFixtureMeter, statePath, cfg)
}

func newStage1DeepSeekThinkingFixtureProxy(raw string, cert *x509.Certificate, expectedResponseModel, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	return newStage1DeepSeekFixtureProxyWithMeter(raw, cert, expectedResponseModel, deepseekThinkingFixtureMeter, statePath, cfg)
}

func deepseekThinkingReserveValid(meterVersion string, reserve int64) bool {
	if isDeepSeekThinkingMeter(meterVersion) {
		return reserve >= 0 && reserve <= deepseekExtraReserveMax
	}
	return reserve == 0
}

func newStage1DeepSeekFixtureProxyWithMeter(raw string, cert *x509.Certificate, expectedResponseModel, meterVersion, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || cert == nil || cfg.Open != OpenCreate || !deepseekThinkingReserveValid(meterVersion, cfg.ThinkingReserveTokens) ||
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
	return openStage1DeepSeekProxy(endpoint, transport, haikuFixtureCredential, expectedResponseModel, meterVersion,
		fmt.Sprintf("%s#cert-sha256=%x", endpoint, pin), statePath, cfg)
}

func newStage1DeepSeekLiveProxy(raw, credential, expectedResponseModel string, roots *x509.CertPool, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := parseStage1DeepSeekEndpoint(raw)
	if err != nil || cfg.Open != OpenCreate || !deepseekThinkingReserveValid(deepseekLiveMeter, cfg.ThinkingReserveTokens) ||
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
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Authorization", "Bearer "+credential)
		return transport.RoundTrip(req)
	})
	if err != nil {
		return nil, err
	}
	p.credential = credential
	p.expectedResponseModel = expectedResponseModel
	p.deepseekEndpoint = endpoint
	p.deepseekTransport = transport
	if isDeepSeekThinkingMeter(version) {
		p.armEcho = newDeepSeekArmEchoStore()
	}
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
		EchoPolicy            string          `json:"echo_policy"`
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
		EchoPolicy:            deepseekStage1EchoPolicy,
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

// stage1bPreflightPassed enforces Stage 1B's stricter preflight gate: exact
// executable SHA-256 binding, verified live SSE (text/event-stream) on both
// synthetic preflight exchanges, and strict consistency between the terminal
// verdict and Core Echo evidence:
//   - PROTOCOL_PASS requires non-empty Req 1 Echo and exact byte-for-byte Req 2 replay.
//   - PROTOCOL_PASS_NO_ECHO requires zero Echo on Req 1/Req 2 plus verified HTTP 200,
//     SSE, complete Usage, tool_calls->stop round-trip on Req 1 and Req 2.
func (s deepseekStage1) stage1bPreflightPassed(id, endpoint, model, bin string) bool {
	dir := filepath.Join(s.preflightRoot, sha256Hex([]byte(id)))
	tb, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if err != nil {
		return false
	}
	var t struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(tb, &t) != nil || (t.Verdict != deepseekPreflightVerdictPass && t.Verdict != deepseekPreflightVerdictPassNoEcho) {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, "claim.json"))
	if err != nil {
		return false
	}
	var c struct {
		Approval deepseekPreflightApproval `json:"approval"`
	}
	if json.Unmarshal(b, &c) != nil ||
		c.Approval.AuthorizationID != id ||
		c.Approval.Endpoint != endpoint ||
		c.Approval.ExpectedResponseModel != model ||
		c.Approval.ExecutableSHA256 != bin {
		return false
	}
	var recs [2]deepseekPreflightReceipt
	for i, slot := range []string{"1", "2"} {
		rb, rerr := os.ReadFile(filepath.Join(dir, slot+"-result.json"))
		if rerr != nil {
			return false
		}
		if json.Unmarshal(rb, &recs[i]) != nil || recs[i].Check != "OK" || !recs[i].UsedSSE {
			return false
		}
	}
	switch t.Verdict {
	case deepseekPreflightVerdictPass:
		// Full Echo round-trip verdict MUST prove non-empty Req 1 Echo and exact Req 2 replay.
		return recs[0].EchoObserved && recs[0].EchoBytes > 0 && recs[1].EchoSentBytes == recs[0].EchoBytes
	case deepseekPreflightVerdictPassNoEcho:
		// No-Echo verdict MUST NOT masquerade as Echo present on either turn and
		// MUST prove complete HTTP 200 + SSE + valid Usage + tool_calls(1)->stop(0).
		return !recs[0].EchoObserved && recs[0].EchoBytes == 0 && recs[0].EchoSentBytes == 0 &&
			!recs[1].EchoObserved && recs[1].EchoBytes == 0 && recs[1].EchoSentBytes == 0 &&
			recs[0].HTTPStatus == http.StatusOK && recs[1].HTTPStatus == http.StatusOK &&
			validDeepSeekNoEchoPreflightReceiptUsage(recs[0]) && validDeepSeekNoEchoPreflightReceiptUsage(recs[1]) &&
			recs[0].FinishReason == "tool_calls" && recs[0].ToolCallCount == 1 &&
			recs[1].FinishReason == "stop" && recs[1].ToolCallCount == 0
	default:
		return false
	}
}

func validDeepSeekNoEchoPreflightReceiptUsage(r deepseekPreflightReceipt) bool {
	if len(r.UsageFaults) > 0 || len(r.ContentFaults) > 0 || len(r.StrippedHiddenFields) > 0 || r.Usage == nil {
		return false
	}
	u := r.Usage
	if u.Prompt <= 0 || u.Completion <= 0 || u.Total <= 0 {
		return false
	}
	sum, ok := checkedAdd(u.Prompt, u.Completion)
	if !ok || u.ComputedTotal != sum {
		return false
	}
	if u.UnattributedExtra < 0 || u.UnattributedExtra > deepseekExtraReserveMax {
		return false
	}
	tot, ok := checkedAdd(sum, u.UnattributedExtra)
	if !ok || u.Total != tot {
		return false
	}
	if u.WireTotal != nil && *u.WireTotal != u.Total {
		return false
	}
	if u.Reasoning != nil && (*u.Reasoning < 0 || *u.Reasoning > u.Completion) {
		return false
	}
	if u.ReasoningCounterPresent != (u.Reasoning != nil) {
		return false
	}
	if u.Cached != nil && (*u.Cached < 0 || *u.Cached > u.Prompt) {
		return false
	}
	if u.CacheMiss != nil && (*u.CacheMiss < 0 || *u.CacheMiss > u.Prompt) {
		return false
	}
	if u.Cached != nil && u.CacheMiss != nil {
		cacheSum, ok := checkedAdd(*u.Cached, *u.CacheMiss)
		if !ok || cacheSum != u.Prompt {
			return false
		}
	}
	if u.CacheCounterPresent != (u.Cached != nil || u.CacheMiss != nil) {
		return false
	}
	return true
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
		ThinkingReserveTokens:   deepseekExtraReserveMax,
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

// --- DeepSeek Stage 1B Live Entry Point (t0 Harness-Controlled Baseline) ---

// DefaultDeepSeekStage1BBudgetSpec returns the audited Stage 1B budget for the
// frozen 20-task corpus (17 eligible paired-fork tasks + 3 negative controls,
// 0 prefork LLM calls because t0 is harness-reproduced, 17 * 3 * 15 = 765 max
// requests, serial concurrency=1, AllowPaidNetwork=false).
func DefaultDeepSeekStage1BBudgetSpec() StageBudgetSpec {
	return StageBudgetSpec{
		Stage:                   "paired_fork_pilot_stage1b_t0",
		ForkCount:               17,
		ForklessAllowance:       3,
		PreforkMaxSteps:         0,
		BranchCount:             3,
		MaxStepsPerBranch:       15,
		RecoveryTaskAllowance:   0,
		MaxRecoveryRetries:      0,
		PreforkMaxRequests:      0,
		BranchMaxRequests:       765,
		RecoveryReserveRequests: 0,
		MaxRequests:             765,
		MaxRequestsPerTask:      45,
		MaxTokens:               20_000_000,
		MaxTokensPerBranch:      600_000,
		MaxCostUSD:              15.00,
		WorstCaseInputUSDPer1M:  0.56,
		WorstCaseOutputUSDPer1M: 0.84,
		MaxConcurrency:          1,
		TrialTimeoutSeconds:     900,
		RequestTimeoutSeconds:   120,
		AllowPaidNetwork:        false,
	}
}

type deepseekStage1BApproval struct {
	Schema                   string    `json:"schema"`
	AuthorizationID          string    `json:"authorization_id"`
	RiskAcceptance           string    `json:"risk_acceptance"`
	ExecutableSHA256         string    `json:"executable_sha256"`
	Endpoint                 string    `json:"endpoint"`
	ExpectedResponseModel    string    `json:"expected_response_model"`
	CorpusManifestSHA256     string    `json:"corpus_manifest_sha256"`
	PreflightAuthorizationID string    `json:"preflight_authorization_id"`
	CanaryAuthorizationID    string    `json:"canary_authorization_id"`
	IssuedAt                 time.Time `json:"issued_at"`
	ExpiresAt                time.Time `json:"expires_at"`
	MaxRequests              int       `json:"max_requests"`
	MaxTokens                int64     `json:"max_tokens"`
	MaxTokensPerBranch       int64     `json:"max_tokens_per_branch"`
	MaxCostUSD               float64   `json:"max_cost_usd"`
	WorstCaseInputUSDPer1M   float64   `json:"worst_case_input_usd_per_1m"`
	WorstCaseOutputUSDPer1M  float64   `json:"worst_case_output_usd_per_1m"`
}

type deepseekStage1B struct {
	root          string
	preflightRoot string
	canaryRoot    string
	now           func() time.Time
	key           func() string
	roots         *x509.CertPool
	record        func(string, []byte) error
}

// DescribeDeepSeekStage1B verifies CGO kernel sandbox, 123/123 corpus manifest,
// and emits the canonical synthetic Stage 1B Core provider/openai SSE wire
// request without touching any approval, credential, or network socket.
func DescribeDeepSeekStage1B(w io.Writer, corpusRoot string) error {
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
	b := DefaultDeepSeekStage1BBudgetSpec()
	return json.NewEncoder(w).Encode(struct {
		Schema                  string          `json:"schema"`
		ForkProtocol            string          `json:"fork_protocol"`
		ForkPointKind           string          `json:"fork_point_kind"`
		StatisticalClaimAllowed bool            `json:"statistical_claim_allowed"`
		Model                   string          `json:"model"`
		ModelConfig             ModelConfig     `json:"model_config"`
		EchoPolicy              string          `json:"echo_policy"`
		ExecutableSHA256        string          `json:"executable_sha256"`
		CorpusManifestSHA256    string          `json:"corpus_manifest_sha256"`
		CorpusFilesVerified     int             `json:"corpus_files_verified"`
		SandboxInfo             SandboxInfo     `json:"sandbox_info"`
		SampleRequestSHA256     string          `json:"sample_request_sha256"`
		SampleRequestBytes      int             `json:"sample_request_bytes"`
		SampleRequestJSON       json.RawMessage `json:"sample_request_json"`
		MaxOutputTokens         int             `json:"max_output_tokens"`
		MaxRequests             int             `json:"max_requests"`
		PreforkMaxSteps         int             `json:"prefork_max_steps"`
		MaxStepsPerBranch       int             `json:"max_steps_per_branch"`
		RequestTimeoutSeconds   int             `json:"request_timeout_seconds"`
	}{
		Schema:                  deepseekStage1BApprovalSchema,
		ForkProtocol:            ForkProtocolStage1BBaselineT0,
		ForkPointKind:           ForkPointKindHarnessBaselineT0,
		StatisticalClaimAllowed: false,
		Model:                   deepseekPreflightModel,
		ModelConfig:             Stage1DeepSeekModelConfig(),
		EchoPolicy:              deepseekStage1EchoPolicy,
		ExecutableSHA256:        executable,
		CorpusManifestSHA256:    sha256Hex(manifest),
		CorpusFilesVerified:     verifiedFiles,
		SandboxInfo:             sandboxInfo,
		SampleRequestSHA256:     sha256Hex(sampleReq),
		SampleRequestBytes:      len(sampleReq),
		SampleRequestJSON:       json.RawMessage(sampleReq),
		MaxOutputTokens:         deepseekStage1MaxOutput,
		MaxRequests:             b.MaxRequests,
		PreforkMaxSteps:         b.PreforkMaxSteps,
		MaxStepsPerBranch:       b.MaxStepsPerBranch,
		RequestTimeoutSeconds:   b.RequestTimeoutSeconds,
	})
}

// RunDeepSeekStage1B runs the frozen 20-task Stage 1B (t0 harness-controlled
// baseline) queue once against the approved DeepSeek OpenAI Chat Completions
// endpoint, requiring BOTH a passed Preflight AND a passed Stage 1B Canary.
func RunDeepSeekStage1B(ctx context.Context, corpusRoot string) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("STAGE1B_OS_HOME_UNAVAILABLE")
	}
	s := deepseekStage1B{
		root:          filepath.Join(account.HomeDir, deepseekStage1BStateDir),
		preflightRoot: filepath.Join(account.HomeDir, deepseekPreflightStateDir),
		canaryRoot:    filepath.Join(account.HomeDir, deepseekStage1BCanaryStateDir),
		now:           time.Now,
		key:           func() string { return os.Getenv(haikuKeyEnv) },
		record:        writeExclusiveRecord,
	}
	return s.run(ctx, corpusRoot)
}

func (s deepseekStage1B) loadApproval() (deepseekStage1BApproval, []byte, error) {
	var a deepseekStage1BApproval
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
	defB := DefaultDeepSeekStage1BBudgetSpec()
	if a.Schema != deepseekStage1BApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.PreflightAuthorizationID) ||
		!preflightAuthIDPattern.MatchString(a.CanaryAuthorizationID) ||
		binErr != nil || a.ExecutableSHA256 != bin || !deepseekModelApproved(a.ExpectedResponseModel) ||
		!preflightSHAPattern.MatchString(a.CorpusManifestSHA256) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.MaxRequests != defB.MaxRequests ||
		a.MaxTokens <= 0 || a.MaxTokensPerBranch <= 0 || a.MaxTokensPerBranch > a.MaxTokens ||
		a.WorstCaseInputUSDPer1M < deepseekCatalogInputUSDPer1M || a.WorstCaseOutputUSDPer1M < deepseekCatalogOutputUSDPer1M {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	if _, err := parseStage1DeepSeekEndpoint(a.Endpoint); err != nil {
		return a, nil, ErrHaikuStage1ApprovalInvalid
	}
	return a, b, nil
}

func (s deepseekStage1B) canaryPassed(canaryID, preflightID, endpoint, model, bin string) bool {
	dir := filepath.Join(s.canaryRoot, sha256Hex([]byte(canaryID)))
	b, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if err != nil {
		return false
	}
	var t struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(b, &t) != nil || t.Verdict != CanaryVerdictFullChainPass {
		return false
	}
	b, err = os.ReadFile(filepath.Join(dir, "claim.json"))
	if err != nil {
		return false
	}
	var c struct {
		Approval deepseekStage1BCanaryApproval `json:"approval"`
	}
	return json.Unmarshal(b, &c) == nil &&
		c.Approval.AuthorizationID == canaryID &&
		c.Approval.PreflightAuthorizationID == preflightID &&
		c.Approval.Endpoint == endpoint &&
		c.Approval.ExpectedResponseModel == model &&
		c.Approval.ExecutableSHA256 == bin
}

func (s deepseekStage1B) budget(a deepseekStage1BApproval) (StageBudgetSpec, ProxyConfig, error) {
	b := DefaultDeepSeekStage1BBudgetSpec()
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
		ThinkingReserveTokens:   deepseekExtraReserveMax,
		MaxConcurrency:          1,
		RequestTimeout:          time.Duration(b.RequestTimeoutSeconds) * time.Second,
	}, nil
}

func (s deepseekStage1B) save(dir, name string, v any, key string) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	if key != "" && bytes.Contains(data, []byte(key)) {
		return errors.New("STAGE1B_RECORD_WOULD_CONTAIN_CREDENTIAL")
	}
	return s.record(filepath.Join(dir, name+".json"), data)
}

func (s deepseekStage1B) run(ctx context.Context, corpusRoot string) (dir string, err error) {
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
	if !(deepseekStage1{preflightRoot: s.preflightRoot}).stage1bPreflightPassed(a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ExecutableSHA256) {
		return "", ErrHaikuStage1PreflightNotMet
	}
	if !s.canaryPassed(a.CanaryAuthorizationID, a.PreflightAuthorizationID, a.Endpoint, a.ExpectedResponseModel, a.ExecutableSHA256) {
		return "", ErrDeepSeekStage1BCanaryNotMet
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
		return "", errors.New("STAGE1B_CLAIM_FAILED")
	}
	if syncDir(s.root) != nil || s.save(dir, "claim", struct {
		Approval       deepseekStage1BApproval `json:"approval"`
		ApprovalSHA256 string                  `json:"approval_sha256"`
		ClaimedAtUTC   time.Time               `json:"claimed_at_utc"`
	}{a, sha256Hex(raw), s.now().UTC()}, "") != nil {
		return dir, errors.New("STAGE1B_CLAIM_NOT_DURABLE")
	}
	key := s.key()
	var report *PairedForkRunReport
	defer func() {
		t := struct {
			Verdict      string `json:"verdict"`
			Reason       string `json:"reason,omitempty"`
			ForkProtocol string `json:"fork_protocol"`
			RunStatus    string `json:"run_status,omitempty"`
			Halted       bool   `json:"proxy_halted,omitempty"`
			HaltNote     string `json:"proxy_halt_reason,omitempty"`
		}{Verdict: "COMPLETED", ForkProtocol: ForkProtocolStage1BBaselineT0}
		if err != nil {
			t.Verdict, t.Reason = "STOPPED", err.Error()
		}
		if report != nil {
			t.RunStatus, t.Halted, t.HaltNote = report.RunStatus, report.ProxyHalted, report.ProxyHaltReason
		}
		if s.save(dir, "terminal", t, key) != nil {
			err = errors.New("STAGE1B_TERMINAL_NOT_DURABLE_INSPECT_LEDGER")
		}
	}()
	if len(key) < 16 || !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	cfg.RunID = "exp002r-deepseek-stage1b-" + claim[:16]
	cfg.RegistryDir = filepath.Join(dir, "registry")
	proxy, err := newStage1DeepSeekLiveProxy(a.Endpoint, key, a.ExpectedResponseModel, s.roots, filepath.Join(dir, "ledger", "state.json"), cfg)
	if err != nil {
		return dir, err
	}
	work, err := os.MkdirTemp("", "exp002r-deepseek-stage1b-*")
	if err != nil {
		return dir, err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	r, runErr := RunStage1PairedFork(ctx, ExecutorConfig{
		CorpusRoot:   corpusRoot,
		Proxy:        proxy,
		WorkRootDir:  filepath.Join(work, "tasks"),
		Budget:       b,
		RandomSeed:   deepseekStage1BSeed,
		ForkProtocol: ForkProtocolStage1BBaselineT0,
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
		return dir, errors.New("STAGE1B_RUN_INVARIANT_FAILED")
	}
	for _, t := range r.Tasks {
		if t.ForkPointKind != ForkPointKindHarnessBaselineT0 || t.PreforkRequests != 0 || !t.PreforkPrecedentIsolated || t.PreforkExposureAuditCount != 0 {
			return dir, errors.New("STAGE1B_PREFORK_ISOLATION_INVARIANT_FAILED")
		}
	}
	return dir, nil
}
