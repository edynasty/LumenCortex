package migrate

import "testing"

func TestManualWatchFenceUpgradeAndDowngrade(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	old, next := embeddedUpTo(t, 49), embeddedUpTo(t, 50)
	readTrigger := func(set *Set) string {
		t.Helper()
		ws := open(t, dir, set)
		defer closeWS(t, ws)
		var body string
		if err := ws.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='trigger' AND name='bot_watch_source_fenced'`).Scan(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	before := readTrigger(old)
	readTrigger(next)
	if from, to, err := Downgrade(ctx, dir, next, 49); err != nil || from != 50 || to != 49 {
		t.Fatalf("downgrade %d -> %d: %v", from, to, err)
	}
	if readTrigger(old) != before {
		t.Fatal("downgrade did not restore the existing fence trigger")
	}
	readTrigger(next)
}
