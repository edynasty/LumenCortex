package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestV55RosterRoundTrip(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	prev := embeddedUpTo(t, 54)
	next, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if next.Latest() != 55 {
		t.Fatalf("want 0055, have %d", next.Latest())
	}
	w := open(t, dir, prev)
	mustExec(t, w.DB, delegationGoal+delegationDispatch+`INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('img','t','t','idle','goal','{}');INSERT INTO artifacts VALUES('img','sha256:'||lower(hex(zeroblob(32))),'log',3,1,'t',X'FF0100');`)
	before := dumpAll(t, w.DB)
	closeWS(t, w)
	fault := errors.New("before 0055 commit")
	if _, at, err := upgradeLocked(ctx, filepath.Join(dir, dbFile), dir, next, StepHook{Version: 55, Run: func(context.Context, *sql.Conn) error { return fault }}); !errors.Is(err, fault) || at != 54 {
		t.Fatal("failure did not roll back", at, err)
	}
	w = open(t, dir, prev)
	if dumpAll(t, w.DB) != before {
		t.Fatal("artifact copy not atomic")
	}
	closeWS(t, w)
	w = open(t, dir, next)
	closeWS(t, w)
	if from, to, err := Downgrade(ctx, dir, next, 54); err != nil || from != 55 || to != 54 {
		t.Fatal(from, to, err)
	}
	w = open(t, dir, prev)
	if dumpAll(t, w.DB) != before {
		t.Fatal("0054 data changed")
	}
	closeWS(t, w)
	w = open(t, dir, next)
	mustExec(t, w.DB, `INSERT INTO artifacts VALUES('img','sha256:'||lower(hex(randomblob(32))),'vision_caption',2,0,'t',X'7B7D')`)
	closeWS(t, w)
	if _, to, err := Downgrade(ctx, dir, next, 54); err == nil || to != 55 {
		t.Fatal("erased caption")
	}
	w = open(t, dir, next)
	mustExec(t, w.DB, `DROP INDEX idx_dispatch_seat_live; CREATE UNIQUE INDEX idx_dispatch_seat_live ON bot_dispatches(goal_id,seat_id) WHERE seat_id IS NOT NULL`)
	closeWS(t, w)
	if x, err := Open(ctx, dir, next); !errors.Is(err, ErrSchemaMismatch) {
		if x != nil {
			closeWS(t, x)
		}
		t.Fatal("accepted per-goal exclusion", err)
	}
}

func TestV55SeatRace(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	next, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	w := open(t, dir, next)
	defer closeWS(t, w)
	db := w.DB
	db.SetMaxOpenConns(8)
	mustExec(t, db, delegationGoal+`INSERT INTO bot_roster_seats(seat_id,bot_id,authority_revision,binding_id,display_name,profile_id,created_ms,updated_ms) VALUES('seat','bot',1,'b','review','default',1,1)`)
	var writers []*sql.Conn
	for i := range 8 {
		replace := strings.NewReplacer("'goal'", fmt.Sprintf("'g%d'", i), "'ep'", fmt.Sprintf("'e%d'", i), "'ctl'", fmt.Sprintf("'ctl%d'", i), "'d'", fmt.Sprintf("'d%d'", i), "'o'", fmt.Sprintf("'o%d'", i), "'grant'", fmt.Sprintf("'grant%d'", i), "'succeeded'", "'queued'")
		mustExec(t, db, replace.Replace(delegationGoal[strings.Index(delegationGoal, "INSERT INTO goals"):]+delegationDispatch))
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		writers = append(writers, c)
		defer c.Close()
	}
	start := make(chan struct{})
	done := make(chan error, 8)
	for i, c := range writers {
		go func() {
			<-start
			_, err := c.ExecContext(ctx, `UPDATE bot_dispatches SET seat_id='seat' WHERE dispatch_id=?`, fmt.Sprintf("d%d", i))
			done <- err
		}()
	}
	close(start)
	wins := 0
	for range writers {
		err := <-done
		if err == nil {
			wins++
		} else if !strings.Contains(err.Error(), "UNIQUE constraint failed: bot_dispatches.seat_id") {
			t.Error(err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d owners", wins)
	}
	if _, err := writers[0].ExecContext(ctx, `UPDATE bot_roster_seats SET state='archived'`); err == nil || !strings.Contains(err.Error(), "active dispatches") {
		t.Fatal("archived active seat", err)
	}
}
