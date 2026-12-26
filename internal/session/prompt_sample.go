package session

import (
	"context"
	"database/sql"
	"errors"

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
