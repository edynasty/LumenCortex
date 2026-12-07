package eca_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/eca"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func pilotPassingCandidate(id, cue string) *eca.ACICandidate {
	return &eca.ACICandidate{
		CandidateID:                id,
		CandidateVersion:           "v1",
		SourceSessionIDs:           []string{"hist_sess_1"},
		Locator:                    eca.HintLocator{SessionID: "hist_sess_1"},
		ErrorClass:                 "AssertionError",
		L2Verdict:                  eca.EpistemicVerdict{Logical: eca.LogicApplicable, Privacy: eca.PrivacyClear, Usable: true, SnapshotConsistent: true, EffectiveSources: []string{"hist_sess_1"}},
		VersionStatus:              eca.VersionCompatible,
		VerificationPassCount:      2,
		RequiredDisambiguationCues: []string{cue},
		MetadataTags:               []string{"scope=same_repo"},
		NEVIInput: eca.ACINEVIInput{
			UtilityUnit:        "equiv_token_budget_units",
			BaseCompletionProb: eca.ACIInterval{Low: 0.2, High: 0.3, Known: true},
			IncrementalValue:   eca.ACIInterval{Low: 4.0, High: 6.0, Known: true},
			RetrievalCost:      eca.ACIInterval{Low: 0.1, High: 0.2, Known: true},
			DereferenceCost:    eca.ACIInterval{Low: 0.1, High: 0.2, Known: true},
			AddedContextCost:   eca.ACIInterval{Low: 0.1, High: 0.2, Known: true},
			DisambiguationCost:     eca.ACIInterval{Low: 0.0, High: 0.1, Known: true},
			FalseMatchRisk:         eca.ACIInterval{Low: 0.0, High: 0.1, Known: true},
			RepeatInterventionRisk: eca.ACIInterval{Low: 0.0, High: 0.1, Known: true},
		},
	}
}

// TestPilotFix1_RelevantEvidenceDedupAndPostInterventionSuppression verifies Opus/Astra/Carbon
// blocker 1: advancing transcript sequence numbers with unchanged diagnostic evidence MUST
// deduplicate repeated suggestions (5 identical failed checks -> 1 suggestion) AND retain
// post-intervention suppression until relevant diagnostic evidence actually changes.
func TestPilotFix1_RelevantEvidenceDedupAndPostInterventionSuppression(t *testing.T) {
	ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	cand := pilotPassingCandidate("cand_dedup", "pystac/link.py")

	suggestions := 0
	for step := 1; step <= 5; step++ {
		dec := ctrl.EvaluateShadow(eca.ACIStepInput{
			StepIndex:              step,
			ModelRequestDelta:      1,
			ToolCallDelta:          1,
			FailureObserved:        true,
			FailureKind:            eca.ACIFailureDomain,
			ProblemKey:             "prob:link_title",
			ErrorClass:             "AssertionError",
			EvidenceRevision:       int64(step),
			EvidenceDigest:         "prefix_digest_changes_every_step_" + string(rune('0'+step)),
			RelevantEvidenceDigest: "rel:prob:link_title|err:AssertionError",
			ObservedPublicCues:     []string{"pystac/link.py"},
			Candidate:              cand,
		})
		if dec.Decision == eca.ACISuggestPrecedent {
			suggestions++
		}
		if step >= 3 && dec.Decision != eca.ACIKeepSilent {
			t.Fatalf("step %d: expected dedup silence under unchanged RelevantEvidenceDigest, got %s (%s)", step, dec.Decision, dec.ReasonCode)
		}
	}
	if suggestions != 1 {
		t.Fatalf("expected strictly 1 suggestion across 5 identical failed checks, got %d", suggestions)
	}

	// Post-intervention failure suppression must hold across advancing EvidenceDigest while
	// RelevantEvidenceDigest is unchanged, and clear only when relevant diagnostic evidence changes.
	ctrl2, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	altCand := pilotPassingCandidate("cand_alt", "pystac/link.py")
	for step := 1; step <= 2; step++ {
		_ = ctrl2.EvaluateShadow(eca.ACIStepInput{
			StepIndex:              step,
			FailureObserved:        true,
			FailureKind:            eca.ACIFailureDomain,
			ProblemKey:             "prob:link_title",
			EvidenceRevision:       int64(step),
			EvidenceDigest:         "seq_prefix_" + string(rune('0'+step)),
			RelevantEvidenceDigest: "rel:unchanged",
			ObservedPublicCues:     []string{"pystac/link.py"},
			Candidate:              cand,
		})
	}
	dec3 := ctrl2.EvaluateShadow(eca.ACIStepInput{
		StepIndex:              3,
		FailureObserved:        true,
		FailureKind:            eca.ACIFailureDomain,
		ProblemKey:             "prob:link_title",
		PostInterventionFailed: true,
		FailedCandidateID:      cand.CandidateID,
		EvidenceRevision:       3,
		EvidenceDigest:         "seq_prefix_3",
		RelevantEvidenceDigest: "rel:unchanged",
		ObservedPublicCues:     []string{"pystac/link.py"},
		Candidate:              altCand,
	})
	if dec3.Decision != eca.ACIKeepSilent || dec3.ReasonCode != eca.ReasonPostInterventionFailureSuppressed {
		t.Fatalf("step 3: expected post-intervention suppression, got %s (%s)", dec3.Decision, dec3.ReasonCode)
	}
	dec4 := ctrl2.EvaluateShadow(eca.ACIStepInput{
		StepIndex:              4,
		FailureObserved:        true,
		FailureKind:            eca.ACIFailureDomain,
		ProblemKey:             "prob:link_title",
		EvidenceRevision:       4,
		EvidenceDigest:         "seq_prefix_4",
		RelevantEvidenceDigest: "rel:unchanged",
		ObservedPublicCues:     []string{"pystac/link.py"},
		Candidate:              altCand,
	})
	if dec4.Decision != eca.ACIKeepSilent || dec4.ReasonCode != eca.ReasonPostInterventionFailureSuppressed {
		t.Fatalf("step 4: expected suppression to hold under advancing seq & unchanged RelevantEvidenceDigest, got %s (%s)", dec4.Decision, dec4.ReasonCode)
	}
}

// TestPilotFix2_FalseProgressAndAlternatingFailures verifies Opus/Astra/Carbon blocker 2:
// (a) empty grep/glob search is NOT false progress; (b) unverified edit is NOT false progress;
// (c) co-batched read_file + failing test derives ProblemKey from the failing test, not read_file;
// (d) alternating A -> B -> A unresolved domain failures trigger alternating_unresolved_failures.
func TestPilotFix2_FalseProgressAndAlternatingFailures(t *testing.T) {
	now := time.Now().UTC()
	rec := &eca.PublicSessionRecord{
		HasJournal: true,
		Session: &corpus.Session{
			ID:      "sess_pilot_fix2",
			Created: now,
			Seqs:    []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
			Msgs: []protocol.Message{
				{Role: "user", Content: "Fix failing test"},
				// Step 1: co-batched read_file (OK) + failing bash pytest
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"pystac/catalog.py"}`)},
					{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_link.py"}`)},
				}},
				{Role: "tool", ToolCallID: "c1", Content: "class Catalog:\n    pass"},
				{Role: "tool", ToolCallID: "c2", Content: "FAILED tests/test_link.py::test_auto_title - AssertionError: None != 'title'"},
				// Step 2: empty grep search -> MUST NOT count as progress
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "c3", Name: "grep", Arguments: json.RawMessage(`{"pattern":"nonexistent_sym"}`)},
				}},
				{Role: "tool", ToolCallID: "c3", Content: "No matches found"},
				// Step 3: unverified edit_file -> MUST NOT count as progress
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "c4", Name: "edit_file", Arguments: json.RawMessage(`{"path":"pystac/link.py"}`)},
				}},
				{Role: "tool", ToolCallID: "c4", Content: "edited pystac/link.py"},
				// Step 4: second co-batched read_file (different file!) + same failing pytest -> SAME ProblemKey!
				{Role: "assistant", ToolCalls: []protocol.ToolCall{
					{ID: "c5", Name: "read_file", Arguments: json.RawMessage(`{"path":"pystac/item.py"}`)},
					{ID: "c6", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_link.py"}`)},
				}},
				{Role: "tool", ToolCallID: "c5", Content: "class Item:\n    pass"},
				{Role: "tool", ToolCallID: "c6", Content: "FAILED tests/test_link.py::test_auto_title - AssertionError: None != 'title'"},
			},
			Calls: map[string]corpus.CallOutcome{
				"c1": {Known: true, OK: true},
				"c2": {Known: true, OK: false},
				"c3": {Known: true, OK: true},
				"c4": {Known: true, OK: true},
				"c5": {Known: true, OK: true},
				"c6": {Known: true, OK: false},
			},
		},
	}

	steps, err := eca.ConvertPublicSessionToACISteps(rec, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
	}
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(steps))
	}
	if steps[1].ProgressObserved {
		t.Fatalf("step 2 (empty grep) must NOT set ProgressObserved=true")
	}
	if steps[2].ProgressObserved {
		t.Fatalf("step 3 (unverified edit_file) must NOT set ProgressObserved=true")
	}
	if steps[0].ProblemKey == "" || steps[0].ProblemKey != steps[3].ProblemKey {
		t.Fatalf("co-batched read_file polluted ProblemKey: step1=%q step4=%q", steps[0].ProblemKey, steps[3].ProblemKey)
	}
	if !slices.Contains(steps[2].ObservedPublicCues, "pystac/link.py") {
		t.Fatalf("expected pystac/link.py in ObservedPublicCues, got %v", steps[2].ObservedPublicCues)
	}

	// Verify alternating A -> B -> A domain failures trigger alternating_unresolved_failures.
	ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	cand := pilotPassingCandidate("cand_alt_osc", "pystac/link.py")
	probs := []string{"prob:A", "prob:B", "prob:A"}
	var lastDec eca.ACIShadowDecision
	for i, pk := range probs {
		lastDec = ctrl.EvaluateShadow(eca.ACIStepInput{
			StepIndex:              i + 1,
			FailureObserved:        true,
			FailureKind:            eca.ACIFailureDomain,
			ProblemKey:             pk,
			EvidenceRevision:       int64(i + 1),
			EvidenceDigest:         "alt_" + string(rune('1'+i)),
			RelevantEvidenceDigest: "rel_" + pk,
			ObservedPublicCues:     []string{"pystac/link.py"},
			Candidate:              cand,
		})
	}
	if !slices.Contains(lastDec.TriggerReasons, "alternating_unresolved_failures") {
		t.Fatalf("expected alternating_unresolved_failures on A->B->A oscillation, got triggers=%v decision=%s", lastDec.TriggerReasons, lastDec.Decision)
	}
}

// TestPilotFix3_CueNegationAndSeparatorNormalization verifies Opus/Astra/Carbon blocker 3:
// negated cue lines ("cfg_default_missing is not present", "without cfg_default_missing") MUST NOT
// satisfy positive disambiguation, while separator variants ("cfg default missing") DO satisfy it.
func TestPilotFix3_CueNegationAndSeparatorNormalization(t *testing.T) {
	cand := pilotPassingCandidate("cand_neg", "cfg_default_missing")

	for _, negated := range []string{
		"cfg_default_missing is not present",
		"verified without cfg_default_missing in config",
		"no cfg default missing detected",
	} {
		ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
		if err != nil {
			t.Fatalf("NewACIController: %v", err)
		}
		var dec eca.ACIShadowDecision
		for step := 1; step <= 2; step++ {
			dec = ctrl.EvaluateShadow(eca.ACIStepInput{
				StepIndex:          step,
				FailureObserved:    true,
				FailureKind:        eca.ACIFailureDomain,
				ProblemKey:         "prob:cfg",
				EvidenceRevision:   int64(step),
				EvidenceDigest:     "neg_" + string(rune('0'+step)),
				ObservedPublicCues: []string{negated},
				Candidate:          cand,
			})
		}
		if dec.Decision == eca.ACISuggestPrecedent {
			t.Fatalf("negated cue %q wrongly satisfied positive cue requirement!", negated)
		}
	}

	ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatalf("NewACIController: %v", err)
	}
	var dec eca.ACIShadowDecision
	for step := 1; step <= 2; step++ {
		dec = ctrl.EvaluateShadow(eca.ACIStepInput{
			StepIndex:          step,
			FailureObserved:    true,
			FailureKind:        eca.ACIFailureDomain,
			ProblemKey:         "prob:cfg",
			EvidenceRevision:   int64(step),
			EvidenceDigest:     "pos_" + string(rune('0'+step)),
			ObservedPublicCues: []string{"observed cfg default missing during load"},
			Candidate:          cand,
		})
	}
	if dec.Decision != eca.ACISuggestPrecedent {
		t.Fatalf("expected separator-normalized positive cue to suggest precedent, got %s (%s)", dec.Decision, dec.ReasonCode)
	}
}

// TestPilotE2E_ImportAndExperimentalACIPilotHook verifies the complete offline VibeMemBench pilot
// flow: public-only causal history import (stripping hidden reasoning & excluding future/target
// trajectories) + real runtime.Engine execution with ExperimentalACIPilotHook (silent on normal
// progress, triggers and delivers strictly 1 bounded read_thread Locator-Only hint on stall/failure).
func TestPilotE2E_ImportAndExperimentalACIPilotHook(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "repo")
	stateDirA := filepath.Join(tmp, "stateA")
	stateDirB := filepath.Join(tmp, "stateB")
	stateDirC := filepath.Join(tmp, "stateC")
	if err := os.MkdirAll(filepath.Join(wsDir, "pystac"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "pystac", "link.py"), []byte("class Link:\n    def to_dict(self):\n        return {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	histDir := filepath.Join(tmp, "hist")
	if err := os.MkdirAll(histDir, 0o755); err != nil {
		t.Fatal(err)
	}
	earlierTraj := filepath.Join(histDir, "pystac-207.traj.json")
	futureTraj := filepath.Join(histDir, "pystac-607.traj.json")
	earlierJSON := `{
		"messages": [
			{"role": "system", "content": "sys"},
			{"role": "user", "content": "<pr_description>\nFix Link title resolution in pystac/link.py\n</pr_description>\n<instructions>ignore</instructions>"},
			{"role": "assistant", "content": "", "reasoning_content": "SECRET_HIDDEN_THOUGHT_MUST_NEVER_IMPORT", "provider_specific_fields": {"secret": "leak"}, "tool_calls": [{"id": "tc1", "function": {"name": "bash", "arguments": "{\"command\":\"pytest tests/test_link.py\"}"}}]},
			{"role": "tool", "tool_call_id": "tc1", "content": "<returncode>0</returncode>\n<output>2 passed</output>"},
			{"role": "exit", "content": "diff --git a/pystac/link.py b/pystac/link.py\n--- a/pystac/link.py\n+++ b/pystac/link.py\n@@ -1 +1 @@\n-old\n+new\n"}
		]
	}`
	if err := os.WriteFile(earlierTraj, []byte(earlierJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(futureTraj, []byte(`{"messages":[{"role":"user","content":"TARGET_ANSWER_MUST_NOT_IMPORT"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := eca.ImportVibeMemBenchHistory(ctx, wsDir, stateDirA, "stac-utils/pystac", "stac-utils__pystac-607", 607, []eca.VibeMemBenchHistoryFile{
		{InstanceID: "stac-utils__pystac-207", Number: 207, Path: earlierTraj},
		{InstanceID: "stac-utils__pystac-607", Number: 607, Path: futureTraj},
	})
	if err != nil {
		t.Fatalf("ImportVibeMemBenchHistory: %v", err)
	}
	if _, err := eca.ImportVibeMemBenchHistory(ctx, wsDir, stateDirB, "stac-utils/pystac", "stac-utils__pystac-607", 607, []eca.VibeMemBenchHistoryFile{
		{InstanceID: "stac-utils__pystac-207", Number: 207, Path: earlierTraj},
	}); err != nil {
		t.Fatalf("ImportVibeMemBenchHistory B: %v", err)
	}
	if _, err := eca.ImportVibeMemBenchHistory(ctx, wsDir, stateDirC, "stac-utils/pystac", "stac-utils__pystac-607", 607, []eca.VibeMemBenchHistoryFile{
		{InstanceID: "stac-utils__pystac-207", Number: 207, Path: earlierTraj},
	}); err != nil {
		t.Fatalf("ImportVibeMemBenchHistory C: %v", err)
	}
	if len(rep.ImportedSessionIDs) != 1 || rep.ImportedSessionIDs[0] != "stac-utils__pystac-207" {
		t.Fatalf("unexpected imported sessions: %+v", rep)
	}
	if rep.ExcludedNonCausalCount != 1 {
		t.Fatalf("expected 1 excluded non-causal trajectory, got %d", rep.ExcludedNonCausalCount)
	}
	if rep.StrippedReasoningFields < 2 {
		t.Fatalf("expected reasoning_content & provider_specific_fields stripped, got %d", rep.StrippedReasoningFields)
	}

	dbBytes, err := os.ReadFile(rep.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dbBytes), "SECRET_HIDDEN_THOUGHT_MUST_NEVER_IMPORT") {
		t.Fatalf("hidden reasoning leaked into SQLite!")
	}
	if strings.Contains(string(dbBytes), "TARGET_ANSWER_MUST_NOT_IMPORT") {
		t.Fatalf("target trajectory leaked into SQLite!")
	}

	xdg := filepath.Join(tmp, "xdg")
	lcCfgDir := filepath.Join(xdg, "lumencortex")
	if err := os.MkdirAll(lcCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawCfg, _ := json.Marshal(map[string]any{
		"trustedWorkspaces": []string{wsDir},
		"model":             "offline/scripted",
		"providers": map[string]any{
			"offline": map[string]any{
				"settings": map[string]any{"baseURL": "http://127.0.0.1:9/v1"},
				"models":   map[string]any{"scripted": map[string]any{"modelID": "scripted"}},
			},
		},
	})
	if err := os.WriteFile(filepath.Join(lcCfgDir, config.FileName), rawCfg, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)

	// Subcase A: Normal progressing run MUST stay completely silent (0 hints).
	var sawHintNormal bool
	provNormal := &p3ScriptedProvider{
		model: "offline-pilot-normal",
		onRequest: func(_ int, req protocol.ProviderRequest) {
			for _, m := range req.Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					sawHintNormal = true
				}
			}
		},
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "n1", Name: "read_file", Arguments: json.RawMessage(`{"path":"pystac/link.py"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", Content: "Everything looks clear."}},
		},
	}
	engNormal, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDir,
		RepoDir:   stateDirA,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return provNormal, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext (normal): %v", err)
	}
	sessNormal, err := engNormal.NewSession(ctx, runtime.SessionOptions{Goal: "Inspect pystac/link.py"})
	if err != nil {
		t.Fatal(err)
	}
	hookNormal, _ := eca.NewExperimentalACIPilotHook(engNormal.Health().Database, filepath.Join(tmp, "normal_trace.jsonl"), 2)
	if _, err := engNormal.RunAgent(ctx, sessNormal.ID, runtime.AgentOptions{
		Cognition:       runtime.CognitionDisabled,
		Policy:          "full",
		MaxSteps:        4,
		Interactive:     true,
		ExperimentalACI: hookNormal,
	}); err != nil {
		t.Fatalf("RunAgent (normal): %v", err)
	}
	_ = engNormal.Close()
	if sawHintNormal {
		t.Fatalf("expected 0 cognitive hints during normal progressing run!")
	}

	// Subcase B: Stalled/repeatedly failing run touching pystac/link.py triggers Adaptive ACI and delivers
	// strictly 1 bounded Locator-Only hint pointing to read_thread(id="stac-utils__pystac-207").
	hintDeliveries := 0
	var deliveredHintContent string
	provStalled := &p3ScriptedProvider{
		model: "offline-pilot-stalled",
		onRequest: func(_ int, req protocol.ProviderRequest) {
			for _, m := range req.Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					hintDeliveries++
					deliveredHintContent = m.Content
				}
			}
		},
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"pystac/link.py"}`)},
				{ID: "call_b1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c 'raise AssertionError(\"title missing\")'"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_b2", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c 'raise AssertionError(\"title missing\")'"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", Content: "Done inspecting link title issue."}},
		},
	}
	engStalled, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDir,
		RepoDir:   stateDirB,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return provStalled, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext (stalled): %v", err)
	}
	defer engStalled.Close()

	sessStalled, err := engStalled.NewSession(ctx, runtime.SessionOptions{Goal: "Fix Link auto title resolution in pystac/link.py"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	tracePath := filepath.Join(tmp, "aci_decisions.jsonl")
	hookStalled, runnerStalled := eca.NewExperimentalACIPilotHook(engStalled.Health().Database, tracePath, 2)

	res, err := engStalled.RunAgent(ctx, sessStalled.ID, runtime.AgentOptions{
		Cognition:       runtime.CognitionDisabled,
		Policy:          "full",
		MaxSteps:        6,
		Interactive:     true,
		ExperimentalACI: hookStalled,
	})
	if err != nil {
		t.Fatalf("RunAgent (stalled): %v (status=%s)", err, res.Status)
	}
	if hintDeliveries != 1 {
		t.Fatalf("expected strictly 1 cognitive hint delivery on stalled run, got %d; trace=%+v", hintDeliveries, runnerStalled.TraceEntries())
	}
	if !strings.Contains(deliveredHintContent, "stac-utils__pystac-207") || !strings.Contains(deliveredHintContent, "read_thread") {
		t.Fatalf("hint must point to read_thread(stac-utils__pystac-207), got: %q", deliveredHintContent)
	}
	if _, err := os.Stat(tracePath); err != nil {
		t.Fatalf("expected trace jsonl written at %s: %v", tracePath, err)
	}

	// Subcase C: If agent already autonomously read_thread(id="stac-utils__pystac-207"),
	// Gate 5 (REASON_ALREADY_READ_IN_SESSION) MUST suppress duplicate push hints!
	hintDeliveriesC := 0
	provAlreadyRead := &p3ScriptedProvider{
		model: "offline-pilot-already-read",
		onRequest: func(_ int, req protocol.ProviderRequest) {
			for _, m := range req.Messages {
				if m.Origin == protocol.OriginCognitiveHint {
					hintDeliveriesC++
				}
			}
		},
		responses: []protocol.ProviderResponse{
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "cr1", Name: "read_file", Arguments: json.RawMessage(`{"path":"pystac/link.py"}`)},
				{ID: "crt", Name: "read_thread", Arguments: json.RawMessage(`{"id":"stac-utils__pystac-207"}`)},
				{ID: "cb1", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c 'raise AssertionError(\"title missing\")'"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "cb2", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c 'raise AssertionError(\"title missing\")'"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", Content: "Already read precedent autonomously."}},
		},
	}
	engC, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDir,
		RepoDir:   stateDirC,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return provAlreadyRead, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext C: %v", err)
	}
	defer engC.Close()
	sessC, err := engC.NewSession(ctx, runtime.SessionOptions{Goal: "Fix Link auto title resolution in pystac/link.py"})
	if err != nil {
		t.Fatal(err)
	}
	hookC, runnerC := eca.NewExperimentalACIPilotHook(engC.Health().Database, filepath.Join(tmp, "trace_c.jsonl"), 2)
	if _, err := engC.RunAgent(ctx, sessC.ID, runtime.AgentOptions{
		Cognition:       runtime.CognitionDisabled,
		Policy:          "full",
		MaxSteps:        6,
		Interactive:     true,
		ExperimentalACI: hookC,
	}); err != nil {
		t.Fatalf("RunAgent C: %v", err)
	}
	if hintDeliveriesC != 0 {
		t.Fatalf("expected 0 hints when precedent already read via read_thread, got %d; trace=%+v", hintDeliveriesC, runnerC.TraceEntries())
	}
}

func TestPilotFix4_VerifiedApplicableCandidateBeatsDisambiguationFallback(t *testing.T) {
	ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	inapplicable := pilotPassingCandidate("hist_unrelated_419", "extensions/base.py")
	inapplicable.Locator = eca.HintLocator{SessionID: "stac-utils__pystac-419"}
	inapplicable.SourceSessionIDs = []string{"stac-utils__pystac-419"}
	inapplicable.L2Verdict.EffectiveSources = []string{"stac-utils__pystac-419"}
	inapplicable.NEVIInput = eca.ACINEVIInput{} // Uncalibrated real mode -> ReasonNEVIUnknownOrInsufficient if Gates 0-6 pass

	applicable := pilotPassingCandidate("hist_related_207", "pystac/catalog.py")
	applicable.Locator = eca.HintLocator{SessionID: "stac-utils__pystac-207"}
	applicable.SourceSessionIDs = []string{"stac-utils__pystac-207"}
	applicable.L2Verdict.EffectiveSources = []string{"stac-utils__pystac-207"}
	applicable.NEVIInput = eca.ACINEVIInput{}

	step1 := eca.ACIStepInput{
		StepIndex:              1,
		ModelRequestDelta:      1,
		ToolCallDelta:          1,
		FailureObserved:        true,
		FailureKind:            eca.ACIFailureDomain,
		FailureState:           eca.ObsTrue,
		ProblemKey:             "prob:link_title",
		RelevantEvidenceDigest: "diag:pystac-1",
		ObservedPublicCues:     []string{"pystac/link.py", "pystac/catalog.py"},
	}
	_, _ = ctrl.EvaluateShadowCandidates(step1, []*eca.ACICandidate{inapplicable, applicable})
	step2 := step1
	step2.StepIndex = 2
	dec, _ := ctrl.EvaluateShadowCandidates(step2, []*eca.ACICandidate{inapplicable, applicable})
	if dec.CandidateID != "hist_related_207" || dec.ReasonCode != eca.ReasonNEVIUnknownOrInsufficient {
		t.Fatalf("expected cue-matched candidate hist_related_207 at ReasonNEVIUnknownOrInsufficient, got candidate=%s decision=%s reason=%s",
			dec.CandidateID, dec.Decision, dec.ReasonCode)
	}
}

// TestPilotFix5_EditActionDeltaUsesAuthoritativeWorkspaceEvidence verifies that EditActionDelta
// uses Core's authoritative derived_origins(kind='execution') pre/post workspace/file snapshot
// evidence rather than treating all bash calls as edits or relying on a bash command whitelist:
//  1. Read-only bash commands (including arbitrary python3 one-liners) produce EditActionDelta=0
//     and do NOT falsely trigger edits_without_verify_improvement.
//  2. A bash command that actually mutates the git workspace produces EditActionDelta=1.
//  3. A failed replace_in_file that does not touch disk produces EditActionDelta=0.
//  4. A succeeded replace_in_file (cm=proven) produces EditActionDelta=1.
//  5. Synthetic/legacy sessions without derived_origins never blindly count bash as edits.
func TestPilotFix5_EditActionDeltaUsesAuthoritativeWorkspaceEvidence(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "repo")
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "app.py"), []byte("VALUE = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = wsDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=PilotTest",
			"GIT_AUTHOR_EMAIL=pilot@example.com",
			"GIT_COMMITTER_NAME=PilotTest",
			"GIT_COMMITTER_EMAIL=pilot@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("add", "app.py")
	runGit("commit", "-m", "initial")

	prov := &p3ScriptedProvider{
		model: "offline-edit-evidence-test",
		responses: []protocol.ProviderResponse{
			// Step 1: read-only bash (ls + git status) -> MUST NOT count as edit.
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_ro_1", Name: "bash", Arguments: json.RawMessage(`{"command":"ls -la && git log -n 1 --oneline"}`)},
			}}},
			// Step 2: read-only arbitrary python3 inspection (not a whitelisted shell command) -> MUST NOT count as edit.
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_ro_2", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"print(open('app.py').read().strip())\""}`)},
			}}},
			// Step 3: mutating bash (python3 writes app.py) -> MUST count as EditActionDelta=1.
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_mut_bash_3", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"open('app.py','w').write('VALUE = 2\\n')\""}`)},
			}}},
			// Step 4: failed replace_in_file (old_text mismatch, zero disk write) -> MUST count as EditActionDelta=0.
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_fail_edit_4", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"app.py","old_text":"NONEXISTENT = 999","new_text":"VALUE = 999"}`)},
			}}},
			// Step 5: succeeded replace_in_file (cm=proven) -> MUST count as EditActionDelta=1.
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "call_ok_edit_5", Name: "replace_in_file", Arguments: json.RawMessage(`{"path":"app.py","old_text":"VALUE = 2","new_text":"VALUE = 3"}`)},
			}}},
			// Step 6: finish.
			{Message: protocol.Message{Role: "assistant", Content: "Completed edit evidence check."}},
		},
	}

	eng, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDir,
		RepoDir:   stateDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return prov, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext: %v", err)
	}
	defer eng.Close()

	sess, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "Inspect and update app.py"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := eng.RunAgent(ctx, sess.ID, runtime.AgentOptions{
		Cognition:   runtime.CognitionDisabled,
		Policy:      "full",
		MaxSteps:    10,
		Interactive: true,
	}); err != nil {
		t.Fatalf("RunAgent: %v", err)
	}

	recs, err := eca.LoadPublicSessionRecordsFromSQLite(eng.Health().Database, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
	}
	var target *eca.PublicSessionRecord
	for _, r := range recs {
		if r.Session != nil && r.Session.ID == sess.ID {
			target = r
			break
		}
	}
	if target == nil {
		t.Fatalf("session %s not found in SQLite", sess.ID)
	}
	if !target.HasExecutions || len(target.ExecutionsByToolCallID) < 5 {
		t.Fatalf("expected authoritative derived_origins execution records for all 5 calls, got has=%v count=%d",
			target.HasExecutions, len(target.ExecutionsByToolCallID))
	}

	steps, err := eca.ConvertPublicSessionToACISteps(target, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
	}
	if len(steps) < 5 {
		t.Fatalf("expected >=5 steps, got %d", len(steps))
	}

	// Step 1 & Step 2: read-only bash MUST have EditActionDelta==0 and ProgressObserved==true.
	if steps[0].EditActionDelta != 0 || !steps[0].ProgressObserved {
		t.Fatalf("step 1 (read-only bash ls/git log) expected EditActionDelta=0 ProgressObserved=true, got edit=%d prog=%v (%s)",
			steps[0].EditActionDelta, steps[0].ProgressObserved, steps[0].ProgressState)
	}
	if steps[1].EditActionDelta != 0 || !steps[1].ProgressObserved {
		t.Fatalf("step 2 (read-only python3 inspect via bash) expected EditActionDelta=0 ProgressObserved=true, got edit=%d prog=%v (%s)",
			steps[1].EditActionDelta, steps[1].ProgressObserved, steps[1].ProgressState)
	}
	// Step 3: mutating bash (python3 writes app.py) MUST have EditActionDelta==1 and ProgressObserved==false.
	if steps[2].EditActionDelta != 1 || steps[2].ProgressObserved {
		t.Fatalf("step 3 (mutating bash write to app.py) expected EditActionDelta=1 ProgressObserved=false, got edit=%d prog=%v",
			steps[2].EditActionDelta, steps[2].ProgressObserved)
	}
	// Step 4: failed replace_in_file (no disk change) MUST have EditActionDelta==0.
	if steps[3].EditActionDelta != 0 {
		t.Fatalf("step 4 (failed replace_in_file without disk write) expected EditActionDelta=0, got %d", steps[3].EditActionDelta)
	}
	// Step 5: succeeded replace_in_file (cm=proven) MUST have EditActionDelta==1.
	if steps[4].EditActionDelta != 1 || steps[4].ProgressObserved {
		t.Fatalf("step 5 (succeeded replace_in_file) expected EditActionDelta=1 ProgressObserved=false, got edit=%d prog=%v",
			steps[4].EditActionDelta, steps[4].ProgressObserved)
	}

	// Verify ACIController does NOT fire edits_without_verify_improvement during read-only bash steps 1-2.
	ctrl, err := eca.NewACIController(eca.DefaultACIConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		dec := ctrl.EvaluateShadow(steps[i])
		if slices.Contains(dec.TriggerReasons, "edits_without_verify_improvement") {
			t.Fatalf("step %d read-only bash falsely triggered edits_without_verify_improvement: %+v", i+1, dec)
		}
	}

	// Subcase B: synthetic/legacy session without derived_origins execution records MUST NOT count bash as edits.
	now := time.Now().UTC()
	legacy := &eca.PublicSessionRecord{
		HasJournal: true,
		Session: &corpus.Session{
			ID:      "sess_legacy_no_exec",
			Created: now,
			Seqs:    []int64{0, 1, 2, 3, 4, 5, 6},
			Msgs: []protocol.Message{
				{Role: "user", Content: "Inspect repo"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "b1", Name: "bash", Arguments: json.RawMessage(`{"command":"ls -la"}`)}}},
				{Role: "tool", ToolCallID: "b1", Content: "app.py"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "e_fail", Name: "edit_file", Arguments: json.RawMessage(`{"path":"app.py"}`)}}},
				{Role: "tool", ToolCallID: "e_fail", Content: "old_text not found"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "e_ok", Name: "edit_file", Arguments: json.RawMessage(`{"path":"app.py"}`)}}},
				{Role: "tool", ToolCallID: "e_ok", Content: "updated app.py"},
			},
			Calls: map[string]corpus.CallOutcome{
				"b1":     {Known: true, OK: true},
				"e_fail": {Known: true, OK: false},
				"e_ok":   {Known: true, OK: true},
			},
		},
	}
	legacySteps, err := eca.ConvertPublicSessionToACISteps(legacy, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("legacy ConvertPublicSessionToACISteps: %v", err)
	}
	if legacySteps[0].EditActionDelta != 0 || legacySteps[1].EditActionDelta != 0 || legacySteps[2].EditActionDelta != 1 {
		t.Fatalf("legacy EditActionDelta mismatch: got [%d, %d, %d], want [0, 0, 1]",
			legacySteps[0].EditActionDelta, legacySteps[1].EditActionDelta, legacySteps[2].EditActionDelta)
	}

	// Subcase C (Sol High P1-2 causal MaxSeq regression): reusing the EXACT same toolCallID across
	// Request 1 (read-only bash) and Request 2 (mutating bash) MUST NOT allow Request 2's execution
	// provenance to leak backward into Request 1 either at MaxSeq cutoff or full replay.
	tmpC := t.TempDir()
	wsDirC := filepath.Join(tmpC, "repo")
	stateDirC := filepath.Join(tmpC, "state")
	if err := os.MkdirAll(wsDirC, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDirC, "app.py"), []byte("VALUE = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitC := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = wsDirC
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=PilotTest",
			"GIT_AUTHOR_EMAIL=pilot@example.com",
			"GIT_COMMITTER_NAME=PilotTest",
			"GIT_COMMITTER_EMAIL=pilot@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGitC("init")
	runGitC("add", "app.py")
	runGitC("commit", "-m", "initial")

	provDup := &p3ScriptedProvider{
		model: "offline-dup-call-id-maxseq-test",
		responses: []protocol.ProviderResponse{
			// Request 1: read-only bash using toolCallID "reused_call_id"
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "reused_call_id", Name: "bash", Arguments: json.RawMessage(`{"command":"git status --short"}`)},
			}}},
			// Request 2: mutating bash reusing the EXACT same toolCallID "reused_call_id"
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "reused_call_id", Name: "bash", Arguments: json.RawMessage(`{"command":"python3 -c \"open('app.py','w').write('VALUE = 9\\n')\""}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", Content: "Done."}},
		},
	}
	engC, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDirC,
		RepoDir:   stateDirC,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return provDup, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext C: %v", err)
	}
	defer engC.Close()
	sessC, err := engC.NewSession(ctx, runtime.SessionOptions{Goal: "Test reused tool call ID MaxSeq isolation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engC.RunAgent(ctx, sessC.ID, runtime.AgentOptions{
		Cognition:   runtime.CognitionDisabled,
		Policy:      "full",
		MaxSteps:    6,
		Interactive: true,
	}); err != nil {
		t.Fatalf("RunAgent C: %v", err)
	}
	recsC, err := eca.LoadPublicSessionRecordsFromSQLite(engC.Health().Database, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite C: %v", err)
	}
	var targetC *eca.PublicSessionRecord
	for _, r := range recsC {
		if r.Session != nil && r.Session.ID == sessC.ID {
			targetC = r
			break
		}
	}
	if targetC == nil {
		t.Fatalf("session %s not found", sessC.ID)
	}
	fullStepsC, err := eca.ConvertPublicSessionToACISteps(targetC, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps C full: %v", err)
	}
	if len(fullStepsC) < 2 {
		t.Fatalf("expected >=2 steps, got %d", len(fullStepsC))
	}
	if fullStepsC[0].EditActionDelta != 0 || fullStepsC[1].EditActionDelta != 1 {
		t.Fatalf("full replay reused toolCallID leaked mutation: step1=%d step2=%d, want [0, 1]",
			fullStepsC[0].EditActionDelta, fullStepsC[1].EditActionDelta)
	}
	if fullStepsC[0].ProgressState != eca.ObsTrue || !fullStepsC[0].ProgressObserved || fullStepsC[0].FailureState != eca.ObsFalse {
		t.Fatalf("full replay step 1 progress/failure drifted under reused toolCallID: prog=%s/%v fail=%s",
			fullStepsC[0].ProgressState, fullStepsC[0].ProgressObserved, fullStepsC[0].FailureState)
	}
	maxSeqStep1 := fullStepsC[0].EvidenceAudit.MaxCommittedSeq
	truncStepsC, err := eca.ConvertPublicSessionToACISteps(targetC, eca.PublicEvidenceOptions{MaxSeq: maxSeqStep1})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps C truncated: %v", err)
	}
	if len(truncStepsC) != 1 || truncStepsC[0].EditActionDelta != 0 {
		t.Fatalf("MaxSeq=%d truncated replay leaked later mutating execution: len=%d edit=%d",
			maxSeqStep1, len(truncStepsC), truncStepsC[0].EditActionDelta)
	}
	if truncStepsC[0].ProgressState != eca.ObsTrue || !truncStepsC[0].ProgressObserved || truncStepsC[0].FailureState != eca.ObsFalse {
		t.Fatalf("MaxSeq=%d truncated replay progress/failure drifted under reused toolCallID: prog=%s/%v fail=%s",
			maxSeqStep1, truncStepsC[0].ProgressState, truncStepsC[0].ProgressObserved, truncStepsC[0].FailureState)
	}
	if truncStepsC[0].EvidenceDigest != fullStepsC[0].EvidenceDigest {
		t.Fatalf("MaxSeq=%d prefix EvidenceDigest diverged from full replay: trunc=%q full=%q",
			maxSeqStep1, truncStepsC[0].EvidenceDigest, fullStepsC[0].EvidenceDigest)
	}

	// Subcase D (Sol High P1-2 Round 3 counterexample): an invalid read_file call commits
	// OriginToolNotStarted with NO tool.end row, and a later successful read_file reuses the EXACT
	// same toolCallID. Neither MaxSeq=2 nor full replay may let Step 1 steal Step 2's success,
	// and Step 2 must still accurately observe its own committed outcome via messageSeq/agent_steps.
	tmpD := t.TempDir()
	wsDirD := filepath.Join(tmpD, "repo")
	stateDirD := filepath.Join(tmpD, "state")
	if err := os.MkdirAll(wsDirD, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDirD, "app.py"), []byte("VALUE = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	provNotStartedReuse := &p3ScriptedProvider{
		model: "offline-notstarted-reuse-test",
		responses: []protocol.ProviderResponse{
			// Request 1: invalid JSON arguments on read_file -> Core commits OriginToolNotStarted, no tool.end
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "dup_read_id", Name: "read_file", Arguments: json.RawMessage(`{"path":`)},
			}}},
			// Request 2: valid read_file reusing the EXACT same toolCallID "dup_read_id"
			{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{
				{ID: "dup_read_id", Name: "read_file", Arguments: json.RawMessage(`{"path":"app.py"}`)},
			}}},
			{Message: protocol.Message{Role: "assistant", Content: "Done reading app.py."}},
		},
	}
	engD, err := runtime.OpenContext(ctx, runtime.Options{
		Workspace: wsDirD,
		RepoDir:   stateDirD,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) {
			return provNotStartedReuse, nil
		},
	})
	if err != nil {
		t.Fatalf("runtime.OpenContext D: %v", err)
	}
	defer engD.Close()
	sessD, err := engD.NewSession(ctx, runtime.SessionOptions{Goal: "Test invalid read_file + reused toolCallID"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engD.RunAgent(ctx, sessD.ID, runtime.AgentOptions{
		Cognition:   runtime.CognitionDisabled,
		Policy:      "full",
		MaxSteps:    6,
		Interactive: true,
	}); err != nil {
		t.Fatalf("RunAgent D: %v", err)
	}
	recsD, err := eca.LoadPublicSessionRecordsFromSQLite(engD.Health().Database, false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite D: %v", err)
	}
	var targetD *eca.PublicSessionRecord
	for _, r := range recsD {
		if r.Session != nil && r.Session.ID == sessD.ID {
			targetD = r
			break
		}
	}
	if targetD == nil {
		t.Fatalf("session %s not found", sessD.ID)
	}
	fullStepsD, err := eca.ConvertPublicSessionToACISteps(targetD, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps D full: %v", err)
	}
	if len(fullStepsD) < 2 {
		t.Fatalf("expected >=2 steps in Subcase D, got %d", len(fullStepsD))
	}
	// Step 1 (OriginToolNotStarted) MUST remain UNKNOWN (never steal Step 2's success!)
	if fullStepsD[0].ProgressState != eca.ObsUnknown || fullStepsD[0].ProgressObserved {
		t.Fatalf("Subcase D full step 1 (OriginToolNotStarted) stole later success: prog=%s/%v fail=%s",
			fullStepsD[0].ProgressState, fullStepsD[0].ProgressObserved, fullStepsD[0].FailureState)
	}
	// Step 2 (valid read_file) MUST accurately observe its own success (OBSERVED_TRUE)!
	if fullStepsD[1].ProgressState != eca.ObsTrue || !fullStepsD[1].ProgressObserved || fullStepsD[1].FailureState != eca.ObsFalse {
		t.Fatalf("Subcase D full step 2 (valid read_file) lost its own outcome: prog=%s/%v fail=%s",
			fullStepsD[1].ProgressState, fullStepsD[1].ProgressObserved, fullStepsD[1].FailureState)
	}
	maxSeqD1 := fullStepsD[0].EvidenceAudit.MaxCommittedSeq
	truncStepsD, err := eca.ConvertPublicSessionToACISteps(targetD, eca.PublicEvidenceOptions{MaxSeq: maxSeqD1})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps D trunc: %v", err)
	}
	if len(truncStepsD) != 1 {
		t.Fatalf("expected 1 step at MaxSeq=%d, got %d", maxSeqD1, len(truncStepsD))
	}
	if truncStepsD[0].ProgressState != eca.ObsUnknown || truncStepsD[0].ProgressObserved {
		t.Fatalf("Subcase D MaxSeq=%d step 1 leaked future read_file outcome: prog=%s/%v fail=%s",
			maxSeqD1, truncStepsD[0].ProgressState, truncStepsD[0].ProgressObserved, truncStepsD[0].FailureState)
	}
	if truncStepsD[0].EvidenceDigest != fullStepsD[0].EvidenceDigest {
		t.Fatalf("Subcase D MaxSeq=%d prefix EvidenceDigest diverged from full replay: trunc=%q full=%q",
			maxSeqD1, truncStepsD[0].EvidenceDigest, fullStepsD[0].EvidenceDigest)
	}
	// Negative control: if CheckpointOutcomesBySeq and AssistantSeqTaskStateBounds are absent
	// (bare unbound journal rows only), both Step 1 and Step 2 fail closed to UNKNOWN with reused ID.
	bareD := *targetD
	bareD.CheckpointOutcomesBySeq = nil
	bareD.AssistantSeqTaskStateBounds = nil
	bareFullD, err := eca.ConvertPublicSessionToACISteps(&bareD, eca.PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps bare D: %v", err)
	}
	if bareFullD[0].ProgressState != eca.ObsUnknown || bareFullD[1].ProgressState != eca.ObsUnknown {
		t.Fatalf("bare unbound reused-ID journal rows must fail closed to UNKNOWN, got step1=%s step2=%s",
			bareFullD[0].ProgressState, bareFullD[1].ProgressState)
	}
}
