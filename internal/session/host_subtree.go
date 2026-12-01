package session

import "context"

// ActiveSubtreeRuns traverses only execution relations and returns at most limit active identities.
// UNION deduplicates the root and also terminates if old imported state contains a cycle.
func (s *Store) ActiveSubtreeRuns(ctx context.Context, root string, limit int) ([]RunOwner, bool, error) {
	rows, err := s.db.QueryContext(ctx, `WITH RECURSIVE descendants(id) AS (
		SELECT ? UNION SELECT r.child_session_id FROM session_relations r JOIN descendants d ON r.parent_session_id=d.id WHERE r.kind IN ('subagent','execution')
	) SELECT s.id,s.current_run_id,s.run_epoch FROM descendants d JOIN sessions s ON s.id=d.id
	WHERE s.status='running' AND s.current_run_id<>'' ORDER BY s.id LIMIT ?`, root, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []RunOwner
	for rows.Next() {
		if len(out) == limit {
			return out, true, nil
		}
		var row RunOwner
		if err := rows.Scan(&row.SessionID, &row.RunID, &row.Epoch); err != nil {
			return nil, false, err
		}
		out = append(out, row)
	}
	return out, false, rows.Err()
}
