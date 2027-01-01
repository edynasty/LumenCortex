package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// This is the successful paired execution transaction. A relation or a
// live Target owner is required, and the reporter supplies no identity or text.
func stageContractDrift(ctx context.Context, c *sql.Conn, x ToolCommit) error {
	if err := decodeSentinel(x.Sentinel.Args, &struct{}{}); err != nil {
		return err
	}
	r, err := c.ExecContext(ctx, `UPDATE session_relations SET metadata_json=json_set(metadata_json,'$.state','blocked','$.reason','contract_drift')
 WHERE child_session_id=? AND kind='execution' AND json_extract(metadata_json,'$.workUnitId')<>''
 AND json_extract(metadata_json,'$.contractRev') IN (1,2) AND json_extract(metadata_json,'$.reason') IS NULL`, x.SessionID)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil || n == 1 {
		return err
	}
	return updateOne(ctx, c, `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms)
 SELECT home,dispatch_id,'contract_drift','confirmed',CAST(unixepoch('subsec')*1000 AS INTEGER) FROM dispatch_tickets
 WHERE session_id=? AND run_id=? AND run_epoch=? AND state='running' AND harness='lcx' AND spec_version=2 AND contract_rev>0 AND min(until_ms,deadline_ms)>unixepoch('subsec')*1000`, []any{x.SessionID, x.RunID, x.Owner.Epoch})
}

// DispatchDrift returns only the authorized scope digest and the durable
// artifact reference. No claimed progress or generated text crosses homes.
func (s *Store) DispatchDrift(ctx context.Context, j dispatch.Job) (*dispatch.StructuredDrift, error) {
	o := j.Order
	if o.WorkUnitID == "" || o.ContractRev < 1 {
		return nil, nil
	}
	t, err := targetForJob(ctx, s.db, j)
	if err != nil {
		return nil, err
	}
	var seq int64
	err = s.db.QueryRowContext(ctx, `SELECT m.seq FROM session_messages m JOIN dispatch_effects x ON x.home=? AND x.dispatch_id=? AND x.effect='contract_drift' AND x.stage='confirmed'
 WHERE m.session_id=? AND m.role='tool' AND json_extract(m.json,'$.name')='report_contract_drift' AND json_extract(m.json,'$.ok')=1 ORDER BY m.seq DESC LIMIT 1`, j.Home, j.ID, t.Target.SessionID).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	paths, err := json.Marshal(o.Paths)
	if err != nil {
		return nil, err
	}
	return &dispatch.StructuredDrift{WorkUnitID: o.WorkUnitID, ContractRev: o.ContractRev, ReasonCode: "contract_changed", ArtifactSeq: seq, PathsDigest: dispatchTextDigest(string(paths))}, nil
}
