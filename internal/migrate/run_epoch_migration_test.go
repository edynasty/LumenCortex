package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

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
