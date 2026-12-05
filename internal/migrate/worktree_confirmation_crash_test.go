//go:build cgo

package migrate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/mattn/go-sqlite3"
)

const confirmationCrashEnv = "LCX_TEST_CONFIRMATION_MIGRATION_CUT"

// A completed sibling's result is independent of the running generation of the
// interrupted child, its immutable launch contract, and its one unspent Host grant.
// Both versions receive these same rows; no fixture relies on a 0030 default grant.
func seedConfirmationHistory(t *testing.T, db *sql.DB, workspace string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json,current_run_id,run_epoch,final) VALUES
	 ('p','t','t','idle','parent','{}','root-run',1,NULL),
	 ('c','t','t','interrupted','worker','{}','worker-run',2,NULL),
	 ('s','t','t','completed','independent sibling','{}','sibling-run',1,'already delivered');
	 INSERT INTO session_relations(child_session_id,parent_session_id,kind,created_at,metadata_json) VALUES
	 ('c','p','subagent','t','{}'),('s','p','subagent','t','{}');
	 INSERT INTO retry_allowances VALUES('p',1,1,1);
	 INSERT INTO retry_members VALUES('p','p',1);`)
	for _, child := range []string{"c", "s"} {
		role, route := sha256.Sum256([]byte("fixture role")), sha256.Sum256([]byte("fixture route"))
		contract := fmt.Sprintf(`{"version":1,"childId":%q,"parentId":"p","kind":"subagent","agent":"explore","model":"fixture/reader","roleDigest":"sha256:%x","routeDigest":"sha256:%x","policy":"read-only","tools":["read_file"],"deny":["bash"],"noDelegation":true,"noMcp":true,"autoCeiling":"low","workspace":{"kind":"local","path":%q}}`, child, role, route, workspace)
		mustExec(t, db, `UPDATE sessions SET contract_version=1,contract_digest=?,contract_json=? WHERE id=?`, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(contract))), contract, child)
	}
	mustExec(t, db, `INSERT INTO session_messages(session_id,seq,role,json) VALUES('p',1,'user',json_object('role','user','origin','task_result','content',?));`, protocol.TaskResultHeader+"\n"+`{"sessionId":"s","status":"completed","final":"already delivered"}`)
	mustExec(t, db, `INSERT INTO child_recovery_grants(command_id,child_id,parent_id,previous_run,previous_epoch,intent_digest)
	 VALUES('once','c','p','worker-run',2,'sha256:'||lower(hex(zeroblob(32))))`)
	mustExec(t, db, `INSERT INTO child_recovery_commands(command_id,child_id,parent_id,previous_run,previous_epoch,action,result_session,result_run,fault_debit)
	 VALUES('prior','c','p','earlier-run',1,'resume','c','worker-run',1)`)
}

// The helper reports the boundary only after observing it, and cannot finish the
// migration before its parent kills it. Both hooks already exist in the runner.
func holdConfirmationCut(t *testing.T, dir, cut string, next *Set) {
	t.Helper()
	hold := func() {
		fmt.Println(cut)
		var b [1]byte
		_, err := io.ReadFull(os.Stdin, b[:])
		t.Fatalf("migration cut released without a kill: %v", err)
	}
	hook := StepHook{Version: 30, Run: func(ctx context.Context, conn *sql.Conn) error {
		var staged, version int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('child_recovery_commands') WHERE name='confirm_worktree_digest'`).Scan(&staged); err != nil {
			return err
		}
		if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
			return err
		}
		if staged != 1 || version != 29 {
			return fmt.Errorf("unexpected boundary: confirmation columns=%d user_version=%d", staged, version)
		}
		if cut == "before_commit" {
			hold()
		}
		return nil
	}}
	if cut == "after_commit" {
		testHookAfterCommit = func(version int) {
			if version == 30 {
				hold()
			}
		}
	}
	ws, err := Open(context.Background(), dir, next, hook)
	if ws != nil {
		closeWS(t, ws)
	}
	t.Fatalf("helper missed %s: %v", cut, err)
}

func killConfirmationMigrator(t *testing.T, dir, cut string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorktreeConfirmationMigrationOwnerDeath$")
	cmd.Env = append(os.Environ(), helperDirEnv+"="+dir, confirmationCrashEnv+"="+cut)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != cut+"\n" {
		t.Fatalf("helper did not reach %s: %q (%v)", cut, line, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || ctx.Err() != nil {
		t.Fatalf("expected helper death at %s: %v (deadline %v)", cut, err, ctx.Err())
	}
}

func TestWorktreeConfirmationMigrationOwnerDeath(t *testing.T) {
	next := embeddedUpTo(t, 30)
	if cut := os.Getenv(confirmationCrashEnv); cut != "" {
		holdConfirmationCut(t, os.Getenv(helperDirEnv), cut, next)
		return
	}
	old := embeddedUpTo(t, 29)
	// Independent oracle: seed AFTER the upgrade, so a 0030 migration that
	// drops or rewrites an existing row cannot also damage the expected state.
	control := open(t, t.TempDir(), next)
	workspace := t.TempDir()
	seedConfirmationHistory(t, control.DB, workspace)
	complete := dumpAll(t, control.DB)
	closeWS(t, control)
	for _, cut := range []string{"before_commit", "after_commit"} {
		t.Run(cut, func(t *testing.T) {
			dir := t.TempDir()
			ws := open(t, dir, old)
			seedConfirmationHistory(t, ws.DB, workspace)
			prior := dumpAll(t, ws.DB)
			closeWS(t, ws)
			killConfirmationMigrator(t, dir, cut)
			version, want := 29, prior
			if cut == "after_commit" {
				version, want = 30, complete
			}
			path := filepath.Join(dir, dbFile)
			// Inspect the committed SQLite state BEFORE the runner can repair it.
			db := inspect(t, path)
			if v := qInt(t, db, `PRAGMA user_version`); v != version || dumpAll(t, db) != want {
				t.Fatalf("killed at %s: user_version=%d, want %d and its complete schema and rows", cut, v, version)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			ws = open(t, dir, next)
			if ws.From != version || ws.To != 30 || qInt(t, ws.DB, `PRAGMA user_version`) != 30 || dumpAll(t, ws.DB) != complete {
				t.Fatalf("reopened %d→%d, want %d→30 with original history", ws.From, ws.To, version)
			}
			if cut == "before_commit" {
				closeWS(t, ws)
				return
			}
			// Use the surviving, matching Host grant. Format 29 cannot represent
			// the confirmation recorded on its consuming command after the crash.
			mustExec(t, ws.DB, `INSERT INTO child_recovery_commands(command_id,child_id,parent_id,previous_run,previous_epoch,action,result_session,result_run,fault_debit,confirm_worktree_digest)
			 VALUES('once','c','p','worker-run',2,'resume','c','resumed-run',1,'sha256:'||lower(hex(zeroblob(32))))`)
			confirmed := dumpAll(t, ws.DB)
			closeWS(t, ws)
			from, to, err := Downgrade(context.Background(), dir, next, 29)
			var constraint sqlite3.Error
			if from != 30 || to != 30 || !errors.As(err, &constraint) || constraint.ExtendedCode != sqlite3.ErrConstraintCheck {
				t.Fatalf("expected 0030 guard refusal at 30→30: %d→%d, %v", from, to, err)
			}
			db = inspect(t, path)
			if qInt(t, db, `PRAGMA user_version`) != 30 || dumpAll(t, db) != confirmed {
				t.Fatal("refused downgrade changed version, schema, or stored history")
			}
		})
	}
}
