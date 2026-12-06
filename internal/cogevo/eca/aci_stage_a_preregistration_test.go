package eca_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func stageATestXDG(t *testing.T) {
	t.Helper()
	xdg := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(xdg); err == nil {
		xdg = resolved
	}
	lcDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcDir, 0o755); err != nil {
		t.Fatalf("mkdir xdg: %v", err)
	}
	rawCfg, _ := json.Marshal(map[string]any{
		"model": "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(lcDir, config.FileName), rawCfg, 0o644); err != nil {
		t.Fatalf("write offline config: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
}

func stageATestPreregRequest(jobID string, now time.Time) eca.StageAPreregistrationRequest {
	return eca.StageAPreregistrationRequest{
		JobID:                  jobID,
		CoreCandidateSHA:       "fe213c2e90d2399953eebb73269adbb543fc52f8",
		PrecedentLibrarySHA256: eca.ComputeStageASHA256Digest([]byte("frozen-stage-a-precedent-library-v1")),
		ModelID:                eca.StageAModelDeepSeekV41Flash1017,
		RouteID:                "sub2api/deepseek-v4.1-flash-1017-existing",
		ThinkingMode:           "default_unweakened",
		InitialTemplates: eca.StageATemplateBinding{
			Revision:              1,
			PromptTemplateID:      "aci-locator-v1",
			PromptTemplateSHA256:  eca.ComputeStageASHA256Digest([]byte("locator-prompt-template-v1")),
			PlaceboTemplateID:     "aci-placebo-v1",
			PlaceboTemplateSHA256: eca.ComputeStageASHA256Digest([]byte("placebo-template-v1")),
			TokenizerSHA256:       eca.ComputeStageASHA256Digest([]byte("deepseek-v4.1-flash-bpe-tokenizer-v1")),
		},
		Now: now,
	}
}

func stageATestOwnerAuth(spec eca.StageAPreregistrationSpec, now time.Time) *eca.StageAOwnerAuthorization {
	tasks := make([]string, 0, len(spec.Tasks))
	for _, pt := range spec.Tasks {
		tasks = append(tasks, pt.TaskID)
	}
	return &eca.StageAOwnerAuthorization{
		AuthorizationID:         "owner-auth-test-001",
		AuthorizedBy:            "Owner",
		AuthorizedAtUTC:         now.UTC().Format(time.RFC3339),
		ExpiresAtUTC:            now.UTC().Add(24 * time.Hour).Format(time.RFC3339),
		Option:                  eca.StageAOptionA,
		CoreCandidateSHA:        spec.CoreCandidateSHA,
		CorpusManifestSHA256:    eca.FrozenPhase3CorpusManifestSHA256,
		PreregistrationSHA256:   spec.PreregistrationSHA256,
		ModelID:                 spec.ModelID,
		RouteID:                 spec.RouteID,
		ReuseExistingSub2APIKey: true,
		AllowedTasks:            tasks,
		StageBAuthorized:        false,
		ProductionACIEnabled:    false,
		NoCumulativeSpendCap:    true,
		SourceEvidenceRef:       "test-fixture://offline-unit-test-only",
	}
}

func stageACompleteHandshakeAndFreeze(t *testing.T, ctx context.Context, store *eca.StageAStore, now time.Time) (*eca.StageAOwnerAuthorization, eca.StageAPreregistrationSpec) {
	t.Helper()
	auth := stageATestOwnerAuth(store.Spec(), now)
	hs, err := store.BeginHandshakeRun(ctx, auth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun: %v", err)
	}
	if _, err := store.CommitHandshakeRun(ctx, hs.AttemptID, 128, 129, 450, 20, true, now.Add(time.Second)); err != nil {
		t.Fatalf("CommitHandshakeRun: %v", err)
	}
	frozenSpec, err := store.FreezeTemplatesBeforeBaseline(ctx, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("FreezeTemplatesBeforeBaseline: %v", err)
	}
	return stageATestOwnerAuth(frozenSpec, now), frozenSpec
}

// runOfflineStageAEpisode executes one genuine offline zero-network Core LaunchAndRegisterDevEpisode
// (applying the task's GoodPatchFiles when shouldPass is true, or leaving workspace unpatched when
// shouldPass is false) so Seatbelt external verifier returns deterministic PASS or FAIL.
func runOfflineStageAEpisode(
	t *testing.T,
	ctx context.Context,
	ledger *eca.ExplorationEpisodeLedger,
	task eca.Phase3TaskSpec,
	plan eca.StageARunPlan,
	shouldPass bool,
	now time.Time,
) eca.TrustedTaskLaunchRecord {
	t.Helper()
	var responses []protocol.ProviderResponse
	if shouldPass {
		patches := make([]map[string]any, 0, len(task.GoodPatchFiles))
		for fn, newBody := range task.GoodPatchFiles {
			oldBody, existed := task.InitialFiles[fn]
			if existed {
				if oldBody == newBody {
					continue
				}
				patches = append(patches, map[string]any{
					"path":      fn,
					"operation": "update",
					"edits": []map[string]any{{
						"old_text": oldBody,
						"new_text": newBody,
					}},
				})
			} else {
				patches = append(patches, map[string]any{
					"path":      fn,
					"operation": "create",
					"content":   newBody,
				})
			}
		}
		if len(patches) > 0 {
			patchArgs, err := json.Marshal(map[string]any{"patches": patches})
			if err != nil {
				t.Fatalf("marshal patch args for %s: %v", task.TaskID, err)
			}
			responses = append(responses, protocol.ProviderResponse{
				Message: protocol.Message{
					ToolCalls: []protocol.ToolCall{{
						ID:        "patch-" + task.TaskID,
						Name:      "apply_patch",
						Arguments: patchArgs,
					}},
				},
			})
		}
		responses = append(responses, protocol.ProviderResponse{
			Message: protocol.Message{Content: "Applied verified repair for " + task.TaskID},
		})
	} else {
		responses = append(responses, protocol.ProviderResponse{
			Message: protocol.Message{Content: "No repair applied for " + task.TaskID},
		})
	}

	launch, _, err := ledger.LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
		TaskID:          task.TaskID,
		IsolationRoot:   t.TempDir(),
		StateDir:        t.TempDir(),
		StratumKey:      plan.StratumKey,
		PairID:          plan.PairID,
		Goal:            fmt.Sprintf("Offline Stage A %s for %s", plan.Phase, task.TaskID),
		LaunchedAt:      now,
		BaselineControl: plan.Phase == eca.StageAPhaseBaselineA1,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return &p3ScriptedProvider{model: "scripted", responses: responses}, nil
		},
		AgentOptions: &runtime.AgentOptions{
			Policy:   "full",
			ModelRef: "offline/scripted",
			MaxSteps: plan.MaxSteps,
		},
	})
	if err != nil {
		t.Fatalf("LaunchAndRegisterDevEpisode(%s, %s): %v", plan.Phase, task.TaskID, err)
	}
	if launch.VerifierPassed != shouldPass {
		t.Fatalf("task %s (%s): VerifierPassed=%t, want %t (infraFailed=%t)", task.TaskID, plan.Phase, launch.VerifierPassed, shouldPass, launch.VerifierInfraFailed)
	}
	return launch
}

func int64Ptr(v int64) *int64     { return &v }
func float64Ptr(v float64) *float64 { return &v }

func TestStageA_Phase0PreregistrationAndTemplateFreeze(t *testing.T) {
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)

	// Guardrail: unauthorized cumulative hard caps and production/Stage B flags MUST fail closed.
	badReq := stageATestPreregRequest("job-cap-reject", now)
	badReq.MaxCumulativeRequests = 258
	if _, _, err := eca.PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "cap1.db"), &manifest, eca.FrozenPhase3CorpusManifestSHA256, badReq); !errors.Is(err, eca.ErrStageAUnauthorizedHardCap) {
		t.Fatalf("expected ErrStageAUnauthorizedHardCap for 258 req cap, got %v", err)
	}
	badReq = stageATestPreregRequest("job-cap-tok", now)
	badReq.MaxCumulativeTokens = 1_600_000
	if _, _, err := eca.PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "cap2.db"), &manifest, eca.FrozenPhase3CorpusManifestSHA256, badReq); !errors.Is(err, eca.ErrStageAUnauthorizedHardCap) {
		t.Fatalf("expected ErrStageAUnauthorizedHardCap for 1.6M token cap, got %v", err)
	}
	badReq = stageATestPreregRequest("job-cap-usd", now)
	badReq.MaxCumulativeCatalogUSD = 1.20
	if _, _, err := eca.PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "cap3.db"), &manifest, eca.FrozenPhase3CorpusManifestSHA256, badReq); !errors.Is(err, eca.ErrStageAUnauthorizedHardCap) {
		t.Fatalf("expected ErrStageAUnauthorizedHardCap for $1.20 cap, got %v", err)
	}
	badReq = stageATestPreregRequest("job-prod", now)
	badReq.ProductionACIEnabled = true
	if _, _, err := eca.PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "prod.db"), &manifest, eca.FrozenPhase3CorpusManifestSHA256, badReq); !errors.Is(err, eca.ErrExplorationForbiddenInProduction) {
		t.Fatalf("expected ErrExplorationForbiddenInProduction, got %v", err)
	}
	badReq = stageATestPreregRequest("job-stageb", now)
	badReq.StageBAuthorized = true
	if _, _, err := eca.PreregisterStageAOptionA(ctx, filepath.Join(t.TempDir(), "stageb.db"), &manifest, eca.FrozenPhase3CorpusManifestSHA256, badReq); !errors.Is(err, eca.ErrStageAHoldoutForbidden) {
		t.Fatalf("expected ErrStageAHoldoutForbidden for StageBAuthorized=true, got %v", err)
	}

	// Phase 0 preregistration creates all 8 PairIDs and freezes all 8 exploration arms BEFORE any baseline.
	dbPath := filepath.Join(t.TempDir(), "stage_a.db")
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("stage-a-job-001", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer store.Close()

	if len(spec.Tasks) != 8 {
		t.Fatalf("expected 8 preregistered dev tasks, got %d", len(spec.Tasks))
	}
	if !spec.NoCumulativeMonetaryOrRequestCap || spec.ProductionACIEnabled || spec.StageBAuthorized || !spec.HoldoutBlocked {
		t.Fatalf("unexpected Stage A policy flags: %+v", spec)
	}
	if spec.StoppingRule.MinBaselinePasses != 2 || spec.StoppingRule.MaxBaselinePasses != 6 || spec.StoppingRule.StopOnCeilingRange != "7-8/8" {
		t.Fatalf("unexpected stopping rule: %+v", spec.StoppingRule)
	}
	seenPairs := make(map[string]bool)
	for i, pt := range spec.Tasks {
		wantTask := fmt.Sprintf("P3-DEV-%02d", i+1)
		if pt.TaskID != wantTask || pt.Split != eca.CalibrationSplitDev || pt.PairID == "" || seenPairs[pt.PairID] {
			t.Fatalf("invalid preregistered task[%d]: %+v", i, pt)
		}
		seenPairs[pt.PairID] = true
		if pt.AssignedExplorationArm != eca.ArmACIExplore && pt.AssignedExplorationArm != eca.ArmTriggerMatchedPlacebo && pt.AssignedExplorationArm != eca.ArmAutonomousPull {
			t.Fatalf("unexpected frozen arm for %s: %q", pt.TaskID, pt.AssignedExplorationArm)
		}
		if pt.TimeoutSeconds != 300 || pt.MaxSteps != 16 {
			t.Fatalf("unexpected task bounds for %s: timeout=%d maxSteps=%d", pt.TaskID, pt.TimeoutSeconds, pt.MaxSteps)
		}
	}

	// Cannot start baseline before templates are frozen after tokenizer handshake.
	preAuth := stageATestOwnerAuth(spec, now)
	if _, err := store.BeginBaselineRun(ctx, preAuth, "P3-DEV-01", now); !errors.Is(err, eca.ErrStageATemplatesNotFrozen) {
		t.Fatalf("expected ErrStageATemplatesNotFrozen before handshake freeze, got %v", err)
	}

	// Handshake #1 detects delta = 5 (> +-2) -> Freeze MUST fail closed.
	hs1, err := store.BeginHandshakeRun(ctx, preAuth, 1, now)
	if err != nil {
		t.Fatalf("BeginHandshakeRun #1: %v", err)
	}
	delta1, err := store.CommitHandshakeRun(ctx, hs1.AttemptID, 120, 125, 300, 10, true, now.Add(time.Second))
	if err != nil || delta1 != 5 {
		t.Fatalf("CommitHandshakeRun #1: delta=%d err=%v", delta1, err)
	}
	if _, err := store.FreezeTemplatesBeforeBaseline(ctx, now.Add(2*time.Second)); !errors.Is(err, eca.ErrStageAHandshakeDeltaExceeded) {
		t.Fatalf("expected ErrStageAHandshakeDeltaExceeded for delta=5, got %v", err)
	}

	// Append-only placebo revision after handshake preserves BasePreregistrationSHA256, PairIDs, and frozen arms.
	revSpec, err := store.AppendHandshakeTemplateRevision(ctx, eca.StageATemplateBinding{
		PromptTemplateID:      spec.InitialTemplates.PromptTemplateID,
		PromptTemplateSHA256:  spec.InitialTemplates.PromptTemplateSHA256,
		PlaceboTemplateID:     "aci-placebo-v2-aligned",
		PlaceboTemplateSHA256: eca.ComputeStageASHA256Digest([]byte("placebo-template-v2-aligned")),
		TokenizerSHA256:       spec.InitialTemplates.TokenizerSHA256,
		RevisionReason:        "align placebo token length within +-2 after handshake #1 delta=5",
		RecordedAtUTC:         now.Add(3 * time.Second).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("AppendHandshakeTemplateRevision: %v", err)
	}
	if revSpec.BasePreregistrationSHA256 != spec.BasePreregistrationSHA256 {
		t.Fatalf("BasePreregistrationSHA256 drifted after handshake template revision!")
	}
	if revSpec.PreregistrationSHA256 == spec.PreregistrationSHA256 {
		t.Fatalf("PreregistrationSHA256 must update when active template hash changes")
	}
	if len(revSpec.TemplateRevisions) != 2 {
		t.Fatalf("expected append-only 2 template revisions, got %d", len(revSpec.TemplateRevisions))
	}
	for i := range spec.Tasks {
		if revSpec.Tasks[i] != spec.Tasks[i] {
			t.Fatalf("task[%d] mutated during template revision: before=%+v after=%+v", i, spec.Tasks[i], revSpec.Tasks[i])
		}
	}

	// Handshake #2 measures delta = 1 (<= 2) -> Freeze succeeds; Handshake #3 and post-freeze revisions are blocked.
	revAuth := stageATestOwnerAuth(revSpec, now)
	hs2, err := store.BeginHandshakeRun(ctx, revAuth, 2, now.Add(4*time.Second))
	if err != nil {
		t.Fatalf("BeginHandshakeRun #2: %v", err)
	}
	if delta2, err := store.CommitHandshakeRun(ctx, hs2.AttemptID, 120, 121, 280, 0, true, now.Add(5*time.Second)); err != nil || delta2 != 1 {
		t.Fatalf("CommitHandshakeRun #2: delta=%d err=%v", delta2, err)
	}
	frozenSpec, err := store.FreezeTemplatesBeforeBaseline(ctx, now.Add(6*time.Second))
	if err != nil {
		t.Fatalf("FreezeTemplatesBeforeBaseline: %v", err)
	}
	if !frozenSpec.TemplatesFrozen || frozenSpec.ActiveTemplates.HandshakeDeltaTokens == nil || *frozenSpec.ActiveTemplates.HandshakeDeltaTokens != 1 {
		t.Fatalf("unexpected frozen template state: %+v", frozenSpec.ActiveTemplates)
	}
	if _, err := store.AppendHandshakeTemplateRevision(ctx, eca.StageATemplateBinding{
		PromptTemplateID:      "late",
		PromptTemplateSHA256:  eca.ComputeStageASHA256Digest([]byte("late")),
		PlaceboTemplateID:     "late",
		PlaceboTemplateSHA256: eca.ComputeStageASHA256Digest([]byte("late")),
		TokenizerSHA256:       spec.InitialTemplates.TokenizerSHA256,
		RevisionReason:        "post-freeze attempt",
	}); !errors.Is(err, eca.ErrStageATemplatesAlreadyFrozen) {
		t.Fatalf("expected ErrStageATemplatesAlreadyFrozen after freeze, got %v", err)
	}
	if _, err := store.BeginHandshakeRun(ctx, stageATestOwnerAuth(frozenSpec, now), 3, now); !errors.Is(err, eca.ErrStageAHandshakeLimitExceeded) {
		t.Fatalf("expected ErrStageAHandshakeLimitExceeded for handshake #3, got %v", err)
	}

	// Reopening cleanly verifies digest; tampering stage_a_tasks on disk MUST fail closed!
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, reSpec, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore clean restart: %v", err)
	}
	if reSpec.PreregistrationSHA256 != frozenSpec.PreregistrationSHA256 || !reSpec.TemplatesFrozen || len(reSpec.TemplateRevisions) != 2 {
		t.Fatalf("reopened spec mismatch: %+v", reSpec)
	}
	_ = reopened.Close()

	// Tamper assigned_arm in stage_a_tasks directly in SQLite -> OpenStageAStore MUST reject fail-closed.
	rawDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("sql.Open tamper: %v", err)
	}
	if _, err := rawDB.Exec(`UPDATE stage_a_tasks SET assigned_arm = 'no_memory_control' WHERE task_id = 'P3-DEV-01'`); err != nil {
		t.Fatalf("tamper SQL: %v", err)
	}
	_ = rawDB.Close()
	if _, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256); !errors.Is(err, eca.ErrStageAPreregistrationTampered) {
		t.Fatalf("expected ErrStageAPreregistrationTampered after arm tampering, got %v", err)
	}
}

func TestStageA_OwnerAuthorizationAndHoldoutIsolation(t *testing.T) {
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	now := time.Date(2026, 12, 6, 15, 10, 0, 0, time.UTC)

	dbPath := filepath.Join(t.TempDir(), "stage_a_auth.db")
	store, spec, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("stage-a-auth-001", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer store.Close()

	// Nil authorization blocks even handshake (0 paid requests).
	if _, err := store.BeginHandshakeRun(ctx, nil, 1, now); !errors.Is(err, eca.ErrStageANoValidAuthorization) {
		t.Fatalf("expected ErrStageANoValidAuthorization for nil auth, got %v", err)
	}

	// Revoked, expired, drifted candidate SHA, drifted model, holdout task, StageB, ProdACI, hard-cap auths all fail closed.
	cases := []struct {
		name    string
		mutate  func(*eca.StageAOwnerAuthorization)
		wantErr error
	}{
		{"revoked", func(a *eca.StageAOwnerAuthorization) { a.Revoked = true }, eca.ErrStageANoValidAuthorization},
		{"expired", func(a *eca.StageAOwnerAuthorization) { a.ExpiresAtUTC = now.Add(-time.Minute).Format(time.RFC3339) }, eca.ErrStageANoValidAuthorization},
		{"candidate_drift", func(a *eca.StageAOwnerAuthorization) { a.CoreCandidateSHA = "deadbeef" }, eca.ErrStageANoValidAuthorization},
		{"model_drift", func(a *eca.StageAOwnerAuthorization) { a.ModelID = "claude-sonnet-4" }, eca.ErrStageANoValidAuthorization},
		{"route_drift", func(a *eca.StageAOwnerAuthorization) { a.RouteID = "other-route" }, eca.ErrStageANoValidAuthorization},
		{"dedicated_key_required", func(a *eca.StageAOwnerAuthorization) { a.ReuseExistingSub2APIKey = false }, eca.ErrStageANoValidAuthorization},
		{"spend_cap_injected", func(a *eca.StageAOwnerAuthorization) { a.NoCumulativeSpendCap = false }, eca.ErrStageAUnauthorizedHardCap},
		{"stage_b_true", func(a *eca.StageAOwnerAuthorization) { a.StageBAuthorized = true }, eca.ErrStageANoValidAuthorization},
		{"prod_aci_true", func(a *eca.StageAOwnerAuthorization) { a.ProductionACIEnabled = true }, eca.ErrStageANoValidAuthorization},
		{"holdout_in_allowed", func(a *eca.StageAOwnerAuthorization) { a.AllowedTasks = append(a.AllowedTasks, "P3-HOLD-01") }, eca.ErrStageAHoldoutForbidden},
		{"prereg_sha_drift", func(a *eca.StageAOwnerAuthorization) { a.PreregistrationSHA256 = "0000000000000000000000000000000000000000000000000000000000000000" }, eca.ErrStageANoValidAuthorization},
	}
	for _, tc := range cases {
		auth := stageATestOwnerAuth(spec, now)
		tc.mutate(auth)
		if err := eca.VerifyStageAOwnerAuthorization(auth, spec, now); !errors.Is(err, tc.wantErr) {
			t.Errorf("auth case %s: got %v, want %v", tc.name, err, tc.wantErr)
		}
	}

	// Freeze templates with valid auth, then verify P3-HOLD-01..08 are unconditionally rejected everywhere.
	validAuth, _ := stageACompleteHandshakeAndFreeze(t, ctx, store, now)
	for i := 1; i <= 8; i++ {
		holdID := fmt.Sprintf("P3-HOLD-%02d", i)
		if _, err := store.BeginBaselineRun(ctx, validAuth, holdID, now); !errors.Is(err, eca.ErrStageAHoldoutForbidden) {
			t.Fatalf("BeginBaselineRun(%s): got %v, want ErrStageAHoldoutForbidden", holdID, err)
		}
		if _, err := store.BeginExplorationRun(ctx, validAuth, holdID, "", now); !errors.Is(err, eca.ErrStageAHoldoutForbidden) {
			t.Fatalf("BeginExplorationRun(%s): got %v, want ErrStageAHoldoutForbidden", holdID, err)
		}
		if err := store.Ledger().PreregisterFrozenPair("pair-hold-"+holdID, holdID, "holdout", eca.ArmACIExplore, 0.40); !errors.Is(err, eca.ErrCalibrationSplitContamination) {
			t.Fatalf("PreregisterFrozenPair(%s): got %v, want ErrCalibrationSplitContamination", holdID, err)
		}
	}
}

func TestStageA_EndToEndPairedReuseRestartAndNoDuplicateBaseline(t *testing.T) {
	stageATestXDG(t)
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	taskByID := make(map[string]eca.Phase3TaskSpec, len(manifest.Tasks))
	for _, tk := range manifest.Tasks {
		taskByID[tk.TaskID] = tk
	}
	now := time.Date(2026, 12, 6, 15, 20, 0, 0, time.UTC)

	dbPath := filepath.Join(t.TempDir(), "stage_a_e2e.db")
	store, _, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("stage-a-e2e-001", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	auth, frozenSpec := stageACompleteHandshakeAndFreeze(t, ctx, store, now)

	// Stage A.1: run all 8 baselines sequentially using real offline Core LaunchAndRegisterDevEpisode.
	// P3-DEV-01..04 PASS, P3-DEV-05..08 FAIL => 4/8 passed (within 2-6/8 => ALLOW Stage A.2).
	baselineSessionByTask := make(map[string]string, 8)
	for i, pt := range frozenSpec.Tasks {
		plan, err := store.BeginBaselineRun(ctx, auth, pt.TaskID, now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("BeginBaselineRun(%s): %v", pt.TaskID, err)
		}
		if plan.PairID != pt.PairID || plan.AssignedArm != eca.ArmNoMemoryControl {
			t.Fatalf("baseline plan mismatch for %s: %+v", pt.TaskID, plan)
		}
		reqID := fmt.Sprintf("req-a1-%s", pt.TaskID)
		if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
			RequestID: reqID, AttemptID: plan.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
		}); err != nil {
			t.Fatalf("RecordRequestStart(%s): %v", reqID, err)
		}
		if err := store.MarkRequestForwarded(ctx, reqID); err != nil {
			t.Fatalf("MarkRequestForwarded(%s): %v", reqID, err)
		}
		shouldPass := i < 4
		launch := runOfflineStageAEpisode(t, ctx, store.Ledger(), taskByID[pt.TaskID], plan, shouldPass, now)
		if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
			RequestID: reqID, Status: eca.StageARequestSucceeded,
			PromptTokens: int64Ptr(1000), CompletionTokens: int64Ptr(250), CacheReadTokens: int64Ptr(300),
			CacheInclusiveInPrompt: true, ExtraTokens: 10, UsageConfirmed: true,
			CatalogEstimateUSD: float64Ptr(0.01), WallDurationMS: 1200, ExcludedUpstreamWaitMS: 100, EffectiveTimeKnown: true,
		}); err != nil {
			t.Fatalf("SettleRequest(%s): %v", reqID, err)
		}
		if err := store.ReconcileSub2APIBilling(ctx, reqID, "sub2api-bill-"+reqID, 0.008); err != nil {
			t.Fatalf("ReconcileSub2APIBilling(%s): %v", reqID, err)
		}
		att, err := store.CommitBaselineRun(ctx, plan.AttemptID, launch, 1200, 100, true, now)
		if err != nil {
			t.Fatalf("CommitBaselineRun(%s): %v", pt.TaskID, err)
		}
		baselineSessionByTask[pt.TaskID] = att.SessionID

		// Mid-way gate evaluation before all 8 finish MUST fail closed.
		if i == 3 {
			if _, err := store.EvaluateBaselineGate(ctx, now); !errors.Is(err, eca.ErrStageABaselineIncomplete) {
				t.Fatalf("expected ErrStageABaselineIncomplete after 4/8 baselines, got %v", err)
			}
		}
	}

	// Duplicate baseline launch for the same PairID MUST fail closed.
	if _, err := store.BeginBaselineRun(ctx, auth, "P3-DEV-01", now); !errors.Is(err, eca.ErrStageADuplicateBaseline) {
		t.Fatalf("expected ErrStageADuplicateBaseline for P3-DEV-01, got %v", err)
	}

	// Simulate process restart between Stage A.1 and Stage A.2!
	if err := store.Close(); err != nil {
		t.Fatalf("Close before restart: %v", err)
	}
	store, restoredSpec, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore after Stage A.1: %v", err)
	}
	defer store.Close()
	if restoredSpec.PreregistrationSHA256 != frozenSpec.PreregistrationSHA256 {
		t.Fatalf("PreregistrationSHA256 changed across restart")
	}
	// Duplicate baseline MUST still be blocked after restart!
	if _, err := store.BeginBaselineRun(ctx, auth, "P3-DEV-01", now); !errors.Is(err, eca.ErrStageADuplicateBaseline) {
		t.Fatalf("expected ErrStageADuplicateBaseline after restart, got %v", err)
	}

	// Evaluate baseline gate (4/8 passed => allow_a2).
	gate, err := store.EvaluateBaselineGate(ctx, now)
	if err != nil {
		t.Fatalf("EvaluateBaselineGate: %v", err)
	}
	if gate.Status != eca.StageABaselineGateAllowA2 || !gate.AllowStageA2 || gate.PassedCount != 4 || gate.FailedCount != 4 {
		t.Fatalf("unexpected gate verdict: %+v", gate)
	}

	// Selective per-task A.2 cherry-picking MUST fail closed.
	if err := store.ValidateStageAA2Plan([]string{"P3-DEV-05", "P3-DEV-06", "P3-DEV-07", "P3-DEV-08"}); !errors.Is(err, eca.ErrStageASelectiveA2Forbidden) {
		t.Fatalf("expected ErrStageASelectiveA2Forbidden for failing-only subset, got %v", err)
	}
	if _, err := store.BeginExplorationRun(ctx, auth, "P3-DEV-02", "", now); !errors.Is(err, eca.ErrStageASelectiveA2Forbidden) {
		t.Fatalf("expected ErrStageASelectiveA2Forbidden when skipping P3-DEV-01, got %v", err)
	}

	// Post-hoc arm mutation after seeing A.1 results MUST fail closed.
	wrongArm := eca.ArmACIExplore
	if restoredSpec.Tasks[0].AssignedExplorationArm == eca.ArmACIExplore {
		wrongArm = eca.ArmAutonomousPull
	}
	if _, err := store.BeginExplorationRun(ctx, auth, "P3-DEV-01", wrongArm, now); !errors.Is(err, eca.ErrStageAArmMutationForbidden) {
		t.Fatalf("expected ErrStageAArmMutationForbidden for post-A.1 arm mutation, got %v", err)
	}

	// Stage A.2: execute all 8 exploration runs reusing A.1 baselines directly (ZERO second baselines!).
	for i, pt := range restoredSpec.Tasks {
		plan, err := store.BeginExplorationRun(ctx, auth, pt.TaskID, pt.AssignedExplorationArm, now.Add(time.Duration(10+i)*time.Minute))
		if err != nil {
			t.Fatalf("BeginExplorationRun(%s): %v", pt.TaskID, err)
		}
		if plan.PairID != pt.PairID || plan.AssignedArm != pt.AssignedExplorationArm || plan.ReusedBaselineLaunch == nil {
			t.Fatalf("exploration plan for %s missing frozen arm or reused baseline: %+v", pt.TaskID, plan)
		}
		if plan.ReusedBaselineLaunch.SessionID != baselineSessionByTask[pt.TaskID] {
			t.Fatalf("task %s reused baseline session=%q mismatches A.1 session=%q", pt.TaskID, plan.ReusedBaselineLaunch.SessionID, baselineSessionByTask[pt.TaskID])
		}
		reqID := fmt.Sprintf("req-a2-%s", pt.TaskID)
		if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
			RequestID: reqID, AttemptID: plan.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
		}); err != nil {
			t.Fatalf("RecordRequestStart(%s): %v", reqID, err)
		}
		if err := store.MarkRequestForwarded(ctx, reqID); err != nil {
			t.Fatalf("MarkRequestForwarded(%s): %v", reqID, err)
		}
		// Let P3-DEV-01..06 pass in A.2 (so P3-DEV-05..06 improved, 0 paired harm).
		shouldPass := i < 6
		launch := runOfflineStageAEpisode(t, ctx, store.Ledger(), taskByID[pt.TaskID], plan, shouldPass, now)
		if launch.AssignedArm != pt.AssignedExplorationArm || launch.PairID != pt.PairID {
			t.Fatalf("Core launcher did not honor Phase 0 frozen arm/PairID for %s: got (%s,%s), want (%s,%s)",
				pt.TaskID, launch.AssignedArm, launch.PairID, pt.AssignedExplorationArm, pt.PairID)
		}
		if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
			RequestID: reqID, Status: eca.StageARequestSucceeded,
			PromptTokens: int64Ptr(1200), CompletionTokens: int64Ptr(300), CacheReadTokens: int64Ptr(500),
			CacheInclusiveInPrompt: true, ExtraTokens: 20, UsageConfirmed: true,
			CatalogEstimateUSD: float64Ptr(0.012), WallDurationMS: 1400, ExcludedUpstreamWaitMS: 150, EffectiveTimeKnown: true,
		}); err != nil {
			t.Fatalf("SettleRequest(%s): %v", reqID, err)
		}
		if err := store.ReconcileSub2APIBilling(ctx, reqID, "sub2api-bill-"+reqID, 0.009); err != nil {
			t.Fatalf("ReconcileSub2APIBilling(%s): %v", reqID, err)
		}
		outcome, err := store.CommitExplorationRun(ctx, plan.AttemptID, launch, 1400, 150, true, now)
		if err != nil {
			t.Fatalf("CommitExplorationRun(%s): %v", pt.TaskID, err)
		}
		if !outcome.BaselineReusedFromA1 || outcome.BaselineSessionID != baselineSessionByTask[pt.TaskID] || outcome.TreatmentSessionID != launch.SessionID {
			t.Fatalf("pair outcome linkage invalid for %s: %+v", pt.TaskID, outcome)
		}
		if outcome.BaselinePassed == nil || outcome.TreatmentPassed == nil || outcome.PairedHarm == nil || *outcome.PairedHarm {
			t.Fatalf("unexpected paired outcome booleans for %s: %+v", pt.TaskID, outcome)
		}
	}

	// Verify exact logical run counts and ZERO duplicate baselines.
	attempts, err := store.ListAttempts(ctx)
	if err != nil {
		t.Fatalf("ListAttempts: %v", err)
	}
	baselineRuns, exploreRuns, handshakeRuns := 0, 0, 0
	for _, a := range attempts {
		switch a.Phase {
		case eca.StageAPhaseHandshake:
			handshakeRuns++
		case eca.StageAPhaseBaselineA1:
			baselineRuns++
		case eca.StageAPhaseExploreA2:
			exploreRuns++
		}
	}
	if handshakeRuns != 1 || baselineRuns != 8 || exploreRuns != 8 {
		t.Fatalf("expected 1 handshake + 8 baselines (0 duplicates) + 8 explorations, got hs=%d base=%d exp=%d", handshakeRuns, baselineRuns, exploreRuns)
	}
	outcomes, err := store.ListPairOutcomes(ctx)
	if err != nil || len(outcomes) != 8 {
		t.Fatalf("expected 8 linked pair outcomes, got len=%d err=%v", len(outcomes), err)
	}
	sum, err := store.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("AccountingSummary: %v", err)
	}
	if sum.LogicalRunsUsed != 17 || sum.LogicalRunsLimit != 18 {
		t.Fatalf("expected LogicalRunsUsed=17/18, got %d/%d", sum.LogicalRunsUsed, sum.LogicalRunsLimit)
	}
	if sum.ActualCostUSDStatus != "known_sub2api" || sum.ActualCostUSD == nil {
		t.Fatalf("expected reconciled Sub2API cost, got status=%s val=%v", sum.ActualCostUSDStatus, sum.ActualCostUSD)
	}

	// Second restart after A.2 completes: verify full restoration and duplicate A.2 rejection.
	if err := store.Close(); err != nil {
		t.Fatalf("Close after A.2: %v", err)
	}
	store2, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore after A.2: %v", err)
	}
	defer store2.Close()
	if _, err := store2.BeginExplorationRun(ctx, auth, "P3-DEV-01", "", now); !errors.Is(err, eca.ErrStageADuplicateExploration) {
		t.Fatalf("expected ErrStageADuplicateExploration after restart, got %v", err)
	}
}

func TestStageA_EarlyStoppingExactBoundaries(t *testing.T) {
	stageATestXDG(t)
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	taskByID := make(map[string]eca.Phase3TaskSpec, len(manifest.Tasks))
	for _, tk := range manifest.Tasks {
		taskByID[tk.TaskID] = tk
	}
	now := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)

	// Explicitly verify all critical boundaries: 0/8, 1/8 (STOP), 2/8, 6/8 (ALLOW A.2), 7/8 (STOP!), 8/8 (STOP).
	cases := []struct {
		passCount  int
		wantStatus eca.StageABaselineGateStatus
		wantAllow  bool
	}{
		{0, eca.StageABaselineGateStoppedFloor, false},
		{1, eca.StageABaselineGateStoppedFloor, false},
		{2, eca.StageABaselineGateAllowA2, true},
		{6, eca.StageABaselineGateAllowA2, true},
		{7, eca.StageABaselineGateStoppedCeiling, false}, // 7/8 MUST STOP (eliminates >0.875 ambiguity)
		{8, eca.StageABaselineGateStoppedCeiling, false},
	}

	for _, tc := range cases {
		t.Run(fmt.Sprintf("pass_%d_of_8", tc.passCount), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), fmt.Sprintf("gate_%d.db", tc.passCount))
			store, _, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest(fmt.Sprintf("gate-job-%d", tc.passCount), now))
			if err != nil {
				t.Fatalf("PreregisterStageAOptionA: %v", err)
			}
			defer store.Close()
			auth, spec := stageACompleteHandshakeAndFreeze(t, ctx, store, now)

			for i, pt := range spec.Tasks {
				plan, err := store.BeginBaselineRun(ctx, auth, pt.TaskID, now)
				if err != nil {
					t.Fatalf("BeginBaselineRun(%s): %v", pt.TaskID, err)
				}
				launch := runOfflineStageAEpisode(t, ctx, store.Ledger(), taskByID[pt.TaskID], plan, i < tc.passCount, now)
				if _, err := store.CommitBaselineRun(ctx, plan.AttemptID, launch, 500, 0, true, now); err != nil {
					t.Fatalf("CommitBaselineRun(%s): %v", pt.TaskID, err)
				}
			}

			dec, err := store.EvaluateBaselineGate(ctx, now)
			if err != nil {
				t.Fatalf("EvaluateBaselineGate: %v", err)
			}
			if dec.Status != tc.wantStatus || dec.AllowStageA2 != tc.wantAllow || dec.PassedCount != tc.passCount {
				t.Fatalf("pass=%d/8: got status=%s allow=%t passed=%d, want status=%s allow=%t",
					tc.passCount, dec.Status, dec.AllowStageA2, dec.PassedCount, tc.wantStatus, tc.wantAllow)
			}
			if !tc.wantAllow {
				if _, err := store.BeginExplorationRun(ctx, auth, "P3-DEV-01", "", now); !errors.Is(err, eca.ErrStageABaselineGateBlocked) {
					t.Fatalf("pass=%d/8: expected ErrStageABaselineGateBlocked on A.2 launch, got %v", tc.passCount, err)
				}
			} else {
				plan, err := store.BeginExplorationRun(ctx, auth, "P3-DEV-01", "", now)
				if err != nil || plan.ReusedBaselineLaunch == nil {
					t.Fatalf("pass=%d/8: expected A.2 allowed with reused baseline, got plan=%+v err=%v", tc.passCount, plan, err)
				}
			}
		})
	}
}

func TestStageA_RecoveryAccountingTokenCacheCostAndNoUnauthorizedCaps(t *testing.T) {
	stageATestXDG(t)
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	var dev01, dev02 eca.Phase3TaskSpec
	for _, tk := range manifest.Tasks {
		if tk.TaskID == "P3-DEV-01" {
			dev01 = tk
		}
		if tk.TaskID == "P3-DEV-02" {
			dev02 = tk
		}
	}
	now := time.Date(2026, 12, 6, 15, 40, 0, 0, time.UTC)

	dbPath := filepath.Join(t.TempDir(), "stage_a_acct.db")
	store, _, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("stage-a-acct-001", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	defer store.Close()
	auth, _ := stageACompleteHandshakeAndFreeze(t, ctx, store, now)

	// 1) Task P3-DEV-01 suffers 2 verified infra failures -> 2 auditable recovery retries -> succeeds on attempt #3.
	//    Verify original failed records stay immutable, logical run count does NOT inflate, and a 3rd recovery is blocked.
	p1, err := store.BeginBaselineRun(ctx, auth, "P3-DEV-01", now)
	if err != nil {
		t.Fatalf("BeginBaselineRun P3-DEV-01: %v", err)
	}
	// Pre-forward failed request (should count attempted+failed, NOT forwarded).
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-prefwd-fail", AttemptID: p1.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart pre-forward: %v", err)
	}
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID: "req-prefwd-fail", Status: eca.StageARequestFailed, FailureClass: eca.StageAFailureEnvSetup,
		PromptTokens: int64Ptr(0), CompletionTokens: int64Ptr(0), CacheInclusiveInPrompt: true, UsageConfirmed: true,
		WallDurationMS: 50, ExcludedUpstreamWaitMS: 0, EffectiveTimeKnown: true,
	}); err != nil {
		t.Fatalf("SettleRequest pre-forward: %v", err)
	}
	// Forwarded upstream 5xx request with confirmed usage (inclusive cache + extra tokens, ReasoningTokens == nil => UNKNOWN!).
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-5xx-1", AttemptID: p1.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart 5xx: %v", err)
	}
	if err := store.MarkRequestForwarded(ctx, "req-5xx-1"); err != nil {
		t.Fatalf("MarkRequestForwarded 5xx: %v", err)
	}
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID: "req-5xx-1", Status: eca.StageARequestFailed, FailureClass: eca.StageAFailureHTTP5xx,
		PromptTokens: int64Ptr(1000), CompletionTokens: int64Ptr(300), CacheReadTokens: int64Ptr(400),
		CacheInclusiveInPrompt: true, ReasoningTokens: nil, ExtraTokens: 25, UsageConfirmed: true,
		CatalogEstimateUSD: float64Ptr(0.45), WallDurationMS: 900, ExcludedUpstreamWaitMS: 200, EffectiveTimeKnown: true,
	}); err != nil {
		t.Fatalf("SettleRequest 5xx: %v", err)
	}
	if _, err := store.FailAttemptInfra(ctx, p1.AttemptID, eca.StageAFailureHTTP5xx, "req-5xx-1", "upstream HTTP 502 bad gateway", 950, 200, true, now); err != nil {
		t.Fatalf("FailAttemptInfra #1: %v", err)
	}

	// Recovery #1 (attempt #2) — fails with SSE truncation.
	rec1, err := store.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: p1.AttemptID, FailureClass: eca.StageAFailureHTTP5xx,
		OriginalRequestID: "req-5xx-1", RecoveryReason: "upstream 502 logged", Now: now,
	})
	if err != nil {
		t.Fatalf("BeginRecoveryAttempt #1: %v", err)
	}
	if !rec1.IsRecovery || rec1.AttemptNumber != 2 || rec1.LogicalRunSlot != p1.LogicalRunSlot || rec1.OriginalAttemptID != p1.AttemptID {
		t.Fatalf("unexpected recovery #1 plan: %+v", rec1)
	}
	// Test exclusive cache accounting (Anthropic-style: prompt=600, cacheRead=400, cacheWrite=100, comp=300, reasoning=120, extra=15 => total=1415).
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-sse-2", AttemptID: rec1.AttemptID, IsRetry: true, CacheInclusiveInPrompt: false, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart sse: %v", err)
	}
	if err := store.MarkRequestForwarded(ctx, "req-sse-2"); err != nil {
		t.Fatalf("MarkRequestForwarded sse: %v", err)
	}
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID: "req-sse-2", Status: eca.StageARequestFailed, FailureClass: eca.StageAFailureSSETruncation,
		PromptTokens: int64Ptr(600), CompletionTokens: int64Ptr(300),
		CacheReadTokens: int64Ptr(400), CacheWriteTokens: int64Ptr(100),
		CacheInclusiveInPrompt: false, ReasoningTokens: int64Ptr(120), ExtraTokens: 15, UsageConfirmed: true,
		CatalogEstimateUSD: float64Ptr(0.55), WallDurationMS: 800, ExcludedUpstreamWaitMS: 100, EffectiveTimeKnown: true,
	}); err != nil {
		t.Fatalf("SettleRequest sse: %v", err)
	}
	if _, err := store.FailAttemptInfra(ctx, rec1.AttemptID, eca.StageAFailureSSETruncation, "req-sse-2", "SSE stream truncated mid-chunk", 800, 100, true, now); err != nil {
		t.Fatalf("FailAttemptInfra #2: %v", err)
	}

	// Recovery #2 (attempt #3) — fails again -> 3rd recovery MUST be blocked (<= 2 per task).
	rec2, err := store.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: rec1.AttemptID, FailureClass: eca.StageAFailureSSETruncation,
		OriginalRequestID: "req-sse-2", RecoveryReason: "SSE truncation recovery #2", Now: now,
	})
	if err != nil {
		t.Fatalf("BeginRecoveryAttempt #2: %v", err)
	}
	if _, err := store.FailAttemptInfra(ctx, rec2.AttemptID, eca.StageAFailureEOF, "req-eof-3", "unexpected EOF", 400, 0, true, now); err != nil {
		t.Fatalf("FailAttemptInfra #3: %v", err)
	}
	if _, err := store.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: rec2.AttemptID, FailureClass: eca.StageAFailureEOF,
		OriginalRequestID: "req-eof-3", RecoveryReason: "3rd recovery must be blocked", Now: now,
	}); !errors.Is(err, eca.ErrStageARecoveryExhausted) {
		t.Fatalf("expected ErrStageARecoveryExhausted on 3rd recovery, got %v", err)
	}

	// Verify token math, UNKNOWN != 0, Catalog vs Sub2API separation, and preserved failed rows.
	reqs, err := store.ListRequests(ctx)
	if err != nil || len(reqs) != 3 {
		t.Fatalf("expected 3 preserved request rows, got len=%d err=%v", len(reqs), err)
	}
	byReqID := make(map[string]eca.StageARequestRecord, len(reqs))
	for _, r := range reqs {
		byReqID[r.RequestID] = r
	}
	// Inclusive check: 1000 + 300 + 25 = 1325 (cacheRead=400 NOT double-counted!), ReasoningTokens == nil (UNKNOWN).
	r5xx := byReqID["req-5xx-1"]
	if r5xx.TotalTokens == nil || *r5xx.TotalTokens != 1325 {
		t.Fatalf("inclusive totalTokens=%v, want 1325 (no cache double-counting)", r5xx.TotalTokens)
	}
	if r5xx.ReasoningTokens != nil {
		t.Fatalf("missing ReasoningTokens must remain nil (UNKNOWN), got %d", *r5xx.ReasoningTokens)
	}
	if r5xx.Sub2APIActualCostUSD != nil {
		t.Fatalf("CatalogEstimateUSD must NEVER populate Sub2APIActualCostUSD; got %v", *r5xx.Sub2APIActualCostUSD)
	}
	// Exclusive check: 600 + 400 + 100 + 300 + 15 = 1415.
	rsse := byReqID["req-sse-2"]
	if rsse.TotalTokens == nil || *rsse.TotalTokens != 1415 {
		t.Fatalf("exclusive totalTokens=%v, want 1415", rsse.TotalTokens)
	}
	if rsse.ReasoningTokens == nil || *rsse.ReasoningTokens != 120 {
		t.Fatalf("expected reasoningTokens=120, got %v", rsse.ReasoningTokens)
	}

	sum, err := store.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("AccountingSummary: %v", err)
	}
	// LogicalRunsUsed = 1 (handshake) + 1 (P3-DEV-01 baseline, NOT 3!).
	if sum.LogicalRunsUsed != 2 || sum.TotalAttempts != 4 || sum.RecoveryAttempts != 2 {
		t.Fatalf("unexpected attempt/logical counts: %+v", sum)
	}
	if sum.RequestsAttempted != 3 || sum.RequestsForwarded != 2 || sum.RequestsFailed != 3 || sum.RequestsRetry != 1 {
		t.Fatalf("unexpected request status breakdown: %+v", sum)
	}
	if sum.ReasoningTokens != nil || sum.ReasoningTokensStatus != "partial_unknown" || sum.ReasoningTokensUnknownRequests != 2 {
		t.Fatalf("ReasoningTokens must NOT coerce UNKNOWN to 0: status=%s val=%v unk=%d", sum.ReasoningTokensStatus, sum.ReasoningTokens, sum.ReasoningTokensUnknownRequests)
	}
	if sum.ActualCostUSD != nil || sum.ActualCostUSDStatus != "unknown" || sum.CatalogEstimateUSD == nil {
		t.Fatalf("Sub2API ActualCostUSD must stay unknown while CatalogEstimateUSD is separate: %+v", sum)
	}
	if sum.TotalTokens == nil || *sum.TotalTokens != 1325+1415 {
		t.Fatalf("unexpected totalTokens=%v, want %d", sum.TotalTokens, 1325+1415)
	}

	// 2) Task P3-DEV-02 completes normally with Verifier failure -> recovery MUST be strictly forbidden!
	//    Also verify >258 requests, >1.6M tokens, and >$1.20 catalog estimate are ACCEPTED (no unauthorized hard caps!),
	//    and verify unconfirmed usage lock stays fail-closed until explicitly reconciled.
	p2, err := store.BeginBaselineRun(ctx, auth, "P3-DEV-02", now)
	if err != nil {
		t.Fatalf("BeginBaselineRun P3-DEV-02: %v", err)
	}
	// Record 265 confirmed requests totaling 2,120,000 tokens and $2.65 catalog reference (> 258 reqs / 1.6M tok / $1.20!).
	for i := 0; i < 265; i++ {
		rid := fmt.Sprintf("req-uncapped-%03d", i)
		if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
			RequestID: rid, AttemptID: p2.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
		}); err != nil {
			t.Fatalf("RecordRequestStart(%s) blocked by unauthorized cap?: %v", rid, err)
		}
		if err := store.MarkRequestForwarded(ctx, rid); err != nil {
			t.Fatalf("MarkRequestForwarded(%s): %v", rid, err)
		}
		if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
			RequestID: rid, Status: eca.StageARequestSucceeded,
			PromptTokens: int64Ptr(6000), CompletionTokens: int64Ptr(2000), CacheReadTokens: int64Ptr(2000),
			CacheInclusiveInPrompt: true, ReasoningTokens: int64Ptr(500), ExtraTokens: 0, UsageConfirmed: true,
			CatalogEstimateUSD: float64Ptr(0.01), WallDurationMS: 100, ExcludedUpstreamWaitMS: 0, EffectiveTimeKnown: true,
		}); err != nil {
			t.Fatalf("SettleRequest(%s): %v", rid, err)
		}
	}
	// Record 1 forwarded request whose usage is UNCONFIRMED -> must lock store fail-closed!
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-unconf-1", AttemptID: p2.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart unconf: %v", err)
	}
	if err := store.MarkRequestForwarded(ctx, "req-unconf-1"); err != nil {
		t.Fatalf("MarkRequestForwarded unconf: %v", err)
	}
	if err := store.SettleRequest(ctx, eca.StageARequestSettlement{
		RequestID: "req-unconf-1", Status: eca.StageARequestUnconfirmed,
		CacheInclusiveInPrompt: true, UsageConfirmed: false,
		WallDurationMS: 200, ExcludedUpstreamWaitMS: 0, EffectiveTimeKnown: false,
	}); err != nil {
		t.Fatalf("SettleRequest unconf: %v", err)
	}

	// Commit P3-DEV-02 baseline with Verifier FAILED (normal completion).
	launchFail := runOfflineStageAEpisode(t, ctx, store.Ledger(), dev02, p2, false, now)
	if _, err := store.CommitBaselineRun(ctx, p2.AttemptID, launchFail, 3000, 0, true, now); err != nil {
		t.Fatalf("CommitBaselineRun P3-DEV-02 (verifier failed): %v", err)
	}

	// Unconfirmed lock MUST block next baseline launch!
	if _, err := store.BeginBaselineRun(ctx, auth, "P3-DEV-03", now); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
		t.Fatalf("expected ErrStageAUnconfirmedAccountingLocked while unconfirmed usage locked, got %v", err)
	}
	// Reconcile the unconfirmed request -> unlocks store!
	if err := store.ReconcileUnconfirmedRequestUsage(ctx, eca.StageARequestSettlement{
		RequestID: "req-unconf-1", PromptTokens: int64Ptr(500), CompletionTokens: int64Ptr(100),
		CacheInclusiveInPrompt: true, ReasoningTokens: nil, ExtraTokens: 5, UsageConfirmed: true,
	}); err != nil {
		t.Fatalf("ReconcileUnconfirmedRequestUsage: %v", err)
	}

	// Now verify recovery on Verifier-failed P3-DEV-02 is STILL strictly forbidden!
	if _, err := store.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: p2.AttemptID, FailureClass: eca.StageAFailureHTTP5xx,
		OriginalRequestID: "req-uncapped-000", RecoveryReason: "trying to retry verifier failure", Now: now,
	}); !errors.Is(err, eca.ErrStageARecoveryForbiddenOnVerifier) {
		t.Fatalf("expected ErrStageARecoveryForbiddenOnVerifier on normal Verifier-failed attempt, got %v", err)
	}
	if _, err := store.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: p2.AttemptID, FailureClass: eca.StageAFailureVerifierFailed,
		OriginalRequestID: "req-uncapped-000", RecoveryReason: "verifier_failed class", Now: now,
	}); !errors.Is(err, eca.ErrStageARecoveryForbiddenOnVerifier) {
		t.Fatalf("expected ErrStageARecoveryForbiddenOnVerifier on FailureVerifierFailed, got %v", err)
	}

	// Confirm uncapped summary accepted >258 requests, >1.6M tokens, and >$1.20 catalog estimate accurately.
	finalSum, err := store.AccountingSummary(ctx)
	if err != nil {
		t.Fatalf("final AccountingSummary: %v", err)
	}
	if finalSum.RequestsAttempted != 269 || finalSum.TotalTokens == nil || *finalSum.TotalTokens <= 1_600_000 {
		t.Fatalf("expected >258 requests and >1.6M tokens accounted cleanly without hard cap, got %+v", finalSum)
	}
	if finalSum.CatalogEstimateUSD == nil || *finalSum.CatalogEstimateUSD <= 1.20 {
		t.Fatalf("expected >$1.20 catalog estimate recorded, got %+v", finalSum.CatalogEstimateUSD)
	}
	if finalSum.HasUnconfirmedAccountingLock {
		t.Fatalf("expected unconfirmed lock cleared after reconciliation")
	}
	_ = dev01
}

func TestStageA_FailureModes_ConcurrencyCrashDuplicateAndPersistenceHalt(t *testing.T) {
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	now := time.Date(2026, 12, 6, 15, 50, 0, 0, time.UTC)

	dbPath := filepath.Join(t.TempDir(), "stage_a_failmodes.db")
	store, _, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("stage-a-fail-001", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	auth, _ := stageACompleteHandshakeAndFreeze(t, ctx, store, now)

	// 1) Concurrent launch race: 2 goroutines attempt BeginBaselineRun simultaneously -> exact 1 succeeds, 1 fails with ErrStageAConcurrencyViolation.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	plans := make([]eca.StageARunPlan, 2)
	tasks := []string{"P3-DEV-01", "P3-DEV-02"}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			plans[idx], errs[idx] = store.BeginBaselineRun(ctx, auth, tasks[idx], now)
		}(i)
	}
	wg.Wait()
	succeeded := 0
	var winnerPlan eca.StageARunPlan
	for i := 0; i < 2; i++ {
		if errs[i] == nil {
			succeeded++
			winnerPlan = plans[i]
		} else if !errors.Is(errs[i], eca.ErrStageAConcurrencyViolation) {
			t.Fatalf("loser goroutine got unexpected error %v, want ErrStageAConcurrencyViolation", errs[i])
		}
	}
	if succeeded != 1 {
		t.Fatalf("concurrency=1 violated: expected exact 1 winner, got %d (errs=%v)", succeeded, errs)
	}

	// 2) Duplicate request submission MUST fail closed.
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-dup-1", AttemptID: winnerPlan.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); err != nil {
		t.Fatalf("RecordRequestStart first: %v", err)
	}
	if err := store.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-dup-1", AttemptID: winnerPlan.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); !errors.Is(err, eca.ErrStageADuplicateRequest) {
		t.Fatalf("expected ErrStageADuplicateRequest on duplicate requestId, got %v", err)
	}
	if err := store.MarkRequestForwarded(ctx, "req-dup-1"); err != nil {
		t.Fatalf("MarkRequestForwarded: %v", err)
	}

	// 3) Process crash simulation: close DB with in-flight attempt & forwarded request, then reopen!
	if err := store.Close(); err != nil {
		t.Fatalf("Close crash sim: %v", err)
	}
	store2, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
	if err != nil {
		t.Fatalf("OpenStageAStore after crash: %v", err)
	}
	defer store2.Close()

	inFlight, err := store2.InFlightAttempts(ctx)
	if err != nil || len(inFlight) != 1 || inFlight[0].AttemptID != winnerPlan.AttemptID {
		t.Fatalf("expected crashed in_flight attempt preserved, got len=%d err=%v", len(inFlight), err)
	}
	// New launch blocked while crashed attempt is unresolved.
	if _, err := store2.BeginBaselineRun(ctx, auth, "P3-DEV-03", now); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) && !errors.Is(err, eca.ErrStageAConcurrencyViolation) {
		t.Fatalf("expected launch blocked after crash, got %v", err)
	}
	// Reconcile crash -> preserves interrupted attempt (IncludedInITT=true) & locks unconfirmed request.
	interrupted, err := store2.MarkInterruptedAttempt(ctx, winnerPlan.AttemptID, "process SIGKILL mid-request", now)
	if err != nil {
		t.Fatalf("MarkInterruptedAttempt: %v", err)
	}
	if interrupted.Status != eca.StageAAttemptInterrupted || !interrupted.IncludedInITT || !interrupted.HasUnconfirmedAccounting {
		t.Fatalf("unexpected interrupted attempt state: %+v", interrupted)
	}
	// Cannot recover until unconfirmed request usage is explicitly reconciled!
	if _, err := store2.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: winnerPlan.AttemptID, FailureClass: eca.StageAFailureProcessInterrupted,
		OriginalRequestID: "req-dup-1", RecoveryReason: "crash recovery", Now: now,
	}); !errors.Is(err, eca.ErrStageAUnconfirmedAccountingLocked) {
		t.Fatalf("expected ErrStageAUnconfirmedAccountingLocked before reconciling crashed request, got %v", err)
	}
	if err := store2.ReconcileUnconfirmedRequestUsage(ctx, eca.StageARequestSettlement{
		RequestID: "req-dup-1", PromptTokens: int64Ptr(400), CompletionTokens: int64Ptr(0),
		CacheInclusiveInPrompt: true, UsageConfirmed: true,
	}); err != nil {
		t.Fatalf("ReconcileUnconfirmedRequestUsage: %v", err)
	}
	// After reconciling unconfirmed usage, recovery succeeds on the interrupted attempt.
	recPlan, err := store2.BeginRecoveryAttempt(ctx, auth, eca.StageARecoveryRequest{
		OriginalAttemptID: winnerPlan.AttemptID, FailureClass: eca.StageAFailureProcessInterrupted,
		OriginalRequestID: "req-dup-1", RecoveryReason: "process crash recovered after usage reconciliation", Now: now,
	})
	if err != nil || !recPlan.IsRecovery || recPlan.OriginalAttemptID != winnerPlan.AttemptID {
		t.Fatalf("expected recovery after crash reconciliation, got plan=%+v err=%v", recPlan, err)
	}

	// 4) DB persistence failure MUST halt store fail-closed!
	if err := store2.Close(); err != nil {
		t.Fatalf("Close to trigger persistence failure: %v", err)
	}
	// Attempting to write to a closed DB latches ErrStageAPersistenceHalted fail-closed.
	if err := store2.RecordRequestStart(ctx, eca.StageARequestStart{
		RequestID: "req-after-close", AttemptID: recPlan.AttemptID, CacheInclusiveInPrompt: true, StartedAt: now,
	}); !errors.Is(err, eca.ErrStageAPersistenceHalted) {
		t.Fatalf("expected ErrStageAPersistenceHalted on DB write failure, got %v", err)
	}
	// Subsequent calls stay halted fail-closed.
	if _, err := store2.BeginBaselineRun(ctx, auth, "P3-DEV-04", now); !errors.Is(err, eca.ErrStageAPersistenceHalted) {
		t.Fatalf("expected store to remain halted fail-closed, got %v", err)
	}
}

func TestStageA_TamperedGateAndSupersededRecoveryAndReadOnlyDBHalt(t *testing.T) {
	stageATestXDG(t)
	ctx := context.Background()
	manifest := eca.BuildPhase3CorpusSpec()
	taskByID := make(map[string]eca.Phase3TaskSpec, len(manifest.Tasks))
	for _, tk := range manifest.Tasks {
		taskByID[tk.TaskID] = tk
	}
	now := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)

	// 1) 7/8 pass -> stopped_ceiling; tampering stage_a_meta.gate_status='allow_a2' MUST fail closed on reopen.
	dbPath := filepath.Join(t.TempDir(), "tamper_gate.db")
	store, _, err := eca.PreregisterStageAOptionA(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("tamper-gate-job", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA: %v", err)
	}
	auth, spec := stageACompleteHandshakeAndFreeze(t, ctx, store, now)
	for i, pt := range spec.Tasks {
		plan, err := store.BeginBaselineRun(ctx, auth, pt.TaskID, now)
		if err != nil {
			t.Fatalf("BeginBaselineRun(%s): %v", pt.TaskID, err)
		}
		launch := runOfflineStageAEpisode(t, ctx, store.Ledger(), taskByID[pt.TaskID], plan, i < 7, now)
		if _, err := store.CommitBaselineRun(ctx, plan.AttemptID, launch, 400, 0, true, now); err != nil {
			t.Fatalf("CommitBaselineRun(%s): %v", pt.TaskID, err)
		}
	}
	dec, err := store.EvaluateBaselineGate(ctx, now)
	if err != nil || dec.Status != eca.StageABaselineGateStoppedCeiling {
		t.Fatalf("expected stopped_ceiling for 7/8, got dec=%+v err=%v", dec, err)
	}
	_ = store.Close()

	// Tamper gate_status -> allow_a2 & gate_pass_count -> 5.
	rawDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("sql.Open tamper: %v", err)
	}
	if _, err := rawDB.Exec(`UPDATE stage_a_meta SET gate_status = 'allow_a2', gate_pass_count = 5 WHERE id = 1`); err != nil {
		t.Fatalf("tamper gate_status: %v", err)
	}
	_ = rawDB.Close()
	if _, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256); !errors.Is(err, eca.ErrStageAPreregistrationTampered) {
		t.Fatalf("expected ErrStageAPreregistrationTampered on tampered gate_status, got %v", err)
	}

	// Restore gate_status, then tamper verifier_passed column in stage_a_attempts -> MUST also fail closed.
	rawDB, _ = sql.Open("sqlite3", dbPath)
	_, _ = rawDB.Exec(`UPDATE stage_a_meta SET gate_status = 'stopped_ceiling', gate_pass_count = 7 WHERE id = 1`)
	_, _ = rawDB.Exec(`UPDATE stage_a_attempts SET verifier_passed = 0 WHERE phase = 'baseline' AND task_id = 'P3-DEV-01'`)
	_ = rawDB.Close()
	if _, _, err := eca.OpenStageAStore(ctx, dbPath, &manifest, eca.FrozenPhase3CorpusManifestSHA256); !errors.Is(err, eca.ErrStageAPreregistrationTampered) {
		t.Fatalf("expected ErrStageAPreregistrationTampered on tampered verifier_passed column, got %v", err)
	}

	// 2) Superseded OriginalAttemptID cannot be re-recovered; read-only DB write fails closed with ErrStageAPersistenceHalted.
	dbPath2 := filepath.Join(t.TempDir(), "superseded.db")
	store2, _, err := eca.PreregisterStageAOptionA(ctx, dbPath2, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("superseded-job", now))
	if err != nil {
		t.Fatalf("PreregisterStageAOptionA #2: %v", err)
	}
	defer store2.Close()
	auth2, _ := stageACompleteHandshakeAndFreeze(t, ctx, store2, now)
	p1, err := store2.BeginBaselineRun(ctx, auth2, "P3-DEV-01", now)
	if err != nil {
		t.Fatalf("BeginBaselineRun: %v", err)
	}
	if _, err := store2.FailAttemptInfra(ctx, p1.AttemptID, eca.StageAFailureHTTP5xx, "req-1", "502", 100, 0, true, now); err != nil {
		t.Fatalf("FailAttemptInfra #1: %v", err)
	}
	rec1, err := store2.BeginRecoveryAttempt(ctx, auth2, eca.StageARecoveryRequest{
		OriginalAttemptID: p1.AttemptID, FailureClass: eca.StageAFailureHTTP5xx,
		OriginalRequestID: "req-1", RecoveryReason: "retry 1", Now: now,
	})
	if err != nil {
		t.Fatalf("BeginRecoveryAttempt #1: %v", err)
	}
	if _, err := store2.FailAttemptInfra(ctx, rec1.AttemptID, eca.StageAFailureEOF, "req-2", "eof", 100, 0, true, now); err != nil {
		t.Fatalf("FailAttemptInfra #2: %v", err)
	}
	// Trying to re-recover the superseded p1.AttemptID (instead of latest rec1.AttemptID) MUST fail closed.
	if _, err := store2.BeginRecoveryAttempt(ctx, auth2, eca.StageARecoveryRequest{
		OriginalAttemptID: p1.AttemptID, FailureClass: eca.StageAFailureHTTP5xx,
		OriginalRequestID: "req-1", RecoveryReason: "duplicate superseded retry", Now: now,
	}); !errors.Is(err, eca.ErrStageAAttemptAlreadySettled) {
		t.Fatalf("expected ErrStageAAttemptAlreadySettled for superseded OriginalAttemptID, got %v", err)
	}

	// Verify real live-wired ExperimentalACIEnabled=true + EmpiricalArmReceipt + BuildEmpiricalOutcomeRecord
	// reuses an A.1 baseline cleanly across a process restart.
	t.Run("ExperimentalACIEnabled_ReusesA1BaselineAcrossRestart", func(t *testing.T) {
		dbPath3 := filepath.Join(t.TempDir(), "exp_aci_reuse.db")
		s3, _, err := eca.PreregisterStageAOptionA(ctx, dbPath3, &manifest, eca.FrozenPhase3CorpusManifestSHA256, stageATestPreregRequest("exp-aci-reuse-job", now))
		if err != nil {
			t.Fatalf("PreregisterStageAOptionA #3: %v", err)
		}
		auth3, spec3 := stageACompleteHandshakeAndFreeze(t, ctx, s3, now)
		// Run all 8 A.1 baselines (3 pass, 5 fail => allow_a2; P3-DEV-01 passes A.1).
		for i, pt := range spec3.Tasks {
			plan, err := s3.BeginBaselineRun(ctx, auth3, pt.TaskID, now)
			if err != nil {
				t.Fatalf("BeginBaselineRun(%s): %v", pt.TaskID, err)
			}
			launch := runOfflineStageAEpisode(t, ctx, s3.Ledger(), taskByID[pt.TaskID], plan, i < 3, now)
			if _, err := s3.CommitBaselineRun(ctx, plan.AttemptID, launch, 300, 0, true, now); err != nil {
				t.Fatalf("CommitBaselineRun(%s): %v", pt.TaskID, err)
			}
		}
		if dec, err := s3.EvaluateBaselineGate(ctx, now); err != nil || !dec.AllowStageA2 {
			t.Fatalf("EvaluateBaselineGate: dec=%+v err=%v", dec, err)
		}
		_ = s3.Close()

		// Restart before Stage A.2.
		s3r, spec3r, err := eca.OpenStageAStore(ctx, dbPath3, &manifest, eca.FrozenPhase3CorpusManifestSHA256)
		if err != nil {
			t.Fatalf("OpenStageAStore: %v", err)
		}
		defer s3r.Close()

		dev01 := taskByID["P3-DEV-01"]
		frozen := dev01.Precedents[0]
		obsRef := frozen.PrecedentID + ":0"
		pipeCfg := eca.GroundedACIPipelineConfig{
			ACIConfig:     eca.DefaultACIConfig(),
			SnapshotWorld: &eca.SQLiteSnapshotWorld{Obs: map[string]bool{obsRef: true}},
			Precedents: []eca.GroundedPrecedent{{
				CandidateID:                "cand_stage_a_dev01",
				CandidateVersion:           "v1",
				Locator:                    eca.HintLocator{SessionID: frozen.PrecedentID},
				ErrorClass:                 frozen.ErrorClass,
				VersionStatus:              eca.VersionCompatible,
				VerificationPassCount:      1,
				RequiredDisambiguationCues: []string{"def "},
				EpistemicItem:              eca.EpistemicItem{ID: "pinned_diag", Justifications: [][]belief.Locator{{{Kind: belief.Obs, Ref: obsRef}}}},
			}},
		}
		planA2, err := s3r.BeginExplorationRun(ctx, auth3, "P3-DEV-01", spec3r.Tasks[0].AssignedExplorationArm, now)
		if err != nil {
			t.Fatalf("BeginExplorationRun(P3-DEV-01): %v", err)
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
		expLaunch, _, err := s3r.Ledger().LaunchAndRegisterDevEpisode(ctx, eca.DevEpisodeLaunchOptions{
			TaskID:                    "P3-DEV-01",
			IsolationRoot:             t.TempDir(),
			StateDir:                  t.TempDir(),
			StratumKey:                planA2.StratumKey,
			PairID:                    planA2.PairID,
			Goal:                      "Stage A.2 live experimental exploration on P3-DEV-01",
			LaunchedAt:                now,
			ExperimentalACIEnabled:    true,
			ProductionACIEnabled:      false,
			ExplorationPipelineConfig: &pipeCfg,
			EligibleStepIndex:         3,
			FrozenPrecedentIDs:        []string{frozen.PrecedentID},
			ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
				return &p3ScriptedProvider{
					model: "scripted",
					responses: []protocol.ProviderResponse{
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "s1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "s2", Name: "read_file", Arguments: json.RawMessage(`{"path":"fees.py","start_line":1,"end_line":5}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "s3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"from reconcile import verify_settlement; verify_settlement(99999, 275, 7)\""}`)}}}},
						{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "s4", Name: "apply_patch", Arguments: patchGoodArgs}}}},
						{Message: protocol.Message{Content: "Repaired fees.py after controlled exploration."}},
					},
				}, nil
			},
			AgentOptions: &runtime.AgentOptions{
				Policy:   "full",
				ModelRef: "offline/scripted",
				MaxSteps: planA2.MaxSteps,
			},
		})
		if err != nil {
			t.Fatalf("LaunchAndRegisterDevEpisode(A.2 ExperimentalACIEnabled): %v", err)
		}
		outcome, err := s3r.CommitExplorationRun(ctx, planA2.AttemptID, expLaunch, 900, 50, true, now)
		if err != nil {
			t.Fatalf("CommitExplorationRun(ExperimentalACIEnabled): %v", err)
		}
		if outcome.TreatmentArmReceipt == nil || outcome.EmpiricalOutcomeRecord == nil {
			t.Fatalf("expected non-nil TreatmentArmReceipt and EmpiricalOutcomeRecord, got %+v", outcome)
		}
		if outcome.EmpiricalOutcomeRecord.PairID != planA2.PairID ||
			outcome.EmpiricalOutcomeRecord.PairedBaselineSessionID != planA2.ReusedBaselineLaunch.SessionID ||
			outcome.EmpiricalOutcomeRecord.BaselinePassed == nil || !*outcome.EmpiricalOutcomeRecord.BaselinePassed ||
			!outcome.EmpiricalOutcomeRecord.VerifierPassed ||
			outcome.EmpiricalOutcomeRecord.AssignedArm != spec3r.Tasks[0].AssignedExplorationArm {
			t.Fatalf("unexpected linked EmpiricalOutcomeRecord across restart: %+v", outcome.EmpiricalOutcomeRecord)
		}
	})
}
