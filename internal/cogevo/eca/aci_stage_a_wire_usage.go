package eca

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

const (
	stageAMaxWireObserveBytes = 8 << 20
	stageAMaxTrailingDrain    = 64 << 10
	stageAMaxSourceRefLen     = 160

	// StageADiscrepancyCodePositiveTotalUnconfirmed is the ONLY fixed anomaly code permitted on
	// StageAWireUsageEvidence when PositiveTotalDiscrepancy == true. Arbitrary free-text notes are
	// rejected so opaque or sensitive text can never enter durable accounting ledgers.
	StageADiscrepancyCodePositiveTotalUnconfirmed = "POSITIVE_TOTAL_DISCREPANCY_CAUSE_UNCONFIRMED"
)

// stageATrailingDrainWait bounds how long Close() waits for chunked EOF after [DONE] before
// canceling and failing closed (overridable in package tests).
var stageATrailingDrainWait = 2 * time.Second

// StageAWireUsageEvidence captures minimal, trusted raw-wire numeric counters and request/route
// correlation metadata observed on the exact Stage A HTTP round-trip (or validated from trusted
// correlation evidence during unconfirmed-usage reconciliation). It NEVER records hidden reasoning
// text, prompt text, assistant text, raw opaque upstream response IDs, arbitrary free-text notes,
// or full request/response bodies.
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
	WireCacheReadTokens      *int64 `json:"wireCacheReadTokens,omitempty"`
	WireCacheMissTokens      *int64 `json:"wireCacheMissTokens,omitempty"`
	WireReasoningTokens      *int64 `json:"wireReasoningTokens,omitempty"`
	PositiveTotalDiscrepancy       bool   `json:"positiveTotalDiscrepancy"`
	ExtraTokens                    int64  `json:"extraTokens"`
	DiscrepancyCode                string `json:"discrepancyCode,omitempty"`
	SourceEvidenceRef              string `json:"sourceEvidenceRef,omitempty"`
	AuthoritativeZeroUsageRecordID string `json:"authoritativeZeroUsageRecordId,omitempty"`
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

type stageAWireObserverKey struct{}

// stageAWireUsageObserver observes the raw HTTP response stream for one single Stage A model
// request. It binds strictly to (requestID, routeID, expectedModelID), extracts ONLY wire usage
// counters and protocol completion/identity markers, hashes opaque upstream response IDs, and
// discards all message/reasoning text.
type stageAWireUsageObserver struct {
	mu sync.Mutex

	requestID       string
	routeID         string
	expectedModelID string

	roundTrips int
	httpStatus int
	streamMode bool
	closed     bool
	eofSeen    bool
	readErr    error

	sawDone         bool
	sawFinishReason bool
	sawErrorEvent   bool
	sawNonNullUsage bool

	observedModel    string
	observedIDSHA256 string

	promptTokens     *int64
	completionTokens *int64
	totalTokens      *int64
	cacheHitTokens   *int64
	cacheMissTokens  *int64
	cachedDetails    *int64
	reasoningTokens  *int64

	invalid       bool
	invalidReason string

	sseLineBuf  []byte
	jsonBodyBuf []byte
	jsonParsed  bool
}

func newStageAWireUsageObserver(requestID, routeID, expectedModelID string) *stageAWireUsageObserver {
	return &stageAWireUsageObserver{
		requestID:       strings.TrimSpace(requestID),
		routeID:         strings.TrimSpace(routeID),
		expectedModelID: strings.TrimSpace(expectedModelID),
	}
}

func (o *stageAWireUsageObserver) beginRoundTrip(requestID, routeID, expectedModelID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.requestID == "" || o.requestID != strings.TrimSpace(requestID) ||
		o.routeID == "" || o.routeID != strings.TrimSpace(routeID) ||
		o.expectedModelID == "" || o.expectedModelID != strings.TrimSpace(expectedModelID) {
		o.markInvalidLocked("request/route/model correlation mismatch")
		return ErrStageANoValidAuthorization
	}
	if o.roundTrips > 0 {
		o.markInvalidLocked("duplicate round-trip on single-use observer")
		return ErrStageANoValidAuthorization
	}
	o.roundTrips++
	return nil
}

func (o *stageAWireUsageObserver) attachResponse(resp *http.Response, requestAccept string, rtCancel context.CancelFunc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if resp == nil {
		o.markInvalidLocked("nil HTTP response")
		return
	}
	o.httpStatus = resp.StatusCode
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	accept := strings.ToLower(strings.TrimSpace(requestAccept))
	o.streamMode = strings.Contains(ct, "text/event-stream") || (ct == "" && strings.Contains(accept, "text/event-stream"))
	if resp.Body == nil {
		o.markInvalidLocked("nil HTTP response body")
		return
	}
	resp.Body = &stageAWireTeeReadCloser{body: resp.Body, obs: o, rtCancel: rtCancel}
}

func (o *stageAWireUsageObserver) markInvalidLocked(reason string) {
	if !o.invalid {
		o.invalid = true
		o.invalidReason = reason
	}
}

type stageAWireTeeReadCloser struct {
	body     io.ReadCloser
	obs      *stageAWireUsageObserver
	rtCancel context.CancelFunc
}

func (t *stageAWireTeeReadCloser) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	if n > 0 {
		t.obs.consumeBytes(p[:n])
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			t.obs.finishEOF()
		} else {
			t.obs.recordReadErr(err)
		}
	}
	return n, err
}

func (t *stageAWireTeeReadCloser) Close() error {
	// Before closing an SSE body where Core stopped immediately at [DONE], perform a bounded
	// trailing-byte audit on the current goroutine using rtCancel as a race-safe timeout so any
	// trailing error chunk or malformed framing after [DONE] is observed and rejected.
	if t.obs.needsTrailingSSEAudit() {
		var timer *time.Timer
		if t.rtCancel != nil {
			timer = time.AfterFunc(stageATrailingDrainWait, t.rtCancel)
		}
		var buf [4096]byte
		var drained int
		for drained < stageAMaxTrailingDrain {
			n, err := t.body.Read(buf[:])
			if n > 0 {
				drained += n
				t.obs.consumeBytes(buf[:n])
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					t.obs.finishEOF()
				} else {
					// Treat ANY non-EOF error during trailing audit (including context.Canceled
					// when the stream failed to reach EOF before stageATrailingDrainWait) as
					// unconfirmed fail-closed.
					t.obs.recordReadErr(err)
				}
				break
			}
		}
		if timer != nil {
			timer.Stop()
		}
		if drained >= stageAMaxTrailingDrain {
			t.obs.markInvalid("trailing SSE bytes after [DONE] exceeded bounded audit cap")
		}
	}
	t.obs.finishClose()
	if t.rtCancel != nil {
		t.rtCancel()
	}
	return t.body.Close()
}

func (o *stageAWireUsageObserver) needsTrailingSSEAudit() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.streamMode && o.sawDone && !o.eofSeen && !o.invalid && o.readErr == nil && !o.closed
}

func (o *stageAWireUsageObserver) markInvalid(reason string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.markInvalidLocked(reason)
}

func (o *stageAWireUsageObserver) consumeBytes(chunk []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.invalid || len(chunk) == 0 {
		return
	}
	if o.streamMode {
		if len(o.sseLineBuf)+len(chunk) > stageAMaxWireObserveBytes {
			o.sseLineBuf = nil
			o.markInvalidLocked("SSE line exceeded max observe bytes")
			return
		}
		o.sseLineBuf = append(o.sseLineBuf, chunk...)
		for {
			idx := bytes.IndexByte(o.sseLineBuf, '\n')
			if idx < 0 {
				break
			}
			line := o.sseLineBuf[:idx]
			o.processSSELineLocked(line)
			o.sseLineBuf = o.sseLineBuf[idx+1:]
		}
		return
	}
	if len(o.jsonBodyBuf)+len(chunk) > stageAMaxWireObserveBytes {
		o.jsonBodyBuf = nil
		o.markInvalidLocked("JSON response exceeded max observe bytes")
		return
	}
	o.jsonBodyBuf = append(o.jsonBodyBuf, chunk...)
}

func (o *stageAWireUsageObserver) recordReadErr(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.readErr == nil {
		o.readErr = err
	}
	o.markInvalidLocked("response stream read error")
}

func (o *stageAWireUsageObserver) finishEOF() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.eofSeen = true
	o.flushPendingLocked()
}

func (o *stageAWireUsageObserver) finishClose() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	o.closed = true
	o.flushPendingLocked()
}

func (o *stageAWireUsageObserver) flushPendingLocked() {
	if o.streamMode {
		if len(bytes.TrimSpace(o.sseLineBuf)) > 0 {
			o.processSSELineLocked(o.sseLineBuf)
		}
		o.sseLineBuf = nil
		return
	}
	if !o.jsonParsed && len(bytes.TrimSpace(o.jsonBodyBuf)) > 0 {
		o.jsonParsed = true
		body := o.jsonBodyBuf
		o.jsonBodyBuf = nil
		o.parseResponseObjectLocked(body, false)
	} else {
		o.jsonBodyBuf = nil
	}
}

func (o *stageAWireUsageObserver) processSSELineLocked(rawLine []byte) {
	if o.invalid {
		return
	}
	trimmed := strings.TrimSpace(string(rawLine))
	if trimmed == "" || strings.HasPrefix(trimmed, ":") {
		return
	}
	// Any non-empty, non-comment SSE line after [DONE] is a framing/protocol anomaly.
	if o.sawDone {
		o.markInvalidLocked("unexpected trailing SSE frame after [DONE]")
		return
	}
	switch {
	case strings.HasPrefix(trimmed, "event:"):
		evName := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "event:")))
		if evName == "error" {
			o.sawErrorEvent = true
			o.markInvalidLocked("SSE error event")
		}
		return
	case strings.HasPrefix(trimmed, "id:"), strings.HasPrefix(trimmed, "retry:"):
		return
	case strings.HasPrefix(trimmed, "data:"):
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if payload == "" {
			return
		}
		if payload == "[DONE]" {
			o.sawDone = true
			return
		}
		o.parseResponseObjectLocked([]byte(payload), true)
	default:
		o.markInvalidLocked("malformed SSE framing line")
	}
}

func (o *stageAWireUsageObserver) parseResponseObjectLocked(raw []byte, isStream bool) {
	if o.invalid {
		return
	}
	err := decodeStrictJSONObject(raw, func(key string, val json.RawMessage) error {
		switch key {
		case "id":
			if isJSONNull(val) {
				return nil
			}
			var id string
			if err := json.Unmarshal(val, &id); err != nil {
				return fmt.Errorf("invalid response id: %w", err)
			}
			id = strings.TrimSpace(id)
			if id != "" {
				// Store ONLY the SHA-256 digest of opaque upstream response IDs so arbitrary text
				// can never enter durable accounting ledgers.
				digest := ComputeStageASHA256Digest([]byte(id))
				if o.observedIDSHA256 != "" && o.observedIDSHA256 != digest {
					return errors.New("conflicting response id across chunks")
				}
				o.observedIDSHA256 = digest
			}
		case "model":
			if isJSONNull(val) {
				return nil
			}
			var model string
			if err := json.Unmarshal(val, &model); err != nil {
				return fmt.Errorf("invalid response model: %w", err)
			}
			model = strings.TrimSpace(model)
			if model != "" {
				if o.observedModel != "" && o.observedModel != model {
					return fmt.Errorf("conflicting response model %q vs %q", o.observedModel, model)
				}
				if model != o.expectedModelID {
					return fmt.Errorf("model drift: observed %q expected %q", model, o.expectedModelID)
				}
				o.observedModel = model
			}
		case "error":
			if !isJSONNull(val) {
				o.sawErrorEvent = true
				return errors.New("in-band error object in response")
			}
		case "choices":
			if isJSONNull(val) {
				return nil
			}
			// Walk each choice strictly to catch duplicate keys (e.g., duplicate finish_reason
			// in the same choice) while never storing delta/message content or reasoning_content.
			if err := o.parseChoicesArrayLocked(val); err != nil {
				return err
			}
		case "usage":
			if isJSONNull(val) {
				return nil
			}
			o.sawNonNullUsage = true
			if err := o.parseUsageObjectLocked(val); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		o.markInvalidLocked(err.Error())
	}
	if !isStream && !o.invalid && o.sawFinishReason {
		o.sawDone = true
	}
}

func (o *stageAWireUsageObserver) parseChoicesArrayLocked(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid choices array: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return errors.New("expected JSON array for choices")
	}
	for dec.More() {
		var elem json.RawMessage
		if err := dec.Decode(&elem); err != nil {
			return fmt.Errorf("invalid choice element: %w", err)
		}
		if err := decodeStrictJSONObject(elem, func(key string, val json.RawMessage) error {
			if key != "finish_reason" || isJSONNull(val) {
				return nil
			}
			var fr string
			if err := json.Unmarshal(val, &fr); err != nil {
				return fmt.Errorf("invalid finish_reason: %w", err)
			}
			fr = strings.TrimSpace(fr)
			switch fr {
			case "":
			case "insufficient_system_resource", "aborted", "content_filter":
				return fmt.Errorf("disallowed interrupted/filtered finish_reason %q", fr)
			default:
				o.sawFinishReason = true
			}
			return nil
		}); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("unterminated choices array: %w", err)
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != ']' {
		return errors.New("expected closing array delimiter for choices")
	}
	if extraTok, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing token in choices: %v", extraTok)
	}
	return nil
}

func (o *stageAWireUsageObserver) parseUsageObjectLocked(raw json.RawMessage) error {
	return decodeStrictJSONObject(raw, func(key string, val json.RawMessage) error {
		switch key {
		case "prompt_tokens":
			return mergeStrictWireCounter(&o.promptTokens, "prompt_tokens", val)
		case "completion_tokens":
			return mergeStrictWireCounter(&o.completionTokens, "completion_tokens", val)
		case "total_tokens":
			return mergeStrictWireCounter(&o.totalTokens, "total_tokens", val)
		case "prompt_cache_hit_tokens":
			return mergeStrictWireCounter(&o.cacheHitTokens, "prompt_cache_hit_tokens", val)
		case "prompt_cache_miss_tokens":
			return mergeStrictWireCounter(&o.cacheMissTokens, "prompt_cache_miss_tokens", val)
		case "cached_tokens", "cache_read_input_tokens", "cache_creation_input_tokens":
			if !isJSONNull(val) {
				return fmt.Errorf("unsupported ambiguous top-level cache counter %q", key)
			}
		case "prompt_tokens_details":
			if isJSONNull(val) {
				return nil
			}
			return decodeStrictJSONObject(val, func(subKey string, subVal json.RawMessage) error {
				if subKey == "cached_tokens" {
					return mergeStrictWireCounter(&o.cachedDetails, "prompt_tokens_details.cached_tokens", subVal)
				}
				return nil
			})
		case "completion_tokens_details":
			if isJSONNull(val) {
				return nil
			}
			return decodeStrictJSONObject(val, func(subKey string, subVal json.RawMessage) error {
				if subKey == "reasoning_tokens" {
					return mergeStrictWireCounter(&o.reasoningTokens, "completion_tokens_details.reasoning_tokens", subVal)
				}
				return nil
			})
		}
		return nil
	})
}

func mergeStrictWireCounter(dst **int64, field string, raw json.RawMessage) error {
	val, present, err := parseStrictNonNegInt64(raw)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", field, err)
	}
	if !present {
		return nil
	}
	if *dst != nil && **dst != *val {
		return fmt.Errorf("conflicting %s across chunks: %d vs %d", field, **dst, *val)
	}
	*dst = val
	return nil
}

func parseStrictNonNegInt64(raw json.RawMessage) (*int64, bool, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, false, nil
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return nil, true, fmt.Errorf("non-negative integer required, got %q", trimmed)
		}
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || n < 0 {
		return nil, true, fmt.Errorf("int64 range/overflow error for %q", trimmed)
	}
	return &n, true, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// decodeStrictJSONObject walks a JSON object token-by-token and rejects duplicate keys in the same
// object as well as trailing non-whitespace tokens.
func decodeStrictJSONObject(raw []byte, visit func(key string, val json.RawMessage) error) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("expected JSON object")
	}
	seen := make(map[string]struct{}, 8)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return errors.New("expected JSON string key")
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate JSON key %q", key)
		}
		seen[key] = struct{}{}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
		if err := visit(key, val); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return errors.New("expected closing JSON object delimiter")
	}
	if extraTok, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON token %v", extraTok)
	}
	return nil
}

func (o *stageAWireUsageObserver) isStreamCompleteLocked() bool {
	if o.httpStatus != http.StatusOK || o.readErr != nil || o.sawErrorEvent {
		return false
	}
	if o.streamMode {
		return o.eofSeen && (o.sawDone || o.sawFinishReason) && o.sawNonNullUsage
	}
	return o.eofSeen && o.jsonParsed && o.sawNonNullUsage
}

func (o *stageAWireUsageObserver) resolveCacheReadLocked(prompt int64) (*int64, error) {
	if o.cacheHitTokens != nil && o.cachedDetails != nil && *o.cacheHitTokens != *o.cachedDetails {
		return nil, fmt.Errorf("conflicting cache read counters: hit=%d vs details.cached=%d", *o.cacheHitTokens, *o.cachedDetails)
	}
	var read *int64
	if o.cacheHitTokens != nil {
		v := *o.cacheHitTokens
		read = &v
	} else if o.cachedDetails != nil {
		v := *o.cachedDetails
		read = &v
	}
	if read != nil && *read > prompt {
		return nil, fmt.Errorf("cache read tokens (%d) exceed prompt tokens (%d)", *read, prompt)
	}
	if o.cacheMissTokens != nil && *o.cacheMissTokens > prompt {
		return nil, fmt.Errorf("cache miss tokens (%d) exceed prompt tokens (%d)", *o.cacheMissTokens, prompt)
	}
	if read != nil && o.cacheMissTokens != nil {
		sum, err := sumStageATokens(*read, *o.cacheMissTokens)
		if err != nil || *sum != prompt {
			return nil, fmt.Errorf("cache read (%d) + miss (%d) != prompt (%d)", *read, *o.cacheMissTokens, prompt)
		}
	}
	return read, nil
}

// stageAWireSettlementCheck holds the result of verifying the Stage A raw-wire observation against
// the Core protocol.Usage for one completed provider call.
type stageAWireSettlementCheck struct {
	Confirmed                bool
	PromptTokens             *int64
	CompletionTokens         *int64
	CacheReadTokens          *int64
	ReasoningTokens          *int64
	ExtraTokens              int64
	PositiveTotalDiscrepancy bool
	ObservedResponseModel    string
	Evidence                 *StageAWireUsageEvidence
}

// evaluateSettlement verifies Core's protocol.Usage together with the Stage A raw-wire observation
// for requestID/routeID/expectedModelID.
//
// Core's shared wireusage.OpenAI.Usage() strictness is NEVER relaxed:
//   - When Core reports InvalidTotals == 0, normal equal-total confirmation requires wire agreement
//     and zero protocol/model-drift anomalies.
//   - When Core reports InvalidTotals == 1, confirmation is granted ONLY when ALL 8 positive total
//     discrepancy conditions hold on the raw wire observation, including an explicit observed wire
//     model equal to expectedModelID and strictly WireTotal > Prompt + Comp.
//   - Any negative discrepancy (normalized by Core's max()), missing/invalid/overflowing raw
//     counters, duplicate/conflicting fields, cache conflict, incomplete/trailing-error SSE stream,
//     cross-request mismatch, missing/drifted response model on positive discrepancy, or reasoning
//     > completion MUST return Confirmed=false.
func (o *stageAWireUsageObserver) evaluateSettlement(
	requestID, routeID, expectedModelID string,
	coreUsage protocol.Usage,
) stageAWireSettlementCheck {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.flushPendingLocked()

	if o.roundTrips != 1 || o.requestID != strings.TrimSpace(requestID) ||
		o.routeID != strings.TrimSpace(routeID) || o.expectedModelID != strings.TrimSpace(expectedModelID) {
		return stageAWireSettlementCheck{}
	}
	if o.invalid || o.readErr != nil || o.sawErrorEvent || o.httpStatus != http.StatusOK {
		return stageAWireSettlementCheck{}
	}
	if o.observedModel != "" && o.observedModel != o.expectedModelID {
		return stageAWireSettlementCheck{}
	}
	if coreUsage.InputUsage == nil ||
		coreUsage.InputUsage.CompleteInputs != 1 ||
		coreUsage.InputUsage.CompleteOutputs != 1 ||
		coreUsage.InputUsage.Read.Invalid != 0 ||
		coreUsage.InputUsage.Ordinary.Invalid != 0 {
		return stageAWireSettlementCheck{}
	}
	if !o.isStreamCompleteLocked() {
		return stageAWireSettlementCheck{}
	}
	if o.promptTokens == nil || o.completionTokens == nil {
		return stageAWireSettlementCheck{}
	}
	wirePrompt := *o.promptTokens
	wireComp := *o.completionTokens
	if wirePrompt != coreUsage.PromptTokens || wireComp != coreUsage.CompletionTokens {
		return stageAWireSettlementCheck{}
	}
	baseSum, err := sumStageATokens(wirePrompt, wireComp)
	if err != nil {
		return stageAWireSettlementCheck{}
	}
	wireCacheRead, err := o.resolveCacheReadLocked(wirePrompt)
	if err != nil {
		return stageAWireSettlementCheck{}
	}
	var coreCacheRead *int64
	if coreUsage.InputUsage.Read.Known == 1 {
		v := coreUsage.InputUsage.Read.Tokens
		coreCacheRead = &v
	}
	if wireCacheRead != nil && coreCacheRead != nil && *wireCacheRead != *coreCacheRead {
		return stageAWireSettlementCheck{}
	}
	effectiveCacheRead := coreCacheRead
	if effectiveCacheRead == nil {
		effectiveCacheRead = wireCacheRead
	}

	var wireReasoning *int64
	if o.reasoningTokens != nil {
		if *o.reasoningTokens > wireComp {
			return stageAWireSettlementCheck{}
		}
		v := *o.reasoningTokens
		wireReasoning = &v
	}

	// Path 1: Normal Core-confirmed equal total (InvalidTotals == 0).
	if coreUsage.InputUsage.InvalidTotals == 0 {
		if o.totalTokens != nil && *o.totalTokens != *baseSum {
			return stageAWireSettlementCheck{}
		}
		if coreUsage.TotalTokens != *baseSum {
			return stageAWireSettlementCheck{}
		}
		p, c := wirePrompt, wireComp
		ev := o.buildEvidenceLocked(effectiveCacheRead, wireReasoning, false, 0, "")
		return stageAWireSettlementCheck{
			Confirmed:                true,
			PromptTokens:             &p,
			CompletionTokens:         &c,
			CacheReadTokens:          effectiveCacheRead,
			ReasoningTokens:          wireReasoning,
			ExtraTokens:              0,
			PositiveTotalDiscrepancy: false,
			ObservedResponseModel:    o.observedModel,
			Evidence:                 &ev,
		}
	}

	// Path 2: Bounded Positive Total Discrepancy Compatibility (InvalidTotals == 1).
	// Core's Usage.TotalTokens was normalized via max(); we MUST evaluate raw o.totalTokens AND
	// require an explicit observed response model matching the pinned expectedModelID!
	if coreUsage.InputUsage.InvalidTotals != 1 {
		return stageAWireSettlementCheck{}
	}
	if o.observedModel == "" || o.observedModel != o.expectedModelID {
		return stageAWireSettlementCheck{}
	}
	if o.totalTokens == nil {
		return stageAWireSettlementCheck{}
	}
	wireTotal := *o.totalTokens
	// Condition 6: raw wire total_tokens MUST be strictly greater than prompt_tokens + completion_tokens.
	if wireTotal <= *baseSum {
		return stageAWireSettlementCheck{}
	}
	extra := wireTotal - *baseSum
	if extra <= 0 || coreUsage.TotalTokens != wireTotal {
		return stageAWireSettlementCheck{}
	}
	p, c := wirePrompt, wireComp
	ev := o.buildEvidenceLocked(effectiveCacheRead, wireReasoning, true, extra, StageADiscrepancyCodePositiveTotalUnconfirmed)
	return stageAWireSettlementCheck{
		Confirmed:                true,
		PromptTokens:             &p,
		CompletionTokens:         &c,
		CacheReadTokens:          effectiveCacheRead,
		ReasoningTokens:          wireReasoning,
		ExtraTokens:              extra,
		PositiveTotalDiscrepancy: true,
		ObservedResponseModel:    o.observedModel,
		Evidence:                 &ev,
	}
}

func (o *stageAWireUsageObserver) buildEvidenceLocked(
	cacheRead, reasoning *int64,
	positiveDiscrepancy bool,
	extra int64,
	discrepancyCode string,
) StageAWireUsageEvidence {
	ev := StageAWireUsageEvidence{
		RequestID:                o.requestID,
		RouteID:                  o.routeID,
		ExpectedModelID:          o.expectedModelID,
		ObservedResponseModel:    o.observedModel,
		ObservedResponseIDSHA256: o.observedIDSHA256,
		HTTPStatus:               o.httpStatus,
		StreamMode:               o.streamMode,
		StreamComplete:           o.isStreamCompleteLocked(),
		PositiveTotalDiscrepancy: positiveDiscrepancy,
		ExtraTokens:              extra,
		DiscrepancyCode:          discrepancyCode,
	}
	if o.promptTokens != nil {
		v := *o.promptTokens
		ev.WirePromptTokens = &v
	}
	if o.completionTokens != nil {
		v := *o.completionTokens
		ev.WireCompletionTokens = &v
	}
	if o.totalTokens != nil {
		v := *o.totalTokens
		ev.WireTotalTokens = &v
	}
	if cacheRead != nil {
		v := *cacheRead
		ev.WireCacheReadTokens = &v
	}
	if o.cacheMissTokens != nil {
		v := *o.cacheMissTokens
		ev.WireCacheMissTokens = &v
	}
	if reasoning != nil {
		v := *reasoning
		ev.WireReasoningTokens = &v
	}
	return ev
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

// ValidateStageAWireUsageEvidence validates trusted raw-wire usage evidence supplied for a Stage A
// request settlement or unconfirmed-usage reconciliation. It enforces:
//   - exact (RequestID, RouteID, ExpectedModelID) binding and no model drift;
//   - mandatory non-empty ObservedResponseModel == modelID for positive discrepancies;
//   - presence-and-value parity for ReasoningTokens and CacheReadTokens;
//   - validated cache read+miss consistency against PromptTokens;
//   - fixed DiscrepancyCode, SHA-256-only ObservedResponseIDSHA256, and validated SourceEvidenceRef;
//   - zero-token failed-request attestation when requestStatus == StageARequestFailed and counts == 0.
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
	if err := ValidateStageASourceEvidenceRef(ev.AuthoritativeZeroUsageRecordID); err != nil {
		return fmt.Errorf("%w: invalid authoritativeZeroUsageRecordId: %v", ErrStageAPreregistrationInvalid, err)
	}
	obsModel := strings.TrimSpace(ev.ObservedResponseModel)
	if obsModel != "" && obsModel != strings.TrimSpace(modelID) {
		return fmt.Errorf("%w: wire evidence observedResponseModel=%q drifts from %q", ErrStageAPreregistrationInvalid, obsModel, modelID)
	}
	if cacheWriteTokens != nil {
		return fmt.Errorf("%w: OpenAI-compatible wire evidence does not attest cacheWriteTokens", ErrStageAPreregistrationInvalid)
	}
	if ev.WirePromptTokens == nil || ev.WireCompletionTokens == nil || ev.WireTotalTokens == nil {
		return fmt.Errorf("%w: wire evidence requires explicit wirePromptTokens, wireCompletionTokens, and wireTotalTokens", ErrStageAUnconfirmedAccountingLocked)
	}
	if *ev.WirePromptTokens < 0 || *ev.WireCompletionTokens < 0 || *ev.WireTotalTokens < 0 {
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
	if ev.WireCacheMissTokens != nil {
		if *ev.WireCacheMissTokens < 0 || *ev.WireCacheMissTokens > promptTokens {
			return fmt.Errorf("%w: invalid wire cacheMissTokens", ErrStageAPreregistrationInvalid)
		}
		if ev.WireCacheReadTokens != nil {
			sum, err := sumStageATokens(*ev.WireCacheReadTokens, *ev.WireCacheMissTokens)
			if err != nil || *sum != promptTokens {
				return fmt.Errorf("%w: wire cache read+miss conflicts with promptTokens", ErrStageAPreregistrationInvalid)
			}
		} else if cacheReadTokens != nil {
			sum, err := sumStageATokens(*cacheReadTokens, *ev.WireCacheMissTokens)
			if err != nil || *sum != promptTokens {
				return fmt.Errorf("%w: settlement cacheRead + wire cacheMiss conflicts with promptTokens", ErrStageAPreregistrationInvalid)
			}
		}
	}

	// Failed-request zero-usage attestation: HTTP failure or SSE truncation alone is NEVER proof
	// of zero upstream token consumption; clearing a metered failed lock requires BOTH an explicit
	// authoritative upstream zero-usage accounting record ID AND a validated provenance reference,
	// plus an observed non-zero failure HTTP status (4xx/5xx or 200 with incomplete stream).
	isZeroFailedAttestation := requestStatus == StageARequestFailed &&
		promptTokens == 0 && completionTokens == 0 && extraTokens == 0 &&
		!positiveDiscrepancy && *ev.WireTotalTokens == 0 &&
		cacheReadTokens == nil && reasoningTokens == nil &&
		ev.WireCacheMissTokens == nil &&
		strings.TrimSpace(ev.AuthoritativeZeroUsageRecordID) != "" &&
		strings.TrimSpace(ev.SourceEvidenceRef) != "" &&
		((ev.HTTPStatus >= http.StatusBadRequest && ev.HTTPStatus <= 599) ||
			(ev.HTTPStatus == http.StatusOK && !ev.StreamComplete))
	if isZeroFailedAttestation {
		if ev.PositiveTotalDiscrepancy || ev.ExtraTokens != 0 || ev.DiscrepancyCode != "" {
			return fmt.Errorf("%w: zero-usage failed attestation cannot carry discrepancy metadata", ErrStageAPreregistrationInvalid)
		}
		return nil
	}
	if strings.TrimSpace(ev.AuthoritativeZeroUsageRecordID) != "" {
		return fmt.Errorf("%w: authoritativeZeroUsageRecordId is only valid on zero-usage failed-request attestations", ErrStageAPreregistrationInvalid)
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
