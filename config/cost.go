package config

import "github.com/edynasty/LumenCortex/protocol"

func (c *Cost) clone() *Cost {
	if c == nil {
		return nil
	}
	cp := *c
	if c.CacheRead != nil {
		r := *c.CacheRead
		cp.CacheRead = &r
	}
	if c.CacheWrite != nil {
		w := *c.CacheWrite
		cp.CacheWrite = &w
	}
	return &cp
}

// MaxInputRate reserves against the highest configured input tariff, not an
// assumed cache hit. The output allowance remains governed by ADR-0019.
func (c Cost) MaxInputRate() float64 {
	p := c.Input
	for _, rate := range []*float64{c.CacheRead, c.CacheWrite} {
		if rate != nil {
			p = max(p, *rate)
		}
	}
	return p
}

// HasErrantUsage reports whether provider usage carried any invalid total or invalid input bucket.
// Errant usage never receives cache discounts and always forces a provisional estimate.
func HasErrantUsage(b *protocol.InputUsage) bool {
	return b != nil && (b.InvalidTotals > 0 || b.Ordinary.Invalid > 0 || b.Read.Invalid > 0 || b.Write.Invalid > 0)
}

// PriceUsage prices ONE successful response at catalog rates (Plane 3a estimate, never upstream
// actual billing). exact=false means a provisional estimate, never a bill. Missing tariffs are not
// zero. Errant usage never receives cache discounts, and half-reported or errant splits are floored
// by local input/output estimates while pure total-only reports stay single-counted at max rate.
func (c Cost) PriceUsage(u protocol.Usage, input, output int) (usd float64, exact bool) {
	b := u.InputUsage
	in, out := u.PromptTokens, u.CompletionTokens
	if b == nil && in+out == 0 && u.TotalTokens > 0 {
		return float64(u.TotalTokens) * max(c.MaxInputRate(), c.Output) / 1e6, false
	}
	if b == nil {
		// Earlier producers cannot report the split. Old flat-rate records
		// retain their meaning; a cache-aware tariff cannot be settled exactly.
		if in+out > 0 && u.TotalTokens <= in+out && c.CacheRead == nil && c.CacheWrite == nil {
			return (float64(in)*c.Input + float64(out)*c.Output) / 1e6, true
		}
	} else if !HasErrantUsage(b) && b.CompleteInputs == 1 && b.CompleteOutputs == 1 &&
		b.Ordinary.Known == 1 && b.Read.Known == 1 &&
		b.Write.Known+b.WriteNotApplicable == 1 && u.TotalTokens == in+out &&
		(b.Read.Tokens == 0 || c.CacheRead != nil) && (b.Write.Tokens == 0 || c.CacheWrite != nil) {
		cost := float64(out)*c.Output + float64(b.Ordinary.Tokens)*c.Input
		if c.CacheRead != nil {
			cost += float64(b.Read.Tokens) * (*c.CacheRead)
		}
		if c.CacheWrite != nil {
			cost += float64(b.Write.Tokens) * (*c.CacheWrite)
		}
		return cost / 1e6, true
	}
	errant := HasErrantUsage(b)
	pureTotalOnly := b != nil && !errant && b.ReportedTotals > 0 &&
		b.CompleteInputs == 0 && b.CompleteOutputs == 0 && in == 0 && out == 0 && u.TotalTokens > 0
	if !pureTotalOnly {
		if (b == nil && in == 0) || (b != nil && (b.CompleteInputs == 0 || errant)) {
			in = max(in, int64(input))
		}
		if (b == nil && out == 0) || (b != nil && (b.CompleteOutputs == 0 || errant)) {
			out = max(out, int64(output))
		}
	}
	inputCost := float64(in) * c.MaxInputRate()
	if b != nil && !errant && b.Ordinary.Tokens+b.Read.Tokens+b.Write.Tokens <= in {
		// Non-errant incomplete usage is estimated, charging cleanly identified
		// buckets at their configured rates and any unattributed remainder at MaxInputRate.
		rest := in - b.Ordinary.Tokens
		inputCost = float64(b.Ordinary.Tokens) * c.Input
		if c.CacheRead != nil {
			inputCost += float64(b.Read.Tokens) * (*c.CacheRead)
			rest -= b.Read.Tokens
		}
		if c.CacheWrite != nil {
			inputCost += float64(b.Write.Tokens) * (*c.CacheWrite)
			rest -= b.Write.Tokens
		}
		inputCost += float64(rest) * c.MaxInputRate()
	}
	unattributed := max(int64(0), u.TotalTokens-in-out)
	return (inputCost + float64(out)*c.Output + float64(unattributed)*max(c.MaxInputRate(), c.Output)) / 1e6, false
}
