package migrate

import (
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"strings"
	"testing"
)

func TestV51MinimalMigrationAndLegacyDigest(t *testing.T) {
	o := dispatch.Order{ID: "o", Spec: dispatch.Spec{GoalID: "g", BindingID: "b", Harness: "lcx", Objective: "task", Paths: []string{"src"}, Activation: "ready_only", Limits: dispatch.Limits{Requests: 3, WallMS: 100}}}
	if got := dispatch.OrderDigest(o); got != "sha256:1d8fd7084312c58d1e9b0a45af05bd723d2faf7f2ffb912502af62c1c9046aa3" {
		t.Fatalf("v1 changed: %s", got)
	}
	ctx, dir := t.Context(), t.TempDir()
	old := embeddedUpTo(t, 50)
	schema := func(ws *Workspace) string {
		t.Helper()
		var body string
		if err := ws.DB.QueryRow(`SELECT group_concat(type||':'||name||':'||coalesce(sql,''),char(10)) FROM (SELECT * FROM sqlite_master ORDER BY name,type)`).Scan(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	ws := open(t, dir, old)
	before := schema(ws)
	closeWS(t, ws)
	all, err := Embedded()
	if err != nil || all.Latest() < 51 {
		t.Fatalf("0051 missing: %v", err)
	}
	next := embeddedUpTo(t, 51)
	ws = open(t, dir, next)
	after := schema(ws)
	if !strings.Contains(after, "max_verify_ms") || !strings.Contains(after, "idx_dispatch_worker") || strings.Contains(after, "bot_dispatch_merges") {
		t.Fatal("not independent v51")
	}
	closeWS(t, ws)
	if from, to, err := Downgrade(ctx, dir, next, 50); err != nil || from != 51 || to != 50 {
		t.Fatal(from, to, err)
	}
	ws = open(t, dir, old)
	if schema(ws) != before {
		t.Fatal("schema or trigger not restored")
	}
	closeWS(t, ws)
	ws = open(t, dir, next)
	if _, err = ws.DB.Exec(`INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES('one','user','prepareOrder','digest','{}',21)`); err != nil {
		t.Fatal(err)
	}
	closeWS(t, ws)
	if _, _, err = Downgrade(ctx, dir, next, 50); err == nil {
		t.Fatal("DOWN discarded a v2 receipt")
	}
	ws = open(t, dir, next)
	defer closeWS(t, ws)
	var minor int
	if err = ws.DB.QueryRow(`SELECT contract_minor FROM bot_dispatch_commands WHERE operation_id='one'`).Scan(&minor); err != nil || minor != 21 || schema(ws) != after {
		t.Fatal("failed downgrade was not atomic", minor, err)
	}
}
