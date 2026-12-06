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

func setupCOREACI03ChecksEngine(t *testing.T, checksMap map[string]any, approve bool, prov protocol.Provider) (*runtime.Engine, string, string, string) {
	t.Helper()
	ctx := context.Background()
	ws := t.TempDir()
	if resolved, rErr := filepath.EvalSymlinks(ws); rErr == nil {
		ws = resolved
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("core-aci-03 regression\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	initP3GitRepo(t, ws)
	if len(checksMap) > 0 {
		cfgJSON, _ := json.Marshal(map[string]any{"checks": checksMap})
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
	if approve && len(checksMap) > 0 {
		st, err := eng.CheckApprovalState(ctx)
		if err != nil || len(st.Checks) == 0 {
			eng.Close()
			t.Fatalf("CheckApprovalState: err=%v checks=%d", err, len(st.Checks))
		}
		if _, err := eng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
			SetDigest:  st.SetDigest,
			ApprovedBy: runtime.ApprovedByUser,
			Actor:      "core-aci-03-regression",
		}); err != nil {
			eng.Close()
			t.Fatalf("ApproveChecks: %v", err)
		}
	}
	h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "CORE-ACI-03 regression"})
	if err != nil {
		eng.Close()
		t.Fatalf("NewSession: %v", err)
	}
	return eng, h.ID, filepath.Join(eng.StateInfo().Path, "lumencortex.db"), ws
}

func TestCOREACI03_P1_1_MultiCheckSemanticAndPostEventHookRegressions(t *testing.T) {
	ctx := context.Background()

	// 1. Mixed two-check episode: a_fail ("false") fails, z_pass ("true") passes.
	// Attempt 2 mutates workspace first so Evaluator.Mutated() re-runs BOTH checks fresh on the final
	// blocked_final episode (a_fail at seq=3, z_pass at seq=4). Scalar last-row lookup falsely reads
	// z_pass="passed" -> GateStatePassed; episode aggregation MUST return GateStateFailed!
	t.Run("MixedTwoChecks_FailThenPass_ReturnsFailed", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"a_fail": map[string]any{"kind": "semantic", "command": "false", "required": true, "files": []string{}},
			"z_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Attempt 1 with mixed checks."}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "m1", Name: "bash", Arguments: json.RawMessage(`{"command":"echo retry > retry.txt"}`)}}}},
				{Message: protocol.Message{Content: "Attempt 2 fresh episode exhausts MaxRepairs=1."}},
			},
		})
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 5,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected error on failing check a_fail")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateFailed {
			t.Fatalf("mixed a_fail+z_pass must classify as GateStateFailed, got obs=%+v err=%v", obs, err)
		}
	})

	// 2. Mixed two-check episode: a_err times out (status='error'), z_pass ("true") passes.
	// Precedence spec_unapproved > error > failed > passed -> GateStateTimeoutPaused (NEVER GateStatePassed).
	t.Run("MixedTwoChecks_ErrorThenPass_ReturnsTimeoutPaused", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"a_err":  map[string]any{"kind": "semantic", "command": "sleep 5", "timeoutSeconds": 1, "required": true, "files": []string{}},
			"z_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Attempt 1 check timeout."}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "m1", Name: "bash", Arguments: json.RawMessage(`{"command":"echo retry > retry.txt"}`)}}}},
				{Message: protocol.Message{Content: "Attempt 2 fresh episode exhausts MaxRepairs=1."}},
			},
		})
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 5,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected error on check timeout")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateTimeoutPaused {
			t.Fatalf("mixed a_err(error)+z_pass(passed) must classify as GateStateTimeoutPaused, got obs=%+v err=%v", obs, err)
		}
	})

	// 3. Execution check passes ("true", kind="test"), but RequireSemantic=true fails verificationGate
	// (verification.gate passed=false, exhausted=true -> semantic_unverified). Must classify GateStateFailed!
	t.Run("ExecutionCheckPassesButSemanticGateFails_ReturnsFailed", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"exec_only": map[string]any{"kind": "test", "command": "true", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Attempt 1 passes exec check, fails semantic gate."}},
				{Message: protocol.Message{Content: "Attempt 2 exhausts MaxRepairs=1 on semantic gate."}},
			},
		})
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected semantic_unverified when no semantic oracle satisfies RequireSemantic")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateFailed {
			t.Fatalf("execution pass + semantic gate fail must classify as GateStateFailed, got obs=%+v err=%v", obs, err)
		}
	})

	// 4. Cancellation and deadline inside AfterVerification / Stop / Completion hooks (after verification.gate emitted).
	for _, hookEv := range []runtime.LifecycleEvent{
		runtime.LifecycleAfterVerification,
		runtime.LifecycleStop,
		runtime.LifecycleCompletion,
	} {
		t.Run("CancelInsideHook_"+string(hookEv), func(t *testing.T) {
			eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
				"sem_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
			}, true, &p3ScriptedProvider{
				model:     "scripted",
				responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Cancel inside post-gate hook."}}},
			})
			entered := make(chan struct{}, 1)
			if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
				id:     "cancel-" + string(hookEv),
				events: []runtime.LifecycleEvent{hookEv},
				fn: func(hctx context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-hctx.Done()
					return runtime.LifecycleResult{Decision: runtime.HookContinue}, hctx.Err()
				},
			}); err != nil {
				eng.Close()
				t.Fatalf("RegisterLifecycleHook: %v", err)
			}
			runCtx, cancel := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() {
				_, rErr := eng.RunAgent(runCtx, sid, runtime.AgentOptions{
					Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
					Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
				})
				done <- rErr
			}()
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				cancel()
				<-done
				eng.Close()
				t.Fatalf("timed out waiting for %s hook", hookEv)
			}
			cancel()
			<-done
			eng.Close()
			obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
			if err != nil || obs.State != eca.GateStateIncomplete {
				t.Fatalf("cancel inside %s must classify as GateStateIncomplete, got obs=%+v err=%v", hookEv, obs, err)
			}
		})
	}

	t.Run("DeadlineInsideCompletionHook_ReturnsTimeoutPaused", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"sem_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Deadline inside Completion hook."}}},
		})
		if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "deadline-completion",
			events: []runtime.LifecycleEvent{runtime.LifecycleCompletion},
			fn: func(hctx context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				<-hctx.Done()
				return runtime.LifecycleResult{Decision: runtime.HookContinue}, hctx.Err()
			},
		}); err != nil {
			eng.Close()
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}
		dl := time.Now().Add(1500 * time.Millisecond)
		_, _ = eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3, Deadline: &dl,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateTimeoutPaused {
			t.Fatalf("deadline inside Completion hook must classify as GateStateTimeoutPaused, got obs=%+v err=%v", obs, err)
		}
	})

	// 5. Stop hook denies completion with repair feedback, then run hits KindMaxSteps -> MUST NOT return GateStatePassed.
	t.Run("StopHookDeniedHitsMaxSteps_ReturnsIncomplete", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"sem_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Blocked by Stop hook at MaxSteps=1."}}},
		})
		if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "deny-stop-max-steps",
			events: []runtime.LifecycleEvent{runtime.LifecycleStop},
			fn: func(_ context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				return runtime.LifecycleResult{Decision: runtime.HookDeny, Feedback: "add release notes before stopping"}, nil
			},
		}); err != nil {
			eng.Close()
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}
		_, runErr := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 1,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
		})
		eng.Close()
		if runErr == nil {
			t.Fatalf("expected max_steps interruption after Stop hook denied completion")
		}
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateIncomplete {
			t.Fatalf("Stop hook denial + MaxSteps must classify as GateStateIncomplete (never Passed), got obs=%+v err=%v", obs, err)
		}
	})
}

func TestCOREACI03_P1_2_OptionalSemanticGateStatesAndCrossTurnReplication(t *testing.T) {
	ctx := context.Background()

	// 1. Optional semantic check only (len(required) == 0, Verifier runs via RequireSemantic=true):
	// Cancelled -> GateStateIncomplete; Failed -> GateStateFailed; Passed -> GateStatePassed (all with HasDurableGateTelemetry=true).
	t.Run("OptionalSemanticOnly_CancelledFailedPassed", func(t *testing.T) {
		// Cancelled mid-optional-semantic check
		marker := filepath.Join(t.TempDir(), "opt_sem_started")
		engC, sidC, dbC, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"opt_sem": map[string]any{"kind": "semantic", "command": "touch " + marker + " && sleep 30", "required": false, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Optional semantic check cancelled."}}},
		})
		cCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, rErr := engC.RunAgent(cCtx, sidC, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
			})
			done <- rErr
		}()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, sErr := os.Stat(marker); sErr == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		<-done
		engC.Close()
		obsC, err := eca.ClassifyVerificationGateState(dbC, sidC)
		if err != nil || obsC.State != eca.GateStateIncomplete || !obsC.HasDurableGateTelemetry || obsC.GateEnteredCount < 1 {
			t.Fatalf("optional semantic cancel mismatch: obs=%+v err=%v", obsC, err)
		}

		// Failed optional-semantic check
		engF, sidF, dbF, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"opt_sem": map[string]any{"kind": "semantic", "command": "false", "required": false, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Optional semantic attempt 1 fails."}},
				{Message: protocol.Message{Content: "Optional semantic attempt 2 exhausts MaxRepairs=1."}},
			},
		})
		_, _ = engF.RunAgent(ctx, sidF, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		engF.Close()
		obsF, err := eca.ClassifyVerificationGateState(dbF, sidF)
		if err != nil || obsF.State != eca.GateStateFailed || !obsF.HasDurableGateTelemetry {
			t.Fatalf("optional semantic fail mismatch: obs=%+v err=%v", obsF, err)
		}

		// Passed optional-semantic check
		engP, sidP, dbP, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"opt_sem": map[string]any{"kind": "semantic", "command": "true", "required": false, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model:     "scripted",
			responses: []protocol.ProviderResponse{{Message: protocol.Message{Content: "Optional semantic passes."}}},
		})
		if _, err := engP.RunAgent(ctx, sidP, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			engP.Close()
			t.Fatalf("optional semantic pass RunAgent: %v", err)
		}
		engP.Close()
		obsP, err := eca.ClassifyVerificationGateState(dbP, sidP)
		if err != nil || obsP.State != eca.GateStatePassed || !obsP.HasDurableGateTelemetry || obsP.GateEnteredCount != 1 {
			t.Fatalf("optional semantic pass mismatch: obs=%+v err=%v", obsP, err)
		}
	})

	// 2. ReplicateLearnedPrecedent 2-turn regression: Turn 1 passes required check; before Turn 2 the check
	// is changed to optional semantic (len(required)==0) and re-approved, and Turn 2 cancels mid-Verifier.Verify.
	// MUST NOT promote stale Turn 1 pass; must return VerdictStatus=="unknown" + SchemaCandidate!
	t.Run("TwoTurnOptionalSemanticCancelAndUnprovenRunTelemetry_NeverPromoteStalePass", func(t *testing.T) {
		fixtureFiles := func() map[string]string {
			return map[string]string{
				"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n" +
					"    total_fee = (gross_cents * bps) // 10000\n" +
					"    per_leg = total_fee // legs\n" +
					"    # BUG: remainder_dropped_truncation\n" +
					"    return [per_leg for _ in range(legs)]\n",
				"test_reconcile.py": "import sys\nsys.dont_write_bytecode = True\n" +
					"from fees import split_fee_cents\n" +
					"class ReconciliationDriftError(Exception): pass\n" +
					"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
					"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
					"print('OK')\n",
			}
		}
		replaceArgs := json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)
		reqCheckJSON := `{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`

		wsOrigin := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsOrigin); rErr == nil {
			wsOrigin = resolved
		}
		writeFixtureFiles(t, wsOrigin, fixtureFiles())
		initP3GitRepo(t, wsOrigin)
		_ = os.WriteFile(filepath.Join(wsOrigin, config.FileName), []byte(reqCheckJSON), 0o644)

		wsRep := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsRep); rErr == nil {
			wsRep = resolved
		}
		writeFixtureFiles(t, wsRep, fixtureFiles())
		initP3GitRepo(t, wsRep)
		_ = os.WriteFile(filepath.Join(wsRep, config.FileName), []byte(reqCheckJSON), 0o644)

		xdg := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(xdg); rErr == nil {
			xdg = resolved
		}
		_ = os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755)
		gCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsOrigin, wsRep},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		_ = os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), gCfg, 0o644)
		t.Setenv("XDG_CONFIG_HOME", xdg)

		originEng, err := runtime.Open(runtime.Options{
			Workspace: wsOrigin,
			RepoDir:   t.TempDir(),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "replace_in_file", Arguments: replaceArgs}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
						{Message: protocol.Message{Content: "Origin fixed."}},
					},
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("origin Open: %v", err)
		}
		stOrig, _ := originEng.CheckApprovalState(ctx)
		_, _ = originEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: stOrig.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-03-orig"})
		hOrig, _ := originEng.NewSession(ctx, runtime.SessionOptions{Goal: "Origin"})
		if _, err := originEng.RunAgent(ctx, hOrig.ID, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			originEng.Close()
			t.Fatalf("origin RunAgent: %v", err)
		}
		originDB := filepath.Join(originEng.StateInfo().Path, "lumencortex.db")
		originEng.Close()
		originRecs, err := eca.LoadPublicSessionRecordsFromSQLite(originDB, false)
		if err != nil {
			t.Fatalf("load originDB: %v", err)
		}
		learned, err := eca.LearnSchemaFromPublicSession(originRecs[0], eca.DefaultGroundedLearningOptions("cand_p1_2", "v1", "claim:fee"))
		if err != nil {
			t.Fatalf("LearnSchemaFromPublicSession: %v", err)
		}

		repProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r3", Name: "replace_in_file", Arguments: replaceArgs}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Turn 1 fixed and passed required check."}},
				{Message: protocol.Message{Content: "Turn 2 enters optional semantic Verifier and cancels mid-verify."}},
			},
		}
		repEng, err := runtime.Open(runtime.Options{
			Workspace: wsRep,
			RepoDir:   t.TempDir(),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return repProv, nil
			},
		})
		if err != nil {
			t.Fatalf("rep Open: %v", err)
		}
		stRep1, _ := repEng.CheckApprovalState(ctx)
		_, _ = repEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: stRep1.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-03-rep-t1"})
		hRep, _ := repEng.NewSession(ctx, runtime.SessionOptions{Goal: "Replicate"})
		if _, err := repEng.RunAgent(ctx, hRep.ID, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			repEng.Close()
			t.Fatalf("Turn 1 RunAgent: %v", err)
		}

		turn2Marker := filepath.Join(t.TempDir(), "turn2_opt_sem_started")
		optCheckCfg, _ := json.Marshal(map[string]any{
			"checks": map[string]any{
				"reconcile": map[string]any{
					"kind":     "semantic",
					"command":  "python3 test_reconcile.py",
					"required": false,
					"files":    []string{},
				},
				"aa_slow_opt": map[string]any{
					"kind":     "semantic",
					"command":  "touch " + turn2Marker + " && sleep 30",
					"required": false,
					"files":    []string{},
				},
			},
		})
		if err := os.WriteFile(filepath.Join(wsRep, config.FileName), optCheckCfg, 0o644); err != nil {
			repEng.Close()
			t.Fatalf("write optCheckCfg: %v", err)
		}
		stRep2, err := repEng.CheckApprovalState(ctx)
		if err != nil {
			repEng.Close()
			t.Fatalf("Turn 2 CheckApprovalState: %v", err)
		}
		if _, err := repEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: stRep2.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-03-rep-t2"}); err != nil {
			repEng.Close()
			t.Fatalf("Turn 2 ApproveChecks: %v", err)
		}

		t2Ctx, cancelT2 := context.WithCancel(ctx)
		t2Done := make(chan error, 1)
		go func() {
			_, rErr := repEng.RunAgent(t2Ctx, hRep.ID, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4, Input: "Re-verify with optional semantic verifier.",
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
			})
			t2Done <- rErr
		}()
		sawMarker := false
		waitDL := time.Now().Add(10 * time.Second)
		for time.Now().Before(waitDL) {
			if _, sErr := os.Stat(turn2Marker); sErr == nil {
				sawMarker = true
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancelT2()
		t2Err := <-t2Done
		repDB := filepath.Join(repEng.StateInfo().Path, "lumencortex.db")
		repEng.Close()
		if !sawMarker {
			t.Fatalf("Turn 2 never started zz_slow_opt (t2Err=%v)", t2Err)
		}

		repRecs, err := eca.LoadPublicSessionRecordsFromSQLite(repDB, false)
		if err != nil {
			t.Fatalf("load repDB: %v", err)
		}
		clonedSchema := *learned.Precedent.Schema
		clonedArt := *learned
		clonedArt.Precedent.Schema = &clonedSchema
		repOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArt, repRecs[0], eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_p1_2_opt_sem_cancel",
			DistinguishingContext: "turn2_optional_semantic_verifier_cancelled_blocks_stale_pass",
			RequireIndependent:    true,
			SnapshotWorld: &eca.RoutedSQLiteSnapshotWorld{
				DefaultDBPath: originDB,
				DBBySession:   map[string]string{hOrig.ID: originDB, hRep.ID: repDB},
				Obs:           learned.ObservedRefs,
				Versions:      learned.VersionBindings,
			},
		})
		if err != nil {
			t.Fatalf("ReplicateLearnedPrecedent: %v", err)
		}
		if !repOut.FailureMatched || !repOut.ProbeMatched || !repOut.RepairAttempted ||
			repOut.VerdictStatus != "unknown" || repOut.VerifiedSuccess || repOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("Turn 2 cancelled mid-Verifier MUST match failure/probe/repair and block stale Turn 1 pass (unknown): %+v", repOut)
		}
	})

	// 3. Per-run telemetry coverage: Turn 1 has durable checks.gate_entered (len(gateEntries) == 1 > 0),
	// while Turn 2 committed an unsettled completion proposal and cancelled pre-gate, WITH Turn 2's
	// per-run gateTelemetry proof stripped (simulating mixed/pruned DB where Turn 2 coverage is unproven).
	// MUST NOT assume !matched means pre-gate merely because Turn 1 had gateEntries; MUST fail closed ("unknown")!
	t.Run("MixedDBUnprovenTurn2Telemetry_FailsClosedUnknown", func(t *testing.T) {
		fixtureFiles := func() map[string]string {
			return map[string]string{
				"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n" +
					"    total_fee = (gross_cents * bps) // 10000\n" +
					"    per_leg = total_fee // legs\n" +
					"    # BUG: remainder_dropped_truncation\n" +
					"    return [per_leg for _ in range(legs)]\n",
				"test_reconcile.py": "import sys\nsys.dont_write_bytecode = True\n" +
					"from fees import split_fee_cents\n" +
					"class ReconciliationDriftError(Exception): pass\n" +
					"if sum(split_fee_cents(10000, 335, 3)) != 335:\n" +
					"    raise ReconciliationDriftError('fee_conservation_drift')\n" +
					"print('OK')\n",
			}
		}
		replaceArgs := json.RawMessage(`{"path":"fees.py","old_text":"    per_leg = total_fee // legs\n    # BUG: remainder_dropped_truncation\n    return [per_leg for _ in range(legs)]","new_text":"    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]"}`)
		reqCheckJSON := `{"checks":{"reconcile":{"kind":"semantic","command":"python3 test_reconcile.py","required":true,"files":[]}}}`
		wsOrigin := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsOrigin); rErr == nil {
			wsOrigin = resolved
		}
		writeFixtureFiles(t, wsOrigin, fixtureFiles())
		initP3GitRepo(t, wsOrigin)
		_ = os.WriteFile(filepath.Join(wsOrigin, config.FileName), []byte(reqCheckJSON), 0o644)

		wsRep := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(wsRep); rErr == nil {
			wsRep = resolved
		}
		writeFixtureFiles(t, wsRep, fixtureFiles())
		initP3GitRepo(t, wsRep)
		_ = os.WriteFile(filepath.Join(wsRep, config.FileName), []byte(reqCheckJSON), 0o644)

		xdg := t.TempDir()
		if resolved, rErr := filepath.EvalSymlinks(xdg); rErr == nil {
			xdg = resolved
		}
		_ = os.MkdirAll(filepath.Join(xdg, "lumencortex"), 0o755)
		gCfg, _ := json.Marshal(map[string]any{
			"trustedWorkspaces": []string{wsOrigin, wsRep},
			"model":             "offline/scripted",
			"providers": map[string]any{
				"offline": map[string]any{
					"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
					"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
				},
			},
		})
		_ = os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), gCfg, 0o644)
		t.Setenv("XDG_CONFIG_HOME", xdg)

		originEng, err := runtime.Open(runtime.Options{
			Workspace: wsOrigin,
			RepoDir:   t.TempDir(),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o3", Name: "replace_in_file", Arguments: replaceArgs}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "o4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
						{Message: protocol.Message{Content: "Origin fixed."}},
					},
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("origin Open: %v", err)
		}
		stOrig, _ := originEng.CheckApprovalState(ctx)
		_, _ = originEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: stOrig.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "orig"})
		hOrig, _ := originEng.NewSession(ctx, runtime.SessionOptions{Goal: "Origin"})
		_, _ = originEng.RunAgent(ctx, hOrig.ID, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		originDB := filepath.Join(originEng.StateInfo().Path, "lumencortex.db")
		originEng.Close()
		originRecs, _ := eca.LoadPublicSessionRecordsFromSQLite(originDB, false)
		learned, err := eca.LearnSchemaFromPublicSession(originRecs[0], eca.DefaultGroundedLearningOptions("cand_p1_2_mixed", "v1", "claim:fee"))
		if err != nil {
			t.Fatalf("LearnSchemaFromPublicSession: %v", err)
		}

		repProv := &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r3", Name: "replace_in_file", Arguments: replaceArgs}}}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "r4", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 test_reconcile.py"}`)}}}},
				{Message: protocol.Message{Content: "Turn 1 passed."}},
				{Message: protocol.Message{Content: "Turn 2 cancelled inside AfterModelCall."}},
			},
		}
		repEng, err := runtime.Open(runtime.Options{
			Workspace: wsRep,
			RepoDir:   t.TempDir(),
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return repProv, nil
			},
		})
		if err != nil {
			t.Fatalf("rep Open: %v", err)
		}
		stRep, _ := repEng.CheckApprovalState(ctx)
		_, _ = repEng.ApproveChecks(ctx, runtime.ApproveChecksRequest{SetDigest: stRep.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "rep"})
		hRep, _ := repEng.NewSession(ctx, runtime.SessionOptions{Goal: "Rep"})
		if _, err := repEng.RunAgent(ctx, hRep.ID, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 8,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		}); err != nil {
			repEng.Close()
			t.Fatalf("Turn 1 RunAgent: %v", err)
		}
		t2Ctx, cancelT2 := context.WithCancel(ctx)
		_ = engRegisterCancelOnAfterModelCall(repEng, cancelT2)
		_, _ = repEng.RunAgent(t2Ctx, hRep.ID, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4, Input: "Turn 2 cancel in AfterModelCall",
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		repDB := filepath.Join(repEng.StateInfo().Path, "lumencortex.db")
		repEng.Close()

		// Strip Turn 2 runtime_events so Turn 2's per-run gateTelemetry/terminal persistence is UNPROVEN,
		// while Turn 1's checks.gate_entered remains in runtime_events & journal (len(gateEntries) == 1 > 0)!
		mixedDB := filepath.Join(t.TempDir(), "mixed-unproven-turn2.db")
		rawRep, _ := os.ReadFile(repDB)
		_ = os.WriteFile(mixedDB, rawRep, 0o600)
		mSQL, err := sql.Open("sqlite3", mixedDB)
		if err != nil {
			t.Fatalf("open mixedDB: %v", err)
		}
		var turn2RunID string
		_ = mSQL.QueryRow(`SELECT current_run_id FROM sessions WHERE id = ?`, hRep.ID).Scan(&turn2RunID)
		_, _ = mSQL.Exec(`DELETE FROM runtime_events WHERE session_id = ? AND run_id = ?`, hRep.ID, turn2RunID)
		mSQL.Close()

		mixedRecs, err := eca.LoadPublicSessionRecordsFromSQLite(mixedDB, false)
		if err != nil {
			t.Fatalf("load mixedDB: %v", err)
		}
		clonedSchema := *learned.Precedent.Schema
		clonedArt := *learned
		clonedArt.Precedent.Schema = &clonedSchema
		mixedOut, err := eca.ReplicateLearnedPrecedent(ctx, &clonedArt, mixedRecs[0], eca.ReplicationEvidenceRequest{
			LineageRoot:           "lineage_p1_2_mixed_unproven_turn2",
			DistinguishingContext: "mixed_db_turn2_unproven_telemetry_fails_closed",
			RequireIndependent:    true,
			SnapshotWorld: &eca.RoutedSQLiteSnapshotWorld{
				DefaultDBPath: originDB,
				DBBySession:   map[string]string{hOrig.ID: originDB, hRep.ID: mixedDB},
				Obs:           learned.ObservedRefs,
				Versions:      learned.VersionBindings,
			},
		})
		if err != nil {
			t.Fatalf("mixed ReplicateLearnedPrecedent: %v", err)
		}
		if !mixedOut.FailureMatched || !mixedOut.ProbeMatched || !mixedOut.RepairAttempted ||
			mixedOut.VerdictStatus != "unknown" || mixedOut.VerifiedSuccess || mixedOut.LifecycleAfter != eca.SchemaCandidate {
			t.Fatalf("mixed DB with unproven Turn 2 telemetry MUST match failure/probe/repair and retain conservative fail-closed unknown: %+v", mixedOut)
		}
	})
}

func TestCOREACI03_P2_1_RunScopedDenyPauseMultiAttemptCrossRunAndJournalFallback(t *testing.T) {
	ctx := context.Background()

	// 1. Prior run BeforeDelivery deny MUST NOT taint a subsequent clean Run 2 (without checks -> GateStateNotEntered).
	t.Run("PriorRunBeforeDeliveryDeny_DoesNotTaintCleanRun2", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, nil, false, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Run 1 blocked at BeforeDelivery."}},
				{Message: protocol.Message{Content: "Run 2 completes cleanly without checks."}},
			},
		})
		denyRun1 := true
		if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "deny-run1-only",
			events: []runtime.LifecycleEvent{runtime.LifecycleBeforeDelivery},
			fn: func(_ context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				if denyRun1 {
					return runtime.LifecycleResult{Decision: runtime.HookDeny, Feedback: "deny run 1"}, nil
				}
				return runtime.LifecycleResult{Decision: runtime.HookContinue}, nil
			},
		}); err != nil {
			eng.Close()
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}
		_, _ = eng.RunAgent(ctx, sid, runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 2})
		denyRun1 = false
		if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{Policy: "full", ModelRef: "offline/scripted", MaxSteps: 2, Input: "Run 2 succeeds"}); err != nil {
			eng.Close()
			t.Fatalf("Run 2 RunAgent: %v", err)
		}
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateNotEntered {
			t.Fatalf("clean Run 2 after Run 1 BeforeDelivery deny must classify as GateStateNotEntered, got obs=%+v err=%v", obs, err)
		}
	})

	// 2. Prior-run unresumed debug pause (or same-run pause resumed via agent.resumed) MUST NOT
	// misclassify a later unpaused gate cancellation in Run 2 as GateStateTimeoutPaused!
	t.Run("ResumedOrPriorRunDebugPause_DoesNotMisclassifyLaterGateCancelAsTimeout", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "resumed_check_started")
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"slow_check": map[string]any{"kind": "semantic", "command": "touch " + marker + " && sleep 30", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Run 1 pauses at BeforeDelivery and cancels while paused."}},
				{Message: protocol.Message{Content: "Run 2 enters gate without pause and cancels mid-check."}},
			},
		})
		evCh, unsub := eng.Events(256)
		r1Ctx, cancel1 := context.WithCancel(ctx)
		done1 := make(chan error, 1)
		go func() {
			_, rErr := eng.RunAgent(r1Ctx, sid, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
				Debug: &runtime.AgentDebugOptions{
					Breakpoints: []runtime.AgentDebugBreakpoint{{ID: "bp-bd", Event: "BeforeDelivery", Enabled: true}},
				},
			})
			done1 <- rErr
		}()
		paused := false
		timer := time.NewTimer(10 * time.Second)
	waitPause:
		for {
			select {
			case ev := <-evCh:
				if ev.SessionID == sid && ev.Type == "agent.paused" {
					paused = true
					break waitPause
				}
			case <-timer.C:
				break waitPause
			}
		}
		timer.Stop()
		cancel1()
		<-done1
		unsub()
		if !paused {
			eng.Close()
			t.Fatalf("did not observe Run 1 BeforeDelivery pause")
		}

		// Run 2: NO debug breakpoint -> enters slow_check and cancels mid-check!
		r2Ctx, cancel2 := context.WithCancel(ctx)
		done2 := make(chan error, 1)
		go func() {
			_, rErr := eng.RunAgent(r2Ctx, sid, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3, Input: "Run 2 unpaused gate cancel",
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
			})
			done2 <- rErr
		}()
		waitDL := time.Now().Add(10 * time.Second)
		for time.Now().Before(waitDL) {
			if _, sErr := os.Stat(marker); sErr == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel2()
		<-done2
		eng.Close()

		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateIncomplete {
			t.Fatalf("prior-run pause followed by Run 2 unpaused gate cancel must classify as GateStateIncomplete, got obs=%+v err=%v", obs, err)
		}
	})

	// 3. Multi-attempt Run 2 after settled Run 1: Run 1 passes check (entries[0], run_1); Run 2 enters gate
	// twice (entries[1] rejected by Stop hook retry, then entries[2] cancelled mid-check, both run_2).
	// Must still detect cross-run staleness -> GateStateStaleCrossRun + StaleVerdictInvalidated=true!
	t.Run("MultiAttemptRun2AfterSettledRun1_DetectsStaleCrossRun", func(t *testing.T) {
		slowFlag := filepath.Join(t.TempDir(), "slow_attempt2")
		startedMarker := filepath.Join(t.TempDir(), "attempt2_started")
		cmd := "if [ -f " + slowFlag + " ]; then touch " + startedMarker + " && sleep 30; else exit 0; fi"
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"gate_check": map[string]any{"kind": "semantic", "command": cmd, "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Run 1 passes."}},
				{Message: protocol.Message{Content: "Run 2 attempt 1 rejected by Stop hook."}},
				{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "m1", Name: "bash", Arguments: json.RawMessage(`{"command":"echo touch > work.txt"}`)}}}},
				{Message: protocol.Message{Content: "Run 2 attempt 2 enters gate and cancels mid-check."}},
			},
		})
		if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
		}); err != nil {
			eng.Close()
			t.Fatalf("Run 1 pass err: %v", err)
		}
		stopCount := 0
		if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
			id:     "stop-once-then-slow",
			events: []runtime.LifecycleEvent{runtime.LifecycleStop},
			fn: func(_ context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
				stopCount++
				if stopCount == 1 {
					_ = os.WriteFile(slowFlag, []byte("1"), 0o644)
					return runtime.LifecycleResult{Decision: runtime.HookDeny, Feedback: "touch work.txt then retry"}, nil
				}
				return runtime.LifecycleResult{Decision: runtime.HookContinue}, nil
			},
		}); err != nil {
			eng.Close()
			t.Fatalf("RegisterLifecycleHook: %v", err)
		}
		r2Ctx, cancel2 := context.WithCancel(ctx)
		done2 := make(chan error, 1)
		go func() {
			_, rErr := eng.RunAgent(r2Ctx, sid, runtime.AgentOptions{
				Policy: "full", ModelRef: "offline/scripted", MaxSteps: 5, Input: "Run 2 two gate attempts",
				Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 2},
			})
			done2 <- rErr
		}()
		waitDL := time.Now().Add(10 * time.Second)
		for time.Now().Before(waitDL) {
			if _, sErr := os.Stat(startedMarker); sErr == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel2()
		<-done2
		eng.Close()
		obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
		if err != nil || obs.State != eca.GateStateStaleCrossRun || !obs.StaleVerdictInvalidated || obs.GateEnteredCount < 3 {
			t.Fatalf("multi-attempt Run 2 after settled Run 1 must return GateStateStaleCrossRun, got obs=%+v err=%v", obs, err)
		}
	})

	// 4. JournalSeq fallback when checks.gate_entered is loaded from journal (Cursor == 0) while runtime_events
	// still contains an earlier pre-gate session.interrupted row at cursor=1: MUST NOT scan runtime_events
	// WHERE cursor > 0, and MUST read outcome from journal WHERE seq > ge.JournalSeq!
	t.Run("JournalSeqFallback_DoesNotScanPreGateRuntimeEventsAtCursorZero", func(t *testing.T) {
		eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
			"sem_fail": map[string]any{"kind": "semantic", "command": "false", "required": true, "files": []string{}},
		}, true, &p3ScriptedProvider{
			model: "scripted",
			responses: []protocol.ProviderResponse{
				{Message: protocol.Message{Content: "Attempt 1 fails required semantic."}},
				{Message: protocol.Message{Content: "Attempt 2 exhausts MaxRepairs=1 -> blocked_final."}},
			},
		})
		_, _ = eng.RunAgent(ctx, sid, runtime.AgentOptions{
			Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4,
			Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
		})
		eng.Close()

		// Clone DB and delete runtime_events EXCEPT inject a synthetic pre-gate deadline event at cursor=1
		// before journal's checks.gate_entered, plus clear eval_results and sessions.error_json so
		// inspectGateEntryOutcome's journal scan (seq > ge.JournalSeq) is the sole source of settlement!
		jDB := filepath.Join(t.TempDir(), "journal-fallback.db")
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatalf("read dbPath: %v", err)
		}
		if err := os.WriteFile(jDB, raw, 0o600); err != nil {
			t.Fatalf("write jDB: %v", err)
		}
		sDB, err := sql.Open("sqlite3", jDB)
		if err != nil {
			t.Fatalf("open jDB: %v", err)
		}
		var runID string
		_ = sDB.QueryRow(`SELECT current_run_id FROM sessions WHERE id = ?`, sid).Scan(&runID)
		_, _ = sDB.Exec(`DELETE FROM runtime_events WHERE session_id = ?`, sid)
		_, _ = sDB.Exec(`INSERT INTO runtime_events(cursor, id, session_id, run_id, sequence, type, event_json) VALUES (1, 'pre-gate-1', ?, ?, 1, 'session.interrupted', '{"data":{"kind":"deadline"}}')`, sid, runID)
		_, _ = sDB.Exec(`DELETE FROM eval_results WHERE session_id = ?`, sid)
		_, _ = sDB.Exec(`UPDATE sessions SET error_json = '' WHERE id = ?`, sid)
		sDB.Close()

		obs, err := eca.ClassifyVerificationGateState(jDB, sid)
		if err != nil || obs.State != eca.GateStateFailed || !obs.HasDurableGateTelemetry {
			t.Fatalf("journal fallback with Cursor==0 must read blocked_final from journal (not pre-gate cursor=1 deadline), got obs=%+v err=%v", obs, err)
		}
	})
}

func engRegisterCancelOnAfterModelCall(eng *runtime.Engine, cancel context.CancelFunc) error {
	return eng.RegisterLifecycleHook(&p3LifecycleHook{
		id:     "cancel-after-model-call",
		events: []runtime.LifecycleEvent{runtime.LifecycleAfterModelCall},
		fn: func(hctx context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
			cancel()
			<-hctx.Done()
			return runtime.LifecycleResult{Decision: runtime.HookContinue}, hctx.Err()
		},
	})
}

func coreACI03RuntimeEvalRowCount(t *testing.T, dbPath, sessionID string) int {
	t.Helper()
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open %s: %v", dbPath, err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM eval_results WHERE session_id = ? AND (work_unit_id IS NULL OR work_unit_id = '') AND provenance = 'runtime'`, sessionID).Scan(&n); err != nil {
		t.Fatalf("count eval_results: %v", err)
	}
	return n
}

// TestCOREACI03_P1_2_OldFailingRequiredCheckRemovedAndReapproved_StopRunPasses pins the exact
// host-repair scenario: Run 1 fails a required check, the host then removes that check and
// re-approves the (now empty) set, and Run 2 enters the completion gate only through its Stop hook,
// running ZERO new checks/eval rows before finishing. The latest Run 2 completion proposal was
// allowed by the Stop hook, so the session MUST classify completed_passed; Run 1's stale failed
// eval rows are prior evidence and must never be resurrected for Run 2's proposal.
func TestCOREACI03_P1_2_OldFailingRequiredCheckRemovedAndReapproved_StopRunPasses(t *testing.T) {
	ctx := context.Background()
	eng, sid, dbPath, ws := setupCOREACI03ChecksEngine(t, map[string]any{
		"legacy_required": map[string]any{"kind": "semantic", "command": "false", "required": true, "files": []string{}},
	}, true, &p3ScriptedProvider{
		model: "scripted",
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Content: "Attempt 1 fails the old required check."}},
			{Message: protocol.Message{Content: "Attempt 2 exhausts MaxRepairs=1."}},
			{Message: protocol.Message{Content: "Run 2 completes: the Stop hook allows it with no checks."}},
		},
	})

	// Run 1: the required check fails and the run ends semantic_unverified.
	if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 4,
		Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	}); err == nil {
		eng.Close()
		t.Fatalf("Run 1 must fail the old required check")
	}
	if failedRows := coreACI03RuntimeEvalRowCount(t, dbPath, sid); failedRows == 0 {
		eng.Close()
		t.Fatalf("Run 1 must leave durable failed eval rows for the old required check")
	}

	// Host removes the old failing check and re-approves the resulting empty set.
	if err := os.WriteFile(filepath.Join(ws, config.FileName), []byte(`{"checks":{}}`), 0o644); err != nil {
		eng.Close()
		t.Fatalf("rewrite project checks config: %v", err)
	}
	st, err := eng.CheckApprovalState(ctx)
	if err != nil {
		eng.Close()
		t.Fatalf("CheckApprovalState after removing checks: %v", err)
	}
	if len(st.Checks) != 0 {
		eng.Close()
		t.Fatalf("host removal must leave zero configured checks, got %d", len(st.Checks))
	}
	if _, err := eng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
		SetDigest: st.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-03-p1-2-host",
	}); err != nil {
		eng.Close()
		t.Fatalf("ApproveChecks after host removal: %v", err)
	}

	// Run 2 reaches the completion gate through the Stop hook only.
	if err := eng.RegisterLifecycleHook(&p3LifecycleHook{
		id:     "p1-2-stop-allows",
		events: []runtime.LifecycleEvent{runtime.LifecycleStop},
		fn: func(_ context.Context, _ runtime.LifecycleRequest) (runtime.LifecycleResult, error) {
			return runtime.LifecycleResult{Decision: runtime.HookContinue}, nil
		},
	}); err != nil {
		eng.Close()
		t.Fatalf("RegisterLifecycleHook: %v", err)
	}
	before := coreACI03RuntimeEvalRowCount(t, dbPath, sid)
	if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3, Input: "Run 2 after the host removed the failing check",
	}); err != nil {
		eng.Close()
		t.Fatalf("Run 2 must complete without checks: %v", err)
	}
	after := coreACI03RuntimeEvalRowCount(t, dbPath, sid)
	eng.Close()
	if after != before {
		t.Fatalf("Run 2 must run zero new checks/eval rows, before=%d after=%d", before, after)
	}

	obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
	if err != nil || obs.State != eca.GateStatePassed || !obs.HasDurableGateTelemetry || obs.GateEnteredCount < 2 {
		t.Fatalf("old failing required check removed+reapproved then zero-eval Stop run must classify completed_passed, got obs=%+v err=%v", obs, err)
	}
}

// TestCOREACI03_P1_2_PositiveInRunReusedCheckEvidenceStaysPassed is the positive control for the
// proposal-linked outcome: a run that enters the gate for its own proposal, decides one required
// passing check, and lets the verification gate reuse that in-run verdict (exactly one eval row)
// still classifies completed_passed.
func TestCOREACI03_P1_2_PositiveInRunReusedCheckEvidenceStaysPassed(t *testing.T) {
	ctx := context.Background()
	eng, sid, dbPath, _ := setupCOREACI03ChecksEngine(t, map[string]any{
		"reused_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
	}, true, &p3ScriptedProvider{
		model: "scripted",
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Content: "Run 1 passes; the verification gate reuses the in-run check verdict."}},
		},
	})
	if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
		Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	}); err != nil {
		eng.Close()
		t.Fatalf("positive in-run reused-evidence run: %v", err)
	}
	rows := coreACI03RuntimeEvalRowCount(t, dbPath, sid)
	eng.Close()
	if rows != 1 {
		t.Fatalf("decideRequired + verificationGate must decide the required check once and reuse it in-run, got %d eval rows", rows)
	}
	obs, err := eca.ClassifyVerificationGateState(dbPath, sid)
	if err != nil || obs.State != eca.GateStatePassed || obs.GateEnteredCount != 1 || obs.LatestGateRequestID == "" {
		t.Fatalf("in-run reused check evidence must classify completed_passed, got obs=%+v err=%v", obs, err)
	}
}

// TestCOREACI03_P1_3_CrashedGateEntryWithLaterGatelessRun_StaysIncomplete pins the crash-retention
// scenario. Run A enters the gate for its completion proposal, then the process dies before the
// step record or any post-gate terminal event is written. The host later removes the checks, and
// Run B completes without entering the gate at all. Run A's runtime_events are pruned by retention
// while its durable gate-entry journal row survives. The classifier MUST keep that gate entry
// unsettled (entered_incomplete) because Run B's completion belongs to a different run/proposal;
// it must never settle Run A's gate with Run B's terminal status. No earlier gate exists, so
// entered_incomplete (not stale_cross_run) is the exact expectation.
func TestCOREACI03_P1_3_CrashedGateEntryWithLaterGatelessRun_StaysIncomplete(t *testing.T) {
	ctx := context.Background()
	eng, sid, dbPath, ws := setupCOREACI03ChecksEngine(t, map[string]any{
		"runtime_pass": map[string]any{"kind": "semantic", "command": "true", "required": true, "files": []string{}},
	}, true, &p3ScriptedProvider{
		model: "scripted",
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Content: "Run A passes the gate, then dies after gate entry."}},
			{Message: protocol.Message{Content: "Run B completes without entering the gate."}},
		},
	})

	// Run A: enters the gate for its completion proposal and settles it normally.
	if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 3,
		Verification: &runtime.VerificationOptions{RequireSemantic: true, MaxRepairs: 1},
	}); err != nil {
		eng.Close()
		t.Fatalf("Run A: %v", err)
	}

	// Host removes the checks and re-approves the empty set, so Run B completes with no gate.
	if err := os.WriteFile(filepath.Join(ws, config.FileName), []byte(`{"checks":{}}`), 0o644); err != nil {
		eng.Close()
		t.Fatalf("rewrite project checks config: %v", err)
	}
	st, err := eng.CheckApprovalState(ctx)
	if err != nil {
		eng.Close()
		t.Fatalf("CheckApprovalState: %v", err)
	}
	if len(st.Checks) != 0 {
		eng.Close()
		t.Fatalf("host removal must leave zero configured checks, got %d", len(st.Checks))
	}
	if _, err := eng.ApproveChecks(ctx, runtime.ApproveChecksRequest{
		SetDigest: st.SetDigest, ApprovedBy: runtime.ApprovedByUser, Actor: "core-aci-03-p1-3-host",
	}); err != nil {
		eng.Close()
		t.Fatalf("ApproveChecks: %v", err)
	}
	if _, err := eng.RunAgent(ctx, sid, runtime.AgentOptions{
		Policy: "full", ModelRef: "offline/scripted", MaxSteps: 2, Input: "Run B gateless completion",
	}); err != nil {
		eng.Close()
		t.Fatalf("Run B must complete without entering the gate: %v", err)
	}
	eng.Close()

	// Temp-DB retention fixture: emulate the crash's durable state and prune Run A's runtime events
	// while keeping the journal (the gate entry itself, and Run B's later journal rows) intact.
	crashDB := filepath.Join(t.TempDir(), "p1-3-crash.db")
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read db: %v", err)
	}
	if err := os.WriteFile(crashDB, raw, 0o600); err != nil {
		t.Fatalf("write crash db: %v", err)
	}
	db, err := sql.Open("sqlite3", crashDB)
	if err != nil {
		t.Fatalf("open crash db: %v", err)
	}
	defer db.Close()

	var (
		gateSeq  int64
		gateStep int64
		topRun   string
		dataRun  string
		gateReq  string
	)
	if err := db.QueryRow(`SELECT seq,
		COALESCE(json_extract(payload_json, '$.runId'), ''),
		COALESCE(json_extract(payload_json, '$.data.runId'), ''),
		COALESCE(json_extract(payload_json, '$.data.step'), 0),
		COALESCE(json_extract(payload_json, '$.data.requestId'), '')
		FROM journal WHERE event = 'checks.gate_entered' AND json_extract(payload_json, '$.sessionId') = ?
		ORDER BY seq ASC LIMIT 1`, sid).Scan(&gateSeq, &topRun, &dataRun, &gateStep, &gateReq); err != nil {
		t.Fatalf("read Run A gate entry: %v", err)
	}
	crashRun := strings.TrimSpace(topRun)
	if crashRun == "" {
		crashRun = strings.TrimSpace(dataRun)
	}
	if crashRun == "" {
		t.Fatalf("Run A gate entry has no run identity")
	}

	// Run A's recorded step and every post-gate durable row it wrote are absent after a crash. Only
	// its gate entry survives; Run B's rows come later and must not be treated as Run A's outcome.
	var aCompleteSeq int64
	if err := db.QueryRow(`SELECT COALESCE(MIN(seq), 0) FROM journal
		WHERE event = 'session.complete' AND json_extract(payload_json, '$.sessionId') = ? AND seq > ?`, sid, gateSeq).Scan(&aCompleteSeq); err != nil {
		t.Fatalf("find Run A session.complete: %v", err)
	}
	if aCompleteSeq > gateSeq {
		if _, err := db.Exec(`DELETE FROM journal WHERE seq > ? AND seq <= ? AND json_extract(payload_json, '$.sessionId') = ?`, gateSeq, aCompleteSeq, sid); err != nil {
			t.Fatalf("simulate crash journal: %v", err)
		}
	}
	if gateReq != "" {
		if _, err := db.Exec(`DELETE FROM agent_steps WHERE session_id = ? AND json_extract(json, '$.projection.requestId') = ?`, sid, gateReq); err != nil {
			t.Fatalf("simulate crash step deletion: %v", err)
		}
	} else if gateStep > 0 {
		if _, err := db.Exec(`DELETE FROM agent_steps WHERE session_id = ? AND step = ?`, sid, gateStep); err != nil {
			t.Fatalf("simulate crash step deletion: %v", err)
		}
	}

	var aMaxCursor int64
	if err := db.QueryRow(`SELECT COALESCE(MAX(cursor), 0) FROM runtime_events WHERE session_id = ? AND run_id = ?`, sid, crashRun).Scan(&aMaxCursor); err != nil {
		t.Fatalf("read Run A runtime high watermark: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM runtime_events WHERE session_id = ? AND run_id = ?`, sid, crashRun); err != nil {
		t.Fatalf("prune Run A runtime events: %v", err)
	}
	if aMaxCursor > 0 {
		if _, err := db.Exec(`INSERT INTO runtime_event_retention(session_id, pruned_through) VALUES(?, ?)
			ON CONFLICT(session_id) DO UPDATE SET pruned_through = MAX(pruned_through, excluded.pruned_through)`, sid, aMaxCursor); err != nil {
			t.Fatalf("record retention prune: %v", err)
		}
	}

	obs, err := eca.ClassifyVerificationGateState(crashDB, sid)
	if err != nil {
		t.Fatalf("classify crashed/retention DB: %v", err)
	}
	if obs.State != eca.GateStateIncomplete {
		t.Fatalf("Run A gate entry must stay unsettled after its crash even though Run B completed gatelessly; want entered_incomplete, got obs=%+v", obs)
	}
	if !obs.HasDurableGateTelemetry || obs.GateEnteredCount != 1 || obs.LatestGateRunID != crashRun {
		t.Fatalf("crash/retention observation must retain exactly Run A's durable gate entry: obs=%+v wantRun=%s", obs, crashRun)
	}
}
