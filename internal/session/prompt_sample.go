package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/window"
)

// LatestPromptSample binds the numeric observation to its answered envelope,
// not to the last session total, an auto judge, a discarded attempt, or a
// similarly named model at a different endpoint. Old steps have no meter.
// Walk the envelope index newest first; do not read message bodies into Go.
func (s *Store) LatestPromptSample(ctx context.Context, id, route string) (window.Calibration, error) {
	var c window.Calibration
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(a.json,'$.window.tokens'),json_extract(a.json,'$.promptTokens')
 FROM request_envelopes e CROSS JOIN agent_steps a ON a.session_id=e.session_id AND a.step=e.step
 WHERE e.session_id=? AND e.purpose='main' AND e.state<>'failed' AND e.state='answered'
 AND CASE WHEN json_valid(e.prefix_evidence_json) THEN json_extract(e.prefix_evidence_json,'$.shape.route')=? END
 AND CASE WHEN json_valid(a.json) THEN
   json_extract(a.json,'$.projection.requestId')=e.request_id
   AND json_type(a.json,'$.window.tokens')='integer' AND json_extract(a.json,'$.window.tokens')>0
   AND json_type(a.json,'$.promptTokens')='integer' AND json_extract(a.json,'$.promptTokens')>0 END
 AND EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=e.session_id AND m.seq=e.answered_seq AND m.role='assistant')
 ORDER BY e.rowid DESC LIMIT 1`, id, route).Scan(&c.Estimated, &c.Observed)
	if errors.Is(err, sql.ErrNoRows) {
		return window.Calibration{}, nil
	}
	return c, err
}

// WindowEpoch supplements an answered step's existing route and budget facts.
// Base is a digest of the system and tools only, never a provider Echo or view.
type WindowEpoch struct {
	Base          []byte `json:"base"`
	WorkingTokens int    `json:"workingTokens"`
	Revision      int64  `json:"revision"`
}

// WindowHold is a reversible preference, not an exposure receipt or a transcript floor.
type WindowHold struct {
	WindowEpoch
	ModelRef                        config.ModelRef
	Route, Mode                     string
	FirstSeq, Floor, ShakeBeforeSeq int64
	Context, Output                 int
}

// LatestWindowHold considers exactly the last answered main envelope. Unlike a
// meter, a missing, unlinked or legacy step must not resurrect an older window
// (including one from a previous route). Read no message or step bodies into Go.
func (s *Store) LatestWindowHold(ctx context.Context, id string) (WindowHold, error) {
	var h WindowHold
	var epoch, prefix string
	err := s.db.QueryRowContext(ctx, `SELECT e.first_seq,e.prefix_evidence_json,
		json_extract(a.json,'$.modelRef'),json_extract(a.json,'$.window.hold'),
		json_extract(a.json,'$.contextBudget.windowStartSeq'),coalesce(json_extract(a.json,'$.contextBudget.shakeBeforeSeq'),0),
		json_extract(a.json,'$.contextBudget.contextLimit'),json_extract(a.json,'$.contextBudget.outputReserve')
		FROM (SELECT session_id,step,request_id,first_seq,last_seq,answered_seq,prefix_evidence_json
			FROM request_envelopes WHERE session_id=? AND purpose='main' AND state<>'failed' AND state='answered'
			ORDER BY rowid DESC LIMIT 1) e
		JOIN agent_steps a ON a.session_id=e.session_id AND a.step=e.step
		JOIN session_messages m ON m.session_id=e.session_id AND m.seq=e.answered_seq AND m.role='assistant'
		WHERE e.first_seq>=0 AND e.first_seq<=e.last_seq AND e.last_seq<e.answered_seq AND e.prefix_evidence_json IS NOT NULL
		AND CASE WHEN json_valid(a.json) THEN
			json_extract(a.json,'$.projection.requestId')=e.request_id AND json_type(a.json,'$.projection.floorRelaxed')='false'
			AND json_extract(a.json,'$.window.firstSeq')=e.first_seq AND json_extract(a.json,'$.window.dropped')>0
			AND json_type(a.json,'$.modelRef')='text' AND json_extract(a.json,'$.contextBudget.version')=1
			AND json_type(a.json,'$.contextBudget.contextLimit')='integer' AND json_type(a.json,'$.contextBudget.outputReserve')='integer'
			AND json_type(a.json,'$.contextBudget.windowStartSeq')='integer'
			AND coalesce(json_type(a.json,'$.contextBudget.shakeBeforeSeq'),'integer')='integer'
			AND json_type(a.json,'$.window.hold.workingTokens')='integer' AND json_type(a.json,'$.window.hold.revision')='integer'
			AND length(json_extract(a.json,'$.window.hold'))<=256 END`, id).Scan(
		&h.FirstSeq, &prefix, &h.ModelRef, &epoch, &h.Floor, &h.ShakeBeforeSeq, &h.Context, &h.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return WindowHold{}, nil
	}
	if err != nil {
		return WindowHold{}, err
	}
	evidence, err := decodePrefixEvidence(prefix)
	if err != nil || evidence.Shape.FirstSeq != h.FirstSeq || json.Unmarshal([]byte(epoch), &h.WindowEpoch) != nil {
		return WindowHold{}, nil
	}
	h.Route, h.Mode = evidence.Shape.Route, evidence.Shape.Mode
	return h, nil
}
