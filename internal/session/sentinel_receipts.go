package session

import "context"

// Recover only a committed Home receipt. NativeCommandID binds principal,
// method, namespace, command, intent and DB incarnation. Never synthesize a
// success from a later Goal state, or run an operation to learn its result.
func (s *Store) CardByOperation(ctx context.Context, rec HostCommandReceipt) (Card, error) {
	var card Card
	err := s.db.QueryRowContext(ctx, `SELECT s.card_id,s.bot_id,s.authority_revision,s.state,s.revision,coalesce(s.goal_id,''),d.decision_id,coalesce(k.continuation_id,'')
 FROM sentinel_decisions d JOIN sentinel_cards s USING(card_id) LEFT JOIN sentinel_continuations k USING(decision_id)
 WHERE d.operation_id=? AND d.actor=? AND d.intent_digest=? AND d.decision_digest=s.decision_digest AND d.observed_revision+1=s.revision
 AND s.state IN ('answered','cancelled','rejected') AND s.presentation_json IS NOT NULL`, NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest).
		Scan(&card.ID, &card.BotID, &card.AuthorityRevision, &card.State, &card.Revision, &card.GoalID, &card.DecisionID, &card.ContinuationID)
	return card, err
}

func (s *Store) RoutineByOperation(ctx context.Context, rec HostCommandReceipt) (Routine, error) {
	var r Routine
	err := s.db.QueryRowContext(ctx, `SELECT h.routine_id,r.bot_id,r.authority_revision,h.state,h.revision,coalesce(h.goal_id,'')
 FROM routine_commands h JOIN routines r USING(routine_id)
 WHERE h.operation_id=? AND h.actor=? AND h.intent_digest=? AND h.digest=r.digest AND r.spec<>'{}'`, NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest).
		Scan(&r.ID, &r.BotID, &r.AuthorityRevision, &r.State, &r.Revision, &r.GoalID)
	return r, err
}

// The test command acknowledges queue admission, not actual delivery.
func (s *Store) NotificationTestByOperation(ctx context.Context, rec HostCommandReceipt, authority int64) (Notification, error) {
	n := Notification{State: "queued", Revision: 1}
	err := s.db.QueryRowContext(ctx, `SELECT d.delivery_id FROM notification_events e JOIN notification_deliveries d USING(event_id)
 WHERE e.source_kind='test' AND e.source_id=? AND e.authority_revision=? AND d.channel_id=e.test_channel_id AND d.channel_revision=e.source_revision`, sha256SumHex(NativeCommandID(rec, s.DBIncarnation())), authority).Scan(&n.ID)
	return n, err
}
