package eca_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	_ "github.com/mattn/go-sqlite3"
)

func TestCOREACI04_EndToEndSingleRunControlledExplorationAndFourArmIsolation(t *testing.T) {
	ctx := context.Background()

	// Production boundary invariant: EngineID10Wired MUST remain false for production even when
	// experimental single-run wiring is enabled for dev_calibration.
	if eca.AuditChannelInvariants(eca.ChannelImmutableSideNotice, &eca.CognitiveHintEnvelope{}).EngineID10Wired {
		t.Fatalf("EngineID10Wired must remain false until Stage A empirical calibration passes and Owner authorizes production wiring")
	}

	manifest := eca.BuildPhase3CorpusSpec()
	var dev01 eca.Phase3TaskSpec
	for _, tk := range manifest.Tasks {
		if tk.TaskID == "P3-DEV-01" {
			dev01 = tk
			break
		}
	}
	if dev01.TaskID == "" {
		t.Fatalf("missing P3-DEV-01 in pinned Phase 3 manifest")
	}

	// Build a real grounded precedent from a real Core SQLite origin session.
	xdg := t.TempDir()
	if resolved, rErr := filepath.EvalSymlinks(xdg); rErr == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	wsOrigin := t.TempDir()
	if resolved, rErr := filepath.EvalSymlinks(wsOrigin); rErr == nil {
		wsOrigin = resolved
	}
	writeFixtureFiles(t, wsOrigin, dev01.InitialFiles)
	initP3GitRepo(t, wsOrigin)
	if err := os.WriteFile(filepath.Join(wsOrigin, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\"","required":true,"files":[]}}}`), 0o644); err != nil {
		t.Fatalf("write origin project checks config: %v", err)
	}
	rawCfg, _ := json.Marshal(map[string]any{
		"trustedWorkspaces": []string{wsOrigin},
		"model":             "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), rawCfg, 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)

	originState := t.TempDir()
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
	originEng, err := runtime.Open(runtime.Options{
		Workspace: wsOrigin,
		RepoDir:   originState,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{
				model: "scripted",
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "apply_patch", Arguments: patchGoodArgs}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{Content: "Origin fixed fee remainder conservation."}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("origin runtime.Open: %v", err)
	}
	if st, stErr := originEng.CheckApprovalState(ctx); stErr != nil || len(st.Checks) == 0 {
		originEng.Close()
		t.Fatalf("origin CheckApprovalState: err=%v checks=%d", stErr, len(st.Checks))
	} else if _, appErr := originEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
		SetDigest: st.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-04-origin",
	}); appErr != nil {
		originEng.Close()
		t.Fatalf("origin ApproveChecks: %v", appErr)
	}
	originHandle, err := originEng.NewSession(ctx, runtime.SessionOptions{Goal: "Origin precedent session for CORE-ACI-04"})
	if err != nil {
		originEng.Close()
		t.Fatalf("origin NewSession: %v", err)
	}
	if _, err := originEng.RunAgent(ctx, originHandle.ID, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
		Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
	}); err != nil {
		originEng.Close()
		t.Fatalf("origin RunAgent: %v", err)
	}
	originDB := filepath.Join(originEng.StateInfo().Path, "lumencortex.db")
	originEng.Close()

	originRecs, err := eca.LoadPublicSessionRecordsFromSQLite(originDB, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite(origin): %v", err)
	}
	var originRec *eca.PublicSessionRecord
	for _, r := range originRecs {
		if r.Session != nil && r.Session.ID == originHandle.ID {
			originRec = r
			break
		}
	}
	if originRec == nil {
		t.Fatalf("origin record missing for %s", originHandle.ID)
	}
	artLearn, err := eca.LearnSchemaFromPublicSession(originRec, eca.DefaultGroundedLearningOptions("cand_core_aci_04", "v1", "claim:fee_conservation"))
	if err != nil {
		t.Fatalf("LearnSchemaFromPublicSession: %v", err)
	}

	frozen := dev01.Precedents[0]
	locator := eca.HintLocator{SessionID: frozen.PrecedentID}
	obsRef := frozen.PrecedentID + ":0"
	pipeCfg := eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		SnapshotWorld: &eca.SQLiteSnapshotWorld{Obs: map[string]bool{obsRef: true}},
		Precedents: []eca.GroundedPrecedent{{
			CandidateID: artLearn.Precedent.CandidateID, CandidateVersion: "v1", Locator: locator,
			ErrorClass: frozen.ErrorClass, VersionStatus: eca.VersionCompatible, VerificationPassCount: 1,
			RequiredDisambiguationCues: artLearn.Precedent.RequiredDisambiguationCues,
			EpistemicItem:              eca.EpistemicItem{ID: "pinned_diagnostic", Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: obsRef}}}},
		}},
	}

	devCfg := eca.DefaultControlledExplorationConfig("seed-core-aci-04")
	expLedger, err := eca.NewExplorationEpisodeLedger(devCfg, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("NewExplorationEpisodeLedger: %v", err)
	}
	launchAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// Guardrail A: ProductionACIEnabled MUST fail closed.
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		LaunchedAt:                launchAt,
		ExperimentalACIEnabled:    true,
		ProductionACIEnabled:      true,
		ExplorationPipelineConfig: &pipeCfg,
		EligibleStepIndex:         3,
		AgentOptions:              &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 6},
	}); !errors.Is(err, runtime.ErrExperimentalACIProductionForbidden) {
		t.Fatalf("ProductionACIEnabled=true must fail with ErrExperimentalACIProductionForbidden, got %v", err)
	}

	// Guardrail B: Default ExperimentalACIEnabled=false MUST still reject mid-session pipeline delivery.
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		LaunchedAt:                launchAt,
		ExperimentalACIEnabled:    false,
		ExplorationPipelineConfig: &pipeCfg,
		EligibleStepIndex:         3,
		AgentOptions:              &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 6},
	}); !errors.Is(err, eca.ErrCoreStepHookNotWired) {
		t.Fatalf("ExperimentalACIEnabled=false with ExplorationPipelineConfig must fail with ErrCoreStepHookNotWired, got %v", err)
	}

	// A caller hook is not the launcher-owned treatment, even with no pipeline or opt-in.
	_, _, err = expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID: "P3-DEV-01", StratumKey: "applicable_precedent", IsolationRoot: t.TempDir(),
		AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 1,
			ExperimentalACI: &runtime.ExperimentalACIOptions{ExperimentalACIEnabled: true}},
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{model: "scripted"}, nil
		},
	})
	if !errors.Is(err, eca.ErrCalibrationSplitContamination) || !strings.Contains(err.Error(), "caller cannot pre-populate") {
		t.Fatalf("default-off caller hook must be rejected by launcher, got %v", err)
	}

	// Exercise all 4 arms end-to-end (ArmNoMemoryControl paired baseline + ArmAutonomousPull +
	// ArmACIExplore + ArmTriggerMatchedPlacebo) through real runtime.Engine + SQLite + Verifier!
	seenArms := make(map[eca.ExplorationArm]bool)
	var exploreOutcome eca.NEVIExplorationOutcomeRecord
	var exploreOutcomeBuilt bool

	for attempt := 0; attempt < 40 && len(seenArms) < 3; attempt++ {
		pairID, err := expLedger.PreregisterPairedEpisode("P3-DEV-01", "applicable_precedent")
		if err != nil {
			t.Fatalf("PreregisterPairedEpisode[%d]: %v", attempt, err)
		}

		// 1. Launch 1:1 paired ArmNoMemoryControl baseline (strictly isolated, 0 cognitive hints).
		var baseReqs []protocol.ProviderRequest
		baseLaunch, baseReg, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:          "P3-DEV-01",
			IsolationRoot:   t.TempDir(),
			StateDir:        t.TempDir(),
			StratumKey:      "applicable_precedent",
			PairID:          pairID,
			BaselineControl: true,
			LaunchedAt:      launchAt,
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "b1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "b2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{Content: "Baseline unable to fix without hint."}},
					},
					onRequest: func(_ int, req protocol.ProviderRequest) {
						baseReqs = append(baseReqs, req)
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 6},
		})
		if err != nil {
			t.Fatalf("baseline LaunchAndRegisterDevEpisode[%d]: %v", attempt, err)
		}
		if baseReg.AssignedArm != eca.ArmNoMemoryControl || !baseReg.IsBaselineControl {
			t.Fatalf("baseline registration mismatch: %+v", baseReg)
		}
		for _, req := range baseReqs {
			for _, m := range req.Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					t.Fatalf("ArmNoMemoryControl baseline unexpectedly received cognitive_hint: %+v", m)
				}
			}
		}

		// 2. Launch paired experimental episode with CORE-ACI-01 + CORE-ACI-02 single-run wiring.
		var (
			reqMu        sync.Mutex
			seenReqs     []protocol.ProviderRequest
			assignedArm  eca.ExplorationArm
			stepObserver int
		)
		expStateDir := t.TempDir()
		expLaunch, expReg, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:                    "P3-DEV-01",
			IsolationRoot:             t.TempDir(),
			StateDir:                  expStateDir,
			StratumKey:                "applicable_precedent",
			PairID:                    pairID,
			LaunchedAt:                launchAt,
			ExperimentalACIEnabled:    true,
			ExplorationPipelineConfig: &pipeCfg,
			EligibleStepIndex:         3,
			FrozenPrecedentIDs:        []string{frozen.PrecedentID},
			ArmProviderFactory: func(_ config.ResolvedModel, assign eca.PreRegisteredArmAssignment) (protocol.Provider, error) {
				assignedArm = assign.AssignedArm
				provider := &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						// Step 1: initial failure probe (matches origin precedent failure signature)
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
						// Step 2: read_file (probe cue)
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						// Step 3: repeated failure -> EligibleStepIndex=3 triggers CORE-ACI-01/02 right after step 3 commits!
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
						// Step 4 (Request #4): receives OriginCognitiveHint for ACIExplore/Placebo (or 0 hints for AutonomousPull), applies fix.
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e4", Name: "apply_patch", Arguments: patchGoodArgs}}}},
						// Step 5 (Request #5): verifies and completes.
						{Message: protocol.Message{Content: "Applied repair and completed episode."}},
					},
				}
				provider.onRequest = func(idx int, req protocol.ProviderRequest) {
					reqMu.Lock()
					seenReqs = append(seenReqs, req)
					reqMu.Unlock()
					if assignedArm != eca.ArmACIExplore {
						return
					}
					switch idx {
					case 3:
						var delivered string
						for _, m := range req.Messages {
							if m.Origin == protocol.OriginCognitiveHint {
								_, token, ok := strings.Cut(m.Content, "locator=")
								if ok {
									delivered, _, _ = strings.Cut(token, " ")
								}
							}
						}
						if delivered != locator.Canonical() {
							t.Fatalf("request #4 did not deliver resolvable locator: %q", delivered)
						}
						args, _ := json.Marshal(map[string]string{"id": delivered})
						provider.responses[3] = protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e_read", Name: "read_thread", Arguments: args}}}}
					case 4:
						for _, m := range req.Messages {
							if m.Role != "tool" || m.ToolCallID != "e_read" {
								continue
							}
							var resolved struct{ ID, Locator, Text string }
							if json.Unmarshal([]byte(m.Content), &resolved) == nil && resolved.ID == frozen.PrecedentID && resolved.Locator == locator.Canonical() && resolved.Text == frozen.Body {
								provider.responses[4] = protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "e4", Name: "apply_patch", Arguments: patchGoodArgs}}}}
								return
							}
						}
						t.Fatal("no valid read_thread result; refusing scripted repair")
					}
				}
				return provider, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: 8,
				StepObserver: func(_ context.Context, _ runtime.StepBoundaryEvent) error {
					stepObserver++
					return nil
				},
			},
		})
		if err != nil {
			t.Fatalf("experimental LaunchAndRegisterDevEpisode[%d] (arm=%s): %v", attempt, assignedArm, err)
		}
		if stepObserver == 0 {
			t.Fatalf("expected caller StepObserver to fire alongside ExperimentalACI")
		}
		if expLaunch.ArmReceipt == nil {
			t.Fatalf("arm=%s attempt=%d: expected Core-minted EmpiricalArmReceipt after proven next-request delivery", expReg.AssignedArm, attempt)
		}
		if expLaunch.ArmReceipt.AssignedArm != expReg.AssignedArm ||
			!expLaunch.ArmReceipt.LiveEvaluatedBeforeRequest ||
			!expLaunch.ArmReceipt.PostStepExecuted ||
			expLaunch.ArmReceipt.DeliveredRequestIndex != 4 {
			t.Fatalf("arm=%s receipt mismatch: %+v", expReg.AssignedArm, expLaunch.ArmReceipt)
		}

		// Verify Request #1..#3 NEVER saw a cognitive hint (no future leakage / pre-eligible delivery).
		reqMu.Lock()
		for ri := 0; ri < 3 && ri < len(seenReqs); ri++ {
			for _, m := range seenReqs[ri].Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					reqMu.Unlock()
					t.Fatalf("arm=%s request #%d leaked cognitive_hint before EligibleStepIndex=3", expReg.AssignedArm, ri+1)
				}
			}
		}
		// Inspect Request #4 strict 4-arm isolation.
		req4Hints := []protocol.Message{}
		if len(seenReqs) >= 4 {
			for _, m := range seenReqs[3].Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					req4Hints = append(req4Hints, m)
				}
			}
		}
		reqMu.Unlock()

		switch expReg.AssignedArm {
		case eca.ArmAutonomousPull:
			if len(req4Hints) != 0 || expLaunch.ArmReceipt.PayloadDelivered || expLaunch.ArmReceipt.PayloadSHA256 != "" {
				t.Fatalf("ArmAutonomousPull must deliver 0 cognitive hints: req4Hints=%d receipt=%+v", len(req4Hints), expLaunch.ArmReceipt)
			}
		case eca.ArmACIExplore:
			if len(req4Hints) != 1 || !expLaunch.ArmReceipt.PayloadDelivered || expLaunch.ArmReceipt.PayloadSHA256 == "" {
				t.Fatalf("ArmACIExplore must deliver strictly 1 locator hint: req4Hints=%d receipt=%+v", len(req4Hints), expLaunch.ArmReceipt)
			}
			// Verify Host projection maps OriginCognitiveHint to HostMessageRuntimeNotice, NEVER HostMessageUserInput.
			projEng, pErr := runtime.Open(runtime.Options{Workspace: expLaunch.WorkspaceDir, RepoDir: filepath.Dir(expLaunch.DBPath)})
			if pErr != nil {
				t.Fatalf("reopen engine for host projection check: %v", pErr)
			}
			hist, hErr := projEng.HostMessagePage(ctx, expLaunch.SessionID, runtime.HostMessageQuery{Before: -1, Limit: 50})
			projEng.Close()
			if hErr != nil {
				t.Fatalf("HostMessagePage: %v", hErr)
			}
			sawRuntimeNotice := false
			for _, hm := range hist.Messages {
				if hm.Origin == protocol.OriginCognitiveHint {
					if hm.Kind == runtime.HostMessageUserInput {
						t.Fatalf("OriginCognitiveHint must NEVER project as HostMessageUserInput: %+v", hm)
					}
					if hm.Kind == runtime.HostMessageRuntimeNotice && hm.ContentState == runtime.HostContentOmitted {
						sawRuntimeNotice = true
					}
				}
			}
			if !sawRuntimeNotice {
				t.Fatalf("expected OriginCognitiveHint to project as omitted HostMessageRuntimeNotice, got: %+v", hist.Messages)
			}
		case eca.ArmTriggerMatchedPlacebo:
			if len(req4Hints) != 1 || !expLaunch.ArmReceipt.PayloadDelivered {
				t.Fatalf("ArmTriggerMatchedPlacebo must deliver strictly 1 placebo hint: req4Hints=%d receipt=%+v", len(req4Hints), expLaunch.ArmReceipt)
			}
			if strings.Contains(req4Hints[0].Content, originHandle.ID) || strings.Contains(req4Hints[0].Content, "fees.py") || strings.Contains(req4Hints[0].Content, "cand_core_aci_04") {
				t.Fatalf("ArmTriggerMatchedPlacebo leaked task/precedent info: %q", req4Hints[0].Content)
			}
		}

		// Complete the full calibration chain: BuildEmpiricalOutcomeRecord MUST succeed using the
		// real Core-minted EmpiricalArmReceipt and the 1:1 paired ArmNoMemoryControl baseline!
		rec, err := expLedger.BuildEmpiricalOutcomeRecord(ctx, expLaunch, &baseLaunch, 1200, 450, 0, false)
		if err != nil {
			t.Fatalf("BuildEmpiricalOutcomeRecord(arm=%s): %v", expReg.AssignedArm, err)
		}
		if rec.SplitID != eca.CalibrationSplitDev || rec.AssignedArm != expReg.AssignedArm || !rec.VerifierPassed || rec.BaselinePassed == nil || *rec.BaselinePassed {
			t.Fatalf("unexpected empirical outcome record for arm=%s: %+v", expReg.AssignedArm, rec)
		}
		if expReg.AssignedArm == eca.ArmACIExplore {
			exploreOutcome = rec
			exploreOutcomeBuilt = true
		}
		seenArms[expReg.AssignedArm] = true
	}

	if !seenArms[eca.ArmAutonomousPull] || !seenArms[eca.ArmACIExplore] || !seenArms[eca.ArmTriggerMatchedPlacebo] || !exploreOutcomeBuilt {
		t.Fatalf("failed to cover all 3 randomized experimental arms within 40 launches: seen=%+v", seenArms)
	}
	if !exploreOutcome.VerifierPassed || exploreOutcome.AssignedArm != eca.ArmACIExplore {
		t.Fatalf("unexpected exploreOutcome: %+v", exploreOutcome)
	}
}

func TestCOREACI04_FailClosedUndeliveredFailedAndHardGates(t *testing.T) {
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	var dev01 eca.Phase3TaskSpec
	for _, tk := range manifest.Tasks {
		if tk.TaskID == "P3-DEV-01" {
			dev01 = tk
			break
		}
	}

	xdg := t.TempDir()
	if resolved, rErr := filepath.EvalSymlinks(xdg); rErr == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	wsOrigin := t.TempDir()
	if resolved, rErr := filepath.EvalSymlinks(wsOrigin); rErr == nil {
		wsOrigin = resolved
	}
	writeFixtureFiles(t, wsOrigin, dev01.InitialFiles)
	initP3GitRepo(t, wsOrigin)
	if err := os.WriteFile(filepath.Join(wsOrigin, config.FileName), []byte(`{"checks":{"reconcile":{"kind":"semantic","command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\"","required":true,"files":[]}}}`), 0o644); err != nil {
		t.Fatalf("write origin project checks config: %v", err)
	}
	rawCfg, _ := json.Marshal(map[string]any{
		"trustedWorkspaces": []string{wsOrigin},
		"model":             "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), rawCfg, 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)

	// Origin precedent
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
	originEng, err := runtime.Open(runtime.Options{
		Workspace: wsOrigin,
		RepoDir:   t.TempDir(),
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{
				model: "scripted",
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "apply_patch", Arguments: patchGoodArgs}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{Content: "Origin fixed."}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("origin runtime.Open: %v", err)
	}
	if st, stErr := originEng.CheckApprovalState(ctx); stErr != nil || len(st.Checks) == 0 {
		originEng.Close()
		t.Fatalf("origin CheckApprovalState: err=%v checks=%d", stErr, len(st.Checks))
	} else if _, appErr := originEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
		SetDigest: st.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-04-origin-fc",
	}); appErr != nil {
		originEng.Close()
		t.Fatalf("origin ApproveChecks: %v", appErr)
	}
	originHandle, err := originEng.NewSession(ctx, runtime.SessionOptions{Goal: "Origin"})
	if err != nil {
		originEng.Close()
		t.Fatalf("origin NewSession: %v", err)
	}
	if _, err := originEng.RunAgent(ctx, originHandle.ID, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
		Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
	}); err != nil {
		originEng.Close()
		t.Fatalf("origin RunAgent: %v", err)
	}
	originDB := filepath.Join(originEng.StateInfo().Path, "lumencortex.db")
	originEng.Close()
	originRecs, err := eca.LoadPublicSessionRecordsFromSQLite(originDB, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
	}
	artLearn, err := eca.LearnSchemaFromPublicSession(originRecs[0], eca.DefaultGroundedLearningOptions("cand_fail_closed", "v1", "claim:fee"))
	if err != nil {
		t.Fatalf("LearnSchemaFromPublicSession: %v", err)
	}

	pipeCfg := eca.GroundedACIPipelineConfig{
		ACIConfig:     eca.DefaultACIConfig(),
		NEVIMode:      eca.NEVIModeUncalibratedReal,
		SnapshotWorld: &eca.SQLiteSnapshotWorld{DBPath: originDB, Obs: artLearn.ObservedRefs, Versions: artLearn.VersionBindings},
		Precedents:    []eca.GroundedPrecedent{artLearn.Precedent},
	}
	devCfg := eca.DefaultControlledExplorationConfig("seed-core-aci-04-fc")
	expLedger, err := eca.NewExplorationEpisodeLedger(devCfg, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("NewExplorationEpisodeLedger: %v", err)
	}
	launchAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// 1. Undelivered hint: MaxSteps ends right at EligibleStepIndex=3 (no Request #4).
	// Core MUST NOT fire step observer past MaxSteps and MUST NOT mint EmpiricalArmReceipt!
	undelivLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		LaunchedAt:                launchAt,
		ExperimentalACIEnabled:    true,
		ExplorationPipelineConfig: &pipeCfg,
		EligibleStepIndex:         3,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{
				model: "scripted",
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "u1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "u2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
					{Message: protocol.Message{Content: "Ending at step 3 with no post-step request."}},
				},
			}, nil
		},
		AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3},
	})
	if err != nil {
		t.Fatalf("undelivered LaunchAndRegisterDevEpisode: %v", err)
	}
	if undelivLaunch.ArmReceipt != nil {
		t.Fatalf("episode without post-step delivery MUST NOT mint EmpiricalArmReceipt, got %+v", undelivLaunch.ArmReceipt)
	}

	// 2. Failed/cancelled run after step 3 (context cancels before Request #4 answers):
	// LaunchAndRegisterDevEpisode MUST return an error and MUST NOT register or forge a calibration sample.
	failCtx, failCancel := context.WithCancel(ctx)
	defer failCancel()
	if _, _, err := expLedger.LaunchAndRegisterDevEpisode(failCtx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		LaunchedAt:                launchAt,
		ExperimentalACIEnabled:    true,
		ExplorationPipelineConfig: &pipeCfg,
		EligibleStepIndex:         3,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{
				model: "scripted",
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "f1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "f2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "f3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{Content: "unreachable after cancel"}},
				},
				onRequest: func(callIdx int, _ protocol.ProviderRequest) {
					if callIdx == 3 {
						failCancel()
					}
				},
			}, nil
		},
		AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 6},
	}); err == nil {
		t.Fatalf("cancelled/failed provider call on post-hint request MUST fail closed and not register episode")
	}

	// 3. Privacy/poisoning hard gate unbypassable: poisoned precedent -> 0 hints committed, nil receipt.
	privatePrec := artLearn.Precedent
	privatePrec.Poisoned = true
	privatePipeCfg := pipeCfg
	privatePipeCfg.Precedents = []eca.GroundedPrecedent{privatePrec}
	privLaunch, _, err := expLedger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:                    "P3-DEV-01",
		IsolationRoot:             t.TempDir(),
		StateDir:                  t.TempDir(),
		StratumKey:                "applicable_precedent",
		LaunchedAt:                launchAt,
		ExperimentalACIEnabled:    true,
		ExplorationPipelineConfig: &privatePipeCfg,
		EligibleStepIndex:         3,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{
				model: "scripted",
				responses: []protocol.ProviderResponse{
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "p1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "p2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
					{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "p3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
					{Message: protocol.Message{Content: "Finished with privacy-revoked precedent filtered out."}},
				},
			}, nil
		},
		AgentOptions: &runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 6},
	})
	if err != nil {
		t.Fatalf("privacy hard-gate launch err: %v", err)
	}
	if privLaunch.ArmReceipt != nil {
		t.Fatalf("privacy-revoked precedent MUST suppress hint and leave ArmReceipt nil, got %+v", privLaunch.ArmReceipt)
	}
}

func TestCOREACI04_AllSevenVerificationGateStatesAndLegacyUnknown(t *testing.T) {
	ctx := context.Background()

	setupEng := func(t *testing.T, checkCmd string, approve bool, prov protocol.Provider) (*runtime.Engine, string, string) {
		t.Helper()
		ws := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(ws); rErr == nil {
			ws = resolved
		}
		if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("gate test\n"), 0o644); err != nil {
			t.Fatalf("write README: %v", err)
		}
		initP3GitRepo(t, ws)
		if checkCmd != "" {
			cfgJSON, _ := json.Marshal(map[string]any{
				"checks": map[string]any{
					"gate_check": map[string]any{
						"kind":     "semantic",
						"command":  checkCmd,
						"required": true,
						"files":    []string{},
					},
				},
			})
			if err := os.WriteFile(filepath.Join(ws, config.FileName), cfgJSON, 0o644); err != nil {
				t.Fatalf("write project checks config: %v", err)
			}
		}
		xdg := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(xdg); rErr == nil {
			xdg = resolved
		}
		lcDir := filepath.Join(xdg, "lumencortex")
		if err := os.MkdirAll(lcDir, 0o755); err != nil {
			t.Fatalf("mkdir xdg: %v", err)
		}
		gCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{ws},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(lcDir, config.FileName), gCfg, 0o644); err != nil {
			t.Fatalf("write global config: %v", err)
		}
		t.Setenv("XDG_CONFIG_HOME", xdg)
		eng, err := runtime.Open(runtime.Options{
			Workspace: ws,
			RepoDir:   t.TempDir(),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return prov, nil
			},
		})
		if err != nil {
			t.Fatalf("runtime.Open: %v", err)
		}
		if approve && checkCmd != "" {
			st, err := eng.CheckApprovalState(ctx)
			if err != nil || len(st.Checks) == 0 {
				eng.Close()
				t.Fatalf("CheckApprovalState: err=%v checks=%d", err, len(st.Checks))
			}
			if _, err := eng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
				SetDigest:  st.SetDigest,
				ApprovedBy: runtime.ApprovedByUser,
				Actor:      "core-aci-04-gate-test",
			}); err != nil {
				eng.Close()
				t.Fatalf("ApproveChecks: %v", err)
			}
		}
		h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "CORE-ACI-03 7-state gate test"})
		if err != nil {
			eng.Close()
			t.Fatalf("NewSession: %v", err)
		}
		return eng, h.ID, filepath.Join(eng.StateInfo().Path, "lumencortex.db")
	}

	// State 1: GateStateNotEntered (no checks configured -> 0 checks.gate_entered rows).
	t.Run("State1_NotEntered", func(t *testing.T) {
		eng, sid, dbPath := setupEng(t, "", false, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Done without checks."}}},
		})
		if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3}); err != nil {
			eng.Close()
			t.Fatalf("RunAgent: %v", err)
		}
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateNotEntered || obs.GateEnteredCount != 0 {
			t.Fatalf("State 1 mismatch: obs=%+v err=%v", obs, err)
		}
	})

	// State 2: GateStateIncomplete (entered gate -> cancelled mid-check).
	t.Run("State2_EnteredIncomplete", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "check_started")
		eng, sid, dbPath := setupEng(t, "touch "+marker+" && sleep 30", true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Trigger slow check then cancel."}}},
		})
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, rErr := eng.RunAgent(runCtx, sid, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
			})
			done <- rErr
		}()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(marker); statErr == nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
		<-done
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateIncomplete || !obs.HasDurableGateTelemetry || obs.GateEnteredCount < 1 {
			t.Fatalf("State 2 mismatch: obs=%+v err=%v", obs, err)
		}
	})

	// State 3: GateStatePassed + Legacy DB UNKNOWN clone.
	t.Run("State3_PassedAndLegacyUnknown", func(t *testing.T) {
		eng, sid, dbPath := setupEng(t, "true", true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Passing gate."}}},
		})
		if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			eng.Close()
			t.Fatalf("RunAgent: %v", err)
		}
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStatePassed || !obs.HasDurableGateTelemetry || obs.LatestGateAttemptID == "" {
			t.Fatalf("State 3 mismatch: obs=%+v err=%v", obs, err)
		}
		// Clone DB and delete checks.gate_entered to simulate a legacy pre-CORE-ACI-03 DB.
		legacyDB := filepath.Join(t.TempDir(), "legacy.db")
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatalf("read db: %v", err)
		}
		if err := os.WriteFile(legacyDB, raw, 0o600); err != nil {
			t.Fatalf("write legacy db: %v", err)
		}
		sqlDB, err := sql.Open("sqlite3", legacyDB)
		if err != nil {
			t.Fatalf("sql.Open: %v", err)
		}
		_, _ = sqlDB.Exec(`DELETE FROM runtime_events WHERE type = 'checks.gate_entered'`)
		_, _ = sqlDB.Exec(`DELETE FROM journal WHERE event = 'checks.gate_entered'`)
		sqlDB.Close()
		legObs, err := eca.ClassifyVerificationGateState(legacyDB, sid)
		if err != nil || legObs.State != eca.GateStateLegacyUnknown || legObs.HasDurableGateTelemetry {
			t.Fatalf("Legacy pre-CORE-ACI-03 DB must stay conservatively UNKNOWN: obs=%+v err=%v", legObs, err)
		}
	})

	// State 4: GateStateFailed (required check fails and exhausts MaxRepairs -> semantic_unverified).
	t.Run("State4_Failed", func(t *testing.T) {
		eng, sid, dbPath := setupEng(t, "false", true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Attempt 1 fails check."}},
				{Message: protocol.Message{Content: "Attempt 2 exhausts MaxRepairs."}},
			},
		})
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected semantic_unverified failure")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateFailed || !obs.HasDurableGateTelemetry {
			t.Fatalf("State 4 mismatch: obs=%+v err=%v", obs, err)
		}
	})

	// State 5: GateStateHostCancelDeny (unapproved check set -> spec_unapproved).
	t.Run("State5_HostCancelOrDeny", func(t *testing.T) {
		eng, sid, dbPath := setupEng(t, "true", false, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Unapproved check triggers spec_unapproved."}}},
		})
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected spec_unapproved error")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateHostCancelDeny || !obs.HasDurableGateTelemetry {
			t.Fatalf("State 5 mismatch: obs=%+v err=%v", obs, err)
		}
	})

	// State 6: GateStateTimeoutPaused (deadline expires while check runs).
	t.Run("State6_TimeoutOrPaused", func(t *testing.T) {
		eng, sid, dbPath := setupEng(t, "sleep 15", true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Hit run deadline inside check."}}},
		})
		runCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		defer cancel()
		_, _ = eng.RunAgent(runCtx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateTimeoutPaused {
			t.Fatalf("State 6 mismatch: obs=%+v err=%v", obs, err)
		}
	})

	// State 7: GateStateStaleCrossRun (Turn 1 passes, Turn 2 enters gate and cancels mid-check ->
	// invalidates Turn 1's settled verdict).
	t.Run("State7_StaleCrossRun", func(t *testing.T) {
		flagFile := filepath.Join(t.TempDir(), "slow_turn2")
		startedMarker := filepath.Join(t.TempDir(), "turn2_started")
		cmd := "if [ -f " + flagFile + " ]; then touch " + startedMarker + " && sleep 30; else exit 0; fi"
		eng, sid, dbPath := setupEng(t, cmd, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Turn 1 passes gate."}},
				{Message: protocol.Message{Content: "Turn 2 enters gate and gets cancelled."}},
			},
		})
		if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			eng.Close()
			t.Fatalf("Turn 1 pass err: %v", err)
		}
		if err := os.WriteFile(flagFile, []byte("1"), 0o644); err != nil {
			eng.Close()
			t.Fatalf("write flagFile: %v", err)
		}
		run2Ctx, cancel2 := context.WithCancel(ctx)
		done2 := make(chan error, 1)
		go func() {
			_, rErr := eng.RunAgent(run2Ctx, sid, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3, Input: "Run 2 re-enters gate",
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
			})
			done2 <- rErr
		}()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, statErr := os.Stat(startedMarker); statErr == nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel2()
		<-done2
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateStaleCrossRun || !obs.StaleVerdictInvalidated || obs.GateEnteredCount < 2 {
			t.Fatalf("State 7 mismatch: obs=%+v err=%v", obs, err)
		}
	})
}
