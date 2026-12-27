package session

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/edynasty/LumenCortex/config"
)

// PrefixShape describes the observed parts of one main-request projection, not the provider's cache usage.
// Route and content are represented by digests; no message, tool body or private provider echo belongs here.
type PrefixShape struct {
	Route        string `json:"route"`
	System       string `json:"system"`
	State        string `json:"state"`
	Tools        string `json:"tools"`
	Mode         string `json:"mode"`
	ReceiptNotes bool   `json:"receiptNotes"`
	DisableCache bool   `json:"disableCache"`
	CacheTTL     string `json:"cacheTtl"`
	FirstSeq     int64  `json:"firstSeq"`
	Effort       string `json:"effort"`
	// Ordered fixed-width fingerprints of the insertion seq and text digest.
	// No view must encode exactly as it did in the original Format 26 rows.
	View []byte `json:"view,omitempty"`
	// One digest of the visible folds, including intervals and revisions. Omit
	// it entirely for unchanged legacy shapes, even those with observations.
	Folds string `json:"folds,omitempty"`
}

// PrefixEvidence is what a main request stores for the next main request of its session to compare with.
type PrefixEvidence struct {
	Version           int         `json:"version"`
	Shape             PrefixShape `json:"shape"`
	PreviousRequestID string      `json:"previousRequestId,omitempty"`
	Reasons           []string    `json:"reasons"`
}

// Reasons of a prefix comparison, in the only order they are stored.
const (
	PrefixReasonFirst        = "first_request"
	PrefixReasonUnmeasured   = "previous_unmeasured"
	PrefixReasonRoute        = "route_changed"
	PrefixReasonSystem       = "system_changed"
	PrefixReasonState        = "task_state_changed"
	PrefixReasonTools        = "tool_schema_changed"
	PrefixReasonProjection   = "projection_changed"
	PrefixReasonWindowStart  = "window_start_changed"
	PrefixReasonViewReset    = "view_reset"
	PrefixReasonEffort       = "effort_changed"
	PrefixReasonCachePolicy  = "cache_policy_changed"
	PrefixReasonSameObserved = "same_observed_shape"
	prefixEvidenceVersion    = 1
	maxPrefixEvidenceBytes   = 2048
	// Six bytes per observation (like shortDigest) encode as eight base64 bytes.
	// Even MaxEnvelopeRefs fingerprints leave 1024 bytes for the other fields.
	// These are telemetry only; the envelope retains the full SHA-256 refs.
	PrefixViewDigestBytes = 6
)

// validShape checks the closed format of a shape: full digests, the two modes, a nonnegative first sequence, a known effort.
func validShape(s PrefixShape) error {
	for _, d := range []string{s.Route, s.System, s.State, s.Tools} {
		if !digestRE.MatchString(d) {
			return invalid("invalid prefix digest")
		}
	}
	if s.Folds != "" && !digestRE.MatchString(s.Folds) {
		return invalid("invalid prefix fold digest")
	}
	if s.Mode != "full" && s.Mode != "compact" {
		return invalid("invalid prefix mode")
	}
	if s.FirstSeq < 0 {
		return invalid("invalid prefix window start")
	}
	if len(s.View)%PrefixViewDigestBytes != 0 || len(s.View) > MaxEnvelopeRefs*PrefixViewDigestBytes {
		return invalid("invalid prefix observation sequence")
	}
	if s.CacheTTL != "" && s.CacheTTL != "5m" && s.CacheTTL != "1h" && s.CacheTTL != "24h" {
		return invalid("invalid prefix cache policy")
	}
	if s.Effort != "" && !config.Effort(s.Effort).IsLevel() {
		return invalid("invalid prefix effort")
	}
	return nil
}

var prefixReasonOrder = [...]string{PrefixReasonFirst, PrefixReasonUnmeasured, PrefixReasonRoute, PrefixReasonSystem,
	PrefixReasonState, PrefixReasonTools, PrefixReasonProjection, PrefixReasonWindowStart, PrefixReasonViewReset, PrefixReasonEffort, PrefixReasonCachePolicy, PrefixReasonSameObserved}

// Format 26 writes canonical JSON only. Refuse missing fields (including false/zero), extra keys,
// duplicate keys and trailing data rather than treating a damaged predecessor as an unchanged prefix.
func decodePrefixEvidence(raw string) (*PrefixEvidence, error) {
	var e PrefixEvidence
	if len(raw) > maxPrefixEvidenceBytes || json.Unmarshal([]byte(raw), &e) != nil || e.Version != prefixEvidenceVersion || len(e.Reasons) == 0 {
		return nil, invalid("invalid stored prefix evidence")
	}
	if err := validShape(e.Shape); err != nil {
		return nil, err
	}
	if err := checkOptionalID("previous request id", e.PreviousRequestID); err != nil {
		return nil, invalid("invalid prefix predecessor")
	}
	last := -1
	for _, reason := range e.Reasons {
		i := slices.Index(prefixReasonOrder[:], reason)
		if i <= last || (reason == PrefixReasonFirst) != (e.PreviousRequestID == "") {
			return nil, invalid("invalid prefix comparison")
		}
		if reason == PrefixReasonViewReset && last == slices.Index(prefixReasonOrder[:], PrefixReasonWindowStart) {
			return nil, invalid("view reset during a window change")
		}
		if len(e.Reasons) != 1 && (reason == PrefixReasonFirst || reason == PrefixReasonUnmeasured || reason == PrefixReasonSameObserved) {
			return nil, invalid("conflicting prefix reasons")
		}
		last = i
	}
	encoded, err := json.Marshal(&e)
	if err != nil || raw != string(encoded) {
		return nil, invalid("noncanonical stored prefix evidence")
	}
	return &e, nil
}

// An appended transcript suffix alone is not prefix drift. A truncated window start is.
func comparePrefix(prev PrefixShape, next PrefixShape) []string {
	var out []string
	if prev.Route != next.Route {
		out = append(out, PrefixReasonRoute)
	}
	if prev.System != next.System {
		out = append(out, PrefixReasonSystem)
	}
	if prev.State != next.State {
		out = append(out, PrefixReasonState)
	}
	if prev.Tools != next.Tools {
		out = append(out, PrefixReasonTools)
	}
	if prev.Mode != next.Mode || prev.ReceiptNotes != next.ReceiptNotes || prev.Folds != next.Folds {
		out = append(out, PrefixReasonProjection)
	}
	if prev.FirstSeq != next.FirstSeq {
		out = append(out, PrefixReasonWindowStart)
	} else if !bytes.HasPrefix(next.View, prev.View) {
		out = append(out, PrefixReasonViewReset)
	}
	if prev.Effort != next.Effort {
		out = append(out, PrefixReasonEffort)
	}
	if prev.DisableCache != next.DisableCache || prev.CacheTTL != next.CacheTTL {
		out = append(out, PrefixReasonCachePolicy)
	}
	if len(out) == 0 {
		return []string{PrefixReasonSameObserved}
	}
	return out
}

// Look up the immediately preceding possibly dispatched main request inside the admission's writer
// transaction. Do not skip NULL legacy measurements or unknown outcomes, or use wall-clock order.
func prefixForAdmission(ctx context.Context, conn *sql.Conn, sessionID string, shape PrefixShape) (*PrefixEvidence, error) {
	e := &PrefixEvidence{Version: prefixEvidenceVersion, Shape: shape}
	var raw sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT request_id, prefix_evidence_json FROM request_envelopes
		WHERE session_id=? AND purpose='main' AND state<>'failed' ORDER BY rowid DESC LIMIT 1`, sessionID).Scan(&e.PreviousRequestID, &raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		e.Reasons = []string{PrefixReasonFirst}
	case err != nil:
		return nil, err
	case !raw.Valid:
		e.Reasons = []string{PrefixReasonUnmeasured}
	default:
		prev, err := decodePrefixEvidence(raw.String)
		if err != nil {
			return nil, err
		}
		e.Reasons = comparePrefix(prev.Shape, shape)
	}
	return e, nil
}
