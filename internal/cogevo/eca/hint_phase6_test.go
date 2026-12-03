package eca

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	_ "github.com/mattn/go-sqlite3"
)

// Reproduces P5-MEM-12: ProjectHintMessage must REFUSE lineage-incomplete envelopes (never render body).
func TestPhase6Hint_P5Mem12_ProjectRefusesLineageIncomplete(t *testing.T) {
	for _, srcs := range [][]string{nil, {}, {""}, {"", "s1"}} {
		e := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "precedent_locator", srcs, 1, "zqorphan secret text", 0, 1)
		msg := ProjectHintMessage(e, map[string]bool{"other": true})
		if strings.Contains(msg.Content, "zqorphan") || msg.Content != "" {
			t.Errorf("P5-MEM-12 sources=%v: ProjectHintMessage rendered lineage-incomplete hint: %q", srcs, msg.Content)
		}
	}
}

// Reproduces P5-MEM-10 (P1): append-only row retaining copied source prose cannot honestly report
// PurgeRemovesAllCopies=true because the persisted row survives source purge.
func TestPhase6Hint_P5Mem10_CopiedProseInAppendOnlyRowNotPurgeSafe(t *testing.T) {
	env := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "precedent_locator", []string{"src_purged"}, 1, "zqsecret copied prose from src", 0, 1)
	stored := ProjectHintMessage(env, nil)
	raw, _ := json.Marshal(stored)
	rep := AuditChannelInvariants(ChannelImmutableSideNotice, env)
	if rep.PurgeRemovesAllCopies && strings.Contains(string(raw), "zqsecret") {
		t.Errorf("P5-MEM-10: audit falsely reported PurgeRemovesAllCopies=true while append-only row persists source prose: %s", raw)
	}
}

// Reproduces P5-MEM-13 & Astra HINT_PRIVACY_ID10_AUDIT §3.3:
//   - Immutable channel must reject TTLSteps > 0.
//   - Unknown hint kind must fail audit & projection.
//   - EmittedAtStep <= 0 must fail DF-6 audit.
//   - Short body ("b") must NOT falsely trigger NonReindexedAsRawFact leak against origToolJSON.
//   - Legacy channel must NOT claim WorkflowUnmodified=true when raw JSON is corrupted.
func TestPhase6Hint_P5Mem13_AuditDiscriminatorsAreDynamicPerEnvelope(t *testing.T) {
	ttlEnv := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "precedent_locator", []string{"s1"}, 1, "zqexpiring body", 1000, 1)
	if rep := AuditChannelInvariants(ChannelImmutableSideNotice, ttlEnv); rep.AllDF6InvariantsPass || rep.RecoveryAndCompactionTraceable {
		t.Errorf("P5-MEM-13: TTLSteps=1000 passed immutable DF-6 audit: %+v", rep)
	}

	unkKind := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "totally_unknown_kind", []string{"s1"}, 1, "zqunknown kind body", 0, 1)
	if rep := AuditChannelInvariants(ChannelImmutableSideNotice, unkKind); rep.AllDF6InvariantsPass || rep.AllInvariantsPass {
		t.Errorf("P5-MEM-13: unknown hint kind passed audit: %+v", rep)
	}
	if msg := ProjectHintMessage(unkKind, nil); msg.Content != "" {
		t.Errorf("P5-MEM-13: unknown hint kind rendered by ProjectHintMessage: %q", msg.Content)
	}

	stepZero := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "precedent_locator", []string{"s1"}, 0, "zqstep0", 0, 0)
	if rep := AuditChannelInvariants(ChannelImmutableSideNotice, stepZero); rep.AllDF6InvariantsPass {
		t.Errorf("Astra §3.3: EmittedAtStep=0 passed DF-6 audit: %+v", rep)
	}

	shortBody := DeprecatedLegacyBuildTypedHintEnvelopeAtStep("c1", "precedent_locator", []string{"s1"}, 1, "b", 0, 1)
	if rep := AuditChannelInvariants(ChannelImmutableSideNotice, shortBody); !rep.NonReindexedAsRawFact {
		t.Errorf("P5-MEM-13: short body 'b' falsely failed NonReindexedAsRawFact via substring match in tool JSON: %+v", rep)
	}

	legacy := AuditChannelInvariants(ChannelLegacyHookAppend, shortBody)
	if legacy.WorkflowUnmodified {
		t.Errorf("Astra §3.3: legacy hook append mutated tool JSON yet claimed WorkflowUnmodified=true: %+v", legacy)
	}
}

// Verifies Owner §8 & Astra HINT_PRIVACY_ID10_AUDIT §3.1/§3.3:
//   - HintID binds SourceSeq (Seq=10 vs Seq=99 produce distinct HintIDs).
//   - Multi-source locator hint audits ALL sources (s_a AND s_b), not just the first.
//   - Locator-only hint persists ZERO historical source prose and passes ALL DF-6 prototype invariants
//     while keeping EngineID10Wired=false.
func TestPhase6Hint_Owner8_LocatorOnlyAndSeqIdentity(t *testing.T) {
	e10 := BuildLocatorHintEnvelope("call_1", "precedent_locator", []HintLocator{{SessionID: "s_a", FirstSeq: 10, LastSeq: 10}}, 3, "class=import_error", 2)
	e99 := BuildLocatorHintEnvelope("call_1", "precedent_locator", []HintLocator{{SessionID: "s_a", FirstSeq: 99, LastSeq: 99}}, 3, "class=import_error", 2)
	if e10.HintID == e99.HintID {
		t.Fatalf("Astra §3.1: HintID failed to bind source Seq (10 vs 99 collided: %s)", e10.HintID)
	}

	multi := BuildLocatorHintEnvelope("call_1", "precedent_locator", []HintLocator{
		{SessionID: "s_a", FirstSeq: 4, LastSeq: 4},
		{SessionID: "s_b", FirstSeq: 8, LastSeq: 8, CallID: "tc2", Ordinal: 2},
	}, 5, "class=dependency_missing", 4)
	if !multi.LineageComplete || !multi.LocatorOnly {
		t.Fatalf("expected complete locator-only multi-source hint: %+v", multi)
	}
	rep := AuditChannelInvariants(ChannelImmutableSideNotice, multi)
	if !rep.AllDF6InvariantsPass || !rep.LocatorOnlyNoPersistedProse || !rep.PurgeRemovesAllCopies || rep.EngineID10Wired {
		t.Fatalf("expected locator-only immutable hint to pass DF-6 prototype audit with EngineID10Wired=false, got %+v", rep)
	}
	// Fencing second source s_b MUST also yield WithdrawnHintPlaceholder!
	if wB := ProjectHintMessage(multi, map[string]bool{"s_b": true}); wB.Content != WithdrawnHintPlaceholder {
		t.Fatalf("Astra §3.3: fencing second source s_b did not withdraw multi-source hint: %q", wB.Content)
	}
	// Invalid locator (negative seq) must mark LineageComplete=false and refuse projection.
	badLoc := BuildLocatorHintEnvelope("call_1", "precedent_locator", []HintLocator{{SessionID: "s_a", FirstSeq: -1}}, 5, "class=x", 4)
	if badLoc.LineageComplete || ProjectHintMessage(badLoc, nil).Content != "" {
		t.Fatalf("invalid locator seq=-1 must fail closed: %+v", badLoc)
	}
}

// Verifies Owner §8 five-step read path & P5-MEM-10/11 end-to-end on a REAL temporary Core SQLite
// session.Store:
//  1. Locator-only OriginCognitiveHint row stored in consumer carries ZERO source prose on disk.
//  2. ResolveHintLocator reads authoritative source, checks fences, atomically records
//     derived_origins(consumer -> src) via Core AdmitExecution+SettleExecution, and returns bounded text.
//  3. After RevokeSession(src):
//     (a) ResolveHintLocator fails closed with ErrHintSourceFenced;
//     (b) L2 SQLiteSnapshotWorld transitively withholds any item from consumer (closing P5-MEM-11
//     echo laundering via real SQLite derived_origins!).
//  4. After BeginPrivacyDeletion + PurgeStep on src: src is purged and consumer's locator-only row
//     contains 0 bytes of purged text.
func TestPhase6Hint_Owner8_RealSQLiteStoreLocatorResolveAndID10Provenance(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	for _, sid := range []string{"src_priv", "consumer_s"} {
		if err := st.Create(ctx, session.Session{ID: sid, Goal: sid, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}

	const secretBody = "zq_secret_fix_pin_wheel_041_never_persist_in_hint"
	if _, err := st.AppendMessage(ctx, "src_priv", "user", protocol.Message{Role: "user", Content: "build wheel"}); err != nil {
		t.Fatal(err)
	}
	srcSeq, err := st.AppendMessage(ctx, "src_priv", "tool", protocol.Message{
		Role:       "tool",
		Name:       "bash",
		ToolCallID: "c_src_1",
		Content:    secretBody,
	})
	if err != nil {
		t.Fatal(err)
	}

	loc := HintLocator{SessionID: "src_priv", FirstSeq: srcSeq, LastSeq: srcSeq, CallID: "c_src_1"}
	env := BuildLocatorHintEnvelope("c_cur_1", "precedent_locator", []HintLocator{loc}, 0, "class=wheel_error", 2)
	hintMsg := ProjectHintMessage(env, nil)
	if strings.Contains(hintMsg.Content, secretBody) {
		t.Fatalf("Owner §8 violation: locator-only hint message contains historical source prose: %q", hintMsg.Content)
	}
	if _, err := st.AppendMessage(ctx, "consumer_s", hintMsg.Role, hintMsg); err != nil {
		t.Fatal(err)
	}

	// Step 2-5 before revocation: ResolveHintLocator reads authoritative text AND records derived_origins!
	resolved, err := ResolveHintLocator(ctx, st, "consumer_s", "exec-hint-read-1", loc, DefaultBoundedReadBytes)
	if err != nil {
		t.Fatalf("ResolveHintLocator failed before revocation: %v", err)
	}
	if !resolved.ExposureRecorded || !strings.Contains(resolved.Text, secretBody) {
		t.Fatalf("unexpected resolved evidence: %+v", resolved)
	}

	// Verify directly in SQLite that derived_origins recorded (consumer_s -> src_priv).
	// Note: Core's inheritedLineage marks lineage_complete=0 when src_priv had no answered request_envelope
	// and lineage_complete=1 when it did; the edge is persisted atomically in both cases.
	db, err := sql.Open("sqlite3", st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var edgeCnt int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM derived_origins WHERE session_id='consumer_s' AND source_kind='session' AND source_ref='src_priv'`).Scan(&edgeCnt); err != nil {
		t.Fatal(err)
	}
	if edgeCnt != 1 {
		t.Fatalf("expected 1 derived_origins exposure edge for consumer_s -> src_priv, got %d", edgeCnt)
	}

	// Revoke src_priv -> ResolveHintLocator MUST fail closed AND L2 SQLiteSnapshotWorld MUST
	// transitively withhold any echoed claim from consumer_s (P5-MEM-11)!
	if _, err := st.RevokeSession(ctx, "src_priv", "privacy_revoke_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveHintLocator(ctx, st, "consumer_s", "exec-hint-read-2", loc, DefaultBoundedReadBytes); !errors.Is(err, ErrHintSourceFenced) {
		t.Fatalf("expected ErrHintSourceFenced after RevokeSession, got err=%v", err)
	}

	echoGraph, err := NewEpistemicGraph([]EpistemicItem{
		{
			ID:                 "consumer_echo_claim",
			Version:            "v1",
			ProvenanceSessions: []string{"consumer_s"},
			Justifications:     [][]belief.Locator{{{Kind: belief.Obs, Ref: "consumer_s:2"}}},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	sw := &SQLiteSnapshotWorld{
		DBPath:   st.Path(),
		Obs:      map[string]bool{"consumer_s:2": true},
		Versions: map[string]string{"consumer_echo_claim": "v1"},
	}
	vAfterRevoke, _, err := EvalWithExposureGate(ctx, echoGraph, sw)
	if err != nil {
		t.Fatal(err)
	}
	if vAfterRevoke["consumer_echo_claim"].Privacy != PrivacyWithheld || vAfterRevoke["consumer_echo_claim"].Usable {
		t.Fatalf("P5-MEM-11: consumer echo must be PrivacyWithheld via SQLite derived_origins after src_priv revoke, got %+v", vAfterRevoke["consumer_echo_claim"])
	}

	// Physical privacy deletion on src_priv -> verify 0 bytes of secretBody remain in consumer_s's hint row!
	del, _, err := st.BeginPrivacyDeletion(ctx, []string{"src_priv"})
	if err != nil {
		t.Fatal(err)
	}
	for step := 0; step < 32; step++ {
		done, perr := st.PurgeStep(ctx, del)
		if perr != nil {
			t.Fatal(perr)
		}
		if done {
			break
		}
	}
	var leakedRows int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM session_messages WHERE session_id='consumer_s' AND json LIKE ?`, "%"+secretBody+"%").Scan(&leakedRows); err != nil {
		t.Fatal(err)
	}
	if leakedRows != 0 {
		t.Fatalf("P5-MEM-10 violation: consumer_s hint row retained %d rows containing purged secretBody!", leakedRows)
	}
}
