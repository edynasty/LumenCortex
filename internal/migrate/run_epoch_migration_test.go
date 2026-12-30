package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestBotChatMigrationProtectsPrivateSessions(t *testing.T) {
	ctx, dir, plan := t.Context(), t.TempDir(), embeddedUpTo(t, 48)
	w := open(t, dir, embeddedUpTo(t, 47))
	mustExec(t, w.DB, `INSERT INTO bot_authority(singleton,bot_id,client_id,generation,revision,revoked) VALUES(1,'home','owner','1',1,0);
	 INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','created','private','{}')`)
	closeWS(t, w)
	closeWS(t, open(t, dir, plan))
	if _, v, err := Downgrade(ctx, dir, plan, 47); err != nil || v != 47 {
		t.Fatalf("empty chat downgrade: %d %v", v, err)
	}
	w = open(t, dir, plan)
	mustExec(t, w.DB, `INSERT INTO bot_chats(bot_id,authority_revision,chat_id,session_id,title) VALUES('home',1,'main','s','private')`)
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, plan, 47); err == nil || v != 48 {
		t.Fatalf("lost private session: %d %v", v, err)
	}
	for _, trigger := range []string{"bot_chat_private", "bot_watch_source_fenced"} {
		if ws, err := Open(ctx, hotWALCopy(t, dir, `DROP TRIGGER `+trigger), plan); !errors.Is(err, ErrSchemaMismatch) {
			if ws != nil {
				closeWS(t, ws)
			}
			t.Fatalf("opened without %s: %v", trigger, err)
		}
	}
}

func TestDispatchMigrationGuardsReplayBarriers(t *testing.T) {
	ctx, plan := t.Context(), embeddedUpTo(t, 47)
	for _, damage := range []string{"DROP INDEX idx_dispatch_worker", "DROP TRIGGER dispatch_grant_stop", "DROP TRIGGER dispatch_session_deleted", "DROP VIEW routine_campaign_usage"} {
		dir := t.TempDir()
		closeWS(t, open(t, dir, plan))
		if w, err := Open(ctx, hotWALCopy(t, dir, damage), plan); !errors.Is(err, ErrSchemaMismatch) {
			if w != nil {
				closeWS(t, w)
			}
			t.Fatalf("opened with %s: %v", damage, err)
		}
	}
	dir := t.TempDir()
	w := open(t, dir, plan)
	mustExec(t, w.DB, "INSERT INTO dispatch_tickets(home,dispatch_id,order_id,digest,objective_digest,final_digest,grant_id,grant_revision,episode_id,workspace_id,incarnation,harness,owner,fence,until_ms,deadline_ms,request_limit,tool_limit,state) VALUES('home','d','o','digest','obj','final','grant',1,'ep','workspace','db','lcx','owner',1,2,3,1,0,'cancelled')")
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, plan, 46); err == nil || v != 47 {
		t.Fatalf("lost tombstone: %v %v", v, err)
	}
}

func TestDispatchHomeDowngradePreservesCommandWithoutOrder(t *testing.T) {
	ctx, dir, plan := t.Context(), t.TempDir(), embeddedUpTo(t, 46)
	w := open(t, dir, plan)
	mustExec(t, w.DB, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt)
 VALUES('op','owner','cancel','digest','{"cancelled":true}')`)
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, plan, 45); err == nil || v != 46 {
		t.Fatalf("discarded command replay barrier: version=%d err=%v", v, err)
	}
	w = open(t, dir, plan)
	var receipt string
	if err := w.DB.QueryRow(`SELECT receipt FROM bot_dispatch_commands WHERE operation_id='op'`).Scan(&receipt); err != nil || receipt != `{"cancelled":true}` {
		t.Fatalf("receipt after refused downgrade: %q, %v", receipt, err)
	}
	mustExec(t, w.DB, `DELETE FROM bot_dispatch_commands WHERE operation_id='op'`)
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, plan, 45); err != nil || v != 45 {
		t.Fatalf("empty Home downgrade: version=%d err=%v", v, err)
	}
}

func TestSentinelMigrationPreservesTurnsAndGuardsDecisions(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	prev, next := embeddedUpTo(t, 40), embeddedUpTo(t, 45)
	w := open(t, dir, prev)
	mustExec(t, w.DB, `INSERT INTO bot_authority(singleton,bot_id,client_id,generation,revision,revoked) VALUES(1,'home','issuer','1',1,0);
 INSERT INTO bot_turns(fence,turn_id,bot_id,operation_id,intent_digest,authority_revision,lease_until,session_id,run_id,epoch,state,created_at,settled_at)
 VALUES(42,'t','home','op','digest',1,'old','s','r',1,'completed','then','then')`)
	closeWS(t, w)
	w = open(t, dir, next)
	var fence int64
	if err := w.DB.QueryRow(`SELECT fence FROM bot_turns WHERE session_id='s' AND epoch=1 AND state='completed' AND operation_id='op'`).Scan(&fence); err != nil || fence != 42 {
		t.Fatal(err, fence)
	}
	closeWS(t, w)
	for _, damage := range []string{`DROP INDEX idx_sentinel_card_session`, `DROP TRIGGER sentinel_card_private`, `DROP INDEX idx_routine_goal`, `DROP TRIGGER routine_stop`, `DROP TRIGGER notification_fanout`, `DROP TRIGGER notification_private_delete`, `DROP INDEX idx_routine_usage_window`} {
		// hotWALCopy applies the mutation to its input before copying it.
		// Isolate each defect from both the next case and the downgrade.
		source := t.TempDir()
		closeWS(t, open(t, source, next))
		bad := hotWALCopy(t, source, damage)
		if ws, err := Open(ctx, bad, next); !errors.Is(err, ErrSchemaMismatch) {
			if ws != nil {
				closeWS(t, ws)
			}
			t.Fatalf("damaged %q opened: %v", damage, err)
		}
	}
	if _, v, err := Downgrade(ctx, dir, next, 40); err != nil || v != 40 {
		t.Fatal(v, err)
	}
	w = open(t, dir, next)
	mustExec(t, w.DB, `INSERT INTO bot_turn_limits(session_id,root_turn_id,max_requests,max_tools,deadline_ms) VALUES('s','t',2,0,1)`)
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, next, 40); err == nil || v < 41 {
		t.Fatalf("lost direct budget: %v %v", v, err)
	}
}

func TestGoalMigrationRejectsMissingFenceAndLossyDowngrade(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	prev, next := embeddedUpTo(t, 39), embeddedUpTo(t, 40)
	closeWS(t, open(t, dir, prev))
	w := open(t, dir, next)
	closeWS(t, w)
	damaged := t.TempDir()
	closeWS(t, open(t, damaged, next))
	bad := hotWALCopy(t, damaged, `DROP INDEX idx_goal_runner`)
	if opened, err := Open(ctx, bad, next); !errors.Is(err, ErrSchemaMismatch) {
		if opened != nil {
			closeWS(t, opened)
		}
		t.Fatalf("loss of runner fence accepted: %v", err)
	}
	if _, v, err := Downgrade(ctx, dir, next, 39); err != nil || v != 39 {
		t.Fatalf("empty downgrade %d: %v", v, err)
	}
	w = open(t, dir, next)
	mustExec(t, w.DB, `INSERT INTO session_goal_policy(session_id) VALUES('s')`)
	closeWS(t, w)
	if _, v, err := Downgrade(ctx, dir, next, 39); err == nil || v != 40 {
		t.Fatalf("policy discarded: %d: %v", v, err)
	}
}

func TestBotTurnMigrationGuardsHomeState(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 38), embeddedUpTo(t, 39)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','created','workspace','{}')`)
	closeWS(t, ws)
	path := filepath.Join(dir, dbFile)
	schema, before := normalizedSchema(t, path), dumpAll(t, inspect(t, path))
	closeWS(t, open(t, dir, next))
	if _, _, err := Downgrade(ctx, dir, next, 38); err != nil {
		t.Fatal(err)
	}
	if normalizedSchema(t, path) != schema || dumpAll(t, inspect(t, path)) != before {
		t.Fatal("empty Bot roundtrip changed the workspace")
	}
	ws = open(t, dir, next)
	mustExec(t, ws.DB, `INSERT INTO bot_authority(singleton,bot_id,client_id,generation,revision,revoked) VALUES(1,'home','owner','1',1,1)`)
	closeWS(t, ws)
	before = dumpAll(t, inspect(t, path))
	if _, now, err := Downgrade(ctx, dir, next, 38); err == nil || now != 39 || dumpAll(t, inspect(t, path)) != before {
		t.Fatalf("downgrade discarded revoked Home authority: version=%d err=%v", now, err)
	}
	for _, damage := range []string{`DROP INDEX idx_bot_runner`, `ALTER TABLE bot_workspace_bindings DROP COLUMN scope_generation`} {
		bad := hotWALCopy(t, dir, damage)
		if opened, err := Open(ctx, bad, next); !errors.Is(err, ErrSchemaMismatch) {
			if opened != nil {
				closeWS(t, opened)
			}
			t.Fatalf("accepted partial Home schema after %s: %v", damage, err)
		}
	}
}

func TestRunOutcomeMigrationPreservesSteerExposure(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 37), embeddedUpTo(t, 38)
	ws := open(t, dir, old)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s','t','t','created','old','{}');
		INSERT INTO steer_messages(session_id,run_id,command_id,body,created_at,applied_at,applied_seq)
		VALUES('s','r','pending','a','t','',-1),('s','r','covered','b','t','t',0),('s','r','lost','c','t','t',2);
		INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,answered_seq,reason,lineage_complete,fence_epoch,created_at,updated_at)
		VALUES('ok','s','main','answered',0,0,1,NULL,1,0,'t','t'),('bad','s','main','unknown',0,2,NULL,'capacity',1,0,'t','t'),
		('other','s','main','answered',3,3,4,NULL,1,0,'t','t')`)
	closeWS(t, ws)
	ws = open(t, dir, next)
	if got := qStrings(t, ws.DB, `SELECT command_id || ':' || coalesce(observed_seq,'-') FROM steer_messages ORDER BY seq`); !reflect.DeepEqual(got, []string{"pending:-", "covered:1", "lost:-"}) {
		t.Fatalf("observed: %v", got)
	}
	if _, err := ws.DB.Exec(`INSERT INTO session_run_outcomes VALUES('s','r',1,1,0,1,'partial_truncated','{}')`); err == nil {
		t.Fatal("unverified delivery was accepted")
	}
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 37); err == nil {
		t.Fatal("downgrade lost unread steer protection")
	}
	ws = open(t, dir, next)
	// Recovery pins the retired steer without widening the physical suffix.
	mustExec(t, ws.DB, `INSERT INTO request_envelopes(request_id,session_id,purpose,state,first_seq,last_seq,answered_seq,refs_json,lineage_complete,fence_epoch,created_at,updated_at)
		VALUES('recovered','s','main','answered',5,5,6,'["v:steer:3"]',1,0,'t','t');
		UPDATE steer_messages SET observed_seq=6 WHERE command_id='lost'`)
	closeWS(t, ws)
	if _, _, err := Downgrade(ctx, dir, next, 37); err != nil {
		t.Fatal(err)
	}
	ws = open(t, dir, next)
	if got := qStrings(t, ws.DB, `SELECT command_id || ':' || coalesce(observed_seq,'-') FROM steer_messages ORDER BY seq`); !reflect.DeepEqual(got, []string{"pending:-", "covered:1", "lost:6"}) {
		t.Fatalf("accepted answers after roundtrip: %v", got)
	}
	closeWS(t, ws)
	bad := hotWALCopy(t, dir, `DROP INDEX idx_steer_unobserved`)
	if opened, err := Open(ctx, bad, next); !errors.Is(err, ErrSchemaMismatch) {
		if opened != nil {
			closeWS(t, opened)
		}
		t.Fatalf("accepted partial version: %v", err)
	}
}

func TestRunEpochMigrationRoundTripAndFailure(t *testing.T) {
	dir := newFixture(t, fixtureGo)
	path := filepath.Join(dir, dbFile)
	closeWS(t, open(t, dir, embeddedUpTo(t, 17)))
	schema, before := normalizedSchema(t, path), dumpAll(t, inspect(t, path))
	body, err := embedded.ReadFile("sql/0018_run_epoch.sql")
	if err != nil {
		t.Fatal(err)
	}
	fsys := embeddedFSUpTo(t, 17)
	fsys["0018_run_epoch.sql"] = &fstest.MapFile{Data: append(body, []byte("\nINSERT INTO no_such_table VALUES(1);")...)}
	broken, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), dir, broken); err == nil {
		t.Fatal("partial run epoch migration accepted")
	}
	if normalizedSchema(t, path) != schema || dumpAll(t, inspect(t, path)) != before {
		t.Fatal("failed migration changed existing state")
	}
	closeWS(t, open(t, dir, embeddedUpTo(t, 18)))
	if _, _, err := Downgrade(context.Background(), dir, embeddedUpTo(t, 18), 17); err != nil {
		t.Fatal(err)
	}
	if normalizedSchema(t, path) != schema || dumpAll(t, inspect(t, path)) != before {
		t.Fatal("empty roundtrip lost existing state")
	}
	closeWS(t, open(t, dir, embeddedUpTo(t, 18)))
}

func TestRunEpochDowngradeRefusesPopulatedEpoch(t *testing.T) {
	for _, setup := range []string{
		`UPDATE sessions SET run_epoch = 1`,
		`UPDATE sessions SET current_run_id = 'run'`,
	} {
		t.Run(setup, func(t *testing.T) {
			dir := newFixture(t, fixtureGo)
			path := filepath.Join(dir, dbFile)
			closeWS(t, open(t, dir, embeddedUpTo(t, 18)))
			db := inspect(t, path)
			mustExec(t, db, setup)
			before := dumpAll(t, db)
			db.Close()
			if _, _, err := Downgrade(context.Background(), dir, embeddedUpTo(t, 18), 17); err == nil {
				t.Fatal("destructive downgrade accepted")
			}
			if dumpAll(t, inspect(t, path)) != before {
				t.Fatal("refused downgrade changed data")
			}
		})
	}
}

func TestRunEpochMissingColumnRefusedWithoutMutation(t *testing.T) {
	for _, column := range []string{"run_epoch", "current_run_id"} {
		t.Run(column, func(t *testing.T) {
			dir := newFixture(t, fixtureGo)
			set := embeddedUpTo(t, 18)
			closeWS(t, open(t, dir, set))
			dir = hotWALCopy(t, dir, "ALTER TABLE sessions DROP COLUMN "+column)
			before := fileHashes(t, dir, stateFiles...)
			ws, err := Open(context.Background(), dir, set)
			if ws != nil {
				closeWS(t, ws)
			}
			if !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("partial schema opened: %v", err)
			}
			if !reflect.DeepEqual(fileHashes(t, dir, stateFiles...), before) {
				t.Fatal("refused schema changed data")
			}
		})
	}
}
