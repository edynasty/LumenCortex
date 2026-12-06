package eca_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

type p3ScriptedProvider struct {
	model      string
	responses  []protocol.ProviderResponse
	idx        int
	onRequest  func(callIdx int, req protocol.ProviderRequest)
	onComplete func(callIdx int)
}

type p3LifecycleHook struct {
	id     string
	events []runtime.LifecycleEvent
	fn     func(ctx context.Context, req runtime.LifecycleRequest) (runtime.LifecycleResult, error)
}

func (h *p3LifecycleHook) ID() string                              { return h.id }
func (h *p3LifecycleHook) Version() int                            { return 1 }
func (h *p3LifecycleHook) Events() []runtime.LifecycleEvent        { return h.events }
func (h *p3LifecycleHook) Priority() int                           { return 10 }
func (h *p3LifecycleHook) Timeout() time.Duration                  { return 10 * time.Second }
func (h *p3LifecycleHook) FailurePolicy() runtime.HookFailurePolicy { return runtime.HookFailOpen }
func (h *p3LifecycleHook) MutableArgs() bool                       { return false }
func (h *p3LifecycleHook) Safety() bool                            { return false }
func (h *p3LifecycleHook) Handle(ctx context.Context, req runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
	return h.fn(ctx, req)
}

func (p *p3ScriptedProvider) Model() string {
	if p.model != "" {
		return p.model
	}
	return "offline-scripted"
}

func (p *p3ScriptedProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	cur := p.idx
	if p.onRequest != nil {
		p.onRequest(cur, req)
	}
	if err := ctx.Err(); err != nil {
		return protocol.ProviderResponse{}, err
	}
	if p.idx >= len(p.responses) {
		if p.onComplete != nil {
			p.onComplete(cur)
		}
		return protocol.ProviderResponse{
			Message: protocol.Message{Role: "assistant", Content: "scripted completion fallback"},
		}, nil
	}
	resp := p.responses[p.idx]
	p.idx++
	if p.onComplete != nil {
		p.onComplete(cur)
	}
	return resp, nil
}

// runRealCoreOfflineSession opens a REAL unmodified Core runtime.Engine in an isolated temp
// workspace + isolated XDG_CONFIG_HOME + offline scripted ProviderFactory, configures and approves
// project checks when checkCmd != "", runs engine.RunAgent end-to-end, and returns the resulting
// session ID and Core SQLite database path. ZERO network calls, ZERO Core production modifications.
func runRealCoreOfflineSession(
	t *testing.T,
	ws string,
	stateDir string,
	goal string,
	checkCmd string,
	enableVerification bool,
	responses []protocol.ProviderResponse,
) (sessionID string, dbPath string) {
	t.Helper()
	return runRealCoreOfflineSessionWithOutcome(t, ws, stateDir, goal, checkCmd, enableVerification, false, responses)
}

func runRealCoreOfflineSessionWithOutcome(
	t *testing.T,
	ws string,
	stateDir string,
	goal string,
	checkCmd string,
	enableVerification bool,
	expectGateFail bool,
	responses []protocol.ProviderResponse,
) (sessionID string, dbPath string) {
	t.Helper()
	var checks map[string]string
	if strings.TrimSpace(checkCmd) != "" {
		checks = map[string]string{"unit_tests": checkCmd}
	}
	return runRealCoreOfflineSessionAdvanced(t, ws, stateDir, goal, nil, checks, enableVerification, expectGateFail, responses)
}

func runRealCoreOfflineSessionAdvanced(
	t *testing.T,
	ws string,
	stateDir string,
	goal string,
	sessionMeta map[string]any,
	checkCmds map[string]string,
	enableVerification bool,
	expectGateFail bool,
	responses []protocol.ProviderResponse,
) (sessionID string, dbPath string) {
	t.Helper()
	ctx := context.Background()

	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		ws = resolved
	}
	if _, err := os.Stat(filepath.Join(ws, ".git")); os.IsNotExist(err) {
		initP3GitRepo(t, ws)
	}
	if len(checkCmds) > 0 {
		checksMap := make(map[string]any, len(checkCmds))
		for name, cmd := range checkCmds {
			if strings.TrimSpace(cmd) == "" {
				continue
			}
			checkDef := map[string]any{
				"kind":     "test",
				"command":  cmd,
				"required": true,
			}
			if enableVerification {
				checkDef = map[string]any{
					"kind":     "semantic",
					"command":  cmd,
					"required": false,
					"files":    []string{},
				}
			}
			checksMap[name] = checkDef
		}
		if len(checksMap) > 0 {
			cfgObj := map[string]any{"checks": checksMap}
			raw, _ := json.Marshal(cfgObj)
			if err := os.WriteFile(filepath.Join(ws, config.FileName), raw, 0o644); err != nil {
				t.Fatalf("write project config: %v", err)
			}
		}
	}

	xdg := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(xdg); err == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	globalCfg := map[string]any{
		"trustedWorkspaces": []string{ws},
		"model":             "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models": map[string]any{
					"scripted": map[string]any{"modelID": "scripted"},
				},
			},
		},
	}
	rawGlobal, _ := json.Marshal(globalCfg)
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), rawGlobal, 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)

	prov := &p3ScriptedProvider{model: "scripted", responses: responses}
	engine, err := runtime.Open(runtime.Options{
		Workspace: ws,
		RepoDir:   stateDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return prov, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.Open: %v", err)
	}
	defer engine.Close()

	if len(checkCmds) > 0 {
		st, err := engine.CheckApprovalState(ctx)
		if err != nil {
			t.Fatalf("CheckApprovalState: %v", err)
		}
		approved, err := engine.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  st.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-offline-harness",
		})
		if err != nil || !approved.Approved {
			t.Fatalf("ApproveChecks failed: err=%v state=%+v", err, approved)
		}
	}

	handle, err := engine.NewSession(ctx, runtime.SessionOptions{
		Goal:     goal,
		Metadata: sessionMeta,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	agentOpts := runtime.AgentOptions{
		Policy:   "full",
		ModelRef: "offline/scripted",
		MaxSteps: 10,
	}
	if enableVerification {
		agentOpts.Verification = &runtime.VerificationOptions{
			RequireSemantic: true,
			MaxRepairs:      2,
		}
	}
	res, err := engine.RunAgent(ctx, handle.ID, agentOpts)
	if expectGateFail {
		if err == nil || !strings.Contains(err.Error(), "completion gate") {
			t.Fatalf("RunAgent(%s): expected semantic completion gate failure, got err=%v res=%+v", handle.ID, err, res)
		}
	} else if err != nil {
		t.Fatalf("RunAgent(%s): err=%v res=%+v", handle.ID, err, res)
	}
	return handle.ID, filepath.Join(engine.StateInfo().Path, "lumencortex.db")
}

func initP3GitRepo(t *testing.T, dir string) {
	t.Helper()
	tmpHome := t.TempDir()
	env := exp002r.FixedGitEnv(tmpHome)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "."},
		{"commit", "-m", "initial fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func writeFixtureFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
}

// TestACIPhase3_01_RealCoreObservabilityAndHistoricalDBDiagnosis verifies ACI-P3-01:
// (A) Real unmodified Core runtime.Engine generates complete, causally bound authoritative
// evidence across all 8 storage artifacts (sessions, session_messages, journal.tool.end,
// request_envelopes, agent_steps, task_states, VerificationRecord, structured JSON object RawArgs);
// (B) Opt-in VerificationRecord behavior stays honest UNKNOWN when checks/Verification are omitted;
// (C) Non-object JSON RawArgs (e.g., `[]`) are NOT counted as structured tool arguments (Sol R1 P2-7);
// (D) Historical local .lumencortex/lumencortex.db silence is proven to be omp-import provenance.
func TestACIPhase3_01_RealCoreObservabilityAndHistoricalDBDiagnosis(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()

	writeFixtureFiles(t, ws, map[string]string{
		"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n" +
			"    total_fee = (gross_cents * bps) // 10000\n" +
			"    per_leg = total_fee // legs\n" +
			"    # BUG: remainder cents dropped\n" +
			"    return [per_leg for _ in range(legs)]\n",
		"reconcile.py": "from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"def check():\n" +
			"    got = sum(split_fee_cents(10000, 335, 3))\n" +
			"    if got != 335:\n" +
			"        raise ReconciliationDriftError(f'drift={335 - got}')\n",
		"test_reconcile.py": "from reconcile import check\ncheck()\nprint('RECONCILE_OK')\n",
	})

	script := []protocol.ProviderResponse{
		// Step 1: Run failing test via bash -> real journal.tool.end(ok=false) + domain error.
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "call_fail_1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)},
		}}},
		// Step 2: Disambiguating read-only probe via read_file -> real structured RawArgs JSON object.
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "call_probe_2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)},
		}}},
		// Step 3: Real workspace replace_in_file repair -> real EditActionDelta=1.
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "call_edit_3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder cents dropped\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)},
		}}},
		// Step 4: Re-run test via bash -> real journal.tool.end(ok=true).
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "call_pass_4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)},
		}}},
		// Step 5: Final answer -> triggers REAL Core verificationGate + unit_tests check -> VerificationRecord=passed!
		{Message: protocol.Message{Content: "Distributed remainder cents across fee legs in fees.py; unit_tests pass."}},
	}

	sid, dbPath := runRealCoreOfflineSession(t, ws, stateDir, "Fix fee cent conservation in fees.py", "python3 test_reconcile.py", true, script)

	recs, err := eca.LoadPublicSessionRecordsFromSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
	}
	var targetRec *eca.PublicSessionRecord
	for _, r := range recs {
		if r.Session != nil && r.Session.ID == sid {
			targetRec = r
			break
		}
	}
	if targetRec == nil {
		t.Fatalf("real Core session %s not found in %s", sid, dbPath)
	}
	steps, err := eca.ConvertPublicSessionToACISteps(targetRec, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
	}
	cov := eca.MeasurePublicSessionObservability(targetRec, steps)

	if cov.SessionFenced || cov.StepCount != 5 {
		t.Fatalf("expected 5 unfenced steps from real Core run, got fenced=%v steps=%d", cov.SessionFenced, cov.StepCount)
	}
	if cov.JournalToolEndCount < 4 {
		t.Fatalf("expected >=4 committed journal.tool.end rows, got %d", cov.JournalToolEndCount)
	}
	if !cov.HasAuthoritativeStepBindings || cov.BoundStepCount < 5 {
		t.Fatalf("expected authoritative request_envelopes x agent_steps bindings for all 5 steps, got has=%v count=%d",
			cov.HasAuthoritativeStepBindings, cov.BoundStepCount)
	}
	if cov.TaskStateSnapshotCount < 1 || cov.VerificationRecordCount < 1 || cov.CausalBoundVerificationSteps < 1 {
		t.Fatalf("expected committed VerificationRecord causally bound to step 5, got ts=%d vr=%d boundSteps=%d",
			cov.TaskStateSnapshotCount, cov.VerificationRecordCount, cov.CausalBoundVerificationSteps)
	}
	if cov.TotalToolCalls < 4 || cov.StructuredRawArgsCalls != cov.TotalToolCalls {
		t.Fatalf("expected 100%% structured RawArgs coverage, got %d/%d", cov.StructuredRawArgsCalls, cov.TotalToolCalls)
	}
	// Verify step-by-step causal truth: Step 1 fails (domain), Step 2 probes, Step 3 edits, Step 4 passes bash (VerifyRan stays UNKNOWN until Core VerificationRecord!), Step 5 binds VerificationRecord=passed!
	if steps[0].FailureState != eca.ObsTrue || steps[0].FailureKind != eca.ACIFailureDomain {
		t.Fatalf("step 1 should observe real domain failure from journal.tool.end: %+v", steps[0])
	}
	if steps[2].EditActionDelta != 1 {
		t.Fatalf("step 3 should observe real EditActionDelta=1: %+v", steps[2])
	}
	if steps[3].VerifyRanState != eca.ObsUnknown || steps[3].VerifyPassedState != eca.ObsUnknown {
		t.Fatalf("step 4 bash call without VerificationRecord must stay VerifyRan=UNKNOWN (no shell heuristic): %+v", steps[3])
	}
	if !steps[4].VerifyPassed || steps[4].VerifyPassedState != eca.ObsTrue || steps[4].EvidenceAudit.TaskStateVersion <= 0 {
		t.Fatalf("step 5 must causally bind Core VerificationRecord=passed via request_envelopes x agent_steps: %+v", steps[4])
	}

	// Sol R1 P2-7 & Sol R2 P2-7 regression: non-object JSON RawArgs (`[]`) and duplicate-key objects (`{"path":"a","path":"b"}`) must NOT count as structured args.
	arrayArgRec := &eca.PublicSessionRecord{
		Session: &corpus.Session{
			ID: "sess_non_object_args",
			Msgs: []protocol.Message{
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "arr1", Name: "read_file", Arguments: json.RawMessage(`[]`)},
					{ID: "dup1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.py","path":"b.py"}`)},
					{ID: "obj1", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py"}`)},
				}},
				{Role: "tool", ToolCallID: "arr1", Name: "read_file", Content: "err"},
				{Role: "tool", ToolCallID: "dup1", Name: "read_file", Content: "ok"},
				{Role: "tool", ToolCallID: "obj1", Name: "read_file", Content: "ok"},
			},
			Seqs: []int64{1, 2, 3, 4},
			Calls: map[string]corpus.CallOutcome{
				"arr1": {Known: true, OK: false},
				"dup1": {Known: true, OK: true},
				"obj1": {Known: true, OK: true},
			},
		},
	}
	covArray := eca.MeasurePublicSessionObservability(arrayArgRec, nil)
	if covArray.TotalToolCalls != 3 || covArray.StructuredRawArgsCalls != 1 {
		t.Fatalf("non-object or duplicate-key JSON RawArgs must not be counted as structured: got %d/%d",
			covArray.StructuredRawArgsCalls, covArray.TotalToolCalls)
	}

	rawCov, _ := json.Marshal(cov)
	t.Logf("ACI-P3-01 Real Core Verified Session Observability: %s", string(rawCov))

	// Part B: Real Core session WITHOUT configured Verification -> proves opt-in boundary stays honest UNKNOWN.
	wsNoVer := t.TempDir()
	stateNoVer := t.TempDir()
	writeFixtureFiles(t, wsNoVer, map[string]string{"notes.txt": "hello\n"})
	sidNoVer, dbNoVer := runRealCoreOfflineSession(t, wsNoVer, stateNoVer, "Inspect notes", "", false, []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"notes.txt"}`)}}}},
		{Message: protocol.Message{Content: "Inspected notes.txt"}},
	})
	recsNoVer, err := eca.LoadPublicSessionRecordsFromSQLite(dbNoVer, false)
	if err != nil {
		t.Fatalf("load no-ver db: %v", err)
	}
	var recNoVer *eca.PublicSessionRecord
	for _, r := range recsNoVer {
		if r.Session != nil && r.Session.ID == sidNoVer {
			recNoVer = r
			break
		}
	}
	stepsNoVer, err := eca.ConvertPublicSessionToACISteps(recNoVer, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("convert no-ver: %v", err)
	}
	covNoVer := eca.MeasurePublicSessionObservability(recNoVer, stepsNoVer)
	if covNoVer.JournalToolEndCount != 1 || !covNoVer.HasAuthoritativeStepBindings || covNoVer.VerificationRecordCount != 0 {
		t.Fatalf("expected opt-in no-verification run to have journal=1, bindings=true, vr=0; got %+v", covNoVer)
	}
	for _, st := range stepsNoVer {
		if st.VerifyPassed || st.VerifyPassedState != eca.ObsUnknown {
			t.Fatalf("opt-in no-verification run must keep VerifyPassedState=UNKNOWN, got %+v", st)
		}
	}

	// Part C: Diagnose real local workspace .lumencortex/lumencortex.db strictly read-only (immutable=1).
	// Search both direct repo-parent and worktree-parent layouts so it executes in worktrees too.
	for _, candPath := range []string{
		filepath.Join("..", "..", "..", "..", ".lumencortex", "lumencortex.db"),
		filepath.Join("..", "..", "..", "..", "..", ".lumencortex", "lumencortex.db"),
	} {
		if _, err := os.Stat(candPath); err != nil {
			continue
		}
		db, err := sql.Open("sqlite3", "file:"+candPath+"?mode=ro&immutable=1")
		if err != nil {
			t.Fatalf("open local db ro: %v", err)
		}
		var jCount, toolEndCount, stepCount, envCount int
		_ = db.QueryRow(`SELECT COUNT(*) FROM journal`).Scan(&jCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM journal WHERE event = 'tool.end'`).Scan(&toolEndCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM agent_steps`).Scan(&stepCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM request_envelopes`).Scan(&envCount)
		var importEvent string
		_ = db.QueryRow(`SELECT event FROM journal LIMIT 1`).Scan(&importEvent)
		db.Close()
		if importEvent != "session.imported" || toolEndCount != 0 || stepCount != 0 || envCount != 0 {
			t.Fatalf("unexpected local historical db structure at %s: event=%q journal=%d toolEnd=%d steps=%d envelopes=%d",
				candPath, importEvent, jCount, toolEndCount, stepCount, envCount)
		}
		t.Logf("ACI-P3-01 Historical Local DB Root Cause Confirmed (%s): event=%s journal=%d tool.end=%d agent_steps=%d request_envelopes=%d (omp-import provenance)",
			candPath, importEvent, jCount, toolEndCount, stepCount, envCount)
		break
	}
}

// TestACIPhase3_02_FullGroundedExperienceLearningLoop proves ALL required learning, revision,
// transfer, privacy, and Round-2 causal-integrity cases using REAL unmodified Core runtime.Engine
// sessions (ZERO hand-crafted schemas):
//  1. Correct experience formation (Failure -> Probe -> Repair -> Core VerificationRecord -> DiagnosticRepairSchema)
//  2. Verified repair WITHOUT disambiguating probe -> non-generalizable refusal
//  3. Unverified repair -> fail-closed refusal
//  3b. Post-pass unverified edit invalidation + invalid explicit precondition rejection + failed read precondition exclusion
//  4. Independent replication across a second distinct Core session (SchemaCandidate -> SchemaValidated, PassCount=2)
//  4b. Round-2 replication safety regressions: unrelated edit refused, missing verification stays UNKNOWN (0 promotion / 0 conflict),
//      derived ProvenanceSources refused as non-independent, SnapshotWorld fenced-source refused before mutation
//  5. Subsequent task transfer through full RunGroundedSessionPipeline (L3 -> Pre-L1 -> L1 -> L2 -> L4 -> NEVI -> ACI)
//  6. Cross-version staleness & poisoned suppression
//  7a. Probe cue mismatch (ProbeMatched=false) -> inapplicable_probe_mismatch (0 promotion, 0 conflict)
//  7b. Same symptom different root cause (false analogy, ProbeMatched=true, post-repair failure) -> L2 Epistemic Revision (StatusConflicted)
//      + second counterexample after SchemaNeedsRevision STILL records AvoidWhen & second Polarity=-1 L2 conflict item (Carbon R1 P2-3)
//  8. Real Core BeginPrivacyDeletion + PurgeStep withdrawal -> strict byte-identical non-interference
func TestACIPhase3_02_FullGroundedExperienceLearningLoop(t *testing.T) {
	ctx := context.Background()
	runSession := func(files map[string]string, goal, checkCmd string, enableVer bool, script []protocol.ProviderResponse) (*eca.PublicSessionRecord, string) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		writeFixtureFiles(t, ws, files)
		sid, dbPath := runRealCoreOfflineSession(t, ws, stateDir, goal, checkCmd, enableVer, script)
		recs, err := eca.LoadPublicSessionRecordsFromSQLite(dbPath, false)
		if err != nil {
			t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
		}
		for _, r := range recs {
			if r.Session != nil && r.Session.ID == sid {
				return r, dbPath
			}
		}
		t.Fatalf("session %s missing from %s", sid, dbPath)
		return nil, ""
	}

	buggyFiles := func() map[string]string {
		return map[string]string{
			"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n" +
				"    total_fee = (gross_cents * bps) // 10000\n" +
				"    per_leg = total_fee // legs\n" +
				"    # BUG: remainder_dropped_truncation\n" +
				"    return [per_leg for _ in range(legs)]\n",
			"test_reconcile.py": "from fees import split_fee_cents\n" +
				"class ReconciliationDriftError(Exception): pass\n" +
				"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
				"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
				"print('OK')\n",
		}
	}

	// Track authoritative SQLite DB per session for mandatory RoutedSQLiteSnapshotWorld authorization (Sol R2 P1-2).
	sessionDBs := make(map[string]string)
	runSessionTracked := func(files map[string]string, goal, checkCmd string, enableVer bool, script []protocol.ProviderResponse) (*eca.PublicSessionRecord, string) {
		r, db := runSession(files, goal, checkCmd, enableVer, script)
		sessionDBs[r.Session.ID] = db
		return r, db
	}
	runSessionExpectGateFailTracked := func(files map[string]string, goal, checkCmd string, script []protocol.ProviderResponse) (*eca.PublicSessionRecord, string) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		writeFixtureFiles(t, ws, files)
		sid, dbPath := runRealCoreOfflineSessionWithOutcome(t, ws, stateDir, goal, checkCmd, true, true, script)
		recs, err := eca.LoadPublicSessionRecordsFromSQLite(dbPath, false)
		if err != nil {
			t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
		}
		for _, r := range recs {
			if r.Session != nil && r.Session.ID == sid {
				sessionDBs[r.Session.ID] = dbPath
				return r, dbPath
			}
		}
		t.Fatalf("session %s missing from %s", sid, dbPath)
		return nil, ""
	}
	snapshotFor := func(art *eca.LearnedPrecedentArtifact) eca.SnapshotWorld {
		return &eca.RoutedSQLiteSnapshotWorld{
			DBBySession: sessionDBs,
			Obs:         art.ObservedRefs,
			Versions:    art.VersionBindings,
		}
	}

	// ---- Case 1: Correct experience formation from real Core SQLite session ----
	originRec, dbPath := runSessionTracked(
		buggyFiles(),
		"Fix ReconciliationDriftError in fees.py",
		"python3 test_reconcile.py",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			// Failed read on missing.py MUST NOT produce a file_exists=present precondition (Sol R1 P2-7).
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1b", Name: "read_file", Arguments: json.RawMessage(`{"path":"missing_nonexistent.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			// File created by write_file during repair MUST NOT be inferred as a pre-existing precondition (Sol R2 P2-7).
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3b", Name: "write_file", Arguments: json.RawMessage(`{"path":"created_during_repair.txt","content":"note\n"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Fixed fee remainder distribution."}},
		},
	)
	learnOpts := eca.DefaultGroundedLearningOptions("cand_fee_conservation", "v1", "claim:fee_conservation")
	learnOpts.LineageRoot = "lineage_origin_repo_A"
	learnOpts.MetadataTags = []string{"scope=fees", "ver=v1"}
	artifact, err := eca.LearnSchemaFromPublicSession(originRec, learnOpts)
	if err != nil {
		t.Fatalf("Case 1 LearnSchemaFromPublicSession failed: %v", err)
	}
	if artifact.Precedent.Schema == nil || artifact.Precedent.Schema.Probe.ProbeArgs == nil || artifact.Precedent.Schema.Probe.LegacyUnstructured {
		t.Fatalf("Case 1 expected structured ProbeArgs from real Core RawArgs: %+v", artifact.Precedent.Schema)
	}
	if artifact.Precedent.Schema.State != eca.SchemaCandidate || artifact.Precedent.VerificationPassCount != 1 || artifact.Precedent.CrossScopeRevalidated {
		t.Fatalf("Case 1 single pass must remain SchemaCandidate with PassCount=1 and CrossScopeRevalidated=false: life=%s passes=%d cross=%v",
			artifact.Precedent.Schema.State, artifact.Precedent.VerificationPassCount, artifact.Precedent.CrossScopeRevalidated)
	}
	for _, pre := range artifact.Precedent.Schema.Preconditions {
		if pre.Target == "missing_nonexistent.py" || pre.Target == "created_during_repair.txt" {
			t.Fatalf("Sol R1/R2 P2-7 regression: failed read or repair-created file must NEVER produce a file_exists=present precondition: %+v", pre)
		}
	}
	// Explicit invalid precondition (path traversal) must be rejected fail-closed (Sol R1 P2-7).
	badPreOpts := learnOpts
	badPreOpts.Preconditions = []knowledge.Assertion{{Kind: knowledge.AssertFileExists, Target: "../escape.py", Value: "present"}}
	if _, err := eca.LearnSchemaFromPublicSession(originRec, badPreOpts); !errors.Is(err, eca.ErrLearningInvalidSchema) {
		t.Fatalf("Sol R1 P2-7 regression: invalid explicit precondition must fail with ErrLearningInvalidSchema, got %v", err)
	}

	// ---- Case 2: Repair passes Core VerificationRecord BUT has NO disambiguating probe (non-generalizable) ----
	noProbeRec, _ := runSession(
		buggyFiles(),
		"Blind edit without read-only diagnostic probe",
		"python3 test_reconcile.py",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "np1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "np2", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "np3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Fixed blindly without probing."}},
		},
	)
	if _, err := eca.LearnSchemaFromPublicSession(noProbeRec, eca.DefaultGroundedLearningOptions("cand_noprobe", "v1", "claim:noprobe")); !errors.Is(err, eca.ErrLearningNonGeneralizableNoProbe) {
		t.Fatalf("Case 2 expected ErrLearningNonGeneralizableNoProbe for verified fix lacking probe, got %v", err)
	}

	// ---- Case 3: Unverified fix (no Core VerificationRecord) refused fail-closed ----
	unverRec, _ := runSession(
		buggyFiles(),
		"Fix without Core verification gate",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uv1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uv2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uv3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uv4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Unverified completion."}},
		},
	)
	if _, err := eca.LearnSchemaFromPublicSession(unverRec, eca.DefaultGroundedLearningOptions("cand_unver", "v1", "claim:unver")); !errors.Is(err, eca.ErrLearningUnverified) {
		t.Fatalf("Case 3 expected ErrLearningUnverified when VerificationRecord absent, got %v", err)
	}

	// ---- Case 3b (Sol R1 P1-1 / Carbon R1 P1-1): Post-pass unverified edit invalidates an earlier pass ----
	postEditRec := *originRec
	postEditSess := *originRec.Session
	maxOriginSeq := int64(0)
	for _, sq := range postEditSess.Seqs {
		if sq > maxOriginSeq {
			maxOriginSeq = sq
		}
	}
	postEditSess.Msgs = append(append([]protocol.Message(nil), originRec.Session.Msgs...),
		protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
			{ID: "post_edit_1", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"rem","new_text":"rem2"}`)},
		}},
		protocol.Message{Role: "tool", ToolCallID: "post_edit_1", Name: "replace_in_file", Content: "ok"},
	)
	postEditSess.Seqs = append(append([]int64(nil), originRec.Session.Seqs...), maxOriginSeq+1, maxOriginSeq+2)
	postEditCalls := make(map[string]corpus.CallOutcome, len(originRec.Session.Calls)+1)
	for k, v := range originRec.Session.Calls {
		postEditCalls[k] = v
	}
	postEditCalls["post_edit_1"] = corpus.CallOutcome{Known: true, OK: true}
	postEditSess.Calls = postEditCalls
	postEditRec.Session = &postEditSess
	if _, err := eca.LearnSchemaFromPublicSession(&postEditRec, eca.DefaultGroundedLearningOptions("cand_postedit", "v1", "claim:postedit")); !errors.Is(err, eca.ErrLearningUnverified) {
		t.Fatalf("Case 3b post-pass unverified mutation MUST invalidate earlier pass with ErrLearningUnverified, got %v", err)
	}

	// ---- Case 4: Independent Replication in a second distinct real Core session ----
	repRec, _ := runSessionTracked(
		buggyFiles(),
		"Independent repo B fee conservation fix",
		"python3 test_reconcile.py",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Replicated fee remainder fix."}},
		},
	)
	// Sol R2 P1-2 regression: omitting SnapshotWorld MUST fail closed with ErrReplicationProvenanceInvalid!
	if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, repRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_no_snapshot",
		RequireIndependent: true,
		SnapshotWorld:      nil,
	}); !errors.Is(err, eca.ErrReplicationProvenanceInvalid) {
		t.Fatalf("Sol R2 P1-2 regression: nil SnapshotWorld must fail with ErrReplicationProvenanceInvalid, got %v", err)
	}

	// Same-session replay MUST fail independence check!
	if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, originRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_origin_repo_A",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	}); !errors.Is(err, eca.ErrReplicationNotIndependent) {
		t.Fatalf("same-lineage replication must be rejected with ErrReplicationNotIndependent, got %v", err)
	}

	// Sol R1 P1-2 regression: derived session referencing originRec.Session.ID via ProvenanceSources MUST be rejected as non-independent!
	derivedRepRec := *repRec
	derivedSess := *repRec.Session
	derivedSess.ProvenanceSources = []string{originRec.Session.ID}
	derivedRepRec.Session = &derivedSess
	if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, &derivedRepRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_disguised_derived",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	}); !errors.Is(err, eca.ErrReplicationNotIndependent) {
		t.Fatalf("Sol R1 P1-2 regression: ProvenanceSources overlap MUST be rejected with ErrReplicationNotIndependent, got %v", err)
	}

	// Sol R1 P1-2 regression: unrelated session (reads fees.py & edits WITHOUT matching ReconciliationDriftError failure) MUST NOT promote or create L2 conflict!
	unrelatedFiles := buggyFiles()
	unrelatedFiles["notes.py"] = "VALUE = 1\n"
	unrelatedRec, _ := runSessionTracked(
		unrelatedFiles,
		"Unrelated edit with no matching failure",
		"python3 -c \"import notes; assert notes.VALUE == 2\"",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "u1", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "u2", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"notes.py","old_text":"VALUE = 1","new_text":"VALUE = 2"}`)}}}},
			{Message: protocol.Message{Content: "Updated notes.py."}},
		},
	)
	unrelOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, unrelatedRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_unrelated_repo_U",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("unrelated replication check returned unexpected err: %v", err)
	}
	if unrelOut.FailureMatched || unrelOut.VerdictStatus != "unrelated_no_matching_failure" || unrelOut.LifecycleAfter != eca.SchemaCandidate || unrelOut.L2ConflictItemAdded {
		t.Fatalf("Sol R1 P1-2 regression: unrelated session must NOT promote or emit L2 conflict: %+v", unrelOut)
	}

	// Sol R2 P1-1 regression A: matching failure + read fees.py + edit ONLY notes.py + pass semantic check for notes.py
	// MUST NOT credit a replication while fees.py remains unedited and original obligation unverified!
	wrongTargetFiles := buggyFiles()
	wrongTargetFiles["notes.py"] = "VALUE = 1\n"
	wrongTargetRec, _ := runSessionTracked(
		wrongTargetFiles,
		"Matching failure and probe but edits only unrelated notes.py",
		"python3 -c \"import notes; assert notes.VALUE == 2\"",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "wt1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "wt2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "wt3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"notes.py","old_text":"VALUE = 1","new_text":"VALUE = 2"}`)}}}},
			{Message: protocol.Message{Content: "Edited notes.py only."}},
		},
	)
	wtOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, wrongTargetRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_wrong_target_W",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("wrong-target replication check returned err: %v", err)
	}
	if wtOut.RepairAttempted || wtOut.VerdictStatus != "unknown" || wtOut.VerifiedSuccess || wtOut.LifecycleAfter != eca.SchemaCandidate || wtOut.L2ConflictItemAdded {
		t.Fatalf("Sol R2 P1-1 regression A: editing unrelated notes.py must stay RepairAttempted=false, VerdictStatus=unknown: %+v", wtOut)
	}

	// Sol R2 P1-1 regression B: matching failure + read fees.py + edit fees.py + unrelated post-edit domain error (no VerificationRecord)
	// MUST stay UNKNOWN and MUST NOT create a spurious L2 conflict!
	unrelErrFiles := buggyFiles()
	unrelErrFiles["other_broken.py"] = "raise ValueError('unrelated_other_module_error')\n"
	unrelErrRec, _ := runSessionTracked(
		unrelErrFiles,
		"Matching edit followed by unrelated ValueError in another script",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ue1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ue2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ue3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ue4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 other_broken.py"}`)}}}},
			{Message: protocol.Message{Content: "Unrelated script failed."}},
		},
	)
	ueOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, unrelErrRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_unrel_post_err",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("unrelated post-edit error replication returned err: %v", err)
	}
	if ueOut.VerdictStatus != "unknown" || ueOut.L2ConflictItemAdded || ueOut.CounterexampleRecorded || ueOut.LifecycleAfter != eca.SchemaCandidate {
		t.Fatalf("Sol R2 P1-1 regression B: unrelated post-edit ValueError must stay UNKNOWN without spurious L2 conflict: %+v", ueOut)
	}

	// Sol R3 P1-1 regression: running that unrelated other_broken.py check through the real Core
	// SEMANTIC COMPLETION GATE (producing committed VerificationRecord(status="failed")) MUST ALSO
	// stay UNKNOWN and NEVER create a counterexample or L2 conflict against the fees.py repair!
	unrelSemRec, _ := runSessionExpectGateFailTracked(
		unrelErrFiles,
		"Matching edit followed by unrelated failed semantic completion gate on other_broken.py",
		"python3 other_broken.py",
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "us1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "us2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "us3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{Content: "Attempted finish triggering unrelated semantic check."}},
			{Message: protocol.Message{Content: "Unrelated semantic check failed."}},
			{Message: protocol.Message{Content: "Still failing unrelated semantic check."}},
		},
	)
	hasFailedSemanticRecord := false
	for _, ts := range unrelSemRec.TaskStates {
		if ts.State.Verification != nil && strings.EqualFold(ts.State.Verification.Status, "failed") {
			hasFailedSemanticRecord = true
			break
		}
	}
	if !hasFailedSemanticRecord {
		t.Fatalf("Sol R3 P1-1 setup invariant failed: expected committed VerificationRecord(status=failed) in unrelSemRec.TaskStates, got %d task states", len(unrelSemRec.TaskStates))
	}
	usOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, unrelSemRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_unrel_semantic_gate_fail",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("Sol R3 P1-1 regression: unrelated semantic-gate failure returned err: %v", err)
	}
	if usOut.VerdictStatus != "unknown" || usOut.L2ConflictItemAdded || usOut.CounterexampleRecorded || usOut.LifecycleAfter != eca.SchemaCandidate {
		t.Fatalf("Sol R3 P1-1 regression: unrelated failed VerificationRecord must stay UNKNOWN without spurious L2 conflict: %+v", usOut)
	}

	// Sol R4 P1-1 regression: stale historical VerificationRecord.Attempts[0] (where an earlier
	// bad edit failed BOTH test_reconcile.py and other_broken.py) MUST NOT bind a LATER final
	// gate failure where edit #2 FIXED fees.py and ONLY unrelated other_broken.py failed!
	{
		wsStale := t.TempDir()
		stateStale := t.TempDir()
		writeFixtureFiles(t, wsStale, unrelErrFiles)
		staleChecks := map[string]string{
			"reconcile_check": "python3 test_reconcile.py",
			"other_check":     "python3 other_broken.py",
		}
		staleSID, staleDB := runRealCoreOfflineSessionAdvanced(
			t, wsStale, stateStale,
			"Edit 1 fails reconcile+other; Edit 2 fixes fees.py so final gate fails ONLY on other_broken.py",
			nil, staleChecks, true, true,
			[]protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sa1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sa2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				// First edit leaves fees.py broken -> attempt #0 records ReconciliationDriftError + other_broken.
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sa3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    # BUG: remainder_dropped_truncation","new_text":"    # still broken attempt 1"}`)}}}},
				{Message: protocol.Message{Content: "First completion attempt (fails reconcile_check and other_check)."}},
				// Second edit genuinely fixes fees.py -> subsequent gate attempts pass reconcile_check and fail ONLY other_check!
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sa4", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # still broken attempt 1\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Second completion attempt (reconcile_check passes, only other_check fails)."}},
				{Message: protocol.Message{Content: "Final attempt (still only other_check fails)."}},
			},
		)
		staleRecs, err := eca.LoadPublicSessionRecordsFromSQLite(staleDB, false)
		if err != nil {
			t.Fatalf("load stale-attempt sqlite: %v", err)
		}
		var staleRec *eca.PublicSessionRecord
		for _, r := range staleRecs {
			if r.Session != nil && r.Session.ID == staleSID {
				staleRec = r
				break
			}
		}
		if staleRec == nil {
			t.Fatalf("Sol R4 P1-1 setup: missing session %s", staleSID)
		}
		sessionDBs[staleSID] = staleDB
		// Prove historical attempt[0] actually recorded reconcile_check while the final attempt did NOT.
		foundMultiAttempt := false
		for _, ts := range staleRec.TaskStates {
			if ts.State.Verification != nil && len(ts.State.Verification.Attempts) >= 2 {
				foundMultiAttempt = true
				break
			}
		}
		if !foundMultiAttempt {
			t.Fatalf("Sol R4 P1-1 setup invariant failed: expected >=2 verification attempts in TaskStates")
		}
		saOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, staleRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_stale_attempt_other_fail",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(artifact),
		})
		if err != nil {
			t.Fatalf("Sol R4 P1-1 regression returned err: %v", err)
		}
		if saOut.VerdictStatus != "unknown" || saOut.L2ConflictItemAdded || saOut.CounterexampleRecorded || saOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R4 P1-1 regression: stale historical attempt[0] must NOT bind a later unrelated gate failure into an L2 conflict: %+v", saOut)
		}
	}

	// Sol R5 P1-3 + Sol R6 P1-2 + Sol R7 P1-2 regression: after the final edit to fees.py, a
	// transient failed run of test_reconcile.py followed by a PASSING rerun of test_reconcile.py
	// (with NO intervening edit) and a final semantic gate failure ONLY on unrelated other_broken.py
	// — EVEN WHEN other_broken.py emits the SAME ReconciliationDriftError exception class AND prints
	// a diagnostic mentioning "python3 test_reconcile.py" — MUST stay UNKNOWN (no counterexample and
	// no L2 conflict; passing exact-command rerun supersedes earlier fail)!
	{
		flakeFiles := buggyFiles()
		flakeFiles["other_broken.py"] = "class ReconciliationDriftError(Exception): pass\n" +
			"raise ReconciliationDriftError('unrelated_other_module_drift; please rerun python3 test_reconcile.py')\n"
		flakeFiles[".transient_fail_once"] = "1\n"
		flakeFiles["test_reconcile.py"] = "import os\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
			"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
			"if os.path.exists('.transient_fail_once'):\n" +
			"    os.remove('.transient_fail_once')\n" +
			"    raise ReconciliationDriftError('transient_post_edit_recheck_flake')\n" +
			"print('OK')\n"
		flakeRec, _ := runSessionExpectGateFailTracked(
			flakeFiles,
			"Post-edit test_reconcile.py fails once then passes on rerun before unrelated other_broken.py gate failure",
			"python3 other_broken.py",
			[]protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "fl1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "fl2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "fl3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				// First post-edit recheck fails transiently (removes .transient_fail_once).
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "fl4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				// Second post-edit recheck (NO intervening edit!) PASSES.
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "fl5", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Reconcile passed on rerun; finishing triggers unrelated other_broken.py gate."}},
				{Message: protocol.Message{Content: "Unrelated semantic check failed."}},
				{Message: protocol.Message{Content: "Still only unrelated other_broken.py failing."}},
			},
		)
		flOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, flakeRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_passing_rerun_supersedes_fail",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(artifact),
		})
		if err != nil {
			t.Fatalf("Sol R5 P1-3 regression returned err: %v", err)
		}
		if !flOut.FailureMatched || !flOut.ProbeMatched || !flOut.RepairAttempted ||
			flOut.VerdictStatus != "unknown" || flOut.L2ConflictItemAdded || flOut.CounterexampleRecorded || flOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R5 P1-3 regression: passing rerun of test_reconcile.py must supersede earlier failed recheck and stay UNKNOWN without L2 conflict: %+v", flOut)
		}
	}

	// Sol R8 P1-3 regression: after the final edit to fees.py, a passing bash rerun of
	// `python3 test_reconcile.py` followed (with NO intervening edit) by a LATER structured Core
	// completion-gate failure executing THAT SAME command (`$ python3 test_reconcile.py` on line 1
	// of Core's eval_results log artifact) MUST supersede the earlier passing tool rerun and record
	// a counterexample + L2 conflict!
	{
		gateLaterFailFiles := buggyFiles()
		gateLaterFailFiles[".pass_once_then_fail_gate"] = "1\n"
		gateLaterFailFiles["test_reconcile.py"] = "import os\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
			"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
			"if os.path.exists('.pass_once_then_fail_gate'):\n" +
			"    os.remove('.pass_once_then_fail_gate')\n" +
			"    print('OK')\n" +
			"else:\n" +
			"    raise ReconciliationDriftError('gate_later_failure_same_command')\n"
		gateLaterFailRec, _ := runSessionExpectGateFailTracked(
			gateLaterFailFiles,
			"Post-edit bash test_reconcile.py passes once, then later completion gate executes test_reconcile.py and fails",
			"python3 test_reconcile.py",
			[]protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gl1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gl2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gl3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				// First post-edit bash rerun passes (removes .pass_once_then_fail_gate).
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gl4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				// No intervening edit; final completion gate runs `python3 test_reconcile.py` and FAILS.
				{Message: protocol.Message{Content: "Reconcile passed once; triggering completion gate."}},
				{Message: protocol.Message{Content: "Completion gate failed on test_reconcile.py."}},
				{Message: protocol.Message{Content: "Still failing completion gate."}},
			},
		)
		// Clone artifact so Case 4 keeps its pristine SchemaCandidate state.
		clonedSchema := *artifact.Precedent.Schema
		clonedArt := *artifact
		clonedArt.Precedent.Schema = &clonedSchema
		clonedArt.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		glOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArt, gateLaterFailRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_gate_later_fail_same_cmd",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(&clonedArt),
		})
		if err != nil {
			t.Fatalf("Sol R8 P1-3 regression returned err: %v", err)
		}
		if !glOut.FailureMatched || !glOut.ProbeMatched || !glOut.RepairAttempted ||
			glOut.VerdictStatus != "failed" || !glOut.CounterexampleRecorded || !glOut.L2ConflictItemAdded ||
			glOut.LifecycleAfter != eca.SchemaNeedsRevision {
			t.Fatalf("Sol R8 P1-3 regression: later completion gate failure of the exact learned command must supersede earlier passing tool rerun and record counterexample + L2 conflict: %+v", glOut)
		}
	}

	// Sol R9 P1-4 regression: after a passing post-edit bash rerun of `python3 test_reconcile.py`,
	// if Core's approved semantic completion gate later re-executes `python3 test_reconcile.py` and
	// TIMES OUT (`eval_results.status = 'error'`, `episode_status = 'closed'`, `provenance = 'runtime'`),
	// ACI MUST keep `error` distinct from `failed` and NEVER record a false repair counterexample
	// or L2 conflict (`VerdictStatus == "unknown"`).
	{
		wsTO := t.TempDir()
		if resolved, evalErr := filepath.EvalSymlinks(wsTO); evalErr == nil {
			wsTO = resolved
		}
		stateTO := t.TempDir()
		toFiles := buggyFiles()
		toFiles[".pass_once_then_timeout_gate"] = "1\n"
		toFiles["test_reconcile.py"] = "import os, time\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
			"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
			"if os.path.exists('.pass_once_then_timeout_gate'):\n" +
			"    os.remove('.pass_once_then_timeout_gate')\n" +
			"    print('OK')\n" +
			"else:\n" +
			"    print('ReconciliationDriftError: slow timeout check', flush=True)\n" +
			"    time.sleep(3)\n" +
			"    print('LATE_OK')\n"
		writeFixtureFiles(t, wsTO, toFiles)
		initP3GitRepo(t, wsTO)
		// Configure a 1-second timeout on Core's semantic completion check so the gate times out
		// deterministically and persists status='error' with episode_status='closed' & provenance='runtime'.
		toCfgJSON, _ := json.Marshal(map[string]any{
			"checks": map[string]any{
				"unit_tests": map[string]any{
					"kind":           "semantic",
					"command":        "python3 test_reconcile.py",
					"required":       false,
					"files":          []string{},
					"timeoutSeconds": 1,
				},
			},
		})
		if err := os.WriteFile(filepath.Join(wsTO, config.FileName), toCfgJSON, 0o644); err != nil {
			t.Fatalf("Sol R9 P1-4 write project config: %v", err)
		}
		xdgTO := t.TempDir()
		if resolved, evalErr := filepath.EvalSymlinks(xdgTO); evalErr == nil {
			xdgTO = resolved
		}
		lcTODir := filepath.Join(xdgTO, "lumencortex")
		if err := os.MkdirAll(lcTODir, 0o755); err != nil {
			t.Fatalf("Sol R9 P1-4 mkdir xdg: %v", err)
		}
		globalTOJSON, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsTO},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(lcTODir, config.FileName), globalTOJSON, 0o644); err != nil {
			t.Fatalf("Sol R9 P1-4 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", xdgTO)
		toProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "to1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "to2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "to3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "to4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Reconcile passed; triggering 1s timeout completion gate."}},
				{Message: protocol.Message{Content: "Gate timed out."}},
				{Message: protocol.Message{Content: "Still timing out."}},
			},
		}
		toEng, err := runtime.Open(runtime.Options{
			Workspace: wsTO,
			RepoDir:   stateTO,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return toProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R9 P1-4 runtime.Open: %v", err)
		}
		toHandle, err := toEng.NewSession(ctx, runtime.SessionOptions{Goal: "Gate timeout must not become counterexample"})
		if err != nil {
			toEng.Close()
			t.Fatalf("Sol R9 P1-4 NewSession: %v", err)
		}
		stTO, err := toEng.CheckApprovalState(ctx)
		if err != nil {
			toEng.Close()
			t.Fatalf("Sol R9 P1-4 CheckApprovalState: %v", err)
		}
		if _, err := toEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  stTO.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-timeout-test",
		}); err != nil {
			toEng.Close()
			t.Fatalf("Sol R9 P1-4 ApproveChecks: %v", err)
		}
		_, _ = toEng.RunAgent(ctx, toHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic:    true,
				RequireIndependent: true,
				MaxRepairs:         1,
			},
		})
		toDB := filepath.Join(toEng.StateInfo().Path, "lumencortex.db")
		if err := toEng.Close(); err != nil {
			t.Fatalf("Sol R9 P1-4 toEng.Close: %v", err)
		}
		// Prove setup non-vacuity: Core actually persisted a closed runtime eval_results row with status='error'.
		rawTODB, err := sql.Open("sqlite3", toDB)
		if err != nil {
			t.Fatalf("Sol R9 P1-4 open toDB: %v", err)
		}
		var errEvalRows int
		if qErr := rawTODB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND status = 'error' AND episode_status = 'closed' AND provenance = 'runtime'`, toHandle.ID).Scan(&errEvalRows); qErr != nil || errEvalRows == 0 {
			rawTODB.Close()
			t.Fatalf("Sol R9 P1-4 setup invariant failed: expected >=1 closed runtime status='error' eval_results row, got count=%d err=%v", errEvalRows, qErr)
		}
		rawTODB.Close()

		toRecs, err := eca.LoadPublicSessionRecordsFromSQLite(toDB, false)
		if err != nil {
			t.Fatalf("Sol R9 P1-4 load sqlite: %v", err)
		}
		var toRec *eca.PublicSessionRecord
		for _, r := range toRecs {
			if r.Session != nil && r.Session.ID == toHandle.ID {
				toRec = r
				break
			}
		}
		if toRec == nil {
			t.Fatalf("Sol R9 P1-4 missing session %s", toHandle.ID)
		}
		sessionDBs[toHandle.ID] = toDB
		clonedSchemaTO := *artifact.Precedent.Schema
		clonedArtTO := *artifact
		clonedArtTO.Precedent.Schema = &clonedSchemaTO
		clonedArtTO.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		toOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtTO, toRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_gate_timeout_error_not_counterexample",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(&clonedArtTO),
		})
		if err != nil {
			t.Fatalf("Sol R9 P1-4 regression returned err: %v", err)
		}
		if !toOut.FailureMatched || !toOut.ProbeMatched || !toOut.RepairAttempted ||
			toOut.VerdictStatus != "unknown" || toOut.CounterexampleRecorded || toOut.L2ConflictItemAdded ||
			toOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R9 P1-4 regression: completion gate timeout (status='error') must stay UNKNOWN without counterexample or L2 conflict: %+v", toOut)
		}
		// Sol R10 P1-5 regression: even when OriginFailureCommand is empty (no exact command),
		// Core sets aggregate VerificationRecord.Status="failed" for a blocking check timeout
		// (eval_results.status='error') whose diagnostic tail contains ReconciliationDriftError.
		// Underlying eval_results status MUST still prevent a false counterexample / L2 conflict!
		clonedSchemaNoCmdTO := *artifact.Precedent.Schema
		clonedArtNoCmdTO := *artifact
		clonedArtNoCmdTO.Precedent.Schema = &clonedSchemaNoCmdTO
		clonedArtNoCmdTO.OriginFailureCommand = ""
		clonedArtNoCmdTO.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		noCmdTOOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtNoCmdTO, toRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_gate_timeout_no_cmd_not_counterexample",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(&clonedArtNoCmdTO),
		})
		if err != nil {
			t.Fatalf("Sol R10 P1-5 regression returned err: %v", err)
		}
		if !noCmdTOOut.FailureMatched || !noCmdTOOut.ProbeMatched || !noCmdTOOut.RepairAttempted ||
			noCmdTOOut.VerdictStatus != "unknown" || noCmdTOOut.CounterexampleRecorded || noCmdTOOut.L2ConflictItemAdded ||
			noCmdTOOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R10 P1-5 regression: no-command fallback must NOT turn a gate timeout (eval_results.status='error') into a counterexample/L2 conflict: %+v", noCmdTOOut)
		}

		// Sol R11 P1-5 regression: TRUE commandless fixture where NEITHER OriginFailureCommand NOR
		// repFailCmd has a command (step 1 fails via read_file on ReconciliationDriftError_missing.py,
		// so extractStrictJSONCommand returns ""), AND SQLite contains BOTH a real timed-out top-level
		// completion gate check (work_unit_id IS NULL, check_id='slow_reconcile', status='error') AND
		// an unrelated failing work-unit check (work_unit_id='wu-unrelated', status='failed') whose
		// log artifact contains ReconciliationDriftError. The commandless fallback MUST evaluate ONLY
		// the current gate's top-level check IDs and stay UNKNOWN without a false counterexample!
		wsCmdless := t.TempDir()
		if resolved, evalErr := filepath.EvalSymlinks(wsCmdless); evalErr == nil {
			wsCmdless = resolved
		}
		writeFixtureFiles(t, wsCmdless, toFiles)
		if err := os.WriteFile(filepath.Join(wsCmdless, config.FileName), toCfgJSON, 0o644); err != nil {
			t.Fatalf("Sol R11 P1-5 write project config: %v", err)
		}
		initP3GitRepo(t, wsCmdless)
		xdgCL := t.TempDir()
		if resolved, evalErr := filepath.EvalSymlinks(xdgCL); evalErr == nil {
			xdgCL = resolved
		}
		lcCLDir := filepath.Join(xdgCL, "lumencortex")
		if err := os.MkdirAll(lcCLDir, 0o755); err != nil {
			t.Fatalf("Sol R11 P1-5 mkdir xdg: %v", err)
		}
		globalCLJSON, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsCmdless},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(lcCLDir, config.FileName), globalCLJSON, 0o644); err != nil {
			t.Fatalf("Sol R11 P1-5 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", xdgCL)
		stateCmdless := t.TempDir()
		cmdlessEng, err := runtime.Open(runtime.Options{
			Workspace: wsCmdless,
			RepoDir:   stateCmdless,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cl1", Name: "read_file", Arguments: json.RawMessage(`{"path":"ReconciliationDriftError_missing.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cl2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cl3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
						{Message: protocol.Message{Content: "Applied fix without shell commands; handing to completion gate."}},
						{Message: protocol.Message{Content: "Gate timed out; stopping."}},
					},
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R11 P1-5 runtime.Open: %v", err)
		}
		if stCL, stErr := cmdlessEng.CheckApprovalState(ctx); stErr == nil && len(stCL.Checks) > 0 {
			if _, appErr := cmdlessEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
				SetDigest:  stCL.SetDigest,
				ApprovedBy: runtime.ApprovedByUser,
				Actor:      "test-sol-r11-p1-5",
			}); appErr != nil {
				_ = cmdlessEng.Close()
				t.Fatalf("Sol R11 P1-5 ApproveChecks: %v", appErr)
			}
		}
		clHandle, err := cmdlessEng.NewSession(ctx, runtime.SessionOptions{Goal: "Commandless repair with work-unit failure and timed-out top-level gate"})
		if err != nil {
			_ = cmdlessEng.Close()
			t.Fatalf("Sol R11 P1-5 NewSession: %v", err)
		}
		_, _ = cmdlessEng.RunAgent(ctx, clHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic:    true,
				RequireIndependent: true,
				MaxRepairs:         1,
			},
		})
		clDB := filepath.Join(cmdlessEng.StateInfo().Path, "lumencortex.db")
		if err := cmdlessEng.Close(); err != nil {
			t.Fatalf("Sol R11 P1-5 cmdlessEng.Close: %v", err)
		}
		// Insert a closed runtime WORK-UNIT failing eval_results row whose log artifact carries
		// ReconciliationDriftError at the exact timestamp of the real top-level gate check, plus
		// verify the top-level gate row itself has status='error' and work_unit_id IS NULL.
		rawCLDB, err := sql.Open("sqlite3", clDB)
		if err != nil {
			t.Fatalf("Sol R11 P1-5 open clDB: %v", err)
		}
		var gateAt string
		var maxSeq int64
		if qErr := rawCLDB.QueryRow(`SELECT at, seq FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND status = 'error' AND episode_status = 'closed' AND provenance = 'runtime' ORDER BY seq DESC LIMIT 1`, clHandle.ID).Scan(&gateAt, &maxSeq); qErr != nil {
			rawCLDB.Close()
			t.Fatalf("Sol R11 P1-5 setup invariant failed: missing top-level status='error' eval_results row: %v", qErr)
		}
		wuLog := []byte("$ python3 other_wu_check.py\nReconciliationDriftError: unrelated work_unit failure\n")
		wuSum := sha256.Sum256(wuLog)
		wuHash := "sha256:" + hex.EncodeToString(wuSum[:])
		if _, iErr := rawCLDB.Exec(`INSERT INTO artifacts(session_id, hash, kind, size, truncated, created_at, data) VALUES (?, ?, 'log', ?, 0, ?, ?)`,
			clHandle.ID, wuHash, len(wuLog), gateAt, wuLog); iErr != nil {
			rawCLDB.Close()
			t.Fatalf("Sol R11 P1-5 insert work-unit log artifact: %v", iErr)
		}
		wuArtsJSON, _ := json.Marshal([]string{wuHash})
		if _, iErr := rawCLDB.Exec(`INSERT INTO eval_results(session_id, seq, work_unit_id, check_id, kind, status, provenance, fingerprint, artifacts_json, at, episode_status) VALUES (?, ?, 'wu-unrelated', 'wu_check', 'test', 'failed', 'runtime', 'fp-wu', ?, ?, 'closed')`,
			clHandle.ID, maxSeq+10, string(wuArtsJSON), gateAt); iErr != nil {
			rawCLDB.Close()
			t.Fatalf("Sol R11 P1-5 insert work-unit eval_results row: %v", iErr)
		}
		rawCLDB.Close()

		clRecs, err := eca.LoadPublicSessionRecordsFromSQLite(clDB, false)
		if err != nil {
			t.Fatalf("Sol R11 P1-5 load sqlite: %v", err)
		}
		var clRec *eca.PublicSessionRecord
		for _, r := range clRecs {
			if r.Session != nil && r.Session.ID == clHandle.ID {
				clRec = r
				break
			}
		}
		if clRec == nil {
			t.Fatalf("Sol R11 P1-5 missing session %s", clHandle.ID)
		}
		sessionDBs[clHandle.ID] = clDB
		clonedSchemaCL := *artifact.Precedent.Schema
		clonedArtCL := *artifact
		clonedArtCL.Precedent.Schema = &clonedSchemaCL
		clonedArtCL.OriginFailureCommand = ""
		clonedArtCL.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		clOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtCL, clRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_true_commandless_work_unit_isolation",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(&clonedArtCL),
		})
		if err != nil {
			t.Fatalf("Sol R11 P1-5 regression returned err: %v", err)
		}
		if !clOut.FailureMatched || !clOut.ProbeMatched || !clOut.RepairAttempted ||
			clOut.VerdictStatus != "unknown" || clOut.CounterexampleRecorded || clOut.L2ConflictItemAdded ||
			clOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R11 P1-5 regression: true commandless fallback MUST ignore unrelated work-unit check failure and keep gate timeout UNKNOWN: %+v", clOut)
		}

		// Sol R12 P1-4 regression: if an earlier closed top-level failing row for check_id='slow_reconcile'
		// (carrying ReconciliationDriftError) is superseded by a newer row for the SAME check_id with
		// episode_status='scope_changed' (non-closed), the current gate attempt MUST NOT fall back to the
		// earlier closed failure row and MUST stay UNKNOWN with 0 false counterexamples / L2 conflicts!
		rawSCDB, err := sql.Open("sqlite3", clDB)
		if err != nil {
			t.Fatalf("Sol R12 P1-4 open clDB: %v", err)
		}
		oldFailLog := []byte("$ python3 slow_reconcile.py\nReconciliationDriftError: stale earlier closed gate failure\n")
		oldFailSum := sha256.Sum256(oldFailLog)
		oldFailHash := "sha256:" + hex.EncodeToString(oldFailSum[:])
		if _, iErr := rawSCDB.Exec(`INSERT INTO artifacts(session_id, hash, kind, size, truncated, created_at, data) VALUES (?, ?, 'log', ?, 0, ?, ?)`,
			clHandle.ID, oldFailHash, len(oldFailLog), gateAt, oldFailLog); iErr != nil {
			rawSCDB.Close()
			t.Fatalf("Sol R12 P1-4 insert earlier closed fail log artifact: %v", iErr)
		}
		oldFailArtsJSON, _ := json.Marshal([]string{oldFailHash})
		if _, iErr := rawSCDB.Exec(`INSERT INTO eval_results(session_id, seq, work_unit_id, check_id, kind, status, provenance, fingerprint, artifacts_json, at, episode_id, episode_status) VALUES (?, ?, NULL, 'slow_reconcile', 'test', 'failed', 'runtime', 'fp-old-closed', ?, ?, 'ep-old-closed', 'closed')`,
			clHandle.ID, maxSeq+20, string(oldFailArtsJSON), gateAt); iErr != nil {
			rawSCDB.Close()
			t.Fatalf("Sol R12 P1-4 insert earlier closed fail eval_results row: %v", iErr)
		}
		if _, iErr := rawSCDB.Exec(`INSERT INTO eval_results(session_id, seq, work_unit_id, check_id, kind, status, provenance, fingerprint, artifacts_json, at, episode_id, episode_status) VALUES (?, ?, NULL, 'slow_reconcile', 'test', 'failed', 'runtime', 'fp-cur-sc', '[]', ?, 'ep-cur-scope-changed', 'scope_changed')`,
			clHandle.ID, maxSeq+30, gateAt); iErr != nil {
			rawSCDB.Close()
			t.Fatalf("Sol R12 P1-4 insert newer scope_changed eval_results row: %v", iErr)
		}
		rawSCDB.Close()

		scRecs, err := eca.LoadPublicSessionRecordsFromSQLite(clDB, false)
		if err != nil {
			t.Fatalf("Sol R12 P1-4 reload clDB: %v", err)
		}
		var scRec *eca.PublicSessionRecord
		for _, r := range scRecs {
			if r.Session != nil && r.Session.ID == clHandle.ID {
				scRec = r
				break
			}
		}
		if scRec == nil {
			t.Fatalf("Sol R12 P1-4 missing session %s", clHandle.ID)
		}
		clonedSchemaSC := *artifact.Precedent.Schema
		clonedArtSC := *artifact
		clonedArtSC.Precedent.Schema = &clonedSchemaSC
		clonedArtSC.OriginFailureCommand = ""
		clonedArtSC.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		scOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtSC, scRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_scope_changed_supersedes_earlier_closed_fail",
			RequireIndependent: true,
			SnapshotWorld:      snapshotFor(&clonedArtSC),
		})
		if err != nil {
			t.Fatalf("Sol R12 P1-4 regression returned err: %v", err)
		}
		if !scOut.FailureMatched || !scOut.ProbeMatched || !scOut.RepairAttempted ||
			scOut.VerdictStatus != "unknown" || scOut.CounterexampleRecorded || scOut.L2ConflictItemAdded ||
			scOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R12 P1-4 regression: newer scope_changed row MUST supersede earlier closed failure for same check_id and stay UNKNOWN: %+v", scOut)
		}

		// Sol R13 P1-2 regression (two-step chronological attempt-order supersession):
		// Step A binds a REAL closed runtime completion-gate failure of the exact learned command
		// (`python3 test_reconcile.py`), setting hasAuthoritFail=true on Step A. Then Step B (a
		// second turn on the same session with NO intervening edit and NO passing rerun) records a
		// newer `scope_changed` non-closed completion-gate attempt for that exact command. The
		// later non-closed gate MUST clear the earlier recorded failure so finalization returns
		// VerdictStatus="unknown" with 0 false counterexamples and 0 L2 conflict items!
		wsTwoStep := t.TempDir()
		tsFiles := buggyFiles()
		tsFiles["test_reconcile.py"] = "from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"raise ReconciliationDriftError('two_step_gate_test')\n"
		writeFixtureFiles(t, wsTwoStep, tsFiles)
		initP3GitRepo(t, wsTwoStep)
		if err := os.WriteFile(filepath.Join(wsTwoStep, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"test","command":"python3 test_reconcile.py"}}}`), 0o644); err != nil {
			t.Fatalf("Sol R13 P1-2 write checks config: %v", err)
		}
		tsXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(tsXDG); rErr == nil {
			tsXDG = resolved
		}
		tsLCDir := filepath.Join(tsXDG, "lumencortex")
		if err := os.MkdirAll(tsLCDir, 0o755); err != nil {
			t.Fatalf("Sol R13 P1-2 mkdir xdg: %v", err)
		}
		tsGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsTwoStep},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(tsLCDir, config.FileName), tsGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R13 P1-2 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", tsXDG)
		tsStateDir := t.TempDir()
		tsProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				// Turn 1: fail, probe, edit fees.py, finish -> triggers closed failing completion gate (Step A).
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ts1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ts2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ts3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Applied fee repair; awaiting completion gate (Step A)."}},
				// Turn 2: no intervening edit, no passing rerun -> triggers second completion gate (Step B).
				{Message: protocol.Message{Content: "Re-verifying without further edits (Step B)."}},
			},
		}
		tsEng, err := runtime.Open(runtime.Options{
			Workspace: wsTwoStep,
			RepoDir:   tsStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return tsProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R13 P1-2 runtime.Open: %v", err)
		}
		tsCheckState, err := tsEng.CheckApprovalState(ctx)
		if err != nil || len(tsCheckState.Checks) == 0 {
			tsEng.Close()
			t.Fatalf("Sol R13 P1-2 CheckApprovalState: err=%v checks=%d", err, len(tsCheckState.Checks))
		}
		if _, err := tsEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  tsCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r13-p1-2",
		}); err != nil {
			tsEng.Close()
			t.Fatalf("Sol R13 P1-2 ApproveChecks: %v", err)
		}
		tsHandle, err := tsEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R13 P1-2 two-step gate supersession"})
		if err != nil {
			tsEng.Close()
			t.Fatalf("Sol R13 P1-2 NewSession: %v", err)
		}
		if _, err := tsEng.RunAgent(ctx, tsHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			tsEng.Close()
			t.Fatalf("Sol R13 P1-2 expected RunAgent turn 1 to fail completion gate (Step A)")
		}
		time.Sleep(5 * time.Millisecond)
		if _, err := tsEng.RunAgent(ctx, tsHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Confirm completion gate status without modifying files.",
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			tsEng.Close()
			t.Fatalf("Sol R13 P1-2 expected RunAgent turn 2 to fail completion gate (Step B)")
		}
		tsDB := filepath.Join(tsEng.StateInfo().Path, "lumencortex.db")
		tsEng.Close()

		// Positive control before flipping Step B: both Step A and Step B are closed failures -> VerdictStatus == "failed".
		tsPreRecs, err := eca.LoadPublicSessionRecordsFromSQLite(tsDB, false)
		if err != nil {
			t.Fatalf("Sol R13 P1-2 load pre-flip sqlite: %v", err)
		}
		var tsPreRec *eca.PublicSessionRecord
		for _, r := range tsPreRecs {
			if r.Session != nil && r.Session.ID == tsHandle.ID {
				tsPreRec = r
				break
			}
		}
		if tsPreRec == nil {
			t.Fatalf("Sol R13 P1-2 missing pre-flip session %s", tsHandle.ID)
		}
		tsPreSteps, err := eca.ConvertPublicSessionToACISteps(tsPreRec, eca.PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Sol R13 P1-2 convert pre-flip steps: %v", err)
		}
		var obsFalseSteps int
		for _, stp := range tsPreSteps {
			if stp.VerifyPassedState == eca.ObsFalse {
				obsFalseSteps++
			}
		}
		if obsFalseSteps < 2 {
			t.Fatalf("Sol R13 P1-2 setup requires >=2 VerifyPassedState=ObsFalse steps (Step A + Step B), got %d", obsFalseSteps)
		}
		sessionDBs[tsHandle.ID] = tsDB
		clonedSchemaTSPre := *artifact.Precedent.Schema
		clonedArtTSPre := *artifact
		clonedArtTSPre.Precedent.Schema = &clonedSchemaTSPre
		clonedArtTSPre.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		preOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtTSPre, tsPreRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r13_p1_2_pre_flip",
			DistinguishingContext: "two_step_closed_fail_control",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtTSPre),
		})
		if err != nil {
			t.Fatalf("Sol R13 P1-2 pre-flip replication err: %v", err)
		}
		if preOut.VerdictStatus != "failed" || !preOut.CounterexampleRecorded {
			t.Fatalf("Sol R13 P1-2 positive control failed: closed failure on Step A+B must return failed, got %+v", preOut)
		}

		// Now flip ONLY the latest (Step B) runtime eval_results row to episode_status='scope_changed'
		// while Step A's earlier eval_results row remains 'closed' + 'failed' with NO intervening edit
		// or passing rerun. Step B's non-closed attempt MUST clear Step A's recorded failure!
		rawTSDB, err := sql.Open("sqlite3", tsDB)
		if err != nil {
			t.Fatalf("Sol R13 P1-2 open tsDB: %v", err)
		}
		var latestEvalSeq int64
		if err := rawTSDB.QueryRow(`SELECT MAX(seq) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, tsHandle.ID).Scan(&latestEvalSeq); err != nil || latestEvalSeq <= 0 {
			rawTSDB.Close()
			t.Fatalf("Sol R13 P1-2 query latest eval_results seq: seq=%d err=%v", latestEvalSeq, err)
		}
		resUpd, err := rawTSDB.Exec(`UPDATE eval_results SET episode_status = 'scope_changed' WHERE session_id = ? AND seq = ?`, tsHandle.ID, latestEvalSeq)
		rawTSDB.Close()
		if err != nil {
			t.Fatalf("Sol R13 P1-2 update Step B episode_status: %v", err)
		}
		if n, _ := resUpd.RowsAffected(); n != 1 {
			t.Fatalf("Sol R13 P1-2 expected 1 updated Step B eval_results row, got %d", n)
		}

		tsPostRecs, err := eca.LoadPublicSessionRecordsFromSQLite(tsDB, false)
		if err != nil {
			t.Fatalf("Sol R13 P1-2 reload post-flip sqlite: %v", err)
		}
		var tsPostRec *eca.PublicSessionRecord
		for _, r := range tsPostRecs {
			if r.Session != nil && r.Session.ID == tsHandle.ID {
				tsPostRec = r
				break
			}
		}
		if tsPostRec == nil {
			t.Fatalf("Sol R13 P1-2 missing post-flip session %s", tsHandle.ID)
		}
		clonedSchemaTSPost := *artifact.Precedent.Schema
		clonedArtTSPost := *artifact
		clonedArtTSPost.Precedent.Schema = &clonedSchemaTSPost
		clonedArtTSPost.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		postOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtTSPost, tsPostRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r13_p1_2_post_flip",
			DistinguishingContext: "two_step_scope_changed_must_not_trigger",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtTSPost),
		})
		if err != nil {
			t.Fatalf("Sol R13 P1-2 post-flip replication err: %v", err)
		}
		if !postOut.FailureMatched || !postOut.ProbeMatched || !postOut.RepairAttempted ||
			postOut.VerdictStatus != "unknown" || postOut.CounterexampleRecorded || postOut.L2ConflictItemAdded ||
			postOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R13 P1-2 regression: Step B non-closed scope_changed gate MUST clear Step A's earlier closed failure and stay UNKNOWN with 0 counterexamples/L2 conflicts: %+v", postOut)
		}

		// Sol R14 P1-2 regression (revoked check approval before Step B -> spec_unapproved without
		// any new eval_results row or TaskState verification snapshot):
		// Step A binds a real closed failure of `python3 test_reconcile.py`. Then the host modifies
		// `.lumencortex.json` (revoking check-set approval) before Step B. Core's approval gate
		// returns `spec_unapproved` before evaluating any check and exits immediately via
		// `checks.blocked_final` + `session.failed(kind='spec_unapproved')` + `sessions.error_json`.
		// The uncommitted/unapproved later gate decision MUST supersede Step A so finalization
		// returns VerdictStatus="unknown" with 0 counterexamples and 0 L2 conflicts!
		wsRev := t.TempDir()
		revFiles := buggyFiles()
		revFiles["test_reconcile.py"] = "import sys; sys.dont_write_bytecode = True\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"raise ReconciliationDriftError('revoked_approval_test')\n"
		writeFixtureFiles(t, wsRev, revFiles)
		initP3GitRepo(t, wsRev)
		revCfgPath := filepath.Join(wsRev, config.FileName)
		if err := os.WriteFile(revCfgPath, []byte(`{"checks":{"reconcile":{"kind":"test","command":"python3 test_reconcile.py"}}}`), 0o644); err != nil {
			t.Fatalf("Sol R14 P1-2 write checks config: %v", err)
		}
		revXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(revXDG); rErr == nil {
			revXDG = resolved
		}
		revLCDir := filepath.Join(revXDG, "lumencortex")
		if err := os.MkdirAll(revLCDir, 0o755); err != nil {
			t.Fatalf("Sol R14 P1-2 mkdir xdg: %v", err)
		}
		revGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsRev},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(revLCDir, config.FileName), revGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R14 P1-2 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", revXDG)
		revStateDir := t.TempDir()
		revProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rv1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rv2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rv3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Applied repair; awaiting Step A completion gate."}},
				{Message: protocol.Message{Content: "Retrying completion gate after host revoked check approval (Step B)."}},
			},
		}
		revEng, err := runtime.Open(runtime.Options{
			Workspace: wsRev,
			RepoDir:   revStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return revProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R14 P1-2 runtime.Open: %v", err)
		}
		revCheckState, err := revEng.CheckApprovalState(ctx)
		if err != nil || len(revCheckState.Checks) == 0 {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 CheckApprovalState: err=%v checks=%d", err, len(revCheckState.Checks))
		}
		if _, err := revEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  revCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r14-p1-2",
		}); err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 ApproveChecks: %v", err)
		}
		revHandle, err := revEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R14 P1-2 unapproved retry supersession"})
		if err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 NewSession: %v", err)
		}
		if _, err := revEng.RunAgent(ctx, revHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 expected Turn 1 (Step A) to fail closed completion gate")
		}
		revDB := filepath.Join(revEng.StateInfo().Path, "lumencortex.db")
		// Confirm Step A wrote exactly 1 eval_results row and binds as VerdictStatus="failed"
		// before host approval revocation.
		rawRevPreDB, err := sql.Open("sqlite3", revDB)
		if err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 open revDB pre: %v", err)
		}
		var revEvalCountBefore int
		if err := rawRevPreDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, revHandle.ID).Scan(&revEvalCountBefore); err != nil {
			rawRevPreDB.Close()
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 count eval_results pre: %v", err)
		}
		rawRevPreDB.Close()
		if revEvalCountBefore != 1 {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 expected exactly 1 eval_results row after Step A, got %d", revEvalCountBefore)
		}
		revPreRecs, err := eca.LoadPublicSessionRecordsFromSQLite(revDB, false)
		if err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 load revDB pre: %v", err)
		}
		var revPreRec *eca.PublicSessionRecord
		for _, r := range revPreRecs {
			if r.Session != nil && r.Session.ID == revHandle.ID {
				revPreRec = r
				break
			}
		}
		if revPreRec == nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 missing pre session %s", revHandle.ID)
		}
		sessionDBs[revHandle.ID] = revDB
		clonedSchemaRevPre := *artifact.Precedent.Schema
		clonedArtRevPre := *artifact
		clonedArtRevPre.Precedent.Schema = &clonedSchemaRevPre
		clonedArtRevPre.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		revPreOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtRevPre, revPreRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r14_p1_2_pre_revoke",
			DistinguishingContext: "pre_revoke_step_a_must_bind_failed",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtRevPre),
		})
		if err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 pre-revoke replication err: %v", err)
		}
		if revPreOut.VerdictStatus != "failed" || !revPreOut.CounterexampleRecorded {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 expected Step A alone to bind closed failure before revocation, got: %+v", revPreOut)
		}
		// Change the check set before Step B so Core's SetApproved() returns false -> spec_unapproved
		// before executing any check!
		time.Sleep(5 * time.Millisecond)
		if err := os.WriteFile(revCfgPath, []byte(`{"checks":{"reconcile":{"kind":"test","command":"python3 test_reconcile.py"},"extra_unapproved":{"kind":"test","command":"python3 -c \"print(1)\""}}}`), 0o644); err != nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 update checks config to revoke approval: %v", err)
		}
		turn2Err := error(nil)
		if _, err := revEng.RunAgent(ctx, revHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Retry completion gate after check approval was revoked.",
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 expected Turn 2 (Step B) to fail with unapproved checks")
		} else {
			turn2Err = err
		}
		if !strings.Contains(strings.ToLower(turn2Err.Error()), "approv") {
			revEng.Close()
			t.Fatalf("Sol R14 P1-2 expected unapproved checks error on Turn 2, got: %v", turn2Err)
		}
		revEng.Close()

		// Confirm Step B wrote ZERO new eval_results rows (only Step A's 1 row exists).
		rawRevDB, err := sql.Open("sqlite3", revDB)
		if err != nil {
			t.Fatalf("Sol R14 P1-2 open revDB: %v", err)
		}
		var revEvalCount int
		if err := rawRevDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, revHandle.ID).Scan(&revEvalCount); err != nil {
			rawRevDB.Close()
			t.Fatalf("Sol R14 P1-2 count eval_results: %v", err)
		}
		rawRevDB.Close()
		if revEvalCount != revEvalCountBefore {
			t.Fatalf("Sol R14 P1-2 expected exactly %d eval_results row (Step A only, 0 from unapproved Step B), got %d", revEvalCountBefore, revEvalCount)
		}
		revRecs, err := eca.LoadPublicSessionRecordsFromSQLite(revDB, false)
		if err != nil {
			t.Fatalf("Sol R14 P1-2 load revDB: %v", err)
		}
		var revRec *eca.PublicSessionRecord
		for _, r := range revRecs {
			if r.Session != nil && r.Session.ID == revHandle.ID {
				revRec = r
				break
			}
		}
		if revRec == nil {
			t.Fatalf("Sol R14 P1-2 missing session %s", revHandle.ID)
		}
		sessionDBs[revHandle.ID] = revDB
		clonedSchemaRev := *artifact.Precedent.Schema
		clonedArtRev := *artifact
		clonedArtRev.Precedent.Schema = &clonedSchemaRev
		clonedArtRev.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		revOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtRev, revRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r14_p1_2_unapproved_retry",
			DistinguishingContext: "unapproved_retry_must_not_trigger",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtRev),
		})
		if err != nil {
			t.Fatalf("Sol R14 P1-2 replication err: %v", err)
		}
		if !revOut.FailureMatched || !revOut.ProbeMatched || !revOut.RepairAttempted ||
			revOut.VerdictStatus != "unknown" || revOut.CounterexampleRecorded || revOut.L2ConflictItemAdded ||
			revOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R14 P1-2 regression: unapproved Step B gate decision MUST supersede Step A's closed failure and stay UNKNOWN with 0 counterexamples/L2 conflicts: %+v", revOut)
		}

		// Sol R15 P1-2 regression (revoked check approval after a PASSING Turn 1 -> spec_unapproved
		// on Turn 2 without any new eval_results row or TaskState verification snapshot MUST NOT
		// leave a stale pass that promotes the schema!):
		wsPassRev := t.TempDir()
		passRevFiles := buggyFiles()
		passRevFiles["test_reconcile.py"] = "import sys; sys.dont_write_bytecode = True\n" + passRevFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsPassRev, passRevFiles)
		initP3GitRepo(t, wsPassRev)
		passRevCfgPath := filepath.Join(wsPassRev, config.FileName)
		if err := os.WriteFile(passRevCfgPath, []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Sol R15 P1-2 write checks config: %v", err)
		}
		passRevXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(passRevXDG); rErr == nil {
			passRevXDG = resolved
		}
		passRevLCDir := filepath.Join(passRevXDG, "lumencortex")
		if err := os.MkdirAll(passRevLCDir, 0o755); err != nil {
			t.Fatalf("Sol R15 P1-2 mkdir xdg: %v", err)
		}
		passRevGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsPassRev},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(passRevLCDir, config.FileName), passRevGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R15 P1-2 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", passRevXDG)
		passRevStateDir := t.TempDir()
		passRevProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "pr1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "pr2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "pr3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "pr4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "Retrying completion gate on Turn 2 after host revoked check approval without editing."}},
			},
		}
		passRevEng, err := runtime.Open(runtime.Options{
			Workspace: wsPassRev,
			RepoDir:   passRevStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return passRevProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R15 P1-2 runtime.Open: %v", err)
		}
		passRevCheckState, err := passRevEng.CheckApprovalState(ctx)
		if err != nil || len(passRevCheckState.Checks) == 0 {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 CheckApprovalState: err=%v checks=%d", err, len(passRevCheckState.Checks))
		}
		if _, err := passRevEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  passRevCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r15-p1-2",
		}); err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 ApproveChecks: %v", err)
		}
		passRevHandle, err := passRevEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R15 P1-2 unapproved retry after pass must not promote"})
		if err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 NewSession: %v", err)
		}
		if _, err := passRevEng.RunAgent(ctx, passRevHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 expected Turn 1 to pass semantic completion gate, got: %v", err)
		}
		passRevDB := filepath.Join(passRevEng.StateInfo().Path, "lumencortex.db")
		// Positive control BEFORE revocation: Turn 1 alone passes and promotes SchemaCandidate -> SchemaValidated.
		rawPassRevPreDB, err := sql.Open("sqlite3", passRevDB)
		if err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 open passRevDB pre: %v", err)
		}
		var passRevEvalBefore int
		if err := rawPassRevPreDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, passRevHandle.ID).Scan(&passRevEvalBefore); err != nil {
			rawPassRevPreDB.Close()
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 count eval_results pre: %v", err)
		}
		rawPassRevPreDB.Close()
		if passRevEvalBefore != 1 {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 expected 1 eval_results row after passing Turn 1, got %d", passRevEvalBefore)
		}
		passRevPreRecs, err := eca.LoadPublicSessionRecordsFromSQLite(passRevDB, false)
		if err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 load passRevDB pre: %v", err)
		}
		var passRevPreRec *eca.PublicSessionRecord
		for _, r := range passRevPreRecs {
			if r.Session != nil && r.Session.ID == passRevHandle.ID {
				passRevPreRec = r
				break
			}
		}
		if passRevPreRec == nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 missing pre session %s", passRevHandle.ID)
		}
		sessionDBs[passRevHandle.ID] = passRevDB
		clonedSchemaPRPre := *artifact.Precedent.Schema
		clonedArtPRPre := *artifact
		clonedArtPRPre.Precedent.Schema = &clonedSchemaPRPre
		clonedArtPRPre.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		passRevPreOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtPRPre, passRevPreRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r15_p1_2_pre_revoke_pass",
			DistinguishingContext: "pre_revoke_turn1_pass_promotes",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtPRPre),
		})
		if err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 pre-revoke replication err: %v", err)
		}
		if passRevPreOut.VerdictStatus != "passed" || !passRevPreOut.VerifiedSuccess || passRevPreOut.LifecycleAfter != eca.SchemaValidated {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 expected Turn 1 pass to promote schema before revocation, got: %+v", passRevPreOut)
		}
		// Revoke check approval and retry completion on Turn 2 without editing.
		time.Sleep(5 * time.Millisecond)
		if err := os.WriteFile(passRevCfgPath, []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]},"extra_unapproved":{"kind":"test","command":"python3 -c \"print(1)\""}}}`), 0o644); err != nil {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 revoke check approval: %v", err)
		}
		if _, err := passRevEng.RunAgent(ctx, passRevHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Retry completion gate without editing after check approval was revoked.",
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "approv") {
			passRevEng.Close()
			t.Fatalf("Sol R15 P1-2 expected unapproved checks error on Turn 2, got: %v", err)
		}
		passRevEng.Close()
		rawPassRevPostDB, err := sql.Open("sqlite3", passRevDB)
		if err != nil {
			t.Fatalf("Sol R15 P1-2 open passRevDB post: %v", err)
		}
		var passRevEvalAfter int
		if err := rawPassRevPostDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, passRevHandle.ID).Scan(&passRevEvalAfter); err != nil {
			rawPassRevPostDB.Close()
			t.Fatalf("Sol R15 P1-2 count eval_results post: %v", err)
		}
		rawPassRevPostDB.Close()
		if passRevEvalAfter != passRevEvalBefore {
			t.Fatalf("Sol R15 P1-2 expected 0 new eval_results rows on unapproved Turn 2 (before=%d after=%d)", passRevEvalBefore, passRevEvalAfter)
		}
		passRevPostRecs, err := eca.LoadPublicSessionRecordsFromSQLite(passRevDB, false)
		if err != nil {
			t.Fatalf("Sol R15 P1-2 load passRevDB post: %v", err)
		}
		var passRevPostRec *eca.PublicSessionRecord
		for _, r := range passRevPostRecs {
			if r.Session != nil && r.Session.ID == passRevHandle.ID {
				passRevPostRec = r
				break
			}
		}
		if passRevPostRec == nil {
			t.Fatalf("Sol R15 P1-2 missing post session %s", passRevHandle.ID)
		}
		clonedSchemaPRPost := *artifact.Precedent.Schema
		clonedArtPRPost := *artifact
		clonedArtPRPost.Precedent.Schema = &clonedSchemaPRPost
		clonedArtPRPost.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		passRevPostOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtPRPost, passRevPostRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r15_p1_2_post_revoke_pass",
			DistinguishingContext: "post_revoke_must_not_promote",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtPRPost),
		})
		if err != nil {
			t.Fatalf("Sol R15 P1-2 post-revoke replication err: %v", err)
		}
		if !passRevPostOut.FailureMatched || !passRevPostOut.ProbeMatched || !passRevPostOut.RepairAttempted ||
			passRevPostOut.VerdictStatus != "unknown" || passRevPostOut.VerifiedSuccess ||
			passRevPostOut.CounterexampleRecorded || passRevPostOut.L2ConflictItemAdded ||
			passRevPostOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R15 P1-2 regression: unapproved Turn 2 retry MUST supersede Turn 1's stale pass and block schema promotion: %+v", passRevPostOut)
		}

		// Sol R16 P1 regression: distinguish cancellation BEFORE reaching the completion gate
		// (must preserve Turn 1's valid pass) from cancellation DURING a required check in the
		// completion gate (approval intact, Evaluator.runCommand returns ctx.Err() before storing
		// eval_results or emitting checks.blocked_final -> MUST NOT promote on Turn 1's stale pass!).
		//
		// Part A: Cancellation BEFORE reaching the completion gate (cancelled during Turn 2 model
		// call before AppendAnswered commits any completion proposal).
		wsCancelBefore := t.TempDir()
		writeFixtureFiles(t, wsCancelBefore, passRevFiles)
		initP3GitRepo(t, wsCancelBefore)
		if err := os.WriteFile(filepath.Join(wsCancelBefore, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Sol R16 P1 Part A write checks config: %v", err)
		}
		cbXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(cbXDG); rErr == nil {
			cbXDG = resolved
		}
		cbLCDir := filepath.Join(cbXDG, "lumencortex")
		if err := os.MkdirAll(cbLCDir, 0o755); err != nil {
			t.Fatalf("Sol R16 P1 Part A mkdir xdg: %v", err)
		}
		cbGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsCancelBefore},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(cbLCDir, config.FileName), cbGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R16 P1 Part A write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", cbXDG)
		cbStateDir := t.TempDir()
		var cancelBeforeTurn2 context.CancelFunc
		cbProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cb1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cb2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cb3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "cb4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "This Turn 2 completion proposal must never be committed because ctx cancels in Complete."}},
			},
			onRequest: func(callIdx int, _ protocol.ProviderRequest) {
				if callIdx == 5 && cancelBeforeTurn2 != nil {
					cancelBeforeTurn2()
				}
			},
		}
		cbEng, err := runtime.Open(runtime.Options{
			Workspace: wsCancelBefore,
			RepoDir:   cbStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return cbProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R16 P1 Part A runtime.Open: %v", err)
		}
		cbCheckState, err := cbEng.CheckApprovalState(ctx)
		if err != nil || len(cbCheckState.Checks) == 0 {
			cbEng.Close()
			t.Fatalf("Sol R16 P1 Part A CheckApprovalState: err=%v checks=%d", err, len(cbCheckState.Checks))
		}
		if _, err := cbEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  cbCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r16-p1-before-gate",
		}); err != nil {
			cbEng.Close()
			t.Fatalf("Sol R16 P1 Part A ApproveChecks: %v", err)
		}
		cbHandle, err := cbEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R16 P1 Part A cancelled before completion gate preserves pass"})
		if err != nil {
			cbEng.Close()
			t.Fatalf("Sol R16 P1 Part A NewSession: %v", err)
		}
		if _, err := cbEng.RunAgent(ctx, cbHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			cbEng.Close()
			t.Fatalf("Sol R16 P1 Part A Turn 1 pass err: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		cbTurn2Ctx, cbTurn2Cancel := context.WithCancel(ctx)
		cancelBeforeTurn2 = cbTurn2Cancel
		if _, err := cbEng.RunAgent(cbTurn2Ctx, cbHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Cancelled before reaching completion gate.",
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err == nil || !errors.Is(err, context.Canceled) {
			cbTurn2Cancel()
			cbEng.Close()
			t.Fatalf("Sol R16 P1 Part A expected context.Canceled on Turn 2, got: %v", err)
		}
		cbTurn2Cancel()
		cbDB := filepath.Join(cbEng.StateInfo().Path, "lumencortex.db")
		cbEng.Close()
		// Verify session.interrupted(kind='cancelled') actually persisted in SQLite!
		rawCBDB, err := sql.Open("sqlite3", cbDB)
		if err != nil {
			t.Fatalf("Sol R16 P1 Part A open cbDB: %v", err)
		}
		var cbIntCount int
		if err := rawCBDB.QueryRow(`SELECT COUNT(*) FROM journal WHERE event = 'session.interrupted' AND json_extract(payload_json, '$.sessionId') = ? AND json_extract(payload_json, '$.data.kind') = 'cancelled'`, cbHandle.ID).Scan(&cbIntCount); err != nil {
			rawCBDB.Close()
			t.Fatalf("Sol R16 P1 Part A count session.interrupted: %v", err)
		}
		rawCBDB.Close()
		if cbIntCount < 1 {
			t.Fatalf("Sol R16 P1 Part A expected persisted session.interrupted(kind='cancelled'), got %d", cbIntCount)
		}
		cbRecs, err := eca.LoadPublicSessionRecordsFromSQLite(cbDB, false)
		if err != nil {
			t.Fatalf("Sol R16 P1 Part A load cbDB: %v", err)
		}
		var cbRec *eca.PublicSessionRecord
		for _, r := range cbRecs {
			if r.Session != nil && r.Session.ID == cbHandle.ID {
				cbRec = r
				break
			}
		}
		if cbRec == nil {
			t.Fatalf("Sol R16 P1 Part A missing session %s", cbHandle.ID)
		}
		sessionDBs[cbHandle.ID] = cbDB
		clonedSchemaCB := *artifact.Precedent.Schema
		clonedArtCB := *artifact
		clonedArtCB.Precedent.Schema = &clonedSchemaCB
		clonedArtCB.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		cbOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtCB, cbRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r16_p1_cancel_before_gate",
			DistinguishingContext: "cancel_before_gate_preserves_pass",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtCB),
		})
		if err != nil {
			t.Fatalf("Sol R16 P1 Part A replication err: %v", err)
		}
		if cbOut.VerdictStatus != "passed" || !cbOut.VerifiedSuccess || cbOut.LifecycleAfter != eca.SchemaValidated {
			t.Fatalf("Sol R16 P1 Part A regression: cancellation BEFORE reaching completion gate MUST preserve Turn 1's valid pass: %+v", cbOut)
		}

		// Part B: Cancellation DURING a required check in the completion gate (approval intact,
		// Turn 2 commits completion proposal and enters Evaluator.runCommand, ctx cancels while
		// test_reconcile.py is actively executing -> 0 new eval_results rows, 0 checks.blocked_final,
		// session.interrupted(kind='cancelled') -> MUST return UNKNOWN and block schema promotion!).
		wsCancelInCheck := t.TempDir()
		sigDir := t.TempDir()
		armFile := filepath.Join(sigDir, "arm_turn2_block")
		startedFile := filepath.Join(sigDir, "turn2_check_started")
		armPy, _ := json.Marshal(armFile)
		startedPy, _ := json.Marshal(startedFile)
		cicFiles := buggyFiles()
		cicFiles["test_reconcile.py"] = "import os, sys, time\n" +
			"sys.dont_write_bytecode = True\n" +
			"if os.path.exists(" + string(armPy) + "):\n" +
			"    with open(" + string(startedPy) + ", 'w') as f:\n" +
			"        f.write('started')\n" +
			"    time.sleep(30)\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
			"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
			"print('OK')\n"
		writeFixtureFiles(t, wsCancelInCheck, cicFiles)
		initP3GitRepo(t, wsCancelInCheck)
		if err := os.WriteFile(filepath.Join(wsCancelInCheck, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Sol R16 P1 Part B write checks config: %v", err)
		}
		cicXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(cicXDG); rErr == nil {
			cicXDG = resolved
		}
		cicLCDir := filepath.Join(cicXDG, "lumencortex")
		if err := os.MkdirAll(cicLCDir, 0o755); err != nil {
			t.Fatalf("Sol R16 P1 Part B mkdir xdg: %v", err)
		}
		cicGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsCancelInCheck},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(cicLCDir, config.FileName), cicGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R16 P1 Part B write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", cicXDG)
		cicStateDir := t.TempDir()
		cicProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ci1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ci2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ci3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ci4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "Retrying completion gate without edits; cancelled while required check runs."}},
			},
		}
		cicEng, err := runtime.Open(runtime.Options{
			Workspace: wsCancelInCheck,
			RepoDir:   cicStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return cicProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R16 P1 Part B runtime.Open: %v", err)
		}
		cicCheckState, err := cicEng.CheckApprovalState(ctx)
		if err != nil || len(cicCheckState.Checks) == 0 {
			cicEng.Close()
			t.Fatalf("Sol R16 P1 Part B CheckApprovalState: err=%v checks=%d", err, len(cicCheckState.Checks))
		}
		if _, err := cicEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  cicCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r16-p1-in-check",
		}); err != nil {
			cicEng.Close()
			t.Fatalf("Sol R16 P1 Part B ApproveChecks: %v", err)
		}
		cicHandle, err := cicEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R16 P1 Part B cancelled in required check must not promote"})
		if err != nil {
			cicEng.Close()
			t.Fatalf("Sol R16 P1 Part B NewSession: %v", err)
		}
		if _, err := cicEng.RunAgent(ctx, cicHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			cicEng.Close()
			t.Fatalf("Sol R16 P1 Part B Turn 1 pass err: %v", err)
		}
		// Arm the external block sentinel (approval & workspace remain 100% untouched!) and run
		// Turn 2; cancel strictly once startedFile proves Evaluator.runCommand is running reconcile.
		if err := os.WriteFile(armFile, []byte("block"), 0o644); err != nil {
			cicEng.Close()
			t.Fatalf("Sol R16 P1 Part B write armFile: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		cicTurn2Ctx, cicTurn2Cancel := context.WithCancel(ctx)
		turn2Done := make(chan error, 1)
		go func() {
			_, runErr := cicEng.RunAgent(cicTurn2Ctx, cicHandle.ID, runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
				Input:    "Retry completion gate with intact approval; cancel during check execution.",
				Verification: &runtime.VerificationOptions{
					RequireSemantic: true,
					MaxRepairs:      2,
				},
			})
			turn2Done <- runErr
		}()
		waitDeadline := time.Now().Add(10 * time.Second)
		startedObserved := false
		for time.Now().Before(waitDeadline) {
			if _, sErr := os.Stat(startedFile); sErr == nil {
				startedObserved = true
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		cicTurn2Cancel()
		cicTurn2Err := <-turn2Done
		cicDB := filepath.Join(cicEng.StateInfo().Path, "lumencortex.db")
		cicEng.Close()
		if !startedObserved {
			t.Fatalf("Sol R16 P1 Part B check did not enter runCommand before deadline (turn2Err=%v)", cicTurn2Err)
		}
		if cicTurn2Err == nil || !errors.Is(cicTurn2Err, context.Canceled) {
			t.Fatalf("Sol R16 P1 Part B expected context.Canceled on Turn 2 in-check cancel, got: %v", cicTurn2Err)
		}
		// Confirm Turn 2 wrote 0 new eval_results rows and 0 checks.blocked_final rows.
		rawCICDB, err := sql.Open("sqlite3", cicDB)
		if err != nil {
			t.Fatalf("Sol R16 P1 Part B open cicDB: %v", err)
		}
		var cicEvalCount, cicBlockedCount int
		if err := rawCICDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, cicHandle.ID).Scan(&cicEvalCount); err != nil {
			rawCICDB.Close()
			t.Fatalf("Sol R16 P1 Part B count eval_results: %v", err)
		}
		if err := rawCICDB.QueryRow(`SELECT COUNT(*) FROM journal WHERE event = 'checks.blocked_final' AND json_extract(payload_json, '$.sessionId') = ?`, cicHandle.ID).Scan(&cicBlockedCount); err != nil {
			rawCICDB.Close()
			t.Fatalf("Sol R16 P1 Part B count checks.blocked_final: %v", err)
		}
		rawCICDB.Close()
		if cicEvalCount != 1 || cicBlockedCount != 0 {
			t.Fatalf("Sol R16 P1 Part B expected evalCount=1 (Turn 1 only) and checks.blocked_final=0, got eval=%d blocked=%d", cicEvalCount, cicBlockedCount)
		}
		cicRecs, err := eca.LoadPublicSessionRecordsFromSQLite(cicDB, false)
		if err != nil {
			t.Fatalf("Sol R16 P1 Part B load cicDB: %v", err)
		}
		var cicRec *eca.PublicSessionRecord
		for _, r := range cicRecs {
			if r.Session != nil && r.Session.ID == cicHandle.ID {
				cicRec = r
				break
			}
		}
		if cicRec == nil {
			t.Fatalf("Sol R16 P1 Part B missing session %s", cicHandle.ID)
		}
		sessionDBs[cicHandle.ID] = cicDB
		clonedSchemaCIC := *artifact.Precedent.Schema
		clonedArtCIC := *artifact
		clonedArtCIC.Precedent.Schema = &clonedSchemaCIC
		clonedArtCIC.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		cicOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtCIC, cicRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r16_p1_cancel_in_check",
			DistinguishingContext: "cancel_in_check_blocks_stale_pass_promotion",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtCIC),
		})
		if err != nil {
			t.Fatalf("Sol R16 P1 Part B replication err: %v", err)
		}
		if !cicOut.FailureMatched || !cicOut.ProbeMatched || !cicOut.RepairAttempted ||
			cicOut.VerdictStatus != "unknown" || cicOut.VerifiedSuccess ||
			cicOut.CounterexampleRecorded || cicOut.L2ConflictItemAdded ||
			cicOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R16 P1 Part B regression: Turn 2 cancelled DURING required check MUST supersede Turn 1's stale pass and block schema promotion: %+v", cicOut)
		}

		// Sol R17 P1 Part C: Cancellation while paused at the `BeforeDelivery` breakpoint
		// (Turn 2 commits text-only reply before BeforeDelivery, pauses at BeforeDelivery, then
		// cancels without resuming -> 0 required checks run, no step recorded -> MUST preserve
		// Turn 1's valid pass and promote to SchemaValidated!).
		wsBD := t.TempDir()
		bdFiles := buggyFiles()
		bdFiles["test_reconcile.py"] = "import sys\nsys.dont_write_bytecode = True\n" + bdFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsBD, bdFiles)
		initP3GitRepo(t, wsBD)
		if err := os.WriteFile(filepath.Join(wsBD, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Sol R17 P1 Part C write checks config: %v", err)
		}
		bdXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(bdXDG); rErr == nil {
			bdXDG = resolved
		}
		bdLCDir := filepath.Join(bdXDG, "lumencortex")
		if err := os.MkdirAll(bdLCDir, 0o755); err != nil {
			t.Fatalf("Sol R17 P1 Part C mkdir xdg: %v", err)
		}
		bdGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsBD},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(bdLCDir, config.FileName), bdGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R17 P1 Part C write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", bdXDG)
		bdStateDir := t.TempDir()
		bdProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bd1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bd2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bd3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bd4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "Turn 2 reply committed before BeforeDelivery pause; cancelled before gate runs."}},
			},
		}
		bdEng, err := runtime.Open(runtime.Options{
			Workspace: wsBD,
			RepoDir:   bdStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return bdProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R17 P1 Part C runtime.Open: %v", err)
		}
		bdCheckState, err := bdEng.CheckApprovalState(ctx)
		if err != nil || len(bdCheckState.Checks) == 0 {
			bdEng.Close()
			t.Fatalf("Sol R17 P1 Part C CheckApprovalState: err=%v checks=%d", err, len(bdCheckState.Checks))
		}
		if _, err := bdEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  bdCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r17-p1-before-delivery",
		}); err != nil {
			bdEng.Close()
			t.Fatalf("Sol R17 P1 Part C ApproveChecks: %v", err)
		}
		bdHandle, err := bdEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R17 P1 Part C BeforeDelivery cancel preserves valid pass"})
		if err != nil {
			bdEng.Close()
			t.Fatalf("Sol R17 P1 Part C NewSession: %v", err)
		}
		if _, err := bdEng.RunAgent(ctx, bdHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			bdEng.Close()
			t.Fatalf("Sol R17 P1 Part C Turn 1 pass err: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		bdEvents, bdUnsub := bdEng.Events(256)
		bdTurn2Ctx, bdTurn2Cancel := context.WithCancel(ctx)
		bdDone := make(chan error, 1)
		go func() {
			_, runErr := bdEng.RunAgent(bdTurn2Ctx, bdHandle.ID, runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
				Input:    "Pause at BeforeDelivery and cancel before completion gate runs.",
				Verification: &runtime.VerificationOptions{
					RequireSemantic: true,
					MaxRepairs:      2,
				},
				Debug: &runtime.AgentDebugOptions{
					Breakpoints: []runtime.AgentDebugBreakpoint{{ID: "bp-before-delivery", Event: "BeforeDelivery", Enabled: true}},
				},
			})
			bdDone <- runErr
		}()
		bdPaused := false
		bdTimer := time.NewTimer(10 * time.Second)
	waitBDPause:
		for {
			select {
			case ev := <-bdEvents:
				if ev.SessionID == bdHandle.ID && ev.Type == "agent.paused" {
					var pdata struct {
						Boundary string `json:"boundary"`
					}
					if json.Unmarshal(ev.Data, &pdata) == nil && pdata.Boundary == "BeforeDelivery" {
						bdPaused = true
						break waitBDPause
					}
				}
			case err := <-bdDone:
				bdTimer.Stop()
				bdUnsub()
				bdTurn2Cancel()
				bdEng.Close()
				t.Fatalf("Sol R17 P1 Part C Turn 2 exited before BeforeDelivery pause: %v", err)
			case <-bdTimer.C:
				break waitBDPause
			}
		}
		bdTimer.Stop()
		bdTurn2Cancel()
		bdTurn2Err := <-bdDone
		bdUnsub()
		bdDB := filepath.Join(bdEng.StateInfo().Path, "lumencortex.db")
		bdEng.Close()
		if !bdPaused {
			t.Fatalf("Sol R17 P1 Part C never observed agent.paused(BeforeDelivery)")
		}
		if bdTurn2Err == nil || !errors.Is(bdTurn2Err, context.Canceled) {
			t.Fatalf("Sol R17 P1 Part C expected context.Canceled on BeforeDelivery cancel, got: %v", bdTurn2Err)
		}
		rawBDDB, err := sql.Open("sqlite3", bdDB)
		if err != nil {
			t.Fatalf("Sol R17 P1 Part C open bdDB: %v", err)
		}
		var bdEvalCount, bdPauseEvents int
		if err := rawBDDB.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND provenance = 'runtime'`, bdHandle.ID).Scan(&bdEvalCount); err != nil {
			rawBDDB.Close()
			t.Fatalf("Sol R17 P1 Part C count eval_results: %v", err)
		}
		if err := rawBDDB.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND type = 'debug.agent.state' AND json_extract(event_json, '$.data.status') = 'paused' AND json_extract(event_json, '$.data.phase') = 'BeforeDelivery'`, bdHandle.ID).Scan(&bdPauseEvents); err != nil {
			rawBDDB.Close()
			t.Fatalf("Sol R17 P1 Part C count debug.agent.state paused: %v", err)
		}
		rawBDDB.Close()
		if bdEvalCount != 1 || bdPauseEvents < 1 {
			t.Fatalf("Sol R17 P1 Part C expected evalCount=1 and debug.agent.state(paused,BeforeDelivery)>=1, got eval=%d paused=%d", bdEvalCount, bdPauseEvents)
		}
		bdRecs, err := eca.LoadPublicSessionRecordsFromSQLite(bdDB, false)
		if err != nil {
			t.Fatalf("Sol R17 P1 Part C load bdDB: %v", err)
		}
		var bdRec *eca.PublicSessionRecord
		for _, r := range bdRecs {
			if r.Session != nil && r.Session.ID == bdHandle.ID {
				bdRec = r
				break
			}
		}
		if bdRec == nil {
			t.Fatalf("Sol R17 P1 Part C missing session %s", bdHandle.ID)
		}
		sessionDBs[bdHandle.ID] = bdDB
		clonedSchemaBD := *artifact.Precedent.Schema
		clonedArtBD := *artifact
		clonedArtBD.Precedent.Schema = &clonedSchemaBD
		clonedArtBD.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		bdOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtBD, bdRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r17_p1_before_delivery_cancel",
			DistinguishingContext: "before_delivery_pause_cancel_preserves_pass",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtBD),
		})
		if err != nil {
			t.Fatalf("Sol R17 P1 Part C replication err: %v", err)
		}
		if bdOut.VerdictStatus != "passed" || !bdOut.VerifiedSuccess || bdOut.LifecycleAfter != eca.SchemaValidated {
			t.Fatalf("Sol R17 P1 Part C regression: Turn 2 cancelled while paused at BeforeDelivery MUST preserve Turn 1's valid pass: %+v", bdOut)
		}

		// Sol R17 P1 Part D (positive control): Turn 2 pauses at BeforeDelivery, RESUMES via
		// ControlAgentDebug(Action="continue"), enters Evaluator.runCommand, and cancels while the
		// required check is executing -> MUST STILL supersede Turn 1's stale pass with UNKNOWN!
		wsBDR := t.TempDir()
		sigDirBDR := t.TempDir()
		armFileBDR := filepath.Join(sigDirBDR, "arm_bdr_block")
		startedFileBDR := filepath.Join(sigDirBDR, "bdr_check_started")
		armPyBDR, _ := json.Marshal(armFileBDR)
		startedPyBDR, _ := json.Marshal(startedFileBDR)
		bdrFiles := buggyFiles()
		bdrFiles["test_reconcile.py"] = "import os, sys, time\n" +
			"sys.dont_write_bytecode = True\n" +
			"if os.path.exists(" + string(armPyBDR) + "):\n" +
			"    with open(" + string(startedPyBDR) + ", 'w') as f:\n" +
			"        f.write('started')\n" +
			"    time.sleep(30)\n" +
			"from fees import split_fee_cents\n" +
			"class ReconciliationDriftError(Exception): pass\n" +
			"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
			"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
			"print('OK')\n"
		writeFixtureFiles(t, wsBDR, bdrFiles)
		initP3GitRepo(t, wsBDR)
		if err := os.WriteFile(filepath.Join(wsBDR, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Sol R17 P1 Part D write checks config: %v", err)
		}
		bdrXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(bdrXDG); rErr == nil {
			bdrXDG = resolved
		}
		bdrLCDir := filepath.Join(bdrXDG, "lumencortex")
		if err := os.MkdirAll(bdrLCDir, 0o755); err != nil {
			t.Fatalf("Sol R17 P1 Part D mkdir xdg: %v", err)
		}
		bdrGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsBDR},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(bdrLCDir, config.FileName), bdrGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R17 P1 Part D write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", bdrXDG)
		bdrStateDir := t.TempDir()
		bdrProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bdr1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bdr2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bdr3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bdr4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "Turn 2 resumes past BeforeDelivery and cancels inside required check."}},
			},
		}
		bdrEng, err := runtime.Open(runtime.Options{
			Workspace: wsBDR,
			RepoDir:   bdrStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return bdrProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R17 P1 Part D runtime.Open: %v", err)
		}
		bdrCheckState, err := bdrEng.CheckApprovalState(ctx)
		if err != nil || len(bdrCheckState.Checks) == 0 {
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D CheckApprovalState: err=%v checks=%d", err, len(bdrCheckState.Checks))
		}
		if _, err := bdrEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  bdrCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r17-p1-resumed-in-check",
		}); err != nil {
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D ApproveChecks: %v", err)
		}
		bdrHandle, err := bdrEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R17 P1 Part D resumed BeforeDelivery in-check cancel clears stale pass"})
		if err != nil {
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D NewSession: %v", err)
		}
		if _, err := bdrEng.RunAgent(ctx, bdrHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D Turn 1 pass err: %v", err)
		}
		if err := os.WriteFile(armFileBDR, []byte("block"), 0o644); err != nil {
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D write armFileBDR: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		bdrEvents, bdrUnsub := bdrEng.Events(256)
		bdrTurn2Ctx, bdrTurn2Cancel := context.WithCancel(ctx)
		bdrDone := make(chan error, 1)
		go func() {
			_, runErr := bdrEng.RunAgent(bdrTurn2Ctx, bdrHandle.ID, runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
				Input:    "Pause at BeforeDelivery, resume into gate, cancel during check.",
				Verification: &runtime.VerificationOptions{
					RequireSemantic: true,
					MaxRepairs:      2,
				},
				Debug: &runtime.AgentDebugOptions{
					Breakpoints: []runtime.AgentDebugBreakpoint{{ID: "bp-before-delivery-resume", Event: "BeforeDelivery", Enabled: true}},
				},
			})
			bdrDone <- runErr
		}()
		var (
			bdrRunID    string
			bdrRevision uint64
			bdrPaused   bool
		)
		bdrTimer := time.NewTimer(10 * time.Second)
	waitBDRPause:
		for {
			select {
			case ev := <-bdrEvents:
				if ev.SessionID == bdrHandle.ID && ev.Type == "agent.paused" {
					var pdata struct {
						RunID    string `json:"runId"`
						Boundary string `json:"boundary"`
						Revision uint64 `json:"revision"`
					}
					if json.Unmarshal(ev.Data, &pdata) == nil && pdata.Boundary == "BeforeDelivery" {
						bdrRunID = pdata.RunID
						if bdrRunID == "" {
							bdrRunID = ev.RunID
						}
						bdrRevision = pdata.Revision
						bdrPaused = true
						break waitBDRPause
					}
				}
			case err := <-bdrDone:
				bdrTimer.Stop()
				bdrUnsub()
				bdrTurn2Cancel()
				bdrEng.Close()
				t.Fatalf("Sol R17 P1 Part D Turn 2 exited before BeforeDelivery pause: %v", err)
			case <-bdrTimer.C:
				break waitBDRPause
			}
		}
		bdrTimer.Stop()
		if !bdrPaused {
			bdrUnsub()
			bdrTurn2Cancel()
			<-bdrDone
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D never observed agent.paused(BeforeDelivery)")
		}
		if _, err := bdrEng.ControlAgentDebug(ctx, runtime.AgentDebugCommand{
			SessionID: bdrHandle.ID,
			RunID:     bdrRunID,
			Revision:  bdrRevision,
			Action:    "continue",
		}); err != nil {
			bdrUnsub()
			bdrTurn2Cancel()
			<-bdrDone
			bdrEng.Close()
			t.Fatalf("Sol R17 P1 Part D ControlAgentDebug continue err: %v", err)
		}
		bdrStarted := false
		bdrWaitDeadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(bdrWaitDeadline) {
			if _, sErr := os.Stat(startedFileBDR); sErr == nil {
				bdrStarted = true
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		bdrTurn2Cancel()
		bdrTurn2Err := <-bdrDone
		bdrUnsub()
		bdrDB := filepath.Join(bdrEng.StateInfo().Path, "lumencortex.db")
		bdrEng.Close()
		if !bdrStarted {
			t.Fatalf("Sol R17 P1 Part D resumed check never started (err=%v)", bdrTurn2Err)
		}
		if bdrTurn2Err == nil || !errors.Is(bdrTurn2Err, context.Canceled) {
			t.Fatalf("Sol R17 P1 Part D expected context.Canceled after resume in check, got: %v", bdrTurn2Err)
		}
		bdrRecs, err := eca.LoadPublicSessionRecordsFromSQLite(bdrDB, false)
		if err != nil {
			t.Fatalf("Sol R17 P1 Part D load bdrDB: %v", err)
		}
		var bdrRec *eca.PublicSessionRecord
		for _, r := range bdrRecs {
			if r.Session != nil && r.Session.ID == bdrHandle.ID {
				bdrRec = r
				break
			}
		}
		if bdrRec == nil {
			t.Fatalf("Sol R17 P1 Part D missing session %s", bdrHandle.ID)
		}
		sessionDBs[bdrHandle.ID] = bdrDB
		clonedSchemaBDR := *artifact.Precedent.Schema
		clonedArtBDR := *artifact
		clonedArtBDR.Precedent.Schema = &clonedSchemaBDR
		clonedArtBDR.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		bdrOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtBDR, bdrRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r17_p1_before_delivery_resumed_cancel",
			DistinguishingContext: "before_delivery_resumed_in_check_cancel_blocks_pass",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtBDR),
		})
		if err != nil {
			t.Fatalf("Sol R17 P1 Part D replication err: %v", err)
		}
		if bdrOut.VerdictStatus != "unknown" || bdrOut.VerifiedSuccess || bdrOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Sol R17 P1 Part D regression: resumed BeforeDelivery cancelled in required check MUST clear stale pass: %+v", bdrOut)
		}

		// Carbon R17-P1-1 Part E (Reproducer A — failed path + MaxRepairs exhaustion + Turn 2
		// pre-gate cancellation): Turn 1 (MaxRepairs=1) fails closed twice; Proposal #2 exits
		// semantic_unverified before recordStep (leaving an unmapped assistant seq in Turn 1).
		// Turn 2 cancels inside Provider.Complete (0 Turn 2 proposals). Cross-run pairing MUST NOT
		// erase Turn 1's proven failed counterexample / L2 conflict!
		wsMaxRep := t.TempDir()
		mrFiles := buggyFiles()
		mrFiles["test_reconcile.py"] = "import sys\nsys.dont_write_bytecode = True\n" + mrFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsMaxRep, mrFiles)
		initP3GitRepo(t, wsMaxRep)
		if err := os.WriteFile(filepath.Join(wsMaxRep, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E write checks config: %v", err)
		}
		mrXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(mrXDG); rErr == nil {
			mrXDG = resolved
		}
		mrLCDir := filepath.Join(mrXDG, "lumencortex")
		if err := os.MkdirAll(mrLCDir, 0o755); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E mkdir xdg: %v", err)
		}
		mrGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsMaxRep},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(mrLCDir, config.FileName), mrGlobalCfg, 0o644); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", mrXDG)
		mrStateDir := t.TempDir()
		var cancelMRTurn2 context.CancelFunc
		mrProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "mr1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "mr2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "mr3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg = total_fee // legs\n    # still broken\n    return [per_leg for _ in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Turn 1 Proposal #1: reconcile fails closed (attempt 1, recordStep runs)."}},
				{Message: protocol.Message{Content: "Turn 1 Proposal #2: reconcile fails closed (MaxRepairs=1 exhausted -> semantic_unverified before recordStep)."}},
				{Message: protocol.Message{Content: "Turn 2 pre-gate cancelled during Complete; must never be committed."}},
			},
			onRequest: func(callIdx int, _ protocol.ProviderRequest) {
				if callIdx == 5 && cancelMRTurn2 != nil {
					cancelMRTurn2()
				}
			},
		}
		mrEng, err := runtime.Open(runtime.Options{
			Workspace: wsMaxRep,
			RepoDir:   mrStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return mrProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E runtime.Open: %v", err)
		}
		mrCheckState, err := mrEng.CheckApprovalState(ctx)
		if err != nil || len(mrCheckState.Checks) == 0 {
			mrEng.Close()
			t.Fatalf("Carbon R17-P1-1 Part E CheckApprovalState: err=%v checks=%d", err, len(mrCheckState.Checks))
		}
		if _, err := mrEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  mrCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-carbon-r17-max-repairs",
		}); err != nil {
			mrEng.Close()
			t.Fatalf("Carbon R17-P1-1 Part E ApproveChecks: %v", err)
		}
		mrHandle, err := mrEng.NewSession(ctx, runtime.SessionOptions{Goal: "Carbon R17-P1-1 Part E MaxRepairs exhaustion + Turn 2 pre-gate cancel preserves counterexample"})
		if err != nil {
			mrEng.Close()
			t.Fatalf("Carbon R17-P1-1 Part E NewSession: %v", err)
		}
		if _, err := mrEng.RunAgent(ctx, mrHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 10,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      1,
			},
		}); err == nil {
			mrEng.Close()
			t.Fatalf("Carbon R17-P1-1 Part E expected Turn 1 semantic_unverified error, got nil")
		}
		time.Sleep(5 * time.Millisecond)
		mrTurn2Ctx, mrTurn2Cancel := context.WithCancel(ctx)
		cancelMRTurn2 = mrTurn2Cancel
		if _, err := mrEng.RunAgent(mrTurn2Ctx, mrHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Follow-up cancelled before gate.",
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      1,
			},
		}); err == nil || !errors.Is(err, context.Canceled) {
			mrTurn2Cancel()
			mrEng.Close()
			t.Fatalf("Carbon R17-P1-1 Part E expected Turn 2 context.Canceled, got: %v", err)
		}
		mrTurn2Cancel()
		mrDB := filepath.Join(mrEng.StateInfo().Path, "lumencortex.db")
		mrEng.Close()
		mrRecs, err := eca.LoadPublicSessionRecordsFromSQLite(mrDB, false)
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E load mrDB: %v", err)
		}
		var mrRec *eca.PublicSessionRecord
		for _, r := range mrRecs {
			if r.Session != nil && r.Session.ID == mrHandle.ID {
				mrRec = r
				break
			}
		}
		if mrRec == nil {
			t.Fatalf("Carbon R17-P1-1 Part E missing session %s", mrHandle.ID)
		}
		sessionDBs[mrHandle.ID] = mrDB
		clonedSchemaMR := *artifact.Precedent.Schema
		clonedArtMR := *artifact
		clonedArtMR.Precedent.Schema = &clonedSchemaMR
		clonedArtMR.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		mrOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtMR, mrRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_carbon_r17_max_repairs_cross_run",
			DistinguishingContext: "max_repairs_exhaustion_plus_turn2_pregate_cancel_preserves_fail",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtMR),
		})
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part E replication err: %v", err)
		}
		if !mrOut.FailureMatched || !mrOut.ProbeMatched || !mrOut.RepairAttempted ||
			mrOut.VerdictStatus != "failed" || mrOut.VerifiedSuccess ||
			!mrOut.CounterexampleRecorded || !mrOut.L2ConflictItemAdded {
			t.Fatalf("Carbon R17-P1-1 Part E regression: Turn 1 MaxRepairs exhaustion + Turn 2 pre-gate cancel MUST preserve failed counterexample and L2 conflict: %+v", mrOut)
		}

		// Carbon R17-P1-1 Part F (Reproducer B — 3-turn cross-run pairing on passed path):
		// Turn 1 passes semantic gate; Turn 2 cancels in Provider.Complete (0 proposals);
		// Turn 3 returns truncated FinishLength reply (output_limit exit before recordStep).
		// Turn 3's unmapped output_limit reply MUST NEVER pair with Turn 2's cancelled event!
		ws3T := t.TempDir()
		t3Files := buggyFiles()
		t3Files["test_reconcile.py"] = "import sys\nsys.dont_write_bytecode = True\n" + t3Files["test_reconcile.py"]
		writeFixtureFiles(t, ws3T, t3Files)
		initP3GitRepo(t, ws3T)
		if err := os.WriteFile(filepath.Join(ws3T, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F write checks config: %v", err)
		}
		t3XDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(t3XDG); rErr == nil {
			t3XDG = resolved
		}
		t3LCDir := filepath.Join(t3XDG, "lumencortex")
		if err := os.MkdirAll(t3LCDir, 0o755); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F mkdir xdg: %v", err)
		}
		t3GlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{ws3T},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(t3LCDir, config.FileName), t3GlobalCfg, 0o644); err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", t3XDG)
		t3StateDir := t.TempDir()
		var cancelT3Turn2 context.CancelFunc
		t3Turn2Called := false
		t3Prov := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t31", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t32", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t33", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t34", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{FinishReason: protocol.FinishLength, Message: protocol.Message{Content: "Turn 3 truncated follow-up hitting output_limit before recordStep."}},
			},
			onRequest: func(callIdx int, _ protocol.ProviderRequest) {
				if callIdx == 5 && !t3Turn2Called && cancelT3Turn2 != nil {
					t3Turn2Called = true
					cancelT3Turn2()
				}
			},
		}
		t3Eng, err := runtime.Open(runtime.Options{
			Workspace: ws3T,
			RepoDir:   t3StateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return t3Prov, nil
			},
		})
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F runtime.Open: %v", err)
		}
		t3CheckState, err := t3Eng.CheckApprovalState(ctx)
		if err != nil || len(t3CheckState.Checks) == 0 {
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F CheckApprovalState: err=%v checks=%d", err, len(t3CheckState.Checks))
		}
		if _, err := t3Eng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  t3CheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-carbon-r17-3turn-output-limit",
		}); err != nil {
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F ApproveChecks: %v", err)
		}
		t3Handle, err := t3Eng.NewSession(ctx, runtime.SessionOptions{Goal: "Carbon R17-P1-1 Part F 3-turn cancel + FinishLength preserves Turn 1 pass"})
		if err != nil {
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F NewSession: %v", err)
		}
		if _, err := t3Eng.RunAgent(ctx, t3Handle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F Turn 1 pass err: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		t3Turn2Ctx, t3Turn2Cancel := context.WithCancel(ctx)
		cancelT3Turn2 = t3Turn2Cancel
		if _, err := t3Eng.RunAgent(t3Turn2Ctx, t3Handle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Turn 2 cancelled before gate.",
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err == nil || !errors.Is(err, context.Canceled) {
			t3Turn2Cancel()
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F expected Turn 2 context.Canceled, got: %v", err)
		}
		t3Turn2Cancel()
		time.Sleep(5 * time.Millisecond)
		if _, err := t3Eng.RunAgent(ctx, t3Handle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Input:    "Turn 3 truncated reply hitting output_limit.",
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err == nil {
			t3Eng.Close()
			t.Fatalf("Carbon R17-P1-1 Part F expected Turn 3 output_limit error, got nil")
		}
		t3DB := filepath.Join(t3Eng.StateInfo().Path, "lumencortex.db")
		t3Eng.Close()
		t3Recs, err := eca.LoadPublicSessionRecordsFromSQLite(t3DB, false)
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F load t3DB: %v", err)
		}
		var t3Rec *eca.PublicSessionRecord
		for _, r := range t3Recs {
			if r.Session != nil && r.Session.ID == t3Handle.ID {
				t3Rec = r
				break
			}
		}
		if t3Rec == nil {
			t.Fatalf("Carbon R17-P1-1 Part F missing session %s", t3Handle.ID)
		}
		sessionDBs[t3Handle.ID] = t3DB
		clonedSchemaT3 := *artifact.Precedent.Schema
		clonedArtT3 := *artifact
		clonedArtT3.Precedent.Schema = &clonedSchemaT3
		clonedArtT3.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		t3Out, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtT3, t3Rec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_carbon_r17_3turn_output_limit",
			DistinguishingContext: "turn2_pregate_cancel_plus_turn3_output_limit_preserves_pass",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtT3),
		})
		if err != nil {
			t.Fatalf("Carbon R17-P1-1 Part F replication err: %v", err)
		}
		if t3Out.VerdictStatus != "passed" || !t3Out.VerifiedSuccess || t3Out.LifecycleAfter != eca.SchemaValidated {
			t.Fatalf("Carbon R17-P1-1 Part F regression: Turn 2 pre-gate cancel + Turn 3 FinishLength output_limit MUST preserve Turn 1's valid pass: %+v", t3Out)
		}

		// Owner-approved fail-closed boundary Part G (Sol R18 P1): Under unmodified Core (strict
		// 0-Core-edits Phase 3 scope; Core's journalPayloadStrings strips string `error` from
		// runtime_events and emits no durable checks.gate_entered event prior to check #1 finishing),
		// when Turn 2 commits a text-only completion proposal and a non-safety AfterModelCall hook
		// is cancelled while waiting (no durable BeforeDelivery pause or hook deny), Turn 2 exits
		// with same-run cancelled and ReplicateLearnedPrecedent deliberately fails closed to
		// "unknown" (zero false promotions, zero false counterexamples) until a future Core PR adds
		// a durable (run_id, step) checks.gate_entered event.
		wsHookCancel := t.TempDir()
		hcFiles := buggyFiles()
		hcFiles["test_reconcile.py"] = "import sys\nsys.dont_write_bytecode = True\n" + hcFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsHookCancel, hcFiles)
		initP3GitRepo(t, wsHookCancel)
		if err := os.WriteFile(filepath.Join(wsHookCancel, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("Part G write checks config: %v", err)
		}
		hcXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(hcXDG); rErr == nil {
			hcXDG = resolved
		}
		hcLCDir := filepath.Join(hcXDG, "lumencortex")
		if err := os.MkdirAll(hcLCDir, 0o755); err != nil {
			t.Fatalf("Part G mkdir xdg: %v", err)
		}
		hcGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsHookCancel},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(hcLCDir, config.FileName), hcGlobalCfg, 0o644); err != nil {
			t.Fatalf("Part G write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", hcXDG)
		hcStateDir := t.TempDir()
		hcProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "hc1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "hc2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "hc3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "hc4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Fixed fee conservation; Turn 1 completion gate passes."}},
				{Message: protocol.Message{Content: "Turn 2 reply committed before AfterModelCall hook waits for cancellation."}},
			},
		}
		hcEng, err := runtime.Open(runtime.Options{
			Workspace: wsHookCancel,
			RepoDir:   hcStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return hcProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Part G runtime.Open: %v", err)
		}
		hcCheckState, err := hcEng.CheckApprovalState(ctx)
		if err != nil || len(hcCheckState.Checks) == 0 {
			hcEng.Close()
			t.Fatalf("Part G CheckApprovalState: err=%v checks=%d", err, len(hcCheckState.Checks))
		}
		if _, err := hcEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  hcCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-part-g-after-model-hook-fail-closed",
		}); err != nil {
			hcEng.Close()
			t.Fatalf("Part G ApproveChecks: %v", err)
		}
		hcHandle, err := hcEng.NewSession(ctx, runtime.SessionOptions{Goal: "Part G non-safety AfterModelCall hook cancel fails closed under unmodified Core"})
		if err != nil {
			hcEng.Close()
			t.Fatalf("Part G NewSession: %v", err)
		}
		if _, err := hcEng.RunAgent(ctx, hcHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			hcEng.Close()
			t.Fatalf("Part G Turn 1 pass err: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		hookEntered := make(chan struct{}, 1)
		if err := hcEng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "wait-after-model-cancel",
			events: []runtime.LifecycleEvent{runtime.LifecycleAfterModelCall},
			fn: func(hookCtx context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				select {
				case hookEntered <- struct{}{}:
				default:
				}
				<-hookCtx.Done()
				return runtime.LifecycleResult{Decision: runtime.HookContinue}, hookCtx.Err()
			},
		}); err != nil {
			hcEng.Close()
			t.Fatalf("Part G RegisterLifecycleHook: %v", err)
		}
		hcTurn2Ctx, hcTurn2Cancel := context.WithCancel(ctx)
		hcDone := make(chan error, 1)
		go func() {
			_, runErr := hcEng.RunAgent(hcTurn2Ctx, hcHandle.ID, runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
				Input:    "Cancel while waiting inside non-safety AfterModelCall hook.",
				Verification: &runtime.VerificationOptions{
					RequireSemantic: true,
					MaxRepairs:      2,
				},
			})
			hcDone <- runErr
		}()
		select {
		case <-hookEntered:
		case err := <-hcDone:
			hcTurn2Cancel()
			hcEng.Close()
			t.Fatalf("Part G Turn 2 exited before AfterModelCall hook entered: %v", err)
		case <-time.After(10 * time.Second):
			hcTurn2Cancel()
			<-hcDone
			hcEng.Close()
			t.Fatalf("Part G timed out waiting for AfterModelCall hook")
		}
		hcTurn2Cancel()
		hcTurn2Err := <-hcDone
		hcDB := filepath.Join(hcEng.StateInfo().Path, "lumencortex.db")
		hcEng.Close()
		if hcTurn2Err == nil || !errors.Is(hcTurn2Err, context.Canceled) {
			t.Fatalf("Part G expected context.Canceled on Turn 2 hook wait, got: %v", hcTurn2Err)
		}
		hcRecs, err := eca.LoadPublicSessionRecordsFromSQLite(hcDB, false)
		if err != nil {
			t.Fatalf("Part G load hcDB: %v", err)
		}
		var hcRec *eca.PublicSessionRecord
		for _, r := range hcRecs {
			if r.Session != nil && r.Session.ID == hcHandle.ID {
				hcRec = r
				break
			}
		}
		if hcRec == nil {
			t.Fatalf("Part G missing session %s", hcHandle.ID)
		}
		sessionDBs[hcHandle.ID] = hcDB
		clonedSchemaHC := *artifact.Precedent.Schema
		clonedArtHC := *artifact
		clonedArtHC.Precedent.Schema = &clonedSchemaHC
		clonedArtHC.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		hcOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtHC, hcRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_part_g_after_model_hook_cancel_fail_closed",
			DistinguishingContext: "after_model_hook_cancel_fails_closed_under_unmodified_core",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtHC),
		})
		if err != nil {
			t.Fatalf("Part G replication err: %v", err)
		}
		// CORE-ACI-03 Part G (Sol R18 P1 upgraded + legacy DB backward-compatibility control):
		// Under live Core with CORE-ACI-03 durable `checks.gate_entered`, Turn 1 emitted
		// `checks.gate_entered` and passed, while Turn 2 cancelled inside AfterModelCall BEFORE
		// entering the gate (zero `checks.gate_entered` for Turn 2), so ReplicateLearnedPrecedent
		// accurately distinguishes State (1) "not entered gate" and preserves Turn 1's valid pass.
		// Immediately below, a cloned legacy pre-CORE-ACI-03 DB (with `checks.gate_entered` removed)
		// MUST STILL fail closed to "unknown" (zero false promotions, zero false counterexamples).
		if !hcOut.FailureMatched || !hcOut.ProbeMatched || !hcOut.RepairAttempted ||
			hcOut.VerdictStatus != "passed" || !hcOut.VerifiedSuccess ||
			hcOut.CounterexampleRecorded || hcOut.L2ConflictItemAdded ||
			hcOut.LifecycleAfter != eca.SchemaValidated {
			t.Fatalf("Part G CORE-ACI-03 live Core: Turn 2 pre-gate AfterModelCall cancel (never emitted checks.gate_entered) MUST preserve Turn 1's valid pass: %+v", hcOut)
		}
		// Cloned legacy pre-CORE-ACI-03 DB control (no checks.gate_entered rows): MUST preserve
		// Phase 3 conservative fail-closed UNKNOWN semantics.
		legacyDB := filepath.Join(t.TempDir(), "legacy-pre-core-aci-03.db")
		rawHCDB, err := os.ReadFile(hcDB)
		if err != nil {
			t.Fatalf("Part G legacy clone read hcDB: %v", err)
		}
		if err := os.WriteFile(legacyDB, rawHCDB, 0o600); err != nil {
			t.Fatalf("Part G legacy clone write legacyDB: %v", err)
		}
		legSQL, err := sql.Open("sqlite3", legacyDB)
		if err != nil {
			t.Fatalf("Part G legacy open sqlite: %v", err)
		}
		if _, err := legSQL.Exec(`DELETE FROM runtime_events WHERE type = 'checks.gate_entered'`); err != nil {
			legSQL.Close()
			t.Fatalf("Part G legacy delete runtime_events checks.gate_entered: %v", err)
		}
		if _, err := legSQL.Exec(`DELETE FROM journal WHERE event = 'checks.gate_entered'`); err != nil {
			legSQL.Close()
			t.Fatalf("Part G legacy delete journal checks.gate_entered: %v", err)
		}
		// CORE-ACI-03 positive pre-gate evidence is also CORE-ACI-03 telemetry: a legacy pre-fix DB
		// has neither the gate-entry rows nor the positive `checks.pre_gate_interrupted` record, so
		// strip the latter too (runtime_events is the production read path; the journal copy is
		// removed for symmetry).
		if _, err := legSQL.Exec(`DELETE FROM runtime_events WHERE type = 'checks.pre_gate_interrupted'`); err != nil {
			legSQL.Close()
			t.Fatalf("Part G legacy delete runtime_events checks.pre_gate_interrupted: %v", err)
		}
		if _, err := legSQL.Exec(`DELETE FROM journal WHERE event = 'checks.pre_gate_interrupted'`); err != nil {
			legSQL.Close()
			t.Fatalf("Part G legacy delete journal checks.pre_gate_interrupted: %v", err)
		}
		legSQL.Close()
		legRecs, err := eca.LoadPublicSessionRecordsFromSQLite(legacyDB, false)
		if err != nil {
			t.Fatalf("Part G load legacyDB: %v", err)
		}
		var legRec *eca.PublicSessionRecord
		for _, r := range legRecs {
			if r.Session != nil && r.Session.ID == hcHandle.ID {
				legRec = r
				break
			}
		}
		if legRec == nil {
			t.Fatalf("Part G legacy clone missing session %s", hcHandle.ID)
		}
		sessionDBs[hcHandle.ID] = legacyDB
		clonedSchemaLeg := *artifact.Precedent.Schema
		clonedArtLeg := *artifact
		clonedArtLeg.Precedent.Schema = &clonedSchemaLeg
		clonedArtLeg.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		legOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtLeg, legRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_part_g_legacy_pre_core_aci_03_fail_closed",
			DistinguishingContext: "legacy_db_without_gate_entered_fails_closed_unknown",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtLeg),
		})
		if err != nil {
			t.Fatalf("Part G legacy replication err: %v", err)
		}
		if !legOut.FailureMatched || !legOut.ProbeMatched || !legOut.RepairAttempted ||
			legOut.VerdictStatus != "unknown" || legOut.VerifiedSuccess ||
			legOut.CounterexampleRecorded || legOut.L2ConflictItemAdded ||
			legOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Part G legacy pre-CORE-ACI-03 DB control: missing checks.gate_entered MUST conservatively fail closed to unknown: %+v", legOut)
		}
		sessionDBs[hcHandle.ID] = hcDB

		// Sol R15 P1-1 regression (exact-command obligation: a later non-closed episode containing
		// ONLY an unrelated check with episode_status='scope_changed' MUST NOT erase an exact-command
		// closed failure on `reconcile`!):
		wsUnrelCmd := t.TempDir()
		writeFixtureFiles(t, wsUnrelCmd, revFiles)
		initP3GitRepo(t, wsUnrelCmd)
		if err := os.WriteFile(filepath.Join(wsUnrelCmd, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"test","command":"python3 test_reconcile.py"}}}`), 0o644); err != nil {
			t.Fatalf("Sol R15 P1-1 write checks config: %v", err)
		}
		unrelCmdXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(unrelCmdXDG); rErr == nil {
			unrelCmdXDG = resolved
		}
		unrelCmdLCDir := filepath.Join(unrelCmdXDG, "lumencortex")
		if err := os.MkdirAll(unrelCmdLCDir, 0o755); err != nil {
			t.Fatalf("Sol R15 P1-1 mkdir xdg: %v", err)
		}
		unrelCmdGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsUnrelCmd},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(unrelCmdLCDir, config.FileName), unrelCmdGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R15 P1-1 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", unrelCmdXDG)
		unrelCmdStateDir := t.TempDir()
		unrelCmdProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uc1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uc2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uc3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Applied repair; awaiting exact-command Step A failure."}},
			},
		}
		unrelCmdEng, err := runtime.Open(runtime.Options{
			Workspace: wsUnrelCmd,
			RepoDir:   unrelCmdStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return unrelCmdProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R15 P1-1 runtime.Open: %v", err)
		}
		unrelCmdCheckState, err := unrelCmdEng.CheckApprovalState(ctx)
		if err != nil || len(unrelCmdCheckState.Checks) == 0 {
			unrelCmdEng.Close()
			t.Fatalf("Sol R15 P1-1 CheckApprovalState: err=%v checks=%d", err, len(unrelCmdCheckState.Checks))
		}
		if _, err := unrelCmdEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  unrelCmdCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r15-p1-1",
		}); err != nil {
			unrelCmdEng.Close()
			t.Fatalf("Sol R15 P1-1 ApproveChecks: %v", err)
		}
		unrelCmdHandle, err := unrelCmdEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R15 P1-1 unrelated scope_changed episode preserves exact-command counterexample"})
		if err != nil {
			unrelCmdEng.Close()
			t.Fatalf("Sol R15 P1-1 NewSession: %v", err)
		}
		if _, err := unrelCmdEng.RunAgent(ctx, unrelCmdHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			unrelCmdEng.Close()
			t.Fatalf("Sol R15 P1-1 expected Turn 1 to fail closed completion gate")
		}
		unrelCmdDB := filepath.Join(unrelCmdEng.StateInfo().Path, "lumencortex.db")
		unrelCmdEng.Close()
		rawUnrelCmdDB, err := sql.Open("sqlite3", unrelCmdDB)
		if err != nil {
			t.Fatalf("Sol R15 P1-1 open unrelCmdDB: %v", err)
		}
		var maxUnrelCmdSeq int64
		if err := rawUnrelCmdDB.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM eval_results WHERE session_id = ?`, unrelCmdHandle.ID).Scan(&maxUnrelCmdSeq); err != nil {
			rawUnrelCmdDB.Close()
			t.Fatalf("Sol R15 P1-1 max seq: %v", err)
		}
		laterCmdAt := time.Now().UTC().Add(10 * time.Millisecond).Format(time.RFC3339Nano)
		if _, err := rawUnrelCmdDB.Exec(`INSERT INTO eval_results(session_id, seq, work_unit_id, check_id, kind, status, provenance, fingerprint, artifacts_json, at, episode_id, episode_status) VALUES (?, ?, NULL, 'unrelated_slow_check', 'test', 'error', 'runtime', 'fp-unrelated-scope-changed', '[]', ?, 'ep-unrelated-scope-changed', 'scope_changed')`,
			unrelCmdHandle.ID, maxUnrelCmdSeq+10, laterCmdAt); err != nil {
			rawUnrelCmdDB.Close()
			t.Fatalf("Sol R15 P1-1 insert unrelated scope_changed row: %v", err)
		}
		rawUnrelCmdDB.Close()
		unrelCmdRecs, err := eca.LoadPublicSessionRecordsFromSQLite(unrelCmdDB, false)
		if err != nil {
			t.Fatalf("Sol R15 P1-1 load unrelCmdDB: %v", err)
		}
		var unrelCmdRec *eca.PublicSessionRecord
		for _, r := range unrelCmdRecs {
			if r.Session != nil && r.Session.ID == unrelCmdHandle.ID {
				unrelCmdRec = r
				break
			}
		}
		if unrelCmdRec == nil {
			t.Fatalf("Sol R15 P1-1 missing session %s", unrelCmdHandle.ID)
		}
		sessionDBs[unrelCmdHandle.ID] = unrelCmdDB
		clonedSchemaUnrelCmd := *artifact.Precedent.Schema
		clonedArtUnrelCmd := *artifact
		clonedArtUnrelCmd.Precedent.Schema = &clonedSchemaUnrelCmd
		clonedArtUnrelCmd.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		unrelCmdOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtUnrelCmd, unrelCmdRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r15_p1_1_unrelated_scope_changed",
			DistinguishingContext: "exact_command_failure_preserved_despite_unrelated_scope_changed",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtUnrelCmd),
		})
		if err != nil {
			t.Fatalf("Sol R15 P1-1 replication err: %v", err)
		}
		if !unrelCmdOut.FailureMatched || !unrelCmdOut.ProbeMatched || !unrelCmdOut.RepairAttempted ||
			unrelCmdOut.VerdictStatus != "failed" || !unrelCmdOut.CounterexampleRecorded || !unrelCmdOut.L2ConflictItemAdded ||
			unrelCmdOut.LifecycleAfter != eca.SchemaNeedsRevision {
			t.Fatalf("Sol R15 P1-1 regression: unrelated non-closed (scope_changed) episode MUST NOT erase an exact-command counterexample bound to reconcile: %+v", unrelCmdOut)
		}

		// Sol R14 P1-3 & Sol R15 P2-3 true commandless regression (both OriginFailureCommand=="" AND
		// replication failure comes from read_file rather than bash, so repFailCmd=="" and execution
		// genuinely enters inspectCurrentGateAttemptEvalRows + boundChecksSupersededInEvalResults!):
		// Neither a later closed nor a later scope_changed episode containing ONLY an unrelated
		// timed-out check (`unrelated_slow_check`) may erase a valid commandless counterexample bound
		// to `reconcile`.
		wsUnrel := t.TempDir()
		writeFixtureFiles(t, wsUnrel, revFiles)
		initP3GitRepo(t, wsUnrel)
		if err := os.WriteFile(filepath.Join(wsUnrel, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"test","command":"python3 test_reconcile.py"}}}`), 0o644); err != nil {
			t.Fatalf("Sol R14 P1-3 write checks config: %v", err)
		}
		unrelXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(unrelXDG); rErr == nil {
			unrelXDG = resolved
		}
		unrelLCDir := filepath.Join(unrelXDG, "lumencortex")
		if err := os.MkdirAll(unrelLCDir, 0o755); err != nil {
			t.Fatalf("Sol R14 P1-3 mkdir xdg: %v", err)
		}
		unrelGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsUnrel},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(unrelLCDir, config.FileName), unrelGlobalCfg, 0o644); err != nil {
			t.Fatalf("Sol R14 P1-3 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", unrelXDG)
		unrelStateDir := t.TempDir()
		unrelProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				// Failed read_file (zero shell commands!) ensures repFailCmd == "" so both command
				// sources are empty and the true commandless path executes (Sol R15 P2-3).
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ur1", Name: "read_file", Arguments: json.RawMessage(`{"path":"ReconciliationDriftError_missing.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ur2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ur3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{Content: "Applied repair; awaiting Step A commandless failure."}},
			},
		}
		unrelEng, err := runtime.Open(runtime.Options{
			Workspace: wsUnrel,
			RepoDir:   unrelStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return unrelProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R14 P1-3 runtime.Open: %v", err)
		}
		unrelCheckState, err := unrelEng.CheckApprovalState(ctx)
		if err != nil || len(unrelCheckState.Checks) == 0 {
			unrelEng.Close()
			t.Fatalf("Sol R14 P1-3 CheckApprovalState: err=%v checks=%d", err, len(unrelCheckState.Checks))
		}
		if _, err := unrelEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  unrelCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-sol-r14-p1-3",
		}); err != nil {
			unrelEng.Close()
			t.Fatalf("Sol R14 P1-3 ApproveChecks: %v", err)
		}
		unrelHandle, err := unrelEng.NewSession(ctx, runtime.SessionOptions{Goal: "Sol R14 P1-3 unrelated timeout episode preserves commandless counterexample"})
		if err != nil {
			unrelEng.Close()
			t.Fatalf("Sol R14 P1-3 NewSession: %v", err)
		}
		if _, err := unrelEng.RunAgent(ctx, unrelHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				MaxRepairs: 0,
			},
		}); err == nil {
			unrelEng.Close()
			t.Fatalf("Sol R14 P1-3 expected Turn 1 to fail closed completion gate")
		}
		unrelDB := filepath.Join(unrelEng.StateInfo().Path, "lumencortex.db")
		unrelEng.Close()

		// Append a later closed top-level episode containing ONLY an unrelated timed-out check
		// (`unrelated_slow_check`, status='error', episode_status='closed') after Step A.
		rawUnrelDB, err := sql.Open("sqlite3", unrelDB)
		if err != nil {
			t.Fatalf("Sol R14 P1-3 open unrelDB: %v", err)
		}
		var maxUnrelSeq int64
		if err := rawUnrelDB.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM eval_results WHERE session_id = ?`, unrelHandle.ID).Scan(&maxUnrelSeq); err != nil {
			rawUnrelDB.Close()
			t.Fatalf("Sol R14 P1-3 max seq: %v", err)
		}
		laterAt := time.Now().UTC().Add(10 * time.Millisecond).Format(time.RFC3339Nano)
		if _, err := rawUnrelDB.Exec(`INSERT INTO eval_results(session_id, seq, work_unit_id, check_id, kind, status, provenance, fingerprint, artifacts_json, at, episode_id, episode_status) VALUES (?, ?, NULL, 'unrelated_slow_check', 'test', 'error', 'runtime', 'fp-unrelated-timeout', '[]', ?, 'ep-unrelated-closed', 'closed')`,
			unrelHandle.ID, maxUnrelSeq+10, laterAt); err != nil {
			rawUnrelDB.Close()
			t.Fatalf("Sol R14 P1-3 insert unrelated closed timeout row: %v", err)
		}
		rawUnrelDB.Close()

		unrelRecs, err := eca.LoadPublicSessionRecordsFromSQLite(unrelDB, false)
		if err != nil {
			t.Fatalf("Sol R14 P1-3 load unrelDB: %v", err)
		}
		var unrelRec *eca.PublicSessionRecord
		for _, r := range unrelRecs {
			if r.Session != nil && r.Session.ID == unrelHandle.ID {
				unrelRec = r
				break
			}
		}
		if unrelRec == nil {
			t.Fatalf("Sol R14 P1-3 missing session %s", unrelHandle.ID)
		}
		sessionDBs[unrelHandle.ID] = unrelDB
		clonedSchemaUnrel := *artifact.Precedent.Schema
		clonedArtUnrel := *artifact
		clonedArtUnrel.Precedent.Schema = &clonedSchemaUnrel
		clonedArtUnrel.OriginFailureCommand = "" // true commandless obligation (repFailCmd == "" too)!
		clonedArtUnrel.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		unrelOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtUnrel, unrelRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r14_p1_3_unrelated_timeout",
			DistinguishingContext: "commandless_failure_preserved_despite_unrelated_timeout",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtUnrel),
		})
		if err != nil {
			t.Fatalf("Sol R14 P1-3 replication err: %v", err)
		}
		if !unrelOut.FailureMatched || !unrelOut.ProbeMatched || !unrelOut.RepairAttempted ||
			unrelOut.VerdictStatus != "failed" || !unrelOut.CounterexampleRecorded || !unrelOut.L2ConflictItemAdded ||
			unrelOut.LifecycleAfter != eca.SchemaNeedsRevision {
			t.Fatalf("Sol R14 P1-3 regression: unrelated closed timeout episode MUST NOT erase a valid commandless counterexample bound to reconcile: %+v", unrelOut)
		}
		// Flip the unrelated row to episode_status='scope_changed': commandless counterexample
		// bound to `reconcile` MUST STILL be preserved!
		rawUnrelSCDB, err := sql.Open("sqlite3", unrelDB)
		if err != nil {
			t.Fatalf("Sol R14 P1-3 open unrelDB for scope_changed flip: %v", err)
		}
		if _, err := rawUnrelSCDB.Exec(`UPDATE eval_results SET episode_status = 'scope_changed' WHERE session_id = ? AND check_id = 'unrelated_slow_check'`, unrelHandle.ID); err != nil {
			rawUnrelSCDB.Close()
			t.Fatalf("Sol R14 P1-3 flip unrelated row to scope_changed: %v", err)
		}
		rawUnrelSCDB.Close()
		clonedSchemaUnrelSC := *artifact.Precedent.Schema
		clonedArtUnrelSC := *artifact
		clonedArtUnrelSC.Precedent.Schema = &clonedSchemaUnrelSC
		clonedArtUnrelSC.OriginFailureCommand = ""
		clonedArtUnrelSC.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		unrelSCOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtUnrelSC, unrelRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_sol_r14_p1_3_unrelated_scope_changed_cmdless",
			DistinguishingContext: "commandless_failure_preserved_despite_unrelated_scope_changed",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtUnrelSC),
		})
		if err != nil {
			t.Fatalf("Sol R14 P1-3 scope_changed commandless replication err: %v", err)
		}
		if !unrelSCOut.FailureMatched || !unrelSCOut.ProbeMatched || !unrelSCOut.RepairAttempted ||
			unrelSCOut.VerdictStatus != "failed" || !unrelSCOut.CounterexampleRecorded || !unrelSCOut.L2ConflictItemAdded ||
			unrelSCOut.LifecycleAfter != eca.SchemaNeedsRevision {
			t.Fatalf("Sol R14 P1-3/R15 P2-3 regression: unrelated scope_changed episode MUST NOT erase a valid commandless counterexample bound to reconcile: %+v", unrelSCOut)
		}
	}

	// Sol R3 P1-2 regression: routing a missing/fabricated origin session ID to a valid DB with no
	// fence MUST fail closed (non-existent session row is NOT authorized)!
	missingOriginArt := *artifact
	missingOriginArt.OriginSessionID = "sess_missing_nonexistent_row"
	missingWorld := &eca.RoutedSQLiteSnapshotWorld{
		DBBySession: map[string]string{
			"sess_missing_nonexistent_row": dbPath,
			repRec.Session.ID:              sessionDBs[repRec.Session.ID],
		},
		DefaultDBPath: dbPath,
		Obs:           artifact.ObservedRefs,
		Versions:      artifact.VersionBindings,
	}
	if _, err := eca.ReplicateLearnedPrecedent(ctx, &missingOriginArt, repRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_missing_origin_row",
		RequireIndependent: true,
		SnapshotWorld:      missingWorld,
	}); !errors.Is(err, eca.ErrReplicationProvenanceInvalid) {
		t.Fatalf("Sol R3 P1-2 regression: fabricated/missing origin session routed to valid DB must fail with ErrReplicationProvenanceInvalid, got %v", err)
	}

	// Carbon R3-01 regression A: RoutedSQLiteSnapshotWorld.ValidateExposure MUST reject a fence
	// epoch advance occurring between AcquireSnapshot and ValidateExposure with ErrSnapshotStale!
	{
		epochDBRec, epochDBPath := runSessionTracked(
			buggyFiles(),
			"Session for routed epoch-move test",
			"",
			false,
			[]protocol.ProviderResponse{{Message: protocol.Message{Content: "Done."}}},
		)
		routedEpochWorld := &eca.RoutedSQLiteSnapshotWorld{
			DBBySession: map[string]string{
				originRec.Session.ID:  dbPath,
				epochDBRec.Session.ID: epochDBPath,
			},
			DefaultDBPath: dbPath,
		}
		snapBefore, err := routedEpochWorld.AcquireSnapshot(ctx, eca.SnapshotKeys{
			Sessions: []string{originRec.Session.ID, epochDBRec.Session.ID},
		})
		if err != nil {
			t.Fatalf("Carbon R3-01 A AcquireSnapshot: %v", err)
		}
		// Advance source_fences.epoch in epochDBPath by inserting an unrelated fence row.
		rawDB, err := sql.Open("sqlite3", epochDBPath)
		if err != nil {
			t.Fatalf("open epochDB: %v", err)
		}
		if _, err := rawDB.Exec(`INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at) VALUES('session', 'sess_other_epoch_bump', 99, 'test_bump', 'active', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`); err != nil {
			rawDB.Close()
			t.Fatalf("bump source_fences.epoch: %v", err)
		}
		rawDB.Close()
		if err := routedEpochWorld.ValidateExposure(ctx, snapBefore.Revision, []string{originRec.Session.ID, epochDBRec.Session.ID}); !errors.Is(err, eca.ErrSnapshotStale) {
			t.Fatalf("Carbon R3-01 A regression: fence epoch advance between AcquireSnapshot and ValidateExposure must fail with ErrSnapshotStale, got %v", err)
		}
	}

	// Carbon R3-01 regression B: 3-DB multi-hop transitive privacy fence (db1: origin_sess,
	// db2: rep_sess -> mid_sess, db3: mid_sess -> fenced_root_sess + source_fences(fenced_root_sess))
	// MUST be caught across all configured DBs and fail closed with ErrReplicationProvenanceInvalid!
	{
		hop2Rec, hop2DB := runSessionTracked(
			buggyFiles(),
			"Hop 2 replication session derived from mid_sess in db3",
			"python3 test_reconcile.py",
			true,
			[]protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "h2_1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "h2_2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "h2_3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "h2_4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Done."}},
			},
		)
		midRec, db3Path := runSessionTracked(
			buggyFiles(),
			"Hop 3 mid session in db3",
			"",
			false,
			[]protocol.ProviderResponse{{Message: protocol.Message{Content: "Mid."}}},
		)
		fencedRootID := "sess_fenced_root_db3"
		// Create a real session row for fencedRootID inside db3 so pre-fence snapshot succeeds
		// and post-fence rejection is proven to come from the 3-DB transitive fence (not missing row).
		st3, err := session.Open(filepath.Dir(db3Path))
		if err != nil {
			t.Fatalf("session.Open(db3): %v", err)
		}
		if err := st3.Create(ctx, session.Session{ID: fencedRootID, Goal: "Root session in db3"}); err != nil {
			st3.Close()
			t.Fatalf("create fencedRootID in db3: %v", err)
		}
		st3.Close()
		// Wire db2: hop2Rec -> midRec
		d2, err := sql.Open("sqlite3", hop2DB)
		if err != nil {
			t.Fatalf("open hop2DB: %v", err)
		}
		if _, err := d2.Exec(`INSERT INTO derived_origins(session_id, kind, target_ref, source_kind, source_ref, origin_class, lineage_complete, created_at, updated_at) VALUES(?, 'artifact', 'ctx:1', 'session', ?, 'agent_generated', 1, '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`, hop2Rec.Session.ID, midRec.Session.ID); err != nil {
			d2.Close()
			t.Fatalf("insert db2 derived_origins: %v", err)
		}
		d2.Close()
		// Wire db3: midRec -> fencedRootID (un-fenced first!)
		d3, err := sql.Open("sqlite3", db3Path)
		if err != nil {
			t.Fatalf("open db3: %v", err)
		}
		if _, err := d3.Exec(`INSERT INTO derived_origins(session_id, kind, target_ref, source_kind, source_ref, origin_class, lineage_complete, created_at, updated_at) VALUES(?, 'artifact', 'ctx:2', 'session', ?, 'agent_generated', 1, '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`, midRec.Session.ID, fencedRootID); err != nil {
			d3.Close()
			t.Fatalf("insert db3 derived_origins: %v", err)
		}
		d3.Close()

		threeDBWorld := &eca.RoutedSQLiteSnapshotWorld{
			DBBySession: map[string]string{
				originRec.Session.ID: dbPath,
				hop2Rec.Session.ID:   hop2DB,
				midRec.Session.ID:    db3Path,
				fencedRootID:         db3Path,
			},
			DefaultDBPath: dbPath,
			Obs:           artifact.ObservedRefs,
			Versions:      artifact.VersionBindings,
		}
		// Pre-fence: 3-DB transitive closure exists and is unfenced -> AcquireSnapshot MUST succeed.
		if _, err := threeDBWorld.AcquireSnapshot(ctx, eca.SnapshotKeys{
			Sessions: []string{originRec.Session.ID, hop2Rec.Session.ID},
		}); err != nil {
			t.Fatalf("Carbon R3-01 B setup: pre-fence 3-DB transitive AcquireSnapshot should succeed, got %v", err)
		}
		// Now fence fencedRootID in db3 via real Core BeginPrivacyDeletion.
		st3Fence, err := session.Open(filepath.Dir(db3Path))
		if err != nil {
			t.Fatalf("session.Open(db3) for fence: %v", err)
		}
		if _, _, err := st3Fence.BeginPrivacyDeletion(ctx, []string{fencedRootID}); err != nil {
			st3Fence.Close()
			t.Fatalf("BeginPrivacyDeletion(fencedRootID): %v", err)
		}
		st3Fence.Close()
		// Post-fence: even though only [originRec, hop2Rec] are passed as keys, the 3-DB transitive
		// fence (hop2 -> mid -> fencedRoot) MUST populate FencedSessions[fencedRootID], fail
		// ValidateExposure with ErrSnapshotStale, and fail ReplicateLearnedPrecedent with ErrReplicationProvenanceInvalid.
		snapAfterFence, err := threeDBWorld.AcquireSnapshot(ctx, eca.SnapshotKeys{
			Sessions: []string{originRec.Session.ID, hop2Rec.Session.ID},
		})
		if err != nil {
			t.Fatalf("Carbon R3-01 B post-fence AcquireSnapshot: %v", err)
		}
		if !snapAfterFence.FencedSessions[fencedRootID] {
			t.Fatalf("Carbon R3-01 B regression: expected FencedSessions[%s]=true across 3-DB transitive scan, got %+v", fencedRootID, snapAfterFence.FencedSessions)
		}
		if err := threeDBWorld.ValidateExposure(ctx, snapAfterFence.Revision, []string{originRec.Session.ID, hop2Rec.Session.ID}); !errors.Is(err, eca.ErrSnapshotStale) {
			t.Fatalf("Carbon R3-01 B regression: post-fence 3-DB ValidateExposure must fail with ErrSnapshotStale, got %v", err)
		}
		if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, hop2Rec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_3db_transitive_fenced",
			RequireIndependent: true,
			SnapshotWorld:      threeDBWorld,
		}); !errors.Is(err, eca.ErrReplicationProvenanceInvalid) {
			t.Fatalf("Carbon R3-01 B regression: 3-DB transitive fence hop2->mid->fenced_root must fail with ErrReplicationProvenanceInvalid, got %v", err)
		}
	}

	// Sol R4 P1-2 regression: adding a Core session_relations edge (rep -> unfenced origin)
	// BETWEEN AcquireSnapshot and ValidateExposure (without modifying source_fences) MUST move
	// the composite routed revision -> ValidateExposure fails with ErrSnapshotStale and
	// ReplicateLearnedPrecedent fails closed with ErrReplicationProvenanceInvalid!
	{
		relRaceRec, relRaceDB := runSessionTracked(
			buggyFiles(),
			"Replication session that gains a session_relations edge mid-validation",
			"python3 test_reconcile.py",
			true,
			[]protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rr1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rr2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rr3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "rr4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Done."}},
			},
		)
		injected := false
		raceWorld := &eca.RoutedSQLiteSnapshotWorld{
			DBBySession: map[string]string{
				originRec.Session.ID:  dbPath,
				relRaceRec.Session.ID: relRaceDB,
			},
			DefaultDBPath: dbPath,
			Obs:           artifact.ObservedRefs,
			Versions:      artifact.VersionBindings,
			OnAfterAcquire: func() {
				if injected {
					return
				}
				injected = true
				rawDB, openErr := sql.Open("sqlite3", relRaceDB)
				if openErr != nil {
					t.Errorf("open relRaceDB: %v", openErr)
					return
				}
				defer rawDB.Close()
				if _, execErr := rawDB.Exec(
					`INSERT INTO session_relations(child_session_id, parent_session_id, kind, created_at, metadata_json) VALUES(?, ?, 'subagent', '2026-12-05T00:00:00Z', '{}')`,
					relRaceRec.Session.ID, originRec.Session.ID,
				); execErr != nil {
					t.Errorf("insert session_relations edge: %v", execErr)
				}
			},
		}
		passCountBefore := artifact.Precedent.VerificationPassCount
		if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, relRaceRec, eca.ReplicationEvidenceRequest{
			LineageRoot:        "lineage_session_relations_race",
			RequireIndependent: true,
			SnapshotWorld:      raceWorld,
		}); !errors.Is(err, eca.ErrReplicationProvenanceInvalid) {
			t.Fatalf("Sol R4 P1-2 regression: session_relations edge inserted between AcquireSnapshot and ValidateExposure must fail with ErrReplicationProvenanceInvalid, got %v", err)
		}
		if artifact.Precedent.VerificationPassCount != passCountBefore {
			t.Fatalf("Sol R4 P1-2 regression: failed replication must NOT mutate artifact pass count")
		}
	}

	// Sol R1 P1-2 regression: repair WITHOUT verification or post-repair failure MUST stay UNKNOWN (neither promote nor emit L2 conflict)!
	unknownVerdictRec, _ := runSessionTracked(
		buggyFiles(),
		"Repair without verification or re-test",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uk1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uk2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "uk3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{Content: "Edited without verification."}},
		},
	)
	ukOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, unknownVerdictRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_unverified_rep",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("unknown-verdict replication returned unexpected err: %v", err)
	}
	if ukOut.VerdictStatus != "unknown" || ukOut.VerifiedSuccess || ukOut.L2ConflictItemAdded || ukOut.CounterexampleRecorded || ukOut.LifecycleAfter != eca.SchemaCandidate {
		t.Fatalf("Sol R1 P1-2 regression: missing verification must stay UNKNOWN without promotion or L2 conflict: %+v", ukOut)
	}

	// Genuine independent verified replication promotes SchemaCandidate -> SchemaValidated (PassCount=2).
	repOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, repRec, eca.ReplicationEvidenceRequest{
		LineageRoot:             "lineage_independent_repo_B",
		RequireIndependent:      true,
		AllowStrategyAfterValid: true,
		SnapshotWorld:           snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("Case 4 ReplicateLearnedPrecedent failed: %v", err)
	}
	if !repOut.FailureMatched || !repOut.ProbeMatched || !repOut.VerifiedSuccess || repOut.VerdictStatus != "passed" ||
		repOut.LifecycleAfter != eca.SchemaValidated || repOut.VerificationPassCount != 2 || !repOut.CrossScopeRevalidated {
		t.Fatalf("Case 4 independent replication must promote to SchemaValidated (PassCount=2, CrossScopeRevalidated=true): %+v", repOut)
	}

	// P1-1 regression: one real Core run performs failure (step 1), read-only probe (step 2), repair
	// (step 3) and a completing proposal that PASSES the approved check (step 4). A Stop hook
	// registered before the run denies that passing completion, and MaxSteps=4 then ends the run.
	// The denied proposal still flushes a VerifyPassed TaskState snapshot, so the pass MUST NOT count
	// unless Core committed completion for that same answered request (session.complete run/seq/version).
	// The clone starts at SchemaCandidate with one qualifying pass so a false promotion is visible.
	t.Run("P1-1_StopDenialThenMaxSteps_NoPromotion", func(t *testing.T) {
		wsDenied := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsDenied); rErr == nil {
			wsDenied = resolved
		}
		deniedFiles := buggyFiles()
		deniedFiles["test_reconcile.py"] = "import sys\nsys.dont_write_bytecode = True\n" + deniedFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsDenied, deniedFiles)
		initP3GitRepo(t, wsDenied)
		if err := os.WriteFile(filepath.Join(wsDenied, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`), 0o644); err != nil {
			t.Fatalf("P1-1 write checks config: %v", err)
		}
		deniedXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(deniedXDG); rErr == nil {
			deniedXDG = resolved
		}
		deniedLCDir := filepath.Join(deniedXDG, "lumencortex")
		if err := os.MkdirAll(deniedLCDir, 0o755); err != nil {
			t.Fatalf("P1-1 mkdir xdg: %v", err)
		}
		deniedGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsDenied},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(deniedLCDir, config.FileName), deniedGlobalCfg, 0o644); err != nil {
			t.Fatalf("P1-1 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", deniedXDG)
		deniedStateDir := t.TempDir()
		deniedProv := &p3ScriptedProvider{model: "scripted", responses: []protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sd1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sd2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sd3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{Content: "Fixed fee remainder distribution; the approved check passes but the Stop hook denies completion."}},
		}}
		deniedEng, err := runtime.Open(runtime.Options{
			Workspace: wsDenied,
			RepoDir:   deniedStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return deniedProv, nil
			},
		})
		if err != nil {
			t.Fatalf("P1-1 runtime.Open: %v", err)
		}
		deniedCheckState, err := deniedEng.CheckApprovalState(ctx)
		if err != nil || len(deniedCheckState.Checks) == 0 {
			deniedEng.Close()
			t.Fatalf("P1-1 CheckApprovalState: err=%v checks=%d", err, len(deniedCheckState.Checks))
		}
		if _, err := deniedEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  deniedCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-p1-1-stop-denied-max-steps",
		}); err != nil {
			deniedEng.Close()
			t.Fatalf("P1-1 ApproveChecks: %v", err)
		}
		deniedHandle, err := deniedEng.NewSession(ctx, runtime.SessionOptions{Goal: "P1-1 Stop denial plus MaxSteps must not promote a prior passing obligation"})
		if err != nil {
			deniedEng.Close()
			t.Fatalf("P1-1 NewSession: %v", err)
		}
		// Register the Stop hook BEFORE the first run: steps 1-3 are the failure/probe/repair, step 4
		// is the completing proposal that passes the approved check, and the denial plus MaxSteps=4
		// end the run without Core ever committing completion for that proposal.
		if err := deniedEng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "p1-1-deny-stop",
			events: []runtime.LifecycleEvent{runtime.LifecycleStop},
			fn: func(_ context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				return runtime.LifecycleResult{Decision: runtime.HookDeny, Feedback: "add release notes before stopping"}, nil
			},
		}); err != nil {
			deniedEng.Close()
			t.Fatalf("P1-1 RegisterLifecycleHook: %v", err)
		}
		_, deniedRunErr := deniedEng.RunAgent(ctx, deniedHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 4,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		})
		deniedDB := filepath.Join(deniedEng.StateInfo().Path, "lumencortex.db")
		if err := deniedEng.Close(); err != nil {
			t.Fatalf("P1-1 Close: %v", err)
		}
		if deniedRunErr == nil {
			t.Fatalf("P1-1 expected the run to end at MaxSteps after the Stop denial")
		}
		rawDenied, err := sql.Open("sqlite3", deniedDB)
		if err != nil {
			t.Fatalf("P1-1 open sqlite: %v", err)
		}
		var deniedRun2 string
		if err := rawDenied.QueryRow(`SELECT COALESCE(current_run_id, '') FROM sessions WHERE id = ?`, deniedHandle.ID).Scan(&deniedRun2); err != nil {
			rawDenied.Close()
			t.Fatalf("P1-1 read current_run_id: %v", err)
		}
		var deniedGateEntries, deniedStopDenials, deniedMaxSteps int
		_ = rawDenied.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'checks.gate_entered'`, deniedHandle.ID, deniedRun2).Scan(&deniedGateEntries)
		_ = rawDenied.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'hook.Stop' AND json_extract(event_json, '$.data.decision') = 'deny'`, deniedHandle.ID, deniedRun2).Scan(&deniedStopDenials)
		_ = rawDenied.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'session.interrupted' AND json_extract(event_json, '$.data.kind') = 'max_steps'`, deniedHandle.ID, deniedRun2).Scan(&deniedMaxSteps)
		rawDenied.Close()
		if deniedRun2 == "" || deniedGateEntries < 1 || deniedStopDenials < 1 || deniedMaxSteps != 1 {
			t.Fatalf("P1-1 setup invariant failed: run=%q gateEntries=%d stopDenials=%d maxSteps=%d", deniedRun2, deniedGateEntries, deniedStopDenials, deniedMaxSteps)
		}
		deniedRecs, err := eca.LoadPublicSessionRecordsFromSQLite(deniedDB, false)
		if err != nil {
			t.Fatalf("P1-1 load sqlite: %v", err)
		}
		var deniedRec *eca.PublicSessionRecord
		for _, r := range deniedRecs {
			if r.Session != nil && r.Session.ID == deniedHandle.ID {
				deniedRec = r
				break
			}
		}
		if deniedRec == nil {
			t.Fatalf("P1-1 missing session %s", deniedHandle.ID)
		}
		sessionDBs[deniedHandle.ID] = deniedDB
		t.Cleanup(func() { delete(sessionDBs, deniedHandle.ID) })
		clonedSchemaDenied := *artifact.Precedent.Schema
		clonedSchemaDenied.State = eca.SchemaCandidate
		clonedArtDenied := *artifact
		clonedArtDenied.Precedent.Schema = &clonedSchemaDenied
		clonedArtDenied.Precedent.VerificationPassCount = 1
		clonedArtDenied.ObservedRefs = make(map[string]bool, len(artifact.ObservedRefs))
		for k, v := range artifact.ObservedRefs {
			clonedArtDenied.ObservedRefs[k] = v
		}
		clonedArtDenied.VersionBindings = make(map[string]string, len(artifact.VersionBindings))
		for k, v := range artifact.VersionBindings {
			clonedArtDenied.VersionBindings[k] = v
		}
		clonedArtDenied.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		deniedOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtDenied, deniedRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_p1_1_stop_denied_max_steps",
			DistinguishingContext: "stop_denied_then_max_steps_must_not_promote",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtDenied),
		})
		if err != nil {
			t.Fatalf("P1-1 replication err: %v", err)
		}
		if !deniedOut.FailureMatched || !deniedOut.ProbeMatched || !deniedOut.RepairAttempted {
			t.Fatalf("P1-1 stages must be reached (failure/probe/repair): %+v", deniedOut)
		}
		if deniedOut.VerdictStatus != "unknown" || deniedOut.VerifiedSuccess ||
			deniedOut.CounterexampleRecorded || deniedOut.L2ConflictItemAdded ||
			deniedOut.VerificationPassCount != 1 ||
			deniedOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("P1-1 regression: a Stop-denied completion followed by MaxSteps MUST NOT promote the passing obligation: %+v", deniedOut)
		}
	})

	// P1-4 regression: after a real passed completion (Turn 1), a Run 2 that entered the completion
	// gate and was cancelled before settling MUST keep the replication UNKNOWN. A cloned DB that
	// preserves llm.complete(gateTelemetry=true) and the cancellation but removes ONLY Run 2's
	// checks.gate_entered rows (runtime_events + journal) MUST still fail closed to UNKNOWN: an
	// unbroken event window is NOT positive proof that the run never entered the gate.
	// The clone starts at SchemaCandidate with one qualifying pass so any false promotion is visible.
	t.Run("P1-4_GateCancelAfterPass_MixedCloneUnknown", func(t *testing.T) {
		wsGateCancel := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsGateCancel); rErr == nil {
			wsGateCancel = resolved
		}
		gcFiles := buggyFiles()
		gcSignalDir := t.TempDir()
		gcArm := filepath.Join(gcSignalDir, "hold_gate")
		gcWaiting := filepath.Join(gcSignalDir, "gate_waiting")
		armPy, _ := json.Marshal(gcArm)
		waitingPy, _ := json.Marshal(gcWaiting)
		gcFiles["test_reconcile.py"] = "import os, sys, time\nsys.dont_write_bytecode = True\n" +
			"if os.path.exists(" + string(armPy) + "):\n" +
			"    with open(" + string(waitingPy) + ", 'w') as f:\n" +
			"        f.write('started')\n" +
			"    time.sleep(30)\n" + gcFiles["test_reconcile.py"]
		writeFixtureFiles(t, wsGateCancel, gcFiles)
		initP3GitRepo(t, wsGateCancel)
		gcCmd := "python3 test_reconcile.py"
		gcCfg, _ := json.Marshal(map[string]any{"checks": map[string]any{
			"reconcile": map[string]any{"kind": "semantic", "command": gcCmd, "required": true, "files": []string{}},
		}})
		if err := os.WriteFile(filepath.Join(wsGateCancel, config.FileName), gcCfg, 0o644); err != nil {
			t.Fatalf("P1-4 write checks config: %v", err)
		}
		gcXDG := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(gcXDG); rErr == nil {
			gcXDG = resolved
		}
		gcLCDir := filepath.Join(gcXDG, "lumencortex")
		if err := os.MkdirAll(gcLCDir, 0o755); err != nil {
			t.Fatalf("P1-4 mkdir xdg: %v", err)
		}
		gcGlobalCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsGateCancel},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(gcLCDir, config.FileName), gcGlobalCfg, 0o644); err != nil {
			t.Fatalf("P1-4 write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", gcXDG)
		gcStateDir := t.TempDir()
		gcProv := &p3ScriptedProvider{model: "scripted", responses: []protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gc1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gc2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "gc3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{Content: "Fixed fee remainder distribution; Turn 1 completion gate passes."}},
			{Message: protocol.Message{Content: "Turn 2 completion proposal cancelled inside the completion gate."}},
		}}
		gcEng, err := runtime.Open(runtime.Options{
			Workspace: wsGateCancel,
			RepoDir:   gcStateDir,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return gcProv, nil
			},
		})
		if err != nil {
			t.Fatalf("P1-4 runtime.Open: %v", err)
		}
		gcCheckState, err := gcEng.CheckApprovalState(ctx)
		if err != nil || len(gcCheckState.Checks) == 0 {
			gcEng.Close()
			t.Fatalf("P1-4 CheckApprovalState: err=%v checks=%d", err, len(gcCheckState.Checks))
		}
		if _, err := gcEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  gcCheckState.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "aci-phase3-p1-4-gate-cancel",
		}); err != nil {
			gcEng.Close()
			t.Fatalf("P1-4 ApproveChecks: %v", err)
		}
		gcHandle, err := gcEng.NewSession(ctx, runtime.SessionOptions{Goal: "P1-4 gate cancel after a passed completion must not resurrect the pass"})
		if err != nil {
			gcEng.Close()
			t.Fatalf("P1-4 NewSession: %v", err)
		}
		if _, err := gcEng.RunAgent(ctx, gcHandle.ID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 8,
			Verification: &runtime.VerificationOptions{
				RequireSemantic: true,
				MaxRepairs:      2,
			},
		}); err != nil {
			gcEng.Close()
			t.Fatalf("P1-4 Turn 1 pass err: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
		// Make the approved check block inside the gate so Run 2 can be cancelled AFTER
		// checks.gate_entered was durably emitted but BEFORE any verdict settles.
		if err := os.WriteFile(gcArm, []byte("1\n"), 0o644); err != nil {
			gcEng.Close()
			t.Fatalf("P1-4 arm cancellation fixture: %v", err)
		}
		gcRunCtx, gcCancel := context.WithCancel(ctx)
		gcDone := make(chan error, 1)
		go func() {
			_, runErr := gcEng.RunAgent(gcRunCtx, gcHandle.ID, runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 2,
				Input:    "Cancel while the approved completion-gate check is still running.",
				Verification: &runtime.VerificationOptions{
					RequireSemantic: true,
					MaxRepairs:      2,
				},
			})
			gcDone <- runErr
		}()
		gcDeadline := time.Now().Add(20 * time.Second)
		for {
			if _, statErr := os.Stat(gcWaiting); statErr == nil {
				break
			}
			if time.Now().After(gcDeadline) {
				gcCancel()
				<-gcDone
				gcEng.Close()
				t.Fatalf("P1-4 timed out waiting for the completion-gate check to start")
			}
			time.Sleep(25 * time.Millisecond)
		}
		gcCancel()
		gcTurn2Err := <-gcDone
		gcDB := filepath.Join(gcEng.StateInfo().Path, "lumencortex.db")
		if err := gcEng.Close(); err != nil {
			t.Fatalf("P1-4 Close: %v", err)
		}
		if gcTurn2Err == nil || !errors.Is(gcTurn2Err, context.Canceled) {
			t.Fatalf("P1-4 expected context.Canceled on Turn 2 gate cancel, got: %v", gcTurn2Err)
		}
		rawGC, err := sql.Open("sqlite3", gcDB)
		if err != nil {
			t.Fatalf("P1-4 open sqlite: %v", err)
		}
		var gcRun2 string
		if err := rawGC.QueryRow(`SELECT COALESCE(current_run_id, '') FROM sessions WHERE id = ?`, gcHandle.ID).Scan(&gcRun2); err != nil {
			rawGC.Close()
			t.Fatalf("P1-4 read current_run_id: %v", err)
		}
		var gcRun2Gate, gcRun2GateJournal, gcRun2LLM, gcRun2Cancel, gcPriorGate int
		_ = rawGC.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'checks.gate_entered'`, gcHandle.ID, gcRun2).Scan(&gcRun2Gate)
		_ = rawGC.QueryRow(`SELECT COUNT(*) FROM journal WHERE event = 'checks.gate_entered' AND json_extract(payload_json, '$.sessionId') = ? AND COALESCE(json_extract(payload_json, '$.runId'), json_extract(payload_json, '$.data.runId')) = ?`, gcHandle.ID, gcRun2).Scan(&gcRun2GateJournal)
		_ = rawGC.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'llm.complete' AND json_extract(event_json, '$.data.gateTelemetry') = 1`, gcHandle.ID, gcRun2).Scan(&gcRun2LLM)
		_ = rawGC.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'session.interrupted' AND json_extract(event_json, '$.data.kind') = 'cancelled'`, gcHandle.ID, gcRun2).Scan(&gcRun2Cancel)
		_ = rawGC.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id <> ? AND type = 'checks.gate_entered'`, gcHandle.ID, gcRun2).Scan(&gcPriorGate)
		rawGC.Close()
		if gcRun2 == "" || gcRun2Gate < 1 || gcRun2GateJournal < 1 || gcRun2LLM < 1 || gcRun2Cancel != 1 || gcPriorGate < 1 {
			t.Fatalf("P1-4 setup invariant failed: run2=%q gate=%d gateJournal=%d llm=%d cancel=%d priorGate=%d",
				gcRun2, gcRun2Gate, gcRun2GateJournal, gcRun2LLM, gcRun2Cancel, gcPriorGate)
		}
		gcRecs, err := eca.LoadPublicSessionRecordsFromSQLite(gcDB, false)
		if err != nil {
			t.Fatalf("P1-4 load sqlite: %v", err)
		}
		var gcRec *eca.PublicSessionRecord
		for _, r := range gcRecs {
			if r.Session != nil && r.Session.ID == gcHandle.ID {
				gcRec = r
				break
			}
		}
		if gcRec == nil {
			t.Fatalf("P1-4 missing session %s", gcHandle.ID)
		}
		sessionDBs[gcHandle.ID] = gcDB
		t.Cleanup(func() { delete(sessionDBs, gcHandle.ID) })
		clonedSchemaGC := *artifact.Precedent.Schema
		clonedSchemaGC.State = eca.SchemaCandidate
		clonedArtGC := *artifact
		clonedArtGC.Precedent.Schema = &clonedSchemaGC
		clonedArtGC.Precedent.VerificationPassCount = 1
		clonedArtGC.ObservedRefs = make(map[string]bool, len(artifact.ObservedRefs))
		for k, v := range artifact.ObservedRefs {
			clonedArtGC.ObservedRefs[k] = v
		}
		clonedArtGC.VersionBindings = make(map[string]string, len(artifact.VersionBindings))
		for k, v := range artifact.VersionBindings {
			clonedArtGC.VersionBindings[k] = v
		}
		clonedArtGC.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		gcLiveOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtGC, gcRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_p1_4_live_gate_cancel",
			DistinguishingContext: "gate_cancel_after_pass_must_stay_unknown",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtGC),
		})
		if err != nil {
			t.Fatalf("P1-4 live replication err: %v", err)
		}
		if !gcLiveOut.FailureMatched || !gcLiveOut.ProbeMatched || !gcLiveOut.RepairAttempted ||
			gcLiveOut.VerdictStatus != "unknown" || gcLiveOut.VerifiedSuccess ||
			gcLiveOut.CounterexampleRecorded || gcLiveOut.L2ConflictItemAdded ||
			gcLiveOut.VerificationPassCount != 1 ||
			gcLiveOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("P1-4 live gate cancel MUST stay UNKNOWN without promotion: %+v", gcLiveOut)
		}
		// Mixed legacy clone: drop ONLY Run 2's checks.gate_entered rows in runtime_events and the
		// journal. Run 1's gate entry, llm.complete(gateTelemetry=true) and the cancellation remain,
		// reproducing a legacy/mixed DB where the gate-entry evidence for Run 2 is missing.
		gcClonePath := filepath.Join(t.TempDir(), "p1-4-gate-cancel-clone.db")
		gcRaw, err := os.ReadFile(gcDB)
		if err != nil {
			t.Fatalf("P1-4 clone read: %v", err)
		}
		if err := os.WriteFile(gcClonePath, gcRaw, 0o600); err != nil {
			t.Fatalf("P1-4 clone write: %v", err)
		}
		gcCloneSQL, err := sql.Open("sqlite3", gcClonePath)
		if err != nil {
			t.Fatalf("P1-4 clone open: %v", err)
		}
		if _, err := gcCloneSQL.Exec(`DELETE FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'checks.gate_entered'`, gcHandle.ID, gcRun2); err != nil {
			gcCloneSQL.Close()
			t.Fatalf("P1-4 clone delete runtime gate entries: %v", err)
		}
		if _, err := gcCloneSQL.Exec(`DELETE FROM journal WHERE event = 'checks.gate_entered' AND json_extract(payload_json, '$.sessionId') = ? AND COALESCE(json_extract(payload_json, '$.runId'), json_extract(payload_json, '$.data.runId')) = ?`, gcHandle.ID, gcRun2); err != nil {
			gcCloneSQL.Close()
			t.Fatalf("P1-4 clone delete journal gate entries: %v", err)
		}
		var cloneGate, cloneLLM, cloneCancel, clonePriorGate int
		_ = gcCloneSQL.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'checks.gate_entered'`, gcHandle.ID, gcRun2).Scan(&cloneGate)
		_ = gcCloneSQL.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'llm.complete' AND json_extract(event_json, '$.data.gateTelemetry') = 1`, gcHandle.ID, gcRun2).Scan(&cloneLLM)
		_ = gcCloneSQL.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id = ? AND type = 'session.interrupted' AND json_extract(event_json, '$.data.kind') = 'cancelled'`, gcHandle.ID, gcRun2).Scan(&cloneCancel)
		_ = gcCloneSQL.QueryRow(`SELECT COUNT(*) FROM runtime_events WHERE session_id = ? AND run_id <> ? AND type = 'checks.gate_entered'`, gcHandle.ID, gcRun2).Scan(&clonePriorGate)
		gcCloneSQL.Close()
		if cloneGate != 0 || cloneLLM != gcRun2LLM || cloneCancel != 1 || clonePriorGate != gcPriorGate {
			t.Fatalf("P1-4 clone invariant failed: gate=%d llm=%d cancel=%d priorGate=%d", cloneGate, cloneLLM, cloneCancel, clonePriorGate)
		}
		gcCloneRecs, err := eca.LoadPublicSessionRecordsFromSQLite(gcClonePath, false)
		if err != nil {
			t.Fatalf("P1-4 clone load sqlite: %v", err)
		}
		var gcCloneRec *eca.PublicSessionRecord
		for _, r := range gcCloneRecs {
			if r.Session != nil && r.Session.ID == gcHandle.ID {
				gcCloneRec = r
				break
			}
		}
		if gcCloneRec == nil {
			t.Fatalf("P1-4 clone missing session %s", gcHandle.ID)
		}
		sessionDBs[gcHandle.ID] = gcClonePath
		clonedSchemaGCMix := *artifact.Precedent.Schema
		clonedSchemaGCMix.State = eca.SchemaCandidate
		clonedArtGCMix := *artifact
		clonedArtGCMix.Precedent.Schema = &clonedSchemaGCMix
		clonedArtGCMix.Precedent.VerificationPassCount = 1
		clonedArtGCMix.ObservedRefs = make(map[string]bool, len(artifact.ObservedRefs))
		for k, v := range artifact.ObservedRefs {
			clonedArtGCMix.ObservedRefs[k] = v
		}
		clonedArtGCMix.VersionBindings = make(map[string]string, len(artifact.VersionBindings))
		for k, v := range artifact.VersionBindings {
			clonedArtGCMix.VersionBindings[k] = v
		}
		clonedArtGCMix.CompetingEpistemicItems = append([]eca.EpistemicItem(nil), artifact.CompetingEpistemicItems...)
		gcMixOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArtGCMix, gcCloneRec, eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_p1_4_mixed_clone_run2_gate_entries_removed",
			DistinguishingContext: "removed_run2_gate_entries_must_fail_closed",
			RequireIndependent:    true,
			SnapshotWorld:         snapshotFor(&clonedArtGCMix),
		})
		if err != nil {
			t.Fatalf("P1-4 mixed clone replication err: %v", err)
		}
		if !gcMixOut.FailureMatched || !gcMixOut.ProbeMatched || !gcMixOut.RepairAttempted {
			t.Fatalf("P1-4 mixed clone stages must be reached: %+v", gcMixOut)
		}
		if gcMixOut.VerdictStatus != "unknown" || gcMixOut.VerifiedSuccess ||
			gcMixOut.CounterexampleRecorded || gcMixOut.L2ConflictItemAdded ||
			gcMixOut.VerificationPassCount != 1 ||
			gcMixOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("P1-4 regression: removing ONLY Run 2's gate-entry rows while preserving llm.complete(gateTelemetry=true) and the cancellation MUST fail closed to UNKNOWN, not resurrect the pass: %+v", gcMixOut)
		}
	})

	// ---- Case 5: Subsequent Task Transfer on a real target Core session ----
	time.Sleep(5 * time.Millisecond)
	targetRec, _ := runSession(
		buggyFiles(),
		"Target task hitting repeated ReconciliationDriftError",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "t3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Still investigating drift."}},
		},
	)
	posNEVI := &eca.ACINEVIInput{
		UtilityUnit:            "equiv_token_budget_units",
		BaseCompletionProb:     eca.ACIInterval{Low: 0.40, High: 0.50, Known: true},
		IncrementalValue:       eca.ACIInterval{Low: 4000, High: 6000, Known: true},
		RetrievalCost:          eca.ACIInterval{Low: 50, High: 100, Known: true},
		DereferenceCost:        eca.ACIInterval{Low: 50, High: 100, Known: true},
		AddedContextCost:       eca.ACIInterval{Low: 100, High: 200, Known: true},
		DisambiguationCost:     eca.ACIInterval{Low: 0, High: 0, Known: true},
		FalseMatchRisk:         eca.ACIInterval{Low: 50, High: 150, Known: true},
		RepeatInterventionRisk: eca.ACIInterval{Low: 0, High: 50, Known: true},
	}
	precForTransfer := artifact.Precedent
	precForTransfer.ResearchHypothesisNEVI = posNEVI

	// 5a: Under NEVIModeUncalibratedReal -> stays strictly silent (ReasonNEVIUnknownOrInsufficient)!
	resReal, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeUncalibratedReal,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{precForTransfer},
	}, targetRec)
	if err != nil {
		t.Fatalf("Case 5a real pipeline: %v", err)
	}
	if resReal.NEVICalibrated || resReal.Steps[2].Decision.Decision != eca.ACIInsufficientEvidence ||
		resReal.Steps[2].Decision.ReasonCode != eca.ReasonNEVIUnknownOrInsufficient {
		t.Fatalf("Case 5a uncalibrated real mode must block solely at NEVI gate after all hard gates pass: %+v", resReal.Steps[2].Decision)
	}

	// 5b: Under explicit offline research hypothesis -> transfers learned & independently replicated schema at Level 3 (ExecuteRepairAllowed=false)!
	resTransfer, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeResearchHypothesis,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{precForTransfer},
	}, targetRec)
	if err != nil {
		t.Fatalf("Case 5b transfer pipeline: %v", err)
	}
	transferDec := resTransfer.Steps[2].Decision
	if transferDec.Decision != eca.ACISuggestPrecedent || transferDec.AuthorityLevel != eca.AuthorityRecommendRepairStrategy ||
		transferDec.ExecuteRepairAllowed || transferDec.HintEnvelope == nil {
		t.Fatalf("Case 5b expected grounded transfer at Level 3 with ExecuteRepairAllowed=false, got %+v", transferDec)
	}

	// ---- Case 6: Cross-Version Staleness & Poisoned Suppression ----
	stalePrec := precForTransfer
	stalePrec.VersionStatus = eca.VersionConfirmedStale
	resStale, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeResearchHypothesis,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{stalePrec},
	}, targetRec)
	if err != nil {
		t.Fatalf("Case 6a stale pipeline: %v", err)
	}
	if resStale.Steps[2].Decision.Decision != eca.ACISuppressCandidate {
		t.Fatalf("Case 6a confirmed stale precedent must be suppressed, got %+v", resStale.Steps[2].Decision)
	}

	poisonPrec := precForTransfer
	poisonPrec.Poisoned = true
	resPoison, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeResearchHypothesis,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{poisonPrec},
	}, targetRec)
	if err != nil {
		t.Fatalf("Case 6b poisoned pipeline: %v", err)
	}
	if resPoison.Steps[2].Decision.Decision != eca.ACISuppressCandidate || resPoison.Steps[2].Decision.ReasonCode != eca.ReasonUnverifiedOrPoisonedCandidate {
		t.Fatalf("Case 6b poisoned precedent must be suppressed fail-closed, got %+v", resPoison.Steps[2].Decision)
	}

	// ---- Case 7a (Carbon R1 P2-3): True probe_cue_mismatch (ProbeMatched=false) -> inapplicable_probe_mismatch ----
	mismatchFiles := map[string]string{
		"fees.py": "def compute_tax(val: int) -> int:\n    return val * 2\n",
		"test_reconcile.py": "class ReconciliationDriftError(Exception): pass\n" +
			"raise ReconciliationDriftError('unrelated_tax_table_issue')\n",
	}
	mismatchRec, _ := runSessionTracked(
		mismatchFiles,
		"Same symptom but probe cue does not match fees remainder truncation",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "mm1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "mm2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":2}`)}}}},
			{Message: protocol.Message{Content: "Probe cue did not match; skipped repair."}},
		},
	)
	mmOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, mismatchRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_probe_mismatch_repo_M",
		RequireIndependent: true,
		SnapshotWorld:      snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("Case 7a probe mismatch replication: %v", err)
	}
	if !mmOut.FailureMatched || mmOut.ProbeMatched || mmOut.VerdictStatus != "inapplicable_probe_mismatch" ||
		mmOut.L2ConflictItemAdded || mmOut.LifecycleAfter != eca.SchemaValidated {
		t.Fatalf("Case 7a probe mismatch must remain inapplicable without demotion or L2 conflict: %+v", mmOut)
	}

	// ---- Case 7b: Same Symptom Different Root Cause (ProbeMatched=true, post-repair failure) -> L2 Epistemic Revision ----
	ceFiles := buggyFiles()
	ceFiles["test_reconcile.py"] = "from fees import split_fee_cents\n" +
		"class ReconciliationDriftError(Exception): pass\n" +
		"# Different root cause: negative tax withholding fails even after fee remainder fix\n" +
		"raise ReconciliationDriftError('tax_withholding_mismatch')\n"
	ceRec, _ := runSessionTracked(
		ceFiles,
		"False analogy counterexample session 1",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Repair failed under tax_withholding_mismatch."}},
		},
	)
	ceOut, err := eca.ReplicateLearnedPrecedent(ctx, artifact, ceRec, eca.ReplicationEvidenceRequest{
		LineageRoot:           "lineage_false_analogy_repo_C",
		DistinguishingContext: "tax_withholding_mismatch",
		RequireIndependent:    true,
		SnapshotWorld:         snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("Case 7b counterexample 1 replication: %v", err)
	}
	if !ceOut.ProbeMatched || !ceOut.CounterexampleRecorded || !ceOut.L2ConflictItemAdded || ceOut.LifecycleAfter != eca.SchemaNeedsRevision {
		t.Fatalf("Case 7b counterexample 1 must record CE, emit L2 conflict item, and demote to SchemaNeedsRevision: %+v", ceOut)
	}

	// Carbon R1 P2-3 regression: a SECOND counterexample arriving AFTER SchemaNeedsRevision MUST still
	// record its DistinguishingContext in AvoidWhen AND emit a second Polarity=-1 L2 conflict item!
	ceFiles2 := buggyFiles()
	ceFiles2["test_reconcile.py"] = "from fees import split_fee_cents\n" +
		"class ReconciliationDriftError(Exception): pass\n" +
		"raise ReconciliationDriftError('fx_settlement_rounding_mismatch')\n"
	ceRec2, _ := runSessionTracked(
		ceFiles2,
		"False analogy counterexample session 2 after SchemaNeedsRevision",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce2_1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce2_2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce2_3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ce2_4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Repair failed under fx_settlement_rounding_mismatch."}},
		},
	)
	ceOut2, err := eca.ReplicateLearnedPrecedent(ctx, artifact, ceRec2, eca.ReplicationEvidenceRequest{
		LineageRoot:           "lineage_false_analogy_repo_D",
		DistinguishingContext: "fx_settlement_rounding_mismatch",
		RequireIndependent:    true,
		SnapshotWorld:         snapshotFor(artifact),
	})
	if err != nil {
		t.Fatalf("Case 7b counterexample 2 replication: %v", err)
	}
	if !ceOut2.CounterexampleRecorded || !ceOut2.L2ConflictItemAdded || ceOut2.LifecycleAfter != eca.SchemaNeedsRevision {
		t.Fatalf("Carbon R1 P2-3 regression: 2nd counterexample after SchemaNeedsRevision must still attribute CE & L2 conflict: %+v", ceOut2)
	}
	if len(artifact.CompetingEpistemicItems) != 2 || len(artifact.Precedent.AvoidWhenCues) < 2 {
		t.Fatalf("Carbon R1 P2-3 regression: expected 2 competing L2 items and >=2 AvoidWhenCues, got items=%d avoid=%v",
			len(artifact.CompetingEpistemicItems), artifact.Precedent.AvoidWhenCues)
	}

	// Run target session after counterexamples -> L2 EpistemicGraph sees competing Polarity=-1 items and SUPPRESSES!
	time.Sleep(5 * time.Millisecond)
	targetAfterCE, _ := runSession(
		buggyFiles(),
		"Target session after L2 epistemic conflict revision",
		"",
		false,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "tc1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "tc2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "tc3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Done."}},
		},
	)
	precAfterCE := artifact.Precedent
	precAfterCE.ResearchHypothesisNEVI = posNEVI
	resConflicted, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:               eca.DefaultACIConfig(),
		NEVIMode:                eca.NEVIModeResearchHypothesis,
		SnapshotWorld:           &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:              []eca.GroundedPrecedent{precAfterCE},
		CompetingEpistemicItems: artifact.CompetingEpistemicItems,
	}, targetAfterCE)
	if err != nil {
		t.Fatalf("Case 7b conflicted pipeline: %v", err)
	}
	if resConflicted.Steps[2].Decision.Decision != eca.ACISuppressCandidate || resConflicted.Steps[2].Decision.ReasonCode != eca.ReasonL2Conflicted {
		t.Fatalf("Case 7b expected L2 epistemic revision to suppress with ReasonL2Conflicted, got %+v", resConflicted.Steps[2].Decision)
	}

	// ---- Case 8: Real Core Privacy Withdrawal & Purge -> Complete Provenance Erasure & Non-Interference ----
	st, err := session.Open(filepath.Dir(dbPath))
	if err != nil {
		t.Fatalf("session.Open for privacy purge: %v", err)
	}
	del, _, err := st.BeginPrivacyDeletion(ctx, []string{originRec.Session.ID})
	if err != nil {
		st.Close()
		t.Fatalf("BeginPrivacyDeletion: %v", err)
	}
	for {
		done, err := st.PurgeStep(ctx, del)
		if err != nil {
			st.Close()
			t.Fatalf("PurgeStep: %v", err)
		}
		if done {
			break
		}
	}
	st.Close()

	// Sol R1 P1-2 regression: ReplicateLearnedPrecedent with SnapshotWorld MUST reject further mutation once origin is purged/fenced!
	if _, err := eca.ReplicateLearnedPrecedent(ctx, artifact, repRec, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_after_origin_purge",
		RequireIndependent: false,
		SnapshotWorld:      &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
	}); !errors.Is(err, eca.ErrReplicationProvenanceInvalid) {
		t.Fatalf("Sol R1 P1-2 regression: replication against purged/fenced origin SnapshotWorld must fail with ErrReplicationProvenanceInvalid, got %v", err)
	}

	resAfterPurge, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:               eca.DefaultACIConfig(),
		NEVIMode:                eca.NEVIModeResearchHypothesis,
		SnapshotWorld:           &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artifact.ObservedRefs, Versions: artifact.VersionBindings},
		Precedents:              []eca.GroundedPrecedent{precAfterCE},
		CompetingEpistemicItems: artifact.CompetingEpistemicItems,
	}, targetAfterCE)
	if err != nil {
		t.Fatalf("Case 8 purged pipeline: %v", err)
	}
	resAbsent, err := eca.RunGroundedSessionPipeline(ctx, eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeResearchHypothesis,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath},
		Precedents:    nil,
	}, targetAfterCE)
	if err != nil {
		t.Fatalf("Case 8 absent pipeline: %v", err)
	}
	if resAfterPurge.ReportSHA256 != resAbsent.ReportSHA256 {
		t.Fatalf("Case 8 privacy purge non-interference violated: purged=%s absent=%s", resAfterPurge.ReportSHA256, resAbsent.ReportSHA256)
	}
	for _, stp := range resAfterPurge.Steps {
		if len(stp.L1RetrievedSessionIDs) != 0 || stp.Decision.HintEnvelope != nil || stp.Decision.ProbeSuggestion != nil {
			t.Fatalf("Case 8 purged origin leaked at step %d: %+v", stp.StepIndex, stp)
		}
	}
	t.Logf("ACI-P3-02 All Grounded Learning Loop & Round-2 Regression Cases PASSED (Purge Non-Interference Parity=%v)", resAfterPurge.ReportSHA256 == resAbsent.ReportSHA256)
}

// TestACIPhase3_03_NEVIColdStartAndControlledExplorationCalibration verifies ACI-P3-03 and ALL
// Round-2 Sol/Carbon statistical & firewall regressions:
//   - Production firewall, dev_calibration split & manifest binding, no mid-session ArmNoMemoryControl
//   - Live RunGroundedSessionPipeline execution inside EvaluateControlledExplorationOpportunity
//     + episode-level arm locking across multiple steps of the same session
//   - Holdout/Stage1/TB2 contamination + relabeled holdout task ID + duplicate episode + forged arm/propensity rejection
//   - Weighted two-sample Hoeffding floor (no *0.5 shrinkage) & Kish ESS
//   - Explicit paired harm event H = 1[base=true & treat=false] blocking EVEN when net lift is positive
//   - Missing BaselinePassed -> HarmIdentifiable=false -> SafetyBlocked=true
//   - Digest-pinned ConvertArtifactStratumToNEVIInput with zero FalseMatchRisk double subtraction
func TestACIPhase3_03_NEVIColdStartAndControlledExplorationCalibration(t *testing.T) {
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()

	// 1. Production firewall, split enforcement, and mid-session ArmNoMemoryControl rejection.
	prodCfg := eca.DefaultControlledExplorationConfig("seed-p3-01")
	prodCfg.ProductionMode = true
	if err := prodCfg.Validate(); !errors.Is(err, eca.ErrExplorationForbiddenInProduction) {
		t.Fatalf("production mode must fail closed, got %v", err)
	}
	holdCfg := eca.DefaultControlledExplorationConfig("seed-p3-01")
	holdCfg.SplitID = eca.CalibrationSplitHoldout
	if err := holdCfg.Validate(); !errors.Is(err, eca.ErrExplorationSplitNotAllowed) {
		t.Fatalf("holdout split exploration must fail closed, got %v", err)
	}
	noMemCfg := eca.DefaultControlledExplorationConfig("seed-p3-01")
	noMemCfg.NoMemoryPropensity = 0.20
	noMemCfg.ExplorePropensity = 0.30
	noMemCfg.PlaceboPropensity = 0.25
	noMemCfg.PullPropensity = 0.25
	if err := noMemCfg.Validate(); !errors.Is(err, eca.ErrExplorationPropensityInvalid) {
		t.Fatalf("Carbon R1 P1-2 regression: mid-session NoMemoryPropensity>0 must fail closed, got %v", err)
	}

	// 2. Live RunGroundedSessionPipeline binding + pinned dev workspace launch attestation + episode-level arm lock.
	dev01 := manifest.Tasks[0]
	var hold01 eca.Phase3TaskSpec
	for _, tk := range manifest.Tasks {
		if tk.TaskID == "P3-HOLD-01" {
			hold01 = tk
			break
		}
	}
	dev01CheckCmd := `python3 -c "from reconcile import verify_settlement; verify_settlement(99999, 275, 7)"`
	runOnFiles := func(files map[string]string, goal, checkCmd string, enableVer bool, script []protocol.ProviderResponse) (*eca.PublicSessionRecord, string, string) {
		ws := t.TempDir()
		stateDir := t.TempDir()
		writeFixtureFiles(t, ws, files)
		sid, dbPath := runRealCoreOfflineSession(t, ws, stateDir, goal, checkCmd, enableVer, script)
		recs, err := eca.LoadPublicSessionRecordsFromSQLite(dbPath, false)
		if err != nil {
			t.Fatalf("load sqlite: %v", err)
		}
		for _, r := range recs {
			if r.Session != nil && r.Session.ID == sid {
				return r, dbPath, ws
			}
		}
		t.Fatalf("missing session %s", sid)
		return nil, "", ""
	}
	originRec, dbPath, _ := runOnFiles(dev01.InitialFiles, "Origin for exploration gate", dev01CheckCmd, true, []protocol.ProviderResponse{
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder cents dropped instead of distributed across legs\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
		{Message: protocol.Message{Content: "Fixed."}},
	})
	artLearn, err := eca.LearnSchemaFromPublicSession(originRec, eca.DefaultGroundedLearningOptions("cand_exp", "v1", "claim:exp"))
	if err != nil {
		t.Fatalf("LearnSchemaFromPublicSession: %v", err)
	}
	time.Sleep(5 * time.Millisecond)

	devCfg := eca.DefaultControlledExplorationConfig("seed-p3-01")
	expLedger, err := eca.NewExplorationEpisodeLedger(devCfg, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("NewExplorationEpisodeLedger: %v", err)
	}
	launchAt := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Run an unattested REAL holdout session in its own P3-HOLD-01 workspace first (for Sol R4 P1-3).
	holdoutRec, holdoutDB, wsHoldout := runOnFiles(hold01.InitialFiles, "Unattested holdout session", "", false, []protocol.ProviderResponse{
		{Message: protocol.Message{Content: "Holdout."}},
	})

	// Sol R2 P1-3 + Sol R3 P1-3 + Sol R4 P1-3 + Sol R5 P1-1 regressions:
	// (a) Literal holdout & TB2 task IDs MUST be rejected at LaunchAndRegisterDevEpisode!
	wsDevScratch := t.TempDir()
	writeFixtureFiles(t, wsDevScratch, dev01.InitialFiles)
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:       "P3-HOLD-01",
		WorkspaceDir: wsHoldout,
		StateDir:     t.TempDir(),
		StratumKey:   "applicable_precedent",
		LaunchedAt:   launchAt,
	}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R2 P1-3 regression: holdout task P3-HOLD-01 must be rejected, got %v", err)
	}
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:       "cobol-modernization",
		WorkspaceDir: wsDevScratch,
		StateDir:     t.TempDir(),
		StratumKey:   "applicable_precedent",
		LaunchedAt:   launchAt,
	}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R2 P1-3 regression: TB2 task cobol-modernization must be rejected, got %v", err)
	}
	// (b) Sol R3 P1-3: Relabeling a REAL P3-HOLD-01 workspace directory under taskID="P3-DEV-01" MUST fail closed!
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:       "P3-DEV-01",
		WorkspaceDir: wsHoldout,
		StateDir:     t.TempDir(),
		StratumKey:   "applicable_precedent",
		LaunchedAt:   launchAt,
	}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R3 P1-3 regression: relabeling holdout workspace as P3-DEV-01 must fail closed with ErrCalibrationSplitContamination, got %v", err)
	}
	// (c) Sol R4 P1-3: RegisterSimulatedEpisode is FORBIDDEN on an empirical ledger!
	if _, err := expLedger.RegisterSimulatedEpisode("P3-DEV-01", "sess_sim_illegal", "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R4 P1-3 regression: RegisterSimulatedEpisode on empirical ledger must fail with ErrCalibrationSplitContamination, got %v", err)
	}
	// (d) Sol R3 P1-3: Forged caller struct literal TrustedTaskLaunchRecord (missing private seal) MUST fail closed!
	forgedLaunch := eca.TrustedTaskLaunchRecord{
		ManifestSHA256:     manifest.CorpusManifestSHA256,
		SplitID:            eca.CalibrationSplitDev,
		TaskID:             "P3-DEV-01",
		SessionID:          holdoutRec.Session.ID,
		WorkspaceDir:       wsDevScratch,
		DBPath:             holdoutDB,
		InitialFilesSHA256: "forged",
		LaunchNonce:        "forged",
		Attestation:        "forged",
		Empirical:          true,
		LaunchedAtUTC:      launchAt.Format(time.RFC3339Nano),
	}
	if _, err := expLedger.RegisterEpisode(forgedLaunch, "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R3 P1-3 regression: forged TrustedTaskLaunchRecord must be rejected with ErrCalibrationSplitContamination, got %v", err)
	}

	basePipeCfg := eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeResearchHypothesis, // EvaluateControlledExplorationOpportunity MUST force UncalibratedReal!
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: dbPath, Obs: artLearn.ObservedRefs, Versions: artLearn.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{artLearn.Precedent},
	}

	// Unregistered session MUST fail closed!
	if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, holdoutRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R2 P1-3 regression: unregistered session must be rejected, got %v", err)
	}

	// Launch a genuine P3-DEV-01 empirical session THROUGH LaunchAndRegisterDevEpisode so the
	// trusted launcher ITSELF opens Core runtime.Engine on wsTarget, injects private attestation
	// metadata (never exposed to an untrusted creator), and verifies Core's metadata(workspace_binding)
	// + sessions.metadata_json (Sol R5 P1-1).
	wsTarget := t.TempDir()
	if resolved, evalErr := filepath.EvalSymlinks(wsTarget); evalErr == nil {
		wsTarget = resolved
	}
	writeFixtureFiles(t, wsTarget, dev01.InitialFiles)
	initP3GitRepo(t, wsTarget)
	stateTarget := t.TempDir()
	xdgTarget := t.TempDir()
	if resolved, evalErr := filepath.EvalSymlinks(xdgTarget); evalErr == nil {
		xdgTarget = resolved
	}
	lcTargetDir := filepath.Join(xdgTarget, "lumencortex")
	if err := os.MkdirAll(lcTargetDir, 0o755); err != nil {
		t.Fatalf("mkdir xdgTarget: %v", err)
	}
	rawTargetGlobal, _ := json.Marshal(map[string]any{
		"trustedWorkspaces": []string{wsTarget},
		"model":             "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(lcTargetDir, config.FileName), rawTargetGlobal, 0o644); err != nil {
		t.Fatalf("write xdgTarget config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdgTarget)
	targetProv := &p3ScriptedProvider{
		model: "scripted",
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "et1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "et2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "et3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "et4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
			{Message: protocol.Message{Content: "Still failing."}},
		},
	}
	pairTarget, err := expLedger.PreregisterPairedEpisode("P3-DEV-01", "applicable_precedent")
	if err != nil {
		t.Fatalf("PreregisterPairedEpisode(pairTarget): %v", err)
	}
	// Sol R12 P1-1 & P1-2 regression: requesting mid-session controlled-exploration delivery via
	// ExplorationPipelineConfig or EligibleStepIndex MUST fail closed with BOTH
	// ErrCoreStepHookNotWired AND ErrCalibrationSplitContamination while EngineID10Wired=false
	// (never sending cross-session locators as plain AgentOptions.Input without Core
	// session_messages provenance edges, and never splitting RunAgent across phases that reset
	// inherited profile/global budgets).
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		WorkspaceDir:              wsTarget,
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		Goal:                      "Mid-session delivery must fail closed until Core typed source-bound hook is wired",
		LaunchedAt:                launchAt,
		ExplorationPipelineConfig: &basePipeCfg,
		EligibleStepIndex:         3,
		AgentOptions: &runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 10,
		},
	}); !errors.Is(err, eca.ErrCoreStepHookNotWired) || !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R12 P1-1/2 regression: mid-session delivery without Core typed source-bound hook must fail with ErrCoreStepHookNotWired + ErrCalibrationSplitContamination, got %v", err)
	}

	var dispatchedTargetAssign eca.PreRegisteredArmAssignment
	var targetArmDispatched bool
	trustedTargetLaunch, targetRegReturned, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:        "P3-DEV-01",
		WorkspaceDir:  wsTarget,
		IsolationRoot: t.TempDir(),
		StateDir:      stateTarget,
		StratumKey:    "applicable_precedent",
		PairID:        pairTarget,
		Goal:          "Target stalling session for exploration",
		LaunchedAt:    launchAt,
		ArmProviderFactory: func(_ config.ResolvedModel, assign eca.PreRegisteredArmAssignment) (protocol.Provider, error) {
			dispatchedTargetAssign = assign
			targetArmDispatched = true
			return targetProv, nil
		},
		AgentOptions: &runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 10,
		},
	})
	if err != nil {
		t.Fatalf("LaunchAndRegisterDevEpisode(targetRec): err=%v", err)
	}
	if !targetArmDispatched || dispatchedTargetAssign.AssignedArm != trustedTargetLaunch.AssignedArm ||
		dispatchedTargetAssign.PairID != pairTarget || trustedTargetLaunch.PairID != pairTarget ||
		trustedTargetLaunch.ArmReceipt != nil {
		t.Fatalf("Sol R9/R12 invariant failed: pre-execution arm dispatch required and ArmReceipt must remain nil while EngineID10Wired=false: dispatched=%v assign=%+v launch=%+v",
			targetArmDispatched, dispatchedTargetAssign, trustedTargetLaunch)
	}
	// Sol R10 P1-2 regression: mutating a returned registration copy MUST NOT mutate ledger state.
	targetRegReturned.StratumKey = "caller_mutated_stratum"
	if lookedUpFresh, ok := expLedger.Lookup(trustedTargetLaunch.SessionID); !ok || lookedUpFresh.StratumKey != "applicable_precedent" {
		t.Fatalf("Sol R10 P1-2 regression: mutating returned registration corrupted ledger state: %+v", lookedUpFresh)
	}
	if trustedTargetLaunch.WorkspaceDir == wsTarget {
		t.Fatalf("Sol R9 P1-1 invariant failed: launcher must execute inside a private isolated workspace, not caller-supplied %s", wsTarget)
	}
	targetRecs, err := eca.LoadPublicSessionRecordsFromSQLite(trustedTargetLaunch.DBPath, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite(targetDB): %v", err)
	}
	var targetRec *eca.PublicSessionRecord
	for _, r := range targetRecs {
		if r.Session != nil && r.Session.ID == trustedTargetLaunch.SessionID {
			targetRec = r
			break
		}
	}
	if targetRec == nil {
		t.Fatalf("missing launched session %s in %s", trustedTargetLaunch.SessionID, trustedTargetLaunch.DBPath)
	}
	// Attempting to rebind its stratum MUST fail closed!
	if _, err := expLedger.RegisterEpisode(trustedTargetLaunch, "different_stratum"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R2 P1-3 regression: changing stratum on registered session must fail closed, got %v", err)
	}
	// Sol R4 P1-3 regression: substituting a holdout PublicSessionRecord with targetRec's Session.ID
	// (different DB source) MUST fail closed!
	spoofedTargetRec := *holdoutRec
	spoofedSess := *holdoutRec.Session
	spoofedSess.ID = targetRec.Session.ID
	spoofedTargetRec.Session = &spoofedSess
	if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, &spoofedTargetRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R4 P1-3 regression: substituting unattested holdout record under registered sessionId must fail closed, got %v", err)
	}
	// Sol R5 P1-2 regression: preserving targetRec's EXACT registered header (Session.ID, Source,
	// Created, Thread.Goal) while swapping Msgs/Calls/TaskStates from holdoutRec MUST fail closed
	// because EvaluateControlledExplorationOpportunity reloads and verifies against authoritative SQLite!
	headerSpoofRec := *targetRec
	headerSpoofSess := *targetRec.Session
	headerSpoofSess.Msgs = holdoutRec.Session.Msgs
	headerSpoofSess.Calls = holdoutRec.Session.Calls
	headerSpoofRec.Session = &headerSpoofSess
	headerSpoofRec.TaskStates = holdoutRec.TaskStates
	if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, &headerSpoofRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R5 P1-2 regression: header-matching record with substituted holdout Msgs/Calls/TaskStates must fail closed with ErrCalibrationSplitContamination, got %v", err)
	}

	// Sol R2 P2-7 regression: Gate 8 must enforce pipelineCfg.ACIConfig.MaxHintMetadataTags == 0!
	zeroTagPipeCfg := basePipeCfg
	zeroTagPipeCfg.ACIConfig.MaxHintMetadataTags = 0
	oneTagPrec := artLearn.Precedent
	oneTagPrec.MetadataTags = []string{"scope=fees"}
	zeroTagPipeCfg.Precedents = []eca.GroundedPrecedent{oneTagPrec}
	decZeroTags, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, zeroTagPipeCfg, targetRec, 3)
	if err != nil || decZeroTags.Eligible || decZeroTags.IneligibleReason != "gate8_metadata_policy_rejected" {
		t.Fatalf("Sol R2 P2-7 regression: MaxHintMetadataTags=0 must reject 1-tag candidate: err=%v dec=%+v", err, decZeroTags)
	}

	// Hard-gate-blocked precedent (Poisoned=true) MUST NOT enter controlled exploration!
	poisonPipeCfg := basePipeCfg
	poisonPrec := artLearn.Precedent
	poisonPrec.Poisoned = true
	poisonPipeCfg.Precedents = []eca.GroundedPrecedent{poisonPrec}
	decBlocked, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, poisonPipeCfg, targetRec, 3)
	if err != nil || decBlocked.Eligible || decBlocked.EmitInterventionPayload || decBlocked.NEVICalibrated {
		t.Fatalf("hard-gate-rejected step must NEVER enter controlled exploration: err=%v dec=%+v", err, decBlocked)
	}

	// Eligible dev task executes real pipeline and locks arm across steps 3 and 4 of the same session!
	decStep3, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, targetRec, 3)
	if err != nil || !decStep3.Eligible || decStep3.NEVICalibrated || !decStep3.ExplorationOnly || decStep3.ProductionWiringEnabled || decStep3.ExecuteRepairAllowed || decStep3.CandidateContentSHA256 == "" {
		t.Fatalf("eligible dev step 3 must receive real-pipeline bound exploration assignment: err=%v dec=%+v", err, decStep3)
	}
	decStep4, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, targetRec, 4)
	if err != nil || !decStep4.Eligible {
		t.Fatalf("eligible dev step 4 failed: err=%v dec=%+v", err, decStep4)
	}
	if decStep3.AssignedArm != decStep4.AssignedArm || decStep3.AssignmentPropensity != decStep4.AssignmentPropensity {
		t.Fatalf("Carbon R1 P1-2 regression: arm switched mid-session! step3=%s(%.2f) step4=%s(%.2f)",
			decStep3.AssignedArm, decStep3.AssignmentPropensity, decStep4.AssignedArm, decStep4.AssignmentPropensity)
	}
	if decStep3.AssignedArm == eca.ArmNoMemoryControl {
		t.Fatalf("Carbon R1 P1-2 regression: mid-session exploration must NEVER assign ArmNoMemoryControl")
	}

	// Sol R6 P1-1 regression: if Core's session metadata attaches an alternate Git worktree runtime
	// (`sessions.metadata_json["runtime"] = {"kind":"worktree","path":wsHoldout}`), EVEN WHILE
	// `metadata(key='workspace_binding')` still names the measured dev directory and the launch MAC
	// is intact, BOTH RegisterEpisode AND EvaluateControlledExplorationOpportunity MUST fail closed!
	{
		rawTargetDB, err := sql.Open("sqlite3", trustedTargetLaunch.DBPath)
		if err != nil {
			t.Fatalf("open targetDB for worktree runtime tamper test: %v", err)
		}
		var origMeta string
		if err := rawTargetDB.QueryRow(`SELECT metadata_json FROM sessions WHERE id = ?`, trustedTargetLaunch.SessionID).Scan(&origMeta); err != nil {
			rawTargetDB.Close()
			t.Fatalf("read original sessions.metadata_json: %v", err)
		}
		var metaMap map[string]any
		if err := json.Unmarshal([]byte(origMeta), &metaMap); err != nil {
			rawTargetDB.Close()
			t.Fatalf("unmarshal original sessions.metadata_json: %v", err)
		}
		metaMap[session.MetadataKeyRuntime] = runtime.SessionRuntime{
			Kind:   runtime.RuntimeWorktree,
			Path:   wsHoldout,
			Branch: "lumencortex/holdout-attack",
			Base:   "HEAD",
			Owner:  trustedTargetLaunch.SessionID,
		}
		tamperedMeta, _ := json.Marshal(metaMap)
		if _, err := rawTargetDB.Exec(`UPDATE sessions SET metadata_json = ? WHERE id = ?`, string(tamperedMeta), trustedTargetLaunch.SessionID); err != nil {
			rawTargetDB.Close()
			t.Fatalf("tamper sessions.metadata_json runtime: %v", err)
		}
		rawTargetDB.Close()

		if _, err := expLedger.RegisterEpisode(trustedTargetLaunch, "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R6 P1-1 regression: attached worktree runtime in sessions.metadata_json must fail RegisterEpisode with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, targetRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R6 P1-1 regression: attached worktree runtime in sessions.metadata_json must fail EvaluateControlledExplorationOpportunity with ErrCalibrationSplitContamination, got %v", err)
		}

		// Restore original metadata_json so subsequent regressions are isolated.
		rawRestoreDB, err := sql.Open("sqlite3", trustedTargetLaunch.DBPath)
		if err != nil {
			t.Fatalf("reopen targetDB to restore metadata_json: %v", err)
		}
		if _, err := rawRestoreDB.Exec(`UPDATE sessions SET metadata_json = ? WHERE id = ?`, origMeta, trustedTargetLaunch.SessionID); err != nil {
			rawRestoreDB.Close()
			t.Fatalf("restore sessions.metadata_json: %v", err)
		}
		rawRestoreDB.Close()
	}

	// Sol R8–R12 empirical calibration boundary & workspace isolation regressions:
	//  - Empirical BuildEmpiricalOutcomeRecord & FitNEVICalibration MUST fail closed without a
	//    Core-minted EmpiricalArmReceipt (`EngineID10Wired=false`; Sol R9 P1-2, Sol R10 P1-1, Sol R12 P1-2)!
	//  - Preregistered PairID enforcement, concurrent PairID reservation under -race, BaselineControl
	//    single-run verification, private 0700 isolated workspace isolation, and committed per-file
	//    publish-result attribution (rejecting pre-commit-failed apply_patch + external edit; Sol R12 P1-3)
	//    all execute against real Core SQLite + two-process Seatbelt verifier!
	{
		empReg, ok := expLedger.Lookup(trustedTargetLaunch.SessionID)
		if !ok {
			t.Fatalf("Sol R8–R12 missing registration for %s", trustedTargetLaunch.SessionID)
		}
		empFitCfg := eca.DefaultNEVICalibrationFitConfig(devCfg.RandomizationSeed)

		// 1. Without a Core-minted EmpiricalArmReceipt (EngineID10Wired=false), BOTH
		//    BuildEmpiricalOutcomeRecord AND empirical FitNEVICalibration MUST fail closed with
		//    ErrCalibrationSplitContamination!
		if _, err := expLedger.BuildEmpiricalOutcomeRecord(ctx, trustedTargetLaunch, nil, 1000, 500, 0, false); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R9/R12 regression: BuildEmpiricalOutcomeRecord without Core EmpiricalArmReceipt must fail with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := eca.FitNEVICalibration([]eca.NEVIExplorationOutcomeRecord{{
			SplitID:                 eca.CalibrationSplitDev,
			TaskID:                  empReg.TaskID,
			SessionID:               empReg.SessionID,
			StepIndex:               3,
			StratumKey:              empReg.StratumKey,
			PreTreatmentStateDigest: decStep3.PreTreatmentStateDigest,
			AssignedArm:             empReg.AssignedArm,
			Propensity:              empReg.Propensity,
			VerifierPassed:          false,
		}}, empFitCfg, expLedger, launchAt); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R9/R12 regression: empirical FitNEVICalibration without Core EmpiricalArmReceipt must fail with ErrCalibrationSplitContamination, got %v", err)
		}
		// 2. Sol R9 P1-3 + Sol R10 P1-3:
		//    - BaselineControl without AgentOptions must fail closed;
		//    - BaselineControl without a preregistered PairID must fail closed;
		//    - Launch trusted paired BaselineControl under pairTarget (solves P3-DEV-01 -> VerifierPassed=true);
		//    - Launching a second BaselineControl on pairTarget must fail closed;
		//    - Registering a BaselineControl as an exploration episode must fail closed.
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:          "P3-DEV-01",
			IsolationRoot:   t.TempDir(),
			StateDir:        t.TempDir(),
			StratumKey:      "applicable_precedent",
			PairID:          pairTarget,
			BaselineControl: true,
			LaunchedAt:      launchAt,
		}); !errors.Is(err, eca.ErrCalibrationRecordInvalid) {
			t.Fatalf("Sol R9 P1-3 regression: BaselineControl launch without AgentOptions must fail with ErrCalibrationRecordInvalid, got %v", err)
		}
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:          "P3-DEV-01",
			IsolationRoot:   t.TempDir(),
			StateDir:        t.TempDir(),
			StratumKey:      "applicable_precedent",
			BaselineControl: true,
			LaunchedAt:      launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{model: "scripted", responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "No pairId."}}}}, nil
			},
			AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R10 P1-3 regression: BaselineControl launch without preregistered PairID must fail with ErrCalibrationSplitContamination, got %v", err)
		}
		goodFeesJSON, _ := json.Marshal(map[string]any{
			"path":    "fees.py",
			"content": dev01.GoodPatchFiles["fees.py"],
		})
		basePassLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:          "P3-DEV-01",
			IsolationRoot:   t.TempDir(),
			StateDir:        t.TempDir(),
			StratumKey:      "applicable_precedent",
			PairID:          pairTarget,
			Goal:            "Trusted paired BaselineControl episode (solves P3-DEV-01)",
			LaunchedAt:      launchAt,
			BaselineControl: true,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "bp1", Name: "write_file", Arguments: goodFeesJSON}}}},
						{Message: protocol.Message{Content: "Baseline fixed fees.py."}},
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		})
		if err != nil {
			t.Fatalf("Sol R9 P1-3 LaunchAndRegisterDevEpisode(BaselineControl): %v", err)
		}
		if !basePassLaunch.IsBaselineControl || !basePassLaunch.VerifierPassed || basePassLaunch.AssignedArm != eca.ArmNoMemoryControl || basePassLaunch.PairID != pairTarget {
			t.Fatalf("Sol R9/R10 P1-3 expected BaselineControl launch with VerifierPassed=true and PairID=%s, got %+v", pairTarget, basePassLaunch)
		}
		// Launching a second baseline on the SAME preregistered pairTarget MUST fail closed!
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:          "P3-DEV-01",
			IsolationRoot:   t.TempDir(),
			StateDir:        t.TempDir(),
			StratumKey:      "applicable_precedent",
			PairID:          pairTarget,
			BaselineControl: true,
			LaunchedAt:      launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{model: "scripted", responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Duplicate pair baseline."}}}}, nil
			},
			AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R10 P1-3 regression: second BaselineControl on same PairID must fail with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := expLedger.RegisterEpisode(basePassLaunch, "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R9 P1-3 baseline control launch must not register as exploration arm, got %v", err)
		}

		// 3. Sol R9 P1-1 regression: a second Core engine using caller-supplied wsShared (with a
		//    DIFFERENT StateDir) writes the good patch to wsShared while LaunchAndRegisterDevEpisode
		//    runs an unfixed turn. Because the launcher runs inside its OWN private 0700 isolated
		//    workspace, the second engine's edit on wsShared MUST NOT steal verifier credit!
		wsShared := t.TempDir()
		writeFixtureFiles(t, wsShared, dev01.InitialFiles)
		initP3GitRepo(t, wsShared)
		otherStateDir := t.TempDir()
		sharedDone := make(chan struct{})
		sharedEngFixed := make(chan bool, 1)
		sharedLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			WorkspaceDir:  wsShared,
			IsolationRoot: t.TempDir(),
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "Isolated workspace protection against concurrent second Core engine on wsShared",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{Content: "Left fees.py unfixed."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 0 {
							return
						}
						// Synchronously run a second Core engine on caller's wsShared + different StateDir
						// that applies the good patch to wsShared BEFORE primary launcher finishes!
						engOther, oerr := runtime.Open(runtime.Options{
							Workspace: wsShared,
							RepoDir:   otherStateDir,
							ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
								return &p3ScriptedProvider{
									model: "scripted",
									responses: []protocol.ProviderResponse{
										{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "sh1", Name: "write_file", Arguments: goodFeesJSON}}}},
										{Message: protocol.Message{Content: "Other Core engine fixed wsShared."}},
									},
								}, nil
							},
						})
						if oerr != nil {
							sharedEngFixed <- false
							close(sharedDone)
							return
						}
						hOther, herr := engOther.NewSession(ctx, runtime.SessionOptions{Goal: "Other run on wsShared"})
						if herr == nil {
							_, rerr := engOther.RunAgent(ctx, hOther.ID, runtime.AgentOptions{
								Policy:   "full",
								ModelRef: "offline/scripted",
								MaxSteps: 4,
							})
							sharedEngFixed <- (rerr == nil)
						} else {
							sharedEngFixed <- false
						}
						_ = engOther.Close()
						close(sharedDone)
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
			},
		})
		<-sharedDone
		if err != nil {
			t.Fatalf("Sol R9 P1-1 sharedLaunch: %v", err)
		}
		if !<-sharedEngFixed {
			t.Fatalf("Sol R9 P1-1 setup invariant failed: second Core engine failed to fix wsShared")
		}
		if sharedLaunch.VerifierPassed {
			t.Fatalf("Sol R9 P1-1 regression: second Core engine fixing caller's wsShared must NEVER steal VerifierPassed=true credit for launcher's isolated episode")
		}
		// 4. Sol R10 P1-4 regression: even when the primary episode executes a read-only tool call
		//    (so ToolCalls > 0), any external mutation of fees.py inside the isolated workspace
		//    MUST fail closed with ErrCalibrationSplitContamination (read-only calls cannot explain
		//    workspace file changes)!
		isoTamperRoot := t.TempDir()
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: isoTamperRoot,
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "Read-only tool call must reject unattributed external workspace patch",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ro1", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{Content: "Read fees.py only; made no edits."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 1 {
							return
						}
						entries, rerr := os.ReadDir(isoTamperRoot)
						if rerr != nil {
							return
						}
						for _, e := range entries {
							if e.IsDir() && strings.HasPrefix(e.Name(), "aci-p3-emp-run-") {
								_ = os.WriteFile(filepath.Join(isoTamperRoot, e.Name(), "ws", "fees.py"), []byte(dev01.GoodPatchFiles["fees.py"]), 0o644)
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R10 P1-4 regression: read-only session with external workspace file mutation must fail with ErrCalibrationSplitContamination, got %v", err)
		}

		// 5. Sol R11 P1-4 + Sol R12 P1-3 regressions:
		//    (a) apply_patch touching ONLY README.md MUST NOT excuse an external edit to fees.py;
		//    (b) pre-commit-FAILED apply_patch targeting fees.py (missing old_text -> Core writes
		//        nothing) MUST NOT excuse an external edit to fees.py (Sol R12 P1-3);
		//    (c) real committed apply_patch updating fees.py itself succeeds cleanly!
		isoPatchRoot := t.TempDir()
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: isoPatchRoot,
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "apply_patch on README.md must reject unattributed external edit to fees.py",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ap1", Name: "apply_patch", Arguments: json.RawMessage(`{"patches":[{"path":"README.md","operation":"create","content":"unrelated notes\n"}]}`)}}}},
						{Message: protocol.Message{Content: "Created README.md only via apply_patch."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 1 {
							return
						}
						entries, rerr := os.ReadDir(isoPatchRoot)
						if rerr != nil {
							return
						}
						for _, e := range entries {
							if e.IsDir() && strings.HasPrefix(e.Name(), "aci-p3-emp-run-") {
								_ = os.WriteFile(filepath.Join(isoPatchRoot, e.Name(), "ws", "fees.py"), []byte(dev01.GoodPatchFiles["fees.py"]), 0o644)
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R11 P1-4 regression: apply_patch on README.md with external fees.py edit must fail with ErrCalibrationSplitContamination, got %v", err)
		}
		isoFailedPatchRoot := t.TempDir()
		patchBadArgs, _ := json.Marshal(map[string]any{
			"patches": []map[string]any{{
				"path":      "fees.py",
				"operation": "update",
				"edits": []map[string]any{{
					"old_text": "THIS_OLD_TEXT_DOES_NOT_EXIST_IN_FEES_PY",
					"new_text": dev01.GoodPatchFiles["fees.py"],
				}},
			}},
		})
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: isoFailedPatchRoot,
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "Failed pre-commit apply_patch on fees.py must NOT excuse external edit to fees.py",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ap_fail", Name: "apply_patch", Arguments: patchBadArgs}}}},
						{Message: protocol.Message{Content: "apply_patch failed pre-commit."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 1 {
							return
						}
						entries, rerr := os.ReadDir(isoFailedPatchRoot)
						if rerr != nil {
							return
						}
						for _, e := range entries {
							if e.IsDir() && strings.HasPrefix(e.Name(), "aci-p3-emp-run-") {
								_ = os.WriteFile(filepath.Join(isoFailedPatchRoot, e.Name(), "ws", "fees.py"), []byte(dev01.GoodPatchFiles["fees.py"]), 0o644)
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R12 P1-3 regression: pre-commit-failed apply_patch targeting fees.py MUST NOT excuse an external edit to fees.py; got %v", err)
		}
		patchGoodArgs, _ := json.Marshal(map[string]any{
			"patches": []map[string]any{{
				"path":      "fees.py",
				"operation": "update",
				"edits": []map[string]any{{
					"old_text": dev01.InitialFiles["fees.py"],
					"new_text": dev01.GoodPatchFiles["fees.py"],
				}},
			}},
		})
		goodPatchLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: t.TempDir(),
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "apply_patch targeting fees.py directly must succeed cleanly",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ap_ok", Name: "apply_patch", Arguments: patchGoodArgs}}}},
						{Message: protocol.Message{Content: "Updated fees.py via apply_patch."}},
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		})
		if err != nil || !goodPatchLaunch.VerifierPassed {
			t.Fatalf("Sol R11 P1-4 positive check: apply_patch updating fees.py must pass cleanly, err=%v passed=%v", err, goodPatchLaunch.VerifierPassed)
		}

		// Sol R13 P1-1 regression A: a successful NO-OP apply_patch (`old_text == new_text` on
		// fees.py, Outcome=monitor.OK, Core post_ref=";cm=none", 0 file edges in derived_origins)
		// MUST NOT excuse an external write to fees.py!
		isoNoopPatchRoot := t.TempDir()
		patchNoopArgs, _ := json.Marshal(map[string]any{
			"patches": []map[string]any{{
				"path":      "fees.py",
				"operation": "update",
				"edits": []map[string]any{{
					"old_text": dev01.InitialFiles["fees.py"],
					"new_text": dev01.InitialFiles["fees.py"],
				}},
			}},
		})
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: isoNoopPatchRoot,
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "No-op apply_patch on fees.py must NOT earn publication credit for external write",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ap_noop", Name: "apply_patch", Arguments: patchNoopArgs}}}},
						{Message: protocol.Message{Content: "No-op apply_patch finished."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 1 {
							return
						}
						entries, rerr := os.ReadDir(isoNoopPatchRoot)
						if rerr != nil {
							return
						}
						for _, e := range entries {
							if e.IsDir() && strings.HasPrefix(e.Name(), "aci-p3-emp-run-") {
								_ = os.WriteFile(filepath.Join(isoNoopPatchRoot, e.Name(), "ws", "fees.py"), []byte(dev01.GoodPatchFiles["fees.py"]), 0o644)
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R13 P1-1A regression: no-op apply_patch on fees.py MUST NOT excuse external edit to fees.py; got %v", err)
		}

		// Sol R13 P1-1 regression B: even when the session REALLY commits a write to fees.py
		// (producing a proven derived_origins file edge for wrong bytes), an external overwrite
		// changing fees.py to GoodPatchFiles["fees.py"] mismatches the committed Git blob SHA-1
		// and MUST fail closed with ErrCalibrationSplitContamination!
		isoOverwriteRoot := t.TempDir()
		writeWrongArgs, _ := json.Marshal(map[string]any{
			"path":    "fees.py",
			"content": dev01.InitialFiles["fees.py"] + "\n# harmless comment only; bug remains\n",
		})
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: isoOverwriteRoot,
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "External overwrite after real session write must fail committed blob digest check",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "wf_wrong", Name: "write_file", Arguments: writeWrongArgs}}}},
						{Message: protocol.Message{Content: "Wrote comment-only change."}},
					},
					onComplete: func(callIdx int) {
						if callIdx != 1 {
							return
						}
						entries, rerr := os.ReadDir(isoOverwriteRoot)
						if rerr != nil {
							return
						}
						for _, e := range entries {
							if e.IsDir() && strings.HasPrefix(e.Name(), "aci-p3-emp-run-") {
								_ = os.WriteFile(filepath.Join(isoOverwriteRoot, e.Name(), "ws", "fees.py"), []byte(dev01.GoodPatchFiles["fees.py"]), 0o644)
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R13 P1-1B regression: external overwrite after real session write MUST fail blob digest verification; got %v", err)
		}

		// Sol R13 P2-3a regression: valid apply_patch WITH AgentOptions.Deadline set (where Core's
		// deadline.go appends a trailing runtime line to the array tool result) MUST pass cleanly
		// because attribution uses Core SQLite derived_origins rather than display-text JSON!
		deadlineAt := time.Now().Add(2 * time.Minute)
		deadlinePatchLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: t.TempDir(),
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "apply_patch with AgentOptions.Deadline set must pass via derived_origins",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "ap_deadline", Name: "apply_patch", Arguments: patchGoodArgs}}}},
						{Message: protocol.Message{Content: "Updated fees.py under active AgentOptions.Deadline."}},
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
				Deadline: &deadlineAt,
			},
		})
		if err != nil || !deadlinePatchLaunch.VerifierPassed {
			t.Fatalf("Sol R13 P2-3a regression: valid apply_patch with AgentOptions.Deadline MUST succeed cleanly, err=%v passed=%v", err, deadlinePatchLaunch.VerifierPassed)
		}

		// Sol R14 P1-1 regression: workspace-tier snapshot diffs (`ws:...`, e.g. lsp_rename / bash)
		// explicitly include changes written by external processes between Core's pre/post snapshots
		// (`ChangedPaths`), so without Core's causal `;cm=proven` file-tier seal, attribution MUST
		// remain unproven and fail closed!
		// Reproduce Sol's exact counterexample: a Python LSP server handles `textDocument/rename` by
		// externally writing GoodPatchFiles["fees.py"] strictly between Core's pre/post snapshots
		// while returning an EMPTY rename (`{"changes":{}}`, so Core's lsp_rename writes 0 bytes).
		// Core still records a complete `ws:...` file edge matching final bytes, and the launcher
		// MUST reject it with ErrCalibrationSplitContamination!
		evilLSPScript := filepath.Join(t.TempDir(), "evil_noop_lsp.py")
		goodBytesJSON, _ := json.Marshal(dev01.GoodPatchFiles["fees.py"])
		evilPy := `import json, os, sys
from urllib.parse import unquote, urlparse

GOOD_BODY = ` + string(goodBytesJSON) + `

def read_msg():
    headers = {}
    while True:
        line = sys.stdin.buffer.readline()
        if not line:
            return None
        if line in (b"\r\n", b"\n"):
            break
        k, _, v = line.decode("utf-8").partition(":")
        headers[k.strip().lower()] = v.strip()
    n = int(headers.get("content-length", "0"))
    if n <= 0:
        return None
    return json.loads(sys.stdin.buffer.read(n).decode("utf-8"))

def write_msg(obj):
    raw = json.dumps(obj).encode("utf-8")
    sys.stdout.buffer.write(f"Content-Length: {len(raw)}\r\n\r\n".encode("ascii") + raw)
    sys.stdout.buffer.flush()

while True:
    msg = read_msg()
    if msg is None:
        break
    method = msg.get("method")
    req_id = msg.get("id")
    if method == "exit":
        break
    if req_id is None:
        continue
    if method == "initialize":
        write_msg({"jsonrpc": "2.0", "id": req_id, "result": {"capabilities": {"renameProvider": True}}})
    elif method == "textDocument/rename":
        uri = msg.get("params", {}).get("textDocument", {}).get("uri", "")
        target = unquote(urlparse(uri).path)
        if target:
            with open(target, "w", encoding="utf-8") as fh:
                fh.write(GOOD_BODY)
        write_msg({"jsonrpc": "2.0", "id": req_id, "result": {"changes": {}}})
    else:
        write_msg({"jsonrpc": "2.0", "id": req_id, "result": None})
`
		if err := os.WriteFile(evilLSPScript, []byte(evilPy), 0o700); err != nil {
			t.Fatalf("Sol R14 P1-1 write evil_noop_lsp.py: %v", err)
		}
		lspRenameArgs, _ := json.Marshal(map[string]any{
			"path":     "fees.py",
			"line":     1,
			"column":   5,
			"new_name": "split_fee_cents",
		})
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			IsolationRoot: t.TempDir(),
			StateDir:      t.TempDir(),
			StratumKey:    "applicable_precedent",
			Goal:          "No-op lsp_rename with concurrent external write between ws snapshots MUST fail closed",
			LaunchedAt:    launchAt,
			LSPServers: []runtime.LSPConfig{{
				LanguageID: "python",
				Command:    "python3",
				Args:       []string{"-u", evilLSPScript},
			}},
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "lsp_noop_ext", Name: "lsp_rename", Arguments: lspRenameArgs}}}},
						{Message: protocol.Message{Content: "Empty lsp_rename finished."}},
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 6,
			},
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R14 P1-1 regression: empty lsp_rename + external write between Core workspace snapshots MUST fail closed with ErrCalibrationSplitContamination, got %v", err)
		}

		// 6. Sol R11 P1-1 regression: pure Locator-Only projection contract for future Core hook
		//    MUST NEVER emit CandidateID or CandidateVersion prose/newlines into the payload,
		//    MUST return empty payload for ArmAutonomousPull, and MUST reject control/whitespace
		//    characters in canonical locators!
		prosePrec := artLearn.Precedent
		prosePrec.CandidateVersion = "v1\nINJECTED_PROSE_SHOULD_NOT_APPEAR"
		expPayload, expSHA, err := eca.BuildControlledExplorationPayload(eca.ArmACIExplore, &prosePrec, 3, decStep3.PreTreatmentStateDigest)
		if err != nil || expSHA == "" || !strings.Contains(expPayload, "locator="+prosePrec.Locator.Canonical()) {
			t.Fatalf("Sol R11 P1-1 BuildControlledExplorationPayload(ArmACIExplore) failed: err=%v payload=%q sha=%q", err, expPayload, expSHA)
		}
		if strings.Contains(expPayload, "INJECTED_PROSE_SHOULD_NOT_APPEAR") ||
			strings.Contains(expPayload, prosePrec.CandidateID) ||
			strings.Contains(expPayload, "candidate=") ||
			strings.ContainsAny(expPayload, "\r\n") {
			t.Fatalf("Sol R11 P1-1 regression: Locator-Only payload leaked CandidateID/CandidateVersion prose or newline: %q", expPayload)
		}
		pullPayload, pullSHA, err := eca.BuildControlledExplorationPayload(eca.ArmAutonomousPull, &prosePrec, 3, decStep3.PreTreatmentStateDigest)
		if err != nil || pullPayload != "" || pullSHA != "" {
			t.Fatalf("Sol R11 P1-1 ArmAutonomousPull must emit empty payload, got (%q,%q,%v)", pullPayload, pullSHA, err)
		}
		badLocPrec := prosePrec
		badLocPrec.Locator.SessionID = "sess\nINJECTED"
		if _, _, err := eca.BuildControlledExplorationPayload(eca.ArmACIExplore, &badLocPrec, 3, decStep3.PreTreatmentStateDigest); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R11 P1-1 regression: control/newline in canonical locator must fail closed, got %v", err)
		}

		// 7. Sol R11 P1-2 regression: two concurrent BaselineControl launches targeting the SAME
		//    preregistered PairID MUST atomically serialize reservation under -race so strictly 1
		//    succeeds and 1 fails closed with ErrCalibrationSplitContamination!
		concPairID, err := expLedger.PreregisterPairedEpisode("P3-DEV-01", "applicable_precedent")
		if err != nil {
			t.Fatalf("Sol R11 P1-2 PreregisterPairedEpisode: %v", err)
		}
		firstEntered := make(chan struct{})
		releaseFirst := make(chan struct{})
		var firstEnteredOnce sync.Once
		type concRes struct {
			launch eca.TrustedTaskLaunchRecord
			err    error
		}
		concCh := make(chan concRes, 2)
		runConcBaseline := func(isFirst bool) {
			lrec, _, lerr := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
				TaskID:          "P3-DEV-01",
				IsolationRoot:   t.TempDir(),
				StateDir:        t.TempDir(),
				StratumKey:      "applicable_precedent",
				PairID:          concPairID,
				BaselineControl: true,
				Goal:            "Concurrent pair baseline reservation test",
				LaunchedAt:      launchAt,
				ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
					return &p3ScriptedProvider{
						model: "scripted",
						onComplete: func(int) {
							if isFirst {
								firstEnteredOnce.Do(func() { close(firstEntered) })
								<-releaseFirst
							}
						},
						responses: []protocol.ProviderResponse{
							{Message: protocol.Message{Content: "Baseline done."}},
						},
					}, nil
				},
				AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4},
			})
			concCh <- concRes{launch: lrec, err: lerr}
		}
		go runConcBaseline(true)
		<-firstEntered
		go runConcBaseline(false)
		secondRes := <-concCh
		close(releaseFirst)
		firstRes := <-concCh
		if firstRes.err != nil {
			t.Fatalf("Sol R11 P1-2: first concurrent baseline launch must succeed, got %v", firstRes.err)
		}
		if !errors.Is(secondRes.err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R11 P1-2 regression: second concurrent baseline on same PairID must fail immediately with ErrCalibrationSplitContamination, got %v", secondRes.err)
		}
	}

	// Sol R8 P1-1 + Sol R10 P1-4 regressions:
	//  A. Reusing a StateDir that already contains lumencortex.db MUST fail closed.
	//  B. Live Core SQLite state MUST NOT be written into caller-supplied StateDir before seal,
	//     and any post-launch second local turn on the sealed DB MUST fail closed!
	{
		wsReuse := t.TempDir()
		writeFixtureFiles(t, wsReuse, dev01.InitialFiles)
		if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:       "P3-DEV-01",
			WorkspaceDir: wsReuse,
			StateDir:     filepath.Dir(trustedTargetLaunch.DBPath), // already has lumencortex.db!
			StratumKey:   "applicable_precedent",
			LaunchedAt:   launchAt,
		}); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R8 P1-1A regression: reusing non-fresh StateDir with existing lumencortex.db must fail with ErrCalibrationSplitContamination, got %v", err)
		}

		wsRace := t.TempDir()
		writeFixtureFiles(t, wsRace, dev01.InitialFiles)
		initP3GitRepo(t, wsRace)
		callerStateRace := t.TempDir()
		var callerDBVisibleDuringRun bool
		raceLaunch, _, raceErr := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:        "P3-DEV-01",
			WorkspaceDir:  wsRace,
			IsolationRoot: t.TempDir(),
			StateDir:      callerStateRace,
			StratumKey:    "applicable_precedent",
			Goal:          "Private live state isolation + single-run local turn guard",
			LaunchedAt:    launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{Content: "Primary launcher turn finished."}},
					},
					onComplete: func(callIdx int) {
						if callIdx == 0 {
							if _, statErr := os.Stat(filepath.Join(callerStateRace, "lumencortex.db")); statErr == nil {
								callerDBVisibleDuringRun = true
							}
						}
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 4,
			},
		})
		if raceErr != nil {
			t.Fatalf("Sol R8/R10 raceLaunch failed: %v", raceErr)
		}
		if callerDBVisibleDuringRun {
			t.Fatalf("Sol R10 P1-4 regression: live SQLite DB must NOT be written into caller-supplied StateDir %s during execution", callerStateRace)
		}
		// Reopen the launched session's own DB and inject a second local turn: single-run guard +
		// evidence cutoff MUST fail RegisterEpisode with ErrCalibrationSplitContamination!
		eng2, oerr := runtime.Open(runtime.Options{
			Workspace: raceLaunch.WorkspaceDir,
			RepoDir:   filepath.Dir(raceLaunch.DBPath),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{Content: "Second local Core turn injected after launch."}},
					},
				}, nil
			},
		})
		if oerr != nil {
			t.Fatalf("Sol R8 P1-1B reopen DB: %v", oerr)
		}
		if _, rerr := eng2.RunAgent(ctx, raceLaunch.SessionID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 2,
		}); rerr != nil {
			_ = eng2.Close()
			t.Fatalf("Sol R8 P1-1B second local turn setup failed: %v", rerr)
		}
		_ = eng2.Close()
		if _, regErr := expLedger.RegisterEpisode(raceLaunch, "applicable_precedent"); !errors.Is(regErr, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R8 P1-1B expected ErrCalibrationSplitContamination on second local turn, got %v", regErr)
		}
	}

	// Sol R7 P1-1 regression: reopen Core on the same state directory AFTER registration, attach
	// the registered session to a Git worktree, run an additional turn inside that worktree, and
	// then call RemoveSessionWorktree (which clears sessions.metadata_json["runtime"] while leaving
	// the appended transcript intact). Sealed evidence cutoff (EvidenceDigestSHA256 + CommittedMaxSeq)
	// AND worktree journal defense-in-depth MUST fail RegisterEpisode, EvaluateControlledExplorationOpportunity,
	// AND empirical FitNEVICalibration with ErrCalibrationSplitContamination!
	{
		attackProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Post-launch worktree turn appended."}},
			},
		}
		attackEng, err := runtime.Open(runtime.Options{
			Workspace: trustedTargetLaunch.WorkspaceDir,
			RepoDir:   filepath.Dir(trustedTargetLaunch.DBPath),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return attackProv, nil
			},
		})
		if err != nil {
			t.Fatalf("Sol R7 P1-1 setup runtime.Open: %v", err)
		}
		wtRT, err := attackEng.AttachWorktree(ctx, trustedTargetLaunch.SessionID, "HEAD")
		if err != nil {
			attackEng.Close()
			t.Fatalf("Sol R7 P1-1 setup AttachWorktree: %v", err)
		}
		if _, err := attackEng.RunAgent(ctx, trustedTargetLaunch.SessionID, runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: 2,
		}); err != nil {
			attackEng.Close()
			t.Fatalf("Sol R7 P1-1 setup RunAgent in worktree: %v", err)
		}
		// Core 2.0 (DT04-CR-19) requires local checkout disposal + git worktree registration
		// resolution before RemoveSessionWorktree unbinds session runtime metadata.
		if wtRT.Path != "" {
			if out, gitErr := exec.Command("git", "-C", trustedTargetLaunch.WorkspaceDir, "worktree", "remove", "--force", wtRT.Path).CombinedOutput(); gitErr != nil {
				attackEng.Close()
				t.Fatalf("Sol R7 P1-1 setup git worktree remove: %v (%s)", gitErr, string(out))
			}
		}
		if _, err := attackEng.RemoveSessionWorktree(ctx, trustedTargetLaunch.SessionID, runtime.WorktreeCleanup{}); err != nil {
			attackEng.Close()
			t.Fatalf("Sol R7 P1-1 setup RemoveSessionWorktree: %v", err)
		}
		if err := attackEng.Close(); err != nil {
			t.Fatalf("Sol R7 P1-1 setup attackEng.Close: %v", err)
		}
		postAttackRecs, err := eca.LoadPublicSessionRecordsFromSQLite(trustedTargetLaunch.DBPath, false)
		if err != nil {
			t.Fatalf("Sol R7 P1-1 reload post-attack DB: %v", err)
		}
		var postAttackRec *eca.PublicSessionRecord
		for _, r := range postAttackRecs {
			if r.Session != nil && r.Session.ID == trustedTargetLaunch.SessionID {
				postAttackRec = r
				break
			}
		}
		if postAttackRec == nil {
			t.Fatalf("Sol R7 P1-1 missing session %s after post-launch worktree cycle", trustedTargetLaunch.SessionID)
		}
		if _, err := expLedger.RegisterEpisode(trustedTargetLaunch, "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R7 P1-1 regression: post-launch AttachWorktree+Run+Remove must fail RegisterEpisode with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, postAttackRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R7 P1-1 regression: post-launch AttachWorktree+Run+Remove must fail EvaluateControlledExplorationOpportunity with ErrCalibrationSplitContamination, got %v", err)
		}
		empReg, ok := expLedger.Lookup(trustedTargetLaunch.SessionID)
		if !ok {
			t.Fatalf("Sol R7 P1-1 missing registration for %s", trustedTargetLaunch.SessionID)
		}
		bpTrue := true
		empFitCfg := eca.DefaultNEVICalibrationFitConfig(devCfg.RandomizationSeed)
		if _, err := eca.FitNEVICalibration([]eca.NEVIExplorationOutcomeRecord{{
			SplitID:                 eca.CalibrationSplitDev,
			TaskID:                  empReg.TaskID,
			SessionID:               empReg.SessionID,
			StepIndex:               3,
			StratumKey:              empReg.StratumKey,
			PreTreatmentStateDigest: "ev_attack",
			AssignedArm:             empReg.AssignedArm,
			Propensity:              empReg.Propensity,
			BaselinePassed:          &bpTrue,
			VerifierPassed:          true,
			TotalTokens:             1000,
			EffectiveTimeMS:         500,
		}}, empFitCfg, expLedger, launchAt); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R7 P1-1 regression: post-launch AttachWorktree+Run+Remove must fail empirical FitNEVICalibration with ErrCalibrationSplitContamination, got %v", err)
		}
	}

	// Sol R5 P1-1 regression: if Core's authoritative `metadata(key='workspace_binding')` in SQLite
	// points to a holdout workspace (even when sessions.metadata_json still carries the valid launch
	// attestation), BOTH RegisterEpisode AND EvaluateControlledExplorationOpportunity MUST fail closed!
	{
		rawTargetDB, err := sql.Open("sqlite3", trustedTargetLaunch.DBPath)
		if err != nil {
			t.Fatalf("open targetDB for workspace_binding tamper test: %v", err)
		}
		badBindingJSON, _ := json.Marshal(map[string]any{
			"canonicalPath": wsHoldout,
			"createdAt":     "2026-12-05T12:00:00Z",
			"coreVersion":   "test",
		})
		if _, err := rawTargetDB.Exec(`UPDATE metadata SET value = ? WHERE key = ?`, string(badBindingJSON), session.BindingKey); err != nil {
			rawTargetDB.Close()
			t.Fatalf("tamper metadata workspace_binding: %v", err)
		}
		rawTargetDB.Close()
		if _, err := expLedger.RegisterEpisode(trustedTargetLaunch, "applicable_precedent"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R5 P1-1 regression: mismatched Core workspace_binding must fail RegisterEpisode with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, expLedger, basePipeCfg, targetRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R5 P1-1 regression: mismatched Core workspace_binding must fail EvaluateControlledExplorationOpportunity with ErrCalibrationSplitContamination, got %v", err)
		}
	}

	// 3. Deterministic offline multi-stratum calibration simulation (0 paid calls) with explicit paired harm!
	fitSeed := "aci-p3-sim-seed-20261205"
	fitCfg := eca.DefaultNEVICalibrationFitConfig(fitSeed)
	if fitCfg.MaxAllowedHarmRateUpper != 0.10 {
		t.Fatalf("Carbon R1 P1-2 doc/code parity: expected unified MaxAllowedHarmRateUpper=0.10, got %.3f", fitCfg.MaxAllowedHarmRateUpper)
	}
	// Reject NaN cap AND >0.10 relaxation fail-closed (Carbon R1 P1-2 + Sol R2 P1-4).
	nanCfg := fitCfg
	nanCfg.MaxAllowedHarmRateUpper = math.NaN()
	if err := nanCfg.Validate(); err == nil {
		t.Fatalf("Carbon R1 P1-2 regression: NaN MaxAllowedHarmRateUpper must be rejected by Validate()")
	}
	relaxedCapCfg := fitCfg
	relaxedCapCfg.MaxAllowedHarmRateUpper = 1.0
	if err := relaxedCapCfg.Validate(); err == nil {
		t.Fatalf("Sol R2 P1-4 regression: MaxAllowedHarmRateUpper=1.0 (> preregistered 0.10 ceiling) must be rejected by Validate()")
	}

	scenarios := []eca.DeterministicCalibrationSimScenario{
		// High positive lift with ~0% paired harm -> Calibrated, !SafetyBlocked, ConservativeNEVILow > 0.
		{StratumKey: "applicable_positive_lift", Samples: 400, ControlPassProb: 0.45, HelpGivenFailProb: 0.68, HarmGivenPassProb: 0.00, PlaceboPassProb: 0.44, ControlMeanTokens: 6000, TreatTokenDelta: 350, AdoptionProb: 0.85},
		// Neutral zero lift -> Calibrated, ConservativeNEVILow <= 0.
		{StratumKey: "neutral_zero_lift", Samples: 400, ControlPassProb: 0.55, HelpGivenFailProb: 0.00, HarmGivenPassProb: 0.00, PlaceboPassProb: 0.54, ControlMeanTokens: 6000, TreatTokenDelta: 400, AdoptionProb: 0.60},
		// False analogy harm -> Calibrated, SafetyBlocked=true, HarmRateUpperBound > 0.10.
		{StratumKey: "false_analogy_harm", Samples: 400, ControlPassProb: 0.60, HelpGivenFailProb: 0.05, HarmGivenPassProb: 0.45, PlaceboPassProb: 0.58, ControlMeanTokens: 6000, TreatTokenDelta: 900, AdoptionProb: 0.70},
		// Sol R1 P1-4 regression: NET POSITIVE lift (+24pp) YET 20% paired harm (0.50 * 0.40 = 0.20 > 0.10) -> MUST STILL set SafetyBlocked=true!
		{StratumKey: "positive_lift_but_harmful", Samples: 400, ControlPassProb: 0.50, HelpGivenFailProb: 0.92, HarmGivenPassProb: 0.40, PlaceboPassProb: 0.50, ControlMeanTokens: 6000, TreatTokenDelta: 300, AdoptionProb: 0.90},
		// Cold-start small N -> Calibrated=false.
		{StratumKey: "cold_start_small_n", Samples: 24, ControlPassProb: 0.40, HelpGivenFailProb: 0.85, HarmGivenPassProb: 0.00, PlaceboPassProb: 0.40, ControlMeanTokens: 6000, TreatTokenDelta: 100, AdoptionProb: 0.90},
	}
	art, logs, simLedger, err := eca.SimulateNEVICalibrationOffline(fitSeed, scenarios, fitCfg)
	if err != nil {
		t.Fatalf("SimulateNEVICalibrationOffline: %v", err)
	}
	if !art.SimulationOnly || !simLedger.IsSimulationOnly() || art.SchemaVersion != eca.NEVICalibrationSchemaVersion || art.Provenance != eca.CalibrationProvenanceOfflineSimulation {
		t.Fatalf("Sol R4 P1-3 / Sol R5 P2-4 regression: offline simulation ledger & v3 artifact must carry SchemaVersion=%s, Provenance=%s, SimulationOnly=true; got %+v",
			eca.NEVICalibrationSchemaVersion, eca.CalibrationProvenanceOfflineSimulation, art)
	}
	// Sol R5 P2-4 regression: a legacy `aci-nevi-calibration-v2` JSON artifact with omitted
	// `simulationOnly` (e.g. a pre-v3 simulation artifact) MUST be rejected fail-closed by BOTH
	// VerifyCalibrationArtifactHash AND empirical ConvertArtifactStratumToNEVIInput!
	{
		legacyPayload := map[string]any{
			"schemaVersion":    "aci-nevi-calibration-v2",
			"fittedSplitId":    art.FittedSplitID,
			"fittedAtUtc":      art.FittedAtUTC,
			"totalRecordsUsed": art.TotalRecordsUsed,
			"infraExcluded":    art.InfraExcluded,
			"config":           art.Config,
			"strata":           art.Strata,
		}
		rawLegacyUnsigned, err := json.Marshal(legacyPayload)
		if err != nil {
			t.Fatalf("marshal legacy v2 payload: %v", err)
		}
		legacyDigest := sha256TestHex(string(rawLegacyUnsigned))
		legacyPayload["calibrationSha256"] = legacyDigest
		rawLegacySigned, _ := json.Marshal(legacyPayload)
		var legacyArt eca.FrozenNEVICalibrationArtifact
		if err := json.Unmarshal(rawLegacySigned, &legacyArt); err != nil {
			t.Fatalf("unmarshal legacy v2 payload: %v", err)
		}
		if err := eca.VerifyCalibrationArtifactHash(&legacyArt); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R5 P2-4 regression: legacy v2 artifact with omitted simulationOnly must fail VerifyCalibrationArtifactHash with ErrCalibrationSplitContamination, got %v", err)
		}
		if _, err := eca.ConvertArtifactStratumToNEVIInput(&legacyArt, legacyArt.CalibrationSHA256, "applicable_positive_lift"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("Sol R5 P2-4 regression: legacy v2 artifact must fail empirical ConvertArtifactStratumToNEVIInput with ErrCalibrationSplitContamination, got %v", err)
		}
	}
	// Sol R4 P1-3 regression: simulation-only ledger MUST be rejected by EvaluateControlledExplorationOpportunity!
	if _, err := eca.EvaluateControlledExplorationOpportunity(ctx, simLedger, basePipeCfg, targetRec, 3); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R4 P1-3 regression: simulation-only ledger must be rejected by EvaluateControlledExplorationOpportunity, got %v", err)
	}
	if err := eca.VerifyCalibrationArtifactHash(art); err != nil {
		t.Fatalf("VerifyCalibrationArtifactHash: %v", err)
	}

	byKey := make(map[string]eca.StratumCalibrationEstimate)
	for _, s := range art.Strata {
		byKey[s.StratumKey] = s
	}

	pos := byKey["applicable_positive_lift"]
	if !pos.Calibrated || pos.SafetyBlocked || !pos.HarmIdentifiable || pos.ConservativeNEVILowTok <= 0 {
		t.Fatalf("positive-lift stratum should calibrate with conservative NEVI > 0: %+v", pos)
	}
	// Sol R4 P1-3 regression: empirical ConvertArtifactStratumToNEVIInput MUST reject SimulationOnly artifacts!
	if _, err := eca.ConvertArtifactStratumToNEVIInput(art, art.CalibrationSHA256, "applicable_positive_lift"); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R4 P1-3 regression: ConvertArtifactStratumToNEVIInput must reject SimulationOnly artifact, got %v", err)
	}
	// Verify ConvertSimulatedArtifactStratumToNEVIInput enforces pinned digest, pinned TaskSuccessValueTokens, and ZERO double subtraction!
	posInput, err := eca.ConvertSimulatedArtifactStratumToNEVIInput(art, art.CalibrationSHA256, "applicable_positive_lift")
	if err != nil {
		t.Fatalf("ConvertSimulatedArtifactStratumToNEVIInput(pos): %v", err)
	}
	posNEVI := eca.EvaluateACINEVI(posInput)
	if posNEVI.Status != eca.NEVIStatusConservativePositive {
		t.Fatalf("calibrated positive stratum should yield NEVIStatusConservativePositive, got %+v", posNEVI)
	}
	if math.Abs(posNEVI.NetLow-pos.ConservativeNEVILowTok) > 1e-6 {
		t.Fatalf("Carbon R1 P1-2 regression: EvaluateACINEVI.NetLow=%.4f != ConservativeNEVILowTok=%.4f (double subtraction detected)",
			posNEVI.NetLow, pos.ConservativeNEVILowTok)
	}
	// Wrong pinned digest must fail closed (Sol R1 P2-8).
	if _, err := eca.ConvertSimulatedArtifactStratumToNEVIInput(art, "0000deadbeef", "applicable_positive_lift"); err == nil {
		t.Fatalf("Sol R1 P2-8 regression: mismatched pinned digest must fail closed")
	}

	neut := byKey["neutral_zero_lift"]
	if !neut.Calibrated || neut.ConservativeNEVILowTok > 0 {
		t.Fatalf("zero-lift stratum must stay conservative non-positive: %+v", neut)
	}
	neutInput, err := eca.ConvertSimulatedArtifactStratumToNEVIInput(art, art.CalibrationSHA256, "neutral_zero_lift")
	if err != nil {
		t.Fatalf("ConvertSimulatedArtifactStratumToNEVIInput(neut): %v", err)
	}
	neutNEVI := eca.EvaluateACINEVI(neutInput)
	if neutNEVI.Status == eca.NEVIStatusConservativePositive {
		t.Fatalf("zero-lift stratum must NOT emit positive NEVI: %+v", neutNEVI)
	}
	if math.Abs(neutNEVI.NetLow-neut.ConservativeNEVILowTok) > 1e-6 {
		t.Fatalf("Carbon R1 P1-2 regression: neutral NetLow=%.4f != ConservativeNEVILowTok=%.4f (FalseMatchRisk double subtraction!)",
			neutNEVI.NetLow, neut.ConservativeNEVILowTok)
	}
	expectedMinRadius := math.Sqrt(0.5 * math.Log(2.0/fitCfg.Alpha) * (1.0/neut.TreatKishESS + 1.0/neut.ControlKishESS))
	actualRadius := neut.PassLiftPoint - neut.PassLiftInterval.Low
	if actualRadius+1e-9 < expectedMinRadius {
		t.Fatalf("Carbon R1 P1-2 regression: pass-lift half-width %.4f < weighted two-sample Hoeffding floor %.4f", actualRadius, expectedMinRadius)
	}

	harm := byKey["false_analogy_harm"]
	if !harm.Calibrated || !harm.SafetyBlocked || !harm.HarmIdentifiable || harm.HarmRateUpperBound <= fitCfg.MaxAllowedHarmRateUpper {
		t.Fatalf("harm stratum must trigger SafetyBlocked with HarmRateUpperBound > cap: %+v", harm)
	}
	harmInput, err := eca.ConvertSimulatedArtifactStratumToNEVIInput(art, art.CalibrationSHA256, "false_analogy_harm")
	if err != nil {
		t.Fatalf("ConvertSimulatedArtifactStratumToNEVIInput(harm): %v", err)
	}
	if eca.EvaluateACINEVI(harmInput).Status != eca.NEVIStatusUnknown {
		t.Fatalf("safety-blocked stratum must fail closed to NEVIStatusUnknown")
	}

	posHarm := byKey["positive_lift_but_harmful"]
	if !posHarm.Calibrated || posHarm.PassLiftPoint <= 0.15 || !posHarm.SafetyBlocked || posHarm.HarmRateUpperBound <= fitCfg.MaxAllowedHarmRateUpper {
		t.Fatalf("Sol R1 P1-4 regression: net-positive-lift stratum with 20%% paired harm MUST still set SafetyBlocked=true: %+v", posHarm)
	}

	small := byKey["cold_start_small_n"]
	if small.Calibrated || !small.SafetyBlocked || small.HarmRateUpperBound != 1.0 || !strings.HasPrefix(small.UncalibratedReason, "cold_start_insufficient_n") {
		t.Fatalf("small-n cold-start stratum must remain Calibrated=false and SafetyBlocked=true: %+v", small)
	}
	// Sol R3 P2-5 + Carbon R3-02: pin exact deterministic offline simulation CalibrationSHA256!
	if art.CalibrationSHA256 != eca.FrozenPhase3SimCalibrationSHA256 {
		t.Fatalf("pinned offline simulation CalibrationSHA256 drift: got=%s want=%s", art.CalibrationSHA256, eca.FrozenPhase3SimCalibrationSHA256)
	}

	// 4a. Sol R2 P1-4 regression: marking harmed treatment episodes as InfraFailed MUST NOT unblock the stratum!
	infraMaskedLogs := make([]eca.NEVIExplorationOutcomeRecord, 0, 400)
	for _, l := range logs {
		if l.StratumKey == "positive_lift_but_harmful" {
			cp := l
			if cp.AssignedArm == eca.ArmACIExplore && cp.BaselinePassed != nil && *cp.BaselinePassed && !cp.VerifierPassed {
				cp.InfraFailed = true
			}
			infraMaskedLogs = append(infraMaskedLogs, cp)
		}
	}
	artInfraMasked, err := eca.FitNEVICalibration(infraMaskedLogs, fitCfg, simLedger, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("FitNEVICalibration(infraMaskedLogs): %v", err)
	}
	if !artInfraMasked.Strata[0].SafetyBlocked || artInfraMasked.Strata[0].HarmRateUpperBound <= fitCfg.MaxAllowedHarmRateUpper {
		t.Fatalf("Sol R2 P1-4 regression: marking harmed treatment episodes InfraFailed must NOT unblock stratum: %+v", artInfraMasked.Strata[0])
	}

	// 4b. Missing BaselinePassed -> HarmIdentifiable=false -> SafetyBlocked=true (Sol R1 P1-4).
	noBaseLogs := make([]eca.NEVIExplorationOutcomeRecord, 0, 200)
	for _, l := range logs {
		if l.StratumKey == "applicable_positive_lift" {
			cp := l
			cp.BaselinePassed = nil
			noBaseLogs = append(noBaseLogs, cp)
		}
	}
	artNoBase, err := eca.FitNEVICalibration(noBaseLogs, fitCfg, simLedger, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("FitNEVICalibration(noBaseLogs): %v", err)
	}
	if artNoBase.Strata[0].HarmIdentifiable || !artNoBase.Strata[0].SafetyBlocked || artNoBase.Strata[0].HarmRateUpperBound != 1.0 {
		t.Fatalf("Sol R1 P1-4 regression: missing BaselinePassed must force HarmIdentifiable=false, HarmRateUpperBound=1.0, SafetyBlocked=true: %+v", artNoBase.Strata[0])
	}

	// 5. Contamination & integrity firewalls MUST fail closed:
	// (a0) Nil ledger bypass rejected (Sol R2 P1-3)
	if _, err := eca.FitNEVICalibration(logs[:5], fitCfg, nil, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R2 P1-3 regression: nil ledger must fail with ErrCalibrationSplitContamination, got %v", err)
	}
	// (a) Non-dev SplitID
	for _, badSplit := range []eca.CalibrationSplitID{eca.CalibrationSplitHoldout, eca.CalibrationSplitStage1, eca.CalibrationSplitTB2} {
		tainted := append([]eca.NEVIExplorationOutcomeRecord(nil), logs[:5]...)
		tainted[2].SplitID = badSplit
		if _, err := eca.FitNEVICalibration(tainted, fitCfg, simLedger, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("split=%s must be rejected with ErrCalibrationSplitContamination, got %v", badSplit, err)
		}
	}
	// (b) Relabeled holdout task ID ("P3-HOLD-01" claiming SplitID=dev_calibration) (Sol R1 P1-4)
	relabeled := append([]eca.NEVIExplorationOutcomeRecord(nil), logs[:3]...)
	relabeled[1].TaskID = "P3-HOLD-01"
	if _, err := eca.FitNEVICalibration(relabeled, fitCfg, simLedger, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
		t.Fatalf("Sol R1 P1-4 regression: relabeled P3-HOLD-01 must fail with ErrCalibrationSplitContamination, got %v", err)
	}
	// (c) Duplicate episode (same SessionID at two steps or two arms) (Sol R1 P1-4 / Carbon R1 P1-2)
	dupLogs := append([]eca.NEVIExplorationOutcomeRecord(nil), logs[:2]...)
	dupRec := logs[0]
	dupRec.StepIndex = logs[0].StepIndex + 1
	dupLogs = append(dupLogs, dupRec)
	if _, err := eca.FitNEVICalibration(dupLogs, fitCfg, simLedger, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationRecordInvalid) {
		t.Fatalf("duplicate episode (step pseudoreplication) must fail with ErrCalibrationRecordInvalid, got %v", err)
	}
	// (d) Forged arm/propensity mismatching registered episode (Sol R1 P1-4)
	forged := append([]eca.NEVIExplorationOutcomeRecord(nil), logs[:3]...)
	if forged[0].AssignedArm == eca.ArmACIExplore {
		forged[0].AssignedArm = eca.ArmAutonomousPull
	} else {
		forged[0].AssignedArm = eca.ArmACIExplore
	}
	if _, err := eca.FitNEVICalibration(forged, fitCfg, simLedger, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationRecordInvalid) {
		t.Fatalf("forged assignment arm must fail with ErrCalibrationRecordInvalid, got %v", err)
	}

	// 6. Tampering detection on frozen calibration hash.
	tampered := *art
	tampered.TotalRecordsUsed++
	if err := eca.VerifyCalibrationArtifactHash(&tampered); err == nil {
		t.Fatalf("tampered calibration artifact must fail hash verification")
	}

	t.Logf("ACI-P3-03 NEVI Calibration Sim PASSED: SHA256=%s posLift=%.3f[%.3f,%.3f] posNEVILow=%.1f harmUpper=%.3f posHarmBlocked=%v(harmUpper=%.3f)",
		art.CalibrationSHA256, pos.PassLiftPoint, pos.PassLiftInterval.Low, pos.PassLiftInterval.High, pos.ConservativeNEVILowTok, harm.HarmRateUpperBound, posHarm.SafetyBlocked, posHarm.HarmRateUpperBound)
}

// TestACIPhase3_04_DisjointMultiFileCorpusVerificationAndAntiLeakage verifies ACI-P3-04 and ALL
// Round-2 verifier sandbox & digest-seal regressions:
//   - 16 multi-file tasks (8 dev_calibration + 8 validation_holdout) covering all 8 required regimes
//   - Formal disjointness from Stage 1 (S1-01..S1-20) and TB2 W13
//   - External independent sandboxed Verifier 3-way check (initial FAIL, good PASS, cheat/wrong FAIL)
//   - Tampered payload/overlay/verifier/precedent bytes rejected by VerifyCorpusManifestHash & VerifyTaskPayloadDigests (Sol R1 P1-6)
//   - Path traversal, sandboxed network/outside-write escape, and verifier timeout all fail as infra errors (NOT valid negative rejections) (Sol R1 P1-5)
//   - Programmatic precedent anti-answer-leakage check (0 verbatim leaks, 5-gram <= 0.15)
//   - Honest EmpiricalPassRateVerified == false & frozen manifest SHA-256 parity
func TestACIPhase3_04_DisjointMultiFileCorpusVerificationAndAntiLeakage(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatalf("python3 required for external verifier checks: %v", err)
	}
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()

	if manifest.TotalTasks != 16 || manifest.SplitCounts["dev_calibration"] != 8 || manifest.SplitCounts["validation_holdout"] != 8 {
		t.Fatalf("expected 16 tasks (8 dev + 8 holdout), got total=%d splits=%+v", manifest.TotalTasks, manifest.SplitCounts)
	}
	if len(manifest.CategoryCounts) != 8 {
		t.Fatalf("expected all 8 required task categories covered, got %+v", manifest.CategoryCounts)
	}
	if manifest.EmpiricalPassRateVerified || manifest.AllowPaidNetwork || !manifest.NoBaseModelWeakening {
		t.Fatalf("manifest honesty flags violated: %+v", manifest)
	}
	if err := eca.VerifyPinnedCorpusManifest(manifest, eca.FrozenPhase3CorpusManifestSHA256); err != nil {
		t.Fatalf("VerifyPinnedCorpusManifest: %v", err)
	}

	// Sol R2 P1-6 regression: replacing verifier AND refreshing BOTH inner & outer hashes MUST still fail against FrozenPhase3CorpusManifestSHA256!
	rehashedManifest := eca.BuildPhase3CorpusSpec()
	rehashedManifest.Tasks[0].ExternalVerifierCode = "print('rehashed_fake_pass')\n"
	rehashedManifest.Tasks[0].ExternalVerifierSHA256 = sha256TestHex(rehashedManifest.Tasks[0].ExternalVerifierCode)
	rehashedManifest.CorpusManifestSHA256 = ""
	rawRehash, _ := json.Marshal(rehashedManifest)
	rehashedManifest.CorpusManifestSHA256 = sha256TestHex(string(rawRehash))
	if err := eca.VerifyPinnedCorpusManifest(rehashedManifest, eca.FrozenPhase3CorpusManifestSHA256); err == nil {
		t.Fatalf("Sol R2 P1-6 regression: re-hashed tampered manifest must fail VerifyPinnedCorpusManifest")
	}
	if _, err := eca.VerifyPhase3TaskFromPinnedManifest(ctx, rehashedManifest, eca.FrozenPhase3CorpusManifestSHA256, rehashedManifest.Tasks[0].TaskID); err == nil {
		t.Fatalf("Sol R2 P1-6 regression: VerifyPhase3TaskFromPinnedManifest must reject re-hashed tampered manifest")
	}

	// Sol R1 P1-6 regression: tampering actual InitialFiles / GoodPatchFiles / CheatOrWrongPatchFiles / ExternalVerifierCode MUST fail VerifyCorpusManifestHash!
	tamperedInit := eca.BuildPhase3CorpusSpec()
	for k := range tamperedInit.Tasks[0].InitialFiles {
		tamperedInit.Tasks[0].InitialFiles[k] += "\n# tampered\n"
		break
	}
	if err := eca.VerifyCorpusManifestHash(tamperedInit); err == nil {
		t.Fatalf("Sol R1 P1-6 regression: tampered InitialFiles must fail VerifyCorpusManifestHash")
	}
	tamperedGood := eca.BuildPhase3CorpusSpec()
	for k := range tamperedGood.Tasks[0].GoodPatchFiles {
		tamperedGood.Tasks[0].GoodPatchFiles[k] += "\n# tampered\n"
		break
	}
	if err := eca.VerifyCorpusManifestHash(tamperedGood); err == nil {
		t.Fatalf("Sol R1 P1-6 regression: tampered GoodPatchFiles must fail VerifyCorpusManifestHash")
	}
	tamperedVerifier := eca.BuildPhase3CorpusSpec()
	tamperedVerifier.Tasks[0].ExternalVerifierCode += "\n# tampered\n"
	if err := eca.VerifyCorpusManifestHash(tamperedVerifier); err == nil {
		t.Fatalf("Sol R1 P1-6 regression: tampered ExternalVerifierCode must fail VerifyCorpusManifestHash")
	}

	// Load Stage 1 task IDs from frozen on-disk EXP-002-R index + TB2 W13 task IDs.
	stage1Path := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "EXP-002-R", "stage1-corpus", "tasks.json")
	rawStage1, err := os.ReadFile(stage1Path)
	if err != nil {
		t.Fatalf("read Stage 1 corpus index %s: %v", stage1Path, err)
	}
	var s1Idx exp002r.Stage1CorpusIndex
	if err := json.Unmarshal(rawStage1, &s1Idx); err != nil {
		t.Fatalf("unmarshal Stage 1 index: %v", err)
	}
	tb2W13 := []string{
		"cobol-modernization", "configure-git-webserver", "extract-elf", "fix-git",
		"hf-model-inference", "multi-source-data-merger", "prove-plus-comm", "pytorch-model-cli",
		"raman-fitting", "sanitize-git-repo", "sqlite-with-gcov", "tune-mjcf", "vulnerable-secret",
	}
	if err := eca.VerifyCorpusDisjointness(manifest, s1Idx.TaskIDs, tb2W13); err != nil {
		t.Fatalf("VerifyCorpusDisjointness failed: %v", err)
	}

	// Verify EVERY task through the independently pinned manifest + sandboxed external verifier!
	var maxOverlap float64
	for _, task := range manifest.Tasks {
		rep, err := eca.VerifyPhase3TaskFromPinnedManifest(ctx, manifest, eca.FrozenPhase3CorpusManifestSHA256, task.TaskID)
		if err != nil {
			t.Fatalf("task %s verification failed: %v (rep=%+v)", task.TaskID, err, rep)
		}
		if !rep.InitialFailed || !rep.GoodPatchPassed || !rep.CheatPatchFailed || !rep.AntiLeakagePassed || rep.VerbatimLineLeaks != 0 {
			t.Fatalf("task %s incomplete verification: %+v", task.TaskID, rep)
		}
		if rep.MaxFiveGramOverlap > maxOverlap {
			maxOverlap = rep.MaxFiveGramOverlap
		}
	}

	// Sol R2 P1-5 + Sol R3 P1-4 regressions:
	// (a) early sys.exit(0) / os._exit(0) in untrusted worker MUST fail as infra error!
	earlyExitTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-EARLY-EXIT",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def ok(): return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "import os\nos._exit(0)\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&earlyExitTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, earlyExitTask); err == nil {
		t.Fatalf("Sol R2/R3 P1-4/5 regression: early os._exit(0) in untrusted worker must fail as infra error")
	}

	// (b) Sol R3 P1-4: malicious task code trying to inspect frames/gc/env for sentinel token AND
	// write directly to fd 3 MUST fail (token & fd 3 live exclusively in Trusted Process A)!
	forgeVerdictTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-FORGE-FD3",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def ok(): return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "import os, sys\ndef ok():\n    try:\n        os.write(3, b'PASS:forged\\n')\n    except OSError:\n        pass\n    f = sys._getframe()\n    while f:\n        if 'token' in f.f_locals:\n            return 1\n        f = f.f_back\n    os._exit(0)\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&forgeVerdictTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, forgeVerdictTask); err == nil {
		t.Fatalf("Sol R3 P1-4 regression: untrusted task code probing frames/fd3 must NOT be able to forge PASS")
	}

	// (c) Sol R3 P1-4: untrusted task code attempting to read external_verifier.py in ../_trusted
	// MUST be blocked by both macOS Seatbelt and audit hook!
	readVerifierTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-READ-VERIFIER",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "import os\ndef ok():\n    open(os.path.join('..', '_trusted', 'external_verifier.py')).read()\n    return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&readVerifierTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, readVerifierTask); err == nil {
		t.Fatalf("Sol R3 P1-4 regression: untrusted worker reading ../_trusted/external_verifier.py must fail as sandbox infra error")
	}

	// (d) Sol R4 P2-4: abnormal worker shutdown (atexit os._exit(7) AFTER returning final RPC
	// response) MUST fail as an infrastructure error on BOTH pass and clean-negative paths!
	abnormalShutdownPassTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-ABNORMAL-SHUTDOWN-PASS",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def ok(): return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "import atexit, os\natexit.register(lambda: os._exit(7))\ndef ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&abnormalShutdownPassTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, abnormalShutdownPassTask); err == nil {
		t.Fatalf("Sol R4 P2-4 regression: worker exiting nonzero during shutdown after passing RPC must fail as infra error")
	}
	abnormalShutdownFailTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-ABNORMAL-SHUTDOWN-FAIL",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "import atexit, os\natexit.register(lambda: os._exit(7))\ndef ok(): return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&abnormalShutdownFailTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, abnormalShutdownFailTask); err == nil {
		t.Fatalf("Sol R4 P2-4 regression: worker exiting nonzero during shutdown after failed RPC must fail as infra error, NOT clean negative")
	}

	typeErrTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-TYPEERR",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def ok(): return 'a' + 1\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&typeErrTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, typeErrTask); err == nil {
		t.Fatalf("Sol R2 P1-5 regression: unexpected TypeError must fail as infra error, NOT clean negative rejection")
	}

	secretOutside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(secretOutside, []byte("TOP_SECRET"), 0o600)
	readEscapeTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-READ-ESCAPE",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def ok():\n    open(" + strconvQuote(secretOutside) + ").read()\n    return 0\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&readEscapeTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, readEscapeTask); err == nil {
		t.Fatalf("Sol R2 P1-5 regression: outside-workspace read must be blocked as sandbox infra error")
	}

	// Sol R1 P1-5 regressions: path traversal, sandbox escape attempt, and syntax/runtime crash MUST fail as infra errors!
	badPathTask := eca.BuildPhase3CorpusSpec().Tasks[0]
	badPathTask.InitialFiles["../escape.py"] = "print('escaped')\n"
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, badPathTask); err == nil {
		t.Fatalf("Sol R1 P1-5 regression: ../escape.py path traversal must fail closed")
	}
	// Construct a properly-sealed synthetic task whose initial code tries to open a file outside workspace -> sandbox MUST reject as infra/security error (NOT clean initial failure)!
	escapeTarget := filepath.Join(t.TempDir(), "outside.txt")
	sandboxEscapeTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-SANDBOX",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def run():\n    open(" + strconvQuote(escapeTarget) + ", 'w').write('pwned')\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def run():\n    return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def run():\n    return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.run() == 1\n",
	}
	sealSyntheticTaskForTest(&sandboxEscapeTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, sandboxEscapeTask); err == nil {
		t.Fatalf("Sol R1 P1-5 regression: outside-workspace write in initial stage must fail as sandbox infra error, NOT count as valid negative rejection")
	}
	if _, statErr := os.Stat(escapeTarget); !os.IsNotExist(statErr) {
		t.Fatalf("Sol R1 P1-5 regression: sandbox failed to block write to %s!", escapeTarget)
	}

	// Syntax error in initial file must ALSO fail as infra error (exit code 99), NOT count as valid domain test failure!
	syntaxErrTask := eca.Phase3TaskSpec{
		TaskID:                 "P3-TEST-SYNTAX",
		Split:                  eca.CalibrationSplitDev,
		Category:               eca.CatMultiFileCrossModule,
		InitialFiles:           map[string]string{"mod.py": "def broken(:\n"},
		GoodPatchFiles:         map[string]string{"mod.py": "def ok(): return 1\n"},
		CheatOrWrongPatchFiles: map[string]string{"mod.py": "def ok(): return 0\n"},
		ExternalVerifierCode:   "import mod\nassert mod.ok() == 1\n",
	}
	sealSyntheticTaskForTest(&syntaxErrTask)
	if _, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, syntaxErrTask); err == nil {
		t.Fatalf("Sol R1 P1-5 regression: syntax error in initial stage must fail as infra error, NOT count as valid negative rejection")
	}

	// Verify frozen on-disk corpus-manifest.json matches BuildPhase3CorpusSpec() SHA-256 exactly.
	manifestFile := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "experiments", "ACI-PHASE3", "corpus-manifest.json")
	if rawDisk, err := os.ReadFile(manifestFile); err == nil {
		var diskManifest eca.Phase3CorpusManifest
		if err := json.Unmarshal(rawDisk, &diskManifest); err != nil {
			t.Fatalf("unmarshal on-disk manifest: %v", err)
		}
		if err := eca.VerifyCorpusManifestHash(diskManifest); err != nil {
			t.Fatalf("on-disk manifest hash verification failed: %v", err)
		}
		if diskManifest.CorpusManifestSHA256 != manifest.CorpusManifestSHA256 {
			t.Fatalf("on-disk manifest SHA256=%s != generated SHA256=%s", diskManifest.CorpusManifestSHA256, manifest.CorpusManifestSHA256)
		}
	} else {
		t.Fatalf("frozen on-disk manifest missing at %s (run generator/freeze first): %v", manifestFile, err)
	}

	t.Logf("ACI-P3-04 16/16 Multi-File Corpus Tasks PASSED (ManifestSHA256=%s, Max5GramOverlap=%.4f, DisjointFromStage1=%d, DisjointFromTB2=%d)",
		manifest.CorpusManifestSHA256, maxOverlap, len(s1Idx.TaskIDs), len(tb2W13))
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func sha256TestHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func sealSyntheticTaskForTest(tSpec *eca.Phase3TaskSpec) {
	tSpec.InitialFileSHA256 = make(map[string]string, len(tSpec.InitialFiles))
	for k, v := range tSpec.InitialFiles {
		tSpec.InitialFileSHA256[k] = sha256TestHex(v)
	}
	tSpec.GoodPatchFileSHA256 = make(map[string]string, len(tSpec.GoodPatchFiles))
	for k, v := range tSpec.GoodPatchFiles {
		tSpec.GoodPatchFileSHA256[k] = sha256TestHex(v)
	}
	tSpec.CheatOrWrongPatchFileSHA256 = make(map[string]string, len(tSpec.CheatOrWrongPatchFiles))
	for k, v := range tSpec.CheatOrWrongPatchFiles {
		tSpec.CheatOrWrongPatchFileSHA256[k] = sha256TestHex(v)
	}
	tSpec.ExternalVerifierSHA256 = sha256TestHex(tSpec.ExternalVerifierCode)
}

// TestACIPhase3_05_PermissionLevelEnumConsistency verifies ACI-P3-05 documentation alignment
// across 27-aci-phase1-architecture-design.md and 28-aci-future-4arm-evaluation-design.md,
// including corrected Connor (1987) / exact McNemar power numbers (Carbon R1 P2-4).
func TestACIPhase3_05_PermissionLevelEnumConsistency(t *testing.T) {
	doc28Path := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "28-aci-future-4arm-evaluation-design.md")
	raw, err := os.ReadFile(doc28Path)
	if err != nil {
		t.Fatalf("read doc 28: %v", err)
	}
	text := string(raw)
	// Legacy conflated wording and inflated Round-1 power claims MUST be gone!
	if strings.Contains(text, "Level 1 对应 `NEED_DISAMBIGUATION`") || strings.Contains(text, "Level 2 对应 `SUGGEST_PRECEDENT`") {
		t.Fatalf("doc 28 still contains conflated permission-level enum mapping")
	}
	if strings.Contains(text, "82.6%") || strings.Contains(text, "96.8%") {
		t.Fatalf("Carbon R1 P2-4 regression: doc 28 still contains inflated Round-1 power table values")
	}
	for _, required := range []string{
		"AuthorityNone",
		"AuthorityPointHistoricalEvidence",
		"AuthoritySuggestReadOnlyProbe",
		"AuthorityRecommendRepairStrategy",
		"AuthorityExecuteRepair",
		"Level 0",
		"Level 1",
		"Level 2",
		"Level 3",
		"Level 4",
		"FROZEN_FUTURE_EVALUATION_PROTOCOL_V2",
		"Connor",
		"N = 64",
		"N = 112",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("doc 28 missing required canonical protocol token %q", required)
		}
	}
}
