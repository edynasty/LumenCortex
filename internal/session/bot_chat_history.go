package session

import (
	"context"
	"database/sql"
	"errors"
)

// BotChatActivity is a display hint. Only a committed Turn owns the Session;
// a delayed event from a previous epoch must never make it look active again.
type BotChatActivity struct {
	TurnID, State, Tool string
	Step                int64
}

func (s *Store) BotChatActivity(ctx context.Context, sid string) (BotChatActivity, error) {
	var a BotChatActivity
	err := s.db.QueryRowContext(ctx, `SELECT t.turn_id,t.state,
 CASE WHEN t.state='running' THEN coalesce((SELECT max(step) FROM request_envelopes WHERE run_id=t.run_id AND session_id=t.session_id),0) ELSE 0 END,
 CASE WHEN t.state='running' THEN coalesce((SELECT CASE WHEN type='tool.start' THEN json_extract(event_json,'$.data.name') END
 FROM runtime_events WHERE session_id=t.session_id AND run_id=t.run_id AND type IN ('tool.start','tool.end') ORDER BY cursor DESC LIMIT 1),'') ELSE '' END
 FROM bot_turns t WHERE t.session_id=? ORDER BY t.epoch DESC LIMIT 1`, sid).Scan(&a.TurnID, &a.State, &a.Step, &a.Tool)
	if errors.Is(err, sql.ErrNoRows) {
		return BotChatActivity{}, nil
	}
	return a, err
}

// Link decisions only via the exact answered request and execution, never via
// model text, guessed turn order or provider call ID alone. No tool payloads.
type BotChatLink struct{ CardID, RoutineID string }

func (s *Store) BotChatLinks(ctx context.Context, sid string, first, last int64) (map[int64]BotChatLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.answered_seq,coalesce(k.card_id,''),coalesce(p.routine_id,'')
 FROM request_envelopes r JOIN derived_origins x ON x.source_ref=r.request_id AND x.session_id=r.session_id AND x.run_id=r.run_id AND x.kind='execution'
 LEFT JOIN sentinel_cards k ON k.execution_id=x.execution_id AND k.session_id=r.session_id AND k.run_id=r.run_id AND k.published_ms IS NOT NULL AND k.presentation_json IS NOT NULL
 LEFT JOIN routines p ON p.execution_id=x.execution_id AND p.session_id=r.session_id AND p.run_id=r.run_id
 WHERE r.session_id=? AND r.state='answered' AND r.answered_seq BETWEEN ? AND ? AND (k.card_id IS NOT NULL OR p.routine_id IS NOT NULL)`, sid, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]BotChatLink)
	for rows.Next() {
		var seq int64
		var v BotChatLink
		if err := rows.Scan(&seq, &v.CardID, &v.RoutineID); err != nil {
			return nil, err
		}
		out[seq] = v
	}
	return out, rows.Err()
}
