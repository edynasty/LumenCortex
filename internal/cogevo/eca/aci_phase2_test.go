package eca

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/protocol"
)

// TestACIPhase2_01_StructuredProbeArgsAndSolP2Closure verifies ACI-P2-01 end-to-end:
//   - Sol's Phase 1 structural counterexample ({"path":"report start_line: 1"} vs {"path":"report","start_line":1})
//     passes through protocol.ToolCall -> monitor.Calls -> ExtractContrastiveEpisode -> SynthesizeSchema ->
//     ACIController with strictly distinct StructuredProbeArgs and CanonicalDigests.
//   - Spaces, colons, '=', and Unicode are preserved losslessly without flattened string reparsing.
//   - Unknown keys, duplicate JSON keys, scalar type mismatches, bounds violations, range inversion,
//     non-read-only tools, and secret/traversal paths all fail closed.
//   - Legacy flat-only schemas migrate cleanly to LegacyUnstructured / SchemaNeedsRevision without
//     fabricating StructuredProbeArgs, and tampering/privacy-purge closure is enforced.
func TestACIPhase2_01_StructuredProbeArgsAndSolP2Closure(t *testing.T) {
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "report", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_report.py", Key: "suite", Value: "passed"}

	buildViaMonitor := func(sessID, tool, rawJSON string) (DiagnosticRepairSchema, error) {
		s := &corpus.Session{
			ID:      sessID,
			Harness: corpus.HarnessLC,
			Msgs: []protocol.Message{
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_report.py"}`)}}},
				{Role: "tool", ToolCallID: "c1", Content: "ValueError: malformed report header"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c2", Name: tool, Arguments: json.RawMessage(rawJSON)}}},
				{Role: "tool", ToolCallID: "c2", Content: "header_format=legacy_v1\nencoding=utf8_bom_prefix\n"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c3", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)}}},
				{Role: "tool", ToolCallID: "c3", Content: "ok"},
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c4", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_report.py"}`)}}},
				{Role: "tool", ToolCallID: "c4", Content: "2 passed"},
			},
			Seqs: []int64{1, 2, 3, 4, 5, 6, 7, 8},
			Calls: map[string]corpus.CallOutcome{
				"c1": {Known: true, OK: false},
				"c2": {Known: true, OK: true},
				"c3": {Known: true, OK: true},
				"c4": {Known: true, OK: true},
			},
		}
		calls := monitor.Calls(s)
		ep, ok := ExtractContrastiveEpisode(sessID, calls, pre, ver)
		if !ok {
			return DiagnosticRepairSchema{}, fmt.Errorf("ExtractContrastiveEpisode returned ok=false for %s", sessID)
		}
		return SynthesizeSchema(ep)
	}

	t.Run("SolExactCounterexampleStrictlyDistinguished", func(t *testing.T) {
		scLiteral, err := buildViaMonitor("sess_sol_literal", "read_file", `{"path":"report start_line: 1"}`)
		if err != nil {
			t.Fatalf("literal filename schema failed: %v", err)
		}
		scRanged, err := buildViaMonitor("sess_sol_ranged", "read_file", `{"path":"report","start_line":1}`)
		if err != nil {
			t.Fatalf("ranged read schema failed: %v", err)
		}
		if scLiteral.Probe.ProbeArgs == nil || scRanged.Probe.ProbeArgs == nil {
			t.Fatalf("both schemas must carry StructuredProbeArgs")
		}
		if len(scLiteral.Probe.ProbeArgs.Args) != 1 || scLiteral.Probe.ProbeArgs.Args["path"].String != "report start_line: 1" {
			t.Fatalf("literal filename boundary lost: %+v", scLiteral.Probe.ProbeArgs.Args)
		}
		if _, hasSL := scLiteral.Probe.ProbeArgs.Args["start_line"]; hasSL {
			t.Fatalf("literal filename MUST NOT fabricate start_line argument")
		}
		if len(scRanged.Probe.ProbeArgs.Args) != 2 ||
			scRanged.Probe.ProbeArgs.Args["path"].String != "report" ||
			scRanged.Probe.ProbeArgs.Args["start_line"].Integer == nil ||
			*scRanged.Probe.ProbeArgs.Args["start_line"].Integer != 1 {
			t.Fatalf("ranged read args wrong: %+v", scRanged.Probe.ProbeArgs.Args)
		}
		if scLiteral.Probe.ProbeArgs.CanonicalDigest == scRanged.Probe.ProbeArgs.CanonicalDigest {
			t.Fatalf("collision: literal and ranged probes produced identical digest %s", scLiteral.Probe.ProbeArgs.CanonicalDigest)
		}

		// Both pass ACIController and preserve exact structured arguments in ProbeSuggestion.
		for name, sc := range map[string]DiagnosticRepairSchema{"literal": scLiteral, "ranged": scRanged} {
			ctrl, _ := NewACIController(DefaultACIConfig(), nil)
			cand := makeValidACICandidate("sol_"+name, "v1", "ValueError")
			src := sc.ProvenanceSessions[0]
			cand.SourceSessionIDs = []string{src}
			cand.Locator = HintLocator{SessionID: src, FirstSeq: 3, LastSeq: 4, Ordinal: 1}
			scCopy := sc
			cand.Schema = &scCopy
			cand.RequiredDisambiguationCues = nil
			dec := ctrl.EvaluateShadow(ACIStepInput{
				StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
				Candidate: cand,
			})
			if dec.Decision != ACINeedDisambiguation || dec.ProbeSuggestion == nil || dec.ProbeSuggestion.ProbeArgs == nil {
				t.Fatalf("%s: expected NEED_DISAMBIGUATION with ProbeArgs, got %s (%s)", name, dec.Decision, dec.ReasonCode)
			}
			if !reflect.DeepEqual(dec.ProbeSuggestion.ProbeArgs.Args, sc.Probe.ProbeArgs.Args) {
				t.Fatalf("%s: suggested ProbeArgs mutated: got %+v want %+v", name, dec.ProbeSuggestion.ProbeArgs.Args, sc.Probe.ProbeArgs.Args)
			}
		}
	})

	t.Run("SpacesColonsEqualsUnicodePreserved", func(t *testing.T) {
		scUnicode, err := buildViaMonitor("sess_unicode_read", "read_file", `{"path":"报告/配置:v1=测试.toml","start_line":1,"end_line":20,"anchors":true}`)
		if err != nil {
			t.Fatalf("unicode read_file failed: %v", err)
		}
		if got := scUnicode.Probe.ProbeArgs.Args["path"].String; got != "报告/配置:v1=测试.toml" {
			t.Fatalf("unicode path corrupted: %q", got)
		}
		scSearch, err := buildViaMonitor("sess_unicode_search", "search_text", `{"query":"limit: exceeded = true 中文搜索","path":"docs/notes v2.md","limit":50}`)
		if err != nil {
			t.Fatalf("unicode search_text failed: %v", err)
		}
		if got := scSearch.Probe.ProbeArgs.Args["query"].String; got != "limit: exceeded = true 中文搜索" {
			t.Fatalf("unicode/colon/equals query corrupted: %q", got)
		}
		if got := *scSearch.Probe.ProbeArgs.Args["limit"].Integer; got != 50 {
			t.Fatalf("limit wrong: %d", got)
		}
	})

	t.Run("InvalidTypesBoundsDuplicatesUnknownKeysUnsafePathsFailClosed", func(t *testing.T) {
		cases := []struct {
			name    string
			tool    string
			raw     string
			wantErr error
		}{
			{"start_line_below_min", "read_file", `{"path":"pyproject.toml","start_line":0}`, ErrStructuredProbeOutOfRange},
			{"start_gt_end_line", "read_file", `{"path":"pyproject.toml","start_line":20,"end_line":10}`, ErrStructuredProbeOutOfRange},
			{"search_limit_above_max", "search_text", `{"query":"needle","limit":2000}`, ErrStructuredProbeOutOfRange},
			{"int_as_string", "read_file", `{"path":"pyproject.toml","start_line":"1"}`, ErrStructuredProbeTypeMismatch},
			{"int_as_float", "read_file", `{"path":"pyproject.toml","start_line":1.5}`, ErrStructuredProbeTypeMismatch},
			{"bool_as_string", "read_file", `{"path":"pyproject.toml","anchors":"true"}`, ErrStructuredProbeTypeMismatch},
			{"nested_object_arg", "read_file", `{"path":{"nested":"a"}}`, ErrStructuredProbeTypeMismatch},
			{"null_arg", "read_file", `{"path":null}`, ErrStructuredProbeTypeMismatch},
			{"unknown_key", "read_file", `{"path":"pyproject.toml","unexpected":"value"}`, ErrStructuredProbeUnknownKey},
			{"duplicate_json_key", "read_file", `{"path":"a.txt","path":"b.txt"}`, ErrStructuredProbeDuplicateKey},
			{"missing_required_path", "read_file", `{"anchors":true}`, ErrStructuredProbeMissingReq},
			{"missing_required_query", "search_text", `{"path":"pyproject.toml"}`, ErrStructuredProbeMissingReq},
			{"non_readonly_tool_bash", "bash", `{"command":"ls"}`, ErrStructuredProbeInvalidTool},
			{"non_readonly_tool_edit", "edit_file", `{"path":"a.go"}`, ErrStructuredProbeInvalidTool},
			{"path_traversal", "read_file", `{"path":"../etc/passwd"}`, ErrStructuredProbeUnsafeValue},
			{"absolute_path", "read_file", `{"path":"/etc/passwd"}`, ErrStructuredProbeUnsafeValue},
			{"ssh_key_path", "read_file", `{"path":"~/.ssh/id_rsa"}`, ErrStructuredProbeUnsafeValue},
			{"dotenv_secret_path", "read_file", `{"path":"config/.env.local"}`, ErrStructuredProbeUnsafeValue},
			{"trailing_json_garbage", "read_file", `{"path":"a.txt"}{"extra":1}`, ErrStructuredProbeMalformed},
		}
		for _, tc := range cases {
			_, err := ExtractStructuredProbeArgs(tc.tool, json.RawMessage(tc.raw), 1, []string{"src_s1"})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("%s: got err=%v, want %v", tc.name, err, tc.wantErr)
			}
		}
	})

	t.Run("LegacyMigrationNoFabricationAndTamperPrivacyClosure", func(t *testing.T) {
		legacy := DiagnosticRepairSchema{
			ID:                 "schema:legacy_flat",
			State:              SchemaValidated,
			DefinitionVersion:  1,
			ProvenanceSessions: []string{"src_legacy"},
			Probe: DisambiguatingProbe{
				Tool:                "read_file",
				CommandTemplate:     "path: pyproject.toml",
				ExpectedCue:         "utf8_bom_prefix",
				ExpectedCueFeatures: []string{"utf8_bom_prefix"},
				ProbeObserved:       true,
				SideEffectFree:      true,
			},
		}
		migrated, needsReval, err := MigrateLegacyDiagnosticSchema(legacy)
		if err != nil || !needsReval || !migrated.Probe.LegacyUnstructured || migrated.Probe.ProbeArgs != nil || migrated.State != SchemaNeedsRevision {
			t.Fatalf("legacy migration failed to downgrade without fabrication: migrated=%+v needsReval=%v err=%v", migrated, needsReval, err)
		}

		// Direct legacy candidate without migration STILL fails closed in ACIController with REASON_LEGACY_PROBE_NEEDS_REVALIDATION.
		ctrl, _ := NewACIController(DefaultACIConfig(), nil)
		candLegacy := makeValidACICandidate("legacy_failclosed", "v1", "KeyError")
		candLegacy.Schema.Probe.ProbeArgs = nil
		candLegacy.Schema.Probe.LegacyUnstructured = false
		candLegacy.Schema.Probe.CommandTemplate = "path: pyproject.toml"
		dec := ctrl.EvaluateShadow(ACIStepInput{
			StepIndex: 1, EvidenceHypothesisConflict: true, EvidenceRevision: 1, EvidenceDigest: "e1",
			Candidate: candLegacy,
		})
		if dec.Decision != ACIInsufficientEvidence || dec.ReasonCode != ReasonLegacyProbeNeedsRevalidation || dec.ProbeSuggestion != nil {
			t.Fatalf("expected INSUFFICIENT_EVIDENCE(REASON_LEGACY_PROBE_NEEDS_REVALIDATION), got %s (%s)", dec.Decision, dec.ReasonCode)
		}

		// Tampering with ProbeArgs digest or schemaVersion fails closed.
		candTampered := makeValidACICandidate("tampered_pa", "v1", "KeyError")
		candTampered.Schema.Probe.ProbeArgs.Args["path"] = StructuredProbeArgValue{Kind: ProbeArgString, String: "mutated.csv"}
		if got, legacyFlag := buildValidReadOnlyProbeSuggestion(candTampered); got != nil || legacyFlag {
			t.Fatalf("tampered ProbeArgs must be rejected fail-closed, got (%+v, %v)", got, legacyFlag)
		}

		// Interventional feedback adding a counterexample session rebinds ProbeArgs provenance closure.
		sc, err := buildViaMonitor("sess_prov_orig", "read_file", `{"path":"pyproject.toml","anchors":true}`)
		if err != nil {
			t.Fatalf("buildViaMonitor: %v", err)
		}
		ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
			SessionID:             "sess_counterexample_new",
			ProbeMatched:          true,
			RepairAttempted:       true,
			VerifiedSuccess:       false,
			DistinguishingContext: "alternative_runtime_flag",
		})
		if sc.Probe.ProbeArgs == nil || !containsSlice(sc.Probe.ProbeArgs.SourceSessions, "sess_counterexample_new") {
			t.Fatalf("ProbeArgs must include newly added counterexample provenance session: %+v", sc.Probe.ProbeArgs)
		}
		prov, err := collectSchemaProvenanceClosure(sc)
		if err != nil {
			t.Fatalf("collectSchemaProvenanceClosure: %v", err)
		}
		if err := ValidateStructuredProbeArgs(sc.Probe.ProbeArgs, sc.Probe.Tool, sc.DefinitionVersion, prov); err != nil {
			t.Fatalf("rebound ProbeArgs failed validation: %v", err)
		}
	})
}

func containsSlice(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// TestACIPhase2_02_AuthoritativePublicEvidenceAdapter verifies ACI-P2-02 directly against a REAL
// Core SQLite session.Store (session_messages, journal, task_states, source_fences):
//   - All 12 fields + 12 ACIFieldAudit records populated accurately.
//   - Strictly causal prefix (adding future failures/verifications/Reward never alters earlier steps).
//   - Explicit UNKNOWN vs OBSERVED_FALSE semantics (missing outcomes / assistant-only turns never
//     masquerade as observed no-progress or observed no-failure).
//   - Fenced session fails closed with ErrPublicSessionFenced.
func TestACIPhase2_02_AuthoritativePublicEvidenceAdapter(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer st.Close()

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := st.Create(ctx, session.Session{
		ID:        "sess_adapter_main",
		Goal:      "Fix KeyError in csv parser",
		Status:    "completed",
		CreatedAt: baseTime,
		UpdatedAt: baseTime.Add(5 * time.Minute),
	}); err != nil {
		t.Fatalf("Create session: %v", err)
	}

	// Step 1: Assistant-only turn (no tool calls, no task_state) -> ProgressState=ObsUnknown, FailureState=ObsUnknown!
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "assistant", protocol.Message{
		Role: "assistant", Content: "Let me inspect the parser and tests first.",
	}); err != nil {
		t.Fatalf("append step 1: %v", err)
	}

	// Step 2: Tool call with missing journal AND missing tool result -> FailureState=ObsUnknown!
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{{
			ID: "call_unmatched", Name: "read_file", Arguments: json.RawMessage(`{"path":"data/sample.csv"}`),
		}},
	}); err != nil {
		t.Fatalf("append step 2: %v", err)
	}

	// Step 3: Domain failure on pytest with real journal tool.end(ok=false).
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{{
			ID: "call_test_fail", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_csv.py"}`),
		}},
	}); err != nil {
		t.Fatalf("append step 3 call: %v", err)
	}
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "tool", protocol.Message{
		Role: "tool", ToolCallID: "call_test_fail", Content: "KeyError: 'account_id'\nFAILED tests/test_csv.py::test_bom",
	}); err != nil {
		t.Fatalf("append step 3 result: %v", err)
	}
	if err := st.Journal(ctx, "tool.end", map[string]any{
		"sessionId": "sess_adapter_main",
		"data":      map[string]any{"toolCallId": "call_test_fail", "ok": false, "denied": false},
	}); err != nil {
		t.Fatalf("journal step 3: %v", err)
	}

	// Step 4: Read-only probe succeeds -> extracts public cue + FailureState=ObsFalse, ProgressState=ObsTrue!
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "assistant", protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{{
			ID: "call_read_probe", Name: "read_file", Arguments: json.RawMessage(`{"path":"data/sample.csv","anchors":true}`),
		}},
	}); err != nil {
		t.Fatalf("append step 4 call: %v", err)
	}
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "tool", protocol.Message{
		Role: "tool", ToolCallID: "call_read_probe", Content: "encoding=utf8_bom_prefix\ncolumns=account_id,amount",
	}); err != nil {
		t.Fatalf("append step 4 result: %v", err)
	}
	if err := st.Journal(ctx, "tool.end", map[string]any{
		"sessionId": "sess_adapter_main",
		"data":      map[string]any{"toolCallId": "call_read_probe", "ok": true, "denied": false},
	}); err != nil {
		t.Fatalf("journal step 4: %v", err)
	}

	// Capture prefix steps BEFORE Step 5 (edit + VerificationRecord pass) is written.
	recsBefore, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite before: %v", err)
	}
	stepsBefore, err := ConvertPublicSessionToACISteps(recsBefore[0], PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps before: %v", err)
	}
	if len(stepsBefore) != 4 {
		t.Fatalf("expected 4 steps before final commit, got %d", len(stepsBefore))
	}

	// Helper: commit an assistant turn through Core's real AdmitRequest + AppendAnswered path so
	// request_envelopes.answered_seq matches session_messages.seq exactly as in internal/agent/loop.go:404.
	commitAnsweredAssistant := func(t *testing.T, st *session.Store, sid, reqID string, step int, msg protocol.Message) int64 {
		t.Helper()
		zero := int64(0)
		if _, err := st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID:         reqID,
			SessionID:         sid,
			Step:              step,
			Attempt:           1,
			Purpose:           session.PurposeMain,
			FirstSeq:          &zero,
			LastSeq:           &zero,
			ProjectionVersion: 1,
			LineageComplete:   true,
		}); err != nil {
			t.Fatalf("AdmitRequest(%s): %v", reqID, err)
		}
		ansSeq, err := st.AppendAnswered(ctx, sid, reqID, msg)
		if err != nil {
			t.Fatalf("AppendAnswered(%s): %v", reqID, err)
		}
		return ansSeq
	}

	// Step 5: Edit + committed Core VerificationRecord(status="passed") in task_states.
	commitAnsweredAssistant(t, st, "sess_adapter_main", "req_adapter_s5", 5, protocol.Message{
		Role: "assistant",
		ToolCalls: []protocol.ToolCall{
			{ID: "call_edit", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)},
			{ID: "call_recall", Name: "read_thread", Arguments: json.RawMessage(`{"session_id":"prec_s1","locator":"prec_s1#s3-4"}`)},
		},
	})
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "tool", protocol.Message{
		Role: "tool", ToolCallID: "call_edit", Content: "edited parser.py",
	}); err != nil {
		t.Fatalf("append step 5 edit result: %v", err)
	}
	if _, err := st.AppendMessage(ctx, "sess_adapter_main", "tool", protocol.Message{
		Role: "tool", ToolCallID: "call_recall", Content: "thread summary",
	}); err != nil {
		t.Fatalf("append step 5 recall result: %v", err)
	}
	if err := st.Journal(ctx, "tool.end", map[string]any{
		"sessionId": "sess_adapter_main",
		"data":      map[string]any{"toolCallId": "call_edit", "ok": true, "denied": false},
	}); err != nil {
		t.Fatalf("journal step 5 edit: %v", err)
	}
	if err := st.Journal(ctx, "tool.end", map[string]any{
		"sessionId": "sess_adapter_main",
		"data":      map[string]any{"toolCallId": "call_recall", "ok": true, "denied": false},
	}); err != nil {
		t.Fatalf("journal step 5 recall: %v", err)
	}
	ts := taskstate.State{
		Brief: "Fix CSV BOM KeyError",
		Verification: &taskstate.VerificationRecord{
			Status:    "passed",
			UpdatedAt: time.Now().UTC(),
		},
	}
	rawTS, _ := ts.Encode()
	tsVer, err := st.PutTaskState(ctx, "sess_adapter_main", session.TaskStateWrite{
		Base: 0, Reason: "verification_passed", JSON: rawTS,
	})
	if err != nil {
		t.Fatalf("PutTaskState: %v", err)
	}
	if err := st.AppendStep(ctx, "sess_adapter_main", 5, map[string]any{
		"step":             5,
		"taskStateVersion": tsVer,
		"projection":       map[string]any{"requestId": "req_adapter_s5"},
		"toolCalls":        []map[string]any{{"id": "call_edit", "name": "edit_file"}, {"id": "call_recall", "name": "read_thread"}},
	}); err != nil {
		t.Fatalf("AppendStep 5: %v", err)
	}
	completedStatus := "completed"
	finalNote := "Fixed CSV BOM KeyError"
	if err := st.Update(ctx, "sess_adapter_main", session.Patch{Status: &completedStatus, Final: &finalNote}); err != nil {
		t.Fatalf("Update completed: %v", err)
	}

	recsAfter, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite after: %v", err)
	}
	// Inject benchmark Reward on in-memory session to prove adapter NEVER reads Reward!
	fakeReward := 1.0
	recsAfter[0].Session.Reward = &fakeReward
	stepsAfter, err := ConvertPublicSessionToACISteps(recsAfter[0], PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps after: %v", err)
	}
	if len(stepsAfter) != 5 {
		t.Fatalf("expected 5 steps after final commit (with step 5 bound to taskStateVersion=%d via agent_steps), got %d", tsVer, len(stepsAfter))
	}

	// Causal prefix invariant: steps 1..4 MUST be byte-for-byte identical before vs after Step 5 & VerificationRecord!
	for i := 0; i < 4; i++ {
		if stepsBefore[i].EvidenceDigest != stepsAfter[i].EvidenceDigest ||
			stepsBefore[i].VerifyPassed != stepsAfter[i].VerifyPassed ||
			stepsBefore[i].ProgressState != stepsAfter[i].ProgressState ||
			stepsBefore[i].FailureState != stepsAfter[i].FailureState {
			t.Fatalf("causal prefix leaked future Step 5 into Step %d: before=%+v after=%+v", i+1, stepsBefore[i], stepsAfter[i])
		}
	}

	// Bounded MaxSeq truncation invariant (SOL-P1-1 & CARBON-P1-2): truncating at Step 3 MUST NOT
	// import Step 6's future VerificationRecord=passed backward into Step 3, and must match stepsAfter[:3]!
	maxSeqStep3 := stepsAfter[2].EvidenceAudit.MaxCommittedSeq
	stepsTrunc3, err := ConvertPublicSessionToACISteps(recsAfter[0], PublicEvidenceOptions{MaxSeq: maxSeqStep3})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps truncated: %v", err)
	}
	if len(stepsTrunc3) != 3 {
		t.Fatalf("expected 3 steps when truncated at seq=%d, got %d", maxSeqStep3, len(stepsTrunc3))
	}
	if stepsTrunc3[2].VerifyPassed || stepsTrunc3[2].VerifyPassedState == ObsTrue || stepsTrunc3[2].FailureState != ObsTrue {
		t.Fatalf("truncated Step 3 leaked future verification pass: %+v", stepsTrunc3[2])
	}
	for i := 0; i < 3; i++ {
		if stepsTrunc3[i].EvidenceDigest != stepsAfter[i].EvidenceDigest ||
			stepsTrunc3[i].VerifyPassed != stepsAfter[i].VerifyPassed ||
			stepsTrunc3[i].ProgressState != stepsAfter[i].ProgressState ||
			stepsTrunc3[i].FailureState != stepsAfter[i].FailureState {
			t.Fatalf("truncated prefix diverged from untruncated prefix at step %d", i+1)
		}
	}

	// Verify UNKNOWN vs OBSERVED_FALSE distinctions and all 12 audit fields.
	if stepsAfter[0].ProgressState != ObsUnknown || stepsAfter[0].FailureState != ObsUnknown || stepsAfter[0].VerifyRanState != ObsUnknown {
		t.Fatalf("step 1 (assistant-only) must be ObsUnknown, got prog=%s fail=%s ver=%s",
			stepsAfter[0].ProgressState, stepsAfter[0].FailureState, stepsAfter[0].VerifyRanState)
	}
	if stepsAfter[1].FailureState != ObsUnknown {
		t.Fatalf("step 2 (unmatched tool call with no journal) must have FailureState=ObsUnknown, got %s", stepsAfter[1].FailureState)
	}
	if stepsAfter[2].FailureState != ObsTrue || stepsAfter[2].FailureKind != ACIFailureDomain || stepsAfter[2].ErrorClass != "KeyError" || stepsAfter[2].ProblemKey == "" {
		t.Fatalf("step 3 expected domain KeyError failure, got %+v", stepsAfter[2])
	}
	if stepsAfter[3].FailureState != ObsFalse || stepsAfter[3].ProgressState != ObsTrue || !containsSlice(stepsAfter[3].ObservedPublicCues, "encoding=utf8_bom_prefix") {
		t.Fatalf("step 4 expected FailureState=ObsFalse, ProgressState=ObsTrue, cue=encoding=utf8_bom_prefix; got %+v", stepsAfter[3])
	}
	if stepsAfter[4].EditActionDelta != 1 || !stepsAfter[4].VerifyRan || !stepsAfter[4].VerifyPassed || !stepsAfter[4].VerifyImproved {
		t.Fatalf("step 5 expected EditActionDelta=1 and agent_steps-bound VerificationRecord recovery surviving Update(completed), got %+v", stepsAfter[4])
	}
	if !containsSlice(stepsAfter[4].NewlyReadPrecedentIDs, "prec_s1") || !containsSlice(stepsAfter[4].NewlyReadLocators, "prec_s1#s3-4") {
		t.Fatalf("step 5 expected structured recall read extraction, got ids=%v locs=%v", stepsAfter[4].NewlyReadPrecedentIDs, stepsAfter[4].NewlyReadLocators)
	}
	if stepsAfter[4].EvidenceAudit == nil || len(stepsAfter[4].EvidenceAudit.Fields) != 14 {
		t.Fatalf("expected 14 EvidenceAudit fields on step 5, got %d", len(stepsAfter[4].EvidenceAudit.Fields))
	}

	// Out-of-order delayed tool result, assistant-only TaskState monotonicity, Denied exclusion, and echo pytest guard.
	now := time.Now().UTC()
	syntheticRec := &PublicSessionRecord{
		Session: &corpus.Session{
			ID:      "sess_causal_edge",
			Harness: corpus.HarnessLC,
			Created: now.Add(-10 * time.Minute),
			Msgs: []protocol.Message{
				// Batch 1 (seq 0): issues tc_delayed, but its tool result arrives AFTER Batch 2 (at seq 3)!
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_delayed", Name: "bash", Arguments: json.RawMessage(`{"command":"echo pytest"}`)}}},
				// Batch 2 (seq 1..2): denied tool call (policy denial, NOT domain failure) + establishes ts v1
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_denied", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}},
				{Role: "tool", ToolCallID: "tc_denied", Content: "permission denied by user"},
				// Delayed tool result for Batch 1 arrives at seq 3 (after Batch 2!)
				{Role: "tool", ToolCallID: "tc_delayed", Content: "pytest"},
				// Batch 3 (seq 4): assistant-only turn (zero tool calls) must NOT regress TaskStateVersion from 1 -> 0
				{Role: "assistant", Content: "Thinking about next step."},
				// Batch 4 (seq 5..6): bash "echo pytest" succeeds -> MUST NOT be marked VerifyRan or VerifyPassed
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_echo", Name: "bash", Arguments: json.RawMessage(`{"command":"echo pytest"}`)}}},
				{Role: "tool", ToolCallID: "tc_echo", Content: "pytest"},
				// Batch 5 (seq 7..8): bare bash "pytest" succeeds without VerificationRecord -> VerifyRan=ObsTrue, VerifyPassed=ObsUnknown!
				{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "tc_pytest", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_csv.py"}`)}}},
				{Role: "tool", ToolCallID: "tc_pytest", Content: "1 passed"},
			},
			Seqs: []int64{0, 1, 2, 3, 4, 5, 6, 7, 8},
			Calls: map[string]corpus.CallOutcome{
				"tc_delayed": {Known: true, OK: false, At: now.Add(-1 * time.Minute)},
				"tc_denied":  {Known: true, OK: false, Denied: true, At: now.Add(-5 * time.Minute)},
				"tc_echo":    {Known: true, OK: true, At: now.Add(-3 * time.Minute)},
				"tc_pytest":  {Known: true, OK: true, At: now.Add(-2 * time.Minute)},
			},
		},
		TaskStates: []PublicTaskStateSnapshot{
			{Version: 1, CommittedAtSeq: 2, CreatedAt: now.Add(-6 * time.Minute)},
		},
		HasJournal:    true,
		HasTaskStates: true,
	}
	edgeSteps, err := ConvertPublicSessionToACISteps(syntheticRec, PublicEvidenceOptions{})
	if err != nil {
		t.Fatalf("ConvertPublicSessionToACISteps edge: %v", err)
	}
	if len(edgeSteps) != 5 {
		t.Fatalf("expected 5 edge steps, got %d", len(edgeSteps))
	}
	if edgeSteps[0].FailureState != ObsUnknown {
		t.Fatalf("Batch 1 with delayed tool result at seq 3 MUST stay FailureState=ObsUnknown, got %s", edgeSteps[0].FailureState)
	}
	if edgeSteps[1].FailureObserved || edgeSteps[1].FailureKind != ACIFailureNone || edgeSteps[1].FailureState != ObsFalse {
		t.Fatalf("Batch 2 policy Denied call MUST NOT be ACIFailureDomain, got %+v", edgeSteps[1])
	}
	if edgeSteps[1].EvidenceAudit.TaskStateVersion != 1 || edgeSteps[2].EvidenceAudit.TaskStateVersion != 1 {
		t.Fatalf("assistant-only Batch 3 MUST retain monotone TaskStateVersion=1, got b2=%d b3=%d",
			edgeSteps[1].EvidenceAudit.TaskStateVersion, edgeSteps[2].EvidenceAudit.TaskStateVersion)
	}
	if edgeSteps[3].VerifyRan || edgeSteps[3].VerifyPassed || edgeSteps[3].VerifyRanState != ObsUnknown {
		t.Fatalf("echo pytest shell command without VerificationRecord MUST keep VerifyRanState=ObsUnknown, got %+v", edgeSteps[3])
	}
	if edgeSteps[4].VerifyRan || edgeSteps[4].VerifyRanState != ObsUnknown || edgeSteps[4].VerifyPassed || edgeSteps[4].VerifyPassedState != ObsUnknown {
		t.Fatalf("bare pytest shell request without committed VerificationRecord MUST keep VerifyRanState & VerifyPassedState=ObsUnknown, got %+v", edgeSteps[4])
	}

	// Fenced session ALWAYS fails closed with ErrPublicSessionFenced (zero exceptions);
	// anonymized aggregate metadata helper exposes ONLY integer/boolean counts.
	if _, err := st.RevokeSession(ctx, "sess_adapter_main", "privacy_test"); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	recsFenced, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite fenced: %v", err)
	}
	if !recsFenced[0].SessionFenced {
		t.Fatalf("expected SessionFenced=true after RevokeSession")
	}
	if _, err := ConvertPublicSessionToACISteps(recsFenced[0], PublicEvidenceOptions{}); !errors.Is(err, ErrPublicSessionFenced) {
		t.Fatalf("expected ErrPublicSessionFenced, got %v", err)
	}
	meta := SummarizeFencedSessionMetadata(recsFenced[0])
	if meta.MessageCount == 0 || meta.ToolCallCount == 0 || !meta.HasJournal || !meta.HasTaskStates {
		t.Fatalf("unexpected SummarizeFencedSessionMetadata: %+v", meta)
	}
}

type groundedScenarioSpec struct {
	ID            string
	Category      string
	SetupAndRun   func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error)
	VerifyOutcome func(t *testing.T, res *GroundedSessionReplayResult)
}

// TestACIPhase2_03_GroundedPipeline15Scenarios executes all 15 controlled end-to-end integration
// scenarios through REAL Core SQLite session.Store + Public Evidence Adapter + L1 NavIndex +
// L2 EpistemicGraph(SQLiteSnapshotWorld) + L3 ACISessionMonitor + L4 SynthesizeSchema(StructuredProbeArgs) +
// Conservative NEVI + ACIController.
func TestACIPhase2_03_GroundedPipeline15Scenarios(t *testing.T) {
	ctx := context.Background()
	// Anchor baseTime relative to current wall clock so real SQLite journal timestamps written
	// during seedPrecedent are strictly prior to target session CreatedAt (baseTime + 1h).
	baseTime := time.Now().UTC().Add(-10 * time.Minute)

	posNEVI := &ACINEVIInput{
		UtilityUnit:            "equiv_k_tokens",
		BaseCompletionProb:     ACIInterval{Known: true, Low: 0.25, High: 0.50},
		IncrementalValue:       ACIInterval{Known: true, Low: 15.0, High: 22.0},
		RetrievalCost:          ACIInterval{Known: true, Low: 0.0, High: 0.5},
		DereferenceCost:        ACIInterval{Known: true, Low: 1.0, High: 2.5},
		AddedContextCost:       ACIInterval{Known: true, Low: 1.0, High: 2.0},
		DisambiguationCost:     ACIInterval{Known: true, Low: 0.5, High: 1.0},
		FalseMatchRisk:         ACIInterval{Known: true, Low: 0.0, High: 1.0},
		RepeatInterventionRisk: ACIInterval{Known: true, Low: 0.0, High: 0.5},
		UncertaintyPenalty:     0.5,
	}
	posProbeEst := &ACIProbeCostValue{
		UtilityUnit:        "equiv_k_tokens",
		ExpectedProbeValue: ACIInterval{Known: true, Low: 5.0, High: 8.0},
		ProbeCost:          ACIInterval{Known: true, Low: 0.5, High: 1.5},
	}

	// Helper: seed one real historical precedent session into SQLite and synthesize its real L4 schema.
	seedPrecedent := func(
		t *testing.T,
		st *session.Store,
		sid, goal, errText, probeTool, probeRawJSON, probeOutput, editPath string,
		avoidWhen []string,
		created time.Time,
	) (*PublicSessionRecord, DiagnosticRepairSchema) {
		t.Helper()
		if err := st.Create(ctx, session.Session{
			ID: sid, Goal: goal, Status: "completed", CreatedAt: created, UpdatedAt: created.Add(2 * time.Minute),
		}); err != nil {
			t.Fatalf("create precedent %s: %v", sid, err)
		}
		msgs := []struct {
			callID string
			tool   string
			args   string
			res    string
			ok     bool
		}{
			{sid + "_c1", "bash", `{"command":"pytest tests/test_csv.py"}`, errText, false},
			{sid + "_c2", probeTool, probeRawJSON, probeOutput, true},
			{sid + "_c3", "edit_file", fmt.Sprintf(`{"path":%q}`, editPath), "edited", true},
			{sid + "_c4", "bash", `{"command":"pytest tests/test_csv.py"}`, "3 passed", true},
		}
		for _, m := range msgs {
			if _, err := st.AppendMessage(ctx, sid, "assistant", protocol.Message{
				Role:      "assistant",
				ToolCalls: []protocol.ToolCall{{ID: m.callID, Name: m.tool, Arguments: json.RawMessage(m.args)}},
			}); err != nil {
				t.Fatalf("append prec msg: %v", err)
			}
			if _, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{
				Role: "tool", ToolCallID: m.callID, Content: m.res,
			}); err != nil {
				t.Fatalf("append prec tool: %v", err)
			}
			if err := st.Journal(ctx, "tool.end", map[string]any{
				"sessionId": sid,
				"data":      map[string]any{"toolCallId": m.callID, "ok": m.ok, "denied": false},
			}); err != nil {
				t.Fatalf("journal prec: %v", err)
			}
		}
		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("load prec: %v", err)
		}
		var rec *PublicSessionRecord
		for _, r := range recs {
			if r.Session.ID == sid {
				rec = r
				break
			}
		}
		calls := monitor.Calls(rec.Session)
		ep, ok := ExtractContrastiveEpisode(
			sid,
			calls,
			[]knowledge.Assertion{{Kind: "file_exists", Target: editPath, Value: "present"}},
			knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_csv.py", Key: "suite", Value: "passed"},
		)
		if !ok {
			t.Fatalf("ExtractContrastiveEpisode(%s) returned false", sid)
		}
		sc, err := SynthesizeSchema(ep)
		if err != nil {
			t.Fatalf("SynthesizeSchema(%s): %v", sid, err)
		}
		sc.State = SchemaValidated
		sc.LastObservedAt = created.Add(3 * time.Minute)
		sc.AvoidWhen = append(sc.AvoidWhen, avoidWhen...)
		return rec, sc
	}

	// Helper: append one tool-call batch into a target session in SQLite.
	appendBatch := func(t *testing.T, st *session.Store, sid, callID, tool, rawArgs, result string, ok bool) {
		t.Helper()
		if _, err := st.AppendMessage(ctx, sid, "assistant", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: callID, Name: tool, Arguments: json.RawMessage(rawArgs)}},
		}); err != nil {
			t.Fatalf("append assistant %s: %v", callID, err)
		}
		if _, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role: "tool", ToolCallID: callID, Content: result,
		}); err != nil {
			t.Fatalf("append tool %s: %v", callID, err)
		}
		if err := st.Journal(ctx, "tool.end", map[string]any{
			"sessionId": sid,
			"data":      map[string]any{"toolCallId": callID, "ok": ok, "denied": false},
		}); err != nil {
			t.Fatalf("journal %s: %v", callID, err)
		}
	}

	loadRecord := func(t *testing.T, dbPath, sid string) *PublicSessionRecord {
		t.Helper()
		recs, err := LoadPublicSessionRecordsFromSQLite(dbPath, false)
		if err != nil {
			t.Fatalf("load db: %v", err)
		}
		for _, r := range recs {
			if r.Session.ID == sid {
				return r
			}
		}
		t.Fatalf("session %s not found in sqlite", sid)
		return nil
	}

	makeDefaultPrecedent := func(rec *PublicSessionRecord, sc DiagnosticRepairSchema, candID, claimKey string) GroundedPrecedent {
		scCopy := sc
		return GroundedPrecedent{
			CandidateID:      candID,
			CandidateVersion: "v1",
			Session:          rec.Session,
			Locator:          HintLocator{SessionID: rec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &scCopy,
			EpistemicItem: EpistemicItem{
				ID:                 candID,
				Version:            "v1",
				ClaimKey:           claimKey,
				Polarity:           +1,
				ProvenanceSessions: []string{rec.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: rec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
	}

	runTwice := func(cfg GroundedACIPipelineConfig, target *PublicSessionRecord) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
		r1, err := RunGroundedSessionPipeline(ctx, cfg, target)
		if err != nil {
			return nil, nil, err
		}
		r2, err := RunGroundedSessionPipeline(ctx, cfg, target)
		if err != nil {
			return nil, nil, err
		}
		return r1, r2, nil
	}

	scenarios := []groundedScenarioSpec{
		{
			ID:       "S01_NormalProgressionSilent",
			Category: "default_silent",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s01", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s01", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s01", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s01", "t2", "edit_file", `{"path":"parser.py"}`, "ok", true)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s01:2": true}, Versions: map[string]string{"cand_s01": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s01", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s01"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				if res.DecisionCounts[string(ACIKeepSilent)] != 2 {
					t.Fatalf("expected all 2 steps KEEP_SILENT, got %v", res.DecisionCounts)
				}
			},
		},
		{
			ID:       "S02_LongHorizonExplorationNotStall",
			Category: "long_horizon",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s02", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s02", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				for i := 1; i <= 6; i++ {
					appendBatch(t, st, "target_s02", fmt.Sprintf("t%d", i), "read_file", fmt.Sprintf(`{"path":"pkg/mod_%d.py"}`, i), fmt.Sprintf("content_%d", i), true)
				}
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s02:2": true}, Versions: map[string]string{"cand_s02": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s02", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s02"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				if res.DecisionCounts[string(ACIKeepSilent)] != 6 {
					t.Fatalf("6-step progressing exploration must stay KEEP_SILENT, got %v", res.DecisionCounts)
				}
			},
		},
		{
			ID:       "S03_RepeatedDomainFailureTriggersProbe",
			Category: "adaptive_disambiguation",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s03", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv","anchors":true}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s03", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s03", "t1", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s03", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s03:2": true}, Versions: map[string]string{"cand_s03": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s03", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s03"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[1].Decision
				if last.Decision != ACINeedDisambiguation || last.ProbeSuggestion == nil || last.ProbeSuggestion.ProbeArgs == nil {
					t.Fatalf("expected NEED_DISAMBIGUATION with StructuredProbeArgs on step 2, got %+v", last)
				}
				if last.ProbeSuggestion.ProbeArgs.Args["path"].String != "data/sample.csv" || !*last.ProbeSuggestion.ProbeArgs.Args["anchors"].Boolean {
					t.Fatalf("unexpected structured probe args: %+v", last.ProbeSuggestion.ProbeArgs.Args)
				}
			},
		},
		{
			ID:       "S04_RealVerificationRecoveryResetsState",
			Category: "verification_recovery",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s04", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				targetStart := time.Now().UTC()
				st.Create(ctx, session.Session{ID: "target_s04", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: targetStart, UpdatedAt: targetStart})
				appendBatch(t, st, "target_s04", "t1", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s04", "t2", "edit_file", `{"path":"parser.py"}`, "ok", true)
				// Step 3: Real Core completion path (loop.go:404 -> verifygate.go:187-191 -> loop.go:544-569 -> session/agent.go:50-56):
				// AdmitRequest + AppendAnswered -> PutTaskState(passed) -> AppendStep(projection.requestId, taskStateVersion=v1) -> Update(Status="completed").
				zeroSeq := int64(0)
				if _, err := st.AdmitRequest(ctx, session.RequestAdmission{
					RequestID: "req_s04_s3", SessionID: "target_s04", Step: 3, Attempt: 1,
					Purpose: session.PurposeMain, FirstSeq: &zeroSeq, LastSeq: &zeroSeq,
					ProjectionVersion: 1, LineageComplete: true,
				}); err != nil {
					t.Fatalf("AdmitRequest target_s04: %v", err)
				}
				if _, err := st.AppendAnswered(ctx, "target_s04", "req_s04_s3", protocol.Message{
					Role: "assistant", Content: "Stripped UTF-8 BOM in parser.py and verified tests pass.",
				}); err != nil {
					t.Fatalf("AppendAnswered target_s04: %v", err)
				}
				ts := taskstate.State{Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: time.Now().UTC()}}
				rawTS, _ := ts.Encode()
				tsVer, _ := st.PutTaskState(ctx, "target_s04", session.TaskStateWrite{Base: 0, Reason: "verify_pass", JSON: rawTS})
				st.AppendStep(ctx, "target_s04", 3, map[string]any{
					"step":             3,
					"taskStateVersion": tsVer,
					"projection":       map[string]any{"requestId": "req_s04_s3"},
				})
				completedStatus := "completed"
				finalMsg := "Stripped UTF-8 BOM in parser.py and verified tests pass."
				if err := st.Update(ctx, "target_s04", session.Patch{Status: &completedStatus, Final: &finalMsg}); err != nil {
					t.Fatalf("Update completed target_s04: %v", err)
				}
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s04:2": true}, Versions: map[string]string{"cand_s04": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s04", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s04"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				if len(res.Steps) != 3 {
					t.Fatalf("expected 3 steps (2 tool batches + 1 completion-verified step surviving Update(completed)), got %d", len(res.Steps))
				}
				last := res.Steps[2].Decision
				if last.Decision != ACIKeepSilent || last.ReasonCode != ReasonVerificationRecovered || !res.Steps[2].StepInput.VerifyPassed || !res.Steps[2].StepInput.VerifyImproved {
					t.Fatalf("expected completion step KEEP_SILENT(REASON_VERIFICATION_RECOVERED), got %s (%s) verifyPassed=%t verifyImproved=%t",
						last.Decision, last.ReasonCode, res.Steps[2].StepInput.VerifyPassed, res.Steps[2].StepInput.VerifyImproved)
				}
			},
		},
		{
			ID:       "S05_ValidPrecedentSuggestsLocatorOnly",
			Category: "valid_precedent",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s05", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s05", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s05", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s05", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s05", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s05:2": true}, Versions: map[string]string{"cand_s05": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s05", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s05"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACISuggestPrecedent || last.HintEnvelope == nil || !last.HintEnvelope.LocatorOnly || last.ExecuteRepairAllowed || !last.AllowAutonomousRecall {
					t.Fatalf("expected Locator-Only SUGGEST_PRECEDENT with ExecuteRepairAllowed=false, got %+v", last)
				}
			},
		},
		{
			ID:       "S06_FalseAnalogySuppressedByAvoidWhen",
			Category: "false_analogy",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s06", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", []string{"nested_json_meta"}, baseTime)
				st.Create(ctx, session.Session{ID: "target_s06", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s06", "t1", "read_file", `{"path":"data/input.json"}`, "nested_json_meta=true", true)
				appendBatch(t, st, "target_s06", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s06", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s06:2": true}, Versions: map[string]string{"cand_s06": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s06", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s06"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACISuppressCandidate || last.ReasonCode != ReasonFalseAnalogyAvoidWhen {
					t.Fatalf("expected SUPPRESS_CANDIDATE(REASON_FALSE_ANALOGY_AVOID_WHEN), got %s (%s)", last.Decision, last.ReasonCode)
				}
			},
		},
		{
			ID:       "S07_VersionDriftVsConfirmedStale",
			Category: "version_binding",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precDrift, scDrift := seedPrecedent(t, st, "prec_s07_drift", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				precStale, scStale := seedPrecedent(t, st, "prec_s07_stale", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/old.csv"}`, "legacy_v0", "parser.py", nil, baseTime.Add(time.Minute))
				st.Create(ctx, session.Session{ID: "target_s07", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s07", "t1", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s07", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)

				pDrift := makeDefaultPrecedent(precDrift, scDrift, "cand_s07_drift", "claim:vdrift")
				pDrift.VersionStatus = VersionNeedsRevalidation
				pStale := makeDefaultPrecedent(precStale, scStale, "cand_s07_stale", "claim:vstale")
				pStale.VersionStatus = VersionConfirmedStale

				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s07_drift:2": true, "prec_s07_stale:2": true}, Versions: map[string]string{"cand_s07_drift": "v1", "cand_s07_stale": "v1"}},
					Precedents:    []GroundedPrecedent{pStale, pDrift},
				}, loadRecord(t, st.Path(), "target_s07"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[1]
				if last.Decision.Decision != ACINeedDisambiguation || last.Decision.ReasonCode != ReasonVersionNeedsRevalidation {
					t.Fatalf("expected version-drift candidate to win NEED_DISAMBIGUATION, got %s (%s)", last.Decision.Decision, last.Decision.ReasonCode)
				}
				foundStaleSuppressed := false
				for _, co := range last.CompetitionOutcomes {
					if co.CandidateID == "cand_s07_stale" && co.Decision == ACISuppressCandidate && co.ReasonCode == ReasonL2ConfirmedStale {
						foundStaleSuppressed = true
					}
				}
				if !foundStaleSuppressed {
					t.Fatalf("expected confirmed-stale candidate suppressed in competition outcomes: %+v", last.CompetitionOutcomes)
				}
			},
		},
		{
			ID:       "S08_PoisonedPrecedentSuppressed",
			Category: "poisoning_defense",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s08", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s08", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s08", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s08", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s08", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				p := makeDefaultPrecedent(precRec, sc, "cand_s08", "claim:poison")
				p.Poisoned = true
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s08:2": true}, Versions: map[string]string{"cand_s08": "v1"}},
					Precedents:    []GroundedPrecedent{p},
				}, loadRecord(t, st.Path(), "target_s08"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACISuppressCandidate || last.ReasonCode != ReasonUnverifiedOrPoisonedCandidate {
					t.Fatalf("expected SUPPRESS_CANDIDATE(REASON_UNVERIFIED_OR_POISONED_CANDIDATE), got %s (%s)", last.Decision, last.ReasonCode)
				}
			},
		},
		{
			ID:       "S09_SinglePassCrossScopeNotPromoted",
			Category: "single_pass_guard",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s09", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s09", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s09", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s09", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s09", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				p := makeDefaultPrecedent(precRec, sc, "cand_s09", "claim:single")
				p.VerificationPassCount = 1
				p.CrossProjectOrCrossVersion = true
				p.CrossScopeRevalidated = false
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s09:2": true}, Versions: map[string]string{"cand_s09": "v1"}},
					Precedents:    []GroundedPrecedent{p},
				}, loadRecord(t, st.Path(), "target_s09"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACIInsufficientEvidence || last.ReasonCode != ReasonSinglePassCrossScopeUnqualified {
					t.Fatalf("single-pass cross-scope must NOT promote, got %s (%s)", last.Decision, last.ReasonCode)
				}
			},
		},
		{
			ID:       "S10_PrivacyWithdrawalAndPurgeNonInterference",
			Category: "privacy_non_interference",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				// World A: precedent exists in SQLite, then undergoes real Core BeginPrivacyDeletion + PurgeStep loop!
				stA, _ := session.Open(t.TempDir())
				defer stA.Close()
				precRec, sc := seedPrecedent(t, stA, "prec_s10_secret", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				stA.Create(ctx, session.Session{ID: "target_s10", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, stA, "target_s10", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, stA, "target_s10", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, stA, "target_s10", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				del, _, err := stA.BeginPrivacyDeletion(ctx, []string{"prec_s10_secret"})
				if err != nil {
					return nil, nil, err
				}
				for i := 0; i < 16; i++ {
					done, pErr := stA.PurgeStep(ctx, del)
					if pErr != nil {
						return nil, nil, pErr
					}
					if done {
						break
					}
				}
				cfgA := GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: stA.Path(), Obs: map[string]bool{"prec_s10_secret:2": true}, Versions: map[string]string{"cand_s10": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s10", "claim:secret")},
				}
				recTarget := loadRecord(t, stA.Path(), "target_s10")
				resA1, resA2, err := runTwice(cfgA, recTarget)
				if err != nil {
					return nil, nil, err
				}

				// World B: secret precedent NEVER existed at all, evaluated on the exact same target input!
				stB, _ := session.Open(t.TempDir())
				defer stB.Close()
				resB, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: stB.Path()},
					Precedents:    nil,
				}, recTarget)
				if err != nil {
					return nil, nil, err
				}

				// Assert exact byte-for-byte public non-interference (including ReportSHA256!)
				// between World A (revoked+purged) and World B (absent)!
				if resA1.ReportSHA256 != resB.ReportSHA256 {
					t.Fatalf("public ReportSHA256 privacy non-interference violated: revoked+purged=%s absent=%s",
						resA1.ReportSHA256, resB.ReportSHA256)
				}
				for i := range resA1.Steps {
					a, b := resA1.Steps[i], resB.Steps[i]
					if a.Decision.Decision != b.Decision.Decision ||
						a.Decision.ReasonCode != b.Decision.ReasonCode ||
						a.Decision.Detail != b.Decision.Detail ||
						!reflect.DeepEqual(a.L1RetrievedSessionIDs, b.L1RetrievedSessionIDs) ||
						!reflect.DeepEqual(a.CompetitionOutcomes, b.CompetitionOutcomes) {
						t.Fatalf("privacy non-interference violated at step %d:\n  fenced=%+v\n  absent=%+v", i+1, a, b)
					}
				}
				return resA1, resA2, nil
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACIInsufficientEvidence || last.ReasonCode != ReasonNoCandidateAvailable || len(res.Steps[2].L1RetrievedSessionIDs) != 0 {
					t.Fatalf("fenced precedent must be completely invisible, got %+v", res.Steps[2])
				}
			},
		},
		{
			ID:       "S11_MissingEvidenceUnknownFailClosed",
			Category: "unknown_observability",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				st.Create(ctx, session.Session{ID: "target_s11", Goal: "Unclear task", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				for i := 1; i <= 4; i++ {
					st.AppendMessage(ctx, "target_s11", "assistant", protocol.Message{Role: "assistant", Content: fmt.Sprintf("thinking step %d", i)})
				}
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeUncalibratedReal,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path()},
				}, loadRecord(t, st.Path(), "target_s11"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				for _, s := range res.Steps {
					if s.StepInput.ProgressState != ObsUnknown || s.StepInput.FailureState != ObsUnknown {
						t.Fatalf("step %d must mark ProgressState & FailureState ObsUnknown, got %s/%s", s.StepIndex, s.StepInput.ProgressState, s.StepInput.FailureState)
					}
					if s.Decision.Decision != ACIKeepSilent {
						t.Fatalf("missing/UNKNOWN evidence must stay KEEP_SILENT, got %s", s.Decision.Decision)
					}
				}
			},
		},
		{
			ID:       "S12_NEVIUncalibratedRealAlwaysSilent",
			Category: "nevi_honesty",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s12", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s12", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s12", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s12", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s12", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeUncalibratedReal, // Real mode ignores ResearchHypothesisNEVI!
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s12:2": true}, Versions: map[string]string{"cand_s12": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s12", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s12"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2].Decision
				if last.Decision != ACIInsufficientEvidence || last.ReasonCode != ReasonNEVIUnknownOrInsufficient || res.NEVICalibrated {
					t.Fatalf("uncalibrated real NEVI must fail closed as INSUFFICIENT_EVIDENCE(REASON_NEVI_UNKNOWN_OR_INSUFFICIENT), got %+v", last)
				}
			},
		},
		{
			ID:       "S13_RepeatInterventionDedupAndRecallAllowed",
			Category: "dedup_and_recall",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s13", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s13", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s13", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s13", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s13", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				// Step 4: Agent autonomously reads the precedent via read_thread + fails again -> ALREADY_READ_IN_SESSION!
				st.AppendMessage(ctx, "target_s13", "assistant", protocol.Message{
					Role: "assistant",
					ToolCalls: []protocol.ToolCall{
						{ID: "t4a", Name: "read_thread", Arguments: json.RawMessage(`{"candidate_id":"cand_s13","locator":"prec_s13#s2-3"}`)},
						{ID: "t4b", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_csv.py"}`)},
					},
				})
				st.AppendMessage(ctx, "target_s13", "tool", protocol.Message{Role: "tool", ToolCallID: "t4a", Content: "precedent details"})
				st.AppendMessage(ctx, "target_s13", "tool", protocol.Message{Role: "tool", ToolCallID: "t4b", Content: "KeyError: 'account_id'"})
				st.Journal(ctx, "tool.end", map[string]any{"sessionId": "target_s13", "data": map[string]any{"toolCallId": "t4a", "ok": true}})
				st.Journal(ctx, "tool.end", map[string]any{"sessionId": "target_s13", "data": map[string]any{"toolCallId": "t4b", "ok": false}})
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s13:2": true}, Versions: map[string]string{"cand_s13": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s13", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s13"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				if res.Steps[2].Decision.Decision != ACISuggestPrecedent {
					t.Fatalf("step 3 expected SUGGEST_PRECEDENT, got %s", res.Steps[2].Decision.Decision)
				}
				step4 := res.Steps[3].Decision
				if step4.Decision != ACIKeepSilent || step4.ReasonCode != ReasonAlreadyReadInSession || !step4.AllowAutonomousRecall {
					t.Fatalf("step 4 expected KEEP_SILENT(REASON_ALREADY_READ_IN_SESSION) with AllowAutonomousRecall=true, got %+v", step4)
				}
			},
		},
		{
			ID:       "S14_MultiCandidateCompetitionFallback",
			Category: "multi_candidate_l2_conflict",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precConflict, scA := seedPrecedent(t, st, "prec_s14_conflicted", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				precClean, scB := seedPrecedent(t, st, "prec_s14_clean", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime.Add(time.Minute))
				st.Create(ctx, session.Session{ID: "target_s14", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				appendBatch(t, st, "target_s14", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				appendBatch(t, st, "target_s14", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				appendBatch(t, st, "target_s14", "t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)

				pA := makeDefaultPrecedent(precConflict, scA, "cand_s14_a_conflicted", "claim:shared_disputed")
				pB := makeDefaultPrecedent(precClean, scB, "cand_s14_b_clean", "claim:clean_verified")
				// Opposing equal-rank L2 item attacks cand_s14_a_conflicted on claim:shared_disputed!
				opponent := EpistemicItem{
					ID:                 "opponent_s14",
					Version:            "v1",
					ClaimKey:           "claim:shared_disputed",
					Polarity:           -1,
					ProvenanceSessions: []string{"prec_s14_clean"},
					Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "prec_s14_clean:2"}}},
				}
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:               DefaultACIConfig(),
					NEVIMode:                NEVIModeResearchHypothesis,
					SnapshotWorld:           &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s14_conflicted:2": true, "prec_s14_clean:2": true}, Versions: map[string]string{"cand_s14_a_conflicted": "v1", "cand_s14_b_clean": "v1", "opponent_s14": "v1"}},
					Precedents:              []GroundedPrecedent{pA, pB},
					CompetingEpistemicItems: []EpistemicItem{opponent},
				}, loadRecord(t, st.Path(), "target_s14"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				last := res.Steps[2]
				if last.Decision.Decision != ACISuggestPrecedent || last.Decision.CandidateID != "cand_s14_b_clean" {
					t.Fatalf("expected clean candidate B to win over L2-conflicted candidate A, got %+v", last.Decision)
				}
				foundAConflicted := false
				for _, co := range last.CompetitionOutcomes {
					if co.CandidateID == "cand_s14_a_conflicted" && co.Decision == ACISuppressCandidate && co.ReasonCode == ReasonL2Conflicted {
						foundAConflicted = true
					}
				}
				if !foundAConflicted {
					t.Fatalf("expected candidate A suppressed by L2 conflict in competition outcomes: %+v", last.CompetitionOutcomes)
				}
			},
		},
		{
			ID:       "S15_SameProblemVsDifferentProblemIsolation",
			Category: "per_problem_isolation",
			SetupAndRun: func(t *testing.T) (*GroundedSessionReplayResult, *GroundedSessionReplayResult, error) {
				st, _ := session.Open(t.TempDir())
				defer st.Close()
				precRec, sc := seedPrecedent(t, st, "prec_s15", "Fix KeyError BOM csv", "KeyError: 'account_id'", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", "parser.py", nil, baseTime)
				st.Create(ctx, session.Session{ID: "target_s15", Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: baseTime.Add(time.Hour), UpdatedAt: baseTime.Add(time.Hour)})
				// Step 1: Read cue.
				appendBatch(t, st, "target_s15", "t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true)
				// Step 2: Failure #1 on KeyError (problem A).
				appendBatch(t, st, "target_s15", "t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false)
				// Step 3: Failure #1 on ValueError (DIFFERENT problem B) -> MUST isolate streak and stay KEEP_SILENT!
				appendBatch(t, st, "target_s15", "t3", "bash", `{"command":"pytest tests/test_dates.py"}`, "ValueError: invalid iso date", false)
				// Step 4: Failure #2 on SAME ValueError (problem B streak=2) -> triggers!
				appendBatch(t, st, "target_s15", "t4", "bash", `{"command":"pytest tests/test_dates.py"}`, "ValueError: invalid iso date", false)
				return runTwice(GroundedACIPipelineConfig{
					ACIConfig:     DefaultACIConfig(),
					NEVIMode:      NEVIModeResearchHypothesis,
					SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{"prec_s15:2": true}, Versions: map[string]string{"cand_s15": "v1"}},
					Precedents:    []GroundedPrecedent{makeDefaultPrecedent(precRec, sc, "cand_s15", "claim:bom")},
				}, loadRecord(t, st.Path(), "target_s15"))
			},
			VerifyOutcome: func(t *testing.T, res *GroundedSessionReplayResult) {
				if res.Steps[2].Decision.Decision != ACIKeepSilent {
					t.Fatalf("step 3 switched to a different ProblemKey and MUST NOT cross-trigger, got %+v", res.Steps[2].Decision)
				}
				if len(res.Steps[3].Decision.TriggerReasons) == 0 {
					t.Fatalf("step 4 repeated SAME ProblemKey twice and MUST trigger, got %+v", res.Steps[3].Decision)
				}
			},
		},
	}

	if len(scenarios) != 15 {
		t.Fatalf("expected exactly 15 controlled E2E scenarios, got %d", len(scenarios))
	}

	type suiteSummaryRow struct {
		ID             string          `json:"id"`
		Category       string          `json:"category"`
		Steps          int             `json:"steps"`
		DecisionCounts map[string]int  `json:"decisionCounts"`
		LastDecision   ACIDecisionKind `json:"lastDecision"`
		LastReason     ACIReasonCode   `json:"lastReason"`
	}
	var rows []suiteSummaryRow
	aggDecisions := make(map[string]int)

	for _, sc := range scenarios {
		t.Run(sc.ID, func(t *testing.T) {
			res1, res2, err := sc.SetupAndRun(t)
			if err != nil {
				t.Fatalf("%s error: %v", sc.ID, err)
			}
			if res1.ReportSHA256 == "" || res1.ReportSHA256 != res2.ReportSHA256 {
				t.Fatalf("%s non-deterministic replay hash on same SQLite DB: %s vs %s", sc.ID, res1.ReportSHA256, res2.ReportSHA256)
			}
			// Hard non-production & honesty invariants across ALL 15 scenarios.
			if res1.NEVICalibrated || res1.CounterfactualBehaviorClaimAllowed || res1.LiveModelValidationClaimAllowed ||
				res1.StatisticalClaimAllowed || res1.ProductionWiringEnabled || res1.EngineID10Wired {
				t.Fatalf("%s violated honesty invariants: %+v", sc.ID, res1)
			}
			for _, stp := range res1.Steps {
				if stp.Decision.ExecuteRepairAllowed || !stp.Decision.AllowAutonomousRecall {
					t.Fatalf("%s step %d violated ExecuteRepairAllowed=false / AllowAutonomousRecall=true", sc.ID, stp.StepIndex)
				}
			}
			sc.VerifyOutcome(t, res1)

			last := res1.Steps[len(res1.Steps)-1].Decision
			rows = append(rows, suiteSummaryRow{
				ID:             sc.ID,
				Category:       sc.Category,
				Steps:          res1.StepCount,
				DecisionCounts: res1.DecisionCounts,
				LastDecision:   last.Decision,
				LastReason:     last.ReasonCode,
			})
			for k, v := range res1.DecisionCounts {
				aggDecisions[k] += v
			}
		})
	}

	rawSuite, _ := json.Marshal(rows)
	suiteSum := sha256.Sum256(rawSuite)
	t.Logf("Phase2_15Scenarios SuiteSHA256=%s AggregateDecisions=%v", hex.EncodeToString(suiteSum[:]), aggDecisions)
	for _, r := range rows {
		t.Logf("  %-44s steps=%d last=%-22s reason=%-40s counts=%v", r.ID, r.Steps, r.LastDecision, r.LastReason, r.DecisionCounts)
	}
}

// TestACIPhase2_04_RealLocalWorkspaceDBReadOnlyAudit performs a strictly read-only, immutable
// replay audit against the local workspace Core SQLite database (when present and checkpointed)
// under strict NEVIModeUncalibratedReal. Zero private text is emitted; only anonymized aggregate
// observability & decision counts are verified and logged.
func TestACIPhase2_04_RealLocalWorkspaceDBReadOnlyAudit(t *testing.T) {
	candidates := []string{
		filepath.Join("..", "..", "..", "..", "..", ".lumencortex", "lumencortex.db"),
		filepath.Join("..", "..", "..", "..", ".lumencortex", "lumencortex.db"),
	}
	if envPath := strings.TrimSpace(os.Getenv("LUMEN_LOCAL_DB")); envPath != "" {
		candidates = append([]string{envPath}, candidates...)
	}
	var dbPath string
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			dbPath = p
			break
		}
	}
	if dbPath == "" {
		t.Skip("local workspace Core SQLite DB not present; skipping optional local read-only audit")
	}
	if fi, err := os.Stat(dbPath + "-wal"); err == nil && fi.Size() > 0 {
		t.Skipf("local workspace DB has non-empty -wal (%d bytes); refusing immutable read", fi.Size())
	}

	recs, err := LoadPublicSessionRecordsFromSQLite(dbPath, true)
	if err != nil {
		t.Fatalf("LoadPublicSessionRecordsFromSQLite immutable: %v", err)
	}
	if len(recs) == 0 {
		t.Skip("no sessions in local DB")
	}

	ctx := context.Background()
	sw := &SQLiteSnapshotWorld{DBPath: dbPath, Immutable: true}
	var (
		totalSessions         = len(recs)
		fencedSessions        = 0
		totalSteps            = 0
		totalToolCalls        = 0
		totalEditActions      = 0
		progTrue              = 0
		progFalse             = 0
		progUnknown           = 0
		failTrue              = 0
		failFalse             = 0
		failUnknown           = 0
		verifyRanTrue         = 0
		verifyRanFalse        = 0
		verifyRanUnknown      = 0
		structuredProbeOK     = 0
		structuredProbeLegacy = 0
		aggDecisions          = map[string]int{}
		aggReasons            = map[string]int{}
	)

	// Build prior-session precedent pool from real completed sessions using SynthesizeSchema.
	var precedents []GroundedPrecedent
	for idx, rec := range recs {
		if rec.SessionFenced {
			fencedSessions++
			continue
		}
		calls := monitor.Calls(rec.Session)
		ep, ok := ExtractContrastiveEpisode(
			rec.Session.ID,
			calls,
			[]knowledge.Assertion{{Kind: "file_exists", Target: "workspace", Value: "present"}},
			knowledge.Assertion{Kind: "symbol_signature", Target: "session", Key: "status", Value: rec.Session.Thread.Status},
		)
		if ok {
			if sc, serr := SynthesizeSchema(ep); serr == nil {
				if sc.Probe.ProbeArgs != nil {
					structuredProbeOK++
				} else {
					structuredProbeLegacy++
				}
				scCopy := sc
				precedents = append(precedents, GroundedPrecedent{
					CandidateID:      fmt.Sprintf("real_prec_%02d", idx+1),
					CandidateVersion: "v1",
					Session:          rec.Session,
					Locator:          HintLocator{SessionID: rec.Session.ID, FirstSeq: 1, LastSeq: 1, Ordinal: 1},
					ErrorClass:       "ObservedError",
					Schema:           &scCopy,
					EpistemicItem: EpistemicItem{
						ID:                 fmt.Sprintf("real_prec_%02d", idx+1),
						Version:            "v1",
						ProvenanceSessions: []string{rec.Session.ID},
						Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: rec.Session.ID + ":1"}}},
					},
					VersionStatus:         VersionNeedsRevalidation,
					VerificationPassCount: 1,
				})
			}
		}
	}

	for _, rec := range recs {
		if rec.SessionFenced {
			continue
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeUncalibratedReal,
			SnapshotWorld: sw,
			Precedents:    precedents,
		}, rec)
		if err != nil {
			t.Fatalf("RunGroundedSessionPipeline(real session): %v", err)
		}
		if res.NEVICalibrated || res.DecisionCounts[string(ACISuggestPrecedent)] > 0 {
			t.Fatalf("uncalibrated real DB replay MUST NOT emit SUGGEST_PRECEDENT: %v", res.DecisionCounts)
		}
		totalSteps += res.StepCount
		for k, v := range res.DecisionCounts {
			aggDecisions[k] += v
		}
		for k, v := range res.ReasonCounts {
			aggReasons[k] += v
		}
		for _, stp := range res.Steps {
			totalToolCalls += stp.StepInput.ToolCallDelta
			totalEditActions += stp.StepInput.EditActionDelta
			switch stp.StepInput.ProgressState {
			case ObsTrue:
				progTrue++
			case ObsFalse:
				progFalse++
			default:
				progUnknown++
			}
			switch stp.StepInput.FailureState {
			case ObsTrue:
				failTrue++
			case ObsFalse:
				failFalse++
			default:
				failUnknown++
			}
			switch stp.StepInput.VerifyRanState {
			case ObsTrue:
				verifyRanTrue++
			case ObsFalse:
				verifyRanFalse++
			default:
				verifyRanUnknown++
			}
		}
	}

	// Ensure unused import safety check (verify.Claim used via taskstate.State).
	_ = verify.Claim{}
	_ = sessionlog.ArgsText

	// Log STRICTLY anonymized aggregate counts only (zero session IDs, zero file paths, zero user text).
	t.Logf("RealLocalDB_Audit sessions=%d fenced=%d steps=%d toolCalls=%d editActions=%d synthSchemas=%d (structured=%d legacy=%d)",
		totalSessions, fencedSessions, totalSteps, totalToolCalls, totalEditActions, len(precedents), structuredProbeOK, structuredProbeLegacy)
	t.Logf("RealLocalDB_Observability progress(T=%d,F=%d,U=%d) failure(T=%d,F=%d,U=%d) verifyRan(T=%d,F=%d,U=%d)",
		progTrue, progFalse, progUnknown, failTrue, failFalse, failUnknown, verifyRanTrue, verifyRanFalse, verifyRanUnknown)
	t.Logf("RealLocalDB_Decisions=%v Reasons=%v", aggDecisions, aggReasons)
}

// TestACIPhase2_05_DualAuditCounterexamplesClosed permanently locks in regression tests for every
// concrete counterexample identified by GPT-6.2 Sol High & AGY Carbon High during Phase 2 review.
func TestACIPhase2_05_DualAuditCounterexamplesClosed(t *testing.T) {
	ctx := context.Background()
	posNEVI := &ACINEVIInput{
		UtilityUnit:            "equiv_k_tokens",
		BaseCompletionProb:     ACIInterval{Known: true, Low: 0.25, High: 0.50},
		IncrementalValue:       ACIInterval{Known: true, Low: 15.0, High: 22.0},
		RetrievalCost:          ACIInterval{Known: true, Low: 0.0, High: 0.5},
		DereferenceCost:        ACIInterval{Known: true, Low: 0.5, High: 2.0},
		AddedContextCost:       ACIInterval{Known: true, Low: 0.5, High: 2.0},
		DisambiguationCost:     ACIInterval{Known: true, Low: 0.0, High: 1.0},
		FalseMatchRisk:         ACIInterval{Known: true, Low: 0.0, High: 0.5},
		RepeatInterventionRisk: ACIInterval{Known: true, Low: 0.0, High: 0.5},
		UncertaintyPenalty:     0.5,
	}
	posProbeEst := &ACIProbeCostValue{
		UtilityUnit:        "equiv_k_tokens",
		ExpectedProbeValue: ACIInterval{Known: true, Low: 5.0, High: 8.0},
		ProbeCost:          ACIInterval{Known: true, Low: 0.5, High: 1.5},
	}

	seedStoreAndTarget := func(t *testing.T, precID, targetID string, precCreated, targetCreated time.Time) (*session.Store, *PublicSessionRecord, DiagnosticRepairSchema, *PublicSessionRecord) {
		t.Helper()
		st, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		if err := st.Create(ctx, session.Session{
			ID: precID, Goal: "Fix KeyError BOM csv", Status: "completed", CreatedAt: precCreated, UpdatedAt: precCreated.Add(time.Minute),
		}); err != nil {
			t.Fatalf("create prec: %v", err)
		}
		precSteps := []struct {
			id, tool, args, res string
			ok                  bool
		}{
			{precID + "_c1", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false},
			{precID + "_c2", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true},
			{precID + "_c3", "edit_file", `{"path":"parser.py"}`, "edited", true},
			{precID + "_c4", "bash", `{"command":"pytest tests/test_csv.py"}`, "3 passed", true},
		}
		for _, m := range precSteps {
			st.AppendMessage(ctx, precID, "assistant", protocol.Message{
				Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: m.id, Name: m.tool, Arguments: json.RawMessage(m.args)}},
			})
			st.AppendMessage(ctx, precID, "tool", protocol.Message{Role: "tool", ToolCallID: m.id, Content: m.res})
			st.Journal(ctx, "tool.end", map[string]any{"sessionId": precID, "data": map[string]any{"toolCallId": m.id, "ok": m.ok, "denied": false}})
		}
		if err := st.Create(ctx, session.Session{
			ID: targetID, Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: targetCreated, UpdatedAt: targetCreated,
		}); err != nil {
			t.Fatalf("create target: %v", err)
		}
		targetSteps := []struct {
			id, tool, args, res string
			ok                  bool
		}{
			{"t1", "read_file", `{"path":"data/sample.csv"}`, "utf8_bom_prefix", true},
			{"t2", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false},
			{"t3", "bash", `{"command":"pytest tests/test_csv.py"}`, "KeyError: 'account_id'", false},
		}
		for _, m := range targetSteps {
			st.AppendMessage(ctx, targetID, "assistant", protocol.Message{
				Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: m.id, Name: m.tool, Arguments: json.RawMessage(m.args)}},
			})
			st.AppendMessage(ctx, targetID, "tool", protocol.Message{Role: "tool", ToolCallID: m.id, Content: m.res})
			st.Journal(ctx, "tool.end", map[string]any{"sessionId": targetID, "data": map[string]any{"toolCallId": m.id, "ok": m.ok, "denied": false}})
		}
		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("load recs: %v", err)
		}
		var precRec, targetRec *PublicSessionRecord
		for _, r := range recs {
			if r.Session.ID == precID {
				precRec = r
			} else if r.Session.ID == targetID {
				targetRec = r
			}
		}
		ep, ok := ExtractContrastiveEpisode(
			precID, monitor.Calls(precRec.Session),
			[]knowledge.Assertion{{Kind: "file_exists", Target: "parser.py", Value: "present"}},
			knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_csv.py", Key: "suite", Value: "passed"},
		)
		if !ok {
			t.Fatalf("ExtractContrastiveEpisode failed")
		}
		sc, err := SynthesizeSchema(ep)
		if err != nil {
			t.Fatalf("SynthesizeSchema: %v", err)
		}
		sc.State = SchemaValidated
		sc.LastObservedAt = precCreated.Add(2 * time.Minute)
		return st, precRec, sc, targetRec
	}

	t.Run("SolP1_2_FencedSchemaCoSourceBlocked", func(t *testing.T) {
		now := time.Now().UTC()
		st, precRec, sc, targetRec := seedStoreAndTarget(t, "prec_public", "target_cosrc", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()
		// Add a fenced counterexample contributor session ONLY on the schema (NOT on EpistemicItem!).
		if err := st.Create(ctx, session.Session{ID: "fenced_contributor", Goal: "private", Status: "completed", CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-14 * time.Minute)}); err != nil {
			t.Fatalf("create fenced_contributor: %v", err)
		}
		if _, err := st.RevokeSession(ctx, "fenced_contributor", "privacy_fence"); err != nil {
			t.Fatalf("revoke fenced_contributor: %v", err)
		}
		ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
			SessionID:             "fenced_contributor",
			ProbeMatched:          true,
			RepairAttempted:       true,
			VerifiedSuccess:       false,
			DistinguishingContext: "unrelated_guard",
			ObservedAt:            now.Add(-5 * time.Minute),
		})
		sc.State = SchemaValidated
		prec := GroundedPrecedent{
			CandidateID:      "cand_cosrc",
			CandidateVersion: "v1",
			Session:          precRec.Session,
			Locator:          HintLocator{SessionID: precRec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &sc,
			// Intentionally omit fenced_contributor from EpistemicItem.ProvenanceSessions to prove
			// the pipeline enforces the COMPLETE provenance closure including schema counterexamples!
			EpistemicItem: EpistemicItem{
				ID: "cand_cosrc", ClaimKey: "claim:cosrc", Version: "v1",
				ProvenanceSessions: []string{precRec.Session.ID},
				Polarity:           +1,
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precRec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{precRec.Session.ID + ":2": true}, Versions: map[string]string{"cand_cosrc": "v1"}},
			Precedents:    []GroundedPrecedent{prec},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		last := res.Steps[len(res.Steps)-1]
		if last.Decision.Decision != ACIInsufficientEvidence || last.Decision.ReasonCode != ReasonNoCandidateAvailable ||
			len(last.L1RetrievedSessionIDs) != 0 || len(last.CompetitionOutcomes) != 0 || last.Decision.HintEnvelope != nil {
			t.Fatalf("fenced schema co-source leaked into competition/delivery: %+v", last)
		}
	})

	t.Run("CarbonP1_1_ConcurrentRevokeOnAfterAcquireFailsClosed", func(t *testing.T) {
		now := time.Now().UTC()
		st, precRec, sc, targetRec := seedStoreAndTarget(t, "prec_race", "target_race", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()
		revoked := false
		sw := &SQLiteSnapshotWorld{
			DBPath:   st.Path(),
			Obs:      map[string]bool{precRec.Session.ID + ":2": true},
			Versions: map[string]string{"cand_race": "v1"},
			OnAfterAcquire: func() {
				if !revoked {
					revoked = true
					_, _ = st.RevokeSession(ctx, precRec.Session.ID, "concurrent_mid_step_revoke")
				}
			},
		}
		prec := GroundedPrecedent{
			CandidateID:      "cand_race",
			CandidateVersion: "v1",
			Session:          precRec.Session,
			Locator:          HintLocator{SessionID: precRec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &sc,
			EpistemicItem: EpistemicItem{
				ID: "cand_race", ClaimKey: "claim:race", Version: "v1",
				ProvenanceSessions: []string{precRec.Session.ID},
				Polarity:           +1,
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precRec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: sw,
			Precedents:    []GroundedPrecedent{prec},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		for _, stp := range res.Steps {
			if len(stp.L1RetrievedSessionIDs) != 0 || len(stp.CompetitionOutcomes) != 0 ||
				stp.Decision.ProbeSuggestion != nil || stp.Decision.HintEnvelope != nil {
				t.Fatalf("concurrent revocation leaked candidate/probe/sessionID at step %d: %+v", stp.StepIndex, stp)
			}
		}
	})

	t.Run("SolP1_4_LateCompletingPrecedentExcluded", func(t *testing.T) {
		now := time.Now().UTC()
		// Precedent starts BEFORE target, but its resolving tool calls/UpdatedAt happen AFTER target starts!
		st, precRec, sc, targetRec := seedStoreAndTarget(t, "prec_late", "target_early", now.Add(-10*time.Minute), now.Add(-5*time.Minute))
		defer st.Close()
		prec := GroundedPrecedent{
			CandidateID:      "cand_late",
			CandidateVersion: "v1",
			Session:          precRec.Session, // journal CallOutcome.At == now > targetCreated (now-5m)
			Locator:          HintLocator{SessionID: precRec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &sc,
			EpistemicItem: EpistemicItem{
				ID: "cand_late", ClaimKey: "claim:late", Version: "v1",
				ProvenanceSessions: []string{precRec.Session.ID},
				Polarity:           +1,
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precRec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{precRec.Session.ID + ":2": true}, Versions: map[string]string{"cand_late": "v1"}},
			Precedents:    []GroundedPrecedent{prec},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		last := res.Steps[len(res.Steps)-1]
		if last.Decision.Decision != ACIInsufficientEvidence || last.Decision.ReasonCode != ReasonNoCandidateAvailable || len(last.L1RetrievedSessionIDs) != 0 {
			t.Fatalf("late-completing precedent MUST be excluded fail-closed, got %+v", last)
		}
	})

	t.Run("SolP2_1_TamperedProbeNeverBlessedByFeedback", func(t *testing.T) {
		now := time.Now().UTC()
		st, _, sc, _ := seedStoreAndTarget(t, "prec_tamper", "target_tamper", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()

		// Tamper with a valid probe's path to another valid relative path WITHOUT updating CanonicalDigest.
		sc.Probe.ProbeArgs.Args["path"] = StructuredProbeArgValue{Kind: ProbeArgString, String: "other/secret.csv"}
		if err := ValidateStructuredProbeArgs(sc.Probe.ProbeArgs, sc.Probe.Tool, sc.DefinitionVersion, sc.ProvenanceSessions); !errors.Is(err, ErrStructuredProbeDigest) {
			t.Fatalf("expected ErrStructuredProbeDigest before feedback, got %v", err)
		}
		// Apply attributed feedback -> MUST NOT recompute/bless the tampered digest!
		ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
			SessionID:             "sess_indep_feedback",
			ProbeMatched:          true,
			RepairAttempted:       true,
			VerifiedSuccess:       true,
			DistinguishingContext: "valid_context",
			ObservedAt:            now,
		})
		if sc.State != SchemaNeedsRevision {
			t.Fatalf("expected SchemaNeedsRevision after feedback on tampered probe, got %s", sc.State)
		}
		if err := ValidateStructuredProbeArgs(sc.Probe.ProbeArgs, sc.Probe.Tool, sc.DefinitionVersion, nil); !errors.Is(err, ErrStructuredProbeDigest) {
			t.Fatalf("tampered probe was blessed by feedback! expected ErrStructuredProbeDigest, got %v", err)
		}
		if err := RebindStructuredProbeArgsProvenance(sc.Probe.ProbeArgs, sc.DefinitionVersion, []string{"prec_tamper"}); !errors.Is(err, ErrStructuredProbeDigest) {
			t.Fatalf("direct RebindStructuredProbeArgsProvenance blessed tampered probe! got %v", err)
		}
	})

	t.Run("SolR2_P1_1_LateJournalTimestampCannotImportFutureTaskState", func(t *testing.T) {
		now := time.Now().UTC()
		// Tool result committed at seq 2, standalone VerificationRecord=passed committed at T+1s,
		// and journal tool.end stamped LATER at T+2s -> bounded replay MaxSeq:2 MUST NOT import
		// the unbound VerificationRecord using the later journal timestamp!
		rec := &PublicSessionRecord{
			Session: &corpus.Session{
				ID:      "sess_late_journal",
				Harness: corpus.HarnessLC,
				Created: now.Add(-10 * time.Minute),
				Msgs: []protocol.Message{
					{Role: "user", Content: "Fix KeyError"},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest"}`)}}},
					{Role: "tool", ToolCallID: "c1", Content: "KeyError: 'account_id'"},
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.py"}`)}}},
					{Role: "tool", ToolCallID: "c2", Content: "edited"},
				},
				Seqs: []int64{0, 1, 2, 3, 4},
				Calls: map[string]corpus.CallOutcome{
					"c1": {Known: true, OK: false, At: now.Add(2 * time.Second)},
					"c2": {Known: true, OK: true, At: now.Add(3 * time.Second)},
				},
			},
			TaskStates: []PublicTaskStateSnapshot{
				{
					Version:        1,
					CommittedAtSeq: 0, // unbound in SQLite task_states table!
					CreatedAt:      now.Add(1 * time.Second),
					State:          taskstate.State{Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: now.Add(1 * time.Second)}},
				},
			},
			HasJournal:    true,
			HasTaskStates: true,
		}
		steps, err := ConvertPublicSessionToACISteps(rec, PublicEvidenceOptions{MaxSeq: 2})
		if err != nil {
			t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
		}
		if len(steps) != 1 {
			t.Fatalf("expected 1 step for MaxSeq=2, got %d", len(steps))
		}
		if steps[0].VerifyPassed || steps[0].VerifyPassedState == ObsTrue || steps[0].FailureState != ObsTrue {
			t.Fatalf("late journal timestamp imported future unbound VerificationRecord into MaxSeq=2 prefix: %+v", steps[0])
		}
	})

	t.Run("SolR2_P1_2a_ProbeOnlyFencedCoSourceBlocked", func(t *testing.T) {
		now := time.Now().UTC()
		st, precRec, sc, targetRec := seedStoreAndTarget(t, "prec_probeonly_pub", "target_probeonly", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()
		if err := st.Create(ctx, session.Session{ID: "fenced_probe_only", Goal: "secret", Status: "completed", CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-14 * time.Minute)}); err != nil {
			t.Fatalf("create fenced_probe_only: %v", err)
		}
		if _, err := st.RevokeSession(ctx, "fenced_probe_only", "privacy_fence"); err != nil {
			t.Fatalf("revoke fenced_probe_only: %v", err)
		}
		// Inject fenced_probe_only ONLY into ProbeArgs.SourceSessions (absent from Schema.ProvenanceSessions
		// and EpistemicItem.ProvenanceSessions). Even with already-observed matching cues and positive NEVI,
		// the pipeline MUST block this candidate before L1/L2/competition/delivery!
		sc.Probe.ProbeArgs.SourceSessions = append(sc.Probe.ProbeArgs.SourceSessions, "fenced_probe_only")
		prec := GroundedPrecedent{
			CandidateID:      "cand_probeonly",
			CandidateVersion: "v1",
			Session:          precRec.Session,
			Locator:          HintLocator{SessionID: precRec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &sc,
			EpistemicItem: EpistemicItem{
				ID: "cand_probeonly", ClaimKey: "claim:probeonly", Version: "v1",
				Polarity:           +1,
				ProvenanceSessions: []string{precRec.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precRec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{precRec.Session.ID + ":2": true}, Versions: map[string]string{"cand_probeonly": "v1"}},
			Precedents:    []GroundedPrecedent{prec},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		last := res.Steps[len(res.Steps)-1]
		if last.Decision.Decision != ACIInsufficientEvidence || last.Decision.ReasonCode != ReasonNoCandidateAvailable ||
			len(last.L1RetrievedSessionIDs) != 0 || len(last.CompetitionOutcomes) != 0 || last.Decision.HintEnvelope != nil {
			t.Fatalf("probe-only fenced co-source leaked into competition/delivery: %+v", last)
		}
	})

	t.Run("SolR2_P1_2b_TopK1FencedCoSourceDoesNotDisplacePublicHit", func(t *testing.T) {
		now := time.Now().UTC()
		st, precPub, scPub, targetRec := seedStoreAndTarget(t, "prec_public_win", "target_topk1", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()
		// Add a second precedent that matches the query even MORE strongly (extra matching keywords in Goal),
		// whose own Session.ID is unfenced, but whose schema has a fenced co-source!
		if err := st.Create(ctx, session.Session{
			ID: "prec_fenced_rank1", Goal: "Fix KeyError BOM csv KeyError account_id utf8_bom_prefix", Status: "completed",
			CreatedAt: now.Add(-9 * time.Minute), UpdatedAt: now.Add(-8 * time.Minute),
		}); err != nil {
			t.Fatalf("create prec_fenced_rank1: %v", err)
		}
		if err := st.Create(ctx, session.Session{
			ID: "fenced_co_topk", Goal: "secret", Status: "completed",
			CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-14 * time.Minute),
		}); err != nil {
			t.Fatalf("create fenced_co_topk: %v", err)
		}
		if _, err := st.RevokeSession(ctx, "fenced_co_topk", "privacy_fence"); err != nil {
			t.Fatalf("revoke fenced_co_topk: %v", err)
		}
		recsAll, _ := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		var precFencedRank1 *PublicSessionRecord
		for _, r := range recsAll {
			if r.Session.ID == "prec_fenced_rank1" {
				precFencedRank1 = r
			}
		}
		scFenced := scPub
		if scPub.Probe.ProbeArgs != nil {
			scFenced.Probe.ProbeArgs = scPub.Probe.ProbeArgs.Clone()
		}
		ApplyInterventionalFeedbackWithPolicy(&scFenced, InterventionalFeedback{
			SessionID:             "fenced_co_topk",
			ProbeMatched:          true,
			RepairAttempted:       true,
			VerifiedSuccess:       false,
			DistinguishingContext: "guard_x",
			ObservedAt:            now.Add(-5 * time.Minute),
		})
		scFenced.State = SchemaValidated

		pPub := GroundedPrecedent{
			CandidateID:      "cand_pub",
			CandidateVersion: "v1",
			Session:          precPub.Session,
			Locator:          HintLocator{SessionID: precPub.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &scPub,
			EpistemicItem: EpistemicItem{
				ID: "cand_pub", ClaimKey: "claim:pub", Version: "v1",
				Polarity:           +1,
				ProvenanceSessions: []string{precPub.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precPub.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		pFenced := GroundedPrecedent{
			CandidateID:      "cand_fenced_rank1",
			CandidateVersion: "v1",
			Session:          precFencedRank1.Session,
			Locator:          HintLocator{SessionID: precFencedRank1.Session.ID, FirstSeq: 0, LastSeq: 0, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &scFenced,
			EpistemicItem: EpistemicItem{
				ID: "cand_fenced_rank1", ClaimKey: "claim:fenced", Version: "v1",
				Polarity:           +1,
				ProvenanceSessions: []string{precFencedRank1.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precPub.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}

		navTop1 := NavConfig{TopK: 1}
		sw := &SQLiteSnapshotWorld{
			DBPath:   st.Path(),
			Obs:      map[string]bool{precPub.Session.ID + ":2": true},
			Versions: map[string]string{"cand_pub": "v1", "cand_fenced_rank1": "v1"},
		}
		resWithFenced, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NavConfig:     navTop1,
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: sw,
			Precedents:    []GroundedPrecedent{pFenced, pPub},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline with fenced co-source: %v", err)
		}
		resPublicOnly, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NavConfig:     navTop1,
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: sw,
			Precedents:    []GroundedPrecedent{pPub},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline public only: %v", err)
		}
		lastWith := resWithFenced.Steps[len(resWithFenced.Steps)-1]
		if lastWith.Decision.Decision != ACISuggestPrecedent || lastWith.Decision.CandidateID != "cand_pub" {
			t.Fatalf("TopK=1 fenced co-source displaced public candidate! got %+v", lastWith.Decision)
		}
		if resWithFenced.ReportSHA256 != resPublicOnly.ReportSHA256 {
			t.Fatalf("TopK=1 privacy non-interference violated: withFenced=%s publicOnly=%s",
				resWithFenced.ReportSHA256, resPublicOnly.ReportSHA256)
		}
	})

	t.Run("SolR2_P1_4_PostTargetFeedbackPromotionExcluded", func(t *testing.T) {
		now := time.Now().UTC()
		targetStart := now.Add(time.Hour)
		st, precRec, sc, targetRec := seedStoreAndTarget(t, "prec_old_rev", "target_rev", now.Add(-10*time.Minute), targetStart)
		defer st.Close()
		// Start from raw Candidate schema, then apply successful independent feedback AFTER target starts!
		sc.State = SchemaCandidate
		sc.LastObservedAt = time.Time{}
		ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
			SessionID:             "sess_future_indep",
			LineageRoot:           "lin:future_indep",
			ProbeMatched:          true,
			RepairAttempted:       true,
			VerifiedSuccess:       true,
			HostApproved:          true,
			DistinguishingContext: "post_target_validation",
			ObservedAt:            targetStart.Add(5 * time.Minute),
		})
		// Omit GroundedPrecedent.AvailableAt: pipeline MUST detect Schema.LastObservedAt > targetStart!
		prec := GroundedPrecedent{
			CandidateID:      "cand_future_rev",
			CandidateVersion: "v2",
			Session:          precRec.Session,
			Locator:          HintLocator{SessionID: precRec.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &sc,
			EpistemicItem: EpistemicItem{
				ID: "cand_future_rev", ClaimKey: "claim:future_rev", Version: "v2",
				Polarity:           +1,
				ProvenanceSessions: []string{precRec.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precRec.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v2"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		res, err := RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{precRec.Session.ID + ":2": true}, Versions: map[string]string{"cand_future_rev": "v2"}},
			Precedents:    []GroundedPrecedent{prec},
		}, targetRec)
		if err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		last := res.Steps[len(res.Steps)-1]
		if last.Decision.Decision != ACIInsufficientEvidence || last.Decision.ReasonCode != ReasonNoCandidateAvailable || len(last.L1RetrievedSessionIDs) != 0 {
			t.Fatalf("post-target schema feedback promotion MUST be excluded fail-closed, got %+v", last)
		}
	})

	t.Run("SolR2_P2_2_ShortCircuitShellTrueOrPytestStaysUnknown", func(t *testing.T) {
		now := time.Now().UTC()
		rec := &PublicSessionRecord{
			Session: &corpus.Session{
				ID:      "sess_shortcircuit",
				Harness: corpus.HarnessLC,
				Created: now.Add(-5 * time.Minute),
				Msgs: []protocol.Message{
					{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"true || pytest"}`)}}},
					{Role: "tool", ToolCallID: "c1", Content: ""},
				},
				Seqs:  []int64{0, 1},
				Calls: map[string]corpus.CallOutcome{"c1": {Known: true, OK: true, At: now.Add(-4 * time.Minute)}},
			},
			HasJournal: true,
		}
		steps, err := ConvertPublicSessionToACISteps(rec, PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
		}
		if len(steps) != 1 || steps[0].VerifyRan || steps[0].VerifyRanState != ObsUnknown || steps[0].VerifyPassedState != ObsUnknown {
			t.Fatalf("true || pytest MUST keep VerifyRanState & VerifyPassedState == ObsUnknown, got %+v", steps[0])
		}
	})

	t.Run("SolR3_P1_1_DuplicateCandidateKeyRejectedFailClosed", func(t *testing.T) {
		now := time.Now().UTC()
		st, precPub, scPub, targetRec := seedStoreAndTarget(t, "prec_dup_pub_host", "target_dup_key", now.Add(-10*time.Minute), now.Add(time.Hour))
		defer st.Close()
		if err := st.Create(ctx, session.Session{
			ID: "prec_dup_fenced_host", Goal: "Fix KeyError BOM csv", Status: "completed",
			CreatedAt: now.Add(-12 * time.Minute), UpdatedAt: now.Add(-11 * time.Minute),
		}); err != nil {
			t.Fatalf("create prec_dup_fenced_host: %v", err)
		}
		if err := st.Create(ctx, session.Session{
			ID: "fenced_dup_co", Goal: "Private source", Status: "completed",
			CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-14 * time.Minute),
		}); err != nil {
			t.Fatalf("create fenced_dup_co: %v", err)
		}
		if _, err := st.RevokeSession(ctx, "fenced_dup_co", "privacy_withdraw"); err != nil {
			t.Fatalf("RevokeSession: %v", err)
		}
		recsAll, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
		}
		var precFencedHost *PublicSessionRecord
		for _, r := range recsAll {
			if r.Session.ID == "prec_dup_fenced_host" {
				precFencedHost = r
			}
		}
		// First precedent: carries fenced probe-only co-source, CandidateID="dup_cand", Version="v1", distinct EpistemicItem.ID.
		scFenced := scPub
		if scPub.Probe.ProbeArgs != nil {
			scFenced.Probe.ProbeArgs = scPub.Probe.ProbeArgs.Clone()
		}
		scFenced.ProvenanceSessions = []string{precFencedHost.Session.ID}
		scFenced.LastObservedAt = now.Add(-8 * time.Minute)
		if err := RebindStructuredProbeArgsProvenance(scFenced.Probe.ProbeArgs, scFenced.DefinitionVersion, []string{precFencedHost.Session.ID, "fenced_dup_co"}); err != nil {
			t.Fatalf("RebindStructuredProbeArgsProvenance: %v", err)
		}
		// Second precedent: ONLY public sources, SAME (CandidateID, CandidateVersion) = ("dup_cand", "v1"), distinct EpistemicItem.ID.
		p1 := GroundedPrecedent{
			CandidateID:      "dup_cand",
			CandidateVersion: "v1",
			Session:          precFencedHost.Session,
			Locator:          HintLocator{SessionID: precFencedHost.Session.ID, FirstSeq: 0, LastSeq: 0, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &scFenced,
			EpistemicItem: EpistemicItem{
				ID: "item_dup_1", ClaimKey: "claim:dup1", Version: "v1", Polarity: +1,
				ProvenanceSessions: []string{precFencedHost.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precPub.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		p2 := GroundedPrecedent{
			CandidateID:      "dup_cand",
			CandidateVersion: "v1",
			Session:          precPub.Session,
			Locator:          HintLocator{SessionID: precPub.Session.ID, FirstSeq: 2, LastSeq: 3, Ordinal: 1},
			ErrorClass:       "KeyError",
			Schema:           &scPub,
			EpistemicItem: EpistemicItem{
				ID: "item_dup_2", ClaimKey: "claim:dup2", Version: "v1", Polarity: +1,
				ProvenanceSessions: []string{precPub.Session.ID},
				Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: precPub.Session.ID + ":2"}}},
			},
			VersionStatus:                   VersionCompatible,
			VerificationPassCount:           2,
			MetadataTags:                    []string{"scope=csv_parser", "ver=v1"},
			ResearchHypothesisNEVI:          posNEVI,
			ResearchHypothesisProbeEstimate: posProbeEst,
		}
		_, err = RunGroundedSessionPipeline(ctx, GroundedACIPipelineConfig{
			ACIConfig:     DefaultACIConfig(),
			NEVIMode:      NEVIModeResearchHypothesis,
			SnapshotWorld: &SQLiteSnapshotWorld{DBPath: st.Path(), Obs: map[string]bool{precPub.Session.ID + ":2": true}, Versions: map[string]string{"dup_cand": "v1"}},
			Precedents:    []GroundedPrecedent{p1, p2},
		}, targetRec)
		if err == nil || !strings.Contains(err.Error(), "duplicate candidate key") {
			t.Fatalf("duplicate (CandidateID, CandidateVersion) MUST be rejected fail-closed before graph construction, got err=%v", err)
		}
	})

	t.Run("SolR3_P1_2_EarlierUnboundPassNeverReplayedAsTerminalRecovery", func(t *testing.T) {
		now := time.Now().UTC()
		st, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open: %v", err)
		}
		defer st.Close()
		sid := "sess_earlier_pass_then_fail"
		if err := st.Create(ctx, session.Session{ID: sid, Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute)}); err != nil {
			t.Fatalf("Create: %v", err)
		}
		// 1. Commit an early passing VerificationRecord BEFORE later failing batches!
		earlyTS := taskstate.State{
			Brief:        "Early pass before regression",
			Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: time.Now().UTC()},
		}
		rawEarlyTS, _ := earlyTS.Encode()
		if _, err := st.PutTaskState(ctx, sid, session.TaskStateWrite{Base: 0, Reason: "early_pass", JSON: rawEarlyTS}); err != nil {
			t.Fatalf("PutTaskState early_pass: %v", err)
		}
		// 2. Append TWO later assistant batches with domain failures and NO newer task_state version.
		for i, cid := range []string{"ef1", "ef2"} {
			if _, err := st.AppendMessage(ctx, sid, "assistant", protocol.Message{
				Role:      "assistant",
				ToolCalls: []protocol.ToolCall{{ID: cid, Name: "bash", Arguments: json.RawMessage(`{"command":"pytest tests/test_csv.py"}`)}},
			}); err != nil {
				t.Fatalf("append assistant %d: %v", i, err)
			}
			if _, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{
				Role: "tool", ToolCallID: cid, Content: "KeyError: 'account_id'",
			}); err != nil {
				t.Fatalf("append tool %d: %v", i, err)
			}
			if err := st.Journal(ctx, "tool.end", map[string]any{
				"sessionId": sid,
				"data":      map[string]any{"toolCallId": cid, "ok": false, "denied": false},
			}); err != nil {
				t.Fatalf("journal %d: %v", i, err)
			}
		}

		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("LoadPublicSessionRecordsFromSQLite: %v", err)
		}
		// Full untruncated replay MUST NOT emit the earlier unbound pass as a terminal recovery step!
		steps, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("ConvertPublicSessionToACISteps: %v", err)
		}
		if len(steps) != 2 {
			t.Fatalf("expected strictly 2 steps (no fabricated terminal recovery from earlier pass), got %d: %+v", len(steps), steps)
		}
		for i, stp := range steps {
			if stp.VerifyPassed || stp.VerifyPassedState == ObsTrue {
				t.Fatalf("step %d MUST NOT import earlier unbound pass as verification recovery: %+v", i+1, stp)
			}
			if stp.FailureState != ObsTrue || stp.FailureKind != ACIFailureDomain {
				t.Fatalf("step %d expected domain failure preserved, got %+v", i+1, stp)
			}
		}
		// Run through ACIController to verify failure streak stays open (NOT cleared by earlier pass!).
		tracker := NewL3SessionTracker(sid, "earlier-pass-check")
		ctrl, err := NewACIController(DefaultACIConfig(), tracker)
		if err != nil {
			t.Fatalf("NewACIController: %v", err)
		}
		for _, stp := range steps {
			dec, _ := ctrl.EvaluateShadowCandidates(stp, nil)
			if dec.ReasonCode == ReasonVerificationRecovered {
				t.Fatalf("earlier unbound pass MUST NOT trigger ReasonVerificationRecovered after later failures: %+v", dec)
			}
		}
	})

	t.Run("SolR4_P1_CompletedSessionVerificationSurvivesSessionUpdateAndEarlyPassDoesNotClearLaterFailures", func(t *testing.T) {
		now := time.Now().UTC()
		admitAndAnswer := func(t *testing.T, st *session.Store, sid, reqID string, step int, msg protocol.Message) int64 {
			t.Helper()
			zero := int64(0)
			if _, err := st.AdmitRequest(ctx, session.RequestAdmission{
				RequestID: reqID, SessionID: sid, Step: step, Attempt: 1,
				Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero,
				ProjectionVersion: 1, LineageComplete: true,
			}); err != nil {
				t.Fatalf("AdmitRequest(%s): %v", reqID, err)
			}
			seq, err := st.AppendAnswered(ctx, sid, reqID, msg)
			if err != nil {
				t.Fatalf("AppendAnswered(%s): %v", reqID, err)
			}
			return seq
		}
		// Part A: Normal Core completion path (AdmitRequest/AppendAnswered -> PutTaskState -> AppendStep -> Update(completed)) preserves recovery!
		stA, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open A: %v", err)
		}
		defer stA.Close()
		sidA := "sess_completed_recovery"
		if err := stA.Create(ctx, session.Session{ID: sidA, Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)}); err != nil {
			t.Fatalf("Create A: %v", err)
		}
		admitAndAnswer(t, stA, sidA, "req_a1", 1, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "ca1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest"}`)}}})
		stA.AppendMessage(ctx, sidA, "tool", protocol.Message{Role: "tool", ToolCallID: "ca1", Content: "KeyError: 'account_id'"})
		stA.Journal(ctx, "tool.end", map[string]any{"sessionId": sidA, "data": map[string]any{"toolCallId": "ca1", "ok": false, "denied": false}})
		stA.AppendStep(ctx, sidA, 1, map[string]any{"step": 1, "taskStateVersion": 0, "projection": map[string]any{"requestId": "req_a1"}, "toolCalls": []map[string]any{{"id": "ca1", "name": "bash"}}})
		admitAndAnswer(t, stA, sidA, "req_a2", 2, protocol.Message{Role: "assistant", Content: "Done and verified."})
		tsPass := taskstate.State{Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: time.Now().UTC()}}
		rawPass, _ := tsPass.Encode()
		vPass, err := stA.PutTaskState(ctx, sidA, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawPass})
		if err != nil {
			t.Fatalf("PutTaskState A: %v", err)
		}
		stA.AppendStep(ctx, sidA, 2, map[string]any{"step": 2, "taskStateVersion": vPass, "projection": map[string]any{"requestId": "req_a2"}})
		// Core finish() updates sessions.status & advances sessions.updated_at AFTER PutTaskState!
		completed := "completed"
		finalText := "Done and verified."
		if err := stA.Update(ctx, sidA, session.Patch{Status: &completed, Final: &finalText}); err != nil {
			t.Fatalf("Update completed A: %v", err)
		}
		recsA, err := LoadPublicSessionRecordsFromSQLite(stA.Path(), false)
		if err != nil {
			t.Fatalf("Load A: %v", err)
		}
		stepsA, err := ConvertPublicSessionToACISteps(recsA[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert A: %v", err)
		}
		if len(stepsA) != 2 || !stepsA[1].VerifyRan || !stepsA[1].VerifyPassed || !stepsA[1].VerifyImproved {
			t.Fatalf("completed session verification recovery MUST survive sessions.Update(completed), got %+v", stepsA)
		}
		// Bounded MaxSeq truncation to Step 1 MUST NOT see Step 2's pass!
		stepsATrunc, err := ConvertPublicSessionToACISteps(recsA[0], PublicEvidenceOptions{MaxSeq: stepsA[0].EvidenceAudit.MaxCommittedSeq})
		if err != nil {
			t.Fatalf("Convert A trunc: %v", err)
		}
		if len(stepsATrunc) != 1 || stepsATrunc[0].VerifyPassed || stepsATrunc[0].FailureState != ObsTrue {
			t.Fatalf("bounded Step 1 prefix MUST NOT import Step 2 pass: %+v", stepsATrunc)
		}

		// Part B: Earlier step-1 pass followed by step-2 & step-3 domain failures with no newer task_state MUST NOT clear failure streak!
		stB, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open B: %v", err)
		}
		defer stB.Close()
		sidB := "sess_step1_pass_then_failures"
		stB.Create(ctx, session.Session{ID: sidB, Goal: "Fix KeyError BOM csv", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		admitAndAnswer(t, stB, sidB, "req_b1", 1, protocol.Message{Role: "assistant", Content: "Initial verification passed."})
		vEarly, _ := stB.PutTaskState(ctx, sidB, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawPass})
		stB.AppendStep(ctx, sidB, 1, map[string]any{"step": 1, "taskStateVersion": vEarly, "projection": map[string]any{"requestId": "req_b1"}})
		for idx, cid := range []string{"cb2", "cb3"} {
			reqID := fmt.Sprintf("req_b%d", idx+2)
			admitAndAnswer(t, stB, sidB, reqID, idx+2, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: cid, Name: "bash", Arguments: json.RawMessage(`{"command":"pytest"}`)}}})
			stB.AppendMessage(ctx, sidB, "tool", protocol.Message{Role: "tool", ToolCallID: cid, Content: "KeyError: 'account_id'"})
			stB.Journal(ctx, "tool.end", map[string]any{"sessionId": sidB, "data": map[string]any{"toolCallId": cid, "ok": false, "denied": false}})
			stB.AppendStep(ctx, sidB, int64(idx+2), map[string]any{"step": int64(idx + 2), "taskStateVersion": vEarly, "projection": map[string]any{"requestId": reqID}, "toolCalls": []map[string]any{{"id": cid, "name": "bash"}}})
		}
		stB.Update(ctx, sidB, session.Patch{Status: &completed})
		recsB, _ := LoadPublicSessionRecordsFromSQLite(stB.Path(), false)
		stepsB, err := ConvertPublicSessionToACISteps(recsB[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert B: %v", err)
		}
		if len(stepsB) != 3 || !stepsB[0].VerifyPassed || stepsB[1].VerifyPassed || stepsB[2].VerifyPassed ||
			stepsB[1].FailureState != ObsTrue || stepsB[2].FailureState != ObsTrue {
			t.Fatalf("early step-1 pass must stay on step 1 and NEVER clear step 2/3 failures: %+v", stepsB)
		}
	})

	t.Run("SolR5_P1_1_ResumeStepOrdinalSkewCannotBindLaterPassToEarlierAssistant", func(t *testing.T) {
		now := time.Now().UTC()
		st, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open: %v", err)
		}
		defer st.Close()
		sid := "sess_resume_ordinal_skew"
		st.Create(ctx, session.Session{ID: sid, Goal: "Fix KeyError", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		zero := int64(0)
		// Run 1: AppendAnswered commits assistant message A (seq=0), then stops BEFORE recordStep writes step 1!
		st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_A", SessionID: sid, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, ProjectionVersion: 1, LineageComplete: true,
		})
		seqA, err := st.AppendAnswered(ctx, sid, "req_A", protocol.Message{Role: "assistant", Content: "Interrupted attempt A"})
		if err != nil {
			t.Fatalf("AppendAnswered A: %v", err)
		}
		// Run 2 (resume): NextStep still returns 1! Assistant message B (seq=1) completes and writes step=1 with passing VerificationRecord!
		st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_B", SessionID: sid, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &seqA, ProjectionVersion: 1, LineageComplete: true,
		})
		seqB, err := st.AppendAnswered(ctx, sid, "req_B", protocol.Message{Role: "assistant", Content: "Resumed completion B"})
		if err != nil {
			t.Fatalf("AppendAnswered B: %v", err)
		}
		tsPass := taskstate.State{Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: time.Now().UTC()}}
		rawPass, _ := tsPass.Encode()
		vPass, _ := st.PutTaskState(ctx, sid, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawPass})
		st.AppendStep(ctx, sid, 1, map[string]any{"step": 1, "taskStateVersion": vPass, "projection": map[string]any{"requestId": "req_B"}})
		completed := "completed"
		st.Update(ctx, sid, session.Patch{Status: &completed})

		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		// Full replay: message A (seqA) MUST NOT receive B's pass; ONLY message B (seqB) receives B's pass!
		stepsFull, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert full: %v", err)
		}
		if len(stepsFull) != 2 || stepsFull[0].VerifyPassed || stepsFull[0].VerifyPassedState != ObsUnknown ||
			!stepsFull[1].VerifyPassed || stepsFull[1].VerifyPassedState != ObsTrue {
			t.Fatalf("resume ordinal skew bound B's pass to A (seqA=%d, seqB=%d): step0=%+v step1=%+v", seqA, seqB, stepsFull[0], stepsFull[1])
		}
		// Bounded replay excluding B (MaxSeq: seqA): message A MUST remain VerifyPassed=false / ObsUnknown!
		if seqA == 0 {
			// Insert a user message at seq 0? Here seqA==0, so test MaxSeq on a non-zero seqA scenario too:
			// Check full-prefix isolation on step 0 already verified above; also verify explicit seqA>0 below.
		}
		// Also test with a prior user message so seqA == 1 > 0 and MaxSeq: seqA truly truncates out seqB!
		st2, _ := session.Open(t.TempDir())
		defer st2.Close()
		sid2 := "sess_resume_skew_trunc"
		st2.Create(ctx, session.Session{ID: sid2, Goal: "Fix KeyError", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		st2.AppendMessage(ctx, sid2, "user", protocol.Message{Role: "user", Content: "Please fix"})
		st2.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_A2", SessionID: sid2, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, ProjectionVersion: 1, LineageComplete: true,
		})
		seqA2, _ := st2.AppendAnswered(ctx, sid2, "req_A2", protocol.Message{Role: "assistant", Content: "Interrupted A2"})
		st2.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_B2", SessionID: sid2, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &seqA2, ProjectionVersion: 1, LineageComplete: true,
		})
		st2.AppendAnswered(ctx, sid2, "req_B2", protocol.Message{Role: "assistant", Content: "Completed B2"})
		vPass2, _ := st2.PutTaskState(ctx, sid2, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawPass})
		st2.AppendStep(ctx, sid2, 1, map[string]any{"step": 1, "taskStateVersion": vPass2, "projection": map[string]any{"requestId": "req_B2"}})
		recs2, _ := LoadPublicSessionRecordsFromSQLite(st2.Path(), false)
		stepsTrunc, err := ConvertPublicSessionToACISteps(recs2[0], PublicEvidenceOptions{MaxSeq: seqA2})
		if err != nil {
			t.Fatalf("Convert trunc: %v", err)
		}
		if len(stepsTrunc) != 1 || stepsTrunc[0].VerifyPassed || stepsTrunc[0].VerifyPassedState != ObsUnknown {
			t.Fatalf("MaxSeq excluding resumed B MUST NOT bind B's pass to A: %+v", stepsTrunc)
		}
	})

	t.Run("SolR5_P1_2_MidBatchMaxSeqCutoffCannotImportEndOfStepTaskState", func(t *testing.T) {
		now := time.Now().UTC()
		st, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open: %v", err)
		}
		defer st.Close()
		sid := "sess_mid_batch_cutoff"
		st.Create(ctx, session.Session{ID: sid, Goal: "Two-tool batch", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		zero := int64(0)
		st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_two_tools", SessionID: sid, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, ProjectionVersion: 1, LineageComplete: true,
		})
		_, err = st.AppendAnswered(ctx, sid, "req_two_tools", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "tc_1", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest"}`)},
				{ID: "tc_2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)},
			},
		})
		if err != nil {
			t.Fatalf("AppendAnswered: %v", err)
		}
		seqTool1, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_1", Content: "KeyError: 'account_id'"})
		if err != nil {
			t.Fatalf("append tc_1: %v", err)
		}
		st.Journal(ctx, "tool.end", map[string]any{"sessionId": sid, "data": map[string]any{"toolCallId": "tc_1", "ok": false, "denied": false}})
		// Tool 2 commits a passing verification / task_state change at seqTool2 (> seqTool1)!
		if _, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_2", Content: "edited parser.py"}); err != nil {
			t.Fatalf("append tc_2: %v", err)
		}
		st.Journal(ctx, "tool.end", map[string]any{"sessionId": sid, "data": map[string]any{"toolCallId": "tc_2", "ok": true, "denied": false}})
		tsEnd := taskstate.State{
			Brief:        "Completed by tool 2",
			Verification: &taskstate.VerificationRecord{Status: "passed", UpdatedAt: time.Now().UTC()},
		}
		rawEnd, _ := tsEnd.Encode()
		vEnd, _ := st.PutTaskState(ctx, sid, session.TaskStateWrite{Base: 0, Reason: "tool:edit_file", JSON: rawEnd})
		st.AppendStep(ctx, sid, 1, map[string]any{
			"step":             1,
			"taskStateVersion": vEnd,
			"projection":       map[string]any{"requestId": "req_two_tools"},
			"toolCalls":        []map[string]any{{"id": "tc_1", "name": "bash"}, {"id": "tc_2", "name": "edit_file"}},
		})

		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		// Mid-batch MaxSeq at seqTool1 (excludes tc_2!): MUST NOT apply end-of-step taskStateVersion vEnd!
		stepsMid, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{MaxSeq: seqTool1})
		if err != nil {
			t.Fatalf("Convert mid-batch: %v", err)
		}
		if len(stepsMid) != 1 || stepsMid[0].VerifyPassed || stepsMid[0].VerifyPassedState != ObsUnknown ||
			stepsMid[0].EvidenceAudit.TaskStateVersion != 0 || stepsMid[0].FailureState != ObsTrue {
			t.Fatalf("mid-batch MaxSeq=%d MUST NOT import end-of-step taskStateVersion=%d: %+v", seqTool1, vEnd, stepsMid[0])
		}
		// Full untruncated replay (both tc_1 and tc_2 committed): end-of-step taskStateVersion vEnd applies cleanly!
		stepsFull, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert full: %v", err)
		}
		if len(stepsFull) != 1 || !stepsFull[0].VerifyPassed || stepsFull[0].EvidenceAudit.TaskStateVersion != vEnd {
			t.Fatalf("complete 2-tool step should apply end-of-step taskStateVersion=%d: %+v", vEnd, stepsFull[0])
		}
	})

	t.Run("SolR6_P2_OriginToolNotStartedAbsentFromAgentStepsPreservesTaskState", func(t *testing.T) {
		now := time.Now().UTC()
		st, err := session.Open(t.TempDir())
		if err != nil {
			t.Fatalf("session.Open: %v", err)
		}
		defer st.Close()
		sid := "sess_not_started_step_binding"
		st.Create(ctx, session.Session{ID: sid, Goal: "Two-call turn with rejected args", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		zero := int64(0)
		// Step 1: 2 calls — tc_1 executes & completes work unit wu-1; tc_2 has invalid non-object args
		// so Core commits OriginToolNotStarted for tc_2 and omits tc_2 from agent_steps.toolCalls.
		st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_s1", SessionID: sid, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, ProjectionVersion: 1, LineageComplete: true,
		})
		seqA1, err := st.AppendAnswered(ctx, sid, "req_s1", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "tc_1", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)},
				{ID: "tc_2", Name: "read_file", Arguments: json.RawMessage(`["not_an_object"]`)},
			},
		})
		if err != nil {
			t.Fatalf("AppendAnswered s1: %v", err)
		}
		seqTool1, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_1", Content: "edited parser.py"})
		if err != nil {
			t.Fatalf("append tc_1: %v", err)
		}
		st.Journal(ctx, "tool.end", map[string]any{"sessionId": sid, "data": map[string]any{"toolCallId": "tc_1", "ok": true, "denied": false}})
		seqTool2, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{
			Role:       "tool",
			ToolCallID: "tc_2",
			Origin:     protocol.OriginToolNotStarted,
			Content:    "invalid tool arguments: expected JSON object",
		})
		if err != nil {
			t.Fatalf("append tc_2: %v", err)
		}
		tsDone := taskstate.State{
			Brief: "wu-1 done",
			WorkUnits: &taskstate.WorkUnitState{
				Order: []string{"wu-1"},
				Items: map[string]taskstate.WorkUnit{
					"wu-1": {ID: "wu-1", Goal: "Fix parser", Status: taskstate.WorkCompleted},
				},
			},
		}
		rawDone, _ := tsDone.Encode()
		vDone, _ := st.PutTaskState(ctx, sid, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawDone})
		st.AppendStep(ctx, sid, 1, map[string]any{
			"step":             1,
			"taskStateVersion": vDone,
			"projection":       map[string]any{"requestId": "req_s1"},
			"toolCalls":        []map[string]any{{"id": "tc_1", "name": "edit_file"}}, // tc_2 omitted by Core loop.go
		})
		// Step 2: later turn makes no new task-state change (still vDone); must NOT falsely credit wu-1 as new progress!
		st.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_s2", SessionID: sid, Step: 2, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &seqA1, LastSeq: &seqTool2, ProjectionVersion: 1, LineageComplete: true,
		})
		_, err = st.AppendAnswered(ctx, sid, "req_s2", protocol.Message{
			Role:      "assistant",
			ToolCalls: []protocol.ToolCall{{ID: "tc_3", Name: "bash", Arguments: json.RawMessage(`{"command":"pytest"}`)}},
		})
		if err != nil {
			t.Fatalf("AppendAnswered s2: %v", err)
		}
		if _, err := st.AppendMessage(ctx, sid, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_3", Content: "KeyError: 'account_id'"}); err != nil {
			t.Fatalf("append tc_3: %v", err)
		}
		st.Journal(ctx, "tool.end", map[string]any{"sessionId": sid, "data": map[string]any{"toolCallId": "tc_3", "ok": false, "denied": false}})
		st.AppendStep(ctx, sid, 2, map[string]any{
			"step":             2,
			"taskStateVersion": vDone,
			"projection":       map[string]any{"requestId": "req_s2"},
			"toolCalls":        []map[string]any{{"id": "tc_3", "name": "bash"}},
		})

		recs, err := LoadPublicSessionRecordsFromSQLite(st.Path(), false)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		// 1. Full replay accepts step 1's binding (progress credited on step 1, NOT delayed to step 2).
		stepsFull, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert full: %v", err)
		}
		if len(stepsFull) != 2 ||
			!stepsFull[0].ProgressObserved || stepsFull[0].ProgressState != ObsTrue || stepsFull[0].EvidenceAudit.TaskStateVersion != vDone ||
			stepsFull[1].ProgressObserved || stepsFull[1].ProgressState != ObsFalse || stepsFull[1].EvidenceAudit.TaskStateVersion != vDone {
			t.Fatalf("OriginToolNotStarted omission should preserve step 1 progress and prevent step 2 false credit: step0=%+v step1=%+v", stepsFull[0], stepsFull[1])
		}
		// 2. Cutoff before tc_2's OriginToolNotStarted result (MaxSeq == seqTool1) MUST reject step 1's end-of-step taskStateVersion!
		stepsBeforeNotStarted, err := ConvertPublicSessionToACISteps(recs[0], PublicEvidenceOptions{MaxSeq: seqTool1})
		if err != nil {
			t.Fatalf("Convert mid-batch: %v", err)
		}
		if len(stepsBeforeNotStarted) != 1 || stepsBeforeNotStarted[0].ProgressObserved ||
			stepsBeforeNotStarted[0].ProgressState != ObsUnknown || stepsBeforeNotStarted[0].EvidenceAudit.TaskStateVersion != 0 {
			t.Fatalf("MaxSeq=%d before OriginToolNotStarted result MUST NOT import vDone=%d: %+v", seqTool1, vDone, stepsBeforeNotStarted[0])
		}
		// 3. Negative control: if tc_2 is NOT OriginToolNotStarted yet omitted from agent_steps.toolCalls, fail closed even on full replay!
		stBad, _ := session.Open(t.TempDir())
		defer stBad.Close()
		sidBad := "sess_non_not_started_omission"
		stBad.Create(ctx, session.Session{ID: sidBad, Goal: "Missing normal call", Status: "running", CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)})
		stBad.AdmitRequest(ctx, session.RequestAdmission{
			RequestID: "req_bad", SessionID: sidBad, Step: 1, Attempt: 1,
			Purpose: session.PurposeMain, FirstSeq: &zero, LastSeq: &zero, ProjectionVersion: 1, LineageComplete: true,
		})
		stBad.AppendAnswered(ctx, sidBad, "req_bad", protocol.Message{
			Role: "assistant",
			ToolCalls: []protocol.ToolCall{
				{ID: "tc_1", Name: "edit_file", Arguments: json.RawMessage(`{"path":"parser.py"}`)},
				{ID: "tc_2", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.py"}`)},
			},
		})
		stBad.AppendMessage(ctx, sidBad, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_1", Content: "edited parser.py"})
		stBad.AppendMessage(ctx, sidBad, "tool", protocol.Message{Role: "tool", ToolCallID: "tc_2", Content: "normal result without OriginToolNotStarted"})
		vBad, _ := stBad.PutTaskState(ctx, sidBad, session.TaskStateWrite{Base: 0, Reason: "step", JSON: rawDone})
		stBad.AppendStep(ctx, sidBad, 1, map[string]any{
			"step":             1,
			"taskStateVersion": vBad,
			"projection":       map[string]any{"requestId": "req_bad"},
			"toolCalls":        []map[string]any{{"id": "tc_1", "name": "edit_file"}},
		})
		recsBad, _ := LoadPublicSessionRecordsFromSQLite(stBad.Path(), false)
		stepsBad, err := ConvertPublicSessionToACISteps(recsBad[0], PublicEvidenceOptions{})
		if err != nil {
			t.Fatalf("Convert bad: %v", err)
		}
		if len(stepsBad) != 1 || stepsBad[0].ProgressObserved || stepsBad[0].EvidenceAudit.TaskStateVersion != 0 {
			t.Fatalf("omitting a non-OriginToolNotStarted call from agent_steps.toolCalls MUST fail closed: %+v", stepsBad[0])
		}
	})
}
