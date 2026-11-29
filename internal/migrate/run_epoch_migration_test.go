package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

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
