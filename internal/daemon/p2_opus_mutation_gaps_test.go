//go:build darwin || linux

package daemon

// Mutation-gap regression (Opus O05, mutant m2): an ambiguous workspace reservation failure (not one
// of the provable no-row refusals) must leave the external pending_seq advanced so continuity fails
// closed; only provable refusals may roll it back (AbortReserve).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestP2OpusM2AmbiguousReserveErrorKeepsPendingSeqAdvanced(t *testing.T) {
	ctx := context.Background()
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	_, tok := e.register(t, "m2", nil)
	ns := e.handshake(t, tok)
	wsID := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
	if _, he := e.create(t, tok, wsID, ns, "c-1"); he != nil {
		t.Fatal(he)
	}
	eng := e.d.Workspaces().Engines()[wsID]
	wsDB, err := sql.Open("sqlite3", "file:"+filepath.Join(eng.StateInfo().Path, "lumencortex.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer wsDB.Close()
	if _, err := wsDB.Exec(`CREATE TRIGGER m2_ambiguous BEFORE INSERT ON host_command_receipts
		WHEN NEW.command_id = 'ambiguous' BEGIN SELECT RAISE(ABORT, 'injected ambiguous I/O failure'); END`); err != nil {
		t.Fatal(err)
	}
	gdb := p2oGlobalDB(t, e.daemonState)
	readSeq := func() (committed, pending int64) {
		t.Helper()
		if err := gdb.QueryRowContext(ctx, `SELECT committed_seq, pending_seq FROM workspace_receipt_continuity WHERE namespace = ? AND workspace_id = ?`, ns, wsID).Scan(&committed, &pending); err != nil {
			t.Fatal(err)
		}
		return
	}
	c0, p0 := readSeq()
	if c0 != p0 {
		t.Fatalf("precondition: committed=%d pending=%d", c0, p0)
	}
	_, he := e.create(t, tok, wsID, ns, "ambiguous")
	if he == nil || he.Code == hostapi.CodeCapacityExceeded {
		t.Fatalf("ambiguous failure reply = %v", he)
	}
	c1, p1 := readSeq()
	if p1 <= c1 {
		t.Fatalf("ambiguous reserve failure rolled pending_seq back (committed=%d pending=%d): continuity no longer fails closed", c1, p1)
	}
	// Observation for O06 (recorded, not asserted): what the next new command sees.
	_, next := e.create(t, tok, wsID, ns, "after-ambiguous")
	t.Logf("O06 observation: next command after ambiguous failure -> %v", next)
}
