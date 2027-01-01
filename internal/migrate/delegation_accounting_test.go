package migrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

const historicalTickets = `INSERT INTO dispatch_tickets(home,dispatch_id,order_id,digest,objective_digest,final_digest,
 grant_id,grant_revision,episode_id,workspace_id,incarnation,harness,owner,fence,until_ms,deadline_ms,
 request_limit,tool_limit,session_id,checkout_id,run_id,run_epoch,state) VALUES
 ('a','clean','o','ord','obj','final','g',1,'e','w','i','lcx','worker',3,4,5,1,0,'s1','c1','run1',1,'settled'),
 ('a','dirty','o','ord','obj','final','g',1,'e','w','i','omp','worker',3,4,5,0,0,'s2','c2',NULL,NULL,'cancelled'),
 ('a','tomb','o','ord','obj','final','g',1,'e','w','i','omp','worker',3,4,5,0,0,NULL,NULL,NULL,NULL,'cancelled');
 INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor)
 VALUES('v22','actor','bot.dispatch.merge','intent','{"result":"frozen"}',22);`

func TestV53QuarantineAndRollback(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old := embeddedUpTo(t, 52)
	w := open(t, dir, old)
	mustExec(t, w.DB, historicalTickets)
	e := dispatch.Evidence{DispatchID: "clean", ResultID: "result_run1", OrderDigest: "ord", Harness: "lcx", State: "succeeded",
		Target:     dispatch.RunRef{WorkspaceID: "w", Incarnation: "i", SessionID: "s1", CheckoutID: "c1", RunID: "run1", Epoch: 1},
		UsageKnown: true, CleanupConfirmed: true}
	e.Digest = dispatch.EvidenceDigest(e)
	evidence, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, w.DB, `INSERT INTO dispatch_results(home,dispatch_id,result_id,digest,evidence,created_ms,ack_ms)
	 VALUES('a','clean',?,?,?,5,6)`, e.ResultID, e.Digest, string(evidence))
	before := dumpAll(t, w.DB)
	closeWS(t, w)
	next := embeddedUpTo(t, 53)
	fault := errors.New("after quarantine before version")
	_, at, err := upgradeLocked(ctx, filepath.Join(dir, dbFile), dir, next, StepHook{Version: 53, Run: func(context.Context, *sql.Conn) error { return fault }})
	if !errors.Is(err, fault) || at != 52 {
		t.Fatalf("injected fault at %d: %v", at, err)
	}
	w = open(t, dir, old)
	if dumpAll(t, w.DB) != before {
		t.Fatal("failed upgrade changed historical evidence or schema")
	}
	closeWS(t, w)
	w = open(t, dir, next)
	if qInt(t, w.DB, `SELECT count(*) FROM dispatch_tickets WHERE executor_unconfirmed=(session_id IS NOT NULL)
	 AND effect_unconfirmed=(session_id IS NOT NULL) AND contract_rev=0 AND effect_resolution IS NULL`) != 3 {
		t.Fatal("upgrade trusted an old result, missed an executor or quarantined a tombstone")
	}
	after := dumpAll(t, w.DB)
	closeWS(t, w)
	if from, to, err := Downgrade(ctx, dir, next, 52); err == nil || from != 53 || to != 53 {
		t.Fatalf("discarded historical quarantine: %d->%d: %v", from, to, err)
	}
	w = open(t, dir, next)
	if dumpAll(t, w.DB) != after {
		t.Fatal("refused downgrade mutated quarantine")
	}
	// Only the ticket with a matching local cleanup proof can be released.
	// Verification itself belongs to Target startup, not the migration.
	if qInt(t, w.DB, `SELECT count(*) FROM dispatch_results WHERE digest=? AND evidence=? AND ack_ms=6`, e.Digest, string(evidence)) != 1 {
		t.Fatal("upgrade changed authoritative result bytes or ACK")
	}
	mustExec(t, w.DB, `UPDATE dispatch_tickets SET executor_unconfirmed=0,effect_unconfirmed=0 WHERE home='a' AND dispatch_id='clean'`)
	closeWS(t, w)
	if from, to, err := Downgrade(ctx, dir, next, 52); err == nil || from != 53 || to != 53 {
		t.Fatalf("one clean result released a different ticket: %d->%d: %v", from, to, err)
	}
}

func TestV53LosslessRollback(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 52), embeddedUpTo(t, 53)
	w := open(t, dir, old)
	mustExec(t, w.DB, delegationGoal+delegationRoutine+delegationDispatch+`
	 INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor)
	 VALUES('v22','actor','bot.dispatch.merge','intent','{"result":"frozen"}',22);
	 INSERT INTO bot_dispatch_merges(merge_id,operation_id,goal_id,episode_id,dispatch_id,binding_id,manual_approval_id,
	 target_ref,source_commit,source_tree,state,created_ms,publish_deadline_ms)
	 VALUES('m','v22','goal','ep','d','b','v22','ref','commit','tree','queued',2,15)`)
	before := dumpAll(t, w.DB)
	closeWS(t, w)
	w = open(t, dir, next)
	if qInt(t, w.DB, `SELECT count(*) FROM bot_dispatch_merges WHERE manual_approval_id='v22' AND envelope_id IS NULL`) != 1 ||
		qInt(t, w.DB, `SELECT count(*) FROM pragma_foreign_key_check`) != 0 {
		t.Fatal("legacy manual publication no longer bound to its receipt")
	}
	closeWS(t, w)
	// 0053 itself is representable, but 0052 is not. Rolling back the entire
	// sequence must restore the 0053 guards, not leave a partial downgrade.
	if from, to, err := Downgrade(ctx, dir, next, 51); err == nil || from != 53 || to != 53 || !strings.Contains(err.Error(), "0052_delivery_publication") {
		t.Fatalf("cross-version refusal %d->%d: %v", from, to, err)
	}
	if from, to, err := Downgrade(ctx, dir, next, 52); err != nil || from != 53 || to != 52 {
		t.Fatalf("downgrade %d->%d: %v", from, to, err)
	}
	w = open(t, dir, old)
	defer closeWS(t, w)
	if dumpAll(t, w.DB) != before {
		t.Fatal("round trip changed schema, signed routine, command or publication")
	}
}

const delegationGoal = `PRAGMA recursive_triggers=OFF;
 INSERT INTO bot_authority(singleton,bot_id,client_id,generation,revision,revoked) VALUES(1,'bot','p','gen',1,0);
 INSERT INTO bot_workspace_bindings(binding_id,bot_id,workspace_id,canonical_path,db_incarnation,scope_generation,authority_revision,state)
 VALUES('b','bot','w','path','i',1,1,'active');
 INSERT INTO goals(goal_id,bot_id,binding_id,authority_revision,control_session_id,mode,objective,acceptance,spec_digest,
  state,reason,episode_id,updated_ms,acceptance_version)
 VALUES('goal','bot','b',1,'ctl','continuous','work','{}','digest','paused','waiting_dispatch','ep',1,2);
 INSERT INTO goal_episodes(episode_id,goal_id,episode_key,session_id,state) VALUES('ep','goal','k','ctl','active');
 INSERT INTO campaign_budgets(goal_id,max_attempts,max_requests,max_tools,max_active_ms,deadline_ms)
 VALUES('goal',10,100,20,500,1000);`

const delegationRoutine = `INSERT INTO routines(routine_id,bot_id,binding_id,authority_revision,scope_generation,incarnation,session_id,
 run_id,epoch,execution_id,spec,digest,deadline_ms,state,goal_id) VALUES('rt','bot','b',1,1,'i','source','r',1,'x','{}','signed',1000,'enabled','goal');
 INSERT INTO routine_grants(grant_id,routine_id,digest,actor,approved_ms,client_id,generation) VALUES('rg','rt','signed','owner',1,'p','gen');
 INSERT INTO goal_attempts(attempt_id,goal_id,episode_id,ordinal,owner,fence,lease_ms,policy_revision,started_ms,deadline_ms,
 request_limit,tool_limit,state,session_id,settled_ms) VALUES('a','goal','ep',1,'worker',1,1,1,1,100,6,4,'settled','ctl',8);
 INSERT INTO routine_usage(attempt_id,grant_id,episode_id,window_ms,attempts,requests,tools,active_ms)
 VALUES('a','rg','ep',42,1,1,2,3);`

const delegationDispatch = `INSERT INTO bot_work_orders(order_id,revision,bot_id,authority_revision,issuer,goal_id,binding_id,scope_generation,
 workspace_id,incarnation,episode_id,spec,config_digest,digest,spec_version)
 VALUES('o',1,'bot',1,'p','goal','b',1,'w','i','ep','{"harness":"lcx","readDeps":["private"],"pinnedContracts":["private"],"protectedPaths":["private"]}','cfg','ord',2);
 INSERT INTO bot_execution_grants(grant_id,order_id,digest,actor,client_id,generation,expires_ms) VALUES('grant','o','ord','owner','p','gen',999);
 INSERT INTO bot_dispatches(dispatch_id,home,order_id,goal_id,episode_id,grant_id,state,created_ms,deadline_ms)
 VALUES('d','a','o','goal','ep','grant','succeeded',1,100);`

const delegationChannel = `INSERT INTO notification_channels(channel_id,bot_id,authority_revision,revision,kind,state,endpoint,secret_env)
 VALUES('send','bot',1,1,'system','enabled','','');`

const delegationEnvelope = `INSERT INTO bot_delegation_envelopes(envelope_id,bot_id,authority_revision,goal_id,binding_id,scope_generation,
 workspace_id,incarnation,target_ref,spec,digest,expires_ms,state,created_ms)
 VALUES('env','bot',1,'goal','b',1,'w','i','ref','{"protectedPaths":["private"]}','signed-env',200,'active',1);`

func TestV53DownBounds(t *testing.T) {
	set := embeddedUpTo(t, 53)
	for name, seed := range map[string]string{
		"campaign legacy balance": `UPDATE campaign_budgets SET unknown_requests=1`,
		"routine legacy balance":  delegationRoutine + `UPDATE routine_usage SET unknown_ms=1`,
		"unmapped ledger":         delegationRoutine + `INSERT INTO campaign_ledger(attempt_id,kind,unit_id,state) VALUES('a','tool','u','unknown')`,
		"V2 external order":       delegationDispatch + `UPDATE bot_work_orders SET spec='{"harness":"omp"}'`,
		"V2 external ticket":      historicalTickets + `UPDATE dispatch_tickets SET executor_unconfirmed=0,effect_unconfirmed=0; UPDATE dispatch_tickets SET spec_version=2 WHERE dispatch_id='dirty'`,
		"pending delivery":        delegationChannel + `INSERT INTO notification_events(source_kind,source_id,source_revision,event_type,bot_id,authority_revision,goal_id) VALUES('goal','goal',1,'goal.reconciliation_required','bot',1,'goal')`,
		"global receipt": `INSERT INTO host_command_namespaces(namespace,principal_id,workspace_id,status,created_at) VALUES('ns','p','w','active','at');
		 INSERT INTO host_command_receipts(namespace,command_id,principal_id,workspace_id,method,intent_digest,phase,created_at,updated_at)
		 VALUES('ns','cmd','p','w','goal.budget.updateV2','digest','admitted','at','at')`,
		"envelope":          delegationEnvelope,
		"budget":            `UPDATE campaign_budgets SET unknown_ext_dispatches=1`,
		"alarm":             `UPDATE goals SET reconcile_event_revision=1`,
		"manual resolution": historicalTickets + `UPDATE dispatch_tickets SET executor_unconfirmed=0,effect_unconfirmed=0,effect_resolution='{"digest":"proof"}'`,
		"command":           `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES('cmd','a','goal.budget.updateV2','digest','{}',23)`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w := open(t, dir, set)
			mustExec(t, w.DB, delegationGoal+seed)
			before := dumpAll(t, w.DB)
			closeWS(t, w)
			if from, to, err := Downgrade(t.Context(), dir, set, 52); err == nil || from != 53 || to != 53 || !strings.Contains(err.Error(), "0053_delegation_accounting") {
				t.Fatalf("downgrade %d->%d: %v", from, to, err)
			}
			w = open(t, dir, set)
			defer closeWS(t, w)
			if dumpAll(t, w.DB) != before {
				t.Fatal("failed downgrade deleted evidence")
			}
		})
	}
}

func TestV53FrozenUsage(t *testing.T) {
	dir, set := t.TempDir(), embeddedUpTo(t, 53)
	w := open(t, dir, embeddedUpTo(t, 52))
	mustExec(t, w.DB, delegationGoal+delegationRoutine+delegationDispatch+`
	 INSERT INTO bot_work_orders(order_id,revision,bot_id,authority_revision,issuer,goal_id,binding_id,scope_generation,workspace_id,incarnation,spec,config_digest,digest)
	 VALUES('o2',1,'bot',1,'p','goal','b',1,'w','i','{}','cfg','d2');
	 INSERT INTO bot_execution_grants(grant_id,order_id,digest,actor,client_id,generation,expires_ms) VALUES('g2','o2','d2','actor','p','gen',999);
	 INSERT INTO bot_dispatches(dispatch_id,home,order_id,goal_id,episode_id,grant_id,state,created_ms,deadline_ms)
	 VALUES('d2','a','o2','goal','ep','g2','failed',1,100);
	 INSERT INTO bot_dispatch_reservations(dispatch_id,state,grant_id,episode_id,window_ms,max_requests,max_tools,max_ms,attempts,requests,tools,active_ms,unknown_requests,unknown_tools,unknown_ms)
	 VALUES('d','frozen','rg','ep',42,5,4,80,1,2,1,20,3,3,60),('d2','frozen','rg','ep',42,2,1,10,0,0,0,0,2,1,10);
	 UPDATE campaign_budgets SET attempts=2,requests=3,tools=3,active_ms=23,unknown_requests=5,unknown_ms=70;`)
	closeWS(t, w)
	w = open(t, dir, set)
	if qInt(t, w.DB, `SELECT count(*) FROM bot_dispatch_reservations WHERE state='frozen' AND usage_known=0 AND effect_confirmed=0 AND attempts+unknown_attempts=1`) != 2 ||
		qInt(t, w.DB, `SELECT count(*) FROM campaign_budgets WHERE attempts=2 AND requests=3 AND tools=3 AND active_ms=23 AND unknown_attempts=1 AND unknown_requests=5 AND unknown_tools=4 AND unknown_ms=70`) != 1 {
		t.Fatal("legacy upgrade charged known units twice or released frozen balances")
	}
	closeWS(t, w)
	if _, to, err := Downgrade(t.Context(), dir, set, 52); err == nil || to != 53 {
		t.Fatalf("dropped frozen rows: version %d, %v", to, err)
	}
	w = open(t, dir, set)
	defer closeWS(t, w)
	mustExec(t, w.DB, `UPDATE routine_usage SET unknown_requests=1,unknown_tools=2,unknown_ms=3;
	 UPDATE bot_dispatch_reservations SET ext_dispatches=1,unknown_ext_dispatches=1,ext_wall_ms=9,unknown_ext_ms=11 WHERE dispatch_id='d'`)
	if qInt(t, w.DB, `SELECT count(*) FROM routine_campaign_usage WHERE grant_id='rg' AND episode_id='ep' AND window_ms=42 AND (
	 (attempt_id='a' AND dispatch_id IS NULL AND attempts=1 AND requests=2 AND tools=4 AND active_ms=6 AND ext_dispatches=0 AND ext_wall_ms=0)
	 OR (attempt_id IS NULL AND dispatch_id='d' AND attempts=1 AND requests=5 AND tools=4 AND active_ms=80 AND ext_dispatches=2 AND ext_wall_ms=20)
	 OR (attempt_id IS NULL AND dispatch_id='d2' AND attempts=1 AND requests=2 AND tools=1 AND active_ms=10 AND ext_dispatches=0 AND ext_wall_ms=0))`) != 3 {
		t.Fatal("view dropped claim identity, misattributed a window, or miscounted unknown units")
	}
	for _, state := range []string{"conditional", "held"} {
		mustExec(t, w.DB, `UPDATE bot_dispatch_reservations SET state=?,max_requests=8,max_tools=7,max_ms=120,max_ext_dispatches=3,max_ext_ms=100 WHERE dispatch_id='d'`, state)
		if qInt(t, w.DB, `SELECT count(*) FROM routine_campaign_usage WHERE dispatch_id='d' AND attempts=1 AND requests=8 AND tools=7 AND active_ms=120 AND ext_dispatches=3 AND ext_wall_ms=100`) != 1 {
			t.Fatalf("%s did not reserve the limits", state)
		}
	}
	mustExec(t, w.DB, `UPDATE bot_dispatch_reservations SET state='released' WHERE dispatch_id='d'`)
	if qInt(t, w.DB, `SELECT count(*) FROM routine_campaign_usage WHERE dispatch_id='d'`) != 0 {
		t.Fatal("released reservation still counted")
	}
}

func TestV53ApprovalAndRetraction(t *testing.T) {
	w := open(t, t.TempDir(), embeddedUpTo(t, 53))
	defer closeWS(t, w)
	db := w.DB
	mustExec(t, db, delegationGoal+delegationDispatch+delegationEnvelope+historicalTickets+`
	 UPDATE bot_work_orders SET envelope_id='env',work_unit_id='unit',contract_rev=1;
	 UPDATE goals SET reason='waiting_publish';`)
	if qInt(t, db, `PRAGMA foreign_keys`) != 1 || qInt(t, db, `PRAGMA recursive_triggers`) != 0 {
		t.Fatal("incorrect sqlite trigger or foreign key mode")
	}
	if _, err := db.Exec(strings.Replace(delegationEnvelope, "'env'", "'other'", 1)); err == nil {
		t.Fatal("two active envelopes for the same goal")
	}
	const insert = `INSERT INTO bot_dispatch_merges(merge_id,operation_id,goal_id,episode_id,dispatch_id,binding_id,manual_approval_id,envelope_id,
	 target_ref,source_commit,source_tree,state,created_ms,publish_deadline_ms)
	 VALUES('m','v22','goal','ep','d','b',?, ?,?,'commit','tree','queued',2,15)`
	for _, approvals := range [][]any{{nil, nil, "ref"}, {"v22", "env", "ref"}, {nil, "env", "other"}} {
		if _, err := db.Exec(insert, approvals...); err == nil {
			t.Fatalf("accepted invalid approvals %v", approvals)
		}
	}
	// A manual publication of the same candidate remains valid; roll back the
	// independent branch so that the active-dispatch index cannot mask a failure.
	mustExec(t, db, `SAVEPOINT manual`)
	mustExec(t, db, insert, "v22", nil, "ref")
	mustExec(t, db, `ROLLBACK TO manual; RELEASE manual`)
	mustExec(t, db, insert, nil, "env", "ref")
	if _, err := db.Exec(`UPDATE bot_dispatch_merges SET envelope_id=NULL, manual_approval_id='v22'`); err == nil {
		t.Fatal("approval source mutable")
	}
	mustExec(t, db, `UPDATE bot_delegation_envelopes SET state='revoked',revision=revision+1`)
	if qInt(t, db, `SELECT count(*) FROM goals WHERE state='ready' AND reason='reduce_pending' AND due_ms IS NOT NULL`) != 1 ||
		qInt(t, db, `SELECT count(*) FROM bot_dispatch_merges WHERE state='cancelled' AND reason='envelope_revoked' AND settled_ms IS NOT NULL AND fence=1`) != 1 ||
		qInt(t, db, `SELECT count(*) FROM bot_execution_grants WHERE state='revoked'`) != 1 {
		t.Fatal("revocation stranded a publication wait or left authorization live")
	}
	mustExec(t, db, strings.Replace(delegationEnvelope, "'env'", "'other'", 1))
	mustExec(t, db, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)
	 VALUES('privacy','ctl',1,'owner','active','now','now')`)
	if qInt(t, db, `SELECT count(*) FROM bot_delegation_envelopes WHERE state='revoked' AND spec='{}' AND digest='signed-env'`) != 2 ||
		qInt(t, db, `SELECT count(*) FROM bot_work_orders WHERE spec NOT LIKE '%private%' AND digest='ord' AND envelope_id='env' AND work_unit_id='unit' AND contract_rev=1`) != 1 ||
		qInt(t, db, `SELECT count(*) FROM bot_dispatch_commands WHERE operation_id='v22' AND intent_digest='intent'`) != 1 ||
		qInt(t, db, `SELECT count(*) FROM dispatch_tickets WHERE executor_unconfirmed=1 AND effect_unconfirmed=1`) != 2 {
		t.Fatal("retraction leaked private approval inputs or erased replay/hold identity")
	}
}

func TestV53ReconciliationNotification(t *testing.T) {
	w := open(t, t.TempDir(), embeddedUpTo(t, 53))
	defer closeWS(t, w)
	db := w.DB
	mustExec(t, db, delegationGoal+delegationChannel+`
	 INSERT INTO notification_channels(channel_id,bot_id,authority_revision,revision,kind,state,endpoint,secret_env)
	 VALUES('in-flight','bot',1,1,'system','enabled','','');
	 UPDATE goals SET reconcile_event_revision=2,revision=2;
	 UPDATE notification_deliveries SET state='delivering' WHERE channel_id='in-flight';
	 UPDATE goals SET revision=3,reason='waiting_publish';
	 UPDATE goals SET revision=4,state='ready',due_ms=1,reason='reduce_pending';
	 UPDATE goals SET revision=5,state='paused',due_ms=NULL,reason='waiting_reconcile',reconcile_event_revision=2;`)
	if qInt(t, db, `SELECT count(*) FROM notification_events WHERE source_revision=2 AND event_type='goal.reconciliation_required'`) != 1 ||
		qInt(t, db, `SELECT count(*) FROM notification_deliveries WHERE state='queued' AND channel_id='send'`) != 1 {
		t.Fatal("ordinary goal transition superseded an open alarm")
	}
	mustExec(t, db, `UPDATE goals SET reconcile_event_revision=NULL,revision=6;
	 UPDATE goals SET reconcile_event_revision=7,revision=7;`)
	if qInt(t, db, `SELECT count(*) FROM notification_deliveries JOIN notification_events USING(event_id) WHERE
	 (source_revision=2 AND channel_id='send' AND state='suppressed' AND reason='reconciliation_closed' AND due_ms IS NULL)
	 OR (source_revision=2 AND channel_id='in-flight' AND state='delivering') OR (source_revision=7 AND state='queued')`) != 4 {
		t.Fatal("closing one generation rewrote a send or suppressed the next generation")
	}
	mustExec(t, db, `UPDATE goals SET state='cancelled',desired='cancelled',reason='owner',revision=8`)
	if qInt(t, db, `SELECT count(*) FROM notification_deliveries WHERE state='queued'`) != 0 || qInt(t, db, `SELECT count(*) FROM notification_deliveries WHERE state='delivering'`) != 1 {
		t.Fatal("cancellation leaked a pending alert or rewrote an in-flight delivery")
	}
}

func TestV53HoldGates(t *testing.T) {
	w := open(t, t.TempDir(), embeddedUpTo(t, 53))
	defer closeWS(t, w)
	db := w.DB
	mustExec(t, db, `PRAGMA recursive_triggers=OFF`)
	const reserve = `INSERT INTO dispatch_tickets(home,dispatch_id,order_id,digest,objective_digest,final_digest,grant_id,grant_revision,episode_id,
	 workspace_id,incarnation,harness,owner,fence,until_ms,deadline_ms,request_limit,tool_limit,session_id,checkout_id,state)
	 VALUES(?1,?2,'order','digest','objective','final','grant',1,'ep','w','inc',?3,'worker',1,2,3,0,0,?1||?2,'c'||?1||?2,'preparing')`
	const issue = `INSERT INTO dispatch_effects(home,dispatch_id,effect,stage,at_ms) VALUES('b','d',?,'issuing',1)`
	mustExec(t, db, reserve, "a", "d", "lcx")
	mustExec(t, db, `UPDATE dispatch_tickets SET state='cancelled' WHERE home='a';
	 INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)
	 VALUES('session','ad',1,'owner','active','now','now')`)
	if qInt(t, db, `SELECT count(*) FROM dispatch_tickets WHERE home='a' AND dispatch_id='d' AND session_id='ad' AND checkout_id='cad'
	 AND digest='digest' AND executor_unconfirmed=1 AND effect_unconfirmed=1`) != 1 {
		t.Fatal("cancel or Target source retraction lost replay identity or the executor before exit")
	}
	if _, err := db.Exec(`UPDATE dispatch_tickets SET effect_unconfirmed=0`); err == nil {
		t.Fatal("cleared physical hold while executor unconfirmed")
	}
	if _, err := db.Exec(reserve, "b", "d", "omp"); err == nil {
		t.Fatal("another Home admitted OMP in the cancel/exit gap")
	}
	mustExec(t, db, `UPDATE dispatch_tickets SET executor_unconfirmed=0 WHERE home='a'`)
	mustExec(t, db, reserve, "b", "d", "omp")
	// Reintroduce an unresolved executor between admission and issuing. Same
	// dispatch_id in another Home must not be mistaken for the current ticket.
	mustExec(t, db, `UPDATE dispatch_tickets SET executor_unconfirmed=1 WHERE home='a'`)
	for _, effect := range []string{"acp_launch", "acp_session", "acp_prompt"} {
		if _, err := db.Exec(issue, effect); err == nil {
			t.Fatalf("%s ignored another Home's unconfirmed executor", effect)
		}
	}
	mustExec(t, db, `UPDATE dispatch_tickets SET executor_unconfirmed=0 WHERE home='a';
	 UPDATE dispatch_tickets SET executor_unconfirmed=0,effect_unconfirmed=0 WHERE home='b';`)
	mustExec(t, db, issue, "acp_launch")
	if qInt(t, db, `SELECT effect_unconfirmed FROM dispatch_tickets WHERE home='b'`) != 1 {
		t.Fatal("issuing did not first quarantine OMP")
	}
	mustExec(t, db, `UPDATE dispatch_tickets SET state='cancelled' WHERE home='b'`)
	if _, err := db.Exec(reserve, "c", "new", "lcx"); err == nil {
		t.Fatal("unclean OMP admitted native work")
	}
	if _, err := db.Exec(issue, "acp_prompt"); err == nil {
		t.Fatal("cancelled OMP issued a prompt")
	}
	mustExec(t, db, `UPDATE dispatch_tickets SET effect_unconfirmed=0 WHERE home='b'`)
	mustExec(t, db, reserve, "c", "new", "lcx")
}

func TestV53SchemaGuards(t *testing.T) {
	ctx, dir, set := t.Context(), t.TempDir(), embeddedUpTo(t, 53)
	w := open(t, dir, set)
	conn, err := w.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]string{
		"single slot":          `DROP INDEX idx_dispatch_live; CREATE UNIQUE INDEX idx_dispatch_live ON bot_dispatches(goal_id) WHERE state NOT IN ('CANCELLED','blocked','failed','succeeded')`,
		"contract revision":    `ALTER TABLE bot_work_orders DROP COLUMN contract_rev; ALTER TABLE bot_work_orders ADD COLUMN contract_rev INTEGER NOT NULL DEFAULT 1`,
		"resolution evidence":  `ALTER TABLE dispatch_tickets DROP COLUMN effect_resolution; ALTER TABLE dispatch_tickets ADD COLUMN effect_resolution TEXT`,
		"single active":        `DROP INDEX idx_delegation_active_goal; CREATE UNIQUE INDEX idx_delegation_active_goal ON bot_delegation_envelopes(goal_id) WHERE state='draft'`,
		"key order":            `DROP INDEX idx_delegation_envelope_goal; CREATE INDEX idx_delegation_envelope_goal ON bot_delegation_envelopes(binding_id,goal_id,state)`,
		"unit predicate":       `DROP INDEX idx_work_order_unit; CREATE INDEX idx_work_order_unit ON bot_work_orders(goal_id,work_unit_id) WHERE work_unit_id IS NOT NULL`,
		"envelope key":         `DROP INDEX idx_work_order_envelope; CREATE INDEX idx_work_order_envelope ON bot_work_orders(goal_id) WHERE envelope_id IS NOT NULL`,
		"hold":                 `DROP INDEX idx_target_omp_hold; CREATE INDEX idx_target_omp_hold ON dispatch_tickets(workspace_id) WHERE harness='omp'`,
		"issue":                `DROP TRIGGER target_hold_issue; CREATE TRIGGER target_hold_issue BEFORE INSERT ON dispatch_effects BEGIN SELECT 1; END`,
		"source fence":         `DROP TRIGGER envelope_private_stop`,
		"balance":              `ALTER TABLE campaign_budgets DROP COLUMN unknown_ext_ms`,
		"notification":         `DROP TRIGGER notification_reconcile`,
		"authorization":        `DROP TRIGGER merge_envelope_binding`,
		"obsolete manual gate": `CREATE TRIGGER merge_manual_required BEFORE INSERT ON bot_dispatch_merges BEGIN SELECT RAISE(ABORT,'manual'); END`,
		"accounting":           `DROP VIEW routine_campaign_usage; CREATE VIEW routine_campaign_usage AS SELECT requests FROM routine_usage`,
		"old guard":            `DROP TRIGGER merge_approval_identity`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE;`+damage); err != nil {
				t.Fatal(err)
			}
			defer rollback(conn)
			if err := checkCognitionSchema(ctx, conn, 53, set); !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("accepted damaged schema: %v", err)
			}
		})
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
	mustExec(t, w.DB, `DROP INDEX idx_delegation_active_goal; CREATE INDEX idx_delegation_active_goal ON bot_delegation_envelopes(goal_id) WHERE state='active'`)
	closeWS(t, w)
	reopened, err := Open(ctx, dir, set)
	if reopened != nil {
		closeWS(t, reopened)
	}
	if !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("reopened missing uniqueness: %v", err)
	}
}
