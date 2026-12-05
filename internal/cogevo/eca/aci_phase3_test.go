package eca_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

type p3ScriptedProvider struct {
	model     string
	responses []protocol.ProviderResponse
	idx       int
}

func (p *p3ScriptedProvider) Model() string {
	if p.model != "" {
		return p.model
	}
	return "offline-scripted"
}

func (p *p3ScriptedProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if p.idx >= len(p.responses) {
		return protocol.ProviderResponse{
			Message: protocol.Message{Role: "assistant", Content: "scripted completion fallback"},
		}, nil
	}
	resp := p.responses[p.idx]
	p.idx++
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
	ctx := context.Background()

	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		ws = resolved
	}
	if _, err := os.Stat(filepath.Join(ws, ".git")); os.IsNotExist(err) {
		initP3GitRepo(t, ws)
	}
	if strings.TrimSpace(checkCmd) != "" {
		checkKind := "test"
		checkRequired := true
		checkDef := map[string]any{
			"kind":     checkKind,
			"command":  checkCmd,
			"required": checkRequired,
		}
		if enableVerification {
			checkDef = map[string]any{
				"kind":     "semantic",
				"command":  checkCmd,
				"required": false,
				"files":    []string{},
			}
		}
		cfgObj := map[string]any{
			"checks": map[string]any{
				"unit_tests": checkDef,
			},
		}
		raw, _ := json.Marshal(cfgObj)
		if err := os.WriteFile(filepath.Join(ws, config.FileName), raw, 0o644); err != nil {
			t.Fatalf("write project config: %v", err)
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

	if strings.TrimSpace(checkCmd) != "" {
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

	handle, err := engine.NewSession(ctx, runtime.SessionOptions{Goal: goal})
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
	if err != nil {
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
// request_envelopes, agent_steps, task_states, VerificationRecord, structured JSON RawArgs);
// (B) Opt-in VerificationRecord behavior stays honest UNKNOWN when checks/Verification are omitted;
// (C) Historical local .lumencortex/lumencortex.db silence is proven to be omp-import provenance.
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
		// Step 2: Disambiguating read-only probe via read_file -> real structured RawArgs JSON.
		{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "call_probe_2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)},
		}}},
		// Step 3: Real workspace edit_file repair -> real EditActionDelta=1.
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
	localDB := filepath.Join("..", "..", "..", "..", ".lumencortex", "lumencortex.db")
	if _, err := os.Stat(localDB); err == nil {
		db, err := sql.Open("sqlite3", "file:"+localDB+"?mode=ro&immutable=1")
		if err != nil {
			t.Fatalf("open local db ro: %v", err)
		}
		defer db.Close()
		var jCount, toolEndCount, stepCount, envCount int
		_ = db.QueryRow(`SELECT COUNT(*) FROM journal`).Scan(&jCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM journal WHERE event = 'tool.end'`).Scan(&toolEndCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM agent_steps`).Scan(&stepCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM request_envelopes`).Scan(&envCount)
		var importEvent string
		_ = db.QueryRow(`SELECT event FROM journal LIMIT 1`).Scan(&importEvent)
		if importEvent != "session.imported" || toolEndCount != 0 || stepCount != 0 || envCount != 0 {
			t.Fatalf("unexpected local historical db structure: event=%q journal=%d toolEnd=%d steps=%d envelopes=%d",
				importEvent, jCount, toolEndCount, stepCount, envCount)
		}
		t.Logf("ACI-P3-01 Historical Local DB Root Cause Confirmed: event=%s journal=%d tool.end=%d agent_steps=%d request_envelopes=%d (omp-import provenance)",
			importEvent, jCount, toolEndCount, stepCount, envCount)
	}
}

// TestACIPhase3_02_FullGroundedExperienceLearningLoop proves ALL 8 required learning/revision/
// transfer/privacy cases using REAL unmodified Core runtime.Engine sessions (ZERO hand-crafted schemas):
//  1. Correct experience formation (Failure -> Probe -> Repair -> Core VerificationRecord -> DiagnosticRepairSchema)
//  2. Verified repair WITHOUT disambiguating probe -> non-generalizable refusal
//  3. Unverified repair -> fail-closed refusal
//  4. Independent replication across a second distinct Core session (SchemaCandidate -> SchemaValidated, PassCount=2)
//  5. Subsequent task transfer through full RunGroundedSessionPipeline (L3 -> Pre-L1 -> L1 -> L2 -> L4 -> NEVI -> ACI)
//  6. Same symptom different root cause (false analogy) + counterexample -> L2 Epistemic Revision (StatusConflicted)
//  7. Cross-version staleness & poisoned suppression
//  8. Real Core BeginPrivacyDeletion + PurgeStep withdrawal -> strict byte-identical non-interference
func TestACIPhase3_02_FullGroundedExperienceLearningLoop(t *testing.T) {
	ctx := context.Background()
	// Helper to run one real Core session in an isolated workspace + Core SQLite state directory.
	runSession := func(files map[string]string, goal, checkCmd string, enableVer bool, script []protocol.ProviderResponse) (*eca.PublicSessionRecord, []eca.ACIStepInput, string) {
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
				steps, err := eca.ConvertPublicSessionToACISteps(r, eca.PublicEvidenceOptions{})
				if err != nil {
					t.Fatalf("ConvertPublicSessionToACISteps(%s): %v", sid, err)
				}
				return r, steps, dbPath
			}
		}
		t.Fatalf("session %s missing from %s", sid, dbPath)
		return nil, nil, ""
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

	// ---- Case 1: Correct experience formation from real Core SQLite session ----
	originRec, originSteps, dbPath := runSession(
		buggyFiles(),
		"Fix ReconciliationDriftError in fees.py",
		"python3 test_reconcile.py",
		true,
		[]protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)}}}},
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
			{Message: protocol.Message{Content: "Fixed fee remainder distribution."}},
		},
	)
	learnOpts := eca.DefaultGroundedLearningOptions("cand_fee_conservation", "v1", "claim:fee_conservation")
	learnOpts.LineageRoot = "lineage_origin_repo_A"
	learnOpts.MetadataTags = []string{"scope=fees", "ver=v1"}
	artifact, err := eca.LearnSchemaFromPublicSession(originRec, originSteps, learnOpts)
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

	// ---- Case 2: Repair passes Core VerificationRecord BUT has NO disambiguating probe (non-generalizable) ----
	noProbeRec, noProbeSteps, _ := runSession(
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
	if _, err := eca.LearnSchemaFromPublicSession(noProbeRec, noProbeSteps, eca.DefaultGroundedLearningOptions("cand_noprobe", "v1", "claim:noprobe")); !errors.Is(err, eca.ErrLearningNonGeneralizableNoProbe) {
		t.Fatalf("Case 2 expected ErrLearningNonGeneralizableNoProbe for verified fix lacking probe, got %v", err)
	}

	// ---- Case 3: Unverified fix (no Core VerificationRecord) refused fail-closed ----
	unverRec, unverSteps, _ := runSession(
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
	if _, err := eca.LearnSchemaFromPublicSession(unverRec, unverSteps, eca.DefaultGroundedLearningOptions("cand_unver", "v1", "claim:unver")); !errors.Is(err, eca.ErrLearningUnverified) {
		t.Fatalf("Case 3 expected ErrLearningUnverified when VerificationRecord absent, got %v", err)
	}

	// ---- Case 4: Independent Replication in a second distinct real Core session ----
	repRec, repSteps, _ := runSession(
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
	// Same-session replay MUST fail independence check!
	if _, err := eca.ReplicateLearnedPrecedent(artifact, originRec, originSteps, eca.ReplicationEvidenceRequest{
		LineageRoot:        "lineage_origin_repo_A",
		RequireIndependent: true,
	}); !errors.Is(err, eca.ErrReplicationNotIndependent) {
		t.Fatalf("same-lineage replication must be rejected with ErrReplicationNotIndependent, got %v", err)
	}
	repOut, err := eca.ReplicateLearnedPrecedent(artifact, repRec, repSteps, eca.ReplicationEvidenceRequest{
		LineageRoot:             "lineage_independent_repo_B",
		RequireIndependent:      true,
		AllowStrategyAfterValid: true,
	})
	if err != nil {
		t.Fatalf("Case 4 ReplicateLearnedPrecedent failed: %v", err)
	}
	if !repOut.ProbeMatched || !repOut.VerifiedSuccess || repOut.LifecycleAfter != eca.SchemaValidated ||
		repOut.VerificationPassCount != 2 || !repOut.CrossScopeRevalidated {
		t.Fatalf("Case 4 independent replication must promote to SchemaValidated (PassCount=2, CrossScopeRevalidated=true): %+v", repOut)
	}

	// ---- Case 5: Subsequent Task Transfer on a real target Core session ----
	// Ensure target starts strictly after precedent availability for causal order.
	time.Sleep(5 * time.Millisecond)
	targetRec, _, _ := runSession(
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

	// ---- Case 7: Same Symptom Different Root Cause -> Counterexample -> L2 Epistemic Revision ----
	ceFiles := buggyFiles()
	ceFiles["test_reconcile.py"] = "from fees import split_fee_cents\n" +
		"class ReconciliationDriftError(Exception): pass\n" +
		"# Different root cause: negative tax withholding fails even after fee remainder fix\n" +
		"raise ReconciliationDriftError('tax_withholding_mismatch')\n"
	ceRec, ceSteps, _ := runSession(
		ceFiles,
		"False analogy counterexample session",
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
	ceOut, err := eca.ReplicateLearnedPrecedent(artifact, ceRec, ceSteps, eca.ReplicationEvidenceRequest{
		LineageRoot:           "lineage_false_analogy_repo_C",
		DistinguishingContext: "tax_withholding_mismatch",
		RequireIndependent:    true,
	})
	if err != nil {
		t.Fatalf("Case 7 counterexample replication: %v", err)
	}
	if !ceOut.CounterexampleRecorded || !ceOut.L2ConflictItemAdded || ceOut.LifecycleAfter != eca.SchemaNeedsRevision {
		t.Fatalf("Case 7 counterexample must record CE, emit L2 conflict item, and demote to SchemaNeedsRevision: %+v", ceOut)
	}
	// Run target session after counterexample -> L2 EpistemicGraph sees competing Polarity=-1 item and SUPPRESSES!
	time.Sleep(5 * time.Millisecond)
	targetAfterCE, _, _ := runSession(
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
		t.Fatalf("Case 7 conflicted pipeline: %v", err)
	}
	if resConflicted.Steps[2].Decision.Decision != eca.ACISuppressCandidate || resConflicted.Steps[2].Decision.ReasonCode != eca.ReasonL2Conflicted {
		t.Fatalf("Case 7 expected L2 epistemic revision to suppress with ReasonL2Conflicted, got %+v", resConflicted.Steps[2].Decision)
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
	t.Logf("ACI-P3-02 All 8 Grounded Learning Loop Cases PASSED (Purge Non-Interference ReportSHA256=%s)", resAfterPurge.ReportSHA256)
}

// TestACIPhase3_03_NEVIColdStartAndControlledExplorationCalibration verifies ACI-P3-03:
// production firewall, hard-gate-first entry, split contamination rejection, unbiased offline
// IPW/Hajek convergence, cold-start silence guard, harm-stratum suppression, and hash sealing.
func TestACIPhase3_03_NEVIColdStartAndControlledExplorationCalibration(t *testing.T) {
	// 1. Production firewall & split enforcement.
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

	// 2. Hard-gate-first eligibility check.
	devCfg := eca.DefaultControlledExplorationConfig("seed-p3-01")
	cand := &eca.GroundedPrecedent{
		CandidateID:      "cand_x",
		CandidateVersion: "v1",
		ErrorClass:       "ReconciliationDriftError",
		VersionStatus:    eca.VersionCompatible,
		MetadataTags:     []string{"scope=fees", "ver=v1"},
	}
	blockedStep := eca.GroundedStepResult{
		StepIndex:            3,
		NEVIMode:             eca.NEVIModeUncalibratedReal,
		L2SnapshotConsistent: true,
		StepInput:            eca.ACIStepInput{EvidenceDigest: "ev_digest_01"},
		Decision: eca.ACIShadowDecision{
			Decision:         eca.ACISuppressCandidate,
			ReasonCode:       eca.ReasonL2Conflicted,
			CandidateID:      "cand_x",
			CandidateVersion: "v1",
		},
	}
	decBlocked, err := eca.EvaluateControlledExplorationOpportunity(devCfg, "P3-DEV-01", "applicable_precedent", blockedStep, cand)
	if err != nil || decBlocked.Eligible || decBlocked.EmitInterventionPayload || decBlocked.NEVICalibrated {
		t.Fatalf("hard-gate-rejected step must NEVER enter controlled exploration: err=%v dec=%+v", err, decBlocked)
	}

	eligibleStep := eca.GroundedStepResult{
		StepIndex:            3,
		NEVIMode:             eca.NEVIModeUncalibratedReal,
		L2SnapshotConsistent: true,
		StepInput:            eca.ACIStepInput{EvidenceDigest: "ev_digest_02"},
		Decision: eca.ACIShadowDecision{
			Decision:         eca.ACIInsufficientEvidence,
			ReasonCode:       eca.ReasonNEVIUnknownOrInsufficient,
			CandidateID:      "cand_x",
			CandidateVersion: "v1",
		},
	}
	decElig, err := eca.EvaluateControlledExplorationOpportunity(devCfg, "P3-DEV-01", "applicable_precedent", eligibleStep, cand)
	if err != nil || !decElig.Eligible || decElig.NEVICalibrated || !decElig.ExplorationOnly || decElig.ProductionWiringEnabled || decElig.ExecuteRepairAllowed {
		t.Fatalf("eligible step must receive pre-registered uncalibrated exploration assignment: err=%v dec=%+v", err, decElig)
	}
	if decElig.AssignmentPropensity != 0.25 {
		t.Fatalf("expected balanced 0.25 propensity, got %.4f", decElig.AssignmentPropensity)
	}

	// 3. Deterministic offline multi-stratum calibration simulation (0 paid calls).
	fitCfg := eca.DefaultNEVICalibrationFitConfig()
	scenarios := []eca.DeterministicCalibrationSimScenario{
		{StratumKey: "applicable_positive_lift", Samples: 320, ControlPassProb: 0.45, TreatPassProb: 0.78, PlaceboPassProb: 0.44, ControlMeanTokens: 6000, TreatTokenDelta: 350, AdoptionProb: 0.85},
		{StratumKey: "neutral_zero_lift", Samples: 320, ControlPassProb: 0.55, TreatPassProb: 0.55, PlaceboPassProb: 0.54, ControlMeanTokens: 6000, TreatTokenDelta: 400, AdoptionProb: 0.60},
		{StratumKey: "false_analogy_harm", Samples: 320, ControlPassProb: 0.60, TreatPassProb: 0.35, PlaceboPassProb: 0.58, ControlMeanTokens: 6000, TreatTokenDelta: 900, AdoptionProb: 0.70},
		{StratumKey: "cold_start_small_n", Samples: 24, ControlPassProb: 0.40, TreatPassProb: 0.90, PlaceboPassProb: 0.40, ControlMeanTokens: 6000, TreatTokenDelta: 100, AdoptionProb: 0.90},
	}
	art, logs, err := eca.SimulateNEVICalibrationOffline("aci-p3-sim-seed-20261205", scenarios, fitCfg)
	if err != nil {
		t.Fatalf("SimulateNEVICalibrationOffline: %v", err)
	}
	if err := eca.VerifyCalibrationArtifactHash(art); err != nil {
		t.Fatalf("VerifyCalibrationArtifactHash: %v", err)
	}

	byKey := make(map[string]eca.StratumCalibrationEstimate)
	for _, s := range art.Strata {
		byKey[s.StratumKey] = s
	}
	pos := byKey["applicable_positive_lift"]
	if !pos.Calibrated || pos.SafetyBlocked || pos.ConservativeNEVILowTok <= 0 {
		t.Fatalf("positive-lift stratum should calibrate with conservative NEVI > 0: %+v", pos)
	}
	posNEVI := eca.EvaluateACINEVI(pos.ToConservativeNEVIInput(fitCfg.TaskSuccessValueTokens))
	if posNEVI.Status != eca.NEVIStatusConservativePositive {
		t.Fatalf("calibrated positive stratum should yield NEVIStatusConservativePositive, got %+v", posNEVI)
	}

	neut := byKey["neutral_zero_lift"]
	if !neut.Calibrated || neut.ConservativeNEVILowTok > 0 {
		t.Fatalf("zero-lift stratum must stay conservative non-positive: %+v", neut)
	}
	neutNEVI := eca.EvaluateACINEVI(neut.ToConservativeNEVIInput(fitCfg.TaskSuccessValueTokens))
	if neutNEVI.Status == eca.NEVIStatusConservativePositive {
		t.Fatalf("zero-lift stratum must NOT emit positive NEVI: %+v", neutNEVI)
	}

	harm := byKey["false_analogy_harm"]
	if !harm.Calibrated || !harm.SafetyBlocked || harm.HarmRateUpperBound <= fitCfg.MaxAllowedHarmRateUpper {
		t.Fatalf("harm stratum must trigger SafetyBlocked with HarmRateUpperBound > cap: %+v", harm)
	}
	harmNEVI := eca.EvaluateACINEVI(harm.ToConservativeNEVIInput(fitCfg.TaskSuccessValueTokens))
	if harmNEVI.Status != eca.NEVIStatusUnknown {
		t.Fatalf("safety-blocked stratum must fail closed to NEVIStatusUnknown, got %+v", harmNEVI)
	}

	small := byKey["cold_start_small_n"]
	if small.Calibrated || !strings.HasPrefix(small.UncalibratedReason, "cold_start_insufficient_n") {
		t.Fatalf("small-n cold-start stratum must remain Calibrated=false: %+v", small)
	}

	// 4. Holdout / Stage 1 / TB2 contamination firewall MUST fail closed!
	for _, badSplit := range []eca.CalibrationSplitID{eca.CalibrationSplitHoldout, eca.CalibrationSplitStage1, eca.CalibrationSplitTB2} {
		tainted := append([]eca.NEVIExplorationOutcomeRecord(nil), logs[:5]...)
		tainted[2].SplitID = badSplit
		if _, err := eca.FitNEVICalibration(tainted, fitCfg, time.Now().UTC()); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("split=%s must be rejected with ErrCalibrationSplitContamination, got %v", badSplit, err)
		}
	}

	// 5. Tampering detection on frozen calibration hash.
	tampered := *art
	tampered.TotalRecordsUsed++
	if err := eca.VerifyCalibrationArtifactHash(&tampered); err == nil {
		t.Fatalf("tampered calibration artifact must fail hash verification")
	}

	t.Logf("ACI-P3-03 NEVI Calibration Sim PASSED: SHA256=%s posLift=%.3f[%.3f,%.3f] posNEVILow=%.1f harmUpper=%.3f",
		art.CalibrationSHA256, pos.PassLiftPoint, pos.PassLiftInterval.Low, pos.PassLiftInterval.High, pos.ConservativeNEVILowTok, harm.HarmRateUpperBound)
}

// TestACIPhase3_04_DisjointMultiFileCorpusVerificationAndAntiLeakage verifies ACI-P3-04:
// - 16 multi-file tasks (8 dev_calibration + 8 validation_holdout) covering all 8 required regimes
// - Formal disjointness from Stage 1 (S1-01..S1-20) and TB2 W13
// - External independent Verifier 3-way check (initial FAIL, good PASS, cheat/wrong FAIL)
// - Programmatic precedent anti-answer-leakage check (0 verbatim leaks, 5-gram <= 0.15)
// - Honest EmpiricalPassRateVerified == false & frozen manifest SHA-256 parity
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
	if err := eca.VerifyCorpusManifestHash(manifest); err != nil {
		t.Fatalf("VerifyCorpusManifestHash: %v", err)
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

	// Verify EVERY task with external verifier (initial FAIL, good PASS, cheat FAIL) + anti-leakage!
	var maxOverlap float64
	for _, task := range manifest.Tasks {
		rep, err := eca.VerifyPhase3TaskWithExternalVerifier(ctx, task)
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

// TestACIPhase3_05_PermissionLevelEnumConsistency verifies ACI-P3-05 documentation alignment
// across 27-aci-phase1-architecture-design.md and 28-aci-future-4arm-evaluation-design.md.
func TestACIPhase3_05_PermissionLevelEnumConsistency(t *testing.T) {
	doc28Path := filepath.Join("..", "..", "..", "docs", "cognitive-evolution", "28-aci-future-4arm-evaluation-design.md")
	raw, err := os.ReadFile(doc28Path)
	if err != nil {
		t.Fatalf("read doc 28: %v", err)
	}
	text := string(raw)
	// Legacy conflated wording MUST be gone!
	if strings.Contains(text, "Level 1 对应 `NEED_DISAMBIGUATION`") || strings.Contains(text, "Level 2 对应 `SUGGEST_PRECEDENT`") {
		t.Fatalf("doc 28 still contains conflated permission-level enum mapping")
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
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("doc 28 missing required canonical protocol token %q", required)
		}
	}
}
