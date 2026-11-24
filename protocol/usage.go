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
	InvalidTotals      int64 `json:"invalidTotals,omitempty"`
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

// AccumulateTokens folds a settled response; request admission owns Requests.
func (u *Usage) AccumulateTokens(v Usage) {
	u.PromptTokens += v.PromptTokens
	u.CompletionTokens += v.CompletionTokens
	u.TotalTokens += max(v.TotalTokens, v.PromptTokens+v.CompletionTokens)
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
	b.ReadCoveredInput += d.ReadCoveredInput
	b.ReadCoveredTokens += d.ReadCoveredTokens
	u.InputUsage = &b
}
