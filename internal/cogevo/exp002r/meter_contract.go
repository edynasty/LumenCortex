package exp002r

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	mockChatRoute = "/v1/chat/completions"
	fixtureMeter  = "loopback-fixture-v1"
	researchMeter = "research-mock-v1"
	picosPerUSD   = 1_000_000_000_000
)

// MeterContract is a versioned local assumption, not supplier pricing or
// evidence that a loopback address is trustworthy. The version fixes request
// framing, one nonstreamed response per request, cache/extra accounting, and
// the same billable-usage rules on both successes and errors. No retry/fallback.
// Rates are USD picos per token. Cached prompt tokens are subsets charged at
// the full input rate; distinct extra tokens are charged at the output rate.
type MeterContract struct {
	Version             string `json:"version"`
	Model               string `json:"model"`
	Route               string `json:"route"`
	InputPicosPerToken  int64  `json:"inputPicosPerToken"`
	OutputPicosPerToken int64  `json:"outputPicosPerToken"`
	ExtraTokenMax       int64  `json:"extraTokenMax"`
}

// TokenBounds are separately enforced; surplus input capacity cannot cover an
// output overrun (or vice versa).
type TokenBounds struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Extra  int64 `json:"extra"`
}

// ProviderUsage is exactly the mock-reported counts, not a bill or part of the
// local quota until it settles. Cached and Reasoning are subsets of Prompt and
// Completion, respectively. Extra is distinct, if explicitly reported (or
// conservatively booked as unattributed_extra_tokens when wire_total_tokens >
// prompt_tokens + completion_tokens).
type ProviderUsage struct {
	Prompt                   int64 `json:"prompt"`
	Cached                   int64 `json:"cached"`
	CacheWrite               int64 `json:"cacheWrite,omitempty"`               // native Messages only; a disjoint subset of Prompt from Cached (cache reads)
	CacheCounterObserved     bool  `json:"cacheCounterObserved,omitempty"`     // true when provider explicitly reported a cache counter field
	ReasoningCounterObserved bool  `json:"reasoningCounterObserved,omitempty"` // true when provider explicitly reported reasoning_tokens
	UsedSSE                  bool  `json:"usedSse,omitempty"`                  // true when upstream delivered this completion over text/event-stream SSE
	Completion               int64 `json:"completion"`
	Reasoning                int64 `json:"reasoning"`
	Extra                    int64 `json:"extra"`
	Total                    int64 `json:"total"`
	WireTotal                int64 `json:"wireTotal,omitempty"`
	ComputedTotal            int64 `json:"computedTotal,omitempty"`
	AuxCostFieldObserved     bool  `json:"auxCostFieldObserved,omitempty"`
	WireTotalExceedsSum      bool  `json:"wireTotalExceedsSum,omitempty"`
}

func (u ProviderUsage) usageAnomalyFlags() []string {
	var flags []string
	if u.AuxCostFieldObserved {
		flags = append(flags, "aux_cost_field_present")
	}
	if u.WireTotalExceedsSum {
		flags = append(flags, "wire_total_exceeds_sum")
	}
	return flags
}

// decimalUnits converts the legacy float configuration API once, using its
// shortest round-trip decimal, and rejects values that can't be represented
// exactly at the chosen precision. No billing or comparison uses float math.
func decimalUnits(value float64, digits int) (int64, error) {
	if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, ErrInvalidCostPolicy
	}
	whole, fraction, _ := strings.Cut(strconv.FormatFloat(value, 'f', -1, 64), ".")
	if len(fraction) > digits {
		return 0, ErrInvalidCostPolicy
	}
	n, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", digits-len(fraction)), 10, 64)
	if err != nil || n <= 0 {
		return 0, ErrInvalidCostPolicy
	}
	return n, nil
}

func checkedAdd(a, b int64) (int64, bool) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}

func sumTokens(a, b, c int64) (int64, bool) {
	s, ok := checkedAdd(a, b)
	if !ok {
		return 0, false
	}
	return checkedAdd(s, c)
}

func (m MeterContract) cost(input, output, extra int64) (int64, bool) {
	out, ok := checkedAdd(output, extra)
	if !ok || input < 0 || m.InputPicosPerToken <= 0 || m.OutputPicosPerToken <= 0 ||
		input > math.MaxInt64/m.InputPicosPerToken || out > math.MaxInt64/m.OutputPicosPerToken {
		return 0, false
	}
	return checkedAdd(input*m.InputPicosPerToken, out*m.OutputPicosPerToken)
}

// parseObject rejects duplicate and case-colliding keys before unmarshalling
// any metering fields. It accepts exactly one UTF-8 JSON object.
func parseObject(raw []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("INVALID_JSON_UTF8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("JSON_MUST_BE_OBJECT")
	}
	values := make(map[string]json.RawMessage)
	seen := make(map[string]bool)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errors.New("INVALID_JSON_KEY")
		}
		folded := strings.ToLower(key)
		if seen[folded] {
			return nil, errors.New("DUPLICATE_OR_CASE_COLLIDING_KEY")
		}
		seen[folded] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, errors.New("INVALID_JSON_VALUE")
		}
		values[key] = value
	}
	if _, err := d.Token(); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("TRUNCATED_OR_TRAILING_JSON")
	}
	return values, nil
}

func nonNegInt(raw json.RawMessage) (int64, bool) {
	// JSON validity is checked by parseObject. ParseInt rejects floats,
	// exponents, strings and out-of-range integers.
	if len(raw) == 0 || raw[0] == '-' {
		return 0, false
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	return n, err == nil
}

func (m MeterContract) request(raw []byte) ([]byte, TokenBounds, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return nil, TokenBounds{}, err
	}
	var model string
	if json.Unmarshal(obj["model"], &model) != nil || model == "" {
		return nil, TokenBounds{}, errors.New("INVALID_MODEL_FIELD")
	}
	if model != m.Model {
		return nil, TokenBounds{}, errors.New("MODEL_LOCK_VIOLATION")
	}
	for key := range obj {
		switch key {
		case "model", "max_tokens", "messages", "tools", "temperature", "stream", "thinking":
		case "reasoning_effort":
			if !isDeepSeekThinkingMeter(m.Version) {
				return nil, TokenBounds{}, errors.New("UNSUPPORTED_REQUEST_FIELD")
			}
		default:
			return nil, TokenBounds{}, errors.New("UNSUPPORTED_REQUEST_FIELD")
		}
	}
	if stream, ok := obj["stream"]; ok && string(stream) != "false" {
		return nil, TokenBounds{}, errors.New("STREAMING_REQUEST_BLOCKED")
	}
	out, ok := nonNegInt(obj["max_tokens"])
	if !ok && obj["max_tokens"] == nil {
		return nil, TokenBounds{}, errors.New("MISSING_MAX_TOKENS_BOUND")
	}
	if !ok || out < 1 || out > 65_536 || (m.Version == researchMeter && out < 64) {
		return nil, TokenBounds{}, errors.New("OUT_OF_RANGE_MAX_TOKENS_BOUND")
	}
	if isDeepSeekThinkingMeter(m.Version) {
		encoded, present := obj["thinking"]
		if !present {
			return nil, TokenBounds{}, errors.New("UNSUPPORTED_THINKING_MODE")
		}
		thinking, err := parseObject(encoded)
		if err != nil || len(thinking) != 1 || string(thinking["type"]) != `"enabled"` {
			return nil, TokenBounds{}, errors.New("UNSUPPORTED_THINKING_MODE")
		}
		var eff string
		if rawEff, hasEff := obj["reasoning_effort"]; !hasEff || json.Unmarshal(rawEff, &eff) != nil || !isValidDeepSeekEnabledEffort(eff) {
			return nil, TokenBounds{}, errors.New("UNSUPPORTED_THINKING_MODE")
		}
	} else {
		// Gate A / Haiku / disabled-thinking fixture meters require thinking to be explicitly disabled.
		if encoded, present := obj["thinking"]; present {
			thinking, err := parseObject(encoded)
			if err != nil || len(thinking) != 1 || string(thinking["type"]) != `"disabled"` {
				return nil, TokenBounds{}, errors.New("UNSUPPORTED_THINKING_MODE")
			}
		} else if _, hasTools := obj["tools"]; hasTools {
			return nil, TokenBounds{}, errors.New("THINKING_MODE_NOT_DISABLED")
		}
	}
	canonical, err := json.Marshal(obj)
	if err != nil || len(canonical) > MaxBodyBytes {
		return nil, TokenBounds{}, errors.New("INVALID_CANONICAL_REQUEST")
	}
	// A deliberately versioned fixture assertion (one token per wire byte
	// plus 32 framing tokens), NOT a claim about any real tokenizer/provider.
	input := int64(len(canonical)) + 32
	if m.Version == researchMeter {
		// MockProvider synthesizes 320 + 95*len(messages) prompt tokens and
		// exactly 64 completion tokens. Its usage has no separate extras.
		// Reserve at least that prompt count, including when a trusted wrapper
		// uses the general fixture's wire-byte bound instead.
		var messages []json.RawMessage
		if json.Unmarshal(obj["messages"], &messages) != nil || messages == nil {
			return nil, TokenBounds{}, errors.New("INVALID_MOCK_MESSAGES")
		}
		input = max(input, 320+95*int64(len(messages)))
	}
	return canonical, TokenBounds{Input: input, Output: out, Extra: m.ExtraTokenMax}, nil
}

var errMeterUsage = errors.New("USAGE_MISSING_OR_INVALID")
var errMeterModel = errors.New("UPSTREAM_MODEL_MISMATCH")

func (m MeterContract) usage(raw []byte, success bool) (ProviderUsage, error) {
	top, err := parseObject(raw)
	if err != nil {
		return ProviderUsage{}, errMeterUsage
	}
	if encodedModel, present := top["model"]; present || success {
		var model string
		if json.Unmarshal(encodedModel, &model) != nil || model != m.Model {
			return ProviderUsage{}, errMeterModel
		}
	}
	obj, err := parseObject(top["usage"])
	if err != nil {
		return ProviderUsage{}, errMeterUsage
	}
	var u ProviderUsage
	var ok bool
	var cachedTop, cachedDetails, hasTotal bool
	var total int64
	for key, value := range obj {
		switch key {
		case "prompt_tokens", "completion_tokens":
			// Both are validated below; neither can be omitted.
		case "cached_tokens":
			cachedTop = true
			if _, ok = nonNegInt(value); !ok {
				return ProviderUsage{}, errMeterUsage
			}
		case "total_tokens":
			hasTotal = true
			if total, ok = nonNegInt(value); !ok {
				return ProviderUsage{}, errMeterUsage
			}
		case "extra_tokens":
			if u.Extra, ok = nonNegInt(value); !ok {
				return ProviderUsage{}, errMeterUsage
			}
		case "prompt_tokens_details":
			if u.Cached, cachedDetails, err = tokenDetail(value, "cached_tokens"); err != nil {
				return ProviderUsage{}, err
			}
		case "completion_tokens_details":
			if u.Reasoning, _, err = tokenDetail(value, "reasoning_tokens"); err != nil {
				return ProviderUsage{}, err
			}
		default:
			return ProviderUsage{}, errMeterUsage
		}
	}
	if cachedTop {
		cached, _ := nonNegInt(obj["cached_tokens"])
		if cachedDetails && cached != u.Cached {
			return ProviderUsage{}, errMeterUsage
		}
		u.Cached = cached
	}
	if u.Prompt, ok = nonNegInt(obj["prompt_tokens"]); !ok || u.Cached > u.Prompt {
		return ProviderUsage{}, errMeterUsage
	}
	if u.Completion, ok = nonNegInt(obj["completion_tokens"]); !ok || u.Reasoning > u.Completion {
		return ProviderUsage{}, errMeterUsage
	}
	if u.Total, ok = sumTokens(u.Prompt, u.Completion, u.Extra); !ok || (hasTotal && total != u.Total) {
		return ProviderUsage{}, errMeterUsage
	}
	return u, nil
}

func tokenDetail(raw json.RawMessage, supported string) (int64, bool, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return 0, false, errMeterUsage
	}
	if len(obj) == 0 {
		return 0, false, nil
	}
	n, ok := nonNegInt(obj[supported])
	if len(obj) != 1 || !ok {
		return 0, false, errMeterUsage
	}
	return n, true, nil
}
