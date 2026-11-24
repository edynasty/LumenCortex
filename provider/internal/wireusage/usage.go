// Package wireusage normalizes cumulative wire counters without logging payloads.
package wireusage

import (
	"bytes"
	"encoding/json"
	"math"

	"github.com/edynasty/LumenCortex/protocol"
)

// The zero value is absent. A null does not erase another valid alias.
type counter struct {
	value int64
	state byte
}

func (c *counter) UnmarshalJSON(raw []byte) error {
	*c = counter{state: '?'}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		c.state = 'n'
	} else if json.Unmarshal(raw, &c.value) == nil && c.value >= 0 && c.value <= math.MaxInt64/4 {
		c.state = 'k'
	} else {
		c.value = 0
	}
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
	if next.state != 0 {
		*c = next
	}
}

type OpenAI struct {
	Input   counter       `json:"prompt_tokens"`
	Output  counter       `json:"completion_tokens"`
	Total   counter       `json:"total_tokens"`
	Hit     counter       `json:"prompt_cache_hit_tokens"`
	Miss    counter       `json:"prompt_cache_miss_tokens"`
	Details openAIDetails `json:"prompt_tokens_details"`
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

func (u *OpenAI) Update(v OpenAI) {
	u.Input.update(v.Input)
	u.Output.update(v.Output)
	u.Total.update(v.Total)
	u.Hit.update(v.Hit)
	u.Miss.update(v.Miss)
	u.Details.Cached.update(v.Details.Cached)
}

func (u OpenAI) Usage() protocol.Usage {
	in, out := u.Input.bucket(), u.Output.bucket()
	b := &protocol.InputUsage{CompleteInputs: in.Known, CompleteOutputs: out.Known, WriteNotApplicable: 1}
	v := protocol.Usage{PromptTokens: in.Tokens, CompletionTokens: out.Tokens, TotalTokens: max(u.Total.bucket().Tokens, in.Tokens+out.Tokens), InputUsage: b}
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
	} else {
		b.Read, b.Ordinary = h, m
		if h.Known == 1 && b.CompleteInputs == 1 {
			b.ReadCoveredInput = v.PromptTokens
			b.ReadCoveredTokens = h.Tokens
		}
	}
	exactTotal := u.Total.bucket()
	if exactTotal.Invalid != 0 || (exactTotal.Known == 1 &&
		(exactTotal.Tokens < v.PromptTokens+out.Tokens ||
			(b.CompleteInputs+b.CompleteOutputs == 2 && exactTotal.Tokens != v.PromptTokens+out.Tokens))) {
		b.InvalidTotals = 1
	} else {
		b.ReportedTotals = exactTotal.Known
	}
	return v
}

type Anthropic struct {
	Input  counter `json:"input_tokens"`
	Output counter `json:"output_tokens"`
	Read   counter `json:"cache_read_input_tokens"`
	Write  counter `json:"cache_creation_input_tokens"`
}

func (u *Anthropic) Update(v Anthropic) {
	u.Input.update(v.Input)
	u.Output.update(v.Output)
	u.Read.update(v.Read)
	u.Write.update(v.Write)
}

func (u Anthropic) Usage() protocol.Usage {
	b := &protocol.InputUsage{Ordinary: u.Input.bucket(), Read: u.Read.bucket(), Write: u.Write.bucket(), CompleteOutputs: u.Output.bucket().Known}
	in := b.Ordinary.Tokens + b.Read.Tokens + b.Write.Tokens
	if b.Ordinary.Known+b.Read.Known+b.Write.Known == 3 {
		b.CompleteInputs = 1
		b.ReadCoveredInput = in
		b.ReadCoveredTokens = b.Read.Tokens
	}
	out := u.Output.bucket().Tokens
	return protocol.Usage{PromptTokens: in, CompletionTokens: out, TotalTokens: in + out, InputUsage: b}
}
