package protocol

// TokenBucket sums only known observations. Known includes derived observations;
// Derived counts those separately. Requests on Usage supplies the denominator
// for sessions, including failed attempts and rows from older runtimes.
type TokenBucket struct {
	Tokens  int64 `json:"tokens"`
	Known   int64 `json:"known"`
	Derived int64 `json:"derived,omitempty"`
	Invalid int64 `json:"invalid,omitempty"`
}

type InputUsage struct {
	Ordinary TokenBucket `json:"ordinary"`
	Read     TokenBucket `json:"cacheRead"`
	Write    TokenBucket `json:"cacheWrite"`
	// Inclusive protocols bill no separate write category. Not applicable
	// is neither a reported zero nor an unknown Anthropic creation count.
	WriteNotApplicable int64 `json:"writeNotApplicable,omitempty"`
	CompleteInputs     int64 `json:"completeInputs"`
	CompleteOutputs    int64 `json:"completeOutputs"`
	ReportedTotals     int64 `json:"reportedTotals,omitempty"`
	// InvalidTotals marks wire total_tokens anomalies (positive/negative discrepancies,
	// malformed totals, or malformed split counters). It invalidates ReportedTotals,
	// exact catalog cost claims, and additive equality (TotalTokens == Prompt + Completion),
	// without invalidating valid execution, CompleteInputs, CompleteOutputs, or valid
	// cache/reasoning buckets.
	InvalidTotals int64 `json:"invalidTotals,omitempty"`
	// RawWireTotal tracks raw wire total_tokens coverage separately from reconciled
	// TotalTokens. A nonempty Usage aggregate has complete wire-total coverage iff
	// RawWireTotal.Known == Usage.Requests && RawWireTotal.Invalid == 0.
	RawWireTotal                   TokenBucket `json:"rawWireTotal"`
	PositiveTotalDiscrepancyCount  int64       `json:"positiveTotalDiscrepancyCount,omitempty"`
	PositiveTotalDiscrepancyTokens int64       `json:"positiveTotalDiscrepancyTokens,omitempty"`
	NegativeTotalDiscrepancyCount  int64       `json:"negativeTotalDiscrepancyCount,omitempty"`
	MalformedTotalCount            int64       `json:"malformedTotalCount,omitempty"`
	// The input denominator for reads known on requests with a complete input.
	ReadCoveredInput  int64 `json:"readCoveredInput"`
	ReadCoveredTokens int64 `json:"readCoveredTokens"`
}

func (b *TokenBucket) add(v TokenBucket) {
	b.Tokens += v.Tokens
	b.Known += v.Known
	b.Derived += v.Derived
	b.Invalid += v.Invalid
}

// HasFullWireTotalCoverage reports whether every request in a nonempty Usage
// aggregate carried a syntactically valid wire total_tokens observation.
// Syntactic wire presence does not imply additive reconciliation or actual billing.
func (u Usage) HasFullWireTotalCoverage() bool {
	return u.Requests > 0 &&
		u.InputUsage != nil &&
		u.InputUsage.RawWireTotal.Known == u.Requests &&
		u.InputUsage.RawWireTotal.Invalid == 0
}

// AccumulateTokens folds a settled response; request admission owns Requests.
// Per-response inline cost hints live exclusively on ResponseMeta and are never
// folded into Usage.
func (u *Usage) AccumulateTokens(v Usage) {
	u.PromptTokens += v.PromptTokens
	u.CompletionTokens += v.CompletionTokens
	u.TotalTokens += max(v.TotalTokens, v.PromptTokens+v.CompletionTokens)
	if v.OutputUsage != nil {
		o := OutputUsage{}
		if u.OutputUsage != nil {
			o = *u.OutputUsage
		}
		o.Reasoning.add(v.OutputUsage.Reasoning)
		u.OutputUsage = &o
	}
	if v.InputUsage == nil {
		return
	}
	b := InputUsage{}
	if u.InputUsage != nil {
		b = *u.InputUsage
	}
	d := v.InputUsage
	b.Ordinary.add(d.Ordinary)
	b.Read.add(d.Read)
	b.Write.add(d.Write)
	b.WriteNotApplicable += d.WriteNotApplicable
	b.CompleteInputs += d.CompleteInputs
	b.CompleteOutputs += d.CompleteOutputs
	b.ReportedTotals += d.ReportedTotals
	b.InvalidTotals += d.InvalidTotals
	b.RawWireTotal.add(d.RawWireTotal)
	b.PositiveTotalDiscrepancyCount += d.PositiveTotalDiscrepancyCount
	b.PositiveTotalDiscrepancyTokens += d.PositiveTotalDiscrepancyTokens
	b.NegativeTotalDiscrepancyCount += d.NegativeTotalDiscrepancyCount
	b.MalformedTotalCount += d.MalformedTotalCount
	b.ReadCoveredInput += d.ReadCoveredInput
	b.ReadCoveredTokens += d.ReadCoveredTokens
	u.InputUsage = &b
}
