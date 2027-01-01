package migrate

import (
	"errors"
	"testing"
)

func TestV54BatchRoundTrip(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	prev, next := embeddedUpTo(t, 53), embeddedUpTo(t, 54)
	w := open(t, dir, prev)
	mustExec(t, w.DB, delegationGoal+delegationDispatch)
	before := dumpAll(t, w.DB)
	closeWS(t, w)
	w = open(t, dir, next)
	closeWS(t, w)
	if from, to, err := Downgrade(ctx, dir, next, 53); err != nil || from != 54 || to != 53 {
		t.Fatal(from, to, err)
	}
	w = open(t, dir, prev)
	if dumpAll(t, w.DB) != before {
		t.Fatal("changed 0053 history")
	}
	mustExec(t, w.DB, `INSERT INTO bot_dispatch_waits(dispatch_id,generation,policy_revision,direct_draft,state) VALUES('d',1,1,0,'ready')`)
	closeWS(t, w)
	w = open(t, dir, next)
	if qInt(t, w.DB, `SELECT result_seq-consumed_seq FROM goal_episodes`) != 1 || qInt(t, w.DB, `SELECT result_seq FROM bot_dispatches`) != 1 {
		t.Fatal("lost unread legacy result")
	}
	closeWS(t, w)
	if _, to, err := Downgrade(ctx, dir, next, 53); err == nil || to != 54 {
		t.Fatal("erased unread result")
	}
	w = open(t, dir, next)
	mustExec(t, w.DB, `UPDATE bot_dispatches SET batch_id='b',result_seq=NULL;UPDATE goal_episodes SET result_seq=0`)
	closeWS(t, w)
	if _, to, err := Downgrade(ctx, dir, next, 53); err == nil || to != 54 {
		t.Fatal("erased batch history")
	}
	w = open(t, dir, next)
	mustExec(t, w.DB, `DROP INDEX idx_dispatch_batch;CREATE UNIQUE INDEX idx_dispatch_batch ON bot_dispatches(batch_id,goal_id,slot_no) WHERE batch_id<>''`)
	closeWS(t, w)
	if x, err := Open(ctx, dir, next); !errors.Is(err, ErrSchemaMismatch) {
		if x != nil {
			closeWS(t, x)
		}
		t.Fatal("accepted altered key order", err)
	}
}
