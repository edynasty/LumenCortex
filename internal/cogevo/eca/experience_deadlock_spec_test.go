package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

type stubCognitiveAccess struct{}

func (stubCognitiveAccess) CognitiveCall(context.Context, string, map[string]any) (protocol.ToolResult, error) {
	return protocol.ToolResult{}, nil
}

func sha256Prefixed(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// TestPhase6CoreDefect_COGExperienceStepDeadlockSpec reproduces the standalone Core production
// contract mismatch COG-EXPERIENCE-STEP-DEADLOCK (Owner §10, OPUS-ECA-21, P5-L4-14) against REAL
// Core packages (knowledge, toolset, SQLite session.Store) WITHOUT modifying shared Core files.
//
// Proves all four verified production findings documented in docs/cognitive-evolution/19-core-defect-cog-experience-step-deadlock.md:
//  1. Model-facing apply_experience JSON schema hardcodes actions.maxItems = 8 (internal/toolset/cognitive.go:21),
//     while knowledge.MaxExperienceSteps = 16 (internal/knowledge/experience.go:25).
//  2. Real SQLite Store.ExperienceOrigin extracts a 9-step completed trace with Truncated=false and
//     Incomplete=false, yet Store.BeginExperienceApplication rejects 9 actions ("invalid experience application",
//     len(a.Actions) > 8 at internal/session/cognitive_completion.go:47) AND knowledge.Application.Reproduced
//     rejects 8 actions against a 9-step origin (len mismatch at internal/knowledge/application.go:62).
//  3. Real SQLite Store.ExperienceOrigin sets Truncated=true when >8 eval_results exist even for a 1-step
//     trace (knowledge.MaxExperienceChecks = 8 at internal/session/experience.go:101).
//  4. knowledge.ExperienceTrace.Failed() returns true for a fail->probe->repair->pass trace, matching
//     runtime/experience.go:210 ("failed_origin_action_is_not_success") which rejects any "passed"
//     experience whose origin trace contains a failed step.
func TestPhase6CoreDefect_COGExperienceStepDeadlockSpec(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	// 1. Verify knowledge.MaxExperienceSteps == 16 vs toolset apply_experience schema maxItems == 8.
	if knowledge.MaxExperienceSteps != 16 || knowledge.MaxExperienceChecks != 8 {
		t.Fatalf("unexpected Core constants: MaxExperienceSteps=%d MaxExperienceChecks=%d",
			knowledge.MaxExperienceSteps, knowledge.MaxExperienceChecks)
	}
	set, err := toolset.New(toolset.Options{
		Workspace: t.TempDir(),
		Policy:    toolset.PolicyReadOnly,
		Cognitive: stubCognitiveAccess{},
	})
	if err != nil {
		t.Fatalf("toolset.New: %v", err)
	}
	foundApply := false
	for _, spec := range set.Specs(nil) {
		if spec.Name != "apply_experience" {
			continue
		}
		foundApply = true
		props, _ := spec.Parameters["properties"].(map[string]any)
		actionsSchema, _ := props["actions"].(map[string]any)
		maxItems, ok := actionsSchema["maxItems"].(int)
		if !ok || maxItems != 8 {
			t.Fatalf("expected apply_experience schema maxItems==8 at internal/toolset/cognitive.go:21, got %T %v", actionsSchema["maxItems"], actionsSchema["maxItems"])
		}
	}
	if !foundApply {
		t.Fatalf("apply_experience tool spec not registered")
	}

	// 2. Real SQLite session.Store: 9-step completed trace extracts cleanly (Truncated=false, Incomplete=false),
	// yet BeginExperienceApplication hard-rejects 9 actions and Application.Reproduced rejects 8 actions!
	dbPath := filepath.Join(t.TempDir(), "deadlock-spec.db")
	store, err := session.Open(dbPath)
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()
	if err := store.EnsureMaintenanceState(ctx, "proj", "phase6-deadlock-spec-policy", now); err != nil {
		t.Fatalf("EnsureMaintenanceState: %v", err)
	}

	populateOrigin := func(srcID, runID string, steps, evalChecks int) knowledge.ExperienceOrigin {
		t.Helper()
		if err := store.Create(ctx, session.Session{
			ID: srcID, Goal: srcID, Status: "created", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Create %s: %v", srcID, err)
		}
		adm, err := store.AdmitRun(ctx, srcID, runID, session.CognitionEnabled, nil)
		if err != nil {
			t.Fatalf("AdmitRun %s: %v", srcID, err)
		}
		if _, _, err := store.BeginRun(ctx, srcID, session.RunStart{RunID: runID, Admission: &adm}); err != nil {
			t.Fatalf("BeginRun %s: %v", srcID, err)
		}
		userSeq, err := store.AppendMessage(ctx, srcID, "user", protocol.Message{Role: "user", Content: "run steps"})
		if err != nil {
			t.Fatalf("AppendMessage user: %v", err)
		}
		toolCalls := make([]protocol.ToolCall, steps)
		for i := 0; i < steps; i++ {
			toolCalls[i] = protocol.ToolCall{
				ID:        fmt.Sprintf("tc-%d", i+1),
				Name:      "bash",
				Arguments: json.RawMessage(fmt.Sprintf(`{"command":"step %d"}`, i+1)),
			}
		}
		reqID := "req-" + srcID
		if _, err := store.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: reqID,
			SessionID: srcID,
			RunID:     runID,
			Step:      1,
			Attempt:   1,
			Purpose:   session.PurposeMain,
			FirstSeq:  &userSeq,
			LastSeq:   &userSeq,
		}); err != nil {
			t.Fatalf("AdmitRequest: %v", err)
		}
		if _, err := store.AppendAnsweredForRun(ctx, session.RunOwner{SessionID: srcID, RunID: runID, Epoch: 1}, reqID, protocol.Message{
			Role:      "assistant",
			ToolCalls: toolCalls,
		}); err != nil {
			t.Fatalf("AppendAnsweredForRun: %v", err)
		}
		for i := 0; i < steps; i++ {
			execID := fmt.Sprintf("exec-%s-%d", srcID, i+1)
			if err := store.AdmitExecution(ctx, session.ExecutionAdmission{
				SessionID:   srcID,
				RunID:       runID,
				RequestID:   reqID,
				ExecutionID: execID,
				ToolName:    "bash",
				ArgsDigest:  sha256Prefixed(string(toolCalls[i].Arguments)),
			}); err != nil {
				t.Fatalf("AdmitExecution %d: %v", i+1, err)
			}
			if _, err := store.SettleExecution(ctx, srcID, session.ExecutionResult{
				ExecutionID: execID,
				Outcome:     session.OutcomeComplete,
				Coverage:    session.CoverageComplete,
			}, nil); err != nil {
				t.Fatalf("SettleExecution %d: %v", i+1, err)
			}
		}
		for c := 0; c < evalChecks; c++ {
			if _, err := store.AppendEvalResult(ctx, srcID, session.EvalRow{
				CheckID:         fmt.Sprintf("chk-%d", c+1),
				Kind:            "test",
				Status:          "passed",
				Provenance:      "runtime",
				Fingerprint:     "fp-1",
				SpecDigest:      sha256Prefixed("spec"),
				ApprovalEpoch:   1,
				EpisodeID:       "ep-1",
				EpisodeStatus:   "closed",
				PreFingerprint:  "fp-1",
				PostFingerprint: "fp-1",
				At:              now,
			}); err != nil {
				t.Fatalf("AppendEvalResult %d: %v", c+1, err)
			}
		}
		completed := "completed"
		if err := store.Update(ctx, srcID, session.Patch{Status: &completed}); err != nil {
			t.Fatalf("Update status completed: %v", err)
		}
		origin, err := store.ExperienceOrigin(ctx, srcID)
		if err != nil {
			t.Fatalf("ExperienceOrigin %s: %v", srcID, err)
		}
		return origin
	}

	origin9 := populateOrigin("src-9step-origin", "run-9step", 9, 1)
	if len(origin9.Trace.Steps) != 9 || origin9.Trace.Truncated || origin9.Trace.Incomplete {
		t.Fatalf("expected clean 9-step non-truncated origin trace, got len=%d truncated=%v incomplete=%v",
			len(origin9.Trace.Steps), origin9.Trace.Truncated, origin9.Trace.Incomplete)
	}

	// Attempting to admit 9 actions fails immediately at BeginExperienceApplication (len(a.Actions) > 8)!
	nineActions := make([]knowledge.AppliedAction, 9)
	for i := range nineActions {
		nineActions[i] = knowledge.AppliedAction{
			Tool:        origin9.Trace.Steps[i].Tool,
			ArgsDigest:  origin9.Trace.Steps[i].ArgsDigest,
			ExecutionID: fmt.Sprintf("app-exec-%d", i+1),
			Outcome:     "completed",
		}
	}
	app9 := knowledge.Application{
		ID:           "app-9",
		ExperienceID: "exp-9",
		AdoptionID:   "adopt-9",
		SessionID:    "consumer-1",
		RunID:        "run-c1",
		State:        "pending",
		At:           now,
		Actions:      nineActions,
	}
	err9 := store.BeginExperienceApplication(ctx, app9, 1, "proj", knowledge.Reader{SessionID: "consumer-1"})
	if err9 == nil || !strings.Contains(err9.Error(), "invalid experience application") {
		t.Fatalf("expected BeginExperienceApplication to reject 9 actions with 'invalid experience application', got %v", err9)
	}

	// Submitting only 8 actions (to satisfy <= 8) fails Application.Reproduced against the 9-step origin!
	app8 := app9
	app8.State = "completed"
	app8.Actions = nineActions[:8]
	if app8.Reproduced(origin9.Trace.Steps) {
		t.Fatalf("expected 8-action application NOT to reproduce 9-step origin trace")
	}

	// 3. Prove >8 eval_results sets origin.Trace.Truncated=true even for a 1-step execution trace
	// (P5-L4-14: internal/session/experience.go:101, knowledge.MaxExperienceChecks == 8).
	origin9Checks := populateOrigin("src-9checks-origin", "run-9checks", 1, 9)
	if len(origin9Checks.Trace.Steps) != 1 || len(origin9Checks.Trace.Checks) != 8 || !origin9Checks.Trace.Truncated {
		t.Fatalf("P5-L4-14: expected 9 eval checks on 1-step trace to cap at 8 and set Truncated=true, got steps=%d checks=%d truncated=%v",
			len(origin9Checks.Trace.Steps), len(origin9Checks.Trace.Checks), origin9Checks.Trace.Truncated)
	}

	// 4. Prove knowledge.ExperienceTrace.Failed() == true for any fail->probe->repair->pass episode
	// (causing runtime/experience.go:210 to reject with "failed_origin_action_is_not_success").
	failRepairTrace := knowledge.ExperienceTrace{
		Steps: []knowledge.ExperienceStep{
			{ExecutionID: "e1", Tool: "bash", Outcome: "failed", LineageComplete: true},
			{ExecutionID: "e2", Tool: "read_file", Outcome: "completed", LineageComplete: true},
			{ExecutionID: "e3", Tool: "edit_file", Outcome: "completed", LineageComplete: true},
			{ExecutionID: "e4", Tool: "bash", Outcome: "completed", LineageComplete: true},
		},
	}
	if !failRepairTrace.Failed() {
		t.Fatalf("expected fail->probe->repair->pass ExperienceTrace.Failed() == true")
	}
}
