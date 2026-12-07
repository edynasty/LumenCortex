package eca

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/protocol"
)

const (
	stageAMaxSourceRefLen = 160

	// StageADiscrepancyCodePositiveTotalUnconfirmed aliases Core's closed diagnostic constant so
	// Cognitive ledgers share the exact canonical vocabulary without redefining it.
	StageADiscrepancyCodePositiveTotalUnconfirmed = protocol.DiagnosticPositiveTotalDiscrepancyCauseUnconfirmed
)

// StageAWireUsageEvidence captures minimal, trusted canonical usage counters and request/route
// correlation metadata derived from Core Provider Adapter's canonical protocol.ProviderResponse
// (or validated from trusted correlation evidence during unconfirmed-usage reconciliation).
// It NEVER records hidden reasoning text, prompt text, assistant text, raw opaque upstream
// response IDs, arbitrary free-text notes, or full request/response bodies.
type StageAWireUsageEvidence struct {
	RequestID                string `json:"requestId"`
	RouteID                  string `json:"routeId"`
	ExpectedModelID          string `json:"expectedModelId"`
	ObservedResponseModel    string `json:"observedResponseModel,omitempty"`
	ObservedResponseIDSHA256 string `json:"observedResponseIdSha256,omitempty"`
	HTTPStatus               int    `json:"httpStatus,omitempty"`
	StreamMode               bool   `json:"streamMode"`
	StreamComplete           bool   `json:"streamComplete"`
	WirePromptTokens         *int64 `json:"wirePromptTokens,omitempty"`
	WireCompletionTokens     *int64 `json:"wireCompletionTokens,omitempty"`
	WireTotalTokens          *int64 `json:"wireTotalTokens,omitempty"`
	WireTotalDerived         bool   `json:"wireTotalDerived,omitempty"`
	WireCacheReadTokens      *int64 `json:"wireCacheReadTokens,omitempty"`
	WireCacheWriteTokens     *int64 `json:"wireCacheWriteTokens,omitempty"`
	WireCacheMissTokens      *int64 `json:"wireCacheMissTokens,omitempty"`
	WireReasoningTokens      *int64 `json:"wireReasoningTokens,omitempty"`
	PositiveTotalDiscrepancy bool   `json:"positiveTotalDiscrepancy"`
	ExtraTokens              int64  `json:"extraTokens"`
	DiscrepancyCode          string `json:"discrepancyCode,omitempty"`
	SourceEvidenceRef        string `json:"sourceEvidenceRef,omitempty"`
}

// StageAUsageReconciliationRecord is an append-only audit trail entry persisted whenever an
// unconfirmed-locked request is reconciled via ReconcileUnconfirmedRequestUsage.
type StageAUsageReconciliationRecord struct {
	ReconciliationID         string                   `json:"reconciliationId"`
	RequestID                string                   `json:"requestId"`
	PriorStatus              StageARequestStatus      `json:"priorStatus"`
	PriorUsageConfirmed      bool                     `json:"priorUsageConfirmed"`
	PriorUnconfirmedLocked   bool                     `json:"priorUnconfirmedLocked"`
	PromptTokens             int64                    `json:"promptTokens"`
	CompletionTokens         int64                    `json:"completionTokens"`
	CacheReadTokens          *int64                   `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens         *int64                   `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens          *int64                   `json:"reasoningTokens,omitempty"`
	ExtraTokens              int64                    `json:"extraTokens"`
	TotalTokens              int64                    `json:"totalTokens"`
	PositiveTotalDiscrepancy bool                     `json:"positiveTotalDiscrepancy"`
	WireUsageEvidence        *StageAWireUsageEvidence `json:"wireUsageEvidence,omitempty"`
	SourceEvidenceRef        string                   `json:"sourceEvidenceRef,omitempty"`
	ReconciledAtUTC          string                   `json:"reconciledAtUtc"`
}

type stageACorrelationKey struct{}

// stageARoundTripCorrelation tracks ONLY non-body HTTP transport correlation metadata
// (single-use requestID/routeID/expectedModelID binding, round-trip count, and HTTP status code)
// while delegating 100% of HTTP/SSE framing, JSON decoding, response identity checking, and usage
// normalization to Core Provider Adapter. It NEVER reads, tees, buffers, or parses resp.Body.
type stageARoundTripCorrelation struct {
	mu              sync.Mutex
	requestID       string
	routeID         string
	expectedModelID string
	roundTrips      int
	httpStatus      int
}

func newStageARoundTripCorrelation(requestID, routeID, expectedModelID string) *stageARoundTripCorrelation {
	return &stageARoundTripCorrelation{
		requestID:       strings.TrimSpace(requestID),
		routeID:         strings.TrimSpace(routeID),
		expectedModelID: strings.TrimSpace(expectedModelID),
	}
}

func (c *stageARoundTripCorrelation) beginRoundTrip(requestID, routeID, expectedModelID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requestID == "" || c.requestID != strings.TrimSpace(requestID) ||
		c.routeID == "" || c.routeID != strings.TrimSpace(routeID) ||
		c.expectedModelID == "" || c.expectedModelID != strings.TrimSpace(expectedModelID) {
		return ErrStageANoValidAuthorization
	}
	if c.roundTrips > 0 {
		return ErrStageANoValidAuthorization
	}
	c.roundTrips++
	return nil
}

func (c *stageARoundTripCorrelation) recordHTTPStatus(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.httpStatus = status
}

func (c *stageARoundTripCorrelation) snapshot() (roundTrips int, httpStatus int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.roundTrips, c.httpStatus
}

// ValidateStageASourceEvidenceRef restricts durable provenance references to a bounded, structured
// ASCII identifier format so unconstrained text or hidden reasoning can never be persisted.
func ValidateStageASourceEvidenceRef(ref string) error {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil
	}
	if trimmed != ref {
		return fmt.Errorf("%w: sourceEvidenceRef must not contain leading/trailing whitespace", ErrStageAPreregistrationInvalid)
	}
	if len(trimmed) > stageAMaxSourceRefLen {
		return fmt.Errorf("%w: sourceEvidenceRef exceeds %d bytes", ErrStageAPreregistrationInvalid, stageAMaxSourceRefLen)
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '/' || c == ':' || c == '@' || c == '#' || c == '=' || c == '-'
		if !ok {
			return fmt.Errorf("%w: sourceEvidenceRef contains disallowed character %q", ErrStageAPreregistrationInvalid, c)
		}
	}
	return nil
}

// ValidateStageAWireUsageEvidence validates trusted usage evidence supplied for a Stage A
// request settlement or unconfirmed-usage reconciliation. It enforces:
//   - exact (RequestID, RouteID, ExpectedModelID) binding and no model drift;
//   - mandatory non-empty ObservedResponseModel == modelID for positive discrepancies;
//   - presence-and-value parity for ReasoningTokens, CacheReadTokens, and CacheWriteTokens;
//   - validated cache read+miss consistency against PromptTokens;
//   - fixed DiscrepancyCode, SHA-256-only ObservedResponseIDSHA256, and validated SourceEvidenceRef;
//   - fail-closed rejection of failed metered requests without verified upstream usage records.
func ValidateStageAWireUsageEvidence(
	ev *StageAWireUsageEvidence,
	requestID, routeID, modelID string,
	requestStatus StageARequestStatus,
	promptTokens, completionTokens int64,
	cacheReadTokens, cacheWriteTokens, reasoningTokens *int64,
	extraTokens int64,
	positiveDiscrepancy bool,
) error {
	if ev == nil {
		return fmt.Errorf("%w: wire usage evidence is required", ErrStageAUnconfirmedAccountingLocked)
	}
	if strings.TrimSpace(ev.RequestID) == "" || strings.TrimSpace(ev.RequestID) != strings.TrimSpace(requestID) {
		return fmt.Errorf("%w: wire evidence requestId=%q mismatches %q", ErrStageAPreregistrationInvalid, ev.RequestID, requestID)
	}
	if strings.TrimSpace(ev.RouteID) == "" || strings.TrimSpace(ev.RouteID) != strings.TrimSpace(routeID) {
		return fmt.Errorf("%w: wire evidence routeId=%q mismatches %q", ErrStageAPreregistrationInvalid, ev.RouteID, routeID)
	}
	if strings.TrimSpace(ev.ExpectedModelID) == "" || strings.TrimSpace(ev.ExpectedModelID) != strings.TrimSpace(modelID) {
		return fmt.Errorf("%w: wire evidence expectedModelId=%q mismatches %q", ErrStageAPreregistrationInvalid, ev.ExpectedModelID, modelID)
	}
	if ev.ObservedResponseIDSHA256 != "" && !isValidSHA256Hex(ev.ObservedResponseIDSHA256) {
		return fmt.Errorf("%w: observedResponseIdSha256 must be a 64-hex SHA-256 digest", ErrStageAPreregistrationInvalid)
	}
	if err := ValidateStageASourceEvidenceRef(ev.SourceEvidenceRef); err != nil {
		return err
	}
	obsModel := strings.TrimSpace(ev.ObservedResponseModel)
	if obsModel != "" && obsModel != strings.TrimSpace(modelID) {
		return fmt.Errorf("%w: wire evidence observedResponseModel=%q drifts from %q", ErrStageAPreregistrationInvalid, obsModel, modelID)
	}
	if !equalInt64Ptr(ev.WireCacheWriteTokens, cacheWriteTokens) {
		return fmt.Errorf("%w: wire cacheWriteTokens must match settlement cacheWriteTokens in both presence and value", ErrStageAPreregistrationInvalid)
	}
	if ev.WireCacheWriteTokens != nil && (*ev.WireCacheWriteTokens < 0 || *ev.WireCacheWriteTokens > promptTokens) {
		return fmt.Errorf("%w: invalid wire cacheWriteTokens", ErrStageAPreregistrationInvalid)
	}
	if ev.WirePromptTokens == nil || ev.WireCompletionTokens == nil {
		return fmt.Errorf("%w: wire evidence requires explicit wirePromptTokens and wireCompletionTokens", ErrStageAUnconfirmedAccountingLocked)
	}
	if ev.WireTotalDerived {
		if ev.WireTotalTokens != nil {
			return fmt.Errorf("%w: derived wireTotalDerived evidence cannot also supply raw wireTotalTokens", ErrStageAPreregistrationInvalid)
		}
		if positiveDiscrepancy || ev.PositiveTotalDiscrepancy || ev.DiscrepancyCode != "" {
			return fmt.Errorf("%w: derived non-wire total cannot assert positiveTotalDiscrepancy", ErrStageAPreregistrationInvalid)
		}
	} else {
		if ev.WireTotalTokens == nil {
			return fmt.Errorf("%w: wire evidence requires explicit wirePromptTokens, wireCompletionTokens, and wireTotalTokens", ErrStageAUnconfirmedAccountingLocked)
		}
		if *ev.WireTotalTokens < 0 {
			return fmt.Errorf("%w: wire evidence contains negative token count", ErrStageAPreregistrationInvalid)
		}
	}
	if *ev.WirePromptTokens < 0 || *ev.WireCompletionTokens < 0 {
		return fmt.Errorf("%w: wire evidence contains negative token count", ErrStageAPreregistrationInvalid)
	}
	if *ev.WirePromptTokens != promptTokens || *ev.WireCompletionTokens != completionTokens {
		return fmt.Errorf("%w: wire evidence prompt/completion (%d/%d) mismatches settlement (%d/%d)",
			ErrStageAPreregistrationInvalid, *ev.WirePromptTokens, *ev.WireCompletionTokens, promptTokens, completionTokens)
	}
	baseSum, err := sumStageATokens(*ev.WirePromptTokens, *ev.WireCompletionTokens)
	if err != nil {
		return err
	}
	// Presence-and-value parity for optional counters persisted to the ledger.
	if !equalInt64Ptr(ev.WireReasoningTokens, reasoningTokens) {
		return fmt.Errorf("%w: wire reasoningTokens must match settlement reasoningTokens in both presence and value", ErrStageAPreregistrationInvalid)
	}
	if ev.WireReasoningTokens != nil && (*ev.WireReasoningTokens < 0 || *ev.WireReasoningTokens > completionTokens) {
		return fmt.Errorf("%w: invalid wire reasoningTokens", ErrStageAPreregistrationInvalid)
	}
	if !equalInt64Ptr(ev.WireCacheReadTokens, cacheReadTokens) {
		return fmt.Errorf("%w: wire cacheReadTokens must match settlement cacheReadTokens in both presence and value", ErrStageAPreregistrationInvalid)
	}
	if ev.WireCacheReadTokens != nil && (*ev.WireCacheReadTokens < 0 || *ev.WireCacheReadTokens > promptTokens) {
		return fmt.Errorf("%w: invalid wire cacheReadTokens", ErrStageAPreregistrationInvalid)
	}
	if ev.WireCacheReadTokens != nil && ev.WireCacheWriteTokens != nil {
		cacheSum, err := sumStageATokens(*ev.WireCacheReadTokens, *ev.WireCacheWriteTokens)
		if err != nil || *cacheSum > promptTokens {
			return fmt.Errorf("%w: wire cache read+write exceeds promptTokens", ErrStageAPreregistrationInvalid)
		}
	}
	if ev.WireCacheMissTokens != nil {
		if *ev.WireCacheMissTokens < 0 || *ev.WireCacheMissTokens > promptTokens {
			return fmt.Errorf("%w: invalid wire cacheMissTokens", ErrStageAPreregistrationInvalid)
		}
		if ev.WireCacheReadTokens != nil {
			sum, err := sumStageATokens(*ev.WireCacheReadTokens, *ev.WireCacheMissTokens)
			if err != nil {
				return fmt.Errorf("%w: wire cache read+miss overflow", ErrStageAPreregistrationInvalid)
			}
			totalInput := *sum
			if ev.WireCacheWriteTokens != nil {
				sumWithWrite, err := sumStageATokens(totalInput, *ev.WireCacheWriteTokens)
				if err != nil {
					return fmt.Errorf("%w: wire cache read+write+miss overflow", ErrStageAPreregistrationInvalid)
				}
				totalInput = *sumWithWrite
			}
			if totalInput != promptTokens {
				return fmt.Errorf("%w: wire cache read+miss conflicts with promptTokens", ErrStageAPreregistrationInvalid)
			}
		} else if cacheReadTokens != nil {
			sum, err := sumStageATokens(*cacheReadTokens, *ev.WireCacheMissTokens)
			if err != nil || *sum != promptTokens {
				return fmt.Errorf("%w: settlement cacheRead + wire cacheMiss conflicts with promptTokens", ErrStageAPreregistrationInvalid)
			}
		}
	}

	// Failed metered requests (HTTP 4xx/5xx or cut/aborted SSE without complete HTTP 200 wire
	// usage) have no verified upstream usage record inside StageAStore; refuse to clear the
	// unconfirmed accounting lock on caller-supplied zero-token claims and keep usage UNKNOWN.
	if requestStatus == StageARequestFailed {
		return fmt.Errorf("%w: failed metered request has no verified upstream usage record; usage remains unknown", ErrStageAUnconfirmedAccountingLocked)
	}

	if ev.HTTPStatus != http.StatusOK {
		return fmt.Errorf("%w: wire evidence httpStatus=%d must be 200", ErrStageAUnconfirmedAccountingLocked, ev.HTTPStatus)
	}
	if !ev.StreamComplete {
		return fmt.Errorf("%w: wire evidence streamComplete must be true", ErrStageAUnconfirmedAccountingLocked)
	}
	if positiveDiscrepancy {
		if obsModel != strings.TrimSpace(modelID) {
			return fmt.Errorf("%w: positive discrepancy requires explicit observedResponseModel=%q", ErrStageAUnconfirmedAccountingLocked, modelID)
		}
		if !ev.PositiveTotalDiscrepancy {
			return fmt.Errorf("%w: wire evidence positiveTotalDiscrepancy must be true", ErrStageAPreregistrationInvalid)
		}
		if ev.DiscrepancyCode != "" && ev.DiscrepancyCode != StageADiscrepancyCodePositiveTotalUnconfirmed {
			return fmt.Errorf("%w: unsupported discrepancyCode %q", ErrStageAPreregistrationInvalid, ev.DiscrepancyCode)
		}
		if *ev.WireTotalTokens <= *baseSum {
			return fmt.Errorf("%w: positive discrepancy requires raw wireTotalTokens (%d) > prompt+completion (%d)",
				ErrStageAUnconfirmedAccountingLocked, *ev.WireTotalTokens, *baseSum)
		}
		expectedExtra := *ev.WireTotalTokens - *baseSum
		if extraTokens <= 0 || extraTokens != expectedExtra || ev.ExtraTokens != expectedExtra {
			return fmt.Errorf("%w: extraTokens=%d (evidence=%d) mismatches wire discrepancy %d",
				ErrStageAPreregistrationInvalid, extraTokens, ev.ExtraTokens, expectedExtra)
		}
		return nil
	}
	if ev.PositiveTotalDiscrepancy || ev.DiscrepancyCode != "" {
		return fmt.Errorf("%w: non-discrepancy wire evidence cannot set positiveTotalDiscrepancy or discrepancyCode", ErrStageAPreregistrationInvalid)
	}
	if ev.WireTotalDerived {
		if extraTokens != 0 || ev.ExtraTokens != 0 {
			return fmt.Errorf("%w: derived non-wire total evidence requires extraTokens == 0", ErrStageAPreregistrationInvalid)
		}
		return nil
	}
	if *ev.WireTotalTokens != *baseSum || extraTokens != 0 || ev.ExtraTokens != 0 {
		return fmt.Errorf("%w: non-discrepancy wire evidence requires wireTotalTokens == prompt+completion and extraTokens == 0", ErrStageAPreregistrationInvalid)
	}
	return nil
}

func cloneWireUsageEvidence(ev *StageAWireUsageEvidence) *StageAWireUsageEvidence {
	if ev == nil {
		return nil
	}
	cp := *ev
	cp.WirePromptTokens = cloneInt64Ptr(ev.WirePromptTokens)
	cp.WireCompletionTokens = cloneInt64Ptr(ev.WireCompletionTokens)
	cp.WireTotalTokens = cloneInt64Ptr(ev.WireTotalTokens)
	cp.WireCacheReadTokens = cloneInt64Ptr(ev.WireCacheReadTokens)
	cp.WireCacheWriteTokens = cloneInt64Ptr(ev.WireCacheWriteTokens)
	cp.WireCacheMissTokens = cloneInt64Ptr(ev.WireCacheMissTokens)
	cp.WireReasoningTokens = cloneInt64Ptr(ev.WireReasoningTokens)
	return &cp
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func addCheckedInt64(dst *int64, delta int64) bool {
	if delta < 0 || delta > (1<<63-1)-*dst {
		return false
	}
	*dst += delta
	return true
}
