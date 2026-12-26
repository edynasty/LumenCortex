//go:build unix && cgo

package runtime

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/mattn/go-sqlite3"
)

type recoveryProbe struct{ Mode, Root, Parent, Child, Run, Marker, ConfigDir string }

const recoveryProbeEnv = "LCX_TEST_RECOVERY_CRASH_PROBE"

type crashChild struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
}

func startRecoveryProbe(t *testing.T, q recoveryProbe) *crashChild {
	t.Helper()
	q.ConfigDir = os.Getenv("XDG_CONFIG_HOME") // TestMain initially installs the default fixture catalog.
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestNativeRecoveryProcessProbe$", "-test.count=1")
	cmd.Env = append(os.Environ(), recoveryProbeEnv+"="+string(raw))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &crashChild{cmd, in, make(chan string, 16)}
	go func() {
		defer close(p.lines)
		s := bufio.NewScanner(out)
		for s.Scan() {
			p.lines <- s.Text()
		}
	}()
	t.Cleanup(func() {
		in.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return p
}
func (p *crashChild) line(t *testing.T) string {
	t.Helper()
	select {
	case v, ok := <-p.lines:
		if !ok {
			t.Fatal("probe ended before boundary")
		}
		return v
	case <-time.After(12 * time.Second):
		t.Fatal("probe did not reach boundary")
	}
	return ""
}
func (p *crashChild) expect(t *testing.T, want string) {
	t.Helper()
	if v := p.line(t); v != want {
		t.Fatalf("probe: %q, want %q", v, want)
	}
}
func (p *crashChild) release(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(p.in, "x"); err != nil {
		t.Fatal(err)
	}
}
func probeHold(marker string) {
	fmt.Fprintln(os.Stdout, marker)
	var b [1]byte
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
		os.Exit(3)
	}
}

// The hook belongs to this exec'd helper alone. Pausing the first request INSERT
// leaves BeginRun committed but no envelope visible; pausing the recovery COMMIT
// holds all its writes (debit, epoch, messages, checkpoint) inside the real tx.
func recoverySQLiteBarrier(t *testing.T, mode string) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	drv := db.Driver().(*sqlite3.SQLiteDriver)
	db.Close()
	drv.ConnectHook = func(c *sqlite3.SQLiteConn) error {
		var stopCommit bool
		c.RegisterUpdateHook(func(op int, db, table string, row int64) {
			if op != sqlite3.SQLITE_INSERT {
				return
			}
			switch {
			case mode == "unsent" && table == "request_envelopes":
				probeHold("unsent")
			case mode == "transaction" && table == "child_recovery_commands":
				stopCommit = true
			case mode == "spawn_before" && table == "session_relations":
				probeHold("spawn_before")
			}
		})
		c.RegisterCommitHook(func() int {
			if stopCommit {
				probeHold("transaction")
			}
			return 0
		})
		return nil
	}
}

// No production hook, external provider, real credentials or inherited subprocess
// participates in the assertions. Each observed line marks a specific boundary.
func TestNativeRecoveryProcessProbe(t *testing.T) {
	raw := os.Getenv(recoveryProbeEnv)
	if raw == "" {
		return
	}
	var q recoveryProbe
	if err := json.Unmarshal([]byte(raw), &q); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", q.ConfigDir)
	ctx := context.Background()
	if q.Mode == "unsent" || q.Mode == "transaction" || q.Mode == "spawn_before" {
		recoverySQLiteBarrier(t, q.Mode)
	}
	e, s := openTaskEngine(t, q.Root)
	defer e.Close()
	defer s.Close()
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if q.Mode == "race" {
			probeHold("sent")
			return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
		}
		if q.Mode == "after_tool" && n == 1 {
			return toolCallResponse("read-once", "list_dir", `{"path":"."}`), nil
		}
		if q.Mode == "inflight" || q.Mode == "after_tool" || q.Mode == "job" {
			if err := os.WriteFile(q.Marker, []byte("entered"), 0600); err != nil {
				return protocol.ProviderResponse{}, err
			}
			probeHold("provider")
		}
		return protocol.ProviderResponse{}, errors.New("unexpected provider call")
	}}
	if q.Mode == "transaction" || q.Mode == "race" {
		bindRef(e, "b0", p)
		if q.Mode == "race" {
			probeHold("ready")
		}
		cmd := ChildRecoveryCommand{ParentID: q.Parent, ChildID: q.Child, RunID: q.Run, Epoch: 1, CommandID: q.Marker, Action: ChildResume}
		r, err := s.RecoverNativeChild(ctx, cmd)
		if errors.Is(err, ErrRunHeld) {
			fmt.Println("held")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		waitInactive(t, s, q.Child)
		fmt.Printf("winner:%d:%t\n", r.Epoch, r.FaultDebit)
		return
	}
	if q.Mode != "unsent" && q.Mode != "inflight" && q.Mode != "after_tool" && q.Mode != "job" {
		runEffectProbe(t, q, e, s)
		return
	}
	parent := newParentSession(t, e, p)
	ctrl := subagentController{supervisor: s, parentID: parent}
	opts := ctrl.childOptions("test/b0", "explore")
	edge := session.Relation{ParentSessionID: parent, Kind: RelationSubagent}
	var err error
	edge.Launch, err = e.snapshotChildLaunch(ctx, edge, "explore", opts, SessionRuntime{Kind: RuntimeLocal, Path: e.workspace})
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.createLinkedSession(ctx, SessionOptions{Goal: "check once", Metadata: map[string]any{session.MetadataKeySubagent: map[string]string{"parentSessionId": parent, "mode": "read-only"}}}, &edge)
	if err != nil {
		t.Fatal(err)
	}
	opts.Deadline = edge.Launch.Deadline
	fmt.Println(parent, child.ID)
	if _, err := s.Start(ctx, child.ID, opts); err != nil {
		t.Fatal(err)
	}
	if q.Mode == "job" {
		j, err := e.SubmitJob(ctx, JobRequest{SessionID: child.ID, Command: "exec sleep 15", TimeoutSeconds: 16})
		if err != nil {
			t.Fatal(err)
		}
		waitJobState(t, e, j.ID, "running", 5*time.Second)
		fmt.Println("job:" + j.ID)
	}
	waitInactive(t, s, child.ID)
}

func killedRecovery(t *testing.T, mode string) (*Engine, *RunSupervisor, ChildRecoveryCommand, string) {
	t.Helper()
	root := t.TempDir()
	marker := filepath.Join(t.TempDir(), "sent")
	p := startRecoveryProbe(t, recoveryProbe{Mode: mode, Root: root, Marker: marker})
	ids := strings.Fields(p.line(t))
	if len(ids) != 2 {
		t.Fatalf("owner identity: %q", ids)
	}
	job := ""
	if mode == "job" {
		for range 2 {
			v := p.line(t)
			if strings.HasPrefix(v, "job:") {
				job = strings.TrimPrefix(v, "job:")
			} else if v != "provider" {
				t.Fatal(v)
			}
		}
		if job == "" {
			t.Fatal("no live Job")
		}
	} else if mode != "unsent" {
		p.expect(t, "provider")
	} else {
		p.expect(t, "unsent")
	}
	killHolder(t, p.cmd)
	_, err := os.Stat(marker)
	if (err == nil) != (mode != "unsent") || err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("provider marker: %v", err)
	}
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close(); e.Close() })
	row, err := e.store.Get(context.Background(), ids[1])
	if err != nil || row.RunEpoch != 1 || row.CurrentRunID == "" {
		t.Fatalf("wrong crashed owner: %+v %v", row, err)
	}
	if mode != "job" && (row.Status != "interrupted" || sessionErrorFields(t, e, row.ID)["kind"] != session.KindStaleRunRecovered) {
		t.Fatalf("crash not reconciled: %s %s", row.Status, row.Error)
	}
	return e, s, ChildRecoveryCommand{ParentID: ids[0], ChildID: ids[1], CommandID: "crash-resume", RunID: row.CurrentRunID, Epoch: 1, Action: ChildResume}, job
}
func recoverySQLCount(t *testing.T, e *Engine, query string, args ...any) int {
	t.Helper()
	db := stateDB(t, e)
	defer db.Close()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func assertOneRecovery(t *testing.T, e *Engine, s *RunSupervisor, c ChildRecoveryCommand, unknown bool) {
	t.Helper()
	p := &recordingProvider{final: "continued"}
	bindRef(e, "b0", p)
	before := envelopeRows(t, e, c.ChildID)
	if unknown {
		if len(before) == 0 || before[len(before)-1].State != "unknown" || before[len(before)-1].Answered.Valid {
			t.Fatalf("abandoned request %+v", before)
		}
	} else if len(before) != 0 {
		t.Fatalf("fabricated first request %+v", before)
	}
	res, err := s.RecoverNativeChild(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, c.ChildID)
	after := envelopeRows(t, e, c.ChildID)
	if res.Epoch != 2 || res.RunID == c.RunID || !res.FaultDebit || len(p.requests) != 1 || len(after) != len(before)+1 || after[len(before)].RunID != res.RunID || after[len(before)].State != "answered" {
		t.Fatalf("resumed %+v calls=%d envelopes=%+v", res, len(p.requests), after)
	}
	if !slices.Equal(after[:len(before)], before) {
		t.Fatal("unknown admission rewritten")
	}
	if len(before) == 2 {
		if before[0].State != "answered" || before[1].State != "unknown" {
			t.Fatalf("lost predecessor sequence: %+v", before)
		}
		rows := 0
		for _, m := range p.requests[0].Messages {
			if m.Role == "tool" && m.ToolCallID == "read-once" {
				rows++
			}
		}
		if rows != 1 {
			t.Fatalf("recovery projected %d copies of committed tool result", rows)
		}
	} else if x, _ := readProvenance(t, e, c.ChildID); len(x) != 0 {
		t.Fatal("unexpected tool executions", x)
	}
	if n := recoverySQLCount(t, e, "SELECT count(*) FROM child_recovery_commands WHERE child_id=? AND fault_debit=1", c.ChildID); n != 1 {
		t.Fatalf("charged %d times", n)
	}
	if n := recoverySQLCount(t, e, "SELECT count(*) FROM child_run_spend WHERE session_id=? AND run_id=?", c.ChildID, c.RunID); n != 0 {
		t.Fatal("fabricated pre-crash spend")
	}
}
func TestNativeRecoveryKilledAroundFirstRequest(t *testing.T) {
	for _, mode := range []string{"inflight", "unsent", "after_tool"} {
		t.Run(mode, func(t *testing.T) {
			e, s, c, _ := killedRecovery(t, mode)
			assertOneRecovery(t, e, s, c, mode != "unsent")
		})
	}
}

func TestNativeRecoveryUsesOnlyProvenEffort(t *testing.T) {
	for _, tc := range []struct{ effort, mode string }{{"medium", "unsent"}, {"auto", "unsent"}, {"auto", "inflight"}} {
		t.Run(tc.effort+"_"+tc.mode, func(t *testing.T) {
			useGlobalConfig(t, fmt.Sprintf(`{"model":"test/b0","agents":{"explore":{"models":[{"model":"test/b0"}],"effort":%q}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0","reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}}}}}}`, tc.effort))
			e, s, c, _ := killedRecovery(t, tc.mode)
			ctx := context.Background()
			before := envelopeRows(t, e, c.ChildID)
			p := &recordingProvider{final: "done"}
			bindRef(e, "b0", p)
			original, err := e.store.LastMainRequest(ctx, c.ChildID)
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.RecoverNativeChild(ctx, c)
			if tc.effort == "auto" && tc.mode == "unsent" {
				if !errors.Is(err, ErrChildLaunchContract) || len(p.requests) != 0 || !slices.Equal(envelopeRows(t, e, c.ChildID), before) || recoverySQLCount(t, e, "SELECT count(*) FROM child_recovery_commands WHERE child_id=?", c.ChildID) != 0 {
					t.Fatalf("unresolved Auto resumed, charged or sent: %+v err=%v", r, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, c.ChildID)
			want := tc.effort
			if tc.mode == "inflight" {
				if original == nil || original.State != session.RequestUnknown || original.Effort == nil || !original.Effort.Effective.IsLevel() {
					t.Fatalf("missing resolved Auto admission: %+v", original)
				}
				want = string(original.Effort.Effective)
			}
			rows := envelopeRows(t, e, c.ChildID)
			if r.Epoch != 2 || len(p.requests) != 1 || p.requests[0].ReasoningEffort != want || len(rows) != len(before)+1 || rows[len(before)].Purpose != session.PurposeMain || !slices.Equal(rows[:len(before)], before) {
				t.Fatalf("reclassified or lost effort: want %s calls=%d receipts=%+v", want, len(p.requests), rows)
			}
		})
	}
}

func TestParentResumeAutoRequiresAuthorizedChildProfile(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		untrusted  bool
		host       *ChildExecutionOptions
	}{
		{name: "reserved", mode: "unsent"},
		{name: "admitted", mode: "inflight"},
		{name: "untrusted_reserved", mode: "unsent", untrusted: true},
		{name: "untrusted_admitted", mode: "inflight", untrusted: true},
		{name: "host_ceiling", mode: "unsent", host: &ChildExecutionOptions{EffortMax: "medium"}},
		{name: "host_lock", mode: "unsent", host: &ChildExecutionOptions{Effort: "medium"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, `{"model":"test/b0","agents":{"explore":{"effort":"high"}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{
				"b0":{"reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}},
				"b1":{"reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}}}}}}`)
			e, s, c, _ := killedRecovery(t, tc.mode)
			ctx := t.Context()
			prior, err := e.store.LastMainRequest(ctx, c.ChildID)
			if err != nil || (tc.mode == "unsent") != (prior == nil) || prior != nil && (prior.State != session.RequestUnknown || prior.Effort == nil || prior.Effort.Effective != "high") {
				t.Fatalf("pre-resume request: %+v, %v", prior, err)
			}
			if tc.untrusted {
				writeFile(t, filepath.Join(e.workspace, config.FileName), `{"agents":{"explore":{"effort":"high"}}}`)
			}
			child := &recordingProvider{final: "done"}
			bindRef(e, "b0", child)
			var result string
			parent := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				switch n {
				case 1:
					if req.ReasoningEffort != "low" {
						t.Errorf("parent Auto sent %q, want low", req.ReasoningEffort)
					}
					return toolCallResponse("resume", "resume_subagent", fmt.Sprintf(`{"child_session_id":%q,"epoch":1}`, c.ChildID)), nil
				case 2:
					for _, m := range req.Messages {
						if m.ToolCallID == "resume" {
							result = m.Content
						}
					}
					return toolCallResponse("wait", "wait_subagent", fmt.Sprintf(`{"child_session_id":%q,"timeout_seconds":5}`, c.ChildID)), nil
				}
				return finalResponse("done"), nil
			}}
			deny := tc.untrusted || tc.host != nil
			factory := e.providerFactory
			e.providerFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
				if deny && m.Ref == "test/b0" {
					t.Error("refused child reached provider construction")
				}
				return factory(m)
			}
			opts := AgentOptions{ModelRef: bindRef(e, "b1", parent), Effort: "auto", Interactive: true, MaxSteps: 3, ChildExecution: tc.host}
			if _, err := s.Start(ctx, c.ParentID, opts); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, c.ParentID, c.ChildID)
			if deny {
				if !strings.Contains(result, ErrChildLaunchContract.Error()) || len(child.requests) != 0 || recoverySQLCount(t, e, "SELECT count(*) FROM child_recovery_commands WHERE child_id=?", c.ChildID) != 0 {
					t.Fatalf("refusal: result=%q child requests=%d", result, len(child.requests))
				}
				return
			}
			var receipt session.ChildRecoveryResult
			if err := json.Unmarshal([]byte(result), &receipt); err != nil || receipt.Epoch != 2 || len(child.requests) != 1 || child.requests[0].ReasoningEffort != "high" {
				t.Fatalf("resume: result=%q child requests=%d", result, len(child.requests))
			}
			checkEffortReceipt(t, e, c.ChildID, "test/b0", session.ChildEffortProfile, "high", "high")
		})
	}
}

func TestNativeRecoveryTransactionOwnerKilled(t *testing.T) {
	e, s, c, _ := killedRecovery(t, "inflight")
	n := recoverySQLCount(t, e, "SELECT count(*) FROM session_messages WHERE session_id=?", c.ChildID)
	p := startRecoveryProbe(t, recoveryProbe{Mode: "transaction", Root: e.workspace, Parent: c.ParentID, Child: c.ChildID, Run: c.RunID, Marker: c.CommandID})
	p.expect(t, "transaction")
	killHolder(t, p.cmd)
	row, err := e.store.Get(context.Background(), c.ChildID)
	if err != nil || row.Status != "interrupted" || row.RunEpoch != 1 || row.CurrentRunID != c.RunID {
		t.Fatalf("partial start %+v %v", row, err)
	}
	if got := recoverySQLCount(t, e, "SELECT count(*) FROM session_messages WHERE session_id=?", c.ChildID); got != n {
		t.Fatalf("partial notices %d vs %d", got, n)
	}
	if recoverySQLCount(t, e, "SELECT count(*) FROM child_recovery_commands WHERE child_id=?", c.ChildID) != 0 || recoverySQLCount(t, e, "SELECT count(*) FROM session_checkpoints WHERE session_id=? AND reason='agent.start'", c.ChildID) != 1 {
		t.Fatal("partial debit/command/checkpoint")
	}
	assertOneRecovery(t, e, s, c, true)
}
func TestNativeRecoveryRefusesCrashedJobOwner(t *testing.T) {
	e, s, c, job := killedRecovery(t, "job")
	p := &recordingProvider{final: "unexpected"}
	bindRef(e, "b0", p)
	r, err := e.ReconcileNativeChild(context.Background(), c.ParentID, c.ChildID)
	if err != nil || r.Decision != ChildNeedsRepair {
		t.Fatalf("unsafe reconciliation %+v %v", r, err)
	}
	if _, err = s.RecoverNativeChild(context.Background(), c); !errors.Is(err, session.ErrInvalidTransition) || len(p.requests) != 0 {
		t.Fatalf("unsafe resume: %v calls=%d", err, len(p.requests))
	}
	j, err := e.store.GetJob(context.Background(), job)
	if err != nil || j.State != session.JobOutcomeUnknown || j.CancelRequested {
		t.Fatalf("dead owner cleanup %+v %v", j, err)
	}
}
func TestNativeRecoveryCompetingHostProcesses(t *testing.T) {
	e, _, c, _ := killedRecovery(t, "inflight")
	var ps [2]*crashChild
	for i := range ps {
		ps[i] = startRecoveryProbe(t, recoveryProbe{Mode: "race", Root: e.workspace, Parent: c.ParentID, Child: c.ChildID, Run: c.RunID, Marker: fmt.Sprintf("compete-%d", i)})
		ps[i].expect(t, "ready")
	}
	for _, p := range ps {
		p.release(t)
	}
	var win *crashChild
	held := 0
	for _, p := range ps {
		switch v := p.line(t); v {
		case "sent":
			win = p
		case "held":
			held++
		default:
			t.Fatal(v)
		}
	}
	if win == nil || held != 1 {
		t.Fatal("no unique winner/loser")
	}
	win.release(t)
	win.expect(t, "winner:2:true")
	for _, p := range ps {
		if err := p.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	rows := envelopeRows(t, e, c.ChildID)
	if len(rows) != 2 || rows[0].State != "unknown" || rows[1].State != "answered" || rows[1].RunID == c.RunID || recoverySQLCount(t, e, "SELECT count(*) FROM child_recovery_commands WHERE child_id=? AND fault_debit=1", c.ChildID) != 1 {
		t.Fatalf("more than one send or charge: %+v", rows)
	}
}
