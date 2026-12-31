package protocol

// UsageTotals counts upstream tokens, not local estimates. CachedTokens is a
// subset of InputTokens. PricedUSD is only the catalog-priced part, not a bill.
type UsageTotals struct {
	Requests       int64   `json:"requests"`
	InputTokens    int64   `json:"inputTokens"`
	CachedTokens   int64   `json:"cachedTokens"`
	OutputTokens   int64   `json:"outputTokens"`
	PricedUSD      float64 `json:"pricedUsd"`
	UnpricedTokens int64   `json:"unpricedTokens"`
}

// UsageStatus is a read-only planning observation, never a budget grant.
type UsageStatus struct {
	Self             UsageTotals `json:"self"`
	Descendants      UsageTotals `json:"descendants"`
	ActiveChildSlots int         `json:"activeChildSlots"`
	ChildSlotLimit   int         `json:"childSlotLimit"`
	ProviderQuota    string      `json:"providerQuota"`
}
