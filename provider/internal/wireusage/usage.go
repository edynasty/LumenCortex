// Package wireusage normalizes cumulative wire counters without logging payloads.
package wireusage

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"

	"github.com/edynasty/LumenCortex/protocol"
)

// Result holds the single-pass finalized usage, optional per-response inline
// cost hint (Plane 3b, exclusively for ResponseMeta), and closed diagnostics.
type Result struct {
	Usage             protocol.Usage
	InlineCostHintUSD *float64
	Diagnostics       []string
}

func appendDiag(diags *[]string, code string) {
	if code == "" || slices.Contains(*diags, code) {
		return
	}
	*diags = append(*diags, code)
}

// The zero value is absent. A null never erases a prior known or invalid value,
// and an invalid counter is sticky across streaming updates.
type counter struct {
	value int64
	state byte
}

func (c *counter) UnmarshalJSON(raw []byte) error {
	parsed := counter{state: '?'}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		parsed.state = 'n'
	} else if json.Unmarshal(raw, &parsed.value) == nil && parsed.value >= 0 && parsed.value <= math.MaxInt64/4 {
		parsed.state = 'k'
	} else {
		parsed.value = 0
	}
	// Duplicate JSON key in the same object: sticky invalid on conflict or prior invalid.
	if c.state != 0 {
		if c.state == '?' || parsed.state == '?' || c.state != parsed.state || c.value != parsed.value {
			*c = counter{state: '?'}
		}
		return nil
	}
	*c = parsed
	return nil // bad telemetry must not discard a valid model answer
}

func (c counter) bucket() protocol.TokenBucket {
	switch c.state {
	case 'k':
		return protocol.TokenBucket{Tokens: c.value, Known: 1}
	case '?':
		return protocol.TokenBucket{Invalid: 1}
	}
	return protocol.TokenBucket{}
}

func (c *counter) update(next counter) {
	if next.state == 0 {
		return
	}
	// Sticky invalid: a malformed/negative counter on any chunk cannot be
	// silently masked by a later chunk.
	if c.state == '?' {
		return
	}
	// Explicit JSON null ('n') records presence-as-null ONLY when no prior
	// chunk populated the counter; it must never clobber a known ('k') value.
	if next.state == 'n' && c.state != 0 {
		return
	}
	// Monotonic non-decreasing cumulative snapshot: a rollback (next < prev)
	// within a single response marks the counter sticky invalid.
	if c.state == 'k' && next.state == 'k' && next.value < c.value {
		*c = counter{state: '?'}
		return
	}
	*c = next
}

// updateFixed merges a per-response input counter that is fixed once reported
// as positive (e.g. prompt_tokens/input_tokens). Early 0 placeholders may advance
// to the positive prompt count, but any rollback or conflicting positive value
// marks the counter sticky invalid.
func (c *counter) updateFixed(next counter) {
	if next.state == 0 {
		return
	}
	if c.state == '?' {
		return
	}
	if next.state == 'n' && c.state != 0 {
		return
	}
	if c.state == 'k' && next.state == 'k' {
		if next.value < c.value || (c.value > 0 && next.value != c.value) {
			*c = counter{state: '?'}
			return
		}
	}
	*c = next
}

// costHint parses an optional unverified provider-inline USD cost hint.
// Only finite non-negative JSON numbers are accepted; malformed/negative values
// become sticky invalid and emit DiagnosticInvalidInlineCostHint.
type costHint struct {
	value float64
	state byte // 0=absent, 'n'=null, 'k'=valid finite >=0, '?'=invalid
}

func (c *costHint) UnmarshalJSON(raw []byte) error {
	parsed := costHint{state: '?'}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		parsed.state = 'n'
	} else {
		var v float64
		if err := json.Unmarshal(trimmed, &v); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 {
			parsed.value = v
			parsed.state = 'k'
		}
	}
	if c.state != 0 {
		if c.state == '?' || parsed.state == '?' || c.state != parsed.state || c.value != parsed.value {
			*c = costHint{state: '?'}
		}
		return nil
	}
	*c = parsed
	return nil
}

func (c *costHint) update(next costHint) {
	if next.state == 0 {
		return
	}
	if c.state == '?' {
		return
	}
	if next.state == 'n' && c.state != 0 {
		return
	}
	*c = next
}

func (c costHint) apply(diags *[]string) *float64 {
	switch c.state {
	case 'k':
		v := c.value
		appendDiag(diags, protocol.DiagnosticUnverifiedInlineCostPresent)
		return &v
	case '?':
		appendDiag(diags, protocol.DiagnosticInvalidInlineCostHint)
	}
	return nil
}

type OpenAI struct {
	Input             counter                 `json:"prompt_tokens"`
	Output            counter                 `json:"completion_tokens"`
	Total             counter                 `json:"total_tokens"`
	Hit               counter                 `json:"prompt_cache_hit_tokens"`
	Miss              counter                 `json:"prompt_cache_miss_tokens"`
	Details           openAIDetails           `json:"prompt_tokens_details"`
	CompletionDetails openAICompletionDetails `json:"completion_tokens_details"`
	Cost              costHint                `json:"cost"`
}

type openAIDetails struct {
	Cached counter `json:"cached_tokens"`
}

func (d *openAIDetails) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		d.Cached = counter{state: 'n'}
		return nil
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		d.Cached = counter{state: '?'}
		return nil
	}
	type details openAIDetails
	var parsed details
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		d.Cached = counter{state: '?'}
		return nil
	}
	*d = openAIDetails(parsed)
	return nil
}

type openAICompletionDetails struct {
	Reasoning counter `json:"reasoning_tokens"`
}

func (d *openAICompletionDetails) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		d.Reasoning = counter{state: 'n'}
		return nil
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		d.Reasoning = counter{state: '?'}
		return nil
	}
	type details openAICompletionDetails
	var parsed details
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		d.Reasoning = counter{state: '?'}
		return nil
	}
	*d = openAICompletionDetails(parsed)
	return nil
}

// HasAny reports whether any tracked usage field was present on the wire.
func (u OpenAI) HasAny() bool {
	return u.Input.state != 0 || u.Output.state != 0 || u.Total.state != 0 ||
		u.Hit.state != 0 || u.Miss.state != 0 || u.Details.Cached.state != 0 ||
		u.CompletionDetails.Reasoning.state != 0 || u.Cost.state != 0
}

// Update merges a cumulative per-response usage snapshot into u (overwrite, never sum).
func (u *OpenAI) Update(v OpenAI) {
	u.Input.updateFixed(v.Input)
	u.Output.update(v.Output)
	u.Total.update(v.Total)
	u.Hit.update(v.Hit)
	u.Miss.update(v.Miss)
	u.Details.Cached.update(v.Details.Cached)
	u.CompletionDetails.Reasoning.update(v.CompletionDetails.Reasoning)
	u.Cost.update(v.Cost)
}

func (u OpenAI) Usage() protocol.Usage {
	return u.Summary().Usage
}

// Summary derives finalized usage, inline cost hint, and closed diagnostics once
// from the merged per-response snapshot.
func (u OpenAI) Summary() Result {
	var diags []string
	if !u.HasAny() {
		appendDiag(&diags, protocol.DiagnosticUsageAbsentOnResponse)
		return Result{Diagnostics: diags}
	}
	in, out := u.Input.bucket(), u.Output.bucket()
	exactTotal := u.Total.bucket()
	b := &protocol.InputUsage{
		CompleteInputs:     in.Known,
		CompleteOutputs:    out.Known,
		WriteNotApplicable: 1,
		RawWireTotal:       exactTotal,
	}
	v := protocol.Usage{
		PromptTokens:     in.Tokens,
		CompletionTokens: out.Tokens,
		TotalTokens:      max(exactTotal.Tokens, in.Tokens+out.Tokens),
		InputUsage:       b,
	}

	h, m, alias := u.Hit.bucket(), u.Miss.bucket(), u.Details.Cached.bucket()
	conflict := h.Invalid+m.Invalid+alias.Invalid != 0 || (h.Known == 1 && alias.Known == 1 && h.Tokens != alias.Tokens)
	if h.Known == 0 {
		h = alias
	}
	if in.Known == 1 {
		conflict = conflict || h.Tokens > in.Tokens || m.Tokens > in.Tokens ||
			(h.Known+m.Known == 2 && h.Tokens+m.Tokens != in.Tokens)
		if h.Known == 1 && m.Known == 0 {
			m = protocol.TokenBucket{Tokens: in.Tokens - h.Tokens, Known: 1, Derived: 1}
		} else if m.Known == 1 && h.Known == 0 {
			h = protocol.TokenBucket{Tokens: in.Tokens - m.Tokens, Known: 1, Derived: 1}
		}
	} else if !conflict {
		// A reported hit or miss alone is still observed input, not a full
		// denominator. Only a complete consistent split reconstructs the total.
		v.PromptTokens = h.Tokens + m.Tokens
		v.TotalTokens = max(v.TotalTokens, v.PromptTokens+out.Tokens)
		if (u.Input.state == 0 || u.Input.state == 'n') && h.Known+m.Known == 2 {
			b.CompleteInputs = 1
		}
	}
	if conflict {
		b.Read, b.Ordinary = protocol.TokenBucket{Invalid: 1}, protocol.TokenBucket{Invalid: 1}
		appendDiag(&diags, protocol.DiagnosticInvalidCacheCounters)
	} else {
		b.Read, b.Ordinary = h, m
		if h.Known == 1 && b.CompleteInputs == 1 {
			b.ReadCoveredInput = v.PromptTokens
			b.ReadCoveredTokens = h.Tokens
		}
		if h.Known == 0 && m.Known == 0 {
			appendDiag(&diags, protocol.DiagnosticCacheFieldsAbsent)
		}
	}

	reas := u.CompletionDetails.Reasoning.bucket()
	if reas.Known == 1 && b.CompleteOutputs == 1 && reas.Tokens > out.Tokens {
		reas = protocol.TokenBucket{Invalid: 1}
	}
	if reas.Invalid != 0 {
		appendDiag(&diags, protocol.DiagnosticInvalidReasoningTokens)
	}
	if reas.Known != 0 || reas.Invalid != 0 {
		v.OutputUsage = &protocol.OutputUsage{Reasoning: reas}
	}

	splitSum := v.PromptTokens + out.Tokens
	splitInvalid := in.Invalid != 0 || out.Invalid != 0
	if exactTotal.Invalid != 0 {
		b.InvalidTotals = 1
		b.MalformedTotalCount = 1
		appendDiag(&diags, protocol.DiagnosticMalformedTotalTokens)
	} else if exactTotal.Known == 1 {
		if exactTotal.Tokens < splitSum {
			b.InvalidTotals = 1
			b.NegativeTotalDiscrepancyCount = 1
			appendDiag(&diags, protocol.DiagnosticNegativeTotalDiscrepancy)
		} else if b.CompleteInputs+b.CompleteOutputs == 2 && exactTotal.Tokens > splitSum {
			b.InvalidTotals = 1
			b.PositiveTotalDiscrepancyCount = 1
			b.PositiveTotalDiscrepancyTokens = exactTotal.Tokens - splitSum
			appendDiag(&diags, protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed)
		} else if splitInvalid {
			// Malformed input or output invalidates the reported total without
			// erasing a separately valid component.
			b.InvalidTotals = 1
			b.ReportedTotals = 0
		} else {
			b.ReportedTotals = 1
		}
	} else if splitInvalid {
		b.InvalidTotals = 1
		b.ReportedTotals = 0
	}

	hint := u.Cost.apply(&diags)
	return Result{
		Usage:             v,
		InlineCostHintUSD: hint,
		Diagnostics:       diags,
	}
}

type Anthropic struct {
	Input  counter  `json:"input_tokens"`
	Output counter  `json:"output_tokens"`
	Read   counter  `json:"cache_read_input_tokens"`
	Write  counter  `json:"cache_creation_input_tokens"`
	Cost   costHint `json:"cost"`
}

// HasAny reports whether any tracked usage field was present on the wire.
func (u Anthropic) HasAny() bool {
	return u.Input.state != 0 || u.Output.state != 0 || u.Read.state != 0 || u.Write.state != 0 || u.Cost.state != 0
}

// Update merges cumulative Anthropic usage fields (overwrite, never sum).
func (u *Anthropic) Update(v Anthropic) {
	u.Input.updateFixed(v.Input)
	u.Output.update(v.Output)
	u.Read.update(v.Read)
	u.Write.update(v.Write)
	u.Cost.update(v.Cost)
}

func (u Anthropic) Usage() protocol.Usage {
	return u.Summary().Usage
}

// Summary derives finalized Anthropic usage, inline cost hint, and closed diagnostics once.
func (u Anthropic) Summary() Result {
	var diags []string
	if !u.HasAny() {
		appendDiag(&diags, protocol.DiagnosticUsageAbsentOnResponse)
		return Result{Diagnostics: diags}
	}
	outBucket := u.Output.bucket()
	b := &protocol.InputUsage{
		Ordinary:        u.Input.bucket(),
		Read:            u.Read.bucket(),
		Write:           u.Write.bucket(),
		CompleteOutputs: outBucket.Known,
	}
	in := b.Ordinary.Tokens + b.Read.Tokens + b.Write.Tokens
	if b.Ordinary.Known+b.Read.Known+b.Write.Known == 3 {
		b.CompleteInputs = 1
		b.ReadCoveredInput = in
		b.ReadCoveredTokens = b.Read.Tokens
	}
	if b.Read.Invalid != 0 || b.Write.Invalid != 0 {
		appendDiag(&diags, protocol.DiagnosticInvalidCacheCounters)
	} else if b.Read.Known == 0 && b.Write.Known == 0 {
		appendDiag(&diags, protocol.DiagnosticCacheFieldsAbsent)
	}
	if outBucket.Invalid != 0 || b.Ordinary.Invalid != 0 {
		b.InvalidTotals = 1
		b.MalformedTotalCount = 1
		appendDiag(&diags, protocol.DiagnosticMalformedTotalTokens)
	}
	out := outBucket.Tokens
	hint := u.Cost.apply(&diags)
	return Result{
		Usage: protocol.Usage{
			PromptTokens:     in,
			CompletionTokens: out,
			TotalTokens:      in + out,
			InputUsage:       b,
		},
		InlineCostHintUSD: hint,
		Diagnostics:       diags,
	}
}
